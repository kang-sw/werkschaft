package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// worktreeReleaseBeforePoolLockAttempt gates the release lock-order test at
// the point where the pool lock is about to be attempted. It is nil in normal
// operation and must not be used as a production synchronization mechanism.
var worktreeReleaseBeforePoolLockAttempt func(string)

// worktreeProfileLookup resolves a profile name at release time. It reports
// found=false for a name no scope defines any longer, and an error when the
// profiles could not be resolved at all.
type worktreeProfileLookup func(name string) (resolvedWorktreeProfile, bool, error)

// staticProfileLookup serves a lookup from one resolution result.
func staticProfileLookup(profiles []resolvedWorktreeProfile, resolveErr error) worktreeProfileLookup {
	return func(name string) (resolvedWorktreeProfile, bool, error) {
		if resolveErr != nil {
			return resolvedWorktreeProfile{}, false, resolveErr
		}
		p, ok := findWorktreeProfile(profiles, name)
		return p, ok, nil
	}
}

// worktreeReleaseResult is the return shape of worktree.release.
type worktreeReleaseResult struct {
	Path     string            `json:"path"`
	Detached bool              `json:"detached"`
	Profile  string            `json:"profile"`
	Hooks    []worktreeHookRun `json:"hooks,omitempty"`
	Warnings []string          `json:"warnings,omitempty"`
}

func (r worktreeReleaseResult) text() string {
	text := fmt.Sprintf("released: %s\ndetached: %t\nprofile: %s\n", r.Path, r.Detached, r.Profile)
	for _, h := range r.Hooks {
		text += h.text()
	}
	for _, w := range r.Warnings {
		text += "warning: " + w + "\n"
	}
	return text
}

// ownedPoolWorktree canonicalizes wtPath through git and refuses, on behalf of
// tool, anything but a registered linked worktree under the owned pool: the
// primary worktree and foreign paths are never hygiene-reset or removed. It
// returns the canonical target, its worktree-list entry, and the primary root.
func ownedPoolWorktree(ctx context.Context, runner wsgit.Runner, wtPath, poolConfigValue, tool string) (string, worktreeEntry, string, error) {
	wtPath = strings.TrimSpace(wtPath)
	if wtPath == "" {
		return "", worktreeEntry{}, "", fmt.Errorf("%s requires a path", tool)
	}
	entries, err := listWorktrees(ctx, runner, wtPath)
	if err != nil {
		return "", worktreeEntry{}, "", err
	}
	if len(entries) == 0 {
		return "", worktreeEntry{}, "", fmt.Errorf("could not resolve the primary worktree for %q", wtPath)
	}
	mainRoot := entries[0].Path
	// Canonicalize the target through git so a symlinked or non-clean path
	// compares against the git-canonical worktree-list paths.
	target, err := wtRun(ctx, runner, wtPath, "rev-parse", "--path-format=absolute", "--show-toplevel")
	if err != nil {
		return "", worktreeEntry{}, "", err
	}
	target = filepath.Clean(target)
	if target == filepath.Clean(mainRoot) {
		return "", worktreeEntry{}, "", fmt.Errorf("%s refuses the primary worktree %q", tool, target)
	}
	poolRoots := ownedPoolRoots(poolConfigValue, mainRoot)
	if !underAnyPool(poolRoots, target) {
		return "", worktreeEntry{}, "", fmt.Errorf("%s refuses %q: not under the owned worktree pool %q", tool, target, poolRoots[0])
	}
	if inPoolTrash(poolRoots, target) {
		return "", worktreeEntry{}, "", fmt.Errorf("%s refuses %q: it is in the pool's %s directory, which holds removed worktrees awaiting deletion", tool, target, poolTrashDirName)
	}
	for _, e := range entries {
		if pathsEqual(e.Path, target) {
			return target, e, mainRoot, nil
		}
	}
	return "", worktreeEntry{}, "", fmt.Errorf("%s refuses %q: not a registered git worktree", tool, target)
}

