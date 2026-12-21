package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Legacy mail proposal alias: propose_message (CreateProposal) against
// a live mail_folder target creates a linked AI mail draft and returns
// {proposal_id == draft_id, mode:"manual", status:"pending"} with no
// chat_proposals row; lookup/edit/dismiss/approve by that id resolve to
// the same draft, approve delegating to the human-only draft send.

func mailProposalFixture(t *testing.T) (*Service, *serviceRuntime, *mailDraftEventCapture) {
	t.Helper()
	svc, runtime, cache, _, capture := mailDraftFixture(t)
	ctx := context.Background()
	upsertBatch(ctx, t, cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", true, false)
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "sent", true, false)
	capture.kinds = nil
	capture.payload = nil
	return svc, runtime, capture
}

func mailAliasSendParams(text string, meta *MailMeta) json.RawMessage {
	raw, err := json.Marshal(SendParams{TextMD: text, MailMeta: meta})
	if err != nil {
		panic(err)
	}
	return raw
}

func createMailAlias(t *testing.T, svc *Service, in CreateProposalInput) Proposal {
	t.Helper()
	p, err := svc.CreateProposal(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateProposal(mail): %v", err)
	}
	return p
}

func mailAliasInput(payload json.RawMessage) CreateProposalInput {
	return CreateProposalInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", ConversationExtID: "inbox",
		Kind: "message", Mode: "draft", Payload: payload,
		ProposerSessionKey: "sess-1", RequireAgentReadOptIn: true,
	}
}

