package holderhub

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Scan always performs a full census. Release both non-shard locks
// before waiting for shard discovery, including on the first explicit scan.
func (h *Hub) Scan() {
	h.scanNonShards(false)
	if h.shardDiscovery != nil || h.opts.RequireCoreShards {
		h.shardScanMu.Lock()
		defer h.shardScanMu.Unlock()
		h.scanShardsLocked()
	}
}

// ScanForStartup waits only for the terminal and legacy startup inventory.
func (h *Hub) ScanForStartup() {
	h.ScanForRunnerStartup()
}

// Legacy exit hooks consult the Core listing, so Core must come first.
func (h *Hub) scanNonShards(reuse bool) {
	h.startupMu.Lock()
	defer h.startupMu.Unlock()
	if reuse {
		h.mu.Lock()
		complete := h.initialScanned && !h.incomplete
		h.mu.Unlock()
		if complete && !h.opts.Legacy.List().Incomplete {
			return
		}
	}
	h.scanCoreWithBudget(30 * time.Second)
	h.opts.Legacy.Scan()
	h.mu.Lock()
	h.initialScanned = true
	h.mu.Unlock()
}

func (h *Hub) scanCoreWithBudget(budget time.Duration) {
	h.scanMu.Lock()
	defer h.scanMu.Unlock()
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return
	}
	ctx, cancel := h.scanContext(budget)
	defer cancel()
	h.mu.Lock()
	h.incomplete = false
	// Keep Core selection closed while discovery and censuses are incomplete;
	// only a complete core scan below clears this uncertainty.
	h.coreUncertain = true
	failureVersion := h.coreUncertainFailure
	h.mu.Unlock()
	func() {
		h.beginCoreInventory()
		defer h.endCoreInventory()
		h.scanManager(ctx, h.opts.Core, h.opts.LegacyCore, "core")
		h.mu.Lock()
		if ctx.Err() == nil {
			h.maybeClearCoreUncertaintyLocked(failureVersion)
		}
		h.mu.Unlock()
	}()
	h.scanManager(ctx, h.opts.PTY, h.opts.LegacyPTY, "pty")
}

// scanManager censuses one holder kind across its current namespace and the
// optional drain-only pre-cutover namespace as ONE census: the complete-census
// removal in scanRecords must see both directories' records, or it would drop
// the other namespace's live generations. A missing drain directory discovers
// as empty; record IDs are random per holder process, so namespaces never alias.
func (h *Hub) scanManager(ctx context.Context, manager, drain *core.Manager, kind string) {
	if manager == nil && drain == nil {
		return
	}
	var marked []string
	var records []core.Discovered
	var errs []error
	if manager != nil {
		found, err := manager.Discover(ctx)
		records = append(records, found...)
		errs = append(errs, err)
	}
	if drain != nil {
		found, err := drain.Discover(ctx)
		h.mu.Lock()
		for _, d := range found {
			if d.Record.ID != "" {
				h.drainOnly[d.Record.ID] = true
				marked = append(marked, d.Record.ID)
			}
		}
		h.mu.Unlock()
		records = append(records, found...)
		errs = append(errs, err)
	}
	if kind == "shard" {
		for _, d := range records {
			if d.Record.ID != "" && (d.Authenticated || !d.Dead) && !h.ownsShard(d.Record.ID) {
				marked = append(marked, d.Record.ID)
			}
		}
		h.mu.Lock()
		for _, id := range marked {
			h.drainOnly[id] = true
		}
		h.mu.Unlock()
	}
	h.scanRecords(ctx, records, kind, errors.Join(errs...))
	// Forget drain marks whose records never became generations (dead or
	// reclaimed entries). Only clean up our own marks: the other namespace
	// can be between marking and pinning its generations.
	h.mu.Lock()
	for _, id := range marked {
		if h.generations[id] == nil {
			delete(h.drainOnly, id)
		}
	}
	h.mu.Unlock()
}

