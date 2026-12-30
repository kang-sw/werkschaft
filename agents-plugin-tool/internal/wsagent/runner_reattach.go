package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// workerRejoinIncompleteWait bounds how long checkReattach waits on an
// incomplete holder census that covers the conversation's own holder group
// before settling the holder as gone, preventing an indefinite wait on a
// permanently unreachable or stale holder generation while never prematurely
// assuming a live worker is dead on transient incomplete scans.
var workerRejoinIncompleteWait = 30 * time.Second

// holderGeneration extracts the holder generation prefix from a holderhub Core
// ("gc-<gen>-<digits>") or shard ("gs-<gen>-<digits>") child ID. Returns
// ("", false) for PTY ("gp-"), legacy per-process holder IDs, or generation
// placeholder records.
func holderGeneration(id string) (string, bool) {
	rest, ok := strings.CutPrefix(id, "gc-")
	if !ok {
		rest, ok = strings.CutPrefix(id, "gs-")
	}
	if !ok {
		return "", false
	}
	sep := strings.LastIndexByte(rest, '-')
	if sep <= 0 || sep == len(rest)-1 {
		return "", false
	}
	for i := sep + 1; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return "", false
		}
	}
	return rest[:sep], true
}

// isFailedHolderGeneration reports whether info is a holderhub placeholder entry
// representing a Core or shard generation that failed to attach during List().
// Child IDs ("gc-", "gs-", and PTY "gp-") are excluded.
func isFailedHolderGeneration(info wsholder.Info) bool {
	return !info.Attached && info.Child == nil && len(info.Session) == 0 &&
		info.ID != "" &&
		!strings.HasPrefix(info.ID, "gc-") &&
		!strings.HasPrefix(info.ID, "gs-") &&
		!strings.HasPrefix(info.ID, "gp-")
}

// matchingFailedGenerationPIDAlive reports whether a failed Core or shard
// generation placeholder matching holder id reports a still-running holder PID.
func matchingFailedGenerationPIDAlive(id string, inventory wsholder.Listing, alive func(int) bool) bool {
	if alive == nil {
		return false
	}
	gen, ok := holderGeneration(id)
	if !ok {
		return false
	}
	for _, info := range inventory.Holders {
		if !isFailedHolderGeneration(info) {
			continue
		}
		if info.ID == gen || strings.ReplaceAll(info.ID, ":", "-") == gen {
			if info.PID > 0 && alive(info.PID) {
				return true
			}
		}
	}
	return false
}

// incompleteCensusCoversHolder reports whether an incomplete holder listing
// could still hide holder id. While inventory.Incomplete is true, an attached
// sibling in the same generation cannot prove completeness (holderhub clears
// g.err before starting a paginated rescan, and a global discovery error can
// coexist with unrelated failed placeholders). Absence is only treated as
// proven during an incomplete census when unrelated/dead Core or shard failure
// records are present and the worker's own process (and any matching failed
// holder generation PID) is provably dead.
func incompleteCensusCoversHolder(id string, hostPID int, inventory wsholder.Listing, alive func(int) bool) bool {
	if !inventory.Incomplete {
		return false
	}
	var failedGens []wsholder.Info
	for _, info := range inventory.Holders {
		if isFailedHolderGeneration(info) {
			failedGens = append(failedGens, info)
		}
	}
	// No failed-generation placeholders at all means incompleteness came from
	// a global discovery error, a first-time Core/shard attach error, or a
	// legacy incomplete scan that could hide any holder.
	if len(failedGens) == 0 {
		return true
	}
	if gen, ok := holderGeneration(id); ok {
		// Check own-generation failure placeholders first: mid-pagination
		// failures leave earlier siblings attached while still emitting a
		// failed placeholder for gen. Only settle immediately when both the
		// failed holder generation PID and the recorded worker PID are provably dead.
		for _, fg := range failedGens {
			if fg.ID == gen || strings.ReplaceAll(fg.ID, ":", "-") == gen {
				if fg.PID > 0 && alive != nil && !alive(fg.PID) && (hostPID <= 0 || !alive(hostPID)) {
					return false
				}
				return true
			}
		}
	}
	// Never let an attached sibling in the same generation override
	// inventory.Incomplete while the worker's own process is alive or its
	// liveness is unknown: settle immediately only when hostPID is provably dead.
	if hostPID > 0 && alive != nil && !alive(hostPID) {
		return false
	}
	return true
}

// Reattaching to a process that kept running under its holder: rejoin, replay end, and recovery probes.

