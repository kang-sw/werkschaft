package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// A Codex worker whose replay may have lost records of its open turn is
// settled from Codex's own saved history (thread/read). The runner loop asks
// and decides. The mapper turns the one answer it was told to expect into
// events on the ordered stream, and the RPC callback reports only a failure, so
// a turn has a single path to its result.

// The reasons reach the parent and the log. They are fixed, so that neither an
// RPC error nor any message text can appear there.
const (
	codexReadUnavailable   = "the held process cannot reconcile RPC messages"
	codexReadMalformed     = "the saved history is malformed"
	codexReadEmpty         = "the saved history is empty"
	codexReadMissing       = "the saved history does not contain the worker's turn"
	codexReadContradictory = "the saved history contradicts itself"
	codexReadIncomplete    = "the saved history of the worker's turn is incomplete"
	codexReadCut           = "the worker's turn was cut for a compaction that cannot be resumed"
	codexReadExited        = "the agent process ended before its turn was reconciled"
)

const (
	// maxStaleCodexReads bounds the answers in a row that still show an ended
	// turn as running. The delay lets the app-server settle its status.
	maxStaleCodexReads  = 4
	codexStaleReadDelay = 200 * time.Millisecond
)

// codexTurnRead is what one thread/read shows of the expected worker turn.
type codexTurnRead struct {
	id     string // request id
	reason string // a fixed failure reason, or "" for a usable answer
	// running: a turn still runs, so only a read after its end can settle.
	// stale: that turn is one whose end the stream has already shown.
	running, stale bool
	// For a finished turn, its whole history.
	interrupted bool
	items       []codexItem
}

// codexReadState is the runner's side of the recovery.
type codexReadState struct {
	id       string // the read in flight, or ""
	ended    bool   // a turn ended after it was asked
	stale    int    // stale answers in a row
	accepted *codexTurnRead
	failing  bool // the failure's own cleanup must not fail the turn again
}

// codexTurnReader is a held Codex process that can read a turn's history.
type codexTurnReader interface {
	// readTurn makes the stream expect one answer about turn. ask sends the
	// request and waits. It belongs off the loop.
	readTurn(turn string) (id string, ask func() error)
}

// codexTurnTracker is the mapper's side. It is guarded by the mapper's mutex.
type codexTurnTracker struct {
	// turn is the open worker turn's id, trusted by the record at attach or
	// named by the runner's read. It is not the running turn: a replayed start
	// must still reach the runner, and the turn may be over.
	turn  string
	ended bool
	// otherStarted: another turn started since the last gap, so an idle stream
	// does not mean that turn still runs.
	otherStarted bool
	// read is the only answer to map for turn, and idleRead the only one for a
	// worker with no open turn. Any other is from an earlier daemon.
	read, idleRead string
	// settled holds the turns a settling history showed as over. Their late
	// boundaries must not touch a later turn.
	settled map[string]bool
}

func (m *codexMapper) seedWorkerTurn(turn string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.track.turn = turn
}

func (m *codexMapper) expectTurnRead(id, turn string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.track.turn != turn {
		m.track.turn, m.track.ended = turn, m.endedTurn == turn
	}
	m.track.read = id
}

func (m *codexMapper) expectIdleRead(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.track.idleRead = id
}

// resumeWorkerTurn takes the worker turn as the running one when the stream
// shows no other, so that its items are mapped and an interrupt reaches it
// although its start left the ring.
func (m *codexMapper) resumeWorkerTurn() {
	if m.turnID == "" && m.track.turn != "" && !m.track.ended && !m.track.otherStarted {
		m.turnID = m.track.turn
	}
}

func codexTurnOver(status string) bool {
	return status == "completed" || status == "interrupted" || status == "failed"
}

