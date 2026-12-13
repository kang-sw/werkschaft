package mcp

import (
	"context"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsagent"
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
// that crosses the threshold. The pre-merge require gate remains separate.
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
	frontier, resolveErr := wsreview.ResolveCommitLocal(ctx, runner, root, status.Frontier.Head)
	if resolveErr != nil {
		frontier = status.Frontier.Head
	}
	ancestor, ancestryErr := wsreview.IsAncestorLocal(ctx, runner, root, frontier, commit)
	if resolveErr != nil || ancestryErr != nil || !ancestor {
		return &implMergeDiagnostic{
			Code: "review_watermark_diverged", Classification: "advisory",
			Reason:     fmt.Sprintf("Review watermark due after this merge landed, but ledger frontier head %s is not an ancestor of landed commit %s (rewritten or squashed history, or an uninspectable object); no sweep range can be stamped.", frontier, commit),
			Resolution: fmt.Sprintf("Stop and ask the user. Only on their approval, record a debt-reset bootstrap with review.stamp(base: %s, head: %s, verdict: \"bootstrap\", ref: \"debt-reset\") on %s and commit it; a reset accepts the range unreviewed, including at the release gate.", frontier, commit, track),
		}
	}
	reason := fmt.Sprintf("Review watermark due after this merge landed: %d merges, %d net lines behind %s (thresholds: %d merges / %d lines).", status.MergesBehind, status.LinesBehind, track, status.MergesThreshold, status.LinesThreshold)
	if status.LegacyMode {
		reason = fmt.Sprintf("Review watermark due after this merge landed: %d commits behind %s (threshold: %d commits).", status.LegacyCommitsBehind, track, status.LegacyThreshold)
	}
	return &implMergeDiagnostic{
		Code: "review_watermark_sweep", Classification: "advisory", Reason: reason,
		Resolution: fmt.Sprintf("Unless an immediate sweep is already in flight on %s (then launch nothing), run an immediate range sweep over %s..%s (full SHAs; %s is this merge). Serial: run lead-review over that range before the next review-track merge or commit. Parallel route or parallel-worktree mode: review a pooled worktree pinned at %s with Stamp: return while merges continue. Commit the ledger stamp on %s.", track, frontier, commit, commit, commit, track),
	}
}

// Only resident direct-child evidence changes the nudge; no ledger or Git
// state is written, and absent runner metadata leaves the normal handoff intact.
func (s *Server) calmInFlightReviewSweep(key string, result *implMergeResult) {
	if !hasMergeDiagnostic(result.Diagnostics, "review_watermark_sweep") || s.agents == nil || s.recordReader == nil {
		return
	}
	entry, found := s.lookupSession(key)
	if !found || entry.scope != roleLead {
		return
	}
	// Hosted token callers use ParentConversation; external leads use ParentLead.
	replyID := s.mailboxReplyID(key)
	children := s.agents.Children(wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: replyID})
	children = append(children, s.agents.Children(wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: replyID})...)
	for _, child := range children {
		status := wsagent.AgentStatus(child)
		if status != wsagent.AgentRunning && status != wsagent.AgentStarting && status != wsagent.AgentBackground {
			continue
		}
		// Record.Playbook is the exact stem captured both by spawn_playbook and
		// by the metadata marker in a rendered system_prompt passed to spawn.
		rec, ok := s.recordReader.RecordByReplyID(child.ID)
		if !ok || rec.Playbook != "review-handler" || rec.ClosedAt != "" || rec.HandedOffAt != "" {
			continue
		}
		for i := range result.Diagnostics {
			d := &result.Diagnostics[i]
			if d.Code == "review_watermark_sweep" {
				d.Code = "review_watermark_sweep_in_flight"
				d.Reason += " An active direct-child review-handler is already running."
				d.Resolution = "Wait for the in-flight review-handler to finish before launching another sweep."
			}
		}
		return
	}
}
