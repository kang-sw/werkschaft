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
)

// StudioHost bridges studio.* tools to the dashboard daemon's Studio state.
type StudioHost interface {
	CompanionStudioStdList() []wsdashboard.CompanionStudioStdClip
	CompanionStudioStdRead(ref string) ([]byte, error)
	CompanionStudioUnpack(replyID, ref, targetKey string, overwrite bool) (wsdashboard.CompanionStudioUnpackResult, error)
	CompanionStudioInspect(replyID string) (wsdashboard.CompanionStudioInspect, error)
	CompanionStudioPreview(ctx context.Context, replyID string, cmd wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error)
}

var _ StudioHost = (*wsdashboard.Daemon)(nil)

func isStudioTool(name string) bool {
	switch name {
	case studioStdListTool, studioStdReadTool, studioUnpackTool, studioInspectTool, studioPreviewTool:
		return true
	}
	return false
}

func studioTools() []map[string]any {
	object := func(props map[string]any, required ...string) map[string]any {
		schema := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			schema["required"] = required
		}
		return schema
	}
	format := stringProperty(formatPropertyDescription)
	return []map[string]any{
		{
			"name":        studioStdListTool,
			"description": "List the embedded std clip templates (ref std:<group>/<name>, local key, duration, loop, step count). Read-only.",
			"inputSchema": object(map[string]any{"format": format}),
		},
		{
			"name":        studioStdReadTool,
			"description": "Read one embedded std clip template verbatim by ref (std:<group>/<name> from studio.std_list). Read-only.",
			"inputSchema": object(map[string]any{"ref": stringProperty("Std clip ref, for example std:motion/nod.")}, "ref"),
		},
		{
			"name":        studioUnpackTool,
			"description": "Copy one std template into this pack as clips-v2/<key>.clip2.json and register it in the pack catalog; the open Rig Studio tab refreshes. Refuses an existing key unless overwrite is true.",
			"inputSchema": object(map[string]any{
				"ref":        stringProperty("Std clip ref from studio.std_list."),
				"target_key": stringProperty("Optional local clip key; defaults to the template's own key."),
				"overwrite":  boolProperty("Replace an existing clip with the same key. Defaults to false."),
				"format":     format,
			}, "ref"),
		},
		{
			"name":        studioInspectTool,
			"description": "Snapshot this pack and the live Rig Studio state: local clips-v2 keys, catalog actions, current selection, playhead and playback, preview validation errors, and VRM bones and expressions. Read-only.",
			"inputSchema": object(map[string]any{"format": format}),
		},
		{
			"name":        studioPreviewTool,
			"description": "Drive the open Rig Studio preview for this pack: select (clip_key or std_ref), play, pause, seek (time_sec), or reload. Waits briefly for the tab to acknowledge; returns connected:false at once when no tab is open.",
			"inputSchema": object(map[string]any{
				"action":   enumStringProperty("Preview action.", []string{"select", "play", "pause", "seek", "reload"}),
				"clip_key": stringProperty("select: a clips-v2 key in this pack."),
				"std_ref":  stringProperty("select: a std template ref."),
				"time_sec": numberProperty("seek: playhead time in seconds."),
				"format":   format,
			}, "action"),
		},
	}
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
		value, err = s.studio.CompanionStudioUnpack(replyID, str("ref"), str("target_key"), overwrite)
	case studioInspectTool:
		value, err = s.studio.CompanionStudioInspect(replyID)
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
