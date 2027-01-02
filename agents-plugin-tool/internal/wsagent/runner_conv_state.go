package wsagent

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

type heldKind struct {
	message      bool
	exec         bool
	genuineSteer bool
}

// refreshHeld reads only this conversation's inbox, never a global listing.
// It lists the inbox on every call, since another process may add or claim
// an entry, but opens only names it has not read yet: a held entry file is
// never rewritten (wsinbox.ReadHeld), so a known name's kind stays valid.
// The count is what wsinbox.Held would return: readable non-interrupt
// entries. An unreadable entry is not remembered and is retried next time.
func (c *conv) refreshHeld() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.r.opts.stateInboxRead != nil {
		c.r.opts.stateInboxRead(c.rec.ReplyID)
	}
	names, err := wsinbox.Names(c.inbox)
	if err != nil {
		return
	}
	kinds := make(map[string]heldKind, len(names))
	held, heldExec := 0, 0
	for _, name := range names {
		kind, known := c.heldKinds[name]
		if !known {
			entry, err := wsinbox.ReadHeld(c.inbox, name)
			if err != nil {
				continue
			}
			// A crash may have published a forward before signaling the
			// processless Lead. Reuse the initial held read, preserving
			// lazy startup for unrelated user messages.
			if len(entry.Parts) > 0 && c.rec.topLevelInteractiveLead() && !c.r.startupReady() &&
				strings.HasPrefix(entry.Parts[len(entry.Parts)-1], "[sidecar-pre "+(wsinbox.Record{Name: name}).ID()+" ") {
				c.routerRecovery = true
			}
			_, exec := entry.ExecNotice()
			kind = heldKind{message: !entry.Interrupt, exec: exec, genuineSteer: entry.Steer && entry.Command == nil && entry.EventID == "" && entry.Cron == nil && !entry.SystemNotice}
		}
		kinds[name] = kind
		if kind.message {
			held++
		}
		if kind.exec {
			heldExec++
		}
	}
	c.heldKinds, c.held, c.heldExec = kinds, held, heldExec
}

func countExecNotices(recs []wsinbox.Record) int {
	n := 0
	for _, rec := range recs {
		if _, ok := rec.Entry.ExecNotice(); ok {
			n++
		}
	}
	return n
}

func (c *conv) syncHeldSnapshotLocked(recs []wsinbox.Record) {
	c.held = len(recs)
	c.heldExec = countExecNotices(recs)
	// Authoritative reads also discard classifications of consumed names.
	c.heldKinds = make(map[string]heldKind, len(recs))
	for _, rec := range recs {
		entry := rec.Entry
		_, exec := entry.ExecNotice()
		c.heldKinds[rec.Name] = heldKind{message: !entry.Interrupt, exec: exec, genuineSteer: entry.Steer && entry.Command == nil && entry.EventID == "" && entry.Cron == nil && !entry.SystemNotice}
	}
}

func (c *conv) consumeHeldRecordsLocked(recs []wsinbox.Record) {
	c.held = max(0, c.held-len(recs))
	c.heldExec = max(0, c.heldExec-countExecNotices(recs))
	if c.heldKinds != nil {
		for _, rec := range recs {
			delete(c.heldKinds, rec.Name)
		}
	}
}

// companionChoiceReadback holds only immutable selection values, never pointers
// into the provisional record or its process state.
type companionChoiceReadback struct {
	profile, backend, model, provider, effort, tier, tierBundle, tierBundleTier string
}

func (c *conv) state() State { return c.stateWithKeyCheck(true) }

func (c *conv) memoryState() State { return c.stateWithKeyCheck(false) }

