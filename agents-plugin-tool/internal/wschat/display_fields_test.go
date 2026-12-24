package wschat

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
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
	testSQL(t, cache, `UPDATE chat_users SET avatar_blob_id='avatar',avatar_ext_ref='photo:u' WHERE ext_user_id='u'`)
	page, err := store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c"})
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	m := page.Messages[0]
	if m.SenderDisplayName != "Alice" || m.SenderAvatarBlobID != "avatar" || m.SenderAvatarExtRef != "photo:u" || !m.SenderIsSelf || page.Messages[1].DeletedAtMS != 4 {
		t.Fatalf("sender=%+v page=%+v", m, page)
	}
	if unknown := page.Messages[1]; unknown.SenderAvatarExtRef != "" {
		t.Fatalf("message without a known sender=%+v", unknown)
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
	if err != nil || page.Messages[0].SenderDisplayName != "" || page.Messages[0].SenderAvatarBlobID != "" || page.Messages[0].SenderAvatarExtRef != "" || page.Messages[0].SenderIsSelf {
		t.Fatalf("tombstone=%+v %v", page, err)
	}
	testSQL(t, cache, `UPDATE chat_messages SET tombstone=1`)
	check("", "", 0)
	// Confirm the per-conversation latest lookup uses the existing timeline index.
	err = cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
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

func TestDrawerMembersLargeRosterEnrichment(t *testing.T) {
	s, r := serviceFixture(t)
	const count = 1205
	records := make([]wsext.CacheUpsertRecord, 0, count)
	members := make([]Member, 0, count+33000)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("user-%04d", i)
		records = append(records, chatRecord("chat.user", id, map[string]any{"display_name": id, "email": id + "@example.com"}))
		members = append(members, Member{ExtUserID: id, Role: "member"})
	}
	chatUpsert(t, s.cache, "test-chat", records...)
	// An untrusted RPC response can exceed the requested page size and SQLite's
	// default 32766-variable ceiling even when most member IDs are duplicates.
	for i := 0; i < 33000; i++ {
		members = append(members, members[i%count])
	}
	r.handle = func(method string, in, out any) error {
		return reply(out, MembersResult{Members: members, TotalCount: count, Users: []UserProfile{{WorkspaceID: "w", ExtUserID: "user-0000", Email: "adapter@example.com"}}})
	}
	fetch := func() []UserProfile {
		t.Helper()
		got, err := s.Members(context.Background(), "test-chat", MembersParams{ConversationTarget: ConversationTarget{"w", "c"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Users) != count {
			t.Fatalf("profiles=%d want=%d", len(got.Users), count)
		}
		seen := map[string]bool{}
		for _, u := range got.Users {
			if seen[u.ExtUserID] {
				t.Fatalf("duplicate profile %s", u.ExtUserID)
			}
			seen[u.ExtUserID] = true
			if u.DisplayName != u.ExtUserID {
				t.Fatalf("missing cached name: %+v", u)
			}
		}
		if got.Users[0].Email != "adapter@example.com" {
			t.Fatalf("adapter profile overwritten: %+v", got.Users[0])
		}
		return got.Users
	}
	first := fetch()
	if second := fetch(); !reflect.DeepEqual(first, second) {
		t.Fatal("roster enrichment order changed between calls")
	}
}
