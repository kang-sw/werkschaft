package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func TestLockMetricsRemoteCapacityReductionUsesProjectedSlot(t *testing.T) {
	d, p, history, _ := lockHistoryFixture(t)
	c := newMetricsFakeClock()
	d.lockMetrics = newLockMetricsManager(&metricsFakeSampler{}, c.clock())
	t.Cleanup(d.lockMetrics.close)
	d.SetLockProfiles([]string{"builder"})
	old := uuid.NewString()
	if _, _, err := history.Record(wslockhistory.Entry{AttemptID: old, HostID: "builder", Lane: "parallel",
		Capacity: 2, Outcome: wslock.OutcomePass, FinishedAt: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	p.Track(id, execjob.LockMeta{ExecID: "remote", Lane: "parallel", Profile: "builder"})
	if w := releaseLockWake(t, d, fmt.Sprintf(`{"domain":%q,"lane":"parallel","profile":"builder","event":"running","remote":{"state":"running","capacity":1,"slot":0}}`, id)); w.Code != 204 {
		t.Fatalf("wake: %d %s", w.Code, w.Body.String())
	}
	w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	var view locksView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Active) != 1 {
		t.Fatalf("locks: %d %s", w.Code, w.Body.String())
	}
	if view.Active[0].Slot != "parallel#0" {
		t.Fatal("missing historical capacity", view.Active)
	}
	body := LockTelemetryBody{Profile: "builder", Frame: wslockremote.TelemetryFrame{
		Slots: []wslockremote.TelemetrySlot{{Lane: "parallel", Attempt: id, Capacity: 1, MemBytes: 123}},
	}}
	sendTelemetry(t, d, body)
	first := d.lockMetrics.sample(d, lockMetricsScopeModal, time.Hour).Hosts["builder"]
	if len(first.Slots) != 1 || first.Slots[view.Active[0].Slot].AttemptID != id || first.Slots[view.Active[0].Slot].MemBytes != 123 {
		t.Fatalf("metrics keys do not match locks: %+v / %+v", view.Active, first.Slots)
	}
	// A frame-derived identity remains available for unprojected work.
	body.Frame.Slots = append(body.Frame.Slots, wslockremote.TelemetrySlot{Lane: "external", Attempt: "external", Capacity: 1})
	sendTelemetry(t, d, body)
	if got := metricsAnswer(t, d, "?scope=modal").Hosts["builder"].Slots; got["external"].AttemptID != "external" || len(first.Slots) != 1 {
		t.Fatal("fallback lost or earlier answer mutated", got, first.Slots)
	}
}

func TestLockMetricsModalNeverRefreshesProfileFiles(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprint("expired=", expired), func(t *testing.T) {
			d, p, history, root := lockHistoryFixture(t)
			_, _ = publishDashboardHolder(t, root, "heavy")
			c := newMetricsFakeClock()
			d.lockMetrics = newLockMetricsManager(&metricsFakeSampler{}, c.clock())
			t.Cleanup(d.lockMetrics.close)
			s, err := p.State()
			if err != nil {
				t.Fatal(err)
			}
			// The cold case has no cached configuration; the live lane supplies
			// its capacity. The expired case retains the last configured capacity.
			if expired {
				d.localLockLanes.lanes = map[string]int{"default": 1, "heavy": 3}
				d.localLockLanes.valid = true
				d.localLockLanes.expires = c.now().Add(-time.Second)
			}
			profileOps := 0
			d.localLockLanes.profilePath = func() (string, error) {
				profileOps++
				return "must-not-open", nil
			}
			d.localLockLanes.loadProfile = func(string) (wslock.Profile, string) {
				profileOps++
				return wslock.Profile{}, ""
			}
			rootBefore, laneBefore := p.CountFileIO()
			historyBefore := history.Ops()
			for i := 0; i < 3; i++ {
				metricsAnswer(t, d, "?scope=modal")
				c.advance(time.Second)
			}
			rootAfter, laneAfter := p.CountFileIO()
			if profileOps != 0 || rootBefore != rootAfter || laneBefore != laneAfter || historyBefore != history.Ops() {
				t.Fatalf("modal file operations: profile=%d root=%d->%d lane=%+v->%+v history=%d->%d", profileOps, rootBefore, rootAfter, laneBefore, laneAfter, historyBefore, history.Ops())
			}
			// Compare with the normal locks projection using the same configured
			// capacity, after the zero-I/O measurement.
			d.localLockLanes.valid = true
			d.localLockLanes.expires = time.Now().Add(time.Hour)
			expected := d.locksView(s, nil)
			for _, item := range expected.Active {
				slot := metricsAnswer(t, d, "?scope=modal").Hosts["local"].Slots[item.Slot]
				if slot.AttemptID != item.AttemptID {
					t.Fatalf("slot mismatch: %+v / %+v", item, slot)
				}
			}
			t.Log("modal profile, projector, history file operations: 0")
		})
	}
}

