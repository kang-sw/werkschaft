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
