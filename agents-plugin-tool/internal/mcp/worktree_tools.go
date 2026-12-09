package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wskey"
)

// worktreeAcquireResult is the return shape of worktree.acquire. WorkerKey is
// filled by acquireWorktree after provisioning, while the acquisition lock is
// still held. Minting is injected so the lifecycle code does not carry Server.
type worktreeAcquireResult struct {
	Path      string `json:"path"`
	WorkerKey string `json:"worker_key,omitempty"`
	Reused    bool   `json:"reused"`
	Pool      string `json:"pool"`
	Profile   string `json:"profile"`
	// Facts describe the checkout after the branch step and hygiene. Pointers
	// distinguish absent facts from a known false or zero.
	Head                string `json:"head,omitempty"`
	TargetBranchExisted *bool  `json:"target_branch_existed,omitempty"`
	AheadOfBase         *int   `json:"ahead_of_base,omitempty"`
	BehindBase          *int   `json:"behind_base,omitempty"`
	// Provisioned reports that this acquire put the worktree into the profile
	// (fresh, adopted, or re-adopted after a definition change): declared
	// sparse was applied.
	Provisioned bool `json:"provisioned"`
	// Hooks lists every profile hook this acquire ran, in order.
	Hooks []worktreeHookRun `json:"hooks,omitempty"`
	// Nudge lists pooled worktrees worth removing (stale branch holders,
	// detached ones with large preserved artifacts); the once-a-day check
	// fills it on at most one acquire per pool per day.
	Nudge    []string `json:"nudge,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

func (r worktreeAcquireResult) text() string {
	text := fmt.Sprintf("path: %s\nworker_key: %s\nreused: %t\npool: %s\nprofile: %s\nprovisioned: %t\n", r.Path, r.WorkerKey, r.Reused, r.Pool, r.Profile, r.Provisioned)
	if r.Head != "" {
		text += "head: " + r.Head + "\n"
	}
	if r.TargetBranchExisted != nil {
		text += fmt.Sprintf("target_branch_existed: %t\n", *r.TargetBranchExisted)
	}
	if r.AheadOfBase != nil {
		text += fmt.Sprintf("ahead_of_base: %d\n", *r.AheadOfBase)
	}
	if r.BehindBase != nil {
		text += fmt.Sprintf("behind_base: %d\n", *r.BehindBase)
	}
	for _, h := range r.Hooks {
		text += h.text()
	}
	for _, n := range r.Nudge {
		text += "nudge: " + n + "\n"
	}
	for _, w := range r.Warnings {
		text += "warning: " + w + "\n"
	}
	return text
}

// readCheckoutFacts is informational: a failed read omits the affected facts,
// never refuses an otherwise usable worktree. Resolve base in the caller's
// root so a relative revision such as HEAD does not name the target checkout.
func (r *worktreeAcquireResult) readCheckoutFacts(ctx context.Context, runner wsgit.Runner, root, wtPath, base, targetBranch string) {
	head, err := wtRun(ctx, runner, wtPath, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		r.Warnings = append(r.Warnings, "could not compute head or base divergence: "+err.Error())
		return
	}
	r.Head = head
	baseHead, err := wtRun(ctx, runner, root, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("could not compute ahead_of_base/behind_base: resolve base %q: %v", base, err))
		return
	}
	counts, err := wtRun(ctx, runner, wtPath, "rev-list", "--left-right", "--count", head+"..."+baseHead, "--")
	if err != nil {
		r.Warnings = append(r.Warnings, "could not compute ahead_of_base/behind_base: "+err.Error())
		return
	}
	fields := strings.Fields(counts)
	if len(fields) != 2 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("could not compute ahead_of_base/behind_base: invalid commit counts %q", counts))
		return
	}
	ahead, aheadErr := strconv.Atoi(fields[0])
	behind, behindErr := strconv.Atoi(fields[1])
	if aheadErr != nil || behindErr != nil || ahead < 0 || behind < 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("could not compute ahead_of_base/behind_base: invalid commit counts %q", counts))
		return
	}
	r.AheadOfBase, r.BehindBase = &ahead, &behind
	if r.TargetBranchExisted != nil && *r.TargetBranchExisted && behind > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("target branch %q is %d commits behind base %q; it was not reset", targetBranch, behind, base))
	}
}

// noSubmoduleRecurse prefixes a checkout-family git invocation (worktree add,
// sparse-checkout set, reset --hard, clean, switch, checkout --detach) with
// -c submodule.recurse=false. Under a user or repository submodule.recurse=true
// those verbs recurse into submodules a pool worktree has not initialized and
// fail with "not a git repository" (worktree add even leaves a broken submodule
// gitfile behind that also breaks the later submodule update). The explicit
// submodule update --init --recursive is what initializes submodules here.
func noSubmoduleRecurse(args ...string) []string {
	return append([]string{"-c", "submodule.recurse=false"}, args...)
}

// wtRun runs a git subcommand under root and returns trimmed combined output.
func wtRun(ctx context.Context, runner wsgit.Runner, root string, args ...string) (string, error) {
	out, err := runner.RunGit(ctx, root, args...)
	return strings.TrimSpace(string(out)), err
}

// deleteStaleTargetBranch deletes a stale canonical target without force,
// from wtPath already detached at the target's encoded merge root.
// `git branch -d` checks a configured upstream instead of HEAD, so a target
// whose upstream is behind its tip is refused even when the merge root holds
// every target commit. Only in that case, after re-verifying that the target
// is an ancestor of the detached merge root, the stale upstream setting is
// dropped and the same non-force delete retried against HEAD; a failed
// retry restores the upstream setting.
func deleteStaleTargetBranch(ctx context.Context, runner wsgit.Runner, wtPath, targetBranch string) error {
	_, err := wtRun(ctx, runner, wtPath, "branch", "-d", "--", targetBranch)
	if err == nil {
		return nil
	}
	ref := "refs/heads/" + targetBranch
	upstream, upErr := wtRun(ctx, runner, wtPath, "for-each-ref", "--format=%(upstream)", ref)
	if upErr != nil || upstream == "" {
		return err
	}
	if _, ancErr := wtRun(ctx, runner, wtPath, "merge-base", "--is-ancestor", ref, "HEAD"); ancErr != nil {
		return err
	}
	// --unset-upstream drops branch.<name>.remote and branch.<name>.merge;
	// keep them so a failed retry can put the upstream back.
	remoteKey, mergeKey := "branch."+targetBranch+".remote", "branch."+targetBranch+".merge"
	remote, remoteErr := wtRun(ctx, runner, wtPath, "config", "--get", remoteKey)
	merge, mergeErr := wtRun(ctx, runner, wtPath, "config", "--get", mergeKey)
	if _, unsetErr := wtRun(ctx, runner, wtPath, "branch", "--unset-upstream", targetBranch); unsetErr != nil {
		return err
	}
	if _, err = wtRun(ctx, runner, wtPath, "branch", "-d", "--", targetBranch); err != nil {
		if remoteErr == nil && remote != "" {
			_, _ = wtRun(ctx, runner, wtPath, "config", remoteKey, remote)
		}
		if mergeErr == nil && merge != "" {
			_, _ = wtRun(ctx, runner, wtPath, "config", mergeKey, merge)
		}
		return err
	}
	return nil
}

// worktreeEntry is one parsed record from `git worktree list --porcelain`.
type worktreeEntry struct {
	Path     string
	Head     string
	Branch   string
	Detached bool
	// Prunable is set when the porcelain record carries a `prunable` line: the
	// worktree's directory is gone but its record still holds the branch for
	// git's one-checkout-per-branch rule, so a merge into that branch is still
	// blocked until `git worktree prune` runs.
	Prunable bool
}

// listWorktrees parses `git worktree list --porcelain`. The first entry is
// always the primary (main) worktree.
func listWorktrees(ctx context.Context, runner wsgit.Runner, root string) ([]worktreeEntry, error) {
	out, err := wtRun(ctx, runner, root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var entries []worktreeEntry
	var cur *worktreeEntry
	flush := func() {
		if cur != nil {
			entries = append(entries, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			// git emits worktree paths with forward slashes even on Windows;
			// filepath.Clean canonicalizes to the OS separator so a reused
			// (git-sourced) path and a freshly created (filepath.Join-sourced)
			// path share one form and compare equal.
			cur = &worktreeEntry{Path: filepath.Clean(strings.TrimSpace(strings.TrimPrefix(line, "worktree ")))}
		case cur == nil:
			// ignore lines before the first worktree header
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
		case strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimSpace(strings.TrimPrefix(line, "branch "))
		case line == "detached":
			cur.Detached = true
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			cur.Prunable = true
		}
	}
	flush()
	return entries, nil
}

const (
	// defaultWorktreePoolTemplate is the builtin default for the worktree_pool
	// config item: a filesystem sibling of the repo (same volume, so `.git`
	// object sharing / hardlinks stay cheap) but outside the repo working
	// tree, so IDEs that auto-index everything under the workspace root do
	// not pick up the per-worker pooled worktrees. server.go's
	// builtinConfigDefaults and the worktree.acquire tool description both
	// read this constant so no default-definition site can state a different
	// value.
	defaultWorktreePoolTemplate = "$(GitRoot)/../.ws-worktrees/$(GitRootDirName)"

	// legacyInTreePoolTemplate is the pre-existing in-tree pool location.
	// resolvePoolRoot no longer defaults to it, but provisionWorktree falls
	// back to it when the out-of-tree default's parent is not
	// creatable/writable (mount root, read-only parent, container
	// /workspace), so a repo never becomes un-provisionable.
	legacyInTreePoolTemplate = "$(GitRoot)/.ws-worktrees"
)

// isDefaultPoolConfig reports whether configValue represents "use the builtin
// worktree_pool default" rather than an explicit override. An empty value
// means exactly that at the call site that reads raw project/global config
// files directly, but the layered wsconfig.Resolver used by worktree.acquire
// already substitutes the builtin default before provisionWorktree ever sees
// it (Resolver.Get falls back to the builtin map, never returns ""), so the
// literal defaultWorktreePoolTemplate string must be recognized too. Without
// this, the unwritable-parent fallback below is unreachable through the real
// dispatch path — a caller-visible bug distinct from resolvePoolRoot's own
// (still correct) empty-string handling.
func isDefaultPoolConfig(configValue string) bool {
	v := strings.TrimSpace(configValue)
	return v == "" || v == defaultWorktreePoolTemplate
}

// resolvePoolRoot resolves the configured worktree_pool value against gitRoot
// (the primary worktree root). It substitutes the $(GitRootDirName) and
// $(GitRoot) tokens, defaults an empty value to defaultWorktreePoolTemplate,
// and makes a relative result absolute under gitRoot.
func resolvePoolRoot(configValue, gitRoot string) string {
	v := strings.TrimSpace(configValue)
	if v == "" {
		v = defaultWorktreePoolTemplate
	}
	v = strings.ReplaceAll(v, "$(GitRootDirName)", filepath.Base(gitRoot))
	v = strings.ReplaceAll(v, "$(GitRoot)", gitRoot)
	if !filepath.IsAbs(v) {
		v = filepath.Join(gitRoot, v)
	}
	return filepath.Clean(v)
}

// ownedPoolRoots returns every pool root whose worktrees ws owns: the resolved
// worktree_pool root and, when the config is the builtin default, the legacy
// in-tree pool too, because acquire may have fallen back to it when the
// out-of-tree default's sibling parent was not writable at provision time — a
// fallback decision a later call cannot see. release, list, and git.merge's
// holder classification all share this one ownership rule, so no worktree is
// releasable but unlisted.
func ownedPoolRoots(poolConfigValue, mainRoot string) []string {
	roots := []string{resolvePoolRoot(poolConfigValue, mainRoot)}
	if isDefaultPoolConfig(poolConfigValue) {
		roots = append(roots, resolvePoolRoot(legacyInTreePoolTemplate, mainRoot))
	}
	return roots
}

// underAnyPool reports whether path is at or below one of the pool roots.
func underAnyPool(poolRoots []string, path string) bool {
	for _, root := range poolRoots {
		if root != "" && pathUnder(root, path) {
			return true
		}
	}
	return false
}

// pathUnder reports whether child is at or below parent, comparing cleaned
// paths at directory boundaries so /a/bc is not treated as under /a/b.
func pathUnder(parent, child string) bool {
	p := filepath.Clean(parent)
	c := filepath.Clean(child)
	if p == c {
		return true
	}
	return strings.HasPrefix(c, p+string(os.PathSeparator))
}

// registerPoolExclude adds the in-repo pool path to the repository's local
// .git/info/exclude (never a committed .gitignore) so the pool never shows up
// as untracked. It is a no-op when the pool is not under the repo and is
// idempotent. commonDir is the absolute path returned by `git rev-parse
// --git-common-dir` (the shared administrative dir for all worktrees).
func registerPoolExclude(commonDir, mainRoot, poolRoot string) error {
	rel, err := filepath.Rel(mainRoot, poolRoot)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil // pool is not inside the repo working tree
	}
	entry := "/" + filepath.ToSlash(rel) + "/"
	excludePath := filepath.Join(commonDir, "info", "exclude")
	if data, err := os.ReadFile(excludePath); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) == entry {
				return nil
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(excludePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	// A leading newline keeps the entry on its own line even if the existing
	// file lacked a trailing newline.
	if info, statErr := f.Stat(); statErr == nil && info.Size() > 0 {
		if _, err := f.WriteString("\n"); err != nil {
			return err
		}
	}
	_, err = f.WriteString(entry + "\n")
	return err
}

const worktreeAcquireLockTimeout = 2 * time.Second

// lockWorktreeAcquire serializes participating acquirers across servers and
// processes, including callers rooted in different linked worktrees or using
// different pool/profile settings. The file stays in place: unlinking a held
// lock would let another process lock a different inode at the same path.
func lockWorktreeAcquire(ctx context.Context, runner wsgit.Runner, root string) (func(), error) {
	return lockWorktreePool(ctx, runner, root, "worktree.acquire")
}

func lockWorktreePool(ctx context.Context, runner wsgit.Runner, root, tool string) (func(), error) {
	return lockWorktreePoolWithMeta(ctx, runner, root, tool, wsgit.LockHolderMeta{Operation: tool, Worktree: root})
}

func lockWorktreePoolWithMeta(ctx context.Context, runner wsgit.Runner, root, tool string, meta wsgit.LockHolderMeta) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, worktreeAcquireLockTimeout)
	defer cancel()
	var commonDir string
	var err error
	if !hasGitDirOverride(runner) {
		commonDir = wsgit.WorktreeCommonDirNoSpawn(strings.TrimSpace(root))
	}
	info, statErr := os.Stat(commonDir)
	if commonDir == "" || statErr != nil || !info.IsDir() {
		commonDir, err = wtRun(ctx, runner, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	}
	if err != nil {
		return nil, fmt.Errorf("%s: resolve common git directory: %w", tool, err)
	}
	commonDir, err = filepath.EvalSymlinks(commonDir)
	if err != nil {
		return nil, fmt.Errorf("%s: canonicalize common git directory: %w", tool, err)
	}
	lockPath := filepath.Join(commonDir, "ws-worktree-acquire.lock")
	fl := flock.New(lockPath)
	locked, err := fl.TryLockContext(ctx, 50*time.Millisecond)
	if errors.Is(err, context.DeadlineExceeded) || (err == nil && !locked) {
		holder := wsgit.FormatLockHolderMeta(lockPath)
		if holder != "" {
			holder = "; " + holder
		}
		return nil, fmt.Errorf("%s: contention waiting for pool acquisition lock %s (wait bounded by %s)%s: %w", tool, lockPath, worktreeAcquireLockTimeout, holder, context.DeadlineExceeded)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: acquire pool acquisition lock: %w", tool, err)
	}
	if err := ctx.Err(); err != nil {
		_ = fl.Unlock()
		return nil, err
	}
	if meta.Operation == "" {
		meta.Operation = tool
	}
	if meta.Worktree == "" {
		meta.Worktree = root
	}
	token := wsgit.WriteLockHolderMeta(lockPath, meta)
	var once sync.Once
	return func() { once.Do(func() { wsgit.ClearLockHolderMeta(lockPath, token); _ = fl.Unlock() }) }, nil
}