// reattach rejoins the process that kept running under the record's holder
// while no daemon ran. It runs before the holder manager's first scan, so
// the holder's whole replay reaches the process; checkReattach follows the
// scan.
func (c *conv) reattach() {
	c.beginLeadRejoin(c.record())
	if c.companionHold.Load() {
		c.retireCompanionHandoffHolder()
		return
	}
	if err := c.revalidateGrants(); err != nil {
		if !c.record().Lead {
			c.setStatus(func() { c.lastErr, c.wakeRefused = err.Error(), true })
			return
		}
		// A corrupt selection still blocks launches and grant mutations. It
		// cannot prevent observing an already-running lead: startLead attaches
		// without applying a selection and State projects the current error.
		fmt.Fprintf(c.r.opts.Log, "agent %s: rejoin capability grants (advisory): %v\n", c.rec.ReplyID, err)
	}
	c.rearmGrantLaunch()
	rec := c.record()
	if err := c.r.admitWorkerRecord(rec); err != nil {
		// Never rejoined. The attach below only lets checkReattach run
		// the ownership match every held worker passes. Replay, events,
		// and the MCP bearer stay closed. A matching holder is then
		// ended (retireCrossHarnessWorker); a mismatched one is never
		// stopped. The record closes after retirement.
		c.crossHarnessRejoin = true
		c.r.clearPendingMCPRecovery(rec.ReplyID)
		c.setStatus(func() { c.lastErr, c.wakeRefused = err.Error(), true })
		fmt.Fprintf(c.r.opts.Log, "agent %s: rejoin holder %s refused: %v\n", rec.ReplyID, rec.HolderID, err)
		if c.r.opts.Holders == nil {
			c.replaying = true
			return
		}
	}
	// A cross-harness rejoin never runs, so it reads no profile (startWorker
	// skips its config reads too).
	def := Profile{Backend: rec.Backend, Lead: rec.Lead}
	if !c.crossHarnessRejoin {
		if rp, err := c.r.resolve(rec.Profile, rec.Root); err == nil && rp.Definition.Backend == rec.Backend {
			def = rp.Definition
		}
	}
	var err error
	if rec.Lead {
		err = c.startLead(rec, def, true)
	} else {
		c.replaying = true
		err = c.startWorker(rec, def, true)
	}
	if err != nil {
		c.r.clearPendingMCPRecovery(rec.ReplyID)
		// The holder stays in the record: the next start ends it first.
		fmt.Fprintf(c.r.opts.Log, "agent %s: rejoin holder %s: %v\n", rec.ReplyID, rec.HolderID, err)
		if !rec.Lead {
			// A worker keeps replaying until checkReattach reads this after
			// the holder scan and ends the recovery (recoveryFailed drops
			// the open turn). The scan can take long, so the failure leaves
			// keep-awake membership now (wantAwake) instead of waiting for it.
			c.rejoinErr = err.Error()
			c.publishAwake(c.wantAwake())
		} else {
			// No process came back, so no replay will ever settle the turn
			// the record showed open: end the replay and drop that turn, or
			// the keep-awake membership it froze would hold the assertion
			// for good.
			c.replaying = false
			c.r.signalMigrationReplaySettled(c)
			if c.turn {
				c.setStatus(func() { c.turn = false })
				c.live.applyQuiet(wslive.Event{Kind: wslive.KindTurnEnd})
			}
			if c.frozenCut() && c.compactCommand && !c.quitKeepsRetiredHandoff() {
				c.compacting, c.compactCommand, c.compactCutResume = false, false, false
				c.compactResume, c.compactResumeInternal = false, false
				c.clearDroppedPendingCompaction()
			} else if c.dropFailedRejoinLeadQueuedCompaction(true) {
				c.compactCutResume = false
			}
			// A protected cutover candidate retains its journal verbatim
			// through this failure disposition at each source
			// (settleNativeUnanswered's gate and requeueSteerEntries'
			// candidate discard both honor cutoverProtected in their
			// own writes); ordinary leads settle as before.
			c.settleNativeUnanswered(false)
			if c.requeueSteered() && !c.closedMirror.Load() && !c.quitting {
				c.signalInbox()
			}
			c.settleQuotaInFlightAfterReplay()
			// No replay will fold the recovery file's evidence: fold it
			// now (rows it showed running end unknown at its write time)
			// and let the file be replaced.
			if !c.finishAgyNativeReplay(false) {
				c.live.writeSnapshot()
			}
			c.publishAwake(c.wantAwake())
		}
	}
	// A process that outlived its checkout's release keeps running, but this
	// daemon gives it no new input there either: startConv settled that
	// before this rejoin.
}

