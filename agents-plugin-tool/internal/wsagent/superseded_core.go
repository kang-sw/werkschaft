package wsagent

import (
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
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
	// supersededMaxAgeAlert is how long a conversation may stay resident on
	// one superseded holder before a warning names what pins it, and
	// supersededMaxAgeAlertEvery spaces the repeats. Alert only: neither
	// stops the process, bypasses a guard, or changes a delay above.
	supersededMaxAgeAlert      = 30 * time.Minute
	supersededMaxAgeAlertEvery = 10 * time.Minute
	// supersededPinTurnCadence and supersededPinLoopGuard are the max-age
	// alert's pins besides a supersededStopBlocker guard: only the turn-end
	// grace is pending, and the loop guard ended the recycle.
	supersededPinTurnCadence = "turn_cadence"
	supersededPinLoopGuard   = "loop_guard"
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
	// firstSupersededAt is when residentOn, the current holder, was first
	// seen superseded, by an arm or a fired evaluation: a turn cadence
	// shorter than the grace never lets one fire. alertedAt/alertedPin
	// rate-limit the max-age alert. All four outlive a disarm (a turn start
	// does not restart the age) and clear when the holder is no longer
	// superseded, when the holder id changes, and when a stop sets
	// stoppedFrom.
	firstSupersededAt time.Time
	residentOn        string
	alertedAt         time.Time
	alertedPin        string
}

