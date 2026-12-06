package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/kang-sw/devenv/internal/wscomputeruse"
)

// ComputerUseHost is daemon-owned. The trusted connection supplies the lead ID;
// arguments cannot select another conversation or executable.
type ComputerUseHost interface {
	ComputerUseAccessRefusal(string) string
	RunComputerUse(context.Context, string, []string, bool) (wscomputeruse.Result, error)
}

const computerUseTool = "computer_use"

func (s *Server) computerUseAccessRefusal(name string) string {
	if name != computerUseTool {
		return ""
	}
	if s.conversation == "" || s.computerUse == nil || s.recordReader == nil {
		return "computer_use: permission denied: Computer Use requires a dashboard-hosted top-level lead"
	}
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	if !ok || !rec.Lead || rec.Parent != nil || rec.ClosedAt != "" {
		return "computer_use: permission denied: Computer Use requires an open top-level lead"
	}
	if !rec.ComputerUseAccess {
		return "computer_use: permission denied: Computer Use access is disabled for this session"
	}
	return s.computerUse.ComputerUseAccessRefusal(s.conversation)
}

func (s *Server) computerUseToolsListed() bool {
	return s.computerUseListed && s.computerUseAccessRefusal(computerUseTool) == ""
}

func (s *Server) handleComputerUse(ctx context.Context, id json.RawMessage, args map[string]any, codeMode bool) response {
	if refusal := s.computerUseAccessRefusal(computerUseTool); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	var argv []string
	switch values := args["args"].(type) {
	case []string:
		argv = values
	case []any:
		for _, value := range values {
			v, ok := value.(string)
			if !ok {
				return toolTextResponse(id, "", fmt.Errorf("computer_use: args must be an array of strings"))
			}
			argv = append(argv, v)
		}
	default:
		return toolTextResponse(id, "", fmt.Errorf("computer_use: args must be an array of strings"))
	}
	result, err := s.computerUse.RunComputerUse(ctx, s.conversation, argv, codeMode)
	resp := toolTextResponse(id, result.Text, err)
	// Keep flushed output even when host cancellation or a hard kill is an error.
	if err != nil && result.Text != "" {
		resp = toolErrorTextResponse(id, err.Error()+"\n"+result.Text)
	}
	for _, img := range result.Images {
		resp = toolImageResponse(resp, contentBlock{Type: "image", MIMEType: img.MIME, Data: base64.StdEncoding.EncodeToString(img.Data)})
	}
	return resp
}
