package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// isLeadOnlyTool reports whether a tool is restricted to lead-scoped session
// keys. It is the authority for the keyed-gate escalation block. The bootstrap
// tool must be listed explicitly because it no longer lives under the
// `lead.*` prefix (260617 obscurity rename) — a prefix-only check would
// silently stop blocking it for non-lead keys. workflow_manual is likewise
// listed explicitly: delegate/leaf callers must not reach the handler (Phase 3a
// security hardening), mirroring the ferrule guard. workflow_state (260702) is
// gated the same way as its sibling workflow_manual: it is a cheaper view of
// the same lead-bootstrap/recovery surface, not a general todo/agenda
// accessor, so it stays lead-only even though the underlying todo.*/agenda.*
// data is itself scope-open. tickets.sage_stamp (260723 Phase 2, renamed from
// tickets.sage_record) is listed explicitly because it stays inside the
// `tickets.*` prefix (no dedicated prefix to gate on): it is the sole
// terminal writer of sage-review posture + the ## Blocked companion, and
// reviewers must never write frontmatter directly (single-writer property,
// {#260720-sage-gate-record-tools}) — this is new enforcement, not a
// preserved no-op, since the pre-rename tickets.sage_record was reachable by
// a delegate-scoped key. worktree.acquire and worktree.release are open to
// delegate keys (a spawned worker leases its own pooled checkout instead of
// a raw git worktree add) and refused for leaf keys (roleAllowsTool) and
// read-only authority (readOnlyRefusedTool); worktree.remove and
// worktree.list stay lead-only.
func isLeadOnlyTool(name string) bool {
	return name == computerUseTool || name == agentDecideApprovalTool || name == sessionCallUserTool || name == sessionOpenCardTool || name == httpAuthRequestSecretTool || sessionHireTool(name) || userCommandTool(name) || isPiTool(name) || isAgentTool(name) || isCompanionTool(name) || isCompanionMemoTool(name) || isDelegationReportTool(name) || isDaemonControlTool(name) || isConvTool(name) || isExtChatTool(name) || name == bootstrapToolName || name == "workflow_manual" || name == "workflow_state" || name == "tickets.sage_stamp" || name == "tickets.index_init" || name == "git.merge" || name == "worktree.remove" || name == "worktree.list" || strings.HasPrefix(name, "lead.") || workflowPreferenceWriterTool(name)
}

// Companion session capability markers ((1737)=a, (1744)=a, (1740), (1750)).
// Kept as separate, additive predicates beside isLeadOnlyTool/roleAllowsTool
// per the shared gate surface constraint.
const (
	CompanionRoleBody          = "companion-body"
	CompanionRoleWork          = "companion-work"
	CompanionRoleRigStudio     = "rig-studio"
	CompanionRoleMiniAssistant = wsagent.CompanionRoleMiniAssistant
)

// companionBodyBaseAllows is the fixed server-side base allowlist for Tier-1
// (companion-body) sessions at every posture ((1740)): ws/companion.*,
// mailbox.*, and read-only discovery with zero ws/note.* access (D3, D8).
// No lead-level mutating tool is reachable.
func companionBodyBaseAllows(name string) bool {
	// The guide subset of ws/daemon.* (tabs, dom, highlight, monitor) is
	// reachable here; daemonControlCallRefusal still requires an open
	// top-level body record, and phone posture still locks it.
	// Soul/Episodes memory tools belong exclusively to companion-work (Brain).
	if (isCompanionTool(name) && !isCompanionMemoryTool(name)) || strings.HasPrefix(name, "mailbox.") || isDaemonGuideTool(name) {
		return true
	}
	switch name {
	case "doc", "do", "call", "workflow_manual", "workflow_state", "runtime.read",
		"git.status", "git.diff", "git.log", "git.merge_base", "git.merge_plan", "git.followups",
		"tickets.query", "tickets.verify",
		"agenda.list", "todo.list", "todo.read",
		"api.list", "project_tree", "rationale.query", "review.marker",
		"config.get", "config.list", "config.resolve_agent",
		"infra.read", "convention.read", "playbook.read",
		dashboardIntakeTool, dashboardInboxDrainTool:
		return true
	default:
		return false
	}
}

// companionBodyPhonePostureAllows is the strict allowlist enforced for
// companion-body while holding the smartphone ((1740), D8): phone_* tools,
// interruptible pacing (companion.act), active memory tools
// (remember_soul/remember_episode/recall_memory), mailbox.*, and minimal
// read-only discovery (call, workflow_manual, workflow_state). Every other
// tool, including companion.delegate_work, is a work tool and is blocked with
// posture_locked.
func companionBodyPhonePostureAllows(name string) bool {
	if isCompanionPhoneTool(name) || name == companionActTool || strings.HasPrefix(name, "mailbox.") {
		return true
	}
	switch name {
	case "doc", "do", "call", "workflow_manual", "workflow_state", dashboardIntakeTool, dashboardInboxDrainTool:
		return true
	default:
		return false
	}
}

