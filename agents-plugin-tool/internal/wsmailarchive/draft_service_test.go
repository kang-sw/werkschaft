package wsmailarchive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func strPtr(s string) *string { return &s }

func slicePtr(s []string) *[]string { return &s }

func mustCreateDraft(t *testing.T, s *Store, in NewDraft) DraftWithSide {
	t.Helper()
	got, err := s.CreateDraftWithSide(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateDraftWithSide: %v", err)
	}
	return got
}

func mustGetDraft(t *testing.T, s *Store, id string) DraftWithSide {
	t.Helper()
	got, found, err := s.GetDraftWithSide(context.Background(), "p1", "w1", id)
	if err != nil || !found {
		t.Fatalf("GetDraftWithSide %s: found=%v err=%v", id, found, err)
	}
	return got
}

func TestDraftServiceCreateEditCASBoundedUndo(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created := mustCreateDraft(t, s, NewDraft{
		DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1", Origin: "human",
		Subject: "s1", Body: "b1", To: []string{" a@example.invalid ", ""},
		SourceConversationExtID: "sent",
	})
	if created.Draft.Revision != 1 || created.Draft.AILinkedSessionKey != "" ||
		created.Side.AliasState != DraftAliasPending || created.Side.SourceConversationExtID != "sent" {
		t.Fatalf("created = %+v side=%+v", created.Draft, created.Side)
	}
	if created.Draft.ToJSON != `["a@example.invalid"]` {
		t.Fatalf("recipients not normalized: %s", created.Draft.ToJSON)
	}

	updated, err := s.EditDraft(ctx, "p1", "w1", "d1", 1, DraftContentEdit{Body: strPtr("b2")})
	if err != nil {
		t.Fatalf("EditDraft: %v", err)
	}
	if updated.Draft.Revision != 2 || updated.Draft.Body != "b2" || updated.Draft.Subject != "s1" ||
		!updated.Side.HumanEdited || updated.Side.LastEditedBy != "human" {
		t.Fatalf("updated = %+v side=%+v", updated.Draft, updated.Side)
	}
	// Explicit empty recipients clear (removal), subject kept.
	updated, err = s.EditDraft(ctx, "p1", "w1", "d1", 2, DraftContentEdit{To: slicePtr([]string{})})
	if err != nil {
		t.Fatalf("EditDraft clear to: %v", err)
	}
	if updated.Draft.ToJSON != "[]" || updated.Draft.Revision != 3 {
		t.Fatalf("cleared = %+v", updated.Draft)
	}
	// Stale CAS reports the current revision to the entitled owner.
	_, err = s.EditDraft(ctx, "p1", "w1", "d1", 2, DraftContentEdit{Body: strPtr("stale")})
	var conflict *DraftRevisionConflict
	if !errors.As(err, &conflict) || conflict.CurrentRevision != 3 || conflict.ExpectedRevision != 2 {
		t.Fatalf("stale edit err = %v, want typed conflict 3 vs 2", err)
	}
	if !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("conflict must unwrap to ErrDraftRevisionConflict: %v", err)
	}
	// Cross-scope is not-found, indistinguishable.
	if _, err := s.EditDraft(ctx, "p1", "w2", "d1", 3, DraftContentEdit{Body: strPtr("x")}); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("cross-scope edit = %v, want ErrDraftNotFound", err)
	}
	// Content never carries the undo stack into the side record, and the
	// stack is bounded at MaxDraftUndoSnapshots.
	rev := int64(3)
	for i := 0; i < MaxDraftUndoSnapshots+5; i++ {
		got, err := s.EditDraft(ctx, "p1", "w1", "d1", rev, DraftContentEdit{Body: strPtr(fmt.Sprintf("body-%d", i))})
		if err != nil {
			t.Fatalf("bounded edit %d: %v", i, err)
		}
		rev = got.Draft.Revision
	}
	final := mustGetDraft(t, s, "d1")
	var stack []draftUndoSnapshot
	if err := json.Unmarshal([]byte(final.Draft.UndoStackJSON), &stack); err != nil {
		t.Fatalf("undo stack json: %v", err)
	}
	if len(stack) != MaxDraftUndoSnapshots {
		t.Fatalf("undo stack len = %d, want bounded %d", len(stack), MaxDraftUndoSnapshots)
	}
	// Tab close is not a delete: revision-checked, row preserved.
	closed, err := s.SetDraftTabOpen(ctx, "p1", "w1", "d1", rev, false)
	if err != nil || closed.Draft.TabOpen || closed.Draft.Revision != rev+1 {
		t.Fatalf("close tab = %+v err=%v", closed.Draft, err)
	}
	if _, found, _ := s.GetDraftWithSide(ctx, "p1", "w1", "d1"); !found {
		t.Fatal("closed-tab draft must remain")
	}
}

func TestDraftServiceLinkUnlinkAndPendingInvalidation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created := mustCreateDraft(t, s, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", Subject: "hi", Body: "human words",
		To: []string{"a@example.invalid"},
	})
	id := created.Draft.DraftID
	linked, err := s.LinkDraft(ctx, "p1", "w1", id, 1, "sess-1")
	if err != nil || linked.Draft.AILinkedSessionKey != "sess-1" || linked.Draft.Revision != 2 {
		t.Fatalf("link = %+v err=%v", linked.Draft, err)
	}
	// Human-edited content → proposal attaches a pending diff.
	edited, err := s.EditDraft(ctx, "p1", "w1", id, 2, DraftContentEdit{Body: strPtr("human edits")})
	if err != nil {
		t.Fatal(err)
	}
	proposed, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", id, "sess-1", edited.Draft.Revision,
		DraftAIProposal{Body: strPtr("ai rewrite"), Summary: "tighten"}, nil)
	if err != nil || direct || proposed.Draft.PendingAIDiffJSON == "" {
		t.Fatalf("propose = direct=%v draft=%+v err=%v", direct, proposed.Draft, err)
	}
	// Relink to another session invalidates the pending diff atomically.
	relinked, err := s.LinkDraft(ctx, "p1", "w1", id, proposed.Draft.Revision, "sess-2")
	if err != nil || relinked.Draft.PendingAIDiffJSON != "" || relinked.Draft.AILinkedSessionKey != "sess-2" {
		t.Fatalf("relink = %+v err=%v", relinked.Draft, err)
	}
	// Undo never restores a stale link: edit then undo keeps sess-2.
	edited2, err := s.EditDraft(ctx, "p1", "w1", id, relinked.Draft.Revision, DraftContentEdit{Body: strPtr("v3")})
	if err != nil {
		t.Fatal(err)
	}
	undone, err := s.UndoDraft(ctx, "p1", "w1", id, edited2.Draft.Revision)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if undone.Draft.AILinkedSessionKey != "sess-2" || undone.Draft.Body != "human edits" {
		t.Fatalf("undo restored link or wrong body: %+v", undone.Draft)
	}
	// Unlink makes it private again.
	unlinked, err := s.UnlinkDraft(ctx, "p1", "w1", id, undone.Draft.Revision)
	if err != nil || unlinked.Draft.AILinkedSessionKey != "" {
		t.Fatalf("unlink = %+v err=%v", unlinked.Draft, err)
	}
	// Blank/padded session keys are rejected at link time.
	if _, err := s.LinkDraft(ctx, "p1", "w1", id, unlinked.Draft.Revision, "  "); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("blank link = %v, want ErrInvalidDraft", err)
	}
	if _, err := s.LinkDraft(ctx, "p1", "w1", id, unlinked.Draft.Revision, " sess "); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("padded link = %v, want ErrInvalidDraft", err)
	}
}

