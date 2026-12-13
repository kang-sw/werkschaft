package execjob

import (
	"context"
	"errors"
	"strings"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// HolderGoneDurable provides the Core ack boundary. The ordinary event path
// already updated the in-memory row; a failed terminal write is retried here.
// Core retains the exit until this method confirms a successful store write.
func (h *Hosted) HolderGoneDurable(desc wsholder.Descriptor, exit wsholder.Exit) error {
	id, ok := ExecHolderID(desc.Session)
	if !ok {
		return nil
	}
	h.mu.Lock()
	j := h.jobs[id]
	_, deleting := h.deleting[id]
	if j == nil {
		h.mu.Unlock()
		if deleting {
			return errors.New("exec row deletion is not durable yet")
		}
		return nil
	}
	if j.row.HolderID == "" {
		h.mu.Unlock()
		return errors.New("exec holder binding is not recorded yet")
	}
	if j.row.HolderID != desc.ID {
		h.mu.Unlock()
		return nil
	}
	if j.recovering {
		h.mu.Unlock()
		return errors.New("exec holder output recovery is not complete")
	}
	h.mu.Unlock()
	h.HolderGone(desc, exit)
	h.mu.Lock()
	if !j.row.Terminal() {
		h.mu.Unlock()
		return errors.New("exec row has no terminal status")
	}
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	// The holder Ack covers all queued cold output, including the final partial slot.
	h.rings.Flush()
	return h.save(j, row, rev)
}

// replayHolder runs on startup/reconciliation, never inside a holder callback.
func (h *Hosted) replayHolder(id string) error {
	if recovery, ok := h.opts.Holders.(interface {
		ReplayRestored(context.Context, string) error
	}); ok && strings.HasPrefix(id, "gc-") {
		return recovery.ReplayRestored(h.replayCtx, id)
	}
	return h.opts.Holders.Replay(id)
}
