package wswhiteboard

// Directory-level whiteboard artifact retention. The daemon runs SweepArtifacts
// once per project from its existing background maintenance hook
// (mcp/whiteboard_retirement.go), never from Apply, Read or a page render.
//
// Three families, each bounded by age and a safety guard:
//   - migrated legacy files (t*, _mockups/, meta.json, committed.json) of a
//     board whose .board.sqlite is old. pending.json (schema_version 3) is
//     never removed: it is what keeps a pre-DB binary from opening the board.
//   - <id>.bak-* / <id>.backup-* backup folders: at most two newest per board,
//     none older than 14 days, none younger than 24 hours.
//   - board folders of retired sessions: no live session, not held open, and
//     untouched for 30 days. A folder without board authority files (shots/,
//     embed folders) is not a board and is never touched.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// LegacyFilesMinAge is how old .board.sqlite must be before the migrated
	// legacy files are removed.
	LegacyFilesMinAge = 14 * 24 * time.Hour
	// BackupKeep is the most backups kept per board.
	BackupKeep = 2
	// BackupMaxAge removes a backup this old even inside the newest BackupKeep.
	BackupMaxAge = 14 * 24 * time.Hour
	// BackupGrace protects a backup this young from every rule.
	BackupGrace = 24 * time.Hour
	// RetiredBoardMaxAge is how long a retired session's board folder must sit
	// untouched before it is removed.
	RetiredBoardMaxAge = 30 * 24 * time.Hour
)

var retiredBoardID = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// ArtifactGCOptions injects the clock and liveness the sweep consults.
type ArtifactGCOptions struct {
	// Now is the retention clock; nil is time.Now.
	Now func() time.Time
	// Live is the set of reply ids with a session in the registry; LiveKnown is
	// false when it could not be read, which skips retired-board removal.
	Live      map[string]bool
	LiveKnown bool
	// Held reports a board folder open in this process; such a folder is never
	// touched. nil holds none.
	Held func(dir string) bool
	Logf func(format string, args ...any)
}

// ArtifactGCResult counts what one sweep removed.
type ArtifactGCResult struct {
	LegacyBoards  int // boards whose migrated legacy files were removed
	Backups       int
	RetiredBoards int
}

// SweepArtifacts applies the retention rules to one whiteboards directory.
func SweepArtifacts(dir string, opts ArtifactGCOptions) ArtifactGCResult {
	var res ArtifactGCResult
	now := time.Now()
	if opts.Now != nil {
		now = opts.Now()
	}
	held := func(path string) bool { return opts.Held != nil && opts.Held(path) }
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return res
	}
	type backup struct {
		path string
		at   time.Time
	}
	backups := map[string][]backup{}
	var boards []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if id, ok := backupBoardID(name); ok {
			info, err := entry.Info()
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			backups[id] = append(backups[id], backup{filepath.Join(dir, name), info.ModTime()})
			continue
		}
		boards = append(boards, name)
	}

	for id, list := range backups {
		sort.Slice(list, func(i, j int) bool {
			if !list[i].at.Equal(list[j].at) {
				return list[i].at.After(list[j].at)
			}
			return list[i].path > list[j].path
		})
		for rank, b := range list {
			age := now.Sub(b.at)
			if age < BackupGrace || rank < BackupKeep && age < BackupMaxAge {
				continue
			}
			if err := os.RemoveAll(b.path); err != nil {
				logf("whiteboard artifact gc: remove backup of %s: %v", id, err)
				continue
			}
			res.Backups++
		}
	}

	for _, name := range boards {
		board := filepath.Join(dir, name)
		if held(board) {
			continue
		}
		present, err := boardAuthorityPresent(board)
		if err != nil || !present {
			continue
		}
		if opts.LiveKnown && !opts.Live[name] && retiredBoardID.MatchString(name) &&
			now.Sub(boardNewestTouch(board)) > RetiredBoardMaxAge && !held(board) {
			if err := os.RemoveAll(board); err != nil {
				logf("whiteboard artifact gc: remove retired board %s: %v", name, err)
				continue
			}
			res.RetiredBoards++
			continue
		}
		if removed, err := sweepLegacyFiles(board, now); err != nil {
			logf("whiteboard artifact gc: legacy files of %s: %v", name, err)
		} else if removed {
			res.LegacyBoards++
		}
	}
	return res
}

// backupBoardID splits <id>.bak-<stamp> / <id>.backup-<stamp>.
func backupBoardID(name string) (string, bool) {
	for _, marker := range []string{".bak-", ".backup-"} {
		if i := strings.Index(name, marker); i > 0 {
			return name[:i], true
		}
	}
	return "", false
}

// boardNewestTouch is the latest modification among the board folder and the
// files that carry its authority.
func boardNewestTouch(dir string) time.Time {
	newest := time.Time{}
	for _, name := range []string{"", boardDBName, boardDBName + "-wal", boardDBName + "-shm", "pending.json", "meta.json", "committed.json", ".lock"} {
		if info, err := os.Lstat(filepath.Join(dir, name)); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	if newest.IsZero() {
		return time.Now() // unreadable: treat as just touched
	}
	return newest
}

// sweepLegacyFiles removes the migrated legacy files of a board whose DB and
// schema-3 sentinel both exist and whose DB is old. It never touches
// pending.json.
func sweepLegacyFiles(board string, now time.Time) (bool, error) {
	info, err := os.Lstat(filepath.Join(board, boardDBName))
	if err != nil || !info.Mode().IsRegular() {
		return false, nil
	}
	touched := info.ModTime()
	if wal, err := os.Lstat(filepath.Join(board, boardDBName+"-wal")); err == nil && wal.ModTime().After(touched) {
		touched = wal.ModTime()
	}
	if now.Sub(touched) < LegacyFilesMinAge {
		return false, nil
	}
	if sentinel, err := boardHasSentinel(board); err != nil || !sentinel {
		return false, nil
	}
	entries, err := os.ReadDir(board)
	if err != nil {
		return false, err
	}
	removed := false
	var failed []string
	for _, entry := range entries {
		name := entry.Name()
		legacy := name == "_mockups" || name == "meta.json" || name == "committed.json" ||
			entry.IsDir() && folderDirID(name)
		if !legacy || name == "pending.json" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(board, name)); err != nil {
			failed = append(failed, name)
			continue
		}
		removed = true
	}
	if len(failed) > 0 {
		return removed, fmt.Errorf("could not remove %s", strings.Join(failed, ", "))
	}
	return removed, nil
}
