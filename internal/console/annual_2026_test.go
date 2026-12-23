package console

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAnnual2026Admission(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	c := testConsole(t)
	request := func(method, path, token, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://"+c.address+path, strings.NewReader(`{"vrcx":false}`))
		req.Header.Set("X-SWD-Token", token)
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, req)
		return w
	}
	app := request("GET", "/", "", "")
	if !strings.Contains(app.Body.String(), "/assets/webui/app.js") || strings.Contains(app.Body.String(), "/assets/webui/annual-") || strings.Contains(app.Body.String(), annual2026API) {
		t.Fatal("opening the console should not load a report")
	}
	_, script, _ := strings.Cut(app.Body.String(), `id="swd-bootstrap" type="application/json">`)
	script, _, _ = strings.Cut(script, "</script>")
	var boot struct {
		StandalonePages map[string]standalonePage
	}
	if err := json.Unmarshal([]byte(script), &boot); err != nil {
		t.Fatal(err)
	}
	invitation := boot.StandalonePages[annual2026Page]
	if invitation.Title != "WannaDance 2026 年度报告" || len(invitation.LinkUntilMS) != 2 {
		t.Fatal("missing report links")
	}
	for tab, lastVisibleDay := range map[string]int{"home": 19, "timeline": 31} {
		lastDay := time.Date(2027, time.January, lastVisibleDay, 0, 0, 0, 0, time.Local)
		if invitation.LinkUntilMS[tab] != lastDay.AddDate(0, 0, 1).UnixMilli() {
			t.Errorf("wrong local cutoff for %s", tab)
		}
	}
	page := request("GET", annual2026Page, "", "")
	html := page.Body.String()
	if page.Code != 200 || !strings.Contains(html, c.token) || strings.Contains(html, "settingsDefaults") || strings.Contains(html, "standalonePages") || strings.Contains(html, "/app.js") || strings.Contains(html, "/app.css") {
		t.Fatalf("expected a separate minimal bootstrap, status %d", page.Code)
	}
	for _, ext := range []string{".js", ".css"} {
		path := "/assets/webui/annual-2026" + ext
		asset := request("GET", path, "", "")
		if !strings.Contains(html, path) || asset.Code != 200 || asset.Body.Len() == 0 {
			t.Errorf("missing asset %s", path)
		}
	}
	for _, path := range []string{annual2026API, annual2026API + "/invitation", annual2026API + "/letter", annual2026API + "/nickname"} {
		for _, method := range []string{"GET", "POST"} {
			if w := request(method, path, "", ""); w.Code != http.StatusForbidden {
				t.Errorf("%s %s without token: %d", method, path, w.Code)
			}
			if w := request(method, path, c.token, "https://other.invalid"); w.Code != http.StatusForbidden {
				t.Errorf("%s %s accepted cross origin: %d", method, path, w.Code)
			}
		}
	}
	for _, pair := range [][2]string{{"POST", annual2026API + "/invitation"}, {"GET", annual2026API + "/nickname"}, {"GET", annual2026API + "/letter"}, {"DELETE", annual2026API}} {
		if w := request(pair[0], pair[1], c.token, ""); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%v: %d", pair, w.Code)
		}
	}
	if w := request("POST", annual2026API+"/letter", c.token, "http://"+c.address); w.Code != http.StatusForbidden {
		t.Fatal("a console token alone must not reveal the letter")
	}
	for _, path := range []string{"/", annual2026Page, annual2026API} {
		if strings.Contains(request("GET", path, c.token, "").Body.String(), "letterTicket") {
			t.Fatal("unexpected letter access without any history")
		}
	}
	c.terms = termsReceipt{}
	for _, path := range []string{annual2026Page, annual2026API, annual2026API + "/invitation", annual2026API + "/letter", annual2026API + "/nickname"} {
		if w := request("GET", path, c.token, ""); w.Code != http.StatusPreconditionRequired {
			t.Errorf("before acceptance %s: %d", path, w.Code)
		}
	}
}

