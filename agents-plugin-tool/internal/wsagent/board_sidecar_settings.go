package wsagent

import (
	"net/http"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// SetWhiteboardSidecar changes a single hosted lead's prompt and board
// authority together. Reserve before entering the loop: a competing execute
// can itself need that loop to bind its first child.
func (r *Runner) SetWhiteboardSidecar(id string, enabled bool) (State, error) {
	rec, ok := r.memoryRecordOf(id)
	if !ok {
		return State{}, errUnknown
	}
	if !rec.topLevelInteractiveLead() || r.isChildRecord(rec) {
		return State{}, &requestError{status: http.StatusForbidden, msg: "whiteboard_sidecar requires a top-level lead"}
	}
	if rec.WSKey == "" || rec.ClosedAt != "" || rec.handedOff() || rec.RetiredNonRecoverable || rec.CloneIncomplete {
		return State{}, endedError(rec)
	}
	// Fail fast if startup or another rotation is already occupying the
	// loop. Revalidate on the loop after reserving against execution.
	if lead := r.resident(id); lead != nil && lead.boardModeBusy() {
		return State{}, ErrConversationBusy
	}
	if r.opts.ReserveWhiteboardSidecarChange == nil {
		return State{}, conflict("whiteboard executor admission unavailable")
	}
	release, err := r.opts.ReserveWhiteboardSidecarChange(rec.WSKey)
	if err != nil {
		return State{}, conflict("whiteboard executor busy")
	}
	defer release()
	return r.act(id, func(c *conv) error {
		current := c.record()
		if current.WSKey != rec.WSKey || !current.topLevelInteractiveLead() || r.isChildRecord(current) ||
			current.cloneStaged || current.CloneIncomplete || current.RetiredNonRecoverable || current.ClosedAt != "" ||
			current.handedOff() || c.isForeign() || c.released() != "" || r.stopping.Load() {
			return errClosed
		}
		if !c.canKick() || c.hasPendingKick() || c.switchBusy(current) || c.summaryPending != nil ||
			c.compactPending != nil || c.compactResume || c.deferRecordPersist || c.spawning ||
			c.hasQuotaContinuation() || c.modelWaitBackoffC != nil || c.wrapHold ||
			c.boardModeBusy() || r.boundBoardSidecarBusy(current) {
			return ErrConversationBusy
		}
		if current.BoardSidecarEnabled == enabled {
			return nil
		}
		if enabled && !current.WhiteboardOnly {
			return conflict("whiteboard_sidecar requires whiteboard_only")
		}
		// Only a lead with no live, resumable or restored context can
		// adopt the setting lazily on its first launch.
		if c.proc == nil && current.HolderID == "" && current.SessionID == "" && current.SessionFile == "" &&
			current.PendingCompaction == nil && c.compactNoteStatic == "" {
			return c.commitInitialBoardMode(enabled)
		}
		if r.durableProcess(current.Backend) && r.meta == nil {
			return ErrHarnessUnsupported
		}
		rp, err := r.resolve(current.Profile, current.Root)
		if err != nil {
			return err
		}
		if !rp.Definition.Lead || rp.Definition.Backend != current.Backend {
			return ErrHarnessUnsupported
		}
		return c.switchHarnessTarget(&harnessTarget{
			backend: current.Backend, resolved: rp, boardMode: &enabled,
		})
	})
}

// The execution map is empty after restart even while recovery still
// owns a dispatched request. Inspect the bound record without waking it or
// making a synchronous call from the lead loop into the child loop.
func (r *Runner) boundBoardSidecarBusy(lead Record) bool {
	if lead.BoardSidecarKey == "" {
		return false
	}
	id := wsmailbox.ReplyID(lead.BoardSidecarKey)
	if child := r.resident(id); child != nil {
		return child.boardModeBusy()
	}
	rec, ok := r.memoryRecordOf(id)
	return ok && (rec.BoardSidecarRequest != "" || rec.TurnOpen || rec.DurableTurn != nil)
}

// withWhiteboardSidecarBusy projects whether a live hosted lead has active
// board work or rotation that would reject a sidecar change. It runs only on
// the individual GET, outside conversation locks and the list's hot path.
func (r *Runner) withWhiteboardSidecarBusy(st State) State {
	if !st.Lead || st.Status == StatusClosed || st.Status == StatusHandedOff {
		return st
	}
	c := r.resident(st.ID)
	if c == nil {
		return st
	}
	rec := c.record()
	if !rec.topLevelInteractiveLead() || r.isChildRecord(rec) {
		return st
	}
	st.WhiteboardSidecarBusy = c.boardModeBusy() || r.boundBoardSidecarBusy(rec)
	return st
}

func (c *conv) boardModeBusy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.boardModeBusyLocked()
}

// boardModeBusyLocked is boardModeBusy for callers already holding mu.
func (c *conv) boardModeBusyLocked() bool {
	return c.boardBusyLocked() || c.ownsLiveExec()
}

// Routing leaves the Lead's harness in place. Once the exec inventory
// is bound, a live job alone only blocks mode changes and replacement.
func (c *conv) boardRouteBusy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.boardBusyLocked() || c.r.execUnbound()
}

// boardBusyLocked checks the conversation guards common to both operations.
func (c *conv) boardBusyLocked() bool {
	return c.boardRoute.Load() != nil || c.boardReplace.Load() != nil || c.turn || c.starting || c.expiring || c.cmpActive || c.loopBusy.Load() || c.holding ||
		c.bgTasks > 0 || len(c.approvals) > 0 || c.live.hasRunningNativeAgents() ||
		c.rec.TurnOpen || c.rec.BoardSidecarRequest != "" || c.rec.DurableTurn != nil ||
		c.held > 0 || len(c.rec.Queued) > 0 || len(c.rec.Mail) > 0 ||
		// Only children persist LastTurn coverage across a restart.
		c.rec.Parent != nil && c.sends > max(c.settled.mark, c.voided)
}

// Persist before publishing the flag to MCP readers. A failed write leaves
// both the setting and the private binding intact.
func (c *conv) commitInitialBoardMode(enabled bool) error {
	c.wmu.Lock()
	next := c.record()
	next.BoardSidecarEnabled = enabled
	if err := c.writeRecord(next); err != nil {
		c.wmu.Unlock()
		return err
	}
	c.mu.Lock()
	c.rec.BoardSidecarEnabled = enabled
	c.mu.Unlock()
	c.recordDirty = false
	c.wmu.Unlock()
	c.changed(false)
	c.watched()
	return nil
}
