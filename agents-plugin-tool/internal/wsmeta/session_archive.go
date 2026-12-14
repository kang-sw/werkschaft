package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

type ArchiveLocation string

const (
	ArchiveHot        ArchiveLocation = "hot"
	ArchivePendingHot ArchiveLocation = "pending-hot"
	ArchiveArchived   ArchiveLocation = "archive"
	ArchiveConflict   ArchiveLocation = "conflict"
	ArchiveMissing    ArchiveLocation = "missing"
)

type CatalogRow struct {
	ReplyID                        string
	Location                       ArchiveLocation
	BucketDate                     string
	ArchiveActivity                int64
	DateSource                     string
	ArchiveSeq                     int64
	ExpiryClass                    string
	ExpiryBasisAt                  int64
	Tier                           int
	GroupID                        string
	PromotedAt                     int64
	UnreadMail, OpenAsks, OpenAcks int
	RowJSON                        []byte
	UpdatedAt                      int64
}
type ArchiveIntent struct {
	ReplyID, GroupID, Op, Src, Dst, BucketDate string
	CreatedAt                                  int64
}
type LayoutShadowRow struct {
	Scope, ReplyID         string
	Starred                bool
	Parent, PrevID, NextID string
	Ordinal                int
	InOrder                bool
	ScopeJSON              []byte
	Revision               int64
}
type ShadowKey struct{ Scope, ReplyID string }
type ArchiveMigration struct {
	Phase, Cursor        string
	Classified, Complete bool
}
type CatalogCursor struct {
	BucketDate      string
	ArchiveActivity int64
	ReplyID         string
}

var ErrIntentPending = errors.New("wsmeta: session archive intent pending")
var ErrNoIntent = errors.New("wsmeta: no session archive intent")
var errArchiveUnchanged = errors.New("wsmeta: archive unchanged")

// Recovery metadata is authoritative, unlike the derived session index. Fence
// daemon reads/writes on import just like live layout and conversation records.
func (s *Store) archiveWrite(ctx context.Context, d durability, fn func(*sql.Tx) error) error {
	err := s.write(ctx, d, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		return fn(tx)
	})
	if errors.Is(err, errArchiveUnchanged) {
		return nil
	}
	return err
}
func (s *Store) archiveRead(ctx context.Context, fn func(querier) error) error {
	return s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		return fn(q)
	})
}
func archiveLimit(n int) int {
	if n == 0 {
		return 50
	}
	if n < 1 {
		return 1
	}
	if n > 200 {
		return 200
	}
	return n
}

const catalogColumns = "reply_id, location, bucket_date, archive_activity, date_source, archive_seq, expiry_class, expiry_basis_at, tier, group_id, promoted_at, unread_mail, open_asks, open_acks, row_json, updated_at"

func scanCatalog(row scanner) (CatalogRow, error) {
	var r CatalogRow
	err := row.Scan(&r.ReplyID, &r.Location, &r.BucketDate, &r.ArchiveActivity, &r.DateSource, &r.ArchiveSeq, &r.ExpiryClass, &r.ExpiryBasisAt, &r.Tier, &r.GroupID, &r.PromotedAt, &r.UnreadMail, &r.OpenAsks, &r.OpenAcks, &r.RowJSON, &r.UpdatedAt)
	return r, err
}
func putCatalogTx(ctx context.Context, tx *sql.Tx, r CatalogRow) error {
	if err := validReplyID(r.ReplyID); err != nil {
		return err
	}
	_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_archive_catalog (`+catalogColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(reply_id) DO UPDATE SET location=excluded.location, bucket_date=excluded.bucket_date, archive_activity=excluded.archive_activity,
 date_source=excluded.date_source, archive_seq=excluded.archive_seq, expiry_class=excluded.expiry_class, expiry_basis_at=excluded.expiry_basis_at,
 tier=excluded.tier, group_id=excluded.group_id, promoted_at=excluded.promoted_at, unread_mail=excluded.unread_mail, open_asks=excluded.open_asks,
 open_acks=excluded.open_acks, row_json=excluded.row_json, updated_at=excluded.updated_at`,
		r.ReplyID, r.Location, r.BucketDate, r.ArchiveActivity, r.DateSource, r.ArchiveSeq, r.ExpiryClass, r.ExpiryBasisAt, r.Tier, r.GroupID, r.PromotedAt, r.UnreadMail, r.OpenAsks, r.OpenAcks, r.RowJSON, r.UpdatedAt)
	return err
}

