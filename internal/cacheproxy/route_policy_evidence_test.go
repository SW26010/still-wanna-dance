package cacheproxy

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

func TestRoutePolicyEvidenceUsesCompletedDirectResults(t *testing.T) {
	const host = "video.example"
	h := NewDownloadRoutes(true, "")
	k := routeKey{host, "192.0.2.1"}
	h.record(k, "download", 200, false, time.Second)
	if h.entries[k].policy != nil {
		t.Fatal("short tail entered the full-block distribution")
	}
	for _, outcome := range []struct {
		canceled bool
		err      error
	}{{true, io.ErrUnexpectedEOF}, {false, upstreamrequest.ErrHeaderBudget}, {false, io.ErrUnexpectedEOF}} {
		ctx, cancel := context.WithCancel(t.Context())
		a := &networkAttempt{history: h, key: k, reserved: true, started: time.Now().Add(-time.Second), parent: ctx, source: "sample"}
		body := &resourceBody{ReadCloser: io.NopCloser(strings.NewReader(strings.Repeat("x", 1<<18))), ctx: ctx, observation: a}
		n, err := io.Copy(io.Discard, body)
		if err != nil || n != 1<<18 {
			t.Fatal(n, err)
		}
		if outcome.canceled {
			cancel()
		}
		a.finish(n, outcome.err)
		cancel()
		if outcome.canceled || outcome.err == upstreamrequest.ErrHeaderBudget {
			if h.entries[k].policy != nil {
				t.Fatal("a canceled or budget-limited attempt trained the policy")
			}
		}
	}
	e := h.entries[k]
	if e.policy == nil || e.policy.Own.Failures != 1 || e.policy.Own.WasteMiB != .25 || e.policy.Own.FailureSeconds < 1 {
		t.Fatalf("lost real failure or partial bytes: %+v", e.policy)
	}
	if !e.Failed || e.BlockDuration != 0 || !e.retry.until.After(time.Now()) {
		t.Fatal("a partially read failure cleared route backoff", e)
	}
}

func TestRoutePolicyEvidenceSeparatesHostAndIP(t *testing.T) {
	now := time.Now()
	h := NewDownloadRoutes(true, "")
	k := routeKey{"video.example", "192.0.2.1"}
	e := h.entry(k, now)
	h.addPolicy(k, e, routeSample(now, 1500*time.Millisecond, false, DefaultBlockSize), now)
	env := h.policyEnvironment(k.host, now)
	own := e.policyCandidate(env, now)
	var unknown *routeEntry
	neighbor := unknown.policyCandidate(env, now)
	otherHost := unknown.policyCandidate(h.policyEnvironment("other.example", now), now)
	if own.observations != 1 || own.recent.Success[1] != 1 || neighbor.observations != 0 || otherHost.outcomes.Success[1] != .5 {
		t.Fatal("incorrect evidence scopes", own, neighbor, otherHost)
	}
	// Both the local and environmental prior have strength 4. One success
	// lifts 0.5 to 0.6, including when inspecting the IP that produced it.
	if math.Abs(own.outcomes.Success[1]-.6) > 1e-10 || math.Abs(neighbor.outcomes.Success[1]-.6) > 1e-10 {
		t.Fatal("local observation counted twice", own, neighbor)
	}
	later := now.Add(environmentHalfLife)
	env = h.policyEnvironment(k.host, later)
	own = e.policyCandidate(env, later)
	if env.Success[1] != .5 || own.recent.mass() != .5 || math.Abs(own.observations-math.Exp2(-1./720)) > 1e-10 {
		t.Fatal("short and long clocks lost their different ages", own, env)
	}
}

func TestRoutePolicyBlockingPickUsesIdleRouteHistory(t *testing.T) {
	now := time.Now()
	h := NewDownloadRoutes(true, "")
	k := routeKey{"video.example", "192.0.2.1"}
	e := h.entry(k, now)
	for range 8 {
		h.addPolicy(k, e, routeSample(now.Add(-time.Hour), 700*time.Millisecond, false, DefaultBlockSize), now)
	}

	// The route's successes have aged out of the short window. Its own
	// history still makes it a better bet than the 999 unmeasured routes.
	pool := make([]eligibleRoute, 1000)
	for i := range pool {
		pool[i].index = i
	}
	pool[0].entry = e
	h.policyDraw = func() float64 { return .5 }
	if pick, d := h.chooseInitialRoute(k.host, pool, now, now, true); pick != 0 {
		t.Fatalf("blocking draw selected route %d, lowest loss on %d, temperature %g", pick, d.lowestIndex, d.temperature)
	}
}

func TestRoutePolicyEvidenceEvictionDropsContributions(t *testing.T) {
	now := time.Now()
	h := NewDownloadRoutes(true, "")
	const host = "video.example"
	for _, ip := range []string{"192.0.2.1", "192.0.2.2"} {
		k := routeKey{host, ip}
		e := h.entry(k, now)
		h.addPolicy(k, e, routeSample(now, time.Second, false, DefaultBlockSize), now)
		e.touched = now.Add(-time.Hour)
	}
	for i := range 1023 {
		h.entry(routeKey{"pool.example", strconv.Itoa(i)}, now)
	}
	if len(h.entries) != 1024 || h.policyEnvironment(host, now).Success[0] != 1 {
		t.Fatal("evicted IP still contributed to host history")
	}
	h.entry(routeKey{"pool.example", "fresh"}, now)
	if len(h.policyHosts) != 0 {
		t.Fatal("orphaned host aggregate", h.policyHosts)
	}
}

func TestRoutePolicyRestoresOneAgedSuccessfulResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	// JSON drops the monotonic reading. Use wall time for both ages.
	at := time.Now().Round(0).Add(-time.Hour)
	r := RouteObservation{Host: "video.example", IP: "192.0.2.1", Source: "download",
		BlockAt: at, ObservedAt: at.Add(time.Minute), BlockDuration: 4 * time.Second}
	raw, err := json.Marshal(routeFile{Version: 1, Successes: []RouteObservation{r}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	h := NewDownloadRoutes(true, path)
	e := h.entries[routeKey{r.Host, r.IP}]
	if e == nil || e.policy == nil {
		t.Fatal("saved complete-block observation missing")
	}
	if !e.policy.At.Equal(r.BlockAt) {
		t.Fatalf("legacy sample moved from %v to %v", r.BlockAt, e.policy.At)
	}
	now := time.Now()
	want := evidenceWeight(now.Sub(r.BlockAt), individualHalfLife)
	if got := e.policyCandidate(h.policyEnvironment(r.Host, now), now); math.Abs(got.observations-want) > 1e-10 || got.recent.Success[2] > 1e-8 {
		t.Fatal("restored evidence did not retain original completion time", got)
	}
	// The next save upgrades the file. A second startup must not count
	// the v1 block again on top of the restored statistics.
	k := routeKey{r.Host, r.IP}
	h.record(k, "download", DefaultBlockSize, false, time.Second)
	h.Flush()
	again := NewDownloadRoutes(true, path).entries[k]
	if again == nil || again.policy == nil || again.policy.Own != e.policy.Own || again.policy.Recent != e.policy.Recent {
		t.Fatalf("statistics changed across upgrade: %+v", again)
	}
}
