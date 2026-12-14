package wsagent

import (
	"sync/atomic"
	"time"
)

// subagentMailDebounce is how long a conversation leaves mail that only its
// own spawned children sent unclaimed, counted from the first such arrival,
// so a child's mailbox.send report and the notice of its turn's end reach
// the parent as one wake instead of two. Mail from anyone else (its parent,
// a peer, a remote sender, the system) is claimed at once and takes the
// waiting child mail with it. Options.mailDebounce overrides it per runner.
var subagentMailDebounce = 5 * time.Second

// MailPeeker is an optional extension of LeadMail: a mailbox that can say,
// without claiming anything, who sent the mail a Drain would claim now. The
// runner debounces child-only mail (subagentMailDebounce) only through a
// LeadMail that implements it; any other LeadMail is drained at once.
type MailPeeker interface {
	// PeekMailSenders returns, oldest first, one entry per message a Drain
	// of key would claim now: its sender's reply-id, as Drain's
	// ClaimedMail.Sender gives it, or "" when the message has no sender,
	// comes from a remote peer, or its sender cannot be resolved from
	// memory. A "" entry never reads as a child's, so it ends a debounce.
	// It claims nothing, writes nothing and reads no file.
	PeekMailSenders(root, key string) ([]string, error)
}

// mailDebounceState is a conversation's child-mail debounce. Every field but
// armed belongs to the conversation's loop.
type mailDebounceState struct {
	// timerC fires once, subagentMailDebounce after the first arrival of
	// child-only mail; later child mail does not move it. It is nil while
	// no debounce is armed. stop cancels it.
	timerC <-chan time.Time
	stop   func()
	// armed mirrors timerC != nil for readers outside the loop that hold
	// c.mu (expiry, worktree release): mail waits in the mailbox while it
	// is set, so the conversation is not quiet.
	armed atomic.Bool
	// bypass is set while a flush that must not wait runs mailChanged: the
	// timer's own fire, a conversation parent's report hand-off (deliver),
	// a collection's admission, an expiry's recheck.
	bypass bool
	// noKick is set while a conversation parent's report hand-off claims
	// mail with no turn running: the claimed mail waits in the record so
	// the report's kick starts one turn that carries both, mail first.
	noKick bool
}
