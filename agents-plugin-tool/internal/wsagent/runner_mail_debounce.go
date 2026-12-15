package wsagent

import (
	"slices"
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

// DeferringWatcher is an optional extension of LeadMail: a Watch that also
// asks whether the conversation is deliberately leaving its waiting mail
// unclaimed (the child-mail debounce, or the peek that decides it). The
// runner installs a conversation's watch through it when its LeadMail
// implements it, and through Watch otherwise.
//
// After changed reports mail that stays queued, the watch backs off before
// it looks again. A mailbox wake (any in-process send or nudge, daemon-wide)
// ends that backoff early only while deferring reports true, evaluated when
// the wake arrives, and at most once per wsmailbox.WakeNudgeInterval (later
// wakes inside the interval collapse into one trailing recheck at its end).
// While deferring reports false (for example a hidden conversation that
// cannot claim), wakes leave the backoff running. A plain Watch behaves as
// if deferring always reported false. deferring is called from the watch's
// goroutine and must not block.
type DeferringWatcher interface {
	WatchDeferring(root, key string, changed func(), deferring func() bool) (stop func())
}

// mailDebounceState is a conversation's child-mail debounce. Every field but
// armed and deciding belongs to the conversation's loop.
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
	// deciding is set while holdChildMail peeks and decides, so a wake
	// landing between the peek and armed.Store(true) is still honored.
	deciding atomic.Bool
	// bypass is set while a flush that must not wait runs mailChanged: the
	// timer's own fire, a conversation parent's report hand-off (deliver),
	// a collection's admission, an expiry's recheck.
	bypass bool
	// noKick is set while a conversation parent's report hand-off claims
	// mail with no turn running: the claimed mail waits in the record so
	// the report's kick starts one turn that carries both, mail first.
	noKick bool
	// reportMail holds the texts of claimed mail that hand-off moved into
	// Record.Reports while they wait there (reportsCarryMail): the turn
	// that takes those reports delivers mail, so it clears heldSenders,
	// and counts as genuine external input, as a turn with mail does, and
	// the cap-abort fence sees the moved mail as it sees Record.Mail.
	reportMail []string
}

// holdChildMail is the debounce gate mailChanged runs before it claims
// anything: it reports whether the waiting mail stays in the mailbox for
// now. It holds mail only through a MailPeeker, and only while every
// message a claim would take is from the conversation's own spawned
// children; then it arms the debounce timer once, at the first such
// arrival, and a later call (more child mail, the watch's retry) neither
// re-arms nor extends it. Anything else (mail from anyone not a child, an
// empty or failed peek, a flush that must not wait) ends the debounce and
// lets mailChanged claim the whole mailbox at once, held child mail
// included. It runs in the loop, mid-turn or not.
func (c *conv) holdChildMail() bool {
	if c.mailDebounce.bypass {
		c.stopMailDebounce()
		return false
	}
	peeker, ok := c.r.opts.Mail.(MailPeeker)
	if !ok {
		return false
	}
	rec := c.record()
	c.mailDebounce.deciding.Store(true)
	defer c.mailDebounce.deciding.Store(false)
	senders, err := peeker.PeekMailSenders(rec.Root, rec.WSKey)
	if err != nil || len(senders) == 0 {
		c.stopMailDebounce()
		return false
	}
	for _, sender := range senders {
		if c.r.mailRelation(rec, sender) != "child" {
			c.stopMailDebounce()
			return false
		}
	}
	if c.mailDebounce.timerC == nil {
		c.mailDebounce.timerC, c.mailDebounce.stop = c.r.opts.Timer(c.r.opts.mailDebounce)
		c.mailDebounce.armed.Store(true)
	}
	return true
}

// stopMailDebounce disarms the debounce timer, if armed. It runs in the
// loop.
func (c *conv) stopMailDebounce() {
	if stop := c.mailDebounce.stop; stop != nil {
		stop()
	}
	c.mailDebounce.timerC, c.mailDebounce.stop = nil, nil
	c.mailDebounce.armed.Store(false)
}

