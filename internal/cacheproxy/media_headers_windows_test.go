package cacheproxy

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
)

func TestTransientFileRefusalClassification(t *testing.T) {
	for _, err := range []error{
		windows.ERROR_SHARING_VIOLATION,
		windows.ERROR_ACCESS_DENIED,
		&os.PathError{Op: "open", Path: "video.mp4", Err: windows.ERROR_SHARING_VIOLATION},
		&os.LinkError{Op: "rename", Old: "a.mp4", New: "b.mp4", Err: windows.ERROR_ACCESS_DENIED},
	} {
		if !transientFileRefusal(err) {
			t.Errorf("transient refusal classified as persistent: %v", err)
		}
	}
	for _, err := range []error{
		nil,
		os.ErrNotExist,
		errInvalidCache,
		context.Canceled,
		context.DeadlineExceeded,
		errors.New("the disk was removed"),
		windows.ERROR_FILE_NOT_FOUND,
		windows.ERROR_PATH_NOT_FOUND,
	} {
		if transientFileRefusal(err) {
			t.Errorf("persistent error classified as transient: %v", err)
		}
	}
}

// TestHeadDuringPublicationRenameStaysAvailable hammers the rename
// transaction that publication uses while HEAD requests open the destination
// pathname. Windows transiently refuses those opens with ERROR_SHARING_VIOLATION
// or ERROR_ACCESS_DENIED (probe: artifacts/head-rename-probe); before the
// transient-refusal fallback the request answered 502 "video metadata
// unavailable", matching the failure signature recorded on 2026-11-15. The
// resolved size stays authoritative, so every answer must remain 200.
func TestHeadDuringPublicationRenameStaysAvailable(t *testing.T) {
	s, cfg := setup(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("HEAD reached upstream:", r.Method, r.URL)
	})
	v := parsedVideo(t, s, payload)
	final := cfg.videoFile(v.key)
	tmp := final + ".contend.tmp"

	var wg sync.WaitGroup
	done := make(chan struct{})
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			if err := os.WriteFile(tmp, []byte(payload), 0o600); err != nil {
				t.Error(err)
				return
			}
			if err := os.Rename(tmp, final); err != nil {
				// A HEAD handle can deny the replacement, and the attempt
				// still opens the transaction window that refuses readers.
				if !transientFileRefusal(err) {
					t.Error("unexpected rename failure:", err)
					return
				}
			}
		}
	})
	// Cleanup order keeps the writer stopped before tmp removal, so its
	// Rename cannot race the removal with ERROR_FILE_NOT_FOUND.
	t.Cleanup(func() {
		close(done)
		wg.Wait()
		os.Remove(tmp)
	})

	for range 300 {
		if w := request(s, "HEAD", videoURL(payload), nil); w.Code != http.StatusOK {
			t.Fatalf("HEAD during publication rename: got %d %q", w.Code, w.Body.String())
		}
	}
}