// companionMarkerAllowsTool enforces the capability marker rules for
// companion-body, companion-work, and unmarked sessions ((1737)=a, (1740),
// (1750)). Unmarked sessions keep lead-scoped companion.{speak,face,motion}
// while never seeing or reaching companion.phone_*, companion.delegate_work,
// or delegation.report.
func (s *Server) companionMarkerAllowsTool(entry sessionEntry, name string) string {
	if isStudioTool(name) && entry.companionRole != CompanionRoleRigStudio {
		return fmt.Sprintf("tool not available outside a rig-studio %s MCP profile: %s", s.runtimeNamespace(), name)
	}
	switch entry.companionRole {
	case "":
		// Only the lead itself answers approvals, never a session under it.
		if isCompanionBodyOnlyTool(name) || isCompanionMemoryTool(name) || isCompanionMemoTool(name) || isDelegationReportTool(name) || name == agentDecideApprovalTool && !entry.isTopLevelLead() {
			return fmt.Sprintf("tool not available in current %s MCP profile: %s", s.runtimeNamespace(), name)
		}
		return ""
	case CompanionRoleMiniAssistant:
		if !miniAssistantAllowsTool(name) {
			return fmt.Sprintf("tool not available in mini-assistant %s MCP profile: %s", s.runtimeNamespace(), name)
		}
		return ""
	case CompanionRoleRigStudio:
		if !rigStudioAllowsTool(name) {
			return fmt.Sprintf("tool not available in rig-studio %s MCP profile: %s", s.runtimeNamespace(), name)
		}
		return ""
	case CompanionRoleBody:
		if !companionBodyBaseAllows(name) {
			return fmt.Sprintf("tool not available in companion-body %s MCP profile: %s", s.runtimeNamespace(), name)
		}
		return ""
	case CompanionRoleWork:
		if (isCompanionTool(name) && !isCompanionMemoryTool(name)) || name == sessionCallUserTool || name == sessionOpenCardTool || name == agentDecideApprovalTool || name == httpAuthRequestSecretTool || sessionHireTool(name) || userCommandTool(name) {
			return fmt.Sprintf("tool not available in companion-work %s MCP profile: %s", s.runtimeNamespace(), name)
		}
		return ""
	default:
		return fmt.Sprintf("tool not available in current %s MCP profile: %s", s.runtimeNamespace(), name)
	}
}

// companionWorkAllowsWithoutApproval is the fail-closed low-impact allowlist
// for companion-work ((1750), (1796)=a). Any tool not explicitly allowed here
// (such as global config writes via config.tune, cross-session control,
// whiteboard/tracker mutations, tickets.index_init, or future unlisted
// mutating tools) requires 1-click user approval.
func companionWorkAllowsWithoutApproval(name string, args map[string]any) bool {
	if isExtChatTool(name) || isDelegationReportTool(name) || isCompanionMemoryTool(name) || isCompanionMemoTool(name) || isAgentTool(name) || strings.HasPrefix(name, "mailbox.") {
		return true
	}
	if strings.HasPrefix(name, "exec.") || isFSReadTool(name) || isFSWriteTool(name) || isWebFetchTool(name) || isWebResearchTool(name) {
		return true
	}
	if strings.HasPrefix(name, "worktree.") || strings.HasPrefix(name, "todo.") || strings.HasPrefix(name, "agenda.") {
		return true
	}
	if strings.HasPrefix(name, "tickets.") {
		return name != "tickets.index_init"
	}
	if strings.HasPrefix(name, "git.") {
		return true
	}
	if isNoteMutationTool(name) {
		// Only session-local note state runs without approval; repo/clone/global
		// note mutations are shared state and fail closed.
		layer, _ := args["layer"].(string)
		return strings.EqualFold(strings.TrimSpace(layer), "session")
	}
	switch name {
	case "doc", "do", "call", "workflow_manual", "workflow_state", "runtime.read", "runtime.debug_events",
		"config.get", "config.list", "config.resolve_agent",
		"route.resolve_implement", "playbook.read", "playbook.render",
		"infra.read", "convention.read", "api.list", "project_tree",
		"rationale.query", "review.marker", "review.stamp",
		"path.generate", "path.write", "note.query", "compact", prepareTool, "session.children",
		convSessionsTool, convSearchTool, convHistoryTool, convReadTool, convBoardTool, convWorkspaceTool,
		dashboardIntakeTool, dashboardInboxDrainTool:
		return true
	default:
		return false
	}
}

