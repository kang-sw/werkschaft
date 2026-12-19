package wsmeta

import (
	"context"
	"database/sql"
	"errors"
)

// EvictCursor is the exclusive keyset position in ladder order
// (tier, archive_activity, reply_id) for bounded eviction candidate pages.
type EvictCursor struct {
	Tier            int
	ArchiveActivity int64
	ReplyID         string
}

// HotDue schedules a time-driven re-derivation of one hot row. DueAt 0 clears it.
type HotDue struct {
	ReplyID string
	DueAt   int64
}

// HotBackfill is the persisted one-shot hot-catalog backfill cursor.
type HotBackfill struct {
	Version  int
	Cursor   string
	Complete bool
}

// evictWhere must stay textually aligned with session_archive_catalog_evict's
// partial-index predicate: INDEXED BY pins the plan (the location index would
// otherwise win without ANALYZE stats and sort every hot row).
const evictWhere = "location IN ('hot','pending-hot') AND tier BETWEEN 1 AND 4"

// CatalogEvictCandidates returns at most limit hot or pending-hot rows with
// Tier 1-4 hints in ladder order strictly after the cursor. Only the key
// columns (ReplyID, Tier, ArchiveActivity) are filled: the read is answered
// from the covering partial index without table lookups, and archival
// captures a fresh row body itself.
func (s *Store) CatalogEvictCandidates(ctx context.Context, after *EvictCursor, limit int) ([]CatalogRow, error) {
	where := "WHERE " + evictWhere
	var args []any
	if after != nil {
		if err := validReplyID(after.ReplyID); err != nil {
			return nil, err
		}
		where += " AND (tier, archive_activity, reply_id) > (?, ?, ?)"
		args = append(args, after.Tier, after.ArchiveActivity, after.ReplyID)
	}
	args = append(args, archiveLimit(limit))
	var out []CatalogRow
	err := s.archiveRead(ctx, func(q querier) error {
		return archiveEach(ctx, q, evictCandidatesSQL(where), func(row scanner) error {
			var r CatalogRow
			err := row.Scan(&r.ReplyID, &r.Tier, &r.ArchiveActivity)
			if err == nil {
				out = append(out, r)
			}
			return err
		}, args...)
	})
	return out, err
}

func evictCandidatesSQL(where string) string {
	return "SELECT reply_id, tier, archive_activity FROM session_archive_catalog INDEXED BY session_archive_catalog_evict " + where + " ORDER BY tier, archive_activity, reply_id LIMIT ?"
}

