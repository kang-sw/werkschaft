package mcp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// maybePrune removes stale session key records from both layouts of the key
// store (session_layout.go), at most once per pruneScanCadence. It is called
// from the session-bootstrap handler (ferrule) so pruning piggybacks on
// normal activity rather than requiring a background goroutine or a
// dedicated tool.
//
// Cadence is bookkept with a marker file (pruneMarkerName) rather than an
// in-memory timestamp: the key store is shared by every server process across
// every worktree, so an in-memory guard would not prevent concurrent processes
// from all scanning on their first ferrule call. Claiming the marker before
// scanning means a duplicate scan by a racing process is merely wasteful,
// never harmful (deletes are keyed on mtime, which is idempotent to
// re-derive).
//
// The same pass reaps legacy mailbox history directories idle past the same
// age (pruneMailboxHistory), so stored message bodies do not outlive the key
// records that could reach them.
//
// Pruning is mtime-only: a record's JSON body is never parsed to decide
// whether to keep it. This is deliberate — a malformed record still has a
// valid file mtime, so mtime-only pruning cannot be tripped up by unreadable
// content, sidestepping the "malformed files must not crash pruning"
// requirement entirely rather than adding error-handling around it. Legacy
// record files age out here too; there is no bulk migration.
func (s *sessionStore) maybePrune() {
	now := s.clock()
	s.sweepLastTouched(now)

	d, err := s.dirs()
	if err != nil {
		return
	}

	markerPath := filepath.Join(d.sessions, pruneMarkerName)
	if info, err := os.Stat(markerPath); err == nil {
		if now.Sub(info.ModTime()) < pruneScanCadence {
			return
		}
	}

	// Claim the scan: creating/truncating the marker first means a racing
	// process that checks the marker after this point sees a fresh mtime and
	// skips its own scan. O_EXCL is unnecessary here because a duplicate scan
	// is harmless, just wasteful.
	f, err := os.OpenFile(markerPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return
	}
	f.Close()

	s.mu.Lock()
	prunedKeys := pruneSessionDirs(d.sessions, now)
	prunedKeys = append(prunedKeys, pruneLegacyRecords(d.legacy, now)...)
	for _, key := range prunedKeys {
		s.boardExplorer.Delete(key)
		s.invalidateBoardSidecar(key)
	}
	if c := s.recordCache(d); c != nil {
		for _, key := range prunedKeys {
			c.forgetKey(key)
		}
	}
	if len(prunedKeys) > 0 {
		// Re-list rather than drop the keys: a pruned split directory may
		// leave the key alive in the legacy layout (listKeys' union), which
		// only the listing diff decides. RAM only, so safe under s.mu.
		s.lineage(d).invalidate()
	}
	pruneMailboxHistory(s.cacheHome, now)
	s.mu.Unlock()
	s.pruneDoStateStores(d, prunedKeys, now)
}

// pruneSessionDirs removes, whole, every key directory whose key.json mtime is
// older than keyRetentionAge. A directory with no key.json (a claim or a
// migration a crash cut short) goes by its own mtime instead, which every
// file created or renamed in it refreshes. A name that is not a path-safe key
// is not the store's and is left alone. Errors are ignored.
func pruneSessionDirs(dir string, now time.Time) (pruned []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !sessionKeyFilenamePattern.MatchString(entry.Name()) {
			continue
		}
		keyDir := filepath.Join(dir, entry.Name())
		info, err := os.Stat(filepath.Join(keyDir, partKey.fileName()))
		if errors.Is(err, fs.ErrNotExist) {
			info, err = os.Stat(keyDir)
		}
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > keyRetentionAge {
			if err := os.RemoveAll(keyDir); err == nil {
				pruned = append(pruned, entry.Name())
			}
		}
	}
	return pruned
}

// pruneLegacyRecords removes every legacy record file (keys/<key>.json) whose
// mtime is older than keyRetentionAge. A missing legacy root is a no-op.
func pruneLegacyRecords(dir string, now time.Time) (pruned []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > keyRetentionAge {
			if err := os.Remove(path); err == nil {
				pruned = append(pruned, strings.TrimSuffix(entry.Name(), ".json"))
			}
		}
	}
	return pruned
}

// pruneMailboxHistory removes legacy per-session mailbox history
// directories (the layout a graceful daemon shutdown exports for a previous
// version, wsmailbox legacy.go) whose mtime is older than keyRetentionAge,
// mtime-only like the key records. The live window is in the memory store,
// which reaps an idle session's window itself. Errors are ignored.
func pruneMailboxHistory(cacheHome string, now time.Time) {
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: cacheHome})
	if err != nil {
		return
	}
	root := filepath.Join(cacheRoot, wsmailbox.HistoryDirName)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, entry.Name())
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > keyRetentionAge {
			_ = os.RemoveAll(path)
		}
	}
}

// pruneDoStateStores only opens databases that already exist. The filesystem
// liveness check preserves rows on ambiguous stat errors (e.g. Windows locks).
func (s *sessionStore) pruneDoStateStores(d sessionDirs, prunedKeys []string, now time.Time) {
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: s.cacheHome})
	if err != nil {
		return
	}
	entries, err := os.ReadDir(filepath.Join(cacheRoot, "proj"))
	if err != nil {
		return
	}
	stat := s.statFile
	if stat == nil {
		stat = os.Stat
	}
	liveCheck := func(key string) bool {
		if !sessionKeyFilenamePattern.MatchString(key) {
			return true
		}
		for _, path := range []string{d.partPath(key, partKey), d.keyDir(key), d.legacyPath(key)} {
			if _, err := stat(path); err == nil || !errors.Is(err, fs.ErrNotExist) {
				return true
			}
		}
		return false
	}
	olderThan := now.Add(-keyRetentionAge)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		projectDir := filepath.Join(cacheRoot, "proj", entry.Name())
		if _, err := stat(filepath.Join(projectDir, wsdostate.DBName)); err != nil {
			continue
		}
		var open *wsdostate.Store
		if s.doStates != nil {
			if registry := s.doStates(); registry != nil {
				open = registry.Existing(projectDir)
			}
		}
		if open != nil {
			_, _ = open.PruneSessions(context.Background(), prunedKeys, olderThan, liveCheck)
			continue
		}
		store, err := wsdostate.Open(projectDir, wsdostate.Options{Now: s.clock})
		if err != nil {
			continue
		}
		_, _ = store.PruneSessions(context.Background(), prunedKeys, olderThan, liveCheck)
		_ = store.Close()
	}
}
