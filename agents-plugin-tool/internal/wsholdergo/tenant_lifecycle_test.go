package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantCoreIdlePinsConstructionAndRestoresIdle(t *testing.T) {
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := newTenantTestFixture(t, func(o *Options) {
		o.IdleGrace, o.UnconsumedGrace = time.Second, 2*time.Second
		o.ShardAdapters = func(string, string, io.Writer) (ShardStarter, error) {
			close(entered)
			<-release
			return nil, errors.New("factory failure")
		}
	})
	f.s.mu.Lock()
	staleGeneration := f.s.timerGeneration
	f.s.mu.Unlock()
	var launchErr error
	go func() {
		_, launchErr = f.s.shardLaunch(tenantTestLaunch(1, ShardKey{Harness: "agy"}))
		close(finished)
	}()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "factory joined", finished) })
	wstestutil.WaitSignal(t, "factory entered", entered)
	f.clock.Advance(2 * time.Second)
	f.s.onTimer(staleGeneration) // A timer already dispatched before the pin is stale.
	if f.s.State() != "accepting" {
		t.Fatal("construction allowed Core idle fence")
	}
	unblock()
	wstestutil.WaitSignal(t, "failed launch returned", finished)
	assertWireErrorCode(t, launchErr, "adapter", true)
	wstestutil.Wait(t, "last construction pin restores Core idle", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.tenantPins == 0 && f.s.idleAt.Equal(f.clock.Now().Add(time.Second)), fmt.Sprintf("pins=%d idle=%v", f.s.tenantPins, f.s.idleAt)
	})
	f.clock.Advance(time.Second)
	wstestutil.WaitSignal(t, "Core retires after last unpin", f.s.Done())
}

func TestTenantDrainRetainsExitUntilAckOrExpiry(t *testing.T) {
	for _, mode := range []string{"profile", "credential", "adapter", "lifetime", "idle"} {
		for _, consume := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/ack-%v", mode, consume), func(t *testing.T) {
				f := newTenantTestFixture(t, func(o *Options) {
					o.IdleGrace, o.UnconsumedGrace = time.Second, 2*time.Second
				})
				ctx := testContext(t)
				key := ShardKey{Harness: "agy", Profile: "target"}
				id := f.launch(t, 1, key)
				owner := tenantTestOwner(t, f.s, id)
				if mode == "lifetime" {
					owner.mu.Lock()
					owner.opts.Limits.LifetimeEntries = 1
					owner.mu.Unlock()
				}
				tenantTestSpawn(t, f.c, id)
				sibling := f.launch(t, 2, ShardKey{Harness: "codex"})
				tenantTestSpawn(t, f.c, sibling)
				coreID, err := f.c.Reserve(ctx)
				if err != nil {
					t.Fatal(err)
				}
				tenantTestSpawn(t, f.c, coreID)
				switch mode {
				case "profile", "credential":
					profile := key.Profile
					drain := ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: key.Harness, Profile: &profile}
					if mode == "credential" {
						drain.CredGen = 1
					}
					if err := f.c.ShardDrain(ctx, drain); err != nil {
						t.Fatal(err)
					}
				case "adapter":
					f.factory.at(0).triggerDrain()
				}
				f.factory.at(0).finishAll(ExitStatus{Code: 7, Reason: "fixture"})
				tenantTestStatus(t, f.c, id, "exited")
				f.clock.Advance(DefaultIdleGrace)
				status, err := f.c.Status(ctx, id)
				if err != nil || status.Exit == nil || status.Exit.Code != 7 || status.Acked {
					t.Fatalf("drain discarded result: %+v %v", status, err)
				}
				if consume {
					// A failed Ack/restarted consumer must find the original exit.
					f.c.Close()
					if err := f.c.Ack(ctx, id); err == nil {
						t.Fatal("closed consumer Ack succeeded")
					}
					f.c = testClient(t, f.s)
					tenantTestStatus(t, f.c, id, "exited")
					if err := f.c.Ack(ctx, id); err != nil {
						t.Fatal(err)
					}
					if mode == "idle" {
						f.clock.Advance(DefaultIdleGrace)
					}
				} else {
					f.clock.Advance(DefaultUnconsumedGrace - DefaultIdleGrace - time.Nanosecond)
					tenantTestStatus(t, f.c, id, "exited")
					f.clock.Advance(time.Nanosecond)
				}
				wstestutil.WaitSignal(t, "tenant retires after consumption/expiry", owner.Done())
				for _, live := range []string{sibling, coreID} {
					tenantTestStatus(t, f.c, live, "running")
				}
				if f.s.State() != "accepting" {
					t.Fatal("tenant retirement fenced Core")
				}
				f.s.mu.Lock()
				for conn := range f.s.connections {
					if conn.subs[id] != nil {
						t.Error("retired tenant subscription retained")
					}
					for _, ordered := range conn.order {
						if ordered == id {
							t.Error("retired tenant subscription order retained")
						}
					}
				}
				if len(owner.children) != 0 {
					t.Error("retired tenant retains child references")
				}
				f.s.mu.Unlock()
			})
		}
	}
}

