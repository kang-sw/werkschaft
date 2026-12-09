package wslock

import (
	"sort"
	"time"
)

// Usage unavailability reasons reported in UsageReading.Unavailable.
const (
	UsageAccessDenied = "access_denied"
	UsageNoHandle     = "no_handle"
	UsageJobBreakaway = "job_breakaway"
	UsageUnsupported  = "unsupported_os"
)

// UsageReading is one attempt's live resource counters, read only from the
// domain handle its Lock already holds. CPU, ReadBytes, and WriteBytes are
// cumulative (callers take deltas and re-baseline when a counter decreases);
// MemBytes is the instantaneous summed working set (Windows) or resident set
// (Linux) over the attempt's live processes. Breakaway marks partial metrics
// because helpers may escape job accounting. Unavailable explains a reading
// with no usable counters.
type UsageReading struct {
	Attempt     string
	CPU         time.Duration
	ReadBytes   uint64
	WriteBytes  uint64
	MemBytes    uint64
	Procs       int
	Breakaway   bool
	Unavailable string
}

type usagePeer struct {
	attempt string
	domain  Domain
}

// ReadUsage samples only cached peers, without refreshing, fencing, or touching
// lock records. Linux membership uses one /proc enumeration for the whole call;
// callers must request it only on demand, never on the idle host sampler.
// A concurrently removed peer may be omitted or report UsageNoHandle.
func ReadUsage(locks []*Lock) []UsageReading {
	return readCachedUsage(locks, "", true)
}

// ReadUsageOf samples only the named attempt's cached domains. Filtering before
// OS queries limits Linux per-process reads to that attempt's session. An empty
// or absent attempt returns no readings; ReadUsage retains all-attempt sampling.
func ReadUsageOf(locks []*Lock, attempt string) []UsageReading {
	return readCachedUsage(locks, attempt, false)
}

func readCachedUsage(locks []*Lock, attempt string, all bool) []UsageReading {
	var peers []usagePeer
	for _, l := range locks {
		if l == nil {
			continue
		}
		l.peersMu.Lock()
		for id, p := range l.peers {
			if !all && (attempt == "" || id != attempt) {
				continue
			}
			peers = append(peers, usagePeer{attempt: id, domain: p.domain})
		}
		l.peersMu.Unlock()
	}
	// Never hold peersMu across OS queries: removal closes domains only after
	// releasing peersMu, and each platform guards its own handle lifetime.
	sort.Slice(peers, func(i, j int) bool { return peers[i].attempt < peers[j].attempt })
	readings := make([]UsageReading, len(peers))
	for i, p := range peers {
		readings[i].Attempt = p.attempt
		if p.domain == nil {
			readings[i].Unavailable = UsageNoHandle
		}
	}
	readUsage(peers, readings)
	return readings
}