// checkReattach tells a rejoined process where the holder's replay ends,
// once the holder is attached; a holder that is gone ended with its
// process while no daemon ran. Until one of the two is known the
// conversation submits nothing (replaying).
func (c *conv) checkReattach() {
	if c.companionHold.Load() {
		c.retireCompanionHandoffHolder()
		return
	}
	if a := c.leadRejoin; a != nil && !a.classified && c.proc == nil && c.r.holderScanDone(a.record.HolderID) {
		id := a.record.HolderID
		inventory := holderInventory(c.r.opts.Holders, id)
		for _, info := range inventory.Holders {
			if info.ID == id && info.Attached {
				c.classifyLeadRejoin(id, info)
				return
			}
		}
		if !inventory.Incomplete && !inventoryHasHolder(inventory, id) {
			c.processGone()
		}
	}
	// A disabled harness may still be observed and its history retained, but no
	// new turn is submitted while the holder's replay settles.
	// Before the first scan an unlisted holder may be one not attached yet;
	// holdersScanned asks again after it.
	if c.replaying && c.proc == nil && c.rejoinErr != "" && c.r.holderScanDone(c.rec.HolderID) {
		// A worker rejoin that failed (reattach) has no process to replay
		// into. End the recovery so the start put off until the scan runs;
		// it ends the held process first (retireHolder).
		reason := "rejoin: " + c.rejoinErr
		c.rejoinErr = ""
		c.failCodexWorkerRecovery(reason)
		return
	}
	if !c.replaying || c.replayAsked || c.proc == nil || !c.r.scanDone() {
		return
	}
	hp, ok := c.proc.(holderProcess)
	if !ok {
		return
	}
	if c.retiringHolder() {
		// The ownership match passed before the first, failed stop.
		c.retryRetirement(hp, true)
		return
	}
	id, _, _ := hp.HolderInfo()
	if a := c.leadRejoin; a != nil && !a.classified && id != a.record.HolderID {
		c.classifyLeadRejoin(id, wsholder.Info{ID: id})
		return
	}
	listed, attached := false, false
	_, split := c.r.opts.Holders.(startupHolderHost)
	inventory := holderInventory(c.r.opts.Holders, id)
	for _, info := range inventory.Holders {
		if info.ID == id {
			listed, attached = true, info.Attached
			if !attached {
				continue
			}
			if c.rec.Lead && !c.classifyLeadRejoin(id, info) {
				return
			}
			if c.rec.BoardSidecarEnabled && c.record().topLevelInteractiveLead() {
				var meta holderSession
				c.wbHolderMatched = id == c.rec.HolderID && json.Unmarshal(info.Session, &meta) == nil &&
					meta.Kind == holderKindLead && meta.ReplyID == c.rec.ReplyID && meta.Backend == c.rec.Backend
			}
			if !c.rec.Lead {
				var meta holderSession
				// A cross-harness retirement stops the holder, so a holder already
				// rejected grants it no stop authority either.
				if json.Unmarshal(info.Session, &meta) != nil || !workerHolderMatches(c.record(), meta, info.Child) ||
					c.crossHarnessRejoin && c.r.holders.isRejected(id) {
					// Never stop a holder that failed the ownership check.
					held := c.rec.HolderID
					c.r.holders.reject(id)
					c.r.clearPendingMCPRecovery(c.rec.ReplyID)
					hp.Detach()
					c.setStatus(func() {
						c.proc = nil
						c.launchedNativeAuto, c.reattachedNativeAuto = false, false
					})
					c.events = nil
					c.clearWorkerRejoin()
					c.update(func(rec *Record) {
						rec.resetHolder("", 0)
						if !rec.Lead {
							rec.HandedOffAt = ""
						}
					})
					c.failCodexWorkerRecoveryOn(hp, held, "held process association does not match the worker record")
					c.crossHarnessRetired()
					return
				}
				if c.recoveringBoardSidecar {
					c.r.clearPendingMCPRecovery(c.rec.ReplyID)
					c.recoveryFailed(boardSidecarInterrupted)
					return
				}
				if c.retireDowngradedWorker(hp, true) {
					c.crossHarnessRetired()
					return
				}
				if c.crossHarnessRejoin {
					// Ownership matched: end the holder instead of rejoining it.
					c.retireCrossHarnessWorker(hp)
					return
				}
				rec := c.record()
				rp, resolveErr := c.r.resolve(rec.Profile, rec.Root)
				if resolveErr != nil {
					fmt.Fprintf(c.r.opts.Log, "agent %s: rejoin permission admission (advisory; applies on next launch): %v\n", c.rec.ReplyID, resolveErr)
				} else if _, _, err := c.r.childAdmission(rec, rp.Definition); err != nil {
					fmt.Fprintf(c.r.opts.Log, "agent %s: rejoin permission admission (advisory; applies on next launch): %v\n", c.rec.ReplyID, err)
				}
				if !c.workerRejoined {
					// A holder the record binds to a native-auto launch keeps its
					// classifier without a replayed init (one the ring evicted).
					// Set before replay so its lines see the flags.
					if c.heldNativeAutoBinding(rec) && c.proc != nil {
						c.markReattachedNativeAuto()
					} else if rec.HolderNativeAutoID != "" && rec.HolderNativeAutoID != rec.HolderID {
						fmt.Fprintf(c.r.opts.Log, "agent %s: held native-auto binding %s does not match holder %s; binding ignored\n", rec.ReplyID, rec.HolderNativeAutoID, rec.HolderID)
					}
					c.restoreWorkerMCP(c.r.restoreToken(c.record()))
					c.events = c.proc.Events()
					if gated, ok := c.proc.(interface{ allowHolderReplay() }); ok {
						gated.allowHolderReplay()
					}
					c.workerRejoined = true
				}
			}
		}
	}
	if !listed {
		if hp.HolderKilled() {
			// This daemon's kill is always paired with a Fatal on the stream
			// (streamProcess.feed or holderChild's oversized-line path). Let
			// the normal fatal / handleACPDeadSession path settle it; processGone
			// would detach the stream and drop that pending Fatal.
			c.rejoinIncompleteSince = time.Time{}
			c.rejoinIncompleteLogged = false
			c.rejoinIncompleteTimeoutLogged = false
			return
		}
		// A shared host PID cannot prove a virtual child's absence. Until
		// its own pass completes, neither a dead placeholder nor the legacy
		// liveness timeout is evidence that the child is gone.
		if split && shardStartup.covers(id) && inventory.Incomplete {
			return
		}
		if incompleteCensusCoversHolder(id, c.rec.HostPID, inventory, c.r.opts.Alive) {
			// An incomplete census covering this holder's group cannot yet
			// prove absence: wait up to workerRejoinIncompleteWait before
			// re-evaluating liveness. Never call processGone() while the
			// worker or its Core generation is still alive (or liveness cannot
			// be disproved), or queued work would start a duplicate process.
			now := c.r.opts.Now()
			if c.rejoinIncompleteSince.IsZero() {
				c.rejoinIncompleteSince = now
			}
			if now.Sub(c.rejoinIncompleteSince) < workerRejoinIncompleteWait {
				if !c.rejoinIncompleteLogged {
					c.rejoinIncompleteLogged = true
					fmt.Fprintf(c.r.opts.Log, "agent %s: holder %s is not listed by an incomplete holder census; the rejoin waits for a complete scan\n", c.rec.ReplyID, id)
				}
				return
			}
			provablyDead := c.rec.HostPID > 0 && c.r.opts.Alive != nil &&
				!c.r.opts.Alive(c.rec.HostPID) &&
				!matchingFailedGenerationPIDAlive(id, inventory, c.r.opts.Alive)
			if !provablyDead {
				if !c.rejoinIncompleteTimeoutLogged {
					c.rejoinIncompleteTimeoutLogged = true
					fmt.Fprintf(c.r.opts.Log, "agent %s: holder %s remains unlisted by an incomplete holder census past %s while process may still be alive (pid %d); preserving holder association until census recovers\n", c.rec.ReplyID, id, workerRejoinIncompleteWait, c.rec.HostPID)
				}
				return
			}
			fmt.Fprintf(c.r.opts.Log, "agent %s: holder %s remained unlisted by an incomplete holder census past %s with dead pid %d; settling as gone\n", c.rec.ReplyID, id, workerRejoinIncompleteWait, c.rec.HostPID)
		}
		c.rejoinIncompleteSince = time.Time{}
		c.rejoinIncompleteLogged = false
		c.rejoinIncompleteTimeoutLogged = false
		c.processGone()
		c.crossHarnessRetired()
		return
	}
	c.rejoinIncompleteSince = time.Time{}
	c.rejoinIncompleteLogged = false
	c.rejoinIncompleteTimeoutLogged = false
	if !attached {
		return
	}
	// The holder answers on the connection its replayed records arrive on,
	// one after the other, so the answer may wait behind records this loop
	// has to take first: the question is asked off the loop.
	c.replayAsked = true
	go func() {
		st, err := c.r.opts.Holders.Status(id)
		if err != nil {
			// The next beat asks again.
			c.do(func() { c.replayAsked = false })
			return
		}
		hp.ReplayUntil(st.FirstSeq, st.NextSeq-1)
	}()
}

