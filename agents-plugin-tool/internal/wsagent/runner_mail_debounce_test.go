package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	h, mail, timers, _ := debounceHarnessWithReports(t, configure)
	return h, mail, timers
}

func debounceHarnessWithReports(t *testing.T, configure func(*Options)) (*harness, *peekingMail, *debounceTimers, *reports) {
	t.Helper()
	mail := newPeekingMail()
	timers := &debounceTimers{}
	h, got := agentHarness(t, func(o *Options) {
		o.Mail = mail
		o.mailDebounce = debounceWindow
		o.Timer = timers.start
		if configure != nil {
			configure(o)
		}
	})
	return h, mail, timers, got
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

func TestMailDebounceDefaultWindow(t *testing.T) {
	t.Parallel()
	if subagentMailDebounce != 30*time.Second {
		t.Fatalf("subagentMailDebounce = %v, want 30s", subagentMailDebounce)
	}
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

// A system notice (sender "") ends the debounce: the held child mail and
// the notice go in one claim, the child mail first.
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
// mail and that child's turn-end auto-mail in one immediate wake, FIFO,
// without Record.Reports bundling.
func TestMailDebounceHandsHeldMailWithAChildReportToAnIdleParent(t *testing.T) {
	t.Parallel()
	h, mail, timers, got := debounceHarnessWithReports(t, nil)
	a, ap, b, bp := runningPair(t, h, mail)
	aKey := h.keyOf(a)
	ap.reply("interim")
	wstestutil.Wait(t, "a idle and holding for b", func() (bool, string) {
		st := h.state(a)
		rec := h.record(a)
		return st.Status == StatusIdle && st.Holding && !rec.TurnOpen && rec.LastTurn == nil && rec.Sends > 0 && rec.Voided == rec.Sends,
			fmt.Sprintf("status=%s holding=%v turnOpen=%v", st.Status, st.Holding, rec.TurnOpen)
	})
	h.settledLoop(a)
	if leadMails := got.lead(); len(leadMails) != 0 {
		t.Fatalf("holding interim turn emitted lead mail: %+v", leadMails)
	}

	h.deliverPeeked(mail, a, aKey, b, "structured report")
	timers.waitStarted(t, 1)
	if waiting := mail.waiting(aKey); !slices.Equal(waiting, []string{"structured report"}) {
		t.Fatalf("a's mailbox during the debounce = %q", waiting)
	}
	drains := mail.drainCount()

	bp.reply("b done")
	text := ap.nextSent(t)
	mailAt, reportAt := strings.Index(text, "(child) structured report"), strings.Index(text, "(child) b done")
	if mailAt < 0 || reportAt < 0 || mailAt > reportAt {
		t.Fatalf("a's turn = %q, want explicit mail before completion mail", text)
	}
	// The turn's start takes its input off the record after the send.
	wstestutil.Wait(t, "the turn took all of a's input", func() (bool, string) {
		rec := h.record(a)
		return len(rec.Mail) == 0 && len(rec.Reports) == 0 && rec.TurnOpen,
			fmt.Sprintf("mail=%q reports=%q turnOpen=%v", rec.Mail, rec.Reports, rec.TurnOpen)
	})
	c := h.settledLoop(a)
	if n := mail.drainCount(); n != drains+1 {
		t.Fatalf("explicit + completion claimed %d times, want 1", n-drains)
	}
	if waiting := mail.waiting(aKey); len(waiting) != 0 {
		t.Fatalf("a's mailbox after the hand-off = %q", waiting)
	}
	if _, stopped := timers.counts(); stopped != 1 {
		t.Fatalf("the hand-off did not stop the debounce (stops %d)", stopped)
	}
	if c.mailDebounce.armed.Load() {
		t.Fatal("the flushed debounce is still marked armed")
	}
	childMails := got.forRecipient(a)
	if len(childMails) != 1 || childMails[0].recipient != a || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+b || childMails[0].env.Content != "b done" {
		t.Fatalf("b's completion envelope = %+v", childMails)
	}
	h.settledLoop(b)
	if bRec := h.record(b); bRec.TurnOpen || bRec.LastTurn == nil || bRec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("b durable record = %+v", bRec)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, b, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "b done" {
		t.Fatalf("Wait(b) = %+v, %v", res, err)
	}
}

// A conversation parent whose turn runs receives its child's held
// mailbox.send mail and that child's turn-end auto-mail in one immediate
// claim, steered in FIFO order without Record.Reports bundling.
func TestMailDebounceHandsHeldMailWithAChildReportToARunningParent(t *testing.T) {
	t.Parallel()
	h, mail, timers, got := debounceHarnessWithReports(t, nil)
	a, ap, b, bp := runningPair(t, h, mail)
	aKey := h.keyOf(a)

	h.deliverPeeked(mail, a, aKey, b, "structured report")
	timers.waitStarted(t, 1)
	drains := mail.drainCount()
	bp.reply("b done")
	wstestutil.Wait(t, "the explicit mail and completion mail steered", func() (bool, string) {
		steered, _ := ap.steered()
		return len(steered) == 2, fmt.Sprintf("steered=%q", steered)
	})
	steered, _ := ap.steered()
	if !slices.Equal(steered, []string{"(child) structured report", "(child) b done"}) {
		t.Fatalf("a's steers = %q, want explicit mail then completion mail", steered)
	}
	c := h.settledLoop(a)
	if n := mail.drainCount(); n != drains+1 {
		t.Fatalf("explicit + completion claimed %d times, want 1", n-drains)
	}
	if rec := h.record(a); len(rec.Reports) != 0 {
		t.Fatalf("a's Reports bundled child mail: %q", rec.Reports)
	}
	if _, stopped := timers.counts(); stopped != 1 {
		t.Fatalf("the hand-off did not stop the debounce (stops %d)", stopped)
	}
	if c.mailDebounce.armed.Load() {
		t.Fatal("the flushed debounce is still marked armed")
	}
	childMails := got.forRecipient(a)
	if len(childMails) != 1 || childMails[0].recipient != a || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+b || childMails[0].env.Content != "b done" {
		t.Fatalf("b's completion envelope = %+v", childMails)
	}
	h.settledLoop(b)
	if bRec := h.record(b); bRec.TurnOpen || bRec.LastTurn == nil || bRec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("b durable record = %+v", bRec)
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

// deferringMail extends peekingMail with DeferringWatcher, recording each
// key's deferring predicate and letting tests sample it inside PeekMailSenders.
type deferringMail struct {
	*peekingMail
	dmMu       sync.Mutex
	watchCalls int
	deferCalls int
	predicates map[string]func() bool
	onPeek     func(key string, pred func() bool)
}

func newDeferringMail() *deferringMail {
	return &deferringMail{
		peekingMail: newPeekingMail(),
		predicates:  map[string]func() bool{},
	}
}

func (m *deferringMail) Watch(root, key string, changed func()) func() {
	m.dmMu.Lock()
	m.watchCalls++
	m.dmMu.Unlock()
	return m.peekingMail.Watch(root, key, changed)
}

func (m *deferringMail) WatchDeferring(root, key string, changed func(), deferring func() bool) func() {
	m.dmMu.Lock()
	m.deferCalls++
	m.predicates[key] = deferring
	m.dmMu.Unlock()
	return m.peekingMail.Watch(root, key, changed)
}

func (m *deferringMail) PeekMailSenders(root, key string) ([]string, error) {
	senders, err := m.peekingMail.PeekMailSenders(root, key)
	m.dmMu.Lock()
	onPeek := m.onPeek
	pred := m.predicates[key]
	m.dmMu.Unlock()
	if onPeek != nil {
		onPeek(key, pred)
	}
	return senders, err
}

func (m *deferringMail) predicate(key string) func() bool {
	m.dmMu.Lock()
	defer m.dmMu.Unlock()
	return m.predicates[key]
}

func (m *deferringMail) watchCounts() (watch, deferring int) {
	m.dmMu.Lock()
	defer m.dmMu.Unlock()
	return m.watchCalls, m.deferCalls
}

// watchOnlyMail implements only LeadMail (never DeferringWatcher) so tests
// can verify the plain Watch fallback.
type watchOnlyMail struct {
	base       *fakeMail
	mu         sync.Mutex
	watchCalls int
}

func (m *watchOnlyMail) Watch(root, key string, changed func()) func() {
	m.mu.Lock()
	m.watchCalls++
	m.mu.Unlock()
	return m.base.Watch(root, key, changed)
}

func (m *watchOnlyMail) Drain(root, key string, relation func(string) string) ([]ClaimedMail, error) {
	return m.base.Drain(root, key, relation)
}

func (m *watchOnlyMail) Return(root, key string, texts []string) error {
	return m.base.Return(root, key, texts)
}

func (m *watchOnlyMail) watchCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.watchCalls
}

func TestMailDeferringWatchInstallAndFallback(t *testing.T) {
	t.Parallel()
	t.Run("DeferringWatcher", func(t *testing.T) {
		t.Parallel()
		mail := newDeferringMail()
		timers := &debounceTimers{}
		h, _ := agentHarness(t, func(o *Options) {
			o.Mail = mail
			o.mailDebounce = debounceWindow
			o.Timer = timers.start
		})
		a, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
		aKey := h.keyOf(a)
		eventually(t, "DeferringWatcher installed", func() bool { return mail.predicate(aKey) != nil })
		watchCalls, deferCalls := mail.watchCounts()
		if watchCalls != 0 || deferCalls != 1 {
			t.Fatalf("watchCalls=%d deferCalls=%d, want 0 and 1", watchCalls, deferCalls)
		}
		if pred := mail.predicate(aKey); pred() {
			t.Fatal("predicate was true before any mail")
		}
	})
	t.Run("plain Watch fallback", func(t *testing.T) {
		t.Parallel()
		plain := &watchOnlyMail{base: newFakeMail()}
		h, _ := agentHarness(t, func(o *Options) {
			o.Mail = plain
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "worker", Tier: "small", Authority: "workdir-write"})
		aKey := h.keyOf(a)
		eventually(t, "plain Watch installed", func() bool { return plain.base.watched(aKey) })
		if got := plain.watchCount(); got != 1 {
			t.Fatalf("watchCount=%d, want 1", got)
		}
		plain.base.deliver(aKey, "fallback mail")
		steeredEventually(t, ap, "plain Watch delivered mail", []string{"fallback mail"})
	})
}

func TestMailDeferringPredicateTracksArmedAndFlushOrFire(t *testing.T) {
	t.Parallel()
	mail := newDeferringMail()
	timers := &debounceTimers{}
	h, _ := agentHarness(t, func(o *Options) {
		o.Mail = mail
		o.mailDebounce = debounceWindow
		o.Timer = timers.start
	})
	a, ap, b, _ := runningPair(t, h, mail.peekingMail)
	aKey := h.keyOf(a)
	pred := mail.predicate(aKey)
	if pred == nil {
		t.Fatal("expected WatchDeferring predicate to be installed")
	}
	if pred() {
		t.Fatal("predicate was true initially")
	}

	h.deliverPeeked(mail.peekingMail, a, aKey, b, "first")
	timers.waitStarted(t, 1)
	h.settledLoop(a)
	if !pred() {
		t.Fatal("predicate was false while child-only mail was armed")
	}

	timers.fire(t, 0)
	steeredEventually(t, ap, "first child mail steered on fire", []string{"(child) first"})
	h.settledLoop(a)
	if pred() {
		t.Fatal("predicate remained true after debounce fired")
	}

	h.deliverPeeked(mail.peekingMail, a, aKey, b, "second")
	timers.waitStarted(t, 2)
	h.settledLoop(a)
	if !pred() {
		t.Fatal("predicate was false while second debounce was armed")
	}

	mail.deliver(aKey, "[subagent] turn done")
	steeredEventually(t, ap, "flushed mail steered", []string{"(child) first", "(child) second", "[subagent] turn done"})
	h.settledLoop(a)
	if pred() {
		t.Fatal("predicate remained true after non-child flush")
	}
}

func TestMailDeferringPredicateTrueDuringPeekDecidingWindow(t *testing.T) {
	t.Parallel()
	mail := newDeferringMail()
	timers := &debounceTimers{}
	h, _ := agentHarness(t, func(o *Options) {
		o.Mail = mail
		o.mailDebounce = debounceWindow
		o.Timer = timers.start
	})
	a, _, b, _ := runningPair(t, h, mail.peekingMail)
	aKey := h.keyOf(a)
	c := h.settledLoop(a)
	pred := mail.predicate(aKey)
	if pred == nil {
		t.Fatal("expected WatchDeferring predicate to be installed")
	}

	inPeek := make(chan struct{})
	releasePeek := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releasePeek) }) }
	defer release()

	var insidePred, insideArmed, insideDeciding bool
	var peekOnce sync.Once
	mail.dmMu.Lock()
	mail.onPeek = func(key string, installedPred func() bool) {
		if key != aKey {
			return
		}
		peekOnce.Do(func() {
			insidePred = installedPred != nil && installedPred()
			insideArmed = c.mailDebounce.armed.Load()
			insideDeciding = c.mailDebounce.deciding.Load()
			close(inPeek)
			<-releasePeek
		})
	}
	mail.dmMu.Unlock()

	mail.deliverFrom(aKey, b, "child note")
	wait(t, "PeekMailSenders entered", inPeek)
	if !pred() {
		release()
		t.Fatal("predicate returned false from external goroutine during PeekMailSenders")
	}
	if c.mailDebounce.armed.Load() {
		release()
		t.Fatal("armed became true before PeekMailSenders returned")
	}
	if !c.mailDebounce.deciding.Load() {
		release()
		t.Fatal("deciding was false during PeekMailSenders")
	}
	release()

	timers.waitStarted(t, 1)
	h.settledLoop(a)
	if !insidePred || insideArmed || !insideDeciding {
		t.Fatalf("inside PeekMailSenders: pred=%v armed=%v deciding=%v, want true/false/true", insidePred, insideArmed, insideDeciding)
	}
	if c.mailDebounce.deciding.Load() {
		t.Fatal("deciding remained true after holdChildMail returned")
	}
	if !c.mailDebounce.armed.Load() || !pred() {
		t.Fatalf("after arming: armed=%v pred=%v, want true/true", c.mailDebounce.armed.Load(), pred())
	}
}

