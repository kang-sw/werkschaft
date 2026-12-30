package wsagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the real persisted parent/child lineage, actor, holder transport and
// OwnedTurn. Only inference is gated; no rotation callback is invoked by tests.
type sidecarHandoffFixture struct {
	*boardReplacementFixture
	pool   *controlledSummaryPool
	holder string
	audit  *memSink
}

func newSidecarHandoff(t *testing.T, pool *controlledSummaryPool) *sidecarHandoffFixture {
	t.Helper()
	base := newBoardReplacementFixture(t, nil)
	base.harness.runner = base.r
	base.r.opts.Keys = &plainPlaybookKeys{}
	sink := &memSink{}
	base.r.opts.AuditSink = sink
	if err := base.r.writePermissionSelectionAs(base.child.id, base.child.dir, PermissionReadOnly, true, true); err != nil {
		t.Fatal(err)
	}
	installPooledSummary(t, base.r, pool)
	base.harness.send(base.child.id, "handoff source transcript")
	holder := base.harness.holder(base.child.id)
	base.harness.holders.out(holder, handoffTurnLines("handoff-source", "u1", "source reply")...)
	base.harness.idle(base.child.id)
	return &sidecarHandoffFixture{base, pool, holder, sink}
}

func handoffTurnLines(session, input, reply string) []string {
	return []string{stateLine(HarnessRunning), initLine(session, "dontAsk"), replyLine(input, reply), resultLine(), stateLine(HarnessIdle)}
}
func (f *sidecarHandoffFixture) admit(t *testing.T, request string) (*OwnedTurn, *pendingRotation) {
	t.Helper()
	turn := NewPersistentTurn(false, nil, nil)
	turn.ConfigureBoardSidecar(request, false, func() string { return "status: failed\nrequest_id: " + request }, nil,
		func(fn func(string) (string, error)) error { _, err := fn("claude.small"); return err },
		func(Record) error { return nil },
		func(key string) error {
			if f.lead.record().BoardSidecarKey != key {
				return errors.New("binding changed")
			}
			return nil
		})
	if err := f.r.ContinueBoardSidecar(f.caller(), f.childKey, "dispatch "+request, turn); err != nil {
		t.Fatal(err)
	}
	awaitSummaryRequest(t, f.pool)
	var pending *pendingRotation
	f.child.do(func() {
		pending = f.child.summaryPending
		guard := f.child.boardReplace.Load()
		if pending == nil || !pending.executor || guard == nil || !guard.handoff || f.child.owned != nil {
			t.Error("handoff did not retain live-holder reservation")
		}
	})
	if rec := f.child.record(); rec.BoardSidecarRequest != request || rec.BoardSidecarInterruption == "" || rec.TurnOpen {
		t.Fatal("handoff not checkpointed before returning")
	}
	return turn, pending
}
func awaitHandoffTurn(t *testing.T, turn *OwnedTurn) TurnResult {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case result := <-turn.Done():
		return result
	case <-ctx.Done():
		t.Fatal("owned handoff did not settle")
		return TurnResult{}
	}
}
func (f *sidecarHandoffFixture) awaitInput(t *testing.T) string {
	t.Helper()
	var holder string
	wstestutil.Wait(t, "fresh holder accepts owned handoff", func() (bool, string) {
		holder = f.child.record().HolderID
		if holder == "" || holder == f.holder {
			return false, "waiting for new holder"
		}
		inputs := f.harness.userInputs(holder)
		return len(inputs) == 1, fmt.Sprintf("holder=%s inputs=%q", holder, inputs)
	})
	return holder
}
func (f *sidecarHandoffFixture) assertReleased(t *testing.T) {
	t.Helper()
	var busy bool
	f.child.do(func() {
		busy = f.child.summaryPending != nil || f.child.boardReplace.Load() != nil || f.child.owned != nil
	})
	state, err := f.r.Get(f.child.id)
	if err != nil || state.Compacting || busy || f.child.record().BoardSidecarRequest != "" {
		t.Fatal("handoff left compaction/ownership reservation busy")
	}
}

