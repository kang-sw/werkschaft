package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const (
	wsToolLossStageHeld       = "held"
	wsToolLossStageAttempted  = "attempted"
	wsToolLossStageContinuing = "continuing"
	wsToolLossStageDeliver    = "deliver"
)

// The visible live entry of the automatic continuation: who sent it and why.
const (
	wsToolLossWakeSource  = "ws daemon"
	wsToolLossWakeCaption = "Automatic continuation after ws MCP tools were lost during reload"
)

const (
	wsToolLossWarningHeader = "[ws daemon warning]"

	wsToolLossFallbackWarning = wsToolLossWarningHeader +
		" This turn ended without working ws MCP tools, so the assignment may be unfinished. " +
		"Message the child to continue and verify its work."
)

// WSToolLossTurn identifies a turn across daemon restarts using its holder
// boundary and non-zeroed turn start timestamp (Record.TurnStartSeq and
// Record.LastTurnStartedAt).
type WSToolLossTurn struct {
	HolderID  string `json:"holder_id,omitempty"`
	StartSeq  uint64 `json:"start_seq,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"`
}

// WSToolLossMail preserves the pre-close parent mail admission key, target,
// body, and send mark for a held worker turn.
type WSToolLossMail struct {
	Key    string `json:"key"`
	Body   string `json:"body"`
	Target string `json:"target"`
	Mark   uint64 `json:"mark"`
}

// WSToolLossRecovery is the additive optional Record member (T0) tracking
// one ws-tool-loss recovery outage for a conversation. Record copies share
// this pointer, so always replace it with a clone instead of mutating in place.
type WSToolLossRecovery struct {
	BootID           string          `json:"boot_id"`
	Turn             WSToolLossTurn  `json:"turn"`
	ContinuationTurn *WSToolLossTurn `json:"continuation_turn,omitempty"`
	Stage            string          `json:"stage"`
	AttemptHolderID  string          `json:"attempt_holder_id,omitempty"`
	AttemptAfterSeq  uint64          `json:"attempt_after_seq,omitempty"`
	AttemptStartedAt int64           `json:"attempt_started_at,omitempty"`
	Mail             *WSToolLossMail `json:"mail,omitempty"`
}

func cloneWSToolLoss(in *WSToolLossRecovery) *WSToolLossRecovery {
	if in == nil {
		return nil
	}
	out := *in
	if in.ContinuationTurn != nil {
		ct := *in.ContinuationTurn
		out.ContinuationTurn = &ct
	}
	if in.Mail != nil {
		m := *in.Mail
		out.Mail = &m
	}
	return &out
}

// wsToolLossHolds reports whether wl is actively holding an interrupted turn
// awaiting restart, continuation launch, or fallback delivery. Once a
// continuation turn is running (wsToolLossStageContinuing), the continuation
// itself owns liveness and must not make its own settlement look interim.
func wsToolLossHolds(wl *WSToolLossRecovery) bool {
	return wl != nil && wl.Stage != wsToolLossStageContinuing
}

func wsToolLossTurnIdentity(rec Record) WSToolLossTurn {
	return WSToolLossTurn{
		HolderID:  rec.TurnStartHolderID,
		StartSeq:  rec.TurnStartSeq,
		StartedAt: rec.LastTurnStartedAt,
	}
}

func wsToolLossTurnsMatch(a, b WSToolLossTurn) bool {
	if a.StartSeq != b.StartSeq || a.StartedAt != b.StartedAt {
		return false
	}
	if a.HolderID != "" && b.HolderID != "" && a.HolderID != b.HolderID {
		return false
	}
	return true
}

// wsToolLossStale reports whether an older daemon ran a newer turn after wl
// was persisted: the record's latest turn matches neither the interrupted turn
// nor the recorded continuation. Entries already in wsToolLossStageDeliver are
// never stale because a real-input turn advances the record's turn identity
// while scheduling fallback delivery of the held mail.
func wsToolLossStale(rec Record, wl *WSToolLossRecovery) bool {
	if wl == nil || wl.Stage == wsToolLossStageDeliver {
		return false
	}
	cur := wsToolLossTurnIdentity(rec)
	if wsToolLossTurnsMatch(cur, wl.Turn) {
		return false
	}
	if wl.ContinuationTurn != nil && wsToolLossTurnsMatch(cur, *wl.ContinuationTurn) {
		return false
	}
	return true
}

