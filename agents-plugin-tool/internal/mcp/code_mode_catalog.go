package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
)

// This version changes with the generated metadata, without opening a file.
var catalogBuildVersion = func() string {
	raw, _ := json.Marshal(toolCatalog)
	return codeModeHash(string(raw))
}()

const codeModeStateGuidance = "Persistent JSON state (positional args): `ws.local` (session-scoped): `get(key)`, `set(key, value)`, `del(key)`, `keys(prefix?)`, `clear()`; `ws.global` (project-scoped, CAS via `expectedRev` or `update`): `get(key)`, `getWithRev(key)`, `set(key, value, {expectedRev}?)`, `del(key, {expectedRev}?)`, `update(key, fn, {maxRetries}?)`, `keys(prefix?)`."

const codeModeBlobGuidance = "ws/do: 32 KiB script, 32 main tool calls; split larger work. Raw text: pass multiline or backtick/${...} payloads as ws/do blobs and read them with ws.blob(\"KEY\"); use String.raw for short backslash-heavy strings."

const codeModeJSGuidance = "Write plain ES6+ JS (no TS type annotations, `as`, or `interface`); `ws.*` calls are sync (return values/throw; use `try/catch`, not `.catch()`) per the TS catalog; the `ws.*` declarations below are callable inside `ws/do`, not as direct tools; `ws/do` runs one call at a time; use parallel tool calls for concurrency."

type codeCatalogKey struct {
	WorkflowMode                                                       string
	Board                                                              boardDiscovery
	Role                                                               toolRole
	TopLevelLead, WhiteboardAllowed, BoardExplorer                     bool
	CompanionRole, CompanionPosture                                    string
	ReadOnly, NoAgent, AgentListed, WorkerForwards, UserCommandsListed bool
	NativeAuto, ImmutableReadOnly                                      bool
	ExecCutover                                                        string
	FSRead, FSWrite, ExecListed, RefuseReadOnlyExec                    bool
	TranscriptListed, OpenCardListed, PrepareEnabled                   bool
	Namespace, AliasKey, ExplicitAllowedKey, BuildVersion              string
	TrackerSupportKey                                                  string
}
type codeSurfaceKey struct {
	WorkflowMode                                                                      string
	AuthorityKey                                                                      string
	CatalogHash                                                                       string
	WebResearch, WebFetch, ConvListed, ConvLive, CompanionWorkConv, ConvPeekAvailable bool
	DaemonControlEffective, DaemonGuideEffective, DaemonControlLive                   bool
	CurlAccessLive                                                                    bool
	ComputerUseLive                                                                   bool
	PrepareEnabled                                                                    bool
	ExtChatLiveKey, TrackerSupportKey                                                 string
}
type codeCatalogValue struct{ block, hash string }
type codeModeCatalogCache struct {
	mu           sync.RWMutex
	catalogs     map[codeCatalogKey]codeCatalogValue
	surfaces     map[codeSurfaceKey]string
	whiteboardMu sync.Mutex
	// Authority that requires profile/marker recovery is prepared once before a
	// catalog render; subsequent catalog and surface paths read only memory.
	support            map[string]string
	whiteboard         map[string]bool
	explorer           map[string]bool
	whiteboardPrepared map[string]bool
	prepareModes       map[string]prepareModeMemo
	renderCount        uint64
}

func codeModeHash(body string) string {
	digest := sha256.Sum256([]byte(body))
	return hex.EncodeToString(digest[:6])
}

func stableCodeModeKey(value any) string {
	raw, _ := json.Marshal(value) // JSON sorts map keys.
	return string(raw)
}

func (s *Server) codeModeBypassEntry(entry sessionEntry) bool {
	return entry.companionRole == CompanionRoleBody
}

