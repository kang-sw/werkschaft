package wsagent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type workerSteerFixture struct {
	*harness
	c      *conv
	p      *fakeProc
	got    *reports
	parent string
}

func newWorkerSteerFixture(t *testing.T) *workerSteerFixture {
	t.Helper()
	h, got := childHarness(t)
	// Drive retries explicitly, including the first heartbeat after a failed write.
	h.runner.Close()
	h.config.heartbeat = time.Hour
	h.start()
	w, _, _, child, p := workerWithChild(t, h)
	c := h.settledLoop(child.ID)
	c.do(func() { c.setStatus(func() { c.proc = replacingSteerProc{fakeSteerProc{p}} }) })
	return &workerSteerFixture{h, c, p, got, w.ID}
}

func (f *workerSteerFixture) send(text string) {
	f.t.Helper()
	if _, err := f.runner.Send(f.c.id, text); err != nil {
		f.t.Fatal(err)
	}
	f.settledLoop(f.c.id)
}

// The loop services a signalled inbox before its next request. Read the
// actual transport text after that barrier for matching the harness echo.
func (f *workerSteerFixture) exec(job string) string {
	f.t.Helper()
	before, _ := f.p.steered()
	out, err := f.runner.AdmitCompletion(f.c.id, f.c.record().OpenGen, "exec:"+job+":exit", sampleExecNotice(job, "echo ok", "ok"))
	if err != nil || out != CompletionAccepted {
		f.t.Fatalf("AdmitCompletion = %v, %v", out, err)
	}
	f.settledLoop(f.c.id)
	after, _ := f.p.steered()
	if len(after) != len(before)+1 || !strings.Contains(after[len(before)], job) {
		f.t.Fatalf("expected one new steer for %s, got %q", job, after)
	}
	return after[len(before)]
}

func (f *workerSteerFixture) handle(events ...Event) {
	f.t.Helper()
	if !f.c.do(func() {
		for _, ev := range events {
			f.c.handle(ev)
		}
	}) {
		f.t.Fatal("worker loop stopped")
	}
}

func (f *workerSteerFixture) end(reply string) {
	f.t.Helper()
	f.handle(Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: reply, Final: true}}, Event{TurnEnd: true})
}

func (f *workerSteerFixture) kick() {
	f.t.Helper()
	f.runner.InboxChanged(f.c.id)
	f.settledLoop(f.c.id)
}

func (f *workerSteerFixture) accept(text string) {
	f.t.Helper()
	f.handle(Event{SteerAnswer: &SteerAnswer{Text: text}}, Event{UserTaken: text})
}

func (f *workerSteerFixture) heldName(want string) string {
	f.t.Helper()
	held, err := wsinbox.Held(f.c.inbox)
	if err != nil || len(held) != 1 || !strings.Contains(held[0].Entry.Text(), want) {
		f.t.Fatalf("held send = %+v, %v", held, err)
	}
	return held[0].Name
}

// Each probe follows a loop barrier. A zero budget checks exactly the
// currently published result, including when the next turn already started.
func (f *workerSteerFixture) pending(n, mark uint64) <-chan struct{} {
	f.t.Helper()
	f.c.mu.Lock()
	last, next := f.c.settled, f.c.settleC
	f.c.mu.Unlock()
	if last.n != n || last.mark != mark {
		f.t.Fatalf("settled = %+v, want turn %d at %d", last, n, mark)
	}
	if got, err := f.runner.Wait(context.Background(), f.c.id, 0); err != nil || got.Status != TurnRunning {
		f.t.Fatalf("Wait for outstanding send = %+v, %v", got, err)
	}
	return next
}

func (f *workerSteerFixture) done(n, mark uint64, reply string) {
	f.t.Helper()
	got, err := f.runner.Wait(context.Background(), f.c.id, 0)
	if err != nil || got.Status != TurnDone || got.n != n || got.mark != mark || got.Message != reply {
		f.t.Fatalf("Wait = %+v, %v, want turn %d at %d with %q", got, err, n, mark, reply)
	}
}

func (f *workerSteerFixture) checkIdle(replies ...string) {
	f.t.Helper()
	f.kick()
	requireNoProcSend(f.t, f.harness, f.c.id, f.p, "idle kick")
	mail := f.got.forRecipient(f.parent)
	if len(mail) != len(replies) {
		f.t.Fatalf("parent mail = %+v, want %q", mail, replies)
	}
	for i, reply := range replies {
		if mail[i].env.Content != reply || mail[i].env.ReplyTo != wsmailbox.ReplyIDPrefix+f.c.id {
			f.t.Fatalf("parent mail[%d] = %+v, want reply %q", i, mail[i], reply)
		}
	}
}

