package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const insertClaimedSessionSQL = `
INSERT OR IGNORE INTO sessions (
    key, reply_id, parent, policy_parent, scope, root, last_touched_at, identity
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
`

// claimKey atomically inserts a newly minted session key into sessions.db,
// checking unimported legacy disk paths for collisions while migration is
// incomplete. Returns (false, nil) when the key is already taken.
func (db *sessionDB) claimKey(key string, payload []byte, policyParent string, now time.Time) (bool, error) {
	return db.claimSession(key, payload, policyParent, "", now)
}

// The marker and key share a transaction so a concurrent children walk
// cannot observe an executor between key publication and classification.
func (db *sessionDB) claimSession(key string, payload []byte, policyParent, sidecarOwner string, now time.Time) (bool, error) {
	if db == nil || db.db == nil {
		return false, errSessionDBClosed
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return false, errSessionNotFound
	}
	rec, err := parseSessionIdentity(payload)
	if err != nil {
		return false, err
	}
	if !db.complete.Load() {
		exists, err := legacyKeyExists(db.dirs, key)
		if err != nil {
			return false, err
		}
		if exists {
			return false, nil
		}
	}
	if now.IsZero() {
		now = time.Now()
	}
	policyParent = strings.TrimSpace(policyParent)

	ctx := context.Background()
	db.mu.Lock()
	defer db.mu.Unlock()

	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(
		ctx,
		insertClaimedSessionSQL,
		key,
		wsmailbox.ReplyID(key),
		rec.Parent,
		policyParent,
		rec.Scope,
		rec.Root,
		now.UnixNano(),
		payload,
	)
	if err != nil {
		return false, err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if rows == 0 {
		return false, nil
	}
	if sidecarOwner != "" {
		if sidecarOwner != policyParent || rec.Parent != sidecarOwner || rec.Scope != string(roleLead) || rec.CompanionRole != "" || sidecarOwner == key || !sessionKeyFilenamePattern.MatchString(sidecarOwner) {
			return false, errSessionNotFound
		}
		marker, err := json.Marshal(boardSidecarMarker{ChildKey: key, BoardKey: sidecarOwner})
		if err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET board_sidecar = ? WHERE key = ?", marker, key); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		db.invalidateLocked(key)
		db.invalidateSidecar(key)
		return false, err
	}
	db.invalidateSidecar(key)
	db.putIdentityLocked(key, payload)
	return true, nil
}

func legacyKeyExists(d sessionDirs, key string) (bool, error) {
	if d.sessions != "" {
		if _, err := wsstate.Lstat(d.keyDir(key)); err == nil {
			return true, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	if d.legacy != "" {
		if _, err := wsstate.Lstat(d.legacyPath(key)); err == nil {
			return true, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// keysForReply returns all session keys matching replyID in sorted order using
// the indexed reply_id column, falling back to legacy key discovery +
// read-through only on miss while migration is incomplete.
func (db *sessionDB) keysForReply(replyID string) ([]string, error) {
	if db == nil || db.db == nil {
		return nil, errSessionDBClosed
	}
	if strings.TrimSpace(replyID) == "" {
		return nil, nil
	}
	ctx := context.Background()
	keys, err := db.queryKeysForReply(ctx, replyID)
	if err != nil {
		return nil, err
	}
	if len(keys) > 0 || db.complete.Load() {
		return keys, nil
	}

	legacy, err := db.legacyKeys()
	if err != nil {
		return nil, err
	}
	matched := false
	for _, k := range legacy {
		if wsmailbox.ReplyID(k) != replyID {
			continue
		}
		matched = true
		if err := db.ensureKey(k); err != nil {
			return nil, err
		}
	}
	if !matched {
		return nil, nil
	}
	return db.queryKeysForReply(ctx, replyID)
}

func (db *sessionDB) queryKeysForReply(ctx context.Context, replyID string) ([]string, error) {
	db.mu.Lock()
	defer db.mu.Unlock()

	rows, err := db.db.QueryContext(ctx, `SELECT key FROM sessions WHERE reply_id = ? ORDER BY key`, replyID)
	if err != nil {
		return nil, err
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			_ = rows.Close()
			return nil, err
		}
		keys = append(keys, k)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return keys, nil
}

// childrenOf returns the sorted direct child keys of parent from sessions.db
// without scanning legacy directories.
func (db *sessionDB) childrenOf(parent string) ([]string, error) {
	if db == nil || db.db == nil {
		return nil, errSessionDBClosed
	}
	if parent == "" {
		return nil, nil
	}
	db.mu.Lock()
	defer db.mu.Unlock()

	rows, err := db.db.QueryContext(context.Background(), `SELECT key FROM sessions WHERE parent = ? ORDER BY key`, parent)
	if err != nil {
		return nil, err
	}
	var children []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			_ = rows.Close()
			return nil, err
		}
		children = append(children, k)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return children, nil
}

// legacyChildren collects parent -> child edges from unimported legacy
// identities in one pass while migration is incomplete, skipping keys already
// in sessions.db, reading identity files only, and writing nothing to SQLite.
func (db *sessionDB) legacyChildren() (map[string][]string, error) {
	if db == nil || db.db == nil {
		return nil, errSessionDBClosed
	}
	if db.complete.Load() {
		return nil, nil
	}
	keys, err := db.legacyKeys()
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, nil
	}
	dbKeys, err := db.existingKeysForLegacyChildren(context.Background(), keys)
	if err != nil {
		return nil, err
	}

	var out map[string][]string
	for _, key := range keys {
		if dbKeys[key] {
			continue
		}
		parent, ok, err := readLegacyIdentityParent(db.dirs, key)
		if err != nil {
			return nil, err
		}
		if !ok || parent == "" {
			continue
		}
		if out == nil {
			out = make(map[string][]string)
		}
		out[parent] = append(out[parent], key)
	}
	return out, nil
}

func (db *sessionDB) existingKeysForLegacyChildren(ctx context.Context, keys []string) (map[string]bool, error) {
	db.mu.Lock()
	defer db.mu.Unlock()

	if len(keys) <= 256 {
		return existingSessionKeys(ctx, db.db, keys)
	}
	rows, err := db.db.QueryContext(ctx, `SELECT key FROM sessions`)
	if err != nil {
		return nil, err
	}
	existing := make(map[string]bool, len(keys))
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			_ = rows.Close()
			return nil, err
		}
		existing[key] = true
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return existing, nil
}

func readLegacyIdentityParent(d sessionDirs, key string) (string, bool, error) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return "", false, nil
	}
	if d.sessions != "" {
		data, err := wsstate.ReadFile(d.partPath(key, partKey))
		if err == nil {
			rec, _, perr := parseLegacyIdentity(data)
			if perr != nil {
				if isLegacyIdentityError(perr) {
					return "", false, nil
				}
				return "", false, perr
			}
			return rec.Parent, true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false, sessionUnreadableError{err: err}
		}
	}
	if d.legacy == "" {
		return "", false, nil
	}
	data, err := wsstate.ReadFile(d.legacyPath(key))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return "", false, sessionUnreadableError{err: err}
	}
	rec, _, perr := parseLegacyIdentity(data)
	if perr != nil {
		if isLegacyIdentityError(perr) {
			return "", false, nil
		}
		return "", false, perr
	}
	return rec.Parent, true, nil
}

