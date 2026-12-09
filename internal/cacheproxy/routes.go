package cacheproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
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
		if visited[r.URL.String()] {
			return nil, errors.New("video redirect revisits HTTP resource")
		}
		visited[r.URL.String()] = true
		resp, err := s.resourceResponse(r, attempts)
		if err != nil {
			return nil, err
		}
		if !IsSongRedirect(resp.StatusCode) && resp.StatusCode != http.StatusSeeOther {
			return resp, nil
		}
		resp.Body.Close()
		u, err := resp.Location()
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" {
			return nil, errors.New("invalid video redirect")
		}
		next, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		v, err := s.parse(next)
		// The task's validated URL remains trusted even when the live API
		// registry has expired. This does not grant inbound host membership.
		if err != nil || (v.host != original.host && !s.resourceHostAllowed(v.host)) || v.key != original.key || v.size != original.size {
			return nil, errors.New("video redirect changed resource or host")
		}
		if sample := attempts.sample; sample != nil && sample.target.ip != "" && v.host != sample.target.host {
			return nil, errors.New("指定线路的资源重定向到了其他主机")
		}
		next, err = s.routeRequest(r.Context(), v)
		if err != nil {
			return nil, err
		}
		if attempts.redirects >= 5 {
			return nil, errTooManyVideoRedirects
		}
		if attempts.urlRetryAt != nil {
			if until := attempts.urlRetryAt(v); until.After(time.Now()) {
				attempts.retryAt = earlier(attempts.retryAt, until)
				return nil, errors.New("redirect target is in backoff")
			}
		}
		attempts.redirects++
		next.Header = r.Header.Clone()
		// Entity conditions belong to the original target URI. The final
		// response is checked against the resource's bound endpoint and ETag.
		next.Header.Del("If-Match")
		r = next
	}
}

// Each target keeps its own candidate cursor during one pass.
type resourceCandidates struct {
	target     string
	path       string // Current candidate identity within this URL.
	transports []http.RoundTripper
	attempts   *upstreamrequest.Attempts
	err        error
	more       bool // The selected path had untried siblings at selection time.
	tried      map[string]bool
	used       int
	soleIP     string
	ordinary   *networkAttempt
}
type resourceAttempts struct {
	block            useBlockID // zero for requests outside a business block
	routing          *blockRouting
	targets          map[string]*resourceCandidates
	redirects        int // Shared by one pass over this URL and its targets.
	fallbackDeadline func() time.Time
	needBy           func() time.Time
	paths            map[methodKey]retryBackoff // Block-owned availability of individual URL/transport pairs.
	retryAt          time.Time                  // Earliest time a cooling method may be retried.
	persistent       bool
	reselectSource   func() bool           // Yield to the block executor when another source is ready.
	urlRetryAt       func(video) time.Time // Block-owned URL cooldown, including redirect targets.
	rejectedURL      string                // Validated endpoint that returned 403, 404 or 410.
	sample           *blockSample
}

type blockSample struct {
	target  routeKey
	visited map[routeKey]bool // One sample, including its redirect chain.
	manual  bool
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
	candidates := &resourceCandidates{target: key, transports: transports, attempts: upstreamrequest.NewAttempts(len(transports))}
	attempts.targets[key] = candidates
	return candidates
}

// The cursor survives header validation and body reads, including the first
// response handed to the streaming worker. It is private to one range, not a
// route cache or health ranking. Close owns cancellation of a successful body.
type resourceBody struct {
	io.ReadCloser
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
		transport, remaining, observation, ok := s.nextResourceAttempt(r, attempts, candidates)
		candidates.more = ok && remaining > 1
		if !ok {
			if candidates.err != nil && len(failures) == 0 {
				failures = append(failures, candidates.err)
			}
			break
		}
		candidates.err = nil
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
		if observation != nil && observation.history.direct && !observation.reserved {
			ctx = observation.trace(ctx, s.notifyBlockObservation)
		}
		if s.cfg.BeginResourceLoad != nil {
			endLoad, endRequest := s.cfg.BeginResourceLoad(), release
			release = sync.OnceFunc(func() { endLoad(); endRequest() })
		}
		request := r.Clone(ctx)
		if observation != nil && observation.history.direct && attempts.block.key != "" {
			release = s.trackBlockRoute(attempts.block, observation, release)
		}
		resp, err := attemptClient.Do(request)
		if err == nil && resp.StatusCode < 500 {
			closeBody := sync.OnceValue(resp.Body.Close)
			stopBody := context.AfterFunc(ctx, func() { closeBody() })
			resp.Body = &resourceBody{ReadCloser: resp.Body, cancel: cancel, ctx: ctx, stopBody: stopBody, closeBody: closeBody, attempts: attempts, release: release, observation: observation}
			return resp, nil
		}
		sharedUntil := observation.finish(0, upstreamrequest.AttemptError(ctx, err))
		if r.Context().Err() == nil {
			attempts.failedPath(candidates, sharedUntil)
		}
		if err == nil {
			err = fmt.Errorf("upstream status %d", resp.StatusCode)
			resp.Body.Close()
		}
		err = upstreamrequest.AttemptError(ctx, err)
		cancel()
		observation.release()
		release()
		candidates.err = err
		failures = append(failures, applog.SafeError(err))
	}
	if len(failures) == 0 {
		return nil, errors.New("no executable resource channel")
	}
	return nil, errors.Join(failures...)
}
