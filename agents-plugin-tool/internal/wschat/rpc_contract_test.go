package wschat

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func rpcContractCode(t *testing.T, err error, want int) {
	t.Helper()
	var rpcErr *wsext.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != want {
		t.Fatalf("error=%v, want RPC code %d", err, want)
	}
}
func TestRPCContractCapabilityGates(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	blob, err := s.blobs.StageDirect(ctx, "test-chat", "", "text/plain", "report.txt", wsext.BlobPurposeFull, []byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	target := ConversationTarget{"w", "c"}
	message := MessageTarget{target, "m"}
	send := func(modify func(*SendParams)) func() error {
		return func() error {
			p := SendParams{ConversationTarget: target, TextMD: "hello"}
			if modify != nil {
				modify(&p)
			}
			_, err := s.Send(ctx, "test-chat", p)
			return err
		}
	}
	cases := []struct {
		name, missing string
		call          func() error
	}{
		{"send", "send", send(nil)},
		{"send thread", "threads", send(func(p *SendParams) { p.ThreadRootID = "root" })},
		{"send broadcast", "thread_broadcast", send(func(p *SendParams) { p.ThreadRootID = "root"; p.ThreadBroadcast = true })},
		{"send quote", "quoted_replies", send(func(p *SendParams) { p.ReplyToExtMsgID = "quote" })},
		{"send mentions", "mentions", send(func(p *SendParams) { p.Mentions = []Mention{{ExtUserID: "u"}} })},
		{"send attachment", "attachments_out", send(func(p *SendParams) { p.Attachments = []OutboundAttachment{{BlobID: blob.BlobID}} })},
		{"send mail", "mail", send(func(p *SendParams) { p.MailMeta = &MailMeta{Subject: "", To: []string{"x"}} })},
		{"edit", "edit", func() error {
			_, err := s.Edit(ctx, "test-chat", EditParams{MessageTarget: message, TextMD: "edit"})
			return err
		}},
		{"edit mentions", "mentions", func() error {
			_, err := s.Edit(ctx, "test-chat", EditParams{MessageTarget: message, TextMD: "edit", Mentions: []Mention{{ExtUserID: "u"}}})
			return err
		}},
		{"delete", "delete", func() error { _, err := s.Delete(ctx, "test-chat", message); return err }},
		{"react", "reactions", func() error {
			_, err := s.React(ctx, "test-chat", ReactParams{MessageTarget: message, Emoji: "+1", Action: "add"})
			return err
		}},
		{"users search", "user_directory", func() error {
			_, err := s.UsersSearch(ctx, "test-chat", UsersSearchParams{WorkspaceID: "w", Query: "x"})
			return err
		}},
		{"org requires directory fallback", "all", func() error { _, err := s.FetchOrgTree(ctx, "test-chat", OrgTreeParams{WorkspaceID: "w"}); return err }},
		{"members", "member_roster", func() error {
			_, err := s.Members(ctx, "test-chat", MembersParams{ConversationTarget: target})
			return err
		}},
		{"open dm", "open_dm", func() error {
			_, err := s.OpenDM(ctx, "test-chat", OpenDMParams{WorkspaceID: "w", ExtUserIDs: []string{"u"}})
			return err
		}},
		{"open group", "mpim", func() error {
			_, err := s.OpenDM(ctx, "test-chat", OpenDMParams{WorkspaceID: "w", ExtUserIDs: []string{"u", "v"}})
			return err
		}},
		{"history", "sync_backfill", func() error {
			_, err := s.HistoryFetch(ctx, "test-chat", wsext.HistoryFetchParams{WorkspaceID: "w", ConversationExtID: "c"})
			return err
		}},
		{"remote search", "search_remote", func() error {
			_, err := s.SearchRemote(ctx, "test-chat", RemoteSearchParams{Query: "word"})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r.calls = nil
			r.snap.Capabilities = slices.DeleteFunc(CapabilityNames(), func(cap string) bool { return tc.missing == "all" || cap == tc.missing })
			rpcContractCode(t, tc.call(), wsext.JSONRPCMethodNotFound)
			if len(r.calls) != 0 {
				t.Fatalf("unsupported RPC reached adapter: %v", r.calls)
			}
			if testCount(t, s.cache, "chat_messages", "test-chat") != 0 {
				t.Fatal("rejected send created optimistic row")
			}
		})
	}
}
func TestRPCContractLimitsAndArguments(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	target := ConversationTarget{"w", "c"}
	message := MessageTarget{target, "m"}
	blob, err := s.blobs.StageDirect(ctx, "test-chat", "", "text/plain", "report.txt", wsext.BlobPurposeFull, []byte("12345678"))
	if err != nil {
		t.Fatal(err)
	}
	send := func(p SendParams) error { _, err := s.Send(ctx, "test-chat", p); return err }
	base := func() SendParams { return SendParams{ConversationTarget: target, TextMD: "text"} }
	cases := []struct {
		name   string
		limits wsext.AdapterLimits
		call   func() error
	}{
		{"send UTF8 bytes", wsext.AdapterLimits{MaxTextBytes: 3}, func() error { p := base(); p.TextMD = "\u00e9\u00e9"; return send(p) }},
		{"edit UTF8 bytes", wsext.AdapterLimits{MaxTextBytes: 3}, func() error {
			_, err := s.Edit(ctx, "test-chat", EditParams{MessageTarget: message, TextMD: "\u00e9\u00e9"})
			return err
		}},
		{"attachment count", wsext.AdapterLimits{MaxAttachmentsPerMsg: 1}, func() error {
			p := base()
			p.Attachments = []OutboundAttachment{{BlobID: blob.BlobID}, {BlobID: blob.BlobID}}
			return send(p)
		}},
		{"attachment canonical size", wsext.AdapterLimits{MaxAttachmentBytes: 7}, func() error {
			p := base()
			p.Attachments = []OutboundAttachment{{BlobID: blob.BlobID, SizeBytes: 1}}
			return send(p)
		}},
		{"supported reactions", wsext.AdapterLimits{SupportedReactions: []string{"+1"}}, func() error {
			_, err := s.React(ctx, "test-chat", ReactParams{MessageTarget: message, Emoji: "other", Action: "add"})
			return err
		}},
		{"empty send", wsext.AdapterLimits{}, func() error { return send(SendParams{ConversationTarget: target}) }},
		{"missing send workspace", wsext.AdapterLimits{}, func() error { p := base(); p.WorkspaceID = ""; return send(p) }},
		{"broadcast root missing", wsext.AdapterLimits{}, func() error { p := base(); p.ThreadBroadcast = true; return send(p) }},
		{"empty edit", wsext.AdapterLimits{}, func() error { _, err := s.Edit(ctx, "test-chat", EditParams{MessageTarget: message}); return err }},
		{"pending delete", wsext.AdapterLimits{}, func() error { _, err := s.Delete(ctx, "test-chat", MessageTarget{target, "pending:x"}); return err }},
		{"reaction action", wsext.AdapterLimits{}, func() error {
			_, err := s.React(ctx, "test-chat", ReactParams{MessageTarget: message, Emoji: "+1", Action: "set"})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r.calls = nil
			r.snap.Limits = tc.limits
			rpcContractCode(t, tc.call(), wsext.JSONRPCInvalidParams)
			if len(r.calls) != 0 {
				t.Fatalf("invalid request reached adapter: %v", r.calls)
			}
		})
	}
}

func TestRPCContractMailArchiveStreamNegotiation(t *testing.T) {
	if !slices.Contains(CapabilityNames(), wsext.CapabilityMailArchiveStream) {
		t.Fatal("CapabilityNames missing mail_archive_stream")
	}
	both, err := ParseCapabilities([]string{"mail", wsext.CapabilityMailArchiveStream}, wsext.AdapterLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if err := both.Require("mail", "mail_archive_stream"); err != nil {
		t.Fatalf("mail+mail_archive_stream rejected: %v", err)
	}
	legacy, err := ParseCapabilities([]string{"mail"}, wsext.AdapterLimits{})
	if err != nil {
		t.Fatal(err)
	}
	rpcContractCode(t, legacy.Require("mail", "mail_archive_stream"), wsext.JSONRPCMethodNotFound)
	streamOnly, err := ParseCapabilities([]string{wsext.CapabilityMailArchiveStream}, wsext.AdapterLimits{})
	if err != nil {
		t.Fatal(err)
	}
	rpcContractCode(t, streamOnly.Require("mail", "mail_archive_stream"), wsext.JSONRPCMethodNotFound)
	// The wire capability constants agree with the names the service gates on.
	if wsext.CapabilityMail != "mail" || wsext.CapabilityMailArchiveStream != "mail_archive_stream" {
		t.Fatalf("capability constants drifted: %q %q", wsext.CapabilityMail, wsext.CapabilityMailArchiveStream)
	}
	if wsext.MethodMailArchiveBlobPrepare != "mail/archive_blob_prepare" ||
		wsext.MethodMailArchiveBlobCommit != "mail/archive_blob_commit" {
		t.Fatal("mail archive method names drifted")
	}
}

func TestRPCContractDirectoryClampingAndCaching(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	// users/get is cache-miss hydration and requires no advertised capability.
	r.snap.Capabilities = []string{}
	r.handle = func(method string, in, out any) error {
		if method != MethodUsersGet || !reflect.DeepEqual(in, UsersGetParams{WorkspaceID: "w", ExtUserIDs: []string{"u", "missing"}}) {
			t.Fatalf("get request %s %+v", method, in)
		}
		return reply(out, UsersGetResult{Users: []UserProfile{{WorkspaceID: "w", ExtUserID: "u", DisplayName: "Hydrated", Department: "Engineering"}}, MissingIDs: []string{"missing"}})
	}
	got, err := s.UsersGet(ctx, "test-chat", UsersGetParams{WorkspaceID: "w", ExtUserIDs: []string{"u", "missing"}})
	if err != nil || len(got.Users) != 1 || !reflect.DeepEqual(got.MissingIDs, []string{"missing"}) {
		t.Fatalf("get=%+v err=%v", got, err)
	}
	r.snap.Capabilities = CapabilityNames()
	for _, limits := range []struct{ input, want int }{{0, 25}, {-1, 1}, {1000, 100}} {
		t.Run(fmt.Sprintf("search limit %d", limits.input), func(t *testing.T) {
			next := "next"
			r.handle = func(method string, in, out any) error {
				p, ok := in.(UsersSearchParams)
				if method != MethodUsersSearch || !ok || p.WorkspaceID != "w" || p.Query != "needle" || p.Department != "Engineering" || p.Limit != limits.want || p.Cursor != "cursor" {
					t.Fatalf("search request %s %+v", method, in)
				}
				return reply(out, UsersSearchResult{Users: []UserProfile{{WorkspaceID: "w", ExtUserID: "search", DisplayName: "Found", Department: "Engineering"}}, NextCursor: &next})
			}
			result, err := s.UsersSearch(ctx, "test-chat", UsersSearchParams{WorkspaceID: "w", Query: "needle", Department: "Engineering", Limit: limits.input, Cursor: "cursor"})
			if err != nil || len(result.Users) != 1 || result.NextCursor == nil || *result.NextCursor != "next" {
				t.Fatalf("search=%+v err=%v", result, err)
			}
		})
	}
	users, err := s.Users(ctx, UserQuery{PluginID: "test-chat", WorkspaceID: "w", Department: "Engineering"})
	if err != nil || len(users) != 2 {
		t.Fatalf("cached users=%+v err=%v", users, err)
	}
	for _, id := range []string{"u", "search"} {
		rec, found, err := s.cache.GetRecord(ctx, "test-chat", "chat.user", map[string]any{"workspace_id": "w", "ext_user_id": id})
		if err != nil || !found || rec.Tombstone {
			t.Fatalf("raw cache %s=%+v %t %v", id, rec, found, err)
		}
	}
}

func TestRPCContractRosterAndOpenDMCaching(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	target := ConversationTarget{"w", "c"}
	for _, limit := range []struct{ input, want int }{{0, 100}, {-1, 1}, {1000, 500}} {
		r.handle = func(method string, in, out any) error {
			p, ok := in.(MembersParams)
			if method != MethodConversationMembers || !ok || p.ConversationTarget != target || p.Limit != limit.want || p.Cursor != "cursor" {
				t.Fatalf("members request %s %+v", method, in)
			}
			return reply(out, MembersResult{Members: []Member{{ExtUserID: "u", Role: "member", JoinedAtMs: 2}}, Users: []UserProfile{{WorkspaceID: "w", ExtUserID: "u", DisplayName: "Roster member"}}, TotalCount: 1})
		}
		got, err := s.Members(ctx, "test-chat", MembersParams{ConversationTarget: target, Cursor: "cursor", Limit: limit.input})
		if err != nil || len(got.Members) != 1 || got.TotalCount != 1 || got.Members[0].JoinedAtMs != 2 {
			t.Fatalf("members=%+v err=%v", got, err)
		}
	}
	users, err := s.Users(ctx, UserQuery{PluginID: "test-chat", WorkspaceID: "w", IDs: []string{"u"}})
	if err != nil || len(users) != 1 || users[0].DisplayName != "Roster member" {
		t.Fatalf("roster cached=%+v err=%v", users, err)
	}
	for _, ids := range [][]string{{"u"}, {"u", "v"}} {
		kind := "dm"
		if len(ids) > 1 {
			kind = "mpim"
		}
		r.handle = func(method string, in, out any) error {
			p, ok := in.(OpenDMParams)
			if method != MethodConversationOpenDM || !ok || p.WorkspaceID != "w" || !reflect.DeepEqual(p.ExtUserIDs, ids) {
				t.Fatalf("open request %s %+v", method, in)
			}
			return reply(out, OpenDMResult{Conversation: ConversationRecord{WorkspaceID: "w", ConvID: kind, Kind: kind, DisplayName: "Room " + kind, LastActivityTsMs: 7, MemberCount: int64(len(ids) + 1)}})
		}
		result, err := s.OpenDM(ctx, "test-chat", OpenDMParams{WorkspaceID: "w", ExtUserIDs: ids})
		if err != nil || result.Conversation.ConvID != kind {
			t.Fatalf("open=%+v err=%v", result, err)
		}
		rec, found, err := s.cache.GetRecord(ctx, "test-chat", "chat.conversation", map[string]any{"workspace_id": "w", "conv_id": kind})
		if err != nil || !found || rec.Data["kind"] != kind {
			t.Fatalf("open cached=%+v %t %v", rec, found, err)
		}
	}
	rooms, err := s.Conversations(ctx, ConversationQuery{PluginID: "test-chat", WorkspaceID: "w"})
	if err != nil || len(rooms) != 2 {
		t.Fatalf("room projections=%+v err=%v", rooms, err)
	}
}

func TestRPCContractInvalidDirectoryAndCoreRequests(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprint(i)
	}
	cases := []struct {
		name string
		call func() error
	}{
		{"get over 100", func() error { _, err := s.UsersGet(ctx, "test-chat", UsersGetParams{ExtUserIDs: many}); return err }},
		{"get no IDs", func() error { _, err := s.UsersGet(ctx, "test-chat", UsersGetParams{}); return err }},
		{"get empty ID", func() error {
			_, err := s.UsersGet(ctx, "test-chat", UsersGetParams{ExtUserIDs: []string{""}})
			return err
		}},
		{"open over 32", func() error { _, err := s.OpenDM(ctx, "test-chat", OpenDMParams{ExtUserIDs: many[:33]}); return err }},
		{"open no IDs", func() error { _, err := s.OpenDM(ctx, "test-chat", OpenDMParams{}); return err }},
		{"members missing workspace", func() error {
			_, err := s.Members(ctx, "test-chat", MembersParams{ConversationTarget: ConversationTarget{ConversationExtID: "c"}})
			return err
		}},
		{"sync missing workspace", func() error { return s.SyncNow(ctx, "test-chat", wsext.SyncNowParams{ConversationExtID: "c"}) }},
		{"history missing target", func() error { _, err := s.HistoryFetch(ctx, "test-chat", wsext.HistoryFetchParams{}); return err }},
		{"history direction", func() error {
			_, err := s.HistoryFetch(ctx, "test-chat", wsext.HistoryFetchParams{WorkspaceID: "w", ConversationExtID: "c", Direction: "sideways"})
			return err
		}},
		{"search empty query", func() error { _, err := s.SearchRemote(ctx, "test-chat", RemoteSearchParams{Query: " "}); return err }},
		{"search domain", func() error {
			_, err := s.SearchRemote(ctx, "test-chat", RemoteSearchParams{Query: "x", Domain: "unknown"})
			return err
		}},
		{"search missing workspace", func() error {
			_, err := s.SearchRemote(ctx, "test-chat", RemoteSearchParams{Query: "x", ConversationExtID: "c"})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r.calls = nil
			rpcContractCode(t, tc.call(), wsext.JSONRPCInvalidParams)
			if len(r.calls) > 0 {
				t.Fatalf("invalid request reached adapter: %v", r.calls)
			}
		})
	}
}

func TestRPCContractOrgSnapshotsAndFallback(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	chatUpsert(t, s.cache, "test-chat",
		chatRecord("chat.org_node", "old", map[string]any{"display_name": "Old"}),
		chatRecord("chat.org_node", "sibling", map[string]any{"display_name": "Sibling"}))
	other := chatRecord("chat.org_node", "other", map[string]any{"display_name": "Other workspace"})
	other.Key["workspace_id"] = "other"
	chatUpsert(t, s.cache, "test-chat", other)
	response := OrgTreeResult{}
	request := OrgTreeParams{WorkspaceID: "w"}
	r.handle = func(method string, in, out any) error {
		if method != MethodOrgTree || !reflect.DeepEqual(in, request) {
			t.Fatalf("org request %s %+v", method, in)
		}
		return reply(out, response)
	}
	requireNodes := func(want ...string) {
		t.Helper()
		view, err := s.OrgTree(ctx, "test-chat", "w", true)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, node := range view.Nodes {
			got = append(got, node.OrgNodeExtID)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("nodes=%v want=%v", got, want)
		}
	}
	// A rooted response is a delta even when the adapter labels it a snapshot.
	request.RootOrgNodeExtID = "old"
	response = OrgTreeResult{Snapshot: true, Nodes: []OrgNodeRecord{{WorkspaceID: "w", OrgNodeExtID: "rooted", DisplayName: "Rooted"}}}
	if _, err := s.FetchOrgTree(ctx, "test-chat", request); err != nil {
		t.Fatal(err)
	}
	requireNodes("old", "sibling", "rooted")
	// An unrooted response without snapshot=true is also a delta.
	request.RootOrgNodeExtID = ""
	response = OrgTreeResult{Nodes: []OrgNodeRecord{{WorkspaceID: "w", OrgNodeExtID: "incremental", DisplayName: "Incremental"}}}
	if _, err := s.FetchOrgTree(ctx, "test-chat", request); err != nil {
		t.Fatal(err)
	}
	requireNodes("old", "sibling", "rooted", "incremental")
	response = OrgTreeResult{Snapshot: true, Nodes: []OrgNodeRecord{{WorkspaceID: "w", OrgNodeExtID: "full", DisplayName: "Full"}}, Users: []UserProfile{{WorkspaceID: "w", ExtUserID: "native", DisplayName: "Native member", OrgNodeExtID: "full", Department: "Engineering"}}}
	view, err := s.FetchOrgTree(ctx, "test-chat", request)
	if err != nil || view.FallbackMode != "native" || len(view.Users) != 1 {
		t.Fatalf("native=%+v err=%v", view, err)
	}
	requireNodes("full")
	otherView, err := s.OrgTree(ctx, "test-chat", "other", true)
	if err != nil || len(otherView.Nodes) != 1 || otherView.Nodes[0].OrgNodeExtID != "other" {
		t.Fatalf("other workspace=%+v err=%v", otherView, err)
	}
	old, found, err := s.cache.GetRecord(ctx, "test-chat", "chat.org_node", map[string]any{"workspace_id": "w", "org_node_ext_id": "old"})
	if err != nil || !found || !old.Tombstone {
		t.Fatalf("unlisted source=%+v %t %v", old, found, err)
	}
	response = OrgTreeResult{Snapshot: true}
	if _, err := s.FetchOrgTree(ctx, "test-chat", request); err != nil {
		t.Fatal(err)
	}
	view, err = s.OrgTree(ctx, "test-chat", "w", true)
	if err != nil || len(view.Nodes) != 0 {
		t.Fatalf("empty snapshot=%+v err=%v", view, err)
	}
	// An unexpected workspace must fail before any returned node is persisted.
	response = OrgTreeResult{Nodes: []OrgNodeRecord{{WorkspaceID: "unexpected", OrgNodeExtID: "bad", DisplayName: "Bad"}}}
	_, err = s.FetchOrgTree(ctx, "test-chat", request)
	rpcContractCode(t, err, wsext.JSONRPCInvalidParams)
	r.calls = nil
	r.snap.Capabilities = []string{"user_directory"}
	r.handle = func(method string, in, out any) error { t.Fatalf("fallback called adapter: %s", method); return nil }
	chatUpsert(t, s.cache, "test-chat", chatRecord("chat.user", "second", map[string]any{"display_name": "Second", "department": "Engineering"}), chatRecord("chat.user", "third", map[string]any{"display_name": "Third", "department": "Sales"}))
	view, err = s.FetchOrgTree(ctx, "test-chat", OrgTreeParams{WorkspaceID: "w"})
	if err != nil || view.FallbackMode != "department_group" || len(view.Nodes) != 2 || len(view.Users) != 3 || len(r.calls) != 0 {
		t.Fatalf("fallback=%+v err=%v calls=%v", view, err, r.calls)
	}
	if view.Nodes[0].DisplayName != "Engineering" || view.Nodes[0].MemberCount != 2 || view.Nodes[1].DisplayName != "Sales" {
		t.Fatalf("departments=%+v", view.Nodes)
	}
}

func TestRPCContractCoreWorkspaceAndLimits(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	for _, p := range []wsext.SyncNowParams{{}, {WorkspaceID: "w"}, {WorkspaceID: "w", ConversationExtID: "c"}} {
		r.handle = func(method string, in, out any) error {
			if method != wsext.MethodSyncNow || !reflect.DeepEqual(in, p) {
				t.Fatalf("sync request %s %+v want=%+v", method, in, p)
			}
			return nil
		}
		if err := s.SyncNow(ctx, "test-chat", p); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		input, want              int
		direction, wantDirection string
	}{{0, 50, "", "older"}, {-1, 1, "older", "older"}, {1000, 200, "newer", "newer"}} {
		r.handle = func(method string, in, out any) error {
			p, ok := in.(wsext.HistoryFetchParams)
			if method != wsext.MethodHistoryFetch || !ok || p.WorkspaceID != "w" || p.ConversationExtID != "c" || p.Cursor != "history-cursor" || p.Limit != tc.want || p.Direction != tc.wantDirection {
				t.Fatalf("history request %s %+v", method, in)
			}
			next := "history-next"
			return reply(out, wsext.HistoryFetchResult{NextCursor: &next, Fetched: 3})
		}
		result, err := s.HistoryFetch(ctx, "test-chat", wsext.HistoryFetchParams{WorkspaceID: "w", ConversationExtID: "c", Cursor: "history-cursor", Limit: tc.input, Direction: tc.direction})
		if err != nil || result.Fetched != 3 || result.NextCursor == nil || *result.NextCursor != "history-next" {
			t.Fatalf("history=%+v err=%v", result, err)
		}
	}
	// Blob forwarding retains the supervisor's lazy dedup seam without a feature gate.
	r.snap.Capabilities = []string{}
	r.handle = func(method string, in, out any) error {
		if method != wsext.MethodBlobFetch || !reflect.DeepEqual(in, wsext.BlobFetchParams{ExtRef: "ref", Purpose: wsext.BlobPurposeAvatar}) {
			t.Fatalf("blob request %s %+v", method, in)
		}
		return reply(out, wsext.BlobFetchResult{BlobID: "resolved"})
	}
	blob, err := s.BlobFetch(ctx, "test-chat", "ref", wsext.BlobPurposeAvatar)
	if err != nil || blob.BlobID != "resolved" {
		t.Fatalf("blob=%+v err=%v", blob, err)
	}
	r.handle = func(method string, in, out any) error {
		if method != MethodMsgMarkRead {
			t.Fatalf("unexpected method %s", method)
		}
		return &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "unsupported"}
	}
	cursor, err := s.MarkRead(ctx, "test-chat", MarkReadParams{ConversationTarget: ConversationTarget{"w", "c"}, UpToExtMsgID: "m", UpToTsMs: 4})
	if err != nil || cursor.LastReadExtMsgID != "m" || cursor.LastReadTsMs != 4 {
		t.Fatalf("local-only mark=%+v err=%v", cursor, err)
	}
	if testCount(t, s.cache, "ext_records", "test-chat") != 0 {
		t.Fatal("local-only mark fabricated adapter record")
	}
}

