package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"still-wanna-dance/internal/desktop"
)

func TestDiagnosticHostsSharing(t *testing.T) {
	hosts, _ := fixtureHostsController(t, "127.0.0.1 api.udon.dance\n")
	targets := diagnosticTargets{hosts: hosts}
	path, err := windows.UTF16PtrFromString(hosts.path)
	if err != nil {
		t.Fatal(err)
	}
	// A held DELETE access needs FILE_SHARE_DELETE even for a read-only observer.
	lock, err := windows.CreateFile(path, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(lock)
	if _, err = diagnosticHosts(targets, os.Open); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatal("ordinary read", err)
	}
	wide, err := diagnosticHosts(targets, openSharedHostsReadOnly)
	if err != nil || wide.(diagnosticFields)["entries"] != 1 {
		t.Fatal("wide share read", wide, err)
	}
}

func TestDiagnosticHostsYieldToRestore(t *testing.T) {
	for name, open := range map[string]func(string) (*os.File, error){"ordinary": os.Open, "wide": openSharedHostsReadOnly} {
		t.Run(name, func(t *testing.T) {
			h, _ := fixtureHostsController(t, hostsBaseline)
			if err := h.change("enable", true); err != nil {
				t.Fatal(err)
			}
			targets := diagnosticTargets{hosts: h}
			restored := make(chan error, 1)
			value, err := diagnosticHosts(targets, func(path string) (*os.File, error) {
				f, err := open(path)
				if err != nil {
					return nil, err
				}
				// Hold a real file handle until restoration has requested exclusive
				// access. Further exports should skip both reads without waiting.
				go func() { restored <- h.change("disable", true) }()
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				for {
					probes := collectDiagnosticProbes(ctx, map[string]diagnosticProbe{
						"hosts": func(context.Context) (any, error) { return diagnosticHosts(targets, os.Open) },
						"wide":  platformDiagnosticProbes(diagnosticRange{}, targets)["hostsWideShare"],
					})
					if probes["hosts"].Status == "busy" && probes["wide"].Status == "busy" {
						return f, nil
					}
					if ctx.Err() != nil {
						t.Errorf("diagnostic reads did not yield: %+v", probes)
						return f, nil
					}
					time.Sleep(time.Millisecond)
				}
			})
			if err != nil || value.(diagnosticFields)["ready"] != true {
				t.Fatal("initial observation lost", value, err)
			}
			if err := <-restored; err != nil || readHostsFixture(t, h.path) != hostsBaseline {
				t.Fatal("diagnostic handle interfered with restore", err)
			}
		})
	}
}

func TestDiagnosticWindowsFieldErrors(t *testing.T) {
	// A null process handle can still return the native architecture. Supply
	// a definite failure and use an invalid registry key without changing it.
	probes := collectDiagnosticProbes(t.Context(), map[string]diagnosticProbe{
		"windows": func(context.Context) (any, error) {
			data := diagnosticFields{"build": 12345}
			return data, diagnosticArchitecture(data, 0, windows.ERROR_ACCESS_DENIED)
		},
		"dnsClient": func(context.Context) (any, error) {
			data := diagnosticFields{"running": true}
			return data, diagnosticDatabasePath(data, 0)
		},
	})
	for name, field := range map[string]string{"windows": "architecture", "dnsClient": "standardDatabasePath"} {
		probe := probes[name]
		if probe.Status != "partial" || probe.Code == nil || *probe.Code == 0 {
			t.Fatal(name, probe)
		}
		row := probe.Data.(diagnosticFields)
		code, _ := row[field+"ErrorCode"].(*syscall.Errno)
		if value, ok := row[field]; !ok || value != nil || code == nil || *code != *probe.Code {
			t.Fatal(name, row)
		}
	}
	if probes["windows"].Data.(diagnosticFields)["build"] != 12345 || probes["dnsClient"].Data.(diagnosticFields)["running"] != true {
		t.Fatal("lost other fields", probes)
	}
}

