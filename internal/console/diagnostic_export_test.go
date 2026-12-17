package console

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/desktop"
	"still-wanna-dance/internal/upstreamcheck"
)

type testDiagnosticManifest struct {
	Sources        []diagnosticSource
	GameResolution *gameResolution
}

func readDiagnosticManifest(t *testing.T, z *zip.Reader) testDiagnosticManifest {
	t.Helper()
	data, err := fs.ReadFile(z, "manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest testDiagnosticManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	return manifest
}

func TestDiagnosticOptionalCalibration(t *testing.T) {
	if diagnosticCalibration(nil) != nil {
		t.Fatal("missing diagnostics produced an attachment")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	n := newNetworkDiagnostics(networkDiagnosticsOptions{Client: &http.Client{}, Calibration: upstreamcheck.CalibrationOptions{
		Candidates: func(context.Context) upstreamcheck.CalibrationCandidates {
			close(entered)
			<-release
			return upstreamcheck.CalibrationCandidates{}
		},
	}})
	defer n.close()
	defer close(release)
	if diagnosticCalibration(n) != nil {
		t.Fatal("idle diagnostics produced an attachment")
	}
	if err := n.controlCalibration(false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("measurement did not enter preparation")
	}
	ready := make(chan []byte, 1)
	go func() { ready <- diagnosticCalibration(n) }()
	var data []byte
	select {
	case data = <-ready:
	case <-time.After(time.Second):
		t.Fatal("snapshot waited for measurement")
	}
	var snapshot struct {
		CollectedAt time.Time                       `json:"collectedAt"`
		Scope       string                          `json:"scope"`
		Status      upstreamcheck.CalibrationStatus `json:"status"`
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	if !snapshot.Status.Running || snapshot.Status.Run != 1 || snapshot.CollectedAt.IsZero() || snapshot.Scope == "" {
		t.Fatal(snapshot)
	}
	dir := t.TempDir()
	for _, attachment := range [][]byte{nil, data} {
		var buffer bytes.Buffer
		err := writeDiagnosticArchive(t.Context(), &buffer, diagnosticRange{From: 1, To: 2}, missingHistoryReader(t, filepath.Join(dir, "missing.sqlite")), dir, dir, diagnosticSnapshots{calibration: attachment})
		if err != nil {
			t.Fatal(err)
		}
		z, err := zip.NewReader(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()))
		if err != nil {
			t.Fatal(err)
		}
		sources := readDiagnosticManifest(t, z).Sources
		want := len(attachment) > 0
		if want && len(sources) != 4 {
			t.Fatal(sources)
		}
		if !want && len(sources) != 3 {
			t.Fatal("missing measurement added a source", sources)
		}
		found := false
		for _, f := range z.File {
			if f.Name == "network-calibration.json" {
				found = true
				r, err := f.Open()
				if err != nil {
					t.Fatal(err)
				}
				actual, err := io.ReadAll(r)
				r.Close()
				if err != nil || !bytes.Equal(actual, data) {
					t.Fatal("snapshot changed", err)
				}
			}
		}
		if found != want {
			t.Fatal("optional attachment", found, want)
		}
	}
}

func TestDiagnosticExportBrowser(t *testing.T) {
	evidence := os.Getenv("SWD_DIAGNOSTIC_BROWSER_EVIDENCE")
	if evidence == "" {
		t.Skip("set SWD_DIAGNOSTIC_BROWSER_EVIDENCE for real browser export")
	}
	evidence, err := filepath.Abs(evidence)
	if err != nil {
		t.Fatal(err)
	}
	c := testConsole(t)
	dir := t.TempDir()
	c.settings.VRChatLogDir = dir
	now := time.Now().Add(-time.Minute)
	if err := os.WriteFile(filepath.Join(dir, "output_log_fixture.txt"), []byte(now.Format("2006.01.02 15:04:05")+" Log - browser fixture\n  stack fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(c.files().LogDir, 0700); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(c.files().LogDir, now.Format("20060102")+".log")
	logLine := now.Format(time.RFC3339Nano) + " [INFO] browser fixture\n"
	if err := os.WriteFile(logFile, []byte(logLine), 0600); err != nil {
		t.Fatal(err)
	}
	// Exercise the real HTTP handler and disk writes, replacing only the modal UI.
	var selections atomic.Int32
	c.editor.pathPicker = func(_ context.Context, dialog desktop.PathDialog) (string, error) {
		if dialog.Mode != "save-zip" {
			t.Errorf("unexpected dialog %v", dialog)
			return "", nil
		}
		switch selections.Add(1) {
		case 1:
			return "", nil
		case 2:
			return filepath.Join(evidence, "blank.zip"), nil
		case 3:
			// Exercise a successful save with a skipped line recorded in the manifest.
			if err := os.WriteFile(logFile, []byte(logLine+"missing timestamp\n"), 0600); err != nil {
				return "", err
			}
			return filepath.Join(evidence, "note.zip"), nil
		}
		t.Error("unexpected extra picker")
		return "", nil
	}
	server := httptest.NewUnstartedServer(c)
	c.address = server.Listener.Addr().String()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join("..", "..", "webui", "test-support", "diagnostic-export-live.mjs"), server.URL, evidence)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser: %v\n%s", err, output)
	} else {
		t.Log(string(output))
	}
	for _, name := range []string{"blank.zip", "note.zip"} {
		z, err := zip.OpenReader(filepath.Join(evidence, name))
		if err != nil {
			t.Fatal(err)
		}
		if name == "note.zip" {
			var foundIssue bool
			for _, source := range readDiagnosticManifest(t, &z.Reader).Sources {
				if source.Name == "swd" {
					foundIssue = strings.Contains(strings.Join(source.Issues, "\n"), "1 行无法确定时间")
				}
			}
			if !foundIssue {
				t.Error("missing skipped log line in manifest")
			}
		}
		foundNote, foundVRC, foundSWD, foundEnvironment := false, false, false, false
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			if f.Name == "用户说明.txt" {
				foundNote = true
				if string(data) != "播放中断，随后恢复" {
					t.Fatal(string(data))
				}
			}
			if f.Name == "environment.json" {
				var env diagnosticEnvironment
				if err := json.Unmarshal(data, &env); err != nil {
					t.Fatal(err)
				}
				foundEnvironment = !env.CollectedAt.IsZero() && env.Probes["hosts"].Status == "ok" && env.Gateway["running"] == false
			}
			if strings.HasPrefix(f.Name, "vrc/") {
				foundVRC = strings.Contains(string(data), "stack fixture")
			}
			if strings.HasPrefix(f.Name, "swd/") {
				foundSWD = strings.Contains(string(data), "browser fixture")
			}
		}
		z.Close()
		if foundNote != (name == "note.zip") || !foundVRC || !foundSWD || !foundEnvironment {
			t.Fatal(name, foundNote, foundVRC, foundSWD, foundEnvironment)
		}
	}
}

func TestDiagnosticArchiveBoundariesAndPartialSources(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 11, 14, 0, 0, 0, 0, time.Local)
	content := "2026.11.13 23:59:59 Log - old\nold stack\n2026.11.14 00:00:00 Error - selected\n  stack line\n2026.11.14 00:01:00 Log - excluded\nexcluded stack\n"
	if err := os.WriteFile(filepath.Join(dir, "output_log_fixture.txt"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "20261114.log"), []byte(start.Format(time.RFC3339Nano)+" [INFO] selected\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	resolution := &gameResolution{CheckedAt: time.Now(), Result: "mismatch", Issue: "mismatch", IPv4: 1}
	err := writeDiagnosticArchive(t.Context(), &b, diagnosticRange{From: start.UnixMilli(), To: start.Add(time.Minute).UnixMilli(), Note: "用户观察"}, missingHistoryReader(t, filepath.Join(dir, "missing.sqlite")), dir, dir, diagnosticSnapshots{gameResolution: resolution})
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	manifest := readDiagnosticManifest(t, z)
	sources := manifest.Sources
	if len(sources) != 3 || len(sources[0].Issues) == 0 || sources[1].Records != 1 || sources[2].Records != 1 || sources[1].FirstAt != start.UnixMilli() || sources[2].LastAt != start.UnixMilli() {
		t.Fatal(sources)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(data)
	}
	if files["用户说明.txt"] != "用户观察" || files["vrc/output_log_fixture.txt"] != "2026.11.14 00:00:00 Error - selected\n  stack line\n" {
		t.Fatal(files)
	}
	if manifest.GameResolution == nil || manifest.GameResolution.Issue != "mismatch" || !manifest.GameResolution.CheckedAt.Equal(resolution.CheckedAt) || !strings.Contains(files["说明.txt"], "gameResolution") {
		t.Fatal(files)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := writeDiagnosticArchive(ctx, io.Discard, diagnosticRange{From: 1, To: 2}, missingHistoryReader(t, "missing"), dir, dir, diagnosticSnapshots{}); err == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestDiagnosticTimestampFormats(t *testing.T) {
	want := time.Date(2026, 11, 13, 16, 0, 0, 0, time.UTC)
	for _, line := range []string{`2026-11-14T00:00:00.0000+08:00 [INFO] event`, `{"time":"2026-11-13T16:00:00Z","msg":"old"}`} {
		got, ok := diagnosticTimestamp(line, false)
		if !ok || !got.Equal(want) {
			t.Fatal(line, got, ok)
		}
	}
	if _, ok := diagnosticTimestamp("unparseable", false); ok {
		t.Fatal("accepted missing timestamp")
	}
}

func TestDiagnosticExportAdmission(t *testing.T) {
	c := testConsole(t)
	diagnostics := c.networkDiagnostics
	path := filepath.Join(t.TempDir(), "覆盖.ZIP")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	c.editor.pathPicker = func(_ context.Context, dialog desktop.PathDialog) (string, error) {
		calls++
		if _, err := time.Parse("swd-diagnostics-20060102-150405.zip", dialog.Initial); err != nil || dialog.Mode != "save-zip" {
			t.Fatalf("unexpected dialog %+v: %v", dialog, err)
		}
		return path, nil
	}
	for _, tc := range []struct {
		method, token string
		from, to      int64
		code          int
	}{{"POST", "", 1, 2, 403}, {"GET", c.token, 1, 2, 404}, {"POST", c.token, 2, 1, 400}, {"POST", c.token, 1, 2, 200}} {
		body, _ := json.Marshal(diagnosticRange{From: tc.from, To: tc.to})
		r := httptest.NewRequest(tc.method, "http://"+c.address+"/api/diagnostics/export", strings.NewReader(string(body)))
		r.Header.Set("X-SWD-Token", tc.token)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(tc, w.Code, w.Body.String())
		}
		if w.Code == 200 {
			var result struct{ Path string }
			if w.Header().Get("Content-Disposition") != "" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Path != path {
				t.Fatal(w.Header(), w.Body.String())
			}
			z, err := zip.OpenReader(path)
			if err != nil {
				t.Fatal(err)
			}
			z.Close()
		}
	}
	if calls != 1 {
		t.Fatalf("dialog opened %d times", calls)
	}
	if c.service != nil || c.httpServer != nil {
		t.Fatal("export started services")
	}
	if c.networkDiagnostics != diagnostics {
		t.Fatal("export initialized diagnostics")
	}
}

func TestDiagnosticExportSaveBoundaries(t *testing.T) {
	c := testConsole(t)
	dir := t.TempDir()
	save := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://"+c.address+"/api/diagnostics/export", strings.NewReader(body))
		r.Header.Set("X-SWD-Token", c.token)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		return w
	}
	const valid = `{"from":1,"to":2}`
	c.editor.pathPicker = func(context.Context, desktop.PathDialog) (string, error) {
		t.Fatal("client supplied destination reached picker")
		return "", nil
	}
	if w := save(`{"from":1,"to":2,"path":"chosen.zip"}`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	var path string
	c.editor.pathPicker = func(context.Context, desktop.PathDialog) (string, error) { return path, nil }
	if w := save(valid); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"canceled":true}` {
		t.Fatal(w.Code, w.Body.String())
	}
	path = filepath.Join(dir, "not-zip.sqlite")
	if w := save(valid); w.Code != 400 {
		t.Fatal(w.Code)
	}
	path = filepath.Join(dir, "missing", "out.zip")
	if w := save(valid); w.Code != 500 {
		t.Fatal(w.Code)
	}
	// Force the final rename to fail after generation. Leave the target intact.
	path = filepath.Join(dir, "busy.zip")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if w := save(valid); w.Code != 500 {
		t.Fatal(w.Code)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || !entries[0].IsDir() || entries[0].Name() != "busy.zip" {
		t.Fatal("unexpected export artifacts", entries, err)
	}
}

func TestDiagnosticExportCanceledDuringCollection(t *testing.T) {
	c := testConsole(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.zip")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.editor.pathPicker = func(context.Context, desktop.PathDialog) (string, error) { return path, nil }
	c.fileLogStatus = func() string { cancel(); return "" }
	r := httptest.NewRequestWithContext(ctx, "POST", "http://"+c.address+"/api/diagnostics/export", strings.NewReader(`{"from":1,"to":2}`))
	r.Header.Set("X-SWD-Token", c.token)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if ctx.Err() == nil || w.Code == 200 {
		t.Fatal("cancellation missed", w.Code)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatal("cancellation replaced the original file", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("left a temporary archive", entries, err)
	}
}

func missingHistoryReader(t *testing.T, path string) *cacheproxy.RequestHistory {
	t.Helper()
	history := cacheproxy.NewRequestHistory(path)
	t.Cleanup(history.Close)
	return history
}