func TestDraftServiceAIPendingApplyStaleAndUndo(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created := mustCreateDraft(t, s, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", Subject: "s", Body: "human body",
		To: []string{"keep@example.invalid"}, CC: []string{"drop@example.invalid"},
	})
	id := created.Draft.DraftID
	linked, err := s.LinkDraft(ctx, "p1", "w1", id, 1, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	edited, err := s.EditDraft(ctx, "p1", "w1", id, linked.Draft.Revision, DraftContentEdit{Body: strPtr("human v2")})
	if err != nil {
		t.Fatal(err)
	}
	// AI proposes: replace recipients wholesale (explicit CC removal) and
	// rewrite body. Human-edited → pending, recipientChanged flagged.
	proposedTo := []string{"new@example.invalid"}
	proposed, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", id, "sess-1", edited.Draft.Revision, DraftAIProposal{
		Body: strPtr("ai body"), To: &proposedTo, CC: slicePtr([]string{}),
	}, nil)
	if err != nil || direct {
		t.Fatalf("propose direct=%v err=%v draft=%+v", direct, err, proposed.Draft)
	}
	var pending DraftPendingDiff
	if err := json.Unmarshal([]byte(proposed.Draft.PendingAIDiffJSON), &pending); err != nil {
		t.Fatal(err)
	}
	if pending.BaseRevision != edited.Draft.Revision || !pending.RecipientChanged ||
		len(pending.ProposedCC) != 0 || pending.SessionKey != "sess-1" {
		t.Fatalf("pending = %+v", pending)
	}
	if proposed.Draft.Body != "human v2" {
		t.Fatalf("pending proposal must not overwrite human content: %+v", proposed.Draft)
	}
	// Human edits again → the pending base is stale; apply conflicts and
	// preserves the newest human content exactly.
	again, err := s.EditDraft(ctx, "p1", "w1", id, proposed.Draft.Revision, DraftContentEdit{Body: strPtr("human v3")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyPendingDraftDiff(ctx, "p1", "w1", id, again.Draft.Revision); !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("stale apply = %v, want revision conflict", err)
	}
	kept := mustGetDraft(t, s, id)
	if kept.Draft.Body != "human v3" || kept.Draft.ToJSON != `["keep@example.invalid"]` {
		t.Fatalf("stale apply overwrote human content: %+v", kept.Draft)
	}
	// Fresh proposal at the new base applies cleanly with explicit
	// recipient removal; undo then restores the pre-apply content.
	reproposed, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", id, "sess-1", again.Draft.Revision, DraftAIProposal{
		Body: strPtr("ai body"), To: &proposedTo, CC: slicePtr([]string{}),
	}, nil)
	if err != nil || direct {
		t.Fatalf("re-propose direct=%v err=%v", direct, err)
	}
	applied, err := s.ApplyPendingDraftDiff(ctx, "p1", "w1", id, reproposed.Draft.Revision)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if applied.Draft.Body != "ai body" || applied.Draft.ToJSON != `["new@example.invalid"]` ||
		applied.Draft.CcJSON != "[]" || applied.Draft.PendingAIDiffJSON != "" || !applied.Side.AIEdited {
		t.Fatalf("applied = %+v side=%+v", applied.Draft, applied.Side)
	}
	undone, err := s.UndoDraft(ctx, "p1", "w1", id, applied.Draft.Revision)
	if err != nil {
		t.Fatalf("undo apply: %v", err)
	}
	if undone.Draft.Body != "human v3" || undone.Draft.ToJSON != `["keep@example.invalid"]` ||
		undone.Draft.CcJSON != `["drop@example.invalid"]` {
		t.Fatalf("undo content = %+v", undone.Draft)
	}
	// Discard path: propose again, discard, second discard errors.
	reproposed2, _, err := s.ProposeDraftEdit(ctx, "p1", "w1", id, "sess-1", undone.Draft.Revision, DraftAIProposal{
		Body: strPtr("ai again"),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	discarded, err := s.DiscardPendingDraftDiff(ctx, "p1", "w1", id, reproposed2.Draft.Revision)
	if err != nil || discarded.Draft.PendingAIDiffJSON != "" || discarded.Draft.Body != "human v3" {
		t.Fatalf("discard = %+v err=%v", discarded.Draft, err)
	}
	if _, err := s.DiscardPendingDraftDiff(ctx, "p1", "w1", id, discarded.Draft.Revision); !errors.Is(err, ErrDraftNoPendingDiff) {
		t.Fatalf("second discard = %v, want ErrDraftNoPendingDiff", err)
	}
}

func TestDraftServiceAIDirectFillWhenUntouched(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created, err := s.CreateAIDraft(ctx, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-ai",
		Subject: "draft subject",
	})
	if err != nil {
		t.Fatalf("CreateAIDraft: %v", err)
	}
	if created.Draft.Origin != "ai" || created.Draft.AILinkedSessionKey != "sess-ai" {
		t.Fatalf("created ai draft = %+v", created.Draft)
	}
	body := "ai filled body"
	filled, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", created.Draft.DraftID, "sess-ai", 1, DraftAIProposal{Body: &body}, nil)
	if err != nil || !direct || filled.Draft.Body != "ai filled body" || filled.Draft.PendingAIDiffJSON != "" {
		t.Fatalf("direct fill = direct=%v draft=%+v err=%v", direct, filled.Draft, err)
	}
	if !filled.Side.AIEdited || filled.Side.HumanEdited {
		t.Fatalf("fill side = %+v", filled.Side)
	}
	undone, err := s.UndoDraft(ctx, "p1", "w1", created.Draft.DraftID, filled.Draft.Revision)
	if err != nil || undone.Draft.Body != "" || undone.Draft.Subject != "draft subject" {
		t.Fatalf("undo fill = %+v err=%v", undone.Draft, err)
	}
	if _, err := s.UndoDraft(ctx, "p1", "w1", created.Draft.DraftID, undone.Draft.Revision); !errors.Is(err, ErrDraftNothingToUndo) {
		t.Fatalf("second undo = %v, want ErrDraftNothingToUndo", err)
	}
	// AI creation without a session link is refused at the store too.
	if _, err := s.CreateAIDraft(ctx, NewDraft{PluginID: "p1", WorkspaceExtID: "w1"}); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("unlinked ai create = %v, want ErrInvalidDraft", err)
	}
}

