package console

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"still-wanna-dance/internal/legal"
	"still-wanna-dance/internal/workfiles"
)

var errTermsStartup = errors.New("terms saved but startup failed")
var errTermsReceiptRead = errors.New("读取条款确认记录")

const termsReceiptReadMessage = "之前的同意记录暂时无法读取。请检查文件占用或权限后重试。"

type termsReceiptIssue uint8

const (
	termsReceiptNoIssue termsReceiptIssue = iota
	termsVersionChanged
	termsReceiptUnverified
	termsReceiptUnreadable
)

type termsReceipt struct {
	Version    string    `json:"version"`
	Hash       string    `json:"sha256"`
	AcceptedAt time.Time `json:"acceptedAt"`
}

type dataProtection struct {
	protect, unprotect func([]byte) ([]byte, error)
}

// Tests on non-Windows hosts replace this before any consoles are constructed.
// Production never falls back to plaintext or a locally managed key.
var defaultTermsProtection = dataProtection{protectUserData, unprotectUserData}

type termsEnvelope struct {
	Format     int               `json:"format"`
	Protection string            `json:"protection"`
	Receipts   []json.RawMessage `json:"receipts"` // independent base64 ciphertexts, oldest first
}

type protectedTerms struct {
	Purpose string `json:"purpose"`
	termsReceipt
}

const termsPurpose = "swd-terms-receipt-v1"
const maxTermsBytes = 64 * 1024
const maxTermsReceipts = 8

func (r termsReceipt) valid() bool {
	return r.Version == legal.Version && r.Hash == legal.Hash() && r.validTime()
}

func (r termsReceipt) validTime() bool {
	// A local clock is not proof of identity. Reject zero/out-of-range times;
	// allow later clock corrections without expiring an otherwise valid receipt.
	return !r.AcceptedAt.IsZero() && r.AcceptedAt.Year() >= 1 && r.AcceptedAt.Year() <= 9999
}

func (r termsReceipt) wellFormed() bool {
	if strings.TrimSpace(r.Version) == "" || !r.validTime() {
		return false
	}
	hash, err := hex.DecodeString(r.Hash)
	return err == nil && len(hash) == sha256.Size
}

func (c *Console) termsAccepted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terms.valid()
}

func (c *Console) loadTerms() error {
	c.terms = termsReceipt{}
	c.termsConfirmationIssue = termsReceiptNoIssue
	c.termsProtection = defaultTermsProtection
	receipts, present, err := readTermsReceipts(c.files().Terms)
	if err != nil {
		c.termsConfirmationIssue = termsReceiptUnreadable
		return err
	}
	c.terms, c.termsConfirmationIssue = c.findAcceptedTerms(receipts, present)
	if c.termsConfirmationIssue == termsReceiptUnverified && len(receipts) > 0 {
		slog.Warn("使用条款确认记录无效", "event_name", "terms_receipt_invalid", "reason", "no verifiable current terms receipt")
	}
	return nil
}

// Invalid envelopes remain untouched until explicit consent replaces them.
// Individual slots stay opaque so another user's receipt survives new consent.
func readTermsReceipts(path string) ([]json.RawMessage, bool, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, fmt.Errorf("%w：%w", errTermsReceiptRead, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTermsBytes+1))
	if err != nil {
		return nil, true, fmt.Errorf("%w：%w", errTermsReceiptRead, err)
	}
	var envelope termsEnvelope
	if len(b) > maxTermsBytes || json.Unmarshal(b, &envelope) != nil || envelope.Format != 2 ||
		envelope.Protection != "dpapi-current-user" || len(envelope.Receipts) == 0 || len(envelope.Receipts) > maxTermsReceipts {
		slog.Warn("使用条款确认记录无效", "event_name", "terms_receipt_invalid", "reason", "unsupported or corrupt format")
		return nil, true, nil
	}
	return envelope.Receipts, true, nil
}

