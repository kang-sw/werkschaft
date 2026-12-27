package wsdashboard

import (
	"reflect"
	"testing"
	"time"
)

const (
	profileTestMiB  = uint64(1) << 20
	profileTestBase = 300 * profileTestMiB
)

// profileDetectorRig drives a detector on a fake wall clock and records what
// the writer accepted. busy refuses every offer.
type profileDetectorRig struct {
	d        *profileDetector
	start    int64
	busy     bool
	offered  []profileReason
	accepted []profileRequest
}

func newProfileDetectorRig() *profileDetectorRig {
	at := time.Unix(1700000000, 0)
	return &profileDetectorRig{d: newProfileDetector(at), start: at.UnixMilli()}
}

// tick judges one valid sample at an offset from the start and returns the
// reasons accepted on it.
func (r *profileDetectorRig) tick(at time.Duration, rss, gc uint64) []profileReason {
	return r.sample(profileTick{TS: r.start + at.Milliseconds(), RSSBytes: rss, RSSValid: true, GCCyclesTotal: gc})
}

func (r *profileDetectorRig) sample(t profileTick) []profileReason {
	r.offered = nil
	var out []profileReason
	r.d.tick(t, func(req profileRequest) bool {
		r.offered = append(r.offered, req.Reason)
		if r.busy {
			return false
		}
		r.accepted = append(r.accepted, req)
		out = append(out, req.Reason)
		return true
	})
	return out
}

func (r *profileDetectorRig) last() profileRequest { return r.accepted[len(r.accepted)-1] }

func wantProfileReasons(t *testing.T, what string, got []profileReason, want ...profileReason) {
	t.Helper()
	if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: captures=%v want=%v", what, got, want)
	}
}

func TestProfileDetectorStepThreshold(t *testing.T) {
	const limit = profileTestBase + 200*profileTestMiB
	type point struct {
		at  time.Duration
		rss uint64
	}
	for _, tc := range []struct {
		name string
		prev []point
		at   time.Duration
		rss  uint64
		want bool
	}{
		{"exactly 200 MiB", []point{{0, profileTestBase}}, 5 * time.Second, limit, false},
		{"one byte above", []point{{0, profileTestBase}}, 5 * time.Second, limit + 1, true},
		{"empty window", nil, 5 * time.Second, limit * 10, false},
		{"rise over three samples", []point{{0, profileTestBase}, {5 * time.Second, profileTestBase + 90*profileTestMiB}, {10 * time.Second, profileTestBase + 180*profileTestMiB}}, 15 * time.Second, limit + 1, true},
		{"minimum left the three samples", []point{{0, profileTestBase}, {5 * time.Second, profileTestBase + 60*profileTestMiB}, {10 * time.Second, profileTestBase + 120*profileTestMiB}, {15 * time.Second, profileTestBase + 180*profileTestMiB}}, 20 * time.Second, limit + 50*profileTestMiB, false},
		{"sample 30 s old", []point{{0, profileTestBase}}, 30 * time.Second, limit + 1, true},
		{"jump across a longer gap", []point{{0, profileTestBase}}, 30*time.Second + time.Millisecond, limit * 10, false},
		{"sample newer than now", []point{{time.Hour, profileTestBase}}, 5 * time.Second, limit * 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newProfileDetectorRig()
			for _, p := range tc.prev {
				r.d.window = append(r.d.window, profileRSSPoint{TS: r.start + p.at.Milliseconds(), RSSBytes: p.rss})
			}
			if len(r.d.window) > profileWindowSamples {
				// Go through tick, which owns the eviction.
				r.d.window = r.d.window[:0]
				for _, p := range tc.prev {
					wantProfileReasons(t, "slow rise", r.tick(p.at, p.rss, 1))
				}
			}
			got := len(r.tick(tc.at, tc.rss, 1)) == 1
			if got != tc.want {
				t.Fatalf("step=%v want=%v", got, tc.want)
			}
		})
	}
}

