---
title: "holderhub 재기동 정리 중 retiring 세대 선택으로 인한 일시 ErrStopping 레이스 수정"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: f5cb0dc1a37084ff
completed: 2026-12-22
---

# Fix Transient `wsholder.ErrStopping` Race Against Retiring Core Holder Generations on Reload

## Background

The lead reported that during Home Mac Canary #51 live reload (`6cec91f23bc8 -> d64e71c2d977`, PID `65899 -> 43416`) with both `agy.acp_multiplexer=true` and `codex.app_server_multiplexer=true` active (Dogfood `#257`), the first `codex.small` subagent launch immediately after reload failed with:

```text
start codex: every session holder is being stopped; no new one starts
```

(`wsholder.ErrStopping`), even though the daemon/hub was live (`h.stopping == false && h.closed == false`) and a fresh Core holder generation (`56957`, matching the new binary hash) started seconds later.

Historical timing, PIDs and settings above are incident context reported by the lead; no runtime capture is available in this ticket. The following source-level race is verified on `develop@d64e71c2d977` (also present at this ticket branch's HEAD):

1. `retireNamespace` (`agents-plugin-tool/internal/holderhub/operations.go:1041-1069`) selects mismatched/drain-only live generations (`:1041-1044`), rechecks idle/setup state under `mu` (`:1050`), and sets `g.retiring = true` (`:1061-1063`) **before** checking `finalGenerationInventory` / `coreShardReadyForShutdown` (`:1069`, `core_shard_retirement.go:15-49, 140-148`). When live multiplexed shards remain hosted on the old Core holder, `coreShardReadyForShutdown` resets `g.retiring = false` (`core_shard_retirement.go:38`).
2. `CoreShardHost.LaunchShard` (`agents-plugin-tool/internal/holderhub/core_shards.go:136-146, 203-208`) selects a compatible old-hash generation `g` from `ensureCoreShardGeneration` (`:137`) before a verified expected-hash generation exists. If the retirement sweep sets `g.retiring = true` between selection and admission recheck (`:143-145`) or during the error branch (`:203-208`), `LaunchShard` terminally returns `wsholder.ErrStopping` instead of retrying the `for` loop (`:136`) to select or boot a eligible non-retiring generation — unlike the already-correct retry arm in the same loop at `:178-184`.
3. `Hub.launchManaged` (`agents-plugin-tool/internal/holderhub/hub.go:527-570`) performs a single `ensureManagerScoped` call (`:559`) and terminally returns `wsholder.ErrStopping` when `g.retiring` is set (`:567-570`) with no retry loop, while `ensureManagerLocked` (`hub.go:407-432`) adopts `Manager.Ensure()`'s cached client (`agents-plugin-tool/internal/wsholdergo/ensure.go:453-456`) without filtering retiring generations.

## Decisions

- **Auto-confirmed autonomous bug fix (deviation from agreed reload/multiplexer continuity; `pref.drain-first-and-dogfood-batch-triage` & `pref.ticket-settlement-autonomy`):**
  - **Keep the `g.retiring = true` admission fence at `operations.go:1061-1063` unchanged:**
    - Moving `g.retiring = true` after `finalGenerationInventory` would reopen admit-between-inventory-and-`Shutdown` races codified by `TestRetirementSkipsInFlightOldAdmission` (`admission_fence_test.go:241-266`) and `TestRetirementRPCDoesNotFenceCurrentAdmission` (`admission_fence_test.go:37, 67-76`).
    - **Rejected:** Reordering `g.retiring = true` after inventory or allowing admission into a retiring generation.
  - **Retry non-stopping retiring-generation TOCTOU in `CoreShardHost.LaunchShard` (`core_shards.go:143-145, 203-208`):**
    - At the retryable pre-RPC checks, return `wsholder.ErrStopping` terminally **only** when `h.stopping || h.closed`.
    - When `!h.stopping && !h.closed` and `g.retiring || h.generations[g.record.ID] != g` is observed at pre-admission (`:143-145`) or on a pre-RPC / retryable error (`:203-208`), `continue` the existing loop (`:136`, honoring `ctx.Err()` and bounded retry / backoff if needed) to re-run `ensureCoreShardGeneration`, mirroring `:178-184`.
    - Because `coreShardGenerationEligibleLocked` (`core_shards.go:586`) already excludes `g.retiring`, re-ensuring reselects an eligible non-retiring Core generation, preferring the expected hash while retaining the authenticated compatible-hash fallback (or returns the existing `unsupported_feature` error at `:488` if no eligible generation can be obtained, preserving `TestCoreRequiredSelectsExpectedCapableAndCompatibleNonRetiring` at `core_required_test.go:1136-1139`).
    - **Do not** blind-retry at the post-RPC check (`core_shards.go:238-240`) because `ShardLaunch` (`:227-232`) has already executed.
  - **Add retiring-aware bounded retry in `Hub.launchManaged` (`hub.go:527-570`) / `ensureManagerLocked` (`hub.go:407-432`):**
    - For unpinned (`shard == nil`) pre-RPC admission, return `wsholder.ErrStopping` terminally only when `h.stopping || h.closed`; preserve the per-instance rejection contract for pinned standalone shard fixtures.
    - When `g.retiring || h.generations[g.record.ID] != g` is observed while `!h.stopping && !h.closed`, retry cleanly against a eligible non-retiring generation without busy-spinning if `Manager.Ensure()` returns the same cached retiring client (`wsholdergo/ensure.go:453-456`): ensure the retry path either selects/ensures a distinct non-retiring generation or waits/exits cleanly on `ctx.Err()` / `h.stopping || h.closed` / no-progress bound instead of tight-looping. Retry exhaustion follows (6458), and pinned calls preserve (6459).
  - **Preserve the 3-process steady-state budget (`performance.md` Rule 6, `ws-mcp.md`, `TestThreeProcessLiveGuard`):**
    - All retries must funnel through the single serialized `pick`/`Ensure` path (`ensureMu`/gate at `wsholdergo/ensure.go:437-442`), creating at most one new current-hash Core generation while the old retiring Core drains until `Shutdown` + `retireGeneration` (`operations.go:1079-1090`), never spawning speculative per-caller generations.
- **(6457) Preserve compatible-hash selection (announced; auto-confirmed from fact population):** Prefer the expected hash but allow an authenticated, capable, non-retiring compatible generation, as prescribed by `core_shards.go:602-631` and `TestCoreRequiredSelectsExpectedCapableAndCompatibleNonRetiring` (`core_required_test.go:1106-1145`). A current-hash boot is not guaranteed. **Rejected:** Requiring a fresh current-hash holder when an eligible compatible generation exists.
- **(6458) Bound no-progress retries by the existing call context (technical; auto-confirmed from fact population):** Wait for selection progress or use cancellation-aware paced retry within the existing `callContext` budget (`hub.go:267-278`); exhaustion returns `ctx.Err()` (`context.DeadlineExceeded` or `context.Canceled`), while existing non-retryable selection errors propagate unchanged. Apply this to both retrying launch paths. **Rejected:** A new retry-exhausted sentinel or arbitrary attempt-limit error; neither is needed for this internal concurrency correction.
- **(6459) Preserve pinned shard identity and drain errors (announced; auto-confirmed from fact population):** `launchManaged`'s production retry applies to unpinned calls (`shard == nil`). Preserve the existing pinned standalone-fixture rejection semantics: `core.ErrHolderDraining` for draining/dead/identity-mismatched shard instances (`hub.go:573-575`) and no automatic migration to a distinct instance. The non-nil-shard caller is test-only (`standalone_shard_test.go:405`). **Rejected:** Rebinding a pinned shard during this bug fix or replacing its drain errors with generic retry failures.
- **Compatibility tier: `T0` transparent:**
  - Pure internal daemon concurrency fix inside `internal/holderhub` (and `internal/wsholdergo` only if needed for non-retiring re-ensure). No MCP tool, wire protocol, config manifest, or on-disk schema changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` (especially Rule 6: max 3 resident `ws-mcp` processes)
  - `ai-docs/manuals/testing.md` (unified 1m/3m wait criteria, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`)
