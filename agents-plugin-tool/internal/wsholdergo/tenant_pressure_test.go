package wsholdergo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantPressureResumesOnSameAuthenticatedConnection(t *testing.T) {
	for _, physical := range []bool{false, true} {
		t.Run(fmt.Sprintf("physical-%v", physical), func(t *testing.T) {
			f := newTenantTestFixture(t, func(o *Options) {
				if physical {
					o.Limits.ConnectionBytes = 1 << 20
				}
			})
			launch := tenantTestLaunch(1, ShardKey{Harness: "agy"})
			launch.RingBytes = 1 << 20
			target, err := f.c.ShardLaunch(testContext(t), launch)
			if err != nil {
				t.Fatal(err)
			}
			sibling := f.launch(t, 2, ShardKey{Harness: "codex"})
			tenantTestSpawn(t, f.c, target)
			tenantTestSpawn(t, f.c, sibling)
			core, err := f.c.Reserve(testContext(t))
			if err != nil {
				t.Fatal(err)
			}
			tenantTestSpawn(t, f.c, core)
			owner := tenantTestOwner(t, f.s, target)
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			p := tenantConnectionPipe(t, f.s, func(r request) {
				if r.RequestID == 100 {
					close(entered)
					<-release
				}
			})
			t.Cleanup(unblock)
			p.write(t, request{Op: "attach", RequestID: 1, ChildID: target})
			attached := p.reply(t, 1, true)
			var fence Fence
			if err := json.Unmarshal(attached.Result, &fence); err != nil {
				t.Fatal(err)
			}
			tenantConnectionEvent(t, p, "replay_done", target)
			for i, id := range []string{sibling, core} {
				p.write(t, request{Op: "attach", RequestID: uint64(10 + i), ChildID: id})
				p.reply(t, uint64(10+i), true)
				tenantConnectionEvent(t, p, "replay_done", id)
			}
			// A real admitted request retains nearly the entire tenant byte budget
			// while its dispatch is causally blocked. No quota counter is fabricated.
			p.write(t, request{Op: "status", RequestID: 100, ChildID: target, Data: bytes.Repeat([]byte("i"), 500<<10)})
			wstestutil.WaitSignal(t, "large request entered dispatch", entered)
			payload := append(bytes.Repeat([]byte("o"), (32<<10)-1), '\n')
			if _, err := f.factory.at(0).processAt(0).outWriter.Write(payload); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "output waits for admitted request bytes", func() (bool, string) {
				f.s.mu.Lock()
				defer f.s.mu.Unlock()
				sub := owner.children[target].attachment
				return p.c.outputBlocked && sub != nil && sub.conn == p.c && sub.epoch == fence.AttachmentEpoch &&
						sub.cursor == 1 && owner.children[target].sentThrough == 0,
					fmt.Sprintf("blocked=%v sub=%+v", p.c.outputBlocked, sub)
			})
			// Both Core and another tenant deliver output through the pressured
			// wire even while the target's cursor cannot advance.
			for i, proc := range []*fakeShardProcess{f.factory.at(1).processAt(0), f.s.opts.Starter.(*fakeShardStarter).processAt(0)} {
				if _, err := proc.outWriter.Write([]byte("sibling progress\n")); err != nil {
					t.Fatal(err)
				}
				id := []string{sibling, core}[i]
				if event := tenantConnectionEvent(t, p, "output", id); string(event.Data) != "sibling progress\n" {
					t.Fatalf("sibling output=%+v", event)
				}
			}
			p.write(t, request{Op: "status", RequestID: 2, ChildID: sibling})
			p.reply(t, 2, true)
			p.write(t, request{Op: "list", RequestID: 3})
			p.reply(t, 3, true)
			unblock()
			p.reply(t, 100, true)
			output := tenantConnectionEvent(t, p, "output", target)
			if !bytes.Equal(output.Data, payload) || output.AttachmentEpoch != fence.AttachmentEpoch {
				t.Fatalf("resumed output=%+v", output)
			}
			f.factory.at(0).processAt(0).finish()
			exit := tenantConnectionEvent(t, p, "exit", target)
			if exit.AttachmentEpoch != fence.AttachmentEpoch {
				t.Fatal("exit changed ownership epoch")
			}
			// The exit remains unconsumed until the same authenticated owner Acks it.
			st := tenantTestStatus(t, f.c, target, "exited")
			if st.Acked {
				t.Fatal("delivery synthesized Ack")
			}
			p.write(t, request{Op: "ack", RequestID: 4, ChildID: target})
			p.reply(t, 4, true)
			p.write(t, request{Op: "status", RequestID: 5, ChildID: target})
			rep := p.reply(t, 5, true)
			if err := json.Unmarshal(rep.Result, &st); err != nil || !st.Acked {
				t.Fatalf("ack status=%+v err=%v", st, err)
			}
			wstestutil.Wait(t, "pressure accounting drained with subscription intact", func() (bool, string) {
				f.s.mu.Lock()
				defer f.s.mu.Unlock()
				sub := owner.children[target].attachment
				return !p.c.closed && sub != nil && sub.conn == p.c && sub.tenant.bytes == 0 &&
						p.c.inputBytes == 0 && p.c.controlBytes == 0 && p.c.writingBytes == 0 && len(p.c.tenantCalls) == 0,
					fmt.Sprintf("input=%d control=%d writing=%d", p.c.inputBytes, p.c.controlBytes, p.c.writingBytes)
			})
		})
	}
}