func TestWorkerSteerCoverageLateAcceptance(t *testing.T) {
	f := newWorkerSteerFixture(t)
	for i, job := range []string{"exec_first", "exec_second"} {
		n, base := uint64(i+1), uint64(2*i+1)
		if i != 0 {
			f.send("follow up")
			if got := f.p.nextSent(t); !strings.Contains(got, "follow up") {
				t.Fatalf("successor prompt = %q", got)
			}
		}
		text := f.exec(job)
		f.end(job)
		f.pending(n, base)
		f.handle(Event{SteerAnswer: &SteerAnswer{}})
		f.checkIdle()
		signal := f.pending(n, base)
		rec := f.record(f.c.id)
		if rec.TurnOpen || rec.LastTurn != nil || rec.Voided != base || rec.Sends != base+1 {
			t.Fatalf("before receipt: open=%v last=%+v voided=%d sends=%d", rec.TurnOpen, rec.LastTurn, rec.Voided, rec.Sends)
		}
		f.handle(Event{UserTaken: text})
		f.done(n, base+1, job)
		wstestutil.WaitSignal(t, "late proof wakes Wait", signal)
		f.checkIdle()
		requireInterimCheckpoint(t, f.record(f.c.id))
	}
}

func TestWorkerSteerCoverageHeldInput(t *testing.T) {
	f := newWorkerSteerFixture(t)
	f.send("ordinary request")
	f.accept(f.exec("exec_overtaking"))
	f.heldName("ordinary request")
	f.end("first")
	f.pending(1, 1)
	if got := f.p.nextSent(t); strings.Count(got, "ordinary request") != 1 || strings.Contains(got, "exec_overtaking") {
		t.Fatalf("successor prompt = %q", got)
	}
	f.end("second")
	f.done(2, 3, "second")
	f.checkIdle("first", "second")
}

func TestWorkerSteerCoveragePromotedAfterOvertake(t *testing.T) {
	f := newWorkerSteerFixture(t)
	f.send("promote me")
	f.accept(f.exec("exec_overtaking"))
	if _, err := wsinbox.Steer(f.c.inbox, f.heldName("promote me")); err != nil {
		t.Fatal(err)
	}
	f.kick()
	steers, _ := f.p.steered()
	if len(steers) != 2 || !strings.Contains(steers[1], "promote me") || strings.Contains(steers[1], "exec_overtaking") {
		t.Fatalf("steers = %q", steers)
	}
	f.accept(steers[1])
	f.end("both")
	f.done(1, 3, "both")
	requireChildStamp(t, f.record(f.c.id), 3, TurnDone)
	f.checkIdle("both")
}

func TestWorkerSteerCoverageCancelledBeforeDrain(t *testing.T) {
	f := newWorkerSteerFixture(t)
	f.send("cancel this")
	if _, err := wsinbox.Cancel(f.c.inbox, f.heldName("cancel this")); err != nil {
		t.Fatal(err)
	}
	f.kick()
	f.accept(f.exec("exec_after_cancel"))
	f.end("first")
	f.kick()

	if got, err := f.runner.Wait(context.Background(), f.c.id, 0); err != nil || got.Status != TurnRunning {
		t.Errorf("Wait answered a cancelled send = %+v, %v", got, err)
	}
	mail := f.got.forRecipient(f.parent)
	if len(mail) != 2 || mail[0].env.Content != "first" || mail[1].env.Label != wsmailbox.SystemLabel ||
		!strings.Contains(mail[1].env.Content, "exited before normal settlement (cancelled)") {
		t.Errorf("expected result and cancellation notice, got %+v", mail)
	}
	requireChildStamp(t, f.record(f.c.id), 1, TurnDone)
}

func TestWorkerSteerCoverageLateRefusal(t *testing.T) {
	for _, order := range []string{"single", "later taken first", "earlier refused first"} {
		t.Run(order, func(t *testing.T) {
			f := newWorkerSteerFixture(t)
			first := f.exec("exec_refused")
			mark := uint64(2)
			var later string
			if order != "single" {
				later = f.exec("exec_taken")
				mark++
			}
			f.end("first")
			f.pending(1, 1)
			if order == "later taken first" {
				f.accept(later)
				f.pending(1, 1)
			}
			f.handle(Event{SteerAnswer: &SteerAnswer{Text: first, Refusal: "busy"}})
			if order == "earlier refused first" {
				f.pending(1, 1)
				f.accept(later)
			}
			got := f.p.nextSent(t)
			if strings.Count(got, "command: echo ok") != 1 || !strings.Contains(got, "exec_refused") || strings.Contains(got, "exec_taken") {
				t.Fatalf("requeued prompt = %q", got)
			}
			f.settledLoop(f.c.id)
			f.pending(1, 1)
			f.end("retried")
			f.done(2, mark, "retried")
			f.checkIdle("retried")
		})
	}
}

