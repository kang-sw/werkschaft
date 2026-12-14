package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// session_layout.go owns the session key store's on-disk layout. Each key has
// a directory under <cache-root>/sessions/ holding one file per part:
//
//	sessions/<key>/key.json         identity and small fields (sessionKeyRecord)
//	sessions/<key>/agenda.json      agenda blobs
//	sessions/<key>/todos.json       todo list
//	sessions/<key>/whiteboard.json  immutable legacy whiteboard snapshot
//
// key.json is the key's existence claim and its activity mark: touch and
// prune read its mtime. A part file that does not exist is that part empty. A
// mutation rewrites only the parts it changes, so writers of different parts
// no longer replace each other's data, and a read parses only the parts it
// asks for.
//
// The pre-split layout, one <cache-root>/keys/<key>.json holding every field,
// is still read: a key with no key.json falls back to it, served whole. The
// first mutation of such a key moves its session metadata into the split
// layout (migrateRecord), retaining any board-bearing legacy file for rollback.
// Board reads separately convert into topic folders. A reader may be a process that
// outlives an update (the dashboard daemon) while the session's older ws-mcp,
// which knows only keys/, still serves the key.
//
// More than one process can serve one key (a worker spawned with its lead's
// key), so every write of a record's content holds the key's record lock,
// sessions/<key>/key.json.lock (lockRecord), across the whole read-modify-write;
// the in-process s.mu alone would let two processes lose each other's update.
// The lock serializes writers only: readers take no lock, and a multi-part
// write (an agenda and todos together) is still one replace per part, so a
// reader in another process can see the first part replaced and not the next.

const (
	sessionsDirName   = "sessions"
	legacyKeysDirName = "keys"

	// recordLockName is the record lock file in a key's directory.
	recordLockName = "key.json.lock"
	// recordLockTimeout bounds the wait for a record lock, matching
	// wsmailbox.LockTimeout.
	recordLockTimeout = 2 * time.Second
)

// recordPart is a set of a session record's part files.
type recordPart uint8

const (
	partKey recordPart = 1 << iota
	partAgenda
	partTodos
	partWhiteboard

	partAll = partKey | partAgenda | partTodos | partWhiteboard
)

// recordParts lists every part in write order. key.json comes last, so a
// migration cut short before it leaves no key.json and the legacy file keeps
// serving the key.
var recordParts = []recordPart{partAgenda, partTodos, partWhiteboard, partKey}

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
// time: an I/O error other than absence, such as a Windows reader meeting
// the record's replace in flight. loadRecord returns it wrapped in a
// sessionUnreadableError, which every caller matching errSessionNotFound
// still sees as not found; only a caller that must not act on a transient
// failure (the live session's activity check) asks for this one.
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

// partValue returns a pointer to the record field that part stores.
func (r *sessionRecord) partValue(part recordPart) any {
	switch part {
	case partKey:
		return &r.sessionKeyRecord
	case partAgenda:
		return &r.Agenda
	case partTodos:
		return &r.Todos
	case partWhiteboard:
		return &r.Whiteboard
	}
	return nil
}

// partEmpty reports whether part holds nothing, so its file is removed rather
// than written. An empty agenda or todo list is nothing, as the legacy file's
// omitempty fields already treated them; a whiteboard is nothing only when
// nil, since an empty board still marks that the board exists.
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

// sessionDirs is the key store's two roots under the cache root.
type sessionDirs struct {
	sessions string // the split layout: one directory per key
	legacy   string // the pre-split layout: one record file per key
}

// dirs resolves the key store's roots without creating legacy split or
// single-file directories; sessions.db initialization creates the cache root
// on first DB open. s.sessionsMade records d.sessions for callers (such as
// compactionSnapshots) that key by cache root.
func (s *sessionStore) dirs() (sessionDirs, error) {
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: s.cacheHome})
	if err != nil {
		return sessionDirs{}, err
	}
	d := sessionDirs{
		sessions: filepath.Join(cacheRoot, sessionsDirName),
		legacy:   filepath.Join(cacheRoot, legacyKeysDirName),
	}
	if made, _ := s.sessionsMade.Load().(string); made == d.sessions {
		return d, nil
	}
	s.sessionsMade.Store(d.sessions)
	return d, nil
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