func TestAnnual2026SWDLetter(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	at := time.Date(2026, time.June, 1, 20, 0, 0, 0, time.Local)
	// Seed each store before its first snapshot. Only writes through Store
	// invalidate a running application's cached history.
	for _, valid := range []int{2, 3} {
		c := testConsole(t)
		db, err := sql.Open("sqlite", c.settings.DatabasePath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO request_events
			(requested_at,method,range_header,outcome,transferred_bytes,elapsed_ms,status) VALUES
			(0,'GET','','completed',100,10,200),
			(?,'HEAD','','completed',100,10,200),
			(?,'GET','','completed',100,10,500)`, at.UnixMilli(), at.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		for i := 0; i <= valid; i++ {
			if _, err := db.Exec(`INSERT INTO request_events
				(requested_at,method,range_header,outcome,transferred_bytes,elapsed_ms,status)
				VALUES(?,'GET','','completed',?,10,?)`, at.Add(time.Duration(i)*time.Minute).UnixMilli(), i*100, []int{200, 200, 200, 206}[i]); err != nil {
				t.Fatal(err)
			}
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		probe := httptest.NewRequest("GET", "http://"+c.address+annual2026API+"/invitation", nil)
		probe.Header.Set("X-SWD-Token", c.token)
		reply := httptest.NewRecorder()
		c.ServeHTTP(reply, probe)
		if reply.Code != 200 || strings.TrimSpace(reply.Body.String()) != strconv.FormatBool(valid == 3) {
			t.Fatalf("invitation for %d valid transfers: %d %s", valid, reply.Code, reply.Body)
		}
		req := httptest.NewRequest("GET", "http://"+c.address+annual2026API, nil)
		req.Header.Set("X-SWD-Token", c.token)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, req)
		var report struct {
			SWD          struct{ Count int }
			LetterTicket string
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil || report.SWD.Count != valid || (report.LetterTicket != "") != (valid == 3) {
			t.Fatalf("expected %d transfers, got %d (status %d)", valid, report.SWD.Count, w.Code)
		}
	}
}

func TestAnnual2026OptIn(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	c := testConsole(t)
	read := func(path, body string) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "http://"+c.address+annual2026API+path, strings.NewReader(body))
		req.Header.Set("X-SWD-Token", c.token)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, req)
		return w
	}
	checkInvitation := func(want bool) {
		t.Helper()
		if w := read("/invitation", ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != strconv.FormatBool(want) {
			t.Fatalf("expected invitation %t, got %d %s", want, w.Code, w.Body)
		}
	}
	checkInvitation(false)
	initial := read("", "")
	if initial.Code != 200 || !strings.Contains(initial.Body.String(), `"vrcxAvailable":false`) {
		t.Fatalf("missing source status %d", initial.Code)
	}
	if err := os.MkdirAll(filepath.Dir(defaultVRCXPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(defaultVRCXPath(), []byte(strings.Repeat("x", 4096)), 0600); err != nil {
		t.Fatal(err)
	}
	if w := read("", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"vrcxAvailable":false`) {
		t.Fatal("offered a corrupt database")
	}
	checkInvitation(false)
	data, err := os.ReadFile(vrcxFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(defaultVRCXPath(), data, 0600); err != nil {
		t.Fatal(err)
	}
	// Keep all fixture rows in 2026 across local time zones.
	db, err := sql.Open("sqlite", defaultVRCXPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE gamelog_video_play SET created_at=replace(created_at,'2026-01-01','2026-06-01')"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	checkInvitation(true)
	basic := read("?vrcx=true", "")
	if basic.Code != 200 || !strings.Contains(basic.Body.String(), `"vrcxAvailable":true`) || !strings.Contains(basic.Body.String(), `"music":null`) {
		t.Fatal("GET must never opt in")
	}
	for _, input := range []string{`{"vrcx":true,"path":"other"}`, `{"vrcx":true}{}`, `{"name":"edited"}`, `null`, `{}`, `{"vrcx":false,"name":"test"}`, strings.Repeat(" ", 8192) + `{"vrcx":true}`} {
		if w := read("/nickname", input); w.Code != http.StatusBadRequest {
			t.Errorf("unexpected nickname request status: %d", w.Code)
		}
	}
	w := read("", `{"vrcx":true}`)
	var response struct {
		Music        *struct{ Count int }
		LetterTicket string
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Music == nil || response.Music.Count != 2 || response.LetterTicket != "" {
		t.Fatalf("expected two deduplicated plays and no letter, status %d", w.Code)
	}
	for _, value := range []string{root, "private-location", "private.invalid", "video_url", "wrong-id", `"nickname"`, `"letter"`} {
		if strings.Contains(w.Body.String(), value) {
			t.Fatal("response contains private or unrelated content")
		}
	}
	if c.vrcxPreview != nil || c.service != nil {
		t.Fatal("report must not start an import or an engine")
	}
	if n, err := c.store.SongUsageCount(t.Context()); err != nil || n != 0 {
		t.Fatalf("usage changed: %d %v", n, err)
	}
	if w := read("/nickname", `{"vrcx":false}`); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"name":""}` {
		t.Fatal("expected anonymous poster")
	}
	// Only the third valid play unlocks the letter. A nonempty VRCX table,
	// duplicate plays and unrelated videos do not count.
	db, err = sql.Open("sqlite", defaultVRCXPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO gamelog_video_play (created_at,video_url)
		VALUES('2026-06-01T00:04:00.000Z','https://api.udon.dance/Api/Songs/play?id=1345')`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	w = read("", `{"vrcx":true}`)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.LetterTicket == "" {
		t.Fatal("a VRCX-only report with three plays should offer the letter")
	}
	for _, input := range []string{`{}`, `{"ticket":"invalid"}`, `{"vrcx":true}`, `{"count":100}`} {
		if got := read("/letter", input); got.Code != http.StatusForbidden {
			t.Fatalf("unexpected letter status %d", got.Code)
		}
	}
	ticket, err := json.Marshal(map[string]string{"ticket": response.LetterTicket})
	if err != nil {
		t.Fatal(err)
	}
	if got := read("/letter", string(ticket)+"{}"); got.Code != http.StatusForbidden {
		t.Fatal("letter accepted trailing data")
	}
	var letter []string
	opened := read("/letter", string(ticket))
	if opened.Code != 200 || json.Unmarshal(opened.Body.Bytes(), &letter) != nil || len(letter) != 8 || opened.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("expected the letter on demand")
	}
	app := httptest.NewRecorder()
	c.ServeHTTP(app, httptest.NewRequest("GET", "http://"+c.address+"/", nil))
	page := httptest.NewRecorder()
	c.ServeHTTP(page, httptest.NewRequest("GET", "http://"+c.address+annual2026Page, nil))
	for _, part := range letter {
		encoded, _ := json.Marshal(part)
		if strings.Contains(w.Body.String(), string(encoded)) || strings.Contains(app.Body.String(), part) || strings.Contains(page.Body.String(), part) {
			t.Fatal("unexpected embedded letter text")
		}
	}
	if w := read("", ""); !strings.Contains(w.Body.String(), `"music":null`) || strings.Contains(w.Body.String(), "letterTicket") {
		t.Fatal("opt-in leaked into a subsequent request")
	}
}
