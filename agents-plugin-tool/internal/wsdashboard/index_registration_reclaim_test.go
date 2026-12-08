package wsdashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestIndexRegistrationReclaimsHistoricalRows(t *testing.T) {
	for _, mode := range []string{"indexed", "unindexed-remove", "external-remove", "source-drop"} {
		t.Run(mode, func(t *testing.T) {
			dir, project := t.TempDir(), t.TempDir()
			x := registrationIndex(t, dir)
			x.registrationReread = nil
			for i := range 24 {
				id := fmt.Sprintf("cycle%03d", i)
				register(t, dir, id, project, testNow)
				if mode == "indexed" {
					x.Refresh()
				}
				switch mode {
				case "indexed", "unindexed-remove":
					if err := RemoveRegistration(dir, id); err != nil {
						t.Fatal(err)
					}
				case "external-remove":
					// No listener event: discovery must settle the earlier write.
					if err := os.Remove(RegistrationPath(dir, id)); err != nil {
						t.Fatal(err)
					}
				case "source-drop":
					source := x.opts.Source.(*fakeSource)
					source.mu.Lock()
					source.gone[id] = true
					source.mu.Unlock()
				}
				x.Settle()
				x.Refresh()
				x.Settle()
				x.mu.Lock()
				retained, live := len(x.registrations), len(x.sessions)
				x.mu.Unlock()
				if retained != 0 || live != 0 {
					t.Fatalf("cycle %d retained=%d live=%d", i, retained, live)
				}
				snapshot := x.snapshotRegistrations()
				if len(snapshot.sequences) != 0 {
					t.Fatalf("refresh snapshot retains %d historical IDs", len(snapshot.sequences))
				}
			}
			// A new live row remains indexed even after the absent-row floor advances.
			reg := register(t, dir, "currentrow", project, testNow)
			x.Refresh()
			if got, ok := x.Registration(reg.ReplyID); !ok || !got.equal(reg) {
				t.Fatalf("new row after reclamation: %+v %v", got, ok)
			}
			if n := len(x.snapshotRegistrations().sequences); n > 1 {
				t.Fatalf("snapshot size %d exceeds live rows", n)
			}
		})
	}
}

func TestIndexRegistrationReclaimFencesSweepABA(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(fmt.Sprintf("recorded=%v", present), func(t *testing.T) {
			dir, project := t.TempDir(), t.TempDir()
			x := registrationIndex(t, dir)
			id := "reusedrow"
			old := Registration{ReplyID: id, Project: project, Harness: "claude"}
			if present {
				if err := WriteRegistration(dir, old); err != nil {
					t.Fatal(err)
				}
				x.RefreshSession(id)
			}
			// Refresh holds this same snapshot across its listing, outside lanes.
			snapshot := x.snapshotRegistrations()
			seq := snapshot.sequence(id)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			store := &countingIndexStore{fail: true}
			go func() {
				close(entered)
				<-release
				// Simulate a listing's delayed error and a read's delayed value.
				x.retryRegistration(id, seq)
				x.applyReadStamped(id, &old, true, AllLiveStores, &RefreshSweep{}, wsstate.DirStamp{}, seq)
				x.persistIndex(id, true, wsstate.DirStamp{}, seq)
				close(done)
			}()
			t.Cleanup(func() {
				close(release)
				wstestutil.WaitSignal(t, "stale sweep exited", done)
			})
			wstestutil.WaitSignal(t, "sweep captured old generation", entered)
			if !present {
				if err := WriteRegistration(dir, old); err != nil {
					t.Fatal(err)
				}
				x.RefreshSession(id)
			}
			if err := RemoveRegistration(dir, id); err != nil {
				t.Fatal(err)
			}
			x.RefreshSession(id)
			x.mu.Lock()
			_, retained := x.registrations[id]
			x.mu.Unlock()
			if retained || x.registrationSequence(id) == seq {
				t.Fatal("removal did not reclaim and advance the absent-row floor")
			}
			// An error against the removed generation cannot recreate readErrors,
			// even while there is no per-ID registration record.
			x.retryRegistration(id, seq)
			if x.readError(id) != nil {
				t.Fatal("old sweep error survived reclamation")
			}
			next := old
			next.HostStopped = true
			if err := WriteRegistration(dir, next); err != nil {
				t.Fatal(err)
			}
			x.RefreshSession(id)
			x.opts.SessionIndex = store
			release <- struct{}{}
			wstestutil.WaitSignal(t, "stale sweep rejected", done)
			got, ok := x.Registration(id)
			if !ok || !got.HostStopped || x.readError(id) != nil {
				t.Fatalf("stale sweep changed re-registered row: %+v %v", got, ok)
			}
			if store.puts != 0 || store.deletes != 0 {
				t.Fatalf("stale generation persisted: puts=%d deletes=%d", store.puts, store.deletes)
			}
		})
	}
}

func TestIndexRegistrationReclaimDoesNotHydrateRemovedRow(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	x := registrationIndex(t, dir)
	reg := register(t, dir, "hydraterow", project, testNow)
	x.RefreshSession(reg.ReplyID)
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := RemoveRegistration(dir, reg.ReplyID); err != nil {
		t.Fatal(err)
	}
	x.RefreshSession(reg.ReplyID)
	x.HydrateFromSnapshot(&wsmeta.Snapshot{SessionIndexSeeded: true, SessionIndex: map[string]wsmeta.SessionIndexEntry{
		reg.ReplyID: {ReplyID: reg.ReplyID, RegistrationJSON: raw},
	}})
	if _, ok := x.Registration(reg.ReplyID); ok {
		t.Fatal("startup snapshot resurrected reclaimed listener row")
	}
}
