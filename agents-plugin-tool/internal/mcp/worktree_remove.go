package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// worktreeRemoveResult is the return shape of worktree.remove.
type worktreeRemoveResult struct {
	Path    string `json:"path"`
	Removed bool   `json:"removed"`
	Profile string `json:"profile"`
	// Branch is the branch the worktree had checked out; remove keeps it.
	Branch string            `json:"branch,omitempty"`
	Hooks  []worktreeHookRun `json:"hooks,omitempty"`
	Notes  []string          `json:"notes,omitempty"`
}

func (r worktreeRemoveResult) text() string {
	text := fmt.Sprintf("removed: %s\nprofile: %s\n", r.Path, r.Profile)
	if r.Branch != "" {
		text += "branch kept: " + r.Branch + "\n"
	}
	for _, h := range r.Hooks {
		text += h.text()
	}
	for _, n := range r.Notes {
		text += "note: " + n + "\n"
	}
	return text
}

// removeWorktree deletes a pooled worktree: every refusal is checked first,
// then the marker's profile's pre_remove hooks run, then the checkout is moved
// into its pool root's trash and the worktree unregistered together with its
// admin directory (lease and marker included); both are deleted in the
// background (retireRegisteredWorktree). The checked-out branch is kept, so
// the refusals guard unmerged work: a dirty tree, a branch holding commits no
// other branch reaches, a detached HEAD holding commits no ref reaches, and a
// lease whose activity is newer than staleAfter (a live worker's tree). It
// also refuses what release refuses: the primary worktree and any path
// outside the owned pool.
func removeWorktree(ctx context.Context, runner wsgit.Runner, env []string, wtPath, poolConfigValue string, staleAfter time.Duration, now time.Time, lookup worktreeProfileLookup) (worktreeRemoveResult, error) {
	return removeWorktreeFenced(ctx, runner, env, wtPath, poolConfigValue, staleAfter, now, lookup, nil, nil, "")
}