// releaseHolderCheck refuses a release by anyone but target's leaseholder,
// and of a dirty target with no lease.
func releaseHolderCheck(ctx context.Context, runner wsgit.Runner, target string, caller worktreeReleaseCaller) error {
	lease, err := readWorktreeLease(ctx, runner, target)
	if err != nil {
		return fmt.Errorf("worktree.release: %w", err)
	}
	if lease != nil && (lease.ParentKey != "" || lease.WorkerKey != "") {
		if leaseHeldBy(*lease, caller) {
			return nil
		}
		return fmt.Errorf("worktree.release refuses %s: it is leased to worker %s under lead %s (acquired %s), not to this caller; another session may have acquired it since you last held it. Nothing was changed. Re-check worktree.list against your own state. Cleaning up a worktree whose owner is gone: pass force: true, once you have confirmed that leaseholder is gone or agreed", target, lease.WorkerKey, lease.ParentKey, lease.AcquiredAt)
	}
	dirty, err := wsgit.PorcelainPaths(ctx, runner, target)
	if err != nil {
		return fmt.Errorf("worktree.release: read the status of %s: %w", target, err)
	}
	if len(dirty) > 0 {
		if len(dirty) > 5 {
			dirty = append(dirty[:5], "...")
		}
		return fmt.Errorf("worktree.release refuses %s: it has no worktree lease, so its holder is unknown, and it has uncommitted changes or untracked files (%s) the release would discard. Nothing was changed. Commit or discard them. Cleaning up a worktree whose owner is gone: pass force: true, once you have confirmed that owner is gone or agreed", target, strings.Join(dirty, ", "))
	}
	return nil
}

// leaseHeldBy reports whether caller may release a worktree under lease by
// identity: it is the lease's worker or parent, or an ancestor session of
// the parent (a lead releasing what its spawned agent acquired, by path
// alone). Naming the lease's worker key (the key argument) is enough only
// for a root lead: any other caller, a parented lead-scoped worker included,
// would otherwise release a sibling's worktree by knowing its key.
func leaseHeldBy(lease worktreeLease, caller worktreeReleaseCaller) bool {
	if caller.LeadKey != "" {
		if lease.ParentKey == caller.LeadKey || lease.WorkerKey == caller.LeadKey {
			return true
		}
	}
	if caller.IsTopLevelLead && caller.WorkerKey != "" && lease.WorkerKey == caller.WorkerKey {
		return true
	}
	if caller.IsAncestor != nil && caller.LeadKey != "" && lease.ParentKey != "" && caller.IsAncestor(caller.LeadKey, lease.ParentKey) {
		return true
	}
	return false
}

// worktreeLegacyLabel is the profile an unmarked pooled worktree reports.
const worktreeLegacyLabel = "legacy"

// releaseWorktree returns a worktree to the pool: run its profile's
// pre_release hooks (a failure leaves the worktree untouched and leased), clean
// it (keeping its profile's preserve patterns), detach HEAD so it becomes
// reuse-eligible, and remove its worktree lease. It never deletes the worktree — the expensive
// derivation is what the pool amortizes. An unmarked (legacy) worktree gets
// the pre-profile hygiene only; a worktree whose profile no longer resolves
// gets the same, with a warning.
//
// Because reset --hard/clean -ffdx are destructive, release refuses any target
// that is not a linked worktree under the owned pool: it never touches the
// primary worktree or a foreign path. This is the symmetric guard to acquire's
// reuse-eligibility rule — a mistaken path or a lead's own key bound to the main
// root must not hard-reset the primary working tree.
func releaseWorktree(ctx context.Context, runner wsgit.Runner, env []string, wtPath, poolConfigValue string, lookup worktreeProfileLookup) (worktreeReleaseResult, error) {
	return releaseWorktreeAs(ctx, runner, env, wtPath, poolConfigValue, lookup, nil)
}

