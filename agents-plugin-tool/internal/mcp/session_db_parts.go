package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const (
	sessionDBIdentityMaxEntries = 2048
	sessionDBIdentityMaxBytes   = 4 << 20

	sessionKeyLockShards = 64
)

var sessionKeyMu [sessionKeyLockShards]sync.Mutex

// lockSessionKey serializes read-modify-write sequences for (root, key)
// across sessionStore instances in this process, including unshared test
// stores that open short-lived sessions.db handles per operation. Acquire
// outside s.withSessionDB to preserve lock ordering.
func lockSessionKey(d sessionDirs, key string) func() {
	root, err := canonicalSessionDirsRoot(d)
	if err != nil {
		root = d.cacheRoot()
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(root))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(key))
	mu := &sessionKeyMu[h.Sum32()%sessionKeyLockShards]
	mu.Lock()
	return mu.Unlock
}

func (s *sessionStore) lockSessionKey(d sessionDirs, key string) func() {
	return lockSessionKey(d, key)
}

func (db *sessionDB) removeIdentityLocked(key string) bool {
	if db == nil || db.identity == nil {
		return false
	}
	prev, ok := db.identity[key]
	if !ok {
		return false
	}
	db.identityBytes -= len(prev)
	delete(db.identity, key)
	return true
}

func (db *sessionDB) invalidateLocked(key string) {
	if db.removeIdentityLocked(key) {
		db.identityInvalidations++
	}
	db.invalidateSidecar(key)
}

func (db *sessionDB) peekIdentityLocked(key string) ([]byte, bool) {
	if db == nil || db.identity == nil {
		return nil, false
	}
	raw, ok := db.identity[key]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), raw...), true
}

func (db *sessionDB) getIdentityLocked(key string) ([]byte, bool) {
	if db == nil || db.identity == nil {
		return nil, false
	}
	raw, ok := db.peekIdentityLocked(key)
	if !ok {
		db.identityMisses++
		return nil, false
	}
	db.identityHits++
	return raw, true
}

func (db *sessionDB) putIdentityLocked(key string, raw []byte) {
	if db == nil || db.identity == nil || len(raw) == 0 {
		return
	}
	if len(raw) > sessionDBIdentityMaxBytes {
		db.invalidateLocked(key)
		return
	}
	db.removeIdentityLocked(key)
	cp := append([]byte(nil), raw...)
	for len(db.identity) >= sessionDBIdentityMaxEntries || db.identityBytes+len(cp) > sessionDBIdentityMaxBytes {
		if len(db.identity) == 0 {
			break
		}
		for old, val := range db.identity {
			delete(db.identity, old)
			db.identityBytes -= len(val)
			db.identityEvictions++
			break
		}
	}
	db.identity[key] = cp
	db.identityBytes += len(cp)
}

type sessionIdentityStats struct {
	hits, misses, entries, bytes, evictions, invalidations int64
}

func (db *sessionDB) identityStats() sessionIdentityStats {
	if db == nil {
		return sessionIdentityStats{}
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	return sessionIdentityStats{
		hits:          db.identityHits,
		misses:        db.identityMisses,
		entries:       int64(len(db.identity)),
		bytes:         int64(db.identityBytes),
		evictions:     db.identityEvictions,
		invalidations: db.identityInvalidations,
	}
}

// identityCounters fills all dashboard record_cache_* keys from the bound
// exclusive sessionDB identity map without opening a handle or touching the FS.
func (r *SessionRecordCaches) identityCounters(out map[string]int64) {
	if out == nil {
		return
	}
	out["record_cache_hits"] = 0
	out["record_cache_misses"] = 0
	out["record_cache_revalidated"] = 0
	out["record_cache_entries"] = 0
	out["record_cache_bytes"] = 0
	out["record_cache_evictions"] = 0
	out["record_cache_invalidations"] = 0
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.sessionClosed || !r.sessionBound || r.sessionDB == nil {
		r.mu.Unlock()
		return
	}
	db := r.sessionDB
	r.activeDBOps.Add(1)
	r.mu.Unlock()
	defer r.activeDBOps.Done()

	stats := db.identityStats()
	out["record_cache_hits"] = stats.hits
	out["record_cache_misses"] = stats.misses
	out["record_cache_entries"] = stats.entries
	out["record_cache_bytes"] = stats.bytes
	out["record_cache_evictions"] = stats.evictions
	out["record_cache_invalidations"] = stats.invalidations
}

type sessionNewerSchemaError struct {
	version   int
	supported int
}

func (e sessionNewerSchemaError) Error() string {
	return fmt.Sprintf("session schema_version %d is newer than supported %d", e.version, e.supported)
}

func isFutureSessionRecordVersionError(err error) bool {
	var newerRec sessionNewerSchemaError
	return errors.As(err, &newerRec) || strings.Contains(err.Error(), "is newer than supported")
}

type sessionPartDecodeError struct {
	part recordPart
	err  error
}

func (e sessionPartDecodeError) Error() string {
	return fmt.Sprintf("read session %s: %v", e.part.fileName(), e.err)
}

func (e sessionPartDecodeError) Unwrap() error { return e.err }

func wrapSessionDBLoadError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errSessionUnreadable) || errors.Is(err, errSessionNotFound) {
		return err
	}
	var partErr sessionPartDecodeError
	if errors.Is(err, errSessionDBNewerSchema) || isFutureSessionRecordVersionError(err) || errors.As(err, &partErr) {
		return err
	}
	return sessionUnreadableError{err: err}
}

