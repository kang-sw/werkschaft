package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Store routes every query through the cache's one held connection. When a
// mail archive is attached (NewStoreWithMailArchive), mail search also
// federates the dedicated archive store; see mail_search.go.
type Store struct {
	cache       *wsext.CacheStore
	mailArchive *wsmailarchive.Store
}

func NewStore(cache *wsext.CacheStore) *Store { return &Store{cache: cache} }

// NewStoreWithMailArchive is NewStore plus optional mail-archive
// federation for Search/AuthorizedSearch. A nil archive keeps the exact
// legacy-only behaviour of NewStore.
func NewStoreWithMailArchive(cache *wsext.CacheStore, archive *wsmailarchive.Store) *Store {
	return &Store{cache: cache, mailArchive: archive}
}

// Children may arrive before workspace metadata. Only an explicit tombstone
// hides them, so an absent workspace is deliberately different from a removal.
const workspaceVisible = `NOT EXISTS (SELECT 1 FROM chat_workspaces w WHERE w.plugin_id=r.plugin_id AND w.workspace_ext_id=r.workspace_ext_id AND w.tombstone=1)`

type ConversationQuery struct {
	PluginID        string
	WorkspaceID     string
	Kind            string
	IncludeArchived bool
}
type MessageQuery struct {
	PluginID          string
	WorkspaceID       string
	ConversationExtID string
	ThreadRootID      string
	BeforeSortKey     string
	BeforeExtMsgID    string
	AfterSortKey      string
	AfterExtMsgID     string
	Limit             int
}
type MessagePage struct {
	Messages              []Message `json:"messages"`
	HasMoreOlder          bool      `json:"has_more_older"`
	LocalLastReadExtMsgID string    `json:"local_last_read_ext_msg_id"`
	LocalLastReadTSMS     int64     `json:"local_last_read_ts_ms"`
}
type UserQuery struct {
	Cursor       string
	PluginID     string
	WorkspaceID  string
	Query        string
	IDs          []string
	Department   string
	OrgNodeExtID string
	Limit        int
}
type OrgTreeView struct {
	Nodes        []OrgNode `json:"nodes"`
	Users        []User    `json:"users"`
	FallbackMode string    `json:"fallback_mode"`
}
type SearchQuery struct {
	PluginID          string
	WorkspaceID       string
	ConversationExtID string
	Domain            string
	Query             string
	Limit             int
	Cursor            string
}
type SearchHit struct {
	Message
	Snippet string `json:"snippet"`
}
type SearchPage struct {
	Hits            []SearchHit `json:"hits"`
	NextCursor      string      `json:"next_cursor,omitempty"`
	RemoteSupported bool        `json:"remote_supported"`
}

func queryLimit(n int) int {
	if n <= 0 {
		return 50
	}
	return min(n, 200)
}

