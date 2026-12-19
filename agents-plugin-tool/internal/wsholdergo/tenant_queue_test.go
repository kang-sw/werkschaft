package wsholdergo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantQueuePendingFactoriesSurviveDisconnectAndReconnect(t *testing.T) {
	entered, release := make(chan struct{}, 32), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := newTenantTestFixture(t, func(o *Options) {
		build := o.ShardAdapters
		o.ShardAdapters = func(name, dir string, diagnostics io.Writer) (ShardStarter, error) {
			if name != "agy" {
				return build(name, dir, diagnostics)
			}
			entered <- struct{}{}
			<-release
			return nil, errors.New("factory fixture released")
		}
	})
	a, b := tenantConnectionPipe(t, f.s, nil), tenantConnectionPipe(t, f.s, nil)
	t.Cleanup(unblock) // Release factory workers before either connection joins.
	for i, p := range []*readerFixture{a, b} {
		for n := uint64(1); n <= 16; n++ {
			o := tenantTestLaunch(uint64(i)*16+n, ShardKey{Harness: "agy"})
			p.write(t, request{Op: "shard_launch", RequestID: n, ShardLaunch: &o})
		}
	}
	for i := 0; i < 32; i++ {
		wstestutil.WaitSignal(t, "factory entered outside lifecycle lock", entered)
	}
	a.wire.Close()
	wstestutil.WaitSignal(t, "first client disconnected", a.c.stop)
	reconnected := tenantConnectionPipe(t, f.s, nil)
	t.Cleanup(unblock)
	o := tenantTestLaunch(33, ShardKey{Harness: "agy"})
	reconnected.write(t, request{Op: "shard_launch", RequestID: 1, ShardLaunch: &o})
	code(t, reconnected.reply(t, 1, false).Error, "capacity")
	f.s.mu.Lock()
	for _, d := range f.s.tenantLaunchConnections {
		if d.pending != 32 || len(d.connections) != 2 {
			t.Errorf("disconnect discarded in-progress factories: pending=%d members=%d", d.pending, len(d.connections))
		}
	}
	if len(f.s.tenantLaunchConnections) != 1 || f.s.tenantBuilding.Len() != 32 {
		t.Errorf("launch domains=%d building=%d", len(f.s.tenantLaunchConnections), f.s.tenantBuilding.Len())
	}
	f.s.mu.Unlock()

	// Real sibling, Core, and PTY child I/O must all advance while the first
	// tenant has filled its adapter construction/pending-call quota.
	sibling := f.launch(t, 100, ShardKey{Harness: "codex"})
	siblingStatus := tenantTestSpawn(t, f.c, sibling)
	core, err := f.c.Reserve(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	coreStatus := tenantTestSpawn(t, f.c, core)
	tenantQueueProgress(t, f.c, siblingStatus, f.factory.at(0).processAt(0).fakeProcess)
	tenantQueueProgress(t, f.c, coreStatus, f.s.opts.Starter.(*fakeShardStarter).processAt(0).fakeProcess)
	reconnected.write(t, request{Op: "status", RequestID: 2, ChildID: sibling})
	reconnected.reply(t, 2, true)
	tenantQueuePTYProgress(t)

	unblock()
	wstestutil.WaitSignal(t, "disconnected factories joined", a.c.done)
	for n := 0; n < 16; n++ {
		var rep reply
		if err := readFrame(b.reader, &rep); err != nil {
			t.Fatal(err)
		}
		if rep.RequestID < 1 || rep.RequestID > 16 || rep.OK {
			t.Fatalf("factory reply=%+v", rep)
		}
		code(t, rep.Error, "adapter")
	}
	tenantConnectionIdle(t, a.c)
	tenantConnectionIdle(t, b.c)
	wstestutil.Wait(t, "factory domains and construction pins released", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return len(f.s.tenantLaunchConnections) == 0 && f.s.tenantBuilding.Len() == 0 && f.s.tenantPins == 1,
			fmt.Sprintf("domains=%d building=%d pins=%d", len(f.s.tenantLaunchConnections), f.s.tenantBuilding.Len(), f.s.tenantPins)
	})
	// The rejected candidate never ran a factory or spent its ID.
	reconnected.write(t, request{Op: "shard_launch", RequestID: 3, ShardLaunch: &o})
	code(t, reconnected.reply(t, 3, false).Error, "adapter")
	tenantTestStatus(t, f.c, sibling, "running")
	tenantTestStatus(t, f.c, core, "running")
}

