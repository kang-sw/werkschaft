package wschat

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func TestDrawerDisplayFields(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	chatUpsert(t, cache, "test-chat",
		chatRecord("chat.conversation", "c", map[string]any{"kind": "channel_public", "display_name": "Channel"}),
		chatRecord("chat.user", "u", map[string]any{"display_name": "Alice", "is_self": true}),
		chatRecord("chat.message", "a", map[string]any{"ts_ms": 1, "sender_ext_id": "u", "text_md": "markdown", "plain_fallback": `  hello
 world  `}),
		chatRecord("chat.message", "b", map[string]any{"ts_ms": 2, "text_md": "hidden", "thread_root_id": "a"}),
		chatRecord("chat.message", "d", map[string]any{"ts_ms": 3, "deleted_at_ms": 4}))
	testSQL(t, cache, `UPDATE chat_users SET avatar_blob_id='avatar' WHERE ext_user_id='u'`)
	page, err := store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c"})
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	m := page.Messages[0]
	if m.SenderDisplayName != "Alice" || m.SenderAvatarBlobID != "avatar" || !m.SenderIsSelf || page.Messages[1].DeletedAtMS != 4 {
		t.Fatalf("sender=%+v page=%+v", m, page)
	}
	check := func(preview, name string, ts int64) {
		t.Helper()
		rows, err := store.Conversations(ctx, ConversationQuery{PluginID: "test-chat", WorkspaceID: "w"})
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows=%+v err=%v", rows, err)
		}
		if rows[0].LastMessagePreview != preview || rows[0].LastMessageSenderName != name || rows[0].LastMessageTSMS != ts {
			t.Fatalf("preview=%+v", rows[0])
		}
	}
	check("hello world", "Alice", 1)
	testSQL(t, cache, `UPDATE chat_messages SET plain_fallback='',text_md='fallback' WHERE ext_msg_id='a'`)
	check("fallback", "Alice", 1)
	chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "z", map[string]any{"ts_ms": 5, "sender_ext_id": "unknown-uuid", "thread_root_id": "a", "thread_broadcast": true, "text_md": "broadcast"}))
	check("broadcast", "", 5)
	testSQL(t, cache, `UPDATE chat_messages SET tombstone=1 WHERE ext_msg_id='z'`)
	check("fallback", "Alice", 1)
	testSQL(t, cache, `UPDATE chat_users SET tombstone=1`)
	check("fallback", "", 1)
	page, err = store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c"})
	if err != nil || page.Messages[0].SenderDisplayName != "" || page.Messages[0].SenderAvatarBlobID != "" || page.Messages[0].SenderIsSelf {
		t.Fatalf("tombstone=%+v %v", page, err)
	}
	testSQL(t, cache, `UPDATE chat_messages SET tombstone=1`)
	check("", "", 0)
	// Confirm the per-conversation latest lookup uses the existing timeline index.
	err = cache.WithReadTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT rowid FROM chat_messages WHERE plugin_id='test-chat' AND workspace_ext_id='w' AND conversation_ext_id='c' AND tombstone=0 AND deleted_at_ms=0 AND (thread_root_id='' OR thread_broadcast=1) ORDER BY sort_key DESC,ext_msg_id DESC LIMIT 1`)
		if err != nil {
			return err
		}
		defer rows.Close()
		plan := ""
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				return err
			}
			plan += detail
		}
		if !strings.Contains(plan, "chat_messages_timeline_idx") || strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("plan=%s", plan)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDrawerPreviewUnicode(t *testing.T) {
	text := strings.Repeat("界", 121)
	if got := messagePreview(text); got != strings.Repeat("界", 120)+"…" {
		t.Fatalf("preview=%q", got)
	}
	if got := messagePreview(` 
 a	 b  `); got != "a b" {
		t.Fatal(got)
	}
}

func TestDrawerMembersEnrichment(t *testing.T) {
	s, r := serviceFixture(t)
	chatUpsert(t, s.cache, "test-chat", chatRecord("chat.user", "u", map[string]any{"display_name": "Local", "email": "local@example.com"}), chatRecord("chat.user", "v", map[string]any{"display_name": "Other"}))
	r.handle = func(method string, in, out any) error {
		return reply(out, MembersResult{Members: []Member{{ExtUserID: "u", Role: "member"}, {ExtUserID: "v", Role: "member"}, {ExtUserID: "missing", Role: "member"}}, Users: []UserProfile{{WorkspaceID: "w", ExtUserID: "u", Email: "adapter@example.com"}}})
	}
	got, err := s.Members(context.Background(), "test-chat", MembersParams{ConversationTarget: ConversationTarget{"w", "c"}})
	if err != nil || len(got.Users) != 2 {
		t.Fatalf("members=%+v err=%v", got, err)
	}
	if got.Users[0].DisplayName != "Local" || got.Users[0].Email != "adapter@example.com" || got.Users[1].DisplayName != "Other" {
		t.Fatalf("profiles=%+v", got.Users)
	}
}
