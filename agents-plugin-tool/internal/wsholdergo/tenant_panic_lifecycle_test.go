package wsholdergo

import (
	"bytes"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func tenantPanicTimerArmed(clock *fakeClock, delay time.Duration) bool {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	for timer := range clock.timers {
		if timer.active && timer.due.Equal(clock.now.Add(delay)) {
			return true
		}
	}
	return false
}

func TestTenantPanicCleanupRetryKeepsSiblingCoreAndPTYLive(t *testing.T) {
	raw, log := newTenantPanicStarter("callback"), &tenantPanicLog{}
	raw.closeMode.Store(1)
	f := tenantPanicFixture(t, raw, log)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	owner := tenantTestOwner(t, f.s, id)
	tenantTestSpawn(t, f.c, id)
	p := raw.process(t)
	wstestutil.WaitSignal(t, "tenant waiter entered before adapter failure", p.waitEntered)
	// Always release the real fixture host if an assertion fails mid-retry.
	t.Cleanup(func() {
		raw.closeMode.Store(0)
		_ = raw.CloseHost()
		f.clock.Advance(30 * time.Second)
	})

	sibling := f.launch(t, 2, ShardKey{Harness: "codex"})
	tenantTestSpawn(t, f.c, sibling)
	core, err := f.c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tenantTestSpawn(t, f.c, core)
	coreEvents := collect(t, f.c)

	ptyRaw := newFakeShardStarter(12345)
	pty := testService(t, Options{Endpoint: ptyEndpoint(), Clock: newClock(), Starter: ptyRaw})
	ptyClient := testClient(t, pty)
	ptyEvents := collect(t, ptyClient)
	ptyID, err := ptyClient.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := fakeSpec(t, ptyID)
	spec.Kind, spec.Mode, spec.Rows, spec.Cols = "terminal", "pty", 24, 80
	if _, err := ptyClient.Spawn(ctx, spec); err != nil {
		t.Fatal(err)
	}
	progress := func(label string) {
		t.Helper()
		for _, child := range []struct {
			client *Client
			id     string
			proc   *fakeShardProcess
			events *eventLog
		}{{f.c, sibling, f.factory.at(0).processAt(0), coreEvents},
			{f.c, core, f.s.opts.Starter.(*fakeShardStarter).processAt(0), coreEvents},
			{ptyClient, ptyID, ptyRaw.processAt(0), ptyEvents}} {
			st := tenantTestStatus(t, child.client, child.id, "running")
			text := []byte(label + "\n")
			if n, err := child.client.Stdin(ctx, child.id, st.AttachmentEpoch, text, false); err != nil || n != len(text) {
				t.Fatalf("healthy stdin=%d err=%v", n, err)
			}
			wstestutil.Wait(t, "healthy input reaches process", func() (bool, string) {
				child.proc.in.mu.Lock()
				defer child.proc.in.mu.Unlock()
				return bytes.Contains(child.proc.in.data, text), string(child.proc.in.data)
			})
			if _, err := child.proc.outWriter.Write(text); err != nil {
				t.Fatal(err)
			}
			waitOutputContains(t, child.events, child.id, label)
		}
	}
	progress("before-panic")
	raw.callbackPanic(t)
	wstestutil.Wait(t, "panicking host cleanup scheduled a one-second retry", func() (bool, string) {
		return raw.closeCalls.Load() == 1 && tenantPanicTimerArmed(f.clock, time.Second), fmt.Sprint(raw.closeCalls.Load())
	})
	row := tenantPanicInventory(t, f.c, id)
	if row.State != "quarantined" || len(row.Children) != 1 || row.Children[0].State != "running" {
		t.Fatalf("failed cleanup pretended to finish the child: %+v", row)
	}
	progress("cleanup-panicked")
	f.clock.Advance(time.Second - time.Nanosecond)
	if raw.closeCalls.Load() != 1 {
		t.Fatal("host cleanup retried before its injected-clock deadline")
	}
	raw.closeMode.Store(2)
	f.clock.Advance(time.Nanosecond)
	wstestutil.Wait(t, "failed cleanup scheduled a two-second retry", func() (bool, string) {
		return raw.closeCalls.Load() == 2 && tenantPanicTimerArmed(f.clock, 2*time.Second), fmt.Sprint(raw.closeCalls.Load())
	})
	progress("cleanup-returned-error")
	f.s.mu.Lock()
	pins, resident := f.s.tenantPins, f.s.tenants[tenantTestPrefix(id)] != nil
	f.s.mu.Unlock()
	if pins != 2 || !resident {
		t.Fatalf("cleanup failure released ownership: pins=%d resident=%v", pins, resident)
	}
	raw.closeMode.Store(0)
	f.clock.Advance(2 * time.Second)
	wstestutil.WaitSignal(t, "third host cleanup really joined", raw.hostJoined)
	st := tenantTestStatus(t, f.c, id, "exited")
	if st.Acked || st.Exit == nil || st.Exit.Reason != "tenant_panic" || st.Exit.Detail != "" {
		t.Fatalf("cleanup lost unconsumed sanitized exit: %+v", st)
	}
	// The callback cannot erase the retained result when its consumer disconnects.
	f.c.Close()
	if err := f.c.Ack(ctx, id); err == nil {
		t.Fatal("disconnected consumer unexpectedly acknowledged the result")
	}
	f.c = testClient(t, f.s)
	tenantTestStatus(t, f.c, id, "exited")
	tenantPanicRetired(t, f, owner, id)
	if raw.closeCalls.Load() != 3 || p.waits.Load() != 1 || p.closes.Load() != 1 {
		t.Fatalf("cleanup ownership: host closes=%d waits=%d process closes=%d", raw.closeCalls.Load(), p.waits.Load(), p.closes.Load())
	}
	raw.handlerMu.Lock()
	unregistered := raw.handler == nil
	raw.handlerMu.Unlock()
	if !unregistered {
		t.Fatal("successful host cleanup retained the panic callback")
	}
	tenantPanicSafeLog(t, f, log, "callbackPanic")
	if bytes.Count([]byte(log.text()), []byte("tenant adapter panic quarantined\n")) != 1 {
		t.Fatal("recursive cleanup panic logged or quarantined more than once")
	}
	// Restore attachments after disconnect and prove ongoing work still advances.
	for _, child := range []string{sibling, core} {
		if _, err := f.c.Attach(ctx, child, 0); err != nil {
			t.Fatal(err)
		}
	}
	coreEvents = collect(t, f.c)
	progress("after-real-ack-and-retirement")
}

func TestTenantPanicCooldownSurvivesEvictionAndInflightFactories(t *testing.T) {
	raw, log := newTenantPanicStarter("callback"), &tenantPanicLog{}
	entered, release := make(chan struct{}, 2), make(chan struct{})
	var calls atomic.Int32
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	discarded := []*tenantPanicStarter{newTenantPanicStarter(""), newTenantPanicStarter("")}
	replacement := newTenantPanicStarter("")
	f := newTenantTestFixture(t, func(o *Options) {
		ordinary := o.ShardAdapters
		o.ShardDiagnostics = log
		o.ShardAdapters = func(adapter, dir string, diagnostics io.Writer) (ShardStarter, error) {
			if adapter != "agy" {
				return ordinary(adapter, dir, diagnostics)
			}
			switch n := calls.Add(1); n {
			case 1:
				return raw, nil
			case 2, 3:
				entered <- struct{}{}
				<-release
				return discarded[n-2], nil
			default:
				return replacement, nil
			}
		}
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	key := ShardKey{Harness: "agy", Slot: "same-key", Profile: "profile", CredGen: 7}
	id := f.launch(t, 1, key)
	owner := tenantTestOwner(t, f.s, id)
	tenantTestSpawn(t, f.c, id)
	// Fill the original instance through real reservations so concurrent callers
	// enter overflow factories rather than sharing its remaining capacity.
	for n := uint64(2); n <= 8; n++ {
		f.launch(t, n, key)
	}
	var launchErrors [2]error
	done := []chan struct{}{make(chan struct{}), make(chan struct{})}
	for i := range done {
		go func(i int) {
			_, launchErrors[i] = f.c.ShardLaunch(ctx, tenantTestLaunch(uint64(9+i), key))
			close(done[i])
		}(i)
	}
	t.Cleanup(func() {
		unblock()
		for _, joined := range done {
			wstestutil.WaitSignal(t, "in-flight factory client joined", joined)
		}
	})
	wstestutil.WaitSignal(t, "first same-key factory entered", entered)
	wstestutil.WaitSignal(t, "second same-key factory entered", entered)
	raw.callbackPanic(t)
	wstestutil.WaitSignal(t, "quarantined host joined", raw.hostJoined)
	tenantTestStatus(t, f.c, id, "exited")
	if row := tenantPanicInventory(t, f.c, id); row.State != "quarantined" || len(row.Children) != 1 {
		t.Fatalf("quarantine failed to invalidate only unspawned reservations: %+v", row)
	}
	_, err := f.c.ShardLaunch(ctx, tenantTestLaunch(20, key))
	assertWireErrorCode(t, err, "quarantined", true)
	// Real registry churn evicts the victim's sharing bucket while its unacked
	// exit and both blocked construction pins remain owned by Core.
	for i := 0; i < maxShardBuckets; i++ {
		f.launch(t, uint64(100+i), ShardKey{Harness: "codex", Slot: fmt.Sprintf("evict-%d", i)})
	}
	f.s.mu.Lock()
	evicted := f.s.tenantBuckets[tenantBucketKey{boot: tenantTestBoot, key: key}] == nil
	f.s.mu.Unlock()
	if !evicted {
		t.Fatal("fixture did not evict the quarantined tenant's sharing bucket")
	}
	tenantPanicRetired(t, f, owner, id)
	// Neither tenant retirement nor bucket eviction may erase the 30s key fence.
	f.clock.Advance(30*time.Second - time.Nanosecond)
	before := tenantTestLaunch(1000, key)
	before.CandidateInstanceID = tenantTestID("eeeeffff00001111", 1)
	_, err = f.c.ShardLaunch(ctx, before)
	assertWireErrorCode(t, err, "quarantined", true)
	if calls.Load() != 3 {
		t.Fatalf("cooldown invoked a new factory: calls=%d", calls.Load())
	}
	f.clock.Advance(time.Nanosecond)
	// Factories that began before quarantine remain fenced even after expiry.
	unblock()
	for i, joined := range done {
		wstestutil.WaitSignal(t, "pre-quarantine factory refused after cooldown", joined)
		assertWireErrorCode(t, launchErrors[i], "draining", true)
		wstestutil.WaitSignal(t, "discarded factory host joined", discarded[i].hostJoined)
	}
	newID := f.launch(t, 2000, key)
	if tenantTestPrefix(newID) == tenantTestPrefix(id) || calls.Load() != 4 {
		t.Fatalf("re-admission reused quarantined identity: old=%s new=%s factories=%d", id, newID, calls.Load())
	}
	tenantTestSpawn(t, f.c, newID)
	if row := tenantPanicInventory(t, f.c, newID); row.State != "accepting" || row.Children[0].State != "running" {
		t.Fatalf("fresh tenant did not admit work at exactly 30s: %+v", row)
	}
	_, err = f.c.ShardLaunch(ctx, tenantTestLaunch(9, key))
	assertWireErrorCode(t, err, "id_conflict", true)
	// Finish through the real process before ordinary fixture teardown consumes it.
	replacement.process(t).finishWith(ExitStatus{Code: 0})
	tenantTestStatus(t, f.c, newID, "exited")
	tenantPanicSafeLog(t, f, log, "callbackPanic")
}
