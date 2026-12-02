package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This host makes Stop's wait visible, so tests can prove the holder reader
// stays available for the stop reply and that close shares the same flight.
type reapTestHost struct {
	TerminalHost
	mu       sync.Mutex
	info     *wsholder.Info
	calls    int
	failures int
	stopFn   func(id string, call int) error
	entered  chan struct{}
	release  chan struct{}
}

func (h *reapTestHost) List() wsholder.Listing {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.info == nil {
		return wsholder.Listing{}
	}
	return wsholder.Listing{Holders: []wsholder.Info{*h.info}}
}
func (h *reapTestHost) Stop(id string) error {
	h.mu.Lock()
	h.calls++
	n := h.calls
	fn := h.stopFn
	h.mu.Unlock()
	if h.entered != nil {
		h.entered <- struct{}{}
	}
	if h.release != nil {
		<-h.release
	}
	if fn != nil {
		err := fn(id, n)
		if err != nil {
			return err
		}
		h.mu.Lock()
		h.info = nil
		h.mu.Unlock()
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if n <= h.failures {
		return errors.New("transient cleanup failure")
	}
	h.info = nil
	return nil
}

func (h *reapTestHost) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}
func reapFixture(t *testing.T) (*terminals, *terminal, *reapTestHost) {
	t.Helper()
	h := &reapTestHost{info: &wsholder.Info{ID: "hreaptest", Attached: true, Session: json.RawMessage(`{"kind":"terminal"}`)}}
	ts := newTerminals(h, io.Discard)
	return ts, ts.get("hreaptest"), h
}
func reapEventually(t *testing.T, f func() bool) {
	t.Helper()
	wstestutil.Wait(t, "terminal reap completes", func() (bool, string) {
		return f(), "reap condition pending"
	})
}
func reapFrames(t *testing.T, v *termViewer) []termFrame {
	t.Helper()
	raw, _ := v.take()
	var frames []termFrame
	for _, b := range raw {
		var f termFrame
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatal(err)
		}
		frames = append(frames, f)
	}
	return frames
}

func TestTerminalReapWaitsForEveryViewerAndDoesNotBlockReader(t *testing.T) {
	ts, term, host := reapFixture(t)
	host.entered, host.release = make(chan struct{}, 8), make(chan struct{})
	defer func() {
		select {
		case <-host.release:
		default:
			close(host.release)
		}
	}()

	a, b := term.join(0), term.join(0)
	term.event(wsholder.Event{Event: "output", Seq: 1, Data: []byte("final")})
	returned := make(chan struct{})
	go func() { term.event(wsholder.Event{Event: "exit", Seq: 2}); close(returned) }()
	wstestutil.WaitSignal(t, "exit returns without blocking the holder reader", returned)
	if host.count() != 0 {
		t.Fatal("stopped before either viewer wrote exit")
	}
	for _, v := range []*termViewer{a, b} {
		frames := reapFrames(t, v)
		if len(frames) != 3 || frames[1].T != "out" || string(frames[1].Data) != "final" || frames[2].T != "exit" {
			t.Fatalf("unordered final delivery: %+v", frames)
		}
	}
	term.wroteExit(a)
	if host.count() != 0 {
		t.Fatal("stopped before the second viewer wrote exit")
	}
	term.wroteExit(b)
	wstestutil.WaitSignal(t, "reap requests Stop after delivery", host.entered)
	// Even while Stop awaits its protocol reply, replayed callbacks return.
	for range 20 {
		ts.HolderEvent(term.id, wsholder.Event{Event: "exit", Seq: 2})
		ts.sync()
	}
	if host.count() != 1 {
		t.Fatalf("parallel Stops: %d", host.count())
	}
	if term.join(0) != nil {
		t.Fatal("admitted a viewer after drain sealed the ring")
	}
	close(host.release)
	reapEventually(t, func() bool { term.mu.Lock(); defer term.mu.Unlock(); return term.ended })
	frames := reapFrames(t, a)
	if len(frames) != 1 || frames[0].T != "closed" || !frames[0].Reaped {
		t.Fatalf("reap completion: %+v", frames)
	}
	term.leave(a)
	term.leave(b)
}

func TestTerminalReapBoundsAStalledViewer(t *testing.T) {
	terminalReapStalledViewer(t)
}

