---
title: "원격 exec.locked 빈 sync_dirs 무음 실행 방지 및 동기화 생략 경고"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c032dea3741dc8cc
sage-review-completeness-reviewed: c032dea3741dc8cc
completed: 2026-12-14
---

# Fail-Closed Guard for Explicit `sync_mode` with Empty `sync_dirs` and Implicit Empty-Sync Notice

## Background

During `v0.55.8` pre-cut validation on `w5090`, `ship-handler` acquired a reused pooled worktree (`ascend-exhaust-enactment`, `reused: true`) and invoked `ws/exec.locked(profile: "w5090", sync_mode: "incremental", cwd: "agents-plugin-tool", ...)` omitting `sync_dirs`. Because `sync_dirs` was omitted, every layer (MCP `lockedLaunchSpec`, `execjob`, `ws-mcp lock`, `prepareLockRemote`, and `wslockremote` tar `PushSync`) treated the empty directory list as a legal no-op: zero files were transferred and zero per-directory delete diffs ran. Meanwhile, `WorktreeKey` derives from the pooled worktree's stable basename and absolute path, and remote incremental directories survive across leases until TTL prune (`prune_ttl_hours` default 168h). As a result, the remote job silently built and tested stale files from a previous lease (72 frontend bundles instead of 74) with no error and no warning.

The root cause is that omitting `sync_dirs` performs an empty no-op sync even when the caller explicitly requested a sync mode (`incremental` or `ephemeral`), and provides no diagnostic notice when `sync_mode` is omitted on a remote run that reuses an existing remote workspace.

## Decisions

- `(3830)=a` (confirmed 2026-12-14):
  1. When `sync_mode` (`incremental` or `ephemeral`) is explicitly provided on a remote `run`-mode `ws/exec.locked` (or `ws-mcp lock --sync-mode`) call while `sync_dirs` / `--sync` is omitted or empty, **reject the call with an actionable validation error** before lock acquisition or remote execution (explaining that explicit `sync_mode` requires at least one `sync_dirs` entry and that empty `sync_dirs` would sync nothing against potentially stale remote workspace state).
  2. When `sync_mode` is omitted and `sync_dirs` is omitted/empty on a remote `run`-mode call, **continue accepting the call** for backward compatibility with slot-governance-only callers, and emit a **prominent diagnostic notice** stating that no directories are synced and the existing remote workspace is reused as-is.
- `(3831)=a` (confirmed 2026-12-14): **Compatibility tier & target branch** — land on `develop` (`0.55.x` patch) under an explicit Owner bug-fix exception rather than isolating on `track/0.56`.
  - The implicit-empty-sync diagnostic notice is T0 additive (old binaries ignore or omit it with no data impact).
  - Strictly rejecting explicit `sync_mode` with omitted/empty `sync_dirs` tightens argument validation at entry points (`agents-plugin-tool/internal/mcp/server_exec_locked.go` and `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_options.go`) with zero on-disk format or worker wire-protocol change; under `ai-docs/manuals/release-compatibility.md` (`:65, :83-88, :93-97`) tightening validation without an alias normally grades as T3, so this ships on `develop` via explicit Owner bug-fix exception because `agents-plugin-wsflow/rsrc/exec-locked-setup.md` never documented empty `sync_dirs` with explicit `sync_mode` as supported and zero live callers use that shape.
