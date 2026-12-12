package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// worktreeAcquireResult is the return shape of worktree.acquire. WorkerKey is
// filled by acquireWorktree after provisioning, while the per-worktree flock is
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
	Nudge             []string                   `json:"nudge,omitempty"`
	Warnings          []string                   `json:"warnings,omitempty"`
	SkippedCandidates []worktreeSkippedCandidate `json:"skipped_candidates,omitempty"`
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
	for _, candidate := range r.SkippedCandidates {
		text += fmt.Sprintf("skipped_candidate: %s (%s)\n", candidate.Path, candidate.Reason)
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
	Prunable   bool
	Locked     bool
	LockReason string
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
		case line == "locked" || strings.HasPrefix(line, "locked "):
			cur.Locked = true
			cur.LockReason = strings.TrimSpace(strings.TrimPrefix(line, "locked"))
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
func normalizedWorktreePath(goos, value string) string {
	if goos == "windows" {
		// Slash cleaning lets tests on any OS exercise Windows spellings.
		return strings.ToLower(path.Clean(strings.ReplaceAll(value, `\`, "/")))
	}
	return filepath.Clean(value)
}

func pathsEqualForOS(goos, a, b string) bool {
	return normalizedWorktreePath(goos, a) == normalizedWorktreePath(goos, b)
}

func pathUnderForOS(goos, parent, child string) bool {
	p, c := normalizedWorktreePath(goos, parent), normalizedWorktreePath(goos, child)
	separator := string(os.PathSeparator)
	if goos == "windows" {
		separator = "/"
	}
	return p == c || strings.HasPrefix(c, strings.TrimRight(p, separator)+separator)
}

func pathUnder(parent, child string) bool { return pathUnderForOS(runtime.GOOS, parent, child) }
func pathsEqual(a, b string) bool         { return pathsEqualForOS(runtime.GOOS, a, b) }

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
	validCommonDir := false
	if commonDir != "" {
		info, statErr := os.Stat(commonDir)
		validCommonDir = statErr == nil && info.IsDir()
	}
	if !validCommonDir {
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
	if tool == "worktree.release" {
		if hook := worktreeReleaseBeforePoolLockAttempt; hook != nil {
			hook(lockPath)
		}
	}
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

// acquireWorktree discovers under the pool lock and reserves the branch under
// the repo transaction, then materializes and publishes under the checkout flock.
func acquireWorktree(waitCtx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue, parentKey string, mint func(string) (string, error)) (worktreeAcquireResult, error) {
	return acquireWorktreeWith(waitCtx, runner, env, root, base, targetBranch, profile, poolConfigValue, parentKey, mint, nil, nil)
}

type worktreeBusyFunc func(ctx context.Context, target string) bool
type worktreeExecFenceFunc func(target string) (func(), error)

// afterWorktreeClaim runs with the reuse candidate's flock and exec fence held,
// before any lock-file or ref mutation. Tests use it as an admission barrier.
var afterWorktreeClaim func(path string)

type worktreeAcquireOptions struct {
	RepoTxReleased   func()
	PoolLockMeta     wsgit.LockHolderMeta
	Busy             worktreeBusyFunc
	InspectOccupancy func(context.Context, string) ([]string, error)
	FenceExec        worktreeExecFenceFunc
	ActiveExecJobs   func(string) int
}

func acquireWorktreeWith(waitCtx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue, parentKey string, mint func(string) (string, error), busy worktreeBusyFunc, fenceExec worktreeExecFenceFunc) (worktreeAcquireResult, error) {
	return acquireWorktreeWithOptions(waitCtx, runner, env, root, base, targetBranch, profile, poolConfigValue, parentKey, mint, worktreeAcquireOptions{Busy: busy, FenceExec: fenceExec})
}

func acquireWorktreeWithOptions(waitCtx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue, parentKey string, mint func(string) (string, error), opts worktreeAcquireOptions) (result worktreeAcquireResult, err error) {
	result, unclaim, err := provisionWorktreeWithOptions(waitCtx, runner, env, root, base, targetBranch, profile, poolConfigValue, opts)
	defer func() { result.Warnings = append(result.Warnings, unclaim()...) }()
	if err != nil {
		return result, err
	}
	// Phase C never re-enters either global lock. The flock and native Git lock
	// still protect this worktree while mint and lease publication complete.
	detach := func(cause error) error {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), worktreeCleanupTimeout)
		defer cancel()
		if _, detachErr := wtRun(cleanupCtx, worktreePhaseRunner(runner), result.Path, noSubmoduleRecurse("checkout", "--detach")...); detachErr != nil {
			return fmt.Errorf("%w; returning the worktree to a detached state failed: %v", cause, detachErr)
		}
		return cause
	}
	if err := waitCtx.Err(); err != nil {
		return result, detach(err)
	}
	mintPath := result.Path
	if canon, cerr := canonicalGitRoot(runner, result.Path); cerr == nil {
		mintPath = canon
	}
	workerKey, err := mint(mintPath)
	if err != nil {
		return result, detach(fmt.Errorf("worktree.acquire: mint worker key: %w", err))
	}
	if err := waitCtx.Err(); err != nil {
		return result, detach(err)
	}
	lease := worktreeLease{WorkerKey: workerKey, ParentKey: parentKey, AcquiredAt: time.Now().UTC().Format(time.RFC3339)}
	if err := writeWorktreeLease(waitCtx, runner, result.Path, lease); err != nil {
		return result, detach(fmt.Errorf("worktree.acquire: record worktree lease: %w", err))
	}
	result.Path, result.WorkerKey = mintPath, workerKey
	result.Warnings = append(result.Warnings, unclaim()...)
	return result, nil
}

func provisionWorktree(ctx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue string) (worktreeAcquireResult, error) {
	res, unclaim, err := provisionWorktreeClaim(ctx, runner, env, root, base, targetBranch, profile, poolConfigValue, nil, nil)
	unclaim()
	return res, err
}

// provisionWorktreeClaim preserves the direct provisioning API, returning a
// continuous claim that the caller releases after publication or rollback.
func provisionWorktreeClaim(ctx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue string, busy worktreeBusyFunc, fenceExec worktreeExecFenceFunc) (worktreeAcquireResult, func(), error) {
	res, unclaim, err := provisionWorktreeWithOptions(ctx, runner, env, root, base, targetBranch, profile, poolConfigValue, worktreeAcquireOptions{Busy: busy, FenceExec: fenceExec})
	return res, func() { unclaim() }, err
}

// worktreeActiveExecJobs is a diagnostic snapshot of both admission domains.
func (s *Server) worktreeActiveExecJobs(target string) int {
	return s.execJobs().LiveInSnapshot(target) + execjob.LegacyLiveIn(target)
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
	if err != nil && worktreeCurrentOS == "windows" {
		removed, recoveryErr := recoverWindowsClean(ctx, runner, wtPath, clean)
		if recoveryErr != nil {
			return fmt.Errorf("%w; Windows reserved-name recovery: %v", err, recoveryErr)
		}
		if removed {
			_, err = wtRun(ctx, runner, wtPath, noSubmoduleRecurse(append([]string{"-c", "core.longPaths=true"}, clean...)...)...)
		}
	}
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
