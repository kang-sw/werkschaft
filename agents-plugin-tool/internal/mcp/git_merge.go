package mcp

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsreview"
)

type implMergeAcknowledgement struct {
	Strategy              string
	ReleaseTargetOverride bool
	WatermarkOverride     bool
	Reason                string
	ExpectedSourceOID     string
	ExpectedTargetOID     string
}

type implMergeDiagnostic struct {
	Code           string   `json:"code"`
	Classification string   `json:"classification"`
	Reason         string   `json:"reason"`
	Resolution     string   `json:"resolution"`
	Command        []string `json:"command,omitempty"`
	RawOutput      string   `json:"raw_output,omitempty"`
}

type implMergeReviewEvidence struct {
	Frontier       *wsreview.Entry `json:"frontier,omitempty"`
	CandidateRange string          `json:"candidate_range,omitempty"`
	UncoveredRange string          `json:"uncovered_range,omitempty"`
	UncoveredCount *uint64         `json:"uncovered_count,omitempty"`
	Note           string          `json:"note"`
}

type implMergeResult struct {
	Strategy      string                   `json:"strategy"`
	Branch        string                   `json:"branch"`
	Target        string                   `json:"target"`
	Status        string                   `json:"status"`
	Commit        string                   `json:"commit,omitempty"`
	BranchDeleted bool                     `json:"branch_deleted"`
	Advisory      string                   `json:"advisory,omitempty"`
	SourceOID     string                   `json:"source_oid,omitempty"`
	TargetOID     string                   `json:"target_oid,omitempty"`
	Diagnostics   []implMergeDiagnostic    `json:"diagnostics,omitempty"`
	Review        *implMergeReviewEvidence `json:"review,omitempty"`
}

func (r implMergeResult) text() string {
	text := "strategy: " + r.Strategy + "\n"
	text += fmt.Sprintf("status: %s\nbranch: %s\ntarget: %s\ncommit: %s\nbranch_deleted: %t\nadvisory: %s\n", r.Status, r.Branch, r.Target, r.Commit, r.BranchDeleted, r.Advisory)
	if r.SourceOID != "" || r.TargetOID != "" {
		text += fmt.Sprintf("source_oid: %s\ntarget_oid: %s\n", r.SourceOID, r.TargetOID)
	}
	for _, d := range r.Diagnostics {
		text += fmt.Sprintf("diagnostic: %s [%s]: %s\nresolution: %s\n", d.Code, d.Classification, d.Reason, d.Resolution)
		if len(d.Command) > 0 {
			text += fmt.Sprintf("command: git %s\nraw_output: %q\n", strings.Join(d.Command, " "), d.RawOutput)
		}
	}
	if r.Review != nil {
		text += fmt.Sprintf("review: %s\ncandidate_range: %s\nuncovered_range: %s\n", r.Review.Note, r.Review.CandidateRange, r.Review.UncoveredRange)
		if r.Review.Frontier != nil {
			text += fmt.Sprintf("review_frontier: %s..%s: %s\n", r.Review.Frontier.Base, r.Review.Frontier.Head, r.Review.Frontier.Verdict)
		}
		if r.Review.UncoveredCount != nil {
			text += fmt.Sprintf("uncovered_count: %d\n", *r.Review.UncoveredCount)
		}
	}
	return text
}