- `(3832)=ok` (confirmed 2026-12-14): Enforce the explicit `sync_mode` + empty `sync_dirs` refusal at **both** `lockedLaunchSpec` (`agents-plugin-tool/internal/mcp/server_exec_locked.go`) and `prepareLockRemote` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_options.go`), leaving worker-side `ValidateStart` unchanged. This yields synchronous agent-facing errors before lock acquisition and preserves CLI `ws-mcp lock` parity without introducing wire-protocol refusals for older controllers. Update affected permissive test fixtures (`cmd/ws-mcp/lock_remote_controller_protocol_test.go`, and `internal/execjob/hosted_lock_remote_test.go` if `execjob` mirrors the check).
- `(3833)=ok` (confirmed 2026-12-14): Ticket workflow — drafted in `todo/`, settled via Open Decision Queue, and promoted to `ready/` through `ticket-handler`.
- `(3842)=a` (confirmed 2026-12-14, canonical whiteboard ID replacing draft queue ID `(3835)`): **Implicit empty-sync notice delivery contract** — Full `execjob` `LockNotice` persistence/merge + async `[ws exec]` completion notice + CLI `opts.Stderr`.
  - Populate the implicit empty-sync diagnostic notice at launch on remote `LockSpec` / `HostedJobRow` in `agents-plugin-tool/internal/execjob/hosted_lock.go` when a remote `run`-mode call omits both `sync_mode` and `sync_dirs` (instead of unconditionally clearing `spec.Notice = ""` for all remote profiles; calls with non-empty `sync_dirs` or `mode: "hold"` keep an empty launch notice).
  - Merge/preserve stored launch-time `LockNotice` alongside runtime worker wake notices (`p.Notice(domain)` / `notices.Notice(domain)`) across `lockView` (`agents-plugin-tool/internal/execjob/hosted_lock.go`), `summaryLockView` (`agents-plugin-tool/internal/execjob/hosted_lock_hud.go`, updating `TestHostedSummaryLockFieldsUseCachedStatus` in `agents-plugin-tool/internal/execjob/hosted_lock_hud_test.go:52-63`), and terminal settlement (`settleLockOutcomeLocked` in `agents-plugin-tool/internal/execjob/hosted_lock_outcome.go`).
  - Render `lock_notice:` in async `[ws exec]` completion notifications (`noticeText` in `agents-plugin-tool/internal/execjob/hosted_notice.go`) whenever `row.LockNotice != ""`, matching `formatHostedLock` (`agents-plugin-tool/internal/mcp/server_exec_locked.go:229-231`).
  - Emit the implicit empty-sync diagnostic notice to `opts.Stderr` in `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller.go` for standalone CLI `ws-mcp lock` parity.
  - Compatibility tier remains T0 additive (`LockNotice` field/column and `lock_notice:` reply line already exist; old binaries ignore or omit it with no wire-protocol or on-disk data break).
- **Documentation sync** (announced from design & completeness review, confirmed 2026-12-14 alongside `(3830)=a` / `(3842)=a`): Update `agents-plugin-wsflow/rsrc/exec-locked-setup.md` (`## Call Contract`, lines 10–11) in Phase 1.3 to document that explicit `sync_mode` requires non-empty `sync_dirs` and that omitting both reuses the existing remote workspace as-is with a diagnostic notice (consequence of `(3830)=a` and `AGENTS.md` drifted-doc rule).
- `Rejected:`
  - Defaulting omitted `sync_dirs` to `["."]` — would silently multiply sync volume and change semantics across large repositories.
  - Rejecting all empty-`sync_dirs` remote `exec.locked` runs regardless of whether `sync_mode` was specified (`(3830)` option b) — would break callers intentionally using `exec.locked(profile)` purely for remote slot governance without file sync.
  - Emitting warnings only without rejecting explicit `sync_mode` + empty `sync_dirs` (`(3830)` option c) — leaves the highest-risk silent stale-build trap unblocked.
  - Classifying the refusal as a T3 boundary on `track/0.56` (`(3831)` option b) or splitting notice (`0.55.x`) from refusal (`track/0.56`, `(3831)` option c) — unnecessary delay for an undocumented silent stale-build bug with zero live callers.
  - MCP-only validation or worker-side `ValidateStart` enforcement (`(3832)` alternatives) — MCP-only breaks CLI `ws-mcp lock` parity, while worker-side enforcement adds wire-protocol refusals for older controllers and fails only after lock acquisition.
  - MCP launch-reply-only notice without `execjob` notice persistence/merge (`(3842)` option b) or best-effort `opts.Stderr` + `wakes.notice` only (`(3842)` option c) — async builds/tests and >4 KiB output are the dominant MCP `exec.locked` workflow, so launch-only or stderr/in-flight-only notices would miss primary callers.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Implementation convention manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Untouched surfaces:**
  - Unlocked remote inspection tools (`ws/exec.shell`, `ws/exec.run` with `profile`) intentionally run without syncing against an existing remote workspace and must remain unchanged.
  - `mode: "hold"` and read-only authority modes already forbid `sync_dirs` and `sync_mode`; preserve existing validation error precedence (verify against `agents-plugin-tool/internal/mcp/server_exec_locked_test.go`).
  - Remote workspace invalidation or cleanup on `ws/worktree.acquire` reuse is explicitly out of scope for this ticket.
