package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscomputeruse"
)

// ComputerUseHost is daemon-owned. The trusted connection supplies the lead ID;
// arguments cannot select another conversation, executable, or SSH profile.
// RunComputerUseTarget receives the target this server already resolved from
// the record and, for a remote call, the profile name bound in that same
// record read; the host refuses the call when its own admission recheck
// disagrees instead of rerouting it.
type ComputerUseHost interface {
	ComputerUseAccessRefusal(string) string
	RunComputerUseTarget(ctx context.Context, id, target, expectedProfile string, args []string, codeMode bool) (wscomputeruse.Result, error)
}

const computerUseTool = "computer_use"

// computerUseGranted reports whether either desktop grant is live, using the
// record's own four-way rule so a remote bit without a bound profile never
// counts.
func computerUseGranted(rec wsagent.Record) bool {
	_, localErr := rec.ResolveComputerUseTarget(wsagent.ComputerUseTargetLocal)
	_, remoteErr := rec.ResolveComputerUseTarget(wsagent.ComputerUseTargetRemote)
	return localErr == nil || remoteErr == nil
}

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
	if !computerUseGranted(rec) {
		return "computer_use: permission denied: local and remote Computer Use access are both disabled for this session"
	}
	return s.computerUse.ComputerUseAccessRefusal(s.conversation)
}

func (s *Server) computerUseToolsListed() bool {
	return s.computerUseListed && s.computerUseAccessRefusal(computerUseTool) == ""
}

// computerUseTargetArg reads the optional target. Omission is the only way to
// ask for the sole enabled desktop; an explicit empty, null, or unknown value
// is refused so it can never be mistaken for omission.
func computerUseTargetArg(args map[string]any) (string, error) {
	raw, present := args["target"]
	if !present {
		return "", nil
	}
	if target, ok := raw.(string); ok && (target == wsagent.ComputerUseTargetLocal || target == wsagent.ComputerUseTargetRemote) {
		return target, nil
	}
	encoded, _ := json.Marshal(raw)
	return "", fmt.Errorf("computer_use: target must be \"local\" or \"remote\" (got %s); omit target only when exactly one desktop is enabled; the call did not run", encoded)
}

func (s *Server) handleComputerUse(ctx context.Context, id json.RawMessage, args map[string]any, codeMode bool) response {
	if refusal := s.computerUseAccessRefusal(computerUseTool); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	target, err := computerUseTargetArg(args)
	if err != nil {
		return toolErrorTextResponse(id, err.Error())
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
	// Resolve against one record read and pin both the resolved target and,
	// for remote, the profile bound in that read: the host's admission
	// recheck refuses a later flip instead of substituting the other desktop
	// or a rebound profile.
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	if !ok {
		return toolErrorTextResponse(id, "computer_use: permission denied: Computer Use requires an open top-level lead")
	}
	resolved, err := rec.ResolveComputerUseTarget(target)
	if err != nil {
		return toolErrorTextResponse(id, "computer_use: "+err.Error()+"; the call did not run")
	}
	expectedProfile := ""
	if resolved == wsagent.ComputerUseTargetRemote {
		expectedProfile = rec.ComputerUseRemoteProfile
	}
	result, err := s.computerUse.RunComputerUseTarget(ctx, s.conversation, resolved, expectedProfile, argv, codeMode)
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
