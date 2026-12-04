package wschat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func authorizedTestRecord(kind, workspace, conversation, id string, data map[string]any) wsext.CacheUpsertRecord {
	record := chatRecord(kind, id, data)
	record.Key["workspace_id"] = workspace
	if kind == "chat.message" {
		record.Key["conv_id"] = conversation
	}
	return record
}

func authorizedTestPrefs(t *testing.T, cache *wsext.CacheStore, plugin, workspace, conversation string, opted, pinned bool) {
	t.Helper()
	testSQL(t, cache, `INSERT INTO chat_conversation_host_prefs(plugin_id,workspace_ext_id,conversation_ext_id,agent_read_opt_in,pinned_local,updated_at_ms) VALUES(?,?,?,?,?,0) ON CONFLICT(plugin_id,workspace_ext_id,conversation_ext_id) DO UPDATE SET agent_read_opt_in=excluded.agent_read_opt_in,pinned_local=excluded.pinned_local`, plugin, workspace, conversation, opted, pinned)
}

func authorizedTestConversation(t *testing.T, cache *wsext.CacheStore, plugin, workspace, conversation string) {
	t.Helper()
	chatUpsert(t, cache, plugin, authorizedTestRecord("chat.conversation", workspace, "", conversation, map[string]any{"kind": "channel_public", "display_name": conversation}))
	authorizedTestPrefs(t, cache, plugin, workspace, conversation, true, false)
}

func authorizedTestMessageIDs(messages []AuthorizedMessage) []string {
	ids := []string{}
	for _, message := range messages {
		ids = append(ids, message.ExtMsgID)
	}
	return ids
}

func TestAuthorizedQueriesShortCircuitWithoutCache(t *testing.T) {
	ctx := context.Background()
	// A nil cache makes any accidental SQL attempt fail, including cursor
	// validation before an empty or non-allowlisted policy has been rejected.
	store := &Store{}
	for _, allowed := range [][]string{nil, {}, {"", "  "}, {"plugin-b"}} {
		rows, err := store.AuthorizedConversations(ctx, AuthorizedConversationQuery{AllowedPlugins: allowed, PluginID: "plugin-a"})
		if err != nil || len(rows) != 0 {
			t.Fatalf("list=%+v %v", rows, err)
		}
		ok, err := store.AuthorizedConversationAllowed(ctx, allowed, "plugin-a", "w", "c")
		if err != nil || ok {
			t.Fatalf("allowed=%t %v", ok, err)
		}
		page, err := store.AuthorizedMessages(ctx, AuthorizedMessageQuery{AllowedPlugins: allowed, PluginID: "plugin-a", WorkspaceID: "w", ConversationExtID: "c", Cursor: "malformed"})
		if err != nil || page.Allowed || len(page.Messages) != 0 || page.NextCursor != "" {
			t.Fatalf("messages=%+v %v", page, err)
		}
		hits, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: allowed, PluginID: "plugin-a", Query: "needle", Cursor: "malformed"})
		if err != nil || len(hits.Hits) != 0 || hits.NextCursor != "" {
			t.Fatalf("search=%+v %v", hits, err)
		}
	}
	rows, err := store.AuthorizedConversations(ctx, AuthorizedConversationQuery{})
	if err != nil || len(rows) != 0 {
		t.Fatalf("unscoped list=%+v %v", rows, err)
	}
	hits, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{Query: "needle"})
	if err != nil || len(hits.Hits) != 0 || hits.NextCursor != "" {
		t.Fatalf("unscoped search=%+v %v", hits, err)
	}
	set, err := store.AuthorizedConversationSet(ctx, []string{"", " "}, "", "")
	if err != nil || len(set) != 0 {
		t.Fatalf("set=%+v %v", set, err)
	}
	names, err := store.UserDisplayNames(ctx, "plugin-a", "w", []string{"", ""})
	if err != nil || len(names) != 0 {
		t.Fatalf("names=%+v %v", names, err)
	}
	for _, q := range []AuthorizedMessageQuery{
		{AllowedPlugins: []string{"plugin-a"}},
		{AllowedPlugins: []string{"plugin-a"}, PluginID: "plugin-a", WorkspaceID: "w"},
		{AllowedPlugins: []string{"plugin-a"}, PluginID: "plugin-a", ConversationExtID: "c"},
	} {
		page, err := store.AuthorizedMessages(ctx, q)
		if err != nil || page.Allowed || len(page.Messages) != 0 {
			t.Fatalf("incomplete target=%+v %v", page, err)
		}
	}
}

