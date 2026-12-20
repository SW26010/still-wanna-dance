package cacheproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/upstreamrequest"
)

var errReselectSource = errors.New("reselect block source before retry")

var errTooManyVideoRedirects = errors.New("too many video redirects")

func (v video) requestURL() string {
	u := url.URL{Scheme: upstreamrequest.ResourceScheme, Host: v.host, Path: v.path, RawQuery: v.query}
	return u.String()
}

func (s *Server) routeRequest(ctx context.Context, v video) (*http.Request, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, v.requestURL(), nil)
	if err == nil {
		r.Host = v.host
		r.Header.Set("Accept-Encoding", "identity")
	}
	return r, err
}

// Follow only validated video redirects. Rebuild every request through the
// origin transport using the fixed resource protocol.
// API requests retain the client's no-redirect policy so their Location can be
// parsed separately.
func (s *Server) videoResponse(r *http.Request, original video, attempts *resourceAttempts) (*http.Response, error) {
	visited := make(map[string]bool)
	for {
		visited[r.URL.String()] = true
		resp, err := s.resourceResponse(r, attempts)
		if err != nil {
			return nil, err
		}
		if !IsSongRedirect(resp.StatusCode) && resp.StatusCode != http.StatusSeeOther {
			return resp, nil
		}
		v, err := s.videoRedirect(resp, original, visited)
		if err != nil {
			return nil, err
		}
		if sample := attempts.sample; sample != nil && sample.target.ip != "" && v.host != sample.target.host {
			return nil, errors.New("指定线路的资源重定向到了其他主机")
		}
		next, err := s.routeRequest(r.Context(), v)
		if err != nil {
			return nil, err
		}
		if attempts.urlRetryAt != nil {
			if until := attempts.urlRetryAt(v); until.After(time.Now()) {
				attempts.retryAt = earlier(attempts.retryAt, until)
				return nil, errors.New("redirect target is in backoff")
			}
		}
		if attempts.urlRejected(v) {
			return nil, errors.New("redirect target is in backoff")
		}
		if attempts.redirectCount().Add(1) > 5 {
			return nil, errTooManyVideoRedirects
		}
		next.Header = r.Header.Clone()
		// Entity conditions belong to the original target URI. The final
		// response is checked against the resource's bound endpoint and ETag.
		next.Header.Del("If-Match")
		if race := attempts.activeRace(); race != nil {
			if err := race.followRedirect(next, attempts); err != nil {
				return nil, err
			}
		}
		r = next
	}
}

// Validate the redirect while its originating attempt still owns the response.
func (s *Server) videoRedirect(resp *http.Response, original video, visited map[string]bool) (v video, err error) {
	defer resp.Body.Close()
	defer func() {
		if err != nil {
			resp.Body.(*resourceBody).observation.finishResult(0, err, resp.StatusCode)
		}
	}()
	u, err := resp.Location()
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" {
		return video{}, errors.New("invalid video redirect")
	}
	next, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return video{}, err
	}
	v, err = s.parse(next)
	// The task's validated URL remains trusted even when the live API
	// registry has expired. This does not grant inbound host membership.
	if err != nil || (v.host != original.host && !s.resourceHostAllowed(v.host)) || v.key != original.key || v.size != original.size {
		return video{}, errors.New("video redirect changed resource or host")
	}
	if visited[v.requestURL()] {
		return video{}, errors.New("video redirect revisits HTTP resource")
	}
	return v, nil
}

// Each target keeps its own candidate cursor during one pass.
type resourceCandidates struct {
	*routeProgress
	target     string
	path       string // Current candidate identity within this URL.
	transports []http.RoundTripper
	attempts   *upstreamrequest.Attempts
	err        error
}

// Both legs of one URL pass select from the same routes. The current response
// and its error still belong to the individual leg.
type routeProgress struct {
	more     bool // The last selection left more paths to try in this pass.
	tried    map[string]bool
	used     int
	soleIP   string
	ordinary *networkAttempt
}

// A racing branch occupies one path. Its budget still accounts for all
// eligible paths that the block could try after this attempt.
type reservedRoute struct {
	upstreamrequest.Candidate
	remaining int // Includes this path.
}

