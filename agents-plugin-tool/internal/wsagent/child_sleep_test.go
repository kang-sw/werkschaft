package wsagent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A finished spawned child does not close: it stays open after its report
// reached its parent, its process ends on its idle timer (sleep), and the
// next message starts it again on the same id (agent_tools.go).

// shortIdle gives the builtin profiles named a one-second idle timeout
// through the working root's project config, keeping what that file
// already holds.
func (h *harness) shortIdle(names ...string) {
	h.t.Helper()
	path := filepath.Join(h.root, ".ws-workflow", "config.json")
	var file struct {
		Overrides map[string]json.RawMessage `json:"structured_overrides"`
	}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &file); err != nil {
			h.t.Fatal(err)
		}
	}
	values := map[string]string{}
	for k, v := range file.Overrides {
		values[k] = string(v)
	}
	builtins := BuiltinProfiles()
	for _, name := range names {
		var p Profile
		if err := json.Unmarshal(builtins[ProfilePrefix+name], &p); err != nil {
			h.t.Fatalf("builtin profile %s: %v", name, err)
		}
		secs := 1
		p.IdleTimeoutSeconds = &secs
		raw, err := json.Marshal(p)
		if err != nil {
			h.t.Fatal(err)
		}
		values[ProfilePrefix+name] = string(raw)
	}
	writeStructured(h.t, path, values)
}

// finishableWorker spawns a lead's Pi worker with a session file a Send
// can resume it on, and returns it with its process, first turn sent.
func finishableWorker(t *testing.T, h *harness) (State, *fakeProc) {
	t.Helper()
	n := h.backend.startCount()
	w := h.spawnWorker("medium")
	p := h.backend.waitProc(t, n)
	p.nextSent(t)
	return w, p
}

// stillOpen fails when id closed after its loop drains pending work.
func stillOpen(t *testing.T, h *harness, id, why string) {
	t.Helper()
	if c := h.runner.conv(id); c != nil {
		c.do(func() {})
	}
	if h.state(id).Status == StatusClosed {
		t.Fatalf("%s: %s closed", why, id)
	}
}

// eventuallyAsleep waits for id's process to end with id still open and
// waiting (SessionChildWaiting).
func eventuallyAsleep(t *testing.T, h *harness, id string) {
	t.Helper()
	wstestutil.Wait(t, id+" asleep", func() (bool, string) {
		st := h.state(id)
		return !st.Process && st.Status == StatusIdle && st.Lifecycle == wsdashboard.SessionChildWaiting,
			fmt.Sprintf("process=%v status=%s lifecycle=%s", st.Process, st.Status, st.Lifecycle)
	})
}

