package upstreamnet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.getoutline.org/sdk/transport"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/upstreamrequest"
)

// Resolver uses certificate-verified DoH, never OS hosts or plaintext DNS.
// Its zero value is ready to use; call Close to stop shared lookups and refresh.
type Resolver struct {
	// Optional transport dependency, set before the resolver is used. DNS,
	// including provider bootstrap, and resolved TCP connections share it.
	dialer    transport.StreamDialer
	presetIPs []string

	mu            sync.Mutex
	cache         map[string]dnsEntry
	lookups       map[string]*dnsLookup
	bootstrapping map[string]chan struct{}
	states        map[string]*dnsState
	policy        DNSPolicy
	ctx           context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	closed        bool
	paused        bool
	changed       chan struct{}
	leases        map[string]map[string]time.Time
}

type dnsLookup struct {
	done chan struct{}
	ips  []string
	err  error
}

// NewResolver shares one independent DNS pool across calls. A nil dialer uses
// the standard TCP transport; explicit transports also bind DoH bootstrap.
// The owner calls Close when no more connections are needed.
func NewResolver(dialer transport.StreamDialer) *Resolver {
	return &Resolver{dialer: dialer}
}

// NewDirectResolver uses the built-in list when no override is configured.
// Ordinary DNS dialing still uses DoH.
func NewDirectResolver(presetIPs []string) *Resolver {
	if len(presetIPs) == 0 {
		presetIPs = defaultDirectPresetIPs
	}
	return &Resolver{presetIPs: slices.Clone(presetIPs)}
}

// NormalizePresetIPs validates file overrides using the direct DNS address policy.
func NormalizePresetIPs(values []string) ([]string, error) {
	var ips []string
	seen := make(map[string]bool, len(values))
	for i, value := range values {
		ip := net.ParseIP(strings.TrimSpace(value))
		if !usableDirectIP(ip) {
			return nil, fmt.Errorf("directPresetIPs 第 %d 项 %q 必须为可用的公网 IPv4 或 IPv6 地址", i+1, value)
		}
		address := ip.String()
		if !seen[address] {
			seen[address] = true
			ips = append(ips, address)
		}
	}
	return ips, nil
}

func usableDirectIP(ip net.IP) bool {
	return ip != nil && ip.IsGlobalUnicast() && !ip.IsPrivate()
}

type dnsEntry struct {
	ips   []string
	until time.Time
}
type dnsAnswer struct {
	Status int
	Answer []struct {
		Type int
		TTL  int
		Data string
	}
}

func (d *Resolver) lookup(ctx context.Context, host string) ([]string, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []string{ip.String()}, nil
	}
	return d.lookupShared(ctx, host, func(ctx context.Context) ([]string, time.Duration, error) {
		return d.resolve(ctx, host)
	})
}

// Cache checks and in-flight registration are atomic. Each caller can stop
// waiting independently; the shared query retains its own configured timeout.
func (d *Resolver) lookupShared(ctx context.Context, host string, query dnsQuery) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil, errors.New("DNS resolver closed")
	}
	d.initLocked()
	s := d.states[host]
	if s == nil {
		s = &dnsState{query: query, attempted: time.Now()}
		d.states[host] = s
	}
	s.query = query
	s.lastUsed = time.Now()
	if entry := d.cache[host]; time.Now().Before(entry.until) {
		d.scheduleLocked(host, s)
		d.mu.Unlock()
		return slices.Clone(entry.ips), nil
	}
	call := d.queryLocked(host, s)
	d.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-call.done:
		return slices.Clone(call.ips), call.err
	}
}

func (d *Resolver) resolve(ctx context.Context, host string) ([]string, time.Duration, error) {
	var queries []dnsQuery
	for _, provider := range dohProviders {
		for _, kind := range []uint16{dnsTypeAAAA, dnsTypeA} {
			queries = append(queries, func(ctx context.Context) ([]string, time.Duration, error) {
				return d.queryProvider(ctx, provider, host, kind)
			})
		}
	}
	ips, ttl, err := collectDNS(ctx, queries)
	if err != nil {
		return nil, 0, fmt.Errorf("独立 DNS 解析 %s 失败（不回退到系统 hosts）：%w", host, err)
	}
	return ips, ttl, nil
}

type dnsQuery func(context.Context) ([]string, time.Duration, error)

