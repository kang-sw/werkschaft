package wsdashboard

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func TestLockLayoutDeclaredCapOverridesEveryInflationSource(t *testing.T) {
	for _, tc := range []struct {
		name      string
		capacity  int
		slot      int
		slots     []int
		exclusive bool
		count     int
		queued    bool
		want      int
	}{
		{name: "idle", capacity: 2, want: 2},
		{name: "legacy attempt", capacity: 2, count: 1, slots: []int{0}, want: 2},
		{name: "sparse placement", capacity: 2, count: 1, slot: 4, slots: []int{4}, want: 5},
		{name: "exclusive slots are not placements", capacity: 2, count: 1, slots: lockSlotRange(6), exclusive: true, want: 2},
		{name: "concurrent count", capacity: 2, count: 3, want: 3},
		{name: "queued placement ignored", capacity: 2, count: 1, slot: 5, slots: []int{5}, queued: true, want: 2},
		{name: "minimum", capacity: 0, want: 1},
		{name: "maximum", capacity: wslock.MaxLaneSlots + 1, want: wslock.MaxLaneSlots},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote := wslockview.RemoteProfile{Profile: "builder",
				DeclaredLanes: map[string]wslock.DeclaredLane{"parallel": {Capacity: tc.capacity}},
				Lanes:         []byte(`{"parallel":{"capacity":6}}`)}
			for i := 0; i < tc.count; i++ {
				a := metricsAttempt(uuid.NewString(), "parallel", tc.slot, tc.slots)
				state := "running"
				if tc.queued {
					state = "queued"
				}
				remote.Attempts = append(remote.Attempts, wslockview.RemoteAttempt{Domain: a.Domain, Lane: a.Lane,
					State: state, Capacity: 6, Slot: a.Slot, Slots: a.Slots, Exclusive: tc.exclusive})
			}
			layout, active := activeLockSlotLayout(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil,
				map[string]map[string]int{"builder": {"parallel": 6}})
			if got := layout.capacities["builder"]["parallel"]; got != tc.want {
				t.Fatalf("capacity = %d, want %d", got, tc.want)
			}
			if baseline, applies := layout.remoteBaseline("builder", "parallel"); !applies || baseline != tc.want {
				t.Fatal("declared active rows retired", baseline, applies)
			}
			for _, a := range active {
				if a.Capacity != tc.want {
					t.Fatal(a)
				}
			}
			if tc.queued && len(active) != 0 {
				t.Fatal("queued attempt active", active)
			}
		})
	}
}

func TestLockLayoutRemoteCurrentExcludesHistoryAndNormalizes(t *testing.T) {
	remote := wslockview.RemoteProfile{Profile: "builder",
		DeclaredLanes: map[string]wslock.DeclaredLane{"parallel": {Capacity: 2}},
		Lanes:         []byte(`{"snapshot":{"capacity":2}}`),
		Attempts: []wslockview.RemoteAttempt{
			{Domain: "old", Lane: "PaRaLlEl", State: "running", Capacity: 6, Slots: []int{0}},
			{Domain: "one", Lane: "gone", State: "running", Capacity: 1},
			{Domain: "two", Lane: "gone", State: "running", Capacity: 1},
			{Domain: "three", Lane: "gone", State: "running", Capacity: 1},
			{Domain: "indexed", Lane: "indexed", State: "running", Capacity: 1, Slot: 4},
		}}
	layout, _ := activeLockSlotLayout(wslockview.State{Remote: []wslockview.RemoteProfile{remote}}, nil,
		map[string]map[string]int{"builder": {"PaRaLlEl": 7, "gone": 7, "snapshot": 7, "history-only": 7, "indexed": 7}})
	for lane, want := range map[string]int{"PaRaLlEl": 2, "gone": 3, "Gone": 3, "snapshot": 2, "history-only": 0, "indexed": 5} {
		if baseline, applies := layout.remoteBaseline("builder", lane); !applies || baseline != want {
			t.Fatalf("%s baseline = %d/%t, want %d/true", lane, baseline, applies, want)
		}
		if lane != "Gone" && layout.capacities["builder"][lane] != 7 && lane != "PaRaLlEl" {
			t.Fatal("undeclared history capacity lost", lane, layout.capacities)
		}
	}
	if layout.capacities["builder"]["PaRaLlEl"] != 2 {
		t.Fatal("normalized declaration not applied", layout.capacities)
	}
	remote.DeclaredLanes["other"] = wslock.DeclaredLane{Capacity: 4}
	delete(remote.DeclaredLanes, "parallel")
	if _, ok := layout.declared["builder"]["parallel"]; !ok || len(layout.declared["builder"]) != 1 {
		t.Fatal("layout did not copy declaration", layout.declared)
	}
	legacy, _ := activeLockSlotLayout(wslockview.State{Remote: []wslockview.RemoteProfile{{Profile: "older-worker"}}}, nil,
		map[string]map[string]int{"older-worker": {"parallel": 7}})
	if baseline, applies := legacy.remoteBaseline("older-worker", "parallel"); applies || baseline != 0 || legacy.capacities["older-worker"]["parallel"] != 7 {
		t.Fatal("legacy baseline changed", baseline, applies, legacy.capacities)
	}
}

func TestLockMetricsHistoryCapacityCacheRevisionAndIsolation(t *testing.T) {
	d, _, history, _ := lockHistoryFixture(t)
	add := func(capacity int) {
		t.Helper()
		if _, _, err := history.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "parallel",
			Capacity: capacity, Outcome: wslock.OutcomePass, FinishedAt: time.Now().UnixMilli()}); err != nil {
			t.Fatal(err)
		}
	}
	add(2)
	first := d.lockHistoryLaneCapacities()
	if first["local"]["parallel"] != 2 {
		t.Fatal(first)
	}
	// Unchanged history must not re-clone entries or rebuild metadata on polls.
	if allocs := testing.AllocsPerRun(10, func() { d.lockHistoryLaneCapacities() }); allocs != 0 {
		t.Fatalf("unchanged capacity cache allocated %g times per poll", allocs)
	}
	add(3)
	second := d.lockHistoryLaneCapacities()
	if second["local"]["parallel"] != 3 || first["local"]["parallel"] != 2 {
		t.Fatal("revision did not replace isolated capacity metadata", first, second)
	}
	state := wslockview.State{Lanes: []wslockview.Lane{{Name: "parallel", Capacity: 1,
		Holders: []wslockview.Attempt{metricsAttempt("active", "parallel", 0, nil)}}}}
	view := d.locksView(state, nil)
	_, active := activeLockSlotLayout(state, d.cachedLocalLockLanes(), second)
	if len(view.Active) != 1 || len(active) != 1 || active[0].Slot != "parallel#0" ||
		view.Active[0].Slot != active[0].Slot || active[0].Capacity != 3 {
		t.Fatal("local historical capacity placement mismatch", view.Active, active)
	}
	fresh, err := wslockhistory.Open(filepath.Join(t.TempDir(), wslockhistory.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	d.SetLockHistory(fresh)
	empty := d.lockHistoryLaneCapacities()
	if len(empty) != 0 || second["local"]["parallel"] != 3 {
		t.Fatal("fresh store retained capacity or mutated earlier metadata", empty, second)
	}
	d.SetLockHistory(nil)
	if got := d.lockHistoryLaneCapacities(); got != nil {
		t.Fatal("unbound history retained capacity", got)
	}
}
