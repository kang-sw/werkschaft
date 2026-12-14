package mcp

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

type peekTestQueueHold struct {
	held atomic.Bool
}

func (h *peekTestQueueHold) Enqueued()         {}
func (h *peekTestQueueHold) Held() bool        { return h.held.Load() }
func (h *peekTestQueueHold) HoldGroup() string { return "" }
func (h *peekTestQueueHold) Removed()          {}

func TestLeadMailboxPeekMailSendersClaimsNothing(t *testing.T) {
	setupMailboxTestEnv(t)
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	mail := NewLeadMailbox(stateDir)
	defer mail.server.Close()

	// Append slightly out of SentAt order to verify stable SentAt sorting matches Drain.
	envelopes := []wsmailbox.Envelope{
		{From: "id:senderfrom", Content: "from id", SentAt: "2026-12-14T10:00:02Z"},
		{ReplyTo: "id:senderreply", Content: "from replyto", SentAt: "2026-12-14T10:00:01Z"},
		{From: "id:remote-abcd1234", Content: "from remote", SentAt: "2026-12-14T10:00:03Z"},
		{From: "worker@machine", Content: "from slug", SentAt: "2026-12-14T10:00:04Z"},
		{Label: "agent:childone", Content: "completion", SentAt: "2026-12-14T10:00:05Z"},
	}
	if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
		replyID := wsmailbox.ReplyID(key)
		for _, env := range envelopes {
			store.Queues = wsmailbox.AppendQueue(store.Queues, replyID, env)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	got, err := mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("PeekMailSenders: %v", err)
	}
	want := []string{"senderreply", "senderfrom", "", "", ""}
	if !slices.Equal(got, want) {
		t.Fatalf("PeekMailSenders = %q, want %q", got, want)
	}

	// Second peek sees the exact same entries; nothing was claimed or recorded in history.
	again, err := mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("second PeekMailSenders: %v", err)
	}
	if !slices.Equal(again, want) {
		t.Fatalf("second PeekMailSenders = %q, want %q", again, want)
	}
	history, err := readMailboxHistory("", key)
	if err != nil {
		t.Fatalf("readMailboxHistory: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("PeekMailSenders wrote history: %+v", history)
	}

	claimed, err := mail.Drain(root, key, nil)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if len(claimed) != len(want) {
		t.Fatalf("Drain count = %d, want %d", len(claimed), len(want))
	}
	if claimed[0].Sender != got[0] || claimed[1].Sender != got[1] || claimed[4].Sender != "" {
		t.Fatalf("Drain senders = [%q %q ... %q], want [%q %q ... %q]", claimed[0].Sender, claimed[1].Sender, claimed[4].Sender, got[0], got[1], "")
	}
	wantBodies := []string{"from replyto", "from id", "from remote", "from slug", "completion"}
	for i, body := range wantBodies {
		if !strings.Contains(claimed[i].Text, body) {
			t.Fatalf("claimed[%d].Text = %q, want substring %q", i, claimed[i].Text, body)
		}
	}

	afterDrain, err := mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("PeekMailSenders after Drain: %v", err)
	}
	if len(afterDrain) != 0 {
		t.Fatalf("PeekMailSenders after Drain = %q, want empty", afterDrain)
	}
}

func TestLeadMailboxPeekSkipsHeldEntries(t *testing.T) {
	setupMailboxTestEnv(t)
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })

	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	mail := NewLeadMailbox(stateDir)
	defer mail.server.Close()

	hold := &peekTestQueueHold{}
	hold.held.Store(true)
	replyID := wsmailbox.ReplyID(key)
	store := mail.server.mailboxPaths().Store()
	if err := store.Update("enqueue", func(tx *wsmailbox.Tx) error {
		if err := tx.Enqueue("", replyID, wsmailbox.Envelope{From: "id:heldsender", Content: "held", SentAt: "2026-12-14T10:00:01Z"}, hold); err != nil {
			return err
		}
		return tx.Enqueue("", replyID, wsmailbox.Envelope{From: "id:visiblesender", Content: "visible", SentAt: "2026-12-14T10:00:02Z"}, nil)
	}); err != nil {
		t.Fatal(err)
	}

	got, err := mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("PeekMailSenders while held: %v", err)
	}
	if !slices.Equal(got, []string{"visiblesender"}) {
		t.Fatalf("PeekMailSenders while held = %q, want [visiblesender]", got)
	}

	hold.held.Store(false)
	got, err = mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("PeekMailSenders after release: %v", err)
	}
	if !slices.Equal(got, []string{"heldsender", "visiblesender"}) {
		t.Fatalf("PeekMailSenders after release = %q, want [heldsender visiblesender]", got)
	}

	claimed, err := mail.Drain(root, key, nil)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if len(claimed) != 2 || claimed[0].Sender != "heldsender" || claimed[1].Sender != "visiblesender" {
		t.Fatalf("Drain after release = %+v", claimed)
	}
}

