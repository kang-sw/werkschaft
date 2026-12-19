package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsreview"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// session_state.go implements the session state machine layered onto the
// per-session record store (session_auth.go): the agenda namespace (freeform
// session-level blobs) and the todos namespace (ordered step-level checklist).
//
// All disk persistence goes through the session key store's part files
// (session_layout.go): the agenda lives in agenda.json and the todo list in
// todos.json, each written atomically, so an agenda write never rewrites the
// todos and neither rewrites the whiteboard. The pure list logic here is kept
// free of disk I/O so it can be table-tested without the server or filesystem.

// todoStatus is the lifecycle state of a single todo item. Unknown values are
// rejected at the parsing boundary (parseTodoStatus) so the stored list never
// holds an unrenderable status.
type todoStatus string

const (
	todoPending todoStatus = "pending"
	todoWip     todoStatus = "wip"
	todoDone    todoStatus = "done"
	todoDefer   todoStatus = "defer"

	todoInstructionPreviewRunes = 60
)

// todoItem is one ordered checklist entry. Identity is the caller-provided key,
// unique within the active list; the title is human-facing text. Instruction is
// optional focused runbook prose for the item; old records without it unmarshal
// with nil and remain compatible.
type todoItem struct {
	Key         string     `json:"key"`
	Title       string     `json:"title"`
	Status      todoStatus `json:"status"`
	Instruction *string    `json:"instruction,omitempty"`
}

type todoReadPayload struct {
	Key         string     `json:"key"`
	Title       string     `json:"title"`
	Status      todoStatus `json:"status"`
	Instruction *string    `json:"instruction"`
}

// parseTodoStatus validates a caller-supplied status string. An empty string
// defaults to pending so append/insert callers may omit it.
func parseTodoStatus(raw string) (todoStatus, error) {
	switch todoStatus(raw) {
	case todoPending, todoWip, todoDone, todoDefer:
		return todoStatus(raw), nil
	case "":
		return todoPending, nil
	default:
		return "", fmt.Errorf("invalid status %q: want one of pending, wip, done, defer", raw)
	}
}

// todoMarker maps a status to its rendering marker prefix.
func todoMarker(status todoStatus) string {
	switch status {
	case todoWip:
		return "- [~]"
	case todoDone:
		return "- [x]"
	case todoDefer:
		return "- [>]"
	default: // pending and any unexpected value render as pending
		return "- [ ]"
	}
}

// todoActive reports whether a status counts as an active (non-collapsing) item
// for summary rendering. defer collapses the same as done.
func todoActive(status todoStatus) bool {
	return status == todoPending || status == todoWip
}

// reviewNudgeWanted reports whether the review-watermark nudge belongs to this
// caller. The sweep it recommends is a top-level lead's call, so a worker key
// (lead-scoped but with a parent) never sees it; a keyless or unknown caller
// keeps it, as before.
func (s *Server) reviewNudgeWanted(key string) bool {
	if strings.TrimSpace(key) == "" {
		return true
	}
	entry, found := s.lookupSession(key)
	return !found || entry.isTopLevelLead()
}

// hasActiveTodo reports whether any item is pending or wip.
func hasActiveTodo(list []todoItem) bool {
	for _, item := range list {
		if todoActive(item.Status) {
			return true
		}
	}
	return false
}

// indexOfTodo returns the position of key in list, or -1 when absent.
func indexOfTodo(list []todoItem, key string) int {
	key = strings.ToLower(key)
	for i, item := range list {
		if strings.ToLower(item.Key) == key {
			return i
		}
	}
	return -1
}

// --- pure list mutations (no disk I/O) ---------------------------------------

func normalizeTodoKey(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("todo key must be non-empty")
	}
	if raw != strings.TrimSpace(raw) {
		return "", fmt.Errorf("todo key %q must not contain leading or trailing whitespace", raw)
	}
	key := strings.ToLower(raw)
	for len(key) > 0 {
		r, size := utf8.DecodeRuneInString(key)
		if size == 0 || r == utf8.RuneError && size == 1 {
			return "", fmt.Errorf("todo key %q contains invalid UTF-8", raw)
		}
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-') {
			return "", fmt.Errorf("todo key %q contains invalid character %q: want lowercase letters, digits, '.', '_', or '-'", raw, r)
		}
		key = key[size:]
	}
	return strings.ToLower(raw), nil
}

// todoAppend adds a new item at the end. A duplicate key (still present in the
// active list) is an error; erased keys are reusable because they are gone from
// the slice.
func todoAppend(list []todoItem, key, title string, status todoStatus, instruction *string) ([]todoItem, error) {
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return nil, err
	}
	if indexOfTodo(list, normalizedKey) >= 0 {
		return nil, fmt.Errorf("todo key %q already exists", normalizedKey)
	}
	return append(list, todoItem{Key: normalizedKey, Title: title, Status: status, Instruction: instruction}), nil
}

// todoInsert inserts a new item before or after refKey. after=false inserts
// before refKey; after=true inserts after it.
func todoInsert(list []todoItem, refKey, key, title string, status todoStatus, instruction *string, after bool) ([]todoItem, error) {
	normalizedRef, err := normalizeTodoKey(refKey)
	if err != nil {
		return nil, fmt.Errorf("ref_key: %w", err)
	}
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return nil, err
	}
	if indexOfTodo(list, normalizedKey) >= 0 {
		return nil, fmt.Errorf("todo key %q already exists", normalizedKey)
	}
	ref := indexOfTodo(list, normalizedRef)
	if ref < 0 {
		return nil, fmt.Errorf("ref_key %q not found", normalizedRef)
	}
	pos := ref
	if after {
		pos = ref + 1
	}
	out := make([]todoItem, 0, len(list)+1)
	out = append(out, list[:pos]...)
	out = append(out, todoItem{Key: normalizedKey, Title: title, Status: status, Instruction: instruction})
	out = append(out, list[pos:]...)
	return out, nil
}

func todoRead(list []todoItem, key string) (todoReadPayload, error) {
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return todoReadPayload{}, err
	}
	idx := indexOfTodo(list, normalizedKey)
	if idx < 0 {
		return todoReadPayload{}, fmt.Errorf("todo key %q not found", normalizedKey)
	}
	item := list[idx]
	return todoReadPayload{
		Key:         item.Key,
		Title:       item.Title,
		Status:      item.Status,
		Instruction: item.Instruction,
	}, nil
}

// todoCheck sets the status of an existing item.
func todoCheck(list []todoItem, key string, status todoStatus) ([]todoItem, error) {
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return nil, err
	}
	idx := indexOfTodo(list, normalizedKey)
	if idx < 0 {
		return nil, fmt.Errorf("todo key %q not found", normalizedKey)
	}
	list[idx].Status = status
	return list, nil
}

