package wsholdergo

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantCoreAndVirtualChildOperations(t *testing.T) {
	f := newTenantTestFixture(t)
	ctx := testContext(t)
	log := collect(t, f.c)
	if f.c.Endpoint().ProtocolVersion != 1 || !f.c.Supports(FeatureMultiTenantShards) {
		t.Fatal("Core did not advertise v1 tenants")
	}
	coreID, err := f.c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tenantID := f.launch(t, 1, ShardKey{Harness: "agy"})
	coreStatus := tenantTestSpawn(t, f.c, coreID)
	virtualStatus := tenantTestSpawn(t, f.c, tenantID)
	if coreStatus.PID != virtualStatus.PID {
		t.Fatalf("physical owner differs: Core=%+v virtual=%+v", coreStatus, virtualStatus)
	}
	owner := tenantTestOwner(t, f.s, tenantID)
	if owner.Endpoint().Address != "" || owner.mu != f.s.mu || owner.opts.Hooks.Ready != nil || owner.opts.Hooks.Cleanup != nil {
		t.Fatal("tenant inherited physical endpoint/lifecycle hooks")
	}
	wantLimits := Limits{LiveEntries: 8, LifetimeEntries: 64, MetadataBytes: 4 << 20, OutputBytes: 16 << 20, StdinBytes: 1 << 20, ChildStdinBytes: 256 << 10, ExecStdinBytes: 512 << 10, NonExecStdinBytes: 512 << 10, ConnectionBytes: 1 << 20, PendingCalls: 32, Connections: 16}
	// Normalization adds default fields; compare the explicitly promised fields.
	normalized, err := wantLimits.normalized()
	if err != nil || !reflect.DeepEqual(owner.opts.Limits, normalized) {
		t.Fatalf("tenant limits=%+v want=%+v err=%v", owner.opts.Limits, normalized, err)
	}
	if owner.opts.IdleGrace != DefaultIdleGrace || owner.opts.UnconsumedGrace != DefaultUnconsumedGrace {
		t.Fatal("tenant retention grace changed")
	}
	if f.s.opts.Limits.LiveEntries == owner.opts.Limits.LiveEntries {
		t.Fatal("Core inherited tenant live limit")
	}

	coreProc := f.s.opts.Starter.(*fakeShardStarter).processAt(0)
	virtualProc := f.factory.at(0).processAt(0)
	for i, item := range []struct {
		id string
		p  *fakeShardProcess
	}{{coreID, coreProc}, {tenantID, virtualProc}} {
		payload := []byte(fmt.Sprintf("child-%d\n", i))
		if _, err := item.p.outWriter.Write(payload); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "output retained", func() (bool, string) {
			st, err := f.c.Status(ctx, item.id)
			return err == nil && st.Totals.Stdout == uint64(len(payload)), fmt.Sprintf("%+v %v", st, err)
		})
		fence, err := f.c.Attach(ctx, item.id, 1)
		if err != nil {
			t.Fatal(err)
		}
		if fence.Status.ChildID != item.id || fence.AttachmentEpoch < 2 {
			t.Fatalf("attach fence=%+v", fence)
		}
		// Finish the attach replay before clearing its events; the replay below
		// must independently deliver non-empty output for this exact owner.
		tenantReplayEvents(t, log, item.id, fence.AttachmentEpoch, fence.NextSeq, payload)
		log.mu.Lock()
		log.events[item.id] = nil
		log.mu.Unlock()
		replayed, err := f.c.Replay(ctx, item.id, fence.AttachmentEpoch, 1)
		if err != nil {
			t.Fatal(err)
		}
		if replayed.Status.ChildID != item.id || replayed.AttachmentEpoch != fence.AttachmentEpoch {
			t.Fatalf("replay ownership=%+v", replayed)
		}
		tenantReplayEvents(t, log, item.id, replayed.AttachmentEpoch, replayed.NextSeq, payload)
		if n, err := f.c.Stdin(ctx, item.id, fence.AttachmentEpoch, []byte("input"), true); err != nil || n != 5 {
			t.Fatalf("input=%d %v", n, err)
		}
		wstestutil.Wait(t, "input delivered to selected process", func() (bool, string) {
			item.p.in.mu.Lock()
			defer item.p.in.mu.Unlock()
			return bytes.Equal(item.p.in.data, []byte("input")) && item.p.in.closed, fmt.Sprintf("data=%q closed=%v", item.p.in.data, item.p.in.closed)
		})
		if err := f.c.Stop(ctx, item.id, fence.AttachmentEpoch); err != nil {
			t.Fatal(err)
		}
		st := tenantTestStatus(t, f.c, item.id, "exited")
		if st.Acked || st.Exit == nil || st.Totals.Stdout != uint64(len(payload)) {
			t.Fatalf("unacked result missing: %+v", st)
		}
		if err := f.c.Ack(ctx, item.id); err != nil {
			t.Fatal(err)
		}
		st, err = f.c.Status(ctx, item.id)
		if err != nil || !st.Acked {
			t.Fatalf("Ack=%+v %v", st, err)
		}
	}
	list, err := f.c.List(ctx, ListOptions{})
	if err != nil || len(list.Children) != 2 || list.State != "accepting" {
		t.Fatalf("Core inventory=%+v %v", list, err)
	}
	inv, err := f.c.ShardInventory(ctx, ShardInventoryOptions{})
	if err != nil || len(inv.Tenants) != 1 || len(inv.Tenants[0].Children) != 1 || inv.Tenants[0].Children[0].ChildID != tenantID {
		t.Fatalf("membership=%+v %v", inv, err)
	}
	f.factory.at(0).mu.Lock()
	spec := f.factory.at(0).specs[0]
	f.factory.at(0).mu.Unlock()
	if string(spec.Session) != `{"fixture":true}` || spec.Cwd == f.s.opts.ShardNeutralDir {
		t.Fatalf("per-session spec=%+v", spec)
	}
}

