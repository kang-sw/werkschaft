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
// expecting hosted exec jobs before Start (inventory deferred until
// BindExecJobs), mirroring leadHarness.start's cleanup registration.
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

// prebindFixture is one held-worker scenario under a retained fake
// holder. store and key are set only by the keyed recovery fixture.
type prebindFixture struct {
	h      *leadHarness
	got    *reports
	store  wsmailbox.Store
	id     string
	holder string
	mark   uint64
	key    string
}

// newPrebindFixture spawns a work turn, quits the runner, and rejoins
// it on a fresh runner (expecting exec jobs if expect, else directly
// constructed non-expecting), verifying open-turn identity survived.
func newPrebindFixture(t *testing.T, expect bool) *prebindFixture {
	t.Helper()
	h, got := configureHeldWorkerHarness(t)
	h.opts.heartbeat = time.Hour // Only a bind wake may settle a held report.
	startPrebindRunner(t, h, false)
	worker, holder := spawnRecoveryWorker(t, h)
	before := h.record(worker.ID)
	f := &prebindFixture{h: h, got: got, id: worker.ID, holder: holder, mark: before.TurnMark}

	h.runner.Close()
	h.holders.restart()
	startPrebindRunner(t, h, expect)
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, f.id, "pre-bind replay finished")
	h.quiesce(f.id)

	after := h.record(f.id)
	if !after.TurnOpen || after.TurnMark != before.TurnMark || after.HolderID != before.HolderID || after.TurnStartSeq != before.TurnStartSeq {
		t.Fatalf("rejoined child lost its open turn identity: before=%+v after=%+v", before, after)
	}
	return f
}

// emitPending writes the turn's live reply and end after replay
// (announcing a genuine background task first if bg) and waits until
// the clean TurnDone is actor-held pending binding.
func (f *prebindFixture) emitPending(t *testing.T, bg bool, reply string) {
	t.Helper()
	lines := []string{}
	if bg {
		lines = append(lines, tasksLine(1))
	}
	f.h.holders.out(f.holder, append(lines, recoveryWorkerReply(reply)...)...)
	f.waitPending(t, reply)
}

// pending reads the actor-held settlement through the loop.
func (f *prebindFixture) pending() (held, await bool, mark uint64, status, reply string) {
	c := f.h.runner.conv(f.id)
	if c == nil {
		return false, false, 0, "", ""
	}
	c.do(func() {
		reply = c.reply
		if c.pendingSettlement != nil {
			held, await = true, c.pendingSettlement.awaitExec
			mark, status = c.pendingSettlement.mark, c.pendingSettlement.status
		}
	})
	return held, await, mark, status, reply
}

// waitPending waits through the actor loop for the held settlement,
// then runs the requireHeld barrier once it is established.
func (f *prebindFixture) waitPending(t *testing.T, reply string) {
	t.Helper()
	wstestutil.Wait(t, "clean TurnDone held pending exec binding", func() (bool, string) {
		held, await, pendMark, status, heldReply := f.pending()
		rec := f.h.record(f.id)
		return held && await && pendMark == f.mark && status == TurnDone && heldReply == reply &&
				rec.TurnOpen && rec.TurnMark == f.mark && rec.Voided == 0 && rec.LastTurn == nil,
			fmt.Sprintf("held=%v await=%v mark=%d status=%s reply=%q rec=%+v", held, await, pendMark, status, heldReply, rec)
	})
	f.h.quiesce(f.id)
	f.requireHeld(t, reply)
}

// requireHeld is the causal-barrier check that a deferred TurnDone
// published nothing: actor-held, Wait still running, record open and
// unvoided, and no parent mail.
func (f *prebindFixture) requireHeld(t *testing.T, reply string) {
	t.Helper()
	held, await, pendMark, status, heldReply := f.pending()
	if !held || !await || pendMark != f.mark || status != TurnDone || heldReply != reply {
		t.Fatalf("pre-bind actor hold = held=%v await=%v mark=%d status=%s reply=%q, want mark %d done %q", held, await, pendMark, status, heldReply, f.mark, reply)
	}
	if res, err := f.h.runner.Wait(context.Background(), f.id, 0); err != nil || res.Status != TurnRunning {
		t.Fatalf("pre-bind Wait = %+v, %v, want running", res, err)
	}
	if rec := f.h.record(f.id); !rec.TurnOpen || rec.TurnMark != f.mark || rec.Voided != 0 || rec.LastTurn != nil {
		t.Fatalf("pre-bind record settled against the sentinel: %+v", rec)
	}
	if mails := f.got.list(); len(mails) != 0 {
		t.Fatalf("pre-bind mail published: %+v", mails)
	}
}

