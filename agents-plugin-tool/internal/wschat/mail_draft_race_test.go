package wschat

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Causal-gate concurrent CAS races for mail drafts (ticket 261221,
// Decisions 8/9): goroutines are released by closing one start channel
// and joined with wstestutil.WaitSignal — no timing assumption decides
// the winner. Every race asserts the winner-conditional invariants:
// exactly one CAS succeeds, the loser gets a typed conflict or the
// uniform access denial, the final body is exactly the winner's (never
// a torn mix), and a later human edit at the fresh revision sticks.

func runMailDraftRacePair(t *testing.T, label string, ops ...func()) {
	t.Helper()
	start := make(chan struct{})
	dones := make([]chan struct{}, len(ops))
	for i, op := range ops {
		dones[i] = make(chan struct{})
		go func(done chan struct{}, op func()) {
			<-start
			op()
			close(done)
		}(dones[i], op)
	}
	close(start)
	for i, done := range dones {
		wstestutil.WaitSignal(t, fmt.Sprintf("%s op %d", label, i), done)
	}
}

func mailDraftRaceLinked(t *testing.T, svc *Service, body string) MailDraftView {
	t.Helper()
	created, err := svc.CreateLinkedMailDraft(context.Background(), CreateLinkedMailDraftInput{
		AllowedPlugins: []string{mailTestPlugin}, PluginID: mailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-race", Subject: "race", Body: body,
		To: []string{"keep@example.invalid"},
	})
	if err != nil {
		t.Fatalf("CreateLinkedMailDraft: %v", err)
	}
	owner, err := svc.GetMailDraft(context.Background(), mailTestPlugin, "w", created.Draft.DraftID)
	if err != nil {
		t.Fatalf("owner get of linked draft: %v", err)
	}
	if owner.AILinkedSessionKey != "sess-race" {
		t.Fatalf("owner view = %+v, want session-linked", owner)
	}
	return owner
}

func mailDraftRacePropose(svc *Service, id string, expected int64, body string) func() (ProposeMailDraftEditResult, error) {
	return func() (ProposeMailDraftEditResult, error) {
		return svc.ProposeMailDraftEdit(context.Background(), ProposeMailDraftEditInput{
			AllowedPlugins: []string{mailTestPlugin}, PluginID: mailTestPlugin, WorkspaceID: "w",
			SessionKey: "sess-race", DraftID: id, ExpectedRevision: expected,
			Body: strPtrForTest(body),
		})
	}
}

func mailDraftRaceOwnerBody(t *testing.T, svc *Service, id string) MailDraftView {
	t.Helper()
	view, err := svc.GetMailDraft(context.Background(), mailTestPlugin, "w", id)
	if err != nil {
		t.Fatalf("GetMailDraft: %v", err)
	}
	return view
}

func mailDraftRaceRequireConflict(t *testing.T, err error, current int64) {
	t.Helper()
	var conflict *MailDraftRevisionConflictError
	if !errors.As(err, &conflict) || !errors.Is(err, ErrMailDraftRevisionConflict) || conflict.CurrentRevision != current {
		t.Fatalf("err = %v, want typed conflict at current_revision=%d", err, current)
	}
}

func mailDraftRaceLaterHumanEdit(t *testing.T, svc *Service, id string, current int64) {
	t.Helper()
	ctx := context.Background()
	later, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, current, MailDraftEdit{Body: strPtrForTest("human later edit")})
	if err != nil || later.Body != "human later edit" || later.Revision != current+1 {
		t.Fatalf("later human edit = %+v err=%v, want rev %d applied", later, err, current+1)
	}
	// A stale AI proposal at the pre-race revision must not overwrite
	// the later human content.
	if _, err := svc.ProposeMailDraftEdit(ctx, ProposeMailDraftEditInput{
		AllowedPlugins: []string{mailTestPlugin}, PluginID: mailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-race", DraftID: id, ExpectedRevision: 1, Body: strPtrForTest("stale ai overwrite"),
	}); err == nil {
		t.Fatal("stale AI proposal unexpectedly succeeded after later human edit")
	}
	if view := mailDraftRaceOwnerBody(t, svc, id); view.Body != "human later edit" {
		t.Fatalf("stale AI proposal overwrote later human content: %+v", view)
	}
}