// recoverWorkerTurn maps the expected answer. It always yields one codexRead.
// For a finished turn that turn's end follows, carrying the same read.
func (m *codexMapper) recoverWorkerTurn(id string, raw json.RawMessage, now int64) []Event {
	read := &codexTurnRead{id: id}
	var r struct {
		Thread *codexThread `json:"thread"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Thread == nil {
		read.reason = codexReadMalformed
		return []Event{{codexRead: read}}
	}
	thread := *r.Thread
	turn, current := m.checkWorkerRead(thread, read)
	if read.reason != "" {
		return []Event{{codexRead: read}}
	}
	if thread.Model != nil && strings.TrimSpace(*thread.Model) != "" {
		m.model = strings.TrimSpace(*thread.Model)
	}
	out := []Event{{codexRead: read}, {HarnessState: codexHarnessState(thread.Status)}}
	if read.running {
		if !read.stale && current != "" && (m.turnID == "" || m.turnID == m.track.turn) {
			m.turnID = current
		}
		return out
	}
	m.track.settled = map[string]bool{}
	for _, later := range thread.Turns[turn:] {
		m.track.settled[later.ID] = true
	}
	read.interrupted, read.items = thread.Turns[turn].Status == "interrupted", thread.Turns[turn].Items
	out = append(out, m.endTurn(thread.Turns[turn], now)...)
	out[len(out)-1].codexRead = read
	return out
}

// checkWorkerRead fills in what the history shows. It returns the worker
// turn's index and the id of the turn that runs, if the history names one.
func (m *codexMapper) checkWorkerRead(thread codexThread, read *codexTurnRead) (turn int, current string) {
	fail := func(reason string) (int, string) {
		read.reason = reason
		return -1, ""
	}
	active := thread.Status.Type == "active"
	switch {
	case thread.ID != "" && thread.ID != m.sessionID:
		return fail(codexReadContradictory)
	case !active && thread.Status.Type != "idle":
		return fail(codexReadMalformed)
	case len(thread.Turns) == 0:
		return fail(codexReadEmpty)
	}
	turn, open := -1, -1
	ids := make(map[string]bool, len(thread.Turns))
	for i, t := range thread.Turns {
		if t.ID == "" {
			return fail(codexReadMalformed)
		}
		if ids[t.ID] {
			return fail(codexReadContradictory)
		}
		ids[t.ID] = true
		switch t.Status {
		case "inProgress":
			if open >= 0 || i != len(thread.Turns)-1 || t.Error != nil {
				return fail(codexReadContradictory)
			}
			open = i
		case "completed":
			if t.Error != nil {
				return fail(codexReadContradictory)
			}
		case "failed", "interrupted":
		default:
			return fail(codexReadContradictory)
		}
		if t.ID != m.track.turn {
			continue
		}
		if turn >= 0 {
			return fail(codexReadContradictory)
		}
		turn = i
	}
	if turn < 0 {
		return fail(codexReadMissing)
	}
	if own := thread.Turns[turn].Status; !codexTurnOver(own) && (own != "inProgress" || turn != len(thread.Turns)-1) {
		return fail(codexReadContradictory)
	}
	// Validate an ended task before waiting on another turn: an active thread
	// does not make an unusable task history safe to settle later.
	if own := thread.Turns[turn]; codexTurnOver(own.Status) {
		if reason := codexWorkerHistoryReason(own); reason != "" {
			return fail(reason)
		}
	}
	if active {
		read.running = true
		if open < 0 {
			// Either the status lags behind the last end, or a turn that the
			// history does not show yet has started.
			read.stale = m.turnID == "" || m.turnID == m.track.turn
			return turn, ""
		}
		current = thread.Turns[open].ID
		read.stale = current == m.endedTurn || current == m.track.turn && m.track.ended
		return turn, current
	}
	if open >= 0 {
		return fail(codexReadContradictory)
	}
	if m.turnID != "" && !slices.ContainsFunc(thread.Turns, func(t codexTurn) bool { return t.ID == m.turnID }) {
		// That turn started after the answer was made. Its end follows.
		read.running = true
		return turn, ""
	}
	return turn, ""
}

// codexWorkerHistoryReason checks only what settlement and steer matching
// consume. Unknown tool items remain forward-compatible; unreadable user
// content cannot prove that a pending steer was absent.
func codexWorkerHistoryReason(turn codexTurn) string {
	if turn.ItemsView != "" && turn.ItemsView != "full" {
		return codexReadIncomplete
	}
	ids := make(map[string]bool)
	prompt, final := false, false
	for _, item := range turn.Items {
		if item.Type == "" {
			return codexReadMalformed
		}
		if item.Type != "userMessage" && item.Type != "agentMessage" {
			continue
		}
		if item.ID == "" {
			return codexReadMalformed
		}
		if ids[item.ID] {
			return codexReadContradictory
		}
		ids[item.ID] = true
		if item.Type == "agentMessage" {
			final = final || strings.TrimSpace(item.Text) != ""
			continue
		}
		if len(item.Content) == 0 {
			return codexReadMalformed
		}
		for _, part := range item.Content {
			if part.Type != "text" || part.Text == "" {
				return codexReadMalformed
			}
		}
		prompt = true
	}
	// Failed/interrupted turns need no final message to report their outcome.
	if turn.Status == "completed" && (!prompt || !final) {
		return codexReadIncomplete
	}
	return ""
}

func (p *codexProcess) readTurn(turn string) (string, func() error) {
	id := p.requestID("recover")
	p.m.expectTurnRead(id, turn)
	return id, func() error {
		_, err := p.readThread(id)
		return err
	}
}

// codexRecovering reports an open worker turn that only its saved history can
// settle. A frozen cut keeps its own restore path.
func (c *conv) codexRecovering() bool {
	return c.codexWorker() && c.rec.TurnOpen && c.wrapHold && !c.frozenCut()
}

// readCodexTurn asks for the open turn's history. The answer arrives as events
// (handleCodexRead, then settlesCodexTurn).
func (c *conv) readCodexTurn() {
	rec := c.record()
	turn := rec.codexWorkerTurnID()
	p, ok := c.proc.(codexTurnReader)
	if !ok || turn == "" {
		c.failCodexTurn(codexReadUnavailable)
		return
	}
	id, ask := p.readTurn(turn)
	proc, stale := c.proc, c.codexRead.stale
	c.codexRead = codexReadState{id: id, stale: stale}
	go func() {
		if stale > 0 {
			time.Sleep(codexStaleReadDelay)
		}
		if ask() == nil {
			return
		}
		c.do(func() {
			if c.proc == proc && c.codexRead.id == id && c.codexRecovering() {
				c.failCodexTurn(codexReadUnavailable)
			}
		})
	}()
}

// handleCodexRead acts on the answer to the read in flight. A finished turn's
// end follows it on the stream and settles the result.
func (c *conv) handleCodexRead(read *codexTurnRead) {
	if !c.codexRecovering() || read.id != c.codexRead.id {
		return
	}
	ended, stale := c.codexRead.ended, c.codexRead.stale
	c.codexRead = codexReadState{}
	pc := c.rec.PendingCompaction
	switch {
	case read.reason != "":
		c.failCodexTurn(read.reason)
	case read.running && ended:
		// The end crossed this answer.
		c.readCodexTurn()
	case read.running && read.stale:
		if stale++; stale >= maxStaleCodexReads {
			c.failCodexTurn(codexReadContradictory)
			return
		}
		c.codexRead.stale = stale
		c.readCodexTurn()
	case read.running:
		fmt.Fprintf(c.r.opts.Log, "agent %s: Codex reports a turn running; the worker's result is read after its end\n", c.rec.ReplyID)
	case c.compactCommand || c.compactInternalTurn,
		read.interrupted && !c.interruptAsked && pc != nil && pc.Resume:
		// This end is the daemon's own cut, which is not the task's result.
		c.failCodexTurn(codexReadCut)
	default:
		if err := c.reconcileCodexWorkerSteers(read.items); err != nil {
			c.failCodexTurn(err.Error())
			return
		}
		c.codexRead.accepted = read
	}
}

// settlesCodexTurn reports whether a turn end may settle the conversation.
// While the open turn waits for its history, a live end carries only part of
// it and may belong to another turn, so it only prompts the next read.
func (c *conv) settlesCodexTurn(ev Event) bool {
	recovering, accepted := c.codexRecovering(), c.codexRead.accepted
	switch {
	case ev.codexRead != nil:
		if !recovering || ev.codexRead != accepted {
			return false
		}
		c.codexRead = codexReadState{}
		c.clearReplayTurn()
		c.reply = ""
		for _, item := range accepted.items {
			if item.Type == "agentMessage" {
				c.accumulateFinalReply(item.Text)
			}
		}
		return true
	case !recovering:
		return true
	case c.codexRead.id != "":
		c.codexRead.ended = true
	case accepted == nil:
		c.readCodexTurn()
	}
	return false
}

// failCodexTurn ends a turn that its history cannot settle. The reply collected
// so far may be partial or another turn's, so the report does not carry it.
func (c *conv) failCodexTurn(reason string) {
	c.failCodexTurnOn(c.proc, c.rec.HolderID, reason)
}

// failCodexTurnOn retains the original transport evidence across exit cleanup.
func (c *conv) failCodexTurnOn(proc any, holder, reason string) {
	c.codexRead = codexReadState{failing: true}
	c.wrapHold, c.interruptAsked, c.reply = false, false, ""
	c.failCodexWorkerRecoveryOn(proc, holder, reason)
	c.codexRead = codexReadState{}
	if !c.closedMirror.Load() && !c.quitting && c.hasPendingKick() {
		// Input known to be untaken, and what waited behind the turn.
		c.signalInbox()
	}
}

// failEndedCodexTurn fails the open turn instead of requeueing its steers when
// the process ends while records of that turn may be missing. A replay cut
// short may still have held the message that a pending steer waits for.
func (c *conv) failEndedCodexTurn() bool {
	return c.failEndedCodexTurnOn(c.proc, c.rec.HolderID)
}

func (c *conv) failEndedCodexTurnOn(proc any, holder string) bool {
	if !c.endedCodexTurnUnconfirmed() {
		return false
	}
	c.failCodexTurnOn(proc, holder, codexReadExited)
	return true
}

func (c *conv) endedCodexTurnUnconfirmed() bool {
	if c.codexRead.failing || c.closedMirror.Load() || c.quitting || !c.codexWorker() || !c.rec.TurnOpen || c.frozenCut() {
		return false
	}
	cutShort := c.replaying && len(c.steered) != 0 && (c.turn || !c.replayBoundary)
	if !c.wrapHold && !cutShort && !(c.replaying && c.holdsCodexSteers()) {
		return false
	}
	return true
}

// failGoneCodexTurn is failEndedCodexTurn for a holder that no longer exists:
// nothing can show whether the turn took its pending steers.
func (c *conv) failGoneCodexTurn(proc any, holder string) bool {
	if c.closedMirror.Load() || c.quitting || !c.codexWorker() || !c.rec.TurnOpen || c.frozenCut() || len(c.steered) == 0 {
		return false
	}
	c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
	c.failCodexTurnOn(proc, holder, codexReadExited)
	return true
}
