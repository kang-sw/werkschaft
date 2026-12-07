package wsmeta

import (
	"context"
	"database/sql"
)

// MiniAssistantRecord is type 2 mutable metadata; transcript history stays in
// the hosted session ring. Empty MiniReplyID retains a choice before creation.
type MiniAssistantRecord struct {
	LeadReplyID      string
	MiniReplyID      string
	ExplicitHarness  string
	ExplicitProvider string
	ExplicitModel    string
	ExplicitEffort   string
	UpdatedAt        int64
}

// PutMiniAssistant changes only one lead's mapping and explicit selection.
func (s *Store) PutMiniAssistant(ctx context.Context, rec MiniAssistantRecord) error {
	if err := validReplyID(rec.LeadReplyID); err != nil {
		return err
	}
	if rec.MiniReplyID != "" {
		if err := validReplyID(rec.MiniReplyID); err != nil {
			return err
		}
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO mini_assistant_state
   (lead_reply_id, mini_reply_id, explicit_harness, explicit_provider, explicit_model, explicit_effort, updated_at)
   VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(lead_reply_id) DO UPDATE SET
   mini_reply_id = excluded.mini_reply_id, explicit_harness = excluded.explicit_harness,
   explicit_provider = excluded.explicit_provider, explicit_model = excluded.explicit_model,
   explicit_effort = excluded.explicit_effort, updated_at = excluded.updated_at`,
			rec.LeadReplyID, rec.MiniReplyID, rec.ExplicitHarness, rec.ExplicitProvider, rec.ExplicitModel, rec.ExplicitEffort, rec.UpdatedAt)
		return err
	})
}

// DeleteMiniAssistant forgets one lead without changing support state.
func (s *Store) DeleteMiniAssistant(ctx context.Context, leadReplyID string) error {
	if err := validReplyID(leadReplyID); err != nil {
		return err
	}
	return s.deleteMiniAssistant(ctx, "lead_reply_id", leadReplyID)
}

// DeleteMiniAssistantByMiniID removes the mapping of a pruned mini session.
func (s *Store) DeleteMiniAssistantByMiniID(ctx context.Context, miniReplyID string) error {
	if err := validReplyID(miniReplyID); err != nil {
		return err
	}
	return s.deleteMiniAssistant(ctx, "mini_reply_id", miniReplyID)
}

func (s *Store) deleteMiniAssistant(ctx context.Context, column, id string) error {
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM mini_assistant_state WHERE `+column+` = ?`, id)
		return err
	})
}

func loadMiniAssistants(ctx context.Context, q querier, snap *Snapshot) error {
	snap.MiniAssistants = map[string]MiniAssistantRecord{}
	return each(ctx, q, `SELECT lead_reply_id, mini_reply_id, explicit_harness, explicit_provider, explicit_model, explicit_effort, updated_at FROM mini_assistant_state`, func(r scanner) error {
		var rec MiniAssistantRecord
		if err := r.Scan(&rec.LeadReplyID, &rec.MiniReplyID, &rec.ExplicitHarness, &rec.ExplicitProvider, &rec.ExplicitModel, &rec.ExplicitEffort, &rec.UpdatedAt); err != nil {
			return err
		}
		snap.MiniAssistants[rec.LeadReplyID] = rec
		return nil
	})
}
