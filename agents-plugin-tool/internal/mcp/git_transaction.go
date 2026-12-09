package mcp

import (
	"context"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// lockTicketGitMutation preserves plain-folder ticket support. Git-backed
// tickets take the same outermost lock as commit, merge and pool mutations.
func (s *Server) lockTicketGitMutation(ctx context.Context, root string) (func(), error) {
	return s.lockTicketGitMutationWithMeta(ctx, root, "tickets.mutation", "")
}

func (s *Server) lockTicketGitMutationWithMeta(ctx context.Context, root, operation, sessionKey string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.rootIsPlain(root) {
		return func() {}, nil
	}
	return wsgit.LockGitTransactionWithMeta(ctx, s.gitRunner(), root, wsgit.LockHolderMeta{Operation: operation, SessionKey: strings.TrimSpace(sessionKey), Worktree: root})
}
