package mcp

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Argument parsing for the hybrid guide fields of ws/daemon.highlight
// (after_click_message, off_target_message, next_prep_message, finish_label,
// interaction, and the static steps[] script). Every field is optional; a call
// without them parses exactly as before.

// parseHighlightTarget decodes one target object. path names it in errors
// ("target", or "steps[2].target").
func parseHighlightTarget(raw any, path string) (*wsdashboard.DaemonHighlightTarget, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: %s must be an object", daemonHighlightTool, path)
	}
	t := &wsdashboard.DaemonHighlightTarget{}
	for key, val := range obj {
		switch key {
		case "ref", "selector", "text":
			str, ok := val.(string)
			if !ok {
				return nil, fmt.Errorf("%s: %s.%s must be a string", daemonHighlightTool, path, key)
			}
			switch key {
			case "ref":
				t.Ref = str
			case "selector":
				t.Selector = str
			default:
				t.Text = str
			}
		case "generation":
			n, ok := positiveIntArg(val)
			if !ok {
				return nil, fmt.Errorf("%s: %s.generation must be a positive integer", daemonHighlightTool, path)
			}
			t.Generation = uint64(n)
		default:
			return nil, fmt.Errorf("%s: unknown %s field %q (allowed: ref, selector, text, generation)", daemonHighlightTool, path, key)
		}
	}
	return t, nil
}

func parseHighlightBool(args map[string]any, key, path string) (bool, error) {
	raw, present := args[key]
	if !present || raw == nil {
		return false, nil
	}
	b, ok := raw.(bool)
	if !ok {
		return false, fmt.Errorf("%s: %s%s must be a boolean", daemonHighlightTool, path, key)
	}
	return b, nil
}

// parseHighlightGuideFields fills the hybrid guide fields of req from args.
func parseHighlightGuideFields(args map[string]any, req *wsdashboard.DaemonHighlightRequest) error {
	for _, field := range []struct {
		key string
		dst *string
	}{
		{"interaction", &req.Interaction}, {"next_label", &req.NextLabel}, {"after_click_message", &req.AfterClickMessage},
		{"off_target_message", &req.OffTargetMessage}, {"next_prep_message", &req.NextPrepMessage}, {"finish_label", &req.FinishLabel},
	} {
		v, err := daemonOptionalStringArg(daemonHighlightTool, field.key, args)
		if err != nil {
			return err
		}
		*field.dst = v
	}
	final, err := parseHighlightBool(args, "is_final", "")
	if err != nil {
		return err
	}
	req.IsFinal = final
	raw, present := args["steps"]
	if !present || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("%s: steps must be an array of objects", daemonHighlightTool)
	}
	if len(list) == 0 {
		return fmt.Errorf("%s: steps must not be empty (omit it for a single step)", daemonHighlightTool)
	}
	for i, item := range list {
		step, err := parseHighlightStep(item, i)
		if err != nil {
			return err
		}
		req.Steps = append(req.Steps, step)
	}
	return nil
}

func parseHighlightStep(item any, i int) (wsdashboard.DaemonHighlightStep, error) {
	var st wsdashboard.DaemonHighlightStep
	path := fmt.Sprintf("steps[%d]", i)
	obj, ok := item.(map[string]any)
	if !ok {
		return st, fmt.Errorf("%s: %s must be an object", daemonHighlightTool, path)
	}
	for key, val := range obj {
		switch key {
		case "target":
			if val == nil {
				continue
			}
			t, err := parseHighlightTarget(val, path+".target")
			if err != nil {
				return st, err
			}
			st.Target = t
		case "is_final":
			b, err := parseHighlightBool(obj, key, path+".")
			if err != nil {
				return st, err
			}
			st.IsFinal = b
		case "ref", "selector", "text", "message", "label", "style", "interaction", "next_label",
			"after_click_message", "off_target_message", "next_prep_message", "finish_label":
			str, err := daemonOptionalStringArg(daemonHighlightTool, path+"."+key, map[string]any{path + "." + key: val})
			if err != nil {
				return st, err
			}
			dst := map[string]*string{
				"ref": &st.Ref, "selector": &st.Selector, "text": &st.Text, "message": &st.Message, "label": &st.Label,
				"style": &st.Style, "interaction": &st.Interaction, "next_label": &st.NextLabel,
				"after_click_message": &st.AfterClickMessage, "off_target_message": &st.OffTargetMessage,
				"next_prep_message": &st.NextPrepMessage, "finish_label": &st.FinishLabel,
			}[key]
			*dst = str
		default:
			return st, fmt.Errorf("%s: unknown %s field %q", daemonHighlightTool, path, key)
		}
	}
	return st, nil
}
