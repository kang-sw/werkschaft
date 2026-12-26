package mcp

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// wakeRunnerFixture is a hosted lead of a real runner and the scheduler of the
// same daemon, wired as cmd/ws-mcp wires them. The test drives every pass, and
// mails are counted instead of posted so they start no turn of their own.
type wakeRunnerFixture struct {
	*executeInputLead
	n      *WhiteboardNudges
	target nudgeTarget
	id     string

	mu         sync.Mutex
	mails      int
	limit      bool         // the runner's limit on a notice call has passed
	check      func() error // before the due check
	delivered  func()       // before the receipt
	beforeSend func()       // in the pass, after its first gate
}

func newWakeRunnerFixture(t *testing.T) *wakeRunnerFixture {
	t.Helper()
	f := &wakeRunnerFixture{executeInputLead: newExecuteInputLead(t)}
	f.id = wsmailbox.ReplyID(f.key)
	f.opts.LeadWakeNotice = func(id string, now time.Time) (wsagent.LeadWakeNotice, error) {
		f.mu.Lock()
		check, delivered := f.check, f.delivered
		f.mu.Unlock()
		if check != nil {
			if err := check(); err != nil {
				return wsagent.LeadWakeNotice{}, err
			}
		}
		notice, err := f.n.LeadWakeNotice(id, now)
		if record := notice.Delivered; record != nil && delivered != nil {
			notice.Delivered = func(at time.Time) error { delivered(); return record(at) }
		}
		return notice, err
	}
	f.opts.OnLeadWoken = func(id string) { f.n.PokeHygiene(id) }
	f.opts.Timer = func(time.Duration) (<-chan time.Time, func()) {
		ch := make(chan time.Time, 1)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.limit {
			ch <- time.Time{}
		}
		return ch, func() {}
	}
	f.quota.setNow(nudgeNow)
	f.restart(t)
	f.n = NewWhiteboardNudges(f.dir, f.host.Runner, io.Discard, f.boards)
	t.Cleanup(f.n.Close)
	f.n.alive = func(int) bool { return true } // the fixture's holder PID is made up
	f.n.mailer = func() func(string, string, time.Time) error {
		f.mu.Lock()
		hook := f.beforeSend
		f.mu.Unlock()
		if hook != nil {
			hook()
		}
		return func(string, string, time.Time) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.mails++
			return nil
		}
	}
	target, ok, err := f.n.leadTarget(f.id)
	if err != nil || !ok {
		t.Fatalf("lead target: ok=%v err=%v", ok, err)
	}
	f.target = target
	seedBoardAt(t, f.server, target.root, target.key, `<wb:topic name="Work"><wb:log>started</wb:log></wb:topic>`, nudgeNow)
	return f
}

func (f *wakeRunnerFixture) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// turn sends one ordinary message and reports whether its model input carried
// the notice. It returns at the send, before the runner settles the wakeup.
func (f *wakeRunnerFixture) turn(t *testing.T, text string) bool {
	t.Helper()
	_, input := f.send(t, wsinbox.Entry{Parts: []string{text}})
	if !strings.Contains(input, text) {
		t.Fatalf("input %q lost the message %q", input, text)
	}
	return strings.Contains(input, "<wb:snooze")
}

func (f *wakeRunnerFixture) waitWoken(t *testing.T) {
	t.Helper()
	wstestutil.Wait(t, "lead woken", func() (bool, string) { return f.host.LeadWoken(f.id), "not woken" })
}

func (f *wakeRunnerFixture) stop(t *testing.T) {
	t.Helper()
	if _, err := f.host.Stop(f.id); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "process stopped", func() (bool, string) {
		st, err := f.host.Get(f.id)
		return err == nil && !st.Process && !f.host.LeadWoken(f.id), fmt.Sprintf("process=%v err=%v", st.Process, err)
	})
	f.proc = nil
}

func (f *wakeRunnerFixture) want(t *testing.T, step string, mails int) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mails != mails {
		t.Fatalf("%s: %d hygiene mails, want %d", step, f.mails, mails)
	}
}

// pass runs one scheduler pass at now and checks its deadline, zero for none.
func (f *wakeRunnerFixture) pass(t *testing.T, step string, now, want time.Time) {
	t.Helper()
	next, presence := f.n.processBoard(f.target, now)
	if presence != nudgePresent || !next.Equal(want) {
		t.Fatalf("%s: next=%v presence=%v, want %v", step, next, presence, want)
	}
}

// awake starts the lead with an ordinary turn while nothing is due, then moves
// the clock to the end of the first idle window.
func (f *wakeRunnerFixture) awake(t *testing.T) (due time.Time) {
	t.Helper()
	if f.turn(t, "Start.") {
		t.Fatal("a turn before the idle age carried the notice")
	}
	f.waitWoken(t)
	f.finish(t, "Started.")
	due = nudgeNow.Add(hygieneWindow)
	f.quota.setNow(due)
	return due
}