// acquireWorktree keeps the common-directory lock from before the eligibility
// snapshot through key/lease publication and all failure-path checkout mutations.
// mint binds a worker key to the canonical worktree root; injecting it keeps the
// Git lifecycle independent of Server and makes failed-mint cleanup testable.
func acquireWorktree(waitCtx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue, parentKey string, mint func(string) (string, error)) (worktreeAcquireResult, error) {
	return acquireWorktreeWith(waitCtx, runner, env, root, base, targetBranch, profile, poolConfigValue, parentKey, mint, nil, nil)
}

// worktreeBusyFunc reports whether a reuse candidate is still occupied by
// daemon-side bindings (Server.worktreeBusy); nil checks
// none. It runs under the acquisition lock and the candidate's per-worktree
// release lock.
type worktreeBusyFunc func(ctx context.Context, target string) bool

// worktreeExecFenceFunc reserves a worktree against exec jobs
// (Server.worktreeExecFence): it refuses while a job runs, or is being
// launched, with its root or working directory in target, and otherwise
// refuses new launches there until the returned unfence runs. nil fences
// nothing.
type worktreeExecFenceFunc func(target string) (func(), error)

// afterWorktreeClaim, when set (tests only), runs once a reuse candidate is
// claimed: its release lock and exec fence are held, and its checkout has
// not started.
var afterWorktreeClaim func(path string)