func TestDraftServiceHumanCreationContentProtectedAfterLink(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Populated human creation (no separate EditDraft): the creation-time
	// content is human-authored, so after linking an AI proposal must
	// attach a pending diff — never direct-fill over it (Decision 4).
	created := mustCreateDraft(t, s, NewDraft{
		DraftID: "human-created", PluginID: "p1", WorkspaceExtID: "w1", Origin: "human",
		Subject: "hi", Body: "human words", To: []string{"keep@example.invalid"},
	})
	if !created.Side.HumanEdited || created.Side.LastEditedBy != "human" {
		t.Fatalf("populated human creation side = %+v, want HumanEdited/human", created.Side)
	}
	linked, err := s.LinkDraft(ctx, "p1", "w1", "human-created", 1, "sess-1")
	if err != nil || !linked.Side.HumanEdited {
		t.Fatalf("link = %+v err=%v, want HumanEdited preserved", linked.Side, err)
	}
	proposedTo := []string{"new@example.invalid"}
	proposed, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", "human-created", "sess-1", linked.Draft.Revision,
		DraftAIProposal{Body: strPtr("ai rewrite"), To: &proposedTo}, nil)
	if err != nil || direct || proposed.Draft.PendingAIDiffJSON == "" {
		t.Fatalf("propose = direct=%v draft=%+v err=%v, want pending diff", direct, proposed.Draft, err)
	}
	if proposed.Draft.Body != "human words" || proposed.Draft.Subject != "hi" ||
		proposed.Draft.ToJSON != `["keep@example.invalid"]` {
		t.Fatalf("proposal overwrote human creation content: %+v", proposed.Draft)
	}
	var pending DraftPendingDiff
	if err := json.Unmarshal([]byte(proposed.Draft.PendingAIDiffJSON), &pending); err != nil {
		t.Fatal(err)
	}
	if !pending.RecipientChanged || pending.ProposedBody != "ai rewrite" || pending.BaseRevision != linked.Draft.Revision {
		t.Fatalf("pending = %+v, want recipient-changed diff at linked base", pending)
	}

	// Recipients-only and attachments-only creations count as populated
	// human content too.
	for _, tc := range []struct {
		id string
		in NewDraft
	}{
		{
			id: "human-rcpt-only",
			in: NewDraft{DraftID: "human-rcpt-only", PluginID: "p1", WorkspaceExtID: "w1", Origin: "human",
				To: []string{"only@example.invalid"}},
		},
		{
			id: "human-att-only",
			in: NewDraft{DraftID: "human-att-only", PluginID: "p1", WorkspaceExtID: "w1", Origin: "human",
				Attachments: []DraftAttachmentRef{{ExternalLink: true, URL: "https://example.invalid/big.pdf", Filename: "big.pdf"}}},
		},
	} {
		got := mustCreateDraft(t, s, tc.in)
		if !got.Side.HumanEdited {
			t.Fatalf("%s creation side = %+v, want HumanEdited for populated creation", tc.id, got.Side)
		}
		ln, err := s.LinkDraft(ctx, "p1", "w1", tc.id, 1, "sess-1")
		if err != nil {
			t.Fatal(err)
		}
		prop, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", tc.id, "sess-1", ln.Draft.Revision,
			DraftAIProposal{Body: strPtr("ai fill")}, nil)
		if err != nil || direct || prop.Draft.PendingAIDiffJSON == "" || prop.Draft.Body != "" {
			t.Fatalf("%s propose = direct=%v draft=%+v err=%v, want pending diff preserving empty body", tc.id, direct, prop.Draft, err)
		}
	}
}

func TestDraftServiceLegacyHumanDraftProtectedOnMutation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Raw-API draft: no side row at all. Lean reads synthesize defaults,
	// but the first service mutation (link) must mark it accurately and
	// the AI proposal must then attach a pending diff.
	raw, err := s.CreateDraft(ctx, Draft{
		DraftID: "legacy-raw", PluginID: "p1", WorkspaceExtID: "w1", Origin: "human",
		Subject: "legacy", Body: "legacy human words", ToJSON: `["keep@example.invalid"]`,
		CcJSON: "[]", BccJSON: "[]", AttachmentsJSON: "[]",
	})
	if err != nil || raw.Revision != 1 {
		t.Fatalf("raw legacy create = %+v err=%v", raw, err)
	}
	if _, found, err := s.LookupDraftSide(ctx, "legacy-raw"); err != nil || found {
		t.Fatalf("raw legacy side found=%v err=%v, want no side row", found, err)
	}
	linked, err := s.LinkDraft(ctx, "p1", "w1", "legacy-raw", 1, "sess-legacy")
	if err != nil || !linked.Side.HumanEdited || linked.Side.LastEditedBy != "human" {
		t.Fatalf("link legacy raw = side=%+v err=%v, want accurate human mark", linked.Side, err)
	}
	proposedTo := []string{"new@example.invalid"}
	proposed, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", "legacy-raw", "sess-legacy", linked.Draft.Revision,
		DraftAIProposal{Body: strPtr("ai rewrite"), To: &proposedTo}, nil)
	if err != nil || direct || proposed.Draft.PendingAIDiffJSON == "" || proposed.Draft.Body != "legacy human words" ||
		proposed.Draft.ToJSON != `["keep@example.invalid"]` {
		t.Fatalf("legacy raw propose = direct=%v draft=%+v err=%v, want pending preserving content", direct, proposed.Draft, err)
	}

	// Legacy service row: side HumanEdited=false / LastEditedBy=human
	// with nonempty creation-time content (the pre-fix creation state).
	// Simulated by writing the content through the raw CAS, which does
	// not touch the side row.
	empty := mustCreateDraft(t, s, NewDraft{DraftID: "legacy-side", PluginID: "p1", WorkspaceExtID: "w1", Origin: "human"})
	if empty.Side.HumanEdited || empty.Side.LastEditedBy != "human" {
		t.Fatalf("empty creation side = %+v, want unmarked/human (legacy precondition)", empty.Side)
	}
	row := empty.Draft
	row.Subject = "legacy"
	row.Body = "legacy side words"
	row.ToJSON = `["keep@example.invalid"]`
	if _, err := s.UpdateDraftCAS(ctx, row, 1); err != nil {
		t.Fatalf("legacy side raw write: %v", err)
	}
	pre := mustGetDraft(t, s, "legacy-side")
	if pre.Side.HumanEdited || pre.Side.LastEditedBy != "human" || pre.Draft.Body != "legacy side words" {
		t.Fatalf("pre-mutation legacy side = %+v draft=%+v, want false/human with content", pre.Side, pre.Draft)
	}
	linked2, err := s.LinkDraft(ctx, "p1", "w1", "legacy-side", pre.Draft.Revision, "sess-legacy")
	if err != nil || !linked2.Side.HumanEdited {
		t.Fatalf("link legacy side = side=%+v err=%v, want HumanEdited normalized", linked2.Side, err)
	}
	proposed2, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", "legacy-side", "sess-legacy", linked2.Draft.Revision,
		DraftAIProposal{Body: strPtr("ai rewrite")}, nil)
	if err != nil || direct || proposed2.Draft.PendingAIDiffJSON == "" || proposed2.Draft.Body != "legacy side words" {
		t.Fatalf("legacy side propose = direct=%v draft=%+v err=%v, want pending preserving content", direct, proposed2.Draft, err)
	}
}

