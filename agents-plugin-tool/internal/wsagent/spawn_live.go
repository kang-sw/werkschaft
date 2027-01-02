package wsagent

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// spawnAgentID is the snapshot row identity shared by publication and reseeding.
// Retained name check: older daemons persisted the pi: prefix for all hosted
// children, regardless of their harness (TestAgentSpawnHostedWorkerRows).
const spawnAgentIDPrefix = "pi:"

func spawnAgentID(replyID string) string { return spawnAgentIDPrefix + replyID }

func stateBundleTier(st State) string {
	if st.TierBundle == "" {
		return ""
	}
	return st.TierBundleTier
}

// SpawnAgentEvent projects a daemon conversation onto the ordinary subagent
// feed. The prefix separates daemon ids from the harness's own ids. Keep
// legacy reducer statuses here; the dashboard derives Pi sleep/deleted labels
// at render time so older snapshot writers can still retain these rows.
func SpawnAgentEvent(st State, key string) wslive.Event {
	// An explicit empty list clears the previous activity on the row.
	batches := make([]json.RawMessage, 0, len(st.Batches))
	for _, batch := range st.Batches {
		raw, _ := json.Marshal(batch)
		batches = append(batches, raw)
	}
	return spawnAgentEventWithBatches(st, key, spawnAgentID(st.ID), batches)
}

func spawnAgentEventWithBatches(st State, key, agentID string, batches []json.RawMessage) wslive.Event {
	status := wslive.StatusDone
	switch {
	case st.Status == StatusClosed:
		// Closed records have no live diagnostic; closing settles the row
		// identically before and after its loop leaves the runner.
		status = wslive.StatusDone
	case st.Status == StatusRunning || (!st.WakeBlocked && st.Held > 0):
		status = wslive.StatusRunning
	case st.Error != "":
		status = wslive.StatusFailed
	}
	label := st.Label
	if label == "" {
		label = "subagent " + st.ID
	}
	// Retained name check: the live agent id prefix of a Pi child row is persisted in
	// snapshots written by older daemons (TestAgentSpawnHostedWorkerRows).
	showLiveness := st.Status != StatusClosed && (!st.WakeBlocked || st.Status == StatusRunning)
	holding := showLiveness && st.Holding
	ev := wslive.Event{Kind: wslive.KindAgent, AgentID: agentID,
		AgentKind: wslive.AgentKindPi, Harness: st.Backend, Label: label, Status: status,
		Model: st.Model, Effort: st.Effort, TierBundle: st.TierBundle, TierBundleTier: stateBundleTier(st), Observed: st.Observed, SessionKey: key,
		ContextTokens: st.ContextTokens, OutputTps: st.OutputTps,
		ContextCompaction: cloneUsageCompaction(st.ContextCompaction),
		ActiveMs:          st.ActiveMs,
		LastTurnStartedAt: st.LastTurnStartedAt,
		Holding:           holding,
		HoldingShell:      holding && st.HoldingShell,
		Alive:             showLiveness && (st.Process || st.LiveExec),
		Compacting:        showLiveness && st.Compacting,
		Compactions:       st.Compactions, CompactionWarnings: st.CompactionWarnings, CompactOrigin: st.CompactOrigin,
		Batches:           batches}
	if st.Status == StatusRunning {
		ev.TurnStartedAt = st.TurnStartedAt
	}
	if showLiveness {
		// The open union segment rides every live worker, including a
		// holding/idle one waiting on a child, exec job, or background
		// task. Closed and dead-binding idle rows are not live, so they
		// carry no stale open start into the parent's snapshot.
		ev.ActivityStartedAt = st.ActivityStartedAt
	}
	if st.ContextWindow > 0 {
		window := float64(st.ContextWindow)
		ev.ContextWindow = &window
	}
	if showLiveness && st.BackgroundTasks > 0 {
		ev.BackgroundTasks = st.BackgroundTasks
	}
	if st.Parent != nil && st.Parent.Kind == ParentConversation {
		ev.ParentID = spawnAgentID(st.Parent.ReplyID)
	}
	return ev
}

// SpawnAgentEvents reconciles all own response evidence after a coalesced
// parent wake or holder replay, while projecting the lifecycle only once.
func SpawnAgentEvents(st State, key string) []wslive.Event {
	return appendSpawnAgentEvents(make([]wslive.Event, 0, 1+len(st.Observations)), st, key)
}

// appendSpawnAgentEvents reuses only the outer event storage. Observations and
// batch payloads retain the same independent allocation/ownership as publication.
func appendSpawnAgentEvents(out []wslive.Event, st State, key string) []wslive.Event {
	return appendSpawnAgentEventRow(out, SpawnAgentEvent(st, key), st.Observations)
}

