package holderhub

import (
	"context"
	"errors"
	"fmt"
	"net"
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
	if err := finalCoreShardInventory(ctx, f.c); !errors.Is(err, errInventoryUnacked) {
		t.Fatalf("unconsumed final inventory=%v", err)
	}
	inv := coreShardInventory(t, f.c)
	if len(inv.Tenants) != 1 || inv.Tenants[0].State != "draining" || f.closedHosts.Load() != 0 {
		t.Fatalf("active==0 lost unconsumed tenant: %+v closed=%d", inv, f.closedHosts.Load())
	}
	allow.Store(true)
	if err := f.h.persistExit(e); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "last real consumption cleans tenant", func() (bool, string) {
		inv, err := f.c.ShardInventory(ctx, core.ShardInventoryOptions{})
		return err == nil && len(inv.Tenants) == 0 && f.closedHosts.Load() == 1, fmt.Sprintf("tenants=%d closed=%d err=%v", len(inv.Tenants), f.closedHosts.Load(), err)
	})
	if f.s.State() != "accepting" || coreShardExitCount(sink, id) != 1 || f.wire.count("ack") != 1 {
		t.Fatalf("state=%s exits=%d ack=%d", f.s.State(), coreShardExitCount(sink, id), f.wire.count("ack"))
	}
	if err := finalCoreShardInventory(ctx, f.c); err != nil {
		t.Fatalf("consumed final inventory=%v", err)
	}
	f.h.mu.Lock()
	remaining := len(f.h.entries)
	f.h.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("remaining entries=%d", remaining)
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
	f := newCoreShardFixture(t)
	f.h.opts.OnExit = func(wsholder.Descriptor, wsholder.Exit) error { return errors.New("durability unavailable") }
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	p := coreShardSpawn(t, f, f.h, id)
	e := entryOf(f.h, id)
	p.finish()
	wstestutil.Wait(t, "failed durable exit", func() (bool, string) {
		f.h.mu.Lock()
		defer f.h.mu.Unlock()
		return e.persistErr != nil, fmt.Sprint(e.persistErr)
	})
	// Bounded remote retention may expire; that is neither consumption nor Ack.
	f.clock.advance(core.DefaultUnconsumedGrace)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	wstestutil.Wait(t, "remote bounded result expired", func() (bool, string) {
		_, err := f.c.Status(ctx, e.raw)
		var wire *core.Error
		return errors.As(err, &wire) && (wire.Code == "result_expired" || wire.Code == "not_found"), fmt.Sprint(err)
	})
	inv, members, err := correlatedCoreInventory(ctx, f.c)
	if err != nil || len(inv.Children) != 0 || len(members) != 0 {
		t.Fatalf("expired inventory=%+v %v", inv, err)
	}
	f.h.mu.Lock()
	f.g.retiring = true
	revision := f.g.shard.revision
	f.h.mu.Unlock()
	if f.h.coreShardReadyForShutdown(f.g, f.g.clients[harnessRole], revision, nil) {
		t.Fatal("remote expiry discarded an undurable local exit")
	}
	f.h.mu.Lock()
	retained := f.h.entries[id] == e && !e.status.Acked && !e.shardDurable
	f.h.mu.Unlock()
	if !retained || f.wire.count("ack") != 0 {
		t.Fatal("expiry manufactured consumption")
	}
}
