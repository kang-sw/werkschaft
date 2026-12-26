package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCoreShardRetirementReservationsPinCapableCoreAndPreserveLegacy(t *testing.T) {
	for _, mode := range []string{"tenant", "native", "legacy-native"} {
		t.Run(mode, func(t *testing.T) {
			f := newCoreShardFixture(t, func(o *core.Options) {
				if mode == "legacy-native" {
					o.ShardAdapters = nil
				}
			})
			var id string
			if mode == "tenant" {
				id = coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
			} else {
				id = reserve(t, f.h, f.g, "worker")
			}
			e := entryOf(f.h, id)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			_, err := f.h.finalGenerationInventory(ctx, f.g, f.g.clients[harnessRole])
			if mode == "legacy-native" {
				if err != nil {
					t.Fatalf("legacy reservation changed retirement contract: %v", err)
				}
			} else if !errors.Is(err, errInventoryReserved) {
				t.Fatalf("reservation did not pin capable Core: %v", err)
			}
			f.h.mu.Lock()
			f.h.drainOnly[f.g.record.ID] = true
			f.h.mu.Unlock()
			f.h.retireOtherHashes() // Synchronous retirement pass is the negative barrier.
			if mode == "legacy-native" {
				wstestutil.WaitSignal(t, "legacy reservation keeps legacy shutdown semantics", f.s.Done())
				if f.wire.count("shutdown") != 1 {
					t.Fatalf("legacy shutdowns=%d", f.wire.count("shutdown"))
				}
				return
			}
			if f.wire.count("shutdown") != 0 || f.s.State() != "accepting" {
				t.Fatal("passive shutdown discarded a reservation")
			}
			if err := f.h.Stop(id); err != nil {
				t.Fatal(err)
			}
			if _, err := f.h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe"}); err == nil {
				t.Fatal("canceled reservation spawned")
			}
			st, err := f.c.Status(ctx, e.raw)
			if err != nil || st.State != "reserved" {
				t.Fatalf("local cancellation forged remote consumption: %+v %v", st, err)
			}
			f.h.retireOtherHashes()
			if f.wire.count("shutdown") != 0 {
				t.Fatal("canceled remote reservation did not pin Core until expiry")
			}
			f.clock.advance(20 * time.Second)
			f.h.mu.Lock()
			f.h.dirtyShardLocked(f.g)
			f.h.mu.Unlock()
			f.h.retireOtherHashes()
			wstestutil.WaitSignal(t, "expired final reservation permits physical shutdown", f.s.Done())
			if f.wire.count("shutdown") != 1 {
				t.Fatalf("physical shutdowns=%d", f.wire.count("shutdown"))
			}
		})
	}
}

func TestCoreShardExpiredReservationSpawnNeverFallsBackToNative(t *testing.T) {
	for _, mode := range []string{"tenant", "native"} {
		t.Run(mode, func(t *testing.T) {
			var f *coreShardFixture
			f = newCoreShardFixture(t, func(o *core.Options) {
				o.Starter = core.StartFunc(func(ctx context.Context, spec core.SpawnSpec) (core.Process, error) {
					f.native.Add(1)
					return (&coreShardStarter{fixture: f}).Start(ctx, spec)
				})
			})
			var id string
			if mode == "tenant" {
				id = coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
			} else {
				id = reserve(t, f.h, f.g, "worker")
			}
			f.clock.advance(20 * time.Second)
			reserves := f.wire.count("reserve")
			_, err := f.h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"})
			if mode == "tenant" {
				if err == nil || f.native.Load() != 0 || f.wire.count("reserve") != reserves {
					t.Fatalf("expired tenant renewed as native: err=%v native=%d reserve=%d", err, f.native.Load(), f.wire.count("reserve"))
				}
				f.h.mu.Lock()
				present := f.h.entries[id] != nil
				f.h.mu.Unlock()
				// An ambiguous result_expired remains available for authoritative census.
				if present {
					ctx, cancel := wstestutil.WaitContext(t)
					defer cancel()
					f.h.censusRole(ctx, f.g, f.g.clients[harnessRole], nil)
					f.h.mu.Lock()
					present = f.h.entries[id] != nil
					f.h.mu.Unlock()
					if present {
						t.Fatal("complete absence did not expire tenant reservation")
					}
				}
			} else {
				if err != nil || f.native.Load() != 1 || f.wire.count("reserve") != reserves+1 {
					t.Fatalf("native renewal err=%v native=%d reserve=%d", err, f.native.Load(), f.wire.count("reserve"))
				}
				e := entryOf(f.h, id)
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				// Renewal intentionally preserves the original public ID as an alias.
				f.h.censusRole(ctx, f.g, f.g.clients[harnessRole], nil)
				f.h.mu.Lock()
				valid := f.h.entries[id] == e && f.h.rawIDs[e.raw] == id && !f.h.incomplete
				f.h.mu.Unlock()
				if !valid {
					t.Fatal("capable census rejected a legitimate renewed native alias")
				}
			}
		})
	}
}

