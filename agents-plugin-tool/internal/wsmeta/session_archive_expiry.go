package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const (
	// ExpiryPending marks a session whose retention-expiry directory deletion is in flight.
	ExpiryPending = "pending"
	// ExpiryPartial marks a session whose directory deletion partially failed and needs retry.
	ExpiryPartial = "partial"
)

// ExpiryCursor is the exclusive keyset position in retention-expiry order
// (expiry_basis_at, reply_id) for bounded candidate pages.
type ExpiryCursor struct {
	BasisAt int64
	ReplyID string
}

// ExpiryCandidate is one bounded catalog candidate eligible for retention
// expiry recheck.
type ExpiryCandidate struct {
	ReplyID       string
	Location      ArchiveLocation
	ExpiryClass   string
	ExpiryBasisAt int64
}

// ExpiryMark records an in-flight or partially failed retention-expiry deletion.
type ExpiryMark struct {
	ReplyID   string
	State     string
	Location  string
	Trash     string
	CreatedAt int64
	UpdatedAt int64
}

const catalogExpiryCandidatesSQL = `SELECT reply_id, location, expiry_class, expiry_basis_at
 FROM session_archive_catalog INDEXED BY session_archive_catalog_expiry_key
 WHERE expiry_class != '' AND location IN ('hot','pending-hot','archive')
   AND expiry_basis_at > 0 AND expiry_basis_at <= ?
   AND (expiry_basis_at, reply_id) > (?, ?)
 ORDER BY expiry_basis_at, reply_id
 LIMIT ?`

// CatalogExpiryCandidates returns at most limit catalog rows eligible for
// retention expiry (non-empty expiry_class, location in hot/pending-hot/archive,
// 0 < expiry_basis_at <= cutoff) in (expiry_basis_at, reply_id) order strictly
// after cursor. Conflict, missing, and non-expiry rows are never returned.
func (s *Store) CatalogExpiryCandidates(ctx context.Context, cutoff int64, after *ExpiryCursor, limit int) ([]ExpiryCandidate, error) {
	var afterBasis int64
	var afterID string
	if after != nil {
		if err := validReplyID(after.ReplyID); err != nil {
			return nil, err
		}
		afterBasis = after.BasisAt
		afterID = after.ReplyID
	}
	var out []ExpiryCandidate
	err := s.archiveRead(ctx, func(q querier) error {
		return archiveEach(ctx, q, catalogExpiryCandidatesSQL, func(row scanner) error {
			var c ExpiryCandidate
			err := row.Scan(&c.ReplyID, &c.Location, &c.ExpiryClass, &c.ExpiryBasisAt)
			if err == nil {
				out = append(out, c)
			}
			return err
		}, cutoff, afterBasis, afterID, archiveLimit(limit))
	})
	return out, err
}

const expiryMarkColumns = "reply_id, state, location, trash, created_at, updated_at"

func scanExpiryMark(row scanner) (ExpiryMark, error) {
	var m ExpiryMark
	err := row.Scan(&m.ReplyID, &m.State, &m.Location, &m.Trash, &m.CreatedAt, &m.UpdatedAt)
	return m, err
}

// MarkExpiry durably upserts a retention-expiry deletion mark for m.ReplyID.
func (s *Store) MarkExpiry(ctx context.Context, m ExpiryMark) error {
	if err := validReplyID(m.ReplyID); err != nil {
		return err
	}
	return s.archiveWrite(ctx, durable, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_archive_expiry (`+expiryMarkColumns+`)
 VALUES (?, ?, ?, ?, ?, ?)
 ON CONFLICT(reply_id) DO UPDATE SET
  state=excluded.state,
  location=excluded.location,
  trash=excluded.trash,
  updated_at=excluded.updated_at`,
			m.ReplyID, m.State, m.Location, m.Trash, m.CreatedAt, m.UpdatedAt)
		return err
	})
}

// MarkExpiryPartial durably transitions an expiry mark to partial failure at
// unix ms timestamp at, preserving any recorded location, trash, and created_at.
func (s *Store) MarkExpiryPartial(ctx context.Context, id string, at int64) error {
	if err := validReplyID(id); err != nil {
		return err
	}
	return s.archiveWrite(ctx, durable, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_archive_expiry (`+expiryMarkColumns+`)
 VALUES (?, ?, '', '', ?, ?)
 ON CONFLICT(reply_id) DO UPDATE SET
  state=excluded.state,
  updated_at=excluded.updated_at`,
			id, ExpiryPartial, at, at)
		return err
	})
}

