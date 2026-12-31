package wsremote

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// Keep both actors on the test goroutine. Every notification and timer callback
// has a causal boundary, and a provider call budget catches retry loops.
func directoryBuildFixture(t *testing.T, bound bool) (*bridgeTestFixture, *countingDirectoryProvider) {
	t.Helper()
	f := newBridgeTestFixture(t, false)
	p := &countingDirectoryProvider{inner: f.directory}
	f.opts.Directory = p
	if bound {
		f.opts.HTTPClient = &http.Client{}
		server := accountTestRelay(t, "", nil)
		if err := accountTestManager(t, f.store, nil).Bootstrap(context.Background(), server.URL, "bootstrap-secret", "directory test"); err != nil {
			t.Fatal(err)
		}
		if err := f.store.SetMeshEnabled(true); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	f.bridge, err = NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.bridge.stopDirectoryTimers()
		f.bridge.Mesh().stopDirectoryTimers()
	})
	f.bridge.publishDirectory()
	if bound {
		directoryBuildRefresh(t, f.bridge.Mesh())
		if !f.bridge.Mesh().bound {
			t.Fatal("fixture mesh did not bind")
		}
	}
	return f, p
}

func directoryBuildRefresh(t *testing.T, e *MeshEngine) {
	t.Helper()
	if err := e.refresh(); err != nil {
		t.Fatal(err)
	}
}

func directoryBuildEdit(f *bridgeTestFixture, id string, edit func(*SessionDirectoryEntry)) SessionDirectoryEntry {
	f.directory.mu.Lock()
	defer f.directory.mu.Unlock()
	for i := range f.directory.entries {
		if f.directory.entries[i].SessionReplyID == id {
			edit(&f.directory.entries[i])
			return f.directory.entries[i]
		}
	}
	return SessionDirectoryEntry{}
}

func directoryBuildEntry(t *testing.T, entries []SessionDirectoryEntry, id string) SessionDirectoryEntry {
	t.Helper()
	for _, entry := range entries {
		if entry.SessionReplyID == id {
			return entry
		}
	}
	t.Fatalf("missing directory entry %q", id)
	return SessionDirectoryEntry{}
}

func TestDirectoryBuildRoutineBursts(t *testing.T) {
	for _, actor := range []string{"bridge", "mesh"} {
		for _, kind := range []string{"no-diff", "updated-at", "session", "task"} {
			t.Run(actor+"/"+kind, func(t *testing.T) {
				f, p := directoryBuildFixture(t, actor == "mesh")
				b := f.bridge
				wake := func() { b.handleDirectoryWake() }
				delay := defaultDirectoryDebounceDelay
				wantLeading, wantTotal := int64(1), int64(2)
				if actor == "mesh" {
					wake = func() { directoryBuildRefresh(t, b.Mesh()) }
					delay = defaultMeshDirectoryDebounceDelay
					wantLeading, wantTotal = 0, 1
				}
				before, rev := p.listCalls.Load(), b.directoryRevision()
				for i := 1; i <= 32; i++ {
					switch kind {
					case "task":
						directoryBuildEdit(f, "session", func(e *SessionDirectoryEntry) { e.BackgroundTaskCount = i })
						b.NotifyTaskCountsChanged()
					case "updated-at":
						e := directoryBuildEdit(f, "session", func(e *SessionDirectoryEntry) { e.UpdatedAt = f.now().Add(time.Duration(i)) })
						b.NotifySessionProjection("session", func(string) (SessionDirectoryEntry, bool) { return e, true })
					case "session":
						b.NotifySessionState("session", "idle", true)
					default:
						e, _ := f.directory.GetSession("session")
						b.NotifySessionProjection("session", func(string) (SessionDirectoryEntry, bool) { return e, true })
					}
					if got := b.directoryRevision(); got != rev+uint64(i) {
						t.Fatalf("revision=%d want=%d", got, rev+uint64(i))
					}
					drainDirectoryWake(b.directoryWake)
					drainDirectoryWake(b.Mesh().wake)
					wake() // Same refresh after either a wake or ticker iteration.
					wake()
					if b.hasPendingTurns() {
						t.Fatal("routine burst created pending turns")
					}
					if got := p.listCalls.Load() - before; got != wantLeading {
						t.Fatalf("builds before deadline=%d want=%d at update %d", got, wantLeading, i)
					}
				}
				f.advance(delay - time.Nanosecond)
				wake()
				if got := p.listCalls.Load() - before; got != wantLeading {
					t.Fatalf("early build=%d", got)
				}
				f.advance(time.Nanosecond)
				wake()
				if got := p.listCalls.Load() - before; got != wantTotal {
					t.Fatalf("builds=%d want=%d", got, wantTotal)
				}
				if kind == "task" {
					var got SessionDirectoryEntry
					if actor == "mesh" {
						got = b.Mesh().sessions["session"]
					} else {
						got = directoryBuildEntry(t, b.ListSessions(), "session")
					}
					if got.BackgroundTaskCount != 32 {
						t.Fatalf("trailing task count=%d", got.BackgroundTaskCount)
					}
				} else if b.dirDebounce.active || b.Mesh().dirDebounce.active {
					t.Fatal("no-diff burst armed an emission timer")
				}
				t.Logf("32 %s notifications and 66 refreshes: %d provider builds", kind, wantTotal)
			})
		}
	}
}

