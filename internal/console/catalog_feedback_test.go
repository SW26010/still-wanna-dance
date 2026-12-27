package console

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/upstreamcheck"
)

func TestUdonRecoveryClearsPreviousFailure(t *testing.T) {
	for _, entry := range []string{"inventory", "batch", "background"} {
		t.Run(entry, func(t *testing.T) {
			c := testConsole(t)
			if usable, err := c.syncCatalog(t.Context(), monitorNames("20261031000000", "local")); !usable || err != nil {
				t.Fatal("could not establish existing catalog", usable, err)
			}
			bad := upstreamcheck.CatalogResponse{Err: errors.New("invalid catalog")}
			if usable, err := c.syncCatalog(t.Context(), bad); usable || err == nil {
				t.Fatal("failed check was not reported", usable, err)
			}
			c.settings.UpstreamMode = "proxy"
			c.catalogURL = cacheproxy.UdonCatalogURL
			recovered := monitorSong("20261101000000", "recovered")
			c.client.Transport = noCandidatesTransport{catalogTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != cacheproxy.UdonCatalogURL {
					t.Error(r.URL)
				}
				code, body := http.StatusOK, monitorSongBody("20261101000000", "recovered")
				return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			var warning string
			switch entry {
			case "inventory":
				c.startInventoryScan()
				v := waitInventory(t, c)
				if !v.CoverageKnown || v.TotalSongs != 1 || v.Error != "" {
					t.Fatal("recovered did not become usable", v)
				}
				warning = c.metadata.CatalogError()
			case "batch":
				waitMD5Batch(t, c, true)
				if c.batch.Total != 1 || c.batch.Checked != 1 {
					t.Fatal("batch did not use recovered", c.batch)
				}
				warning = c.batch.CatalogWarning
			case "background":
				if usable, err := c.syncCatalog(t.Context(), recovered); !usable || err != nil {
					t.Fatal("recovered catalog did not complete successfully", usable, err)
				}
				warning = c.metadata.CatalogError()
			}
			status, err := c.store.CatalogStatus(t.Context())
			if err != nil || status.Revision != "20261101000000" || status.Source != cacheproxy.UdonCatalogURL {
				t.Fatal("recovered was not accepted", status, err)
			}
			if warning != "" || c.metadata.CatalogError() != "" {
				t.Fatalf("recovered catalog should clear previous errors and finish silently: %q / %q", warning, c.metadata.CatalogError())
			}
		})
	}
}

func TestCatalogFeedbackPreservesStorageFailure(t *testing.T) {
	c := testConsole(t)
	current := monitorNames("20261102000000", "current")
	if usable, err := c.syncCatalog(t.Context(), current); !usable || err != nil {
		t.Fatal("could not establish existing catalog", usable, err)
	}
	failDatabaseWrites(t, c.settings.DatabasePath)
	usable, err := c.syncCatalog(t.Context(), monitorSong("20261103000000", "newer"))
	if usable || !errors.Is(err, cacheproxy.ErrLocalStorage) || c.metadata.CatalogError() == "" {
		t.Fatal("missing storage failure", usable, err, c.metadata.CatalogError())
	}
	// A subsequent upstream failure must not hide the storage fault from
	// the connectivity worker that cancels parallel operations.
	usable, err = c.syncCatalog(t.Context(), upstreamcheck.CatalogResponse{Err: io.ErrUnexpectedEOF})
	if usable || !errors.Is(err, cacheproxy.ErrLocalStorage) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("lost simultaneous storage or network failure", usable, err)
	}
}

func TestBackgroundCatalogRecoveryClearsManualRefreshError(t *testing.T) {
	for _, fileError := range []bool{false, true} {
		name := "catalog-only"
		if fileError {
			name = "independent-file-error"
		}
		t.Run(name, func(t *testing.T) {
			c := testConsole(t)
			good := monitorSong("20261101000000", "local")
			if usable, err := c.syncCatalog(t.Context(), good); !usable || err != nil {
				t.Fatal(usable, err)
			}
			if fileError {
				if err := os.Remove(c.settings.VideoDir); err != nil {
					t.Fatal(err)
				}
			}
			c.settings.UpstreamMode = "proxy"
			c.catalogURL = cacheproxy.UdonCatalogURL
			c.client.Transport = noCandidatesTransport{catalogTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
			})}
			c.startInventoryScan()
			before := waitInventory(t, c)
			warning := c.metadata.CatalogError()
			if warning == "" || (!fileError && !before.CoverageKnown) {
				t.Fatal("manual failure was not reported with local data", warning, before)
			}
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			c.syncCatalog(canceled, good)
			if c.metadata.CatalogError() != warning {
				t.Fatal("cancellation cleared the failed check")
			}
			c.syncCatalog(t.Context(), upstreamcheck.CatalogResponse{})
			if c.metadata.CatalogError() != warning {
				t.Fatal("a check without catalog responses cleared the failed check")
			}
			if usable, err := c.syncCatalog(t.Context(), good); !usable || err != nil {
				t.Fatal(usable, err)
			}
			after := c.localInventory()
			if c.metadata.CatalogError() != "" {
				t.Fatal("successful background check retained sync error")
			}
			if fileError {
				if after.Error == "" || after.Error != before.Error {
					t.Fatal("catalog recovery erased independent file error", before, after)
				}
			} else if after.Error != "" || !after.CoverageKnown || after.TotalSongs != before.TotalSongs {
				t.Fatal("successful background check retained manual refresh error", after)
			}
		})
	}
}