func TestRPCContractRemoteSearchTypedAndClamped(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	for _, tc := range []struct{ input, want int }{{0, 25}, {-1, 1}, {1000, 100}} {
		r.handle = func(method string, in, out any) error {
			p, ok := in.(RemoteSearchParams)
			if method != MethodSearchRemote || !ok || p.WorkspaceID != "w" || p.ConversationExtID != "c" || p.Query != "query" || p.Domain != "mail" || p.Cursor != "cursor" || p.Limit != tc.want {
				t.Fatalf("remote request %s %+v", method, in)
			}
			next := "next"
			return reply(out, RemoteSearchResult{Hits: []RemoteHit{{WorkspaceID: "w", ConvID: "c", ExtMsgID: "hit", TsMs: 9, SenderExtID: "u", Snippet: "preview", Message: map[string]any{"text_md": "remote body"}}}, NextCursor: &next})
		}
		result, err := s.SearchRemote(ctx, "test-chat", RemoteSearchParams{WorkspaceID: "w", ConversationExtID: "c", Query: "query", Domain: "mail", Cursor: "cursor", Limit: tc.input})
		if err != nil || len(result.Hits) != 1 || result.Hits[0].TsMs != 9 || result.Hits[0].Message["text_md"] != "remote body" || result.NextCursor == nil || *result.NextCursor != "next" {
			t.Fatalf("remote result=%+v err=%v", result, err)
		}
	}
}

