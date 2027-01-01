---
title: "상주 세션 wslive 유휴 append FD 자동 해제(핀·RAM 유지)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e9e1801e97225ec1
sage-review-completeness-reviewed: e9e1801e97225ec1
promoted: 2027-01-01
completed: 2027-01-01
---

# Expire Idle Resident wslive Append File Descriptors While Preserving Pins and RAM

## Background

Lead-supplied Canary #144 FD telemetry on Home Mac (`0.57.3-dev @ eabdff54c418`) reported `+91 REG` FDs across `ws-cache`, including `61` open handles under `dashboard/sessions` (`47` `ring/seg-*.jsonl`, `11` `model-evidence.jsonl`, `3` `*.json`). The original measurement artifact was not independently checked during promotion. Source grounding on `develop` (`9f02b3093012`) found the following retained append-handle paths. The cited wslive writer files, `wsagent/snapshot_throttle.go`, `live_writer.go`, `record_live.go`, and `mcp/live_snapshot.go` are byte-identical to `v0.57.1` (`60208b08d968`); this does not attribute every reported FD to an append writer.

1. Hosted sessions pin live rings in RAM (`agents-plugin-tool/internal/wsdashboard/live_hosted.go:199-203`), and leads/holders/durable backends stay resident without parking.
2. Three live append writers retain OS file descriptors without idle expiry. Rotation, error handling, explicit close and writer shutdown can already release handles (`agents-plugin-tool/internal/wsagent/snapshot_throttle.go#L416-L440`):
   - Conversation ring append writer (`agents-plugin-tool/internal/wslive/ring_store.go:459`)
   - Observed model-evidence log (`agents-plugin-tool/internal/wslive/observed_log.go:170`)
   - Output rate sidecar log (`agents-plugin-tool/internal/wslive/output_rate.go:164`)
3. Unlike `wsauditstore` — which already implements handle-only idle append-FD expiry (`agents-plugin-tool/internal/wsauditstore/store_append_idle.go#L9-L99`, 2m TTL, batch 32 inspected entries, preserving published views and caches) — `wslive` has no `appendIdle` / `expireIdle` mechanism. Its bounded cursor implementation is at `store_append_idle.go#L71-L99`; the existing maintenance caller is `store_evict.go#L276-L280`.
4. MCP lead sessions own a separate pair of retained log holders (`agents-plugin-tool/internal/mcp/live_snapshot.go#L248-L251`, constructed at `#L343-L344`). `snapshot_throttle.go#L344-L351` is per-writer heartbeat behavior; conversation heartbeat tickers are created in `wsagent/runner_conv.go#L1179` and call it at `#L1460-L1461`. A Runner-wide cadence already exists in `wsagent/runner_park.go#L981-L1002` and starts at `runner_startup_run.go#L338`. The audit-store idle-expiry reference was introduced after v0.57.1 by `df68a39995bb`.

## Decisions

- **Strict T0 compatibility against `v0.57.1`:** Only OS file descriptor lifetime changes. Preserve exact filenames, JSONL record framing, segment rotation/retention, snapshots/sidecars, model-evidence and output-rate semantics, and hosted RAM pin ownership. No protocol, wire, config, or durable store schema changes.
- **Handle-only close semantics for conversation rings (`wslive/ring_store.go`):**
  - Idle expiry closes ONLY `ringMem.file` and sets `ringMem.file = nil` under the ring's mutex.
  - **Forbidden:** NEVER call `UnpinRing`, `DropRing`, or `ringMem.close()` (`ring_store_mem.go:187-207`, `:267`), which drop pins or mark closed and discard the context accumulator `ctx`.
  - Preserve `refs`, loaded/closed state, in-RAM records, `ctx` accumulator, segment sequence/count/bytes/max name, generation, `tornTail`, `forceRotate`, and hosted ownership.
  - Next append transparently reopens via existing `ensureWriterLocked` (`ring_store.go:468-497`, called at `:589`), reopening the fitting active segment or honoring rotation/`tornTail`. Unpinned one-shot writers already hold no FD (`:645`).
  - **Rejected:** Unpinning or evicting RAM rings on idle — breaks zero-I/O live tail reads (`ring_pinned_tail_test.go:53`) and hosted session residency guarantees.