func formatWSToolLossFallback(body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return "(no final message)\n\n" + wsToolLossFallbackWarning
	}
	return strings.TrimRight(body, "\n") + "\n\n" + wsToolLossFallbackWarning
}

func formatWSToolLossContinuationFallback(contBody, heldBody, detail string) string {
	var parts []string
	if trimmed := strings.TrimSpace(contBody); trimmed != "" {
		parts = append(parts, strings.TrimRight(contBody, "\n"))
	}
	warn := wsToolLossFallbackWarning
	if d := strings.TrimSpace(detail); d != "" {
		warn += " (" + d + ")"
	}
	parts = append(parts, warn)
	if quoted := quoteWSToolLossBody(heldBody); quoted != "" {
		parts = append(parts, "Previous held message:\n"+quoted)
	}
	return strings.Join(parts, "\n\n")
}

func quoteWSToolLossBody(body string) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + line
		}
	}
	return strings.Join(lines, "\n")
}

// wsToolLossContinuePrompt is framed as a system reminder, so neither the
// model nor the audit reads it as user text.
func wsToolLossContinuePrompt(isWorker bool) string {
	text := "Your ws MCP tools dropped during a daemon reload and have been reconnected. " +
		"Verify your state and finish any incomplete work."
	if isWorker {
		text += " Your previous final message was not delivered, so your next final message must be the complete report."
	}
	return "<system-reminder>\n[ws daemon] " + text + "\n</system-reminder>"
}

// wsToolLossState is the conversation's in-memory side of a recovery.
// Loop-owned; only Record.WSToolLoss survives the daemon.
type wsToolLossState struct {
	// flag: the running turn lost its ws tools and no later ws call worked.
	// rejoined: that turn already ran when this daemon attached, so any
	// failed ws result of it counts as loss.
	flag, rejoined bool
	// qualified is wsToolLossQualifies for the turn being settled.
	qualified bool
	// attachSeq is Record.HolderSeq at attach: a lead turn that ended at or
	// before it was already settled by an earlier daemon.
	attachSeq uint64
	// needsRestartHolder and holdProcGen name the process that lost its
	// tools, by holder and, for a process without one, by generation.
	needsRestartHolder string
	holdProcGen        uint64
	// staged is the entry change the next child checkpoint writes. It
	// survives a failed checkpoint, whose retry no longer has the reply.
	staged *wsToolLossSettlement
	end    wsToolLossReplayEnd
	// deliverFailed stops a running turn's events from each retrying a
	// failed held-mail delivery; the heartbeat clears it.
	deliverFailed bool
}

// wsToolLossReplayEnd is a lead's last turn end seen during a replay.
type wsToolLossReplayEnd struct {
	seen, flag, internal bool
	seq                  uint64
	err, reason          string
}

// wsToolLossSettlement is what one child settlement does to the entry.
type wsToolLossSettlement struct {
	entry *WSToolLossRecovery // nil clears it
	hold  bool
}

func (c *conv) wsToolLossEnabled() bool {
	return c.r != nil && c.r.lifecycle(c.rec.Backend).WSToolLossRecovery
}

// taskReplayFloor is the holder sequence up to which replayed events belong
// to an earlier turn than the worker's current one. A boundary of another
// holder counts nothing here, and a marked attempt's own events begin after
// the mark, before its turn was recorded.
func (c *conv) taskReplayFloor() uint64 {
	if wl := c.rec.WSToolLoss; wl != nil && wl.Stage == wsToolLossStageAttempted && wl.AttemptHolderID != "" && wl.AttemptHolderID == c.rec.HolderID {
		return wl.AttemptAfterSeq
	}
	if c.rec.TurnStartHolderID != "" && c.rec.TurnStartHolderID != c.rec.HolderID {
		return 0
	}
	return c.rec.TurnStartSeq
}

