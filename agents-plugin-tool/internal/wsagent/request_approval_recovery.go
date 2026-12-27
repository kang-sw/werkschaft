package wsagent

// Pending approvals live in daemon memory alone, so a restart loses them. Each
// child loaded at daemon start is owed one notice saying so, carried by the
// per-turn ambient of its next accepted input, or by the continuation that
// comes before one. The debt is kept on the runner, by reply ID, so it survives
// parking and unpark; it is never persisted and never starts a turn.

// restartApprovalDenial is conditional: the daemon does not know which
// children were waiting.
const restartApprovalDenial = "The daemon restarted. Any approval you had outstanding before the restart is lost and counts as denied; no further notice for it will follow. If you still need that action, repeat the call to request a new approval."

// oweRestartDenials records the children among a daemon start's records. It
// runs before any of them is loaded.
func (r *Runner) oweRestartDenials(recs []Record) {
	for _, rec := range recs {
		if !rec.Lead && rec.Parent != nil && rec.ClosedAt == "" && !rec.handedOff() {
			r.restartDenials.Store(rec.ReplyID, struct{}{})
		}
	}
}

// restartDenialDue is the notice this child is owed, "" when none is or the
// child is not writable now; the debt then stays.
func (c *conv) restartDenialDue() string {
	if c.r == nil || c.rec.Lead || c.rec.Parent == nil {
		return ""
	}
	if _, owed := c.r.restartDenials.Load(c.rec.ReplyID); !owed {
		return ""
	}
	if _, why := c.curlAuthority(); why != "" {
		return ""
	}
	return restartApprovalDenial
}

// restartDenialAmbient is the notice for the turn input being composed.
func (c *conv) restartDenialAmbient() string {
	notice := c.restartDenialDue()
	if notice != "" {
		c.restartDenialTook = true
	}
	return notice
}

// continuationDenial adds the notice to a child's continuation, which no turn
// input composes. carried travels with that text alone, so a failed send leaves
// nothing behind; restartDenialCarried settles it.
func (c *conv) continuationDenial(text string) (out string, carried bool) {
	notice := c.restartDenialDue()
	return ambientWithDirective(text, notice), notice != ""
}

// restartDenialCarried settles the debt once a continuation that carried the
// notice is accepted, or committed for a retry of the same text.
func (c *conv) restartDenialCarried(carried bool) {
	if carried {
		c.r.restartDenials.Delete(c.rec.ReplyID)
	}
}

// restartDenialAccepted settles the debt once an input that carried the
// notice is accepted.
func (c *conv) restartDenialAccepted() {
	if !c.restartDenialTook {
		return
	}
	c.restartDenialTook = false
	c.r.restartDenials.Delete(c.rec.ReplyID)
}