// todoErase removes an item by key. The key becomes reusable.
func todoErase(list []todoItem, key string) ([]todoItem, error) {
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return nil, err
	}
	idx := indexOfTodo(list, normalizedKey)
	if idx < 0 {
		return nil, fmt.Errorf("todo key %q not found", normalizedKey)
	}
	out := make([]todoItem, 0, len(list)-1)
	out = append(out, list[:idx]...)
	out = append(out, list[idx+1:]...)
	return out, nil
}

// todoClear removes all items, or only done items when doneOnly is true
// (leaving pending, wip, and defer).
func todoClear(list []todoItem, doneOnly bool) []todoItem {
	if !doneOnly {
		return nil
	}
	out := make([]todoItem, 0, len(list))
	for _, item := range list {
		if item.Status != todoDone {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// todoReorder moves the contiguous span [fromKey … toKey] as a block to before
// or after refKey. The span must be a valid forward range, and refKey must lie
// outside the span.
func todoReorder(list []todoItem, fromKey, toKey, refKey string, after bool) ([]todoItem, error) {
	normalizedFrom, err := normalizeTodoKey(fromKey)
	if err != nil {
		return nil, fmt.Errorf("from_key: %w", err)
	}
	normalizedTo, err := normalizeTodoKey(toKey)
	if err != nil {
		return nil, fmt.Errorf("to_key: %w", err)
	}
	normalizedRef, err := normalizeTodoKey(refKey)
	if err != nil {
		return nil, fmt.Errorf("ref_key: %w", err)
	}
	from := indexOfTodo(list, normalizedFrom)
	if from < 0 {
		return nil, fmt.Errorf("from_key %q not found", normalizedFrom)
	}
	to := indexOfTodo(list, normalizedTo)
	if to < 0 {
		return nil, fmt.Errorf("to_key %q not found", normalizedTo)
	}
	if from > to {
		return nil, fmt.Errorf("from_key %q must not come after to_key %q", normalizedFrom, normalizedTo)
	}
	ref := indexOfTodo(list, normalizedRef)
	if ref < 0 {
		return nil, fmt.Errorf("ref_key %q not found", normalizedRef)
	}
	if ref >= from && ref <= to {
		return nil, fmt.Errorf("ref_key %q is inside the moved span", normalizedRef)
	}

	span := append([]todoItem(nil), list[from:to+1]...)
	rest := make([]todoItem, 0, len(list)-len(span))
	rest = append(rest, list[:from]...)
	rest = append(rest, list[to+1:]...)

	// Locate refKey within rest (its index shifts once the span is removed) and
	// splice the span back in relative to it.
	refIdx := indexOfTodo(rest, normalizedRef)
	pos := refIdx
	if after {
		pos = refIdx + 1
	}
	out := make([]todoItem, 0, len(list))
	out = append(out, rest[:pos]...)
	out = append(out, span...)
	out = append(out, rest[pos:]...)
	return out, nil
}

// renderTodos formats the list. full=true shows every item in order; full=false
// (summary) shows all active (pending/wip) items plus one adjacent context item
// (done/defer) on each side of every contiguous active block, collapsing each
// remaining run to a single "..." line. Summary instructions are cut to a
// preview; full instructions are uncut.
func renderTodos(list []todoItem, full bool) string {
	return renderTodosWith(list, full, full)
}

// renderTodosWith selects the item set (full or summary) and the instruction
// form independently: session-state recovery renders keep the summary item set
// but show every shown instruction uncut, because that is the reader's only
// copy after a context reset.
func renderTodosWith(list []todoItem, full, fullInstructions bool) string {
	if len(list) == 0 {
		return "(no todos)"
	}
	if full {
		lines := make([]string, 0, len(list)*2)
		for _, item := range list {
			lines = append(lines, renderTodoLines(item, fullInstructions)...)
		}
		return strings.Join(lines, "\n")
	}

	// shown[i] is true when item i is active, or directly adjacent to an active
	// item (the one-context-item-each-side rule). Runs of non-shown items
	// collapse to a single "..." line.
	shown := make([]bool, len(list))
	for i, item := range list {
		if todoActive(item.Status) {
			shown[i] = true
			if i > 0 {
				shown[i-1] = true
			}
			if i+1 < len(list) {
				shown[i+1] = true
			}
		}
	}

	var lines []string
	collapsed := false
	for i, item := range list {
		if shown[i] {
			lines = append(lines, renderTodoLines(item, fullInstructions)...)
			collapsed = false
			continue
		}
		if !collapsed {
			lines = append(lines, "...")
			collapsed = true
		}
	}
	return strings.Join(lines, "\n")
}

func renderTodosCheckpoint(list []todoItem, checkedKey string) string {
	if len(list) == 0 {
		return "(no todos)"
	}
	checkedIdx := indexOfTodo(list, checkedKey)
	lines := make([]string, 0, len(list)*2)
	for i, item := range list {
		adjacent := checkedIdx >= 0 && (i == checkedIdx-1 || i == checkedIdx+1)
		fullInstruction := adjacent && todoActive(item.Status) && item.Instruction != nil && *item.Instruction != ""
		if fullInstruction {
			lines = append(lines, renderTodoLines(item, true)...)
			continue
		}
		lines = append(lines, renderTodoLine(item))
		if item.Instruction != nil && *item.Instruction != "" {
			lines = append(lines, "      ...+")
		}
	}
	return strings.Join(lines, "\n")
}

func renderTodoLine(item todoItem) string {
	return fmt.Sprintf("%s {%s} %s", todoMarker(item.Status), item.Key, item.Title)
}

func renderTodoLines(item todoItem, full bool) []string {
	lines := []string{renderTodoLine(item)}
	if item.Instruction == nil || *item.Instruction == "" {
		return lines
	}
	instruction := *item.Instruction
	if !full {
		instruction = todoInstructionPreview(instruction)
	}
	lines = append(lines, "      "+instruction)
	return lines
}

func todoInstructionPreview(instruction string) string {
	runes := []rune(instruction)
	if len(runes) <= todoInstructionPreviewRunes {
		return instruction
	}
	return string(runes[:todoInstructionPreviewRunes])
}

// --- enter-mode todo derivation ----------------------------------------------

type implementTodoVerdict struct {
	ReviewPhase    string
	ReviewOverride string
	Delegation     string
	BranchPlan     implementBranchPlan
	ReviewAlloc    string
	NeedReview     bool
	// BindingAnchorClause is the pre-rendered edit-guardrail anchor clause,
	// empty when the project declares no `### Binding Anchor` in AGENTS.md. It
	// is filled by the route.resolve_implement handlers (which hold the session
	// root) so that implementEditInstruction stays pure and root-free.
	BindingAnchorClause string
	RouteFactsStatus    string
}

func deriveImplementTodosFromVerdict(verdict implementTodoVerdict) []todoItem {
	items := []todoItem{
		{Key: "route", Title: "Route", Instruction: implementInstructionPtr(implementRouteInstruction(verdict))},
		{Key: "edit", Title: "Edit", Instruction: implementInstructionPtr(implementEditInstruction(verdict))},
	}
	if verdict.NeedReview {
		items = append(items, todoItem{Key: "review", Title: implementReviewTitle(verdict.ReviewAlloc), Instruction: implementInstructionPtr(implementReviewInstruction(verdict))})
	}
	items = append(items,
		todoItem{Key: "final-action-gate", Title: "Final action gate", Instruction: implementInstructionPtr(implementFinalActionInstruction(verdict))},
		todoItem{Key: "merge", Title: "Merge", Instruction: implementInstructionPtr(implementMergeInstruction(verdict))},
	)
	return withPendingStatus(items)
}

func implementInstructionPtr(instruction string) *string {
	return &instruction
}

func implementReviewTitle(reviewAlloc string) string {
	switch strings.ToLower(strings.TrimSpace(reviewAlloc)) {
	case "single", "single reviewer":
		return "Review (single)"
	case implementReviewAllocLite:
		return "Review (lite)"
	case "partitioned", "partitioned: correctness, fit, test", "partitioned: correctness,fit,test":
		return "Review (partitioned)"
	case "":
		return "Review"
	default:
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(reviewAlloc)), "partitioned:") {
			return "Review (partitioned)"
		}
		return "Review"
	}
}

func implementRouteInstruction(verdict implementTodoVerdict) string {
	plan := verdict.BranchPlan
	switch plan.Action {
	case "stop":
		return fmt.Sprintf("Stop before source edits: %s. Resolve the branch policy or branch state before continuing.", firstNonEmpty(plan.Reason, "branch action is blocked"))
	case "create":
		return fmt.Sprintf("Create %s from %s before source edits, then keep %s as the merge target. Mark route complete only after the branch action succeeds; do not call route.resolve_implement again.", firstNonEmpty(plan.TargetBranch, "the implementation branch"), firstNonEmpty(plan.MergeTarget, plan.CurrentBranch, "the current branch"), firstNonEmpty(plan.MergeTarget, "the selected base branch"))
	case "recreate":
		return fmt.Sprintf("Delete the leftover fully-landed branch %s (git branch -d, safe because it has no commits ahead of the merge root), then create it from %s before source edits, keeping %s as the merge target. Mark route complete only after the branch action succeeds; do not call route.resolve_implement again.", firstNonEmpty(plan.TargetBranch, "the implementation branch"), firstNonEmpty(plan.MergeTarget, plan.CurrentBranch, "the current branch"), firstNonEmpty(plan.MergeTarget, "the selected base branch"))
	case "checkout":
		return fmt.Sprintf("Check out the lead-vouched existing branch %s without force or reset before source edits; if checkout fails, report the blocker without discarding work. Keep %s as the merge target. Mark route complete only after checkout succeeds; do not call route.resolve_implement again.", plan.TargetBranch, plan.MergeTarget)
	case "rename":
		return fmt.Sprintf("Rename the current implementation branch to %s before source edits, preserving %s as the merge target. Mark route complete only after the branch action succeeds; do not call route.resolve_implement again.", firstNonEmpty(plan.TargetBranch, "the target implementation branch"), firstNonEmpty(plan.MergeTarget, "the selected base branch"))
	case "continue":
		return fmt.Sprintf("Continue on %s for this implementation path before starting edits. Keep the existing implementation branch context and do not call route.resolve_implement again.", firstNonEmpty(plan.CurrentBranch, plan.TargetBranch, "the current implementation branch"))
	default:
		return "Confirm the implementation branch setup before source edits, then follow the selected implementation path."
	}
}

func implementEditInstruction(verdict implementTodoVerdict) string {
	if routeFactsMissing(verdict.RouteFactsStatus) {
		return "Do not start source edits: route facts are missing; report blocked / revise."
	}
	if isBranchStop(verdict) {
		return fmt.Sprintf("Do not start source edits while branch action is stop: %s.", firstNonEmpty(verdict.BranchPlan.Reason, "branch action is blocked"))
	}
	anchor := ""
	if clause := strings.TrimSpace(verdict.BindingAnchorClause); clause != "" {
		anchor = "Before edits or dispatch, " + strings.TrimRight(clause, ", ") + ". "
	}
	return anchor + "Apply the source edits, verify them against the project's build and test commands, commit each logical checkpoint with ## AI Context, and capture the resulting commit range for review."
}

// Shared review clauses keep dispatch, artifacts, and repair limits consistent across allocations.
const implementReviewLaunchClause = "Use fresh read-only reviewers via agent.spawn_playbook when advertised; otherwise playbook.render and your spawn idiom. Include `Reviewer tier: <size>` (the effective assigned tier) in each reviewer prompt. If a reviewer tier exceeds your own, or agent.spawn* refuses a higher tier, clamp its :<size> to your own tier and record the downgrade under omitted:; clamping does not introduce a scope-selection round. Only eligible medium-tier executions—reviewers downscoped from a nominal large tier, or the lite allocation—apply the shared high-risk escalation trigger; medium-native lenses and large runs do not: when the actual diff changes concurrency, locking, lifecycle, timeout/cancellation/retry-backoff behavior, or safety/circuit-breaker/abort heuristics, include the exact line `escalation: uncapped large review-handler required — <boundary; file:line evidence>` in the findings artifact, including clean artifacts."
const implementReviewOwnArtifactClause = "Do not pre-generate artifact paths; each reviewer writes under its own session and returns the path to read. Before the terminal report, inspect every reviewer artifact, including clean artifacts, for that signal and relay any emitted line verbatim, recording `escalated_lenses:` as `all` for a lite-origin signal or the emitting lens name(s) (`correctness`, `performance`, or `correctness, performance`) for a medium-clamped full signal; omit it when no signal was emitted. When present, the Lead must dispatch an uncapped large review-handler branch review with `Escalated lenses:` set to that value and obtain clearance before merge: `all` requires uncapped four-`:large` lens clearance over the exact final candidate range, while flagged lens names require uncapped `:large` clearance of only the flagged lens(es) over that exact final candidate range; a lite or tier-clamped review is not clearance, and do not redispatch once that required clearance covers the exact final candidate range."
const implementReviewFixClause = "Verify each Critical/Important finding against code and stated contract first. Fix valid in-envelope findings yourself (elevated orchestrators may assign bounded repair leaves; no relay-only wrapper), decline factually false premises under unresolved: with file:line evidence, and escalate spec/surrounding-code resilience boundary calls to the lead with surrounding-code context. Note Minor in summary only."
const implementReviewRoundsClause = "At most two rounds. Round 2 uses a fresh reviewer with Round 1's findings path, declined/deferred items, Accepted dispositions for lead-accepted deferrals, and repair range <prior-sha>..<head>, locked strictly to prior finding closure, lead-accepted deferrals, and Critical or in-envelope regressions introduced by the repair diff. Escalate spec/surrounding-code resilience boundary calls to the lead. An unresolved valid Critical after Round 2 stops the run (blocked / retry)."
const implementReviewLiteClause = "One pass, no re-review: fix valid in-envelope Critical/Important findings once; an unfixable valid Critical stops (blocked / retry). Record unfixed Important, factually false premises (file:line evidence), or lead-accepted deferrals under `unresolved:`."
const implementReviewNoStampClause = "Do not call review.stamp on impl/* branches; stamping is lead-only on the configured review track."

func implementReviewInstruction(verdict implementTodoVerdict) string {
	if isBranchStop(verdict) {
		return fmt.Sprintf("Do not start review before implementation can run; resolve the branch blocker first: %s.", firstNonEmpty(verdict.BranchPlan.Reason, "branch action is blocked"))
	}
	if implementReviewScopeQueryEligible(verdict.ReviewPhase, verdict.ReviewOverride) {
		lite := verdict
		lite.ReviewAlloc = implementReviewAllocLite
		return "After verification, send the lead a review-scope message with summary, branch, <base>..<head>, diff --stat, verification, proposed: skip | lite | full and a one-line reason. Wait for the reply. Apply only the selected option below, including its round limit.\n" +
			"skip: " + implementReviewAllocationInstruction(implementTodoVerdict{ReviewAlloc: implementReviewAllocNone}) + "\n" +
			"lite: " + implementReviewAllocationInstruction(lite) + "\n" +
			"full: " + implementReviewAllocationInstruction(verdict)
	}
	return implementReviewAllocationInstruction(verdict)
}

// Eligibility follows effective policy, never the allocation's shape.
func implementReviewScopeQueryEligible(phase, override string) bool {
	return phase == "full" && override == "auto"
}

func implementReviewAllocationInstruction(verdict implementTodoVerdict) string {
	if verdict.ReviewAlloc == implementReviewAllocNone {
		return "Dispatch no reviewer; record the skip reason under omitted:. " + implementReviewNoStampClause
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(verdict.ReviewAlloc)), "partitioned:") {
		return fmt.Sprintf("Dispatch %s reviewers in parallel at large (supply ticket path, branch, and commit range <base>..<head>). %s %s %s %s %s", formatReviewPartitions(verdict.ReviewAlloc), implementReviewLaunchClause, implementReviewOwnArtifactClause, implementReviewFixClause, implementReviewRoundsClause, implementReviewNoStampClause)
	}
	if strings.EqualFold(strings.TrimSpace(verdict.ReviewAlloc), implementReviewAllocLite) {
		return fmt.Sprintf("Run `code-review-lite` for correctness/test integrity, plus `code-review-performance:medium` in parallel unless the diff has no runtime code or assets (docs, tickets, localization tables, or static notes only). Supply ticket path, branch, and commit range <base>..<head>. %s %s %s %s %s", implementReviewLaunchClause, implementReviewOwnArtifactClause, implementReviewFixClause, implementReviewLiteClause, implementReviewNoStampClause)
	}
	if strings.EqualFold(strings.TrimSpace(verdict.ReviewAlloc), "single") {
		return fmt.Sprintf("Run `reviewer` for one full-scope review (supply ticket path, branch, and commit range <base>..<head>). %s %s %s %s %s", implementReviewLaunchClause, implementReviewOwnArtifactClause, implementReviewFixClause, implementReviewRoundsClause, implementReviewNoStampClause)
	}
	return fmt.Sprintf("Dispatch the selected reviewers (supply ticket path, branch, and commit range <base>..<head>). %s %s %s %s %s", implementReviewLaunchClause, implementReviewOwnArtifactClause, implementReviewFixClause, implementReviewRoundsClause, implementReviewNoStampClause)
}