func TestRPCContractAttachmentOnlyAndExactByteBoundary(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	blob, err := s.blobs.StageDirect(ctx, "test-chat", "", "text/plain", "report.txt", wsext.BlobPurposeFull, []byte("12345678"))
	if err != nil {
		t.Fatal(err)
	}
	r.snap.Limits = wsext.AdapterLimits{MaxTextBytes: 4, MaxAttachmentBytes: 8, MaxAttachmentsPerMsg: 1}
	r.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			t.Fatalf("method=%s", method)
		}
		p := in.(SendParams)
		if p.TextMD != "" || len(p.Attachments) != 1 || p.Attachments[0].SizeBytes != 8 || p.Attachments[0].Filename != "report.txt" || p.Attachments[0].MIME != "text/plain" || p.Attachments[0].Path == "" || p.Attachments[0].Path == "untrusted" {
			t.Fatalf("canonical attachment=%+v", p)
		}
		return reply(out, SendResult{ExtMsgID: "sent", TsMs: 1})
	}
	if _, err := s.Send(ctx, "test-chat", SendParams{ConversationTarget: ConversationTarget{"w", "c"}, ClientMsgID: "attachment-only", Attachments: []OutboundAttachment{{BlobID: blob.BlobID, Path: "untrusted", SizeBytes: 1}}}); err != nil {
		t.Fatal(err)
	}
	r.handle = func(method string, in, out any) error {
		if method != MethodMsgEdit || len(in.(EditParams).TextMD) != 4 {
			t.Fatalf("edit request %s %+v", method, in)
		}
		return reply(out, EditResult{ExtMsgID: "sent", EditedTsMs: 2})
	}
	if _, err := s.Edit(ctx, "test-chat", EditParams{MessageTarget: MessageTarget{ConversationTarget{"w", "c"}, "sent"}, TextMD: "\u00e9\u00e9"}); err != nil {
		t.Fatal(err)
	}
	msg, found, err := s.Message(ctx, "test-chat", "w", "c", "sent")
	if err != nil || !found || msg.TextMD != "\u00e9\u00e9" || len(msg.Attachments) != 1 {
		t.Fatalf("stored message=%+v %t %v", msg, found, err)
	}
}

