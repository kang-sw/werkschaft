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

	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Pure read-only SQLite access for VisitHolderRecords. The store uses
// EXCLUSIVE WAL and TRUNCATE checkpoints on close. A live or idle database may
// have committed frames in its WAL without a -shm file; wssqlite overlays
// those committed pages on the database in a read-only synthetic file without
// creating sidecars, copying credentials or taking locks. A malformed,
// corrupt or incomplete WAL fails closed. A non-empty rollback journal cannot
// be inspected purely, so it fails uncertain and the owner must checkpoint or
// retry. The caller also verifies before/after file identity, size, mtime and
// sidecar stability to detect concurrent mutation.

const holderRecordBatchSize = 256

// holderKeysetOp includes an empty-string reply-id on the initial page so a
// malformed stored row is validated and rejected instead of skipped by > ”.
func holderKeysetOp(cursor string) string {
	if cursor == "" {
		return ">="
	}
	return ">"
}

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
	if st.journal.exists && st.journal.stamp.Size > 0 {
		return fmt.Errorf("wsmeta: holder records in %s are uncertain: non-empty journal sidecar cannot be inspected read-only; checkpoint and retry after the owner is idle", dir)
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

func validateHolderCommonIntegrity(ctx context.Context, db *sql.DB) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, check := range []struct {
		name  string
		query string
	}{
		{"delta", `SELECT d.reply_id FROM agent_record_deltas d WHERE NOT EXISTS (SELECT 1 FROM agent_records r WHERE r.reply_id = d.reply_id) LIMIT 1`},
		{"cursor", `SELECT c.reply_id FROM agent_holder_cursors c WHERE NOT EXISTS (SELECT 1 FROM agent_records r WHERE r.reply_id = c.reply_id) LIMIT 1`},
	} {
		var id string
		err := db.QueryRowContext(driverCtx(ctx), check.query).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("holder agent records are unreadable: %w", err)
		}
		return fmt.Errorf("holder agent records are incomplete: orphan %s for %s", check.name, id)
	}
	return nil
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
	snapshot, err := wssqlite.OpenReadOnlySnapshot(ctx, dbPath, wssqlite.SnapshotOptions{
		ExclusiveWALRetainedBytes: JournalSizeLimit,
	})
	if err != nil {
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return fmt.Errorf("wsmeta: holder records in %s are unstable: %w", dir, err)
		}
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = snapshot.Close()
		}
	}()
	db := snapshot.DB()
	imported, err := inspectHolderDB(ctx, db)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s: %w", dir, err)
	}
	if err := validateHolderCommonIntegrity(ctx, db); err != nil {
		return fmt.Errorf("wsmeta: holder records in %s: %w", dir, err)
	}
	projections := []holderRecordIter{&holderCommonIter{db: db}}
	if !imported {
		projections = append(projections, &holderLegacyIter{dir: dir})
	}
	if err := mergeHolderIters(ctx, visit, &holderDurableIter{db: db}, projections...); err != nil {
		return err
	}
	if err := snapshot.Close(); err != nil {
		closed = true
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return fmt.Errorf("wsmeta: holder records in %s are unstable: %w", dir, err)
		}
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
	db    *sql.DB
	after string
	batch []holderRecord
	idx   int
	done  bool
}

func (it *holderDurableIter) next(ctx context.Context) (holderRecord, bool, error) {
	for it.idx >= len(it.batch) {
		if it.done {
			return holderRecord{}, false, nil
		}
		if err := ctx.Err(); err != nil {
			return holderRecord{}, false, err
		}
		if err := it.loadBatch(ctx); err != nil {
			return holderRecord{}, false, err
		}
	}
	rec := it.batch[it.idx]
	it.idx++
	return rec, true, nil
}

