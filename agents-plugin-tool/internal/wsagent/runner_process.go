package wsagent

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// runCommand sends a slash command as its own turn: through the process's
// own mapping when it has one (commandRunner), else as the bare typed line,
// which a harness that reads a message starting with a slash as a command
// runs as one.
func (c *conv) runCommand(cmd wsinbox.Command) error {
	p := c.r.opts.Backends[c.rec.Backend].CompactionProtocol()
	isCompact := cmd.Name == "compact" && p.DetectsLifecycle()
	if isCompact && !c.compacting {
		if c.compactOrigin == "" {
			c.compactOrigin = wslive.CompactOriginManual
		}
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
		if p.CommandEndConfirms {
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: wslive.TriggerManual})
		}
	}
	err := controlsFor(c.proc).runCommand(cmd)
	if err == nil && isCompact {
		c.armCompactWatchdog()
	}
	return err
}

func (c *conv) setPromptBoundary(rec *Record, startedAt int64, reportable bool) {
	rec.TurnOpen = reportable
	rec.TurnStartedAt = startedAt
	if reportable && startedAt > 0 {
		rec.LastTurnStartedAt = startedAt
	}
	rec.setTurnStartSeq(max(c.seq, c.lineOpen))
	if reportable {
		rec.markCodexPrompt()
		// The union segment starts with this turn (existing segments from
		// an overlapping wait keep their earlier start).
		openActivitySegment(rec, startedAt)
	}
}

// sendStandalonePrompt persists the boundary for prompts sent outside the
// inbox drain. Internal prompts wait for ACP without opening a parent result.
// The boundary is recorded only once the holder accepted the prompt: one
// recorded before it would leave a successor waiting for a response to a
// prompt that never reached the harness. send runs only when the binding
// survives the last release check (admitInput); otherwise nothing runs and
// the error is an inputReleasedError, which is no send failure.
func (c *conv) sendStandalonePrompt(reportable bool, send func() error) error {
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		return err
	}
	// The prompt is a keep-awake member while its send is in flight. A
	// successful send's caller opens the turn (beginTurn, or compactCommand
	// for a native compaction) before the loop step ends, so membership
	// carries over; a failed one is dropped by that step's sync.
	c.awakeSending = true
	c.syncAwake()
	defer func() { c.awakeSending = false }()
	c.holderIdleLine = 0
	if c.rec.HolderIdleSeq != 0 {
		if err := c.commitRecordPublishAfterPersist((*Record).clearHolderIdle); err != nil {
			return err
		}
	}
	heldAgy := c.r.heldInternalWorker(c.record())
	startedAt := c.r.opts.Now().UnixMilli()
	var err error
	if checkout := c.admitInput(func() { err = send() }); checkout != "" {
		c.companionLiveSettled(false)
		return &inputReleasedError{checkout: checkout}
	}
	c.companionLiveSettled(err == nil)
	if err != nil || !heldAgy {
		return err
	}
	// A recovered cut already has an open parent task. Its command
	// must preserve that boundary, and accepting the continuation moves
	// just the sequence when compactIdle consumes the handoff.
	if c.compactCutResume && c.rec.TurnOpen || reportable && c.frozenCut() {
		return nil
	}
	c.update(func(rec *Record) {
		c.setPromptBoundary(rec, startedAt, reportable)
		rec.checkpointUnanswered()
	})
	return nil
}

// startProcess resolves the profile again (it may have changed since the
// conversation opened) and starts the backend process, resuming the
// recorded backend session.
func (c *conv) startProcess() error {
	return c.startProcessWithRecovery(nil)
}

func (c *conv) startProcessWithRecovery(start *pendingRestartAdmission) error {
	err := c.startProcessAttempt(start)
	if err == nil || rotationPending(err) != nil {
		return err
	}
	handled, recoveryErr := c.recoverMissingNativeSession(err)
	if !handled {
		return err
	}
	if recoveryErr != nil {
		return recoveryErr
	}
	return c.startProcessAttempt(start)
}

func (c *conv) startProcessOnce() error {
	return c.startProcessAttempt(nil)
}

