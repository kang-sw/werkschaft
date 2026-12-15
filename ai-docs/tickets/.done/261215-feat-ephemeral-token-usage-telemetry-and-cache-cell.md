---
title: "에페메랄 토큰 사용량 텔레메트리 합산 및 표 캐시 입력 표시"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 89ba27e225cf49f0
sage-review-completeness-reviewed: 89ba27e225cf49f0
completed: 2026-12-15
---

# Ephemeral Token Usage Telemetry and Cache Cell

## Background

Ephemeral pool calls already accumulate normalized token usage for their audit
rows, but that usage is not forwarded to the daemon-wide harness token matrix.
As a result, ephemeral Claude, Codex, and AgY calls are absent from the
existing usage tables, and the audit table's token cell hides cache-read and
cache-write input. Add the narrow telemetry bridge and expose the complete
input-side total while preserving the existing RAM-first usage path and audit
metadata conventions.

## Decisions

- Owner decision `(4670)=a`: land this as an urgent pre-v0.55.9-cut pure-T0
  patch. The compatibility verdict is **T0**: there are zero MCP, `/mcp`
  hello, config, or schema changes; the patch reuses the additive v0.55.8
  `harness_token_usage_buckets` and `harness_token_usage_daily` tables
  (`agents-plugin-tool/internal/wsmeta/store.go:608-623,647-664`), with zero
  hot-path I/O through the existing RAM fold and 30-second debounced WAL flush
  (`agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go:16,259-305`).
  An empty `ReplyID` skips `recordSessionUsageLocked`, so parent-session turn
  counts remain untouched (`agents-plugin-tool/internal/wsdashboard/session_usage.go:179-185`);
  an empty `ProjectRoot` skips workspace resolution
  (`agents-plugin-tool/internal/wsdashboard/plan_usage_daily.go:216-226,333-339`).
  Double counting is ruled out across Claude `--no-session-persistence`, Codex
  `ephemeral=true`, and AgY isolated state-dir calls; the production files are below the 80 KiB advisory threshold. Fact correction
  at promotion: ephemeral_pool_test.go is already 83,255 B (above 81,920 B),
  while several other test/frontend files are below 40 KiB; new pool tests
  therefore go in a focused sibling file. The
  existing pool option/new-pool seam, five usage-bearing `Execute` terminal
  sites, and `runTurn` usage fold are at
  `agents-plugin-tool/internal/wsagent/ephemeral_pool.go:126-157,315-376,628-704,1024-1032`;
  slot resolution and default-slot normalization are at
  `agents-plugin-tool/internal/wsagent/ephemeral_pool_start.go:162-181` and
  `agents-plugin-tool/internal/wsagent/account_slots.go:18-26`; dashboard
  forwarding, pool construction, and daemon binding are at
  `agents-plugin-tool/cmd/ws-mcp/dashboard.go:201-226,303-308,626-627`.

- Owner confirmation `(4673)=ok`: Record partial token usage from failed,
  timed-out, cancelled, and schema-rejected ephemeral calls whenever non-nil,
  non-zero usage is reported. Upstream provider quotas already consumed those
  tokens; all-zero and nil deltas remain no-ops. Rejected: recording only
  succeeded calls, which would under-report consumed provider quota.
- Owner confirmation `(4674)=ok`: Prefer the mapper-reported model captured in
  `runTurn` when available, falling back to `slot.key.model`, and normalize
  `slot.key.accountSlotID` through `storedAccountSlotID` (`"default"` -> `""`).
  This avoids `(unknown)` model buckets and splitting default-account buckets
  across `""` and `"default"` primary keys. Rejected: using raw `slot.key`
  model and account fields, which creates those bucket splits and unknown-model
  rows.
- Owner confirmation `(4675)=ok`: Fold Werk ephemeral tokens into the harness
  token matrix (`tokenBuckets` / `harnessDaily`) only, excluding
  `werk_model_usage_daily`. Ephemeral pool calls lack per-request USD cost
  metadata; skipping the cost-specific table preserves pure-T0 compatibility
  and zero extra I/O. Rejected: writing these calls to
  `werk_model_usage_daily`, which has no valid per-request cost metadata for
  them and would expand the compatibility and I/O surface.

