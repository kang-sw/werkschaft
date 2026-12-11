package main

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"testing"
)

func TestDeclaredConfiguredWakeRelay(t *testing.T) {
	r := &remoteRun{}
	table := map[string]wslock.DeclaredLane{"default": {Capacity: 6, BaseCapacity: 2}}
	r.hooks().Configured(6, 2, false, table)
	table["default"] = wslock.DeclaredLane{Capacity: 1}
	control := r.stateControl("running", nil, "")
	w := &lockWakes{}
	check := func(want int) {
		t.Helper()
		var got struct {
			Declared map[string]wslock.DeclaredLane `json:"declared_lanes"`
		}
		if err := json.Unmarshal(w.body.Remote, &got); err != nil {
			t.Fatal(err)
		}
		if got.Declared["default"].Capacity != want {
			t.Fatal(string(w.body.Remote))
		}
	}
	w.remote("running", control)
	check(6)
	control.DeclaredLanes["default"] = wslock.DeclaredLane{Capacity: 4}
	if r.stateControl("fetching", nil, "").DeclaredLanes["default"].Capacity != 6 {
		t.Fatal("map alias")
	}
	w.remote("running", wslockremote.Control{State: "fetching"})
	check(6)
	w.remote("running", wslockremote.Control{State: "running", DeclaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: 3}}})
	check(3)
}