func TestProfileDetectorOneTickBurst(t *testing.T) {
	r := newProfileDetectorRig()
	wantProfileReasons(t, "idle", r.tick(0, profileTestBase, 1))
	wantProfileReasons(t, "burst", r.tick(5*time.Second, 2*profileTestBase, 1), profileStep)
	wantProfileReasons(t, "fallen back", r.tick(10*time.Second, profileTestBase, 1))
	got := r.accepted[0]
	want := profileRequest{Reason: profileStep, TriggerTS: r.start + 5000, TriggerGCCycles: 1, RSSDeltaBytes: int64(profileTestBase),
		RSSWindow: []profileRSSPoint{{r.start, profileTestBase}, {r.start + 5000, 2 * profileTestBase}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("request=%+v want=%+v", got, want)
	}
}

func TestProfileDetectorInvalidRSS(t *testing.T) {
	r := newProfileDetectorRig()
	r.tick(0, profileTestBase, 1)
	// A failed read reports 0: it neither triggers nor becomes the minimum.
	wantProfileReasons(t, "zero sample", r.sample(profileTick{TS: r.start + 5000, GCCyclesTotal: 1}))
	wantProfileReasons(t, "after zero", r.tick(10*time.Second, profileTestBase+200*profileTestMiB, 1))
	wantProfileReasons(t, "step", r.tick(15*time.Second, 2*profileTestBase, 1), profileStep)
	// A follow-up needs no valid RSS.
	r.sample(profileTick{TS: r.start + 20000, GCCyclesTotal: 2})
	wantProfileReasons(t, "follow-up", r.sample(profileTick{TS: r.start + 25000, GCCyclesTotal: 3}), profileFollowUp)
	if got := r.last(); got.RSSDeltaBytes != 0 || len(got.RSSWindow) != 3 || got.RSSWindow[2].TS != r.start+15000 {
		t.Fatalf("invalid current sample in request: %+v", got)
	}
	// Nor does a baseline, whose window is then empty but present.
	wantProfileReasons(t, "baseline", r.sample(profileTick{TS: r.start + 300000, GCCyclesTotal: 2}), profileBaseline)
	if got := r.last(); got.RSSWindow == nil || len(got.RSSWindow) != 0 || got.RSSDeltaBytes != 0 {
		t.Fatalf("baseline request: %+v", got)
	}
}

func TestProfileDetectorCooldown(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after time.Duration
		want  bool
	}{
		{"4:59.999", 5*time.Minute - time.Millisecond, false},
		{"5:00", 5 * time.Minute, true},
		{"clock moved back", -time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newProfileDetectorRig()
			r.d.baselineDueTS = r.start + time.Hour.Milliseconds()
			r.tick(0, profileTestBase, 1)
			wantProfileReasons(t, "first", r.tick(5*time.Second, 2*profileTestBase, 1), profileStep)
			at := 5*time.Second + tc.after
			r.tick(at-5*time.Second, profileTestBase, 1)
			if got := len(r.tick(at, 2*profileTestBase, 1)) == 1; got != tc.want {
				t.Fatalf("second step=%v want=%v", got, tc.want)
			}
			// A suppressed trigger is not a drop.
			if r.d.dropped != 0 {
				t.Fatalf("dropped=%d", r.d.dropped)
			}
		})
	}
}

func TestProfileDetectorFollowUpAndBaselineStartNoCooldown(t *testing.T) {
	r := newProfileDetectorRig()
	r.tick(290*time.Second, profileTestBase, 1)
	wantProfileReasons(t, "baseline", r.tick(300*time.Second, profileTestBase, 1), profileBaseline)
	wantProfileReasons(t, "step after baseline", r.tick(305*time.Second, 2*profileTestBase, 1), profileStep)
	wantProfileReasons(t, "follow-up", r.tick(600*time.Second, profileTestBase, 3), profileFollowUp)
	wantProfileReasons(t, "step after follow-up", r.tick(605*time.Second, 2*profileTestBase, 3), profileStep)
}

func TestProfileDetectorRefusedStep(t *testing.T) {
	r := newProfileDetectorRig()
	r.tick(0, profileTestBase, 1)
	r.busy = true
	r.tick(5*time.Second, 2*profileTestBase, 1)
	wantProfileReasons(t, "first refusal", r.offered, profileStep)
	r.tick(10*time.Second, 2*profileTestBase, 2)
	// No cooldown and no armed follow-up came from the refusal.
	wantProfileReasons(t, "second refusal", r.offered, profileStep)
	if r.d.followUp.armed {
		t.Fatal("a refused step armed a follow-up")
	}
	r.busy = false
	wantProfileReasons(t, "accepted", r.tick(15*time.Second, 2*profileTestBase, 2), profileStep)
	if got := r.last(); got.DroppedTriggers != 2 || got.TriggerTS != r.start+15000 || got.TriggerGCCycles != 2 {
		t.Fatalf("accepted request=%+v", got)
	}
	r.tick(20*time.Second, 2*profileTestBase, 3)
	wantProfileReasons(t, "follow-up", r.tick(25*time.Second, 2*profileTestBase, 4), profileFollowUp)
	if got := r.last(); got.DroppedTriggers != 0 {
		t.Fatalf("count not reset: %+v", got)
	}
}

func TestProfileDetectorBaselineCarriesDrops(t *testing.T) {
	r := newProfileDetectorRig()
	r.tick(290*time.Second, profileTestBase, 1)
	r.busy = true
	r.tick(295*time.Second, 2*profileTestBase, 1)
	r.busy = false
	wantProfileReasons(t, "baseline", r.tick(300*time.Second, profileTestBase, 1), profileBaseline)
	if got := r.last(); got.DroppedTriggers != 1 || r.d.dropped != 0 {
		t.Fatalf("request=%+v left=%d", got, r.d.dropped)
	}
}

