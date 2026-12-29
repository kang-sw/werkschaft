package mcp

import (
	"context"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsreview"
)

func hasMergeDiagnostic(diagnostics []implMergeDiagnostic, code string) bool {
	for _, diagnostic := range diagnostics {
		if diagnostic.Code == code {
			return true
		}
	}
	return false
}

// Only require-mode merges into the review track inspect checkpoint debt.
// The ledger and every count are pinned to the inspected target, never HEAD
// or the session's possibly stale/uncommitted ledger copy.
func mergeWatermarkStatus(ctx context.Context, root string, runner wsgit.Runner, target, targetOID string, lookup wsreview.PolicyLookup) (wsreview.CheckpointStatus, bool) {
	if targetOID == "" || wsreview.ResolveWatermarkMode(lookup) != wsreview.WatermarkRequire {
		return wsreview.CheckpointStatus{}, false
	}
	track, err := wsreview.ResolveTrackWith(ctx, runner, root)
	if err != nil || track != target {
		return wsreview.CheckpointStatus{}, false
	}
	policy := wsreview.ResolveCheckpointPolicy(root, lookup)
	status := wsreview.CheckpointStatusAtCommit(ctx, runner, root, track, targetOID, policy)
	return status, status.State == wsreview.CheckpointWarn
}

func watermarkMergeResolution(status wsreview.CheckpointStatus, targetOID string) string {
	return fmt.Sprintf("Run lead-review over %s..%s, commit the ledger stamp on %s, then retry. Or propose a fresh-start debt reset after judging these counts and the diff's size and context: on the user's approval, review.stamp(base: %s, head: %s, verdict: \"bootstrap\", ref: \"debt-reset\"); commit the stamp on %s, then retry. A reset accepts the range unreviewed, including at the release gate. Or, only on the user's explicit approval for this merge, retry with watermark_override: true, their non-empty reason, and the returned expected_source_oid and expected_target_oid. This does not acknowledge release-target policy.",
		status.Frontier.Head, targetOID, status.Track, status.Frontier.Head, targetOID, status.Track)
}

// A handoff is advisory and pinned to the landed commit, including the merge
// that crosses the threshold. The pre-merge require gate remains separate. The
// sweep range starts at the trigger cursor (the claimed head when immediate
// sweeps already claimed past the frontier), so a running or stalled sweep never
// suppresses the next disjoint slice and a claimed slice never re-triggers.
func mergeWatermarkHandoff(ctx context.Context, root string, runner wsgit.Runner, target, commit string, lookup wsreview.PolicyLookup) *implMergeDiagnostic {
	if commit == "" || wsreview.ResolveWatermarkMode(lookup) != wsreview.WatermarkNudge {
		return nil
	}
	track, err := wsreview.ResolveTrackWith(ctx, runner, root)
	if err != nil || track != target {
		return nil
	}
	status := wsreview.CheckpointStatusAtCommit(ctx, runner, root, track, commit, wsreview.ResolveCheckpointPolicy(root, lookup))
	if status.State != wsreview.CheckpointWarn {
		return nil
	}
	label := "ledger frontier head"
	if status.ClaimedHead != "" {
		label = "claimed review head"
	}
	cursor, resolveErr := wsreview.ResolveCommitLocal(ctx, runner, root, status.TriggerCursor())
	if resolveErr != nil {
		cursor = status.TriggerCursor()
	}
	ancestor, ancestryErr := wsreview.IsAncestorLocal(ctx, runner, root, cursor, commit)
	if resolveErr != nil || ancestryErr != nil || !ancestor {
		return &implMergeDiagnostic{
			Code: "review_watermark_diverged", Classification: "advisory",
			Reason:     fmt.Sprintf("Review watermark due after this merge landed, but %s %s is not an ancestor of landed commit %s (rewritten or squashed history, or an uninspectable object); no sweep range can be stamped.", label, cursor, commit),
			Resolution: fmt.Sprintf("Stop and ask the user. Only on their approval, record a debt-reset bootstrap with review.stamp(base: %s, head: %s, verdict: \"bootstrap\", ref: \"debt-reset\") on %s and commit it; a reset accepts the range unreviewed, including at the release gate.", cursor, commit, track),
		}
	}
	past := ""
	merges, lines, commits := status.MergesBehind, status.LinesBehind, status.LegacyCommitsBehind
	if status.ClaimedHead != "" {
		past = " past claimed head " + status.ClaimedHead
		merges, lines, commits = status.ClaimedMergesBehind, status.ClaimedLinesBehind, status.ClaimedCommitsBehind
	}
	reason := fmt.Sprintf("Review watermark due after this merge landed: %d merges, %d net lines behind %s%s (thresholds: %d merges / %d lines).", merges, lines, track, past, status.MergesThreshold, status.LinesThreshold)
	if status.LegacyMode {
		reason = fmt.Sprintf("Review watermark due after this merge landed: %d commits behind %s%s (threshold: %d commits).", commits, track, past, status.LegacyThreshold)
	}
	return &implMergeDiagnostic{
		Code: "review_watermark_sweep", Classification: "advisory", Reason: reason,
		Resolution: fmt.Sprintf("Run an immediate range sweep over %[1]s..%[2]s (full SHAs; %[2]s is this merge). First record review.stamp(base: %[1]s, head: %[2]s, verdict: \"claimed\") on %[3]s and commit it, then sweep %[1]s..%[2]s. Serial: run lead-review over that range before the next review-track merge or commit. Parallel route or parallel-worktree mode: review a pooled worktree pinned at %[2]s with Stamp: return while merges continue, even while earlier claimed sweeps run. Commit the closing ledger stamp on %[3]s.", cursor, commit, track),
	}
}

// prepareMergeWatermarkHint runs after merge locks and lease cleanup.
func (s *Server) prepareMergeWatermarkHint(key string, result *implMergeResult) {
	if !hasMergeDiagnostic(result.Diagnostics, "review_watermark_sweep") || s.effectivePrepareMode(key) != PrepareModeEnforce {
		return
	}
	for i := range result.Diagnostics {
		if result.Diagnostics[i].Code == "review_watermark_sweep" {
			result.Diagnostics[i].Resolution += s.namespaced(" Call {{ns}}/prepare for review rules before dispatching this sweep.")
		}
	}
}
