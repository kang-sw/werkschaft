package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Pure read-only SQLite access for VisitHolderRecords. The store uses
// EXCLUSIVE WAL and TRUNCATE checkpoints on idle, so an idle or cleanly
// closed database has an absent or empty WAL and journal. Opening such a
// database with immutable=1&mode=ro reads the latest committed state without
// creating -shm/-wal files or taking locks; the caller verifies before/after
// file identity, size, mtime and sidecar stability to detect concurrent
// mutation. A non-empty WAL or journal cannot be inspected purely, so it
// fails uncertain and the owner must checkpoint/retry.

type holderPathStamp struct {
	exists bool
	stamp  wsstate.FileStamp
}

type holderDBState struct {
	db      holderPathStamp
	wal     holderPathStamp
	shm     holderPathStamp
	journal holderPathStamp
}

func statHolderRegular(path string) (holderPathStamp, error) {
	info, err := wsstate.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return holderPathStamp{}, nil
	}
	if err != nil {
		return holderPathStamp{}, err
	}
	if !info.Mode().IsRegular() {
		return holderPathStamp{}, &fs.PathError{Op: "stat", Path: path, Err: errNotRegular}
	}
	stamp, err := wsstate.StatPath(path)
	if err != nil {
		return holderPathStamp{}, err
	}
	return holderPathStamp{exists: true, stamp: stamp}, nil
}

func holderSidecarPresent(dbPath string) (bool, error) {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		st, err := statHolderRegular(dbPath + suffix)
		if err != nil {
			return false, err
		}
		if st.exists {
			return true, nil
		}
	}
	return false, nil
}

func captureHolderDBState(dbPath string) (holderDBState, error) {
	var st holderDBState
	var err error
	if st.db, err = statHolderRegular(dbPath); err != nil {
		return st, err
	}
	if st.wal, err = statHolderRegular(dbPath + "-wal"); err != nil {
		return st, err
	}
	if st.shm, err = statHolderRegular(dbPath + "-shm"); err != nil {
		return st, err
	}
	if st.journal, err = statHolderRegular(dbPath + "-journal"); err != nil {
		return st, err
	}
	return st, nil
}

func rejectHolderUnsafeState(dir string, st holderDBState) error {
	if !st.db.exists {
		return fmt.Errorf("wsmeta: holder records in %s are uncertain: database disappeared", dir)
	}
	if st.db.stamp.ID == (wsstate.FileID{}) {
		return fmt.Errorf("wsmeta: holder records in %s are uncertain: database file identity unavailable", dir)
	}
	for _, side := range []struct {
		name  string
		stamp holderPathStamp
	}{
		{"WAL", st.wal},
		{"journal", st.journal},
	} {
		if side.stamp.exists && side.stamp.stamp.Size > 0 {
			return fmt.Errorf("wsmeta: holder records in %s are uncertain: non-empty %s sidecar cannot be inspected read-only; checkpoint and retry after the owner is idle", dir, side.name)
		}
	}
	return nil
}

func sameHolderPathStamp(a, b holderPathStamp) bool {
	if a.exists != b.exists {
		return false
	}
	if !a.exists {
		return true
	}
	if a.stamp.ID == (wsstate.FileID{}) || b.stamp.ID == (wsstate.FileID{}) {
		return false
	}
	return a.stamp.ID == b.stamp.ID && a.stamp.Size == b.stamp.Size && a.stamp.ModTime.Equal(b.stamp.ModTime)
}

func sameHolderDBState(a, b holderDBState) bool {
	return sameHolderPathStamp(a.db, b.db) &&
		sameHolderPathStamp(a.wal, b.wal) &&
		sameHolderPathStamp(a.shm, b.shm) &&
		sameHolderPathStamp(a.journal, b.journal)
}

func openHolderDBReadOnly(dbPath string) (*sql.DB, error) {
	uri := sqliteURI(dbPath) + "?mode=ro&immutable=1"
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	return db, nil
}