type coreShardHeldStarter struct {
	*coreShardStarter
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *coreShardHeldStarter) Start(ctx context.Context, spec core.SpawnSpec) (core.Process, error) {
	s.once.Do(func() { close(s.entered) })
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return s.coreShardStarter.Start(ctx, spec)
}

func TestCoreShardPendingSpawnPinsGenerationThroughExpiryAndCancel(t *testing.T) {
	for _, mode := range []string{"tenant", "native"} {
		t.Run(mode, func(t *testing.T) {
			var f *coreShardFixture
			gate := &coreShardHeldStarter{entered: make(chan struct{}), release: make(chan struct{})}
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(gate.release) }) }
			f = newCoreShardFixture(t, func(o *core.Options) {
				o.Starter = gate
				o.ShardAdapters = func(string, string, io.Writer) (core.ShardStarter, error) { return gate, nil }
			})
			gate.coreShardStarter = &coreShardStarter{fixture: f}
			t.Cleanup(release)
			var id string
			if mode == "tenant" {
				id = coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
			} else {
				id = reserve(t, f.h, f.g, "worker")
			}
			e := entryOf(f.h, id)
			result := make(chan error, 1)
			go func() {
				_, err := f.h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"})
				result <- err
			}()
			wstestutil.WaitSignal(t, "adapter Start holds admission", gate.entered)
			f.clock.advance(20 * time.Second)
			f.h.mu.Lock()
			f.h.drainOnly[f.g.record.ID] = true
			pinned := f.g.inflight > 0 && f.h.entries[id] == e
			f.h.mu.Unlock()
			if !pinned {
				t.Fatal("pending Spawn lost its generation pin")
			}
			f.h.retireOtherHashes()
			if f.wire.count("shutdown") != 0 {
				t.Fatal("pending Spawn raced physical shutdown")
			}
			release()
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			select {
			case err := <-result:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if mode == "tenant" {
				if cancelled, _ := f.h.cancelReservedReservation(e); cancelled {
					t.Fatal("reservation cancellation forgot an admitted Spawn")
				}
			}
			st, err := f.c.Status(ctx, e.raw)
			if err != nil || st.State != "running" {
				t.Fatalf("pending child expired: %+v %v", st, err)
			}
			f.h.retireOtherHashes()
			if f.wire.count("shutdown") != 0 {
				t.Fatal("running child lost physical ownership")
			}
		})
	}
}

func TestCoreShardRetirementRejectsReplacedGenerationAndClient(t *testing.T) {
	for _, mode := range []string{"generation", "client"} {
		t.Run(mode, func(t *testing.T) {
			f := newCoreShardFixture(t)
			id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
			e := entryOf(f.h, id)
			original := f.g
			owner := original.clients[harnessRole]
			f.h.mu.Lock()
			if mode == "generation" {
				f.h.generations[original.record.ID] = &generation{record: original.record, clients: original.clients, coreShardCapable: true}
			} else {
				original.clients[harnessRole] = f.c
			}
			original.retiring = true
			revision := original.shard.revision
			f.h.mu.Unlock()
			// Even an empty successful inventory from the old owner cannot retire a
			// replacement generation/connection that now owns the same discovery ID.
			if ready, _ := f.h.coreShardReadyForShutdown(original, owner, revision, retirementPins{}, nil); ready {
				t.Fatal("stale owner accepted retirement")
			}
			f.h.retireGeneration(original.record.ID, original, owner)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			st, err := f.c.Status(ctx, e.raw)
			f.h.mu.Lock()
			preserved := f.h.generations[original.record.ID] != nil && f.h.entries[id] == e
			f.h.generations[original.record.ID] = original
			original.clients[harnessRole] = owner
			f.h.mu.Unlock()
			if !preserved || err != nil || st.State != "reserved" || owner.Err() != nil {
				t.Fatalf("stale retirement touched successor: preserved=%v status=%+v err=%v owner=%v", preserved, st, err, owner.Err())
			}
		})
	}
}

