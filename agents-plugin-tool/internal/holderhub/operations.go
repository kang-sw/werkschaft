package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

func (h *Hub) target(id string) (*entry, *core.Client, uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[id]
	if e == nil {
		if h.incomplete {
			return nil, nil, 0, wsholder.ErrUnknownHolderIncomplete
		}
		return nil, nil, 0, wsholder.ErrUnknownHolder
	}
	c := e.generation.client
	if c == nil || c.Err() != nil {
		return nil, nil, 0, wsholder.ErrDetached
	}
	return e, c, e.status.AttachmentEpoch, nil
}

// withEpoch runs op with the child's attachment epoch, once more when Core
// refused it before admission because this hub itself attached the child again
// on the same connection (resync, a reconnect census) after the epoch was read.
// An epoch taken over by any other attachment still fails.
func (h *Hub) withEpoch(e *entry, c *core.Client, epoch uint64, op func(uint64) error) error {
	err := op(epoch)
	var refused *core.Error
	if !errors.As(err, &refused) || refused.Code != "detached" || !refused.PreAdmission {
		return err
	}
	// An attach in flight holds transportMu until its new epoch is recorded.
	e.transportMu.Lock()
	h.mu.Lock()
	current := e.status.AttachmentEpoch
	ours := e.generation.client == c && e.attachedClient == c
	h.mu.Unlock()
	e.transportMu.Unlock()
	if !ours || current <= epoch {
		return err
	}
	return op(current)
}
func (h *Hub) Input(id string, data []byte, eof bool) error {
	if !IsCoreID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.ErrDetached
		}
		return c.Input(data, eof)
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return err
	}
	ctx, cancel := callContext()
	defer cancel()
	write := func(chunk []byte, eof bool) error {
		return h.withEpoch(e, c, epoch, func(current uint64) error {
			epoch = current
			_, err := c.Stdin(ctx, e.raw, current, chunk, eof)
			return err
		})
	}
	// Legacy accepts large writes; Core caps each accepted input operation.
	for len(data) > core.MaxInputBytes {
		if err = write(data[:core.MaxInputBytes], false); err != nil {
			return err
		}
		data = data[core.MaxInputBytes:]
	}
	return write(data, eof)
}
func (h *Hub) Status(id string) (wsholder.AttachInfo, error) {
	if !IsCoreID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.AttachInfo{}, wsholder.ErrDetached
		}
		return c.Status()
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return wsholder.AttachInfo{}, err
	}
	ctx, cancel := callContext()
	defer cancel()
	st, err := c.Status(ctx, e.raw)
	if err != nil {
		return wsholder.AttachInfo{}, err
	}
	h.mu.Lock()
	e.updateStatusLocked(st)
	st = e.status
	h.mu.Unlock()
	return wsholder.AttachInfo{Protocol: 1, Child: childStatus(st), FirstSeq: st.FirstSeq, NextSeq: st.NextSeq, Audit: st.Audit, Conn: epoch}, nil
}
func (h *Hub) Replay(id string) error {
	if !IsCoreID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.ErrDetached
		}
		_, _, err := c.Replay(0)
		return err
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return err
	}
	ctx, cancel := callContext()
	defer cancel()
	// Replay is explicitly requested for a newly installed sink. Offset-aware
	// consumers deduplicate their own output; allow this delivery from the start.
	// Records queued before the replay keep their order and advance the cursor;
	// the replay's first record (at or before it) then rewinds it once
	// (deliverOne), so no replayed record is discarded. A failed request keeps
	// its allowance: the holder may still have replayed, and an unused
	// allowance can only repeat records, never drop one.
	h.mu.Lock()
	if e.replayEpoch != epoch {
		e.replayEpoch, e.replayPending = epoch, 0
	}
	e.replayPending++
	h.mu.Unlock()
	_, err = c.Replay(ctx, e.raw, epoch, 0)
	return err
}
func (h *Hub) AuditAttach(id string) (wsholder.Event, bool) {
	if !IsCoreID(id) {
		return h.opts.Legacy.AuditAttach(id)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[id]
	if e == nil || e.status.Audit == 0 || e.status.AttachmentEpoch == 0 {
		return wsholder.Event{}, false
	}
	return wsholder.Event{Event: wsholder.EventAuditAttached, Next: e.status.NextSeq, Conn: e.status.AttachmentEpoch}, true
}
func (h *Hub) CaptureNote(id, text string) (bool, error) {
	if !IsCoreID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return false, wsholder.ErrDetached
		}
		return c.CaptureNote(text)
	}
	e, c, _, err := h.target(id)
	if err != nil {
		return false, err
	}
	ctx, cancel := callContext()
	defer cancel()
	return c.CaptureNote(ctx, e.raw, text)
}
func (h *Hub) Stop(id string) error {
	if !IsCoreID(id) {
		return h.opts.Legacy.Stop(id)
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return err
	}
	h.mu.Lock()
	reserved := e.status.State == "reserved"
	h.mu.Unlock()
	if reserved {
		h.mu.Lock()
		h.retireEntryLocked(e)
		h.mu.Unlock()
		return nil
	} // No owned process; the remote reservation expires.
	ctx, cancel := callContext()
	defer cancel()
	if err = h.withEpoch(e, c, epoch, func(current uint64) error { return c.Stop(ctx, e.raw, current) }); err != nil {
		return err
	}
	select {
	case <-e.exitDelivered:
	case <-ctx.Done():
		return ctx.Err()
	case <-h.done:
		return wsholder.ErrDetached
	}
	return h.persistExit(e)
}
func (h *Hub) RequestStop(id string) error {
	if !IsCoreID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.ErrDetached
		}
		return c.Stop()
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return err
	}
	ctx, cancel := callContext()
	defer cancel()
	return h.withEpoch(e, c, epoch, func(current uint64) error { return c.RequestStop(ctx, e.raw, current) })
}
func (h *Hub) infoLocked(id string, e *entry) wsholder.Info {
	st := e.status
	child := childStatus(st)
	started, _ := time.Parse(time.RFC3339Nano, st.StartedAt)
	pid := st.PID
	if st.State == "exited" {
		pid = 0
	}
	attached := e.generation.client != nil && e.generation.client.Err() == nil && st.AttachmentEpoch != 0
	return wsholder.Info{ID: id, PID: pid, Attached: attached, Protocol: 1, StartedAt: started.UnixMilli(), RestartSafe: e.generation.record.IsRestartSafe(), Session: st.Session, Child: &child}
}
func (h *Hub) Snapshot() wsholder.Listing { return h.list(false) }
func (h *Hub) List() wsholder.Listing     { return h.list(true) }
func (h *Hub) list(retryExits bool) wsholder.Listing {
	result := h.opts.Legacy.List()
	h.mu.Lock()
	result.Incomplete = result.Incomplete || h.incomplete
	var retry []*entry
	for id, e := range h.entries {
		if e.status.Acked {
			continue
		}
		result.Holders = append(result.Holders, h.infoLocked(id, e))
		if retryExits && e.exitSeen && e.persistErr != nil {
			retry = append(retry, e)
		}
	}
	for id, g := range h.generations {
		if g.err != nil {
			result.Incomplete = true
			result.Holders = append(result.Holders, wsholder.Info{ID: id, PID: g.record.PID, RestartSafe: g.record.IsRestartSafe()})
		}
	}
	h.mu.Unlock()
	// A listing retries failed durable writes, without rescanning discovery.
	for _, e := range retry {
		_ = h.persistExit(e)
	}
	return result
}
func (h *Hub) StopAllFenced() (wsholder.StopAllResult, func()) {
	h.mu.Lock()
	h.stopping = true
	h.mu.Unlock()
	h.opMu.Lock()
	defer h.opMu.Unlock()
	result, releaseLegacy := h.opts.Legacy.StopAllFenced()
	release := func() { releaseLegacy(); h.mu.Lock(); h.stopping = false; h.mu.Unlock() }
	h.Scan()
	h.mu.Lock()
	entries := map[string]*entry{}
	for id, e := range h.entries {
		if !e.status.Acked && e.status.State != "reserved" {
			entries[id] = e
		}
	}
	gens := make(map[string]*generation, len(h.generations))
	for id, g := range h.generations {
		gens[id] = g
	}
	h.mu.Unlock()
	// Stop children while generations remain accepting. Shutdown is irreversible,
	// so no generation is drained if any child or durable exit cannot complete.
	for id, e := range entries {
		err := h.Stop(id)
		h.mu.Lock()
		acked := e.status.Acked
		h.mu.Unlock()
		if err != nil && !acked {
			h.mu.Lock()
			info := h.infoLocked(id, e)
			h.mu.Unlock()
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: info, Error: err.Error()})
		} else {
			result.Stopped = append(result.Stopped, id)
		}
	}
	for id, g := range gens {
		h.mu.Lock()
		err, c := g.err, g.client
		h.mu.Unlock()
		if err != nil || c == nil {
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: wsholder.Info{ID: id, PID: g.record.PID}, Error: "Core holder inventory is unavailable"})
		}
	}
	if len(result.Remaining) > 0 {
		return result, release
	}
	// Validate every generation before draining any of them. A failed preflight
	// must leave the entire collection accepting after fence release.
	for id, g := range gens {
		h.mu.Lock()
		c := g.client
		h.mu.Unlock()
		ctx, cancel := callContext()
		err := finalInventory(ctx, c)
		cancel()
		if err != nil {
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: wsholder.Info{ID: id, PID: g.record.PID}, Error: err.Error()})
		}
	}
	if len(result.Remaining) > 0 {
		return result, release
	}
	for id, g := range gens {
		h.mu.Lock()
		c := g.client
		h.mu.Unlock()
		ctx, cancel := callContext()
		stopped, err := c.Shutdown(ctx, core.ShutdownOptions{})
		cancel()
		if err == nil && (!stopped.ShuttingDown || len(stopped.Remaining) > 0) {
			err = errors.New("Core holder shutdown is incomplete")
		}
		if err != nil {
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: wsholder.Info{ID: id, PID: g.record.PID}, Error: err.Error()})
		}
	}
	return result, release
}

func finalInventory(ctx context.Context, c *core.Client) error {
	for after := ""; ; {
		inv, err := c.List(ctx, core.ListOptions{After: after})
		if err != nil {
			return err
		}
		for _, st := range inv.Children {
			if st.State != "reserved" && (st.State != "exited" || !st.Acked) {
				return fmt.Errorf("Core child %s remains live or unacknowledged", mapped(st.ChildID))
			}
		}
		if inv.Next == "" {
			return nil
		}
		after = inv.Next
	}
}

func (h *Hub) Launch(session json.RawMessage) (string, error) { return h.opts.Legacy.Launch(session) }
func (h *Hub) Client(id string) *wsholder.Client              { return h.opts.Legacy.Client(id) }

func (h *Hub) RetainsExits() bool { return true }
