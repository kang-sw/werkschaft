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
	// A failed owner lookup is never permission to switch profiles. The
	// marker is pinned at connection setup, and both live lookups must
	// still refer to that private worker on every use.
	var owner string
	if binding, ok := s.callerBinding.(interface {
		RouterBoardOwner(callerID, callerKey string) (string, bool)
	}); ok {
		var bound bool
		owner, bound = binding.RouterBoardOwner(caller, key)
		if bound != (s.routerBoard != nil) {
			return sessionEntry{}, false
		}
	}
	root, live := host.RouterExploreRoot(caller, key)
	if !live || root == "" {
		return sessionEntry{}, false
	}
	if p := s.routerBoard; p != nil {
		if owner != p.boardKey || !s.boardSidecarCaller(key) || s.sessions.boards.routerWorker(key) != p {
			return sessionEntry{}, false
		}
		return sessionEntry{root: root, scope: roleLead, parent: owner}, true
	}
	return sessionEntry{root: root, scope: roleLeaf}, true
}

func (s *Server) routerExploreActive() bool {
	_, ok := s.routerExploreSession()
	return ok
}

// Never delegate exploration from a private request. The persistent
// executor's nested explorer has its own, broader capabilities.
func (s *Server) routerTool(name string) bool {
	if s.routerBoard != nil {
		if name == "whiteboard.update" && s.routerBoard.route.readOnly {
			return false
		}
		return name != whiteboardExploreTool && name != "compact" && isBoardSidecarTool(name)
	}
	return wsagent.IsRouterExploreTool(name)
}

// Run before any envelope, piggyback, or approval hook. The child has no
// delegated keys, and its own key must never authorize a different caller.
func (s *Server) routerExploreRefusal(name string, args map[string]any) string {
	raw := args["session_key"]
	key, valid := raw.(string)
	key = strings.TrimSpace(key)
	if !s.routerExplore {
		if (isTranscriptTool(name) || name == "compact") && s.publicExecutorConnection() {
			if raw != nil && (!valid || key != "" && key != s.connectionSessionKey()) {
				if name == "compact" {
					return "compact: target must be this session"
				}
				return transcriptNotOwnedRefusal(name)
			}
			args["session_key"] = s.connectionSessionKey()
			if name == "compact" {
				// Fail closed at preflight, not just in the handler: this
				// classification survives a missing/revoked board marker
				// (which sessionToolAccess would skip), so a classified
				// executor denies cross-target and agenda_updates calls
				// and must prove boardSidecarCaller plus the live
				// boardSidecarFor binding before dispatch proceeds.
				// handleCompact re-proves the binding on its own
				// lookupSession entry, covering a marker lost between
				// this preflight and the handler. The live-proof lookup
				// runs only for a classified executor compact, never
				// for ordinary callers.
				connKey := s.connectionSessionKey()
				if targetRaw, _ := args["target"].(string); strings.TrimSpace(targetRaw) != "" && strings.TrimSpace(targetRaw) != connKey {
					return "compact: target must be this session"
				}
				if rawUpdates, present := args["agenda_updates"]; present && rawUpdates != nil {
					return "compact: whiteboard executor may not update agenda"
				}
				entry, found := s.lookupSession(connKey)
				if !found || !s.boardSidecarCaller(connKey) {
					return "compact: whiteboard executor unavailable"
				}
				if _, ok := s.boardSidecarFor(connKey, entry); !ok {
					return "compact: whiteboard executor unavailable"
				}
			}
		}
		if wsagent.IsRouterExploreKey(key) || key != "" && s.isRouterExplore(wsmailbox.ReplyID(key)) {
			return "exploration keys are private to their worker"
		}
		return ""
	}
	if !s.routerTool(name) || !s.routerExploreActive() ||
		s.routerBoard != nil && name == "playbook.read" && args["name"] != whiteboardPlaybookName ||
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
