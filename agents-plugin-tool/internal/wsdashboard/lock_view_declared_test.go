package wsdashboard

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func recordLockViewHistory(t *testing.T, history *wslockhistory.Store, entry wslockhistory.Entry) string {
	t.Helper()
	entry.AttemptID = uuid.NewString()
	entry.HostID = "builder"
	entry.Outcome = wslock.OutcomePass
	entry.FinishedAt = time.Now().UnixMilli()
	if _, _, err := history.Record(entry); err != nil {
		t.Fatal(err)
	}
	return entry.AttemptID
}

func TestLockViewDeclaredLaneFallbackRows(t *testing.T) {
	d, p, history, _ := lockHistoryFixture(t)
	idx := 4
	id := recordLockViewHistory(t, history, wslockhistory.Entry{
		Lane: "default", RequestedLane: "heavy", LaneFallback: true,
		Capacity: 6, BaseCapacity: 2, SlotIndex: &idx,
	})
	identityProfiles(d, map[string]string{"builder": "fixture-generation"})
	activeID := uuid.NewString()
	if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation",
		Domain: activeID, Profile: "builder", Lane: "default", Event: "running",
		Details: wslockview.Details{RequestedLane: "heavy", LaneFallback: true},
		Remote:  []byte(`{"state":"running","lane":"default","requested_lane":"heavy","lane_fallback":true,"capacity":6,"base_capacity":2,"slot":1,"slots":[1],"declared_lanes":{"default":{"capacity":6,"base_capacity":2},"lite":{"capacity":4}}}`),
	}); err != nil {
		t.Fatal(err)
	}
	state, err := p.State()
	if err != nil {
		t.Fatal(err)
	}
	v := d.locksView(state, nil)
	rows := hostSlotsByID(v.Hosts, "builder")
	want := []string{"default#0", "default#1", "default#2", "default#3", "default#4", "default#5", "lite#0", "lite#1", "lite#2", "lite#3"}
	if !reflect.DeepEqual(slotKeys(rows), want) {
		t.Fatalf("rows=%+v, want=%v", rows, want)
	}
	for _, row := range rows {
		if row.Retired || row.Lane == "default" && (row.BaseCapacity != 2 || row.Capacity != 6) {
			t.Fatalf("row=%+v", row)
		}
	}
	if len(v.Active) != 1 || len(v.History) != 1 {
		t.Fatalf("active=%+v history=%+v", v.Active, v.History)
	}
	for _, tc := range []struct {
		item     lockTimelineItem
		id, slot string
	}{
		{v.Active[0], activeID, "default#1"}, {v.History[0], id, "default#4"},
	} {
		if tc.item.AttemptID != tc.id || tc.item.Slot != tc.slot || tc.item.Lane != "default" || tc.item.RequestedLane != "heavy" || !tc.item.LaneFallback {
			t.Fatalf("item=%+v, want id=%s slot=%s", tc.item, tc.id, tc.slot)
		}
	}
}

