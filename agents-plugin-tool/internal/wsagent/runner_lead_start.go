package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// Starting a hosted lead conversation: startLead and retiring the holder it replaces.

// startLead starts a lead conversation's process under a new session
// holder, or with attach rejoins the one the record names (a daemon
// restart). The harness loads the user's own setup; what makes it this
// session is the hosted environment: the flag, the lead key, and the path
// of the registration row whose host_pid names the one process the flag
// holds for. The row says 0 until the process exists, so a harness that
// reads it early waits rather than misreading an older PID.
func (c *conv) startLead(rec Record, def Profile, attach bool) error {
	return c.startLeadOnSlot(rec, def, attach, slotAdmission{})
}

func (c *conv) startLeadOnSlot(rec Record, def Profile, attach bool, admitted slotAdmission) error {
	if attach {
		c.beginLeadRejoin(rec)
	}
	if c.companionHold.Load() {
		return errCompanionHandoffHeld
	}
	if !attach {
		if err := c.r.checkStoredHarness(rec.Backend); err != nil {
			return err
		}
	}
	// Capture the one workflow-mode launch target before any record
	// mutation below (retireHolder, companion refresh): a genuine
	// resume validates against the identity the previous process
	// stamped. The same target threads the manual render, the native-
	// auto allowlist, the MCP token, the stdio entry env, and — only
	// after this start succeeds — the durable stamp.
	workflowMode := c.captureWorkflowMode(rec, attach)
	slotDir, err := c.r.launchSlotConfigDir(rec, attach, admitted)
	if err != nil {
		return err
	}
	c.sessionConfirmed, c.resumeInputs = false, nil
	c.setStatus(func() { c.launchedNativeAuto, c.reattachedNativeAuto = false, false })
	var launchedAuto, installed bool
	defer func() {
		if !installed {
			c.setStatus(func() { c.launchedNativeAuto, c.reattachedNativeAuto = false, false })
		}
	}()
	if mode := c.r.companionLaunchMode(rec); mode != "" {
		// A held process cannot consume corrected launch flags. As with Studio,
		// refuse an unsafe holder rather than attaching with widened authority.
		if attach && (rec.PermissionMode != mode || rec.AgyBypass) {
			return fmt.Errorf("companion holder has an unsafe permission mode; close and reopen the companion")
		}
		rec.PermissionMode, rec.AgyBypass = mode, false
		c.update(func(r *Record) { r.PermissionMode, r.AgyBypass = mode, false })
	}

	if rec.CompanionRole == companionRoleRigStudio {
		mode, err := c.r.RigStudioPermissionMode(rec.Backend)
		if err != nil {
			return err
		}
		// Held processes do not consume launch flags. Refuse an unsafe old holder.
		if attach && (rec.PermissionMode != mode || rec.AgyBypass) {
			return fmt.Errorf("rig-studio holder has an unsafe permission mode; close and reopen Studio")
		}
		rec.PermissionMode, rec.AgyBypass, rec.Cwd = mode, false, ""
		c.update(func(r *Record) { r.PermissionMode, r.AgyBypass, r.Cwd = mode, false, "" })
	}
	c.installedWhiteboardGuidance = false
	if !attach {
		c.setStatus(func() { c.installedLeadSections = nil })
	}
	guidance := false
	catalogHash := ""
	var sections map[string][32]byte
	var launchExposure WorkerToolExposure
	launchManual := func() string {
		manual := c.leadManualWithMode(rec, workflowMode, launchExposure)
		guidance = permanentWhiteboardGuidance(manual)
		catalogHash = wscompact.ExtractToolCatalogHash(manual)
		sections = wsrsrc.LeadSectionHashes(manual)
		return manual
	}
	life := c.r.lifecycle(rec.Backend)
	durable := c.r.durableProcess(rec.Backend)
	if durable && attach {
		return errors.New("a durable lead cannot attach to a holder")
	}
	if !attach {
		if err := c.execNotBound(rec); err != nil {
			return err
		}
	}
	c.loadCompaction()
	c.loadModelWait()
	// Each agy process writes its own worker log: locate it afresh.
	c.agyLog = nil
	if life.WorkerLog {
		c.agyLog = c.newAgyLog(rec)
	}
	level, source, err := c.r.leadPermission(rec, c.dir)
	if err != nil {
		if !attach {
			return err
		}
		// Admission checks still block new launches, but must not orphan an
		// existing held process. Rejoin observes it without applying a selection.
		fmt.Fprintf(c.r.opts.Log, "agent %s: rejoin permission selection (advisory): %v\n", rec.ReplyID, err)
	}
	if attach {
		// Root lead keys remain parentless under the existing key-store contract.
		err := c.ensureLeadKey(rec)
		c.setStatus(func() { c.rejoinKeyPending = err != nil })
		if err != nil {
			diagnostic := "rejoin ws session key (advisory): " + err.Error()
			fmt.Fprintf(c.r.opts.Log, "agent %s: %s\n", rec.ReplyID, diagnostic)
		}
	}
	var holder *holderChild
	if !durable {
		holder = &holderChild{host: c.r.opts.Holders, table: &c.r.holders, session: holderSession{Kind: holderKindLead, Backend: rec.Backend, ReplyID: rec.ReplyID, Cwd: rec.workDir(), Label: rec.Profile}}
	}
	if attach {
		holder.resumeFrom(rec)
		holder.attachReady = make(chan struct{})
	} else {
		// One process per session: whatever holder the record still names
		// (a stop that failed, a crash) ends before --resume runs again.
		if err := c.retireHolder(); err != nil {
			return err
		}
		c.leadRejoin = nil
		c.setStatus(func() { c.leadRejoinBlocked = false })
		if err := c.ensureLeadKey(rec); err != nil {
			return fmt.Errorf("ws session key: %w", err)
		}
		c.setStatus(func() { c.rejoinKeyPending = false })
		// A resume, compaction rotation, or harness switch never launches a
		// Brain on a persona head older than the active companion persona.
		rec = c.refreshCompanionPrompt(rec)
		// One step with the check that the session is still the daemon's:
		// the row written here names no process and is not stopped, so a
		// terminal login is refused from now until the process it gets has
		// ended. No row written, no process.
		c.spawning = true
		if !c.writeRegistration() {
			c.spawning = false
			if c.isForeign() {
				return errHandedOff
			}
			return errors.New("the session's registration could not be written, so no process was started")
		}
	}
	// spawned: the backend recorded its process before Start returned (LeadSpec.Spawned).
	var spawned bool
	// cutover is this start's exec cutover, settled below before the start.
	var cutover bool
	var nativeReadsRemoved bool
	leadSubagent := c.r.leadSubagentPolicy(rec)
	var injectedBytes int
	var hasInjectedBytes bool
	var spec StartSpec
	spec = StartSpec{
		lookPath:         c.r.lookPathFn(),
		binaryResolver:   c.r.harnessResolver(),
		Root:             rec.Root,
		Dir:              c.dir,
		Profile:          def,
		Model:            rec.Model,
		Provider:         rec.Provider,
		Effort:           rec.Effort,
		AccountSlotID:    c.r.resolveAccountSlotID(rec.Backend, rec.AccountSlotID),
		AccountConfigDir: slotDir,
		SessionID:        rec.SessionID,
		Cwd:              rec.Cwd,
		SessionFile:      rec.SessionFile,
		Holder:           holder,
		// A hosted lead delegates through agent.spawn only. A rejoin builds
		// no command line; the replayed init's shape shows whether the
		// running process was started without the tool.
		RemoveSubagents: RemovesSubagents(rec),
		Lead: &LeadSpec{
			RigStudio:            rec.CompanionRole == companionRoleRigStudio,
			DaemonVersion:        c.r.opts.DaemonVersion,
			PermissionMode:       rec.launchPermissionMode(),
			PluginIsolation:      leadPluginIsolation(rec.PluginIsolation),
			PreferNativeSubagent: leadSubagent.Active && leadSubagent.PreferNativeSubagent,
			PluginWarning: func(warning string) {
				c.update(func(rec *Record) { rec.PluginWarning = warning })
				if warning != "" {
					fmt.Fprintf(c.r.opts.Log, "agent %s: %s\n", rec.ReplyID, warning)
					// A usable package fallback is a persisted warning, not a
					// process/recovery error. Real launch errors use lastErr.
					c.changed(false)
				}
			},
			WSMCP: func() (MCPCommand, error) {
				mcp := c.r.mcpCommand(durable)
				if mcp == nil {
					return MCPCommand{}, errors.New("bundled ws-mcp launcher unavailable")
				}
				cmd, err := mcp(rec.workDir())
				if err != nil {
					return MCPCommand{}, err
				}
				env := map[string]string{}
				for name, value := range cmd.Env {
					env[name] = value
				}
				env[EnvAllowedTools], env[EnvPiToken], env[EnvPiEndpoint] = "", "", ""
				env[wsharnessenv.WorkerMarker], env[EnvAgentSessionKey] = "", ""
				for _, name := range mailboxIdentityEnv {
					env[name] = ""
				}
				env[EnvHostedSession], env[EnvHostedSessionKey] = "1", rec.WSKey
				if workflowMode != "" {
					env[EnvWorkflowMode] = string(workflowMode)
				}
				env[EnvHostedSessionRow] = wsdashboard.RegistrationPath(c.r.opts.Dir, rec.ReplyID)
				cmd.Env = env
				return cmd, nil
			},
			Env: map[string]string{
				EnvHostedSession:    "1",
				EnvHostedSessionKey: rec.WSKey,
				EnvHostedSessionRow: wsdashboard.RegistrationPath(c.r.opts.Dir, rec.ReplyID),
			},
			Manual: func() string {
				if rec.CompanionRole == companionRoleWork {
					return combineLeadManualAndAddendum(launchManual(), rec.CompanionSystemPrompt)
				}
				if rec.CompanionRole != "" {
					return rec.CompanionSystemPrompt
				}
				return launchManual()
			},
			FrameTrace: c.agyFrameTrace,
			Spawned: func(holderID string, pid int) {
				spawned = true
				c.setStatus(func() { c.launchedNativeAuto = launchedAuto })
				c.update(func(rec *Record) {
					rec.resetHolder(holderID, pid)
					if !attach && spec.ApprovalStrategy == ApprovalStrategyNativeAuto {
						rec.HolderNativeAutoID = holderID
						rec.HolderNativeAutoAttestation = leadNativeAutoAttestation(holderID, spec.Lead.NativeAutoAllowedTools)
					}
					rec.ExecCutoverHolder = cutoverHolder(cutover, holderID)
					rec.NativeReadsRemovedHolder = cutoverHolder(nativeReadsRemoved, holderID)
				})
				c.writeRegistration()
			},
		},
	}
	if !durable {
		spec.Env = c.r.environ()
	}
	if attach {
		for _, steer := range rec.Steered {
			spec.RecoveredSteers = append(spec.RecoveredSteers, steer.Text)
		}
	}
	c.mcpStale = false
	dashboardControlEffective := rec.DashboardControlAccess
	if attach {
		dashboardControlEffective = rec.MCPDashboardControl
	}
	var mcpEnv map[string]string
	switch {
	case durable:
		cmd, err := spec.Lead.WSMCP()
		if err != nil {
			c.spawning = false
			c.writeRegistration()
			return fmt.Errorf("load the durable lead's MCP environment: %w", err)
		}
		mcpEnv = cmd.Env
		spec.Lead.Env, spec.Lead.Spawned, spec.Lead.WSMCP = nil, nil, nil
		spec.MCPSession = c.r.attachMCP(rec.ReplyID, "", mcpEnv, rec.workDir(), 0, rec.Backend)
		if spec.MCPSession == nil {
			c.spawning = false
			c.writeRegistration()
			return errors.New("a durable lead requires an authenticated MCP session")
		}
	case attach && rec.MCPToken != "" && rec.MCPHolder != "" && rec.MCPHolder != rec.HolderID:
		// The process was started again since its token was drawn, by a
		// daemon that keeps the record's members without knowing them: it
		// loaded the bundle's stdio server, and the token is no one's.
		c.r.clearPendingMCPRecovery(rec.ReplyID)
		c.update(func(rec *Record) { rec.forgetMCP() })
		if life.LeadHTTPMCP && !life.LeadStdioFallback {
			// No stdio server to fall back on: without a restart the
			// process would keep a ws-mcp with no tools.
			fmt.Fprintf(c.r.opts.Log, "agent %s: the %s process's ws-mcp token belongs to an earlier holder; it restarts at its first idle point\n", rec.ReplyID, rec.Backend)
			c.mcpStale = true
		}
	case attach && rec.MCPToken != "" && rec.MCPToolset != companionMCPToolset(rec.CompanionRole):
		// The process listed an older companion tool set; reattaching would
		// keep the stale list, so restart it at its first idle point.
		c.r.clearPendingMCPRecovery(rec.ReplyID)
		fmt.Fprintf(c.r.opts.Log, "agent %s: the process's ws tool set is out of date; it restarts at its first idle point\n", rec.ReplyID)
		c.mcpStale = true
	case attach && rec.MCPToken != "" && (!c.r.servesMCPURL(rec.MCPURL) || rec.MCPEnv == nil):
		// The process sends its token to a route this daemon does not
		// serve (it listens on another port), or its hello is unknown:
		// its ws-mcp is gone until it restarts, at its first idle point
		// (restartIfDue).
		c.r.clearPendingMCPRecovery(rec.ReplyID)
		fmt.Fprintf(c.r.opts.Log, "agent %s: the process's ws-mcp route %s is not this daemon's; it restarts at its first idle point\n", rec.ReplyID, rec.MCPURL)
		c.mcpStale = true
	case attach && rec.MCPToken == "" && life.LeadHTTPMCP && !life.LeadStdioFallback:
		// A start the last daemon did not finish: Spawned named the
		// process before its token was recorded. These HTTP-only backends
		// have no stdio fallback; restart at a known-safe idle point,
		// as for a stale route.
		fmt.Fprintf(c.r.opts.Log, "agent %s: the %s process's start did not finish; it restarts at its first known idle point\n", rec.ReplyID, rec.Backend)
		c.mcpStale = true
	case attach && rec.MCPToken != "":
		// The recorded token and hello, as the process was started with.
		spec.MCPSession = c.captureLeadRejoinMCP(rec)
	case life.LeadHTTPMCP && !attach:
		// The lead's ws-mcp goes over the daemon's HTTP route with a new
		// token. Without a route a Claude lead runs the same server over
		// stdio (its --mcp-config entry); an agy lead has no stdio
		// fallback. Neither loads a plugin, so a start without any ws-mcp
		// is refused by its backend.
		cmd, err := spec.Lead.WSMCP()
		if err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: ws-mcp unavailable, the start is refused: %v\n", rec.ReplyID, err)
			spec.Lead.WSMCPErr = err
			break
		}
		if life.LeadStdioFallback {
			spec.WSMCP, spec.Lead.PluginNote = &cmd, cmd.PluginWarning
		}
		if spec.MCPSession = c.r.attachMCP(rec.ReplyID, "", cmd.Env, rec.workDir(), 0, rec.Backend); spec.MCPSession != nil {
			mcpEnv = cmd.Env
		}
	}
	if attach && spec.MCPSession == nil {
		// Keep redaction and filtered hello capture even when the saved route
		// cannot be restored. This session grants no runner authority.
		spec.MCPSession = c.captureLeadRejoinMCP(rec)
		c.leadRejoin.restoreMCP = false
	}
	if !attach && spec.MCPSession != nil {
		if !durable {
			c.bindExternalLeadMCP(spec.MCPSession, rec)
		} else {
			c.bindMCPFileWrites(spec.MCPSession, rec, level)
		}
		c.r.markMCPDashboardControl(rec.ReplyID, dashboardControlEffective)
		c.r.markMCPWorkflowMode(rec.ReplyID, workflowMode)
	}
	extChatEffective := leadExtChatAccess(rec, attach, durable)
	c.setStatus(func() { c.extChatAccessEffective = slices.Clone(extChatEffective) })
	c.r.markMCPExtChatAccess(rec.ReplyID, extChatEffective)
	var convHistoryEffective bool
	if attach {
		spec.ExecCutover = c.rejoinExecCutover(rec)
		spec.FSCutover = c.rejoinFSCutover(rec)
		if durable {
			// Durable leads always mint a fresh in-daemon MCP session (never persist MCPToken).
			convHistoryEffective = rec.Lead && rec.ConvHistoryAccess
		} else {
			convHistoryEffective = rec.Lead && rec.MCPToken != "" && rec.MCPHolder == rec.HolderID && rec.MCPConvHistoryAccess
		}
	} else {
		c.decideExecCutover(rec, def, &spec, mcpEnv)
		convHistoryEffective = rec.Lead && rec.ConvHistoryAccess
	}
	c.setStatus(func() { c.convHistoryAccessEffective = convHistoryEffective })
	c.r.markMCPConvHistoryAccess(rec.ReplyID, convHistoryEffective)
	computerUseEffective := leadComputerUseAccess(rec, attach, durable)
	computerUseRemoteEffective := leadComputerUseRemoteAccess(rec, attach, durable)
	c.setStatus(func() {
		c.computerUseAccessEffective = computerUseEffective
		c.computerUseRemoteAccessEffective = computerUseRemoteEffective
	})
	c.r.markMCPComputerUseAccess(rec.ReplyID, computerUseEffective)
	c.r.markMCPComputerUseRemoteAccess(rec.ReplyID, computerUseRemoteEffective)
	cutover = spec.ExecCutover
	if durable || life.RestartLeadOnPermissionChange {
		spec.PermissionLevel = level
	}
	if source == "explicit" {
		spec.PermissionLevel = level
		if mode := c.r.permissionPolicy(rec.Backend).nativeMode(level); mode != "" {
			if c.r.configuredLeadApprovalStrategy(rec, c.dir) == ApprovalStrategyNativeAuto {
				mode = "auto"
			}
			spec.Lead.PermissionMode = mode
		}
	}
	if mode := c.cutoverLaunchMode(); mode != "" {
		// The cutover's native mode wins over the saved one, which stays on
		// record for a start outside the cutover.
		spec.Lead.PermissionMode = mode
	}
	if !attach {
		c.permissionNudge(level, false, "")
	}

	launchRec := rec
	launchRec.PermissionMode = spec.Lead.PermissionMode
	if mode := c.r.companionLaunchMode(launchRec); mode != "" {
		spec.Lead.PermissionMode = mode
		spec.PermissionLevel = c.r.permissionPolicy(rec.Backend).legacyLevelForRole(mode, rec.CompanionRole)
	}
	if rec.CompanionRole == companionRoleRigStudio {
		// Studio policy wins over explicit selections and exec-cutover preferences.
		spec.Lead.PermissionMode = c.r.permissionPolicy(rec.Backend).RigStudioMode
		if durable {
			level = PermissionWorkdirWrite
			spec.PermissionLevel = PermissionWorkdirWrite
		} else {
			spec.PermissionLevel = ""
		}
	}
	if !attach {
		c.decideFSCutover(rec, def, &spec, level)
	}
	c.decideScratchWrites(rec, def, &spec, level)
	oldHarnessRecord := rec
	var harnessParts HarnessInstructionParts
	harnessSetup := !attach && life.ComposedLeadInstructions && c.r.opts.HarnessInstructions != nil && harnessInstructionsEligible(rec)
	if harnessSetup {
		harnessParts = c.r.resolveHarnessInstructions(rec)
	}
	resumedInstructions := spec.SessionID != "" || spec.SessionFile != ""
	nativeReadsRemoved = c.nativeReadsRemovedForStart(spec)
	plannedNativeAuto := !attach && c.r.configuredLeadApprovalStrategy(rec, c.dir) == ApprovalStrategyNativeAuto && spec.Lead.PermissionMode == "auto" && (c.r.opts.LeadNativeAutoAllowedTools != nil || c.r.opts.LeadNativeAutoAllowedToolsWithMode != nil)
	launchExposure = WorkerToolExposure{Conversation: rec.ReplyID, NativeReadsRemoved: nativeReadsRemoved, WorkflowMode: workflowMode, ApprovalStrategy: ApprovalStrategyManual}
	if plannedNativeAuto {
		launchExposure.ApprovalStrategy = ApprovalStrategyNativeAuto
	}
	if !attach && spec.MCPSession != nil {
		exposure := &launchExposure
		c.r.mu.Lock()
		if token := c.r.mcpMarkTargetLocked(rec.ReplyID); token != nil {
			exposure.FileWrites = token.fileWrites
		}
		c.r.mu.Unlock()
		if spec.ExecCutover {
			exposure.ExecCutover = rec.Backend
		}
	}
	if !attach && spec.MCPSession != nil && c.r.opts.WorkerToolProjection != nil {
		projection, projectionErr := c.r.opts.WorkerToolProjection(rec.Backend, rec.workDir(), rec.WSKey, def.WSTools, level, false, launchExposure)
		if projectionErr != nil {
			// Static approvals grant no authority. Keep legacy lead launches
			// available if their optional render fails, as for the manual.
			fmt.Fprintf(c.r.opts.Log, "agent %s: lead tool projection degraded: %v\n", rec.ReplyID, projectionErr)
		} else {
			spec.workerDirectTools = projection.DirectTools
			spec.prepareMode, spec.prepareListingNarrowed = projection.PrepareMode, projection.Narrowed
		}
	}
	// The posture this launch composes, published once the start succeeds.
	// Read before any render, and also for a launch that renders no manual:
	// the workflow_manual tool the prompt then names renders the same posture.
	posture := ""
	if !attach {
		posture = c.manualDelegationPosture(rec)
		if life.ComposedLeadInstructions {
			instructions := ""
			instrBytes := 0
			// Written on every launch, --resume included, so each process
			// carries the key and manual through the registered adapter
			// instruction-file mechanism.
			if rec.CompanionRole != "" && rec.CompanionRole != companionRoleWork {
				instructions, instrBytes, err = composeCompanionInstructionsWithBytes(c.dir, rec)
			} else {
				instructions, instrBytes, err = composeLeadInstructionsWithBytes(c.dir, rec, launchManual(), c.r.subagentSteer(rec), c.r.opts.Backends[rec.Backend].PlaybookCommands, hostedExecLockedAvailable(rec, def, level, spec.ExecCutover, life), c.r.scratchGuidance(rec, level, spec.ScratchWrites), harnessParts.Text(), c.importHandoffInstructions(nativeReadsRemoved))
			}
			if err != nil {
				c.r.revokeToken(rec.ReplyID)
				c.spawning = false
				c.writeRegistration()
				return err
			}

			spec.Instructions, spec.instructionsBytes = instructions, instrBytes
		}
	}
	if plannedNativeAuto {
		launchRec := rec
		launchRec.ComputerUseRemoteAccess = computerUseRemoteEffective
		launchRec.ExecCutoverHolder = cutoverHolder(spec.ExecCutover, "launch")
		launchRec.NativeReadsRemovedHolder = cutoverHolder(nativeReadsRemoved, "launch")
		allowed, err := c.r.leadNativeAutoAllowedTools(launchRec, workflowMode)
		if err != nil || len(allowed) == 0 {
			c.spawning = false
			c.writeRegistration()
			c.r.revokeToken(rec.ReplyID)
			if err != nil {
				return fmt.Errorf("native auto MCP allowlist: %w", err)
			}
			return errors.New("native auto requires a nonempty MCP tool allowlist")
		}
		spec.ApprovalStrategy = ApprovalStrategyNativeAuto
		spec.Lead.NativeAutoAllowedTools = allowed
		launchedAuto = true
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
	// A delayed launch must never install a prompt captured under an
	// earlier board mode, even when it resumes a stopped session.
	if !attach && (rec.BoardSidecarEnabled != c.rec.BoardSidecarEnabled ||
		rec.BoardSidecarEnabled && (!rec.topLevelInteractiveLead() || c.r.isChildRecord(rec))) {
		c.r.revokeToken(rec.ReplyID)
		c.spawning = false
		c.writeRegistration()
		return conflict("whiteboard sidecar settings changed during launch")
	}
	proc, err := c.startBackend(spec)
	if c.spawning {
		c.spawning = false
		// The spawn settled: its row, written below with the process on
		// success, says stopped again when there is none.
		defer func() {
			if c.proc == nil {
				c.writeRegistration()
			}
		}()
	}
	if err != nil {
		c.r.revokeToken(rec.ReplyID)
		if attach && spec.Holder.proc != nil {
			spec.Holder.proc.Detach()
		}
		if spawned {
			c.rollbackHolderStart(spec.Holder)
		}
		return err
	}
	hp, ok := proc.(holderProcess)
	id, pid, held := "", 0, false
	if ok {
		id, pid, held = hp.HolderInfo()
	}
	if !held && !durable {
		if attach {
			if ok {
				hp.Detach()
			}
		} else {
			_ = proc.Close()
		}
		c.r.revokeToken(rec.ReplyID)
		return fmt.Errorf("the %s backend did not start the process under a session holder", rec.Backend)
	}
	// A process-scoped observation cannot carry into a new process or holder
	// attach. Replay/open reports repopulate it; silence stays unknown.
	activeMode := ""
	if live, ok := proc.(liveLeadMode); ok {
		activeMode = live.activePermissionMode()
	}
	if attach {
		catalogHash = readInstalledCatalogHash(c.dir)
	}
	c.setStatus(func() {
		c.proc, c.activeMode, c.dashboardControlEffective = proc, activeMode, dashboardControlEffective
		c.procGen++
		c.failedStart = nil
		c.startCredGen = startCredGen
		c.installedCatalogHash = catalogHash
		c.launchedNativeAuto = launchedAuto
		if !attach {
			c.installedLeadSections = sections
		}
	})
	if c.r.escalations != nil {
		c.r.escalations.rootStarted(rec.ReplyID)
	}

	installed = true
	if !attach {
		c.stampLaunchPosture(posture, !resumedInstructions || life.ResumeReappliesInstructions)
	}
	c.installedWhiteboardGuidance = !attach && guidance
	if !attach {
		c.events = proc.Events()
	}
	if durable {
		c.bindDurableMCP(spec.MCPSession, rec, proc, level)
		// See startWorker: the daemon's filtered environment is the hosted loop's.
		spec.MCPSession.Started(durableEnv(c.r.environ()), 0)
	}
	c.idleAfter = c.resolveLeadIdleTimeout(rec, def)
	if attach {
		c.clearReplay()
		c.replaying, c.seq = true, rec.HolderSeq
		c.wsToolLoss = wsToolLossState{attachSeq: rec.HolderSeq}
		return nil
	}
	c.authRefreshLaunched()
	// A pending restore already carries state. Queue startup state for the
	// first model turn after a launch, including when the harness resumes.
	if (rec.CompanionRole == "" || rec.CompanionRole == companionRoleWork) && c.r.opts.LeadSessionState != nil &&
		!strings.HasPrefix(c.compactNote, restartRestoreMarker) &&
		!strings.HasPrefix(c.compactNote, compactionRestoreMarker) &&
		!strings.HasPrefix(c.compactNote, "<ws-restore cause=\"compaction\"") &&
		!strings.HasPrefix(c.compactNote, leadStartStateMarker) {
		c.compactNote = leadStartStateMarker + c.compactNote
	}
	c.dirtyModel, c.dirtyEffort, c.dirtyMode, c.dirtyPermission, c.reconcileMode = false, false, false, false, false
	c.steerSeq, c.steerAnswers = 0, 0
	c.seq, c.lineOpen, c.seqDirty, c.live.ringDirty = 0, 0, false, false
	c.update(func(rec *Record) {
		rec.resetHolder(id, pid)
		// This reset also runs after Spawned; retain only this spec's proof.
		if spec.ApprovalStrategy == ApprovalStrategyNativeAuto {
			rec.HolderNativeAutoID = id
			rec.HolderNativeAutoAttestation = leadNativeAutoAttestation(id, spec.Lead.NativeAutoAllowedTools)
		}
		c.r.applyHarnessInstructionsStamp(rec, harnessParts, harnessSetup, resumedInstructions, life.ResumeReappliesInstructions, oldHarnessRecord)
		// The durable-fresh marker has done its job once a start carrying
		// the minted id succeeded, whatever label this launch stamps:
		// the next launch is a genuine resume of a session that ran.
		if rec.WorkflowModeDurableFreshSessionID != "" && rec.WorkflowModeDurableFreshSessionID == spec.SessionID {
			rec.WorkflowModeDurableFreshSessionID = ""
		}
		if life.ComposedLeadInstructions && workflowMode != "" && c.workflowModeStampEligible {
			if c.workflowModeStampDeferred {
				// The rotation that owns this start publishes the stamp
				// only when the whole rotation completes; until then the
				// previous applied stamp stays authoritative, so a
				// checkpoint failure after this start cannot leave the
				// new mode stamped on a retired process. The binding
				// identity comes from the launch input (spec), never
				// from the live record, for the same stale-session
				// reason as the direct stamp below.
				c.workflowModeStagedStamp = &stagedWorkflowModeStamp{
					mode:        workflowMode,
					holderID:    id,
					sessionID:   spec.SessionID,
					sessionFile: spec.SessionFile,
				}
			} else {
				// Publish the workflow stamp only now that the start
				// succeeded, bound to the launch input (spec), not to
				// whatever session identity the record carries today:
				// a rotation clears SessionID in its fresh record while
				// the conv record still names the old session. A legacy
				// or untrusted resume captured the wsflow baseline without
				// stamp eligibility (captureWorkflowMode), so its record
				// stays unstamped / untouched until a fresh launch or an
				// explicit rotation earns a stamp.
				stampWorkflowMode(rec, workflowMode, id, spec.SessionID, spec.SessionFile)
			}
		}
		rec.ExecCutoverHolder = cutoverHolder(cutover, id)
		rec.NativeReadsRemovedHolder = cutoverHolder(nativeReadsRemoved, id)
		rec.SteerSeq, rec.SteerAnswers, rec.SteerAnswerSeq = 0, 0, 0
		if hasInjectedBytes {
			rec.InjectedPromptBytes = injectedBytes
		}
		rec.forgetMCP()
		if s := spec.MCPSession; s != nil && !durable {
			rec.MCPExtChatAccess = slices.Clone(extChatEffective)
			rec.MCPComputerUseAccess = computerUseEffective
			rec.MCPComputerUseRemoteAccess = computerUseRemoteEffective
			rec.MCPToken, rec.MCPURL, rec.MCPEnv, rec.MCPHolder, rec.MCPConvHistoryAccess, rec.MCPDashboardControl = s.Token, s.URL, mcpEnv, id, convHistoryEffective, dashboardControlEffective
			rec.MCPToolset = companionMCPToolset(rec.CompanionRole)
		}
	})
	if !c.workflowModeStampDeferred {
		// Launch settlement: the stamp above is published, so a config
		// edit that landed while this start was blocked now reads as a
		// fresh mismatch instead of mutating the captured launch. A
		// deferred (rotation-owned) stamp refreshes at its publish site.
		c.refreshWorkflowModeState()
	}
	c.writeRegistration()
	if rec.SessionID != "" || rec.SessionFile != "" {
		c.queryRecoveryUsage()
	}
	return nil
}

