package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
)

// implementReviewAllocNone is the allocation when no per-phase review runs.
const implementReviewAllocNone = "none"

// implementReviewAllocLite is the allocation for the review_phase lite tier:
// parallel medium-tier correctness/test and runtime performance reviewers, one
// pass with no re-review.
const implementReviewAllocLite = "lite"

// normalizeReviewPhase maps the resolved review_phase config value to "off",
// "lite", or "full"; an unset or unknown value (including the retired "on") is
// "lite", matching the builtin default.
func normalizeReviewPhase(value string) string {
	switch v := strings.ToLower(strings.TrimSpace(value)); v {
	case "off", "full":
		return v
	default:
		return "lite"
	}
}

// deriveImplementReviewAlloc honors explicit overrides, skips review when off,
// pairs lite review with runtime performance review, and gives full review all
// four lenses. Explicit partition overrides retain the risk-selected breadth.
func deriveImplementReviewAlloc(n normalizedImplementFacts) string {
	if n.ReviewOverride != "" && n.ReviewOverride != "auto" {
		switch n.ReviewOverride {
		case "partitioned":
			return partitionedReviewAlloc(n)
		default:
			return n.ReviewOverride
		}
	}
	switch n.ReviewPhase {
	case "off":
		return implementReviewAllocNone
	case "full":
		return "partitioned: correctness, fit, test, performance"
	default:
		return implementReviewAllocLite
	}
}

func implementReviewPartitions(n normalizedImplementFacts) []string {
	parts := []string{}
	if materialRisk(n.CorrectnessRisk) || materialRisk(n.SecurityOrContractRisk) || n.NewTypeContract == "yes" || n.NewPublicSymbol == "yes" {
		parts = append(parts, "correctness")
	}
	if materialRisk(n.FitRisk) || n.Surface == "cross-module" || n.ReusePoints == "unconfirmed" {
		parts = append(parts, "fit")
	}
	if materialRisk(n.TestRisk) || n.TestSurface == "new-files" {
		parts = append(parts, "test")
	}
	return parts
}

func partitionedReviewAlloc(n normalizedImplementFacts) string {
	parts := implementReviewPartitions(n)
	if len(parts) == 0 {
		parts = append(parts, "correctness")
	}
	return "partitioned: " + strings.Join(parts, ", ")
}

func materialRisk(value string) bool {
	return value == "moderate" || value == "high"
}

func deriveImplementDocMode(n normalizedImplementFacts) string {
	if n.DocModePolicy == "skip-with-reason" && n.DocReason != "" {
		return "skipped"
	}
	return "standard"
}

// implementTargetBranchName builds the canonical implementation branch name
// for a given merge root and scope slug: "impl/" followed by the merge root
// (if any) and the slug (<=15 characters recommended, not enforced), with any
// "/" in scopeSlug sanitized to "-" (the stem must stay single-segment so
// parseImplBranchRoot's split-on-last-slash parse is never ambiguous) and any
// trailing "-" trimmed. Both branch-plan derivation and enter-implement
// observation must use this single helper so the two never construct
// diverging target-branch names.
func implementTargetBranchName(mergeRoot, scopeSlug string) string {
	stem := strings.ReplaceAll(scopeSlug, "/", "-")
	stem = strings.TrimRight(stem, "-")
	if mergeRoot == "" {
		return "impl/" + stem
	}
	return "impl/" + mergeRoot + "/" + stem
}