func TestTenantFactoryMappingAndNeutralDirectory(t *testing.T) {
	f := newTenantTestFixture(t)
	for i, harness := range []string{"agy", "codex", "pi-rpc"} {
		f.launch(t, uint64(i+1), ShardKey{Harness: harness})
	}
	f.factory.mu.Lock()
	defer f.factory.mu.Unlock()
	if !reflect.DeepEqual(f.factory.names, []string{"agy", "codex", ShardAdapterFramed}) {
		t.Fatalf("adapter names=%v", f.factory.names)
	}
	for i, dir := range f.factory.dirs {
		if dir != f.s.opts.ShardNeutralDir || f.factory.writers[i] != f.s.opts.ShardDiagnostics {
			t.Fatalf("factory context[%d]=%q", i, dir)
		}
	}
}

func tenantReplayEvents(t *testing.T, log *eventLog, id string, epoch, next uint64, expected []byte) {
	t.Helper()
	var events []Event
	wstestutil.Wait(t, "replay_done for selected child and epoch", func() (bool, string) {
		events = log.snapshot(id)
		for _, e := range events {
			if e.Op == "replay_done" && e.AttachmentEpoch == epoch && e.FromSeq == next && e.ToSeq == next {
				return true, fmt.Sprint(events)
			}
		}
		return false, fmt.Sprint(events)
	})
	var output []byte
	for _, e := range events {
		if e.AttachmentEpoch != epoch {
			continue
		}
		if e.ChildID != id {
			t.Fatalf("foreign replay child: %+v", e)
		}
		if e.Op == "replay_done" {
			break
		}
		if e.Op == "output" {
			output = append(output, e.Data...)
		}
	}
	if len(expected) == 0 || !bytes.Equal(output, expected) {
		t.Fatalf("child %s replay=%q want=%q", id, output, expected)
	}
}
