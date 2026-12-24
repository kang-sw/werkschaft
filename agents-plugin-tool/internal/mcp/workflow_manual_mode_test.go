package mcp

import (
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// TestVanillaWorkflowManualSmoke renders the actual vanilla manual and
// session state through the tool surface: the alternate parts load, the
// wsflow delegation hint is absent, shared-part adaptations apply, and
// workflow_mode appears exactly once in Session State.
func TestVanillaWorkflowManualSmoke(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	initGit(t, root)
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", WorkflowMode: wsflowmode.ModeVanilla})
	t.Cleanup(server.Close)
	key, _ := parseLoginResponse(t, callLogin(t, server, 1, root, nil))
	if key == "" {
		t.Fatal("vanilla login returned no session key")
	}

	manual := callToolWithKey(t, server, 2, key, "workflow_manual", nil)
	for _, want := range []string{
		"## On: invoke",
		"### Delegation preference",
		"`ops-runner[:<size>]` for commands, `file-editor[:<size>]` for bounded general file edits, and `prose-writer[:<size>]` for reader prose, passing `authority: \"workdir-write\"` explicitly (including fallback and native host permissions).",
		"(in your workspace)",
		"# Manuals",
		"Shared team procedures and guides",
		"workflow_mode: vanilla",
	} {
		if !strings.Contains(manual, want) {
			t.Fatalf("vanilla workflow_manual missing %q:\n%s", want, manual)
		}
	}
	for _, unwanted := range []string{
		"lead-delegate",
		"keep code on implementation playbooks",
		"route code changes through the task's implementation playbook",
		"implementation playbook",
		"`worktree` for acquired checkouts",
		"in the target checkout",
		"Select the checkout at render time",
		"acquired `root_override` plus `worktree`",
		"(in your worktree)",
		"ws:mode=",
		"### Git\n",
		"project_mode: plain (this folder is not a Git repository",
	} {
		if strings.Contains(manual, unwanted) {
			t.Fatalf("vanilla workflow_manual unexpectedly contains %q", unwanted)
		}
	}
	// The shared spawning-helpers section carries no SW guidance at all:
	// no `worktree` parameter and no checkout selection (catalog and
	// session-state text mentioning those words is outside this section).
	section := manual
	if start := strings.Index(manual, "### Spawning helpers"); start >= 0 {
		section = manual[start:]
		if end := strings.Index(section[len("### Spawning helpers"):], "\n### "); end >= 0 {
			section = section[:len("### Spawning helpers")+end]
		}
	}
	for _, unwanted := range []string{"worktree", "checkout"} {
		if strings.Contains(section, unwanted) {
			t.Fatalf("vanilla Spawning helpers unexpectedly contains %q:\n%s", unwanted, section)
		}
	}
	if n := strings.Count(manual, "workflow_mode: vanilla"); n != 1 {
		t.Fatalf("workflow_mode: vanilla appears %d times in workflow_manual, want 1", n)
	}

	state := callToolWithKey(t, server, 3, key, "workflow_state", nil)
	if n := strings.Count(state, "workflow_mode: vanilla"); n != 1 {
		t.Fatalf("workflow_mode: vanilla appears %d times in workflow_state, want 1:\n%s", n, state)
	}

	read := callToolWithKey(t, server, 4, key, "playbook.read", map[string]any{"name": "lead-workflow-manual"})
	if !strings.Contains(read, "## On: invoke") || strings.Contains(read, "lead-delegate") {
		t.Fatalf("vanilla playbook.read of the manual is not the vanilla variant:\n%s", read)
	}
}

// TestSelectModeBlocks covers paired, nested, and malformed ws:mode
// marker resolution for a given manual variant.
func TestSelectModeBlocks(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		variant string
		want    string
		wantErr bool
	}{
		{"keep matching", "a\n<!-- ws:mode=vanilla -->\nb\n<!-- /ws:mode -->\nc\n", "vanilla", "a\nb\nc\n", false},
		{"drop other", "a\n<!-- ws:mode=vanilla -->\nb\n<!-- /ws:mode -->\nc\n", "wsflow", "a\nc\n", false},
		{"nested same", "<!-- ws:mode=vanilla -->\n<!-- ws:mode=vanilla -->\nx\n<!-- /ws:mode -->\n<!-- /ws:mode -->\n", "vanilla", "x\n", false},
		{"nested other drops", "<!-- ws:mode=vanilla -->\na\n<!-- ws:mode=wsflow -->\nb\n<!-- /ws:mode -->\nc\n<!-- /ws:mode -->\n", "vanilla", "a\nc\n", false},
		{"no markers", "a\nb\n", "vanilla", "a\nb\n", false},
		{"stray end", "a\n<!-- /ws:mode -->\n", "vanilla", "", true},
		{"unterminated", "<!-- ws:mode=vanilla -->\na\n", "vanilla", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := selectModeBlocks(tc.body, tc.variant)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("selectModeBlocks(%q) = %q, want error", tc.body, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("selectModeBlocks(%q): %v", tc.body, err)
			}
			if got != tc.want {
				t.Fatalf("selectModeBlocks(%q, %q) = %q, want %q", tc.body, tc.variant, got, tc.want)
			}
		})
	}
}

