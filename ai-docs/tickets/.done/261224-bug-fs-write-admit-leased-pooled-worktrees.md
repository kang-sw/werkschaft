---
title: "리드가 임대한 풀 워크트리 직접 파일 쓰기 허용 및 해제 시 즉시 회수"
related:
  261210-feat-lead-outside-worktree-write-approval: outside-write approval boundary
  261116-feat-ws-subagent-worktree-lease: pooled worktree lease ownership
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 7b7055fc9c17bba4
completed: 2026-12-24
---

# Admit actively-leased pooled worktrees in direct ws/fs.write and ws/fs.edit

## Background

When a hosted lead (or other write-capable session) leases a pooled worktree via `ws/worktree.acquire` and then calls `ws/fs.write` or `ws/fs.edit` (either directly or inside `ws/do`) targeting a file inside that leased checkout, the daemon classifies the target as outside the session's write roots and fires the interactive one-shot approval popup (`Allow ws/fs.write to <target> outside this session's worktree/write roots for this one call only?`).

Root cause confirmed in source (verified at `79c96673f692`):
- Both direct MCP and `ws/do` file mutations route through `callFSWrite` (`agents-plugin-tool/internal/mcp/server_fs_write.go#L58-L162`; direct dispatch at `server_dispatch.go#L605-L613`, `ws/do` inner dispatch at `do_tool.go#L660-L715`), which constructs `wsfs.Files` (`#L99-L108`) using only `{binding.Root, binding.Cwd, CurrentGrants().WriteRoots, ScratchWriteRoot, ScratchBase, Protection}` (plus one-shot `ApprovedOutsideTarget` at `#L143`).
- `ws/worktree.acquire` (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go#L364-L422`, `worktree_tools.go#L466-L506`, `worktree_lease.go#L15-L87`, `worktree_child_leases.go#L26-L129`) mints a separate child `worker_key` bound to the pooled checkout and records `{schema_version, worker_key, parent_key, acquired_at}` in `<adminDir>/ws-worktree-lease.json` plus the in-memory `childWorktreeLeases` registry, without exposing active leases to `callFSWrite`.
- Because the leasing session can already spawn `workdir-write` subagents bound to that exact leased checkout with no interactive prompt, prompting on direct writes does not provide a real security boundary and creates unexpected approval noise during normal workflows (such as editing tickets in `housekeeping` worktrees).

## Decisions

- `(6981)` **Auto-admit actively-leased pooled worktrees in `ws/fs.write` and `ws/fs.edit`:** Automatically admit pooled worktrees actively leased by the calling session across both direct MCP and `ws/do` file mutations, revoking write access immediately when the worktree lease is released or removed.
  - Rejected: Keeping direct `ws/fs.write`/`ws/fs.edit` restricted to the session's base worktree and only adding documentation or error-message guidance — preserves avoidable approval popup friction without adding real security isolation beyond what worktree-bound subagent spawns already permit.
- `(6982)` **Ticket placement & lifecycle:** Standalone T0 `bug` ticket `261224-bug-fs-write-admit-leased-pooled-worktrees` authored on `ticket/261224-fs-write-leased-worktree` and promoted to `ready/` for Home Mac Main merge and parallel dispatch (per Hub Role Boundary; zero overlap with Wave 2 split files).
- `(6983)` **Dynamic per-call resolution on outside-target fallback:** Resolve caller-owned leased pooled worktree roots dynamically per call only when a write target falls outside `{Root, ExtraWriteRoots, ScratchWriteRoot}` (never mutating `agent.grant` / `CurrentGrants().WriteRoots`).
  - Rejected: Mutating `agent.grant` (`CurrentGrants().WriteRoots`) on acquire/release — conflates explicit descendant grants with worktree leases, risks grant-sync drift across failed/out-of-band releases or `agent.revoke`, and adds unnecessary state coupling.
- `(6984)` **Durable on-disk lease verification on the outside-target path:** Verify active lease ownership against the durable `ws-worktree-lease.json` file for the target's pooled checkout (O(1) single-checkout verification; no full-pool directory scan on startup or on ordinary in-root writes).
  - Rejected: Trusting the memory-only `childWorktreeLeases` registry alone — fails to admit still-valid leases after a daemon restart/reload (when the in-memory registry starts empty) and fails to immediately revoke access on the next call after out-of-band lease removal.
- `(6985)` **Exact caller-owned lease filter:** Admit only pooled worktrees whose active durable lease has `parent_key == caller session key` (covering both leads and write-capable delegates that call `ws/worktree.acquire`, without granting unrelated sibling or child sessions; children spawned with `worktree: <path>` already bind that checkout as their own `FileWriteSession.Root`).
  - Rejected: Lead-only admission (needlessly breaks write-capable delegates that legitimately call `worktree.acquire`) and transitive inheritance to unrelated children/siblings (violates least-privilege isolation).
- `(6986)` **Compatibility tier `T0`:** Transparent runtime-only admission fix with no MCP schema, argument, tool name, `/mcp` hello, or store format changes; existing `ws/fs.write` and `ws/fs.edit` descriptions remain project-neutral per `ai-docs/manuals/shipped-surface-boundary.md`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Preserve the existing interactive one-shot outside-write approval boundary (`261210-feat-lead-outside-worktree-write-approval`) for all paths outside `{Root, ExtraWriteRoots, ScratchWriteRoot, caller's actively-leased pooled worktrees}` — including unleased pool checkouts, another session's leased worktrees, and arbitrary external directories.
- Preserve all `wsfs.Files` safety invariants on leased worktree writes: read-only authority refusal, `.git` metadata refusal, canonical symlink-escape containment, and open-parent mutation pinning (`agents-plugin-tool/internal/wsfs/files.go`, `mutation_target.go`). Pass canonical leased checkout roots through the same `classifyWrite`/`writable` boundary check without bypassing `wsfs.Files`.
- Keep `ws/fs.write` and `ws/fs.edit` keyless (do not add a `session_key` argument to direct mutation schemas; writes remain bound to the caller's verified `FileWriteSession`).
- Honor corporate AV (AhnLab V3) hot-path I/O discipline (`ai-docs/manuals/performance.md`): zero extra filesystem I/O for ordinary writes already within `Root`, `ExtraWriteRoots`, or `ScratchWriteRoot`, and O(1) targeted single-checkout lease verification (no full-pool directory scan) when checking outside targets.
- Follow `ai-docs/manuals/testing.md` (unified wait criteria and OS/CI parity static guards) and `ai-docs/manuals/shipped-surface-boundary.md` (keep any error/diagnostic text generic and project-neutral).
- Compatibility (`ai-docs/manuals/release-compatibility.md`): `T0` transparent (old client/new daemon and new client/old daemon require no wire, schema, or store changes; calling session writes to its own actively-leased pooled worktree succeed without an interactive outside-write prompt on the new daemon).

## Prior Decisions

- 261210-feat-lead-outside-worktree-write-approval (2026-12-11, Result): "Files.LexicallyInBoundary lets the mcp classifier skip its filesystem pass for paths under a write root as written; a worktree link leaving the roots stays refused at mutation with zero prompt." — bearing: constrains
- 261116-feat-ws-subagent-worktree-lease (2026-11-30, Result): "worktree_child_leases.go keeps a process-memory registry indexed by acquirer key and conversation; ChildWorktreeNudge confirms tracked entries on disk and evicts stale ones." — bearing: supports
- 987971b67d (2026-12-20, commit): "releaseNow closure with released guard releases admitFileWrite authority once after successful mutation or deferred on error returns, before synchronous Studio notify." — bearing: constrains
- 147c555051 (2026-12-22, commit): "Split-session relative/omitted-base fs.* calls are refused at dispatch before wsfs outside-worktree diagnostics; absolute retry stays preserved." — bearing: constrains
- 883fd63375 (2026-12-22, commit): "Dual-path error diagnostics in wsfs/files.go name session root and cwd without probing .git at diagnostic time." — bearing: constrains
- ef8d724c02 (2026-12-09, commit): "Resolve common directories without spawning Git when .git and commondir suffice, preserving GIT_DIR override discovery and symlink canonicalization." — bearing: supports
- 260924-feat-worktree-list-pool-inspection (2026-09-24, Decisions): "acquire writes the lease file only after the worker key mint succeeds, so the existing failed-mint detach path never leaves a lease behind." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Edits `agents-plugin-tool/internal/mcp/server_fs_write.go`, lease-lookup helper(s) in `internal/mcp`, and test files (`server_fs_write_outside_test.go`, `server_fs_write_test.go`, `do_fs_write_test.go`; optionally `internal/wsfs` if boundary fields change). Disjoint from Wave 2 Batch 1A (`server_fs.go`, `session_state.go`, `implement_resolver.go`) and Batch 1B (`worktree_release.go`, `live_snapshot.go`, `session_migration_stores.go`, `dashboard_page.go`). |
| scope.surface | cross-module | Admission in `internal/mcp` coordinates session identity from `internal/wsagent`, no-spawn Git admin/common-dir resolution from `internal/wsgit`, and write containment in `internal/wsfs`. MCP schemas and wire/store formats are unchanged (T0). |
| scope.new_public_symbol | no | Existing `wsfs.Files.ExtraWriteRoots`, `wsfs.Files.ClassifyWrite`, `wsgit.WorktreeAdminDirNoSpawn`, and `wsgit.WorktreeCommonDirNoSpawn` cover the boundary; no new exported symbol is required. |
| scope.new_type_contract | no | Existing `worktreeLease` (`schema_version: 1`), `wsfs.FileWriteSession`, `wsfs.Files`, and keyless `ws/fs.write`/`ws/fs.edit` schemas remain unchanged (T0). |
| scope.test_surface | existing | `agents-plugin-tool/internal/mcp/server_fs_write_outside_test.go`, `server_fs_write_test.go`, `do_fs_write_test.go`, `worktree_lease_test.go`, `worktree_subagent_lease_test.go`, and `agents-plugin-tool/internal/wsfs/outside_target_test.go`, `extra_roots_test.go` exist at `79c96673f692`. |
| complexity.reuse_points | confirmed | `callFSWrite`/`admitFileWrite` (`server_fs_write.go#L58-L308`), `Files.LexicallyInBoundary`/`ClassifyWrite`/`ExtraWriteRoots` (`wsfs/files.go#L162-L297`), `ownedPoolRoots`/`underAnyPool`/`pathUnder` (`worktree_tools.go#L292-L334`), `wsgit.WorktreeAdminDirNoSpawn`/`WorktreeCommonDirNoSpawn` (`wsgit/worktree_released.go#L35,L204`), `worktreeLease` (`worktree_lease.go#L30-L35`), `childWorktreeLeases.forgetIf` (`worktree_child_leases.go#L106-L113`). |
| complexity.side_effect_risk | high | Automatically admits filesystem writes into caller-owned pooled worktrees without interactive prompts; must preserve `.git`, daemon/credential protection, symlink, read-only, and non-owner isolation. |
| risk.correctness | high | Must cover both `ApproveOutside != nil` leads and `ApproveOutside == nil` write-capable delegates, caller identity resolution across hosted leads and spawned delegates, daemon restart durability, immediate release/remove/out-of-band revocation, Windows path normalization, and TOCTOU safety. |
| risk.fit | moderate | Fits into `server_fs_write.go` outside-target classification and existing no-spawn `wsgit`/`wsfs` helpers without touching Wave 2 split files, but must coordinate with `admitFileWrite`'s `ApproveOutside != nil` gate and durable Werk `binding.Approve`. |
| risk.test | moderate | Existing MCP and `wsfs` harnesses exist (`server_fs_write_outside_test.go`, `do_fs_write_test.go`), needing 9 focused scenarios for direct MCP, `ws/do`, release/remove revocation, restart simulation, fail-closed lease validation, non-pool/forged `.git` rejection, ownership isolation, safety guards, and fast-path zero-I/O/grant checks under `testing.md`. |
| risk.security_or_contract | high | Crosses the outside-worktree write-approval boundary (`261210`); must block forged `.git` admin pointers, sibling/child/cross-session privilege escalation, read-only bypass, symlink escapes, and `CurrentGrants().WriteRoots` mutation while staying T0 transparent. |

## Phases

### Phase 1: Admit caller-owned active pooled worktree leases in ws/fs.write and ws/fs.edit

#### Goals
- Wire dynamic, O(1) caller-owned pooled-worktree lease admission into the shared file-write admission path (`callFSWrite` in `agents-plugin-tool/internal/mcp/server_fs_write.go`, covering both direct MCP and `ws/do` `ws/fs.write`/`ws/fs.edit`):
  - Fast path: targets lexically/canonically within `{binding.Root, CurrentGrants().WriteRoots, ScratchWriteRoot}` execute with zero extra lease lookups or disk I/O (short-circuited before any pool/lease check).
  - Outside-target fallback: when a target would otherwise classify as `WriteTargetOutside`, perform an O(1) single-checkout verification (no full-pool directory scan):
    - Confirm the canonical target resolves under one of the session repo's owned pool roots (`ownedPoolRoots`/`underAnyPool`, excluding `.trash`) and derive its candidate checkout root (`<poolRoot>/<stem>`).
    - Resolve that checkout's Git admin directory without spawning Git (`wsgit.WorktreeAdminDirNoSpawn`) and verify it lies inside the session repo's verified Git common directory (`<WorktreeCommonDirNoSpawn(binding.Root)>/worktrees/...`), rejecting any non-pool directory or forged `.git` file pointing outside the repo's real worktree admin directory.
    - Read and validate `<adminDir>/ws-worktree-lease.json` fail-closed (regular non-symlink file, valid JSON via `worktree_lease.go` / `readWorktreeLeaseFromDir`, `schema_version == worktreeLeaseSchemaVersion`, non-empty `worker_key`, and `parent_key == caller session key`; any read, parse, schema, or ownership mismatch fails closed to `WriteTargetOutside`).
    - If valid, supply that canonical checkout root to `wsfs.Files` (through the same `classifyWrite`/`writable` guards, without mutating `agent.grant` / `CurrentGrants().WriteRoots`) so the write is admitted without calling `ApproveOutside`.
  - Revocation & restart continuity: because admission verifies the live durable `ws-worktree-lease.json` on the outside-target path (and evicts stale in-memory entries via `forgetIf` if `childWorktreeLeases` is consulted as a hint), `worktree.release`, `worktree.remove`, and out-of-band lease deletion immediately revoke admission on the very next call, while valid leases acquired before a daemon restart continue to be admitted cleanly after reload.
  - Scope & safety: applies uniformly to both top-level leads (`ApproveOutside != nil`) and write-capable delegates (`ApproveOutside == nil`) that called `ws/worktree.acquire`; never admits unrelated siblings or child sessions; keeps read-only authority refusal, `.git` metadata refusal, symlink-escape checks, and open-parent mutation pinning fully enforced.

#### Verification
- Add focused unit/integration tests in `internal/mcp` (e.g. `server_fs_write_outside_test.go` / `server_fs_write_test.go` / `do_fs_write_test.go`) and `internal/wsfs` (if `wsfs.Files` boundary fields change) covering:
  1. `worktree.acquire` -> direct `ws/fs.write` and `ws/fs.edit` inside the leased checkout succeed without invoking `ApproveOutside`.
  2. `worktree.acquire` -> `ws/do` `ws.fs_write` and `ws.fs_edit` inside the leased checkout succeed without invoking `ApproveOutside`.
  3. `worktree.release` and `worktree.remove` -> immediate next `ws/fs.write`/`ws/fs.edit` targeting that checkout classifies as `WriteTargetOutside` (prompts interactive lead / refuses non-lead).
  4. Daemon restart simulation (empty in-memory `childWorktreeLeases` with valid durable `ws-worktree-lease.json` on disk) -> direct write inside the caller-owned leased checkout succeeds without invoking `ApproveOutside`.
  5. Fail-closed lease validation: out-of-band `ws-worktree-lease.json` removal, mismatched `parent_key`, malformed JSON, unexpected `schema_version`, empty `worker_key`, or symlinked lease file -> immediate next write classifies as `WriteTargetOutside` even if an in-memory registry entry still existed.
  6. Non-pool & forged `.git` rejection: a non-pool external directory or a directory containing a forged `.git` file (`gitdir: ...`) pointing at a crafted admin dir holding a matching `ws-worktree-lease.json` (outside `<WorktreeCommonDirNoSpawn>/worktrees/`) classifies as `WriteTargetOutside` and never auto-admits.
  7. Ownership isolation: sibling session or unowned/other-session pooled worktree classifies as `WriteTargetOutside`; write-capable delegate that called `worktree.acquire` succeeds on its own leased checkout while its unrelated sibling/child does not.
  8. In-lease safety guards: `.git` metadata write refusal, symlink escaping outside the leased checkout refusal, and read-only session authority refusal remain enforced inside an admitted leased worktree.
  9. Fast-path I/O & grant isolation: ordinary writes inside `Root`, `CurrentGrants().WriteRoots`, or `ScratchWriteRoot` bypass lease lookup with zero lease-file reads, outside-target verification reads only the single candidate checkout (no pool directory scan), and `CurrentGrants().WriteRoots` remains unmodified before/after acquire and write (no `agent.grant` mutation).
- Run `(cd agents-plugin-tool && go test ./internal/mcp ./internal/wsfs ./internal/wsagent)` cleanly.

### Result (1ff837205e) - 2026-12-24

- Direct and nested writes and edits now verify the authenticated connection against one checkout’s durable lease on the outside path. A successful check adds the canonical checkout only to that mutation’s roots. Ordinary approval still runs when required, and reacquisition rechecks the lease. Unowned targets retain the existing outside prompt or delegate refusal.
- The verifier checks the Git common directory and the registration backlink. For untrusted Git pointers and the lease it uses bounded, handle-relative regular-file reads to reject symlinks and file swaps. A copied pointer cannot claim another checkout’s lease. No registry scan or grant mutation is involved.
- T0 in both directions. Old and new callers send the same keyless requests. Old daemons keep the prior prompt. Both versions write the same v1 lease (`internal/mcp/worktree_tools.go:500–501`, `worktree_lease.go:23–35,55–86`). The new reader (`server_fs_write_lease.go:121–138`) reads it unchanged on reopen, including after a restart.
- Twelve new top-level tests passed individually and together. The removal test advances the existing injected clock in `removeWorktree` because dispatch refuses a recently acquired lease. Root, grant and scratch mutations added zero counted lease operations. Each single-pass leased control used 20 verifier-site operations including six opens and no pool scans with one or two checkouts. These are wrapper counts on macOS.
- `go test -timeout 30m ./internal/mcp ./internal/wsfs ./internal/wsagent -json` passed wsfs (101 pass, 1 skip) and wsagent (8,954 pass, 6 skips). MCP exceeded 30 minutes and hit the known process-wide counter failure in `TestCodeModeCatalogVisibilityParityAndMemoryCache` (base reproduction in 261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics). Five isolated retries passed. The full `go test -timeout 60m -parallel 8 ./internal/mcp -json` rerun passed (7,620 pass, 13 skips). The first run logged 36 warning-pattern lines including fixture output. All six matches on retry were passing test names. TestTestwaitRatchet and TestWindowsTestStaticGuards passed without warnings or skips.
- Four large read-only reviewers returned clean receipts for `7382581732..1ff837205e` across correctness, fit, tests, and performance. Fit recorded one minor maintainability issue in `server_fs_write_lease.go:174–186`. Two identical counter calls distinguish the lease-open site from the other metadata opens.
- The correctness reviewer withdrew provisional F1 after the lead accepted a non-blocking limitation for an absorbed submodule with an absolute custom pool outside Git metadata. If its primary gitfile has no `commondir`, `WorktreeCommonDirNoSpawn` cannot establish the trust root. Such a target retains `WriteTargetOutside` and the usual approval or refusal. Metadata under `.git` remains denied. No fallback Git process or inferred trust root was added.
