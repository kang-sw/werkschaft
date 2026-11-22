package mcp

import (
	"context"
	"encoding/json"
	"strings"
)

// TurnCall is one ws MCP tools/call counted against its conversation's turn
// slot (the daemon's agent turn semaphore). Ready runs before any reply of
// the call is written, whatever the reply is, and may wait (bounded, and
// ended by ctx); Cancel runs the moment the client abandons the request,
// whether or not the handler has reached Ready; End runs once the call is
// over.
type TurnCall interface {
	Ready(ctx context.Context)
	Cancel()
	End()
}

// TurnCalls is the daemon's turn accounting of the ws MCP calls one hosted
// conversation's model has in flight. BeginMCPCall never returns nil; a
// call whose processGen is not the generation of the process the
// conversation's turn runs on (a late request of a replaced process) is
// not counted.
type TurnCalls interface {
	BeginMCPCall(conversation string, processGen uint64) TurnCall
}

// beginTurnCall starts the turn accounting of req when it is a ws MCP tool
// call of a hosted conversation, else returns nil. The attribution is the
// connection's trusted conversation binding alone: neither a session_key
// argument nor a hello names one.
func (s *Server) beginTurnCall(req request) TurnCall {
	if s.turnCalls == nil || s.conversation == "" || !s.countsAsTurnCall(req) {
		return nil
	}
	return s.turnCalls.BeginMCPCall(s.conversation, s.processGen)
}

// countsAsTurnCall reports whether req is a tools/call the model waits on:
// not initialize, not tool discovery (a call envelope naming a tool without
// arguments returns its schema), and not the adapter's own dashboard
// traffic. A call through the call envelope counts once, as the outer call.
func (s *Server) countsAsTurnCall(req request) bool {
	if req.Method != "tools/call" {
		return false
	}
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if json.Unmarshal(req.Params, &p) != nil {
		return false
	}
	aliases := s.connectionDescriptor().aliases
	name := aliases.canonical(strings.TrimSpace(p.Name))
	if name == "call" {
		inner, _ := p.Arguments["tool"].(string)
		inner = aliases.canonical(strings.TrimSpace(inner))
		if _, present := p.Arguments["arguments"]; inner == "" || !present {
			return false
		}
		name = inner
	}
	return name != "" && !strings.HasPrefix(name, "dashboard.")
}
