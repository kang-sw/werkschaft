package wsagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// startPrebindRunner starts a runner as a daemon start does, optionally
// expecting hosted exec jobs before Start so its inventory stays deferred
// until BindExecJobs. It mirrors leadHarness.start's cleanup registration.
func startPrebindRunner(t *testing.T, h *leadHarness, expect bool) {
	t.Helper()
	h.runner = NewRunner(h.opts)
	if h.endpoint != "" {
		h.runner.SetEndpoint(h.endpoint)
	}
	if expect {
		h.runner.ExpectExecJobs()
	}
	h.runner.Start(func(string, string) { h.notes.Add(1) })
	t.Cleanup(h.runner.Close)
	t.Cleanup(h.holders.drain)
}

// setupPrebindRejoined spawns a work turn under a retained fake holder,
// quits the runner, and rejoins it on a fresh runner. When expect is set
// the rejoined runner defers exec-job inventory (ExpectExecJobs before
// Start); otherwise it is a directly constructed non-expecting runner.
// The returned mark is the original open turn's mark.
func setupPrebindRejoined(t *testing.T, expect bool) (*leadHarness, *reports, State, string, uint64) {
	t.Helper()
	h, got := configureHeldWorkerHarness(t)
	h.opts.heartbeat = time.Hour // Only a bind wake may settle a held report.
	startPrebindRunner(t, h, false)
	worker, holder := spawnRecoveryWorker(t, h)
	before := h.record(worker.ID)

	h.runner.Close()
	h.holders.restart()
	startPrebindRunner(t, h, expect)
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, worker.ID, "pre-bind replay finished")
	h.quiesce(worker.ID)

	after := h.record(worker.ID)
	if !after.TurnOpen || after.TurnMark != before.TurnMark || after.HolderID != before.HolderID || after.TurnStartSeq != before.TurnStartSeq {
		t.Fatalf("rejoined child lost its open turn identity: before=%+v after=%+v", before, after)
	}
	return h, got, h.state(worker.ID), holder, before.TurnMark
}

// emitPrebindFinal writes the original turn's live reply and end to the
// retained holder after replay, optionally announcing a genuine
// background task first.
func emitPrebindFinal(t *testing.T, h *leadHarness, holder string, bg bool) {
	t.Helper()
	lines := []string{}
	if bg {
		lines = append(lines, tasksLine(1))
	}
	lines = append(lines, recoveryWorkerReply("prebind done")...)
	h.holders.out(holder, lines...)
}

// waitPrebindPending waits, through the actor loop, until the clean
// TurnDone is held undecided in pendingSettlement with its original
// reply and mark, and the persisted record is still open and unvoided.
func waitPrebindPending(t *testing.T, h *leadHarness, id string, mark uint64, reply string) {
	t.Helper()
	wstestutil.Wait(t, "clean TurnDone held pending exec binding", func() (bool, string) {
		c := h.runner.conv(id)
		if c == nil {
			return false, "conversation not resident"
		}
		var held, await bool
		var pendMark uint64
		var status, heldReply string
		c.do(func() {
			heldReply = c.reply
			if c.pendingSettlement != nil {
				held = true
				await = c.pendingSettlement.awaitExec
				pendMark = c.pendingSettlement.mark
				status = c.pendingSettlement.status
			}
		})
		rec := h.record(id)
		return held && await && pendMark == mark && status == TurnDone && heldReply == reply &&
				rec.TurnOpen && rec.TurnMark == mark && rec.Voided == 0 && rec.LastTurn == nil,
			fmt.Sprintf("held=%v await=%v mark=%d status=%s reply=%q rec=%+v", held, await, pendMark, status, heldReply, rec)
	})
	h.quiesce(id)
}

// assertPrebindHeld is the causal-barrier check that a deferred TurnDone
// published nothing: the actor still holds it, Wait still reports the
// turn running, and no parent mail exists.
func assertPrebindHeld(t *testing.T, h *leadHarness, got *reports, id string, mark uint64, reply string) {
	t.Helper()
	c := h.runner.conv(id)
	if c == nil {
		t.Fatal("conversation not resident")
	}
	var held, await bool
	var pendMark uint64
	var status, heldReply string
	c.do(func() {
		heldReply = c.reply
		if c.pendingSettlement != nil {
			held = true
			await = c.pendingSettlement.awaitExec
			pendMark = c.pendingSettlement.mark
			status = c.pendingSettlement.status
		}
	})
	if !held || !await || pendMark != mark || status != TurnDone || heldReply != reply {
		t.Fatalf("pre-bind actor hold = held=%v await=%v mark=%d status=%s reply=%q, want mark %d done %q", held, await, pendMark, status, heldReply, mark, reply)
	}
	if res, err := h.runner.Wait(context.Background(), id, 0); err != nil || res.Status != TurnRunning {
		t.Fatalf("pre-bind Wait = %+v, %v, want running", res, err)
	}
	if rec := h.record(id); !rec.TurnOpen || rec.TurnMark != mark || rec.Voided != 0 || rec.LastTurn != nil {
		t.Fatalf("pre-bind record settled against the sentinel: %+v", rec)
	}
	if got != nil {
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("pre-bind mail published: %+v", mails)
		}
	}
}

