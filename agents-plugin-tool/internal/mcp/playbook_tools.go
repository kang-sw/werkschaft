package mcp

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wsstate"
	"io/fs"
	"os"
	"strings"
)

// printPlaybook loads a playbook and returns its rendered body text inline.
//
// The caller's resolved delegation preference adds an invocation hint to the
// lead workflow manual (renderPlaybookBodyGrouped, selfExecuted), not an
// executor procedure: eligibility remains owned by lead-delegate.
//
// printPlaybook never mints child keys (mintRoot="").
//
// rsrcRoot selects the plugin resource tree.
// configOpts controls config-backed model alias resolution.
// overrideLookup: when non-nil, the session-keyed closure for resolving prompt
// override-point values; pass nil to render every override-point with its seed.
func printPlaybook(s *Server, rsrcRoot fs.FS, name string, callerContext map[string]string, configOpts wsconfig.Options, workflowLang string, overrideLookup overrideLookupFn) (string, string, error) {
	return printPlaybookForCaller(s, "", "", rsrcRoot, name, callerContext, configOpts, workflowLang, overrideLookup)
}

// printPlaybookForCaller is printPlaybook for the caller holding callerKey
// and selecting profile (see renderPlaybookBodyForCaller).
func printPlaybookForCaller(s *Server, callerKey, profile string, rsrcRoot fs.FS, name string, callerContext map[string]string, configOpts wsconfig.Options, workflowLang string, overrideLookup overrideLookupFn) (string, string, error) {
	return printPlaybookCollected(s, nil, callerKey, profile, rsrcRoot, name, callerContext, configOpts, workflowLang, overrideLookup)
}

// printPlaybookCollected is printPlaybookForCaller with an optional part
// collector (see renderPlaybookBodyCollected).
func printPlaybookCollected(s *Server, parts *preparePartCollector, callerKey, profile string, rsrcRoot fs.FS, name string, callerContext map[string]string, configOpts wsconfig.Options, workflowLang string, overrideLookup overrideLookupFn) (string, string, error) {
	configOpts = callerPlaybookConfigOptions(s, callerKey, configOpts)
	// playbook.read takes no tier spec — always "" (frontmatter tier).
	body, recommendedTier, err := renderPlaybookBodyCollected(s, parts, callerKey, profile, rsrcRoot, name, "", callerContext, configOpts, "", "", workflowLang, overrideLookup, "", true)
	if err != nil {
		return "", "", err
	}
	if name == workflowManualPlaybookName {
		// Shared by workflow_manual (RenderLeadManual) and playbook.read
		// (RenderLeadPlaybook); empty by default, so the manual is unchanged.
		block, err := s.tierRoutingManualBlock(callerKey, configOpts)
		if err != nil {
			return "", "", err
		}
		if block != "" {
			body = injectPartAtSectionEnd(body, tierRoutingManualHeading, parts.mark(tierRoutingPartID)+block)
		}
	}
	return body, recommendedTier, nil
}

// renderPlaybook loads a playbook, renders it (with optional child-key mint and
// splice), writes it to a worktree-scoped tmp file, and returns the file path.
// The caller hands this path to a host-native subagent.
//
// rsrcRoot selects plugin resources; worktreeRoot selects the artifact cache.
// mintRoot: when non-empty, caller is a lead and a child key is minted for the delegate.
// configOpts controls config-backed model alias resolution.
// overrideLookup: when non-nil, the session-keyed closure for resolving prompt
// override-point values; pass nil to render every override-point with its seed.
// tierOverride: when non-empty, replaces the playbook's frontmatter tier for
// this render only — see renderPlaybookBody and resolveEffectiveTier. Pass ""
// to leave frontmatter-tier behavior unchanged.
func renderPlaybook(s *Server, rsrcRoot fs.FS, worktreeRoot, name string, callerContext map[string]string, configOpts wsconfig.Options, mintRoot string, parentKey string, workflowLang string, overrideLookup overrideLookupFn, tierOverride string) (string, string, error) {
	path, _, recommendedTier, err := renderPlaybookWithPlan(s, "", "", rsrcRoot, worktreeRoot, name, callerContext, configOpts, mintRoot, parentKey, workflowLang, overrideLookup, tierOverride, "")
	return path, recommendedTier, err
}

