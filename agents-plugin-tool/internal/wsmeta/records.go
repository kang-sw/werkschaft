package wsmeta

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
)

// NativeSessionCensus includes every known record, even when its backend
// session has not been assigned and there is no file sidecar.
type NativeSessionCensus struct {
	KnownIDs []string
	Refs     []NativeSessionRef
}

// NativeSessionRef carries the fields needed to decide whether orphan
// cleanup must protect a backend session.
type NativeSessionRef struct {
	ReplyID           string `json:"reply_id"`
	Backend           string `json:"backend"`
	SessionID         string `json:"backend_session_id"`
	HolderID          string `json:"holder_id"`
	ClosedAt          string `json:"closed_at"`
	HandedOffAt       string `json:"handed_off_at"`
	NativeDiscardedAt string `json:"native_discarded_at"`
}

// RecordDeltaBound is how many member deltas a conversation record keeps
// before the next patch folds them into its snapshot (1991): a restore reads
// one snapshot and at most this many deltas.
const RecordDeltaBound = 32

// ErrNoRecord reports a record operation on a conversation the store has no
// record for.
var ErrNoRecord = errors.New("wsmeta: no such agent record")

// ErrStaleHolder reports a holder cursor write from a holder that no longer
// holds the conversation (a late final ring line or heartbeat after a
// replacement attached). The write is refused and changes nothing.
var ErrStaleHolder = errors.New("wsmeta: holder no longer holds the conversation")

// requireImported refuses live writes until the import marker committed: a
// write before it would be discarded by the import's table replacement.
// s.mu is held.
func (s *Store) requireImported(ctx context.Context, q querier) error {
	if s.imported {
		return nil
	}
	state, _, err := importState(ctx, q)
	if err != nil {
		return err
	}
	if state != importComplete {
		return ErrNotImported
	}
	s.imported = true
	return nil
}

func validReplyID(id string) error {
	if !replyIDPattern.MatchString(id) {
		return fmt.Errorf("wsmeta: invalid reply-id %q", id)
	}
	return nil
}

// PutRecord replaces reply-id's whole record (creation, or a deliberate
// full rewrite) and drops its deltas. Its holder cursors stay: they belong
// to the holders, not to the snapshot.
func (s *Store) PutRecord(ctx context.Context, replyID, sessionGen string, record []byte) error {
	if err := validReplyID(replyID); err != nil {
		return err
	}
	if _, err := object(record); err != nil {
		return fmt.Errorf("wsmeta: record for %s: %w", replyID, err)
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES(?, ?, ?, 1)
			ON CONFLICT(reply_id) DO UPDATE SET session_gen = excluded.session_gen, snapshot_json = excluded.snapshot_json, next_delta = 1`, replyID, sessionGen, record); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM agent_record_deltas WHERE reply_id = ?`, replyID)
		return err
	})
}

// PatchRecord appends one delta of top-level record members (a null value
// removes the member) instead of rewriting the record. The patch that
// reaches RecordDeltaBound folds every delta into the snapshot in the same
// transaction. An empty patch commits nothing.
func (s *Store) PatchRecord(ctx context.Context, replyID string, patch map[string]json.RawMessage) error {
	if err := validReplyID(replyID); err != nil {
		return err
	}
	if len(patch) == 0 {
		return nil
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		var next int64
		if err := tx.QueryRowContext(driverCtx(ctx), `SELECT next_delta FROM agent_records WHERE reply_id = ?`, replyID).Scan(&next); errors.Is(err, sql.ErrNoRows) {
			return ErrNoRecord
		} else if err != nil {
			return err
		}
		if newHolder, ok := patch["holder_id"]; ok {
			// A holder change starts the new holder's ring at zero, as the
			// runner's attach does (runner_process.go: HolderID, HolderSeq =
			// id, 0): the old holder's sequence never becomes the new
			// holder's replay position, and no earlier cursor overlays it.
			snapshot, deltas, err := loadRecordParts(ctx, tx, replyID)
			if err != nil {
				return err
			}
			current, err := recordHolder(snapshot, deltas)
			if err != nil {
				return err
			}
			var nextHolder string
			if !isNull(newHolder) {
				_ = json.Unmarshal(newHolder, &nextHolder)
			}
			if nextHolder != current {
				if _, ok := patch["holder_seq"]; !ok {
					reset := make(map[string]json.RawMessage, len(patch)+1)
					for k, v := range patch {
						reset[k] = v
					}
					reset["holder_seq"] = json.RawMessage(`null`)
					if raw, err = json.Marshal(reset); err != nil {
						return err
					}
				}
				if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM agent_holder_cursors WHERE reply_id = ?`, replyID); err != nil {
					return err
				}
			}
		}
		if next > RecordDeltaBound {
			return s.compactRecord(ctx, tx, replyID, raw)
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO agent_record_deltas(reply_id, seq, patch_json) VALUES(?, ?, ?)`, replyID, next, raw); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `UPDATE agent_records SET next_delta = ? WHERE reply_id = ?`, next+1, replyID)
		return err
	})
}