func parseSessionIdentity(data []byte) (sessionKeyRecord, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return sessionKeyRecord{}, sessionUnreadableError{err: errors.New("session identity must be a JSON object")}
	}
	var rec sessionKeyRecord
	if err := json.Unmarshal(trimmed, &rec); err != nil {
		return sessionKeyRecord{}, sessionUnreadableError{err: err}
	}
	if rec.SchemaVersion > sessionRecordSchemaVersion {
		return sessionKeyRecord{}, sessionNewerSchemaError{version: rec.SchemaVersion, supported: sessionRecordSchemaVersion}
	}
	if rec.SchemaVersion < 0 {
		return sessionKeyRecord{}, sessionUnreadableError{err: fmt.Errorf("invalid session schema_version %d", rec.SchemaVersion)}
	}
	return rec, nil
}

// readParts selectively reads identity and the requested record parts from
// sessions.db (importing on demand via ensureKey while migration is incomplete)
// and writes framed part bytes to raw when non-nil.
func (db *sessionDB) readParts(key string, parts recordPart, raw io.Writer) (sessionRecord, error) {
	rec, _, err := db.readPartsWithRawBoard(key, parts, raw, false)
	return rec, err
}

func (db *sessionDB) readPartsWithRawBoard(key string, parts recordPart, raw io.Writer, fetchRawBoard bool) (sessionRecord, []byte, error) {
	if db == nil || db.db == nil {
		return sessionRecord{}, nil, errSessionDBClosed
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return sessionRecord{}, nil, errSessionNotFound
	}

	needNonID := parts&(partAgenda|partTodos|partWhiteboard) != 0 || fetchRawBoard
	checkedIdentityCache := false
	if !needNonID && db.identity != nil {
		checkedIdentityCache = true
		db.mu.Lock()
		cachedID, _ := db.getIdentityLocked(key)
		db.mu.Unlock()
		if cachedID != nil {
			keyRec, err := parseSessionIdentity(cachedID)
			if err != nil {
				return sessionRecord{}, nil, err
			}
			writeRawPart(raw, partKey, cachedID)
			return sessionRecord{sessionKeyRecord: keyRec}, nil, nil
		}
	}

	if err := db.ensureKey(key); err != nil {
		return sessionRecord{}, nil, err
	}

	// Re-read the identity cache unconditionally under the same db.mu lock that
	// serializes SQLite writes and reads so multi-part reads never pair a
	// pre-unlock cached identity with newly committed part blobs.
	db.mu.Lock()
	var cachedID []byte
	if db.identity != nil {
		if checkedIdentityCache {
			cachedID, _ = db.peekIdentityLocked(key)
		} else {
			cachedID, _ = db.getIdentityLocked(key)
		}
	}
	if cachedID != nil && !needNonID {
		db.mu.Unlock()
		keyRec, err := parseSessionIdentity(cachedID)
		if err != nil {
			return sessionRecord{}, nil, err
		}
		writeRawPart(raw, partKey, cachedID)
		return sessionRecord{sessionKeyRecord: keyRec}, nil, nil
	}

	needIdentity := cachedID == nil
	needAgenda := parts&partAgenda != 0
	needTodos := parts&partTodos != 0
	needBoard := parts&partWhiteboard != 0 || fetchRawBoard

	cols := make([]string, 0, 4)
	dests := make([]any, 0, 4)
	var idBlob, agendaBlob, todosBlob, boardBlob []byte
	if needIdentity {
		cols = append(cols, "identity")
		dests = append(dests, &idBlob)
	}
	if needAgenda {
		cols = append(cols, "agenda")
		dests = append(dests, &agendaBlob)
	}
	if needTodos {
		cols = append(cols, "todos")
		dests = append(dests, &todosBlob)
	}
	if needBoard {
		cols = append(cols, "whiteboard")
		dests = append(dests, &boardBlob)
	}

	query := "SELECT " + strings.Join(cols, ", ") + " FROM sessions WHERE key = ?"
	err := db.db.QueryRowContext(context.Background(), query, key).Scan(dests...)
	if errors.Is(err, sql.ErrNoRows) {
		if !needIdentity {
			db.invalidateLocked(key)
		}
		db.mu.Unlock()
		return sessionRecord{}, nil, errSessionNotFound
	}
	if err != nil {
		db.mu.Unlock()
		return sessionRecord{}, nil, err
	}
	if !needIdentity {
		idBlob = cachedID
	}

	keyRec, err := parseSessionIdentity(idBlob)
	if err != nil {
		db.mu.Unlock()
		return sessionRecord{}, nil, err
	}
	if needIdentity {
		db.putIdentityLocked(key, idBlob)
	}
	db.mu.Unlock()

	rec := sessionRecord{sessionKeyRecord: keyRec}
	writeRawPart(raw, partKey, idBlob)
	if needAgenda && len(agendaBlob) > 0 {
		if err := json.Unmarshal(agendaBlob, &rec.Agenda); err != nil {
			return sessionRecord{}, nil, sessionPartDecodeError{part: partAgenda, err: err}
		}
		writeRawPart(raw, partAgenda, agendaBlob)
	}
	if needTodos && len(todosBlob) > 0 {
		if err := json.Unmarshal(todosBlob, &rec.Todos); err != nil {
			return sessionRecord{}, nil, sessionPartDecodeError{part: partTodos, err: err}
		}
		writeRawPart(raw, partTodos, todosBlob)
	}
	if parts&partWhiteboard != 0 && len(boardBlob) > 0 {
		if err := json.Unmarshal(boardBlob, &rec.Whiteboard); err != nil {
			return sessionRecord{}, nil, sessionPartDecodeError{part: partWhiteboard, err: err}
		}
		writeRawPart(raw, partWhiteboard, boardBlob)
	}
	if !fetchRawBoard {
		boardBlob = nil
	}
	return rec, boardBlob, nil
}