// renderPlaybookWithPlan is renderPlaybook plus an optional write-once plan
// reservation. When planStem is non-empty it reserves an empty plan file under
// worktreeRoot through the plan path generator and ends the rendered body with
// a plan-path line naming it, returning that path as planPath. The plan is
// reserved only after the body rendered, and removed again when the prompt
// cannot be written, so a failed render never leaves an orphan plan that a
// later commit could pick up as a false contract. callerKey is the render
// caller's session key and profile its playbook profile (see
// renderPlaybookBodyForCaller).
func renderPlaybookWithPlan(s *Server, callerKey, profile string, rsrcRoot fs.FS, worktreeRoot, name string, callerContext map[string]string, configOpts wsconfig.Options, mintRoot string, parentKey string, workflowLang string, overrideLookup overrideLookupFn, tierOverride string, planStem string) (promptPath string, planPath string, recommendedTier string, err error) {
	return renderPlaybookWithPlanGrouped(s, callerKey, profile, rsrcRoot, worktreeRoot, name, "", callerContext, configOpts, mintRoot, parentKey, workflowLang, overrideLookup, tierOverride, planStem)
}

// renderPlaybookWithPlanGrouped is renderPlaybookWithPlan with an explicit tier
// group. name must be the pure stem: it keys the loader, the wsflow context
// bridge, and the tmp file name, and a ':' in a file name is invalid on Windows.
func renderPlaybookWithPlanGrouped(s *Server, callerKey, profile string, rsrcRoot fs.FS, worktreeRoot, name, group string, callerContext map[string]string, configOpts wsconfig.Options, mintRoot string, parentKey string, workflowLang string, overrideLookup overrideLookupFn, tierOverride string, planStem string) (promptPath string, planPath string, recommendedTier string, err error) {
	templateContext := callerContext
	var renderContext map[string]string
	if s.noAgentMode() && wsflowRenderEligibleStems[name] && len(callerContext) > 0 {
		// Phase 2 of wsflow convergence: legacy wsflow delegate callers pass
		// arbitrary context as prompt data. Preserve that behavior for undeclared
		// keys while allowing declared variables to render normally.
		declared, err := declaredPlaybookVariables(s, rsrcRoot, name, profile)
		if err != nil {
			return "", "", "", err
		}
		templateContext, renderContext = splitDeclaredRenderContext(callerContext, declared)
	}
	body, recommendedTier, err := renderPlaybookBodyGrouped(s, callerKey, profile, rsrcRoot, name, group, templateContext, configOpts, mintRoot, parentKey, workflowLang, overrideLookup, tierOverride, false)
	if err != nil {
		return "", "", "", err
	}
	body = appendRenderContext(body, renderContext)
	manager := wsstate.NewManager(s.stateOptions())
	if planStem != "" {
		plans, err := manager.GeneratePaths(worktreeRoot, "plan", []string{planStem})
		if err != nil {
			return "", "", "", fmt.Errorf("allocate plan path: %w", err)
		}
		planPath = plans[0].Path
		body = strings.TrimRight(body, "\n") + "\n\n" + planPathLinePrefix + planPath + "\n"
	}
	discardPlan := func() {
		if planPath != "" {
			_ = os.Remove(planPath)
		}
	}
	generated, err := manager.GeneratePaths(worktreeRoot, "prompt", []string{name})
	if err != nil {
		discardPlan()
		return "", "", "", fmt.Errorf("allocate playbook path: %w", err)
	}
	if err := os.WriteFile(generated[0].Path, []byte(body), 0o644); err != nil {
		discardPlan()
		return "", "", "", fmt.Errorf("write playbook %s: %w", generated[0].Path, err)
	}
	return generated[0].Path, planPath, recommendedTier, nil
}

// renderPlanStem decides whether a playbook.render call reserves a plan and
// under which stem. It consumes planStemContextKey from callerContext for the
// delegate-implementer stem whoever the caller is, so the key never reaches
// variable validation, and returns a stem only for a top-level lead (a lead
// key with no parent; a worker's key carries one) with an explicit non-blank
// plan_stem. The explicit stem is returned verbatim.
func renderPlanStem(name string, callerContext map[string]string, topLevelLead bool) (map[string]string, string) {
	if name != delegateImplementerPlaybookName {
		return callerContext, ""
	}
	stem, ok := callerContext[planStemContextKey]
	if ok {
		rest := make(map[string]string, len(callerContext)-1)
		for key, value := range callerContext {
			if key != planStemContextKey {
				rest[key] = value
			}
		}
		callerContext = rest
	}
	if !topLevelLead || strings.TrimSpace(stem) == "" {
		return callerContext, ""
	}
	return callerContext, stem
}

func declaredPlaybookVariables(s *Server, rsrcRoot fs.FS, name, profile string) (map[string]bool, error) {
	pb, err := wsrsrc.LoadFS(rsrcRoot, name, s.playbookHarness(), profile, nil)
	if err != nil {
		return nil, err
	}
	if pb.Meta.Kind == wsrsrc.KindInternal {
		return nil, wsrsrc.ErrPlaybookNotFound{Name: name}
	}
	declared := make(map[string]bool, len(pb.Meta.Variables))
	for _, variable := range pb.Meta.Variables {
		declared[variable] = true
	}
	return declared, nil
}