type replayedAbort struct {
	reply, err string
	compaction bool
}

// A /compact sub-turn may end after the cut, even without a TurnStart.
// Preserve the task's abort for settlement if the holder or restore is lost.
// An ordinary later turn supersedes it.
func (c *conv) recordReplayTurn(turnErr, reason string, ran bool) {
	pc := c.rec.PendingCompaction
	command := pc != nil && (pc.Stage == compactStageRunning || pc.Stage == compactStageCompleted)
	if abort := c.replayAbort; abort != nil && (command || abort.compaction) {
		c.reply, reason = abort.reply, wslive.TurnAborted
		if abort.err != "" {
			turnErr = abort.err
		}
	} else if !ran && c.replayTurnReason == wslive.TurnAborted {
		reason = c.replayTurnReason
		if c.replayTurnError != "" {
			turnErr = c.replayTurnError
		}
	}
	c.replayAbort = nil
	c.replayTurnError, c.replayTurnReason = turnErr, reason
}

func (c *conv) clearReplayTurn() {
	c.replayTurnError, c.replayTurnReason, c.replayAbort = "", "", nil
}

func (c *conv) hasQueuedTaskResume() bool {
	pc := c.rec.PendingCompaction
	return pc != nil && pc.Stage == compactStageQueued && pc.Resume &&
		c.compactPending != nil && c.compactPending.resume
}

func (c *conv) settleReplayedTurn() {
	// A terminal abort (including a provider failure) must not leave
	// another continuation for the replay tail's kick.
	if c.replayTurnReason == wslive.TurnAborted || c.replayTurnError != "" && c.hasQueuedTaskResume() {
		c.dropTaskContinuation()
	}
	c.wsToolLoss.qualified = c.wsToolLossQualifies(c.replayTurnError, c.replayTurnReason, c.isInternalTurn())
	status, errText := classifyTurnEnd(c.replayTurnError, c.replayTurnReason)
	if errText != "" {
		c.setStatus(func() { c.lastErr = errText })
	}
	c.settleOrRetry(status, errText, c.turnMark)
}

func (c *conv) dropTaskContinuation() {
	if c.compactPending != nil && c.compactPending.resume {
		c.compactPending = nil
	}
	c.compactResume, c.compactResumeInternal = false, false
	c.clearPendingCompactionResume()
}