- **Caller inventory (verified 2026-12-14):**
  - Zero live callers in `agents-plugin-wsflow/`, `scripts/`, `agents-plugin-tool/frontend/src/`, or `ai-docs/manuals/` invoke `sync_mode` without `sync_dirs`.
  - Two archived historical docs (`ai-docs/.plans/2026-12/12-1225-fix-board-json-noop-retry.md`, `ai-docs/tickets/.done/261212-feat-ws-mcp-dashboard-two-process-consolidation.md`) mention the old shape and are not live callers.

## Prior Decisions

- 261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune (2026-12-08, commit): "T0 additive optional sync_mode and omitempty LockSpec field; omitted requests retain incremental behavior." — bearing: constrains
- dc499a46 (2026-12-09, commit): "Owner-approved T0 additive sync_excludes and repeatable --sync-exclude reuse Control.Excludes, preserving the worker protocol and legacy calls." — bearing: supports
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, commit): "L3a scope of 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: the holder owns the ws-mcp lock controller; the daemon only projects." — bearing: supports
- 261213-feat-exec-shell-local-timeout (2026-12-13, commit): "Bounded leaf of 261213-feat-exec-shell-local-timeout: preserve locked 604800-second semantics, keep profiled deadlines in ProbeSpec, and do not modify execjob, frontend, locales, or ticket." — bearing: constrains
- ea6f924c (2026-12-12, commit): "Carry complete caller environment, directory and stdio through embedded lock calls instead of consulting hosting process globals." — bearing: supports
- 261213-refactor-test-cycle-wave1-quick-wins (2026-12-14, Result (2deea865cd) - 2026-12-14): "All four workstreams landed on impl/develop/grill-nappy-pagan (a97fd9c60f..2deea865cd). Only test files, scripts/ci-test-shard.sh, and two repo-local manuals changed (T0/n/a)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/mcp/server_exec_locked.go`, `agents-plugin-tool/internal/execjob/hosted_lock.go`, `agents-plugin-tool/internal/execjob/hosted_lock_hud.go`, `agents-plugin-tool/internal/execjob/hosted_lock_outcome.go`, `agents-plugin-tool/internal/execjob/hosted_notice.go`, `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_options.go`, `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller.go`, `agents-plugin-wsflow/rsrc/exec-locked-setup.md`, and test files |
| scope.surface | public-interface | MCP `exec.locked` validation/notice output (`lockedLaunchSpec`, `execjob` `LockNotice` & async completion notices) and CLI `ws-mcp lock` (`prepareLockRemote`, `opts.Stderr`) |
| scope.new_public_symbol | no | Tightens validation and adds a runtime diagnostic notice on existing `exec.locked` and `ws-mcp lock` surfaces |
| scope.new_type_contract | no | Reuses existing `execjob.LockSpec`, `HostedJobRow.LockNotice`, `wslockremote.Control`, and `lock_notice:` contracts |
| scope.test_surface | existing | `server_exec_locked_test.go`, `lock_remote_controller_protocol_test.go`, `hosted_lock_remote_test.go`, `hosted_lock_hud_test.go`, `hosted_hud_test.go` |
| complexity.reuse_points | confirmed | Reuses `lockedLaunchSpec`, `prepareLockRemote`, `LockSpec.Notice` / `HostedJobRow.LockNotice` merge across `lockView` / `summaryLockView` / `settleLockOutcomeLocked` / `noticeText`, and `opts.Stderr` |
| complexity.side_effect_risk | moderate | Tightens `sync_mode` + empty `sync_dirs` validation and merges/persists remote `LockNotice` across HUD, terminal settlement, and async completion notices |
| risk.correctness | moderate | Must preserve error precedence across `hold`, read-only, missing `profile`, and invalid `sync_mode` paths, and merge remote launch/wake notices without duplicating or clobbering fence notices |
| risk.fit | moderate | Keeps MCP `lockedLaunchSpec`, `execjob` `LockNotice` lifecycle, and CLI `prepareLockRemote` aligned while leaving worker `ValidateStart` unchanged |
| risk.test | moderate | Requires updating `TestLockRemoteSyncV2GateBeforeStart/ephemeral` and `TestHostedSummaryLockFieldsUseCachedStatus`, plus testing MCP, `execjob` notice merge/settlement/async completion, and CLI controller paths |
| risk.security_or_contract | moderate | Entry-point input tightening on MCP/CLI surface under explicit `0.55.x` Owner bug-fix compatibility exception |