// prepareCodeModeAuthority recovers immutable marker/profile authority once;
// catalog and surface hashes then read only memory.
func (s *Server) prepareCodeModeAuthority(key string, entry sessionEntry) {
	s.initCodeModeConnection()
	s.webResearchToolsForRole(entry)
	s.prepareMode(key)
	s.codeCatalog.whiteboardMu.Lock()
	s.codeCatalog.mu.RLock()
	whiteboardPrepared := s.codeCatalog.whiteboardPrepared[key]
	s.codeCatalog.mu.RUnlock()
	if !whiteboardPrepared {
		board, refusal := s.whiteboardToolAccess("whiteboard.query", key, entry)
		s.codeCatalog.mu.Lock()
		if s.codeCatalog.whiteboard == nil {
			s.codeCatalog.whiteboard = map[string]bool{}
		}
		if s.codeCatalog.whiteboardPrepared == nil {
			s.codeCatalog.whiteboardPrepared = map[string]bool{}
		}
		if s.codeCatalog.explorer == nil {
			s.codeCatalog.explorer = map[string]bool{}
		}
		s.codeCatalog.explorer[key] = board != nil && board.explorer && refusal == ""
		s.codeCatalog.whiteboard[key] = refusal == ""
		s.codeCatalog.whiteboardPrepared[key] = true
		s.codeCatalog.mu.Unlock()
	}
	s.codeCatalog.whiteboardMu.Unlock()
	if entry.scope != roleDelegate || entry.parent != "" {
		return
	}
	scope, ok, _ := s.trackerSupport(key, entry)
	support := ""
	if ok {
		support = stableCodeModeKey(scope.tools)
	}
	s.codeCatalog.mu.Lock()
	if s.codeCatalog.support == nil {
		s.codeCatalog.support = map[string]string{}
	}
	s.codeCatalog.support[key] = support
	s.codeCatalog.mu.Unlock()
}

// codeModeCapabilityKeys uses prepared authority except for live board
// bindings. A designated worker must still have a live parent. Never probe
// forwarding endpoints or recover tracker profiles on this path.
func (s *Server) codeModeCapabilityKeys(key string, entry sessionEntry, found bool) (codeCatalogKey, codeSurfaceKey) {
	if !found {
		entry = sessionEntry{scope: roleLeaf}
	}
	s.codeCatalog.mu.RLock()
	auth := codeModeAuthority{
		whiteboard:     s.codeCatalog.whiteboard[key],
		explorer:       s.codeCatalog.explorer[key],
		trackerSupport: s.codeCatalog.support[key],
	}
	s.codeCatalog.mu.RUnlock()
	auth.prepare = s.prepareListed(key)
	auth.webResearch = s.webResearchListed.Load()
	return s.codeModeCapabilityKeysFor(key, entry, auth)
}

// codeModeAuthority is the recovered authority a capability snapshot projects.
type codeModeAuthority struct {
	whiteboard, explorer, prepare, webResearch bool
	trackerSupport                             string
}

// inspectCodeModeAuthority recovers key's authority as prepareCodeModeAuthority
// does, but stores none of it, so an unprepared key stays unprepared.
func (s *Server) inspectCodeModeAuthority(key string, entry sessionEntry) codeModeAuthority {
	board, refusal := s.whiteboardToolAccess("whiteboard.query", key, entry)
	auth := codeModeAuthority{
		whiteboard:  refusal == "",
		explorer:    board != nil && board.explorer && refusal == "",
		prepare:     s.resolvePrepareMode(key) != PrepareModeOff,
		webResearch: s.memoWebResearchTools(entry),
	}
	if scope, ok, _ := s.trackerSupport(key, entry); ok {
		auth.trackerSupport = stableCodeModeKey(scope.tools)
	}
	return auth
}