// compactRecord folds the stored deltas and extra into the snapshot.
func (s *Store) compactRecord(ctx context.Context, tx *sql.Tx, replyID string, extra []byte) error {
	snapshot, deltas, err := loadRecordParts(ctx, tx, replyID)
	if err != nil {
		return err
	}
	folded, err := mergeRecord(snapshot, append(deltas, extra), nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(driverCtx(ctx), `UPDATE agent_records SET snapshot_json = ?, next_delta = 1 WHERE reply_id = ?`, folded, replyID); err != nil {
		return err
	}
	_, err = tx.ExecContext(driverCtx(ctx), `DELETE FROM agent_record_deltas WHERE reply_id = ?`, replyID)
	return err
}

// SetHolderCursor records that the runner applied holderID's ring through
// seq for reply-id (1992). Only the record's current holder (its assembled
// holder_id) may write: a superseded holder's late write fails with
// ErrStaleHolder and leaves the current holder's cursor alone. The cursor
// only advances, and the cursors of earlier holders of that conversation are
// dropped: a sequence never carries over to another holder's ring. This is
// the sequence-only write that replaces the whole-record rewrite on a final
// ring line and a dirty heartbeat.
func (s *Store) SetHolderCursor(ctx context.Context, replyID, holderID string, seq uint64) error {
	if err := validReplyID(replyID); err != nil {
		return err
	}
	if holderID == "" {
		return fmt.Errorf("wsmeta: empty holder id")
	}
	if seq > math.MaxInt64 {
		// SQLite integers are signed 64-bit; a larger value would compare
		// out of order.
		return fmt.Errorf("wsmeta: holder sequence %d exceeds %d", seq, int64(math.MaxInt64))
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		snapshot, deltas, err := loadRecordParts(ctx, tx, replyID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoRecord
		} else if err != nil {
			return err
		}
		current, err := recordHolder(snapshot, deltas)
		if err != nil {
			return err
		}
		if current != holderID {
			return fmt.Errorf("%w: %s holds %s, not %s", ErrStaleHolder, current, replyID, holderID)
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM agent_holder_cursors WHERE reply_id = ? AND holder_id != ?`, replyID, holderID); err != nil {
			return err
		}
		_, err = tx.ExecContext(driverCtx(ctx), `INSERT INTO agent_holder_cursors(reply_id, holder_id, holder_seq) VALUES(?, ?, ?)
			ON CONFLICT(reply_id, holder_id) DO UPDATE SET holder_seq = excluded.holder_seq
			WHERE excluded.holder_seq > agent_holder_cursors.holder_seq`, replyID, holderID, int64(seq))
		return err
	})
}

// recordHolder returns the holder_id of the record snapshot and deltas
// assemble, scanning the deltas newest first.
func recordHolder(snapshot []byte, deltas [][]byte) (string, error) {
	for i := len(deltas) - 1; i >= 0; i-- {
		patch, err := object(deltas[i])
		if err != nil {
			return "", err
		}
		if v, ok := patch["holder_id"]; ok {
			if isNull(v) {
				return "", nil
			}
			// A non-string holder_id names no holder, as mergeRecord reads it.
			var h string
			_ = json.Unmarshal(v, &h)
			return h, nil
		}
	}
	m, err := object(snapshot)
	if err != nil {
		return "", err
	}
	var h string
	_, _ = member(m, "holder_id", &h)
	return h, nil
}

// DeleteRecord removes reply-id's record, deltas and cursors.
func (s *Store) DeleteRecord(ctx context.Context, replyID string) error {
	if err := validReplyID(replyID); err != nil {
		return err
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM agent_records WHERE reply_id = ?`, replyID)
		return err
	})
}