func TestFinishedWorkerSleepsAfterItsReportAndSendWakesIt(t *testing.T) {
	h, got := childHarness(t)
	h.shortIdle(AgentWorkerProfile(BackendClaude))
	w, p := finishableWorker(t, h)
	entered := make(chan struct{})
	var once sync.Once
	waitChecked = func() {
		once.Do(func() { close(entered) })
	}
	t.Cleanup(func() { waitChecked = nil })
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	waited := make(chan TurnResult, 1)
	go func() {
		res, _ := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t)))
		waited <- res
	}()
	wstestutil.WaitSignal(t, "Wait entered blocking check", entered)
	p.reply("result")
	if res := waitTurnResult(t, waited, "a wait made before the finish"); res.Status != TurnDone || res.Message != "result" {
		t.Fatalf("a wait made before the finish = %+v", res)
	}
	wstestutil.Wait(t, "the lead's child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	stillOpen(t, h, w.ID, "a finished worker whose child mail reached its parent")
	// The idle timer ends the process; the conversation stays open.
	wstestutil.Wait(t, "the idle process to stop", func() (bool, string) {
		closed := p.isClosed()
		return closed, fmt.Sprintf("closed=%v", closed)
	})
	eventuallyAsleep(t, h, w.ID)
	if rec := h.record(w.ID); rec.ClosedAt != "" || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("the sleeping worker's record = %+v", rec)
	}
	if reps := got.lead(); len(reps) != 1 || reps[0].recipient != leadParent.ReplyID || reps[0].env.From != "" || reps[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || reps[0].env.Content != "result" {
		t.Fatalf("the lead's child mail = %+v", reps)
	}
	// A wait while it sleeps still answers with the settled turn.
	if res, err := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "result" {
		t.Fatalf("a wait made while it sleeps = %+v, %v", res, err)
	}

	st, err := h.runner.Send(w.ID, "more")
	if err != nil || st.Status == StatusClosed || st.ID != w.ID {
		t.Fatalf("Send to the sleeping worker = %+v, %v", st, err)
	}
	p2 := h.backend.waitProc(t, 1)
	if text := p2.nextSent(t); text != h.envelope("more") {
		t.Fatalf("the woken turn = %q", text)
	}
	shortCtx, shortCancel := wstestutil.ShortTimeoutContext(t, 50*time.Millisecond)
	defer shortCancel()
	if res, _ := h.runner.Wait(shortCtx, w.ID, time.Until(wstestutil.WaitDeadline(t))); res.Status != TurnRunning {
		t.Fatalf("a wait for the new message while it runs = %+v", res)
	}
	p2.reply("second")
	wstestutil.Wait(t, "the second child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 2, fmt.Sprintf("mails=%d", len(mails))
	})
	if reps := got.lead(); reps[1].recipient != leadParent.ReplyID || reps[1].env.From != "" || reps[1].env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || reps[1].env.Content != "second" {
		t.Fatalf("the lead's child mail = %+v", reps)
	}
	if res, err := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "second" || res.ID != w.ID {
		t.Fatalf("a wait after the second turn = %+v, %v", res, err)
	}
	if rec := h.record(w.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("the worker's second settled record = %+v", rec)
	}
	eventuallyAsleep(t, h, w.ID)
}

// Revival admits its first message under the same fence as explicit close.
// A child whose report its parent has not taken yet keeps it, however long
// the parent's loop is busy; once the parent takes it, the child stays open.
// A failed turn leaves its worker open: its failure stays on its row, and
// its parent may send it on.
func TestFailedWorkerStaysOpen(t *testing.T) {
	h, got := childHarness(t)
	w, p := finishableWorker(t, h)
	p.events <- Event{TurnEnd: true, TurnError: "boom"}
	wstestutil.Wait(t, "the failure child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	wantBody := childMailBody(TurnResult{Status: TurnFailed, Error: "boom"})
	if reps := got.lead(); reps[0].recipient != leadParent.ReplyID || reps[0].env.From != "" || reps[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || reps[0].env.Content != wantBody {
		t.Fatalf("the lead's failure mail = %+v, want content %q", reps, wantBody)
	}
	h.settledLoop(w.ID)
	if rec := h.record(w.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("the failed worker's record = %+v", rec)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnFailed || res.Error != "boom" {
		t.Fatalf("a wait after failure = %+v, %v", res, err)
	}
	stillOpen(t, h, w.ID, "a failed worker")
	if st := h.state(w.ID); st.Error == "" {
		t.Fatalf("the failed worker's state = %+v", st)
	}
}

// A message in the inbox, even one the page wrote whose signal the loop
// has not taken, starts a finished worker's next turn.
func TestHeldMessageStartsAFinishedWorkersNextTurn(t *testing.T) {
	h, got := childHarness(t)
	w, p := finishableWorker(t, h)
	c := h.runner.conv(w.ID)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"page message"}}, h.config.Now()); err != nil {
		t.Fatal(err)
	}
	p.reply("first")
	h.runner.InboxChanged(w.ID)
	if text := p.nextSent(t); !strings.Contains(text, "page message") {
		t.Fatalf("the held message's turn = %q", text)
	}
	p.reply("second")
	wstestutil.Wait(t, "both child mails", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 2, fmt.Sprintf("mails=%d", len(mails))
	})
	if reps := got.lead(); reps[1].recipient != leadParent.ReplyID || reps[1].env.From != "" || reps[1].env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || reps[1].env.Content != "second" {
		t.Fatalf("the lead's child mail = %+v", reps)
	}
	h.settledLoop(w.ID)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "second" {
		t.Fatalf("a wait after second turn = %+v, %v", res, err)
	}
	if rec := h.record(w.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("the worker's settled record = %+v", rec)
	}
	stillOpen(t, h, w.ID, "a finished worker")
}