func terminalReapStalledViewer(t *testing.T) time.Duration {
	t.Helper()
	ts, term, host := reapFixture(t)
	v := term.join(0)
	start := time.Now()
	term.event(wsholder.Event{Event: "exit", Seq: 1})
	reapEventually(t, func() bool { return len(ts.list()) == 0 })
	elapsed := time.Since(start)
	select {
	case <-v.gone:
	default:
		t.Fatal("stalled viewer was not disconnected")
	}
	if host.count() != 1 {
		t.Fatalf("Stop calls: %d", host.count())
	}
	return elapsed
}

func TestTerminalReapLastViewerLeaveWakesDrain(t *testing.T) {
	ts, term, host := reapFixture(t)
	v := term.join(0)
	term.event(wsholder.Event{Event: "exit", Seq: 1})
	term.leave(v)
	reapEventually(t, func() bool { return len(ts.list()) == 0 })
	if host.count() != 1 {
		t.Fatalf("Stop calls: %d", host.count())
	}
}

func TestTerminalExplicitCloseRacingExitUsesOneStopAndOrdinaryClosed(t *testing.T) {
	ts, term, host := reapFixture(t)
	host.entered, host.release = make(chan struct{}, 8), make(chan struct{})
	defer func() {
		select {
		case <-host.release:
		default:
			close(host.release)
		}
	}()
	v := term.join(0)
	term.event(wsholder.Event{Event: "exit", Seq: 1})
	done := make(chan error, 1)
	go func() { _, err := ts.close(term.id); done <- err }()
	<-host.entered
	close(host.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	frames := reapFrames(t, v)
	if frames[len(frames)-1].T != "closed" || frames[len(frames)-1].Reaped {
		t.Fatalf("explicit close retained the view: %+v", frames)
	}
	reapEventually(t, func() bool { return len(ts.list()) == 0 })
	// Join reap with the same serialization used by explicit close.
	if err := term.stop(); err != nil {
		t.Fatal(err)
	}
	if host.count() != 1 {
		t.Fatalf("duplicate Stop on close/exit: %d", host.count())
	}
}

func TestTerminalReapImportsExitAndRetriesTransientCleanup(t *testing.T) {
	ts, term, host := reapFixture(t)
	host.mu.Lock()
	host.failures = 2
	host.info.Child = &wsholder.ChildStatus{State: "exited"}
	host.mu.Unlock()
	ts.sync() // models restart importing the old holder's attach status
	reapEventually(t, func() bool { return len(ts.list()) == 0 })
	if host.count() != 3 {
		t.Fatalf("cleanup attempts = %d, want 3", host.count())
	}
	term.event(wsholder.Event{Event: "exit", Seq: 1})
	ts.sync()
	if host.count() != 3 {
		t.Fatal("replay restarted successful cleanup")
	}
}

func TestTerminalReapFailureBudgetDoesNotBecomeAPeriodicScan(t *testing.T) {
	ts, term, host := reapFixture(t)
	host.failures = 100
	term.event(wsholder.Event{Event: "exit", Seq: 1})
	reapEventually(t, func() bool { return host.count() == 3 })
	for range 30 {
		ts.sync()
		term.event(wsholder.Event{Event: "exit", Seq: 1})
	}
	if err := term.stop(); err == nil {
		t.Fatal("expected explicit retry failure")
	}
	if host.count() != 4 {
		t.Fatalf("automatic cleanup exceeded retry budget: %d", host.count())
	}
}

func TestTerminalViewerLossPreservesRunningShell(t *testing.T) {
	ts, term, host := reapFixture(t)
	v := term.join(0)
	term.leave(v)
	for range 20 {
		ts.sync()
	}
	if host.count() != 0 || ts.get(term.id) != term {
		t.Fatal("viewer detach stopped a running shell")
	}
}

func TestTerminalFailedExplicitCloseKeepsRunningViewUsable(t *testing.T) {
	ts, term, host := reapFixture(t)
	host.failures = 1
	v := term.join(0)
	if known, err := ts.close(term.id); !known || err == nil {
		t.Fatal("expected known terminal and failed stop")
	}
	frames := reapFrames(t, v)
	if len(frames) != 1 || frames[0].T != "hello" {
		t.Fatalf("failed close dismissed the view: %+v", frames)
	}
	if term.join(0) == nil {
		t.Fatal("failed close sealed a running shell")
	}
}

func TestTerminalStopDefiniteUnknownHolderMarksStopped(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		_, term, host := reapFixture(t)
		host.stopFn = func(string, int) error { return wsholder.ErrUnknownHolder }
		if err := term.stop(); err != nil {
			t.Fatalf("definite ErrUnknownHolder returned error: %v", err)
		}
		if host.count() != 1 {
			t.Fatalf("Stop calls = %d, want 1", host.count())
		}
		if err := term.stop(); err != nil {
			t.Fatalf("repeat stop returned error: %v", err)
		}
		if host.count() != 1 {
			t.Fatalf("repeat stop re-called host.Stop: %d", host.count())
		}
	})

	t.Run("close", func(t *testing.T) {
		ts, term, host := reapFixture(t)
		host.stopFn = func(string, int) error { return wsholder.ErrUnknownHolder }
		v := term.join(0)
		known, err := ts.close(term.id)
		if !known || err != nil {
			t.Fatalf("close = (%v, %v), want (true, nil)", known, err)
		}
		frames := reapFrames(t, v)
		if len(frames) == 0 || frames[len(frames)-1].T != "closed" {
			t.Fatalf("expected closed frame after definite ErrUnknownHolder, got %+v", frames)
		}
	})

	t.Run("reap", func(t *testing.T) {
		ts, term, host := reapFixture(t)
		host.stopFn = func(string, int) error {
			host.mu.Lock()
			host.info = nil
			host.mu.Unlock()
			return wsholder.ErrUnknownHolder
		}
		term.event(wsholder.Event{Event: "exit", Seq: 1})
		reapEventually(t, func() bool { return len(ts.list()) == 0 })
		if host.count() != 1 {
			t.Fatalf("reap Stop calls = %d, want 1", host.count())
		}
		term.stopMu.Lock()
		stopped := term.stopped
		term.stopMu.Unlock()
		if !stopped {
			t.Fatal("definite ErrUnknownHolder reap did not mark terminal stopped")
		}
	})
}

