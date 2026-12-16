package console

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"still-wanna-dance/internal/upstreamnet"
)

// Opt-in browser acceptance helper; never runs in normal tests or CI. It uses
// only port 443 and the production DNS/relay, without touching hosts or cache.
func TestHTTPSLiveBrowser(t *testing.T) {
	if os.Getenv("SWD_HTTPS_LIVE") != "1" {
		t.Skip("set SWD_HTTPS_LIVE=1 for a two-minute Chrome acceptance session")
	}
	c := testConsole(t)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	for _, route := range []string{"cf"} {
		if _, err := c.resolveSongURL(ctx, 1343); err != nil {
			t.Logf("API %s: %v", route, err)
		}
	}
	if len(c.resources.ResourceDomains()) == 0 {
		t.Fatal("API returned no valid resource domains")
	}
	t.Logf("API-confirmed resource domains: %v", c.resources.ResourceDomains())
	l, err := net.Listen("tcp4", gatewayIP+":443")
	if err != nil {
		t.Fatal(err)
	}
	dns := upstreamnet.NewResolver(nil)
	defer dns.Close()
	p := newHTTPSRelay(l, func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dns.DialContext(ctx, network, address)
		if err == nil {
			t.Logf("upstream %s -> %s", address, conn.RemoteAddr())
		}
		return conn, err
	})
	p.isResourceHost = c.resources.IsResourceDomain
	done := make(chan error, 1)
	go func() { done <- p.serve() }()
	defer func() { p.close(); <-done }()
	t.Logf("HTTPS browser acceptance ready at %s for two minutes", l.Addr())
	<-time.After(2 * time.Minute)
}