func formatCompanionDeniedError(tool, reason, message string) string {
	payload := struct {
		Error   string `json:"error"`
		Reason  string `json:"reason,omitempty"`
		Tool    string `json:"tool"`
		Message string `json:"message"`
	}{
		Error:   "denied",
		Reason:  reason,
		Tool:    tool,
		Message: message,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "denied: " + message
	}
	return string(raw)
}

func clampRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(runes[:max-1]) + "…"
}

func looksSensitiveFieldName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, needle := range []string{"token", "secret", "password", "passwd", "api_key", "apikey", "credential", "auth", "cookie", "bearer", "private_key"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func companionApprovalSummary(name string, args map[string]any) string {
	var parts []string
	sensitiveKey := false
	for _, field := range []string{"key", "scope", "layer", "action", "topic", "id", "slug", "target", "name"} {
		if raw, ok := args[field]; ok {
			if s, ok := raw.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					if (field == "key" || field == "name") && looksSensitiveFieldName(s) {
						sensitiveKey = true
					}
					parts = append(parts, field+"="+clampRunes(wsdashboard.RedactCredentials(s), 48))
				}
			}
		}
	}
	if rawVal, ok := args["value"]; ok && rawVal != nil {
		var valStr string
		switch v := rawVal.(type) {
		case string:
			valStr = strings.TrimSpace(v)
		case bool, float64, int, int64:
			valStr = fmt.Sprint(v)
		}
		if valStr != "" {
			if sensitiveKey {
				parts = append(parts, "value=[redacted]")
			} else {
				parts = append(parts, "value="+clampRunes(wsdashboard.RedactCredentials(valStr), 48))
			}
		}
	}
	if len(parts) == 0 {
		return clampRunes(name, 180)
	}
	return clampRunes(name+" ("+strings.Join(parts, ", ")+")", 180)
}

// companionWorkApprovalGate enforces the (1750) high-impact confirmation gate
// at MCP dispatch for companion-work sessions via the shared top-level shell
// 1-click approval banner ((1728)=a, (1742), (1750)). Read-only and allowlisted
// tools execute immediately; ws/daemon.* tools run their own server-classified
// 1-click banner with CompanionPause=true inside DaemonCurl/DaemonUI (avoiding
// double-prompting). Any other high-impact lead tool blocks until approved or
// fails closed with structured error="denied" (reject, dismiss, timeout, or no
// active tab) and zero side effects.
func (s *Server) companionWorkApprovalGate(ctx context.Context, entry sessionEntry, found bool, name string, args map[string]any) string {
	if !found || entry.companionRole != CompanionRoleWork {
		return ""
	}
	if isDaemonControlTool(name) {
		return ""
	}
	if companionWorkAllowsWithoutApproval(name, args) {
		return ""
	}
	if s.daemonControl == nil {
		return formatCompanionDeniedError(name, "no_active_tab", fmt.Sprintf("%s denied: no dashboard confirmation host is available.", name))
	}
	res := s.daemonControl.RequestDaemonConfirmation(ctx, wsdashboard.DaemonConfirmRequest{
		CallerSessionID: s.conversation,
		Tool:            name,
		Kind:            "mcp",
		Scope:           "mcp:" + name,
		ScopeLabel:      "mcp · " + name,
		Summary:         companionApprovalSummary(name, args),
		CompanionPause:  true,
	})
	if res.Approved {
		return ""
	}
	reason := strings.TrimSpace(res.Reason)
	if reason == "" {
		reason = "denied"
	}
	return formatCompanionDeniedError(name, reason, fmt.Sprintf("%s denied (%s) by 1-click user confirmation gate.", name, reason))
}

func workflowPreferenceWriterTool(name string) bool {
	entry, ok := configKeyEntryForTool(name)
	return ok && entry.RequiresLeadAuthority
}

// wsNamespaceRef matches the ws namespace prefix token (ws/ or ws:) anchored at
// a word boundary so that words containing "ws" as an interior substring (e.g.
// "news/", "rows:", "workflows/") are never mangled.
var wsNamespaceRef = regexp.MustCompile(`\bws([/:])`)

// namespaceTermPattern pairs a namespace term with its precompiled matcher.
// Slice order is load-bearing: namespaceTerms applies patterns in order, so
// the word terms must stay in their established sequence.
type namespaceTermPattern struct {
	term    string
	pattern *regexp.Regexp
}

