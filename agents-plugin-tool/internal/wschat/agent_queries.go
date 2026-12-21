package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
)

type AuthorizedConversationQuery struct {
	AllowedPlugins []string
	PluginID       string
	WorkspaceID    string
	Kind           string
}

type AuthorizedConversationKey struct {
	PluginID          string
	WorkspaceID       string
	ConversationExtID string
}

type AuthorizedMessage struct {
	Message
	SenderDisplayName string `json:"sender_display_name,omitempty"`
}

type AuthorizedMessageQuery struct {
	AllowedPlugins    []string
	PluginID          string
	WorkspaceID       string
	ConversationExtID string
	ThreadRootID      string
	Cursor            string
	Limit             int
}

type AuthorizedMessagePage struct {
	Allowed    bool                `json:"allowed"`
	Messages   []AuthorizedMessage `json:"messages"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

type AuthorizedSearchHit struct {
	AuthorizedMessage
	Snippet string `json:"snippet"`
}

type AuthorizedSearchQuery struct {
	AllowedPlugins    []string
	PluginID          string
	WorkspaceID       string
	ConversationExtID string
	Query             string
	Limit             int
	Cursor            string
}

type AuthorizedSearchPage struct {
	Hits       []AuthorizedSearchHit `json:"hits"`
	NextCursor string                `json:"next_cursor,omitempty"`
}

const authorizedPrefsJoin = ` JOIN chat_conversation_host_prefs p ON p.plugin_id=r.plugin_id AND p.workspace_ext_id=r.workspace_ext_id AND p.conversation_ext_id=r.conversation_ext_id AND p.agent_read_opt_in=1`
const authorizedConversationVisible = `NOT EXISTS (SELECT 1 FROM chat_conversations c WHERE c.plugin_id=r.plugin_id AND c.workspace_ext_id=r.workspace_ext_id AND c.conversation_ext_id=r.conversation_ext_id AND c.tombstone=1)`
const authorizedMessageJoins = authorizedPrefsJoin + ` LEFT JOIN chat_users u ON u.plugin_id=r.plugin_id AND u.workspace_ext_id=r.workspace_ext_id AND u.ext_user_id=r.sender_ext_id AND u.tombstone=0`

// Normalize a copy so caller-owned session policy is never changed by a query.
// A specified plugin narrows the allowlist; it can never grant access itself.
func authorizedPlugins(allowed []string, plugin string) []string {
	result := []string{}
	for _, id := range allowed {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(result, id) {
			result = append(result, id)
		}
	}
	if plugin != "" {
		if !slices.Contains(result, plugin) {
			return nil
		}
		return []string{plugin}
	}
	return result
}

func authorizedScopeWhere(plugins []string, workspace, conversation string) (string, []any) {
	where := workspaceVisible + ` AND r.plugin_id IN (` + placeholders(len(plugins)) + `)`
	args := make([]any, 0, len(plugins)+2)
	for _, plugin := range plugins {
		args = append(args, plugin)
	}
	for _, filter := range []struct{ column, value string }{{"workspace_ext_id", workspace}, {"conversation_ext_id", conversation}} {
		if filter.value != "" {
			where += " AND r." + filter.column + "=?"
			args = append(args, filter.value)
		}
	}
	return where, args
}

func authorizedWhere(plugins []string, workspace, conversation string) (string, []any) {
	where, args := authorizedScopeWhere(plugins, workspace, conversation)
	return `r.tombstone=0 AND ` + where, args
}

// AuthorizedConversations enumerates every visible workspace when none is given.
func (s *Store) AuthorizedConversations(ctx context.Context, q AuthorizedConversationQuery) ([]Conversation, error) {
	result := []Conversation{}
	plugins := authorizedPlugins(q.AllowedPlugins, q.PluginID)
	if len(plugins) == 0 {
		return result, nil
	}
	where, args := authorizedWhere(plugins, q.WorkspaceID, "")
	where += ` AND r.is_archived=0`
	if q.Kind != "" {
		where += ` AND r.kind=?`
		args = append(args, q.Kind)
	}
	query := `SELECT r.*,p.agent_read_opt_in,p.allow_approval_mode,p.local_last_read_ext_msg_id,p.local_last_read_ts_ms,p.pinned_local FROM chat_conversations r` + authorizedPrefsJoin + ` WHERE ` + where + ` ORDER BY p.pinned_local DESC,r.is_pinned DESC,r.last_activity_ts_ms DESC,r.plugin_id,r.workspace_ext_id,r.conversation_ext_id`
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		result, err = readRows[Conversation](ctx, tx, query, args...)
		return err
	})
	return result, err
}

// AuthorizedConversationAllowed checks both access factors. Explicit tombstones
// hide children; prefs may arrive before conversation metadata, just as message
// rows may arrive before workspace metadata. Archived rows remain readable.
func (s *Store) AuthorizedConversationAllowed(ctx context.Context, allowedPlugins []string, pluginID, workspaceID, convID string) (bool, error) {
	plugins := authorizedPlugins(allowedPlugins, pluginID)
	if len(plugins) == 0 || pluginID == "" || workspaceID == "" || convID == "" {
		return false, nil
	}
	var allowed bool
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		allowed, err = authorizedConversationAllowedTx(ctx, tx, plugins, pluginID, workspaceID, convID)
		return err
	})
	return allowed, err
}

func authorizedConversationAllowedTx(ctx context.Context, tx *sql.Tx, plugins []string, pluginID, workspaceID, convID string) (bool, error) {
	where, args := authorizedScopeWhere(plugins, workspaceID, convID)
	where += ` AND r.agent_read_opt_in=1 AND ` + authorizedConversationVisible + ` AND r.plugin_id=?`
	args = append(args, pluginID)
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_conversation_host_prefs r WHERE `+where+`)`, args...).Scan(&allowed)
	return allowed, err
}

