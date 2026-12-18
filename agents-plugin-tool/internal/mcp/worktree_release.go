package mcp

import (
	"context"
	"errors"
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

// checkWorktreeReleaseNotice reports, before a release changes anything, what
// is known of the agents bound to target, for the warning of a notice that
// cannot be delivered. A daemon that predates release notices (it answers a
// probe notice with its unknown-route refusal) keeps running the bindings the
// release ends; the release still proceeds, as v0.51.0's own forced release
// did, and its warning names the live agents it leaves running (owner
// Decision (2182)=a, a scoped reversal of the refusal for old daemons only).
// A daemon-hosted server answers in memory and always takes the notice. It
// returns what it learned of the bound agents: none live only when the
// occupancy read succeeded and listed none, unknown when it did not look or
// that read failed.
func (s *Server) checkWorktreeReleaseNotice(ctx context.Context, target string) releaseBindings {
	if s.worktreeChildren != nil || !s.workerForwards() {
		return releaseBindings{}
	}
	occ, err := s.worktreeOccupancy(ctx, target)
	if err != nil {
		return releaseBindings{}
	}
	if !liveBoundChildren(occ.Children) {
		return releaseBindings{kind: releaseBindingsNoneLive}
	}
	var live []string
	for _, child := range occ.Children {
		if (!child.BoundBeforeRelease && child.State != wsagent.AgentClosed) || child.Live {
			if child.State != "" {
				live = append(live, fmt.Sprintf("%s (%s)", child.Address, child.State))
			} else {
				live = append(live, child.Address)
			}
		}
	}
	return releaseBindings{kind: releaseBindingsLive, live: live}
}

// worktreeReleaseDaemonSwap is the recovery an older daemon needs: only a
// daemon build that has the release-notice route takes notices, so starting
// the same older binary again changes nothing.
const worktreeReleaseDaemonSwap = "Swap the daemon for a release-aware build (the one matching this ws-mcp); restarting the same older daemon binary does not help"

// liveBoundChildren reports whether any listed child could still run in the
// worktree: a current binding that is not closed, or any child whose process
// is still held. An older daemon reports neither flag, so each non-closed
// child it lists counts.
func liveBoundChildren(children []wsagent.BoundWorktreeChild) bool {
	for _, child := range children {
		if (!child.BoundBeforeRelease && child.State != wsagent.AgentClosed) || child.Live {
			return true
		}
	}
	return false
}

// unknownAgentRoute reports whether err is a daemon's refusal of a route it
// does not have: an older daemon's answer to a newer request.
func unknownAgentRoute(err error) bool {
	return strings.Contains(err.Error(), "unknown agent route")
}

// notifyWorktreeReleased tells the daemon that target's release completed at
// releasedAt: conversations bound before it take no further input there,
// and with cancelTurns (a forced release) their running turns are
// interrupted. Each returned line reports a cancelled turn, a failed
// interrupt (whose process keeps running; the worktree stays out of reuse
// while it lives), a daemon that cancels no turn for this caller, or a
// daemon that could not be told; bindings is the notice check's finding,
// which a failed notice's warning states no more than.
func (s *Server) notifyWorktreeReleased(ctx context.Context, target string, releasedAt time.Time, cancelTurns bool, bindings releaseBindings) worktreeReleaseNotice {
	var convs []wsagent.ReleasedConversation
	var lines []string
	switch {
	case s.worktreeChildren != nil:
		notifier, ok := s.worktreeChildren.(worktreeReleaseNotifier)
		if !ok {
			return worktreeReleaseNotice{Outcome: releaseNoticeNotSent, Lines: []string{worktreeReleaseNoNotice}}
		}
		convs = notifier.CheckoutReleased(target, releasedAt, cancelTurns)
	case s.workerForwards():
		var answer struct {
			Conversations []wsagent.ReleasedConversation `json:"conversations"`
			CancelRefused bool                           `json:"cancel_refused"`
		}
		body := map[string]any{"worktree": target, "released_at": releasedAt.UTC().Format(time.RFC3339Nano), "cancel_turns": cancelTurns}
		if err := s.workerCall(ctx, "worktree.released", body, workerForwardTimeout, &answer); err != nil {
			return worktreeReleaseNoticeFailure(err, cancelTurns, bindings)
		}
		convs = answer.Conversations
		if answer.CancelRefused {
			lines = append(lines, "the daemon cancels running turns only for a root lead's forced release, so the running turns of agents bound here before this release were not cancelled; their bindings are still ended")
		}
	default:
		return worktreeReleaseNotice{Outcome: releaseNoticeNotSent, Lines: []string{worktreeReleaseNoNotice}}
	}
	for _, conv := range convs {
		switch {
		case conv.Error != "":
			lines = append(lines, fmt.Sprintf("could not cancel the running turn of %s (interrupt failed: %s); its process keeps running, and this worktree stays out of reuse while it lives", conv.Address, conv.Error))
		case conv.Cancelled:
			lines = append(lines, fmt.Sprintf("cancelled the running turn of %s, bound before this release", conv.Address))
		}
	}
	return worktreeReleaseNotice{Outcome: releaseNoticeApplied, Lines: lines}
}

// worktreeReleaseNoNotice is the warning of a release this server had no
// daemon to tell: a daemon it cannot reach did not hear of it.
const worktreeReleaseNoNotice = "no ws daemon was told about this release (this ws-mcp has no daemon connection to send it on): an agent bound here before it whose process runs in a daemon can still take input in this worktree until that process ends; " + worktreeReleaseColdPath

// worktreeReleaseNoticeFailure is the outcome of a completed release whose
// notice failed, with its warning. An older daemon has no worktree.released
// route and answers its unknown-route refusal; the release proceeds, as
// v0.51.0's own did, and the warning claims only what the pre-release check
// (checkWorktreeReleaseNotice) learned of the bound agents, naming any live
// one it leaves running. Any other written refusal is a daemon that did not apply the
// notice. Every other error (no answer, a timeout, a lost connection, an
// unreadable answer) leaves it unconfirmed: the daemon applies a notice
// before it answers, so the answer may be lost after it applied it. Either
// way the boundary is on disk and the release stands; a release-aware daemon
// reads it at every start or wake, but a process already running may have
// taken no notice.
func worktreeReleaseNoticeFailure(err error, cancelTurns bool, bindings releaseBindings) worktreeReleaseNotice {
	var line string
	outcome := releaseNoticeUnconfirmed
	switch {
	case !definiteDaemonRefusal(err):
		line = fmt.Sprintf("the daemon's answer to the notice of this release was not read (%v), so whether it ended the bindings of running agents bound here before it is unconfirmed: such an agent may still take input in this worktree until its process ends; %s", err, worktreeReleaseColdPath)
		if cancelTurns {
			line += "; whether their running turns were cancelled is unconfirmed"
		}
		return worktreeReleaseNotice{Outcome: outcome, Lines: []string{line}}
	case unknownAgentRoute(err):
		outcome = releaseNoticeOldDaemon
		switch bindings.kind {
		case releaseBindingsNoneLive:
			line = "the running ws daemon predates release notices; no live agent was bound here, so none keeps running in this worktree. " + worktreeReleaseDaemonSwap + " so a forced release can end the bindings of live agents"
		case releaseBindingsLive:
			line = fmt.Sprintf("the running ws daemon predates release notices, so it did not end the bindings of the live agents bound here before this release (%s): they keep running and can still take input in this worktree until their processes end. %s", strings.Join(bindings.live, ", "), worktreeReleaseDaemonSwap)
		default:
			line = "the running ws daemon predates release notices, and whether a live agent is bound here is unknown (the binding check could not read the daemon's occupancy): such an agent can still take input in this worktree until its process ends. " + worktreeReleaseDaemonSwap
		}
	default:
		outcome = releaseNoticeRefused
		line = fmt.Sprintf("the daemon refused the notice of this release (%v), so it did not end the bindings of running agents bound here before it: such an agent can still take input in this worktree until its process ends; %s", err, worktreeReleaseColdPath)
	}
	if cancelTurns {
		line += "; their running turns were not cancelled"
	}
	return worktreeReleaseNotice{Outcome: outcome, Lines: []string{line}}
}

// releaseNoticeOutcomeText states a release notice's outcome for a partial
// release's error: applied only on the daemon's answer, not applied only on
// its written refusal, unconfirmed when its answer was lost, and not sent
// when no daemon was told. The cold-path refusal of a later start or wake is
// claimed only of a release-aware daemon.
func releaseNoticeOutcomeText(outcome releaseNoticeOutcome) string {
	const stillRuns = "an agent bound here before it whose process still runs can take input in this worktree until that process ends"
	switch outcome {
	case releaseNoticeApplied:
		return "the running daemon applied the release notice, so agents bound here before it take no further input in this worktree"
	case releaseNoticeRefused:
		return "the running daemon refused the release notice (see the warnings), so " + stillRuns + "; " + worktreeReleaseColdPath
	case releaseNoticeOldDaemon:
		return "the running daemon predates release notices and did not apply the release notice (see the warnings), so " + stillRuns + ", and that daemon does not read the boundary at a later start or wake here either: only a release-aware daemon build refuses those"
	case releaseNoticeUnconfirmed:
		return "whether the running daemon applied the release notice is unconfirmed (its answer was not read; see the warnings), so an agent bound here before it whose process still runs may still take input in this worktree until that process ends; " + worktreeReleaseColdPath
	default:
		return "no daemon was told of the release, so " + stillRuns + "; " + worktreeReleaseColdPath
	}
}

// checkWorktreeLiveExecJobs refuses a non-forced worktree.release while any
// running hosted exec job's recorded cwd is target or lies under it, naming
// each job. Hygiene would otherwise reset and clean the tree under a running
// process and the next acquire would reuse it. Paths compare the way
// ActiveChildrenInWorktree compares a conversation's. It reads the daemon's
// in-memory jobs, so a connection without hosted exec (none of its jobs can
// live here) passes. It is not an admission fence: a job launched after this
// check, before hygiene ends, is not seen.
func (s *Server) checkWorktreeLiveExecJobs(target string) error {
	jobs := s.execJobs()
	if jobs == nil {
		return nil
	}
	want := wsagent.CanonicalWorktreePath(target)
	if want == "" {
		return nil
	}
	var parts []string
	for _, row := range jobs.RunningRows() {
		if wsagent.WorktreePathContains(want, wsagent.CanonicalWorktreePath(row.Cwd)) {
			parts = append(parts, fmt.Sprintf("%s (%s, cwd %s)", row.ID, row.Tool, row.Cwd))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return fmt.Errorf("worktree.release refuses %s: running exec job(s) have their cwd in this worktree (%s). Nothing was changed. exec.list and exec.stop must be used in each owning conversation; have each owning conversation stop its jobs (for a child-owned job, ask the child), or let them finish, then release again; force: true does not override a running exec job", target, strings.Join(parts, ", "))
}

// releaseWorktreeAs is releaseWorktree on behalf of caller (nil: no lease
// check). Without force it refuses, changing nothing, a worktree leased to
// anyone but the caller (leaseHeldBy: its session key is the lease's
// parent_key or worker_key or an ancestor of the parent_key, or a root lead
// named the lease's worker_key), and a
// dirty worktree with no lease, whose holder is unknown. A pool worktree is
// reused once released, so a release from stale state would otherwise wipe
// the next holder's work. A per-worktree release lock reserves the target
// through hooks and cleanup; the pool lock covers only its initial holder
// check against an acquire already in progress. Other worktrees stay usable.
func releaseWorktreeAs(ctx context.Context, runner wsgit.Runner, env []string, wtPath, poolConfigValue string, lookup worktreeProfileLookup, caller *worktreeReleaseCaller) (worktreeReleaseResult, error) {
	var res worktreeReleaseResult
	target, entry, unlockTarget, err := reserveWorktreeRelease(ctx, runner, wtPath, poolConfigValue, caller)
	if err != nil {
		return res, err
	}
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			unlockTarget()
		}
	}
	defer unlock()
	adminDir, err := resolveWorktreeProvisionAdmin(ctx, runner, target)
	if err != nil {
		return res, fmt.Errorf("worktree.release: resolve provisioning state: %w", err)
	}
	if _, err := reclaimStaleWorktreeProvisioning(adminDir); err != nil {
		return res, fmt.Errorf("worktree.release: recover stale provisioning: %w", err)
	}
	var branch string
	if !entry.Detached {
		branch = strings.TrimPrefix(entry.Branch, "refs/heads/")
	}
	res.Path = target

	marker, err := readWorktreeMarker(ctx, runner, target)
	if err != nil {
		return res, fmt.Errorf("worktree.release: %w", err)
	}
	var preserve []string
	switch {
	case marker == nil:
		res.Profile = worktreeLegacyLabel
	default:
		res.Profile = marker.Profile
		profile, found, err := lookup(marker.Profile)
		if err != nil {
			return res, fmt.Errorf("worktree.release: resolve profile %q of %s: %w", marker.Profile, target, err)
		}
		if found {
			preserve = profile.Definition.Preserve
			if h := profile.Definition.Hooks; h != nil {
				runs, failure := runWorktreeHooks(ctx, worktreeHookPreRelease, h.PreRelease, profile.Scope, worktreeHookEnv{WorktreeDir: target, TargetBranch: branch, Environ: env})
				res.Hooks = runs
				if failure != nil {
					return res, fmt.Errorf("worktree.release: profile %q: %w. %s is unchanged and still leased; fix the hook or the profile (config.tune), then release again", marker.Profile, failure, target)
				}
			}
		} else {
			res.Warnings = append(res.Warnings, fmt.Sprintf("profile %q no longer resolves; released with plain hygiene (nothing preserved)", marker.Profile))
		}
	}
	if err := releaseHygiene(ctx, runner, target, preserve); err != nil {
		return res, err
	}
	res.Detached = true
	if marker != nil {
		// What hygiene kept is exactly the preserved artifacts; record their
		// size for the stale-pool nudge, which never walks the tree itself.
		var size int64
		if len(preserve) > 0 {
			if size, err = preservedIgnoredBytes(ctx, runner, target); err != nil {
				res.Warnings = append(res.Warnings, "could not measure preserved artifacts: "+err.Error())
			}
		}
		marker.PreservedBytes = size
		marker.PreservedMeasuredAt = time.Now().UTC().Format(time.RFC3339)
		if err := writeWorktreeMarker(ctx, runner, target, *marker); err != nil {
			res.Warnings = append(res.Warnings, "could not record the preserved size in the profile marker: "+err.Error())
		}
	}
	// Record the boundary first, while the per-worktree lock still holds off
	// spawns and acquisition claims, so every child bound before it predates
	// the marker. A release that cannot record it fails here with its lease
	// kept: no release completes without its boundary, since a missing
	// marker reads as no release at all and earlier bindings would keep
	// counting (and taking input) unnoticed.
	releasedAt := time.Now()
	if err := recordWorktreeRelease(target, releasedAt); err != nil {
		return res, fmt.Errorf("worktree.release: %q is cleaned and detached, but its release boundary could not be recorded (%v), so it stays leased and agents bound here before keep counting as bound. Nothing else was changed; fix the cause and release again", target, err)
	}
	// Publish the notice before the lock is let go, so the daemon learns of
	// the boundary before any spawn or claim can pass and conversations bound
	// before it take no further input from here on.
	var notice worktreeReleaseNotice
	if caller != nil && caller.Released != nil {
		notice = caller.Released(ctx, target, releasedAt, caller.Force, caller.bindings)
		res.Warnings = append(res.Warnings, notice.Lines...)
	}
	// Drop the lease only once the worktree is actually back in the pool, so a
	// failed reset/clean/detach leaves the holder still identifiable.
	if err := removeReleasedWorktreeLease(ctx, runner, target); err != nil {
		// Everything but the lease is done, and the release boundary
		// stands: say so rather than report the release as not made. Whether
		// running agents bound before it were stopped taking input is the
		// notice's outcome, not the boundary's.
		msg := fmt.Sprintf("worktree.release: %q is partly released: it is cleaned and detached, and its release boundary is recorded; %s. But its worktree lease could not be removed (%v). It stays leased, so acquisition does not hand it out; release it again to remove the lease", target, releaseNoticeOutcomeText(notice.Outcome), err)
		if len(res.Warnings) > 0 {
			msg += ". Warnings so far: " + strings.Join(res.Warnings, "; ")
		}
		return res, errors.New(msg)
	}
	unlock()
	return res, nil
}

func (s *Server) inspectWorktreeAcquireOccupancy(ctx context.Context, target string) ([]string, error) {
	occ, err := s.worktreeOccupancy(ctx, target)
	if err != nil {
		return nil, err
	}
	var occupants []string
	for _, child := range occupyingChildren(occ.Children) {
		occupants = append(occupants, child.Address)
	}
	return occupants, nil
}

// worktreeIdleCloser is an optional daemon capability, separate from occupancy.
type worktreeIdleCloser interface {
	CloseIdleWorktreeChildren(ctx context.Context, worktree, callerKey string) error
}

func (s *Server) closeOwnedIdleWorktreeChildren(ctx context.Context, target, key string) error {
	if closer, ok := s.worktreeChildren.(worktreeIdleCloser); ok {
		return closer.CloseIdleWorktreeChildren(ctx, target, key)
	}
	if s.workerForwards() {
		occ, err := s.worktreeOccupancy(ctx, target)
		if err != nil {
			return fmt.Errorf("could not check bound child agents: %w", err)
		}
		children := currentBindings(occ.Children)
		if len(children) == 0 {
			return nil
		}
		var answer struct {
			ClosedIdle bool `json:"closed_idle"`
		}
		if err := s.workerCall(ctx, "worktree.children", map[string]any{"worktree": target, "close_owned_idle": true}, workerForwardTimeout, &answer); err != nil {
			return err
		}
		if !answer.ClosedIdle {
			return fmt.Errorf("worktree.release refuses: bound children %v; daemon did not acknowledge safe idle closure; update the daemon. Nothing was changed", children)
		}
		return nil
	}
	return s.checkWorktreeBoundChildren(ctx, target)
}
