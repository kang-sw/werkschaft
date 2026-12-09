package wsdashboard

import (
	"maps"
	"sync"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type mailboxActiveSnapshot struct {
	mu       sync.Mutex
	ready    bool
	replyIDs map[string]struct{}
}

// syncMailboxActiveSessions publishes readiness only after a full refresh.
// Serialize index reads with the single-ID hook so a stale full set cannot
// overwrite a newer membership change.
func (d *Daemon) syncMailboxActiveSessions() {
	if d.index == nil {
		return
	}
	cache := &d.mailboxActive
	cache.mu.Lock()
	defer cache.mu.Unlock()
	ids := map[string]struct{}{}
	for _, s := range d.index.Sessions() {
		if s.Live {
			ids[s.ReplyID] = struct{}{}
		}
	}
	cache.replyIDs, cache.ready = ids, true
	wsmailbox.UpdateActiveSessions(ids)
}

func (d *Daemon) syncMailboxActiveSession(replyID string) {
	if d.index == nil {
		return
	}
	cache := &d.mailboxActive
	cache.mu.Lock()
	defer cache.mu.Unlock()
	// Refresh invokes OnChange before its full initial roster is complete.
	// Those callbacks must not arm byte-cap eviction early.
	if !cache.ready {
		return
	}
	ids := maps.Clone(cache.replyIDs)
	s, ok := d.index.PeekSession(replyID)
	if ok && s.Live {
		ids[replyID] = struct{}{}
	} else {
		delete(ids, replyID)
	}
	cache.replyIDs = ids
	wsmailbox.UpdateActiveSessions(ids)
}