// noteWSToolLoss takes one event's evidence, replayed or live. beforeTask
// events belong to an earlier turn. It runs before handle applies ev.
func (c *conv) noteWSToolLoss(ev Event, beforeTask bool) {
	if beforeTask || !c.wsToolLossEnabled() {
		return
	}
	s := &c.wsToolLoss
	replayed := ev.Replay || c.replaying
	if replayed {
		c.promoteReplayedContinuation(ev)
	}
	switch {
	case ev.TurnStart:
		// A harness may repeat a start inside a turn: only the first one
		// begins new evidence.
		if replayed && c.rec.Lead && !c.turn {
			s.flag = false
		}
	case ev.TurnEnd:
		if replayed && c.rec.Lead {
			s.end = wsToolLossReplayEnd{
				seen: true, seq: ev.Seq, flag: s.flag, err: ev.TurnError, reason: ev.TurnReason,
				internal: c.isInternalTurn(),
			}
			s.flag = false
		}
	case ev.MCPToolsAvailable == ReservedMCPServer:
		s.flag = false
	case ev.MCPCheck:
		if ev.MCPToolsMissing == ReservedMCPServer || ev.MCPRefresh == ReservedMCPServer ||
			ev.MCPFailedServer == ReservedMCPServer && (replayed || s.rejoined) {
			s.flag = true
		}
	}
}

// promoteReplayedContinuation records the continuation an earlier daemon sent
// but did not record: a turn that began after the marked attempt. It opens
// the worker's turn before the event is applied, so the ordinary replay
// settles it.
func (c *conv) promoteReplayedContinuation(ev Event) {
	wl := c.rec.WSToolLoss
	if wl == nil || wl.Stage != wsToolLossStageAttempted || wl.AttemptHolderID == "" || wl.AttemptHolderID != c.rec.HolderID || ev.Seq <= wl.AttemptAfterSeq ||
		!ev.TurnStart && !ev.TurnEnd && (ev.Live == nil || ev.Live.Kind != wslive.KindReply) {
		return
	}
	_ = c.update(func(rec *Record) { c.recordWSToolLossContinuation(rec, wl.AttemptAfterSeq, wl.AttemptStartedAt) })
	if c.rec.Lead {
		return
	}
	c.raiseWSToolLossMark(wl)
	if !c.turn {
		c.setStatus(func() { c.turn = true })
		c.live.applyQuiet(wslive.Event{Kind: wslive.KindTurnStart})
	}
}

func (c *conv) raiseWSToolLossMark(wl *WSToolLossRecovery) {
	if wl.Mail != nil {
		c.turnMark = max(c.turnMark, wl.Mail.Mark)
	}
}

// recordWSToolLossContinuation makes the turn at seq the entry's continuation.
// It runs inside a record update.
func (c *conv) recordWSToolLossContinuation(rec *Record, seq uint64, startedAt int64) {
	wl := cloneWSToolLoss(rec.WSToolLoss)
	if wl == nil {
		return
	}
	if !rec.Lead && rec.Parent != nil {
		c.setPromptBoundary(rec, startedAt, true)
		if wl.Mail != nil {
			rec.TurnMark = max(rec.TurnMark, wl.Mail.Mark)
		}
	} else if startedAt > 0 {
		rec.LastTurnStartedAt = startedAt
	}
	rec.setTurnStartSeq(seq)
	wl.Stage = wsToolLossStageContinuing
	ct := wsToolLossTurnIdentity(*rec)
	wl.ContinuationTurn = &ct
	rec.WSToolLoss = wl
}

// adoptWSToolLossContinuation takes a lead's own post-compaction continuation
// as the outage's one continuation. It runs inside a record update.
func (c *conv) adoptWSToolLossContinuation(rec *Record, replaced bool, startedAt int64) {
	if wl := rec.WSToolLoss; replaced && rec.Lead && wl != nil && (wl.Stage == wsToolLossStageHeld || wl.Stage == wsToolLossStageAttempted) {
		c.recordWSToolLossContinuation(rec, max(c.seq, c.lineOpen), startedAt)
		rec.WSToolLoss.BootID = c.r.instance // fresh clone above
	}
}

// noteWSToolLossTurnStart keeps the entry in step with a turn another input
// started, in the checkpoint that stamps that turn. A held mail moves to
// delivery, since the new turn supersedes the continuation.
func noteWSToolLossTurnStart(rec *Record) {
	wl := cloneWSToolLoss(rec.WSToolLoss)
	if wl == nil {
		return
	}
	switch wl.Stage {
	case wsToolLossStageHeld, wsToolLossStageAttempted:
		if wl.Mail == nil {
			wl = nil
		} else {
			wl.Stage = wsToolLossStageDeliver
		}
	case wsToolLossStageContinuing:
		ct := wsToolLossTurnIdentity(*rec)
		wl.ContinuationTurn = &ct
	}
	rec.WSToolLoss = wl
}

