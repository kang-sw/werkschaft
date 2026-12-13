---
title: "로컬 ws/exec.shell·exec.run 선택적 timeout_sec 지원"
blocked-by:
  - 261212-feat-exec-hud-incremental-updates
  - 261212-feat-ws-mcp-dashboard-two-process-consolidation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b05c47c879545f24
sage-review-completeness-reviewed: b05c47c879545f24
completed: 2026-12-13
---

# Support optional timeout_sec for local exec.shell and exec.run

## Background

Commit `cd0554f52d` introduced a remote-only `profile` guard for `timeout_sec`. Two consecutive dogfood workers then hit `timeout_sec requires profile` while invoking local commands, so local callers cannot currently bound runaway `exec.shell` or `exec.run` jobs even though the tools expose the optional argument. Beyond the local case named in the title, this ticket also removes the `3600`-second cap from remote `profile` calls ((3736)/(3737)).

Hosted `exec.shell`/`exec.run` payloads run under a `wsholder` process (`execjob/hosted_launch.go`, search `Holders.Spawn`); every hosted termination goes through the holder stop (`stopHolderOf` in `execjob/hosted_ops.go`, `stopJobHolder` in `execjob/hosted.go`), which verifies holder identity, joins a concurrent `stopAttempt`, and takes the payload's whole process group. `execjob.KillTree` is not used on the hosted path. The terminal state is chosen from in-memory `j.stopping` at `endFromExit`, the `HolderEvent` exit branch, `endFromExitCopy` (all `execjob/hosted.go`), `stopHolderOf`, and the starting-stop branch (`execjob/hosted_ops.go`); `endLocked` skips `NoticePending` whenever `stopping` is set. The dashboard HUD maps unknown states to `failed` in `displayState` (`agents-plugin-tool/frontend/src/exec-hud-model.ts`).

Current code evidence bounds the design work:

