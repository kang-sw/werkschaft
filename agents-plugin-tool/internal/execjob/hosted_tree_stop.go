package execjob

import (
	"errors"
	"sync"
)

// This file is the origin-aware seam a reversible session-tree stop uses
// instead of the all-origin close helpers (StopOwner/FenceOwner). The
// runner's side of the protocol:
//
//   - FenceAgentOwners(owners) first, with no runner/conversation locks
//     held by the caller beyond this call: admission of new agent-origin
//     jobs for those owners stops atomically with the snapshot, and a
//     launch already admitted but not yet started fails its start while
//     the fence stands. User-origin jobs of the same owners are untouched.
//   - For a safe-only check that loses, call only the returned release:
//     nothing was stopped and no notice was touched, so a deferred
//     completion or user-stop notice keeps its retry.
//   - For a hold-to-stop, call StopAgentOwner(owner) for every fenced
//     owner (even one whose snapshot counted no live job: a deferred
//     notice may owe a wake a live count no longer shows), again with no
//     runner/Lead locks held, then stop the processes, and only then
//     release. Releases lift only their own holds, so overlapping tree
//     stops and a concurrent close keep each other's fences.
//
// All waits here release h.mu: a completion notice's Notify, a user-stop
// notice's admission and an exclusive-wait reminder all run outside h.mu
// and may need it (through the runner's liveness reads) to record their
// outcome, so settling waits on their completion channels lock-free.

// agentFenceHold is one FenceAgentOwners call's hold on one owner.
type agentFenceHold struct{ owner string }

// Compile-time proof Hosted carries the runner's tree-stop seam.
var _ interface {
	FenceAgentOwners(owners []string) (live map[string]int, release func())
	StopAgentOwner(owner string) error
} = (*Hosted)(nil)

// agentFencedLocked reports whether any live tree-stop fence covers owner.
// h.mu is held.
func (h *Hosted) agentFencedLocked(owner string) bool {
	return len(h.agentFences[owner]) > 0
}

// finishDeliveringLocked closes the in-flight delivery's channel. h.mu held.
func (h *Hosted) finishDeliveringLocked(j *hostedJob) {
	j.delivering = false
	if j.deliveringC != nil {
		close(j.deliveringC)
		j.deliveringC = nil
	}
}

// liveAgentJobsLocked counts agent-origin jobs of owner that keep it live
// the way RunningAgentOwners counts them: not yet terminal (including
// admitted but unstarted), or terminal through their first notice attempt.
// Deferred retries past that first attempt do not count. The per-owner HUD
// index is the scan, never the whole job table. h.mu is held.
func (h *Hosted) liveAgentJobsLocked(owner string) int {
	bucket := h.hud.owners[owner]
	if bucket == nil {
		return 0
	}
	n := 0
	for _, j := range bucket.jobs {
		if j.origin != OriginUser && (!j.row.Terminal() || j.noticeHold) {
			n++
		}
	}
	return n
}

// agentStopRelevantLocked reports whether StopAgentOwner must stop or
// settle j: an agent-origin job still running, or ended with a wake still
// owed or in flight. h.mu is held.
func agentStopRelevantLocked(j *hostedJob) bool {
	if j.origin == OriginUser {
		return false
	}
	if !j.row.Terminal() {
		return true
	}
	if j.row.Notice == NoticePending || j.delivering || j.waitInFlight {
		return true
	}
	return j.userStopped && j.stopOwed &&
		(j.stopNotice == StopNoticeNone || j.stopNotice == StopNoticePending || j.stopNotice == StopNoticeFailed)
}

// agentJobsLocked snapshots owner's relevant agent-origin jobs from the
// per-owner HUD index. h.mu is held.
func (h *Hosted) agentJobsLocked(owner string) []*hostedJob {
	bucket := h.hud.owners[owner]
	if bucket == nil {
		return nil
	}
	var out []*hostedJob
	for _, j := range bucket.jobs {
		if agentStopRelevantLocked(j) {
			out = append(out, j)
		}
	}
	return out
}

