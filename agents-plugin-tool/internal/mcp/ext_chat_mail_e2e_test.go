package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wschat/mockadapter"
)

// Coverage gaps over the lv4-chat-mail demo fixture (ticket 261221):
// focus_mode=requested posture through the MCP propose tool (only
// background was covered), and the shared-read revocation when a
// message is moved out of an agent-opted-in folder into a folder
// without opt-in. The real supervisor/subprocess transport and the
// SSE fan-out are covered in wsdashboard/TestExtMailMockE2E*.

func TestExtChatMailE2ERequestedFocusAndNoAutoSend(t *testing.T) {
	f := newExtChatMockFixture(t, "lv4-chat-mail")
	f.prefs(t, "mock-inbox", true)
	f.expectRPC(t)

	args := extChatMockArgs("mock-inbox")
	args["text_md"] = "Requested focus body"
	args["mail_meta"] = map[string]any{"subject": "Requested subject", "to": []any{"reader@example.invalid"}}
	args["focus_mode"] = "requested"
	text, isErr := f.call(t, extChatMessageTool, args)
	if isErr {
		t.Fatalf("requested propose: %s", text)
	}
	var receipt struct {
		ProposalID string `json:"proposal_id"`
		DraftID    string `json:"draft_id"`
		Mode       string `json:"mode"`
		Status     string `json:"status"`
	}
	if err := json.Unmarshal([]byte(text), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.DraftID == "" || receipt.ProposalID != receipt.DraftID || receipt.Mode != "manual" || receipt.Status != "pending" {
		t.Fatalf("requested receipt=%+v", receipt)
	}
	// No auto-send: proposing dispatches no adapter RPC at all.
	f.expectRPC(t)

	view, err := f.host.service.GetMailDraft(context.Background(), extChatMockPlugin, mockadapter.WorkspaceID, receipt.DraftID)
	if err != nil {
		t.Fatalf("owner get requested draft: %v", err)
	}
	if !view.TabOpen || view.HasNoticeDot {
		t.Fatalf("requested posture tab_open=%v has_notice_dot=%v want open+no dot", view.TabOpen, view.HasNoticeDot)
	}
	if view.AILinkedSessionKey == "" || view.Origin != "ai" {
		t.Fatalf("requested draft link/origin=%q/%q want linked ai draft", view.AILinkedSessionKey, view.Origin)
	}

	// Contrast: background keeps the quiet notice-dot posture (the SSE
	// projection of this posture is asserted in the dashboard e2e).
	bgArgs := extChatMockArgs("mock-inbox")
	bgArgs["text_md"] = "Background focus body"
	bgArgs["mail_meta"] = map[string]any{"subject": "Background subject", "to": []any{"reader@example.invalid"}}
	bgArgs["focus_mode"] = "background"
	text, isErr = f.call(t, extChatMessageTool, bgArgs)
	if isErr {
		t.Fatalf("background propose: %s", text)
	}
	var bgReceipt struct {
		DraftID string `json:"draft_id"`
	}
	if err := json.Unmarshal([]byte(text), &bgReceipt); err != nil {
		t.Fatal(err)
	}
	bgView, err := f.host.service.GetMailDraft(context.Background(), extChatMockPlugin, mockadapter.WorkspaceID, bgReceipt.DraftID)
	if err != nil {
		t.Fatalf("owner get background draft: %v", err)
	}
	if !bgView.TabOpen || !bgView.HasNoticeDot {
		t.Fatalf("background posture tab_open=%v has_notice_dot=%v want open+dot", bgView.TabOpen, bgView.HasNoticeDot)
	}
	f.expectRPC(t)
}

func TestExtChatMailE2EMoveRevokesSharedRead(t *testing.T) {
	f := newExtChatMockFixture(t, "lv4-chat-mail")
	ctx := context.Background()
	f.prefs(t, "mock-inbox", true)

	// Search is the readability probe: threaded replies are not all
	// present on the first get_messages page, but search indexes the
	// opted-in folder's messages.
	searchHasAtlas2 := func() bool {
		text, isErr := f.call(t, extChatSearchTool, map[string]any{"query": "integration freeze"})
		if isErr {
			t.Fatalf("search probe: %s", text)
		}
		for _, hit := range parseExtChatXML(t, text).Children {
			if hit.attr("id") == "mock-mail-atlas-2" {
				return true
			}
		}
		return false
	}
	if !searchHasAtlas2() {
		t.Fatal("atlas-2 not searchable in opted-in inbox before move")
	}

	// Move the message to the archive folder, which has no agent
	// opt-in: the previously shared read must not leak through the
	// new folder, search, or conversation listing.
	if _, err := f.host.service.MailAction(ctx, extChatMockPlugin, wschat.MethodMailMove, wschat.MailActionParams{
		WorkspaceID:       mockadapter.WorkspaceID,
		ExtMsgIDs:         []string{"mock-mail-atlas-2"},
		TargetFolderExtID: "mock-archive",
	}); err != nil {
		t.Fatalf("move atlas-2 to archive: %v", err)
	}
	f.expectRPC(t, "mail/move", "cache/upsert", "sync/now")
	denial := f.refuse(t, extChatGetTool, extChatMockArgs("mock-archive"))
	for _, leaked := range []string{"mock-mail-atlas-2", "integration freeze", "mock-archive"} {
		if strings.Contains(denial, leaked) {
			t.Fatalf("post-move denial leaked %q: %s", leaked, denial)
		}
	}
	searchText, isErr := f.call(t, extChatSearchTool, map[string]any{"query": "integration freeze"})
	if isErr {
		t.Fatalf("search after move: %s", searchText)
	}
	for _, hit := range parseExtChatXML(t, searchText).Children {
		if hit.attr("id") == "mock-mail-atlas-2" {
			t.Fatalf("search leaked moved atlas-2: %+v", hit)
		}
	}
	list := f.read(t, extChatListTool, map[string]any{})
	for _, row := range list.Children {
		if row.attr("conversation") == "mock-archive" {
			t.Fatalf("list leaked unopted archive folder: %+v", row)
		}
	}
	if searchHasAtlas2() {
		t.Fatal("atlas-2 still searchable in inbox after move")
	}

	// Moving back into the opted-in inbox restores the shared read.
	if _, err := f.host.service.MailAction(ctx, extChatMockPlugin, wschat.MethodMailMove, wschat.MailActionParams{
		WorkspaceID:       mockadapter.WorkspaceID,
		ExtMsgIDs:         []string{"mock-mail-atlas-2"},
		TargetFolderExtID: "mock-inbox",
	}); err != nil {
		t.Fatalf("move atlas-2 back to inbox: %v", err)
	}
	f.expectRPC(t, "mail/move", "cache/upsert", "sync/now")
	if !searchHasAtlas2() {
		t.Fatal("atlas-2 not searchable again after move back to opted-in inbox")
	}
}