// AuthorizedConversationSet resolves a remote result's possible conversations in
// one snapshot. Only authorized keys are present, including archived rows.
func (s *Store) AuthorizedConversationSet(ctx context.Context, allowedPlugins []string, workspaceID, convID string) (map[AuthorizedConversationKey]bool, error) {
	result := map[AuthorizedConversationKey]bool{}
	plugins := authorizedPlugins(allowedPlugins, "")
	if len(plugins) == 0 {
		return result, nil
	}
	where, args := authorizedScopeWhere(plugins, workspaceID, convID)
	where += ` AND r.agent_read_opt_in=1 AND ` + authorizedConversationVisible
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result = map[AuthorizedConversationKey]bool{}
		rows, err := tx.QueryContext(ctx, `SELECT r.plugin_id,r.workspace_ext_id,r.conversation_ext_id FROM chat_conversation_host_prefs r WHERE `+where, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key AuthorizedConversationKey
			if err := rows.Scan(&key.PluginID, &key.WorkspaceID, &key.ConversationExtID); err != nil {
				return err
			}
			result[key] = true
		}
		return rows.Err()
	})
	return result, err
}

// A JSON array is opaque to callers, but its tuple members must all be strings;
// encoding/json otherwise silently accepts null as the zero string value.
func authorizedCursor(raw string, size int, label string) ([]string, error) {
	var values []any
	if err := json.Unmarshal([]byte(raw), &values); err != nil || len(values) != size {
		return nil, invalid("invalid " + label + " cursor")
	}
	result := make([]string, size)
	for i, value := range values {
		text, ok := value.(string)
		if !ok {
			return nil, invalid("invalid " + label + " cursor")
		}
		result[i] = text
	}
	return result, nil
}

// AuthorizedMessages checks access and reads the page in the same snapshot.
// Pages follow the timeline's chronological order; the cursor requests older
// messages using the oldest retained tuple, even when sort keys are tied.
func (s *Store) AuthorizedMessages(ctx context.Context, q AuthorizedMessageQuery) (AuthorizedMessagePage, error) {
	page := AuthorizedMessagePage{Messages: []AuthorizedMessage{}}
	plugins := authorizedPlugins(q.AllowedPlugins, q.PluginID)
	if len(plugins) == 0 || q.PluginID == "" || q.WorkspaceID == "" || q.ConversationExtID == "" {
		return page, nil
	}
	limit := queryLimit(q.Limit)
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		page = AuthorizedMessagePage{Messages: []AuthorizedMessage{}}
		var err error
		page.Allowed, err = authorizedConversationAllowedTx(ctx, tx, plugins, q.PluginID, q.WorkspaceID, q.ConversationExtID)
		if err != nil || !page.Allowed {
			return err
		}
		var cursor []string
		if q.Cursor != "" {
			cursor, err = authorizedCursor(q.Cursor, 2, "messages")
			if err != nil {
				return invalid("invalid cursor")
			}
		}
		where, args := authorizedWhere(plugins, q.WorkspaceID, q.ConversationExtID)
		where += ` AND ` + authorizedConversationVisible
		if q.ThreadRootID != "" {
			where += ` AND (r.thread_root_id=? OR r.ext_msg_id=?)`
			args = append(args, q.ThreadRootID, q.ThreadRootID)
		} else {
			where += ` AND (r.thread_root_id='' OR r.thread_broadcast=1)`
		}
		if len(cursor) > 0 {
			where += ` AND (r.sort_key,r.ext_msg_id)<(?,?)`
			for _, value := range cursor {
				args = append(args, value)
			}
		}
		args = append(args, limit+1)
		messages, err := readRows[AuthorizedMessage](ctx, tx, `SELECT r.*,COALESCE(u.display_name,'') AS sender_display_name FROM chat_messages r`+authorizedMessageJoins+` WHERE `+where+` ORDER BY r.sort_key DESC,r.ext_msg_id DESC LIMIT ?`, args...)
		if err != nil {
			return err
		}
		if len(messages) > limit {
			messages = messages[:limit]
			last := messages[len(messages)-1]
			cursor, _ := json.Marshal([]string{last.SortKey, last.ExtMsgID})
			page.NextCursor = string(cursor)
		}
		slices.Reverse(messages)
		page.Messages = messages
		return nil
	})
	return page, err
}