- **Live activation is out of scope:** Both multiplexers remain default false; do not enable either for verification without direct owner supervision (binding `rule.no-unsupervised-multiplexer-activation`).
- **Zero busy-spin / bounded retry:** Any retry loop must check `ctx.Err()` and `h.stopping || h.closed`, and must never spin tightly when `Manager.Ensure()` returns the same retiring generation ID.
- **Preserve admission fence & post-RPC semantics:** Never admit a new launch onto a `g.retiring == true` generation, never move `g.retiring = true` after `finalGenerationInventory`, and never blind-retry after `ShardLaunch` RPC has executed (`core_shards.go:227-240`).
- **Unified wait criteria:** New/modified tests must use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / causal barriers (no raw `time.Sleep`, `time.After`, or unbaselined timer loops).

## Prior Art

- Existing correct non-stopping retry arm: `agents-plugin-tool/internal/holderhub/core_shards.go:178-184`.
- Admission fence tests & deterministic `retirementReplyGate` helper: `agents-plugin-tool/internal/holderhub/admission_fence_test.go:19-76, 241-266`.
- Core-required selection tests: `agents-plugin-tool/internal/holderhub/core_required_test.go:1106-1145`.
- Retirement sweep & generation replacement tests: `agents-plugin-tool/internal/holderhub/generation_retirement_test.go`, `core_shard_retirement_test.go`, `core_shards_test.go`.

