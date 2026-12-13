package cacheproxy

import (
	"errors"

	"golang.org/x/sys/windows"
)

// transientFileRefusal reports whether err is one of the Windows pathname
// refusals that a publication rename can produce on the destination name.
// MoveFileEx keeps the name busy for the transaction, so a concurrent
// CreateFile on it transiently fails with ERROR_SHARING_VIOLATION or
// ERROR_ACCESS_DENIED even though the published file itself stays valid.
// Both refusals were observed during rename contention by
// artifacts/head-rename-probe (2026-12-13) and match the intermittent HEAD
// 502 recorded in validation-followups.md on 2026-11-15. Matching is by
// error code only: a persistent denial surfacing as the same code (for
// example a denied ACL) is indistinguishable here and also falls back to
// MISS on HEAD. GET and worker serving keep strict file-open semantics;
// no retry or extra state is introduced for the HEAD path.
func transientFileRefusal(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
