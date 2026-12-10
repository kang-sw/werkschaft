package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// DurableAgentRecord holds the authoritative state of a log-backed session.
// Its common history projection is stored independently.
type DurableAgentRecord struct {
	ReplyID string
	Backend string
	JSON    json.RawMessage
}

// PutDurableAgentRecord commits the private snapshot that an admission or
// settlement may depend on. Legacy import does not own these records.
func (s *Store) PutDurableAgentRecord(ctx context.Context, rec DurableAgentRecord) error {
	if err := validReplyID(rec.ReplyID); err != nil {
		return err
	}
	if rec.Backend == "" {
		return errors.New("wsmeta: durable agent record needs a backend")
	}
	if _, err := object(rec.JSON); err != nil {
		return fmt.Errorf("wsmeta: durable agent record for %s: %w", rec.ReplyID, err)
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO durable_agent_records(reply_id, backend, record_json)
			VALUES (?, ?, ?) ON CONFLICT(reply_id) DO UPDATE SET
			backend = excluded.backend, record_json = excluded.record_json
			WHERE backend != excluded.backend OR record_json != excluded.record_json`,
			rec.ReplyID, rec.Backend, []byte(rec.JSON))
		return err
	})
}

// DurableAgentRecords reads the private records once at daemon startup.
func (s *Store) DurableAgentRecords(ctx context.Context) ([]DurableAgentRecord, error) {
	var records []DurableAgentRecord
	err := s.read(ctx, func(q querier) error {
		rows, err := q.QueryContext(driverCtx(ctx), `SELECT reply_id, backend, record_json FROM durable_agent_records ORDER BY reply_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		records = nil
		for rows.Next() {
			var rec DurableAgentRecord
			if err := rows.Scan(&rec.ReplyID, &rec.Backend, &rec.JSON); err != nil {
				return err
			}
			records = append(records, rec)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

// DurableAgentRecord reads one private record without scanning session history.
func (s *Store) DurableAgentRecord(ctx context.Context, replyID string) (DurableAgentRecord, bool, error) {
	var rec DurableAgentRecord
	found := false
	err := s.read(ctx, func(q querier) error {
		rec = DurableAgentRecord{}
		found = false
		err := q.QueryRowContext(driverCtx(ctx), `SELECT reply_id, backend, record_json FROM durable_agent_records WHERE reply_id = ?`, replyID).Scan(&rec.ReplyID, &rec.Backend, &rec.JSON)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err
	})
	if err != nil {
		return DurableAgentRecord{}, false, err
	}
	return rec, found, nil
}

// AgentRecordTransfer moves one conversation's runnable authority between the
// private durable table and the common record table.
type AgentRecordTransfer struct {
	ReplyID string
	// Common is the agent_records snapshot to write: the runnable record
	// when Durable is nil, otherwise the handed-off history projection an
	// older reader lists without restoring a process.
	Common json.RawMessage
	// Durable, when set, becomes the runnable private record. When nil, any
	// private row for ReplyID is deleted so startup cannot prefer it over
	// Common.
	Durable *DurableAgentRecord
}

// TransferAgentRecord commits a cross-table authority move in one durable
// transaction, so no crash boundary leaves two runnable rows for one
// reply-id. Common replaces the whole snapshot and drops its deltas, as
// PutRecord does; holder cursors survive only for the holder Common names,
// because an earlier holder's sequence never carries over to another ring.
func (s *Store) TransferAgentRecord(ctx context.Context, t AgentRecordTransfer) error {
	if err := validReplyID(t.ReplyID); err != nil {
		return err
	}
	if _, err := object(t.Common); err != nil {
		return fmt.Errorf("wsmeta: record for %s: %w", t.ReplyID, err)
	}
	holder, err := recordHolder(t.Common, nil)
	if err != nil {
		return fmt.Errorf("wsmeta: record for %s: %w", t.ReplyID, err)
	}
	if d := t.Durable; d != nil {
		if d.ReplyID != t.ReplyID {
			return fmt.Errorf("wsmeta: durable agent record %q does not match transfer %q", d.ReplyID, t.ReplyID)
		}
		if d.Backend == "" {
			return errors.New("wsmeta: durable agent record needs a backend")
		}
		if _, err := object(d.JSON); err != nil {
			return fmt.Errorf("wsmeta: durable agent record for %s: %w", d.ReplyID, err)
		}
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES(?, '', ?, 1)
			ON CONFLICT(reply_id) DO UPDATE SET session_gen = excluded.session_gen, snapshot_json = excluded.snapshot_json, next_delta = 1`, t.ReplyID, []byte(t.Common)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM agent_record_deltas WHERE reply_id = ?`, t.ReplyID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM agent_holder_cursors WHERE reply_id = ? AND holder_id != ?`, t.ReplyID, holder); err != nil {
			return err
		}
		if d := t.Durable; d != nil {
			_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO durable_agent_records(reply_id, backend, record_json)
				VALUES (?, ?, ?) ON CONFLICT(reply_id) DO UPDATE SET
				backend = excluded.backend, record_json = excluded.record_json`,
				d.ReplyID, d.Backend, []byte(d.JSON))
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM durable_agent_records WHERE reply_id = ?`, t.ReplyID)
		return err
	})
}

// DeleteDurableAgentRecord removes one private record when its conversation
// is pruned. Settled sessions keep their record until then.
func (s *Store) DeleteDurableAgentRecord(ctx context.Context, replyID string) error {
	if err := validReplyID(replyID); err != nil {
		return err
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM durable_agent_records WHERE reply_id = ?`, replyID)
		return err
	})
}
