package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

const (
	extChatMailTestPlugin  = "chat-a"
	extChatMailTestWS      = "w"
	extChatMailTestInbox   = "mail-inbox"
	extChatMailTestChat    = "c"
	extChatMailTestSubject = "Launch timeline SECRET-SUBJECT"
)

// extChatMailFixture extends the proposal fixture with a real mail archive
// and a live mail_folder conversation whose agent-read opt-in is on.
type extChatMailFixture struct {
	*extChatProposalFixture
	archive *wsmailarchive.Store
}

func newExtChatMailFixture(t *testing.T) *extChatMailFixture {
	t.Helper()
	f := newExtChatProposalFixture(t)
	archive, err := wsmailarchive.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	f.host.service = wschat.NewService(f.cache, f.rt, nil, wschat.Options{MailArchive: archive})
	f.exec(t, `INSERT OR IGNORE INTO chat_workspaces(plugin_id,workspace_ext_id,display_name,updated_at_ms) VALUES(?,?,?,1)`, extChatMailTestPlugin, extChatMailTestWS, extChatMailTestWS)
	f.exec(t, `INSERT INTO chat_conversations(plugin_id,workspace_ext_id,conversation_ext_id,kind,display_name,folder_role,updated_at_ms) VALUES(?,?,?,?,?,'inbox',1)`, extChatMailTestPlugin, extChatMailTestWS, extChatMailTestInbox, "mail_folder", "Inbox")
	out := &extChatMailFixture{extChatProposalFixture: f, archive: archive}
	out.mailPrefs(t, extChatMailTestInbox, true)
	return out
}

func (f *extChatMailFixture) mailPrefs(t *testing.T, conv string, opted bool) {
	t.Helper()
	if err := f.host.service.UpdatePrefs(context.Background(), extChatMailTestPlugin, wschat.ConversationTarget{WorkspaceID: extChatMailTestWS, ConversationExtID: conv}, wschat.PrefsPatch{AgentReadOptIn: &opted}); err != nil {
		t.Fatal(err)
	}
}

func (f *extChatMailFixture) service() *wschat.Service { return f.host.service }

func extChatMailProposeArgs(conv string, extra map[string]any) map[string]any {
	args := map[string]any{
		"plugin_id":    extChatMailTestPlugin,
		"workspace_id": extChatMailTestWS,
		"conv_id":      conv,
		"text_md":      "Draft body from AI",
	}
	for key, value := range extra {
		args[key] = value
	}
	return args
}

type extChatMailReceipt struct {
	ProposalID string `json:"proposal_id"`
	DraftID    string `json:"draft_id"`
	Mode       string `json:"mode"`
	Status     string `json:"status"`
}

func (f *extChatMailFixture) proposeMail(t *testing.T, extra map[string]any) extChatMailReceipt {
	t.Helper()
	txt, isErr := invokeCompanionTestTool(t, f.server, extChatMessageTool, extChatMailProposeArgs(extChatMailTestInbox, extra))
	if isErr {
		t.Fatalf("mail propose failed: %s", txt)
	}
	var receipt extChatMailReceipt
	if err := json.Unmarshal([]byte(txt), &receipt); err != nil {
		t.Fatalf("receipt %q: %v", txt, err)
	}
	return receipt
}

type extChatMailView struct {
	DraftID    string   `json:"draft_id"`
	PluginID   string   `json:"plugin_id"`
	Workspace  string   `json:"workspace_ext_id"`
	Revision   int64    `json:"revision"`
	Origin     string   `json:"origin"`
	Subject    string   `json:"subject"`
	Body       string   `json:"body"`
	To         []string `json:"to"`
	CC         []string `json:"cc"`
	HasPending bool     `json:"has_pending_ai"`
}

func extChatMailGet(t *testing.T, s *Server, draftID string) (extChatMailView, string, bool) {
	t.Helper()
	txt, isErr := invokeCompanionTestTool(t, s, extChatMailGetTool, map[string]any{"draft_id": draftID})
	if isErr {
		return extChatMailView{}, txt, true
	}
	var view extChatMailView
	if err := json.Unmarshal([]byte(txt), &view); err != nil {
		t.Fatalf("get view %q: %v", txt, err)
	}
	return view, txt, false
}

