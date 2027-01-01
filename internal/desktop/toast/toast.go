// Package toast sends local, silent Windows notifications on demand.
package toast

import (
	"encoding/xml"
	"errors"
	"strings"
)

const appID = "SW26010.StillWannaDance"

// Show submits plain text synchronously. Call it off the UI and playback
// threads. Success means Windows accepted the request, not that a banner
// was visible. There is no activation handler.
func Show(title, body string) error {
	if strings.TrimSpace(title) == "" {
		return errors.New("toast: missing title")
	}
	return show(appID, payload(title, body))
}

func payload(title, body string) string {
	var b strings.Builder
	b.WriteString(`<toast><visual><binding template="ToastGeneric"><text>`)
	xml.EscapeText(&b, []byte(title))
	if body != "" {
		b.WriteString("</text><text>")
		xml.EscapeText(&b, []byte(body))
	}
	b.WriteString(`</text></binding></visual><audio silent="true"/></toast>`)
	return b.String()
}
