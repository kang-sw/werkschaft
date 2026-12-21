package wsagent

import (
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wslive"
)

// rootConversationID follows conversation ancestry, never harness AgentID.
// Only a resident, running root can own a one-shot child decision.
func (r *Runner) rootConversationID(rec Record) (string, bool) {
	origin := rec.ReplyID
	seen := map[string]bool{origin: true}
	for rec.Parent != nil {
		id := rec.Parent.ReplyID
		if id == "" || seen[id] {
			return "", false
		}
		seen[id] = true
		parent := r.resident(id)
		if parent == nil {
			return "", false
		}
		parent.mu.Lock()
		rec = parent.rec
		alive := !parent.closed && !parent.parkedOut && parent.proc != nil
		parent.mu.Unlock()
		if rec.Parent == nil {
			if !alive || !rec.Lead || rec.ReplyID == origin {
				return "", false
			}
			return rec.ReplyID, true
		}
	}
	return "", false
}

func (r *Runner) escalationsChanged(rootID string) {
	if root := r.resident(rootID); root != nil {
		rec := root.record()
		// The REST/SSE state reads broker copies; no escalation is written to a
		// conversation record, live recovery snapshot, or permission store.
		r.notify(rootID, rec.Root)
	}
}

func (r *Runner) escalationNotice(rootID string, notice *wslive.PermissionDenial) {
	if root := r.resident(rootID); root != nil {
		go root.do(func() {
			if !root.closedMirror.Load() && root.proc != nil {
				root.emitPermissionDenial(notice)
			}
		})
	}
}

func childEscalationLabel(rec Record) string {
	for _, label := range []string{rec.Label, rec.Profile, rec.ReplyID} {
		if label != "" {
			return label
		}
	}
	return ""
}

func (c *conv) denyChildApproval(a ApprovalRequest, message string) {
	answerer := controlsFor(c.proc).approval
	if answerer == nil {
		c.approvalFailed(errNoApprovalAnswer)
		return
	}
	// Fold decisions and restart denials are transient. sendApproval's durable
	// answered-id tracking would persist part of an escalation across restart.
	if err := answerer.AnswerApproval(a, false, message); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: deny child approval: %v\n", c.rec.ReplyID, err)
		c.approvalFailed(err)
	}
}

func (c *conv) foldChildApproval(a ApprovalRequest) {
	c.mu.Lock()
	alive := c.proc != nil && !c.closed
	c.mu.Unlock()
	if !alive {
		return
	}
	rec := c.record()
	rootID, ok := c.r.rootConversationID(rec)
	if !ok || c.r.escalations == nil {
		c.denyChildApproval(a, "The root session is unavailable.")
		return
	}
	adapter, err := c.childEscalationAdapter()
	if err != nil {
		c.denyChildApproval(a, "The approval adapter is unavailable.")
		return
	}
	c.mu.Lock()
	gen := c.procGen
	if c.foldedApprovals == nil {
		c.foldedApprovals = map[string]ApprovalRequest{}
	}
	if _, exists := c.foldedApprovals[a.ID]; exists {
		c.mu.Unlock()
		return
	}
	c.foldedApprovals[a.ID] = a
	c.mu.Unlock()
	err = adapter.Submit(EscalationSubmission{Kind: EscalationPendingOperation, Request: a, RootConvID: rootID, ChildConvID: rec.ReplyID, SourceLabel: childEscalationLabel(rec), Generation: gen,
		Settle: func(allow bool, message string, reason EscalationTerminalReason) {
			// Submit/cancel may run on this child's actor. Queue from another goroutine
			// so neither a broker callback nor a root answer can block that actor.
			go c.do(func() {
				c.mu.Lock()
				_, pending := c.foldedApprovals[a.ID]
				delete(c.foldedApprovals, a.ID)
				current := c.procGen == gen && c.proc != nil && !c.closed
				c.mu.Unlock()
				if !pending || !current {
					return
				}
				if answerer := controlsFor(c.proc).approval; answerer != nil {
					if err := answerer.AnswerApproval(a, allow, message); err != nil {
						c.approvalFailed(err)
					}
				} else {
					c.approvalFailed(errNoApprovalAnswer)
				}
				c.checkAction(false)
			})
		}})
	if err != nil {
		c.setStatus(func() { delete(c.foldedApprovals, a.ID) })
		c.denyChildApproval(a, "The root approval could not be created.")
		return
	}
	// Close the lookup/submit race with a concurrent root exit.
	current, alive := c.r.rootConversationID(rec)
	if c.r.afterFoldRootLookup != nil {
		c.r.afterFoldRootLookup()
	}
	if !alive || current != rootID {
		c.r.escalations.rootUnavailable(rec.ReplyID, a.ID)
	}
	c.checkAction(false)
}

func (c *conv) cancelFoldedApproval(id string) {
	c.setStatus(func() { delete(c.foldedApprovals, id); delete(c.reattachPendingDeny, id) })
	if c.r.escalations != nil {
		c.r.escalations.Cancel(c.rec.ReplyID, id)
	}
}

func (c *conv) cancelFoldedTurn() {
	c.mu.Lock()
	ids := make([]string, 0, len(c.foldedApprovals))
	for id := range c.foldedApprovals {
		ids = append(ids, id)
	}
	c.foldedApprovals = nil
	c.mu.Unlock()
	for _, id := range ids {
		if c.r.escalations != nil {
			c.r.escalations.Cancel(c.rec.ReplyID, id)
		}
	}
}

func (c *conv) escalationProcessEnded() {
	if c.r.escalations != nil {
		c.r.escalations.OnChildExit(c.rec.ReplyID)
		if c.rec.Lead && c.rec.Parent == nil {
			c.r.escalations.OnRootExit(c.rec.ReplyID)
		}
	}
	c.setStatus(func() { c.procGen++; c.foldedApprovals = nil; c.reattachPendingDeny = nil })
}

func (c *conv) denyReattachedApprovals() {
	c.mu.Lock()
	pending := make([]ApprovalRequest, 0, len(c.reattachPendingDeny))
	for _, a := range c.reattachPendingDeny {
		pending = append(pending, a)
	}
	c.reattachPendingDeny = nil
	c.mu.Unlock()
	slices.SortFunc(pending, func(a, b ApprovalRequest) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	for _, a := range pending {
		if c.proc != nil {
			c.denyChildApproval(a, "Approval denied automatically after daemon restart.")
		}
	}
}

// childEscalationAdapter uses the execution backend's declared fold slot.
func (c *conv) childEscalationAdapter() (EscalationAdapter, error) {
	descriptor := c.r.opts.Backends[c.rec.Backend].EscalationAdapter
	if descriptor == nil || c.r.escalations == nil {
		return nil, fmt.Errorf("child approval adapter unavailable")
	}
	d := descriptor()
	if !d.Wired {
		return nil, fmt.Errorf("escalation adapter %q unavailable", d.Name)
	}
	return escalationBrokerAdapter{broker: c.r.escalations, descriptor: d}, nil
}
