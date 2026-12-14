package wsagent

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// debounceWindow is the child-mail debounce the tests set
// (Options.mailDebounce): a duration no other runner timer uses, so
// debounceTimers recognizes the debounce's Timer calls by it. It never
// elapses; the test fires the timer.
const debounceWindow = 7 * time.Hour

// debounceTimers is an Options.Timer whose debounce timers the test fires
// and whose stops it counts; every other duration gets a real timer.
type debounceTimers struct {
	mu     sync.Mutex
	timers []*debounceTimer
}

type debounceTimer struct {
	c       chan time.Time
	stopped bool
}

func (k *debounceTimers) start(d time.Duration) (<-chan time.Time, func()) {
	if d != debounceWindow {
		t := time.NewTimer(d)
		return t.C, func() { t.Stop() }
	}
	dt := &debounceTimer{c: make(chan time.Time, 1)}
	k.mu.Lock()
	k.timers = append(k.timers, dt)
	k.mu.Unlock()
	return dt.c, func() {
		k.mu.Lock()
		dt.stopped = true
		k.mu.Unlock()
	}
}

// counts is how many debounce timers were started and how many of them
// were stopped.
func (k *debounceTimers) counts() (started, stopped int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, dt := range k.timers {
		if dt.stopped {
			stopped++
		}
	}
	return len(k.timers), stopped
}

// fire ends debounce timer i's window, as its elapse would.
func (k *debounceTimers) fire(t *testing.T, i int) {
	t.Helper()
	k.mu.Lock()
	if i >= len(k.timers) {
		k.mu.Unlock()
		t.Fatalf("debounce timer %d was never started", i)
	}
	dt := k.timers[i]
	k.mu.Unlock()
	dt.c <- time.Now()
}

// waitStarted waits until n debounce timers were started.
func (k *debounceTimers) waitStarted(t *testing.T, n int) {
	t.Helper()
	eventually(t, "the debounce armed", func() bool {
		started, _ := k.counts()
		return started == n
	})
}

// debounceHarness is agentHarness with a peeking mailbox, so child-only
// mail is debounced, and a debounce timer the test controls.
func debounceHarness(t *testing.T, configure func(*Options)) (*harness, *peekingMail, *debounceTimers) {
	t.Helper()
	mail := newPeekingMail()
	timers := &debounceTimers{}
	h, _ := agentHarness(t, func(o *Options) {
		o.Mail = mail
		o.mailDebounce = debounceWindow
		o.Timer = timers.start
		if configure != nil {
			configure(o)
		}
	})
	return h, mail, timers
}

// settledLoop waits until conversation id's loop finished every step queued
// before it: a gate step that peeked has decided.
func (h *harness) settledLoop(id string) *conv {
	h.t.Helper()
	c := h.runner.conv(id)
	if c == nil {
		h.t.Fatalf("%s has no loop", id)
	}
	if !c.do(func() {}) {
		h.t.Fatalf("%s's loop ended", id)
	}
	return c
}

// deliverPeeked delivers mail from sender to key and waits until the
// conversation's gate peeked at it and its loop step ended.
func (h *harness) deliverPeeked(mail *peekingMail, id, key, sender, text string) {
	h.t.Helper()
	h.settledLoop(id)
	before := mail.peekCount(key)
	mail.deliverFrom(key, sender, text)
	eventually(h.t, "the gate peeked", func() bool { return mail.peekCount(key) > before })
	h.settledLoop(id)
}

// runningPair is a lead's child a with a child b of its own, both in their
// first turn, and a's mailbox watched.
func runningPair(t *testing.T, h *harness, mail *peekingMail) (a string, ap *fakeProc, b string, bp *fakeProc) {
	t.Helper()
	a, ap = h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent work", Tier: "medium", Authority: "workdir-write"})
	b, bp = h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "child work", Tier: "small", Authority: "workdir-write"})
	aKey := h.keyOf(a)
	eventually(t, "a's mailbox watched", func() bool { return mail.watched(aKey) })
	return a, ap, b, bp
}

func steeredEventually(t *testing.T, p *fakeProc, what string, want []string) {
	t.Helper()
	eventually(t, what, func() bool {
		got, _ := p.steered()
		return slices.Equal(got, want)
	})
}