func TestLeadMailboxWatchWakesDuringPauseWithoutClaim(t *testing.T) {
	for _, kind := range []string{"wake", "nudge"} {
		t.Run(kind, func(t *testing.T) {
			setupMailboxTestEnv(t)
			stateDir, err := wsdashboard.Dir("")
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			initGit(t, root)
			key, err := NewAgentKeyStore().MintLead(root)
			if err != nil {
				t.Fatal(err)
			}
			mail := NewLeadMailbox(stateDir)
			defer mail.server.Close()
			mail.wake = &wswake.Hub{}

			if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
				store.Queues = wsmailbox.AppendQueue(store.Queues, wsmailbox.ReplyID(key), wsmailbox.Envelope{From: "id:childone", Content: "first", SentAt: "2026-12-14T10:00:01Z"})
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			var calls atomic.Int32
			firstSignal := make(chan struct{})
			secondSignal := make(chan struct{})
			// The conversation defers (an armed child-mail debounce), so a wake
			// ends the backoff; a plain Watch would keep waiting it out.
			stop := mail.WatchDeferring(root, key, func() {
				// Intentionally do not drain: simulates debouncing child-only mail.
				switch calls.Add(1) {
				case 1:
					close(firstSignal)
				case 2:
					close(secondSignal)
				}
			}, func() bool { return true })
			defer stop()

			wstestutil.WaitSignal(t, "first changed callback", firstSignal)

			if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
				store.Queues = wsmailbox.AppendQueue(store.Queues, wsmailbox.ReplyID(key), wsmailbox.Envelope{From: "id:peerone", Content: "second", SentAt: "2026-12-14T10:00:02Z"})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if kind == "wake" {
				mail.wake.Wake()
			} else {
				mail.wake.Nudge()
			}

			wstestutil.WaitSignal(t, "second changed callback during pause", secondSignal)
		})
	}
}

func TestLeadMailboxWatchKeepsWakeFiredInChangedPausegap(t *testing.T) {
	setupMailboxTestEnv(t)
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	mail := NewLeadMailbox(stateDir)
	defer mail.server.Close()
	mail.wake = &wswake.Hub{}

	if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
		store.Queues = wsmailbox.AppendQueue(store.Queues, wsmailbox.ReplyID(key), wsmailbox.Envelope{From: "id:childone", Content: "first", SentAt: "2026-12-14T10:00:01Z"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	secondSignal := make(chan struct{})
	stop := mail.WatchDeferring(root, key, func() {
		switch calls.Add(1) {
		case 1:
			// Fire wake inside changed() itself (after changed starts, before pause),
			// leaving mail unclaimed so only the buffered hub signal rescues pause.
			mail.wake.Wake()
		case 2:
			close(secondSignal)
		}
	}, func() bool { return true })
	defer stop()

	wstestutil.WaitSignal(t, "second changed callback after changed->pause gap wake", secondSignal)
}

// fakePauseClock drives a LeadMailbox watch's backoff by hand through its
// pauseNow and pauseTimer seams. armed reports each timer the backoff arms,
// with its duration, so a test knows the watch entered a backoff (or armed
// a trailing recheck) before it moves the clock.
type fakePauseClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakePauseTimer
	armed  chan time.Duration
}

type fakePauseTimer struct {
	at      time.Time
	c       chan time.Time
	stopped bool
}

func (c *fakePauseClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakePauseClock) Timer(d time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	t := &fakePauseTimer{at: c.now.Add(d), c: make(chan time.Time, 1)}
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	c.armed <- d
	return t.c, func() {
		c.mu.Lock()
		t.stopped = true
		c.mu.Unlock()
	}
}

// Advance moves the clock by d and fires every live timer now due.
func (c *fakePauseClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	kept := c.timers[:0]
	for _, t := range c.timers {
		switch {
		case t.stopped:
		case !t.at.After(c.now):
			t.c <- c.now
		default:
			kept = append(kept, t)
		}
	}
	c.timers = kept
}

// recvPaced receives one value from ch within the default CI-scaled budget.
func recvPaced[T any](t *testing.T, condition string, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case v := <-ch:
		return v
	case <-timer.C:
		t.Fatalf("%s: not received", condition)
	}
	var zero T
	return zero
}

