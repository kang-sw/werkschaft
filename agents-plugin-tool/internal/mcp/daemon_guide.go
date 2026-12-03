package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Companion interactive guide tools: ws/daemon.highlight (non-mutating visual
// overlay) and ws/daemon.monitor (opt-in structural UI event subscription).
// Together with daemon.tabs and daemon.dom they form the guide set the Tier-1
// companion-body may use directly; daemon.curl, daemon.ui, and
// daemon.screenshot stay with companion-work and opted-in leads.
const (
	daemonHighlightTool = "daemon.highlight"
	daemonMonitorTool   = "daemon.monitor"
)

// DaemonGuideHost is the optional guide surface of a DaemonControlHost. A
// host that does not implement it answers guide_unavailable.
type DaemonGuideHost interface {
	DaemonHighlight(ctx context.Context, req wsdashboard.DaemonHighlightRequest) (wsdashboard.DaemonHighlightResponse, error)
	DaemonMonitor(ctx context.Context, req wsdashboard.DaemonMonitorRequest) (wsdashboard.DaemonMonitorStatus, error)
}

// isDaemonGuideTool reports the guide subset of ws/daemon.* granted to an open
// top-level companion-body session.
func isDaemonGuideTool(name string) bool {
	switch name {
	case daemonTabsTool, daemonDOMTool, daemonHighlightTool, daemonMonitorTool:
		return true
	default:
		return false
	}
}

const daemonGuideToolList = "daemon.tabs, daemon.dom, daemon.highlight, daemon.monitor"

// daemonControlListedFor reports whether one ws/daemon.* tool is advertised
// on this connection's tools/list, call discovery, and agy DirectTools.
func (s *Server) daemonControlListedFor(name string) bool {
	return s.daemonControlCallRefusal(name) == ""
}

func daemonGuideHost(h DaemonControlHost) (DaemonGuideHost, bool) {
	g, ok := h.(DaemonGuideHost)
	return g, ok
}

func guideUnavailableResponse(id json.RawMessage, name string) response {
	raw, _ := json.Marshal(wsdashboard.DaemonControlError{Code: "guide_unavailable", Reason: "host_unsupported", Message: name + ": this dashboard host does not provide guide tools"})
	return toolErrorTextResponse(id, string(raw))
}

func daemonFormatJSON(toolName string, args map[string]any) (bool, error) {
	v, err := daemonOptionalStringArg(toolName, "format", args)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "text":
		return false, nil
	case "json":
		return true, nil
	default:
		return false, fmt.Errorf("%s: format must be \"json\" or omitted", toolName)
	}
}