func inspectHolderDB(ctx context.Context, db *sql.DB) (imported bool, err error) {
	var exists int
	if err := db.QueryRowContext(driverCtx(ctx), `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'meta')`).Scan(&exists); err != nil {
		return false, fmt.Errorf("holder metadata database is unreadable: %w", err)
	}
	if exists == 0 {
		return false, fmt.Errorf("holder metadata database is incomplete: missing meta table")
	}
	var raw string
	err = db.QueryRowContext(driverCtx(ctx), `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("holder metadata database is incomplete: missing schema_version")
	}
	if err != nil {
		return false, fmt.Errorf("holder metadata database is unreadable: %w", err)
	}
	version, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return false, fmt.Errorf("holder metadata database is malformed: invalid schema_version")
	}
	if version > SchemaVersion {
		return false, fmt.Errorf("holder metadata database has future schema_version %d", version)
	}
	if version < 1 {
		return false, fmt.Errorf("holder metadata database is incomplete: unsupported schema_version %d", version)
	}
	if version != SchemaVersion {
		return false, fmt.Errorf("holder metadata database has unsupported schema_version %d", version)
	}
	for _, table := range []string{"agent_records", "agent_record_deltas", "agent_holder_cursors", "durable_agent_records"} {
		var present int
		if err := db.QueryRowContext(driverCtx(ctx), `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)`, table).Scan(&present); err != nil {
			return false, fmt.Errorf("holder metadata database is unreadable: %w", err)
		}
		if present == 0 {
			return false, fmt.Errorf("holder metadata database is incomplete: missing table %s", table)
		}
	}
	var state string
	err = db.QueryRowContext(driverCtx(ctx), `SELECT value FROM meta WHERE key = 'import_state'`).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("holder metadata database is unreadable: %w", err)
	}
	return state == importComplete, nil
}

func visitHolderSQLite(ctx context.Context, dir, dbPath string, visit func(string, json.RawMessage) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	before, err := captureHolderDBState(dbPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	if err := rejectHolderUnsafeState(dir, before); err != nil {
		return err
	}
	db, err := openHolderDBReadOnly(dbPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = db.Close()
		}
	}()
	imported, err := inspectHolderDB(ctx, db)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s: %w", dir, err)
	}
	var other holderRecordIter
	if imported {
		other = &holderCommonIter{db: db}
	} else {
		other = &holderLegacyIter{dir: dir}
	}
	if err := mergeHolderIters(ctx, visit, &holderDurableIter{db: db}, other); err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		closed = true
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	closed = true
	after, err := captureHolderDBState(dbPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unstable: %w", dir, err)
	}
	if !sameHolderDBState(before, after) {
		return fmt.Errorf("wsmeta: holder records in %s are unstable: database or sidecar changed while reading", dir)
	}
	return nil
}

type holderDurableIter struct {
	db      *sql.DB
	started bool
	after   string
}

func (it *holderDurableIter) next(ctx context.Context) (string, json.RawMessage, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, false, err
	}
	var row *sql.Row
	if !it.started {
		row = it.db.QueryRowContext(driverCtx(ctx), `SELECT reply_id, backend, record_json FROM durable_agent_records ORDER BY reply_id LIMIT 1`)
	} else {
		row = it.db.QueryRowContext(driverCtx(ctx), `SELECT reply_id, backend, record_json FROM durable_agent_records WHERE reply_id > ? ORDER BY reply_id LIMIT 1`, it.after)
	}
	var id, backend string
	var raw []byte
	err := row.Scan(&id, &backend, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, fmt.Errorf("wsmeta: holder durable records are unreadable: %w", err)
	}
	it.started = true
	it.after = id
	if err := validReplyID(id); err != nil {
		return "", nil, false, fmt.Errorf("wsmeta: holder durable record %q is malformed: invalid reply-id", id)
	}
	if backend == "" {
		return "", nil, false, fmt.Errorf("wsmeta: holder durable record %s is malformed: missing backend", id)
	}
	shape, err := validateHolderRecord(id, raw)
	if err != nil {
		return "", nil, false, err
	}
	if shape.Backend != backend {
		return "", nil, false, fmt.Errorf("wsmeta: holder durable record %s is malformed: backend mismatch", id)
	}
	return id, json.RawMessage(raw), true, nil
}

type holderCommonIter struct {
	db      *sql.DB
	started bool
	after   string
}

func (it *holderCommonIter) next(ctx context.Context) (string, json.RawMessage, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, false, err
	}
	var row *sql.Row
	if !it.started {
		row = it.db.QueryRowContext(driverCtx(ctx), `SELECT reply_id, snapshot_json FROM agent_records ORDER BY reply_id LIMIT 1`)
	} else {
		row = it.db.QueryRowContext(driverCtx(ctx), `SELECT reply_id, snapshot_json FROM agent_records WHERE reply_id > ? ORDER BY reply_id LIMIT 1`, it.after)
	}
	var id string
	var snapshot []byte
	err := row.Scan(&id, &snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, fmt.Errorf("wsmeta: holder agent records are unreadable: %w", err)
	}
	it.started = true
	it.after = id
	if err := validReplyID(id); err != nil {
		return "", nil, false, fmt.Errorf("wsmeta: holder agent record %q is malformed: invalid reply-id", id)
	}
	if _, err := parseHolderShape(id, snapshot); err != nil {
		return "", nil, false, err
	}
	drows, err := it.db.QueryContext(driverCtx(ctx), `SELECT patch_json FROM agent_record_deltas WHERE reply_id = ? ORDER BY seq`, id)
	if err != nil {
		return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is unreadable: %w", id, err)
	}
	var deltas [][]byte
	for drows.Next() {
		if err := ctx.Err(); err != nil {
			_ = drows.Close()
			return "", nil, false, err
		}
		var delta []byte
		if err := drows.Scan(&delta); err != nil {
			_ = drows.Close()
			return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is unreadable: %w", id, err)
		}
		if err := validateHolderPatch(id, delta); err != nil {
			_ = drows.Close()
			return "", nil, false, err
		}
		deltas = append(deltas, delta)
	}
	if err := drows.Err(); err != nil {
		_ = drows.Close()
		return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is unreadable: %w", id, err)
	}
	if err := drows.Close(); err != nil {
		return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is unreadable: %w", id, err)
	}
	crows, err := it.db.QueryContext(driverCtx(ctx), `SELECT holder_id, holder_seq FROM agent_holder_cursors WHERE reply_id = ? ORDER BY holder_id`, id)
	if err != nil {
		return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is unreadable: %w", id, err)
	}
	cursors := map[string]uint64{}
	for crows.Next() {
		if err := ctx.Err(); err != nil {
			_ = crows.Close()
			return "", nil, false, err
		}
		var holder string
		var seq int64
		if err := crows.Scan(&holder, &seq); err != nil {
			_ = crows.Close()
			return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is unreadable: %w", id, err)
		}
		if holder == "" || seq < 0 {
			_ = crows.Close()
			return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is malformed: invalid holder cursor", id)
		}
		cursors[holder] = uint64(seq)
	}
	if err := crows.Err(); err != nil {
		_ = crows.Close()
		return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is unreadable: %w", id, err)
	}
	if err := crows.Close(); err != nil {
		return "", nil, false, fmt.Errorf("wsmeta: holder agent record %s is unreadable: %w", id, err)
	}
	assembled, err := mergeRecord(snapshot, deltas, cursors)
	if err != nil {
		return "", nil, false, holderMalformed(id)
	}
	if _, err := validateHolderRecord(id, assembled); err != nil {
		return "", nil, false, err
	}
	return id, json.RawMessage(assembled), true, nil
}
