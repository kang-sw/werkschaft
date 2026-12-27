package wsagent

// LeadStartState holds transient first-turn context and its delivery receipt.
// A renderer can be retried; Delivered must not be called for a rejected send.
type LeadStartState struct {
	Text      string
	Delivered func()
}

// acceptPendingNote acknowledges only the latest render, once. The loop owns
// this callback; clear it before invocation so duplicate acceptance is harmless.
func (c *conv) acceptPendingNote() {
	c.acceptPendingCompactionNote()
	delivered := c.pendingNoteDelivered
	c.pendingNoteDelivered = nil
	if delivered != nil {
		delivered()
	}
}

func (c *conv) clearPendingNote() {
	c.acceptPendingNote()
	c.clearRestoreID()
	c.compactNote = ""
	c.compactNoteStatic = ""
}