// mailDebounceFired takes the held child mail once the debounce window
// ends. It runs in the loop.
func (c *conv) mailDebounceFired() {
	c.mailDebounce.timerC, c.mailDebounce.stop = nil, nil
	c.mailDebounce.armed.Store(false)
	c.flushMail()
}

// flushMail is mailChanged past the debounce gate: whatever waits in the
// mailbox is claimed now, child mail included. It runs in the loop.
func (c *conv) flushMail() {
	c.stopMailDebounce()
	c.mailDebounce.bypass = true
	c.mailChanged()
	c.mailDebounce.bypass = false
}

// claimMailNoKick claims whatever waits in the mailbox, held child mail
// included, into the record (or a running turn that takes mail mid-turn)
// without the claim's own kick. It runs in the loop.
func (c *conv) claimMailNoKick() {
	c.stopMailDebounce()
	c.mailDebounce.bypass, c.mailDebounce.noKick = true, true
	c.mailChanged()
	c.mailDebounce.bypass, c.mailDebounce.noKick = false, false
}

// reportsCarryMail reports whether reports, the Record.Reports a turn
// takes, carry mail a hand-off moved there (takeReportsWithMail). Such a
// turn delivers claimed mail: genuine external input, as Record.Mail is.
// It runs in the loop.
func (c *conv) reportsCarryMail(reports []string) bool {
	return len(reports) > 0 && len(c.mailDebounce.reportMail) > 0
}

// fenceMail is the claimed mail the cap-abort fence compares against its
// snapshot: Record.Mail, then the mail a hand-off moved into the waiting
// Record.Reports. It runs in the loop.
func (c *conv) fenceMail() []string {
	if !c.reportsCarryMail(c.rec.Reports) {
		return c.rec.Mail
	}
	return append(slices.Clone(c.rec.Mail), c.mailDebounce.reportMail...)
}

// mailWaitingLocked reports whether mail waits for the conversation
// outside its record: a watch signal the loop has not taken, or child mail
// the debounce leaves in the mailbox. Caller holds c.mu.
func (c *conv) mailWaitingLocked() bool {
	return len(c.mailC) != 0 || c.mailDebounce.armed.Load()
}

// mailDeferring reports whether the conversation is deliberately leaving its
// waiting mail unclaimed (either peeking to decide or holding child-only mail
// in the debounce window). Safe from any goroutine and never blocks.
//
// Reads deciding before armed so a concurrent caller cannot observe
// armed==false before armed.Store(true) and then deciding==false after
// holdChildMail returns.
func (c *conv) mailDeferring() bool {
	return c.migrationHold.Load() || c.mailDebounce.deciding.Load() || c.mailDebounce.armed.Load()
}

// takeReportsWithMail takes a child's report texts (deliver) together with
// the conversation's waiting mail, so a child's mailbox.send report and the
// report of its turn reach the conversation as one wake, the mail first. A
// running turn that takes mail mid-turn gets the mail steered, then each
// report through takeReport. Otherwise the mail is claimed without its own
// kick and moved to the end of the waiting reports, before texts, so the
// one turn that starts carries both in that order; kickInput's own order
// (reports, then mail) is unchanged. With no texts it is flushMail. It runs
// in the loop.
func (c *conv) takeReportsWithMail(texts []string) {
	if len(texts) == 0 {
		c.flushMail()
		return
	}
	c.stopMailDebounce()
	if c.steersMail() {
		c.flushMail()
	} else {
		c.claimMailNoKick()
	}
	if len(c.rec.Mail) == 0 {
		for _, text := range texts {
			c.takeReport(text)
		}
		return
	}
	// The held mail and the reports behind it wait for one turn, as
	// takeSteerLive's fallback keeps a report: steering a report now would
	// put it ahead of mail that could not be steered.
	var split []string
	for _, text := range texts {
		split = append(split, splitReportTexts(text)...)
	}
	c.parkedReports = 0
	c.mailDebounce.reportMail = append(c.mailDebounce.reportMail, c.rec.Mail...)
	c.update(func(rec *Record) {
		rec.Reports = append(append(rec.Reports, rec.Mail...), split...)
		rec.Mail = nil
	})
	c.kick()
	c.changed(false)
}
