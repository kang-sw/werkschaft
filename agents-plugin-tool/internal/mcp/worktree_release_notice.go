package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
)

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
	// Only after hygiene, boundary/notice and lease drop (they read repo/project config); a later read re-arms.
	wsconfig.ForgetRoot(target)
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