// acquireWorktreeWith is acquireWorktree with a daemon-side occupancy check
// applied to every reuse candidate, and an exec fence taken on the claimed
// one and held until its lease is published (or the acquire rolled back).
func acquireWorktreeWith(waitCtx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue, parentKey string, mint func(string) (string, error), busy worktreeBusyFunc, fenceExec worktreeExecFenceFunc) (worktreeAcquireResult, error) {
	unlock, err := lockWorktreeAcquire(waitCtx, runner, root)
	if err != nil {
		return worktreeAcquireResult{}, err
	}
	defer unlock()

	// Once admitted, finish the lifecycle even if the request is cancelled,
	// matching the handler's existing behavior. A waiter's deadline never
	// cancels the holder's hooks or releases its protection early.
	ctx := context.Background()
	result, unclaim, err := provisionWorktreeClaim(ctx, runner, env, root, base, targetBranch, profile, poolConfigValue, busy, fenceExec)
	// The reused checkout stays reserved against spawns, releases and exec
	// launches until its new lease is published (or the acquire rolled back).
	defer unclaim()
	if err != nil {
		return result, err
	}
	mintPath := result.Path
	if canon, cerr := canonicalGitRoot(runner, result.Path); cerr == nil {
		mintPath = canon
	}
	workerKey, err := mint(mintPath)
	if err != nil {
		_, _ = runner.RunGit(ctx, result.Path, noSubmoduleRecurse("checkout", "--detach")...)
		return result, fmt.Errorf("worktree.acquire: mint worker key: %w", err)
	}
	// Publish only after mint. On failure the unused key ages out normally;
	// detach under the same lock so rollback cannot detach a later acquirer's
	// checkout. No lease schema or existing failure cleanup semantics change.
	lease := worktreeLease{WorkerKey: workerKey, ParentKey: parentKey, AcquiredAt: time.Now().UTC().Format(time.RFC3339)}
	if err := writeWorktreeLease(ctx, runner, result.Path, lease); err != nil {
		_, _ = runner.RunGit(ctx, result.Path, noSubmoduleRecurse("checkout", "--detach")...)
		return result, fmt.Errorf("worktree.acquire: record worktree lease: %w", err)
	}
	result.Path = mintPath
	result.WorkerKey = workerKey
	return result, nil
}