// spawnProjectionState snapshots only the fields read by seedSpawnRows and
// SpawnAgentEvents under c.mu, skipping unrelated clones (access lists,
// capability grants, approvals, maps). Returned pointer/slice fields alias
// conv-owned immutable values and must be treated as strictly read-only.
func (c *conv) spawnProjectionState() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := State{
		ID:                c.rec.ReplyID,
		Backend:           c.rec.Backend,
		Model:             c.rec.Model,
		Effort:            c.rec.Effort,
		Label:             c.rec.Label,
		Tier:              c.rec.Tier,
		TierBundle:        c.rec.TierBundle,
		TierBundleTier:    c.rec.bundleTier(),
		ActiveMs:          c.rec.ActiveMs,
		LastTurnStartedAt: c.rec.LastTurnStartedAt,
		Parent:            c.rec.Parent,
		Status:            StatusIdle,
	}
	if c.turn {
		st.Status = StatusRunning
		if !c.closed && c.rec.Parent != nil && c.rec.TurnOpen {
			st.TurnStartedAt = c.rec.TurnStartedAt
		}
	}
	if c.rec.Parent != nil && !c.closed {
		st.ActivityStartedAt = c.rec.ActivityStartedAt
	}
	if c.closed {
		st.Status = StatusClosed
		if c.rec.ClosedAt == "" && c.rec.handedOff() {
			st.Status = StatusHandedOff
		}
	}
	if !c.closed && c.r != nil {
		st.WakeBlocked = c.releasedLocked() != "" || c.r.deadBindingRefusal(c.rec, "") != nil
		st.LiveExec = c.r.observedExecLive(c.rec.ReplyID) > 0
	}
	st.Process = c.proc != nil
	// Keep the lock-free tree projection honest for callers that set
	// proc under mu without a setStatus sync.
	c.procMirror.Store(c.proc != nil && !c.closed)
	st.Holding = c.holding && !c.closed
	st.HoldingShell = st.Holding && c.holdingShell
	st.Held = c.held + len(c.rec.Mail) + len(c.rec.Queued) + len(c.rec.Reports)
	st.Error = c.lastErr
	if c.unrequestedCmdWarn != "" {
		st.Error = appendDiagnostic(st.Error, c.unrequestedCmdWarn)
	}
	st.ContextTokens = c.contextTokens
	st.ContextWindow, st.ContextCompaction = c.contextWindow, c.contextCompaction
	if pi, ok := c.proc.(*pirpcProcess); ok && !c.closed {
		if selected := pi.m.selection.Load(); selected != nil {
			if selected.window != st.ContextWindow {
				st.ContextWindow, st.ContextCompaction = selected.window, nil
			}
		}
	}
	st.Compacting, st.Compactions, st.CompactOrigin = c.cmpActive && !c.closed, c.cmpCount, c.cmpLast
	st.CompactionWarnings = c.cmpWarn
	st.Observed = c.observed
	st.Observations = c.observations
	st.Batches = c.batches
	if c.turn && !c.closed {
		st.OutputTps = c.outputTps
	}
	st.BackgroundTasks = c.bgTasks
	if c.rec.Lead && c.r != nil {
		st = c.r.permissionState(st, c.rec, c.dir)
	}
	if accepted := c.pendingCompanionChoice; accepted != nil {
		st.Backend = accepted.backend
		st.Model, st.Effort = accepted.model, accepted.effort
		st.Tier, st.TierBundle, st.TierBundleTier = accepted.tier, accepted.tierBundle, accepted.tierBundleTier
	}
	return st
}

func (c *conv) wsKey() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rec.WSKey
}

func (c *conv) compactionWarnings() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cmpWarn
}

