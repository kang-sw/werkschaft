package mcp

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// lockTicketGitMutation preserves plain-folder ticket support. Git-backed
// tickets take the same outermost lock as commit, merge and pool mutations.
func (s *Server) lockTicketGitMutation(ctx context.Context, root string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.rootIsPlain(root) {
		return func() {}, nil
	}
	return wsgit.LockGitTransaction(ctx, s.gitRunner(), root)
}
