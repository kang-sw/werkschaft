package wslockremote

import (
	"sync"
	"testing"
	"time"
)

func adaptiveSample(bps, wait, ratio float64) TransferStats {
	const wire = 1000000
	ns := float64(wire) * 1e9 / bps
	return TransferStats{WireBytes: wire, RawBytes: int64(wire / ratio), WireIONs: int64(ns), StreamNs: int64(ns / wait)}
}
func TestAdaptiveLadderAndDirections(t *testing.T) {
	c := NewAdaptiveController(func() time.Time { return time.Unix(0, 0) }, 2)
	if c.Tier("x", DirectionUpload) != TierFastest || len(c.profiles) != 0 {
		t.Fatal("cold read allocated")
	}
	slow := adaptiveSample(1e6, .9, .5)
	for _, want := range []CompressionTier{TierDefault, TierBetter} {
		if got := c.Observe("x", DirectionUpload, slow, true); got != want {
			t.Fatal(got, want)
		}
	}
	for i := 0; i < 20; i++ {
		c.Observe("x", DirectionDownload, adaptiveSample(1e6, .1, .5), true)
	}
	if c.Tier("x", DirectionDownload) != TierFastest {
		t.Fatal("remote CPU ratcheted")
	}
	for i := 0; i < 20; i++ {
		c.Observe("x", DirectionUpload, adaptiveSample(1e6, .1, .5), true)
	}
	if c.Tier("x", DirectionUpload) != TierFastest {
		t.Fatal("CPU did not downshift")
	}
}
func TestAdaptiveRatioGuard(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		c := NewAdaptiveController(nil, 1)
		for i := 0; i < 10; i++ {
			if got := c.Observe("x", DirectionUpload, adaptiveSample(1e6, .9, .95), compressed); got != TierFastest {
				t.Fatal("ratio guard", got)
			}
		}
	}
	c := NewAdaptiveController(nil, 1)
	c.Observe("x", DirectionUpload, adaptiveSample(1e6, .9, .5), true)
	before := c.profiles["x"].directions[0].ratio
	c.Observe("x", DirectionUpload, adaptiveSample(1e6, .9, 1), false)
	if c.profiles["x"].directions[0].ratio != before {
		t.Fatal("raw sample updated ratio")
	}
}
func TestAdaptiveOffStreakAndRecovery(t *testing.T) {
	c := NewAdaptiveController(nil, 1)
	fast := adaptiveSample(300e6, .1, 1)
	if c.Observe("x", DirectionUpload, fast, false) != TierFastest {
		t.Fatal("single fast disabled")
	}
	if c.Observe("x", DirectionUpload, fast, false) != TierOff {
		t.Fatal("second fast did not disable")
	}
	for i := 0; i < 20; i++ {
		c.Observe("x", DirectionUpload, adaptiveSample(1e6, .9, 1), false)
	}
	if c.Tier("x", DirectionUpload) != TierFastest {
		t.Fatal("off stranded")
	}
	c = NewAdaptiveController(nil, 1)
	c.Observe("x", DirectionUpload, fast, false)
	c.Observe("x", DirectionUpload, adaptiveSample(1e6, .9, 1), false)
	if c.profiles["x"].directions[0].offStreak != 0 {
		t.Fatal("streak did not reset")
	}
}
func TestAdaptiveTTLQualificationAndEviction(t *testing.T) {
	now := time.Unix(0, 0)
	c := NewAdaptiveController(func() time.Time { return now }, 2)
	for _, s := range []TransferStats{{}, {WireBytes: QualifyingWireBytes, StreamNs: 1}, {WireBytes: QualifyingWireBytes, WireIONs: 1}} {
		c.Observe("absent", DirectionUpload, s, true)
	}
	if len(c.profiles) != 0 {
		t.Fatal("nonqualifying allocated")
	}
	slow := adaptiveSample(1e6, .9, .5)
	c.Observe("a", DirectionUpload, slow, true)
	saved := c.profiles["a"].directions[0]
	now = now.Add(AdaptiveIdleTTL)
	if c.Tier("a", DirectionUpload) != TierFastest || c.profiles["a"].directions[0] != saved {
		t.Fatal("idle read mutated")
	}
	c.Observe("a", DirectionUpload, TransferStats{}, true)
	if c.profiles["a"].lastSeen != saved.lastSeen {
		t.Fatal("ignored sample refreshed")
	}
	if c.Observe("a", DirectionUpload, slow, true) != TierDefault {
		t.Fatal("TTL not reset")
	}
	now = now.Add(time.Second)
	c.Observe("b", DirectionUpload, slow, true)
	now = now.Add(time.Second)
	c.Observe("c", DirectionUpload, slow, true)
	if len(c.profiles) != 2 || c.profiles["a"] != nil {
		t.Fatal("eviction")
	}
}
func TestAdaptiveConcurrent(t *testing.T) {
	c := NewAdaptiveController(func() time.Time { return time.Unix(0, 0) }, 2)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tuner := c.Tuner("x")
			for j := 0; j < 30; j++ {
				tuner.Observe(DirectionUpload, adaptiveSample(1e6, .9, .5), true)
				tuner.Tier(DirectionDownload)
			}
		}()
	}
	wg.Wait()
}
