package wschat

import (
	"context"
	"database/sql"
	"errors"
	"github.com/kang-sw/devenv/internal/wsext"
	"strings"
	"unicode/utf8"
)

func (s *Service) Edit(ctx context.Context, plugin string, p EditParams) (EditResult, error) {
	c, l, err := s.capabilities(ctx, plugin)
	if err != nil {
		return EditResult{}, err
	}
	if err = c.Require("edit"); err != nil {
		return EditResult{}, err
	}
	if err = validateMessageTarget(p.MessageTarget); err != nil {
		return EditResult{}, err
	}
	if strings.TrimSpace(p.TextMD) == "" {
		return EditResult{}, invalid("text_md is required")
	}
	if err = validateText(p.TextMD, l); err != nil {
		return EditResult{}, err
	}
	if len(p.Mentions) > 0 {
		if err = c.Require("mentions"); err != nil {
			return EditResult{}, err
		}
	}
	validation, err := rpcData(map[string]any{"mentions": p.Mentions})
	if err != nil {
		return EditResult{}, err
	}
	if !utf8.ValidString(p.TextMD) {
		return EditResult{}, invalid("text_md must be a UTF-8 string")
	}
	if err = validateMentions(validation["mentions"]); err != nil {
		return EditResult{}, invalid(err.Error())
	}
	var result EditResult
	if err = s.runtime.Call(ctx, plugin, MethodMsgEdit, p, &result); err != nil {
		return result, err
	}
	if result.ExtMsgID != p.ExtMsgID || result.EditedTsMs < 0 {
		return result, invalid("invalid msg/edit reply")
	}
	data, err := rpcData(map[string]any{"text_md": p.TextMD, "mentions": p.Mentions, "edited_ts_ms": result.EditedTsMs, "plain_fallback": ""})
	if err != nil {
		return result, err
	}
	return result, s.upsertLiveMessage(ctx, plugin, p.MessageTarget, data)
}
func (s *Service) Delete(ctx context.Context, plugin string, p MessageTarget) (DeleteResult, error) {
	c, _, err := s.capabilities(ctx, plugin)
	if err != nil {
		return DeleteResult{}, err
	}
	if err = c.Require("delete"); err != nil {
		return DeleteResult{}, err
	}
	if err = validateMessageTarget(p); err != nil {
		return DeleteResult{}, err
	}
	var result DeleteResult
	if err = s.runtime.Call(ctx, plugin, MethodMsgDelete, p, &result); err != nil {
		return result, err
	}
	if result.ExtMsgID != p.ExtMsgID || result.DeletedAtMs <= 0 {
		return result, invalid("invalid msg/delete reply")
	}
	return result, s.upsertLiveMessage(ctx, plugin, p, map[string]any{"deleted_at_ms": result.DeletedAtMs})
}
func (s *Service) React(ctx context.Context, plugin string, p ReactParams) (ReactResult, error) {
	c, l, err := s.capabilities(ctx, plugin)
	if err != nil {
		return ReactResult{}, err
	}
	if err = validateReact(p, c, l); err != nil {
		return ReactResult{}, err
	}
	var result ReactResult
	if err = s.runtime.Call(ctx, plugin, MethodMsgReact, p, &result); err != nil {
		return result, err
	}
	if result.ExtMsgID != p.ExtMsgID {
		return result, invalid("invalid msg/react reply")
	}
	data, err := rpcData(map[string]any{"reactions": result.Reactions})
	if err != nil {
		return result, err
	}
	return result, s.upsertLiveMessage(ctx, plugin, p.MessageTarget, data)
}

