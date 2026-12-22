// workflow_manual_mode.go selects the manual variant for the connection's
// captured workflow mode and resolves paired ws:mode blocks in its text.
package mcp

import (
	"fmt"
	"io/fs"
	"strings"

	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// vanillaManualVariant is the ModeSpec.ManualVariant that selects the
// alternate lead-manual parts; it is the only manual selector.
const vanillaManualVariant = "vanilla"

// vanillaManual reports whether this connection renders the vanilla manual
// variant (see Server.workflowMode in workflow_mode.go).
func (s *Server) vanillaManual() bool {
	return s.workflowMode().ManualVariant == vanillaManualVariant
}

// vanillaManualParts is the ordered alternate include list for the lead
// workflow manual in vanilla mode. Shared parts (user-preferences,
// explanations, spawning-helpers, tier-table, alerts-and-peers, and the
// native spawn binding last) keep their shipped text; vanilla-only parts
// replace the wsflow-only sections, and vanilla-delegation is included
// only when workflow.prefer_subagent resolves on.
func vanillaManualParts(preferSubagent bool) []string {
	parts := []string{
		"vanilla-intro",
		"user-preferences",
		"vanilla-discussion",
		"explanations",
		"spawning-helpers",
	}
	if preferSubagent {
		parts = append(parts, "vanilla-delegation")
	}
	return append(parts,
		"vanilla-helpers",
		"tier-table",
		"notes-and-agenda",
		"vanilla-notes",
		"alerts-and-peers",
		"native-spawn-binding",
	)
}

// adaptVanillaManualPart narrows shared parts to vanilla wording before
// the loader joins them. It replaces only the named SW phrases, so edits
// to a shared part still appear in both manuals.
func adaptVanillaManualPart(part, body string) (string, error) {
	switch part {
	case "notes-and-agenda":
		// Keep the heading and the agenda bullet; vanilla-notes carries
		// the notes bullet in its mode-appropriate wording.
		if i := strings.Index(body, "\n- **Notes"); i >= 0 {
			body = body[:i]
		}
	case "spawning-helpers":
		body = strings.NewReplacer(
			"keep code on implementation playbooks", "route code changes through the task's implementation playbook",
			"`worktree` for acquired checkouts", "`worktree` for the selected checkout",
			"acquired `root_override` plus `worktree`", "selected `root_override` plus `worktree`",
		).Replace(body)
	case "alerts-and-peers":
		body = strings.ReplaceAll(body, "(in your worktree)", "(in your workspace)")
	}
	return body, nil
}

// loadVanillaManualPart loads one conditional vanilla manual part and
// substitutes the runtime namespace, as executeGuide does for its part.
func (s *Server) loadVanillaManualPart(rsrcRoot fs.FS, part string) (string, error) {
	text, err := wsrsrc.LoadPartFS(rsrcRoot, workflowManualPlaybookName, part)
	if err != nil {
		return "", fmt.Errorf("read %s/%s: %w", workflowManualPlaybookName, part, err)
	}
	return substitutePlaybookVars(text, nil, map[string]string{"McpNamespace": s.runtimeNamespace()})
}

const (
	modeBlockEnd = "<!-- /ws:mode -->"
	modeBlockPre = "<!-- ws:mode="
	modeBlockSuf = " -->"
)

// selectModeBlocks resolves paired <!-- ws:mode=<variant> --> /
// <!-- /ws:mode --> marker lines for variant. Content is kept only when
// every enclosing block names variant; nested blocks nest as a stack.
// Marker lines are removed. A stray end, an end that closes a block of
// another variant is impossible (the end marker is unlabelled, so it
// closes the innermost block), and an unterminated block is an error.
func selectModeBlocks(body, variant string) (string, error) {
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	var stack []string
	matches := func() bool {
		for _, v := range stack {
			if v != variant {
				return false
			}
		}
		return true
	}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(trimmed, modeBlockPre); ok {
			name, ok = strings.CutSuffix(name, modeBlockSuf)
			if !ok || name == "" || strings.ContainsAny(name, " \t") {
				return "", fmt.Errorf("malformed ws:mode start marker at line %d", i+1)
			}
			stack = append(stack, name)
			continue
		}
		if trimmed == modeBlockEnd {
			if len(stack) == 0 {
				return "", fmt.Errorf("ws:mode end marker without start at line %d", i+1)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		if matches() {
			out = append(out, line)
		}
	}
	if len(stack) > 0 {
		return "", fmt.Errorf("unterminated ws:mode block for %q", stack[len(stack)-1])
	}
	return strings.Join(out, "\n"), nil
}
