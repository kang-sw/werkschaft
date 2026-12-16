package wsdashboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func TestLockViewPoolMetadataPreservesRouting(t *testing.T) {
	d := &Daemon{}
	d.localLockLanes.profilePath = func() (string, error) { return "fixture", nil }
	d.localLockLanes.loadProfile = func(string) (wslock.Profile, string) {
		return wslock.Profile{Lanes: map[string]wslock.LaneProfile{"default": {MaxConcurrent: 2}}}, ""
	}
	state := wslockview.State{QueueID: "local-verified", Remote: []wslockview.RemoteProfile{
		{Profile: "builder", QueueID: "same-pool", DeclaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: 3}}, Attempts: []wslockview.RemoteAttempt{
			{Domain: "attempt-a", Lane: "default", State: "running", Details: wslockview.Details{CallReason: "Run focused tests"}},
		}},
		{Profile: "builder-alias", QueueID: "same-pool", DeclaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: 3}}},
		{Profile: "legacy", Attempts: []wslockview.RemoteAttempt{{Domain: "legacy-a", Lane: "default", State: "running"}}},
	}}
	view := d.locksViewWithHistory(state, nil, false)
	hosts := map[string]lockHostView{}
	for _, h := range view.Hosts {
		hosts[h.ID] = h
	}
	if hosts["local"].QueueID != "local-verified" || !hosts["local"].CapacityKnown {
		t.Fatalf("local = %+v", hosts["local"])
	}
	for _, id := range []string{"builder", "builder-alias"} {
		h := hosts[id]
		if h.QueueID != "same-pool" || !h.CapacityKnown || len(h.Slots) != 3 {
			t.Fatalf("%s = %+v", id, h)
		}
		for _, row := range h.Slots {
			if !row.CapacityKnown {
				t.Fatalf("unverified declared row: %+v", row)
			}
		}
	}
	legacy := hosts["legacy"]
	if legacy.QueueID != "" || legacy.CapacityKnown || len(legacy.Slots) != 1 || legacy.Slots[0].CapacityKnown {
		t.Fatalf("legacy clamp must remain numeric but unverified: %+v", legacy)
	}
	var item lockTimelineItem
	for _, a := range view.Active {
		if a.AttemptID == "attempt-a" {
			item = a
		}
	}
	if item.AttemptID != "attempt-a" || item.Profile != "builder" || item.HostID != "builder" || item.Lane != "default" || item.CallReason != "Run focused tests" {
		t.Fatalf("routing/reason = %+v", item)
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"call_reason":"Run focused tests"`) || !strings.Contains(string(raw), `"queue_id":"same-pool"`) {
		t.Fatal(string(raw))
	}
	// T0: an older fixed-shape JSON reader ignores optional display metadata.
	var old struct {
		Hosts []struct {
			ID string `json:"id"`
		} `json:"hosts"`
		Active []struct {
			AttemptID string `json:"attempt_id"`
			Profile   string `json:"profile"`
		} `json:"active"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || len(old.Hosts) != len(view.Hosts) || len(old.Active) != len(view.Active) {
		t.Fatalf("old reader: %+v, %v", old, err)
	}
}

func TestLocalLockCapacityRequiresValidatedConfig(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile wslock.Profile
		notice  string
		known   bool
	}{
		{name: "missing"},
		{name: "malformed", notice: "invalid profile"},
		{name: "explicit-default", profile: wslock.Profile{Lanes: map[string]wslock.LaneProfile{"default": {MaxConcurrent: 1}}}, known: true},
		{name: "invalid-capacity", profile: wslock.Profile{Lanes: map[string]wslock.LaneProfile{"default": {MaxConcurrent: -4}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Daemon{}
			d.localLockLanes.profilePath = func() (string, error) { return "fixture", nil }
			d.localLockLanes.loadProfile = func(string) (wslock.Profile, string) { return tc.profile, tc.notice }
			view := d.locksViewWithHistory(wslockview.State{}, nil, false)
			local := view.Hosts[0]
			if local.ID != "local" || local.CapacityKnown != tc.known || len(local.Slots) != 1 || local.Slots[0].CapacityKnown != tc.known {
				t.Fatalf("local = %+v, known=%v", local, tc.known)
			}
			if local.Slots[0].Capacity != 1 {
				t.Fatal("legacy numeric capacity changed")
			}
		})
	}
}

func TestLockViewIdentityJSONMixedVersions(t *testing.T) {
	// The old view reader ignores freshness, preserving routing and capacity.
	current := lockHostView{ID: "alias", Name: "alias", QueueID: "pool", QueueVerifiedLive: true, CapacityKnown: true,
		Status: "idle", Slots: []lockSlotView{{Key: "default", Lane: "default", Capacity: 1, CapacityKnown: true}}}
	raw, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"queue_verified_live":true`) {
		t.Fatal(string(raw))
	}
	var old struct {
		ID      string `json:"id"`
		QueueID string `json:"queue_id"`
		Slots   []struct {
			Key      string `json:"key"`
			Capacity int    `json:"capacity"`
		} `json:"slots"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.ID != "alias" || old.QueueID != "pool" || len(old.Slots) != 1 || old.Slots[0].Key != "default" || old.Slots[0].Capacity != 1 {
		t.Fatal(old, err)
	}
	// An old payload with queue_id remains cached/unknown-freshness, never live.
	for _, legacy := range []string{
		`{"id":"alias","queue_id":"pool","slots":[{"key":"default","capacity":1}]}`,
		`{"id":"alias","slots":[{"key":"default","capacity":1}],"future":true}`,
	} {
		var next lockHostView
		if err := json.Unmarshal([]byte(legacy), &next); err != nil || next.ID != "alias" || next.QueueVerifiedLive || len(next.Slots) != 1 || next.Slots[0].Capacity != 1 {
			t.Fatal(next, err)
		}
	}
}