func tenantQueueProgress(t *testing.T, c *Client, st Status, p *fakeProcess) {
	t.Helper()
	payload := []byte("progress:" + st.ChildID + "\n")
	if _, err := c.Stdin(testContext(t), st.ChildID, st.AttachmentEpoch, payload, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.outWriter.Write(payload); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "independent child input and output", func() (bool, string) {
		p.in.mu.Lock()
		input := bytes.Contains(p.in.data, payload)
		p.in.mu.Unlock()
		current, err := c.Status(testContext(t), st.ChildID)
		return input && err == nil && current.Totals.Stdout >= uint64(len(payload)) && current.State == "running",
			fmt.Sprintf("input=%v status=%+v err=%v", input, current, err)
	})
}

func tenantQueuePTYProgress(t *testing.T) {
	t.Helper()
	p := newProcess()
	s := testService(t, Options{Endpoint: ptyEndpoint(), Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	c := testClient(t, s)
	id, err := c.Reserve(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	spec := fakeSpec(t, id)
	spec.Kind, spec.Mode, spec.Rows, spec.Cols = "terminal", "pty", 24, 80
	st, err := c.Spawn(testContext(t), spec)
	if err != nil {
		t.Fatal(err)
	}
	tenantQueueProgress(t, c, st, p)
}

func TestTenantQueueDisconnectReleasesUndispatchedFIFO(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	sibling := f.launch(t, 2, ShardKey{Harness: "codex"})
	st := tenantTestSpawn(t, f.c, id)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	p := tenantConnectionPipe(t, f.s, func(r request) {
		if r.RequestID == 2 {
			close(entered)
			<-release
		}
		if r.RequestID == 3 || r.RequestID == 4 {
			t.Error("queued request dispatched after disconnect")
		}
	})
	t.Cleanup(unblock)
	p.write(t, request{Op: "attach", RequestID: 1, ChildID: id})
	rep := p.reply(t, 1, true)
	var fence Fence
	if err := json.Unmarshal(rep.Result, &fence); err != nil {
		t.Fatal(err)
	}
	p.write(t, request{Op: "stdin", RequestID: 2, ChildID: id, AttachmentEpoch: fence.AttachmentEpoch, Data: []byte("head")})
	wstestutil.WaitSignal(t, "FIFO head before dispatch", entered)
	p.write(t, request{Op: "stdin", RequestID: 3, ChildID: id, AttachmentEpoch: fence.AttachmentEpoch, Data: []byte("tail")})
	p.write(t, request{Op: "replay", RequestID: 4, ChildID: id, AttachmentEpoch: fence.AttachmentEpoch, FromSeq: 1})
	p.write(t, request{Op: "status", RequestID: 5, ChildID: sibling})
	p.reply(t, 5, true) // Reader barrier after both queued requests.
	f.s.mu.Lock()
	if len(p.c.inputQueues[id]) != 3 || tenantTestPendingLocked(f.s, id) != 3 {
		t.Errorf("queue=%d pending=%d", len(p.c.inputQueues[id]), tenantTestPendingLocked(f.s, id))
	}
	f.s.mu.Unlock()
	p.wire.Close()
	wstestutil.WaitSignal(t, "transport detached while head blocked", p.c.stop)
	unblock()
	wstestutil.WaitSignal(t, "FIFO worker joined", p.c.done)
	tenantConnectionIdle(t, p.c)
	f.s.mu.Lock()
	if len(p.c.inputQueues) != 0 || len(p.c.slots) != 0 || tenantTestPendingLocked(f.s, id) != 0 {
		t.Error("disconnect leaked FIFO quota")
	}
	f.s.mu.Unlock()
	// The disconnected head must not deliver stale input to the old attachment.
	process := f.factory.at(0).processAt(0)
	process.in.mu.Lock()
	got := string(process.in.data)
	process.in.mu.Unlock()
	if got != "" || st.State != "running" {
		t.Fatalf("disconnected FIFO delivered %q", got)
	}
	tenantTestStatus(t, f.c, id, "running")
}
