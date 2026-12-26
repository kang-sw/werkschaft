package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCoreShardDurableFailureBeforeAckAndFinalConsumptionCleanup(t *testing.T) {
	f := newCoreShardFixture(t)
	var allow atomic.Bool
	var attempts atomic.Int32
	sink := newShardRecorderSink()
	f.h.AddSink(sink)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	f.h.opts.OnExit = func(d wsholder.Descriptor, exit wsholder.Exit) error {
		attempts.Add(1)
		if d.ID != id || d.StartedAt == 0 || exit.StoppedAt == "" || exit.ExitCode == nil || coreShardExitCount(sink, id) != 1 {
			return errors.New("missing delivered durable metadata")
		}
		if !allow.Load() {
			return errors.New("injected durable callback failure")
		}
		return nil
	}
	p := coreShardSpawn(t, f, f.h, id)
	e := entryOf(f.h, id)
	f.h.CoreShardHost().DrainShardProfile("agy", "", "")
	p.finish()
	wstestutil.Wait(t, "durable callback failure recorded", func() (bool, string) {
		f.h.mu.Lock()
		defer f.h.mu.Unlock()
		return e.persistErr != nil && e.exitSeen && !e.shardDurable, fmt.Sprintf("attempts=%d err=%v", attempts.Load(), e.persistErr)
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	st, err := f.c.Status(ctx, e.raw)
	if err != nil || st.State != "exited" || st.Acked || f.wire.count("ack") != 0 {
		t.Fatalf("Ack preceded durability: status=%+v err=%v ack=%d", st, err, f.wire.count("ack"))
	}
	if _, err := finalCoreShardInventory(ctx, f.c); !errors.Is(err, errInventoryUnacked) {
		t.Fatalf("unconsumed final inventory=%v", err)
	}
	inv := coreShardInventory(t, f.c)
	if len(inv.Tenants) != 1 || inv.Tenants[0].State != "draining" || f.closedHosts.Load() != 0 {
		t.Fatalf("active==0 lost unconsumed tenant: %+v closed=%d", inv, f.closedHosts.Load())
	}
	allow.Store(true)
	wstestutil.Wait(t, "last real consumption cleans tenant", func() (bool, string) {
		inv, err := f.c.ShardInventory(ctx, core.ShardInventoryOptions{})
		return err == nil && len(inv.Tenants) == 0 && f.closedHosts.Load() == 1, fmt.Sprintf("tenants=%d closed=%d err=%v", len(inv.Tenants), f.closedHosts.Load(), err)
	})
	if f.s.State() != "accepting" || coreShardExitCount(sink, id) != 1 || f.wire.count("ack") != 1 {
		t.Fatalf("state=%s exits=%d ack=%d", f.s.State(), coreShardExitCount(sink, id), f.wire.count("ack"))
	}
	if _, err := finalCoreShardInventory(ctx, f.c); err != nil {
		t.Fatalf("consumed final inventory=%v", err)
	}
	f.h.mu.Lock()
	remaining := len(f.h.entries)
	f.h.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("remaining entries=%d", remaining)
	}
	wstestutil.WaitSignal(t, "consumed exit worker released", e.workerDone)
	f.h.mu.Lock()
	clean := e.status.Acked && !e.coreShardExpired && e.coreShardRetry == nil && f.h.rawIDs[e.raw] == ""
	f.h.mu.Unlock()
	if !clean || attempts.Load() < 2 {
		t.Fatalf("automatic retry did not consume and clean exit: clean=%v attempts=%d", clean, attempts.Load())
	}
}

func TestCoreShardLostAckRecoversWithoutDuplicateExit(t *testing.T) {
	dropped := make(chan struct{})
	var once sync.Once
	f := newCoreShardFixture(t, func(o *core.Options) {
		wrap := o.Hooks.WrapConn
		o.Hooks.WrapConn = func(c net.Conn) net.Conn { return wrap(&dropAckReplyConn{Conn: c, dropped: dropped, once: &once}) }
	})
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	f.h.attachGeneration = func(ctx context.Context, _ core.Record) (*core.Client, error) {
		enteredOnce.Do(func() { close(entered) })
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return core.Dial(ctx, f.s.Endpoint())
	}
	var persisted atomic.Int32
	f.h.opts.OnExit = func(wsholder.Descriptor, wsholder.Exit) error { persisted.Add(1); return nil }
	sink := newShardRecorderSink()
	f.h.AddSink(sink)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	p := coreShardSpawn(t, f, f.h, id)
	e := entryOf(f.h, id)
	p.finish()
	wstestutil.WaitSignal(t, "successful tenant Ack reply dropped", dropped)
	wstestutil.WaitSignal(t, "tenant recovery paused", entered)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	st, err := f.c.Status(ctx, e.raw)
	if err != nil || !st.Acked {
		t.Fatalf("server did not apply lost Ack: %+v %v", st, err)
	}
	// persistMu establishes that the failed Ack has updated durable local state.
	e.persistMu.Lock()
	f.h.mu.Lock()
	durable := e.shardDurable && !e.status.Acked && f.h.entries[id] == e
	f.h.mu.Unlock()
	e.persistMu.Unlock()
	if !durable {
		t.Fatal("lost reply forgot the durable exit")
	}
	unblock()
	wstestutil.Wait(t, "authenticated census settles lost Ack", func() (bool, string) {
		f.h.mu.Lock()
		defer f.h.mu.Unlock()
		return f.h.entries[id] == nil && e.status.Acked, fmt.Sprintf("acked=%v err=%v", e.status.Acked, e.persistErr)
	})
	f.h.Scan()
	if persisted.Load() != 1 || coreShardExitCount(sink, id) != 1 || f.wire.count("ack") != 1 {
		t.Fatalf("durable=%d exits=%d Ack=%d", persisted.Load(), coreShardExitCount(sink, id), f.wire.count("ack"))
	}
}

func TestCoreShardExpiredResultCannotStandInForDurability(t *testing.T) {
	for _, mode := range []string{"idle", "drained"} {
		t.Run(mode, func(t *testing.T) {
			var f *coreShardFixture
			f = newCoreShardFixture(t, func(o *core.Options) {
				o.Starter = core.StartFunc(func(ctx context.Context, spec core.SpawnSpec) (core.Process, error) {
					return (&coreShardStarter{fixture: f}).Start(ctx, spec)
				})
			})
			sink := newShardRecorderSink()
			f.h.AddSink(sink)
			id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
			e := entryOf(f.h, id)
			type durableRecord struct {
				Descriptor wsholder.Descriptor
				Exit       wsholder.Exit
			}
			store := filepath.Join(f.root, "durable", "exit.json")
			var writes atomic.Int32
			f.h.opts.OnExit = func(d wsholder.Descriptor, exit wsholder.Exit) error {
				b, err := json.Marshal(durableRecord{d, exit})
				if err == nil {
					err = os.WriteFile(store, b, 0600)
				}
				if err == nil {
					writes.Add(1)
				}
				return err
			}
			p := coreShardSpawn(t, f, f.h, id)
			key := wsholder.ShardKey{Harness: "agy", Profile: "sibling"}
			if mode == "drained" {
				f.h.CoreShardHost().DrainShardProfile("agy", "", "")
			}
			sibling := coreShardLaunch(t, f.h, key)
			coreShardSpawn(t, f, f.h, sibling)
			native := reserve(t, f.h, f.g, "worker")
			coreShardSpawn(t, f, f.h, native)
			p.finish()
			wstestutil.Wait(t, "failed durable exit", func() (bool, string) {
				f.h.mu.Lock()
				defer f.h.mu.Unlock()
				return e.persistErr != nil && e.coreShardRetry != nil, fmt.Sprint(e.persistErr)
			})
			// Bounded remote retention may expire; that is neither consumption nor Ack.
			f.clock.advance(core.DefaultUnconsumedGrace)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			wantCode := "not_found"
			wstestutil.Wait(t, "remote bounded result expired", func() (bool, string) {
				_, err := f.c.Status(ctx, e.raw)
				var wire *core.Error
				return errors.As(err, &wire) && wire.Code == wantCode, fmt.Sprint(err)
			})
			inv, members, err := correlatedCoreInventory(ctx, f.c)
			if err != nil || len(inv.Children) != 2 || len(members) != 1 {
				t.Fatalf("expired inventory=%+v %v", inv, err)
			}
			f.h.mu.Lock()
			f.g.retiring = true
			revision := f.g.shard.revision
			f.h.mu.Unlock()
			if ready, _ := f.h.coreShardReadyForShutdown(f.g, f.g.clients[harnessRole], revision, retirementPins{}, nil); ready {
				t.Fatal("remote expiry discarded an undurable local exit")
			}
			f.h.mu.Lock()
			retained := f.h.entries[id] == e && !e.status.Acked && !e.shardDurable && !e.coreShardExpired
			// Mark a completed passive retirement check; expiry cleanup must dirty it.
			f.h.drainOnly[f.g.record.ID] = true
			f.g.shard.checked = f.g.shard.revision
			f.h.mu.Unlock()
			if !retained || f.wire.count("ack") != 0 {
				t.Fatal("expiry manufactured consumption")
			}
			// Restore actual storage, then let the automatic retry persist and resolve
			// expiry. No Scan or manual persistence retry may drive this transition.
			if err := os.Mkdir(filepath.Dir(store), 0700); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "expired durable exit worker released", e.workerDone)
			// Join the persistExit deferred retry decision as well as delivery. A
			// stale callback must retain the explicit expiry and issue no new Ack.
			e.persistMu.Lock()
			f.h.mu.Lock()
			var expired *core.Error
			clean := f.h.entries[id] == nil && f.h.rawIDs[e.raw] == "" && e.shardDurable &&
				e.coreShardExpired && !e.status.Acked && e.coreShardRetry == nil &&
				e.coreShardBackoff == 0 && errors.As(e.persistErr, &expired) && expired.Code == wantCode
			f.h.mu.Unlock()
			e.persistMu.Unlock()
			if !clean {
				t.Fatal("expired durable exit retained runtime state or lost its non-Ack outcome")
			}
			acks := f.wire.count("ack")
			if err := f.h.persistExit(e); !errors.As(err, &expired) || expired.Code != wantCode {
				t.Fatalf("stale callback lost expiry: %v", err)
			}
			f.h.Scan()
			f.h.retireOtherHashes() // Causal barrier: live siblings still prohibit shutdown.
			b, err := os.ReadFile(store)
			var saved durableRecord
			if err != nil || json.Unmarshal(b, &saved) != nil || saved.Descriptor.ID != id ||
				saved.Descriptor.StartedAt == 0 || saved.Exit.ExitCode == nil || saved.Exit.StoppedAt == "" {
				t.Fatalf("durable exit did not reopen: %s %v", b, err)
			}
			for _, live := range []string{sibling, native} {
				st, err := f.c.Status(ctx, entryOf(f.h, live).raw)
				if err != nil || st.State != "running" || st.Acked {
					t.Fatalf("live sibling changed: %+v %v", st, err)
				}
			}
			if writes.Load() != 1 || coreShardExitCount(sink, id) != 1 || f.wire.count("ack") != acks ||
				acks != 1 || f.wire.count("shutdown") != 0 || f.s.State() != "accepting" {
				t.Fatalf("writes=%d exits=%d Ack=%d/%d shutdown=%d state=%s", writes.Load(), coreShardExitCount(sink, id),
					f.wire.count("ack"), acks, f.wire.count("shutdown"), f.s.State())
			}
		})
	}
}