func splitDeclaredRenderContext(callerContext map[string]string, declared map[string]bool) (map[string]string, map[string]string) {
	templateContext := map[string]string{}
	renderContext := map[string]string{}
	for key, value := range callerContext {
		if declared[key] {
			templateContext[key] = value
			continue
		}
		renderContext[key] = value
	}
	if len(templateContext) == 0 {
		templateContext = nil
	}
	if len(renderContext) == 0 {
		renderContext = nil
	}
	return templateContext, renderContext
}

// readPlaybook is playbook.read's text for playbook name read with keyStr
// (empty for a keyless read) and callerContext: the rendered body with its
// knob variants and recommended tier, without the trailing newline the tool
// result adds.
func (s *Server) readPlaybook(name, keyStr string, callerContext map[string]string) (string, error) {
	// Old installed skill shims still read this stem from a newer daemon.
	// Resolve skillRef after the connection's namespace/command selection;
	// the retired resource must not be needed to serve this T0 redirect.
	if name == "lead-discuss" {
		return fmt.Sprintf("# Discuss (Retired)\n\n"+
			"`%s` has been retired into the workflow manual's\n"+
			"`### Discussion` section. Apply `### Discussion` and `### Asking the user`\n"+
			"from the manual already in your lead instructions (or load it via\n"+
			"`%s/workflow_manual` if absent); no separate playbook read is\n"+
			"needed.", s.skillRef(name), s.runtimeNamespace()), nil
	}
	if name == "lead-check-blockers" {
		return fmt.Sprintf("# Check Blockers (Retired)\n\n"+
			"`%s` has been retired into the workflow manual's\n"+
			"`### Discussion` section. Apply its **Blocker check** bullet from the manual\n"+
			"already in your lead instructions (or load it via `%s/workflow_manual` if\n"+
			"absent); no separate playbook read is needed.", s.skillRef(name), s.runtimeNamespace()), nil
	}
	if name == "lead-use-mailbox" {
		delivery := "The daemon delivers mail automatically to hosted sessions."
		if s.conversation == "" && !s.connectionDescriptor().leadRender && s.hostedSessionKey() == "" {
			delivery = fmt.Sprintf("The blocking `mailbox wait` CLI command for\n"+
				"this session is `%s`.", mailboxWaitCommandVar(s, keyStr))
		}
		return fmt.Sprintf("# Use Mailbox (Retired)\n\n"+
			"`%s` has been retired into the workflow manual's\n"+
			"`### Peer leads` section. Apply it from the manual already in your lead\n"+
			"instructions (or load it via `%s/workflow_manual` if absent); mailbox tool\n"+
			"parameters come from `%s/doc`. %s", s.skillRef(name), s.runtimeNamespace(), s.runtimeNamespace(), delivery), nil
	}
	if name == whiteboardViewsPlaybookName {
		return s.readWhiteboardViews(keyStr)
	}
	rsrcRoot, err := s.resolveRsrcRoot("")
	if err != nil {
		return "", err
	}
	printOverrideLookup, err := buildOverrideLookup(s, keyStr)
	if err != nil {
		return "", err
	}
	// Resolve workflow.lang for language-binding injection.
	printLangResolver := s.sessionResolver(keyStr, nil)
	printWorkflowLangRV, err := printLangResolver.Get(keyStr, wsconfig.ItemWorkflowLang)
	if err != nil {
		return "", err
	}
	printProfile, err := s.callerPlaybookProfile(keyStr)
	if err != nil {
		return "", err
	}
	body, recommendedTier, err := printPlaybookForCaller(s, strings.TrimSpace(keyStr), printProfile, rsrcRoot, name, callerContext, s.configOptions(), printWorkflowLangRV.Value, printOverrideLookup)
	if err != nil {
		return "", err
	}
	if name == whiteboardPlaybookName && s.sidecarLeadPrompt(keyStr) {
		// The shared renderer returned the guide. Diagram, emoji and XML
		// additions are for the executor's own read only.
		return body, nil
	}
	// Finish lead-block selection deferred by the shared renderer, once,
	// before knob injections and the command-syntax append. A failed proof
	// falls back to marker-only removal so no raw marker reaches an executor.
	if name == whiteboardPlaybookName {
		callerKey := strings.TrimSpace(keyStr)
		if s.boardSidecarCaller(callerKey) {
			body, err = selectWhiteboardLeadBlocks(body, s.liveBoardSidecarCaller(callerKey))
			if err != nil {
				return "", err
			}
		}
	}
	// The remaining manual knob variants run after rendering;
	// ticket knob markers resolve in the shared render core.
	knobResolver := s.sessionResolver(keyStr, builtinConfigDefaults())
	whiteboardOn, err := s.whiteboardEnabled(&knobResolver, keyStr)
	if err != nil {
		return "", err
	}
	trackerOn, err := s.trackerEnabled(&knobResolver, keyStr)
	if err != nil {
		return "", err
	}
	// The tracker section is never a spawned key's (as workflow_manual
	// renders it); its tools refuse that key, except a store's support
	// conversation, which the tracker gate admits.
	if entry, found := s.lookupSession(keyStr); found && trackerOn && !entry.isTopLevelLead() {
		reads, err := s.trackerSupportReadsTracker(keyStr, entry)
		if err != nil {
			return "", err
		}
		if !reads {
			trackerOn = false
		}
	}
	body, err = applyKnobVariants(s, rsrcRoot, name, body, whiteboardOn, trackerOn, keyStr, s.sessionConfigOptions(keyStr))
	if err != nil {
		return "", err
	}

	if name == trackerPlaybookName && s.sidecarLeadPrompt(keyStr) {
		section, err := commandSyntaxSection(rsrcRoot)
		if err != nil {
			return "", err
		}
		body = strings.TrimRight(body, "\n") + "\n\n" + trackerCommandSyntax(section)
	} else if name == whiteboardPlaybookName || name == trackerPlaybookName {
		if body, err = appendCommandSyntax(rsrcRoot, body); err != nil {
			return "", err
		}
	}
	// Live executors read the view grammar and recipes separately through
	// whiteboardViewsPlaybookName, keeping each response under host
	// tool-result truncation (see readWhiteboardViews).

	// Only an authenticated hosted top-level lead with a positively matched
	// installed section gets a pointer. RenderLeadPlaybook still returns the
	// body: the runner owns command framing and checks its installed snapshot.
	if pointer := wsrsrc.LeadSectionPointer(name, s.skillRef(name)); pointer != "" && keyStr != "" && s.hostedSessionKey() == keyStr {
		if entry, found := s.lookupSession(keyStr); found && entry.isTopLevelLead() {
			if installed, ok := s.agentRecordReader().(interface {
				InstalledLeadSection(string, string, string) bool
			}); ok && installed.InstalledLeadSection(keyStr, name, body) {
				return pointer + "\n\nIf the workflow manual is not in your context, load it with workflow_manual first.", nil
			}
		}
	}
	return withRecommendedTier(body, recommendedTier), nil
}

