package mcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// aheadOfMergeRootCount returns the number of commits currentBranch carries
// ahead of mergeRoot's merge-base with currentBranch. Callers must surface an
// error: treating an unverifiable branch as clean would let unrelated ticket
// work be mixed precisely when the safety check cannot run.
func branchDivergenceFromMergeRoot(client wsgit.Client, root, mergeRoot, currentBranch string) (ahead, behind int, err error) {
	// These are local branch identities, not arbitrary revisions. A same-named
	// tag must not shadow either branch and make unique work look fully landed.
	mergeRootRef := "refs/heads/" + mergeRoot
	currentBranchRef := "refs/heads/" + currentBranch
	out, err := client.Runner.RunGit(context.Background(), root, "rev-list", "--left-right", "--count", currentBranchRef+"..."+mergeRootRef, "--")
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("parse branch divergence: invalid commit counts %q", strings.TrimSpace(string(out)))
	}
	ahead, aheadErr := strconv.Atoi(fields[0])
	behind, behindErr := strconv.Atoi(fields[1])
	if aheadErr != nil || behindErr != nil || ahead < 0 || behind < 0 {
		return 0, 0, fmt.Errorf("parse branch divergence: invalid commit counts %q", strings.TrimSpace(string(out)))
	}
	return ahead, behind, nil
}

func aheadOfMergeRootCount(client wsgit.Client, root, mergeRoot, currentBranch string) (int, error) {
	ahead, _, err := branchDivergenceFromMergeRoot(client, root, mergeRoot, currentBranch)
	return ahead, err
}

// Closure never merges. Warn without blocking closure when integration is
// outstanding or cannot be verified, so Git errors cannot silently hide it.
func implementCloseMergeReviewNudge(client wsgit.Client, root string) string {
	obs, err := observeImplementBranch(client, root, "")
	if err != nil {
		return fmt.Sprintf("Warning: could not verify implementation merge state: %v. After committing closure, report the retained branch to the lead for integration review; do not merge from the worker.", err)
	}
	mergeRoot, stem, ok := parseImplBranchRoot(obs.CurrentBranch)
	if !ok || obs.AheadOfMergeRoot <= 0 {
		return ""
	}
	return fmt.Sprintf("Warning: %s remains unmerged into %s. This tool performed no merge. After the close-move commit lands, the worker reports the branch; the lead integrates it with git.merge under merge_confirm. Do not merge from the worker.", "impl/"+mergeRoot+"/"+stem, mergeRoot)
}

// client runs git under the caller's environment.
func observeImplementBranch(client wsgit.Client, root string, targetBranch string) (implementBranchObservation, error) {
	status, err := client.Status(context.Background(), root)
	if err != nil {
		return implementBranchObservation{}, err
	}
	obs := implementBranchObservation{
		CurrentBranch: status.Branch.Head,
		StartCommit:   status.Branch.OID,
		Upstream:      status.Branch.Upstream,
		Ahead:         status.Branch.Ahead,
		Behind:        status.Branch.Behind,
	}
	if validObservedBranch(obs.CurrentBranch) {
		mergeRoot := implementMergeRootFor(obs.CurrentBranch)
		if mergeRoot != "" && mergeRoot != obs.CurrentBranch {
			count, behind, err := branchDivergenceFromMergeRoot(client, root, mergeRoot, obs.CurrentBranch)
			if err != nil {
				return implementBranchObservation{}, fmt.Errorf("verify implementation branch ahead state: %w", err)
			}
			obs.AheadOfMergeRoot = count
			obs.BehindMergeRoot = behind
		}
	}
	if targetBranch != "" {
		if _, err := client.Runner.RunGit(context.Background(), root, "rev-parse", "--verify", "--quiet", "refs/heads/"+targetBranch); err == nil {
			obs.TargetExists = true
			// A leftover target branch is only safe to delete-and-recreate when
			// it holds no unique work; measure its own ahead-of-merge-root count
			// so the create path never discards un-landed commits. Fail closed
			// exactly like the current-branch check: an unverifiable leftover is
			// not assumed clean.
			if mergeRoot := implementMergeRootFor(targetBranch); mergeRoot != "" && mergeRoot != targetBranch {
				count, behind, err := branchDivergenceFromMergeRoot(client, root, mergeRoot, targetBranch)
				if err != nil {
					return implementBranchObservation{}, fmt.Errorf("verify leftover target branch ahead state: %w", err)
				}
				obs.TargetAheadOfMergeRoot = count
				obs.TargetBehindMergeRoot = behind
			}
		}
		segments := strings.Split(targetBranch, "/")
		for i := 1; i < len(segments); i++ {
			ancestor := strings.Join(segments[:i], "/")
			if _, err := client.Runner.RunGit(context.Background(), root, "rev-parse", "--verify", "--quiet", "refs/heads/"+ancestor); err == nil {
				obs.MergeRootRefConflict = ancestor
				break
			}
		}
	}
	return obs, nil
}

// implementDelegationMode is the single execution mode this resolver emits. The
// caller of route.resolve_implement is the worker that executes the unit of
// work, so there is no second axis to derive: the previous direct-edit mode
// existed only for a caller that edited source inline instead of delegating,
// and the review allocation it enabled would have had that caller review its
// own edits. Any review that is allocated is therefore independent; whether one
// is allocated at all is the review_phase knob (see deriveImplementReviewAlloc).
//
// The value names how the caller was reached — the work was delegated to it —
// not what the caller does with it: the caller edits source itself. Nothing
// downstream branches on the value; it stays a stable field so a stored agenda
// keeps its shape, and no emitted todo title repeats it.
const implementDelegationMode = "delegated"

