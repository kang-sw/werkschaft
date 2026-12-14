---
title: "티켓 인덱스 로컬 갱신 시 packed-refs.lock 일시 경합 재시도 및 잔류 잠금 진단 추가"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 369491a2d3bb5cc3
completed: 2026-12-14
---

# Retry Transient `packed-refs.lock` Contention and Diagnose Stale Locks in Ticket Index Refresh

## Background

During multi-agent workflows with concurrent Git operations and worktree housekeeping, local ticket-index operations (`tickets.move`, `tickets.acquire`, `tickets.query` / `indexPiggyback` at `agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:379` -> `agents-plugin-tool/internal/mcp/ticket_index.go:152-153`) can encounter transient or stale Git `packed-refs.lock` errors.

Verified gaps on `develop` (`77def82db968`):
1. **Remote push retries exist, local lock retries do not:** `wsindex.pushCAS` (`agents-plugin-tool/internal/wsindex/remote.go:141-195`) classifies remote lock/CAS phrases (`"cannot lock ref"`, `"failed to lock"`, etc.) as `pushLost` so `Client.Write` (`client.go:531-619`) / `Client.Create` (`client.go:781-817`) retry up to `DefaultMaxAttempts = 5`. By contrast, local `casRef` (`agents-plugin-tool/internal/wsindex/store.go:81-110`) uses `isRefLockMiss(gitErr.Stderr)`:
   - When Git reports `"cannot lock ref"` due to `packed-refs.lock` contention, `isRefLockMiss` misclassifies it as a CAS ref-tip mismatch (`(false, nil)`), causing `reconcile` (`client.go:244-297`) to spin `maxLocalCASAttempts` times with **zero backoff delay** and fail with the misleading message `"update ticket-index cache: local compare-and-swap kept losing"`, hiding `packed-refs.lock`.
   - When `git update-ref` or `git fetch` (`fetchTip` in `remote.go:70-99`) fails on `packed-refs.lock` without matching `isRefLockMiss`, there is **no bounded retry with backoff** and **no stale-lock diagnostic** (`sweepStaleFetchLocks` at `remote.go:105-122` only handles `fetchTempPrefix`).
2. **Existing safe diagnostic pattern:** `agents-plugin-tool/internal/wsgit/index_lock.go:14-42` (`diagnoseIndexLock`) stats `<git-path>/index.lock`, reports the lock path and `age=...`, and instructs the user to verify no live Git process is running before removing it manually (`"it was not removed automatically"`), strictly avoiding unsafe automatic deletion of Git-owned lock files.

## Decisions

