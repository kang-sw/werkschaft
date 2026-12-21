package holderhub

import (
	"context"
	"errors"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// All fields are protected by Hub.mu. Drain is a generation transition, so
// its acknowledgement survives reconnects. Inventory is only a snapshot.
type shardRetirement struct {
	drained           bool
	revision, checked uint64
	retry             *time.Timer
	backoff           time.Duration
}

func (s *shardRetirement) pending() bool {
	return s.revision != s.checked && s.retry == nil
}

func (s *shardRetirement) cancelRetry() {
	if s.retry != nil {
		s.retry.Stop()
		s.retry = nil
	}
	s.backoff = 0
}

// An exit and its eventual Ack are separate changes: either can race a List.
// A new client also needs a fresh inventory, even if Drain already succeeded.
// Delivery, setup completion and Ack each wake the retirement worker.
func (h *Hub) dirtyShardLocked(g *generation) {
	if (g.record.Kind != "shard" && !g.coreShardCapable) || h.generations[g.record.ID] != g ||
		(!h.drainOnly[g.record.ID] && g.shard.revision == 0) {
		return
	}
	g.shard.cancelRetry()
	g.shard.revision++
}

// Keep at most one retry per failing generation. Unrelated wakes cannot
// bypass the backoff. Dead connections have their own recovery loop.
func (h *Hub) retryShardLocked(g *generation, c *core.Client) {
	s := &g.shard
	if h.closed || h.generations[g.record.ID] != g || c.Err() != nil || !s.pending() {
		return
	}
	s.backoff = min(max(2*s.backoff, 250*time.Millisecond), 30*time.Second)
	var timer *time.Timer
	timer = time.AfterFunc(s.backoff, func() {
		h.mu.Lock()
		wake := false
		if s.retry == timer {
			s.retry = nil
			wake = true
		}
		h.mu.Unlock()
		if wake {
			h.requestRetirement()
		}
	})
	s.retry = timer
}

// Scan must fence a foreign shard before returning. Explicit rescans can
// retry a failed Drain immediately, independently of the worker's backoff.
func (h *Hub) drainScannedShard(ctx context.Context, g *generation, c *core.Client) {
	h.mu.Lock()
	if !h.drainOnly[g.record.ID] || g.err != nil || h.closed || h.stopping {
		h.mu.Unlock()
		return
	}
	if g.shard.revision == 0 {
		h.dirtyShardLocked(g)
	}
	h.mu.Unlock()
	err := h.drainForeignShard(ctx, g, c)
	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil && c.Err() == nil {
		h.shardIncomplete = true
		h.retryShardLocked(g, c)
	} else if err == nil {
		g.shard.cancelRetry()
	}
}

// Scans and passive retirement serialize on shardScanMu. Unsupported peers keep
// their existing reattachment behavior and need no Drain retries.
func (h *Hub) drainForeignShard(ctx context.Context, g *generation, c *core.Client) error {
	h.mu.Lock()
	skip := g.shard.drained || h.closed || h.stopping || g.liveClientLocked() != c
	h.mu.Unlock()
	if skip || !c.Supports("drain") {
		return nil
	}
	if err := c.Drain(ctx); err != nil {
		var wire *core.Error
		if errors.As(err, &wire) && wire.Code == "unsupported_feature" {
			return nil
		}
		return err
	}
	h.mu.Lock()
	g.shard.drained = true
	h.mu.Unlock()
	return nil
}

// The caller holds shardScanMu and claimed g.retiring. Only a current, empty
// inventory keeps that claim through Shutdown. A live or unacknowledged
// child is a successful observation, so wait for its own next change.
func (h *Hub) shardReadyForShutdown(ctx context.Context, g *generation, c *core.Client, revision uint64, err error) bool {
	survivor := errors.Is(err, errInventoryLive) || errors.Is(err, errInventoryUnacked)
	if survivor {
		err = h.drainForeignShard(ctx, g, c)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	current := !h.closed && !h.stopping && h.generations[g.record.ID] == g &&
		g.liveClientLocked() == c && g.shard.revision == revision && g.setupUsers == 0 && g.inflight == 0
	if current && !survivor && err == nil {
		return true
	}
	g.retiring = false
	if current {
		if err == nil {
			g.shard.checked = revision
			g.shard.cancelRetry()
		} else {
			h.retryShardLocked(g, c)
		}
	}
	return false
}
