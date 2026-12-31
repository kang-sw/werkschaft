package wsremote

import "sort"

// NotifySessionProjection invalidates one session observation even when only
// activity changed. Prefer the provider's nonhydrating configured lookup and
// evaluate the RAM-only fallback lazily, so each notification projects one row.
func (b *Bridge) NotifySessionProjection(replyID string, fallback func(string) (SessionDirectoryEntry, bool)) {
	lookup := fallback
	if p, ok := b.opts.Directory.(interface {
		PeekSession(string) (SessionDirectoryEntry, bool)
	}); ok {
		// Never call demand GetSession here: it may promote cold hydration.
		lookup = p.PeekSession
	}
	entry, present := lookup(replyID)
	turnState := ""
	rawWakeable := entry.RemoteWakeable
	bindingUnknown := false
	if present {
		// GetBinding reads one RAM row. Binding mutations retain their explicit
		// structural notification, including races with this observation.
		binding, err := b.opts.Mailbox.GetBinding(replyID)
		bindingUnknown = err != nil
		entry, present = normalizeSessionProjection(entry, binding)
		turnState = entry.TurnState
	}

	b.mu.Lock()
	b.dirCache.mu.Lock()
	structural := bindingUnknown || b.sessionProjectionChangedLocked(replyID, entry, present, rawWakeable)
	_, stoppedTransition := b.setTurnStateLocked(replyID, turnState)
	// Pending turns, revision and both actors' structural flags become visible
	// atomically. Builders never hold dirCache.mu while acquiring b.mu.
	b.invalidateDirectoryLocked(structural || stoppedTransition)
	if stoppedTransition {
		b.markDirectoryImmediate()
	}
	b.dirCache.mu.Unlock()
	b.mu.Unlock()
	b.signalDirectory()
}

// sessionProjectionChangedLocked requires dirCache.mu. Even equality invalidates
// the revision, so stale or in-flight A->B builds cannot install B after a revert
// to A. Compare the immutable sorted snapshot without retaining row history.
func (b *Bridge) sessionProjectionChangedLocked(replyID string, entry SessionDirectoryEntry, present, rawWakeable bool) bool {
	c := &b.dirCache
	prior := c.snap.entries
	i := sort.Search(len(prior), func(i int) bool { return prior[i].SessionReplyID >= replyID })
	wasPresent := i < len(prior) && prior[i].SessionReplyID == replyID
	if present != wasPresent {
		return true
	}
	if !present {
		return false
	}
	// Binding normalization masks raw wakeability for unbound rows. Preserve
	// just that admission bit alongside each visible cached row, not excluded
	// historical sessions or a second full projection.
	return c.snap.wakeable[i] != rawWakeable || !sameMeshDirectoryEntry(prior[i], entry)
}

func normalizeSessionProjection(entry SessionDirectoryEntry, binding BindingMode) (SessionDirectoryEntry, bool) {
	entry.BindingMode = binding
	entry.RemoteWakeable = entry.RemoteWakeable && binding == RemoteBound
	if entry.Status == "stopped" {
		entry.TurnState = "stopped"
		if binding == Unbound {
			return entry, false
		}
	}
	if entry.TurnState == "" {
		entry.TurnState = "idle"
	}
	return entry, true
}

// Sort only included directory rows, keeping raw admission evidence aligned.
// Omitted historical sessions do not add sort work or retained evidence.
type directoryProjectionOrder struct {
	entries  []SessionDirectoryEntry
	wakeable []bool
}

func (o directoryProjectionOrder) Len() int { return len(o.entries) }
func (o directoryProjectionOrder) Less(i, j int) bool {
	return o.entries[i].SessionReplyID < o.entries[j].SessionReplyID
}
func (o directoryProjectionOrder) Swap(i, j int) {
	o.entries[i], o.entries[j] = o.entries[j], o.entries[i]
	o.wakeable[i], o.wakeable[j] = o.wakeable[j], o.wakeable[i]
}
