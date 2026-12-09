package wsdashboard

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func TestLockMetricsExternalActiveIdentitySlotsAndFreshness(t *testing.T) {
	d, c, p := metricsSlotFixture(t)
	d.SetLockProfiles([]string{"builder"})
	// Wake Domain, rather than exec_id, is the local view's remote attempt ID.
	p.state.Remote = []wslockview.RemoteProfile{{Profile: "builder", Attempts: []wslockview.RemoteAttempt{
		{Domain: "known", Lane: "parallel", State: "running", ExecID: "different-exec-id",
			Capacity: 3, Slot: 0, Slots: []int{0}},
	}}}
	lanes := map[string]wslock.Snapshot{"parallel": {Capacity: 3, Attempts: []wslock.Attempt{
		{ID: "known", Phase: "held", Liveness: wslock.Alive, Capacity: 3, Slot: 0, Slots: []int{0}},
		{ID: "external", Phase: "held", Identity: wslock.Identity{PID: 321}, Liveness: wslock.Alive,
			Suspected: true, Capacity: 3, Slot: 2, Slots: []int{2}, Priority: wslock.PriorityUser},
		{ID: "waiting", Phase: "waiting", Liveness: wslock.Alive},
		{ID: "dead", Phase: "held", Liveness: wslock.Dead},
		{ID: "done", Phase: "done", Liveness: wslock.Alive},
	}}}
	raw, err := json.Marshal(lanes)
	if err != nil {
		t.Fatal(err)
	}
	body := LockTelemetryBody{Profile: "builder", Frame: wslockremote.TelemetryFrame{Lanes: raw,
		Slots: []wslockremote.TelemetrySlot{
			{Lane: "parallel", Attempt: "known", Capacity: 3, Slot: 0},
			{Lane: "parallel", Attempt: "external", Capacity: 3, Slot: 2},
		}}}
	if !d.lockMetrics.ingestRemote(body) {
		t.Fatal("ingest failed")
	}
	first := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if len(first.ExternalActive) != 1 {
		t.Fatalf("external = %+v", first.ExternalActive)
	}
	got := first.ExternalActive[0]
	if got.AttemptID != "external" || got.HostID != "builder" || got.Profile != "builder" ||
		got.Lane != "parallel" || got.Slot != "parallel#2" || got.SlotIndex == nil || *got.SlotIndex != 2 ||
		!reflect.DeepEqual(got.Slots, []int{2}) || got.Capacity != 3 || got.Priority != wslock.PriorityUser ||
		got.State != "running" || got.PID != 321 || got.Liveness != "alive" || !got.Suspected || !got.External ||
		got.SessionAddress != "" || got.SessionPath != nil || got.ExecID != "" || got.Cancelable || got.CanFence {
		t.Fatalf("item = %+v", got)
	}
	if !first.Slots["parallel#2"].External || first.Slots["parallel#0"].External {
		t.Fatal(first.Slots)
	}
	entry := d.lockMetrics.hosts["builder"]
	// Corrupting raw bytes after receipt demonstrates polls use the decoded
	// snapshot, including cache misses, rather than decoding Lanes again.
	entry.lanes = json.RawMessage("{")
	c.advance(time.Second)
	second := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if !reflect.DeepEqual(first.ExternalActive, second.ExternalActive) {
		t.Fatal("poll decoded raw Lanes again", second)
	}
	// Once a local wake catches up, dedup and slot external flags follow it.
	p.state.Remote[0].Attempts = append(p.state.Remote[0].Attempts, wslockview.RemoteAttempt{
		Domain: "external", Lane: "parallel", State: "running", Capacity: 3, Slot: 2, Slots: []int{2},
	})
	c.advance(time.Second)
	known := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if len(known.ExternalActive) != 0 || known.Slots["parallel#2"].External || !first.Slots["parallel#2"].External {
		t.Fatal("wake changed previous answer or retained external overlay", known)
	}
	p.state.Remote = nil
	c.advance(14 * time.Second)
	stale := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if len(stale.ExternalActive) != 0 || len(stale.Slots) != 0 || len(stale.Series) != 1 {
		t.Fatalf("stale = %+v", stale)
	}
	// New invalid Lanes clears the old decoded result.
	body.Frame.Lanes = json.RawMessage("{")
	d.lockMetrics.ingestRemote(body)
	if host := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]; len(host.ExternalActive) != 0 {
		t.Fatal("malformed frame retained prior external locks", host)
	}
}

func TestLockMetricsExternalSingleExclusiveAndUnknownLiveness(t *testing.T) {
	d, _ := telemetryFixture(t)
	lanes := map[string]wslock.Snapshot{
		"single": {Capacity: 1, Attempts: []wslock.Attempt{{ID: "single", Phase: "held", Liveness: wslock.Unknown}}},
		"wide":   {Capacity: 3, Attempts: []wslock.Attempt{{ID: "wide", Phase: "held", Liveness: wslock.Alive, Exclusive: true}}},
	}
	raw, err := json.Marshal(lanes)
	if err != nil {
		t.Fatal(err)
	}
	d.lockMetrics.ingestRemote(LockTelemetryBody{Profile: "builder", Frame: wslockremote.TelemetryFrame{Lanes: raw}})
	host := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if len(host.ExternalActive) != 2 {
		t.Fatal(host)
	}
	single, wide := host.ExternalActive[0], host.ExternalActive[1]
	if single.Slot != "single" || single.SlotIndex != nil || single.Liveness != "unknown" ||
		wide.Slot != "wide#0" || wide.SlotIndex == nil || *wide.SlotIndex != 0 || !wide.Exclusive ||
		!reflect.DeepEqual(wide.Slots, []int{0, 1, 2}) {
		t.Fatal(single, wide)
	}
}