// CatalogPutHot upserts only the incrementally maintained hot columns. An
// existing row is updated only while it is still hot/pending-hot with the same
// promotion stamp, so a racing archival or promotion always wins. New rows are
// inserted without a row body. demote drops the Tier 1-4 hint of rows that are
// still hot in the catalog but gone from the hot index, so phantom rows leave
// the candidate index (archived and pending-hot rows are untouched). Dues and
// the backfill cursor commit atomically with the rows. Intermediate backfill
// cursors commit relaxed (a lost cursor only repeats one batch); completion is
// durable.
func (s *Store) CatalogPutHot(ctx context.Context, rows []CatalogRow, dues []HotDue, demote []string, bf *HotBackfill) error {
	d := relaxed
	if bf != nil && bf.Complete {
		d = durable
	}
	now := s.opts.Now().UnixMilli()
	return s.archiveWrite(ctx, d, func(tx *sql.Tx) error {
		if err := eachIDChunk(demote, func(marks string, args []any) error {
			_, err := tx.ExecContext(driverCtx(ctx), "UPDATE session_archive_catalog SET tier=0, updated_at=? WHERE location='hot' AND tier BETWEEN 1 AND 4 AND reply_id IN ("+marks+")", append([]any{now}, args...)...)
			return err
		}); err != nil {
			return err
		}
		for _, r := range rows {
			if err := validReplyID(r.ReplyID); err != nil {
				return err
			}
			loc := r.Location
			if loc != ArchivePendingHot {
				loc = ArchiveHot
			}
			if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_archive_catalog(reply_id, location, bucket_date, archive_activity, date_source, expiry_class, expiry_basis_at, tier, promoted_at, updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(reply_id) DO UPDATE SET bucket_date=excluded.bucket_date, archive_activity=excluded.archive_activity,
 date_source=excluded.date_source, expiry_class=excluded.expiry_class, expiry_basis_at=CASE WHEN session_archive_catalog.location='hot' AND excluded.location='hot'
 AND session_archive_catalog.expiry_class='closed_subagent' AND excluded.expiry_class='closed_subagent'
 THEN MAX(session_archive_catalog.expiry_basis_at, excluded.expiry_basis_at) ELSE excluded.expiry_basis_at END, tier=excluded.tier, updated_at=excluded.updated_at
 WHERE session_archive_catalog.location IN ('hot','pending-hot') AND session_archive_catalog.promoted_at=excluded.promoted_at`,
				r.ReplyID, loc, r.BucketDate, r.ArchiveActivity, r.DateSource, r.ExpiryClass, r.ExpiryBasisAt, r.Tier, r.PromotedAt, now); err != nil {
				return err
			}
		}
		for _, due := range dues {
			if err := validReplyID(due.ReplyID); err != nil {
				return err
			}
			var err error
			if due.DueAt == 0 {
				_, err = tx.ExecContext(driverCtx(ctx), "DELETE FROM session_archive_hot_due WHERE reply_id=?", due.ReplyID)
			} else {
				_, err = tx.ExecContext(driverCtx(ctx), "INSERT INTO session_archive_hot_due(reply_id, due_at) VALUES(?,?) ON CONFLICT(reply_id) DO UPDATE SET due_at=excluded.due_at", due.ReplyID, due.DueAt)
			}
			if err != nil {
				return err
			}
		}
		if bf != nil {
			_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_archive_hot_backfill(id, version, cursor, complete, updated_at) VALUES(1,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET version=excluded.version, cursor=excluded.cursor, complete=excluded.complete, updated_at=excluded.updated_at`, bf.Version, bf.Cursor, bf.Complete, now)
			return err
		}
		return nil
	})
}

// HotDueGet returns the scheduled due times of the given rows.
func (s *Store) HotDueGet(ctx context.Context, ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	err := s.archiveRead(ctx, func(q querier) error {
		return eachIDChunk(ids, func(marks string, args []any) error {
			return archiveEach(ctx, q, "SELECT reply_id, due_at FROM session_archive_hot_due WHERE reply_id IN ("+marks+")", func(row scanner) error {
				var id string
				var at int64
				err := row.Scan(&id, &at)
				if err == nil {
					out[id] = at
				}
				return err
			}, args...)
		})
	})
	return out, err
}

// HotDueBefore returns at most limit row IDs whose due time is at or before at.
func (s *Store) HotDueBefore(ctx context.Context, at int64, limit int) ([]string, error) {
	var out []string
	err := s.archiveRead(ctx, func(q querier) error {
		return archiveEach(ctx, q, "SELECT reply_id FROM session_archive_hot_due WHERE due_at <= ? ORDER BY due_at, reply_id LIMIT ?", func(row scanner) error {
			var id string
			err := row.Scan(&id)
			if err == nil {
				out = append(out, id)
			}
			return err
		}, at, archiveLimit(limit))
	})
	return out, err
}

// HotBackfillState returns the persisted backfill cursor (zero before the first batch).
func (s *Store) HotBackfillState(ctx context.Context) (HotBackfill, error) {
	var b HotBackfill
	err := s.archiveRead(ctx, func(q querier) error {
		err := q.QueryRowContext(driverCtx(ctx), "SELECT version, cursor, complete FROM session_archive_hot_backfill WHERE id=1").Scan(&b.Version, &b.Cursor, &b.Complete)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return b, err
}
