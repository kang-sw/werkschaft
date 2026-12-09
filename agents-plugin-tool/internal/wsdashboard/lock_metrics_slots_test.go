package wsdashboard

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
)

type metricsFakeProjection struct {
	state        wslockview.State
	readings     []wslock.UsageReading
	states, uses int
}

func (p *metricsFakeProjection) CachedState() (wslockview.State, error) {
	p.states++
	return p.state, nil
}
func (p *metricsFakeProjection) Usage() []wslock.UsageReading { p.uses++; return p.readings }

func metricsSlotFixture(t *testing.T) (*Daemon, *metricsFakeClock, *metricsFakeProjection) {
	t.Helper()
	d, _, c := metricsFixture(t)
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	d.SetLockService(wakeLockService{p})
	fake := &metricsFakeProjection{}
	d.lockMetrics.projection = func(got *wslockview.Projector) lockMetricsProjector {
		if got != p {
			t.Fatal("wrong service projector")
		}
		return fake
	}
	return d, c, fake
}
func metricsAttempt(id, lane string, slot int, slots []int) wslockview.Attempt {
	return wslockview.Attempt{Domain: id, Lane: lane, Attempt: wslock.Attempt{ID: id, Liveness: wslock.Alive, Slot: slot, Slots: slots}}
}

func TestLockMetricsSlotsUseViewKeysAndJoinAttempts(t *testing.T) {
	d, c, p := metricsSlotFixture(t)
	a, b := metricsAttempt("a", "parallel", 0, []int{0}), metricsAttempt("b", "parallel", 1, []int{1})
	multi := metricsAttempt("multi", "exclusive", 0, []int{0, 1, 2})
	multi.Exclusive = true
	p.state.Lanes = []wslockview.Lane{
		{Name: "parallel", Capacity: 2, Holders: []wslockview.Attempt{a, b}},
		{Name: "exclusive", Capacity: 3, Holders: []wslockview.Attempt{multi}},
		{Name: "missing", Capacity: 1, Holders: []wslockview.Attempt{metricsAttempt("missing", "missing", 0, nil)}},
		{Name: "waiting", Capacity: 1, Waiters: []wslockview.Attempt{metricsAttempt("queued", "waiting", 0, nil)}},
	}
	p.readings = []wslock.UsageReading{
		{Attempt: "a", CPU: time.Second, ReadBytes: 10, WriteBytes: 20, MemBytes: 123, Procs: 2},
		{Attempt: "b", Unavailable: wslock.UsageAccessDenied},
		{Attempt: "multi", CPU: time.Second, ReadBytes: 10, WriteBytes: 20, Breakaway: true, Unavailable: wslock.UsageJobBreakaway},
		{Attempt: "unrelated", MemBytes: 999999},
	}
	profiles := []string{"builder"}
	d.lockProfiles.Store(&profiles)
	expected := d.locksView(p.state, nil)
	first := metricsAnswer(t, d, "?scope=modal").Hosts["local"]
	if len(first.Slots) != 4 {
		t.Fatalf("slots = %+v", first.Slots)
	}
	keys := map[string]bool{}
	for _, h := range expected.Hosts {
		if h.ID == "local" {
			for _, slot := range h.Slots {
				keys[slot.Key] = true
			}
		}
	}
	for _, a := range expected.Active {
		got, ok := first.Slots[a.Slot]
		if !ok || !keys[a.Slot] || got.AttemptID != a.AttemptID {
			t.Fatalf("slot mismatch for %+v: %+v", a, first.Slots)
		}
	}
	if first.Slots["parallel#0"].MemBytes != 123 || first.Slots["parallel#0"].Procs != 2 || first.Slots["parallel#1"].UnavailableReason != "access_denied" || first.Slots["missing"].UnavailableReason != "no_handle" || !first.Slots["exclusive#0"].Breakaway || first.Slots["exclusive#0"].UnavailableReason != "job_breakaway" {
		t.Fatal(first.Slots)
	}
	for _, key := range []string{"exclusive#1", "exclusive#2", "waiting"} {
		if _, ok := first.Slots[key]; ok {
			t.Fatal("duplicated/queued slot", key)
		}
	}
	metricsAnswer(t, d, "?scope=modal")
	if p.states != 1 || p.uses != 1 {
		t.Fatalf("cache accessed projection: %+v", p)
	}
	c.advance(time.Second)
	p.readings[0].CPU += 1500 * time.Millisecond
	p.readings[0].ReadBytes += 100
	p.readings[0].WriteBytes += 200
	second := metricsAnswer(t, d, "?scope=modal").Hosts["local"].Slots["parallel#0"]
	if second.CPUPct != 150 || second.IOReadBps != 100 || second.IOWriteBps != 200 {
		t.Fatal(second)
	}
	if p.uses != 2 || p.states != 2 {
		t.Fatalf("modal calls = %+v", p)
	}
	// Cache entries own their maps; later samples must not mutate prior answers.
	if first.Slots["parallel#0"].CPUPct != 0 {
		t.Fatal("cached slot mutated")
	}
	p.state.Lanes = nil
	c.advance(time.Second)
	empty := metricsAnswer(t, d, "?scope=modal").Hosts["local"]
	if len(empty.Slots) != 0 || p.uses != 2 {
		t.Fatal("sampled usage with no local holders")
	}
	// The empty current attempt set drops every old baseline.
	p.state.Lanes = []wslockview.Lane{{Name: "parallel", Capacity: 2, Holders: []wslockview.Attempt{a}}}
	c.advance(time.Second)
	if got := metricsAnswer(t, d, "?scope=modal").Hosts["local"].Slots["parallel#0"].CPUPct; got != 0 {
		t.Fatal("retained removed attempt baseline", got)
	}
}

