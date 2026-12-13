package wsdashboard

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type hydrationPacingSource struct {
	clock atomic.Int64
	reads chan string
}

func (s *hydrationPacingSource) ReadSession(reg Registration) (SessionData, bool, error) {
	s.clock.Add(int64(12 * time.Millisecond))
	s.reads <- reg.ReplyID
	return SessionData{}, true, nil
}

type hydrationPacingTimer struct {
	gap     time.Duration
	tick    chan time.Time
	stopped chan struct{}
}

func receiveHydrationEvent[T any](t *testing.T, condition string, events <-chan T) T {
	t.Helper()
	watchdog := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer watchdog.Stop()
	select {
	case event := <-events:
		return event
	case <-watchdog.C:
		t.Fatalf("waiting for %s", condition)
		var zero T
		return zero
	}
}

func newHydrationPacingFixture(t *testing.T, ids ...string) (*Index, *hydrationPacingSource, <-chan hydrationPacingTimer) {
	t.Helper()
	dir, project := t.TempDir(), t.TempDir()
	now := time.Now()
	for _, id := range ids {
		register(t, dir, id, project, now.Add(-time.Hour))
	}
	source := &hydrationPacingSource{reads: make(chan string, len(ids))}
	x := NewIndex(IndexOptions{Dir: dir, Source: source, Now: func() time.Time { return now }})
	t.Cleanup(x.Close)
	x.hydrationPaced = true
	x.hydrationNow = func() time.Time { return time.Unix(0, source.clock.Load()) }
	timers := make(chan hydrationPacingTimer, len(ids))
	x.hydrationTimer = func(gap time.Duration) (<-chan time.Time, func()) {
		timer := hydrationPacingTimer{gap: gap, tick: make(chan time.Time, 1), stopped: make(chan struct{})}
		timers <- timer
		return timer.tick, func() { close(timer.stopped) }
	}
	// A discovery observer must not promote the whole registry before Loaded.
	x.opts.OnChange = func(id string) { x.Session(id) }
	return x, source, timers
}

func TestIndexHydrationPacingGap(t *testing.T) {
	for _, tc := range []struct {
		elapsed, want time.Duration
	}{
		{0, 10 * time.Millisecond},
		{time.Millisecond, 10 * time.Millisecond},
		{12 * time.Millisecond, 36 * time.Millisecond},
		{time.Second, time.Second},
		{time.Duration(1<<63 - 1), time.Second},
	} {
		if got := hydrationGap(tc.elapsed); got != tc.want {
			t.Fatalf("gap(%v)=%v, want %v", tc.elapsed, got, tc.want)
		}
	}
	x, source, timers := newHydrationPacingFixture(t, "pacea", "paceb")
	x.Refresh()
	if id := receiveHydrationEvent(t, "first background read", source.reads); id != "pacea" {
		t.Fatalf("first read=%s", id)
	}
	timer := receiveHydrationEvent(t, "computed pacing gap", timers)
	if timer.gap != 36*time.Millisecond || !x.Loaded() {
		t.Fatalf("gap=%v loaded=%v", timer.gap, x.Loaded())
	}
	// The fake timer has been installed but not fired: this establishes the
	// boundary at which the second background row must still be waiting.
	select {
	case id := <-source.reads:
		t.Fatalf("background read %s bypassed pacing", id)
	default:
	}
	timer.tick <- time.Time{}
	if id := receiveHydrationEvent(t, "second background read", source.reads); id != "paceb" {
		t.Fatalf("second read=%s", id)
	}
	x.Settle()
	wstestutil.WaitSignal(t, "gap timer stopped", timer.stopped)
}

func TestIndexHydrationPriorityWakesPacingGap(t *testing.T) {
	x, source, timers := newHydrationPacingFixture(t, "pacea", "paceb", "pacez")
	x.Refresh()
	receiveHydrationEvent(t, "first background read", source.reads)
	first := receiveHydrationEvent(t, "background gap before promotion", timers)
	x.Session("pacez")
	if id := receiveHydrationEvent(t, "promoted row without firing gap", source.reads); id != "pacez" {
		t.Fatalf("priority read=%s", id)
	}
	wstestutil.WaitSignal(t, "priority stopped preceding gap", first.stopped)
	second := receiveHydrationEvent(t, "remaining background row paced", timers)
	select {
	case id := <-source.reads:
		t.Fatalf("background read %s bypassed post-priority pacing", id)
	default:
	}
	second.tick <- time.Time{}
	if id := receiveHydrationEvent(t, "remaining background read", source.reads); id != "paceb" {
		t.Fatalf("background read=%s", id)
	}
	x.Settle() // The completed priority row still in the FIFO is skipped.
}

