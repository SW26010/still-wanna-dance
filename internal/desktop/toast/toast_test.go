package toast

import (
	"encoding/xml"
	"errors"
	"runtime"
	"slices"
	"testing"
)

func TestPayload(t *testing.T) {
	for _, tc := range []struct {
		title, body string
		want        []string
	}{
		{"标题 🎶", "", []string{"标题 🎶"}},
		{"<A&B>", "</text><actions/>\n你好 😺", []string{"<A&B>", "</text><actions/>\n你好 😺"}},
		{"plain", "nul\x00byte", []string{"plain", "nul�byte"}},
	} {
		var doc struct {
			XMLName xml.Name `xml:"toast"`
			Binding struct {
				Template string   `xml:"template,attr"`
				Text     []string `xml:"text"`
			} `xml:"visual>binding"`
			Audio struct {
				Silent bool `xml:"silent,attr"`
			} `xml:"audio"`
		}
		if err := xml.Unmarshal([]byte(payload(tc.title, tc.body)), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Binding.Template != "ToastGeneric" || !doc.Audio.Silent || !slices.Equal(doc.Binding.Text, tc.want) {
			t.Fatalf("unexpected toast: %+v", doc)
		}
	}
}

func TestShowRejectsBlankTitle(t *testing.T) {
	if err := Show(" \t\n", "body"); err == nil || errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestUnsupportedPlatform(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows implements Show")
	}
	if !errors.Is(Show("Title", ""), errors.ErrUnsupported) {
		t.Fatal("expected unsupported platform")
	}
}
