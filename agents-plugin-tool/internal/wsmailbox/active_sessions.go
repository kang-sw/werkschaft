package wsmailbox

import (
	"maps"
	"sync/atomic"
)

// The daemon pushes immutable liveness; mailbox locks never acquire index
// or runner locks. An unset snapshot defers byte-cap eviction during startup.
type activeSessionSet struct {
	ready    bool
	replyIDs map[string]struct{}
}

var activeSessions atomic.Pointer[activeSessionSet]

// UpdateActiveSessions publishes a copy of the daemon's live reply IDs.
func UpdateActiveSessions(replyIDs map[string]struct{}) {
	activeSessions.Store(&activeSessionSet{ready: true, replyIDs: maps.Clone(replyIDs)})
}

// ResetActiveSessions defers byte-cap eviction until the next full refresh.
func ResetActiveSessions() { activeSessions.Store(nil) }

// TriggerStartupRelief reaps registered persistent stores after the initial
// liveness refresh. Protected histories above the budget cause no rotation.
func TriggerStartupRelief() {
	registryMu.Lock()
	list := make([]*instance, 0, len(registry))
	for _, in := range registry {
		if in.persistent {
			list = append(list, in)
		}
	}
	registryMu.Unlock()
	for _, in := range list {
		in.mu.Lock()
		if !in.closed && in.reapState(storeNow()) > 0 {
			if err := in.ring.rotate(&in.st); err != nil {
				ringWarn("rotate mailbox ring: %v", err)
			}
		}
		in.mu.Unlock()
	}
}
