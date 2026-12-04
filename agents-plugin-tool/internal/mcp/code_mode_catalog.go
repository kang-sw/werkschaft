package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

const codeModeStateGuidance = "Persistent JSON state: `ws.local.{get,set,del,keys,clear}` (session-scoped) and `ws.global.{get,getWithRev,set,del,update,keys}` (project-scoped, CAS via `expectedRev` or `update`)."

const codeModeJSGuidance = "Write plain ES6+ JS (no TypeScript type annotations, `as`, or `interface`); `ws.*` signatures follow the TS catalog; single-threaded, use host parallel tools like `ws.agent.spawn_batch` for concurrency."

type codeCatalogKey struct {
	Role                                                                               toolRole
	TopLevelLead, SubleadMarked                                                        bool
	CompanionRole, CompanionPosture                                                    string
	ReadOnly, NoAgent, AgentListed, WorkerForwards, CompactSummary, UserCommandsListed bool
	ExecCutover                                                                        string
	FSRead, FSWrite, ExecListed, RefuseReadOnlyExec                                    bool
	Namespace, AliasKey, ExplicitAllowedKey, BuildVersion                              string
}
type codeSurfaceKey struct {
	AuthorityKey                                                         string
	CatalogHash                                                          string
	WebFetch, ConvListed, ConvLive, CompanionWorkConv, ConvPeekAvailable bool
	DaemonControlEffective, DaemonGuideEffective, DaemonControlLive      bool
	ExtChatLiveKey, TrackerSupportKey                                    string
}
type codeCatalogValue struct{ block, hash string }
type codeModeCatalogCache struct {
	mu       sync.RWMutex
	catalogs map[codeCatalogKey]codeCatalogValue
	surfaces map[codeSurfaceKey]string
	// Authority that requires profile/marker recovery is prepared only by the
	// explicit renderer, never by the tool-response interception path.
	support     map[string]string
	subleads    map[string]bool
	renderCount uint64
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
	return entry.companionRole == CompanionRoleRigStudio || entry.companionRole == CompanionRoleBody
}