- Technical clarification (4676): In werkLoop.emit, guard only the legacy
  p.onUsage cost callback with !p.ephemeral; retain mapper TokenUsages delivery
  for all loops. Rejected: mutating the shared WerkBackend callback in dashboard
  wiring, which could disable normal runner cost accounting. This implements
  confirmed (4675) without changing ordinary Werk usage.
- Technical clarification (4677): Put new pool telemetry tests in
  internal/wsagent/ephemeral_pool_token_usage_test.go. Rejected: growing the
  existing 83,255 B ephemeral_pool_test.go beyond its current size.
- Technical clarification (4678): Accumulate normalized usage by resolved model
  within each runTurn and emit each aggregate once at its Execute terminal
  outcome; keep the existing combined audit total unchanged. Resolve model per
  delta from mapper then slot.key.model; if both are empty, retain the usage
  for the dashboard existing (unknown) fallback. Rejected: assigning all models
  to the last observed model or dropping consumed tokens with no model, which
  loses attribution or violates confirmed (4673). Terminal emission preserves
  partial/error reporting and avoids an unbounded per-event retained slice.

- Technical clarification (4679): Apply the new tooltip to the table row token
  cell only; cite the detail view as the existing metadata formatter reference.
  Rejected: expanding detail-view behavior, which is unnecessary to expose the
  currently hidden cache input in the table.

- Technical clarification (4680): Adapt
  TestWerkLoopReportsUsageWithTurnPinnedOpenAIAccount in
  internal/wsagent/werk_usage_test.go to a normal loop, preserving its two
  cost callbacks and turn-pinned account assertions; separately test ephemeral
  mapper delivery without the legacy cost callback. Rejected: retaining the
  Ephemeral:true cost-callback expectation, which conflicts with (4675)/(4676),
  or deleting the account-pinning regression coverage.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261210-feat-context-bar-morph-and-scoped-telemetry (2026-12-11, commit): "Keep dashboard sanitization, global bucket/daily aggregation and flush unchanged; additive fields prepare the later isolated session ledger (T0)." — bearing: constrains
