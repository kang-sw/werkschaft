package mcp

import (
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"slices"
)

// connectionSessionKey selects configuration and discovery identity only.
// A worker key must never grant the authority of hostedSessionKey.
func (s *Server) connectionSessionKey() string {
	if key := s.hostedSessionKey(); key != "" {
		return key
	}
	return s.getenv(wsagent.EnvAgentSessionKey)
}

// connectionSessionEntry resolves discovery identity without granting hosted authority.
func (s *Server) connectionSessionEntry() (string, sessionEntry, bool) {
	key := s.connectionSessionKey()
	entry, ok := s.lookupSession(key)
	return key, entry, ok
}

// codeModeEnabled latches discovery for the connection. Initialization may
// supply a harness after an early inventory probe; only that transition retries.
func (s *Server) codeModeEnabled() bool {
	s.codeModeMu.Lock()
	defer s.codeModeMu.Unlock()
	harness := s.playbookHarness()
	if s.codeModeResolved && (s.codeModeHarness != "" || harness == "") {
		return s.codeModeOn
	}
	s.codeModeOn = s.resolveCodeMode(s.connectionSessionKey())
	if s.codeModeOn {
		s.initCodeModeConnection()
	}
	s.codeModeHarness = harness
	s.codeModeResolved = true
	return s.codeModeOn
}

func (s *Server) resolveCodeMode(key string) bool {
	opts := s.sessionConfigOptions(key)
	if opts.RepoRoot == "" && s.root != "" && s.root != "." {
		opts.RepoRoot = s.root
	}
	adapter := sessionConfigAdapter{s: s.sessions}
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), adapter, adapter)
	on, err := s.bucketedKnobOn(&resolver, key, wsconfig.ItemMCPCodeMode)
	return err == nil && on
}

func (s *Server) codeModeEnabledForKey(sessionKey string) bool {
	if sessionKey == "" || sessionKey == s.connectionSessionKey() {
		return s.codeModeEnabled()
	}
	return s.resolveCodeMode(sessionKey)
}

func (s *Server) codeModeBypassConnection() bool {
	s.initCodeModeConnection()
	return s.codeModeConnectionBypass
}

// Connection recovery is part of the initial latch, before hash hot paths.
func (s *Server) initCodeModeConnection() {
	s.codeModeConnectionOnce.Do(func() {
		entry, ok := s.hostedSessionEntry()
		s.webResearchToolsForRole(entry)
		allowed := s.explicitAllowedTools()
		s.codeModeConnectionBypass = len(allowed) > 0 && !allowed["do"] || ok && s.codeModeBypassEntry(entry)
		s.codeModeWorkerForwards = s.workerForwards() || s.renderWorkerForwards
	})
}

func (s *Server) isCodeModeTier0Tool(canonicalName string) bool {
	if projection, enforce := s.connectionPrepareListing(); enforce {
		return projection.directNames[canonicalName]
	}
	return s.isLegacyCodeModeTier0Tool(canonicalName)
}

func (s *Server) isLegacyCodeModeTier0Tool(canonicalName string) bool {
	if canonicalName == wsagent.FSPipeTool {
		return s.fsPipeListed()
	}
	if s.routerExplore {
		return s.routerTool(canonicalName)
	}
	if s.isRigStudioConnection() {
		return rigStudioAllowsTool(canonicalName)
	}
	switch canonicalName {
	case "do", "doc", "compact":
		return true
	case prepareTool:
		// Discovery drops it separately while prepare.mode is off.
		return true
	case "whiteboard.query", whiteboardReadReferencedTool:
		if key, entry, ok := s.connectionSessionEntry(); ok {
			board, refusal := s.whiteboardToolAccess(canonicalName, key, entry)
			if refusal == "" && board != nil && board.explorer {
				return true
			}
		}
		return false
	case "whiteboard.update":
		if s.readOnlyAuthority() {
			return false
		}
		if entry, ok := s.hostedSessionEntry(); ok {
			if s.permissionRefusal("whiteboard.update", nil) != "" {
				return false
			}
			_, refusal := s.sessionToolAccess("whiteboard.update", s.hostedSessionKey(), entry)
			return refusal == ""
		}
		return true
	default:
		return s.cutoverListed(canonicalName) && !isWebFetchTool(canonicalName)
	}
}

func (s *Server) filterCodeModeTier0(descriptor connectionDescriptor, listed []map[string]any) []map[string]any {
	if projection, enforce := s.connectionPrepareListing(); enforce {
		return slices.Clone(projection.direct)
	}
	out := make([]map[string]any, 0, len(listed))
	for _, tool := range listed {
		if s.isLegacyCodeModeTier0Tool(descriptor.aliases.canonical(tool["name"].(string))) {
			out = append(out, tool)
		}
	}
	return out
}
