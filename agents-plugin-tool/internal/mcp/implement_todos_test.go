package mcp

import (
	"strings"
	"testing"
)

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

func TestDeriveImplementTodosFromVerdictTitles(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		ReviewAlloc: "single",
		NeedReview:  true,
	})
	wantTitles := map[string]string{
		"edit":   "Edit",
		"review": "Review (single)",
	}
	for _, item := range got {
		if want, ok := wantTitles[item.Key]; ok && item.Title != want {
			t.Fatalf("%s title = %q, want %q", item.Key, item.Title, want)
		}
	}
}

// The static worker include supplies impl-playbook; only project-declared anchor reads stay dynamic.
func TestDeriveImplementTodoInstructionsEditGuardrails(t *testing.T) {
	t.Parallel()

	const declaredClause = "read ai-docs/tickets/idea/demo-anchor.md when target touches plugin architecture, adapter boundaries, "
	for _, clause := range []string{"", declaredClause} {
		got := deriveImplementTodosFromVerdict(implementTodoVerdict{
			BranchPlan:          implementBranchPlan{Action: "continue", CurrentBranch: "impl/demo/demo"},
			BindingAnchorClause: clause,
		})
		edit := requireInstruction(t, todoByKey(t, got, "edit"))
		if indexOfTodo(got, "prep") >= 0 || strings.Contains(edit, `infra.read("impl-playbook")`) {
			t.Fatalf("static implementation playbook still has a dynamic read: %q", edit)
		}
		if clause == "" {
			if !strings.HasPrefix(edit, "Apply the source edits") {
				t.Fatalf("sectionless project got an anchor preamble: %q", edit)
			}
		} else if !strings.HasPrefix(edit, "Before edits or dispatch, "+strings.TrimRight(clause, ", ")+". Apply the source edits") {
			t.Fatalf("declared anchor missing before edits: %q", edit)
		}
	}
}

func TestImplementReviewStructuredWrappers(t *testing.T) {
	t.Parallel()

	for _, partition := range []string{"correctness", "fit", "test"} {
		t.Run(partition, func(t *testing.T) {
			review := implementReviewInstruction(implementTodoVerdict{ReviewAlloc: "partitioned: " + partition})
			if !strings.Contains(review, partition+" (`code-review-"+partition+"`)") {
				t.Fatalf("partition lost its structured wrapper: %q", review)
			}
			if strings.Contains(review, "`code-reviewer`") {
				t.Fatalf("flat include became a delegated wrapper: %q", review)
			}
		})
	}
	review := implementReviewInstruction(implementTodoVerdict{ReviewAlloc: "single"})
	if !strings.Contains(review, "Run `reviewer`") || strings.Contains(review, "code-review-") {
		t.Fatalf("single review lost its full-scope wrapper: %q", review)
	}
}

