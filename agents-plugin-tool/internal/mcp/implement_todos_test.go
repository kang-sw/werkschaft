package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reviewEscalationSignalForTest returns the single escalation signal line the
// shared reviewer include (the parity source of truth) tells reviewers to emit.
func reviewEscalationSignalForTest(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(shippedRsrcRootForTest(), "code-review-escalation.md"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "`escalation:") && strings.HasSuffix(line, "`") && len(line) > 2 {
			lines = append(lines, line[1:len(line)-1])
		}
	}
	if len(lines) != 1 {
		t.Fatalf("code-review-escalation.md carries %d backticked escalation: lines, want exactly 1: %q", len(lines), lines)
	}
	return lines[0]
}

// requireNoRetiredReviewRoles asserts the retired dispatch role names never
// reappear in a generated review instruction.
func requireNoRetiredReviewRoles(t *testing.T, label, text string) {
	t.Helper()
	for _, role := range []string{"implementer-relay", "implementer-elevated", "review-adjudicator"} {
		if strings.Contains(text, role) {
			t.Errorf("%s carries retired dispatch role %q: %s", label, role, text)
		}
	}
}

func todoByKey(t *testing.T, list []todoItem, key string) todoItem {
	t.Helper()
	for _, item := range list {
		if item.Key == key {
			return item
		}
	}
	t.Fatalf("todo key %q not found in %v", key, keysOf(list))
	return todoItem{}
}

func requireInstruction(t *testing.T, item todoItem) string {
	t.Helper()
	if item.Instruction == nil || *item.Instruction == "" {
		t.Fatalf("todo %q has no instruction: %+v", item.Key, item)
	}
	return *item.Instruction
}

// TestDeriveImplementTodos pins the whole installed skeleton, including the
// absence of any documentation step: the write-time doc pass is retired, so
// review is the only optional block left.
func TestDeriveImplementTodos(t *testing.T) {
	t.Parallel()

	cases := []struct {
		needReview bool
		want       []string
	}{
		{false, []string{"route", "edit", "final-action-gate", "merge"}},
		{true, []string{"route", "edit", "review", "final-action-gate", "merge"}},
	}
	for _, tc := range cases {
		got := deriveImplementTodosFromVerdict(implementTodoVerdict{
			Delegation:  implementDelegationMode,
			ReviewAlloc: "partitioned",
			NeedReview:  tc.needReview,
		})
		if !eqKeys(keysOf(got), tc.want...) {
			t.Fatalf("derive(review=%v) = %v, want %v", tc.needReview, keysOf(got), tc.want)
		}
		for _, item := range got {
			if item.Status != todoPending {
				t.Fatalf("derived item %q status = %q, want pending", item.Key, item.Status)
			}
		}
	}
}

// The review todo title carries the selected allocation mode.
func TestDeriveImplementTodosFromVerdictTitles(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		ReviewAlloc: "single",
		NeedReview:  true,
	})
	if title := todoByKey(t, got, "review").Title; !strings.Contains(title, "single") {
		t.Fatalf("review title = %q, want the single allocation mode", title)
	}
}

// The static worker include supplies impl-playbook; only project-declared
// anchor reads stay dynamic, prepended ahead of the unchanged edit instruction.
func TestDeriveImplementTodoInstructionsEditGuardrails(t *testing.T) {
	t.Parallel()

	const declaredClause = "read ai-docs/tickets/idea/demo-anchor.md when target touches plugin architecture, adapter boundaries, "
	edits := map[string]string{}
	for _, clause := range []string{"", declaredClause} {
		got := deriveImplementTodosFromVerdict(implementTodoVerdict{
			BranchPlan:          implementBranchPlan{Action: "continue", CurrentBranch: "impl/demo/demo"},
			BindingAnchorClause: clause,
		})
		edit := requireInstruction(t, todoByKey(t, got, "edit"))
		if indexOfTodo(got, "prep") >= 0 || strings.Contains(edit, "infra.read") {
			t.Fatalf("static implementation playbook still has a dynamic read: %q", edit)
		}
		edits[clause] = edit
	}
	bare, anchored := edits[""], edits[declaredClause]
	if strings.Contains(bare, "demo-anchor.md") {
		t.Fatalf("sectionless project got an anchor clause: %q", bare)
	}
	preamble, ok := strings.CutSuffix(anchored, bare)
	if !ok || !strings.Contains(preamble, strings.TrimRight(declaredClause, ", ")) {
		t.Fatalf("declared anchor must be a preamble ahead of the bare edit instruction: %q", anchored)
	}
}