func TestDraftServiceAIDirectFillNotHumanAuthored(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Human-origin EMPTY draft: an AI direct fill is AI-authored content,
	// so a later AI proposal still direct-fills (with undo) instead of
	// being misclassified as overwriting human content.
	empty := mustCreateDraft(t, s, NewDraft{DraftID: "human-empty", PluginID: "p1", WorkspaceExtID: "w1", Origin: "human"})
	if empty.Side.HumanEdited {
		t.Fatalf("empty human creation side = %+v, want unmarked", empty.Side)
	}
	linked, err := s.LinkDraft(ctx, "p1", "w1", "human-empty", 1, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	proposedTo := []string{"ai@example.invalid"}
	filled, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", "human-empty", "sess-1", linked.Draft.Revision,
		DraftAIProposal{Body: strPtr("ai filled"), To: &proposedTo}, nil)
	if err != nil || !direct || filled.Draft.Body != "ai filled" || filled.Side.HumanEdited || filled.Side.LastEditedBy != "ai" {
		t.Fatalf("first fill = direct=%v draft=%+v side=%+v err=%v, want direct AI fill", direct, filled.Draft, filled.Side, err)
	}
	revised, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", "human-empty", "sess-1", filled.Draft.Revision,
		DraftAIProposal{Body: strPtr("ai revised")}, nil)
	if err != nil || !direct || revised.Draft.Body != "ai revised" || revised.Draft.PendingAIDiffJSON != "" || revised.Side.HumanEdited {
		t.Fatalf("second fill = direct=%v draft=%+v side=%+v err=%v, want direct fill again", direct, revised.Draft, revised.Side, err)
	}
	undone, err := s.UndoDraft(ctx, "p1", "w1", "human-empty", revised.Draft.Revision)
	if err != nil || undone.Draft.Body != "ai filled" {
		t.Fatalf("undo second fill = %+v err=%v, want first AI fill restored", undone.Draft, err)
	}

	// AI-origin populated draft: creation alone never marks human
	// authorship, so proposals keep direct-filling with undo.
	aiCreated, err := s.CreateAIDraft(ctx, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", DraftID: "ai-populated", AILinkedSessionKey: "sess-ai",
		Subject: "ai subject", Body: "ai body",
	})
	if err != nil || aiCreated.Side.HumanEdited {
		t.Fatalf("ai populated creation = %+v err=%v, want unmarked", aiCreated.Side, err)
	}
	aiFilled, direct, err := s.ProposeDraftEdit(ctx, "p1", "w1", "ai-populated", "sess-ai", 1,
		DraftAIProposal{Body: strPtr("ai revised body")}, nil)
	if err != nil || !direct || aiFilled.Draft.Body != "ai revised body" || aiFilled.Side.HumanEdited {
		t.Fatalf("ai-origin propose = direct=%v draft=%+v side=%+v err=%v, want direct fill", direct, aiFilled.Draft, aiFilled.Side, err)
	}
}

func TestDraftServiceAIFailClosedNoRevisionLeak(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created := mustCreateDraft(t, s, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", Body: "secret draft body",
	})
	id := created.Draft.DraftID
	linked, err := s.LinkDraft(ctx, "p1", "w1", id, 1, "sess-owner")
	if err != nil {
		t.Fatal(err)
	}
	rev := linked.Draft.Revision
	// Foreign session: denied, and the error must not carry the revision.
	_, _, err = s.ProposeDraftEdit(ctx, "p1", "w1", id, "sess-other", rev, DraftAIProposal{Body: strPtr("x")}, nil)
	if !errors.Is(err, ErrDraftAccessDenied) {
		t.Fatalf("foreign propose = %v, want ErrDraftAccessDenied", err)
	}
	if strings.Contains(err.Error(), "revision") {
		t.Fatalf("denial leaked revision: %v", err)
	}
	// Blank session likewise.
	if _, _, err := s.ProposeDraftEdit(ctx, "p1", "w1", id, "  ", rev, DraftAIProposal{Body: strPtr("x")}, nil); !errors.Is(err, ErrDraftAccessDenied) {
		t.Fatalf("blank propose = %v, want ErrDraftAccessDenied", err)
	}
	// Linked get filters in SQL: foreign session sees nothing.
	if _, found, err := s.GetLinkedDraftWithSide(ctx, "p1", "w1", id, "sess-other"); err != nil || found {
		t.Fatalf("foreign get found=%v err=%v, want false/nil", found, err)
	}
	// CAS-vs-relink race, serialized: owner unlinks after the AI session
	// read the revision; the stale AI commit then denies (link first),
	// it does not surface as a revision conflict oracle.
	unlinked, err := s.UnlinkDraft(ctx, "p1", "w1", id, rev)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.ProposeDraftEdit(ctx, "p1", "w1", id, "sess-owner", rev, DraftAIProposal{Body: strPtr("x")}, nil)
	if !errors.Is(err, ErrDraftAccessDenied) {
		t.Fatalf("post-unlink propose = %v, want ErrDraftAccessDenied", err)
	}
	_ = unlinked
	// Same-session stale revision DOES surface the typed conflict (the
	// session is the entitled holder after the link check passes).
	relayed, err := s.LinkDraft(ctx, "p1", "w1", id, unlinked.Draft.Revision, "sess-owner")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.ProposeDraftEdit(ctx, "p1", "w1", id, "sess-owner", rev, DraftAIProposal{Body: strPtr("x")}, nil)
	var conflict *DraftRevisionConflict
	if !errors.As(err, &conflict) || conflict.CurrentRevision != relayed.Draft.Revision {
		t.Fatalf("same-session stale propose = %v, want typed conflict at %d", err, relayed.Draft.Revision)
	}
}