func resolveImplement(input implementInput, source implementRouteFactsSource, obs implementBranchObservation) implementResult {
	input.Facts = source.Facts
	n, warnings := normalizeImplementFacts(input)
	target := implementResultTarget{
		Kind:       input.Target.Kind,
		Label:      input.Target.Label,
		TicketStem: input.Target.TicketStem,
		TicketPath: input.Target.TicketPath,
		ScopeLabel: input.Target.ScopeLabel,
		ScopeSlug:  n.ScopeSlug,
	}
	reviewAlloc := deriveImplementReviewAlloc(n)
	docMode := deriveImplementDocMode(n)
	branchPlan := deriveImplementBranchPlan(n, obs)
	warnings = append(warnings, branchPlan.Warnings...)
	if (branchPlan.Action == "create" || branchPlan.Action == "recreate") && n.MergeTargetPolicy != "" && branchPlan.CurrentBranch == branchPlan.MergeTarget {
		warnings = append(warnings, fmt.Sprintf("policy.branch.merge_target %q ignored (not on an implementation branch: impl/*, or legacy implement/*); derived from current branch %q", n.MergeTargetPolicy, branchPlan.MergeTarget))
	}
	if routeFactsMissing(source.Status) {
		warnings = append(warnings, "route facts "+implementRouteFactsLine(source)+"; every fact resolved to unknown")
	}
	conditions := implementConditions(n, source)
	reason := implementReason(n, reviewAlloc)
	verdict := implementVerdict{
		ReviewPhase:    n.ReviewPhase,
		ReviewOverride: n.ReviewOverride,
		Delegation:     implementDelegationMode,
		BranchPlan:     branchPlan,
		ReviewAlloc:    reviewAlloc,
		NeedReview:     reviewAlloc != implementReviewAllocNone,
		DocMode:        docMode,
	}
	agenda := implementAgenda{
		Delegation:  implementDelegationMode,
		BranchPlan:  branchPlan,
		ReviewAlloc: reviewAlloc,
		NeedReview:  reviewAlloc != implementReviewAllocNone,
		DocMode:     docMode,
		DocReason:   n.DocReason,
		NeedDoc:     docMode == "standard",
		Target:      target,
		Scope:       firstNonEmpty(input.Target.ScopeLabel, "unknown"),
		RouteFacts:  implementRouteFactsLine(source),
		Conditions:  conditions,
		Warnings:    warnings,
	}
	result := implementResult{
		Verdict:         verdict,
		NextInstruction: implementNextInstruction(verdict, source),
		Target:          target,
		Scope:           agenda.Scope,
		RouteFacts:      agenda.RouteFacts,
		Reason:          reason,
		Conditions:      conditions,
		Warnings:        warnings,
		Agenda:          agenda,
		TodoReplaced:    true,
	}
	result.Raw = renderImplementRaw(result)
	return result
}

func normalizeImplementFacts(input implementInput) (normalizedImplementFacts, []string) {
	warnings := []string{}
	scope := input.Facts.Scope
	complexity := input.Facts.Complexity
	risk := input.Facts.Risk
	policy := input.Policy
	n := normalizedImplementFacts{
		Span:                   factOr(scope.Span, "unknown"),
		Surface:                factOr(scope.Surface, "unknown"),
		NewPublicSymbol:        factOr(scope.NewPublicSymbol, "unknown"),
		NewTypeContract:        factOr(scope.NewTypeContract, "unknown"),
		TestSurface:            factOr(scope.TestSurface, "unknown"),
		ReusePoints:            factOr(complexity.ReusePoints, "unknown"),
		SideEffectRisk:         factOr(complexity.SideEffectRisk, "unknown"),
		CorrectnessRisk:        factOr(risk.Correctness, "unknown"),
		FitRisk:                factOr(risk.Fit, "unknown"),
		TestRisk:               factOr(risk.Test, "unknown"),
		SecurityOrContractRisk: factOr(risk.SecurityOrContract, "unknown"),
		ReviewOverride:         factOr(policy.Review.Override, "auto"),
		ReviewPhase:            normalizeReviewPhase(input.ReviewPhase),
		DocModePolicy:          factOr(policy.Docs.Mode, "standard"),
		DocReason:              strings.TrimSpace(policy.Docs.Reason.Value),
		MergeTargetPolicy:      strings.TrimSpace(policy.Branch.MergeTarget.Value),
		AllowRename:            factOr(policy.Branch.AllowRename, "yes"),
		MergeConfirmPolicy:     factOr(policy.Branch.MergeConfirm, "ask"),
		ScopeSlug:              strings.TrimSpace(input.Target.ScopeSlug),
		TicketStem:             strings.TrimSpace(input.Target.TicketStem),
		IdentityVouch:          policy.Branch.IdentityVouch,
	}
	if n.TicketStem != "" {
		if n.ScopeSlug != "" {
			warnings = append(warnings, "target.scope_slug ignored for ticket target; branch stem derived deterministically from ticket_stem")
		}
		n.ScopeSlug = implTicketSuffix(n.TicketStem)
	} else if n.ScopeSlug == "" {
		n.ScopeSlug = slugifyImplementScope(firstNonEmpty(input.Target.ScopeLabel, input.Target.TicketStem, input.Target.Label, "implementation"))
		warnings = append(warnings, "target.scope_slug missing; derived from target label")
	}
	if n.DocModePolicy == "skip-with-reason" && n.DocReason == "" {
		warnings = append(warnings, "docs skip requested without reason; normalized to standard")
		n.DocModePolicy = "standard"
	}
	if n.ReviewOverride == "" {
		n.ReviewOverride = "auto"
	}
	return n, warnings
}

func validObservedBranch(branch string) bool {
	branch = strings.TrimSpace(branch)
	return branch != "" && branch != "(detached)"
}