func (h *Hub) scanRecords(ctx context.Context, records []core.Discovered, kind string, err error) {
	defer h.requestRetirement()
	if kind == "core" {
		h.beginCoreInventory()
		defer h.endCoreInventory()
	}
	completeDiscovery := err == nil
	completeCensus := true
	if err != nil {
		h.mu.Lock()
		h.markIncompleteLocked(kind)
		h.mu.Unlock()
	}
	seen := map[string]bool{}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, d := range records {
		if ctx.Err() != nil {
			h.mu.Lock()
			h.markIncompleteLocked(kind)
			completeCensus = false
			h.mu.Unlock()
			completeDiscovery = false
			break
		}
		id := d.Record.ID
		if id == "" {
			id = d.Name
		}
		// Leave proven-dead records unseen so the complete-census retirement
		// below also removes a previously failed generation and its entries.
		if !d.Authenticated && d.Dead {
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		if !d.Authenticated {
			h.mu.Lock()
			id := d.Record.ID
			if id == "" {
				id = d.Name
			}
			g := h.generations[id]
			if g == nil {
				record := d.Record
				if record.Kind == "" {
					record.Kind = kind
				}
				g = &generation{record: record}
				h.generations[id] = g
			}
			h.setGenerationErrorLocked(g, d.Err)
			h.markIncompleteLocked(kind)
			completeCensus = false
			h.mu.Unlock()
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			g := h.beginSetup(d.Record)
			defer h.endSetup(g)
			h.mu.Lock()
			c := g.clients[harnessRole]
			h.mu.Unlock()
			if c == nil || c.Err() != nil {
				var err error
				c, err = h.attachRecord(ctx, d.Record)
				if err != nil {
					h.mu.Lock()
					completeCensus = false
					h.markIncompleteLocked(kind)
					h.mu.Unlock()
					return
				}
				g = h.adopt(d.Record, c)
			}
			h.census(ctx, g, c)
			h.mu.Lock()
			if h.generations[g.record.ID] != g || g.clients[harnessRole] != c || g.err != nil ||
				(kind == "core" && !h.coreGenerationVerifiedLocked(g)) {
				completeCensus = false
			}
			h.mu.Unlock()
			if kind == "shard" {
				h.drainScannedShard(ctx, g, c)
			}
		}()
	}
	wg.Wait()

	// Complete discovery plus an absent record and dead connection proves that
	// the generation retired. End reconnect rather than leaving a ghost census.
	if completeDiscovery && ctx.Err() == nil {
		h.mu.Lock()
		if completeCensus {
			for id, g := range h.generations {
				if g.record.Kind != kind {
					continue
				}
				if !seen[id] && g.setupUsers == 0 && g.inflight == 0 && g.liveClientLocked() == nil {
					h.forgetGenerationLocked(id, g)
				}
			}
		}
		h.mu.Unlock()
	}
}
func (h *Hub) census(ctx context.Context, g *generation, c *core.Client) {
	h.censusRole(ctx, g, c, nil)
}

// only is used by exec reconnect so it cannot replace harness attachments.
// A role-only retry leaves discovery uncertainty unchanged: needsReattach and
// the dead slot make that role's rows incomplete until recovery succeeds.
func (h *Hub) censusRole(ctx context.Context, g *generation, c *core.Client, only *connectionRole) {
	full := only == nil
	fullCore := full && (g.record.Kind == "" || g.record.Kind == "core")
	if fullCore {
		h.beginCoreInventory()
		defer h.endCoreInventory()
	}
	h.mu.Lock()
	if h.generations[g.record.ID] != g || (full && g.clients[harnessRole] != c) {
		h.mu.Unlock()
		return
	}
	if g.coreShardCapable && !tenantCapable(c) {
		if fullCore {
			h.clearCoreGenerationVerifiedLocked(g)
		}
		h.setGenerationErrorLocked(g, errCoreShardInventory)
		h.markIncompleteLocked(g.record.Kind)
		h.mu.Unlock()
		return
	}
	errVersion := g.errVersion
	if fullCore {
		h.clearCoreGenerationVerifiedLocked(g)
	}
	h.mu.Unlock()
	complete, uncertain := false, false
	if full {
		defer func() {
			h.mu.Lock()
			if complete && h.generations[g.record.ID] == g && g.clients[harnessRole] == c &&
				g.errVersion == errVersion {
				h.setGenerationErrorLocked(g, nil)
				if fullCore {
					h.markCoreGenerationVerifiedLocked(g, c)
				}
			}
			h.mu.Unlock()
		}()
	}
	var collected *core.Inventory
	var members map[string]bool
	if tenantCapable(c) {
		h.mu.Lock()
		h.coreShards = true
		h.mu.Unlock()
		inv, membership, err := correlatedCoreInventory(ctx, c)
		if err == nil {
			err = h.correlateCoreShardEntries(g, c, inv, membership)
		}
		if err != nil {
			h.mu.Lock()
			h.setGenerationErrorLocked(g, coreShardInventoryError(err))
			h.markIncompleteLocked(g.record.Kind)
			h.mu.Unlock()
			return
		}
		collected, members = &inv, membership
	}
	for after := ""; ; {
		var inv core.Inventory
		var err error
		if collected != nil {
			inv = *collected
		} else {
			inv, err = c.List(ctx, core.ListOptions{After: after})
		}
		if err != nil {
			h.mu.Lock()
			if only == nil {
				h.setGenerationErrorLocked(g, err)
				h.markIncompleteLocked(g.record.Kind)
				uncertain = true
			}
			h.mu.Unlock()
			return
		}
		for _, st := range inv.Children {
			if collected == nil && (g.record.Kind == "" || g.record.Kind == "core") && !allocatedChild(c.Endpoint().ID, st.ChildID) {
				h.mu.Lock()
				h.setGenerationErrorLocked(g, errCoreShardInventory)
				h.markIncompleteLocked(g.record.Kind)
				if full {
					uncertain = true
				}
				h.mu.Unlock()
				return
			}
			if st.State == "reserved" {
				continue
			}
			if st.Acked {
				h.mu.Lock()
				wake := false
				if e := h.entries[h.rawIDs[st.ChildID]]; e != nil && e.generation == g && e.exitSeen &&
					(only == nil || e.role == *only) && (g.record.Kind == "shard" || (e.coreShard && e.shardDurable) || (!e.coreShard && e.needsReattach)) {
					e.status.Acked = true
					wake = h.retireEntryLocked(e)
				}
				h.mu.Unlock()
				if wake {
					h.requestRetirement()
				}
				continue
			}
			h.mu.Lock()
			e := h.entries[h.rawIDs[st.ChildID]]
			role := childRole(g.record.Kind, st.Session)
			if e != nil {
				role = e.role
			}
			if only != nil && role != *only {
				h.mu.Unlock()
				continue
			}
			if e == nil {
				h.mu.Unlock()
				// Inventory may precede a durable Ack that already reclaimed the entry.
				owner, err := h.roleClient(ctx, g, role)
				if err != nil {
					h.mu.Lock()
					e = h.censusEntryLocked(g, st, members)
					if e == nil {
						if full {
							uncertain = true
						}
						h.mu.Unlock()
						return
					}
					e.needsReattach = true
					if only == nil {
						h.markIncompleteLocked(g.record.Kind)
						uncertain = true
					}
					h.mu.Unlock()
					continue
				}
				current, err := owner.Status(ctx, st.ChildID)
				if err == nil && collected != nil && current.ChildID != st.ChildID {
					err = errCoreShardInventory
				}
				if err == nil {
					st = current
				}
				if err != nil {
					h.mu.Lock()
					if only == nil {
						h.setGenerationErrorLocked(g, err)
						h.markIncompleteLocked(g.record.Kind)
						uncertain = true
					}
					h.mu.Unlock()
					continue
				}
				if st.Acked {
					continue
				}
				h.mu.Lock()
				e = h.censusEntryLocked(g, st, members)
			}
			if e == nil || e.generation != g || h.generations[g.record.ID] != g {
				h.markIncompleteLocked(g.record.Kind)
				if full {
					uncertain = true
				}
				h.mu.Unlock()
				return
			}
			h.mu.Unlock()
			roleC, roleErr := h.roleClient(ctx, g, e.role)
			h.mu.Lock()
			if roleErr != nil {
				e.needsReattach = true
				if only == nil {
					h.markIncompleteLocked(g.record.Kind)
					uncertain = true
				}
				h.mu.Unlock()
				continue
			}
			owned := e.attachedClient == roleC && e.status.AttachmentEpoch != 0 && !e.needsReattach
			reattach := e.needsReattach
			// Full Stop makes exactly one orphan-only claim per displaced child
			// (stopReclaiming); its pre-stop census must not spend another.
			leaveToStop := h.stopping && (e.displaced || (e.detachedEpoch != 0 && e.detachedEpoch >= e.ownedEpoch))
			e.updateStatusLocked(st)
			st = e.status
			from := e.seq + 1
			if e.replay != nil && e.replay.reset {
				from = e.replay.from
			}
			if e.recovery != nil && e.recovery.reset {
				from = e.recovery.from
			}
			h.mu.Unlock()
			// An already-owned attachment must not be replaced during a routine list:
			// it may have queued records still draining through the existing sink.
			if !st.Acked && !owned && !leaveToStop {
				if err := h.attach(ctx, e, roleC, from, reattach); err != nil {
					h.mu.Lock()
					if e.displaced {
						// The reclaim loop owns a refused orphan-only claim;
						// an old holder leaves the child fenced.
						h.mu.Unlock()
						continue
					}
					e.needsReattach = true
					if only == nil {
						h.markIncompleteLocked(g.record.Kind)
						uncertain = true
					}
					h.mu.Unlock()
					continue
				}
			}
			h.mu.Lock()
			retry := e.generation.record.Kind != "pty" && e.exitSeen && !st.Acked
			h.mu.Unlock()
			if retry {
				_ = h.persistExit(e)
			}
		}
		if inv.Next == "" {
			break
		}
		after = inv.Next
	}
	if full && !uncertain {
		complete = true
	}
}

// attach subscribes c to the child from sequence from. Only reattach (resync)
// replaces an attachment c already owns: census decides from a listing taken
// before it waited for transportMu, and a Spawn holding that lock attaches the
// child itself. Replacing that fresh epoch would refuse the spawner's first
// input ("attachment epoch was replaced"). A displaced entry reattaches only
// through AttachOrphan (attachRPC), never by replacing a foreign owner.
func (h *Hub) attach(ctx context.Context, e *entry, c *core.Client, from uint64, reattach bool) error {
	return h.attachAs(ctx, e, c, from, reattach, false)
}

// attachAs is attach with an orphan-only mode for reclaim: it sends nothing
// unless the entry is displaced, and then only AttachOrphan.
func (h *Hub) attachAs(ctx context.Context, e *entry, c *core.Client, from uint64, reattach, orphanOnly bool) error {
	e.transportMu.Lock()
	defer e.transportMu.Unlock()
	return h.attachRPC(ctx, e, c, orphanOnly, func() (uint64, bool, error) {
		if e.clientLocked() != c || c == nil || c.Err() != nil {
			return 0, false, wsholder.ErrDetached
		}
		if !reattach {
			owned := e.attachedClient == c && e.status.AttachmentEpoch != 0 && !e.needsReattach
			if owned {
				return 0, true, nil
			}
		}
		if e.replay != nil && e.replay.reset {
			from = e.replay.from
		}
		// Before the first fresh delivery, the pre-store cursor proves nothing
		// about the late-bound sink. Overflow/reconnect must still start at zero.
		if e.recovery != nil && e.recovery.reset {
			from = e.recovery.from
		}
		return from, false, nil
	}, func(f core.Fence) { h.bindAttachLocked(e, c, f) })
}

// bindAttachLocked binds recovery/replay barriers to a successful attach's
// epoch and fence. The caller holds transportMu and Hub.mu.
func (h *Hub) bindAttachLocked(e *entry, c *core.Client, f core.Fence) {
	if e.recovery != nil {
		e.recovery.epoch = f.AttachmentEpoch
	}
	if e.replay != nil {
		if e.generation.record.Kind == "pty" {
			// PTY delivery filters strictly by e.status.AttachmentEpoch, so keep
			// e.replay.epoch bound to f.AttachmentEpoch even if this attach
			// already overflowed e.queue. That lets deliverOne clear
			// e.replay.reset on the first delivered record of this epoch so the
			// follow-up resync resumes from e.seq+1 without duplicating records.
			e.replay.epoch = f.AttachmentEpoch
			e.replay.fence = f.NextSeq
			e.replay.order = f.ReplyOrder
		} else if (e.overflowClient == c && f.AttachmentEpoch <= e.overflowEpoch) || e.resyncPending {
			e.replay.epoch = 0
			e.replay.fence = 0
			e.replay.order = 0
		} else {
			e.replay.epoch = f.AttachmentEpoch
			e.replay.fence = f.NextSeq
			e.replay.order = f.ReplyOrder
		}
	}
	// overflowClient/overflowEpoch stay: frames of the overflowed epoch may
	// still be in flight on c, and the new, higher epoch passes the filter.
}

// Once an event is missing, later buffered frames of that attachment must not
// advance the cursor. An overflow is this child's alone: its later frames are
// dropped and resync replays from the last delivered record once the child's
// consumer drained its queue; the shared connection stays open.
func (e *entry) enqueueLocked(d delivery) bool {
	if e.overflowClient == d.client && d.event.AttachmentEpoch <= e.overflowEpoch {
		return false
	}
	select {
	case e.queue <- d:
		return true
	default:
		e.overflowClient, e.overflowEpoch = d.client, d.event.AttachmentEpoch
		e.resyncPending = true
		return false
	}
}

// dispatchEvent runs synchronously on c's reader goroutine via SetEventHandler.
// It must stay strictly non-blocking and must never call sinks, acquire
// transportMu, or perform RPCs. A detached frame is only recorded here (even
// if overflow drops it); it is settled under transportMu (settleDetachLocked).
func (h *Hub) dispatchEvent(g *generation, c *core.Client, ev core.Event) {
	h.mu.Lock()
	e := h.entries[h.rawIDs[ev.ChildID]]
	if e != nil && e.generation == g && e.clientLocked() == c {
		if ev.Op == "detached" && ev.AttachmentEpoch > e.detachedEpoch {
			e.detachedEpoch = ev.AttachmentEpoch
		}
		if e.enqueueLocked(delivery{event: ev, client: c}) && ev.Op == "exit" && (g.record.Kind == "shard" || e.coreShard) {
			e.shardExitClient = c
		}
	}
	h.mu.Unlock()
}

func (h *Hub) demux(g *generation, role connectionRole, c *core.Client) {
	defer h.wg.Done()
	// With SetEventHandler installed, c.Events() stays empty until c's reader
	// finishes and closes it; draining any residual event preserves FIFO order.
	for ev := range c.Events() {
		h.dispatchEvent(g, c, ev)
	}
	h.mu.Lock()
	if h.closed || h.generations[g.record.ID] != g || g.clients[role] != c {
		h.mu.Unlock()
		return
	}
	// Role loss is an entry-level detachment, not failed holder discovery.
	// A live sibling slot can still enumerate and shut down this holder.
	// Mark only children on this role for reattach; status refreshes cannot
	// clear needsReattach until a fresh Attach succeeds.
	for _, e := range h.entries {
		if e.generation == g && e.role == role {
			e.needsReattach = true
			e.status.AttachmentEpoch = 0
		}
	}
	if g.record.Kind == "shard" {
		scan := h.shardScan
		h.mu.Unlock()
		h.reconnectShard(g, role, c, scan)
		return
	}
	h.wg.Add(1)
	h.mu.Unlock()
	go func() {
		defer h.wg.Done()
		delay := time.NewTimer(100 * time.Millisecond)
		defer delay.Stop()
		for {
			select {
			case <-h.done:
				return
			case <-delay.C:
			}
			h.mu.Lock()
			retired := h.closed || h.generations[g.record.ID] != g
			h.mu.Unlock()
			if retired {
				return
			}
			if role == execRole {
				h.mu.Lock()
				if h.closed || h.generations[g.record.ID] != g || g.retiring {
					h.mu.Unlock()
					return
				}
				g.setupUsers++
				h.mu.Unlock()
				g.setupMu.Lock()
				setup := g
				ctx, cancel := h.callContext()
				replacement, err := h.roleClient(ctx, setup, role)
				if err == nil {
					h.censusRole(ctx, g, replacement, &role)
				}
				cancel()
				h.endSetup(setup)
				if err != nil {
					h.scanNonShards(false)
				}
			} else {
				h.scanNonShards(false)
			}
			h.mu.Lock()
			connected := h.roleConnectedLocked(g, role)
			closed := h.closed || h.generations[g.record.ID] != g
			h.mu.Unlock()
			if closed || connected {
				return
			}
			delay.Reset(time.Second)
		}
	}()
}

// roleConnectedLocked reports whether role recovery has no pending attachments.
// The caller holds Hub.mu.
func (h *Hub) roleConnectedLocked(g *generation, role connectionRole) bool {
	if g.clients[role] == nil || g.clients[role].Err() != nil {
		return false
	}
	for _, e := range h.entries {
		// Displaced entries belong to the reclaim loop.
		if e.generation == g && e.role == role && e.status.State != "reserved" && e.needsReattach && !e.displaced {
			return false
		}
	}
	return true
}

func translate(ev core.Event) wsholder.Event {
	v := wsholder.Event{Event: ev.Op, PayloadPID: ev.PayloadPID, CPUAdvisory: ev.CPUAdvisory, Seq: ev.Seq, Stream: ev.Stream, Data: ev.Data, Partial: ev.Partial, From: ev.FromSeq, To: ev.ToSeq, Conn: ev.AttachmentEpoch,
		At: ev.At, Anchor: ev.Anchor, Index: ev.Index, Next: ev.Next, Through: ev.Through, Sent: ev.Sent, Dropped: ev.Dropped, Final: ev.Final, LostBefore: ev.LostBefore}
	if ev.Op == "output" {
		offset, combined := int64(ev.StreamOffset), int64(ev.CombinedOffset)
		v.Offset = &offset
		v.CombinedOffset = &combined
	}
	if ev.Exit != nil {
		v.ExitCode = &ev.Exit.Code
		v.Signal = signalNumber(ev.Exit.Signal)
		v.Reason = ev.Exit.Reason
		v.Detail = ev.Exit.Detail
		v.StoppedAt = ev.Exit.StoppedAt
		if ev.Exit.Signal != "" && v.Signal == nil {
			v.Reason = ev.Exit.Signal
		}
	}
	if ev.Totals != nil {
		total := int64(ev.Totals.Combined)
		v.OutputBytes = &total
		v.StreamBytes = map[string]int64{"stdout": int64(ev.Totals.Stdout), "stderr": int64(ev.Totals.Stderr)}
	}
	return v
}
func (h *Hub) deliver(id string, e *entry) {
	defer h.wg.Done()
	defer close(e.workerDone)
	var auditEpoch uint64
	for {
		select {
		case <-h.done:
			return
		case <-e.done:
			if e.generation == nil || (e.generation.record.Kind != "shard" && !e.coreShard) {
				return
			}
			for {
				select {
				case <-h.done:
					return
				case d := <-e.queue:
					h.deliverOne(id, e, d, &auditEpoch)
				default:
					return
				}
			}
		case d := <-e.queue:
			h.deliverOne(id, e, d, &auditEpoch)
			h.resync(e)
		}
	}
}

// resync reattaches an overflowed child on its still-open connection from the
// last delivered record, once every frame queued before the overflow has been
// delivered (deliver runs it after each frame). Frames of the overflowed epoch
// still in flight are dropped by enqueueLocked; the new epoch's are not.
func (h *Hub) resync(e *entry) {
	h.mu.Lock()
	c := e.overflowClient
	if !e.resyncPending || len(e.queue) != 0 || c == nil || e.clientLocked() != c || c.Err() != nil || h.entries[e.id] != e {
		h.mu.Unlock()
		return
	}
	e.resyncPending = false
	from := e.seq + 1
	if e.replay != nil && e.replay.reset {
		from = e.replay.from
	}
	// Before the first fresh delivery, the pre-store cursor proves nothing
	// about the late-bound sink. Overflow/reconnect must still start at zero.
	if e.recovery != nil && e.recovery.reset {
		from = e.recovery.from
	}
	h.mu.Unlock()
	ctx, cancel := h.callContext()
	attachFn := h.attachForResync
	var err error
	if attachFn != nil {
		err = attachFn(ctx, e, c, from)
	} else {
		err = h.attach(ctx, e, c, from, true)
	}
	cancel()
	if err == nil {
		return
	}
	h.mu.Lock()
	// A displaced entry's refused orphan-only claim belongs to the reclaim
	// loop (or stays fenced on an old holder), not to census reattach.
	if e.clientLocked() == c && c.Err() == nil && !e.displaced {
		// Mark needsReattach so neither Status refreshes nor census's
		// updateStatusLocked can hide the failed resync behind the old epoch.
		e.needsReattach = true
		h.markIncompleteLocked(e.generation.record.Kind)
	}
	h.mu.Unlock()
}

func (h *Hub) deliverOne(id string, e *entry, d delivery, auditEpoch *uint64) {
	e.transportMu.Lock()
	h.mu.Lock()
	current := e.clientLocked() == d.client
	// Settle before the recovery/PTY epoch filters: a foreign epoch merged
	// into status must not hide a genuine detached frame. transportMu is held
	// so an own re-attach's frame compares against its recorded ownedEpoch.
	if current && d.event.Op == "detached" && h.settleDetachLocked(e) {
		defer h.logDisplaced(e)
	}
	e.transportMu.Unlock()
	if !current {
		h.mu.Unlock()
		return
	}
	ev := d.event
	recovery := e.recovery
	beginRecovery := false
	if recovery != nil {
		if ev.AttachmentEpoch != recovery.epoch {
			h.mu.Unlock()
			return
		}
		if recovery.reset {
			recovery.reset = false
			e.seq = 0
			beginRecovery = true
		}
	}
	if e.generation.record.Kind == "pty" {
		if ev.AttachmentEpoch != e.status.AttachmentEpoch {
			h.mu.Unlock()
			return
		}
		if r := e.replay; r != nil && r.epoch == ev.AttachmentEpoch && r.reset {
			e.seq = 0
			if r.from > 0 {
				e.seq = r.from - 1
			}
			r.reset = false
		}
	}
	if ev.Seq != 0 && ev.Seq <= e.seq {
		if r := e.replay; r != nil && r.epoch != 0 && r.epoch == ev.AttachmentEpoch && ev.StreamOrder >= r.order {
			// Core replay rewind: allow rewinding e.seq on events decoded
			// after the active replay's RPC reply (including coalesced
			// replays) until the matching replay_done fence arrives.
			r.reset = false
			e.seq = ev.Seq - 1
		} else {
			h.mu.Unlock()
			return
		}
	}
	if ev.Op == "payload_pid" && ev.PayloadPID > 0 {
		e.status.PayloadPID = ev.PayloadPID
	}
	if ev.CPUAdvisory != nil && (ev.Op == "cpu_advisory" || ev.Op == "exit") && e.status.CPUAdvisory == nil {
		e.status.CPUAdvisory = ev.CPUAdvisory
	}
	// Attach status recovers metadata lost before subscription or resync.
	cpuAdvisory := e.status.CPUAdvisory
	if ev.Op == "exit" && ev.CPUAdvisory == nil {
		ev.CPUAdvisory = cpuAdvisory
	}
	payloadPID := e.status.PayloadPID
	if ev.Op == "exit" && ev.PayloadPID == 0 {
		ev.PayloadPID = payloadPID
	}
	sinks := append([]wsholder.Sink(nil), h.sinks...)
	audit := e.status.Audit
	next := e.attachedNext
	// Spawn/attach's status may still be being copied by its caller. Audit
	// events themselves prove negotiation for this connection as well.
	if ev.Op == "audit" || ev.Op == "audit_fence" {
		audit = 1
	}
	if e.launch.RingSkip != "" {
		audit = 1
	}
	h.mu.Unlock()
	if beginRecovery {
		for _, sink := range sinks {
			sink.HolderEvent(id, wsholder.Event{Event: "exec_replay_begin"})
		}
	}
	if audit != 0 && *auditEpoch != ev.AttachmentEpoch {
		for _, sink := range sinks {
			sink.HolderEvent(id, wsholder.Event{Event: wsholder.EventAuditAttached, Next: next, Conn: ev.AttachmentEpoch})
		}
		*auditEpoch = ev.AttachmentEpoch
	}
	if ev.Op == "detached" {
		for _, sink := range sinks {
			sink.HolderEvent(id, wsholder.Event{Event: wsholder.EventAuditDetached, Conn: ev.AttachmentEpoch})
		}
	} else if ev.Op != "replay_done" {
		for _, sink := range sinks {
			sink.HolderEvent(id, translate(ev))
		}
	}
	h.mu.Lock()
	wakeRetirement := false
	if ev.Seq > e.seq {
		e.seq = ev.Seq
	}
	if ev.Op == "gap" && ev.ToSeq > 0 && ev.ToSeq-1 > e.seq {
		e.seq = ev.ToSeq - 1
	}
	if ev.Op == "exit" {
		e.status.Exit = ev.Exit
		e.status.State = "exited"
		e.status.PID = 0
		if !e.exitSeen {
			e.exitSeen = true
			h.dirtyShardLocked(e.generation)
			if e.generation.shard.pending() {
				wakeRetirement = true
			}
			close(e.exitDelivered)
		}
	}
	if ev.Op == "replay_done" && e.replay != nil {
		if e.generation.record.Kind == "pty" {
			if e.replay.epoch == ev.AttachmentEpoch {
				close(e.replay.done)
				e.replay = nil
			}
		} else if e.replay.epoch != 0 && e.replay.epoch == ev.AttachmentEpoch && ev.StreamOrder >= e.replay.order && ev.ToSeq >= e.replay.fence {
			// Clear at the matching replay_done fence decoded after this
			// replay's RPC reply, even for empty/forward or coalesced replays,
			// while ignoring earlier queued replay_done frames with the same
			// (epoch, fence).
			e.replay = nil
		}
	}
	h.mu.Unlock()
	if wakeRetirement {
		h.requestRetirement()
	}
	if recovery == nil && ev.Op == "replay_done" && payloadPID > 0 {
		// A census attach can precede ReplayRestored. Refresh identity without
		// releasing the restored job's output and exit barrier.
		for _, sink := range sinks {
			sink.HolderEvent(id, wsholder.Event{Event: "payload_pid", PayloadPID: payloadPID})
		}
	}
	if recovery == nil && ev.Op == "replay_done" && cpuAdvisory != nil {
		for _, sink := range sinks {
			sink.HolderEvent(id, wsholder.Event{Event: "cpu_advisory", CPUAdvisory: cpuAdvisory})
		}
	}
	if recovery != nil && ev.Op == "replay_done" {
		for _, sink := range sinks {
			sink.HolderEvent(id, wsholder.Event{Event: "exec_replay_done", PayloadPID: payloadPID, CPUAdvisory: cpuAdvisory})
		}
		// Clearing the consumer gate precedes the durable retry. Both calls
		// run outside Hub.mu and transportMu, on the ordered delivery worker.
		h.mu.Lock()
		e.recovery = nil
		exited := e.exitSeen
		h.mu.Unlock()
		if exited {
			_ = h.persistExit(e)
		}
		close(recovery.done)
	}
	if ev.Op == "exit" && e.generation.record.Kind != "pty" {
		_ = h.persistExit(e)
	}
}

type onExitPersistError struct{ err error }

func (e onExitPersistError) Error() string { return e.err.Error() }
func (e onExitPersistError) Unwrap() error { return e.err }

func fallbackShardStartedAt(genStartedAt, stoppedAt string) string {
	for _, candidate := range []string{genStartedAt, stoppedAt} {
		if candidate == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, candidate); err == nil && !t.IsZero() {
			return candidate
		}
	}
	return ""
}