// readWhiteboardViews serves the ws-view grammar plus the executor-only
// view recipes as their own playbook.read response. Executors have no
// convention.read tool; splitting these out of the whiteboard read keeps
// each response under host MCP tool-result truncation (~10 KB), which a
// board-only executor cannot recover from a spill file. Lead renders and
// non-sidecar reads never receive the recipes, so a failed proof refuses
// with a pointer to the conventions instead of serving text.
func (s *Server) readWhiteboardViews(keyStr string) (string, error) {
	if !s.liveBoardSidecarCaller(strings.TrimSpace(keyStr)) {
		ns := s.runtimeNamespace()
		return "", fmt.Errorf("playbook.read: %q is served only to live board-sidecar whiteboard executors; "+
			"other callers read %s/convention.read(name: \"ws-view\") and %s/convention.read(name: \"ws-view-recipes\")",
			whiteboardViewsPlaybookName, ns, ns)
	}
	views, err := wsdoc.ReadConvention("ws-view")
	if err != nil {
		return "", err
	}
	recipes, err := wsdoc.ReadConvention("ws-view-recipes")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(views) + "\n\n" + strings.TrimSpace(recipes), nil
}

// Append after rendering so migration comments and template syntax stay literal.
func appendBootstrapTemplates(body, namespace string) (string, error) {
	for _, item := range []struct{ stem, title string }{
		{"lead-bootstrap-agents-template", "AGENTS.template.md"},
		{"lead-bootstrap-workflow", "WORKFLOW.md"},
	} {
		source, err := wsrsrc.ReadBootstrapTemplate(namespace, item.stem)
		if err != nil {
			return "", fmt.Errorf("load bootstrap %s: %w", item.title, err)
		}
		fence := "~~~~"
		for strings.Contains(source, fence) {
			fence += "~"
		}
		body += "\n\n## Shipped template: " + item.title + "\n\n" + fence + "markdown\n" + source
		if !strings.HasSuffix(source, "\n") {
			body += "\n"
		}
		body += fence + "\n"
	}
	return body, nil
}
