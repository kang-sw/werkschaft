package mcp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// session_layout.go defines the session key store's record parts, error
// sentinels, copy-once legacy layout path helpers, and sessions.db-backed
// key/touch operations.

const (
	sessionsDirName   = "sessions"
	legacyKeysDirName = "keys"

	// touchGuardMaxEntries bounds the per-root in-memory touch throttle map so
	// long-lived daemons cannot grow lastTouched unboundedly across many keys.
	// When capacity is reached on a new-key insert, stale entries are swept
	// first and, if still at capacity, a chunk is trimmed for amortized O(1)
	// inserts without full sweeps on every lookup.
	touchGuardMaxEntries = 4096
	touchGuardEvictChunk = 512
)

// recordPart is a set of a session record's parts.
type recordPart uint8

const (
	partKey recordPart = 1 << iota
	partAgenda
	partTodos
	partWhiteboard

	partAll = partKey | partAgenda | partTodos | partWhiteboard
)

func (p recordPart) fileName() string {
	switch p {
	case partKey:
		return "key.json"
	case partAgenda:
		return "agenda.json"
	case partTodos:
		return "todos.json"
	case partWhiteboard:
		return "whiteboard.json"
	}
	return ""
}

// errSessionNotFound is loadRecord's answer for a key with no readable record.
var errSessionNotFound = errors.New("session key not found")

// errSessionUnreadable marks a record that exists but could not be read this
// time. loadRecord returns it wrapped in a sessionUnreadableError, which every
// caller matching errSessionNotFound still sees as not found; only a caller that
// must not act on a transient failure (the live session's activity check) asks
// for this one.
var errSessionUnreadable = errors.New("session record unreadable")

type sessionUnreadableError struct{ err error }

func (e sessionUnreadableError) Error() string {
	return errSessionUnreadable.Error() + ": " + e.err.Error()
}
func (e sessionUnreadableError) Unwrap() error { return e.err }
func (e sessionUnreadableError) Is(target error) bool {
	return target == errSessionNotFound || target == errSessionUnreadable
}

// recordNotFound preserves every read/decode failure except true absence.
// A malformed identity file is unreadable, not evidence that its owner left.
func recordNotFound(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return errSessionNotFound
	}
	return sessionUnreadableError{err: err}
}

// errRecordUnchanged, returned by a mutateRecord fn, ends the mutation with
// nothing written and no error.
var errRecordUnchanged = errors.New("session record unchanged")

// partEmpty reports whether part holds nothing, so its column is cleared rather
// than stored. An empty agenda or todo list is nothing; a whiteboard is nothing
// only when nil, since an empty board still marks that the board exists.
func (r *sessionRecord) partEmpty(part recordPart) bool {
	switch part {
	case partAgenda:
		return len(r.Agenda) == 0
	case partTodos:
		return len(r.Todos) == 0
	case partWhiteboard:
		return r.Whiteboard == nil
	}
	return false
}

// sessionDirs is the key store's two copy-once legacy roots under the cache root.
type sessionDirs struct {
	sessions string // the split layout: one directory per key
	legacy   string // the pre-split layout: one record file per key
}

// dirs resolves the key store's legacy layout roots without creating
// directories; sessions.db initialization creates the cache root on first open.
func (s *sessionStore) dirs() (sessionDirs, error) {
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: s.cacheHome})
	if err != nil {
		return sessionDirs{}, err
	}
	return sessionDirs{
		sessions: filepath.Join(cacheRoot, sessionsDirName),
		legacy:   filepath.Join(cacheRoot, legacyKeysDirName),
	}, nil
}

func (d sessionDirs) keyDir(key string) string { return filepath.Join(d.sessions, key) }

func (d sessionDirs) partPath(key string, part recordPart) string {
	return filepath.Join(d.sessions, key, part.fileName())
}

func (d sessionDirs) legacyPath(key string) string { return filepath.Join(d.legacy, key+".json") }

// loadRecord reads key's record from sessions.db (with on-demand read-through
// from legacy layouts while import is incomplete) and opens its whiteboard
// after releasing DB locks.
func (s *sessionStore) loadRecord(d sessionDirs, key string, parts recordPart, raw io.Writer) (sessionRecord, bool, error) {
	record, err := s.loadRecordWithBoard(d, key, parts, raw, s.openWhiteboard)
	return record, false, err
}

// writeRawPart frames one part's bytes into raw, so that moving bytes between
// two parts never reads as the same content.
func writeRawPart(raw io.Writer, part recordPart, data []byte) {
	if raw == nil {
		return
	}
	fmt.Fprintf(raw, "%s\x00%d\x00", part.fileName(), len(data))
	raw.Write(data)
}