// prepareCodeModeAuthority belongs to explicit prompt/restore rendering. It
// recovers immutable marker/profile authority once; hashes read only memory.
func (s *Server) prepareCodeModeAuthority(key string, entry sessionEntry) {
	s.initCodeModeConnection()
	if entry.scope == roleLead && entry.parent != "" {
		_, marked := s.subleadBoardFor(key, entry)
		s.codeCatalog.mu.Lock()
		if s.codeCatalog.subleads == nil {
			s.codeCatalog.subleads = map[string]bool{}
		}
		s.codeCatalog.subleads[key] = marked
		s.codeCatalog.mu.Unlock()
	}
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

// codeModeCapabilityKeys consumes only process environment and memory-backed
// hosts. In particular it never calls workerForward (endpoint-file recovery),
// hostedSessionEntry (key-file lookup), or trackerSupport (profile recovery).
func (s *Server) codeModeCapabilityKeys(key string, entry sessionEntry, found bool) (codeCatalogKey, codeSurfaceKey) {
	if !found {
		entry = sessionEntry{scope: roleLeaf}
	}
	descriptor := s.connectionDescriptor()
	forward := s.codeModeWorkerForwards
	s.codeCatalog.mu.RLock()
	marked := s.codeCatalog.subleads[key]
	s.codeCatalog.mu.RUnlock()
	posture := ""
	if s.companion != nil && entry.companionRole != "" {
		posture = s.companion.CompanionPosture(key)
	}
	summary := false
	if s.conversation != "" && !forward {
		if host, ok := s.agents.(interface{ LeadCompactionMode(string) string }); ok {
			summary = host.LeadCompactionMode(s.conversation) == "ws"
		}
		if host, ok := s.agents.(interface{ WorkerCompactionMode(string) string }); ok {
			summary = summary || host.WorkerCompactionMode(s.conversation) == "ws"
		}
	}
	commands := descriptor.leadRender
	if !commands && s.conversation != "" {
		if host := s.userCommandHost(); host != nil {
			commands = host.Lead(s.conversation) == nil
		}
	}
	ck := codeCatalogKey{
		Role: entry.scope, TopLevelLead: entry.isTopLevelLead(), SubleadMarked: marked,
		CompanionRole: entry.companionRole, CompanionPosture: posture,
		ReadOnly: s.readOnlyAuthority(), NoAgent: s.noAgentMode(),
		AgentListed: s.agents != nil || forward || descriptor.leadRender, WorkerForwards: forward,
		CompactSummary: summary, UserCommandsListed: commands, ExecCutover: s.execCutover,
		FSRead: s.fsReadToolsForRole(entry), FSWrite: s.fileWriteToolsForRole(entry),
		ExecListed:         (s.hostedExec() || descriptor.leadRender) && s.execCutover != "",
		RefuseReadOnlyExec: s.refuseBoundReadOnlyExec("exec.run"),
		Namespace:          s.runtimeNamespace(), AliasKey: stableCodeModeKey(descriptor.aliases.catalogAliases()),
		ExplicitAllowedKey: stableCodeModeKey(s.explicitAllowedTools()), BuildVersion: catalogBuildVersion,
	}
	sk := codeSurfaceKey{
		AuthorityKey: stableCodeModeKey(ck),
		WebFetch:     s.webFetchTools(), ConvListed: s.convToolsListed(),
		ConvLive:          s.conv != nil && s.conversation != "" && s.conv.ConvHistoryAccess(s.conversation),
		CompanionWorkConv: s.companionWorkConvCaller(), ConvPeekAvailable: s.convPeekAvailable(),
		DaemonControlEffective: s.dashboardControlEffective, DaemonGuideEffective: s.dashboardGuideEffective,
		DaemonControlLive: s.daemonControlCallRefusal(daemonCurlTool) == "",
	}
	var ext []string
	if s.extChatToolsListed() && s.extChatAccessRefusal(extChatListTool) == "" {
		ext = slices.Clone(s.extChat.ExtChatAccess(s.conversation))
		sort.Strings(ext)
	}
	sk.ExtChatLiveKey = stableCodeModeKey(ext)
	s.codeCatalog.mu.RLock()
	sk.TrackerSupportKey = s.codeCatalog.support[key]
	s.codeCatalog.mu.RUnlock()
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
	for _, tool := range tools() {
		name := tool["name"].(string)
		cutover := isFSWriteTool(name) && ck.FSWrite || isFSReadTool(name) && ck.FSRead || isWebFetchTool(name) && sk.WebFetch || slices.Contains(cutoverExecTools, name) && ck.ExecListed && (!ck.RefuseReadOnlyExec || name != "exec.run" && name != "exec.shell" && name != "exec.write")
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
		if isConvTool(name) && s.convAccessRefusal(name) != "" {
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
		if isDaemonControlTool(name) && !ck.TopLevelLead || name == whiteboardLoadTool && !ck.TopLevelLead {
			continue
		}
		if isWhiteboardTool(name) && !ck.TopLevelLead && !ck.SubleadMarked {
			continue
		}
		if (isTrackerTool(name) || isWikiTool(name) || name == trackerShowTool || name == trackerUITool) && !ck.TopLevelLead && !support[name] {
			continue
		}
		if s.companionPostureRefusal(name, key, entry, found) != "" {
			continue
		}
		if isAgentTool(name) && ck.WorkerForwards {
			tool = agentWorkerTool(tool)
		}
		if name == "compact" && !ck.CompactSummary {
			tool = compactToolWithoutSummary(tool)
		}
		visible = append(visible, publicToolDefinition(tool, descriptor.aliases.advertised(name), ck.Namespace))
	}
	return visible
}

func (s *Server) codeModeCatalog(key string, entry sessionEntry, found bool) (string, string, string) {
	s.initCodeModeConnection()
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
			body := codeModeJSGuidance + "\n" + codeModeStateGuidance + "\n" + fmt.Sprintf("Use %s/doc for Tier 2 tools and full parameter docs; use %s/do to execute scripts.\n\n", ck.Namespace, ck.Namespace) + "```ts\n" + s.renderBriefCatalogForTools(visible, ToolTierCore) + "```"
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
	previous := s.lastSurfaceHash[key]
	if s.lastSurfaceHash == nil {
		s.lastSurfaceHash = map[string]string{}
	}
	s.lastSurfaceHash[key] = current
	s.lastSurfaceMu.Unlock()
	if previous == "" || previous == current {
		return resp
	}
	result, ok := resp.Result.(map[string]any)
	if !ok {
		return resp
	}
	content, ok := result["content"].([]map[string]string)
	if !ok || len(content) == 0 {
		return resp
	}
	content[0]["text"] += fmt.Sprintf("\n[tool surface %s -> %s; refresh with %s/doc or %s/workflow_state]", previous, current, s.runtimeNamespace(), s.runtimeNamespace())
	return resp
}
