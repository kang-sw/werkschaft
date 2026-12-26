package wsagent

import (
	"fmt"
	"time"
)

// supersededHolderHost is optionally implemented by the session holder host
// (holderhub.Hub). HolderSuperseded reports whether holder id sits on a
// superseded Core generation (drain-only, or a binary hash other than the
// expected one) that a conversation should leave at its next safe turn
// boundary. It is an O(1) in-memory lookup and never performs file I/O after
// the first identity resolution. A host without it leaves the superseded-Core
// recycle inert; unknown ids report false.
type supersededHolderHost interface {
	HolderSuperseded(id string) bool
}

// The superseded-Core recycle stops a conversation's own process at a safe
// turn boundary when its holder runs under a superseded Core, so the next
// wake starts fresh (LaunchShard/LaunchWith) on the expected-hash Core and
// resumes by SessionID. It is separate from the idle timer: idleNow and
// idleAfter stay the current-hash idle policy (a running daemon child keeps
// a lead awake there, and lead idle timeout 0 never stops it), while this
// path ignores direct daemon children, which keep their own holders.
const (
	// supersededTurnGrace follows an active turn's end, so a burst of
	// turns does not thrash stop and resume.
	supersededTurnGrace = 30 * time.Second
	// supersededReplayDelay follows a rejoin's replay for an idle
	// conversation: nothing ran on the superseded holder since the reload.
	supersededReplayDelay time.Duration = 0
	// supersededBackoffMin and supersededBackoffMax bound the re-arm after
	// an evaluation a guard blocked.
	supersededBackoffMin = 30 * time.Second
	supersededBackoffMax = 5 * time.Minute
	// supersededStopLabel names the trigger in the daemon log only. The
	// persisted stop reason stays "idle_timeout" (host_exit_reason), which
	// every daemon version classifies as a wakeable sleeping lead.
	supersededStopLabel = "superseded_core"
)

// supersededRecycle is a conversation's superseded-Core recycle state. Loop
// owned; in memory only.
type supersededRecycle struct {
	// timerC fires the next evaluation (Options.Timer), stop ends it early
	// and due is when it fires.
	timerC <-chan time.Time
	stop   func()
	due    time.Time
	// backoff is the last blocked re-arm delay; 0 before any block.
	backoff time.Duration
	// stoppedFrom is the superseded holder this conversation's process was
	// stopped from (the loop guard, decision 7462). While set, no holder is
	// stopped for supersession again: a wake that lands on a superseded
	// Core again (no expected-hash Core eligible) is not re-stopped. It
	// clears once an evaluation sees the conversation on a holder that is
	// not superseded, so a later supersession of that Core stops it once.
	stoppedFrom string
	// loggedGuard/loggedAt rate-limit the blocked-evaluation line, and
	// loggedLoop the loop-guard line.
	loggedGuard string
	loggedAt    time.Time
	loggedLoop  string
}

// supersededHost is the holder host's optional HolderSuperseded, or nil
// when the host lacks it; the absence is logged once per runner.
func (r *Runner) supersededHost() supersededHolderHost {
	if host, ok := r.opts.Holders.(supersededHolderHost); ok {
		return host
	}
	r.supersededInertOnce.Do(func() {
		fmt.Fprintf(r.opts.Log, "agents: %s recycle inert: holder host does not report superseded holders\n", supersededStopLabel)
	})
	return nil
}

// supersededHolder reports c's current holder and whether it runs under a
// superseded Core. Only a holder-backed process asks the host; seeing a
// holder that is not superseded clears the loop guard. Runs in the loop,
// with no runner or conversation lock held.
func (c *conv) supersededHolder() (string, bool) {
	id := c.rec.HolderID
	if id == "" || c.proc == nil || !isHolderBacked(c.proc) {
		return id, false
	}
	host := c.r.supersededHost()
	if host == nil {
		return id, false
	}
	if !host.HolderSuperseded(id) {
		c.superseded.stoppedFrom, c.superseded.loggedLoop = "", ""
		return id, false
	}
	return id, true
}

