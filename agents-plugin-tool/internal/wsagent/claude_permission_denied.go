package wsagent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
)

// Claude Code 2.1.332 reports completed refusals separately from can_use_tool.
type claudePermissionDenial struct {
	ToolName           string          `json:"tool_name"`
	ToolUseID          string          `json:"tool_use_id"`
	ToolInput          json.RawMessage `json:"tool_input"`
	DecisionReasonType string          `json:"decision_reason_type"`
	DecisionReason     string          `json:"decision_reason"`
	Message            string          `json:"message"`
}

const claudeDenialEntries = 1024
const claudeDenialInputBytes = 16 * 1024

func denialPreview(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 512 {
		return string(r[:512]) + "…"
	}
	return string(r)
}

func (m *claudeMapper) cacheToolInputs(msg claudeMessage) {
	var blocks []claudeBlock
	if json.Unmarshal(msg.Content, &blocks) != nil {
		return
	}
	if m.toolInputs == nil {
		m.toolInputs = make(map[string]json.RawMessage)
	}
	for _, b := range blocks {
		if b.Type == "tool_use" && b.ID != "" && len(m.toolInputs) < claudeDenialEntries && len(b.Input) <= claudeDenialInputBytes {
			m.toolInputs[b.ID] = append(json.RawMessage(nil), b.Input...)
		}
	}
}

func denialCommand(raw json.RawMessage) string {
	var in struct {
		Cmd     string   `json:"cmd"`
		Command string   `json:"command"`
		Exe     string   `json:"exe"`
		Args    []string `json:"args"`
		ExecID  string   `json:"exec_id"`
		Data    string   `json:"data"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	switch {
	case in.Cmd != "":
		return denialPreview(in.Cmd)
	case in.Command != "":
		return denialPreview(in.Command)
	case in.Exe != "":
		return denialPreview(strings.Join(append([]string{in.Exe}, in.Args...), " "))
	case in.ExecID != "":
		s := "exec_id=" + denialPreview(in.ExecID)
		if in.Data != "" {
			s += fmt.Sprintf(" [stdin: %d bytes]", len(in.Data))
		}
		return denialPreview(s)
	}
	return ""
}

func (m *claudeMapper) permissionDenied(d claudePermissionDenial) []Event {
	input := d.ToolInput
	if len(input) == 0 || string(input) == "null" {
		input = m.toolInputs[d.ToolUseID]
	}
	notice := wslive.PermissionDenial{Tool: d.ToolName, ToolUseID: d.ToolUseID, Command: denialCommand(input), ReasonType: d.DecisionReasonType, Reason: d.DecisionReason, Message: d.Message}
	if m.deniedToolUses == nil {
		m.deniedToolUses = make(map[string]struct{})
	}
	if m.deniedTuples == nil {
		m.deniedTuples = make(map[string]struct{})
	}
	key := d.ToolUseID
	seen := m.deniedToolUses
	if key == "" {
		tuple, _ := json.Marshal(notice)
		key, seen = fmt.Sprintf("%x", sha256.Sum256(tuple)), m.deniedTuples
	}
	if _, ok := seen[key]; ok {
		return nil
	}
	// Bound identity retention as well as input bytes during unusually long turns.
	if len(seen) < claudeDenialEntries {
		seen[key] = struct{}{}
	}
	return []Event{{PermissionDenial: &notice}}
}
