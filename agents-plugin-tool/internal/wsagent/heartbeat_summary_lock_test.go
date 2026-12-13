package wsagent

import (
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// lockSeamClock is a race-safe settable clock for the summary lock seams.
type lockSeamClock struct{ ns atomic.Int64 }

func newLockSeamClock(at time.Time) *lockSeamClock {
	k := &lockSeamClock{}
	k.ns.Store(at.UnixNano())
	return k
}

func (k *lockSeamClock) now() time.Time { return time.Unix(0, k.ns.Load()).UTC() }

func (k *lockSeamClock) advance(d time.Duration) { k.ns.Add(int64(d)) }

// ringStall parks a liveWriter's ring append inside withOwner, so the
// session's registration flock, summary lock, and slot owner lock stay held
// until release.
type ringStall struct {
	entered     chan struct{}
	release     chan struct{}
	enterOnce   sync.Once
	releaseOnce sync.Once
}

func newRingStall(t *testing.T) *ringStall {
	s := &ringStall{entered: make(chan struct{}), release: make(chan struct{})}
	// A failed assertion must not leave the stalled writer parked.
	t.Cleanup(s.open)
	return s
}

func (s *ringStall) append(dir string, entries []wslive.RingEntry) (int, error) {
	s.enterOnce.Do(func() { close(s.entered) })
	<-s.release
	return wslive.AppendRingN(dir, entries)
}

func (s *ringStall) open() { s.releaseOnce.Do(func() { close(s.release) }) }

// awaitLockSeam fails unless ch closes promptly; it bounds a wait, it does not
// pace the test.
func awaitLockSeam(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	wstestutil.WaitSignal(t, what, ch)
}

// stillBlocked observes a competing operation after its call-boundary signal
// while the writer is known to hold the relevant lock. The lock APIs expose no
// acquisition callback; this window samples an illegal bypass, not scheduler
// completion. Callers release the writer and join the competitor even on failure.
func stillBlocked(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatalf("%s bypassed an active fence", what)
	// testwait:allow observe lock bypass with writer held and contender at call boundary; cleanup releases then joins both
	case <-time.After(100 * time.Millisecond):
	}
}