- **Handle-only close + idle-reopen rotation reconciliation for `ObservedLog` and `OutputRateLog`:**
  - `ObservedLog` (`wslive/observed_log.go`): close only the OS file handle under lock (reusing handle-only close at `:205`). Existing public `Close` (`:323-329`) also permits later reopen. `ensureOpen` (`:159-185`) seeds file size only when `!initialized` (`:175`), and append's stale-path check (`:123-143`) runs only while the handle is already open. **(10965), confirmed:** capture identity before idle close. On idle reopen, unchanged identity preserves logical `bytes` and `retryAt`; changed or missing identity uses existing stale-reopen semantics: reset both to zero and skip rotation on that append. Compacted recovery snapshot bytes remain excluded from the writer's rotation counter (`:304-317`); never replace that logical counter with physical size after an idle cycle. Preserve stale-rotation retry/fold guarantees.
  - `OutputRateLog` (`wslive/output_rate.go`): add a dedicated handle-only idle-close helper instead of calling `Close()` (`:197-211`, which resets `bytes`/`prepared`). Preserve accounting when the active file is unchanged, reconcile identity/size on lazy reopen if externally rotated while idle-closed, and preserve active held-handle I/O budgets (`output_rate_test.go:221`) and rotation behavior (`:259`).
  - **Rejected:** Calling `OutputRateLog.Close()` on idle — would reset accounting and violate rotation/budget invariants.
- **Last-use tracking, TTL, batching, and shared maintenance cadence (mirroring `wsauditstore/store_append_idle.go`):**
  - **(10967), confirmed:** track successful open or write attempt on an open handle, including partial and failed writes. Failed opens leave no handle to expire. Remove registry entries whenever rotation, error handling or explicit close releases a handle. NEVER refresh last-use on reads, snapshots, owner heartbeats, or pin refreshes.
  - Default idle TTL: `2 * time.Minute` (`2m`); injectable clock (`now func() time.Time`) for deterministic tests with zero sleeps. TTL marks eligibility; closure occurs on a later bounded sweep, not an exact wall-clock deadline.
  - **(10964), confirmed:** maintain a package-wide wslive open-handle registry covering pinned ring writers and both retained log types, including MCP lead logs automatically through wslive log construction/open lifecycle. Log construction alone must stay lazy and open no file. Register each handle when it opens; unregister it when it closes. Drive a single global sweep once per existing `Runner.startParkSweeper` tick (`wsagent/runner_park.go#L981-L1002`), with a resumable cursor and a global cap of **32 inspected entries per tick**, including busy/skipped entries. No per-conversation multiplication of the budget and no per-session always-running timers or goroutines. MCP lead logs must expire even when no wsagent conversation is resident; no edits to `internal/mcp/` are needed.
  - **Rejected (10964):** restricting expiry to wsagent conversation writers leaves the MCP lead append FDs unaddressed.
  - **Rejected:** Per-session `time.AfterFunc` / ticker goroutines (scales goroutines/timers with resident sessions) and refreshing TTL on read/snapshot traffic (defeats FD release for idle-but-polled sessions).
- **(10966), confirmed — shared-registry synchronization:** unlike the audit store's single-writer queue, wslive appends use independent handle mutexes. Never hold the registry lock while acquiring a handle mutex or closing a file. Skip busy handles without blocking the sweeping loop, recheck last-use and current handle identity under the handle mutex, and advance the bounded cursor even on a skip. Preserve cross-session isolation and remove obsolete entries safely across concurrent close/reopen.
- **(10968), confirmed — failure visibility:** an idle-close error still clears the handle and registry entry and is surfaced through the bounded maintenance result and caller diagnostic path. If reopen identity/size stat fails, return the error through the existing append error path without writing under unverified accounting; close/unregister any newly opened handle. Preserve state for a later append retry. Diagnostics must use generic writer/operation context without incident or ticket IDs.
- **(10969), confirmed technical refinement from autonomous design finding:** capture physical size together with file identity before idle close. If capture stat fails, leave the handle open and registered, report the error, advance the bounded cursor and retry on a later sweep. On reopen, treat a smaller physical size as replacement even when identity compares equal, applying (10965)'s replacement accounting rule. **Rejected:** closing after failed capture or relying only on identity, which respectively loses comparison evidence or can mistake a reused inode for the former active file.

## Constraints

- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep canary/incident IDs and repo ticket refs out of emitted diagnostics.
  - `ai-docs/manuals/release-compatibility.md` — strict T0 against `v0.57.1` (`60208b08d968`).
  - `ai-docs/manuals/performance.md` — bounded batch sweep (`32`), no O(N) unbounded scans, no per-session background timers, preserve active-write held-handle I/O budget.
  - `ai-docs/manuals/testing.md` — deterministic fake clock / causal synchronization (`wstestutil.Wait*`), zero raw sleeps (`rule.unified-test-wait-criteria`), targeted `-race` verification.
