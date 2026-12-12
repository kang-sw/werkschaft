package wslock

import (
	"encoding/json"
	"testing"
)

func TestDeclaredCapacityEvidence(t *testing.T) {
	p := Profile{Lanes: map[string]LaneProfile{"valid": {MaxConcurrent: 3}, "invalid": {MaxConcurrent: -1}}}
	table := p.ValidatedDeclaredLanes("")
	if !table["valid"].KnownCapacity() || table["invalid"].KnownCapacity() || !table["default"].KnownCapacity() || DeclaredCapacityKnown(table) {
		t.Fatal(table)
	}
	for _, p := range []Profile{{}, {Lanes: map[string]LaneProfile{"default": {MaxConcurrent: 65}}}} {
		d := p.ValidatedDeclaredLanes("")["default"]
		if d.CapacityKnown == nil || *d.CapacityKnown || d.KnownCapacity() {
			t.Fatal(d)
		}
	}
	if p.ValidatedDeclaredLanes("read failed")["valid"].KnownCapacity() {
		t.Fatal("load failure accepted")
	}
	// Missing evidence retains the legacy numeric contract.
	if !(DeclaredLane{Capacity: 3}).KnownCapacity() {
		t.Fatal("legacy declaration rejected")
	}
	clone := CloneDeclaredLanes(table)
	*clone["valid"].CapacityKnown = false
	if !table["valid"].KnownCapacity() {
		t.Fatal("pointer alias")
	}
	raw, err := json.Marshal(table["invalid"])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["capacity_known"]) != "false" {
		t.Fatalf("explicit false omitted: %s", raw)
	}
	var old struct {
		Capacity     int
		BaseCapacity int `json:"base_capacity"`
	}
	if err = json.Unmarshal(raw, &old); err != nil || old.Capacity != 1 {
		t.Fatalf("legacy reader: %+v %v", old, err)
	}
}
