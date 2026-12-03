package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const (
	daemonCurlTool              = "daemon.curl"
	daemonTabsTool              = "daemon.tabs"
	daemonDOMTool               = "daemon.dom"
	daemonUITool                = "daemon.ui"
	daemonScreenshotTool        = "daemon.screenshot"
	daemonRequestPermissionTool = "daemon.request_permission"
)

// DaemonControlHost bridges the MCP server to the dashboard daemon's local
// loopback curl, multi-tab registry, semantic DOM/UI bridge, staged screenshot
// capture, and 1-click confirmation layer (wsdashboard.Daemon).
type DaemonControlHost interface {
	DaemonCurl(ctx context.Context, req wsdashboard.DaemonCurlRequest) (wsdashboard.DaemonCurlResponse, error)
	DaemonTabs() []wsdashboard.DaemonTabInfo
	DaemonDOM(ctx context.Context, req wsdashboard.DaemonDOMRequest) (wsdashboard.DaemonDOMSnapshot, error)
	DaemonUI(ctx context.Context, req wsdashboard.DaemonUIRequest) (wsdashboard.DaemonUIResponse, error)
	DaemonScreenshot(ctx context.Context, req wsdashboard.DaemonScreenshotRequest) (wsdashboard.DaemonScreenshotResponse, error)
	DaemonRequestPermission(ctx context.Context, req wsdashboard.DaemonPermissionRequest) (wsdashboard.DaemonPermissionResult, error)
	RequestDaemonConfirmation(ctx context.Context, req wsdashboard.DaemonConfirmRequest) wsdashboard.DaemonConfirmResult
}

func isDaemonControlTool(name string) bool {
	return strings.HasPrefix(name, "daemon.")
}

func isCompanionBodyRecord(rec wsagent.Record) bool {
	if strings.EqualFold(strings.TrimSpace(rec.CompanionRole), CompanionRoleBody) {
		return true
	}
	p := strings.ToLower(strings.TrimSpace(rec.Profile))
	return p == "companion-body" || strings.HasPrefix(p, "companion-body-")
}

func isCompanionWorkRecord(rec wsagent.Record) bool {
	return strings.EqualFold(strings.TrimSpace(rec.CompanionRole), CompanionRoleWork)
}

func daemonCoreTools() []map[string]any {
	return generatedToolDefsByNames("daemon.curl", "daemon.tabs", "daemon.dom", "daemon.ui", "daemon.screenshot", "daemon.request_permission")
}

// daemonControlCallRefusal returns a non-empty refusal message when this
// connection is not authorized to invoke a ws/daemon.* tool. Enforces:
//   - trusted hosted conversation binding (never launcher/out-of-daemon/worker)
//   - open top-level lead record, never a worker child
//   - Tier-1 companion-body: exactly the guide tools (isDaemonGuideTool)
//   - automatic access for Tier-2 companion-work sessions (261127 Phase 2)
//   - persisted && effective opt-in for regular leads (grant after attach stays
//     denied until restart; live revocation denies immediately)
func (s *Server) daemonControlCallRefusal(name string) string {
	if s.connectionDescriptor().leadRender {
		if s.dashboardControlEffective || (s.dashboardGuideEffective && isDaemonGuideTool(name)) {
			return ""
		}
		return fmt.Sprintf("%s: dashboard control is not enabled for this session", name)
	}
	if s.conversation == "" {
		return fmt.Sprintf("%s: dashboard control requires an opted-in dashboard-hosted top-level lead session", name)
	}
	if s.recordReader == nil {
		return fmt.Sprintf("%s: dashboard control record authority is unavailable", name)
	}
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	if !ok {
		return fmt.Sprintf("%s: hosted lead session record not found", name)
	}
	if !rec.Lead || rec.Parent != nil || rec.ClosedAt != "" {
		return fmt.Sprintf("%s: dashboard control is restricted to open top-level lead sessions (workers and companion-body are blocked)", name)
	}
	if isCompanionBodyRecord(rec) {
		if isDaemonGuideTool(name) {
			return ""
		}
		return fmt.Sprintf("%s: companion-body may use only the guide tools (%s); hand other dashboard control to companion.delegate_work (workers and companion-body are blocked from it)", name, daemonGuideToolList)
	}
	if isCompanionWorkRecord(rec) {
		return ""
	}
	if !s.dashboardControlEffective {
		return fmt.Sprintf("%s: dashboard control was not enabled when this session started (enable it in session settings and restart the session)", name)
	}
	if !rec.DashboardControlAccess {
		return fmt.Sprintf("%s: dashboard control access has been revoked for this session", name)
	}
	return ""
}

func daemonControlLeadOnlyDenial(name string) string {
	return fmt.Sprintf("%s is restricted to opted-in top-level hosted lead sessions; worker subagents and spawned forks are blocked", name)
}