// armSupersededRecycle schedules an evaluation d from now for a
// conversation whose holder is superseded, keeping an armed evaluation that
// is due no later. It is an idle-entry hook (turn end, rejoin, background
// grace end, settlement retry, child change): no periodic sweep asks.
func (c *conv) armSupersededRecycle(d time.Duration) {
	if c.turn || c.quitting || c.closedMirror.Load() {
		return
	}
	id, ok := c.supersededHolder()
	if !ok {
		c.disarmSupersededRecycle()
		return
	}
	if c.supersededLoopGuarded(id) {
		return
	}
	due := c.r.opts.Now().Add(d)
	if c.superseded.timerC != nil && !c.superseded.due.After(due) {
		return
	}
	c.startSupersededTimer(d, due)
}

// restartSupersededRecycle is armSupersededRecycle that replaces any armed
// evaluation: an active turn's end restarts the grace.
func (c *conv) restartSupersededRecycle(d time.Duration) {
	c.stopSupersededTimer()
	c.armSupersededRecycle(d)
}

// disarmSupersededRecycle cancels the evaluation and its backoff: a new turn
// starts, or the process ended.
func (c *conv) disarmSupersededRecycle() {
	c.stopSupersededTimer()
	c.superseded.backoff = 0
}

func (c *conv) startSupersededTimer(d time.Duration, due time.Time) {
	c.stopSupersededTimer()
	c.superseded.timerC, c.superseded.stop = c.r.opts.Timer(d)
	c.superseded.due = due
}

func (c *conv) stopSupersededTimer() {
	if c.superseded.stop != nil {
		c.superseded.stop()
	}
	c.superseded.timerC, c.superseded.stop, c.superseded.due = nil, nil, time.Time{}
}

func (c *conv) supersededLoopGuarded(id string) bool {
	from := c.superseded.stoppedFrom
	if from == "" {
		return false
	}
	if c.superseded.loggedLoop != id {
		c.superseded.loggedLoop = id
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s: holder %s is superseded too; already stopped once from %s, not stopping again\n", c.rec.ReplyID, supersededStopLabel, id, from)
	}
	return true
}

// supersededRecycleFired re-evaluates when the recycle timer fires: a
// superseded holder whose conversation is at a safe boundary has its process
// stopped; a blocking guard re-arms with bounded backoff; a holder no longer
// superseded ends the retries.
func (c *conv) supersededRecycleFired() {
	c.superseded.timerC, c.superseded.stop, c.superseded.due = nil, nil, time.Time{}
	id, ok := c.supersededHolder()
	if !ok {
		c.superseded.backoff = 0
		return
	}
	if c.supersededLoopGuarded(id) {
		return
	}
	if guard := c.supersededStopBlocker(); guard != "" {
		next := supersededBackoffMin
		if c.superseded.backoff > 0 {
			next = min(2*c.superseded.backoff, supersededBackoffMax)
		}
		c.superseded.backoff = next
		now := c.r.opts.Now()
		if guard != c.superseded.loggedGuard || c.superseded.loggedAt.IsZero() || now.Sub(c.superseded.loggedAt) >= supersededBackoffMax {
			c.superseded.loggedGuard, c.superseded.loggedAt = guard, now
			fmt.Fprintf(c.r.opts.Log, "agent %s: %s: holder %s stop deferred by %s; retry in %s\n", c.rec.ReplyID, supersededStopLabel, id, guard, next)
		}
		c.startSupersededTimer(next, now.Add(next))
		return
	}
	c.superseded.stoppedFrom = id
	c.superseded.backoff, c.superseded.loggedGuard, c.superseded.loggedAt = 0, "", time.Time{}
	fmt.Fprintf(c.r.opts.Log, "agent %s: %s: stopping process at a turn boundary to leave superseded holder %s\n", c.rec.ReplyID, supersededStopLabel, id)
	// The persisted reason stays idle_timeout (T0): an unknown
	// host_exit_reason would classify the lead stopped, not asleep.
	_ = c.stopProcessLabelled("idle_timeout", supersededStopLabel)
}