var wsNamespaceWordPatterns = []namespaceTermPattern{
	{"MCP", regexp.MustCompile(`\bws MCP\b`)},
	{"plugin", regexp.MustCompile(`\bws plugin\b`)},
	{"project", regexp.MustCompile(`\bws project\b`)},
	{"runtime", regexp.MustCompile(`\bws runtime\b`)},
	{"tool", regexp.MustCompile(`\bws tool\b`)},
	{"tools", regexp.MustCompile(`\bws tools\b`)},
	{"workflow", regexp.MustCompile(`\bws workflow\b`)},
	{"user", regexp.MustCompile(`\bws user\b`)},
	{"agent", regexp.MustCompile(`\bws agent\b`)},
	{"agents", regexp.MustCompile(`\bws agents\b`)},
}

var wsNamespaceDashedPatterns = []namespaceTermPattern{
	{"managed", regexp.MustCompile(`\bws-managed\b`)},
	{"owned", regexp.MustCompile(`\bws-owned\b`)},
}

func LeadToolNames(version string) []string { return leadToolNames(version, os.Getenv) }

// LeadToolNamesFromEnv reports the runtime inventory under a connecting
// caller's product mode, without applying a session's tool-profile filter.
func LeadToolNamesFromEnv(env []string, version string) []string {
	return leadToolNames(version, newProcEnv(env).get)
}

func leadToolNames(version string, getenv func(string) string) []string {
	catalog := readOnlyTools()
	names := make([]string, 0, len(catalog))
	for _, tool := range catalog {
		name, _ := tool["name"].(string)
		meta, _ := ToolCatalogMetadata(name)
		if !toolSchemaVisible(meta, version) {
			continue
		}
		if name == wsagent.FSPipeTool || permanentlyHiddenTool(name) || isStudioTool(name) || name == "call" || name == whiteboardExecuteTool {
			// These tools require a specific connection or per-session opt-in.
			continue
		}
		if envFlagOn(getenv(envNoAgent)) && noAgentHiddenTool(name) {
			continue
		}
		if hiddenUnlessAllowlisted(name) && !parseAllowedTools(getenv(envAllowedTools))[name] {
			continue
		}
		if name != "" {
			names = append(names, name)
		}
	}
	// The launcher checks callable aliases against the shipped runtime
	// contract. They have no MCP definitions and stay out of tools/list.
	names = append(names, legacyPiToolNames...)
	sort.Strings(names)
	return names
}

func (s *Server) filteredTools() []map[string]any {
	_, entry, _ := s.connectionSessionEntry()
	return s.filteredToolsFor(entry, true)
}

