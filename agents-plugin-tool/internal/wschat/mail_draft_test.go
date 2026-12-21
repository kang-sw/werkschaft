package wschat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

type mailDraftEventCapture struct {
	kinds   []string
	payload []any
}

func (c *mailDraftEventCapture) publish(_ string, events []wsext.ProjectionEvent) {
	for _, e := range events {
		c.kinds = append(c.kinds, e.Kind)
		c.payload = append(c.payload, e.Payload)
	}
}

func (c *mailDraftEventCapture) payloadJSON() string {
	raw, _ := json.Marshal(c.payload)
	return string(raw)
}

func mailDraftFixture(t *testing.T) (*Service, *serviceRuntime, *wsext.CacheStore, *wsmailarchive.Store, *mailDraftEventCapture) {
	t.Helper()
	svc, runtime, cache, _, archive := openMailSendPhase(t, t.TempDir(), t.TempDir(), true)
	capture := &mailDraftEventCapture{}
	svc.opts.Publish = capture.publish
	upsertBatch(context.Background(), t, cache, mailTestPlugin, mailConvRecord("sent", "sent"))
	return svc, runtime, cache, archive, capture
}

func seedMailDraftSource(t *testing.T, archive *wsmailarchive.Store, rootFolder string) {
	t.Helper()
	ctx := context.Background()
	put := func(id, folder, root, reply string, sortMS int64) {
		m := wsmailarchive.Message{
			PluginID: mailTestPlugin, WorkspaceExtID: "w", ExtMsgID: id,
			FolderExtID: folder, FolderRole: folder, ThreadRootID: root, InReplyTo: reply,
			SortKey: sortMS, SortKeyText: fmt.Sprintf("%020d:%020d", sortMS, 0),
			SentAt:     formatMailArchiveTime(time.UnixMilli(sortMS).UTC()),
			SenderName: "Sender", SenderEmail: "sender@example.invalid",
			Subject: "Subject " + id, PlainFallback: "plain", TextMD: "plain", SizeBytes: 10,
		}
		if err := archive.PutMessage(ctx, m); err != nil {
			t.Fatalf("PutMessage %s: %v", id, err)
		}
	}
	put("root", rootFolder, "rt-1", "", 1000)
	put("rep", "sent", "rt-1", "root", 2000)
}

func TestMailDraftHumanLifecycleViewsAndSSE(t *testing.T) {
	svc, _, _, _, capture := mailDraftFixture(t)
	ctx := context.Background()

	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w",
		Subject: "hello", Body: "draft body", To: []string{"a@example.invalid"},
	})
	if err != nil {
		t.Fatalf("CreateMailDraft: %v", err)
	}
	if created.AILinkedSessionKey != "" || created.Origin != "human" || created.Revision != 1 || !created.TabOpen {
		t.Fatalf("created = %+v, want private human draft rev1 tab open", created)
	}
	raw, _ := json.Marshal(created)
	if strings.Contains(string(raw), "undo") {
		t.Fatalf("owner view leaked undo stack: %s", raw)
	}
	id := created.DraftID

	// Revision-checked edit + typed conflict with current revision.
	updated, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, 1, MailDraftEdit{Body: strPtrForTest("v2")})
	if err != nil || updated.Revision != 2 || updated.Body != "v2" || updated.Subject != "hello" {
		t.Fatalf("update = %+v err=%v", updated, err)
	}
	_, err = svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, 1, MailDraftEdit{Body: strPtrForTest("stale")})
	var conflict *MailDraftRevisionConflictError
	if !errors.As(err, &conflict) || conflict.CurrentRevision != 2 || !errors.Is(err, ErrMailDraftRevisionConflict) {
		t.Fatalf("stale update = %v, want typed conflict at 2", err)
	}

	// Summary list: metadata only (no body text), bounded.
	summaries, err := svc.ListMailDrafts(ctx, mailTestPlugin, "w", 10)
	if err != nil || len(summaries) != 1 || summaries[0].DraftID != id || summaries[0].ToCount != 1 {
		t.Fatalf("summaries = %+v err=%v", summaries, err)
	}
	sraw, _ := json.Marshal(summaries)
	if strings.Contains(string(sraw), "v2") || strings.Contains(string(sraw), "sess") {
		t.Fatalf("summary leaked body/session: %s", sraw)
	}

	// Close tab preserves the draft; explicit CAS delete removes it and
	// settles the alias as dismissed.
	closed, err := svc.SetMailDraftTabOpen(ctx, mailTestPlugin, "w", id, 2, false)
	if err != nil || closed.TabOpen || closed.Revision != 3 {
		t.Fatalf("close tab = %+v err=%v", closed, err)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); err != nil {
		t.Fatalf("closed-tab draft must remain readable: %v", err)
	}
	if err := svc.DeleteMailDraft(ctx, mailTestPlugin, "w", id, 2); !errors.Is(err, ErrMailDraftRevisionConflict) {
		t.Fatalf("stale delete = %v, want conflict", err)
	}
	if err := svc.DeleteMailDraft(ctx, mailTestPlugin, "w", id, 3); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("deleted get = %v, want not found", err)
	}
	alias, found, err := svc.MailDraftAliasByID(ctx, id)
	if err != nil || !found || alias.ProposalID != id || alias.Mode != "manual" ||
		alias.Status != wsmailarchive.DraftAliasDismissed || alias.DraftExists {
		t.Fatalf("alias = %+v found=%v err=%v", alias, found, err)
	}

	// SSE: created/updated/deleted, metadata-only (revisioned, no body).
	joined := strings.Join(capture.kinds, ",")
	for _, want := range []string{"mail.draft.created", "mail.draft.updated", "mail.draft.deleted"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("SSE kinds = %q, want %s present", joined, want)
		}
	}
	payload := capture.payloadJSON()
	if strings.Contains(payload, "draft body") || strings.Contains(payload, "v2") || strings.Contains(payload, "undo") {
		t.Fatalf("SSE payload leaked content: %s", payload)
	}
}

