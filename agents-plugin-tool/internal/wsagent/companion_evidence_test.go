package wsagent

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCompanionHandoffCheckpointAuditEvidence(t *testing.T) {
	t.Parallel()
	r := carryRunner(t, "a")
	s := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
	r.opts.AuditWindow = s
	recoveryAuditPair(t, s.Store, "a", BackendClaude)
	chat(t, carryRing(r, "a"), "chat", 2)
	cp, carry, err := r.CompanionHandoffCarry("a", "handoff residual")
	if err != nil {
		t.Fatal(err)
	}
	assertRecoveryPair(t, cp)
	if len(carry) != 2 || strings.Contains(cp, "<children>") || !strings.Contains(cp, "handoff residual") {
		t.Fatal(cp, carry)
	}
	// The checkpoint wrapper uses exactly the same snapshot path.
	wrapped, err := r.CompanionHandoffCheckpoint("a", "handoff residual")
	if err != nil || wrapped != cp {
		t.Fatal("checkpoint wrapper diverged", err)
	}
}

func TestCompanionHandoffEmptyAvailableByteIdentity(t *testing.T) {
	t.Parallel()
	r := carryRunner(t, "a")
	s := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
	r.opts.AuditWindow = s
	chat(t, carryRing(r, "a"), "chat", 2)
	// Make the window available without adding any tool evidence.
	ev, err := wsaudit.NewEnvelope("a", BackendClaude, time.Now(), wsaudit.KindAssistantText)
	if err != nil {
		t.Fatal(err)
	}
	ev.ID, ev.Out = "dialog", "hello"
	appendEvidence(t, s.Store, ev)
	dialog := wscompact.BuildRingDialog(chatRecords(t, carryRing(r, "a")), "ring")
	prose := make([]string, len(wscompact.ProseFields()))
	prose[len(prose)-1] = "handoff residual"
	want := wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, OmitChildren: true, Prose: prose, Dialog: dialog.Dialog})
	got, _, err := r.CompanionHandoffCarry("a", "handoff residual")
	if err != nil || got != want {
		t.Fatalf("empty-available checkpoint changed: %v\ngot: %s\nwant: %s", err, got, want)
	}
}

func TestCompanionHandoffUnavailableEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, status string
		reader       AuditWindowReader
	}{
		{"nil-reader", "unavailable", nil},
		{"disabled", "unavailable", unavailableAuditWindow{}},
		{"unavailable-window", "unavailable", &evidenceWindowFixture{}},
		{"partial-window", "partial", &evidenceWindowFixture{window: wsauditstore.CompactionWindow{Available: true, Lost: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := carryRunner(t, "a")
			r.opts.AuditWindow = tc.reader
			cp, _, err := r.CompanionHandoffCarry("a", "")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(cp, "<transcript") || strings.Contains(cp, "<failed-tools>") || strings.Contains(cp, "<children>") {
				t.Fatal(cp)
			}
		})
	}
}

func TestCompanionHandoffDrainsLiveCapture(t *testing.T) {
	t.Parallel()
	src := &fakePromptSource{head: brainHead("Aria")}
	r, _, id := newBrainRotateTestRunner(t, t.TempDir(), BackendClaude, src)
	s := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
	r.mu.Lock()
	r.opts.AuditWindow = s
	r.mu.Unlock()
	a := &gatedEvidenceAdapter{auditAdapter: newWerkAudit(id), entered: make(chan struct{}), release: make(chan struct{})}
	cap := newAuditCapture(&auditTap{Session: wsaudit.Session{ID: id, Class: wsaudit.SessionHostedLead}, Sink: s}, "werk", "capture", a, false)
	var once sync.Once
	unblock := func() { once.Do(func() { close(a.release) }) }
	t.Cleanup(func() { unblock(); cap.close(); wstestutil.WaitSignal(t, "capture shutdown", cap.done) })
	c := r.conv(id)
	c.do(func() { c.proc = &evidenceDrainProcess{capture: &streamProcess{audit: cap}} })
	// Restore the synthetic process before Runner.Close invokes lifecycle methods.
	t.Cleanup(func() { c.do(func() { c.proc = nil }) })
	cap.line([]byte(`{"t":"tool_end","call":"c1","name":"exec","output":"verification failed","failed":true}`), 0, false)
	wstestutil.WaitSignal(t, "accepted capture mapping", a.entered)
	type response struct {
		cp  string
		err error
	}
	result := make(chan response, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		cp, _, err := r.CompanionHandoffCarry(id, "")
		result <- response{cp, err}
	}()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "handoff joined", joined) })
	wstestutil.Wait(t, "handoff capture barrier queued", func() (bool, string) { return len(cap.in) > 0, "barrier not yet queued" })
	unblock()
	var got response
	wstestutil.Wait(t, "handoff completed", func() (bool, string) {
		select {
		case got = <-result:
			return true, ""
		default:
			return false, "waiting for handoff"
		}
	})
	if got.err != nil || !strings.Contains(got.cp, "verification failed") {
		t.Fatal(got.err, got.cp)
	}
	rows := checkpointFailedToolRows(t, got.cp)
	if len(rows) != 1 || rows[0]["call_id"] != "c1" || rows[0]["status"] != "failed" || rows[0]["body"] != "verification failed" {
		t.Fatal(rows)
	}
}

func TestCompanionForcedRotationIncludesAuditEvidence(t *testing.T) {
	for _, role := range []string{companionRoleWork, companionRoleBody} {
		t.Run(role, func(t *testing.T) { testCompanionForcedRotationEvidence(t, role) })
	}
}

func testCompanionForcedRotationEvidence(t *testing.T, role string) {
	t.Helper()
	h, store := newCarryoverWSFixture(t, "")
	id, old := h.runLead("companion task")
	h.holders.out(old, stateLine(HarnessRunning), initLine("sid-1", "auto"), replyLine("u1", "companion reply"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	c := h.runner.conv(id)
	c.do(func() { c.update(func(rec *Record) { rec.CompanionRole = role }) })
	recoveryAuditPair(t, store, id, BackendCodex)
	rec := h.record(id)
	if out := h.runner.RotateCompanion(rec.WSKey); out.Status != "queued" {
		t.Fatal(out)
	}
	next := waitHolderSwap(t, h, id, old)
	// resume=false: rotation prepares a checkpoint but must not start a turn.
	if inputs := h.userInputs(next); len(inputs) != 0 {
		t.Fatal("companion resumed without delivery", inputs)
	}
	if _, err := h.runner.Send(id, "continue companion task"); err != nil {
		t.Fatal(err)
	}
	cp := waitFirstInput(t, h, next)
	if strings.Contains(cp, "<failed-tools>") || strings.Contains(cp, "PASSING-BODY-MUST-NOT-RESTORE") {
		t.Fatalf("compaction rotation unexpectedly retained failed-tools or passing body:\n%s", cp)
	}
	for _, want := range []string{"Recent failed tools:", "verification failed", "<dialog>", "companion reply"} {
		if !strings.Contains(cp, want) {
			t.Fatalf("compaction rotation checkpoint missing %q:\n%s", want, cp)
		}
	}
	// The old audit window is consumed only by the normal rotation checkpoint.
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
}
