package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// SessionMigrationRetry keeps a retired source's mail recoverable after
// session purge. A matching mailbox receipt suppresses replay of ClaimedMail
// but still allows a sweep of late source queues.
type SessionMigrationRetry struct {
	OpID          string
	SourceReplyID string
	TargetReplyID string
	ClaimedMail   []string
	CreatedAt     int64 // unix ms
}

// BeginSessionMigration commits the tombstone and its replay payload in
// one transaction. A second attempt cannot replace outstanding claims.
func (s *Store) BeginSessionMigration(ctx context.Context, retry SessionMigrationRetry) error {
	return s.beginSessionMigration(ctx, retry, false)
}

func (s *Store) beginSessionMigration(ctx context.Context, retry SessionMigrationRetry, releaseClaims bool) error {
	if retry.OpID == "" {
		return errors.New("wsmeta: missing migration operation ID")
	}
	return s.putSessionRedirect(ctx, SessionRedirect{
		SourceReplyID: retry.SourceReplyID,
		TargetReplyID: retry.TargetReplyID,
		RetiredAt:     retry.CreatedAt,
		Reason:        SessionRedirectMove,
	}, func(tx *sql.Tx) error {
		if err := retry.insert(ctx, tx); err != nil {
			return err
		}
		if releaseClaims {
			return retry.swapSourceMail(ctx, tx, retry.ClaimedMail, nil)
		}
		return nil
	})
}

func (r SessionMigrationRetry) insert(ctx context.Context, tx *sql.Tx) error {
	body, err := json.Marshal(r.ClaimedMail)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(driverCtx(ctx), `INSERT INTO session_migration_retry
		(op_id, src_reply_id, dst_reply_id, claimed_mail_json, created_at) VALUES (?, ?, ?, ?, ?)`,
		r.OpID, r.SourceReplyID, r.TargetReplyID, body, r.CreatedAt)
	return err
}

// SessionMigrationRetries reads only unfinished Moves, independently of
// which agent records survived retention or were loaded at startup.
func (s *Store) SessionMigrationRetries(ctx context.Context) ([]SessionMigrationRetry, error) {
	var out []SessionMigrationRetry
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		out = nil
		return each(ctx, q, `SELECT op_id, src_reply_id, dst_reply_id, claimed_mail_json, created_at
			FROM session_migration_retry ORDER BY created_at, op_id`, func(row scanner) error {
			var r SessionMigrationRetry
			var body []byte
			if err := row.Scan(&r.OpID, &r.SourceReplyID, &r.TargetReplyID, &body, &r.CreatedAt); err != nil {
				return err
			}
			if err := json.Unmarshal(body, &r.ClaimedMail); err != nil {
				return err
			}
			out = append(out, r)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CompleteSessionMigration removes the retry after transfer and source
// settlement. Its durable commit also flushes preceding record changes
// before the mailbox can release its receipt. The tombstone is permanent.
func (s *Store) CompleteSessionMigration(ctx context.Context, opID string) error {
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM session_migration_retry WHERE op_id = ?`, opID)
		return err
	})
}
