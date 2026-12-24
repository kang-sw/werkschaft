package holderhub

import (
	"context"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExecCPUHubSpawnMapping(t *testing.T) {
	for _, monitor := range []bool{false, true} {
		name := "disabled"
		if monitor {
			name = "enabled"
		}
		t.Run(name, func(t *testing.T) {
			h, _, _, g, processes, specs := fixture(t, nil)
			id := reserve(t, h, g, "exec")
			_, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", MonitorCPU: monitor})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			select {
			case spec := <-specs:
				if spec.MonitorCPU != monitor || spec.Kind != "exec" {
					t.Fatalf("Core spawn=%+v", spec)
				}
			case <-ctx.Done():
				t.Fatal("Core starter not called")
			}
			select {
			case p := <-processes:
				p.finish()
			case <-ctx.Done():
				t.Fatal("missing process")
			}
		})
	}
}

func TestExecCPUHubStatusAndTranslation(t *testing.T) {
	advisory := cpubudget.Advisory{CPUTime: 23 * time.Second, Demoted: true}
	e := &entry{status: core.Status{State: "running", PID: 4321, CPUAdvisory: &advisory}}
	e.updateStatusLocked(core.Status{State: "running", PID: 4321})
	if e.status.CPUAdvisory == nil || *e.status.CPUAdvisory != advisory {
		t.Fatalf("status refresh=%+v", e.status)
	}
	e.updateStatusLocked(core.Status{State: "exited"})
	if e.status.CPUAdvisory == nil || *e.status.CPUAdvisory != advisory {
		t.Fatal("terminal refresh discarded latch")
	}
	st := childStatus(e.status)
	if st.CPUAdvisory == nil || *st.CPUAdvisory != advisory {
		t.Fatalf("child status=%+v", st)
	}
	for _, op := range []string{"cpu_advisory", "exit"} {
		ev := translate(core.Event{Op: op, CPUAdvisory: &advisory})
		if ev.Event != op || ev.CPUAdvisory == nil || *ev.CPUAdvisory != advisory {
			t.Fatalf("translation=%+v", ev)
		}
	}
}

func TestExecCPUHubLiveAndReplayExit(t *testing.T) {
	f := newRecoveryFixture(t)
	advisory := cpubudget.Advisory{CPUTime: 26 * time.Second, Demoted: true}
	f.hub.mu.Lock()
	client := f.entry.clientLocked()
	f.hub.mu.Unlock()
	s := &sink{}
	f.hub.AddSink(s)
	var epoch uint64
	f.hub.deliverOne(f.id, f.entry, delivery{client: client, event: core.Event{Op: "cpu_advisory", CPUAdvisory: &advisory}}, &epoch)
	// Ordinary census replay refreshes metadata without releasing recovery.
	f.hub.deliverOne(f.id, f.entry, delivery{client: client, event: core.Event{Op: "replay_done"}}, &epoch)
	s.mu.Lock()
	for _, ev := range s.events {
		if ev.Event == "exec_replay_done" {
			t.Error("ordinary replay released recovery")
		}
	}
	s.mu.Unlock()
	if err := f.hub.ReplayRestored(context.Background(), f.id); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	live, replayed, exit, done := false, false, false, false
	for _, ev := range s.events {
		switch ev.Event {
		case "cpu_advisory":
			if ev.CPUAdvisory == nil || *ev.CPUAdvisory != advisory {
				t.Fatalf("advisory=%+v", ev)
			}
			if live {
				replayed = true
			}
			live = true
		case "exit":
			exit = true
			if ev.CPUAdvisory == nil || *ev.CPUAdvisory != advisory {
				t.Fatalf("atomic exit=%+v", ev)
			}
		case "exec_replay_done":
			done = true
			if !exit || ev.CPUAdvisory == nil || *ev.CPUAdvisory != advisory {
				t.Fatalf("recovery fence=%+v exit=%v", ev, exit)
			}
		}
	}
	if !live || !replayed || !exit || !done {
		t.Fatalf("live=%v replayed=%v exit=%v done=%v events=%+v", live, replayed, exit, done, s.events)
	}
}