// Derived holding under sleep: a worker whose done turn finishes while its
// child is still open keeps derived Holding, stays awake past its idle
// timeout, and emits no parent child mail; the child's mail starts the
// worker's next turn, and that turn mails the lead. Both then sleep, open.
func TestHeldTurnKeepsAWorkerAwakeUntilItsChildReports(t *testing.T) {
	h, got := childHarness(t)
	h.shortIdle(AgentWorkerProfile(BackendClaude))
	w, wp, _, gc, gp := workerWithChild(t, h)
	wc := h.runner.conv(w.ID)
	var idleAfter time.Duration
	wc.do(func() { idleAfter = wc.idleAfter })
	if idleAfter <= 0 {
		t.Fatalf("expected positive idle timeout on %s, got %v", w.ID, idleAfter)
	}
	wp.reply("interim")
	wstestutil.Wait(t, "worker holding for child survives idle timeout", func() (bool, string) {
		var idleNil, turn, proc, idleAllowed bool
		wc.do(func() {
			idleNil = wc.idle == nil
			turn = wc.turn
			proc = wc.proc != nil
			idleAllowed = wc.idleNow()
		})
		st := h.state(w.ID)
		rec := h.record(w.ID)
		return !turn && !rec.TurnOpen && st.Holding && !st.HoldingShell && idleNil && proc && !idleAllowed,
			fmt.Sprintf("idleNil=%v turn=%v open=%v proc=%v idleAllowed=%v st=%+v", idleNil, turn, rec.TurnOpen, proc, idleAllowed, st)
	})
	if wp.isClosed() || !h.state(w.ID).Process {
		t.Fatal("a worker whose turn is held for its child slept")
	}
	requireNoLeadMail(t, h, got, w.ID, "a worker whose turn is held for its child")
	if rec := h.record(w.ID); rec.TurnOpen || rec.LastTurn != nil || rec.Sends == 0 || rec.Voided != rec.Sends {
		t.Fatalf("held worker's interim record = %+v", rec)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "interim" {
		t.Fatalf("wait on interim settled turn = %+v, %v", res, err)
	}
	gp.reply("child result")
	if text := wp.nextSent(t); !strings.Contains(text, "child result") {
		t.Fatalf("the child mail's turn = %q", text)
	}
	if gm := got.forRecipient(w.ID); len(gm) != 1 || gm[0].env.From != "" || gm[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || gm[0].env.Content != "child result" {
		t.Fatalf("grandchild mail to worker = %+v", gm)
	}
	wp.reply("final")
	wstestutil.Wait(t, "the worker's final child mail", func() (bool, string) {
		mails := got.lead()
		st := h.state(w.ID)
		rec := h.record(w.ID)
		return len(mails) == 1 && !st.Holding && !rec.TurnOpen,
			fmt.Sprintf("mails=%d holding=%v open=%v", len(mails), st.Holding, rec.TurnOpen)
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "final" {
		t.Fatalf("the worker's child mail = %+v", rep)
	}
	h.settledLoop(w.ID)
	if res, err := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "final" {
		t.Fatalf("wait on final turn = %+v, %v", res, err)
	}
	if rec := h.record(w.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("worker's final record = %+v", rec)
	}
	eventuallyAsleep(t, h, gc.ID)
	eventuallyAsleep(t, h, w.ID)
}

// A parent's wait made before the child finishes takes the result; one
// made after the child fell asleep answers with it again.
func TestParentWaitAcrossTheChildsSleep(t *testing.T) {
	h, _ := childHarness(t)
	_, _, _, gc, gp := workerWithChild(t, h)
	type answer struct {
		code int
		body string
	}
	entered := make(chan struct{})
	var once sync.Once
	waitChecked = func() {
		once.Do(func() { close(entered) })
	}
	t.Cleanup(func() { waitChecked = nil })
	done := make(chan answer, 1)
	go func() {
		code, body := h.parentWait(gc.ID, time.Until(wstestutil.WaitDeadline(t)))
		done <- answer{code, body}
	}()
	wstestutil.WaitSignal(t, "the parent's wait", entered)
	gp.reply("child result")
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	var a answer
	select {
	case a = <-done:
	case <-timer.C:
		t.Fatal("timed out waiting for parentWait")
	}
	var res TurnResult
	if a.code != http.StatusOK || json.Unmarshal([]byte(a.body), &res) != nil || res.Status != TurnDone || res.Message != "child result" {
		t.Fatalf("the wait = %d %s", a.code, a.body)
	}
	if _, err := h.runner.Stop(gc.ID); err != nil {
		t.Fatal(err)
	}
	eventuallyAsleep(t, h, gc.ID)
	code, body := h.parentWait(gc.ID, time.Until(wstestutil.WaitDeadline(t)))
	res = TurnResult{}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &res) != nil || res.Status != TurnDone || res.Message != "child result" {
		t.Fatalf("a wait made while the child sleeps = %d %s", code, body)
	}
	if rec := h.record(gc.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("sleeping child's record = %+v", rec)
	}
}

// A message sent as the worker finishes is never lost: it reaches the
// worker's process, and no path deadlocks.
func TestSendRacingAFinishIsNeverLost(t *testing.T) {
	h, _ := childHarness(t)
	for i := range 10 {
		w, p := finishableWorker(t, h)
		n := h.backend.startCount()
		p.reply("done")
		// Sent mid-turn it would be steered, which this fake leaves
		// unanswered; the race is with the turn's end.
		wstestutil.Wait(t, fmt.Sprintf("round %d turn end", i), func() (bool, string) {
			st := h.state(w.ID)
			return st.Status != StatusRunning, fmt.Sprintf("status=%s", st.Status)
		})
		if _, err := h.runner.Send(w.ID, "follow-up"); err != nil {
			t.Fatalf("round %d: Send = %v", i, err)
		}
		var text string
		wstestutil.Wait(t, fmt.Sprintf("round %d follow-up reached process", i), func() (bool, string) {
			select {
			case text = <-p.sent:
				return true, "sent on existing proc"
			default:
			}
			if h.backend.startCount() > n {
				select {
				case text = <-h.backend.proc(n).sent:
					return true, "sent on restarted proc"
				default:
				}
			}
			return false, fmt.Sprintf("startCount=%d", h.backend.startCount())
		})
		if text != h.envelope("follow-up") {
			t.Fatalf("round %d: the follow-up's turn = %q", i, text)
		}
	}
}

func TestClosingALeadClosesItsPiChildren(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	lead := h.lead(BackendClaude, LeadOptions{})
	spawn := func(parent ParentRef) (State, string) {
		st, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "work", Tier: "small", Parent: &parent})
		if err != nil {
			t.Fatal(err)
		}
		return st, h.holder(st.ID)
	}
	child, holder := spawn(ParentRef{Kind: ParentLead, ReplyID: lead.ID})
	other, _ := spawn(leadParent)
	if _, err := h.runner.CloseConversation(lead.ID); err != nil {
		t.Fatal(err)
	}
	if st := h.state(child.ID); st.Status != StatusClosed {
		t.Fatalf("the closed lead's Pi child = %+v", st)
	}
	eventually(t, "the child's holder stopped", func() bool { return h.holders.opCount("stop "+holder) == 1 })
	if st := h.state(other.ID); st.Status == StatusClosed {
		t.Fatalf("another lead's Pi child closed: %+v", st)
	}
}
