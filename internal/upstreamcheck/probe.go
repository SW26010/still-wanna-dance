package upstreamcheck

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sync"
	"time"

	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/playbacksource"
	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/videometa"
)

const MaxCatalogBytes int64 = 16 << 20

var ErrCatalogTooLarge = errors.New("清单过大")

type videoSample struct {
	url, host, checksum string
	size                int64
}

func parseSample(target string) (videoSample, error) {
	u, err := url.Parse(target)
	if err != nil {
		return videoSample{}, errors.New("unsupported video URL")
	}
	meta, err := videometa.ValidateURL(u, 2<<30)
	if err != nil {
		return videoSample{}, err
	}
	u.Scheme = upstreamrequest.ResourceScheme
	return videoSample{u.String(), u.Host, meta.Checksum, meta.Size}, nil
}

type timing struct {
	mu     sync.Mutex
	stage  string
	scheme string
	first  time.Time
}

type timingSnapshot struct {
	finished time.Time
	first    time.Time
	stage    string
	scheme   string
}

func (t *timing) set(s string) { t.mu.Lock(); t.stage = s; t.mu.Unlock() }
func (t *timing) snapshot() timingSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	return timingSnapshot{finished: time.Now(), first: t.first, stage: t.stage, scheme: t.scheme}
}

// The probe supplies its own start boundary: one API request or a resource chain.
func (o *observation) finishTiming(started time.Time, s timingSnapshot) {
	o.at = s.finished
	o.duration = s.finished.Sub(started)
	o.stage = s.stage
	o.scheme = s.scheme
	o.responded = !s.first.IsZero()
	if !s.first.IsZero() {
		o.latency = s.first.Sub(started)
	}
}
func doProbeRequest(ctx context.Context, client *http.Client, target, byteRange string) (*http.Response, *timing, error) {
	t := &timing{stage: "connect"}
	trace := &httptrace.ClientTrace{TLSHandshakeStart: func() { t.set("tls") }, TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
		if err == nil {
			t.set("headers")
		}
	}, GotConn: func(httptrace.GotConnInfo) { t.set("headers") }, GotFirstResponseByte: func() {
		t.mu.Lock()
		t.first = time.Now()
		t.mu.Unlock()
	}}
	r, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, target, nil)
	if err != nil {
		return nil, t, err
	}
	t.scheme = r.URL.Scheme
	if byteRange != "" {
		r.Header.Set("Range", byteRange)
		r.Header.Set("Accept-Encoding", "identity")
	}
	resp, err := upstreamrequest.Do(client, r)
	if err == nil {
		t.mu.Lock()
		if t.first.IsZero() {
			t.first = time.Now()
		}
		t.stage = "headers"
		if resp.Request != nil {
			t.scheme = resp.Request.URL.Scheme
		}
		t.mu.Unlock()
	}
	return resp, t, err
}

