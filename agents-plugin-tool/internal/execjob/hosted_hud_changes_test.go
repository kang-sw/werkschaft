package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func hudChangesStoredFixture(t *testing.T, locks LockProjector, wake func()) (*Hosted, *memHostedStore) {
	t.Helper()
	store := newMemHostedStore()
	h, err := NewHosted(HostedOptions{Holders: newFakeExecHolders(), Store: store, Sessions: newFakeExecSessions(), ExitDir: t.TempDir(), Locks: locks, OnRunning: wake, Now: func() time.Time { return time.UnixMilli(1700000000000) }})
	if err != nil {
		t.Fatal(err)
	}
	// No Start: these tests explicitly drive admission/lifecycle without a census.
	h.mu.Lock()
	h.started = true
	h.mu.Unlock()
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	return h, store
}

func hudChangesFixture(t *testing.T, locks LockProjector, wake func()) *Hosted {
	t.Helper()
	h, _ := hudChangesStoredFixture(t, locks, wake)
	return h
}

func hudChangesJob(t *testing.T, h *Hosted, owner, id, origin, domain string, terminal bool) *hostedJob {
	t.Helper()
	j := &hostedJob{row: HostedJobRow{ID: id, Owner: owner, Gen: 1, State: HostedRunning, StartedAt: 1, Command: "build", LockDomain: domain, LockLane: "build"}, origin: origin, out: h.rings.NewJob(""), done: make(chan struct{})}
	if err := h.admit(j); err != nil {
		t.Fatal(err)
	}
	if terminal {
		h.mu.Lock()
		j.row.State = HostedExited
		h.endLocked(j)
		j.endStored = true
		h.mu.Unlock()
	}
	return j
}

func hudChangesRead(t *testing.T, h *Hosted, s HUDScope, c string) HUDDelta {
	t.Helper()
	d, err := h.HUDChanges(s, c)
	if err != nil {
		t.Fatal(err)
	}
	if d.Cursor == "" {
		t.Fatal("missing cursor")
	}
	return d
}

func hudChangesApply(t *testing.T, h *Hosted, s HUDScope, model map[string]HostedSummary, d HUDDelta) {
	t.Helper()
	if d.Reset {
		clear(model)
	}
	// Remove the previous identity before applying a same-ID replacement.
	for _, id := range d.Removed {
		delete(model, id)
	}
	for _, row := range d.Upserts {
		model[row.ID] = row
	}
	var full []HostedSummary
	if s.AgentTree {
		owners := map[string]bool{s.Root: true}
		for owner, included := range s.Owners {
			owners[owner] = included
		}
		full = h.JobsForOwners(owners, OriginAgent)
	} else {
		full = h.Jobs(s.Root)
	}
	want := map[string]HostedSummary{}
	self, desc, finished := 0, 0, 0
	for _, row := range full {
		want[row.ID] = row
		if row.Terminal() {
			finished++
		} else if row.Owner == s.Root {
			self++
		} else {
			desc++
		}
	}
	if !reflect.DeepEqual(model, want) {
		t.Fatalf("incremental/full differ: model=%+v full=%+v", model, want)
	}
	if d.SelfRunning != self || d.DescendantRunning != desc || d.TotalFinished != finished {
		t.Fatalf("counts=%d/%d/%d want=%d/%d/%d", d.SelfRunning, d.DescendantRunning, d.TotalFinished, self, desc, finished)
	}
}

func TestHostedHUDChangesIndependentOutputReaders(t *testing.T) {
	for _, treeFirst := range []bool{false, true} {
		for _, endBetween := range []bool{false, true} {
			t.Run(fmt.Sprintf("treeFirst=%v/endBetween=%v", treeFirst, endBetween), func(t *testing.T) {
				var wakes atomic.Int64
				fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(), store: newMemHostedStore(), exitDir: t.TempDir(), onRunning: func() { wakes.Add(1) }}
				fx.open(time.Hour)
				t.Cleanup(func() { _ = fx.h.Close() })
				v := fx.asyncJob(HostedLaunch{})
				scopes := []HUDScope{{Root: "lead", OpenGen: 1}, {Root: "lead", OpenGen: 1, AgentTree: true, Owners: map[string]bool{"lead": true}}}
				if treeFirst {
					slices.Reverse(scopes)
				}
				cursors := []string{hudChangesRead(t, fx.h, scopes[0], "").Cursor, hudChangesRead(t, fx.h, scopes[1], "").Cursor}
				before := wakes.Load()
				for i := 0; i < 32; i++ {
					fx.holders.out(v.HolderID, "stdout", "x")
				}
				if wakes.Load() != before {
					t.Fatal("output emitted global wake")
				}
				fx.h.mu.Lock()
				pending := len(fx.h.hud.pendingOutput)
				fx.h.mu.Unlock()
				if pending != 1 {
					t.Fatalf("output IDs not coalesced: %d", pending)
				}
				for i, s := range scopes {
					if i == 1 && endBetween {
						fx.holders.exit(v.HolderID, 0)
					}
					d := hudChangesRead(t, fx.h, s, cursors[i])
					if d.Reset || len(d.Upserts) != 1 || d.Upserts[0].Written != 32 || d.Upserts[0].LastOutputAt == 0 {
						t.Fatalf("reader %d: %+v", i, d)
					}
					if i == 1 && endBetween && !d.Upserts[0].Terminal() {
						t.Fatal("terminal failed to absorb final output")
					}
					next := hudChangesRead(t, fx.h, s, d.Cursor)
					if next.Reset || len(next.Upserts)+len(next.Removed) != 0 || next.Cursor != d.Cursor {
						t.Fatalf("not settled: %+v", next)
					}
				}
			})
		}
	}
}