func TestWorkerSteerCoverageStdin(t *testing.T) {
	f := newWorkerSteerFixture(t)
	// Expose Steer but no ClearSteered. The write is the only receipt.
	f.c.do(func() {
		f.c.setStatus(func() {
			f.c.proc = struct {
				Process
				steerer
			}{f.p, fakeSteerProc{f.p}}
		})
	})
	f.exec("exec_stdin")
	rec := f.record(f.c.id)
	if !rec.TurnOpen || rec.TurnMark != 2 || len(rec.Steered) != 0 {
		t.Fatalf("after write: open=%v mark=%d steered=%+v", rec.TurnOpen, rec.TurnMark, rec.Steered)
	}
	f.end("written")
	f.done(1, 2, "written")
	f.checkIdle("written")
}

func TestWorkerSteerCoverageReplay(t *testing.T) {
	f := newWorkerSteerFixture(t)
	text := f.exec("exec_replayed")
	// Reattach holds the boundary until the replay tail has supplied the
	// missing receipt. Seq puts the replay after the original prompt.
	f.c.do(func() { f.c.replaying = true })
	f.handle(
		Event{Replay: true, Seq: 1, Live: &wslive.Event{Kind: wslive.KindReply, Text: "replayed", Final: true}},
		Event{Replay: true, Seq: 2, TurnEnd: true},
		Event{Replay: true, Seq: 3, SteerAnswer: &SteerAnswer{}},
		Event{Replay: true, Seq: 4, UserTaken: text},
	)
	f.pending(0, 0)
	if rec := f.record(f.c.id); !rec.TurnOpen || rec.TurnMark != 2 || rec.LastTurn != nil {
		t.Fatalf("before replay completion: open=%v mark=%d last=%+v", rec.TurnOpen, rec.TurnMark, rec.LastTurn)
	}
	f.handle(Event{ReplayDone: true})
	f.done(1, 2, "replayed")
	requireChildStamp(t, f.record(f.c.id), 2, TurnDone)
	f.checkIdle("replayed")
}

// Refuse only the selected interim checkpoint. Preserve inbox, steer
// and open-turn writes so a failed checkpoint cannot hide lost work.
func (f *workerSteerFixture) rejectInterim(mark uint64) func() {
	f.c.wmu.Lock()
	f.c.onPersistRecord = func(rec Record) error {
		if !rec.TurnOpen && rec.Voided == mark {
			return errChildCheckpoint
		}
		return nil
	}
	f.c.wmu.Unlock()
	return func() {
		f.c.wmu.Lock()
		f.c.onPersistRecord = nil
		f.c.wmu.Unlock()
		f.c.do(f.c.heartbeat)
	}
}

func TestWorkerSteerCoverageSettlementRetry(t *testing.T) {
	f := newWorkerSteerFixture(t)
	text := f.exec("exec_pending")
	retry := f.rejectInterim(1)
	f.end("interim")
	f.pending(0, 0)
	// The loop gates its event channel during retry. Inject the late
	// receipt on the loop to exercise reconciliation at this boundary.
	f.accept(text)
	f.send("successor")
	f.c.doT(t, func(failf func(string, ...any)) {
		s := f.c.pendingSettlement
		if s == nil || s.decision != settlementInterim || s.status != TurnDone || s.mark != 1 {
			failf("changed retry boundary: %+v", s)
		}
	})
	f.pending(0, 0)
	requireNoProcSend(t, f.harness, f.c.id, f.p, "failed checkpoint")
	retry()
	if got := f.p.nextSent(t); strings.Count(got, "successor") != 1 || strings.Contains(got, "exec_pending") {
		t.Fatalf("successor prompt = %q", got)
	}
	f.settledLoop(f.c.id)
	f.pending(1, 2)
	if rec := f.record(f.c.id); !rec.TurnOpen || rec.Voided != 2 || rec.LastTurn != nil || rec.Sends != 3 {
		t.Fatalf("after retry: open=%v voided=%d last=%+v sends=%d", rec.TurnOpen, rec.Voided, rec.LastTurn, rec.Sends)
	}
	f.end("second")
	f.done(2, 3, "second")
	f.checkIdle("second")
}

func TestWorkerSteerCoverageLateProofRetry(t *testing.T) {
	f := newWorkerSteerFixture(t)
	text := f.exec("exec_late")
	f.end("first")
	signal := f.pending(1, 1)
	retry := f.rejectInterim(2)
	f.accept(text)
	f.kick()
	if f.pending(1, 1) != signal {
		t.Fatal("failed late proof woke waiters")
	}
	if rec := f.record(f.c.id); rec.Voided != 1 || rec.TurnOpen || rec.LastTurn != nil {
		t.Fatalf("failed proof: voided=%d open=%v last=%+v", rec.Voided, rec.TurnOpen, rec.LastTurn)
	}
	retry()
	f.done(1, 2, "first")
	wstestutil.WaitSignal(t, "retried proof wakes Wait", signal)
	requireInterimCheckpoint(t, f.record(f.c.id))
	f.checkIdle()
}