// clearResidency forgets the superseded residency and its alert state.
func (s *supersededRecycle) clearResidency() {
	s.firstSupersededAt, s.residentOn = time.Time{}, ""
	s.alertedAt, s.alertedPin = time.Time{}, ""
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

// hasHolderProcess reports whether c runs a process under a recorded holder.
// Runs in the loop.
func (c *conv) hasHolderProcess() bool {
	return c.rec.HolderID != "" && c.proc != nil && isHolderBacked(c.proc)
}

// supersededHolder reports c's current holder and whether it runs under a
// superseded Core. Only a holder-backed process asks the host; seeing a
// holder that is not superseded clears the loop guard and the residency.
// Runs in the loop, with no runner or conversation lock held.
func (c *conv) supersededHolder() (string, bool) {
	id := c.rec.HolderID
	if !c.hasHolderProcess() {
		return id, false
	}
	host := c.r.supersededHost()
	if host == nil {
		return id, false
	}
	if !host.HolderSuperseded(id) {
		c.superseded.stoppedFrom, c.superseded.loggedLoop = "", ""
		c.superseded.clearResidency()
		return id, false
	}
	if c.superseded.residentOn != id {
		c.superseded.clearResidency()
		c.superseded.residentOn, c.superseded.firstSupersededAt = id, c.r.opts.Now()
	}
	return id, true
}

// supersededAlertDue reports whether the residency is past the max age with
// no alert within the repeat window.
func (c *conv) supersededAlertDue() bool {
	s, now := &c.superseded, c.r.opts.Now()
	return now.Sub(s.firstSupersededAt) >= supersededMaxAgeAlert &&
		(s.alertedAt.IsZero() || now.Sub(s.alertedAt) >= supersededMaxAgeAlertEvery)
}

// alertSupersededAge logs the max-age warning when it is due, or when the
// residency is past the max age and pin differs from the last alert's. It
// only logs: the caller's stop decision and next delay do not depend on it.
// exec_jobs carries supersededExecPin's count and job ids for a live_exec
// pin, and is always "0 []" for any other; the count exceeds the ids when a
// job has no row (decision 9210) or the pin came from the fallback.
func (c *conv) alertSupersededAge(id, pin string) {
	s, now := &c.superseded, c.r.opts.Now()
	age := now.Sub(s.firstSupersededAt)
	if !c.supersededAlertDue() && (age < supersededMaxAgeAlert || pin == s.alertedPin) {
		return
	}
	s.alertedAt, s.alertedPin = now, pin
	n, jobs := 0, []string(nil)
	if pin == "live_exec" {
		_, n, jobs = c.supersededExecPin()
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: %s: max_age_alert holder=%s age=%s pin=%s exec_jobs=%d %v\n", c.rec.ReplyID, supersededStopLabel, id, age.Truncate(time.Second), pin, n, jobs)
}

// armSupersededRecycle schedules an evaluation d from now for a
// conversation whose holder is superseded, keeping an armed evaluation that
// is due no later. It is an idle-entry hook (turn end, compaction end,
// rejoin, background work or grace end, settlement retry, child change): no
// periodic sweep asks. A due max-age alert goes first, so a loop-guarded
// conversation alerts too; its pin (supersededStopBlocker, with a mailbox
// peek) is computed only then, never per turn end.
func (c *conv) armSupersededRecycle(d time.Duration) {
	if c.turn || c.quitting || c.closedMirror.Load() {
		return
	}
	id, ok := c.supersededHolder()
	if !ok {
		c.disarmSupersededRecycle()
		return
	}
	if c.supersededAlertDue() {
		pin := supersededPinLoopGuard
		if c.superseded.stoppedFrom == "" {
			// This step may have just cleared what the loopBusy mirror
			// still shows: a settled compaction, grace or settlement.
			c.syncLoopBusy()
			if pin = c.supersededStopBlocker(); pin == "" {
				pin = supersededPinTurnCadence
			}
		}
		c.alertSupersededAge(id, pin)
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

// armCompactionSettledIdle is the idle entry of a settled compaction: the
// idle timer and the superseded-Core recycle, which a turn that ended while
// the compaction ran did not arm.
func (c *conv) armCompactionSettledIdle() {
	c.armIdle()
	c.armSupersededRecycle(supersededTurnGrace)
}

// disarmSupersededRecycle cancels the evaluation, its backoff and its log
// suppression: a new turn starts, or the process ended. The next blocked
// evaluation logs again. The residency and its alert state stay.
func (c *conv) disarmSupersededRecycle() {
	c.stopSupersededTimer()
	c.superseded.backoff, c.superseded.loggedGuard, c.superseded.loggedAt = 0, "", time.Time{}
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
// superseded, or a process gone, ends the retries with one line. A guard
// (the loop guard included) feeds the max-age alert; an evaluation that
// stops has nothing left to report.
func (c *conv) supersededRecycleFired() {
	c.superseded.timerC, c.superseded.stop, c.superseded.due = nil, nil, time.Time{}
	id, ok := c.supersededHolder()
	if !ok {
		c.disarmSupersededRecycle()
		if !c.hasHolderProcess() {
			fmt.Fprintf(c.r.opts.Log, "agent %s: %s: process gone; recycle ends\n", c.rec.ReplyID, supersededStopLabel)
		} else {
			fmt.Fprintf(c.r.opts.Log, "agent %s: %s: holder %s no longer superseded; recycle ends\n", c.rec.ReplyID, supersededStopLabel, id)
		}
		return
	}
	if c.superseded.stoppedFrom != "" {
		c.alertSupersededAge(id, supersededPinLoopGuard)
	}
	if c.supersededLoopGuarded(id) {
		return
	}
	if guard := c.supersededStopBlocker(); guard != "" {
		c.alertSupersededAge(id, guard)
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
	c.superseded.clearResidency()
	c.superseded.backoff, c.superseded.loggedGuard, c.superseded.loggedAt = 0, "", time.Time{}
	fmt.Fprintf(c.r.opts.Log, "agent %s: %s: stopping process at a turn boundary to leave superseded holder %s\n", c.rec.ReplyID, supersededStopLabel, id)
	// The persisted reason stays idle_timeout (T0): an unknown
	// host_exit_reason would classify the lead stopped, not asleep.
	_ = c.stopProcessLabelled("idle_timeout", supersededStopLabel)
}

// recycleSupersededSharedWorker stops an idle shared worker whose holder is
// superseded (stopProcessLabelled) before any waiting input reaches it, and
// delegates the fresh start to c.kick(), so the input runs on a fresh shard.
// The processless start takes kick's ordinary path: it waits for publication,
// and a failed start holds the input and settles TurnFailed. It reports whether
// it stopped the worker: that kick owns what waits, so the caller must not
// dispatch then. Without waiting input it does nothing, which leaves an idle
// turn end to the recycle timer and its grace. It shares that recycle's loop
// guard. Runs in the loop.
func (c *conv) recycleSupersededSharedWorker(released string) bool {
	if released != "" || c.rec.Lead || c.r.durableProcess(c.rec.Backend) || c.r.stopping.Load() || !c.isShardHolder() {
		return false
	}
	// Asked before the input check: seeing a holder that is not superseded
	// clears the loop guard and the residency.
	id, ok := c.supersededHolder()
	if !ok || c.supersededLoopGuarded(id) {
		return false
	}
	// Blockers before the input check: a blocked worker must not read its
	// inbox under c.mu on every kick.
	c.syncLoopBusy()
	if c.supersededStopBlockerMode(true) != "" {
		return false
	}
	if !c.hasSupersededDispatchInput() {
		return false
	}
	// kick below starts synchronously, so set the loop guard first.
	c.superseded.stoppedFrom = id
	c.superseded.clearResidency()
	c.disarmSupersededRecycle()
	fmt.Fprintf(c.r.opts.Log, "agent %s: %s: restarting shared worker before dispatch to leave superseded holder %s\n", c.rec.ReplyID, supersededStopLabel, id)
	_ = c.stopProcessLabelled("idle_timeout", supersededStopLabel)
	c.kick()
	return true
}

// hasSupersededDispatchInput reports whether kickInput would send something to
// a non-lead, non-durable worker now. It only peeks: nothing is drained or
// claimed, so the input survives a restart. Runs in the loop.
func (c *conv) hasSupersededDispatchInput() bool {
	if !c.quotaInjecting && c.compactionNudgeReady() {
		return true
	}
	if len(c.rec.Queued) > 0 || len(c.rec.Mail) > 0 {
		return true
	}
	if len(c.rec.Reports) > 0 && !c.reportsParked() && c.compactCapAborted == nil {
		return true
	}
	c.mu.Lock()
	held, err := wsinbox.Held(c.inbox)
	c.mu.Unlock()
	if err == nil && len(held) > 0 {
		return true
	}
	if !c.checkedOrphanClaims {
		orphan, err := wsinbox.PendingClaims(c.inbox, c.committedClaims())
		return err == nil && len(orphan) > 0
	}
	return false
}

// supersededStopBlocker names the first guard that keeps the process of a
// conversation on a superseded holder running, or "" when stopping it now
// is safe: every own-work guard of idleNow except its direct-child loop
// (nonChildIdleGuard), the manual-stop safety (safeStopSelfHoldingLocked),
// no queued input, mail, report or steer, no pending compaction, retirement,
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
	return c.supersededStopBlockerMode(false)
}

// supersededStopBlockerMode evaluates supersededStopBlocker. When
// allowWaitingInput is true (pre-dispatch recycle of an idle shared worker),
// checks that only report input waiting to be dispatched are skipped inside
// the evaluation so later blockers (such as native_subagent, pending_approval,
// live_exec, or no_session_id) are never shadowed.
func (c *conv) supersededStopBlockerMode(allowWaitingInput bool) string {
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
	case !allowWaitingInput && c.mailDebounce.timerC != nil:
		return "mail_debounce"
	case !allowWaitingInput && (len(c.inboxC) != 0 || len(c.mailC) != 0 || len(c.spawnC) != 0 || len(c.reqs) != 0):
		return "queued_signal"
	case !allowWaitingInput && c.hasPendingKick():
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
	holding := c.supersededHoldingMode(execPin, allowWaitingInput)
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
	case !allowWaitingInput && c.held != 0:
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
