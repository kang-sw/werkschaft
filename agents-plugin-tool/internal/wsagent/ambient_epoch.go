package wsagent

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// compactionAmbientState remembers directive values in the current context.
// A fresh conversation (including daemon restore) starts with no known values.
// Epoch changes discard them before the continuation prompt is constructed.
type compactionAmbientState struct {
	squad, pendingSquad    squadDelivery
	address                string
	pendingAddress         string
	steerAddresses         map[string]string
	pendingMigrationNotice bool
	steerMigrationNotice   map[string]bool
	compactions            int
	values                 map[string]bool
	pending                map[string]bool
	steers                 map[string]map[string]bool

	// pendingPosture is the delegation posture the composed turn states, ""
	// when it states none (delegationPostureAmbient).
	pendingPosture string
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
			delete(s.steerMigrationNotice, old)
		}
	}
	if s.pending != nil || s.pendingMigrationNotice {
		if s.steers == nil {
			s.steers = make(map[string]map[string]bool)
		}
		if s.pending == nil {
			s.pending = make(map[string]bool)
		}
		s.steers[id] = s.pending
		if s.steerAddresses == nil {
			s.steerAddresses = make(map[string]string)
		}
		s.steerAddresses[id] = s.pendingAddress
		s.pendingAddress = ""
		if s.pendingMigrationNotice {
			if s.steerMigrationNotice == nil {
				s.steerMigrationNotice = make(map[string]bool)
			}
			s.steerMigrationNotice[id] = true
			s.pendingMigrationNotice = false
		}
		s.pending = nil
	}
}

func (c *conv) dropAmbientSteer(id string) {
	if id == "" || c.compactionAmbient.steers == nil {
		return
	}
	delete(c.compactionAmbient.steers, id)
	delete(c.compactionAmbient.steerAddresses, id)
	delete(c.compactionAmbient.steerMigrationNotice, id)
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
		if s.steerMigrationNotice[id] {
			c.clearMigrationNotice()
		}
		delete(s.steerMigrationNotice, id)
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
	return c.compactionAmbientBlockWithAddress(c.sessionAddressDirective)
}

func (c *conv) compactionAmbientBlockWithAddress(resolveAddress func() string) string {
	epoch, _ := c.compactionCount()
	if c.compactionAmbient.compactions != epoch {
		c.compactionAmbient = compactionAmbientState{compactions: epoch}
	}
	// Only appendAmbient stages a posture, after this call; a steer's receipt
	// must not acknowledge one an unsent turn left behind.
	c.compactionAmbient.pendingPosture = ""
	address := resolveAddress()
	if !c.rec.Lead {
		// Ensure durable steer receipts retain address-only worker directives.
		if c.compactionAmbient.pending == nil {
			c.compactionAmbient.pending = make(map[string]bool)
		}
		return address
	}
	parallel := c.compactionAmbient.delta("parallel-worktree", c.parallelWorktree,
		ParallelWorktreeDirective, parallelWorktreeInactiveDirective)
	migration := c.migrationNoticeDirective()
	var lines []string
	for _, line := range []string{address, parallel, c.squadBlock(), migration} {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func (c *conv) migrationNoticeDirective() string {
	notice := c.rec.MigrationNotice
	if notice == nil {
		return ""
	}
	targetRoot := notice.TargetRoot
	if targetRoot == "" {
		targetRoot = c.rec.Root
	}
	provenance := "cloned from another workspace (the original session remains active)"
	if notice.Mode == string(wsdashboard.MigrationMove) {
		provenance = "moved from another workspace (the previous session has been retired and its mailbox redirects here)"
	}
	esc := wscompact.EscapeFramingCloseTags
	c.compactionAmbient.pendingMigrationNotice = true
	return fmt.Sprintf(
		"Session migration notice: this lead session was %s. New ws session key: `%s`. New reply-id: id:%s (previous reply-id: id:%s). Source root: %s. Target root: %s. Verify your current workspace identity (working directory, repository, and branch state) and re-read current files before acting rather than assuming earlier root paths, branches, or your previous session identity.",
		provenance,
		esc(c.rec.WSKey),
		esc(c.rec.ReplyID),
		esc(notice.SourceReplyID),
		esc(notice.SourceRoot),
		esc(targetRoot),
	)
}

func (c *conv) clearMigrationNotice() {
	if c.rec.MigrationNotice == nil {
		return
	}
	if c.r != nil {
		_ = c.update(func(rec *Record) { rec.MigrationNotice = nil })
		return
	}
	c.mu.Lock()
	c.rec.MigrationNotice = nil
	c.mu.Unlock()
}

// compactionAmbientSettled commits only accepted input. A rejected steer or
// failed turn leaves the delta available for the fallback queued turn.
func (c *conv) compactionAmbientSettled(sent bool) {
	s := &c.compactionAmbient
	if sent {
		if s.pendingSquad.digest != "" {
			s.squad = s.pendingSquad
		}
		if s.pendingAddress != "" {
			s.address = s.pendingAddress
		}
		// Both are the conversation's, so compaction does not reset them.
		if s.pendingPosture != "" {
			c.delegationPostureTold = s.pendingPosture
			if c.delegationPostureStamp == "" {
				c.delegationPostureStamp = s.pendingPosture
			}
		}
		if s.values == nil {
			s.values = make(map[string]bool)
		}
		for key, value := range s.pending {
			s.values[key] = value
		}
		if s.pendingMigrationNotice {
			c.clearMigrationNotice()
		}
	}
	s.pending = nil
	s.pendingSquad = squadDelivery{}
	s.pendingAddress = ""
	s.pendingPosture = ""
	s.pendingMigrationNotice = false
}