// Reconciliation has already applied any replayed command outcome. Only a
// live holder with a runnable continuation can own an aborted task. A queued
// request must run the compactor before a restore can be delivered.
func (c *conv) hasReplayContinuation() bool {
	pc := c.rec.PendingCompaction
	if pc == nil || !pc.Resume ||
		c.proc == nil || deadACPFailure(c.proc) != nil || c.released() != "" {
		return false
	}
	switch pc.Stage {
	case compactStageQueued:
		if c.compactCutAttributor() != nil {
			return c.restoredCompactCut() != nil
		}
		return c.compactPending != nil && c.compactPending.resume
	case compactStageRunning:
		return c.compactResume && c.compacting && c.compactCommand
	case compactStageCompleted:
		return c.compactResume && c.compactNote != ""
	}
	return false
}

// clearReplay ends a rejoin's replay state, so none of it can qualify a
// later attach.
func (c *conv) clearReplay() {
	c.replaying, c.replayAsked = false, false
	c.replayGap, c.replayTurnGap = false, false
	c.replayBoundary = false
	c.replayStartKept, c.replayStartLost = false, false
	c.codexReplaySeen, c.codexSteerGap, c.codexSteersHeld = false, false, false
}

// replayDone ends a rejoin: the state the holder's records rebuilt is
// written, and the conversation takes input again. A replay that lost
// records beyond the last proven idle boundary (even ones an earlier
// daemon applied) and showed no turn boundary after them
// cannot tell whether a turn runs: the turn is taken as running, and
// nothing is submitted until the harness ends one (wrapHold), since a
// message sent into a running turn may be refused. Records lost only from
// before an open worker turn leave that turn as a complete replay does.
func (c *conv) replayDone(lost bool) {
	defer c.r.signalMigrationReplaySettled(c)
	trimmed := lost || c.replayGap
	lost = lost || c.replayTurnGap
	rec := c.record()
	if _, ok := c.proc.(turnStartDependent); ok && trimmed && !c.replayStartKept && !rec.codexStartPending() {
		lost = true
	}
	boundary := c.replayBoundary
	// A saved boundary alone cannot prove the process is still on that
	// prompt. Replay can also include its end and a newer harness turn.
	if c.rec.BoardSidecarActive != nil {
		if c.wbHolderMatched && c.turn && (!lost || boundary) {
			c.restoreBoardInputs()
		} else {
			c.update(func(rec *Record) { rec.BoardSidecarActive = nil })
		}
	}
	c.wbHolderMatched = false
	c.clearReplay()
	c.denyReattachedApprovals()
	if c.heldNativeAutoNeedsRelaunch() {
		c.dirtyPermission = true
	}
	// Agy native rows end their observation here, whatever the turn state
	// and before a worker's lost-turn probe returns early.
	c.finishAgyNativeReplay(false)
	c.queryRecoveryUsage()
	if c.hasSessionRecoveryResume() {
		// This durable intent precedes input acceptance. A queued stage may
		// still name the lost holder; a completed stage names its empty
		// replacement. Neither owns a reportable model turn to settle here.
		c.clearReplayTurn()
		c.setStatus(func() { c.turn = false })
		c.kickSessionRecovery()
		return
	}
	frozen := c.frozenCut()
	c.reconcileCompactionReplay()
	worker := !c.rec.Lead && c.rec.Parent != nil
	attributed := worker && c.compactCutAttributor() != nil
	if worker && !frozen {
		// A lost replay also needs the restored request before its idle
		// probe, even when the tail already showed the turn ending.
		if attributed && (lost || c.turn) && c.hasQueuedTaskResume() && c.hasReplayContinuation() {
			c.compactCut.recovered = c.compactPending
		}
		if lost && c.rec.TurnOpen && deadACPFailure(c.proc) == nil {
			// Keep only a terminal result after the last gap. A newer
			// TurnStart or an incomplete replay cannot identify its owner.
			if !attributed || !boundary || c.turn {
				c.clearReplayTurn()
			}
			c.wrapHold = true
			c.wsToolLoss.rejoined = true
			c.setStatus(func() { c.turn = true })
			c.refreshHolding()
			if c.codexWorker() {
				c.probeWrapHold()
			} else {
				c.probeWorkerRecovery()
			}
			return
		}
	}
	defer c.clearReplayTurn()
	if c.rec.Lead && (!lost || boundary) {
		c.reconcileLeadUnanswered(boundary)
	}
	if worker && !frozen {
		if c.rec.TurnOpen && c.turn && c.compactCommand && c.replayAbort != nil {
			// The command spans replay completion. Restore its failure
			// owner too, so a watchdog timeout can settle the task.
			c.recordReplayTurn("", "", true)
			c.compactCutResume = c.replayTurnError == "" && c.hasReplayContinuation()
		}
		if c.rec.TurnOpen && !c.turn {
			if !lost && !boundary {
				// A complete replay that shows no turn boundary for the open
				// turn leaves it running in the live holder: it stays in
				// flight until the harness ends it, rather than settling an
				// empty result. Defensive: startConvWithCursor already marks
				// a rejoining child's open turn running, and only a replayed
				// boundary (endTurn) clears that on the rejoin path; this keeps
				// the guard aligned with processExited's boundary gate.
				// beginTurn clears the reply that quietly replayed records
				// rebuilt for this same turn; it is kept for its TurnDone.
				reply := c.reply
				c.rejoinTurn(true)
				c.reply = reply
			} else if c.replayTurnReason == wslive.TurnAborted && c.replayTurnError == "" && c.hasReplayContinuation() {
				// Leave TurnOpen intact. The normal kick below owns queued
				// work, and a running command still has its watchdog.
				c.compactCutResume = true
			} else {
				c.settleReplayedTurn()
			}
		}
		// The holder snapshot may precede the old interrupt's response.
		// Match only this restored request until the next task boundary.
		if !attributed && c.rec.TurnOpen && c.turn && c.compactPending != nil && c.rec.PendingCompaction != nil &&
			c.rec.PendingCompaction.Stage == compactStageQueued && c.hasReplayContinuation() {
			c.compactCut.recovered = c.compactPending
		}
		if c.compactCutResume {
			c.settleNativeUnanswered(true)
		}
		c.unsteer(true)
		if c.refreshHolding() {
			c.watched()
		}
	}
	if lost {
		if boundary {
			fmt.Fprintf(c.r.opts.Log, "agent %s: records of holder %s left its ring before this daemon replayed them; the turn state is the one the records after them show\n", c.rec.ReplyID, c.rec.HolderID)
		} else if deadACPFailure(c.proc) == nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: records of holder %s left its ring before this daemon replayed them, with no turn boundary after them; the turn is taken as running and nothing is submitted until the harness ends one\n", c.rec.ReplyID, c.rec.HolderID)
			c.wrapHold = true
			c.rejoinTurn(false)
			c.probeWrapHold()
		}
	} else if trimmed {
		fmt.Fprintf(c.r.opts.Log, "agent %s: records of holder %s left its ring before this daemon replayed them; all of them precede the open turn\n", c.rec.ReplyID, c.rec.HolderID)
	}
	// Before the restart checks below, which read the broken servers.
	c.settleReplayedLeadWSToolLoss()
	c.rejoinWSToolLoss()
	if c.recoverACPAfterReplay() {
		return
	}
	// A replay gap may have hidden an in-flight tool or approval.
	if !lost && (c.rec.Parent == nil || c.rec.TurnOpen) {
		c.armModelWait()
	}
	c.reconcileLeadPermission()
	// A rejoined cutover worker's process keeps the mode it ran in.
	c.holdWorkerCutoverMode(c.activeMode)
	c.rejectCutoverPending()
	c.allowAgyBypassPending()
	c.checkAction(false)
	c.live.writeSnapshot()
	c.r.notify(c.rec.ReplyID, c.rec.Root)
	// A message steered during the rejoin goes to the turn that still runs,
	// unless the harness is disabled: that message remains for a later wake.
	if c.r.checkStoredHarness(c.record().Backend) == nil {
		c.steer()
	}
	// A spawned child the replay shows finished and idle (one the last
	// daemon did not put to sleep, as after a crash, or whose turn ended
	// while no daemon ran) sleeps now, holder and child ended, rather than
	// restarting for a stale ws-mcp route or taking a standalone restore
	// turn: a later wake prepends the restore bundle to its input. Only
	// after the replay can the record show a turn that ended meanwhile.
	if c.finishedIdleChild() {
		c.sleepFinishedChild("rejoined after its turn ended")
		return
	}
	// A process whose ws-mcp route this daemon does not serve restarts
	// before it takes input; any other restart waits for its usual idle
	// point, as before a rejoin. A failed restart leaves no process: what
	// is held then starts one, as with no process at all.
	if (c.mcpStale || c.cutoverStoreGone()) && c.restartIfDue() {
		return
	}
	// A missed startup request may have evicted the ws tools. Reconnect
	// even on a connected transport, but use the failed-server path so a
	// reconnect during replay doesn't turn this probe into a second strike.
	if c.rejoinMCPCheck && c.proc != nil {
		c.rejoinMCPCheck = false
		c.checkMCP([]string{ReservedMCPServer})
	}
	if !c.turn {
		c.unsteer(true)
		c.settleQuotaInFlightAfterReplay()
		c.applySettings()
		c.kick()
		if !c.turn {
			// Held input goes first on a current route. If none started a
			// turn, replay itself may have left an idle restart due.
			if c.restartIfDue() {
				return
			}
			c.armIdle()
			c.armSupersededRecycle(supersededReplayDelay)
		}
	}
}