// ClearExpiryMark deletes any retention-expiry mark for id.
func (s *Store) ClearExpiryMark(ctx context.Context, id string) error {
	if err := validReplyID(id); err != nil {
		return err
	}
	return s.archiveWrite(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), "DELETE FROM session_archive_expiry WHERE reply_id = ?", id)
		return err
	})
}

const expiryMarksSQL = `SELECT ` + expiryMarkColumns + `
 FROM session_archive_expiry
 ORDER BY state, updated_at, reply_id
 LIMIT ?`

// ExpiryMarks returns at most limit expiry marks, ordered partial-first, then
// oldest updated_at, then reply_id.
func (s *Store) ExpiryMarks(ctx context.Context, limit int) ([]ExpiryMark, error) {
	var out []ExpiryMark
	err := s.archiveRead(ctx, func(q querier) error {
		return archiveEach(ctx, q, expiryMarksSQL, func(row scanner) error {
			m, err := scanExpiryMark(row)
			if err == nil {
				out = append(out, m)
			}
			return err
		}, archiveLimit(limit))
	})
	return out, err
}

// ExpiryMarked returns existing expiry marks keyed by reply ID for a bounded
// batch lookup. Empty input returns an empty map without querying.
func (s *Store) ExpiryMarked(ctx context.Context, ids []string) (map[string]ExpiryMark, error) {
	out := map[string]ExpiryMark{}
	if len(ids) == 0 {
		return out, nil
	}
	err := s.archiveRead(ctx, func(q querier) error {
		return eachIDChunk(ids, func(marks string, args []any) error {
			return archiveEach(ctx, q, "SELECT "+expiryMarkColumns+" FROM session_archive_expiry WHERE reply_id IN ("+marks+")", func(row scanner) error {
				m, err := scanExpiryMark(row)
				if err == nil {
					out[m.ReplyID] = m
				}
				return err
			}, args...)
		})
	})
	return out, err
}

// ErrChildExpiryProtected marks a child-expiry catalog proof that ExpireCommit
// must not remove. ReleaseChildExpiry owns that evidence once its conditions hold.
var ErrChildExpiryProtected = errors.New("wsmeta: child expiry evidence requires child release")

// ExpireCommit atomically removes an expired session's catalog, shadow,
// derived index, hot-due, and expiry-mark rows in one durable transaction.
// If an archive or promote intent is pending for id, it returns ErrIntentPending
// without deleting anything. Missing rows are ignored so retries are idempotent.
func (s *Store) ExpireCommit(ctx context.Context, id string) error {
	if err := validReplyID(id); err != nil {
		return err
	}
	return s.archiveWrite(ctx, durable, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(driverCtx(ctx), "SELECT count(*) FROM session_archive_intents WHERE reply_id = ?", id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w: %s", ErrIntentPending, id)
		}
		var class string
		err := tx.QueryRowContext(driverCtx(ctx), "SELECT expiry_class FROM session_archive_catalog WHERE reply_id = ?", id).Scan(&class)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && class == "closed_subagent" {
			return fmt.Errorf("%w: %s", ErrChildExpiryProtected, id)
		}
		return deleteArchiveIDsTx(ctx, tx, []string{id},
			"session_archive_catalog",
			"session_layout_shadow",
			"session_index_acks",
			"session_index",
			"session_archive_hot_due",
			"session_archive_expiry",
		)
	})
}