// parseImplBranchRoot parses an "impl/"-prefixed branch name into its merge
// root and stem. ok is true only when branch has the "impl/" prefix and the
// remainder contains at least one "/" (i.e. a merge-root segment is present);
// the split happens on the LAST "/", so a merge root that itself contains "/"
// (e.g. a nested branch name) is preserved intact.
func parseImplBranchRoot(branch string) (root, stem string, ok bool) {
	const prefix = "impl/"
	if !strings.HasPrefix(branch, prefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(branch, prefix)
	idx := strings.LastIndex(rest, "/")
	if idx < 0 {
		return "", "", false
	}
	return rest[:idx], rest[idx+1:], true
}

// implementMergeRootFor derives the merge root for a given current branch
// using the same 3-way rule deriveImplementBranchPlan applies: a fresh
// (non-impl/-, non-implement/-prefixed) branch is its own merge root; a
// name-rooted "impl/<root>/<stem>" branch yields the parsed root; a rootless
// "impl/<stem>" or any "implement/<stem>" branch yields "" (legacy path,
// merge target comes solely from caller policy). Used by route.resolve_implement's
// preflight to build the correct target branch name before the real
// observation is taken.
func implementMergeRootFor(currentBranch string) string {
	if !strings.HasPrefix(currentBranch, "impl/") && !strings.HasPrefix(currentBranch, "implement/") {
		return currentBranch
	}
	if root, _, ok := parseImplBranchRoot(currentBranch); ok {
		return root
	}
	return ""
}

// deriveImplementBranchPlan implements a 3-way split on the observed current
// branch:
//  1. Not "impl/"- or "implement/"-prefixed -> create: merge root is the
//     current branch itself (may contain "/"), the D/F ref-conflict guard
//     applies only here since this is the only path that mints a brand-new
//     nested ref.
//  2. "impl/<root>/<stem>" (root present) -> name-rooted: the branch NAME is
//     the authoritative merge-root source, never the caller's
//     policy.branch.merge_target; a diverging caller value is reconciled to
//     the name-root with a warning rather than silently honored.
//  3. Rootless "impl/<stem>" or any "implement/<stem>" -> unchanged legacy
//     path: merge target comes solely from policy.branch.merge_target, empty
//     still stops-and-asks. This path's behavior is byte-for-byte identical
//     to the pre-encoding resolver.
func deriveImplementBranchPlan(n normalizedImplementFacts, obs implementBranchObservation) implementBranchPlan {
	if !validObservedBranch(obs.CurrentBranch) {
		return implementBranchPlan{
			CurrentBranch: obs.CurrentBranch,
			StartCommit:   obs.StartCommit,
			MergeConfirm:  n.MergeConfirmPolicy,
			Action:        "stop",
			Reason:        "current branch is unavailable or detached",
		}
	}

	isImpl := strings.HasPrefix(obs.CurrentBranch, "impl/")
	isImplement := strings.HasPrefix(obs.CurrentBranch, "implement/")

	if !isImpl && !isImplement {
		mergeRoot := obs.CurrentBranch
		targetBranch := implementTargetBranchName(mergeRoot, n.ScopeSlug)
		plan := implementBranchPlan{
			CurrentBranch: obs.CurrentBranch,
			TargetBranch:  targetBranch,
			StartCommit:   obs.StartCommit,
			MergeTarget:   mergeRoot,
			MergeConfirm:  n.MergeConfirmPolicy,
		}
		if obs.MergeRootRefConflict != "" {
			plan.Action = "stop"
			plan.Reason = fmt.Sprintf("existing branch %q conflicts with creating %q", obs.MergeRootRefConflict, targetBranch)
			return plan
		}
		// A leftover target branch is invisible to the D/F ref-conflict check
		// above (that scans ancestor segments, not the exact target), so resolve
		// it here under the ahead-of-merge-root guard. A fully-landed remnant
		// (the failed-`branch -d` cleanup of a just-succeeded merge) is deleted
		// and recreated for a clean re-entry; a leftover carrying un-landed
		// unique work is a genuine collision that stops, never a silent discard.
		if obs.TargetExists {
			if obs.TargetAheadOfMergeRoot > 0 {
				if n.IdentityVouch != nil && n.TicketStem != "" &&
					n.IdentityVouch.Branch == targetBranch && n.IdentityVouch.TicketStem == n.TicketStem {
					plan.Action = "checkout"
					plan.Reason = "lead vouched target branch identity; check out the existing branch without discarding unmerged work"
					return plan
				}
				_, suspectedStem, _ := parseImplBranchRoot(targetBranch)
				plan.Action = "stop"
				plan.SuspectedOwnerStem = firstNonEmpty(suspectedStem, "unknown")
				plan.Reason = fmt.Sprintf(
					"target implementation branch %q already exists with %d unmerged commit(s) ahead of merge root %q; creating over it would discard un-landed work (not overridable by allow_rename)",
					targetBranch, obs.TargetAheadOfMergeRoot, mergeRoot)
				return plan
			}
			plan.Action = "recreate"
			plan.Reason = fmt.Sprintf(
				"leftover fully-landed implementation branch %q has no commits ahead of merge root %q; delete and recreate for a clean re-entry",
				targetBranch, mergeRoot)
			return plan
		}
		plan.Action = "create"
		plan.Reason = "current branch is not an implementation branch"
		return plan
	}

	if root, _, ok := parseImplBranchRoot(obs.CurrentBranch); ok {
		mergeRoot := root
		targetBranch := implementTargetBranchName(mergeRoot, n.ScopeSlug)
		plan := implementBranchPlan{
			CurrentBranch: obs.CurrentBranch,
			TargetBranch:  targetBranch,
			StartCommit:   obs.StartCommit,
			MergeTarget:   mergeRoot,
			MergeConfirm:  n.MergeConfirmPolicy,
		}
		if n.MergeTargetPolicy != "" && n.MergeTargetPolicy != mergeRoot {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf(
				"policy.branch.merge_target %q ignored (implementation branch name encodes merge root %q)",
				n.MergeTargetPolicy, mergeRoot))
		}
		return finishImplementBranchPlanTail(plan, n, obs, targetBranch)
	}

	// Rootless "impl/<stem>" or any "implement/<stem>": unchanged legacy path.
	targetBranch := implementTargetBranchName("", n.ScopeSlug)
	plan := implementBranchPlan{
		CurrentBranch: obs.CurrentBranch,
		TargetBranch:  targetBranch,
		StartCommit:   obs.StartCommit,
		MergeTarget:   n.MergeTargetPolicy,
		MergeConfirm:  n.MergeConfirmPolicy,
	}
	if plan.MergeTarget == "" {
		plan.Action = "stop"
		plan.Reason = "merge target required while already on an implementation branch"
		return plan
	}
	return finishImplementBranchPlanTail(plan, n, obs, targetBranch)
}

