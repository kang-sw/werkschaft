package mcp

import (
	"encoding/json"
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

// routerExploreAttachmentLead is the owning Lead reply ID whose inbox
// attachments this connection's fs.read may open, or "". Only a live,
// connection-proved, non-board silent explorer qualifies, and only for its
// own connection key; the runner re-proves ownership on every call, so a
// revoked or replaced worker loses the relation immediately.
func (s *Server) routerExploreAttachmentLead(key string) string {
	if !s.routerExplore || s.routerBoard != nil {
		return ""
	}
	host, ok := s.callerBinding.(interface {
		RouterExploreLead(callerID, callerKey string) (string, bool)
	})
	caller, conn := s.transcriptCaller()
	if !ok || conn == "" || strings.TrimSpace(key) != conn {
		return ""
	}
	if entry, ok := s.routerExploreSession(); !ok || entry.scope != roleLeaf || entry.parent != "" {
		return ""
	}
	lead, live := host.RouterExploreLead(caller, conn)
	if !live || lead == "" || lead == caller {
		return ""
	}
	return lead
}

func (s *Server) routerExploreActive() bool {
	_, ok := s.routerExploreSession()
	return ok
}

const routerEscalateTool = wsagent.RouterEscalateTool

// routerEscalateHost is the runner's one-shot Lead hand-off for a plain
// explorer. Only the daemon's caller binding answers it.
type routerEscalateHost interface {
	RouterEscalate(callerID, callerKey, note, summary string) wsagent.RouterEscalationResult
}

// handleRouterEscalate hands the request a plain explorer is answering to its
// owning Lead. The caller is the connection's token-bound conversation and its
// own key (transcriptCaller), never an argument; the runner resolves the Lead,
// the card and the user's original request from that live binding, and treats
// note and summary as untrusted text only.
func (s *Server) handleRouterEscalate(id json.RawMessage, args map[string]any) response {
	if !s.routerExplore || s.routerBoard != nil {
		return toolErrorTextResponse(id, "tool unavailable to this session: "+routerEscalateTool)
	}
	var text [2]string
	for i, field := range []string{"note", "summary"} {
		raw, present := args[field]
		if !present || raw == nil {
			continue
		}
		value, ok := raw.(string)
		if !ok {
			return toolErrorTextResponse(id, routerEscalateTool+": "+field+" must be a string")
		}
		text[i] = value
	}
	unavailable := wsagent.RouterEscalationResult{Status: wsagent.RouterEscalationUnavailable}
	// Re-prove the live binding here as well as at admission: a worker
	// revoked between the two must not reach the runner.
	if !s.routerExploreActive() {
		return toolJSONResponse(id, unavailable, nil)
	}
	host, ok := s.callerBinding.(routerEscalateHost)
	caller, key := s.transcriptCaller()
	if !ok || caller == "" || key == "" {
		return toolJSONResponse(id, unavailable, nil)
	}
	return toolJSONResponse(id, host.RouterEscalate(caller, key, text[0], text[1]), nil)
}

// Never delegate exploration from a private request. The persistent
// executor's nested explorer has its own, broader capabilities.
func (s *Server) routerTool(name string) bool {
	// Deny-only workflow gate first: a captured hiding mode (the launch
	// env stamp on a silent worker, or a trusted pin) removes the
	// software-workflow tools from this worker's surface even though the
	// static router list names them, so discovery and call agree.
	if s.workflowMode().HidesTool(name) {
		return false
	}
	if s.routerBoard != nil {
		if name == "whiteboard.update" && s.routerBoard.route.readOnly {
			return false
		}
		return name != whiteboardExploreTool && name != "compact" && isBoardSidecarTool(name)
	}
	if wsagent.IsRouterLeadReadTool(name) {
		return s.routerLeadReadAllowed(name)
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
				connKey := s.connectionSessionKey()
				targetRaw, _ := args["target"].(string)
				rawUpdates, present := args["agenda_updates"]
				entry, _ := s.lookupSession(connKey)
				if refusal := s.compactExecutorRefusal(connKey, targetRaw, present && rawUpdates != nil, entry); refusal != "" {
					return refusal
				}
			}
		}
		if wsagent.IsRouterExploreKey(key) || key != "" && s.isRouterExplore(wsmailbox.ReplyID(key)) {
			return "exploration keys are private to their worker"
		}
		return ""
	}
	if s.routerBoard == nil && wsagent.IsRouterLeadReadTool(name) {
		if _, supplied := args["session_key"]; supplied {
			return "omit session_key for owning-Lead exploration reads"
		}
	}
	if !s.routerTool(name) || !s.routerExploreActive() ||
		s.routerBoard != nil && name == "playbook.read" && args["name"] != whiteboardPlaybookName && args["name"] != whiteboardViewsPlaybookName ||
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
