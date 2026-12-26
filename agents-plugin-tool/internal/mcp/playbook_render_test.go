// playbook_render_test.go checks playbook rendering and resource errors.
package mcp

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// playbook.render — writes tmp file, returns path
// ---------------------------------------------------------------------------

func TestPlaybookRenderWritesTmpFile(t *testing.T) {
	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		"delegate-pb/delegate-pb.md": delegatePlaybookContent,
	})
	worktreeRoot := initGitRepo(t)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cacheHome)

	s := newTestServerWithHarness(t, "claude")

	path, _, err := renderPlaybook(s, os.DirFS(rsrcRoot), worktreeRoot, "delegate-pb", nil, wsconfig.Options{CacheHome: cacheHome}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybook: %v", err)
	}
	if path == "" {
		t.Fatal("renderPlaybook returned empty path")
	}

	// File must exist and contain the rendered content.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read rendered file: %v", err)
	}
	body := string(data)
	claudeTerm := terminologyForHarness("claude", RuntimeNamespace())
	if !strings.Contains(body, claudeTerm["ExploreAgent"]) {
		t.Errorf("file body %q: expected claude ExploreAgent %q", body, claudeTerm["ExploreAgent"])
	}
	if !strings.Contains(body, "Continuity tip") {
		t.Errorf("file body %q: expected delegation tip", body)
	}
}

func TestPlaybookPrintFreshReaderAuditScopeDefault(t *testing.T) {
	t.Parallel()

	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		"fresh-reader-audit/fresh-reader-audit.md": "---\nkind: render\nvariables:\n  - AuditScope\n---\nScope: {{.AuditScope}}\n",
	})
	for _, tc := range []struct {
		name    string
		context map[string]string
		want    string
	}{
		{name: "omitted", want: "none specified"},
		{name: "empty context", context: map[string]string{}, want: "none specified"},
		{name: "empty", context: map[string]string{"AuditScope": ""}, want: "none specified"},
		{name: "whitespace", context: map[string]string{"AuditScope": "   \t\n"}, want: "none specified"},
		{name: "non-empty", context: map[string]string{"AuditScope": "clarity of repair instructions"}, want: "clarity of repair instructions"},
		{name: "padded non-empty", context: map[string]string{"AuditScope": "  clarity \t"}, want: "  clarity \t"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original, present := tc.context["AuditScope"]
			s := newTestServerWithHarness(t, "claude")
			body, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "fresh-reader-audit",
				tc.context, isolatedPlaybookConfigOptions(t), "", nil)
			if err != nil {
				t.Fatalf("printPlaybook: %v", err)
			}
			if want := "Scope: " + tc.want; body != want {
				t.Errorf("rendered body = %q, want %q", body, want)
			}
			if got, ok := tc.context["AuditScope"]; got != original || ok != present {
				t.Errorf("caller context mutated: got %q, present %v; want %q, present %v", got, ok, original, present)
			}
		})
	}
}

// TestPlaybookPrintGoldenLeadWorkflowManualRendersExploreAgent renders the real
// lead-workflow-manual under both claude and codex harness contexts with an
// isolated (default) config and verifies the per-harness Explore agent term
// materializes with no {{. placeholder remaining. The manual names only the
// tier for Explore, so no per-harness model name is expected in the body.
func TestPlaybookPrintGoldenLeadWorkflowManualRendersExploreAgent(t *testing.T) {
	t.Parallel()

	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")

	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			s := newTestServerWithHarness(t, harness)
			body, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "lead-workflow-manual", nil, isolatedPlaybookConfigOptions(t), "", nil)
			if err != nil {
				t.Fatalf("printPlaybook: %v", err)
			}
			if want := terminologyForHarness(harness, RuntimeNamespace())["ExploreAgent"]; !strings.Contains(body, want) {
				t.Errorf("body missing substituted ExploreAgent %q", want)
			}
			if strings.Contains(body, "{{.") {
				t.Errorf("body %q: unsubstituted placeholder remains", body)
			}
		})
	}
}

func TestPlaybookPrintAgentlessManualKeepsNativeExploration(t *testing.T) {
	t.Setenv(envNoAgent, "1")
	t.Setenv(envNamespace, "wsflow")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	s := newTestServerWithHarness(t, "claude")
	body, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "lead-workflow-manual", nil, isolatedPlaybookConfigOptions(t), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, "agentless manual", body, "the Explore agent")
	assertLacks(t, "agentless manual", body, "/agent.spawn", "an external fixed tier in either spawn form", "ws:full-only")
}