func (s *Store) Workspaces(ctx context.Context, pluginID string) ([]Workspace, error) {
	var result []Workspace
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		result, err = readRows[Workspace](ctx, tx, `SELECT r.* FROM chat_workspaces r WHERE r.plugin_id=? AND r.tombstone=0 ORDER BY r.display_name,r.workspace_ext_id`, pluginID)
		return err
	})
	return result, err
}
func (s *Store) Conversations(ctx context.Context, q ConversationQuery) ([]Conversation, error) {
	where := `r.plugin_id=? AND r.workspace_ext_id=? AND r.tombstone=0 AND ` + workspaceVisible
	args := []any{q.PluginID, q.WorkspaceID}
	if !q.IncludeArchived {
		where += " AND r.is_archived=0"
	}
	if q.Kind != "" {
		where += " AND r.kind=?"
		args = append(args, q.Kind)
	}
	query := `SELECT r.*,COALESCE(m.plain_fallback,'') AS preview_plain,COALESCE(m.text_md,'') AS preview_md,COALESCE(m.ts_ms,0) AS last_message_ts_ms,COALESCE(u.display_name,'') AS last_message_sender_name,COALESCE(p.agent_read_opt_in,0) AS agent_read_opt_in,COALESCE(p.allow_approval_mode,0) AS allow_approval_mode,COALESCE(p.local_last_read_ext_msg_id,'') AS local_last_read_ext_msg_id,COALESCE(p.local_last_read_ts_ms,0) AS local_last_read_ts_ms,COALESCE(p.pinned_local,0) AS pinned_local FROM chat_conversations r LEFT JOIN chat_conversation_host_prefs p ON p.plugin_id=r.plugin_id AND p.workspace_ext_id=r.workspace_ext_id AND p.conversation_ext_id=r.conversation_ext_id LEFT JOIN chat_messages m ON m.rowid=(SELECT latest.rowid FROM chat_messages latest WHERE latest.plugin_id=r.plugin_id AND latest.workspace_ext_id=r.workspace_ext_id AND latest.conversation_ext_id=r.conversation_ext_id AND latest.tombstone=0 AND latest.deleted_at_ms=0 AND (latest.thread_root_id='' OR latest.thread_broadcast=1) ORDER BY latest.sort_key DESC,latest.ext_msg_id DESC LIMIT 1) LEFT JOIN chat_users u ON u.plugin_id=m.plugin_id AND u.workspace_ext_id=m.workspace_ext_id AND u.ext_user_id=m.sender_ext_id AND u.tombstone=0 WHERE ` + where + ` ORDER BY pinned_local DESC,r.is_pinned DESC,r.last_activity_ts_ms DESC,r.conversation_ext_id`
	var result []Conversation
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		rows, err := readRows[struct {
			Conversation
			Plain    string `json:"preview_plain"`
			Markdown string `json:"preview_md"`
		}](ctx, tx, query, args...)
		result = []Conversation{}
		for _, row := range rows {
			text := strings.TrimSpace(row.Plain)
			if text == "" {
				text = strings.TrimSpace(row.Markdown)
			}
			row.LastMessagePreview = messagePreview(text)
			result = append(result, row.Conversation)
		}
		return err
	})
	return result, err
}
func (s *Store) Messages(ctx context.Context, q MessageQuery) (MessagePage, error) {
	result := MessagePage{Messages: []Message{}}
	if q.BeforeSortKey != "" && q.AfterSortKey != "" {
		return result, fmt.Errorf("before_sort_key and after_sort_key are mutually exclusive")
	}
	where := `r.plugin_id=? AND r.workspace_ext_id=? AND r.conversation_ext_id=? AND r.tombstone=0 AND ` + workspaceVisible
	args := []any{q.PluginID, q.WorkspaceID, q.ConversationExtID}
	if q.ThreadRootID != "" {
		where += " AND (r.thread_root_id=? OR r.ext_msg_id=?)"
		args = append(args, q.ThreadRootID, q.ThreadRootID)
	} else {
		where += " AND (r.thread_root_id='' OR r.thread_broadcast=1)"
	}
	if q.BeforeSortKey != "" {
		if q.BeforeExtMsgID != "" {
			where += " AND (r.sort_key,r.ext_msg_id)<(?,?)"
			args = append(args, q.BeforeSortKey, q.BeforeExtMsgID)
		} else {
			where += " AND r.sort_key<?"
			args = append(args, q.BeforeSortKey)
		}
	}
	if q.AfterSortKey != "" {
		if q.AfterExtMsgID != "" {
			where += " AND (r.sort_key,r.ext_msg_id)>(?,?)"
			args = append(args, q.AfterSortKey, q.AfterExtMsgID)
		} else {
			where += " AND r.sort_key>?"
			args = append(args, q.AfterSortKey)
		}
	}
	order := " DESC"
	if q.AfterSortKey != "" {
		order = " ASC"
	}
	limit := queryLimit(q.Limit)
	args = append(args, limit+1)
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result = MessagePage{Messages: []Message{}}
		messages, err := readRows[Message](ctx, tx, "SELECT r.*,COALESCE(u.display_name,'') AS sender_display_name,COALESCE(u.avatar_blob_id,'') AS sender_avatar_blob_id,COALESCE(u.avatar_ext_ref,'') AS sender_avatar_ext_ref,COALESCE(u.is_self,0) AS sender_is_self FROM chat_messages r LEFT JOIN chat_users u ON u.plugin_id=r.plugin_id AND u.workspace_ext_id=r.workspace_ext_id AND u.ext_user_id=r.sender_ext_id AND u.tombstone=0 WHERE "+where+" ORDER BY r.sort_key"+order+",r.ext_msg_id"+order+" LIMIT ?", args...)
		if err != nil {
			return err
		}
		if len(messages) > limit {
			if q.AfterSortKey == "" {
				result.HasMoreOlder = true
			}
			messages = messages[:limit]
		}
		if order == " DESC" {
			slices.Reverse(messages)
		}
		result.Messages = messages
		err = tx.QueryRowContext(ctx, `SELECT p.local_last_read_ext_msg_id,p.local_last_read_ts_ms FROM chat_conversation_host_prefs p WHERE p.plugin_id=? AND p.workspace_ext_id=? AND p.conversation_ext_id=? AND NOT EXISTS (SELECT 1 FROM chat_workspaces w WHERE w.plugin_id=p.plugin_id AND w.workspace_ext_id=p.workspace_ext_id AND w.tombstone=1)`, q.PluginID, q.WorkspaceID, q.ConversationExtID).Scan(&result.LocalLastReadExtMsgID, &result.LocalLastReadTSMS)
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	})
	return result, err
}
func (s *Store) Message(ctx context.Context, plugin, workspace, conversation, id string) (Message, bool, error) {
	return s.findMessage(ctx, plugin, workspace, conversation, "ext_msg_id", id)
}
func (s *Store) CommittedMessage(ctx context.Context, plugin, workspace, conversation, clientID string) (Message, bool, error) {
	if clientID == "" {
		return Message{}, false, nil
	}
	return s.findMessage(ctx, plugin, workspace, conversation, "client_msg_id", clientID)
}
func (s *Store) findMessage(ctx context.Context, plugin, workspace, conversation, field, value string) (Message, bool, error) {
	var result []Message
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		condition := ""
		if field == "client_msg_id" {
			condition = " AND r.delivery_state='committed'"
		}
		var err error
		result, err = readRows[Message](ctx, tx, "SELECT r.* FROM chat_messages r WHERE r.plugin_id=? AND r.workspace_ext_id=? AND r.conversation_ext_id=? AND r."+field+"=? AND r.tombstone=0 AND "+workspaceVisible+condition+" ORDER BY r.sort_key,r.ext_msg_id LIMIT 1", plugin, workspace, conversation, value)
		return err
	})
	if err != nil || len(result) == 0 {
		return Message{}, false, err
	}
	return result[0], true, nil
}
func (s *Store) Users(ctx context.Context, q UserQuery) ([]User, error) {
	var result []User
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		result, err = usersTx(ctx, tx, q)
		return err
	})
	return result, err
}
func usersTx(ctx context.Context, tx *sql.Tx, q UserQuery) ([]User, error) {
	where := `r.plugin_id=? AND r.workspace_ext_id=? AND r.tombstone=0 AND ` + workspaceVisible
	args := []any{q.PluginID, q.WorkspaceID}
	if q.Query != "" {
		where += ` AND (instr(lower(r.display_name),lower(?))>0 OR instr(lower(r.handle),lower(?))>0 OR instr(lower(r.email),lower(?))>0)`
		args = append(args, q.Query, q.Query, q.Query)
	}
	if q.Department != "" {
		where += " AND r.department=?"
		args = append(args, q.Department)
	}
	if q.OrgNodeExtID != "" {
		where += " AND r.org_node_ext_id=?"
		args = append(args, q.OrgNodeExtID)
	}
	if len(q.IDs) > 0 {
		where += " AND r.ext_user_id IN (" + placeholders(len(q.IDs)) + ")"
		for _, id := range q.IDs {
			args = append(args, id)
		}
	}
	if q.Cursor != "" {
		var cursor []string
		if err := json.Unmarshal([]byte(q.Cursor), &cursor); err != nil || len(cursor) != 3 {
			return nil, invalid("invalid users cursor")
		}
		where += " AND (r.department,r.display_name,r.ext_user_id)>(?,?,?)"
		for _, value := range cursor {
			args = append(args, value)
		}
	}
	query := "SELECT r.* FROM chat_users r WHERE " + where + " ORDER BY r.department,r.display_name,r.ext_user_id"
	if q.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, queryLimit(q.Limit))
	}
	return readRows[User](ctx, tx, query, args...)
}
func (s *Store) OrgTree(ctx context.Context, pluginID, workspaceID string, native bool) (OrgTreeView, error) {
	view := OrgTreeView{Nodes: []OrgNode{}, Users: []User{}, FallbackMode: "native"}
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		view.Nodes = []OrgNode{}
		view.Users, err = usersTx(ctx, tx, UserQuery{PluginID: pluginID, WorkspaceID: workspaceID})
		if err != nil {
			return err
		}
		if native {
			view.Nodes, err = readRows[OrgNode](ctx, tx, `SELECT r.* FROM chat_org_nodes r WHERE r.plugin_id=? AND r.workspace_ext_id=? AND r.tombstone=0 AND `+workspaceVisible+` ORDER BY r.parent_org_node_ext_id,r.sort_order,r.display_name,r.org_node_ext_id`, pluginID, workspaceID)
			return err
		}
		view.FallbackMode = "department_group"
		groups := map[string]int{}
		for i := range view.Users {
			user := &view.Users[i]
			department := user.Department
			index, ok := groups[department]
			if !ok {
				index = len(view.Nodes)
				groups[department] = index
				view.Nodes = append(view.Nodes, OrgNode{RecordIdentity: RecordIdentity{PluginID: pluginID, WorkspaceExtID: workspaceID}, OrgNodeExtID: "department:" + department, DisplayName: department, SortOrder: int64(index)})
			}
			view.Nodes[index].MemberCount++
			user.OrgNodeExtID = view.Nodes[index].OrgNodeExtID
		}
		return nil
	})
	return view, err
}

