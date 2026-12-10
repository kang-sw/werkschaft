package wslockremote

import (
	"sync"
	"time"
)

type adaptiveDirection struct {
	tier                CompressionTier
	lastSeen            time.Time
	bps, wait, ratio    float64
	seeded, ratioSeeded bool
	offStreak           int
}
type adaptiveProfile struct {
	lastSeen   time.Time
	directions [2]adaptiveDirection
}

// AdaptiveController retains only a bounded RAM working set, independently per direction.
type AdaptiveController struct {
	mu          sync.Mutex
	now         func() time.Time
	maxProfiles int
	profiles    map[string]*adaptiveProfile
}

func NewAdaptiveController(now func() time.Time, maxProfiles int) *AdaptiveController {
	if now == nil {
		now = time.Now
	}
	if maxProfiles <= 0 {
		maxProfiles = 64
	}
	return &AdaptiveController{now: now, maxProfiles: maxProfiles, profiles: make(map[string]*adaptiveProfile)}
}
func adaptiveIndex(direction string) int {
	if direction == DirectionDownload {
		return 1
	}
	return 0
}
func (c *AdaptiveController) tier(profile, direction string, now time.Time) CompressionTier {
	p := c.profiles[profile]
	if p == nil {
		return TierFastest
	}
	d := &p.directions[adaptiveIndex(direction)]
	if !d.seeded || now.Sub(d.lastSeen) >= AdaptiveIdleTTL {
		return TierFastest
	}
	return d.tier
}
func (c *AdaptiveController) Tier(profile, direction string) CompressionTier {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tier(profile, direction, c.now())
}
func smooth(old, sample float64, seeded bool) float64 {
	if !seeded {
		return sample
	}
	return old*(1-AdaptiveAlpha) + sample*AdaptiveAlpha
}
func (c *AdaptiveController) Observe(profile, direction string, s TransferStats, compressed bool) CompressionTier {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if s.WireBytes < QualifyingWireBytes || s.WireIONs <= 0 || s.StreamNs <= 0 {
		return c.tier(profile, direction, now)
	}
	p := c.profiles[profile]
	if p == nil {
		if len(c.profiles) >= c.maxProfiles {
			var oldest string
			var seen time.Time
			first := true
			for name, v := range c.profiles {
				if first || v.lastSeen.Before(seen) {
					oldest, seen, first = name, v.lastSeen, false
				}
			}
			delete(c.profiles, oldest)
		}
		p = &adaptiveProfile{}
		c.profiles[profile] = p
	}
	d := &p.directions[adaptiveIndex(direction)]
	if !d.seeded || now.Sub(d.lastSeen) >= AdaptiveIdleTTL {
		*d = adaptiveDirection{tier: TierFastest}
	}
	wait := float64(s.WireIONs) / float64(s.StreamNs)
	if wait > 1 {
		wait = 1
	}
	if wait < 0 {
		wait = 0
	}
	d.bps = smooth(d.bps, float64(s.WireBytes)*1e9/float64(s.WireIONs), d.seeded)
	d.wait = smooth(d.wait, wait, d.seeded)
	d.seeded = true
	if compressed && s.RawBytes > 0 {
		d.ratio = smooth(d.ratio, float64(s.WireBytes)/float64(s.RawBytes), d.ratioSeeded)
		d.ratioSeeded = true
	}
	// Ratio gates only 1->2 and 2->3: off transfers cannot seed it, and
	// downshifts must remain possible even for incompressible data.
	// A remote CPU-bound tar_pull sender spends little time writing the wire,
	// so its low wait prevents a slow encoder from ratcheting compression up.
	switch d.tier {
	case TierOff:
		if d.bps < 120e6 {
			d.tier = TierFastest
		}
	case TierFastest:
		// Check off first so the two-sample escape has priority over upshifts.
		if d.bps > 200e6 && d.wait < .25 {
			d.offStreak++
		} else {
			d.offStreak = 0
		}
		if d.offStreak >= 2 {
			d.tier = TierOff
			d.offStreak = 0
		} else if d.bps < 25e6 && d.wait > .60 && d.ratioSeeded && d.ratio < .90 {
			d.tier = TierDefault
		}
	case TierDefault:
		if d.bps > 45e6 || d.wait < .35 {
			d.tier = TierFastest
		} else if d.bps < 5e6 && d.wait > .70 && d.ratioSeeded && d.ratio < .85 {
			d.tier = TierBetter
		}
	case TierBetter:
		if d.bps > 10e6 || d.wait < .45 {
			d.tier = TierDefault
		}
	}
	d.lastSeen = now
	p.lastSeen = now
	return d.tier
}

type adaptiveTuner struct {
	controller *AdaptiveController
	profile    string
}

func (c *AdaptiveController) Tuner(profile string) TransferTuner { return adaptiveTuner{c, profile} }
func (t adaptiveTuner) Tier(direction string) CompressionTier {
	return t.controller.Tier(t.profile, direction)
}
func (t adaptiveTuner) Observe(direction string, s TransferStats, compressed bool) {
	t.controller.Observe(t.profile, direction, s, compressed)
}