// Record lazily reads one assembled record, including archived records.
func (s *Store) Record(ctx context.Context, replyID string) (AgentRecord, bool, error) {
	if err := validReplyID(replyID); err != nil {
		return AgentRecord{}, false, err
	}
	var rec AgentRecord
	var found bool
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		var gen string
		if err := q.QueryRowContext(driverCtx(ctx), `SELECT session_gen FROM agent_records WHERE reply_id = ?`, replyID).Scan(&gen); errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		snapshot, deltas, err := loadRecordParts(ctx, q, replyID)
		if err != nil {
			return err
		}
		cursors, err := loadCursors(ctx, q, replyID)
		if err != nil {
			return err
		}
		assembled, err := mergeRecord(snapshot, deltas, cursors)
		if err != nil {
			return err
		}
		rec, found = AgentRecord{ReplyID: replyID, SessionGen: gen, JSON: assembled, HolderCursors: cursors, Deltas: len(deltas)}, true
		return nil
	})
	return rec, found, err
}

// ProtectedNativeSessionRefs returns every known agent record ID alongside the
// protection fields needed by orphan native-session cleanup. Complete zero-delta
// rows are extracted in SQL without copying snapshot_json; rows with deltas or
// failing the SQL completeness check are merged and validated after Store.mu is
// released.
func (s *Store) ProtectedNativeSessionRefs(ctx context.Context) (NativeSessionCensus, error) {
	return s.protectedNativeSessionRefs(ctx, nil)
}

type nativeSessionFallback struct {
	replyID  string
	snapshot []byte
	deltas   [][]byte
}

type nativeSessionRecord struct {
	NativeSessionRef
	WSKey string `json:"ws_session_key"`
	Root  string `json:"root"`
}

// Streaming subqueries (LIMIT -1 OFFSET 0) prevent SQLite flattening without
// temp B-trees or full-row materialization, so each zero-delta snapshot is cast
// and validated once via lazy nested CASE guards and accepted docs extract
// scalars once in the outer SELECT.
const protectedNativeSessionQuery = `
SELECT
	q.reply_id,
	CASE WHEN q.doc IS NOT NULL THEN 1 ELSE 0 END,
	COALESCE(json_extract(q.doc, '$.backend'), ''),
	COALESCE(json_extract(q.doc, '$.backend_session_id'), ''),
	COALESCE(json_extract(q.doc, '$.holder_id'), ''),
	COALESCE(json_extract(q.doc, '$.closed_at'), ''),
	COALESCE(json_extract(q.doc, '$.handed_off_at'), ''),
	COALESCE(json_extract(q.doc, '$.native_discarded_at'), ''),
	CASE WHEN q.doc IS NULL THEN q.snapshot_json END
FROM (
	SELECT
		s.reply_id,
		s.snapshot_json,
		CASE
			WHEN s.txt IS NOT NULL
			THEN CASE
				WHEN json_valid(s.txt) = 1
				THEN CASE
					WHEN json_type(s.txt) = 'object'
					THEN CASE
						WHEN json_type(s.txt, '$.reply_id') = 'text'
							AND json_extract(s.txt, '$.reply_id') = s.reply_id
							AND json_type(s.txt, '$.ws_session_key') = 'text'
							AND json_extract(s.txt, '$.ws_session_key') != ''
							AND json_type(s.txt, '$.root') = 'text'
							AND json_extract(s.txt, '$.root') != ''
							AND COALESCE(json_type(s.txt, '$.backend_session_id'), 'null') IN ('text', 'null')
							AND COALESCE(json_type(s.txt, '$.backend'), 'null') IN ('text', 'null')
							AND COALESCE(json_type(s.txt, '$.holder_id'), 'null') IN ('text', 'null')
							AND COALESCE(json_type(s.txt, '$.closed_at'), 'null') IN ('text', 'null')
							AND COALESCE(json_type(s.txt, '$.handed_off_at'), 'null') IN ('text', 'null')
							AND COALESCE(json_type(s.txt, '$.native_discarded_at'), 'null') IN ('text', 'null')
						THEN s.txt
					END
				END
			END
		END AS doc
	FROM (
		SELECT
			r.reply_id,
			r.snapshot_json,
			CASE
				WHEN NOT EXISTS (SELECT 1 FROM agent_record_deltas d WHERE d.reply_id = r.reply_id)
				THEN CAST(r.snapshot_json AS TEXT)
			END AS txt
		FROM agent_records r
		ORDER BY r.reply_id
		LIMIT -1 OFFSET 0
	) s
	LIMIT -1 OFFSET 0
) q`

