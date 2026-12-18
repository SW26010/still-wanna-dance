package console

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostsRemovalPreservesLineBoundaries(t *testing.T) {
	for _, managedIP := range []string{"127.115.119.100", "127.0.0.1", "127.83.87.68"} {
		userIP := "127.0.0.1"
		if managedIP == userIP {
			userIP = "127.115.119.100"
		}
		entry := "\r\n" + managedIP + " api.udon.dance # SWD managed"
		user := userIP + " api.udon.dance # user"
		for _, before := range []string{"", "# keep", "192.0.2.1 other.test", "# keep\n", "# keep\r\n"} {
			for _, suffix := range []string{"", "\r\n"} {
				got, err := transformHosts(before+entry+suffix, "disable")
				if err != nil || got != before {
					t.Errorf("EOF %q: got %q, %v", before, got, err)
				}
			}
			want := before
			if before != "" && !strings.HasSuffix(before, "\n") {
				want += "\r\n"
			}
			got, err := transformHosts(before+entry+"\r\n"+user, "disable")
			if err != nil || got != want+user || !inspectHosts(got).Ready {
				t.Errorf("middle %s: got %q, want %q, %v", managedIP, got, want+user, err)
			}
		}
	}
}

func TestHostsReadFailureWithLegacyListener(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	h := newHostsController(filepath.Join(t.TempDir(), "missing"), nil)
	defer h.close(false)
	_, readErr := os.ReadFile(h.path)
	if got := h.status().forGateway(l); got.Conflict || got.Ready || got.Message != readErr.Error() {
		t.Fatal("read failure masked by gateway address", got)
	}
}

func TestHostsGatewayAddresses(t *testing.T) {
	retired := hostsBaseline + "\r\n127.83.87.68 api.udon.dance # user\r\n"
	if s := inspectHosts(retired); !s.Conflict || s.Managed || s.Ready {
		t.Fatal("retired user mapping was not a conflict", s)
	}
	if got, err := transformHosts(retired, "disable"); err != nil || got != retired {
		t.Fatal("changed retired user mapping", got, err)
	}
	for _, ip := range []string{"127.115.119.100", "127.0.0.1"} {
		user := hostsBaseline + ip + "\tAPI.UDON.DANCE. # user\r\n"
		if s := inspectHosts(user); !s.Ready || s.Managed || s.listenIP() != ip {
			t.Fatal("user mapping was not recognized", s)
		}
		for _, action := range []string{"enable", "disable"} {
			if got, err := transformHosts(user, action); err != nil || got != user {
				t.Fatal("user mapping changed", action, err, got)
			}
		}
	}
	legacy := "\r\n127.0.0.1 api.udon.dance # SWD managed\r\n"
	current := "127.115.119.100 api.udon.dance # user\r\n"
	for _, mixed := range []string{legacy + current, current + legacy} {
		if s := inspectHosts(mixed); !s.Conflict || s.Ready || !s.Managed {
			t.Fatal("ambiguous routing or managed entry missed", s)
		}
		if _, err := transformHosts(mixed, "enable"); err == nil {
			t.Fatal("accepted two different gateway IPs")
		}
		if got, err := transformHosts(mixed, "disable"); err != nil || got != current {
			t.Fatal("failed to remove only the owned mapping", got, err)
		}
	}
}

func TestHostsPreservesOtherMarkers(t *testing.T) {
	original := "127.0.0.1 localhost\r\n\r\n127.0.0.1 play.udon.dance # SWD managed\r\n\r\n127.0.0.1 nya.xin.moe # StepStash managed\r\n# SWD managed: unrelated note\r\n"
	enabled, err := transformHosts(original, "enable")
	if err != nil || !strings.Contains(enabled, marker) {
		t.Fatal(enabled, err)
	}
	restored, err := transformHosts(enabled, "disable")
	if err != nil || restored != original {
		t.Fatal(restored, err)
	}
	restored, err = transformHosts(strings.TrimSuffix(enabled, "\r\n"), "disable")
	if err != nil || restored != original {
		t.Fatalf("restore without final CRLF: %q, %v", restored, err)
	}
	for _, edited := range []string{
		"127.83.87.68 api.udon.dance extra.test " + marker,
		"127.0.0.2 api.udon.dance " + marker,
		"127.0.0.1\tAPI.UDON.DANCE. " + marker,
		"127.0.0.1 another.example api.udon.dance " + marker,
		"127.0.0.1 api.udon.dance " + marker + " ",
		"127.0.0.1 api.udon.dance " + marker + " # edited",
	} {
		if !hasManagedHosts(edited) {
			t.Fatalf("modified API entry lost ownership: %q", edited)
		}
		if _, err := transformHosts(original+"\r\n"+edited, "disable"); err == nil {
			t.Fatalf("modified API entry accepted: %q", edited)
		}
	}
}
