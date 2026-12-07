package execjob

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
		if p, ok := h.opts.Locks.(interface{ Notice(string) string }); ok && s.LockProfile != "" {
			s.LockNotice = p.Notice(s.lockDomain)
		}
	case s.State == HostedStopped || s.State == HostedLost || s.Signal != nil:
		s.LockState = "stopped"
	default:
		s.LockState = "done"
	}
	return s
}

// CancelLock locates an own non-terminal lock job in memory and uses the same
// marked stop and owner notification path as the dashboard's per-job Stop.
func (h *Hosted) CancelLock(domain string) error {
	if h == nil || domain == "" {
		return ErrExecNotFound
	}
	var owner, id string
	h.mu.Lock()
	for _, j := range h.jobs {
		if j.row.LockDomain == domain && !j.row.Terminal() {
			owner, id = j.row.Owner, j.row.ID
			break
		}
	}
	h.mu.Unlock()
	if id == "" {
		return ErrExecNotFound
	}
	_, err := h.StopByUser(owner, id)
	return err
}
