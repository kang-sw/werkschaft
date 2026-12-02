package wschat

import (
	"context"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func TestQueryTimelineThreadsFTSAndWorkspaceVisibility(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	chatUpsert(t, cache, "test-chat",
		chatRecord("chat.workspace", "", map[string]any{"display_name": "Workspace"}),
		chatRecord("chat.conversation", "c", map[string]any{"kind": "mail_folder", "folder_role": "inbox", "display_name": "Inbox"}),
		chatRecord("chat.user", "z", map[string]any{"display_name": "Zulu", "department": "Engineering"}),
		chatRecord("chat.user", "a", map[string]any{"display_name": "Alpha", "department": "Engineering"}),
		chatRecord("chat.org_node", "org", map[string]any{"display_name": "Engineering"}),
		chatRecord("chat.message", "a", map[string]any{"ts_ms": 1, "text_md": "root baseline", "ext_tags_json": "untrusted"}),
		chatRecord("chat.message", "b", map[string]any{"ts_ms": 1, "text_md": "quoted", "reply_to_ext_msg_id": "a"}),
		chatRecord("chat.message", "c", map[string]any{"ts_ms": 1, "text_md": "private reply", "thread_root_id": "a"}),
		chatRecord("chat.message", "d", map[string]any{"ts_ms": 1, "text_md": "broadcast", "thread_root_id": "a", "thread_broadcast": true}),
		chatRecord("chat.message", "e", map[string]any{"ts_ms": 2, "text_md": "body", "plain_fallback": "supplied", "mail_meta": MailMeta{Subject: "nebulatopic", To: []string{"x"}}, "attachments": []Attachment{{ExtRef: "file", Filename: "quasarreport.pdf", Mime: "application/pdf", SizeBytes: 1}}}))
	page, err := store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c"})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, msg := range page.Messages {
		ids = append(ids, msg.ExtMsgID)
	}
	if !reflect.DeepEqual(ids, []string{"a", "b", "d", "e"}) {
		t.Fatalf("timeline=%v", ids)
	}
	if page.Messages[0].PlainFallback != "root baseline" || page.Messages[0].ExtTagsJSON != `{"version":1,"nodes":[{"kind":"text","text":"root baseline"}],"plain_fallback":"root baseline"}` {
		t.Fatalf("sanitized fields=%+v", page.Messages[0])
	}
	if page.Messages[3].PlainFallback != "supplied" {
		t.Fatalf("adapter fallback lost: %+v", page.Messages[3])
	}
	// A tuple boundary paginates a timestamp tie without dropping later IDs.
	page, err = store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c", BeforeSortKey: SynthesizeSortKey(1, 0), BeforeExtMsgID: "d", Limit: 1})
	if err != nil || len(page.Messages) != 1 || page.Messages[0].ExtMsgID != "b" || !page.HasMoreOlder {
		t.Fatalf("before page=(%+v,%v)", page, err)
	}
	page, err = store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c", AfterSortKey: SynthesizeSortKey(1, 0), AfterExtMsgID: "a"})
	if err != nil || len(page.Messages) != 3 || page.Messages[0].ExtMsgID != "b" {
		t.Fatalf("after page=(%+v,%v)", page, err)
	}
	page, err = store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c", ThreadRootID: "a"})
	if err != nil || len(page.Messages) != 3 || page.Messages[1].ExtMsgID != "c" {
		t.Fatalf("thread page=(%+v,%v)", page, err)
	}
	for _, term := range []string{"nebulatopic", "quasarreport", "supplied"} {
		hits, err := store.Search(ctx, SearchQuery{Query: term, Domain: "mail"})
		if err != nil || len(hits.Hits) != 1 || hits.Hits[0].ExtMsgID != "e" {
			t.Fatalf("%s search=(%+v,%v)", term, hits, err)
		}
	}
	// Soft deletions remain visible but lose every FTS input.
	chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "e", map[string]any{"deleted_at_ms": 5}))
	hits, err := store.Search(ctx, SearchQuery{Query: "nebulatopic"})
	if err != nil || len(hits.Hits) != 0 {
		t.Fatalf("deleted search=(%+v,%v)", hits, err)
	}
	msg, found, err := store.Message(ctx, "test-chat", "w", "c", "e")
	if err != nil || !found || msg.TextMD != "" || msg.MailSubject != "" || msg.AttachmentNames != "" || msg.DeletedAtMS != 5 {
		t.Fatalf("deleted=(%+v,%v,%v)", msg, found, err)
	}
	tomb := chatRecord("chat.message", "a", nil)
	tomb.Tombstone = true
	chatUpsert(t, cache, "test-chat", tomb)
	if _, found, err := store.Message(ctx, "test-chat", "w", "c", "a"); err != nil || found {
		t.Fatalf("tombstone visible: %v %v", found, err)
	}
	// Workspace removal hides every child query without destroying child rows.
	workspace := chatRecord("chat.workspace", "", nil)
	workspace.Tombstone = true
	chatUpsert(t, cache, "test-chat", workspace)
	conversations, err := store.Conversations(ctx, ConversationQuery{PluginID: "test-chat", WorkspaceID: "w"})
	if err != nil || len(conversations) != 0 {
		t.Fatalf("conversations=(%+v,%v)", conversations, err)
	}
	users, err := store.Users(ctx, UserQuery{PluginID: "test-chat", WorkspaceID: "w"})
	if err != nil || len(users) != 0 {
		t.Fatalf("users=(%+v,%v)", users, err)
	}
	org, err := store.OrgTree(ctx, "test-chat", "w", true)
	if err != nil || len(org.Nodes) != 0 || len(org.Users) != 0 {
		t.Fatalf("org=(%+v,%v)", org, err)
	}
	hits, err = store.Search(ctx, SearchQuery{Query: "broadcast"})
	if err != nil || len(hits.Hits) != 0 {
		t.Fatalf("workspace search=(%+v,%v)", hits, err)
	}
	page, err = store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c"})
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("workspace timeline=(%+v,%v)", page, err)
	}
	chatUpsert(t, cache, "test-chat", chatRecord("chat.workspace", "", map[string]any{"display_name": "Restored"}))
	org, err = store.OrgTree(ctx, "test-chat", "w", false)
	if err != nil || org.FallbackMode != "department_group" || len(org.Nodes) != 1 || org.Nodes[0].MemberCount != 2 || len(org.Users) != 2 || org.Users[0].ExtUserID != "a" || org.Users[0].OrgNodeExtID != org.Nodes[0].OrgNodeExtID {
		t.Fatalf("fallback=(%+v,%v)", org, err)
	}
	page, err = store.Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c"})
	if err != nil || len(page.Messages) != 3 {
		t.Fatalf("restored timeline=(%+v,%v)", page, err)
	}
}

