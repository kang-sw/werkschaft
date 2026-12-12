package wsagent

import "strings"

// compactionAmbientState remembers directive values in the current context.
// A fresh conversation (including daemon restore) starts with no known values.
// Epoch changes discard them before the continuation prompt is constructed.
type compactionAmbientState struct {
	squad, pendingSquad squadDelivery
	// Only accepted hotfix history survives compaction; never authorization.
	hotfixCarry    struct{ worktreeKey, hotfixOrig string }
	address        string
	pendingAddress string
	steerAddresses map[string]string
	compactions    int
	values         map[string]bool
	pending        map[string]bool
	steers         map[string]map[string]bool
}

func (c *conv) compactionAmbientSteerQueued(id string) {
	s := &c.compactionAmbient
	// AmbientID queues cannot confirm squad delivery; next admission may repeat it.
	s.pendingSquad = squadDelivery{}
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
			delete(s.steerAddresses, old)
		}
	}
	if s.pending != nil {
		if s.steers == nil {
			s.steers = make(map[string]map[string]bool)
		}
		s.steers[id] = s.pending
		if s.steerAddresses == nil {
			s.steerAddresses = make(map[string]string)
		}
		s.steerAddresses[id] = s.pendingAddress
		s.pendingAddress = ""
		s.pending = nil
	}
}

func (c *conv) dropAmbientSteer(id string) {
	if id == "" || c.compactionAmbient.steers == nil {
		return
	}
	delete(c.compactionAmbient.steers, id)
	delete(c.compactionAmbient.steerAddresses, id)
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
		if address := s.steerAddresses[id]; address != "" {
			s.address = address
		}
		delete(s.steerAddresses, id)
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
	epoch, _ := c.compactionCount()
	if c.compactionAmbient.compactions != epoch {
		carry := c.compactionAmbient.hotfixCarry
		if c.compactionAmbient.squad.hotfixOrig != "" {
			carry.worktreeKey = c.compactionAmbient.squad.worktreeKey
			carry.hotfixOrig = c.compactionAmbient.squad.hotfixOrig
		}
		c.compactionAmbient = compactionAmbientState{compactions: epoch, hotfixCarry: carry}
	}
	address := c.sessionAddressDirective()
	if !c.rec.Lead {
		// Ensure durable steer receipts retain address-only worker directives.
		if c.compactionAmbient.pending == nil {
			c.compactionAmbient.pending = make(map[string]bool)
		}
		return address
	}
	parallel := c.compactionAmbient.delta("parallel-worktree", c.parallelWorktree,
		ParallelWorktreeDirective, parallelWorktreeInactiveDirective)
	var lines []string
	for _, line := range []string{address, parallel, c.squadBlock()} {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// compactionAmbientSettled commits only accepted input. A rejected steer or
// failed turn leaves the delta available for the fallback queued turn.
func (c *conv) compactionAmbientSettled(sent bool) {
	s := &c.compactionAmbient
	if sent {
		if s.pendingSquad.digest != "" {
			s.squad = s.pendingSquad
			s.hotfixCarry.worktreeKey, s.hotfixCarry.hotfixOrig = "", ""
		}
		if s.pendingAddress != "" {
			s.address = s.pendingAddress
		}
		if s.values == nil {
			s.values = make(map[string]bool)
		}
		for key, value := range s.pending {
			s.values[key] = value
		}
	}
	s.pending = nil
	s.pendingSquad = squadDelivery{}
	s.pendingAddress = ""
}