func TestDraftServiceAttachmentsRetainedForUndo(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "b"})
	id := created.Draft.DraftID
	payload := makePayload(3000)
	blob, err := s.PutBlob(ctx, created.Draft.Owner(), bytes.NewReader(payload), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ref := DraftAttachmentRef{SHA256: blob.SHA256, Filename: "a.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes}
	attached, err := s.EditDraft(ctx, "p1", "w1", id, 1, DraftContentEdit{Attachments: &[]DraftAttachmentRef{ref}})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if len(attached.Draft.BlobSHAs) != 1 || attached.Draft.BlobSHAs[0] != blob.SHA256 {
		t.Fatalf("attached refs = %v", attached.Draft.BlobSHAs)
	}
	removed, err := s.EditDraft(ctx, "p1", "w1", id, attached.Draft.Revision, DraftContentEdit{Attachments: &[]DraftAttachmentRef{}})
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	// The blob stays referenced for undo even though the visible
	// attachment list is now empty.
	if len(removed.Draft.BlobSHAs) != 1 {
		t.Fatalf("retained refs after removal = %v, want undo retention", removed.Draft.BlobSHAs)
	}
	undone, err := s.UndoDraft(ctx, "p1", "w1", id, removed.Draft.Revision)
	if err != nil {
		t.Fatalf("undo removal: %v", err)
	}
	atts, err := parseAttachments(undone.Draft)
	if err != nil || len(atts) != 1 || atts[0].SHA256 != blob.SHA256 {
		t.Fatalf("undo attachments = %+v err=%v", atts, err)
	}
	// A hash owned only in another scope never attaches here.
	other := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w2", Body: "other"})
	otherBlob, err := s.PutBlob(ctx, other.Draft.Owner(), bytes.NewReader(makePayload(100)), "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditDraft(ctx, "p1", "w1", id, undone.Draft.Revision, DraftContentEdit{
		Attachments: &[]DraftAttachmentRef{{SHA256: otherBlob.SHA256, Filename: "x"}},
	}); !errors.Is(err, ErrBlobAccessDenied) && !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("cross-scope attach = %v, want access denied", err)
	}
	// Raw-path-shaped refs are invalid by construction (no such field)
	// and malformed hashes are rejected before touching the store.
	if _, err := s.EditDraft(ctx, "p1", "w1", id, undone.Draft.Revision, DraftContentEdit{
		Attachments: &[]DraftAttachmentRef{{SHA256: "/etc/passwd"}},
	}); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("path-shaped sha = %v, want ErrInvalidDraft", err)
	}
	// External refs are metadata-only and round-trip.
	withExt, err := s.EditDraft(ctx, "p1", "w1", id, undone.Draft.Revision, DraftContentEdit{
		Attachments: &[]DraftAttachmentRef{{ExternalLink: true, URL: "https://files.example.invalid/big.zip", Filename: "big.zip"}},
	})
	if err != nil {
		t.Fatalf("external attach: %v", err)
	}
	// The external ref adds no blob of its own; the earlier blob stays
	// referenced only because undo snapshots still name it.
	if len(withExt.Draft.BlobSHAs) != 1 || withExt.Draft.BlobSHAs[0] != blob.SHA256 {
		t.Fatalf("refs after external attach = %v, want undo-retained blob only", withExt.Draft.BlobSHAs)
	}
}

func TestDraftServiceSettleAndAliasStates(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	sent := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "send me"})
	side, err := s.SettleDraftSent(ctx, "p1", "w1", sent.Draft.DraftID, 1, "maildraft_x", "srv-1")
	if err != nil {
		t.Fatalf("settle sent: %v", err)
	}
	if side.AliasState != DraftAliasSent || side.ResultExtMsgID != "srv-1" || side.ClientMsgID != "maildraft_x" {
		t.Fatalf("sent side = %+v", side)
	}
	if _, found, _ := s.GetDraftWithSide(ctx, "p1", "w1", sent.Draft.DraftID); found {
		t.Fatal("settled draft row must be gone")
	}
	looked, found, err := s.LookupDraftSide(ctx, sent.Draft.DraftID)
	if err != nil || !found || looked.AliasState != DraftAliasSent {
		t.Fatalf("lookup sent side = %+v found=%v err=%v", looked, found, err)
	}
	// Stale settle conflicts.
	second := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "two"})
	edited, err := s.EditDraft(ctx, "p1", "w1", second.Draft.DraftID, 1, DraftContentEdit{Body: strPtr("two v2")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleDraftSent(ctx, "p1", "w1", second.Draft.DraftID, 1, "c", "r"); !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("stale settle = %v, want conflict", err)
	}
	dismissed, err := s.DeleteDraftWithSide(ctx, "p1", "w1", second.Draft.DraftID, edited.Draft.Revision)
	if err != nil || dismissed.AliasState != DraftAliasDismissed {
		t.Fatalf("delete settle = %+v err=%v", dismissed, err)
	}
	// Raw delete (no side settle) still folds to dismissed on resolution.
	raw := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "raw"})
	if _, err := s.DeleteDraft(ctx, "p1", "w1", raw.Draft.DraftID); err != nil {
		t.Fatal(err)
	}
	rawSide, ok, err := s.LookupDraftSide(ctx, raw.Draft.DraftID)
	if err != nil || !ok {
		t.Fatalf("raw side lookup ok=%v err=%v", ok, err)
	}
	if rawSide.AliasState != DraftAliasPending {
		t.Fatalf("raw side stored state = %q, want pending (folded at read)", rawSide.AliasState)
	}
	if got := rawSide.EffectiveAliasState(false); got != DraftAliasDismissed {
		t.Fatalf("effective alias = %q, want dismissed", got)
	}
}