// finishImplementBranchPlanTail applies the shared continue/rename/stop
// comparison logic once a branch's mergeRoot and targetBranch are known,
// regardless of which of the 3 deriveImplementBranchPlan paths produced them.
func finishImplementBranchPlanTail(plan implementBranchPlan, n normalizedImplementFacts, obs implementBranchObservation, targetBranch string) implementBranchPlan {
	if obs.CurrentBranch == targetBranch {
		if obs.AheadOfMergeRoot == 0 && obs.BehindMergeRoot > 0 {
			plan.Action = "stop"
			plan.Reason = fmt.Sprintf(
				"current implementation branch %q has no commits outside merge root %q and is %d commit(s) behind it; an identity vouch cannot fix an empty stale branch - a pooled caller must worktree.release this checkout, worktree.acquire on the current base, and re-run route.resolve_implement so the create path can recreate the stale branch, while an in-root caller must switch this root to %q and route again",
				obs.CurrentBranch, plan.MergeTarget, obs.BehindMergeRoot, plan.MergeTarget)
			return plan
		}
		plan.Action = "continue"
		plan.Reason = "current implementation branch matches target scope"
		return plan
	}
	vouched := n.IdentityVouch != nil && n.TicketStem != "" &&
		n.IdentityVouch.TicketStem == n.TicketStem && n.IdentityVouch.Branch == obs.CurrentBranch
	if obs.AheadOfMergeRoot > 0 && !vouched {
		_, suspectedStem, _ := parseImplBranchRoot(obs.CurrentBranch)
		plan.Action = "stop"
		plan.SuspectedOwnerStem = firstNonEmpty(suspectedStem, "unknown")
		plan.Reason = fmt.Sprintf(
			"current implementation branch has %d unmerged commit(s) ahead of merge root %q and target scope %q differs from suspected prior work %q; starting here would mix ticket work (not overridable by allow_rename)",
			obs.AheadOfMergeRoot, plan.MergeTarget, firstNonEmpty(n.TicketStem, "unspecified"), plan.SuspectedOwnerStem)
		return plan
	}
	// Only name-rooted targets have a measured ahead count; a legacy target's
	// default zero is not landing evidence. Recreation leaves the vouched
	// current branch and its tracking untouched, so rename policy is irrelevant.
	if _, _, nameRooted := parseImplBranchRoot(targetBranch); vouched && nameRooted && obs.TargetExists && obs.TargetAheadOfMergeRoot == 0 {
		plan.Action = "recreate"
		plan.Reason = fmt.Sprintf(
			"leftover fully-landed implementation branch %q has no commits ahead of merge root %q; delete and recreate for a clean re-entry",
			targetBranch, plan.MergeTarget)
		return plan
	}
	// Other canonical-name collisions remain blocking; sharing/tracking state
	// keeps a vouched branch in place only when the target does not exist.
	if vouched && !obs.TargetExists && (obs.Upstream != "" || obs.Ahead != 0 || obs.Behind != 0 || n.AllowRename != "yes") {
		plan.Action = "continue"
		plan.TargetBranch = obs.CurrentBranch
		plan.Reason = "lead vouched branch identity; continue in place because rename is disabled or branch has tracking state"
		return plan
	}
	if n.AllowRename != "yes" {
		plan.Action = "stop"
		plan.Reason = "current implementation branch differs from target scope and rename is not allowed"
		return plan
	}
	if obs.TargetExists {
		plan.Action = "stop"
		plan.Reason = "target implementation branch already exists"
		return plan
	}
	if obs.Upstream != "" || obs.Ahead != 0 || obs.Behind != 0 {
		plan.Action = "stop"
		plan.Reason = "current implementation branch has upstream/tracking state; rename is ambiguous"
		return plan
	}
	plan.Action = "rename"
	plan.Reason = "current implementation branch differs from target scope and rename is allowed"
	return plan
}

