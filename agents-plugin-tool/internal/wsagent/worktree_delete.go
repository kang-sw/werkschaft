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
	for _, id := range ids {
		if counts[id] > 0 || r.execLive(id) > 0 {
			return true, nil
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
		// Parking can replace the incarnation between the snapshot and lock.
		// Refuse this attempt rather than deleting behind a newer wake.
		if owner, ok := r.liveOwners.Load(c.rec.ReplyID); !c.closed && (!ok || owner != c) {
			return true, nil
		}
		if c.proc != nil || c.starting || c.turn || c.bgTasks != 0 || c.rec.HolderID != "" {
			return true, nil
		}
	}
	if err := remove(); err != nil {
		return false, err
	}
	removed = true
	at := r.opts.Now()
	r.noteCheckoutRelease(target, at)
	for _, c := range convs {
		c.releasedCheckout = target
	}
	unlock()
	// The admin directory (and its durable marker) was removed by Git. Persist
	// closure on each record, including leads, before registration purge.
	for _, c := range convs {
		if c.closedOrParked.Load() {
			continue
		}
		result := make(chan error, 1)
		timer := time.NewTimer(5 * time.Second)
		closeConv := func() {
			defer c.syncLoopBusy()
			var closeErr error

			if !c.closed && !c.rec.handedOff() {
				closeErr = c.closeDeadBinding(checkoutReleasedRefusal(target))
			}
			result <- closeErr
		}
		// The loop may be publishing a notification. Neither admission to it
		// nor closure completion may hold the delete request indefinitely.
		select {
		case c.reqs <- closeConv:
		case <-c.done:
			timer.Stop()
			continue
		case <-timer.C:
			return false, fmt.Errorf("close deleted worktree session: %w", context.DeadlineExceeded)
		}
		var closeErr error
		select {
		case closeErr = <-result:
			timer.Stop()
		case <-timer.C:
			return false, fmt.Errorf("close deleted worktree session: %w", context.DeadlineExceeded)
		}
		if closeErr != nil {
			fmt.Fprintln(r.opts.Log, "close deleted worktree session:", closeErr)
		}
	}
	return false, nil
}
