package wsdevassets

import (
	"errors"
	"sync/atomic"
)

// Live-source guard (ticket 261225-feat-live-source-git-state-conflict-guard).
//
// A mounted root is "held" while its worktree has a Git operation in progress
// (one of gitOpMarkers in the per-worktree gitdir) or a watched asset file
// carries a column-0 conflict marker. While held the watcher withholds
// publication (Current stays on the last clean Snapshot), Cache.Load serves
// only memoized or same-root last-good output and otherwise returns a
// *HoldError, and lazy live reads outside a build consult Snapshot.HoldErr.
// Hold state is read lock-free through the snapshot's per-mount liveState; it
// never touches disk on a request path.

// ErrHeld matches (errors.Is) every *HoldError.
var ErrHeld = errors.New("dev assets: live source held")

// HoldError reports a refused live build or read while the mount is held.
type HoldError struct{ Reason string }

func (e *HoldError) Error() string        { return "dev assets: live source held: " + e.Reason }
func (e *HoldError) Is(target error) bool { return target == ErrHeld }

// gitOpMarkers are the per-worktree gitdir entries that mean a Git operation
// is in progress, in hold-reason priority order.
var gitOpMarkers = []struct{ name, op string }{
	{"MERGE_HEAD", "merge"},
	{"REBASE_HEAD", "rebase"},
	{"rebase-merge", "rebase"},
	{"rebase-apply", "rebase"},
	{"CHERRY_PICK_HEAD", "cherry-pick"},
	{"REVERT_HEAD", "revert"},
	{"BISECT_LOG", "bisect"},
}

// liveState is one mount's guard state, shared by every Snapshot published
// for that mount (explicit publication and watcher edits alike). A new mount
// (root switch or watcher reinstall) gets a fresh liveState, so a hold never
// carries over to another root.
type liveState struct {
	// hold is nil while clean, else the current hold reason.
	hold atomic.Pointer[string]
	// seq bumps on every raw native event and every poll-detected change,
	// before debounce; settled is the seq the watcher last finished
	// evaluating (publish, hold, or confirm clean). Cache.Load memoizes and
	// promotes a build only when seq == settled at start and seq is
	// unchanged at completion.
	seq     atomic.Uint64
	settled atomic.Uint64
	// applied is the newest watcher verdict id applied; guarded by
	// publication. Older verdicts delivered out of order are dropped.
	applied uint64
	// gitDir is the per-worktree gitdir resolved once at mount; "" means
	// the root is not inside a Git worktree (the Git probe is then clean).
	gitDir string
}

func (l *liveState) holdReason() (string, bool) {
	if l == nil {
		return "", false
	}
	if p := l.hold.Load(); p != nil {
		return *p, true
	}
	return "", false
}

// HoldReason reports whether s's mount is currently held and why. It is
// lock-free and performs no I/O. Inactive snapshots are never held.
func (s *Snapshot) HoldReason() (string, bool) {
	if s == nil || s.Root == nil {
		return "", false
	}
	return s.live.holdReason()
}

// HoldErr returns a *HoldError while s's mount is held, else nil.
func (s *Snapshot) HoldErr() error {
	if reason, held := s.HoldReason(); held {
		return &HoldError{Reason: reason}
	}
	return nil
}

// Preflight is a one-off Git-operation probe plus full conflict scan of a
// candidate root. Only the explicit swap route and env-driven startup run it
// (the named request-path exemption); its gitdir and per-file scan memo seed
// the mount so the watcher does not recompute them.
type Preflight struct {
	root   *Root
	gitDir string
	scan   scanMemo
	reason string
}

// Probe runs the preflight for root. A nil root yields a nil (clean) result.
func Probe(root *Root) *Preflight {
	if root == nil {
		return nil
	}
	p := &Preflight{root: root}
	// Spine stub: the probe and scan land with the guard implementation.
	return p
}

// Root is the probed root.
func (p *Preflight) Root() *Root {
	if p == nil {
		return nil
	}
	return p.root
}

// Clean reports that neither a Git operation nor a conflict marker was found.
func (p *Preflight) Clean() bool { return p == nil || p.reason == "" }

// HoldReason is the deterministic hold reason ("" when clean). A Git
// operation is reported before conflict markers when both apply.
func (p *Preflight) HoldReason() string {
	if p == nil {
		return ""
	}
	return p.reason
}

// SwapProbed publishes p's root with p's verdict as the mount's initial hold
// state, like SwapWithStatus. The verdict is computed outside the
// publication lock; the watcher re-checks once armed. A nil p reverts.
func SwapProbed(p *Preflight) PublicationStatus {
	publication.Lock()
	defer publication.Unlock()
	publishLocked(p.Root())
	return statusLocked()
}

// scanMemo maps a watched file path to its last conflict-scan result keyed
// by metadata fingerprint, so unchanged files are never re-read.
type scanMemo map[string]scanEntry

type scanEntry struct {
	mtimeNs  int64
	size     int64
	mode     uint32
	conflict bool
}