// Workers terminate with a retained-branch report; merge confirmation belongs
// to the lead that receives it.
func implementFinalActionInstruction(verdict implementTodoVerdict) string {
	if isBranchStop(verdict) {
		return fmt.Sprintf("Do not ask for final action approval while branch action is stop: %s.", firstNonEmpty(verdict.BranchPlan.Reason, "branch action is blocked"))
	}
	verification := "Apply the impl-playbook unchanged-input verification rule; after documentation-only commits run affected checks. Verify the review is resolved"
	if !verdict.NeedReview {
		verification = "Apply the impl-playbook unchanged-input verification rule; after documentation-only commits run affected checks. Per-phase review did not run (review_phase off); state that skip in the report's omitted: field so the reader knows to review the diff"
	}
	result := ""
	if verdict.RouteFactsStatus != "ad-hoc" {
		result = "Record and commit ### Result (<short-hash>) - YYYY-MM-DD for each completed in-scope phase. Only when every phase has a ### Result, call tickets.close(stem: <stem>, status: \"done\") and commit the closure. "
	}
	return result + fmt.Sprintf("%s. Complete the merge todo to verify the retained-branch handoff without merging from the worker, then write the terminal report with the retained branch, commit range, and merge_confirm: %s to the lead.", verification, implementMergeConfirmText(verdict.BranchPlan))
}