## Phases

### Phase 1: Fail-closed explicit `sync_mode` guard and implicit empty-sync notice

1. **Explicit `sync_mode` + empty `sync_dirs` refusal:**
   - Reject remote `run`-mode invocations where `sync_mode` (`--sync-mode`) is explicitly set and `sync_dirs` (`--sync`) is omitted or empty, returning a clear, actionable error before lock acquisition and before remote execution.
   - Preserve existing error precedence for `mode: "hold"`, read-only authority restrictions, missing `profile`, and invalid `sync_mode` values.
2. **Implicit empty-sync diagnostic notice:**
   - When a remote `run`-mode invocation omits both `sync_mode` and `sync_dirs`, continue executing normally and emit a clear diagnostic notice stating that no `sync_dirs` were specified and the job is running against the existing remote workspace without syncing:
     - **`internal/execjob` launch, merge, settlement, and async completion:** Populate the diagnostic notice at launch on remote `LockSpec.Notice` / `HostedJobRow.LockNotice` (`agents-plugin-tool/internal/execjob/hosted_lock.go`; do not emit for `mode: "hold"` or calls with non-empty `sync_dirs`). Merge/preserve stored `LockNotice` alongside runtime worker wake notices (`p.Notice(domain)` / `notices.Notice(domain)`) across `lockView` (`hosted_lock.go`), `summaryLockView` (`hosted_lock_hud.go`), and terminal settlement (`settleLockOutcomeLocked` in `hosted_lock_outcome.go`, preserving fence notice handling in `hosted_lock_stop.go`). Render `lock_notice:` in async `[ws exec]` completion notifications (`noticeText` in `hosted_notice.go`) whenever `row.LockNotice != ""`, matching `formatHostedLock` (`server_exec_locked.go:229-231`).
     - **Standalone CLI parity (`cmd/ws-mcp`):** Emit the implicit empty-sync diagnostic notice to `opts.Stderr` in `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller.go` for remote `run`-mode calls with omitted `sync_mode` and empty `sync_dirs`.
3. **Documentation and tests:**
   - Update `agents-plugin-wsflow/rsrc/exec-locked-setup.md` (`## Call Contract`) to document that explicit `sync_mode` requires non-empty `sync_dirs` and that omitting both `sync_mode` and `sync_dirs` reuses the existing remote workspace as-is with a diagnostic notice.
   - Update affected Go test fixtures (`cmd/ws-mcp/lock_remote_controller_protocol_test.go`, `internal/execjob/hosted_lock_hud_test.go` `TestHostedSummaryLockFieldsUseCachedStatus`, and `internal/execjob/hosted_lock_remote_test.go` if applicable) and add dedicated unit tests covering:
     - Explicit `sync_mode: "incremental"` and `"ephemeral"` with omitted/empty `sync_dirs` rejected at MCP and controller layers.
     - Explicit `sync_mode` with non-empty `sync_dirs` still accepted (and emits no empty-sync notice).
     - Omitted `sync_mode` + omitted `sync_dirs` still accepted with the diagnostic notice surfaced on `exec.locked` launch/terminal replies (`lock_notice:`), merged alongside runtime worker wake notices in `lockView`/`summaryLockView` without overwriting, persisted across terminal settlement, rendered in async `[ws exec]` completion notices (`noticeText`), and emitted on CLI `opts.Stderr`.
     - `mode: "hold"` emits no empty-sync notice, and existing `hold` / read-only / invalid-value error precedence is preserved.
   - Verify via `go vet ./...` and targeted `go test -race` on `w5090` covering `./internal/mcp`, `./internal/execjob`, and `./cmd/ws-mcp`.