// legacySearchQuery builds the ext-cache side of a search over live
// chat_messages rows. cursor is the parsed canonical five-tuple (nil for
// the first page); excludeDrafts additionally hides drafts-role mail
// folders (used on the federated path, where the archive side applies
// the same rule). The caller appends the LIMIT argument.
func legacySearchQuery(q SearchQuery, terms string, cursor []string, excludeDrafts bool) (string, []any) {
	query := `SELECT r.* FROM chat_messages r JOIN chat_messages_fts ON chat_messages_fts.rowid=r.rowid WHERE chat_messages_fts MATCH ? AND r.tombstone=0 AND r.deleted_at_ms=0 AND ` + workspaceVisible
	args := []any{terms}
	for _, filter := range []struct{ column, value string }{{"plugin_id", q.PluginID}, {"workspace_ext_id", q.WorkspaceID}, {"conversation_ext_id", q.ConversationExtID}} {
		if filter.value != "" {
			query += " AND r." + filter.column + "=?"
			args = append(args, filter.value)
		}
	}
	if q.Domain != "" {
		exists := `EXISTS (SELECT 1 FROM chat_conversations c WHERE c.plugin_id=r.plugin_id AND c.workspace_ext_id=r.workspace_ext_id AND c.conversation_ext_id=r.conversation_ext_id AND c.kind='mail_folder')`
		if q.Domain == "chat" {
			exists = "NOT " + exists
		}
		query += " AND " + exists
	}
	if excludeDrafts {
		query += " AND " + draftsFolderExclusion
	}
	// A cursor includes every ordering component, so ties across plugins and
	// conversations cannot lose or repeat hits.
	if cursor != nil {
		query += " AND (r.sort_key,r.ext_msg_id,r.plugin_id,r.workspace_ext_id,r.conversation_ext_id)<(?,?,?,?,?)"
		for _, value := range cursor {
			args = append(args, value)
		}
	}
	query += " ORDER BY r.sort_key DESC,r.ext_msg_id DESC,r.plugin_id DESC,r.workspace_ext_id DESC,r.conversation_ext_id DESC LIMIT ?"
	return query, args
}