func strPtrForTest(s string) *string { return &s }

func TestMailDraftAIHostsGrantsAndFocus(t *testing.T) {
	svc, runtime, cache, archive, capture := mailDraftFixture(t)
	ctx := context.Background()
	seedMailDraftSource(t, archive, "inbox")
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", true, false)
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "sent", true, false)
	allowed := []string{mailTestPlugin}

	input := CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		InReplyTo: "rep", ReplyThreadID: "rt-1", Subject: "re: hi", Body: "ai reply",
		FocusMode: MailDraftFocusBackground,
	}
	created, err := svc.CreateLinkedMailDraft(ctx, input)
	if err != nil {
		t.Fatalf("CreateLinkedMailDraft: %v", err)
	}
	if created.ProposalID != created.Draft.DraftID || created.Mode != "manual" ||
		created.Status != wsmailarchive.DraftAliasPending || created.FocusMode != MailDraftFocusBackground {
		t.Fatalf("created result = %+v", created)
	}
	if !created.Draft.HasNoticeDot || !created.Draft.TabOpen || created.Draft.Revision != 1 {
		t.Fatalf("background draft posture = %+v, want tab open with notice dot", created.Draft)
	}
	payload := capture.payloadJSON()
	if !strings.Contains(payload, `"focus_mode":"background"`) || strings.Contains(payload, "sess-1") || strings.Contains(payload, "ai reply") {
		t.Fatalf("SSE created payload = %s, want focus only, no session/body", payload)
	}
	id := created.Draft.DraftID

	// Owner session reads it.
	got, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", DraftID: id,
	})
	if err != nil || got.Body != "ai reply" {
		t.Fatalf("owner get = %+v err=%v", got, err)
	}
	// Every denial is the same error: foreign session, blank session,
	// unallowed plugin, disabled plugin.
	denials := []GetLinkedMailDraftInput{
		{AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-other", DraftID: id},
		{AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: " ", DraftID: id},
		{AllowedPlugins: []string{"other-plugin"}, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", DraftID: id},
	}
	for i, denial := range denials {
		if _, err := svc.GetLinkedMailDraft(ctx, denial); !errors.Is(err, ErrMailDraftAccessDenied) {
			t.Fatalf("denial %d = %v, want ErrMailDraftAccessDenied", i, err)
		}
	}
	runtime.snap.Enabled = false
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", DraftID: id,
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("disabled plugin get = %v, want denied", err)
	}
	runtime.snap.Enabled = true

	// Revoked source folder (inbox opt-in off) denies even the owner.
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", false, false)
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", DraftID: id,
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("revoked-source get = %v, want denied", err)
	}
	// Moved thread: root moves inbox -> archive. Without an archive
	// grant still denied; with it, the owner reads again.
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", true, false)
	if _, err := archive.BulkTriage(ctx, wsmailarchive.TriageRequest{
		Action: wsmailarchive.TriageMove, PluginID: mailTestPlugin, WorkspaceExtID: "w",
		ExtMsgIDs: []string{"root"}, TargetFolderExtID: "archive", TargetFolderRole: "archive",
	}); err != nil {
		t.Fatalf("move root: %v", err)
	}
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", DraftID: id,
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("moved-ungranted get = %v, want denied", err)
	}
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "archive", true, false)
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", DraftID: id,
	}); err != nil {
		t.Fatalf("moved-granted get = %v, want allowed", err)
	}

	// Ghost reply references fail closed at create.
	if _, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		InReplyTo: "ghost", Body: "x",
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("ghost-source create = %v, want denied", err)
	}

	// Linked list is session-scoped metadata.
	list, err := svc.ListLinkedMailDrafts(ctx, ListLinkedMailDraftsInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1", Limit: 10,
	})
	if err != nil || len(list) != 1 || list[0].DraftID != id {
		t.Fatalf("linked list = %+v err=%v", list, err)
	}
	otherList, err := svc.ListLinkedMailDrafts(ctx, ListLinkedMailDraftsInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-other", Limit: 10,
	})
	if err != nil || len(otherList) != 0 {
		t.Fatalf("foreign list = %+v err=%v, want empty", otherList, err)
	}
}