// removeWorktreeFenced checks and runs hooks off global locks, then retires
// under tx -> pool -> release flock -> exec fence. No global lock is acquired
// while the first step's per-worktree reservation is held.
func removeWorktreeFenced(ctx context.Context, runner wsgit.Runner, env []string, wtPath, poolConfigValue string, staleAfter time.Duration, now time.Time, lookup worktreeProfileLookup, fenceExec func(string) (func(), error), occupancy func(context.Context, string) (worktreeOccupancy, error), callerRoot string) (res worktreeRemoveResult, err error) {
	target, err := filepath.Abs(strings.TrimSpace(wtPath))
	if err != nil || strings.TrimSpace(wtPath) == "" {
		return res, fmt.Errorf("worktree.remove requires a path")
	}
	target = canonicalPath(target)
	// This filesystem-only admission must precede ownedPoolWorktree, whose
	// Git discovery can be very slow on a freshly registered --lock checkout.
	adminDir := wsgit.WorktreeAdminDirNoSpawn(target)
	if adminDir != "" {
		// The no-spawn resolver deliberately retains dangling gitfile targets.
		// Only an existing admin directory can take a release reservation;
		// orphan admission below still refuses any remaining .git entry.
		if _, statErr := os.Stat(adminDir); os.IsNotExist(statErr) {
			adminDir = ""
		}
	}
	if adminDir == "" {
		target, _, _, err = ownedPoolWorktree(ctx, runner, wtPath, poolConfigValue, "worktree.remove")
		if err != nil {
			orphan, ok, orphanErr := resolveOrphanPoolDir(ctx, runner, callerRoot, wtPath, poolConfigValue)
			if orphanErr != nil {
				return res, orphanErr
			}
			if !ok {
				return res, err
			}
			unfence, fenceErr := removeOccupancyCheck(ctx, orphan.target, fenceExec, occupancy)
			if fenceErr != nil {
				return res, fenceErr
			}
			defer unfence()
			return removeOrphanPoolDir(ctx, runner, callerRoot, orphan)
		}
		adminDir, err = worktreeAdminDir(ctx, runner, target)
		if err != nil {
			return res, err
		}
	}
	res.Path = target
	first, err := reserveWorktreeRemoval(ctx, runner, target, adminDir, fenceExec, occupancy, true)
	if err != nil {
		return res, err
	}
	// Every path, including hook failure, releases fence before flock.
	defer first.release()
	target, entry, mainRoot, err := ownedPoolWorktree(ctx, runner, target, poolConfigValue, "worktree.remove")
	if err != nil {
		return res, err
	}
	// Only an owned linked checkout may have stale provisioning data cleared.
	// The native lock admission above remains ahead of every Git subprocess.
	if first.staleProvisioning {
		if _, err = reclaimStaleWorktreeProvisioning(adminDir); err != nil {
			return res, fmt.Errorf("worktree.remove: recover stale provisioning of %s: %w", target, err)
		}
	}
	if !entry.Detached {
		res.Branch = strings.TrimPrefix(entry.Branch, "refs/heads/")
	}
	if err = checkWorktreeRemovalFacts(ctx, runner, target, res.Branch, staleAfter, now); err != nil {
		return res, err
	}
	poolRoot := containingPoolRoot(ownedPoolRoots(poolConfigValue, mainRoot), target)
	if poolRoot == "" || pathsEqual(poolRoot, target) {
		return res, fmt.Errorf("worktree.remove refuses %s: it is a worktree pool root itself, so it has no pool trash to move into. Nothing was changed", target)
	}
	verifiedAdmin, commonDir, err := worktreeAdminLayout(ctx, runner, target, mainRoot)
	if err != nil {
		return res, fmt.Errorf("worktree.remove refuses %s: %v. Nothing was changed", target, err)
	}
	if !pathsEqual(canonicalPath(adminDir), verifiedAdmin) {
		return res, fmt.Errorf("worktree.remove: %s changed its Git admin directory; nothing was removed, remove again", target)
	}
	adminDir = verifiedAdmin
	marker, err := readWorktreeMarker(ctx, runner, target)
	if err != nil {
		return res, fmt.Errorf("worktree.remove: %w", err)
	}
	if marker == nil {
		res.Profile = worktreeLegacyLabel
	} else {
		res.Profile = marker.Profile
		profile, found, lookupErr := lookup(marker.Profile)
		if lookupErr != nil {
			return res, fmt.Errorf("worktree.remove: resolve profile %q of %s: %w", marker.Profile, target, lookupErr)
		}
		switch {
		case !found:
			res.Notes = append(res.Notes, fmt.Sprintf("profile %q no longer resolves; its pre_remove hooks were skipped", marker.Profile))
		case profile.Definition.Hooks != nil:
			runs, failure := runWorktreeHooks(ctx, worktreeHookPreRemove, profile.Definition.Hooks.PreRemove, profile.Scope, worktreeHookEnv{WorktreeDir: target, TargetBranch: res.Branch, Environ: env})
			res.Hooks = runs
			if failure != nil {
				return res, fmt.Errorf("worktree.remove: profile %q: %w. %s was not removed; fix the hook or the profile (config.tune), then remove again", marker.Profile, failure, target)
			}
		}
		if marker.Quarantine != nil {
			res.Notes = append(res.Notes, fmt.Sprintf("cleared its quarantine (%s hook failed at %s)", marker.Quarantine.Point, marker.Quarantine.At))
		}
	}
	if err = first.release(); err != nil {
		return res, fmt.Errorf("worktree.remove: close inspection reservation: %w; pre_remove hooks may have run, but %s was not removed", err, target)
	}
	// Any refusal after hooks has an explicit side-effect boundary.
	defer func() {
		if err != nil && len(res.Hooks) > 0 {
			err = fmt.Errorf("%w; pre_remove hooks ran, but %s was not removed", err, target)
		}
	}()
	unlockTx, err := wsgit.LockGitTransactionWithMeta(ctx, runner, mainRoot, wsgit.LockHolderMeta{Operation: "worktree.remove", Worktree: target, Branch: res.Branch})
	if err != nil {
		return res, err
	}
	defer unlockTx()
	unlockPool, err := lockWorktreePoolWithMeta(ctx, runner, mainRoot, "worktree.remove", wsgit.LockHolderMeta{Operation: "worktree.remove", Worktree: target, Branch: res.Branch})
	if err != nil {
		return res, err
	}
	defer unlockPool()
	// Do not recover a new provisioning reservation during retirement.
	second, err := reserveWorktreeRemoval(ctx, runner, target, adminDir, fenceExec, occupancy, false)
	if err != nil {
		return res, err
	}
	defer second.release()
	rechecked, current, currentRoot, err := ownedPoolWorktree(ctx, runner, target, poolConfigValue, "worktree.remove")
	if err != nil {
		return res, err
	}
	currentBranch := ""
	if !current.Detached {
		currentBranch = strings.TrimPrefix(current.Branch, "refs/heads/")
	}
	currentAdmin, currentCommon, err := worktreeAdminLayout(ctx, runner, target, currentRoot)
	if err != nil {
		return res, err
	}
	if !pathsEqual(target, rechecked) || !pathsEqual(adminDir, currentAdmin) || !pathsEqual(commonDir, currentCommon) || res.Branch != currentBranch {
		return res, fmt.Errorf("worktree.remove: %s changed registration or branch during removal; remove again", target)
	}
	if err = checkWorktreeRemovalFacts(ctx, runner, target, currentBranch, staleAfter, now); err != nil {
		return res, err
	}
	// Keep tx + pool + exec fence through unregister; close the Windows flock
	// handle at the last possible point, after the checkout has moved aside.
	aside, err := retireRegisteredWorktree(target, poolRoot, adminDir, commonDir, second.closeFlock)
	if err != nil {
		return res, err
	}
	res.Removed = true
	res.Notes = append(res.Notes, "its files are deleted in the background from "+aside)
	return res, nil
}