### Result (0f12a7ccfa) - 2026-12-14

What landed (`74755e76c2..0f12a7ccfa`):
- `wslockremote.CheckSyncSelection` / `ErrExplicitSyncModeWithoutDirs` / `EmptySyncNotice` (`internal/wslockremote/sync_selection.go`, 5e842859) are the shared run-mode contract.
- Explicit `sync_mode` with omitted or `[]` `sync_dirs` is refused in MCP `lockedLaunchSpec` (after hold, invalid value, missing/unknown profile and malformed `sync_dirs` checks) and in CLI `prepareLockRemote` (after the hold/probe refusals) (85d6a708). `execjob.prepareLock` mirrors the refusal for direct hosted callers (ff8c733a). Worker `ValidateStart` is unchanged.
- Remote run-mode launches that omit both now carry `EmptySyncNotice` on `LockSpec.Notice` / `HostedJobRow.LockNotice`. Hold launches and launches with non-empty `sync_dirs` carry none. `mergeLockNotice` merges the stored notice with the runtime worker notice in `lockView` and `summaryLockView`, and settlement persists the merge (`settleLockOutcomeLocked`). Async `[ws exec]` completion notices render `lock_notice:` (ff8c733a). Dedupe matches whole `; `-joined segments only (0f12a7cc, from a review-lite Minor).
- CLI `ws-mcp lock` prints `ws-mcp lock: notice: <EmptySyncNotice>` once on stderr (`noticeLockRemoteEmptySync`) (85d6a708).
- The `## Call Contract` in `agents-plugin-wsflow/rsrc/exec-locked-setup.md` documents the refusal, the implicit reuse with `lock_notice:`, and the completion-notice line. The manifest was regenerated (b10b809b).

Verification:
- `go vet ./...` (agents-plugin-tool): pass, 0 warnings.
- `go test -race -count=1 -timeout 40m ./internal/execjob/ ./cmd/ws-mcp/ ./internal/wslockremote/`: ok (159s / 1164s / 107s).
- `go test -race -count=1 -timeout 40m ./internal/mcp/`: ok (1703s). It ran on 0f12a7cc's parent; the later change was local to `mergeLockNotice`.
- `go test -race -run '^(TestMergeLockNotice|TestHostedRemoteLockSyncSelectionAndEmptySyncNotice|TestHostedRemoteLockNoticeMergeViewSettlementAndCompletionNotice|TestHostedSummaryLockFieldsUseCachedStatus)$' ./internal/execjob/` after 0f12a7cc: ok.
- `python3 -m unittest discover agents-plugin-wsflow/tests`: OK (251 tests, 5 skipped). `generate-package-assets.py --check`: pass.
- All runs were local on macOS through `exec.locked`, not on `w5090`: this session's resolved `exec.lock_profiles` is empty.

Decisions:
- The notice text and the refusal live in `wslockremote` (an internal package constant and helper, not a new MCP surface), so the MCP, CLI and execjob wording cannot drift.
- Hosted runs show the notice in both `lock_notice:` and the controller stderr line. This follows the `noticeHostedLockSyncDriver` precedent.
- Fence notice handling is unaffected: `fenceStoppedLock` returns early for remote rows.
- Review (lite): perf clean. Correctness clean with 3 Minor findings. The segment dedupe was fixed. A read-only caller that passes `sync_mode` with no `sync_dirs` sees the sync_dirs refusal instead of the read-only one; it is still a refusal and is left as is. The duplicate stderr/`lock_notice` text follows precedent.