func TestPlaybookPrintAgentlessManualKeepsUserCommandBoundary(t *testing.T) {
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	for _, tc := range []struct {
		name    string
		noAgent string
	}{
		{name: "agentless", noAgent: "1"},
		{name: "hosted", noAgent: "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envNoAgent, tc.noAgent)
			t.Setenv(envNamespace, "wsflow")
			s := newTestServerWithHarness(t, "claude")
			body, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "lead-workflow-manual", nil, isolatedPlaybookConfigOptions(t), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			assertContains(t, tc.name+" manual", body, "session.register_user_command", "unregister_user_command", "call_user.command")
			vanillaManualForbid(t, tc.name+" manual", body, vanillaManualResidueMarkers...)
		})
	}
}

// ---------------------------------------------------------------------------
// Loud failure paths
// ---------------------------------------------------------------------------

func TestPlaybookPrintMissingManifest(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, root, "pb/pb.md", "---\nkind: print\n---\nbody\n")
	// No manifest written.

	s := newTestServerWithHarness(t, "")
	_, _, err := printPlaybook(s, os.DirFS(root), "pb", nil, wsconfig.Options{}, "", nil)
	if err == nil {
		t.Fatal("expected error for missing manifest, got nil")
	}
	var missing wsrsrc.ErrManifestMissing
	if !asPlaybookError(err, &missing) {
		t.Errorf("expected ErrManifestMissing, got %T: %v", err, err)
	}
}

func TestPlaybookPrintSchemaMismatch(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, root, "pb/pb.md", "---\nkind: print\n---\nbody\n")
	writeTestFile(t, root, "manifest.json", `{"schema_version":999,"files":{"pb/pb.md":"deadbeef"}}`)

	s := newTestServerWithHarness(t, "")
	_, _, err := printPlaybook(s, os.DirFS(root), "pb", nil, wsconfig.Options{}, "", nil)
	if err == nil {
		t.Fatal("expected error for schema mismatch, got nil")
	}
	var mismatch wsrsrc.ErrSchemaMismatch
	if !asPlaybookError(err, &mismatch) {
		t.Errorf("expected ErrSchemaMismatch, got %T: %v", err, err)
	}
}

func TestPlaybookPrintUndeclaredCallerVar(t *testing.T) {
	t.Parallel()

	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		"plain-pb/plain-pb.md": plainPlaybookContent,
	})
	s := newTestServerWithHarness(t, "")

	_, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "plain-pb",
		map[string]string{"WorktreeID": "wt", "Undeclared": "oops"},
		wsconfig.Options{}, "", nil)

	if err == nil {
		t.Fatal("expected ErrUndeclaredVar for undeclared caller var, got nil")
	}
	var undecl wsrsrc.ErrUndeclaredVar
	if !asPlaybookError(err, &undecl) {
		t.Errorf("expected ErrUndeclaredVar, got %T: %v", err, err)
	}
	if undecl.Name != "Undeclared" {
		t.Errorf("ErrUndeclaredVar.Name = %q, want Undeclared", undecl.Name)
	}
	// The error lists the declared variables and says where per-run data goes.
	for _, want := range []string{"declared variables: WorktreeID", "per-run data (paths, branches) belongs in the spawn prompt"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("undeclared-variable error %q lacks %q", err, want)
		}
	}
}

func TestPlaybookPrintUnprovidedVar(t *testing.T) {
	t.Parallel()

	// WorktreeID is declared and used in body but neither caller nor tool provides it.
	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		"plain-pb/plain-pb.md": plainPlaybookContent,
	})
	s := newTestServerWithHarness(t, "")

	_, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "plain-pb", map[string]string{}, wsconfig.Options{}, "", nil)
	if err == nil {
		t.Fatal("expected ErrUnprovidedVar for missing required var, got nil")
	}
	var unprov wsrsrc.ErrUnprovidedVar
	if !asPlaybookError(err, &unprov) {
		t.Errorf("expected ErrUnprovidedVar, got %T: %v", err, err)
	}
	if unprov.Name != "WorktreeID" {
		t.Errorf("ErrUnprovidedVar.Name = %q, want WorktreeID", unprov.Name)
	}
}

