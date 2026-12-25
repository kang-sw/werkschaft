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
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Plain-text output past either bound is no longer a brief acknowledgement.
const (
	whiteboardAckMaxRunes = 140
	whiteboardAckMaxLines = 2
)

// whiteboardOnlyAdvisory is staged, once, after a whiteboard-only turn that
// answered in plain text without touching the board.
const whiteboardOnlyAdvisory = "Your previous turn answered in plain text, but the user reads your output through the whiteboard only, and the board did not change. Put status milestones in wb:log, brief direct answers (~1 paragraph) in wb:reply, and longer explanations in wb:panel; keep plain-text output to a one-line acknowledgement."

const sidecarOnlyAdvisory = "Your previous reply left the board unchanged. Verify whiteboard.execute is available and send the missing update there. Keep chat to a one-line acknowledgement."

func boardAdvisory(sidecar bool) string {
	if sidecar {
		return sidecarOnlyAdvisory
	}
	return whiteboardOnlyAdvisory
}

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

// bumpLiveModeRevLocked advances a monotonic in-memory mode revision from
// prev. It seeds from UnixMicro rather than UnixNano so revisions advance
// across daemon restarts while remaining exact JS safe integers
// (<= Number.MAX_SAFE_INTEGER). Caller holds c.mu (or owns c before its loop
// starts).
func bumpLiveModeRevLocked(c *conv, prev int64) int64 {
	var now int64
	if c.r != nil && c.r.opts.Now != nil {
		now = c.r.opts.Now().UnixMicro()
	} else {
		now = time.Now().UnixMicro()
	}
	next := prev + 1
	if now > next {
		next = now
	}
	if next <= 0 {
		next = 1
	}
	return next
}

