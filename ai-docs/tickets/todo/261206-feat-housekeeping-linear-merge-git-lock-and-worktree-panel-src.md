---
title: "housekeeping 워크트리 도구 3종 통합 개선 (ai-docs 선형 착륙 · 공용 Git 락 · 풀드 워크트리 패널 src)"
---

# Housekeeping Worktree Tooling Improvements (Linear Docs Merge, Repo Git Transaction Lock, Pooled Worktree Panel Source)

## Background

In parallel worktree mode (`AGENTS.md` / workflow manual), every branch-creating edit runs inside an isolated pooled worktree (`ws/worktree.acquire`), keeping the main checkout permanently on `develop`. While this prevents checkout collisions, lightweight `ai-docs/` authoring (mockups, tickets, status moves) currently hits three recurring friction points:

1. **Noisy `--no-ff` merge bubbles for doc-only housekeeping branches:** `ws/git.merge` unconditionally executes `git merge --no-ff --no-squash --commit` (`agents-plugin-tool/internal/mcp/git_merge.go:393`), creating a merge commit even for a 1-file ticket draft or mockup revision.
2. **Concurrent Git mutation races across leads and workers:** `wsgit.ExecRunner.RunGit` (`agents-plugin-tool/internal/wsgit/git.go:33`) executes raw `git -C` commands without a repository-wide transaction lock. Multi-step mutations across `ws/git.commit`, `ws/git.merge`, `ws/tickets.move`, `ws/tickets.close`, `ws/worktree.acquire`, and `ws/worktree.release` can interleave staging, move `HEAD`, or collide on `.git/index.lock` and shared refs.
3. **Preview friction for mockups authored in a `housekeeping` worktree:** `wb:panel src="..."` resolves sources only under the caller's session `rec.Root` (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:214`), forcing a merge back to `develop` before the lead can post an immutable mockup or fragment panel snapshot to the whiteboard.

Adding playbook exceptions for "untracked-only" root authoring was rejected because real-world sessions routinely mix new untracked drafts with edits to existing tracked mockups/tickets and `tickets.move` staging. Instead, keeping the single `housekeeping` worktree rule (zero playbook exceptions) and addressing all three friction points directly in the native tooling eliminates the friction uniformly.

## Decisions

- **Compatibility Tier: T0 (transparent)** — per `ai-docs/manuals/release-compatibility.md`:
  - `ws/git.merge`: adds optional `strategy?: "merge" | "linear_docs"` (omitted defaults to `"merge"`, preserving existing `--no-ff` behavior verbatim). Old daemons reject undeclared arguments, so callers rely on standard tool-schema discovery (`tools/list`) before passing `strategy`. No on-disk store or tracker format changes.
  - Repo Git transaction lock: purely internal cooperative flock in `wsgit` stored alongside the existing pool lock in `--git-common-dir`; zero wire or store changes.
  - `wb:panel src="..."` pooled-worktree resolver: MCP-side read authorization feeding existing `ReadPanelSource` / `CollectMockupBundle` (`agents-plugin-tool/internal/wswhiteboard/entries.go:217,226,286`) and persisting the exact existing fragment/bundle snapshot format (`agents-plugin-tool/internal/wswhiteboard/board_db_write.go:48`). Old binaries read persisted panels with zero degradation.
- **Zero playbook exceptions (owner `(2601)=a`):** All `ai-docs/` authoring continues using pooled `housekeeping` worktrees.
  - *Rejected:* Playbook exception permitting untracked writes on the root checkout (fragile when R1 creation mixes with R2 tracked edits, `tickets.move`, or concurrent leads).