func TestCoreShardExpiredExitRequiresDurabilityAndCurrentOwner(t *testing.T) {
	f := newCoreShardFixture(t)
	for _, mode := range []string{"result_expired", "not_found", "transport", "unknown-outcome", "partial-inventory", "wrong-child", "undurable", "undelivered", "client", "generation", "raw-alias"} {
		t.Run(mode, func(t *testing.T) {
			// Bound proof classification to one authenticated connection and one
			// entry. Actual expiry and worker release run through the service above.
			g := &generation{record: f.g.record, coreShardCapable: true, shard: shardRetirement{revision: 1, checked: 1}}
			g.clients[harnessRole] = f.c
			e := &entry{id: "gs-proof", raw: "tenant:1", generation: g, coreShard: true,
				exitSeen: true, shardDurable: true, done: make(chan struct{})}
			h := &Hub{generations: map[string]*generation{g.record.ID: g}, entries: map[string]*entry{e.id: e},
				rawIDs: map[string]string{e.raw: e.id}, drainOnly: map[string]bool{g.record.ID: true}}
			var proof error = &core.Error{Code: "result_expired", ChildID: e.raw, Uncertain: true}
			current := f.c
			switch mode {
			case "not_found":
				proof = &core.Error{Code: "not_found", PreAdmission: true}
			case "transport":
				proof = errors.New("connection ended")
			case "unknown-outcome":
				proof = &core.Error{Code: "outcome_unknown", ChildID: e.raw, Uncertain: true}
			case "partial-inventory":
				proof = coreShardInventoryError(&core.Error{Code: "not_found"})
			case "wrong-child":
				proof = &core.Error{Code: "result_expired", ChildID: "tenant:2", Uncertain: true}
			case "undurable":
				e.shardDurable = false
			case "undelivered":
				e.exitSeen = false
			case "client":
				g.clients[harnessRole] = f.g.clients[harnessRole]
			case "generation":
				h.generations[g.record.ID] = f.g
			case "raw-alias":
				h.rawIDs[e.raw] = "gs-replacement"
			}
			h.mu.Lock()
			expired := h.expireCoreShardExitLocked(e, current, proof)
			h.mu.Unlock()
			want := mode == "result_expired" || mode == "not_found"
			if expired != want || e.status.Acked || e.coreShardExpired != want || (h.entries[e.id] == nil) != want {
				t.Fatalf("expiry=%v want=%v Ack=%v expired-state=%v retained=%v", expired, want, e.status.Acked, e.coreShardExpired, h.entries[e.id] != nil)
			}
			if want && (h.rawIDs[e.raw] != "" || g.shard.revision == g.shard.checked) {
				t.Fatal("expiry retained raw identity or failed to dirty retirement")
			}
		})
	}
}