func TestImplementReviewInstructionReviewerOwnsArtifact(t *testing.T) {
	t.Parallel()

	for _, alloc := range []string{"partitioned: correctness, test", "lite", "single", "full"} {
		t.Run(alloc, func(t *testing.T) {
			review := implementReviewInstruction(implementTodoVerdict{ReviewAlloc: alloc})
			for _, want := range []string{
				"Do not pre-generate artifact paths",
				"each reviewer writes under its own session",
				"returns the path to read",
			} {
				if !strings.Contains(review, want) {
					t.Fatalf("review instruction for %q missing %q: %q", alloc, want, review)
				}
			}
			for _, forbidden := range []string{"a generated findings path", "generated review paths"} {
				if strings.Contains(review, forbidden) {
					t.Fatalf("review instruction for %q retained %q: %q", alloc, forbidden, review)
				}
			}
		})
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
	if !strings.Contains(review, "Dispatch correctness (`code-review-correctness`) and test (`code-review-test`) reviewers in parallel at large") {
		t.Fatalf("review instruction missing selected partitions: %q", review)
	}
	if !strings.Contains(review, "Use fresh read-only reviewers via agent.spawn_playbook when advertised") || !strings.Contains(review, "otherwise playbook.render and your spawn idiom") {
		t.Fatalf("review instruction missing named template guidance: %q", review)
	}
	if strings.Contains(review, "code-review-fit") {
		t.Fatalf("review instruction mentioned unselected fit partition: %q", review)
	}
	for _, want := range implementReviewRoundWants() {
		if !strings.Contains(review, want) {
			t.Fatalf("partitioned review instruction missing %q: %q", want, review)
		}
	}
	for _, forbidden := range implementReviewRoundForbidden() {
		if strings.Contains(review, forbidden) {
			t.Fatalf("partitioned review instruction retained superseded relay/elevation wording %q: %q", forbidden, review)
		}
	}
}

// All full review allocations share repair ownership, bounded rounds, and scoped regression review.
func implementReviewRoundWants() []string {
	return []string{
		"Critical", "Important", "unresolved:", "file:line",
		"in-envelope", "surrounding-code", "lead", "Minor",
		"At most two rounds", "Round 2", "fresh reviewer",
		"Accepted dispositions", "<prior-sha>..<head>", "blocked / retry",
	}
}

// implementReviewRoundForbidden pins the superseded relay/elevation vocabulary
// out of existence on every review-dispatching path. The two-round worker-owned
// model retires the relay delegate, the disposition-marker vocabulary, the
// bounded multi-round Critical branch, and the ceiling elevation, plus the
// still-older review-adjudicator arbitration terms.
func implementReviewRoundForbidden() []string {
	return []string{
		"implementer-relay",
		"implementer-elevated",
		"Critical exception",
		"review #2",
		"review #3",
		"relay #1",
		"unconditionally elevate",
		"disposition marker",
		"[won't fix: <reason>]",
		"review-adjudicator",
		"[maintained]",
		"Adjudicate at most once per relay slot",
		"Capacity:",
		"Root-cause:",
		"Elevated inputs:",
		"Precedence:",
	}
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
	if !strings.Contains(review, "Dispatch the selected reviewers") {
		t.Fatalf("bare partitioned alloc did not reach the fallback review instruction: %q", review)
	}
	for _, want := range implementReviewRoundWants() {
		if !strings.Contains(review, want) {
			t.Fatalf("fallback review instruction missing %q: %q", want, review)
		}
	}
	for _, forbidden := range implementReviewRoundForbidden() {
		if strings.Contains(review, forbidden) {
			t.Fatalf("fallback review instruction retained superseded relay/elevation wording %q: %q", forbidden, review)
		}
	}
}

// TestDeriveImplementTodoInstructionsFinalGate pins what is left of the
// documentation surface after the write-time doc pass was retired: no doc todo
// is installed, and the final gate carries the verification guidance with no
// clause promising a documentation closeout the skeleton can no longer run.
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
	finalAction := requireInstruction(t, todoByKey(t, got, "final-action-gate"))
	for _, want := range []string{"impl-playbook unchanged-input verification rule", "documentation-only commits run affected checks", "Verify the review is resolved"} {
		if !strings.Contains(finalAction, want) {
			t.Fatalf("final-action-gate instruction missing reusable verification guidance %q: %q", want, finalAction)
		}
	}
	for _, forbidden := range []string{"documentation closeout", "documentation policy"} {
		if strings.Contains(finalAction, forbidden) {
			t.Fatalf("final-action-gate instruction still promises %q, but no documentation todo is installed: %q", forbidden, finalAction)
		}
	}
}

// Both todo paths prohibit worker merging and hand the confirmation signal
// to the lead, including when skip is explicitly selected.
func TestDeriveImplementTodoInstructionsMergeConfirmSkip(t *testing.T) {
	t.Parallel()

	for _, action := range []string{"continue", "create"} {
		skip := deriveImplementTodosFromVerdict(implementTodoVerdict{
			Delegation:  "delegated",
			BranchPlan:  implementBranchPlan{Action: action, CurrentBranch: "goal/drain-example", MergeConfirm: "skip"},
			ReviewAlloc: "single",
			NeedReview:  true,
		})
		finalAction := requireInstruction(t, todoByKey(t, skip, "final-action-gate"))
		if !strings.Contains(finalAction, "Complete the merge todo to verify the retained-branch handoff without merging from the worker") {
			t.Fatalf("[action=%s] final-action-gate instruction should default to no-merge: %q", action, finalAction)
		}
		if !strings.Contains(finalAction, "merge_confirm: skip") {
			t.Fatalf("[action=%s] final-action-gate instruction with merge_confirm=skip should describe the explicit-merge no-approval path: %q", action, finalAction)
		}
		merge := requireInstruction(t, todoByKey(t, skip, "merge"))
		if strings.Contains(merge, "After user approval") {
			t.Fatalf("[action=%s] merge instruction with merge_confirm=skip should not require approval when a merge is chosen: %q", action, merge)
		}
		if !strings.Contains(merge, "the lead auto-calls git.merge") {
			t.Fatalf("[action=%s] merge instruction with merge_confirm=skip missing explicit-merge no-approval guidance: %q", action, merge)
		}
		if !strings.Contains(merge, "Do not merge from the worker") {
			t.Fatalf("[action=%s] merge instruction should be opt-in with no-merge default stated: %q", action, merge)
		}
	}

	for _, tc := range []struct {
		name         string
		mergeConfirm string
	}{
		{"ask", "ask"},
		{"absent", ""},
	} {
		for _, action := range []string{"continue", "create"} {
			verdict := deriveImplementTodosFromVerdict(implementTodoVerdict{
				Delegation:  "delegated",
				BranchPlan:  implementBranchPlan{Action: action, CurrentBranch: "implement/demo", MergeConfirm: tc.mergeConfirm},
				ReviewAlloc: "single",
				NeedReview:  true,
			})
			finalAction := requireInstruction(t, todoByKey(t, verdict, "final-action-gate"))
			if !strings.Contains(finalAction, "Complete the merge todo to verify the retained-branch handoff without merging from the worker") {
				t.Fatalf("[mergeConfirm=%s action=%s] final-action-gate instruction should default to no-merge: %q", tc.name, action, finalAction)
			}
			if !strings.Contains(finalAction, "merge_confirm: ask") {
				t.Fatalf("[mergeConfirm=%s action=%s] final-action-gate instruction should still require approval for an explicitly chosen merge: %q", tc.name, action, finalAction)
			}
			merge := requireInstruction(t, todoByKey(t, verdict, "merge"))
			if !strings.Contains(merge, "the lead surfaces the report for user approval before calling git.merge") {
				t.Fatalf("[mergeConfirm=%s action=%s] merge instruction with merge_confirm=%s should still require approval when a merge is chosen: %q", tc.name, action, tc.mergeConfirm, merge)
			}
			if !strings.Contains(merge, "Do not merge from the worker") {
				t.Fatalf("[mergeConfirm=%s action=%s] merge instruction should state no-merge as the default outcome: %q", tc.name, action, merge)
			}
		}
	}
}

