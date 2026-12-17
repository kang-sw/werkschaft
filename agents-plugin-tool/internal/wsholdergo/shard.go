package wsholdergo

import (
	"errors"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// ShardSessionStopper is optional on Process. Nil proves this exact virtual
// session was disposed; ErrShardCloseExpired means its existing close timer
// fired and must remain latched even after late disposal. Other errors prove
// neither. Implementations must unblock queued stdin without signaling peers.
type ShardSessionStopper interface{ StopShardSession() error }

func (s *Service) stopShardSession(conn *serverConn, id string, epoch uint64) error {
	if !s.isShard() {
		return refusal("unsupported_operation", "holder does not support shard session stop")
	}
	s.mu.Lock()
	c, err := s.writableLocked(conn, id, epoch)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	stopper, ok := c.proc.(ShardSessionStopper)
	done := c.done
	s.mu.Unlock()
	if !ok {
		// Includes reserved/pending/failed launches with no owned process.
		return refusal("unsupported_operation", "child cannot confirm shard session disposal")
	}
	if err := stopper.StopShardSession(); err != nil {
		if errors.Is(err, wsholder.ErrShardCloseExpired) {
			return refusal("shard_close_expired", "shard session close deadline expired")
		}
		return err
	}
	// Process disposal precedes holder output drain, cleanup and exit delivery.
	// No second deadline competes with the virtual process's close timer.
	<-done
	return nil
}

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
		return ss.CloseHost()
	}
	return nil
}

// EnterDrain gracefully transitions a shard holder to draining without stopping
// pending launches or active virtual children. Unspawned reservations are
// invalidated, and retirement starts immediately once active and pending reach
// zero (including when a shared host failure drains active children to exit).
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
	s.idleAt = time.Time{}
	s.timerGeneration++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	for _, c := range s.children {
		if c.state == "reserved" {
			s.removeChildLocked(c)
			s.pending--
		}
	}
	s.maybeCloseLocked()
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