// worktreeReleaseCaller is who asks worktree.release: the caller's session
// key (a lead's or a delegate's, or the worker key an acquire minted, which
// has its acquirer's scope), the worker key it named (empty when it named a
// path), its root-lead and ancestor tests (leaseHeldBy), force, an
// optional daemon-wide bound-child check run under the per-worktree lock
// (non-forced releases only), an optional running-exec-job check naming the
// jobs to a non-forced release, an optional exec fence refusing any release
// while a job runs in the target, an optional check that the daemon will take the
// release notice, run under that lock for every release, whose finding about
// the bound agents (bindings) the notice receives, and an optional notice of
// the completed release, whose lines join the result's warnings.
type worktreeReleaseCaller struct {
	LeadKey   string
	WorkerKey string
	// IsTopLevelLead is the caller key's root-lead test; only a root lead may
	// release by naming the lease's worker key (leaseHeldBy).
	IsTopLevelLead bool
	// IsAncestor, when set, reports whether candidate is an ancestor session
	// of descendant (sessionStore.isAncestor), admitting a lead's release of
	// a worktree its spawned agent leased.
	IsAncestor    func(candidate, descendant string) bool
	Force         bool
	CheckChildren func(ctx context.Context, target string) error
	// CheckExecJobs is the running-hosted-exec-job check, run next to
	// CheckChildren under the same lock; it names the jobs to a non-forced
	// release.
	CheckExecJobs func(target string) error
	// FenceExec, when set, refuses the release while an exec job runs in
	// the target and otherwise holds new jobs there off until the returned
	// unfence (worktreeExecFence); run under the per-worktree lock, force or
	// not.
	FenceExec   func(target string) (func(), error)
	CheckNotice func(ctx context.Context, target string) releaseBindings
	Released    func(ctx context.Context, target string, releasedAt time.Time, cancelTurns bool, bindings releaseBindings) worktreeReleaseNotice
	// bindings is CheckNotice's finding, kept for Released.
	bindings releaseBindings
}

// releaseBindings is what the notice check learned about the agents bound to
// a release's target: unknown when it did not look or its occupancy read
// failed, so no warning may claim either way.
type releaseBindings struct {
	kind releaseBindingsKind
	// live names the live bound agents (address and state) of a
	// releaseBindingsLive finding, for a warning to name.
	live []string
}

type releaseBindingsKind int

const (
	releaseBindingsUnknown releaseBindingsKind = iota
	releaseBindingsNoneLive
	releaseBindingsLive
)

// worktreeReleaseNotice is the outcome of a completed release's notice and
// the warning lines it adds.
type worktreeReleaseNotice struct {
	Outcome releaseNoticeOutcome
	Lines   []string
}

// releaseNoticeOutcome is what is known of a release notice: whether one was
// sent at all, and whether the daemon is known to have applied it (ended the
// earlier bindings in memory, so they take no further input), known not to
// have (a written refusal), or neither (its answer was lost).
type releaseNoticeOutcome int

const (
	// releaseNoticeNotSent: no daemon was told (none to send it to).
	releaseNoticeNotSent releaseNoticeOutcome = iota
	// releaseNoticeApplied: the daemon answered that it applied the notice.
	releaseNoticeApplied
	// releaseNoticeRefused: the daemon answered with a refusal; not applied.
	releaseNoticeRefused
	// releaseNoticeOldDaemon: the daemon answered its unknown-route refusal;
	// it predates release notices, so it neither applied this one nor reads
	// the boundary when it starts or wakes an agent.
	releaseNoticeOldDaemon
	// releaseNoticeUnconfirmed: the notice was sent but no answer was read
	// (timeout, lost connection, unreadable answer). The daemon applies a
	// notice before it answers, so it may have applied this one.
	releaseNoticeUnconfirmed
)

// worktreeReleaseColdPath is what holds for an agent's next start or wake in
// a released worktree: only a daemon with release notices reads the boundary
// then, so it is not promised of an older daemon build.
const worktreeReleaseColdPath = "a release-aware daemon reads the boundary at any later start or wake here and refuses it (an older daemon build does not)"

// recordWorktreeRelease writes a release's boundary marker; a variable so a
// test can make the write fail.
var recordWorktreeRelease = wsgit.RecordWorktreeRelease

// removeReleasedWorktreeLease removes a released worktree's lease, the
// release's last step; a variable so a test can make it fail.
var removeReleasedWorktreeLease = removeWorktreeLease

// worktreeOccupancy is the daemon's view of a worktree: its non-closed bound
// conversations.
type worktreeOccupancy struct {
	Children []wsagent.BoundWorktreeChild
}

// worktreeReleaseNotifier is the optional release notice of the daemon-side
// reader (wsagent.Runner implements it).
// WorktreeChildrenReader queries the daemon's runner for non-closed
// conversations bound to a worktree. Set for every daemon-hosted server
// (including token-forwarding workers) without granting the lead runner handle.
type WorktreeChildrenReader interface {
	ActiveChildrenInWorktree(worktree string) []wsagent.BoundWorktreeChild
}

