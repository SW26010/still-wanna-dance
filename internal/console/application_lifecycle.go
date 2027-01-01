package console

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type ShutdownAction string

const (
	ShutdownExit          ShutdownAction = "exit"
	ShutdownRestart       ShutdownAction = "restart"
	lifecycleWriteTimeout                = time.Second
)

// A single immutable decision drives the owner, acknowledgements and observers.
// Closing the transport without a decision does not claim a planned exit.
type applicationLifecycle struct {
	once                 sync.Once
	action               ShutdownAction // published by closing requested; never changed again
	requested            chan struct{}
	mu                   sync.Mutex
	closing              bool
	stop                 chan struct{}
	drained              chan struct{}
	clients              map[context.Context]context.CancelFunc
	clientChanged        chan struct{}
	authorizationPending string
	authorizationChanged chan struct{}
}

func newApplicationLifecycle() *applicationLifecycle {
	return &applicationLifecycle{requested: make(chan struct{}), stop: make(chan struct{}), drained: make(chan struct{}), clients: make(map[context.Context]context.CancelFunc)}
}

func (l *applicationLifecycle) snapshot() ShutdownAction {
	select {
	case <-l.requested:
		return l.action
	default:
		return "running"
	}
}

// Hosts operations are serialized. An ID lets a page dismiss just this wait,
// including across reconnects. This is independent of successful authorization.
func (l *applicationLifecycle) setAuthorizing(waiting bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if waiting {
		l.authorizationPending = rand.Text()
	} else {
		l.authorizationPending = ""
	}
	if l.authorizationChanged != nil {
		close(l.authorizationChanged)
		l.authorizationChanged = nil
	}
}

func (l *applicationLifecycle) authorizationSnapshot() (string, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.authorizationChanged == nil {
		l.authorizationChanged = make(chan struct{})
	}
	return l.authorizationPending, l.authorizationChanged
}

func (l *applicationLifecycle) request(action ShutdownAction, acknowledge func(ShutdownAction)) {
	acknowledged := false
	l.once.Do(func() {
		// Flush the winning HTTP response before waking the application owner.
		// No Console/producer lock is held during the bounded socket write.
		if acknowledge != nil {
			acknowledge(action)
			acknowledged = true
		}
		l.action = action
		slog.Info("已请求关闭当前程序会话", "event_name", "application_shutdown_requested", "action", action)
		close(l.requested)
	})
	if acknowledge != nil && !acknowledged {
		acknowledge(l.snapshot())
	}
}

func (l *applicationLifecycle) attach(ctx context.Context, cancel context.CancelFunc) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return false
	}
	l.clients[ctx] = cancel
	l.notifyClientsLocked()
	return true
}

func (l *applicationLifecycle) detach(ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.clients, ctx)
	l.notifyClientsLocked()
	if l.closing && len(l.clients) == 0 {
		close(l.drained)
	}
}

func (l *applicationLifecycle) notifyClientsLocked() {
	if l.clientChanged != nil {
		close(l.clientChanged)
		l.clientChanged = make(chan struct{})
	}
}

func (l *applicationLifecycle) clientSnapshot() (int, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.clientChanged == nil {
		l.clientChanged = make(chan struct{})
	}
	return len(l.clients), l.clientChanged
}

func (l *applicationLifecycle) requestExitIfUnattended() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.clients) != 0 || l.closing {
		return false
	}
	l.request(ShutdownExit, nil)
	return true
}

func (l *applicationLifecycle) beginShutdown() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closing {
		l.closing = true
		close(l.stop)
		if len(l.clients) == 0 {
			close(l.drained)
		}
	}
}

// HTTP Shutdown does not own upgraded connections. Stop admission, let pending
// notifications finish, then force-close any peers that outlive the owner's grace.
func (l *applicationLifecycle) close(ctx context.Context) {
	l.beginShutdown()
	select {
	case <-l.drained:
		return
	case <-ctx.Done():
	}
	l.mu.Lock()
	clients := make([]context.CancelFunc, 0, len(l.clients))
	for _, cancel := range l.clients {
		clients = append(clients, cancel)
	}
	l.mu.Unlock()
	for _, cancel := range clients {
		cancel()
	}
}

func (c *Console) ShutdownRequested() <-chan struct{} { return c.lifecycle.requested }
func (c *Console) ShutdownAction() ShutdownAction     { return c.lifecycle.snapshot() }
func (c *Console) RequestExit()                       { c.lifecycle.request(ShutdownExit, nil) }

// WebUIConnected includes hidden tabs and consent/document pages. Reuse their
// lifecycle subscriptions rather than adding polling or separate presence state.
func (c *Console) WebUIConnected() bool {
	clients, _ := c.lifecycle.clientSnapshot()
	return clients != 0
}

func (c *Console) serveLifecycle(w http.ResponseWriter, r *http.Request) {
	serveLifecycle(w, r, c.address, c.lifecycle)
}

func serveLifecycle(w http.ResponseWriter, r *http.Request, address string, lifecycle *applicationLifecycle) {
	// This read-only notification is also available on the consent page. Native
	// WebSocket supplies Origin, not the API token header; never put tokens in URLs.
	if r.Method != http.MethodGet || !sameWebUIOrigin(r.Header.Get("Origin"), address) {
		http.Error(w, "invalid lifecycle origin or method", http.StatusForbidden)
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		http.Error(w, "invalid fetch site", http.StatusForbidden)
		return
	}
	ctx, cancelRead := context.WithCancel(r.Context())
	defer cancelRead()
	// Reserve admission before HTTP 101 reaches the client. Shutdown must also
	// drain a handler paused between the completed handshake and Accept's return.
	if !lifecycle.attach(ctx, cancelRead) {
		http.Error(w, "application is shutting down", http.StatusServiceUnavailable)
		return
	}
	defer lifecycle.detach(ctx)
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	if ctx.Err() != nil {
		return
	}
	go func() {
		// Reader handles control frames. Any data message ends this read-only
		// subscription. CloseRead in v1.8.12 calls Close from its own reader,
		// which waits for that same goroutine and defeats bounded cleanup.
		defer cancelRead()
		_, _, _ = conn.Reader(ctx)
	}()
	for {
		pending, changed := lifecycle.authorizationSnapshot()
		action := lifecycle.snapshot()
		select {
		case <-lifecycle.stop:
			// The decision can be published between the snapshot and stop.
			action = lifecycle.snapshot()
			if action == "running" {
				return
			}
		default:
		}
		if action != "running" {
			pending = ""
		}
		writeCtx, cancel := context.WithTimeout(ctx, lifecycleWriteTimeout)
		err := wsjson.Write(writeCtx, conn, struct {
			Action               ShutdownAction `json:"action"`
			AuthorizationPending string         `json:"authorizationPending,omitempty"`
		}{action, pending})
		cancel()
		if err != nil {
			return
		}
		if action != "running" {
			// The notification carries the decision. The deferred CloseNow must
			// not wait for a peer handshake: CloseNow cannot interrupt Close.
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-lifecycle.requested:
		case <-lifecycle.stop:
		}
	}
}