// recoveryFailed settles once, ends the unrecoverable transport, and never
// launches another process on the strength of a failed probe.
func (c *conv) recoveryFailed(reason string) {
	c.recoveryFailedOn(c.proc, c.rec.HolderID, reason)
}

// recoveryFailedOn is recoveryFailed for a caller that already dropped proc
// or holder from the conversation; both only describe the failure.
func (c *conv) recoveryFailedOn(proc any, holder, reason string) {
	first := "unavailable"
	if p, ok := proc.(interface{ replayFirst() uint64 }); ok {
		if seq := p.replayFirst(); seq != 0 {
			first = strconv.FormatUint(seq, 10)
		}
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: worker recovery failed: backend=%s holder=%q first_seq=%s turn_start_seq=%d applied_seq=%d reason=%q\n",
		c.rec.ReplyID, c.rec.Backend, holder, first, c.rec.TurnStartSeq, c.seq, reason)
	text := "Worker recovery failed: " + reason
	c.setStatus(func() { c.turn = false; c.lastErr = text })
	// Only inside the consented cutover window does a protected
	// candidate's retained DurableTurn survive this failure (it resumes
	// after serving instead of being failed here); every other start
	// settles the open turn exactly as before.
	if c.rec.TurnOpen && !(c.rec.DurableTurn != nil && c.cutoverProtected()) {
		c.settleOrRetry(TurnFailed, text, c.turnMark)
	}
	hadProc := c.proc != nil
	c.stopProcess("")
	if !hadProc {
		// A failed rejoin has no process, so stopProcess returned before
		// processEnded; the state restored for the held process (an
		// internal compaction turn, steered reports) still needs that
		// end-of-process cleanup, or it discards or blocks the next turn.
		c.processEnded()
	}
	c.r.revokeToken(c.rec.ReplyID)
	if c.rec.Capability != "" || c.rec.MCPToken != "" {
		c.update(func(rec *Record) { rec.Capability = ""; rec.forgetMCP() })
	}
	c.clearReplay()
	c.wrapHold = false
	c.r.signalMigrationReplaySettled(c)
}

