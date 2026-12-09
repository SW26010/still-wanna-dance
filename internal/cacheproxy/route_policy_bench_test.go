package cacheproxy

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"still-wanna-dance/internal/upstreamrequest"
)

// Compare scoring and reservation at the real entry point with identical
// candidates. Excludes network, DNS discovery and debug log output.
func BenchmarkFirstRouteDispatch(b *testing.B) {
	const host = "media.example"
	for _, n := range []int{8, 1000} {
		for _, history := range []string{"cold", "mixed"} {
			for _, first := range []bool{false, true} {
				b.Run(fmt.Sprintf("%d/%s/policy=%v", n, history, first), func(b *testing.B) {
					h := NewDownloadRoutes(true, "")
					paths := make([]upstreamrequest.Candidate, n)
					for i := range paths {
						ip := fmt.Sprintf("192.168.%d.%d", i/253, 1+i%253)
						paths[i] = upstreamrequest.Candidate{Host: host, IP: ip, Mode: "direct", Transport: http.DefaultTransport}
						if history == "mixed" {
							h.record(routeKey{host, ip}, "download", 0, true, time.Duration(1+i%600)*time.Millisecond)
							h.record(routeKey{host, ip}, "download", DefaultBlockSize, false, time.Duration(1+i%170)*100*time.Millisecond)
						}
					}
					a := &resourceAttempts{persistent: true}
					if first {
						a.routing = &blockRouting{}
					}
					b.ReportAllocs()
					for b.Loop() {
						path, _, _ := h.chooseForAttempt(host, paths, nil, time.Now().Add(2*time.Second), a, nil)
						h.release(routeKey{host, path.IP})
					}
				})
			}
		}
	}
}
