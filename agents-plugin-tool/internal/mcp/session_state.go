package mcp

import (
	"fmt"
	"strings"
	"unicode/utf8"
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
const implementReviewLaunchClause = "Use fresh read-only reviewers via agent.spawn_playbook when advertised; otherwise playbook.render and your spawn idiom. Include `Reviewer tier: <size>` (the effective assigned tier) in each reviewer prompt. If a reviewer tier exceeds your own, or agent.spawn* refuses a higher tier, clamp its :<size> to your own tier and record the downgrade under omitted:; clamping does not introduce a scope-selection round. Only eligible medium-tier executions—reviewers downscoped from a nominal large tier, or the lite allocation—apply the shared high-risk escalation trigger; medium-native lenses and large runs do not: when the actual diff changes concurrency, locking, lifecycle, or timeout/cancellation/retry-backoff; durable storage, migrations, or cross-version compatibility; auth, credentials, ACLs, sandbox/write-confinement, or security boundaries; public API/wire/protocol contracts; or destructive operations, installers, or process-control paths, include the exact line `escalation: uncapped large review-handler required — <boundary; file:line evidence>` in the findings artifact, including clean artifacts."
const implementReviewOwnArtifactClause = "Do not pre-generate artifact paths; each reviewer writes under its own session and returns the path to read. Before the terminal report, inspect every reviewer artifact, including clean artifacts, for that signal and relay any emitted line verbatim, recording `escalated_lenses:` as `all` for a lite-origin signal or the emitting lens name(s) (`correctness`, `performance`, or `correctness, performance`) for a medium-clamped full signal; omit it when no signal was emitted. When present, the Lead must dispatch an uncapped large review-handler branch review with `Escalated lenses:` set to that value and obtain clearance before merge: `all` requires uncapped four-`:large` lens clearance over the exact final candidate range, while flagged lens names require uncapped `:large` clearance of only the flagged lens(es) over that exact final candidate range; a lite or tier-clamped review is not clearance, and do not redispatch once that required clearance covers the exact final candidate range."
const implementReviewFixClause = "Verify each Critical/Important finding against code and stated contract first. Fix valid in-envelope findings yourself (elevated orchestrators may assign bounded repair leaves; no relay-only wrapper), decline factually false premises under unresolved: with file:line evidence, and escalate spec/surrounding-code resilience boundary calls to the lead with surrounding-code context. Note Minor in summary only."
const implementReviewRoundsClause = "At most two rounds. Round 2 uses a fresh reviewer with Round 1's findings path, declined/deferred items, Accepted dispositions for lead-accepted deferrals, and repair range <prior-sha>..<head>, locked strictly to prior finding closure, lead-accepted deferrals, and Critical or in-envelope regressions introduced by the repair diff. Escalate spec/surrounding-code resilience boundary calls to the lead. An unresolved valid Critical after Round 2 stops the run (blocked / retry)."
const implementReviewLiteClause = "One pass, no re-review: fix valid in-envelope Critical/Important findings once; an unfixable valid Critical stops (blocked / retry). Record unfixed Important, factually false premises (file:line evidence), or lead-accepted deferrals under `unresolved:`."
const implementReviewNoStampClause = "Do not call review.stamp on impl/* branches; stamping is lead-only on the configured review track."

func implementReviewInstruction(verdict implementTodoVerdict) string {
	if isBranchStop(verdict) {
		return fmt.Sprintf("Do not start review before implementation can run; resolve the branch blocker first: %s.", firstNonEmpty(verdict.BranchPlan.Reason, "branch action is blocked"))
	}
	return implementReviewAllocationInstruction(verdict)
}

func implementReviewAllocationInstruction(verdict implementTodoVerdict) string {
	if verdict.ReviewAlloc == implementReviewAllocNone {
		return "Dispatch no reviewer; record the skip reason under omitted:. " + implementReviewNoStampClause
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(verdict.ReviewAlloc)), "partitioned:") {
		return fmt.Sprintf("Dispatch %s reviewers in parallel at large (supply ticket path, branch, and commit range <base>..<head>). %s %s %s %s %s", formatReviewPartitions(verdict.ReviewAlloc), implementReviewLaunchClause, implementReviewOwnArtifactClause, implementReviewFixClause, implementReviewRoundsClause, implementReviewNoStampClause)
	}
	if strings.EqualFold(strings.TrimSpace(verdict.ReviewAlloc), implementReviewAllocLite) {
		return fmt.Sprintf("After verification, skip routing for 0-cost deterministic fast-paths (review_phase=off, plain folder, explicit override, Mandatory full: yes, PureDocsRange, or unchanged-scope Retry:). Otherwise spawn read-only `review-router:small` with a compact packet (Caller, Target <base>..<head>, diff --stat, changed files, Route Facts, existing knobs) and follow its decision: `skip` (router records `routed_skip` receipt via `review.receipt` before returning; record matched_rules and rationale under omitted:); `lite` (run `code-review-lite` for correctness/test integrity, plus `code-review-performance:medium` in parallel when the router includes `performance`); `selective` (dispatch the router's targeted `:large` lenses, up to two rounds; if your tier clamps `:large`, directly emit `escalation:` and `escalated_lenses:` from those selective lenses); or `full` (dispatch all four `:large` lenses `code-review-correctness`, `code-review-fit`, `code-review-test`, and `code-review-performance`, up to two rounds). Supply ticket path, branch, and commit range <base>..<head>. %s %s %s For lite: %s For selective/full: %s %s", implementReviewLaunchClause, implementReviewOwnArtifactClause, implementReviewFixClause, implementReviewLiteClause, implementReviewRoundsClause, implementReviewNoStampClause)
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
