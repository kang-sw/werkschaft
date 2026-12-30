package wsagent

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func reopenPooledRecoveryWorker(t *testing.T, h *leadHarness, pool *controlledSummaryPool) {
	t.Helper()
	h.runner.Close()
	h.holders.restart()
	startPooledRecoveryRunner(t, h, pool)
}

func TestPooledRecoveryACPWorkerRestartDuringSummary(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, got, id, old := pooledRecoveryWorker(t, pool)
	c0 := h.runner.conv(id)
	// ACP normally owns accepted prompts in its mapper. Also exercise the
	// unbound journal left by an interrupted native cutover on this turn.
	c0.do(func() {
		if err := c0.update(func(rec *Record) {
			rec.UnansweredInputs = &unansweredJournal{TurnID: "original-turn", StartedAt: rec.TurnStartedAt, StartSeq: rec.TurnStartSeq, Sends: rec.Sends, Entries: []unansweredInput{{ID: "original-input", Accepted: 1, Sends: rec.Sends, Text: "work"}}}
		}); err != nil {
			t.Error(err)
		}
	})
	before := h.record(id)
	if j := before.UnansweredInputs; j == nil || j.RequestID != "" || len(j.Entries) == 0 {
		t.Fatalf("fixture must have unbound accepted input: %+v", j)
	}
	failPooledRecoveryACP(t, h, id, old, pool)
	dir := h.runner.conv(id).dir
	h.runner.Close()
	wstestutil.WaitSignal(t, "shutdown cancels live summary", pool.canceled)
	saved, err := readRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	recovery := sessionRecoveryOf(saved)
	if recovery == nil || !saved.PendingCompaction.Resume || recovery.TurnMark != before.TurnMark || recovery.DaemonInternal || !recovery.TurnOpen || len(recovery.Inputs) != 1 || !strings.Contains(recovery.Inputs[0], "work") {
		t.Fatalf("shutdown receipt=%+v pending=%+v", recovery, saved.PendingCompaction)
	}
	if len(got.list()) != 0 {
		t.Fatal("daemon shutdown settled an unfinished worker")
	}
	h.holders.restart()
	restarted := newRestartSummaryPool()
	startPooledRecoveryRunner(t, h, restarted)
	req := awaitSummaryRequest(t, restarted)
	if !strings.Contains(req.Prompt, "work") {
		t.Fatalf("restart summary lost input: %s", req.Prompt)
	}
	c := h.runner.conv(id)
	pending := pooledRecoveryPending(t, c)
	if h.holders.opCount("launch") != 1 {
		t.Fatal("restart launched while summary was held")
	}
	close(restarted.release)
	finishPooledRecovery(t, c, pending)
	fresh := h.holder(id)
	wstestutil.Wait(t, "one restored worker prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, fresh))
		return n == 1, fmt.Sprintf("prompts=%d", n)
	})
	c.do(func() {
		rec := c.record()
		if !c.turn || c.turnDaemonInternal || c.turnMark != before.TurnMark || !rec.TurnOpen || rec.TurnStartedAt != before.TurnStartedAt || rec.ActivityStartedAt != before.ActivityStartedAt || sessionRecoveryOf(rec) != nil || !c.acpRecoveryRetried {
			t.Errorf("restarted continuation changed logical task: before=%+v after=%+v", before, rec)
		}
	})
	completeRecoveryWorker(t, h, BackendAgy, fresh)
	assertPooledRecoveryWorkerResult(t, h, got, id, before, TurnDone)
	if len(agyPromptIDs(h, fresh)) != 1 {
		t.Fatal("recovery sent more than one continuation before shutdown")
	}
	// Reopen the settled worker too: a completed recovery has no residual
	// receipt that can submit a second continuation or parent report.
	reopenPooledRecoveryWorker(t, h, newRestartSummaryPool())
	if c := h.runner.conv(id); c != nil {
		c.do(func() { c.kick() })
	}
	// sleepAtShutdown stops the idle holder, and fakeHolders.Stop removes
	// its input history. The pre-close check above owns prompt cardinality;
	// the persisted task plus launch/report counts cover this reopen.
	rec := h.record(id)
	if sessionRecoveryOf(rec) != nil || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Mark != before.TurnMark || len(got.list()) != 1 || h.holders.opCount("launch") != 2 {
		t.Fatalf("reopen duplicated completion: reports=%+v ops=%v recovery=%+v turn_open=%v", got.list(), h.holders.opList(), sessionRecoveryOf(rec), rec.TurnOpen)
	}
}