// recordFileReader reads one record file and decodes it into a value
// newValue makes, returning the file's bytes and the decoded value (a
// pointer of newValue's type). A file that does not exist is an error that
// is fs.ErrNotExist.
type recordFileReader func(path string, newValue func() any) (data []byte, value any, err error)

// readRecordFile is the recordFileReader that reads the file afresh.
func readRecordFile(path string, newValue func() any) ([]byte, any, error) {
	// ReadFile, not ReadFileOnce: a record part is replaced atomically, and on
	// Windows an open that meets the replace in flight fails with a sharing
	// violation that ReadFile retries.
	data, err := wsstate.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	v := newValue()
	if err := json.Unmarshal(data, v); err != nil {
		return nil, nil, err
	}
	return data, v, nil
}

// readRecordFileCached is readRecordFile through wsstate.ReadFileCached: one
// stat per call while the file is unchanged, a read once it changed (another
// process's write included). Each call decodes afresh, so no decoded value
// is shared. Only read-only loads use it (readOnlyReader); a
// read-modify-write reads afresh under the record lock.
func readRecordFileCached(path string, newValue func() any) ([]byte, any, error) {
	data, err := wsstate.ReadFileCached(path)
	if err != nil {
		return nil, nil, err
	}
	v := newValue()
	if err := json.Unmarshal(data, v); err != nil {
		return nil, nil, err
	}
	return data, v, nil
}

// readOnlyReader is the reader of read-only loads: the store's readFile seam
// when a test set one, then shared RAM, otherwise readRecordFileCached.
func (s *sessionStore) readOnlyReader(d sessionDirs) recordFileReader {
	if s.readFile != nil {
		return s.readFile
	}
	if c := s.recordCache(d); c != nil {
		return c.read
	}
	return readRecordFileCached
}

// loadRecordWith is loadRecord reading each file through read. A reader may
// hand out values it shares with other callers (the dashboard source's
// cache), so the record's slices, maps, and whiteboard may be shared: a
// caller of such a reader only reads them.
func loadRecordWith(d sessionDirs, key string, parts recordPart, raw io.Writer, read recordFileReader) (sessionRecord, bool, error) {
	return loadRecordWithBoard(d, key, parts, raw, read, nil)
}