func mergeImplBranch(ctx context.Context, root string, runner wsgit.Runner, branch, target string, message wsgit.CommitOptions, acknowledgement implMergeAcknowledgement, poolRoots []string, sizeGuard mergeSizeGuard, policyLookups ...wsreview.PolicyLookup) (implMergeResult, error) {
	strategy := acknowledgement.Strategy
	if strategy == "" {
		strategy = "merge"
	}
	result := implMergeResult{Strategy: strategy}
	if strategy != "merge" && strategy != "linear_docs" {
		return result, fmt.Errorf("unknown git.merge strategy %q; want merge or linear_docs", strategy)
	}
	run := func(args ...string) (string, error) {
		out, err := runner.RunGit(ctx, root, args...)
		return strings.TrimSpace(string(out)), err
	}
	message.Title = strings.TrimSpace(message.Title)
	if message.Title == "" || strings.ContainsAny(message.Title, "\r\n") {
		return result, fmt.Errorf("git.merge requires a single-line title")
	}
	var bullets []string
	for _, bullet := range message.AIContext {
		if bullet = strings.TrimSpace(bullet); bullet != "" {
			bullets = append(bullets, bullet)
		}
	}
	if len(bullets) == 0 {
		return result, fmt.Errorf("git.merge requires nonempty ai_context")
	}
	message.AIContext = bullets
	if branch == "" {
		var err error
		branch, err = run("symbolic-ref", "--quiet", "--short", "HEAD")
		if err != nil {
			return result, err
		}
	}
	mergeRoot, stem, ok := parseImplBranchRoot(branch)
	isImpl := strings.HasPrefix(branch, "impl/")
	if isImpl && (!ok || mergeRoot == "" || stem == "") {
		return result, fmt.Errorf("git.merge requires impl/<root>/<stem>, got %q", branch)
	}
	if !isImpl {
		mergeRoot = target
		if mergeRoot == "" {
			return result, fmt.Errorf("git.merge requires an explicit target for source %q", branch)
		}
	}
	// A refs/heads/- ref is valid, but switch interprets "-" as the previous
	// checkout even after "--". Never let branch shorthand select the target.
	if strings.HasPrefix(mergeRoot, "-") {
		return result, fmt.Errorf("invalid merge target %q", mergeRoot)
	}
	result.Branch, result.Target = branch, mergeRoot
	releaseTarget := mergeRoot == "main" || mergeRoot == "master"
	add := func(code, reason, resolution string) {
		result.Diagnostics = append(result.Diagnostics, implMergeDiagnostic{Code: code, Classification: "must_resolve", Reason: reason, Resolution: resolution})
	}
	gitFailure := func(code, reason, output string, err error, args ...string) {
		if err != nil {
			output += "\n" + err.Error()
		}
		if len(output) > 2048 {
			output = output[:2048] + " [truncated]"
		}
		add(code, reason, "Resolve the Git inspection failure, then retry git.merge to inspect a fresh candidate.")
		d := &result.Diagnostics[len(result.Diagnostics)-1]
		d.Command, d.RawOutput = args, output
	}
	blocked := func() (implMergeResult, error) {
		result.Status = "policy_blocked"
		if releaseTarget || acknowledgement.WatermarkOverride || hasMergeDiagnostic(result.Diagnostics, "review_watermark") {
			return result, nil
		}
		return result, fmt.Errorf("%s", result.Diagnostics[0].Reason)
	}
	checkOccupied := func() bool {
		if err := guardOccupiedRoot(ctx, runner, root, branch, mergeRoot); err != nil {
			var occupied *occupiedRootError
			if errors.As(err, &occupied) {
				// Non-release dispatch returns only the error reason, so keep the
				// housekeeping route in the reason as well as the resolution.
				add("occupied_root", occupied.Error(), occupied.resolution())
			} else {
				gitFailure("occupied_root_inspection", "Cannot inspect checkout occupancy", "", err, "symbolic-ref", "--quiet", "HEAD")
			}
			return false
		}
		return true
	}
	if isImpl && target != "" && target != mergeRoot {
		add("target_mismatch", fmt.Sprintf("target %q does not match encoded root %q", target, mergeRoot), "Use the encoded root as the target assertion, or select the intended impl branch.")
	}
	if releaseTarget && !acknowledgement.ReleaseTargetOverride {
		result.Diagnostics = append(result.Diagnostics, implMergeDiagnostic{Code: "release_target", Classification: "overrideable", Reason: "The target is a release-class branch; inferred repository topology does not authorize this merge.", Resolution: "After explicit acknowledgement, retry the same git.merge call with release_target_override: true, expected_source_oid: source_oid, and expected_target_oid: target_oid returned here. Resolve all must_resolve findings first."})
	}
	if acknowledgement.ReleaseTargetOverride && !releaseTarget {
		add("override_scope", "release_target_override applies only to main or master", "Remove release_target_override for this non-release target.")
	}
	inspectOID := func(ref string) string {
		// rev-parse alone uses DWIM: a missing refs/heads/X can resolve to
		// refs/tags/refs/heads/X. Require the exact local ref on every recheck.
		if strings.HasPrefix(ref, "refs/heads/") {
			args := []string{"show-ref", "--verify", "--hash", ref}
			out, err := run(args...)
			if err != nil || !validMergeOID(out) {
				gitFailure("ref_inspection", "Cannot resolve the exact local branch "+ref, out, err, args...)
				return ""
			}
			ref = out
		}
		args := []string{"rev-parse", "--verify", ref + "^{commit}"}
		out, err := run(args...)
		if err != nil || !validMergeOID(out) {
			gitFailure("ref_inspection", "Cannot resolve a commit OID for "+ref, out, err, args...)
			return ""
		}
		return out
	}
	for i, ref := range []string{branch, mergeRoot} {
		args := []string{"check-ref-format", "refs/heads/" + ref}
		if out, err := run(args...); err != nil {
			gitFailure("invalid_ref", "Invalid local branch ref: "+ref, out, err, args...)
			continue
		}
		oid := inspectOID("refs/heads/" + ref)
		if i == 0 {
			result.SourceOID = oid
		} else {
			result.TargetOID = oid
		}
	}
	// Even a read-only status may refresh the index. Refuse another worker's
	// checkout before that first status, not just before the eventual switch.
	if !checkOccupied() {
		return blocked()
	}
	checkWorktree := func() {
		args := []string{"--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=all"}
		// Read the porcelain status untrimmed: the trimming run() applies would
		// strip the first entry's leading index-column space and misread an
		// unstaged modification as a staged one.
		rawStatus, err := runner.RunGit(ctx, root, args...)
		status := string(rawStatus)
		if err != nil {
			gitFailure("worktree_inspection", "Cannot inspect worktree and index", status, err, args...)
		} else if reason := indexBlocksMerge(status); reason != "" {
			// Only a dirty index (staged changes) or unmerged paths block: git's
			// own --commit merge fails closed on exactly these. Non-overlapping
			// unstaged and untracked changes are tolerated and delegated to git's
			// native switch/merge guards, which refuse the overlapping case.
			add("dirty_worktree", reason, "Commit or stash the staged/unmerged changes, then retry git.merge. Unstaged tracked modifications and untracked files are allowed and travel to the target checkout.")
		}
		args = []string{"rev-parse", "--verify", "--quiet", "MERGE_HEAD"}
		out, err := run(args...)
		var exitErr *exec.ExitError
		if err == nil {
			if validMergeOID(out) {
				add("merge_in_progress", "git.merge refuses an existing merge in progress", "Complete or abort the existing merge, then retry git.merge.")
			} else {
				gitFailure("merge_inspection", "Cannot parse existing merge state", out, nil, args...)
			}
		} else if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			gitFailure("merge_inspection", "Cannot inspect existing merge state", out, err, args...)
		}
	}
	checkWorktree()
	// A target branch checked out in another worktree cannot be switched to
	// here: git's one-checkout-per-branch rule refuses it, and the switch_failed
	// diagnostic below would misattribute that to an overlapping working-tree
	// change. Detect it up front, before the pre-switch checkTips(), and refuse
	// as a merge stop naming the holding worktree — never remove, switch, or
	// force it. This runs once here and not inside checkWorktree, whose
	// post-switch pass could only ever match the session root itself.
	var sourceCheckouts []worktreeEntry
	checkTargetHeld := func() {
		entries, err := listWorktrees(ctx, runner, root)
		if err != nil {
			gitFailure("worktree_inspection", "Cannot list worktrees", "", err, "worktree", "list", "--porcelain")
			return
		}
		sessionRoot, cerr := canonicalGitRoot(runner, root)
		if cerr != nil {
			sessionRoot = filepath.Clean(root)
		}
		for _, e := range entries {
			if e.Branch == "refs/heads/"+branch && filepath.Clean(e.Path) != sessionRoot {
				sourceCheckouts = append(sourceCheckouts, e)
			}
			if e.Branch != "refs/heads/"+mergeRoot || filepath.Clean(e.Path) == sessionRoot {
				continue
			}
			kind := "another worktree"
			resolution := fmt.Sprintf("Do not remove, switch, or force that worktree. Treat this as a merge stop: report that %q is held elsewhere, end the turn with the branch retained, and retry git.merge unchanged once the holder has released it (worktree.release for a pool worktree).", mergeRoot)
			switch {
			case e.Prunable:
				kind = "a stale worktree record whose directory is gone"
				resolution = "The holder cannot release a branch it no longer has. Run `git worktree prune` in the repository, then retry git.merge unchanged."
			case underAnyPool(poolRoots, e.Path):
				// The pointer rides in the reason as well as the resolution: a
				// non-release refusal surfaces only the reason as its error text.
				kind = "a ws pool worktree: a parallel lead's housekeeping checkout (worktree.acquire with profile housekeeping); worktree.list shows its worktree lease holder and dirty state"
				resolution += " Inspect that holder with worktree.list: it reports the worktree lease holder and the worktree's dirty state."
			}
			add("target_held_elsewhere", fmt.Sprintf("Target %q is checked out at %s, %s. Nothing was merged; %q is retained and HEAD is unchanged.", mergeRoot, e.Path, kind, branch), resolution)
			return
		}
	}
	checkTargetHeld()
	if acknowledgement.WatermarkOverride && strings.TrimSpace(acknowledgement.Reason) == "" {
		add("watermark_reason_required", "watermark_override requires a non-empty reason", "Retry with the user-approved reason for this one merge.")
	}
	if acknowledgement.ReleaseTargetOverride || acknowledgement.WatermarkOverride {
		if !validMergeOID(acknowledgement.ExpectedSourceOID) || !validMergeOID(acknowledgement.ExpectedTargetOID) {
			add("expected_oids_required", "An override requires both full inspected commit OIDs", "Retry with expected_source_oid and expected_target_oid from the inspected refusal.")
		} else {
			if result.SourceOID != "" && result.SourceOID != acknowledgement.ExpectedSourceOID {
				add("source_changed", "Source tip changed since acknowledgement", "Inspect the returned source_oid and request fresh acknowledgement before retrying.")
			}
			if result.TargetOID != "" && result.TargetOID != acknowledgement.ExpectedTargetOID {
				add("target_changed", "Target tip changed since acknowledgement", "Inspect the returned target_oid and request fresh acknowledgement before retrying.")
			}
		}
	}
	if result.SourceOID != "" && result.TargetOID != "" {
		args := []string{"rev-list", "--count", result.TargetOID + ".." + result.SourceOID}
		out, err := run(args...)
		count, parseErr := strconv.ParseUint(out, 10, 64)
		if err != nil || parseErr != nil {
			gitFailure("containment_inspection", "Cannot parse candidate containment", out, err, args...)
		} else if count == 0 {
			add("already_contained", "source branch is already contained in target; no merge performed", "Inspect the existing integration; no new merge is needed for this candidate.")
		}
		if releaseTarget {
			result.Review = &implMergeReviewEvidence{CandidateRange: result.TargetOID + ".." + result.SourceOID, Note: "Frontier reachability is evidence only; it does not establish review quality or absence of unresolved findings."}
			// Fold the working-tree ledger at the promoted candidate: only
			// contiguous clearing slices (and fix witnesses it contains) count.
			state, foldErr, readErr := readReviewLedgerState(ctx, runner, root, result.SourceOID)
			if readErr != nil {
				result.Review.Note += " Review frontier unavailable: " + readErr.Error()
			} else {
				if foldErr != nil {
					result.Review.Note += " Review ledger fold unavailable; frontier evidence limited to the in-order ledger prefix before the first claim (open claims and pending fix witnesses unknown): " + foldErr.Error()
				}
				if len(state.PendingFixHeads) > 0 {
					result.Review.Note += " Pending fix witnesses " + strings.Join(state.PendingFixHeads, ", ") + ": the frontier head is not a standalone release cut until these fix merges are reached."
				}
				if len(state.OpenClaims) > 0 {
					result.Review.Note += fmt.Sprintf(" %d claimed review sweep(s) are still open.", len(state.OpenClaims))
				}
				revisions := []string{result.SourceOID, "^" + result.TargetOID}
				if state.Found {
					frontier := state.EffectiveFrontier
					result.Review.Frontier = &frontier
					if oid := inspectOID(frontier.Head); oid != "" {
						revisions = append(revisions, "^"+oid)
					} else {
						revisions = nil
					}
				} else {
					result.Review.Note += " No review frontier is available."
				}
				if revisions != nil {
					result.Review.UncoveredRange = strings.Join(revisions, " ")
					args := append([]string{"rev-list", "--count"}, revisions...)
					out, err := run(args...)
					count, parseErr := strconv.ParseUint(out, 10, 64)
					if err != nil || parseErr != nil {
						gitFailure("review_inspection", "Cannot parse uncovered candidate count", out, err, args...)
					} else {
						result.Review.UncoveredCount = &count
					}
				}
			}
		}
	}
	var lookup wsreview.PolicyLookup
	if len(policyLookups) > 0 {
		lookup = policyLookups[0]
	}
	watermark, watermarkDue := mergeWatermarkStatus(ctx, root, runner, mergeRoot, result.TargetOID, lookup)
	if watermarkDue && !acknowledgement.WatermarkOverride {
		add("review_watermark", watermark.NudgeText, watermarkMergeResolution(watermark, result.TargetOID))
	}
	var linearTree string
	if strategy == "linear_docs" {
		if releaseTarget {
			add("linear_docs_target", "linear_docs requires a non-release target", "Use strategy merge for release promotion.")
		}

		for _, pin := range []struct{ got, want string }{{result.SourceOID, acknowledgement.ExpectedSourceOID}, {result.TargetOID, acknowledgement.ExpectedTargetOID}} {
			if pin.want != "" && pin.want != pin.got {
				add("linear_docs_stale_oid", "linear_docs expected OID does not match inspected tip", "Inspect the fresh tips before retrying.")
			}
		}
		policy := wsreview.ReadAgentsReviewPolicy(root)
		if policy.ReleaseBoundary == wsreview.ReleaseBoundaryPresent {
			if release, err := wsreview.ResolveTrackFallbackWith(ctx, runner, root); err == nil && release == mergeRoot && release != policy.ReviewTrack {
				add("linear_docs_target", "linear_docs refuses the release-boundary target", "Use strategy merge for release promotion.")
			}
		}
		if len(result.Diagnostics) == 0 {
			if result.SourceOID != "" && result.TargetOID != "" && !releaseTarget {
				var err error
				linearTree, err = inspectLinearDocs(ctx, root, runner, result.TargetOID, result.SourceOID)
				if err != nil {
					add("linear_docs_ineligible", err.Error(), "Use strategy merge or correct the documentation-only candidate.")
				}
			}
		}

	}
	if len(result.Diagnostics) > 0 {
		return blocked()
	}
	// Recheck the snapshot immediately before checkout and again before merge:
	// checkout hooks may move either branch while preserving symbolic HEAD.
	checkTips := func() {
		if oid := inspectOID("refs/heads/" + branch); oid != "" && oid != result.SourceOID {
			add("source_changed", "Source tip changed during inspection", "Retry git.merge for a fresh snapshot and acknowledgement.")
		}
		if oid := inspectOID("refs/heads/" + mergeRoot); oid != "" && oid != result.TargetOID {
			add("target_changed", "Target tip changed during inspection", "Retry git.merge for a fresh snapshot and acknowledgement.")
		}
	}
	checkTips()
	if len(result.Diagnostics) > 0 {
		return blocked()
	}
	if !checkOccupied() {
		return blocked()
	}
	if out, err := run("switch", "--no-guess", "--", mergeRoot); err != nil {
		// With the worktree gate narrowed, an allowed unstaged/untracked change
		// that overlaps a merged path now reaches this switch and git refuses it
		// here. Surface an actionable diagnostic instead of a bare error string.
		gitFailure("switch_failed", "Cannot switch to the merge target "+mergeRoot+"; a working-tree change likely overlaps it", out, err, "switch", "--no-guess", "--", mergeRoot)
		result.Diagnostics[len(result.Diagnostics)-1].Resolution = "Commit, stash, or revert the overlapping working-tree change, then retry git.merge."
		return blocked()
	}
	checkedOut, err := run("symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return result, err
	}
	if checkedOut != "refs/heads/"+mergeRoot {
		return result, fmt.Errorf("checkout target mismatch: got %q, want %q", checkedOut, mergeRoot)
	}
	checkWorktree()
	checkTips()
	if len(result.Diagnostics) > 0 {
		return blocked()
	}
	if acknowledgement.WatermarkOverride {
		diagnostic := implMergeDiagnostic{Code: "watermark_override_unused", Classification: "advisory", Reason: "The pinned watermark override was valid, but no watermark gate applied.", Resolution: "The merge proceeds; the review ledger is unchanged."}
		if watermarkDue {
			reason := strings.TrimSpace(acknowledgement.Reason)
			counts := fmt.Sprintf("%d merges, %d net lines", watermark.MergesBehind, watermark.LinesBehind)
			if watermark.LegacyMode {
				counts = fmt.Sprintf("%d commits", watermark.LegacyCommitsBehind)
			}
			diagnostic.Code = "review_watermark_override"
			diagnostic.Reason = fmt.Sprintf("Review watermark override: %s (%s behind %s).", reason, counts, mergeRoot)
			message.AIContext = append(message.AIContext, fmt.Sprintf("review watermark override: %s (%s behind %s)", reason, counts, mergeRoot))
		}
		result.Diagnostics = append(result.Diagnostics, diagnostic)
	}
	// directoryRenames=false: moving the last file out of a status directory
	// (ready/ -> .done/) reads as a whole-directory rename and would drag the
	// target's new files along; ticket moves are always explicit.
	mergeArgs := []string{"-c", "merge.directoryRenames=false", "merge", "--no-ff", "--no-squash", "--commit", "-m", wsgit.CommitMessage(message), result.SourceOID}
	var linearCommit string
	if strategy == "linear_docs" {
		commit, createErr := run("commit-tree", linearTree, "-p", result.TargetOID, "-m", wsgit.CommitMessage(message))
		if createErr != nil {
			return result, createErr
		}
		linearCommit = commit
		mergeArgs = []string{"merge", "--ff-only", "--no-squash", "--commit", commit}
	}
	if _, err := run(mergeArgs...); err != nil {
		unmerged, checkErr := run("diff", "--name-only", "--diff-filter=U")
		if checkErr == nil && unmerged != "" {
			result.Status = "conflict"
			result.Advisory = "Merge left in progress on target; use lead-delegate to resolve conflicts and complete the merge record. The source branch is retained."
			return result, nil
		}
		return result, err
	}
	result.Commit, err = run("rev-parse", "HEAD")
	if err != nil {
		return result, err
	}
	if strategy == "linear_docs" && result.Commit != linearCommit {
		return result, fmt.Errorf("linear_docs landing HEAD mismatch: got %q, want %q", result.Commit, linearCommit)
	}
	result.Status = "merged"
	if !releaseTarget {
		if diagnostic := mergeWatermarkHandoff(ctx, root, runner, mergeRoot, result.Commit, lookup); diagnostic != nil {
			result.Diagnostics = append(result.Diagnostics, *diagnostic)
		}
	}
	// The tool does not switch back: any tolerated unstaged/untracked change
	// travelled with the internal switch and is now stranded on the target
	// checkout. Surface a non-blocking advisory naming the branch the caller
	// now sits on so the leftover is not silently lost.
	if dirty, statusErr := run("--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=all"); statusErr == nil && dirty != "" {
		n := len(strings.Split(dirty, "\n"))
		entries := "entries"
		if n == 1 {
			entries = "entry"
		}
		result.Diagnostics = append(result.Diagnostics, implMergeDiagnostic{
			Code:           "dirty_after_merge",
			Classification: "advisory",
			Reason:         fmt.Sprintf("Merge landed; you are now on %q (git.merge does not switch back); %d dirty working-tree %s remain here.", mergeRoot, n, entries),
			Resolution:     "Verify these leftover changes belong on the target branch; commit, stash, or move them as needed.",
		})
	}
	// Name every other checkout of the merged branch, before the generic
	// promotion's early return. Never releases or prunes anything.
	advisory, releaseDiagnostics := sourceCheckoutAdvisory(ctx, runner, branch, sourceCheckouts, poolRoots)
	result.Advisory = advisory
	result.Diagnostics = append(result.Diagnostics, releaseDiagnostics...)
	if !isImpl && !strings.HasPrefix(branch, "goal/") {
		// Generic promotion (develop -> main) carries no size warnings: they
		// were already given at each impl/goal unit merge it contains.
		return result, nil
	}
	result.Diagnostics = append(result.Diagnostics, mergeSizeWarnings(ctx, root, runner, sizeGuard, result.TargetOID, result.SourceOID, result.Commit)...)
	deleteFlag := "-d"
	if strategy == "linear_docs" {
		tree, treeErr := run("rev-parse", result.Commit+"^{tree}")
		source, sourceErr := run("rev-parse", "refs/heads/"+branch)
		if treeErr != nil || sourceErr != nil || tree != linearTree || source != result.SourceOID {
			result.Diagnostics = append(result.Diagnostics, implMergeDiagnostic{Code: "cleanup_failed", Classification: "advisory", Reason: "Landed tree or source tip changed; source branch retained.", Resolution: "Inspect the source branch before deleting it."})
			return result, nil
		}
		deleteFlag = "-D"
	}
	if _, err := run("branch", deleteFlag, "--", branch); err != nil {
		// The merge itself succeeded, so this is not a fatal error and status
		// stays "merged" — converting it would misreport a landed merge. But a
		// bare advisory string is too quiet: a swallowed cleanup failure leaves
		// an orphan branch the next same-ticket phase re-derives the name of.
		// Surface it as a loud, visible non-fatal diagnostic (rendered like the
		// release-target acknowledgement), with the create path's leftover
		// detection as the actual recovery.
		result.Diagnostics = append(result.Diagnostics, implMergeDiagnostic{
			Code:           "cleanup_failed",
			Classification: "advisory",
			Reason:         fmt.Sprintf("Merge succeeded but deleting the merged source branch %q failed: %v; it remains as an orphan.", branch, err),
			Resolution:     "No action is needed to complete this merge. A same-ticket re-entry detects this fully-landed leftover and recreates the branch cleanly; delete it manually with git branch -d only if you will not re-run the ticket.",
		})
	} else {
		result.BranchDeleted = true
	}
	return result, nil
}