// The recreate branch action installs a worker-facing route instruction that
// deletes the fully-landed leftover before creating, and never promises a plain
// create-over that a raw `git switch -c` would fail on.
func TestDeriveImplementTodoInstructionsRecreate(t *testing.T) {
	t.Parallel()

	verdict := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "recreate", CurrentBranch: "develop", TargetBranch: "impl/develop/leftover", MergeTarget: "develop", MergeConfirm: "ask"},
		ReviewAlloc: "single",
		NeedReview:  true,
	})
	route := requireInstruction(t, todoByKey(t, verdict, "route"))
	for _, want := range []string{"Delete the leftover", "git branch -d", "impl/develop/leftover", "do not call route.resolve_implement again"} {
		if !strings.Contains(route, want) {
			t.Fatalf("recreate route instruction missing %q: %q", want, route)
		}
	}
	// recreate is a non-stop action: the worker proceeds to edits.
	edit := requireInstruction(t, todoByKey(t, verdict, "edit"))
	if strings.Contains(edit, "Do not start source edits") {
		t.Fatalf("recreate must proceed to edits, not block them: %q", edit)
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
	for _, key := range []string{"route", "edit", "review", "final-action-gate", "merge"} {
		instruction := requireInstruction(t, todoByKey(t, got, key))
		if !strings.Contains(instruction, "merge target required") {
			t.Fatalf("%s stop instruction did not include blocker: %q", key, instruction)
		}
		for _, forbidden := range []string{"Dispatch the delegated implementer", "Apply the source edits", "path.generate", "plan-populator-survey", "Verify source, tests"} {
			if strings.Contains(instruction, forbidden) {
				t.Fatalf("%s stop instruction implies unreachable work via %q: %q", key, forbidden, instruction)
			}
		}
	}
}

// TestDeriveImplementTodoInstructionsCriticalStop pins the Critical terminal at
// the generation source (independent of allocation shape, since the clause is
// shared): an unresolved Critical after round two is a stop reported to the
// lead, matching the shipped ticket-worker stop (e). The superseded bounded
// multi-round Critical branch and its ceiling elevation must be gone.
func TestDeriveImplementTodoInstructionsCriticalStop(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "continue", CurrentBranch: "implement/demo"},
		ReviewAlloc: "single",
		NeedReview:  true,
	})
	review := requireInstruction(t, todoByKey(t, got, "review"))
	for _, want := range implementReviewRoundWants() {
		if !strings.Contains(review, want) {
			t.Fatalf("Critical-stop review instruction missing %q: %q", want, review)
		}
	}
	// The two-round stop replaces the bounded multi-round Critical branch and
	// its ceiling elevation outright: no relay delegate, no third round, and no
	// elevation to a heavier worker.
	for _, forbidden := range implementReviewRoundForbidden() {
		if strings.Contains(review, forbidden) {
			t.Fatalf("Critical-stop review instruction retained superseded relay/elevation wording %q: %q", forbidden, review)
		}
	}
}