func TestImplementReviewStructuredWrappers(t *testing.T) {
	t.Parallel()

	for _, partition := range []string{"correctness", "fit", "test"} {
		t.Run(partition, func(t *testing.T) {
			review := implementReviewInstruction(implementTodoVerdict{ReviewAlloc: "partitioned: " + partition})
			if !strings.Contains(review, "`code-review-"+partition+"`") {
				t.Fatalf("partition lost its structured wrapper: %q", review)
			}
			if strings.Contains(review, "`code-reviewer`") {
				t.Fatalf("flat include became a delegated wrapper: %q", review)
			}
		})
	}
	review := implementReviewInstruction(implementTodoVerdict{ReviewAlloc: "single"})
	if !strings.Contains(review, "`reviewer`") || strings.Contains(review, "code-review-") {
		t.Fatalf("single review lost its full-scope wrapper: %q", review)
	}
}

func TestDeriveImplementTodoInstructionsPartitionedReview(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "continue", CurrentBranch: "implement/demo"},
		ReviewAlloc: "partitioned: correctness, test",
		NeedReview:  true,
	})
	review := requireInstruction(t, todoByKey(t, got, "review"))
	for _, want := range []string{"`code-review-correctness`", "`code-review-test`", "agent.spawn_playbook", "playbook.render"} {
		if !strings.Contains(review, want) {
			t.Fatalf("partitioned review instruction missing %q: %q", want, review)
		}
	}
	if strings.Contains(review, "code-review-fit") {
		t.Fatalf("review instruction mentioned unselected fit partition: %q", review)
	}
	for _, want := range implementReviewRoundWants() {
		if !strings.Contains(review, want) {
			t.Fatalf("partitioned review instruction missing %q: %q", want, review)
		}
	}
	if strings.Contains(review, "code-review-lite") {
		t.Fatalf("partitioned review instruction carries the lite wrapper: %q", review)
	}
}

// implementReviewRoundWants lists the protocol tokens every two-round (non-lite)
// review allocation carries: the decline/deferral report field, the Round 2
// branch absent from lite, and the deferral field Round 2 reviewers parse.
func implementReviewRoundWants() []string {
	return []string{"unresolved:", "Round 2", "Accepted dispositions"}
}

func TestDeriveImplementTodoInstructionsBarePartitionedReviewFallback(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "continue", CurrentBranch: "implement/demo"},
		ReviewAlloc: "partitioned",
		NeedReview:  true,
	})
	review := requireInstruction(t, todoByKey(t, got, "review"))
	// The bare alloc reaches neither the named-partition nor the single branch.
	for _, forbidden := range []string{"code-review-", "`reviewer`"} {
		if strings.Contains(review, forbidden) {
			t.Fatalf("bare partitioned alloc did not reach the fallback review instruction (carries %q): %q", forbidden, review)
		}
	}
	for _, want := range implementReviewRoundWants() {
		if !strings.Contains(review, want) {
			t.Fatalf("fallback review instruction missing %q: %q", want, review)
		}
	}
	if strings.Contains(review, "code-review-lite") {
		t.Fatalf("fallback review instruction carries the lite wrapper: %q", review)
	}
}

