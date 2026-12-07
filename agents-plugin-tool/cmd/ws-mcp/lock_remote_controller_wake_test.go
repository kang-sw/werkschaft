package main

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockRemoteWakeCoalescesAndFinalWins(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var bodies []wsdashboard.LockWakeBody
	w := newLockWakesSender(lockControllerOptions{Remote: lockRemoteOptions{Profile: "build"}, Domain: "domain", Lane: "heavy"}, "",
		func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
			return func(ctx context.Context, b wsdashboard.LockWakeBody) {
				once.Do(func() {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
					}
				})
				bodies = append(bodies, b)
			}
		})
	defer w.close()
	w.remote("queued", wslockremote.Control{State: "queued", Position: 2, Holder: json.RawMessage(`{"pid":12}`), Lanes: json.RawMessage(`{"heavy":{"attempts":[]}}`)})
	wstestutil.WaitSignal(t, "wake sender entered", entered)
	for i := 0; i < 100; i++ {
		w.remote("queued", wslockremote.Control{State: "queued", Position: i + 1})
	}
	w.remote("running", wslockremote.Control{State: "running"})
	w.remote("released", wslockremote.Control{State: "released", Code: 17})
	w.remote("queued", wslockremote.Control{State: "queued", Position: 99})
	close(release)
	w.close()
	if len(bodies) != 2 || bodies[1].Event != "released" || bodies[1].Profile != "build" {
		t.Fatalf("wakes=%+v", bodies)
	}
	var remote map[string]json.RawMessage
	if err := json.Unmarshal(bodies[1].Remote, &remote); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"profile", "state", "position", "holder", "lanes", "code"} {
		if remote[k] == nil {
			t.Fatalf("missing %s: %s", k, bodies[1].Remote)
		}
	}
	if string(remote["state"]) != `"released"` || string(remote["code"]) != "17" || string(remote["holder"]) != `{"pid":12}` ||
		string(remote["lanes"]) != `{"heavy":{"attempts":[]}}` {
		t.Fatalf("remote=%s", bodies[1].Remote)
	}
}

func TestLockLocalWakesRetainThreeTransitions(t *testing.T) {
	ready := make(chan struct{})
	var bodies []wsdashboard.LockWakeBody
	w := newLockWakesSender(lockControllerOptions{}, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
		<-ready
		return func(_ context.Context, b wsdashboard.LockWakeBody) { bodies = append(bodies, b) }
	})
	w.send("waiting")
	w.send("acquired")
	w.send("released")
	close(ready)
	w.close()
	if len(bodies) != 3 {
		t.Fatalf("wakes=%+v", bodies)
	}
	for i, event := range []string{"waiting", "acquired", "released"} {
		if bodies[i].Event != event {
			t.Fatalf("wake=%+v", bodies[i])
		}
	}
}
