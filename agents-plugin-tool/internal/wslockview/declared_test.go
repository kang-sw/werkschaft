package wslockview

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wslock"
	"testing"
)

func TestDeclaredRetentionAndPruning(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetProfileFingerprints(map[string]string{"builder": "generation-1"})
	wake := func(raw string) {
		t.Helper()
		if err := p.Wake(WakeMeta{ProfileFingerprint: "generation-1", Domain: "job", Lane: "default", Profile: "builder", Event: "released", Remote: json.RawMessage(raw)}); err != nil {
			t.Fatal(err)
		}
	}
	wake(`{"declared_lanes":{"BURST":{"capacity":99,"base_capacity":2},"../bad":{"capacity":2},"zero":{"capacity":0}}}`)
	check := func(capacity int) {
		t.Helper()
		s, err := p.State()
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Remote) != 1 || s.Remote[0].Connected || s.Remote[0].Attempts == nil || len(s.Remote[0].Attempts) != 0 || len(s.Remote[0].DeclaredLanes) != 1 || s.Remote[0].DeclaredLanes["burst"].Capacity != capacity {
			t.Fatalf("%+v", s)
		}
		s.Remote[0].DeclaredLanes["burst"] = wslock.DeclaredLane{Capacity: 1}
	}
	check(wslock.MaxLaneSlots)
	wake(`{}`)
	check(wslock.MaxLaneSlots)
	wake(`{"declared_lanes":{}}`)
	check(wslock.MaxLaneSlots)
	wake(`{"declared_lanes":{"burst":{"capacity":3}}}`)
	check(3)
	p.SetConfiguredProfiles([]string{"builder"})
	before, ch := p.Watch()
	p.SetConfiguredProfiles(nil)
	select {
	case <-ch:
	default:
		t.Fatal("prune did not publish")
	}
	if p.Revision() != before.Revision+1 {
		t.Fatal("revision")
	}
	before, _ = p.Watch()
	p.SetConfiguredProfiles(nil)
	if p.Revision() != before.Revision {
		t.Fatal("empty prune published")
	}
	wake(`{"declared_lanes":{"burst":{"capacity":5}}}`)
	s, _ := p.State()
	if len(s.Remote) != 0 {
		t.Fatal(s)
	}
}
