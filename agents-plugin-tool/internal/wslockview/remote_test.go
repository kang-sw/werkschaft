package wslockview

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

func TestRemoteSnapshotLanesCoexist(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, lane := range []string{"one", "two"} {
		id := uuid.NewString()
		p.Track(id, execjob.LockMeta{ExecID: "exec_" + lane, Profile: "build", Lane: lane})
		raw, _ := json.Marshal(map[string]any{"state": "queued", "lanes": map[string]wslock.Snapshot{lane: {Attempts: []wslock.Attempt{{ID: uuid.NewString(), Phase: "held", Liveness: wslock.Alive}}}}})
		if err = p.Wake(WakeMeta{Domain: id, Profile: "build", Lane: lane, Event: "queued", Remote: raw}); err != nil {
			t.Fatal(err)
		}
	}
	s, err := p.State()
	var lanes map[string]wslock.Snapshot
	if err != nil || len(s.Remote) != 1 || len(s.Remote[0].Attempts) != 4 || json.Unmarshal(s.Remote[0].Lanes, &lanes) != nil || len(lanes) != 2 {
		t.Fatal(s, err)
	}
}
func TestRemoteSnapshotPeersAndETA(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	own, holder, waiter := uuid.NewString(), uuid.NewString(), uuid.NewString()
	p.Track(own, execjob.LockMeta{ExecID: "exec_remote", Profile: "build", Lane: "heavy", ETA: "2m"})
	raw, _ := json.Marshal(map[string]any{"state": "queued", "position": 2, "lanes": map[string]wslock.Snapshot{"heavy": {Attempts: []wslock.Attempt{
		{ID: own, Phase: "waiting", Position: 2, Liveness: wslock.Alive},
		{ID: holder, Phase: "held", Liveness: wslock.Unknown, Suspected: true, Identity: wslock.Identity{PID: 17}},
		{ID: waiter, Phase: "waiting", Position: 1, Liveness: wslock.Alive},
	}}}})
	if err = p.Wake(WakeMeta{Domain: own, Lane: "heavy", Profile: "build", Event: "queued", Remote: raw, ETA: "1m"}); err != nil {
		t.Fatal(err)
	}
	s, err := p.State()
	if err != nil || len(s.Remote) != 1 || len(s.Remote[0].Attempts) != 3 || !s.Remote[0].Connected {
		t.Fatal(s, err)
	}
	g := s.Remote[0]
	if g.Attempts[0].ETA != "1m" || !g.Attempts[1].External || g.Attempts[1].ExecID != "" || g.Attempts[1].Liveness != wslock.Unknown || !g.Attempts[1].Suspected {
		t.Fatal(g)
	}
	rev := p.Revision()
	if err = p.Refresh(); err != nil || rev != p.Revision() {
		t.Fatal("unstable remote snapshot", err)
	}
	p.Untrack(own)
	s, _ = p.State()
	if len(s.Remote) != 0 {
		t.Fatal("retained disconnected worker snapshot", s)
	}
}
func TestRemoteProjectionWakeLifecycle(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	domain := uuid.NewString()
	p.Track(domain, execjob.LockMeta{ExecID: "exec_remote", Owner: "lead", Lane: "heavy", Profile: "build"})
	if state, pos := p.Status("heavy", domain); state != "queued" || pos != 0 {
		t.Fatalf("%s %d", state, pos)
	}
	for _, state := range []string{"queued", "syncing", "running", "fetching"} {
		remote, _ := json.Marshal(map[string]any{"state": state, "position": 3, "holder": map[string]any{"pid": 17}, "lanes": map[string]any{"heavy": map[string]any{"attempts": []any{map[string]any{"id": domain}}}}})
		wake := WakeMeta{Domain: domain, Lane: "heavy", Profile: "build", Event: state, Remote: remote, Notice: "target notice"}
		if err = p.Wake(wake); err != nil {
			t.Fatal(err)
		}
		rev := p.Revision()
		if err = p.Wake(wake); err != nil || p.Revision() != rev {
			t.Fatal("unchanged wake advanced revision", err)
		}
		snapshot, err := p.State()
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Lanes) != 0 || len(snapshot.Remote) != 1 {
			t.Fatalf("%+v", snapshot)
		}
		group := snapshot.Remote[0]
		a := group.Attempts[0]
		if group.Profile != "build" || len(group.Lanes) == 0 || a.ExecID != "exec_remote" || a.Owner != "lead" || a.State != state || a.Position != 3 || len(a.Holder) == 0 {
			t.Fatalf("%+v %+v", group, a)
		}
		if s, pos := p.Status("heavy", domain); s != state || pos != 3 {
			t.Fatalf("%s %d", s, pos)
		}
		snapshot.Remote[0].Lanes[0] = 'x'
		snapshot.Remote[0].Attempts[0].Holder[0] = 'x'
		next, _ := p.State()
		if !json.Valid(next.Remote[0].Lanes) || !json.Valid(next.Remote[0].Attempts[0].Holder) {
			t.Fatal("caller mutated cache")
		}
	}
	if n, k, q := p.Counts(); n != 0 || k != 0 || q != 0 {
		t.Fatal(n, k, q)
	}
	if p.Notice(domain) != "target notice" {
		t.Fatal("notice lost")
	}
	before := p.Revision()
	p.Untrack(domain)
	after, _ := p.State()
	if len(after.Remote) != 0 || after.Revision != before+1 {
		t.Fatalf("%+v", after)
	}
	if state, _ := p.Status("heavy", domain); state != "" {
		t.Fatal(state)
	}
	// Foreign wake details do not create remote-profile admission or visibility.
	_ = p.Wake(WakeMeta{Domain: uuid.NewString(), Lane: "heavy", Profile: "foreign", Remote: json.RawMessage("{}")})
	after, _ = p.State()
	if len(after.Remote) != 0 {
		t.Fatal(after)
	}
}