// noteWSToolLossInternalTurnStart keeps a pending entry matched to a record
// whose turn identity moved for a daemon-internal turn (such as native
// compaction), without superseding a held/attempted recovery or overwriting
// wl.Turn (which wsToolLossReplaced uses to detect process replacement).
func noteWSToolLossInternalTurnStart(rec *Record) {
	wl := cloneWSToolLoss(rec.WSToolLoss)
	if wl == nil {
		return
	}
	switch wl.Stage {
	case wsToolLossStageHeld, wsToolLossStageAttempted, wsToolLossStageContinuing:
		ct := wsToolLossTurnIdentity(*rec)
		wl.ContinuationTurn = &ct
	}
	rec.WSToolLoss = wl
}

// deliverSupersededWSToolLoss sends a mail noteWSToolLossTurnStart released,
// before the new turn can settle.
func (c *conv) deliverSupersededWSToolLoss() {
	if wl := c.rec.WSToolLoss; wl != nil && wl.Stage == wsToolLossStageDeliver {
		c.deliverHeldWSToolLossMail()
	}
}

// isInternalTurn reports a turn the daemon runs for its own upkeep.
func (c *conv) isInternalTurn() bool {
	return c.compactInternalTurn || c.turnAlarmCheckOnly || c.compactCommand || c.compacting
}

// cancelPendingWSToolLoss drops a continuation an interrupt arrived before,
// and reports whether one was pending. A worker's held report still goes out.
func (c *conv) cancelPendingWSToolLoss() bool {
	wl := c.rec.WSToolLoss
	if wl == nil || wl.Stage != wsToolLossStageHeld && wl.Stage != wsToolLossStageAttempted {
		return false
	}
	if wl.Mail != nil {
		c.fallbackWSToolLoss("interrupted before the automatic continuation after lost ws MCP tools")
		return true
	}
	// Not a failure: the interrupt was asked for.
	fmt.Fprintf(c.r.opts.Log, "agent %s: cancelled pending recovery after lost ws MCP tools on interrupt\n", c.rec.ReplyID)
	_ = c.update(func(rec *Record) { rec.WSToolLoss = nil })
	return true
}

// wsToolLossContinuationSettled reports a continuing entry whose turn an
// older daemon settled: it stamped the turn and kept the entry it did not
// know.
func (c *conv) wsToolLossContinuationSettled(wl *WSToolLossRecovery) bool {
	return wl != nil && wl.Stage == wsToolLossStageContinuing && wl.Mail != nil &&
		c.rec.LastTurn != nil && c.rec.LastTurn.Mark >= wl.Mail.Mark
}

func (c *conv) clearSettledWSToolLoss() {
	fmt.Fprintf(c.r.opts.Log, "agent %s: clear lost ws tools recovery: continuation already settled\n", c.rec.ReplyID)
	_ = c.update(func(rec *Record) { rec.WSToolLoss = nil })
}

// resetWSToolLossTurn starts a fresh turn's evidence.
func (c *conv) resetWSToolLossTurn() { c.wsToolLoss.flag, c.wsToolLoss.rejoined = false, false }

// rejoinTurn is beginTurn for a turn that already ran when this daemon
// attached: its replayed evidence stays.
func (c *conv) rejoinTurn(quiet bool) {
	flag := c.wsToolLoss.flag
	c.beginTurn(quiet)
	c.wsToolLoss.flag, c.wsToolLoss.rejoined = flag, true
}

// wsToolLossQualifies reports whether a turn that ended with the raw error
// and reason may be held. The reason is read before classification: an
// interrupted lead turn also classifies as done.
func (c *conv) wsToolLossQualifies(rawErr, rawReason string, internal bool) bool {
	if !c.wsToolLossEnabled() || internal || rawErr != "" || rawReason == wslive.TurnAborted ||
		c.silent != nil || c.owned != nil || c.recoveringBoardSidecar {
		return false
	}
	rec := c.record()
	return !rec.isBoardSidecar() && (rec.Lead || rec.Parent != nil)
}