func (c *conv) startProcessAttempt(start *pendingRestartAdmission) error {
	if c.companionHold.Load() {
		return errCompanionHandoffHeld
	}
	c.workflowModeDurableFresh = false
	if c.degenerationFenced {
		return errors.New("degeneration disposal unconfirmed")
	}
	// Defence in depth behind canKick/kickInput: no direct caller (router
	// turn, ACP recovery, degeneration restore, a restart) may start a
	// processless conversation while a tree stop bars it. The input it
	// would serve stays held for the barrier-release wake. A restart of a
	// just-ended process during a cascade is barred the same way.
	//
	// Admission protocol: a processless start increments procStarting
	// BEFORE the barrier check and holds it until this attempt returns
	// (a successful start has published proc and procMirror by then).
	// A fence landing after the increment therefore either sees the
	// in-flight start in hasLiveTree/settlement or the start itself
	// sees the barrier and aborts above — never a publish that slips
	// past a safe-only check taken in between. The barred return marks
	// the wake deferred for the barrier release when no latch owns it.
	if c.proc == nil {
		c.procStarting.Add(1)
		defer func() {
			c.procStarting.Add(-1)
			if c.r != nil {
				c.r.broadcastSpawnChange()
			}
		}()
		if c.treeBarrier.Load() > 0 {
			c.deferTreeWake()
			return errTreeWakeBarrier
		}
	}
	if err := c.r.checkStoredHarness(c.rec.Backend); err != nil {
		return err
	}
	// A non-durable start after BeginShutdown would only be cancelled: the
	// input it serves resumes on the next daemon. Durable admission stays
	// with admitDurableTransition below.
	if c.r.stopping.Load() && !c.r.durableProcess(c.rec.Backend) {
		return errRunnerStopping
	}
	if c.silent == nil {
		c.rearmGrantLaunch()
		if err := c.applyGrantLaunch(); err != nil {
			return err
		}
	}
	if c.hiddenMirror.Load() {
		return conflict("the session is archived; unhide it before starting")
	}
	if start == nil && c.rec.SessionID != "" && c.r.strictSlotAdmission(c.rec.Backend) {
		if pending := c.pendingAccountSlot(); pending != "" {
			return c.beginPendingRestart(c.record(), pending)
		}
	}
	// A new process may hold a context that never saw the Brain's last live
	// context: its next turn carries the full snapshot.
	c.companionLiveReset()
	rec := c.record()
	if c.r.durableProcess(rec.Backend) {
		release, err := c.r.admitDurableTransition()
		if err != nil {
			return err
		}
		defer release()
	}
	// A launch, wake or resume of a spawned conversation in a checkout
	// released after it was bound is refused: the release ended that binding.
	// A start is a cold path, so the check reads the checkouts' markers, not
	// memory alone: a release whose notice never reached this daemon still
	// refuses it. The check and the starting mark share one mu hold with the
	// release notice and the occupancy read: a notice either lands first
	// (this start is refused) or finds the start live.
	// A checkout removed since the conversation was loaded (its release
	// marker can go with its admin directory) refuses the start the same
	// way: nothing launches into a deleted or unregistered directory. Its
	// file checks run before mu is taken.
	gone := goneBinding(rec, c.canonRoot, c.canonCwd, c.checkouts)
	c.mu.Lock()
	checkout := c.releasedOnDiskLocked()
	if checkout == "" && gone != "" {
		c.releasedCheckout, checkout = gone, gone
	}
	if checkout == "" {
		c.starting = true
	}
	c.mu.Unlock()
	if checkout != "" {
		return deadCheckoutRefusal(checkout)
	}
	defer c.setStatus(func() { c.starting = false })
	// Before the profile is read: a removed or edited profile must not mask
	// a cross-harness refusal (admitWorkerRecord).
	if err := c.r.admitWorkerRecord(rec); err != nil {
		return err
	}
	rp, err := c.r.resolve(rec.Profile, rec.Root)
	if err != nil {
		return err
	}
	if rp.Definition.Backend != rec.Backend {
		return fmt.Errorf("agent profile %q now selects backend %q; this conversation runs on %q", rec.Profile, rp.Definition.Backend, rec.Backend)
	}
	if rp.Definition.Lead != rec.Lead {
		return fmt.Errorf("agent profile %q changed its lead setting; refusing to start", rec.Profile)
	}
	if pc := rec.PendingCompaction; pc != nil && pc.Recovery != nil && pc.Stage != compactStageCompleted {
		return c.startSessionRecoveryRotation()
	}
	if c.acpRecoveryDeferred {
		c.queueNativeRecoveryRestore()
		c.acpRecoveryDeferred = false
	}
	if c.r.durableProcess(rec.Backend) && rec.SessionID == "" {
		session := newReportID()
		if err := c.commitDurableRecord(func(rec *Record) {
			rec.SessionID = session
			rec.WorkflowModeDurableFreshSessionID = session
			rec.NativeDiscardedAt = ""
		}, nil); err != nil {
			return fmt.Errorf("save the backend session identity: %w", err)
		}
		rec.SessionID = session
		rec.WorkflowModeDurableFreshSessionID = session
		rec.NativeDiscardedAt = ""
		// This attempt minted the id: a lead capture must read it as a
		// first launch, not a resume of a session that never ran.
		c.workflowModeDurableFresh = true
	}
	if start != nil {
		return c.startPendingRestart(rec, rp, start)
	}
	if !c.r.durableProcess(rec.Backend) {
		if handled, err := c.applyPendingAccountSlotOnStart(rec, rp); handled || err != nil {
			return err
		}
	}
	if rec.Lead {
		return c.startLead(rec, rp.Definition, false)
	}
	return c.startWorker(rec, rp.Definition, false)
}