// TestDeriveImplementTodoInstructionsLiteReview pins the lite allocation's
// installed review todo: its own title and wrapper, the shared fix-ownership
// clause, the one-pass rule with no re-review, the unfixable-Critical stop, and
// the unfixed-Important unresolved line — and none of the two-round protocol,
// which an unknown allocation would otherwise fall into.
func TestDeriveImplementTodoInstructionsLiteReview(t *testing.T) {
	t.Parallel()

	got := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:  "delegated",
		BranchPlan:  implementBranchPlan{Action: "continue", CurrentBranch: "implement/demo"},
		ReviewAlloc: "lite",
		NeedReview:  true,
	})
	item := todoByKey(t, got, "review")
	if item.Title != "Review (lite)" {
		t.Fatalf("lite review title = %q, want %q", item.Title, "Review (lite)")
	}
	review := requireInstruction(t, item)
	for _, want := range []string{
		"Run `code-review-lite` for correctness/test integrity",
		"plus `code-review-performance:medium` in parallel unless the diff has no runtime code or assets",
		"docs, tickets, localization tables, or static notes only",
		"in-envelope",
		"One pass, no re-review",
		"blocked / retry",
		"unresolved:",
		"Do not call review.stamp on impl/* branches; stamping is lead-only on the configured review track.",
	} {
		if !strings.Contains(review, want) {
			t.Fatalf("lite review instruction missing %q: %q", want, review)
		}
	}
	for _, forbidden := range append([]string{"two rounds", "round two", "Run `reviewer`", "code-review-correctness", "code-review-fit", "code-review-test"}, implementReviewRoundForbidden()...) {
		if strings.Contains(review, forbidden) {
			t.Fatalf("lite review instruction carries %q: %q", forbidden, review)
		}
	}
}

func TestImplementFinalGateRecordsBeforeHandoff(t *testing.T) {
	t.Parallel()

	gate := implementFinalActionInstruction(implementTodoVerdict{BranchPlan: implementBranchPlan{Action: "continue"}})
	if !strings.HasPrefix(gate, "Record and commit ### Result (<short-hash>) - YYYY-MM-DD") {
		t.Fatalf("record must precede handoff: %s", gate)
	}
	for _, want := range []string{"Only when every phase has a ### Result", "tickets.close", "commit the closure", "Complete the merge todo", "then write the terminal report"} {
		if !strings.Contains(gate, want) {
			t.Errorf("final gate missing %q: %s", want, gate)
		}
	}
	if strings.Contains(gate, "the worker ends at the report") {
		t.Fatal("premature terminal instruction")
	}
}

func TestImplementReviewCarriesRangeAndTierCeiling(t *testing.T) {
	t.Parallel()

	const escalationSignal = "`escalation: uncapped large review-handler required — <boundary; file:line evidence>`"
	for _, alloc := range []string{"lite", "single", "partitioned: correctness, fit, test", "partitioned"} {
		text := implementReviewInstruction(implementTodoVerdict{ReviewAlloc: alloc})
		for _, want := range []string{
			"commit range <base>..<head>",
			"Reviewer tier: <size>",
			"clamp its :<size> to your own tier",
			"record the downgrade under omitted:",
			"bounded repair leaves",
			"clamping does not introduce a scope-selection round",
			"Only eligible medium-tier executions",
			"reviewers downscoped from a nominal large tier",
			"the lite allocation",
			"medium-native lenses and large runs do not",
			escalationSignal,
			"including clean artifacts",
			"relay any emitted line verbatim",
			"escalated_lenses:",
			"`all` for a lite-origin signal",
			"emitting lens name(s)",
			"`correctness`, `performance`, or `correctness, performance`",
			"medium-clamped full signal",
			"Escalated lenses:",
			"uncapped large review-handler branch review",
			"obtain clearance before merge",
			"uncapped four-`:large` lens clearance",
			"only the flagged lens(es)",
			"exact final candidate range",
			"a lite or tier-clamped review is not clearance",
			"do not redispatch once that required clearance covers the exact final candidate range",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %q: %s", alloc, want, text)
			}
		}
		for _, forbidden := range []string{"Every lite or full reviewer"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s retained over-broad escalation scope %q: %s", alloc, forbidden, text)
			}
		}
		if alloc == "lite" {
			for _, forbidden := range []string{"code-review-correctness", "code-review-fit", "code-review-test"} {
				if strings.Contains(text, forbidden) {
					t.Errorf("%s carries wrapper token %q: %s", alloc, forbidden, text)
				}
			}
		} else if strings.Contains(text, "code-review-lite") {
			t.Errorf("%s carries lite wrapper token: %s", alloc, text)
		}
		if alloc != "lite" {
			for _, want := range []string{"Round 1", "findings", "repair range <prior-sha>..<head>"} {
				if !strings.Contains(text, want) {
					t.Errorf("%s missing %q", alloc, want)
				}
			}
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
			if !strings.Contains(review, "Do not call review.stamp on impl/* branches; stamping is lead-only on the configured review track.") {
				t.Fatalf("%s review instruction missing review.stamp prohibition: %q", alloc, review)
			}
		})
	}
}

