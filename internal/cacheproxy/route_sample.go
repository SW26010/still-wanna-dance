package cacheproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

// ErrNoSampleDue means no identifiable route needs an automatic sample.
var ErrNoSampleDue = errors.New("no resource route due for sampling")

// ProbeSpeeds uses the latest full block per IP across resource hosts.
// The underlying observations and selection history remain host-specific.
func (h *DownloadRoutes) ProbeSpeeds() upstreamrequest.ProbeSpeeds {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	latest := make(map[string]*routeEntry)
	for k, e := range h.entries {
		if k.ip != "" && e.measured(now) && (latest[k.ip] == nil || e.BlockAt.After(latest[k.ip].BlockAt)) {
			latest[k.ip] = e
		}
	}
	speeds := make(upstreamrequest.ProbeSpeeds, len(latest))
	for ip, e := range latest {
		if !e.Failed {
			speeds[ip] = 1 / e.BlockDuration.Seconds()
		}
	}
	return speeds
}

func (e *routeEntry) unknown(now time.Time) bool {
	return e == nil || (now.Sub(e.ObservedAt) >= routeLifetime && !e.policy.fresh(now))
}

// Keep the usual refresh order whenever it chose a known route. Only
// eligible unknown routes can replace another unknown route.
func (s *blockSample) pickUnknown(routes []eligibleRoute, cs []upstreamrequest.Candidate, pick int, now time.Time, draw float64) int {
	if !routes[pick].entry.unknown(now) {
		return pick
	}
	var unknown []string
	for _, r := range routes {
		if r.entry.unknown(now) {
			unknown = append(unknown, cs[r.index].IP)
		}
	}
	weights := upstreamrequest.ProbeWeights(unknown, s.hints...)
	if weights == nil {
		return pick
	}
	draw *= float64(len(unknown))
	for i, r := range routes {
		draw -= weights[cs[r.index].IP]
		if draw < 0 {
			return i
		}
	}
	return pick
}

// Proxies have one upstream across all resource hosts. Reserve once for the
// entire sample, including redirects. A subsequent business observation also
// shifts the next eligible time.
func (h *DownloadRoutes) reserveProxySample() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if now.Before(h.proxySampleAfter) {
		return false
	}
	h.proxySampleAfter = now.Add(sampleInterval)
	return true
}

// SampleBlock samples one due route independently of local block demand and storage.
func SampleBlock(ctx context.Context, cfg Config, client *http.Client, target string, block int64, manual bool, hints ...upstreamrequest.ProbeSpeeds) error {
	return sampleBlock(ctx, cfg, client, target, block, blockSample{manual: manual, hints: hints})
}

// SampleBlockOnIP uses only the requested resource host's current direct candidate.
func SampleBlockOnIP(ctx context.Context, cfg Config, client *http.Client, target string, block int64, ip string) error {
	if ip == "" || cfg.DownloadRoutes == nil || !cfg.DownloadRoutes.direct {
		return ErrNoSampleDue
	}
	return sampleBlock(ctx, cfg, client, target, block, blockSample{manual: true, target: routeKey{ip: ip}})
}

func sampleBlock(ctx context.Context, cfg Config, client *http.Client, target string, block int64, sample blockSample) error {
	sampleClient := *client
	sampleClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	s := Server{cfg: cfg, client: &sampleClient, requests: new(requestActivity)}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	v, err := s.parseResolved(r)
	if err != nil {
		return err
	}
	size := blockBytes(v.size, block, DefaultBlockSize)
	if size == 0 {
		return errors.New("invalid resource sample block")
	}
	if h := cfg.DownloadRoutes; h != nil && !h.direct && !h.reserveProxySample() {
		return ErrNoSampleDue
	}
	ctx, cancel := context.WithTimeoutCause(ctx, 10*time.Second, errSampleTimeout)
	defer cancel()
	req, err := s.routeRequest(ctx, v)
	if err != nil {
		return err
	}
	start := block * DefaultBlockSize
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+size-1))
	sample.target.host = v.host
	sample.visited = make(map[routeKey]bool)
	resp, err := s.videoResponse(req, v, &resourceAttempts{sample: &sample})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := resp.Body.(*resourceBody)
	observation := body.observation
	if err := validateRangeResponse(resp, start, start+size, v.size); err != nil {
		observation.finishResult(0, err, resp.StatusCode)
		return err
	}
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, size+1))
	if err == nil && n < size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		err = body.trace.Failure("body", err)
		observation.finish(n, err)
		return err
	}
	if n != size {
		err = errors.New("oversized resource sample")
		observation.finishResult(n, err, resp.StatusCode)
		return err
	}
	observation.finish(n, nil)
	return nil
}

var errSampleTimeout = fmt.Errorf("resource sampling timed out: %w", context.DeadlineExceeded)
