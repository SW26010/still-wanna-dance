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
	"testing"

	"golang.org/x/sys/windows"

	"still-wanna-dance/internal/desktop"
)

func TestDiagnosticHostsSharing(t *testing.T) {
	targets := diagnosticTargets{hostsPath: hostsFixture(t, "127.0.0.1 api.udon.dance\n")}
	path, err := windows.UTF16PtrFromString(targets.hostsPath)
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