func (s *Server) handleDaemonTool(ctx context.Context, id json.RawMessage, name string, args map[string]any, companionWork bool) response {
	if s.conversation == "" {
		return toolErrorTextResponse(id, fmt.Sprintf("%s: dashboard control requires an opted-in dashboard-hosted top-level lead session", name))
	}
	if refusal := s.daemonControlCallRefusal(name); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	if s.daemonControl == nil {
		return toolTextResponse(id, "", errors.New(name+": dashboard control host is not available in this session"))
	}
	switch name {
	case daemonCurlTool:
		return s.handleDaemonCurl(ctx, id, args, companionWork)
	case daemonTabsTool:
		return s.handleDaemonTabs(id)
	case daemonDOMTool:
		return s.handleDaemonDOM(ctx, id, args)
	case daemonUITool:
		return s.handleDaemonUI(ctx, id, args, companionWork)
	case daemonScreenshotTool:
		return s.handleDaemonScreenshot(ctx, id, args)
	case daemonRequestPermissionTool:
		return s.handleDaemonRequestPermission(ctx, id, args, companionWork)
	case daemonHighlightTool:
		return s.handleDaemonHighlight(ctx, id, args)
	case daemonMonitorTool:
		return s.handleDaemonMonitor(ctx, id, args)
	default:
		return errorResponse(id, -32602, fmt.Sprintf("unknown tool: %s", name))
	}
}

func (s *Server) handleDaemonScreenshot(ctx context.Context, id json.RawMessage, args map[string]any) response {
	tabID, err := daemonOptionalStringArg(daemonScreenshotTool, "tab_id", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	resp, err := s.daemonControl.DaemonScreenshot(ctx, wsdashboard.DaemonScreenshotRequest{
		TabID:     tabID,
		SessionID: s.conversation,
	})
	if err != nil {
		return daemonControlErrorResponse(id, err)
	}
	return toolJSONResponse(id, resp, nil)
}

func (s *Server) handleDaemonTabs(id json.RawMessage) response {
	tabs := s.daemonControl.DaemonTabs()
	if tabs == nil {
		tabs = []wsdashboard.DaemonTabInfo{}
	}
	return toolJSONResponse(id, map[string]any{"tabs": tabs}, nil)
}

func (s *Server) handleDaemonDOM(ctx context.Context, id json.RawMessage, args map[string]any) response {
	req := wsdashboard.DaemonDOMRequest{}
	if v, err := daemonOptionalStringArg(daemonDOMTool, "tab_id", args); err != nil {
		return toolTextResponse(id, "", err)
	} else {
		req.TabID = v
	}
	if v, err := daemonOptionalStringArg(daemonDOMTool, "scope", args); err != nil {
		return toolTextResponse(id, "", err)
	} else {
		req.Scope = v
	}
	if raw, present := args["interactive_only"]; present && raw != nil {
		b, ok := raw.(bool)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("%s: interactive_only must be a boolean", daemonDOMTool))
		}
		req.InteractiveOnly = b
	}
	if raw, present := args["max_nodes"]; present && raw != nil {
		n, ok := positiveIntArg(raw)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("%s: max_nodes must be a positive integer", daemonDOMTool))
		}
		req.MaxNodes = n
	}
	snap, err := s.daemonControl.DaemonDOM(ctx, req)
	if err != nil {
		return daemonControlErrorResponse(id, err)
	}
	return toolJSONResponse(id, snap, nil)
}

func (s *Server) handleDaemonUI(ctx context.Context, id json.RawMessage, args map[string]any, companionWork bool) response {
	action, err := stringArg(daemonUITool, "action", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	req := wsdashboard.DaemonUIRequest{
		SessionID:      s.conversation,
		Action:         action,
		CompanionPause: companionWork,
	}
	for _, field := range []struct {
		key string
		dst *string
	}{
		{"tab_id", &req.TabID},
		{"path", &req.Path},
		{"reply_id", &req.ReplyID},
		{"entry_id", &req.EntryID},
		{"scope", &req.Scope},
		{"section", &req.Section},
		{"target", &req.Target},
		{"worktree", &req.Worktree},
		{"session", &req.Session},
		{"panel", &req.Panel},
		{"ref", &req.Ref},
		{"value", &req.Value},
	} {
		v, err := daemonOptionalStringArg(daemonUITool, field.key, args)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		*field.dst = v
	}
	if raw, present := args["generation"]; present && raw != nil {
		n, ok := positiveIntArg(raw)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("%s: generation must be a positive integer", daemonUITool))
		}
		req.Generation = uint64(n)
	}
	resp, err := s.daemonControl.DaemonUI(ctx, req)
	if err != nil {
		return daemonControlErrorResponse(id, err)
	}
	return toolJSONResponse(id, resp, nil)
}

func daemonControlErrorResponse(id json.RawMessage, err error) response {
	if dce, ok := wsdashboard.IsDaemonControlError(err); ok {
		raw, _ := json.Marshal(dce)
		return toolErrorTextResponse(id, string(raw))
	}
	return toolTextResponse(id, "", err)
}

func daemonOptionalStringArg(toolName, key string, args map[string]any) (string, error) {
	raw, present := args[key]
	if !present || raw == nil {
		return "", nil
	}
	v, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s: %s must be a string", toolName, key)
	}
	return v, nil
}

