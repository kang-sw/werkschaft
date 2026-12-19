package wsholdergo

// newTenant constructs a listenerless logical shard owned by the Core service.
// It uses the same in-memory service validation as NewService while sharing
// the Core lifecycle mutex and clock. The adapter starter owns the tenant's
// virtual process tree; no discovery or lifecycle hook is inherited here.
func (s *Service) newTenant(id string, starter ShardStarter) (*Service, error) {
	endpoint := s.opts.Endpoint
	endpoint.ID = id
	endpoint.Address = ""
	endpoint.Kind = string(holderShard)

	t, err := newService(Options{
		Endpoint:        endpoint,
		IdleGrace:       DefaultIdleGrace,
		UnconsumedGrace: DefaultUnconsumedGrace,
		Limits: Limits{
			LiveEntries:       8,
			LifetimeEntries:   64,
			MetadataBytes:     4 << 20,
			OutputBytes:       16 << 20,
			StdinBytes:        1 << 20,
			ChildStdinBytes:   256 << 10,
			ExecStdinBytes:    512 << 10,
			NonExecStdinBytes: 512 << 10,
			ConnectionBytes:   1 << 20,
			PendingCalls:      32,
			Connections:       16,
		},
		Clock:   s.opts.Clock,
		Starter: starter,
	}, s.mu)
	if err != nil {
		return nil, err
	}
	t.reservationHeadroom = tenantReservationHeadroom
	return t, nil
}