func startLockSeamDaemon(t *testing.T, dir string) *wsdashboard.Daemon {
	t.Helper()
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Port: 0, Sessions: leadSessions{}, PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// newLockSeamLead builds a hosted lead conversation the way startConvWith
// wires its summary writer, without a loop, and writes its hosted row.
func newLockSeamLead(t *testing.T, r *Runner, id string) *conv {
	t.Helper()
	rec := Record{ReplyID: id, Root: t.TempDir(), Backend: BackendPi, Lead: true, HostPID: 4242}
	c := &conv{r: r, rec: rec}
	c.live = newLiveWriter(wsdashboard.SessionDir(r.opts.Dir, id), id, rec.Backend, r.opts.Now, io.Discard)
	c.live.owner = c.lockSummaryWriter
	r.setSummaryOwner(id, c)
	if !c.writeRegistration() {
		t.Fatalf("%s: hosted registration not written", id)
	}
	return c
}

func openLockSeamSlot(t *testing.T, d *wsdashboard.Daemon, c *conv) wsdashboard.HostedSlot {
	t.Helper()
	slot, ok := d.OpenHostedSlot(wsdashboard.SessionDir(c.r.opts.Dir, c.rec.ReplyID))
	if !ok {
		t.Fatalf("%s: hosted slot refused", c.rec.ReplyID)
	}
	c.live.setSlot(slot)
	return slot
}

// startStalledRingWrite runs one ring append of c's writer on its own
// goroutine and returns once it is parked inside withOwner. done closes when
// the write returns; *appended is its result, readable after done.
func startStalledRingWrite(t *testing.T, c *conv, stall *ringStall) (done chan struct{}, appended *bool) {
	t.Helper()
	c.live.appendRing = stall.append
	done, appended = make(chan struct{}), new(bool)
	res := wslive.Result{Ring: []wslive.RingEntry{{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "stalled ring append"}}}
	go func() {
		defer close(done)
		*appended = c.live.write(res, nil, "test", false)
	}()
	// Registered after the slot cleanups, so it runs first: a failed test
	// lets the parked write finish before its slot closes.
	t.Cleanup(func() {
		stall.open()
		awaitLockSeam(t, done, "stalled ring writer cleanup after release")
	})
	awaitLockSeam(t, stall.entered, c.rec.ReplyID+" ring append reaching its stall")
	return done, appended
}

// TestStalledRingWriteDoesNotBlockAnotherHostedSession is Verification (a)
// on the real daemon slot (Trap D): one session's ring I/O, held under its
// registration flock, its per-reply-id summary lock, and its daemon slot
// owner lock, must not stall another session's snapshot write, its slot
// publish, or its registration heartbeat.
func TestStalledRingWriteDoesNotBlockAnotherHostedSession(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	clock := newLockSeamClock(time.Unix(1000, 0))
	r := NewRunner(Options{Dir: base, Now: clock.now, Log: io.Discard})
	d := startLockSeamDaemon(t, base)

	a := newLockSeamLead(t, r, "lockalpha")
	b := newLockSeamLead(t, r, "lockbeta")
	openLockSeamSlot(t, d, a)
	t.Cleanup(a.live.closeSlot)
	slotB := openLockSeamSlot(t, d, b)
	t.Cleanup(b.live.closeSlot)
	r.mu.Lock()
	r.convs[a.rec.ReplyID] = a
	r.convs[b.rec.ReplyID] = b
	r.mu.Unlock()

	var bWrites atomic.Int32
	b.live.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
		err := writeFileAtomic(path, raw, mode)
		if err == nil {
			bWrites.Add(1)
		}
		return err
	}

	stall := newRingStall(t)
	aDone, aAppended := startStalledRingWrite(t, a, stall)

	// B's hosted snapshot write: summary lock, slot owner lock, and publish.
	snapDone := make(chan struct{})
	go func() {
		defer close(snapDone)
		b.live.heartbeatSnapshot()
	}()
	awaitLockSeam(t, snapDone, "lockbeta snapshot write while lockalpha's ring append is stalled")
	if bWrites.Load() != 1 {
		t.Fatalf("lockbeta snapshot writes = %d, want 1 (ownership refused while another session wrote)", bWrites.Load())
	}

	// The daemon slot publish takes only the brief daemon-wide mutex.
	publishDone := make(chan struct{})
	go func() {
		defer close(publishDone)
		slotB.Publish(wslive.Snapshot{SchemaVersion: 1, Adapter: BackendPi, UpdatedAt: clock.now().UnixMilli()})
	}()
	awaitLockSeam(t, publishDone, "lockbeta slot publish while lockalpha's ring append is stalled")

	stall.open()
	awaitLockSeam(t, aDone, "lockalpha ring append after release")
	if !*aAppended {
		t.Fatal("lockalpha ring append reported no change")
	}
}

