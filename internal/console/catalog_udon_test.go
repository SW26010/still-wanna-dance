package console

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"still-wanna-dance/internal/cacheproxy"
)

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
	err = c.refreshLocalCatalog(t.Context(), c.store)
	if calls != 1 || !errors.Is(err, cacheproxy.ErrLocalStorage) {
		t.Fatal(calls, err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM songs").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed transaction leaked", count, err)
	}
}
