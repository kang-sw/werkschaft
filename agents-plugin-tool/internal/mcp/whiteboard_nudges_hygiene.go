package mcp

import (
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// PokeHygiene re-arms the hygiene deadline of replyID's scheduled board after a
// commit that changed holds, a snooze or dashboard activity but not the board
// revision. A reply ID with no scheduled board is ignored.
func (n *WhiteboardNudges) PokeHygiene(replyID string) {
	n.mu.Lock()
	if n.hygienePending == nil {
		n.hygienePending = map[string]bool{}
	}
	n.hygienePending[replyID] = true
	n.mu.Unlock()
	select {
	case n.changed <- struct{}{}:
	default:
	}
}

// rearmHygiene makes every scheduled board of a poked reply ID due now, which
// discards the deadline computed before the poke.
func rearmHygiene(boards map[nudgeTarget]time.Time, poked map[string]bool) {
	if len(poked) == 0 {
		return
	}
	for t := range boards {
		if poked[wsmailbox.ReplyID(t.key)] {
			boards[t] = time.Time{}
		}
	}
}

// hygieneAllowed reports whether reg's lead takes hygiene mail now. While it
// does not, hygiene adds neither a notice nor a deadline to the schedule. It is
// asked before the board is evaluated and again under the board lock right
// before the send, so it must stay lock-free. A hosted lead takes it only while
// woken: until then its next ordinary turn carries the notice (LeadWakeNotice).
func (n *WhiteboardNudges) hygieneAllowed(reg wsdashboard.Registration) bool {
	if !reg.Hosted {
		return true
	}
	agents, ok := n.agents.(interface{ LeadWoken(string) bool })
	return ok && agents.LeadWoken(reg.ReplyID)
}

// processBoard runs the board's ordinary notices, then its hygiene check, and
// returns the earlier of their next deadlines. The two deliver separate mails
// with separate receipts, and a hygiene failure only shortens the deadline.
func (n *WhiteboardNudges) processBoard(t nudgeTarget, now time.Time) (time.Time, nudgePresence) {
	var inner wswhiteboard.TicketResolver
	if n.tickets != nil {
		inner = n.tickets(t.root)
	}
	tickets := &memoTicketResolver{seen: map[string]memoTicketStatus{}}
	next, presence := n.processNotices(t, now, inner, tickets)
	if presence != nudgePresent {
		// No board, an ineligible lead, or a failure that retries soon anyway.
		return next, presence
	}
	hygiene, _, err := n.processHygiene(t, now, inner, tickets)
	if err != nil {
		fmt.Fprintf(n.log, "whiteboard hygiene: %s: %v\n", wsmailbox.ReplyID(t.key), err)
	}
	if err != nil || !hygiene.IsZero() && !hygiene.After(now) {
		hygiene = now.Add(n.interval)
	}
	if err == nil && tickets.checked {
		if n.checks == nil {
			n.checks = map[nudgeTarget]nudgeBoardCheck{}
		}
		check := tickets.check
		check.tickets = tickets.seen
		n.checks[t] = check
	}
	if next.IsZero() || !hygiene.IsZero() && hygiene.Before(next) {
		next = hygiene
	}
	return next, presence
}

// processHygiene evaluates the board's hygiene check and mails a due notice. It
// returns the check's next deadline, zero for none, and whether an idle topic
// waits only on a linked ticket, which needs the periodic ticket re-check.
func (n *WhiteboardNudges) processHygiene(t nudgeTarget, now time.Time, inner wswhiteboard.TicketResolver, tickets *memoTicketResolver) (time.Time, bool, error) {
	replyID := wsmailbox.ReplyID(t.key)
	reg, err := n.initialRegistration(replyID)
	if err != nil {
		return time.Time{}, false, err
	}
	if !n.hygieneAllowed(reg) {
		return time.Time{}, false, nil
	}
	if err := n.settleHygieneReceipt(t, replyID, now); err != nil {
		// The lead already has this window's notice; only its receipt is owed.
		fmt.Fprintf(n.log, "whiteboard hygiene: %s: receipt: %v\n", replyID, err)
		return now.Add(whiteboardNudgeRecoveryInterval), false, nil
	}

	plan, unchanged, err := n.peekHygiene(t, now, inner, tickets)
	if err != nil || !plan.Due() {
		return plan.Next, plan.Tickets, err
	}

	// Built outside the board lock, like the ordinary notice's gate.
	gate := n.deliveryGate(t, n.hygieneAllowed)
	if !gate() {
		return now.Add(whiteboardNudgeRecoveryInterval), plan.Tickets, nil
	}
	mail, mailed := n.mailer(), false
	if err := unchanged(func(board *wswhiteboard.BoardDB) error {
		var err error
		plan, err = board.NotifyHygiene(replyID, now, gate, func(message string) error {
			if err := mail(replyID, message, now); err != nil {
				return err
			}
			mailed = true
			return nil
		}, wswake.Mailbox.Wake, tickets)
		return err
	}); err != nil {
		if mailed {
			n.rememberHygieneMail(t, now)
		}
		return time.Time{}, plan.Tickets, err
	}
	if plan.Due() { // refused under the lock
		return now.Add(n.interval), plan.Tickets, nil
	}
	return plan.Next, plan.Tickets, nil
}

// peekHygiene evaluates t's hygiene check for its lead without sending or
// recording anything. Linked tickets are resolved into tickets outside every
// board lock. unchanged runs a step on the board only while it still is the
// evaluated one; it is nil when there is no board. Any goroutine may call it.
func (n *WhiteboardNudges) peekHygiene(t nudgeTarget, now time.Time, inner wswhiteboard.TicketResolver, tickets *memoTicketResolver) (plan wswhiteboard.HygienePlan, unchanged func(func(*wswhiteboard.BoardDB) error) error, err error) {
	replyID := wsmailbox.ReplyID(t.key)
	var stems []string
	var instance, revision, hygiene uint64
	present := false
	err = n.stores.use(t.root, t.key, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		if tickets.checked && !tickets.check.matches(slot) {
			return errNudgeBoardChanged
		}
		present = true
		instance = slot.board.Instance()
		revision, hygiene = slot.revisions()
		var err error
		stems, err = slot.board.HygieneTicketStems(replyID, now)
		return err
	})
	if err != nil || !present {
		return plan, nil, err
	}
	if inner == nil {
		for _, stem := range stems {
			tickets.seen[stem] = memoTicketStatus{}
		}
	}
	if inner != nil {
		// Outside every board lock: a lookup may read the ticket tree.
		for _, stem := range stems {
			if _, seen := tickets.seen[stem]; !seen {
				status, ok := inner.TicketStatus(stem)
				tickets.seen[stem] = memoTicketStatus{status, ok}
			}
		}
	}
	unchanged = func(fn func(*wswhiteboard.BoardDB) error) error {
		return n.stores.use(t.root, t.key, nil, false, func(slot *whiteboardSlot) error {
			if slot.board == nil || slot.board.Instance() != instance {
				return errNudgeBoardChanged
			}
			if r, h := slot.revisions(); r != revision || h != hygiene {
				return errNudgeBoardChanged
			}
			err := fn(slot.board)
			if err == nil {
				tickets.check, tickets.checked = n.stores.stampNudgeCheck(t, slot), true
			}
			return err
		})
	}
	err = unchanged(func(board *wswhiteboard.BoardDB) error {
		var err error
		plan, err = board.PeekHygiene(replyID, now, tickets)
		return err
	})
	return plan, unchanged, err
}

