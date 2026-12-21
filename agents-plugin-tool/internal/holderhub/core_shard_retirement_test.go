package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
			err := f.h.finalGenerationInventory(ctx, f.g, f.g.clients[harnessRole])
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
			if f.h.coreShardReadyForShutdown(original, owner, revision, nil) {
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
	if err := capable.h.finalGenerationInventory(ctx, capable.g, legacy.c); !errors.Is(err, errCoreShardInventory) {
		t.Fatalf("lost tenant capability accepted: %v", err)
	}
	if err := legacy.h.finalGenerationInventory(ctx, legacy.g, legacy.c); err != nil {
		t.Fatalf("legacy empty inventory=%v", err)
	}
	if err := finalCoreShardInventory(ctx, capable.c); err != nil {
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
