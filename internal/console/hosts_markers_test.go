package console

import (
	"strings"
	"testing"
)

func TestHostsRemovalPreservesLineBoundaries(t *testing.T) {
	const entry = "\r\n127.0.0.1 api.udon.dance # SWD managed"
	const user = "127.0.0.1 api.udon.dance # user"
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
			t.Errorf("middle %q: got %q, want %q, %v", before, got, want+user, err)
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
