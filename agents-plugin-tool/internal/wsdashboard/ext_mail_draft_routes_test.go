package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

func extMailDraftReq(t *testing.T, fx *extMailFixture, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return mailArchiveRequest(fx.mux, method, path, body, true)
}

func extMailCreateDraft(t *testing.T, fx *extMailFixture, payload string) wschat.MailDraftView {
	t.Helper()
	body := mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST", "/api/ext/chat/mail/drafts", payload), 201)
	return extMailDecodeDraft(t, body)
}

func extMailDraftScopeBody(revision int64, extra string) string {
	return fmt.Sprintf(`{"plugin_id":%q,"workspace_id":"w","expected_revision":%d%s}`,
		extMailTestPlugin, revision, extra)
}

func TestExtMailDraftLifecycleRevisionLinkTabUndoAndDelete(t *testing.T) {
	fx := newExtMailFixture(t)
	scope := `"plugin_id":"` + extMailTestPlugin + `","workspace_id":"w"`

	// Unknown fields (including any server path) never decode.
	if w := extMailDraftReq(t, fx, "POST", "/api/ext/chat/mail/drafts",
		`{`+scope+`,"body":"x","path":"/etc/passwd"}`); w.Code != 400 {
		t.Fatalf("create with path=%d body=%s", w.Code, w.Body.String())
	}
	if w := extMailDraftReq(t, fx, "POST", "/api/ext/chat/mail/drafts",
		`{`+scope+`,"attachments":[{"sha256":"`+strings.Repeat("a", 64)+`","path":"/etc/passwd"}]}`); w.Code != 400 {
		t.Fatalf("attachment with path=%d body=%s", w.Code, w.Body.String())
	}
	if w := extMailDraftReq(t, fx, "POST", "/api/ext/chat/mail/drafts",
		`{`+scope+`,"attachments":[{"external_link":true,"sha256":"`+strings.Repeat("a", 64)+`","url":"https://files.example.invalid/x"}]}`); w.Code != 400 {
		t.Fatalf("attachment with dual identity=%d body=%s", w.Code, w.Body.String())
	}

	created := extMailCreateDraft(t, fx, `{`+scope+`,"subject":"Hello","body":"secretbodytoken","to":["reader@example.invalid"]}`)
	if created.Revision != 1 || created.AILinkedSessionKey != "" || created.Origin != "human" || !created.TabOpen {
		t.Fatalf("created=%+v want private human rev1 tab-open", created)
	}
	id := created.DraftID

	// Direct owner lookup and the metadata-only list (no body text).
	got := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "GET",
		"/api/ext/chat/mail/drafts/"+id+"?"+extMailScope(), ""), 200))
	if got.Body != "secretbodytoken" || got.DraftID != id {
		t.Fatalf("get=%+v", got)
	}
	list := mailArchiveWantJSON(t, extMailDraftReq(t, fx, "GET", "/api/ext/chat/mail/drafts?"+extMailScope(), ""), 200)
	listRaw, _ := json.Marshal(list)
	if strings.Contains(string(listRaw), "secretbodytoken") || !strings.Contains(string(listRaw), id) {
		t.Fatalf("list leaked body or missed draft: %s", listRaw)
	}

	patch := func(payload string) *httptest.ResponseRecorder {
		return extMailDraftReq(t, fx, "PATCH", "/api/ext/chat/mail/drafts/"+id, payload)
	}
	// Missing/stale revisions are typed failures that change nothing.
	if w := patch(`{` + scope + `,"body":"v2"}`); w.Code != 400 {
		t.Fatalf("missing expected_revision=%d body=%s", w.Code, w.Body.String())
	}
	stale := mailArchiveWantJSON(t, patch(extMailDraftScopeBody(99, `,"body":"stale"`)), 409)
	if stale["error"] != "revision_conflict" || stale["current_revision"] != float64(1) || stale["retryable"] != false {
		t.Fatalf("stale=%v", stale)
	}
	updated := extMailDecodeDraft(t, mailArchiveWantJSON(t, patch(extMailDraftScopeBody(1, `,"body":"human v2"`)), 200))
	if updated.Revision != 2 || updated.Body != "human v2" || updated.Subject != "Hello" {
		t.Fatalf("updated=%+v", updated)
	}
	if w := patch(extMailDraftScopeBody(2, ``)); w.Code != 400 {
		t.Fatalf("empty patch=%d body=%s", w.Code, w.Body.String())
	}
	if w := patch(extMailDraftScopeBody(2, `,"tab_open":false,"body":"mixed"`)); w.Code != 400 {
		t.Fatalf("mixed content+tab patch=%d body=%s", w.Code, w.Body.String())
	}

	// Undo restores the pre-edit snapshot immediately (a matching-revision
	// undo; intervening mutations would make the snapshot stale).
	undone := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/undo", extMailDraftScopeBody(2, ``)), 200))
	if undone.Body != "secretbodytoken" || undone.Revision != 3 || !undone.TabOpen {
		t.Fatalf("undone=%+v", undone)
	}
	// Re-apply the human edit so later steps run against edited content.
	updated = extMailDecodeDraft(t, mailArchiveWantJSON(t, patch(extMailDraftScopeBody(3, `,"body":"human v2"`)), 200))
	if updated.Revision != 4 || updated.Body != "human v2" {
		t.Fatalf("re-edited=%+v", updated)
	}

	// Closing a tab retains the draft; only DELETE removes it.
	tabbed := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/tab", extMailDraftScopeBody(4, `,"tab_open":false`)), 200))
	if tabbed.TabOpen || tabbed.Revision != 5 {
		t.Fatalf("tabbed=%+v", tabbed)
	}
	// The tab mutation moved past the snapshot's result revision: undo
	// now refuses as stale instead of reverting newer state.
	staleUndo := mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/undo", extMailDraftScopeBody(5, ``)), 409)
	if staleUndo["error"] != "revision_conflict" || staleUndo["current_revision"] != float64(5) {
		t.Fatalf("stale undo=%v", staleUndo)
	}
	linked := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/link", extMailDraftScopeBody(5, `,"session_key":"sess-reply-7"`)), 200))
	if linked.AILinkedSessionKey != "sess-reply-7" || linked.Revision != 6 {
		t.Fatalf("linked=%+v want reply-ID link at rev6", linked)
	}
	if w := extMailDraftReq(t, fx, "POST", "/api/ext/chat/mail/drafts/"+id+"/link",
		extMailDraftScopeBody(6, `,"session_key":"  padded  "`)); w.Code != 400 {
		t.Fatalf("padded session_key=%d body=%s", w.Code, w.Body.String())
	}
	unlinked := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/unlink", extMailDraftScopeBody(6, ``)), 200))
	if unlinked.AILinkedSessionKey != "" || unlinked.Revision != 7 {
		t.Fatalf("unlinked=%+v want private again at rev7", unlinked)
	}
	// No pending diff exists yet; apply is a typed 409, state untouched.
	none := mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/apply-diff", extMailDraftScopeBody(7, ``)), 409)
	if none["error"] != "no_pending_diff" {
		t.Fatalf("apply without diff=%v", none)
	}

	// DELETE requires the revision (query) and is the only removal.
	if w := extMailDraftReq(t, fx, "DELETE", "/api/ext/chat/mail/drafts/"+id+"?"+extMailScope(), ""); w.Code != 400 {
		t.Fatalf("delete without revision=%d body=%s", w.Code, w.Body.String())
	}
	staleDelete := mailArchiveWantJSON(t, extMailDraftReq(t, fx, "DELETE",
		"/api/ext/chat/mail/drafts/"+id+"?"+extMailScope()+"&expected_revision=1", ""), 409)
	if staleDelete["current_revision"] != float64(7) {
		t.Fatalf("stale delete=%v", staleDelete)
	}
	deleted := mailArchiveWantJSON(t, extMailDraftReq(t, fx, "DELETE",
		"/api/ext/chat/mail/drafts/"+id+"?"+extMailScope()+"&expected_revision=7", ""), 200)
	if deleted["deleted"] != true || deleted["draft_id"] != id {
		t.Fatalf("deleted=%v", deleted)
	}
	if w := extMailDraftReq(t, fx, "GET", "/api/ext/chat/mail/drafts/"+id+"?"+extMailScope(), ""); w.Code != 404 {
		t.Fatalf("get after delete=%d", w.Code)
	}
}