func TestAuthorizedConversationsOrderScopesAndRevocation(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	specs := []struct {
		plugin, workspace, id, kind string
		activity                    int64
		localPin, remotePin         bool
	}{
		{"plugin-a", "w", "local", "channel_public", 0, true, false},
		{"plugin-a", "w", "remote", "channel_public", 0, false, true},
		{"plugin-a", "w", "new", "dm", 200, false, false},
		{"plugin-a", "w", "a", "channel_public", 100, false, false},
		{"plugin-a", "w", "b", "channel_public", 100, false, false},
		{"plugin-a", "w2", "a", "channel_public", 100, false, false},
		{"plugin-b", "w", "a", "channel_public", 100, false, false},
	}
	want := []AuthorizedConversationKey{}
	for _, spec := range specs {
		// Workspace metadata is deliberately absent: only a tombstone hides
		// children, consistent with the existing dashboard query contract.
		chatUpsert(t, cache, spec.plugin, authorizedTestRecord("chat.conversation", spec.workspace, "", spec.id, map[string]any{"kind": spec.kind, "display_name": spec.id, "is_pinned": spec.remotePin, "last_activity_ts_ms": spec.activity}))
		authorizedTestPrefs(t, cache, spec.plugin, spec.workspace, spec.id, true, spec.localPin)
		want = append(want, AuthorizedConversationKey{spec.plugin, spec.workspace, spec.id})
	}
	for _, id := range []string{"private", "missing-prefs", "archived", "removed"} {
		authorizedTestConversation(t, cache, "plugin-a", "w", id)
	}
	authorizedTestPrefs(t, cache, "plugin-a", "w", "private", false, false)
	testSQL(t, cache, `DELETE FROM chat_conversation_host_prefs WHERE conversation_ext_id='missing-prefs'`)
	testSQL(t, cache, `UPDATE chat_conversations SET is_archived=1 WHERE conversation_ext_id='archived'`)
	testSQL(t, cache, `UPDATE chat_conversations SET tombstone=1 WHERE conversation_ext_id='removed'`)
	authorizedTestConversation(t, cache, "plugin-a", "gone", "hidden-workspace")
	tomb := authorizedTestRecord("chat.workspace", "gone", "", "", nil)
	tomb.Tombstone = true
	chatUpsert(t, cache, "plugin-a", tomb)
	authorizedTestConversation(t, cache, "plugin-c", "w", "not-allowlisted")
	authorizedTestPrefs(t, cache, "plugin-a", "w", "orphan-pref", true, false)

	allowed := []string{" plugin-b ", "plugin-a", "plugin-a", "", " "}
	original := slices.Clone(allowed)
	rows, err := store.AuthorizedConversations(ctx, AuthorizedConversationQuery{AllowedPlugins: allowed})
	if err != nil {
		t.Fatal(err)
	}
	got := []AuthorizedConversationKey{}
	for _, row := range rows {
		got = append(got, AuthorizedConversationKey{row.PluginID, row.WorkspaceExtID, row.ConversationExtID})
		if !row.AgentReadOptIn || row.Tombstone || row.IsArchived {
			t.Fatalf("unexpected row=%+v", row)
		}
	}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(allowed, original) || !rows[0].PinnedLocal || !rows[1].IsPinned {
		t.Fatalf("order=%+v want=%+v policy=%v", got, want, allowed)
	}
	rows, err = store.AuthorizedConversations(ctx, AuthorizedConversationQuery{AllowedPlugins: allowed, PluginID: "plugin-a", WorkspaceID: "w", Kind: "dm"})
	if err != nil || len(rows) != 1 || rows[0].ConversationExtID != "new" {
		t.Fatalf("filters=%+v %v", rows, err)
	}
	rows, err = store.AuthorizedConversations(ctx, AuthorizedConversationQuery{AllowedPlugins: allowed, PluginID: "plugin-a' OR 1=1 --"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("plugin filter escaped scope=%+v %v", rows, err)
	}
	cases := []struct {
		plugin, workspace, conversation string
		want                            bool
	}{
		{"plugin-a", "w", "a", true},
		{"plugin-a", "w2", "a", true},
		{"plugin-b", "w", "a", true},
		{"plugin-a", "w", "archived", true},
		{"plugin-a", "w", "private", false},
		{"plugin-a", "w", "missing-prefs", false},
		{"plugin-a", "w", "orphan-pref", true},
		{"plugin-a", "w", "removed", false},
		{"plugin-a", "gone", "hidden-workspace", false},
		{"plugin-c", "w", "not-allowlisted", false},
		{"plugin-a", "w", "missing", false},
	}
	set, err := store.AuthorizedConversationSet(ctx, allowed, "", "")
	if err != nil || len(set) != len(want)+2 {
		t.Fatalf("set=%+v %v", set, err)
	}
	for _, tc := range cases {
		ok, err := store.AuthorizedConversationAllowed(ctx, allowed, tc.plugin, tc.workspace, tc.conversation)
		key := AuthorizedConversationKey{tc.plugin, tc.workspace, tc.conversation}
		if err != nil || ok != tc.want || set[key] != tc.want {
			t.Fatalf("%+v allowed=%t set=%t err=%v", key, ok, set[key], err)
		}
	}
	set, err = store.AuthorizedConversationSet(ctx, allowed, "w", "a")
	if err != nil || !reflect.DeepEqual(set, map[AuthorizedConversationKey]bool{{"plugin-a", "w", "a"}: true, {"plugin-b", "w", "a"}: true}) {
		t.Fatalf("filtered set=%+v %v", set, err)
	}
	authorizedTestPrefs(t, cache, "plugin-a", "w", "a", false, false)
	ok, err := store.AuthorizedConversationAllowed(ctx, allowed, "plugin-a", "w", "a")
	if err != nil || ok {
		t.Fatalf("revoked=%t %v", ok, err)
	}
	set, err = store.AuthorizedConversationSet(ctx, allowed, "w", "a")
	if err != nil || len(set) != 1 || !set[AuthorizedConversationKey{"plugin-b", "w", "a"}] {
		t.Fatalf("revoked set=%+v %v", set, err)
	}
}

func TestAuthorizedMessagesTimelineThreadsCursorsAndSenderScope(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	authorizedTestConversation(t, cache, "plugin-a", "w", "c")
	for _, user := range []struct{ plugin, workspace, id, name string }{
		{"plugin-a", "w", "known", "Correct & <sender>"},
		{"plugin-a", "w", "removed", "Removed name"},
		{"plugin-b", "w", "known", "Wrong plugin"},
		{"plugin-a", "w2", "known", "Wrong workspace"},
	} {
		chatUpsert(t, cache, user.plugin, authorizedTestRecord("chat.user", user.workspace, "", user.id, map[string]any{"display_name": user.name}))
	}
	testSQL(t, cache, `UPDATE chat_users SET tombstone=1 WHERE ext_user_id='removed'`)
	messages := []struct {
		id, sender, thread string
		broadcast          bool
	}{
		{"a", "known", "", false},
		{"b", "unknown", "", false},
		{"c", "known", "a", false},
		{"d", "removed", "a", true},
		{"e", "known", "", false},
	}
	for _, msg := range messages {
		chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.message", "w", "c", msg.id, map[string]any{"ts_ms": 1, "text_md": "needle " + msg.id, "sender_ext_id": msg.sender, "thread_root_id": msg.thread, "thread_broadcast": msg.broadcast}))
	}
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.message", "w", "c", "z", map[string]any{"ts_ms": 100, "text_md": "tombstone"}))
	testSQL(t, cache, `UPDATE chat_messages SET tombstone=1 WHERE ext_msg_id='z'`)
	q := AuthorizedMessageQuery{AllowedPlugins: []string{"plugin-a", "plugin-b"}, PluginID: "plugin-a", WorkspaceID: "w", ConversationExtID: "c", Limit: 2}
	page, err := store.AuthorizedMessages(ctx, q)
	if err != nil || !page.Allowed || !reflect.DeepEqual(authorizedTestMessageIDs(page.Messages), []string{"d", "e"}) || page.NextCursor == "" {
		t.Fatalf("first=%+v %v", page, err)
	}
	if page.Messages[0].SenderDisplayName != "" || page.Messages[1].SenderDisplayName != "Correct & <sender>" {
		t.Fatalf("sender scope=%+v", page.Messages)
	}
	cursor, _ := json.Marshal([]string{SynthesizeSortKey(1, 0), "d"})
	if page.NextCursor != string(cursor) {
		t.Fatalf("cursor=%s want=%s", page.NextCursor, cursor)
	}
	q.Cursor = page.NextCursor
	page, err = store.AuthorizedMessages(ctx, q)
	if err != nil || !page.Allowed || !reflect.DeepEqual(authorizedTestMessageIDs(page.Messages), []string{"a", "b"}) || page.NextCursor != "" || page.Messages[1].SenderDisplayName != "" {
		t.Fatalf("second=%+v %v", page, err)
	}
	q.Cursor = ""
	q.ThreadRootID = "a"
	q.Limit = 50
	page, err = store.AuthorizedMessages(ctx, q)
	if err != nil || !reflect.DeepEqual(authorizedTestMessageIDs(page.Messages), []string{"a", "c", "d"}) {
		t.Fatalf("thread=%+v %v", page, err)
	}
	q.ThreadRootID = "absent"
	page, err = store.AuthorizedMessages(ctx, q)
	if err != nil || !page.Allowed || len(page.Messages) != 0 || page.NextCursor != "" {
		t.Fatalf("empty authorized thread=%+v %v", page, err)
	}
	// Revocation is read afresh even for an already-issued cursor.
	q.ThreadRootID = ""
	q.Cursor = string(cursor)
	authorizedTestPrefs(t, cache, "plugin-a", "w", "c", false, false)
	page, err = store.AuthorizedMessages(ctx, q)
	if err != nil || page.Allowed || len(page.Messages) != 0 || page.NextCursor != "" {
		t.Fatalf("revoked=%+v %v", page, err)
	}
}

func TestAuthorizedQueriesHideRemovedAndMissingConversations(t *testing.T) {
	ctx := context.Background()
	for _, removal := range []string{"private", "missing-prefs", "conversation", "workspace"} {
		t.Run(removal, func(t *testing.T) {
			cache := chatTestCache(t, NewProjector(nil, nil, nil))
			store := NewStore(cache)
			authorizedTestConversation(t, cache, "plugin-a", "w", "c")
			chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.message", "w", "c", "m", map[string]any{"ts_ms": 1, "text_md": "hiddenneedle"}))
			switch removal {
			case "private":
				authorizedTestPrefs(t, cache, "plugin-a", "w", "c", false, false)
			case "missing-prefs":
				testSQL(t, cache, `DELETE FROM chat_conversation_host_prefs`)
			case "conversation":
				testSQL(t, cache, `UPDATE chat_conversations SET tombstone=1`)
			case "workspace":
				tomb := authorizedTestRecord("chat.workspace", "w", "", "", nil)
				tomb.Tombstone = true
				chatUpsert(t, cache, "plugin-a", tomb)
			}
			page, err := store.AuthorizedMessages(ctx, AuthorizedMessageQuery{AllowedPlugins: []string{"plugin-a"}, PluginID: "plugin-a", WorkspaceID: "w", ConversationExtID: "c", Limit: 1})
			if err != nil || page.Allowed || len(page.Messages) != 0 || page.NextCursor != "" {
				t.Fatalf("messages=%+v %v", page, err)
			}
			hits, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "hiddenneedle", Limit: 1})
			if err != nil || len(hits.Hits) != 0 || hits.NextCursor != "" {
				t.Fatalf("search=%+v %v", hits, err)
			}
		})
	}
}

