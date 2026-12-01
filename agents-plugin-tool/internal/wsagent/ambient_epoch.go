package wsagent

// compactionAmbientState remembers directive values in the current context.
// A fresh conversation (including daemon restore) starts with no known values.
// Epoch changes discard them before the continuation prompt is constructed.
type compactionAmbientState struct {
	compactions int
	values      map[string]bool
	pending     map[string]bool
	steers      map[string]map[string]bool
}

func (c *conv) compactionAmbientSteerQueued(id string) {
	s := &c.compactionAmbient
	// A completed turn requeues unaccepted steers without a receipt. Retain
	// only IDs still in its durable or confirmed-steer queues, keeping the
	// RAM mirror bounded.
	for old := range s.steers {
		found := false
		for _, steer := range c.rec.DurableSteers {
			if steer.ID == old {
				found = true
				break
			}
		}
		if !found {
			for _, steer := range c.steered {
				if steer.AmbientID == old {
					found = true
					break
				}
			}
		}
		if !found {
			delete(s.steers, old)
		}
	}
	if s.pending != nil {
		if s.steers == nil {
			s.steers = make(map[string]map[string]bool)
		}
		s.steers[id] = s.pending
		s.pending = nil
	}
}

func (c *conv) dropAmbientSteer(id string) {
	if id == "" || c.compactionAmbient.steers == nil {
		return
	}
	delete(c.compactionAmbient.steers, id)
}

func (c *conv) compactionAmbientSteerAccepted(id string) {
	s := &c.compactionAmbient
	if values := s.steers[id]; values != nil {
		if s.values == nil {
			s.values = make(map[string]bool)
		}
		for key, value := range values {
			s.values[key] = value
		}
		delete(s.steers, id)
	}
}

// delta lets structural ambient items opt into epoch delivery independently.
// Inactive items are silent initially, but disabling a known active item must
// explicitly revoke the instruction retained in the model's context.
func (s *compactionAmbientState) delta(key string, active bool, on, off string) string {
	previous, known := s.values[key]
	if s.pending == nil {
		s.pending = make(map[string]bool)
	}
	s.pending[key] = active
	if known && previous == active {
		return ""
	}
	if active {
		return on
	}
	if known && previous {
		return off
	}
	return ""
}

const parallelWorktreeInactiveDirective = "Parallel worktree mode is no longer active for this worktree; normal branch switching in this worktree is permitted again."

func (c *conv) compactionAmbientBlock() string {
	if !c.rec.Lead {
		return ""
	}
	epoch, _ := c.compactionCount()
	if c.compactionAmbient.compactions != epoch {
		c.compactionAmbient = compactionAmbientState{compactions: epoch}
	}
	return c.compactionAmbient.delta("parallel-worktree", c.parallelWorktree,
		ParallelWorktreeDirective, parallelWorktreeInactiveDirective)
}

// compactionAmbientSettled commits only accepted input. A rejected steer or
// failed turn leaves the delta available for the fallback queued turn.
func (c *conv) compactionAmbientSettled(sent bool) {
	s := &c.compactionAmbient
	if sent {
		if s.values == nil {
			s.values = make(map[string]bool)
		}
		for key, value := range s.pending {
			s.values[key] = value
		}
	}
	s.pending = nil
}
