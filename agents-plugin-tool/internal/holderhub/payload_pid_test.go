package holderhub

import (
	"context"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"testing"
)

func TestPayloadPIDStatusMergeAndTranslation(t *testing.T) {
	e := &entry{status: core.Status{State: "running", PID: 4321, PayloadPID: 713}}
	e.updateStatusLocked(core.Status{State: "running", PID: 4321})
	if e.status.PayloadPID != 713 || e.status.PID != 4321 {
		t.Fatalf("refresh: %+v", e.status)
	}
	e.updateStatusLocked(core.Status{State: "exited", PayloadPID: 714})
	e.updateStatusLocked(core.Status{State: "running", PID: 4321})
	if e.status.PayloadPID != 714 || e.status.State != "exited" || e.status.PID != 0 {
		t.Fatalf("terminal: %+v", e.status)
	}
	ev := translate(core.Event{Op: "payload_pid", PayloadPID: 713})
	if ev.Event != "payload_pid" || ev.PayloadPID != 713 {
		t.Fatalf("translation: %+v", ev)
	}
}

func TestPayloadPIDOrdinaryReplayDoesNotCompleteRecovery(t *testing.T) {
	h, _, _, g, _, _ := fixture(t, nil)
	id := reserve(t, h, g, "exec")
	e := entryOf(h, id)
	s := &sink{}
	h.AddSink(s)
	h.mu.Lock()
	c := e.clientLocked()
	h.mu.Unlock()
	var epoch uint64
	h.deliverOne(id, e, delivery{client: c, event: core.Event{Op: "payload_pid", PayloadPID: 713}}, &epoch)
	h.deliverOne(id, e, delivery{client: c, event: core.Event{Op: "replay_done"}}, &epoch)
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, ev := range s.events {
		if ev.Event == "exec_replay_done" {
			t.Fatal("ordinary replay released recovery gate")
		}
		if ev.Event == "payload_pid" && ev.PayloadPID == 713 {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("live and replay identity events: %+v", s.events)
	}
}

func TestPayloadPIDAttachRecoveryWithExit(t *testing.T) {
	f := newRecoveryFixture(t)
	// Simulate a missed admission notification: the hub retains identity while Core replay has no PID event.
	f.hub.mu.Lock()
	f.entry.status.PayloadPID = 713
	f.hub.mu.Unlock()
	s := &sink{}
	f.hub.AddSink(s)
	if err := f.hub.ReplayRestored(context.Background(), f.id); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var exit, done bool
	for _, ev := range s.events {
		switch ev.Event {
		case "exit":
			exit = true
			if ev.PayloadPID != 713 {
				t.Fatalf("exit: %+v", ev)
			}
		case "exec_replay_done":
			done = true
			if !exit || ev.PayloadPID != 713 {
				t.Fatalf("recovery fence: %+v, exit=%v", ev, exit)
			}
		}
	}
	if !exit || !done {
		t.Fatalf("recovery events: %+v", s.events)
	}
}