func extChatMailList(t *testing.T, s *Server, args map[string]any) []map[string]any {
	t.Helper()
	txt, isErr := invokeCompanionTestTool(t, s, extChatMailListTool, args)
	if isErr {
		t.Fatalf("list failed: %s", txt)
	}
	var page struct {
		Drafts []map[string]any `json:"drafts"`
	}
	if err := json.Unmarshal([]byte(txt), &page); err != nil {
		t.Fatalf("list %q: %v", txt, err)
	}
	return page.Drafts
}

// extChatMailOtherLeadServer builds a second hosted-lead connection sharing
// the same host/service but bound to a different trusted session identity.
func (f *extChatMailFixture) extChatMailOtherLeadServer(t *testing.T, replyID string, rec wsagent.Record) *Server {
	t.Helper()
	rec.ReplyID = replyID
	s := NewServerWithOptions(ServerOptions{
		Root: t.TempDir(), Version: "test", Conversation: replyID,
		ExtChat: f.host, ExtChatAccess: []string{extChatMailTestPlugin},
		RecordReader: newTestRecordReader(rec),
	})
	s.descriptorResolved = true
	s.descriptor = connectionDescriptor{callFallback: true}
	t.Cleanup(s.Close)
	return s
}

func TestExtChatMailDraftLinkedWorkflow(t *testing.T) {
	t.Parallel()

	f := newExtChatMailFixture(t)
	receipt := f.proposeMail(t, map[string]any{
		"mail_meta": map[string]any{
			"subject": extChatMailTestSubject,
			"to":      []any{"reader@example.invalid"},
			"cc":      []any{"ops@example.invalid"},
		},
		"focus_mode": "background",
	})
	if receipt.DraftID == "" || receipt.ProposalID != receipt.DraftID || receipt.Mode != "manual" || receipt.Status != "pending" {
		t.Fatalf("mail alias receipt: %+v", receipt)
	}
	// Decision 7: no chat_proposals row is created for a mail target.
	f.assertEmpty(t)

	drafts := extChatMailList(t, f.server, map[string]any{})
	if len(drafts) != 1 || drafts[0]["draft_id"] != receipt.DraftID || drafts[0]["subject"] != extChatMailTestSubject || drafts[0]["to_count"] != float64(1) {
		t.Fatalf("linked list: %+v", drafts)
	}
	// Optional filters are independent: each narrows, never widens.
	if got := extChatMailList(t, f.server, map[string]any{"plugin_id": extChatMailTestPlugin}); len(got) != 1 {
		t.Fatalf("plugin-filtered list: %+v", got)
	}
	if got := extChatMailList(t, f.server, map[string]any{"workspace_ext_id": extChatMailTestWS}); len(got) != 1 {
		t.Fatalf("workspace-filtered list: %+v", got)
	}
	if got := extChatMailList(t, f.server, map[string]any{"workspace_ext_id": "elsewhere"}); len(got) != 0 {
		t.Fatalf("workspace mismatch leaked: %+v", got)
	}
	if got := extChatMailList(t, f.server, map[string]any{"plugin_id": "chat-b"}); len(got) != 0 {
		t.Fatalf("plugin mismatch leaked: %+v", got)
	}

	view, raw, isErr := extChatMailGet(t, f.server, receipt.DraftID)
	if isErr || view.Subject != extChatMailTestSubject || view.Body != "Draft body from AI" || view.Revision < 1 {
		t.Fatalf("get linked draft: %+v err=%v", view, isErr)
	}
	if strings.Contains(raw, f.server.conversation) || strings.Contains(raw, "session_key") {
		t.Fatalf("linked session identity leaked in view: %s", raw)
	}

	// Untouched draft: AI edit fills immediately.
	editTxt, isErr := invokeCompanionTestTool(t, f.server, extChatMailEditTool, map[string]any{
		"draft_id": receipt.DraftID, "expected_revision": view.Revision,
		"body": "AI revised body", "subject": "Revised subject", "to": []any{},
	})
	if isErr {
		t.Fatalf("direct-fill edit: %s", editTxt)
	}
	var edit struct {
		Draft      extChatMailView `json:"draft"`
		DirectFill bool            `json:"direct_fill"`
	}
	if err := json.Unmarshal([]byte(editTxt), &edit); err != nil {
		t.Fatal(err)
	}
	if !edit.DirectFill || edit.Draft.Body != "AI revised body" || edit.Draft.Subject != "Revised subject" || len(edit.Draft.To) != 0 || edit.Draft.Revision != view.Revision+1 {
		t.Fatalf("direct-fill result: %+v", edit)
	}

	// Stale revision: structured conflict with the current revision, and
	// the conflicting edit changes nothing.
	staleTxt, isErr := invokeCompanionTestTool(t, f.server, extChatMailEditTool, map[string]any{
		"draft_id": receipt.DraftID, "expected_revision": view.Revision, "body": "STALE OVERWRITE",
	})
	if !isErr {
		t.Fatalf("stale edit unexpectedly succeeded: %s", staleTxt)
	}
	// The conflict text is exactly one JSON object (no name prefix), so
	// callers can parse the frame verbatim.
	var conflict struct {
		Error            string `json:"error"`
		CurrentRevision  int64  `json:"current_revision"`
		ExpectedRevision int64  `json:"expected_revision"`
	}
	if err := json.Unmarshal([]byte(staleTxt), &conflict); err != nil {
		t.Fatalf("conflict %q: %v", staleTxt, err)
	}
	if conflict.Error != "revision_conflict" || conflict.CurrentRevision != edit.Draft.Revision || conflict.ExpectedRevision != view.Revision {
		t.Fatalf("conflict: %+v", conflict)
	}
	after, _, _ := extChatMailGet(t, f.server, receipt.DraftID)
	if after.Body != "AI revised body" {
		t.Fatalf("stale edit overwrote draft: %+v", after)
	}

	// Human-edited draft: the next AI edit attaches a pending diff instead
	// of overwriting (direct_fill=false, has_pending_ai=true).
	humanBody := "Human owner rewrite"
	if _, err := f.service().UpdateMailDraft(context.Background(), extChatMailTestPlugin, extChatMailTestWS, receipt.DraftID, after.Revision, wschat.MailDraftEdit{Body: &humanBody}); err != nil {
		t.Fatal(err)
	}
	after, _, _ = extChatMailGet(t, f.server, receipt.DraftID)
	diffTxt, isErr := invokeCompanionTestTool(t, f.server, extChatMailEditTool, map[string]any{
		"draft_id": receipt.DraftID, "expected_revision": after.Revision, "body": "AI overwrite attempt",
	})
	if isErr {
		t.Fatalf("pending-diff edit: %s", diffTxt)
	}
	var diff struct {
		Draft      extChatMailView `json:"draft"`
		DirectFill bool            `json:"direct_fill"`
	}
	if err := json.Unmarshal([]byte(diffTxt), &diff); err != nil {
		t.Fatal(err)
	}
	if diff.DirectFill || !diff.Draft.HasPending {
		t.Fatalf("human-edited draft must pend the AI diff: %+v", diff)
	}
	current, _, _ := extChatMailGet(t, f.server, receipt.DraftID)
	if current.Body != humanBody {
		t.Fatalf("human body overwritten by AI edit: %+v", current)
	}
}