func TestAuthorizedSearchFiltersBeforeLimitAndFullTupleCursor(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	allowed := []string{"plugin-a", "plugin-b", "plugin-a"}
	keys := []AuthorizedConversationKey{
		{"plugin-a", "w", "a"},
		{"plugin-a", "w", "b"},
		{"plugin-a", "w2", "a"},
		{"plugin-b", "w", "a"},
	}
	for _, key := range keys {
		authorizedTestConversation(t, cache, key.PluginID, key.WorkspaceID, key.ConversationExtID)
		chatUpsert(t, cache, key.PluginID,
			authorizedTestRecord("chat.user", key.WorkspaceID, "", "u", map[string]any{"display_name": key.PluginID + "/" + key.WorkspaceID}),
			authorizedTestRecord("chat.message", key.WorkspaceID, key.ConversationExtID, "same", map[string]any{"ts_ms": 10, "text_md": "needle visible", "sender_ext_id": "u"}))
	}
	// A thread reply is searchable even when omitted from the main timeline.
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.message", "w", "a", "thread", map[string]any{"ts_ms": 1, "text_md": "needle thread", "thread_root_id": "root"}))
	q := AuthorizedSearchQuery{AllowedPlugins: allowed, Query: "needle", Limit: 1}
	collect := func() ([]AuthorizedSearchPage, []string) {
		t.Helper()
		pages := []AuthorizedSearchPage{}
		ids := []string{}
		current := q
		for i := 0; i < 10; i++ {
			page, err := store.AuthorizedSearch(ctx, current)
			if err != nil || len(page.Hits) != 1 {
				t.Fatalf("search page=%+v %v", page, err)
			}
			hit := page.Hits[0]
			if hit.Snippet != hit.PlainFallback || hit.Snippet == "" {
				t.Fatalf("snippet=%+v", hit)
			}
			if hit.ExtMsgID == "same" && hit.SenderDisplayName != hit.PluginID+"/"+hit.WorkspaceExtID {
				t.Fatalf("sender=%+v", hit)
			}
			pages = append(pages, page)
			ids = append(ids, hit.PluginID+"/"+hit.WorkspaceExtID+"/"+hit.ConversationExtID+"/"+hit.ExtMsgID)
			if page.NextCursor == "" {
				return pages, ids
			}
			var tuple []string
			if err := json.Unmarshal([]byte(page.NextCursor), &tuple); err != nil || !reflect.DeepEqual(tuple, []string{hit.SortKey, hit.ExtMsgID, hit.PluginID, hit.WorkspaceExtID, hit.ConversationExtID}) {
				t.Fatalf("cursor=%q hit=%+v err=%v", page.NextCursor, hit, err)
			}
			current.Cursor = page.NextCursor
		}
		t.Fatal("search cursor did not terminate")
		return nil, nil
	}
	baseline, ids := collect()
	want := []string{"plugin-b/w/a/same", "plugin-a/w2/a/same", "plugin-a/w/b/same", "plugin-a/w/a/same", "plugin-a/w/a/thread"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ties=%v want=%v", ids, want)
	}
	for _, key := range []AuthorizedConversationKey{{"plugin-a", "w", "private"}, {"plugin-c", "w", "disallowed"}} {
		authorizedTestConversation(t, cache, key.PluginID, key.WorkspaceID, key.ConversationExtID)
		for i, ts := range []int{0, 10, 1000} {
			chatUpsert(t, cache, key.PluginID, authorizedTestRecord("chat.message", key.WorkspaceID, key.ConversationExtID, fmt.Sprintf("secret-%d", i), map[string]any{"ts_ms": ts, "text_md": "needle private metadata"}))
		}
	}
	authorizedTestPrefs(t, cache, "plugin-a", "w", "private", false, false)
	// Keep FTS candidates to exercise SQL deletion predicates independently
	// of the projector's deletion-time sanitization.
	chatUpsert(t, cache, "plugin-a",
		authorizedTestRecord("chat.message", "w", "a", "tomb", map[string]any{"ts_ms": 1000, "text_md": "needle tomb"}),
		authorizedTestRecord("chat.message", "w", "a", "deleted", map[string]any{"ts_ms": 1000, "text_md": "needle deleted"}))
	testSQL(t, cache, `UPDATE chat_messages SET tombstone=1 WHERE ext_msg_id='tomb'`)
	testSQL(t, cache, `UPDATE chat_messages SET deleted_at_ms=1 WHERE ext_msg_id='deleted'`)
	after, afterIDs := collect()
	if !reflect.DeepEqual(after, baseline) || !reflect.DeepEqual(afterIDs, ids) {
		t.Fatalf("private matches changed visible pages: before=%+v after=%+v", baseline, after)
	}
	filtered, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: allowed, PluginID: "plugin-a", WorkspaceID: "w", ConversationExtID: "a", Query: "needle", Limit: 50})
	if err != nil || len(filtered.Hits) != 2 || filtered.NextCursor != "" {
		t.Fatalf("filtered=%+v %v", filtered, err)
	}
	for _, hit := range filtered.Hits {
		if hit.PluginID != "plugin-a" || hit.WorkspaceExtID != "w" || hit.ConversationExtID != "a" {
			t.Fatalf("filter escaped=%+v", hit)
		}
	}
	empty, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: allowed, Query: "notpresent", Limit: 1})
	if err != nil || len(empty.Hits) != 0 || empty.NextCursor != "" {
		t.Fatalf("empty=%+v %v", empty, err)
	}
	authorizedTestPrefs(t, cache, "plugin-b", "w", "a", false, false)
	revoked, err := store.AuthorizedSearch(ctx, q)
	if err != nil || len(revoked.Hits) != 1 || revoked.Hits[0].PluginID != "plugin-a" {
		t.Fatalf("revoked=%+v %v", revoked, err)
	}
}