func TestPlaybookPrintDanglingInclude(t *testing.T) {
	t.Parallel()

	// Playbook declares includes: [dangling] but dangling.md is not in the tree.
	// The include resolution should fail and propagate the error through printPlaybook.
	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		// Only the playbook file; dangling.md is intentionally absent so the
		// manifest will not list it, causing ErrFileMissing from resolveIncludes.
		"dangle-pb/dangle-pb.md": "---\nkind: print\ndelegates: false\nincludes:\n  - dangling\n---\nbody\n",
	})
	s := newTestServerWithHarness(t, "")

	_, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "dangle-pb", nil, wsconfig.Options{}, "", nil)
	if err == nil {
		t.Fatal("expected error for dangling include, got nil")
	}
	// The error message must contain the missing include stem name.
	if !strings.Contains(err.Error(), "dangling") {
		t.Errorf("error %q: expected include stem 'dangling' in message", err)
	}
	// The wrapped underlying error must be ErrFileMissing (the manifest does not
	// list dangling.md since it was never written to the tree).
	var fileMissing wsrsrc.ErrFileMissing
	if !asPlaybookError(err, &fileMissing) {
		t.Errorf("expected ErrFileMissing (via errors.As), got %T: %v", err, err)
	}
}

func TestPlaybookPrintWsflowProductModeFiltersHiddenGuidance(t *testing.T) {
	t.Setenv(envNoAgent, "1")
	t.Setenv(envNamespace, "wsflow")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	t.Setenv("WS_SKILLS_ROOT", filepath.Join("..", "..", "..", "agents-plugin-wsflow", "skills"))
	// Exercise the legacy manual independently of the plain-folder fallback.
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: "wsflow"})
	t.Cleanup(s.Close)
	s.observeHarness("test", "codex")
	configOpts := isolatedPlaybookConfigOptions(t)

	assertCleanWsflowManual := func(label, body string) {
		t.Helper()
		for _, forbidden := range []string{fullOnlyStart, fullOnlyEnd, wsflowOnlyStart, wsflowOnlyEnd, "exec.", "Full ws", "full ws", "ws:override:", "ws:/override:"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("%s: wsflow playbook output contains forbidden %q:\n%s", label, forbidden, body)
			}
		}
		// Exclude HTML comment lines: inert Markdown marker tokens are not
		// namespace notation, so filtering them avoids false positives.
		bodyLinesWithoutComments := strings.Join(func() []string {
			var out []string
			for _, line := range strings.Split(body, "\n") {
				if !strings.HasPrefix(strings.TrimSpace(line), "<!--") {
					out = append(out, line)
				}
			}
			return out
		}(), "\n")
		if regexp.MustCompile(`\bws[/:]`).MatchString(strings.NewReplacer(
			"<ws:alarm-check>", "",
			"<ws:ucmd-add>", "",
		).Replace(bodyLinesWithoutComments)) {
			t.Fatalf("%s: wsflow playbook output contains bare ws namespace notation:\n%s", label, body)
		}
		if strings.Contains(body, "{{.") {
			t.Fatalf("%s: wsflow playbook output contains unsubstituted placeholder:\n%s", label, body)
		}
		for _, want := range []string{"wsflow/", "wsflow:"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s: wsflow playbook output missing %q:\n%s", label, want, body)
			}
		}
	}

	body, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "lead-workflow-manual", nil, configOpts, "", mustOverrideLookup(t, s, ""))
	if err != nil {
		t.Fatalf("printPlaybook: %v", err)
	}
	assertCleanWsflowManual("prefer-subagent builtin on", body)
	if !strings.Contains(body, "Use `wsflow:lead-delegate` for bounded investigation") {
		t.Fatalf("wsflow workflow manual must append the delegation hint with builtin on:\n%s", body)
	}

	resolver := wsconfig.NewResolver(configOpts, builtinConfigDefaults(), nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowPreferSubagent, "on", wsconfig.SetOptions{}); err != nil {
		t.Fatalf("enable workflow.prefer_subagent: %v", err)
	}
	bodyOn, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "lead-workflow-manual", nil, configOpts, "", mustOverrideLookup(t, s, ""))
	if err != nil {
		t.Fatalf("printPlaybook on: %v", err)
	}
	assertCleanWsflowManual("prefer-subagent on", bodyOn)
	for _, want := range []string{
		"Use `wsflow:lead-delegate` for bounded investigation",
		"wsflow:lead-delegate",
	} {
		if !strings.Contains(bodyOn, want) {
			t.Fatalf("wsflow workflow manual with prefer-subagent on missing %q:\n%s", want, bodyOn)
		}
	}
}

