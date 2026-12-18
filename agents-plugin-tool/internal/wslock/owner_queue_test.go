package wslock

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOwnerBucketIsolation(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	anonymous := ownerBucketKey("", id)
	if anonymous == ownerBucketKey("", "00000000-0000-4000-8000-000000000002") ||
		anonymous == ownerBucketKey(id, id) || anonymous == ownerBucketKey(anonymous, id) {
		t.Fatal("ownerless record shares a bucket", anonymous)
	}
	if ownerBucketKey("A", id) != ownerBucketKey("A", "another") {
		t.Fatal("one owner split across records")
	}
}

func TestOwnerQueueAhead(t *testing.T) {
	const base = normalTicketBase
	const capacity = 4
	// Rows are in filename order. Equal tickets use increasing UUIDs.
	// Each upgraded waiter takes a turn as self, absent from its own scan.
	type row struct {
		ticket uint64
		meta   slotMeta
		ahead  int
	}
	a, b := slotMeta{Owner: "A", YieldCapable: true}, slotMeta{Owner: "B", YieldCapable: true}
	user := slotMeta{Owner: "A", Priority: PriorityUser, YieldCapable: true}
	fifo, wave1 := slotMeta{YieldCapable: true}, slotMeta{Legacy: true}
	exclusive := slotMeta{Owner: "A", Exclusive: true, YieldCapable: true}
	anonymous := slotMeta{Exclusive: true, YieldCapable: true}
	urgent := slotMeta{Owner: "B", Priority: PriorityUser, Exclusive: true, YieldCapable: true}
	const held = -1
	for _, tc := range []struct {
		name string
		rows []row
	}{
		{"rounds reset at ownerless UUID ties", []row{
			{base, a, 0}, {base, a, 2}, {base, b, 1}, {base, fifo, 3},
			{base, a, 4}, {base, a, 6}, {base, b, 5}, {base, fifo, 7},
		}},
		{"held charges cross bands and count slots", []row{
			{1, user, 2}, {2, b, 0}, {3, b, 1}, {4, b, 3},
			{base, a, 6}, {base, b, 4}, {base + 1, b, 5}, {base + 2, b, 7},
			{base + 3, slotMeta{Owner: "A", Slots: []int{0, 1}}, held},
		}},
		{"empty held slots charge one in either band", []row{
			{1, user, held}, {2, user, 1}, {3, b, 0}, {base, a, 3}, {base, b, 2}, {base, b, 4},
		}},
		{"busy user precedes normal and rounds reset", []row{
			{1, user, 0}, {2, user, 1}, {base, a, 2}, {base, b, 3},
		}},
		{"full barriers split rounds even at UUID ties", []row{
			{base, a, 0}, {base, a, 1}, {base, exclusive, 2},
			{base, a, 6}, {base, b, 7}, {base, wave1, 8},
			{base, a, 12}, {base, b, 13},
		}},
		{"Wave 1 in both filename bands", []row{
			{1, wave1, 0}, {2, user, 4}, {base, a, 5}, {base, wave1, 6}, {base, b, 10},
		}},
		{"yielding UUID ties preserve owner rounds and held charges", []row{
			{base, a, 1}, {base, exclusive, 4}, {base, a, 3},
			{base, anonymous, 8}, {base, b, 0}, {base, b, 2},
			{base, slotMeta{Owner: "A", Slots: []int{0}}, held},
		}},
		{"ownerless ordinary keeps FIFO across yielding peers", []row{
			{base, a, 0}, {base, a, 1}, {base, exclusive, 4},
			{base, fifo, 2}, {base, anonymous, 8}, {base, b, 3},
		}},
		{"yield across bands until overflow barrier at UUID tie", []row{
			{1, user, 0}, {base, a, 1}, {base, exclusive, 3}, {base, b, 2},
			{base, anonymous, 7}, {base, urgent, 11}, {base, a, 7}, {base, b, 8},
		}},
		{"work trapped behind overflow cannot delay earlier exclusives", []row{
			{base, exclusive, 0}, {base, anonymous, 4}, {base, urgent, 8}, {base, b, 4},
		}},
		{"old exclusive still drains ahead of capable work", []row{
			{base, slotMeta{Exclusive: true}, 0}, {base, a, 4}, {base, b, 5},
		}},
		{"old ordinary at tail restores drain for whole scan", []row{
			{base, exclusive, 0}, {base, a, 4}, {base, slotMeta{Owner: "B"}, 5},
		}},
		{"overflow user exclusive follows normal", []row{
			{base - 1, user, held}, {base, a, 0},
			{base + 1, urgent, 1},
			{base + 2, b, 5},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for self, r := range tc.rows {
				if r.ahead == held || !r.meta.YieldCapable {
					continue
				}
				var q ownerQueue
				lease := &Lease{Capacity: capacity, Owner: r.meta.Owner, Exclusive: r.meta.Exclusive, Priority: r.meta.Priority}
				for i, p := range tc.rows {
					e := entry{ticket: p.ticket, id: fmt.Sprintf("00000000-0000-4000-8000-%012d", i)}
					switch {
					case i == self:
						lease.entry = e
					case p.ahead == held:
						q.addHeld(e, p.meta)
					default:
						q.addWaiter(e, p.meta)
					}
				}
				if got := q.ahead(lease); got != r.ahead {
					t.Errorf("row %d owner %q ahead=%d, want %d", self, r.meta.Owner, got, r.ahead)
				}
			}
		})
	}
}