func TestBoardSidecarHandoffFallback(t *testing.T) {
	for _, mode := range []string{"pooled", "error", "response_start", "inference", "eof_clean", "eof_error", "epoch"} {
		t.Run(mode, func(t *testing.T) {
			pool := newHandoffSummaryPool()
			switch mode {
			case "error":
				pool.err = ErrEphemeralPoolClosed
			case "response_start":
				pool.err = ErrResponseStartTimeout
			case "inference":
				pool.err = ErrInferenceTimeout
			}
			f := newSidecarHandoff(t, pool)
			log := pooledSummaryLogs(t, f.child)
			owner, pending := f.admit(t, "handoff-request")
			switch mode {
			case "eof_clean", "eof_error":
				// Exit the actual holder-backed process while its handoff guard is held.
				// Clean EOF reaches processExited; a nonzero exit emits Fatal.
				code := 0
				if mode == "eof_error" {
					code = 1
				}
				f.harness.holders.exit(f.holder, code)
				wstestutil.WaitSignal(t, "EOF cancels inference", pool.canceled)
			case "epoch":
				// A genuine unsolicited running event reaches beginTurnWith. Merely
				// applying a live projection would miss task/ownership side effects.
				f.harness.holders.out(f.holder, stateLine(HarnessRunning))
				wstestutil.WaitSignal(t, "new turn epoch cancels inference", pool.canceled)
			default:
				close(pool.release)
			}
			wstestutil.WaitSignal(t, "rotation completes", pending.done)
			if err := awaitRotation(pending); err != nil {
				t.Fatalf("%s should continue mechanically: %v", mode, err)
			}
			holder := f.awaitInput(t)
			// The summary/old holder boundary must not settle the owned board request.
			if len(owner.Done()) != 0 || f.child.record().BoardSidecarRequest != "handoff-request" {
				t.Fatal("old holder prematurely settled the board request")
			}
			input := strings.Join(f.harness.userInputs(holder), "\n")
			marker := "handoff source transcript"
			outcome := "mechanical"
			if mode == "pooled" {
				marker = "pooled unique checkpoint"
				outcome = "pooled"
			}
			if strings.HasPrefix(mode, "eof_") || mode == "epoch" {
				outcome = "deterministic_after_retire"
			}
			if !strings.Contains(input, marker) || !strings.Contains(input, "dispatch handoff-request") {
				t.Fatalf("wrong restore/input: %q", input)
			}
			if mode != "pooled" && strings.Contains(input, "pooled unique checkpoint") {
				t.Fatal("failed summary leaked prose")
			}
			assertSummaryLog(t, log, f.child.id, "outcome", outcome)
			var cuts []wsaudit.Envelope
			for _, ev := range f.audit.events() {
				if ev.Session == f.child.id && ev.Kind == wsaudit.KindCompaction {
					cuts = append(cuts, ev)
				}
			}
			if len(cuts) != 1 || cuts[0].Meta["mode"] != "ws" || cuts[0].Meta["trigger"] != wslive.TriggerManual || cuts[0].Meta["trigger_path"] != "harness_switch" || wscompact.ParseCheckpointSummary(cuts[0].Out) == nil || !strings.Contains(cuts[0].Out, marker) {
				t.Fatalf("missing handoff audit metadata/prose: %+v", cuts)
			}
			if mode == "response_start" {
				assertSummaryLog(t, log, f.child.id, "pass1", "phase1_timeout")
			}
			if mode == "inference" {
				assertSummaryLog(t, log, f.child.id, "pass1", "phase2_timeout")
			}
			f.harness.holders.out(holder, handoffTurnLines("handoff-next", "u2", "completed")...)
			result := awaitHandoffTurn(t, owner)
			if result.Status != TurnDone {
				t.Fatalf("result=%+v", result)
			}
			f.assertReleased(t)
		})
	}
}

func TestBoardSidecarHandoffAbort(t *testing.T) {
	for _, mode := range []string{"interrupt", "cancel", "close", "quit"} {
		t.Run(mode, func(t *testing.T) {
			pool := newHandoffSummaryPool()
			f := newSidecarHandoff(t, pool)
			owner, pending := f.admit(t, "aborted-handoff")
			switch mode {
			case "interrupt":
				owner.InterruptBoardSidecar(false)
			case "cancel":
				owner.Cancel()
			case "close":
				if _, err := f.r.CloseConversation(f.child.id); err != nil {
					t.Fatal(err)
				}
			case "quit":
				f.r.Close()
			}
			wstestutil.WaitSignal(t, "summary canceled", pool.canceled)
			wstestutil.WaitSignal(t, "rotation abort joined", pending.done)
			if !errors.Is(awaitRotation(pending), context.Canceled) {
				t.Fatal(pending.err)
			}
			if mode != "cancel" {
				if result := awaitHandoffTurn(t, owner); result.Status != TurnInterrupted {
					t.Fatal(result)
				}
			}
			if mode == "interrupt" || mode == "cancel" {
				f.assertReleased(t)
				var resolves atomic.Int32
				// This real next admission must reach route resolution; busy is checked
				// before this callback, so it catches stuck cmpActive/guard state.
				probe := mcpNSProbeTurn("after-abort", &resolves)
				if err := f.r.ContinueBoardSidecar(f.caller(), f.childKey, "follow-up", probe); !errors.Is(err, errMCPNSProbe) || resolves.Load() != 1 {
					t.Fatalf("follow-up refused: %v resolves=%d", err, resolves.Load())
				}
			}
			if got := f.child.record(); got.PendingCompaction != nil {
				t.Fatal("abort committed a restore checkpoint")
			}
		})
	}
}

type handoffBudgetContext struct {
	context.Context
	deadline time.Time
}

func (c handoffBudgetContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestBoardSidecarHandoffBudgetPolicy(t *testing.T) {
	if handoffSummaryResponseStartBudget != 30*time.Second || handoffSummaryInferenceBudget != 2*time.Minute || handoffSummaryMaxPasses != 3 || handoffSummaryWallClockBudget != 5*time.Minute {
		t.Fatal("live handoff limits drifted")
	}
	// A shortened restart override cannot silently loosen or shorten live limits.
	overrideRetiredSummaryRestartBudgets(t, 1, time.Second, time.Second, 2*time.Second)
	req := EphemeralRequest{ResponseStartTimeout: 30 * time.Second, InferenceTimeout: 2 * time.Minute}
	// This context exposes deadline data only; no timer or waiting is needed.
	liveCtx := handoffBudgetContext{context.Background(), time.Now().Add(5 * time.Minute)}
	if err := newHandoffSummaryPool().checkBudgets(liveCtx, req); err != nil {
		t.Fatal(err)
	}
	if err := newRestartSummaryPool().checkBudgets(liveCtx, req); err == nil {
		t.Fatal("restart fixture accepted live policy after restart override")
	}
	if err := newControlledSummaryPool().checkBudgets(liveCtx, req); err == nil {
		t.Fatal("ordinary fixture accepted handoff inference budget")
	}
	shortCtx := handoffBudgetContext{context.Background(), time.Now().Add(time.Minute)}
	if err := newHandoffSummaryPool().checkBudgets(shortCtx, req); err == nil {
		t.Fatal("live fixture accepted a shortened wall deadline")
	}
}