func TestMailDraftRaceHumanEditVsAIEdit(t *testing.T) {
	svc, _, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()
	created := mailDraftRaceLinked(t, svc, "")
	id := created.DraftID

	var humanErr, aiErr error
	var aiResult ProposeMailDraftEditResult
	runMailDraftRacePair(t, "human-vs-ai", func() {
		_, humanErr = svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, created.Revision,
			MailDraftEdit{Body: strPtrForTest("human race body")})
	}, func() {
		aiResult, aiErr = mailDraftRacePropose(svc, id, created.Revision, "ai race body")()
	})

	humanWon := humanErr == nil
	aiWon := aiErr == nil
	if humanWon == aiWon {
		t.Fatalf("exactly one CAS must win: humanErr=%v aiErr=%v", humanErr, aiErr)
	}
	final := mailDraftRaceOwnerBody(t, svc, id)
	if final.Revision != created.Revision+1 {
		t.Fatalf("final revision=%d, want exactly one bump to %d", final.Revision, created.Revision+1)
	}
	if humanWon {
		mailDraftRaceRequireConflict(t, aiErr, final.Revision)
		if final.Body != "human race body" {
			t.Fatalf("human won but body=%q", final.Body)
		}
	} else {
		mailDraftRaceRequireConflict(t, humanErr, final.Revision)
		if final.Body != "ai race body" || !aiResult.DirectFill {
			t.Fatalf("ai won but body=%q direct_fill=%v", final.Body, aiResult.DirectFill)
		}
	}
	// Privacy: the linked session reads the outcome; a foreign session
	// is denied with no content leak.
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: []string{mailTestPlugin}, PluginID: mailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-race", DraftID: id,
	}); err != nil {
		t.Fatalf("linked get after race: %v", err)
	}
	if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
		AllowedPlugins: []string{mailTestPlugin}, PluginID: mailTestPlugin, WorkspaceID: "w",
		SessionKey: "sess-other", DraftID: id,
	}); !errors.Is(err, ErrMailDraftAccessDenied) {
		t.Fatalf("foreign get after race = %v, want denied", err)
	}
	mailDraftRaceLaterHumanEdit(t, svc, id, final.Revision)
}

func TestMailDraftRaceAIEditVsUnlink(t *testing.T) {
	svc, _, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()
	created := mailDraftRaceLinked(t, svc, "original body")
	id := created.DraftID
	// Human-edited baseline: an AI win must attach a pending diff, not
	// overwrite the human body.
	baseline, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, created.Revision,
		MailDraftEdit{Body: strPtrForTest("human baseline")})
	if err != nil {
		t.Fatalf("baseline edit: %v", err)
	}

	var aiErr, unlinkErr error
	runMailDraftRacePair(t, "ai-vs-unlink", func() {
		_, aiErr = mailDraftRacePropose(svc, id, baseline.Revision, "ai overwrite")()
	}, func() {
		_, unlinkErr = svc.UnlinkMailDraft(ctx, mailTestPlugin, "w", id, baseline.Revision)
	})

	aiWon := aiErr == nil
	unlinkWon := unlinkErr == nil
	if aiWon == unlinkWon {
		t.Fatalf("exactly one CAS must win: aiErr=%v unlinkErr=%v", aiErr, unlinkErr)
	}
	final := mailDraftRaceOwnerBody(t, svc, id)
	if final.Revision != baseline.Revision+1 || final.Body != "human baseline" {
		t.Fatalf("final=%+v, want rev %d with human baseline intact", final, baseline.Revision+1)
	}
	if aiWon {
		mailDraftRaceRequireConflict(t, unlinkErr, final.Revision)
		if final.AILinkedSessionKey != "sess-race" || final.PendingAI == nil || final.PendingAI.ProposedBody != "ai overwrite" {
			t.Fatalf("ai won: final=%+v want link intact + pending ai diff", final)
		}
	} else {
		// The recheck at commit time denies the AI edit as a uniform
		// access denial (never a revision oracle after unlink).
		if !errors.Is(aiErr, ErrMailDraftAccessDenied) {
			t.Fatalf("aiErr=%v, want access denied after unlink won", aiErr)
		}
		if final.AILinkedSessionKey != "" || final.PendingAI != nil {
			t.Fatalf("unlink won: final=%+v want private, no pending diff", final)
		}
		if _, err := svc.GetLinkedMailDraft(ctx, GetLinkedMailDraftInput{
			AllowedPlugins: []string{mailTestPlugin}, PluginID: mailTestPlugin, WorkspaceID: "w",
			SessionKey: "sess-race", DraftID: id,
		}); !errors.Is(err, ErrMailDraftAccessDenied) {
			t.Fatalf("post-unlink linked get = %v, want denied", err)
		}
	}
	mailDraftRaceLaterHumanEdit(t, svc, id, final.Revision)
}

