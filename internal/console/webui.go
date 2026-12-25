package console

import (
	"embed"
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
	"time"

	"still-wanna-dance/internal/blocksched"
	"still-wanna-dance/internal/buildinfo"
	"still-wanna-dance/internal/legal"
)

const webUIContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

//go:embed webui.html
var webUIPage string

//go:embed assets/webui/*
var webUIAssets embed.FS

var webUITemplate = template.Must(template.New("webui").Parse(webUIPage))

// Optional pages register exact paths during package initialization. Their
// APIs use the same admission checks as the rest of the management console.
type standalonePage struct {
	entry       string
	Title       string           `json:"title"`
	Check       string           `json:"check,omitempty"` // Optional API path returning whether to show the link.
	LinkUntilMS map[string]int64 `json:"linkUntilMS"`     // Exclusive expiry per console tab. The URL remains usable.
}

var standalonePages = map[string]standalonePage{}
var standaloneAPIs = map[string]func(*Console, http.ResponseWriter, *http.Request){}

func (c *Console) serveWebUI(w http.ResponseWriter, page, title string, data map[string]any) {
	if data == nil {
		data = make(map[string]any)
	}
	// Accepted document URLs enter the same app; public help/about remain
	// available before consent without enabling the console's API requests.
	if c.termsAccepted() {
		page = "console"
	}
	data["page"], data["token"] = page, c.token
	c.mu.Lock()
	data["theme"] = c.settings.Theme
	c.mu.Unlock()
	if page == "console" {
		data["settingsDefaults"] = numericSettingsDefaults()
		if len(standalonePages) != 0 {
			data["standalonePages"] = standalonePages
		}
	}
	if page == "console" || page == "help" {
		c.mu.Lock()
		p := c.files()
		workPath := blockWorkPath(c.identity.Executable, c.configPath, c.settings)
		if c.work != nil {
			workPath = c.work.Path()
		}
		data["paths"] = map[string]string{"Config": p.Config, "Root": p.Root, "Database": c.settings.DatabasePath, "Videos": c.settings.VideoDir, "Log": p.LogDir, "State": p.StateDir, "Work": workPath}
		c.mu.Unlock()
	}
	if page == "console" || page == "terms" {
		data["terms"] = map[string]string{"text": legal.Text, "version": legal.Version}
	}
	serveWebUIPage(w, title, c.token, data)
}

func numericSettingsDefaults() map[string]int {
	defaults := defaultSettings()
	return map[string]int{
		"logBudgetBytes":               int(defaults.LogBudgetBytes),
		"prepareAheadSeconds":          int(blocksched.DefaultPrepareAhead / time.Second),
		"downloadConcurrencySoftLimit": defaults.DownloadConcurrencySoftLimit,
		"downloadGrowIntervalMS":       defaults.DownloadGrowIntervalMS,
		"localProtectionGraceSeconds":  defaults.LocalProtectionGraceSeconds,
	}
}

// Both the regular application and the limited startup-failure server use the
// same embedded page and assets. The latter never manufactures valid settings.
func serveWebUIPage(w http.ResponseWriter, title, token string, data map[string]any) {
	data["build"] = buildinfo.Current()
	data["repositoryURL"] = "https://github.com/" + buildinfo.Repository
	serveWebUIEntry(w, title, token, "app", data)
}

func serveWebUIEntry(w http.ResponseWriter, title, token, entry string, data map[string]any) {
	// Marshal escapes HTML metacharacters including </script> in paths/text.
	encoded, err := json.Marshal(data)
	if err != nil {
		http.Error(w, "page unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = webUITemplate.Execute(w, struct {
		Title, Token, Entry string
		Data                template.JS
	}{title, token, entry, template.JS(encoded)})
}

func serveWebUIAsset(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/assets/webui/") {
		return false
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	// Only embedded files are served, with no filesystem fallback.
	content, err := webUIAssets.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return true
	}
	switch {
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".txt"):
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	case strings.HasSuffix(name, ".webp"):
		w.Header().Set("Content-Type", "image/webp")
	default:
		http.NotFound(w, r)
		return true
	}
	w.Write(content)
	return true
}