func requirePrebindMail(t *testing.T, mail capturedChildMail, id, content string) {
	t.Helper()
	if mail.recipient != leadParent.ReplyID || mail.env.From != "" || mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || mail.env.Content != content {
		t.Fatalf("child mail = %+v, want original report %q to the lead parent", mail, content)
	}
}

// waitPrebindTerminal waits for exactly the original terminal mail and
// its stamp at the original mark, with no void consuming that mark.
func waitPrebindTerminal(t *testing.T, h *leadHarness, got *reports, id string, mark uint64) {
	t.Helper()
	wstestutil.Wait(t, "binding settles the held report terminally", func() (bool, string) {
		rec := h.record(id)
		mails := got.lead()
		return len(mails) == 1 && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Mark == mark &&
				rec.LastTurn.Result.Status == TurnDone && rec.Voided == 0,
			fmt.Sprintf("mails=%+v rec=%+v", mails, rec)
	})
	h.quiesce(id)
	requirePrebindMail(t, got.lead()[0], id, "prebind done")
	requireChildStamp(t, h.record(id), mark, TurnDone)
	if rec := h.record(id); rec.Voided == mark {
		t.Fatalf("terminal stamp voided its own mark: %+v", rec)
	}
}

// waitPrebindFirstMail waits until the original report is the first
// mail out. A queued successor or error may settle immediately behind
// it, so it asserts presence and order, not a transient stamp.
func waitPrebindFirstMail(t *testing.T, h *leadHarness, got *reports, id string) {
	t.Helper()
	wstestutil.Wait(t, "original report settles first", func() (bool, string) {
		mails := got.lead()
		if len(mails) == 0 {
			return false, "no mail yet"
		}
		return mails[0].env.Content == "prebind done" && mails[0].env.ReplyTo == wsmailbox.ReplyIDPrefix+id,
			fmt.Sprintf("mails=%+v", mails)
	})
	h.quiesce(id)
}

