package mcp

import (
	"context"
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// Only the authenticated caller binding may supply a transient owning-Lead
// read target. Discovery checks capability and liveness without resolving it.
type routerLeadReadHost interface {
	RouterExploreRead(callerID, callerKey, tool string) (leadKey string, children []wsagent.AgentChild, ok bool)
}

func (s *Server) routerLeadReadAllowed(name string) bool {
	if !s.routerExplore || s.routerBoard != nil || !wsagent.IsRouterLeadReadTool(name) || s.workflowMode().HidesTool(name) {
		return false
	}
	if _, ok := s.callerBinding.(routerLeadReadHost); !ok {
		return false
	}
	entry, live := s.routerExploreSession()
	return live && entry.scope == roleLeaf && entry.parent == ""
}

// Admission and preflight retain the explorer's own key and leaf role. Only
// actual dispatch resolves the live owner, and only these handler arguments
// receive its key; no general role, forwarding or sidecar authority changes.
func (s *Server) handleRouterLeadRead(ctx context.Context, id json.RawMessage, name string, args map[string]any) (resp response) {
	unavailable := func() response {
		return toolErrorTextResponse(id, "tool unavailable to this read-only exploration worker")
	}
	if !s.routerLeadReadAllowed(name) {
		return unavailable()
	}
	host := s.callerBinding.(routerLeadReadHost)
	caller, key := s.transcriptCaller()
	leadKey, children, live := host.RouterExploreRead(caller, key, name)
	if !live || leadKey == "" {
		return unavailable()
	}
	defer func() { redactBoardKey(&resp, leadKey) }()
	onLead := make(map[string]any, len(args)+1)
	for field, value := range args {
		onLead[field] = value
	}
	onLead["session_key"] = leadKey
	switch name {
	case "whiteboard.query":
		return s.handleWhiteboardQuery(ctx, id, onLead, nil)
	case "agenda.list":
		return s.handleAgendaList(id, onLead)
	case "agent.list":
		return agentListResponse(id, children, onLead)
	}
	return unavailable()
}