func TestMailDraftRaceHumanEditVsPendingAIEdit(t *testing.T) {
	svc, _, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()
	created := mailDraftRaceLinked(t, svc, "original body")
	id := created.DraftID
	baseline, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, created.Revision,
		MailDraftEdit{Body: strPtrForTest("human baseline")})
	if err != nil {
		t.Fatalf("baseline edit: %v", err)
	}

	var humanErr, aiErr error
	runMailDraftRacePair(t, "human-vs-pending-ai", func() {
		_, humanErr = svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, baseline.Revision,
			MailDraftEdit{Body: strPtrForTest("human race update")})
	}, func() {
		_, aiErr = mailDraftRacePropose(svc, id, baseline.Revision, "ai race rewrite")()
	})

	humanWon := humanErr == nil
	aiWon := aiErr == nil
	if humanWon == aiWon {
		t.Fatalf("exactly one CAS must win: humanErr=%v aiErr=%v", humanErr, aiErr)
	}
	final := mailDraftRaceOwnerBody(t, svc, id)
	if final.Revision != baseline.Revision+1 {
		t.Fatalf("final revision=%d, want %d", final.Revision, baseline.Revision+1)
	}
	if aiWon {
		mailDraftRaceRequireConflict(t, humanErr, final.Revision)
		if final.Body != "human baseline" || final.PendingAI == nil || final.PendingAI.ProposedBody != "ai race rewrite" {
			t.Fatalf("ai won: final=%+v want human body + pending diff", final)
		}
	} else {
		mailDraftRaceRequireConflict(t, aiErr, final.Revision)
		if final.Body != "human race update" || final.PendingAI != nil {
			t.Fatalf("human won: final=%+v want human body, no pending diff", final)
		}
	}
	mailDraftRaceLaterHumanEdit(t, svc, id, final.Revision)
}

