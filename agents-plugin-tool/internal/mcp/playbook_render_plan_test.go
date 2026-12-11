package mcp

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// Rendering delegate-implementer from a top-level lead reserves the
// delegation's write-once plan; these tests drive the real playbook.render
// entry against the shipped rsrc tree in both product modes.

func setupPlanRenderServer(t *testing.T, namespace string) (*Server, string, string) {
	t.Helper()
	useLeadProfile(t)
	t.Setenv(envNamespace, namespace)
	if namespace == "wsflow" {
		t.Setenv(envNoAgent, "1")
	}
	t.Setenv("WS_RSRC_ROOT", filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	root := initGitRepo(t)
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	return s, root, key
}

func plansDir(root string) string {
	return filepath.Join(root, "ai-docs", ".plans")
}

func assertNoPlans(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(plansDir(root)); !os.IsNotExist(err) {
		entries, _ := filepath.Glob(filepath.Join(plansDir(root), "*", "*"))
		t.Fatalf("render must leave no plan under %s, found %v (stat err %v)", plansDir(root), entries, err)
	}
}

// renderLines returns the non-empty response lines of a successful render.
func renderLines(t *testing.T, resp string) []string {
	t.Helper()
	if toolIsError(t, resp) {
		t.Fatalf("playbook.render returned error: %s", resp)
	}
	return strings.Split(strings.TrimSpace(toolText(t, resp)), "\n")
}

func TestPlaybookRenderDelegateImplementerReservesPlanForTopLevelLead(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			s, root, key := setupPlanRenderServer(t, namespace)
			lines := renderLines(t, callToolOnce(t, s, 2, "playbook.render", map[string]any{
				"name":        "delegate-implementer",
				"session_key": key,
				"context":     map[string]any{"plan_stem": "fix-widget"},
			}))
			// The prompt path stays the first line (callers read it there);
			// the plan path is the last line.
			if !strings.HasSuffix(lines[0], "-delegate-implementer.md") {
				t.Fatalf("render output shape = %q", lines)
			}
			planPath, ok := strings.CutPrefix(lines[len(lines)-1], "plan-path: ")
			if !ok {
				t.Fatalf("last line is not a plan-path line: %q", lines[len(lines)-1])
			}
			wantDir := plansDir(canonicalRootForTest(t, root))
			if !regexp.MustCompile(`^\d{4}-\d{2}/\d{2}-\d{4}-fix-widget\.md$`).MatchString(strings.TrimPrefix(filepath.ToSlash(planPath), filepath.ToSlash(wantDir)+"/")) {
				t.Fatalf("plan path %q is not a dated plan under %s", planPath, wantDir)
			}
			data, err := os.ReadFile(planPath)
			if err != nil {
				t.Fatalf("plan file not reserved: %v", err)
			}
			if len(data) != 0 {
				t.Fatalf("reserved plan must be empty for the lead to write, got %q", data)
			}
			prompt, err := os.ReadFile(lines[0])
			if err != nil {
				t.Fatalf("read rendered prompt: %v", err)
			}
			if !strings.HasSuffix(string(prompt), "\n\nplan-path: "+planPath+"\n") {
				t.Fatalf("rendered floor must end with the plan-path line:\n%s", prompt)
			}
		})
	}
}

func TestPlaybookRenderDelegateImplementerPlanStemFallsBackToDelegate(t *testing.T) {
	for _, stem := range []any{nil, "   "} {
		s, _, key := setupPlanRenderServer(t, "ws")
		args := map[string]any{"name": "delegate-implementer", "session_key": key}
		if stem != nil {
			args["context"] = map[string]any{"plan_stem": stem}
		}
		lines := renderLines(t, callToolOnce(t, s, 2, "playbook.render", args))
		if !strings.HasPrefix(lines[len(lines)-1], "plan-path: ") || !regexp.MustCompile(`-delegate-[0-9a-f]{6}\.md$`).MatchString(lines[len(lines)-1]) {
			t.Fatalf("stem %v: render output = %q, want a plan named after the default stem", stem, lines)
		}
	}
}

func TestPlaybookRenderExplicitPlanStemVerbatim(t *testing.T) {
	_, stem := renderPlanStem(delegateImplementerPlaybookName, map[string]string{planStemContextKey: "  fix-widget  "}, true)
	if stem != "  fix-widget  " {
		t.Fatalf("explicit stem changed: %q", stem)
	}
}