// codeModeCapabilityKeysFor projects auth and the connection's live
// capabilities into the catalog and surface keys.
func (s *Server) codeModeCapabilityKeysFor(key string, entry sessionEntry, auth codeModeAuthority) (codeCatalogKey, codeSurfaceKey) {
	descriptor := s.connectionDescriptor()
	forward := s.codeModeWorkerForwards
	whiteboardAllowed, explorer := auth.whiteboard, auth.explorer
	board := s.boardDiscoveryFor(key, entry)
	if entry.isTopLevelLead() {
		whiteboardAllowed = !board.HideRaw
	}
	if board.SidecarMarked || board.ExplorerMarked {
		whiteboardAllowed = board.Sidecar || board.Explorer
		explorer = board.Explorer
	}
	posture := ""
	if s.companion != nil && entry.companionRole != "" {
		posture = s.companion.CompanionPosture(key)
	}
	commands := descriptor.leadRender
	if !commands && s.conversation != "" {
		if host := s.userCommandHost(); host != nil {
			commands = host.Lead(s.conversation) == nil
		}
	}
	ck := codeCatalogKey{
		Board: board,
		Role:  entry.scope, TopLevelLead: entry.isTopLevelLead(), WhiteboardAllowed: whiteboardAllowed, BoardExplorer: explorer,
		CompanionRole: entry.companionRole, CompanionPosture: posture,
		ReadOnly: s.readOnlyAuthority(), NoAgent: s.noAgentMode(),
		AgentListed: s.agents != nil || forward || descriptor.leadRender, WorkerForwards: forward,
		UserCommandsListed: commands, ExecCutover: s.execCutover,
		FSRead: s.fsReadInnerForRole(entry), FSWrite: s.fileWriteToolsForRole(entry),
		ExecListed:         (s.hostedExec() || descriptor.leadRender) && s.execCutover != "",
		RefuseReadOnlyExec: s.refuseBoundReadOnlyExec("exec.run"),
		TranscriptListed:   s.transcriptListed(),
		OpenCardListed:     s.openCardListed(key, entry),
		PrepareEnabled:     auth.prepare,
		NativeAuto:         s.isNativeAuto(),
		ImmutableReadOnly:  s.immutableReadOnlyWorker(),
		Namespace:          s.runtimeNamespace(), AliasKey: stableCodeModeKey(descriptor.aliases.catalogAliases()),
		ExplicitAllowedKey: stableCodeModeKey(s.explicitAllowedTools()), BuildVersion: catalogBuildVersion,
		WorkflowMode:      string(s.workflowMode().ID),
		TrackerSupportKey: auth.trackerSupport,
	}
	sk := codeSurfaceKey{
		AuthorityKey:    stableCodeModeKey(ck),
		PrepareEnabled:  auth.prepare,
		CurlAccessLive:  s.curlAccessRefusal(curlTool) == "",
		ComputerUseLive: s.computerUseAccessRefusal(computerUseTool) == "",
		WebResearch:     auth.webResearch,
		WebFetch:        s.webFetchTools(), ConvListed: s.convToolsListed(),
		ConvLive:          s.conv != nil && s.conversation != "" && s.conv.ConvHistoryAccess(s.conversation),
		CompanionWorkConv: s.convGuestCaller(), ConvPeekAvailable: s.convPeekAvailable(),
		DaemonControlEffective: s.dashboardControlEffective, DaemonGuideEffective: s.dashboardGuideEffective,
		DaemonControlLive: s.daemonControlCallRefusal(daemonCurlTool) == "",
		WorkflowMode:      string(s.workflowMode().ID),
	}
	var ext []string
	if s.extChatToolsListed() && s.extChatAccessRefusal(extChatListTool) == "" {
		ext = slices.Clone(s.extChat.ExtChatAccess(s.conversation))
		sort.Strings(ext)
	}
	sk.ExtChatLiveKey = stableCodeModeKey(ext)
	sk.TrackerSupportKey = auth.trackerSupport
	return ck, sk
}