// bumpWhiteboardOnlyRevLocked advances c.wbOnlyRev monotonically.
func (c *conv) bumpWhiteboardOnlyRevLocked() int64 {
	c.wbOnlyRev = bumpLiveModeRevLocked(c, c.wbOnlyRev)
	return c.wbOnlyRev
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
// before their directive is composed. The current interaction still owns
// its IDs and warning until the backend takes the steer.
func (c *conv) noteSteerWhiteboard(recs []wsinbox.Record) {
	c.setWhiteboardOnly(whiteboardOnlyAfterRecs(c.rec.WhiteboardOnly, recs))
}

func (c *conv) boardSteerIDs(recs []wsinbox.Record) []string {
	if !c.rec.Lead || !c.rec.BoardSidecarEnabled {
		return nil
	}
	var ids []string
	for _, rec := range recs {
		if rec.Entry.WhiteboardFirst || userOriginEntry(rec.Entry) {
			ids = append(ids, rec.ID())
		}
	}
	return ids
}

func (c *conv) acceptBoardSteer(ids []string) {
	if len(ids) == 0 || !c.rec.BoardSidecarEnabled || !c.record().topLevelInteractiveLead() {
		return
	}
	if c.rec.HolderID == "" {
		c.mu.Lock()
		c.setBoardDeliveriesLocked(c.boardSteerTail(ids))
		c.mu.Unlock()
		return
	}
	c.update(func(rec *Record) {
		c.setBoardDeliveriesLocked(c.stageBoardSteer(rec, ids))
	})
}

// A non-user receipt can advance TurnMark without changing the interaction.
// Only a user receipt returns a new tail for publication under the same lock.
func (c *conv) stageBoardSteer(rec *Record, ids []string) []string {
	if !rec.BoardSidecarEnabled || !rec.topLevelInteractiveLead() {
		return nil
	}
	if len(ids) == 0 {
		if active := rec.BoardSidecarActive; active != nil {
			rec.checkpointBoardInputs(active.IDs)
		}
		return nil
	}
	delivered := c.boardSteerTail(ids)
	rec.checkpointBoardInputs(delivered)
	return delivered
}

// Build a private tail so a failed durable receipt cannot change live IDs.
// Holder replay can deliver a receipt before the attached turn is published.
func (c *conv) boardSteerTail(ids []string) []string {
	previous := boardDeliveryIDs(c.wbInputs)
	if c.replaying && c.rec.BoardSidecarActive != nil {
		previous = c.rec.BoardSidecarActive.IDs
	}
	ids = ids[max(0, len(ids)-wsinbox.DrainedCap):]
	keep := wsinbox.DrainedCap - len(ids)
	return slices.Concat(previous[max(0, len(previous)-keep):], ids)
}

// BoardSidecarWarning belongs to one lead interaction, including after the
// lead turn ends. A detached request retains just this cell, never the lead.
// The board registry serializes requests. Finish cannot undo a real write.
type BoardSidecarWarning struct {
	state atomic.Uint32
}

const (
	boardUnwritten uint32 = iota
	boardPending
	boardWritten
)

func (w *BoardSidecarWarning) Admit() {
	if w != nil {
		w.state.CompareAndSwap(boardUnwritten, boardPending)
	}
}

func (w *BoardSidecarWarning) Commit() {
	if w != nil {
		w.state.Store(boardWritten)
	}
}

func (w *BoardSidecarWarning) Finish() {
	if w != nil {
		w.state.CompareAndSwap(boardPending, boardUnwritten)
	}
}

// BoardSidecarInputs snapshots only IDs delivered to this interaction. A
// resident lead with no known IDs must never fall back to inbox history.
func (r *Runner) BoardSidecarInputs(boardKey string) ([]string, *BoardSidecarWarning, bool) {
	inputs, warning, resident := r.BoardSidecarDeliveries(boardKey)
	return boardDeliveryIDs(inputs), warning, resident
}

// BoardSidecarDeliveries binds dispatch to the current IDs and warning.
// Resolve stamps after releasing the conversation lock.
func (r *Runner) BoardSidecarDeliveries(boardKey string) ([]*BoardSidecarDelivery, *BoardSidecarWarning, bool) {
	c := r.resident(wsmailbox.ReplyID(boardKey))
	if c == nil {
		return nil, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rec.WSKey != boardKey || !c.rec.BoardSidecarEnabled {
		return nil, nil, true
	}
	return slices.Clone(c.wbInputs), c.wbWarning, true
}

func boardUserInputs(inputs []QueuedInput) (ids []string, user bool) {
	for _, in := range inputs {
		if in.WhiteboardFirst || in.User {
			user = true
			ids = append(ids, in.boardInputIDs()...)
		}
	}
	return ids, user
}

// Publish before the backend can call execute. nextTurn may leave other
// drained records queued behind a slash command. Only take this send's IDs.
func (c *conv) noteBoardSidecarInputs(inputs []QueuedInput) {
	ids, user := boardUserInputs(inputs)
	if !user {
		// A passive wake can continue the same outstanding interaction.
		if c.wbWarning != nil && c.wbWarning.state.Load() == boardPending {
			return
		}
		c.mu.Lock()
		c.wbWarning = new(BoardSidecarWarning)
		c.mu.Unlock()
		return
	}
	c.publishBoardSidecarInputs(ids)
}

func (c *conv) publishBoardSidecarInputs(ids []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setBoardDeliveriesLocked(ids)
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
		if c.rec.BoardSidecarEnabled && c.wbWarning == nil {
			c.publishBoardSidecarInputs(nil)
		}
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
	// Only a committed apply for this interaction counts. An older
	// detached request can advance the board at any point, even while idle.
	if c.rec.BoardSidecarEnabled && c.wbWarning != nil {
		if c.wbWarning.state.Load() == boardWritten {
			c.passive.clearAdvisory()
		} else if !briefAck(reply) {
			c.passive.putBoardAdvisory(c.openGen(), sidecarOnlyAdvisory, rev, ok, c.wbWarning)
		}
		return
	}
	if rev != snapshot {
		c.passive.clearAdvisory()
		return
	}
	if briefAck(reply) {
		return
	}
	c.passive.putAdvisory(c.openGen(), boardAdvisory(c.rec.BoardSidecarEnabled), rev, ok)
}