func TestExtMailDraftPendingDiffApplyDiscardAndDirectFill(t *testing.T) {
	fx := newExtMailFixture(t)
	scope := `"plugin_id":"` + extMailTestPlugin + `","workspace_id":"w"`
	ctx := context.Background()
	strPtr := func(s string) *string { return &s }
	listPtr := func(v []string) *[]string { return &v }

	// Human-edited + linked: the AI proposal attaches a pending diff
	// (with the recipient-change warning), it does not overwrite.
	created := extMailCreateDraft(t, fx, `{`+scope+`,"subject":"Hello","body":"v1","to":["a@example.invalid"]}`)
	id := created.DraftID
	extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "PATCH",
		"/api/ext/chat/mail/drafts/"+id, extMailDraftScopeBody(1, `,"body":"human words"`)), 200))
	extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/link", extMailDraftScopeBody(2, `,"session_key":"sess-reply-7"`)), 200))

	proposal, err := fx.d.extChat.ProposeMailDraftEdit(ctx, wschat.ProposeMailDraftEditInput{
		AllowedPlugins: []string{extMailTestPlugin}, PluginID: extMailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-reply-7", DraftID: id, ExpectedRevision: 3,
		Body: strPtr("ai words"), To: listPtr([]string{"b@example.invalid"}),
	})
	if err != nil || proposal.DirectFill {
		t.Fatalf("propose={direct_fill:%v draft:%+v} err=%v want pending diff", proposal.DirectFill, proposal.Draft, err)
	}
	view := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "GET",
		"/api/ext/chat/mail/drafts/"+id+"?"+extMailScope(), ""), 200))
	if view.Revision != 4 || view.Body != "human words" || view.PendingAI == nil ||
		!view.PendingAI.RecipientChanged || view.PendingAI.ProposedBody != "ai words" {
		t.Fatalf("pending view=%+v", view)
	}

	// Stale apply conflicts with the current revision and preserves the
	// human content and the pending diff.
	stale := mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/apply-diff", extMailDraftScopeBody(2, ``)), 409)
	if stale["current_revision"] != float64(4) {
		t.Fatalf("stale apply=%v", stale)
	}
	applied := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/apply-diff", extMailDraftScopeBody(4, ``)), 200))
	if applied.Body != "ai words" || applied.PendingAI != nil || applied.Revision != 5 ||
		len(applied.To) != 1 || applied.To[0] != "b@example.invalid" {
		t.Fatalf("applied=%+v", applied)
	}
	// Undo after apply restores the human text (apply is undoable).
	undone := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/undo", extMailDraftScopeBody(5, ``)), 200))
	if undone.Body != "human words" {
		t.Fatalf("undone=%+v", undone)
	}
	// A fresh proposal can be discarded without touching content.
	if _, err := fx.d.extChat.ProposeMailDraftEdit(ctx, wschat.ProposeMailDraftEditInput{
		AllowedPlugins: []string{extMailTestPlugin}, PluginID: extMailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-reply-7", DraftID: id, ExpectedRevision: 6, Body: strPtr("ai again"),
	}); err != nil {
		t.Fatal(err)
	}
	discarded := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+id+"/discard-diff", extMailDraftScopeBody(7, ``)), 200))
	if discarded.Body != "human words" || discarded.PendingAI != nil {
		t.Fatalf("discarded=%+v", discarded)
	}

	// Empty/untouched draft: the AI proposal fills immediately.
	empty := extMailCreateDraft(t, fx, `{`+scope+`}`)
	extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+empty.DraftID+"/link", extMailDraftScopeBody(1, `,"session_key":"sess-reply-7"`)), 200))
	fill, err := fx.d.extChat.ProposeMailDraftEdit(ctx, wschat.ProposeMailDraftEditInput{
		AllowedPlugins: []string{extMailTestPlugin}, PluginID: extMailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-reply-7", DraftID: empty.DraftID, ExpectedRevision: 2, Body: strPtr("filled by ai"),
	})
	if err != nil || !fill.DirectFill {
		t.Fatalf("direct fill=%+v err=%v", fill, err)
	}
	view = extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "GET",
		"/api/ext/chat/mail/drafts/"+empty.DraftID+"?"+extMailScope(), ""), 200))
	if view.Body != "filled by ai" || view.PendingAI != nil {
		t.Fatalf("filled view=%+v", view)
	}
}