func TestAuthorizedQueryRejectsMalformedCursors(t *testing.T) {
	ctx := context.Background()
	// Message cursors are validated only after snapshot authorization succeeds.
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	authorizedTestConversation(t, cache, "plugin-a", "w", "c")
	for _, cursor := range []string{"not-json", `null`, `{}`, `[]`, `["one"]`, `["a","b","c"]`, `[1,"b"]`, `[null,"b"]`, `["a",{}]`, `["a","b"] trailing`} {
		page, err := store.AuthorizedMessages(ctx, AuthorizedMessageQuery{AllowedPlugins: []string{"plugin-a"}, PluginID: "plugin-a", WorkspaceID: "w", ConversationExtID: "c", Cursor: cursor})
		var rpcErr *wsext.RPCError
		if !errors.As(err, &rpcErr) || rpcErr.Code != wsext.JSONRPCInvalidParams || rpcErr.Message != "invalid cursor" || !page.Allowed || len(page.Messages) != 0 || page.NextCursor != "" {
			t.Fatalf("message cursor %q=%+v %v", cursor, page, err)
		}
	}
	authorizedTestPrefs(t, cache, "plugin-a", "w", "c", false, false)
	denied, err := store.AuthorizedMessages(ctx, AuthorizedMessageQuery{AllowedPlugins: []string{"plugin-a"}, PluginID: "plugin-a", WorkspaceID: "w", ConversationExtID: "c", Cursor: "malformed"})
	if err != nil || denied.Allowed || len(denied.Messages) != 0 || denied.NextCursor != "" {
		t.Fatalf("denied malformed cursor=%+v %v", denied, err)
	}
	// Search cursor validation still needs no cache access.
	store = &Store{}

	for _, cursor := range []string{"not-json", `null`, `{}`, `[]`, `["a","b"]`, `["a","b","c","d","e","f"]`, `["a","b","c","d",1]`, `["a","b",null,"d","e"]`, `["a","b","c","d",[]]`} {
		page, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Cursor: cursor})
		if err == nil || len(page.Hits) != 0 || page.NextCursor != "" {
			t.Fatalf("search cursor %q=%+v %v", cursor, page, err)
		}
	}
}

