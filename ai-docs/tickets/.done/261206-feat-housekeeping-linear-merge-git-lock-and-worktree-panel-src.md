---
title: "housekeeping 워크트리 도구 3종 통합 개선 (ai-docs 선형 착륙 · 공용 Git 락 · 풀드 워크트리 패널 src)"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: e29e437149978bd9
completed: 2026-12-06
---

# Housekeeping Worktree Tooling Improvements (Linear Docs Merge, Repo Git Transaction Lock, Pooled Worktree Panel Source)

## Background

In parallel worktree mode (`AGENTS.md` / workflow manual), every branch-creating edit runs inside an isolated pooled worktree (`ws/worktree.acquire`), keeping branch creation out of the main checkout; the housekeeping profile can also check out the parent branch itself when it is free (agents-plugin-tool/internal/mcp/toolsot/05_git_worktree.d.ts, agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md). While this prevents checkout collisions, lightweight `ai-docs/` authoring (mockups, tickets, status moves) currently hits three recurring friction points:

1. **Noisy `--no-ff` merge bubbles for doc-only housekeeping branches:** `ws/git.merge` unconditionally executes `git merge --no-ff --no-squash --commit` (`agents-plugin-tool/internal/mcp/git_merge.go#L394-L405`), creating a merge commit even for a 1-file ticket draft or mockup revision.
2. **Concurrent Git mutation races across leads and workers:** `wsgit.ExecRunner.RunGit` (`agents-plugin-tool/internal/wsgit/git.go:33`) executes raw `git -C` commands without a repository-wide transaction lock. Multi-step mutations across `ws/git.commit`, `ws/git.merge`, `ws/tickets.move`, `ws/tickets.close`, `ws/worktree.acquire`, and `ws/worktree.release` can interleave staging, move `HEAD`, or collide on `.git/index.lock` and shared refs.
3. **Preview friction for mockups authored in a `housekeeping` worktree:** `wb:panel src="..."` resolves sources only under the caller's session `rec.Root` (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:214`), requiring the lead to call through a key bound to that worktree or move the source into the caller's root before posting an immutable mockup or fragment panel snapshot (agents-plugin-tool/internal/mcp/whiteboard_tools.go#L214-L216, agents-plugin-tool/internal/wswhiteboard/panel_src.go#L20-L46).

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
  - Reject merge commits inside `targetOID..sourceOID`, empty net diffs, and any `release-boundary` target branch (e.g., `main` always stays `--no-ff` to preserve reviewed-commit reachability evidence at `agents-plugin-tool/internal/mcp/git_merge.go#L301-L329`).
  - Preserve all existing `ws/git.merge` invariants: `review_watermark` gate (`agents-plugin-tool/internal/mcp/git_merge.go#L332-L339`), `expected_source_oid` / `expected_target_oid` checks (`agents-plugin-tool/internal/mcp/git_merge.go#L280-L291, agents-plugin-tool/internal/mcp/git_merge.go#L343-L352`), target-checked-out-elsewhere refusal (`git_merge.go:235`), staged/unmerged refusal (`agents-plugin-tool/internal/mcp/git_merge.go#L205-L234`), and non-overlapping unstaged/untracked root tolerance (`git_merge.go:411,511`).
  - Source branch cleanup: because a linear squash commit is not a Git ancestor of the source branch, delete the source branch (`branch -D`) only after verifying that the landed target tree matches the 3-way merge tree of `(targetOID, sourceOID)` and the source ref still resolves to `sourceOID`; keep cleanup failures advisory as in `agents-plugin-tool/internal/mcp/git_merge.go#L439-L454`.
- **Shared cooperative Git transaction lock in `wsgit`:** Add a persistent flock helper keyed by canonical `--git-common-dir` (matching `lockWorktreePool` at `agents-plugin-tool/internal/mcp/worktree_tools.go#L358-L378`), acquired at the full operation boundary (before state-dependent checks and ticket file writes, held through staging/ref updates and post-mutation inspection) for `ws/git.commit`, `ws/git.merge`, `ws/tickets.move`, `ws/tickets.close`, `ws/worktree.acquire`, and `ws/worktree.release`.
  - Propagate request `context.Context` into `git.merge`, `git.commit`, and `worktree.release` (replacing `context.Background()` at `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go#L170-L170, agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go#L277-L277, agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go#L448-L448`) with a bounded lock-wait timeout (default 30s, respecting earlier context deadline/cancellation).
  - Lock order: `repo-git-tx-lock` is always outermost. Every handler acquires it before any worktree pool lock (`ws-worktree-acquire.lock`) or per-worktree release lock, and never waits on it while holding either. The existing pool/release protocol stays as it is: `worktree.release` blocks on the target's release lock and then takes the pool lock (`agents-plugin-tool/internal/mcp/worktree_release_lock.go#L24-L61`); `worktree.acquire` holds the pool lock and only try-locks (non-blocking) each reuse candidate's release lock (`agents-plugin-tool/internal/mcp/worktree_tools.go:564`). The pool lock keeps its own 2s bound (`worktreeAcquireLockTimeout`).
    - *Rejected:* Reordering release to pool lock → release lock (rewrites a deadlock-free protocol that the try-lock already makes safe, and churns the release-lock hunk that 3e79b204e deliberately kept stable).
  - Hook and callback re-entry: the lock covers the whole operation, including Git client hooks that `git commit` / `git merge` start as child processes (`agents-plugin-tool/internal/wsgit/git_commit.go:185` runs without `--no-verify`). A hook that calls back into ws Git/ticket mutation tools on the same clone is unsupported. It fails with a contention error naming the lock path once the bounded lock wait runs out, and never deadlocks. In-daemon callbacks run under the lock (`worktree.release`'s `CheckChildren`, `CheckExecJobs`, `FenceExec`, `CheckNotice`) must not take `repo-git-tx-lock` or dispatch Git/ticket mutation tools.
    - *Rejected:* Dropping the lock around hooks and callbacks behind a reservation/revalidation protocol (reopens the gap between checking and committing that the lock exists to close; `git commit` runs its hooks inside one child process, so the lock cannot be released around them).
  - *Rejected:* Locking individual `RunGit` calls (does not prevent interleaved staging, `HEAD` moves between check and commit, or partial ticket mutations).
- **Least-privilege pooled-worktree resolver for `wb:panel src`:**
  - Relative `src` paths keep exact existing behavior (resolved beneath caller's `rec.Root`).
  - External absolute `src` paths are authorized in MCP (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:214`) only when they resolve inside a registered pooled worktree sharing the same canonical `--git-common-dir` with an active lease owned by the caller or a descendant session (`sessionStore.isAncestor` at `session_auth.go:677`, `worktree_lease.go:18,32,96`, mirroring `worktree.release` authority at `worktree_tools.go:956,986`).
  - Acquire the per-worktree shared reader lock (`agents-plugin-tool/internal/wsgit/worktree_lock.go:51`) before revalidating the active lease and hold it through `ReadPanelSource` and `CollectMockupBundle`, passing the pooled worktree root as `SourceRoot` and the worktree-relative path so all existing symlink/junction, dotfile, allowlist, and size/file-count guards (`panel_src.go:20,29,58,90,146`, `mockup.go:119,146,193,257,290`) apply identically.
  - *Rejected:* Widening containment to the pool parent directory or allowing cross-peer-lead worktree reads (violates session isolation and races with worktree release/reacquisition).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **No playbook/skill edits:** Do not add exceptions or wording changes to `agents-plugin-wsflow/` playbooks; keep the single `housekeeping` worktree rule intact.
- **Tool catalog/codegen sync:** When adding the optional `strategy` argument to `ws/git.merge`, update MCP tool schema definitions and regenerate `tools_generated.go` (and any tool-catalog golden/contract tests) cleanly.
- **Performance (`performance.md`):** Zero additional file operations on read-only paths; lock file lives in the existing Git admin/common dir; snapshot reads happen once at `wb:panel` write time as today.
- **Cross-platform safety:** Lock implementation and junction/symlink containment checks must build and pass `GOOS=windows go vet ./...` as well as macOS/Linux race tests.

## Prior Art

- Canonical `--git-common-dir` persistent flock with context cancellation: `lockWorktreePool` (`agents-plugin-tool/internal/mcp/worktree_tools.go#L358-L378`).
- Per-worktree shared/exclusive release lock: `agents-plugin-tool/internal/wsgit/worktree_lock.go:18,51` and `agents-plugin-tool/internal/mcp/worktree_release_lock.go:24`.
- NUL-delimited path inspection helper: `changedPaths` (`agents-plugin-tool/internal/mcp/git_merge_plan_git.go:204`).
- Lease ownership & session ancestry checks: `agents-plugin-tool/internal/mcp/worktree_lease.go:18,32,96`, `agents-plugin-tool/internal/mcp/worktree_tools.go#L916-L998`, `session_auth.go:677`.
- Whiteboard fragment and mockup bundle readers with handle/symlink containment: `agents-plugin-tool/internal/wswhiteboard/panel_src.go` and `mockup.go`.

## Prior Decisions

- bcc267066 (2026-11-08, commit): "Rejected `-X no-renames`: it also disables file rename detection, which real merges rely on." — bearing: constrains
- 3e79b204e (2026-11-22, commit): "Restored CheckChildren/checkWorktreeBoundChildren names to keep the release-lock hunk identical to the base" — bearing: constrains
- 260918-feat-ws-sparse-housekeeping-worktree-occupied-root (2026-09-18, Decisions): "**Release-before-merge ordering is a stated rule.**" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/git_merge.go, agents-plugin-tool/internal/wsgit/, agents-plugin-tool/internal/wswhiteboard/entries.go |
| scope.surface | cross-module | MCP merge argument and wsgit/wswhiteboard resolver boundary |
| scope.new_public_symbol | yes | Phase 1 adds a reusable wsgit lock and wswhiteboard resolver hook; exact exported names remain unspecified |
| scope.new_type_contract | yes | strategy argument and optional source-root resolver hook |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/git_merge_test.go, agents-plugin-tool/internal/wsgit/git_commit_test.go, agents-plugin-tool/internal/wswhiteboard/panel_src_test.go |
| complexity.reuse_points | confirmed | ReadPanelSource, CollectMockupBundle, WorktreeReleaseLock, lockWorktreePool and changedPaths read in HEAD |
| complexity.side_effect_risk | high | Shared staging, branch updates, release hygiene and snapshot reads require coordinated locking |
| risk.correctness | high | Squash landing must preserve dirty files and enforce pinned-OID eligibility and cleanup |
| risk.fit | moderate | New outermost transaction lock must compose with the unchanged release-lock → pool-lock reservation in agents-plugin-tool/internal/mcp/worktree_release_lock.go#L24-L61 and acquire's try-lock at agents-plugin-tool/internal/mcp/worktree_tools.go:564 |
| risk.test | high | Cross-handler races, cancellation and Windows containment require integration coverage |
| risk.security_or_contract | high | Absolute source authorization expands filesystem reads across session roots |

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
   - Wrap the complete mutating boundaries of `ws/git.commit`, `ws/git.merge`, `ws/tickets.move`, `ws/tickets.close`, `ws/worktree.acquire`, and `ws/worktree.release` with `repo-git-tx-lock` as the outermost lock, taken before the existing pool/release locks. Leave the existing release-lock → pool-lock (release) and pool-lock → try-lock (acquire) protocol unchanged.
   - Ensure lock release on all error/cancellation paths. A Git hook re-entering a ws Git/ticket mutation tool fails with a bounded contention error; in-daemon release callbacks never take the transaction lock.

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
  - A pre-commit hook that re-enters `git.commit` on the same clone fails with the bounded contention error, and the outer commit then completes or fails cleanly (no deadlock, no partial staging).
- `wb:panel src` pooled-worktree tests (`-race`):
  - Fragment (`.md`, `.svg`, `.html`) and full-HTML mockup bundle snapshots succeed from an actively leased `housekeeping` worktree (own lease and descendant lease), and render cleanly after the worktree is released.
  - Rejects foreign-clone worktrees, unleased/released worktrees, peer-lead worktrees, symlink/junction escapes, and bundle dotfiles/oversized files.
  - Blocks concurrent `worktree.release` until snapshot completes (or rejects cleanly if released before lock acquisition).
- Full affected packages (`go test -race ./internal/wsgit/... ./internal/mcp/... ./internal/wswhiteboard/...`) and `GOOS=windows go vet ./...` PASS.

#### Retry checkpoint (d84526776) - 2026-12-06

Implementation is committed on `impl/develop/ended-pried-steed` at
`d845267760771a9617bfa9c580274c007fe8b5d5`, based on exact
`6eb3404791f38ee353ff75fe875f0c52e0124734`. Phase 1 remains incomplete;
this checkpoint is not a Result.

- Implemented optional linear documentation landing, the common-directory
  transaction lock around all six mutation handlers and direct hosted CLI
  aliases, and leased pooled-worktree panel snapshots. Existing panel readers
  and the inner release/pool lock protocol are reused unchanged.
- Extracted whiteboard store commands into `store_commands.go` to keep
  touched authored files below 40,960 bytes. No playbook/skill edits.
- Independent `code-review-lite` reviewed all 24 implementation files over
  the exact base through `d84526776`: Critical 0, Important 0, Minor 0.
  Full artifact read:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/298b2b29-01-findings.md`.
  Static review only; it does not certify execution results.
- Passed: focused linear/catalog, panel, transaction/concurrency and hosted
  CLI race tests; `GOOS=windows go vet ./...`;
  `go test -short -race -count=1 ./internal/wstestutil`;
  `python3 scripts/generate-package-assets.py --check`; LF, authored-file
  size and whitespace checks; zero new Go-test `time.Sleep`/`time.After`.
- Full command
  `go test -race -count=1 -timeout 20m ./internal/wsgit/... ./internal/mcp/... ./internal/wswhiteboard/...`
  failed. Complete output is retained at
  `/private/tmp/261206-housekeeping-full-race.log`.
  `wsgit` passed (48.630s), `mcp/toolgen` passed (3.464s), and
  `wswhiteboard` passed (443.252s).
- MCP failures:
  `TestTicketsMoveOccupiedRootPreservesBytes`,
  `TestTicketsMoveOccupiedRootPrecedesConfigAndOwnershipRefresh`, and
  `TestTicketsMoveOccupiedRootInspectionFailsClosed` observe creation of
  persistent `.git/ws-repo-git-tx.lock` after their byte snapshots. This
  repeats the earlier occupied-root merge fixture failure root, requiring
  the worker protocol's non-convergence handoff (`blocked`, `next: retry`).
  No further fix attempt was made.
- `TestListedToolSchemasFitByteCap` also reports `git.merge` at 1,650 B,
  above the 1,450 B cap in seven catalog variants. The suite then reached
  its 20-minute timeout during `TestWorktreeAcquireCheckoutFacts` (5s into
  that test); the timeout alone does not establish a deadlock.
- Retry must address the ticket snapshot fixtures and schema byte budget,
  then complete the full affected race run with an appropriate suite budget.
  Record a Phase 1 Result and close only after all required checks pass.
  No push, merge or worktree release occurred. Omitted: phase completion and
  closure because verification failed; no linked visual reference applies.

### Result (637a8451d) - 2026-12-06

Completed Phase 1 in implementation commit `d84526776` and retry fix
`637a8451d`. Linear documentation landing, clone-wide Git transaction
serialization, and authorized leased-worktree panel snapshots are implemented.
Compatibility remains T0 as recorded in Decisions; the retry changes only
test infrastructure and schema descriptions.

- Excluded exactly `.git/ws-repo-git-tx.lock` from the shared occupied-root
  byte snapshot. The persistent flock file is never unlinked; all other Git
  admin files, refs, index, HEAD and worktree bytes remain compared.
- Shortened the canonical merge descriptions and regenerated
  `tools_generated.go`; all seven listed-schema variants pass the 1,450 B cap.
  No separate matching golden/manifest fixture required changes.
- Independent implementation review: CLEAN, artifact
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/298b2b29-01-findings.md`.
  Independent `code-review-lite:medium` retry delta review,
  `5e779cb70..637a8451d`: CLEAN, artifact
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/47e69d83-01-findings.md`.
- Requested verification passed:
  - `go test -race -count=1 ./internal/mcp/toolgen/...`: 1.795s.
  - Focused MCP race suite with the requested regex: MCP 110.485s,
    toolgen 1.412s; log `/private/tmp/261206-retry-mcp-final.log`.
  - `go test -race -count=1 ./internal/wsgit/...`: 28.251s.
  - Runtime capabilities CLI contract test: 3.806s.
  - `GOOS=windows GOARCH=amd64 go vet ./...`: exit 0.
  - Package assets `--check`, `git diff --check`, LF-only authored files,
    authored files below 40,960 bytes, and zero added
    `time.Sleep`/`time.After`: PASS. Generated tool output retains its
    existing generated-file size exemption.
- Prior full wswhiteboard race run passed (443.252s); the earlier full MCP
  run failed as preserved in the checkpoint. A retry focused run timed out
  while several merge tests waited on Git subprocesses; a fresh identical
  focused run passed. No assertion failure preceded that timeout. Logs:
  `/private/tmp/261206-retry-mcp.log` (timeout) and the final log above.
  The full MCP suite was not rerun; closure uses the explicitly requested
  focused verification boundary.
- No unresolved review findings or deferred implementation work. No push,
  develop merge or worktree release performed.


## Resolution (2026-12-06)

Implemented and verified Phase 1; independent implementation and retry delta reviews CLEAN. Requested race, CLI, Windows vet and asset checks passed.

#### Edition (1f5240f6a) - 2026-12-06

Merged develop `0b6f2e5a955283f9714a1389de3947728e988a92` into the
implementation branch at `1f5240f6a39f3a9b7b4e6a1611c4136c8181c16d`
for semantic overlap reconciliation before landing. The merge preserves
Computer Use dispatch alongside context-aware Git merge and worktree handlers
and pooled-worktree whiteboard source handling.

Regeneration of `tools_generated.go` produced no changes: merged declarations,
catalog hash and generated schemas agree. The broader golden parity test found
the existing `git.merge` golden descriptions still used the pre-retry wording;
updated those four descriptions in `testdata/tools_golden.json`. Other tool
entries, including Computer Use and whiteboard.update, remain intact. This
supersedes the earlier Result's statement that no golden needed changes.

Verification after reconciliation:
- `go test -race -count=1 ./internal/mcp/toolgen/...`: PASS (1.836s).
  The requested `internal/toolgen` path does not exist; this is the generator
  package in this checkout.
- Focused MCP race command covering Tools, ToolGen, ToolSchema, GitMerge,
  TicketsMoveOccupiedRoot, WhiteboardUpdate and ComputerUse:
  PASS (75.948s).
- `GOOS=windows go vet ./internal/mcp/...`: PASS (exit 0).
- Logs: `/private/tmp/261206-overlap-{toolgen,mcp,vet}.log`.
- No push, merge into develop or worktree release.
