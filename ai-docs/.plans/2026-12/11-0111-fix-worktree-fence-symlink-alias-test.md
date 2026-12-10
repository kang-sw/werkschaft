# Plan: Fix `TestWorktreeAcquireFenceMatchesJobsThroughSymlinkAlias` Without Weakening Symlink-Escape Security

## Root Cause
`TestWorktreeAcquireFenceMatchesJobsThroughSymlinkAlias` (`agents-plugin-tool/internal/mcp/worktree_acquire_exec_fence_test.go:250-320`) creates a symlink `root/alias -> candidate` (where `candidate` is a pooled worktree directory outside `root`) and calls `Store.Launch` with `Root: root, WorkingDir: "alias"` (without `candidate` in `ExtraRoots` or as `Root`).
Commit `0fb9dd6f16` (`0f5dce4a72`, "canonicalize exec working_dir and allowed roots across symlinks") and `3056ed3d87` (Sweep #125 F2, grant TOCTOU protection) deliberately tightened `resolveWorkingDir` to canonicalize `WorkingDir` and **reject outward-symlink escapes** pointing outside `Root` / `ExtraRoots`.
Therefore, the legacy half of `TestWorktreeAcquireFenceMatchesJobsThroughSymlinkAlias` now fails at launch because `root/alias -> candidate` is an unauthorized outward symlink!

## Critical Security Constraint
**DO NOT revert `resolveWorkingDir` to lexical-only `filepath.Clean` and DO NOT weaken any outward-symlink escape check or grant-boundary check from `0fb9dd6f16` / `3056ed3d87`!**

## Task
1. Read `agents-plugin-tool/internal/mcp/worktree_acquire_exec_fence_test.go` around `TestWorktreeAcquireFenceMatchesJobsThroughSymlinkAlias` and inspect both the hosted and legacy subtests.
2. Check how the test intends to exercise `worktree.acquire`'s fence matching when a running job was launched through a symlink alias to `candidate`:
   - For example, either launch the legacy job with `Root: alias` (where `alias -> candidate`, so `alias` IS the session/job root, matching how macOS `/var` -> `/private/var` or symlinked checkout roots work!) OR pass `ExtraRoots: []string{candidate}` (or `filepath.Dir(candidate)`) when launching `Root: root, WorkingDir: "alias"` so `candidate` is an authorized root while `WorkingDir` still goes through the symlink alias!
   - Pick whichever most faithfully preserves the original fence-matching coverage (verifying that a running job whose recorded/launched path is a symlink alias pointing to `candidate` is still caught by `worktree.acquire`'s fence!).
   - Verify whether any other tests in `worktree_acquire_exec_fence_test.go` or `./internal/mcp` (run with `-run 'Worktree|Fence|Symlink'`) hit the same issue.
3. Delete this temporary `.plans/` file (`ai-docs/.plans/2026-12/11-0111-fix-worktree-fence-symlink-alias-test.md`) before committing.

## Verification (strip `WS_*` and `WERKSCHAFT_*`; use `ws/exec.shell` for narrow checks)
1. `go vet ./internal/mcp ./internal/execjob` (native, `GOOS=linux`, `GOOS=windows`) — exit 0, 0 warnings.
2. `go test -race -count=1 -run 'TestWorktreeAcquireFence|Symlink|Reach' ./internal/mcp ./internal/execjob` — pass with 0 failures.
3. Delete temporary plan file and confirm clean `git status`.
4. Commit cleanly on `impl/develop/fix-worktree-fence-symlink-alias-test` with `## AI Context`. Do NOT push or merge.