func TestAuthorizedQueryLimits(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	authorizedTestConversation(t, cache, "plugin-a", "w", "c")
	records := []wsext.CacheUpsertRecord{}
	for i := 0; i < 205; i++ {
		records = append(records, authorizedTestRecord("chat.message", "w", "c", fmt.Sprintf("m%03d", i), map[string]any{"ts_ms": i, "text_md": "needle"}))
	}
	chatUpsert(t, cache, "plugin-a", records...)
	for _, tc := range []struct{ limit, want int }{{0, 50}, {-1, 50}, {1, 1}, {200, 200}, {1000, 200}} {
		messages, err := store.AuthorizedMessages(ctx, AuthorizedMessageQuery{AllowedPlugins: []string{"plugin-a"}, PluginID: "plugin-a", WorkspaceID: "w", ConversationExtID: "c", Limit: tc.limit})
		if err != nil || !messages.Allowed || len(messages.Messages) != tc.want || messages.NextCursor == "" {
			t.Fatalf("message limit %d=%+v %v", tc.limit, messages, err)
		}
		hits, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: tc.limit})
		if err != nil || len(hits.Hits) != tc.want || hits.NextCursor == "" {
			t.Fatalf("search limit %d=%+v %v", tc.limit, hits, err)
		}
	}
}