// TestHostedSlotTakeoverWaitsForStalledRingWrite pins the per-session slot
// owner lock (Trap D) as still fencing a takeover of the same session: the
// takeover waits for the stalled write, and the replaced generation is
// refused afterwards.
func TestHostedSlotTakeoverWaitsForStalledRingWrite(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	clock := newLockSeamClock(time.Unix(1000, 0))
	r := NewRunner(Options{Dir: base, Now: clock.now, Log: io.Discard})
	d := startLockSeamDaemon(t, base)

	a := newLockSeamLead(t, r, "lockalpha")
	first := openLockSeamSlot(t, d, a)
	t.Cleanup(a.live.closeSlot)

	stall := newRingStall(t)
	aDone, aAppended := startStalledRingWrite(t, a, stall)

	taken := make(chan struct{})
	entering := make(chan struct{})
	var second wsdashboard.HostedSlot
	go func() {
		defer close(taken)
		close(entering)
		second, _ = d.OpenHostedSlot(wsdashboard.SessionDir(base, a.rec.ReplyID))
	}()
	t.Cleanup(func() {
		stall.open()
		awaitLockSeam(t, taken, "takeover cleanup after writer release")
		if second != nil {
			second.Close()
		}
	})
	awaitLockSeam(t, entering, "takeover reaching OpenHostedSlot")
	stillBlocked(t, taken, "takeover of lockalpha during its stalled ring append")

	stall.open()
	awaitLockSeam(t, aDone, "lockalpha ring append after release")
	if !*aAppended {
		t.Fatal("lockalpha ring append reported no change")
	}
	awaitLockSeam(t, taken, "takeover of lockalpha after its ring append returned")
	if second == nil {
		t.Fatal("takeover refused")
	}

	if release, ok := first.(wsdashboard.LiveSlotOwner).LockOwner(); ok {
		release()
		t.Fatal("replaced generation still admitted as slot owner")
	}
	release, ok := second.(wsdashboard.LiveSlotOwner).LockOwner()
	if !ok {
		t.Fatal("new generation not admitted as slot owner")
	}
	release()
}

// TestSummaryOwnerRolloverWaitsForHeldWriter pins the per-reply-id summary
// lock across conversation generations: a newer generation of the same
// session takes ownership only after the older writer releases, the older
// one is refused afterwards, and another session's owner change never waits
// on it.
func TestSummaryOwnerRolloverWaitsForHeldWriter(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	clock := newLockSeamClock(time.Unix(1000, 0))
	r := NewRunner(Options{Dir: base, Now: clock.now, Log: io.Discard})

	c1 := newLockSeamLead(t, r, "lockalpha")
	release1, ok := c1.lockSummaryWriter()
	if !ok {
		t.Fatal("generation 1 not admitted as summary writer")
	}
	released := false
	defer func() {
		if !released {
			release1()
			released = true
		}
	}()

	// Another session's owner change takes only the brief map guard.
	other := &conv{r: r, rec: Record{ReplyID: "lockbeta", Backend: BackendPi, Lead: true, HostPID: 4242}}
	otherDone := make(chan struct{})
	go func() {
		defer close(otherDone)
		r.setSummaryOwner("lockbeta", other)
	}()
	awaitLockSeam(t, otherDone, "lockbeta owner change while lockalpha's writer is held")

	c2 := &conv{r: r, rec: c1.rec}
	swapped := make(chan struct{})
	entering := make(chan struct{})
	go func() {
		defer close(swapped)
		close(entering)
		r.setSummaryOwner(c1.rec.ReplyID, c2)
	}()
	t.Cleanup(func() {
		if !released {
			release1()
			released = true
		}
		awaitLockSeam(t, swapped, "owner rollover cleanup after writer release")
	})
	awaitLockSeam(t, entering, "rollover reaching setSummaryOwner")
	stillBlocked(t, swapped, "generation 2 owner change of lockalpha while generation 1 writes")
	// A regressed contender could retain the map guard while awaiting the
	// writer. Never block this test on that guard with release1 still held.
	var owner *conv
	wstestutil.Wait(t, "summary map readable while writer held", func() (bool, string) {
		if !r.summaryMu.TryLock() {
			return false, "summary map guard held by contender"
		}
		owner = r.summaryOwners[c1.rec.ReplyID]
		r.summaryMu.Unlock()
		return true, "summary owner sampled"
	})
	if owner != c1 {
		t.Fatal("summary owner changed under a held writer")
	}

	release1()
	released = true
	awaitLockSeam(t, swapped, "generation 2 owner change after generation 1 released")

	if release, ok := c1.lockSummaryWriter(); ok {
		release()
		t.Fatal("generation 1 still admitted as summary writer after rollover")
	}
	release2, ok := c2.lockSummaryWriter()
	if !ok {
		t.Fatal("generation 2 not admitted as summary writer")
	}
	release2()
}
