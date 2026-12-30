package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// sessionOpenCardTool opens a file preview or directory explorer card in the
// caller's own dashboard session page.
const sessionOpenCardTool = "session.open_card"

const openCardLeadOnly = sessionOpenCardTool + " is available only to an open top-level hosted lead session"

// CardOpenHost is the dashboard daemon's card opener. It applies the session
// root confinement and the credential-location denial itself; the tool passes
// the connection's trusted conversation as the only session identity.
type CardOpenHost interface {
	OpenSessionCard(ctx context.Context, req wsdashboard.CardOpenRequest) (wsdashboard.CardOpenResult, error)
}

// openCardRefusal is the tool's one connection predicate: the trusted
// conversation binding, never a supplied key, must name an open top-level lead
// without a companion role. It needs no dashboard-control opt-in.
func (s *Server) openCardRefusal() string {
	// A prompt render serves no session, so it never dispatches.
	if s.connectionDescriptor().leadRender || s.conversation == "" || s.recordReader == nil {
		return openCardLeadOnly
	}
	if rec, ok := s.recordReader.RecordByReplyID(s.conversation); !ok || !openCardRecordAllowed(rec) {
		return openCardLeadOnly
	}
	return ""
}

func openCardRecordAllowed(rec wsagent.Record) bool {
	return rec.Lead && rec.Parent == nil && rec.ClosedAt == "" && rec.HandedOffAt == "" && rec.CompanionRole == "" && !isCompanionBodyRecord(rec)
}

func (s *Server) openCardAccessRefusal(name string) string {
	if name != sessionOpenCardTool {
		return ""
	}
	return s.openCardRefusal()
}

// openCardListed adds the session named by key, which can only narrow the
// connection's answer: a lead may pass a descendant's key. A prompt render,
// which serves worker catalogs too, has no connection to check and maybe no
// record yet, so there the named session alone decides.
func (s *Server) openCardListed(key string, entry sessionEntry) bool {
	if !s.connectionDescriptor().leadRender && s.openCardRefusal() != "" {
		return false
	}
	if !entry.isTopLevelLead() || entry.companionRole != "" {
		return false
	}
	if s.recordReader == nil {
		return true // Only a render gets here without one.
	}
	rec, ok := s.recordReader.RecordByReplyID(wsmailbox.ReplyID(key))
	return !ok || openCardRecordAllowed(rec)
}

// openCardResult carries path for a preview and dir for an explorer, where an
// empty dir is the session root. A request pending owner confirmation carries
// neither: its empty host path is not the session root, and the result must not
// name the outside target.
type openCardResult struct {
	Status            wsdashboard.CardOpenStatus `json:"status"`
	RequestID         string                     `json:"request_id"`
	Kind              wsdashboard.CardOpenKind   `json:"kind"`
	Path              string                     `json:"path,omitempty"`
	Dir               *string                    `json:"dir,omitempty"`
	ActiveSubscribers int                        `json:"active_subscribers"`
}

func (s *Server) handleSessionOpenCard(ctx context.Context, id json.RawMessage, args map[string]any) response {
	if refusal := s.openCardRefusal(); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	req, err := openCardRequest(args)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", sessionOpenCardTool, err))
	}
	if s.cardOpen == nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: this session has no dashboard host to open cards", sessionOpenCardTool))
	}
	req.ReplyID = s.conversation
	res, err := s.cardOpen.OpenSessionCard(ctx, req)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", sessionOpenCardTool, err))
	}
	out := openCardResult{Status: res.Status, RequestID: res.RequestID, Kind: res.Kind, ActiveSubscribers: res.ActiveSubscribers}
	switch {
	case res.Status == wsdashboard.CardOpenPendingConfirmation:
	case res.Kind == wsdashboard.CardOpenExplorer:
		out.Dir = &res.Path
	default:
		out.Path = res.Path
	}
	return toolJSONResponse(id, out, nil)
}

// openCardRequest reads everything but the session identity.
func openCardRequest(args map[string]any) (wsdashboard.CardOpenRequest, error) {
	req := wsdashboard.CardOpenRequest{Focus: true}
	text := map[string]string{}
	for _, name := range []string{"kind", "path", "dir"} {
		if raw := args[name]; raw != nil {
			value, ok := raw.(string)
			if !ok {
				return req, fmt.Errorf("%s must be a string", name)
			}
			text[name] = value
		}
	}
	req.Kind = wsdashboard.CardOpenKind(text["kind"])
	switch req.Kind {
	case wsdashboard.CardOpenPreview:
		if text["path"] == "" {
			return req, errors.New("path is required for kind preview")
		}
		if text["dir"] != "" {
			return req, errors.New("dir applies only to kind explorer")
		}
		req.Path = text["path"]
	case wsdashboard.CardOpenExplorer:
		if text["path"] != "" {
			return req, errors.New("path applies only to kind preview; use dir")
		}
		req.Path = text["dir"]
	default:
		return req, errors.New("kind must be preview or explorer")
	}
	if raw := args["line"]; raw != nil {
		line, ok := positiveIntArg(raw)
		if !ok || req.Kind != wsdashboard.CardOpenPreview {
			return req, errors.New("line must be a positive integer and applies only to kind preview")
		}
		req.Line = line
	}
	if raw := args["focus"]; raw != nil {
		focus, ok := raw.(bool)
		if !ok {
			return req, errors.New("focus must be a boolean")
		}
		req.Focus = focus
	}
	return req, nil
}