// Keep the installed todo key stable while making it a lead handoff.
func implementMergeInstruction(verdict implementTodoVerdict) string {
	if isBranchStop(verdict) {
		return fmt.Sprintf("Do not merge while branch action is stop: %s.", firstNonEmpty(verdict.BranchPlan.Reason, "branch action is blocked"))
	}
	if strings.EqualFold(strings.TrimSpace(verdict.BranchPlan.MergeConfirm), "skip") {
		return "Do not merge from the worker. Report merge_confirm: skip and the retained impl branch; on closure the lead auto-calls git.merge with that branch."
	}
	return "Do not merge from the worker. Report merge_confirm: ask and the retained impl branch; on closure the lead surfaces the report for user approval before calling git.merge with that branch."
}

func isBranchStop(verdict implementTodoVerdict) bool {
	return strings.EqualFold(strings.TrimSpace(verdict.BranchPlan.Action), "stop")
}

func formatReviewPartitions(reviewAlloc string) string {
	raw := strings.TrimSpace(reviewAlloc)
	_, partsRaw, ok := strings.Cut(raw, ":")
	if !ok {
		return "partitioned"
	}
	parts := []string{}
	for _, part := range strings.Split(partsRaw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			parts = append(parts, fmt.Sprintf("%s (`code-review-%s`)", part, part))
		}
	}
	if len(parts) == 0 {
		return "partitioned"
	}
	return joinHumanList(parts)
}

func joinHumanList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	default:
		return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
	}
}

// withPendingStatus stamps every item with pending status. Derivation builders
// leave Status empty for brevity.
func withPendingStatus(items []todoItem) []todoItem {
	for i := range items {
		items[i].Status = todoPending
	}
	return items
}

// --- store-bound read-modify-write wrappers ----------------------------------

// mutateRecord runs fn against the session record for sessionKey under the
// key's process-wide per-key lock, and persists the parts in write atomically,
// reading key identity and those parts from sessions.db first. It is the
// shared read-modify-write primitive for every session record mutation, so fn
// must change only fields of the parts it names: a change to any other part is
// not written.
func (s *sessionStore) mutateRecord(sessionKey string, write recordPart, fn func(*sessionRecord) error) error {
	return s.mutateRecordParts(sessionKey, write, write, fn)
}