// appendSpawnAgentEventsCached reuses caller-supplied read-only marshaled
// batches (clipped cap == len) for internal seedSpawnRows passes.
func appendSpawnAgentEventsCached(out []wslive.Event, st State, key, agentID string, rawBatches []json.RawMessage) []wslive.Event {
	return appendSpawnAgentEventRow(out, spawnAgentEventWithBatches(st, key, agentID, rawBatches), st.Observations)
}

func appendSpawnAgentEventRow(out []wslive.Event, row wslive.Event, observations []wslive.ModelObservation) []wslive.Event {
	if len(observations) == 0 {
		return append(out, row)
	}
	row.Observed = nil
	out = append(out, row)
	for _, o := range observations {
		ev := row
		ev.Batches, ev.Model, ev.Effort, ev.ContextTokens, ev.OutputTps = nil, "", "", nil, nil
		ev.ContextWindow, ev.ContextCompaction = nil, nil
		observed := o
		ev.Observed = &observed
		out = append(out, ev)
	}
	return out
}

// Lineage is SpawnLead's lookup: id's state from its record alone, open or
// closed, so only its identity and spawn edge (ID, Parent) are meaningful.
// Unlike Get it reads no file: Get relists the conversation's inbox for its
// held count, and a watcher walking the chain on every descendant event made
// that the daemon's hottest directory listing.
func (r *Runner) Lineage(id string) (State, error) {
	rec, ok := r.memoryRecordOf(id)
	if !ok {
		return State{}, errUnknown
	}
	return closedState(rec), nil
}

// SpawnLead traces a spawned conversation to its owning lead, failing closed
// for an unknown or malformed parent chain. get must be a read-only lookup.
func SpawnLead(st State, get func(string) (State, error)) string {
	seen := map[string]bool{st.ID: true}
	for st.Parent != nil {
		p := *st.Parent
		switch p.Kind {
		case ParentLead:
			return p.ReplyID
		case ParentConversation:
			if seen[p.ReplyID] {
				return ""
			}
			seen[p.ReplyID] = true
			next, err := get(p.ReplyID)
			if err != nil {
				return ""
			}
			st = next
		default:
			return ""
		}
	}
	return ""
}

// SpawnTree lists parent's descendants in parent-before-child order, including
// closed records so an already displayed running row can settle on close.
func SpawnTree(parent ParentRef, children func(ParentRef) []State) []State {
	var out []State
	seen := map[string]bool{parent.ReplyID: true}
	var walk func(ParentRef)
	walk = func(p ParentRef) {
		for _, st := range children(p) {
			if seen[st.ID] {
				continue
			}
			seen[st.ID] = true
			out = append(out, st)
			walk(ParentRef{Kind: ParentConversation, ReplyID: st.ID})
		}
	}
	walk(parent)
	return out
}

// refreshSpawnNode re-snapshots a recheck candidate from its current
// resident conv when one exists (an unpark may have swapped the conv since
// collection), else refreshes parked exec liveness for a nonresident row
// so a job that started or ended after collection is observed. Locks are
// never nested: r.mu is released before any c.mu is taken.
func (c *conv) refreshSpawnNode(n *spawnNode) {
	if cur := c.r.resident(n.id); cur != nil {
		n.conv = cur
		cur.fillSpawnNode(n)
		return
	}
	if n.conv != nil {
		n.conv.fillSpawnNode(n)
		return
	}
	c.r.mu.Lock()
	parked := c.r.parked[n.id]
	c.r.mu.Unlock()
	n.liveExec = parked && c.r.observedExecLive(n.id) > 0
}

