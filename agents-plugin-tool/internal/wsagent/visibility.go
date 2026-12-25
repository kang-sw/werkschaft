package wsagent

import (
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// SetHidden archives only an open dashboard-hosted lead. The conversation and
// its held input remain intact. Restoring visibility alone launches nothing;
// queued input or mail uses the ordinary lazy wake path.
func (r *Runner) SetHidden(id string, hidden bool) (State, error) {
	if !hidden {
		if err := r.retiredByMoveError(id, nil); err != nil {
			return State{}, err
		}
	}
	return r.act(id, func(c *conv) error { return c.setHidden(hidden) })
}

// After initial publication an attached shard can confirm its own stop.
// Only a complete shard inventory can establish that a missing ID is gone.
func (r *Runner) canArchiveHolder(id string) bool {
	if !r.scanDone() {
		return false
	}
	if !shardStartup.covers(id) {
		return true
	}
	inventory := holderInventory(r.opts.Holders, id)
	if !inventory.Incomplete {
		return true
	}
	for _, info := range inventory.Holders {
		if info.ID == id && info.Attached {
			return true
		}
	}
	return false
}

func (c *conv) setHidden(hidden bool) error {
	// setHidden runs on the actor without mu while Send stamps
	// c.rec.Sends/LastActiveAt under mu: read the record through a copy.
	rec := c.record()
	if !hidden {
		if err := c.r.retiredByMoveError(rec.ReplyID, &rec); err != nil {
			return err
		}
	}
	if !rec.Lead {
		return badRequest("archive applies to a hosted lead session only")
	}
	if hidden && rec.HolderID != "" && !c.r.canArchiveHolder(rec.HolderID) {
		return conflict("the session is rejoining its holder; archive again after the holder scan")
	}
	unlock, ok := c.lockRow()
	if !ok {
		return conflict("the session is not owned by the dashboard")
	}
	// Fence the sidecar change against terminal takeover, as for mail/spawn.
	err := wsdashboard.WriteSessionHidden(c.r.opts.Dir, c.rec.ReplyID, hidden)
	if err == nil {
		c.setStatus(func() { c.hidden = hidden })
	}
	unlock()
	if err != nil {
		return err
	}
	if hidden {
		c.cancelQuotaContinuation(false)
		c.stopIdleCompactionNudgeTimer()
		// Persist the no-start gate first: process-end/replay callbacks cannot
		// consume held input while the process is being stopped.
		c.requestStop("")
		if err := c.retireHolder(); err != nil {
			// Do not report a successful processless archive when a holder
			// refused to stop. Restore visibility, reconcile any harness slot
			// broadcast skipped while provisionally hidden, and retain the error.
			if restore := wsdashboard.WriteSessionHidden(c.r.opts.Dir, c.rec.ReplyID, false); restore == nil {
				c.setStatus(func() { c.hidden = false })
				c.reconcileAdoptedAccountSlot()
			}
			c.r.notify(c.rec.ReplyID, c.rec.Root)
			return fmt.Errorf("the session was not archived: %w", err)
		}
	} else {
		c.reconcileAdoptedAccountSlot()
		c.signalMail()
		c.signalInbox()
	}
	c.writeRegistration()
	c.r.notify(c.rec.ReplyID, c.rec.Root)
	return nil
}

// PageInput admits a composer write without waiting for the conversation
// loop. As with Send, wmu serializes admission and the write against close,
// parking, and quota-continuation firing, while c.mu is released before
// invoking write so external callbacks (which may acquire dashboard locks and
// call OwnsLive) can never self-deadlock on c.mu. A committed own-page
// message restores a hidden session asynchronously; generic InboxChanged
// signals and Runner.Send remain passive.
func (r *Runner) PageInput(id string, write func() bool) error {
	releaseInput, err := r.enterMigrationInput(id)
	if err != nil {
		return err
	}
	defer releaseInput()
	if err := r.migrationAdmissionError(id); err != nil {
		return err
	}
	if err := r.retiredByMoveError(id, nil); err != nil {
		return err
	}
	for {
		c := r.convKnown(id)
		if c == nil {
			return errUnknown
		}
		if r.opts.pageInputAdmitting != nil {
			r.opts.pageInputAdmitting(id)
		}
		committed, hidden, parked, err := func() (bool, bool, bool, error) {
			c.wmu.Lock()
			defer c.wmu.Unlock()
			if err := r.migrationAdmissionError(id); err != nil {
				return false, false, false, err
			}
			c.mu.Lock()
			if c.parkedOut {
				c.mu.Unlock()
				return false, false, true, nil
			}
			if c.closed {
				err := endedError(c.rec)
				c.mu.Unlock()
				return false, false, false, err
			}
			if c.boardReplace.Load() != nil {
				// A replacement reservation holds the predecessor idle
				// until its binding CAS retires it: refuse the page
				// write instead of queueing input a close would drop.
				c.mu.Unlock()
				return false, false, false, ErrConversationBusy
			}
			select {
			case <-c.done:
				c.mu.Unlock()
				return false, false, false, errClosed
			default:
			}
			backend := c.rec.Backend
			c.mu.Unlock()
			if err := r.checkStoredHarness(backend); err != nil {
				return false, false, false, err
			}

			committed := write()

			c.mu.Lock()
			if committed && !c.closed {
				c.pageInputs++
				// A committed page write is a genuine fresh message, like
				// Send's: it must never strand behind a tree-stop latch.
				// Under a barrier it is marked fresh instead (the release
				// wakes it); otherwise it clears the latch before the
				// signalInbox below. Hidden sessions keep their async
				// restore below, which wakes through the same latch.
				c.noteTreeFreshInputLocked()
				c.cancelModelWaitBackoffForInput()
				c.cancelQuotaContinuationForInput()
				if c.rec.Parent != nil || c.rec.Lead {
					// Update in memory only; rides the next agent.json write (0 extra I/O).
					c.rec.LastActiveAt = r.opts.Now().UTC().Format(time.RFC3339)
					c.recordDirty = true
				}
				c.syncStateLocked()
				if !c.hidden {
					// Signal before releasing wmu so a racing expiry or park
					// sees both the activity bump and pending inboxC token.
					c.signalInbox()
				}
			}
			hidden := c.hidden
			c.mu.Unlock()
			return committed, hidden, false, nil
		}()
		if parked {
			continue
		}
		if err != nil {
			return err
		}
		if committed && hidden {
			go c.do(func() {
				if c.closedMirror.Load() {
					return
				}
				if c.hiddenMirror.Load() {
					if err := c.setHidden(false); err != nil {
						c.setStatus(func() { c.lastErr = "restore session for page input: " + err.Error() })
						c.r.notify(c.rec.ReplyID, c.rec.Root)
						return
					}
				}
				// The immediate post-write wake may have run while still hidden.
				c.inboxChanged()
			})
		}
		return nil
	}
}