- **File-disjointness with parallel Track C tickets:** Confine edits to `agents-plugin-tool/internal/wslive/` (`ring_store.go`, `observed_log.go`, `output_rate.go`, new idle-expiry helper/tests) and `agents-plugin-tool/internal/wsagent/snapshot_throttle.go`, `runner_park.go` (plus `live_writer.go`/`record_live.go` ONLY if required for handle-holder sweep wiring), with focused tests in those packages. `runner_park.go` is authorized by (10964) for the existing sweep hook. Do **not** touch `wsagent/spawn_live.go`, `spawn_projection.go`, `spawn_seed.go`, `runner_conversation.go`, `internal/mcp/`, `internal/wsmailbox/`, `internal/wslock/`, `internal/wslockview/`, `internal/wsostelemetry/`, or `internal/wsdashboard/`.
- **Concurrency & error safety:** Synchronize idle-close cleanly with concurrent appends, rotation, takeover, and shutdown (`closeSlot` idempotence at `wsagent/observed_writer_log_test.go:67`). Closing an already-closed or shutting-down writer must be an idempotent no-op.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- df68a39995bb (2026-12-30, commit): "An incrementally maintained list with a resumable 32-entry cursor avoids an additional all-resident sweep and unbounded tick work." — bearing: supports
- c236e0ba8cab (2026-12-24, commit): "Publish it after the append attempt while the writer is still locked, including partial writes and rotation errors that can change evidence." — bearing: constrains
- 261224-refactor-split-config-registry-wsconfig-ringstore-wave2 (2026-12-24, Decisions): "Pure mechanical zero-behavior-change same-package split" — bearing: supports
- 338e049da5d4 (2026-12-13, commit): "Take the ring barrier before registration ownership." — bearing: constrains
- 6bf2d05d5f2f (2026-12-08, commit): "Warm evidence appends retain one-write held-handle behavior." — bearing: constrains
- 261208-feat-wslive-model-evidence-append-only-ndjson-log (2026-12-08, commit): "Both MCP append sites retain their exact ringMu ordering: acquire ringMu while mu is held, release mu, append evidence under ringMu, then release ringMu." — bearing: constrains
- 261118-feat-ws-display-transcript-memory-first (2026-11-19, commit): "Pinned hosted ring segments" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wslive/ring_store.go, observed_log.go, output_rate.go and wsagent/runner_park.go with snapshot_throttle.go. |
| scope.surface | cross-module | wslive writer registry and wsagent Runner sweep wiring cross the existing package boundary and cover MCP-created holders through wslive; no wire or durable schema changes. |
| scope.new_public_symbol | yes | Phase 1 names proposed ExpireIdleAppendHandles for maintenance wiring; an exported Go symbol under internal/wslive is internal to the repository. |
| scope.new_type_contract | no | Decisions preserve existing ring/log types and durable shapes; Phase 1 adds timestamp and handle lifecycle behavior without a new caller-facing data type. |
| scope.test_surface | new-files | Constraints name new idle-expiry helper/tests; Phase 1 also extends existing ring, observed-log, output-rate and wsagent tests. |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsauditstore/store_append_idle.go#L9-L99; wslive/ring_store.go#L468-L497; wslive/observed_log.go#L205-L212. |
| complexity.side_effect_risk | high | Handle close/reopen intersects concurrent appends, rotation, takeover and shutdown; Phase 1 verification includes these interactions. |
| risk.correctness | high | Preserve ring pins and context while reopening files after idle intervals; wslive/ring_store_mem.go#L187-L207 and #L267-L274; observed_log.go#L123-L185. |
| risk.fit | moderate | Decision 10964 names the Runner.startParkSweeper hook and global 32-entry budget; wsagent/runner_park.go#L981-L1002 and internal/mcp/live_snapshot.go#L248-L251 identify cadence and the additional holder owner. |
| risk.test | high | Phase 1 requires fake-clock TTL/batch coverage and concurrent expiry/append/close tests alongside existing partial-write and rotation suites. |
| risk.security_or_contract | moderate | Strict T0 preserves framing, paths, ownership and lock order; snapshot_throttle.go#L416-L440 and Prior Decisions contain shutdown/ownership anchors. |

## Phases

### Phase 1: Add handle-only idle append-FD expiry across wslive writers and wire bounded maintenance sweep

