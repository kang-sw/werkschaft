package wsflowmode

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
)

// goldenToolNamesIndependently is this package's own read of the mcp golden
// inventory. The classifier below is written from the ticket's namespace
// contract, never by calling ModeSpec.HidesTool, so a predicate regression
// cannot hide itself.
func goldenToolNamesIndependently(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../mcp/testdata/tools_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var tools []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &tools); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

func gatedIndependently(name string) bool {
	for _, prefix := range []string{"git.", "worktree.", "tickets.", "review."} {
		if strings.HasPrefix(name, prefix) && len(name) > len(prefix) {
			return true
		}
	}
	return name == "rationale.query" || name == "route.resolve_implement"
}

// vanillaBaseline30 is the ticket's verified pre-receipt inventory.
func vanillaBaseline30() []string {
	return []string{
		"git.status", "git.diff", "git.log", "git.followups", "git.search",
		"git.merge_base", "git.merge_plan", "git.merge", "git.commit", "git.resolve_impl_branch",
		"worktree.acquire", "worktree.release", "worktree.remove", "worktree.list",
		"tickets.query", "tickets.close", "tickets.move", "tickets.create_empty",
		"tickets.template", "tickets.checklist", "tickets.sage_gate", "tickets.sage_stamp",
		"tickets.acquire", "tickets.release", "tickets.index_init", "tickets.verify",
		"review.marker", "review.stamp",
		"rationale.query", "route.resolve_implement",
	}
}

// TestModeSpecHidesToolGoldenInventoryBothOrders pins the HEAD inventory
// (180 golden tools, 31 gated) derived independently from the golden file,
// and simulates both landing orders: without review.receipt the gated set
// is exactly the ticket baseline 30; with it, exactly those plus the receipt.
func TestModeSpecHidesToolGoldenInventoryBothOrders(t *testing.T) {
	t.Parallel()
	names := goldenToolNamesIndependently(t)
	if len(names) != 180 {
		t.Fatalf("golden inventory = %d tools, want the HEAD pin of 180 (update this pin only with a reviewed catalog change)", len(names))
	}
	var derived []string
	for _, name := range names {
		if gatedIndependently(name) {
			derived = append(derived, name)
		}
	}
	sort.Strings(derived)
	if len(derived) != 31 {
		t.Fatalf("independently derived gated inventory = %d %v, want HEAD pin of 31", len(derived), derived)
	}
	baseline := vanillaBaseline30()
	inGolden := make(map[string]bool, len(names))
	for _, name := range names {
		inGolden[name] = true
	}
	for _, name := range baseline {
		if !inGolden[name] {
			t.Fatalf("baseline tool %s absent from the golden inventory", name)
		}
	}
	if !inGolden["review.receipt"] {
		t.Fatal("review.receipt absent from the golden inventory at HEAD")
	}
	withoutReceipt := make([]string, 0, len(derived))
	for _, name := range derived {
		if name != "review.receipt" {
			withoutReceipt = append(withoutReceipt, name)
		}
	}
	wantWithout := append([]string(nil), baseline...)
	sort.Strings(wantWithout)
	if strings.Join(withoutReceipt, ",") != strings.Join(wantWithout, ",") {
		t.Fatalf("pre-receipt landing order gated = %v, want baseline 30 %v", withoutReceipt, wantWithout)
	}
	wantWith := append(append([]string(nil), wantWithout...), "review.receipt")
	sort.Strings(wantWith)
	if strings.Join(derived, ",") != strings.Join(wantWith, ",") {
		t.Fatalf("with-receipt landing order gated = %v, want %v", derived, wantWith)
	}

	vanilla, ok := Get(ModeVanilla)
	if !ok {
		t.Fatal("vanilla spec missing")
	}
	wsflow, ok := Get(ModeWSFlow)
	if !ok {
		t.Fatal("wsflow spec missing")
	}
	for _, name := range names {
		if got := vanilla.HidesTool(name); got != gatedIndependently(name) {
			t.Errorf("vanilla HidesTool(%q) = %v, want independently derived %v", name, got, gatedIndependently(name))
		}
		if wsflow.HidesTool(name) {
			t.Errorf("wsflow HidesTool(%q) = true, want false for every tool", name)
		}
	}
}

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
	for _, name := range append(future, vanillaBaseline30()...) {
		if off.HidesTool(name) {
			t.Errorf("HideSWWorkflowTools=false HidesTool(%q) = true, want the flag alone to drive the predicate", name)
		}
	}
}