// markWSToolLossBroken asks for the restart even after an in-stream reconnect
// reported success, which does not prove the tool table. The restart stays
// bounded by mcpToolRestarted.
func (c *conv) markWSToolLossBroken() {
	if c.mcpToolBroken == nil {
		c.mcpToolBroken = map[string]bool{}
	}
	c.mcpToolBroken[ReservedMCPServer] = true
	if !slices.Contains(c.mcpBroken, ReservedMCPServer) {
		c.setStatus(func() {
			c.mcpBroken = append(slices.Clone(c.mcpBroken), ReservedMCPServer)
			slices.Sort(c.mcpBroken)
		})
		c.syncHost(false)
	}
	c.wsToolLoss.needsRestartHolder = c.rec.HolderID
}

func (c *conv) wsToolLossHeld() {
	c.wsToolLoss.holdProcGen = c.procGen
	c.markWSToolLossBroken()
}

// wsToolLossReplaced reports whether a process other than the one that lost
// its tools runs now.
func (c *conv) wsToolLossReplaced(wl *WSToolLossRecovery) bool {
	if c.proc == nil {
		return false
	}
	if c.rec.HolderID != "" && wl.Turn.HolderID != "" {
		return c.rec.HolderID != wl.Turn.HolderID && c.rec.HolderID != c.wsToolLoss.needsRestartHolder
	}
	return c.procGen != c.wsToolLoss.holdProcGen
}

// stageWSToolLossSettlement decides what the settlement of rec's open child
// turn does to the entry: hold it, end the continuation, or nothing. body
// replaces the mail's text when not empty. The caller applies hold as an
// interim settlement.
func (c *conv) stageWSToolLossSettlement(rec Record, res *TurnResult, key string, mayHold bool) (hold bool, body string) {
	s, wl := &c.wsToolLoss, rec.WSToolLoss
	lost := s.flag && res.Status == TurnDone
	continuing := wl != nil && wl.Stage == wsToolLossStageContinuing
	if lost && s.qualified && mayHold && (!continuing || wl.BootID != c.r.instance) {
		text := childMailBody(*res) + c.r.worktreeNudge(rec)
		if continuing && wl.Mail != nil && strings.TrimSpace(res.Message) == "" {
			text = wl.Mail.Body
		}
		s.staged = &wsToolLossSettlement{hold: true, entry: &WSToolLossRecovery{
			BootID: c.r.instance, Turn: wsToolLossTurnIdentity(rec), Stage: wsToolLossStageHeld,
			Mail: &WSToolLossMail{Key: key, Body: text, Target: rec.Parent.ReplyID, Mark: res.mark},
		}}
		return true, ""
	}
	if !continuing {
		return false, ""
	}
	s.staged = &wsToolLossSettlement{}
	held := ""
	if wl.Mail != nil {
		held = wl.Mail.Body
	}
	empty := strings.TrimSpace(res.Message) == ""
	switch {
	case res.Status != TurnDone:
		return false, formatWSToolLossContinuationFallback(childMailBody(*res), held, "the automatic continuation did not complete")
	case lost:
		body = formatWSToolLossContinuationFallback(res.Message, held, "the automatic continuation lost the tools again")
		res.Message = body
	case empty && strings.TrimSpace(held) != "":
		// The held body already carries what the mail text would add.
		body = held
		res.Message = body
	}
	return false, body
}

// applyWSToolLossSettlement writes the staged change into the checkpoint's
// record copy.
func (c *conv) applyWSToolLossSettlement(rec *Record) {
	if s := c.wsToolLoss.staged; s != nil {
		rec.WSToolLoss = cloneWSToolLoss(s.entry)
	}
}

// wsToolLossSettled follows a committed child checkpoint.
func (c *conv) wsToolLossSettled() {
	s := c.wsToolLoss.staged
	c.wsToolLoss.staged = nil
	c.wsToolLoss.qualified = false
	c.resetWSToolLossTurn()
	if s != nil && s.hold {
		c.wsToolLossHeld()
		c.refreshHolding()
	}
}