func (s *Server) filteredToolsFor(markerEntry sessionEntry, applyMarker bool) []map[string]any {
	if s.routerExplore && !s.routerExploreActive() {
		return []map[string]any{}
	}
	s.webResearchToolsForRole(markerEntry)
	mode := s.workflowMode()
	namespace := s.runtimeNamespace()
	descriptor := s.connectionDescriptor()
	base := readOnlyTools()
	var access boardDiscovery
	if applyMarker {
		access = s.boardDiscoveryFor(s.connectionSessionKey(), markerEntry)
	}
	pipeListed := s.fsPipeListed()
	filtered := make([]map[string]any, 0, len(base))
	for _, tool := range base {
		name, _ := tool["name"].(string)
		if name == wsagent.FSPipeTool && !pipeListed {
			continue
		}
		if mode.HidesTool(name) {
			continue
		}
		if !s.toolSchemaVisible(name) || isDeprecatedHiddenTool(name) {
			continue
		}
		if applyMarker && !access.visible(name) {
			continue
		}
		if applyMarker && name == prepareTool && !s.prepareEnabled("") {
			// callDiscoveryTools applies the same gate to its caller's key.
			continue
		}
		if name == sessionCallUserTool && markerEntry.scope != "" && !markerEntry.isTopLevelLead() {
			continue
		}
		if name == sessionOpenCardTool && !s.openCardListed("", markerEntry) {
			continue
		}
		if name == agentDecideApprovalTool && (!s.openCardListed("", markerEntry) || s.agentApprovalAccessRefusal(name) != "") {
			continue
		}
		if name == httpAuthRequestSecretTool && markerEntry.scope != "" && (!markerEntry.isTopLevelLead() || markerEntry.companionRole != "") {
			continue
		}
		if permanentlyHiddenTool(name) && !s.cutoverListedForRole(name, markerEntry) {
			continue
		}
		if isStudioTool(name) && markerEntry.companionRole != CompanionRoleRigStudio {
			// Pack tools exist only for a Rig Studio binding.
			continue
		}
		if userCommandTool(name) && !s.userCommandsListed() {
			// Advertised only to an authenticated open hosted lead: its
			// trusted binding, not a supplied key, names the session.
			continue
		}
		if isDaemonControlTool(name) && !s.daemonControlListedFor(name) {
			// Advertised only to an opted-in top-level hosted lead whose
			// persisted && effective dashboard_control_access are both true,
			// to companion-work, and (guide tools only) to companion-body.
			continue
		}
		if isCurlTool(name) && !s.curlToolsListed() {
			continue
		}
		if name == computerUseTool && !s.computerUseToolsListed() {
			continue
		}
		if isExtChatTool(name) && !s.extChatToolsListed() {
			continue
		}
		if isConvTool(name) && !s.convToolListedFor(name) {
			// Advertised to a hosted lead whose start-time snapshot enabled
			// conv_history_access (the original five), and to companion-work
			// (every read tool but conv.reveal, plus the read-only peeks).
			continue
		}
		if isTranscriptTool(name) && !s.transcriptListed() {
			// Advertised to every dashboard-hosted session, lead or worker,
			// with no conv_history_access opt-in; elsewhere unsupported.
			continue
		}
		if name == whiteboardExploreTool && !access.NestedExplore {
			if markerEntry.parent == "" && (!s.agentListed() || s.workerForwards()) {
				continue
			}
			if applyMarker && markerEntry.scope != "" && !markerEntry.isTopLevelLead() {
				continue
			}
		}
		if isAgentTool(name) {
			// Listed where a runner answers them, the daemon's or the token
			// route's; the agentless product mode keeps them, since
			// delegation runs through them there too.
			if !s.agentListed() && !s.routerLeadReadAllowed(name) {
				continue
			}
		}
		if applyMarker && s.companionMarkerAllowsTool(markerEntry, name) != "" {
			continue
		}
		if s.toolAllowed(name) {
			definition := projectToolDefinition(tool, descriptor.aliases.advertised(name), namespace, isAgentTool(name) && s.workerForwards())
			if s.routerExplore {
				// Dispatch supplies the private connection key after authentication.
				// Only change the deep copy advertised to this worker.
				schema, _ := definition["inputSchema"].(map[string]any)
				props, _ := schema["properties"].(map[string]any)
				delete(props, "session_key")
				if required, ok := schema["required"].([]string); ok {
					schema["required"] = slices.DeleteFunc(required, func(k string) bool { return k == "session_key" })
				}
			}
			if access.Sidecar {
				// Only the executor's private wire copy changes. Its restricted
				// profile includes playbook.read but cannot call doc.
				switch name {
				case "whiteboard.update":
					definition["description"] = "Apply commands to the owning lead's board. Read the `whiteboard` playbook with playbook.read before first use."
				case "whiteboard.query":
					definition["description"] = "Read the owning lead's board. See the `whiteboard` playbook in playbook.read for filters and limits. The payload overrides flat filters."
				}
			}
			if descriptor.toolsAlwaysLoad {
				meta, _ := definition["_meta"].(map[string]any)
				if meta == nil {
					meta = make(map[string]any)
				}
				// Retained name check: the _meta key is Antigravity's own, read by its client
				// (TestHostedAgyToolsAlwaysLoad).
				meta["antigravity/alwaysLoad"] = true
				definition["_meta"] = meta
			}
			filtered = append(filtered, definition)
		}
	}
	return filtered
}

// callDiscoveryTools narrows tools/list's advertised surface to the caller's
// authority. Reuse the identity already read by callTool, not one key lookup
// per candidate. With no recognised key, use the most restrictive role so
// omitting a key cannot disclose a role-gated tool's name or schema.
func (s *Server) callDiscoveryTools(key string, entry sessionEntry, found bool) []map[string]any {
	// Active direct discovery shares E with the inner projection, retaining
	// envelopes and D for direct callers (including native-auto approvals).
	// Legacy/bypass connections retain their existing discovery contract.
	if s.prepareEnabled(key) && s.codeModeEnabledForKey(key) && !s.codeModeBypassConnection() && !s.codeModeBypassEntry(entry) {
		return s.projectEligibleTools(s.discoveryPrepareEligibilitySnapshot(key, entry, found, true), false)
	}
	if !found {
		entry = sessionEntry{scope: roleLeaf}
	}
	aliases := s.connectionDescriptor().aliases
	var visible []map[string]any
	for _, tool := range s.filteredToolsFor(entry, false) {
		name := aliases.canonical(tool["name"].(string))
		if s.permissionRefusal(name, nil) != "" {
			continue
		}
		if name == prepareTool && !s.prepareEnabled(key) {
			continue
		}
		// A launch renderer has no authenticated connection or runner.
		// Use the catalog projection for its call index only. Execution
		// still requires boardExecuteAllowed on the real connection.
		if name == whiteboardExecuteTool && s.connectionDescriptor().leadRender {
			if !s.boardDiscoveryFor(key, entry).Execute {
				continue
			}
		} else if _, refusal := s.sessionToolAccess(name, key, entry); refusal != "" {
			continue
		}
		if s.companionPostureRefusal(name, key, entry, found) != "" {
			continue
		}
		if s.curlAccessRefusal(name) != "" {
			continue
		}
		if s.computerUseAccessRefusal(name) != "" {
			continue
		}
		if s.extChatAccessRefusal(name) != "" {
			continue
		}
		if s.convAccessRefusal(name) != "" {
			continue
		}
		visible = append(visible, tool)
	}
	return visible
}