func (s *Store) Search(ctx context.Context, q SearchQuery) (SearchPage, error) {
	page := SearchPage{Hits: []SearchHit{}}
	if q.Domain != "" && !oneOf(q.Domain, "chat", "mail") {
		return page, invalid("invalid search domain")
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
	if s.mailArchive != nil && q.Domain != "chat" {
		return s.searchFederated(ctx, q, terms, cursor, limit)
	}
	query, args := legacySearchQuery(q, terms, cursor, false)
	args = append(args, limit+1)
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		page.Hits = []SearchHit{}
		page.NextCursor = ""
		messages, err := readRows[Message](ctx, tx, query, args...)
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
			page.Hits = append(page.Hits, SearchHit{Message: message, Snippet: message.PlainFallback})
		}
		return nil
	})
	return page, err
}

// readRows maps normalized SQL columns to the public JSON model, decoding
// structured fields rather than leaking their *_json storage representation.
func readRows[T any](ctx context.Context, tx *sql.Tx, query string, args ...any) ([]T, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := []T{}
	for rows.Next() {
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		obj := make(map[string]any, len(columns))
		for i, column := range columns {
			value := values[i]
			if bytes, ok := value.([]byte); ok {
				value = string(bytes)
			}
			if oneOf(column, "sender_is_self", "tombstone", "is_archived", "is_muted", "is_pinned", "thread_broadcast", "is_bot", "is_self", "agent_read_opt_in", "allow_approval_mode", "pinned_local") {
				number, _ := value.(int64)
				value = number != 0
			}
			if oneOf(column, "reply_preview_json", "mentions_json", "reactions_json", "attachments_json", "read_receipt_json", "mail_meta_json") {
				raw, _ := value.(string)
				column = strings.TrimSuffix(column, "_json")
				if raw == "" {
					value = nil
				} else {
					var parsed json.RawMessage
					if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
						return nil, fmt.Errorf("%s: %w", column, err)
					}
					value = parsed
				}
			}
			obj[column] = value
		}
		raw, err := json.Marshal(obj)
		if err != nil {
			return nil, err
		}
		var item T
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// messagePreview bounds display text by Unicode characters, preserving UTF-8.
func messagePreview(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > 120 {
		return string(runes[:120]) + "\u2026"
	}
	return string(runes)
}