func (c *Console) findAcceptedTerms(receipts []json.RawMessage, present bool) (termsReceipt, termsReceiptIssue) {
	if !present {
		return termsReceipt{}, termsReceiptNoIssue
	}
	var sawCurrent, sawOther bool
	for i := len(receipts) - 1; i >= 0; i-- {
		var cipher []byte
		if json.Unmarshal(receipts[i], &cipher) != nil || len(cipher) == 0 {
			continue
		}
		plain, err := c.termsProtection.unprotect(cipher)
		if err != nil {
			continue
		}
		var receipt protectedTerms
		err = json.Unmarshal(plain, &receipt)
		clear(plain)
		if err != nil || receipt.Purpose != termsPurpose {
			continue
		}
		if receipt.valid() {
			return receipt.termsReceipt, termsReceiptNoIssue
		}
		if receipt.Version == legal.Version {
			sawCurrent = true
		} else if receipt.wellFormed() {
			sawOther = true
		}
	}
	// A historical receipt must not mask a failed check for the current version.
	if sawOther && !sawCurrent {
		return termsReceipt{}, termsVersionChanged
	}
	return termsReceipt{}, termsReceiptUnverified
}

func (c *Console) acceptTerms() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return fmt.Errorf("程序正在退出")
	}
	receipts, present, err := readTermsReceipts(c.files().Terms)
	if err != nil {
		if !c.terms.valid() {
			c.termsConfirmationIssue = termsReceiptUnreadable
		}
		return err
	}
	receipt, issue := c.findAcceptedTerms(receipts, present)
	if !receipt.valid() {
		if !c.terms.valid() {
			c.termsConfirmationIssue = issue
		}
		receipt = termsReceipt{legal.Version, legal.Hash(), time.Now().UTC()}
		plain, err := json.Marshal(protectedTerms{termsPurpose, receipt})
		if err != nil {
			return err
		}
		defer clear(plain)
		cipher, err := c.termsProtection.protect(plain)
		if err != nil {
			return err
		}
		slot, err := json.Marshal(cipher)
		if err != nil {
			return err
		}
		if len(receipts) == maxTermsReceipts {
			receipts = receipts[1:]
		}
		receipts = append(receipts, slot)
		b, err := json.Marshal(termsEnvelope{2, "dpapi-current-user", receipts})
		if err != nil {
			return err
		}
		if len(b) > maxTermsBytes {
			return fmt.Errorf("条款确认记录超过 %d 字节上限", maxTermsBytes)
		}
		if err = workfiles.Write(c.files().Terms, b); err != nil {
			return err
		}
	}
	c.terms = receipt
	c.termsConfirmationIssue = termsReceiptNoIssue
	c.cancelTermsExitLocked()
	if c.client != nil {
		if proxy, ok := c.client.Transport.(*mihomoTransport); ok && proxy.core == nil && c.settings.nodeSnapshot != "" {
			dial, client, err := c.networkFor(c.settings)
			if err != nil {
				proxy.startupError = "代理启动失败，请检查节点和日志，修复后重启程序"
				c.termsStartupFailed = true
				c.reportFault("upstream:start", err)
				return fmt.Errorf("%w: %v", errTermsStartup, err)
			}
			c.upstreamDial, c.client = dial, client
			proxy.Retire()
		}
	}
	c.startPendingUpdateCheckLocked()
	if err := c.startUpstreamServicesLocked(); err != nil {
		c.termsStartupFailed = true
		return fmt.Errorf("%w: %v", errTermsStartup, err)
	}
	c.termsStartupFailed = false
	return nil
}

// Called with mu held; Stop alone cannot invalidate a callback waiting for mu.
func (c *Console) cancelTermsExitLocked() {
	c.termsExitGeneration++
	if c.termsExitTimer != nil {
		c.termsExitTimer.Stop()
		c.termsExitTimer = nil
	}
}

func (c *Console) termsPagePresence(pageID string, leaving bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || pageID == "" || pageID != c.termsPageID ||
		c.terms.valid() {
		return
	}
	c.cancelTermsExitLocked()
	if !leaving {
		return
	}
	generation := c.termsExitGeneration
	c.termsExitTimer = time.AfterFunc(time.Minute, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closing || generation != c.termsExitGeneration {
			return
		}
		c.termsExitTimer = nil
		c.closing = true // serialize timeout with terms acceptance
		slog.Info("使用条款页面等待超时", "event_name", "terms_page_timeout")
		c.RequestExit()
	})
}

// The gate precedes all application routes, including read APIs that can start work.
type termsEntry struct {
	PageID string `json:"pageID"`
}

func (c *Console) serveConsolePage(w http.ResponseWriter, entry *termsEntry) {
	c.serveWebUI(w, "console", "WebUI", map[string]any{"termsGate": entry})
}