func (c *conv) queuedPiCut() piReattachedCut {
	pc, req := c.rec.PendingCompaction, c.compactPending
	if c.frozenCut() || c.compactCutAttributor() == nil || !c.rec.TurnOpen || c.rec.TurnStartedAt == 0 || c.interruptAsked ||
		pc == nil || pc.Stage != compactStageQueued || !pc.Resume || pc.AfterSeq < c.rec.TurnStartSeq ||
		req == nil || !req.resume || req.selfQueued {
		return piReattachedCut{}
	}
	return piReattachedCut{request: req, afterSeq: pc.AfterSeq}
}

// A recoverer with native turn evidence can invalidate a queued cut when
// the process starts a newer turn while the original task is still open.
type compactCutRecoverer interface {
	matchesCompactCut(req *compactRequest, afterSeq uint64) bool
	recoveryTurn(startedAt int64) (string, Event, []string, error)
}

func (c *conv) restoredCompactCut() *compactRequest {
	cut := c.queuedPiCut()
	if p, ok := controlsFor(c.proc).recovery.(compactCutRecoverer); ok && !p.matchesCompactCut(cut.request, cut.afterSeq) {
		return nil
	}
	return cut.request
}

func (c *conv) probeWorkerRecovery() {
	p := controlsFor(c.proc).recovery
	if p == nil {
		c.recoveryFailed("the held process cannot reconcile RPC messages")
		return
	}
	proc, startedAt, startSeq := c.proc, c.rec.TurnStartedAt, c.rec.TurnStartSeq
	req := c.compactCut.recovered
	if c.compactCutAttributor() != nil && req != c.restoredCompactCut() {
		req = nil
	}
	c.wrapTurnSeen = false
	go func() {
		running, err := p.TurnRunning()
		var message string
		var end Event
		var taken []string
		if err == nil && !running {
			if native, ok := p.(compactCutRecoverer); ok {
				message, end, taken, err = native.recoveryTurn(startedAt)
			} else {
				message, end.TurnError, taken, err = p.recoveryReply(startedAt)
			}
		}
		c.do(func() {
			a := c.compactCutAttributor()
			if c.proc != proc || !c.wrapHold || c.wrapTurnSeen ||
				a != nil && (c.rec.TurnStartedAt != startedAt || c.rec.TurnStartSeq != startSeq || !c.rec.TurnOpen) {
				return
			}
			if err != nil {
				c.recoveryFailed(err.Error())
				return
			}
			if running {
				return
			}
			for _, text := range taken {
				c.steerTaken(text, false)
			}
			// The idle RPC state and saved messages replace acknowledgements
			// lost from the bounded ring; unsteer clears any untaken queue.
			c.steerAnswers = c.steerSeq
			c.update(func(rec *Record) { rec.SteerAnswers = c.steerAnswers })
			c.reply = message
			c.wrapHold = false
			terminalErr := c.replayTurnError
			c.clearReplayTurn()
			if a != nil {
				matched := req != nil && req == c.compactCut.recovered && req == c.restoredCompactCut()
				if !matched {
					c.compactCut.recovered = nil
				}
				// Cancellation can arrive during either RPC. It acknowledges
				// an abort independently, but never restores a continuation.
				if a.ownsCompactAbort(end.TurnError, c.interruptAsked, matched) {
					end.TurnReason, end.TurnError = wslive.TurnAborted, ""
				}
				// A saved abort cannot erase an actual terminal failure.
				if end.TurnError == "" && terminalErr != "" && !a.ownsCompactAbort(terminalErr, c.interruptAsked, matched) {
					end.TurnReason, end.TurnError = "", terminalErr
				}
				c.interruptAsked = false
				c.summaryReason = end.TurnReason
				defer func() { c.summaryReason = "" }()
			}
			c.endTurn(end.TurnError, false)
		})
	}()
}

