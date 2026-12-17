package console

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"still-wanna-dance/internal/catalogmeta"
)

type gameHostLookup func(context.Context, string, string) ([]netip.Addr, error)

// Result describes the latest system lookup. Issue changes only after a
// second observation agrees, or immediately when the gateway resolves alone.
type gameResolution struct {
	CheckedAt time.Time  `json:"checkedAt"`
	Host      string     `json:"host"`
	Expected  netip.Addr `json:"expected"`
	IPv4      int        `json:"ipv4"`
	IPv6      int        `json:"ipv6"`
	Result    string     `json:"result"`
	Issue     string     `json:"issue,omitempty"`
}

func (c *Console) startGameResolutionLocked() {
	if c.resolutionCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.resolutionCancel = cancel
	expected := c.videoListener.Addr().(*net.TCPAddr).AddrPort().Addr().Unmap()
	go c.watchGameResolution(ctx, expected)
}

func (c *Console) stopGameResolutionLocked() {
	if c.resolutionCancel != nil {
		c.resolutionCancel()
		c.resolutionCancel, c.gameResolution = nil, nil
	}
}

func (c *Console) watchGameResolution(ctx context.Context, expected netip.Addr) {
	var previous gameResolution
	var unmatchedSince time.Time
	for ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		addrs, err := c.lookupGameHost(probe, "ip", catalogmeta.UdonHost)
		cancel()
		current := gameResolution{CheckedAt: time.Now(), Host: catalogmeta.UdonHost, Expected: expected}
		delay := current.observe(previous, addrs, err)
		c.mu.Lock()
		// A stopped gateway's in-flight lookup cannot publish into a restart.
		if ctx.Err() != nil {
			c.mu.Unlock()
			return
		}
		c.gameResolution = &current
		c.mu.Unlock()
		if current.Result != "matched" && unmatchedSince.IsZero() {
			unmatchedSince = current.CheckedAt
		}
		switch {
		case previous.CheckedAt.IsZero():
			slog.Info("播放域名系统解析首次检查完成", "event_name", "game_resolution_initial", "host", current.Host, "expected", expected, "result", current.Result, "ipv4", current.IPv4, "ipv6", current.IPv6)
		case current.Issue != "" && current.Issue != previous.Issue:
			slog.Warn("播放域名系统解析异常", "event_name", "game_resolution_issue", "host", current.Host, "expected", expected, "result", current.Issue, "ipv4", current.IPv4, "ipv6", current.IPv6, "since", unmatchedSince)
		case current.Result == "matched" && !unmatchedSince.IsZero():
			elapsed := current.CheckedAt.Sub(unmatchedSince).Milliseconds()
			if previous.Issue != "" {
				slog.Info("播放域名系统解析已恢复", "event_name", "game_resolution_recovered", "host", current.Host, "expected", expected, "previous_issue", previous.Issue, "elapsed_ms", elapsed)
			} else {
				slog.Info("播放域名系统解析复查正常", "event_name", "game_resolution_transient", "host", current.Host, "expected", expected, "previous_result", previous.Result, "elapsed_ms", elapsed)
			}
			unmatchedSince = time.Time{}
		}
		previous = current
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (r *gameResolution) observe(previous gameResolution, addrs []netip.Addr, err error) time.Duration {
	var matched, other bool
	for _, addr := range addrs {
		addr = addr.Unmap()
		if addr.Is4() {
			r.IPv4++
		} else {
			r.IPv6++
		}
		matched = matched || addr == r.Expected
		other = other || addr != r.Expected
	}
	var dnsErr *net.DNSError
	switch {
	case err != nil && !(errors.As(err, &dnsErr) && dnsErr.IsNotFound):
		r.Result = "unavailable"
	case !matched:
		r.Result = "mismatch"
	case other:
		r.Result = "mixed"
	default:
		r.Result = "matched"
		return 15 * time.Second
	}
	if previous.Result != r.Result {
		r.Issue = previous.Issue
		return 2 * time.Second
	}
	r.Issue = r.Result
	return 5 * time.Second
}