// settleLeadWSToolLoss is the lead's hold or the end of its continuation. An
// ordinary lead settlement writes no record, so this writes its own.
func (c *conv) settleLeadWSToolLoss(lost, qualifies, clean bool) {
	if !c.rec.Lead || c.rec.Parent != nil || !c.wsToolLossEnabled() {
		return
	}
	wl := c.rec.WSToolLoss
	continuing := wl != nil && wl.Stage == wsToolLossStageContinuing
	if lost && qualifies && (!continuing || wl.BootID != c.r.instance) {
		err := c.update(func(rec *Record) {
			rec.WSToolLoss = &WSToolLossRecovery{BootID: c.r.instance, Turn: wsToolLossTurnIdentity(*rec), Stage: wsToolLossStageHeld}
		})
		if err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: save lost ws tools recovery: %v\n", c.rec.ReplyID, err)
		}
		c.wsToolLossHeld()
	} else if continuing {
		reason := ""
		if lost {
			reason = "the automatic continuation lost the ws MCP tools again"
		} else if !clean {
			reason = "the automatic continuation after lost ws MCP tools did not complete"
		}
		c.clearLeadWSToolLoss(reason)
	}
	c.resetWSToolLossTurn()
}

func (c *conv) clearLeadWSToolLoss(reason string) {
	if reason != "" {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s\n", c.rec.ReplyID, reason)
		if c.lastError() == "" {
			c.setStatus(func() { c.lastErr = reason })
		}
	}
	_ = c.update(func(rec *Record) { rec.WSToolLoss = nil })
}

// settleReplayedLeadWSToolLoss settles a lead turn that ended while no daemon
// ran. One that ended by the attach cursor was settled already.
func (c *conv) settleReplayedLeadWSToolLoss() {
	end := c.wsToolLoss.end
	c.wsToolLoss.end = wsToolLossReplayEnd{}
	if !c.rec.Lead || c.turn || !end.seen || end.seq <= c.wsToolLoss.attachSeq || end.internal {
		return
	}
	qualifies := c.wsToolLossQualifies(end.err, end.reason, false)
	c.settleLeadWSToolLoss(end.flag, qualifies, end.err == "" && end.reason != wslive.TurnAborted)
}

