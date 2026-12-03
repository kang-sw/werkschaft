package wswhiteboard

// Directory-level whiteboard artifact retention. The daemon runs SweepArtifacts
// once per project from its existing background maintenance hook
// (mcp/whiteboard_retirement.go), never from Apply, Read or a page render.
//
// Three families, each bounded by age and a safety guard:
//   - migrated legacy files (t*, _mockups/, meta.json, committed.json) of a
//     board migrated at least 14 days ago (.board.sqlite exists and the
//     schema-3 pending.json is that old). A board never reads them again once
//     the sentinel exists, so an open board is swept too. pending.json
//     (schema_version 3) is never removed from a live board: it is what keeps a
//     pre-DB binary from opening it.
//   - <id>.bak-* / <id>.backup-* backup folders: at most two newest per board,
//     none older than 14 days, none younger than 24 hours.
//   - board folders of retired sessions: a non-empty known set of live sessions
//     that lacks the board, not held open (the removal is serialized against
//     board admission), and untouched for 30 days. A folder without board
//     authority files (shots/, embed folders) is not a board and is never
//     touched. A symlink, junction or other irregular entry anywhere in a
//     folder makes it untouchable.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// LegacyFilesMinAge is how long a board must have been migrated (the age of
	// its schema-3 pending.json) before the migrated legacy files are removed.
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
	// MigrateStagingMaxAge bounds abandoned copy-once staging directories.
	MigrateStagingMaxAge = time.Hour
)

var retiredBoardID = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// ArtifactGCOptions injects the clock and liveness the sweep consults.
type ArtifactGCOptions struct {
	// Now is the retention clock; nil is time.Now.
	Now func() time.Time
	// Live is the set of reply ids with a session in the registry. LiveKnown is
	// false when it could not be read; an empty Live set is equally no proof that
	// a session is gone. Either skips retired-board removal.
	Live      map[string]bool
	LiveKnown bool
	// Held reports a board folder open in this process; such a folder is never
	// removed. nil holds none.
	Held func(dir string) bool
	// Exclusive runs fn while no board can be admitted on dir and reports false,
	// without running fn, when dir is already held. It closes the window between
	// Held and a removal. nil runs fn directly.
	Exclusive func(dir string, fn func() error) (bool, error)
	Logf      func(format string, args ...any)
}

// ArtifactGCResult counts what one sweep removed.
type ArtifactGCResult struct {
	LegacyBoards  int // boards whose migrated legacy files were removed
	Backups       int
	RetiredBoards int
	StaleStaging  int
}

// unsafeMode is a symlink, NTFS junction/mount point or other irregular entry:
// the sweep never follows or deletes through one.
func unsafeMode(mode fs.FileMode) bool { return mode&(os.ModeSymlink|os.ModeIrregular) != 0 }