// mutateRecordParts is mutateRecord for an fn that also reads parts it does
// not write: read and write are both loaded, only write is persisted.
//
// Whiteboard writes go to the board DB. fn returning errRecordUnchanged writes
// nothing.
func (s *sessionStore) mutateRecordParts(sessionKey string, read, write recordPart, fn func(*sessionRecord) error) error {
	return s.mutateRecordPartsObserved(sessionKey, read, write, fn, nil)
}

// boardMutationObservation is transient evidence from the actual boundaries,
// independent of the callback's success and the enclosing mutation's error.
type boardMutationObservation struct {
	Committed bool
}

// mutateRecordPartsObserved observes a successfully applied board mutation
// independently of any session state error. Project to other stores after
// returning, outside the session and board locks.
func (s *sessionStore) mutateRecordPartsObserved(sessionKey string, read, write recordPart, fn func(*sessionRecord) error, observation *boardMutationObservation) error {
	var writeBoard boardWriter
	if write&partWhiteboard != 0 {
		writeBoard = func(record *sessionRecord, key string, legacy legacyBoardReader) error {
			return s.mutateWhiteboard(record, key, legacy, fn)
		}
	}
	return s.mutateRecordPartsWith(sessionKey, read, write, fn, writeBoard, observation)
}

// applyWhiteboardObserved is mutateRecordPartsObserved for one
// whiteboard.update command batch, a partWhiteboard read and write: it commits
// through BoardDB.Apply (see applyWhiteboard) and reports the batch's outcome
// and problems. A refused batch returns errWhiteboardRefused.
func (s *sessionStore) applyWhiteboardObserved(sessionKey string, batch whiteboardBatch, observation *boardMutationObservation) (wswhiteboard.Outcome, []string, error) {
	var (
		outcome  wswhiteboard.Outcome
		problems []string
	)
	writeBoard := func(record *sessionRecord, key string, legacy legacyBoardReader) error {
		var err error
		outcome, problems, err = s.applyWhiteboard(record, key, legacy, batch)
		return err
	}
	err := s.mutateRecordPartsWith(sessionKey, partWhiteboard, partWhiteboard, nil, writeBoard, observation)
	return outcome, problems, err
}

// boardWriter commits a record's board write in place of opening the board;
// see mutateRecordPartsWith.
type boardWriter func(record *sessionRecord, key string, legacy legacyBoardReader) error

// mutateRecordPartsWith is mutateRecordPartsObserved with the board write
// supplied: writeBoard runs for a write naming partWhiteboard (fn then runs
// only through writeBoard), and fn runs directly otherwise.
func (s *sessionStore) mutateRecordPartsWith(sessionKey string, read, write recordPart, fn func(*sessionRecord) error, writeBoard boardWriter, observation *boardMutationObservation) error {
	if !sessionKeyFilenamePattern.MatchString(sessionKey) {
		return fmt.Errorf("session key not found: %s", sessionKey)
	}
	d, err := s.dirs()
	if err != nil {
		return err
	}
	unlock := s.lockSessionKey(d, sessionKey)
	defer unlock()
	openBoard := s.openWhiteboard
	if write&partWhiteboard != 0 {
		openBoard = func(record *sessionRecord, key string, _ io.Writer, legacy legacyBoardReader) error {
			err := writeBoard(record, key, legacy)
			if err == nil && observation != nil {
				observation.Committed = true
			}
			return err
		}
	}
	record, err := s.loadRecordWithBoard(d, sessionKey, read|write, nil, openBoard)
	if errors.Is(err, errSessionNotFound) {
		return fmt.Errorf("session key not found: %s", sessionKey)
	}
	if err == nil && write&partWhiteboard == 0 {
		err = fn(&record)
	}
	if err != nil {
		if errors.Is(err, errRecordUnchanged) {
			return nil
		}
		return err
	}
	if write&^partWhiteboard != 0 {
		if err := s.writeParts(d, sessionKey, &record, write&^partWhiteboard); err != nil {
			return err
		}
	}
	s.cacheCompactionSummary(d, sessionKey, record, read|write, write)
	return nil
}

// readState returns a snapshot of the session record's identity and the parts
// in parts for read-only callers (e.g. ws.todo.list), touches the record, and
// updates compaction summary state.
func (s *sessionStore) readState(sessionKey string, parts recordPart) (sessionRecord, bool) {
	record, err := s.readStateWithError(sessionKey, parts)
	return record, err == nil
}

// readStateWithError distinguishes missing keys from unreadable records.
func (s *sessionStore) readStateWithError(sessionKey string, parts recordPart) (sessionRecord, error) {
	return s.readStateWithBoardMode(sessionKey, parts, boardReadFull)
}

// readStateWithBoardMode is readStateWithError with an explicit board
// read authority. Touch and compaction-summary semantics are identical;
// only the board opener differs.
func (s *sessionStore) readStateWithBoardMode(sessionKey string, parts recordPart, mode boardReadMode) (sessionRecord, error) {
	d, err := s.dirs()
	if err != nil {
		return sessionRecord{}, err
	}
	record, err := s.loadRecordWithBoard(d, sessionKey, parts, nil, s.openWhiteboardMode(mode))
	if err != nil {
		return sessionRecord{}, err
	}
	s.touch(d, sessionKey)
	s.cacheCompactionSummary(d, sessionKey, record, parts, 0)
	return record, nil
}

// readStateForRestore reads the parts a restore/manual/state render
// needs. An opted-in sidecar lead gets the narrow metadata-only board
// index instead of a full board snapshot; every other caller keeps the
// full read and its summaries. Errors, legacy import, touch and
// compaction semantics ride the same loader either way.
func (s *Server) readStateForRestore(sessionKey string, parts recordPart) (sessionRecord, error) {
	if parts&partWhiteboard != 0 && s.sidecarLeadPrompt(sessionKey) {
		return s.sessions.readStateWithBoardMode(sessionKey, parts, boardReadIndex)
	}
	return s.sessions.readStateWithError(sessionKey, parts)
}

// setAgenda upserts an agenda blob under key.
func (s *sessionStore) setAgenda(sessionKey, key string, value json.RawMessage) error {
	_, err := s.setAgendaNote(sessionKey, key, value)
	return err
}

// setAgendaNote upserts an agenda blob under key and returns the agenda size
// note (see agendaSizeNote) computed from the agenda as stored by this same
// write, so a concurrent mutation cannot skew the reported total.
func (s *sessionStore) setAgendaNote(sessionKey, key string, value json.RawMessage) (string, error) {
	var note string
	err := s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		if r.Agenda == nil {
			r.Agenda = map[string]json.RawMessage{}
		}
		r.Agenda[key] = value
		note = agendaSizeNote(r.Agenda)
		return nil
	})
	return note, err
}

