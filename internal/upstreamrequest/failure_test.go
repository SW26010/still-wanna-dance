package upstreamrequest

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"still-wanna-dance/internal/applog"
)

func TestResponseHeaderTimeoutEvidence(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()
	client := server.Client()
	client.Transport.(*http.Transport).ResponseHeaderTimeout = 100 * time.Millisecond
	var trace RequestTrace
	req, _ := http.NewRequestWithContext(trace.Watch(t.Context(), nil), "GET", server.URL+"?token=private", nil)
	_, err := Do(client, req)
	err = trace.Failure("", applog.SafeError(err))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout identity lost: %v", err)
	}
	var logs bytes.Buffer
	applog.New(&logs, applog.Info).Warn("失败", "error", err, FailureFields("direct", err))
	line := logs.String()
	if !strings.Contains(line, "upstream_stage=headers") || !strings.Contains(line, "upstream_reason=timeout") ||
		!strings.Contains(line, "peer_class=loopback") || strings.Contains(line, "private") || strings.Contains(line, server.URL) {
		t.Fatal(line)
	}
}

func TestRequestFailureStageAndCancellation(t *testing.T) {
	var trace RequestTrace
	hooks := httptrace.ContextClientTrace(trace.Watch(t.Context(), nil))
	hooks.GetConn("example.test:443")
	first := trace.Failure("", AtStage("dns", nil, context.DeadlineExceeded))
	hooks.TLSHandshakeStart()
	second := trace.Failure("", context.Canceled)
	hooks.GetConn("other.test:443")
	for _, tc := range []struct {
		err           error
		stage, reason string
	}{
		{first, "dns", "timeout"},
		{second, "tls", "canceled"},
		{trace.Failure("", ErrHeaderBudget), "connect", "header_budget"},
		{AtStage("body", &net.TCPAddr{IP: net.ParseIP("2001:db8::1")}, errors.New("closed")), "body", "failed"},
	} {
		var logs bytes.Buffer
		applog.New(&logs, applog.Info).Warn("失败", FailureFields("mihomo", tc.err))
		line := logs.String()
		if !strings.Contains(line, "upstream_mode=mihomo") || !strings.Contains(line, "upstream_stage="+tc.stage) ||
			!strings.Contains(line, "upstream_reason="+tc.reason) || strings.Contains(line, "peer_") {
			t.Fatal(line)
		}
	}
}