func TestDirectoryBuildStructuralSignalsIndependent(t *testing.T) {
	for _, meshFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("mesh-first=%v", meshFirst), func(t *testing.T) {
			f, p := directoryBuildFixture(t, true)
			b, e := f.bridge, f.bridge.Mesh()
			changes := []struct {
				name string
				edit func()
			}{
				{"display", func() {
					row := directoryBuildEdit(f, "session", func(s *SessionDirectoryEntry) { s.SessionLabel = "display changed" })
					b.NotifySessionProjection("session", func(string) (SessionDirectoryEntry, bool) { return row, true })
				}},
				{"admission", func() {
					row := directoryBuildEdit(f, "session", func(s *SessionDirectoryEntry) { s.DeliveryMode = ManualPoll })
					b.NotifySessionProjection("session", func(string) (SessionDirectoryEntry, bool) { return row, true })
				}},
				{"masked-wakeability", func() {
					row := directoryBuildEdit(f, "free", func(s *SessionDirectoryEntry) { s.RemoteWakeable = true })
					b.NotifySessionProjection("free", func(string) (SessionDirectoryEntry, bool) { return row, true })
				}},
				{"binding", func() {
					if err := f.mailbox.SetBinding("free", RemoteBound); err != nil {
						t.Fatal(err)
					}
					b.NotifyDirectoryChanged()
				}},
				{"stopped", func() {
					row := directoryBuildEdit(f, "session", func(s *SessionDirectoryEntry) { s.Status, s.TurnState = "stopped", "stopped" })
					b.NotifySessionProjection("session", func(string) (SessionDirectoryEntry, bool) { return row, true })
				}},
				{"stopped-unbound", func() {
					if err := f.mailbox.SetBinding("session", Unbound); err != nil {
						t.Fatal(err)
					}
					b.NotifyDirectoryChanged()
				}},
			}
			for _, change := range changes {
				before, rev := p.listCalls.Load(), b.directoryRevision()
				change.edit()
				if b.directoryRevision() != rev+1 || !b.directoryStructural.Load() || !e.dirStructural.Load() {
					t.Fatalf("%s did not invalidate both actors immediately", change.name)
				}
				if meshFirst {
					directoryBuildRefresh(t, e)
					b.handleDirectoryWake()
				} else {
					b.handleDirectoryWake()
					directoryBuildRefresh(t, e)
				}
				if e.dirRev != b.directoryRevision() || b.dirBuild.rev != b.directoryRevision() {
					t.Fatalf("%s: second actor missed structural revision (bridge=%d mesh=%d current=%d)", change.name, b.dirBuild.rev, e.dirRev, b.directoryRevision())
				}
				if b.directoryStructural.Load() || e.dirStructural.Load() {
					t.Fatalf("%s signal was not independently consumed", change.name)
				}
				if got := p.listCalls.Load() - before; got != 1 {
					t.Fatalf("%s builds=%d want=1 shared build", change.name, got)
				}
			}
			if _, present := e.sessions["session"]; present {
				t.Fatal("stopped unbound session remained visible")
			}
			t.Log("6 structural changes: 6 shared provider builds in either actor order")
		})
	}
}

