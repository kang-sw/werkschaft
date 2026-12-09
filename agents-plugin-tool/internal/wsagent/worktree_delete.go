package wsagent

import (
	"context"
	"fmt"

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
	return !c.closed && !c.rec.handedOff(), c.proc != nil || c.starting || c.turn || c.bgTasks != 0 || c.rec.HolderID != ""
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
	convs := r.boundConvs(target)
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
	at := r.opts.Now()
	r.noteCheckoutRelease(target, at)
	for _, c := range convs {
		c.releasedCheckout = target
	}
	unlock()
	// The admin directory (and its durable marker) was removed by Git. Persist
	// closure on each record, including leads, before registration purge.
	for _, c := range convs {
		var closeErr error
		c.do(func() {
			if !c.closed && !c.rec.handedOff() {
				closeErr = c.closeDeadBinding(checkoutReleasedRefusal(target))
			}
		})
		if closeErr != nil {
			fmt.Fprintln(r.opts.Log, "close deleted worktree session:", closeErr)
		}
	}
	r.CheckoutReleased(target, at, false)
	return false, nil
}