// codeModeVisibleTools projects the same catalog and authority as call
// discovery using its already-resolved capability snapshot. This avoids its
// identity, forwarding-endpoint, and support-profile recovery reads in the
// response hot path. Live conv grants intentionally extend start-time listing.
func (s *Server) codeModeVisibleTools(key string, entry sessionEntry, found bool, ck codeCatalogKey, sk codeSurfaceKey) []map[string]any {
	if !found {
		entry = sessionEntry{scope: roleLeaf}
	}
	descriptor := s.connectionDescriptor()
	var support map[string]bool
	_ = json.Unmarshal([]byte(sk.TrackerSupportKey), &support)
	var visible []map[string]any
	mode := s.workflowMode()
	for _, tool := range readOnlyTools() {
		name := tool["name"].(string)
		if mode.HidesTool(name) {
			continue
		}
		if !s.toolSchemaVisible(name) || isDeprecatedHiddenTool(name) || isAdapterOnlyTool(name) || s.nativeAutoIndirectRefusal(name) != "" {
			continue
		}
		cutover := isFSWriteTool(name) && ck.FSWrite || isFSReadTool(name) && ck.FSRead || isWebFetchTool(name) && sk.WebFetch || isWebResearchTool(name) && sk.WebResearch || slices.Contains(cutoverExecTools, name) && ck.ExecListed && (!ck.RefuseReadOnlyExec || name != "exec.run" && name != "exec.locked" && name != "exec.shell" && name != "exec.write")
		if permanentlyHiddenTool(name) && !cutover || isStudioTool(name) && entry.companionRole != CompanionRoleRigStudio {
			continue
		}
		if userCommandTool(name) && !ck.UserCommandsListed || isAgentTool(name) && !ck.AgentListed {
			continue
		}
		if isDaemonControlTool(name) && s.daemonControlCallRefusal(name) != "" {
			continue
		}
		if isExtChatTool(name) && (sk.ExtChatLiveKey == "null" || sk.ExtChatLiveKey == "[]") {
			continue
		}
		if isCurlTool(name) && (!sk.CurlAccessLive || s.curlKeyRefused(entry)) {
			continue
		}
		if name == computerUseTool && !sk.ComputerUseLive {
			continue
		}
		if isConvTool(name) && s.convAccessRefusal(name) != "" {
			continue
		}
		if isTranscriptTool(name) && !s.transcriptListed() {
			continue
		}
		if !s.toolAllowed(name) || s.permissionRefusal(name, nil) != "" || s.readOnlyChildSafeRefusal(name) != "" || s.companionMarkerAllowsTool(entry, name) != "" {
			continue
		}
		workerByToken := (isPiTool(name) || isAgentTool(name)) && ck.WorkerForwards
		if entry.scope != roleLead && !workerByToken && (isLeadOnlyTool(name) || !roleAllowsTool(entry.scope, name)) {
			continue
		}
		if isNoteMutationTool(name) && !ck.TopLevelLead {
			continue
		}
		if name == sessionCallUserTool && !ck.TopLevelLead {
			continue
		}
		if name == sessionOpenCardTool && !ck.OpenCardListed {
			continue
		}
		if name == prepareTool && !ck.PrepareEnabled {
			continue
		}
		if isDaemonControlTool(name) && !ck.TopLevelLead || name == whiteboardLoadTool && !ck.TopLevelLead {
			continue
		}
		if !ck.Board.visible(name) {
			continue
		}
		if name == whiteboardExploreTool && !ck.Board.NestedExplore && (!ck.TopLevelLead || !ck.AgentListed || ck.WorkerForwards) {
			continue
		}
		if isWhiteboardTool(name) && (!ck.WhiteboardAllowed || ck.BoardExplorer && !isBoardExplorerTool(name)) {
			continue
		}
		if (isTrackerTool(name) || isWikiTool(name) || name == trackerShowTool || name == trackerUITool) && !ck.TopLevelLead && !support[name] {
			continue
		}
		if s.companionPostureRefusal(name, key, entry, found) != "" {
			continue
		}
		visible = append(visible, projectToolDefinition(tool, descriptor.aliases.advertised(name), ck.Namespace, isAgentTool(name) && ck.WorkerForwards))
	}
	return visible
}

func (s *Server) ensureCodeModeAuthority(key string, entry sessionEntry, found bool) {
	if !found {
		entry = sessionEntry{scope: roleLeaf}
	}
	s.codeCatalog.mu.RLock()
	prepared := s.codeCatalog.whiteboardPrepared[key]
	s.codeCatalog.mu.RUnlock()
	if !prepared {
		s.prepareCodeModeAuthority(key, entry)
	}
}