// TestSelectModeBlocksDelegationFamily covers the ws:delegation family on the
// parameterized marker helper: on/off selection, nesting with the other
// family left untouched, the closed value set, and the no-marker fast path
// that never reads the posture.
func TestSelectModeBlocksDelegationFamily(t *testing.T) {
	const body = "a\n<!-- ws:delegation=on -->\non\n<!-- /ws:delegation -->\n<!-- ws:delegation=off -->\noff\n<!-- /ws:delegation -->\nz\n"
	for _, tc := range []struct {
		name, body, variant, want string
		wantErr                   bool
	}{
		{"on", body, "on", "a\non\nz\n", false},
		{"off", body, "off", "a\noff\nz\n", false},
		{"indented markers", "  <!-- ws:delegation=on -->\nx\n  <!-- /ws:delegation -->\n", "off", "", false},
		{"other family untouched", "<!-- ws:mode=vanilla -->\n<!-- ws:delegation=on -->\nx\n<!-- /ws:delegation -->\n<!-- /ws:mode -->\n", "on", "<!-- ws:mode=vanilla -->\nx\n<!-- /ws:mode -->\n", false},
		{"nested off inside on drops", "<!-- ws:delegation=on -->\na\n<!-- ws:delegation=off -->\nb\n<!-- /ws:delegation -->\n<!-- /ws:delegation -->\n", "on", "a\n", false},
		{"no markers", "a\n<!-- ws:mode=vanilla -->\n", "on", "a\n<!-- ws:mode=vanilla -->\n", false},
		{"unknown value", "<!-- ws:delegation=maybe -->\nx\n<!-- /ws:delegation -->\n", "on", "", true},
		{"empty value", "<!-- ws:delegation= -->\nx\n<!-- /ws:delegation -->\n", "on", "", true},
		{"stray end", "a\n<!-- /ws:delegation -->\n", "on", "", true},
		{"unterminated", "<!-- ws:delegation=off -->\na\n", "off", "", true},
		{"mode end does not close", "<!-- ws:delegation=on -->\na\n<!-- /ws:mode -->\n", "on", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := selectMarkerBlocks(tc.body, delegationBlocks, tc.variant)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "ws:delegation") {
					t.Fatalf("selectMarkerBlocks(%q) = %q, %v; want ws:delegation error", tc.body, got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("selectMarkerBlocks(%q, %q) = %q, %v; want %q", tc.body, tc.variant, got, err, tc.want)
			}
		})
	}
	// ws:mode keeps accepting any variant name and ignores delegation lines.
	if got, err := selectModeBlocks("<!-- ws:mode=custom -->\n<!-- ws:delegation=on -->\nx\n<!-- /ws:delegation -->\n<!-- /ws:mode -->\n", "custom"); err != nil || got != "<!-- ws:delegation=on -->\nx\n<!-- /ws:delegation -->\n" {
		t.Fatalf("selectModeBlocks = %q, %v", got, err)
	}
	// A body without delegation markers never resolves the posture: a nil
	// server would panic on the read.
	unread := newDelegationPosture(nil, "", wsconfig.Options{})
	if got, err := selectDelegationBlocks("plain\n", unread); err != nil || got != "plain\n" || unread.done {
		t.Fatalf("selectDelegationBlocks(plain) = %q, %v, read=%v", got, err, unread.done)
	}
	resolved := &delegationPosture{done: true, on: false}
	if got, err := selectDelegationBlocks(body, resolved); err != nil || got != "a\noff\nz\n" {
		t.Fatalf("selectDelegationBlocks(off) = %q, %v", got, err)
	}
	failed := &delegationPosture{done: true, err: errors.New("boom")}
	if _, err := selectDelegationBlocks(body, failed); err == nil || !strings.Contains(err.Error(), wsconfig.ItemWorkflowPreferSubagent) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("selectDelegationBlocks(error) = %v", err)
	}
}