func TestPlaybookRenderDefaultPlansAcrossWorktrees(t *testing.T) {
	s, _, key := setupPlanRenderServer(t, "ws")
	original := randomPlanSuffix
	t.Cleanup(func() { randomPlanSuffix = original })
	suffixes := []string{"aabbcc", "ddeeff"}
	randomPlanSuffix = func() string { value := suffixes[0]; suffixes = suffixes[1:]; return value }
	var previous string
	for i := 0; i < 2; i++ {
		root := initGitRepo(t)
		lines := renderLines(t, callToolOnce(t, s, i+2, "playbook.render", map[string]any{
			"name": "delegate-implementer", "session_key": key, "root_override": root,
		}))
		plan := strings.TrimPrefix(lines[len(lines)-1], planPathLinePrefix)
		relative, err := filepath.Rel(canonicalRootForTest(t, root), plan)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`-delegate-[0-9a-f]{6}\.md$`).MatchString(relative) || relative == previous {
			t.Fatalf("default plan collision or invalid name: %q, previous %q", relative, previous)
		}
		previous = relative
	}
}

func TestPlaybookRenderDelegateImplementerPlanFollowsRootOverride(t *testing.T) {
	s, root, key := setupPlanRenderServer(t, "ws")
	delegateRoot := initGitRepo(t)
	lines := renderLines(t, callToolOnce(t, s, 2, "playbook.render", map[string]any{
		"name":          "delegate-implementer",
		"session_key":   key,
		"root_override": delegateRoot,
		"context":       map[string]any{"plan_stem": "elsewhere"},
	}))
	if !strings.HasPrefix(lines[len(lines)-1], "plan-path: "+plansDir(canonicalRootForTest(t, delegateRoot))) {
		t.Fatalf("plan must be reserved under the override root, got %q", lines)
	}
	assertNoPlans(t, root)
}

func TestPlaybookRenderDelegateImplementerWorkerKeyGetsNoPlan(t *testing.T) {
	s, root, leadKey := setupPlanRenderServer(t, "ws")
	// A worker key is a lead-scope child of the lead (what a worker playbook
	// render mints); its leaves are governed by the ticket, not a plan.
	workerKey, err := s.sessions.mint(canonicalRootForTest(t, root), roleLead, leadKey)
	if err != nil {
		t.Fatalf("mint worker key: %v", err)
	}
	lines := renderLines(t, callToolOnce(t, s, 2, "playbook.render", map[string]any{
		"name":        "delegate-implementer",
		"session_key": workerKey,
		"context":     map[string]any{"plan_stem": "leaf"},
	}))
	for _, line := range lines {
		if strings.HasPrefix(line, "plan-path:") {
			t.Fatalf("worker render must carry no plan-path line, got %q", lines)
		}
	}
	prompt, err := os.ReadFile(lines[0])
	if err != nil {
		t.Fatalf("read rendered prompt: %v", err)
	}
	if strings.Contains(string(prompt), "plan-path: ") {
		t.Fatalf("worker-rendered floor must carry no plan-path line:\n%s", prompt)
	}
	assertNoPlans(t, root)
}

func TestPlaybookRenderDelegateImplementerFailedRenderLeavesNoPlan(t *testing.T) {
	s, root, key := setupPlanRenderServer(t, "ws")
	resp := callToolOnce(t, s, 2, "playbook.render", map[string]any{
		"name":        "delegate-implementer",
		"session_key": key,
		"context":     map[string]any{"plan_stem": "doomed", "undeclared": "x"},
	})
	if !toolIsError(t, resp) {
		t.Fatalf("an undeclared context variable must fail the render, got %s", resp)
	}
	assertNoPlans(t, root)
}

func TestPlaybookRenderPlanStemIsNotConsumedForOtherPlaybooks(t *testing.T) {
	s, root, key := setupPlanRenderServer(t, "ws")
	resp := callToolOnce(t, s, 2, "playbook.render", map[string]any{
		"name":        "reviewer",
		"session_key": key,
		"context":     map[string]any{"plan_stem": "x"},
	})
	if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "plan_stem") {
		t.Fatalf("plan_stem is an undeclared variable for every other playbook, got %s", resp)
	}
	assertNoPlans(t, root)
}

