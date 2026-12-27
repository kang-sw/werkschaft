package mcp

import (
	"errors"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// LeadWakeNotice returns the hygiene notice the turn that wakes a hosted lead
// carries when its check is due, and none when the lead has no board. It never
// creates or imports a board.
//
// It runs on the waking turn's path, whose caller may already have given up on
// it: it records nothing, never calls the runner, and leaves the state owned by
// the scheduler goroutine alone. Only Delivered starts the next window.
func (n *WhiteboardNudges) LeadWakeNotice(replyID string, now time.Time) (wsagent.LeadWakeNotice, error) {
	var none wsagent.LeadWakeNotice
	t, ok, err := n.leadTarget(replyID)
	if err != nil || !ok {
		return none, err
	}
	// Opening an absent board probes for one to import; a wakeup leaves that
	// to the scheduler.
	if _, err := wsstate.Stat(n.stores.boardDirForKey(t.key)); errors.Is(err, fs.ErrNotExist) {
		return none, nil
	} else if err != nil {
		return none, err
	}
	var inner wswhiteboard.TicketResolver
	if n.tickets != nil {
		inner = n.tickets(t.root)
	}
	plan, _, err := n.peekHygiene(t, now, inner, &memoTicketResolver{seen: map[string]memoTicketStatus{}})
	if err != nil || !plan.Due() {
		return none, err
	}
	return wsagent.LeadWakeNotice{Text: plan.Message, Delivered: func(at time.Time) error {
		return n.stores.use(t.root, t.key, nil, false, func(slot *whiteboardSlot) error {
			if slot.board == nil {
				return nil
			}
			return slot.board.RecordHygieneReceipt(replyID, at)
		})
	}}, nil
}

// leadTarget finds the one lead session replyID names, by the scheduler's
// discovery rules: a reply ID that several lead keys share names nobody.
func (n *WhiteboardNudges) leadTarget(replyID string) (nudgeTarget, bool, error) {
	d := n.dirs()
	if skip, err := n.sessionDBNeedsCreateSkip(d); err != nil || skip {
		return nudgeTarget{}, false, err
	}
	var rows []discoveredSessionLead
	if err := n.records.withSessionDB(d, func(db *sessionDB) error {
		var err error
		rows, err = discoverSessionLeadsByReplyIDs(db, []string{replyID})
		return err
	}); err != nil {
		return nudgeTarget{}, false, err
	}
	var found []nudgeTarget
	for _, row := range rows {
		if id, ok := parseLeadNudgeIdentity(row); ok {
			found = append(found, nudgeTarget{row.key, id.Root})
		}
	}
	if len(found) != 1 || !filepath.IsAbs(found[0].root) {
		return nudgeTarget{}, false, nil
	}
	return found[0], true, nil
}