// readIdentityColumn reads key's identity bytes afresh from sessions.db,
// bypassing the in-memory identity cache. Missing rows return exists=false.
func (db *sessionDB) readIdentityColumn(key string) ([]byte, bool, error) {
	if db == nil || db.db == nil {
		return nil, false, errSessionDBClosed
	}
	ctx := context.Background()
	db.mu.Lock()
	defer db.mu.Unlock()
	var data []byte
	err := db.db.QueryRowContext(ctx, `SELECT identity FROM sessions WHERE key = ?`, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return append([]byte(nil), data...), true, nil
}

// writeParts atomically updates only the selected part columns (plus indexed
// identity projections when partKey is written) and last_touched_at in one SQL
// statement.
func (db *sessionDB) writeParts(key string, record *sessionRecord, parts recordPart, now time.Time) error {
	if db == nil || db.db == nil {
		return errSessionDBClosed
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return errSessionNotFound
	}
	if record == nil {
		return errors.New("session record is nil")
	}
	write := parts & partAll
	if write == 0 {
		return nil
	}

	if err := db.ensureKey(key); err != nil {
		return err
	}

	setClauses := make([]string, 0, 8)
	args := make([]any, 0, 9)
	var idBytes []byte
	cacheID := false

	if write&partKey != 0 {
		var err error
		idBytes, err = json.Marshal(&record.sessionKeyRecord)
		if err != nil {
			return err
		}
		cacheID = record.SchemaVersion >= 0 && record.SchemaVersion <= sessionRecordSchemaVersion
		setClauses = append(setClauses, "identity = ?", "parent = ?", "scope = ?", "root = ?")
		args = append(args, idBytes, record.Parent, record.Scope, record.Root)
	}
	if write&partAgenda != 0 {
		if record.partEmpty(partAgenda) {
			setClauses = append(setClauses, "agenda = NULL")
		} else {
			b, err := json.Marshal(record.Agenda)
			if err != nil {
				return err
			}
			setClauses = append(setClauses, "agenda = ?")
			args = append(args, b)
		}
	}
	if write&partTodos != 0 {
		if record.partEmpty(partTodos) {
			setClauses = append(setClauses, "todos = NULL")
		} else {
			b, err := json.Marshal(record.Todos)
			if err != nil {
				return err
			}
			setClauses = append(setClauses, "todos = ?")
			args = append(args, b)
		}
	}
	if write&partWhiteboard != 0 {
		if record.partEmpty(partWhiteboard) {
			setClauses = append(setClauses, "whiteboard = NULL")
		} else {
			b, err := json.Marshal(record.Whiteboard)
			if err != nil {
				return err
			}
			setClauses = append(setClauses, "whiteboard = ?")
			args = append(args, b)
		}
	}
	if now.IsZero() {
		now = time.Now()
	}
	setClauses = append(setClauses, "last_touched_at = ?")
	args = append(args, now.UnixNano(), key)
	query := "UPDATE sessions SET " + strings.Join(setClauses, ", ") + " WHERE key = ?"

	ctx := context.Background()
	db.mu.Lock()
	defer db.mu.Unlock()

	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		db.invalidateLocked(key)
		db.invalidateSidecar(key)
		return fmt.Errorf("%w: %s", errSessionNotFound, key)
	}
	if err := tx.Commit(); err != nil {
		db.invalidateLocked(key)
		db.invalidateSidecar(key)
		return err
	}
	db.invalidateSidecar(key)
	if write&partKey != 0 {
		if cacheID {
			db.putIdentityLocked(key, idBytes)
		} else {
			db.invalidateLocked(key)
		}
	}
	return nil
}