func TestExtMailDraftSendIsHumanOnlyWithAttachment(t *testing.T) {
	fx := newExtMailFixture(t)
	scope := `"plugin_id":"` + extMailTestPlugin + `","workspace_id":"w"`
	ctx := context.Background()

	created := extMailCreateDraft(t, fx, `{`+scope+`,"subject":"Report","body":"see attachment","to":["reader@example.invalid"]}`)
	blob, err := fx.archive.PutBlob(ctx, wsmailarchive.Owner{
		PluginID: extMailTestPlugin, WorkspaceExtID: "w", DraftID: created.DraftID,
	}, strings.NewReader("attach-bytes"), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	patched := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "PATCH",
		"/api/ext/chat/mail/drafts/"+created.DraftID,
		extMailDraftScopeBody(1, fmt.Sprintf(`,"attachments":[{"sha256":%q,"filename":"a.txt","mime":"text/plain","size_bytes":%d}]`, blob.SHA256, blob.SizeBytes))), 200))
	if patched.Revision != 2 || len(patched.Attachments) != 1 || patched.Attachments[0].SHA256 != blob.SHA256 {
		t.Fatalf("patched=%+v", patched)
	}

	send := func(revision int64, sameOrigin bool) *httptest.ResponseRecorder {
		return mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/mail/drafts/"+created.DraftID+"/send",
			extMailDraftScopeBody(revision, ``), sameOrigin)
	}
	// Cross-origin requests never reach the handler; stale revisions
	// conflict before any adapter call.
	if w := send(2, false); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin send=%d body=%s", w.Code, w.Body.String())
	}
	stale := mailArchiveWantJSON(t, send(1, true), 409)
	if stale["current_revision"] != float64(2) {
		t.Fatalf("stale send=%v", stale)
	}
	for _, call := range fx.calls() {
		if call == wschat.MethodMsgSend {
			t.Fatal("msg/send dispatched before the human send route succeeded")
		}
	}

	result := mailArchiveWantJSON(t, send(2, true), 200)
	if result["draft_id"] != created.DraftID || result["ext_msg_id"] == nil || result["ext_msg_id"] == "" {
		t.Fatalf("send result=%v", result)
	}
	if strings.Contains(fmt.Sprint(result), fx.archiveDir) {
		t.Fatalf("send result leaked a server path: %v", result)
	}
	// The adapter received mail_meta plus the staged attachment, and the
	// draft is settled (no longer gettable as a draft).
	fx.rt.mu.Lock()
	var sent map[string]any
	for i := len(fx.rt.calls) - 1; i >= 0; i-- {
		if fx.rt.calls[i] == wschat.MethodMsgSend {
			sent = fx.rt.requests[i]
			break
		}
	}
	fx.rt.mu.Unlock()
	if sent == nil {
		t.Fatal("adapter never received msg/send")
	}
	meta, _ := sent["mail_meta"].(map[string]any)
	if meta["subject"] != "Report" {
		t.Fatalf("sent mail_meta=%v", meta)
	}
	if atts, _ := sent["attachments"].([]any); len(atts) != 1 {
		t.Fatalf("sent attachments=%v want 1 staged", sent["attachments"])
	}
	if w := extMailDraftReq(t, fx, "GET", "/api/ext/chat/mail/drafts/"+created.DraftID+"?"+extMailScope(), ""); w.Code != 404 {
		t.Fatalf("get settled draft=%d", w.Code)
	}
}

