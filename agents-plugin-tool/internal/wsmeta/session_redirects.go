package wsmeta

import (
	"context"
	"database/sql"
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
		return err
	})
}

// SessionRedirects returns every recorded Move redirect tombstone ordered by
// source_reply_id. The table holds one row per completed Move and is read once
// at runner startup.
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

// DeleteSessionRedirect removes sourceReplyID's tombstone. It is intended only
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
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM session_redirects WHERE source_reply_id = ?`, sourceReplyID)
		return err
	})
}
