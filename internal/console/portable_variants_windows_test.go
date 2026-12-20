//go:build !with_mihomo

package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"still-wanna-dance/internal/desktop"
)

// Both inputs are extracted and checked by the release verifier. Exercise
// one synthetic installation, including a real DPAPI round trip, without
// enabling acceleration, starting a tray or opening a user's browser.
func TestPortableVariantSwitch(t *testing.T) {
	standard, full, version := os.Getenv("SWD_STANDARD_EXE"), os.Getenv("SWD_MIHOMO_EXE"), os.Getenv("SWD_VARIANT_VERSION")
	if standard == "" && full == "" {
		t.Skip("requires both extracted desktop variants")
	}
	c := testConsoleWithSeed(t, true)
	config := c.configPath
	root := filepath.Dir(config)
	s := c.settings
	s.AutoAccelerate, s.AutoOpenWebUI, s.RestoreHostsOnStopOrExit = false, false, false
	if err := c.editor.save(s); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	const document = "proxies: [{name: local, type: ss, server: 127.0.0.1, port: 1, cipher: aes-128-gcm, password: synthetic-variant-test}]"
	runPortable(t, full, config, root, version, func(request portableRequest) {
		var report struct{ ID string }
		if err := json.Unmarshal(request("POST", "/api/proxy/import", document, http.StatusOK), &report); err != nil || report.ID == "" {
			t.Fatal("Mihomo import did not produce a draft", err)
		}
		request("POST", "/api/settings", fmt.Sprintf(`{"upstreamMode":"proxy","proxyBackend":"mihomo","proxyImportID":%q}`, report.ID), http.StatusOK)
	})
	protected := func() string {
		t.Helper()
		data, fields, err := readConfigFile(config)
		if err != nil || bytes.Contains(data, []byte("synthetic-variant-test")) {
			t.Fatal("configuration is unreadable or contains plaintext credentials", err)
		}
		var out bytes.Buffer
		for _, key := range []string{"proxyNodes", "proxyConfigInfo"} {
			if err := json.Compact(&out, fields[key]); err != nil {
				t.Fatal(key, err)
			}
		}
		return out.String()
	}
	before, hash := protected(), upgradeFileHash(t, config)
	// Headless launch must reject this choice. Interactive startup invokes
	// the same recovery handler exercised below, with desktop ownership.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, standard, "-no-tray", "-no-open", "-listen", "127.0.0.1:0", "-config", config)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil || !bytes.Contains(output, []byte(errMihomoUnavailable.Error())) || upgradeFileHash(t, config) != hash {
		t.Fatal("default edition did not reject the active Mihomo selection without writing", err)
	}
	if _, err := ReadStartupSettings(config); !errors.Is(err, errMihomoUnavailable) {
		t.Fatal("expected a repairable upstream", err)
	}
	view, err := NewRecovery("127.0.0.1:12345", desktop.Identity{Config: config, Executable: standard}, errMihomoUnavailable.Error())
	if err != nil {
		t.Fatal(err)
	}
	reply := recoveryRequest(view, "POST", "/api/settings", `{"upstreamMode":"direct"}`)
	if err := view.Close(t.Context()); err != nil || reply.Code != http.StatusOK {
		t.Fatal("explicit repair failed", reply.Code, err)
	}
	runPortable(t, standard, config, root, version, func(request portableRequest) {
		request("GET", "/proxy/", "", http.StatusNotFound)
		request("POST", "/api/proxy/import", document, http.StatusNotFound)
		request("POST", "/api/settings", `{"logLevel":"debug"}`, http.StatusOK)
	})
	if protected() != before {
		t.Fatal("default edition changed the encrypted document or metadata")
	}
	runPortable(t, full, config, root, version, func(request portableRequest) {
		var status struct {
			ActiveSettings Settings
			ProxyNodes     struct {
				Saved int
				Error string
			}
		}
		if err := json.Unmarshal(request("GET", "/api/status", "", http.StatusOK), &status); err != nil ||
			status.ActiveSettings.UpstreamMode != "direct" || status.ActiveSettings.ProxyBackend != "mihomo" ||
			status.ActiveSettings.LogLevel != "debug" || status.ProxyNodes.Saved != 1 || status.ProxyNodes.Error != "" {
			t.Fatal("Mihomo edition lost the saved node or shared settings", err)
		}
		request("POST", "/api/settings", `{"upstreamMode":"proxy","proxyBackend":"mihomo"}`, http.StatusOK)
	})
	runPortable(t, full, config, root, version, func(request portableRequest) {
		var status struct{ ProxyNodes struct{ Dashboard bool } }
		if err := json.Unmarshal(request("GET", "/api/status", "", http.StatusOK), &status); err != nil || !status.ProxyNodes.Dashboard {
			t.Fatal("Mihomo could not start with the preserved document", err)
		}
	})
}