func TestLockViewDeclaredRemoteSparseHistoryAndIdle(t *testing.T) {
	d, _, history, _ := lockHistoryFixture(t)
	recorded := map[string]int{}
	for _, idx := range []int{0, 1, 2, 4, 5} {
		idx := idx
		id := recordLockViewHistory(t, history, wslockhistory.Entry{Lane: "parallel", Capacity: 6, SlotIndex: &idx})
		recorded[id] = idx
	}
	exclusive := recordLockViewHistory(t, history, wslockhistory.Entry{Lane: "parallel", Capacity: 6, Exclusive: true, Slots: lockSlotRange(6)})
	remote := wslockview.RemoteProfile{Profile: "builder", DeclaredLanes: map[string]wslock.DeclaredLane{
		"default": {Capacity: 1}, "parallel": {Capacity: 2}, "lite": {Capacity: 4},
	}}
	for _, running := range []bool{true, false} {
		t.Run(fmt.Sprintf("running=%t", running), func(t *testing.T) {
			remote.Attempts = nil
			if running {
				remote.Attempts = []wslockview.RemoteAttempt{{Domain: "live", Lane: "parallel", State: "running", Capacity: 6, Slots: []int{0}}}
			}
			v := d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil)
			rows := hostSlotsByID(v.Hosts, "builder")
			want := []string{"default", "lite#0", "lite#1", "lite#2", "lite#3", "parallel#0", "parallel#1", "parallel#2", "parallel#4", "parallel#5"}
			if got := slotKeys(rows); !reflect.DeepEqual(got, want) {
				t.Fatalf("rows = %v, want %v", got, want)
			}
			for _, row := range rows {
				out := row.Lane == "parallel" && row.SlotIndex != nil && *row.SlotIndex >= 2
				if row.Retired != out || row.Lane == "parallel" && row.Capacity != 2 {
					t.Fatalf("row = %+v", row)
				}
				if out && (row.BaseCapacity != 0 || *row.SlotIndex < row.Capacity) {
					t.Fatalf("out-of-range row = %+v", row)
				}
			}
			seen := map[string]bool{}
			for _, h := range v.History {
				if h.AttemptID == exclusive {
					if h.Slot != "parallel#0" || !reflect.DeepEqual(h.Slots, lockSlotRange(6)) {
						t.Fatal("exclusive history changed", h)
					}
					continue
				}
				idx, ok := recorded[h.AttemptID]
				if !ok || h.Slot != fmt.Sprintf("parallel#%d", idx) || h.SlotIndex == nil || *h.SlotIndex != idx || h.Capacity != 2 {
					t.Fatalf("history moved off its recorded track: %+v", h)
				}
				seen[h.AttemptID] = true
			}
			if len(seen) != len(recorded) {
				t.Fatal("missing history", seen)
			}
			if running && (len(v.Active) != 1 || v.Active[0].Slot != "parallel#0") || !running && len(v.Active) != 0 {
				t.Fatal(v.Active)
			}
		})
	}

	// Without a relayed declaration, every historical track remains current.
	remote.DeclaredLanes = nil
	v := d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil)
	rows := hostSlotsByID(v.Hosts, "builder")
	want := []string{"parallel#0", "parallel#1", "parallel#2", "parallel#3", "parallel#4", "parallel#5"}
	if got := slotKeys(rows); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	for _, row := range rows {
		if row.Retired || row.Capacity != 6 || row.SlotIndex == nil || *row.SlotIndex >= row.Capacity {
			t.Fatal(row)
		}
	}
}

func TestLockViewDeclaredExclusiveHistoryCreatesNoRows(t *testing.T) {
	d, _, history, _ := lockHistoryFixture(t)
	recordLockViewHistory(t, history, wslockhistory.Entry{Lane: "parallel", Capacity: 6, Exclusive: true, Slots: lockSlotRange(6)})
	v := d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{{Profile: "builder",
		DeclaredLanes: map[string]wslock.DeclaredLane{"parallel": {Capacity: 2}},
	}}}, nil)
	rows := hostSlotsByID(v.Hosts, "builder")
	if !reflect.DeepEqual(slotKeys(rows), []string{"parallel#0", "parallel#1"}) || len(v.History) != 1 ||
		v.History[0].Slot != "parallel#0" || !reflect.DeepEqual(v.History[0].Slots, lockSlotRange(6)) {
		t.Fatal(rows, v.History)
	}
	for _, row := range rows {
		if row.Retired {
			t.Fatal(row)
		}
	}
}

