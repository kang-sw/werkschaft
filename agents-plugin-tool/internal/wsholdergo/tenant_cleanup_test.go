package wsholdergo

import (
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// An early-aborted test can leave cleanup facing a faulted zero-grace shutdown
// that returns before the owned child finishes exiting. Cleanup must join that
// eventual exit before Ack, or the unacknowledged result pins retention and
// Core forever on the injected clock.
func TestTenantCleanupJoinsFaultedShutdownChildExit(t *testing.T) {
	raw, log := newTenantPanicStarter("signal"), &tenantPanicLog{}
	raw.closeMode.Store(2)
	f := tenantPanicFixture(t, raw, log)
	t.Cleanup(func() {
		raw.closeMode.Store(0)
		f.clock.Advance(time.Second)
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	tenantTestSpawn(t, f.c, id)
	p := raw.process(t)
	wstestutil.WaitSignal(t, "tenant child waiter entered", p.waitEntered)
	tenant := tenantTestOwner(t, f.s, id)

	var result ShutdownResult
	var releaseErr error
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		result, releaseErr = tenantTestRelease(t, tenant, ctx)
	}()
	wstestutil.Wait(t, "faulted host cleanup retry armed", func() (bool, string) {
		return raw.closeCalls.Load() == 1 && tenantPanicTimerArmed(f.clock, time.Second), fmt.Sprint(raw.closeCalls.Load())
	})
	raw.closeMode.Store(0)
	f.clock.Advance(time.Second)
	wstestutil.WaitSignal(t, "faulted tenant cleanup joined", joined)
	if releaseErr != nil || len(result.Remaining) == 0 {
		t.Fatalf("faulted shutdown result=%+v err=%v", result, releaseErr)
	}
	wstestutil.WaitSignal(t, "injected signal panic reached", raw.fault.hit)
	wstestutil.WaitSignal(t, "real host cleanup joined", raw.hostJoined)
	if p.waits.Load() != 1 || p.closes.Load() != 1 {
		t.Fatalf("process release waits=%d closes=%d", p.waits.Load(), p.closes.Load())
	}
	wstestutil.Wait(t, "Core forgot retired tenant and released pin", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.tenants[tenantTestPrefix(id)] == nil && f.s.tenantPins == 0, fmt.Sprintf("tenants=%d pins=%d", len(f.s.tenants), f.s.tenantPins)
	})
	tenantPanicSafeLog(t, f, log, "(*tenantPanicFault).trip")
}