func TestDraftServiceCommitCheckSeesMovedThreadFolders(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	root := threadTestMessage("root", "inbox", 1000)
	root.ThreadRootID = "rt-1"
	putThreadMessage(t, s, root)
	reply := threadTestMessage("rep", "sent", 2000)
	reply.ThreadRootID = "rt-1"
	reply.InReplyTo = "root"
	putThreadMessage(t, s, reply)

	created, err := s.CreateAIDraft(ctx, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-1",
		InReplyTo: "rep", ReplyThreadID: "rt-1", Body: "draft",
	})
	if err != nil {
		t.Fatal(err)
	}
	var seen [][]string
	check := func(folders []string) error {
		seen = append(seen, append([]string{}, folders...))
		return nil
	}
	if _, _, err := s.ProposeDraftEdit(ctx, "p1", "w1", created.Draft.DraftID, "sess-1", 1, DraftAIProposal{Body: strPtr("v2")}, check); err != nil {
		t.Fatalf("propose 1: %v", err)
	}
	if len(seen) != 1 || len(seen[0]) != 2 || seen[0][0] != "inbox" || seen[0][1] != "sent" {
		t.Fatalf("commit folders = %v, want [inbox sent]", seen)
	}
	// Move the root to the archive folder; the next commit must resolve
	// the thread's folders afresh inside its transaction.
	if _, err := s.BulkTriage(ctx, TriageRequest{
		Action: TriageMove, PluginID: "p1", WorkspaceExtID: "w1",
		ExtMsgIDs: []string{"root"}, TargetFolderExtID: "archive", TargetFolderRole: "archive",
	}); err != nil {
		t.Fatalf("move root: %v", err)
	}
	current := mustGetDraft(t, s, created.Draft.DraftID)
	if _, _, err := s.ProposeDraftEdit(ctx, "p1", "w1", created.Draft.DraftID, "sess-1", current.Draft.Revision, DraftAIProposal{Body: strPtr("v3")}, check); err != nil {
		t.Fatalf("propose 2: %v", err)
	}
	last := seen[len(seen)-1]
	foundArchive := false
	for _, f := range last {
		if f == "archive" {
			foundArchive = true
		}
	}
	if !foundArchive || len(last) != 2 {
		t.Fatalf("moved-thread commit folders = %v, want [archive sent]", last)
	}
	// A refusing commit check aborts with no write and no revision bump.
	before := mustGetDraft(t, s, created.Draft.DraftID)
	refuse := func([]string) error { return errors.New("revoked") }
	if _, _, err := s.ProposeDraftEdit(ctx, "p1", "w1", created.Draft.DraftID, "sess-1", before.Draft.Revision, DraftAIProposal{Body: strPtr("v4")}, refuse); err == nil {
		t.Fatal("refusing check must abort the proposal")
	}
	after := mustGetDraft(t, s, created.Draft.DraftID)
	if after.Draft.Revision != before.Draft.Revision || after.Draft.Body != before.Draft.Body {
		t.Fatalf("aborted proposal wrote: before=%+v after=%+v", before.Draft, after.Draft)
	}
}

func TestDraftServiceBoundedLinkedLists(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		mustCreateDraft(t, s, NewDraft{
			PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-1",
			Origin: "ai", Body: fmt.Sprintf("linked-%d", i),
		})
	}
	mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "private"})
	mustCreateDraft(t, s, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-2", Origin: "ai", Body: "other",
	})
	linked, err := s.ListDraftsWithSideBounded(ctx, "p1", "w1", "sess-1", true, 2)
	if err != nil || len(linked) != 2 {
		t.Fatalf("linked list = %d err=%v, want bounded 2", len(linked), err)
	}
	for _, row := range linked {
		if row.Draft.AILinkedSessionKey != "sess-1" || len(row.Draft.BlobSHAs) != 0 {
			t.Fatalf("linked row leaked or hydrated: %+v", row.Draft)
		}
	}
	all, err := s.ListDraftsWithSideBounded(ctx, "p1", "w1", "", false, 0)
	if err != nil || len(all) != 5 {
		t.Fatalf("all list = %d err=%v, want 5 (default limit)", len(all), err)
	}
	// Draft.go bounded helpers agree.
	rawLinked, err := s.ListLinkedDrafts(ctx, "p1", "w1", "sess-1", 50)
	if err != nil || len(rawLinked) != 3 {
		t.Fatalf("ListLinkedDrafts = %d err=%v, want 3", len(rawLinked), err)
	}
	if got, err := s.ListLinkedDrafts(ctx, "p1", "w1", " ", 50); err != nil || len(got) != 0 {
		t.Fatalf("blank-session list = %v err=%v, want empty", got, err)
	}
}

func TestDraftServiceDeleteCAS(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "x"})
	id := created.Draft.DraftID
	if _, err := s.DeleteDraftCAS(ctx, "p1", "w1", id, 7); !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("stale CAS delete = %v, want conflict", err)
	}
	if _, found, _ := s.GetDraftWithSide(ctx, "p1", "w1", id); !found {
		t.Fatal("stale CAS delete must not delete")
	}
	deleted, err := s.DeleteDraftCAS(ctx, "p1", "w1", id, 1)
	if err != nil || !deleted {
		t.Fatalf("CAS delete deleted=%v err=%v", deleted, err)
	}
	if _, err := s.DeleteDraftCAS(ctx, "p1", "w1", id, 1); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("repeat CAS delete = %v, want ErrDraftNotFound", err)
	}
}

func TestDraftServiceSideTableSurvivesReopenV1(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := mustOpen(t, dir, "")
	created := mustCreateDraft(t, s, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", Body: "durable",
		SourceConversationExtID: "inbox",
	})
	if _, err := s.LinkDraft(ctx, "p1", "w1", created.Draft.DraftID, 1, "sess-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// A version-1 archive carrying the lazily created side table adopts
	// unchanged (no schema bump, extra table tolerated).
	reopened := mustOpen(t, dir, "")
	got := mustGetDraft(t, reopened, created.Draft.DraftID)
	if got.Draft.AILinkedSessionKey != "sess-1" || got.Side.SourceConversationExtID != "inbox" ||
		got.Side.AliasState != DraftAliasPending {
		t.Fatalf("reopened draft = %+v side=%+v", got.Draft, got.Side)
	}
	// And a pre-side-table row (raw create) still reads with defaults.
	raw, err := reopened.CreateDraft(ctx, Draft{PluginID: "p1", WorkspaceExtID: "w1", Body: "raw"})
	if err != nil {
		t.Fatal(err)
	}
	rawGot := mustGetDraft(t, reopened, raw.DraftID)
	if rawGot.Side.AliasState != DraftAliasPending || rawGot.Draft.Body != "raw" {
		t.Fatalf("raw-created reopened = %+v side=%+v", rawGot.Draft, rawGot.Side)
	}
}

func seedDraftThreadMessages(t *testing.T, s *Store) {
	t.Helper()
	root := threadTestMessage("root", "inbox", 1000)
	root.ThreadRootID = "rt-1"
	putThreadMessage(t, s, root)
	reply := threadTestMessage("rep", "sent", 2000)
	reply.ThreadRootID = "rt-1"
	reply.InReplyTo = "root"
	putThreadMessage(t, s, reply)
}