// mergeAgendaNote applies patch to the agenda blob under key as an RFC 7396
// JSON Merge Patch inside the same mutateRecord write, and returns the agenda
// size note like setAgendaNote. A missing key or a stored non-object blob is
// patched as {}.
func (s *sessionStore) mergeAgendaNote(sessionKey, key string, patch json.RawMessage) (string, error) {
	var note string
	err := s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		var target any
		if stored, ok := r.Agenda[key]; ok {
			decoded, err := decodeJSONNumber(stored)
			if err != nil {
				return fmt.Errorf("stored agenda blob %q is not valid JSON: %w", key, err)
			}
			target = decoded
		}
		decodedPatch, err := decodeJSONNumber(patch)
		if err != nil {
			return fmt.Errorf("merge patch is not valid JSON: %w", err)
		}
		merged, err := json.Marshal(jsonMergePatch(target, decodedPatch))
		if err != nil {
			return fmt.Errorf("merged agenda blob is not JSON-encodable: %w", err)
		}
		if r.Agenda == nil {
			r.Agenda = map[string]json.RawMessage{}
		}
		r.Agenda[key] = merged
		note = agendaSizeNote(r.Agenda)
		return nil
	})
	return note, err
}

// decodeJSONNumber decodes raw keeping numbers as json.Number, so a merge
// re-encodes untouched numeric fields without float64 rounding.
func decodeJSONNumber(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// jsonMergePatch implements RFC 7396 MergePatch(target, patch): an object
// patch merges field by field into target (a non-object target counts as {}),
// a null field removes that field, and any non-object patch replaces target.
func jsonMergePatch(target, patch any) any {
	patchObj, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	targetObj, ok := target.(map[string]any)
	if !ok {
		targetObj = map[string]any{}
	}
	for name, value := range patchObj {
		if value == nil {
			delete(targetObj, name)
			continue
		}
		targetObj[name] = jsonMergePatch(targetObj[name], value)
	}
	return targetObj
}

// clearAgenda removes the agenda blob for key. A missing key is a no-op.
func (s *sessionStore) clearAgenda(sessionKey, key string) error {
	return s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		delete(r.Agenda, key)
		if len(r.Agenda) == 0 {
			r.Agenda = nil
		}
		return nil
	})
}

// clearAllAgenda removes every agenda blob for the session. An already-empty
// agenda map is a no-op.
func (s *sessionStore) clearAllAgenda(sessionKey string) error {
	return s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		r.Agenda = nil
		return nil
	})
}

type agendaUpdateOp struct {
	key   string
	value json.RawMessage
	merge bool
	clear bool
}

// applyAgendaUpdates applies a validated batch of agenda clears, replacements,
// and RFC 7396 merges inside one mutateRecord write (a single agenda.json touch
// per call) and returns the resulting agenda size note.
func (s *sessionStore) applyAgendaUpdates(sessionKey string, ops []agendaUpdateOp) (string, error) {
	if len(ops) == 0 {
		return "", nil
	}
	var note string
	err := s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		for _, op := range ops {
			switch {
			case op.clear:
				delete(r.Agenda, op.key)
				if len(r.Agenda) == 0 {
					r.Agenda = nil
				}
			case op.merge:
				var target any
				if stored, ok := r.Agenda[op.key]; ok {
					decoded, err := decodeJSONNumber(stored)
					if err != nil {
						return fmt.Errorf("stored agenda blob %q is not valid JSON: %w", op.key, err)
					}
					target = decoded
				}
				decodedPatch, err := decodeJSONNumber(op.value)
				if err != nil {
					return fmt.Errorf("merge patch for %q is not valid JSON: %w", op.key, err)
				}
				merged, err := json.Marshal(jsonMergePatch(target, decodedPatch))
				if err != nil {
					return fmt.Errorf("merged agenda blob %q is not JSON-encodable: %w", op.key, err)
				}
				if r.Agenda == nil {
					r.Agenda = map[string]json.RawMessage{}
				}
				r.Agenda[op.key] = merged
			default:
				if r.Agenda == nil {
					r.Agenda = map[string]json.RawMessage{}
				}
				r.Agenda[op.key] = op.value
			}
		}
		note = agendaSizeNote(r.Agenda)
		return nil
	})
	return note, err
}

// enterMode stores the typed payload as an agenda blob under agendaKey and
// replaces the entire todo list with todos. This is the single write behind
// every ws.route.resolve_* tool: agenda update and todo replacement land in
// one s.mu critical section, so no reader in this process observes a
// half-applied mode switch. They are two part files, though, so a reader in
// another process can, for the moment between the two renames.
func (s *sessionStore) enterMode(sessionKey, agendaKey string, payload json.RawMessage, todos []todoItem) error {
	return s.mutateRecord(sessionKey, partAgenda|partTodos, func(r *sessionRecord) error {
		if r.Agenda == nil {
			r.Agenda = map[string]json.RawMessage{}
		}
		r.Agenda[agendaKey] = payload
		r.Todos = todos
		return nil
	})
}

// mutateTodos applies a pure list mutation to the stored todo list.
func (s *sessionStore) mutateTodos(sessionKey string, fn func([]todoItem) ([]todoItem, error)) error {
	return s.mutateRecord(sessionKey, partTodos, func(r *sessionRecord) error {
		next, err := fn(r.Todos)
		if err != nil {
			return err
		}
		r.Todos = next
		return nil
	})
}

func (s *sessionStore) mutateTodosResult(sessionKey string, fn func([]todoItem) ([]todoItem, error)) ([]todoItem, error) {
	var updated []todoItem
	if err := s.mutateRecord(sessionKey, partTodos, func(r *sessionRecord) error {
		next, err := fn(r.Todos)
		if err != nil {
			return err
		}
		r.Todos = next
		updated = append([]todoItem(nil), next...)
		return nil
	}); err != nil {
		return nil, err
	}
	return updated, nil
}

// --- MCP handlers ------------------------------------------------------------
//
// These parse arguments, drive the store, and format the compact text response.
// They are the dispatch targets for the ws.agenda.*, ws.route.resolve_*, and ws.todo.*
// cases in callTool. All session-state tools require a session_key and are
// reachable by any role that holds one (roleAllowsTool does not gate these
// prefixes), per the ticket's D3 scoping decision.

// sessionStateKey extracts and validates the required session_key argument.
func sessionStateKey(toolName string, args map[string]any) (string, error) {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	if key == "" {
		return "", fmt.Errorf("%s: session_key is required", toolName)
	}
	return key, nil
}

// routeEnvelope normalizes the public opaque route envelope. Wrapped calls
// authenticate with their outer session_key, while the typed resolver consumes
// only the inner params map. Unwrapped calls retain their established typed
// (and, for implement, legacy) shapes.
func routeEnvelope(toolName string, args map[string]any) (map[string]any, bool, error) {
	params, wrapped := args["params"]
	if !wrapped {
		return args, false, nil
	}
	for key := range args {
		if key != "session_key" && key != "params" {
			return nil, true, fmt.Errorf("%s: wrapped calls accept only session_key and params", toolName)
		}
	}
	inner, ok := params.(map[string]any)
	if !ok || inner == nil {
		return nil, true, fmt.Errorf("%s: params must be an object", toolName)
	}
	if _, hasSessionKey := inner["session_key"]; hasSessionKey {
		return nil, true, fmt.Errorf("%s: params.session_key is not allowed", toolName)
	}
	return inner, true, nil
}

