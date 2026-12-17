package wslock

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type slotRun struct {
	lock       *Lock
	supervisor *supervisor
	done       chan struct{}
	lease      *Lease
	err        error
	blocked    atomic.Int64
}

func startSlotRun(t *testing.T, dir string, opts AcquireOptions) *slotRun {
	t.Helper()
	return startSlotRunAt(t, dir, opts, nil)
}

func startSlotRunAt(t *testing.T, dir string, opts AcquireOptions, start <-chan struct{}) *slotRun {
	t.Helper()
	r := &slotRun{supervisor: startSupervisor(t), done: make(chan struct{})}
	r.lock = testLock(t, dir, Options{Event: func(e Event) {
		if e.Kind == "Blocked" {
			r.blocked.Add(1)
		}
	}})
	ctx, cancel := wstestutil.WaitContext(t)
	go func() {
		if start != nil {
			select {
			case <-start:
			case <-ctx.Done():
				r.err = ctx.Err()
				close(r.done)
				return
			}
		}
		r.lease, r.err = r.lock.AcquireWithOptions(ctx, r.supervisor.domain, opts)
		close(r.done)
	}()
	t.Cleanup(func() {
		cancel()
		<-r.done
		_ = r.supervisor.domain.Fence(context.Background())
		if r.lease != nil {
			_ = r.lease.Release()
		}
	})
	return r
}

func (r *slotRun) acquired(t *testing.T) *Lease {
	t.Helper()
	wstestutil.WaitSignal(t, "slot acquired", r.done)
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.lease
}

func (r *slotRun) waitBlocked(t *testing.T, after int64) {
	t.Helper()
	wstestutil.Wait(t, "contender inspected a blocking lane", func() (bool, string) {
		select {
		case <-r.done:
			return true, "acquisition completed while waiting for a blocked scan"
		default:
		}
		return r.blocked.Load() > after, fmt.Sprintf("blocked scans=%d want >%d", r.blocked.Load(), after)
	})
	select {
	case <-r.done:
		t.Fatalf("blocked contender returned: %v", r.err)
	default:
	}
}

