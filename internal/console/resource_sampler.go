package console

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/upstreamstate"
	"still-wanna-dance/internal/videometa"
)

type resourceSampleRequest struct {
	Host  string          `json:"host"`
	IP    string          `json:"ip"`
	ctx   context.Context // caller lifetime for manual samples, nil for proxy ticks
	reply chan error
}

type resourceSampleRotation struct {
	sequence uint64
	after    cacheproxy.MediaURL
}

// Downloads, calibration and block sampling share the active upstream's history.
func (c *Console) routeConfigLocked() cacheproxy.RouteConfig {
	direct := c.settings.UpstreamMode == "direct"
	if c.downloadRoutes == nil {
		c.downloadRoutes = cacheproxy.NewDownloadRoutes(direct, c.files().State("download-routes"))
	}
	cfg := cacheproxy.RouteConfig{DownloadRoutes: c.downloadRoutes, UpstreamMode: c.settings.effectiveUpstream()}
	if direct {
		cfg.DirectCandidates, _ = c.client.Transport.(upstreamrequest.Candidates)
	}
	return cfg
}

// Called with c.mu held. The worker listens to exactly one trigger per mode.
func (c *Console) startResourceSamplerLocked() {
	if c.sampleDone != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.sampleCancel, c.sampleDone = cancel, done
	var requests chan resourceSampleRequest
	if c.settings.UpstreamMode == "direct" {
		requests = make(chan resourceSampleRequest, 1)
		c.sampleRequests = requests
	}
	client := c.client
	cfg := cacheproxy.DefaultConfig()
	cfg.RouteConfig = c.routeConfigLocked()
	cfg.IsResourceHost = c.resources.IsResourceDomain
	go func() {
		defer close(done)
		var rotation resourceSampleRotation
		for {
			var tick <-chan time.Time
			if requests == nil {
				tick = time.After(30 * time.Second)
			}
			var request resourceSampleRequest
			select {
			case <-ctx.Done():
				return
			case <-tick:
				if c.resources.ResourceBusy() {
					continue
				}
			case request = <-requests:
				if request.ctx.Err() != nil {
					continue
				}
			}
			err := c.sampleResource(ctx, client, cfg, &rotation, request)
			rotation.sequence++
			if request.reply != nil {
				request.reply <- err
			}
		}
	}()
}

func (c *Console) requestResourceSample(ctx context.Context, request resourceSampleRequest) error {
	if request.Host != "" || request.IP != "" {
		ip, err := netip.ParseAddr(request.IP)
		if err != nil || ip.Zone() != "" || !videometa.ValidHost(request.Host) {
			return rejectRequest(errors.New("请选择有效的资源主机和 IP"))
		}
		request.IP = ip.String()
	}
	c.mu.Lock()
	requests, done := c.sampleRequests, c.sampleDone
	available := !c.closing && requests != nil
	c.mu.Unlock()
	if !available {
		return rejectRequest(errors.New("直连资源采样尚未启动"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	request.ctx, request.reply = ctx, make(chan error, 1)
	select {
	case requests <- request:
	default:
		return rejectRequest(errors.New("已有资源采样在等待执行"))
	}
	select {
	case err := <-request.reply:
		if errors.Is(err, cacheproxy.ErrNoSampleDue) {
			if request.IP != "" {
				return rejectRequest(errors.New("该 IP 当前不在有效直连候选中或正在使用"))
			}
			return rejectRequest(errors.New("当前没有可采样的空闲 IP"))
		}
		return err
	case <-done:
		return rejectRequest(errors.New("资源采样已停止"))
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Console) sampleResource(ctx context.Context, client *http.Client, cfg cacheproxy.Config, rotation *resourceSampleRotation, request resourceSampleRequest) error {
	if request.ctx != nil {
		// A manual operation ends on either caller cancellation or worker shutdown.
		manual, cancel := context.WithCancel(request.ctx)
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		defer cancel()
		ctx = manual
	}
	var target string
	var saved cacheproxy.MediaURL
	sources := c.resources.ResourceSources(request.Host)
	if len(sources) > 0 {
		target = sources[rotation.sequence%uint64(len(sources))].ResourceURL
	} else if c.store != nil {
		saved = c.cachedResourceForHost(ctx, request.Host, rotation.after)
		target = saved.URL
	}
	if target == "" {
		return rejectRequest(errors.New("暂无可采样的视频地址"))
	}
	err := c.sampleResourceBlock(ctx, client, cfg, rotation.sequence, request, target)
	if saved.URL == "" || ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, cacheproxy.ErrNoSampleDue) {
		return err
	}
	// Manual retries keep a working address. Proxy samples rotate after each attempt.
	if request.ctx == nil || err != nil {
		rotation.after = cacheproxy.MediaURL{MD5: saved.MD5, Node: saved.Node}
	}
	return err
}

func (c *Console) sampleResourceBlock(ctx context.Context, client *http.Client, cfg cacheproxy.Config, sequence uint64, request resourceSampleRequest, target string) error {
	u, err := url.Parse(target)
	if err != nil {
		return applog.SafeError(err)
	}
	meta, err := videometa.ValidateURL(u, cfg.MaxFileBytes)
	if err != nil {
		return err
	}
	// Prefer a full block when the resource has one, for comparable timings.
	blocks := max(1, meta.Size/cacheproxy.DefaultBlockSize)
	block := int64(sequence % uint64(blocks))
	switch {
	case request.ctx == nil:
		idle, finish, probeErr := c.resources.ResourceProbe(ctx)
		if probeErr != nil {
			return probeErr
		}
		defer finish()
		ctx = idle
		err = cacheproxy.SampleBlock(ctx, cfg, client, target, block)
	case request.IP != "":
		if u.Hostname() != request.Host {
			return rejectRequest(errors.New("暂无该主机的可采样视频地址"))
		}
		err = cacheproxy.SampleBlockOnIP(ctx, cfg, client, target, block, request.IP)
	default:
		c.mu.Lock()
		m := c.monitor
		c.mu.Unlock()
		var hints []upstreamrequest.ProbeSpeeds
		if m != nil {
			hints = append(hints, m.ProbeSpeeds(upstreamstate.Catalog), m.ProbeSpeeds(upstreamstate.PlaybackURL))
		}
		err = cacheproxy.SampleBlock(ctx, cfg, client, target, block, hints...)
	}
	if err != nil && !errors.Is(err, cacheproxy.ErrNoSampleDue) && ctx.Err() == nil {
		slog.Debug("资源块采样未完成", "host", u.Hostname(), "block", block, "error", applog.SafeError(err))
	}
	return applog.SafeError(err)
}
