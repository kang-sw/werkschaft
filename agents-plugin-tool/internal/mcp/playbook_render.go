// playbook_render.go renders playbook bodies and product mode sections.
package mcp

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

const (
	workflowManualStandaloneInvariant = "> **Session invariant:** keep `session_key` verbatim across compaction. After compaction or continuation, before any other workflow action, invoke `{{.SkillNamespace}}:lead-revive` once with that key."
	workflowManualHostedInvariant     = "> **Session invariant:** keep `session_key` verbatim across compaction. After compaction or continuation, resume from the `## Session State` the host delivers; no recovery command is needed."

	fullOnlyStart   = "<!-- ws:full-only:start -->"
	fullOnlyEnd     = "<!-- ws:full-only:end -->"
	wsflowOnlyStart = "<!-- ws:wsflow-only:start -->"
	wsflowOnlyEnd   = "<!-- ws:wsflow-only:end -->"
	hostedOnlyStart = "<!-- ws:hosted-only:start -->"
	hostedOnlyEnd   = "<!-- ws:hosted-only:end -->"
	nativeOnlyStart = "<!-- ws:native-only:start -->"
	nativeOnlyEnd   = "<!-- ws:native-only:end -->"

	leadOnlyStart = "<!-- lead-only -->"
	leadOnlyEnd   = "<!-- /lead-only -->"
)

// selectPlaybookBlocks selects sections for the product and delegation surface.
// Hosted sections still check live discovery because older binaries may read
// these resources from a dev checkout, and a forwarder may target an old daemon.
func selectPlaybookBlocks(body string, noAgent, daemonAgents bool) string {
	lines := strings.Split(body, "\n")
	filtered := make([]string, 0, len(lines))
	fullOnly := false
	wsflowOnly := false
	hostedOnly := false
	nativeOnly := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case fullOnlyStart:
			fullOnly = true
			continue
		case fullOnlyEnd:
			fullOnly = false
			continue
		case wsflowOnlyStart:
			wsflowOnly = true
			continue
		case wsflowOnlyEnd:
			wsflowOnly = false
			continue
		case hostedOnlyStart:
			hostedOnly = true
			continue
		case hostedOnlyEnd:
			hostedOnly = false
			continue
		case nativeOnlyStart:
			nativeOnly = true
			continue
		case nativeOnlyEnd:
			nativeOnly = false
			continue
		}
		if (fullOnly && noAgent) || (wsflowOnly && !noAgent) || (hostedOnly && !daemonAgents) || (nativeOnly && daemonAgents) {
			continue
		}
		filtered = append(filtered, line)
	}
	return strings.Join(filtered, "\n")
}

// selectWhiteboardLeadBlocks resolves balanced standalone lead-only markers
// in a whiteboard body. A marker is a line whose trimmed form is exactly
// leadOnlyStart or leadOnlyEnd; markers on fenced lines are literal text.
// With sidecar, whole marked blocks are removed; otherwise only marker
// lines are removed and marked content is retained. Nested, stray-end, and
// unterminated sequences are errors. Retained lines keep their exact
// whitespace, except blank lines immediately after a removed span are
// dropped when the previous retained line is blank or the output is empty,
// so removal seams keep at most the blanks that preceded the span.
func selectWhiteboardLeadBlocks(body string, sidecar bool) (string, error) {
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	var fence markdownFence
	inLead, removed := false, false
	for i, line := range lines {
		if !fence.contains(line) {
			switch strings.TrimSpace(line) {
			case leadOnlyStart:
				if inLead {
					return "", fmt.Errorf("nested lead-only start marker at line %d", i+1)
				}
				inLead, removed = true, true
				continue
			case leadOnlyEnd:
				if !inLead {
					return "", fmt.Errorf("lead-only end marker without start at line %d", i+1)
				}
				inLead, removed = false, true
				continue
			}
		}
		if inLead && sidecar {
			removed = true
			continue
		}
		if removed && strings.TrimSpace(line) == "" && (len(out) == 0 || strings.TrimSpace(out[len(out)-1]) == "") {
			continue
		}
		out = append(out, line)
		if strings.TrimSpace(line) != "" {
			removed = false
		}
	}
	if inLead {
		return "", fmt.Errorf("unterminated lead-only block")
	}
	return strings.Join(out, "\n"), nil
}