type resourceAttempts struct {
	block            useBlockID // zero for requests outside a business block
	routing          *blockRouting
	race             *rangeRace     // Primary HTTP attempts report their lifetime to the block.
	reserved         *reservedRoute // Pinned transport already reserved for this hop.
	single           bool           // A racing branch never starts another candidate on failure.
	yieldedTarget    *url.URL       // Last failed HTTP dispatch yielded for serial retry by this branch.
	targets          map[string]*resourceCandidates
	redirects        *atomic.Int32 // Both branches charge redirect attempts to the same URL pass.
	fallbackDeadline func() time.Time
	needBy           func() time.Time
	paths            map[methodKey]retryBackoff // Block-owned availability of individual URL/transport pairs.
	retryAt          time.Time                  // Earliest time a cooling method may be retried.
	persistent       bool
	reselectSource   func() bool           // Yield to the block executor when another source is ready.
	urlRetryAt       func(video) time.Time // Block-owned URL cooldown, including redirect targets.
	rejectedURLs     []string              // Distinct validated endpoints that returned 403, 404 or 410.
	sample           *blockSample
}

func (a *resourceAttempts) redirectCount() *atomic.Int32 {
	if a.redirects == nil {
		a.redirects = new(atomic.Int32)
	}
	return a.redirects
}

func (a *resourceAttempts) urlRejected(v video) bool {
	if race := a.race; race != nil {
		race.mu.Lock()
		defer race.mu.Unlock()
		a = race.primary
	}
	return len(a.rejectedURLs) > 0 && slices.Contains(a.rejectedURLs, v.requestURL())
}

func (a *resourceAttempts) rejectURL(target string) {
	race := a.race
	if race != nil {
		race.mu.Lock()
		defer race.mu.Unlock()
		a = race.primary
	}
	if !slices.Contains(a.rejectedURLs, target) {
		a.rejectedURLs = append(a.rejectedURLs, target)
		if race != nil {
			race.notifyRedirectLocked()
		}
	}
}

type blockSample struct {
	target  routeKey
	visited map[routeKey]bool // One sample, including its redirect chain.
	manual  bool
	hints   []upstreamrequest.ProbeSpeeds
}

func (s *Server) candidates(r *http.Request, attempts *resourceAttempts) *resourceCandidates {
	if attempts.targets == nil {
		attempts.targets = make(map[string]*resourceCandidates)
	}
	target := *r.URL
	target.Scheme = upstreamrequest.ResourceScheme
	key := target.String()
	if candidates := attempts.targets[key]; candidates != nil {
		return candidates
	}
	var transports []http.RoundTripper
	if s.cfg.ResourceTransports != nil {
		transports = s.cfg.ResourceTransports(key)
	}
	if len(transports) == 0 {
		transports = []http.RoundTripper{s.client.Transport}
	}
	if !attempts.persistent {
		transports = transports[:min(upstreamrequest.MaxOperationCandidates, len(transports))]
	}
	transports = append([]http.RoundTripper(nil), transports...)
	var progress *routeProgress
	if race := attempts.activeRace(); race != nil {
		progress = race.progressFor(key)
	} else {
		progress = new(routeProgress)
	}
	candidates := &resourceCandidates{routeProgress: progress, target: key, transports: transports, attempts: upstreamrequest.NewAttempts(len(transports))}
	attempts.targets[key] = candidates
	return candidates
}

// The cursor survives header validation and body reads, including the first
// response handed to the streaming worker. It is private to one range, not a
// route cache or health ranking. Close owns cancellation of a successful body.
type resourceBody struct {
	io.ReadCloser
	trace       *upstreamrequest.RequestTrace
	cancel      context.CancelFunc
	ctx         context.Context
	stopBody    func() bool
	closeBody   func() error
	attempts    *resourceAttempts
	once        sync.Once
	err         error
	release     func()
	observation *networkAttempt
}

func (b *resourceBody) Close() error {
	b.once.Do(func() {
		if b.release != nil {
			defer b.release()
		}
		if b.stopBody != nil {
			b.stopBody()
		}
		b.cancel()
		b.err = b.closeBody()
		b.observation.release()
	})
	return b.err
}

func (b *resourceBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	return n, upstreamrequest.AttemptError(b.ctx, err)
}