// seedSpawnRows runs only in the owning conversation's loop (or before it
// starts). Its writer stays the sole snapshot writer; hosted intake stays off.
func (c *conv) seedSpawnRows() {
	if !c.spawnDirty {
		return
	}
	now := c.r.opts.Now()
	if now.Before(c.spawnNext) {
		// Keep the invalidation until the trailing refresh: no further child
		// event or 30-second heartbeat is required to publish the latest rows.
		if c.spawnTimer == nil {
			c.spawnTimer = time.NewTimer(c.spawnNext.Sub(now))
		}
		return
	}
	if c.spawnTimer != nil {
		c.spawnTimer.Stop()
		c.spawnTimer = nil
	}
	c.spawnNext = now.Add(time.Second)
	c.spawnDirty = false
	if c.spawnScratch == nil {
		c.spawnScratch = &spawnSeedScratch{}
	}
	scratch := c.spawnScratch
	defer scratch.release()
	kind := ParentConversation
	if c.rec.Lead {
		kind = ParentLead
	}
	// Only row identity and compaction counts are read, so the lean row list
	// stands in for a whole snapshot.
	existing := c.live.st.AgentRows()
	// known is keyed by raw reply ID (projected prefix stripped), so the
	// per-node membership checks below allocate no projected ID string.
	if scratch.known == nil {
		scratch.known = make(map[string]bool, len(existing))
	}
	if scratch.rows == nil {
		scratch.rows = make(map[string]wslive.AgentRow, len(existing))
	}
	if scratch.agentIDs == nil {
		scratch.agentIDs = make(map[string]string, len(existing))
	}
	known, rows, agentIDs := scratch.known, scratch.rows, scratch.agentIDs
	for _, a := range existing {
		rows[a.ID] = a
		if id, ok := strings.CutPrefix(a.ID, spawnAgentIDPrefix); ok {
			known[id] = true
			agentIDs[id] = a.ID
		}
	}
	if c.r.opts.spawnListed != nil {
		c.r.opts.spawnListed(c.rec.ReplyID)
	}
	// Metadata-first selection: one indexed BFS, then cheap snapshots; full
	// State materialization below covers kept rows only.
	nodes := c.r.collectSpawnNodesInto(ParentRef{Kind: kind, ReplyID: c.rec.ReplyID}, scratch)
	keep, protectedKeep, keptCount := selectSpawnNodesInto(nodes, known, scratch)
	// Revalidate before evicting any: a known omitted row, or a selected
	// idle-window row, that became protected since selection (or a known
	// omitted row that settled closed) re-enters with its ancestry, so the
	// eviction below cannot drop ancestors a kept descendant still needs.
	// Rows neither kept nor known skip all lock work.
	for i := range nodes {
		if protectedKeep[i] {
			continue
		}
		isKnown := known[nodes[i].id]
		wasKept := keep[i]
		if !wasKept && !isKnown {
			continue
		}
		c.refreshSpawnNode(&nodes[i])
		if nodes[i].protected() || (!wasKept && isKnown && nodes[i].status == StatusClosed) {
			keptCount += markSpawnAncestry(nodes, i, keep, protectedKeep)
		}
	}
	order := spawnMaterializationOrderInto(nodes, keep, scratch)
	// Reconcile this producer's exact selection before the shared reducer's
	// finished-time/ID tie-break can retain a deselected older idle row.
	omitted := scratch.omitted
	for i := range nodes {
		if !keep[i] && known[nodes[i].id] && nodes[i].status != StatusClosed {
			omitted = append(omitted, spawnAgentID(nodes[i].id))
		}
	}
	scratch.omitted = omitted
	evicted := c.live.st.EvictSpawnRows(omitted)
	if evicted {
		c.live.stateRev++
		c.live.invalidateSeedProjection()
	}
	if keptCount == 0 {
		c.live.invalidateSeedProjection()
		c.live.clearSeedBatchCache()
		return
	}
	restoreMiss := false
	candidates := slices.Grow(scratch.candidates[:0], len(order))
	restoreIDs := slices.Grow(scratch.restoreIDs[:0], len(order))
	for _, i := range order {
		node := &nodes[i]
		var st State
		var wsKey string
		var ok bool
		// Resolve residency now, not at collection: an unpark since then
		// swapped in a fresh conv, and pairing its record with the stale
		// nonresident presentation (or vice versa) would mix two epochs.
		cur := c.r.resident(node.id)
		if cur == nil {
			cur = node.conv
		}
		if cur != nil {
			st = cur.spawnProjectionState()
		} else {
			// Kept closed row: materialize its presentation (and record for
			// the WSKey) only now, never for deselected cold summaries.
			rec, recOK := c.r.memoryRecordOf(node.id)
			if !recOK {
				if node.status == StatusClosed && known[node.id] {
					c.r.scheduleClosedHydration(node.id)
				}
				continue
			}
			wsKey = rec.WSKey
			c.r.mu.Lock()
			st = c.r.memoryClosedState(rec)
			st.LiveExec = c.r.parked[node.id] && c.r.observedExecLive(node.id) > 0
			c.r.mu.Unlock()
		}
		if st.Status == StatusClosed && !known[st.ID] {
			continue
		}
		if st.Status == StatusClosed {
			c.r.scheduleClosedHydration(st.ID)
		}
		if cur != nil {
			wsKey, ok = c.r.memoryWSKeyOf(st.ID)
			if !ok {
				continue
			}
		}
		agentID, hasID := agentIDs[st.ID]
		if !hasID {
			agentID = spawnAgentID(st.ID)
		}
		// A restarted runner counts compactions from zero: the restored row's
		// count wins; a child absent this run republishes the row's count.
		if row, held := rows[agentID]; held {
			child := c.r.resident(st.ID)
			if row.Compactions > st.Compactions {
				if child != nil {
					child.seedCompactions(row.Compactions, row.CompactOrigin)
					st.Compactions, st.CompactOrigin = child.compactionCount()
				} else {
					st.Compactions, st.CompactOrigin = row.Compactions, row.CompactOrigin
				}
			}
			if row.CompactionWarnings > st.CompactionWarnings {
				if child != nil {
					child.seedCompactionWarnings(row.CompactionWarnings)
					st.CompactionWarnings = child.compactionWarnings()
				} else {
					st.CompactionWarnings = row.CompactionWarnings
				}
			}
		}
		// This is an authoritative current selection, including ancestors
		// whose own status remains idle after a descendant wakes.
		if !known[st.ID] {
			// Restoring a row absent from this pass's snapshot can change
			// fences the rows comparison cannot see; force a real apply.
			restoreMiss = true
		}
		restoreIDs = append(restoreIDs, agentID)
		candidates = append(candidates, spawnRowCandidate{st: st, wsKey: wsKey, agentID: agentID})
	}
	scratch.candidates = candidates
	scratch.restoreIDs = restoreIDs
	if len(restoreIDs) > 0 {
		c.live.st.RestoreSpawnRows(restoreIDs)
	}
	// Pre-materialization skip: Evict/Restore, hydration, and compaction
	// seeding above already ran. Skip marshaling/materialization when every
	// projected input, cached batch payload, revision, and AgentRows match.
	if len(candidates) > 0 && c.live.seedCandidatesUnchanged(candidates, evicted, rows, restoreMiss) {
		return
	}
	if len(candidates) > 0 {
		totalEvents := 0
		for i := range candidates {
			totalEvents += 1 + len(candidates[i].st.Observations)
		}
		scratch.events = slices.Grow(scratch.events[:0], totalEvents)
		c.live.seedBatchCache.beginPass()
		for i := range candidates {
			cand := &candidates[i]
			rawBatches := c.live.seedBatchCache.getOrMarshal(cand.agentID, cand.st.Batches)
			scratch.events = appendSpawnAgentEventsCached(scratch.events, cand.st, cand.wsKey, cand.agentID, rawBatches)
		}
		c.live.seedBatchCache.pruneUnseen()
	}
	events := scratch.events
	// Belt-and-suspenders guard (e.g. a batch cache miss or eviction that
	// produced identical marshaled JSON bytes).
	if len(events) > 0 && c.live.seedProjectionUnchanged(events, evicted, rows, restoreMiss) {
		return
	}
	// Ancestors can look finished until the protected descendant's event
	// arrives; retain only after the complete selected tree has been folded.
	release := c.live.st.HoldRetention()
	c.live.applyQuietBatch(events)
	release()
	if len(events) > 0 {
		c.live.storeSpawnSeedProjection(events)
	} else {
		c.live.invalidateSeedProjection()
		c.live.clearSeedBatchCache()
	}
}