func TestPooledRecoveryInterruptWithdrawsAcrossRestart(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, got, id, old := pooledRecoveryWorker(t, pool)
	before := h.record(id)
	c := h.runner.conv(id)
	pending := failPooledRecoveryACP(t, h, id, old, pool)
	if _, _, err := h.runner.Interrupt(id); err != nil {
		t.Fatal(err)
	}
	finishPooledRecovery(t, c, pending)
	wstestutil.WaitSignal(t, "interrupted summary canceled", pool.canceled)
	assertPooledRecoveryWorkerResult(t, h, got, id, before, TurnInterrupted)
	c.do(func() {
		if sessionRecoveryOf(c.record()) != nil || c.turn || c.turnDaemonInternal {
			t.Errorf("interrupt retained continuation ownership: %+v", c.record())
		}
	})
	fresh := h.holder(id)
	if len(agyPromptIDs(h, fresh)) != 0 {
		t.Fatal("interrupted recovery sent continuation")
	}
	reopenPooledRecoveryWorker(t, h, newRestartSummaryPool())
	if c := h.runner.conv(id); c != nil {
		c.do(func() { c.kick() })
	}
	rec := h.record(id)
	if sessionRecoveryOf(rec) != nil || rec.TurnOpen || len(got.list()) != 1 || len(agyPromptIDs(h, fresh)) != 0 || h.holders.opCount("launch") != 2 {
		t.Fatalf("reopen continued or double-settled interrupted worker: rec=%+v reports=%+v ops=%v", rec, got.list(), h.holders.opList())
	}
}

func TestPooledRecoveryCloseWithdrawsAcrossRestart(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, got, id, old := pooledRecoveryWorker(t, pool)
	c := h.runner.conv(id)
	pending := failPooledRecoveryACP(t, h, id, old, pool)
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "close finishes recovery", pending.done)
	wstestutil.WaitSignal(t, "close cancels summary", pool.canceled)
	rec, err := readRecord(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if sessionRecoveryOf(rec) != nil || rec.TurnOpen || rec.ClosedAt == "" {
		t.Fatalf("close retained recovery task: %+v", rec)
	}
	launches := h.holders.opCount("launch")
	reopenPooledRecoveryWorker(t, h, newRestartSummaryPool())
	if h.holders.opCount("launch") != launches || len(got.list()) != 0 {
		t.Fatalf("closed worker resumed or reported after reopen: ops=%v reports=%+v", h.holders.opList(), got.list())
	}
}