func TestTenantRetirementPreservesReservations(t *testing.T) {
	for _, action := range []string{"spawn", "expire", "explicit-drain", "shutdown"} {
		t.Run(action, func(t *testing.T) {
			f := newTenantTestFixture(t)
			id := f.launch(t, 1, ShardKey{Harness: "agy"})
			owner := tenantTestOwner(t, f.s, id)
			f.factory.at(0).triggerDrain()
			tenantTestStatus(t, f.c, id, "reserved")
			_, err := owner.reserve()
			assertWireErrorCode(t, err, "draining", true)
			switch action {
			case "spawn":
				tenantTestSpawn(t, f.c, id)
				f.factory.at(0).finishAll(ExitStatus{})
				tenantTestStatus(t, f.c, id, "exited")
				if err := f.c.Ack(testContext(t), id); err != nil {
					t.Fatal(err)
				}
			case "explicit-drain":
				if err := f.c.ShardDrain(testContext(t), ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy"}); err != nil {
					t.Fatal(err)
				}
			case "shutdown":
				zero := int64(0)
				r, err := f.s.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero})
				if err != nil || r.ShuttingDown || len(r.Remaining) != 1 || r.Remaining[0].ChildID != id {
					t.Fatalf("reservation shutdown=%+v %v", r, err)
				}
				spec := fakeSpec(t, id)
				spec.Kind = "worker"
				_, err = f.c.Spawn(testContext(t), spec)
				assertWireErrorCode(t, err, "draining", true)
				f.clock.Advance(20 * time.Second)
			case "expire":
				f.clock.Advance(20 * time.Second)
			}
			wstestutil.WaitSignal(t, "reservation tenant retired", owner.Done())
		})
	}
}

func TestTenantCoreShutdownWaitsForRealChildCleanupAndAck(t *testing.T) {
	var cleaned atomic.Int32
	f := newTenantTestFixture(t, func(o *Options) {
		o.Hooks.Cleanup = func(context.Context, Endpoint) error { cleaned.Add(1); return nil }
	})
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	owner := tenantTestOwner(t, f.s, id)
	tenantTestSpawn(t, f.c, id)
	p := f.factory.at(0).processAt(0)
	p.mu.Lock()
	p.closeErr = errors.New("tree cleanup pending")
	p.mu.Unlock()
	t.Cleanup(func() {
		p.mu.Lock()
		p.closeErr, p.signalErr = nil, nil
		p.mu.Unlock()
		select {
		case <-p.cleanupReady:
		default:
			close(p.cleanupReady)
		}
	})
	p.finish()
	tenantTestStatus(t, f.c, id, "cleanup_pending")
	p.mu.Lock()
	p.signalErr = errors.New("tree still owned")
	p.mu.Unlock()
	zero := int64(0)
	r, err := f.s.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero})
	if err != nil || r.ShuttingDown || len(r.Remaining) != 1 || r.Remaining[0].ChildID != id || cleaned.Load() != 0 {
		t.Fatalf("Core discarded descendant: %+v %v cleanup=%d", r, err, cleaned.Load())
	}
	p.mu.Lock()
	p.closeErr, p.signalErr = nil, nil
	p.mu.Unlock()
	close(p.cleanupReady)
	tenantTestStatus(t, f.c, id, "exited")
	if cleaned.Load() != 0 || f.s.State() != "draining" {
		t.Fatal("Core cleaned before descendant Ack")
	}
	if err := f.c.Ack(testContext(t), id); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "tenant cleanup joined", owner.Done())
	wstestutil.WaitSignal(t, "Core cleanup joined", f.s.Done())
	if cleaned.Load() != 1 || p.waits.Load() != 1 || p.closes.Load() < 2 {
		t.Fatalf("cleanup=%d waits=%d closes=%d", cleaned.Load(), p.waits.Load(), p.closes.Load())
	}
}