// pacedWatchFixture is a hosted lead whose mailbox holds one message no
// callback claims, watched with a fake backoff clock and a private hub.
type pacedWatchFixture struct {
	mail  *LeadMailbox
	root  string
	key   string
	clock *fakePauseClock
	wakes chan bool // pauseWakeHook's honored, one per consumed wake
	calls chan int  // the changed callback's call count, one per call
	count atomic.Int32
}

func newPacedWatchFixture(t *testing.T) *pacedWatchFixture {
	t.Helper()
	setupMailboxTestEnv(t)
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	mail := NewLeadMailbox(stateDir)
	t.Cleanup(func() { mail.server.Close() })
	mail.wake = &wswake.Hub{}
	f := &pacedWatchFixture{
		mail:  mail,
		root:  root,
		key:   key,
		clock: &fakePauseClock{now: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC), armed: make(chan time.Duration, 64)},
		wakes: make(chan bool, 64),
		calls: make(chan int, 64),
	}
	mail.pauseNow, mail.pauseTimer = f.clock.Now, f.clock.Timer
	mail.pauseWakeHook = func(honored bool) { f.wakes <- honored }
	if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
		store.Queues = wsmailbox.AppendQueue(store.Queues, wsmailbox.ReplyID(key), wsmailbox.Envelope{From: "id:childone", Content: "held", SentAt: "2026-12-14T10:00:01Z"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// changed is a callback that leaves the mail queued, as a debounce or a
// hidden lead does, and reports each call; inside, when set, runs first.
func (f *pacedWatchFixture) changed(inside func()) func() {
	return func() {
		if inside != nil {
			inside()
		}
		f.calls <- int(f.count.Add(1))
	}
}

// waitBackoff waits for the changed call numbered n and the backoff the
// watch enters after it.
func (f *pacedWatchFixture) waitBackoff(t *testing.T, n int) {
	t.Helper()
	if got := recvPaced(t, "changed call", f.calls); got != n {
		t.Fatalf("changed call %d, want %d", got, n)
	}
	if d := recvPaced(t, "backoff armed", f.clock.armed); d != leadMailRetryBackoff {
		t.Fatalf("armed %v after changed call %d, want the %v backoff", d, n, leadMailRetryBackoff)
	}
}

func (f *pacedWatchFixture) wantWake(t *testing.T, honored bool) {
	t.Helper()
	if got := recvPaced(t, "wake consumed", f.wakes); got != honored {
		t.Fatalf("wake honored = %v, want %v", got, honored)
	}
}

func (f *pacedWatchFixture) wantCalls(t *testing.T, n int) {
	t.Helper()
	if got := int(f.count.Load()); got != n {
		t.Fatalf("changed calls = %d, want %d", got, n)
	}
}

// TestLeadMailboxWatchHiddenLeadKeepsBackoffUnderWakeBursts: a watch whose
// conversation cannot claim (plain Watch, or deferring false, as a hidden
// lead's) consumes every daemon-wide Wake and Nudge without a recheck, and
// looks again only once the full retry backoff ends.
func TestLeadMailboxWatchHiddenLeadKeepsBackoffUnderWakeBursts(t *testing.T) {
	for _, mode := range []string{"watch", "deferring-false"} {
		t.Run(mode, func(t *testing.T) {
			f := newPacedWatchFixture(t)
			var stop func()
			if mode == "watch" {
				stop = f.mail.Watch(f.root, f.key, f.changed(nil))
			} else {
				stop = f.mail.WatchDeferring(f.root, f.key, f.changed(nil), func() bool { return false })
			}
			defer stop()
			f.waitBackoff(t, 1)
			for i := 0; i < 6; i++ {
				if i%2 == 0 {
					f.mail.wake.Wake()
				} else {
					f.mail.wake.Nudge()
				}
				f.wantWake(t, false)
			}
			f.wantCalls(t, 1)
			f.clock.Advance(leadMailRetryBackoff - time.Millisecond)
			f.mail.wake.Wake()
			f.wantWake(t, false)
			f.wantCalls(t, 1)
			f.clock.Advance(time.Millisecond)
			f.waitBackoff(t, 2)
			f.wantCalls(t, 2)
		})
	}
}

// TestLeadMailboxWatchDeferringPacesWakes: while the conversation defers, a
// wake ends the backoff at once when WakeNudgeInterval has passed since the
// last wake-driven recheck, and a wake inside the interval waits for one
// trailing recheck at its end, which later wakes in the window join.
func TestLeadMailboxWatchDeferringPacesWakes(t *testing.T) {
	f := newPacedWatchFixture(t)
	stop := f.mail.WatchDeferring(f.root, f.key, f.changed(nil), func() bool { return true })
	defer stop()
	f.waitBackoff(t, 1)

	// Leading edge: the first wake rechecks at once.
	f.mail.wake.Wake()
	f.wantWake(t, true)
	f.waitBackoff(t, 2)

	// Inside the interval: a trailing recheck for its remainder.
	f.mail.wake.Nudge()
	f.wantWake(t, true)
	if d := recvPaced(t, "trailing recheck armed", f.clock.armed); d != wsmailbox.WakeNudgeInterval {
		t.Fatalf("trailing recheck armed for %v, want %v", d, wsmailbox.WakeNudgeInterval)
	}
	// Not consumed: the armed trailing recheck covers it, and the drain
	// before the next changed call takes it.
	f.mail.wake.Wake()
	f.wantCalls(t, 2)
	f.clock.Advance(wsmailbox.WakeNudgeInterval - time.Millisecond)
	f.wantCalls(t, 2)
	f.clock.Advance(time.Millisecond)
	f.waitBackoff(t, 3)
	f.wantCalls(t, 3)

	// The trailing recheck counts as the last wake-driven one: a wake right
	// after it waits for the next interval's end too.
	f.mail.wake.Nudge()
	f.wantWake(t, true)
	if d := recvPaced(t, "second trailing recheck armed", f.clock.armed); d != wsmailbox.WakeNudgeInterval {
		t.Fatalf("second trailing recheck armed for %v, want %v", d, wsmailbox.WakeNudgeInterval)
	}
	f.clock.Advance(wsmailbox.WakeNudgeInterval)
	f.waitBackoff(t, 4)

	// A full interval later the leading edge is immediate again.
	f.clock.Advance(wsmailbox.WakeNudgeInterval)
	f.mail.wake.Nudge()
	f.wantWake(t, true)
	f.waitBackoff(t, 5)
}

// TestLeadMailboxWatchDeferringAsksAtWakeTime: deferring is asked when each
// wake arrives, not when the backoff starts, so a wake before the
// conversation decides to defer (the holdChildMail window) is ignored and
// one after it is honored within the same backoff.
func TestLeadMailboxWatchDeferringAsksAtWakeTime(t *testing.T) {
	f := newPacedWatchFixture(t)
	var deferring atomic.Bool
	stop := f.mail.WatchDeferring(f.root, f.key, f.changed(nil), deferring.Load)
	defer stop()
	f.waitBackoff(t, 1)
	f.mail.wake.Wake()
	f.wantWake(t, false)
	f.wantCalls(t, 1)
	deferring.Store(true)
	f.mail.wake.Nudge()
	f.wantWake(t, true)
	f.waitBackoff(t, 2)
}

// TestLeadMailboxWatchIgnoresGapWakeWhenNotDeferring: a wake fired inside
// changed stays buffered into the backoff, which consumes it but, with the
// conversation not deferring, keeps waiting out the retry backoff.
func TestLeadMailboxWatchIgnoresGapWakeWhenNotDeferring(t *testing.T) {
	f := newPacedWatchFixture(t)
	first := true
	stop := f.mail.WatchDeferring(f.root, f.key, f.changed(func() {
		if first {
			first = false
			f.mail.wake.Wake()
		}
	}), func() bool { return false })
	defer stop()
	f.waitBackoff(t, 1)
	f.wantWake(t, false)
	f.wantCalls(t, 1)
	f.clock.Advance(leadMailRetryBackoff)
	f.waitBackoff(t, 2)
}