func TestDirectoryBuildSustainedTwoActorChurn(t *testing.T) {
	for _, structural := range []bool{false, true} {
		t.Run(fmt.Sprintf("structural=%v", structural), func(t *testing.T) {
			f, p := directoryBuildFixture(t, true)
			b, e := f.bridge, f.bridge.Mesh()
			churning := true
			before := p.listCalls.Load()
			p.onList = func() {
				if p.listCalls.Load()-before > 4 {
					t.Fatal("two actors exceeded four builds before either deadline")
				}
				if churning {
					f.directory.label("session", "latest churn label")
					if structural {
						b.NotifyDirectoryChanged()
					} else {
						b.NotifyTaskCountsChanged()
					}
				}
			}
			b.NotifyDirectoryChanged()
			for i := 0; i < 16; i++ {
				drainDirectoryWake(b.directoryWake)
				b.handleDirectoryWake()
				drainDirectoryWake(e.wake)
				directoryBuildRefresh(t, e)
			}
			if got := p.listCalls.Load() - before; got != 4 {
				t.Fatalf("two actors under churn built %d want 4 (two attempts each)", got)
			}
			if b.dirCache.builtRev == b.directoryRevision() {
				t.Fatal("mismatched snapshot marked current")
			}
			churning = false
			p.onList = nil
			f.advance(defaultMeshDirectoryDebounceDelay)
			b.handleDirectoryWake()
			directoryBuildRefresh(t, e)
			if got := p.listCalls.Load() - before; got != 5 {
				t.Fatalf("convergence builds=%d want=5", got)
			}
			if b.dirCache.builtRev != b.directoryRevision() || e.sessions["session"].SessionLabel != "latest churn label" {
				t.Fatal("trailing refresh failed to converge")
			}
			t.Log("32 alternating refreshes: 4 failed builds, then 1 shared converged build")
		})
	}
}

func TestDirectoryBuildBorrowedWakeRetainsDeadline(t *testing.T) {
	for _, cancelEmission := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%v", cancelEmission), func(t *testing.T) {
			f, _ := directoryBuildFixture(t, false)
			b := f.bridge
			start := f.now()
			// A real turn delta creates an emission at t=3.
			b.NotifyTurnState("session", "busy")
			b.handleDirectoryWake()
			// Structural work at t=1 moves the build deadline to t=4.
			f.advance(time.Second)
			row := directoryBuildEdit(f, "session", func(s *SessionDirectoryEntry) { s.SessionLabel = "changed" })
			b.NotifySessionProjection("session", func(string) (SessionDirectoryEntry, bool) { return row, true })
			b.handleDirectoryWake()
			b.NotifyTaskCountsChanged()
			b.handleDirectoryWake()
			if !b.dirBuild.pending || b.dirBuild.stopFn != nil {
				t.Fatal("fixture did not borrow the emission wake")
			}
			f.advance(time.Second)
			if cancelEmission {
				b.resetDirDebounce()
			} else {
				// A new pending turn slides emission to t=5. The deferred
				// provider build still owes its own t=4 wake.
				b.NotifyTurnState("local", "busy")
				b.handleDirectoryWake()
			}
			drainDirectoryWake(b.directoryWake)
			drainDirectoryWake(b.dirTimerWake)
			f.advance(2 * time.Second)
			select {
			case <-b.directoryWake:
				b.handleDirectoryWake()
			default:
				t.Fatal("deferred build lost its t=4 deadline when borrowed emission moved")
			}
			if b.dirBuild.pending || !f.now().Equal(start.Add(4*time.Second)) {
				t.Fatal("deferred build did not finish at its independent deadline")
			}
		})
	}
}

