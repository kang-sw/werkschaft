package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// agentDecideApprovalTool answers one approval request of an agent working
// under the calling lead. It is not one of the isAgentTool tools: those a
// forwarding worker reaches with its token, and this one only a lead may call.
const agentDecideApprovalTool = "agent.decide_approval"

const agentApprovalLeadOnly = agentDecideApprovalTool + ": permission denied: only an open top-level hosted lead session may answer, over its own connection and with its own session key"

// ancestorApprovalHost is the daemon runner's answer side. A session names
// itself only by its authenticated conversation and open generation. The
// user's own answers have no path here.
type ancestorApprovalHost interface {
	DecideAncestorApproval(approver string, gen uint64, id string, approve bool) error
}

// agentApprovalRefusal is the connection predicate: the trusted conversation
// binding, never a supplied key, must name an open top-level lead, and the
// daemon's runner must be there to take the answer.
func (s *Server) agentApprovalRefusal() string {
	if s.routerExplore || s.workerForwards() || s.openCardRefusal() != "" {
		return agentApprovalLeadOnly
	}
	if _, ok := s.curlAccessReader.(ancestorApprovalHost); !ok {
		return agentApprovalLeadOnly
	}
	return ""
}

// agentApprovalAccessRefusal applies the predicate wherever a tool is
// discovered or dispatched. A prompt render has no connection to check: the
// session it renders for decides there, and it never dispatches.
func (s *Server) agentApprovalAccessRefusal(name string) string {
	if name != agentDecideApprovalTool || s.connectionDescriptor().leadRender {
		return ""
	}
	return s.agentApprovalRefusal()
}

type agentApprovalResult struct {
	ApprovalID string `json:"approval_id"`
	Status     string `json:"status"`
}

func (s *Server) handleAgentDecideApproval(id json.RawMessage, args map[string]any) response {
	if refusal := s.agentApprovalRefusal(); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	// The connection rule also admits a descendant's key. An answer speaks for
	// the connected lead alone, so only its own key passes. The refusal never
	// repeats the supplied key.
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	if entry, ok := s.lookupSession(key); key == "" || key != s.hostedSessionKey() || !ok || !entry.isTopLevelLead() || entry.companionRole != "" {
		return toolErrorTextResponse(id, agentApprovalLeadOnly)
	}
	if why := strictDoArguments(agentDecideApprovalTool, args, true); why != "" {
		return toolErrorTextResponse(id, why)
	}
	approvalID, _ := args["approval_id"].(string)
	approve, decided := args["approve"].(bool)
	if approvalID == "" || !decided {
		return toolTextResponse(id, "", errors.New(agentDecideApprovalTool+": approval_id and a boolean approve are required"))
	}
	owner, err := s.curlAccessReader.ExecOwner(s.conversation)
	if err == nil {
		err = s.curlAccessReader.(ancestorApprovalHost).DecideAncestorApproval(owner.ID, owner.Gen, approvalID, approve)
	}
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", agentDecideApprovalTool, err))
	}
	out := agentApprovalResult{ApprovalID: approvalID, Status: "denied"}
	if approve {
		out.Status = "approved"
	}
	return toolJSONResponse(id, out, nil)
}