func TestMailProposalAliasLifecycleWithHeaders(t *testing.T) {
	svc, runtime, capture := mailProposalFixture(t)
	ctx := context.Background()

	p := createMailAlias(t, svc, mailAliasInput(mailAliasSendParams("hello body", &MailMeta{
		Subject: "Quarterly", To: []string{"reader@example.invalid"}, CC: []string{"cc@example.invalid"},
	})))
	if p.ProposalID == "" || p.ProposalID != p.DraftID || p.Mode != "manual" || p.Status != "pending" {
		t.Fatalf("alias receipt = %+v, want proposal_id==draft_id manual/pending", p)
	}
	if n := testCount(t, svc.cache, "chat_proposals", mailTestPlugin); n != 0 {
		t.Fatalf("mail alias created %d chat_proposals rows, want 0", n)
	}
	// The alias never enters the Chat tray and publishes no proposal.*
	// event (and no draft body/session in the mail.draft.* event).
	if list, err := svc.Proposals(ctx, ProposalQuery{PluginID: mailTestPlugin}); err != nil || len(list) != 0 {
		t.Fatalf("tray list = %+v err=%v, want empty", list, err)
	}
	joined := strings.Join(capture.kinds, ",")
	if strings.Contains(joined, "proposal.") || !strings.Contains(joined, "mail.draft.created") {
		t.Fatalf("events = %q, want mail.draft.created only", joined)
	}
	if payload := capture.payloadJSON(); strings.Contains(payload, "hello body") || strings.Contains(payload, "sess-1") {
		t.Fatalf("draft event leaked content/session: %s", payload)
	}

	draft, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", p.DraftID)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Origin != "ai" || draft.AILinkedSessionKey != "sess-1" || draft.SourceConversationExtID != "inbox" ||
		draft.Subject != "Quarterly" || draft.Body != "hello body" || len(draft.To) != 1 || len(draft.CC) != 1 {
		t.Fatalf("linked draft = %+v", draft)
	}

	// Lookup by alias id: pending/manual, and never the session key.
	got, err := svc.Proposal(ctx, p.ProposalID)
	if err != nil || got.ProposalID != p.DraftID || got.Mode != "manual" || got.Status != "pending" ||
		got.ProposerSessionKey != "" || got.ConversationExtID != "inbox" {
		t.Fatalf("alias lookup = %+v err=%v", got, err)
	}
	if raw, _ := json.Marshal(got); strings.Contains(string(raw), "sess-1") {
		t.Fatalf("alias lookup leaked session key: %s", raw)
	}

	// Legacy edit by alias id updates the same draft (headers included).
	edited, err := svc.EditProposal(ctx, p.ProposalID, mailAliasSendParams("edited body", &MailMeta{
		Subject: "Edited subject", To: []string{"other@example.invalid"},
	}))
	if err != nil || edited.Status != "pending" || edited.Mode != "manual" {
		t.Fatalf("alias edit = %+v err=%v", edited, err)
	}
	draft, err = svc.GetMailDraft(ctx, mailTestPlugin, "w", p.DraftID)
	if err != nil || draft.Body != "edited body" || draft.Subject != "Edited subject" || draft.Revision != 2 {
		t.Fatalf("edited draft = %+v err=%v", draft, err)
	}
	// Text-only legacy edit keeps existing headers.
	if _, err := svc.EditProposal(ctx, p.ProposalID, json.RawMessage(`{"text_md":"body v3"}`)); err != nil {
		t.Fatalf("text-only alias edit: %v", err)
	}
	draft, err = svc.GetMailDraft(ctx, mailTestPlugin, "w", p.DraftID)
	if err != nil || draft.Body != "body v3" || draft.Subject != "Edited subject" {
		t.Fatalf("text-only edited draft = %+v err=%v", draft, err)
	}

	// Legacy human approve delegates to the human-only draft send.
	var sent []SendParams
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		sent = append(sent, params)
		return reply(out, SendResult{ExtMsgID: "srv-9", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}
	approved, err := svc.ApproveProposal(ctx, p.ProposalID)
	if err != nil || approved.Status != "sent" || approved.ResultExtMsgID != "srv-9" || approved.DraftID != p.DraftID {
		t.Fatalf("alias approve = %+v err=%v", approved, err)
	}
	if len(sent) != 1 || sent[0].MailMeta == nil || sent[0].MailMeta.Subject != "Edited subject" ||
		sent[0].TextMD != "body v3" || sent[0].ConversationExtID != "sent" {
		t.Fatalf("adapter sends = %+v", sent)
	}
	if n := testCount(t, svc.cache, "chat_proposals", mailTestPlugin); n != 0 {
		t.Fatalf("alias approve created chat rows: %d", n)
	}
	// Durable idempotent retry: same result, no second adapter send.
	again, err := svc.ApproveProposal(ctx, p.ProposalID)
	if err != nil || again.Status != "sent" || again.ResultExtMsgID != "srv-9" || len(sent) != 1 {
		t.Fatalf("alias re-approve = %+v err=%v sends=%d", again, err, len(sent))
	}
	// Settled alias stays resolvable; edits refuse without resurrecting.
	settled, err := svc.Proposal(ctx, p.ProposalID)
	if err != nil || settled.Status != "sent" || settled.ProposerSessionKey != "" {
		t.Fatalf("settled lookup = %+v err=%v", settled, err)
	}
	if _, err := svc.EditProposal(ctx, p.ProposalID, json.RawMessage(`{"text_md":"too late"}`)); err == nil || !strings.Contains(err.Error(), "already resolved") {
		t.Fatalf("edit after send = %v, want already resolved", err)
	}
}

// CreateProposalInput.MailMeta attaches only under the service's one
// live mailFolderRole decision: an archived opt-in mail folder still
// routes to a linked draft with headers intact (archived rows remain
// readable), while an ordinary chat target strips mail_meta (input
// or payload-embedded) so it never persists in a chat proposal.
func TestMailProposalArchivedFolderInputMailMetaAndChatStrip(t *testing.T) {
	svc, _, _ := mailProposalFixture(t)
	ctx := context.Background()

	testSQL(t, svc.cache, `UPDATE chat_conversations SET is_archived=1 WHERE plugin_id=? AND workspace_ext_id='w' AND conversation_ext_id='inbox'`, mailTestPlugin)
	in := mailAliasInput(mailAliasSendParams("archived body", nil))
	in.MailMeta = &MailMeta{Subject: "Archived subject", To: []string{"reader@example.invalid"}}
	p := createMailAlias(t, svc, in)
	if p.DraftID == "" || p.ProposalID != p.DraftID {
		t.Fatalf("archived alias = %+v, want draft alias", p)
	}
	if n := testCount(t, svc.cache, "chat_proposals", mailTestPlugin); n != 0 {
		t.Fatalf("archived mail alias created %d chat_proposals rows, want 0", n)
	}
	draft, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", p.DraftID)
	if err != nil || draft.Subject != "Archived subject" || draft.Body != "archived body" || len(draft.To) != 1 {
		t.Fatalf("archived draft lost input headers: %+v err=%v", draft, err)
	}

	chatUpsert(t, svc.cache, mailTestPlugin, chatRecord("chat.conversation", "chat-1", map[string]any{"kind": "channel_public", "display_name": "Chat"}))
	authorizedTestPrefs(t, svc.cache, mailTestPlugin, "w", "chat-1", true, false)
	chatIn := mailAliasInput(mailAliasSendParams("chat body", &MailMeta{Subject: "Must not persist"}))
	chatIn.ConversationExtID = "chat-1"
	chatIn.MailMeta = &MailMeta{Subject: "Must not persist"}
	cp, err := svc.CreateProposal(ctx, chatIn)
	if err != nil {
		t.Fatalf("chat CreateProposal: %v", err)
	}
	var sp SendParams
	if err := json.Unmarshal(cp.Payload, &sp); err != nil {
		t.Fatal(err)
	}
	if sp.MailMeta != nil {
		t.Fatalf("mail_meta persisted on chat proposal: %+v", sp.MailMeta)
	}
	if n := testCount(t, svc.cache, "chat_proposals", mailTestPlugin); n != 1 {
		t.Fatalf("chat proposals = %d, want 1", n)
	}
}

func TestMailProposalAliasTextOnlyApprovalGateAndDismiss(t *testing.T) {
	svc, runtime, _ := mailProposalFixture(t)
	ctx := context.Background()
	sendCalls := 0
	runtime.handle = func(method string, in, out any) error {
		sendCalls++
		params := in.(SendParams)
		return reply(out, SendResult{ExtMsgID: "srv-x", ClientMsgID: params.ClientMsgID})
	}

	// approval mode without the conversation pref: legacy gate, no draft.
	in := mailAliasInput(mailAliasSendParams("approval body", nil))
	in.Mode = "approval"
	if _, err := svc.CreateProposal(ctx, in); err == nil || !strings.Contains(err.Error(), "approval mode is not enabled") {
		t.Fatalf("approval-gated create = %v", err)
	}
	if rows, err := svc.ListMailDrafts(ctx, mailTestPlugin, "w", 10); err != nil || len(rows) != 0 {
		t.Fatalf("gated create wrote drafts: %v %v", rows, err)
	}

	// With the pref, approval mode still yields manual/pending and
	// never auto-sends (auto approvals must not bypass human send).
	testSQL(t, svc.cache, `UPDATE chat_conversation_host_prefs SET allow_approval_mode=1 WHERE plugin_id=? AND workspace_ext_id='w' AND conversation_ext_id='inbox'`, mailTestPlugin)
	p := createMailAlias(t, svc, in)
	if p.Mode != "manual" || p.Status != "pending" || sendCalls != 0 {
		t.Fatalf("approval alias = %+v sends=%d, want manual/pending unsent", p, sendCalls)
	}
	draft, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", p.DraftID)
	if err != nil || draft.Subject != "" || len(draft.To) != 0 || draft.Body != "approval body" {
		t.Fatalf("text-only draft = %+v err=%v", draft, err)
	}

	// Dismiss by alias id settles the same draft as dismissed.
	dismissed, err := svc.DismissProposal(ctx, p.ProposalID)
	if err != nil || dismissed.Status != "dismissed" || dismissed.DraftID != p.DraftID {
		t.Fatalf("alias dismiss = %+v err=%v", dismissed, err)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", p.DraftID); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("dismissed draft get = %v, want not found", err)
	}
	if _, err := svc.ApproveProposal(ctx, p.ProposalID); err == nil || !strings.Contains(err.Error(), "already resolved") {
		t.Fatalf("approve after dismiss = %v, want already resolved", err)
	}
	if sendCalls != 0 {
		t.Fatalf("dismissed alias reached adapter: %d sends", sendCalls)
	}
	settled, err := svc.Proposal(ctx, p.ProposalID)
	if err != nil || settled.Status != "dismissed" {
		t.Fatalf("dismissed lookup = %+v err=%v", settled, err)
	}
	// Mail still unavailable is not required for the settled readback
	// above; a failed adapter send keeps the draft pending instead.
}

func TestMailProposalAliasFailedSendRetry(t *testing.T) {
	svc, runtime, _ := mailProposalFixture(t)
	ctx := context.Background()
	p := createMailAlias(t, svc, mailAliasInput(mailAliasSendParams("retry body", nil)))

	fail := true
	runtime.handle = func(method string, in, out any) error {
		params := in.(SendParams)
		if fail {
			return errors.New("adapter unavailable")
		}
		return reply(out, SendResult{ExtMsgID: "srv-retry", ClientMsgID: params.ClientMsgID})
	}
	failed, err := svc.ApproveProposal(ctx, p.ProposalID)
	if err == nil || failed.Status != "pending" {
		t.Fatalf("failed approve = %+v err=%v, want pending + error", failed, err)
	}
	if draft, derr := svc.GetMailDraft(ctx, mailTestPlugin, "w", p.DraftID); derr != nil || draft.Body != "retry body" {
		t.Fatalf("draft after failed send = %+v err=%v, want untouched", draft, derr)
	}
	fail = false
	approved, err := svc.ApproveProposal(ctx, p.ProposalID)
	if err != nil || approved.Status != "sent" || approved.ResultExtMsgID != "srv-retry" {
		t.Fatalf("retry approve = %+v err=%v", approved, err)
	}
}

func TestMailProposalBeforeCommitRevocationIndistinguishable(t *testing.T) {
	svc, _, _ := mailProposalFixture(t)
	ctx := context.Background()
	calls := 0
	in := mailAliasInput(mailAliasSendParams("revoked body", nil))
	in.BeforeCommit = func() error {
		calls++
		return errors.New("live session revoked (detail must not leak)")
	}
	_, err := svc.CreateProposal(ctx, in)
	if !errors.Is(err, ErrAgentReadNotOptedIn) {
		t.Fatalf("revoked alias create = %v, want ErrAgentReadNotOptedIn (MCP-indistinguishable)", err)
	}
	if strings.Contains(err.Error(), "detail must not leak") {
		t.Fatalf("hook detail leaked: %v", err)
	}
	if calls == 0 {
		t.Fatal("BeforeCommit was not consulted for mail alias")
	}
	if rows, lerr := svc.ListMailDrafts(ctx, mailTestPlugin, "w", 10); lerr != nil || len(rows) != 0 {
		t.Fatalf("revoked create wrote drafts: %v %v", rows, lerr)
	}
	if n := testCount(t, svc.cache, "chat_proposals", mailTestPlugin); n != 0 {
		t.Fatalf("revoked create wrote chat rows: %d", n)
	}
}

func TestMailProposalHumanDraftAndUnknownIDsStayLegacy(t *testing.T) {
	svc, _, _ := mailProposalFixture(t)
	ctx := context.Background()
	human, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Body: "private human draft",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{human.DraftID, "proposal_" + uuid.NewString(), "nonexistent"} {
		if _, err := svc.Proposal(ctx, id); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("Proposal(%q) = %v, want legacy ErrNoRows", id, err)
		}
		if _, err := svc.DismissProposal(ctx, id); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("DismissProposal(%q) = %v, want legacy ErrNoRows", id, err)
		}
		if _, err := svc.ApproveProposal(ctx, id); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("ApproveProposal(%q) = %v, want legacy ErrNoRows", id, err)
		}
	}
	// The private human draft was not dismissed/deleted by alias paths.
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", human.DraftID); err != nil {
		t.Fatalf("human draft disturbed by legacy alias paths: %v", err)
	}
}

