package wsagent

import (
	"io"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestConvLifecycleMirrorConcurrentReaders pins the closed/hidden mirror
// invariant: production writers change the plain fields only under c.mu
// through setStatus (which syncs the mirrors), and the loop readers
// mailChanged, steersMail, canKick and wantAwake load the mirrors without
// holding c.mu. The model phase forces that writer/reader overlap on a
// quiescent conv (no loop goroutine; turn, proc and rec never change while
// the phases run, so the only fields in contention are closed/hidden and
// their mirrors). Reverting any of the four readers to the plain fields
// makes the race detector fail this test. The SetHidden phase exercises
// the real Runner.SetHidden path, which serializes on the conversation
// loop via act.
func TestConvLifecycleMirrorConcurrentReaders(t *testing.T) {
	t.Run("model setStatus writer against loop readers", func(t *testing.T) {
		mail := &lifecycleMirrorMail{}
		c := newLifecycleMirrorConv(t, mail)
		setClosed := func(closed bool) { c.setStatus(func() { c.closed = closed }) }
		setHidden := func(hidden bool) { c.setStatus(func() { c.hidden = hidden }) }
		drains := func() int64 { return mail.drains.Load() }

		// Turn running with a steerable process: steersMail and wantAwake
		// are positive while open; canKick is gated by the running turn.
		if !c.steersMail() {
			t.Fatal("open turn with steerable proc: steersMail() = false, want true")
		}
		if !c.wantAwake() {
			t.Fatal("open turn: wantAwake() = false, want true")
		}
		if c.canKick() {
			t.Fatal("running turn: canKick() = true, want false")
		}
		before := drains()
		c.mailChanged()
		if drains() != before+1 {
			t.Fatal("open: mailChanged did not drain the mailbox")
		}

		// Hidden alone gates mail and steers, but not wantAwake (closed
		// is its only lifecycle gate).
		setHidden(true)
		if c.steersMail() {
			t.Fatal("hidden: steersMail() = true, want false")
		}
		if !c.wantAwake() {
			t.Fatal("hidden but open turn: wantAwake() = false, want true")
		}
		before = drains()
		c.mailChanged()
		if drains() != before {
			t.Fatal("hidden: mailChanged drained the mailbox")
		}
		setHidden(false)

		// Closed alone gates every reader.
		setClosed(true)
		if c.steersMail() {
			t.Fatal("closed: steersMail() = true, want false")
		}
		if c.wantAwake() {
			t.Fatal("closed: wantAwake() = true, want false")
		}
		if c.canKick() {
			t.Fatal("closed: canKick() = true, want false")
		}
		before = drains()
		c.mailChanged()
		if drains() != before {
			t.Fatal("closed: mailChanged drained the mailbox")
		}
		setClosed(false)

		// Concurrent overlap with the turn running: steersMail passes
		// every early condition up to the mirrors, and canKick reaches
		// its final mirror expression (all earlier gates pass: no latch
		// or barrier, no board route, a stored harness is accepted, a
		// process is present) before the turn gate stops it.
		lifecycleMirrorRacePhase(t, c)

		setHidden(false)
		setClosed(false)
		if !c.steersMail() || !c.wantAwake() {
			t.Fatal("restored open turn: steersMail/wantAwake not positive")
		}
		if c.closedMirror.Load() || c.hiddenMirror.Load() {
			t.Fatal("restored open turn: mirrors not synced open")
		}

		// No turn running: canKick becomes positive while open and is
		// gated by hidden and by closed; wantAwake stays negative for
		// lack of a turn.
		c.setStatus(func() { c.turn = false })
		if !c.canKick() {
			t.Fatal("open idle conv: canKick() = false, want true")
		}
		if c.steersMail() {
			t.Fatal("no turn: steersMail() = true, want false")
		}
		if c.wantAwake() {
			t.Fatal("no turn: wantAwake() = true, want false")
		}
		before = drains()
		c.mailChanged()
		if drains() != before+1 {
			t.Fatal("open idle: mailChanged did not drain the mailbox")
		}
		setHidden(true)
		if c.canKick() {
			t.Fatal("hidden idle: canKick() = true, want false")
		}
		before = drains()
		c.mailChanged()
		if drains() != before {
			t.Fatal("hidden idle: mailChanged drained the mailbox")
		}
		setHidden(false)
		setClosed(true)
		if c.canKick() {
			t.Fatal("closed idle: canKick() = true, want false")
		}
		if c.wantAwake() {
			t.Fatal("closed idle: wantAwake() = true, want false")
		}
		setClosed(false)
		if !c.canKick() {
			t.Fatal("restored open idle: canKick() = false, want true")
		}

		// Concurrent overlap with no turn: canKick and wantAwake read
		// the mirrors first, and mailChanged reads them before its
		// drain decision.
		lifecycleMirrorRacePhase(t, c)
		setHidden(false)
		setClosed(false)
		if !c.canKick() {
			t.Fatal("after race phase: canKick() = false, want true once restored open")
		}
	})

	t.Run("real SetHidden hide and unhide", func(t *testing.T) {
		h := newLeadHarness(t)
		h.start()
		id := h.lead(BackendClaude, LeadOptions{}).ID
		c := h.runner.resident(id)
		if c == nil {
			t.Fatal("lead conv is not resident")
		}
		if _, err := h.runner.SetHidden(id, true); err != nil {
			t.Fatalf("SetHidden(true): %v", err)
		}
		if !c.hiddenMirror.Load() || c.closedMirror.Load() {
			t.Fatalf("after hide: hiddenMirror=%t closedMirror=%t, want true/false",
				c.hiddenMirror.Load(), c.closedMirror.Load())
		}

		// Lock-free mirror loads are the safe concurrent readers here:
		// the real SetHidden writes serialize on the loop via act, so
		// off-loop reads may only touch the atomics.
		start := make(chan struct{})
		stop := make(chan struct{})
		first := make(chan struct{})
		done := make(chan struct{})
		var reads atomic.Int64
		var announced atomic.Bool
		go func() {
			<-start
			for {
				select {
				case <-stop:
					close(done)
					return
				default:
				}
				_ = c.hiddenMirror.Load()
				_ = c.closedMirror.Load()
				_ = c.closedOrParked.Load()
				reads.Add(1)
				if announced.CompareAndSwap(false, true) {
					close(first)
				}
			}
		}()
		close(start)
		wstestutil.WaitSignal(t, "mirror reader first load", first)
		for range 8 {
			if _, err := h.runner.SetHidden(id, false); err != nil {
				t.Fatalf("SetHidden(false) during concurrent reads: %v", err)
			}
			if _, err := h.runner.SetHidden(id, true); err != nil {
				t.Fatalf("SetHidden(true) during concurrent reads: %v", err)
			}
		}
		close(stop)
		wstestutil.WaitSignal(t, "mirror reader done", done)
		if reads.Load() == 0 {
			t.Fatal("concurrent mirror reader made no loads")
		}
		if !c.hiddenMirror.Load() {
			t.Fatal("after hide cycles: hiddenMirror = false, want true")
		}
		if _, err := h.runner.SetHidden(id, false); err != nil {
			t.Fatalf("SetHidden(false): %v", err)
		}
		if c.hiddenMirror.Load() || c.closedMirror.Load() {
			t.Fatalf("after unhide: hiddenMirror=%t closedMirror=%t, want both false",
				c.hiddenMirror.Load(), c.closedMirror.Load())
		}
	})
}

// lifecycleMirrorRacePhase runs one writer goroutine that models the exact
// production mutations — singly toggling hidden and closed under c.mu via
// setStatus — against one reader goroutine calling the four real loop
// readers. Both goroutines rendezvous on a start barrier the test closes
// only after both are ready, and both are joined through wstestutil
// signals; no timing waits are involved.
func lifecycleMirrorRacePhase(t *testing.T, c *conv) {
	t.Helper()
	const iterations = 2000
	start := make(chan struct{})
	readerReady := make(chan struct{})
	writerReady := make(chan struct{})
	readerDone := make(chan struct{})
	writerDone := make(chan struct{})
	readerFinished := make(chan struct{})
	var toggles atomic.Int64

	go func() {
		close(readerReady)
		<-start
		for range iterations {
			c.mailChanged()
			_ = c.steersMail()
			_ = c.canKick()
			_ = c.wantAwake()
			_ = c.closedMirror.Load()
			_ = c.hiddenMirror.Load()
		}
		close(readerFinished)
		close(readerDone)
	}()
	go func() {
		close(writerReady)
		<-start
		hidden, closed := false, false
		for {
			select {
			case <-readerFinished:
				close(writerDone)
				return
			default:
			}
			hidden = !hidden
			c.setStatus(func() { c.hidden = hidden })
			closed = !closed
			c.setStatus(func() { c.closed = closed })
			toggles.Add(2)
		}
	}()

	wstestutil.WaitSignal(t, "mirror race reader ready", readerReady)
	wstestutil.WaitSignal(t, "mirror race writer ready", writerReady)
	close(start)
	wstestutil.WaitSignal(t, "mirror race reader done", readerDone)
	wstestutil.WaitSignal(t, "mirror race writer done", writerDone)
	if toggles.Load() == 0 {
		t.Fatal("mirror race writer never toggled closed/hidden")
	}
}

// newLifecycleMirrorConv builds a quiescent child conv for the model
// phase: no loop goroutine runs, turn and proc are fixed before the
// mirrors are seeded under mu (the pre-publication sync), and nothing
// but the race-phase writer changes closed/hidden afterwards. The empty
// backend keeps canKick's stored-harness check on its accept path
// without a policy snapshot.
func newLifecycleMirrorConv(t *testing.T, mail *lifecycleMirrorMail) *conv {
	t.Helper()
	r := &Runner{opts: Options{Mail: mail, Log: io.Discard}}
	c := &conv{
		r:    r,
		rec:  Record{ReplyID: "lifecycle-mirror-child", Root: t.TempDir(), WSKey: "lifecycle-mirror-key"},
		proc: lifecycleMirrorProcess{},
		turn: true,
	}
	c.mu.Lock()
	c.syncStateLocked()
	c.mu.Unlock()
	return c
}

// lifecycleMirrorMail is an empty LeadMail that only counts drains. It
// deliberately does not implement MailPeeker, so mailChanged proceeds
// straight to the drain on the open path.
type lifecycleMirrorMail struct {
	drains atomic.Int64
}

func (m *lifecycleMirrorMail) Watch(_, _ string, _ func()) func() { return func() {} }

func (m *lifecycleMirrorMail) Drain(_, _ string, _ func(string) string) ([]ClaimedMail, error) {
	m.drains.Add(1)
	return nil, nil
}

func (m *lifecycleMirrorMail) Return(_, _ string, _ []string) error { return nil }

// lifecycleMirrorProcess is a steerable Process: steersMail selects it
// through the steerer interface and never sends on it in this test.
type lifecycleMirrorProcess struct{}

func (lifecycleMirrorProcess) Events() <-chan Event   { return nil }
func (lifecycleMirrorProcess) Send(string) error      { return nil }
func (lifecycleMirrorProcess) Interrupt() error       { return nil }
func (lifecycleMirrorProcess) SetModel(string) error  { return nil }
func (lifecycleMirrorProcess) SetEffort(string) error { return nil }
func (lifecycleMirrorProcess) Close() error           { return nil }
func (lifecycleMirrorProcess) Steer(string) error     { return nil }