func TestLockMetricsRemoteFramesAndWindowQueriesReuseLocalSample(t *testing.T) {
	d, c, p := metricsSlotFixture(t)
	d.endpoint.Token = "secret"
	d.SetLockProfiles([]string{"builder"})
	p.state.Lanes = []wslockview.Lane{{Name: "heavy", Capacity: 1, Holders: []wslockview.Attempt{
		metricsAttempt("local", "heavy", 0, nil),
	}}}
	p.readings = []wslock.UsageReading{{Attempt: "local", MemBytes: 123, CPU: time.Second}}
	sampler := d.lockMetrics.sampler.(*metricsFakeSampler)
	first := d.lockMetrics.sample(d, lockMetricsScopeModal, 15*time.Minute)
	for i, window := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour, 15 * time.Minute} {
		c.advance(200 * time.Millisecond)
		body := telemetryBody()
		body.Frame.Host.CPUPct = float64(50 + i)
		sendTelemetry(t, d, body)
		got := d.lockMetrics.sample(d, lockMetricsScopeModal, window)
		if got.Hosts["builder"].CPUPct != float64(50+i) || got.Hosts["local"].Slots["heavy"].MemBytes != 123 {
			t.Fatalf("overlay not refreshed: %+v", got.Hosts)
		}
		if len(sampler.calls()) != 1 || p.uses != 1 {
			t.Fatalf("local sample repeated inside 1s: host=%v usage=%d", sampler.calls(), p.uses)
		}
		if !got.Hosts["local"].SampledAt.Equal(*first.Hosts["local"].SampledAt) {
			t.Fatal("local sampled_at changed within reuse period")
		}
	}
	// A pure window switch also shares the same measurement snapshot.
	d.lockMetrics.sample(d, lockMetricsScopeModal, time.Hour)
	if len(sampler.calls()) != 1 || p.uses != 1 {
		t.Fatal("window switch resampled local metrics", sampler.calls(), p.uses)
	}
	c.advance(200 * time.Millisecond)
	d.lockMetrics.sample(d, lockMetricsScopeModal, time.Hour)
	if len(sampler.calls()) != 2 || p.uses != 2 {
		t.Fatal("local measurement did not expire at 1s", sampler.calls(), p.uses)
	}
}

func TestLockMetricsWindowChangesReuseLocalSample(t *testing.T) {
	d, c, p := metricsSlotFixture(t)
	p.state.Lanes = []wslockview.Lane{{Name: "heavy", Capacity: 1, Holders: []wslockview.Attempt{
		metricsAttempt("local", "heavy", 0, nil),
	}}}
	p.readings = []wslock.UsageReading{{Attempt: "local", MemBytes: 123}}
	sampler := d.lockMetrics.sampler.(*metricsFakeSampler)
	for _, window := range []time.Duration{15 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour} {
		got := d.lockMetrics.sample(d, lockMetricsScopeModal, window)
		if got.Hosts["local"].Slots["heavy"].MemBytes != 123 || p.uses != 1 || len(sampler.calls()) != 1 {
			t.Fatal("window change resampled local OS or process usage", got.Hosts["local"], sampler.calls(), p.uses)
		}
		c.advance(200 * time.Millisecond)
	}
}
