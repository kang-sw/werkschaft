package wslock

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Freeze the v1 peer reader/writer before yield support. Each controller
// publishes only its own generations and decodes peer records permissively.
type baselineYieldRecord struct {
	Workspace  *Workspace `json:"workspace,omitempty"`
	Version    int        `json:"version"`
	Identity   Identity   `json:"identity"`
	Capacity   int        `json:"capacity"`
	Priority   string     `json:"priority"`
	Owner      string     `json:"owner,omitempty"`
	Exclusive  bool       `json:"exclusive"`
	Slot       int        `json:"slot,omitempty"`
	Slots      []int      `json:"slots,omitempty"`
	AcquiredAt int64      `json:"acquired_at,omitempty"`
	Tier       string     `json:"tier,omitempty"`
}

func publishUnsupportedWaiter(t *testing.T, l *Lock, s *supervisor, ticket uint64, kind string) entry {
	t.Helper()
	if kind == "wave1" {
		return publishLegacy(t, l, s, ticket, "waiting")
	}
	r := baselineYieldRecord{Version: 1, Identity: s.domain.Identity(), Owner: "old", Capacity: 2, Priority: PriorityNormal}
	var payload any = r
	if kind == "false" {
		payload = struct {
			baselineYieldRecord
			YieldCapable bool `json:"yield_capable"`
		}{r, false}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	e := entry{boot: l.boot, id: r.Identity.Domain, ticket: ticket, generation: 1, phase: "waiting"}
	e.name = e.filename()
	staged := filepath.Join(l.dir, ".tmp", e.name)
	if err := os.WriteFile(staged, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, filepath.Join(l.dir, e.name)); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestExclusiveYieldV1Reopen(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	s := startSupervisor(t)
	id := s.domain.Identity()
	a := &Lease{lock: l, domain: s.domain, Capacity: 2, Owner: "new", Exclusive: true,
		Priority: PriorityNormal, entry: entry{boot: l.boot, id: id.Domain, ticket: normalTicketBase}}
	t.Cleanup(func() {
		if a.file != nil {
			if err := a.file.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	// Include tentative withdrawal and inspect done before directory GC.
	for i, phase := range []string{"waiting", "held", "waiting", "done"} {
		if phase == "held" {
			a.Slots = []int{0, 1}
		}
		if err := a.publish(phase); err != nil {
			t.Fatal(err)
		}
		f, err := openReadFile(filepath.Join(l.dir, a.entry.name))
		if err != nil {
			t.Fatal(err)
		}
		var old baselineYieldRecord
		err = json.NewDecoder(f).Decode(&old)
		closeErr := f.Close()
		want := baselineYieldRecord{Version: 1, Identity: id, Capacity: 2, Owner: "new",
			Exclusive: true, Priority: PriorityNormal, Slots: a.Slots}
		if err != nil || closeErr != nil || !reflect.DeepEqual(old, want) {
			t.Fatalf("baseline read %s: %+v err=%v close=%v", phase, old, err, closeErr)
		}
		if i == 0 {
			// Baseline writes beside the new lease, never over it.
			for j, kind := range []string{"absent", "false", "wave1"} {
				publishUnsupportedWaiter(t, l, startSupervisor(t), normalTicketBase+1+uint64(j), kind)
			}
		}
		reopened := testLock(t, l.dir, Options{})
		p, err := reopened.loadPeer(a.entry)
		if err != nil || !p.metadata().YieldCapable {
			t.Fatalf("missing capability on reopened %s: %v", phase, err)
		}
		if phase == "done" {
			continue
		}
		entries, err := reopened.list()
		if err != nil || len(entries) != 4 {
			t.Fatalf("reopen: %+v err=%v", entries, err)
		}
		for j, other := range entries[1:] {
			p, err := reopened.loadPeer(other)
			if err != nil {
				t.Fatal(err)
			}
			m := p.waiterMetadata(other)
			if m.YieldCapable || m.Legacy != (j == 2) || !m.Legacy && (m.Owner != "old" || m.Capacity != 2 || m.Priority != PriorityNormal) {
				t.Fatalf("reopened unsupported peer %d: %+v", j, m)
			}
		}
	}
}

func TestExclusiveYieldMixedArrivalOrder(t *testing.T) {
	for _, order := range []string{"baseline-first", "exclusive-first"} {
		t.Run(order, func(t *testing.T) {
			l := testLock(t, t.TempDir(), Options{})
			holder := startSlotRun(t, l.dir, AcquireOptions{Capacity: 2})
			holder.acquired(t)
			old := startSupervisor(t)
			var other entry
			if order == "baseline-first" {
				other = publishUnsupportedWaiter(t, l, old, normalTicketBase+1, "absent")
			}
			x := startSlotRun(t, l.dir, AcquireOptions{Capacity: 2, Exclusive: true})
			x.waitBlocked(t, 0)
			if order == "exclusive-first" {
				other = publishUnsupportedWaiter(t, l, old, normalTicketBase+2, "absent")
				x.waitBlocked(t, x.blocked.Load()+1)
			}
			holder.release(t)
			if order == "baseline-first" {
				x.waitBlocked(t, x.blocked.Load()+1)
			} else {
				// The old reader drains behind x. Yielding here would deadlock.
				x.acquired(t)
			}
			if err := l.remove(other.filename()); err != nil {
				t.Fatal(err)
			}
			x.release(t)
		})
	}
}

func checkYieldSteadyScans(t *testing.T, r *slotRun) {
	t.Helper()
	// Allow one scan already in flight at the change, then measure fresh scans.
	r.waitBlocked(t, r.blocked.Load()+1)
	before := r.lock.CountFileIO()
	r.waitBlocked(t, r.blocked.Load()+3)
	after := r.lock.CountFileIO()
	if after.Listings < before.Listings+3 || after.Opens != before.Opens || after.Reads != before.Reads {
		t.Fatalf("unchanged waiter scans: %+v -> %+v", before, after)
	}
}

func TestExclusiveYieldMixedTailWithdrawal(t *testing.T) {
	for _, kind := range []string{"absent", "false", "wave1"} {
		t.Run(kind, func(t *testing.T) {
			l := testLock(t, t.TempDir(), Options{})
			start := func(exclusive bool) *slotRun {
				return startSlotRun(t, l.dir, AcquireOptions{Capacity: 2, Exclusive: exclusive})
			}
			holder := start(false)
			holder.acquired(t)
			filler := start(false)
			filler.acquired(t)
			x := start(true)
			x.waitBlocked(t, 0)
			next := start(false)
			next.waitBlocked(t, 0)
			// An unmarked waiter *after* next changes the whole scan.
			// Once a slot opens, only the restored drain can block next.
			s := startSupervisor(t)
			tail := publishUnsupportedWaiter(t, l, s, normalTicketBase+4, kind)
			filler.release(t)
			checkYieldSteadyScans(t, next)
			var upgraded *Lease
			if kind == "false" {
				// Change support on the same live identity. Publish the new
				// generation before unlinking the old one so no scan sees a gap.
				upgraded = &Lease{lock: l, domain: s.domain, Capacity: 2, Owner: "old",
					Priority: PriorityNormal, entry: tail}
				if err := upgraded.publish("waiting"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if upgraded.file != nil {
						_ = upgraded.file.Close()
					}
				})
			}
			if err := l.remove(tail.filename()); err != nil {
				t.Fatal(err)
			}
			next.acquired(t)
			x.waitBlocked(t, x.blocked.Load()+1)
			next.release(t)
			holder.release(t)
			if upgraded != nil {
				x.waitBlocked(t, x.blocked.Load()+1)
				if err := upgraded.finish(); err != nil {
					t.Fatal(err)
				}
			}
			x.acquired(t)
		})
	}
}

func TestExclusiveYieldStaleGeneration(t *testing.T) {
	f := newElasticFixture(t)
	x := f.peer(normalTicketBase, 0, 0, "waiting")
	x.Exclusive, x.Owner = true, "A"
	if err := x.publish("waiting"); err != nil {
		t.Fatal(err)
	}
	listed := x.entry
	p := f.l.peers[listed.id]
	// Refresh the cache between inspect's read and the queue's lookup.
	// The listed file is gone by the second read. Even a capable replacement
	// cannot authorize yielding on behalf of the generation we listed.
	p.domain = &ownerGateDomain{Domain: p.domain, beforeScan: func() {
		if err := x.publish("waiting"); err != nil {
			t.Fatal(err)
		}
		if _, err := f.l.loadPeer(x.entry); err != nil {
			t.Fatal(err)
		}
	}}
	scans := 0
	f.l.options.Event = func(e Event) {
		if e.Kind != "Blocked" {
			return
		}
		scans++
		stale := p.waiterMetadata(listed)
		wrongPhase := x.entry
		wrongPhase.phase = "held"
		if stale.YieldCapable || !stale.Exclusive || stale.Owner != "A" ||
			p.waiterMetadata(wrongPhase).YieldCapable || !p.waiterMetadata(x.entry).YieldCapable {
			t.Errorf("stale=%+v current=%+v", stale, p.metadata())
		}
	}
	a, err := f.acquire(testContext(t), AcquireOptions{Capacity: 2})
	if err != nil || scans != 1 || a.Slot != 0 {
		t.Fatalf("expected one conservative scan before yield: scans=%d lease=%+v err=%v", scans, a, err)
	}
}

func TestExclusiveYieldEligibleTailSteadyScans(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	holder := startSlotRun(t, l.dir, AcquireOptions{Capacity: 2})
	holder.acquired(t)
	x := startSlotRun(t, l.dir, AcquireOptions{Capacity: 2, Exclusive: true})
	x.waitBlocked(t, 0)
	// Leave a later ordinary waiter published without advancing it. Even
	// after the last holder leaves, x must wait for this eligible peer.
	tail := publishOwnerPeer(t, l, startSupervisor(t).domain, normalTicketBase+2, "later", "waiting")
	holder.release(t)
	checkYieldSteadyScans(t, x)
	if err := tail.finish(); err != nil {
		t.Fatal(err)
	}
	x.acquired(t)
}