func TestWhiteboardHygieneWakeRunnerStoppedLeadStaysStopped(t *testing.T) {
	f := newWakeRunnerFixture(t)
	due := f.awake(t)
	f.stop(t)
	starts := len(f.backend.snapshot())
	for i := range 3 {
		at := due.Add(time.Duration(i) * whiteboardNudgeRecoveryInterval)
		next, _ := f.n.processBoard(f.target, at)
		if !next.IsZero() && next.Before(at.Add(whiteboardNudgeRecoveryInterval)) {
			t.Fatalf("an overdue window retries at %v, %v after the pass", next, next.Sub(at))
		}
	}
	f.want(t, "stopped", 0)
	if got := len(f.backend.snapshot()); got != starts {
		t.Fatalf("passes started the lead: %d starts, had %d", got, starts)
	}
	if !f.turn(t, "Resume.") {
		t.Fatal("the wakeup lost the notice")
	}
	f.waitWoken(t)
	f.pass(t, "after the wakeup", due, due.Add(hygieneWindow))
	f.want(t, "after the wakeup", 0)
	f.finish(t, "Resumed.")
}

// A harness command starts the process without waking the lead, exactly as an
// idle compaction does.
func TestWhiteboardHygieneWakeRunnerProcessOnlyStart(t *testing.T) {
	f := newWakeRunnerFixture(t)
	due := nudgeNow.Add(hygieneWindow)
	f.quota.setNow(due)
	dir, err := f.server.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Command: &wsinbox.Command{Name: "cost"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.host.InboxChanged(f.id)
	f.proc = receiveMCPResearch(t, "lead process", f.backend.started).proc
	wstestutil.WaitSignal(t, "lead received the command", f.proc.inputSent)
	if got := f.proc.sent(); len(got) != 1 || strings.Contains(got[0], "<wb:snooze") {
		t.Fatalf("command input: %q", got)
	}
	f.finish(t, "Done.")
	f.pass(t, "running but not woken", due, time.Time{})
	f.want(t, "running but not woken", 0)
	if !f.turn(t, "Go on.") {
		t.Fatal("the first ordinary turn lost the notice")
	}
	f.waitWoken(t)
	f.pass(t, "after the wakeup", due, due.Add(hygieneWindow))
	f.want(t, "after the wakeup", 0)
	f.finish(t, "OK.")
}

func TestWhiteboardHygieneWakeRunnerFailedCheckLeavesMail(t *testing.T) {
	for _, slow := range []bool{false, true} {
		t.Run(fmt.Sprintf("slow=%v", slow), func(t *testing.T) {
			f := newWakeRunnerFixture(t)
			due := f.awake(t)
			f.stop(t)
			release, returned := make(chan struct{}), make(chan struct{})
			free := sync.OnceFunc(func() { close(release) })
			t.Cleanup(free)
			f.set(func() {
				f.limit = slow
				f.check = func() error {
					defer close(returned)
					if slow {
						<-release
						return nil
					}
					return errors.New("board unavailable")
				}
			})
			if f.turn(t, "Resume.") {
				t.Fatal("the turn carried a notice it never got")
			}
			f.waitWoken(t)
			free()
			wstestutil.WaitSignal(t, "the check returned", returned)
			f.pass(t, "after the wakeup", due, due.Add(hygieneWindow))
			f.want(t, "after the wakeup", 1)
			f.pass(t, "inside the window", due.Add(time.Hour), due.Add(hygieneWindow))
			f.want(t, "inside the window", 1)
			f.finish(t, "Resumed.")
		})
	}
}

// The pass found the notice due while the lead was awake and is about to mail
// it when the process stops. The wakeup delivers the notice, the pass nothing.
func TestWhiteboardHygieneWakeRunnerPassFromBeforeStop(t *testing.T) {
	for _, wakeFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("wakeupBeforeSend=%v", wakeFirst), func(t *testing.T) {
			f := newWakeRunnerFixture(t)
			due := f.awake(t)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			free := sync.OnceFunc(func() { close(release) })
			t.Cleanup(free)
			f.set(func() { f.beforeSend = sync.OnceFunc(func() { close(entered); <-release }) })
			go func() { defer close(done); f.n.processBoard(f.target, due) }()
			wstestutil.WaitSignal(t, "pass is about to send", entered)
			f.stop(t)
			finishPass := func() {
				free()
				wstestutil.WaitSignal(t, "pass finished", done)
				f.want(t, "pass from before the stop", 0)
			}
			if !wakeFirst {
				finishPass()
			}
			if !f.turn(t, "Resume.") {
				t.Fatal("the wakeup lost the notice")
			}
			f.waitWoken(t)
			if wakeFirst {
				finishPass()
			}
			f.pass(t, "next pass", due, due.Add(hygieneWindow))
			f.want(t, "next pass", 0)
			f.finish(t, "Resumed.")
		})
	}
}

// The turn is accepted and carries the notice, but its receipt is not written
// yet. A pass in that gap sees a lead that is not woken.
func TestWhiteboardHygieneWakeRunnerPassAfterAcceptance(t *testing.T) {
	f := newWakeRunnerFixture(t)
	due := f.awake(t)
	f.stop(t)
	entered, release := make(chan struct{}), make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	f.set(func() { f.delivered = func() { close(entered); <-release } })
	if !f.turn(t, "Resume.") {
		t.Fatal("the wakeup lost the notice")
	}
	wstestutil.WaitSignal(t, "turn accepted", entered)
	f.pass(t, "before the receipt", due, time.Time{})
	f.want(t, "before the receipt", 0)
	free()
	f.waitWoken(t)
	f.pass(t, "after the receipt", due, due.Add(hygieneWindow))
	f.want(t, "after the receipt", 0)
	f.finish(t, "Resumed.")
}
