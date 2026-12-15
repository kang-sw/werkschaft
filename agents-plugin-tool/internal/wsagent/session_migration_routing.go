package wsagent

import "fmt"

// MailRouteGeneration is the memory-only validation step for a route
// prefetched before taking the mailbox lock. Every fence transition and
// redirect write invalidates outstanding routes, including negative answers.
func (r *Runner) MailRouteGeneration() uint64 {
	return r.sessionRedirectCache.generation()
}

// LookupMailRedirect checks one delivery hop outside the mailbox lock.
// A non-nil channel means the source is in a tentative Move. Wait for
// settlement and restart from the original address. Direct mail to an
// unpublished destination must fail even if that migration later commits.
func (r *Runner) LookupMailRedirect(id string) (target string, pending <-chan struct{}, err error) {
	c := &r.sessionRedirectCache
	c.mu.Lock()
	pending = c.sources[id]
	entry := c.entries[id]
	unavailable := c.destinations[id] || c.recovery[id] ||
		(entry != nil && entry.Value.(*sessionRedirectEntry).discarded)
	c.mu.Unlock()
	if unavailable {
		return "", nil, fmt.Errorf("mailbox id:%s unavailable during migration or recovery", id)
	}
	if pending != nil {
		return "", pending, nil
	}
	target, retired, err := r.lookupSessionRedirect(id)
	if err != nil {
		return "", nil, err
	}
	if !retired {
		return "", nil, nil
	}
	if target == "" {
		return "", nil, fmt.Errorf("mailbox id:%s retired without a redirect", id)
	}
	return target, nil, nil
}

func (r *Runner) provisionalMigrationDestination(id string) bool {
	c := &r.sessionRedirectCache
	c.mu.Lock()
	defer c.mu.Unlock()
	// After commit, safe mail may queue at a settling recipient but
	// lifecycle changes must still wait for its last incoming operation.
	return c.destinations[id] || len(c.settling[id]) != 0
}

func (r *Runner) fenceMigrationDestination(id string) {
	c := &r.sessionRedirectCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.destinations == nil {
		c.destinations = make(map[string]bool)
	}
	c.destinations[id] = true
	c.gen++
}

func (r *Runner) fenceMigrationSource(id string) {
	c := &r.sessionRedirectCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sources == nil {
		c.sources = make(map[string]chan struct{})
	}
	c.sources[id] = make(chan struct{})
	c.gen++
}

// Wake waiters only after both addresses have their final disposition.
// Failed reversal has already fenced both IDs for recovery. Remember dropped
// destinations in the bounded LRU so a stale send cannot retry into a
// newly discarded queue as if it were an ordinary unknown address.
func (r *Runner) finishMigrationRouting(src, dst string, committed bool) {
	c := &r.sessionRedirectCache
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.destinations, dst)
	if !committed && !c.recovery[dst] {
		c.storeLocked(dst, "")
		c.entries[dst].Value.(*sessionRedirectEntry).discarded = true
	}
	if done := c.sources[src]; done != nil {
		delete(c.sources, src)
		close(done)
	}
	c.gen++
}