func waitPrebindInterim(t *testing.T, h *leadHarness, id string, mark uint64) {
	t.Helper()
	wstestutil.Wait(t, "held report settles interim against the real hold", func() (bool, string) {
		rec := h.record(id)
		st := h.state(id)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Voided == mark && st.Holding,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	h.quiesce(id)
}

// TestExecPrebindRejoinedTurnDoneDeferredUntilBind covers a clean
// TurnDone from a genuinely rejoined child (retained holder replayed,
// final reply emitted live after replay) while exec inventory is
// deferred. Binding classifies it against the real counts and genuine
// holding; non-expecting and BindExecJobs(nil) runners settle at once.
func TestExecPrebindRejoinedTurnDoneDeferredUntilBind(t *testing.T) {
	t.Run("zero_exec_terminal", func(t *testing.T) {
		h, got, worker, holder, mark := setupPrebindRejoined(t, true)
		emitPrebindFinal(t, h, holder, false)
		waitPrebindPending(t, h, worker.ID, mark, "prebind done")
		assertPrebindHeld(t, h, got, worker.ID, mark, "prebind done")

		// A change signal before binding must not settle against the sentinel.
		h.runner.ExecJobsChanged()
		assertPrebindHeld(t, h, got, worker.ID, mark, "prebind done")

		h.runner.BindExecJobs(newFakeExecJobs())
		waitPrebindTerminal(t, h, got, worker.ID, mark)
		h.runner.ExecJobsChanged()
		h.quiesce(worker.ID)
		if mails := got.list(); len(mails) != 1 {
			t.Fatalf("reconsideration after terminal settlement duplicated mail: %+v", mails)
		}
	})

	t.Run("live_exec_interim_then_lift_no_late_mail", func(t *testing.T) {
		h, got, worker, holder, mark := setupPrebindRejoined(t, true)
		emitPrebindFinal(t, h, holder, false)
		waitPrebindPending(t, h, worker.ID, mark, "prebind done")
		assertPrebindHeld(t, h, got, worker.ID, mark, "prebind done")

		jobs := newFakeExecJobs()
		jobs.set(worker.ID, 1)
		h.runner.BindExecJobs(jobs)
		waitPrebindInterim(t, h, worker.ID, mark)
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("premature parent mail for a real surviving job: %+v", mails)
		}
		if st := h.state(worker.ID); !st.HoldingShell || !st.LiveExec {
			t.Fatalf("interim state = %+v, want shell holding for the live job", st)
		}

		jobs.set(worker.ID, 0)
		h.runner.ExecJobsChanged()
		wstestutil.Wait(t, "derived holding clears when the job ends", func() (bool, string) {
			st := h.state(worker.ID)
			return !st.Holding && !st.HoldingShell && !st.LiveExec, fmt.Sprintf("st=%+v", st)
		})
		h.quiesce(worker.ID)
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("late mail synthesized when the hold lifted: %+v", mails)
		}
		if rec := h.record(worker.ID); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != mark {
			t.Fatalf("interim stamp moved after the hold lifted: %+v", rec)
		}
	})

	t.Run("genuine_bg_task_interim", func(t *testing.T) {
		h, got, worker, holder, mark := setupPrebindRejoined(t, true)
		emitPrebindFinal(t, h, holder, true)
		waitPrebindPending(t, h, worker.ID, mark, "prebind done")
		assertPrebindHeld(t, h, got, worker.ID, mark, "prebind done")

		h.runner.BindExecJobs(newFakeExecJobs())
		waitPrebindInterim(t, h, worker.ID, mark)
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("premature parent mail while a background task holds: %+v", mails)
		}
		if st := h.state(worker.ID); st.BackgroundTasks != 1 || !st.Holding {
			t.Fatalf("interim state = %+v, want one genuine background task holding", st)
		}

		h.holders.out(holder, tasksLine(0))
		wstestutil.Wait(t, "background holding clears without late mail", func() (bool, string) {
			st := h.state(worker.ID)
			return st.BackgroundTasks == 0 && !st.Holding, fmt.Sprintf("st=%+v", st)
		})
		h.quiesce(worker.ID)
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("late mail synthesized when the background hold lifted: %+v", mails)
		}
		if rec := h.record(worker.ID); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != mark {
			t.Fatalf("interim stamp moved after the background hold lifted: %+v", rec)
		}
	})

	t.Run("non_expecting_settles_immediately", func(t *testing.T) {
		h, got, worker, holder, mark := setupPrebindRejoined(t, false)
		emitPrebindFinal(t, h, holder, false)
		waitPrebindTerminal(t, h, got, worker.ID, mark)
	})

	t.Run("bind_nil_settles_immediately", func(t *testing.T) {
		h, got, worker, holder, mark := setupPrebindRejoined(t, true)
		emitPrebindFinal(t, h, holder, false)
		waitPrebindPending(t, h, worker.ID, mark, "prebind done")
		assertPrebindHeld(t, h, got, worker.ID, mark, "prebind done")

		h.runner.BindExecJobs(nil)
		waitPrebindTerminal(t, h, got, worker.ID, mark)
	})
}

// setupPrebindStoppedBoundary completes a turn live on an expecting,
// unbound runner, then quits that runner with the clean completion
// pending. The holder and records survive; a fresh expecting runner
// rejoins and must re-derive the same pending boundary from replay.
func setupPrebindStoppedBoundary(t *testing.T) (*leadHarness, *reports, wsmailbox.Store, State, string, uint64, string) {
	t.Helper()
	store := admissionStore(t)
	h, got := configureHeldWorkerHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.ChildMailStore = func() wsmailbox.Store { return store }
	startPrebindRunner(t, h, true)
	worker, holder := spawnRecoveryWorker(t, h)
	mark := h.record(worker.ID).TurnMark

	h.holders.out(holder, recoveryWorkerReply("original reply")...)
	waitPrebindPending(t, h, worker.ID, mark, "original reply")
	key := h.runner.childSettlementKey(h.record(worker.ID), mark)

	h.runner.Close()
	if rec := h.record(worker.ID); !rec.TurnOpen || rec.TurnMark != mark || rec.Voided != 0 || rec.LastTurn != nil {
		t.Fatalf("records did not survive stop-before-bind intact: %+v", rec)
	}

	h.holders.restart()
	startPrebindRunner(t, h, true)
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, worker.ID, "stopped-boundary replay finished")
	h.quiesce(worker.ID)

	rec := h.record(worker.ID)
	if !rec.TurnOpen || rec.TurnMark != mark {
		t.Fatalf("rejoined record lost the original open turn: %+v", rec)
	}
	if gotKey := h.runner.childSettlementKey(rec, mark); gotKey != key {
		t.Fatalf("admission key moved across rejoin: before=%q after=%q", key, gotKey)
	}
	waitPrebindPending(t, h, worker.ID, mark, "original reply")

	// Repeated reconsideration while unbound must not settle or admit.
	h.runner.ExecJobsChanged()
	h.runner.ExecJobsChanged()
	assertPrebindHeld(t, h, got, worker.ID, mark, "original reply")
	requireAdmission(t, store, key, false)
	return h, got, store, h.state(worker.ID), holder, mark, key
}