// implementNextInstruction leads with the route-facts outcome when there is
// one to report, because it is the sentence that decides whether the run
// proceeds at all: a worker's stop protocol keys off "missing route facts",
// and an ad-hoc run needs to be told that its contract is the description it
// was handed rather than a plan it should go looking for.
func implementNextInstruction(verdict implementVerdict, source implementRouteFactsSource) string {
	return implementRouteFactsPreamble(source) + implementBranchNextInstruction(verdict)
}

func implementRouteFactsPreamble(source implementRouteFactsSource) string {
	switch {
	case routeFactsMissing(source.Status):
		return fmt.Sprintf("Stop and report missing route facts: %s. Report blocked with `proposed_resolution: run ticket-handler populate-facts on %s, passing the explicit commit branch`; the facts are populated once at ticket authoring, so a run that reaches this point was handed over out of order, and you do not re-derive them here. ", source.Detail, firstNonEmpty(source.Ticket, "<ticket path>"))
	case source.Status == "ad-hoc":
		return "Ad-hoc target: the description in your task block is the contract, and no ticket is read. Proceed from it and stop only on your stop protocol's closed list. "
	default:
		return ""
	}
}

func implementBranchNextInstruction(verdict implementVerdict) string {
	nextAfterBranch := implementNextAfterBranch(verdict)
	switch verdict.BranchPlan.Action {
	case "stop":
		if verdict.BranchPlan.SuspectedOwnerStem != "" {
			branch := verdict.BranchPlan.CurrentBranch
			if !strings.HasPrefix(branch, "impl/") && !strings.HasPrefix(branch, "implement/") {
				branch = verdict.BranchPlan.TargetBranch
			}
			return fmt.Sprintf(
				"Stop before source edits and report the branch identity blocker to the lead. Only the lead may judge whether %s's unmerged work belongs to the target ticket and supply policy.branch.identity_vouch with branch and ticket_stem on re-invocation; the worker must not self-authorize. Suspected prior owner (branch-name encoded, best-effort): %s.",
				branch, verdict.BranchPlan.SuspectedOwnerStem)
		}
		return "Stop before source edits. Report the branch safety blocker in Branch Action and ask for the missing policy or branch cleanup."
	case "create":
		return fmt.Sprintf("Create %s from %s before source edits, then %s", verdict.BranchPlan.TargetBranch, verdict.BranchPlan.MergeTarget, nextAfterBranch)
	case "recreate":
		return fmt.Sprintf("Delete the leftover fully-landed branch %s (git branch -d, which the empty ahead-count above makes safe), recreate it from %s before source edits, then %s", verdict.BranchPlan.TargetBranch, verdict.BranchPlan.MergeTarget, nextAfterBranch)
	case "checkout":
		return fmt.Sprintf("Check out the lead-vouched existing branch %s without force or reset before source edits; stop and report the blocker without discarding work if checkout fails. After checkout succeeds, %s", verdict.BranchPlan.TargetBranch, nextAfterBranch)
	case "rename":
		return fmt.Sprintf("Rename the current branch to %s before source edits, then %s", verdict.BranchPlan.TargetBranch, nextAfterBranch)
	case "continue":
		return fmt.Sprintf("Continue on %s, then %s", verdict.BranchPlan.CurrentBranch, nextAfterBranch)
	default:
		return "Stop before source edits. Report that the branch action is unrecognized."
	}
}

