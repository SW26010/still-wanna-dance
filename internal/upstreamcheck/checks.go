// Package upstreamcheck measures requests through caller-supplied HTTP clients.
// It has no candidate discovery, route recommendations, or observation history.
package upstreamcheck

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/playbacksource"
	"still-wanna-dance/internal/upstreamrequest"
)

type Operation string

const (
	Catalog     Operation = "catalog"
	PlaybackURL Operation = "playback_url"
	Resource    Operation = "resource"
)

type Policy struct {
	RequestTimeout   time.Duration
	ResourceMaxBytes int64
	ResourceTimeout  time.Duration
}

func DefaultPolicy() Policy { return Policy{30 * time.Second, 16 << 20, 3 * time.Second} }

// CatalogResponse carries a validated update, a successful version check,
// or a failure. An unchanged response never contains a partial catalog.
type CatalogResponse struct {
	Catalog   cacheproxy.Catalog
	Unchanged bool
	Err       error
}

// ParseCatalogResponse separates the observed time from the usable catalog.
// A valid timestamp can help diagnose a rejected response, never rank it.
func ParseCatalogResponse(body []byte) (CatalogResponse, string) {
	return readCatalogResponse(bytes.NewReader(body))
}

func readCatalogResponse(r io.Reader) (CatalogResponse, string) {
	c, err := cacheproxy.ReadCatalog(r)
	if err != nil {
		if _, timeErr := catalogmeta.ParseTime(c.Revision); timeErr != nil {
			c.Revision = ""
		}
		return CatalogResponse{Err: err}, c.Revision
	}
	return CatalogResponse{Catalog: c}, c.Revision
}

func (r CatalogResponse) Received() bool {
	return r.Unchanged || r.Err != nil || r.Catalog.Revision != ""
}

type PlaybackURLResponse struct {
	SongID                     int64
	URL, API, Node             string
	QueryStartedAt, ObservedAt time.Time
}

func (r PlaybackURLResponse) Observation() cacheproxy.PlaybackObservation {
	return cacheproxy.PlaybackObservation{SongID: r.SongID, URL: r.URL, Node: r.Node}
}

type Sample struct {
	URL, Host, Checksum string
	Size                int64
}

// Result describes this request, including bounded candidate retries.
type Result struct {
	Operation                           Operation
	Route, State, Stage, Scheme         string
	Err                                 error
	HTTP                                int
	ObservedAt                          time.Time
	Latency, Duration, TransferDuration time.Duration
	Responded                           bool
	Bytes, SongID                       int64
	CatalogTime, ResourceHost           string
	ResourceSource                      upstreamrequest.ResourceSource
}

func (o observation) result() Result {
	return Result{Operation: o.op, Route: o.route, State: o.state, Stage: o.stage, Scheme: o.scheme, Err: o.err,
		HTTP: o.http, ObservedAt: o.at, Latency: o.latency, Duration: o.duration, TransferDuration: o.transferDuration,
		Responded: o.responded, Bytes: o.bytes, SongID: o.songID, CatalogTime: o.catalogTime, ResourceHost: o.resourceHost, ResourceSource: o.resourceSource}
}
func (s videoSample) sample() Sample { return Sample{s.url, s.host, s.checksum, s.size} }

// ValidResourceSampleURL applies the same bounds used by resource probes.
func ValidResourceSampleURL(target string) bool {
	_, err := parseSample(target)
	return err == nil
}

// CatalogPaths holds the paths available for one business read. A cold
// direct read can reuse a probe and discover additional measured paths if
// the first one fails to supply a valid update.
type CatalogPaths struct {
	Clients   []*http.Client
	Check     Result
	Fallbacks func() []*http.Client
}

// ProbeCatalog measures the complete response without materializing songs.
// For a subsequent update, start on the successful path and keep its fallbacks.
func ProbeCatalog(ctx context.Context, clients []*http.Client, p Policy, target string) (Result, []*http.Client) {
	o, _, _, attempts := readCatalogData(ctx, CatalogPaths{Clients: clients}, p, target, catalogStructure)
	if o.state != "available" {
		return o.result(), nil
	}
	return o.result(), clients[attempts-1:]
}

// ReadValidated accepts a path only after full song metadata validation.
func (paths CatalogPaths) ReadValidated(ctx context.Context, p Policy, target string) (Result, int64, CatalogResponse) {
	o, id, response, _ := readCatalogData(ctx, paths, p, target, catalogFull)
	return o.result(), id, response
}

// CatalogFailure describes a request that ended before a candidate supplied a response.
func CatalogFailure(err error) Result {
	return Result{Operation: Catalog, Route: catalogmeta.UdonRoute, State: errorState(err), Err: err, ObservedAt: time.Now()}
}

func ProbePlayback(ctx context.Context, clients []*http.Client, p Policy, id int64, r playbacksource.Entry) (Result, *Sample, PlaybackURLResponse) {
	o, s, response := probePlaybackPaths(ctx, clients, p, id, r)
	if s == nil {
		return o.result(), nil, response
	}
	sample := s.sample()
	return o.result(), &sample, response
}
func ProbeResource(ctx context.Context, client *http.Client, p Policy, id int64, s Sample, throughput bool) Result {
	return probeResourceMode(ctx, client, p, id, videoSample{s.URL, s.Host, s.Checksum, s.Size}, throughput).result()
}
func ProbeResourcePaths(ctx context.Context, clients []*http.Client, p Policy, id int64, s Sample) Result {
	return probeResourcePaths(ctx, clients, p, id, videoSample{s.URL, s.Host, s.Checksum, s.Size}, false).result()
}
func requestClient(t http.RoundTripper) *http.Client {
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type route = playbacksource.Entry

var playbackRoutes = playbacksource.Entries()

const apiBase = playbacksource.DefaultBaseURL

type observation struct {
	err                 error
	scheme              string
	responded           bool
	resourceSource      upstreamrequest.ResourceSource
	resourceHost        string
	catalogTime         string
	op                  Operation
	route, state, stage string
	http                int
	at                  time.Time
	latency, duration   time.Duration
	transferDuration    time.Duration
	bytes               int64
	songID              int64
}