// Stop on a retiring generation ends the child and delivers its exit, but the
// acknowledgement waits until the generation takes requests again. That is
// neither a daemon shutdown nor an unknown holder.
func TestCoreShardRetiringStopReturnsExitAckPending(t *testing.T) {
	f := newCoreShardFixture(t)
	var persisted atomic.Int32
	f.h.opts.OnExit = func(wsholder.Descriptor, wsholder.Exit) error { persisted.Add(1); return nil }
	sink := newShardRecorderSink()
	f.h.AddSink(sink)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	p := coreShardSpawn(t, f, f.h, id)
	e := entryOf(f.h, id)
	setRetiring := func(retiring bool) {
		f.h.mu.Lock()
		f.g.retiring = retiring
		f.h.mu.Unlock()
	}
	setRetiring(true)
	// The second Stop is the runner's next start asking about the same holder.
	for attempt := 1; attempt <= 2; attempt++ {
		err := f.h.Stop(id)
		if !errors.Is(err, wsholder.ErrExitAckPending) || errors.Is(err, wsholder.ErrStopping) || errors.Is(err, wsholder.ErrUnknownHolder) {
			t.Fatalf("stop %d on a retiring generation = %v, want only ErrExitAckPending", attempt, err)
		}
		wstestutil.WaitSignal(t, "stopped child ended", p.done)
		e.persistMu.Lock()
		f.h.mu.Lock()
		fenced := f.h.entries[id] == e && e.exitSeen && !e.status.Acked && !e.shardDurable && e.coreShardRetry != nil
		f.h.mu.Unlock()
		e.persistMu.Unlock()
		if !fenced || persisted.Load() != 0 || f.wire.count("ack") != 0 || coreShardExitCount(sink, id) != 1 {
			t.Fatalf("stop %d: fenced=%v durable=%d ack=%d exits=%d", attempt, fenced, persisted.Load(), f.wire.count("ack"), coreShardExitCount(sink, id))
		}
	}
	setRetiring(false)
	wstestutil.Wait(t, "deferred acknowledgement completed", func() (bool, string) {
		f.h.mu.Lock()
		defer f.h.mu.Unlock()
		return f.h.entries[id] == nil && e.status.Acked, fmt.Sprintf("acked=%v err=%v", e.status.Acked, e.persistErr)
	})
	if persisted.Load() != 1 || f.wire.count("ack") != 1 || coreShardExitCount(sink, id) != 1 {
		t.Fatalf("durable=%d ack=%d exits=%d", persisted.Load(), f.wire.count("ack"), coreShardExitCount(sink, id))
	}
	if err := f.h.Stop(id); !errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, wsholder.ErrExitAckPending) {
		t.Fatalf("stop after the acknowledgement = %v, want ErrUnknownHolder", err)
	}
}

// A daemon shutdown and a failed exit write keep their own errors.
func TestCoreShardExitAckPendingExcludesOtherFailures(t *testing.T) {
	f := newCoreShardFixture(t)
	injected := errors.New("injected durable callback failure")
	f.h.opts.OnExit = func(wsholder.Descriptor, wsholder.Exit) error { return injected }
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	coreShardSpawn(t, f, f.h, id)
	if err := f.h.Stop(id); !errors.Is(err, injected) || errors.Is(err, wsholder.ErrExitAckPending) {
		t.Fatalf("stop with a failed exit write = %v, want the write failure", err)
	}
	setStopping := func(stopping bool) {
		f.h.mu.Lock()
		f.h.stopping = stopping
		f.h.mu.Unlock()
	}
	setStopping(true)
	defer setStopping(false)
	_, err := f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"})
	if !errors.Is(err, wsholder.ErrStopping) || errors.Is(err, wsholder.ErrExitAckPending) {
		t.Fatalf("launch during shutdown = %v, want ErrStopping", err)
	}
}
