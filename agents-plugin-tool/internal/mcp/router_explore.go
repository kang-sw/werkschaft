package mcp

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Forwarding workers also receive the daemon's caller binding, even when
// they cannot access the runner's delegation interface.
type routerExploreLookup interface {
	IsRouterExplore(id string) bool
}

func (s *Server) routerExploreLookup() routerExploreLookup {
	if h, ok := s.callerBinding.(routerExploreLookup); ok {
		return h
	}
	if h, ok := s.agents.(routerExploreLookup); ok {
		return h
	}
	h, _ := s.recordReader.(routerExploreLookup)
	return h
}

func (s *Server) isRouterExplore(id string) bool {
	if id == "" {
		return false
	}
	h := s.routerExploreLookup()
	return h != nil && h.IsRouterExplore(id)
}

// Only the authenticated connection can resolve its own identity. Never
// consult a record reader or adopt a key from the request.
func (s *Server) routerExploreSession() (sessionEntry, bool) {
	host, ok := s.callerBinding.(interface {
		RouterExploreRoot(callerID, callerKey string) (string, bool)
	})
	caller, key := s.transcriptCaller()
	if !ok || !s.routerExplore || key == "" {
		return sessionEntry{}, false
	}
	root, live := host.RouterExploreRoot(caller, key)
	if !live || root == "" {
		return sessionEntry{}, false
	}
	return sessionEntry{root: root, scope: roleLeaf}, true
}

func (s *Server) routerExploreActive() bool {
	_, ok := s.routerExploreSession()
	return ok
}

// Run before any envelope, piggyback, or approval hook. The child has no
// delegated keys, and its own key must never authorize a different caller.
func (s *Server) routerExploreRefusal(name string, args map[string]any) string {
	raw := args["session_key"]
	key, valid := raw.(string)
	key = strings.TrimSpace(key)
	if !s.routerExplore {
		if wsagent.IsRouterExploreKey(key) || key != "" && s.isRouterExplore(wsmailbox.ReplyID(key)) {
			return "exploration keys are private to their worker"
		}
		return ""
	}
	if !wsagent.IsRouterExploreTool(name) || !s.routerExploreActive() ||
		raw != nil && (!valid || key != "" && key != s.connectionSessionKey()) {
		if isTranscriptTool(name) {
			return transcriptNotOwnedRefusal(name)
		}
		return "tool unavailable to this read-only exploration worker"
	}
	if toolDeclaresSessionKey(name) {
		args["session_key"] = s.connectionSessionKey()
	}
	return ""
}
