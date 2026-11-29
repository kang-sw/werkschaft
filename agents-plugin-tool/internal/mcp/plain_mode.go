package mcp

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// A plain folder is a workspace root Git explicitly reports as no repository
// (wsstate.PlainRoot). Sessions, notes, mailbox, delegation, and ticket
// tracking work there; Git-only primitives answer plainUnsupportedError
// instead of an opaque git failure.

// projectModePlain is the project_mode value workflow_manual and
// workflow_state report for a plain-folder session. A Git root reports no
// project_mode line, so the field is additive.
const projectModePlain = "plain"

// rootIsPlain reports whether root resolves as a plain folder, through the
// cached wsstate resolution (no Git run on a warm hit).
func (s *Server) rootIsPlain(root string) bool {
	if root == "" {
		return false
	}
	return wsstate.IsPlainFolder(s.environ(), root)
}

// plainUnsupportedError is the explicit refusal a Git-only tool returns in a
// plain folder.
func plainUnsupportedError(tool, root string) error {
	return fmt.Errorf("%s is unsupported here: %s is not a Git repository (project_mode: plain). Git-only tools (git.*, worktree.*) need a repository; run `git init` in the folder to promote it, and its notes, artifacts, and sessions carry over", tool, root)
}