// TestDeriveImplementTodoInstructionsFinalGate pins what is left of the
// documentation surface after the write-time doc pass was retired: no doc todo
// is installed, while the final gate still carries an instruction.
func TestDeriveImplementTodoInstructionsFinalGate(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "continue", CurrentBranch: "implement/demo"},
		ReviewAlloc: "single",
		NeedReview:  true,
	})
	for _, key := range []string{"doc-pre-pass", "doc-commit-gate", "doc-closeout"} {
		if idx := indexOfTodo(got, key); idx >= 0 {
			t.Fatalf("no doc todo may be installed, found %s: %v", key, keysOf(got))
		}
	}
	requireInstruction(t, todoByKey(t, got, "final-action-gate"))
}

// Both todo paths hand the merge_confirm signal to the lead, selecting skip
// only when it is explicitly configured.
func TestDeriveImplementTodoInstructionsMergeConfirmSkip(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		mergeConfirm string
		want         string
		other        string
	}{
		{"skip", "skip", "merge_confirm: skip", "merge_confirm: ask"},
		{"ask", "ask", "merge_confirm: ask", "merge_confirm: skip"},
		{"absent", "", "merge_confirm: ask", "merge_confirm: skip"},
	} {
		for _, action := range []string{"continue", "create"} {
			verdict := deriveImplementTodosFromVerdict(implementTodoVerdict{
				Delegation:  "delegated",
				BranchPlan:  implementBranchPlan{Action: action, CurrentBranch: "implement/demo", MergeConfirm: tc.mergeConfirm},
				ReviewAlloc: "single",
				NeedReview:  true,
			})
			for _, key := range []string{"final-action-gate", "merge"} {
				instruction := requireInstruction(t, todoByKey(t, verdict, key))
				if !strings.Contains(instruction, tc.want) || strings.Contains(instruction, tc.other) {
					t.Fatalf("[mergeConfirm=%s action=%s] %s instruction must carry only %q: %q", tc.name, action, key, tc.want, instruction)
				}
			}
		}
	}
}

// The recreate branch action installs a safe-delete route step for the
// fully-landed leftover and then proceeds to the normal edit step.
func TestDeriveImplementTodoInstructionsRecreate(t *testing.T) {
	t.Parallel()

	plan := implementBranchPlan{Action: "recreate", CurrentBranch: "develop", TargetBranch: "impl/develop/leftover", MergeTarget: "develop", MergeConfirm: "ask"}
	verdict := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  plan,
		ReviewAlloc: "single",
		NeedReview:  true,
	})
	route := requireInstruction(t, todoByKey(t, verdict, "route"))
	for _, want := range []string{"git branch -d", "impl/develop/leftover"} {
		if !strings.Contains(route, want) {
			t.Fatalf("recreate route instruction missing %q: %q", want, route)
		}
	}
	// recreate is a non-stop action: the worker proceeds to the same edit step
	// as a plain continue.
	edit := requireInstruction(t, todoByKey(t, verdict, "edit"))
	plan.Action = "continue"
	if want := implementEditInstruction(implementTodoVerdict{BranchPlan: plan}); edit != want {
		t.Fatalf("recreate must proceed to the normal edit step: got %q, want %q", edit, want)
	}
}

func TestDeriveImplementTodoInstructionsBranchStop(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "stop", Reason: "merge target required while already on an implementation branch"},
		ReviewAlloc: "partitioned: correctness, fit, test",
		NeedReview:  true,
	})
	normal := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "continue", CurrentBranch: "impl/demo/demo"},
		ReviewAlloc: "partitioned: correctness, fit, test",
		NeedReview:  true,
	})
	for _, key := range []string{"route", "edit", "review", "final-action-gate", "merge"} {
		instruction := requireInstruction(t, todoByKey(t, got, key))
		if strings.Contains(instruction, requireInstruction(t, todoByKey(t, normal, key))) {
			t.Fatalf("%s stop instruction embeds the continue instruction: %q", key, instruction)
		}
		if !strings.Contains(instruction, "merge target required") {
			t.Fatalf("%s stop instruction did not include blocker: %q", key, instruction)
		}
		for _, forbidden := range []string{"code-review-", "merge_confirm:"} {
			if strings.Contains(instruction, forbidden) {
				t.Fatalf("%s stop instruction carries non-stop token %q: %q", key, forbidden, instruction)
			}
		}
	}
}