func (c *conv) stateWithKeyCheck(checkKey bool) State {
	c.mu.Lock()
	replyID := c.rec.ReplyID
	isChild := c.r.isChildRecord(c.rec)
	st := closedState(c.rec)
	if c.rec.Lead && c.rec.CompanionRole == "" {
		st.WhiteboardOnlyRev = c.wbOnlyRev
	}
	if c.rec.topLevelInteractiveLead() && !isChild {
		st.UserMessagePreRouterRev = c.userMessagePreRouterRev
	} else {
		st.UserMessagePreRouter = false
	}
	if c.previousBoardMode != nil {
		st.WhiteboardSidecar = *c.previousBoardMode
	}
	st.Status, st.ClosedAt = StatusIdle, ""
	if c.turn {
		st.Status = StatusRunning
		if !c.closed && c.rec.Parent != nil && c.rec.TurnOpen {
			st.TurnStartedAt = c.rec.TurnStartedAt
		}
	}
	if c.rec.Parent != nil && !c.closed {
		// The open union segment (own turn or a child/exec/background wait)
		// rides the live state independently of the turn-only timestamp.
		st.ActivityStartedAt = c.rec.ActivityStartedAt
	} else {
		// Coherent with closedState's true-terminal guard: a closed conv
		// (or a lead, which never opens a segment) carries no open start,
		// even though the closedState base may have populated one.
		st.ActivityStartedAt = 0
	}
	if c.closed {
		st.Status, st.ClosedAt = StatusClosed, c.rec.ClosedAt
		if c.rec.ClosedAt == "" && c.rec.handedOff() {
			st.Status, st.HandedOffAt = StatusHandedOff, c.rec.HandedOffAt
			st.ResumeCommand = c.r.resumeCommand(c.rec, c.dir)
		}
	}
	st.WakeBlocked = !c.closed && (c.releasedLocked() != "" || c.r.deadBindingRefusal(c.rec, "") != nil)
	st.Process = c.proc != nil
	// Keep the lock-free tree projection honest for callers that set
	// proc under mu without a setStatus sync.
	c.procMirror.Store(c.proc != nil && !c.closed)
	st.CredentialStale = c.credentialStaleLocked()
	st.AuthRefreshQueued = !c.closed && c.proc != nil && c.authRefreshQueued && c.r.credSlotEligible(c.rec.Backend)
	st.LiveExec = !c.closed && c.r.observedExecLive(c.rec.ReplyID) > 0
	if c.proc != nil && !c.closed {
		st.HarnessInstructions = c.r.harnessInstructionsStatus(c.rec)
	}
	st.ExtChatAccess = slices.Clone(c.rec.ExtChatAccess)
	if c.proc != nil && !c.closed {
		st.ExtChatAccessEffective = slices.Clone(c.extChatAccessEffective)
	} else {
		st.ExtChatAccessEffective = slices.Clone(c.rec.ExtChatAccess)
	}
	if c.rec.Lead && c.rec.Parent == nil {
		st.CurlSlotGrants = slices.Clone(c.rec.CurlSlotGrants)
		st.ComputerUseAccess = c.rec.ComputerUseAccess
		st.ComputerUseAccessEffective = c.rec.ComputerUseAccess
		st.ComputerUseRemoteAccess, st.ComputerUseRemoteProfile = c.rec.computerUseRemote()
		st.ComputerUseRemoteAccessEffective = st.ComputerUseRemoteAccess
		if c.proc != nil && !c.closed {
			st.ComputerUseAccessEffective = c.computerUseAccessEffective
			st.ComputerUseRemoteAccessEffective = c.computerUseRemoteAccessEffective
		}
	}
	st.ConvHistoryAccess = c.rec.ConvHistoryAccess
	if c.proc != nil {
		st.ConvHistoryAccessEffective = c.convHistoryAccessEffective
	} else {
		st.ConvHistoryAccessEffective = c.rec.ConvHistoryAccess
	}
	selfSafe := c.safeStopSelfLocked()
	st.Holding = c.holding && !c.closed
	st.HoldingShell = st.Holding && c.holdingShell
	st.Hidden = c.hidden
	if c.rec.Lead && !c.closed {
		st.Lifecycle = wsdashboard.SessionAsleep
		if c.hidden {
			st.Lifecycle = wsdashboard.SessionArchived
		} else if c.proc != nil {
			st.Lifecycle = wsdashboard.SessionActiveOn
		}
	} else if c.childWaitingLocked() {
		st.Lifecycle = wsdashboard.SessionChildWaiting
	}
	st.Held = c.held + len(c.rec.Mail) + len(c.rec.Queued) + len(c.rec.Reports)
	st.Error = c.lastErr
	if c.unrequestedCmdWarn != "" {
		st.Error = appendDiagnostic(st.Error, c.unrequestedCmdWarn)
	}
	if c.rejoinKeyPending && checkKey {
		if err := ensureLeadWithLaunchCwd(c.r.opts.LeadKeys, c.rec.Root, c.rec.WSKey, distinctLaunchCwd(c.rec.Root, c.rec.Cwd)); err != nil {
			st.Error = appendDiagnostic(st.Error, "rejoin ws session key (advisory): "+err.Error())
		} else {
			c.rejoinKeyPending = false
		}
	}
	st.ContextTokens = c.contextTokens
	st.ContextWindow, st.ContextCompaction = c.contextWindow, cloneUsageCompaction(c.contextCompaction)
	if pi, ok := c.proc.(*pirpcProcess); ok && !c.closed {
		if selected := pi.m.selection.Load(); selected != nil {
			if selected.window != st.ContextWindow {
				st.ContextWindow, st.ContextCompaction = selected.window, nil
			}
			if selected.warning.Source != "" {
				warning := selected.warning
				st.ModelMetadataWarning = &warning
			}
		}
	}
	st.Compacting, st.Compactions, st.CompactOrigin = c.cmpActive && !c.closed, c.cmpCount, c.cmpLast
	st.CompactionWarnings = c.cmpWarn
	// The resident launch-pin cache replaces the closedState base's
	// agreed pair; it is settled only at cold boundaries
	// (workflow_mode_state.go), never resolved here.
	st.WorkflowModeApplied = c.workflowMode.applied
	st.WorkflowModeEffective = c.workflowMode.effective
	st.WorkflowModeStale = c.workflowMode.stale && !c.closed
	st.WorkflowModeFallback = c.workflowMode.fallback
	st.WorkflowModeWorkspace = c.workflowMode.workspace
	st.WorkflowModePlainFolder = c.workflowMode.plainFolder
	st.WorkflowModeSessionOverride = c.workflowMode.ownMode
	st.WorkflowPreferSubagent = c.workflowMode.posture
	st.WorkflowPreferSubagentWorkspace = c.workflowMode.postureWorkspace
	st.WorkflowPreferSubagentSessionOverride = c.workflowMode.ownPosture
	if c.observed != nil {
		observed := *c.observed
		st.Observed = &observed
	}
	st.Observations = append([]wslive.ModelObservation(nil), c.observations...)
	st.Batches = c.batches
	if c.turn && !c.closed {
		st.OutputTps = c.outputTps
	}
	st.BackgroundTasks = c.bgTasks
	st.Background, st.Monitors = copyCount(c.background), copyCount(c.monitors)
	if c.rec.Lead {
		st.ActiveMode, st.ActionNeeded = c.activeMode, c.actionNeeded
		st.DashboardControlAccess = c.rec.DashboardControlAccess
		if c.proc != nil && !c.closed {
			st.DashboardControlAccessEffective = c.dashboardControlEffective
		} else {
			st.DashboardControlAccessEffective = c.rec.DashboardControlAccess
		}
		st.Approvals = append([]ApprovalRequest(nil), c.approvals...)
		if c.failure != nil {
			f := *c.failure
			st.Failure = &f
		}
		st.QuotaContinuation = cloneQuotaContinuation(c.rec.QuotaContinuation)
		st.MCPBroken = slices.Clone(c.mcpBroken)
	}
	if c.caps != nil {
		caps := c.caps.clone()
		st.Capabilities = &caps
	}
	if !c.rec.Lead {
		if c.silent == nil {
			st.CapabilityGrants = c.r.grantViews(c.rec, c.dir)
		}
		st.PermissionLevel = c.workerPermissionLevel
		st.PermissionSource = c.workerPermissionSource
		if st.PermissionLevel != "" {
			st.PermissionEnforcement = c.r.permissionPolicy(c.rec.Backend).quality(st.PermissionLevel, "")
		}
	}
	st.IsChild = isChild
	if c.rec.Lead {
		st = c.r.permissionState(st, c.rec, c.dir)
	}
	if accepted := c.pendingCompanionChoice; accepted != nil {
		st.Profile, st.Backend = accepted.profile, accepted.backend
		st.Model, st.Provider, st.Effort = accepted.model, accepted.provider, accepted.effort
		st.Tier, st.TierBundle, st.TierBundleTier = accepted.tier, accepted.tierBundle, accepted.tierBundleTier
	}
	c.mu.Unlock()
	if c.r.escalations != nil && st.Parent == nil && st.Lead {
		st.Approvals = append(st.Approvals, c.r.escalations.PendingForRoot(st.ID)...)
	}
	if c.effectiveApprovalStrategy() == ApprovalStrategyNativeAuto {
		st.ApprovalStrategyEffective = ApprovalStrategyNativeAuto
	}
	st.SafeStop = selfSafe
	// Memory-only tree projection, computed after c.mu is released:
	// hasLiveTree takes r.mu and per-conversation mirrors only.
	st.HasLiveTree = c.r.hasLiveTree(replyID)
	return st
}

