package wsdashboard

import (
	"io"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the existing synthetic host's fallback List, but expose Snapshot only
// on this wrapper so production's optional-interface selection is exercised.
type terminalSnapshotHost struct {
	*reapTestHost
	snapshot func() wsholder.Listing
}

func (h *terminalSnapshotHost) Snapshot() wsholder.Listing { return h.snapshot() }

func syncListing(ids ...string) wsholder.Listing {
	out := wsholder.Listing{}
	for _, id := range ids {
		out.Holders = append(out.Holders, wsholder.Info{ID: id, Attached: true, Session: []byte(`{"kind":"terminal","reply_id":"session"}`)})
	}
	return out
}

// Block exactly the next listing. Release and join even after a failed
// assertion, so no test leaves a goroutine holding fixture state.
func blockTerminalSync(t *testing.T, ts *terminals, host *terminalSnapshotHost, listing wsholder.Listing) func() {
	t.Helper()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	host.snapshot = func() wsholder.Listing { close(entered); <-release; return listing }
	var once sync.Once
	finish := func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "blocked terminal sync joined", done)
	}
	t.Cleanup(finish)
	go func() { defer close(done); ts.sync() }()
	wstestutil.WaitSignal(t, "terminal snapshot entered", entered)
	return finish
}

func TestTerminalSyncListingOutsideRegistryLock(t *testing.T) {
	for _, snapshot := range []bool{false, true} {
		t.Run(map[bool]string{false: "List", true: "Snapshot"}[snapshot], func(t *testing.T) {
			host := &terminalSnapshotHost{reapTestHost: &reapTestHost{}}
			ts := newTerminals(host, io.Discard)
			if !snapshot {
				ts.host = host.reapTestHost
			}
			// Both paths have a deterministic boundary inside the host listing.
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			if snapshot {
				host.snapshot = func() wsholder.Listing { close(entered); <-release; return syncListing("new") }
			} else {
				ts.host = &terminalListGate{TerminalHost: host.reapTestHost, entered: entered, release: release}
			}
			t.Cleanup(func() { close(release); wstestutil.WaitSignal(t, "listing sync joined", done) })
			go func() { defer close(done); ts.sync() }()
			wstestutil.WaitSignal(t, "host listing entered", entered)
			if !ts.mu.TryLock() {
				t.Fatal("listing holds registry lock")
			}
			ts.mu.Unlock()
		})
	}
}

type terminalListGate struct {
	TerminalHost
	entered, release chan struct{}
}

func (h *terminalListGate) List() wsholder.Listing {
	close(h.entered)
	<-h.release
	return syncListing("new")
}

func TestTerminalSyncRejectsStaleSnapshot(t *testing.T) {
	for _, stale := range []string{"missing", "old-state", "unexited", "resurrect"} {
		t.Run(stale, func(t *testing.T) {
			host := &terminalSnapshotHost{reapTestHost: &reapTestHost{}, snapshot: func() wsholder.Listing { return syncListing("kept") }}
			ts := newTerminals(host, io.Discard)
			ts.sync()
			term := ts.byID["kept"]
			old := syncListing()
			if stale != "missing" {
				old = syncListing("kept")
			}
			finish := blockTerminalSync(t, ts, host, old)
			newer := syncListing("kept")
			newer.Holders[0].Attached = false
			if stale == "unexited" {
				// Keep automatic reap from starting unrelated holder work in
				// this registry-ordering fixture.
				term.mu.Lock()
				term.reaping = true
				term.mu.Unlock()
				newer.Holders[0].Child = &wsholder.ChildStatus{State: "exited"}
			}
			if stale == "resurrect" {
				newer = syncListing()
			}
			host.snapshot = func() wsholder.Listing { return newer }
			ts.sync()
			finish()
			if stale == "resurrect" {
				if ts.byID["kept"] != nil {
					t.Fatal("stale snapshot resurrected removed terminal")
				}
			} else {
				if ts.byID["kept"] != term {
					t.Fatal("stale snapshot removed terminal")
				}
				term.mu.Lock()
				ended, attached, exited := term.ended, term.attached, term.exited
				term.mu.Unlock()
				if ended || attached || (stale == "unexited" && !exited) {
					t.Fatalf("stale snapshot changed newer state: ended=%v attached=%v", ended, attached)
				}
			}
		})
	}
}

func TestTerminalSyncPreservesNewRegistration(t *testing.T) {
	host := &terminalSnapshotHost{reapTestHost: &reapTestHost{}}
	ts := newTerminals(host, io.Discard)
	finish := blockTerminalSync(t, ts, host, syncListing())
	host.snapshot = func() wsholder.Listing { return syncListing("new") }
	ts.sync() // create registers through get/sync, never by writing byID directly.
	term := ts.byID["new"]
	finish()
	if term == nil || ts.byID["new"] != term {
		t.Fatal("older listing deleted new registration")
	}
	term.mu.Lock()
	defer term.mu.Unlock()
	if term.ended {
		t.Fatal("older listing ended new registration")
	}
}

func TestTerminalSyncIncompletePreservesEntries(t *testing.T) {
	host := &terminalSnapshotHost{reapTestHost: &reapTestHost{}, snapshot: func() wsholder.Listing {
		out := syncListing("kept")
		out.Holders = append(out.Holders, wsholder.Info{ID: "plain", Session: []byte(`{"kind":"other"}`)}, wsholder.Info{ID: "invalid", Session: []byte(`{`)})
		return out
	}}
	ts := newTerminals(host, io.Discard)
	ts.sync()
	host.snapshot = func() wsholder.Listing { return wsholder.Listing{Incomplete: true} }
	ts.sync()
	if ts.byID["kept"] == nil || !ts.plain["plain"] || !ts.plain["invalid"] {
		t.Fatal("incomplete listing deleted entries")
	}
	host.snapshot = func() wsholder.Listing { return wsholder.Listing{} }
	ts.sync()
	if len(ts.byID) != 0 || len(ts.plain) != 0 {
		t.Fatal("complete listing retained absent entries")
	}
}

func TestTerminalSyncStartupSupersededByNewerSnapshot(t *testing.T) {
	host := &terminalSnapshotHost{reapTestHost: &reapTestHost{TerminalHost: &terminalStartupHost{}}}
	ts := newTerminals(host, io.Discard)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	host.snapshot = func() wsholder.Listing { close(entered); <-release; return syncListing() }
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }); wstestutil.WaitSignal(t, "first scan joined", done) }
	t.Cleanup(finish)
	go func() { defer close(done); ts.firstScan() }()
	wstestutil.WaitSignal(t, "first scan snapshot entered", entered)
	select {
	case <-ts.scanned:
		t.Fatal("first scan ready before reconciliation")
	default:
	}
	host.snapshot = func() wsholder.Listing { return syncListing("newer") }
	ts.sync()
	finish()
	select {
	case <-ts.scanned:
	default:
		t.Fatal("superseded first scan did not become ready")
	}
	if ts.byID["newer"] == nil {
		t.Fatal("first scan discarded newer registration")
	}
}