func TestImplementMissingFactsBlocksEdit(t *testing.T) {
	t.Parallel()

	for _, status := range []string{"absent", "unreadable"} {
		text := implementEditInstruction(implementTodoVerdict{RouteFactsStatus: status, BranchPlan: implementBranchPlan{Action: "continue"}})
		if text != "Do not start source edits: route facts are missing; report blocked / revise." {
			t.Fatal(text)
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
		for _, forbidden := range []string{"### Result", "tickets.close", "commit the closure"} {
			if strings.Contains(gate, forbidden) {
				t.Errorf("ad-hoc final gate contains ticket instruction %q: %s", forbidden, gate)
			}
		}
		for _, want := range []string{"unchanged-input verification", "Complete the merge todo", "terminal report", "merge_confirm: ask"} {
			if !strings.Contains(gate, want) {
				t.Errorf("ad-hoc final gate lacks %q: %s", want, gate)
			}
		}
	}
}

// Check each lead reply independently so full's protocol cannot satisfy lite.
func TestImplementReviewScopeReplyOptions(t *testing.T) {
	const escalationSignal = "`escalation: uncapped large review-handler required — <boundary; file:line evidence>`"
	review := implementReviewInstruction(implementTodoVerdict{
		ReviewPhase: "full", ReviewOverride: "auto",
		ReviewAlloc: "partitioned: correctness, fit, test, performance",
	})
	if !strings.Contains(review, "review-scope") {
		t.Fatal(review)
	}
	_, options, ok := strings.Cut(review, "\nskip: ")
	if !ok {
		t.Fatal(review)
	}
	skip, options, ok := strings.Cut(options, "\nlite: ")
	if !ok {
		t.Fatal(review)
	}
	lite, full, ok := strings.Cut(options, "\nfull: ")
	if !ok {
		t.Fatal(review)
	}
	if !strings.Contains(skip, "omitted:") || strings.Contains(skip, "code-review-") || strings.Contains(skip, "escalation:") || strings.Contains(skip, "review-handler") {
		t.Fatal(skip)
	}
	for _, token := range []string{"code-review-lite", "code-review-performance:medium", "runtime code or assets", "One pass, no re-review", "unresolved:", escalationSignal, "Reviewer tier: <size>", "Only eligible medium-tier executions", "medium-native lenses and large runs do not", "escalated_lenses:", "`all` for a lite-origin signal", "Escalated lenses:", "uncapped four-`:large` lens clearance", "flagged lens(es)", "exact final candidate range", "do not redispatch", "including clean artifacts", "relay any emitted line verbatim", "clamping does not introduce a scope-selection round"} {
		if !strings.Contains(lite, token) {
			t.Fatalf("lite missing %q: %s", token, lite)
		}
	}
	for _, token := range []string{"code-review-correctness", "code-review-fit", "code-review-test", "code-review-performance", "At most two rounds", "blocked / retry", escalationSignal, "Reviewer tier: <size>", "Only eligible medium-tier executions", "medium-native lenses and large runs do not", "escalated_lenses:", "emitting lens name(s)", "Escalated lenses:", "uncapped four-`:large` lens clearance", "flagged lens(es)", "exact final candidate range", "do not redispatch", "including clean artifacts", "relay any emitted line verbatim", "clamping does not introduce a scope-selection round"} {
		if !strings.Contains(full, token) {
			t.Fatalf("full missing %q: %s", token, full)
		}
	}
	if strings.Contains(lite, "At most two rounds") {
		t.Fatal(lite)
	}
	for _, option := range []string{skip, lite} {
		for _, forbidden := range []string{"Round 2", "code-review-correctness", "code-review-fit", "code-review-test"} {
			if strings.Contains(option, forbidden) {
				t.Fatalf("option carries %q: %s", forbidden, option)
			}
		}
	}
	if strings.Contains(full, "code-review-lite") {
		t.Fatal(full)
	}

	for _, option := range []string{skip, lite, full} {
		if !strings.Contains(option, "Do not call review.stamp") {
			t.Fatal(option)
		}
	}
}