func TestLockViewDeclaredSingleSlotHistory(t *testing.T) {
	for _, slotsOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("slotsOnly=%t", slotsOnly), func(t *testing.T) {
			d, _, history, _ := lockHistoryFixture(t)
			idx := 1
			entry := wslockhistory.Entry{Lane: "lane", Capacity: 6, SlotIndex: &idx}
			if slotsOnly {
				entry.SlotIndex, entry.Slots = nil, []int{1}
			}
			for i := 0; i < 2; i++ {
				recordLockViewHistory(t, history, entry)
			}
			v := d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{{Profile: "builder",
				DeclaredLanes: map[string]wslock.DeclaredLane{"lane": {Capacity: 1}},
			}}}, nil)
			rows := hostSlotsByID(v.Hosts, "builder")
			if !reflect.DeepEqual(slotKeys(rows), []string{"lane", "lane#1"}) || rows[0].Retired ||
				!rows[1].Retired || rows[1].SlotIndex == nil || *rows[1].SlotIndex != 1 || rows[1].Capacity != 1 {
				t.Fatal(rows)
			}
			for _, h := range v.History {
				if h.Slot != "lane#1" || h.SlotIndex == nil || *h.SlotIndex != 1 || h.Capacity != 1 {
					t.Fatal(h)
				}
			}
		})
	}
}

func TestLockViewDeclaredSparseActiveDrain(t *testing.T) {
	d, _, history, _ := lockHistoryFixture(t)
	remote := wslockview.RemoteProfile{Profile: "builder", DeclaredLanes: map[string]wslock.DeclaredLane{"parallel": {Capacity: 2}},
		Attempts: []wslockview.RemoteAttempt{{Domain: "live", Lane: "parallel", State: "running", Capacity: 6, Slot: 4, Slots: []int{4}}}}
	v := d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil)
	rows := hostSlotsByID(v.Hosts, "builder")
	if !reflect.DeepEqual(slotKeys(rows), []string{"parallel#0", "parallel#1", "parallel#2", "parallel#3", "parallel#4"}) ||
		len(v.Active) != 1 || v.Active[0].Slot != "parallel#4" || v.Active[0].Capacity != 5 {
		t.Fatal(rows, v.Active)
	}
	for _, row := range rows {
		if row.Retired || row.Capacity != 5 {
			t.Fatal(row)
		}
	}
	idx := 4
	recordLockViewHistory(t, history, wslockhistory.Entry{Lane: "parallel", Capacity: 6, SlotIndex: &idx})
	remote.Attempts = nil
	v = d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil)
	rows = hostSlotsByID(v.Hosts, "builder")
	if !reflect.DeepEqual(slotKeys(rows), []string{"parallel#0", "parallel#1", "parallel#4"}) ||
		rows[0].Retired || rows[1].Retired || !rows[2].Retired || rows[2].Capacity != 2 || v.History[0].Slot != "parallel#4" {
		t.Fatal(rows, v.History)
	}
}

func TestLockViewDeclaredElasticThenStatic(t *testing.T) {
	d, _, history, _ := lockHistoryFixture(t)
	remote := wslockview.RemoteProfile{Profile: "builder", DeclaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: 6, BaseCapacity: 2}}}
	check := func(v locksView, capacity, base int) {
		t.Helper()
		rows := hostSlotsByID(v.Hosts, "builder")
		if len(rows) != capacity {
			t.Fatal(rows)
		}
		for i, row := range rows {
			if row.Key != fmt.Sprintf("default#%d", i) || row.Capacity != capacity || row.BaseCapacity != base || row.Retired {
				t.Fatalf("row = %+v, capacity=%d base=%d", row, capacity, base)
			}
		}
	}
	// Idle elastic lanes must render their full maximum even before any history.
	check(d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil), 6, 2)
	idx := 4
	recordLockViewHistory(t, history, wslockhistory.Entry{Lane: "default", Capacity: 6, BaseCapacity: 2, SlotIndex: &idx})
	v := d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil)
	check(v, 6, 2)
	if v.History[0].Slot != "default#4" {
		t.Fatal(v.History)
	}
	remote.DeclaredLanes["default"] = wslock.DeclaredLane{Capacity: 4}
	remote.Lanes = []byte(`{"default":{"capacity":6,"base_capacity":2}}`)
	remote.Attempts = []wslockview.RemoteAttempt{{Domain: "older-elastic", Lane: "default", State: "running", Capacity: 6, BaseCapacity: 2, Slots: []int{0}}}
	v = d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil)
	rows := hostSlotsByID(v.Hosts, "builder")
	if len(rows) != 5 || v.Active[0].Capacity != 4 {
		t.Fatal(rows, v.Active)
	}
	for i, row := range rows {
		if row.BaseCapacity != 0 || row.Capacity != 4 || row.Retired != (i == 4) {
			t.Fatal(row)
		}
	}
	if v.History[0].Slot != "default#4" || v.History[0].Capacity != 4 {
		t.Fatal(v.History)
	}
}

