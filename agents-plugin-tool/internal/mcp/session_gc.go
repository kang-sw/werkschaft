package mcp

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// PruneSessions runs on the serialized daemon maintenance loop. Pin the bound
// handle through every cascade so shutdown cannot close it between checks.
func (r *SessionRecordCaches) PruneSessions(ctx context.Context, now time.Time, retention time.Duration, check wsdashboard.SessionGCCheck, stores *wsdostate.DoStateStores) error {
	if r == nil || now.IsZero() || retention <= 0 || check == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		r.mu.Lock()
		if r.sessionClosed {
			r.mu.Unlock()
			return nil
		}
		if ch := r.bindCh; ch != nil {
			r.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		db := r.sessionDB
		if !r.sessionBound || db == nil || db.db == nil || !db.complete.Load() {
			r.mu.Unlock()
			return nil
		}
		r.activeDBOps.Add(1)
		r.mu.Unlock()
		defer r.activeDBOps.Done()
		deleted, err := db.pruneSessionRows(ctx, r, now, retention, check)
		if err != nil {
			return err
		}
		return db.gcSideData(ctx, deleted, now.Add(-retention), check, stores)
	}
}

// gcSideAbsent protects both identity aliases and ancestors whose own row is
// already missing. Errors always preserve side data.
func (db *sessionDB) gcSideAbsent(ctx context.Context, key string) bool {
	if ctx.Err() != nil || !sessionKeyFilenamePattern.MatchString(key) {
		return false
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	var present bool
	err := db.db.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM sessions WHERE key = ?) OR
 EXISTS(SELECT 1 FROM sessions WHERE reply_id = ?) OR
 EXISTS(SELECT 1 FROM sessions WHERE parent = ?) OR
 EXISTS(SELECT 1 FROM sessions WHERE policy_parent = ?)`, key, wsmailbox.ReplyID(key), key, key).Scan(&present)
	return err == nil && !present
}

func (db *sessionDB) gcSideData(ctx context.Context, deleted []string, cutoff time.Time, check wsdashboard.SessionGCCheck, stores *wsdostate.DoStateStores) error {
	// Decisions are shared across projects and mailbox history for this pass.
	// Each external call is bounded; never repeat an external scan per key.
	decisions := make(map[string]bool)
	approve := func(keys []string) error {
		var batch []wsdashboard.SessionGCCandidate
		var batchKeys []string
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			allowed, err := check(ctx, batch)
			if err != nil {
				return err
			}
			for _, key := range batchKeys {
				decisions[key] = allowed[wsmailbox.ReplyID(key)]
			}
			batch, batchKeys = nil, nil
			return nil
		}
		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, seen := decisions[key]; seen {
				continue
			}
			decisions[key] = false
			if !db.gcSideAbsent(ctx, key) {
				continue
			}
			batch = append(batch, wsdashboard.SessionGCCandidate{ReplyID: wsmailbox.ReplyID(key), Missing: true})
			batchKeys = append(batchKeys, key)
			if len(batch) == 64 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		return flush()
	}
	live := func(key string) bool { return !decisions[key] || !db.gcSideAbsent(ctx, key) }
	root := db.dirs.cacheRoot()
	// Never traverse a symlink in place of a side-store root.
	readDir := func(path string) []os.DirEntry {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return nil
		}
		entries, _ := os.ReadDir(path)
		return entries
	}
	entries := readDir(filepath.Join(root, "proj"))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, "proj", entry.Name())
		info, err := os.Lstat(filepath.Join(dir, wsdostate.DBName))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		var store *wsdostate.Store
		if stores != nil {
			store = stores.Existing(dir)
		}
		owned := store == nil
		if owned {
			store, err = wsdostate.Open(dir, wsdostate.Options{})
			if err != nil {
				continue
			}
		}
		// A discovery-only pass closes its SQL rows before invoking this callback.
		keys := append([]string(nil), deleted...)
		_, err = store.PruneSessions(ctx, nil, cutoff, func(key string) bool { keys = append(keys, key); return true })
		if err == nil {
			err = approve(keys)
		}
		if err == nil {
			// Revalidate after external approval, before entering the side-store
			// API. Its callback holds a store lock and must only consult memory.
			absent := make(map[string]bool, len(keys))
			for _, key := range keys {
				if _, seen := absent[key]; !seen {
					absent[key] = !live(key)
				}
			}
			var explicit []string
			for _, key := range deleted {
				if absent[key] {
					explicit = append(explicit, key)
				}
			}
			_, err = store.PruneSessions(ctx, explicit, cutoff, func(key string) bool { return !absent[key] })
		}
		if owned {
			_ = store.Close()
		}
		if err != nil {
			return err
		}
	}
	entries = readDir(filepath.Join(root, wsmailbox.HistoryDirName))
	var keys []string
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !entry.IsDir() || !sessionKeyFilenamePattern.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.ModTime().Before(cutoff) {
			keys = append(keys, entry.Name())
		}
	}
	if err := approve(keys); err != nil {
		return err
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(root, wsmailbox.HistoryDirName, key)
		info, err := os.Lstat(path)
		if err == nil && info.IsDir() && info.ModTime().Before(cutoff) && !live(key) {
			_ = os.RemoveAll(path)
		}
	}
	return ctx.Err()
}
