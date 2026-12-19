package wsholdergo

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantReaderShutdownFencesReservedSpawnBeforeDispatch(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	owner := tenantTestOwner(t, f.s, id)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	p := tenantConnectionPipe(t, f.s, func(r request) {
		if r.Op == "shutdown" {
			close(entered)
			<-release
		}
	})
	t.Cleanup(unblock) // Release dispatch before the connection cleanup joins it.

	zero := int64(0)
	p.write(t, request{Op: "shutdown", RequestID: 1, ShutdownOptions: ShutdownOptions{GraceMS: &zero}})
	wstestutil.WaitSignal(t, "valid shutdown held before dispatch", entered)
	spec := fakeSpec(t, id)
	spec.Kind = "worker"
	p.write(t, request{Op: "spawn", RequestID: 2, Spec: &spec})
	rep := p.reply(t, 2, false)
	assertWireErrorCode(t, rep.Error, "draining", true)
	starter := f.factory.at(0)
	starter.mu.Lock()
	starts := len(starter.specs)
	starter.mu.Unlock()
	f.s.mu.Lock()
	fenced := f.s.shutdownFence && owner.shutdownFence && owner.state == "draining"
	reserved := owner.children[id].state == "reserved"
	running := f.s.shutdownRunning
	f.s.mu.Unlock()
	if starts != 0 || !fenced || !reserved || running {
		t.Fatalf("starts=%d fenced=%v reserved=%v shutdown dispatched=%v", starts, fenced, reserved, running)
	}

	unblock()
	rep = p.reply(t, 1, true)
	var result ShutdownResult
	if err := json.Unmarshal(rep.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ShuttingDown || len(result.Remaining) != 1 || result.Remaining[0].ChildID != id {
		t.Fatalf("shutdown lost retained reservation: %+v", result)
	}
	f.clock.Advance(20 * time.Second)
	wstestutil.WaitSignal(t, "shutdown tenant reservation expired and host cleaned", owner.Done())
	wstestutil.WaitSignal(t, "Core retired after descendant cleanup", f.s.Done())
	wstestutil.WaitSignal(t, "shutdown connection joined", p.c.done)
	tenantConnectionIdle(t, p.c)
	if starter.closeCalls.Load() != 1 {
		t.Fatalf("adapter cleanup calls=%d", starter.closeCalls.Load())
	}
}

func TestTenantReaderInvalidShutdownDoesNotFenceSpawn(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	owner := tenantTestOwner(t, f.s, id)
	var dispatched atomic.Int32
	p := tenantConnectionPipe(t, f.s, func(r request) {
		if r.Op == "shutdown" {
			dispatched.Add(1)
		}
	})
	invalid := int64(-1)
	p.write(t, request{Op: "shutdown", RequestID: 1, ShutdownOptions: ShutdownOptions{GraceMS: &invalid}})
	rep := p.reply(t, 1, false)
	if rep.Error == nil || !rep.Error.PreAdmission || rep.Error.Uncertain {
		t.Fatalf("invalid shutdown reply=%+v", rep)
	}
	spec := fakeSpec(t, id)
	spec.Kind = "worker"
	p.write(t, request{Op: "spawn", RequestID: 2, Spec: &spec})
	p.reply(t, 2, true)
	f.s.mu.Lock()
	fenced := f.s.shutdownFence || owner.shutdownFence
	state := owner.state
	holds := f.s.closeHolds
	f.s.mu.Unlock()
	if fenced || state != "accepting" || holds != 0 || dispatched.Load() != 0 {
		t.Fatalf("invalid shutdown changed admission: fence=%v state=%s holds=%d dispatch=%d", fenced, state, holds, dispatched.Load())
	}
	starter := f.factory.at(0)
	starter.mu.Lock()
	starts := len(starter.specs)
	starter.mu.Unlock()
	if starts != 1 {
		t.Fatalf("adapter starts=%d", starts)
	}
}
