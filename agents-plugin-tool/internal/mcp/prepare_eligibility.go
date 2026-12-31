package mcp

import (
	"encoding/json"
	"slices"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// prepareEligibilitySnapshot captures one live capability view. Evaluation is
// read-only: no per-tool config resolution, profile recovery, or session reads.
// ck/sk also retain the legacy listing flags for off-mode byte parity.
type prepareEligibilitySnapshot struct {
	key                                                        string
	entry                                                      sessionEntry
	found                                                      bool
	ck                                                         codeCatalogKey
	sk                                                         codeSurfaceKey
	allowed, support                                           map[string]bool
	cronAllowed, guideAllowed, approvalAllowed, curlKeyAllowed bool
	scratchWrites, researchBackend                             bool
	convAvailable                                              bool
	boardChildSafe, exploreChildSafe                           bool
}

// livePrepareEligibilitySnapshot accepts an already resolved identity. Like
// palette inspection, it must not prepare authority or remember surface hashes.
// A keyless external connection is the bootstrap lead; an unknown supplied key
// remains a leaf. This grants no dispatch authority.
func (s *Server) livePrepareEligibilitySnapshot(key string, entry sessionEntry, found bool) prepareEligibilitySnapshot {
	s.initCodeModeConnection()
	if !found {
		entry = sessionEntry{scope: roleLeaf}
		if key == "" && s.connectionSessionKey() == "" {
			entry.scope = roleLead
		}
	}
	ck, sk := s.codeModeCapabilityKeysFor(key, entry, s.inspectCodeModeAuthority(key, entry))
	return s.prepareEligibilitySnapshotFor(key, entry, found, ck, sk)
}

// Discovery never promotes an unresolved identity to the bootstrap lead.
// Direct discovery uses direct file-read capabilities; docs retain inner E.
func (s *Server) discoveryPrepareEligibilitySnapshot(key string, entry sessionEntry, found, direct bool) prepareEligibilitySnapshot {
	s.initCodeModeConnection()
	if !found {
		entry = sessionEntry{scope: roleLeaf}
	}
	ck, sk := s.codeModeCapabilityKeysFor(key, entry, s.inspectCodeModeAuthority(key, entry))
	snapshot := s.prepareEligibilitySnapshotFor(key, entry, found, ck, sk)
	if direct {
		return s.directPrepareEligibilitySnapshot(snapshot)
	}
	return snapshot
}

// Direct surfaces must not advertise file reads admitted only inside ws/do.
// Keep the inner snapshot intact for catalogs, palettes, docs and dispatch.
func (s *Server) directPrepareEligibilitySnapshot(snapshot prepareEligibilitySnapshot) prepareEligibilitySnapshot {
	snapshot.ck.FSRead = s.fsReadDirectForRole(snapshot.entry)
	return snapshot
}

// prepareCapabilityDiagnostic checks the payload's read route and scratch
// binding, independently of direct discovery, baseline B, and unlocked U.
// Capability-key construction calls this on its existing snapshot; never
// resolve effective mode here (that would rebuild those keys recursively).
func (s *Server) prepareCapabilityDiagnostic(snapshot prepareEligibilitySnapshot) string {
	// A direct discovery snapshot may have hidden hosted inner-only reads.
	snapshot.ck.FSRead = s.fsReadInnerForRole(snapshot.entry)
	read := s.sessionToolEligibility(snapshot, "fs.read").Eligible
	if read && !s.fsReadDirectForRole(snapshot.entry) {
		read = s.codeModeEnabledForKey(snapshot.key) && s.resolveCodeMode(snapshot.key) &&
			!s.codeModeBypassConnection() && !s.codeModeBypassEntry(snapshot.entry) &&
			s.sessionToolEligibility(snapshot, "do").Eligible
	}
	scratch := s.fileWrites != nil && s.fileWrites.Scratch.Enabled() && s.fileWrites.Scratch.SessionDir() != ""
	missing := ""
	if !read {
		missing = "underlying fs.read capability"
	}
	if !scratch {
		if missing != "" {
			missing += " and "
		}
		missing += "daemon scratch binding"
	}
	if missing == "" {
		return ""
	}
	return "prepare_unavailable: missing " + missing + "; use a hosted session with these capabilities."
}

// prepareEligibilitySnapshotFor reuses the catalog's live keys without taking
// codeCatalog.mu: catalog misses already hold that lock when projecting tools.
func (s *Server) prepareEligibilitySnapshotFor(key string, entry sessionEntry, found bool, ck codeCatalogKey, sk codeSurfaceKey) prepareEligibilitySnapshot {
	if !found {
		entry = sessionEntry{scope: ck.Role, companionRole: ck.CompanionRole}
	}
	snapshot := prepareEligibilitySnapshot{
		key: key, entry: entry, found: found, ck: ck, sk: sk,
		guideAllowed:    s.daemonControlCallRefusal(daemonTabsTool) == "",
		approvalAllowed: s.agentApprovalAccessRefusal(agentDecideApprovalTool) == "",
		curlKeyAllowed:  !s.curlKeyRefused(entry),
		scratchWrites:   s.scratchWritesAdmitted(),
		researchBackend: s.webResearchBackend(),
		convAvailable:   s.conversation != "" && s.conv != nil,
	}
	_ = json.Unmarshal([]byte(ck.ExplicitAllowedKey), &snapshot.allowed)
	_ = json.Unmarshal([]byte(sk.TrackerSupportKey), &snapshot.support)
	if ck.ReadOnly {
		// These are the only ChildSafe exceptions requiring keyed board recovery.
		snapshot.boardChildSafe = s.readOnlyChildSafeRefusal(whiteboardExecuteTool) == ""
		snapshot.exploreChildSafe = s.readOnlyChildSafeRefusal(whiteboardExploreTool) == ""
	}
	if ck.PrepareEnabled && s.conversation != "" {
		if scheduler := s.cronScheduler(); scheduler != nil {
			lead, err := scheduler.IsLead(s.conversation)
			snapshot.cronAllowed = err == nil && lead
		}
	}
	return snapshot
}

// sessionToolEligibility is E, independent of baseline B and unlocked U.
// DirectOnly denotes native-auto execution policy, never a workaround for a
// permission or ChildSafe denial. do/call are envelopes, outside P and D.
func (s *Server) sessionToolEligibility(snapshot prepareEligibilitySnapshot, canonicalName string) ToolEligibility {
	return s.sessionToolEligibilityForDispatch(snapshot, canonicalName, false)
}

// Adapter-only tools remain outside model discovery E. Direct adapter calls
// share every authority/feature check below, bypassing only that hiding rule.
func (s *Server) sessionToolEligibilityForDispatch(snapshot prepareEligibilitySnapshot, canonicalName string, adapter bool) ToolEligibility {
	eligibility := s.sessionToolPolicyEligibilityForDispatch(snapshot, canonicalName, adapter)
	if eligibility.Eligible && s.canonicalInnerToolName(canonicalName) == prepareTool && s.prepareCapabilityDiagnostic(snapshot) != "" {
		return ToolEligibility{Reason: "prepare_unavailable"}
	}
	return eligibility
}

// Pending claims resolve enforce intent before their daemon binding exists.
// Only confirmation policy bypasses the live prepare capability check above;
// every discovery and dispatch caller uses sessionToolEligibility instead.
func (s *Server) sessionToolPolicyEligibilityForDispatch(snapshot prepareEligibilitySnapshot, canonicalName string, adapter bool) ToolEligibility {
	name := s.canonicalInnerToolName(canonicalName)
	ck, sk, entry := snapshot.ck, snapshot.sk, snapshot.entry
	if name == wsagent.FSPipeTool && !ck.FSPipe {
		return ToolEligibility{Reason: "fs_pipe_disabled"}
	}
	deny := func(reason string) ToolEligibility { return ToolEligibility{Reason: reason} }
	if _, known := readOnlyTool(name); !known {
		return deny("unknown_tool")
	}
	if s.workflowMode().HidesTool(name) {
		return deny("workflow_mode")
	}
	if !s.toolSchemaVisible(name) || isDeprecatedHiddenTool(name) || isAdapterOnlyTool(name) && !adapter {
		return deny("hidden_tool")
	}
	cutover := isFSWriteTool(name) && ck.FSWrite || isFSReadTool(name) && ck.FSRead ||
		isWebFetchTool(name) && sk.WebFetch || isWebResearchTool(name) && sk.WebResearch ||
		slices.Contains(cutoverExecTools, name) && ck.ExecListed &&
			(!ck.RefuseReadOnlyExec || name != "exec.run" && name != "exec.locked" && name != "exec.shell" && name != "exec.write")
	if permanentlyHiddenTool(name) && !cutover {
		return deny("connection_capability")
	}
	if userCommandTool(name) && !ck.UserCommandsListed || isAgentTool(name) && !ck.AgentListed {
		return deny("connection_capability")
	}
	if isDaemonControlTool(name) && !(sk.DaemonControlLive || isDaemonGuideTool(name) && snapshot.guideAllowed) {
		return deny("daemon_access")
	}
	if isExtChatTool(name) && (sk.ExtChatLiveKey == "" || sk.ExtChatLiveKey == "null" || sk.ExtChatLiveKey == "[]") {
		return deny("ext_chat_access")
	}
	if isCurlTool(name) && (!sk.CurlAccessLive || !snapshot.curlKeyAllowed) {
		return deny("curl_access")
	}
	if name == computerUseTool && !sk.ComputerUseLive {
		return deny("computer_use_access")
	}
	if isConvTool(name) {
		admitted := sk.ConvLive || sk.CompanionWorkConv && name != convRevealTool
		if isConvPeekTool(name) {
			admitted = sk.CompanionWorkConv && sk.ConvPeekAvailable
		}
		if !snapshot.convAvailable || !admitted {
			return deny("conversation_access")
		}
	}
	if isTranscriptTool(name) && !ck.TranscriptListed {
		return deny("transcript_access")
	}
	// Equivalent to toolAllowed, using the already-decoded connection allowlist.
	if s.routerExplore && !s.routerTool(name) ||
		name == routerEscalateTool && (!s.routerExplore || s.routerBoard != nil) ||
		ck.NoAgent && noAgentHiddenTool(name) {
		return deny("connection_profile")
	}
	if name == "call" {
		if !s.connectionDescriptor().callFallback {
			return deny("connection_profile")
		}
	} else if len(snapshot.allowed) > 0 {
		if !snapshot.allowed[name] {
			return deny("explicit_allowlist")
		}
	} else if hiddenUnlessAllowlisted(name) {
		return deny("explicit_allowlist")
	}
	if name == agentDecideApprovalTool && !snapshot.approvalAllowed ||
		ck.ReadOnly && (readOnlyRefusedTool(name, nil) || name == "exec.spawn") {
		return deny("permission")
	}
	childSafe := name == wsagent.FSPipeTool && ck.FSPipe || slices.Contains(wsagent.ChildSafeWSTools, name) ||
		isWebResearchTool(name) && snapshot.researchBackend ||
		isFSWriteTool(name) && snapshot.scratchWrites ||
		ck.ImmutableReadOnly && slices.Contains([]string{"exec.run", "exec.shell", "exec.list", "exec.tail", "exec.stop"}, name) ||
		name == whiteboardExecuteTool && snapshot.boardChildSafe ||
		name == whiteboardExploreTool && snapshot.exploreChildSafe ||
		(name == "whiteboard.update" || name == whiteboardExploreTool) && ck.Board.Sidecar
	if ck.ReadOnly && !childSafe {
		return deny("read_only_child_safe")
	}
	if s.companionMarkerAllowsTool(entry, name) != "" {
		return deny("companion_role")
	}
	workerByToken := (isPiTool(name) || isAgentTool(name)) && ck.WorkerForwards
	if entry.scope != roleLead && !workerByToken && (isLeadOnlyTool(name) || !roleAllowsTool(entry.scope, name)) {
		return deny("session_role")
	}
	if (isNoteMutationTool(name) || name == sessionCallUserTool || isDaemonControlTool(name) || name == whiteboardLoadTool) && !ck.TopLevelLead {
		return deny("top_level_lead")
	}
	if name == sessionOpenCardTool && !ck.OpenCardListed ||
		ck.PrepareEnabled && name == httpAuthRequestSecretTool && (!ck.TopLevelLead || ck.CompanionRole != "") {
		return deny("top_level_lead")
	}
	if name == prepareTool && !ck.PrepareEnabled {
		return deny("prepare_disabled")
	}
	if ck.PrepareEnabled && (ck.Board.SidecarMarked && (!ck.Board.Sidecar || !isBoardSidecarTool(name)) ||
		ck.Board.ExplorerMarked && (!ck.Board.Explorer || !isBoardExplorerTool(name) && name != "do" && name != "doc" && name != "call")) {
		return deny("board_profile")
	}
	if !ck.Board.visible(name) ||
		name == whiteboardExploreTool && !ck.Board.NestedExplore && (!ck.TopLevelLead || !ck.AgentListed || ck.WorkerForwards) ||
		isWhiteboardTool(name) && (!ck.WhiteboardAllowed || ck.BoardExplorer && !isBoardExplorerTool(name)) {
		return deny("whiteboard_access")
	}
	if (isTrackerTool(name) || isWikiTool(name) || name == trackerShowTool || name == trackerUITool) && !ck.TopLevelLead && !snapshot.support[name] {
		return deny("tracker_access")
	}
	if ck.CompanionRole == CompanionRoleBody &&
		(ck.CompanionPosture == wsdashboard.CompanionPosturePhone && !companionBodyPhonePostureAllows(name) ||
			ck.CompanionPosture != wsdashboard.CompanionPosturePhone && (name == companionPhoneReadTool || name == companionPhoneSendTool)) {
		return deny("companion_posture")
	}
	if ck.PrepareEnabled && name == "cron" && !snapshot.cronAllowed {
		return deny("cron_access")
	}
	envelope := name == "do" || name == "call"
	direct := !envelope && ck.NativeAuto && wsagent.IsNativeAutoIndirectBlockedExec(name)
	result := ToolEligibility{Eligible: true, DirectOnly: direct, InnerAllowed: !envelope && !direct}
	if direct {
		result.Reason = "native_auto_direct"
	}
	return result
}

// projectEligibleTools is shared by active inner discovery and call discovery.
// Legacy discovery retains envelope entries; execution admission is unchanged.
func (s *Server) projectEligibleTools(snapshot prepareEligibilitySnapshot, inner bool) []map[string]any {
	descriptor := s.connectionDescriptor()
	var visible []map[string]any
	for _, tool := range readOnlyTools() {
		name := tool["name"].(string)
		eligibility := s.sessionToolEligibility(snapshot, name)
		if !eligibility.Eligible || inner && !eligibility.InnerAllowed && (snapshot.ck.PrepareEnabled || eligibility.DirectOnly) {
			continue
		}
		visible = append(visible, projectToolDefinition(tool, descriptor.aliases.advertised(name), snapshot.ck.Namespace, isAgentTool(name) && snapshot.ck.WorkerForwards))
	}
	return visible
}