// protectedNativeSessionRefs is the testable implementation of
// ProtectedNativeSessionRefs. When probe is non-nil, it is called after
// Store.mu is released: once per SQL fast-path row with fast=true, and once
// immediately before each fallback row's mergeRecord and validation with
// fast=false.
func (s *Store) protectedNativeSessionRefs(ctx context.Context, probe func(fast bool, replyID string)) (NativeSessionCensus, error) {
	var census NativeSessionCensus
	var fallbacks []nativeSessionFallback
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		var (
			knownIDs    []string
			refs        []NativeSessionRef
			fbList      []nativeSessionFallback
			fallbackIdx map[string]int
		)
		if err := each(ctx, q, protectedNativeSessionQuery, func(row scanner) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			var (
				id       string
				fast     int
				ref      NativeSessionRef
				snapshot []byte
			)
			if err := row.Scan(
				&id,
				&fast,
				&ref.Backend,
				&ref.SessionID,
				&ref.HolderID,
				&ref.ClosedAt,
				&ref.HandedOffAt,
				&ref.NativeDiscardedAt,
				&snapshot,
			); err != nil {
				return err
			}
			if fast == 1 {
				knownIDs = append(knownIDs, id)
				if ref.SessionID != "" {
					ref.ReplyID = id
					refs = append(refs, ref)
				}
				return nil
			}
			if fallbackIdx == nil {
				fallbackIdx = map[string]int{}
			}
			fallbackIdx[id] = len(fbList)
			fbList = append(fbList, nativeSessionFallback{
				replyID:  id,
				snapshot: snapshot,
			})
			return nil
		}); err != nil {
			return err
		}
		if len(fbList) > 0 {
			if err := each(ctx, q, `SELECT reply_id, patch_json FROM agent_record_deltas ORDER BY reply_id, seq`, func(row scanner) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				var id string
				var delta []byte
				if err := row.Scan(&id, &delta); err != nil {
					return err
				}
				if idx, ok := fallbackIdx[id]; ok {
					fbList[idx].deltas = append(fbList[idx].deltas, delta)
				}
				return nil
			}); err != nil {
				return err
			}
		}
		census = NativeSessionCensus{
			KnownIDs: knownIDs,
			Refs:     refs,
		}
		fallbacks = fbList
		return nil
	})
	if err != nil {
		return NativeSessionCensus{}, err
	}
	if probe != nil {
		for _, id := range census.KnownIDs {
			if err := ctx.Err(); err != nil {
				return NativeSessionCensus{}, err
			}
			probe(true, id)
		}
	}
	for _, fb := range fallbacks {
		if err := ctx.Err(); err != nil {
			return NativeSessionCensus{}, err
		}
		if probe != nil {
			probe(false, fb.replyID)
		}
		assembled, err := mergeRecord(fb.snapshot, fb.deltas, nil)
		if err != nil {
			return NativeSessionCensus{}, fmt.Errorf("agent record %s: %w", fb.replyID, err)
		}
		var rec nativeSessionRecord
		if err := json.Unmarshal(assembled, &rec); err != nil {
			return NativeSessionCensus{}, fmt.Errorf("agent record %s: %w", fb.replyID, err)
		}
		if rec.ReplyID != fb.replyID || rec.WSKey == "" || rec.Root == "" {
			return NativeSessionCensus{}, fmt.Errorf("agent record %s is not a complete agent record", fb.replyID)
		}
		census.KnownIDs = append(census.KnownIDs, fb.replyID)
		if rec.SessionID != "" {
			census.Refs = append(census.Refs, rec.NativeSessionRef)
		}
	}
	if len(fallbacks) > 0 {
		slices.Sort(census.KnownIDs)
		slices.SortFunc(census.Refs, func(a, b NativeSessionRef) int {
			return cmp.Compare(a.ReplyID, b.ReplyID)
		})
	}
	return census, nil
}

// Records reads and assembles every agent record from the store's snapshot,
// deltas, and holder cursors. It is read-only and, like Load, requires the
// legacy import to have committed before serving the result.
func (s *Store) Records(ctx context.Context) (map[string]AgentRecord, error) {
	var records map[string]AgentRecord
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		assembled, err := loadRecords(ctx, q)
		if err != nil {
			return err
		}
		records = assembled
		return nil
	})
	return records, err
}

