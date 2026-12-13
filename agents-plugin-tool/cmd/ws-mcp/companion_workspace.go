package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// The Brain (companion-work) is a global companion, not a project lead: it
// always runs in its own workspace under the daemon state dir, never in the
// project the user happened to have open, and observes every user session as
// a guest (conv.* peeks, peer mail). The workspace is a plain non-git
// directory; workflow.lang there resolves to the global layer.
const (
	companionHomeDir      = "companion"
	companionWorkspaceDir = "workspace"
	companionScratchDir   = "scratch"
)

// companionWorkspacePath is the dedicated Brain workspace under dir.
func companionWorkspacePath(dir string) string {
	return filepath.Join(dir, companionHomeDir, companionWorkspaceDir)
}

// companionScratchPath is the ephemeral pool's scratch parent under dir.
func companionScratchPath(dir string) string {
	return filepath.Join(dir, companionHomeDir, companionScratchDir)
}

// companionScratchRoot creates the ephemeral pool's scratch parent once at
// daemon start and returns it; "" (the OS temp dir) when it cannot be made.
// The pool creates and removes each job's scratch dir beneath it; nothing
// sweeps the parent, because a successor daemon overlaps a draining one.
func companionScratchRoot(dir string, logw io.Writer) string {
	root := companionScratchPath(dir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		if logw != nil {
			fmt.Fprintf(logw, "dashboard: companion scratch root %s: %v\n", root, err)
		}
		return ""
	}
	return companionCanonicalPath(root)
}

// companionCanonicalPath is p with symlinks resolved, the spelling a session
// records as its root (the runner canonicalizes plain-folder roots). A path
// not yet on disk resolves through its deepest existing ancestor; one with no
// resolvable ancestor is only cleaned.
func companionCanonicalPath(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for dir := p; ; {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return p
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// workspaceRoot is the root a Brain must run in. An explicit root (tests)
// overrides the dedicated workspace. The workspace is in the canonical
// spelling launchRoot records, resolved once at construction, so
// companionRootStale's string check matches a current Brain with no file I/O
// per call. It never creates the workspace.
func (r *companionRuntime) workspaceRoot() string {
	if r.root != "" {
		return r.root
	}
	if r.workspace != "" {
		return r.workspace
	}
	return companionCanonicalPath(companionWorkspacePath(r.dir))
}

// launchRoot returns workspaceRoot after creating it, in canonical form (the
// spelling the runner records). A failed create falls back to the state dir
// itself so a launch never fails on a missing home.
func (r *companionRuntime) launchRoot() string {
	root := r.workspaceRoot()
	if r.root != "" {
		return root
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		fmt.Fprintf(r.logw, "companion runtime: create companion workspace %s: %v\n", root, err)
		return r.dir
	}
	return companionCanonicalPath(root)
}

// companionRootStale reports whether a Brain recorded at have must be handed
// off to run in want. Only two roots are current: want itself, and the git
// toplevel enclosing want, because the runner normalizes a lead root to its
// enclosing checkout (a state dir inside one records that checkout, and
// handing off there would relaunch at the same root forever). Every other
// root is stale, an ancestor included: a pre-global Brain rooted in $HOME or
// a project above the cache dir must still migrate. Both sides compare
// canonically (symlinks resolved, see companionCanonicalPath), so either
// spelling of the same place is current; the plain string check runs first to
// skip the resolution in the common case.
func companionRootStale(have, want string) bool {
	have, want = strings.TrimSpace(have), strings.TrimSpace(want)
	if have == "" || want == "" {
		return false
	}
	if filepath.Clean(have) == filepath.Clean(want) {
		return false
	}
	h, w := companionCanonicalPath(have), companionCanonicalPath(want)
	if h == w {
		return false
	}
	top, ok := companionGitTop(w)
	return !ok || h != top
}

// companionGitTop is the nearest directory at or above dir holding a .git
// entry (a directory, or a linked worktree's file): the checkout the runner
// would normalize a lead root at dir to. ok is false outside any checkout.
func companionGitTop(dir string) (string, bool) {
	for d := dir; ; {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d, true
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		d = parent
	}
}

var _ wsagent.CompanionLiveSource = (*companionRuntime)(nil)

// BrainLiveContext supplies the Brain's live roster and focus, projected from
// the daemon's memory (no file read); ok is false while no daemon is live.
func (r *companionRuntime) BrainLiveContext() (wsdashboard.CompanionLiveSnapshot, bool) {
	d := r.liveDaemon()
	if d == nil {
		return wsdashboard.CompanionLiveSnapshot{}, false
	}
	return d.CompanionLiveSnapshot(), true
}

// installLiveHook routes the daemon's roster and focus changes to the
// runner's coalescing live-context delivery.
func (r *companionRuntime) installLiveHook(d *wsdashboard.Daemon) {
	if d != nil && r.agents != nil {
		d.SetCompanionLiveChanged(r.agents.NotifyCompanionLiveChanged)
		d.SetSquadChanged(r.agents.NotifySquadChanged)
	}
}

// brainMisplaced reports whether the open companion-work session replyID runs
// outside the dedicated workspace and must migrate there by clean handoff.
func (r *companionRuntime) brainMisplaced(replyID string) bool {
	rec, known := r.agents.CompanionRecord(replyID)
	return known && r.rootMisplaced(rec.Root)
}

// rootMisplaced is the one misplacement check for a Brain recorded at have.
// Every ensure, reuse, and startup path calls it, never companionRootStale
// directly, so the dedicated workspace applies launchRoot's state-dir fallback
// settlement. An explicit test root (r.root != "") never falls back, so it
// evaluates companionRootStale directly.
func (r *companionRuntime) rootMisplaced(have string) bool {
	if r.root != "" {
		return companionRootStale(have, r.workspaceRoot())
	}
	return companionMisplaced(have, r.dir, r.workspaceRoot())
}

// companionMisplaced is companionRootStale plus the launchRoot fallback: a
// Brain recorded at the state dir while the workspace cannot be created or
// does not exist is settled there, since handing off would relaunch at the
// state dir again on every start. The stat runs only when the root is stale
// and equals the state dir, never on the common path.
//
// The final stat asks whether want is an existing directory, the only target a
// migration can land in. A missing want, or a non-directory blocking the path,
// is exactly what launchRoot falls back to, so the state-dir Brain settles.
// Only called for the dedicated workspace (rootMisplaced skips it when r.root
// is set, because an explicit test root never falls back to r.dir).
func companionMisplaced(have, stateDir, want string) bool {
	if !companionRootStale(have, want) {
		return false
	}
	if companionRootStale(have, stateDir) {
		return true
	}
	st, err := os.Stat(want)
	return err == nil && st.IsDir()
}