// authorizedLegacySearchQuery builds the ext-cache side of an authorized
// search. cursor is the parsed canonical five-tuple (nil for the first
// page); excludeDrafts additionally hides drafts-role mail folders (used
// on the federated path). The caller appends the LIMIT argument.
func authorizedLegacySearchQuery(q AuthorizedSearchQuery, plugins []string, terms string, cursor []string, excludeDrafts bool) (string, []any) {
	where, args := authorizedWhere(plugins, q.WorkspaceID, q.ConversationExtID)
	where += ` AND ` + authorizedConversationVisible + ` AND chat_messages_fts MATCH ? AND r.deleted_at_ms=0`
	args = append(args, terms)
	if excludeDrafts {
		where += " AND " + draftsFolderExclusion
	}
	if cursor != nil {
		where += ` AND (r.sort_key,r.ext_msg_id,r.plugin_id,r.workspace_ext_id,r.conversation_ext_id)<(?,?,?,?,?)`
		for _, value := range cursor {
			args = append(args, value)
		}
	}
	query := `SELECT r.*,COALESCE(u.display_name,'') AS sender_display_name FROM chat_messages r JOIN chat_messages_fts ON chat_messages_fts.rowid=r.rowid` + authorizedMessageJoins + ` WHERE ` + where + ` ORDER BY r.sort_key DESC,r.ext_msg_id DESC,r.plugin_id DESC,r.workspace_ext_id DESC,r.conversation_ext_id DESC LIMIT ?`
	return query, args
}

// AuthorizedSearch filters the full intersection before LIMIT or cursor
// computation, so private FTS matches cannot change visible pagination.
// With a mail archive attached it additionally federates retained archive
// rows under the same agent_read_opt_in grants (see mail_search.go).
func (s *Store) AuthorizedSearch(ctx context.Context, q AuthorizedSearchQuery) (AuthorizedSearchPage, error) {
	page := AuthorizedSearchPage{Hits: []AuthorizedSearchHit{}}
	plugins := authorizedPlugins(q.AllowedPlugins, q.PluginID)
	if len(plugins) == 0 {
		return page, nil
	}
	terms := ftsQuery(q.Query)
	if terms == "" {
		return page, nil
	}
	var cursor []string
	if q.Cursor != "" {
		var err error
		cursor, err = authorizedCursor(q.Cursor, 5, "search")
		if err != nil {
			return page, err
		}
	}
	limit := queryLimit(q.Limit)
	if s.mailArchive != nil {
		return s.authorizedSearchFederated(ctx, q, plugins, terms, cursor, limit)
	}
	query, args := authorizedLegacySearchQuery(q, plugins, terms, cursor, false)
	args = append(args, limit+1)
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		page = AuthorizedSearchPage{Hits: []AuthorizedSearchHit{}}
		messages, err := readRows[AuthorizedMessage](ctx, tx, query, args...)
		if err != nil {
			return err
		}
		if len(messages) > limit {
			messages = messages[:limit]
			last := messages[len(messages)-1]
			cursor, _ := json.Marshal([]string{last.SortKey, last.ExtMsgID, last.PluginID, last.WorkspaceExtID, last.ConversationExtID})
			page.NextCursor = string(cursor)
		}
		for _, message := range messages {
			page.Hits = append(page.Hits, AuthorizedSearchHit{AuthorizedMessage: message, Snippet: message.PlainFallback})
		}
		return nil
	})
	return page, err
}

// UserDisplayNames is a scoped bulk lookup for already-authorized remote
// results. Callers must authorize those conversations before returning names.
func (s *Store) UserDisplayNames(ctx context.Context, pluginID, workspaceID string, extUserIDs []string) (map[string]string, error) {
	result := map[string]string{}
	ids := []string{}
	for _, id := range extUserIDs {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if pluginID == "" || workspaceID == "" || len(ids) == 0 {
		return result, nil
	}
	args := []any{pluginID, workspaceID}
	for _, id := range ids {
		args = append(args, id)
	}
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result = map[string]string{}
		users, err := readRows[User](ctx, tx, `SELECT r.ext_user_id,r.display_name FROM chat_users r WHERE r.plugin_id=? AND r.workspace_ext_id=? AND r.tombstone=0 AND `+workspaceVisible+` AND r.ext_user_id IN (`+placeholders(len(ids))+`)`, args...)
		if err != nil {
			return err
		}
		for _, user := range users {
			result[user.ExtUserID] = user.DisplayName
		}
		return nil
	})
	return result, err
}
