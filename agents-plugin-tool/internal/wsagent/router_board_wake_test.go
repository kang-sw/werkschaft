package wsagent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// pinnedBoard is an admitted route whose executor is running, so the Lead
// stays pinned until the executor replies.
type pinnedBoard struct {
	b        *boardRoute
	executor *fakeProc
	starts   int
}

func (f *boardRunnerFixture) pinned(t *testing.T, target string) pinnedBoard {
	t.Helper()
	route, m := f.offered(t, target)
	f.readyReceiver(t)
	if id, routed, err := f.commit(route, m, false); err != nil || !routed || id == "" {
		t.Fatalf("%s: id=%q routed=%t err=%v", target, id, routed, err)
	}
	b := f.c.boardRoute.Load()
	if b == nil {
		t.Fatal("admitted route holds no pin")
	}
	n := f.backend.startCount()
	route.Start()
	p := f.backend.waitProc(t, n)
	if got := p.nextSent(t); got != f.spy.Prompt() {
		t.Fatalf("executor prompt %q", got)
	}
	return pinnedBoard{b, p, n + 1}
}

// deferred crosses the masked select and checks that the Lead did not wake.
// It returns how many mail wakes are still queued.
func (f *boardRunnerFixture) deferred(t *testing.T, pin pinnedBoard) (mailWakes int) {
	t.Helper()
	inboxWakes := 0
	for range 2 {
		if !f.c.do(func() { inboxWakes, mailWakes = len(f.c.inboxC), len(f.c.mailC) }) {
			t.Fatal("Lead loop ended")
		}
	}
	// A queued inbox wake would hide a release that forgets its own.
	if inboxWakes != 0 {
		t.Fatal("inbox wake queued before release")
	}
	if f.c.boardRoute.Load() != pin.b || f.c.record().TurnOpen || f.backend.startCount() != pin.starts {
		t.Fatalf("pinned Lead woke: starts %d, want %d", f.backend.startCount(), pin.starts)
	}
	return mailWakes
}

// released settles the executor and checks that the Lead takes text, and a
// pre route's forwarded original, exactly once. Text may join the first
// prompt or be steered into the turn that prompt opened.
func (f *boardRunnerFixture) released(t *testing.T, pin pinnedBoard, text string) {
	t.Helper()
	pin.executor.reply("The plan is open.")
	wstestutil.WaitSignal(t, "board release and Lead unpin", pin.b.done)
	if h := f.runner.RouterHistory(f.c.id); len(h.Cards) != 1 || h.Cards[0].Status != TurnDone {
		t.Fatalf("settled card: %+v", h)
	}
	p := f.backend.waitProc(t, pin.starts)
	if f.backend.start(pin.starts).Lead == nil {
		t.Fatal("release started something other than the Lead")
	}
	taken := p.nextSent(t)
	count := func(want string) int {
		steers, _ := p.steered()
		return strings.Count(taken+strings.Join(steers, "\n"), want)
	}
	wstestutil.Wait(t, "Lead took the deferred text", func() (bool, string) {
		n := count(text)
		return n > 0, fmt.Sprintf("%d deliveries", n)
	})
	f.calm(t)
	p.reply("noted")
	wstestutil.Wait(t, "Lead turn settled", func() (bool, string) {
		open := f.c.record().TurnOpen
		return !open, fmt.Sprintf("open=%t", open)
	})
	f.calm(t)
	if n := count(text); n != 1 {
		t.Fatalf("Lead took the deferred text %d times", n)
	}
	if want := boardDecisionInput().Parts[0]; pin.b.card.Route == boardPre && count(want) != 1 {
		t.Fatalf("Lead took the original %d times", count(want))
	}
	rec := f.c.record()
	if len(p.sent) != 0 || f.backend.startCount() != pin.starts+1 || len(rec.Reports)+len(rec.Mail)+len(rec.Queued) != 0 {
		t.Fatalf("replayed delivery: sent %d, starts %d, reports %q, mail %q", len(p.sent), f.backend.startCount(), rec.Reports, rec.Mail)
	}
	if held, err := wsinbox.Held(f.c.inbox); err != nil || len(held) != 0 {
		t.Fatalf("input left behind: %v %v", held, err)
	}
}

// A report appended while pinned has its kick refused and leaves no wake of
// its own, so the release must supply one. No Send may stand in for it.
func TestRouterBoardPinnedReportWake(t *testing.T) {
	for _, target := range []string{boardPre, boardDirect} {
		t.Run(target, func(t *testing.T) {
			f := newBoardIdleRunner(t, false)
			pin := f.pinned(t, target)
			const text = "alarm raised beside the executor"
			if !f.c.do(func() { f.c.takeReport(text) }) {
				t.Fatal("Lead loop ended")
			}
			if wakes := f.deferred(t, pin); wakes != 0 {
				t.Fatal("report queued a mail wake")
			}
			if got := f.c.record().Reports; len(got) != 1 || got[0] != text {
				t.Fatalf("pinned Lead reports = %q", got)
			}
			f.released(t, pin, text)
		})
	}
}

// newBoardMailRunner routes child turn mail through a mailbox the Lead
// drains. The admission store would keep it from that mailbox.
func newBoardMailRunner(t *testing.T) (*boardRunnerFixture, *peekingMail) {
	t.Helper()
	f := newBoardRunner(t)
	f.runner.Close()
	mail := newPeekingMail()
	f.config.Mail, f.config.ChildMailStore, f.config.WorkerDirectTools = mail, nil, nil
	f.start()
	wstestutil.WaitSignal(t, "restored Lead ready", f.runner.rejoined)
	f.runner.SetUserRouter(f.pool, nil)
	if f.c = f.runner.resident(f.lead.ReplyID); f.c == nil {
		t.Fatal("missing restored Lead")
	}
	f.lead = f.c.record()
	f.calm(t)
	return f, mail
}

// A child that settles while the Lead is pinned keeps its mail in the
// mailbox and its wake queued until the release.
func TestRouterBoardPinnedChildMailWake(t *testing.T) {
	for _, target := range []string{boardPre, boardDirect} {
		t.Run(target, func(t *testing.T) {
			f, mail := newBoardMailRunner(t)
			n := f.backend.startCount()
			f.child(t, f.caller(), "explore", "")
			child := f.backend.proc(n)
			pin := f.pinned(t, target)
			drains := mail.drainCount()
			const text = "child finished beside the executor"
			child.reply(text)
			wstestutil.Wait(t, "child mail wake queued", func() (bool, string) {
				wakes := len(f.c.mailC)
				return wakes == 1, fmt.Sprintf("%d wakes", wakes)
			})
			if wakes := f.deferred(t, pin); wakes != 1 {
				t.Fatalf("pinned Lead kept %d mail wakes", wakes)
			}
			if got := mail.waiting(f.lead.WSKey); len(got) != 1 || got[0] != text || mail.drainCount() != drains {
				t.Fatalf("pinned Lead mailbox = %q, drains %d, want %d", got, mail.drainCount(), drains)
			}
			f.released(t, pin, text)
			if got := mail.waiting(f.lead.WSKey); len(got) != 0 || len(f.reports.list()) != 1 {
				t.Fatalf("mailbox after release = %q, child reports %d", got, len(f.reports.list()))
			}
		})
	}
}