// probeWrapHold asks a harness that can tell (turnProber) whether a turn
// runs, so a rejoin's hold does not wait for a turn end an idle harness
// never sends. The ask runs off the loop, whose events it may wait behind;
// its answer comes back to the loop (wrapProbed). An open Codex worker turn
// needs more than that answer and is read instead.
func (c *conv) probeWrapHold() {
	if c.codexRecovering() && !(c.proc == nil && c.spawning) {
		c.readCodexTurn()
		return
	}
	if c.proc == nil {
		// A stale callback or an attach still being admitted must not settle
		// an unrelated conversation. Only this held, non-spawning path has a
		// process-less replay turn to close.
		if !c.wrapHold || c.spawning {
			return
		}
		c.wrapHold = false
		c.endTurn("", false)
		return
	}
	tp := controlsFor(c.proc).turns
	if tp == nil {
		return
	}
	proc := c.proc
	c.wrapTurnSeen = false
	go func() {
		running, err := tp.TurnRunning()
		c.do(func() { c.wrapProbed(proc, running, err) })
	}()
}

// wrapProbed takes the harness's answer to probeWrapHold. An idle answer
// ends the held turn as the harness's own turn end would, submitting what
// waited; unless the hold ended already, the process is another, or a turn
// started since the ask (its start may follow the answer on the stream,
// and its end releases the hold). A running answer, or an ask that failed,
// keeps the hold until the harness ends a turn.
func (c *conv) wrapProbed(proc Process, running bool, err error) {
	if c.closedMirror.Load() || proc != c.proc || !c.wrapHold {
		return
	}
	switch {
	case err != nil:
		fmt.Fprintf(c.r.opts.Log, "agent %s: ask the harness whether a turn runs: %v; the turn stays taken as running until the harness ends one\n", c.rec.ReplyID, err)
	case running:
		fmt.Fprintf(c.r.opts.Log, "agent %s: the harness reports a turn running; input waits for its end\n", c.rec.ReplyID)
	case c.wrapTurnSeen:
		fmt.Fprintf(c.r.opts.Log, "agent %s: the harness reports no turn running, but one started since; input waits for its end\n", c.rec.ReplyID)
	default:
		if owner, ok := proc.(recoveryStreamSettlementOwner); ok && owner.recoveryStreamOwnsSettlement() {
			// Codex's thread/read response is mapped on this same FIFO stream;
			// its recovered reply and TurnEnd own settlement. The RPC waiter
			// callback may run before or after those mapped events are handled.
			return
		}
		fmt.Fprintf(c.r.opts.Log, "agent %s: the harness reports no turn running; the held turn ends\n", c.rec.ReplyID)
		c.endTurn("", false)
	}
}

// lineEnd records that every event of holder record seq is applied. The
// sequence reaches the record at once when the line wrote a conversation
// entry, so a replay after a daemon restart does not write it again.
func (c *conv) lineEnd(seq uint64) {
	if seq <= c.seq {
		return
	}
	c.seq, c.seqDirty = seq, true
	if c.holderIdleLine == seq {
		c.holderIdleLine = 0
		c.persistHolderIdle()
	} else if c.live.ringDirty {
		c.persistSeq()
	}
}

func (c *conv) persistHolderIdle() {
	if c.seq == 0 || c.rec.HolderID == "" {
		return
	}
	c.seqDirty, c.live.ringDirty = false, false
	c.update(func(rec *Record) {
		rec.HolderSeq = max(rec.HolderSeq, c.seq)
		rec.HolderIdleSeq, rec.HolderIdleSends = c.seq, rec.Sends
	})
}

func (c *conv) persistSeq() {
	if !c.seqDirty || c.pendingSettlement != nil {
		return
	}
	c.seqDirty, c.live.ringDirty = false, false
	if c.r.meta != nil && !c.r.durableProcess(c.rec.Backend) {
		c.wmu.Lock()
		defer c.wmu.Unlock()
		c.mu.Lock()
		c.rec.HolderSeq = c.seq
		id, holderID, seq := c.rec.ReplyID, c.rec.HolderID, c.seq
		c.mu.Unlock()
		if holderID != "" && !c.recordDirty {
			err := c.r.persistSQLiteHolderSeq(id, holderID, seq)
			if err == nil || errors.Is(err, wsmeta.ErrStaleHolder) {
				return
			}
			if !errors.Is(err, wsmeta.ErrNoRecord) {
				c.seqDirty = true
				fmt.Fprintf(c.r.opts.Log, "agent %s: holder cursor write: %v\n", id, err)
				return
			}
		}
		c.persistRecord()
		return
	}
	c.update(func(rec *Record) { rec.HolderSeq = c.seq })
}

// heldNativeAutoBinding reports that rec binds this conversation's holder to a
// native-auto launch on a backend whose classifier this daemon understands.
func (c *conv) heldNativeAutoBinding(rec Record) bool {
	return rec.heldNativeAuto() && c.r.supportsNativeClassification(rec.Backend)
}

// markReattachedNativeAuto records that the held process runs native auto and
// pins the escalation generation to the current process.
func (c *conv) markReattachedNativeAuto() {
	c.setStatus(func() { c.launchedNativeAuto = true; c.reattachedNativeAuto = true })
	if c.r.escalations != nil {
		c.r.escalations.SetChildGeneration(c.rec.ReplyID, c.procGen)
	}
}
