package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsreview"
)

func TestHostedManualStaticAcrossVolatileEdits(t *testing.T) {
	t.Parallel()
	env := parallelMailboxEnv(t)
	root := t.TempDir()
	reviewNudgeTestRepo(t, root)
	mustWrite(t, root, "AGENTS.md", "<!-- Template Version: v0001 -->\n")
	mustWrite(t, root, "ai-docs/_review.local.md", "## Checkpoint Nudge\nmerges: 1\nlines: 5000\n")
	frontier := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	if err := wsreview.Append(root, wsreview.Entry{Base: frontier, Head: frontier, Verdict: wsreview.VerdictPass}); err != nil {
		t.Fatal(err)
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	render := HostedRender{Harness: "claude", PlaybookCommands: true}
	t.Cleanup(func() { drainMCPBackground(t) })
	baseline, err := RenderLeadManualParts(env, root, render, key)
	if err != nil {
		t.Fatal(err)
	}
	prefix := workflowManualReadFullNotice + "\n\n" + baseline.Static + "\n\n"
	for _, unwanted := range []string{"\n# Notes", "\n# Manuals", "Bootstrap template is stale", reviewTrackNudgeMarker, "review watermark is"} {
		if strings.Contains(baseline.Static, unwanted) {
			t.Fatalf("static manual contains %q", unwanted)
		}
	}
	writeNote := func(value string) {
		t.Helper()
		callToolWithKey(t, s, 2, key, "note.write", map[string]any{
			"layer": "worktree", "notes": []any{map[string]any{"key": "cache.body", "value": value}},
		})
	}
	check := func(wants ...string) {
		t.Helper()
		t.Cleanup(func() { drainMCPBackground(t) })
		parts, err := RenderLeadManualParts(env, root, render, key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { drainMCPBackground(t) })
		manual, err := RenderLeadManual(env, root, render, key)
		if err != nil || manual != baseline.Static || parts.Static != baseline.Static {
			t.Fatalf("hosted static manual changed: %v", err)
		}
		t.Cleanup(func() { drainMCPBackground(t) })
		standaloneServer, release, err := hostedRenderServer(env, root, render, key, true)
		if err != nil {
			t.Fatal(err)
		}
		response := standaloneServer.handleWorkflowManual(nil, map[string]any{"session_key": key})
		result := response.Result.(map[string]any)
		standalone := result["content"].([]map[string]string)[0]["text"]
		release()
		if !strings.HasPrefix(standalone, prefix) {
			t.Fatal("standalone static prefix changed")
		}
		stateIndex, notesIndex := strings.Index(standalone, "\n## Session State\n"), strings.Index(standalone, "\n# Notes")
		if stateIndex < len(prefix) || notesIndex < stateIndex {
			t.Fatal("standalone state and notes must follow static instructions and banners")
		}
		first, err := RenderHostedLeadStartState(env, root, render, key)
		if err != nil {
			t.Fatal(err)
		}
		texts := []string{parts.Volatile, first.Text}
		for _, cause := range []string{"compaction", "restart"} {
			t.Cleanup(func() { drainMCPBackground(t) })
			bundle, err := RenderHostedRestoreBundle(env, root, render, key, cause, nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(bundle, reviewTrackNudgeMarker) || strings.Contains(bundle, "Notes overflow") {
				t.Fatal("restore repeated a one-shot notice")
			}
			if strings.LastIndex(bundle, "# Notes") > strings.LastIndex(bundle, "</ws-restore>") {
				t.Fatal("notes escaped restore framing")
			}
			texts = append(texts, bundle)
		}
		for _, text := range texts {
			for _, want := range wants {
				if !strings.Contains(text, want) {
					t.Fatalf("volatile delivery lacks %q:\n%s", want, text)
				}
			}
		}
	}
	writeNote("body-before")
	check("body-before", "Bootstrap template is stale")
	writeNote("body-after")
	check("body-after", "Bootstrap template is stale")
	mustWrite(t, root, "ai-docs/manuals/new.md", "---\nsummary: Added during the session\n---\n\nManual.\n")
	check("body-after", "# Manuals", "ai-docs/manuals/new.md")
	reviewNudgeMergeCommit(t, root, "main", "cache-feature", "pkg/new.txt", "one\n")
	check("body-after", "ai-docs/manuals/new.md", "review watermark is 1 merge")
}

func TestHostedLeadStartNoticesCommitOnlyOnDelivery(t *testing.T) {
	t.Parallel()
	env := parallelMailboxEnv(t)
	root := t.TempDir()
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	overflowCloneNotes(t, s, 2, key)
	render := HostedRender{Harness: "codex"}
	throttle := filepath.Join(strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "--path-format=absolute", "--git-common-dir"))), notesCleanupThrottleFile)
	assertNotConsumed := func() {
		t.Helper()
		rec, ok := s.sessions.readState(key, partKey)
		if !ok || rec.ReviewTrackNudgeShown {
			t.Fatal("review nudge was consumed during render")
		}
		if _, err := os.Stat(throttle); !os.IsNotExist(err) {
			t.Fatalf("cleanup slot consumed during render: %v", err)
		}
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	if _, err := RenderLeadManual(env, root, render, key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	parts, err := RenderLeadManualParts(env, root, render, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{reviewTrackNudgeMarker, notesOverflowMarker} {
		if !strings.Contains(parts.Volatile, marker) {
			t.Fatalf("volatile parts lack %q", marker)
		}
	}
	assertNotConsumed()
	for _, cause := range []string{"compaction", "restart"} {
		t.Cleanup(func() { drainMCPBackground(t) })
		bundle, err := RenderHostedRestoreBundle(env, root, render, key, cause, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(bundle, reviewTrackNudgeMarker) || strings.Contains(bundle, notesOverflowMarker) {
			t.Fatal("restore must exclude one-shot notices even before delivery")
		}
	}
	assertNotConsumed()
	first, err := RenderHostedLeadStartState(env, root, render, key)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := RenderHostedLeadStartState(env, root, render, key)
	if err != nil || retry.Text != first.Text {
		t.Fatalf("discarded render consumed notices: %v", err)
	}
	assertNotConsumed()
	retry.Delivered()
	rec, ok := s.sessions.readState(key, partKey)
	if !ok || !rec.ReviewTrackNudgeShown {
		t.Fatal("successful delivery did not mark review nudge")
	}
	stamp, err := os.ReadFile(throttle)
	if err != nil {
		t.Fatal(err)
	}
	// Make a repeat invocation observable without depending on clock resolution.
	const retained = "{\"shown_at\":\"2099-01-01T00:00:00Z\"}"
	if err := os.WriteFile(throttle, []byte(retained), 0o644); err != nil {
		t.Fatal(err)
	}
	retry.Delivered()
	after, err := os.ReadFile(throttle)
	if err != nil || string(after) != retained {
		t.Fatalf("delivery callback ran twice: before %s; after %s; %v", stamp, after, err)
	}
	later, err := RenderHostedLeadStartState(env, root, render, key)
	if err != nil || strings.Contains(later.Text, reviewTrackNudgeMarker) || strings.Contains(later.Text, notesOverflowMarker) {
		t.Fatalf("delivered one-shot notices repeated: %v", err)
	}
}

func TestHostedRestoreStandingContextIsLeadOnly(t *testing.T) {
	t.Parallel()
	env := parallelMailboxEnv(t)
	root := t.TempDir()
	initGit(t, root)
	runGit(t, root, "checkout", "-b", "impl/main/standing")
	mustWrite(t, root, "AGENTS.md", "<!-- Template Version: v0001 -->\n")
	mustWrite(t, root, "ai-docs/manuals/standing.md", "---\nsummary: Standing context\n---\n")
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	callToolWithKey(t, s, 2, key, "note.write", map[string]any{
		"layer": "worktree", "notes": []any{map[string]any{"key": "standing.note", "value": "current standing body"}},
	})
	render := HostedRender{Harness: "claude"}
	first, err := RenderHostedLeadStartState(env, root, render, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, cause := range []string{"compaction", "restart"} {
		t.Cleanup(func() { drainMCPBackground(t) })
		bundle, err := RenderHostedRestoreBundle(env, root, render, key, cause, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"# Notes", "current standing body", "# Manuals", "standing.md", "Bootstrap template is stale", "**Occupied root.**"} {
			if !strings.Contains(bundle, want) || !strings.Contains(first.Text, want) {
				t.Fatalf("start/restore lacks %q", want)
			}
		}
		for _, scope := range []toolRole{roleLead, roleDelegate} {
			child, err := s.sessions.mint(root, scope, key)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { drainMCPBackground(t) })
			worker, err := RenderHostedRestoreBundle(env, root, render, child, cause, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, unwanted := range []string{"\n# Notes", "\n# Manuals", "**Occupied root.**", "Bootstrap template is stale"} {
				if strings.Contains(worker, unwanted) {
					t.Fatalf("child restore gained lead context %q", unwanted)
				}
			}
		}
	}
}