// HasWorktreeChildrenReader reports whether this server holds a direct
// daemon-side bound-child reader (for wiring tests).
func (s *Server) HasWorktreeChildrenReader() bool { return s.worktreeChildren != nil }

type worktreeReleaseNotifier interface {
	CheckoutReleased(worktree string, releasedAt time.Time, cancelTurns bool) []wsagent.ReleasedConversation
}

// worktreeOccupancy reads target's occupancy. Daemon-hosted servers query the
// runner directly in memory; a token-bearing connection without a local
// runner forwards to the daemon's token route. A server with no daemon to ask
// has nothing bound; an error means the daemon could not answer.
func (s *Server) worktreeOccupancy(ctx context.Context, target string) (worktreeOccupancy, error) {
	var occ worktreeOccupancy
	switch {
	case s.worktreeChildren != nil:
		occ.Children = s.worktreeChildren.ActiveChildrenInWorktree(target)
		return occ, nil
	case s.workerForwards():
		var answer struct {
			Children []wsagent.BoundWorktreeChild `json:"children"`
		}
		if err := s.workerCall(ctx, "worktree.children", map[string]any{"worktree": target}, workerForwardTimeout, &answer); err != nil {
			return occ, err
		}
		occ.Children = answer.Children
	}
	return occ, nil
}

// currentBindings are the children a release counts: every non-closed one
// but those bound before the worktree's last completed release, which that
// release already ended. With no recorded release every non-closed child
// counts. A closed child still listed because its process is stopping keeps
// only acquisition out (worktreeBusy); release refuses for open children.
func currentBindings(children []wsagent.BoundWorktreeChild) []wsagent.BoundWorktreeChild {
	var out []wsagent.BoundWorktreeChild
	for _, child := range children {
		if !child.BoundBeforeRelease && child.State != wsagent.AgentClosed {
			out = append(out, child)
		}
	}
	return out
}

// checkWorktreeBoundChildren refuses a non-forced worktree.release while a
// conversation bound since target's last completed release is not closed,
// naming each. A conversation bound before that release no longer counts. A
// daemon that cannot answer fails closed.
func (s *Server) checkWorktreeBoundChildren(ctx context.Context, target string) error {
	occ, err := s.worktreeOccupancy(ctx, target)
	if err != nil {
		return fmt.Errorf("worktree.release refuses %s: could not check bound child agents with the daemon (%v). Nothing was changed. Retry once the daemon answers, or pass force: true once you have confirmed no child is bound to this worktree", target, err)
	}
	children := currentBindings(occ.Children)
	if len(children) == 0 {
		return nil
	}
	parts := make([]string, 0, len(children))
	for _, child := range children {
		if child.State != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", child.Address, child.State))
		} else {
			parts = append(parts, child.Address)
		}
	}
	return fmt.Errorf("worktree.release refuses %s: non-closed child agent(s) are still bound to this worktree (%s). Nothing was changed. Wait for them to finish or close them before releasing; pass force: true only if you intend to clean the worktree while they remain open", target, strings.Join(parts, ", "))
}

// worktreeBusy is acquisition's daemon-side check of a reuse candidate: busy
// while a conversation bound since its last completed release (or, with none
// recorded, any bound conversation) is listed (open, or closed with its
// process still held), or while a conversation bound before that release
// still has a live process. A daemon that cannot answer makes it busy.
// Exec jobs are acquisition's exec fence's concern, not this check's.
func (s *Server) worktreeBusy(ctx context.Context, target string) bool {
	occ, err := s.worktreeOccupancy(ctx, target)
	if err != nil {
		return true
	}
	return len(occupyingChildren(occ.Children)) > 0
}

// occupyingChildren are the children that occupy a worktree: bound since its
// last completed release (or with none recorded), or bound before it but
// still live. The one definition of "occupied" for acquisition and removal.
func occupyingChildren(children []wsagent.BoundWorktreeChild) []wsagent.BoundWorktreeChild {
	var out []wsagent.BoundWorktreeChild
	for _, child := range children {
		if !child.BoundBeforeRelease || child.Live {
			out = append(out, child)
		}
	}
	return out
}
