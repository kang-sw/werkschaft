// agent_cwd.go classifies a spawn whose effective working directory differs
// from the child's session root, and owns the one shared dual-base guidance
// used by both the spawn-time warning and the child's startup notice.
//
// A child's session key stays bound to its root while its native process
// runs in its working directory, so relative paths split across two bases:
// reads, git and default local exec resolve against the root, while the
// native shell and relative writes resolve against the working directory.
// The guidance therefore tells split-session callers to use explicit
// absolute paths (fs.*) and an explicit absolute cwd (local exec.*) rather
// than relying on that split; a later tightening that refuses relative or
// omitted bases under a split session only strengthens the same advice.
package wsagent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// cwdMismatchClass is how a spawn's effective working directory relates to
// the child's bound session root.
type cwdMismatchClass int

const (
	cwdMismatchNone cwdMismatchClass = iota
	cwdMismatchInsideRoot
	cwdMismatchOutsideRoot
	cwdMismatchOutsidePlain
	cwdMismatchOutsideGit
)

// classifyCwdBase reports the path-only relation between root and the
// effective working directory cwd (empty: root), plus the cleaned spellings
// to display. Canonical forms decide equality and containment, so a symlink
// or trailing-separator spelling of the root itself is same-root, never a
// subdirectory. It touches the filesystem only through EvalSymlinks inside
// canonicalWorktreePath and never probes for a .git entry.
func classifyCwdBase(root, cwd string) (cwdMismatchClass, string, string) {
	rootText, cwdText := strings.TrimSpace(root), strings.TrimSpace(cwd)
	if cwdText == "" {
		cwdText = rootText
	}
	if rootText != "" {
		root = filepath.Clean(rootText)
	} else {
		root = ""
	}
	if cwdText != "" {
		cwd = filepath.Clean(cwdText)
	} else {
		cwd = ""
	}
	if root == "" || cwd == "" || !filepath.IsAbs(root) || !filepath.IsAbs(cwd) {
		return cwdMismatchNone, root, cwd
	}
	canonRoot := canonicalWorktreePath(root)
	canonCwd := canonicalWorktreePath(cwd)
	if cwdPathsEqual(canonRoot, canonCwd) {
		return cwdMismatchNone, root, cwd
	}
	if worktreePathContains(canonRoot, canonCwd) {
		return cwdMismatchInsideRoot, root, cwd
	}
	return cwdMismatchOutsideRoot, root, cwd
}

func cwdPathsEqual(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// classifyCwdMismatch is the spawn-time classification: like
// classifyCwdBase, except an outside-root working directory is split into a
// plain folder and a Git checkout root by probing for a .git entry at the
// working directory itself. That probe runs only here (spawn time, external
// cwd only); instruction-time notices must not look it up.
func classifyCwdMismatch(root, cwd string) cwdMismatchClass {
	class, _, displayCwd := classifyCwdBase(root, cwd)
	if class != cwdMismatchOutsideRoot {
		return class
	}
	if _, err := os.Lstat(filepath.Join(displayCwd, ".git")); err == nil {
		return cwdMismatchOutsideGit
	}
	return cwdMismatchOutsidePlain
}

const cwdSplitGuidance = "relative `ws/fs.read`/`ws/fs.list`/`ws/fs.grep`/`ws/fs.glob`, `ws/git.*`, and default local `ws/exec.*` resolve against the session root, while the native shell and relative `ws/fs.write`/`ws/fs.edit` resolve against the working directory"

const cwdAbsoluteGuidance = "Use explicit absolute paths for `fs.*` calls and an explicit absolute `cwd` for local `exec.*` calls so the intended directory is unambiguous."

// spawnCwdMismatchWarnings returns the spawn-time warning for a child whose
// effective working directory differs from its session root, or nil when
// they coincide. skip suppresses it for deliberate overrides (web-research
// scratch) whose working directory is not the caller's choice.
func spawnCwdMismatchWarnings(root, cwd string, skip bool) []string {
	if skip {
		return nil
	}
	switch classifyCwdMismatch(root, cwd) {
	case cwdMismatchInsideRoot:
		_, displayRoot, displayCwd := classifyCwdBase(root, cwd)
		return []string{fmt.Sprintf("child working directory `%s` is a subdirectory of its session root `%s`: %s. %s", displayCwd, displayRoot, cwdSplitGuidance, cwdAbsoluteGuidance)}
	case cwdMismatchOutsidePlain:
		_, displayRoot, displayCwd := classifyCwdBase(root, cwd)
		return []string{fmt.Sprintf("child working directory `%s` is outside its session root `%s` and has no `.git` entry, so it is not a Git checkout root: a different `cwd` does not change the child's session key root or grant write or exec-cwd access. %s. Use explicit absolute paths plus `ws/agent.grant` for access outside the session root, and an explicit absolute `cwd` for local `exec.*` calls.", displayCwd, displayRoot, cwdSplitGuidance)}
	case cwdMismatchOutsideGit:
		_, displayRoot, displayCwd := classifyCwdBase(root, cwd)
		return []string{fmt.Sprintf("child working directory `%s` is a Git checkout root outside its session root `%s`: a different `cwd` does not change the child's session key root or grant write or exec-cwd access. %s. Spawn it with `worktree: %s` (without `cwd`) so its session root, session key, and working directory coincide, or use explicit absolute paths plus `ws/agent.grant` and an explicit absolute `cwd` for local `exec.*` calls.", displayCwd, displayRoot, cwdSplitGuidance, displayCwd)}
	}
	return nil
}

// cwdMismatchNotice is the child startup notice for a split-base session, or
// "" when the working directory is the session root. It classifies by path
// only: the external wording therefore gives the worktree recovery
// conditionally instead of probing for a .git entry at instruction time.
func cwdMismatchNotice(root, cwd string) string {
	switch class, displayRoot, displayCwd := classifyCwdBase(root, cwd); class {
	case cwdMismatchInsideRoot:
		return fmt.Sprintf("Working-directory mismatch: your working directory `%s` is a subdirectory of your session root `%s`: %s. %s", displayCwd, displayRoot, cwdSplitGuidance, cwdAbsoluteGuidance)
	case cwdMismatchOutsideRoot:
		return fmt.Sprintf("Working-directory mismatch: your working directory `%s` is outside your session root `%s`; the working directory does not change your session key root and grants no write or exec-cwd access. %s. %s If `%s` is a Git checkout root, respawn with `worktree: %s` (without `cwd`) so the session root, session key, and working directory coincide; otherwise use explicit absolute paths plus `ws/agent.grant` for access outside the session root.", displayCwd, displayRoot, cwdSplitGuidance, cwdAbsoluteGuidance, displayCwd, displayCwd)
	}
	return ""
}