// provisionWorktree requires its caller to hold the acquisition lock until key
// and lease publication (or rollback) finishes. It owns the worktree lifecycle
// except the session-key mint (which the dispatch handler performs): resolve the
// pool root against the primary worktree root, reuse an eligible idle pooled
// worktree of the requested profile or create a new one, provision it into the
// profile when it is fresh or its provisioning inputs changed, create/check out
// target_branch on base, hygiene-reset the tree (keeping the profile's
// preserve patterns), sync submodules, run the profile's post_provision (on
// entry) and post_acquire hooks, and check that the ticket board is visible.
// A failing post_provision or post_acquire hook quarantines the worktree.
//
// root is the caller's repository root; it may be the main worktree or any
// linked worktree. The pool always resolves against the primary root, so a call
// from a linked worktree never nests a per-worktree pool.
func provisionWorktree(ctx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue string) (worktreeAcquireResult, error) {
	res, unclaim, err := provisionWorktreeClaim(ctx, runner, env, root, base, targetBranch, profile, poolConfigValue, nil, nil)
	unclaim()
	return res, err
}

// provisionWorktreeClaim is provisionWorktree that also returns the release
// of its claim on a reused checkout: the checkout's per-worktree release lock,
// held exclusively from the eligibility check on, so no spawn binds a child
// and no release starts between that check and the caller's lease
// publication, and its exec fence (fenceExec), taken after the other checks
// pass, so no exec job launches into it in that span either. The release
// func is never nil.
func provisionWorktreeClaim(ctx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue string, busy worktreeBusyFunc, fenceExec worktreeExecFenceFunc) (worktreeAcquireResult, func(), error) {
	unclaim := func() {}
	res, err := provisionWorktreeLocked(ctx, runner, env, root, base, targetBranch, profile, poolConfigValue, busy, fenceExec, &unclaim)
	return res, unclaim, err
}