func implementNextAfterBranch(verdict implementVerdict) string {
	if implementReviewScopeQueryEligible(verdict.ReviewPhase, verdict.ReviewOverride) {
		return "execute the installed Edit todo, pause for the lead review-scope decision, execute only the selected skip/lite/full option, and then the final action gate in order."
	}
	if !verdict.NeedReview {
		return "execute the installed Edit todo and the final action gate in order; per-phase review is off (review_phase), so no reviewer is dispatched."
	}
	if verdict.ReviewAlloc == implementReviewAllocLite {
		return "execute the installed Edit todo, the one-pass lite review, and the final action gate in order."
	}
	return fmt.Sprintf("execute the installed Edit todo, %s review, and the final action gate in order.", verdict.ReviewAlloc)
}

func implementConditions(n normalizedImplementFacts, source implementRouteFactsSource) []string {
	conditions := []string{
		"span=" + n.Span,
		"surface=" + n.Surface,
		"new-public-symbol=" + n.NewPublicSymbol,
		"new-type-contract=" + n.NewTypeContract,
		"test-surface=" + n.TestSurface,
		"reuse-points=" + n.ReusePoints,
		"side-effect-risk=" + n.SideEffectRisk,
		"correctness-risk=" + n.CorrectnessRisk,
		"fit-risk=" + n.FitRisk,
		"test-risk=" + n.TestRisk,
		"security-or-contract-risk=" + n.SecurityOrContractRisk,
		"review-override=" + n.ReviewOverride,
		"review-phase=" + n.ReviewPhase,
		"doc-mode-policy=" + n.DocModePolicy,
	}
	conditions = append(conditions, "route-facts="+source.Status, "merge-confirm="+n.MergeConfirmPolicy)
	if n.DocModePolicy == "skip-with-reason" {
		conditions = append(conditions, "doc-reason="+n.DocReason)
	}
	return conditions
}

func implementReason(n normalizedImplementFacts, reviewAlloc string) string {
	return fmt.Sprintf("delegation=%s; review=%s; surface=%s; span=%s; side-effect-risk=%s", implementDelegationMode, reviewAlloc, n.Surface, n.Span, n.SideEffectRisk)
}

func renderImplementRaw(result implementResult) string {
	var b strings.Builder
	v := result.Verdict
	fmt.Fprintf(&b, "Implementation Verdict\n")
	if v.BranchPlan.Action == "stop" {
		fmt.Fprintf(&b, "Branch Action: stop - %s\n", v.BranchPlan.Reason)
	} else {
		fmt.Fprintf(&b, "Branch Action: %s %s\n", v.BranchPlan.Action, firstNonEmpty(v.BranchPlan.TargetBranch, v.BranchPlan.CurrentBranch))
	}
	fmt.Fprintf(&b, "Merge Target: %s\n", firstNonEmpty(v.BranchPlan.MergeTarget, "n/a"))
	fmt.Fprintf(&b, "Merge Confirm: %s\n", implementMergeConfirmText(v.BranchPlan))
	fmt.Fprintf(&b, "Review Allocation: %s\n", v.ReviewAlloc)
	if v.BranchPlan.Action != "continue" || strings.HasPrefix(result.NextInstruction, "Stop and report missing route facts:") {
		fmt.Fprintf(&b, "Next: %s\n", result.NextInstruction)
	}
	fmt.Fprintf(&b, "Target: %s\n", firstNonEmpty(result.Target.Label, result.Target.TicketStem, result.Target.TicketPath, "n/a"))
	fmt.Fprintf(&b, "Scope: %s\n", result.Scope)
	fmt.Fprintf(&b, "Route Facts: %s\n", result.RouteFacts)
	fmt.Fprintf(&b, "Reason: %s\n", result.Reason)
	if len(result.Warnings) > 0 {
		b.WriteString("Warnings:\n")
		for _, warning := range result.Warnings {
			fmt.Fprintf(&b, "- %s\n", warning)
		}
	}
	return b.String()
}

func implementMergeConfirmText(plan implementBranchPlan) string {
	return firstNonEmpty(plan.MergeConfirm, "ask")
}

func implementResultJSON(result implementResult) (string, error) {
	raw, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw) + "\n", nil
}

func slugifyImplementScope(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		keep := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if keep {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "implementation"
	}
	return out
}