// dropStaleWSToolLoss forgets an entry an older daemon ran a newer turn past.
// This daemon updates the entry in every turn's own checkpoint, so only one
// from another boot can be stale.
func (c *conv) dropStaleWSToolLoss() {
	rec := c.record()
	wl := rec.WSToolLoss
	if wl == nil || wl.BootID == c.r.instance || !wsToolLossStale(rec, wl) {
		return
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: drop a stale lost ws tools recovery: a newer turn ran since\n", rec.ReplyID)
	_ = c.update(func(rec *Record) { rec.WSToolLoss = nil })
}

// rejoinWSToolLoss restores an earlier daemon's entry once the replay ended.
// The broken-server lists are memory only, so the restart is asked for again
// unless the process was replaced already.
func (c *conv) rejoinWSToolLoss() {
	if c.turn {
		c.wsToolLoss.rejoined = true
	}
	c.dropStaleWSToolLoss()
	wl := c.rec.WSToolLoss
	if !c.turn && c.wsToolLossContinuationSettled(wl) {
		c.clearSettledWSToolLoss()
		return
	}
	if wl == nil || c.proc == nil {
		return
	}
	switch wl.Stage {
	case wsToolLossStageDeliver:
		c.deliverHeldWSToolLossMail()
	case wsToolLossStageHeld, wsToolLossStageAttempted:
		if wl.Turn.HolderID == "" || wl.Turn.HolderID == c.rec.HolderID {
			c.wsToolLossHeld()
		} else {
			c.wsToolLoss.needsRestartHolder = ""
		}
	}
}

// hasPendingRealInput reports input that starts a turn of its own.
func (c *conv) hasPendingRealInput() bool {
	rec := c.record()
	if len(rec.Queued) > 0 || len(rec.Mail) > 0 || len(rec.Reports) > 0 && !c.reportsParked() || c.mailDebounce.armed.Load() {
		return true
	}
	if held, err := wsinbox.Held(c.inbox); err == nil && len(held) > 0 {
		return true
	}
	if peeker, ok := c.r.opts.Mail.(MailPeeker); ok {
		senders, err := c.peekMail(peeker, rec.Root, rec.WSKey)
		return err == nil && len(senders) > 0
	}
	return false
}

// wsToolLossWaits reports a state that delays the decision without losing it:
// each one ends in another call of the resolver, at the latest the heartbeat's.
func (c *conv) wsToolLossWaits() bool {
	return c.r.stopping.Load() || c.quitting || c.turn || c.replaying || c.pendingSettlement != nil || c.wrapHold ||
		c.workflowModeStagedStamp != nil || c.summaryPending != nil || c.compacting || c.compactCommand ||
		c.compactPending != nil || c.compactResume || c.mcpChecking ||
		c.bgTasks > 0 || c.bgGraceTimer != nil ||
		c.rec.HolderID != "" && c.r.opts.Holders != nil && !c.r.scanDone() ||
		c.treeBarrier.Load() > 0 && c.proc == nil
}

// resolveWSToolLoss decides a held turn at an idle point: restart the process
// that lost its ws tools, continue once on the new one, or deliver the held
// mail. It is the only place that sends the automatic continuation.
func (c *conv) resolveWSToolLoss() {
	if c.rec.WSToolLoss == nil || c.closedMirror.Load() {
		return
	}
	if !c.replaying {
		// A replay may still show that the newer turn is the continuation.
		c.dropStaleWSToolLoss()
	}
	wl := c.rec.WSToolLoss
	if wl == nil || wl.Stage == wsToolLossStageContinuing {
		return
	}
	if wl.Stage == wsToolLossStageDeliver {
		if c.wsToolLoss.deliverFailed && c.turn {
			return
		}
		if !c.r.stopping.Load() {
			c.deliverHeldWSToolLossMail()
		}
		return
	}
	if c.wsToolLossWaits() {
		return
	}
	if !c.wsToolLossReplaced(wl) && c.proc != nil {
		// A check that ended since may have reported the server connected.
		c.markWSToolLossBroken()
		// A restart that cannot run yet waits here, before the inbox is
		// read. Input that starts a turn meanwhile supersedes the entry in
		// that turn's own checkpoint.
		if c.mcpRestartDue() && (!c.idleNow() || c.execNotBound(c.record()) != nil) {
			return
		}
	}
	if c.hasPendingRealInput() {
		c.fallbackWSToolLoss("queued input supersedes the automatic continuation after lost ws MCP tools")
		return
	}
	if !c.wsToolLossReplaced(wl) {
		if c.proc != nil && c.mcpRestartDue() {
			c.restartIfDue()
		}
		wl = c.rec.WSToolLoss
		if wl == nil || !wsToolLossHolds(wl) || c.wsToolLossWaits() {
			return // held input took the new process, or its start is pending
		}
		if !c.wsToolLossReplaced(wl) {
			c.fallbackWSToolLoss("the process that lost its ws MCP tools was not restarted")
			return
		}
	}
	c.continueWSToolLoss()
}

// continueWSToolLoss sends the outage's one continuation. The attempt is
// durable before the send, so a crash after it cannot send a second prompt
// once a replay shows the turn.
func (c *conv) continueWSToolLoss() {
	err := c.update(func(rec *Record) {
		wl := cloneWSToolLoss(rec.WSToolLoss)
		wl.BootID, wl.Stage = c.r.instance, wsToolLossStageAttempted
		wl.AttemptHolderID, wl.AttemptAfterSeq = rec.HolderID, max(c.seq, c.lineOpen)
		wl.AttemptStartedAt = c.r.now().UnixMilli()
		rec.WSToolLoss = wl
	})
	if err != nil {
		c.fallbackWSToolLoss("save the automatic continuation: " + err.Error())
		return
	}
	prompt := wsToolLossContinuePrompt(!c.rec.Lead)
	// After a restart this can be the child's first input, so it carries the
	// owed notice; the displayed entry keeps the prompt alone.
	var denial bool
	if err := c.sendStandalonePrompt(true, func() error {
		var input string
		input, denial = c.continuationDenial(prompt)
		return c.sendNativePrompt(input)
	}); err != nil {
		c.fallbackWSToolLoss("continuation send failed: " + err.Error())
		return
	}
	c.restartDenialCarried(denial)
	if c.rec.WSToolLoss == nil {
		return
	}
	startedAt := c.r.now().UnixMilli()
	// A failed write stays dirty: the prompt was accepted either way.
	_ = c.update(func(rec *Record) { c.recordWSToolLossContinuation(rec, max(c.seq, c.lineOpen), startedAt) })
	c.raiseWSToolLossMark(c.rec.WSToolLoss)
	fmt.Fprintf(c.r.opts.Log, "agent %s: continued once after its ws MCP tools were lost\n", c.rec.ReplyID)
	c.resetWSToolLossTurn()
	// The daemon sent this turn's input: show it as its own entry.
	c.apply(*wakeEvent("message", wsToolLossWakeSource, wsToolLossWakeCaption, prompt).Live)
	c.turnDaemonInternal = true
	c.beginTurn(false)
}

// fallbackWSToolLoss gives up on the continuation and delivers what was held.
// The stage is written first: a crash after the mail is admitted must not
// start a continuation, which would mail a second result.
func (c *conv) fallbackWSToolLoss(reason string) {
	if c.rec.WSToolLoss == nil {
		return
	}
	if c.rec.WSToolLoss.Mail == nil {
		c.clearLeadWSToolLoss(reason)
		return
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: deliver the held turn report: %s\n", c.rec.ReplyID, reason)
	_ = c.update(func(rec *Record) {
		wl := cloneWSToolLoss(rec.WSToolLoss)
		wl.Stage = wsToolLossStageDeliver
		rec.WSToolLoss = wl
	})
	c.deliverHeldWSToolLossMail()
}

// deliverHeldWSToolLossMail admits the held mail with the warning, then clears
// the entry, then retires the admission witness. A crash between any two
// steps repeats the admission under the same key, which sends nothing new.
// A transient failure keeps the entry for the next resolver call. It reports
// whether no entry is left.
func (c *conv) deliverHeldWSToolLossMail() bool {
	c.dropStaleWSToolLoss()
	rec := c.record()
	wl := rec.WSToolLoss
	if wl == nil {
		return true
	}
	if wl.Mail == nil || rec.Parent == nil {
		c.clearLeadWSToolLoss("")
		return c.rec.WSToolLoss == nil
	}
	body, mark := formatWSToolLossFallback(wl.Mail.Body), wl.Mail.Mark
	target := *rec.Parent
	if wl.Mail.Target != "" {
		target.ReplyID = wl.Mail.Target
	}
	if c.r.opts.ChildMailStore != nil || c.r.opts.ChildMail != nil {
		if err := c.r.admitTurnMail(rec, target, body, wl.Mail.Key); err != nil && !errors.Is(err, errClosed) {
			fmt.Fprintf(c.r.opts.Log, "agent %s: held turn report: %v\n", rec.ReplyID, err)
			c.wsToolLoss.deliverFailed = true
			return false
		}
	}
	err := c.commitRecordPublishAfterPersist(func(rec *Record) {
		rec.WSToolLoss = nil
		if rec.LastTurn == nil || mark > rec.LastTurn.Mark {
			rec.LastTurn = turnStamp(mark, TurnDone)
		}
	})
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: clear held turn report: %v\n", rec.ReplyID, err)
		c.wsToolLoss.deliverFailed = true
		return false
	}
	c.wsToolLoss.deliverFailed = false
	c.r.finalizeChildMail(wl.Mail.Key)
	if !c.rec.TurnOpen {
		c.mu.Lock()
		publish := mark >= c.settled.mark
		if publish {
			c.publishTurn(TurnResult{ID: rec.ReplyID, Status: TurnDone, Message: body, mark: mark}, false)
			c.syncStateLocked()
		}
		c.mu.Unlock()
		if publish {
			c.signalSettled()
		}
		if rec.CloseAfterReport && !c.turn {
			c.closeAfterReportLater()
		}
	}
	c.refreshHolding()
	c.watched()
	return true
}

// expireWSToolLossContinuation ends a continuation entry that nothing will
// settle any more: its turn is over and no work is left to start another.
func (c *conv) expireWSToolLossContinuation() {
	wl := c.rec.WSToolLoss
	if c.wsToolLossContinuationSettled(wl) && !c.turn {
		c.clearSettledWSToolLoss()
		return
	}
	if wl == nil || wl.Stage != wsToolLossStageContinuing || c.rec.TurnOpen || c.wsToolLossWaits() {
		return
	}
	if c.refreshHolding() {
		c.watched()
	}
	if c.holding || c.hasPendingRealInput() {
		return
	}
	c.fallbackWSToolLoss("the automatic continuation after lost ws MCP tools ended without a result")
}