// codeModeDiscoveryTools shares ws/do's inner surface, including file reads
// absent from direct discovery. ws/call keeps its direct discovery contract.
func (s *Server) codeModeDiscoveryTools(key string, entry sessionEntry, found bool) []map[string]any {
	s.ensureCodeModeAuthority(key, entry, found)
	s.prepareMode(key)
	ck, sk := s.codeModeCapabilityKeys(key, entry, found)
	return s.codeModeVisibleTools(key, entry, found, ck, sk)
}

// sessionToolAccess is the shared keyed capability gate for execution and
// call discovery. A successful sub-lead board access also supplies the board
// rewrite execution needs; discovery never runs a handler or writes a board.
func (s *Server) sessionToolAccess(name, key string, entry sessionEntry) (*subleadBoard, string) {
	if refusal := s.workflowModeRefusal(name); refusal != "" {
		return nil, refusal
	}
	if s.routerExplore && s.routerBoard != nil {
		board, ok := s.boardSidecarFor(key, entry)
		if !ok || !s.routerTool(name) {
			return nil, "private whiteboard executor unavailable"
		}
		if isWhiteboardTool(name) {
			return board, ""
		}
		return nil, ""
	}
	if s.routerExplore && s.routerBoard == nil && wsagent.IsRouterLeadReadTool(name) {
		if key != s.connectionSessionKey() || entry.scope != roleLeaf || entry.parent != "" || !s.routerLeadReadAllowed(name) {
			return nil, "tool unavailable to this read-only exploration worker"
		}
		return nil, ""
	}
	if name == whiteboardExecuteTool && !s.boardExecuteAllowed(key, entry) {
		return nil, "whiteboard.execute requires an opted-in hosted lead"
	}
	if name == whiteboardLoadTool && s.rawBoardHidden(key, entry) {
		return nil, "use whiteboard.execute for this session"
	}
	if entry.scope == roleLead && entry.parent != "" {
		if _, marked := s.sessions.boardSidecarBoardKey(key); marked {
			if !isBoardSidecarTool(name) || !s.boardSidecarCaller(key) {
				return nil, "tool unavailable to this whiteboard executor"
			}
			if !isWhiteboardTool(name) {
				if _, ok := s.boardSidecarFor(key, entry); !ok || name == whiteboardExploreTool && s.sidecarExplorerRunner() == nil {
					return nil, "whiteboard executor unavailable"
				}
				// In particular, never rewrite exploration's spawning identity.
				return nil, ""
			}
		}
	}
	if entry.scope == roleLeaf && entry.parent != "" && !isBoardExplorerTool(name) && name != "do" && name != "doc" && name != "call" {
		// Denial needs only the immutable marker. Validate the live parent once
		// in whiteboardToolAccess when admitting one of the two board reads.
		if _, marked := s.sessions.boardExplorerBoardKey(key); marked {
			return nil, "board explorer sessions may only query the board and read referenced files"
		}
	}
	if name == whiteboardExploreTool && !entry.isTopLevelLead() {
		return nil, whiteboardLeadOnlyDenial(name)
	}
	if name == sessionCallUserTool && !entry.isTopLevelLead() {
		return nil, "session.call_user requires a top-level lead session key"
	}
	if name == sessionOpenCardTool && !s.openCardListed(key, entry) {
		return nil, openCardLeadOnly
	}
	if name == httpAuthRequestSecretTool && (!entry.isTopLevelLead() || entry.companionRole != "") {
		return nil, httpAuthRequestLeadOnly
	}
	if refusal := s.companionMarkerAllowsTool(entry, name); refusal != "" {
		return nil, refusal
	}
	// A forwarding worker's delegation tools use its token, not its key.
	workerByToken := (isPiTool(name) || isAgentTool(name)) && s.workerForwards()
	if entry.scope != roleLead && !workerByToken && (isLeadOnlyTool(name) || !roleAllowsTool(entry.scope, name)) {
		msg := fmt.Sprintf("tool not available in current %s MCP profile: %s", s.runtimeNamespace(), name)
		if entry.scope == roleDelegate && isLeadOnlyTool(name) {
			// A spawn key is delegate-scoped by design; the lead-scoped key a
			// worker-role render spliced in is the only one a lead-only tool
			// admits.
			msg += "; this key is delegate-scoped; a lead-only tool needs the lead-scoped key a worker-role playbook.render spliced into your prompt."
		}
		return nil, msg
	}
	if isCurlTool(name) && s.curlKeyRefused(entry) {
		return nil, name + ": permission denied: this session_key does not belong to the connected session"
	}
	if isNoteMutationTool(name) && !entry.isTopLevelLead() {
		return nil, noteReadOnlyDenial(name)
	}
	if isDaemonControlTool(name) {
		if !entry.isTopLevelLead() {
			return nil, daemonControlLeadOnlyDenial(name)
		}
		if refusal := s.daemonControlCallRefusal(name); refusal != "" {
			return nil, refusal
		}
	}
	if name == whiteboardLoadTool && !entry.isTopLevelLead() {
		return nil, whiteboardLeadOnlyDenial(name)
	}
	if isWhiteboardTool(name) {
		return s.whiteboardToolAccess(name, key, entry)
	}
	// Support conversations may reach only their profile's tracker/wiki tools.
	if (isTrackerTool(name) || isWikiTool(name) || name == trackerShowTool || name == trackerUITool) && !entry.isTopLevelLead() {
		admitted, err := s.trackerSupportAdmits(key, entry, name)
		if err != nil {
			return nil, err.Error()
		}
		if !admitted {
			return nil, trackerLeadOnlyDenial(name)
		}
	}
	return nil, ""
}