// sourceCheckoutAdvisory describes, after a landed merge, each other worktree
// that still has the merged branch checked out: a pooled one by path and
// lease holder with conditional release guidance (and the worktree_release
// diagnostic when leased), an unleased pooled one by path, a prunable record
// as a stale record for git worktree prune, and an out-of-pool checkout as
// fact only. It returns "" when no other checkout holds the branch.
func sourceCheckoutAdvisory(ctx context.Context, runner wsgit.Runner, branch string, checkouts []worktreeEntry, poolRoots []string) (string, []implMergeDiagnostic) {
	var notes []string
	var diagnostics []implMergeDiagnostic
	for _, e := range checkouts {
		path := e.Path
		switch {
		case e.Prunable:
			notes = append(notes, fmt.Sprintf("Merged branch %q is still recorded as checked out at %q, a stale prunable worktree record whose directory is gone; run git worktree prune to clear it.", branch, path))
		case underAnyPool(poolRoots, path):
			lease, leaseErr := readWorktreeLease(ctx, runner, path)
			switch {
			case leaseErr != nil:
				notes = append(notes, fmt.Sprintf("Merged branch %q is still checked out in pooled worktree %q, whose lease could not be read (%v); check worktree.list, and release it with worktree.release if its work is done.", branch, path, leaseErr))
			case lease != nil && (lease.WorkerKey != "" || lease.ParentKey != ""):
				notes = append(notes, fmt.Sprintf("Merged branch %q is still checked out in pooled worktree %q, leased to worker %s (acquired by %s); release it with worktree.release if its work is done.", branch, path, leaseField(lease.WorkerKey), leaseField(lease.ParentKey)))
				diagnostics = append(diagnostics, implMergeDiagnostic{
					Code:           "worktree_release",
					Classification: "advisory",
					Reason:         fmt.Sprintf("Merged branch %q is checked out in leased worktree %q.", branch, path),
					Resolution:     fmt.Sprintf("Call worktree.release for %q using the key bound to that worktree now that the branch is merged.", path),
				})
			default:
				notes = append(notes, fmt.Sprintf("Merged branch %q is still checked out in pooled worktree %q, which records no worktree lease; release it with worktree.release if it is no longer needed.", branch, path))
			}
		default:
			notes = append(notes, fmt.Sprintf("Merged branch %q is checked out outside the worktree pool at %q.", branch, path))
		}
	}
	return strings.Join(notes, " "), diagnostics
}

