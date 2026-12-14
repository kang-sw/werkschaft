package mcp

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// maybePrune is a no-op until Phase 3 removes its ferrule caller. Destructive
// split-file, legacy-file, and .prune-marker writes are retired so legacy
// session files remain intact on disk for rollback safety.
func (s *sessionStore) maybePrune() {}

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

// sessionKeyLiveInDB reports whether key must be preserved during do-state
// pruning. It fails closed (returns true) while legacy import is incomplete or
// on any database or storage error.
func (s *sessionStore) sessionKeyLiveInDB(d sessionDirs, key string) bool {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return true
	}
	live := true
	err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		if !db.complete.Load() {
			live = true
			return nil
		}
		db.mu.Lock()
		var exists int
		err := db.db.QueryRowContext(context.Background(), `SELECT 1 FROM sessions WHERE key = ?`, key).Scan(&exists)
		db.mu.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			live = false
			return nil
		}
		if err != nil {
			return err
		}
		live = true
		return nil
	})
	if err != nil {
		return true
	}
	return live
}

// pruneDoStateStores only opens databases that already exist. The sessions.db
// liveness check fails closed while legacy import is incomplete or on any
// database or storage error.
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
		return s.sessionKeyLiveInDB(d, key)
	}
	if now.IsZero() {
		now = s.clock()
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