// wakeSpawnParents never waits on another conversation's loop. A parent
// refresh reads current records rather than a queued, potentially stale event.
func (r *Runner) wakeSpawnParents(st State) {
	seen := map[string]bool{st.ID: true}
	for st.Parent != nil {
		p := *st.Parent
		if seen[p.ReplyID] {
			return
		}
		seen[p.ReplyID] = true
		if c := r.resident(p.ReplyID); c != nil {
			select {
			case c.spawnC <- struct{}{}:
			default:
			}
		}
		if p.Kind != ParentConversation {
			return
		}
		next, ok := r.memoryRecordOf(p.ReplyID)
		if !ok {
			return
		}
		st = closedState(next) // only the immutable parent edge is needed
	}
}

// scheduleClosedHydration queues only displayed closed children. One worker
// bounds disk concurrency; the pending entry remains until publication so
// repeated parent refreshes coalesce while the read is in flight.
func (r *Runner) scheduleClosedHydration(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	summary, ok := r.closedIndex[id]
	if r.closing || !ok || summary.hydrated || r.closedHydrationPending[id] {
		return
	}
	if r.closedHydrationPending == nil {
		r.closedHydrationPending = map[string]bool{}
	}
	r.closedHydrationPending[id] = true
	if r.closedHydrationRunning {
		return
	}
	r.closedHydrationRunning = true
	r.wg.Add(1)
	go r.hydrateSpawnChildren()
}

func (r *Runner) hydrateSpawnChildren() {
	defer r.wg.Done()
	for {
		r.mu.Lock()
		var id string
		if !r.closing {
			for pending := range r.closedHydrationPending {
				id = pending
				break
			}
		}
		if id == "" {
			r.closedHydrationPending = nil
			r.closedHydrationRunning = false
			r.mu.Unlock()
			return
		}
		hydrated := r.closedIndex[id].hydrated
		r.mu.Unlock()
		if !hydrated {
			_, _ = r.hydrateClosedRecord(id)
		}
		r.mu.Lock()
		delete(r.closedHydrationPending, id)
		r.mu.Unlock()
	}
}