func TestHostedHUDChangesConversionPublicationAndFailure(t *testing.T) {
	for _, callback := range []bool{false, true} {
		t.Run(fmt.Sprintf("callback=%v", callback), func(t *testing.T) {
			var wakes atomic.Int64
			h := hudChangesFixture(t, nil, func() { wakes.Add(1) })
			j := hudChangesJob(t, h, "lead", "convert", OriginAgent, "", false)
			s := HUDScope{Root: "lead", OpenGen: 1}
			before := hudChangesRead(t, h, s, "")
			n := wakes.Load()
			var cb func(HostedView) error
			if callback {
				cb = func(v HostedView) error {
					d := hudChangesRead(t, h, s, before.Cursor)
					if d.Reset || len(d.Upserts) != 1 || !d.Upserts[0].Async {
						t.Fatalf("conversion unpublished in callback: %+v", d)
					}
					h.mu.Lock()
					j.row.State = HostedExited
					h.endLocked(j)
					h.mu.Unlock()
					h.deliver(j)
					if len(h.opts.Sessions.(*fakeExecSessions).noticeList()) != 0 {
						t.Fatal("notice preceded ID publication")
					}
					return nil
				}
			}
			h.convert(j, cb)
			d := hudChangesRead(t, h, s, before.Cursor)
			if d.Reset || len(d.Upserts) != 1 || !d.Upserts[0].Async || wakes.Load() <= n {
				t.Fatalf("conversion=%+v wakes=%d", d, wakes.Load()-n)
			}
			if callback && len(h.opts.Sessions.(*fakeExecSessions).noticeList()) != 1 {
				t.Fatal("completion not delivered after publication")
			}
			stable := wakes.Load()
			h.convert(j, nil)
			if wakes.Load() != stable {
				t.Fatal("no-op conversion woke")
			}
		})
	}
	// Failed launch is a real mutation path, including admission and spawn metadata.
	fx := newHostedFixture(t, time.Hour)
	t.Cleanup(func() { _ = fx.h.Close() })
	s := HUDScope{Root: "lead"}
	before := hudChangesRead(t, fx.h, s, "")
	fx.holders.mu.Lock()
	fx.holders.spawnErr = errors.New("fixture spawn refused")
	fx.holders.mu.Unlock()
	if _, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true}); err == nil {
		t.Fatal("wanted launch failure")
	}
	d := hudChangesRead(t, fx.h, s, before.Cursor)
	if d.Reset || len(d.Upserts) != 1 || d.Upserts[0].State != HostedFailed || d.SelfRunning != 0 || d.TotalFinished != 1 {
		t.Fatalf("failed launch: %+v", d)
	}
}

func TestHostedHUDChangesScopeEvictionsRetryAndReuse(t *testing.T) {
	var wakes atomic.Int64
	h := hudChangesFixture(t, nil, func() { wakes.Add(1) })
	scopes := []HUDScope{{Root: "lead", OpenGen: 1}, {Root: "lead", OpenGen: 1, AgentTree: true, Owners: map[string]bool{"lead": true, "child": true}}, {Root: "peer", OpenGen: 1}}
	models := []map[string]HostedSummary{{}, {}, {}}
	cursors := make([]string, len(scopes))
	for i := 0; i < 24; i++ {
		owner := []string{"lead", "child", "peer"}[i%3]
		origin := OriginAgent
		if i%4 == 0 {
			origin = OriginUser
		}
		hudChangesJob(t, h, owner, fmt.Sprintf("job-%02d", i), origin, "", true)
	}
	for _, owner := range []string{"lead", "child", "peer"} {
		hudChangesJob(t, h, owner, "active-"+owner, OriginAgent, "", false)
	}
	for i, s := range scopes {
		d := hudChangesRead(t, h, s, "")
		hudChangesApply(t, h, s, models[i], d)
		cursors[i] = d.Cursor
	}
	before := wakes.Load()
	h.pruneBeforeAdmit()
	if wakes.Load() != before {
		t.Fatal("no-op prune woke")
	}
	store := h.opts.Store.(*memHostedStore)
	store.mu.Lock()
	store.failDelete = true
	store.mu.Unlock()
	h.mu.Lock()
	h.opts.MaxHistoryJobs = 3
	h.mu.Unlock()
	h.pruneBeforeAdmit() // No admission follows: deletion batch itself must wake.
	if wakes.Load() != before+1 {
		t.Fatalf("prune wakes=%d", wakes.Load()-before)
	}
	h.mu.Lock()
	pending := len(h.deleting)
	h.mu.Unlock()
	if pending != 21 {
		t.Fatalf("burst tombstones=%d", pending)
	}
	for i, s := range scopes {
		d := hudChangesRead(t, h, s, cursors[i])
		if d.Reset {
			t.Fatal("burst should be in-window")
		}
		hudChangesApply(t, h, s, models[i], d)
		cursors[i] = d.Cursor
	}
	duplicate := &hostedJob{row: HostedJobRow{ID: "job-00", Owner: "lead", State: HostedRunning}, out: h.rings.NewJob(""), done: make(chan struct{})}
	if err := h.admit(duplicate); !errors.Is(err, errIDTaken) {
		t.Fatalf("failed delete lost reservation: %v", err)
	}
	store.mu.Lock()
	store.failDelete = false
	store.mu.Unlock()
	h.mu.Lock()
	retry, claim := h.claimRetriesLocked()
	h.mu.Unlock()
	h.forget(nil, retry, claim)
	for i, s := range scopes {
		d := hudChangesRead(t, h, s, cursors[i])
		if d.Reset || len(d.Upserts)+len(d.Removed) != 0 {
			t.Fatalf("store retry changed HUD: %+v", d)
		}
	}
	// Reuse an evicted ID for another owner. Old readers see removal, new ones see the replacement.
	if err := h.admit(&hostedJob{row: HostedJobRow{ID: "job-00", Owner: "peer", State: HostedRunning}, out: h.rings.NewJob(""), done: make(chan struct{})}); err != nil {
		t.Fatal(err)
	}
	for i, s := range scopes {
		d := hudChangesRead(t, h, s, cursors[i])
		hudChangesApply(t, h, s, models[i], d)
	}
	h.mu.Lock()
	old := &hostedJob{row: HostedJobRow{ID: "job-00", Owner: "lead", State: HostedRunning}, out: h.rings.NewJob("")}
	seq := h.hud.seq
	if h.hudTouchLocked(old) || seq != h.hud.seq {
		t.Error("retired pointer resurrected an index")
	}
	h.mu.Unlock()
}