func TestSourceFoldersByReplyBatchPerRef(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedDraftThreadMessages(t, s)
	plain := threadTestMessage("plain", "inbox", 3000)
	putThreadMessage(t, s, plain)

	refs := []ReplyRef{
		{InReplyTo: "rep", ReplyThreadID: "rt-1"},
		{InReplyTo: "plain"},
		{InReplyTo: "ghost"},
		{InReplyTo: "  "},
		{},
	}
	lookups, err := s.SourceFoldersByReplyBatch(ctx, "p1", "w1", refs)
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if len(lookups) != len(refs) {
		t.Fatalf("lookups = %d, want %d", len(lookups), len(refs))
	}
	if !lookups[0].Resolved || len(lookups[0].Folders) != 2 ||
		lookups[0].Folders[0].FolderExtID != "inbox" || lookups[0].Folders[1].FolderExtID != "sent" {
		t.Fatalf("thread lookup = %+v, want folders [inbox sent]", lookups[0])
	}
	if !lookups[1].Resolved || len(lookups[1].Folders) != 1 || lookups[1].Folders[0].FolderExtID != "inbox" {
		t.Fatalf("plain lookup = %+v, want folder [inbox]", lookups[1])
	}
	for i := 2; i < len(lookups); i++ {
		if lookups[i].Resolved {
			t.Fatalf("lookup %d = %+v, want unresolved", i, lookups[i])
		}
	}
	// The single-reference lookup keeps its fail-closed error shape.
	if _, err := s.SourceFoldersByReply(ctx, "p1", "w1", "ghost", ""); !errors.Is(err, ErrInvalidThreadQuery) {
		t.Fatalf("single ghost = %v, want ErrInvalidThreadQuery", err)
	}
}

func TestDraftCreateCheckedCommitFoldersAndRefusal(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedDraftThreadMessages(t, s)

	var seen [][]string
	capture := func(folders []string) error {
		seen = append(seen, append([]string{}, folders...))
		return nil
	}
	_, err := s.CreateAIDraftChecked(ctx, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-1",
		InReplyTo: "rep", ReplyThreadID: "rt-1", SourceConversationExtID: "inbox", Body: "draft",
	}, capture)
	if err != nil {
		t.Fatalf("CreateAIDraftChecked: %v", err)
	}
	if len(seen) != 1 || fmt.Sprint(seen[0]) != "[inbox sent]" {
		t.Fatalf("create commit folders = %v, want [inbox sent] (thread + source conv deduped)", seen)
	}

	// A refusing check rolls the create back: no draft row exists.
	refuse := func([]string) error { return errors.New("revoked") }
	if _, err := s.CreateAIDraftChecked(ctx, NewDraft{
		DraftID: "never-created", PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-1",
		InReplyTo: "rep", Body: "x",
	}, refuse); err == nil {
		t.Fatal("refusing create check must abort the create")
	}
	if exists, err := s.DraftExists(ctx, "never-created"); err != nil || exists {
		t.Fatalf("refused create left a row: exists=%v err=%v", exists, err)
	}

	// Edit commit folders include the source-conversation folder from
	// the in-transaction side row, even one no thread folder shares.
	withSource, err := s.CreateAIDraft(ctx, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-1",
		InReplyTo: "rep", SourceConversationExtID: "srcfolder", Body: "draft",
	})
	if err != nil {
		t.Fatal(err)
	}
	seen = nil
	if _, _, err := s.ProposeDraftEdit(ctx, "p1", "w1", withSource.Draft.DraftID, "sess-1", 1,
		DraftAIProposal{Body: strPtr("v2")}, capture); err != nil {
		t.Fatalf("propose: %v", err)
	}
	if len(seen) != 1 || fmt.Sprint(seen[0]) != "[inbox sent srcfolder]" {
		t.Fatalf("edit commit folders = %v, want [inbox sent srcfolder]", seen)
	}

	// Supplied-but-blank source conversation denies at commit time
	// (the check itself is never invoked with unverifiable folders).
	blankSource, err := s.CreateAIDraft(ctx, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-1",
		SourceConversationExtID: "  ", Body: "draft",
	})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	if _, _, err := s.ProposeDraftEdit(ctx, "p1", "w1", blankSource.Draft.DraftID, "sess-1", 1,
		DraftAIProposal{Body: strPtr("v2")}, func([]string) error { called = true; return nil }); !errors.Is(err, ErrDraftAccessDenied) {
		t.Fatalf("blank source propose = %v, want ErrDraftAccessDenied", err)
	}
	if called {
		t.Fatal("commit check invoked despite blank source reference")
	}
}

