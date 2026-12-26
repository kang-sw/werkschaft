package main

// onCardOpenLeadClosed drops a closed lead's waiting card opens. It shares the
// meeting host's late-bound daemon.
func (h *meetingHost) onCardOpenLeadClosed(replyID string) {
	if h != nil {
		if d := h.live.Load(); d != nil {
			d.CardOpenLeadClosed(replyID)
		}
	}
}