// guardedPeekMail extends peekingMail with an optional PeekMailSenders hook so
// tests can inject peek errors or assert lock-free revalidation.
type guardedPeekMail struct {
	*peekingMail
	mu       sync.Mutex
	peekHook func(root, key string) (override bool, senders []string, err error)
}

func newGuardedPeekMail() *guardedPeekMail {
	return &guardedPeekMail{peekingMail: newPeekingMail()}
}

func (m *guardedPeekMail) PeekMailSenders(root, key string) ([]string, error) {
	m.mu.Lock()
	hook := m.peekHook
	m.mu.Unlock()
	if hook != nil {
		if override, senders, err := hook(root, key); override {
			return senders, err
		}
	}
	return m.peekingMail.PeekMailSenders(root, key)
}

func (m *guardedPeekMail) deliverEnvelope(key, sender, text string, hold *CollectionMailHold) {
	enqueueFakeMail(m.fakeMail, key, sender, text, hold)
}

func TestMailDebounceRefreshHoldingMailRevalidation(t *testing.T) {
	t.Parallel()

	prepareIdleChild := func(t *testing.T, mail LeadMail, timers *debounceTimers) (*harness, *reports, string, *fakeProc, *conv) {
		t.Helper()
		h, got := agentHarness(t, func(o *Options) {
			o.Mail = mail
			o.mailDebounce = debounceWindow
			o.Timer = timers.start
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "workdir-write"})
		ap.reply("warmup")
		wstestutil.Wait(t, "child idle after warmup", func() (bool, string) {
			st := h.state(a)
			rec := h.record(a)
			return st.Status == StatusIdle && !st.Holding && !rec.TurnOpen,
				fmt.Sprintf("status=%s holding=%v turnOpen=%v", st.Status, st.Holding, rec.TurnOpen)
		})
		return h, got, a, ap, h.settledLoop(a)
	}

	t.Run("stale signal clears hold and completes turn", func(t *testing.T) {
		t.Parallel()
		mail := newGuardedPeekMail()
		timers := &debounceTimers{}
		h, got, a, _, ca := prepareIdleChild(t, mail, timers)
		rec := h.record(a)
		aKey := rec.WSKey
		wstestutil.Wait(t, "child mailbox watched", func() (bool, string) {
			return mail.watched(aKey), "watch not installed"
		})

		var probeMu sync.Mutex
		var peekRoot, peekKey string
		var unlockedInPeek bool
		mail.mu.Lock()
		mail.peekHook = func(root, key string) (bool, []string, error) {
			probeMu.Lock()
			defer probeMu.Unlock()
			peekRoot, peekKey = root, key
			cUnlocked := ca.mu.TryLock()
			if cUnlocked {
				ca.mu.Unlock()
			}
			rUnlocked := ca.r.mu.TryLock()
			if rUnlocked {
				ca.r.mu.Unlock()
			}
			unlockedInPeek = cUnlocked && rUnlocked
			return false, nil, nil
		}
		mail.mu.Unlock()
		defer func() {
			mail.mu.Lock()
			mail.peekHook = nil
			mail.mu.Unlock()
		}()

		beforeLead := len(got.lead())
		beforePeeks := mail.peekCount(aKey)
		var completeErr error
		var queuedSignal, holdingAfter, holdingShellAfter, armedAfter bool
		if !ca.do(func() {
			ca.signalMail()
			ca.reply = "finished after stale signal"
			completeErr = ca.completeTurn(TurnDone, "", ca.sendCount())
			queuedSignal = len(ca.mailC) == 1
			ca.mu.Lock()
			holdingAfter = ca.holding
			holdingShellAfter = ca.holdingShell
			ca.mu.Unlock()
			armedAfter = ca.mailDebounce.armed.Load()
		}) {
			t.Fatal("loop exited unexpectedly")
		}

		if completeErr != nil {
			t.Fatalf("completeTurn = %v", completeErr)
		}
		if holdingAfter || holdingShellAfter {
			t.Fatalf("holding=%v holdingShell=%v, want false/false", holdingAfter, holdingShellAfter)
		}
		if !queuedSignal {
			t.Fatal("refreshHolding consumed queued mailC signal")
		}
		if armedAfter {
			t.Fatal("refreshHolding armed mailDebounce")
		}
		if started, stopped := timers.counts(); started != 0 || stopped != 0 {
			t.Fatalf("debounce timers started=%d stopped=%d, want 0/0", started, stopped)
		}
		probeMu.Lock()
		peekUnlocked, rootSeen, keySeen := unlockedInPeek, peekRoot, peekKey
		probeMu.Unlock()
		if !peekUnlocked || rootSeen != rec.Root || keySeen != aKey {
			t.Fatalf("peek unlocked=%v root=%q (want %q) key=%q (want %q)", peekUnlocked, rootSeen, rec.Root, keySeen, aKey)
		}
		if mail.peekCount(aKey) <= beforePeeks {
			t.Fatalf("peekCount=%d, want > %d", mail.peekCount(aKey), beforePeeks)
		}
		leadMails := got.lead()
		if len(leadMails) != beforeLead+1 {
			t.Fatalf("lead mails = %d, want %d: %+v", len(leadMails), beforeLead+1, leadMails)
		}
		last := leadMails[len(leadMails)-1]
		if last.env.Content != "finished after stale signal" || last.env.ReplyTo != wsmailbox.ReplyIDPrefix+a {
			t.Fatalf("completion mail = %+v", last)
		}
	})

	t.Run("actual pending mail retains hold", func(t *testing.T) {
		t.Parallel()
		mail := newGuardedPeekMail()
		timers := &debounceTimers{}
		h, got, a, ap, ca := prepareIdleChild(t, mail, timers)
		aKey := h.keyOf(a)
		wstestutil.Wait(t, "child mailbox watched", func() (bool, string) {
			return mail.watched(aKey), "watch not installed"
		})

		beforeLead := len(got.lead())
		beforePeeks := mail.peekCount(aKey)
		var completeErr error
		var queuedSignal, holdingAfter, holdingShellAfter, armedAfter bool
		if !ca.do(func() {
			mail.deliverFrom(aKey, "peer-1", "real pending mail")
			ca.reply = "suppressed while mail waits"
			completeErr = ca.completeTurn(TurnDone, "", ca.sendCount())
			queuedSignal = len(ca.mailC) == 1
			ca.mu.Lock()
			holdingAfter = ca.holding
			holdingShellAfter = ca.holdingShell
			ca.mu.Unlock()
			armedAfter = ca.mailDebounce.armed.Load()
		}) {
			t.Fatal("loop exited unexpectedly")
		}

		if completeErr != nil {
			t.Fatalf("completeTurn = %v", completeErr)
		}
		if !holdingAfter || holdingShellAfter {
			t.Fatalf("holding=%v holdingShell=%v, want true/false", holdingAfter, holdingShellAfter)
		}
		if !queuedSignal || armedAfter {
			t.Fatalf("queuedSignal=%v armed=%v, want true/false", queuedSignal, armedAfter)
		}
		if started, stopped := timers.counts(); started != 0 || stopped != 0 {
			t.Fatalf("debounce timers started=%d stopped=%d, want 0/0", started, stopped)
		}
		if mail.peekCount(aKey) <= beforePeeks {
			t.Fatalf("peekCount=%d, want > %d", mail.peekCount(aKey), beforePeeks)
		}
		if len(got.lead()) != beforeLead {
			t.Fatalf("completion mail emitted despite pending mail: %+v", got.lead())
		}
		if sent := ap.nextSent(t); !strings.Contains(sent, "(peer) real pending mail") {
			t.Fatalf("next turn = %q, want real pending mail", sent)
		}
	})

	t.Run("peek error retains hold", func(t *testing.T) {
		t.Parallel()
		mail := newGuardedPeekMail()
		timers := &debounceTimers{}
		h, got, a, _, ca := prepareIdleChild(t, mail, timers)
		aKey := h.keyOf(a)
		wstestutil.Wait(t, "child mailbox watched", func() (bool, string) {
			return mail.watched(aKey), "watch not installed"
		})
		mail.mu.Lock()
		mail.peekHook = func(string, string) (bool, []string, error) {
			return true, nil, errors.New("peek failed")
		}
		mail.mu.Unlock()
		defer func() {
			mail.mu.Lock()
			mail.peekHook = nil
			mail.mu.Unlock()
		}()

		beforeLead := len(got.lead())
		var completeErr error
		var queuedSignal, holdingAfter bool
		if !ca.do(func() {
			ca.signalMail()
			ca.reply = "held on peek error"
			completeErr = ca.completeTurn(TurnDone, "", ca.sendCount())
			queuedSignal = len(ca.mailC) == 1
			ca.mu.Lock()
			holdingAfter = ca.holding
			ca.mu.Unlock()
		}) {
			t.Fatal("loop exited unexpectedly")
		}
		if completeErr != nil || !holdingAfter || !queuedSignal || len(got.lead()) != beforeLead {
			t.Fatalf("err=%v holding=%v queued=%v leads=%d (want %d)", completeErr, holdingAfter, queuedSignal, len(got.lead()), beforeLead)
		}
	})

	t.Run("unpeekable mail retains hold", func(t *testing.T) {
		t.Parallel()
		plain := &watchOnlyMail{base: newFakeMail()}
		timers := &debounceTimers{}
		h, got, a, _, ca := prepareIdleChild(t, plain, timers)
		aKey := h.keyOf(a)
		wstestutil.Wait(t, "child mailbox watched", func() (bool, string) {
			return plain.base.watched(aKey), "watch not installed"
		})

		beforeLead := len(got.lead())
		var completeErr error
		var queuedSignal, holdingAfter bool
		if !ca.do(func() {
			ca.signalMail()
			ca.reply = "held on unpeekable mail"
			completeErr = ca.completeTurn(TurnDone, "", ca.sendCount())
			queuedSignal = len(ca.mailC) == 1
			ca.mu.Lock()
			holdingAfter = ca.holding
			ca.mu.Unlock()
		}) {
			t.Fatal("loop exited unexpectedly")
		}
		if completeErr != nil || !holdingAfter || !queuedSignal || len(got.lead()) != beforeLead {
			t.Fatalf("err=%v holding=%v queued=%v leads=%d (want %d)", completeErr, holdingAfter, queuedSignal, len(got.lead()), beforeLead)
		}
	})

	t.Run("armed debounce and rec.Mail retain hold without peeking or early flush", func(t *testing.T) {
		t.Parallel()
		mail := newGuardedPeekMail()
		timers := &debounceTimers{}
		h, got := agentHarness(t, func(o *Options) {
			o.Mail = mail
			o.mailDebounce = debounceWindow
			o.Timer = timers.start
		})
		a, b := settledPair(t, h)
		aKey := h.keyOf(a)
		wstestutil.Wait(t, "a mailbox watched", func() (bool, string) {
			return mail.watched(aKey), "watch not installed"
		})
		h.deliverPeeked(mail.peekingMail, a, aKey, b, "late note")
		timers.waitStarted(t, 1)
		ca := h.settledLoop(a)

		beforeLead := len(got.lead())
		beforePeeks := mail.peekCount(aKey)
		beforeDrains := mail.drainCount()
		var completeErr error
		var peeksAfterArmed int
		var holdingAfter, armedAfter bool
		if !ca.do(func() {
			ca.signalMail()
			ca.reply = "held while debounce armed"
			completeErr = ca.completeTurn(TurnDone, "", ca.sendCount())
			peeksAfterArmed = mail.peekCount(aKey)
			ca.mu.Lock()
			holdingAfter = ca.holding
			ca.mu.Unlock()
			armedAfter = ca.mailDebounce.armed.Load()
		}) {
			t.Fatal("loop exited unexpectedly")
		}
		h.settledLoop(a)
		if completeErr != nil || !holdingAfter || !armedAfter {
			t.Fatalf("err=%v holding=%v armed=%v", completeErr, holdingAfter, armedAfter)
		}
		if peeksAfterArmed != beforePeeks {
			t.Fatalf("armed debounce called PeekMailSenders: %d -> %d", beforePeeks, peeksAfterArmed)
		}
		if mail.drainCount() != beforeDrains {
			t.Fatalf("armed debounce granted early flush: drains %d -> %d", beforeDrains, mail.drainCount())
		}
		if _, stopped := timers.counts(); stopped != 0 {
			t.Fatalf("debounce timer stopped unexpectedly: %d", stopped)
		}
		if waiting := mail.waiting(aKey); !slices.Equal(waiting, []string{"late note"}) {
			t.Fatalf("waiting mail = %q, want [late note]", waiting)
		}
		if len(got.lead()) != beforeLead {
			t.Fatalf("completion mail emitted while armed: %+v", got.lead())
		}

		// Disarm debounce and verify held rec.Mail also retains hold without peeking.
		var beforeRecMailPeeks, peeksAfterRecMail int
		if !ca.do(func() {
			ca.stopMailDebounce()
			ca.update(func(rec *Record) { rec.Mail = []string{"queued in record"} })
			beforeRecMailPeeks = mail.peekCount(aKey)
			ca.signalMail()
			ca.reply = "held while rec.Mail present"
			completeErr = ca.completeTurn(TurnDone, "", ca.sendCount())
			peeksAfterRecMail = mail.peekCount(aKey)
			ca.mu.Lock()
			holdingAfter = ca.holding
			ca.mu.Unlock()
		}) {
			t.Fatal("loop exited unexpectedly")
		}
		if completeErr != nil || !holdingAfter {
			t.Fatalf("rec.Mail err=%v holding=%v", completeErr, holdingAfter)
		}
		if peeksAfterRecMail != beforeRecMailPeeks {
			t.Fatalf("rec.Mail called PeekMailSenders: %d -> %d", beforeRecMailPeeks, peeksAfterRecMail)
		}
		if len(got.lead()) != beforeLead {
			t.Fatalf("completion mail emitted while rec.Mail present: %+v", got.lead())
		}
	})
}