// A successful production prune releases an ID before either independent
// scope reader needs to consume its tombstone. Removed must survive later
// changes to that ID, even when the replacement is already terminal.
func TestHostedHUDChangesReusedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, oldOwner, oldOrigin, newOwner, newOrigin string
	}{
		{"same-agent", "lead", OriginAgent, "lead", OriginAgent},
		{"same-user", "lead", OriginUser, "lead", OriginUser},
		{"descendant", "child", OriginAgent, "child", OriginAgent},
		{"outside-tree", "lead", OriginAgent, "peer", OriginAgent},
		{"inside-tree", "peer", OriginAgent, "lead", OriginAgent},
		{"within-tree", "lead", OriginAgent, "child", OriginAgent},
		{"agent-to-user", "lead", OriginAgent, "lead", OriginUser},
		{"user-to-agent", "lead", OriginUser, "lead", OriginAgent},
	} {
		for _, terminal := range []bool{false, true} {
			for _, treeFirst := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/terminal=%v/treeFirst=%v", tc.name, terminal, treeFirst), func(t *testing.T) {
					h := hudChangesFixture(t, nil, nil)
					lenIf := func(b bool) int {
						if b {
							return 1
						}
						return 0
					}
					const id = "exec_aaa"
					old := hudChangesJob(t, h, tc.oldOwner, id, tc.oldOrigin, "", true)
					// Pin the companion row so each prune releases the reused ID.
					// Later lifetimes complete after this row even at a frozen clock.
					companion := hudChangesJob(t, h, tc.oldOwner, "exec_zzz", OriginAgent, "", true)
					scopes := []HUDScope{
						{Root: "lead", OpenGen: 1},
						{Root: "lead", OpenGen: 1, AgentTree: true, Owners: map[string]bool{"child": true, "peer": false}},
						{Root: "child", OpenGen: 1},
						{Root: "peer", OpenGen: 1},
					}
					if treeFirst {
						scopes[0], scopes[1] = scopes[1], scopes[0]
					}
					type reader struct {
						scope          HUDScope
						cursor         string
						model          map[string]HostedSummary
						afterRemoval   bool
						finalOnly      bool
						pendingRemoval bool
					}
					var readers []reader
					for _, scope := range scopes {
						for readAt := 0; readAt < 3; readAt++ {
							d := hudChangesRead(t, h, scope, "")
							model := map[string]HostedSummary{}
							hudChangesApply(t, h, scope, model, d)
							readers = append(readers, reader{scope: scope, cursor: d.Cursor, model: model, afterRemoval: readAt == 1, finalOnly: readAt == 2})
						}
					}
					h.mu.Lock()
					companion.holderPinned = true
					h.opts.MaxHistoryJobs = 1
					h.mu.Unlock()
					for lifetime := 1; lifetime <= 3; lifetime++ {
						h.pruneBeforeAdmit()
						h.mu.Lock()
						gone := h.jobs[id] == nil && h.deleting[id] == nil
						h.mu.Unlock()
						if !gone {
							t.Fatal("production prune did not release the previous identity")
						}
						for i := range readers {
							r := &readers[i]
							r.pendingRemoval = r.pendingRemoval || hudScopeIncludes(r.scope, old.row.Owner, old.origin)
							if !r.afterRemoval {
								continue
							}
							d := hudChangesRead(t, h, r.scope, r.cursor)
							wantRemoved := hudScopeIncludes(r.scope, old.row.Owner, old.origin)
							if d.Reset || len(d.Upserts) != 0 || len(d.Removed) != lenIf(wantRemoved) || (wantRemoved && d.Removed[0] != id) {
								t.Fatalf("scope=%+v removal before admit: %+v", r.scope, d)
							}
							hudChangesApply(t, h, r.scope, r.model, d)
							r.cursor = d.Cursor
							r.pendingRemoval = false
						}
						owner, origin := tc.newOwner, tc.newOrigin
						if lifetime%2 == 0 {
							owner, origin = tc.oldOwner, tc.oldOrigin
						}
						j := hudChangesJob(t, h, owner, id, origin, "", terminal)
						// Repeated upserts must not overwrite an earlier tombstone.
						h.mu.Lock()
						for change := 0; change < 3; change++ {
							j.row.Error = fmt.Sprintf("lifetime=%d/change=%d", lifetime, change)
							h.hudTouchLocked(j)
						}
						h.mu.Unlock()
						for i := range readers {
							r := &readers[i]
							// A lagging reader must coalesce three lifetimes into one
							// removal plus the current in-scope replacement.
							if r.finalOnly && lifetime < 3 {
								continue
							}
							d := hudChangesRead(t, h, r.scope, r.cursor)
							wantRemoved := r.pendingRemoval
							wantUpsert := hudScopeIncludes(r.scope, owner, origin)
							if d.Reset || len(d.Removed) != lenIf(wantRemoved) || (wantRemoved && d.Removed[0] != id) || len(d.Upserts) != lenIf(wantUpsert) {
								t.Fatalf("lifetime=%d scope=%+v afterRemoval=%v removed=%v upsert=%v: %+v", lifetime, r.scope, r.afterRemoval, wantRemoved, wantUpsert, d)
							}
							if wantUpsert && (d.Upserts[0].ID != id || d.Upserts[0].Terminal() != terminal || d.Upserts[0].Error != j.row.Error) {
								t.Fatalf("replacement differs: %+v", d.Upserts)
							}
							// The helper applies Removed BEFORE Upserts, preserving the
							// replacement while retiring the previous identity.
							hudChangesApply(t, h, r.scope, r.model, d)
							r.cursor = d.Cursor
							r.pendingRemoval = false
							stable := hudChangesRead(t, h, r.scope, r.cursor)
							if stable.Reset || stable.Cursor != r.cursor || len(stable.Upserts)+len(stable.Removed) != 0 {
								t.Fatalf("replacement did not settle: %+v", stable)
							}
						}
						if !terminal {
							h.mu.Lock()
							j.row.State = HostedExited
							h.endLocked(j)
							j.endStored = true
							h.mu.Unlock()
						}
						old = j
					}
				})
			}
		}
	}
}

