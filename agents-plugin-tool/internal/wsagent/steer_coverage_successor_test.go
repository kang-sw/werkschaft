package wsagent

import (
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// No new send starts T2. Its own reporting decision depends on whether
// the steer is still pending, but only T1 can answer Wait for send 2.
func TestWorkerSteerCoverageSuccessor(t *testing.T) {
	for _, first := range []struct {
		status, failure, reason, mail string
	}{
		{status: TurnDone},
		{status: TurnFailed, failure: "first failed", mail: "turn failed: first failed\n\nfirst"},
		{status: TurnInterrupted, reason: wslive.TurnAborted, mail: "turn interrupted: turn aborted\n\nfirst"},
	} {
		for _, order := range []string{"during successor", "after successor", "restart during successor"} {
			t.Run(first.status+"/"+order, func(t *testing.T) {
				f := newWorkerSteerFixture(t)
				restart := order == "restart during successor"
				if restart {
					// A held worker journals confirmed steers for reattachment.
					f.c.doT(t, func(failf func(string, ...any)) {
						if err := f.c.update(func(rec *Record) { rec.HolderID = "worker-holder" }); err != nil {
							failf("set up held worker: %v", err)
						}
					})
				}
				text := f.exec("exec_first")
				f.handle(
					Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "first", Final: true}},
					Event{TurnEnd: true, TurnError: first.failure, TurnReason: first.reason},
				)
				var mail []string
				if first.mail != "" {
					mail = append(mail, first.mail)
					requireChildStamp(t, f.record(f.c.id), 1, first.status)
				}
				f.checkIdle(mail...)
				f.handle(Event{TurnStart: true})
				open := f.record(f.c.id)
				if !open.TurnOpen || open.Sends != 2 {
					t.Fatalf("successor open=%v sends=%d, want open at send 2", open.TurnOpen, open.Sends)
				}
				if restart {
					f.restartOpenSuccessor(open)
				}

				if order == "after successor" {
					f.end("second")
					f.checkIdle(mail...)
					f.checkSuccessorWait(TurnRunning, "", 0)
					f.accept(text)
				} else {
					f.checkSuccessorWait(TurnRunning, "", 0)
					f.accept(text)
					f.checkSuccessorProof(first.status, restart, true)
					f.end("second")
					mail = append(mail, "second")
				}
				f.kick()
				f.checkSuccessorProof(first.status, restart, false)
				f.checkIdle(mail...)

				// A genuinely new prompt supersedes the preserved answer.
				f.send("ordinary follow-up")
				if got := f.p.nextSent(t); strings.Count(got, "ordinary follow-up") != 1 || strings.Contains(got, "exec_first") {
					t.Fatalf("follow-up prompt = %q", got)
				}
				f.checkSuccessorWait(TurnRunning, "", 0)
				f.end("third")
				f.checkSuccessorWait(TurnDone, "third", 3)
				requireChildStamp(t, f.record(f.c.id), 3, TurnDone)
				f.checkIdle(append(mail, "third")...)
			})
		}
	}
}

// Close requeues steers on the fake process because it cannot detach.
// Restore the on-disk crash snapshot and let a fresh runner rejoin T2.
func (f *workerSteerFixture) restartOpenSuccessor(open Record) {
	f.t.Helper()
	f.runner.Close()
	if err := writeRecord(f.c.dir, open); err != nil {
		f.t.Fatal(err)
	}
	f.start()
	f.c = f.settledLoop(open.ReplyID)
	f.c.doT(f.t, func(failf func(string, ...any)) {
		p, ok := f.c.proc.(fakeSteerProc)
		if !ok {
			failf("worker failed to reattach: process %T", f.c.proc)
			return
		}
		f.p = p.fakeProc
		f.c.setStatus(func() { f.c.proc = replacingSteerProc{p} })
	})
	f.handle(Event{ReplayDone: true})
}

func (f *workerSteerFixture) checkSuccessorProof(status string, restarted, open bool) {
	f.t.Helper()
	rec := f.record(f.c.id)
	last := rec.LastTurn
	if rec.TurnOpen != open || rec.Sends != 2 || len(rec.Steered) != 0 {
		f.t.Errorf("after receipt: open=%v (want %v) sends=%d pending=%d", rec.TurnOpen, open, rec.Sends, len(rec.Steered))
	}
	if status == TurnDone {
		if rec.Voided != 2 || last != nil && last.Mark < 2 {
			f.t.Errorf("interim coverage with successor open=%v: voided=%d last=%+v", open, rec.Voided, last)
		}
	} else if last == nil || last.Mark != 2 || last.Result.Status != status {
		f.t.Errorf("successor open=%v: last=%+v, want %s at mark 2", open, last, status)
	}
	if !restarted {
		f.checkSuccessorWait(status, "first", 2)
	} else if status != TurnDone {
		// Only terminal status and mark survive restart. The interim
		// checkpoint carries coverage alone and neither stores reply text.
		f.checkSuccessorWait(status, "", 2)
	}
}

// Each probe follows a loop barrier. Wait with zero budget observes the
// published result without giving a later event a chance to repair it.
func (f *workerSteerFixture) checkSuccessorWait(status, reply string, mark uint64) {
	f.t.Helper()
	got, err := f.runner.Wait(context.Background(), f.c.id, 0)
	if err != nil || got.Status != status || got.Message != reply || got.mark != mark {
		f.t.Errorf("Wait = %+v, %v, want %s with %q at mark %d", got, err, status, reply, mark)
	}
}