func (h *Hub) persistExit(e *entry) (persistErr error) {
	e.persistMu.Lock()
	defer e.persistMu.Unlock()
	h.mu.Lock()
	if e.coreShard && h.entries[e.id] != e {
		// A retry may already be waiting on persistMu when another attempt
		// retires the entry. Keep its terminal outcome without another Ack.
		err := e.persistErr
		h.mu.Unlock()
		return err
	}
	if e.status.Acked {
		h.mu.Unlock()
		return nil
	}
	if !e.exitSeen || e.status.Exit == nil {
		h.mu.Unlock()
		return errors.New("child exit has not been delivered")
	}
	if e.coreShard {
		if e.generation.retiring {
			h.retryCoreShardExitLocked(e)
			h.mu.Unlock()
			return wsholder.ErrExitAckPending
		}
		e.generation.inflight++
		defer h.endAdmission(e.generation)
		defer func() {
			h.mu.Lock()
			e.persistErr = persistErr
			if persistErr != nil {
				h.retryCoreShardExitLocked(e)
			}
			h.mu.Unlock()
		}()
	}
	st := e.status
	c := e.clientLocked()
	persisted := e.shardDurable
	h.mu.Unlock()
	exit := st.Exit
	if c == nil {
		// A generation known only from discovery (no authenticated client), or
		// one being retired: nothing can read or acknowledge the child now. The
		// failure stays recorded, so a later listing or census retries it.
		h.mu.Lock()
		e.persistErr = wsholder.ErrDetached
		h.mu.Unlock()
		return wsholder.ErrDetached
	}
	if st.StartedAt == "" && !persisted {
		var current core.Status
		var err error
		if c.Err() == nil {
			ctx, cancel := h.callContext()
			current, err = c.Status(ctx, e.raw)
			cancel()
		} else {
			err = c.Err()
		}
		if err == nil {
			h.mu.Lock()
			e.updateStatusLocked(current)
			st = e.status
			h.mu.Unlock()
		} else if (e.generation.record.Kind != "shard" && !e.coreShard) || c.Err() == nil {
			return err
		} else {
			st.StartedAt = fallbackShardStartedAt(e.generation.record.StartedAt, exit.StoppedAt)
		}
	}
	var startedAt float64
	if st.StartedAt != "" {
		if started, parseErr := time.Parse(time.RFC3339Nano, st.StartedAt); parseErr == nil && !started.IsZero() {
			startedAt = float64(started.UnixNano()) / float64(time.Second)
		}
	}
	desc := wsholder.Descriptor{ID: e.id, Session: st.Session, StartedAt: startedAt}
	durable := wsholder.Exit{ExitCode: &exit.Code, Signal: signalNumber(exit.Signal), Reason: exit.Reason, StoppedAt: exit.StoppedAt, Detail: exit.Detail}
	if exit.Signal != "" && durable.Signal == nil {
		durable.Reason = exit.Signal
	}
	var err error
	if !persisted && e.generation.record.Kind != "pty" && h.opts.OnExit != nil {
		err = h.opts.OnExit(desc, durable)
		if err != nil && (e.generation.record.Kind == "shard" || e.coreShard) {
			err = onExitPersistError{err: err}
		}
	}
	if err == nil {
		persisted = true
		ctx, cancel := h.callContext()
		err = c.Ack(ctx, e.raw)
		if err != nil && e.generation.record.Kind == "shard" && c.Err() != nil && h.shardRetiredOnDisk(ctx, e.generation.record) {
			err = nil
		}
		cancel()
	}
	h.mu.Lock()
	if persisted && e.coreShard {
		e.shardDurable = true
		if h.generations[e.generation.record.ID] == nil {
			// The physical generation is gone, not merely its bounded result.
			// Release a durable local exit without manufacturing an Ack.
			h.retireEntryLocked(e)
			h.mu.Unlock()
			h.requestRetirement()
			return nil
		}
	} else if persisted && e.generation.record.Kind == "shard" {
		e.shardDurable = true
		// Retirement may have raced the failed Ack and its disk probe.
		if h.generations[e.generation.record.ID] != e.generation {
			err = nil
		}
	}
	e.persistErr = err
	if h.expireCoreShardExitLocked(e, c, err) {
		h.mu.Unlock()
		h.requestRetirement()
		return err
	}
	if err == nil {
		e.status.Acked = true
		h.retireEntryLocked(e)
	}
	h.mu.Unlock()
	if err == nil {
		h.requestRetirement()
	}
	return err
}

// A reply can describe the child before events or an Ack handled while that
// request was in flight. Terminal state and successful acknowledgement persist.
// The caller holds Hub.mu.
func (e *entry) updateStatusLocked(st core.Status) {
	previous := e.status
	if previous.CPUAdvisory != nil {
		st.CPUAdvisory = previous.CPUAdvisory
	}
	if st.PayloadPID <= 0 {
		st.PayloadPID = previous.PayloadPID
	}
	st.Acked = st.Acked || previous.Acked
	st.AttachmentEpoch = max(st.AttachmentEpoch, previous.AttachmentEpoch)
	st.NextSeq = max(st.NextSeq, previous.NextSeq)
	if previous.State == "exited" || e.exitSeen {
		st.State, st.PID = "exited", 0
		if previous.Exit != nil {
			st.Exit = previous.Exit
		}
	}
	e.status = st
}

// attachRecord permits deterministic transport barriers in scan tests.
func (h *Hub) attachRecord(ctx context.Context, r core.Record) (*core.Client, error) {
	if h.attachGeneration != nil {
		return h.attachGeneration(ctx, r)
	}
	return core.Attach(ctx, r)
}