// resolveRsrcRoot selects build-owned resources. The internal explicit path is
// only for authoring inspection; connection environment never selects it.
func (s *Server) resolveRsrcRoot(rsrcRootOverride string) (fs.FS, error) {
	if strings.TrimSpace(rsrcRootOverride) != "" {
		return os.DirFS(rsrcRootOverride), nil
	}
	return s.rsrcRoot()
}

// renderPlaybookBody is the shared core for printPlaybook and renderPlaybook.
// It loads the playbook once without substitution so include and overlay
// semantics stay in wsrsrc, then applies MCP-layer substitution. The MCP layer
// owns implicit namespace variables because their values come from runtime
// product mode rather than playbook frontmatter.
//
// The delegation tip is appended after substitution when meta.Delegates is true.
//
// rsrcRoot selects the plugin playbook, manifest, and includes.
// configOpts is forwarded to resolveModelVars; tests pass Options{CacheHome:tmpDir}.
//
// mintRoot: when non-empty, the caller is a lead and this function will mint a
// fresh child key (role taken from the playbook's Meta.Role) bound to mintRoot.
// The minted key is spliced as a clearly-delimited block into the rendered body
// so the delegate's ws calls are pre-keyed. When mintRoot is empty or the playbook
// role is not delegate-eligible, no key is minted and the body is unchanged.
//
// overrideLookup: when non-nil, a session-keyed resolver closure used to resolve
// override-point marker values before product-mode selection. Pass nil (e.g. from
// printPlaybook or unit tests that do not seed overrides) to render every
// override-point with its inline seed default.
//
// tierOverride: when non-empty, replaces the playbook's frontmatter tier for
// this render only — both RoleModel resolution and the recommended binding
// drive off it instead of pb.Meta.Tier. See resolveEffectiveTier. Pass "" to
// leave frontmatter-tier behavior unchanged (printPlaybook never overrides).
//
// Returns (body, recommendedTier, error): recommendedTier is the first-class tier
// declared in the playbook frontmatter, or tierOverride when supplied, surfaced
// so the caller can pick the delegate's model from one render call. For a
// caller that delegates through daemon-owned agent.spawn, a playbook that
// declares tier-role recommends <role>:<that tier> instead.
func renderPlaybookBody(s *Server, rsrcRoot fs.FS, name string, callerContext map[string]string, configOpts wsconfig.Options, mintRoot string, parentKey string, workflowLang string, overrideLookup overrideLookupFn, tierOverride string) (string, string, error) {
	return renderPlaybookBodyForCaller(s, "", "", rsrcRoot, name, callerContext, configOpts, mintRoot, parentKey, workflowLang, overrideLookup, tierOverride, false)
}

// renderPlaybookBodyForCaller is renderPlaybookBody for the caller holding
// callerKey (empty for a keyless render): the caller's own launch record, not
// only the connection's detected harness, selects its terminology row (see
// playbookTerminology). profile is the caller's playbook profile ("" for the
// base files; see callerPlaybookProfile). selfExecuted marks text the
// caller runs itself (playbook.read, workflow_manual), as opposed to a
// prompt rendered for another process (playbook.render): only that text
// takes a PreferNativeSubagent lead's native-first wording.
func renderPlaybookBodyForCaller(s *Server, callerKey, profile string, rsrcRoot fs.FS, name string, callerContext map[string]string, configOpts wsconfig.Options, mintRoot string, parentKey string, workflowLang string, overrideLookup overrideLookupFn, tierOverride string, selfExecuted bool, inline ...*inlinePlaybookRender) (string, string, error) {
	group := ""
	if len(inline) > 0 {
		group = inline[0].group
	}
	return renderPlaybookBodyGrouped(s, callerKey, profile, rsrcRoot, name, group, callerContext, configOpts, mintRoot, parentKey, workflowLang, overrideLookup, tierOverride, selfExecuted, inline...)
}

// renderPlaybookBodyGrouped is renderPlaybookBodyForCaller with an explicit
// tier group (from a <stem>:<group>[:<size>] spec). name is always the pure
// stem. A non-empty group replaces the playbook's tier role in the recommended
// tier; the size still comes from tierOverride or the playbook's own tier.
func renderPlaybookBodyGrouped(s *Server, callerKey, profile string, rsrcRoot fs.FS, name, group string, callerContext map[string]string, configOpts wsconfig.Options, mintRoot string, parentKey string, workflowLang string, overrideLookup overrideLookupFn, tierOverride string, selfExecuted bool, inline ...*inlinePlaybookRender) (string, string, error) {
	return renderPlaybookBodyCollected(s, nil, callerKey, profile, rsrcRoot, name, group, callerContext, configOpts, mintRoot, parentKey, workflowLang, overrideLookup, tierOverride, selfExecuted, inline...)
}