func (s *Server) resourceResponse(r *http.Request, attempts *resourceAttempts) (*http.Response, error) {
	candidates := s.candidates(r, attempts)
	var failures []error
	// Header validation and body failures share the same candidate cursor.
	for {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if candidates.err != nil && attempts.reselectSource != nil && attempts.reselectSource() {
			return nil, errReselectSource
		}
		var transport http.RoundTripper
		var observation *networkAttempt
		var remaining int
		var ok bool
		if pinned := attempts.reserved; pinned != nil {
			attempts.reserved = nil
			transport, remaining, ok = pinned.Transport, pinned.remaining, true
			candidates.path = pinned.IP
			observation = &networkAttempt{history: s.cfg.DownloadRoutes, parent: r.Context(), key: routeKey{pinned.Host, pinned.IP}, reserved: true, started: time.Now(), source: "download"}
		} else {
			transport, remaining, observation, ok = s.nextResourceAttempt(r, attempts, candidates)
		}
		if !ok {
			if candidates.err != nil && len(failures) == 0 {
				failures = append(failures, candidates.err)
			}
			break
		}
		candidates.err = nil
		if race := attempts.activeRace(); race != nil {
			race.identified(observation, attempts.single)
		}
		release, err := s.requests.acquire(r.Context())
		if err != nil {
			observation.release()
			return nil, err
		}
		if transport == nil {
			observation.release()
			release()
			continue
		}
		if attempts.routing != nil {
			attempts.routing.dispatched = true
		}
		client := *s.client
		client.Transport = transport
		timeout := s.cfg.DownloadTimeout
		if observation != nil && observation.reserved && remaining > 1 {
			timeout = min(timeout, alternateIPLimit)
		}
		// Reserve time for a bounded number of fallbacks without shortening the retry cursor.
		headerShares := min(remaining, upstreamrequest.MaxOperationCandidates)
		ctx, attemptClient, cancel := upstreamrequest.NewAttempt(r.Context(), &client, timeout, headerShares, attempts.fallbackDeadline)
		var trace *upstreamrequest.RequestTrace
		if observation != nil {
			observation.mode = s.cfg.UpstreamMode
			trace = &observation.requestTrace
			ctx = observation.trace(ctx, s.notifyBlockObservation)
		} else {
			trace = new(upstreamrequest.RequestTrace)
			ctx = trace.Watch(ctx, nil)
		}
		if s.cfg.BeginResourceLoad != nil {
			endLoad, endRequest := s.cfg.BeginResourceLoad(), release
			release = sync.OnceFunc(func() { endLoad(); endRequest() })
		}
		request := r.Clone(ctx)
		if observation != nil && observation.history.direct && attempts.block.key != "" {
			release = s.trackBlockRoute(attempts.block, observation, release)
		}
		// The watcher sees the cursor only while this request owns it. Closing
		// the body, including redirect bodies, joins it before selecting again.
		var stopWatch func()
		if race := attempts.race; race != nil && observation != nil && !attempts.single && !attempts.routing.raced {
			stopWatch = race.watch(request, observation, candidates)
		}
		resp, err := attemptClient.Do(request)
		if err == nil && resp.StatusCode < 500 {
			if stopWatch != nil {
				releaseRequest := release
				release = func() { stopWatch(); releaseRequest() }
			}
			closeBody := sync.OnceValue(resp.Body.Close)
			stopBody := context.AfterFunc(ctx, func() { closeBody() })
			resp.Body = &resourceBody{ReadCloser: resp.Body, trace: trace, cancel: cancel, ctx: ctx, stopBody: stopBody, closeBody: closeBody, attempts: attempts, release: release, observation: observation}
			return resp, nil
		}
		if stopWatch != nil {
			stopWatch()
		}
		err = trace.Failure("", applog.SafeError(upstreamrequest.AttemptError(ctx, err)))
		status := 0
		if err == nil {
			status = resp.StatusCode
			err = trace.Failure("headers", fmt.Errorf("upstream status %d", status))
		}
		sharedUntil := observation.finishResult(0, err, status)
		if r.Context().Err() == nil {
			attempts.failedPath(candidates, sharedUntil)
		}
		if status != 0 {
			resp.Body.Close()
		}
		cancel()
		observation.release()
		release()
		candidates.err = err
		failures = append(failures, err)
		if attempts.single || attempts.race != nil && attempts.routing.raced {
			attempts.yieldedTarget = r.URL
			break
		}
	}
	if len(failures) == 0 {
		return nil, errors.New("no executable resource channel")
	}
	return nil, errors.Join(failures...)
}