func TestLockViewDeclaredUndeclaredLaneRetirement(t *testing.T) {
	d, _, history, _ := lockHistoryFixture(t)
	idx := 1
	recordLockViewHistory(t, history, wslockhistory.Entry{Lane: "parallel", Capacity: 2, BaseCapacity: 1, SlotIndex: &idx})
	recordLockViewHistory(t, history, wslockhistory.Entry{Lane: "single", Capacity: 1})
	remote := wslockview.RemoteProfile{Profile: "builder", DeclaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: 1}}}
	for _, liveCapacity := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("liveCapacity=%d", liveCapacity), func(t *testing.T) {
			remote.Attempts = nil
			if liveCapacity > 0 {
				remote.Attempts = []wslockview.RemoteAttempt{
					{Domain: "live", Lane: "parallel", State: "running", Capacity: liveCapacity, Slots: []int{0}},
					{Domain: "live-single", Lane: "single", State: "running", Capacity: 1},
				}
			}
			v := d.locksView(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil)
			rows := hostSlotsByID(v.Hosts, "builder")
			if !reflect.DeepEqual(slotKeys(rows), []string{"default", "parallel#0", "parallel#1", "single"}) {
				t.Fatal(rows)
			}
			for _, row := range rows {
				idx := 0
				if row.SlotIndex != nil {
					idx = *row.SlotIndex
				}
				retired := row.Lane == "parallel" && idx >= liveCapacity || row.Lane == "single" && liveCapacity == 0
				if row.Retired != retired || row.Lane == "parallel" && (row.Capacity != 2 || row.BaseCapacity != 1) {
					t.Fatal(row)
				}
			}
		})
	}
}

func TestLockDeclaredMetricsTimelineSlotParity(t *testing.T) {
	d, _, history, _ := lockHistoryFixture(t)
	idx := 5
	recordLockViewHistory(t, history, wslockhistory.Entry{Lane: "lane", Capacity: 6, SlotIndex: &idx})
	a := metricsAttempt("live", "lane", 0, []int{0})
	a.Capacity = 6
	state := wslockview.State{Remote: []wslockview.RemoteProfile{{Profile: "builder",
		DeclaredLanes: map[string]wslock.DeclaredLane{"lane": {Capacity: 1}},
		Lanes:         []byte(`{"lane":{"capacity":6}}`),
		Attempts:      []wslockview.RemoteAttempt{{Domain: a.Domain, Lane: a.Lane, State: "running", Capacity: a.Capacity, Slot: a.Slot, Slots: a.Slots}},
	}}}
	v := d.locksView(state, nil)
	_, active := activeLockSlotLayout(state, d.cachedLocalLockLanes(), d.lockHistoryLaneCapacities())
	host := &lockMetricsHost{Slots: map[string]lockMetricsSlot{"lane#0": {AttemptID: a.Domain}}}
	normalizeRemoteMetricSlots("builder", host, active)
	rows := slotKeys(currentLockSlots(hostSlotsByID(v.Hosts, "builder")))
	if !reflect.DeepEqual(rows, []string{"lane"}) || len(active) != 1 || len(v.Active) != 1 ||
		active[0].Slot != "lane" || v.Active[0].Slot != "lane" || active[0].Capacity != 1 ||
		len(host.Slots) != 1 || host.Slots["lane"].AttemptID != a.Domain {
		t.Fatal(rows, active, v.Active, host.Slots)
	}
}