// stringArg returns a trimmed required string argument or an error.
func stringArg(toolName, name string, args map[string]any) (string, error) {
	v, _ := args[name].(string)
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("%s: %s is required", toolName, name)
	}
	return v, nil
}

func rawStringArg(toolName, name string, args map[string]any) (string, error) {
	v, _ := args[name].(string)
	if v == "" {
		return "", fmt.Errorf("%s: %s is required", toolName, name)
	}
	return v, nil
}

func todoInstructionArg(toolName string, args map[string]any) (*string, error) {
	raw, ok := args["instruction"]
	if !ok || raw == nil {
		return nil, nil
	}
	instruction, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s: instruction must be a string or null", toolName)
	}
	return &instruction, nil
}

func (s *Server) handleAgendaSet(id json.RawMessage, args map[string]any) response {
	const tool = "agenda.set"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := stringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	value, ok := args["value"]
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: value is required", tool))
	}
	merge := false
	if rawMerge, present := args["merge"]; present && rawMerge != nil {
		b, isBool := rawMerge.(bool)
		if !isBool {
			// A non-bool merge must not fall back to replace: the caller meant
			// value as a patch, and replacing would drop the rest of the blob.
			return toolTextResponse(id, "", fmt.Errorf("%s: merge must be a boolean", tool))
		}
		merge = b
	}
	if _, isObject := value.(map[string]any); merge && !isObject {
		// RFC 7396 would let a non-object patch replace the blob whole and a
		// null patch store a null blob; merge mode accepts only an object.
		return toolTextResponse(id, "", fmt.Errorf("%s: value must be a JSON object when merge is true", tool))
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: value is not JSON-encodable: %w", tool, err))
	}
	var note string
	if merge {
		note, err = s.sessions.mergeAgendaNote(sessionKey, key, raw)
	} else {
		note, err = s.sessions.setAgendaNote(sessionKey, key, raw)
	}
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	text := fmt.Sprintf("agenda set: %s\n", key)
	if note = s.gatedAgendaSizeNote(sessionKey, note); note != "" {
		text += note + "\n"
	}
	return toolTextResponse(id, text, nil)
}

func (s *Server) handleAgendaClear(id json.RawMessage, args map[string]any) response {
	const tool = "agenda.clear"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	all, _ := args["all"].(bool)
	if all {
		if err := s.sessions.clearAllAgenda(sessionKey); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		return toolTextResponse(id, "agenda cleared: all\n", nil)
	}
	key, err := stringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if err := s.sessions.clearAgenda(sessionKey, key); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, fmt.Sprintf("agenda cleared: %s\n", key), nil)
}

// agendaSummary renders a compact single-line preview of an agenda blob's
// JSON value for ws.agenda.list. Object blobs show their top-level keys;
// other JSON shapes fall back to a truncated raw rendering.
func agendaSummary(raw json.RawMessage) string {
	const maxLen = 80
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err == nil {
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		summary := fmt.Sprintf("{%s}", strings.Join(keys, ", "))
		if len(summary) > maxLen {
			summary = summary[:maxLen-1] + "…"
		}
		return summary
	}
	flat := strings.Join(strings.Fields(string(raw)), " ")
	if len(flat) > maxLen {
		flat = flat[:maxLen-1] + "…"
	}
	return flat
}

// agendaPrettyValue renders a stored agenda blob as complete pretty-printed
// JSON. json.Indent reformats the stored bytes without decoding them, so
// numbers keep their exact precision; an unparsable blob is returned as stored.
func agendaPrettyValue(raw json.RawMessage) string {
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return string(raw)
	}
	return pretty.String()
}

func (s *Server) handleAgendaList(id json.RawMessage, args map[string]any) response {
	const tool = "agenda.list"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := optionalStringArg(args, "key")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	key = strings.TrimSpace(key)
	full, _, err := optionalBoolArg(args, "full")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if key != "" && full {
		return toolTextResponse(id, "", fmt.Errorf("%s: key and full are mutually exclusive; pass key for one blob or full: true for every blob", tool))
	}
	record, ok := s.sessions.readState(sessionKey, partAgenda)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: session key not found: %s", tool, sessionKey))
	}
	if key != "" {
		raw, found := record.Agenda[key]
		if !found {
			return toolTextResponse(id, "", fmt.Errorf("%s: agenda key %q not found", tool, key))
		}
		return toolTextResponse(id, agendaPrettyValue(raw)+"\n", nil)
	}
	if len(record.Agenda) == 0 {
		return toolTextResponse(id, "no agenda blobs\n", nil)
	}
	keys := make([]string, 0, len(record.Agenda))
	for k := range record.Agenda {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	if full {
		for i, k := range keys {
			if i > 0 {
				sb.WriteString("\n")
			}
			fmt.Fprintf(&sb, "### agenda: %s\n```json\n%s\n```\n", k, agendaPrettyValue(record.Agenda[k]))
		}
		return toolTextResponse(id, sb.String(), nil)
	}
	for _, k := range keys {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", k, agendaSummary(record.Agenda[k])))
	}
	return toolTextResponse(id, sb.String(), nil)
}

// handleEnter stores the typed payload (all args except session_key) under the
// mode's agenda key and replaces the todo list with the derived items.
func (s *Server) handleEnter(id json.RawMessage, tool, mode string, args map[string]any, todos []todoItem) response {
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	payload := map[string]any{}
	for k, v := range args {
		if k == "session_key" {
			continue
		}
		payload[k] = v
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: payload is not JSON-encodable: %w", tool, err))
	}
	if err := s.sessions.enterMode(sessionKey, mode, raw, todos); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	text := fmt.Sprintf("entered %s mode; todo list replaced (%d items)\n%s\n", mode, len(todos), renderTodos(todos, false))
	if record, ok := s.sessions.readState(sessionKey, partKey); ok && !s.rootIsPlain(record.Root) {
		if reviewNudge := s.reviewWatermarkNudge(record.Root, sessionKey); reviewNudge != "" {
			text += "review-watermark: " + reviewNudge + "\n"
		}
	}
	return toolTextResponse(id, text, nil)
}

