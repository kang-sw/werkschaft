package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func TestLockViewRemoteCapacityEvidence(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name     string
		evidence *bool
		want     bool
	}{
		{"legacy", nil, true}, {"validated", &yes, true}, {"fallback", &no, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Daemon{}
			s := wslockview.State{Remote: []wslockview.RemoteProfile{{Profile: "builder", DeclaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: 1, CapacityKnown: tc.evidence}}}}}
			v := d.locksViewWithHistory(s, nil, false)
			for _, h := range v.Hosts {
				if h.ID == "builder" {
					if h.CapacityKnown != tc.want || len(h.Slots) != 1 || h.Slots[0].CapacityKnown != tc.want || h.Slots[0].Capacity != 1 {
						t.Fatalf("%+v", h)
					}
					return
				}
			}
			t.Fatal("missing remote host")
		})
	}
	// Aggregate false is informational: mixed valid/invalid lanes retain their evidence.
	d := &Daemon{}
	v := d.locksViewWithHistory(wslockview.State{Remote: []wslockview.RemoteProfile{{Profile: "builder", CapacityKnown: false, DeclaredLanes: map[string]wslock.DeclaredLane{
		"default": {Capacity: 2, CapacityKnown: &yes}, "invalid": {Capacity: 1, CapacityKnown: &no},
	}}}}, nil, false)
	for _, h := range v.Hosts {
		if h.ID == "builder" {
			if h.CapacityKnown {
				t.Fatal(h)
			}
			for _, row := range h.Slots {
				if row.CapacityKnown != (row.Lane == "default") {
					t.Fatal(row)
				}
			}
		}
	}
}
