//go:build with_mihomo

package console

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoveryUsesNormalDatabaseAndProxyOperations(t *testing.T) {
	view := recoveryFixture(t, `{"schemaVersion":8,"videoStorageMode":"limited","videoBudgetBytes":0}`)
	paths := map[string]string{"databasePath": filepath.Join(t.TempDir(), "new.sqlite"), "videoDir": t.TempDir()}
	body, _ := json.Marshal(paths)
	w := recoveryRequest(view, "POST", "/api/storage/prepare-database", string(body))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"created":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	// Database creation and import remain usable while unrelated settings are invalid.
	w = recoveryRequest(view, "POST", "/api/proxy/import", nodeFixture)
	var report proxyImportResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil || report.ID == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	patch := map[string]any{"databasePath": paths["databasePath"], "videoDir": paths["videoDir"], "videoBudgetBytes": 1073741824, "upstreamMode": "proxy", "proxyBackend": "mihomo", "proxyImportID": report.ID}
	body, _ = json.Marshal(patch)
	w = recoveryRequest(view, "POST", "/api/settings", string(body))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	s, err := ReadStartupSettings(view.identity.Config)
	if err != nil || s.nodeSnapshot != nodeFixture || s.DatabasePath != paths["databasePath"] {
		t.Fatal("shared save lost resources", err)
	}
	if w := recoveryRequest(view, "POST", "/api/activation/enable", `{}`); w.Code != 503 {
		t.Fatal("business enabled", w.Code)
	}
}
