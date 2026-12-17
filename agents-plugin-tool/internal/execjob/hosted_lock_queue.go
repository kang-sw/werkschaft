package execjob

import (
	"fmt"
	"strconv"
)

// LockQueueCounts describes visible jobs in one profile and effective lane,
// excluding the caller. Nil means the corresponding count is unknown. These
// totals include work beyond drain barriers and do not predict admission.
type LockQueueCounts struct {
	NonExclusiveActive *int
	NonExclusiveQueued *int
	ExclusiveAhead     *int
}

// ExclusiveWaitAdvice describes visible work for launch replies and periodic
// reminders. A missing count must stay distinct from an observed empty queue.
func (counts LockQueueCounts) ExclusiveWaitAdvice() string {
	count := func(n *int) string {
		if n == nil {
			return "unknown"
		}
		return strconv.Itoa(*n)
	}
	return fmt.Sprintf("non-exclusive active=%s, non-exclusive queued=%s, exclusive ahead=%s. "+
		"On upgraded queues, normal exclusive jobs can yield indefinitely to eligible non-exclusive jobs. "+
		"If you do not need full-machine isolation, use ws/exec.stop and rerun without exclusive: true.",
		count(counts.NonExclusiveActive), count(counts.NonExclusiveQueued), count(counts.ExclusiveAhead))
}

// LockQueueObservation joins the counts and waiting evidence from one cached
// projection. Only ObservedWaiting authorizes a periodic reminder. An absent
// or synthetic queued state and stale data after a refresh error do not.
// State and Position reflect the effective lane, including fallback. EnqueuedAt
// is the queue clock in Unix milliseconds, or zero when unavailable.
type LockQueueObservation struct {
	Counts          LockQueueCounts
	State           string
	Position        int
	ObservedWaiting bool
	EnqueuedAt      int64
}

// LockQueueSource optionally extends LockProjector with a memory-only read.
// The caller passes the hosted row's requested lane. The projector resolves
// fallback using the matching domain and profile without refreshing.
type LockQueueSource interface {
	CachedLockQueue(profile, lane, domain string) LockQueueObservation
}
