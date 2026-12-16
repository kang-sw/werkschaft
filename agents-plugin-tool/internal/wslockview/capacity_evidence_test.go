package wslockview

import (
	"encoding/json"
	"testing"
)

func TestRemoteCapacityEvidenceOverridesAndRetains(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetProfileFingerprints(map[string]string{"builder": "generation-1"})
	wake := func(raw string) {
		t.Helper()
		if err := p.Wake(WakeMeta{ProfileFingerprint: "generation-1", Profile: "builder", Domain: "job", Lane: "default", Event: "released", Remote: json.RawMessage(raw)}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(known bool) {
		t.Helper()
		s, err := p.State()
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Remote) != 1 || s.Remote[0].CapacityKnown != known {
			t.Fatalf("%+v", s)
		}
	}
	wake(`{"declared_lanes":{"default":{"capacity":1}}}`)
	check(true) // Legacy declarations remain numeric-compatible.
	wake(`{"capacity_known":false}`)
	check(false) // Explicit false overrides retained legacy evidence.
	wake(`{}`)
	check(false)
	wake(`{"capacity_known":false,"declared_lanes":{"default":{"capacity":1,"capacity_known":true},"bad":{"capacity":1,"capacity_known":false}}}`)
	check(false)
	s, _ := p.State()
	if !s.Remote[0].DeclaredLanes["default"].KnownCapacity() || s.Remote[0].DeclaredLanes["bad"].KnownCapacity() {
		t.Fatal(s)
	}
	*s.Remote[0].DeclaredLanes["default"].CapacityKnown = false
	s, _ = p.State()
	if !s.Remote[0].DeclaredLanes["default"].KnownCapacity() {
		t.Fatal("pointer alias")
	}
	wake(`{"capacity_known":false}`)
	s, _ = p.State()
	if !s.Remote[0].DeclaredLanes["default"].KnownCapacity() {
		t.Fatal("global false erased explicit true")
	}
	wake(`{"declared_lanes":{"default":{"capacity":1,"capacity_known":false}}}`)
	check(false)
	wake(`{"declared_lanes":{"default":{"capacity":2}}}`)
	check(true)
	wake(`{"capacity_known":false,"declared_lanes":{"default":{"capacity":1}}}`)
	check(false)
	wake(`{"queue_id":"new-root"}`)
	s, _ = p.State()
	if len(s.Remote) != 1 || s.Remote[0].CapacityKnown || len(s.Remote[0].DeclaredLanes) != 0 {
		t.Fatal("retarget retained capacity", s)
	}
}

func TestRemoteCapacityEvidenceRejectsLegacyClamp(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetProfileFingerprints(map[string]string{"builder": "generation-1"})
	if err := p.Wake(WakeMeta{ProfileFingerprint: "generation-1", Profile: "builder", Domain: "job", Lane: "default", Event: "released", Remote: json.RawMessage(`{"declared_lanes":{"default":{"capacity":99}}}`)}); err != nil {
		t.Fatal(err)
	}
	s, _ := p.State()
	if s.Remote[0].CapacityKnown || s.Remote[0].DeclaredLanes["default"].KnownCapacity() || s.Remote[0].DeclaredLanes["default"].Capacity != 64 {
		t.Fatal(s)
	}
}