// TestDeriveImplementTodoInstructionsLiteReview pins the lite allocation's
// installed review todo: its own title and wrappers, and none of the two-round
// or full-wrapper tokens an unknown allocation would otherwise fall into.
func TestDeriveImplementTodoInstructionsLiteReview(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "continue", CurrentBranch: "implement/demo"},
		ReviewAlloc: "lite",
		NeedReview:  true,
	})
	item := todoByKey(t, got, "review")
	if !strings.Contains(item.Title, "lite") {
		t.Fatalf("lite review title = %q, want the lite allocation mode", item.Title)
	}
	review := requireInstruction(t, item)
	for _, want := range []string{"`review-router:small`", "`routed_skip`", "`review.receipt`", "`code-review-lite`", "`code-review-performance:medium`", "`selective`", "`full`", "unresolved:", "review.stamp"} {
		if !strings.Contains(review, want) {
			t.Fatalf("lite review instruction missing %q: %q", want, review)
		}
	}
	for _, forbidden := range []string{"`reviewer`", "review-scope", "ws/review.receipt", "T3/T4"} {
		if strings.Contains(review, forbidden) {
			t.Fatalf("lite review instruction carries %q: %q", forbidden, review)
		}
	}
}

// Ticket closure is recorded before the merge_confirm handoff.
func TestImplementFinalGateRecordsBeforeHandoff(t *testing.T) {
	t.Parallel()

	gate := implementFinalActionInstruction(implementTodoVerdict{BranchPlan: implementBranchPlan{Action: "continue"}})
	result := strings.Index(gate, "### Result")
	closeAt := strings.Index(gate, "tickets.close")
	handoff := strings.Index(gate, "merge_confirm:")
	if result < 0 || closeAt < 0 || handoff < 0 || result >= closeAt || closeAt >= handoff {
		t.Fatalf("record and close must precede the merge_confirm handoff: %s", gate)
	}
}

func TestImplementReviewCarriesTierAndEscalationTokens(t *testing.T) {
	t.Parallel()

	signal := reviewEscalationSignalForTest(t)
	for _, alloc := range []string{"lite", "single", "partitioned: correctness, fit, test", "partitioned"} {
		text := implementReviewInstruction(implementTodoVerdict{ReviewAlloc: alloc})
		requireNoRetiredReviewRoles(t, alloc, text)
		for _, want := range []string{"Reviewer tier:", "omitted:", signal, "escalated_lenses:", "Escalated lenses:"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %q: %s", alloc, want, text)
			}
		}
		if alloc == "lite" {
			for _, want := range []string{"review-router:small", "code-review-lite", "code-review-performance:medium", "selective", "full"} {
				if !strings.Contains(text, want) {
					t.Errorf("%s missing %q: %s", alloc, want, text)
				}
			}
			continue
		}
		if strings.Contains(text, "code-review-lite") {
			t.Errorf("%s carries lite wrapper token: %s", alloc, text)
		}
		if !strings.Contains(text, "Round 2") {
			t.Errorf("%s missing two-round token: %s", alloc, text)
		}
	}
}

func TestImplementReviewInstructionForbidsReviewStamp(t *testing.T) {
	t.Parallel()

	for _, alloc := range []string{"lite", "single", "partitioned: correctness, test", "partitioned"} {
		t.Run(alloc, func(t *testing.T) {
			todos := deriveImplementTodosFromVerdict(implementTodoVerdict{
				Delegation:  "delegated",
				BranchPlan:  implementBranchPlan{Action: "continue", CurrentBranch: "impl/demo/demo"},
				ReviewAlloc: alloc,
				NeedReview:  true,
			})
			review := requireInstruction(t, todoByKey(t, todos, "review"))
			if !strings.Contains(review, "review.stamp") {
				t.Fatalf("%s review instruction missing review.stamp prohibition: %q", alloc, review)
			}
		})
	}
}

