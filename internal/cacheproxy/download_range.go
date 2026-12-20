package cacheproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"still-wanna-dance/internal/applog"
)

func (s *Server) readRange(ctx context.Context, flight *flight, block int64, ready func(), needBy func() time.Time) error {
	download := flight.ranges
	s.retentionMu.Lock()
	v := download.video
	s.retentionMu.Unlock()
	return s.readRangeAt(ctx, flight, block, v, ready, &resourceAttempts{block: useBlockID{v.key, block}, needBy: needBy, fallbackDeadline: func() time.Time { return sourceDeadline(needBy()) }})
}

// One pass over the eligible routes for a validated URL.
func (s *Server) readRangeAt(ctx context.Context, flight *flight, block int64, v video, ready func(), attempts *resourceAttempts) error {
	transfer := rangeTransfer{s: s, f: flight, original: v, block: block, start: block * s.cfg.BlockSize, size: blockBytes(v.size, block, s.cfg.BlockSize), ready: ready}
	var buf []byte
	defer func() { s.releaseRangeBuffer(buf) }()
	source := v
	var alternate video // A completed race may have reached a different final URL.
	for {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		runCtx := ctx
		var race *rangeRace
		if attempts.routing != nil && !attempts.routing.raced {
			runCtx, race = transfer.newRace(ctx, attempts)
			attempts.race = race
		}
		result := transfer.fetch(runCtx, source, &buf, attempts)
		if race != nil {
			alternate, result.err = race.wait(result)
			race.cancel()
			attempts.race = nil
		}
		if transfer.finished {
			return transfer.writeErr
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if errors.Is(result.err, errReselectSource) {
			return result.err
		}
		if result.source.host != "" && !attempts.urlRejected(result.source) {
			source = result.source
			continue
		}
		if alternate.host == "" || attempts.urlRejected(alternate) {
			return fmt.Errorf("%w: range %d-%d: %w", errUpstreamDownload, transfer.start, transfer.start+transfer.size-1, applog.SafeError(result.err))
		}
		source, alternate = alternate, video{}
	}
}

type rangeTransfer struct {
	cancel             context.CancelFunc
	s                  *Server
	f                  *flight
	original           video // Redirect validation remains anchored to the authorized entry URL.
	block, start, size int64
	ready              func()
	mu                 sync.Mutex // Both validated responses may reach publication at the same time.
	finished           bool
	delivered          time.Time
	writeErr           error
}

type rangeAttemptResult struct {
	source    video // Actual target whose remaining paths may be tried serially.
	err       error
	bodyBytes int64
	ended     time.Time
}

func (t *rangeTransfer) fetch(ctx context.Context, v video, buffer *[]byte, attempts *resourceAttempts) rangeAttemptResult {
	defer func() {
		// Cancellation or redirect validation can finish the branch before the
		// HTTP layer consumes a reserved transport.
		if c := attempts.reserved; c != nil {
			t.s.cfg.DownloadRoutes.release(routeKey{c.Host, c.IP})
			attempts.reserved = nil
		}
	}()
	blockVideo := v
	received, bodyStarted := false, false
	var sharedUntil time.Time
	var n int64
	s, flight, block := t.s, t.f, t.block
	start, end := t.start, t.start+t.size
	download := flight.ranges
	err := func() (result error) {
		req, err := s.routeRequest(ctx, blockVideo)
		if err != nil {
			return err
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
		if etag := download.etagFor(blockVideo); etag != "" {
			req.Header.Set("If-Match", etag)
		}
		resp, err := s.videoResponse(req, t.original, attempts)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body := resp.Body.(*resourceBody)
		observation := body.observation
		defer func() {
			if result == nil {
				return
			}
			if bodyStarted && (errors.Is(result, errUpstreamDownload) || errors.Is(result, io.ErrUnexpectedEOF)) {
				result = body.trace.Failure("body", result)
				sharedUntil = observation.finish(n, result)
			} else {
				observation.finishResult(n, result, resp.StatusCode)
			}
		}()
		stop := context.AfterFunc(ctx, func() { body.Close() })
		defer stop()
		if resp.Request != nil {
			selected, err := s.parse(resp.Request)
			if err != nil || selected.key != v.key || selected.size != v.size {
				return errors.New("invalid final range endpoint")
			}
			blockVideo.host, blockVideo.path, blockVideo.query = selected.host, selected.path, selected.query
		}
		received = true
		flight.log.Debug("已取得上游响应", "event_name", "upstream_response", "upstream_host", blockVideo.host, "status", resp.StatusCode, "content_length", resp.ContentLength)
		if err := validateRangeResponse(resp, start, end, v.size); err != nil {
			switch resp.StatusCode {
			case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
				if attempts.persistent {
					attempts.rejectURL(blockVideo.requestURL())
				}
			}
			if errors.Is(err, errRangeUnsupported) {
				flight.log.Warn("上游不支持所需 Range", "event_name", "range_unsupported", "upstream_host", blockVideo.host, "status", resp.StatusCode, "block", block)
			}
			return body.trace.Failure("headers", err)
		}
		etag := resp.Header.Get("ETag")
		if bound := download.etagFor(blockVideo); bound != "" && bound != etag {
			return errRangeEntityChanged
		}
		flight.progress.setHost(blockVideo.host)
		bodyStarted = true
		reader := contextReader{ctx, progressReader{upstreamReader{body}, flight.progress}}
		if flight.discard {
			// Stream into io.Discard's small reusable buffer; never allocate
			// a block-sized buffer, spool, or whole-video checksum state.
			n, err = io.Copy(io.Discard, io.LimitReader(reader, end-start+1))
		} else {
			if *buffer == nil {
				*buffer = s.rangeBuffer()
			}
			var data []byte
			data, err = readRangeBlock(reader, (*buffer)[:end-start+1])
			n = int64(len(data))
		}
		if err != nil {
			return err
		}
		if n < end-start {
			return io.ErrUnexpectedEOF
		}
		if n > end-start {
			return errors.New("oversized range response")
		}
		return t.publish(ctx, blockVideo, etag, *buffer, observation)
	}()
	if err != nil && ctx.Err() == nil && received && !attempts.urlRejected(blockVideo) {
		req, requestErr := s.routeRequest(ctx, blockVideo)
		if requestErr == nil {
			candidate := s.candidates(req, attempts)
			attempts.failedPath(candidate, sharedUntil)
			candidate.err = err
			candidate.attempts.RetrySingle = bodyStarted && !attempts.persistent
		}
	}
	if !received {
		if target := attempts.yieldedTarget; target != nil {
			attempts.yieldedTarget = nil
			blockVideo.host, blockVideo.path, blockVideo.query = target.Hostname(), target.Path, target.RawQuery
		} else {
			blockVideo = video{}
		}
	}
	return rangeAttemptResult{source: blockVideo, err: err, bodyBytes: n, ended: time.Now()}
}

// Only a complete, valid response can bind the entity and write this block.
func (t *rangeTransfer) publish(ctx context.Context, v video, etag string, data []byte, observation *networkAttempt) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return context.Canceled
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	s, f := t.s, t.f
	s.retentionMu.Lock()
	err := f.ranges.acceptEntity(v, etag)
	s.retentionMu.Unlock()
	if err != nil {
		return err
	}
	observation.finish(t.size, nil)
	t.finished = true
	if t.cancel != nil {
		// Both bodies have private buffers. Once this response is validated,
		// the other transport can stop even if the local write takes time.
		t.cancel()
	}
	if !f.discard {
		if _, err = f.spool.WriteAt(data[:t.size], t.start); err != nil {
			t.writeErr = err
			return nil // The owner returns writeErr; the complete network attempt was valid.
		}
		f.addresses.mu.Lock()
		f.addresses.recordLocked(v, true)
		f.addresses.mu.Unlock()
		s.notifyBlockStored(v.key)
	}
	f.ranges.finish(t.block)
	t.delivered = time.Now()
	t.ready()
	return nil
}

func (s *Server) releaseRangeBuffer(buf []byte) {
	if buf != nil {
		select {
		case s.rangeBuffers <- buf:
		default:
		}
	}
}

func (s *Server) rangeBuffer() []byte {
	select {
	case buffer := <-s.rangeBuffers:
		return buffer
	default:
		return make([]byte, s.cfg.BlockSize+1)
	}
}

// Mark errors at the network reader, before io.Copy combines source reads and
// local writes. Filesystem failures must never affect upstream route health.
type upstreamReader struct{ io.Reader }

func (r upstreamReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		err = fmt.Errorf("%w: %w", errUpstreamDownload, err)
	}
	return n, err
}