func (c *conv) record() Record {
	c.mu.Lock()
	defer c.mu.Unlock()
	rec := c.rec
	rec.PendingCompaction = clonePendingCompaction(rec.PendingCompaction)
	rec.ExtChatAccess = slices.Clone(rec.ExtChatAccess)
	rec.MCPExtChatAccess = slices.Clone(rec.MCPExtChatAccess)
	rec.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
	return rec
}

// update changes the record under mu and persists it; wmu keeps the
// writes in the order of the changes.
func (c *conv) update(fn func(rec *Record)) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	fn(&c.rec)
	c.syncStateLocked()
	c.mu.Unlock()
	if c.deferRecordPersist {
		c.recordDirty = true
		return nil
	}
	return c.persistRecord()
}

// writeRecord persists rec via the test hook (when set) and runner store.
// Caller holds wmu.
func (c *conv) writeRecord(rec Record) error {
	if rec.cloneStaged || c.silent != nil {
		return nil
	}
	if pc := rec.PendingCompaction; pc != nil && pc.RotatedAfterSends != nil && rec.Sends > *pc.RotatedAfterSends &&
		(rec.Lead && pc.Stage == compactStageQueued && c.r != nil && !c.r.durableProcess(rec.Backend) ||
			rec.UnansweredInputs != nil && pc.Resume || pc.Recovery != nil) {
		// Held sends increment rec.Sends without starting a new turn, so flushing
		// this private copy refreshes RotatedAfterSends to rec.Sends without mutating
		// shared PendingCompaction pointers; boot only drops stale older-daemon turns.
		sends := rec.Sends
		cp := clonePendingCompaction(rec.PendingCompaction)
		cp.RotatedAfterSends = &sends
		rec.PendingCompaction = cp
	}
	if c.onPersistRecord != nil {
		if err := c.onPersistRecord(rec); err != nil {
			if c.r != nil && c.r.opts.Log != nil {
				fmt.Fprintf(c.r.opts.Log, "agent %s: record write: %v\n", rec.ReplyID, err)
			}
			return err
		}
	}
	err := c.r.persistAgentRecord(c.dir, rec)
	if err != nil && c.r != nil && c.r.opts.Log != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: record write: %v\n", rec.ReplyID, err)
	}
	return err
}