func TestPlaybookPrintLeadTuneUsesWorkflowPreferenceCatalogKnobs(t *testing.T) {
	t.Setenv(envNoAgent, "")
	t.Setenv(envNamespace, "")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	s := newTestServerWithHarness(t, "codex")

	body, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "lead-tune", nil, isolatedPlaybookConfigOptions(t), "", mustOverrideLookup(t, s, ""))
	if err != nil {
		t.Fatalf("printPlaybook lead-tune: %v", err)
	}
	if strings.TrimSpace(body) == "" {
		t.Fatal("lead-tune rendered empty")
	}
}

func TestPlaybookPrintWsflowLeadTuneOmitsFullWsOnlyCatalogKnobs(t *testing.T) {
	t.Setenv(envNoAgent, "1")
	t.Setenv(envNamespace, "wsflow")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	s := newTestServerWithHarness(t, "codex")

	body, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "lead-tune", nil, isolatedPlaybookConfigOptions(t), "", mustOverrideLookup(t, s, ""))
	if err != nil {
		t.Fatalf("printPlaybook lead-tune wsflow: %v", err)
	}
	if !strings.Contains(body, "wsflow/config.list") {
		t.Fatal("lead-tune render missing substituted namespace")
	}
	for _, forbidden := range []string{
		"Full ws",
		"full ws",
		"ws:override:",
		"ws:/override:",
		"{{.",
	} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("wsflow lead-tune render contains forbidden %q:\n%s", forbidden, body)
		}
	}
	if regexp.MustCompile(`\bws[/:]`).MatchString(body) {
		t.Fatalf("wsflow lead-tune render contains bare ws namespace notation:\n%s", body)
	}
}

func TestProductModeBlockSelection(t *testing.T) {
	t.Setenv(envNamespace, "wsflow")
	input := strings.Join([]string{
		"shared text",
		fullOnlyStart,
		"full-only text",
		fullOnlyEnd,
		wsflowOnlyStart,
		"wsflow-only text",
		wsflowOnlyEnd,
	}, "\n")

	t.Setenv(envNoAgent, "1")
	wsflow := selectPlaybookBlocks(input, NoAgentMode(), false)
	for _, forbidden := range []string{"full-only text", fullOnlyStart, wsflowOnlyStart} {
		if strings.Contains(wsflow, forbidden) {
			t.Fatalf("wsflow render contains forbidden %q:\n%s", forbidden, wsflow)
		}
	}
	for _, want := range []string{"shared text", "wsflow-only text"} {
		if !strings.Contains(wsflow, want) {
			t.Fatalf("wsflow render missing %q:\n%s", want, wsflow)
		}
	}

	t.Setenv(envNoAgent, "")
	full := selectPlaybookBlocks(input, NoAgentMode(), false)
	if strings.Contains(full, "wsflow-only text") || strings.Contains(full, fullOnlyStart) || strings.Contains(full, wsflowOnlyStart) {
		t.Fatalf("full render kept wsflow-only text or marker comments:\n%s", full)
	}
	if !strings.Contains(full, "full-only text") {
		t.Fatalf("full render omitted full-only content:\n%s", full)
	}
}

func TestRenderPlaybookWsflowProductModeUsesShippedDelegate(t *testing.T) {
	t.Setenv(envNoAgent, "1")
	t.Setenv(envNamespace, "wsflow")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	worktreeRoot := initGitRepo(t)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	s := newTestServerWithHarness(t, "codex")

	path, tier, err := renderPlaybook(s, os.DirFS(rsrcRoot), worktreeRoot, "implementer", shippedImplementerContext(), wsconfig.Options{CacheHome: cacheHome}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybook: %v", err)
	}
	if tier != "medium" {
		t.Fatalf("implementer recommended tier = %q, want medium", tier)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read rendered playbook: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "Continuity tip") {
		t.Fatalf("rendered implementer redirect must preserve delegation continuity tip:\n%s", body)
	}
	for _, forbidden := range []string{fullOnlyStart, fullOnlyEnd, wsflowOnlyStart, wsflowOnlyEnd, "exec.", "showsflow", "knowsflow", "followsflow", "workflowsflow"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("rendered wsflow delegate contains forbidden %q:\n%s", forbidden, body)
		}
	}
	// The machine-readable comment uses a fixed prefix across namespaces.
	content := strings.TrimPrefix(body, wsagent.PlaybookMetaMarker("implementer", "implementer")+"\n")
	if regexp.MustCompile(`\bws[/:]`).MatchString(content) {
		t.Fatalf("rendered wsflow delegate contains bare ws namespace notation:\n%s", body)
	}
}