func (s *Server) handleDaemonHighlight(ctx context.Context, id json.RawMessage, args map[string]any) response {
	host, ok := daemonGuideHost(s.daemonControl)
	if !ok {
		return guideUnavailableResponse(id, daemonHighlightTool)
	}
	asJSON, err := daemonFormatJSON(daemonHighlightTool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	action, err := stringArg(daemonHighlightTool, "action", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	req := wsdashboard.DaemonHighlightRequest{Action: action}
	for _, field := range []struct {
		key string
		dst *string
	}{{"id", &req.ID}, {"tab_id", &req.TabID}, {"comment", &req.Comment}, {"style", &req.Style}} {
		v, err := daemonOptionalStringArg(daemonHighlightTool, field.key, args)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		*field.dst = v
	}
	if raw, present := args["target"]; present && raw != nil {
		t, err := parseHighlightTarget(raw, "target")
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		req.Target = t
	}
	if err := parseHighlightGuideFields(args, &req); err != nil {
		return toolTextResponse(id, "", err)
	}
	resp, err := host.DaemonHighlight(ctx, req)
	if err != nil {
		return daemonControlErrorResponse(id, err)
	}
	if asJSON {
		return toolJSONResponse(id, resp, nil)
	}
	return toolTextResponse(id, compactHighlightText(resp), nil)
}

func compactHighlightText(r wsdashboard.DaemonHighlightResponse) string {
	parts := []string{"highlight", r.Action}
	if r.ID != "" {
		parts = append(parts, "id="+r.ID)
	}
	if r.TabID != "" {
		parts = append(parts, "tab="+r.TabID)
	}
	if r.Action == "show" {
		if r.Style != "" {
			parts = append(parts, "style="+r.Style)
		}
		if r.TargetKind != "" {
			parts = append(parts, "target="+r.TargetKind)
		}
		if r.Scope != "" {
			parts = append(parts, "scope="+r.Scope)
		}
		if r.Visible {
			parts = append(parts, "visible")
		} else {
			parts = append(parts, "offscreen")
		}
		if r.Steps > 0 {
			parts = append(parts, "steps="+strconv.Itoa(r.Steps))
		}
		if r.Rect != nil {
			parts = append(parts, fmt.Sprintf("rect=%s,%s %sx%s", fmtPx(r.Rect.X), fmtPx(r.Rect.Y), fmtPx(r.Rect.Width), fmtPx(r.Rect.Height)))
		}
	} else {
		parts = append(parts, "cleared="+strconv.Itoa(r.Cleared))
	}
	return strings.Join(parts, " ")
}

func fmtPx(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func (s *Server) handleDaemonMonitor(ctx context.Context, id json.RawMessage, args map[string]any) response {
	host, ok := daemonGuideHost(s.daemonControl)
	if !ok {
		return guideUnavailableResponse(id, daemonMonitorTool)
	}
	asJSON, err := daemonFormatJSON(daemonMonitorTool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	action, err := stringArg(daemonMonitorTool, "action", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	req := wsdashboard.DaemonMonitorRequest{Owner: s.conversation, Action: action}
	for _, field := range []struct {
		key string
		dst *string
	}{{"title", &req.Title}, {"subtitle", &req.Subtitle}} {
		v, err := daemonOptionalStringArg(daemonMonitorTool, field.key, args)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		*field.dst = v
	}
	if raw, present := args["events"]; present && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("%s: events must be an array of strings", daemonMonitorTool))
		}
		for _, item := range list {
			str, ok := item.(string)
			if !ok {
				return toolTextResponse(id, "", fmt.Errorf("%s: events must be an array of strings", daemonMonitorTool))
			}
			req.Events = append(req.Events, str)
		}
	}
	for _, field := range []struct {
		key string
		dst *int
	}{{"ttl_sec", &req.TTLSec}, {"debounce_ms", &req.DebounceMS}} {
		if raw, present := args[field.key]; present && raw != nil {
			n, ok := positiveIntArg(raw)
			if !ok {
				return toolTextResponse(id, "", fmt.Errorf("%s: %s must be a positive integer", daemonMonitorTool, field.key))
			}
			*field.dst = n
		}
	}
	st, err := host.DaemonMonitor(ctx, req)
	if err != nil {
		return daemonControlErrorResponse(id, err)
	}
	if asJSON {
		return toolJSONResponse(id, st, nil)
	}
	return toolTextResponse(id, compactMonitorText(strings.ToLower(strings.TrimSpace(action)), st), nil)
}

func compactMonitorText(action string, st wsdashboard.DaemonMonitorStatus) string {
	if !st.Active && st.MonitorID == "" {
		if st.StopReason != "" {
			return "monitor inactive last_stop=" + st.StopReason
		}
		return "monitor inactive"
	}
	parts := []string{"monitor", action}
	if st.Active {
		parts = append(parts, "active")
	} else {
		parts = append(parts, "stopped")
	}
	parts = append(parts, "id="+st.MonitorID)
	if len(st.Events) > 0 {
		parts = append(parts, "events="+strings.Join(st.Events, ","))
	}
	if st.Active {
		parts = append(parts, fmt.Sprintf("ttl=%ds remaining=%ds debounce=%dms", st.TTLSec, st.RemainingSec, st.DebounceMS))
	}
	parts = append(parts, fmt.Sprintf("delivered=%d coalesced=%d suppressed=%d", st.Delivered, st.Coalesced, st.Suppressed))
	if st.StopReason != "" {
		parts = append(parts, "reason="+st.StopReason)
	}
	return strings.Join(parts, " ")
}
