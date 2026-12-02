package wschat

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func TestHostPreferencesReadCursorAndProposalLifecycle(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	target := ConversationTarget{"w", "c"}
	r.handle = func(string, any, any) error {
		return &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "not supported"}
	}
	for _, cursor := range []MarkReadParams{{target, "new", 10}, {target, "old", 2}, {target, "equal", 10}} {
		got, err := s.MarkRead(ctx, "test-chat", cursor)
		if err != nil || got.LastReadExtMsgID != "new" {
			t.Fatalf("local cursor=%+v %v", got, err)
		}
	}
	if testCount(t, s.cache, "ext_records", "test-chat") != 0 {
		t.Fatal("local read fabricated adapter record")
	}
	yes, no := true, false
	if err := s.UpdatePrefs(ctx, "test-chat", target, PrefsPatch{AgentReadOptIn: &yes, PinnedLocal: &yes}); err != nil {
		t.Fatal(err)
	}
	prefs, err := s.Prefs(ctx, "test-chat", target)
	if err != nil || !prefs.AgentReadOptIn || !prefs.PinnedLocal || prefs.LocalLastReadTSMS != 10 || prefs.AllowApprovalMode {
		t.Fatalf("prefs=%+v %v", prefs, err)
	}
	input := CreateProposalInput{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c", Kind: "message", Mode: "approval", Payload: json.RawMessage(`{"text_md":"draft"}`)}
	if _, err = s.CreateProposal(ctx, input); err == nil {
		t.Fatal("approval must fail closed")
	}
	if err = s.UpdatePrefs(ctx, "test-chat", target, PrefsPatch{AllowApprovalMode: &yes}); err != nil {
		t.Fatal(err)
	}
	before := len(r.calls)
	p, err := s.CreateProposal(ctx, input)
	if err != nil || p.Status != "awaiting_owner_approval" {
		t.Fatalf("proposal=%+v %v", p, err)
	}
	if len(r.calls) != before {
		t.Fatal("proposal creation sent RPC")
	}
	var original SendParams
	if err = json.Unmarshal(p.Payload, &original); err != nil {
		t.Fatal(err)
	}
	p, err = s.EditProposal(ctx, p.ProposalID, json.RawMessage(`{"text_md":"owner edit","client_msg_id":"injected","workspace_id":"other","conversation_ext_id":"other"}`))
	if err != nil {
		t.Fatal(err)
	}
	var edited SendParams
	if err = json.Unmarshal(p.Payload, &edited); err != nil {
		t.Fatal(err)
	}
	if edited.ClientMsgID != original.ClientMsgID || edited.WorkspaceID != "w" || edited.ConversationExtID != "c" {
		t.Fatalf("edit changed binding: %+v", edited)
	}
	if err = s.UpdatePrefs(ctx, "test-chat", target, PrefsPatch{AllowApprovalMode: &no}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApproveProposal(ctx, p.ProposalID); err == nil {
		t.Fatal("approval did not recheck permission")
	}
	if len(r.calls) != before {
		t.Fatal("revoked approval sent RPC")
	}
	if err = s.UpdatePrefs(ctx, "test-chat", target, PrefsPatch{AllowApprovalMode: &yes}); err != nil {
		t.Fatal(err)
	}
	r.handle = func(string, any, any) error { return errors.New("offline") }
	p, err = s.ApproveProposal(ctx, p.ProposalID)
	if err == nil || p.Status != "failed" || p.ErrorText == "" {
		t.Fatalf("failed proposal=%+v %v", p, err)
	}
	r.handle = func(method string, in, out any) error {
		request := in.(SendParams)
		if request.ClientMsgID != original.ClientMsgID || request.TextMD != "owner edit" {
			t.Fatalf("send=%+v", request)
		}
		return reply(out, SendResult{ExtMsgID: "approved", TsMs: 20})
	}
	p, err = s.ApproveProposal(ctx, p.ProposalID)
	if err != nil || p.Status != "sent" || p.ResultExtMsgID != "approved" || p.ResolvedAtMS == 0 {
		t.Fatalf("sent=%+v %v", p, err)
	}
	before = len(r.calls)
	if _, err = s.ApproveProposal(ctx, p.ProposalID); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != before {
		t.Fatal("approved twice")
	}
	input.Mode = "draft"
	p, err = s.CreateProposal(ctx, input)
	if err != nil || p.Status != "draft_saved" {
		t.Fatalf("draft=%+v %v", p, err)
	}
	p, err = s.DismissProposal(ctx, p.ProposalID)
	if err != nil || p.Status != "dismissed" {
		t.Fatalf("dismissed=%+v %v", p, err)
	}
	if _, err = s.ApproveProposal(ctx, p.ProposalID); err == nil {
		t.Fatal("sent dismissed proposal")
	}
	list, err := s.Proposals(ctx, ProposalQuery{PluginID: "test-chat", Status: "sent"})
	if err != nil || len(list) != 1 {
		t.Fatalf("list=%+v %v", list, err)
	}
}

func TestDrawersAndRemoteReadPersistence(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	target := ConversationTarget{"w", "c"}
	chatUpsert(t, s.cache, "test-chat", chatRecord("chat.conversation", "c", map[string]any{"kind": "channel_public", "display_name": "room"}))
	r.handle = func(method string, in, out any) error {
		return reply(out, MarkReadResult{LastReadExtMsgID: "m", LastReadTsMs: 7, UnreadCount: 2, UnreadMentionCount: 1})
	}
	if _, err := s.MarkRead(ctx, "test-chat", MarkReadParams{target, "m", 7}); err != nil {
		t.Fatal(err)
	}
	chatUpsert(t, s.cache, "test-chat", chatRecord("chat.conversation", "c", map[string]any{"display_name": "renamed"}))
	rows, err := s.Conversations(ctx, ConversationQuery{PluginID: "test-chat", WorkspaceID: "w"})
	if err != nil || len(rows) != 1 || rows[0].LastReadExtMsgID != "m" || rows[0].UnreadCount != 2 {
		t.Fatalf("remote read reverted: %+v %v", rows, err)
	}
	d, err := s.CreateDrawer(ctx, Drawer{PluginID: "test-chat", Domain: "chat", Label: "Chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateDrawer(ctx, Drawer{PluginID: "test-chat", Domain: "mail", Label: "Mail"}); err != nil {
		t.Fatal(err)
	}
	label, hidden := "Renamed", true
	if err = s.UpdateDrawer(ctx, d.DrawerID, DrawerPatch{Label: &label, Hidden: &hidden}); err != nil {
		t.Fatal(err)
	}
	drawers, err := s.Drawers(ctx)
	if err != nil || len(drawers) != 2 || drawers[1].Label != label || !drawers[1].Hidden {
		t.Fatalf("drawers=%+v %v", drawers, err)
	}
	if err = s.DeleteDrawer(ctx, d.DrawerID); err != nil {
		t.Fatal(err)
	}
	r.snap.Capabilities = []string{"chat"}
	if _, err = s.CreateDrawer(ctx, Drawer{PluginID: "test-chat", Domain: "mail", Label: "Mail"}); err == nil {
		t.Fatal("unsupported drawer accepted")
	}
}

func TestMarkReadResolvesMissingTimestampBeforeRemoteCall(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	target := ConversationTarget{"w", "c"}
	chatUpsert(t, s.cache, "test-chat",
		chatRecord("chat.message", "m1", map[string]any{"ts_ms": 10}),
		chatRecord("chat.message", "m2", map[string]any{"ts_ms": 20}))
	wantID, wantTS := "m1", int64(10)
	r.handle = func(method string, in, out any) error {
		request := in.(MarkReadParams)
		if method != MethodMsgMarkRead || request.UpToExtMsgID != wantID || request.UpToTsMs != wantTS {
			t.Fatalf("remote cursor=%s %+v; want %s/%d", method, request, wantID, wantTS)
		}
		return &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "local only"}
	}
	for _, id := range []string{"m1", "m2", "m1"} {
		if id == "m2" {
			wantID, wantTS = "m2", 20
		}
		got, err := s.MarkRead(ctx, "test-chat", MarkReadParams{ConversationTarget: target, UpToExtMsgID: id})
		if err != nil || got.LastReadExtMsgID != wantID || got.LastReadTsMs != wantTS {
			t.Fatalf("resolved cursor=%+v %v; want %s/%d", got, err, wantID, wantTS)
		}
	}
	before := len(r.calls)
	if _, err := s.MarkRead(ctx, "test-chat", MarkReadParams{ConversationTarget: target, UpToExtMsgID: "uncached"}); err == nil {
		t.Fatal("unresolvable cursor accepted")
	}
	if len(r.calls) != before {
		t.Fatal("unresolvable cursor sent RPC")
	}
	prefs, err := s.Prefs(ctx, "test-chat", target)
	if err != nil || prefs.LocalLastReadExtMsgID != "m2" || prefs.LocalLastReadTSMS != 20 {
		t.Fatalf("failed resolution changed cursor: %+v %v", prefs, err)
	}
	if testCount(t, s.cache, "chat_conversations", "test-chat") != 0 {
		t.Fatal("read fabricated a conversation")
	}
}
