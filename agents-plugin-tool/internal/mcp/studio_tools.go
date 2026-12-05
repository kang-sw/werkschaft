package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// studio_tools.go is the Rig Studio co-author surface: read-only std template
// and pack inspection, a pack-confined unpack, and a bounded live preview
// command. Every call resolves its pack from the trusted connection binding;
// no argument names a session, pack, or path outside the bound pack.

const (
	studioStdListTool = "studio.std_list"
	studioStdReadTool = "studio.std_read"
	studioUnpackTool  = "studio.unpack"
	studioInspectTool = "studio.inspect"
	studioPreviewTool = "studio.preview"
	studioCaptureTool = "studio.capture"
)

// StudioHost bridges studio.* tools to the dashboard daemon's Studio state.
type StudioHost interface {
	CompanionStudioCapture(ctx context.Context, replyID string, hideProps bool) (wsdashboard.CompanionStudioCaptureResult, error)
	CompanionStudioStdList() []wsdashboard.CompanionStudioStdClip
	CompanionStudioStdRead(ref string) ([]byte, error)
	CompanionStudioUnpack(replyID, ref, targetKey, sentinel string, overwrite bool) (wsdashboard.CompanionStudioUnpackResult, error)
	CompanionStudioInspect(replyID string) (wsdashboard.CompanionStudioInspect, error)
	CompanionStudioPreview(ctx context.Context, replyID string, cmd wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error)
}

var _ StudioHost = (*wsdashboard.Daemon)(nil)

func isStudioTool(name string) bool {
	switch name {
	case studioFileDeleteTool, studioFileRenameTool, studioStdListTool, studioStdReadTool, studioUnpackTool, studioInspectTool, studioPreviewTool, studioCaptureTool:
		return true
	}
	return false
}

// studioReplyID resolves the trusted Rig Studio binding of this connection.
func (s *Server) studioReplyID() (string, error) {
	if s.studio == nil {
		return "", errors.New("Rig Studio tools need the dashboard daemon")
	}
	if !s.isRigStudioConnection() {
		return "", errors.New("Rig Studio tools are available only to a Rig Studio session")
	}
	return wsmailbox.ReplyID(s.hostedSessionKey()), nil
}

func (s *Server) callStudio(ctx context.Context, id json.RawMessage, name string, args map[string]any) response {
	if name == studioFileDeleteTool || name == studioFileRenameTool {
		return s.callStudioFile(id, name, args)
	}
	replyID, err := s.studioReplyID()
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
	}
	str := func(key string) string { v, _ := args[key].(string); return strings.TrimSpace(v) }
	var value any
	switch name {
	case studioStdListTool:
		value = s.studio.CompanionStudioStdList()
	case studioStdReadTool:
		data, err := s.studio.CompanionStudioStdRead(str("ref"))
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
		}
		return toolTextResponse(id, string(data), nil)
	case studioUnpackTool:
		overwrite, _ := args["overwrite"].(bool)
		value, err = s.studio.CompanionStudioUnpack(replyID, str("ref"), str("target_key"), str("sentinel"), overwrite)
	case studioInspectTool:
		value, err = s.studio.CompanionStudioInspect(replyID)
	case studioCaptureTool:
		hideProps := false
		if raw, ok := args["hide_props"]; ok {
			var valid bool
			hideProps, valid = raw.(bool)
			if !valid {
				return toolTextResponse(id, "", fmt.Errorf("%s: hide_props must be a boolean", name))
			}
		}
		value, err = s.studio.CompanionStudioCapture(ctx, replyID, hideProps)
	case studioPreviewTool:
		cmd := wsdashboard.CompanionStudioPreviewCommand{Action: str("action"), ClipKey: str("clip_key"), StdRef: str("std_ref")}
		if raw, ok := args["time_sec"]; ok && raw != nil {
			t, isNum := raw.(float64)
			if !isNum {
				return toolTextResponse(id, "", fmt.Errorf("%s: time_sec must be a number", name))
			}
			cmd.TimeSec = &t
		}
		value, err = s.studio.CompanionStudioPreview(ctx, replyID, cmd)
	default:
		err = fmt.Errorf("unknown studio tool %s", name)
	}
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, value, nil)
	}
	var text string
	switch v := value.(type) {
	case []wsdashboard.CompanionStudioStdClip:
		text = studioStdListText(v)
	case wsdashboard.CompanionStudioUnpackResult:
		text = studioUnpackText(v)
	case wsdashboard.CompanionStudioInspect:
		text = studioInspectText(v)
	case wsdashboard.CompanionStudioPreviewResult:
		text = studioPreviewText(v)
	default:
		return toolJSONResponse(id, value, nil)
	}
	return toolTextResponse(id, text, nil)
}
