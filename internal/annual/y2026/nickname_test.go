package annual2026

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPosterNickname(t *testing.T) {
	const self = "usr_01234567-89ab-cdef-0123-456789abcdef"
	const prefix = "2026.11.01 12:00:00 Debug      -  "
	ctx := t.Context()
	logs := t.TempDir()
	source := filepath.Join(t.TempDir(), "vrcx.sqlite3")
	db := database(t, source)
	execute(t, db, "CREATE TABLE usr0123456789abcdef0123456789abcdef_user_profile(id INTEGER)")
	execute(t, db, "CREATE TABLE gamelog_join_leave(id INTEGER, user_id TEXT, display_name TEXT, created_at TEXT, type TEXT)")
	execute(t, db, `INSERT INTO gamelog_join_leave VALUES(1,?,'Old','2026-01-01','OnPlayerJoined'),
 (2,?,'Local','2026-01-02','OnPlayerLeft'),(3,'someone else','Guest','2026-01-03','OnPlayerJoined')`, self, self)
	write := func(file, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(logs, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("output_log_2026-11-01.txt", prefix+"[Behaviour] User Authenticated: Earlier ("+self+")\n")
	const latest = "output_log_2026-11-02.txt"
	write(latest, prefix+"[Behaviour] OnPlayerJoined Guest ("+self+")\n"+prefix+"[Chat] [Behaviour] User Authenticated: Spoof ("+self+")")
	if Nickname(ctx, logs, "") != "" {
		t.Fatal("used an old log or participant")
	}
	if Nickname(ctx, logs, source) != "Local" {
		t.Fatal("did not find the selected local profile")
	}
	current := prefix + "[Authentication - client] Preforming post login checks for 舞友 1 (" + self + ")\r\n"
	write(latest, current)
	if Nickname(ctx, logs, source) != "舞友 1" {
		t.Fatal("login should take precedence")
	}
	write(latest, current+strings.ReplaceAll(current, "01234567-", "11234567-"))
	if Nickname(ctx, logs, source) != "" {
		t.Fatal("ambiguous login should be anonymous")
	}
	write(latest, prefix+"[Behaviour] User Authenticated: Invalid\u202e ("+self+")")
	if Nickname(ctx, logs, source) != "" {
		t.Fatal("unsafe display name")
	}
	write(latest, prefix+"[Behaviour] User Authenticated: Signed In ("+self+")")
	if Nickname(ctx, logs, "") != "Signed In" {
		t.Fatal("legacy login line")
	}
	execute(t, db, "CREATE TABLE usr11111111111111111111111111111111_user_profile(id INTEGER)")
	if Nickname(ctx, "", source) != "" {
		t.Fatal("picked one of multiple local accounts")
	}
}
