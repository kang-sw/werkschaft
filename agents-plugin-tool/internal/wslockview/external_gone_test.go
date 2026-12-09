package wslockview

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"testing"
)

func TestExternalGoneRefresh(t *testing.T) {
	p, f := fixture(t)
	id := uuid.NewString()
	f.attempts = []wslock.Attempt{{ID: id, Phase: "held", Liveness: wslock.Alive, Identity: wslock.Identity{PID: 42}}}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	f.attempts = nil
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	before, io := p.CountFileIO()
	gone := p.DrainExternalGone()
	after, ioAfter := p.CountFileIO()
	if len(gone) != 1 || gone[0].PID != 42 || gone[0].Owner != "unknown external" || gone[0].StartedAt == 0 || before != after || io != ioAfter {
		t.Fatal(gone, io, ioAfter)
	}
	_ = p.LockOutcome(id) // Drain returned without holding the projector mutex.
	if len(p.DrainExternalGone()) != 0 {
		t.Fatal("drain repeated")
	}
}

func TestExternalGoneExcludesDeadQueuedAndTracked(t *testing.T) {
	for _, mode := range []string{"dead", "queued", "tracked", "dies"} {
		t.Run(mode, func(t *testing.T) {
			p, f := fixture(t)
			a := wslock.Attempt{ID: uuid.NewString(), Phase: "held", Liveness: wslock.Alive}
			if mode == "dead" {
				a.Liveness = wslock.Dead
			}
			if mode == "queued" {
				a.Phase = "waiting"
			}
			f.attempts = []wslock.Attempt{a}
			_ = p.Refresh()
			if mode == "tracked" {
				p.Track(a.ID, execjob.LockMeta{Lane: "build"})
			}
			if mode == "dies" {
				f.attempts[0].Liveness = wslock.Dead
				_ = p.Refresh()
			}
			f.attempts = nil
			_ = p.Refresh()
			if got := p.DrainExternalGone(); len(got) != 0 {
				t.Fatal(got)
			}
		})
	}
}

func TestExternalGoneRemoteAndBound(t *testing.T) {
	p, _ := fixture(t)
	worker, id := uuid.NewString(), uuid.NewString()
	p.Track(worker, execjob.LockMeta{Lane: "build", Profile: "builder"})
	raw, _ := json.Marshal(map[string]any{"state": "running", "lanes": map[string]wslock.Snapshot{"build": {Attempts: []wslock.Attempt{{ID: id, Phase: "held", Liveness: wslock.Alive, Identity: wslock.Identity{PID: 73}}}}}})
	if err := p.Wake(WakeMeta{Domain: worker, Lane: "build", Profile: "builder", Event: "running", Remote: raw}); err != nil {
		t.Fatal(err)
	}
	if err := p.Wake(WakeMeta{Domain: worker, Lane: "build", Profile: "builder", Event: "running", Remote: json.RawMessage(`{"state":"running","lanes":{"build":{}}}`)}); err != nil {
		t.Fatal(err)
	}
	got := p.DrainExternalGone()
	if len(got) != 1 || got[0].HostID != "builder" || got[0].PID != 73 {
		t.Fatal(got)
	}
	for i := 0; i < externalGoneLimit+10; i++ {
		id := uuid.NewString()
		p.state = State{Lanes: []Lane{{Holders: []Attempt{{Domain: id, External: true, Attempt: wslock.Attempt{Liveness: wslock.Alive}}}}}}
		p.observeExternalGone(State{})
		if i == 10 {
			got = []ExternalGone{{AttemptID: id}}
		}
	}
	ring := p.DrainExternalGone()
	if len(ring) != externalGoneLimit || ring[0].AttemptID != got[0].AttemptID {
		t.Fatal("oldest eviction", len(ring))
	}
}

func TestExternalGoneRemoteObserverLoss(t *testing.T) {
	for _, mode := range []string{"terminal", "untrack", "missing-lane", "older-reporter"} {
		t.Run(mode, func(t *testing.T) {
			p, _ := fixture(t)
			worker, peer := uuid.NewString(), uuid.NewString()
			p.Track(worker, execjob.LockMeta{Lane: "build", Profile: "builder"})
			wake := func(domain string, attempts []wslock.Attempt) {
				t.Helper()
				raw, err := json.Marshal(map[string]any{"state": "running", "lanes": map[string]wslock.Snapshot{"build": {Attempts: attempts}}})
				if err != nil {
					t.Fatal(err)
				}
				if err = p.Wake(WakeMeta{Domain: domain, Lane: "build", Profile: "builder", Event: "running", Remote: raw}); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "older-reporter" {
				older := uuid.NewString()
				p.Track(older, execjob.LockMeta{Lane: "build", Profile: "builder"})
				wake(older, nil)
			}
			wake(worker, []wslock.Attempt{{ID: peer, Phase: "held", Liveness: wslock.Alive, Identity: wslock.Identity{PID: 73}}})
			switch mode {
			case "terminal":
				if err := p.Wake(WakeMeta{Domain: worker, Lane: "build", Profile: "builder", Event: "released"}); err != nil {
					t.Fatal(err)
				}
			case "missing-lane":
				if err := p.Wake(WakeMeta{Domain: worker, Lane: "build", Profile: "builder", Event: "running", Remote: json.RawMessage(`{"state":"running"}`)}); err != nil {
					t.Fatal(err)
				}
			default:
				p.Untrack(worker)
			}
			if got := p.DrainExternalGone(); len(got) != 0 {
				t.Fatalf("observer loss recorded release: %+v", got)
			}
		})
	}
}
