package wsholdergo

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"testing"
)

type payloadPIDProcess struct {
	*fakeProcess
	pids chan int
}

func (p *payloadPIDProcess) PayloadPIDs() <-chan int { return p.pids }
func TestPayloadPIDWire(t *testing.T) {
	for _, pid := range []int{0, 713} {
		for _, v := range []any{Status{PayloadPID: pid}, Event{Op: "payload_pid", PayloadPID: pid}} {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err = json.Unmarshal(b, &fields); err != nil {
				t.Fatal(err)
			}
			raw, ok := fields["payload_pid"]
			if ok != (pid > 0) || (ok && string(raw) != "713") {
				t.Fatalf("wire: %s", b)
			}
		}
	}
}
func TestPayloadPIDPendingWaitsForReplyActivation(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	c := newServerConn(s, nil)
	ch := &child{id: "payload", state: "running", payloadPID: 713, ring: outputRing{next: 1, limit: 1024}}
	s.mu.Lock()
	sub := s.attachLocked(c, ch, 1)
	sub.payloadPIDPending = true
	_, ok := c.nextLocked()
	pending := sub.payloadPIDPending
	s.mu.Unlock()
	if ok || !pending {
		t.Fatal("pending PID bypassed inactive subscription")
	}
	c.activate(sub)()
	s.mu.Lock()
	out, ok := c.nextLocked()
	s.mu.Unlock()
	if !ok {
		t.Fatal("activation lost PID")
	}
	ev, ok := out.value.(Event)
	if !ok || ev.Op != "payload_pid" || ev.PayloadPID != 713 {
		t.Fatalf("event: %+v", out.value)
	}
}
func TestPayloadPIDNotificationAndAttachReplayAfterExit(t *testing.T) {
	p := &payloadPIDProcess{fakeProcess: newProcess(), pids: make(chan int, 1)}
	defer close(p.pids)
	t.Cleanup(p.finish)
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	c := testClient(t, s)
	spec := reserveSpec(t, s)
	if _, err := c.Spawn(testContext(t), spec); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Attach(testContext(t), spec.ChildID, 1); err != nil {
		t.Fatal(err)
	}
	p.pids <- 713
	wstestutil.Wait(t, "live payload notification", func() (bool, string) {
		select {
		case ev := <-c.Events():
			return ev.Op == "payload_pid" && ev.PayloadPID == 713, fmt.Sprint(ev)
		default:
			return false, "awaiting PID"
		}
	})
	st, err := c.Status(testContext(t), spec.ChildID)
	if err != nil || st.State != "running" || st.PID != 42 || st.PayloadPID != 713 {
		t.Fatalf("running: %+v %v", st, err)
	}
	p.finish()
	waitState(t, s, spec.ChildID, "exited")
	fresh := testClient(t, s)
	f, err := fresh.Attach(testContext(t), spec.ChildID, 1)
	if err != nil || f.Status.PayloadPID != 713 {
		t.Fatalf("attach: %+v %v", f, err)
	}
	f, err = fresh.Replay(testContext(t), spec.ChildID, f.Status.AttachmentEpoch, 1)
	if err != nil || f.Status.PayloadPID != 713 {
		t.Fatalf("replay: %+v %v", f, err)
	}
	st, err = fresh.Status(testContext(t), spec.ChildID)
	if err != nil || st.State != "exited" || st.PID != 42 || st.PayloadPID != 713 {
		t.Fatalf("terminal: %+v %v", st, err)
	}
}