func (s *Server) codeModeCatalog(key string, entry sessionEntry, found bool) (string, string, string) {
	s.initCodeModeConnection()
	s.ensureCodeModeAuthority(key, entry, found)
	ck, sk := s.codeModeCapabilityKeys(key, entry, found)
	s.codeCatalog.mu.RLock()
	catalog, hit := s.codeCatalog.catalogs[ck]
	s.codeCatalog.mu.RUnlock()
	var visible []map[string]any
	if !hit {
		s.codeCatalog.mu.Lock()
		catalog, hit = s.codeCatalog.catalogs[ck]
		if !hit {
			visible = s.codeModeVisibleTools(key, entry, found, ck, sk)
			guidance := codeModeJSGuidance
			signatures := s.renderExecCodeCatalog(visible)
			if ck.CompanionRole == CompanionRoleRigStudio {
				guidance = "Write plain ES6+ JS; use ws/do to batch pack-confined reads, edits, previews and captures. Destructive studio.file_delete must be called directly, outside ws/do."
				signatures = s.renderRigStudioCodeCatalog(visible)
			}
			stateGuidance := codeModeStateGuidance
			stateCaller := entry
			if !found {
				stateCaller = sessionEntry{scope: roleLeaf}
			}
			auth := s.doStateAuthority(stateCaller)
			if !auth.GlobalWrite {
				stateGuidance = strings.Replace(stateGuidance,
					"(project-scoped, CAS via `expectedRev` or `update`): `get(key)`, `getWithRev(key)`, `set(key, value, {expectedRev}?)`, `del(key, {expectedRev}?)`, `update(key, fn, {maxRetries}?)`, `keys(prefix?)`",
					"(project-scoped, read-only): `get(key)`, `getWithRev(key)`, `keys(prefix?)`", 1)
			}
			if !auth.LocalWrite {
				stateGuidance = strings.Replace(stateGuidance,
					"(session-scoped): `get(key)`, `set(key, value)`, `del(key)`, `keys(prefix?)`, `clear()`",
					"(session-scoped, read-only): `get(key)`, `keys(prefix?)`", 1)
			}
			if !auth.GlobalRead && !auth.LocalRead {
				stateGuidance = "Persistent JSON state is unavailable for this role."
			}
			body := guidance + "\n" + stateGuidance + "\n" + codeModeBlobGuidance + "\n" + fmt.Sprintf("Use %s/doc for Tier 2 tools and full parameter docs; use %s/do to execute scripts.\n\n", ck.Namespace, ck.Namespace) + "```ts\n" + signatures + "```" + s.renderTier2BriefIndex(visible, ck.CompanionRole)
			catalog.hash = codeModeHash(body)
			catalog.block = fmt.Sprintf("<tool-catalog hash=%q>\n%s\n</tool-catalog>", catalog.hash, body)
			if s.codeCatalog.catalogs == nil {
				s.codeCatalog.catalogs = map[codeCatalogKey]codeCatalogValue{}
			}
			s.codeCatalog.catalogs[ck] = catalog
			s.codeCatalog.renderCount++
		}
		s.codeCatalog.mu.Unlock()
	}
	sk.CatalogHash = catalog.hash
	s.codeCatalog.mu.RLock()
	surface, hit := s.codeCatalog.surfaces[sk]
	s.codeCatalog.mu.RUnlock()
	if !hit {
		if visible == nil {
			visible = s.codeModeVisibleTools(key, entry, found, ck, sk)
		}
		var tier2 []string
		for _, tool := range visible {
			name := s.connectionDescriptor().aliases.canonical(tool["name"].(string))
			if meta, ok := ToolCatalogMetadata(name); ok && meta.Tier == ToolTierOnDemand {
				tier2 = append(tier2, name)
			}
		}
		sort.Strings(tier2)
		surface = codeModeHash(catalog.hash + "\x00" + strings.Join(tier2, "\x00"))
		s.codeCatalog.mu.Lock()
		if s.codeCatalog.surfaces == nil {
			s.codeCatalog.surfaces = map[codeSurfaceKey]string{}
		}
		s.codeCatalog.surfaces[sk] = surface
		s.codeCatalog.mu.Unlock()
	}
	return catalog.block, catalog.hash, surface
}

// Studio scripts use canonical Goja paths even when the native harness needs
// sanitized direct MCP names. Only the already-visible Studio/fs Tier 2 tools
// join the core catalog; ordinary lead and worker catalogs keep their tiers.
func (s *Server) renderRigStudioCodeCatalog(visible []map[string]any) string {
	canonicalTools := make([]map[string]any, 0, len(visible))
	include := map[string]bool{}
	for _, tool := range visible {
		name := s.connectionDescriptor().aliases.canonical(tool["name"].(string))
		copy := maps.Clone(tool)
		copy["name"] = name
		canonicalTools = append(canonicalTools, copy)
		if isStudioTool(name) || isFSReadTool(name) || isFSWriteTool(name) {
			include[name] = true
		}
	}
	return RenderBriefCatalog(canonicalTools, BriefCatalogOptions{
		Tiers: []ToolTier{ToolTierCore}, Namespace: s.runtimeNamespace(), Include: include,
	})
}