// Probes use the same complete-attempt policy and fixed URL as real requests.
func probeRequests(parent context.Context, clients []*http.Client, timeout time.Duration, target string, run func(context.Context, *http.Client, string) observation) observation {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	started := time.Now()
	var last observation
	_, err := upstreamrequest.Fetch(ctx, target, clients, timeout,
		func(ctx context.Context, client *http.Client, target string) (struct{}, error) {
			offset := time.Since(started)
			last = run(ctx, client, target)
			if last.err != nil {
				last.err = upstreamrequest.AttemptError(ctx, last.err)
				last.state = errorState(last.err)
			}
			if last.responded {
				last.latency += offset
			}
			if last.state == "available" || last.state == "redirect" {
				return struct{}{}, nil
			}
			if last.err != nil {
				return struct{}{}, last.err
			}
			return struct{}{}, errors.New(last.state)
		})
	if last.state == "" {
		last.state, last.err, last.at = errorState(err), err, time.Now()
	}
	last.duration = time.Since(started)
	return last
}
func errorState(err error) string {
	if errors.Is(err, upstreamrequest.ErrCapacity) {
		return "local_capacity"
	}
	if errors.Is(err, upstreamrequest.ErrRetired) {
		return "runtime_retired"
	}
	if errors.Is(err, upstreamrequest.ErrUnavailable) {
		return "channel_unavailable"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	return "network_error"
}

func localObservation(state string) bool {
	return state == "canceled" || state == "local_capacity" || state == "runtime_retired" || state == "channel_unavailable"
}
func httpState(code int) string {
	if code == 524 {
		return "origin_timeout"
	}
	if code >= 500 {
		return "upstream_error"
	}
	if code == 401 || code == 403 || code == 429 {
		return "restricted"
	}
	return "http_error"
}

type catalogRead int

const (
	catalogStructure catalogRead = iota
	catalogFull
)

func readCatalogData(parent context.Context, paths CatalogPaths, p Policy, target string, mode catalogRead) (o observation, id int64, result CatalogResponse, attempts int) {
	var invalid CatalogResponse
	var invalidObservation observation
	elapsed := paths.Check.Duration
	attempt := func(ctx context.Context, client *http.Client, target string) observation {
		attempts++
		var current observation
		current, id, result = probeCatalogDataAt(ctx, client, p, target, mode)
		if current.responded {
			current.latency += elapsed
		}
		if result.Err != nil {
			invalid, invalidObservation = result, current
		}
		return current
	}
	o = probeRequests(parent, paths.Clients, p.RequestTimeout, target, attempt)
	// An expired DNS lease can invalidate just the first IP. Fallbacks checks
	// that the original channel is still active before returning other paths.
	if paths.Fallbacks != nil && o.state != "available" && parent.Err() == nil &&
		(o.state == "channel_unavailable" || !localObservation(o.state)) {
		if more := paths.Fallbacks(); len(more) != 0 {
			elapsed += o.duration
			o = probeRequests(parent, more, p.RequestTimeout, target, attempt)
		}
	}
	o.duration += elapsed
	// Keep the validation error and total retry duration if later paths fail.
	if o.state != "available" && result.Err == nil && invalid.Err != nil && parent.Err() == nil && !localObservation(o.state) {
		invalidObservation.duration = o.duration
		o, result = invalidObservation, invalid
	}
	if result.Err != nil {
		o.err = result.Err
	}
	o.op, o.route = Catalog, catalogmeta.UdonRoute
	return
}

// A stream decoder can stop at a syntax error or wrap a transport failure.
// Keep the original read error separate from validation errors.
type catalogBody struct {
	io.LimitedReader
	err error
}

func (b *catalogBody) Read(p []byte) (int, error) {
	n, err := b.LimitedReader.Read(p)
	if err != nil && err != io.EOF {
		b.err = err
	}
	return n, err
}

func probeCatalogDataAt(parent context.Context, client *http.Client, p Policy, target string, mode catalogRead) (o observation, id int64, result CatalogResponse) {
	ctx, cancel := context.WithTimeout(parent, p.RequestTimeout)
	defer cancel()
	started := time.Now()
	resp, t, err := doProbeRequest(ctx, client, target, "")
	defer func() { o.finishTiming(started, t.snapshot()) }()
	if err != nil {
		o.state, o.err = errorState(err), err
		return
	}
	defer resp.Body.Close()
	o.http = resp.StatusCode
	if resp.StatusCode != 200 {
		o.state = httpState(resp.StatusCode)
		return
	}
	t.set("body")
	body := &catalogBody{LimitedReader: io.LimitedReader{R: resp.Body, N: MaxCatalogBytes + 1}}
	if mode == catalogStructure {
		o.catalogTime, result.Err = catalogmeta.ReadRevision(body)
		if result.Err != nil && body.err == nil {
			// Apply the same size limit even if decoding failed early.
			_, _ = io.Copy(io.Discard, body)
		}
	} else {
		data, err := io.ReadAll(body)
		if err == nil && body.N > 0 {
			result, o.catalogTime = ParseCatalogResponse(data)
		}
	}
	o.bytes = MaxCatalogBytes + 1 - body.N
	if body.err != nil {
		o.state, o.err = errorState(body.err), body.err
		o.catalogTime, result = "", CatalogResponse{}
		return
	}
	if body.N == 0 {
		o.catalogTime = ""
		result.Err = ErrCatalogTooLarge
	}
	if result.Err != nil {
		o.state = "invalid"
		return
	}
	o.state = "available"
	if mode == catalogFull {
		songs := result.Catalog.Songs
		id = songs[rand.IntN(len(songs))].ID
	}
	return
}

func probePlayback(parent context.Context, client *http.Client, p Policy, id int64, r route, alternatives ...*http.Client) (o observation, sample *videoSample) {
	o, sample, _ = probePlaybackResponse(parent, client, p, id, r, alternatives...)
	return
}

func probePlaybackResponse(parent context.Context, client *http.Client, p Policy, id int64, r route, alternatives ...*http.Client) (o observation, sample *videoSample, result PlaybackURLResponse) {
	return probePlaybackPaths(parent, append([]*http.Client{client}, alternatives...), p, id, r)
}

func probePlaybackPaths(parent context.Context, clients []*http.Client, p Policy, id int64, r route) (observation, *videoSample, PlaybackURLResponse) {
	target := r.SongURL(apiBase, id)
	type attempt struct {
		observation observation
		sample      *videoSample
		response    PlaybackURLResponse
	}
	var firstHTTPFailure observation
	var rememberHTTPFailure sync.Once
	started := time.Now()
	got, err := playbacksource.ReadPaths(parent, clients, p.RequestTimeout, func(ctx context.Context, client *http.Client) (attempt, error) {
		offset := time.Since(started)
		o, sample, response := probePlaybackAt(ctx, client, id, r, target)
		if o.responded {
			o.latency += offset
		}
		result := attempt{o, sample, response}
		if o.state == "available" {
			return result, nil
		}
		if o.http != 0 && ctx.Err() == nil {
			rememberHTTPFailure.Do(func() { firstHTTPFailure = o })
		}
		if o.err != nil {
			return result, o.err
		}
		return result, errors.New(o.state)
	})
	o := got.observation
	if o.state == "" {
		// ReadPaths has drained its workers. Report the received response
		// alongside the overall deadline and elapsed time.
		if firstHTTPFailure.http != 0 && errors.Is(err, context.DeadlineExceeded) {
			o = firstHTTPFailure
		} else {
			o.state, o.at = errorState(err), time.Now()
		}
		o.err = err
	}
	o.op, o.route, o.songID = PlaybackURL, r.ID, id
	o.duration = time.Since(started)
	return o, got.sample, got.response
}

// ReadPaths owns the request deadline shared by all playback probes.
func probePlaybackAt(ctx context.Context, client *http.Client, id int64, r route, target string) (o observation, sample *videoSample, result PlaybackURLResponse) {
	o = observation{op: PlaybackURL, route: r.ID, songID: id}
	started := time.Now()
	resp, t, err := doProbeRequest(ctx, client, target, "")
	defer func() {
		o.finishTiming(started, t.snapshot())
		if o.state == "available" {
			result.QueryStartedAt, result.ObservedAt = started, o.at
		}
	}()
	if err != nil {
		o.state, o.err = errorState(err), err
		return
	}
	defer resp.Body.Close()
	o.http = resp.StatusCode
	if !videometa.IsPlaybackRedirect(resp.StatusCode) {
		o.state = httpState(resp.StatusCode)
		return
	}
	u, meta, err := videometa.PlaybackLocation(resp, 2<<30)
	if err != nil {
		o.state = "invalid"
		return
	}
	resourceURL := *u
	resourceURL.Scheme = upstreamrequest.ResourceScheme
	s := videoSample{resourceURL.String(), u.Host, meta.Checksum, meta.Size}
	o.state = "available"
	o.resourceHost = s.host
	o.resourceSource = upstreamrequest.ResourceSource{API: target, Node: r.Node, SongID: id, ResourceURL: u.String(), Domain: u.Host, Path: u.Path}
	result = PlaybackURLResponse{SongID: id, URL: u.String(), API: apiBase + "/Api/Songs/play", Node: r.Node}
	return o, &s, result
}

func probeResource(parent context.Context, client *http.Client, p Policy, id int64, s videoSample) (o observation) {
	return probeResourceMode(parent, client, p, id, s, true)
}

func probeResourceMode(parent context.Context, client *http.Client, p Policy, id int64, s videoSample, throughput bool) (o observation) {
	return probeResourcePaths(parent, []*http.Client{client}, p, id, s, throughput)
}

func probeResourcePaths(parent context.Context, clients []*http.Client, p Policy, id int64, s videoSample, throughput bool) (o observation) {
	ctx, cancel := context.WithTimeout(parent, p.RequestTimeout+p.ResourceTimeout)
	defer cancel()
	started := time.Now()
	defer func() {
		o.op, o.route, o.songID = Resource, s.host, id
		o.duration = time.Since(started)
	}()
	u, err := url.Parse(s.url)
	if err != nil {
		o.state, o.err = "invalid", err
		return
	}
	u.Scheme = upstreamrequest.ResourceScheme
	s.url = u.String()
	// Samples and validated redirects execute over HTTP. Reject revisits as
	// redirect loops instead of giving the same endpoint a new attempt budget.
	visited := make(map[string]bool)
	for redirects := 0; redirects <= 3; redirects++ {
		if visited[s.url] {
			o.state, o.latency = "invalid", 0
			return
		}
		visited[s.url] = true
		var next string
		offset := time.Since(started)
		o = probeRequests(ctx, clients, p.RequestTimeout+p.ResourceTimeout, s.url, func(ctx context.Context, client *http.Client, target string) observation {
			current := s
			current.url = target
			var result observation
			result, next = probeResourceAt(ctx, client, p, id, current, throughput)
			return result
		})
		if o.state != "redirect" {
			if o.responded {
				o.latency += offset
			}
			return
		}
		s.url = next
	}
	o.state, o.latency = "invalid", 0
	return
}

func probeResourceAt(ctx context.Context, client *http.Client, p Policy, id int64, s videoSample, throughput bool) (o observation, redirect string) {
	o = observation{op: Resource, route: s.host, songID: id}
	started := time.Now()
	n := min(s.size, p.ResourceMaxBytes)
	if !throughput {
		n = 1
	}
	resp, t, err := doProbeRequest(ctx, client, s.url, fmt.Sprintf("bytes=0-%d", n-1))
	var finalResponse bool
	defer func() {
		snapshot := t.snapshot()
		if !finalResponse {
			// A rejected redirect or transport failure has no final resource
			// response. Do not report a redirect's first byte as its latency.
			snapshot.first = time.Time{}
		}
		o.finishTiming(started, snapshot)
	}()
	if err != nil {
		o.state, o.err = errorState(err), err
		return
	}
	o.http = resp.StatusCode
	if resp.StatusCode == 301 || resp.StatusCode == 302 || resp.StatusCode == 303 || resp.StatusCode == 307 || resp.StatusCode == 308 {
		resp.Body.Close()
		next, err := resp.Location()
		if err != nil {
			o.state = "invalid"
			return
		}
		v, err := parseSample(next.String())
		if err != nil || v.host != s.host || v.size != s.size || v.checksum != s.checksum {
			o.state = "invalid"
			return
		}
		o.state = "redirect"
		return o, v.url
	}
	// Resource latency runs from the initial request to the final resource
	// response's first byte, including all preceding redirect requests.
	finalResponse = true
	if resp.StatusCode != 206 {
		resp.Body.Close()
		o.state = httpState(resp.StatusCode)
		return
	}
	if resp.Header.Get("Content-Range") != fmt.Sprintf("bytes 0-%d/%d", n-1, s.size) || (resp.ContentLength > 0 && resp.ContentLength != n) || (resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity") {
		resp.Body.Close()
		o.state = "invalid"
		return
	}
	t.set("body")
	if !throughput {
		var first [1]byte
		_, err = io.ReadFull(resp.Body, first[:])
		resp.Body.Close()
		if err != nil {
			o.state, o.err = errorState(err), err
			return
		}
		o.state = "available"
		return
	}
	o.bytes, o.transferDuration, err = readResourceSample(ctx, resp.Body, n, p.ResourceMaxBytes, p.ResourceTimeout)
	if err != nil {
		o.state, o.err = errorState(err), err
		return
	}
	o.state = "available"
	return
}
