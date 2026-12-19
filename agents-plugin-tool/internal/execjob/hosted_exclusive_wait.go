package execjob

import (
	"fmt"
	"strconv"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
)

const exclusiveWaitInterval = 30 * time.Minute

// Keep only the identity and clock needed outside h.mu. An exec ID can be
// reused after eviction, so compare the job pointer as well as its domain.
type exclusiveWaitCandidate struct {
	job                              *hostedJob
	id, owner, profile, lane, domain string
	gen                              uint64
	startedAt                        int64
}

func (h *Hosted) exclusiveWaitCandidateLocked(j *hostedJob) exclusiveWaitCandidate {
	r := &j.row
	if !h.started || h.closed || h.jobs[r.ID] != j || h.ownerFences[r.Owner] ||
		j.wakeSuppressed || (j.origin != OriginUser && h.agentFencedLocked(r.Owner)) ||
		j.starting || j.recovering || j.publishing || j.stopping || j.stopAttempt != nil ||
		r.Terminal() || r.LockDomain == "" || !r.LockExclusive || r.LockPriority == wslock.PriorityUser ||
		r.PayloadPID != 0 || r.LockOutcome != "" || r.RemoteCleanupState != "" {
		return exclusiveWaitCandidate{}
	}
	return exclusiveWaitCandidate{
		job: j, id: r.ID, owner: r.Owner, gen: r.Gen, startedAt: r.StartedAt,
		profile: r.LockProfile, lane: r.LockLane, domain: r.LockDomain,
	}
}

// One timer covers new jobs, deferred deliveries and missing observations.
// Shorten the next check to land on the earliest original queue boundary.
func (h *Hosted) runExclusiveWaitSweep() {
	delay := h.sweepExclusiveWait()
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.cancelWaitSweep = h.opts.DeadlineAfter(delay, h.runExclusiveWaitSweep)
	}
}

func (c exclusiveWaitCandidate) elapsed(now time.Time, queue LockQueueObservation) time.Duration {
	start := queue.EnqueuedAt
	if start <= 0 {
		start = c.startedAt
	}
	if start <= 0 {
		return 0
	}
	return max(0, now.Sub(time.UnixMilli(start)))
}

// sweepExclusiveWait checks only active jobs and hands off each due notice
// independently. Close fences both the cache reads and the delivery workers.
func (h *Hosted) sweepExclusiveWait() time.Duration {
	next := noticeRetryEvery
	source, ok := h.opts.Locks.(LockQueueSource)
	h.mu.Lock()
	if !ok || !h.started || h.closed {
		h.mu.Unlock()
		return next
	}
	h.background.Add(1)
	defer h.background.Done()
	var candidates []exclusiveWaitCandidate
	for _, j := range h.hud.active {
		if c := h.exclusiveWaitCandidateLocked(j); c.job != nil && !j.waitInFlight {
			candidates = append(candidates, c)
		}
	}
	h.mu.Unlock()

	for _, c := range candidates {
		queue := source.CachedLockQueue(c.profile, c.lane, c.domain)
		elapsed := c.elapsed(h.opts.Now(), queue)
		next = min(next, exclusiveWaitInterval-elapsed%exclusiveWaitInterval)
		if elapsed < exclusiveWaitInterval || !queue.ObservedWaiting || queue.State != "queued" {
			continue
		}
		j := c.job
		h.mu.Lock()
		if !j.waitInFlight && int(elapsed/exclusiveWaitInterval) > j.waitStep && h.exclusiveWaitCandidateLocked(j) == c {
			j.waitInFlight = true
			j.waitC = make(chan struct{})
			h.background.Add(1)
			go h.notifyExclusiveWait(c, source)
		}
		h.mu.Unlock()
	}
	return next
}

func (h *Hosted) notifyExclusiveWait(c exclusiveWaitCandidate, source LockQueueSource) {
	defer h.background.Done()
	j := c.job
	var settled int
	defer func() {
		h.mu.Lock()
		j.waitInFlight = false
		if j.waitC != nil {
			close(j.waitC)
			j.waitC = nil
		}
		if settled > 0 {
			j.waitStep = settled
		}
		h.mu.Unlock()
	}()

	owner, err := h.opts.Sessions.Owner(c.owner)
	if err != nil || owner.ID != c.owner || owner.Gen != c.gen {
		return
	}
	// Owner resolution may block. Re-read the observation and coalesce to
	// the latest whole interval, even when this worker crossed a boundary.
	queue := source.CachedLockQueue(c.profile, c.lane, c.domain)
	if !queue.ObservedWaiting || queue.State != "queued" {
		return
	}
	elapsed := c.elapsed(h.opts.Now(), queue)
	step := int(elapsed / exclusiveWaitInterval)
	event := "exec:" + c.id + ":exclusive-wait-nudge:" + strconv.Itoa(step)
	text := fmt.Sprintf("[ws exec] %s is still queued after %dm. %s", c.id, elapsed/time.Minute, queue.Counts.ExclusiveWaitAdvice())
	h.mu.Lock()
	due := step > j.waitStep && h.exclusiveWaitCandidateLocked(j) == c
	h.mu.Unlock()
	if !due {
		return
	}
	out, err := h.opts.Sessions.Notify(c.owner, c.gen, event, text)
	if err != nil {
		h.logf("exclusive wait reminder for %s: %v", c.id, err)
		return
	}
	switch out {
	case NoticeAccepted, NoticeDuplicate, NoticeDropped:
		settled = step
	}
}