func TestHostedHUDChangesRejectedAdmissionActiveCap(t *testing.T) {
	var wakes atomic.Int64
	h, store := hudChangesStoredFixture(t, nil, func() { wakes.Add(1) })
	for i := 0; i < 8; i++ {
		hudChangesJob(t, h, "lead", fmt.Sprint(i), OriginAgent, "", true)
	}
	for i := 0; i < HostedMaxJobs; i++ {
		hudChangesJob(t, h, "lead", fmt.Sprintf("active-%d", i), OriginAgent, "", false)
	}
	s := HUDScope{Root: "lead"}
	before := hudChangesRead(t, h, s, "")
	h.mu.Lock()
	h.opts.MaxHistoryJobs = 2
	h.mu.Unlock()
	n := wakes.Load()
	j := &hostedJob{row: HostedJobRow{ID: "rejected", Owner: "lead", State: HostedRunning}, out: h.rings.NewJob(""), done: make(chan struct{})}
	h.pruneBeforeAdmit() // Launch performs this before attempting admission.
	if err := h.admit(j); err == nil {
		t.Fatal("active cap must reject")
	}
	d := hudChangesRead(t, h, s, before.Cursor)
	want := []string{"0", "1", "2", "3", "4", "5"}
	if d.Reset || !slices.Equal(d.Removed, want) || !slices.Equal(store.deleted, want) || len(d.Upserts) != 0 ||
		d.SelfRunning != HostedMaxJobs || d.TotalFinished != 2 || wakes.Load() != n+1 {
		t.Fatalf("rejected admission lost prune: %+v deleted=%v wakes=%d", d, store.deleted, wakes.Load()-n)
	}
}

