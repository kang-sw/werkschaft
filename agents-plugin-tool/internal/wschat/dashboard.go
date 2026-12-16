package wschat

import (
	"context"
	"database/sql"

	"github.com/kang-sw/devenv/internal/wsext"
)

// RuntimeSnapshot returns only the supervisor's public, memory-held state.
func (s *Service) RuntimeSnapshot(plugin string) (wsext.PluginSnapshot, bool) {
	if s.runtime == nil {
		return wsext.PluginSnapshot{}, false
	}
	return s.runtime.Snapshot(plugin)
}

type DrawerView struct {
	Drawer
	PluginStatus       string `json:"plugin_status"`
	AuthState          string `json:"auth_state"`
	UnreadCount        int64  `json:"unread_count"`
	UnreadMentionCount int64  `json:"unread_mention_count"`
	WorkspaceRemoved   bool   `json:"workspace_removed"`
}

// DrawerView aggregates on the held cache handle, with domain affecting only
// the badge source. An unbound drawer spans every visible workspace.
func (s *Store) DrawerView(ctx context.Context, drawer Drawer) (DrawerView, error) {
	view := DrawerView{Drawer: drawer}
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		view.UnreadCount, view.UnreadMentionCount = 0, 0
		view.WorkspaceRemoved = false
		if drawer.WorkspaceExtID != "" {
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_workspaces WHERE plugin_id=? AND workspace_ext_id=? AND tombstone=1)`, drawer.PluginID, drawer.WorkspaceExtID).Scan(&view.WorkspaceRemoved); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT coalesce(sum(r.unread_count),0),coalesce(sum(r.unread_mention_count),0) FROM chat_conversations r WHERE r.plugin_id=? AND (?='' OR r.workspace_ext_id=?) AND r.tombstone=0 AND ((?='mail' AND r.kind='mail_folder') OR (?='chat' AND r.kind!='mail_folder')) AND `+workspaceVisible, drawer.PluginID, drawer.WorkspaceExtID, drawer.WorkspaceExtID, drawer.Domain, drawer.Domain).Scan(&view.UnreadCount, &view.UnreadMentionCount)
	})
	return view, err
}

// ComposeTarget deterministically chooses a visible, non-archived Sent folder,
// retaining the selected folder when no adapter-declared Sent folder exists.
func (s *Store) ComposeTarget(ctx context.Context, plugin string, selected ConversationTarget) (ConversationTarget, error) {
	target := selected
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		target = selected
		err := tx.QueryRowContext(ctx, `SELECT r.conversation_ext_id FROM chat_conversations r WHERE r.plugin_id=? AND r.workspace_ext_id=? AND r.kind='mail_folder' AND r.folder_role='sent' AND r.is_archived=0 AND r.tombstone=0 AND `+workspaceVisible+` ORDER BY r.conversation_ext_id LIMIT 1`, plugin, selected.WorkspaceID).Scan(&target.ConversationExtID)
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	})
	return target, err
}

// ValidateSend checks capability, fields and limits without creating a pending
// row or resolving attachment files. Send still performs canonical ownership
// resolution and validation immediately before the RPC.
func (s *Service) ValidateSend(ctx context.Context, plugin string, p SendParams) error {
	caps, limits, err := s.capabilities(ctx, plugin)
	if err != nil {
		return err
	}
	if err := validateSend(p, caps, limits); err != nil {
		return err
	}
	data, err := s.sendData(p)
	if err != nil {
		return err
	}
	data["ts_ms"] = int64(0)
	if err := NewProjector(nil, nil, nil).Validate("chat.message", map[string]string{"workspace_id": p.WorkspaceID, "conv_id": p.ConversationExtID, "ext_msg_id": "pending:preflight"}, data); err != nil {
		return invalid(err.Error())
	}
	return nil
}

// WorkspaceRemoved distinguishes missing metadata from an explicit removal.
func (s *Store) WorkspaceRemoved(ctx context.Context, plugin, workspace string) (bool, error) {
	var removed bool
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM chat_workspaces WHERE plugin_id=? AND workspace_ext_id=? AND tombstone=1)", plugin, workspace).Scan(&removed)
	})
	return removed, err
}