func TestMailDraftAIProposeApplyUndoFlows(t *testing.T) {
	svc, _, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()
	allowed := []string{mailTestPlugin}

	// Truly empty creation (no subject/body/recipients): the direct-fill
	// path below is exercised on an untouched draft. Populated human
	// creations are protected instead — see
	// TestMailDraftHumanCreationContentPreservedAfterLink.
	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.DraftID
	linked, err := svc.LinkMailDraft(ctx, mailTestPlugin, "w", id, created.Revision, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	// Untouched (empty) draft: direct fill.
	aiBody := "ai filled"
	filled, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		DraftID: id, ExpectedRevision: linked.Revision, Body: &aiBody,
	})
	if err != nil || !filled.DirectFill || filled.Draft.Body != "ai filled" {
		t.Fatalf("direct fill = %+v err=%v", filled, err)
	}
	// Human edits → pending diff with recipient-change warning.
	human, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, filled.Draft.Revision, MailDraftEdit{
		Body: strPtrForTest("human words"), CC: &[]string{"cc@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	aiTo := []string{"new@example.invalid"}
	proposed, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		DraftID: id, ExpectedRevision: human.Revision, Body: strPtrForTest("ai rewrite"),
		To: &aiTo, CC: &[]string{},
	})
	if err != nil || proposed.DirectFill || !proposed.Draft.HasPendingAI || !proposed.Draft.RecipientChanged {
		t.Fatalf("pending propose = %+v err=%v", proposed, err)
	}
	if proposed.Draft.Body != "human words" {
		t.Fatalf("pending must preserve human body: %+v", proposed.Draft)
	}
	ownerView, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id)
	if err != nil || ownerView.PendingAI == nil || len(ownerView.PendingAI.ProposedCC) != 0 ||
		ownerView.PendingAI.SessionKey != "sess-1" {
		t.Fatalf("owner pending view = %+v err=%v", ownerView, err)
	}
	// Human edit makes the diff stale: apply conflicts, content intact.
	human2, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, proposed.Draft.Revision, MailDraftEdit{
		Body: strPtrForTest("human v3"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ApplyMailDraftDiff(ctx, mailTestPlugin, "w", id, human2.Revision); !errors.Is(err, ErrMailDraftRevisionConflict) {
		t.Fatalf("stale apply = %v, want conflict", err)
	}
	kept, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id)
	if err != nil || kept.Body != "human v3" {
		t.Fatalf("stale apply overwrote: %+v err=%v", kept, err)
	}
	// Fresh proposal + apply lands explicit recipient removal; undo
	// restores the pre-apply human content.
	reproposed, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		DraftID: id, ExpectedRevision: human2.Revision, Body: strPtrForTest("ai rewrite"),
		To: &aiTo, CC: &[]string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	applied, err := svc.ApplyMailDraftDiff(ctx, mailTestPlugin, "w", id, reproposed.Draft.Revision)
	if err != nil || applied.Body != "ai rewrite" || len(applied.CC) != 0 || len(applied.To) != 1 || applied.PendingAI != nil {
		t.Fatalf("applied = %+v err=%v", applied, err)
	}
	undone, err := svc.UndoMailDraft(ctx, mailTestPlugin, "w", id, applied.Revision)
	if err != nil || undone.Body != "human v3" || len(undone.CC) != 1 {
		t.Fatalf("undo = %+v err=%v", undone, err)
	}
	// Foreign session propose: uniform denial, no revision oracle.
	if _, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-other",
		DraftID: id, ExpectedRevision: undone.Revision, Body: strPtrForTest("x"),
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("foreign propose = %v, want denied", err)
	}
	// After unlink the former session is fully denied.
	unlinked, err := svc.UnlinkMailDraft(ctx, mailTestPlugin, "w", id, undone.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		DraftID: id, ExpectedRevision: unlinked.Revision, Body: strPtrForTest("x"),
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("post-unlink propose = %v, want denied", err)
	}
}

