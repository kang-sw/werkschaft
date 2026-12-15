package wsmeta

import (
	"context"
	"database/sql"
	"fmt"
	"os"
)

// CheckCloneDestination checks cold and live ownership before staging, and
// again before installing the first file. A reply ID is not collision-free.
func (s *Store) CheckCloneDestination(ctx context.Context, id string) error {
	if err := validReplyID(id); err != nil {
		return err
	}
	return s.read(ctx, func(q querier) error {
		return checkCloneIdentity(ctx, q, id, true)
	})
}

func checkCloneIdentity(ctx context.Context, q querier, id string, checkExtras bool) error {
	var used bool
	err := q.QueryRowContext(driverCtx(ctx), `SELECT
 EXISTS(SELECT 1 FROM agent_records WHERE reply_id=?1) OR
 EXISTS(SELECT 1 FROM durable_agent_records WHERE reply_id=?1) OR
 EXISTS(SELECT 1 FROM session_redirects WHERE source_reply_id=?1) OR
 (?2 AND (EXISTS(SELECT 1 FROM permissions WHERE reply_id=?1) OR
 EXISTS(SELECT 1 FROM labels WHERE reply_id=?1) OR
 EXISTS(SELECT 1 FROM session_archive_catalog WHERE reply_id=?1)))`, id, checkExtras).Scan(&used)
	if err != nil {
		return err
	}
	if used {
		return fmt.Errorf("clone destination %s: %w", id, os.ErrExist)
	}
	return nil
}

// CreateCloneRecord publishes exactly one runnable authority. Unlike a
// normal record update, a collision in either table must never be replaced.
// Empty durableBackend selects the ordinary agent record store.
func (s *Store) CreateCloneRecord(ctx context.Context, id, durableBackend string, raw []byte) error {
	if err := validReplyID(id); err != nil {
		return err
	}
	if _, err := object(raw); err != nil {
		return err
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := checkCloneIdentity(ctx, tx, id, false); err != nil {
			return err
		}
		if durableBackend != "" {
			_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO durable_agent_records(reply_id,backend,record_json) VALUES(?,?,?)`, id, durableBackend, raw)
			return err
		}
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO agent_records(reply_id,session_gen,snapshot_json,next_delta) VALUES(?,'',?,1)`, id, raw)
		return err
	})
}