func provisionWorktreeLocked(ctx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue string, busy worktreeBusyFunc, fenceExec worktreeExecFenceFunc, unclaim *func()) (worktreeAcquireResult, error) {
	var res worktreeAcquireResult
	base = strings.TrimSpace(base)
	targetBranch = strings.TrimSpace(targetBranch)
	if base == "" {
		return res, fmt.Errorf("worktree provisioning requires base")
	}
	if profile.Name == "" {
		return res, fmt.Errorf("worktree provisioning requires a profile")
	}
	res.Profile = profile.Name
	def := profile.Definition
	hash := def.provisionHash()

	entries, err := listWorktrees(ctx, runner, root)
	if err != nil {
		return res, err
	}
	if len(entries) == 0 {
		return res, fmt.Errorf("could not resolve the primary worktree for %q", root)
	}
	mainRoot := entries[0].Path

	commonDir, err := wtRun(ctx, runner, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return res, err
	}

	poolRoot := resolvePoolRoot(poolConfigValue, mainRoot)
	res.Pool = poolRoot
	if err := os.MkdirAll(poolRoot, 0o755); err != nil {
		// The out-of-tree default's sibling parent can be uncreatable (mount
		// root, read-only parent, container /workspace). Fall back to the
		// legacy in-tree pool rather than leaving the repo un-provisionable.
		// isDefaultPoolConfig is a value comparison, not override provenance:
		// it cannot distinguish "unset" from an explicit override that
		// happens to equal the literal default template, but the resolved
		// path is identical either way, so that one coincidental value is the
		// only override the fallback ever applies to.
		if isDefaultPoolConfig(poolConfigValue) && !pathUnder(mainRoot, poolRoot) {
			fallback := resolvePoolRoot(legacyInTreePoolTemplate, mainRoot)
			if fbErr := os.MkdirAll(fallback, 0o755); fbErr != nil {
				return res, fmt.Errorf("create worktree pool %q (in-tree fallback %q also failed): %w", poolRoot, fallback, fbErr)
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"out-of-tree worktree pool %q not creatable (%v); falling back to in-tree pool %q",
				poolRoot, err, fallback))
			poolRoot = fallback
			res.Pool = poolRoot
		} else {
			return res, fmt.Errorf("create worktree pool %q: %w", poolRoot, err)
		}
	}
	if pathUnder(mainRoot, poolRoot) {
		if err := registerPoolExclude(commonDir, mainRoot, poolRoot); err != nil {
			return res, fmt.Errorf("register pool in git exclude: %w", err)
		}
	}

	// Reuse eligibility (conservative golden rule): under the owned pool prefix,
	// at detached HEAD, and clean — a branch-checked-out or dirty worktree is
	// skipped so no in-progress work is stomped — and in the requested profile:
	// its marker names the profile, so a worktree provisioned for one profile
	// never serves another. An unmarked worktree predates profiles: it is
	// adopted only into the builtin its sparse state matches (sparse-active =>
	// housekeeping, otherwise full); a custom profile never adopts one. A
	// quarantined worktree is never reused. A worktree with any lease is
	// held, whoever holds it; only a release (or the user) clears a lease. The
	// daemon-side check (busy) then skips a worktree still bound to a child
	// since its last completed release, or bound before it with a live
	// process. Last, the exec fence skips one where an exec job runs or is
	// being launched (its root or working directory in it); once taken, the
	// fence refuses launches there until the lease is published.
	var claim string
	var claimMarker *worktreeMarker
	for _, e := range entries {
		if e.Path == mainRoot || !pathUnder(poolRoot, e.Path) || inPoolTrash([]string{poolRoot}, e.Path) || !e.Detached {
			continue
		}
		// Reserve the candidate exclusively while it is checked. A release
		// holding it, or a spawn registering a child in it, makes it busy.
		lock, err := worktreeReleaseLock(ctx, runner, e.Path)
		if err != nil {
			continue
		}
		if locked, err := lock.TryLock(); err != nil || !locked {
			continue // a release reserves even an unleased, detached candidate
		}
		// The candidate's marker is published to claimMarker only once the
		// claim stands: a candidate the fence refuses must not leave its
		// marker behind, or a fresh fallback checkout would inherit its
		// provision hash and skip sparse setup and post_provision.
		var marker *worktreeMarker
		if !reusableCandidate(ctx, runner, env, e.Path, profile.Name, busy, &marker) {
			_ = lock.Unlock()
			continue
		}
		// Lock order matches release: the candidate's flock, then the exec
		// admission locks inside the fence (exec admission never takes the
		// flock). A refusal means a job occupies the candidate: skip it.
		unfence := func() {}
		if fenceExec != nil {
			u, err := fenceExec(e.Path)
			if err != nil {
				_ = lock.Unlock()
				continue
			}
			unfence = u
		}
		claim, claimMarker = e.Path, marker
		*unclaim = func() {
			unfence()
			_ = lock.Unlock()
		}
		if afterWorktreeClaim != nil {
			afterWorktreeClaim(claim)
		}
		break
	}

	wtPath := claim
	res.Reused = claim != ""
	if !res.Reused {
		stem, err := wskey.Generate()
		if err != nil {
			return res, err
		}
		wtPath = filepath.Join(poolRoot, stem)
		// A sparse profile's worktree is created without a checkout so its
		// declared patterns decide what materializes; the hygiene reset below
		// then populates only what the patterns select.
		addArgs := noSubmoduleRecurse("worktree", "add", "--detach")
		if def.Sparse != nil {
			addArgs = append(addArgs, "--no-checkout")
		}
		addArgs = append(addArgs, wtPath, base)
		if _, err := wtRun(ctx, runner, root, addArgs...); err != nil {
			return res, err
		}
	}

	// A worktree enters the profile when it is fresh, unmarked (legacy), or
	// marked under different provisioning inputs (a definition change). Stamp
	// the profile with an empty hash first: a failure from here on leaves the
	// worktree in this profile's partition, re-provisioned on its next claim,
	// never an unmarked entry a builtin could adopt.
	provision := claimMarker == nil || claimMarker.ProvisionHash != hash
	if provision {
		if err := writeWorktreeMarker(ctx, runner, wtPath, worktreeMarker{Profile: profile.Name}); err != nil {
			return res, fmt.Errorf("worktree.acquire: record profile marker: %w", err)
		}
		// Declared sparse is applied only here, on entry, so sparse changes a
		// hook makes afterwards persist across reuse.
		if err := applyDeclaredSparse(ctx, runner, env, wtPath, def.Sparse); err != nil {
			return res, err
		}
		res.Provisioned = true
	}

	// Branch step. With target_branch omitted, check base out directly so the
	// lead's commits land on base with no extra branch and no merge step; Git's
	// one-checkout-per-branch rule is the safety net (base is free exactly while
	// a worker holds impl/* in the root). Otherwise create the branch on base if
	// absent, else check the existing branch out — never reset an existing
	// branch to base, which would drop its commits. `switch` (not `checkout`) is
	// the branch-only verb, so a branch name that collides with a path is never
	// misread as a pathspec.
	switch {
	case targetBranch == "":
		if _, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("switch", "--no-guess", "--", base)...); err != nil {
			return res, fmt.Errorf("worktree.acquire: check out base %q: %v; the actual checkout is held elsewhere — release the worktree holding it first, or pass target_branch", base, err)
		}
	default:
		branchExists := false
		if _, err := wtRun(ctx, runner, wtPath, "show-ref", "--verify", "--quiet", "refs/heads/"+targetBranch); err == nil {
			branchExists = true
		}
		if branchExists {
			recreated := false
			if mergeRoot, _, nameRooted := parseImplBranchRoot(targetBranch); nameRooted {
				mergeRootRef := "refs/heads/" + mergeRoot
				if _, err := wtRun(ctx, runner, root, "show-ref", "--verify", "--quiet", mergeRootRef); err == nil {
					ahead, behind, compareErr := branchDivergenceFromMergeRoot(wsgit.Client{Runner: runner}, root, mergeRoot, targetBranch)
					switch {
					case compareErr != nil:
						res.Warnings = append(res.Warnings, fmt.Sprintf("could not classify target branch %q against encoded merge root %q; it was preserved: %v", targetBranch, mergeRoot, compareErr))
					case ahead == 0 && behind > 0:
						ref := "refs/heads/" + targetBranch
						for _, entry := range entries {
							if filepath.Clean(entry.Path) != filepath.Clean(wtPath) && entry.Branch == ref {
								return res, fmt.Errorf("worktree.acquire: stale target branch %q is checked out at %s; release that checkout and re-acquire (the branch and both worktrees were left intact)", targetBranch, entry.Path)
							}
						}
						if _, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("switch", "--detach", mergeRootRef)...); err != nil {
							return res, fmt.Errorf("worktree.acquire: detach stale target %q at encoded merge root %q: %w", targetBranch, mergeRoot, err)
						}
						if err := deleteStaleTargetBranch(ctx, runner, wtPath, targetBranch); err != nil {
							return res, fmt.Errorf("worktree.acquire: delete stale target branch %q without force: %v; release any checkout holding it and re-acquire", targetBranch, err)
						}
						if _, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("switch", "-c", targetBranch, mergeRootRef)...); err != nil {
							return res, fmt.Errorf("worktree.acquire: recreate stale target branch %q from encoded merge root %q: %w", targetBranch, mergeRoot, err)
						}
						recreated = true
					}
				}
			}
			if !recreated {
				if _, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("switch", "--no-guess", "--", targetBranch)...); err != nil {
					return res, err
				}
			}
		} else {
			if _, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("switch", "-c", targetBranch, base)...); err != nil {
				return res, err
			}
		}
		res.TargetBranchExisted = &branchExists
	}

	// Hygiene: clear any uncommitted change and untracked/ignored cruft so no
	// prior run's working-tree state leaks forward, keeping the profile's
	// preserve patterns. This never moves a branch pointer, so committed work
	// on target_branch is preserved.
	if err := worktreeHygiene(ctx, runner, wtPath, def.Preserve); err != nil {
		return res, err
	}
	res.readCheckoutFacts(ctx, runner, root, wtPath, base, targetBranch)

	// Sync submodules only when the worktree actually declares them, keeping a
	// no-submodule repo free of an unnecessary (and network-touching) call.
	if _, statErr := os.Stat(filepath.Join(wtPath, ".gitmodules")); statErr == nil {
		if _, err := wtRun(ctx, runner, wtPath, "submodule", "update", "--init", "--recursive"); err != nil {
			res.Warnings = append(res.Warnings, "submodule sync failed: "+err.Error())
		}
	}

	hookEnv := worktreeHookEnv{WorktreeDir: wtPath, Base: base, TargetBranch: targetBranch, Environ: env}
	if hookEnv.TargetBranch == "" {
		hookEnv.TargetBranch = base
	}
	var hooks worktreeProfileHooks
	if def.Hooks != nil {
		hooks = *def.Hooks
	}
	if provision {
		runs, failure := runWorktreeHooks(ctx, worktreeHookPostProvision, hooks.PostProvision, profile.Scope, hookEnv)
		res.Hooks = append(res.Hooks, runs...)
		if failure != nil {
			return res, quarantineWorktree(ctx, runner, root, poolRoot, wtPath, profile, failure)
		}
		if len(runs) > 0 {
			// Hygiene ran just before the hooks, so every unpreserved ignored
			// path now present is one a post_provision hook created; the next
			// acquire's hygiene would delete it.
			if paths, err := unpreservedIgnoredPaths(ctx, runner, wtPath, def.Preserve); err != nil {
				res.Warnings = append(res.Warnings, "could not check post_provision outputs against preserve: "+err.Error())
			} else if len(paths) > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("post_provision created ignored paths that preserve does not cover, so the next acquire's hygiene deletes them: %s; add them to profile %q's preserve if they must persist", strings.Join(paths, ", "), profile.Name))
			}
		}
		if err := writeWorktreeMarker(ctx, runner, wtPath, worktreeMarker{Profile: profile.Name, ProvisionHash: hash}); err != nil {
			return res, fmt.Errorf("worktree.acquire: record profile marker: %w", err)
		}
	}
	runs, failure := runWorktreeHooks(ctx, worktreeHookPostAcquire, hooks.PostAcquire, profile.Scope, hookEnv)
	res.Hooks = append(res.Hooks, runs...)
	if failure != nil {
		return res, quarantineWorktree(ctx, runner, root, poolRoot, wtPath, profile, failure)
	}

	// Workers record results into their ticket, so an acquired worktree must
	// expose the ticket board whenever the checked-out commit tracks one.
	if err := checkTicketBoardVisible(ctx, runner, wtPath); err != nil {
		detachErr := releaseHygiene(ctx, runner, wtPath, def.Preserve)
		msg := fmt.Sprintf("worktree.acquire: profile %q leaves %s hidden in %s (%v); a worker could not record its ticket result there. Fix the profile's sparse (or the hook that narrows it) so %s stays checked out", profile.Name, wsdoc.TicketsDir, wtPath, err, wsdoc.TicketsDir)
		if detachErr != nil {
			msg += fmt.Sprintf("; returning the worktree to the pool also failed: %v", detachErr)
		}
		return res, fmt.Errorf("%s", msg)
	}

	res.Path = wtPath
	return res, nil
}

