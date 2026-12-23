package mcp

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// A plain folder is a workspace root wsstate.PlainRoot confirms: Git
// explicitly reports no repository, or Git is unavailable
// (exec.ErrNotFound) and the bounded classifier clears it. Sessions,
// notes, mailbox, delegation, and ticket tracking work there; Git-only
// primitives answer plainUnsupportedError instead of an opaque git failure.

// projectModePlain is the project_mode value workflow_manual and
// workflow_state report for a plain-folder session. A Git root reports no
// project_mode line, so the field is additive.
const projectModePlain = "plain"

// projectModePlainLine is the Session State line a plain-folder session
// carries; the shipped playbooks branch on it.
const projectModePlainLine = "project_mode: " + projectModePlain + " (this folder is not a Git repository: skip branch, commit, merge, worktree, and review-watermark steps; edits/ticket moves stay on disk uncommitted; git.* and worktree.* answer unsupported; /lead-review and /lead-ship require Git; `git init` enables them in place, keeping notes, tickets, and sessions)"

// projectModePlainShortLine is the vanilla Session State line for a
// plain folder: the bare value, with none of the Git/ticket guidance the
// wsflow line carries.
const projectModePlainShortLine = "project_mode: " + projectModePlain

// withProjectModeForMode is withProjectMode for this connection's mode:
// vanilla renders the short plain line, wsflow the full guidance line.
func (s *Server) withProjectModeForMode(state string, plain bool) string {
	if !plain || !s.vanillaManual() {
		return withProjectMode(state, plain)
	}
	const heading = "## Session State\n"
	if !strings.HasPrefix(state, heading) {
		return projectModePlainShortLine + "\n\n" + state
	}
	return heading + projectModePlainShortLine + "\n" + state[len(heading):]
}

// withProjectMode inserts the project_mode line right under the Session State
// heading for a plain-folder session; a Git session's state is unchanged.
func withProjectMode(state string, plain bool) string {
	if !plain {
		return state
	}
	const heading = "## Session State\n"
	if !strings.HasPrefix(state, heading) {
		return projectModePlainLine + "\n\n" + state
	}
	return heading + projectModePlainLine + "\n" + state[len(heading):]
}

// rootIsPlain reports whether root resolves as a plain folder, through the
// cached wsstate resolution (no Git run on a warm hit).
func (s *Server) rootIsPlain(root string) bool {
	if root == "" {
		return false
	}
	return wsstate.IsPlainFolder(s.environ(), root)
}

// plainGitOnlyRefusal is the explicit unsupported notice for a git.* or
// worktree.* call whose session root is a plain folder, so the caller reads
// why instead of an opaque git failure. Any other tool, and a call whose root
// does not resolve (its handler reports that), gets "".
func (s *Server) plainGitOnlyRefusal(tool string, args, meta map[string]any) string {
	if !strings.HasPrefix(tool, "git.") && !strings.HasPrefix(tool, "worktree.") {
		return ""
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil || !s.rootIsPlain(root) {
		return ""
	}
	return plainUnsupportedError(tool, root).Error()
}

// plainUnsupportedError is the explicit refusal a Git-only tool returns in a
// plain folder.
func plainUnsupportedError(tool, root string) error {
	return fmt.Errorf("%s is unsupported here: %s is not a Git repository (project_mode: plain). Git-only tools (git.*, worktree.*) need a repository; run `git init` in the folder to promote it, and its notes, artifacts, and sessions carry over", tool, root)
}