// rememberHygieneMail records a notice that was mailed at the given time but
// has no stored receipt, so later passes do not mail it again.
func (n *WhiteboardNudges) rememberHygieneMail(t nudgeTarget, at time.Time) {
	if n.hygieneUnrecorded == nil {
		n.hygieneUnrecorded = map[nudgeTarget]time.Time{}
	}
	for other, sent := range n.hygieneUnrecorded {
		if !wswhiteboard.HygieneWindowOpen(sent, at) {
			delete(n.hygieneUnrecorded, other)
		}
	}
	n.hygieneUnrecorded[t] = at
}

// settleHygieneReceipt writes the receipt a remembered mail still owes, stamped
// with its send time. Once that window has passed, or a wakeup notice opened a
// later one, the receipt means nothing and is dropped.
func (n *WhiteboardNudges) settleHygieneReceipt(t nudgeTarget, replyID string, now time.Time) error {
	sent, owed := n.hygieneUnrecorded[t]
	if !owed {
		return nil
	}
	if wswhiteboard.HygieneWindowOpen(sent, now) {
		if err := n.stores.use(t.root, t.key, nil, false, func(slot *whiteboardSlot) error {
			if slot.board == nil {
				return nil
			}
			return slot.board.SettleHygieneReceipt(replyID, sent, now)
		}); err != nil {
			return err
		}
	}
	delete(n.hygieneUnrecorded, t)
	return nil
}