// retireHolder ends the holder the record names, if it still exists, and
// forgets it; an error means its process may still run, and no new one
// starts. A pending exit acknowledgement is no error: the process exited.
func (c *conv) retireHolder() error {
	id := c.rec.HolderID
	if id == "" {
		return nil
	}
	if !c.r.scanDone() {
		return wsholder.ErrUnknownHolderIncomplete
	}
	inventory := holderInventory(c.r.opts.Holders, id)
	if c.rec.Lead && !c.leadRetirementReady(id, inventory) {
		if c.rec.HolderID == "" {
			return nil // positive mismatch already dropped the association
		}
		if inventoryHasHolder(inventory, id) || inventory.Incomplete {
			return wsholder.ErrUnknownHolderIncomplete
		}
		// A complete census proves absence, without issuing Stop.
	} else if inventoryHasHolder(inventory, id) {
		if err := stopHolder(c.r.opts.Holders, id); err != nil && !exitAckPending(err) {
			return fmt.Errorf("the session's previous process could not be ended (holder %s): %w", id, err)
		}
	} else if inventory.Incomplete {
		return wsholder.ErrUnknownHolderIncomplete
	}
	c.update(func(rec *Record) {
		rec.resetHolder("", 0)
		if !rec.Lead {
			rec.HandedOffAt = ""
		}
	})
	c.writeRegistration()
	return nil
}