- **Opt-in `strategy: "linear_docs"` squash-onto-target linear commit:** When `strategy: "linear_docs"` is passed on `ws/git.merge`, produce a single linear commit directly atop the target tip using the 3-way merge tree and `wsgit.CommitMessage` (`title`, `description`, `AI Context`, `Ticket Updates`, override rationale).
  - *Rejected:* Automatic silent linear rewriting on all `ai-docs/` branches (changes default `ws/git.merge` semantics and breaks reachability evidence on release promotions); commit-by-commit cherry-pick replay (loses `ws/git.merge`'s integration `AI Context`/`Ticket Updates` and can fail with per-commit replay conflicts even when `git_merge_plan` reports a clean net merge).
- **Strict `ai-docs/` eligibility guard for `linear_docs`:** Verify pinned commit OIDs (`targetOID..sourceOID`), never mutable branch names alone:
  - Every commit in `targetOID..sourceOID` (not just the net diff) must touch paths strictly inside the `ai-docs/` path-component boundary (so code-add + revert cannot pass, and renames crossing the boundary, deletions, mode changes, symlinks, and gitlinks outside `ai-docs/` are rejected).
  - Reject merge commits inside `targetOID..sourceOID`, empty net diffs, and any `release-boundary` target branch (e.g., `main` always stays `--no-ff` to preserve reviewed-commit reachability evidence at `git_merge.go:297`).
  - Preserve all existing `ws/git.merge` invariants: `review_watermark` gate (`git_merge.go:332`), `expected_source_oid` / `expected_target_oid` checks (`git_merge.go:280,343`), target-checked-out-elsewhere refusal (`git_merge.go:235`), staged/unmerged refusal (`git_merge.go:204`), and non-overlapping unstaged/untracked root tolerance (`git_merge.go:411,511`).
  - Source branch cleanup: because a linear squash commit is not a Git ancestor of the source branch, delete the source branch (`branch -D`) only after verifying that the landed target tree matches the 3-way merge tree of `(targetOID, sourceOID)` and the source ref still resolves to `sourceOID`; keep cleanup failures advisory as in `git_merge.go:428`.
- **Shared cooperative Git transaction lock in `wsgit`:** Add a persistent flock helper keyed by canonical `--git-common-dir` (matching `lockWorktreePool` at `agents-plugin-tool/internal/mcp/worktree_tools.go:348`), acquired at the full operation boundary (before state-dependent checks and ticket file writes, held through staging/ref updates and post-mutation inspection) for `ws/git.commit`, `ws/git.merge`, `ws/tickets.move`, `ws/tickets.close`, `ws/worktree.acquire`, and `ws/worktree.release`.
  - Propagate request `context.Context` into `git.merge`, `git.commit`, and `worktree.release` (replacing `context.Background()` at `server_dispatch_git_worktree.go:169,277,448`) with a bounded lock-wait timeout (default 30s, respecting earlier context deadline/cancellation).
  - Enforce a single global lock order across all handlers: `repo-git-tx-lock` → `worktree-pool-lock` → `worktree-release-lock`. Never hold `repo-git-tx-lock` across external hooks or callbacks that could re-enter MCP Git/ticket tools.
  - *Rejected:* Locking individual `RunGit` calls (does not prevent interleaved staging, `HEAD` moves between check and commit, or partial ticket mutations).
- **Least-privilege pooled-worktree resolver for `wb:panel src`:**
  - Relative `src` paths keep exact existing behavior (resolved beneath caller's `rec.Root`).
  - External absolute `src` paths are authorized in MCP (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:214`) only when they resolve inside a registered pooled worktree sharing the same canonical `--git-common-dir` with an active lease owned by the caller or a descendant session (`sessionStore.isAncestor` at `session_auth.go:677`, `worktree_lease.go:18,32,96`, mirroring `worktree.release` authority at `worktree_tools.go:956,986`).
  - Acquire the per-worktree shared reader lock (`agents-plugin-tool/internal/wsgit/worktree_lock.go:51`) before revalidating the active lease and hold it through `ReadPanelSource` and `CollectMockupBundle`, passing the pooled worktree root as `SourceRoot` and the worktree-relative path so all existing symlink/junction, dotfile, allowlist, and size/file-count guards (`panel_src.go:20,29,58,90,146`, `mockup.go:119,146,193,257,290`) apply identically.
  - *Rejected:* Widening containment to the pool parent directory or allowing cross-peer-lead worktree reads (violates session isolation and races with worktree release/reacquisition).

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **No playbook/skill edits:** Do not add exceptions or wording changes to `agents-plugin-wsflow/` playbooks; keep the single `housekeeping` worktree rule intact.
- **Tool catalog/codegen sync:** When adding the optional `strategy` argument to `ws/git.merge`, update MCP tool schema definitions and regenerate `tools_generated.go` (and any tool-catalog golden/contract tests) cleanly.
- **Performance (`performance.md`):** Zero additional file operations on read-only paths; lock file lives in the existing Git admin/common dir; snapshot reads happen once at `wb:panel` write time as today.
- **Cross-platform safety:** Lock implementation and junction/symlink containment checks must build and pass `GOOS=windows go vet ./...` as well as macOS/Linux race tests.

## Prior Art

- Canonical `--git-common-dir` persistent flock with context cancellation: `lockWorktreePool` (`agents-plugin-tool/internal/mcp/worktree_tools.go:348`).
- Per-worktree shared/exclusive release lock: `agents-plugin-tool/internal/wsgit/worktree_lock.go:18,51` and `agents-plugin-tool/internal/mcp/worktree_release_lock.go:24`.
- NUL-delimited path inspection helper: `changedPaths` (`agents-plugin-tool/internal/mcp/git_merge_plan_git.go:204`).
- Lease ownership & session ancestry checks: `agents-plugin-tool/internal/mcp/worktree_lease.go:18,32,96`, `worktree_tools.go:916,956,986`, `session_auth.go:677`.
- Whiteboard fragment and mockup bundle readers with handle/symlink containment: `agents-plugin-tool/internal/wswhiteboard/panel_src.go` and `mockup.go`.

## Phases

### Phase 1: Implement T0 linear docs merge, repo Git transaction lock, and leased worktree panel src snapshot

Implement all three coordinated tooling improvements in `agents-plugin-tool/`:

1. **`ws/git.merge` optional `strategy: "linear_docs"` (`internal/mcp/git_merge.go`, `server_dispatch_git_worktree.go`, MCP schema/codegen):**
   - Accept optional `strategy?: "merge" | "linear_docs"` (default `"merge"`, reject unknown values with a clear validation error).
   - When `strategy == "linear_docs"`:
     - Enforce non-release target branch (refuse `release-boundary` targets such as `main`).
     - Inspect pinned `targetOID..sourceOID` commit list (`rev-list --parents` / per-commit NUL-delimited `diff-tree --no-renames` or `--raw -z`): reject merge commits, reject empty net diff, reject any commit touching any path outside strict `ai-docs/` path-component boundary (including cross-boundary renames, deletions, mode changes, symlinks, and gitlinks).
     - Preserve existing pre-merge checks (`review_watermark`, `expected_source_oid`, `expected_target_oid`, target-checked-out-elsewhere, staged/unmerged index check, non-overlapping dirty-root tolerance).
     - Compute the 3-way merge tree onto `targetOID` (with `merge.directoryRenames=false`, cleanly aborting/restoring index and worktree on conflict without mutating `target`), create a single linear commit with parent `targetOID` and `wsgit.CommitMessage(message)`, fast-forward/advance the target branch and checkout cleanly while preserving non-overlapping dirty files.
     - Safely delete the source branch (`branch -D`) only after confirming the landed tree equals the verified merge tree and the source ref still points to `sourceOID` (advisory on failure).
     - Report the strategy used and landed commit OID in the structured result.

2. **Cooperative repo-wide Git transaction lock (`internal/wsgit/`, `internal/mcp/server_dispatch_git_worktree.go`, `server_dispatch_tickets_playbook.go`, `worktree_tools.go`):**
   - Add a reusable `wsgit` transaction lock keyed by canonical `--git-common-dir` (persistent flock, bounded wait timeout defaulting to 30s, full `context.Context` cancellation).
   - Propagate request `ctx` in `handleGitMerge`, `handleGitCommit`, and `worktree.release` instead of `context.Background()`.
   - Wrap the complete mutating boundaries of `ws/git.commit`, `ws/git.merge`, `ws/tickets.move`, `ws/tickets.close`, `ws/worktree.acquire`, and `ws/worktree.release` under the fixed lock order `repo-git-tx-lock` → `worktree-pool-lock` → `worktree-release-lock`.
   - Ensure lock release on all error/cancellation paths and never hold the lock across external hook re-entry.

3. **`wb:panel src="..."` leased pooled-worktree resolver (`internal/mcp/whiteboard_tools.go`, `internal/wswhiteboard/entries.go`, `panel_src.go`, `mockup.go`):**
   - Introduce an optional source-root resolver hook in `wswhiteboard` (preserving `SourceRoot` fallback for standalone/test callers).
   - In MCP `whiteboard.update`, keep relative paths bound to `rec.Root`; for absolute paths outside `rec.Root`, match against registered pooled worktrees sharing canonical `--git-common-dir`, verify an active lease owned by the caller or a descendant (`sessionStore.isAncestor`), acquire the shared reader lock (`wsgit/worktree_lock.go:51`), revalidate the active lease under the lock, and hold it while `ReadPanelSource` and `CollectMockupBundle` read and snapshot the file/bundle using the pooled worktree as `SourceRoot` + relative path.
   - Keep persisted fragment/bundle snapshot format completely unchanged so rendered panels continue working identically after the source worktree is released.

**Verification:**
- `ws/git.merge` unit/integration tests:
  - Default `strategy` omitted and `"merge"` preserve `--no-ff` merge commit verbatim.
  - `strategy: "linear_docs"` produces 1 linear commit on `target` carrying `title`, `description`, `AI Context`, and `Ticket Updates`; rejects non-`ai-docs/` commits (including add-then-revert), cross-boundary renames, symlinks/gitlinks, merge commits in range, empty net diffs, `release-boundary` targets, stale `expected_*_oid`, and `review_watermark` violations; rolls back cleanly on conflict; tolerates non-overlapping dirty root files; safely cleans up source branch only when verified against `sourceOID`.
- Repo Git transaction lock tests (`-race`):
  - Concurrent `git.commit`, `tickets.move`, `tickets.close`, `git.merge`, `worktree.acquire`, and `worktree.release` against the same clone succeed without `.git/index.lock` errors, cross-staged files, or deadlocks.
  - Request `ctx` cancellation while waiting for the lock aborts cleanly before any filesystem/Git mutation.
- `wb:panel src` pooled-worktree tests (`-race`):
  - Fragment (`.md`, `.svg`, `.html`) and full-HTML mockup bundle snapshots succeed from an actively leased `housekeeping` worktree (own lease and descendant lease), and render cleanly after the worktree is released.
  - Rejects foreign-clone worktrees, unleased/released worktrees, peer-lead worktrees, symlink/junction escapes, and bundle dotfiles/oversized files.
  - Blocks concurrent `worktree.release` until snapshot completes (or rejects cleanly if released before lock acquisition).
- Full affected packages (`go test -race ./internal/wsgit/... ./internal/mcp/... ./internal/wswhiteboard/...`) and `GOOS=windows go vet ./...` PASS.