func TestRemoteWave2aMultiSlotExclusivePriorityAndCopy(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	own, peer := uuid.NewString(), uuid.NewString()
	p.Track(own, execjob.LockMeta{ExecID: "exec_own", Owner: "lead", Lane: "multi", Profile: "build", Exclusive: true, Priority: wslock.PriorityUser, JobBreakaway: true})
	raw, _ := json.Marshal(map[string]any{
		"state": "running", "capacity": 3, "slot": 0, "slots": []int{0, 1, 2}, "exclusive": true, "priority": wslock.PriorityUser, "job_breakaway": true,
		"holder": map[string]any{"pid": 99},
		"lanes": map[string]wslock.Snapshot{
			"multi": {
				Capacity: 3,
				Attempts: []wslock.Attempt{
					{ID: own, Phase: "held", Liveness: wslock.Alive, Capacity: 3, Slot: 0, Slots: []int{0, 1, 2}, Exclusive: true, Priority: wslock.PriorityUser},
					{ID: peer, Phase: "waiting", Position: 1, Liveness: wslock.Alive, Capacity: 3, Priority: wslock.PriorityUser},
				},
			},
		},
	})
	if err = p.Wake(WakeMeta{Domain: own, Lane: "multi", Profile: "build", Event: "running", Remote: raw, Capacity: 3, Slot: 0, Slots: []int{0, 1, 2}, Exclusive: true, Priority: wslock.PriorityUser, Notice: "qos note"}); err != nil {
		t.Fatal(err)
	}
	s, err := p.State()
	if err != nil || len(s.Remote) != 1 || len(s.Remote[0].Attempts) != 2 {
		t.Fatalf("%+v %v", s, err)
	}
	gotOwn, gotPeer := s.Remote[0].Attempts[0], s.Remote[0].Attempts[1]
	if gotOwn.Domain != own || gotOwn.Capacity != 3 || gotOwn.Slot != 0 || len(gotOwn.Slots) != 3 || !gotOwn.Exclusive || gotOwn.Priority != wslock.PriorityUser || !gotOwn.JobBreakaway || gotOwn.Notice != "qos note" {
		t.Fatalf("own = %+v", gotOwn)
	}
	if gotPeer.Domain != peer || !gotPeer.External || gotPeer.Capacity != 3 || gotPeer.Priority != wslock.PriorityUser || gotPeer.State != "queued" {
		t.Fatalf("peer = %+v", gotPeer)
	}
	s.Remote[0].Attempts[0].Slots[0] = 77
	s2, err := p.State()
	if err != nil || s2.Remote[0].Attempts[0].Slots[0] != 0 {
		t.Fatalf("remote Slots aliased cache: %+v %v", s2, err)
	}
}