type sessionMarkerKind int

const (
	sessionMarkerString sessionMarkerKind = iota + 1
	sessionMarkerJSON
)

func sessionMarkerColumnSpec(column string) (kind sessionMarkerKind, selectSQL, updateSQL string, ok bool) {
	switch column {
	case "policy_parent":
		return sessionMarkerString,
			`SELECT policy_parent FROM sessions WHERE key = ?`,
			`UPDATE sessions SET policy_parent = ? WHERE key = ?`,
			true
	case "sublead":
		return sessionMarkerJSON,
			`SELECT sublead FROM sessions WHERE key = ?`,
			`UPDATE sessions SET sublead = ? WHERE key = ?`,
			true
	case "playbook":
		return sessionMarkerJSON,
			`SELECT playbook FROM sessions WHERE key = ?`,
			`UPDATE sessions SET playbook = ? WHERE key = ?`,
			true
	case "board_explorer":
		return sessionMarkerJSON,
			`SELECT board_explorer FROM sessions WHERE key = ?`,
			`UPDATE sessions SET board_explorer = ? WHERE key = ?`,
			true
	default:
		return 0, "", "", false
	}
}

// readMarker reads one allowlisted marker column for key (performing
// read-through import when incomplete). Missing rows return errSessionNotFound;
// unset markers return (nil, nil).
func (db *sessionDB) readMarker(key, column string) ([]byte, error) {
	if db == nil || db.db == nil {
		return nil, errSessionDBClosed
	}
	kind, selectSQL, _, ok := sessionMarkerColumnSpec(column)
	if !ok {
		return nil, fmt.Errorf("unsupported session marker column %q", column)
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return nil, errSessionNotFound
	}
	if err := db.ensureKey(key); err != nil {
		return nil, err
	}

	ctx := context.Background()
	db.mu.Lock()
	defer db.mu.Unlock()

	if kind == sessionMarkerString {
		var val string
		err := db.db.QueryRowContext(ctx, selectSQL, key).Scan(&val)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errSessionNotFound
		}
		if err != nil {
			return nil, err
		}
		if val == "" {
			return nil, nil
		}
		return []byte(val), nil
	}

	var val []byte
	err := db.db.QueryRowContext(ctx, selectSQL, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	if len(val) == 0 {
		return nil, nil
	}
	return append([]byte(nil), val...), nil
}

