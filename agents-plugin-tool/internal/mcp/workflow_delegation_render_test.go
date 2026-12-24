package mcp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// Shipped ws:delegation copy (agents-plugin-wsflow/rsrc run-section.md,
// delegate-section.md, lead-workflow-manual/spawning-helpers.md) as rendered.
// These pin the real prose rather than the synthetic marker fixture in
// workflow_prefer_subagent_test.go.
const (
	shippedRunOn       = "Execute one ticket per cycle: the worker implements and verifies while the lead edits no source."
	shippedRunOff      = "Execute one ticket per cycle. With `workflow.prefer_subagent` off, you may implement the ticket directly or delegate to a worker under the same approval and merge gates."
	shippedRunDirect   = "To implement directly, run steps 1 and 3 below for blocker and Route Facts checks and the base-branch lease."
	shippedRunReceipt  = "For code-bearing tickets, obtain an independent read-only reviewer receipt before closing, subject to the existing gate or an authorized override."
	shippedRunDelegOK  = "Delegation remains available, and steps 2, 4, 5, and `### Handle the report` apply only when delegating to a worker."
	shippedDelegateOn  = "Hand a bounded task to an executor and manage follow-ups.\n"
	shippedDelegateOff = "Hand a bounded task to an executor and manage follow-ups when delegating. With `workflow.prefer_subagent` off, you may also explore, edit files, and run commands, builds, and tests directly under `### Gate`."
	shippedHelpersOn   = "- Search directly for known targets. For independent scoped questions, use"
	shippedHelpersOff  = "- Direct lead work is permitted. You may explore, edit files, and run commands, builds, and tests directly in your own context."
	shippedHelpersOpt  = "- Delegation remains optional. When delegating, use **Bundled launch** `ops-runner[:<size>]`"
	shippedPostureKnob = "Delegation posture is controlled solely by `workflow.prefer_subagent`, and generic `### User preferences` entries never override it."
	shippedCloseGate   = "Code-bearing `done` closes require an independent same-daemon `read-only` receipt"
	shippedCloseNoMv   = "a refused close must never be bypassed with raw `git mv`"
	shippedLeanHint    = "for bounded investigation, diagnosis, drafting, and low-impact operational work to keep the lead's context lean."
)

// shippedDelegationOnlyLinePrefixes are the only non-blank rendered lines
// allowed to differ between an on and an off render of the same wsflow
// surface: the ws:delegation blocks and the on-only invocation hint.
func shippedDelegationOnlyLinePrefixes(skillDelegate string) (onOnly, offOnly []string) {
	onOnly = []string{
		shippedRunOn,
		strings.TrimSuffix(shippedDelegateOn, "\n"),
		"- Use **Bundled launch** `ops-runner[:<size>]`",
		shippedHelpersOn,
		"- Explore via bundled `explore[:<size>]` (`read-only`)",
		"Use `" + skillDelegate + "` " + shippedLeanHint,
	}
	offOnly = []string{
		shippedRunOff,
		shippedRunDirect,
		shippedDelegateOff,
		shippedHelpersOff,
		shippedHelpersOpt,
		"- When delegating an independent scoped question, use",
	}
	return onOnly, offOnly
}

// assertShippedDelegationDiffOnly proves an on and an off render of the same
// wsflow surface differ only in the shipped delegation copy: every non-blank
// line present on one side only must start with an allowed prefix for that
// side, and both sides keep the same heading sequence.
func assertShippedDelegationDiffOnly(t *testing.T, label, on, off, skillDelegate string) {
	t.Helper()
	onOnly, offOnly := shippedDelegationOnlyLinePrefixes(skillDelegate)
	lineSet := func(body string) map[string]bool {
		set := map[string]bool{}
		for _, line := range strings.Split(body, "\n") {
			if strings.TrimSpace(line) != "" {
				set[line] = true
			}
		}
		return set
	}
	onLines, offLines := lineSet(on), lineSet(off)
	check := func(side string, lines, other map[string]bool, allowed []string) {
		for line := range lines {
			if other[line] {
				continue
			}
			ok := false
			for _, prefix := range allowed {
				if strings.HasPrefix(line, prefix) {
					ok = true
					break
				}
			}
			if !ok {
				t.Errorf("%s: %s-only line is not shipped delegation copy: %q", label, side, line)
			}
		}
	}
	check("on", onLines, offLines, onOnly)
	check("off", offLines, onLines, offOnly)
	headings := func(body string) []string {
		var out []string
		for _, line := range strings.Split(body, "\n") {
			if strings.HasPrefix(line, "#") {
				out = append(out, line)
			}
		}
		return out
	}
	if a, b := strings.Join(headings(on), "\n"), strings.Join(headings(off), "\n"); a != b {
		t.Errorf("%s: heading sequence differs between on and off:\n--- on\n%s\n--- off\n%s", label, a, b)
	}
}

