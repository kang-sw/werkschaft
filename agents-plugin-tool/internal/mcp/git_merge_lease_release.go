package mcp

import (
	"context"
)

// Diagnostic codes git.merge adds after a landed impl/* merge releases the
// caller's ticket leases recorded on the merged branch. Every one is
// classification "advisory": the lease release never fails or rolls back a
// landed merge.
const (
	mergeLeaseReleased       = "lease_released"        // one per stem whose lease this write released
	mergeLeaseRetained       = "lease_retained"        // one per matching stem held by another owner
	mergeLeaseIndexReport    = "ticket_index_report"   // one per WriteResult report line (replay drops, discards)
	mergeLeaseReleaseSkipped = "lease_release_skipped" // origin unreachable; nothing recorded in the pending log
	mergeLeaseReleaseFailed  = "lease_release_failed"  // any other index write error
)

// releaseMergedImplLeases is git.merge's post-landing ticket-index hook,
// called once by handleGitMerge after mergeImplBranch returns. It is additive
// and best-effort: its diagnostics are appended to the merge result and it
// never changes Status, Commit, BranchDeleted, or the returned error.
//
// Contract:
//   - Runs only when mergeErr is nil, result.Status is "merged", and
//     result.Branch starts with "impl/" — regardless of the source-branch
//     cleanup outcome (both cleanup_failed paths included). Otherwise nil.
//   - Index-absent project (openTicketIndex nil, or WriteAbsent with no
//     reports): nil, so the merge output stays byte-identical.
//   - The caller is resolveIndexCaller(root) — the checkout now sits on the
//     merge target, so its track is the target.
//   - One wsindex.WriteOp: Prepare reuses Client.LoadContext on a carrier
//     Submission (entry op release, caller owner, Applier) shared with Mutate;
//     Replay and Maintain are that Applier's. Mutate resets its collected
//     lists, then scans the fresh index for every lease with phase active
//     whose Impl.Branch equals result.Branch exactly, and applies one
//     OpRelease entry per such stem through Applier.Live. A refusal (another
//     owner) is collected as a lease_retained line naming the holder, never
//     returned, so the other matching stems still release in the same write.
//     A closed-phase lease is left for landing-prune (it still marks the
//     ticket owned until the close lands on the review-track).
//   - WriteUnreachable: one lease_release_skipped line; nothing is recorded in
//     the pending log (it has no branch guard). Any other error: one
//     lease_release_failed line. WriteResult.Reports: one
//     ticket_index_report line each.
func (s *Server) releaseMergedImplLeases(ctx context.Context, root string, result implMergeResult, mergeErr error) []implMergeDiagnostic {
	// Spine stub: the branch-guarded release lands in the implementation leaf.
	_, _, _, _ = ctx, root, result, mergeErr
	return nil
}