func (r *slotRun) release(t *testing.T) {
	t.Helper()
	a := r.acquired(t)
	if err := r.supervisor.domain.Fence(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestMultiSlotParallelAndSteadyState(t *testing.T) {
	dir := t.TempDir()
	runs := make([]*slotRun, 3)
	for i := range runs {
		runs[i] = startSlotRun(t, dir, AcquireOptions{Capacity: 3})
		a := runs[i].acquired(t)
		if a.Slot != i || !reflect.DeepEqual(a.Slots, []int{i}) || a.Capacity != 3 {
			t.Fatalf("claim %+v", a)
		}
		f, err := openReadFile(filepath.Join(dir, a.entry.name))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(f)
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("read publication: %v; close: %v", err, closeErr)
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"capacity", "priority", "exclusive"} {
			if _, ok := fields[key]; !ok {
				t.Fatalf("missing Wave2a marker %s", key)
			}
		}
	}
	observer := testLock(t, dir, Options{})
	if _, err := observer.Snapshot(testContext(t)); err != nil {
		t.Fatal(err)
	}
	before := observer.CountFileIO()
	for i := 0; i < 10; i++ {
		snap, err := observer.Snapshot(testContext(t))
		if err != nil || len(snap.Attempts) != 3 || snap.Capacity != 3 {
			t.Fatalf("%+v %v", snap, err)
		}
	}
	after := observer.CountFileIO()
	if after.Opens != before.Opens || after.Reads != before.Reads {
		t.Fatalf("steady-state opens/reads: %+v -> %+v", before, after)
	}
	t.Logf("10 unchanged N=3 snapshots: opens=%d reads=%d", after.Opens-before.Opens, after.Reads-before.Reads)
	waiter := startSlotRun(t, dir, AcquireOptions{Capacity: 3})
	waiter.waitBlocked(t, 0)
	runs[1].release(t)
	if a := waiter.acquired(t); a.Slot != 1 {
		t.Fatalf("reused slot=%d", a.Slot)
	}
}

func TestMultiSlotCapacityShrinkDrainsOutOfRange(t *testing.T) {
	dir := t.TempDir()
	a := startSlotRun(t, dir, AcquireOptions{Capacity: 3})
	a.acquired(t)
	b := startSlotRun(t, dir, AcquireOptions{Capacity: 3})
	b.acquired(t)
	c := startSlotRun(t, dir, AcquireOptions{Capacity: 3})
	c.acquired(t)
	waiter := startSlotRun(t, dir, AcquireOptions{Capacity: 1})
	waiter.waitBlocked(t, 0)
	a.release(t) // remaining indices 1 and 2 have no bits in the smaller mask.
	n := waiter.blocked.Load()
	waiter.waitBlocked(t, n)
	b.release(t)
	n = waiter.blocked.Load()
	waiter.waitBlocked(t, n)
	c.release(t)
	if got := waiter.acquired(t).Slots; !reflect.DeepEqual(got, []int{0}) {
		t.Fatal(got)
	}
}

func TestMultiSlotExclusiveDrainsAndBlocks(t *testing.T) {
	dir := t.TempDir()
	holder := startSlotRun(t, dir, AcquireOptions{Capacity: 3})
	holder.acquired(t)
	exclusive := startSlotRun(t, dir, AcquireOptions{Capacity: 3, Exclusive: true, Priority: PriorityUser})
	exclusive.waitBlocked(t, 0)
	follower := startSlotRun(t, dir, AcquireOptions{Capacity: 3})
	follower.waitBlocked(t, 0)
	holder.release(t)
	if a := exclusive.acquired(t); !reflect.DeepEqual(a.Slots, []int{0, 1, 2}) {
		t.Fatal(a.Slots)
	}
	n := follower.blocked.Load()
	follower.waitBlocked(t, n)
	exclusive.release(t)
	follower.acquired(t)
}

func TestMultiSlotExclusiveYieldsIdleSlot(t *testing.T) {
	dir := t.TempDir()
	holder := startSlotRun(t, dir, AcquireOptions{Capacity: 2, Owner: "A"})
	holder.acquired(t)
	exclusive := startSlotRun(t, dir, AcquireOptions{Capacity: 2, Owner: "A", Exclusive: true})
	exclusive.waitBlocked(t, 0)

	// The first slot is still held. The later owner must be able to
	// start on the idle slot before either earlier attempt finishes.
	follower := startSlotRun(t, dir, AcquireOptions{Capacity: 2, Owner: "B"})
	if a := follower.acquired(t); a.Slot != 1 {
		t.Fatalf("backfill took slot %d", a.Slot)
	}
	holder.release(t)
	exclusive.waitBlocked(t, exclusive.blocked.Load()+1)
	follower.release(t)
	if a := exclusive.acquired(t); !reflect.DeepEqual(a.Slots, []int{0, 1}) {
		t.Fatalf("exclusive slots %v", a.Slots)
	}
	next := startSlotRun(t, dir, AcquireOptions{Capacity: 2, Priority: PriorityUser})
	next.waitBlocked(t, 0)
	exclusive.release(t)
	next.acquired(t)
}

func TestExclusiveYieldStopsAtOverflowBarrier(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	// Occupy the final low ticket to force user priority into the normal band.
	holder := publishOwnerPeer(t, l, startSupervisor(t).domain, normalTicketBase-1, "A", "held")
	normal := startSlotRun(t, l.dir, AcquireOptions{Capacity: 2, Exclusive: true})
	normal.waitBlocked(t, 0)
	urgent := startSlotRun(t, l.dir, AcquireOptions{Capacity: 2, Exclusive: true, Priority: PriorityUser})
	urgent.waitBlocked(t, 0)
	trapped := startSlotRun(t, l.dir, AcquireOptions{Capacity: 2})
	trapped.waitBlocked(t, 0)
	if err := holder.finish(); err != nil {
		t.Fatal(err)
	}
	first := normal.acquired(t)
	urgent.waitBlocked(t, urgent.blocked.Load()+1)
	normal.release(t)
	second := urgent.acquired(t)
	if first.entry.ticket != normalTicketBase || second.entry.ticket != normalTicketBase+1 ||
		second.Priority != PriorityUser || !reflect.DeepEqual(second.Slots, []int{0, 1}) {
		t.Fatalf("normal ticket %d, user ticket %d priority %q slots %v", first.entry.ticket, second.entry.ticket, second.Priority, second.Slots)
	}
	trapped.waitBlocked(t, trapped.blocked.Load()+1)
	urgent.release(t)
	trapped.acquired(t)
}

func TestExclusiveYieldHeldConflicts(t *testing.T) {
	for _, priority := range []string{PriorityNormal, PriorityUser} {
		// Even a smaller-capacity peer's claim excludes every local slot.
		var o laneOccupancy
		o.addHeld(slotMeta{Priority: priority, Exclusive: true, Capacity: 1, Slots: []int{0}, YieldCapable: true}, 3, true)
		if o.count != 3 || o.smallerCount != 3 || o.mask != 0b111 || o.smallerMask != 0b111 ||
			!o.conflicts([]int{2}, 3, false) || !o.conflictsWithSmaller([]int{2}, 3, false) {
			t.Fatalf("%s exclusive did not reserve the full lane: %+v", priority, o)
		}
	}
}

func TestMultiSlotUserAheadWithoutPreemption(t *testing.T) {
	dir := t.TempDir()
	holder := startSlotRun(t, dir, AcquireOptions{Capacity: 1})
	holder.acquired(t)
	normal := startSlotRun(t, dir, AcquireOptions{Capacity: 1})
	normal.waitBlocked(t, 0)
	user := startSlotRun(t, dir, AcquireOptions{Capacity: 1, Priority: PriorityUser})
	user.waitBlocked(t, 0)
	if holder.supervisor.domain.Probe() != Alive {
		t.Fatal("active holder was preempted")
	}
	holder.release(t)
	u := user.acquired(t)
	if u.entry.ticket >= normalTicketBase {
		t.Fatal("user allocated outside low ticket band", u.entry.ticket)
	}
	n := normal.blocked.Load()
	normal.waitBlocked(t, n)
	user.release(t)
	if a := normal.acquired(t); a.entry.ticket < normalTicketBase {
		t.Fatal(a.entry.ticket)
	}
}

func TestMultiSlotGenerationRefreshPreservesPeer(t *testing.T) {
	s := startSupervisor(t)
	holder := testLock(t, t.TempDir(), Options{})
	lease, err := holder.AcquireWithOptions(testContext(t), s.domain, AcquireOptions{Capacity: 3})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.domain.Fence(context.Background()); _ = lease.Release() })
	observer := testLock(t, holder.dir, Options{})
	p, err := observer.loadPeer(lease.entry)
	if err != nil {
		t.Fatal(err)
	}
	p.suspicion.initialized = true
	p.suspicion.mtime = 123
	handle := p.domain
	before := observer.CountFileIO()
	missing := lease.entry
	missing.generation++
	missing.name = missing.filename()
	same, err := observer.loadPeer(missing)
	if err != nil || same != p || same.domain != handle || same.metadata().Slots[0] != 0 || same.suspicion.mtime != 123 {
		t.Fatalf("ENOENT lost cached domain/metadata: %+v %v", same, err)
	}
	lease.Slot = 2
	lease.Slots = []int{2}
	if err = lease.publish("held"); err != nil {
		t.Fatal(err)
	}
	same, err = observer.loadPeer(lease.entry)
	if err != nil || same != p || same.domain != handle || !reflect.DeepEqual(same.metadata().Slots, []int{2}) || same.suspicion.mtime != 123 {
		t.Fatalf("refresh lost identity/suspicion/slots: %+v %v", same, err)
	}
	if got := observer.CountFileIO().Opens - before.Opens; got != 2 {
		t.Fatalf("refresh opens=%d", got)
	}
	before = observer.CountFileIO()
	if _, err = observer.loadPeer(lease.entry); err != nil {
		t.Fatal(err)
	}
	if observer.CountFileIO().Opens != before.Opens {
		t.Fatal("same generation reopened")
	}
}