func (c *Console) serveTerms(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == "GET" && r.URL.Path == "/api/terms/current" {
		c.mu.Lock()
		accepted, issue := c.terms.valid(), c.termsConfirmationIssue
		c.mu.Unlock()
		status := map[string]any{"text": legal.Text, "version": legal.Version, "sha256": legal.Hash(), "accepted": accepted, "needsConfirmation": issue != termsReceiptNoIssue}
		if !accepted {
			hosts := c.editor.hosts.status()
			if hosts.readErr != nil {
				status["hostsManaged"] = nil
			} else {
				status["hostsManaged"] = hosts.Managed
			}
		}
		if issue == termsReceiptUnreadable {
			status["receiptReadError"] = termsReceiptReadMessage
		} else if issue == termsVersionChanged {
			status["versionChanged"] = true
		}
		writeJSON(w, status)
		return true
	}
	if r.Method == "GET" && r.URL.Path == "/terms.txt" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, legal.Text)
		return true
	}
	if r.Method == "GET" && (r.URL.Path == "/terms" || (r.URL.Path == "/" && !c.termsAccepted())) {
		if c.termsAccepted() {
			c.serveWebUI(w, "terms", "使用条款", nil)
			return true
		}
		c.mu.Lock()
		c.cancelTermsExitLocked()
		c.termsPageID = rand.Text()
		pageID := c.termsPageID
		c.mu.Unlock()
		c.serveConsolePage(w, &termsEntry{PageID: pageID})
		return true
	}
	if r.URL.Path == "/api/terms/leave" || r.URL.Path == "/api/terms/return" {
		if r.Method != "POST" {
			http.Error(w, "method not allowed", 405)
			return true
		}
		if !c.allowManagement(w, r) {
			return true
		}
		var input struct {
			PageID string `json:"pageID"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&input) != nil || input.PageID == "" {
			http.Error(w, "invalid page", 400)
			return true
		}
		c.termsPagePresence(input.PageID, r.URL.Path == "/api/terms/leave")
		writeJSON(w, map[string]bool{"ok": true})
		return true
	}
	if r.URL.Path == "/api/terms/accept" {
		if r.Method != "POST" {
			http.Error(w, "method not allowed", 405)
			return true
		}
		if !c.allowManagement(w, r) {
			return true
		}
		var input struct {
			Version       string `json:"version"`
			Hash          string `json:"sha256"`
			Agree         bool   `json:"agree"`
			ContentRights bool   `json:"contentRights"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&input) != nil || !input.Agree || !input.ContentRights || input.Version != legal.Version || input.Hash != legal.Hash() {
			http.Error(w, "请重新阅读当前条款并主动确认同意及内容授权声明", 400)
			return true
		}
		if err := c.acceptTerms(); err != nil {
			if errors.Is(err, errTermsStartup) {
				slog.Error("条款确认后的服务启动失败", "event_name", "terms_startup_failed", "error", err)
				writeJSON(w, map[string]any{"ok": true, "warning": "条款已保存，但代理或网络监测启动失败；请检查设置和日志，修复后重启程序。"})
				return true
			}
			c.reportFault("terms:accept", err)
			slog.Error("使用条款确认失败", "event_name", "terms_accept_failed", "error", err)
			message := "无法安全保存同意记录：需要 Windows 当前用户保护及可写的配置目录，请检查运行环境和日志后重试"
			if errors.Is(err, errTermsReceiptRead) {
				message = termsReceiptReadMessage
			}
			http.Error(w, message, http.StatusInternalServerError)
			return true
		}
		c.reportFault("terms:accept", nil)
		writeJSON(w, map[string]bool{"ok": true})
		// Consent is already durable. Do not hold the response open during UAC.
		go c.autoStart()
		return true
	}
	// A user declining new terms can still undo a previous installation's mapping.
	// Continue through the usual management authorization and restore handler.
	if r.Method == http.MethodPost && r.URL.Path == "/api/activation/restore" {
		return false
	}
	if !c.termsAccepted() && r.URL.Path != "/api/identity" && r.URL.Path != "/api/exit" && r.URL.Path != "/api/restart" && !strings.HasPrefix(r.URL.Path, "/assets/") && r.URL.Path != "/about" && r.URL.Path != "/help" {
		http.Error(w, "请先打开 WebUI 阅读并同意使用条款", http.StatusPreconditionRequired)
		return true
	}
	return false
}