func (s *Server) handleEnterImplement(id json.RawMessage, args map[string]any) response {
	const tool = "route.resolve_implement"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// The legacy top-level argument path (delegation / plan_depth /
	// review_alloc / need_review / need_doc as bare arguments) is gone with the
	// axes it set: two of the three no longer select anything, and no shipped
	// caller sent them. Every call now resolves a target through one path.
	typedArgs, _, err := routeEnvelope(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	record, ok := s.sessions.readState(sessionKey, partKey)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: session key not found: %s", tool, sessionKey))
	}
	input, err := parseImplementInput(typedArgs)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	source := loadImplementRouteFacts(record.Root, input.Target, s.environ())
	normalized, _ := normalizeImplementFacts(input)
	peek, err := observeImplementBranch(s.gitClient(), record.Root, "")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: branch preflight failed: %w", tool, err))
	}
	targetBranch := implementTargetBranchName(implementMergeRootFor(peek.CurrentBranch), normalized.ScopeSlug)
	obs, err := observeImplementBranch(s.gitClient(), record.Root, targetBranch)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: branch preflight failed: %w", tool, err))
	}
	reviewPhase, err := s.resolveReviewPhase(sessionKey)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	input.ReviewPhase = reviewPhase
	result := resolveImplement(input, source, obs)
	rawAgenda, err := json.Marshal(result.Agenda)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: agenda is not JSON-encodable: %w", tool, err))
	}
	bindingAnchorClause := wsreview.ReadAgentsBindingAnchor(record.Root).PrepClause()
	todos := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:          result.Verdict.Delegation,
		BranchPlan:          result.Verdict.BranchPlan,
		ReviewAlloc:         result.Verdict.ReviewAlloc,
		ReviewPhase:         result.Verdict.ReviewPhase,
		ReviewOverride:      result.Verdict.ReviewOverride,
		NeedReview:          result.Verdict.NeedReview,
		BindingAnchorClause: bindingAnchorClause,
		RouteFactsStatus:    source.Status,
	})
	if err := s.sessions.enterMode(sessionKey, "implement", rawAgenda, todos); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if clause := strings.TrimSpace(bindingAnchorClause); clause != "" {
		result.Raw += "Binding Anchor: " + strings.TrimRight(clause, ", ") + ".\n"
	}
	keys := make([]string, 0, len(todos))
	for _, todo := range todos {
		keys = append(keys, todo.Key)
	}
	result.Raw += "Installed todos: " + strings.Join(keys, ", ") + ". Advance via todo.check to view the next step's full instruction; inspect full instructions with todo.list(mode: \"full\") or todo.read(key).\n"
	if input.Format == "json" {
		text, err := implementResultJSON(result)
		return toolTextResponse(id, text, err)
	}
	raw := result.Raw
	if s.reviewNudgeWanted(sessionKey) && !s.rootIsPlain(record.Root) {
		if reviewNudge := s.reviewWatermarkNudge(record.Root, sessionKey); reviewNudge != "" {
			raw += "review-watermark: " + reviewNudge + "\n"
		}
	}
	return toolTextResponse(id, raw, nil)
}

func (s *Server) handleTodoAdd(id json.RawMessage, args map[string]any) response {
	const tool = "todo.add"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := rawStringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	title, err := rawStringArg(tool, "title", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	instruction, err := todoInstructionArg(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	position := "end"
	if raw, ok := args["position"]; ok && raw != nil {
		if str, ok := raw.(string); ok {
			position = str
		}
	}
	if position != "end" && position != "before" && position != "after" {
		return toolTextResponse(id, "", fmt.Errorf("%s: position must be one of end, before, after", tool))
	}
	refKeyRaw, refKeyPresent := args["ref_key"]
	refKey, _ := refKeyRaw.(string)
	if position == "end" {
		if refKeyPresent {
			return toolTextResponse(id, "", fmt.Errorf("%s: ref_key must be omitted when position is end", tool))
		}
		if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
			return todoAppend(list, normalizedKey, title, todoPending, instruction)
		}); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		return toolTextResponse(id, fmt.Sprintf("todo added: %s\n", normalizedKey), nil)
	}
	if refKey == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: ref_key is required when position is %s", tool, position))
	}
	if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoInsert(list, refKey, normalizedKey, title, todoPending, instruction, position == "after")
	}); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, fmt.Sprintf("todo added: %s\n", normalizedKey), nil)
}

func (s *Server) handleTodoCheck(id json.RawMessage, args map[string]any) response {
	const tool = "todo.check"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := rawStringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	statusRaw, _ := args["status"].(string)
	status, err := parseTodoStatus(strings.TrimSpace(statusRaw))
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if strings.TrimSpace(statusRaw) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: status is required", tool))
	}
	updated, err := s.sessions.mutateTodosResult(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoCheck(list, normalizedKey, status)
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, fmt.Sprintf("todo %s: %s\n%s\n", status, normalizedKey, renderTodosCheckpoint(updated, normalizedKey)), nil)
}

func (s *Server) handleTodoErase(id json.RawMessage, args map[string]any) response {
	const tool = "todo.erase"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := rawStringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoErase(list, normalizedKey)
	}); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, fmt.Sprintf("todo erased: %s\n", normalizedKey), nil)
}

func (s *Server) handleTodoClear(id json.RawMessage, args map[string]any) response {
	const tool = "todo.clear"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	doneOnly, _ := args["done_only"].(bool)
	if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoClear(list, doneOnly), nil
	}); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if doneOnly {
		return toolTextResponse(id, "done todos cleared\n", nil)
	}
	return toolTextResponse(id, "todos cleared\n", nil)
}

func (s *Server) handleTodoList(id json.RawMessage, args map[string]any) response {
	const tool = "todo.list"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	record, ok := s.sessions.readState(sessionKey, partTodos)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: session key not found: %s", tool, sessionKey))
	}
	full := strings.TrimSpace(strings.ToLower(fmt.Sprint(args["mode"]))) == "full"
	return toolTextResponse(id, renderTodos(record.Todos, full)+"\n", nil)
}

func (s *Server) handleTodoRead(id json.RawMessage, args map[string]any) response {
	const tool = "todo.read"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := rawStringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	record, ok := s.sessions.readState(sessionKey, partTodos)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: session key not found: %s", tool, sessionKey))
	}
	item, err := todoRead(record.Todos, key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolJSONResponse(id, item, nil)
}

func (s *Server) handleTodoReorder(id json.RawMessage, args map[string]any) response {
	const tool = "todo.reorder"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	span, _ := args["span"].(map[string]any)
	if span == nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: span {from_key, to_key} is required", tool))
	}
	fromKey, _ := span["from_key"].(string)
	toKey, _ := span["to_key"].(string)
	if fromKey == "" || toKey == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: span.from_key and span.to_key are required", tool))
	}
	position, _ := args["position"].(map[string]any)
	if position == nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: position {before|after: ref_key} is required", tool))
	}
	var refKey string
	var after bool
	if v, ok := position["before"].(string); ok && v != "" {
		refKey, after = v, false
	} else if v, ok := position["after"].(string); ok && v != "" {
		refKey, after = v, true
	} else {
		return toolTextResponse(id, "", fmt.Errorf("%s: position must set either before or after to a ref_key", tool))
	}
	if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoReorder(list, fromKey, toKey, refKey, after)
	}); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, "todo span reordered\n", nil)
}
