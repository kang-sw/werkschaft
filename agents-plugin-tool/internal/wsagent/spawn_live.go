package wsagent

import (
	"encoding/json"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// SpawnAgentEvent projects a daemon conversation onto the ordinary subagent
// feed. The prefix separates daemon ids from the harness's own ids. Keep
// legacy reducer statuses here; the dashboard derives Pi sleep/deleted labels
// at render time so older snapshot writers can still retain these rows.
func SpawnAgentEvent(st State, key string) wslive.Event {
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
	ev := wslive.Event{Kind: wslive.KindAgent, AgentID: "pi:" + st.ID,
		AgentKind: wslive.AgentKindPi, Harness: st.Backend, Label: label, Status: status,
		Model: st.Model, Effort: st.Effort, TierBundle: st.TierBundle, Observed: st.Observed, SessionKey: key,
		ContextTokens: st.ContextTokens, OutputTps: st.OutputTps,
		ContextCompaction: cloneUsageCompaction(st.ContextCompaction),
		ActiveMs:          st.ActiveMs,
		Holding:           holding,
		HoldingShell:      holding && st.HoldingShell,
		Alive:             showLiveness && st.Process,
		Compacting:        showLiveness && st.Compacting,
		Compactions:       st.Compactions, CompactOrigin: st.CompactOrigin}
	if st.Status == StatusRunning {
		ev.TurnStartedAt = st.TurnStartedAt
	}
	if st.ContextWindow > 0 {
		window := float64(st.ContextWindow)
		ev.ContextWindow = &window
	}
	if showLiveness && st.BackgroundTasks > 0 {
		ev.BackgroundTasks = st.BackgroundTasks
	}
	// An explicit empty list clears the previous activity on the row.
	ev.Batches = make([]json.RawMessage, 0, len(st.Batches))
	for _, batch := range st.Batches {
		raw, _ := json.Marshal(batch)
		ev.Batches = append(ev.Batches, raw)
	}
	if st.Parent != nil && st.Parent.Kind == ParentConversation {
		ev.ParentID = "pi:" + st.Parent.ReplyID
	}
	return ev
}

// SpawnAgentEvents reconciles all own response evidence after a coalesced
// parent wake or holder replay, while projecting the lifecycle only once.
func SpawnAgentEvents(st State, key string) []wslive.Event {
	row := SpawnAgentEvent(st, key)
	if len(st.Observations) == 0 {
		return []wslive.Event{row}
	}
	row.Observed = nil
	out := []wslive.Event{row}
	for _, o := range st.Observations {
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
	kind := ParentConversation
	if c.rec.Lead {
		kind = ParentLead
	}
	// Only row identity and compaction counts are read, so the lean row list
	// stands in for a whole snapshot.
	known := map[string]bool{}
	rows := map[string]wslive.AgentRow{}
	for _, a := range c.live.st.AgentRows() {
		known[a.ID] = true
		rows[a.ID] = a
	}
	// Walk only the indexed descendants; child events never list all
	// conversations or read every conversation's inbox.
	if c.r.opts.spawnListed != nil {
		c.r.opts.spawnListed(c.rec.ReplyID)
	}
	// The rows go in as one batch: collecting them first changes nothing, as
	// the loop reads no state the events change.
	var events []wslive.Event
	// Retained name check: a Pi child row's live agent id carries the pi: prefix in
	// snapshots older daemons wrote (TestAgentSpawnHostedWorkerRows).
	for _, st := range SpawnTree(ParentRef{Kind: kind, ReplyID: c.rec.ReplyID}, c.r.Children) {
		if st.Status == StatusClosed && !known["pi:"+st.ID] {
			continue
		}
		if st.Status == StatusClosed {
			c.r.scheduleClosedHydration(st.ID)
		}
		rec, ok := c.r.memoryRecordOf(st.ID)
		if ok {
			// A restarted runner counts compactions from zero: the row this
			// snapshot restored still holds the count, so take it back. A
			// child with no conversation in this run (closed before the
			// restart) has no count of its own to publish, and the zero would
			// overwrite the row's: it republishes the row's.
			if row, held := rows["pi:"+st.ID]; held && row.Compactions > st.Compactions {
				if child := c.r.resident(st.ID); child != nil {
					child.seedCompactions(row.Compactions, row.CompactOrigin)
					st.Compactions, st.CompactOrigin = child.compactionCount()
				} else {
					st.Compactions, st.CompactOrigin = row.Compactions, row.CompactOrigin
				}
			}
			events = append(events, SpawnAgentEvents(st, rec.WSKey)...)
		}
	}
	c.live.applyQuietBatch(events)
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
