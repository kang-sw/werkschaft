package wslockview

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wslock"
	"testing"
)

func TestQueueIdentityProjectionRetention(t *testing.T) {
	root := t.TempDir()
	p, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetProfileFingerprints(map[string]string{"builder": "generation-1"})
	s, err := p.State()
	if err != nil {
		t.Fatal(err)
	}
	if s.QueueID != wslock.QueueID(root) {
		t.Fatal(s.QueueID)
	}
	wake := func(raw string) {
		t.Helper()
		if err := p.Wake(WakeMeta{ProfileFingerprint: "generation-1", Domain: "job", Lane: "default", Profile: "builder", Event: "released", Remote: json.RawMessage(raw)}); err != nil {
			t.Fatal(err)
		}
	}
	wake(`{"queue_id":"host-root","declared_lanes":{"default":{"capacity":6}}}`)
	s, _ = p.State()
	if len(s.Remote) != 1 || s.Remote[0].QueueID != "host-root" || !s.Remote[0].CapacityKnown {
		t.Fatalf("%+v", s)
	}
	wake(`{}`)
	s, _ = p.State()
	if len(s.Remote) != 1 || s.Remote[0].QueueID != "host-root" || !s.Remote[0].CapacityKnown {
		t.Fatalf("%+v", s)
	}
	wake(`{"queue_id":"new-root","declared_lanes":{"default":{"capacity":3}}}`)
	s, _ = p.State()
	if s.Remote[0].QueueID != "new-root" || s.Remote[0].DeclaredLanes["default"].Capacity != 3 {
		t.Fatal(s)
	}
	wake(`{"declared_lanes":{"default":{"capacity":2}}}`)
	s, _ = p.State()
	if s.Remote[0].QueueID != "" || !s.Remote[0].CapacityKnown {
		t.Fatal("legacy declaration retained identity", s)
	}
	wake(`{"queue_id":"identity-only"}`)
	s, _ = p.State()
	if len(s.Remote) != 1 || s.Remote[0].QueueID != "identity-only" || s.Remote[0].CapacityKnown || len(s.Remote[0].DeclaredLanes) != 0 {
		t.Fatal("retarget kept declarations", s)
	}
	p.SetConfiguredProfiles(nil)
	s, _ = p.State()
	if len(s.Remote) != 0 {
		t.Fatal(s)
	}
}
func TestQueueSnapshotCapacityIsNotDeclaration(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetProfileFingerprints(map[string]string{"builder": "generation-1"})
	if err := p.Wake(WakeMeta{ProfileFingerprint: "generation-1", Domain: "job", Lane: "default", Profile: "builder", Event: "queued", Remote: json.RawMessage(`{"queue_id":"host-root","capacity_known":true,"capacity":6,"lanes":{"default":{"Capacity":6}}}`)}); err != nil {
		t.Fatal(err)
	}
	s, _ := p.State()
	if len(s.Remote) != 1 || s.Remote[0].CapacityKnown || s.Remote[0].QueueID != "host-root" {
		t.Fatal(s)
	}
}