func TestCoreShardKnownCapabilityCannotRegressToLegacyRetirement(t *testing.T) {
	capable := newCoreShardFixture(t)
	legacy := newCoreShardFixture(t, func(o *core.Options) { o.ShardAdapters = nil })
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if _, err := capable.h.finalGenerationInventory(ctx, capable.g, legacy.c); !errors.Is(err, errCoreShardInventory) {
		t.Fatalf("lost tenant capability accepted: %v", err)
	}
	if _, err := legacy.h.finalGenerationInventory(ctx, legacy.g, legacy.c); err != nil {
		t.Fatalf("legacy empty inventory=%v", err)
	}
	if _, err := finalCoreShardInventory(ctx, capable.c); err != nil {
		t.Fatal(fmt.Errorf("capable empty inventory: %w", err))
	}
}

func TestCoreShardCancelSerializesWithPendingSpawn(t *testing.T) {
	var f *coreShardFixture
	gate := &coreShardHeldStarter{entered: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate.release) }) }
	f = newCoreShardFixture(t, func(o *core.Options) {
		o.ShardAdapters = func(string, string, io.Writer) (core.ShardStarter, error) { return gate, nil }
	})
	gate.coreShardStarter = &coreShardStarter{fixture: f}
	t.Cleanup(release)
	var appliedStops atomic.Int32
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "stop" {
			var reply struct {
				OK bool `json:"ok"`
			}
			if err := json.Unmarshal(b, &reply); err != nil {
				return nil, err
			}
			if reply.OK {
				appliedStops.Add(1)
			}
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	sink := newShardRecorderSink()
	f.h.AddSink(sink)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	e := entryOf(f.h, id)
	spawned, stopped := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := f.h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"})
		spawned <- err
	}()
	wstestutil.WaitSignal(t, "Spawn owns tenant admission", gate.entered)
	requested := make(chan struct{})
	go func() { close(requested); stopped <- f.h.Stop(id) }()
	wstestutil.WaitSignal(t, "cancellation requested during Spawn", requested)
	release()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for _, result := range []<-chan error{spawned, stopped} {
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	wstestutil.Wait(t, "admitted child stops and consumes normally", func() (bool, string) {
		f.h.mu.Lock()
		defer f.h.mu.Unlock()
		return f.h.entries[id] == nil && e.status.Acked, fmt.Sprintf("state=%s Acked=%v", e.status.State, e.status.Acked)
	})
	// Stop may first use the reservation's old epoch; withEpoch retries that
	// pre-admission refusal after Spawn publishes its attachment. Only one Stop
	// may be applied, followed by one delivered exit and one Ack.
	if f.wire.count("spawn") != 1 || appliedStops.Load() != 1 || f.wire.count("ack") != 1 || coreShardExitCount(sink, id) != 1 {
		t.Fatalf("spawn=%d applied-stop=%d Ack=%d exits=%d", f.wire.count("spawn"), appliedStops.Load(), f.wire.count("ack"), coreShardExitCount(sink, id))
	}
}