// persistRecord requires wmu, so an immediate write also flushes deferred sends
// without letting an older copy overwrite a newer change.
func (c *conv) persistRecord() error {
	if c.deferRecordPersist {
		c.recordDirty = true
		return nil
	}
	err := c.writeRecord(c.record())
	c.recordDirty = err != nil
	return err
}

func (c *conv) flushRecord() {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.recordDirty {
		c.persistRecord()
	}
}

func (c *conv) setStatus(fn func()) {
	c.mu.Lock()
	fn()
	if !c.turn {
		c.turnGenPrepared = false
	}
	c.syncStateLocked()
	c.mu.Unlock()
}

// writeRegistration writes the conversation's row and reports whether it
// did. A lead's row may have been taken by a terminal login (the session
// then is that harness's), so its write is one step with the check that
// the row is still the daemon's (lockRow): a row found taken is left as it
// is.
func (c *conv) writeRegistration() bool {
	rec := c.record()
	if rec.cloneStaged || c.silent != nil {
		return false
	}
	var previousRow *wsdashboard.Registration
	if rec.Lead {
		unlock, previous, ok := c.lockRowRead()
		if !ok {
			return false
		}
		defer unlock()
		if previous != nil {
			previousRow = previous
		}
	}
	// Take the timestamp after the lead's row lock. A heartbeat sweep that won
	// the flock first therefore cannot be rolled back by this full-row write.
	now := c.r.opts.Now()
	reg := registration(rec, now)
	// WriteRegistration normalizes this default before persisting it.
	reg.SchemaVersion = 1
	if rec.Lead {
		reg.HostStopped = rec.HostPID == 0 && !c.spawning
		// The holder manager writes the last exit independently of the
		// runner's heartbeat; a regenerated row must not discard it.
		if previousRow != nil {
			reg.HostExitCode = previousRow.HostExitCode
			reg.HostExitSignal = previousRow.HostExitSignal
			reg.HostExitReason = previousRow.HostExitReason
			reg.HostStoppedAt = previousRow.HostStoppedAt
		}
	}
	// Reuse only the row already read under the lead's ownership lock, not
	// process-local evidence: a spawn needs a real reservation on disk.
	if previousRow != nil {
		previous := *previousRow
		previous.HeartbeatAt = reg.HeartbeatAt
		if previous == reg {
			c.setLastRow(reg)
			return true // no semantic change: nothing to write or announce
		}
	} else if last, ok := c.lastRow(); ok && !rec.Lead {
		last.HeartbeatAt = reg.HeartbeatAt
		if last == reg {
			return true
		}
	}
	err := wsdashboard.WriteRegistration(c.r.opts.Dir, reg)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: registration write: %v\n", rec.ReplyID, err)
		return false
	}
	c.setLastReg(now)
	c.setLastRow(reg)
	c.r.notify(rec.ReplyID, rec.Root)
	return true
}

// lastRow is the row this conversation last wrote or found equal on disk; a
// write of a row equal to it (heartbeat aside) is skipped.
func (c *conv) lastRow() (wsdashboard.Registration, bool) {
	c.regMu.Lock()
	defer c.regMu.Unlock()
	return c.lastWritten, c.haveWritten
}

func (c *conv) setLastRow(reg wsdashboard.Registration) {
	// A child can stop or be replaced without the shard PID changing.
	if proof := c.ownerProof.Load(); proof != nil && !proof.matches(reg) {
		c.ownerProof.CompareAndSwap(proof, nil)
	}
	c.regMu.Lock()
	c.lastWritten, c.haveWritten = reg, true
	c.regMu.Unlock()
}

func (c *conv) isForeign() bool { return c.foreignRow.Load() }

func (c *conv) markForeign() { c.foreignRow.Store(true) }

func (c *conv) lastRegAt() time.Time {
	c.regMu.Lock()
	defer c.regMu.Unlock()
	return c.lastReg
}

func (c *conv) setLastReg(now time.Time) {
	c.regMu.Lock()
	c.lastReg = now
	c.regMu.Unlock()
}

func (c *conv) regDue(now time.Time) bool {
	return now.Sub(c.lastRegAt()) >= wsdashboard.HeartbeatInterval
}

// rowForeign reports whether a session's row, as read, is no longer the
// daemon's: it exists and is neither a hosted nor an agent row. A terminal
// harness that logged in with the session's key while no process of the
// daemon's ran rewrote it (a hand to the terminal). A missing or unreadable
// row is the daemon's to write.
func rowForeign(dir, replyID string) bool {
	return isForeignRow(wsdashboard.ReadRegistration(dir, replyID))
}