// loadRecordWithBoard reads the legacy board part only when the board owner
// asks for it during import. A held or existing DB ignores the rollback copy.
func loadRecordWithBoard(d sessionDirs, key string, parts recordPart, raw io.Writer, read recordFileReader, openBoard func(*sessionRecord, string, io.Writer, legacyBoardReader) error) (record sessionRecord, legacy bool, err error) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return sessionRecord{}, false, errSessionNotFound
	}
	data, v, err := read(d.partPath(key, partKey), func() any { return new(sessionKeyRecord) })
	if errors.Is(err, fs.ErrNotExist) {
		data, v, err = read(d.legacyPath(key), func() any { return new(sessionRecord) })
		if err != nil {
			return sessionRecord{}, false, recordNotFound(err)
		}
		record = *v.(*sessionRecord)
		if record.SchemaVersion > sessionRecordSchemaVersion {
			return sessionRecord{}, true, fmt.Errorf("session schema_version %d is newer than supported %d", record.SchemaVersion, sessionRecordSchemaVersion)
		}
		if raw != nil {
			raw.Write(data)
		}
		if parts&partWhiteboard != 0 && openBoard != nil {
			snapshot := record.Whiteboard
			legacy := func() (*wswhiteboard.State, error) { return snapshot, nil }
			if err := openBoard(&record, key, raw, legacy); err != nil {
				return sessionRecord{}, true, err
			}
		}
		return record, true, nil
	}
	if err != nil {
		return sessionRecord{}, false, recordNotFound(err)
	}
	record.sessionKeyRecord = *v.(*sessionKeyRecord)
	if record.SchemaVersion > sessionRecordSchemaVersion {
		return sessionRecord{}, false, fmt.Errorf("session schema_version %d is newer than supported %d", record.SchemaVersion, sessionRecordSchemaVersion)
	}
	writeRawPart(raw, partKey, data)
	for _, part := range recordParts {
		if part == partKey || part == partWhiteboard || parts&part == 0 {
			continue
		}
		data, v, err := read(d.partPath(key, part), func() any { return reflect.New(reflect.TypeOf(record.partValue(part)).Elem()).Interface() })
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return sessionRecord{}, false, fmt.Errorf("read session %s: %w", part.fileName(), err)
		}
		reflect.ValueOf(record.partValue(part)).Elem().Set(reflect.ValueOf(v).Elem())
		writeRawPart(raw, part, data)
	}
	if parts&partWhiteboard != 0 && openBoard != nil {
		legacy := func() (*wswhiteboard.State, error) {
			_, v, err := read(d.partPath(key, partWhiteboard), func() any { return new(*wswhiteboard.State) })
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			if err != nil {
				return nil, fmt.Errorf("read session %s: %w", partWhiteboard.fileName(), err)
			}
			return *v.(**wswhiteboard.State), nil
		}
		if err := openBoard(&record, key, raw, legacy); err != nil {
			return sessionRecord{}, false, err
		}
	}
	return record, false, nil
}

// writeRawPart frames one part file's bytes into raw, so that moving bytes
// between two files never reads as the same content.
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
	unlock := s.lockSessionKey(d, key)
	defer unlock()

	var claimed bool
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		var cerr error
		claimed, cerr = db.claimKey(key, payload, policyParent, s.clock())
		return cerr
	}); err != nil {
		return false, err
	}
	if !claimed {
		return false, nil
	}
	// Drop any answer cached for a pruned key of the same name.
	s.sublead.Delete(key)
	s.boardExplorer.Delete(key)
	s.policyParent.Delete(key)
	s.playbookMarker.Delete(key)
	s.clearLastTouched(key)
	if trimmed := strings.TrimSpace(policyParent); trimmed != "" {
		s.policyParent.Store(key, policyParentEntry{key: trimmed})
	} else {
		s.policyParent.Store(key, policyParentEntry{})
	}
	// Write the claimed edge through to the lineage index (RAM only). Parent
	// is written only here, so the edge never changes while the key exists;
	// an undecodable payload is left to the next listing diff.
	var rec sessionKeyRecord
	if json.Unmarshal(payload, &rec) == nil {
		s.lineage(d).noteClaimed(key, rec.Parent)
	}
	return true, nil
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

// activityMark returns the path and stat of key's activity mark: key.json, or
// the legacy record file of a key not yet migrated.
func activityMark(d sessionDirs, key string) (string, os.FileInfo, bool) {
	path := d.partPath(key, partKey)
	info, err := wsstate.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		path = d.legacyPath(key)
		info, err = wsstate.Stat(path)
	}
	if err != nil {
		return "", nil, false
	}
	return path, info, true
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
	for k, at := range g.lastTouched {
		if elapsed := now.Sub(at); elapsed < 0 || elapsed >= touchGuardWindow {
			delete(g.lastTouched, k)
		}
	}
	g.touchMu.Unlock()
}

// writeFileAtomic replaces path via a temp file in its directory and the
// store's replace (wsstate.AtomicReplaceFile, which retries a Windows sharing
// violation against a reader in another process), so a concurrent reader
// never observes a partial file. A failed replace leaves path's previous
// content and removes the temp file.
func (s *sessionStore) writeFileAtomic(path string, payload []byte) error {
	replace := s.replace
	if replace == nil {
		replace = wsstate.AtomicReplaceFile
	}
	tmp, err := wsstate.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(payload); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := replace(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
