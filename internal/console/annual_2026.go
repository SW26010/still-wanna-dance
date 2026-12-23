package console

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"still-wanna-dance/internal/annual/y2026"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/vrcx"
)

const annual2026Page = "/annual-report/2026"
const annual2026API = "/api" + annual2026Page

// Only qualifying reports receive this process-local ticket. Opening the
// letter needs neither another history scan nor a stored record of consent.
var annual2026LetterTicket = sync.OnceValue(rand.Text)

func init() {
	check := annual2026Page[1:] + "/invitation"
	standalonePages[annual2026Page] = standalonePage{
		Check: check,
		entry: "annual-2026",
		Title: "WannaDance 2026 年度报告",
		LinkUntilMS: map[string]int64{
			"home":     time.Date(2027, time.January, 20, 0, 0, 0, 0, time.Local).UnixMilli(),
			"timeline": time.Date(2027, time.February, 1, 0, 0, 0, 0, time.Local).UnixMilli(),
		},
	}
	standaloneAPIs["/api/"+check] = (*Console).serveAnnual2026Invitation
	for _, suffix := range []string{"", "/nickname", "/letter"} {
		standaloneAPIs[annual2026API+suffix] = (*Console).serveAnnual2026
	}
}

func (c *Console) annual2026History() *cacheproxy.RequestHistory {
	if store, err := c.openedBusinessStore(); err == nil {
		return store.History()
	}
	return nil
}

func (c *Console) serveAnnual2026Invitation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	writeJSON(w, annual2026.CanInvite(ctx, c.annual2026History(), defaultVRCXPath(), time.Now()))
}

// This adapter is the entire connection to the running application. The page
// has no startup hook, writer, engine lease or subscription to live requests.
func (c *Console) serveAnnual2026(w http.ResponseWriter, r *http.Request) {
	nickname := r.URL.Path == annual2026API+"/nickname"
	letterOnly := r.URL.Path == annual2026API+"/letter"
	if r.Method != http.MethodPost && !(r.Method == http.MethodGet && r.URL.Path == annual2026API) {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if letterOnly {
		var input struct {
			Ticket string `json:"ticket"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if decodeRequest(dec, &input) != nil || dec.Decode(new(any)) != io.EOF ||
			subtle.ConstantTimeCompare([]byte(input.Ticket), []byte(annual2026LetterTicket())) != 1 {
			http.Error(w, "请重新打开年度报告", http.StatusForbidden)
			return
		}
		letter, err := annual2026.Letter()
		if err != nil {
			http.Error(w, "暂时无法打开寄语", http.StatusInternalServerError)
			return
		}
		writeJSON(w, letter)
		return
	}
	var source string
	if r.Method == http.MethodPost {
		var input struct {
			VRCX *bool `json:"vrcx"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := decodeRequest(dec, &input); err != nil || input.VRCX == nil || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "无效的报告请求", http.StatusBadRequest)
			return
		}
		if *input.VRCX {
			source = defaultVRCXPath()
		}
	}
	c.mu.Lock()
	closing, logDir := c.closing, c.settings.effectiveVRChatLogDir()
	c.mu.Unlock()
	if closing {
		http.Error(w, "程序正在退出", http.StatusServiceUnavailable)
		return
	}

	if nickname {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		writeJSON(w, map[string]string{"name": annual2026.Nickname(ctx, logDir, source)})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	report, err := annual2026.Build(ctx, c.annual2026History(), source, time.Now())
	if err != nil {
		http.Error(w, "暂时无法读取报告数据，请稍后重试", http.StatusServiceUnavailable)
		return
	}
	if r.Method == http.MethodGet {
		report.VRCXAvailable = vrcx.HasHistory(ctx, defaultVRCXPath())
	}
	var ticket string
	if report.AllowsLetter() {
		ticket = annual2026LetterTicket()
	}
	writeJSON(w, struct {
		annual2026.Report
		LetterTicket string `json:"letterTicket,omitempty"`
	}{report, ticket})
}
