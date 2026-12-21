package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// studio_tools.go is the Rig Studio co-author surface: read-only std template
// and pack inspection, a pack-confined unpack, and a bounded live preview
// command. Every call resolves its pack from the trusted connection binding;
// no argument selects another session or pack. Attachment viewing is confined
// to the bound session inbox rather than the pack.

const (
	studioStdListTool        = "studio.std_list"
	studioStdReadTool        = "studio.std_read"
	studioUnpackTool         = "studio.unpack"
	studioMaterializeTool    = "studio.materialize"
	studioInspectTool        = "studio.inspect"
	studioPreviewTool        = "studio.preview"
	studioCaptureTool        = "studio.capture"
	studioViewAttachmentTool = "studio.view_attachment"
)

// StudioHost bridges studio.* tools to the dashboard daemon's Studio state.
type StudioHost interface {
	CompanionStudioCapture(ctx context.Context, replyID string, opts wsdashboard.CompanionStudioCaptureOptions) (wsdashboard.CompanionStudioCaptureResult, error)
	CompanionStudioStdList() []wsdashboard.CompanionStudioStdClip
	CompanionStudioStdRead(ref string) ([]byte, error)
	CompanionStudioUnpack(replyID, ref, targetKey, sentinel string, overwrite bool) (wsdashboard.CompanionStudioUnpackResult, error)
	CompanionStudioMaterialize(replyID, clipKey string, stateMachine bool) (wsdashboard.CompanionStudioMaterializeResult, error)
	CompanionStudioInspect(replyID string) (wsdashboard.CompanionStudioInspect, error)
	CompanionStudioPreview(ctx context.Context, replyID string, cmd wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error)
	NotifyCompanionStudioFiles(replyID string) error
}

var _ StudioHost = (*wsdashboard.Daemon)(nil)