// delegate-report is the report floor for a delegate that does not mutate the
// repository: a top-level lead renders it directly, it reserves no plan, and
// delegate-implementer carries the same report through its include.
func TestPlaybookRenderDelegateReportFloor(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			s, root, key := setupPlanRenderServer(t, namespace)
			lines := renderLines(t, callToolOnce(t, s, 2, "playbook.render", map[string]any{
				"name":        "delegate-report",
				"session_key": key,
			}))
			if len(lines) != 1 || !strings.HasSuffix(lines[0], "-delegate-report.md") {
				t.Fatalf("render output shape = %q", lines)
			}
			assertNoPlans(t, root)
			report, err := os.ReadFile(lines[0])
			if err != nil {
				t.Fatalf("read rendered report floor: %v", err)
			}

			implLines := renderLines(t, callToolOnce(t, s, 3, "playbook.render", map[string]any{
				"name":        "delegate-implementer",
				"session_key": key,
			}))
			impl, err := os.ReadFile(implLines[0])
			if err != nil {
				t.Fatalf("read rendered implementer floor: %v", err)
			}
			src, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc", "delegate-report.md"))
			if err != nil {
				t.Fatalf("read delegate-report source: %v", err)
			}
			_, body, ok := strings.Cut(string(src), "\n---\n")
			if !ok {
				t.Fatalf("delegate-report source has no frontmatter")
			}
			body = strings.TrimSpace(body)
			if !strings.Contains(string(report), body) || !strings.Contains(string(impl), body) {
				t.Fatalf("both floors must carry the delegate-report body")
			}

			for _, rendered := range [][]byte{report, impl} {
				for _, want := range []string{
					"Write all reports and outputs in English regardless of input language.",
					"translates `tell_user` and",
					"`ask` into `workflow.lang` (English when unset)",
				} {
					if !strings.Contains(string(rendered), want) {
						t.Fatalf("rendered delegate floor lacks language boundary %q", want)
					}
				}
				if strings.Contains(string(rendered), "relays to the user as is") {
					t.Fatal("English reports must allow translation before user delivery")
				}
			}

			// The release sublead can delegate its release work, reserves no
			// implementation plan, and retains the shared report floor.
			shipLines := renderLines(t, callToolOnce(t, s, 4, "playbook.render", map[string]any{
				"name":        "ship-handler",
				"session_key": key,
			}))
			if !strings.HasSuffix(shipLines[0], "-ship-handler.md") {
				t.Fatalf("ship-handler render output shape = %q", shipLines)
			}
			for _, line := range shipLines {
				if strings.HasPrefix(line, "plan-path:") {
					t.Fatalf("ship-handler must reserve no plan: %q", shipLines)
				}
			}
			ship, err := os.ReadFile(shipLines[0])
			if err != nil {
				t.Fatalf("read rendered ship-handler: %v", err)
			}
			if !strings.Contains(string(ship), body) {
				t.Fatalf("ship-handler must carry the delegate-report body")
			}
			if strings.Contains(string(ship), wsagent.PlaybookNoDelegatesMarker) {
				t.Fatal("ship-handler must permit its bounded release delegations")
			}
		})
	}
}

// The shipped leaf uses implement routing for daemon callers and keeps native
// bindings local. Both lead and worker renders advertise their chosen size.
func TestPlaybookRenderDelegateImplementerTierRecommendations(t *testing.T) {
	for _, caller := range []struct {
		name       string
		initialize string
		mapping    string
		prefix     string
	}{
		{"native", codexInitNative, "", ""},
		{"daemon", codexInitDaemon, "", ""},
		{"native ignores group", codexInitNative, `{"nodes":{"implement":{"*":"claude.*"}}}`, ""},
		{"daemon group", codexInitDaemon, `{"nodes":{"implement":{"*":"claude.*"}}}`, "claude."},
		{"daemon role", codexInitDaemon, `{"nodes":{"implement":{"*":"codex.*"},"delegate-implementer":{"*":"claude.*"}}}`, "claude."},
	} {
		t.Run(caller.name, func(t *testing.T) {
			f := daemonRenderFixture(t)
			if caller.mapping != "" {
				setRouting(t, f.s, caller.mapping)
			}
			workerKey, err := f.s.sessions.mint(canonicalRootForTest(t, f.root), roleLead, f.leadKey)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{f.leadKey, workerKey} {
				for _, size := range []string{"", "small", "medium", "large"} {
					extra := map[string]any{}
					wantSize := size
					if size == "" {
						wantSize = "medium"
					} else {
						extra["tier_override"] = size
					}
					lines := renderResponse(t, f.s, key, "delegate-implementer", caller.initialize, extra)
					if !strings.HasSuffix(lines[0], "-delegate-implementer.md") {
						t.Fatalf("first line must be the prompt path: %q", lines)
					}
					meta := metadata(lines)
					if !strings.Contains("\n"+meta+"\n", "\nrecommended-tier: "+caller.prefix+wantSize+"\n") ||
						!strings.Contains(meta, "recommended-model: ") || !strings.Contains(meta, "recommended-reasoning-effort: ") {
						t.Fatalf("size %q: missing tier/bindings in %q", size, lines)
					}
					hasPlan := strings.HasPrefix(lines[len(lines)-1], "plan-path: ")
					if hasPlan != (key == f.leadKey) {
						t.Fatalf("plan must be last and lead-only: %q", lines)
					}
				}
			}
		})
	}
}
