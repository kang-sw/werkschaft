// workflow_manual_mode.go selects the manual variant for the connection's
// captured workflow mode and resolves paired ws:mode and ws:delegation
// blocks in its text.
package mcp

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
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
// explanations, spawning-helpers, tier-table, guide-lookups, alerts-and-peers,
// and the native spawn binding last) keep their shipped text; vanilla-only parts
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
		"guide-lookups",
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
// text is never re-parsed for mode markers. It then narrows named SW
// phrases or sections, so edits elsewhere in a shared part still appear in
// both manuals; guide-lookups is replaced whole to fit the vanilla size cap.
func adaptVanillaManualPart(part, body string) (string, error) {
	body, err := selectModeBlocks(body, vanillaManualVariant)
	if err != nil {
		return "", err
	}
	switch part {
	case "guide-lookups":
		// wsflow-guide:small owns the full GuideIndex, so vanilla carries only
		// the self-help trigger, the non-SW capability scope and the live
		// doc/config tools, without the GuideTopics stem list or worktrees.
		body = "### Guide lookups\n\n" +
			"Before claiming config/permission/UI/companion/workflow unsupported or improvising, " +
			"ask `wsflow-guide:small` (`read-only`; name harness, reuse `mailbox.send`); " +
			"`{{.McpNamespace}}/doc`, `{{.McpNamespace}}/config.list`, `{{.McpNamespace}}/config.get`.\n"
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

// markerBlockFamily names one family of paired line markers resolved in a
// verified template body: "<!-- <name>=<variant> -->" opens a block and the
// unlabelled "<!-- /<name> -->" closes the innermost open block. values, when
// non-empty, is the closed set of accepted variants; a start marker naming
// any other variant is malformed rather than silently dropped.
type markerBlockFamily struct {
	name   string
	values []string
}

var (
	// modeBlocks are the ws:mode blocks; any variant name is accepted.
	modeBlocks = markerBlockFamily{name: "ws:mode"}
	// delegationBlocks are the ws:delegation blocks selected by the resolved
	// workflow.prefer_subagent posture (see selectDelegationBlocks).
	delegationBlocks = markerBlockFamily{name: "ws:delegation", values: []string{preferSubagentEnabledValue, "off"}}
)

func (f markerBlockFamily) start() string { return "<!-- " + f.name + "=" }
func (f markerBlockFamily) end() string   { return "<!-- /" + f.name + " -->" }

// selectModeBlocks keeps content whose enclosing ws:mode blocks all name
// variant (nested blocks stack; the unlabelled end marker closes the
// innermost block) and removes the marker lines. A stray end marker or
// an unterminated block is an error.
func selectModeBlocks(body, variant string) (string, error) {
	return selectMarkerBlocks(body, modeBlocks, variant)
}

// selectMarkerBlocks is selectModeBlocks for any marker family. Lines of
// other families pass through untouched, and a body that holds none of
// family's markers is returned unchanged.
func selectMarkerBlocks(body string, family markerBlockFamily, variant string) (string, error) {
	pre, end := family.start(), family.end()
	const suf = " -->"
	if !strings.Contains(body, pre) && !strings.Contains(body, end) {
		return body, nil
	}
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
		if name, ok := strings.CutPrefix(trimmed, pre); ok {
			name, ok = strings.CutSuffix(name, suf)
			if !ok || name == "" || strings.ContainsAny(name, " \t") || (len(family.values) > 0 && !slices.Contains(family.values, name)) {
				return "", fmt.Errorf("malformed %s start marker at line %d", family.name, i+1)
			}
			stack = append(stack, name)
			continue
		}
		if trimmed == end {
			if len(stack) == 0 {
				return "", fmt.Errorf("%s end marker without start at line %d", family.name, i+1)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		if matches() {
			out = append(out, line)
		}
	}
	if len(stack) > 0 {
		return "", fmt.Errorf("unterminated %s block for %q", family.name, stack[len(stack)-1])
	}
	return strings.Join(out, "\n"), nil
}

// delegationPostureStems are the playbooks whose verified template bodies
// carry ws:delegation blocks: the lead workflow manual (wsflow and vanilla
// parts) and the lead-run and lead-delegate playbooks that share its
// run-section and delegate-section parts.
var delegationPostureStems = map[string]bool{
	workflowManualPlaybookName: true,
	"lead-run":                 true,
	"lead-delegate":            true,
}

// selectDelegationBlocks keeps the ws:delegation=on or =off blocks of a
// verified template body according to the render's posture. It reads the
// posture only when the body holds a delegation marker.
func selectDelegationBlocks(body string, posture *delegationPosture) (string, error) {
	family := delegationBlocks
	if !strings.Contains(body, family.start()) && !strings.Contains(body, family.end()) {
		return body, nil
	}
	on, err := posture.enabled()
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", wsconfig.ItemWorkflowPreferSubagent, err)
	}
	variant := "off"
	if on {
		variant = preferSubagentEnabledValue
	}
	return selectMarkerBlocks(body, family, variant)
}