// TestExecPrebindStopBeforeBindRecoversRetainedBoundary quits the
// runner with a clean completion deferred, rejoins from the retained
// holder's completed boundary, and binds: zero jobs recover exactly one
// terminal report under the original mark and admission key (witnessed
// at the checkpoint); a surviving real job recovers interim suppression.
func TestExecPrebindStopBeforeBindRecoversRetainedBoundary(t *testing.T) {
	t.Run("zero_exec_recovers_original_report", func(t *testing.T) {
		h, got, store, worker, _, mark, key := setupPrebindStoppedBoundary(t)

		c := h.runner.conv(worker.ID)
		if c == nil {
			t.Fatal("conversation not resident after rejoin")
		}
		var witnessed bool
		var lookupErr error
		c.wmu.Lock()
		c.onPersistRecord = func(next Record) error {
			if next.LastTurn != nil {
				witnessed, lookupErr = store.HasAdmission(key)
			}
			return nil
		}
		c.wmu.Unlock()

		h.runner.BindExecJobs(newFakeExecJobs())
		wstestutil.Wait(t, "recovered boundary settles terminally", func() (bool, string) {
			rec := h.record(worker.ID)
			return !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Mark == mark &&
					rec.LastTurn.Result.Status == TurnDone && rec.Voided == 0,
				fmt.Sprintf("rec=%+v", rec)
		})
		h.quiesce(worker.ID)
		c.wmu.Lock()
		c.onPersistRecord = nil
		c.wmu.Unlock()
		if !witnessed || lookupErr != nil {
			t.Fatalf("admission witness at checkpoint = %v, %v", witnessed, lookupErr)
		}
		requireChildStamp(t, h.record(worker.ID), mark, TurnDone)
		requireAdmission(t, store, key, false) // Finalized after the checkpoint.
		claimChildAdmission(t, store, worker.ID, "original reply")
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("keyed recovery also used the callback mail path: %+v", mails)
		}

		// Repeated reconsideration/replay must not duplicate the report.
		h.runner.BindExecJobs(newFakeExecJobs())
		h.runner.ExecJobsChanged()
		h.quiesce(worker.ID)
		claimChildAdmission(t, store, worker.ID)
		requireChildStamp(t, h.record(worker.ID), mark, TurnDone)
	})

	t.Run("live_exec_recovers_interim", func(t *testing.T) {
		h, got, store, worker, _, mark, key := setupPrebindStoppedBoundary(t)

		jobs := newFakeExecJobs()
		jobs.set(worker.ID, 1)
		h.runner.BindExecJobs(jobs)
		waitPrebindInterim(t, h, worker.ID, mark)
		requireAdmission(t, store, key, false)
		claimChildAdmission(t, store, worker.ID)
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("premature mail for a surviving job after recovery: %+v", mails)
		}

		jobs.set(worker.ID, 0)
		h.runner.ExecJobsChanged()
		wstestutil.Wait(t, "derived holding clears when the job ends", func() (bool, string) {
			st := h.state(worker.ID)
			return !st.Holding && !st.HoldingShell && !st.LiveExec, fmt.Sprintf("st=%+v", st)
		})
		h.quiesce(worker.ID)
		claimChildAdmission(t, store, worker.ID)
		if rec := h.record(worker.ID); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != mark {
			t.Fatalf("recovered interim stamp moved after the hold lifted: %+v", rec)
		}
	})
}

// setupPrebindPending is the shared rejoined-and-pending fixture for the
// ordering cases: a rejoined child's live clean TurnDone is held
// undecided until binding.
func setupPrebindPending(t *testing.T) (*leadHarness, *reports, State, string, uint64) {
	t.Helper()
	h, got, worker, holder, mark := setupPrebindRejoined(t, true)
	emitPrebindFinal(t, h, holder, false)
	waitPrebindPending(t, h, worker.ID, mark, "prebind done")
	return h, got, worker, holder, mark
}