// renderPlaybookBodyCollected is renderPlaybookBodyGrouped with an optional
// part collector, which marks where each workflow manual part starts (see
// preparePartCollector). A nil collector leaves the body untouched.
func renderPlaybookBodyCollected(s *Server, parts *preparePartCollector, callerKey, profile string, rsrcRoot fs.FS, name, group string, callerContext map[string]string, configOpts wsconfig.Options, mintRoot string, parentKey string, workflowLang string, overrideLookup overrideLookupFn, tierOverride string, selfExecuted bool, inline ...*inlinePlaybookRender) (string, string, error) {
	return renderPlaybookBodyWithManualParts(s, parts, nil, callerKey, profile, rsrcRoot, name, group, callerContext, configOpts, mintRoot, parentKey, workflowLang, overrideLookup, tierOverride, selfExecuted, inline...)
}

// renderPlaybookBodyWithManualParts shares the canonical render pipeline with
// the explicit core-manual include selection. A nil selection is canonical;
// only renderLeadCoreBody supplies an alternate list.
func renderPlaybookBodyWithManualParts(s *Server, parts *preparePartCollector, manualParts []string, callerKey, profile string, rsrcRoot fs.FS, name, group string, callerContext map[string]string, configOpts wsconfig.Options, mintRoot string, parentKey string, workflowLang string, overrideLookup overrideLookupFn, tierOverride string, selfExecuted bool, inline ...*inlinePlaybookRender) (string, string, error) {
	coreManual := name == workflowManualPlaybookName && manualParts != nil
	if name != workflowManualPlaybookName {
		parts = nil
	}
	configOpts = callerPlaybookConfigOptions(s, callerKey, configOpts)
	descriptor, err := s.connectionDescriptorWithError()
	if err != nil {
		return "", "", err
	}
	harness := s.currentHarness()
	if harness == "" {
		harness = descriptor.manualHarness
	}
	// Hosted leads with playbook commands and agent.spawn children delegate
	// through the daemon, where their effective tool surface allows it.
	daemonAgents := false
	if s.agentListed() && s.toolAllowed("agent.spawn") {
		if (s.connectionOf(harness).ClientDaemonAgents && s.clientPiDaemonAgents()) || descriptor.playbookCommands {
			daemonAgents = true
		} else if callerKey != "" {
			var err error
			daemonAgents, err = s.callerDaemonAgents(callerKey)
			if err != nil {
				return "", "", err
			}
		}
	}
	// A PreferNativeSubagent lead resolves its live subagent delegation policy
	// (native-first vs prompt-only spawn-only, and same-harness avoidance) per
	// render, but only in text it executes itself: a rendered delegate runs
	// elsewhere and keeps the daemon-agent wording.
	policy := s.leadSubagentPolicy(descriptor, callerKey)
	leadPolicyActive := selfExecuted && daemonAgents && policy.Active
	nativeFirst := leadPolicyActive && policy.PreferNativeSubagent

	// One workflow.prefer_subagent read per render, shared by the vanilla
	// part list, ws:delegation selection, and the wsflow invocation hint.
	posture := newDelegationPosture(s, callerKey, configOpts)

	// Load without substitution so that the MCP layer can inject its reserved
	// namespace variables. Inline rendering also resolves the launch route.
	load := func(target string) (wsrsrc.LoadedPlaybook, error) {
		if daemonAgents && name == workflowManualPlaybookName {
			target = ""
		}
		if coreManual {
			// LoadPartsFS verifies both the main resource and every selected
			// include. Keep only the verified includes: the loader's canonical
			// main-body prefix has its own session invariant.
			var bodies []string
			loaded, err := wsrsrc.LoadPartsFS(rsrcRoot, name, target, profile, nil, manualParts, func(_ string, body string) (string, error) {
				bodies = append(bodies, strings.TrimSpace(body))
				return body, nil
			})
			if err != nil {
				return wsrsrc.LoadedPlaybook{}, err
			}
			includes := strings.Join(bodies, "\n\n")
			if includes == "" || !strings.HasSuffix(loaded.Body, includes) {
				return wsrsrc.LoadedPlaybook{}, fmt.Errorf("core manual: verified includes do not match loaded body")
			}
			loaded.Body = includes
			return loaded, nil
		}
		if name == workflowManualPlaybookName && s.vanillaManual() {
			prefer, err := posture.enabled()
			if err != nil {
				return wsrsrc.LoadedPlaybook{}, fmt.Errorf("resolve %s: %w", wsconfig.ItemWorkflowPreferSubagent, err)
			}
			return wsrsrc.LoadPartsFS(rsrcRoot, name, target, profile, nil, vanillaManualParts(prefer), parts.transform(adaptVanillaManualPart))
		}
		return wsrsrc.LoadPartsFS(rsrcRoot, name, target, profile, nil, nil, parts.transform(nil))
	}
	var inlineSize string
	var pb wsrsrc.LoadedPlaybook
	if len(inline) == 0 {
		pb, err = load(harness)
	} else {
		pb, harness, inlineSize, err = inline[0].loadPlaybook(name, harness, tierOverride, load)
	}
	if err != nil {
		return "", "", err
	}
	// ws:delegation blocks resolve once in the verified template body, before
	// the sidecar and hosted rewrites and before variable and override
	// substitution, so caller-injected text is never re-parsed for markers.
	if delegationPostureStems[name] {
		if pb.Body, err = selectDelegationBlocks(pb.Body, posture); err != nil {
			return "", "", fmt.Errorf("%s: %w", name, err)
		}
	}
	terminology := playbookTerminology(harness, daemonAgents, s.runtimeNamespace())
	if nativeFirst {
		terminology = nativeFirstTerminology(s.runtimeNamespace())
	} else if leadPolicyActive {
		terminology = spawnOnlyTerminology(s.runtimeNamespace(), policy.NativeSubagentTool, policy.AvoidSameHarnessSpawn)
	}
	if pb.Meta.Kind == wsrsrc.KindInternal {
		// A daemon-internal resource (a supervisor stage role) is no playbook.
		return "", "", wsrsrc.ErrPlaybookNotFound{Name: name}
	}
	// Explicit reads and file renders are lead-facing. Inline executor
	// and explorer launches must retain their own role instructions.
	sidecarManual := false
	if len(inline) == 0 {
		switch name {
		case whiteboardPlaybookName, whiteboardExecutorPlaybook, whiteboardExplorePlaybook, whiteboardStatusPlaybookName:
			if s.sidecarLeadPrompt(callerKey) {
				guide, err := s.executeGuideCollected(rsrcRoot, parts)
				return guide, "", err
			}
		case workflowManualPlaybookName, "lead-ticket", "lead-mockup", "lead-coauthor-paged-document":
			if !coreManual && s.sidecarLeadPrompt(callerKey) {
				pb.Body = executeLeadTemplate(name, pb.Body)
				sidecarManual = name == workflowManualPlaybookName
			}
		}
	}
	if descriptor.playbookCommands {
		if name == workflowManualPlaybookName {
			pb.Body = strings.ReplaceAll(pb.Body, workflowManualStandaloneInvariant, workflowManualHostedInvariant)
		}
		// Its sessions have no ws skills: a skill reference names the
		// dashboard command that runs the playbook (skillRef).
		pb.Body = strings.ReplaceAll(pb.Body, "{{.SkillNamespace}}:", "/")
	}

	// recommendedTier is the first-class tier declared in frontmatter, surfaced to
	// the caller as a host model-selection guide for the spawned subagent — unless
	// tierOverride replaces it for this render (validated, not coerced).
	recommendedTier, err := resolveEffectiveTier(pb.Meta.Tier, tierOverride, harness, configOpts)
	if err != nil {
		return "", "", err
	}
	if inlineSize != "" {
		recommendedTier = inlineSize
	}
	if group != "" {
		if err := requirePlaybookSize(name, group, recommendedTier); err != nil {
			return "", "", err
		}
	}
	// A scoped leaf playbook (explore) selects its delegating or leaf form
	// from the resolved size and the caller, before substitution so that
	// caller-injected text is never re-parsed for markers.
	delegateScope := s.delegateScopeMarker(pb.Meta, name, recommendedTier, callerKey, selfExecuted, daemonAgents, inline)
	if pb.Body, err = selectDelegateScopeBlocks(pb.Body, delegateScope != ""); err != nil {
		return "", "", fmt.Errorf("%s: %w", name, err)
	}

	if name == "fresh-reader-audit" && slices.Contains(pb.Meta.Variables, "AuditScope") {
		if v, ok := callerContext["AuditScope"]; !ok || strings.TrimSpace(v) == "" {
			withDefault := make(map[string]string, len(callerContext)+1)
			for k, v := range callerContext {
				withDefault[k] = v
			}
			withDefault["AuditScope"] = "none specified"
			callerContext = withDefault
		}
	}

	var guideVars map[string]string
	if strings.Contains(pb.Body, "{{.GuideTopics}}") || strings.Contains(pb.Body, "{{.GuideIndex}}") {
		topics, err := wsrsrc.GuideTopics(rsrcRoot)
		if err != nil {
			return "", "", err
		}
		guideVars = wsrsrc.GuideVars(topics)
	}
	var reviewRules string
	if slices.Contains(pb.Meta.Variables, "ReviewRules") {
		reviewRules, err = s.resolveReviewRulesVar(callerKey, configOpts)
		if err != nil {
			return "", "", err
		}
	}
	vars, err := buildPlaybookVars(pb.Meta.Variables, callerContext, harness, terminology, recommendedTier, configOpts, workflowLang, s.runtimeNamespace(), guideVars, reviewRules)
	if err != nil {
		return "", "", err
	}
	body, err := substitutePlaybookVars(pb.Body, pb.Meta.Variables, vars)
	if err != nil {
		return "", "", err
	}
	// The native/spawn-only rewrites patch legacy manual sentences; the
	// shared spawning-helpers part is in both manuals, so the rewrites
	// apply in vanilla mode too (their wsflow-only targets are no-ops
	// there). Vanilla-only parts already state their delegation and tier
	// wording.
	if leadPolicyActive && name == workflowManualPlaybookName {
		if nativeFirst {
			body = nativeFirstManual(body, s.runtimeNamespace())
		} else {
			body = spawnOnlyManual(body, s.runtimeNamespace(), policy.AvoidSameHarnessSpawn)
		}
	}
	if pb.Meta.Delegates && pb.Meta.Mailbox {
		spawnedWith := ""
		if nativeFirst {
			spawnedWith = s.runtimeNamespace() + "/agent.spawn` or `" + s.runtimeNamespace() + "/agent.spawn_playbook"
		}
		body += delegationTip(terminology, spawnedWith)
	}

	workerKey, workerCredential := "", ""
	// Unit 1: render-minted child key — only when caller is lead (mintRoot != "").
	if strings.TrimSpace(mintRoot) != "" {
		if childScope, ok := childRoleForPlaybookRole(pb.Meta.Role); ok && !(daemonAgents && childScope == roleDelegate) {
			resolved, err := s.resolveSession(sessionAccess{mode: sessionAccessMint, root: mintRoot, scope: childScope, parent: parentKey, prepareProfile: name})
			if err != nil {
				return "", "", fmt.Errorf("mint child session key: %w", err)
			}
			childKey := resolved.key
			workerKey = childKey
			if strings.ToLower(strings.TrimSpace(pb.Meta.Role)) == subleadPlaybookRole {
				if err := s.sessions.writeSubleadMarker(childKey, name); err != nil {
					return "", "", fmt.Errorf("mark sub-lead session key: %w", err)
				}
			}
			if strings.ToLower(strings.TrimSpace(pb.Meta.Role)) != subleadPlaybookRole {
				if err := s.sessions.writePlaybookMarker(childKey, name); err != nil {
					s.debugEvent("playbook_marker_write_failed", map[string]any{"error": err.Error()})
				}
			}
			// Splice a clearly-delimited credential block into the body so the
			// delegate's ws calls are pre-keyed. Prepended so the delegate sees
			// the key before any procedure text.
			// A worker-role child of a daemon agent.spawn caller holds two keys:
			// the delegate-scoped spawn key its system prompt names (which its
			// todo, agenda and compaction restore are bound to) and this
			// lead-scoped key for tools needing that additional scope.
			// Hosted delegates use only the runner key; native renders keep
			// the rendered key as their single credential.
			keyUse := "Use this key in all ws tool calls."
			if daemonAgents && childScope == roleLead {
				keyUse = "Use the runner's spawn key for session state and mailbox calls; use this rendered key only for a tool requiring its additional scope."
			}
			workerCredential = playbookCredential(childKey, keyUse)
			body = workerCredential + body
		}
	}

	modeKey := workerKey
	if modeKey == "" {
		modeKey = callerKey
	}
	_, workerRole := childRoleForPlaybookRole(pb.Meta.Role)
	// The shipped explore resource has a worker tier role but no credential role.
	// Recognize it only for prose; minting and permission rules stay unchanged.
	workerRole = workerRole || name == "explore" && pb.Meta.TierRole == "playbook-explore"
	if !selfExecuted && !daemonAgents && workerRole && !wsagent.PrepareExemptProfile(name) && s.effectivePrepareMode(modeKey) == PrepareModeEnforce {
		authority := s.prepareWorkerAuthority()
		reporting := false
		parentAddress := ""
		if entry, found := s.lookupSession(workerKey); workerKey != "" && found && pb.Meta.Mailbox {
			snapshot := s.livePrepareEligibilitySnapshot(workerKey, entry, found)
			if s.prepareReportingExempt(snapshot) {
				if parent, ok, err := s.callerRecord(entry.parent); err == nil && ok && parent.ClosedAt == "" && parent.ReplyID == wsmailbox.ReplyID(entry.parent) && wsmailbox.IsValidReplyID(parent.ReplyID) {
					reporting, parentAddress = true, parent.ReplyID
				}
			}
		}
		contract := wsagent.RenderWorkerPrepare(wsagent.WorkerPrepareContext{Authority: authority, McpNamespace: s.runtimeNamespace(), Reporting: reporting, AuthorityCeiling: true})
		if reporting {
			contract = fmt.Sprintf("Your direct parent's mailbox address is `id:%s`.\n\n", parentAddress) + contract
		}
		body = workerCredential + contract + "\n" + strings.TrimPrefix(body, workerCredential)
	}

	// ws:mode blocks resolve only in the alternate vanilla manual load,
	// per verified part in adaptVanillaManualPart before substitution, and
	// ws:delegation blocks resolve right after the load for the
	// delegationPostureStems only. No global pass runs here: unrelated and
	// legacy playbooks keep their bytes, and caller-injected text is never
	// re-parsed for markers.

	// Override-marker pass: runs before product-mode selection so that override
	// substitution operates on the shared body (including full-only sections)
	// before product-mode blocks are stripped. A nil lookup skips this pass and
	// every override-point renders its inline seed default.
	body = applyOverrideMarkers(body, harness, overrideLookup)
	// A pre-marker (0.50.7) lead-ticket resource states the auto-ack rule as
	// plain text that no override marker reaches.
	body, err = s.applyLegacyLeadTicketAutoAck(callerKey, name, body)
	if err != nil {
		return "", "", err
	}

	if !selfExecuted && !pb.Meta.Delegates {
		// The legacy line stays first so an older runner still strips every
		// spawn tool; a newer runner reads the scoped line beside it.
		if delegateScope != "" {
			body = delegateScope + "\n" + body
		}
		body = wsagent.PlaybookNoDelegatesMarker + "\n" + body
	}
	if !selfExecuted && !pb.Meta.Mailbox {
		body = wsagent.PlaybookNoMailboxMarker + "\n" + body
	}
	if !selfExecuted && pb.Meta.NoRepoContext {
		body = wsagent.PlaybookNoRepoContextMarker + "\n" + body
	}

	if !selfExecuted {
		if marker := wsagent.PlaybookMetaMarker(name, pb.Meta.Role); marker != "" {
			body = marker + "\n" + body
		}
	}

	// A daemon-agent caller is recommended the playbook's role tier, which
	// agent.spawn routes through agent.tier_routing; the body above used
	// the bare size either way.
	body = selectPlaybookBlocks(body, s.noAgentMode(), daemonAgents)
	if name == whiteboardPlaybookName {
		// A matching board-sidecar connection reading for itself defers
		// whole-block selection to readPlaybook's live-proof hook; every
		// other render (direct, file, keyless embedding) retains marked
		// content with only marker lines removed.
		deferred := selfExecuted && len(inline) == 0 && s != nil && s.boardSidecarCaller(strings.TrimSpace(callerKey))
		if !deferred {
			selected, err := selectWhiteboardLeadBlocks(body, false)
			if err != nil {
				return "", "", err
			}
			body = selected
		}
	}
	if sidecarManual {
		guide, err := s.executeGuideCollected(rsrcRoot, parts)
		if err != nil {
			return "", "", err
		}
		body = strings.TrimRight(body, "\n") + "\n\n" + guide
	}
	if name == "lead-bootstrap" {
		body, err = appendBootstrapTemplates(body, s.runtimeNamespace())
		if err != nil {
			return "", "", err
		}
	}
	if selfExecuted && name == workflowManualPlaybookName && !coreManual && !s.vanillaManual() {
		// The delegation preference adds an invocation hint, not an executor
		// procedure: eligibility remains owned by lead-delegate. In vanilla
		// the alternate parts carry the preference (vanilla-delegation,
		// included only when it resolves on), so the wsflow lead-delegate
		// skill hint is never injected there.
		enabled, err := posture.enabled()
		if err != nil {
			return "", "", fmt.Errorf("resolve %s: %w", wsconfig.ItemWorkflowPreferSubagent, err)
		}
		if enabled {
			body = injectAtSectionEnd(body, "### Spawning helpers", "Use `"+s.skillRef("lead-delegate")+"` for bounded investigation, diagnosis, drafting, and low-impact operational work to keep the lead's context lean.")
		}
	}
	return body, groupRecommendedTier(daemonAgents, group, pb.Meta.TierRole, recommendedTier), nil
}

