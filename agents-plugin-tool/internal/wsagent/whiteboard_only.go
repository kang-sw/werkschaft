// whiteboard_only.go keeps a hosted lead's sticky whiteboard-only state and the
// one-shot corrective advisory for a turn that ignored it.
//
// The composer's whiteboard toggle rides each user message as
// Entry.WhiteboardFirst. A turn woken by anything else (a child's report, peer
// mail, an exec notice, a restore) carries no such message, so the state is
// kept on the Record: a user message sets or clears it, nothing else does.
package wsagent

import (
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Plain-text output past either bound is no longer a brief acknowledgement.
const (
	whiteboardAckMaxRunes = 140
	whiteboardAckMaxLines = 2
)

// whiteboardOnlyAdvisory is staged, once, after a whiteboard-only turn that
// answered in plain text without touching the board.
const whiteboardOnlyAdvisory = "Your previous turn answered in plain text, but the user reads your output through the whiteboard only, and the board did not change. Put status milestones in wb:log, brief direct answers (~1 paragraph) in wb:reply, and longer explanations in wb:panel; keep plain-text output to a one-line acknowledgement."

// userOriginEntry reports whether e is a message the user typed into the
// composer. The inbox also carries what the runner and daemon write for
// themselves: scheduled prompts, exec notices, interrupts, slash commands, and
// the system prompt of a manually triggered quota continuation (which is sent
// as an operator entry so it runs interactively). None of those says anything
// about the user's whiteboard toggle.
func userOriginEntry(e wsinbox.Entry) bool {
	if (!e.User && !e.Operator) || e.Command != nil || e.Cron != nil || e.EventID != "" || e.Interrupt {
		return false
	}
	if len(e.Parts) == 1 && (e.Parts[0] == quotaContinuationPrompt(true) || e.Parts[0] == quotaContinuationPrompt(false)) {
		return false
	}
	return true
}

// foldWhiteboardOnly applies one input to the sticky state: a message sent
// with the toggle sets it, a user message sent without clears it, anything
// else leaves it. Only the composer produces WhiteboardFirst, so it counts as
// user input whatever route it took (a LAN browser's message is not an
// operator entry).
func foldWhiteboardOnly(on, whiteboardFirst, user bool) bool {
	switch {
	case whiteboardFirst:
		return true
	case user:
		return false
	}
	return on
}

// whiteboardOnlyAfter folds a turn's inputs, in order, into the sticky state.
func whiteboardOnlyAfter(on bool, inputs []QueuedInput) bool {
	for _, in := range inputs {
		on = foldWhiteboardOnly(on, in.WhiteboardFirst, in.User)
	}
	return on
}

// whiteboardOnlyAfterRecs is whiteboardOnlyAfter for inbox records (a steer).
func whiteboardOnlyAfterRecs(on bool, recs []wsinbox.Record) bool {
	for _, rec := range recs {
		on = foldWhiteboardOnly(on, rec.Entry.WhiteboardFirst, userOriginEntry(rec.Entry))
	}
	return on
}

// bumpWhiteboardOnlyRevLocked advances c.wbOnlyRev monotonically. It seeds
// from UnixMicro rather than UnixNano so revisions advance across daemon
// restarts while remaining exact JS safe integers (<= Number.MAX_SAFE_INTEGER).
// Caller holds c.mu (or owns c before its loop starts).
func (c *conv) bumpWhiteboardOnlyRevLocked() int64 {
	var now int64
	if c.r != nil && c.r.opts.Now != nil {
		now = c.r.opts.Now().UnixMicro()
	} else {
		now = time.Now().UnixMicro()
	}
	next := c.wbOnlyRev + 1
	if now > next {
		next = now
	}
	if next <= 0 {
		next = 1
	}
	c.wbOnlyRev = next
	return next
}

// commitWhiteboardOnly persists next before mutating c.rec.WhiteboardOnly and
// bumping c.wbOnlyRev so a persistence failure leaves memory, revision, and
// disk consistent and a retry re-attempts persistence.
func (c *conv) commitWhiteboardOnly(next bool) (int64, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	candidate := c.rec
	candidate.WhiteboardOnly = next
	c.mu.Unlock()
	if !c.deferRecordPersist {
		if err := c.writeRecord(candidate); err != nil {
			return 0, err
		}
	}
	c.mu.Lock()
	c.rec.WhiteboardOnly = next
	rev := c.bumpWhiteboardOnlyRevLocked()
	c.syncStateLocked()
	c.mu.Unlock()
	if c.deferRecordPersist {
		c.recordDirty = true
	} else {
		c.recordDirty = false
	}
	return rev, nil
}

// setWhiteboardOnly makes next the lead's sticky state, persisting a change.
// Leaving the mode drops a pending advisory, which no longer applies. It runs
// on the conversation's loop.
func (c *conv) setWhiteboardOnly(next bool) bool {
	if !c.rec.Lead || c.rec.CompanionRole != "" {
		return false
	}
	if next != c.rec.WhiteboardOnly {
		c.update(func(rec *Record) {
			rec.WhiteboardOnly = next
			c.bumpWhiteboardOnlyRevLocked()
		})
	}
	if !next {
		c.passive.clearAdvisory()
	}
	return next
}

// setWhiteboardOnlyOp handles an explicit dashboard toggle of whiteboard-only
// mode for a non-child, non-companion hosted lead session, returning the
// session's current monotonic whiteboard-only revision.
func (c *conv) setWhiteboardOnlyOp(next bool) (int64, error) {
	rec := c.record()
	if !rec.Lead || rec.CompanionRole != "" || c.r.isChildRecord(rec) {
		return 0, &requestError{status: http.StatusForbidden, msg: "whiteboard_only applies to hosted lead sessions only"}
	}
	changed := next != rec.WhiteboardOnly
	var rev int64
	if changed {
		var err error
		if rev, err = c.commitWhiteboardOnly(next); err != nil {
			return 0, err
		}
	} else {
		c.mu.Lock()
		rev = c.wbOnlyRev
		c.mu.Unlock()
	}
	if !next {
		c.passive.clearAdvisory()
	}
	if changed {
		c.changed(false)
	}
	return rev, nil
}

// noteSteerWhiteboard persists the sticky state the steered records leave,
// before their directive is composed (steerWithDirective).
func (c *conv) noteSteerWhiteboard(recs []wsinbox.Record) {
	c.setWhiteboardOnly(whiteboardOnlyAfterRecs(c.rec.WhiteboardOnly, recs))
}

// boardRevision reads the lead's board revision through the daemon's in-memory
// hook without touching disk; ok is false without a hook, for a non-lead, or
// when the lead lacks a root or session key.
func (c *conv) boardRevision() (rev uint64, ok bool) {
	if c == nil || c.r == nil {
		return 0, false
	}
	fn := c.r.opts.WhiteboardRevision
	if fn == nil || !c.rec.Lead || c.rec.Root == "" || c.rec.WSKey == "" {
		return 0, false
	}
	return fn(filepath.Clean(c.rec.Root), c.rec.WSKey), true
}

// snapshotBoardRevision records the board revision at a turn's start, for
// stageWhiteboardNudge. A lead outside whiteboard-only mode skips the read.
func (c *conv) snapshotBoardRevision() {
	c.wbRev, c.wbRevOK = 0, false
	if c.rec.Lead && c.rec.WhiteboardOnly {
		c.wbRev, c.wbRevOK = c.boardRevision()
	}
}

// briefAck reports whether reply is short enough to be a chat acknowledgement.
func briefAck(reply string) bool {
	reply = strings.TrimSpace(reply)
	return utf8.RuneCountInString(reply) <= whiteboardAckMaxRunes && strings.Count(reply, "\n") < whiteboardAckMaxLines
}

// stageWhiteboardNudge runs when a lead's ordinary turn ended. In whiteboard-
// only mode, a turn that left the board unchanged yet answered at length in
// plain text (reply, the turn's final message) stages one advisory for the
// next turn's input; it starts no turn and costs none. A turn that did change the board, or a lead that left the
// mode, drops a pending advisory. A failed or interrupted turn, or one whose
// start was not observed (no hook, a rejoined process), stages and drops
// nothing.
func (c *conv) stageWhiteboardNudge(turnErr, reply string) {
	snapshot, known := c.wbRev, c.wbRevOK
	c.wbRev, c.wbRevOK = 0, false
	if !c.rec.Lead {
		return
	}
	if !c.rec.WhiteboardOnly {
		c.passive.clearAdvisory()
		return
	}
	if turnErr != "" || c.summaryReason == wslive.TurnAborted || !known {
		return
	}
	rev, ok := c.boardRevision()
	if !ok {
		return
	}
	if rev != snapshot {
		c.passive.clearAdvisory()
		return
	}
	if briefAck(reply) {
		return
	}
	c.passive.putAdvisory(c.openGen(), whiteboardOnlyAdvisory, rev, ok)
}