- **Goals:**
  1. Add last-use tracking and handle-only idle expiry (`ExpireIdleAppendHandles` / per-writer `expireIdleLocked`, proposed implementation names) with default `2m` TTL, a package-wide open-handle registry, a global `32`-inspected-entry cap per tick with cursor progression, and injectable clock across `wslive` conversation rings (`ring_store.go`), `ObservedLog` (`observed_log.go`), and `OutputRateLog` (`output_rate.go`), following (10964), (10966), and (10967).
  2. Fix lazy reopen after idle close according to (10965): preserve ObservedLog logical counters for the same identity and existing stale-reopen semantics on replacement; OutputRateLog may reconcile physical size on replacement while preserving unchanged-file accounting. Apply the failure behavior in (10968).
  3. Call the single bounded sweep once per existing `Runner.startParkSweeper` tick in `wsagent/runner_park.go`, covering MCP-created log holders with no resident wsagent conversations and no edits to `internal/mcp/`. Add zero per-session goroutines or timers and preserve `closeSlot` shutdown idempotence.
- **Verification:**
  1. Deterministic fake-clock unit & `-race` tests covering:
     - Pinned conversation ring: idle FD expires after `2m` while pins, RAM records, and `ctx` accumulator remain intact (zero disk read on tail read); subsequent append transparently reopens the fitting active segment and writes cleanly; interactions with failed writes, `tornTail`, segment rotation, takeover, and shutdown verified.
     - `ObservedLog`: idle FD closes; unchanged identity preserves logical bytes/retryAt; replacement while idle-closed uses the zero-counter, no-immediate-rotation stale-reopen rule. Test idle close after a compaction whose recovery snapshot exceeds the limit, proving idle cycles do not repeatedly rotate that snapshot.
     - `OutputRateLog`: idle FD closes without resetting accounting; external rotation during idle-closed interval reconciles cleanly on reopen; active writes within `2m` retain existing held-handle I/O budget.
     - Global bounded cursor batching (`32` inspected entries per tick, including busy/skipped entries), cursor progress and last-use isolation (reads, snapshots, heartbeats and pin refreshes do NOT extend TTL; successful opens and actual partial/failed writes DO; failed opens create no registry entry).
     - MCP-style retained ObservedLog/OutputRateLog writers expire through the Runner park-sweep hook with no resident wsagent conversation. Verify that log construction stays lazy and that each existing sweep tick calls expiry only once.
     - A causally stalled writer cannot block the sweep or another session; cover busy-handle skipping, last-use recheck and registry lifecycle across concurrent append/close/reopen. Inject idle-close and reopen-stat failures and verify cleanup, returned errors/diagnostic visibility, no write under unverified accounting, and later retry. Cover pre-close capture-stat failure retaining the handle/registry entry with cursor progress, and equal-identity/smaller-size reopen using replacement accounting per (10969).
     - `wsagent/observed_writer_log_test.go` `closeSlot` idempotence and concurrent sweep/append/close under `-race`.
  2. Existing `wslive` (`ring_test.go`, `ring_pinned_tail_test.go`, `observed_log_test.go`, `observed_log_concurrent_test.go`, `output_rate_test.go`) and targeted `wsagent` tests pass under `-race`.

### Result (5a348868f6) - 2027-01-01

- `d8ee48f8c8` added the shared registry and pinned-ring cleanup. Each Runner tick inspects up to 32 registrations, including busy or stale entries. A writer becomes eligible two minutes after its last open or write attempt. The sweep releases the registry mutex before trying writer locks and rechecks registration identity and last use under the writer lock. The lead approved the `ring_store_mem.go` field, initialization and shutdown cleanup. Private archive writers stay outside the registry.
- `14ead340c2` added handle-only log expiry. The logs retain file identity and size across idle closure and reconcile replacements or truncation before writing. Failed capture retains the open handle. Failed reopen checks close the new handle and preserve evidence for retry. Observed recovery snapshots remain excluded from logical rotation bytes.
- `4a37a4e159` wired expiry and diagnostics into the existing Runner park tick. Registration at open covers both MCP and wsagent holders without changing per-conversation heartbeats or `closeSlot`. Strict T0 against `v0.57.1` preserves durable formats, paths, retention, hosted pins, RAM records and context.
- `140c29234d`, `2c1f2639e1` and `5a348868f6` added deterministic registry, writer and Runner tests. The full wslive suite passed on Linux. Targeted race runs passed five times with `GOMAXPROCS=2` for both packages, including rotation, concurrent append/close, takeover and failure recovery. Darwin descriptor and I/O tests passed. Warm log appends still cost one counted write and pinned tail reads cost zero counted file operations.
- `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestCommonCodeHasNoHarnessNameBranch`, `gofmt -l` and `git diff --check` passed. No Go warnings. The two remote test jobs each emitted one SSH transport warning.
- Full independent review of `55930e1f48..5a348868f6` recorded clean correctness, fit, test and performance receipts. Two minor fit notes remain about the constructor comment at `output_rate.go:117` and the similar log expiry helpers.
