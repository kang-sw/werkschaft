package wsholdergo

import "time"

func (s *Service) isShard() bool {
	return holderKind(s.endpoint.Kind).isShard()
}

func applyShardLimits(kind string, l Limits) Limits {
	if !holderKind(kind).isShard() {
		return l
	}
	if l.LiveEntries == 0 {
		l.LiveEntries = DefaultShardLiveEntries
	}
	if l.LifetimeEntries == 0 {
		l.LifetimeEntries = DefaultShardLifetime
	}
	return l
}

func validateShardStarter(kind string, starter Starter) error {
	if holderKind(kind).isShard() && starter == nil {
		return bad("shard holder requires explicit starter")
	}
	return nil
}

func (s *Service) bindShardStarter() {
	if !s.isShard() {
		return
	}
	if ss, ok := s.opts.Starter.(ShardStarter); ok {
		ss.SetDrain(s.EnterDrain)
	}
}

func (s *Service) closeShardHost(alreadyClosed bool) error {
	if alreadyClosed || !s.isShard() {
		return nil
	}
	if ss, ok := s.opts.Starter.(ShardStarter); ok {
		err := ss.CloseHost()
		if err == nil && s.logicalTenant {
			ss.SetDrain(nil)
		}
		return err
	}
	return nil
}

// EnterDrain gracefully transitions a shard holder to draining without stopping
// pending launches or active virtual children. Standalone shard reservations
// are invalidated. Logical tenants retain reservations and unacknowledged
// results until their ordinary expiry or consumption.
func (s *Service) EnterDrain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enterDrainLocked()
}

func (s *Service) enterDrainLocked() {
	if !s.isShard() || s.state != "accepting" {
		return
	}
	s.state = "draining"
	s.idleRetirement = true
	s.cleanupRetry = 0
	s.timerGeneration++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if !s.logicalTenant {
		s.idleAt = time.Time{}
		s.invalidateReservationsLocked()
	}
	s.scheduleLocked()
	s.maybeCloseLocked()
}

func (s *Service) invalidateReservationsLocked() {
	for _, c := range s.children {
		if c.state == "reserved" {
			s.removeChildLocked(c)
			s.pending--
		}
	}
}

func (s *Service) lifetimeExhaustedLocked() bool {
	return s.isShard() && s.allocation >= s.opts.Limits.LifetimeEntries
}

func (s *Service) hasReservedLocked() bool {
	if s.pending == 0 {
		return false
	}
	for _, c := range s.children {
		if c.state == "reserved" {
			return true
		}
	}
	return false
}

func (s *Service) drainExhaustedShardLocked() bool {
	if s.state == "accepting" && s.lifetimeExhaustedLocked() && !s.hasReservedLocked() {
		s.enterDrainLocked()
		return true
	}
	return false
}