func positiveIntArg(raw any) (int, bool) {
	switch v := raw.(type) {
	case float64:
		if v >= 1 && v == float64(int(v)) {
			return int(v), true
		}
	case int:
		if v >= 1 {
			return v, true
		}
	case int64:
		if v >= 1 {
			return int(v), true
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n >= 1 {
			return int(n), true
		}
	}
	return 0, false
}

func (s *Server) handleDaemonCurl(ctx context.Context, id json.RawMessage, args map[string]any, companionWork bool) response {
	method, err := stringArg(daemonCurlTool, "method", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	pathStr, err := stringArg(daemonCurlTool, "path", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	var body string
	if raw, present := args["body"]; present && raw != nil {
		v, ok := raw.(string)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("%s: body must be a string", daemonCurlTool))
		}
		body = v
	}
	var tabID string
	if raw, present := args["tab_id"]; present && raw != nil {
		v, ok := raw.(string)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("%s: tab_id must be a string", daemonCurlTool))
		}
		tabID = v
	}
	query, err := stringMapArg(daemonCurlTool, "query", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	headers, err := stringMapArg(daemonCurlTool, "headers", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}

	resp, err := s.daemonControl.DaemonCurl(ctx, wsdashboard.DaemonCurlRequest{
		SessionID:      s.conversation,
		Method:         method,
		Path:           pathStr,
		Query:          query,
		Body:           body,
		Headers:        headers,
		TabID:          tabID,
		CompanionPause: companionWork,
	})
	if err != nil {
		if dce, ok := wsdashboard.IsDaemonControlError(err); ok {
			raw, _ := json.Marshal(dce)
			return toolErrorTextResponse(id, string(raw))
		}
		return toolTextResponse(id, "", err)
	}
	return toolJSONResponse(id, resp, nil)
}

func (s *Server) handleDaemonRequestPermission(ctx context.Context, id json.RawMessage, args map[string]any, companionWork bool) response {
	rawScopes, hasScopes := args["scopes"]
	if !hasScopes || rawScopes == nil {
		return daemonControlErrorResponse(id, &wsdashboard.DaemonControlError{
			Code:    "invalid_request",
			Message: "scopes must be a non-empty array of scope strings",
		})
	}
	var scopes []string
	switch v := rawScopes.(type) {
	case []string:
		scopes = append(scopes, v...)
	case []any:
		scopes = make([]string, 0, len(v))
		for _, item := range v {
			str, ok := item.(string)
			if !ok {
				return daemonControlErrorResponse(id, &wsdashboard.DaemonControlError{
					Code:    "invalid_request",
					Message: "scopes must contain only strings",
				})
			}
			scopes = append(scopes, str)
		}
	default:
		return daemonControlErrorResponse(id, &wsdashboard.DaemonControlError{
			Code:    "invalid_request",
			Message: "scopes must be an array of scope strings",
		})
	}
	if len(scopes) == 0 {
		return daemonControlErrorResponse(id, &wsdashboard.DaemonControlError{
			Code:    "invalid_request",
			Message: "scopes must contain at least one scope",
		})
	}

	rawDuration, hasDuration := args["duration_minutes"]
	durationMinutes, ok := parseBoundedIntArg(rawDuration, 1, 30)
	if !hasDuration || !ok {
		return daemonControlErrorResponse(id, &wsdashboard.DaemonControlError{
			Code:    "invalid_request",
			Message: "duration_minutes must be an integer between 1 and 30",
		})
	}

	rawReason, hasReason := args["reason"]
	reason, ok := rawReason.(string)
	if !hasReason || !ok || strings.TrimSpace(reason) == "" {
		return daemonControlErrorResponse(id, &wsdashboard.DaemonControlError{
			Code:    "invalid_request",
			Message: "reason must be a non-empty string",
		})
	}

	resp, err := s.daemonControl.DaemonRequestPermission(ctx, wsdashboard.DaemonPermissionRequest{
		SessionID:       s.conversation,
		Scopes:          scopes,
		DurationMinutes: durationMinutes,
		Reason:          strings.TrimSpace(reason),
		AllowMCP:        companionWork,
		CompanionPause:  companionWork,
	})
	if err != nil {
		return daemonControlErrorResponse(id, err)
	}
	return toolJSONResponse(id, resp, nil)
}

func parseBoundedIntArg(raw any, minVal, maxVal int) (int, bool) {
	switch v := raw.(type) {
	case float64:
		if v >= float64(minVal) && v <= float64(maxVal) && v == float64(int(v)) {
			return int(v), true
		}
	case int:
		if v >= minVal && v <= maxVal {
			return v, true
		}
	case int64:
		if v >= int64(minVal) && v <= int64(maxVal) {
			return int(v), true
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n >= int64(minVal) && n <= int64(maxVal) {
			return int(n), true
		}
	}
	return 0, false
}

func stringMapArg(toolName, key string, args map[string]any) (map[string]string, error) {
	raw, present := args[key]
	if !present || raw == nil {
		return nil, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: %s must be an object of strings", toolName, key)
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s: %s.%s must be a string", toolName, key, k)
		}
		out[k] = str
	}
	return out, nil
}
