package console

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/catalogmeta"
)

// Only explicitly selected fields go into the environment file. In particular,
// settings, activation errors, queue filenames and OS error strings are private.
type diagnosticFields map[string]any

type diagnosticEnvironment struct {
	CollectedAt      time.Time                        `json:"collectedAt"`
	OS               string                           `json:"os"`
	ProcessArch      string                           `json:"processArch"`
	Policy           diagnosticFields                 `json:"policy"`
	ProxyEnvironment map[string]bool                  `json:"proxyEnvironment"`
	Gateway          diagnosticFields                 `json:"gateway"`
	Activation       diagnosticFields                 `json:"activation"`
	Queue            diagnosticFields                 `json:"queue"`
	Upstream         string                           `json:"upstream"`
	CurrentGETs      diagnosticFields                 `json:"currentGETs"`
	Connectivity     *networkConnectivityStatus       `json:"connectivity"`
	Probes           map[string]diagnosticObservation `json:"probes"`
}

// Private inputs to local queries. Never serialize addresses supplied by the user.
type diagnosticTargets struct {
	hosts               *hostsController
	webUI, http, https  netip.AddrPort
	httpPort, httpsPort int
	proxy               netip.Addr
	routes              *cacheproxy.DownloadRoutes
	service             *cacheproxy.Server
}

// Caller holds c.mu only to copy the live state. No system probes or port binds.
func (c *Console) diagnosticEnvironmentLocked() (*diagnosticEnvironment, diagnosticTargets) {
	s, a, q := c.settings, c.activation, c.queue.snapshot()
	targets := diagnosticTargets{hosts: c.editor.hosts, httpPort: c.videoPort, httpsPort: c.httpsPort, routes: c.downloadRoutes, service: c.service}
	targets.webUI, _ = netip.ParseAddrPort(c.address)
	if c.videoListener != nil {
		targets.http = c.videoListener.Addr().(*net.TCPAddr).AddrPort()
	}
	if c.https != nil {
		targets.https = c.https.listener.Addr().(*net.TCPAddr).AddrPort()
	}
	upstream := s.effectiveUpstream()
	if upstream == "external-socks5" {
		address, _ := netip.ParseAddrPort(s.SOCKS5Address)
		targets.proxy = address.Addr()
	}
	gateway := diagnosticFields{
		"pid": os.Getpid(), "processStarted": c.identity.Started, "webUIPort": targets.webUI.Port(),
		"running": c.httpServer != nil, "serviceError": c.cdnError != "",
		"restoreOnStopOrExit": s.RestoreHostsOnStopOrExit, "exitRestorePrepared": c.editor.hosts.prepared.Load(),
	}
	for key, endpoint := range map[string]netip.AddrPort{"http": targets.http, "https": targets.https} {
		if endpoint.IsValid() && endpoint.Addr().IsLoopback() {
			gateway[key] = endpoint.String()
		}
	}
	activation := diagnosticFields{"phase": a.Phase, "error": a.Error != "", "connectionError": a.ConnectionError != ""}
	for name, stamp := range map[string]time.Time{"started": a.Started, "readyAt": a.ReadyAt, "firstRequest": a.FirstRequest} {
		if !stamp.IsZero() {
			activation[name] = stamp
		}
	}
	return &diagnosticEnvironment{
		CollectedAt: time.Now(), OS: runtime.GOOS, ProcessArch: runtime.GOARCH,
		Policy: diagnosticFields{
			"logLevel": s.LogLevel, "logBudgetBytes": s.LogBudgetBytes,
			"requestRetentionMode": s.RequestRetentionMode, "requestRetentionDays": s.RequestRetentionDays,
		},
		Gateway: gateway, Activation: activation, Upstream: upstream,
		Queue: diagnosticFields{
			"desired": c.queueDesired, "running": q.Running, "logFound": q.File != "",
			"readError": q.LogError != "", "startError": c.actionErrors["queue"] != "",
			"songs": len(q.Songs), "active": len(q.Active),
		},
	}, targets
}

func (e *diagnosticEnvironment) collect(ctx context.Context, input diagnosticRange, t diagnosticTargets, n *networkDiagnostics) {
	e.ProxyEnvironment = make(map[string]bool)
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
		e.ProxyEnvironment[key] = os.Getenv(key) != ""
	}
	if n != nil {
		status, _ := n.connectivitySnapshot()
		if status.Run != 0 || status.LastResult != nil {
			// The completed result already contains all rows. Only a running
			// measurement can also have a separate set of partial observations.
			if !status.Running && status.LastResult != nil {
				status.Results = nil
			}
			e.Connectivity = &status
		}
	}
	if t.service != nil {
		gets := t.service.CurrentGETs()
		rows := make([]diagnosticFields, 0, len(gets.Requests))
		for _, r := range gets.Requests {
			rows = append(rows, diagnosticFields{"id": r.ID, "at": r.At, "origin": r.Origin, "status": r.Status, "bytes": r.Bytes, "responseBytes": r.ResponseBytes})
		}
		e.CurrentGETs = diagnosticFields{"total": gets.Total, "requests": rows, "truncated": gets.Total > len(rows)}
	}
	probes := platformDiagnosticProbes(input, t)
	probes["hosts"] = func(context.Context) (any, error) { return diagnosticHosts(t, os.Open) }
	// Local APIs may block even without a network request. Each worker publishes
	// once into a buffered channel and never modifies the archive or console.
	limited, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	e.Probes = collectDiagnosticProbes(limited, probes)
}