// isForeignRow is rowForeign's test of a row as read.
func isForeignRow(row wsdashboard.Registration, err error) bool {
	// An agent row is no terminal's either, since a terminal login never
	// writes Agent: a daemon of a release that knew no hosted lead served
	// the session as an agent conversation while it ran, and its row is
	// the daemon's to take back.
	return err == nil && !row.Hosted && !row.Agent
}

// lockRow takes a lead session's row lock and checks the row is still the
// daemon's: the step every row write, mail claim, and spawn is guarded by.
// It returns the lock's release and true to go on. False means nothing may
// be done now: the row is a terminal harness's (foreignRow is set, and the
// loop lets the session go), or the lock could not be taken (logged; the
// caller's next try asks again).
func (c *conv) lockRow() (unlock func(), ok bool) {
	unlock, _, ok = c.lockRowRead()
	return unlock, ok
}

// lockRowRead is lockRow that also returns the row it checked under the
// lock (nil when missing or unreadable), so a caller that needs the row
// reads it once per lock: the live writer takes this lock for every ring
// and snapshot write (lockSummaryWriter).
func (c *conv) lockRowRead() (unlock func(), row *wsdashboard.Registration, ok bool) {
	if c.isForeign() {
		return nil, nil, false
	}
	flockUnlock, err := wsdashboard.LockRegistration(c.r.opts.Dir, c.rec.ReplyID)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %v\n", c.rec.ReplyID, err)
		return nil, nil, false
	}
	c.rowHeld.Add(1)
	c.rowReads.Add(1)
	unlock = func() {
		c.rowHeld.Add(-1)
		flockUnlock()
	}
	read, err := wsdashboard.ReadRegistration(c.r.opts.Dir, c.rec.ReplyID)
	if isForeignRow(read, err) {
		c.markForeign()
		unlock()
		return nil, nil, false
	}
	if err == nil {
		row = &read
	}
	return unlock, row, true
}

// checkRow reads a lead session's row between its own writes, without the
// lock, so a hand to the terminal shows within a heartbeat. Nothing is
// decided on this read alone: every guarded step checks again under the
// lock, and the row leaves the daemon only through a terminal login, which
// never gives it back.
func (c *conv) checkRow() {
	if !c.rec.Lead || c.isForeign() {
		return
	}
	// One stat, not a read: the daemon owns the row and writes it only on a
	// change it records (setRowStamp). A different mtime or size means another
	// writer (a terminal login) replaced it, and only then is it read.
	path := wsdashboard.RegistrationPath(c.r.opts.Dir, c.rec.ReplyID)
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	stamp := rowStamp{mod: info.ModTime().UnixNano(), size: info.Size()}
	c.regMu.Lock()
	known, same := c.rowStampSet, c.rowStampV == stamp
	c.regMu.Unlock()
	if known && same {
		return
	}
	if rowForeign(c.r.opts.Dir, c.rec.ReplyID) {
		c.markForeign()
		return
	}
	c.regMu.Lock()
	c.rowStampSet, c.rowStampV = true, stamp
	c.regMu.Unlock()
}

type rowStamp struct {
	mod  int64
	size int64
}