func (c *conv) startOnSlot(rec Record, def Profile, admitted slotAdmission) error {
	if err := c.r.checkStoredHarness(rec.Backend); err != nil {
		return err
	}
	if rec.Lead {
		return c.startLeadOnSlot(rec, def, false, admitted)
	}
	return c.startWorkerOnSlot(rec, def, false, admitted)
}

// rollbackHolderStart revokes the saved credentials of a failed fresh start.
// If Close could not confirm the stop, keep the early binding so retireHolder
// must end that child before the session can start again.
func (c *conv) rollbackHolderStart(h *holderChild) {
	pending := h.stopError() != nil
	c.update(func(rec *Record) {
		rec.Capability = ""
		rec.forgetMCP()
		if pending {
			return
		}
		rec.resetHolder("", 0)
		if !rec.Lead {
			rec.HandedOffAt = ""
			rec.ExecCutoverHolder = ""
			rec.NativeReadsRemovedHolder = ""
		}
	})
}

func (c *conv) startWorker(rec Record, def Profile, attach bool) error {
	return c.startWorkerOnSlot(rec, def, attach, slotAdmission{})
}

func (c *conv) startWorkerOnSlot(rec Record, def Profile, attach bool, admitted slotAdmission) error {
	if !attach {
		if err := c.r.checkStoredHarness(rec.Backend); err != nil {
			return err
		}
	}
	slotDir, err := c.r.launchSlotConfigDir(rec, attach, admitted)
	if err != nil {
		return err
	}
	c.setStatus(func() { c.launchedNativeAuto, c.reattachedNativeAuto = false, false })
	installed := false
	defer func() {
		if !installed {
			c.setStatus(func() { c.launchedNativeAuto, c.reattachedNativeAuto = false, false })
		}
	}()

	c.sessionConfirmed, c.resumeInputs = false, nil
	// Restore the sandbox from the persisted prompt as well as the additive
	// record field. Read once per daemon, including holder reattachment.
	if rec.SystemPrompt && c.systemPrompt == "" {
		raw, err := os.ReadFile(filepath.Join(c.dir, systemPromptFile))
		if err != nil {
			return fmt.Errorf("agent.spawn system prompt: %w", err)
		}
		c.systemPrompt = string(raw)
	}
	if webResearchPrompt(c.systemPrompt) && !rec.WebResearchOnly {
		rec.WebResearchOnly = true
		c.update(func(stored *Record) { stored.WebResearchOnly = true })
	}
	if rec.WebResearchOnly {
		def.WSTools, def.MCPServers = nil, nil
	}
	durable := c.r.durableProcess(rec.Backend)
	if durable && attach {
		return errors.New("a durable process cannot attach to a holder")
	}
	releaseAdmission := func() {}
	if !attach {
		if err := c.execNotBound(rec); err != nil {
			return err
		}
		releaseAdmission = c.r.holdParentAdmission(rec.Parent)
	}
	defer releaseAdmission()
	c.mcpStale = false
	c.clearWorkerRejoin()
	// A cross-harness rejoin attaches only to match ownership and end the
	// holder: no compaction, agy watchdog, or permission config is read.
	refused := attach && c.crossHarnessRejoin
	if !refused {
		c.loadCompaction()
		c.loadModelWait()
	}
	level, source := PermissionLevel(""), ""
	if c.silent != nil {
		if attach || !c.r.routerExploreOwns(c.id, rec.WSKey, c.silent.leadID) {
			return errClosed
		}
		level, source = PermissionReadOnly, "router"
		if err := c.r.admitWorkerLevel(rec.Parent, level, false); err != nil {
			return err
		}
	} else if rec.WebResearchOnly {
		level, source = PermissionReadOnly, "web-research"
		if !attach {
			if err := c.r.admitWorkerLevel(rec.Parent, level, true); err != nil {
				return err
			}
		}
	} else if refused {
		// Keeps the level startConv left (none for a refused record).
		level, source = c.workerPermissionLevel, c.workerPermissionSource
	} else if attach {
		var err error
		level, source, err = c.r.workerPermission(rec, def, c.dir)
		if err != nil {
			// A daemon replacement observes an existing held process instead of
			// orphaning it solely because its selection cannot be read.
			fmt.Fprintf(c.r.opts.Log, "agent %s: rejoin worker permission selection (advisory): %v\n", rec.ReplyID, err)
			level, source = "", ""
		}
	} else {
		// Every launch re-admits the worker's current explicit or legacy-derived
		// authority against its parent's current level (agent_tools.go).
		var err error
		if level, source, err = c.r.childAdmission(rec, def); err != nil {
			return err
		}
	}
	c.setStatus(func() {
		c.workerPermissionLevel = level
		c.workerPermissionSource = source
	})
	if !attach {
		// Emit only after reading the stored authority used for admission.
		c.permissionNudge(level, true, "")
	}
	if c.r.opts.Holders != nil && !attach {
		if !c.r.scanDone() {
			return errors.New("holder scan is not complete")
		}
		if err := c.retireHolder(); err != nil {
			return err
		}
	}
	if attach {
		hash := readInstalledCatalogHash(c.dir)
		c.setStatus(func() { c.installedCatalogHash = hash })
	}
	if !attach && c.silent == nil {
		if err := c.r.ensureWorkerKey(rec); err != nil {
			return fmt.Errorf("ws session key: %w", err)
		}
	}
	// Resolve before copying the worker allowlist or projecting discovery.
	// A broken opt-in disables only this tool, never an unrelated launch.
	pipeEnabled, pipeErr := c.fsPipeEnabled()
	if pipeErr != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: fs.pipe admission unavailable: %v\n", rec.ReplyID, pipeErr)
	}
	if rec.WebResearchOnly || rec.CompanionRole == companionRoleRigStudio || c.silent != nil {
		pipeEnabled = false
	}
	def.WSTools = c.fsPipeLaunchTools(rec, def.WSTools, pipeEnabled)
	def = playbookProfile(def, c.systemPrompt)
	if c.silent != nil {
		// Replace every inherited tool, plugin, server and instruction.
		tools := routerExploreTools
		if c.silent.board != nil {
			tools = boardSidecarPrivateWSTools
		}
		def = Profile{Backend: rec.Backend, WSTools: slices.Clone(tools)}
	}
	// Subtractive per-launch workflow gating on the final copied
	// definition (builtin worker, silent replacement, and custom profiles
	// alike): every downstream surface of this launch — workerAllowedTools,
	// the MCP allowlist env, the tool catalog, direct-tool projection,
	// native-auto approvals, instructions, and the backend StartSpec —
	// reads this one filtered list, so no family can re-add a hidden tool.
	// Filtering allocates a fresh slice; the resolved/shared profile is
	// never mutated, and a wsflow record keeps its list verbatim.
	parentWorkflowMode := recordParentWorkflowMode(rec)
	_, parentModeHides := parentWorkflowModeSpec(parentWorkflowMode)
	filterEmptiedTools := false
	if parentModeHides {
		preFilterTools := len(def.WSTools)
		def.WSTools = filterWSToolsForParentMode(def.WSTools, parentWorkflowMode)
		// Only a list filtering emptied still attaches below; a profile
		// that was already empty (web-research isolation sets WSTools nil
		// above) keeps its no-MCP launch exactly as before.
		filterEmptiedTools = preFilterTools > 0 && len(def.WSTools) == 0
	}
	c.workerAllowedTools = append([]string(nil), def.WSTools...)
	c.workerForwards = mayHoldToken(rec, def)
	strategy := ApprovalStrategyManual
	if !attach && c.silent == nil {
		strategy = c.r.derivedChildApprovalStrategy(rec, def, level)
	}
	var injectedBytes int
	var hasInjectedBytes bool
	spec := StartSpec{
		lookPath:           c.r.lookPathFn(),
		binaryResolver:     c.r.harnessResolver(),
		parentWorkflowMode: parentWorkflowMode,
		fsPipeEnabled:      pipeEnabled,
		ApprovalStrategy:   strategy,
		WebResearchOnly:    rec.WebResearchOnly,
		DaemonVersion:      c.r.opts.DaemonVersion,
		Root:               rec.Root,
		Dir:                c.dir,
		Profile:            def,
		Model:              rec.Model,
		Provider:           rec.Provider,
		Effort:             rec.Effort,
		AccountSlotID:      c.r.resolveAccountSlotID(rec.Backend, rec.AccountSlotID),
		AccountConfigDir:   slotDir,
		SessionID:          rec.SessionID,
		SessionFile:        rec.SessionFile,
		Cwd:                rec.Cwd,
		// The child's authority, which a backend that sandboxes its worker
		// maps itself (codexWorkerMode).
		PermissionLevel: level,
		CapabilityGrants: func() wsfs.CapabilityGrants {
			return c.r.liveCapabilityGrants(rec.ReplyID, c.dir)
		},
		// A Claude worker reports its session state and background tasks,
		// so a task it still runs keeps it from idling (idleNow).
		SessionState: c.r.lifecycle(rec.Backend).WorkerSessionState && isAgentWorkerProfile(rec.Profile),
		// An agent.spawn child delegates through agent.spawn only.
		RemoveSubagents: RemovesSubagents(rec),
	}
	if attach && c.heldNativeAutoBinding(rec) {
		// The record binds native auto to this very holder, so its init may
		// report auto even once replay no longer holds it. ApprovalStrategy
		// stays Manual; the runner flags follow the ownership match.
		spec.HeldNativeAuto = true
	}
	if c.silent != nil {
		spec.silentReport = true
		spec.RemoveSubagents = true
		spec.CapabilityGrants = nil
	}
	if rec.WebResearchOnly {
		spec.Root, spec.Cwd = rec.Cwd, rec.Cwd
	}
	if !durable {
		spec.Env = c.r.environ()
	}
	if !refused {
		// Claude compacts by itself mid-turn at or before the hard point
		// (claudeAutoCompactEnv); a rejoin's process keeps its launch env.
		spec.compactAdvisory, spec.compactHard = c.compactAdvisory, c.compactHard
	}
	if attach {
		// Harness-initiated wakeups also set TurnOpen. Only a runner send
		// saves the start time alongside it.
		if rec.TurnStartedAt != 0 && (rec.TurnOpen || c.r.internalPrompt(rec)) && (!c.frozenCut() || c.compactCommand) {
			startSeq := rec.TurnStartSeq
			// The task stays open across a recovered cut, but ACP awaits
			// the command. Its prompt starts after the task's cancellation.
			if pc := rec.PendingCompaction; rec.TurnOpen && pc != nil && pc.Stage == compactStageRunning {
				startSeq = max(startSeq, pc.AfterSeq)
			}
			spec.reattachedPromptAfter = &startSeq
			spec.reattachedPiCut = c.queuedPiCut()
		}
		for _, steer := range rec.Steered {
			spec.RecoveredSteers = append(spec.RecoveredSteers, steer.Text)
		}
	}
	// association is the nonce persisted in place of this start's
	// capability token, "" when it has none.
	association := ""
	if attach && len(def.WSTools) > 0 {
		// The mapper needs the original ws tool surface, not a new bridge.
		spec.WSMCP = &MCPCommand{}
	} else if !attach && (len(def.WSTools) > 0 || filterEmptiedTools) {
		// A hiding parent restriction attaches the MCP even when filtering
		// emptied the list (deny sentinel below), so the worker keeps an
		// attached, honestly-empty surface with actionable vanilla refusals
		// instead of no bridge or an unrestricted one. A rejoin attach
		// keeps its existing holder surface untouched.
		cmd, err := c.r.mcpCommand(durable)(rec.Root)
		if err != nil {
			return fmt.Errorf("ws-mcp command: %w", err)
		}
		c.update(func(rec *Record) { rec.PluginWarning = cmd.PluginWarning })
		if cmd.PluginWarning != "" {
			fmt.Fprintf(c.r.opts.Log, "agent %s: %s\n", rec.ReplyID, cmd.PluginWarning)
		}
		env := map[string]string{}
		for k, v := range cmd.Env {
			env[k] = v
		}
		env[EnvAllowedTools] = workerAllowedToolsEnv(def.WSTools, parentWorkflowMode)
		// Forward the deny-only restriction itself: ws-mcp honors it only
		// on this worker connection, and only to hide. Without a hiding
		// restriction the variable stays absent (legacy launches).
		delete(env, EnvWorkflowMode)
		if parentModeHides {
			env[EnvWorkflowMode] = string(parentWorkflowMode)
		}
		env[EnvNoDashboard] = "1"
		env[EnvPermissionLevel] = string(level)
		env[EnvAgentSessionKey] = rec.WSKey
		// The daemon may inherit a lead's mailbox identity; the agent's
		// ws-mcp must never claim that inbox's presence. Blank is inert.
		for _, name := range mailboxIdentityEnv {
			env[name] = ""
		}
		// A spawned conversation that may spawn gets this start's
		// capability token (children.go); any other gets both blank, so
		// none is inherited. The record gets only the association nonce.
		env[EnvPiToken], env[EnvPiEndpoint] = "", ""
		if mayHoldToken(rec, def) {
			if !attach {
				env[EnvPiToken], env[EnvPiEndpoint], association = c.r.issueStartToken(rec.ReplyID, env[EnvAllowedTools])
				if c.r.opts.Holders != nil {
					c.update(func(rec *Record) { rec.Capability = association })
				}
				rec.Capability = association
			}
		}
		if c.silent != nil {
			// Only the daemon's HTTP hello carries the private key. Keep the
			// backend's MCP descriptor free of credentials and stdio fallback.
			silentEnv := map[string]string{
				EnvAllowedTools: env[EnvAllowedTools], EnvPermissionLevel: string(level), EnvNoDashboard: "1",
			}
			if parentModeHides {
				silentEnv[EnvWorkflowMode] = string(parentWorkflowMode)
			}
			cmd = MCPCommand{Env: silentEnv}
		} else {
			cmd.Env = env
		}
		spec.WSMCP = &cmd
		if durable || c.silent != nil || c.r.opts.Backends[rec.Backend].WorkerHTTPMCP {
			// Only an external process persists the HTTP tuple with its holder.
			spec.MCPSession = c.r.attachMCP(rec.ReplyID, "", env, rec.workDir(), 0, rec.Backend)
		}
	}
	if !attach && c.silent == nil && spec.MCPSession == nil {
		// No hosted MCP session this launch (no tool surface, or a backend
		// without WorkerHTTPMCP, so attachMCP never ran): retire a stale
		// parked bearer and its persisted metadata instead of leaving them
		// resolvable. forgetMCP never touches Capability, so a capability
		// issued above for the standalone MCP command stays valid.
		if c.r.voidParkedMCP(rec.ReplyID) || rec.MCPToken != "" {
			c.update(func(stored *Record) { stored.forgetMCP() })
			rec.forgetMCP()
		}
	}
	if !attach && !durable && c.silent == nil && (spec.MCPSession != nil || rec.Capability != "") {
		// A failed launch after this point must not leak its staged
		// provisional entry, park its retained candidate across a
		// failed start, or leave the issued capability and persisted
		// MCP fields behind: revokeToken voids the staged entry and
		// its candidate together, and the record wipe runs only when
		// a field is still set (an installed process, or a failure
		// path that already rolled the holder start back, skips it).
		defer func() {
			if installed {
				return
			}
			c.r.revokeToken(rec.ReplyID)
			if cur := c.record(); cur.Capability != "" || cur.MCPToken != "" {
				c.update(func(stored *Record) { stored.Capability = ""; stored.forgetMCP() })
			}
		}()
	}
	if c.silent != nil && spec.MCPSession == nil {
		return errors.New("routing requires an authenticated MCP session")
	}
	if durable && !spec.WebResearchOnly && spec.MCPSession == nil {
		c.r.revokeToken(rec.ReplyID)
		return errors.New("a durable process requires an authenticated MCP session")
	}
	if !durable && c.r.opts.Holders != nil && c.silent == nil {
		session := holderSession{Kind: holderKindAgentWorker, Backend: rec.Backend, ReplyID: rec.ReplyID, Cwd: rec.workDir(), Label: rec.Label, Capability: capabilityHash(rec.Capability)}
		if rec.Parent != nil {
			session.ParentReplyID = rec.Parent.ReplyID
		}
		spec.Holder = &holderChild{host: c.r.opts.Holders, table: &c.r.holders, session: session}
		if attach {
			spec.Holder.resumeFrom(rec)
			spec.Holder.attachReady = make(chan struct{})
		}
	}
	if attach && !spec.WebResearchOnly && c.r.opts.Backends[rec.Backend].WorkerHTTPMCP {
		// Let the backend reconstruct its filtered harness environment, but
		// do not register a bearer before checkReattach validates ownership.
		spec.MCPSession = &MCPSession{Started: func(env []string, _ int) { c.workerMCPEnv = env }}
	}
	if !attach && spec.MCPSession != nil && c.silent == nil {
		// Backends may publish Started during Start, before returning a process.
		c.bindMCPFileWrites(spec.MCPSession, rec, level)
	}
	if c.silent != nil || boardExplorerPrompt(c.systemPrompt) && c.r.removesNativeToolsAtLaunch(rec.Backend) {
		// Explorer isolation is per child and survives every fresh start/rejoin.
		// Its narrowed ws allowlist grants no replacement shell or file tools.
		spec.ExecCutover, spec.FSCutover = true, true
		c.setStatus(func() { c.execCutover = true })
		c.r.markMCPCutover(rec.ReplyID, rec.Backend)
	} else if spec.WebResearchOnly {
		spec.ExecCutover = false
	} else if attach {
		// The token is restored after ownership validation
		// (restoreWorkerMCP), which marks it again.
		spec.ExecCutover = c.rejoinExecCutover(rec)
		spec.FSCutover = c.rejoinFSCutover(rec)
	} else {
		var mcpEnv map[string]string
		if spec.WSMCP != nil {
			mcpEnv = spec.WSMCP.Env
		}
		c.decideExecCutover(rec, def, &spec, mcpEnv)
		c.decideFSCutover(rec, def, &spec, level)
	}
	if c.silent == nil {
		c.decideScratchWrites(rec, def, &spec, level)
	}
	var workerPrepare WorkerToolProjection
	var projectedCatalog *string
	nativeReadsRemoved := c.nativeReadsRemovedForStart(spec)
	if c.silent != nil {
		// The ordinary renderer requires a persistent key. The router's
		// fixed tool profile is already direct.
		spec.workerDirectTools = slices.Clone(def.WSTools)
	} else if !attach && spec.WSMCP != nil && (c.r.opts.WorkerToolProjection != nil || c.r.opts.WorkerDirectTools != nil) {
		var err error
		exposure := WorkerToolExposure{Conversation: rec.ReplyID, NativeReadsRemoved: nativeReadsRemoved, WorkflowMode: parentWorkflowMode, ApprovalStrategy: strategy}
		c.r.mu.Lock()
		// The staged provisional carries this launch's policy while a
		// parked candidate awaits selection; the candidate's old
		// FileWrites must not drive this launch's exposure.
		if token := c.r.mcpMarkTargetLocked(rec.ReplyID); token != nil {
			exposure.FileWrites = token.fileWrites
		}
		c.r.mu.Unlock()
		if spec.ExecCutover {
			exposure.ExecCutover = rec.Backend
		}
		if c.r.opts.WorkerToolProjection != nil {
			var projection WorkerToolProjection
			projection, err = c.r.opts.WorkerToolProjection(rec.Backend, rec.workDir(), rec.WSKey, def.WSTools, level, mayHoldToken(rec, def), exposure)
			workerPrepare = projection
			spec.workerDirectTools = projection.DirectTools
			spec.prepareMode, spec.prepareListingNarrowed = projection.PrepareMode, projection.Narrowed
			if projection.Narrowed && projection.PrepareMode == "enforce" {
				projectedCatalog = projection.ToolCatalog
			}
		} else {
			spec.workerDirectTools, err = c.r.opts.WorkerDirectTools(rec.Backend, rec.workDir(), rec.WSKey, def.WSTools, level, mayHoldToken(rec, def), exposure)
		}
		if err != nil {
			return err
		}
	}
	oldHarnessRecord := rec
	var harnessParts HarnessInstructionParts
	harnessSetup := c.silent == nil && !attach && c.r.opts.HarnessInstructions != nil && harnessInstructionsEligible(rec)
	if harnessSetup {
		harnessParts = c.r.resolveHarnessInstructions(rec)
	}
	resumedInstructions := spec.SessionID != "" || spec.SessionFile != ""
	if !attach {
		instructions := ""
		instrBytes := 0
		var err error
		catalog := ""
		if slices.Contains(def.WSTools, "do") && projectedCatalog != nil {
			catalog = *projectedCatalog
		} else if slices.Contains(def.WSTools, "do") && c.r.opts.WorkerToolCatalog != nil {
			var catalogErr error
			catalog, catalogErr = c.r.opts.WorkerToolCatalog(rec.Backend, rec.workDir(), rec.WSKey, def.WSTools, level, mayHoldToken(rec, def))
			if catalogErr != nil {
				fmt.Fprintf(c.r.opts.Log, "agent %s: worker tool catalog degraded: %v\n", rec.ReplyID, catalogErr)
			}
		}
		c.mu.Lock()
		c.installedCatalogHash = wscompact.ExtractToolCatalogHash(catalog)
		c.mu.Unlock()
		if rec.WebResearchOnly || c.silent != nil {
			instructions, instrBytes, err = composeInstructionsWithBytes(c.dir, rec, def, level, false, c.systemPrompt, "", "", "", "")
		} else {
			instructions, instrBytes, err = composeInstructionsWithPrepare(c.dir, rec, def, level, hostedExecLockedAvailable(rec, def, level, spec.ExecCutover, c.r.lifecycle(rec.Backend), spec.prepareMode), c.systemPrompt, c.workerNotes(rec, spec.prepareMode), c.r.subagentSteer(rec), c.r.scratchGuidance(rec, level, spec.ScratchWrites), harnessParts.Text(), workerPrepare, catalog)
		}
		if err != nil {
			c.r.revokeToken(rec.ReplyID)
			return err
		}
		spec.Instructions, spec.instructionsBytes = instructions, instrBytes
	}
	if !attach && strategy == ApprovalStrategyNativeAuto && spec.WSMCP != nil {
		// Workers already use exact, profile-authorized canonical ws tool names.
		// Unlike lead server-wide grants, these need no catalog expansion.
		for _, name := range def.WSTools {
			if !workerDirectToolAllowed(spec, name) || IsNativeAutoIndirectBlockedExec(name) {
				continue
			}
			rule := claudeMCPToolName(ReservedMCPServer, name)
			if err := claudeValidateNativeAutoWSRules([]string{rule}); err != nil {
				return err
			}
			spec.NativeAutoAllowedTools = append(spec.NativeAutoAllowedTools, rule)
		}
		if len(spec.NativeAutoAllowedTools) == 0 {
			return errors.New("native auto requires an explicit worker MCP tool allowlist")
		}
	}
	c.agyLog = nil
	if !refused && c.r.lifecycle(rec.Backend).WorkerLog {
		c.agyLog = c.newAgyLog(rec)
	}
	// recordHolder names a newly spawned held process in the record. It runs
	// from the holder spawn (before the backend's handshake), as a lead's
	// LeadSpec.Spawned does, so a daemon replaced during the handshake
	// rejoins the process instead of sweeping it as an orphan.

	recorded := false
	recordHolder := func(id string, pid int) {
		recorded = true
		c.seq, c.lineOpen, c.seqDirty, c.live.ringDirty = 0, 0, false, false
		c.resetCodexTurn()
		c.update(func(rec *Record) {
			rec.resetHolder(id, pid)
			rec.HolderNativeAutoID = cutoverHolder(strategy == ApprovalStrategyNativeAuto, id)
			rec.ExecCutoverHolder = cutoverHolder(spec.ExecCutover, id)
			rec.NativeReadsRemovedHolder = cutoverHolder(nativeReadsRemoved, id)
			rec.SteerSeq, rec.SteerAnswers, rec.SteerAnswerSeq = 0, 0, 0
			rec.HandedOffAt = c.r.opts.Now().UTC().Format(time.RFC3339)
			rec.forgetMCP()
			if s := spec.MCPSession; s != nil {
				// The attached session shares spec.WSMCP.Env and needs the
				// live token there, so only a copy takes the association.
				env := maps.Clone(spec.WSMCP.Env)
				if env[EnvPiToken] != "" {
					env[EnvPiToken] = association
				}
				rec.MCPToken, rec.MCPURL, rec.MCPEnv, rec.MCPHolder = s.Token, s.URL, env, id
			}
		})
	}
	if spec.Holder != nil && !attach {
		spec.Holder.spawned = recordHolder
	}
	if !attach {
		spec.onInjectedPrompt = func(n int) {
			injectedBytes = n
			hasInjectedBytes = true
		}
	}
	var startCredGen uint64
	if !attach {
		startCredGen = c.r.slotCredGen(rec.Backend, spec.AccountSlotID)
		if spec.Holder != nil {
			spec.Holder.shardEnabled = c.shardEnabled
			spec.Holder.credGen = startCredGen
		}
	}
	proc, err := c.startBackend(spec)
	if err != nil {
		c.clearWorkerRejoin()
		c.r.revokeToken(rec.ReplyID)
		if recorded {
			c.rollbackHolderStart(spec.Holder)
		}
		return err
	}
	c.setStatus(func() {
		c.proc = proc
		c.procGen++
		c.failedStart = nil
		c.startCredGen = startCredGen
		c.workerApprovalProfile = &def
		c.launchedNativeAuto = !attach && strategy == ApprovalStrategyNativeAuto
	})
	if c.r.escalations != nil {
		c.r.escalations.rootStarted(rec.ReplyID)
	}
	installed = true
	if !attach && c.silent == nil && spec.MCPSession != nil {
		// After start, so the mode is the holder this process actually got.
		c.noteMCPNamespaceAttach(rec, spec.MCPSession.Token, c.isShardHolder(), false)
	}
	if c.r.escalations != nil && c.launchedNativeAuto {
		c.r.escalations.SetChildGeneration(rec.ReplyID, c.procGen)
	}
	c.events = proc.Events()
	if durable && spec.MCPSession != nil {
		if c.silent == nil {
			c.bindDurableMCP(spec.MCPSession, rec, proc, level)
		}
		// The daemon hosts the loop, so the daemon's own environment is the
		// session's (PATH, HOME, ...). A nil env would give mcpHello only the
		// WS_* entries, and the caller-env resolver refuses to fall back to
		// the daemon's PATH. durableEnv strips inherited session/harness vars,
		// and mcpHello strips the session URL and token.
		spec.MCPSession.Started(durableEnv(c.r.environ()), 0)
	}
	if !attach {
		c.steerSeq, c.steerAnswers = 0, 0
	}
	c.idleAfter = c.resolveLeadIdleTimeout(rec, def)
	if hp, ok := proc.(holderProcess); ok {
		id, pid, held := hp.HolderInfo()
		if held {
			if attach {
				c.clearReplay()
				c.replaying, c.seq = true, rec.HolderSeq
				c.wsToolLoss = wsToolLossState{attachSeq: rec.HolderSeq}
				c.resetCodexTurn()
				// Hold runner events until ownership and downgrade reconciliation
				// finish; Scan may already be delivering buffered output.
				c.events = nil
				return nil
			}
			if !recorded {
				// A host whose start did not report the spawn: one write now.
				recordHolder(id, pid)
			}
		}
	}
	c.dirtyModel, c.dirtyEffort, c.dirtyPermission = false, false, false
	wantListed := def.ListInIndex && rec.CompanionRole == ""
	listedChanged := wantListed != rec.Listed
	promptChanged := hasInjectedBytes && injectedBytes != rec.InjectedPromptBytes
	if listedChanged || promptChanged || harnessSetup {
		c.update(func(rec *Record) {
			c.r.applyHarnessInstructionsStamp(rec, harnessParts, harnessSetup, resumedInstructions, c.r.opts.Backends[rec.Backend].Lifecycle.ResumeReappliesInstructions, oldHarnessRecord)
			rec.Listed = wantListed
			if hasInjectedBytes {
				rec.InjectedPromptBytes = injectedBytes
			}
		})
		if listedChanged {
			c.writeRegistration()
		}
	}
	if rec.SessionID != "" || rec.SessionFile != "" {
		c.queryRecoveryUsage()
	}
	return nil
}