func (it *holderDurableIter) loadBatch(ctx context.Context) error {
	it.batch = it.batch[:0]
	it.idx = 0
	rows, err := it.db.QueryContext(driverCtx(ctx), fmt.Sprintf(`SELECT reply_id, backend, record_json FROM durable_agent_records WHERE reply_id %s ? ORDER BY reply_id LIMIT ?`, holderKeysetOp(it.after)), it.after, holderRecordBatchSize)
	if err != nil {
		return fmt.Errorf("holder durable records are unreadable: %w", err)
	}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		var id, backend string
		var raw []byte
		if err := rows.Scan(&id, &backend, &raw); err != nil {
			_ = rows.Close()
			return fmt.Errorf("holder durable records are unreadable: %w", err)
		}
		if err := validReplyID(id); err != nil {
			_ = rows.Close()
			return fmt.Errorf("wsmeta: holder durable record %q is malformed: invalid reply-id", id)
		}
		if backend == "" {
			_ = rows.Close()
			return fmt.Errorf("wsmeta: holder durable record %s is malformed: missing backend", id)
		}
		shape, err := validateHolderRecord(id, raw)
		if err != nil {
			_ = rows.Close()
			return err
		}
		if shape.Backend != backend {
			_ = rows.Close()
			return fmt.Errorf("wsmeta: holder durable record %s is malformed: backend mismatch", id)
		}
		it.batch = append(it.batch, holderRecord{id: id, raw: json.RawMessage(raw), shape: shape, agentPresent: true})
		it.after = id
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("holder durable records are unreadable: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("holder durable records are unreadable: %w", err)
	}
	if len(it.batch) < holderRecordBatchSize {
		it.done = true
	}
	return nil
}

type holderCommonIter struct {
	db    *sql.DB
	after string
	batch []holderRecord
	idx   int
	done  bool
}

func (it *holderCommonIter) next(ctx context.Context) (holderRecord, bool, error) {
	for it.idx >= len(it.batch) {
		if it.done {
			return holderRecord{}, false, nil
		}
		if err := ctx.Err(); err != nil {
			return holderRecord{}, false, err
		}
		if err := it.loadBatch(ctx); err != nil {
			return holderRecord{}, false, err
		}
	}
	rec := it.batch[it.idx]
	it.idx++
	return rec, true, nil
}

