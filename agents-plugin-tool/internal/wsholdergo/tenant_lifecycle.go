package wsholdergo

// The deadline remains the ordinary idle/unconsumed deadline when a tenant
// drains. A drain must neither consume an exit nor keep restarting its grace.
func (s *Service) tenantRetentionPendingLocked() bool {
	return s.logicalTenant && s.unconsumed > 0 && (s.idleAt.IsZero() || s.opts.Clock.Now().Before(s.idleAt))
}

// Both Shutdown and the Done watcher may observe retirement. Release the pin
// exactly once, after Done, so cleanup cannot race Core retirement.
func (s *Service) forgetTenantLocked(entry *tenantEntry) {
	if s.tenants[entry.id] != entry {
		return
	}
	delete(s.tenants, entry.id)
	s.removeTenantFromBucketLocked(entry)
	s.releaseTenantPinLocked()
}