// Child mail stays in the mailbox, unclaimed, while the child keeps
// working; the debounce's end delivers it.
func TestMailDebounceHoldsChildMailUntilItFires(t *testing.T) {
	t.Parallel()
	h, mail, timers := debounceHarness(t, nil)
	a, ap, b, _ := runningPair(t, h, mail)
	aKey := h.keyOf(a)
	h.settledLoop(a)
	drains := mail.drainCount()

	h.deliverPeeked(mail, a, aKey, b, "progress")
	timers.waitStarted(t, 1)
	c := h.settledLoop(a)
	if n := mail.drainCount(); n != drains {
		t.Fatalf("child mail was claimed during the debounce: drains %d -> %d", drains, n)
	}
	if got := mail.waiting(aKey); !slices.Equal(got, []string{"progress"}) {
		t.Fatalf("a's mailbox = %q", got)
	}
	if got, _ := ap.steered(); len(got) != 0 {
		t.Fatalf("held child mail was steered: %q", got)
	}
	if !c.mailDebounce.armed.Load() {
		t.Fatal("the debounce is not marked armed")
	}

	timers.fire(t, 0)
	steeredEventually(t, ap, "the child mail steered", []string{"(child) progress"})
	h.settledLoop(a)
	if n := mail.drainCount(); n != drains+1 {
		t.Fatalf("the fire claimed %d times, want once", n-drains)
	}
	if c.mailDebounce.armed.Load() {
		t.Fatal("the fired debounce is still marked armed")
	}
}

// A completion notice (system mail, sender "") ends the debounce: the held
// child mail and the notice go in one claim, the child mail first. This is
// the early flush a lead parent gets from its child's turn_done mail.
func TestMailDebounceFlushesEarlyOnASystemNotice(t *testing.T) {
	t.Parallel()
	h, mail, timers := debounceHarness(t, nil)
	a, ap, b, _ := runningPair(t, h, mail)
	aKey := h.keyOf(a)

	h.deliverPeeked(mail, a, aKey, b, "structured report")
	timers.waitStarted(t, 1)
	drains := mail.drainCount()
	mail.deliver(aKey, "[subagent] turn done")
	steeredEventually(t, ap, "both steered, the child's first", []string{"(child) structured report", "[subagent] turn done"})
	c := h.settledLoop(a)
	if n := mail.drainCount(); n != drains+1 {
		t.Fatalf("the flush claimed %d times, want once", n-drains)
	}
	if _, stopped := timers.counts(); stopped != 1 {
		t.Fatalf("the debounce timer was not stopped (stops %d)", stopped)
	}
	if c.mailDebounce.armed.Load() {
		t.Fatal("the flushed debounce is still marked armed")
	}
}

// A conversation parent that waits gets its child's held mailbox.send
// report and that child's turn report in one turn, the mail first.
func TestMailDebounceHandsHeldMailWithAChildReportToAnIdleParent(t *testing.T) {
	t.Parallel()
	h, mail, timers := debounceHarness(t, nil)
	a, ap, b, bp := runningPair(t, h, mail)
	aKey := h.keyOf(a)
	ap.reply("interim")
	eventually(t, "a's turn held for b", func() bool { return h.record(a).HeldTurn != nil })

	h.deliverPeeked(mail, a, aKey, b, "structured report")
	timers.waitStarted(t, 1)
	if got := mail.waiting(aKey); len(got) != 1 {
		t.Fatalf("a's mailbox during the debounce = %q", got)
	}

	bp.reply("b done")
	text := ap.nextSent(t)
	mailAt, reportAt := strings.Index(text, "(child) structured report"), strings.Index(text, "b done")
	if mailAt < 0 || reportAt < 0 || mailAt > reportAt {
		t.Fatalf("a's turn = %q, want the mail before the report", text)
	}
	// The turn's start takes its input off the record after the send.
	eventually(t, "the turn took all of a's input", func() bool {
		rec := h.record(a)
		return len(rec.Mail) == 0 && len(rec.Reports) == 0 && rec.TurnOpen
	})
	if got := mail.waiting(aKey); len(got) != 0 {
		t.Fatalf("a's mailbox after the hand-off = %q", got)
	}
	if _, stopped := timers.counts(); stopped != 1 {
		t.Fatalf("the hand-off did not stop the debounce (stops %d)", stopped)
	}
}

// A conversation parent whose turn runs is steered its child's held mail,
// then that child's turn report.
func TestMailDebounceHandsHeldMailWithAChildReportToARunningParent(t *testing.T) {
	t.Parallel()
	h, mail, timers := debounceHarness(t, nil)
	a, ap, b, bp := runningPair(t, h, mail)
	aKey := h.keyOf(a)

	h.deliverPeeked(mail, a, aKey, b, "structured report")
	timers.waitStarted(t, 1)
	bp.reply("b done")
	eventually(t, "the mail and the report steered", func() bool {
		got, _ := ap.steered()
		return len(got) == 2
	})
	got, _ := ap.steered()
	if got[0] != "(child) structured report" || !strings.Contains(got[1], "b done") {
		t.Fatalf("a's steers = %q, want the mail, then the report", got)
	}
	if _, stopped := timers.counts(); stopped != 1 {
		t.Fatalf("the hand-off did not stop the debounce (stops %d)", stopped)
	}
}

