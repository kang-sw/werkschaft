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