// loadRecordWithBoard reads key's requested record parts from sessions.db and
// invokes openBoard only after all database operations and locks are released.
func (s *sessionStore) loadRecordWithBoard(
	d sessionDirs,
	key string,
	parts recordPart,
	raw io.Writer,
	openBoard func(*sessionRecord, string, io.Writer, legacyBoardReader) error,
) (sessionRecord, error) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return sessionRecord{}, errSessionNotFound
	}

	needBoardCallback := openBoard != nil && parts&partWhiteboard != 0
	var rec sessionRecord
	var wbBlob []byte

	if err := s.withSessionDB(d, func(db *sessionDB) error {
		if !needBoardCallback {
			var err error
			rec, err = db.readParts(key, parts, raw)
			return err
		}
		var err error
		rec, wbBlob, err = db.readPartsWithRawBoard(key, parts&^partWhiteboard, raw, true)
		return err
	}); err != nil {
		return sessionRecord{}, wrapSessionDBLoadError(err)
	}

	if !needBoardCallback {
		return rec, nil
	}

	legacy := func() (*wswhiteboard.State, error) {
		if len(bytes.TrimSpace(wbBlob)) == 0 {
			return nil, nil
		}
		var state *wswhiteboard.State
		if err := json.Unmarshal(wbBlob, &state); err != nil {
			return nil, fmt.Errorf("read session %s: %w", partWhiteboard.fileName(), err)
		}
		return state, nil
	}
	if err := openBoard(&rec, key, raw, legacy); err != nil {
		return sessionRecord{}, err
	}
	return rec, nil
}

func (s *sessionStore) keysForReply(d sessionDirs, replyID string) ([]string, error) {
	if strings.TrimSpace(replyID) == "" {
		return nil, nil
	}
	var keys []string
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		var err error
		keys, err = db.keysForReply(replyID)
		return err
	}); err != nil {
		return nil, err
	}
	return keys, nil
}