func TestDraftLinkedSummariesAndByIDLookup(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created, err := s.CreateAIDraft(ctx, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w1", AILinkedSessionKey: "sess-1",
		Subject: "hi", Body: "secret body", To: []string{"a@example.invalid", "b@example.invalid"},
		CC: []string{"c@example.invalid"}, SourceConversationExtID: "inbox",
	})
	if err != nil {
		t.Fatal(err)
	}
	otherWS, err := s.CreateAIDraft(ctx, NewDraft{
		PluginID: "p1", WorkspaceExtID: "w2", AILinkedSessionKey: "sess-1", Body: "w2 body",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Summaries carry counts and flags, never body content.
	sums, err := s.ListLinkedDraftSummaries(ctx, "sess-1", "p1", "", 50)
	if err != nil || len(sums) != 2 {
		t.Fatalf("cross-workspace summaries = %d err=%v, want 2", len(sums), err)
	}
	byID := map[string]DraftSummary{}
	for _, sum := range sums {
		byID[sum.DraftID] = sum
	}
	sum := byID[created.Draft.DraftID]
	if sum.ToCount != 2 || sum.CCCount != 1 || sum.BCCCount != 0 || sum.AttachmentCount != 0 ||
		sum.Subject != "hi" || sum.Side.SourceConversationExtID != "inbox" || sum.HasPendingAI {
		t.Fatalf("summary = %+v side=%+v", sum, sum.Side)
	}
	if scoped, err := s.ListLinkedDraftSummaries(ctx, "sess-1", "p1", "w1", 50); err != nil || len(scoped) != 1 {
		t.Fatalf("scoped summaries = %d err=%v, want 1", len(scoped), err)
	}
	if foreign, err := s.ListLinkedDraftSummaries(ctx, "sess-other", "p1", "", 50); err != nil || len(foreign) != 0 {
		t.Fatalf("foreign summaries = %d err=%v, want 0", len(foreign), err)
	}

	// By-id lookup is restricted to the exact session link in SQL.
	got, found, err := s.GetLinkedDraftByIDWithSide(ctx, otherWS.Draft.DraftID, "sess-1")
	if err != nil || !found || got.Draft.WorkspaceExtID != "w2" {
		t.Fatalf("by-id owner = %+v found=%v err=%v", got.Draft, found, err)
	}
	if _, found, err := s.GetLinkedDraftByIDWithSide(ctx, otherWS.Draft.DraftID, "sess-other"); err != nil || found {
		t.Fatalf("by-id foreign = found=%v err=%v, want not found", found, err)
	}

	// Link revisions: present while linked, gone after unlink.
	revs, err := s.LinkedDraftRevisions(ctx, "sess-1", []string{created.Draft.DraftID, otherWS.Draft.DraftID})
	if err != nil || revs[created.Draft.DraftID] != 1 || revs[otherWS.Draft.DraftID] != 1 {
		t.Fatalf("revisions = %v err=%v", revs, err)
	}
	if _, err := s.UnlinkDraft(ctx, "p1", "w1", created.Draft.DraftID, 1); err != nil {
		t.Fatal(err)
	}
	revs, err = s.LinkedDraftRevisions(ctx, "sess-1", []string{created.Draft.DraftID, otherWS.Draft.DraftID})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := revs[created.Draft.DraftID]; ok {
		t.Fatalf("unlinked draft still in revisions: %v", revs)
	}
	if revs[otherWS.Draft.DraftID] != 1 {
		t.Fatalf("other draft revision lost: %v", revs)
	}
}

func TestReuseDraftBlobForMessage(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	created := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "send me"})
	payload := bytes.Repeat([]byte("y"), 500)
	blob, err := s.PutBlob(ctx, created.Draft.Owner(), bytes.NewReader(payload), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ref := DraftAttachmentRef{SHA256: blob.SHA256, Filename: "a.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes}
	if _, err := s.EditDraft(ctx, "p1", "w1", created.Draft.DraftID, 1, DraftContentEdit{Attachments: &[]DraftAttachmentRef{ref}}); err != nil {
		t.Fatalf("attach: %v", err)
	}
	msgOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "srv-1"}
	got, reused, err := s.ReuseDraftBlobForMessage(ctx, msgOwner, created.Draft.Owner(), blob.SHA256, blob.SizeBytes)
	if err != nil || !reused || got.SHA256 != blob.SHA256 || got.SizeBytes != blob.SizeBytes {
		t.Fatalf("reuse = %+v reused=%v err=%v, want canonical blob", got, reused, err)
	}
	if owned, err := s.BlobOwnedBy(ctx, msgOwner, blob.SHA256); err != nil || !owned {
		t.Fatalf("message owner must hold ref after reuse: owned=%v err=%v", owned, err)
	}
	// A false expected size grants nothing and inserts no reference.
	sizeOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "srv-size"}
	if _, reused, err := s.ReuseDraftBlobForMessage(ctx, sizeOwner, created.Draft.Owner(), blob.SHA256, blob.SizeBytes+1); err != nil || reused {
		t.Fatalf("false-size reuse = reused=%v err=%v, want no grant", reused, err)
	}
	if owned, err := s.BlobOwnedBy(ctx, sizeOwner, blob.SHA256); err != nil || owned {
		t.Fatalf("false-size reuse left a grant: owned=%v err=%v", owned, err)
	}
	// A different draft in the same scope does not own this blob for
	// transfer purposes, even though the scope matches.
	other := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "another draft"})
	otherOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "srv-other"}
	if _, reused, err := s.ReuseDraftBlobForMessage(ctx, otherOwner, other.Draft.Owner(), blob.SHA256, blob.SizeBytes); err != nil || reused {
		t.Fatalf("wrong-draft reuse = reused=%v err=%v, want no grant", reused, err)
	}
	if owned, err := s.BlobOwnedBy(ctx, otherOwner, blob.SHA256); err != nil || owned {
		t.Fatalf("wrong-draft reuse left a grant: owned=%v err=%v", owned, err)
	}
	// Cross-workspace owners are a caller error, never a grant.
	crossWS := Owner{PluginID: "p1", WorkspaceExtID: "w2", ExtMsgID: "srv-1"}
	if _, reused, err := s.ReuseDraftBlobForMessage(ctx, crossWS, created.Draft.Owner(), blob.SHA256, blob.SizeBytes); !errors.Is(err, ErrInvalidOwner) || reused {
		t.Fatalf("cross-workspace reuse = reused=%v err=%v, want ErrInvalidOwner", reused, err)
	}
	// An empty draft owner is not a precise owner.
	if _, reused, err := s.ReuseDraftBlobForMessage(ctx, msgOwner, Owner{PluginID: "p1", WorkspaceExtID: "w1"}, blob.SHA256, blob.SizeBytes); !errors.Is(err, ErrInvalidOwner) || reused {
		t.Fatalf("ownerless reuse = reused=%v err=%v, want ErrInvalidOwner", reused, err)
	}
	// Unknown hashes grant nothing.
	unknown := strings.Repeat("0", 64)
	if _, reused, err := s.ReuseDraftBlobForMessage(ctx, msgOwner, created.Draft.Owner(), unknown, 1); err != nil || reused {
		t.Fatalf("unknown hash reuse = reused=%v err=%v, want no grant", reused, err)
	}
	// An undo-only hash (retained in mail_draft_blobs by the undo stack
	// after the attachment was removed from the draft) is not a current
	// attachment and grants nothing, even for its precise draft.
	undoDraft := mustCreateDraft(t, s, NewDraft{PluginID: "p1", WorkspaceExtID: "w1", Body: "undo me"})
	undoPayload := bytes.Repeat([]byte("z"), 300)
	undoBlob, err := s.PutBlob(ctx, undoDraft.Draft.Owner(), bytes.NewReader(undoPayload), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	undoRef := DraftAttachmentRef{SHA256: undoBlob.SHA256, Filename: "u.txt", MIME: "text/plain", SizeBytes: undoBlob.SizeBytes}
	attached, err := s.EditDraft(ctx, "p1", "w1", undoDraft.Draft.DraftID, 1, DraftContentEdit{Attachments: &[]DraftAttachmentRef{undoRef}})
	if err != nil {
		t.Fatalf("undo-draft attach: %v", err)
	}
	if _, err := s.EditDraft(ctx, "p1", "w1", undoDraft.Draft.DraftID, attached.Draft.Revision, DraftContentEdit{Attachments: &[]DraftAttachmentRef{}}); err != nil {
		t.Fatalf("undo-draft detach: %v", err)
	}
	undoMsgOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "srv-undo"}
	if _, reused, err := s.ReuseDraftBlobForMessage(ctx, undoMsgOwner, undoDraft.Draft.Owner(), undoBlob.SHA256, undoBlob.SizeBytes); err != nil || reused {
		t.Fatalf("undo-only reuse = reused=%v err=%v, want no grant", reused, err)
	}
	if owned, err := s.BlobOwnedBy(ctx, undoMsgOwner, undoBlob.SHA256); err != nil || owned {
		t.Fatalf("undo-only reuse left a grant: owned=%v err=%v", owned, err)
	}
}
