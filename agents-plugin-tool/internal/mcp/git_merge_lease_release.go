package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsindex"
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

// captureMergedImplLeaseCaller gates attribution work as well as lease release.
// It runs while the transaction lock still protects the landed merge's HEAD.
func (s *Server) captureMergedImplLeaseCaller(ctx context.Context, root string, result implMergeResult, mergeErr error) *indexCaller {
	if mergeErr != nil || result.Status != "merged" || !strings.HasPrefix(result.Branch, "impl/") {
		return nil
	}
	caller := s.captureIndexCaller(ctx, root)
	return &caller
}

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
//   - The caller was captured on the merge target under the transaction lock,
//     so its track is stable even if the branch changes during remote work.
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
func (s *Server) releaseMergedImplLeases(ctx context.Context, root string, result implMergeResult, caller *indexCaller) []implMergeDiagnostic {
	if caller == nil {
		return nil
	}
	localCtx, cancelOpen := wsindex.DetachedLocalContext(ctx)
	cl, err := s.openTicketIndex(localCtx, root)
	cancelOpen()
	if err != nil {
		return []implMergeDiagnostic{{Code: mergeLeaseReleaseFailed, Classification: "advisory", Reason: fmt.Sprintf("Post-merge lease release failed: %v", err), Resolution: "The merge stands. Release with tickets.release after resolving the index error."}}
	}
	if cl == nil {
		return nil
	}
	now := s.indexNow()
	sub := &wsindex.Submission{
		Entry:   wsindex.PendingEntry{Op: wsindex.OpRelease, Owner: caller.owner, Worktree: root, RecordedAt: now},
		Applier: &wsindex.Applier{Now: now},
	}
	var released []string
	type retainedLease struct{ stem, holder string }
	var retained []retainedLease
	timeout := s.indexPiggybackTimeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	remoteCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := cl.Write(remoteCtx, wsindex.WriteOp{
		Subject:  "ticket-index: release leases of merged " + result.Branch,
		Prepare:  func(ctx context.Context) error { return cl.LoadContext(ctx, sub, true, false) },
		Replay:   sub.Applier.Replay,
		Maintain: sub.Applier.Maintain,
		Mutate: func(idx *wsindex.Index) ([]string, error) {
			// Only report the winning attempt: Write retries against a fresh tip.
			released, retained = nil, nil
			var audit []string
			for _, stem := range idx.Stems() {
				lease := idx.Registrations[stem].Lease
				if lease == nil || lease.Phase != wsindex.PhaseActive || lease.Impl == nil || lease.Impl.Branch != result.Branch {
					continue
				}
				entry := sub.Entry
				entry.Stem = stem
				out := sub.Applier.Live(idx, entry)
				if out.Refusal != nil {
					// A refusal must not abort releases of the caller's other leases.
					retained = append(retained, retainedLease{stem, lease.Owner().String()})
				} else if out.Effect == wsindex.EffectReleased {
					released = append(released, stem)
					audit = append(audit, out.Audit...)
				}
			}
			return audit, nil
		},
	})
	var diagnostics []implMergeDiagnostic
	add := func(code, reason, resolution string) {
		diagnostics = append(diagnostics, implMergeDiagnostic{Code: code, Classification: "advisory", Reason: reason, Resolution: resolution})
	}
	for _, report := range res.Reports {
		add(mergeLeaseIndexReport, indexReportLine(report), "Review the ticket-index report; the merge stands.")
	}
	switch {
	case res.Status == wsindex.WriteUnreachable:
		add(mergeLeaseReleaseSkipped, "Origin is unreachable; leases recorded on the merged branch were not released, and nothing was recorded for later replay.", "The merge stands. Release with tickets.release once origin is reachable.")
	case err != nil:
		add(mergeLeaseReleaseFailed, fmt.Sprintf("Post-merge lease release failed: %v", err), "The merge stands. Release with tickets.release after resolving the index error.")
	case res.Status != wsindex.WriteAbsent:
		for _, stem := range released {
			add(mergeLeaseReleased, fmt.Sprintf("Released the lease of %s recorded on merged branch %s.", stem, result.Branch), "No action needed.")
		}
		for _, lease := range retained {
			add(mergeLeaseRetained, fmt.Sprintf("Retained the lease of %s held by %s.", lease.stem, lease.holder), "Its holder releases it with tickets.release; the merge does not override another owner's lease.")
		}
	}
	return diagnostics
}