func TestTenantCoreShutdownRetriesHostCleanup(t *testing.T) {
	var cleaned atomic.Int32
	f := newTenantTestFixture(t, func(o *Options) {
		o.Hooks.Cleanup = func(context.Context, Endpoint) error { cleaned.Add(1); return nil }
	})
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	owner := tenantTestOwner(t, f.s, id)
	starter := f.factory.at(0)
	starter.setCloseHostErr(errors.New("host cleanup pending"))
	t.Cleanup(func() { starter.setCloseHostErr(nil) })
	if err := f.c.ShardDrain(testContext(t), ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy"}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "tenant cleanup failed and retry armed", func() (bool, string) {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		return owner.cleanupErr != nil && owner.cleanupRetry != 0 && !owner.closing, owner.state
	})
	zero := int64(0)
	r, err := f.s.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero})
	assertWireErrorCode(t, err, "cleanup_failed", false)
	if r.ShuttingDown || cleaned.Load() != 0 || f.s.State() != "draining" {
		t.Fatalf("failed host cleanup lost ownership: %+v cleanup=%d", r, cleaned.Load())
	}
	starter.setCloseHostErr(nil)
	r, err = f.s.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero})
	if err != nil || !r.ShuttingDown {
		t.Fatalf("real cleanup retry=%+v %v", r, err)
	}
	wstestutil.WaitSignal(t, "Core retired after real host cleanup", f.s.Done())
	if cleaned.Load() != 1 || starter.closeCalls.Load() < 3 {
		t.Fatalf("cleanup=%d host attempts=%d", cleaned.Load(), starter.closeCalls.Load())
	}
}

func TestTenantDiscardedHostCleanupKeepsCorePin(t *testing.T) {
	starter := newFakeShardStarter(77)
	starter.setCloseHostErr(errors.New("candidate cleanup pending"))
	f := newTenantTestFixture(t, func(o *Options) {
		o.ShardAdapters = func(string, string, io.Writer) (ShardStarter, error) {
			return starter, errors.New("factory failed after acquiring host")
		}
	})
	t.Cleanup(func() { starter.setCloseHostErr(nil); f.clock.Advance(30 * time.Second) })
	_, err := f.s.shardLaunch(tenantTestLaunch(1, ShardKey{Harness: "agy"}))
	assertWireErrorCode(t, err, "adapter", true)
	wstestutil.Wait(t, "failed candidate cleanup retry armed", func() (bool, string) {
		return starter.closeCalls.Load() == 1 && f.clock.count() == 1, fmt.Sprintf("attempts=%d timers=%d", starter.closeCalls.Load(), f.clock.count())
	})
	zero := int64(0)
	r, err := f.s.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero})
	if err != nil || r.ShuttingDown || f.s.State() != "draining" {
		t.Fatalf("Core forgot failed candidate cleanup: %+v %v", r, err)
	}
	starter.setCloseHostErr(nil)
	f.clock.Advance(time.Second)
	wstestutil.WaitSignal(t, "candidate cleanup releases Core", f.s.Done())
	if starter.closeCalls.Load() != 2 {
		t.Fatalf("host cleanup attempts=%d", starter.closeCalls.Load())
	}
}

