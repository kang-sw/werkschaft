package execjob

import "github.com/kang-sw/devenv/internal/wslock"

// summaryLockView enriches a copied row after h.mu is released. The optional
// cached interface keeps HUD reads free of lock-root snapshots even with an
// older/custom LockProjector implementation.
func (h *Hosted) summaryLockView(s HostedSummary) HostedSummary {
	if s.lockDomain == "" {
		return s
	}
	s.LockOutcome = h.lockOutcome(s.lockDomain, s.LockOutcome)
	switch {
	case !s.Terminal():
		s.LockState = "queued"
		if p, ok := h.opts.Locks.(interface {
			CachedStatus(string, string) (string, int)
		}); ok {
			state, position := p.CachedStatus(s.LockLane, s.lockDomain)
			switch state {
			case "queued", "syncing", "running", "fetching":
				s.LockState, s.QueuePosition = state, position
			}
		}
		if p, ok := h.opts.Locks.(interface{ CachedEnqueuedAt(string) int64 }); ok {
			s.LockEnqueuedAt = p.CachedEnqueuedAt(s.lockDomain)
		}
		if p, ok := h.opts.Locks.(interface{ Notice(string) string }); ok && s.LockProfile != "" {
			s.LockNotice = mergeLockNotice(s.LockNotice, p.Notice(s.lockDomain))
		}
	case s.State == HostedTimedOut:
		s.LockState = "timed_out"
	case s.State == HostedStopped || s.State == HostedLost || s.Signal != nil:
		s.LockState = "stopped"
	default:
		s.LockState = "done"
	}
	return s
}

// CancelLock retains the original service name with queued-only semantics.
func (h *Hosted) CancelLock(domain string) error { return h.CancelQueuedLock(domain) }

// CancelQueuedLock first consumes the controller's admission token. Only a
// winning cancellation may use the marked stop and owner notification path.
func (h *Hosted) CancelQueuedLock(domain string) error {
	if h == nil || domain == "" {
		return ErrExecNotFound
	}
	var owner, id, lane, profile string
	h.mu.Lock()
	for _, j := range h.hud.domains[domain] {
		if j.row.LockDomain == domain && !j.row.Terminal() {
			owner, id, lane, profile = j.row.Owner, j.row.ID, j.row.LockLane, j.row.LockProfile
			break
		}
	}
	h.mu.Unlock()
	if id == "" {
		return ErrExecNotFound
	}
	// Remote snapshots cannot serialize with the target admission boundary.
	// Until a queue-only remote handshake exists, keep one-click Dequeue safe.
	if profile != "" {
		return wslock.ErrNotQueued
	}
	if err := wslock.CancelQueued(h.opts.LockRoot, lane, domain); err != nil {
		return err
	}
	_, err := h.StopByUser(owner, id)
	return err
}