func TestDirectoryBuildDemandAndStop(t *testing.T) {
	f, p := directoryBuildFixture(t, true)
	b, e := f.bridge, f.bridge.Mesh()
	b.NotifyTaskCountsChanged()
	b.handleDirectoryWake()
	directoryBuildRefresh(t, e)
	before := p.listCalls.Load()
	directoryBuildEdit(f, "session", func(s *SessionDirectoryEntry) { s.BackgroundTaskCount = 9 })
	b.NotifyTaskCountsChanged()
	b.handleDirectoryWake()
	directoryBuildRefresh(t, e)
	if p.listCalls.Load() != before {
		t.Fatal("routine task update escaped the gates")
	}
	if got := directoryBuildEntry(t, b.ListSessions(), "session"); got.BackgroundTaskCount != 9 {
		t.Fatalf("explicit demand returned stale task count: %+v", got)
	}
	if err := e.refreshWithDirectoryDemand(true); err != nil {
		t.Fatal(err)
	}
	if e.sessions["session"].BackgroundTaskCount != 9 || p.listCalls.Load() != before+1 {
		t.Fatal("inbound demand failed to share the fresh cache")
	}
	directoryBuildEdit(f, "session", func(s *SessionDirectoryEntry) { s.BackgroundTaskCount = 10 })
	b.NotifyTaskCountsChanged()
	b.handleDirectoryWake()
	b.flushBeforeOnlineSnapshot()
	if directoryBuildEntry(t, b.lastDirectory, "session").BackgroundTaskCount != 10 {
		t.Fatal("online snapshot failed to flush pending build")
	}
	b.NotifyTaskCountsChanged()
	b.handleDirectoryWake()
	b.stopDirectoryTimers()
	e.stopDirectoryTimers()
	if f.activeTimerCount() != 0 || b.dirBuild.pending || e.dirBuild.pending {
		t.Fatal("stop retained build or emission timers")
	}
	f.advance(time.Hour)
	if len(b.directoryWake)+len(b.dirTimerWake)+len(e.wake)+len(e.dirTimerWake) != 0 {
		t.Fatal("cancelled timer produced a late wake")
	}
}

// Expose the optional lookup without changing the shared full-directory fixture.
type directoryBuildPeekProvider struct {
	SessionDirectoryProvider
	peek func(string) (SessionDirectoryEntry, bool)
}

func (p directoryBuildPeekProvider) PeekSession(id string) (SessionDirectoryEntry, bool) {
	return p.peek(id)
}

func TestDirectoryBuildNotificationLookup(t *testing.T) {
	for _, preferred := range []bool{false, true} {
		for _, present := range []bool{false, true} {
			t.Run(fmt.Sprintf("preferred=%v/present=%v", preferred, present), func(t *testing.T) {
				f, p := directoryBuildFixture(t, false)
				b := f.bridge
				entry, ok := f.directory.GetSession("session")
				if !ok {
					t.Fatal("fixture session missing")
				}
				peeks, fallbacks := 0, 0
				if preferred {
					b.opts.Directory = directoryBuildPeekProvider{SessionDirectoryProvider: p, peek: func(id string) (SessionDirectoryEntry, bool) {
						peeks++
						if id != "session" {
							t.Fatalf("peek id=%q", id)
						}
						return entry, present
					}}
				}
				before := p.listCalls.Load()
				b.NotifySessionProjection("session", func(id string) (SessionDirectoryEntry, bool) {
					fallbacks++
					if preferred {
						t.Fatal("preferred lookup evaluated fallback")
					}
					if id != "session" {
						t.Fatalf("fallback id=%q", id)
					}
					return entry, present
				})
				if peeks+fallbacks != 1 || preferred && peeks != 1 {
					t.Fatalf("peeks=%d fallbacks=%d, want exactly one projection", peeks, fallbacks)
				}
				if p.listCalls.Load() != before || b.directoryStructural.Load() != !present {
					t.Fatalf("notification builds=%d structural=%v, want 0/%v", p.listCalls.Load()-before, b.directoryStructural.Load(), !present)
				}
			})
		}
	}
}