func TestExtMailDraftStreamUpgradeRequiredIsRetryable(t *testing.T) {
	fx := newExtMailFixture(t)
	scope := `"plugin_id":"` + extMailTestPlugin + `","workspace_id":"w"`
	ctx := context.Background()

	// Drop mail_archive_stream: an oversized regular attachment must
	// fail closed before any adapter call, explicitly retryable.
	snap, _ := fx.rt.Snapshot(extMailTestPlugin)
	caps := make([]string, 0, len(snap.Capabilities))
	for _, cap := range snap.Capabilities {
		if cap != wsext.CapabilityMailArchiveStream {
			caps = append(caps, cap)
		}
	}
	snap.Capabilities = caps
	fx.rt.set(extMailTestPlugin, snap)

	created := extMailCreateDraft(t, fx, `{`+scope+`,"subject":"Big","body":"x","to":["reader@example.invalid"]}`)
	payload := bytes.NewReader(make([]byte, wsext.DefaultBlobMaxSizeBytes+1))
	blob, err := fx.archive.PutBlob(ctx, wsmailarchive.Owner{
		PluginID: extMailTestPlugin, WorkspaceExtID: "w", DraftID: created.DraftID,
	}, payload, "application/octet-stream", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "PATCH",
		"/api/ext/chat/mail/drafts/"+created.DraftID,
		extMailDraftScopeBody(1, fmt.Sprintf(`,"attachments":[{"sha256":%q,"filename":"big.bin","mime":"application/octet-stream","size_bytes":%d}]`, blob.SHA256, blob.SizeBytes))), 200))

	body := mailArchiveWantJSON(t, extMailDraftReq(t, fx, "POST",
		"/api/ext/chat/mail/drafts/"+created.DraftID+"/send", extMailDraftScopeBody(2, ``)), 409)
	if body["error"] != "stream_upgrade_required" || body["retryable"] != true || body["upgrade_required"] != true {
		t.Fatalf("upgrade-required body=%v", body)
	}
	for _, call := range fx.calls() {
		if call == wschat.MethodMsgSend {
			t.Fatal("oversized send dispatched to a legacy adapter")
		}
	}
	// The draft is untouched at its revision for a later retry.
	view := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "GET",
		"/api/ext/chat/mail/drafts/"+created.DraftID+"?"+extMailScope(), ""), 200))
	if view.Revision != 2 || len(view.Attachments) != 1 {
		t.Fatalf("draft after failed send=%+v", view)
	}
}

