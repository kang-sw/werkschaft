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
// overrides the dedicated workspace. It touches no filesystem.
func (r *companionRuntime) workspaceRoot() string {
	if r.root != "" {
		return r.root
	}
	return companionWorkspacePath(r.dir)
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
// off to run in want. A Brain launched in a project root (the pre-global
// layout) is stale. have equal to want, or an ancestor of want, is current:
// the runner normalizes a lead root to its enclosing git toplevel, so a state
// dir inside a git checkout records that checkout, and handing off there would
// relaunch at the same root forever. Both sides compare canonically (symlinks
// resolved, see companionCanonicalPath), so a record in either spelling of the
// same place is current; the plain string check runs first to skip the
// resolution in the common case.
func companionRootStale(have, want string) bool {
	have, want = strings.TrimSpace(have), strings.TrimSpace(want)
	if have == "" || want == "" {
		return false
	}
	if dirContains(have, want) {
		return false
	}
	return !dirContains(companionCanonicalPath(have), companionCanonicalPath(want))
}

// dirContains reports whether want is parent or a descendant of it.
func dirContains(parent, want string) bool {
	parent, want = filepath.Clean(parent), filepath.Clean(want)
	if parent == want {
		return true
	}
	rel, err := filepath.Rel(parent, want)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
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
	}
}

// brainMisplaced reports whether the open companion-work session replyID runs
// outside the dedicated workspace and must migrate there by clean handoff.
func (r *companionRuntime) brainMisplaced(replyID string) bool {
	rec, known := r.agents.CompanionRecord(replyID)
	return known && companionRootStale(rec.Root, r.workspaceRoot())
}