func TestMailDraftHumanCreationContentPreservedAfterLink(t *testing.T) {
	svc, _, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()
	allowed := []string{mailTestPlugin}

	// Human draft created WITH content (no follow-up human edit): after
	// session linking, an AI proposal must preserve that content and
	// attach a pending diff (with the recipient-change warning), never
	// direct-fill over it (Decision 4).
	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w",
		Subject: "hello", Body: "human words", To: []string{"keep@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.DraftID
	linked, err := svc.LinkMailDraft(ctx, mailTestPlugin, "w", id, created.Revision, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	aiTo := []string{"new@example.invalid"}
	proposed, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: allowed, PluginID: mailTestPlugin, WorkspaceID: "w", SessionKey: "sess-1",
		DraftID: id, ExpectedRevision: linked.Revision, Body: strPtrForTest("ai rewrite"),
		To: &aiTo,
	})
	if err != nil || proposed.DirectFill || !proposed.Draft.HasPendingAI || !proposed.Draft.RecipientChanged {
		t.Fatalf("propose on human-created draft = %+v err=%v, want pending diff", proposed, err)
	}
	if proposed.Draft.Body != "human words" || proposed.Draft.Subject != "hello" ||
		len(proposed.Draft.To) != 1 || proposed.Draft.To[0] != "keep@example.invalid" {
		t.Fatalf("proposal overwrote human creation content: %+v", proposed.Draft)
	}
	ownerView, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id)
	if err != nil || ownerView.PendingAI == nil || ownerView.PendingAI.ProposedBody != "ai rewrite" ||
		!ownerView.PendingAI.RecipientChanged {
		t.Fatalf("owner pending view = %+v err=%v, want pending ai rewrite with recipient warning", ownerView, err)
	}
}

// flipSnapshotRuntime revokes a folder opt-in on its second Snapshot
// call — i.e. after the propose pre-checks, at commit time.
type flipSnapshotRuntime struct {
	*serviceRuntime
	calls   int
	flip    func()
	flipped bool
}

func (r *flipSnapshotRuntime) Snapshot(plugin string) (wsext.PluginSnapshot, bool) {
	r.calls++
	if r.calls == 2 && !r.flipped {
		r.flipped = true
		r.flip()
	}
	return r.serviceRuntime.Snapshot(plugin)
}

func TestMailDraftAIProposeCommitTimeRevocation(t *testing.T) {
	svc, runtime, cache, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	seedMailDraftSource(t, archive, "inbox")
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", true, false)
	authorizedTestPrefs(t, cache, mailTestPlugin, "w", "sent", true, false)

	created, err := svc.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins: []string{mailTestPlugin}, PluginID: mailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-1", InReplyTo: "rep", Body: "human reply",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Draft.DraftID
	// Human-edited so the proposal would attach a pending diff.
	human, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, created.Draft.Revision, MailDraftEdit{
		Body: strPtrForTest("human edited"),
	})
	if err != nil {
		t.Fatal(err)
	}

	flip := &flipSnapshotRuntime{serviceRuntime: runtime, flip: func() {
		authorizedTestPrefs(t, cache, mailTestPlugin, "w", "inbox", false, false)
	}}
	svc.runtime = flip
	if _, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: []string{mailTestPlugin}, PluginID: mailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-1", DraftID: id, ExpectedRevision: human.Revision, Body: strPtrForTest("ai v2"),
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("commit-time revoked propose = %v, want denied", err)
	}
	if !flip.flipped {
		t.Fatal("revocation flip never ran at commit time")
	}
	svc.runtime = runtime
	current, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id)
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != human.Revision || current.Body != "human edited" || current.PendingAI != nil {
		t.Fatalf("aborted proposal wrote: %+v", current)
	}
}