// release lets a lead session go to the terminal harness that took its
// row: the process and its holder end (the login was accepted only with no
// live process), mail claimed and not delivered goes back to the session's
// mailbox, held dashboard messages are dropped as a close drops them, and
// the record becomes a handed-off one, which no daemon start serves again.
// The row is the terminal's: nothing here writes it. The loop ends after
// (settle), which stops the mail watch.
//
// Finalization is deferred while the holder the record names is not yet
// retired: before the first holder scan completes, or when the scan's
// inventory is still incomplete (retireHolder then refuses with
// ErrUnknownHolderIncomplete, possibly wrapped). Publishing HandedOffAt
// with HolderID still set would strand the holder identity the next
// daemon must clear, so the loop keeps the session unfinalized
// (releasePending) and retries on scan completion and each heartbeat;
// settle sees it neither closed nor handed off and the loop lives on.
// The deferral never blocks: a startup loop that waited here for the
// scan would stall the c.do barriers that precede the scan's launch.
func (c *conv) release() {
	c.requestStop("")
	if c.rec.HolderID != "" && !c.r.scanDone() {
		c.releasePending = true
		return
	}
	if err := c.retireHolder(); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %v\n", c.rec.ReplyID, err)
		if c.rec.HolderID != "" {
			// Incomplete retirement: ErrUnknownHolderIncomplete
			// (bare, or wrapped by the holder stop path) when the
			// scan has not run or its inventory is still incomplete,
			// or a holder that could not be ended. HandedOffAt is
			// published only once HolderID is cleared; the loop
			// retries on scan completion and each heartbeat.
			c.releasePending = true
			return
		}
	}
	c.releasePending = false
	mail := c.rec.Mail
	if len(mail) > 0 && c.r.opts.Mail != nil {
		if err := c.r.opts.Mail.Return(c.rec.Root, c.rec.WSKey, mail); err != nil {
			// Kept in the record: a later takeover delivers it.
			fmt.Fprintf(c.r.opts.Log, "agent %s: return claimed mail: %v\n", c.rec.ReplyID, err)
		} else {
			mail = nil
		}
	}
	c.stopQuotaTimer()
	// Mail the debounce leaves in the mailbox is the terminal's to claim.
	c.stopMailDebounce()
	c.update(func(rec *Record) {
		rec.HandedOffAt = c.r.opts.Now().UTC().Format(time.RFC3339)
		rec.Mail = mail
		rec.QuotaContinuation = nil
		rec.PendingCompaction, rec.UnansweredInputs = nil, nil
		rec.PendingRestoreID = ""
		c.closed = true
	})
	c.syncHost(false)
	c.dropHeld()
	c.live.setAdapter("")
	rec := c.record()
	st := c.memoryState()
	c.r.mu.Lock()
	if c.r.removeResidentLocked(c, rec) {
		if c.r.escalations != nil {
			c.r.escalations.forgetRoot(rec.ReplyID)
		}
		c.r.liveOwners.CompareAndDelete(rec.ReplyID, c)
	}
	c.r.storeHydratedClosedLocked(rec, st)
	c.r.setClosedCommandsLocked(rec.ReplyID, c.offeredCommands, len(c.offeredCommands) > 0)
	c.r.mu.Unlock()
	c.r.pruneClosedBase()
	fmt.Fprintf(c.r.opts.Log, "agent %s: handed to a terminal session\n", rec.ReplyID)
	c.r.notify(rec.ReplyID, rec.Root)
}

// dropHeld drops the dashboard messages held for a conversation that takes
// no more turns, the ones drained and still queued, and its pending
// interrupt requests.
func (c *conv) dropHeld() []wsinbox.Record {
	if len(c.rec.Queued) > 0 {
		c.update(func(rec *Record) { rec.Queued = nil })
	}
	removed := 0
	var dropped []wsinbox.Record
	if held, err := wsinbox.Held(c.inbox); err == nil {
		for _, rec := range held {
			if _, err := wsinbox.Cancel(c.inbox, rec.Name); err == nil {
				removed++
				dropped = append(dropped, rec)
			}
		}
		c.cutoverInstructionLeft(dropped)
	}
	c.inboxMutated(removed)
	_, _ = wsinbox.DrainInterrupt(c.inbox)
	c.setStatus(func() { c.held, c.heldExec, c.heldKinds = 0, 0, nil })
	return dropped
}

// apply applies a wslive event and tells the daemon when it wrote. quiet
// (a replayed holder record) applies it to the state alone.
func (c *conv) apply(ev wslive.Event, quiet ...bool) {
	replayed := len(quiet) > 0 && quiet[0]
	c.applyMode(ev, replayed, false, false)
}

// applyRAM is apply publishing to the live slot alone (liveWriter.applyRAM):
// no file is touched, and the change reaches disk with the next snapshot
// write. An event that produces ring output still takes the file path.
func (c *conv) applyRAM(ev wslive.Event) {
	c.applyMode(ev, false, false, true)
}

// applyCoalesced applies a mapper status whose immediately following TurnEnd
// is its recovery boundary, avoiding a redundant file-only snapshot rewrite.
func (c *conv) applyCoalesced(ev wslive.Event, quiet bool) {
	c.applyMode(ev, quiet, true, false)
}

const compactFailedFallbackText = "compaction failed without a reported reason"