// FenceAgentOwners fences owners against new agent-origin jobs and, in the
// same h.mu section, snapshots each owner's live agent jobs (the
// RunningAgentOwners count at that instant). The returned release lifts
// only this call's holds and is idempotent, so overlapping fences nest:
// releasing one leaves the others standing, and ownerFences (the close
// fence) is neither read as nor disturbed by an agent fence. A launch
// already admitted but unstarted fails its start while the fence stands;
// a user-origin launch for the same owner proceeds. Fencing alone stops
// nothing and touches no notice, so releasing after a lost safe-only
// check preserves every deferred retry.
func (h *Hosted) FenceAgentOwners(owners []string) (live map[string]int, release func()) {
	live = map[string]int{}
	if h == nil {
		return live, func() {}
	}
	var holds []*agentFenceHold
	h.mu.Lock()
	if h.agentFences == nil {
		h.agentFences = map[string][]*agentFenceHold{}
	}
	seen := map[string]bool{}
	for _, owner := range owners {
		if owner == "" || seen[owner] {
			continue
		}
		seen[owner] = true
		hold := &agentFenceHold{owner: owner}
		holds = append(holds, hold)
		h.agentFences[owner] = append(h.agentFences[owner], hold)
		if n := h.liveAgentJobsLocked(owner); n > 0 {
			live[owner] = n
		}
	}
	h.mu.Unlock()
	var once sync.Once
	return live, func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			for _, hold := range holds {
				list := h.agentFences[hold.owner]
				for i, have := range list {
					if have == hold {
						h.agentFences[hold.owner] = append(list[:i:i], list[i+1:]...)
						break
					}
				}
				if len(h.agentFences[hold.owner]) == 0 {
					delete(h.agentFences, hold.owner)
				}
			}
		})
	}
}

// StopAgentOwner stops owner's running agent-origin jobs and settles the
// wakes they owe, for a caller already holding this owner's agent fence.
// User-origin jobs of the same owner are neither stopped nor settled. It
// is a no-op (nil) for an owner with nothing relevant, which the caller
// still invokes so a deferred notice has its wake cancelled.
//
// Settling covers every wake path of an agent job: a pending completion
// notice (including one a natural exit left during the stop), its deferred
// retry, an in-flight completion Notify, a user-stop notice and its retry.
// Cancellation is recorded (suppressed/closed) only where admission had
// not landed; mail an in-flight Notify already admitted stays admitted
// with the session for its next turn. Once this returns, no retry timer,
// conversion publish or repeated stop can wake the owner for these jobs:
// the cancelled states are terminal. A job whose holder did not go is
// reported in the joined error and may still run; its suppress is lifted
// as it is settled, so its later natural completion wakes normally.
func (h *Hosted) StopAgentOwner(owner string) error {
	if h == nil || owner == "" {
		return nil
	}
	// Suppress first, atomically with the snapshot: from here no new
	// agent wake starts, and any delivery already in flight records
	// through the suppress checks in its outcome section.
	h.mu.Lock()
	jobs := h.agentJobsLocked(owner)
	for _, j := range jobs {
		j.wakeSuppressed = true
	}
	h.mu.Unlock()

	var errs []error
	for _, j := range jobs {
		h.mu.Lock()
		terminal := j.row.Terminal()
		h.mu.Unlock()
		if terminal {
			continue
		}
		if err := h.stop(j, stopByAgent); err != nil {
			errs = append(errs, err)
		}
	}
	for _, j := range jobs {
		h.settleAgentWake(j)
	}
	return errors.Join(errs...)
}

// settleAgentWake cancels j's owed agent wakes after its stop. It waits
// for in-flight admissions without holding h.mu (they record under it),
// then takes j.noticeMu -- the lock a user-stop admission holds across its
// Notify -- before mutating under h.mu, the same order that admission
// uses, so no admission starts between the wait and the cancellation: the
// suppress checks in the admission entries see wakeSuppressed until the
// final section below clears it atomically with the cancelled states.
func (h *Hosted) settleAgentWake(j *hostedJob) {
	for {
		h.mu.Lock()
		delivering, waiting := j.deliveringC, j.waitC
		if !j.delivering {
			delivering = nil
		}
		if !j.waitInFlight {
			waiting = nil
		}
		h.mu.Unlock()
		if delivering == nil && waiting == nil {
			break
		}
		if delivering != nil {
			<-delivering
		}
		if waiting != nil {
			<-waiting
		}
	}

	j.noticeMu.Lock()
	h.mu.Lock()
	changed := false
	if j.row.Notice == NoticePending {
		j.row.Notice = NoticeSuppressed
		changed = true
	}
	if j.userStopped && j.stopOwed &&
		(j.stopNotice == StopNoticeNone || j.stopNotice == StopNoticePending || j.stopNotice == StopNoticeFailed) {
		j.stopNotice = StopNoticeClosed
		j.stopOwed = false
		changed = true
	}
	released := h.releaseNoticeHoldLocked(j)
	// Atomic with the states above: a terminal job's wakes are now in
	// terminal states no entry point reopens, and a still-running job
	// (its stop failed) keeps its future natural completion wake.
	j.wakeSuppressed = false
	var row HostedJobRow
	var rev uint64
	if changed {
		row, rev = h.snapLocked(j)
	}
	h.mu.Unlock()
	j.noticeMu.Unlock()

	if changed {
		h.save(j, row, rev)
		h.hudChanged()
	} else if released {
		h.hudChanged()
	}
}