// supersededStopBlocker names the first guard that keeps the process of a
// conversation on a superseded holder running, or "" when stopping it now
// is safe: every own-work guard of idleNow except its direct-child loop
// (nonChildIdleGuard), the manual-stop safety (safeStopSelfLocked), no
// queued input, mail, report or steer, no pending compaction, retirement,
// wrap hold, unbound exec cutover or running native subagent, and a
// resumable session. Holding and live exec read holder-scoped views
// (decision 9200): running daemon children do not block, for a lead or a
// non-lead (they keep their own holders, and their report mail kicks the
// fresh start), nor does exec on a current-hash Core or in-daemon web
// research. Only an exec job of this conversation on a superseded,
// unknown or not yet recorded holder, or one that ended but awaits notice
// admission, blocks as live_exec (supersededExecPin), failing closed to
// ownsLiveExec while the jobs are unbound. It runs in the loop with no
// lock held: the exec pin and the holding view's mail peek run before
// c.mu is taken.
func (c *conv) supersededStopBlocker() string {
	if c.quitting || c.closedMirror.Load() || c.hiddenMirror.Load() {
		return "closing"
	}
	if c.migrationHold.Load() {
		return "migration_hold"
	}
	if c.releasePending || c.isForeign() {
		return "release_pending"
	}
	// Memory only (Hosted.mu, Hub.mu), computed once and lock-free.
	execPin, _, _ := c.supersededExecPin()
	if guard := c.nonChildIdleGuard(execPin); guard != "" {
		return guard
	}
	switch {
	case c.retiringHolder():
		return "retiring_holder"
	case c.wrapHold:
		return "wrap_hold"
	case c.crossHarnessRejoin:
		return "cross_harness_rejoin"
	case c.compactPending != nil || c.compactResume || c.compactInternalTurn:
		return "compaction_pending"
	case c.leverC != nil:
		return "lever_hold"
	case c.hasQuotaContinuation():
		return "quota_continuation"
	case c.modelWaitBackoffC != nil:
		return "model_wait_backoff"
	case c.treeBarrier.Load() > 0:
		return "tree_barrier"
	case len(c.steered) != 0 || len(c.pendingSteerClaims) != 0 || len(c.pendingSteerLive) != 0:
		return "pending_steer"
	case c.mailDebounce.timerC != nil:
		return "mail_debounce"
	case len(c.inboxC) != 0 || len(c.mailC) != 0 || len(c.spawnC) != 0 || len(c.reqs) != 0:
		return "queued_signal"
	case c.hasPendingKick():
		return "queued_input"
	}
	rec := c.record()
	if c.execNotBound(rec) != nil || c.r.execUnbound() {
		return "exec_unbound"
	}
	// Record.SessionFile is set only for a harness that resumes from session
	// files of its own (pi), so a non-empty one is that backend's resume
	// handle: the same check the start path uses (resumedInstructions).
	if rec.SessionID == "" && rec.SessionFile == "" {
		return "no_session_id"
	}
	if rec.NativeDiscardedAt != "" {
		return "native_discarded"
	}
	if rec.TurnOpen {
		return "turn_open"
	}
	// The holder-scoped holding view takes c.mu itself and peeks mail
	// outside it, so it runs before the lock below.
	holding := c.supersededHolding(execPin)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case len(c.approvals) != 0:
		return "pending_approval"
	case holding:
		return "holding"
	case c.cmpActive:
		return "compaction_active"
	case c.loopBusy.Load():
		return "loop_busy"
	case c.live.hasRunningNativeAgents():
		return "native_subagent"
	case c.held != 0:
		return "held_input"
	case c.spawnPending:
		return "spawn_pending"
	case !c.safeStopSelfHoldingLocked(holding):
		// Not holder-backed, no process, closed, or a guard above raced.
		return "not_safe_to_stop"
	}
	return ""
}

// nonChildIdleGuard names the first own-work guard of idleNow that holds,
// or "" when none does. It mirrors idleNow's first condition guard for
// guard and leaves out only its direct-child keepsAwakeLocked loop; idleNow
// itself is unchanged so the current-hash idle policy keeps its contract.
// Keep the two in step. Its live_exec reads execPin, the caller's
// holder-scoped supersededExecPin, in idleNow's ownsLiveExec position.
func (c *conv) nonChildIdleGuard(execPin bool) string {
	switch {
	case c.boardRoute.Load() != nil:
		return "board_route"
	case c.boardReplace.Load() != nil:
		return "board_replace"
	case c.pendingSettlement != nil:
		return "pending_settlement"
	case c.turn:
		return "turn"
	case c.replaying:
		return "replaying"
	case c.bgTasks > 0:
		return "background_tasks"
	case c.bgGraceTimer != nil:
		return "background_grace"
	case c.compacting:
		return "compacting"
	case c.compactCommand:
		return "compact_command"
	case execPin:
		return "live_exec"
	case c.degenerationFenced:
		return "degeneration_fenced"
	case c.degenerationTeardownActive():
		return "degeneration_teardown"
	}
	return ""
}