// eachIDChunk validates the whole input before issuing bounded IN queries.
func eachIDChunk(ids []string, fn func(string, []any) error) error {
	for _, id := range ids {
		if err := validReplyID(id); err != nil {
			return err
		}
	}
	for start := 0; start < len(ids); start += 500 {
		end := start + 500
		if end > len(ids) {
			end = len(ids)
		}
		args := make([]any, end-start)
		for i, id := range ids[start:end] {
			args[i] = id
		}
		if err := fn(strings.TrimSuffix(strings.Repeat("?,", len(args)), ","), args); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) CatalogGet(ctx context.Context, ids []string) (map[string]CatalogRow, error) {
	out := map[string]CatalogRow{}
	err := s.archiveRead(ctx, func(q querier) error {
		return eachIDChunk(ids, func(marks string, args []any) error {
			return archiveEach(ctx, q, "SELECT "+catalogColumns+" FROM session_archive_catalog WHERE reply_id IN ("+marks+")", func(row scanner) error {
				r, err := scanCatalog(row)
				if err == nil {
					out[r.ReplyID] = r
				}
				return err
			}, args...)
		})
	})
	return out, err
}
func (s *Store) CatalogPutBatch(ctx context.Context, rows []CatalogRow, mig *ArchiveMigration) error {
	d := relaxed
	if mig != nil {
		d = durable
	}
	return s.archiveWrite(ctx, d, func(tx *sql.Tx) error {
		for _, r := range rows {
			if err := putCatalogTx(ctx, tx, r); err != nil {
				return err
			}
		}
		if mig != nil {
			return s.putArchiveMigrationTx(ctx, tx, *mig)
		}
		return nil
	})
}

// CatalogPutBatchSeq writes rows stamped with a fresh archive_seq (MAX+1) and
// an optional migration checkpoint atomically. When rows is empty, no sequence
// is allocated and 0 is returned.
func (s *Store) CatalogPutBatchSeq(ctx context.Context, rows []CatalogRow, mig *ArchiveMigration) (int64, error) {
	d := relaxed
	if mig != nil {
		d = durable
	}
	var seq int64
	err := s.archiveWrite(ctx, d, func(tx *sql.Tx) error {
		if len(rows) > 0 {
			var err error
			seq, err = nextArchiveSeqTx(ctx, tx)
			if err != nil {
				return err
			}
			for _, r := range rows {
				r.ArchiveSeq = seq
				if err := putCatalogTx(ctx, tx, r); err != nil {
					return err
				}
			}
		}
		if mig != nil {
			return s.putArchiveMigrationTx(ctx, tx, *mig)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}
func (s *Store) catalogQuery(ctx context.Context, suffix string, args ...any) ([]CatalogRow, error) {
	var out []CatalogRow
	err := s.archiveRead(ctx, func(q querier) error {
		return archiveEach(ctx, q, "SELECT "+catalogColumns+" FROM session_archive_catalog "+suffix, func(row scanner) error {
			r, err := scanCatalog(row)
			if err == nil {
				out = append(out, r)
			}
			return err
		}, args...)
	})
	return out, err
}
func (s *Store) CatalogByLocation(ctx context.Context, loc ArchiveLocation, after string, limit int) ([]CatalogRow, error) {
	if after != "" {
		if err := validReplyID(after); err != nil {
			return nil, err
		}
	}
	return s.catalogQuery(ctx, "WHERE location=? AND reply_id>? ORDER BY reply_id LIMIT ?", loc, after, archiveLimit(limit))
}
func (s *Store) CatalogPage(ctx context.Context, after *CatalogCursor, limit int) ([]CatalogRow, error) {
	where := "WHERE location IN ('archive','pending-hot','conflict')"
	var args []any
	if after != nil {
		if err := validReplyID(after.ReplyID); err != nil {
			return nil, err
		}
		where += " AND (bucket_date < ? OR (bucket_date = ? AND archive_activity < ?) OR (bucket_date = ? AND archive_activity = ? AND reply_id > ?))"
		args = []any{after.BucketDate, after.BucketDate, after.ArchiveActivity, after.BucketDate, after.ArchiveActivity, after.ReplyID}
	}
	args = append(args, archiveLimit(limit))
	return s.catalogQuery(ctx, where+" ORDER BY bucket_date DESC, archive_activity DESC, reply_id ASC LIMIT ?", args...)
}

const (
	catalogArchivedSinceSQL = `INDEXED BY session_archive_catalog_seq_key
 WHERE archive_seq > 0 AND archive_seq > ?
 ORDER BY archive_seq, reply_id
 LIMIT ?`
	catalogSeqTailSQL = `INDEXED BY session_archive_catalog_seq_key
 WHERE archive_seq > 0 AND archive_seq = ? AND reply_id > ?
 ORDER BY reply_id`
	nextArchiveSeqSQL = `SELECT COALESCE(MAX(archive_seq),0)+1 FROM session_archive_catalog INDEXED BY session_archive_catalog_seq_key WHERE archive_seq > 0`
	maxArchiveSeqSQL  = `SELECT COALESCE(MAX(archive_seq),0) FROM session_archive_catalog INDEXED BY session_archive_catalog_seq_key WHERE archive_seq > 0`
)

func (s *Store) CatalogArchivedSince(ctx context.Context, seq int64, limit int) ([]CatalogRow, error) {
	return s.catalogQuery(ctx, catalogArchivedSinceSQL, seq, archiveLimit(limit))
}

// CatalogSeqTail returns any remaining catalog rows sharing archive_seq == seq
// strictly after afterID in reply_id order so since-mode pagination never splits
// a multi-member archive commit across a sequence watermark.
func (s *Store) CatalogSeqTail(ctx context.Context, seq int64, afterID string) ([]CatalogRow, error) {
	if err := validReplyID(afterID); err != nil {
		return nil, err
	}
	return s.catalogQuery(ctx, catalogSeqTailSQL, seq, afterID)
}
func (s *Store) CatalogSetCounts(ctx context.Context, id string, unread, asks, acks int) (bool, error) {
	if err := validReplyID(id); err != nil {
		return false, err
	}
	found := false
	err := s.archiveWrite(ctx, relaxed, func(tx *sql.Tx) error {
		var u, a, k int
		err := tx.QueryRowContext(driverCtx(ctx), "SELECT unread_mail, open_asks, open_acks FROM session_archive_catalog WHERE reply_id=?", id).Scan(&u, &a, &k)
		if errors.Is(err, sql.ErrNoRows) {
			return errArchiveUnchanged
		}
		if err != nil {
			return err
		}
		found = true
		if u == unread && a == asks && k == acks {
			return errArchiveUnchanged
		}
		_, err = tx.ExecContext(driverCtx(ctx), "UPDATE session_archive_catalog SET unread_mail=?, open_asks=?, open_acks=?, updated_at=? WHERE reply_id=?", unread, asks, acks, s.opts.Now().UnixMilli(), id)
		return err
	})
	return found, err
}
func deleteArchiveIDsTx(ctx context.Context, tx *sql.Tx, ids []string, tables ...string) error {
	return eachIDChunk(ids, func(marks string, args []any) error {
		for _, table := range tables {
			if _, err := tx.ExecContext(driverCtx(ctx), "DELETE FROM "+table+" WHERE reply_id IN ("+marks+")", args...); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Store) CatalogDelete(ctx context.Context, ids []string) error {
	return s.archiveWrite(ctx, relaxed, func(tx *sql.Tx) error {
		return deleteArchiveIDsTx(ctx, tx, ids, "session_archive_catalog", "session_layout_shadow", "session_archive_intents", "session_index_acks", "session_index", "session_archive_hot_due")
	})
}
func putShadowsTx(ctx context.Context, tx *sql.Tx, rows []LayoutShadowRow) error {
	for _, r := range rows {
		if err := validReplyID(r.ReplyID); err != nil {
			return err
		}
		for _, id := range []string{r.Parent, r.PrevID, r.NextID} {
			if id != "" {
				if err := validReplyID(id); err != nil {
					return err
				}
			}
		}
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_layout_shadow(scope,reply_id,starred,parent,prev_id,next_id,ordinal,in_order,scope_json,revision)
  VALUES(?,?,?,?,?,?,?,?,?,1) ON CONFLICT(scope,reply_id) DO UPDATE SET starred=excluded.starred, parent=excluded.parent,
  prev_id=excluded.prev_id,next_id=excluded.next_id,ordinal=excluded.ordinal,in_order=excluded.in_order,scope_json=excluded.scope_json,
  revision=session_layout_shadow.revision+1`, r.Scope, r.ReplyID, r.Starred, r.Parent, r.PrevID, r.NextID, r.Ordinal, r.InOrder, r.ScopeJSON)
		if err != nil {
			return err
		}
	}
	return nil
}
func insertIntentTx(ctx context.Context, tx *sql.Tx, r ArchiveIntent, op string) error {
	if err := validReplyID(r.ReplyID); err != nil {
		return err
	}
	result, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_archive_intents(reply_id,group_id,op,src,dst,bucket_date,created_at)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(reply_id) DO NOTHING`, r.ReplyID, r.GroupID, op, r.Src, r.Dst, r.BucketDate, r.CreatedAt)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: %s", ErrIntentPending, r.ReplyID)
	}
	return nil
}
func (s *Store) ArchiveBegin(ctx context.Context, intents []ArchiveIntent, shadows []LayoutShadowRow) error {
	return s.archiveWrite(ctx, durable, func(tx *sql.Tx) error {
		for _, r := range intents {
			if err := insertIntentTx(ctx, tx, r, "archive"); err != nil {
				return err
			}
		}
		return putShadowsTx(ctx, tx, shadows)
	})
}
func nextArchiveSeqTx(ctx context.Context, q querier) (int64, error) {
	var seq int64
	err := q.QueryRowContext(driverCtx(ctx), nextArchiveSeqSQL).Scan(&seq)
	return seq, err
}
func (s *Store) NextArchiveSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := s.archiveRead(ctx, func(q querier) error { var err error; seq, err = nextArchiveSeqTx(ctx, q); return err })
	return seq, err
}

// MaxArchiveSeq returns the highest archive_seq recorded in the catalog, or 0
// when no sequenced rows exist.
func (s *Store) MaxArchiveSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := s.archiveRead(ctx, func(q querier) error {
		return q.QueryRowContext(driverCtx(ctx), maxArchiveSeqSQL).Scan(&seq)
	})
	return seq, err
}
func (s *Store) ArchiveCommit(ctx context.Context, groupID string, rows []CatalogRow) (int64, error) {
	var seq int64
	err := s.archiveWrite(ctx, durable, func(tx *sql.Tx) error {
		for _, r := range rows {
			if err := validReplyID(r.ReplyID); err != nil {
				return err
			}
			var n int
			if err := tx.QueryRowContext(driverCtx(ctx), "SELECT count(*) FROM session_archive_intents WHERE reply_id=? AND group_id=? AND op='archive'", r.ReplyID, groupID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("%w: %s", ErrNoIntent, r.ReplyID)
			}
		}
		var err error
		seq, err = nextArchiveSeqTx(ctx, tx)
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			r.Location = ArchiveArchived
			r.ArchiveSeq = seq
			r.GroupID = groupID
			if err := putCatalogTx(ctx, tx, r); err != nil {
				return err
			}
			ids = append(ids, r.ReplyID)
		}
		if err := deleteArchiveIDsTx(ctx, tx, ids, "session_index_acks", "session_index", "session_archive_hot_due"); err != nil {
			return err
		}
		_, err = tx.ExecContext(driverCtx(ctx), "DELETE FROM session_archive_intents WHERE group_id=? AND op='archive'", groupID)
		return err
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}
func (s *Store) ArchiveAbort(ctx context.Context, groupID string) error {
	return s.archiveWrite(ctx, relaxed, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM session_layout_shadow WHERE reply_id IN
  (SELECT reply_id FROM session_archive_intents WHERE group_id=? AND op='archive')`, groupID); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), "DELETE FROM session_archive_intents WHERE group_id=? AND op='archive'", groupID)
		return err
	})
}
func (s *Store) PromoteBegin(ctx context.Context, intent ArchiveIntent) error {
	return s.archiveWrite(ctx, durable, func(tx *sql.Tx) error { return insertIntentTx(ctx, tx, intent, "promote") })
}
func (s *Store) PromoteCommit(ctx context.Context, id string, promotedAt int64, layout *RailLayoutPatch) (int64, error) {
	if err := validReplyID(id); err != nil {
		return 0, err
	}
	var seq int64
	err := s.archiveWrite(ctx, durable, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(driverCtx(ctx), "SELECT count(*) FROM session_archive_intents WHERE reply_id=? AND op='promote'", id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: %s", ErrNoIntent, id)
		}
		var err error
		seq, err = nextArchiveSeqTx(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_archive_catalog(reply_id,location,promoted_at,archive_seq) VALUES(?,'hot',?,?)
  ON CONFLICT(reply_id) DO UPDATE SET location='hot',promoted_at=excluded.promoted_at,archive_seq=excluded.archive_seq`, id, promotedAt, seq); err != nil {
			return err
		}
		if layout != nil {
			if err := applyRailLayoutPatchTx(ctx, tx, *layout); err != nil {
				return err
			}
		}
		return deleteArchiveIDsTx(ctx, tx, []string{id}, "session_layout_shadow", "session_archive_intents")
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}

const intentColumns = "reply_id,group_id,op,src,dst,bucket_date,created_at"

func scanIntent(row scanner) (ArchiveIntent, error) {
	var r ArchiveIntent
	err := row.Scan(&r.ReplyID, &r.GroupID, &r.Op, &r.Src, &r.Dst, &r.BucketDate, &r.CreatedAt)
	return r, err
}
func (s *Store) IntentsPending(ctx context.Context) ([]ArchiveIntent, error) {
	var out []ArchiveIntent
	err := s.archiveRead(ctx, func(q querier) error {
		return archiveEach(ctx, q, "SELECT "+intentColumns+" FROM session_archive_intents ORDER BY reply_id", func(row scanner) error {
			r, err := scanIntent(row)
			if err == nil {
				out = append(out, r)
			}
			return err
		})
	})
	return out, err
}
func (s *Store) IntentFor(ctx context.Context, id string) (ArchiveIntent, bool, error) {
	if err := validReplyID(id); err != nil {
		return ArchiveIntent{}, false, err
	}
	var r ArchiveIntent
	found := false
	err := s.archiveRead(ctx, func(q querier) error {
		var err error
		r, err = scanIntent(q.QueryRowContext(driverCtx(ctx), "SELECT "+intentColumns+" FROM session_archive_intents WHERE reply_id=?", id))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err
	})
	return r, found, err
}
func (s *Store) ClearIntent(ctx context.Context, id string, dropShadow bool) error {
	if err := validReplyID(id); err != nil {
		return err
	}
	return s.archiveWrite(ctx, relaxed, func(tx *sql.Tx) error {
		tables := []string{"session_archive_intents"}
		if dropShadow {
			tables = append(tables, "session_layout_shadow")
		}
		return deleteArchiveIDsTx(ctx, tx, []string{id}, tables...)
	})
}
func (s *Store) ShadowRows(ctx context.Context) ([]LayoutShadowRow, error) {
	return s.shadowRows(ctx, "", nil)
}

// ShadowRowsFor reads only one session through session_layout_shadow_id.
func (s *Store) ShadowRowsFor(ctx context.Context, id string) ([]LayoutShadowRow, error) {
	if err := validReplyID(id); err != nil {
		return nil, err
	}
	return s.shadowRows(ctx, " WHERE reply_id=?", []any{id})
}

func (s *Store) shadowRows(ctx context.Context, where string, args []any) ([]LayoutShadowRow, error) {
	var out []LayoutShadowRow
	err := s.archiveRead(ctx, func(q querier) error {
		return archiveEach(ctx, q, "SELECT scope,reply_id,starred,parent,prev_id,next_id,ordinal,in_order,scope_json,revision FROM session_layout_shadow"+where+" ORDER BY scope,reply_id", func(row scanner) error {
			var r LayoutShadowRow
			err := row.Scan(&r.Scope, &r.ReplyID, &r.Starred, &r.Parent, &r.PrevID, &r.NextID, &r.Ordinal, &r.InOrder, &r.ScopeJSON, &r.Revision)
			if err == nil {
				out = append(out, r)
			}
			return err
		}, args...)
	})
	return out, err
}
func (s *Store) UpdateRailLayoutWithShadow(ctx context.Context, patch RailLayoutPatch, put []LayoutShadowRow, del []ShadowKey) error {
	return s.archiveWrite(ctx, relaxed, func(tx *sql.Tx) error {
		if err := applyRailLayoutPatchTx(ctx, tx, patch); err != nil {
			return err
		}
		if err := putShadowsTx(ctx, tx, put); err != nil {
			return err
		}
		for _, key := range del {
			if err := validReplyID(key.ReplyID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(driverCtx(ctx), "DELETE FROM session_layout_shadow WHERE scope=? AND reply_id=?", key.Scope, key.ReplyID); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Store) ArchiveMigrationState(ctx context.Context) (ArchiveMigration, error) {
	m := ArchiveMigration{Phase: "classify"}
	err := s.archiveRead(ctx, func(q querier) error {
		err := q.QueryRowContext(driverCtx(ctx), "SELECT phase,cursor,classified,complete FROM session_archive_migration WHERE id=1").Scan(&m.Phase, &m.Cursor, &m.Classified, &m.Complete)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return m, err
}
func (s *Store) putArchiveMigrationTx(ctx context.Context, tx *sql.Tx, m ArchiveMigration) error {
	if m.Phase == "" {
		m.Phase = "classify"
	}
	_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_archive_migration(id,phase,cursor,classified,complete,updated_at) VALUES(1,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET phase=excluded.phase,cursor=excluded.cursor,classified=excluded.classified,complete=excluded.complete,updated_at=excluded.updated_at`,
		m.Phase, m.Cursor, m.Classified, m.Complete, s.opts.Now().UnixMilli())
	return err
}
func (s *Store) PutArchiveMigration(ctx context.Context, m ArchiveMigration) error {
	return s.archiveWrite(ctx, durable, func(tx *sql.Tx) error { return s.putArchiveMigrationTx(ctx, tx, m) })
}
func (s *Store) LoadActiveRecords(ctx context.Context) (map[string]AgentRecord, error) {
	var out map[string]AgentRecord
	err := s.archiveRead(ctx, func(q querier) error {
		var err error
		out, err = loadRecordsWhere(ctx, q, activeArchiveFilter)
		return err
	})
	return out, err
}
func (s *Store) LoadRecord(ctx context.Context, id string) (AgentRecord, bool, error) {
	return s.Record(ctx, id)
}

// archiveEach binds query arguments without interpolating caller-owned values.
func archiveEach(ctx context.Context, q querier, query string, scan func(scanner) error, args ...any) error {
	rows, err := q.QueryContext(driverCtx(ctx), query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
