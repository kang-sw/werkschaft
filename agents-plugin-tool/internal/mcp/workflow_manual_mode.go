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
// the loader joins them. It is the LoadPartsFS transform for the alternate
// (vanilla) manual load only: it first resolves ws:mode blocks in the
// verified part body, before variable substitution, so caller-injected
// text is never re-parsed for mode markers. It then replaces only the
// named SW phrases, so edits to a shared part still appear in both manuals.
func adaptVanillaManualPart(part, body string) (string, error) {
	body, err := selectModeBlocks(body, vanillaManualVariant)
	if err != nil {
		return "", err
	}
	switch part {
	case "notes-and-agenda":
		// Keep the heading and the agenda bullet; vanilla-notes carries
		// the notes bullet in its mode-appropriate wording.
		if i := strings.Index(body, "\n- **Notes"); i >= 0 {
			body = body[:i]
		}
	case "spawning-helpers":
		// Drop SW-only guidance (implementation-playbook routing, acquired
		// checkouts, and the `worktree` spawn parameter) while keeping the
		// shared helper references and the hosted/native launch wording the
		// native-first and spawn-only rewrites patch.
		body = strings.NewReplacer(
			"; keep code on implementation playbooks.", ".",
			"(`read-only`) in the target checkout.", "(`read-only`).",
			"`worktree` for acquired checkouts, ", "",
			", and acquired `root_override` plus `worktree`", "",
			"\n  Select the checkout at render time.", "",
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

// selectModeBlocks keeps content whose enclosing ws:mode blocks all name
// variant (nested blocks stack; the unlabelled end marker closes the
// innermost block) and removes the marker lines. A stray end marker or
// an unterminated block is an error.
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
