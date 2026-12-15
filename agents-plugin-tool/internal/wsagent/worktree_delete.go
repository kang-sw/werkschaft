package wsagent

import (
	"context"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// SessionExecution separates ownership (including parked sessions) from work
// that can hold a checkout. This is a memory-only interactive lookup.
func (r *Runner) SessionExecution(id string) (owned, running bool) {
	v, ok := r.liveOwners.Load(id)
	if !ok {
		return false, false
	}
	c, ok := v.(*conv)
	if !ok {
		return true, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed && !c.rec.handedOff(), c.proc != nil || c.starting || c.turn || c.bgTasks != 0 || c.rec.HolderID != "" || r.execLive(c.rec.ReplyID) > 0
}

// DeleteIdleWorktree reserves against new bindings and holds each resident
// execution lock across removal. Starts either publish starting first (busy),
// or see the release fence before acquiring their execution lock. A failed
// removal leaves every conversation open and unfenced. remove must be a bounded
// filesystem operation and must never re-enter runner APIs.
func (r *Runner) DeleteIdleWorktree(path string, remove func() error) (bool, error) {
	target := canonicalWorktreePath(path)
	lock, err := wsgit.WorktreeReleaseLock(context.Background(), nil, target)
	if err != nil {
		return false, err
	}
	unlockReservation, ok, err := lockWorktreeDeletion(lock.Path())
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil
	}
	defer unlockReservation()
	// Serialize temporary owner fences with explicit close/revive, which use
	// the same non-counted fences. No conversation lock is held while taking
	// the hosted store lock: job admission consults conversation state first.
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	convs := r.boundConvs(target)
	var ids []string
	for _, c := range convs {
		r.atParkBoundary("deleteSnapshot", c)
		rec := c.record()
		if !c.closedOrParked.Load() && !rec.handedOff() {
			ids = append(ids, rec.ReplyID)
		}
	}
	r.fenceExec(ids)
	removed := false
	defer func() {
		if !removed {
			for _, id := range ids {
				r.unfenceExec(id)
			}
		}
	}()
	// Read the source after fencing, rather than trusting the asynchronous
	// count notification. A job admitted before its fence must be visible.
	counts := map[string]int{}
	if jobs := r.execJobs(); jobs != nil {
		counts = jobs.RunningOwners()
	}
	researchCounts := r.webResearchRunningOwners()
	for _, id := range ids {
		if counts[id] > 0 || researchCounts[id] > 0 || r.execLive(id) > 0 {
			return true, nil
		}
	}

	// Pins survive unlocked sibling rehydration. Keep one count per incarnation
	// and balance it even after removal; releasedCheckout then prevents parking.
	pinned := make(map[*conv]bool)
	defer func() {
		for c := range pinned {
			c.mu.Lock()
			c.noPark--
			c.mu.Unlock()
		}
	}()
	fenced := make(map[string]bool)
	for _, id := range ids {
		fenced[id] = true
	}
	for i := range convs {
		for retries := 0; ; retries++ {
			c := convs[i]
			c.mu.Lock()
			id := c.rec.ReplyID
			owner, exists := r.liveOwners.Load(id)
			// A different live wake wins even if our pointer has parked out.
			if (exists && owner != c && owner != parkedOwnerSentinel) || (!exists && !c.closed) {
				c.mu.Unlock()
				return true, nil
			}
			if c.parkedOut || owner == parkedOwnerSentinel {
				gen := c.parkedGen
				c.mu.Unlock()
				r.atParkBoundary("deleteRetry", c)
				if retries >= maxParkRetries {
					return false, fmt.Errorf("worktree owner unavailable during deletion: %s", id)
				}
				select {
				case <-r.quit:
					return false, fmt.Errorf("worktree owner unavailable during deletion: %s", id)
				default:
				}
				// Claim only this loop's handoff; a competing wake, including
				// one that parks again, must retain its checkout.
				next := r.unparkIfGen(id, gen)
				if next == nil {
					r.mu.Lock()
					closing := r.closing
					r.mu.Unlock()
					select {
					case <-r.quit:
						closing = true
					default:
					}
					if closing {
						return false, fmt.Errorf("worktree owner unavailable during deletion: %s", id)
					}
					return true, nil
				}
				convs[i] = next
				// Hosted store locks must be taken outside every c.mu.
				if !fenced[id] {
					r.fenceExec([]string{id})
					ids = append(ids, id)
					fenced[id] = true
				}
				if jobs := r.execJobs(); jobs != nil {
					counts = jobs.RunningOwners()
				}
				researchCounts = r.webResearchRunningOwners()
				if counts[id] > 0 || researchCounts[id] > 0 || r.execLive(id) > 0 {
					return true, nil
				}
				continue
			}
			if !pinned[c] {
				c.noPark++
				pinned[c] = true
			}
			c.mu.Unlock()
			break
		}
	}
	locked := 0
	unlock := func() {
		for locked > 0 {
			locked--
			convs[locked].mu.Unlock()
		}
	}
	defer unlock()
	for _, c := range convs {
		c.mu.Lock()
		locked++
		owner, exists := r.liveOwners.Load(c.rec.ReplyID)
		if (exists && owner != c && owner != parkedOwnerSentinel) || (!exists && !c.closed) {
			return true, nil
		}
		if c.parkedOut || owner == parkedOwnerSentinel {
			return false, fmt.Errorf("worktree owner parked despite deletion pin: %s", c.rec.ReplyID)
		}
		if c.quitting || c.proc != nil || c.starting || c.turn || c.bgTasks != 0 || c.rec.HolderID != "" || r.execLive(c.rec.ReplyID) > 0 {
			return true, nil
		}
	}
	select {
	case <-r.quit:
		return false, fmt.Errorf("runner stopped during worktree deletion")
	default:
	}
	if err := remove(); err != nil {
		return false, err
	}
	removed = true
	at := r.opts.Now()
	r.noteCheckoutRelease(target, at)
	for _, c := range convs {
		c.releasedCheckout = target
		c.deletionReleased.Store(true)
		c.noPark--
		delete(pinned, c)
	}
	unlock()
	// The admin directory (and its durable marker) was removed by Git. Persist
	// closure on each record, including leads, before registration purge.
	for i, candidate := range convs {
		r.atParkBoundary("deleteClose", candidate)
		current := candidate
		for retries := 0; ; retries++ {
			// Bind a fresh variable for the asynchronous callback: a timed-out
			// request can execute after this iteration has returned.
			c := current
			if c.closedMirror.Load() {
				break
			}
			accepted, timedOut, closeErr := waitForWorktreeClose(c.reqs, c.done, r.opts.Timer, func() error {
				c.closeDeletedWorktree(target)
				return nil
			})
			if timedOut {
				// An accepted callback still owns its close after the caller
				// leaves. Only queue requests the loops haven't received.
				if !accepted {
					c.signalWorktreeClose(target)
				}
				for _, sibling := range convs[i+1:] {
					sibling.signalWorktreeClose(target)
				}
				return false, closeErr
			}
			if !accepted && c.isParkedOut() {
				current = r.retryUnpark(candidate.id, retries)
				if current == nil {
					return false, fmt.Errorf("deleted worktree owner unavailable for closure: %s", candidate.id)
				}
				continue
			}
			break
		}
	}
	return false, nil
}

// A pending close already covers this binding. Never wait for a loop or
// take its locks once the synchronous deadline has expired.
func (c *conv) signalWorktreeClose(target string) {
	if c.closedMirror.Load() {
		return
	}
	select {
	case c.worktreeCloseC <- target:
	default:
	}
}

const worktreeClosePersistAttempts = 3

// Both synchronous and queued closes run on the loop. Report a failed
// write here even if the caller has already left. The open binding stays
// fenced until a later explicit close or recovery.
func (c *conv) closeDeletedWorktree(target string) {
	defer c.syncLoopBusy()
	if c.deletionCloseConsumed {
		return
	}
	c.deletionCloseConsumed = true
	if c.closed || c.rec.handedOff() {
		return
	}
	if err := c.closeDeadBindingWithAttempts(checkoutReleasedRefusal(target), worktreeClosePersistAttempts); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: close deleted worktree session after %d attempts: %v\n", c.id, worktreeClosePersistAttempts, err)
	}
}

// waitForWorktreeClose bounds both admission to a conversation loop and the
// completion report from the accepted close request. The timer is shared so a
// request accepted near the deadline cannot receive a fresh completion budget.
func waitForWorktreeClose(reqs chan<- func(), done <-chan struct{}, timer func(time.Duration) (<-chan time.Time, func()), closeFn func() error) (accepted, timedOut bool, closeErr error) {
	result := make(chan error, 1)
	closeConv := func() { result <- closeFn() }
	timerC, stopTimer := timer(5 * time.Second)
	defer stopTimer()
	select {
	case reqs <- closeConv:
		accepted = true
	case <-done:
		return false, false, nil
	case <-timerC:
		return false, true, fmt.Errorf("close deleted worktree session: %w", context.DeadlineExceeded)
	}
	select {
	case closeErr = <-result:
		return true, false, closeErr
	case <-timerC:
		return true, true, fmt.Errorf("close deleted worktree session: %w", context.DeadlineExceeded)
	}
}