func TestMailDraftRaceUndoVsUndoThenStaleApply(t *testing.T) {
	svc, _, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()
	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Subject: "undo race",
		Body: "v1 body", To: []string{"keep@example.invalid"},
	})
	if err != nil {
		t.Fatalf("CreateMailDraft: %v", err)
	}
	id := created.DraftID
	edited, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, created.Revision,
		MailDraftEdit{Body: strPtrForTest("v2 body")})
	if err != nil {
		t.Fatalf("edit: %v", err)
	}

	var undoErrs [2]error
	runMailDraftRacePair(t, "undo-vs-undo",
		func() { _, undoErrs[0] = svc.UndoMailDraft(ctx, mailTestPlugin, "w", id, edited.Revision) },
		func() { _, undoErrs[1] = svc.UndoMailDraft(ctx, mailTestPlugin, "w", id, edited.Revision) })

	wins := 0
	for _, err := range undoErrs {
		if err == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("exactly one undo must win: errs=%v", undoErrs)
	}
	final := mailDraftRaceOwnerBody(t, svc, id)
	if final.Revision != edited.Revision+1 || final.Body != "v1 body" {
		t.Fatalf("final=%+v, want rev %d restored v1 body", final, edited.Revision+1)
	}
	for _, err := range undoErrs {
		if err != nil {
			mailDraftRaceRequireConflict(t, err, final.Revision)
		}
	}

	// Stale apply and stale undo at the pre-race revision conflict
	// without touching the restored content or a fresh pending diff.
	linked, err := svc.LinkMailDraft(ctx, mailTestPlugin, "w", id, final.Revision, "sess-race")
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	editedAgain, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", id, linked.Revision,
		MailDraftEdit{Body: strPtrForTest("human v3")})
	if err != nil {
		t.Fatalf("re-edit: %v", err)
	}
	if _, err := mailDraftRacePropose(svc, id, editedAgain.Revision, "ai v3")(); err != nil {
		t.Fatalf("pending propose: %v", err)
	}
	pending := mailDraftRaceOwnerBody(t, svc, id)
	if pending.PendingAI == nil || pending.Body != "human v3" {
		t.Fatalf("pending=%+v, want human v3 + pending ai", pending)
	}
	if _, err := svc.ApplyMailDraftDiff(ctx, mailTestPlugin, "w", id, edited.Revision); err == nil {
		t.Fatal("stale apply unexpectedly succeeded")
	} else {
		mailDraftRaceRequireConflict(t, err, pending.Revision)
	}
	if _, err := svc.UndoMailDraft(ctx, mailTestPlugin, "w", id, edited.Revision); err == nil {
		t.Fatal("stale undo unexpectedly succeeded")
	} else {
		mailDraftRaceRequireConflict(t, err, pending.Revision)
	}
	after := mailDraftRaceOwnerBody(t, svc, id)
	if after.Revision != pending.Revision || after.Body != "human v3" || after.PendingAI == nil {
		t.Fatalf("stale apply/undo mutated draft: %+v", after)
	}
	mailDraftRaceLaterHumanEdit(t, svc, id, after.Revision)
}