func (f *prebindFixture) waitTerminal(t *testing.T) {
	t.Helper()
	wstestutil.Wait(t, "binding settles the held report terminally", func() (bool, string) {
		rec := f.h.record(f.id)
		return len(f.got.lead()) == 1 && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Mark == f.mark &&
				rec.LastTurn.Result.Status == TurnDone && rec.Voided == 0,
			fmt.Sprintf("mails=%+v rec=%+v", f.got.lead(), rec)
	})
	f.h.quiesce(f.id)
	assertSettledOpenTurnChild(t, f.h, f.got, f.id, TurnDone, "prebind done", "")
	if rec := f.h.record(f.id); rec.TurnMark != f.mark || rec.Voided == f.mark {
		t.Fatalf("terminal stamp moved or voided its own mark: %+v", rec)
	}
}

func (f *prebindFixture) waitInterim(t *testing.T) {
	t.Helper()
	wstestutil.Wait(t, "held report settles interim against the real hold", func() (bool, string) {
		rec, st := f.h.record(f.id), f.h.state(f.id)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Voided == f.mark && st.Holding,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	f.h.quiesce(f.id)
}

func (f *prebindFixture) requireInterimStamp(t *testing.T) {
	t.Helper()
	if rec := f.h.record(f.id); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != f.mark {
		t.Fatalf("interim stamp = %+v, want voided at mark %d", rec, f.mark)
	}
}

// liftLiveExec ends the fixture's live exec job and waits, causally,
// for derived holding to clear.
func (f *prebindFixture) liftLiveExec(t *testing.T, jobs *fakeExecJobs) {
	t.Helper()
	jobs.set(f.id, 0)
	f.h.runner.ExecJobsChanged()
	wstestutil.Wait(t, "derived holding clears when the job ends", func() (bool, string) {
		st := f.h.state(f.id)
		return !st.Holding && !st.HoldingShell && !st.LiveExec, fmt.Sprintf("st=%+v", st)
	})
	f.h.quiesce(f.id)
}

// waitFirstMail waits until the original report is the first mail out.
// A queued successor or error may settle immediately behind it, so it
// asserts presence and order, not a transient stamp.
func (f *prebindFixture) waitFirstMail(t *testing.T) {
	t.Helper()
	wstestutil.Wait(t, "original report settles first", func() (bool, string) {
		mails := f.got.lead()
		if len(mails) == 0 {
			return false, "no mail yet"
		}
		return mails[0].env.Content == "prebind done" && mails[0].env.ReplyTo == wsmailbox.ReplyIDPrefix+f.id,
			fmt.Sprintf("mails=%+v", mails)
	})
	f.h.quiesce(f.id)
}

func requirePrebindMail(t *testing.T, mail capturedChildMail, id, content string) {
	t.Helper()
	if mail.recipient != leadParent.ReplyID || mail.env.From != "" || mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || mail.env.Content != content {
		t.Fatalf("child mail = %+v, want original report %q to the lead parent", mail, content)
	}
}

// A rejoined child's clean TurnDone arriving while exec inventory is
// deferred must settle at bind against the real counts and genuine
// holding (zero terminal, live/bg interim); non-expecting and
// BindExecJobs(nil) runners settle immediately.
func TestExecPrebindRejoinedTurnDoneDeferredUntilBind(t *testing.T) {
	t.Run("zero_exec_terminal", func(t *testing.T) {
		f := newPrebindFixture(t, true)
		f.emitPending(t, false, "prebind done")
		f.h.runner.ExecJobsChanged() // Must not settle against the sentinel.
		f.requireHeld(t, "prebind done")

		f.h.runner.BindExecJobs(newFakeExecJobs())
		f.waitTerminal(t)
		f.h.runner.ExecJobsChanged()
		f.h.quiesce(f.id)
		if mails := f.got.list(); len(mails) != 1 {
			t.Fatalf("reconsideration after terminal settlement duplicated mail: %+v", mails)
		}
	})

	t.Run("live_exec_interim_then_lift_no_late_mail", func(t *testing.T) {
		f := newPrebindFixture(t, true)
		f.emitPending(t, false, "prebind done")

		jobs := newFakeExecJobs()
		jobs.set(f.id, 1)
		f.h.runner.BindExecJobs(jobs)
		f.waitInterim(t)
		if mails := f.got.list(); len(mails) != 0 {
			t.Fatalf("premature parent mail for a real surviving job: %+v", mails)
		}
		if st := f.h.state(f.id); !st.HoldingShell || !st.LiveExec {
			t.Fatalf("interim state = %+v, want shell holding for the live job", st)
		}
		f.liftLiveExec(t, jobs)
		if mails := f.got.list(); len(mails) != 0 {
			t.Fatalf("late mail synthesized when the hold lifted: %+v", mails)
		}
		f.requireInterimStamp(t)
	})

	t.Run("genuine_bg_task_interim", func(t *testing.T) {
		f := newPrebindFixture(t, true)
		f.emitPending(t, true, "prebind done")

		f.h.runner.BindExecJobs(newFakeExecJobs())
		f.waitInterim(t)
		if mails := f.got.list(); len(mails) != 0 {
			t.Fatalf("premature parent mail while a background task holds: %+v", mails)
		}
		if st := f.h.state(f.id); st.BackgroundTasks != 1 || !st.Holding {
			t.Fatalf("interim state = %+v, want one genuine background task holding", st)
		}
		// Lifting a genuine hold and grace clearing are pinned by the
		// dedicated worker background-state tests.
	})

	t.Run("non_expecting_settles_immediately", func(t *testing.T) {
		f := newPrebindFixture(t, false)
		f.h.holders.out(f.holder, recoveryWorkerReply("prebind done")...)
		f.waitTerminal(t)
	})

	t.Run("bind_nil_settles_immediately", func(t *testing.T) {
		f := newPrebindFixture(t, true)
		f.emitPending(t, false, "prebind done")
		f.h.runner.BindExecJobs(nil)
		f.waitTerminal(t)
	})
}

// setupStoppedBoundary completes a turn live on an expecting, unbound
// runner, quits it with the completion pending, and rejoins a fresh
// expecting runner from the retained holder's boundary under the same
// admission key.
func setupStoppedBoundary(t *testing.T) *prebindFixture {
	t.Helper()
	h, got := configureHeldWorkerHarness(t)
	h.opts.heartbeat = time.Hour
	store := admissionStore(t)
	h.opts.ChildMailStore = func() wsmailbox.Store { return store }
	startPrebindRunner(t, h, true)
	worker, holder := spawnRecoveryWorker(t, h)
	f := &prebindFixture{h: h, got: got, store: store, id: worker.ID, holder: holder, mark: h.record(worker.ID).TurnMark}

	h.holders.out(holder, recoveryWorkerReply("original reply")...)
	f.waitPending(t, "original reply")
	f.key = h.runner.childSettlementKey(h.record(f.id), f.mark)

	h.runner.Close()
	if rec := h.record(f.id); !rec.TurnOpen || rec.TurnMark != f.mark || rec.Voided != 0 || rec.LastTurn != nil {
		t.Fatalf("records did not survive stop-before-bind intact: %+v", rec)
	}
	h.holders.restart()
	startPrebindRunner(t, h, true)
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, f.id, "stopped-boundary replay finished")
	h.quiesce(f.id)

	rec := h.record(f.id)
	if !rec.TurnOpen || rec.TurnMark != f.mark || h.runner.childSettlementKey(rec, f.mark) != f.key {
		t.Fatalf("rejoin lost the original open turn or admission key: %+v key=%q", rec, f.key)
	}
	f.waitPending(t, "original reply")
	h.runner.ExecJobsChanged()
	h.runner.ExecJobsChanged()
	f.requireHeld(t, "original reply") // Reconsideration while unbound settles nothing.
	requireAdmission(t, store, f.key, false)
	return f
}

// Stop-before-bind: zero jobs recover exactly one terminal report
// under the original mark/key (witnessed at the first checkpoint) and
// survive a repeated retained-holder replay; a surviving job recovers
// interim suppression.
func TestExecPrebindStopBeforeBindRecoversRetainedBoundary(t *testing.T) {
	t.Run("zero_exec_recovers_original_report", func(t *testing.T) {
		f := setupStoppedBoundary(t)
		c := f.h.runner.conv(f.id)
		if c == nil {
			t.Fatal("conversation not resident after rejoin")
		}
		// Witness only the first checkpoint carrying the stamp; later
		// writes after finalization must not overwrite it.
		var witnessed, recorded bool
		var lookupErr error
		c.wmu.Lock()
		c.onPersistRecord = func(next Record) error {
			if next.LastTurn != nil && !recorded {
				recorded = true
				witnessed, lookupErr = f.store.HasAdmission(f.key)
			}
			return nil
		}
		c.wmu.Unlock()

		f.h.runner.BindExecJobs(newFakeExecJobs())
		wstestutil.Wait(t, "recovered boundary settles terminally", func() (bool, string) {
			rec := f.h.record(f.id)
			return !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Mark == f.mark &&
					rec.LastTurn.Result.Status == TurnDone && rec.Voided == 0,
				fmt.Sprintf("rec=%+v", rec)
		})
		f.h.quiesce(f.id)
		f.h.runner.BindExecJobs(newFakeExecJobs()) // Repeated reconsideration: no duplicate.
		f.h.runner.ExecJobsChanged()
		f.h.quiesce(f.id)
		c.wmu.Lock()
		c.onPersistRecord = nil
		c.wmu.Unlock()
		if !recorded || !witnessed || lookupErr != nil {
			t.Fatalf("first-checkpoint admission witness = recorded=%v witnessed=%v err=%v", recorded, witnessed, lookupErr)
		}
		requireChildStamp(t, f.h.record(f.id), f.mark, TurnDone)
		requireAdmission(t, f.store, f.key, false) // Finalized after the checkpoint.
		claimChildAdmission(t, f.store, f.id, "original reply")
		if mails := f.got.list(); len(mails) != 0 {
			t.Fatalf("keyed recovery also used the callback mail path: %+v", mails)
		}

		// Actual repeated replay: retain the finished holder across a
		// runner quit and reconstruct an expecting runner from it.
		detachFinishedAtShutdown(f.h)
		f.h.runner.Close()
		if rec := f.h.record(f.id); rec.HolderID == "" {
			t.Fatalf("finished holder was not retained for replay: %+v", rec)
		}
		f.h.holders.restart()
		startPrebindRunner(t, f.h, true)
		wstestutil.WaitSignal(t, "holder scan", f.h.runner.rejoined)
		waitRejoinedReplayFinished(t, f.h, f.id, "repeated replay finished")
		f.h.quiesce(f.id)

		rec := f.h.record(f.id)
		if rec.TurnOpen || rec.TurnMark != f.mark || rec.Voided != 0 {
			t.Fatalf("repeated replay reopened, lost, or voided the settled turn: %+v", rec)
		}
		requireChildStamp(t, rec, f.mark, TurnDone)
		claimChildAdmission(t, f.store, f.id) // No duplicate report from replay.
		f.h.runner.BindExecJobs(newFakeExecJobs())
		f.h.runner.ExecJobsChanged()
		f.h.quiesce(f.id)
		claimChildAdmission(t, f.store, f.id)
		requireChildStamp(t, f.h.record(f.id), f.mark, TurnDone)
	})

	t.Run("live_exec_recovers_interim", func(t *testing.T) {
		f := setupStoppedBoundary(t)
		jobs := newFakeExecJobs()
		jobs.set(f.id, 1)
		f.h.runner.BindExecJobs(jobs)
		f.waitInterim(t)
		requireAdmission(t, f.store, f.key, false)
		claimChildAdmission(t, f.store, f.id)
		if mails := f.got.list(); len(mails) != 0 {
			t.Fatalf("premature mail for a surviving job after recovery: %+v", mails)
		}
		f.liftLiveExec(t, jobs)
		claimChildAdmission(t, f.store, f.id)
		f.requireInterimStamp(t)
	})
}

// A successor send, an error turn, and a holder exit queued while the
// TurnDone is pending (inbox/events gated) must not overtake it:
// however the loop's select wakes after binding, the original
// mark/reply settle first and later outcomes follow.
func TestExecPrebindSuccessorAndLaterOutcomesDoNotOvertake(t *testing.T) {
	t.Run("successor_send", func(t *testing.T) {
		f := newPrebindFixture(t, true)
		f.emitPending(t, false, "prebind done")

		f.h.send(f.id, "successor work")
		f.requireHeld(t, "prebind done")
		if inputs := f.h.userInputs(f.holder); len(inputs) != 1 {
			t.Fatalf("successor input delivered before the held settlement: %q", inputs)
		}
		f.h.runner.BindExecJobs(newFakeExecJobs())
		f.waitFirstMail(t)

		wstestutil.Wait(t, "successor input delivered after the original settlement", func() (bool, string) {
			inputs := f.h.userInputs(f.holder)
			return len(inputs) == 2 && strings.Contains(inputs[1], "successor work"), fmt.Sprintf("inputs=%q", inputs)
		})
		f.h.quiesce(f.id)
		f.h.holders.out(f.holder, recoveryWorkerReply("successor done")...)
		wstestutil.Wait(t, "successor turn settles after the original", func() (bool, string) {
			rec := f.h.record(f.id)
			return len(f.got.lead()) == 2 && rec.LastTurn != nil && rec.LastTurn.Mark == f.mark+1 &&
					rec.LastTurn.Result.Status == TurnDone,
				fmt.Sprintf("mails=%+v rec=%+v", f.got.lead(), rec)
		})
		f.h.quiesce(f.id)
		mails := f.got.lead()
		requirePrebindMail(t, mails[0], f.id, "prebind done")
		requirePrebindMail(t, mails[1], f.id, "successor done")
		requireChildStamp(t, f.h.record(f.id), f.mark+1, TurnDone)
	})

	t.Run("error_queued_while_pending", func(t *testing.T) {
		f := newPrebindFixture(t, true)
		f.emitPending(t, false, "prebind done")

		f.h.holders.out(f.holder, stateLine(HarnessRunning),
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom"}`, stateLine(HarnessIdle))
		f.h.quiesce(f.id)
		f.requireHeld(t, "prebind done")

		f.h.runner.BindExecJobs(newFakeExecJobs())
		f.waitFirstMail(t)
		wstestutil.Wait(t, "queued error settles after the original", func() (bool, string) {
			rec := f.h.record(f.id)
			return len(f.got.lead()) == 2 && rec.LastTurn != nil && rec.LastTurn.Mark == f.mark &&
					rec.LastTurn.Result.Status == TurnFailed,
				fmt.Sprintf("mails=%+v rec=%+v", f.got.lead(), rec)
		})
		f.h.quiesce(f.id)
		mails := f.got.lead()
		requirePrebindMail(t, mails[0], f.id, "prebind done")
		requirePrebindMail(t, mails[1], f.id, childMailBody(TurnResult{Status: TurnFailed, Error: "boom"}))
		requireChildStamp(t, f.h.record(f.id), f.mark, TurnFailed)
	})

	t.Run("exit_queued_while_pending", func(t *testing.T) {
		f := newPrebindFixture(t, true)
		f.emitPending(t, false, "prebind done")

		f.h.holders.exit(f.holder, 3)
		f.h.quiesce(f.id)
		f.requireHeld(t, "prebind done")

		f.h.runner.BindExecJobs(newFakeExecJobs())
		f.waitTerminal(t)
		wstestutil.Wait(t, "queued exit processed after the original settlement", func() (bool, string) {
			st := f.h.state(f.id)
			return !st.Process, fmt.Sprintf("st=%+v", st)
		})
		if mails := f.got.list(); len(mails) != 1 {
			t.Fatalf("queued exit overtook or duplicated the original report: %+v", mails)
		}
		requireChildStamp(t, f.h.record(f.id), f.mark, TurnDone)
	})
}