func TestTenantForcedCancellationRetainsExitAndFencesSpawn(t *testing.T) {
	clock, factory := newClock(), &tenantTestFactory{}
	ready, ended := make(chan struct{}), make(chan struct{})
	var cleaned atomic.Int32
	s, err := NewService(Options{Endpoint: endpoint(), Clock: clock, ShardAdapters: factory.build,
		Hooks: Hooks{Ready: func(context.Context, Endpoint) error { close(ready); return nil },
			Cleanup: func(context.Context, Endpoint) error { cleaned.Add(1); return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var serveErr error
	go func() { serveErr = s.Serve(ctx, ln); close(ended) }()
	t.Cleanup(func() { cancel(); tenantTestCleanup(t, s); wstestutil.WaitSignal(t, "canceled Serve joined", ended) })
	wstestutil.WaitSignal(t, "Core ready", ready)
	c := testClient(t, s)
	id, err := c.ShardLaunch(testContext(t), tenantTestLaunch(1, ShardKey{Harness: "agy"}))
	if err != nil {
		t.Fatal(err)
	}
	tenantTestSpawn(t, c, id)
	reserved, err := c.ShardLaunch(testContext(t), tenantTestLaunch(2, ShardKey{Harness: "agy"}))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	tenantTestStatus(t, c, id, "exited")
	spec := fakeSpec(t, reserved)
	spec.Kind = "worker"
	_, err = c.Spawn(testContext(t), spec)
	assertWireErrorCode(t, err, "draining", true)
	if cleaned.Load() != 0 || s.State() != "draining" {
		t.Fatal("cancellation cleaned Core before retained descendant")
	}
	if err := c.Ack(testContext(t), id); err != nil {
		t.Fatal(err)
	}
	clock.Advance(20 * time.Second)
	wstestutil.WaitSignal(t, "cancellation joins descendants", ended)
	if serveErr != nil || cleaned.Load() != 1 {
		t.Fatalf("Serve=%v cleanup=%d", serveErr, cleaned.Load())
	}
}

type tenantLifecycleBlockedClose struct {
	*fakeShardStarter
	entered, release chan struct{}
	once             sync.Once
}

func (s *tenantLifecycleBlockedClose) CloseHost() error {
	s.once.Do(func() { close(s.entered) })
	<-s.release
	return s.fakeShardStarter.CloseHost()
}

func TestTenantCoreShutdownJoinsBlockedFactoryAndHostCleanup(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	starter := &tenantLifecycleBlockedClose{fakeShardStarter: newFakeShardStarter(77), entered: make(chan struct{}), release: make(chan struct{})}
	var releaseFactory, releaseHost sync.Once
	var cleaned atomic.Int32
	f := newTenantTestFixture(t, func(o *Options) {
		o.ShardAdapters = func(string, string, io.Writer) (ShardStarter, error) {
			close(entered)
			<-release
			return starter, nil
		}
		o.Hooks.Cleanup = func(context.Context, Endpoint) error { cleaned.Add(1); return nil }
	})
	finished := make(chan struct{})
	var launchErr error
	go func() {
		_, launchErr = f.s.shardLaunch(tenantTestLaunch(1, ShardKey{Harness: "agy"}))
		close(finished)
	}()
	t.Cleanup(func() {
		releaseFactory.Do(func() { close(release) })
		releaseHost.Do(func() { close(starter.release) })
		wstestutil.WaitSignal(t, "fenced factory joined", finished)
	})
	wstestutil.WaitSignal(t, "factory admitted before shutdown", entered)
	zero := int64(0)
	r, err := f.s.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero})
	if err != nil || r.ShuttingDown || cleaned.Load() != 0 {
		t.Fatalf("construction escaped shutdown: %+v %v cleanup=%d", r, err, cleaned.Load())
	}
	releaseFactory.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "candidate cleanup entered", starter.entered)
	wstestutil.WaitSignal(t, "candidate refused after factory returned", finished)
	assertWireErrorCode(t, launchErr, "draining", true)
	r, err = f.s.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero})
	if err != nil || r.ShuttingDown || cleaned.Load() != 0 {
		t.Fatalf("host cleanup escaped pin: %+v %v cleanup=%d", r, err, cleaned.Load())
	}
	releaseHost.Do(func() { close(starter.release) })
	wstestutil.WaitSignal(t, "real host cleanup releases Core", f.s.Done())
	if cleaned.Load() != 1 || starter.closeCalls.Load() != 1 {
		t.Fatalf("cleanup=%d host calls=%d", cleaned.Load(), starter.closeCalls.Load())
	}
}