func TestHostedHUDChangesRejectedAdmissionPrunesAndUnwinds(t *testing.T) {
	const overflowErr = "exec: retained history is full; waiting for protected finished jobs to become eligible"
	for _, tc := range []struct {
		name      string
		ceiling   int
		eligible  []string
		wantWakes int64
	}{
		{"guarded overflow", 1, nil, 0},
		{"partial prune", 1, []string{"a0", "a1"}, 1},
		{"at ceiling", 2, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wakes atomic.Int64
			h, store := hudChangesStoredFixture(t, nil, func() { wakes.Add(1) })
			for _, id := range tc.eligible {
				hudChangesJob(t, h, "lead", id, OriginAgent, "", true)
			}
			guarded := []*hostedJob{
				hudChangesJob(t, h, "lead", "g0", OriginAgent, "", true),
				hudChangesJob(t, h, "lead", "g1", OriginAgent, "", true),
			}
			j := &hostedJob{row: HostedJobRow{ID: "new", Owner: "lead", State: HostedRunning, StartedAt: 1, Command: "build"}, origin: OriginAgent, out: h.rings.NewJob(""), done: make(chan struct{})}
			h.mu.Lock()
			for _, g := range guarded {
				g.holderPinned = true
			}
			h.opts.MaxHistoryJobs = tc.ceiling
			h.recordEvictedLocked("new", "lead", "earlier")
			guardBytes := guarded[0].metadataBytes + guarded[1].metadataBytes
			seq, entries := h.hud.seq, h.hud.n
			h.mu.Unlock()

			scope := HUDScope{Root: "lead"}
			model := map[string]HostedSummary{}
			base := hudChangesRead(t, h, scope, "")
			hudChangesApply(t, h, scope, model, base)
			wakes.Store(0)
			err := h.admit(j)
			d := hudChangesRead(t, h, scope, base.Cursor)
			hudChangesApply(t, h, scope, model, d)
			if wakes.Load() != tc.wantWakes {
				t.Fatalf("admission wakes=%d, want %d", wakes.Load(), tc.wantWakes)
			}
			var removed []string
			if len(guarded) > tc.ceiling {
				if err == nil || err.Error() != overflowErr {
					t.Fatalf("guarded overflow admission err=%v", err)
				}
				if d.Reset || !slices.Equal(d.Removed, tc.eligible) || len(d.Upserts) != 0 || d.SelfRunning != 0 || d.TotalFinished != len(guarded) {
					t.Fatalf("guarded rejection delta: %+v", d)
				}
				if len(tc.eligible) == 0 && d.Cursor != base.Cursor {
					t.Fatal("rejection without drops advanced the HUD cursor")
				}
				if owners, agents := h.RunningOwners(), h.RunningAgentOwners(); owners["lead"] != 0 || agents["lead"] != 0 || !slices.Equal(store.deleted, tc.eligible) {
					t.Fatalf("rejection owners=%v agent=%v deleted=%v", owners, agents, store.deleted)
				}
				func() {
					h.mu.Lock()
					defer h.mu.Unlock()
					assertRetentionIndex(t, h)
					if h.hud.seq != seq+uint64(len(tc.eligible)) || h.hud.n != entries+len(tc.eligible) {
						t.Fatalf("journal advanced by %d sequences, %d entries", h.hud.seq-seq, h.hud.n-entries)
					}
					if h.jobs["new"] != nil || j.metadataBytes != 0 || h.retention.bytes != guardBytes || len(h.deleting) != 0 {
						t.Fatalf("rejection charged %d, retained %d bytes, claims=%v", j.metadataBytes, h.retention.bytes, h.deleting)
					}
					if h.evicted["new"] != (hostedEviction{owner: "lead", reason: "earlier"}) || len(h.evicted) != len(tc.eligible)+1 {
						t.Fatalf("rejection changed eviction records: %+v", h.evicted)
					}
					for _, g := range guarded {
						if h.jobs[g.row.ID] != g || !g.holderPinned || g.row.State != HostedExited {
							t.Fatalf("guarded row %s changed", g.row.ID)
						}
						g.holderPinned = false
					}
				}()

				// Retry the same ID. Only the oldest released row should go.
				err = h.admit(j)
				d = hudChangesRead(t, h, scope, d.Cursor)
				hudChangesApply(t, h, scope, model, d)
				removed = []string{"g0"}
			}
			if err != nil {
				t.Fatalf("admit at ceiling or after guard release: %v", err)
			}
			if d.Reset || !slices.Equal(d.Removed, removed) || len(d.Upserts) != 1 || d.Upserts[0].ID != "new" ||
				d.Upserts[0].Terminal() || d.SelfRunning != 1 || d.TotalFinished != tc.ceiling {
				t.Fatalf("successful admission delta: %+v", d)
			}
			deleted := slices.Concat(tc.eligible, removed)
			if owners, agents := h.RunningOwners(), h.RunningAgentOwners(); owners["lead"] != 1 || agents["lead"] != 1 || !slices.Equal(store.deleted, deleted) {
				t.Fatalf("admission owners=%v agent=%v deleted=%v", owners, agents, store.deleted)
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			assertRetentionIndex(t, h)
			if h.jobs["new"] != j || j.metadataBytes != residentJobMetadataBytes(j) || len(h.deleting) != 0 {
				t.Fatalf("admission charge=%d claims=%v", j.metadataBytes, h.deleting)
			}
			if _, ok := h.evicted["new"]; ok || len(h.evicted) != len(deleted) {
				t.Fatalf("stale eviction records: %+v", h.evicted)
			}
			for _, g := range guarded[len(removed):] {
				if h.jobs[g.row.ID] != g {
					t.Fatalf("lost retained row %s", g.row.ID)
				}
			}
			for _, id := range deleted {
				if ev := h.evicted[id]; h.jobs[id] != nil || ev.owner != "lead" || !strings.Contains(ev.reason, "finished history jobs") {
					t.Fatalf("expected history eviction of %s, got %+v", id, ev)
				}
			}
		})
	}
}