func TestUserDisplayNamesScopesAndTombstones(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	for _, user := range []struct{ plugin, workspace, id, name string }{
		{"plugin-a", "w", "u", "Right & <name>"},
		{"plugin-a", "w", "gone", "Deleted"},
		{"plugin-a", "w", "other", "Unrequested"},
		{"plugin-a", "w2", "u", "Other workspace"},
		{"plugin-b", "w", "u", "Other plugin"},
	} {
		chatUpsert(t, cache, user.plugin, authorizedTestRecord("chat.user", user.workspace, "", user.id, map[string]any{"display_name": user.name}))
	}
	testSQL(t, cache, `UPDATE chat_users SET tombstone=1 WHERE ext_user_id='gone'`)
	ids := []string{"u", "u", "gone", "missing", "", "u' OR 1=1 --"}
	original := slices.Clone(ids)
	names, err := store.UserDisplayNames(ctx, "plugin-a", "w", ids)
	if err != nil || !reflect.DeepEqual(names, map[string]string{"u": "Right & <name>"}) || !reflect.DeepEqual(ids, original) {
		t.Fatalf("names=%+v ids=%v err=%v", names, ids, err)
	}
	tomb := authorizedTestRecord("chat.workspace", "w", "", "", nil)
	tomb.Tombstone = true
	chatUpsert(t, cache, "plugin-a", tomb)
	names, err = store.UserDisplayNames(ctx, "plugin-a", "w", ids)
	if err != nil || len(names) != 0 {
		t.Fatalf("removed workspace names=%+v %v", names, err)
	}
}