## Prior Decisions

- 7da714da2325 (2026-12-19, commit): "coreShardSelectionReadyLocked now refuses unresolved coreUncertain and overlapping coreInventoryInFlight passes" — bearing: constrains
- 788406e1c24e (2026-12-18, commit): "Core shard selection now verifies a fresh Core inventory, fails closed on Core inventory/authentication uncertainty" — bearing: constrains
- 261217-feat-core-holder-multitenant-shard-service (2026-12-18, commit): "Keep physical Core retirement behind setup/admission/persistence pins, correlated final inventory and local delivery/durability checks." — bearing: supports
- d7da3cfcc8fe (2026-12-16, commit): "Keep the existing authenticated wire, public interfaces, Core and PTY recovery, and shutdown ordering intact." — bearing: constrains
- 261214-feat-agy-acp-single-process-multiplexer (2026-12-15, commit): "Preserved the selection fence (h.selecting across Close and StopAllFenced)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/holderhub/core_shards.go; hub.go; regression tests |
| scope.surface | internal | Existing CoreShardHost.LaunchShard and Hub.LaunchWith; internal/holderhub and optional internal/wsholdergo changes |
| scope.new_public_symbol | no | Phase 1 modifies existing launch paths; no new exported symbol planned |
| scope.new_type_contract | no | Phase 1 preserves existing signatures and wire/store contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/holderhub/admission_fence_test.go; core_required_test.go; core_shards_test.go |
| complexity.reuse_points | confirmed | core_shards.go#L175-L184 retry arm; admission_fence_test.go#L19-L35 retirementReplyGate |
| complexity.side_effect_risk | high | Re-selection can start holder processes and overlap physical retirement |
| risk.correctness | high | Admission, shutdown, identity replacement and cancellation must remain ordered |
| risk.fit | moderate | Cached retiring client escape and compatible-hash selection require precise handling |
| risk.test | high | Regression must deterministically park selection before admission and prove bounded progress |
| risk.security_or_contract | moderate | Preserve authenticated selection, admission fence and no replay after ShardLaunch RPC |

## Phases

### Phase 1: Retry retiring-generation TOCTOU in `LaunchShard` and `launchManaged` with deterministic race regressions

1. **Fix `CoreShardHost.LaunchShard` (`agents-plugin-tool/internal/holderhub/core_shards.go:136-214`):**
   - Split the terminal `h.stopping || h.closed` check from `g.retiring || h.generations[g.record.ID] != g` at `:143-145` and `:203-208`.
   - When `h.stopping || h.closed`, return `wsholder.ErrStopping` immediately.
   - When only `g.retiring || h.generations[g.record.ID] != g`, `continue` the loop (respecting `ctx.Err()`) so `ensureCoreShardGeneration` reselects an eligible non-retiring Core generation, matching `:178-184`. Existing selection prefers the expected hash, then permits an authenticated capable compatible generation; it does not guarantee a current-hash boot (`agents-plugin-tool/internal/holderhub/core_shards.go#L450-L488`, `#L602-L608`; `core_required_test.go#L1124-L1139`).
   - Keep post-RPC check `:238-240` non-retrying.
