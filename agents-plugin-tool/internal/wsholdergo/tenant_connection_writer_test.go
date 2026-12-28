package wsholdergo

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantConnectionSubscriptionsReleaseOnDetachAndExpiry(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	tenantTestSpawn(t, f.c, id)
	owner := tenantTestOwner(t, f.s, id)
	a, b := tenantConnectionPipe(t, f.s, nil), tenantConnectionPipe(t, f.s, nil)
	a.write(t, request{Op: "attach", RequestID: 1, ChildID: id})
	a.reply(t, 1, true)
	tenantConnectionEvent(t, a, "replay_done", id)
	wstestutil.Wait(t, "first subscription pins membership", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		member := a.c.tenantConnections[owner.tenantConnections]
		return member != nil && member.calls == 0 && member.subscriptions == 1 && len(member.subscriptionSet) == 1,
			fmt.Sprintf("member=%+v", member)
	})
	b.write(t, request{Op: "attach", RequestID: 1, ChildID: id})
	b.reply(t, 1, true)
	tenantConnectionEvent(t, a, "detached", id)
	tenantConnectionEvent(t, b, "replay_done", id)
	tenantConnectionIdle(t, a.c)
	wstestutil.Wait(t, "replacement releases all old membership charges", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		member := b.c.tenantConnections[owner.tenantConnections]
		return len(owner.tenantConnections.connections) == 1 && member != nil && member.subscriptions == 1,
			fmt.Sprintf("members=%d member=%+v", len(owner.tenantConnections.connections), member)
	})

	f.factory.at(0).processAt(0).finish()
	tenantConnectionEvent(t, b, "exit", id)
	tenantTestStatus(t, f.c, id, "exited")
	// No artificial hold or synthetic Ack: ordinary result expiry must drop
	// the last subscription and all tenant-owned references itself.
	f.clock.Advance(DefaultUnconsumedGrace)
	wstestutil.WaitSignal(t, "unconsumed tenant expired", owner.Done())
	tenantConnectionIdle(t, b.c)
	// The client can read a reply before the writer releases its charge.
	wstestutil.Wait(t, "expiry releases subscription and quota ownership", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		children, members := len(owner.children), len(owner.tenantConnections.connections)
		pending, subs, order := owner.tenantConnections.pending, len(b.c.subs), len(b.c.order)
		return children == 0 && members == 0 && pending == 0 && subs == 0 && order == 0,
			fmt.Sprintf("children=%d members=%d pending=%d subs=%d order=%d", children, members, pending, subs, order)
	})
	b.write(t, request{Op: "list", RequestID: 2})
	b.reply(t, 2, true)
}

func tenantConnectionEvent(t *testing.T, p *readerFixture, op, id string) Event {
	t.Helper()
	for {
		var event Event
		if err := readFrame(p.reader, &event); err != nil {
			t.Fatal(err)
		}
		if event.Op == op {
			if event.ChildID != id {
				t.Fatalf("event belongs to %q, want %q", event.ChildID, id)
			}
			return event
		}
	}
}

func TestTenantConnectionWriterFairnessControlsAndOutput(t *testing.T) {
	f := newTenantTestFixture(t)
	target := f.launch(t, 1, ShardKey{Harness: "agy"})
	sibling := f.launch(t, 2, ShardKey{Harness: "codex"})
	tenantTestSpawn(t, f.c, target)
	tenantTestSpawn(t, f.c, sibling)
	owner, other := tenantTestOwner(t, f.s, target), tenantTestOwner(t, f.s, sibling)
	for i, id := range []string{target, sibling} {
		if _, err := f.factory.at(i).processAt(0).outWriter.Write([]byte(id + "\n")); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "writer fairness output retained", func() (bool, string) {
			st, err := f.c.Status(testContext(t), id)
			return err == nil && st.Totals.Stdout == uint64(len(id)+1), fmt.Sprint(st.Totals)
		})
	}
	p := tenantConnectionPipe(t, f.s, nil)
	// Publish both ready subscriptions and all three control queues atomically.
	// The writer can observe no partially prepared fairness scenario.
	f.s.mu.Lock()
	for _, s := range []*Service{owner, other} {
		var id string
		if s == owner {
			id = target
		} else {
			id = sibling
		}
		sub := s.attachLocked(p.c, s.children[id], 1)
		sub.ready, sub.replayDone = true, true
	}
	for n := uint64(1); n <= 20; n++ {
		if err := tenantConnectionAdmit(p.c, request{Op: "status", RequestID: n, ChildID: target}, 100); err != nil {
			t.Error(err)
		}
		p.c.enqueueReplyLocked(n, "target", nil, nil)
		p.c.requestDoneLocked(n)
	}
	if err := tenantConnectionAdmit(p.c, request{Op: "status", RequestID: 100, ChildID: sibling}, 100); err != nil {
		t.Error(err)
	}
	p.c.enqueueReplyLocked(100, "sibling", nil, nil)
	p.c.requestDoneLocked(100)
	p.c.inflight[999] = true
	p.c.enqueueReplyLocked(999, "Core", nil, nil)
	p.c.requestDoneLocked(999)
	f.s.mu.Unlock()

	seen := make(map[uint64]bool)
	outputAt := make(map[string]int)
	for index := 1; index <= 24; index++ {
		var frame struct {
			RequestID uint64 `json:"request_id"`
			OK        bool   `json:"ok"`
			Op        string `json:"op"`
			ChildID   string `json:"child_id"`
			Data      []byte `json:"data"`
		}
		if err := readFrame(p.reader, &frame); err != nil {
			t.Fatal(err)
		}
		if frame.RequestID != 0 {
			if !frame.OK || seen[frame.RequestID] {
				t.Fatalf("duplicate/failed control frame %+v", frame)
			}
			seen[frame.RequestID] = true
			// The first control round includes Core and both tenants.
			if index == 3 && (!seen[999] || !seen[100] || !seen[1]) {
				t.Fatalf("control queues starved: %v", seen)
			}
		} else {
			if frame.Op != "output" || (frame.ChildID != target && frame.ChildID != sibling) ||
				!bytes.Equal(frame.Data, []byte(frame.ChildID+"\n")) || outputAt[frame.ChildID] != 0 {
				t.Fatalf("wrong output ownership or payload: %+v", frame)
			}
			outputAt[frame.ChildID] = index
		}
	}
	if len(seen) != 22 || len(outputAt) != 2 || outputAt[target] > 9 || outputAt[sibling] > 18 {
		t.Fatalf("controls=%d output positions=%v", len(seen), outputAt)
	}
	wstestutil.Wait(t, "writer released controls but retained only subscriptions", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return len(p.c.inflight) == 0 && len(p.c.tenantCalls) == 0 && p.c.inputBytes == 0 &&
				p.c.controlBytes == 0 && p.c.writingBytes == 0 && p.c.tenantControlCount == 0,
			fmt.Sprintf("inflight=%d controls=%d writing=%d", len(p.c.inflight), p.c.tenantControlCount, p.c.writingBytes)
	})
	p.wire.Close()
	wstestutil.WaitSignal(t, "writer subscription cleanup", p.c.done)
	tenantConnectionIdle(t, p.c)
}