- 261205-feat-retention-180d-usage-rollup-and-compaction-native-discard (2026-12-06, commit): "Measurement: delta recording and steady reads add zero wsstate wrapper file operations; commit observers prove one source+daily+workspace transaction per contributing flush" — bearing: constrains
- 261204-feat-pooled-compaction-self-fallback-2phase-timeout-and-default (2026-12-04, commit): "Retain gate ownership across timeout recovery. If Send is pending, close the process and join Send rather than Interrupt/reset" — bearing: constrains
- 261201-feat-ws-ephemeral-pool-audit-ui (2026-12-01, commit): "Recorded all EphemeralPool.Execute transitions and per-turn Event.TokenUsages sums (T9) into a pool-owned RAM-only EphemeralCallLog" — bearing: supports
- 261201-feat-ws-ephemeral-pool-audit-ui (2026-12-01, commit): "Follows frontend minimal-update and idle-safety rules: closed popover syncs badge purely from ephemeral-calls SSE events with 0 HTTP fetches and 0 timers; open popover patches table rows in-place" — bearing: constrains
- 5161a755 (2026-11-30, commit): "Compatibility tier: T0 — wsmeta SchemaVersion stays 1 with additive CREATE TABLE IF NOT EXISTS harness_token_usage_buckets, and /rail/usage?history=1 adds an optional tokenMatrix member" — bearing: supports
- ef609493 (2026-12-13, commit): "Owner approved Pure T0 consumer-only salvage, including removing the obsolete 2048-byte field limit; no MCP, config, store, or required schema changes." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/ephemeral_pool.go, agents-plugin-tool/internal/wsagent/werk_loop.go, agents-plugin-tool/cmd/ws-mcp/dashboard.go, agents-plugin-tool/frontend/src/lib/ephemeral-audit-logic.ts, agents-plugin-tool/frontend/src/ephemeral-audit.ts, agents-plugin-tool/internal/wsagent/ephemeral_pool_token_usage_test.go, agents-plugin-tool/internal/wsagent/werk_usage_test.go, agents-plugin-tool/internal/wsdashboard/session_usage_test.go, agents-plugin-tool/frontend/src/lib/ephemeral-audit-logic.test.ts |
| scope.surface | cross-module | EphemeralPoolOptions.OnTokenUsage in internal/wsagent wired via cmd/ws-mcp/dashboard.go to Daemon.RecordHarnessTokenUsage in internal/wsdashboard, plus frontend/src/ audit table UI |
| scope.new_public_symbol | yes | EphemeralPoolOptions.OnTokenUsage in agents-plugin-tool/internal/wsagent/ephemeral_pool.go |
| scope.new_type_contract | no | reuses existing wsagent.TokenUsageDelta, wsdashboard.HarnessTokenUsageDelta, EphemeralCallUsage, and wsmeta harness_token_usage_buckets / harness_token_usage_daily tables |
| scope.test_surface | new-files | agents-plugin-tool/internal/wsagent/ephemeral_pool_token_usage_test.go, agents-plugin-tool/internal/wsagent/werk_usage_test.go, agents-plugin-tool/internal/wsdashboard/session_usage_test.go, agents-plugin-tool/frontend/src/lib/ephemeral-audit-logic.test.ts |
| complexity.reuse_points | confirmed | callHarnessTokenUsage in cmd/ws-mcp/dashboard.go#L201-L227, storedAccountSlotID in internal/wsagent/account_slots.go#L20-L26, formatCompactToken and formatUsageMeta in frontend/src/lib/ephemeral-audit-logic.ts#L184-L205, setAttr/dirty-check in frontend/src/ephemeral-audit.ts#L94-L98,L547 |
| complexity.side_effect_risk | moderate | callback invokes at all 5 Execute terminal sites including timedOut async-handoff branch, shares WerkBackend with Runner in cmd/ws-mcp/dashboard.go#L297-L308, and patches live table rows in frontend |
| risk.correctness | moderate | must avoid double-counting or dropping partial deltas on timedOut/failed/schema-rejected paths, capture mapper model across multi-delta turns, and preserve Werk non-werk_model_usage_daily boundary |
| risk.fit | moderate | must match Runner emitTokenUsages normalization of storedAccountSlotID and empty ReplyID/ProjectRoot, and preserve formatTokensCell compact input+cache/output semantics |
| risk.test | moderate | requires fake-backend coverage for all 5 terminal states, empty-ReplyID regression guard, and frontend formatter tests under wstestutil wait and node:test rules |
| risk.security_or_contract | low | pure T0 additive telemetry reusing existing localhost-gated audit UI and RAM-first matrix buckets with zero MCP, schema, config, or wire payload additions |

## Phases

### Phase 1: Bridge ephemeral usage and show cache-aware token cells

Implement the single bounded slice below; do not add a second phase or reopen
the settled technical decisions without a new Owner decision.

1. In `agents-plugin-tool/internal/wsagent/ephemeral_pool.go`, add
   `OnTokenUsage func(TokenUsageDelta)` to `EphemeralPoolOptions`, store it in
   an unexported pool field, and add a helper invoked at all five
   usage-bearing terminal sites in `Execute` (timed-out, failed,
   schema-rejected, and both succeeded finishes). The helper must carry
   `storedAccountSlotID` normalization, preserve a mapper-reported model with
   the slot-key fallback path, pass empty `ReplyID` and `ProjectRoot` for
   ephemeral calls, and avoid double counting. Record non-nil, non-zero usage
   from every terminal outcome; all-zero and nil deltas are no-ops. Fold Werk
   ephemeral usage into the harness matrix only, never
   `werk_model_usage_daily`. In
   `agents-plugin-tool/cmd/ws-mcp/dashboard.go`, bind the callback with the
   one-line option `OnTokenUsage: callHarnessTokenUsage`. In
   `agents-plugin-tool/internal/wsagent/werk_loop.go`, suppress only the legacy
   `p.onUsage` cost callback when `p.ephemeral` is true; keep mapper token events
   and normal-loop cost accounting intact. Preserve per-model aggregates and
   combined audit totals as specified in (4678).