func publishLegacy(t *testing.T, l *Lock, s *supervisor, ticket uint64, phase string) entry {
	t.Helper()
	generation := uint64(1)
	if phase == "held" {
		generation = 2
	}
	e := entry{boot: l.boot, id: s.domain.Identity().Domain, ticket: ticket, generation: generation, phase: phase}
	// Match legacy bytes: no capacity/priority/exclusive keys.
	data, err := json.Marshal(struct {
		Version  int      `json:"version"`
		Identity Identity `json:"identity"`
	}{1, s.domain.Identity()})
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(l.dir, ".tmp", e.filename())
	if err = os.WriteFile(staged, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(staged, filepath.Join(l.dir, e.filename())); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestMultiSlotMixedVersionLegacyFirst(t *testing.T) {
	for _, phase := range []string{"waiting", "held"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			s := startSupervisor(t)
			legacy := testLock(t, dir, Options{})
			e := publishLegacy(t, legacy, s, 1, phase)
			r := startSlotRun(t, dir, AcquireOptions{Capacity: 3})
			r.waitBlocked(t, 0)
			if phase == "waiting" {
				next := publishLegacy(t, legacy, s, 1, "held")
				// This fixture manually advances legacy phase while preserving
				// publication-before-unlink and the held supervisor.
				if err := os.Remove(filepath.Join(dir, e.filename())); err != nil {
					t.Fatal(err)
				}
				e = next
				n := r.blocked.Load()
				r.waitBlocked(t, n)
			}
			if err := s.domain.Fence(testContext(t)); err != nil {
				t.Fatal(err)
			}
			// A concurrent observer may already have reaped the fenced legacy
			// domain through G4; that cleanup is a successful outcome.
			if err := os.Remove(filepath.Join(dir, e.filename())); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			r.acquired(t)
		})
	}
}