func checkWorktreeRemovalFacts(ctx context.Context, runner wsgit.Runner, target, branch string, staleAfter time.Duration, now time.Time) error {
	dirty, err := wsgit.PorcelainPaths(ctx, runner, target)
	if err != nil {
		return fmt.Errorf("worktree.remove: read the status of %s: %w", target, err)
	}
	if len(dirty) > 0 {
		if len(dirty) > 5 {
			dirty = append(dirty[:5], "...")
		}
		return fmt.Errorf("worktree.remove refuses %s: it has uncommitted changes or untracked files (%s); commit or discard them first", target, strings.Join(dirty, ", "))
	}

	if branch != "" {
		n, err := wsgit.CountUnreachedCommits(ctx, runner, target, "refs/heads/"+branch, "--exclude="+branch, "--branches", "--remotes")
		if err != nil {
			return fmt.Errorf("worktree.remove: %w", err)
		}
		if n > 0 {
			return fmt.Errorf("worktree.remove refuses %s: its branch %q holds %d commit(s) no other branch reaches; merge them first (remove keeps the branch, but the unmerged work loses its checkout)", target, branch, n)
		}
	} else {
		n, err := wsgit.CountUnreachedCommits(ctx, runner, target, "HEAD", "--branches", "--tags", "--remotes")
		if err != nil {
			return fmt.Errorf("worktree.remove: %w", err)
		}
		if n > 0 {
			return fmt.Errorf("worktree.remove refuses %s: its detached HEAD holds %d commit(s) no ref reaches; put them on a branch or discard them first", target, n)
		}
	}

	lease, err := readWorktreeLease(ctx, runner, target)
	if err != nil {
		return fmt.Errorf("worktree.remove: %w", err)
	}
	if lease != nil {
		activity, err := worktreeActivity(ctx, runner, target, lease)
		if err != nil {
			return fmt.Errorf("worktree.remove refuses %s: cannot tell how recently its leaseholder was active: %w", target, err)
		}
		if now.Sub(activity) < staleAfter {
			return fmt.Errorf("worktree.remove refuses %s: it is leased to worker %s, last active %s, within the worktree.nudge_stale_days threshold; release it with worktree.release once its holder is done", target, lease.WorkerKey, formatFactTime(activity))
		}
	}

	return nil
}

// removeOccupancyCheck takes worktree.remove's exec fence on target and
// refuses while agents occupy it or the daemon cannot answer; the returned
// unfence is never nil.
func removeOccupancyCheck(ctx context.Context, target string, fenceExec func(string) (func(), error), occupancy func(context.Context, string) (worktreeOccupancy, error)) (func(), error) {
	unfence := func() {}
	if fenceExec != nil {
		u, err := fenceExec(target)
		if err != nil {
			return unfence, fmt.Errorf("worktree.remove refuses %s: %w", target, err)
		}
		unfence = u
	}
	if occupancy == nil {
		return unfence, nil
	}
	occ, err := occupancy(ctx, target)
	if err != nil {
		unfence()
		return func() {}, fmt.Errorf("worktree.remove refuses %s: could not check bound agents with the daemon (%v). Nothing was changed. Retry once the daemon answers", target, err)
	}
	if occupants := occupyingChildren(occ.Children); len(occupants) > 0 {
		parts := make([]string, 0, len(occupants))
		for _, c := range occupants {
			part := c.Address + " " + c.State
			if c.Holder != "" {
				part += " holder=" + c.Holder
			}
			if c.PID != 0 {
				part += " pid=" + strconv.Itoa(c.PID)
			}
			if c.Cwd != "" {
				part += " cwd=" + c.Cwd
			}
			parts = append(parts, strings.TrimSpace(part))
		}
		unfence()
		return func() {}, fmt.Errorf("worktree.remove refuses %s: agent(s) still occupy this worktree (%s). Nothing was changed. Close or release the agents (worktree.release with force: true stops a released worktree's agents), then remove again", target, strings.Join(parts, "; "))
	}
	return unfence, nil
}

// worktreeActivity is a worktree's last activity: the later of its lease's
// acquired_at (when leased) and its HEAD commit time.
func worktreeActivity(ctx context.Context, runner wsgit.Runner, wtPath string, lease *worktreeLease) (time.Time, error) {
	secs, err := wtRun(ctx, runner, wtPath, "log", "-1", "--format=%ct", "HEAD")
	if err != nil {
		return time.Time{}, err
	}
	n, err := strconv.ParseInt(secs, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse HEAD commit time %q: %v", secs, err)
	}
	activity := time.Unix(n, 0)
	if lease != nil {
		acquired, err := time.Parse(time.RFC3339, lease.AcquiredAt)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse lease acquired_at %q: %v", lease.AcquiredAt, err)
		}
		if acquired.After(activity) {
			activity = acquired
		}
	}
	return activity, nil
}