// writeMarker updates one allowlisted marker column for key in a single
// transaction without modifying identity or last_touched_at.
func (db *sessionDB) writeMarker(key, column string, payload []byte) error {
	if db == nil || db.db == nil {
		return errSessionDBClosed
	}
	kind, _, updateSQL, ok := sessionMarkerColumnSpec(column)
	if !ok {
		return fmt.Errorf("unsupported session marker column %q", column)
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return errSessionNotFound
	}

	var arg any
	if kind == sessionMarkerString {
		arg = strings.TrimSpace(string(payload))
	} else if payload != nil {
		if !json.Valid(payload) {
			return fmt.Errorf("invalid JSON for session marker %s", column)
		}
		arg = append([]byte(nil), payload...)
	}

	if err := db.ensureKey(key); err != nil {
		return err
	}

	ctx := context.Background()
	db.mu.Lock()
	defer db.mu.Unlock()

	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, updateSQL, arg, key)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return fmt.Errorf("%w: %s", errSessionNotFound, key)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.invalidateSidecar(key)
	return nil
}

// readBoardSidecarColumn reads the immutable board_sidecar marker bytes for
// key. exists reports whether the session row exists; isNull distinguishes a
// SQL NULL (no marker) from any stored bytes (including malformed markers).
func (db *sessionDB) readBoardSidecarColumn(key string, ensure bool) (raw []byte, exists, isNull bool, err error) {
	if db == nil || db.db == nil {
		return nil, false, false, errSessionDBClosed
	}
	if ensure {
		if err := db.ensureKey(key); err != nil {
			return nil, false, false, err
		}
	}
	ctx := context.Background()
	db.mu.Lock()
	defer db.mu.Unlock()
	var data []byte
	err = db.db.QueryRowContext(ctx, `SELECT board_sidecar, board_sidecar IS NULL FROM sessions WHERE key = ?`, key).Scan(&data, &isNull)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, false, nil
	}
	if err != nil {
		return nil, false, false, err
	}
	if !isNull {
		raw = append([]byte(nil), data...)
	}
	return raw, true, isNull, nil
}

// writeBoardSidecarOnce installs a marker only on an existing row whose
// board_sidecar column is still NULL. It returns written=false for an already
// issued or malformed identity and errSessionNotFound for a missing row.
func (db *sessionDB) writeBoardSidecarOnce(key string, payload []byte) (bool, error) {
	if db == nil || db.db == nil {
		return false, errSessionDBClosed
	}
	if !json.Valid(payload) {
		return false, fmt.Errorf("invalid JSON for session marker board_sidecar")
	}
	ctx := context.Background()
	db.mu.Lock()
	defer db.mu.Unlock()
	res, err := db.db.ExecContext(ctx, `UPDATE sessions SET board_sidecar = ? WHERE key = ? AND board_sidecar IS NULL`, payload, key)
	if err != nil {
		db.invalidateSidecar(key)
		return false, err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		db.invalidateSidecar(key)
		return false, err
	}
	if rows != 0 {
		db.invalidateSidecar(key)
		return true, nil
	}
	var one int
	err = db.db.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE key = ?`, key).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		db.invalidateSidecar(key)
		return false, errSessionNotFound
	}
	if err != nil {
		db.invalidateSidecar(key)
		return false, err
	}
	db.invalidateSidecar(key)
	return false, nil
}