func TestMultiSlotMixedVersionNormalLegacyUser(t *testing.T) {
	dir := t.TempDir()
	normal := startSlotRun(t, dir, AcquireOptions{Capacity: 1})
	normal.acquired(t)
	s := startSupervisor(t)
	legacy := testLock(t, dir, Options{})
	e := publishLegacy(t, legacy, s, normalTicketBase+1, "waiting")
	user := startSlotRun(t, dir, AcquireOptions{Capacity: 1, Priority: PriorityUser})
	user.waitBlocked(t, 0)
	normal.release(t)
	user.acquired(t) // low ticket bypasses legacy waiter, but never the holder.
	user.release(t)
	// The legacy controller can now observe no held peer and promote.
	snapshot, err := legacy.Snapshot(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range snapshot.Attempts {
		if a.ID != e.id && a.Phase != "waiting" {
			t.Fatal("legacy waiter not drained", snapshot)
		}
	}
	follower := startSlotRun(t, dir, AcquireOptions{Capacity: 3})
	follower.waitBlocked(t, 0)
	if err = s.domain.Fence(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(dir, e.filename())); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	follower.acquired(t)
}

func TestMultiSlotOccupancyAndValidation(t *testing.T) {
	var o laneOccupancy
	o.addHeld(slotMeta{Slots: []int{5}}, 2, false)
	if o.count != 1 || o.mask != 0 {
		t.Fatalf("shrink folded index: %+v", o)
	}
	o.addHeld(slotMeta{}, 2, false)
	if !o.conflicts([]int{0}, 3, false) {
		t.Fatal("unknown held metadata allowed gate")
	}
	for _, cap := range []int{1, 3, 64} {
		var full laneOccupancy
		full.addHeld(slotMeta{Legacy: true}, cap, true)
		if full.count != cap || full.mask != fullSlotMask(cap) || !full.conflicts([]int{0}, cap, false) {
			t.Fatal(full)
		}
	}
	l := testLock(t, t.TempDir(), Options{})
	if _, err := l.AcquireWithOptions(testContext(t), newFake(l), AcquireOptions{Priority: "invalid"}); err == nil {
		t.Fatal("invalid priority accepted")
	}
	if l.busy {
		t.Fatal("invalid options acquired lock")
	}
}