// MarkRead advances local state even when the adapter is offline or implements
// no remote method. Missing timestamps are resolved from committed cached messages.
// Equal timestamps retain the existing cursor deterministically.
func (s *Service) MarkRead(ctx context.Context, plugin string, p MarkReadParams) (MarkReadResult, error) {
	if err := wsext.ValidatePluginID(plugin); err != nil {
		return MarkReadResult{}, err
	}
	if err := validateTarget(p.ConversationTarget); err != nil {
		return MarkReadResult{}, err
	}
	if p.UpToExtMsgID == "" || p.UpToTsMs < 0 {
		return MarkReadResult{}, invalid("invalid read cursor")
	}
	var local MarkReadResult
	err := s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		cursorTS := p.UpToTsMs
		if cursorTS == 0 {
			err := tx.QueryRowContext(ctx, `SELECT ts_ms FROM chat_messages WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=? AND ext_msg_id=? AND tombstone=0 AND delivery_state='committed'`, plugin, p.WorkspaceID, p.ConversationExtID, p.UpToExtMsgID).Scan(&cursorTS)
			if errors.Is(err, sql.ErrNoRows) {
				return invalid("up_to_ts_ms required when the message is not cached")
			}
			if err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_conversation_host_prefs(plugin_id,workspace_ext_id,conversation_ext_id,local_last_read_ext_msg_id,local_last_read_ts_ms,updated_at_ms) VALUES(?,?,?,?,?,?) ON CONFLICT(plugin_id,workspace_ext_id,conversation_ext_id) DO UPDATE SET local_last_read_ext_msg_id=excluded.local_last_read_ext_msg_id,local_last_read_ts_ms=excluded.local_last_read_ts_ms,updated_at_ms=excluded.updated_at_ms WHERE excluded.local_last_read_ts_ms>chat_conversation_host_prefs.local_last_read_ts_ms`, plugin, p.WorkspaceID, p.ConversationExtID, p.UpToExtMsgID, cursorTS, s.opts.Now().UnixMilli())
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT local_last_read_ext_msg_id,local_last_read_ts_ms FROM chat_conversation_host_prefs WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=?`, plugin, p.WorkspaceID, p.ConversationExtID).Scan(&local.LastReadExtMsgID, &local.LastReadTsMs)
	})
	if err != nil {
		return local, err
	}
	s.publish(plugin, "conversation.updated", p.ConversationTarget)
	if s.runtime == nil {
		return local, nil
	}
	// Send the monotonic local cursor rather than a stale caller's cursor.
	p.UpToExtMsgID = local.LastReadExtMsgID
	p.UpToTsMs = local.LastReadTsMs
	var remote MarkReadResult
	if err = s.runtime.Call(ctx, plugin, MethodMsgMarkRead, p, &remote); err != nil {
		return local, nil
	}
	if remote.LastReadTsMs < 0 || remote.UnreadCount < 0 || remote.UnreadMentionCount < 0 {
		return local, invalid("invalid msg/mark_read reply")
	}
	key := map[string]any{"workspace_id": p.WorkspaceID, "conv_id": p.ConversationExtID}
	existing, ok, err := s.cache.GetRecord(ctx, plugin, "chat.conversation", key)
	if err != nil {
		return local, err
	}
	if !ok || existing.Tombstone {
		return local, nil
	}
	data, err := rpcData(remote)
	if err != nil {
		return local, err
	}
	err = s.upsert(ctx, plugin, record("chat.conversation", key, data))
	local.UnreadCount = remote.UnreadCount
	local.UnreadMentionCount = remote.UnreadMentionCount
	return local, err
}

func (s *Service) SyncNow(ctx context.Context, plugin string, p wsext.SyncNowParams) error {
	if _, _, err := s.capabilities(ctx, plugin); err != nil {
		return err
	}
	if p.ConversationExtID != "" && p.WorkspaceID == "" {
		return invalid("workspace_id required with conversation_ext_id")
	}
	return s.runtime.SyncNow(ctx, plugin, p.ConversationExtID, p.WorkspaceID)
}
func (s *Service) HistoryFetch(ctx context.Context, plugin string, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
	c, _, err := s.capabilities(ctx, plugin)
	if err != nil {
		return wsext.HistoryFetchResult{}, err
	}
	if err = c.Require("sync_backfill"); err != nil {
		return wsext.HistoryFetchResult{}, err
	}
	if p.WorkspaceID == "" || p.ConversationExtID == "" {
		return wsext.HistoryFetchResult{}, invalid("workspace_id and conversation_ext_id are required")
	}
	if p.Direction == "" {
		p.Direction = "older"
	}
	if p.Direction != "older" && p.Direction != "newer" {
		return wsext.HistoryFetchResult{}, invalid("invalid history direction")
	}
	p.Limit = clampLimit(p.Limit, 50, 200)
	return s.runtime.HistoryFetch(ctx, plugin, p)
}
func (s *Service) BlobFetch(ctx context.Context, plugin, ref, purpose string) (wsext.BlobFetchResult, error) {
	if s.runtime == nil {
		return wsext.BlobFetchResult{}, errors.New("chat adapter unavailable")
	}
	return s.runtime.BlobFetch(ctx, plugin, ref, purpose)
}

// Remote mutations can succeed without a cached base. Only merge into a live
// source record, atomically with the upsert, to avoid inventing a timestamp or
// resurrecting a tombstone while recording the successful remote result.
func (s *Service) upsertLiveMessage(ctx context.Context, plugin string, target MessageTarget, data map[string]any) error {
	result, err := s.cache.UpsertIf(ctx, plugin, wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: []wsext.CacheUpsertRecord{record("chat.message", targetKey(target), data)}}, func(ctx context.Context, tx *sql.Tx) (bool, error) {
		var live bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ext_records WHERE plugin_id=? AND record_type='chat.message' AND tombstone=0 AND json_extract(key_json,'$.workspace_id')=? AND json_extract(key_json,'$.conv_id')=? AND json_extract(key_json,'$.ext_msg_id')=?)`, plugin, target.WorkspaceID, target.ConversationExtID, target.ExtMsgID).Scan(&live)
		return live, err
	})
	if err == nil && len(result.Rejected) > 0 {
		return invalid(result.Rejected[0].Message)
	}
	return err
}
