package wsflowmode

import "testing"

// tools_test.go is predicate-only: it exercises ModeSpec.HidesTool on
// synthetic future namespace tools and near-miss spellings. Independent
// golden-inventory parity (every actual gated name derived from
// tools_golden.json) lives in the mcp package tests; this package does
// not load that cross-package fixture.

// TestModeSpecHidesToolFutureAndNearMiss: namespace additions inherit the
// gate automatically, while near-miss spellings stay visible. The predicate
// is driven by HideSWWorkflowTools, not by the mode ID.
func TestModeSpecHidesToolFutureAndNearMiss(t *testing.T) {
	t.Parallel()
	vanilla, _ := Get(ModeVanilla)
	wsflow, _ := Get(ModeWSFlow)

	future := []string{
		"git.future_tool", "worktree.future_tool", "tickets.future_tool",
		"review.future_tool", "review.receipt", "git.merge.extra",
		// The predicate is segment-based on canonical names: any dotted
		// name in a gated segment is gated, even an empty suffix spelling
		// that no registry name can take.
		"git.", "worktree.", "tickets.", "review.", "git.status ",
	}
	for _, name := range future {
		if !vanilla.HidesTool(name) {
			t.Errorf("vanilla HidesTool(%q) = false, want a future namespace tool gated", name)
		}
		if wsflow.HidesTool(name) {
			t.Errorf("wsflow HidesTool(%q) = true, want false", name)
		}
	}

	// Representative currently gated names, synthetic expectations only —
	// the verified baseline inventory itself lives in the mcp tests.
	representativeGated := []string{
		"git.status", "tickets.query", "review.marker",
		"rationale.query", "route.resolve_implement",
	}
	for _, name := range representativeGated {
		if !vanilla.HidesTool(name) {
			t.Errorf("vanilla HidesTool(%q) = false, want a gated namespace tool hidden", name)
		}
		if wsflow.HidesTool(name) {
			t.Errorf("wsflow HidesTool(%q) = true, want false", name)
		}
	}

	nearMiss := []string{
		"", "git", "worktree", "tickets", "review",
		"gitx.status", "xgit.status", "my_git.status", "Git.status", "GIT.status",
		" git.status", "ticketsx.query", "worktrees.list", "reviews.marker",
		"rationale.quer", "rationale.queryx", "rationale.query ", "rationale.other",
		"route.resolve", "route.resolve_implementx", "route.route.resolve_implement", "route.other",
		".git.status", "fs.read", "exec.shell", "call", "doc", "do",
	}
	for _, name := range nearMiss {
		if vanilla.HidesTool(name) {
			t.Errorf("vanilla HidesTool(%q) = true, want a near-miss left visible", name)
		}
		if wsflow.HidesTool(name) {
			t.Errorf("wsflow HidesTool(%q) = true, want false", name)
		}
	}

	off := ModeSpec{ID: ModeVanilla, HideSWWorkflowTools: false}
	flagOffNames := append(append(append([]string(nil), future...), representativeGated...), nearMiss...)
	for _, name := range flagOffNames {
		if off.HidesTool(name) {
			t.Errorf("HideSWWorkflowTools=false HidesTool(%q) = true, want the flag alone to drive the predicate", name)
		}
	}
}