func TestFairOwnerContentionAndSteadyPolls(t *testing.T) {
	dir := t.TempDir()
	start := func(owner string) *slotRun {
		return startSlotRun(t, dir, AcquireOptions{Capacity: 2, Owner: owner})
	}
	first := start("A")
	first.acquired(t)
	second := start("A")
	second.acquired(t)
	var backlog [3]*slotRun
	for i := range backlog {
		backlog[i] = start("A")
		backlog[i].waitBlocked(t, 0)
	}
	fresh := start("B")
	fresh.waitBlocked(t, 0)
	before := fresh.lock.CountFileIO()
	fresh.waitBlocked(t, fresh.blocked.Load()+3)
	after := fresh.lock.CountFileIO()
	if before.Reads < 5 || after.Listings < before.Listings+3 || after.Opens != before.Opens || after.Reads != before.Reads {
		t.Fatalf("unchanged named holders and waiters: %+v -> %+v", before, after)
	}
	first.release(t)
	if b := fresh.acquired(t); b.Owner != "B" || b.Slot != 0 {
		t.Fatalf("first free slot went to owner %q slot %d", b.Owner, b.Slot)
	}
	second.release(t)
	for i, r := range backlog {
		if a := r.acquired(t); a.Owner != "A" || a.Slot != 1 {
			t.Fatalf("backlog[%d] owner %q slot %d", i, a.Owner, a.Slot)
		}
		r.release(t)
	}
}

// Publish a controlled record with a live supervisor, letting peers read
// the real protocol while the test chooses when this controller advances.
func publishOwnerPeer(t *testing.T, l *Lock, d Domain, ticket uint64, owner, phase string) *Lease {
	t.Helper()
	a := &Lease{lock: l, domain: d, Capacity: 2, Priority: PriorityNormal, Owner: owner,
		entry: entry{boot: l.boot, ticket: ticket, id: d.Identity().Domain}}
	if ticket < normalTicketBase {
		a.Priority = PriorityUser
	}
	if phase == "held" {
		a.Slots = []int{0}
	}
	if err := a.publish(phase); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if a.file != nil {
			if err := a.finish(); err != nil {
				t.Error(err)
			}
		}
	})
	return a
}

func TestOwnerCachedWaitersAndHeadOnlyGuard(t *testing.T) {
	f := newElasticFixture(t)
	addPeer := func(ticket uint64, owner, phase string) *Lease {
		d := newFake(f.l)
		a := publishOwnerPeer(t, f.l, d, ticket, owner, phase)
		f.l.peers[a.entry.id] = &peer{identity: d.identity, domain: d}
		return a
	}
	addPeer(normalTicketBase, "A", "held")
	waiter := addPeer(normalTicketBase+1, "B", "waiting")
	dead := addPeer(normalTicketBase+2, "C", "waiting")
	dead.domain.(*fakeDomain).empty = true
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var now time.Duration
	f.l.options.Now = func() time.Duration { return now }
	f.l.options.SuspectAfter = time.Second
	var scans, reaped int
	f.l.options.Event = func(e Event) {
		switch e.Kind {
		case "Reaped":
			if e.Attempt == dead.entry.id {
				reaped++
			}
		case "Blocked":
			scans++
			if scans == 1 {
				// A is behind B. A suspected waiting peer leaves the
				// ranking, but a suspected holder must still occupy slot 0.
				if f.opens != 0 {
					t.Error("non-head sampled host")
				}
				now += time.Second
			} else {
				cancel()
			}
		}
	}
	o := elasticOpts()
	o.Owner, o.BaseSlots, o.Capacity, o.Elastic.MaxSlots = "A", 1, 2, 2
	if _, err := f.acquire(ctx, o); !errors.Is(err, context.Canceled) || scans != 2 || reaped != 1 || f.opens != 1 {
		t.Fatalf("err=%v scans=%d reaped=%d sampler opens=%d", err, scans, reaped, f.opens)
	}
	// A rename racing the scan must preserve the last known owner.
	missing := waiter.entry
	missing.generation++
	missing.name = missing.filename()
	p, err := f.l.loadPeer(missing)
	if err != nil || p.metadata().Owner != "B" {
		t.Fatalf("stale waiter lost owner: %v", err)
	}
}