func TestPooledRecoveryNativeDiscardedAtOpen(t *testing.T) {
	pool := newHandoffSummaryPool()
	h := newLeadHarness(t)
	startPooledRecoveryRunner(t, h, pool)
	id, old := h.runLead("completed prior task")
	h.holders.out(old, turnLines("native-before-discard", "original", "completed prior result")...)
	h.idle(id)
	c := h.runner.conv(id)
	c.do(func() {
		c.stopProcess("")
		if err := c.update(func(rec *Record) {
			rec.SessionID = ""
			rec.NativeDiscardedAt = time.Unix(100, 0).UTC().Format(time.RFC3339)
		}); err != nil {
			t.Error(err)
		}
	})
	// This is a real load-time recovery. Wiring must be installed before Start.
	reopenPooledRecoveryWorker(t, h, pool)
	if _, err := h.runner.Send(id, "ordinary input after native discard"); err != nil {
		t.Fatal(err)
	}
	awaitSummaryRequest(t, pool)
	c = h.runner.conv(id)
	pending := pooledRecoveryPending(t, c)
	c.do(func() {
		rec := c.record()
		if recovery := sessionRecoveryOf(rec); recovery == nil || rec.PendingCompaction.Resume {
			t.Errorf("discarded open lost non-resume recovery: %+v", rec)
		}
	})
	close(pool.release)
	finishPooledRecovery(t, c, pending)
	fresh := h.holder(id)
	wstestutil.Wait(t, "ordinary input on fresh native session", func() (bool, string) {
		inputs := h.userInputs(fresh)
		return len(inputs) == 1 && strings.Contains(fmt.Sprint(inputs), "ordinary input after native discard"), fmt.Sprint(inputs)
	})
	if fresh == old || strings.Contains(strings.Join(h.userInputs(fresh), "\n"), "Continue the unfinished task") {
		t.Fatal("discarded opening resumed the completed worker task")
	}
	// Claude reports fresh identity asynchronously. Only its real init event
	// clears the discard stamp, after the first prompt has been accepted.
	h.holders.out(fresh, initLine("native-after-discard", "dontAsk"))
	wstestutil.Wait(t, "fresh native identity persisted", func() (bool, string) {
		rec := h.record(id)
		return rec.SessionID == "native-after-discard" && rec.NativeDiscardedAt == "", fmt.Sprintf("session=%q discard=%q", rec.SessionID, rec.NativeDiscardedAt)
	})
	c.do(func() {})
	saved, err := readRecord(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if sessionRecoveryOf(saved) != nil || saved.NativeDiscardedAt != "" {
		t.Fatalf("fresh opening retained recovery=%+v discard=%q", sessionRecoveryOf(saved), saved.NativeDiscardedAt)
	}
}

// The daemon marks shutdown before its runner closes. A summary completing
// inside that interval must retain the receipt instead of accepting a fresh
// continuation or reporting the worker as failed.
func TestPooledRecoveryShutdownWinsSummaryCompletion(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, got, id, old := pooledRecoveryWorker(t, pool)
	c := h.runner.conv(id)
	before := h.record(id)
	pending := failPooledRecoveryACP(t, h, id, old, pool)
	h.runner.BeginShutdown()
	close(pool.release)
	wstestutil.WaitSignal(t, "summary completion observes daemon shutdown", pending.done)
	c.do(func() {
		rec := c.record()
		recovery := sessionRecoveryOf(rec)
		if c.proc != nil || recovery == nil || !rec.PendingCompaction.Resume || recovery.TurnMark != before.TurnMark || recovery.DaemonInternal {
			t.Errorf("shutdown completion consumed owed task: proc=%v recovery=%+v", c.proc, recovery)
		}
	})
	if h.holders.opCount("launch") != 1 || len(got.list()) != 0 {
		t.Fatalf("shutdown completion started or settled worker: ops=%v reports=%+v", h.holders.opList(), got.list())
	}
	h.runner.Close()
	rec, err := readRecord(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if sessionRecoveryOf(rec) == nil || !rec.PendingCompaction.Resume {
		t.Fatalf("shutdown did not persist continuation: pending=%+v", rec.PendingCompaction)
	}
}

func TestPooledRecoveryStopWithdrawsAcrossRestart(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, got, id, old := pooledRecoveryWorker(t, pool)
	c := h.runner.conv(id)
	before := h.record(id)
	pending := failPooledRecoveryACP(t, h, id, old, pool)
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	finishPooledRecovery(t, c, pending)
	assertPooledRecoveryWorkerResult(t, h, got, id, before, TurnInterrupted)
	fresh := h.holder(id)
	if len(agyPromptIDs(h, fresh)) != 0 {
		t.Fatal("explicit stop sent restored continuation")
	}
	reopenPooledRecoveryWorker(t, h, newRestartSummaryPool())
	if c := h.runner.conv(id); c != nil {
		c.do(func() { c.kick() })
	}
	rec := h.record(id)
	if sessionRecoveryOf(rec) != nil || rec.TurnOpen || len(got.list()) != 1 || len(agyPromptIDs(h, fresh)) != 0 || h.holders.opCount("launch") != 2 {
		t.Fatalf("stopped recovery resumed or settled twice: recovery=%+v turn_open=%v reports=%+v ops=%v", sessionRecoveryOf(rec), rec.TurnOpen, got.list(), h.holders.opList())
	}
}

// Successful Full Quit fences starts before it begins daemon shutdown.
// Unlike a reload, that explicit user action withdraws unfinished recovery.
func TestPooledRecoveryFullQuit(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, got, id, old := pooledRecoveryWorker(t, pool)
	c := h.runner.conv(id)
	pending := failPooledRecoveryACP(t, h, id, old, pool)
	resume := h.runner.FenceDurableStarts()
	defer resume()
	h.runner.BeginShutdown()
	h.runner.Close()
	wstestutil.WaitSignal(t, "full quit ends live summary", pending.done)
	wstestutil.WaitSignal(t, "full quit cancels summary work", pool.canceled)
	saved, err := readRecord(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if sessionRecoveryOf(saved) != nil || saved.TurnOpen {
		t.Errorf("full quit retained withdrawn task: recovery=%+v turn_open=%v", sessionRecoveryOf(saved), saved.TurnOpen)
	}
	if h.holders.opCount("launch") != 1 || len(got.list()) > 1 {
		t.Errorf("full quit started replacement or settled twice: ops=%v reports=%+v", h.holders.opList(), got.list())
	}
	reopened := newRestartSummaryPool()
	reopenPooledRecoveryWorker(t, h, reopened)
	if c := h.runner.conv(id); c != nil {
		c.do(func() {
			rec := c.record()
			if sessionRecoveryOf(rec) != nil || rec.TurnOpen || c.turn || c.summaryPending != nil {
				t.Errorf("reopen revived full-quit recovery: recovery=%+v turn_open=%v turn=%v pending=%v", sessionRecoveryOf(rec), rec.TurnOpen, c.turn, c.summaryPending != nil)
			}
		})
	}
	if h.holders.opCount("launch") != 1 || len(got.list()) > 1 {
		t.Errorf("full-quit reopen resumed or double-settled: ops=%v reports=%+v", h.holders.opList(), got.list())
	}
}

// Exercise real queued -> retired -> completed writes, then put the retired
// record through the baseline writer before restarting the runner. The completed
// stage is also decoded through that writer: its input is still unacknowledged.
func TestPooledRecoveryV0571LifecycleRestart(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, got, id, old := pooledRecoveryWorker(t, pool)
	before := h.record(id)
	c := h.runner.conv(id)
	var snapshots [][]byte
	capture := func(c *conv) {
		c.do(func() {
			previous := c.onPersistRecord
			c.onPersistRecord = func(rec Record) error {
				raw, err := json.Marshal(rec)
				if err != nil {
					return err
				}
				snapshots = append(snapshots, raw)
				if previous != nil {
					return previous(rec)
				}
				return nil
			}
		})
	}
	capture(c)
	failPooledRecoveryACP(t, h, id, old, pool)
	h.runner.Close()
	wstestutil.WaitSignal(t, "baseline rewrite follows shutdown cancellation", pool.canceled)
	saved, err := readRecord(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	raw := rewritePooledRecoveryV0571(t, pooledRecoveryJSON(t, saved), func(old *pooledRecoveryV0571Record) {
		old.Label = "baseline edited label"
	})
	if err := writeFileAtomic(recordPath(c.dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	h.holders.restart()
	restarted := newRestartSummaryPool()
	startPooledRecoveryRunner(t, h, restarted)
	req := awaitSummaryRequest(t, restarted)
	if !strings.Contains(req.Prompt, "work") {
		t.Fatal("baseline rewrite lost accepted recovery input")
	}
	c = h.runner.conv(id)
	capture(c)
	pending := pooledRecoveryPending(t, c)
	close(restarted.release)
	finishPooledRecovery(t, c, pending)
	fresh := h.holder(id)
	wstestutil.Wait(t, "baseline rewrite permits one recovery continuation", func() (bool, string) {
		n := len(agyPromptIDs(h, fresh))
		return n == 1, fmt.Sprintf("prompts=%d", n)
	})
	// Take the completed capture prefix on the actor, including the input-accept
	// write. Later writes cannot race with this private snapshot.
	var captured [][]byte
	c.do(func() { captured = append([][]byte(nil), snapshots...) })
	seen := make(map[string]bool)
	hadReceipt, clears := false, 0
	for _, raw := range captured {
		var rec Record
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		if sessionRecoveryOf(rec) == nil {
			if hadReceipt {
				clears++
			}
			hadReceipt = false
			continue
		}
		hadReceipt = true
		seen[rec.PendingCompaction.Stage] = true
		oldRaw := rewritePooledRecoveryV0571(t, raw, func(old *pooledRecoveryV0571Record) {
			old.Label = "unrelated lifecycle edit"
		})
		var reopened Record
		if err := json.Unmarshal(oldRaw, &reopened); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rec.PendingCompaction, reopened.PendingCompaction) {
			t.Fatalf("baseline rewrite lost actual %s receipt: before=%+v after=%+v", rec.PendingCompaction.Stage, sessionRecoveryOf(rec), sessionRecoveryOf(reopened))
		}
	}
	for _, stage := range []string{compactStageQueued, compactStageRetired, compactStageCompleted} {
		if !seen[stage] {
			t.Errorf("did not exercise actual %s persistence", stage)
		}
	}
	if hadReceipt || clears != 1 {
		t.Fatalf("acceptance cleared receipt %d times, retained=%v", clears, hadReceipt)
	}
	completeRecoveryWorker(t, h, BackendAgy, fresh)
	assertPooledRecoveryWorkerResult(t, h, got, id, before, TurnDone)
	if len(agyPromptIDs(h, fresh)) != 1 {
		t.Fatal("recovery input was delivered more than once")
	}
}

func TestPooledRecoveryV0571CancellationAcrossRestart(t *testing.T) {
	for _, action := range []string{"clear", "withdraw", "settle", "replace"} {
		t.Run(action, func(t *testing.T) {
			pool := newHandoffSummaryPool()
			h, got, id, old := pooledRecoveryWorker(t, pool)
			c := h.runner.conv(id)
			failPooledRecoveryACP(t, h, id, old, pool)
			h.runner.Close()
			wstestutil.WaitSignal(t, "shutdown precedes baseline cancellation", pool.canceled)
			saved, err := readRecord(c.dir)
			if err != nil {
				t.Fatal(err)
			}
			raw := rewritePooledRecoveryV0571(t, pooledRecoveryJSON(t, saved), func(old *pooledRecoveryV0571Record) {
				old.TurnOpen = false
				old.TurnStartedAt = 0
				old.LastTurn = turnStamp(old.TurnMark, TurnInterrupted)
				switch action {
				case "clear":
					old.PendingCompaction = nil
				case "withdraw":
					old.PendingCompaction.Resume, old.PendingCompaction.ResumeInternal = false, false
				case "settle":
					old.PendingCompaction.Stage = compactStageCompleted
					old.PendingCompaction.Resume, old.PendingCompaction.ResumeInternal = false, false
					old.LastTurn = turnStamp(old.TurnMark, TurnDone)
				case "replace":
					old.PendingCompaction = &pooledRecoveryV0571Compaction{Stage: compactStageCompleted, Note: "a later handoff"}
					old.TurnMark++
				}
			})
			// Unknown metadata survives the baseline cancellation, even though
			// the known handoff no longer owns its input.
			var members map[string]json.RawMessage
			if err := json.Unmarshal(raw, &members); err != nil {
				t.Fatal(err)
			}
			if len(members["pending_session_recovery"]) == 0 {
				t.Fatal("baseline fixture accidentally dropped the stale receipt")
			}
			if err := writeFileAtomic(recordPath(c.dir), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			h.holders.restart()
			startPooledRecoveryRunner(t, h, newRestartSummaryPool())
			c = h.runner.conv(id)
			if c != nil {
				c.do(func() {
					c.kick()
					if sessionRecoveryOf(c.record()) != nil || c.hasSessionRecoveryResume() || c.turn {
						t.Error("baseline cancellation revived a recovery turn")
					}
				})
			}
			if sessionRecoveryOf(h.record(id)) != nil || h.holders.opCount("launch") != 1 || len(got.list()) != 0 {
				t.Fatalf("canceled input resumed or re-reported: launches=%d reports=%d", h.holders.opCount("launch"), len(got.list()))
			}
		})
	}
}
