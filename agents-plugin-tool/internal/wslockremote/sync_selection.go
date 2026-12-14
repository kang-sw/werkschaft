package wslockremote

import "errors"

// EmptySyncNotice is the diagnostic attached to a remote run-mode lock that
// names neither sync_mode nor sync_dirs: nothing is transferred, so the job
// runs against whatever an earlier lease left in the remote workspace.
const EmptySyncNotice = "no sync_dirs: nothing was synced; the job runs against the existing remote workspace as-is, which may hold stale files from an earlier lease (pass sync_dirs to sync local changes)"

// ErrExplicitSyncModeWithoutDirs refuses an explicit sync_mode whose
// sync_dirs list is omitted or empty; the request would sync nothing.
var ErrExplicitSyncModeWithoutDirs = errors.New("sync_mode requires at least one sync_dirs entry: with sync_dirs omitted or empty nothing is synced and the job would run against possibly stale remote workspace files; pass sync_dirs (for example [\".\"] or the directories the job reads), or omit sync_mode to reuse the remote workspace as-is")

// CheckSyncSelection applies the remote run-mode sync contract shared by the
// MCP exec.locked entry point and the ws-mcp lock CLI. Hold and probe callers
// must keep their own field refusals first and must not call it. It returns
// ErrExplicitSyncModeWithoutDirs for an explicit syncMode with no syncDirs and,
// when both are absent, EmptySyncNotice for the caller to surface.
func CheckSyncSelection(syncMode string, syncDirs []string) (notice string, err error) {
	if len(syncDirs) > 0 {
		return "", nil
	}
	if syncMode != "" {
		return "", ErrExplicitSyncModeWithoutDirs
	}
	return EmptySyncNotice, nil
}