// reusableCandidate applies the reuse rule to one detached pooled worktree
// whose release lock the caller holds: profile partition, not quarantined,
// clean, unleased, and not busy by the daemon-side check. It stores the
// candidate's profile marker in *marker when it is reusable.
func reusableCandidate(ctx context.Context, runner wsgit.Runner, env []string, path, profileName string, busy worktreeBusyFunc, marker **worktreeMarker) bool {
	m, err := readWorktreeMarker(ctx, runner, path)
	if err != nil {
		return false // an unreadable candidate is skipped, never adopted
	}
	if m != nil {
		if m.Profile != profileName || m.Quarantine != nil {
			return false
		}
	} else if legacyWorktreeProfile(env, path) != profileName {
		return false
	}
	status, err := wtRun(ctx, runner, path, "status", "--porcelain")
	if err != nil || status != "" {
		return false
	}
	lease, err := readWorktreeLease(ctx, runner, path)
	if err != nil || lease != nil {
		return false // an extant (or unreadable) lease holds the worktree
	}
	if busy != nil {
		if busy(ctx, path) {
			return false
		}
	}
	*marker = m
	return true
}

// legacyWorktreeProfile is the builtin an unmarked (pre-profile) pooled
// worktree is adopted into, by the boolean rule pool reuse used before
// profiles: any active sparse-checkout => housekeeping, otherwise full. The
// first claim re-provisions it, normalizing an arbitrary prior cone to the
// builtin's declared sparse.
func legacyWorktreeProfile(env []string, wtPath string) string {
	if wsdoc.SparseCheckoutActiveEnv(wtPath, env) {
		return worktreeProfileHousekeeping
	}
	return worktreeProfileFull
}