func TestAuthorizedQueriesAllowPrefsBeforeConversationMetadata(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	store := NewStore(cache)
	allowed := []string{"plugin-a"}
	authorizedTestPrefs(t, cache, "plugin-a", "w", "c", true, false)
	ok, err := store.AuthorizedConversationAllowed(ctx, allowed, "plugin-a", "w", "c")
	if err != nil || !ok {
		t.Fatalf("metadata-free allowed=%t %v", ok, err)
	}
	set, err := store.AuthorizedConversationSet(ctx, allowed, "", "")
	if err != nil || !reflect.DeepEqual(set, map[AuthorizedConversationKey]bool{{"plugin-a", "w", "c"}: true}) {
		t.Fatalf("metadata-free set=%+v %v", set, err)
	}
	q := AuthorizedMessageQuery{AllowedPlugins: allowed, PluginID: "plugin-a", WorkspaceID: "w", ConversationExtID: "c"}
	page, err := store.AuthorizedMessages(ctx, q)
	if err != nil || !page.Allowed || len(page.Messages) != 0 || page.NextCursor != "" {
		t.Fatalf("metadata-free empty messages=%+v %v", page, err)
	}
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.message", "w", "c", "m", map[string]any{"ts_ms": 1, "text_md": "needle"}))
	page, err = store.AuthorizedMessages(ctx, q)
	if err != nil || !page.Allowed || len(page.Messages) != 1 || page.Messages[0].ExtMsgID != "m" {
		t.Fatalf("metadata-free messages=%+v %v", page, err)
	}
	hits, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: allowed, Query: "needle"})
	if err != nil || len(hits.Hits) != 1 || hits.Hits[0].ExtMsgID != "m" {
		t.Fatalf("metadata-free search=%+v %v", hits, err)
	}
	rows, err := store.AuthorizedConversations(ctx, AuthorizedConversationQuery{AllowedPlugins: allowed})
	if err != nil || len(rows) != 0 {
		t.Fatalf("metadata-free list=%+v %v", rows, err)
	}
	// A real tombstone differs from absent metadata and immediately denies.
	tomb := authorizedTestRecord("chat.conversation", "w", "", "c", nil)
	tomb.Tombstone = true
	chatUpsert(t, cache, "plugin-a", tomb)
	ok, err = store.AuthorizedConversationAllowed(ctx, allowed, "plugin-a", "w", "c")
	if err != nil || ok {
		t.Fatalf("tombstone allowed=%t %v", ok, err)
	}
	set, err = store.AuthorizedConversationSet(ctx, allowed, "", "")
	if err != nil || len(set) != 0 {
		t.Fatalf("tombstone set=%+v %v", set, err)
	}
	page, err = store.AuthorizedMessages(ctx, q)
	if err != nil || page.Allowed || len(page.Messages) != 0 || page.NextCursor != "" {
		t.Fatalf("tombstone messages=%+v %v", page, err)
	}
	hits, err = store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: allowed, Query: "needle"})
	if err != nil || len(hits.Hits) != 0 || hits.NextCursor != "" {
		t.Fatalf("tombstone search=%+v %v", hits, err)
	}
}