// A parked superseded generation names its pins once per pin-set change, and
// the last child's Ack still re-wakes retirement.
func TestCoreShardRetirementParkingLogsPinSetChangesOnce(t *testing.T) {
	f := newCoreShardFixture(t)
	f.h.shardBoot = "aaaabbbbccccdddd"
	key := wsholder.ShardKey{Harness: "codex"}
	first := coreShardLaunch(t, f.h, key)
	p1 := coreShardSpawn(t, f, f.h, first)
	second := coreShardLaunch(t, f.h, key)
	p2 := coreShardSpawn(t, f, f.h, second)
	firstRaw, secondRaw := entryOf(f.h, first).raw, entryOf(f.h, second).raw
	f.h.Close()

	log := &supersedeLog{}
	h := coreShardSupersedingHub(t, f, "eeeeffff00001111", strings.Repeat("4", 64), log)
	h.CoreShardHost()
	h.Scan()
	parkedLines := func() []string {
		var lines []string
		for _, line := range strings.Split(log.String(), "\n") {
			if strings.Contains(line, "retirement parked") {
				lines = append(lines, line)
			}
		}
		return lines
	}
	reevaluate := func() {
		t.Helper()
		before := f.wire.count("shard_inventory")
		h.mu.Lock()
		h.dirtyShardLocked(h.entries[second].generation)
		h.mu.Unlock()
		h.retireOtherHashes() // Synchronous pass is the negative barrier.
		wstestutil.Wait(t, "re-evaluation read the inventory", func() (bool, string) {
			n := f.wire.count("shard_inventory")
			return n > before, fmt.Sprintf("shard_inventory=%d before=%d", n, before)
		})
	}

	h.retireOtherHashes()
	lines := parkedLines()
	if len(lines) != 1 {
		t.Fatalf("parking lines=%q", log.String())
	}
	for _, want := range []string{"superseded Core " + f.g.record.ID, "live=2 unacked=0", "children(2)=", firstRaw, secondRaw, "entries(2)=", first, second} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("parking line %q lacks %q", lines[0], want)
		}
	}
	reevaluate()
	if got := parkedLines(); len(got) != 1 {
		t.Fatalf("unchanged pin set logged again: %q", got)
	}

	p1.finish()
	onlySecond := func() int {
		n := 0
		for _, line := range parkedLines() {
			if strings.Contains(line, "live=1 unacked=0") && strings.Contains(line, secondRaw) && !strings.Contains(line, firstRaw) {
				n++
			}
		}
		return n
	}
	wstestutil.Wait(t, "changed pin set logged", func() (bool, string) {
		return onlySecond() == 1, log.String()
	})
	reevaluate()
	if onlySecond() != 1 {
		t.Fatalf("unchanged pin set logged again: %q", parkedLines())
	}
	if f.wire.count("shutdown") != 0 {
		t.Fatal("Core shut down while a child is live")
	}

	p2.finish()
	wstestutil.WaitSignal(t, "last child Ack shut down superseded Core", f.s.Done())
}

func TestCoreShardRetirementParkingClassification(t *testing.T) {
	f := newCoreShardFixture(t)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	coreShardSpawn(t, f, f.h, id)
	c := f.g.clients[harnessRole]
	for _, tc := range []struct {
		name string
		err  error
		park bool
	}{
		{"live", errInventoryLive, true},
		{"unacked", errInventoryUnacked, true},
		{"undurable entry", nil, true},
		{"reserved", errInventoryReserved, false},
		{"tenant drain", fmt.Errorf("%w: %w", errCoreShardTenantDrain, errors.New("injected")), false},
		{"inventory", errCoreShardInventory, false},
	} {
		f.h.mu.Lock()
		f.g.shard.cancelRetry()
		f.g.shard.revision++
		revision := f.g.shard.revision
		f.g.retiring = true
		f.h.mu.Unlock()
		ready, pins := f.h.coreShardReadyForShutdown(f.g, c, revision, retirementPins{}, tc.err)
		f.h.mu.Lock()
		parked := f.g.shard.checked == revision && f.g.shard.retry == nil
		retrying := f.g.shard.checked != revision && f.g.shard.retry != nil
		f.g.shard.cancelRetry()
		f.h.mu.Unlock()
		if ready || parked != tc.park || retrying == tc.park {
			t.Fatalf("%s: ready=%v parked=%v retrying=%v", tc.name, ready, parked, retrying)
		}
		if tc.err == nil && (pins.unacked != 1 || len(pins.entries) != 1 || pins.entries[0] != id) {
			t.Fatalf("%s: pins=%+v", tc.name, pins)
		}
	}
}