func TestRenderPlaybookShippedImplementerAcceptsLegacyContext(t *testing.T) {
	t.Setenv(envNoAgent, "")
	t.Setenv(envNamespace, "")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	worktreeRoot := initGitRepo(t)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	s := newTestServerWithHarness(t, "codex")

	path, tier, err := renderPlaybook(s, os.DirFS(rsrcRoot), worktreeRoot, "implementer", shippedImplementerContext(), wsconfig.Options{CacheHome: cacheHome}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybook: %v", err)
	}
	if tier != "medium" {
		t.Fatalf("implementer recommended tier = %q, want medium", tier)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read rendered playbook: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, `/playbook.read(name: "delegate-implementer", session_key: <your key>)`) {
		t.Fatalf("deprecated implementer lacks its replacement redirect: %s", body)
	}
	for name, want := range shippedImplementerContext() {
		if !strings.Contains(body, want) {
			t.Errorf("legacy input %s was not rendered: %q\n%s", name, want, body)
		}
	}
	if strings.Contains(body, "{{.") {
		t.Fatal("implementer render contains unresolved variables")
	}
}

func TestRenderPlaybookWsflowLegacyPromptStemsAppendContext(t *testing.T) {
	t.Setenv(envNoAgent, "1")
	t.Setenv(envNamespace, "wsflow")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	worktreeRoot := initGitRepo(t)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	s := newTestServerWithHarness(t, "codex")

	codeReviewerPath, _, err := renderPlaybook(s, os.DirFS(rsrcRoot), worktreeRoot, "code-reviewer", map[string]string{
		"note": "see ws/tickets.query for details",
	}, wsconfig.Options{CacheHome: cacheHome}, "", "", "", nil, "")

	if err != nil {
		t.Fatalf("renderPlaybook code-reviewer with legacy context: %v", err)
	}
	codeReviewerData, err := os.ReadFile(codeReviewerPath)
	if err != nil {
		t.Fatalf("read code-reviewer render: %v", err)
	}
	codeReviewerBody := string(codeReviewerData)
	for _, want := range []string{"wsflow/", "## Render Context", "- note: see ws/tickets.query for details"} {
		if !strings.Contains(codeReviewerBody, want) {
			t.Fatalf("code-reviewer render missing %q:\n%s", want, codeReviewerBody)
		}
	}
}

func TestRenderPlaybookFullWsStillRejectsUndeclaredContext(t *testing.T) {
	t.Setenv(envNoAgent, "")
	t.Setenv(envNamespace, "")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	worktreeRoot := initGitRepo(t)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	s := newTestServerWithHarness(t, "codex")

	if _, _, err := renderPlaybook(s, os.DirFS(rsrcRoot), worktreeRoot, "code-reviewer", map[string]string{
		"note": "ordinary full ws context remains template vars",
	}, wsconfig.Options{CacheHome: cacheHome}, "", "", "", nil, ""); err == nil {
		t.Fatal("full ws renderPlaybook accepted undeclared context for code-reviewer")
	} else {
		var undeclared wsrsrc.ErrUndeclaredVar
		if !errors.As(err, &undeclared) {
			t.Fatalf("full ws renderPlaybook error = %T %v, want ErrUndeclaredVar", err, err)
		}
	}

	ctx := shippedImplementerContext()
	ctx["Undeclared"] = "must fail"
	if _, _, err := renderPlaybook(s, os.DirFS(rsrcRoot), worktreeRoot, "implementer", ctx, wsconfig.Options{CacheHome: cacheHome}, "", "", "", nil, ""); err == nil {
		t.Fatal("full ws renderPlaybook accepted undeclared context for implementer")
	} else {
		var undeclared wsrsrc.ErrUndeclaredVar
		if !errors.As(err, &undeclared) {
			t.Fatalf("full ws implementer renderPlaybook error = %T %v, want ErrUndeclaredVar", err, err)
		}
	}

	implCtx := shippedImplementerContext()
	implCtx["BriefPath"] = "ai-docs/.plans/legacy-brief.md"
	if _, _, err := renderPlaybook(s, os.DirFS(rsrcRoot), worktreeRoot, "implementer", implCtx, wsconfig.Options{CacheHome: cacheHome}, "", "", "", nil, ""); err == nil {
		t.Fatal("full ws renderPlaybook accepted BriefPath for implementer")
	} else {
		var undeclared wsrsrc.ErrUndeclaredVar
		if !errors.As(err, &undeclared) || undeclared.Name != "BriefPath" {
			t.Fatalf("full ws implementer BriefPath error = %T %v, want ErrUndeclaredVar BriefPath", err, err)
		}
	}
}

