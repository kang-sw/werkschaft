package mcp

import (
	"context"
	"database/sql"
	"errors"
	"runtime"
	"sort"
	"strings"
)

const sessionImportBatchSize = 64

const insertLegacySessionSQL = `
INSERT OR IGNORE INTO sessions (
    key, reply_id, parent, policy_parent, scope, root, last_touched_at,
    identity, agenda, todos, whiteboard, sublead, playbook, board_explorer, board_sidecar
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`

type sessionDBExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func nullableSessionBlob(b []byte) any {
	if b == nil {
		return nil
	}
	return b
}

func legacySessionInsertArgs(rec legacySessionRecord) []any {
	return []any{
		rec.key,
		rec.replyID,
		rec.parent,
		rec.policyParent,
		rec.scope,
		rec.root,
		rec.lastTouchedAt,
		rec.identity,
		nullableSessionBlob(rec.agenda),
		nullableSessionBlob(rec.todos),
		nullableSessionBlob(rec.whiteboard),
		nullableSessionBlob(rec.sublead),
		nullableSessionBlob(rec.playbook),
		nullableSessionBlob(rec.boardExplorer),
		nullableSessionBlob(rec.boardSidecar),
	}
}

func insertLegacySession(ctx context.Context, exec sessionDBExecer, rec legacySessionRecord) error {
	_, err := exec.ExecContext(ctx, insertLegacySessionSQL, legacySessionInsertArgs(rec)...)
	return err
}

func insertLegacySessionStmt(ctx context.Context, stmt *sql.Stmt, rec legacySessionRecord) error {
	_, err := stmt.ExecContext(ctx, legacySessionInsertArgs(rec)...)
	return err
}

func upsertSessionMeta(ctx context.Context, exec sessionDBExecer, key, value string) error {
	_, err := exec.ExecContext(
		ctx,
		`INSERT INTO session_meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	return err
}

// ImportSessions runs the cursored legacy import against the bound
// SessionRecordCaches database until completion or context cancellation.
func (r *SessionRecordCaches) ImportSessions(ctx context.Context) error {
	if r == nil {
		return errors.New("session record caches is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		r.mu.Lock()
		if r.sessionClosed {
			r.mu.Unlock()
			return errSessionDBClosed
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
		if !r.sessionBound || r.sessionDB == nil {
			r.mu.Unlock()
			return errors.New("session store is not bound")
		}
		db := r.sessionDB
		r.activeDBOps.Add(1)
		r.mu.Unlock()
		defer r.activeDBOps.Done()
		return db.importSessions(ctx)
	}
}

// ensureKey imports key on demand from legacy disk while migration is
// incomplete, checking SQLite first and skipping disk reads if already present.
// Missing keys return nil so callers handle sql.ErrNoRows; unreadable records
// return their error.
func (db *sessionDB) ensureKey(key string) error {
	if db == nil || db.db == nil {
		return errSessionDBClosed
	}
	if db.complete.Load() {
		return nil
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return nil
	}

	ctx := context.Background()
	var exists int
	err := db.db.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE key = ?`, key).Scan(&exists)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	rec, err := loadLegacySession(db.dirs, key)
	if err != nil {
		if err == errSessionNotFound {
			return nil
		}
		var identityErr legacyIdentityError
		if errors.As(err, &identityErr) {
			return identityErr.Unwrap()
		}
		return err
	}

	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	complete, err := readSessionImportComplete(ctx, tx)
	if err != nil {
		return err
	}
	if complete {
		db.complete.Store(true)
		return nil
	}

	if err := insertLegacySession(ctx, tx, rec); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.invalidateSidecar(key)
	return nil
}

// importSessions migrates legacy session files in lexicographic 64-key batches
// outside SQL transactions, advancing import_cursor per committed batch and
// publishing complete only after the final commit.
func (db *sessionDB) importSessions(ctx context.Context) error {
	if db == nil || db.db == nil {
		return errSessionDBClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if db.complete.Load() {
		return nil
	}

	db.importMu.Lock()
	defer db.importMu.Unlock()

	if db.complete.Load() {
		return nil
	}

	cursor, complete, err := readSessionImportState(ctx, db.db)
	if err != nil {
		return err
	}
	if complete {
		db.complete.Store(true)
		return nil
	}

	keys, err := db.legacyKeys()
	if err != nil {
		return err
	}

	start := sort.SearchStrings(keys, cursor)
	for start < len(keys) && keys[start] <= cursor {
		start++
	}
	if start >= len(keys) {
		if err := commitSessionImportComplete(ctx, db.db); err != nil {
			return err
		}
		db.complete.Store(true)
		return nil
	}

	for start < len(keys) {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(start+sessionImportBatchSize, len(keys))
		batch := keys[start:end]

		present, err := existingSessionKeys(ctx, db.db, batch)
		if err != nil {
			return err
		}

		toInsert := make([]legacySessionRecord, 0, len(batch))
		for _, key := range batch {
			if present[key] {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			rec, err := loadLegacySession(db.dirs, key)
			if err != nil {
				if err == errSessionNotFound || isLegacyIdentityError(err) {
					continue
				}
				return err
			}
			toInsert = append(toInsert, rec)
		}

		isLast := end == len(keys)
		nextCursor := batch[len(batch)-1]
		if isLast {
			nextCursor = ""
		}

		if err := commitSessionImportBatch(ctx, db.db, toInsert, nextCursor, isLast); err != nil {
			return err
		}
		for _, rec := range toInsert {
			db.invalidateSidecar(rec.key)
		}
		if isLast {
			db.complete.Store(true)
			return nil
		}

		start = end
		runtime.Gosched()
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

func readSessionImportState(ctx context.Context, q sessionDBQuerier) (cursor string, complete bool, err error) {
	complete, err = readSessionImportComplete(ctx, q)
	if err != nil || complete {
		return "", complete, err
	}
	err = q.QueryRowContext(ctx, `SELECT value FROM session_meta WHERE key = ?`, sessionMetaImportCursor).Scan(&cursor)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return cursor, false, nil
}

func existingSessionKeys(ctx context.Context, q sessionDBQuerier, keys []string) (map[string]bool, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?,", len(keys))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, len(keys))
	for i, key := range keys {
		args[i] = key
	}
	rows, err := q.QueryContext(ctx, `SELECT key FROM sessions WHERE key IN (`+placeholders+`)`, args...)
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

func commitSessionImportComplete(ctx context.Context, sqlDB *sql.DB) error {
	return commitSessionImportBatch(ctx, sqlDB, nil, "", true)
}

func commitSessionImportBatch(ctx context.Context, sqlDB *sql.DB, records []legacySessionRecord, nextCursor string, complete bool) error {
	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if len(records) > 0 {
		stmt, err := tx.PrepareContext(ctx, insertLegacySessionSQL)
		if err != nil {
			return err
		}
		for _, rec := range records {
			if err := insertLegacySessionStmt(ctx, stmt, rec); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	if err := upsertSessionMeta(ctx, tx, sessionMetaImportCursor, nextCursor); err != nil {
		return err
	}
	if complete {
		if err := upsertSessionMeta(ctx, tx, sessionMetaImportComplete, "1"); err != nil {
			return err
		}
	}
	return tx.Commit()
}
