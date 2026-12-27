package console

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"still-wanna-dance/internal/cacheproxy"
)

func TestRefreshUsesOnlyFullyValidatedUpdates(t *testing.T) {
	c := testConsole(t)
	ctx := t.Context()
	c.settings.UpstreamMode = "proxy"
	const current, next, latest = "20261101000000", "20261102000000", "20261103000000"
	if err := c.store.SyncCatalog(ctx, monitorSong(current, "legacy").Catalog); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", c.settings.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE catalog_state SET source='legacy'"); err != nil {
		t.Fatal(err)
	}
	body := func(revision string, id int) string {
		return fmt.Sprintf(`{"time":%q,"groups":{"contents":[{"songInfos":[{"id":%d}]}]}}`, revision, id)
	}
	refresh := func(responses []string, wantErr bool, revision, source string, wantSong int64) {
		t.Helper()
		c.client.Transport = noCandidatesTransport{catalogTransport(func(r *http.Request) (*http.Response, error) {
			if len(responses) == 0 || r.URL.String() != cacheproxy.UdonCatalogURL {
				t.Fatal("unexpected request", r.URL)
			}
			data := responses[0]
			responses = responses[1:]
			if data == "" {
				return nil, io.ErrUnexpectedEOF
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data)), Request: r}, nil
		})}
		err := c.refreshLocalCatalog(ctx)
		if (err != nil) != wantErr || (c.metadata.CatalogError() != "") != wantErr || len(responses) != 0 {
			t.Fatalf("refresh=%v warning=%q unused requests=%d", err, c.metadata.CatalogError(), len(responses))
		}
		status, err := c.store.CatalogStatus(ctx)
		if err != nil || status.Revision != revision || status.Source != source {
			t.Fatal(status, err)
		}
		if id, err := c.store.CatalogSampleSong(ctx, 0); err != nil || id != wantSong {
			t.Fatal("wrong member after refresh", id, err)
		}
	}
	// The same version from a legacy source still needs a validated replacement.
	refresh([]string{body(current, 7), body(current, 0)}, true, current, "legacy", 1)
	refresh([]string{body(current, 7), body(current, 7)}, false, current, cacheproxy.UdonCatalogURL, 7)
	refresh([]string{body(next, 8), ""}, true, current, cacheproxy.UdonCatalogURL, 7)
	refresh([]string{body(current, 0)}, false, current, cacheproxy.UdonCatalogURL, 7)
	// If the publisher advances between reads, only the second body can be committed.
	refresh([]string{body(next, 8), body(latest, 9)}, false, latest, cacheproxy.UdonCatalogURL, 9)
}

func TestRefreshStopsOnCatalogWriteFailure(t *testing.T) {
	c := testConsole(t)
	c.settings.UpstreamMode = "proxy"
	db, err := sql.Open("sqlite", c.settings.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	failDatabaseWrites(t, c.settings.DatabasePath)
	c.catalogURL = cacheproxy.UdonCatalogURL
	var calls int
	c.client.Transport = noCandidatesTransport{catalogTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != cacheproxy.UdonCatalogURL {
			t.Fatal(r.URL)
		}
		body := monitorSongBody("20261003000000", "udon")
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	err = c.refreshLocalCatalog(t.Context())
	if calls != 1 || !errors.Is(err, cacheproxy.ErrLocalStorage) {
		t.Fatal(calls, err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM songs").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed transaction leaked", count, err)
	}
}
