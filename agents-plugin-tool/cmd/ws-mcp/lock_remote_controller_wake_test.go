package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wslock"
	"sync"
	"testing"
	"time"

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
	w.finish("canceled", wslock.OutcomeFail, 3, "")
	w.finish("canceled", wslock.OutcomeFail, 3, "")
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
	w := newLockWakesSender(lockControllerOptions{Payload: []string{"build", "all"}, Cwd: "workspace", Timeout: time.Second}, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
		<-ready
		return func(_ context.Context, b wsdashboard.LockWakeBody) { bodies = append(bodies, b) }
	})
	w.send("waiting")
	w.send("acquired")
	w.finish("released", wslock.OutcomeTimeout, 124, "")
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
	b := bodies[2]
	if b.Outcome != wslock.OutcomeTimeout || b.ExitCode == nil || *b.ExitCode != 124 || b.EnqueuedAt == 0 || b.StartedAt < b.EnqueuedAt || b.FinishedAt < b.StartedAt || b.TimeoutSec != 1 || b.Command != "build all" || b.Cwd != "workspace" {
		t.Fatalf("release wake=%+v", b)
	}
}

func TestLockWakeCancellationResult(t *testing.T) {
	var bodies []wsdashboard.LockWakeBody
	w := newLockWakesSender(lockControllerOptions{}, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
		return func(_ context.Context, b wsdashboard.LockWakeBody) { bodies = append(bodies, b) }
	})
	w.send("waiting")
	w.finish("canceled", wslock.OutcomeCancelled, 1, "interrupt")
	w.close()
	if len(bodies) != 2 {
		t.Fatalf("wakes=%+v", bodies)
	}
	b := bodies[1]
	if b.Outcome != wslock.OutcomeCancelled || b.ExitCode == nil || *b.ExitCode != 1 || b.Signal != "interrupt" || b.EnqueuedAt == 0 || b.StartedAt != 0 || b.FinishedAt < b.EnqueuedAt {
		t.Fatalf("canceled wake=%+v", b)
	}
}

func TestLockWakeReplayAndEndpointRecovery(t *testing.T) {
	ticks := make(chan time.Time)
	delivered := make(chan wsdashboard.LockWakeBody, 16)
	now := time.Unix(100, 0)
	calls, sends := 0, 0
	fail := false
	sender := cachedLockWakeSender(func() (wsdashboard.Endpoint, error) {
		calls++
		return wsdashboard.Endpoint{Token: fmt.Sprint(calls)}, nil
	}, func(_ context.Context, ep wsdashboard.Endpoint, b wsdashboard.LockWakeBody) error {
		sends++
		if fail {
			return fmt.Errorf("401 rotated token")
		}
		delivered <- b
		return nil
	}, func() time.Time { return now })
	// Direct deterministic delivery proves successful sends never rediscover and
	// failed sends back off before reading a replacement endpoint.
	b := wsdashboard.LockWakeBody{Event: "running", StartedAt: 99, Slots: []int{0}}
	sender(context.Background(), b)
	sender(context.Background(), b)
	<-delivered
	<-delivered
	if calls != 1 {
		t.Fatal(calls)
	}
	fail = true
	sender(context.Background(), b)
	sender(context.Background(), b)
	if calls != 1 || sends != 3 {
		t.Fatal(calls, sends)
	}
	now = now.Add(time.Second)
	fail = false
	sender(context.Background(), b)
	<-delivered
	if calls != 2 {
		t.Fatal(calls)
	}
	w := newLockWakesWithErrSender(lockControllerOptions{Remote: lockRemoteOptions{Profile: "build"}}, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) error { return sender }, func() (<-chan time.Time, func()) { return ticks, func() {} })
	defer w.close()
	w.remote("syncing", wslockremote.Control{State: "syncing", Slots: []int{0}})
	wstestutil.Wait(t, "syncing delivery", func() (bool, string) {
		select {
		case <-delivered:
			return true, ""
		default:
			return false, "pending"
		}
	})
	w.remote("running", wslockremote.Control{State: "running"})
	var first wsdashboard.LockWakeBody
	wstestutil.Wait(t, "running delivery", func() (bool, string) {
		select {
		case first = <-delivered:
			return true, ""
		default:
			return false, "pending"
		}
	})
	ticks <- now
	var replay wsdashboard.LockWakeBody
	wstestutil.Wait(t, "running replay", func() (bool, string) {
		select {
		case replay = <-delivered:
			return true, ""
		default:
			return false, "pending"
		}
	})
	if replay.Event != "running" || replay.StartedAt != first.StartedAt || len(replay.Slots) != 1 || replay.Slots[0] != 0 || calls != 2 {
		t.Fatalf("replay=%+v calls=%d", replay, calls)
	}
	w.remote("released", wslockremote.Control{State: "released"})
	wstestutil.WaitSignal(t, "terminal stops sender", w.done)
	w.remote("queued", wslockremote.Control{State: "queued"})
	w.close()
	if len(delivered) != 1 {
		t.Fatalf("terminal deliveries=%d", len(delivered))
	}
}

