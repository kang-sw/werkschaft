package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// worktreeListResult is the return shape of worktree.list: facts about every
// pooled worktree ws owns, with no stale/alive verdict. Judging whether a
// holder is finished is left to the reader.
type worktreeListResult struct {
	Pools     []string            `json:"pools"`
	Worktrees []worktreeListEntry `json:"worktrees"`
}

type worktreeListEntry struct {
	Path string `json:"path"`
	// Branch is the checked-out branch's short name; null when HEAD is detached.
	Branch *string `json:"branch"`
	// Profile is the worktree profile its marker names, "legacy" for an
	// unmarked worktree created before profiles existed, or empty when the
	// marker could not be read (the entry then carries a warning).
	Profile string `json:"profile"`
	// Quarantine is set when a post_provision or post_acquire hook failed in
	// this worktree: it is never reused, and worktree.remove clears it.
	Quarantine *worktreeQuarantine `json:"quarantine,omitempty"`
	// Dirty counts untracked files as dirty; null when git status could not be
	// read (the entry then carries a warning and no release nudge).
	Dirty *bool `json:"dirty"`
	// HeadCommitTime is HEAD's committer time (RFC 3339 UTC).
	HeadCommitTime string `json:"head_commit_time,omitempty"`
	// NewestDirtyMtime is the newest mtime over the paths `git status
	// --porcelain` reports; absent on a clean tree, where HeadCommitTime is the
	// activity signal.
	NewestDirtyMtime string `json:"newest_dirty_mtime,omitempty"`
	// WorktreeLease is null when the worktree has no lease record (acquired
	// before worktree leases existed, or released).
	WorktreeLease *worktreeListLease `json:"worktree_lease"`
	// Release is the release nudge and its discard warning, present only on a
	// clean entry.
	Release  string   `json:"release,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
	// RuntimeSnapshot is an observation, never authority to release/remove.
	RuntimeSnapshot *worktreeRuntimeSnapshot `json:"runtime_snapshot,omitempty"`
}

type worktreeListLease struct {
	WorkerKey string `json:"worker_key"`
	// WorkerKeyRecordMtime is null when the key's record is missing (pruned by
	// key retention, or unreadable).
	WorkerKeyRecordMtime *string `json:"worker_key_record_mtime"`
	ParentKey            string  `json:"parent_key"`
	ParentKeyRecordMtime *string `json:"parent_key_record_mtime"`
	AcquiredAt           string  `json:"acquired_at"`
}

// keyRecordMtimeFunc reports a session key record's mtime without refreshing
// it, and false when the record is missing.
type keyRecordMtimeFunc func(key string) (time.Time, bool)

func worktreeReleaseNudge(path string) string {
	return fmt.Sprintf("releasable via worktree.release(path: %q) once its holder is done with it; warning: release discards uncommitted changes and untracked or ignored files its profile does not preserve (git reset --hard + git clean -ffdx)", path)
}

func (r worktreeListResult) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "pools: %s\n", strings.Join(r.Pools, ", "))
	if len(r.Worktrees) == 0 {
		b.WriteString("worktrees: none\n")
		return b.String()
	}
	keyFact := func(key string, mtime *string) string {
		if mtime == nil {
			return key + " (record missing)"
		}
		return key + " (record mtime " + *mtime + ")"
	}
	for _, e := range r.Worktrees {
		fmt.Fprintf(&b, "\nworktree: %s\n", e.Path)
		if e.Branch != nil {
			fmt.Fprintf(&b, "  branch: %s\n", *e.Branch)
		} else {
			b.WriteString("  branch: (detached)\n")
		}
		if e.Profile != "" {
			fmt.Fprintf(&b, "  profile: %s\n", e.Profile)
		}
		if q := e.Quarantine; q != nil {
			fmt.Fprintf(&b, "  quarantined: %s hook %q (%s scope) exited %d at %s; never reused, cleared by worktree.remove\n", q.Point, strings.Join(q.Argv, " "), q.Scope, q.ExitCode, q.At)
		}
		switch {
		case e.Dirty == nil:
			b.WriteString("  state: unknown\n")
		case *e.Dirty:
			b.WriteString("  state: dirty\n")
		default:
			b.WriteString("  state: clean\n")
		}
		if e.HeadCommitTime != "" {
			fmt.Fprintf(&b, "  head_commit_time: %s\n", e.HeadCommitTime)
		}
		if e.NewestDirtyMtime != "" {
			fmt.Fprintf(&b, "  newest_dirty_mtime: %s\n", e.NewestDirtyMtime)
		}
		if l := e.WorktreeLease; l != nil {
			fmt.Fprintf(&b, "  worktree_lease: worker_key %s; parent_key %s; acquired_at %s\n",
				keyFact(l.WorkerKey, l.WorkerKeyRecordMtime), keyFact(l.ParentKey, l.ParentKeyRecordMtime), l.AcquiredAt)
		} else {
			b.WriteString("  worktree_lease: no lease record\n")
		}
		if snap := e.RuntimeSnapshot; snap != nil {
			fmt.Fprintf(&b, "  runtime_snapshot (point-in-time, %s): ", snap.ObservedAt)
			if snap.Occupants == nil {
				b.WriteString("occupancy unknown")
			} else {
				fmt.Fprintf(&b, "%d occupant(s)", len(snap.Occupants))
			}
			if snap.ActiveJobs == nil {
				b.WriteString("; active exec jobs unknown")
			} else {
				fmt.Fprintf(&b, "; active exec jobs %d", *snap.ActiveJobs)
			}
			fmt.Fprintf(&b, "; provisioning reserved %t\n", snap.ProvisioningReserved)
			for _, warning := range snap.Warnings {
				fmt.Fprintf(&b, "    warning: %s\n", warning)
			}
		}
		if e.Release != "" {
			fmt.Fprintf(&b, "  release: %s\n", e.Release)
		}
		for _, w := range e.Warnings {
			fmt.Fprintf(&b, "  warning: %s\n", w)
		}
	}
	return b.String()
}

const worktreeListConcurrency = 12

// listPoolWorktrees enumerates the worktrees release treats as owned (see
// ownedPoolRoots), skipping the primary worktree and prunable records whose
// directory is gone, and reports facts per entry ordered by path. It is
// read-only: key record mtimes come from keyMtime, which must not touch them.
// runner and keyMtime must support concurrent reads.
func listPoolWorktrees(ctx context.Context, runner wsgit.Runner, root, poolConfigValue string, keyMtime keyRecordMtimeFunc, runtime ...worktreeListRuntime) (worktreeListResult, error) {
	res := worktreeListResult{Worktrees: []worktreeListEntry{}}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	entries, err := listWorktrees(ctx, runner, root)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return res, ctxErr
	}
	if err != nil {
		return res, err
	}
	if len(entries) == 0 {
		return res, fmt.Errorf("could not resolve the primary worktree for %q", root)
	}
	mainRoot := entries[0].Path
	res.Pools = ownedPoolRoots(poolConfigValue, mainRoot)
	var eligible []worktreeEntry
	for i, e := range entries {
		if i == 0 || e.Path == mainRoot || e.Prunable || !underAnyPool(res.Pools, e.Path) || inPoolTrash(res.Pools, e.Path) {
			continue
		}
		eligible = append(eligible, e)
	}
	results := make([]worktreeListEntry, len(eligible))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(worktreeListConcurrency, len(eligible)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				results[idx] = describePoolWorktree(ctx, runner, eligible[idx], keyMtime, runtime...)
			}
		}()
	}
schedule:
	for idx := range eligible {
		if ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
			break schedule
		case jobs <- idx:
		}
	}
	close(jobs)
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return res, err
	}
	res.Worktrees = results
	sort.Slice(res.Worktrees, func(i, j int) bool { return res.Worktrees[i].Path < res.Worktrees[j].Path })
	return res, nil
}

// Every per-worktree probe, including the admin-dir fallback, is read-only.
type worktreeListReadOnlyRunner struct{ wsgit.Runner }

func (r worktreeListReadOnlyRunner) RunGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if len(args) == 0 || args[0] != "--no-optional-locks" {
		args = append([]string{"--no-optional-locks"}, args...)
	}
	return r.Runner.RunGit(ctx, dir, args...)
}

func describePoolWorktree(ctx context.Context, runner wsgit.Runner, e worktreeEntry, keyMtime keyRecordMtimeFunc, runtime ...worktreeListRuntime) worktreeListEntry {
	runner = worktreeListReadOnlyRunner{runner}
	out := worktreeListEntry{Path: e.Path}
	if !e.Detached && e.Branch != "" {
		branch := strings.TrimPrefix(e.Branch, "refs/heads/")
		out.Branch = &branch
	}

	adminDir, adminErr := worktreeAdminDir(ctx, runner, e.Path)
	if len(runtime) > 0 {
		out.RuntimeSnapshot = describeWorktreeRuntime(ctx, e, adminDir, adminErr, runtime[0])
	}
	var marker *worktreeMarker
	err := adminErr
	if err == nil {
		marker, err = readWorktreeMarkerFromDir(e.Path, adminDir)
	}
	if err != nil {
		out.Warnings = append(out.Warnings, "cannot read worktree profile marker: "+err.Error())
	} else if marker == nil {
		out.Profile = worktreeLegacyLabel
	} else {
		out.Profile = marker.Profile
		out.Quarantine = marker.Quarantine
	}

	if ctx.Err() != nil {
		return out
	}
	if dirtyPaths, err := wsgit.PorcelainPaths(ctx, runner, e.Path); err != nil {
		out.Warnings = append(out.Warnings, "cannot read git status: "+err.Error())
	} else {
		dirty := len(dirtyPaths) > 0
		out.Dirty = &dirty
		if newest, ok := newestMtime(e.Path, dirtyPaths); ok {
			out.NewestDirtyMtime = formatFactTime(newest)
		}
	}

	if ctx.Err() != nil {
		return out
	}
	if secs, err := wtRun(ctx, runner, e.Path, "log", "-1", "--format=%ct", "HEAD"); err != nil {
		out.Warnings = append(out.Warnings, "cannot read HEAD commit time: "+err.Error())
	} else if n, perr := strconv.ParseInt(secs, 10, 64); perr != nil {
		out.Warnings = append(out.Warnings, fmt.Sprintf("cannot parse HEAD commit time %q", secs))
	} else {
		out.HeadCommitTime = formatFactTime(time.Unix(n, 0))
	}

	if ctx.Err() != nil {
		return out
	}
	var lease *worktreeLease
	err = adminErr
	if err == nil {
		lease, err = readWorktreeLeaseFromDir(adminDir)
	}
	if err != nil {
		out.Warnings = append(out.Warnings, "cannot read worktree lease: "+err.Error())
	} else if lease != nil {
		mtime := func(key string) *string {
			if t, ok := keyMtime(key); ok {
				s := formatFactTime(t)
				return &s
			}
			return nil
		}
		out.WorktreeLease = &worktreeListLease{
			WorkerKey:            lease.WorkerKey,
			WorkerKeyRecordMtime: mtime(lease.WorkerKey),
			ParentKey:            lease.ParentKey,
			ParentKeyRecordMtime: mtime(lease.ParentKey),
			AcquiredAt:           lease.AcquiredAt,
		}
	}

	if out.Dirty != nil && !*out.Dirty && out.Quarantine == nil {
		out.Release = worktreeReleaseNudge(e.Path)
	}
	return out
}

// newestMtime returns the newest mtime over the given worktree-relative paths,
// skipping paths that no longer exist (deletions). A collapsed untracked
// directory contributes its own mtime.
func newestMtime(wtPath string, paths []string) (time.Time, bool) {
	var newest time.Time
	found := false
	for _, p := range paths {
		info, err := os.Lstat(filepath.Join(wtPath, filepath.FromSlash(strings.TrimSuffix(p, "/"))))
		if err != nil {
			continue
		}
		if !found || info.ModTime().After(newest) {
			newest = info.ModTime()
			found = true
		}
	}
	return newest, found
}

func formatFactTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