func TestSnapshotHidesUnlistedMessagesAndPreservesHostPrefs(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	chatUpsert(t, cache, "test-chat", chatRecord("chat.conversation", "c", map[string]any{"kind": "dm", "display_name": "DM"}), chatRecord("chat.message", "old", map[string]any{"ts_ms": 1, "text_md": "lostword"}), chatRecord("chat.message", "keep", map[string]any{"ts_ms": 2, "text_md": "kept"}))
	testSQL(t, cache, `INSERT INTO chat_conversation_host_prefs(plugin_id,workspace_ext_id,conversation_ext_id,agent_read_opt_in,allow_approval_mode,local_last_read_ext_msg_id,local_last_read_ts_ms,pinned_local,updated_at_ms) VALUES('test-chat','w','c',1,1,'keep',2,1,0)`)
	result, err := cache.Upsert(ctx, "test-chat", wsext.CacheUpsertParams{
		Mode: wsext.CacheUpsertModeReplaceSnapshot, Scope: map[string]any{"type": "chat.message", "workspace_id": "w", "conv_id": "c"},
		Records: []wsext.CacheUpsertRecord{chatRecord("chat.message", "keep", map[string]any{"ts_ms": 2, "text_md": "kept"})},
	})
	if err != nil || len(result.Rejected) > 0 {
		t.Fatalf("snapshot=(%+v,%v)", result, err)
	}
	page, err := NewStore(cache).Messages(ctx, MessageQuery{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c"})
	if err != nil || len(page.Messages) != 1 || page.Messages[0].ExtMsgID != "keep" || page.LocalLastReadExtMsgID != "keep" || page.LocalLastReadTSMS != 2 {
		t.Fatalf("snapshot page=(%+v,%v)", page, err)
	}
	conversations, err := NewStore(cache).Conversations(ctx, ConversationQuery{PluginID: "test-chat", WorkspaceID: "w"})
	if err != nil || len(conversations) != 1 || !conversations[0].AgentReadOptIn || !conversations[0].AllowApprovalMode || !conversations[0].PinnedLocal {
		t.Fatalf("prefs=(%+v,%v)", conversations, err)
	}
	hits, err := NewStore(cache).Search(ctx, SearchQuery{Query: "lostword"})
	if err != nil || len(hits.Hits) != 0 {
		t.Fatalf("tombstone FTS=(%+v,%v)", hits, err)
	}
	// Delta paging adds history without treating older messages as absent.
	chatUpsert(t, cache, "test-chat", chatRecord("chat.message", "new", map[string]any{"ts_ms": 3}))
	if got := testCount(t, cache, "chat_messages", "test-chat"); got != 3 {
		t.Fatal(got)
	}
}
