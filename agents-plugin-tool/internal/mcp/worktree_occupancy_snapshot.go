package mcp

import (
	"context"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// WorktreeChildrenSnapshotReader is optional on a lifecycle occupancy reader.
// It observes retained metadata without starting loops, refreshing admission
// evidence, or reading files. Lifecycle mutations still use WorktreeChildrenReader.
type WorktreeChildrenSnapshotReader interface {
	WorktreeChildrenSnapshot(worktree string) []wsagent.BoundWorktreeChild
}

func (s *Server) worktreeOccupancySnapshot(ctx context.Context, target string) (worktreeOccupancy, error) {
	if err := ctx.Err(); err != nil {
		return worktreeOccupancy{}, err
	}
	if reader, ok := s.worktreeChildren.(WorktreeChildrenSnapshotReader); ok {
		return worktreeOccupancy{Children: reader.WorktreeChildrenSnapshot(target)}, nil
	}
	if s.worktreeChildren != nil || s.workerForwards() {
		// Older/forward-only readers cannot promise a non-mutating query.
		// Unknown diagnostics preserve lifecycle admission's stronger contract.
		return worktreeOccupancy{}, fmt.Errorf("runtime occupancy snapshot unavailable on this connection")
	}
	return worktreeOccupancy{}, nil
}