// applyDeclaredSparse puts wtPath's sparse-checkout in the profile's declared
// shape: none (a full checkout), cone, or non-cone patterns. set rewrites both
// the pattern file and core.sparseCheckoutCone, so a worktree previously in
// the other mode switches cleanly.
func applyDeclaredSparse(ctx context.Context, runner wsgit.Runner, env []string, wtPath string, sparse *worktreeProfileSparse) error {
	switch {
	case sparse == nil:
		if !wsdoc.SparseCheckoutActiveEnv(wtPath, env) {
			return nil
		}
		_, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("sparse-checkout", "disable")...)
		return err
	case sparse.Mode == worktreeSparseModePatterns:
		_, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse(append([]string{"sparse-checkout", "set", "--no-cone"}, sparse.Paths...)...)...)
		return err
	default:
		_, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse(append([]string{"sparse-checkout", "set", "--cone"}, sparse.Paths...)...)...)
		return err
	}
}

// worktreeHygiene discards every uncommitted change and untracked or ignored
// path except those matching preserve. Under -x, git clean still honors the
// -e patterns as ignore rules, so a preserved path survives while every other
// ignored build product is removed.
func worktreeHygiene(ctx context.Context, runner wsgit.Runner, wtPath string, preserve []string) error {
	if _, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("-c", "core.longPaths=true", "reset", "--hard")...); err != nil {
		return err
	}
	clean := []string{"clean", "-ffdx"}
	for _, pattern := range preserve {
		clean = append(clean, "-e", pattern)
	}
	_, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse(append([]string{"-c", "core.longPaths=true"}, clean...)...)...)
	return err
}