// Causal-gate regression test (R1 performance finding): draft A's
// adapter msg/send reply is held at a barrier while unrelated draft
// B receives a human edit and an unlink. Both must complete before
// A's send is released — with the former service-global draft lock
// held across the RPC, B's operations could not even start. A
// same-draft waiter (an edit to A itself) must instead keep waiting
// and abandon cleanly on context cancellation without landing.
// After release, A's send settles at its sent revision and a
// same-ID retry replays the settled outcome idempotently without a
// second adapter send. All synchronization is causal (channel
// gates + wstestutil.WaitSignal); no timing assumption decides
// anything.
func TestMailSendPausedAdapterDoesNotBlockIndependentDrafts(t *testing.T) {
	svc, runtime, _, _, _ := mailDraftFixture(t)
	ctx := context.Background()

	createdA, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Body: "A v1",
		To: []string{"r@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	createdB, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Body: "B v1",
		To: []string{"r@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	linkedB, err := svc.LinkMailDraft(ctx, mailTestPlugin, "w", createdB.DraftID, createdB.Revision, "sess-race")
	if err != nil {
		t.Fatalf("link B: %v", err)
	}

	entered := make(chan struct{})
	releaseSend := make(chan struct{})
	var sendCalls atomic.Int32
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		if sendCalls.Add(1) == 1 {
			close(entered)
		}
		<-releaseSend // causal gate: A stays mid-send until the test releases it
		return reply(out, SendResult{ExtMsgID: "srv-a-paused", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}

	var sendResult SendMailDraftResult
	var sendErr error
	sendDone := make(chan struct{})
	go func() {
		sendResult, sendErr = svc.SendMailDraft(ctx, SendMailDraftInput{
			PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: createdA.DraftID, ExpectedRevision: createdA.Revision,
		})
		close(sendDone)
	}()
	wstestutil.WaitSignal(t, "draft A adapter send entered", entered)

	// Independent draft B: edit + unlink must complete while A's send
	// is still paused at the adapter.
	var editedB, unlinkedB MailDraftView
	var editErr, unlinkErr error
	indepDone := make(chan struct{})
	go func() {
		editedB, editErr = svc.UpdateMailDraft(ctx, mailTestPlugin, "w", createdB.DraftID, linkedB.Revision,
			MailDraftEdit{Body: strPtrForTest("B v2")})
		if editErr == nil {
			unlinkedB, unlinkErr = svc.UnlinkMailDraft(ctx, mailTestPlugin, "w", createdB.DraftID, editedB.Revision)
		}
		close(indepDone)
	}()
	wstestutil.WaitSignal(t, "independent draft edit+unlink complete while A send paused", indepDone)
	if editErr != nil || editedB.Body != "B v2" {
		t.Fatalf("independent edit = %+v err=%v, want B v2 applied during paused send", editedB, editErr)
	}
	if unlinkErr != nil || unlinkedB.AILinkedSessionKey != "" || unlinkedB.Body != "B v2" {
		t.Fatalf("independent unlink = %+v err=%v, want unlinked B v2 during paused send", unlinkedB, unlinkErr)
	}

	// Same-draft waiter: an edit to A itself must wait for A's slot
	// and abandon on cancellation without landing (releaseSend is
	// still gated, so A cannot release before the cancel).
	waitCtx, cancelWait := context.WithCancel(context.Background())
	var waiterErr error
	waiterDone := make(chan struct{})
	go func() {
		_, waiterErr = svc.UpdateMailDraft(waitCtx, mailTestPlugin, "w", createdA.DraftID, createdA.Revision,
			MailDraftEdit{Body: strPtrForTest("must not land")})
		close(waiterDone)
	}()
	cancelWait()
	wstestutil.WaitSignal(t, "same-draft waiter abandons on cancellation", waiterDone)
	if !errors.Is(waiterErr, context.Canceled) {
		t.Fatalf("same-draft waiter err = %v, want context.Canceled", waiterErr)
	}

	close(releaseSend)
	wstestutil.WaitSignal(t, "draft A send settles after release", sendDone)
	if sendErr != nil || sendResult.ExtMsgID != "srv-a-paused" || sendResult.DraftID != createdA.DraftID {
		t.Fatalf("paused send = %+v err=%v, want settled srv-a-paused", sendResult, sendErr)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", createdA.DraftID); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("settled A get = %v, want not found (waiter edit must not have landed)", err)
	}

	// Same-ID retry after success is idempotent: same outcome, no
	// second adapter send.
	retry, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: createdA.DraftID, ExpectedRevision: createdA.Revision,
	})
	if err != nil || retry.ExtMsgID != sendResult.ExtMsgID || retry.ClientMsgID != sendResult.ClientMsgID {
		t.Fatalf("same-ID retry = %+v err=%v, want %+v", retry, err, sendResult)
	}
	if got := sendCalls.Load(); got != 1 {
		t.Fatalf("adapter sends = %d, want exactly 1 (retry must dedup)", got)
	}

	finalB := mailDraftRaceOwnerBody(t, svc, createdB.DraftID)
	if finalB.Body != "B v2" || finalB.AILinkedSessionKey != "" {
		t.Fatalf("final B = %+v, want unlinked B v2", finalB)
	}

	// No idle lock state survives: every entry's refcount returns to
	// zero and the registry slot is removed.
	svc.mailDraftLocksMu.Lock()
	remaining := len(svc.mailDraftLocks)
	svc.mailDraftLocksMu.Unlock()
	if remaining != 0 {
		t.Fatalf("idle draft lock entries = %d, want 0", remaining)
	}
}