- `agents-plugin-tool/internal/mcp/server_exec_hosted.go` rejects `lane` and `timeout_sec` whenever `profile` is absent, while preserving the profiled path.
- `agents-plugin-tool/internal/execjob/hosted.go#L1149-L1190` defines `HostedLaunch` (`Window` at L1186); `HostedJobRow` lives in `agents-plugin-tool/internal/execjob/hosted_types.go#L40` (not `hosted.go`) and has no `deadline_at`/deadline field; `HostedLaunch` has no deadline field to carry a local timeout. States are `HostedRunning` plus terminal `HostedExited/Stopped/Failed/Lost`, with no timeout state; the `stopping`/`stopIntent` path ends `HostedStopped` and sends no completion notice (`execjob/hosted.go`, search `stopping bool`); additive store columns go through `hostedStoreAddedColumns` in `execjob/hosted_store.go` (NOT NULL with default, T0 for older readers); `hostedStatus` is `agents-plugin-tool/internal/mcp/server_exec_hosted.go#L501`, `exec.list`/`exec.tail` dispatch is at `#L75`/`#L86` of the same file, and the completion notice is built by `noticeText`/`endText` in `agents-plugin-tool/internal/execjob/hosted_notice.go#L76`/`#L112`.
- `agents-plugin-tool/internal/execjob/hosted_launch.go#L447-L449` uses `HostedLaunch.Window` for synchronous waiting and converts a still-running job to async at window expiry, but has no full-lifetime timeout path.
- Existing whole-tree cancellation primitives are in `agents-plugin-tool/internal/execjob/tree.go`, `process_unix.go`, and `process_windows.go`.
- The `profile` guard is `agents-plugin-tool/internal/mcp/server_exec_hosted.go#L162-L172` (error `<tool>: timeout_sec requires profile`). Current `timeout_sec` cap sites: `MaxProbeTimeoutSec = 3600` at `agents-plugin-tool/internal/wslockremote/profile.go#L86`; `ValidateProbeTimeoutSec` at `agents-plugin-tool/internal/wslockremote/probe.go#L13-L18` (callers `internal/mcp/server_exec_probe.go#L101`, `internal/execjob/hosted_probe.go#L41`, `internal/wslockremote/start.go#L50`); schema text `Remote seconds 0..3600` at `toolsot/02_execution.d.ts#L72` and `#L108`, mirrored in `tools_generated.go` (L255, L258, L1091, L1092) and `testdata/tools_golden.json` (L719, L789); tests pinning the cap in `internal/wslockremote/probe_test.go#L12` and `#L27` and `internal/mcp/server_exec_probe_test.go`. No `.md` manual, playbook or rsrc under `agents-plugin-wsflow/` or `ai-docs/manuals/` states the 3600 probe cap (search empty). The separate `exec.locked` cap `604800` (`wslock.MaxTimeoutSec`, `agents-plugin-tool/internal/wslock/outcome.go#L40`; `d.ts#L117`; `config_registry.go#L630`; `wsi18n/supplemental/exec_lock_profiles.json`) stays unchanged.
- The public and generated surfaces that must remain aligned are `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, `agents-plugin-tool/internal/mcp/tools_generated.go`, and `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`.

## Decisions

- `(3732)=a`: Support optional `timeout_sec` on local `ws/exec.shell` and `ws/exec.run` calls, lifting the remote-only `profile` guard introduced in `cd0554f52d` while preserving remote `profile` and `exec.locked` semantics. Rejected: keeping remote-only with clearer wording, because two consecutive dogfood workers hit `timeout_sec requires profile` on local commands.
- `(3733)=a`: Author and settle the design in `todo/` now; defer `ready/` promotion and implementation until `261212-feat-exec-hud-incremental-updates` and `261212-feat-ws-mcp-dashboard-two-process-consolidation` merge into `develop` to avoid hot-area conflicts under `agents-plugin-tool/internal/execjob/`.
- `(3734)=ok`: Enforce local `timeout_sec` for the full job lifetime from spawn through completion, including after `HostedLaunch.Window` converts a still-running response to async and while `stdin_open: true` remains active. Rejected: synchronous-window-only expiry, because callers use the timeout to bound the job regardless of whether the initial response is synchronous or asynchronous.
- `(3735)=ok`: Persist optional `deadline_at` in `HostedJobRow` so local deadlines survive daemon hot-reload while holders remain active; enforce expiry with `KillTree` and a race-safe terminal transition; and expose an explicit timeout status/reason through `exec.tail`, `exec.list`, and async completion notifications. Rejected: in-memory-only daemon timers, which lose deadlines on reload, and generic killed exits, which provide no timeout reason. The whole-tree kill mechanism is refined by (3761).
- `(3760)` [technical]: Local deadline expiry ends the job in a new terminal state `HostedTimedOut = "timed_out"`, and the persisted deadline is `HostedJobRow.DeadlineAt` (epoch milliseconds, `0` = none) stored as additive column `deadline_at INTEGER NOT NULL DEFAULT 0` via `hostedStoreAddedColumns`. Every `State` switch (`hostedStatus`, `endText`, `legacyStatus`/`legacyError`, `hosted_lock_hud.go`, `hosted_hud.go`) gains an explicit case: `exec.tail`/`exec.list` show `timed out after <timeout_sec>s`, the completion notice says the job `timed out after timeout_sec=<N>` and is delivered (never suppressed like a user stop), and the legacy projection maps it to failed with a timeout error. On daemon reload, a running row with `DeadlineAt` re-arms its timer, expiring immediately when already past. A new state over `HostedStopped` plus a reason field - the stop path (`stopping`, `stopIntent`, `userStopped`, `lockStopOutcome`) is keyed on `HostedStopped` and suppresses the completion notice, so reusing it would need disambiguation at every site; an older daemon shows the unknown state string verbatim through `hostedStatus`'s default, which keeps the timeout visible (T1). Rejected: `HostedStopped` + timeout reason column.
- `(3761)` [technical]: Deadline expiry terminates through the existing hosted holder-stop path (`stopHolderOf`/`stopJobHolder`) with a new timeout stop intent, which already takes the payload's whole process group on Unix and Windows; it never calls `execjob.KillTree(row.PID)` from the daemon. Holder stop over raw `KillTree` - the holder path checks holder identity (so a reload with a stale PID cannot hit an unrelated process) and joins concurrent `exec.stop`/HUD stops through `stopAttempt`, so the transition stays single and race-safe. This keeps (3735)'s whole-tree, race-safe intent. Rejected: daemon-side `KillTree` on the stored PID.
- `(3762)` [technical]: The timeout intent maps to `HostedTimedOut` at every terminal-state site (`endFromExit`, the `HolderEvent` exit branch, `endFromExitCopy`, `stopHolderOf`, the starting-stop branch) and keeps the completion notice owed in `endLocked`. Precedence: the first terminal transition wins - a natural exit or user stop recorded before the deadline fires keeps its state; an expiry that started a holder stop wins over a later `exec.stop`, which joins it. After a reload that lost the in-memory intent, an exit whose `DeadlineAt != 0` was observed at or after `DeadlineAt` with holder reason `stop` is classified `timed_out`. First-wins over deadline-always-wins - it matches the existing single `stopAttempt` join and never rewrites a recorded terminal state.
- `(3763)` [technical]: `DeadlineAt` is armed only for local (non-`profile`) jobs. Profiled jobs keep the remote-side deadline (`ProbeSpec`/`start.timeout_sec`, 984172b845) and their probe result. Local-only over arming both - a local timer would race the remote outcome and could overwrite the probe result.
- `(3764)` [technical]: The dashboard HUD gets a dedicated `timed_out` display state and label (`displayState` in `frontend/src/exec-hud-model.ts` plus its i18n strings), shown as attention-worthy like `failed`. A dedicated label over the existing unknown-to-`failed` fallback - the timeout reason is the point of (3735).
- `(3736)=b` + `(3737)=a`: Remove the artificial upper bound on `timeout_sec` for both local and remote `profile` `exec.shell`/`exec.run`. Validate only `timeout_sec >= 0` plus Go `time.Duration` (`int64` nanoseconds) overflow protection; `0` or omission disables the deadline. Remove cap numbers from `toolsot/02_execution.d.ts`, `tools_generated.go`, and `testdata/tools_golden.json`; keep `exec.locked`'s separate `0..604800` contract unchanged; update `wslockremote.ValidateProbeTimeoutSec` and remote probe validation; and classify the cross-version impact as T1 patch-allowed under `ai-docs/manuals/release-compatibility.md`. Rejected: retaining `3600` or `86400` upper bounds when `0` already permits unlimited runtime.

## Constraints

- Follow the Implementation Conventions in `AGENTS.md`: `ai-docs/manuals/shipped-surface-boundary.md` applies to `agents-plugin-tool/`; `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` apply to `agents-plugin-tool/internal/`; and `ai-docs/manuals/ws-mcp.md` applies to `agents-plugin-tool/internal/mcp/`.
- `(3733)` is satisfied: `261212-feat-exec-hud-incremental-updates` and `261212-feat-ws-mcp-dashboard-two-process-consolidation` landed on `develop` (both in `.done/` at `e92714dd11`) and are now recorded in `blocked-by:`; implement against the post-merge `execjob/` code.
- Local `timeout_sec` covers the full job lifetime, including async conversion at `HostedLaunch.Window` expiry and `stdin_open: true`; persist optional `deadline_at` in `HostedJobRow`, expire through the holder-stop path with a timeout intent (3761) under a race-safe first-wins terminal transition (3762), and report an explicit timeout status/reason in `exec.tail`, `exec.list`, and async completion notifications.
- For both local and remote `profile` `exec.shell`/`exec.run`, accept only `timeout_sec >= 0` plus Go `time.Duration` (`int64` nanoseconds) overflow protection; `0` or omission means disabled/unlimited. Remove artificial cap numbers from `toolsot/02_execution.d.ts`, `tools_generated.go`, and `testdata/tools_golden.json`, and update `wslockremote.ValidateProbeTimeoutSec` plus remote probe validation. Keep `exec.locked`'s independent `0..604800` contract unchanged.
- Treat the cross-version effect as T1 patch-allowed: an old daemon ignores optional `deadline_at` in `HostedJobRow` and rejects local `timeout_sec` with the prior profile error; an un-upgraded remote host may retain its prior `3600`-second cap until upgraded; and the change must not corrupt stored data.
- Keep the new `timeout_sec` schema descriptions within the 1450-byte listed-schema budget that cd0554f52d trimmed for (`exec.shell` 1393, `exec.run` 1286 bytes), across `02_execution.d.ts`, `tools_generated.go`, and `testdata/tools_golden.json`.
- Frontend HUD changes follow `ai-docs/manuals/frontend-typescript.md` and `ai-docs/manuals/live-ui-workflow.md`.
- The implementation and verification must cover Unix and Windows process-tree behavior, race-sensitive expiry/terminal transitions, overflow and unlimited cases, and synchronized schema/generated/golden surfaces.

## Prior Decisions

- cd0554f52d (2026-12-09, commit): "Settled decisions: optional profile/lane/timeout_sec reuse ProbeSpec and its CPU circuit breaker; reject remote arguments in legacy shell forms; reject remote stdin/stdin_open; ... No profile default timeout inheritance, and lane/timeout require profile." — bearing: contradiction-candidate
- d7229a3007 (2026-12-09, commit): "Owner decisions (2985)=a and (2989)=a: eliminate separate ws/exec.probe tool and expose unlocked, no-sync remote inspection via optional profile/lane/timeout_sec on exec.shell and exec.run." — bearing: constrains
- 984172b845 (2026-12-07, commit): "Use additive version-1 start.timeout_sec, exit.outcome and hello.features fields instead of a protocol bump. Workers advertise deadline/fetch_always; a controller with an effective timeout refuses an old explicit remote_bin_path lacking deadline before start." — bearing: constrains
- 509982d86a (2026-12-09, commit): "Probe bypasses hold nesting because it acquires no lock, even when all build slots are occupied." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | mcp/server_exec_hosted.go, execjob/hosted_types.go, execjob/hosted_store.go, execjob/hosted.go, execjob/hosted_ops.go, execjob/hosted_launch.go, execjob/hosted_notice.go, execjob/hosted_legacy.go, execjob/hosted_hud.go, wslockremote/probe.go, toolsot/02_execution.d.ts, tools_generated.go, testdata/tools_golden.json, frontend/src/exec-hud-model.ts |
| scope.surface | cross-module | exec.shell/exec.run tool schema and HostedJobRow persisted row across mcp, execjob, wslockremote |
| scope.new_public_symbol | yes | `HostedTimedOut`, `HostedJobRow.DeadlineAt` per (3760) |
| scope.new_type_contract | yes | optional deadline_at in HostedJobRow plus explicit timeout state/reason in tail, list and notice |
| scope.test_surface | existing | execjob/hosted_test.go, wslockremote/probe_test.go, mcp/server_exec_probe_test.go, tool_golden_test.go; new Unix/Windows tree tests likely |
| complexity.reuse_points | confirmed | holder-stop path (stopHolderOf, stopJobHolder), HostedLaunch.Window path, hostedStoreAddedColumns, ValidateProbeTimeoutSec |
| complexity.side_effect_risk | high | full-lifetime deadline across async conversion, stdin_open and daemon reload; terminal-state races |
| risk.correctness | high | race between deadline expiry, natural exit and Stop; persisted deadline recovery after reload |
| risk.fit | moderate | extends hosted job state machine that recently changed in HUD incremental updates |
| risk.test | high | Unix and Windows process-tree behavior and race-sensitive tests required |
| risk.security_or_contract | moderate | T1 cross-version tool contract change; unlimited timeout removes the cap |

## Phases

### Phase 1: Support optional timeout_sec for local exec.shell and exec.run

Goal: implement optional local `timeout_sec` for `exec.shell` and `exec.run` with a full-lifetime deadline, remove the artificial cap from local and remote `profile` calls with duration-overflow protection, and leave `exec.locked`'s separate contract unchanged.

Deliverables (the phase is done when all hold):

1. `server_exec_hosted.go` accepts `timeout_sec` without `profile` (the `lane` guard stays); validation is `timeout_sec >= 0` plus `time.Duration` overflow rejection for local and profiled calls; `wslockremote.MaxProbeTimeoutSec` and the `3600` check in `ValidateProbeTimeoutSec` are retired (no dead cap constant left), and its callers follow.
2. `HostedJobRow.DeadlineAt` plus additive column `deadline_at` (3760), armed at launch for local jobs only (3763), re-armed on daemon reload (expiring immediately when past).
3. Expiry through the holder-stop path with a timeout intent (3761), producing `HostedTimedOut` at every terminal-state site with first-wins precedence and reload classification (3762).
4. Explicit timeout text in `hostedStatus` (`exec.tail`/`exec.list`), `endText` (completion notice, always delivered), legacy projection, Go HUD projections, and the frontend HUD label (3764).
5. `02_execution.d.ts`, `tools_generated.go`, and `testdata/tools_golden.json` regenerated together with no `timeout_sec` upper cap and within the listed-schema byte budget; `exec.locked`'s `0..604800` text untouched.

#### Verification

- Local `exec.shell` with `timeout_sec: 1` running a sleep of 30 s ends `timed_out` within a bounded wait; its process group (a spawned grandchild) is gone, on Unix and on Windows.
- A job converted to async at `HostedLaunch.Window` expiry still times out and delivers one completion notice naming the timeout; a `stdin_open: true` job blocked on stdin times out the same way.
- Reload: a running row with a future `DeadlineAt` expires after the restart; one whose deadline passed while the daemon was down expires immediately; a lost in-memory intent is still classified `timed_out` (3762).
- Races (`-race`): natural exit vs expiry, `exec.stop` vs expiry, and expiry during launch each yield exactly one terminal state by first-wins, with no double notice.
- `timeout_sec` `0`/omitted never arms a deadline; negative and `time.Duration`-overflowing values are rejected; values above `3600` are accepted for local and profiled calls (updated `wslockremote/probe_test.go`, `mcp/server_exec_probe_test.go`, and `cmd/ws-mcp/lock_remote_probe_test.go`, whose `MaxProbeTimeoutSec+1` rejection inverts to accepting large values and rejecting a `time.Duration` overflow); profiled jobs carry no `DeadlineAt`.
- `exec.tail`, `exec.list`, notice text, and the frontend HUD model tests show the timeout state; the tool golden test and listed-schema size check pass.

Write tests per `ai-docs/manuals/testing.md` (event-driven synchronization, bounded waits). Compatibility is T1 patch-allowed as settled above.

### Result (51ce3ad268) - 2026-12-13

Landed on `impl/develop/wad-curvy-cider` (`e7246b2513..51ce3ad268`):

- `b076690924` spine: `HostedTimedOut = "timed_out"`, `HostedJobRow.DeadlineAt` (epoch ms), `HostedJobRow.Timeout()`, `TimeoutSeconds`, `HostedLaunch.Timeout`, `HostedOptions.DeadlineAfter` test seam.
- `b4bb080554` execjob state machine (`hosted_deadline.go`, `hosted.go`, `hosted_ops.go`, `hosted_launch.go`, `hosted_store.go`, notice/legacy/HUD projections): deadline armed at hand-over for local jobs only, covering async conversion and `stdin_open`; expiry joins the holder-stop path with a timeout intent (3761); first-wins terminal transition at every terminal site (3762); failed timeout stops retried with backoff; timer cancelled on every end and on `Close`; reload re-arms persisted deadlines (expiring immediately when past); additive `deadline_at` column with V1 migration and old-writer survival.
- `1cd8f11421` MCP: local `timeout_sec` accepted on `exec.shell`/`exec.run` (`lane` still needs `profile`), `time.Duration` overflow rejected (max 9223372036 s); `wslockremote.MaxProbeTimeoutSec` retired and probe validation is duration-bounded; `exec.locked` `0..604800` untouched; `hostedStatus` `timed out after <N>s`, `timeout_sec: <N>` meta line; `02_execution.d.ts`/`tools_generated.go`/`tools_golden.json` regenerated (listed schemas: `exec.shell` 1418 B, `exec.run` 1300 B, under the 1450 B budget).
- `e3af77c25f` dashboard HUD: dedicated `timed_out` display state, label, short label, tooltip (backend `error` text first), styled and counted like `failed`, in `exec-hud-model.ts`, `dashboard-exec-hud.js`, `dashboard-bg-exec-monitor.js`, `dashboard-exec-hud.css`, and all 11 locale tables (the ticket's "12" was a miscount).
- `6ce0d0fabe` real-holder tests: `TestLocalExecTimeoutSyncTree` (grandchild gone; Unix shell variant plus portable Python variant), `TestLocalExecTimeoutAsyncConverted`, `TestLocalExecTimeoutStdinOpen` (exactly one notice naming the timeout; `exec.stop` after expiry keeps `timed_out`), `TestHostedExecTimeoutReloadRealHolder` (detached daemon, reopened generation enforces the persisted deadline, payload PID gone).
- `f7593e94b8` manual: `ai-docs/manuals/ws-mcp.md` section "Local Deadlines for exec.shell and exec.run (timeout_sec)".
- `51ce3ad268` repinned `TestDocReturnShapePreservesExistingSurfaces` baseline (exactly the four `exec.shell`/`exec.run` hashes) after the intentional schema text change.

Decisions: reload classification of a lost in-memory intent treats holder reason `stop`, or a signal with exit code absent or `-1` (the real Unix Core-holder stop shape), as `timed_out`; a natural non-signal exit never is. Windows limitation: `TerminateJobObject(...,1)` reports code 1 with no signal, indistinguishable from a natural exit 1, so a Windows job whose timeout intent was lost across a reload stays `exited` (live intent still yields `timed_out`). Profiled jobs carry no `DeadlineAt`.

Verification (macOS): `go build ./...`, `go vet` (execjob, mcp, wslockremote, cmd/ws-mcp), `GOOS=windows go build ./...`, `GOOS=windows go test -c` for execjob, wsholder, mcp, cmd/ws-mcp: pass, 0 warnings. `go test -race -count=1` execjob (107.9 s), wslockremote (111.4 s), wsholder (22.0 s): pass. `go test -race -timeout 40m ./internal/mcp/...`: deadline, golden, schema-budget and all exec tests pass, no data race; 38 failures were 37 missing generated package assets (pooled worktree had no `generated/inventory.json`) plus the intentional return-shape hash move, and all 38 pass under `-race` after `scripts/generate-package-assets.py` and the repin. `go test ./cmd/ws-mcp/ ./internal/wsi18n/... ./internal/wsdashboard/ ./internal/wstestutil/`: pass except asset-missing `TestHostedLauncherSurvivesReplacementAndRestartsRecordedBuild` and `TestCommandModalFileOpBudget` (both pass with generated assets) and `TestClaudeImportListPreviewAndValidation` ("denied alias: 200", fails in isolation; no branch change touches claude-import, unrelated). Frontend `npm run verify` 3717 pass / 0 fail / 3 skip, `npm run build` clean. Real-holder tests `-race -count=3`: pass. Timer ratchet: pass. Review lite: correctness 0 Critical/Important (3 Minor), performance clean (1 Minor).

Not verified here: native Windows runtime of the Windows process-group paths (cross-compiled only; run on a Windows host at integration). Pre-existing, unrelated: `internal/wsdashboard/exec-hud-adapters.test.js` fails 15 cases with `sessionAuxiliaryReady is not defined`; the uncovered call came from `76a114739f` (already in the base) and this branch does not touch it or its harness.



## Resolution (2026-12-13)

Local exec.shell/exec.run timeout_sec deadlines landed (persisted deadline_at, holder-stop expiry, timed_out state across MCP/notice/legacy/HUD), probe 3600 cap retired; see Phase 1 Result.
