package wsagent

import (
	"encoding/json"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// codexConnectionPolicy: a Codex client names itself.
func codexConnectionPolicy() ConnectionPolicy { return ConnectionPolicy{NamedClient: true} }

// codexDashboardTraits: Codex's five-hour usage samples keep their own
// history, the daemon's replayed initialize presents its client name, and a
// remote viewer signs in by device code.
func codexDashboardTraits() wsdashboard.HarnessTraits {
	return wsdashboard.HarnessTraits{
		SeparateFiveHourHistory: true,
		ReplayClientName:        "codex",
		RemoteLoginMode:         wscred.SlotLoginModeDeviceAuth,
	}
}

// codexPermissionPolicy maps the common levels to Codex's sandbox names. A
// launch with no selection keeps the user's own Codex settings, whose
// reported mode derives the display level only while the process lives.
func codexPermissionPolicy() PermissionPolicy {
	return PermissionPolicy{
		CompanionMode: "workspace-write",
		NativeModes: map[PermissionLevel]string{
			PermissionReadOnly:     "read-only",
			PermissionWorkdirWrite: "workspace-write",
			PermissionFull:         "danger-full-access",
		},
		LegacyModes: map[string]PermissionLevel{
			"read-only":          PermissionReadOnly,
			"workspace-write":    PermissionWorkdirWrite,
			"danger-full-access": PermissionFull,
		},
		LiveModeProjection:        true,
		RigStudioMode:             "workspace-write",
		ParseRigStudioMCPApproval: parseCodexRigStudioMCPApproval,
	}
}

func parseCodexRigStudioMCPApproval(a ApprovalRequest) (string, json.RawMessage, bool) {
	if !strings.EqualFold(strings.TrimSpace(a.Tool), "mcpServer/elicitation/request") {
		return "", nil, false
	}
	var p struct {
		ServerName string `json:"serverName"`
		Message    string `json:"message"`
		Tool       string `json:"tool"`
		ToolName   string `json:"toolName"`
		Meta       struct {
			ApprovalKind string          `json:"codex_approval_kind"`
			ToolName     string          `json:"tool_name"`
			ToolParams   json.RawMessage `json:"tool_params"`
		} `json:"_meta"`
	}
	if json.Unmarshal(a.Input, &p) != nil || p.Meta.ApprovalKind != "mcp_tool_call" {
		return "", nil, true
	}
	if p.ServerName != ReservedMCPServer && p.ServerName != "wsflow" {
		return "", nil, true
	}
	name := strings.TrimSpace(p.ToolName)
	if name == "" {
		name = strings.TrimSpace(p.Tool)
	}
	if name == "" {
		name = strings.TrimSpace(p.Meta.ToolName)
	}
	if name == "" {
		if idx := strings.LastIndex(p.Message, `tool "`); idx >= 0 {
			rest := p.Message[idx+len(`tool "`):]
			if end := strings.IndexByte(rest, '"'); end > 0 {
				name = rest[:end]
			}
		}
	}
	return name, p.Meta.ToolParams, true
}

var _ auditSource = (*codexMapper)(nil)

func (*codexMapper) newAudit(sessionID string) (string, auditAdapter) {
	return BackendCodex, newCodexAudit(sessionID)
}