func TestIndexHydrationPacingStopJoins(t *testing.T) {
	for _, daemonStop := range []bool{false, true} {
		name := "Close"
		if daemonStop {
			name = "daemon_stop"
		}
		t.Run(name, func(t *testing.T) {
			x, source, timers := newHydrationPacingFixture(t, "pacea", "paceb")
			stop := make(chan struct{})
			x.hydrationStop = stop
			x.Refresh()
			receiveHydrationEvent(t, "first background read", source.reads)
			timer := receiveHydrationEvent(t, "worker waiting in gap", timers)
			joined := make(chan struct{})
			go func() {
				if daemonStop {
					close(stop)
					x.Settle()
				} else {
					x.Close()
				}
				close(joined)
			}()
			wstestutil.WaitSignal(t, "stop joined worker without firing gap", joined)
			wstestutil.WaitSignal(t, "stop cancelled timer", timer.stopped)
			if !x.hydrationPending("paceb") {
				t.Fatal("stop drained remaining background row")
			}
			x.lanesMu.Lock()
			inflight := x.inflight
			x.lanesMu.Unlock()
			if inflight != 0 {
				t.Fatalf("stop left %d workers", inflight)
			}
		})
	}
}

func TestIndexHydrationDaemonPacingEnabled(t *testing.T) {
	dir := t.TempDir()
	register(t, dir, "paceddaemon", t.TempDir(), time.Now().Add(-time.Hour))
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Sessions: newFakeSource(), PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	wstestutil.WaitSignal(t, "paced daemon registry barrier", d.InitialRefreshDone())
	if !d.index.hydrationPaced || d.index.hydrationStop != d.stop || hydrationGap(0) <= 0 {
		t.Fatal("daemon did not enable cancellable nonzero hydration pacing")
	}
	d.index.Settle()
}

func TestIndexHydrationMetadataWalksDoNotPromote(t *testing.T) {
	f := startPageFixture(t)
	x := f.d.index
	// Pending rows below model an initial listing. A registration listener
	// reread would consume them independently of the held hydration worker.
	x.unlistenRegistrations()
	x.Settle()
	// Hold a real worker after Loaded, so metadata promotion cannot be hidden
	// by the idle-worker guard. The step runs outside the row lane.
	installPending := func(id string) {
		t.Helper()
		reg := register(t, f.dir, id, f.project, time.Now().Add(-time.Hour))
		sweep := &RefreshSweep{initial: true, sequences: x.snapshotRegistrations()}
		x.refreshListed(reg, wsstate.DirStamp{}, true, false, sweep)
		if !x.hydrationPending(id) {
			t.Fatalf("%s not pending", id)
		}
	}
	installPending("metahold")
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	x.hydrationStep = func(_ string, stop <-chan struct{}) bool {
		close(entered)
		select {
		case <-release:
			return true
		case <-stop:
			return false
		}
	}
	x.startHydration([]string{"metahold"})
	wstestutil.WaitSignal(t, "hydration worker held before row read", entered)
	for _, id := range []string{"metacolda", "metacoldb"} {
		reg := register(t, f.dir, id, f.project, time.Now().Add(-time.Hour))
		reg.Hosted = true
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		sweep := &RefreshSweep{initial: true, sequences: x.snapshotRegistrations()}
		x.refreshListed(reg, wsstate.DirStamp{}, true, false, sweep)
		if !x.hydrationPending(id) {
			t.Fatalf("%s not pending", id)
		}
		f.d.syncMailboxActiveSession(id)
	}
	f.d.railBaseView(f.d.pages())
	directory := f.d.RemoteSessionDirectory(func(id string) wsremote.SessionClass {
		x.PeekSession(id)
		return wsremote.Ineligible
	})
	directory.ListSessions()
	assertNoPromotion := func() {
		t.Helper()
		x.lanesMu.Lock()
		defer x.lanesMu.Unlock()
		if len(x.hydrationPriority) != 0 || len(x.hydrationWake) != 0 {
			t.Fatalf("metadata walk promoted rows: %v", x.hydrationPriority)
		}
	}
	assertNoPromotion()
	if workspace := f.d.sessionWorkspace("metacolda"); workspace != filepath.Clean(f.project) {
		t.Fatalf("pending session workspace = %q, want %q", workspace, filepath.Clean(f.project))
	}
	assertNoPromotion()
	// Periodic refresh still reads cold evidence as before, without changing
	// these empty rows or treating metadata callbacks as priority demand.
	x.Refresh()
	f.d.railBaseView(f.d.pages())
	assertNoPromotion()
	// Reinstall a pending row after periodic refresh, which deliberately reads
	// cold evidence. Direct row demand must promote with the same worker held.
	installPending("metacolda")
	x.Session("metacolda")
	x.lanesMu.Lock()
	promoted := x.hydrationActive && x.hydrationPriority["metacolda"] && len(x.hydrationWake) == 1
	x.lanesMu.Unlock()
	if !promoted {
		t.Fatal("direct demand did not promote pending row with worker active")
	}
	unblock()
	x.Settle()
	assertNoPromotion()
	// The finite worker has exited; further pending lookups must retain no work.
	installPending("metacoldidle")
	x.Session("metacoldidle")
	assertNoPromotion()
}