// The first child that is not exited decides between parking (live) and
// retrying (reserved), whatever precedes or follows it, and the pins count the
// whole inventory.
func TestCoreShardFinalInventoryMixedOrder(t *testing.T) {
	f := newCoreShardFixture(t)
	running := core.Status{State: "running"}
	reserved := core.Status{State: "reserved"}
	unacked := core.Status{State: "exited"}
	acked := core.Status{State: "exited", Acked: true}
	for _, tc := range []struct {
		name          string
		children      []core.Status
		want          error
		live, unacked int
	}{
		{"live before reserved", []core.Status{running, reserved}, errInventoryLive, 2, 0},
		{"reserved before live", []core.Status{reserved, running}, errInventoryReserved, 2, 0},
		{"unacked before live", []core.Status{unacked, running}, errInventoryLive, 1, 1},
		{"acked around unacked", []core.Status{acked, unacked, acked}, errInventoryUnacked, 0, 1},
		{"acked only", []core.Status{acked, acked}, nil, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var children []core.Status
			var pinning []string
			for i, st := range tc.children {
				st.ChildID = fmt.Sprintf("%s:%d", f.s.Endpoint().ID, i+1)
				children = append(children, st)
				if st.State != "exited" || !st.Acked {
					pinning = append(pinning, st.ChildID)
				}
			}
			f.wire.setReply(func(op string, b []byte) ([]byte, error) {
				if op != "list" {
					return b, nil
				}
				var rep struct {
					ID     uint64         `json:"request_id"`
					OK     bool           `json:"ok"`
					Result core.Inventory `json:"result"`
				}
				if err := json.Unmarshal(b, &rep); err != nil {
					return nil, err
				}
				rep.Result.Children = children
				out, err := json.Marshal(rep)
				return append(out, '\n'), err
			})
			defer f.wire.setReply(nil)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			pins, err := finalCoreShardInventory(ctx, f.c)
			if !errors.Is(err, tc.want) || errors.Is(err, errInventoryReserved) != (tc.want == errInventoryReserved) {
				t.Fatalf("err=%v, want %v", err, tc.want)
			}
			if pins.live != tc.live || pins.unacked != tc.unacked || !slices.Equal(pins.children, pinning) || len(pins.entries) != 0 {
				t.Fatalf("pins=%+v, want live=%d unacked=%d children=%v", pins, tc.live, tc.unacked, pinning)
			}
		})
	}
}

// One undurable exited entry parks the generation, yet every reservation the
// final inventory proved gone is still retired, and only the undurable entry
// is reported as a pin.
func TestCoreShardRetirementParkingRetiresReservedEntries(t *testing.T) {
	f := newCoreShardFixture(t)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	coreShardSpawn(t, f, f.h, id)
	c := f.g.clients[harnessRole]
	f.h.mu.Lock()
	e := f.h.entries[id]
	state := e.status.State
	e.status.State = "exited"
	var reserved []string
	for i := range 2 {
		st := core.Status{ChildID: fmt.Sprintf("gone-tenant:%d", i+1), State: "reserved"}
		reserved = append(reserved, f.h.entryKindLocked(f.g, st, "shard").id)
	}
	f.g.shard.cancelRetry()
	f.g.shard.revision++
	revision := f.g.shard.revision
	f.g.retiring = true
	f.h.mu.Unlock()

	ready, pins := f.h.coreShardReadyForShutdown(f.g, c, revision, retirementPins{}, nil)

	f.h.mu.Lock()
	parked := f.g.shard.checked == revision && f.g.shard.retry == nil && !f.g.retiring
	kept := f.h.entries[id] == e
	var left []string
	for _, r := range reserved {
		if f.h.entries[r] != nil {
			left = append(left, r)
		}
	}
	e.status.State = state
	f.h.mu.Unlock()
	if ready || !parked || !kept || len(left) != 0 {
		t.Fatalf("ready=%v parked=%v undurable kept=%v reserved left=%v", ready, parked, kept, left)
	}
	if !slices.Equal(pins.entries, []string{id}) || pins.unacked != 1 {
		t.Fatalf("pins=%+v, want only entry %s unacked", pins, id)
	}
}