func TestProfileDetectorFollowUpTiming(t *testing.T) {
	r := newProfileDetectorRig()
	r.tick(0, profileTestBase, 7)
	wantProfileReasons(t, "step", r.tick(5*time.Second, 2*profileTestBase, 7), profileStep)
	wantProfileReasons(t, "no GC yet", r.tick(10*time.Second, 2*profileTestBase, 7))
	// The profile published by the first GC does not hold the step yet.
	wantProfileReasons(t, "first GC", r.tick(15*time.Second, 2*profileTestBase, 8))
	wantProfileReasons(t, "tick after the first GC", r.tick(20*time.Second, 2*profileTestBase, 8))
	r.busy = true
	r.tick(25*time.Second, 2*profileTestBase, 9)
	wantProfileReasons(t, "refused on the second GC", r.offered, profileFollowUp)
	r.busy = false
	wantProfileReasons(t, "still armed", r.tick(30*time.Second, 2*profileTestBase, 9), profileFollowUp)
	if got := r.last(); got.TriggerTS != r.start+5000 || got.TriggerGCCycles != 7 || got.DroppedTriggers != 0 {
		t.Fatalf("follow-up=%+v", got)
	}
	for i := 7; i < 20; i++ {
		wantProfileReasons(t, "only once", r.tick(time.Duration(i)*5*time.Second, 2*profileTestBase, uint64(i+10)))
	}

	// An allocation burst can run several GCs within one tick.
	r = newProfileDetectorRig()
	r.tick(0, profileTestBase, 7)
	wantProfileReasons(t, "step", r.tick(5*time.Second, 2*profileTestBase, 7), profileStep)
	wantProfileReasons(t, "count jumped past the second GC", r.tick(10*time.Second, 2*profileTestBase, 12), profileFollowUp)
	wantProfileReasons(t, "no second follow-up", r.tick(15*time.Second, 2*profileTestBase, 13))
}

func TestProfileDetectorNewerStepReplacesFollowUp(t *testing.T) {
	r := newProfileDetectorRig()
	r.d.baselineDueTS = r.start + time.Hour.Milliseconds()
	r.tick(0, profileTestBase, 1)
	wantProfileReasons(t, "first step", r.tick(5*time.Second, 2*profileTestBase, 1), profileStep)
	r.tick(300*time.Second, profileTestBase, 2)
	// The follow-up and a newer step are due on the same tick.
	wantProfileReasons(t, "newer step", r.tick(305*time.Second, 2*profileTestBase, 3), profileStep)
	wantProfileReasons(t, "old follow-up gone", r.tick(310*time.Second, 2*profileTestBase, 4))
	wantProfileReasons(t, "new follow-up", r.tick(315*time.Second, 2*profileTestBase, 5), profileFollowUp)
	if got := r.last(); got.TriggerTS != r.start+305000 || got.TriggerGCCycles != 3 {
		t.Fatalf("follow-up=%+v", got)
	}
}

func TestProfileDetectorOfferOrder(t *testing.T) {
	r := newProfileDetectorRig()
	r.tick(0, profileTestBase, 1)
	r.tick(5*time.Second, 2*profileTestBase, 1)
	r.tick(300*time.Second-time.Millisecond, profileTestBase, 2)
	r.busy = true
	r.tick(305*time.Second, 2*profileTestBase, 3)
	wantProfileReasons(t, "all due", r.offered, profileStep, profileFollowUp, profileBaseline)
}

func TestProfileDetectorBaselineGrid(t *testing.T) {
	r := newProfileDetectorRig()
	idle := func(at time.Duration) []profileReason { return r.tick(at, profileTestBase, 1) }
	const minute = time.Minute
	wantProfileReasons(t, "before 5 min", idle(5*minute-time.Millisecond))
	wantProfileReasons(t, "5 min", idle(5*minute), profileBaseline)
	wantProfileReasons(t, "not again", idle(65*minute-time.Millisecond))
	// A refusal keeps the baseline due and does not shift the grid.
	r.busy = true
	idle(65 * minute)
	wantProfileReasons(t, "refused", r.offered, profileBaseline)
	r.busy = false
	wantProfileReasons(t, "retried", idle(65*minute+5*time.Second), profileBaseline)
	wantProfileReasons(t, "grid kept", idle(125*minute-time.Millisecond))
	wantProfileReasons(t, "125 min", idle(125*minute), profileBaseline)
	// A host sleep over several grid points, waking exactly on one.
	wantProfileReasons(t, "after sleep", idle(425*minute), profileBaseline)
	wantProfileReasons(t, "one only", idle(425*minute+5*time.Second))
	wantProfileReasons(t, "before next", idle(485*minute-time.Millisecond))
	wantProfileReasons(t, "next grid point", idle(485*minute), profileBaseline)
	if got := r.last(); got.Reason != profileBaseline || got.TriggerTS != 0 || got.TriggerGCCycles != 0 {
		t.Fatalf("baseline=%+v", got)
	}
}
