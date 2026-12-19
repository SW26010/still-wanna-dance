package cacheproxy

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

func TestVideoProbeSpeedsUseLatestFullBlockPerIP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := NewDownloadRoutes(true, "")
		a := routeKey{"media.example", "192.0.2.1"}
		b := routeKey{"other.example", a.ip}
		h.record(a, "download", DefaultBlockSize, false, time.Second)
		time.Sleep(time.Second)
		h.record(b, "sample", DefaultBlockSize, false, 2*time.Second)
		h.record(a, "download", 1024, false, time.Millisecond)
		if got := h.ProbeSpeeds(); len(got) != 1 || got[a.ip] != .5 {
			t.Fatalf("unexpected video hints: %v", got)
		}
		h.record(b, "sample", 0, true, time.Second)
		if got := h.ProbeSpeeds(); len(got) != 0 {
			t.Fatalf("failed route still recommended: %v", got)
		}
		h.record(b, "download", DefaultBlockSize, false, time.Second)
		time.Sleep(routeLifetime)
		if got := h.ProbeSpeeds(); len(got) != 0 {
			t.Fatalf("expired measurement still recommended: %v", got)
		}
	})
}

func TestSampleHintsRespectEligibilityAndEvidenceLifetime(t *testing.T) {
	const host = "media.example"
	h := NewDownloadRoutes(true, "")
	now := time.Now()
	var cs []upstreamrequest.Candidate
	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"} {
		cs = append(cs, upstreamrequest.Candidate{Host: host, Mode: "direct", IP: ip, Transport: http.DefaultTransport})
	}
	h.entry(routeKey{host, cs[0].IP}, now).inFlight++
	k := routeKey{host, cs[2].IP}
	e := h.entry(k, now)
	e.ObservedAt = now.Add(-routeStatsLifetime)
	h.addPolicy(k, e, routeSample(e.ObservedAt, time.Second, true, 0), now)
	s := &blockSample{hints: []upstreamrequest.ProbeSpeeds{{cs[0].IP: 100, cs[2].IP: 1}}}
	routes, _ := h.eligibleRoutes(host, cs, nil, &resourceAttempts{sample: s}, nil, now)
	if len(routes) != 3 || routes[0].index != 1 {
		t.Fatal("expected three idle routes")
	}
	// The first idle IP would normally win. Only after the failure evidence
	// expires can the second idle IP receive the extra vote.
	if pick := s.pickUnknown(routes, cs, 0, now.Add(-time.Second), .3); pick != 0 {
		t.Fatal("borrowed a recommendation despite valid local failure history")
	}
	if pick := s.pickUnknown(routes, cs, 0, now, .3); pick != 1 {
		t.Fatal("did not favor the recommended unknown route after expiry")
	}
	e.ObservedAt = now.Add(-time.Hour)
	s.hints[0][cs[3].IP] = 1
	if pick := s.pickUnknown(routes, cs, 1, now, .9); pick != 1 {
		t.Fatal("replaced the scheduled refresh of a known route")
	}
}
