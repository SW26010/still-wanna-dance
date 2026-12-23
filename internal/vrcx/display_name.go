package vrcx

import (
	"context"
	"regexp"
)

// LocalDisplayName is an optional, read-only lookup for an explicitly selected
// source. Per-account tables identify a local profile. A video row identifies
// the initiator instead, who can be anyone in the instance.
func LocalDisplayName(ctx context.Context, path string) string {
	db, err := openSource(ctx, path)
	if err != nil {
		return ""
	}
	defer db.Close()
	var profile string
	err = db.QueryRowContext(ctx, `SELECT min(name) FROM sqlite_master WHERE type='table'
  AND name GLOB 'usr*_user_profile' AND length(name)=48
  HAVING count(*)=1 AND EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='gamelog_join_leave')`).Scan(&profile)
	if err != nil {
		return ""
	}
	match := regexp.MustCompile(`^usr([a-f0-9]{8})([a-f0-9]{4})([a-f0-9]{4})([a-f0-9]{4})([a-f0-9]{12})_user_profile$`).FindStringSubmatch(profile)
	if match == nil {
		return ""
	}
	id := "usr_" + match[1] + "-" + match[2] + "-" + match[3] + "-" + match[4] + "-" + match[5]
	var name string
	err = db.QueryRowContext(ctx, `SELECT display_name FROM gamelog_join_leave WHERE user_id=?
  AND type IN ('OnPlayerJoined','OnPlayerLeft') AND typeof(display_name)='text'
  AND length(display_name) BETWEEN 1 AND 128 ORDER BY created_at DESC,id DESC LIMIT 1`, id).Scan(&name)
	if err != nil {
		return ""
	}
	return name
}
