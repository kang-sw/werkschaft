// agent_cwd.go classifies a spawn whose effective working directory differs
// from the child's session root, and owns the one shared dual-base guidance
// used by both the spawn-time warning and the child's startup notice.
//
// A child's session key stays bound to its root while its native process
// runs in its working directory. In such a split session, relative or
// omitted-base fs.* calls and local exec.* calls with an omitted or
// relative cwd are refused (the dispatch guard owns that enforcement);
// the guidance therefore tells split-session callers to retry with
// explicit absolute paths (fs.*) and an explicit absolute cwd (local
// exec.*, including exec.locked hold mode), while preserving that the
// native shell still runs in the working directory and ws/git.* still
// resolve against the session root.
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
	if root == cwd {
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

// classifyCwdSpawn is the spawn-time classification: like
// classifyCwdBase, except an outside-root working directory is split into a
// plain folder and a Git checkout root by probing for a .git entry at the
// working directory itself. That probe runs only here (spawn time, external
// cwd only); instruction-time notices must not look it up. It returns the
// cleaned spellings to display so a spawn classifies exactly once.
func classifyCwdSpawn(root, cwd string) (cwdMismatchClass, string, string) {
	class, displayRoot, displayCwd := classifyCwdBase(root, cwd)
	if class != cwdMismatchOutsideRoot {
		return class, displayRoot, displayCwd
	}
	if _, err := os.Lstat(filepath.Join(displayCwd, ".git")); err == nil {
		return cwdMismatchOutsideGit, displayRoot, displayCwd
	}
	return cwdMismatchOutsidePlain, displayRoot, displayCwd
}

func classifyCwdMismatch(root, cwd string) cwdMismatchClass {
	class, _, _ := classifyCwdSpawn(root, cwd)
	return class
}

const cwdSplitGuidance = "relative or omitted-base `fs.*` calls and local `exec.*` calls with an omitted or relative `cwd` (including `exec.locked` hold mode) are refused in a split session (session root and cwd differ). The native shell still runs in the working directory, and `ws/git.*` still resolve against the session root"

const cwdAbsoluteGuidance = "Use explicit absolute paths for `fs.*` calls and an explicit absolute `cwd` for local `exec.*` calls so the intended directory is unambiguous."

// spawnCwdMismatchWarnings returns the spawn-time warning for a child whose
// effective working directory differs from its session root, or nil when
// they coincide. skip suppresses it for deliberate overrides (web-research
// scratch) whose working directory is not the caller's choice.
func spawnCwdMismatchWarnings(root, cwd string, skip bool) []string {
	if skip {
		return nil
	}
	class, displayRoot, displayCwd := classifyCwdSpawn(root, cwd)
	switch class {
	case cwdMismatchInsideRoot:
		return []string{fmt.Sprintf("child working directory `%s` is a subdirectory of its session root `%s`: %s. %s", displayCwd, displayRoot, cwdSplitGuidance, cwdAbsoluteGuidance)}
	case cwdMismatchOutsidePlain:
		return []string{fmt.Sprintf("child working directory `%s` is outside its session root `%s` and has no `.git` entry, so it is not a Git checkout root: a different `cwd` does not change the child's session key root or grant write or exec-cwd access. %s. Use explicit absolute paths plus `ws/agent.grant` for access outside the session root, and an explicit absolute `cwd` for local `exec.*` calls.", displayCwd, displayRoot, cwdSplitGuidance)}
	case cwdMismatchOutsideGit:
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
