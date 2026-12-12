package mcp

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsreview"
)

func (s *Server) reviewWatermarkNudge(root, key string) string {
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	policy := wsreview.ResolveCheckpointPolicy(root, wsreview.ConfigPolicyLookup(&resolver, key))
	return wsreview.CheckpointNudgeWithPolicy(context.Background(), s.gitRunner(), root, policy)
}

// Marker advisories inspect the committed track tip; unlike the general
// checkpoint banner, a failed track/tip resolution emits no baseline notice.
func (s *Server) reviewMarkerWatermarkNudge(root, key string) string {
	ctx := context.Background()
	runner := s.gitRunner()
	track, err := wsreview.ResolveTrackWith(ctx, runner, root)
	if err != nil {
		return ""
	}
	tip, err := wsreview.ResolveCommitLocal(ctx, runner, root, "refs/heads/"+track)
	if err != nil {
		return ""
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	policy := wsreview.ResolveCheckpointPolicy(root, wsreview.ConfigPolicyLookup(&resolver, key))
	return wsreview.CheckpointStatusAtCommit(ctx, runner, root, track, tip, policy).NudgeText
}
