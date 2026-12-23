package annual2026

import (
	"bufio"
	"context"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"still-wanna-dance/internal/vrclog"
	"still-wanna-dance/internal/vrcx"
	"still-wanna-dance/internal/workfiles"
)

// Match only login records in the latest session, never a room participant,
// chat line or player who selected a song. Some clients spell it "Preforming".
const loginLine = `^[0-9]{4}\.[0-9]{2}\.[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}\s+(?:Debug|Log)\s+-\s+(?:\[Authentication(?: - [^\]]+)?\] (?:Preforming|Performing) post login checks for |\[Behaviour\] User Authenticated: )(.+) \((usr_[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12})\)\s*$`

// Nickname runs only on poster open. The display name lives for one preview;
// the ID is used locally to reject ambiguity and never goes to the browser.
func Nickname(ctx context.Context, dir, source string) string {
	name, ambiguous := sessionName(ctx, dir)
	if ambiguous {
		return ""
	}
	if name == "" && source != "" {
		name = vrcx.LocalDisplayName(ctx, source)
	}
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 128 || strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
	}) >= 0 {
		return ""
	}
	return name
}

func sessionName(ctx context.Context, dir string) (string, bool) {
	path, err := vrclog.LatestPath(dir)
	if err != nil || path == "" {
		return "", false
	}
	info, err := os.Lstat(path)
	if err != nil || !workfiles.Regular(info) {
		return "", true
	}
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	// Bound the search to startup. A long session may contain gigabytes of logs.
	scan := bufio.NewScanner(io.LimitReader(file, 4<<20))
	scan.Buffer(nil, 1<<20)
	pattern := regexp.MustCompile(loginLine)
	var name, id string
	for scan.Scan() {
		if ctx.Err() != nil {
			return "", true
		}
		line := scan.Bytes()
		if len(line) > 1024 {
			continue
		}
		if match := pattern.FindSubmatch(line); match != nil {
			if id != "" && id != string(match[2]) {
				return "", true
			}
			name, id = string(match[1]), string(match[2])
		}
	}
	return name, scan.Err() != nil || ctx.Err() != nil
}
