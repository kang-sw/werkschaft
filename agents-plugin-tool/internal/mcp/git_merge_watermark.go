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