func TestTerminalStopIncompleteUnknownHolderPreservesRetryableState(t *testing.T) {
	t.Run("close_retries_after_incomplete", func(t *testing.T) {
		ts, term, host := reapFixture(t)
		host.stopFn = func(_ string, call int) error {
			if call == 1 {
				return wsholder.ErrUnknownHolderIncomplete
			}
			return nil
		}
		v := term.join(0)
		known, err := ts.close(term.id)
		if !known || !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) {
			t.Fatalf("first close = (%v, %v), want (true, ErrUnknownHolderIncomplete)", known, err)
		}
		term.stopMu.Lock()
		stopped := term.stopped
		term.stopMu.Unlock()
		if stopped {
			t.Fatal("ErrUnknownHolderIncomplete falsely marked terminal stopped")
		}
		frames := reapFrames(t, v)
		if len(frames) != 1 || frames[0].T != "hello" {
			t.Fatalf("incomplete close dismissed running view: %+v", frames)
		}
		if term.join(0) == nil {
			t.Fatal("incomplete close sealed a retryable terminal")
		}
		known, err = ts.close(term.id)
		if !known || err != nil {
			t.Fatalf("retry close = (%v, %v), want (true, nil)", known, err)
		}
		if host.count() != 2 {
			t.Fatalf("Stop calls = %d, want 2", host.count())
		}
	})

	t.Run("reap_retries_after_incomplete", func(t *testing.T) {
		ts, term, host := reapFixture(t)
		host.stopFn = func(_ string, call int) error {
			if call == 1 {
				return wsholder.ErrUnknownHolderIncomplete
			}
			return nil
		}
		term.event(wsholder.Event{Event: "exit", Seq: 1})
		reapEventually(t, func() bool { return len(ts.list()) == 0 })
		if host.count() != 2 {
			t.Fatalf("reap Stop calls = %d, want 2", host.count())
		}
		term.stopMu.Lock()
		stopped := term.stopped
		term.stopMu.Unlock()
		if !stopped {
			t.Fatal("expected terminal marked stopped after retry succeeded")
		}
	})

	t.Run("reap_exhausted_incomplete_preserves_retryable_stop", func(t *testing.T) {
		_, term, host := reapFixture(t)
		host.stopFn = func(_ string, call int) error {
			if call <= 3 {
				return wsholder.ErrUnknownHolderIncomplete
			}
			return nil
		}
		term.event(wsholder.Event{Event: "exit", Seq: 1})
		reapEventually(t, func() bool { return host.count() == 3 })
		term.stopMu.Lock()
		stopped := term.stopped
		term.stopMu.Unlock()
		if stopped {
			t.Fatal("exhausted ErrUnknownHolderIncomplete reap falsely marked stopped")
		}
		if err := term.stop(); err != nil {
			t.Fatalf("explicit retry after incomplete reap failed: %v", err)
		}
		if host.count() != 4 {
			t.Fatalf("Stop calls = %d, want 4", host.count())
		}
	})
}