func TestLockMetricsNoLocalActiveDoesNotReadUsage(t *testing.T) {
	d, c, p := metricsSlotFixture(t)
	p.state.Lanes = []wslockview.Lane{{Name: "waiting", Waiters: []wslockview.Attempt{metricsAttempt("wait", "waiting", 0, nil)}}}
	p.state.Remote = []wslockview.RemoteProfile{{Profile: "builder", Attempts: []wslockview.RemoteAttempt{{Domain: "remote", Lane: "parallel", State: "running"}}}}
	if got := metricsAnswer(t, d, "?scope=modal").Hosts["local"].Slots; len(got) != 0 || p.uses != 0 {
		t.Fatal(got, p.uses)
	}
	// No service and no projector both leave the host available.
	for _, svc := range []LockService{nil, wakeLockService{}} {
		d.SetLockService(svc)
		c.advance(time.Second)
		got := metricsAnswer(t, d, "?scope=modal")
		if got.Local.Status != "ok" || got.Hosts["local"].Slots == nil || len(got.Hosts["local"].Slots) != 0 {
			t.Fatal(got)
		}
	}
}

func TestLockMetricsLeavesLocksResponseUnchanged(t *testing.T) {
	root := t.TempDir()
	holder, _ := publishDashboardHolder(t, root, "heavy")
	p, err := wslockview.New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	d, _, _ := metricsFixture(t)
	// This fixture exercises the default single-slot profile, independent of
	// the developer machine's configured heavy-lane capacity.
	d.localLockLanes.profilePath = func() (string, error) { return "", nil }
	d.SetLockService(wakeLockService{p})
	before := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:123", "")
	if before.Code != 200 {
		t.Fatal(before.Code, before.Body.String())
	}
	rev := p.Revision()
	for _, scope := range []string{"?scope=pill", "?scope=modal"} {
		metricsAnswer(t, d, scope)
	}
	after := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:123", "")
	if !reflect.DeepEqual(before.Body.Bytes(), after.Body.Bytes()) || rev != p.Revision() {
		t.Fatalf("metrics changed locks: %s -> %s", before.Body.String(), after.Body.String())
	}
	got := metricsAnswer(t, d, "?scope=modal").Hosts["local"].Slots["heavy"]
	if got.AttemptID != holder.Identity().Domain {
		t.Fatal("real projector usage join failed", got)
	}
}