// plainTree reports whether path and everything below it is a regular file or
// directory. Any other entry, or a failure to look, makes it unsafe.
func plainTree(path string) bool {
	plain := true
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || unsafeMode(d.Type()) {
			plain = false
			return fs.SkipAll
		}
		return nil
	})
	return plain && err == nil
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
	exclusive := opts.Exclusive
	if exclusive == nil {
		exclusive = func(_ string, fn func() error) (bool, error) { return true, fn() }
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
		if id, ok := migrateStagingBoardID(name); ok {
			info, err := entry.Info()
			path := filepath.Join(dir, name)
			if err != nil || unsafeMode(info.Mode()) || now.Sub(info.ModTime()) < MigrateStagingMaxAge ||
				held(filepath.Join(dir, id)) || !plainTree(path) {
				continue
			}
			if err := os.RemoveAll(path); err != nil {
				logf("whiteboard artifact gc: remove migration staging of %s: %v", id, err)
			} else {
				res.StaleStaging++
			}
			continue
		}
		if id, ok := backupBoardID(name); ok {
			info, err := entry.Info()
			if err != nil || unsafeMode(info.Mode()) {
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
			if !plainTree(b.path) {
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
		if info, err := os.Lstat(board); err != nil || !info.IsDir() || unsafeMode(info.Mode()) {
			continue
		}
		present, err := boardAuthorityPresent(board)
		if err != nil || !present {
			continue
		}
		retire := opts.LiveKnown && len(opts.Live) > 0 && !opts.Live[name] && retiredBoardID.MatchString(name) &&
			now.Sub(boardNewestTouch(board, now)) > RetiredBoardMaxAge
		if retire {
			if held(board) {
				continue
			}
			ran, err := exclusive(board, func() error {
				// Re-check under the guard: the board may have been touched since.
				if now.Sub(boardNewestTouch(board, now)) <= RetiredBoardMaxAge {
					return nil
				}
				removed, err := removeRetiredBoard(board)
				if removed {
					res.RetiredBoards++
				}
				return err
			})
			if err != nil {
				logf("whiteboard artifact gc: remove retired board %s: %v", name, err)
			}
			_ = ran
			continue
		}
		// Legacy files are never read once the sentinel exists, so an open
		// board needs no guard to lose them.
		if removed, err := sweepLegacyFiles(board, now); err != nil {
			logf("whiteboard artifact gc: legacy files of %s: %v", name, err)
		} else if removed {
			res.LegacyBoards++
		}
	}
	return res
}

// backupBoardID splits <id>.bak-<stamp> / <id>.backup-<stamp>. The id must have
// board-id shape and the stamp must not be empty.
func backupBoardID(name string) (string, bool) {
	for _, marker := range []string{".bak-", ".backup-"} {
		if i := strings.Index(name, marker); i > 0 {
			id, stamp := name[:i], name[i+len(marker):]
			if stamp != "" && retiredBoardID.MatchString(id) {
				return id, true
			}
		}
	}
	return "", false
}

// boardNewestTouch is the latest modification among the board folder and the
// files that carry its authority. now is the fallback for an unreadable folder,
// treated as just touched.
func boardNewestTouch(dir string, now time.Time) time.Time {
	newest := time.Time{}
	for _, name := range []string{"", boardDBName, boardDBName + "-wal", boardDBName + "-shm", "pending.json", "meta.json", "committed.json", ".lock"} {
		if info, err := os.Lstat(filepath.Join(dir, name)); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	if newest.IsZero() {
		return now
	}
	return newest
}

// removeRetiredBoard deletes a retired board folder, database first. On Windows
// an open or sharing-locked database fails the removal before anything else is
// touched, so a half-deleted board never loses its schema-3 pending.json while
// a database remains; pending.json goes last, then the folder. A folder holding
// a symlink, junction or other irregular entry is left alone. It reports
// whether the folder is gone.
func removeRetiredBoard(board string) (bool, error) {
	if !plainTree(board) {
		return false, nil
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(filepath.Join(board, boardDBName+suffix)); err != nil && !os.IsNotExist(err) {
			return false, fmt.Errorf("remove %s: %w", boardDBName+suffix, err)
		}
	}
	entries, err := os.ReadDir(board)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Name() == "pending.json" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(board, entry.Name())); err != nil {
			return false, err
		}
	}
	if err := os.Remove(filepath.Join(board, "pending.json")); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := os.Remove(board); err != nil {
		return false, err
	}
	return true, nil
}

// sweepLegacyFiles removes the migrated legacy files of a board whose DB and
// schema-3 sentinel both exist and whose migration (the sentinel's age) is old.
// It never touches pending.json or the database, and never follows a symlink,
// junction or other irregular entry.
func sweepLegacyFiles(board string, now time.Time) (bool, error) {
	info, err := os.Lstat(filepath.Join(board, boardDBName))
	if err != nil || !info.Mode().IsRegular() {
		return false, nil
	}
	sentinel, err := os.Lstat(filepath.Join(board, "pending.json"))
	if err != nil || !sentinel.Mode().IsRegular() || now.Sub(sentinel.ModTime()) < LegacyFilesMinAge {
		return false, nil
	}
	if has, err := boardHasSentinel(board); err != nil || !has {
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
		if !legacy || name == "pending.json" || strings.HasPrefix(name, boardDBName) {
			continue
		}
		path := filepath.Join(board, name)
		if li, err := os.Lstat(path); err != nil || unsafeMode(li.Mode()) || !plainTree(path) {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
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

// migrateStagingBoardID recognizes only dot-prefixed migration staging names,
// which cannot be retired board IDs or backup names.
func migrateStagingBoardID(name string) (string, bool) {
	if !strings.HasPrefix(name, ".") {
		return "", false
	}
	id, nonce, ok := strings.Cut(name[1:], ".migrate-")
	if !ok || nonce == "" || !retiredBoardID.MatchString(id) {
		return "", false
	}
	return id, true
}