func isStudioTool(name string) bool {
	switch name {
	case studioViewAttachmentTool, studioFileDeleteTool, studioFileRenameTool, studioStdListTool, studioStdReadTool, studioUnpackTool, studioMaterializeTool, studioInspectTool, studioPreviewTool, studioCaptureTool:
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
	case studioViewAttachmentTool:
		return s.viewStudioAttachment(id, str("path"))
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
	case studioMaterializeTool:
		var stateMachine bool
		if raw, ok := args["state_machine"]; ok && raw != nil {
			b, isBool := raw.(bool)
			if !isBool {
				return toolTextResponse(id, "", fmt.Errorf("%s: state_machine must be a boolean", name))
			}
			stateMachine = b
		}
		if raw, ok := args["clip_key"]; ok && raw != nil {
			if _, isStr := raw.(string); !isStr {
				return toolTextResponse(id, "", fmt.Errorf("%s: clip_key must be a string", name))
			}
		}
		clipKey := str("clip_key")
		if clipKey == "" && !stateMachine {
			return toolTextResponse(id, "", fmt.Errorf("%s: specify clip_key or state_machine:true", name))
		}
		if clipKey != "" && stateMachine {
			return toolTextResponse(id, "", fmt.Errorf("%s: clip_key and state_machine are mutually exclusive", name))
		}
		value, err = s.studio.CompanionStudioMaterialize(replyID, clipKey, stateMachine)
	case studioInspectTool:
		value, err = s.studio.CompanionStudioInspect(replyID)
	case studioCaptureTool:
		opts, parseErr := parseStudioCaptureOptions(args)
		if parseErr != nil {
			return toolTextResponse(id, "", parseErr)
		}
		value, err = s.studio.CompanionStudioCapture(ctx, replyID, opts)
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
	if capture, ok := value.(wsdashboard.CompanionStudioCaptureResult); ok {
		resp := toolJSONResponse(id, value, nil)
		if capture.AttachmentPath != "" {
			if image, _, _, err := s.studioAttachmentImage(capture.AttachmentPath); err == nil {
				return toolImageResponse(resp, image)
			}
		}
		return resp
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
	case wsdashboard.CompanionStudioMaterializeResult:
		text = studioMaterializeText(v)
	case wsdashboard.CompanionStudioInspect:
		text = studioInspectText(v)
	case wsdashboard.CompanionStudioPreviewResult:
		text = studioPreviewText(v)
	default:
		return toolJSONResponse(id, value, nil)
	}
	return toolTextResponse(id, text, nil)
}

func parseStudioCaptureOptions(args map[string]any) (opts wsdashboard.CompanionStudioCaptureOptions, err error) {
	defer func() {
		if err != nil && !strings.HasPrefix(err.Error(), "studio.capture: ") {
			err = fmt.Errorf("studio.capture: %w", err)
		}
	}()
	if raw, ok := args["hide_props"]; ok {
		var valid bool
		opts.HideProps, valid = raw.(bool)
		if !valid {
			return opts, fmt.Errorf("hide_props must be a boolean")
		}
	}
	number := func(key string) (*float64, error) {
		raw, ok := args[key]
		if !ok {
			return nil, nil
		}
		n, ok := raw.(float64)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fmt.Errorf("%s must be a finite number", key)
		}
		return &n, nil
	}
	n, err := number("frames")
	if err != nil {
		return opts, err
	}
	if n != nil {
		if math.Trunc(*n) != *n || *n < 2 || *n > 12 {
			return opts, fmt.Errorf("frames must be an integer in 2..12")
		}
		v := int(*n)
		opts.Frames = &v
	}
	opts.StartSec, err = number("start_sec")
	if err != nil {
		return opts, err
	}
	opts.EndSec, err = number("end_sec")
	if err != nil {
		return opts, err
	}
	if raw, ok := args["times_sec"]; ok {
		values, ok := raw.([]any)
		if !ok {
			return opts, fmt.Errorf("times_sec must be an array of finite numbers")
		}
		opts.TimesSec = make([]float64, len(values))
		for i, raw := range values {
			n, ok := raw.(float64)
			if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
				return opts, fmt.Errorf("times_sec must contain finite numbers")
			}
			opts.TimesSec[i] = n
		}
	}
	if raw, ok := args["view"]; ok {
		var valid bool
		opts.View, valid = raw.(string)
		if !valid {
			return opts, fmt.Errorf("view must be a string")
		}
	}
	for key, target := range map[string]*string{"overlay": &opts.Overlay, "trace_bones": &opts.TraceBones} {
		if raw, ok := args[key]; ok {
			value, valid := raw.(string)
			if !valid {
				return opts, fmt.Errorf("%s must be a string", key)
			}
			*target = value
		}
	}
	if raw, ok := args["trace_steps"]; ok {
		n, valid := raw.(float64)
		if !valid || math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return opts, fmt.Errorf("trace_steps must be an integer in 4..24")
		}
		// Bound before conversion to avoid overflowing int; validation owns the range.
		if n < 4 || n > 24 {
			v := 0
			opts.TraceSteps = &v
		} else {
			v := int(n)
			opts.TraceSteps = &v
		}
	}
	if raw, ok := args["layered"]; ok {
		var valid bool
		opts.Layered, valid = raw.(bool)
		if !valid {
			return opts, fmt.Errorf("layered must be a boolean")
		}
	}
	if raw, ok := args["layered_preset"]; ok {
		value, valid := raw.(string)
		if !valid {
			return opts, fmt.Errorf("layered_preset must be a string")
		}
		opts.LayeredPreset = strings.TrimSpace(value)
	}
	opts.LayeredDurationSec, err = number("layered_duration_sec")
	if err != nil {
		return opts, err
	}
	if raw, ok := args["layered_events"]; ok {
		events, err := parseStudioLayeredInputEvents(raw)
		if err != nil {
			return opts, err
		}
		opts.LayeredEvents = events
	}
	_, _, err = wsdashboard.ValidateCompanionStudioCaptureOptions(opts)
	return opts, err
}

// parseStudioLayeredInputEvents converts the JSON-decoded layered_events
// argument into validated input events. Range and bound checks live in
// ValidateCompanionStudioCaptureOptions; this pass only checks JSON shapes so
// payloads stay the exact nested objects the caller supplied.
func parseStudioLayeredInputEvents(raw any) ([]wsdashboard.CompanionStudioLayeredInputEvent, error) {
	values, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("layered_events must be an array")
	}
	if len(values) > 64 {
		return nil, fmt.Errorf("layered_events must have at most 64 entries")
	}
	events := make([]wsdashboard.CompanionStudioLayeredInputEvent, len(values))
	for i, item := range values {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("layered_events[%d] must be an object", i)
		}
		for key := range entry {
			if key != "at_sec" && key != "kind" && key != "payload" {
				return nil, fmt.Errorf("layered_events[%d] has unknown field %q", i, key)
			}
		}
		atSec, ok := entry["at_sec"].(float64)
		if !ok || math.IsNaN(atSec) || math.IsInf(atSec, 0) {
			return nil, fmt.Errorf("layered_events[%d].at_sec must be a finite number", i)
		}
		kind, ok := entry["kind"].(string)
		if !ok {
			return nil, fmt.Errorf("layered_events[%d].kind must be a string", i)
		}
		events[i] = wsdashboard.CompanionStudioLayeredInputEvent{AtSec: atSec, Kind: kind}
		if payloadRaw, present := entry["payload"]; present {
			payload, ok := payloadRaw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("layered_events[%d].payload must be an object", i)
			}
			events[i].Payload = payload
		}
	}
	return events, nil
}