2. **Fix `Hub.launchManaged` (`agents-plugin-tool/internal/holderhub/hub.go:407-432, 527-599`):**
   - Separate `h.stopping || h.closed` (terminal `wsholder.ErrStopping`) from `g.retiring` at `:567-570`; the existing identity-mismatch check is shard-only and returns `core.ErrHolderDraining` at `agents-plugin-tool/internal/holderhub/hub.go#L573-L575`.
   - Add retiring-aware generation selection / bounded retry so `launchManaged` transitions cleanly to a eligible non-retiring generation when the previously adopted generation enters retirement, while preventing tight busy-loops if `Manager.Ensure()` returns the same retiring client (check `ctx.Err()`, `h.stopping || h.closed`, and non-progress guard). Scope the production retry to `shard == nil`; retain pinned-instance rejection semantics under (6459). Return `ctx.Err()` on the existing call budget expiring under (6458).
3. **Deterministic regression tests (`agents-plugin-tool/internal/holderhub/`):**
   - Add a deterministic TOCTOU regression test parking launch selection before admission, then claiming retirement before resuming selection. Extend the channel/barrier pattern from `retirementReplyGate` (`admission_fence_test.go:19-35`): that helper currently gates retirement RPC replies, so it is not itself the required selection barrier, proving:
     - `LaunchShard` succeeds on a eligible non-retiring generation when `!h.stopping && !h.closed` (never returning spurious `wsholder.ErrStopping`);
     - `LaunchShard` still returns `wsholder.ErrStopping` promptly when `h.stopping || h.closed`;
     - Retiring old generation never admits the new shard and at most one new current-hash Core generation is created (preserving the 3-process budget).
   - Add matching regression tests for `launchManaged` / `LaunchWith`, covering both successful handoff to a non-retiring generation and bounded non-spinning exit with `ctx.Err()` if no non-retiring generation can be produced or the call context cancels. Exercise compatible old-hash fallback, cached retiring-client repetition, unchanged pinned-instance drain errors, and both stop/close states. Cover both retryable LaunchShard branches, and prove a post-RPC failure never causes a second ShardLaunch.
4. **Verification (from `agents-plugin-tool/`):**
   - `go test -race -count=1 ./internal/holderhub/...` (covering new tests plus `TestRetirementRPCDoesNotFenceCurrentAdmission`, `TestRetirementSkipsInFlightOldAdmission`, `TestCoreRequiredSelectsExpectedCapableAndCompatibleNonRetiring`, `TestOtherHashRetirement`, `TestCoreShardRetirement`, `TestCoreShardOverlappingBootsAndGenerationReplacement`).
   - `go test -count=1 ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
   - `go test -count=1 ./cmd/ws-mcp -run 'TestThreeProcessLiveGuard|TestSelfSpawnGuard'`.
   - `GOOS=windows GOARCH=amd64 go test -c ./internal/holderhub ./internal/wsholdergo` (verify Windows cross-compilation).

### Result (59b33e855207) - 2026-12-22

- `LaunchShard` and unpinned `LaunchWith` / PTY launches reselect when retirement or a generation identity change wins before admission. Retries use the existing serialized selection path and call context. The delay starts at 5 ms and doubles to 200 ms. Waiting releases generation pins and keeps the launch counted for Stop and Close.
- A still-accepting cached Core excluded only by retirement now signals a retry inside the hub. The selector still rejects missing capabilities and uncertain inventory, and prefers the expected hash over a verified compatible fallback. Pinned instances retain their drain errors. The retirement fence and the single `Reserve` or `ShardLaunch` mutation boundary are unchanged. T0 applies because only in-memory selection changed (`holderhub/core_shards.go:137-159,468-500`, `holderhub/hub.go:287-313,604-658`). Neither version has new wire fields or persistent records to read on reopen.
- Nine regression tests use selection barriers, controlled retry ticks and real fixture clients. Two concurrent callers landed on one expected generation with no tenants on the retiring service. The tests also cover repeated cached selections, cancellation, shutdown, replacement, pinned errors and exactly one launch after a post-RPC rejection.
- All Phase 1 verification commands passed. The holderhub race suite passed 201 top-level tests and the two-CPU stress run (`GOMAXPROCS=2 go test -race -count=5 ./internal/holderhub`) passed 1,005. All 55 wstestutil tests and both process guards passed, with zero leaked direct children in the process suite. No skips or warnings. Both Windows amd64 test binaries cross-compiled to a temporary directory. Focused tests, vet, gofmt and diff checks passed. No live multiplexer activation or Windows runtime testing.
- Full independent review of `d6709d29fa35..59b33e855207` cleared correctness, fit, tests and performance in Round 1. All four large reviewers recorded clean receipts. No open findings.