func loadRecords(ctx context.Context, q querier) (map[string]AgentRecord, error) {
	return loadRecordsWhere(ctx, q, "")
}

const activeArchiveFilter = " WHERE reply_id NOT IN (SELECT reply_id FROM session_archive_catalog WHERE location = 'archive')"

func loadRecordsWhere(ctx context.Context, q querier, filter string) (map[string]AgentRecord, error) {
	type recordParts struct {
		gen      string
		snapshot []byte
		deltas   [][]byte
		cursors  map[string]uint64
	}
	parts := map[string]*recordParts{}
	if err := each(ctx, q, "SELECT reply_id, session_gen, snapshot_json FROM agent_records"+filter+" ORDER BY reply_id", func(row scanner) error {
		var id string
		p := &recordParts{cursors: map[string]uint64{}}
		if err := row.Scan(&id, &p.gen, &p.snapshot); err != nil {
			return err
		}
		parts[id] = p
		return nil
	}); err != nil {
		return nil, err
	}
	if err := each(ctx, q, "SELECT reply_id, patch_json FROM agent_record_deltas"+filter+" ORDER BY reply_id, seq", func(row scanner) error {
		var id string
		var delta []byte
		if err := row.Scan(&id, &delta); err != nil {
			return err
		}
		if p := parts[id]; p != nil {
			p.deltas = append(p.deltas, delta)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := each(ctx, q, "SELECT reply_id, holder_id, holder_seq FROM agent_holder_cursors"+filter+" ORDER BY reply_id, holder_id", func(row scanner) error {
		var id, holder string
		var seq int64
		if err := row.Scan(&id, &holder, &seq); err != nil {
			return err
		}
		if p := parts[id]; p != nil {
			p.cursors[holder] = uint64(seq)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	records := make(map[string]AgentRecord, len(parts))
	for id, p := range parts {
		assembled, err := mergeRecord(p.snapshot, p.deltas, p.cursors)
		if err != nil {
			return nil, fmt.Errorf("agent record %s: %w", id, err)
		}
		records[id] = AgentRecord{
			ReplyID:       id,
			SessionGen:    p.gen,
			JSON:          assembled,
			HolderCursors: p.cursors,
			Deltas:        len(p.deltas),
		}
	}
	return records, nil
}

func loadRecordParts(ctx context.Context, q querier, replyID string) ([]byte, [][]byte, error) {
	var snapshot []byte
	if err := q.QueryRowContext(driverCtx(ctx), `SELECT snapshot_json FROM agent_records WHERE reply_id = ?`, replyID).Scan(&snapshot); err != nil {
		return nil, nil, err
	}
	rows, err := q.QueryContext(driverCtx(ctx), `SELECT patch_json FROM agent_record_deltas WHERE reply_id = ? ORDER BY seq`, replyID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var deltas [][]byte
	for rows.Next() {
		var d []byte
		if err := rows.Scan(&d); err != nil {
			return nil, nil, err
		}
		deltas = append(deltas, d)
	}
	return snapshot, deltas, rows.Err()
}

func loadCursors(ctx context.Context, q querier, replyID string) (map[string]uint64, error) {
	rows, err := q.QueryContext(driverCtx(ctx), `SELECT holder_id, holder_seq FROM agent_holder_cursors WHERE reply_id = ?`, replyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]uint64{}
	for rows.Next() {
		var h string
		var seq int64
		if err := rows.Scan(&h, &seq); err != nil {
			return nil, err
		}
		out[h] = uint64(seq)
	}
	return out, rows.Err()
}

// mergeRecord applies deltas to snapshot member-wise and, when cursors is
// non-nil, overlays holder_seq from the cursor of the record's own holder
// when that cursor is ahead. A cursor of another holder never applies.
func mergeRecord(snapshot []byte, deltas [][]byte, cursors map[string]uint64) ([]byte, error) {
	m, err := object(snapshot)
	if err != nil {
		return nil, err
	}
	for _, d := range deltas {
		patch, err := object(d)
		if err != nil {
			return nil, err
		}
		for k, v := range patch {
			if isNull(v) {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
	}
	if cursors != nil {
		var holder string
		var seq uint64
		_, _ = member(m, "holder_id", &holder)
		_, _ = member(m, "holder_seq", &seq)
		if c, ok := cursors[holder]; ok && holder != "" && c > seq {
			m["holder_seq"], _ = json.Marshal(c)
		}
	}
	return json.Marshal(m)
}