// whiteboardToolAccess is the single authority gate for whiteboard discovery
// and execution. Each delegation kind retains a separate scope. Only
// immutable marker identity may be memoized across calls.
func (s *Server) whiteboardToolAccess(name, key string, entry sessionEntry) (*subleadBoard, string) {
	if !isWhiteboardTool(name) {
		return nil, ""
	}
	if s.rawBoardHidden(key, entry) {
		return nil, "use whiteboard.execute for this session"
	}
	if board, ok := s.boardExplorerFor(key, entry); ok {
		if isBoardExplorerTool(name) {
			return board, ""
		}
		return nil, whiteboardLeadOnlyDenial(name)
	}
	if name == whiteboardReadReferencedTool {
		return nil, "whiteboard.read_referenced requires a board explorer session"
	}
	if entry.isTopLevelLead() {
		return nil, ""
	}
	if entry.scope == roleLead && entry.parent != "" {
		if _, marked := s.sessions.boardSidecarBoardKey(key); marked {
			if board, ok := s.boardSidecarFor(key, entry); ok && s.boardSidecarCaller(key) && isBoardSidecarTool(name) {
				return board, ""
			}
			return nil, whiteboardLeadOnlyDenial(name)
		}
	}
	board, marked := s.subleadBoardFor(key, entry)
	if !marked {
		return nil, whiteboardLeadOnlyDenial(name)
	}
	return &board, ""
}

func publicToolDefinition(tool map[string]any, advertisedName, namespace string) map[string]any {
	return projectToolDefinition(tool, advertisedName, namespace, false)
}

// projectToolDefinition copies once at the ownership boundary. Worker rewrites
// and recursive namespacing then operate only on this connection's private tree.
func projectToolDefinition(tool map[string]any, advertisedName, namespace string, worker bool) map[string]any {
	clone := cloneToolValue(tool).(map[string]any)
	if worker {
		adaptAgentWorkerTool(clone)
	}
	if advertisedName != "" {
		clone["name"] = advertisedName
	}
	if description, _ := clone["description"].(string); description != "" {
		clone["description"] = namespaceText(description, namespace)
	}
	if schema, ok := clone["inputSchema"].(map[string]any); ok {
		clone["inputSchema"] = namespaceOwnedValue(schema, namespace)
	}
	return clone
}

func (s *Server) toolAllowed(name string) bool {
	// The workflow-mode gate precedes every allowlist: an explicit
	// allowed-tools list (or a search hint consulting this predicate)
	// can never re-admit a tool the captured mode hides.
	if s.workflowMode().HidesTool(name) {
		return false
	}
	if s.routerExplore && !s.routerTool(name) {
		return false
	}
	// Only a plain explorer connection may hand its request to a Lead;
	// every other connection (board executor, Lead, worker) never sees it,
	// whatever its allowlist names.
	if name == routerEscalateTool && (!s.routerExplore || s.routerBoard != nil) {
		return false
	}
	// Only a descriptor opting into fallback exposes the envelope. The
	// inner tool is still checked separately, including its allowlist.
	if name == "call" {
		return s.connectionDescriptor().callFallback
	}
	if s.noAgentMode() && noAgentHiddenTool(name) {
		return false
	}
	if allowed := s.explicitAllowedTools(); len(allowed) > 0 {
		return allowed[name]
	}
	return !hiddenUnlessAllowlisted(name)
}