func TestMailProposalChatRegressionWithoutArchive(t *testing.T) {
	// Archive-free service (serviceFixture wires no mail archive):
	// non-mail chat proposals must work without any archive.
	s, r := serviceFixture(t)
	ctx := context.Background()
	authorizedTestConversation(t, s.cache, "test-chat", "w", "c")
	in := agentProposalInput() // approval mode, text_md "draft"
	in.Mode = "draft"
	p, err := s.CreateProposal(ctx, in)
	if err != nil {
		t.Fatalf("chat CreateProposal without archive: %v", err)
	}
	if p.DraftID != "" || !strings.HasPrefix(p.ProposalID, "proposal_") || p.Mode != "draft" || p.Status != "draft_saved" {
		t.Fatalf("chat proposal = %+v, want legacy chat shape", p)
	}
	r.handle = func(method string, in, out any) error {
		params := in.(SendParams)
		return reply(out, SendResult{ExtMsgID: "chat-srv-1", ClientMsgID: params.ClientMsgID})
	}
	approved, err := s.ApproveProposal(ctx, p.ProposalID)
	if err != nil || approved.Status != "sent" || approved.ResultExtMsgID != "chat-srv-1" {
		t.Fatalf("chat approve without archive = %+v err=%v", approved, err)
	}
	if _, err := s.Proposal(ctx, "proposal_"+uuid.NewString()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown proposal without archive = %v, want ErrNoRows", err)
	}
}