// readRecord is loadRecord for a read-only caller without opening the board:
// ok is false for any missing or unreadable record.
func (s *sessionStore) readRecord(d sessionDirs, key string, parts recordPart) (sessionRecord, bool) {
	record, err := s.loadRecordWithBoard(d, key, parts, nil, nil)
	return record, err == nil
}

// writeParts atomically updates the selected part columns of key in sessions.db.
// The caller holds s.lockSessionKey(d, key).
func (s *sessionStore) writeParts(d sessionDirs, key string, record *sessionRecord, parts recordPart) error {
	return s.withSessionDB(d, func(db *sessionDB) error {
		return db.writeParts(key, record, parts, s.clock())
	})
}

// claimKey inserts key's identity record into sessions.db, or reports false
// when the key is already taken in SQLite or (while legacy import is
// incomplete) on disk.
func (s *sessionStore) claimKey(d sessionDirs, key string, payload []byte) (bool, error) {
	return s.claimKeyWithPolicyParent(d, key, payload, "")
}

func (s *sessionStore) claimKeyWithPolicyParent(d sessionDirs, key string, payload []byte, policyParent string) (bool, error) {
	return s.claimSession(d, key, payload, policyParent, "")
}

func (s *sessionStore) claimSession(d sessionDirs, key string, payload []byte, policyParent, sidecarOwner string) (bool, error) {
	return s.claimSessionWithPrepare(d, key, payload, policyParent, sidecarOwner, nil, "", false)
}

func (s *sessionStore) claimSessionWithPrepare(d sessionDirs, key string, payload []byte, policyParent, sidecarOwner string, evaluator *Server, profile string, clone bool) (bool, error) {
	// Only a fresh clone mint carries this private intention. Consume it in
	// the winning INSERT, leaving any already-claimed confirmation untouched.
	confirmed := false
	if !clone {
		var err error
		confirmed, err = s.confirmPrepareClaim(key, payload, policyParent, sidecarOwner, evaluator, profile)
		if err != nil {
			return false, err
		}
	}
	unlock := s.lockSessionKey(d, key)
	defer unlock()

	var claimed bool
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		var cerr error
		claimed, cerr = db.claimConfirmedSession(key, payload, policyParent, sidecarOwner, s.clock(), confirmed)
		return cerr
	}); err != nil {
		return false, err
	}
	if !claimed {
		return false, nil
	}
	s.invalidateBoardSidecar(key)
	s.clearLastTouched(key)
	return true, nil
}

func (s *sessionStore) deleteLeadKey(d sessionDirs, key string) error {
	unlock := s.lockSessionKey(d, key)
	defer unlock()

	if err := s.withSessionDB(d, func(db *sessionDB) error {
		return db.deleteLeadKey(key)
	}); err != nil {
		return err
	}
	s.invalidateBoardSidecar(key)
	s.clearLastTouched(key)
	var removeErr error
	if d.sessions != "" {
		if err := os.RemoveAll(d.keyDir(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			removeErr = errors.Join(removeErr, err)
		}
	}
	if d.legacy != "" {
		if err := os.Remove(d.legacyPath(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			removeErr = errors.Join(removeErr, err)
		}
	}
	return removeErr
}

// listKeys returns every valid session key in sessions.db, unioned with any
// unimported legacy keys while import is incomplete, sorted and deduplicated.
func (s *sessionStore) listKeys(d sessionDirs) ([]string, error) {
	var keys []string
	err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		db.mu.Lock()
		rows, err := db.db.QueryContext(context.Background(), `SELECT key FROM sessions ORDER BY key`)
		if err != nil {
			db.mu.Unlock()
			return err
		}
		var dbKeys []string
		for rows.Next() {
			var k string
			if scanErr := rows.Scan(&k); scanErr != nil {
				_ = rows.Close()
				db.mu.Unlock()
				return scanErr
			}
			if sessionKeyFilenamePattern.MatchString(k) {
				dbKeys = append(dbKeys, k)
			}
		}
		closeErr := errors.Join(rows.Err(), rows.Close())
		db.mu.Unlock()
		if closeErr != nil {
			return closeErr
		}
		if db.complete.Load() {
			keys = dbKeys
			return nil
		}
		legacy, err := db.legacyKeys()
		if err != nil {
			return err
		}
		if len(legacy) == 0 {
			keys = dbKeys
			return nil
		}
		seen := make(map[string]struct{}, len(dbKeys)+len(legacy))
		for _, k := range dbKeys {
			seen[k] = struct{}{}
		}
		for _, k := range legacy {
			if sessionKeyFilenamePattern.MatchString(k) {
				seen[k] = struct{}{}
			}
		}
		merged := make([]string, 0, len(seen))
		for k := range seen {
			merged = append(merged, k)
		}
		sort.Strings(merged)
		keys = merged
		return nil
	})
	if err != nil {
		return nil, err
	}
	if keys == nil {
		keys = []string{}
	}
	return keys, nil
}