// Peer and remote mail arriving during the debounce flush everything at
// once, in arrival order.
func TestMailDebounceFlushesOnPeerAndRemoteMail(t *testing.T) {
	t.Parallel()
	h, mail, timers := debounceHarness(t, nil)
	a, ap, b, _ := runningPair(t, h, mail)
	aKey := h.keyOf(a)

	h.deliverPeeked(mail, a, aKey, b, "first child note")
	timers.waitStarted(t, 1)
	mail.deliverFrom(aKey, "peerreplyid", "from a peer")
	steeredEventually(t, ap, "the peer flush", []string{"(child) first child note", "(peer) from a peer"})

	h.deliverPeeked(mail, a, aKey, b, "second child note")
	timers.waitStarted(t, 2)
	mail.deliverFrom(aKey, "remote-abcdefgh", "from a remote user")
	steeredEventually(t, ap, "the remote flush", []string{
		"(child) first child note", "(peer) from a peer",
		"(child) second child note", "(remote) from a remote user",
	})
	if _, stopped := timers.counts(); stopped != 2 {
		t.Fatalf("each flush stops its debounce: stops %d, want 2", stopped)
	}
}

// Repeated child mail neither re-arms nor extends the debounce: one timer
// for the window, nothing steered into the running turn before it fires,
// and one claim when it does.
func TestMailDebounceKeepsItsFirstArrivalAnchor(t *testing.T) {
	t.Parallel()
	h, mail, timers := debounceHarness(t, nil)
	a, ap, b, _ := runningPair(t, h, mail)
	aKey := h.keyOf(a)
	h.settledLoop(a)
	drains := mail.drainCount()

	for _, note := range []string{"one", "two", "three"} {
		h.deliverPeeked(mail, a, aKey, b, note)
	}
	if started, stopped := timers.counts(); started != 1 || stopped != 0 {
		t.Fatalf("debounce timers started %d, stopped %d; want one, running", started, stopped)
	}
	if n := mail.drainCount(); n != drains {
		t.Fatalf("child mail was claimed during the debounce: drains %d -> %d", drains, n)
	}
	if got, _ := ap.steered(); len(got) != 0 {
		t.Fatalf("held child mail was steered mid-turn: %q", got)
	}

	timers.fire(t, 0)
	steeredEventually(t, ap, "the coalesced mail steered", []string{"(child) one", "(child) two", "(child) three"})
	h.settledLoop(a)
	if n := mail.drainCount(); n != drains+1 {
		t.Fatalf("the fire claimed %d times, want once", n-drains)
	}
}

// An armed debounce keeps a conversation from parking, and every way its
// loop lets go of it (close, release, shutdown) stops the timer.
func TestMailDebounceBlocksParkAndStopsOnLetGo(t *testing.T) {
	t.Parallel()
	// armedPair is a settled pair whose parent a holds its child's mail.
	armedPair := func(t *testing.T) (*harness, *conv, *debounceTimers) {
		h, mail, timers := debounceHarness(t, nil)
		a, b := settledPair(t, h)
		aKey := h.keyOf(a)
		eventually(t, "a's mailbox watched", func() bool { return mail.watched(aKey) })
		h.deliverPeeked(mail, a, aKey, b, "late note")
		timers.waitStarted(t, 1)
		return h, h.settledLoop(a), timers
	}
	stoppedAndDisarmed := func(t *testing.T, c *conv, timers *debounceTimers) {
		t.Helper()
		eventually(t, "the debounce stopped", func() bool {
			_, stopped := timers.counts()
			return stopped == 1 && !c.mailDebounce.armed.Load()
		})
	}

	t.Run("park", func(t *testing.T) {
		t.Parallel()
		_, c, _ := armedPair(t)
		// Both checks run in one loop step, once the sleep's own transient
		// timers ended: only the debounce then stands between a and a park.
		var armed bool
		eventually(t, "a parkable but for the debounce", func() bool {
			var disarmed bool
			c.do(func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				armed = c.parkEligibleLocked()
				saved := c.mailDebounce.timerC
				c.mailDebounce.timerC = nil
				disarmed = c.parkEligibleLocked()
				c.mailDebounce.timerC = saved
			})
			return disarmed
		})
		if armed {
			t.Fatal("a conversation with an armed debounce may park")
		}
	})
	t.Run("close", func(t *testing.T) {
		t.Parallel()
		h, c, timers := armedPair(t)
		if _, err := h.runner.CloseConversation(c.id); err != nil {
			t.Fatal(err)
		}
		stoppedAndDisarmed(t, c, timers)
	})
	t.Run("release", func(t *testing.T) {
		t.Parallel()
		_, c, timers := armedPair(t)
		c.do(func() { c.release() })
		stoppedAndDisarmed(t, c, timers)
	})
	t.Run("shutdown", func(t *testing.T) {
		t.Parallel()
		h, c, timers := armedPair(t)
		h.runner.Close()
		stoppedAndDisarmed(t, c, timers)
	})
}