func TestTenantPressureRejectedRepliesKeepCommittedSubscription(t *testing.T) {
	for _, mode := range []string{"bytes", "controls", "encode"} {
		t.Run(mode, func(t *testing.T) {
			f := newTenantTestFixture(t)
			id := f.launch(t, 1, ShardKey{Harness: "agy"})
			tenantTestSpawn(t, f.c, id)
			owner := tenantTestOwner(t, f.s, id)
			p := tenantConnectionPipe(t, f.s, nil)
			p.write(t, request{Op: "attach", RequestID: 1, ChildID: id})
			p.reply(t, 1, true)
			tenantConnectionEvent(t, p, "replay_done", id)
			f.s.mu.Lock()
			err := tenantConnectionAdmit(p.c, request{Op: "status", RequestID: 100, ChildID: id}, 100)
			var value any = strings.Repeat("x", 200<<10)
			count := 0
			if mode == "controls" {
				value = "small"
				b, _ := encodeFrame(Event{Op: "barrier"})
				for count < f.s.opts.Limits.PendingCalls {
					p.c.enqueueOutboundLocked(outbound{data: b})
					count++
				}
			} else if mode == "encode" {
				value = tenantOversizeReply{}
			}
			if err == nil {
				p.c.enqueueReplyLocked(100, value, nil, nil)
			}
			p.c.requestDoneLocked(100)
			f.s.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < count; i++ {
				var e Event
				if err := readFrame(p.reader, &e); err != nil || e.Op != "barrier" {
					t.Fatalf("barrier=%+v err=%v", e, err)
				}
			}
			rep := p.reply(t, 100, false)
			if rep.Error == nil || !rep.Error.Uncertain || rep.Error.PreAdmission {
				t.Fatalf("reply=%+v", rep)
			}
			if _, err := f.factory.at(0).processAt(0).outWriter.Write([]byte("after pressure\n")); err != nil {
				t.Fatal(err)
			}
			output := tenantConnectionEvent(t, p, "output", id)
			if string(output.Data) != "after pressure\n" {
				t.Fatalf("output=%+v", output)
			}
			f.s.mu.Lock()
			sub := owner.children[id].attachment
			if sub == nil || sub.conn != p.c || sub.epoch != output.AttachmentEpoch {
				t.Error("committed subscription was removed")
			}
			f.s.mu.Unlock()
			f.factory.at(0).processAt(0).finish()
			tenantConnectionEvent(t, p, "exit", id)
			p.write(t, request{Op: "ack", RequestID: 101, ChildID: id})
			p.reply(t, 101, true)
		})
	}
}

func TestTenantPressurePreflightPreservesEveryDeliverySource(t *testing.T) {
	for _, mode := range []string{"payload_pid", "audit", "replay_done", "gap", "exit"} {
		t.Run(mode, func(t *testing.T) {
			f := newTenantTestFixture(t)
			id := f.launch(t, 1, ShardKey{Harness: "agy"})
			tenantTestSpawn(t, f.c, id)
			owner := tenantTestOwner(t, f.s, id)
			c := newServerConn(f.s, nil)
			f.s.mu.Lock()
			defer f.s.mu.Unlock()
			ch := owner.children[id]
			sub := owner.attachLocked(c, ch, 1)
			sub.ready = true
			switch mode {
			case "payload_pid":
				sub.payloadPIDPending = true
			case "audit":
				ch.audit = []Event{{Op: "audit", Data: []byte("audit")}}
				ch.auditBytes = auditCost(ch.audit[0])
			case "replay_done":
				sub.cursor = sub.fence
			case "gap":
				sub.cursor = 0
			case "exit":
				sub.replayDone = true
				ch.ring.terminal = &Event{Op: "exit", Seq: ch.ring.next}
				ch.ring.next++
			}
			before := *sub
			auditBytes, auditLen := ch.auditBytes, len(ch.audit)
			if err := tenantConnectionAdmit(c, request{Op: "status", ChildID: id, RequestID: 1}, 1<<20); err != nil {
				t.Fatal(err)
			}
			// The unchanged request charge is a causal barrier. Repeated scans must
			// neither mutate delivery state nor schedule themselves into a busy loop.
			for n := 0; n < 3; n++ {
				if _, ok := c.nextLocked(); ok {
					t.Fatal("selected output over the tenant budget")
				}
			}
			if *sub != before || ch.auditBytes != auditBytes || len(ch.audit) != auditLen || len(c.wake) != 0 {
				t.Fatal("pressure consumed pending delivery state or scheduled a spin")
			}
			c.requestDoneLocked(1)
			c.replyDoneLocked(1)
			if len(c.wake) != 1 {
				t.Fatal("charge release did not wake the writer")
			}
			v, ok := c.nextLocked()
			if !ok || v.value.(Event).Op != mode {
				t.Fatalf("resumed frame=%+v ok=%v", v, ok)
			}
			v.tenant.bytes -= v.cost
			owner.detachLocked(ch, "retired")
		})
	}
}

