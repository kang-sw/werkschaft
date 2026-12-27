package wslockview

import "github.com/kang-sw/devenv/internal/wslock"

// CongestionScore rates how congested a race_group candidate's host lane is;
// a lower score keeps the candidate in a tie-break (decision (7571)=a). It is
// pure over a State snapshot, so callers holding a coordinator lock can use a
// cached projection without file I/O.
//
// The score is (occupied + queued attempts) / capacity on the lane:
//   - profile "" reads the local lane in s.Lanes: holders plus waiters over
//     the lane's observed capacity.
//   - a remote profile reads its s.Remote attempts on that lane (every
//     listed attempt is live: queued, syncing, running or fetching) over the
//     host's declared lane capacity when known, else the largest capacity an
//     attempt's wake reported.
//
// Missing telemetry is neutral, never excluding (decision (7573)=a): an
// unobserved local lane or remote profile has no known load and scores 0
// like an idle lane, and an unknown capacity counts as 1. The candidate's own
// attempt is part of its lane's load on every host alike, so it does not
// skew the comparison.
func CongestionScore(s State, profile, lane string) float64 {
	if normalized, err := wslock.NormalizeLane(lane); err == nil {
		lane = normalized
	}
	if profile == "" {
		for _, l := range s.Lanes {
			if l.Name == lane {
				return congestionRatio(len(l.Holders)+len(l.Waiters), l.Capacity)
			}
		}
		return 0
	}
	for _, rp := range s.Remote {
		if rp.Profile != profile {
			continue
		}
		load, capacity := 0, 0
		for _, a := range rp.Attempts {
			if !sameLane(a.Lane, lane) {
				continue
			}
			load++
			if a.Capacity > capacity {
				capacity = a.Capacity
			}
		}
		if declared, ok := rp.DeclaredLanes[lane]; ok && rp.CapacityKnown && declared.Capacity > 0 &&
			(declared.CapacityKnown == nil || *declared.CapacityKnown) {
			capacity = declared.Capacity
		}
		return congestionRatio(load, capacity)
	}
	return 0
}

// sameLane compares an attempt's recorded lane with a canonical lane name.
func sameLane(recorded, canonical string) bool {
	if normalized, err := wslock.NormalizeLane(recorded); err == nil {
		recorded = normalized
	}
	return recorded == canonical
}

func congestionRatio(load, capacity int) float64 {
	if capacity < 1 {
		capacity = 1
	}
	return float64(load) / float64(capacity)
}