func TestRenderPlaybookWsflowNonLegacyStemRejectsUndeclaredContext(t *testing.T) {
	t.Setenv(envNoAgent, "1")
	t.Setenv(envNamespace, "wsflow")
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	worktreeRoot := initGitRepo(t)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	s := newTestServerWithHarness(t, "codex")

	if _, _, err := renderPlaybook(s, os.DirFS(rsrcRoot), worktreeRoot, "implementer", map[string]string{
		"note": "wsflow non-legacy stems still require declared template vars",
	}, wsconfig.Options{CacheHome: cacheHome}, "", "", "", nil, ""); err == nil {
		t.Fatal("wsflow non-legacy renderPlaybook accepted undeclared context")
	} else {
		var undeclared wsrsrc.ErrUndeclaredVar
		if !errors.As(err, &undeclared) {
			t.Fatalf("wsflow non-legacy renderPlaybook error = %T %v, want ErrUndeclaredVar", err, err)
		}
	}
}

func TestPlaybookRenderMetadataAndOptOutMarkers(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, role   string
		selfExecuted bool
	}{
		{"delegate", "leaf", false},
		{"self-executed", "leaf", true},
		{"missing-role", "", false},
		{"invalid-role", "two words", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resources := buildTestRsrcTree(t, map[string]string{
				"probe/probe.md": "---\nkind: render\ndelegates: false\nmailbox: false\nrole: " + tc.role + "\n---\n" + hostedOnlyStart + "\nHosted.\n" + hostedOnlyEnd + "\nWork.\n",
			})
			s := newTestServerWithHarness(t, "claude")
			body, _, err := renderPlaybookBodyForCaller(s, "", "", os.DirFS(resources), "probe", nil,
				isolatedPlaybookConfigOptions(t), "", "", "", nil, "", tc.selfExecuted)
			if err != nil {
				t.Fatal(err)
			}
			marker := wsagent.PlaybookMetaMarker("probe", tc.role)
			wantMeta := !tc.selfExecuted && marker != ""
			if strings.Contains(body, "<!-- ws:playbook-meta ") != wantMeta || wantMeta && !strings.HasPrefix(body, marker+"\n") {
				t.Fatalf("metadata header missing or unexpected: %s", body)
			}
			lines := strings.Split(body, "\n")
			for _, optOut := range []string{wsagent.PlaybookNoMailboxMarker, wsagent.PlaybookNoDelegatesMarker} {
				present := false
				for _, line := range lines {
					present = present || line == optOut
				}
				if present == tc.selfExecuted {
					t.Errorf("standalone opt-out %q presence=%v, self-executed=%v", optOut, present, tc.selfExecuted)
				}
			}
			if !strings.Contains(body, "Work.") || strings.Contains(body, hostedOnlyStart) {
				t.Fatalf("block selection lost body or retained block marker: %s", body)
			}
		})
	}
}

func TestPlaybookRenderMetadataUsesBareStemForGroupedRequest(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	resources := buildTestRsrcTree(t, map[string]string{
		"probe/probe.md": "---\nkind: render\nrole: leaf\ntier: small\ndelegates: false\nmailbox: false\n---\nInvestigate.\n",
	})
	useResourceFixture(t, resources)
	rendered := callToolWithKey(t, f.server, 1, f.key, "playbook.render", map[string]any{"name": "probe:explore:small"})
	path, _, _ := strings.Cut(rendered, "\n")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("render %q: %v", rendered, err)
	}
	body := string(raw)
	if !strings.HasPrefix(body, wsagent.PlaybookMetaMarker("probe", "leaf")+"\n") || strings.Contains(body, "stem=probe:") {
		t.Fatalf("grouped request did not retain bare-stem header: %s", body)
	}
	if !strings.Contains(body, "\n"+wsagent.PlaybookNoMailboxMarker+"\n") {
		t.Fatalf("metadata disturbed exact mailbox marker line: %s", body)
	}
}
