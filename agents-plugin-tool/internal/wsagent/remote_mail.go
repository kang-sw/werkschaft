package wsagent

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
)

// RemoteMailHooks receives texts only from daemon-claimed mail fields, never
// arbitrary user prompts or assistant output. Implementations correlate the
// exact daemon envelope before forwarding accepted handles to TurnHooks.
type RemoteMailHooks interface {
	SubmittedMail(sessionReplyID string, texts []string) error
	EndTurn(sessionReplyID string) error
}

// DurableRemoteMailHooks stages attribution before the runner consumes mail.
type DurableRemoteMailHooks interface {
	StageMail(sessionReplyID, inputID string, texts []string) error
	SubmittedInput(sessionReplyID, inputID string) error
	DiscardInput(sessionReplyID, inputID string) error
}

func isRemoteSender(sender string) bool {
	_, remote := wsmailbox.RemoteHandle(sender)
	return remote
}

func (c *conv) submittedRemoteMail(texts ...string) {
	if h := c.r.opts.RemoteMail; h != nil && len(texts) > 0 {
		if err := h.SubmittedMail(c.rec.ReplyID, texts); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: remote input: %v\n", c.rec.ReplyID, err)
		}
	}
}

func (c *conv) endRemoteTurn() {
	if c.compactResume || c.compactPending != nil && c.compactPending.resume || c.compactInternalTurn {
		return
	}
	if h := c.r.opts.RemoteMail; h != nil {
		if err := h.EndTurn(c.rec.ReplyID); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: remote turn settlement: %v\n", c.rec.ReplyID, err)
		}
	}
}

// RemoteSessionClass projects live runner ownership, including parked workers,
// without rehydrating a conversation or reading its persisted record. Unknown
// and handed-off sessions are left to the daemon's current external index.
func (r *Runner) RemoteSessionClass(id string) (wsremote.SessionClass, bool) {
	if r == nil || !r.OwnsLive(id) {
		return "", false
	}
	r.mu.Lock()
	c := r.convs[id]
	rec, _ := r.closedRecordLocked(id)
	parked := r.parked[id]
	r.mu.Unlock()
	hidden := false
	if c != nil {
		c.mu.Lock()
		rec, hidden = c.rec, c.hidden
		closed := c.closed || c.parkedOut
		c.mu.Unlock()
		if closed && !r.OwnsLive(id) {
			return "", false
		}
	} else if !parked {
		return "", false
	}
	if hidden || rec.Parent != nil || !rec.Lead || rec.CompanionRole == "companion-body" || rec.CompanionRole == "rig-studio" {
		return wsremote.Ineligible, true
	}
	if rec.CompanionRole != "" {
		gate, ok := r.opts.RemoteMail.(interface{ CompanionRemoteEligible(string) bool })
		if rec.CompanionRole != "companion-work" || !ok || !gate.CompanionRemoteEligible(id) {
			return wsremote.Ineligible, true
		}
	}
	if rec.ClosedAt != "" || rec.HandedOffAt != "" {
		return wsremote.Stopped, true
	}
	return wsremote.AutoWake, true
}
