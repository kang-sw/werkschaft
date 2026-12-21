package holderhub

import (
	"context"
	"errors"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Displacement and orphan-only reclaim.
//
// Core sends detached(E) to the previous owner connection whenever its
// attachment at epoch E is replaced: by a foreign client, or by this hub's own
// re-attach on the same connection (resync, replay). The frame precedes that
// own attach's reply, and every own attach holds e.transportMu until its new
// epoch is recorded in ownedEpoch. dispatchEvent therefore only records the
// evidence (detachedEpoch); it is settled into displaced only while holding
// e.transportMu + Hub.mu, so an own re-attach's frame compares against the
// newer ownedEpoch and is ignored, while a foreign steal displaces the entry.

const (
	defaultReclaimInitial = 250 * time.Millisecond
	defaultReclaimCeiling = 30 * time.Second
)

func isDetachedRefusal(err error) bool {
	var refused *core.Error
	return errors.As(err, &refused) && refused.Code == "detached" && refused.PreAdmission
}

func (h *Hub) logDisplaced(e *entry) {
	h.logf("%s: displaced by another connection's attach; reattach is orphan-only", e.id)
}

// settleDetachLocked turns recorded detach evidence into displacement. The
// caller holds e.transportMu and Hub.mu, so no own attach is in flight.
func (h *Hub) settleDetachLocked(e *entry) (newly bool) {
	if e.displaced || e.detachedEpoch == 0 || e.detachedEpoch < e.ownedEpoch {
		return false
	}
	e.displaced = true
	// Invalidates census ownership and withEpoch's own-reattach retry.
	e.attachedClient = nil
	e.reclaimParked = false
	e.reclaimRefusalLogged = false
	h.ensureReclaimLocked(e, true)
	return true
}

// noteDetachRefusalLocked records a detached pre-admission refusal of an
// operation on c that used epoch, once no newer own re-attach applies. The
// caller holds e.transportMu and Hub.mu.
func (h *Hub) noteDetachRefusalLocked(e *entry, c *core.Client, epoch uint64) (newly bool) {
	if e.clientLocked() == c && e.ownedEpoch != 0 && epoch >= e.ownedEpoch && e.detachedEpoch < e.ownedEpoch {
		e.detachedEpoch = e.ownedEpoch
	}
	return h.settleDetachLocked(e)
}

// ensureReclaimLocked starts (or, with wake, restarts the backoff of) the
// generation/role reclaim loop. The caller holds Hub.mu. A holder without
// attach_orphan_only gets no loop: displaced entries stay fenced.
func (h *Hub) ensureReclaimLocked(e *entry, wake bool) {
	g := e.generation
	if h.closed || g == nil || h.generations[g.record.ID] != g {
		return
	}
	c := e.clientLocked()
	if c == nil || c.Err() != nil || !c.Supports(core.FeatureAttachOrphanOnly) {
		return
	}
	role := e.role
	if g.reclaimWake[role] == nil {
		g.reclaimWake[role] = make(chan struct{}, 1)
	}
	if wake {
		select {
		case g.reclaimWake[role] <- struct{}{}:
		default:
		}
	}
	if !g.reclaiming[role] {
		g.reclaiming[role] = true
		h.wg.Add(1)
		go h.reclaimLoop(g, role)
	}
}

// wakeReclaimLocked lets a retired generation's reclaim loops exit promptly.
// The caller holds Hub.mu.
func (g *generation) wakeReclaimLocked() {
	for _, wake := range g.reclaimWake {
		if wake == nil {
			continue
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// attachRPC is the single place that sends an own attach for an existing
// entry. The caller holds e.transportMu, never Hub.mu. Displaced entries use
// AttachOrphan; others use Attach. With orphanOnly, an entry that is not
// displaced sends nothing and returns nil.
//
// prepare runs under Hub.mu after settling detach evidence; it returns the
// sequence to attach from, or skip/err to send nothing. bind runs under Hub.mu
// in the same critical section that records a successful attach.
func (h *Hub) attachRPC(ctx context.Context, e *entry, c *core.Client, orphanOnly bool, prepare func() (from uint64, skip bool, err error), bind func(core.Fence)) error {
	h.mu.Lock()
	newly := h.settleDetachLocked(e)
	displaced := e.displaced
	var from uint64
	var skip bool
	var err error
	if orphanOnly && !displaced {
		skip = true
	} else if prepare != nil {
		from, skip, err = prepare()
	}
	h.mu.Unlock()
	if newly {
		h.logDisplaced(e)
	}
	if err != nil || skip {
		return err
	}
	var f core.Fence
	if displaced {
		f, err = c.AttachOrphan(ctx, e.raw, from)
	} else {
		f, err = c.Attach(ctx, e.raw, from)
	}
	h.mu.Lock()
	if err != nil {
		var line string
		if displaced {
			line = h.noteReclaimFailureLocked(e, err)
		}
		h.mu.Unlock()
		if line != "" {
			h.logf("%s", line)
		}
		return err
	}
	e.updateStatusLocked(f.Status)
	e.attachedClient = c
	e.attachedNext = f.NextSeq
	e.needsReattach = false
	e.ownedEpoch = f.AttachmentEpoch
	e.displaced = false
	e.reclaimParked = false
	e.reclaimRefusalLogged = false
	if bind != nil {
		bind(f)
	}
	// Another owner persisted and acknowledged the exit while this hub was
	// displaced: nothing remains to deliver or acknowledge here.
	retire := displaced && f.Status.Acked
	wake := false
	if retire {
		wake = h.retireEntryLocked(e)
	}
	h.mu.Unlock()
	if displaced {
		if f.Status.State == "exited" {
			h.logf("%s: reclaimed orphan at epoch %d (exited)", e.id, f.AttachmentEpoch)
		} else {
			h.logf("%s: reclaimed orphan at epoch %d", e.id, f.AttachmentEpoch)
		}
	}
	if retire {
		h.logf("%s: exit was acknowledged by another owner; retired", e.id)
		h.requestRetirement()
	} else if wake {
		h.requestRetirement()
	}
	return nil
}

// noteReclaimFailureLocked classifies a refused AttachOrphan and returns a log
// line to write after unlocking ("" for none). The caller holds Hub.mu.
func (h *Hub) noteReclaimFailureLocked(e *entry, err error) string {
	var refused *core.Error
	if !errors.As(err, &refused) {
		return ""
	}
	switch refused.Code {
	case "detached":
		h.ensureReclaimLocked(e, false)
		if !e.reclaimRefusalLogged {
			e.reclaimRefusalLogged = true
			return e.id + ": orphan reclaim refused; another connection still owns the child"
		}
	case "not_found", "result_expired":
		if !e.reclaimParked {
			e.reclaimParked = true
			return e.id + ": orphan reclaim stopped; child is gone (" + refused.Code + ")"
		}
	case "unsupported_feature":
		if !e.reclaimParked {
			e.reclaimParked = true
			return e.id + ": orphan reclaim unavailable; holder lacks " + core.FeatureAttachOrphanOnly + ", child stays fenced"
		}
	}
	return ""
}

// reclaim makes one orphan-only reattach attempt for a displaced entry. A
// not-displaced entry sends nothing.
func (h *Hub) reclaim(ctx context.Context, e *entry) error {
	h.mu.Lock()
	c := e.clientLocked()
	from := e.seq + 1
	current := !h.closed && h.entries[e.id] == e
	h.mu.Unlock()
	if !current || c == nil || c.Err() != nil {
		return wsholder.ErrDetached
	}
	return h.attachAs(ctx, e, c, from, true, true)
}

// reclaimLoop retries orphan-only reclaim for one generation/role's displaced
// entries with capped exponential backoff. A displaced entry leaves the loop
// on reclaim, park (gone/unsupported), Acked retirement, or entry removal; the
// loop exits when none remains, or on generation retirement or hub close.
// Census or Status reporting "exited" never removes an entry: persistExit
// needs the replayed exit frame.
func (h *Hub) reclaimLoop(g *generation, role connectionRole) {
	defer h.wg.Done()
	initial, ceiling := h.reclaimInitial, h.reclaimCeiling
	if initial <= 0 {
		initial = defaultReclaimInitial
	}
	if ceiling <= 0 {
		ceiling = defaultReclaimCeiling
	}
	ceiling = max(ceiling, initial)
	delay := initial
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	var pending []*entry
	for {
		pending = pending[:0]
		h.mu.Lock()
		if !h.closed && h.generations[g.record.ID] == g {
			for _, e := range h.entries {
				if e.generation == g && e.role == role && e.displaced && !e.reclaimParked {
					pending = append(pending, e)
				}
			}
		}
		if len(pending) == 0 {
			g.reclaiming[role] = false
			h.mu.Unlock()
			return
		}
		wake := g.reclaimWake[role]
		// Full Stop makes its own single orphan claim per displaced child
		// (stopReclaiming); the loop sits out rounds until the stop releases.
		if h.stopping {
			pending = pending[:0]
		}
		h.mu.Unlock()
		for _, e := range pending {
			ctx, cancel := h.callContext()
			err := h.reclaim(ctx, e)
			cancel()
			if hook := h.reclaimAttempted; hook != nil {
				hook(e.id, err)
			}
		}
		if timer == nil {
			timer = time.NewTimer(delay)
		} else {
			timer.Reset(delay)
		}
		select {
		case <-h.done:
			return
		case <-wake:
			timer.Stop()
			delay = initial
		case <-timer.C:
			delay = min(delay*2, ceiling)
		}
	}
}
