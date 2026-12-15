package holderhub

import (
	"context"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// The demux retains its slot identity until a replacement takes over. Normal
// idle and lifetime retirement unlinks the record before closing the socket.
func (h *Hub) reconnectShard(g *generation, role connectionRole, lost *core.Client, scan uint64) {
	c := lost
	delay := time.NewTimer(100 * time.Millisecond)
	defer delay.Stop()
	for {
		select {
		case <-h.done:
			return
		case <-delay.C:
		}
		h.mu.Lock()
		if h.closed || h.generations[g.record.ID] != g || g.clients[role] != c {
			h.mu.Unlock()
			return
		}
		busy := h.stopping || g.retiring
		h.mu.Unlock()
		if !busy && !h.tryRetiredShard(g, role, c) {
			var fallback bool
			c, fallback = h.reconnectShardRole(g, role, c)
			// Retirement can complete between the disk probe and the dial.
			if fallback && !h.tryRetiredShard(g, role, c) {
				h.scanForShard(g, role, c, scan)
			}
		}

		h.mu.Lock()
		scan = h.shardScan
		current := g.clients[role]
		done := h.closed || h.generations[g.record.ID] != g || current == nil ||
			(g.err == nil && h.roleConnectedLocked(g, role))
		// A replacement's own disconnect has its own demux. A successful
		// dial with incomplete attachments still needs another census.
		if !done && current != lost && current.Err() != nil {
			done = true
		}
		c = current
		h.mu.Unlock()
		if done {
			return
		}
		delay.Reset(time.Second)
	}
}

// A positive probe suppresses discovery even if a setup or admission still
// pins the old generation. Retry after the pin drops without touching siblings.
func (h *Hub) tryRetiredShard(g *generation, role connectionRole, c *core.Client) bool {
	if c.Err() == nil {
		return false
	}
	ctx, cancel := h.callContext()
	defer cancel()
	if !h.shardRetiredOnDisk(ctx, g.record) {
		return false
	}
	// A census may already have discovered the old record but not yet
	// pinned its generation. Let it finish before removing that identity.
	h.scanMu.Lock()
	defer h.scanMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed && !h.stopping && h.generations[g.record.ID] == g && g.clients[role] == c &&
		!g.retiring && g.setupUsers == 0 && g.inflight == 0 && g.liveClientLocked() == nil {
		h.forgetGenerationLocked(g.record.ID, g)
	}
	return true
}

// Pin before waiting for setupMu, then recheck the slot. Never take startupMu
// or scanMu under the setup guard. roleClient cannot redial the harness slot.
func (h *Hub) reconnectShardRole(g *generation, role connectionRole, c *core.Client) (*core.Client, bool) {
	h.mu.Lock()
	if !h.canRecoverShardLocked(g, role, c) {
		h.mu.Unlock()
		return c, false
	}
	g.setupUsers++
	h.mu.Unlock()
	g.setupMu.Lock()
	defer h.endSetup(g)
	h.mu.Lock()
	ready := h.canRecoverShardLocked(g, role, c)
	h.mu.Unlock()
	if !ready {
		return c, false
	}
	ctx, cancel := h.callContext()
	defer cancel()
	if c.Err() != nil {
		dial := h.dialRole
		if dial == nil {
			dial = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) { return core.Dial(ctx, ep) }
		}
		next, err := dial(ctx, c.Endpoint())
		if err != nil {
			return c, true
		}
		h.installRole(g, next, role, c)
		h.mu.Lock()
		installed := h.canRecoverShardLocked(g, role, next)
		h.mu.Unlock()
		if !installed {
			return c, false
		}
		c = next
	}
	if role == harnessRole {
		h.census(ctx, g, c)
	} else {
		h.censusRole(ctx, g, c, &role)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return c, c.Err() == nil && (g.err != nil || !h.roleConnectedLocked(g, role))
}

func (h *Hub) canRecoverShardLocked(g *generation, role connectionRole, c *core.Client) bool {
	return !h.closed && !h.stopping && !g.retiring && h.generations[g.record.ID] == g && g.clients[role] == c
}

// Use startupMu as the single-flight gate. A scan completed since this
// disconnect (including while waiting here) covers the same recovery round.
// An unresolved slot samples the next round only after checking the result.
func (h *Hub) scanForShard(g *generation, role connectionRole, c *core.Client, scan uint64) {
	h.startupMu.Lock()
	defer h.startupMu.Unlock()
	h.mu.Lock()
	needed := scan == h.shardScan && h.canRecoverShardLocked(g, role, c) &&
		(g.err != nil || !h.roleConnectedLocked(g, role))
	h.mu.Unlock()
	if needed {
		h.scan()
		h.mu.Lock()
		h.shardScan++
		h.mu.Unlock()
	}
}
