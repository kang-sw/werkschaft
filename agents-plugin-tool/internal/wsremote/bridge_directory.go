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
}

type bridgeDirectoryCache struct {
	buildMu  sync.Mutex
	mu       sync.RWMutex
	rev      uint64
	builtRev uint64
	valid    bool
	snap     bridgeDirectorySnapshot
}

func (b *Bridge) invalidateDirectory() {
	b.dirCache.mu.Lock()
	b.dirCache.rev++
	b.dirCache.mu.Unlock()
}

func (b *Bridge) NotifyDirectoryChanged() {
	b.dirCache.mu.Lock()
	b.dirCache.rev++
	b.directoryStructural.Store(true)
	if b.mesh != nil {
		b.mesh.dirStructural.Store(true)
	}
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
	changed := directoryChanged
	stoppedTransition := false
	if turnState == "busy" || turnState == "idle" || turnState == "stopped" {
		prev := b.turns[replyID]
		if prev != turnState {
			b.turns[replyID] = turnState
			published, hasPublished := b.publishedTurns[replyID]
			if hasPublished && published == turnState {
				delete(b.pendingTurns, replyID)
			} else {
				b.pendingTurns[replyID] = turnState
			}
			changed = true
			stoppedTransition = turnState == "stopped" || prev == "stopped"
		}
	}
	if changed {
		// Publish cannot drain a pending turn before its cache invalidation.
		// Cache builders never hold dirCache.mu while acquiring b.mu.
		b.invalidateDirectory()
	}
	b.mu.Unlock()
	if stoppedTransition {
		b.markDirectoryImmediate()
	}
	if changed {
		b.signalDirectory()
	}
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

		entries := b.buildDirectory()
		snap := bridgeDirectorySnapshot{
			rev:     targetRev,
			entries: entries,
			remote:  FilterRemoteSessions(entries),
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

func (b *Bridge) buildDirectory() []SessionDirectoryEntry {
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
	for _, entry := range entries {
		entry.BindingMode = Unbound
		if binding, ok := byID[entry.SessionReplyID]; ok {
			entry.BindingMode = binding.Mode
			if entry.UpdatedAt.Before(binding.UpdatedAt) {
				entry.UpdatedAt = binding.UpdatedAt
			}
		}
		entry.RemoteWakeable = entry.RemoteWakeable && entry.BindingMode == RemoteBound
		if turn, ok := turns[entry.SessionReplyID]; ok {
			entry.TurnState = turn
		}
		if entry.Status == "stopped" {
			entry.TurnState = "stopped"
			if entry.BindingMode == Unbound {
				continue
			}
		}
		if entry.TurnState == "" {
			entry.TurnState = "idle"
		}
		if entry.UpdatedAt.IsZero() {
			entry.UpdatedAt = bridgeNonzeroTime(host.CreatedAt, b.opts.Now())
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionReplyID < out[j].SessionReplyID })
	return out
}
