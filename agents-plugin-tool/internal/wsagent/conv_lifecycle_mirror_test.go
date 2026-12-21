package wsagent

import (
	"io"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestConvLifecycleMirrorConcurrentReaders pins the closed/hidden mirror
// invariant: writers change the plain fields only under c.mu via setStatus
// (which syncs the mirrors); mailChanged, steersMail, canKick and wantAwake
// load the mirrors lock-free. The model phase runs fixed bounded writer and
// reader loops with no synchronization between them, so reverting any reader
// to the plain fields fails under -race on any scheduler. The SetHidden
// phase exercises the real Runner.SetHidden path.
func TestConvLifecycleMirrorConcurrentReaders(t *testing.T) {
	t.Run("model setStatus writer against loop readers", func(t *testing.T) {
		mail := newFakeMail()
		c := &conv{
			r:    &Runner{opts: Options{Mail: mail, Log: io.Discard}},
			rec:  Record{ReplyID: "lifecycle-mirror-child", Root: t.TempDir(), WSKey: "lifecycle-mirror-key"},
			proc: fakeSteerProc{&fakeProc{}},
			turn: true,
		}
		c.mu.Lock()
		c.syncStateLocked()
		c.mu.Unlock()

		for _, tc := range []struct {
			name                           string
			hidden, closed, turn           bool
			wantDrain, wantSteer, wantKick bool
			wantAwake                      bool
		}{
			{"open turn", false, false, true, true, true, false, true},
			{"open idle", false, false, false, true, false, true, false},
			{"hidden turn", true, false, true, false, false, false, true},
			{"hidden idle", true, false, false, false, false, false, false},
			{"closed turn", false, true, true, false, false, false, false},
			{"closed idle", false, true, false, false, false, false, false},
		} {
			c.setStatus(func() { c.hidden, c.closed, c.turn = tc.hidden, tc.closed, tc.turn })
			before := mail.drainCount()
			c.mailChanged()
			wantDrains := 0
			if tc.wantDrain {
				wantDrains = 1
			}
			if got := mail.drainCount() - before; got != wantDrains {
				t.Errorf("%s: mailChanged drains = %d, want %d", tc.name, got, wantDrains)
			}
			steers, kick, awake := c.steersMail(), c.canKick(), c.wantAwake()
			if steers != tc.wantSteer || kick != tc.wantKick || awake != tc.wantAwake {
				t.Errorf("%s: steers/kick/awake = %t/%t/%t, want %t/%t/%t",
					tc.name, steers, kick, awake, tc.wantSteer, tc.wantKick, tc.wantAwake)
			}
		}

		// Fixed turn=true state: every reader reaches its mirror loads
		// (canKick's final expression included). Both goroutines run a
		// fixed iteration count unconditionally after the start barrier
		// with no synchronization between them, so both always execute
		// and any plain-field read races with the writes.
		c.setStatus(func() { c.hidden, c.closed, c.turn = false, false, true })
		const iterations = 256
		start, readerReady, writerReady := make(chan struct{}), make(chan struct{}), make(chan struct{})
		readerDone, writerDone := make(chan struct{}), make(chan struct{})
		var readerRuns, writerRuns atomic.Int64
		go func() {
			defer close(readerDone)
			close(readerReady)
			<-start
			for range iterations {
				c.mailChanged()
				_ = c.steersMail()
				_ = c.canKick()
				_ = c.wantAwake()
				readerRuns.Add(1)
			}
		}()
		go func() {
			defer close(writerDone)
			close(writerReady)
			<-start
			hidden, closed := false, false
			for range iterations {
				hidden = !hidden
				c.setStatus(func() { c.hidden = hidden })
				closed = !closed
				c.setStatus(func() { c.closed = closed })
				writerRuns.Add(1)
			}
		}()
		wstestutil.WaitSignal(t, "mirror reader ready", readerReady)
		wstestutil.WaitSignal(t, "mirror writer ready", writerReady)
		close(start)
		wstestutil.WaitSignal(t, "mirror reader done", readerDone)
		wstestutil.WaitSignal(t, "mirror writer done", writerDone)
		if readerRuns.Load() != iterations || writerRuns.Load() != iterations {
			t.Fatalf("concurrent phase runs: reader %d, writer %d, want %d each",
				readerRuns.Load(), writerRuns.Load(), iterations)
		}
		c.setStatus(func() { c.hidden, c.closed = false, false })
		if c.closedMirror.Load() || c.hiddenMirror.Load() || !c.steersMail() || !c.wantAwake() {
			t.Fatal("restored open turn: mirrors not synced open or readers not positive")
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
		// Bounded concurrent mirror loads (the only off-loop reads safe
		// here) while the real SetHidden cycles hide/unhide.
		const loads = 512
		start, ready, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			close(ready)
			<-start
			for range loads {
				_ = c.hiddenMirror.Load()
				_ = c.closedMirror.Load()
				_ = c.closedOrParked.Load()
			}
		}()
		wstestutil.WaitSignal(t, "mirror loader ready", ready)
		close(start)
		cycle := func() string {
			if _, err := h.runner.SetHidden(id, true); err != nil {
				return "SetHidden(true): " + err.Error()
			}
			if !c.hiddenMirror.Load() || c.closedMirror.Load() {
				return "after hide: mirrors not hidden=true closed=false"
			}
			if _, err := h.runner.SetHidden(id, false); err != nil {
				return "SetHidden(false): " + err.Error()
			}
			if c.hiddenMirror.Load() || c.closedMirror.Load() {
				return "after unhide: mirrors not hidden=false closed=false"
			}
			return ""
		}
		fail := ""
		for range 4 {
			if fail = cycle(); fail != "" {
				break
			}
		}
		wstestutil.WaitSignal(t, "mirror loader done", done)
		if fail != "" {
			t.Fatal(fail)
		}
	})
}