func TestExtChatMailDraftLegacyAndChatTargets(t *testing.T) {
	t.Parallel()

	f := newExtChatMailFixture(t)
	// Legacy caller: text-only propose to a mail folder (no mail_meta or
	// focus_mode) still creates the linked draft alias (Decision 7).
	legacy := f.proposeMail(t, nil)
	if legacy.DraftID == "" || legacy.ProposalID != legacy.DraftID || legacy.Mode != "manual" || legacy.Status != "pending" {
		t.Fatalf("legacy mail receipt: %+v", legacy)
	}
	view, _, isErr := extChatMailGet(t, f.server, legacy.DraftID)
	if isErr || view.Body != "Draft body from AI" || view.Subject != "" {
		t.Fatalf("legacy draft view: %+v err=%v", view, isErr)
	}

	// Ordinary chat target with mail_meta: legacy chat proposal behavior is
	// unchanged and mail_meta is never persisted in the chat payload.
	f.prefs(t, true, false)
	txt, isErr := invokeCompanionTestTool(t, f.server, extChatMessageTool, extChatMailProposeArgs(extChatMailTestChat, map[string]any{
		"mail_meta":  map[string]any{"subject": "Must not persist", "to": []any{"reader@example.invalid"}},
		"focus_mode": "background",
	}))
	if isErr {
		t.Fatalf("chat propose: %s", txt)
	}
	var receipt map[string]string
	if err := json.Unmarshal([]byte(txt), &receipt); err != nil {
		t.Fatal(err)
	}
	if len(receipt) != 3 || receipt["draft_id"] != "" || receipt["mode"] != "draft" || receipt["status"] != "draft_saved" {
		t.Fatalf("chat receipt changed: %v", receipt)
	}
	rows := f.proposals(t)
	if len(rows) != 1 {
		t.Fatalf("chat proposals: %+v", rows)
	}
	var payload wschat.SendParams
	if err := json.Unmarshal(rows[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.MailMeta != nil {
		t.Fatalf("mail_meta persisted on chat proposal: %+v", payload.MailMeta)
	}
}

func TestExtChatMailDraftAccessFailClosed(t *testing.T) {
	t.Parallel()

	f := newExtChatMailFixture(t)
	receipt := f.proposeMail(t, map[string]any{
		"mail_meta": map[string]any{"subject": extChatMailTestSubject, "to": []any{"reader@example.invalid"}},
	})
	wantGetDenial := extChatMailGetTool + ": mail draft is inaccessible"
	wantEditDenial := extChatMailEditTool + ": mail draft is inaccessible"

	// Unknown draft id on the owning lead: indistinguishable denial.
	_, ghostText, ghostIsErr := extChatMailGet(t, f.server, "00000000-0000-0000-0000-000000000000")
	if !ghostIsErr || ghostText != wantGetDenial {
		t.Fatalf("unknown draft denial=%q err=%v", ghostText, ghostIsErr)
	}

	// A different hosted lead (same host access) sees nothing: list is
	// empty and get/edit deny with the identical text.
	other := f.extChatMailOtherLeadServer(t, "lead-other", wsagent.Record{Lead: true})
	if got := extChatMailList(t, other, map[string]any{}); len(got) != 0 {
		t.Fatalf("other lead list leaked: %+v", got)
	}
	_, otherText, otherIsErr := extChatMailGet(t, other, receipt.DraftID)
	if !otherIsErr || otherText != wantGetDenial || strings.Contains(otherText, extChatMailTestSubject) {
		t.Fatalf("other lead get=%q err=%v", otherText, otherIsErr)
	}
	editTxt, isErr := invokeCompanionTestTool(t, other, extChatMailEditTool, map[string]any{
		"draft_id": receipt.DraftID, "expected_revision": 1, "body": "forged edit",
	})
	if !isErr || editTxt != wantEditDenial {
		t.Fatalf("other lead edit=%q err=%v", editTxt, isErr)
	}

	// Forged identity fields are rejected by argument validation before
	// any service call; direct validation agrees.
	for _, name := range []string{extChatMailGetTool, extChatMailEditTool} {
		args := map[string]any{"draft_id": receipt.DraftID, "proposer_session_key": "lead-other"}
		if name == extChatMailEditTool {
			args["expected_revision"] = 1
		}
		if err := validateExtChatArguments(name, args); err == nil {
			t.Fatalf("validation accepted forged proposer on %s", name)
		}
		if txt, bad := invokeCompanionTestTool(t, f.server, name, args); !bad || !strings.Contains(txt, "proposer_session_key") {
			t.Fatalf("forged proposer %s=%q %v", name, txt, bad)
		}
	}
	// mail_meta rejects unknown fields (raw HTML / identity smuggling).
	if err := validateExtChatArguments(extChatMessageTool, extChatMailProposeArgs(extChatMailTestInbox, map[string]any{
		"mail_meta": map[string]any{"subject": "x", "body_html": "<script>alert(1)</script>"},
	})); err == nil {
		t.Fatal("validation accepted mail_meta.body_html")
	}
	if err := validateExtChatArguments(extChatMessageTool, extChatMailProposeArgs(extChatMailTestInbox, map[string]any{"focus_mode": "steal"})); err == nil {
		t.Fatal("validation accepted invalid focus_mode")
	}

	// Descendant, non-lead and unknown identities never pass the hosted
	// lead gate for the new tools.
	for _, tc := range []struct {
		name string
		rec  wsagent.Record
	}{
		{"descendant", wsagent.Record{Lead: true, Parent: &wsagent.ParentRef{ReplyID: "lead-ext"}}},
		{"non-lead", wsagent.Record{Lead: false}},
		{"closed", wsagent.Record{Lead: true, ClosedAt: "2026-01-01T00:00:00Z"}},
	} {
		s := f.extChatMailOtherLeadServer(t, "lead-"+tc.name, tc.rec)
		_, txt, bad := extChatMailGet(t, s, receipt.DraftID)
		if !bad || !strings.Contains(txt, "permission denied") || strings.Contains(txt, extChatMailTestSubject) {
			t.Fatalf("%s identity get=%q err=%v", tc.name, txt, bad)
		}
	}
	ghost := f.extChatMailOtherLeadServer(t, "lead-ghost", wsagent.Record{})
	// Point the ghost server at an empty record reader (unknown identity).
	ghost.recordReader = newTestRecordReader()
	if _, txt, bad := extChatMailGet(t, ghost, receipt.DraftID); !bad || !strings.Contains(txt, "permission denied") {
		t.Fatalf("unknown identity get=%q err=%v", txt, bad)
	}

	// Revoking the source folder opt-in denies reads and hides the draft
	// from lists immediately; restoring it makes the draft visible again.
	f.mailPrefs(t, extChatMailTestInbox, false)
	_, revokedText, revokedIsErr := extChatMailGet(t, f.server, receipt.DraftID)
	if !revokedIsErr || revokedText != wantGetDenial {
		t.Fatalf("revoked opt-in get=%q err=%v", revokedText, revokedIsErr)
	}
	if got := extChatMailList(t, f.server, map[string]any{}); len(got) != 0 {
		t.Fatalf("revoked opt-in list leaked: %+v", got)
	}
	f.mailPrefs(t, extChatMailTestInbox, true)
	if _, _, isErr := extChatMailGet(t, f.server, receipt.DraftID); isErr {
		t.Fatalf("restored opt-in get denied")
	}
}

// A stale edit whose access was revoked must return the plain denial,
// never the revision-conflict JSON: the handler re-reads through
// GetLinkedMailDraft (same live BeforeCommit check and scope) before
// disclosing any revision, because the store compares revisions
// before its grant callback runs.
func TestExtChatMailDraftEditConflictAfterRevoke(t *testing.T) {
	t.Parallel()

	wantEditDenial := extChatMailEditTool + ": mail draft is inaccessible"
	assertRevokedStaleEdit := func(t *testing.T, s *Server, draftID string, staleRevision int64) {
		t.Helper()
		txt, isErr := invokeCompanionTestTool(t, s, extChatMailEditTool, map[string]any{
			"draft_id": draftID, "expected_revision": staleRevision, "body": "revoked stale edit",
		})
		if !isErr || txt != wantEditDenial {
			t.Fatalf("revoked stale edit=%q err=%v, want plain denial %q", txt, isErr, wantEditDenial)
		}
		if strings.Contains(txt, "revision_conflict") || strings.Contains(txt, "current_revision") {
			t.Fatalf("revoked stale edit disclosed revision: %s", txt)
		}
	}

	// Source-folder opt-out revoked before the stale edit.
	f := newExtChatMailFixture(t)
	receipt := f.proposeMail(t, map[string]any{
		"mail_meta": map[string]any{"subject": extChatMailTestSubject},
	})
	view, _, isErr := extChatMailGet(t, f.server, receipt.DraftID)
	if isErr {
		t.Fatal("get proposed draft")
	}
	humanBody := "Human rewrite before revoke"
	if _, err := f.service().UpdateMailDraft(context.Background(), extChatMailTestPlugin, extChatMailTestWS, receipt.DraftID, view.Revision, wschat.MailDraftEdit{Body: &humanBody}); err != nil {
		t.Fatal(err)
	}
	f.mailPrefs(t, extChatMailTestInbox, false)
	assertRevokedStaleEdit(t, f.server, receipt.DraftID, view.Revision)
	f.mailPrefs(t, extChatMailTestInbox, true)
	after, _, isErr := extChatMailGet(t, f.server, receipt.DraftID)
	if isErr || after.Body != humanBody {
		t.Fatalf("revoked stale edit changed draft: %+v err=%v", after, isErr)
	}

	// Plugin access revoked mid-flight: the runtime snapshot hook fires
	// during the service pre-checks of ProposeMailDraftEdit (store
	// AllowedPlugins snapshot still passes, revision conflict is
	// produced), so only the handler's re-read BeforeCommit live
	// check sees the revocation.
	f2 := newExtChatMailFixture(t)
	receipt2 := f2.proposeMail(t, map[string]any{
		"mail_meta": map[string]any{"subject": extChatMailTestSubject},
	})
	view2, _, isErr := extChatMailGet(t, f2.server, receipt2.DraftID)
	if isErr {
		t.Fatal("get second proposed draft")
	}
	f2.rt.snapshots.Store(1)
	f2.rt.atCapabilities = func() { f2.host.setAccess() }
	assertRevokedStaleEdit(t, f2.server, receipt2.DraftID, view2.Revision+99)
	f2.rt.atCapabilities = nil
}

// body is required on propose_mail_draft_edit (empty string clears,
// omitted subject keeps presence semantics) and expected_revision
// must stay within the safe integer range.
func TestExtChatMailDraftEditBodyAndRevisionContract(t *testing.T) {
	t.Parallel()

	f := newExtChatMailFixture(t)
	receipt := f.proposeMail(t, map[string]any{
		"mail_meta": map[string]any{"subject": extChatMailTestSubject, "to": []any{"reader@example.invalid"}},
	})
	view, _, isErr := extChatMailGet(t, f.server, receipt.DraftID)
	if isErr {
		t.Fatal("get proposed draft")
	}
	// Missing body: schema-required rejection before any service call.
	txt, bad := invokeCompanionTestTool(t, f.server, extChatMailEditTool, map[string]any{
		"draft_id": receipt.DraftID, "expected_revision": view.Revision,
	})
	if !bad || !strings.Contains(txt, "missing required: body") {
		t.Fatalf("missing body=%q err=%v", txt, bad)
	}
	// expected_revision beyond the safe integer range (2^53) is rejected.
	txt, bad = invokeCompanionTestTool(t, f.server, extChatMailEditTool, map[string]any{
		"draft_id": receipt.DraftID, "expected_revision": float64(int64(1) << 53), "body": "x",
	})
	if !bad || !strings.Contains(txt, "expected_revision") {
		t.Fatalf("unsafe revision=%q err=%v", txt, bad)
	}
	// Empty body clears; omitted subject is unchanged.
	editTxt, isErr := invokeCompanionTestTool(t, f.server, extChatMailEditTool, map[string]any{
		"draft_id": receipt.DraftID, "expected_revision": view.Revision, "body": "",
	})
	if isErr {
		t.Fatalf("empty-body edit: %s", editTxt)
	}
	var edit struct {
		Draft extChatMailView `json:"draft"`
	}
	if err := json.Unmarshal([]byte(editTxt), &edit); err != nil {
		t.Fatal(err)
	}
	if edit.Draft.Body != "" || edit.Draft.Subject != extChatMailTestSubject {
		t.Fatalf("empty-body edit result: %+v", edit.Draft)
	}
}

// An archived (is_archived=1) opt-in mail folder is a valid
// propose_message target: AuthorizedConversationAllowed reads
// archived rows, but the old handler enumeration
// (AuthorizedConversations, is_archived=0) dropped its mail_meta.
// The service's one live mailFolderRole decision now routes it and
// attaches the headers.
func TestExtChatMailDraftArchivedFolderRouting(t *testing.T) {
	t.Parallel()

	f := newExtChatMailFixture(t)
	f.exec(t, `UPDATE chat_conversations SET is_archived=1 WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=?`, extChatMailTestPlugin, extChatMailTestWS, extChatMailTestInbox)
	receipt := f.proposeMail(t, map[string]any{
		"mail_meta": map[string]any{
			"subject": extChatMailTestSubject,
			"to":      []any{"reader@example.invalid"},
			"cc":      []any{"ops@example.invalid"},
		},
		"focus_mode": "requested",
	})
	if receipt.DraftID == "" || receipt.ProposalID != receipt.DraftID {
		t.Fatalf("archived mail alias receipt: %+v", receipt)
	}
	f.assertEmpty(t)
	view, _, isErr := extChatMailGet(t, f.server, receipt.DraftID)
	if isErr || view.Subject != extChatMailTestSubject || view.Body != "Draft body from AI" || len(view.To) != 1 || len(view.CC) != 1 {
		t.Fatalf("archived folder draft lost headers: %+v err=%v", view, isErr)
	}
	if got := extChatMailList(t, f.server, map[string]any{"workspace_ext_id": extChatMailTestWS}); len(got) != 1 || got[0]["draft_id"] != receipt.DraftID {
		t.Fatalf("archived folder list: %+v", got)
	}
}