type diagnosticProbe func(context.Context) (any, error)

type diagnosticObservation struct {
	CollectedAt time.Time      `json:"collectedAt"`
	Status      string         `json:"status"`
	Code        *syscall.Errno `json:"code,omitempty"`
	Data        any            `json:"data,omitempty"`
}

var errDiagnosticTruncated = errors.New("diagnostic limit reached")
var errDiagnosticHostsBusy = errors.New("hosts operation in progress")

func diagnosticErrorCode(err error) *syscall.Errno {
	var code syscall.Errno
	if errors.As(err, &code) {
		return &code
	}
	return nil
}

func collectDiagnosticProbes(ctx context.Context, probes map[string]diagnosticProbe) map[string]diagnosticObservation {
	type result struct {
		name  string
		value diagnosticObservation
	}
	results := make(chan result, len(probes))
	for name, probe := range probes {
		go func() {
			data, err := probe(ctx)
			value := diagnosticObservation{CollectedAt: time.Now(), Status: "ok", Data: data}
			if err != nil {
				value.Status = "unavailable"
				if data != nil {
					value.Status = "partial"
				}
				if errors.Is(err, errDiagnosticTruncated) {
					value.Status = "truncated"
				}
				if errors.Is(err, errDiagnosticHostsBusy) {
					value.Status = "busy"
				}
				value.Code = diagnosticErrorCode(err)
			}
			results <- result{name, value}
		}()
	}
	out := make(map[string]diagnosticObservation, len(probes))
	for len(out) < len(probes) {
		select {
		case r := <-results:
			out[r.name] = r.value
		case <-ctx.Done():
			for name := range probes {
				if _, ok := out[name]; !ok {
					out[name] = diagnosticObservation{CollectedAt: time.Now(), Status: "timeout"}
				}
			}
		}
	}
	return out
}

func (e *diagnosticEnvironment) issues() []string {
	var issues []string
	for name, probe := range e.Probes {
		if probe.Status != "ok" {
			issues = append(issues, name+": "+probe.Status)
		}
	}
	sort.Strings(issues)
	return issues
}

const diagnosticHostsLimit = 4 << 20

// The two probes can read together. Yield to a pending helper operation and
// release the file and lock before parsing, even if the export timed out.
func (h *hostsController) readDiagnosticHosts(open func(string) (*os.File, error)) (os.FileInfo, []byte, error) {
	if !h.fileMu.TryRLock() {
		return nil, nil, errDiagnosticHostsBusy
	}
	defer h.fileMu.RUnlock()
	f, err := open(h.path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, diagnosticHostsLimit+1))
	return info, data, err
}

func diagnosticHosts(t diagnosticTargets, open func(string) (*os.File, error)) (any, error) {
	info, data, err := t.hosts.readDiagnosticHosts(open)
	if info == nil {
		return nil, err
	}
	result := diagnosticFields{"size": info.Size(), "modifiedAt": info.ModTime(), "standardPath": strings.EqualFold(t.hosts.path, hostsPath()), "bytesRead": len(data)}
	if err != nil {
		return result, err
	}
	if len(data) > diagnosticHostsLimit {
		return result, errDiagnosticTruncated
	}
	if int64(len(data)) < info.Size() {
		return result, io.ErrUnexpectedEOF
	}
	text := string(data)
	result["nul"] = strings.ContainsRune(text, 0)
	result["bom"] = strings.HasPrefix(text, "\xef\xbb\xbf") || strings.HasPrefix(text, "\xff\xfe") || strings.HasPrefix(text, "\xfe\xff")
	hosts, count := inspectHostMappings(text)
	result["entries"], result["managed"], result["conflict"], result["ready"] = count, hosts.Managed, hosts.Conflict, hosts.Ready
	if count == 0 && strings.Contains(strings.ToLower(strings.ReplaceAll(text, "\x00", "")), catalogmeta.UdonHost) {
		// The domain may appear only in a comment or in an unreadable entry.
		result["targetTextWithoutMapping"] = true
	}
	if hosts.Ready {
		result["gateway"] = hosts.listenIP()
	}
	if t.http.IsValid() {
		result["matchesListener"] = hosts.Ready && hosts.listenIP() == t.http.Addr().String()
	}
	return result, nil
}