- **`(3854)=a` (confirmed 2026-12-14):** Fix the ticket-index `packed-refs.lock` handling as a formal bug ticket (alongside the separate sibling bug ticket `261214-bug-reattach-premature-child-turn-done` for daemon restart child turn-done recovery; keep the read-only merge-simulation block unchanged as an intentional security policy):
  - **Distinguish `packed-refs.lock` contention from CAS tip mismatch:** Do not misclassify `packed-refs.lock` failures as CAS ref-tip losses that spin without backoff and hide the real lock error.
  - **Bounded retry with backoff on transient `packed-refs.lock`:** Retry local ticket-index `update-ref` (`casRef`) and `fetchTip` operations with short bounded backoff when Git fails due to `packed-refs.lock` contention (respecting `ctx.Done()`).
  - **Stale-lock diagnostic without automatic deletion:** If `packed-refs.lock` persists after bounded retries, inspect the actual Git common-dir `packed-refs.lock` path (matching `wsgit/index_lock.go`'s `diagnoseIndexLock` pattern), report its path and age (when present), and state clearly that it was **not** removed automatically and may be removed manually once no live Git process is running.
- **Compatibility tier:** **T0 (transparent).**
  - Local retry/backoff and richer diagnostic error text inside `internal/wsindex/` (and optional shared helper in `internal/wsgit/`). Zero changes to ticket-index Git ref layout, blob format, MCP tool schemas/arguments, `/mcp` hello, or config manifests.
- **Rejected:**
  - Automatically deleting `packed-refs.lock` from `wsindex` — unsafe because an active concurrent Git process (e.g., `git gc`, `git fetch`, or another worktree command) may legitimately own the lock and auto-deletion can corrupt refs.
  - Leaving local `packed-refs.lock` errors unretried or masked behind `"local compare-and-swap kept losing"` — causes avoidable multi-agent ticket-move/index failures and hides stale locks left by crashed processes.
  - Bundling `wsindex` lock handling into the unrelated `internal/wsagent` reattach ticket — keeping packages separate keeps both fixes surgical and independently reviewable.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Never auto-delete Git-owned `packed-refs.lock`:** Only retry with bounded backoff and diagnose; never unlink `packed-refs.lock` automatically (unlike `wsindex`-owned temp refs in `sweepStaleFetchLocks`).
- **Worktree-safe lock path resolution:** Resolve `packed-refs.lock` in the Git **common** directory (`git rev-parse --git-common-dir` or equivalent helper) because linked worktrees share `packed-refs` in the common `.git` directory rather than per-worktree `.git/worktrees/<name>/`.
- **Zero extra I/O on the happy path (`ai-docs/manuals/performance.md`):** Only inspect/stat `packed-refs.lock` on the error path after retries exhaust — never add extra `stat` or `git rev-parse` calls when `update-ref` / `fetch` succeeds.
- **Deterministic tests (`ai-docs/manuals/testing.md`):** Inject configurable backoff/sleep or fake clock/runner hooks in unit tests so tests verify retry counts, backoff, cancellation, and stale-lock diagnostics quickly without real sleeps or new timer debt.
- **Remote test execution:** Run Go builds and `-race` tests on `w5090` via `ws/exec.locked(profile: "w5090", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with `export PATH="$HOME/sdk/go/bin:$PATH"; GOMAXPROCS=8` and `go test -p 2 -parallel 4`.

## Prior Art

- `agents-plugin-tool/internal/wsindex/store.go:81-110` (`casRef`, `isRefLockMiss`).
- `agents-plugin-tool/internal/wsindex/client.go:244-298,531-619` (`reconcile`, `Write`, `Create`).
- `agents-plugin-tool/internal/wsindex/remote.go:70-122,141-195` (`fetchTip`, `sweepStaleFetchLocks`, `pushCAS`).
- `agents-plugin-tool/internal/wsgit/index_lock.go:14-42` (`diagnoseIndexLock` stale-lock reporting pattern).
- `agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:379` & `agents-plugin-tool/internal/mcp/ticket_index.go:130-161` (`indexPiggyback` error surfacing).

## Prior Decisions

- c6eb9897bc (2026-12-13, commit): "Zero added file I/O on clean commits; no auto-deletion of index.lock; preserves T0 compatibility." — bearing: constrains
- 260924-feat-origin-ticket-ownership-index (2026-09-24, Decisions): "**Storage.** One ref under a protocol-named, versioned namespace: `refs/<ns>/v1/...`. - The name is not derived from any distribution identity such as the marketplace, repo, or user name. - Uniqueness" — bearing: constrains
- 260924-bug-ticket-index-read-timeout-below-ssh-roundtrip (2026-09-24, Decisions): "**One review-track resolution (C6).** When the local `refs/remotes/origin/HEAD` is missing, paths that already go online (every index write, acquire, init) resolve origin's default branch with the sam" — bearing: supports
- 261208-feat-wsledger-sigcache-persistence-poll-backoff-and-wsindex-lock (2026-12-08, Decisions): "**`wsindex` Safe Scratch-Ref & Stale `.lock` Cleanup (`wsindex/remote.go:67-95`, `client.go`):** - Register `defer` cleanup of `temp` (`refs/ticket-index-larkspur-local/v1/fetch/<hex>`) **before** `c." — bearing: constrains
- e56f72e32c (2026-12-08, commit): "Eliminate CheckAll duplicate poller checks and perform throttling before opening ledgers; retry state remains in memory with nonce and cross-process SyncedAt reset." — bearing: supports
- 261214-feat-review-workflow-two-cursor-and-cleanup (2026-12-14, Decisions): "**(2880)=a — 2-cursor ledger model (`claimed` on sweep start + `pass` slice close):** - Separate the **trigger/partition cursor (`ClaimedHead`)** from the **release-safety frontier (`EffectiveFrontier" — bearing: supports
- 03d97dd2f6 (2026-12-14, commit): "Inner (CallBudget present) paths bypass the direct bounding helpers entirely (TruncateDiffResult, FormatJSONBounded/FormatTextBounded, boundedUserCommands, wsweb MaxOutputBytes default) and size-check" — bearing: supports
- 261206-feat-housekeeping-linear-merge-git-lock-and-worktree-panel-src (2026-12-06, Result): "Excluded exactly `.git/ws-repo-git-tx.lock` from the shared occupied-root byte snapshot. The persistent flock file is never unlinked; all other Git admin files, refs, index, HEAD and worktree bytes re" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsindex/store.go`, `client.go`, `remote.go` (optional `internal/wsgit/index_lock.go`, `internal/mcp/` tests) |
| scope.surface | internal | internal retry/backoff and error diagnostics inside `internal/wsindex/` (optional `internal/wsgit/` helper) propagated via `ticket_index.go:152-153`; zero MCP schema or ref format changes |
| scope.new_public_symbol | unknown | no external or MCP symbols; optional shared helper in `internal/wsgit/` would export a package symbol while paralleling inside `internal/wsindex/` adds none |
| scope.new_type_contract | no | no new wire, ref, blob, or public type contracts; T0 transparent per `## Decisions` |
| scope.test_surface | existing | extends existing suites in `agents-plugin-tool/internal/wsindex/` (e.g. `remote_test.go`), optionally `internal/wsgit/diagnostics_test.go` and `internal/mcp/ticket_index_view_test.go` |
| complexity.reuse_points | confirmed | `wsindex.Client.commonDir` resolved in `Open` (`client.go:79-83`), `Options.Now` / `Runner` hooks (`client.go:31-32,46-47`), and `wsgit.diagnoseIndexLock` (`wsgit/index_lock.go:14-42`) |
| complexity.side_effect_risk | moderate | must preserve true CAS tip mismatches, respect `ctx.Done()`, never unlink Git-owned `packed-refs.lock`, and add zero happy-path I/O |
| risk.correctness | high | `isRefLockMiss` (`store.go:103-110`) stderr classification must separate `packed-refs.lock` contention from CAS tip loss and report worktree-safe `commonDir` lock diagnostics |
| risk.fit | low | parallels `wsgit/index_lock.go:14-42` diagnostic wording and `wsindex.Options` test hooks (`client.go:30-39`) |
| risk.test | moderate | requires deterministic injected backoff/clock hooks for transient retry, exhausted stale-lock diagnostics across normal and linked worktrees, CAS mismatch preservation, and `ctx` cancellation without real sleeps |
| risk.security_or_contract | moderate | must never auto-delete Git-owned `packed-refs.lock` while preserving T0 compatibility and zero extra I/O on the happy path |

## Phases

### Phase 1: Bounded `packed-refs.lock` Backoff Retry and Stale-Lock Diagnostic in `wsindex`

**Goal:** Recover automatically from brief `packed-refs.lock` contention during local ticket-index `update-ref` and `fetch` operations, stop misreporting `packed-refs.lock` as a CAS tip loss, and emit a clear worktree-aware stale-lock diagnostic (without auto-deletion) when a lock persists.

**Scope:**
1. **`packed-refs.lock` classification & bounded retry (`agents-plugin-tool/internal/wsindex/store.go`, `client.go`, `remote.go`):**
   - Detect `packed-refs.lock` contention in Git stderr separately from true CAS ref-tip mismatches (`isRefLockMiss` must not swallow `packed-refs.lock` into `(false, nil)` CAS loss).
   - Add a bounded retry loop with short backoff (respecting `ctx.Done()`, injectable wait/backoff for deterministic unit tests) around `packed-refs.lock` failures in local `casRef` (`git update-ref`) and `fetchTip` (`git fetch`), leaving happy-path execution with zero extra Git calls or file stats.
2. **Stale `packed-refs.lock` diagnostic (`agents-plugin-tool/internal/wsindex/`, reusing/paralleling `agents-plugin-tool/internal/wsgit/index_lock.go`):**
   - On exhausted `packed-refs.lock` retries, resolve the common Git dir (`packed-refs.lock`), stat it if present, and wrap the error with the lock path, observed age, and explicit guidance that it was not removed automatically and should be removed manually only after verifying no live Git process is running.
   - Verify the enriched error propagates cleanly through `ticket_index.go:152-153` (`indexPiggyback`) without truncation or masking as `"local compare-and-swap kept losing"`.
3. **Unit tests (`agents-plugin-tool/internal/wsindex/`, `internal/wsgit/` if shared helper added, `internal/mcp/` if piggyback assertion added):**
   - Test transient `packed-refs.lock` cleared during bounded retries succeeds cleanly on both `casRef` and `fetchTip`.
   - Test persistent `packed-refs.lock` (in both a normal repo and a linked worktree sharing the common `.git` dir) exhausts bounded retries, does **not** return `"local compare-and-swap kept losing"`, does **not** delete `packed-refs.lock`, and includes the lock path, age, and manual-recovery guidance.
   - Test true CAS ref-tip mismatch still returns `(false, nil)` and reconciles normally.
   - Test `ctx` cancellation during retry backoff exits promptly.
4. **Verification:**
   - Run `go test -race -p 2 -parallel 4 ./internal/wsindex/... ./internal/wsgit/...` and targeted `./internal/mcp -run 'TicketsMove|Piggyback|TicketsAcquire|IndexInit|MoveCloseGuard'` + `go vet` on `w5090` via `ws/exec.locked` with explicit `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`.
   - Record `### Result` and report `next: merge`.

### Result (bb6cbdd346) - 2026-12-14

- **Landed (e0dd64b368, spine):** new `internal/wsindex/packed_refs_lock.go` — `isPackedRefsLock` (GitError stderr contains `packed-refs.lock`), `packedRefsLockBackoff` (50/100/200ms → 4 attempts; Git already waits `core.packedRefsTimeout` per attempt), ctx-aware `waitCtx` behind the unexported test hook `Client.wait`, `retryPackedRefsLock`, and `diagnosePackedRefsLock`. The diagnostic stats only `<commonDir>/packed-refs.lock` after retries are exhausted and reports the path, age, and attempt count. It states the lock "was not removed automatically" and never unlinks it. `casRef` checks `isPackedRefsLock` before `isRefLockMiss`, so a lock failure no longer reads as a CAS miss. `fetchTip` retries the fetch and, on an exhausted lock, returns the diagnostic directly, without ls-remote classification. In `Write`, an exhausted lock from `sync` is a hard error: there is no absence caching and no `WriteUnreachable` pending queue, so `indexPiggyback` prints the diagnostic instead of the offline warning or "kept losing".
- **Tests (bb6cbdd346):** `packed_refs_lock_test.go` adds 8 `TestPackedRefsLock*` cases. They cover transient retries on casRef and fetchTip, a persistent lock in a normal repo and a linked worktree (diagnostic names the common `.git` path; lock is not deleted; no "kept losing"), real-git delete classification (git 2.50.1, `core.packedRefsTimeout=0`), a true tip mismatch still returning `(false, nil)` with no waits, ctx cancellation during backoff, and Submit propagation (error, no pending entry). There are no real sleeps; the testwait ratchet passed with 0 new violations.
- **Verification:** `go vet ./internal/wsindex/... ./internal/wsgit/... ./internal/mcp/` passed. `go test -race -count=1 -p 2 -parallel 4 ./internal/wsindex/... ./internal/wsgit/...` gave ok/ok. `go test -race ... ./internal/mcp -run 'TicketsMove|Piggyback|TicketsAcquire|IndexInit|MoveCloseGuard'` gave ok. These ran locally under `ws/exec.locked` because the `w5090` remote profile is not configured in this environment.
- **Review (lite):** correctness was clean with 2 Minor notes. (1) A remote-side stderr that mentions `packed-refs.lock` would be treated as a local fault on fetch. (2) `Read` and `Check` discard sync errors, so on those paths an exhausted lock shows only as a stale view; this is pre-existing and outside Write scope. The performance review was clean.