func TestMailDraftSendIdempotentSettleAndAttachments(t *testing.T) {
	svc, runtime, _, archive, _ := mailDraftFixture(t)
	ctx := context.Background()

	var sentParams []SendParams
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		sentParams = append(sentParams, params)
		return reply(out, SendResult{ExtMsgID: "srv-1", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}

	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Subject: "Quarterly",
		Body: "see attached", To: []string{"reader@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.DraftID

	// Stale expected revision conflicts before any adapter call.
	if _, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: 9,
	}); !errors.Is(err, ErrMailDraftRevisionConflict) {
		t.Fatalf("stale send = %v, want conflict", err)
	}
	if len(sentParams) != 0 {
		t.Fatalf("stale send reached adapter: %v", sentParams)
	}

	// Attach a canonical archive blob, then send.
	payload := bytes.Repeat([]byte("x"), 3000)
	blob, err := archive.PutBlob(ctx, wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", DraftID: id},
		bytes.NewReader(payload), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, 1, MailDraftEdit{
		Attachments: &[]MailDraftAttachmentRef{{SHA256: blob.SHA256, Filename: "report.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes}},
	})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}

	result, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: updated.Revision,
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if result.ExtMsgID != "srv-1" || result.ClientMsgID != "maildraft_"+id+"_r"+fmt.Sprint(updated.Revision) {
		t.Fatalf("send result = %+v", result)
	}
	if len(sentParams) != 1 {
		t.Fatalf("adapter sends = %d, want 1", len(sentParams))
	}
	params := sentParams[0]
	if params.MailMeta == nil || params.MailMeta.Subject != "Quarterly" ||
		len(params.MailMeta.To) != 1 || params.ConversationExtID != "sent" {
		t.Fatalf("send params = %+v", params)
	}
	if len(params.Attachments) != 1 || params.Attachments[0].BlobID == "" ||
		params.Attachments[0].Path == "" || params.Attachments[0].SizeBytes != int64(len(payload)) ||
		params.Attachments[0].Filename != "report.txt" {
		t.Fatalf("canonical attachment resolution = %+v", params.Attachments)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("sent draft get = %v, want not found", err)
	}
	alias, found, err := svc.MailDraftAliasByID(ctx, id)
	if err != nil || !found || alias.Status != wsmailarchive.DraftAliasSent || alias.ResultExtMsgID != "srv-1" || alias.DraftExists {
		t.Fatalf("sent alias = %+v found=%v err=%v", alias, found, err)
	}
	// Retry after success: idempotent, no second adapter send.
	again, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: updated.Revision,
	})
	if err != nil || again.ExtMsgID != "srv-1" || len(sentParams) != 1 {
		t.Fatalf("idempotent retry = %+v err=%v sends=%d, want srv-1/1", again, err, len(sentParams))
	}

	// Adapter failure leaves the draft untouched at its revision; a
	// retry with the same expected revision then succeeds.
	second, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Body: "retry me", To: []string{"r@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	failNext := true
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		sentParams = append(sentParams, params)
		if failNext {
			failNext = false
			return errors.New("adapter unavailable")
		}
		return reply(out, SendResult{ExtMsgID: "srv-2", TsMs: 1700000002000, ClientMsgID: params.ClientMsgID})
	}
	if _, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: second.DraftID, ExpectedRevision: 1,
	}); err == nil {
		t.Fatal("failing adapter send must error")
	}
	intact, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", second.DraftID)
	if err != nil || intact.Revision != 1 || intact.Body != "retry me" {
		t.Fatalf("failed send mutated draft: %+v err=%v", intact, err)
	}
	retried, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: second.DraftID, ExpectedRevision: 1,
	})
	if err != nil || retried.ExtMsgID != "srv-2" {
		t.Fatalf("retry send = %+v err=%v", retried, err)
	}

	// External-link attachments fail closed before any adapter call.
	third, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Body: "ext",
		Attachments: []MailDraftAttachmentRef{{ExternalLink: true, URL: "https://files.example.invalid/x.zip", Filename: "x.zip"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	before := len(sentParams)
	if _, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: third.DraftID, ExpectedRevision: 1,
	}); err == nil {
		t.Fatal("external-attachment send must fail closed")
	}
	if len(sentParams) != before {
		t.Fatal("external send reached adapter")
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", third.DraftID); err != nil {
		t.Fatalf("external draft must survive failed send: %v", err)
	}
}