// assertShippedRunCopy checks the rendered `## Run` section for posture on.
func assertShippedRunCopy(t *testing.T, label, body, ns string, on bool) {
	t.Helper()
	vanillaManualRequire(t, label, body,
		"### Select", "### Spawn", "### Handle the report",
		"**Bundled launch** `ticket-selector`",
		"1. `"+ns+"/tickets.query(ticket_stem",
		"`"+ns+"/git.merge`",
	)
	offCopy := []string{shippedRunOff, shippedRunDirect, shippedRunReceipt, shippedRunDelegOK,
		"`" + ns + "/tickets.close` (`done`)", "`" + ns + "/git.commit`"}
	if on {
		vanillaManualRequire(t, label, body, shippedRunOn)
		vanillaManualForbid(t, label, body, shippedRunOff, shippedRunDirect, shippedRunReceipt, shippedRunDelegOK)
	} else {
		vanillaManualRequire(t, label, body, offCopy...)
		vanillaManualForbid(t, label, body, shippedRunOn, "edits no source")
		// The direct flow sits at the top of ### Spawn, before step 1.
		spawn, direct, step1 := strings.Index(body, "### Spawn"), strings.Index(body, shippedRunDirect), strings.Index(body, "1. `"+ns+"/tickets.query(")
		if spawn < 0 || direct < spawn || step1 < direct {
			t.Fatalf("%s: direct-flow paragraph must sit between ### Spawn and step 1 (spawn=%d direct=%d step1=%d)", label, spawn, direct, step1)
		}
	}
}

// assertShippedDelegateCopy checks the rendered `## Delegate` section.
func assertShippedDelegateCopy(t *testing.T, label, body string, on bool) {
	t.Helper()
	vanillaManualRequire(t, label, body,
		"### Gate", "### Assignment", "### Continuity and return",
		"Use Ticket then Run when decisions stay open",
		"**Bundled launch** `delegate-implementer",
	)
	if on {
		vanillaManualRequire(t, label, body, shippedDelegateOn)
		vanillaManualForbid(t, label, body, shippedDelegateOff)
	} else {
		vanillaManualRequire(t, label, body, shippedDelegateOff)
		vanillaManualForbid(t, label, body, shippedDelegateOn)
	}
}

// assertShippedManualCopy checks the wsflow lead workflow manual: the
// spawning-helpers variant, the embedded Run and Delegate copy, and the
// posture-independent close gate.
func assertShippedManualCopy(t *testing.T, label, body, ns string, on bool) {
	t.Helper()
	vanillaManualRequire(t, label, body, shippedPostureKnob, shippedCloseGate, shippedCloseNoMv, "## Review (", "## Ticket (")
	if on {
		vanillaManualRequire(t, label, body, shippedHelpersOn)
		vanillaManualForbid(t, label, body, shippedHelpersOff, shippedHelpersOpt)
	} else {
		vanillaManualRequire(t, label, body, shippedHelpersOff, shippedHelpersOpt)
		vanillaManualForbid(t, label, body, shippedHelpersOn, shippedLeanHint)
	}
	assertShippedRunCopy(t, label, body, ns, on)
	assertShippedDelegateCopy(t, label, body, on)
}

func assertNoDelegationResidue(t *testing.T, label, body string) {
	t.Helper()
	vanillaManualForbid(t, label, body, "ws:delegation", "<!-- /ws:", "{{")
}

// shippedDelegationEnv serves the shipped wsflow resources through the dev
// checkout (process state, so callers cannot run in parallel) with an
// isolated environment and no ambient hosted or worker identity.
func shippedDelegationEnv(t *testing.T) []string {
	t.Helper()
	useResourceFixture(t, filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	return parallelTestEnv(t,
		"WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"),
		"WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"),
		"WS_SKILLS_ROOT="+filepath.Join(t.TempDir(), "missing-skills"),
		"WS_AGENT_SESSION_KEY=",
		envHostedSession+"=",
		envHostedSessionKey+"=",
	)
}

