package wslockremote

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestControlElasticJSON(t *testing.T) {
	for _, c := range []Control{{Type: ControlState}, {Type: ControlState, Capacity: 6, BaseCapacity: 2, Tier: "elastic"}} {
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		var got Control
		if err = json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Tier != c.Tier || got.BaseCapacity != c.BaseCapacity {
			t.Fatal(string(raw))
		}
		if c.BaseCapacity == 0 && (strings.Contains(string(raw), "base_capacity") || strings.Contains(string(raw), "tier")) {
			t.Fatal(string(raw))
		}
	}
}