func (s *Server) setLastSurfaceHash(key, hash string) {
	s.lastSurfaceMu.Lock()
	defer s.lastSurfaceMu.Unlock()
	if s.lastSurfaceHash == nil {
		s.lastSurfaceHash = map[string]string{}
	}
	s.lastSurfaceHash[key] = hash
}

func (s *Server) applyCodeModeSurfacePiggyback(resp response, tool, key string, caller sessionEntry, found, jsonFormat bool) response {
	if jsonFormat || tool == "workflow_manual" || tool == "workflow_state" || responseIsError(resp) || !s.codeModeEnabled() || s.codeModeBypassConnection() || found && s.codeModeBypassEntry(caller) {
		return resp
	}
	// The dispatcher supplies the identity it already read. Never look it up
	// again here, including on a fresh connection's first response.
	if key == "" {
		key = s.connectionSessionKey()
	}
	_, _, current := s.codeModeCatalog(key, caller, found)
	s.lastSurfaceMu.Lock()
	defer s.lastSurfaceMu.Unlock()
	previous := s.lastSurfaceHash[key]
	if s.lastSurfaceHash == nil {
		s.lastSurfaceHash = map[string]string{}
	}
	if previous == "" || previous == current {
		s.lastSurfaceHash[key] = current
		return resp
	}
	result, ok := resp.Result.(map[string]any)
	if !ok {
		return resp
	}
	notice := fmt.Sprintf("\n[tool surface %s -> %s; refresh with %s/doc or %s/workflow_state]", previous, current, s.runtimeNamespace(), s.runtimeNamespace())
	if appendToolText(result, notice) {
		s.lastSurfaceHash[key] = current
	}
	return resp
}

// renderTier2BriefIndex lists the launch-visible on-demand surface without
// repeating tools promoted into the TypeScript declarations. Live grants keep
// using the separate surface hash and ws/doc refresh path.
func (s *Server) renderTier2BriefIndex(visible []map[string]any, companionRole string) string {
	lines := map[string]string{}
	for _, tool := range visible {
		name := tool["name"].(string)
		canonical := s.connectionDescriptor().aliases.canonical(name)
		meta, ok := ToolCatalogMetadata(canonical)
		if !ok || meta.Tier != ToolTierOnDemand || canonical == "whiteboard.update" {
			continue
		}
		if companionRole == CompanionRoleRigStudio {
			if isStudioTool(canonical) || isFSReadTool(canonical) || isFSWriteTool(canonical) {
				continue
			}
			name = canonical
		}
		lines[name] = strings.Join(strings.Fields(catalogText(meta.Brief, BriefCatalogOptions{Namespace: s.runtimeNamespace()})), " ")
	}
	if len(lines) == 0 {
		return ""
	}
	names := make([]string, 0, len(lines))
	for name := range lines {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("\n\nTier 2 tools (inspect with ws/doc):\n")
	for _, name := range names {
		fmt.Fprintf(&b, "ws.%s — @brief %s\n", name, lines[name])
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// Exec is Tier 0 for direct calls, but its admitted inner surface belongs in
// the declarations alongside core tools. Preserve the core whiteboard promotion.
func (s *Server) renderExecCodeCatalog(visible []map[string]any) string {
	opts := s.execCatalogOptions()
	opts.Include = map[string]bool{"whiteboard.update": true}
	for _, name := range cutoverExecTools {
		opts.Include[name] = true
	}
	return RenderBriefCatalog(visible, opts)
}

// execCatalogOptions names tools as ws/do scripts call them.
func (s *Server) execCatalogOptions() BriefCatalogOptions {
	aliases := map[string]string{}
	for name, alias := range s.connectionDescriptor().aliases.catalogAliases() {
		aliases[name] = alias
	}
	aliases["whiteboard.update"] = "whiteboard_update"
	return BriefCatalogOptions{
		Version: s.version, Tiers: []ToolTier{ToolTierCore}, Namespace: s.runtimeNamespace(),
		Aliases: aliases,
	}
}