func (it *holderCommonIter) loadBatch(ctx context.Context) error {
	it.batch = it.batch[:0]
	it.idx = 0
	prevAfter := it.after
	type commonBase struct {
		id        string
		snapshot  []byte
		nextDelta int64
	}
	var bases []commonBase
	rows, err := it.db.QueryContext(driverCtx(ctx), fmt.Sprintf(`SELECT reply_id, snapshot_json, next_delta FROM agent_records WHERE reply_id %s ? ORDER BY reply_id LIMIT ?`, holderKeysetOp(prevAfter)), prevAfter, holderRecordBatchSize)
	if err != nil {
		return fmt.Errorf("holder agent records are unreadable: %w", err)
	}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		var id string
		var snapshot []byte
		var nextDelta int64
		if err := rows.Scan(&id, &snapshot, &nextDelta); err != nil {
			_ = rows.Close()
			return fmt.Errorf("holder agent records are unreadable: %w", err)
		}
		bases = append(bases, commonBase{id: id, snapshot: snapshot, nextDelta: nextDelta})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("holder agent records are unreadable: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("holder agent records are unreadable: %w", err)
	}
	if len(bases) == 0 {
		it.done = true
		return nil
	}
	baseSet := make(map[string]struct{}, len(bases))
	for _, b := range bases {
		if err := validReplyID(b.id); err != nil {
			return fmt.Errorf("wsmeta: holder agent record %q is malformed: invalid reply-id", b.id)
		}
		baseSet[b.id] = struct{}{}
	}
	lastID := bases[len(bases)-1].id

	deltas := make(map[string][][]byte)
	drows, err := it.db.QueryContext(driverCtx(ctx), fmt.Sprintf(`SELECT reply_id, seq, patch_json FROM agent_record_deltas WHERE reply_id %s ? AND reply_id <= ? ORDER BY reply_id, seq`, holderKeysetOp(prevAfter)), prevAfter, lastID)
	if err != nil {
		return fmt.Errorf("holder agent record deltas are unreadable: %w", err)
	}
	for drows.Next() {
		if err := ctx.Err(); err != nil {
			_ = drows.Close()
			return err
		}
		var id string
		var seq int64
		var patch []byte
		if err := drows.Scan(&id, &seq, &patch); err != nil {
			_ = drows.Close()
			return fmt.Errorf("holder agent record deltas are unreadable: %w", err)
		}
		if _, ok := baseSet[id]; !ok {
			_ = drows.Close()
			return fmt.Errorf("wsmeta: holder agent record %s is malformed: orphan delta", id)
		}
		want := int64(len(deltas[id]) + 1)
		if seq != want {
			_ = drows.Close()
			return fmt.Errorf("wsmeta: holder agent record %s is malformed: gapped delta sequence %d (want %d)", id, seq, want)
		}
		if err := validateHolderPatch(id, patch); err != nil {
			_ = drows.Close()
			return err
		}
		deltas[id] = append(deltas[id], patch)
	}
	if err := drows.Err(); err != nil {
		_ = drows.Close()
		return fmt.Errorf("holder agent record deltas are unreadable: %w", err)
	}
	if err := drows.Close(); err != nil {
		return fmt.Errorf("holder agent record deltas are unreadable: %w", err)
	}

	cursors := make(map[string]map[string]uint64)
	crows, err := it.db.QueryContext(driverCtx(ctx), fmt.Sprintf(`SELECT reply_id, holder_id, holder_seq FROM agent_holder_cursors WHERE reply_id %s ? AND reply_id <= ? ORDER BY reply_id, holder_id`, holderKeysetOp(prevAfter)), prevAfter, lastID)
	if err != nil {
		return fmt.Errorf("holder agent record cursors are unreadable: %w", err)
	}
	for crows.Next() {
		if err := ctx.Err(); err != nil {
			_ = crows.Close()
			return err
		}
		var id, holder string
		var seq int64
		if err := crows.Scan(&id, &holder, &seq); err != nil {
			_ = crows.Close()
			return fmt.Errorf("holder agent record cursors are unreadable: %w", err)
		}
		if _, ok := baseSet[id]; !ok {
			_ = crows.Close()
			return fmt.Errorf("wsmeta: holder agent record %s is malformed: orphan holder cursor", id)
		}
		if holder == "" || seq < 0 {
			_ = crows.Close()
			return fmt.Errorf("wsmeta: holder agent record %s is malformed: invalid holder cursor", id)
		}
		m := cursors[id]
		if m == nil {
			m = map[string]uint64{}
			cursors[id] = m
		}
		m[holder] = uint64(seq)
	}
	if err := crows.Err(); err != nil {
		_ = crows.Close()
		return fmt.Errorf("holder agent record cursors are unreadable: %w", err)
	}
	if err := crows.Close(); err != nil {
		return fmt.Errorf("holder agent record cursors are unreadable: %w", err)
	}

	for _, b := range bases {
		if wantNext := int64(len(deltas[b.id]) + 1); b.nextDelta != wantNext {
			return fmt.Errorf("wsmeta: holder agent record %s is malformed: gapped delta sequence (next_delta %d, want %d)", b.id, b.nextDelta, wantNext)
		}
		if _, err := parseHolderShape(b.id, b.snapshot); err != nil {
			return err
		}
		raw := b.snapshot
		if len(deltas[b.id]) > 0 || len(cursors[b.id]) > 0 {
			assembled, err := mergeRecord(b.snapshot, deltas[b.id], cursors[b.id])
			if err != nil {
				return holderMalformed(b.id)
			}
			raw = assembled
		}
		shape, err := validateHolderRecord(b.id, raw)
		if err != nil {
			return err
		}
		it.batch = append(it.batch, holderRecord{id: b.id, raw: json.RawMessage(raw), shape: shape, agentPresent: true})
	}
	it.after = lastID
	if len(bases) < holderRecordBatchSize {
		it.done = true
	}
	return nil
}
