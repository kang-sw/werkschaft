package wsagent

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type gatedEvidenceAdapter struct {
	auditAdapter
	entered, release chan struct{}
	once             sync.Once
}

func (a *gatedEvidenceAdapter) mapLine(raw []byte, at time.Time) (bool, []auditEvent, []auditEvent) {
	a.once.Do(func() { close(a.entered); <-a.release })
	return a.auditAdapter.mapLine(raw, at)
}

func evidenceCapture(t *testing.T, gated bool) (*auditCapture, *Runner, *gatedEvidenceAdapter) {
	t.Helper()
	s := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
	a := &gatedEvidenceAdapter{auditAdapter: newWerkAudit("s1"), entered: make(chan struct{}), release: make(chan struct{})}
	if !gated {
		close(a.release)
	}
	c := newAuditCapture(&auditTap{Session: wsaudit.Session{ID: "s1", Class: wsaudit.SessionHostedLead}, Sink: s}, "werk", "capture", a, false)
	t.Cleanup(func() { c.close(); wstestutil.WaitSignal(t, "capture shutdown", c.done) })
	return c, &Runner{opts: Options{AuditWindow: s}}, a
}

func TestCompactionEvidenceDrainIncludesAccepted(t *testing.T) {
	t.Parallel()
	cap, r, a := evidenceCapture(t, true)
	var release sync.Once
	unblock := func() { release.Do(func() { close(a.release) }) }
	t.Cleanup(unblock)
	cap.line([]byte(`{"t":"tool_end","call":"c1","name":"exec","output":"drained output","failed":true}`), 0, false)
	wstestutil.WaitSignal(t, "adapter entered", a.entered)
	c := &conv{r: r, proc: &evidenceDrainProcess{capture: &streamProcess{audit: cap}}}
	result := make(chan wscompact.ToolEvidenceSet, 1)
	go func() { result <- c.captureCompactionEvidence("s1") }()
	wstestutil.Wait(t, "barrier queued behind accepted line", func() (bool, string) { return len(cap.in) > 0, "waiting for barrier admission" })
	unblock()
	var set wscompact.ToolEvidenceSet
	wstestutil.Wait(t, "evidence captured", func() (bool, string) {
		select {
		case set = <-result:
			return true, ""
		default:
			return false, "waiting"
		}
	})
	if set.Status != wscompact.EvidenceAvailable || len(set.Records) != 1 || set.Records[0].Body != "drained output" {
		t.Fatal(set)
	}
	// Werk uses its own Process implementation and must fence the same queue.
	if err := (&werkLoop{audit: cap}).flushAudit(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestCompactionEvidenceDrainTimeoutProceeds(t *testing.T) {
	t.Parallel()
	cap, r, a := evidenceCapture(t, true)
	var release sync.Once
	unblock := func() { release.Do(func() { close(a.release) }) }
	t.Cleanup(unblock)
	cap.line([]byte(`{"t":"tool_end","call":"c1","name":"exec","output":"late output"}`), 0, false)
	wstestutil.WaitSignal(t, "adapter blocked", a.entered)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Deterministic expired drain budget while an accepted record is held.
	c := &conv{r: r, proc: &evidenceDrainProcess{capture: &streamProcess{audit: cap}}}
	set := c.compactionEvidenceAfterDrain(ctx, "s1")
	if set.Status != wscompact.EvidencePartial || set.Reason != "capture-drain-timeout" {
		t.Fatal(set)
	}
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{Tools: set})
	if !strings.Contains(tr.Stream(100), "capture-drain-timeout") {
		t.Fatal("summary transcript lost drain status")
	}
	cp := wscompact.BuildCheckpoint(wscompact.CheckpointInput{FailedTools: set.Records})
	if strings.Contains(cp, "<failed-tools>") || strings.Contains(cp, "<transcript") {
		t.Fatal(cp)
	}
	unblock()
	if err := cap.flushAccepted(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.compactionToolEvidence(context.Background(), "s1"); len(got.Records) != 1 {
		t.Fatal(got)
	}
}

func TestCompactionEvidenceBarrierPendingFenceAndSaturation(t *testing.T) {
	t.Parallel()
	// A pending tee keeps the barrier unsatisfied without closing open capture.
	cap := &auditCapture{pending: map[uint64][]wsholder.Event{1: {{}}}}
	ctx, cancel := context.WithCancel(context.Background())
	b := &auditBarrier{ctx: ctx, done: make(chan struct{})}
	cap.barriers = []*auditBarrier{b}
	cap.settleBarriers()
	select {
	case <-b.done:
		t.Fatal("passed pending fence")
	default:
	}
	cancel()
	cap.settleBarriers()
	if len(cap.barriers) != 0 {
		t.Fatal("expired waiter retained")
	}
	clear(cap.pending)
	b = &auditBarrier{ctx: context.Background(), done: make(chan struct{})}
	cap.barriers = []*auditBarrier{b}
	cap.settleBarriers()
	wstestutil.WaitSignal(t, "resolved barrier", b.done)
	// Full queue admission still obeys cancellation; markers are never dropped
	// and reported as success. No running capture is needed for this invariant.
	full := &auditCapture{in: make(chan *auditItem, 1), done: make(chan struct{})}
	full.in <- &auditItem{}
	if err := full.flushAccepted(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCompactionEvidenceExternalMechanicalAndExplicit(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "mechanical"
		if explicit {
			name = "explicit"
		}
		t.Run(name, func(t *testing.T) {
			h, store := newCarryoverWSFixture(t, "")
			id, h1 := h.runLead("work before rotation")
			h.holders.out(h1, stateLine(HarnessRunning), initLine("sid-1", "auto"), replyLine("u1", "work done"), resultLine(), stateLine(HarnessIdle))
			h.idle(id)
			rec := h.record(id)
			at := time.Now()
			for i, kind := range []wsaudit.Kind{wsaudit.KindToolCall, wsaudit.KindToolResult} {
				ev, _ := wsaudit.NewEnvelope(id, "claude", at, kind)
				ev.ID, ev.CallID, ev.Subkind = "external-evidence-"+string(rune('a'+i)), "call-evidence", "Bash"
				ev.In, ev.Out, ev.Meta = `{"command":"verify"}`, "verification failed", map[string]any{"is_error": true}
				appendEvidence(t, store, ev)
			}
			passing, _ := wsaudit.NewEnvelope(id, "claude", at, wsaudit.KindToolResult)
			passing.ID, passing.CallID, passing.Out = "passing-result", "passing-call", "PASSING-BODY-MUST-NOT-RESTORE"
			appendEvidence(t, store, passing)
			resume := true
			var draft *wscompact.LeadDraft
			if explicit {
				draft = wscompact.NewLeadDraft()
				draft.Prose[3], draft.Has[3] = "authoritative state", true
			}
			out := h.runner.compactSession(rec.WSKey, "", &resume, draft, true, "")
			if out.Status != "queued" {
				t.Fatal(out)
			}
			h2 := waitHolderSwap(t, h, id, h1)
			cp := waitFirstInput(t, h, h2)
			// Compaction checkpoints never carry <failed-tools>, even when the
			// audit window holds failed results; only the mechanical fallback
			// (pool disabled here) keeps <dialog> as its safety net.
			if strings.Contains(cp, "<failed-tools>") || strings.Contains(cp, "<transcript") || strings.Contains(cp, passing.Out) {
				t.Fatal(cp)
			}
			if strings.Contains(cp, "<dialog>") == explicit {
				t.Fatalf("dialog presence want %v:\n%s", !explicit, cp)
			}
			if explicit && (!strings.Contains(cp, "authoritative state") || strings.Contains(cp, "verification failed")) {
				t.Fatal(cp)
			}
		})
	}
}

type evidenceDrainProcess struct {
	Process
	capture *streamProcess
}

func (p *evidenceDrainProcess) flushAudit(ctx context.Context) error {
	return p.capture.flushAudit(ctx)
}