func TestDiagnosticDNSCacheResults(t *testing.T) {
	var ids diagnosticInterfaces
	for _, qtype := range []uint16{windows.DNS_TYPE_A, windows.DNS_TYPE_AAAA} {
		for _, code := range []syscall.Errno{windows.DNS_ERROR_RCODE_NAME_ERROR, windows.DNS_INFO_NO_RECORDS, windows.DNS_ERROR_RECORD_DOES_NOT_EXIST} {
			rows, err := ids.cachedDNSRows(qtype, nil, code)
			if err != nil || rows == nil || len(rows) != 0 {
				t.Errorf("type %d, cache miss %d: got %#v, %v, want empty array and no error", qtype, code, rows, err)
			}
		}
		rows, err := ids.cachedDNSRows(qtype, nil, windows.DNS_ERROR_RECORD_TIMED_OUT)
		if rows != nil || err != windows.DNS_ERROR_RECORD_TIMED_OUT {
			t.Errorf("type %d: lost DNS timeout: %#v, %v", qtype, rows, err)
		}
	}
}

func TestDiagnosticNetworkFieldErrors(t *testing.T) {
	probes := collectDiagnosticProbes(t.Context(), map[string]diagnosticProbe{
		"network": func(context.Context) (any, error) {
			var ids diagnosticInterfaces
			target := diagnosticAddress(netip.MustParseAddr("192.0.2.1"))
			adapter := diagnosticFields{"type": 6}
			ids.fieldError(target, "interface", windows.ERROR_NETWORK_UNREACHABLE)
			ids.fieldError(adapter, "hardware", &os.PathError{Op: "query", Path: "private", Err: windows.ERROR_ACCESS_DENIED})
			return diagnosticFields{"gateway": target, "adapters": []diagnosticFields{adapter}}, errors.Join(ids.errs...)
		},
	})
	network := probes["network"]
	if network.Status != "partial" || network.Code == nil || *network.Code != windows.ERROR_NETWORK_UNREACHABLE {
		t.Fatal(network)
	}
	data, err := json.Marshal(network.Data)
	if err != nil || bytes.Contains(data, []byte("private")) {
		t.Fatal("network error leaked private details", err)
	}
	var result struct {
		Gateway  diagnosticFields
		Adapters []diagnosticFields
	}
	if err := json.Unmarshal(data, &result); err != nil || len(result.Adapters) != 1 {
		t.Fatal(string(data), err)
	}
	if r := result.Gateway; r["interface"] != nil || r["interfaceErrorCode"] != float64(windows.ERROR_NETWORK_UNREACHABLE) || r["family"] != float64(4) {
		t.Fatal(r)
	}
	if r := result.Adapters[0]; r["hardware"] != nil || r["hardwareErrorCode"] != float64(windows.ERROR_ACCESS_DENIED) || r["type"] != float64(6) {
		t.Fatal(r)
	}
}

func TestDiagnosticEventFieldsAndLimit(t *testing.T) {
	const event = `<Event xmlns="http://schemas.microsoft.com/win/2004/08/events/event"><System><EventID>1011</EventID><TimeCreated SystemTime="2026-12-12T13:14:36.1234567Z"/><Computer>private</Computer></System><EventData><Data>private</Data></EventData></Event>`
	for _, count := range []int{0, 1, 64, 65} {
		rows, err := readDiagnosticEvents(strings.NewReader("<Events>" + strings.Repeat(event, count) + "</Events>"))
		if len(rows) != min(count, 64) || (count == 65) != errors.Is(err, errDiagnosticTruncated) {
			t.Fatal(count, err, len(rows))
		}
		data, err := json.Marshal(rows)
		if err != nil || bytes.Contains(data, []byte("private")) || count > 0 && (!bytes.Contains(data, []byte("1011")) || !bytes.Contains(data, []byte("2026-12-12T13:14:36.1234567Z"))) {
			t.Fatal("unexpected event data")
		}
	}
}

func TestDiagnosticLocalListeners(t *testing.T) {
	listener, err := net.Listen("tcp4", gatewayIP+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ep := listener.Addr().(*net.TCPAddr).AddrPort()
	client, err := net.Dial("tcp4", ep.String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	connection, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	status, err := desktop.LocalTCP4(map[string]netip.AddrPort{"gateway": ep, "other": netip.MustParseAddrPort("192.0.2.1:80")})
	if err != nil {
		t.Fatal(err)
	}
	local := status["gateway"]
	if len(status) != 1 || len(local.ListenerPIDs) != 1 || local.ListenerPIDs[0] != uint32(os.Getpid()) || local.LoopbackClients != 1 || local.Wildcard {
		t.Fatal(status)
	}
}