// isNoteMutationTool reports whether name changes note state every session
// sees. Mute and unmute count: they change what every Notes block shows.
func isNoteMutationTool(name string) bool {
	switch name {
	case "note.write", "note.erase", "note.mute", "note.unmute":
		return true
	default:
		return false
	}
}

// noteReadOnlyDenial is the refusal a spawned session gets for a note
// mutation. It names the hand-off, because the Notes footer tells every
// reader to erase stale notes and a worker must learn that erasing is its
// lead's job.
func noteReadOnlyDenial(name string) string {
	return fmt.Sprintf("%s is not available to a spawned session: notes are read-only here (note.query still works). Put the note's content (key, value, and the layer it needs) in your final report so your lead can write it; erasing, muting, and unmuting notes is also your lead's job.", name)
}

func roleAllowsTool(role toolRole, name string) bool {
	switch role {
	case roleLead:
		return true
	case roleDelegate:
		if strings.HasPrefix(name, "session.") {
			return false
		}
		// config.get/config.list are read-only reads; a child must reach them to
		// inherit its lead's session-scope values. config.resolve_agent is a
		// read-only tier resolution a worker playbook runs before each spawn.
		return name == "config.get" || name == "config.list" || name == "config.resolve_agent" || !strings.HasPrefix(name, "config.")
	case roleLeaf:
		if name == "config.get" || name == "config.list" {
			return true
		}
		// A leaf never leases a pooled worktree: acquire resets and provisions
		// a checkout, and release hard-resets one.
		if name == "worktree.acquire" || name == "worktree.release" {
			return false
		}
		return !strings.HasPrefix(name, "config.") && !strings.HasPrefix(name, "session.") && name != "git.commit"
	default:
		return false
	}
}

func namespaceText(text, namespace string) string {
	if namespace == "ws" {
		return text
	}
	return namespaceTerms(text, namespace)
}

func namespaceTerms(text, namespace string) string {
	text = wsNamespaceRef.ReplaceAllString(text, namespace+"$1")
	for _, entry := range wsNamespaceWordPatterns {
		text = entry.pattern.ReplaceAllString(text, namespace+" "+entry.term)
	}
	for _, entry := range wsNamespaceDashedPatterns {
		text = entry.pattern.ReplaceAllString(text, namespace+"-"+entry.term)
	}
	return text
}

func namespaceValue(value any, namespace string) any {
	return namespaceOwnedValue(cloneToolValue(value), namespace)
}

// namespaceOwnedValue rewrites an already independent tree without cloning it
// again. Retain the public projection's nil-to-empty normalization for its
// existing container types. Object slices were historically opaque to the
// text rewrite; cloneToolValue still isolates all their descendants.
func namespaceOwnedValue(value any, namespace string) any {
	switch typed := value.(type) {
	case string:
		return namespaceText(typed, namespace)
	case map[string]any:
		if typed == nil {
			return map[string]any{}
		}
		for key, child := range typed {
			typed[key] = namespaceOwnedValue(child, namespace)
		}
	case map[string]string:
		if typed == nil {
			return map[string]string{}
		}
		for key, child := range typed {
			typed[key] = namespaceText(child, namespace)
		}
	case []map[string]any:
		return typed
	case []any:
		if typed == nil {
			return []any{}
		}
		for i, child := range typed {
			typed[i] = namespaceOwnedValue(child, namespace)
		}
	case []string:
		if typed == nil {
			return []string{}
		}
		for i, child := range typed {
			typed[i] = namespaceText(child, namespace)
		}
	}
	return value
}

// permanentlyHiddenTool reports a tool no ordinary inventory lists: the exec
// tools and the fs.* read tools, which only a cutover session's connection
// lists (cutoverListed).
func permanentlyHiddenTool(name string) bool {
	return strings.HasPrefix(name, "exec.") || isFSReadTool(name) || isFSWriteTool(name) || isWebFetchTool(name) || isWebResearchTool(name)
}

func noAgentHiddenTool(name string) bool {
	if permanentlyHiddenTool(name) || isCompanionMemoTool(name) {
		return true
	}
	// A config.* knob declaring NoAgentVisible: false is hidden on the
	// agentless surface. Every other config.* knob, including the bootstrap
	// tool, stays visible (wsflow still needs session-key bootstrap).
	if strings.HasPrefix(name, "config.") {
		if entry, ok := configKeyEntryForTool(name); ok {
			return !entry.NoAgentVisible
		}
	}
	return false
}

func parseAllowedTools(raw string) map[string]bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	allowed := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name != "" {
			allowed[name] = true
		}
	}
	return allowed
}