// leaseField renders a lease holder field, naming an empty one.
func leaseField(key string) string {
	if key == "" {
		return "(none)"
	}
	return key
}

// indexBlocksMerge classifies `git status --porcelain=v1` output for the merge
// gate. It returns a non-empty refusal reason only for a dirty index (any staged
// change) or an unmerged path — the exact cases git's own `merge --commit`
// refuses. Unstaged tracked modifications (only the second status column set) and
// untracked/ignored files are tolerated; git's switch/merge guards still refuse
// the ones that overlap a merged path. An empty return means the index is clean
// enough to merge.
func indexBlocksMerge(status string) string {
	for _, line := range strings.Split(status, "\n") {
		if len(line) < 2 {
			continue
		}
		x, y := line[0], line[1]
		if x == '?' || x == '!' {
			// Untracked or ignored: allowed.
			continue
		}
		// Unmerged entries per git status: any 'U', plus the DD and AA pairs.
		if x == 'U' || y == 'U' || (x == 'D' && y == 'D') || (x == 'A' && y == 'A') {
			return "git.merge refuses unmerged paths"
		}
		if x != ' ' {
			// A set first (index) column is a staged change.
			return "git.merge requires a clean index"
		}
	}
	return ""
}

func validMergeOID(oid string) bool {
	if len(oid) != 40 && len(oid) != 64 {
		return false
	}
	_, err := hex.DecodeString(oid)
	return err == nil
}
