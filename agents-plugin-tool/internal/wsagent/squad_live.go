package wsagent

import (
	"fmt"
	"time"
)

// NotifySquadChanged schedules one coalesced round over resident conversations.
func (r *Runner) NotifySquadChanged() {
	if r == nil {
		return
	}
	n := &r.squadLive
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case n.closed, n.armed:
	case n.running:
		n.again = true
	default:
		r.armSquadLiveLocked()
	}
}

// armSquadLiveLocked arms the next delivery round; n.mu is held.
func (r *Runner) armSquadLiveLocked() {
	n := &r.squadLive
	if n.closed {
		return
	}
	d := r.opts.companionLiveDebounce
	if d <= 0 {
		d = defaultCompanionLiveDebounce // a Runner built without NewRunner
	}
	n.armed = true
	n.timer = time.AfterFunc(d, r.squadLiveRound)
}

func (r *Runner) squadLiveRound() {
	n := &r.squadLive
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	n.armed, n.running, n.timer = false, true, nil
	n.mu.Unlock()
	r.steerSquadLive()
	n.mu.Lock()
	defer n.mu.Unlock()
	n.running = false
	if n.again {
		n.again = false
		r.armSquadLiveLocked()
	}
}

// stopSquadLive stops an armed delivery round and refuses new ones; a
// round already running finishes without arming another.
func (r *Runner) stopSquadLive() {
	n := &r.squadLive
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed, n.armed, n.again = true, false, false
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
}

// steerSquadLive offers resident ordinary leads their live delta.
func (r *Runner) steerSquadLive() {
	if r.opts.SquadContext == nil {
		return
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		c.mu.Lock()
		eligible := c.rec.Lead && c.rec.CompanionRole == ""
		c.mu.Unlock()
		if eligible {
			c.do(c.steerSquadLive)
		}
	}
}

// steerSquadLive never creates a conversation or unparks a lead. It runs in
// the resident conversation loop and holds unsupported deltas for admission.
func (c *conv) steerSquadLive() {
	if !c.rec.Lead || c.rec.CompanionRole != "" || !c.steersMail() || c.released() != "" || c.r.durableProcess(c.rec.Backend) {
		return
	}
	ctl := controlsFor(c.proc)
	if ctl.steer == nil || ctl.replacesTurn {
		return
	}
	// Build through the same epoch path as admission, then skip if squad is unchanged.
	text := c.compactionAmbientBlock()
	if c.compactionAmbient.pendingSquad.digest == "" {
		c.compactionAmbientSettled(false)
		return
	}
	if c.rec.WhiteboardOnly {
		text += "\n" + whiteboardFirstDirective
	}
	if err := ctl.steer.Steer(ambientBlock(text)); err != nil {
		c.compactionAmbientSettled(false)
		fmt.Fprintf(c.r.opts.Log, "agent %s: steer squad context: %v\n", c.rec.ReplyID, err)
		return
	}
	c.compactionAmbientSettled(true)
	c.modelWaitExternalSteered()
}