// touch refreshes key's last_touched_at in sessions.db, throttled to at most
// once per touchGuardWindow via an in-memory per-key lastTouched map.
func (s *sessionStore) touch(d sessionDirs, key string) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return
	}
	now := s.clock()
	g := s.touchGuard(d)
	g.touchMu.Lock()
	prev, hadPrev := g.lastTouched[key]
	if hadPrev {
		if elapsed := now.Sub(prev); elapsed >= 0 && elapsed < touchGuardWindow {
			g.touchMu.Unlock()
			return
		}
	}
	if g.lastTouched == nil {
		g.lastTouched = map[string]time.Time{}
	}
	if (!hadPrev && len(g.lastTouched) >= touchGuardMaxEntries) || len(g.lastTouched) > touchGuardMaxEntries {
		trimLastTouchedLocked(g, now, true)
	}
	g.lastTouched[key] = now
	g.touchMu.Unlock()

	recordedAt := now
	err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		if err := db.ensureKey(key); err != nil {
			return err
		}
		ctx := context.Background()
		db.mu.Lock()
		defer db.mu.Unlock()

		var lastTouchedNS int64
		if err := db.db.QueryRowContext(ctx, `SELECT last_touched_at FROM sessions WHERE key = ?`, key).Scan(&lastTouchedNS); err != nil {
			return err
		}
		lastTouched := time.Unix(0, lastTouchedNS)
		if now.Sub(lastTouched) < touchGuardWindow {
			if lastTouched.After(now) {
				lastTouched = now
			}
			recordedAt = lastTouched
			return nil
		}
		tx, err := db.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		res, err := tx.ExecContext(ctx, `UPDATE sessions SET last_touched_at = ? WHERE key = ?`, now.UnixNano(), key)
		if err != nil {
			return err
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if rows == 0 {
			return sql.ErrNoRows
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		recordedAt = now
		return nil
	})
	if err != nil {
		releaseTouchClaimFor(g, key, now, prev, hadPrev)
		return
	}
	recordLastTouchedFor(g, key, recordedAt)
}

// releaseTouchClaim undoes touch's optimistic claim after a failed touch,
// restoring the entry it replaced. It leaves the entry alone when another
// party (claimKey, a sweep, a concurrent touch) changed it since.
func (s *sessionStore) releaseTouchClaim(key string, claim, prev time.Time, hadPrev bool) {
	releaseTouchClaimFor(s.touchState(), key, claim, prev, hadPrev)
}

func releaseTouchClaimFor(g *sessionTouchGuard, key string, claim, prev time.Time, hadPrev bool) {
	g.touchMu.Lock()
	defer g.touchMu.Unlock()
	if cur, ok := g.lastTouched[key]; !ok || !cur.Equal(claim) {
		return
	}
	if hadPrev {
		g.lastTouched[key] = prev
	} else {
		delete(g.lastTouched, key)
	}
}

func (s *sessionStore) recordLastTouched(key string, at time.Time) {
	recordLastTouchedFor(s.touchState(), key, at)
}

func recordLastTouchedFor(g *sessionTouchGuard, key string, at time.Time) {
	g.touchMu.Lock()
	if g.lastTouched == nil {
		g.lastTouched = map[string]time.Time{}
	}
	if _, exists := g.lastTouched[key]; (!exists && len(g.lastTouched) >= touchGuardMaxEntries) || len(g.lastTouched) > touchGuardMaxEntries {
		trimLastTouchedLocked(g, at, false)
	}
	g.lastTouched[key] = at
	g.touchMu.Unlock()
}

func (s *sessionStore) clearLastTouched(key string) {
	g := s.touchState()
	g.touchMu.Lock()
	delete(g.lastTouched, key)
	g.touchMu.Unlock()
}

func (s *sessionStore) sweepLastTouched(now time.Time) {
	g := s.touchState()
	g.touchMu.Lock()
	sweepExpiredLastTouchedLocked(g, now, true)
	g.touchMu.Unlock()
}

func sweepExpiredLastTouchedLocked(g *sessionTouchGuard, now time.Time, evictFuture bool) {
	for k, at := range g.lastTouched {
		elapsed := now.Sub(at)
		if elapsed >= touchGuardWindow || (evictFuture && elapsed < 0) {
			delete(g.lastTouched, k)
		}
	}
}

func trimLastTouchedLocked(g *sessionTouchGuard, now time.Time, evictFuture bool) {
	sweepExpiredLastTouchedLocked(g, now, evictFuture)
	if len(g.lastTouched) < touchGuardMaxEntries {
		return
	}
	target := touchGuardMaxEntries - touchGuardEvictChunk
	if target < 0 {
		target = 0
	}
	for k := range g.lastTouched {
		if len(g.lastTouched) <= target {
			break
		}
		delete(g.lastTouched, k)
	}
}
