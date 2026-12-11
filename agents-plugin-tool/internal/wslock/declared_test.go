package wslock

import "testing"

func TestDeclaredLanes(t *testing.T) {
	for _, p := range []Profile{{}, {Lanes: map[string]LaneProfile{
		"static": {MaxConcurrent: 3},
		"burst":  {MaxConcurrent: 2, Elastic: &ElasticProfile{MaxSlots: 6}},
		"flat":   {MaxConcurrent: 4, Elastic: &ElasticProfile{MaxSlots: 2}},
		"STATIC": {MaxConcurrent: 3},
		"../bad": {MaxConcurrent: 9},
	}}} {
		got := p.DeclaredLanes()
		if got["default"] != (DeclaredLane{Capacity: 1}) {
			t.Fatal(got)
		}
		if p.Lanes == nil {
			continue
		}
		want := map[string]DeclaredLane{"static": {Capacity: 3}, "burst": {Capacity: 6, BaseCapacity: 2}, "flat": {Capacity: 4}}
		if len(got) != 4 {
			t.Fatal(got)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s: %+v", k, got)
			}
		}
	}
}