// TestWorkflowDelegationShippedCopyKeyedAndKeyless renders the shipped lead
// workflow manual, lead-run, and lead-delegate through standalone
// playbook.read for a keyed lead, a second lead, and a keyless caller. Each
// render carries exactly its resolved posture's shipped copy, keeps every
// Run/Delegate heading, step, and the independent read-only close gate in
// both postures, leaks no marker, and an on/off pair of the same surface
// differs only in the shipped delegation lines.
func TestWorkflowDelegationShippedCopyKeyedAndKeyless(t *testing.T) {
	useLeadProfile(t)
	env := shippedDelegationEnv(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	s.observeHarness("test", "codex")
	key, _ := parseLoginResponse(t, callLogin(t, s, 940001, root, nil))
	other, _ := parseLoginResponse(t, callLogin(t, s, 940002, root, nil))
	ns := s.runtimeNamespace()
	skillDelegate := s.skillRef("lead-delegate")
	id := 940010
	tune := func(args map[string]any) {
		t.Helper()
		id++
		args["key"] = wsconfig.ItemWorkflowPreferSubagent
		args["session_key"] = key
		if resp := callToolOnce(t, s, id, "config.tune", args); isToolError(resp) {
			t.Fatalf("config.tune(%v): %s", args, resp)
		}
	}
	read := func(sessionKey, name string) string {
		t.Helper()
		id++
		args := map[string]any{"name": name}
		if sessionKey != "" {
			args["session_key"] = sessionKey
		}
		resp := callToolOnce(t, s, id, "playbook.read", args)
		if isToolError(resp) {
			t.Fatalf("playbook.read(%v): %s", args, resp)
		}
		return toolText(t, resp)
	}
	type surfaces struct{ manual, run, delegate string }
	renderAll := func(label, sessionKey string, on bool) surfaces {
		t.Helper()
		got := surfaces{
			manual:   read(sessionKey, workflowManualPlaybookName),
			run:      read(sessionKey, "lead-run"),
			delegate: read(sessionKey, "lead-delegate"),
		}
		assertShippedManualCopy(t, label+" manual", got.manual, ns, on)
		if strings.Contains(got.manual, "Use `"+skillDelegate+"` "+shippedLeanHint) != on {
			t.Fatalf("%s manual: invocation hint presence must equal on=%v", label, on)
		}
		assertShippedRunCopy(t, label+" lead-run", got.run, ns, on)
		assertShippedDelegateCopy(t, label+" lead-delegate", got.delegate, on)
		for name, body := range map[string]string{"manual": got.manual, "lead-run": got.run, "lead-delegate": got.delegate} {
			assertNoDelegationResidue(t, label+" "+name, body)
		}
		return got
	}

	builtinKeyed := renderAll("builtin keyed", key, true)
	builtinKeyless := renderAll("builtin keyless", "", true)

	tune(map[string]any{"value": "off", "scope": "session"})
	sessionOff := renderAll("session off keyed", key, false)
	renderAll("session off other lead", other, true)
	renderAll("session off keyless", "", true)
	assertShippedDelegationDiffOnly(t, "keyed manual", builtinKeyed.manual, sessionOff.manual, skillDelegate)
	assertShippedDelegationDiffOnly(t, "keyed lead-run", builtinKeyed.run, sessionOff.run, skillDelegate)
	assertShippedDelegationDiffOnly(t, "keyed lead-delegate", builtinKeyed.delegate, sessionOff.delegate, skillDelegate)

	tune(map[string]any{"reset": true, "scope": "session"})
	tune(map[string]any{"value": "off"})
	globalOffKeyless := renderAll("global off keyless", "", false)
	renderAll("global off keyed", key, false)
	assertShippedDelegationDiffOnly(t, "keyless manual", builtinKeyless.manual, globalOffKeyless.manual, skillDelegate)
	assertShippedDelegationDiffOnly(t, "keyless lead-run", builtinKeyless.run, globalOffKeyless.run, skillDelegate)
	assertShippedDelegationDiffOnly(t, "keyless lead-delegate", builtinKeyless.delegate, globalOffKeyless.delegate, skillDelegate)
}

// TestWorkflowDelegationShippedCopyHostedAndVanillaManual renders the hosted
// launch manual (RenderLeadManualParts) over the shipped resources for the
// wsflow and vanilla variants, keyed by the hosted lead's session override.
// wsflow carries the hosted-only bundled explore bullet and invocation hint
// only when on; vanilla selects the shared spawning-helpers variant, keeps
// vanilla-delegation on-only, and never leaks SW-only text in either posture.
func TestWorkflowDelegationShippedCopyHostedAndVanillaManual(t *testing.T) {
	useLeadProfile(t)
	env := shippedDelegationEnv(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)
	base := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(base.Close)
	key, _ := parseLoginResponse(t, callLogin(t, base, 941001, root, nil))
	tune := func(id int, value string) {
		t.Helper()
		if resp := callToolWithKey(t, base, id, key, "config.tune", map[string]any{
			"key": wsconfig.ItemWorkflowPreferSubagent, "value": value, "scope": "session",
		}); isToolError(resp) {
			t.Fatalf("config.tune session %s: %s", value, resp)
		}
	}
	render := func(label string, r HostedRender) string {
		t.Helper()
		parts, err := RenderLeadManualParts(env, root, r, key)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		return parts.Static
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	wsflow := HostedRender{Harness: "claude", PlaybookCommands: true}
	vanilla := HostedRender{Harness: "claude", PlaybookCommands: true, WorkflowMode: wsflowmode.ModeVanilla}
	ns := base.runtimeNamespace()
	const hostedExplore = "- Explore via bundled `explore[:<size>]` (`read-only`) in the target checkout."
	const hostedHint = "Use `/lead-delegate` " + shippedLeanHint
	const vanillaPreference = "With `workflow.prefer_subagent` on, delegate multi-file searches"

	tune(941002, "off")
	off := render("wsflow off", wsflow)
	assertShippedManualCopy(t, "hosted wsflow off", off, ns, false)
	assertNoDelegationResidue(t, "hosted wsflow off", off)
	vanillaManualForbid(t, "hosted wsflow off", off, hostedExplore, hostedHint)
	vanillaManualRequire(t, "hosted wsflow off", off, ns+"/agent.spawn_playbook(playbook:")
	vanOff, _ := vanillaManualSplitCatalog(render("vanilla off", vanilla))
	vanillaManualRequire(t, "hosted vanilla off", vanOff, shippedPostureKnob, shippedHelpersOff, "- Delegation remains optional. When delegating, use")
	vanillaManualForbid(t, "hosted vanilla off", vanOff, append([]string{
		"### Delegation preference", vanillaPreference, shippedHelpersOn, hostedExplore, shippedLeanHint,
		shippedRunOn, shippedRunOff, shippedDelegateOff,
	}, vanillaManualSWMarkers...)...)
	vanillaManualForbid(t, "hosted vanilla off", vanOff, vanillaManualResidueMarkers...)
	assertNoDelegationResidue(t, "hosted vanilla off", vanOff)

	tune(941003, "on")
	on := render("wsflow on", wsflow)
	assertShippedManualCopy(t, "hosted wsflow on", on, ns, true)
	assertNoDelegationResidue(t, "hosted wsflow on", on)
	vanillaManualRequire(t, "hosted wsflow on", on, hostedExplore, hostedHint)
	assertShippedDelegationDiffOnly(t, "hosted wsflow manual", on, off, "/lead-delegate")
	vanOn, _ := vanillaManualSplitCatalog(render("vanilla on", vanilla))
	vanillaManualRequire(t, "hosted vanilla on", vanOn, shippedPostureKnob, "### Delegation preference", vanillaPreference)
	vanillaManualForbid(t, "hosted vanilla on", vanOn, append([]string{
		shippedHelpersOff, shippedHelpersOpt, shippedLeanHint, shippedRunOn, shippedRunOff, shippedDelegateOff,
	}, vanillaManualSWMarkers...)...)
	vanillaManualForbid(t, "hosted vanilla on", vanOn, vanillaManualResidueMarkers...)
	assertNoDelegationResidue(t, "hosted vanilla on", vanOn)
}