func TestImplementMissingFactsBlocksEdit(t *testing.T) {
	t.Parallel()

	ready := implementEditInstruction(implementTodoVerdict{BranchPlan: implementBranchPlan{Action: "continue"}})
	for _, status := range []string{"absent", "unreadable"} {
		text := implementEditInstruction(implementTodoVerdict{RouteFactsStatus: status, BranchPlan: implementBranchPlan{Action: "continue"}})
		if text == ready || !strings.Contains(text, "blocked") {
			t.Fatalf("route facts %s must block the edit step: %q", status, text)
		}
	}
}

func TestImplementFinalGateAdHocOmitsTicketClosure(t *testing.T) {
	t.Parallel()

	for _, needReview := range []bool{false, true} {
		todos := deriveImplementTodosFromVerdict(implementTodoVerdict{
			RouteFactsStatus: "ad-hoc",
			BranchPlan:       implementBranchPlan{Action: "continue", MergeConfirm: "ask"},
			NeedReview:       needReview,
		})
		gate := requireInstruction(t, todoByKey(t, todos, "final-action-gate"))
		for _, forbidden := range []string{"### Result", "tickets.close"} {
			if strings.Contains(gate, forbidden) {
				t.Errorf("ad-hoc final gate contains ticket instruction %q: %s", forbidden, gate)
			}
		}
		if !strings.Contains(gate, "merge_confirm: ask") {
			t.Errorf("ad-hoc final gate lacks merge_confirm: ask: %s", gate)
		}
		// Only a skipped review records its skip under omitted:.
		if strings.Contains(gate, "omitted:") != !needReview {
			t.Errorf("needReview=%v final gate omitted: presence mismatch: %s", needReview, gate)
		}
	}
}

// Verify review_phase=full uses the direct 4-lens :large fast-path (no
// review-scope lead pause) while review_phase=lite dispatches review-router:small.
func TestImplementReviewFullFastPathAndLiteRouter(t *testing.T) {
	signal := reviewEscalationSignalForTest(t)
	full := implementReviewInstruction(implementTodoVerdict{
		ReviewPhase: "full", ReviewOverride: "auto",
		ReviewAlloc: "partitioned: correctness, fit, test, performance",
	})
	requireNoRetiredReviewRoles(t, "full", full)
	if strings.Contains(full, "review-scope") {
		t.Fatalf("full fast-path must retire review-scope pause: %s", full)
	}
	for _, token := range []string{"code-review-correctness", "code-review-fit", "code-review-test", "code-review-performance", "Round 2", signal, "Reviewer tier:", "escalated_lenses:", "Escalated lenses:", "review.stamp"} {
		if !strings.Contains(full, token) {
			t.Fatalf("full missing %q: %s", token, full)
		}
	}
	if strings.Contains(full, "code-review-lite") {
		t.Fatal(full)
	}

	lite := implementReviewInstruction(implementTodoVerdict{
		ReviewPhase: "lite", ReviewOverride: "auto",
		ReviewAlloc: implementReviewAllocLite,
	})
	requireNoRetiredReviewRoles(t, "lite", lite)
	if strings.Contains(lite, "review-scope") {
		t.Fatalf("lite router path must not contain review-scope: %s", lite)
	}
	for _, token := range []string{"review-router:small", "routed_skip", "review.receipt", "code-review-lite", "code-review-performance:medium", "selective", "full", "unresolved:", signal, "Reviewer tier:", "escalated_lenses:", "Escalated lenses:", "review.stamp", "durable storage", "cross-version compatibility", "auth, credentials", "public API/wire/protocol", "destructive operations"} {
		if !strings.Contains(lite, token) {
			t.Fatalf("lite missing %q: %s", token, lite)
		}
	}
	for _, forbidden := range []string{"ws/review.receipt", "T3/T4"} {
		if strings.Contains(lite, forbidden) {
			t.Fatalf("lite carries forbidden %q: %s", forbidden, lite)
		}
	}
}