func TestTenantPressureReservationThroughEncodeWriteAndCallback(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	p := tenantConnectionPipe(t, f.s, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var member *tenantConnection
	var cost int
	probe := marshalProbe(func() ([]byte, error) {
		f.s.mu.Lock()
		if member.bytes != cost || p.c.writingBytes != cost {
			t.Error("encode lost its reservation")
		}
		f.s.mu.Unlock()
		return []byte(`"encoded"`), nil
	})
	f.s.mu.Lock()
	if err := tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 1}, 100); err != nil {
		f.s.mu.Unlock()
		t.Fatal(err)
	}
	member = p.c.tenantCalls[1].connection
	cost = retainedFrameBytes(replyValue{1, probe, nil})
	p.c.enqueueReplyLocked(1, probe, nil, func() {
		f.s.mu.Lock()
		if member.bytes != cost || p.c.writingBytes != cost {
			t.Error("callback lost its reservation")
		}
		f.s.mu.Unlock()
		close(entered)
		<-release
	})
	p.c.requestDoneLocked(1)
	f.s.mu.Unlock()
	wstestutil.Wait(t, "writer holds reserved bytes", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return p.c.writingBytes == cost && member.bytes == cost, fmt.Sprint(p.c.writingBytes)
	})
	p.reply(t, 1, true)
	wstestutil.WaitSignal(t, "callback entered outside lock", entered)
	f.s.mu.Lock()
	if member.bytes != cost || p.c.writingBytes != cost {
		t.Error("callback blocked without accounting")
	}
	f.s.mu.Unlock()
	unblock()
	tenantConnectionIdle(t, p.c)
}

func TestTenantPressureReplacementNotificationSurvivesFullBudget(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	tenantTestSpawn(t, f.c, id)
	owner := tenantTestOwner(t, f.s, id)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	old := tenantConnectionPipe(t, f.s, func(r request) {
		if r.RequestID == 100 {
			close(entered)
			<-release
		}
	})
	t.Cleanup(unblock)
	old.write(t, request{Op: "attach", RequestID: 1, ChildID: id})
	old.reply(t, 1, true)
	tenantConnectionEvent(t, old, "replay_done", id)
	old.write(t, request{Op: "status", RequestID: 100, ChildID: id, Data: bytes.Repeat([]byte("i"), 512<<10)})
	wstestutil.WaitSignal(t, "old owner fills tenant budget", entered)
	next := tenantConnectionPipe(t, f.s, nil)
	next.write(t, request{Op: "attach", RequestID: 1, ChildID: id})
	next.reply(t, 1, true)
	tenantConnectionEvent(t, next, "replay_done", id)
	wstestutil.Wait(t, "replaced ownership notification remains pending", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		sub := old.c.subs[id]
		return old.c.outputBlocked && sub != nil && sub.detached && sub.tenant.subscriptions == 1,
			fmt.Sprintf("pending=%+v", sub)
	})
	unblock()
	// The nearly full request may reject its reply; that uncertainty must not
	// suppress the independent, real detached notification.
	var gotReply, gotDetached bool
	for !gotReply || !gotDetached {
		var frame struct {
			RequestID uint64 `json:"request_id"`
			Op        string `json:"op"`
			ChildID   string `json:"child_id"`
		}
		if err := readFrame(old.reader, &frame); err != nil {
			t.Fatal(err)
		}
		gotReply = gotReply || frame.RequestID == 100
		gotDetached = gotDetached || frame.Op == "detached" && frame.ChildID == id
	}
	tenantConnectionIdle(t, old.c)
	f.s.mu.Lock()
	if sub := owner.children[id].attachment; sub == nil || sub.conn != next.c {
		t.Error("replacement ownership lost")
	}
	f.s.mu.Unlock()
}