func TestRPCContractCapabilityAndLimitParsing(t *testing.T) {
	caps, err := ParseCapabilities([]string{"user_directory", "future_option"}, wsext.AdapterLimits{})
	if err != nil || !caps["future_option"] || !caps.OrgFallback() || caps.AllowsEphemeral("typing") {
		t.Fatalf("caps=%+v err=%v", caps, err)
	}
	for _, bad := range [][]string{{""}, {" chat"}, {"chat "}} {
		_, err := ParseCapabilities(bad, wsext.AdapterLimits{})
		rpcContractCode(t, err, wsext.JSONRPCInvalidParams)
	}
	for _, tc := range []struct{ cap, kind string }{{"typing", "typing"}, {"presence", "presence"}, {"read_receipts", "read_cursor_live"}} {
		caps, err := ParseCapabilities([]string{tc.cap}, wsext.AdapterLimits{})
		if err != nil || !caps.AllowsEphemeral(tc.kind) || caps.AllowsEphemeral("unknown") {
			t.Fatalf("ephemeral %s=%+v err=%v", tc.cap, caps, err)
		}
	}
	s, r := serviceFixture(t)
	for _, limits := range []wsext.AdapterLimits{{MaxTextBytes: -1}, {MaxAttachmentsPerMsg: -1}, {MaxAttachmentBytes: -1}} {
		r.calls = nil
		r.snap.Limits = limits
		_, err := s.UsersGet(context.Background(), "test-chat", UsersGetParams{WorkspaceID: "w", ExtUserIDs: []string{"u"}})
		rpcContractCode(t, err, wsext.JSONRPCInvalidParams)
		if len(r.calls) != 0 {
			t.Fatalf("invalid negotiated limits reached adapter: %v", r.calls)
		}
	}
}