2. In
   `agents-plugin-tool/frontend/src/lib/ephemeral-audit-logic.ts`, make
   `formatTokensCell` render `(input + cache_read + cache_write) / output`
   using the existing compact-token formatter and null/empty fallback. In
   `agents-plugin-tool/frontend/src/ephemeral-audit.ts`, add a dirty-checked
   `title` tooltip on the table row token cell using the existing
   `formatUsageMeta(call.usage, "")`
   convention; add zero new i18n keys. The existing formatter and row/detail
   call sites are at
   `agents-plugin-tool/frontend/src/lib/ephemeral-audit-logic.ts:184-204` and
   `agents-plugin-tool/frontend/src/ephemeral-audit.ts:513-550,818-835`.
   The detail site is the existing metadata-formatting reference; this patch
   changes the table row token cell only.
3. Add focused, independently runnable tests in
   `agents-plugin-tool/internal/wsagent/ephemeral_pool_token_usage_test.go`,
   `agents-plugin-tool/internal/wsdashboard/session_usage_test.go` (including
   the empty-`ReplyID` regression guard),
   `agents-plugin-tool/internal/wsagent/werk_usage_test.go` (adapt
   `TestWerkLoopReportsUsageWithTurnPinnedOpenAIAccount` per (4680)), and
   `agents-plugin-tool/frontend/src/lib/ephemeral-audit-logic.test.ts`.
   Cover per-model and missing-model attribution, every usage-bearing terminal
   outcome, normalized default accounts, nil/zero usage, and the Werk ephemeral
   cost-callback suppression with normal-loop accounting preserved.
   Go tests must use `wstestutil.Wait`, `WaitSignal`, `WaitContext`, or
   `WaitDeadline` for positive waits, with fake-clock or short-timeout helpers
   for timeout paths and causal barriers for negative checks; do not add
   sleeps, raw timers, or unbounded deadline loops. Frontend tests must use
   condition-based waits and inherited harness defaults, with no fixed sleeps
   or per-test timeout literals.

Verification is bounded to the changed contracts: run the focused Go tests and
frontend unit test, including the existing named Werk account-pinning test
`TestWerkLoopReportsUsageWithTurnPinnedOpenAIAccount`, the applicable TypeScript/build checks, and `git diff
--check`. Use host-neutral execution: first inspect local `exec.lock_profiles`
with `ws/config.get`; run heavy checks with `ws/exec.locked` using a profile
returned by that local setting when one exists, or omit `profile` for local
execution. Do not hardcode a machine-specific remote profile name.

### Result (2846445a16) - 2026-12-15

- Completed the T0 bridge and cache-aware audit row in `5d9acd1bff..2846445a16`. All five terminal paths report once per resolved model before cleanup. The pool clock timestamps each group at completion and the existing dashboard bridge counts one turn per group. The audit row keeps a single combined total.
- Empty session and project identity keep these deltas out of parent turns and workspace resolution. Normal Werk cost accounting remains active. The unchanged v0.55.8 bucket and daily tables accept the same additive writes on upgrade, downgrade and reopen (`internal/wsmeta/store.go:608-623,647-664`, `internal/wsmeta/harness_usage.go:144-211`, `internal/wsdashboard/plan_usage_token_matrix.go:261-305`). No schema, MCP, config or wire changes.
- Go 1.23.0 passed 30 focused top-level tests across `internal/wsagent`, `internal/wsdashboard`, `cmd/ws-mcp` and `internal/wstestutil`. These include `TestWerkLoopReportsUsageWithTurnPinnedOpenAIAccount`, the Go wait ratchet and Windows static guards, and the existing audit zero-file-touch check. The five new or adapted Go tests and nine subtests passed under `-race`. No skips, warnings or baseline additions.
- `node --test src/lib/ephemeral-audit-logic.test.ts` passed 10/10. `npm run --prefix frontend verify` passed both TypeScript checks, 4,183 tests with zero skips, and source and JS wait guards. Both `node frontend/build.mjs --install` and `--check` passed, with two size warnings total for the unrelated 1.1 MB `remote-chat.mjs` bundle. Package asset generation and parity, `gofmt -l` and `git diff --check` passed.
- Isolated Chromium rendered `2.4k / 60` for 800 input, 1,200 cache read, 400 cache write and 60 output. The title retained the raw breakdown. An unchanged refresh made zero token-cell mutations and missing usage cleared the title. The first smoke fixture omitted the required effort string. The corrected fixture passed without production changes. No live daemon swap or broad browser suite was run.
- Independent `code-review-lite` and `code-review-performance:medium` reviews of `5d9acd1bff..2846445a16` were clean. Neither reviewer identified outstanding findings.