func (c *conv) applyMode(ev wslive.Event, quiet, coalesceTurnEnd, ramOnly bool) {
	if ev.Kind == wslive.KindCompact && ev.Phase == wslive.CompactFailed && strings.TrimSpace(ev.Text) == "" {
		ev.Text = compactFailedFallbackText
	}
	if ev.Kind == wslive.KindCommands {
		c.setStatus(func() { c.offeredCommands = slices.Clone(ev.Commands) })
	}
	if !quiet && ev.Kind == wslive.KindTurnStart {
		c.summaryTurnEpoch++
		if p := c.summaryPending; p != nil && p.executor {
			c.cancelSummaryRotation(errSummarySuperseded)
		}
	}
	if c.stageAgyNativeReplay(ev, quiet) {
		return
	}
	if ev.Kind == wslive.KindCompact && ev.Phase == wslive.CompactEnd {
		c.pendingCompactionBytes, c.deliveredCompactionBytes = 0, 0
	}
	// All prompt paths converge here after acceptance. Historical turn starts
	// must neither emit nor consume the next live turn's delivery sample.
	if ev.Kind == wslive.KindTurnStart && !quiet && !c.replaying && c.deliveredCompactionBytes > 0 {
		ev.CompactionBytes = c.deliveredCompactionBytes
		c.deliveredCompactionBytes = 0
	}
	if ev.Kind == wslive.KindCompact && !quiet && c.compactOrigin != "" {
		// A compaction ws requested is recorded as that request's origin, not
		// the harness's own trigger: a harness reports the command that ran
		// it ("manual") whoever sent it.
		ev.Trigger = c.compactOrigin
		if ev.Phase == wslive.CompactEnd || ev.Phase == wslive.CompactFailed {
			defer func() { c.compactOrigin = "" }()
		}
	}
	if !quiet {
		c.observeCompaction(ev)
	}
	if ev.Kind == wslive.KindStatus && ev.Context != nil && ev.Context.Compaction == nil {
		if !quiet {
			c.refreshCompaction()
		}
		if comp := c.usageCompaction(ev.Context.Window); comp != nil {
			ctx := *ev.Context
			ctx.Compaction = comp
			ev.Context = &ctx
		}
	}
	if ev.Kind == wslive.KindReset {
		c.spawnDirty = true
		if !quiet {
			c.passive.clearAdvisory()
		}
	}
	usageChanged := false
	if ev.Kind == wslive.KindStatus {
		c.setStatus(func() {
			if ctx := ev.Context; ctx != nil {
				// An explicit unknown context (e.g. after compaction) clears
				// the previous figure in the row as well as the child's band.
				tokens := float64(0)
				if ctx.Tokens != nil {
					tokens = float64(*ctx.Tokens)
				}
				if tokens >= 0 && tokens <= wslive.MaxContextTokens && (c.contextTokens == nil || *c.contextTokens != tokens) {
					c.contextTokens, usageChanged = &tokens, true
				}
				if ctx.Window > 0 && (c.contextWindow != ctx.Window || !reflect.DeepEqual(c.contextCompaction, ctx.Compaction)) {
					comp := cloneUsageCompaction(ctx.Compaction)
					c.contextWindow, c.contextCompaction, usageChanged = ctx.Window, comp, true
				}
			}
			if rate := ev.OutputTps; rate != nil && *rate >= 0 && *rate <= wslive.MaxOutputTps && (c.outputTps == nil || *c.outputTps != *rate) {
				v := *rate
				c.outputTps, usageChanged = &v, true
			}
		})
	}
	// A native subagent row (agy, Codex) publishes RAM-only through the live
	// slot, under the in-memory ownership fence, and never calls the
	// recovery writer itself: it reaches disk with the next heartbeat or
	// turn-end write, so a chatty child costs no file touches on the event
	// path.
	nativeRow := ev.Kind == wslive.KindAgent && wslive.NativeAgentID(ev.AgentID)
	if quiet {
		c.live.applyQuiet(ev)
	} else if nativeRow || ramOnly {
		c.live.applyRAM(ev)
	} else if coalesceTurnEnd {
		c.live.applyCoalesced(ev)
	} else {
		c.live.apply(ev)
	}
	if ev.Kind == wslive.KindStatus && ev.Observed != nil {
		observations := c.live.st.ObservedResponses("")
		c.setStatus(func() {
			if !reflect.DeepEqual(c.observations, observations) {
				c.observations, usageChanged = observations, true
			}
		})
		if own := c.live.st.Snapshot(c.r.opts.Now().UnixMilli()).Lead.Observed; own != nil {
			c.setStatus(func() {
				if c.observed == nil || !reflect.DeepEqual(*c.observed, own.Current) {
					observed := own.Current
					c.observed, usageChanged = &observed, true
				}
			})
		}
	}
	activityChanged := false
	if (ev.Kind == wslive.KindAgent && ev.AgentID == "" && ev.Batches != nil) || ev.Kind == wslive.KindReset || ev.Kind == wslive.KindTurnEnd || ev.Kind == wslive.KindReply {
		batches := c.live.st.Snapshot(c.r.opts.Now().UnixMilli()).Lead.Batches
		c.setStatus(func() {
			if !reflect.DeepEqual(c.batches, batches) {
				c.batches, activityChanged = batches, true
			}
		})
	}
	if usageChanged || activityChanged {
		c.watched()
	}
}

// snapshotCoverage is the holder records the live state applied, for the
// recovery file (liveWriter.coverage): every whole line of the current
// holder through c.seq. A rejoin's replay writes no file until it folded
// what it staged (liveWriter.diskHold), so c.seq, already at the holder's
// mark while it runs, is never written ahead of the state. Loop-owned
// fields, read on the loop like every snapshot write.
func (c *conv) snapshotCoverage() (string, uint64) {
	return c.rec.HolderID, c.seq
}