func playbookCredential(key, use string) string {
	return "---\n" +
		"**Your ws session_key: `" + key + "`**\n" +
		use + " You are already authenticated; do not attempt to mint, log in, or escalate session credentials.\n" +
		"---\n\n"
}

func substitutePlaybookVars(body string, declared []string, vars map[string]string) (string, error) {
	declaredSet := make(map[string]bool, len(declared)+len(wsrsrc.ImplicitVariableNames))
	names := make([]string, 0, len(declared)+len(wsrsrc.ImplicitVariableNames))
	for _, name := range declared {
		if declaredSet[name] {
			continue
		}
		declaredSet[name] = true
		names = append(names, name)
	}
	for _, name := range wsrsrc.ImplicitVariableNames {
		if declaredSet[name] {
			continue
		}
		declaredSet[name] = true
		names = append(names, name)
	}

	for k := range vars {
		if !declaredSet[k] {
			return "", wsrsrc.ErrUndeclaredVar{Name: k}
		}
	}

	var pairs []string
	for _, name := range names {
		placeholder := "{{." + name + "}}"
		if !strings.Contains(body, placeholder) {
			continue
		}
		value, provided := vars[name]
		if !provided {
			return "", wsrsrc.ErrUnprovidedVar{Name: name}
		}
		pairs = append(pairs, placeholder, value)
	}

	result := body
	if len(pairs) > 0 {
		result = strings.NewReplacer(pairs...).Replace(body)
	}

	remaining := result
	for {
		idx := strings.Index(remaining, "{{.")
		if idx < 0 {
			break
		}
		end := strings.Index(remaining[idx:], "}}")
		if end < 0 {
			break
		}
		end += idx
		varName := remaining[idx+3 : end]
		if !declaredSet[varName] {
			return "", wsrsrc.ErrUndeclaredVar{Name: varName}
		}
		remaining = remaining[end+2:]
	}

	return result, nil
}

// callerPlaybookConfigOptions preserves explicit roots for fresh bootstrap renders.
func callerPlaybookConfigOptions(s *Server, key string, opts wsconfig.Options) wsconfig.Options {
	if root := s.sessionConfigOptions(key).RepoRoot; root != "" {
		opts.RepoRoot = root
	}
	return opts
}

// prepareWorkerAuthority describes a connection ceiling, never playbook-derived
// authority. Unknown or stale values describe inspect-only access.
func (s *Server) prepareWorkerAuthority() wsagent.PermissionLevel {
	if s.immutableReadOnlyWorker() || s.readOnlyAuthority() {
		return wsagent.PermissionReadOnly
	}
	level := wsagent.PermissionLevel(strings.TrimSpace(s.getenv(wsagent.EnvPermissionLevel)))
	if s.fileWrites != nil {
		level = wsagent.PermissionLevel(s.fileWrites.AuthorityForCall())
	} else if level == "" {
		// An unrestricted standalone connection has no explicit permission field.
		level = wsagent.PermissionFull
	}
	switch level {
	case wsagent.PermissionFull, wsagent.PermissionWorkdirWrite:
		return level
	default:
		return wsagent.PermissionReadOnly
	}
}
