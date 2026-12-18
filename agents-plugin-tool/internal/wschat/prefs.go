package wschat

import (
	"context"
	"database/sql"
	"errors"
	"github.com/kang-sw/devenv/internal/wsext"
)

type HostPrefs struct {
	AgentReadOptIn        bool   `json:"agent_read_opt_in"`
	AllowApprovalMode     bool   `json:"allow_approval_mode"`
	LocalLastReadExtMsgID string `json:"local_last_read_ext_msg_id"`
	LocalLastReadTSMS     int64  `json:"local_last_read_ts_ms"`
	PinnedLocal           bool   `json:"pinned_local"`
}
type PrefsPatch struct {
	AgentReadOptIn    *bool `json:"agent_read_opt_in,omitempty"`
	AllowApprovalMode *bool `json:"allow_approval_mode,omitempty"`
	PinnedLocal       *bool `json:"pinned_local,omitempty"`
}

func (s *Service) Prefs(ctx context.Context, plugin string, target ConversationTarget) (HostPrefs, error) {
	var p HostPrefs
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p = HostPrefs{}
		err := tx.QueryRowContext(ctx, `SELECT agent_read_opt_in,allow_approval_mode,local_last_read_ext_msg_id,local_last_read_ts_ms,pinned_local FROM chat_conversation_host_prefs WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=?`, plugin, target.WorkspaceID, target.ConversationExtID).Scan(&p.AgentReadOptIn, &p.AllowApprovalMode, &p.LocalLastReadExtMsgID, &p.LocalLastReadTSMS, &p.PinnedLocal)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return p, err
}
func (s *Service) UpdatePrefs(ctx context.Context, plugin string, target ConversationTarget, p PrefsPatch) error {
	if err := wsext.ValidatePluginID(plugin); err != nil {
		return err
	}
	if err := validateTarget(target); err != nil {
		return err
	}
	err := s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_conversation_host_prefs(plugin_id,workspace_ext_id,conversation_ext_id,agent_read_opt_in,allow_approval_mode,pinned_local,updated_at_ms) VALUES(?,?,?,coalesce(?,0),coalesce(?,0),coalesce(?,0),?) ON CONFLICT(plugin_id,workspace_ext_id,conversation_ext_id) DO UPDATE SET agent_read_opt_in=coalesce(?,agent_read_opt_in),allow_approval_mode=coalesce(?,allow_approval_mode),pinned_local=coalesce(?,pinned_local),updated_at_ms=excluded.updated_at_ms`, plugin, target.WorkspaceID, target.ConversationExtID, p.AgentReadOptIn, p.AllowApprovalMode, p.PinnedLocal, s.opts.Now().UnixMilli(), p.AgentReadOptIn, p.AllowApprovalMode, p.PinnedLocal)
		return err
	})
	if err == nil {
		s.publish(plugin, "conversation.updated", target)
	}
	return err
}
