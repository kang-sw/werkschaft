package wsremote

import (
	"sort"
	"sync"
)

type bridgeDirectorySnapshot struct {
	rev      uint64
	retryRev uint64
	entries  []SessionDirectoryEntry
	remote   []SessionDirectoryEntry
	wakeable []bool
}

type bridgeDirectoryCache struct {
	buildMu  sync.Mutex
	mu       sync.RWMutex
	rev      uint64
	builtRev uint64
	valid    bool
	snap     bridgeDirectorySnapshot
	// Failed actors share this watermark so their structural retry echoes
	// cannot repeatedly bypass each other's independent build deadlines.
	exhaustedRev uint64
}

func (b *Bridge) invalidateDirectory() {
	b.dirCache.mu.Lock()
	b.invalidateDirectoryLocked(false)
	b.dirCache.mu.Unlock()
}

// invalidateDirectoryLocked requires dirCache.mu. Each actor consumes its own
// structural flag at the same revision boundary.
func (b *Bridge) invalidateDirectoryLocked(structural bool) {
	b.dirCache.rev++
	if structural {
		b.directoryStructural.Store(true)
		if b.mesh != nil {
			b.mesh.dirStructural.Store(true)
		}
	}
}

func (b *Bridge) NotifyDirectoryChanged() {
	b.dirCache.mu.Lock()
	b.invalidateDirectoryLocked(true)
	b.dirCache.mu.Unlock()
	b.signalDirectory()
}

// NotifyTaskCountsChanged invalidates the cached directory snapshot and wakes
// the debouncer without marking a structural session lifecycle change.
func (b *Bridge) NotifyTaskCountsChanged() {
	b.invalidateDirectory()
	b.signalDirectory()
}

func (b *Bridge) signalDirectory() {
	signalBridge(b.directoryWake)
	if b.mesh != nil {
		signalBridge(b.mesh.wake)
	}
}
func (b *Bridge) NotifyTurnState(replyID, turnState string) {
	b.NotifySessionState(replyID, turnState, false)
}
func (b *Bridge) NotifySessionState(replyID, turnState string, directoryChanged bool) {
	b.mu.Lock()
	turnChanged, stoppedTransition := b.setTurnStateLocked(replyID, turnState)
	changed := directoryChanged || turnChanged
	if changed {
		// Publish cannot drain a pending turn before its cache invalidation.
		// Cache builders never hold dirCache.mu while acquiring b.mu.
		b.dirCache.mu.Lock()
		b.invalidateDirectoryLocked(stoppedTransition)
		if stoppedTransition {
			b.markDirectoryImmediate()
		}
		b.dirCache.mu.Unlock()
	}
	b.mu.Unlock()
	if changed {
		b.signalDirectory()
	}
}

// setTurnStateLocked requires b.mu and preserves turn-only no-op/ABA suppression.
func (b *Bridge) setTurnStateLocked(replyID, turnState string) (changed, stoppedTransition bool) {
	if turnState != "busy" && turnState != "idle" && turnState != "stopped" {
		return false, false
	}
	prev := b.turns[replyID]
	if prev == turnState {
		return false, false
	}
	b.turns[replyID] = turnState
	published, hasPublished := b.publishedTurns[replyID]
	if hasPublished && published == turnState {
		delete(b.pendingTurns, replyID)
	} else {
		b.pendingTurns[replyID] = turnState
	}
	return true, turnState == "stopped" || prev == "stopped"
}

func cloneDirectoryEntries(entries []SessionDirectoryEntry) []SessionDirectoryEntry {
	out := make([]SessionDirectoryEntry, len(entries))
	copy(out, entries)
	return out
}

func (b *Bridge) directoryRevision() uint64 {
	b.dirCache.mu.RLock()
	defer b.dirCache.mu.RUnlock()
	return b.dirCache.rev
}

func (b *Bridge) directorySnapshot() bridgeDirectorySnapshot {
	b.dirCache.mu.RLock()
	if b.dirCache.valid && b.dirCache.builtRev == b.dirCache.rev {
		snap := b.dirCache.snap
		b.dirCache.mu.RUnlock()
		return snap
	}
	b.dirCache.mu.RUnlock()

	b.dirCache.buildMu.Lock()
	defer b.dirCache.buildMu.Unlock()

	const maxBuildAttempts = 2
	for attempt := 0; attempt < maxBuildAttempts; attempt++ {
		b.dirCache.mu.RLock()
		if b.dirCache.valid && b.dirCache.builtRev == b.dirCache.rev {
			snap := b.dirCache.snap
			b.dirCache.mu.RUnlock()
			return snap
		}
		targetRev := b.dirCache.rev
		b.dirCache.mu.RUnlock()

		entries, wakeable := b.buildDirectory()
		snap := bridgeDirectorySnapshot{
			rev:      targetRev,
			entries:  entries,
			remote:   FilterRemoteSessions(entries),
			wakeable: wakeable,
		}

		b.dirCache.mu.Lock()
		if b.dirCache.rev == targetRev {
			b.dirCache.builtRev = targetRev
			b.dirCache.valid = true
			b.dirCache.snap = snap
			b.dirCache.mu.Unlock()
			return snap
		}
		snap.retryRev = b.dirCache.rev
		if attempt == maxBuildAttempts-1 {
			b.dirCache.exhaustedRev = snap.retryRev
		}
		b.dirCache.mu.Unlock()
		if attempt == maxBuildAttempts-1 {
			// Never cache a mismatched snapshot as current. Demand gets at most
			// one retry; the actors arrange a bounded trailing refresh.
			b.signalDirectory()
			return snap
		}
	}
	return bridgeDirectorySnapshot{entries: []SessionDirectoryEntry{}, remote: []SessionDirectoryEntry{}}
}

func (b *Bridge) ListSessions() []SessionDirectoryEntry {
	return cloneDirectoryEntries(b.directorySnapshot().entries)
}

func (b *Bridge) buildDirectory() ([]SessionDirectoryEntry, []bool) {
	turns := b.snapshotTurns()
	entries := []SessionDirectoryEntry{}
	if b.opts.Directory != nil {
		entries = append(entries, b.opts.Directory.ListSessions()...)
	}
	bindings, _ := b.opts.Mailbox.ListBindings()
	byID := map[string]BindingRecord{}
	for _, binding := range bindings {
		byID[binding.SessionReplyID] = binding
	}
	host := b.opts.Store.HostIdentity()
	out := make([]SessionDirectoryEntry, 0, len(entries))
	wakeable := []bool{}
	for _, entry := range entries {
		bindingMode := Unbound
		if binding, ok := byID[entry.SessionReplyID]; ok {
			bindingMode = binding.Mode
			if entry.UpdatedAt.Before(binding.UpdatedAt) {
				entry.UpdatedAt = binding.UpdatedAt
			}
		}
		if turn, ok := turns[entry.SessionReplyID]; ok {
			entry.TurnState = turn
		}
		rawWakeable := entry.RemoteWakeable
		var present bool
		entry, present = normalizeSessionProjection(entry, bindingMode)
		if !present {
			continue
		}
		if entry.UpdatedAt.IsZero() {
			entry.UpdatedAt = bridgeNonzeroTime(host.CreatedAt, b.opts.Now())
		}
		out = append(out, entry)
		wakeable = append(wakeable, rawWakeable)
	}
	sort.Sort(directoryProjectionOrder{out, wakeable})
	return out, wakeable
}
