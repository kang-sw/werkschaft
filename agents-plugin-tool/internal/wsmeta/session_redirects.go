package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SessionRedirectMove is the reason recorded for a session Move redirect tombstone.
const SessionRedirectMove = "move"

// SessionRedirect records one durable Move redirect tombstone mapping a
// retired source session to its destination session.
type SessionRedirect struct {
	SourceReplyID string
	TargetReplyID string
	RetiredAt     int64  // unix ms
	Reason        string // "move"
}

// PutSessionRedirect inserts or updates a durable Move redirect tombstone keyed
// by SourceReplyID. Both reply IDs must be valid and distinct; an empty Reason
// defaults to SessionRedirectMove. Writes use the durable class because session
// retirement depends on the tombstone surviving a crash.
func (s *Store) PutSessionRedirect(ctx context.Context, r SessionRedirect) error {
	return s.putSessionRedirect(ctx, r, nil)
}

func (s *Store) putSessionRedirect(ctx context.Context, r SessionRedirect, retry *SessionMigrationRetry) error {
	if err := validReplyID(r.SourceReplyID); err != nil {
		return fmt.Errorf("wsmeta: session redirect source: %w", err)
	}
	if err := validReplyID(r.TargetReplyID); err != nil {
		return fmt.Errorf("wsmeta: session redirect target: %w", err)
	}
	if r.SourceReplyID == r.TargetReplyID {
		return fmt.Errorf("wsmeta: session redirect source and target must differ (%q)", r.SourceReplyID)
	}
	if strings.TrimSpace(r.Reason) == "" {
		r.Reason = SessionRedirectMove
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_redirects(source_reply_id, target_reply_id, retired_at, reason)
			VALUES(?, ?, ?, ?)
			ON CONFLICT(source_reply_id) DO UPDATE SET
				target_reply_id = excluded.target_reply_id,
				retired_at = excluded.retired_at,
				reason = excluded.reason`,
			r.SourceReplyID, r.TargetReplyID, r.RetiredAt, r.Reason)
		if err != nil || retry == nil {
			return err
		}
		return retry.insert(ctx, tx)
	})
}

// SessionRedirect answers sourceReplyID's tombstone by primary key; found is
// false when none is recorded. It is the cold path of a bounded in-memory
// redirect cache, so it reads exactly one row.
func (s *Store) SessionRedirect(ctx context.Context, sourceReplyID string) (SessionRedirect, bool, error) {
	if err := validReplyID(sourceReplyID); err != nil {
		return SessionRedirect{}, false, fmt.Errorf("wsmeta: session redirect source: %w", err)
	}
	var (
		out   SessionRedirect
		found bool
	)
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		found = false
		err := q.QueryRowContext(driverCtx(ctx), `SELECT source_reply_id, target_reply_id, retired_at, reason FROM session_redirects WHERE source_reply_id = ?`, sourceReplyID).
			Scan(&out.SourceReplyID, &out.TargetReplyID, &out.RetiredAt, &out.Reason)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return nil
	})
	if err != nil {
		return SessionRedirect{}, false, err
	}
	if !found {
		return SessionRedirect{}, false, nil
	}
	return out, true, nil
}

// sessionRedirectBatch bounds the bound parameters of one SessionRedirectsFor
// query, well under SQLite's host-parameter limit.
const sessionRedirectBatch = 500

// SessionRedirectsFor answers the tombstones recorded for any of
// sourceReplyIDs, keyed by source reply-id, using primary-key lookups in
// bounded batches. Invalid or duplicate ids are skipped. Unlike
// SessionRedirects it never reads tombstones of sessions the caller does not
// name, so its cost follows the caller's working set rather than the
// table's lifetime size.
func (s *Store) SessionRedirectsFor(ctx context.Context, sourceReplyIDs []string) (map[string]SessionRedirect, error) {
	ids := make([]string, 0, len(sourceReplyIDs))
	seen := make(map[string]struct{}, len(sourceReplyIDs))
	for _, id := range sourceReplyIDs {
		if validReplyID(id) != nil {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	out := map[string]SessionRedirect{}
	if len(ids) == 0 {
		return out, nil
	}
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		clear(out)
		for start := 0; start < len(ids); start += sessionRedirectBatch {
			batch := ids[start:min(start+sessionRedirectBatch, len(ids))]
			args := make([]any, len(batch))
			for i, id := range batch {
				args[i] = id
			}
			placeholders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
			rows, err := q.QueryContext(driverCtx(ctx), `SELECT source_reply_id, target_reply_id, retired_at, reason FROM session_redirects WHERE source_reply_id IN (`+placeholders+`)`, args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var r SessionRedirect
				if err := rows.Scan(&r.SourceReplyID, &r.TargetReplyID, &r.RetiredAt, &r.Reason); err != nil {
					rows.Close()
					return err
				}
				out[r.SourceReplyID] = r
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SessionRedirects returns every recorded Move redirect tombstone ordered by
// source_reply_id. It scans the whole table (one row per completed Move over
// the store's lifetime), so runtime paths use SessionRedirect or
// SessionRedirectsFor instead; this full listing serves inspection and tests.
func (s *Store) SessionRedirects(ctx context.Context) ([]SessionRedirect, error) {
	var out []SessionRedirect
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		rows, err := q.QueryContext(driverCtx(ctx), `SELECT source_reply_id, target_reply_id, retired_at, reason FROM session_redirects ORDER BY source_reply_id ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out = nil
		for rows.Next() {
			var r SessionRedirect
			if err := rows.Scan(&r.SourceReplyID, &r.TargetReplyID, &r.RetiredAt, &r.Reason); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteSessionRedirect atomically removes sourceReplyID's tombstone and
// any pending transfer obligation. It is intended only
// to roll back an aborted Move; normal session purge (DeleteSession) never
// removes redirect tombstones.
func (s *Store) DeleteSessionRedirect(ctx context.Context, sourceReplyID string) error {
	if err := validReplyID(sourceReplyID); err != nil {
		return fmt.Errorf("wsmeta: session redirect source: %w", err)
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM session_migration_retry WHERE src_reply_id = ?`, sourceReplyID); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM session_redirects WHERE source_reply_id = ?`, sourceReplyID)
		return err
	})
}