func TestRemoteHeldSnapshotRestoresQueuedOnly(t *testing.T) {
	for _, phase := range []string{"queued", "syncing", "running", "fetching"} {
		t.Run(phase, func(t *testing.T) {
			p, err := New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			own, peer := uuid.NewString(), uuid.NewString()
			p.Track(own, execjob.LockMeta{Profile: "build", Lane: "heavy"})
			if phase != "queued" {
				raw, _ := json.Marshal(map[string]any{"state": phase})
				if err := p.Wake(WakeMeta{Domain: own, Profile: "build", Lane: "heavy", Event: phase, Remote: raw}); err != nil {
					t.Fatal(err)
				}
			}
			raw, _ := json.Marshal(map[string]any{"state": "running", "lanes": map[string]wslock.Snapshot{"heavy": {Attempts: []wslock.Attempt{{ID: own, Phase: "held", Slots: []int{0}, Liveness: wslock.Alive}}}}})
			wake := WakeMeta{Domain: peer, Profile: "build", Lane: "heavy", Event: "running", Remote: raw}
			if err := p.Wake(wake); err != nil {
				t.Fatal(err)
			}
			s, err := p.State()
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			for _, a := range s.Remote[0].Attempts {
				if a.Domain == own {
					found++
					want := phase
					if phase == "queued" {
						want = "running"
					}
					if a.State != want || len(a.Slots) != 1 || a.Slots[0] != 0 || a.Slot != 0 || a.StartedAt != 0 {
						t.Fatalf("attempt=%+v", a)
					}
				}
			}
			if found != 1 {
				t.Fatalf("own attempt matches=%d, want 1", found)
			}
			rev := p.Revision()
			if err := p.Wake(wake); err != nil || p.Revision() != rev {
				t.Fatal("replay churn", err)
			}
		})
	}
}

func TestRemoteTerminalStatusWithoutRefresh(t *testing.T) {
	for _, event := range []string{"released", "release", "canceled"} {
		t.Run(event, func(t *testing.T) {
			p, err := New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			domain := uuid.NewString()
			p.Track(domain, execjob.LockMeta{Profile: "build", Lane: "heavy"})
			queuedRoot, queuedLanes := p.CountFileIO()
			if state, pos := p.Status("heavy", domain); state != "queued" || pos != 0 {
				t.Fatalf("queued status=%s %d", state, pos)
			}
			if root, lanes := p.CountFileIO(); root != queuedRoot || lanes != queuedLanes {
				t.Fatal("queued remote lookup performed I/O")
			}

			if err := p.Wake(WakeMeta{Domain: domain, Profile: "build", Lane: "heavy", Event: event}); err != nil {
				t.Fatal(err)
			}
			beforeRoot, beforeLanes := p.CountFileIO()
			want := "done"
			if event == "canceled" {
				want = "stopped"
			}
			for range 3 {
				for _, lookup := range []func(string, string) (string, int){p.Status, p.CachedStatus} {
					if state, pos := lookup("HEAVY", domain); state != want || pos != 0 {
						t.Fatalf("state=%s pos=%d", state, pos)
					}
				}
			}
			afterRoot, afterLanes := p.CountFileIO()
			if beforeRoot != afterRoot || beforeLanes != afterLanes {
				t.Fatalf("lookup performed I/O: %d/%+v -> %d/%+v", beforeRoot, beforeLanes, afterRoot, afterLanes)
			}
			snapshot, err := p.CachedState()
			if err != nil {
				t.Fatal(err)
			}
			for _, g := range snapshot.Remote {
				for _, a := range g.Attempts {
					if a.Domain == domain {
						t.Fatal("terminal attempt retained", a)
					}
				}
			}
		})
	}
}