// Collect a small pool, allowing 200ms after the first usable answer for other
// providers. Unreachable public resolvers cannot delay a working answer by seconds.
func collectDNS(ctx context.Context, queries []dnsQuery) ([]string, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	type result struct {
		ips []string
		ttl time.Duration
		err error
	}
	results := make(chan result, len(queries))
	for _, query := range queries {
		go func(query dnsQuery) { ips, ttl, err := query(ctx); results <- result{ips, ttl, err} }(query)
	}
	// Cap each family while gathering; apply the shared cap only after
	// interleaving so the first responder cannot crowd out the other family.
	var families [2][]string
	pool := func() []string {
		var ips []string
		for i := 0; i < max(len(families[0]), len(families[1])); i++ {
			for _, family := range families {
				if i < len(family) {
					ips = append(ips, family[i])
				}
			}
		}
		return ips[:min(6, len(ips))]
	}
	ttl := 5 * time.Minute
	seen := map[string]bool{}
	var failures []error
	var settle <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for range queries {
		select {
		case <-ctx.Done():
			if len(seen) > 0 {
				return pool(), ttl, nil
			}
			return nil, 0, ctx.Err()
		case <-settle:
			return pool(), ttl, nil
		case r := <-results:
			if r.err != nil {
				failures = append(failures, r.err)
				continue
			}
			if len(r.ips) == 0 {
				continue
			}
			ttl = min(ttl, r.ttl)
			for _, ip := range r.ips {
				family := 0
				if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() == nil {
					family = 1
				}
				if !seen[ip] && len(families[family]) < 6 {
					seen[ip] = true
					families[family] = append(families[family], ip)
				}
			}
			if timer == nil {
				timer = time.NewTimer(200 * time.Millisecond)
				settle = timer.C
			}
		}
	}
	if len(seen) == 0 {
		if len(failures) == 0 {
			return nil, 0, errors.New("no usable DNS answers")
		}
		return nil, 0, fmt.Errorf("no usable DNS answers: %w", errors.Join(failures...))
	}
	return pool(), ttl, nil
}

func (d *Resolver) queryDNS(ctx context.Context, provider, ip, path, host string, kind uint16) ([]string, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	t := d.newDoHTransport(net.JoinHostPort(ip, "443"))
	defer t.CloseIdleConnections()
	client := &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return exchangeDoH(ctx, client, "https://"+provider+path, host, kind)
}

// Dial only the supplied IP; URL hostname still supplies TLS SNI and certificate
// verification. No proxy, system DNS, custom trust roots or insecure TLS flags.
func (d *Resolver) newDoHTransport(address string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		if d.dialer != nil {
			return d.dialer.DialStream(ctx, address)
		}
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", address)
	}}
}

func exchangeDoH(ctx context.Context, client *http.Client, endpoint, host string, kind uint16) ([]string, time.Duration, error) {
	packet, err := newDNSQuery(host, kind)
	if err != nil {
		return nil, 0, err
	}
	r, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(packet))
	if err != nil {
		return nil, 0, err
	}
	r.Header.Set("Accept", "application/dns-message")
	r.Header.Set("Content-Type", "application/dns-message")
	resp, err := client.Do(r)
	if err != nil {
		return nil, 0, applog.SafeError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, 0, fmt.Errorf("DNS HTTP %d", resp.StatusCode)
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/dns-message" {
		return nil, 0, fmt.Errorf("invalid DoH content type")
	}
	reply, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return nil, 0, err
	}
	if len(reply) > 65535 {
		return nil, 0, fmt.Errorf("oversized DoH response")
	}
	return parseDNSReply(packet, reply)
}

func dnsAddresses(answer dnsAnswer) ([]string, time.Duration, error) {
	if answer.Status != 0 {
		return nil, 0, fmt.Errorf("DNS status %d", answer.Status)
	}
	ips := []string{}
	ttl := 300
	for _, a := range answer.Answer {
		// An address is usable only while every alias leading to it remains valid.
		if a.Type == 5 {
			if a.TTL < ttl {
				ttl = a.TTL
			}
			continue
		}
		if a.Type != int(dnsTypeA) && a.Type != int(dnsTypeAAAA) {
			continue
		}
		ip := net.ParseIP(a.Data)
		if !usableDirectIP(ip) || (a.Type == int(dnsTypeA)) != (ip.To4() != nil) {
			continue
		}
		ips = append(ips, ip.String())
		if a.TTL < ttl {
			ttl = a.TTL
		}
	}
	if len(ips) == 0 {
		return nil, 0, fmt.Errorf("DNS 未返回可用的公网 IP 地址")
	}
	if ttl < 0 {
		ttl = 0
	}
	return ips, time.Duration(ttl) * time.Second, nil
}

func (d *Resolver) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := d.lookup(ctx, host)
	if err != nil {
		return nil, upstreamrequest.AtStage("dns", nil, err)
	}
	dialer := d.dialer
	if dialer == nil {
		dialer = &transport.TCPDialer{Dialer: net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}}
	}
	return dialResolvedIPs(ctx, network, address, ips, dialer)
}