func TestExtMailProposalAliasHTTPCompatibility(t *testing.T) {
	fx := newExtMailFixture(t)
	ctx := context.Background()

	createLinked := func(body string) wschat.CreateLinkedMailDraftResult {
		t.Helper()
		res, err := fx.d.extChat.CreateLinkedMailDraft(ctx, wschat.CreateLinkedMailDraftInput{
			AllowedPlugins: []string{extMailTestPlugin}, PluginID: extMailTestPlugin, WorkspaceID: "w",
			SessionKey: "sess-reply-9", Subject: "Alias", Body: body, To: []string{"reader@example.invalid"},
			FocusMode: wschat.MailDraftFocusBackground,
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Known mail proposal IDs (proposal_id == draft_id) resolve through
	// the direct draft lookup; the Chat proposal tray stays chat-only.
	alias := createLinked("alias body")
	id := alias.ProposalID
	if id == "" || id != alias.Draft.DraftID {
		t.Fatalf("alias=%+v want proposal_id==draft_id", alias)
	}
	view := extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "GET",
		"/api/ext/chat/mail/drafts/"+id+"?"+extMailScope(), ""), 200))
	if view.Origin != "ai" || view.Body != "alias body" {
		t.Fatalf("draft lookup=%+v", view)
	}
	tray := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
		"/api/ext/chat/proposals?plugin_id="+extMailTestPlugin+"&workspace_id=w", "", false), 200)
	if raw, _ := json.Marshal(tray); strings.Contains(string(raw), id) {
		t.Fatalf("chat tray listed the mail alias: %s", raw)
	}

	// Legacy human proposal actions dispatch via the Service alias:
	// PATCH edits the draft, approve performs the human-only send.
	patched := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "PATCH", "/api/ext/chat/proposals/"+id,
		`{"payload":{"text_md":"alias edited","mail_meta":{"subject":"Alias 2","to":["reader@example.invalid"]}}}`, true), 200)
	if raw, _ := json.Marshal(patched["proposal"]); !strings.Contains(string(raw), "alias edited") {
		t.Fatalf("patched proposal=%s", raw)
	}
	view = extMailDecodeDraft(t, mailArchiveWantJSON(t, extMailDraftReq(t, fx, "GET",
		"/api/ext/chat/mail/drafts/"+id+"?"+extMailScope(), ""), 200))
	if view.Body != "alias edited" {
		t.Fatalf("draft after alias patch=%+v", view)
	}
	approved := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/proposals/"+id+"/approve", "", true), 200)
	prop, _ := json.Marshal(approved["proposal"])
	if !strings.Contains(string(prop), `"status":"sent"`) {
		t.Fatalf("approved proposal=%s want sent", prop)
	}

	// Dismiss settles a second alias as dismissed and removes the draft.
	second := createLinked("dismiss me")
	dismissed := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "POST",
		"/api/ext/chat/proposals/"+second.ProposalID+"/dismiss", "", true), 200)
	prop, _ = json.Marshal(dismissed["proposal"])
	if !strings.Contains(string(prop), `"status":"dismissed"`) {
		t.Fatalf("dismissed proposal=%s want dismissed", prop)
	}
	if w := extMailDraftReq(t, fx, "GET", "/api/ext/chat/mail/drafts/"+second.Draft.DraftID+"?"+extMailScope(), ""); w.Code != 404 {
		t.Fatalf("get dismissed draft=%d", w.Code)
	}

	// A private human-started draft was never issued as an alias and
	// must not resolve (or leak) through the legacy proposal routes.
	private := extMailCreateDraft(t, fx, `{"plugin_id":"`+extMailTestPlugin+`","workspace_id":"w","body":"private human words"}`)
	if w := mailArchiveRequest(fx.mux, "PATCH", "/api/ext/chat/proposals/"+private.DraftID,
		`{"payload":{"text_md":"alias overwrite"}}`, true); w.Code != 404 {
		t.Fatalf("private draft via proposal patch=%d body=%s want legacy 404", w.Code, w.Body.String())
	}
	if w := mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/proposals/"+private.DraftID+"/dismiss", "", true); w.Code != 404 {
		t.Fatalf("private draft via proposal dismiss=%d body=%s want legacy 404", w.Code, w.Body.String())
	}
}

