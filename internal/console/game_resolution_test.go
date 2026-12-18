package console

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/catalogmeta"
)

func TestGameResolutionResults(t *testing.T) {
	local, legacy := netip.MustParseAddr(gatewayIP), netip.MustParseAddr(legacyGatewayIP)
	for _, tc := range []struct {
		expected netip.Addr
		answers  []netip.Addr
		err      error
		issue    string
	}{
		{local, []netip.Addr{local, netip.MustParseAddr("::ffff:" + gatewayIP)}, nil, ""},
		{legacy, []netip.Addr{legacy}, nil, ""},
		{local, []netip.Addr{legacy}, nil, "mismatch"},
		{legacy, []netip.Addr{local}, nil, "mismatch"},
		{local, []netip.Addr{netip.MustParseAddr("2001:db8::1"), local}, nil, "mixed"},
		{local, nil, &net.DNSError{IsNotFound: true}, "mismatch"},
		{local, nil, context.DeadlineExceeded, "unavailable"},
	} {
		first, second := gameResolution{Expected: tc.expected}, gameResolution{Expected: tc.expected}
		first.observe(gameResolution{}, tc.answers, tc.err)
		second.observe(first, tc.answers, tc.err)
		if first.Issue != "" || second.Issue != tc.issue {
			t.Fatalf("%+v: first=%+v second=%+v", tc, first, second)
		}
	}
}

func TestGameResolutionRecheckAndRecovery(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)
	synctest.Test(t, func(t *testing.T) {
		local, other := netip.MustParseAddr(gatewayIP), netip.MustParseAddr("192.0.2.1")
		var answers []netip.Addr
		c := &Console{}
		c.lookupGameHost = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
			if network != "ip" || host != catalogmeta.UdonHost {
				t.Error(network, host)
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			return answers, nil
		}
		setAnswers := func(addrs ...netip.Addr) {
			c.mu.Lock()
			defer c.mu.Unlock()
			answers = addrs
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		setAnswers(other)
		go c.watchGameResolution(ctx, local)
		check := func(seconds int, want string) {
			t.Helper()
			time.Sleep(time.Duration(seconds) * time.Second)
			synctest.Wait()
			c.mu.Lock()
			snapshot := c.gameResolution
			c.mu.Unlock()
			if snapshot == nil || snapshot.Issue != want || !snapshot.CheckedAt.Equal(time.Now()) {
				t.Fatalf("expected %q at %v, got %+v", want, time.Now(), snapshot)
			}
		}
		check(0, "")
		setAnswers(local)
		check(2, "")
		setAnswers(other)
		check(15, "")
		check(2, "mismatch")
		check(5, "mismatch")
		setAnswers(local, other)
		check(5, "mismatch")
		check(2, "mixed")
		setAnswers(local)
		check(5, "")
		check(15, "")
	})
	if strings.Contains(logs.String(), "192.0.2.1") {
		t.Fatal(logs.String())
	}
	records := json.NewDecoder(&logs)
	type record struct {
		Event   string `json:"event_name"`
		Level   string
		Result  string
		Elapsed int `json:"elapsed_ms"`
	}
	for _, want := range []record{
		{"game_resolution_initial", "INFO", "mismatch", 0},
		{"game_resolution_transient", "INFO", "", 2000},
		{"game_resolution_issue", "WARN", "mismatch", 0},
		{"game_resolution_issue", "WARN", "mixed", 0},
		{"game_resolution_recovered", "INFO", "", 19000},
	} {
		var got record
		if err := records.Decode(&got); err != nil || got != want {
			t.Fatalf("expected %+v, got %+v (%v)", want, got, err)
		}
	}
	if records.More() {
		t.Fatal("unexpected duplicate resolution log")
	}
}

func TestGameResolutionDiscardsLateLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		c := &Console{resolutionCancel: cancel, lookupGameHost: func(probe context.Context, _, _ string) ([]netip.Addr, error) {
			<-probe.Done()
			return nil, probe.Err()
		}}
		go c.watchGameResolution(ctx, netip.MustParseAddr(legacyGatewayIP))
		synctest.Wait()
		restarted := &gameResolution{Expected: netip.MustParseAddr(gatewayIP), Result: "matched"}
		c.mu.Lock()
		c.stopGameResolutionLocked()
		c.gameResolution = restarted
		c.mu.Unlock()
		synctest.Wait()
		if c.gameResolution != restarted {
			t.Fatal("cancelled lookup overwrote the new gateway snapshot")
		}
	})
}

func TestGameResolutionDoesNotControlActivation(t *testing.T) {
	c := testConsole(t)
	h := c.editor.hosts
	if err := os.WriteFile(h.path, []byte(hostsBaseline+"\r\n"+legacyGatewayIP+" "+catalogmeta.UdonHost+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c.lookupGameHost = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(gatewayIP)}, nil
	}
	if err := c.enableAcceleration(h.status, c.changeHostsLocked); err != nil {
		t.Fatal(err)
	}
	server := c.httpServer
	deadline := time.Now().Add(6 * time.Second)
	for {
		c.mu.Lock()
		snapshot := c.gameResolution
		c.mu.Unlock()
		if snapshot != nil && snapshot.Issue == "mismatch" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing confirmed mismatch", snapshot)
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.beginVideoRequest(time.Now())()
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "http://"+c.address+"/api/status", nil))
	var status struct {
		GameResolution gameResolution
		Hosts          HostsStatus
		Activation     Activation
		Running        bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.GameResolution.Issue != "mismatch" || status.GameResolution.Expected.String() != legacyGatewayIP ||
		!status.Running || !status.Hosts.Ready || !c.DesktopState().CDN || c.httpServer != server || status.Activation.ConnectionError != "" || status.Activation.FirstRequest.IsZero() {
		t.Fatal(err, status)
	}
	if err := c.disableAcceleration(); err != nil || c.gameResolution != nil || c.resolutionCancel != nil {
		t.Fatal("stale probe after stop", err, c.gameResolution)
	}
}
