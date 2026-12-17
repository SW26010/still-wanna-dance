package upstreamrequest

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http/httptrace"
	"net/netip"
	"sync"
)

// RequestTrace belongs to one HTTP attempt. Callbacks can outlive the request,
// so errors take a snapshot and never retain the connection or the request.
type RequestTrace struct {
	mu    sync.Mutex
	stage string
	peer  netip.Addr
}

func (t *RequestTrace) Watch(ctx context.Context, observePeer func(string)) context.Context {
	set := func(stage string, peer netip.Addr) {
		t.mu.Lock()
		t.stage, t.peer = stage, peer
		t.mu.Unlock()
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) {
			set("connect", netip.Addr{})
			if observePeer != nil {
				observePeer("")
			}
		},
		TLSHandshakeStart: func() { set("tls", netip.Addr{}) },
		GotConn: func(info httptrace.GotConnInfo) {
			peer := tcpIP(info.Conn.RemoteAddr())
			set("headers", peer)
			if observePeer != nil && peer.IsValid() {
				observePeer(peer.String())
			}
		},
	})
}

func tcpIP(addr net.Addr) netip.Addr {
	if tcp, ok := addr.(*net.TCPAddr); ok && tcp != nil {
		return tcp.AddrPort().Addr().Unmap()
	}
	return netip.Addr{}
}

type failure struct {
	stage string
	peer  netip.Addr
	cause error
}

func (e *failure) Error() string { return e.cause.Error() }
func (e *failure) Unwrap() error { return e.cause }

// url.Error checks its immediate cause for Timeout, including dial failures.
func (e *failure) Timeout() bool {
	var timeout interface{ Timeout() bool }
	return errors.As(e.cause, &timeout) && timeout.Timeout()
}

// AtStage records facts available to the dialer or protocol owner. A failed
// dial target is not a connected peer.
func AtStage(stage string, peer net.Addr, err error) error {
	return atStage(stage, tcpIP(peer), err)
}

func atStage(stage string, peer netip.Addr, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*failure](err); ok {
		return err
	}
	return &failure{stage, peer, err}
}

func (t *RequestTrace) Failure(stage string, err error) error {
	if err == nil {
		return nil
	}
	t.mu.Lock()
	if stage == "" {
		stage = t.stage
	}
	peer := t.peer
	t.mu.Unlock()
	return atStage(stage, peer, err)
}

// FailureFields only reports the observed hop. In particular, a SOCKS peer
// says nothing about the proxy's outbound route or destination DNS.
func FailureFields(mode string, err error) slog.Attr {
	if err == nil {
		return slog.Attr{}
	}
	f, ok := errors.AsType[*failure](err)
	if !ok {
		return slog.Attr{}
	}
	stage, reason := f.stage, "failed"
	switch {
	case errors.Is(f, ErrHeaderBudget):
		reason = "header_budget"
	case errors.Is(f, context.Canceled):
		reason = "canceled"
	case errors.Is(f, context.DeadlineExceeded) || f.Timeout():
		reason = "timeout"
	case errors.Is(f, ErrCapacity), errors.Is(f, ErrRetired), errors.Is(f, ErrUnavailable):
		reason = "unavailable"
	}
	if stage == "" {
		stage = "unknown"
	}
	if mode == "" {
		mode = "unknown"
	}
	fields := []slog.Attr{slog.String("upstream_mode", mode), slog.String("upstream_stage", stage), slog.String("upstream_reason", reason)}
	if peer := f.peer; peer.IsValid() && mode != "mihomo" {
		class := "other"
		switch {
		case peer.IsLoopback():
			class = "loopback"
		case peer.IsPrivate():
			class = "private"
		case peer.IsLinkLocalUnicast():
			class = "linkLocal"
		}
		family := 6
		if peer.Is4() {
			family = 4
		}
		fields = append(fields, slog.String("peer_class", class), slog.Int("peer_family", family))
	}
	return slog.GroupAttrs("", fields...)
}