// The remaining launch-cwd ensure helpers mirror
// ensureLeadWithLaunchCwd (runner_create.go): prefer the store's optional
// WithCwd form per restore and fall back to the plain ensure.
func ensureCompanionLeadWithLaunchCwd(ks CompanionLeadKeyStore, root, key, role, cwd string) error {
	if withCwd, ok := ks.(CompanionMintCwdKeyStore); ok {
		return withCwd.EnsureCompanionLeadWithCwd(root, key, role, cwd)
	}
	return ks.EnsureCompanionLead(root, key, role)
}

func ensureKeyWithLaunchCwd(ks KeyStore, root, key, cwd string) error {
	if withCwd, ok := ks.(MintCwdKeyStore); ok {
		return withCwd.EnsureWithCwd(root, key, cwd)
	}
	return ks.Ensure(root, key)
}

func ensurePlaybookChildWithLaunchCwd(ks PlaybookChildKeyStore, root, key string, credential PlaybookCredential, cwd string) error {
	if withCwd, ok := ks.(PlaybookMintCwdKeyStore); ok {
		return withCwd.EnsurePlaybookChildWithCwd(root, key, credential, cwd)
	}
	return ks.EnsurePlaybookChild(root, key, credential)
}

func (c *conv) ensureLeadKey(rec Record) error {
	cwd := distinctLaunchCwd(rec.Root, rec.Cwd)
	if rec.CompanionRole != "" {
		if cks, ok := c.r.opts.LeadKeys.(CompanionLeadKeyStore); ok {
			return ensureCompanionLeadWithLaunchCwd(cks, rec.Root, rec.WSKey, rec.CompanionRole, cwd)
		}
	}
	return ensureLeadWithLaunchCwd(c.r.opts.LeadKeys, rec.Root, rec.WSKey, cwd)
}

// leadExtChatAccess restores discovery only for the process that owns the
// persisted token; durable processes mint a new token from desired policy.
func leadExtChatAccess(rec Record, attach, durable bool) []string {
	if !rec.Lead || rec.Parent != nil {
		return nil
	}
	if !attach || durable {
		return slices.Clone(rec.ExtChatAccess)
	}
	if rec.MCPToken != "" && rec.MCPHolder == rec.HolderID {
		return slices.Clone(rec.MCPExtChatAccess)
	}
	return nil
}