func TestOwnerlessFIFOWithOneFreeSlot(t *testing.T) {
	for _, old := range []bool{true, false} {
		for _, namedFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("old=%t/namedFirst=%t", old, namedFirst), func(t *testing.T) {
				f := newElasticFixture(t)
				start := func(owner string) *slotRun {
					return startSlotRun(t, f.l.dir, AcquireOptions{Capacity: 2, Owner: owner})
				}
				start("A").acquired(t)
				filler := start("X")
				filler.acquired(t)
				var named, cli *slotRun
				if namedFirst {
					named = start("A")
					named.waitBlocked(t, 0)
				}
				var fifo *Lease
				if old {
					// A pre-owner controller publishes Wave 2a metadata and
					// waits for all earlier tickets to take their turns.
					s := startSupervisor(t)
					ticket := normalTicketBase + 2
					if namedFirst {
						ticket++
					}
					fifo = publishOwnerPeer(t, f.l, s.domain, ticket, "", "waiting")
					if _, ok := f.fields(fifo.entry.id, "waiting")["owner"]; ok {
						t.Fatal("empty owner must be omitted")
					}
				} else {
					cli = start("")
					cli.waitBlocked(t, 0)
				}
				if !namedFirst {
					named = start("A")
					named.waitBlocked(t, 0)
				}
				named.waitBlocked(t, named.blocked.Load()+1)
				filler.release(t)
				if namedFirst {
					if a := named.acquired(t); a.Slot != 1 {
						t.Fatal("named slot", a.Slot)
					}
					named.release(t)
				}
				if old {
					if !namedFirst {
						// Force a scan begun after the filler left. The
						// earlier FIFO record still reserves the free slot.
						named.waitBlocked(t, named.blocked.Load()+1)
					}
					entries, err := f.l.list()
					if err != nil {
						t.Fatal(err)
					}
					if len(entries) < 2 || entries[0].phase != "held" || entries[1].id != fifo.entry.id {
						t.Fatalf("old controller cannot advance in FIFO order: %+v", entries)
					}
					fifo.Slot, fifo.Slots = 1, []int{1}
					if err := fifo.publish("held"); err != nil {
						t.Fatal(err)
					}
					if err := fifo.finish(); err != nil {
						t.Fatal(err)
					}
				} else {
					if a := cli.acquired(t); a.Slot != 1 || a.Owner != "" {
						t.Fatal("CLI", a.Owner, a.Slot)
					}
					cli.release(t)
				}
				if !namedFirst {
					if a := named.acquired(t); a.Slot != 1 {
						t.Fatal("named slot", a.Slot)
					}
				}
			})
		}
	}
}

func TestOwnerFIFOReservesOnlyOneSlot(t *testing.T) {
	f := newElasticFixture(t)
	f.peer(normalTicketBase, 0, 0, "waiting")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	a, err := f.acquire(ctx, AcquireOptions{Owner: "A", Capacity: 2})
	if err != nil || a.Slot != 0 {
		t.Fatal(a, err)
	}
}

func TestOwnerFullBarriersDrainInTicketOrder(t *testing.T) {
	for _, kind := range []string{"Wave1Low", "Wave1Normal", "OverflowExclusive"} {
		t.Run(kind, func(t *testing.T) {
			f := newElasticFixture(t)
			// Keep the last low ticket live through allocation of the
			// overflow user request. Both slots are initially occupied.
			s := startSupervisor(t)
			ticket := uint64(1)
			if kind == "OverflowExclusive" {
				ticket = normalTicketBase - 1
			}
			holder := publishOwnerPeer(t, f.l, s.domain, ticket, "A", "held")
			opts := AcquireOptions{Capacity: 2, Owner: "A"}
			if kind == "Wave1Low" {
				opts.Priority = PriorityUser
			}
			filler := startSlotRun(t, f.l.dir, opts)
			filler.acquired(t)
			earlier := startSlotRun(t, f.l.dir, opts)
			earlier.waitBlocked(t, 0)
			var exclusive *slotRun
			var legacy entry
			if kind == "OverflowExclusive" {
				exclusive = startSlotRun(t, f.l.dir, AcquireOptions{Capacity: 2, Owner: "B", Priority: PriorityUser, Exclusive: true})
				exclusive.waitBlocked(t, 0)
			} else {
				ticket := normalTicketBase + 2
				if kind == "Wave1Low" {
					ticket = 4
				}
				legacy = publishLegacy(t, f.l, startSupervisor(t), ticket, "waiting")
			}
			opts.Owner = "C"
			later := startSlotRun(t, f.l.dir, opts)
			later.waitBlocked(t, 0)
			filler.release(t)
			earlier.release(t)
			// One slot is now free. A fresh owner must not backfill it.
			later.waitBlocked(t, later.blocked.Load()+1)
			if err := holder.finish(); err != nil {
				t.Fatal(err)
			}
			if exclusive != nil {
				a := exclusive.acquired(t)
				if a.entry.ticket != normalTicketBase+2 || len(a.Slots) != 2 {
					t.Fatal(a.entry, a.Slots)
				}
				exclusive.release(t)
			} else {
				later.waitBlocked(t, later.blocked.Load()+1)
				if err := f.l.remove(legacy.filename()); err != nil {
					t.Fatal(err)
				}
			}
			later.acquired(t)
		})
	}
}