func TestExtMailDraftEventsAreMetadataOnly(t *testing.T) {
	fx := newExtMailFixture(t)
	ctx := context.Background()
	server := httptest.NewServer(fx.mux)
	defer server.Close()
	lines, stop := extChatOpenStream(t, server, "/api/ext/chat/events?plugin_id="+extMailTestPlugin)
	defer stop()

	// A human create publishes mail.draft.created over SSE with
	// revision + metadata only: no body, recipients or session key.
	created := extMailCreateDraft(t, fx, `{"plugin_id":"`+extMailTestPlugin+`","workspace_id":"w","subject":"S","body":"eventbodytoken","to":["reader@example.invalid"]}`)
	event := extChatNextEvent(t, lines, "mail.draft.created")
	raw, _ := json.Marshal(event.Payload)
	for _, leaked := range []string{"eventbodytoken", "reader@example.invalid", created.AILinkedSessionKey, fx.archiveDir} {
		if leaked != "" && strings.Contains(string(raw), leaked) {
			t.Fatalf("event leaked %q: %s", leaked, raw)
		}
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["draft_id"] != created.DraftID || payload["revision"] != float64(1) {
		t.Fatalf("event payload=%s", raw)
	}
	if _, ok := payload["focus_mode"]; ok {
		t.Fatalf("human create carried focus_mode: %s", raw)
	}

	// An AI background create carries the validated focus_mode and the
	// notice dot, still metadata-only.
	if _, err := fx.d.extChat.CreateLinkedMailDraft(ctx, wschat.CreateLinkedMailDraftInput{
		AllowedPlugins: []string{extMailTestPlugin}, PluginID: extMailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-reply-9", Body: "ai secret body", FocusMode: wschat.MailDraftFocusBackground,
	}); err != nil {
		t.Fatal(err)
	}
	event = extChatNextEvent(t, lines, "mail.draft.created")
	raw, _ = json.Marshal(event.Payload)
	if strings.Contains(string(raw), "ai secret body") || strings.Contains(string(raw), "sess-reply-9") {
		t.Fatalf("ai event leaked content/session: %s", raw)
	}
	payload = map[string]any{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["focus_mode"] != "background" || payload["has_notice_dot"] != true {
		t.Fatalf("ai event payload=%s want background+notice", raw)
	}

	// Even a hostile direct publish is projected down before fan-out:
	// unknown/bogus fields and focus modes never reach viewers.
	sub, unsubscribe, ok := fx.d.extChatEvents.subscribe(extMailTestPlugin)
	if !ok {
		t.Fatal("subscribe")
	}
	defer unsubscribe()
	fx.d.extChatEvents.publish(extMailTestPlugin, []wsext.ProjectionEvent{{
		Kind: "mail.draft.updated",
		Payload: map[string]any{
			"draft_id": "d1", "plugin_id": extMailTestPlugin, "workspace_ext_id": "w", "revision": 9,
			"origin": "ai", "tab_open": true, "has_notice_dot": false, "focus_mode": "bogus-mode",
			"body": "leakbody", "session_key": "leaksession", "path": "/etc/passwd",
		},
	}})
	frame := extChatQueuedFrame(t, sub.frames)
	if frame.kind != "mail.draft.updated" {
		t.Fatalf("frame=%+v", frame)
	}
	for _, leaked := range []string{"leakbody", "leaksession", "/etc/passwd", "bogus-mode"} {
		if strings.Contains(string(frame.data), leaked) {
			t.Fatalf("projected frame leaked %q: %s", leaked, frame.data)
		}
	}
}

func TestExtMailDraftErrorMapping(t *testing.T) {
	fx := newExtMailFixture(t)
	newRecorder := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		// The route gate sets this header in production; mirror it here.
		w.Header().Set("Cache-Control", "private, no-store")
		return w
	}
	// The stream-upgrade sentinel is reported explicitly retryable.
	w := newRecorder()
	fx.d.extMailError(w, fmt.Errorf("wrap: %w", wschat.ErrMailDraftStreamUpgradeRequired))
	body := mailArchiveWantJSON(t, w, 409)
	if body["error"] != "stream_upgrade_required" || body["retryable"] != true || body["upgrade_required"] != true {
		t.Fatalf("upgrade mapping=%v", body)
	}
	// Not-found and conflict shapes stay typed for the owner UI.
	w = newRecorder()
	fx.d.extMailError(w, wschat.ErrMailDraftNotFound)
	if body := mailArchiveWantJSON(t, w, 404); body["error"] != "not_found" || body["retryable"] != false {
		t.Fatalf("not-found mapping=%v", body)
	}
	w = newRecorder()
	fx.d.extMailError(w, &wschat.MailDraftRevisionConflictError{DraftID: "d1", CurrentRevision: 7, ExpectedRevision: 3})
	body = mailArchiveWantJSON(t, w, 409)
	if body["current_revision"] != float64(7) || body["expected_revision"] != float64(3) || body["draft_id"] != "d1" {
		t.Fatalf("conflict mapping=%v", body)
	}
}