func TestHostedHUDChangesRejectedAdmissionByteBudgetSuccess(t *testing.T) {
	h, store := hudChangesStoredFixture(t, nil, nil)
	old := hudChangesJob(t, h, "lead", "old", OriginAgent, "", true)
	j := &hostedJob{row: HostedJobRow{ID: "new", Owner: "lead", State: HostedRunning, StartedAt: 1, Command: "build"}, origin: OriginAgent, out: h.rings.NewJob(""), done: make(chan struct{})}
	charge := residentJobMetadataBytes(j)
	// Either job fits alone. Reserving the new charge must evict the old row.
	limit := max(old.metadataBytes, charge)
	h.mu.Lock()
	h.opts.MaxResidentBytes = limit
	h.mu.Unlock()
	scope := HUDScope{Root: "lead"}
	model := map[string]HostedSummary{}
	base := hudChangesRead(t, h, scope, "")
	hudChangesApply(t, h, scope, model, base)
	wantReason := fmt.Sprintf("resident bytes %d > limit %d", old.metadataBytes+charge, limit)
	if err := h.admit(j); err != nil {
		t.Fatal(err)
	}
	d := hudChangesRead(t, h, scope, base.Cursor)
	hudChangesApply(t, h, scope, model, d)
	if d.Reset || !slices.Equal(d.Removed, []string{"old"}) || !slices.Equal(store.deleted, d.Removed) ||
		len(d.Upserts) != 1 || d.Upserts[0].ID != "new" || d.SelfRunning != 1 || d.TotalFinished != 0 {
		t.Fatalf("byte-budget delta=%+v deleted=%v", d, store.deleted)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	assertRetentionIndex(t, h)
	if h.jobs["new"] != j || h.jobs["old"] != nil || j.metadataBytes != charge || h.retention.bytes != charge || len(h.deleting) != 0 {
		t.Fatalf("charge=%d bytes=%d claims=%v", j.metadataBytes, h.retention.bytes, h.deleting)
	}
	if ev := h.evicted["old"]; ev.owner != "lead" || ev.reason != wantReason {
		t.Fatalf("byte-budget eviction=%+v, want %q", ev, wantReason)
	}
}

func TestHostedHUDJournalOriginAccounting(t *testing.T) {
	for _, tc := range []struct {
		origin string
		want   hostedHUDOrigin
		name   string
	}{
		{OriginAgent, hostedHUDAgentOrigin, OriginAgent},
		{OriginUser, hostedHUDUserOrigin, OriginUser},
		{"", hostedHUDAgentOrigin, OriginAgent},
		{"unknown", hostedHUDAgentOrigin, OriginAgent},
	} {
		t.Run(tc.origin, func(t *testing.T) {
			h := hudChangesFixture(t, nil, nil)
			row := HostedSummary{ID: "job", Owner: "lead", Origin: tc.origin}
			h.mu.Lock()
			h.hudAppendLocked(row)
			h.hudRecordLocked(row, true)
			entries := [2]hostedHUDChange{h.hud.journal[0], h.hud.journal[1]}
			bytes := h.hud.bytes
			h.mu.Unlock()
			wantBytes := 96 + len(row.ID) + len(row.Owner) + len(tc.name)
			for i, c := range entries {
				if c.origin != tc.want || c.origin.name() != tc.name || c.removed != (i == 1) || c.bytes() != wantBytes {
					t.Fatalf("entry %d: %+v bytes=%d want=%d", i, c, c.bytes(), wantBytes)
				}
			}
			if bytes != 2*wantBytes {
				t.Fatalf("accounted bytes=%d want=%d", bytes, 2*wantBytes)
			}
			t.Logf("normalized origin=%s bytes/entry=%d fixed journal array=%d", tc.name, wantBytes, unsafe.Sizeof(h.hud.journal))
		})
	}
}

func TestHostedHUDChangesCursorBoundaries(t *testing.T) {
	h := hudChangesFixture(t, nil, nil)
	hudChangesJob(t, h, "lead", "a", OriginAgent, "", false)
	scope := HUDScope{Root: "lead", OpenGen: 1}
	initial := hudChangesRead(t, h, scope, "")
	other := hudChangesFixture(t, nil, nil)
	for name, cursor := range map[string]string{"malformed": "?", "tampered": initial.Cursor[:95] + "!", "future": h.hudCursor(hudScopeBinding(scope), h.hud.seq+1), "epoch": hudChangesRead(t, other, scope, "").Cursor} {
		t.Run(name, func(t *testing.T) {
			if !hudChangesRead(t, h, scope, cursor).Reset {
				t.Fatal("cursor did not reset")
			}
		})
	}
	for name, s := range map[string]HUDScope{"generation": {Root: "lead", OpenGen: 2}, "owner": {Root: "peer", OpenGen: 1}, "tree": {Root: "lead", OpenGen: 1, AgentTree: true}, "presentation": {Root: "lead", OpenGen: 1, Presentation: [32]byte{1}}} {
		t.Run(name, func(t *testing.T) {
			if !hudChangesRead(t, h, s, initial.Cursor).Reset {
				t.Fatal("scope cursor did not reset")
			}
		})
	}
	for _, tc := range []struct {
		name  string
		width int
	}{{"entry", 1}, {"bytes", 256}} {
		t.Run(tc.name, func(t *testing.T) {
			h := hudChangesFixture(t, nil, nil)
			s := HUDScope{Root: "lead"}
			base := hudChangesRead(t, h, s, "")
			// Test the production ring independently of mutation coalescing.
			row := HostedSummary{ID: strings.Repeat("x", tc.width), Owner: "lead", Origin: OriginAgent}
			capN := min(hostedHUDJournalEntries, hostedHUDJournalBytes/hostedHUDChange{id: row.ID, owner: row.Owner, origin: hostedHUDAgentOrigin}.bytes())
			h.mu.Lock()
			for i := 0; i < capN; i++ {
				h.hudAppendLocked(row)
			}
			atCap := h.hud.bytes
			h.mu.Unlock()
			if hudChangesRead(t, h, s, base.Cursor).Reset {
				t.Fatal("premature overflow")
			}
			h.mu.Lock()
			h.hudAppendLocked(row)
			count, bytes, floor := h.hud.n, h.hud.bytes, h.hud.floor
			h.mu.Unlock()
			if count != capN || bytes > hostedHUDJournalBytes || floor == 0 || !hudChangesRead(t, h, s, base.Cursor).Reset {
				t.Fatalf("count=%d bytes=%d floor=%d", count, bytes, floor)
			}
			if tc.name == "entry" && atCap >= hostedHUDJournalBytes {
				t.Fatal("byte cap masked entry cap")
			}
			if tc.name == "bytes" && count >= hostedHUDJournalEntries {
				t.Fatal("entry cap masked byte cap")
			}
			t.Logf("%s overflow: entries=%d accounted bytes=%d fixed journal array=%d", tc.name, count, bytes, unsafe.Sizeof(h.hud.journal))
			current := hudChangesRead(t, h, s, "")
			h.mu.Lock()
			h.hudAppendLocked(HostedSummary{ID: strings.Repeat("x", hostedHUDJournalBytes+1), Owner: "lead"})
			n, b := h.hud.n, h.hud.bytes
			h.mu.Unlock()
			if n != 0 || b != 0 || !hudChangesRead(t, h, s, current.Cursor).Reset {
				t.Fatal("oversized identity retained")
			}
		})
	}
}

func TestHostedHUDChangesRestoreSeedsIndexesAndEpoch(t *testing.T) {
	h := hudChangesFixture(t, nil, nil)
	j := hudChangesJob(t, h, "lead", "restored", OriginAgent, "domain", true)
	h.mu.Lock()
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	h.save(j, row, rev)
	scope := HUDScope{Root: "lead", OpenGen: 1}
	before := hudChangesRead(t, h, scope, "")
	store := h.opts.Store
	restored, err := NewHosted(HostedOptions{Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), Store: store, ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	d := hudChangesRead(t, restored, scope, before.Cursor)
	if !d.Reset || len(d.Upserts) != 1 || d.TotalFinished != 1 || d.SelfRunning != 0 {
		t.Fatalf("restore=%+v", d)
	}
	restored.mu.Lock()
	indexed := restored.hud.domains["domain"]["restored"] != nil
	restored.mu.Unlock()
	if !indexed {
		t.Fatal("restored terminal domain absent from retained index")
	}
}

type hudChangesCostProjector struct {
	testLockProjector
	cached   atomic.Int64
	outcomes atomic.Int64
	tracked  atomic.Int64
}

func (p *hudChangesCostProjector) CachedStatus(string, string) (string, int) {
	p.cached.Add(1)
	return "queued", 1
}
func (p *hudChangesCostProjector) LockOutcome(string) string { p.outcomes.Add(1); return "" }
func (p *hudChangesCostProjector) Track(string, LockMeta)    { p.tracked.Add(1) }

func TestHostedHUDChangesProductionScale(t *testing.T) {
	p := &hudChangesCostProjector{}
	var wakes atomic.Int64
	h := hudChangesFixture(t, p, func() { wakes.Add(1) })
	// Admission and endLocked are production paths. All retained rows have domains,
	// so cached projector lookups expose accidental history enrichment.
	for i := 0; i < 4096; i++ {
		hudChangesJob(t, h, "lead", fmt.Sprintf("exec_%036d", i), OriginAgent, fmt.Sprintf("%08x-0000-0000-0000-000000000000", i), true)
	}
	active := make([]*hostedJob, 8)
	for i := range active {
		active[i] = hudChangesJob(t, h, "lead", fmt.Sprintf("active-%036d", i), OriginAgent, fmt.Sprintf("%08x-0000-0000-0000-000000000000", 4096+i), false)
	}
	scope := HUDScope{Root: "lead", OpenGen: 1}
	reset := hudChangesRead(t, h, scope, "")
	if len(reset.Upserts) != 4104 || reset.TotalFinished != 4096 || reset.SelfRunning != 8 {
		t.Fatalf("scale reset: rows=%d counts=%d/%d", len(reset.Upserts), reset.TotalFinished, reset.SelfRunning)
	}
	fullBytes, _ := json.Marshal(h.Jobs("lead"))
	beforeOps := wsstate.FileIOCounters()["file_io_total"]
	p.cached.Store(0)
	p.outcomes.Store(0)
	p.tracked.Store(0)
	wakes.Store(0)
	cursor := reset.Cursor
	maxBytes := 0
	for i := 0; i < 128; i++ {
		h.mu.Lock()
		active[i%8].row.Error = fmt.Sprint(i)
		if !h.hudTouchLocked(active[i%8]) {
			t.Error("mutation ignored")
		}
		h.mu.Unlock()
		h.hudChanged()
		d := hudChangesRead(t, h, scope, cursor)
		if d.Reset || len(d.Upserts) != 1 || len(d.Removed) != 0 || d.TotalFinished != 4096 || d.SelfRunning != 8 {
			t.Fatalf("churn: %+v", d)
		}
		b, _ := json.Marshal(d)
		maxBytes = max(maxBytes, len(b))
		cursor = d.Cursor
	}
	calls := p.cached.Load()
	if calls != 128 || p.outcomes.Load() != 128 || p.tracked.Load() != 0 || wakes.Load() != 128 {
		t.Fatalf("hot path: cached=%d outcomes=%d track=%d wakes=%d", calls, p.outcomes.Load(), p.tracked.Load(), wakes.Load())
	}
	if ops := wsstate.FileIOCounters()["file_io_total"] - beforeOps; ops != 0 {
		t.Fatalf("hot HUD file ops=%d", ops)
	}
	before := p.cached.Load()
	beforeOutcomes := p.outcomes.Load()
	legacy := h.Jobs("lead")
	legacyCalls := p.cached.Load() - before
	legacyOutcomes := p.outcomes.Load() - beforeOutcomes
	if len(legacy) != 4104 || legacyCalls != 8 || legacyOutcomes != 4104 {
		t.Fatalf("legacy counts rows=%d cached=%d outcomes=%d", len(legacy), legacyCalls, legacyOutcomes)
	}
	// Terminal rows bypass CachedStatus; full responses still copy/sort all 4104 summaries.
	if maxBytes*100 >= len(fullBytes) {
		t.Fatalf("delta bytes=%d full=%d", maxBytes, len(fullBytes))
	}
	h.mu.Lock()
	n, bytes := h.hud.n, h.hud.bytes
	h.mu.Unlock()
	t.Logf("4096 terminal + 8 active: reset/full rows=4104 bytes=%d; 128 churn reads rows=1 max bytes=%d outcome enrichment=1/read vs legacy=%d/read; cached status=1/read vs legacy=%d/read; wakes=1/change tracking=0 file ops=0; journal entries=%d accounted bytes=%d caps=%d/%d fixed-array bytes=%d (accounting is not a heap allocation measurement)", len(fullBytes), maxBytes, legacyOutcomes, legacyCalls, n, bytes, hostedHUDJournalEntries, hostedHUDJournalBytes, unsafe.Sizeof(h.hud.journal))
}

func TestHostedHUDChangesConcurrentStopOutputAndReaders(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	t.Cleanup(func() { _ = fx.h.Close() })
	v := fx.asyncJob(HostedLaunch{})
	other := fx.asyncJob(HostedLaunch{Owner: "other"})
	readers := []struct {
		scope  HUDScope
		cursor string
		model  map[string]HostedSummary
		ready  chan struct{}
	}{
		{scope: HUDScope{Root: "lead"}},
		{scope: HUDScope{Root: "other"}},
		{scope: HUDScope{Root: "lead", AgentTree: true, Owners: map[string]bool{"lead": true, "other": true}}},
	}
	for i := range readers {
		r := &readers[i]
		r.model, r.ready = map[string]HostedSummary{}, make(chan struct{})
		d := hudChangesRead(t, fx.h, r.scope, "")
		hudChangesApply(t, fx.h, r.scope, r.model, d)
		r.cursor = d.Cursor
	}

	stopEntered, releaseExit := make(chan struct{}), make(chan struct{})
	continueOutput := make(chan struct{})
	var stopOnce, exitOnce, outputOnce sync.Once
	releaseStop := func() { exitOnce.Do(func() { close(releaseExit) }) }
	releaseOutput := func() { outputOnce.Do(func() { close(continueOutput) }) }
	var wg sync.WaitGroup
	t.Cleanup(func() {
		releaseOutput()
		releaseStop()
		wg.Wait()
	})
	// wsholder.Sink dispatches in order per holder (wsholder/manager.go).
	// The fake assigns Seq before dispatching outside its mutex, so hold this
	// holder's simulated exit until its output is delivered. The hook runs
	// outside that mutex: the independent holder and readers must still progress.
	fx.holders.mu.Lock()
	fx.holders.beforeStop = func(id string) {
		if id == v.HolderID {
			// HolderEvent also stops the holder asynchronously after exit.
			stopOnce.Do(func() { close(stopEntered) })
			<-releaseExit
		}
	}
	fx.holders.mu.Unlock()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := fx.h.StopByUser("lead", v.ID); err != nil {
			t.Error(err)
		}
	}()
	hudChangesWait(t, stopEntered, "user stop entered holder before exit")

	firstOutput := []chan struct{}{make(chan struct{}), make(chan struct{})}
	var activity sync.WaitGroup
	for i, job := range []HostedView{v, other} {
		wg.Add(1)
		activity.Add(1)
		go func(i int, job HostedView) {
			defer wg.Done()
			defer activity.Done()
			for n := 0; n < 64; n++ {
				fx.holders.out(job.HolderID, "stdout", "x")
				if _, err := fx.h.ReadOutput(job.Owner, job.ID, 0, 64); err != nil {
					t.Error(err)
				}
				if n == 0 {
					close(firstOutput[i])
					<-continueOutput
				}
			}
		}(i, job)
	}
	for i := range readers {
		wg.Add(1)
		activity.Add(1)
		go func(i int) {
			defer wg.Done()
			defer activity.Done()
			for _, ready := range firstOutput {
				<-ready
			}
			r := &readers[i]
			for n := 0; n < 64; n++ {
				d, err := fx.h.HUDChanges(r.scope, r.cursor)
				if err != nil {
					t.Error(err)
					return
				}
				if d.Reset || d.Cursor == "" || len(d.Removed) != 0 {
					t.Errorf("reader %d lost incremental continuity: %+v", i, d)
					return
				}
				for _, row := range d.Upserts {
					r.model[row.ID] = row
				}
				r.cursor = d.Cursor
				if n == 0 {
					close(r.ready)
					<-continueOutput
				}
			}
		}(i)
	}
	activityDone, done := make(chan struct{}), make(chan struct{})
	go func() {
		activity.Wait()
		close(activityDone)
	}()
	go func() {
		wg.Wait()
		close(done)
	}()
	for i := range readers {
		hudChangesWait(t, readers[i].ready, fmt.Sprintf("reader %d observed output while stop held", i))
	}
	releaseOutput()
	hudChangesWait(t, activityDone, "both holders output and incremental readers complete while stop held")
	releaseStop()
	hudChangesWait(t, done, "user stop and concurrent readers complete")

	for i := range readers {
		r := &readers[i]
		// Catch up from each reader's own rolling cursor; a fresh reset would
		// conceal a cursor that advanced past an omitted output or terminal row.
		d := hudChangesRead(t, fx.h, r.scope, r.cursor)
		if d.Reset || len(d.Removed) != 0 {
			t.Fatalf("reader %d final continuity: %+v", i, d)
		}
		hudChangesApply(t, fx.h, r.scope, r.model, d)
		wantRows, wantSelf, wantDesc, wantFinished := 1, 0, 0, 1
		if r.scope.AgentTree {
			wantRows, wantDesc = 2, 1
		} else if r.scope.Root == "other" {
			wantSelf, wantFinished = 1, 0
		}
		if len(r.model) != wantRows || d.SelfRunning != wantSelf || d.DescendantRunning != wantDesc || d.TotalFinished != wantFinished {
			t.Fatalf("reader %d final rows=%d delta=%+v", i, len(r.model), d)
		}
		if r.scope.Root == "lead" {
			row := r.model[v.ID]
			if !row.StoppedByUser || row.State != HostedStopped || !row.Terminal() || row.Written != 64 || d.SelfRunning != 0 || d.TotalFinished != 1 {
				t.Fatalf("reader %d final stopped row=%+v delta=%+v", i, row, d)
			}
		}
		if r.scope.Root == "other" || r.scope.AgentTree {
			row := r.model[other.ID]
			if row.Terminal() || row.Written != 64 || row.StoppedByUser {
				t.Fatalf("reader %d independent row=%+v", i, row)
			}
		}
		stable := hudChangesRead(t, fx.h, r.scope, d.Cursor)
		if stable.Reset || stable.Cursor != d.Cursor || len(stable.Upserts)+len(stable.Removed) != 0 {
			t.Fatalf("reader %d not settled for 304: %+v", i, stable)
		}
		hudChangesApply(t, fx.h, r.scope, r.model, stable)
	}
}

// Every select wait below uses event boundaries, never scheduling windows.
func hudChangesWait(t *testing.T, ch <-chan struct{}, name string) {
	t.Helper()
	wstestutil.WaitSignal(t, name, ch)
}
