package wsagent

// Pending approvals live in daemon memory alone, so a restart loses them. Each
// child loaded at daemon start is owed one notice saying so, carried by the
// per-turn ambient of its next accepted input. The debt is kept on the runner,
// by reply ID, so it survives parking and unpark; it is never persisted and
// never starts a turn.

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

// restartDenialAmbient is the notice for the input being composed, "" when
// none is owed or the child is not writable now; the debt then stays.
func (c *conv) restartDenialAmbient() string {
	if c.r == nil || c.rec.Lead || c.rec.Parent == nil {
		return ""
	}
	if _, owed := c.r.restartDenials.Load(c.rec.ReplyID); !owed {
		return ""
	}
	if _, why := c.curlAuthority(); why != "" {
		return ""
	}
	c.restartDenialTook = true
	return restartApprovalDenial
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