// TestExecPrebindSuccessorAndLaterOutcomesDoNotOvertake queues a
// successor send, an error turn, and a holder exit while the original
// TurnDone is pending. Inbox and events are gated behind the pending
// settlement, so however the loop's select wakes after binding, the
// original mark and reply settle first and later outcomes follow it.
func TestExecPrebindSuccessorAndLaterOutcomesDoNotOvertake(t *testing.T) {
	t.Run("successor_send", func(t *testing.T) {
		h, got, worker, holder, mark := setupPrebindPending(t)

		h.send(worker.ID, "successor work")
		assertPrebindHeld(t, h, got, worker.ID, mark, "prebind done")
		if inputs := h.userInputs(holder); len(inputs) != 1 {
			t.Fatalf("successor input delivered before the held settlement: %q", inputs)
		}

		h.runner.BindExecJobs(newFakeExecJobs())
		waitPrebindFirstMail(t, h, got, worker.ID)

		wstestutil.Wait(t, "successor input delivered after the original settlement", func() (bool, string) {
			inputs := h.userInputs(holder)
			return len(inputs) == 2 && strings.Contains(inputs[1], "successor work"), fmt.Sprintf("inputs=%q", inputs)
		})
		h.quiesce(worker.ID)
		h.holders.out(holder, recoveryWorkerReply("successor done")...)
		wstestutil.Wait(t, "successor turn settles after the original", func() (bool, string) {
			rec := h.record(worker.ID)
			mails := got.lead()
			return len(mails) == 2 && rec.LastTurn != nil && rec.LastTurn.Mark > mark &&
					rec.LastTurn.Result.Status == TurnDone,
				fmt.Sprintf("mails=%+v rec=%+v", mails, rec)
		})
		h.quiesce(worker.ID)
		mails := got.lead()
		requirePrebindMail(t, mails[0], worker.ID, "prebind done")
		requirePrebindMail(t, mails[1], worker.ID, "successor done")
		rec := h.record(worker.ID)
		requireChildStamp(t, rec, rec.LastTurn.Mark, TurnDone)
		if rec.LastTurn.Mark <= mark {
			t.Fatalf("successor mark %d did not follow original mark %d: %+v", rec.LastTurn.Mark, mark, rec)
		}
	})

	t.Run("error_queued_while_pending", func(t *testing.T) {
		h, got, worker, holder, mark := setupPrebindPending(t)

		h.holders.out(holder, stateLine(HarnessRunning),
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom"}`, stateLine(HarnessIdle))
		h.quiesce(worker.ID)
		assertPrebindHeld(t, h, got, worker.ID, mark, "prebind done")

		h.runner.BindExecJobs(newFakeExecJobs())
		waitPrebindFirstMail(t, h, got, worker.ID)

		wstestutil.Wait(t, "queued error settles after the original", func() (bool, string) {
			rec := h.record(worker.ID)
			mails := got.lead()
			return len(mails) == 2 && rec.LastTurn != nil && rec.LastTurn.Mark >= mark &&
					rec.LastTurn.Result.Status == TurnFailed,
				fmt.Sprintf("mails=%+v rec=%+v", mails, rec)
		})
		h.quiesce(worker.ID)
		mails := got.lead()
		requirePrebindMail(t, mails[0], worker.ID, "prebind done")
		requirePrebindMail(t, mails[1], worker.ID, childMailBody(TurnResult{Status: TurnFailed, Error: "boom"}))
		if rec := h.record(worker.ID); rec.LastTurn.Mark < mark {
			t.Fatalf("error mark %d preceded original mark %d: %+v", rec.LastTurn.Mark, mark, rec)
		}
	})

	t.Run("exit_queued_while_pending", func(t *testing.T) {
		h, got, worker, holder, mark := setupPrebindPending(t)

		h.holders.exit(holder, 3)
		h.quiesce(worker.ID)
		assertPrebindHeld(t, h, got, worker.ID, mark, "prebind done")

		h.runner.BindExecJobs(newFakeExecJobs())
		waitPrebindTerminal(t, h, got, worker.ID, mark)

		wstestutil.Wait(t, "queued exit processed after the original settlement", func() (bool, string) {
			st := h.state(worker.ID)
			return !st.Process, fmt.Sprintf("st=%+v", st)
		})
		if mails := got.list(); len(mails) != 1 {
			t.Fatalf("queued exit overtook or duplicated the original report: %+v", mails)
		}
		requireChildStamp(t, h.record(worker.ID), mark, TurnDone)
	})
}