// releaseHygiene is release's working-tree step: hygiene, then a detached HEAD
// so the checked-out branch is freed and the worktree is reuse-eligible.
func releaseHygiene(ctx context.Context, runner wsgit.Runner, wtPath string, preserve []string) error {
	if err := worktreeHygiene(ctx, runner, wtPath, preserve); err != nil {
		return err
	}
	_, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("checkout", "--detach")...)
	return err
}

// checkTicketBoardVisible reports an error when the checked-out commit tracks
// the ticket board but the worktree does not materialize it.
func checkTicketBoardVisible(ctx context.Context, runner wsgit.Runner, wtPath string) error {
	if _, err := wtRun(ctx, runner, wtPath, "cat-file", "-e", "HEAD:"+wsdoc.TicketsDir); err != nil {
		return nil // the commit tracks no ticket board; nothing to expose
	}
	info, err := os.Stat(filepath.Join(wtPath, filepath.FromSlash(wsdoc.TicketsDir)))
	if err != nil {
		return fmt.Errorf("%s is not checked out", wsdoc.TicketsDir)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", wsdoc.TicketsDir)
	}
	return nil
}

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
		if filepath.Clean(e.Path) == target {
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
	return fmt.Errorf("worktree.release refuses %s: running exec job(s) have their cwd in this worktree (%s). Nothing was changed. Wait for them to end or stop them with exec.stop, then release again; force: true does not override a running exec job", target, strings.Join(parts, ", "))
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