func TestLockWakeTerminalBypassesDiscoveryBackoff(t *testing.T) {
	for _, event := range []string{"released", "canceled"} {
		t.Run(event, func(t *testing.T) {
			now := time.Unix(100, 0)
			discoveries, deliveries := 0, 0
			var delivered wsdashboard.LockWakeBody
			sender := cachedLockWakeSender(func() (wsdashboard.Endpoint, error) {
				discoveries++
				return wsdashboard.Endpoint{Token: fmt.Sprint(discoveries)}, nil
			}, func(_ context.Context, ep wsdashboard.Endpoint, body wsdashboard.LockWakeBody) error {
				deliveries++
				if ep.Token == "1" {
					return fmt.Errorf("daemon restarting")
				}
				delivered = body
				return nil
			}, func() time.Time { return now })
			sender(context.Background(), wsdashboard.LockWakeBody{Event: "running"})
			// No clock advance: ordinary replay remains backed off, but the final
			// cleanup transition must rediscover and deliver before the pump exits.
			sender(context.Background(), wsdashboard.LockWakeBody{Event: "running"})
			if discoveries != 1 || deliveries != 1 {
				t.Fatal(discoveries, deliveries)
			}
			terminal := wsdashboard.LockWakeBody{Event: event, Remote: json.RawMessage(`{"cleanup_acknowledged":true}`)}
			sender(context.Background(), terminal)
			if discoveries != 2 || deliveries != 2 || delivered.Event != event || string(delivered.Remote) != string(terminal.Remote) {
				t.Fatalf("discoveries=%d deliveries=%d final=%+v", discoveries, deliveries, delivered)
			}
		})
	}
}

func TestLockRemoteWakeIdentityDirectionalJSON(t *testing.T) {
	type oldWake struct {
		Domain  string          `json:"domain"`
		Event   string          `json:"event"`
		Profile string          `json:"profile"`
		Remote  json.RawMessage `json:"remote"`
	}
	var wakes []wsdashboard.LockWakeBody
	w := newLockWakesSender(lockControllerOptions{Domain: "job", Remote: lockRemoteOptions{Profile: "build"}}, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
		return func(_ context.Context, b wsdashboard.LockWakeBody) { wakes = append(wakes, b) }
	})
	profile := wslockremote.Profile{Host: "builder", RemoteRoot: "/work"}
	w.bindProfile(profile)
	w.remote("released", wslockremote.Control{State: "released", QueueID: "queue", DeclaredLanes: map[string]wslockremote.DeclaredLane{"default": {Capacity: 6, BaseCapacity: 2}}})
	w.close()
	if len(wakes) != 1 || wakes[0].ProfileFingerprint != profile.IdentityFingerprint() {
		t.Fatalf("wakes=%+v", wakes)
	}
	body, err := json.Marshal(wakes[0])
	if err != nil {
		t.Fatal(err)
	}
	var old oldWake
	if err := json.Unmarshal(body, &old); err != nil || old.Domain != "job" || old.Event != "released" || old.Profile != "build" {
		t.Fatalf("old=%+v err=%v", old, err)
	}
	var remote struct {
		QueueID       string                               `json:"queue_id"`
		DeclaredLanes map[string]wslockremote.DeclaredLane `json:"declared_lanes"`
	}
	if err := json.Unmarshal(old.Remote, &remote); err != nil || remote.QueueID != "queue" || remote.DeclaredLanes["default"].Capacity != 6 {
		t.Fatalf("old remote=%+v err=%v", remote, err)
	}
	var current wsdashboard.LockWakeBody
	if err := json.Unmarshal([]byte("{\"domain\":\"old-job\",\"event\":\"running\",\"profile\":\"build\",\"remote\":{\"queue_id\":\"old-queue\",\"declared_lanes\":{\"default\":{\"capacity\":2}}}}"), &current); err != nil || current.ProfileFingerprint != "" || current.Domain != "old-job" || current.Event != "running" {
		t.Fatalf("legacy wake=%+v err=%v", current, err)
	}
}
