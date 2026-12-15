---
title: "스윕 12 R5 차트 인라인 행 중복 카운트·split null 제한 및 시간 시퀀스 분수 경계 보강"
related:
  261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget: prior Sweep 12 R4 repair ticket (.done/ on impl/develop/curly-dish-await @ 277986e26250, ready/ on develop)
  261215-bug-sweep12-chart-expression-tickcount-and-test-hardening: ancestor Sweep 12 chart barrier and tickCount contract ticket (.done/ on impl/develop/curly-dish-await @ 277986e26250)
---

# Sweep 12 R5: Chart Inline-Row Double Counting, `split(..., null)` Limit Coercion, and Fractional Time-Sequence Bounds

## Background

Immediate Review Sweep 12 (`0563dc8830dc4de22bb669c1c1c5ae8283893c6c..8b823baa0b82136d82e525f73543685d31379f65`) R4 targeted re-review (`17da6bdc@f6f00df6/review-paths/006f68d5-01-findings.md` at `277986e262504b6652ae5ccafb1d3ec46b3559f4` on `impl/develop/curly-dish-await`) passed the declared full suite (`7/7` jobs, zero reruns) and closed all R2 and R3 blocking findings (`S12R3-C1`, `S12R3-I1`, `S12R3-FIT-I1`, `S12R2-I1`, `S12R2-I2`).

Three bounded Important findings remain before Sweep 12 can clear and stamp `PASS`:

1. **`S12R4-I1` (Important — inline metadata double-counts rows and rejects valid charts):** `agents-plugin-tool/frontend/src/ws-view/chart.ts:102-107,267-269,294-301,323`. Commit `89c6800fec` added single-object counting (`1` row) in `inlineRows`, and top-level `datasets.<name>` already contributes its length at line 299. Because array traversal preserves the dataset key name, a top-level dataset named `"data"` containing rows with a `values: { ... }` property re-enters `key === "data"` at line 269 with `inValues === true` and counts `v.values` a second time (rejecting a valid 10,000-row chart). Similarly, a normal `data.values` row containing a nested `data: { values: { ... } }` object double-counts every row (rejecting a valid 5,001-row chart).
2. **`S12R4-I2` (Important — `split` barrier changes explicit `null` limit from `0` to unlimited):** `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts:141-143,173`. Commit `228496025c` installed `stringSplit` with `args[2] == null ? undefined : Number(args[2])`, converting explicit `null` into `undefined` (unlimited). Original `vega-interpreter` forwards the argument to native `String.prototype.split`, where `null` coerces to `0` (`[]`). With `s = "abc"`, `split(datum.s, '', null)` changed from `[]` (length `0`) to `["a","b","c"]` (length `3`), violating the ancestor ticket's non-regex preservation contract.
3. **`S12R4-I3` (Important — fractional millisecond and coarser-unit bounds exceed the 10,000-item runtime ceiling):** `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts:39-47,94-110`. `boundedTimeSequence` estimates the item count from raw `start`, but `d3-time`'s `interval.ceil(start)` starts with `new Date(start - 1)` (which truncates `start - 1` toward zero) before advancing one unit. Consequently, `timeSequence('milliseconds', 1.5, 10001.5)` and `utcSequence('milliseconds', 1.5, 10001.5)` emit 10,001 dates (`1..10001`), and coarser units near boundaries (such as `seconds` for `1000.9..10001000.1`) also emit 10,001 items while `Math.ceil((stop - start) / (step * unitMs))` estimates 10,000.

This ticket resolves all three findings via `ticket-worker-elevated` (per `AGENTS.md` `### Delegation Gate` for 4 files) atop `impl/develop/curly-dish-await` @ `277986e262504b6652ae5ccafb1d3ec46b3559f4`.

## Decisions

- **Compatibility Tier — T0 transparent:** Pure frontend TypeScript chart validator/barrier and test fixes (plus rebuilt embedded frontend assets); zero on-disk, wire, or MCP schema changes.
- **Settled Authority & Provenance (`006f68d5-01-findings.md`, `261215-bug-sweep12-chart-expression-tickcount-and-test-hardening`, `261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget`, `(3823)=a` `AGENTS.md` `### Delegation Gate`):**
  - Execute via `ticket-worker-elevated` continuing on `impl/develop/curly-dish-await` (with `277986e262504b6652ae5ccafb1d3ec46b3559f4` as ancestor and this promoted ticket commit cleanly merged from `develop`) so every R5 implementation commit carries `ticket-worker-elevated` provenance.
  - **`S12R4-I1` inline-row guard (`chart.ts:269`):** Guard `v.values` row counting with `!inValues` (`if (!inValues && own(v, "values")) st.rows += inlineRows(v.values)`). Preserve top-level/view-level `data.values` counting (`inValues === false`), top-level `spec.datasets.<name>` single-object and array counting (`chart.ts:299`), URL checks (`chart.ts:268, 297`), and recursive `FORBIDDEN_KEYS` prototype-key checks (`chart.ts:264-266`). Do not relax `key === "data"` URL or prototype checks.
  - **`S12R4-I2` `split` null limit preservation (`vega-expr-barrier.ts:141-143`):** Default the `limit` argument only when `args[2] === undefined` (i.e. `args[2] === undefined ? undefined : Number(args[2])`), preserving JS / `vega-interpreter` coercion of explicit `null` to `0` (`[]`) while keeping `0`, omitted/`undefined`, positive limits, and `rejectRegExpArgs` unchanged.
  - **`S12R4-I3` effective first-timestamp item-cap bound (`vega-expr-barrier.ts:94-110`):** After checking finite numeric `start` and `stop` in `boundedTimeSequence`, account for `d3-time`'s `interval.ceil` truncation (`new Date(start - 1)` truncates toward zero to `Math.trunc(start - 1)`, so every `d3-time` interval's first emitted timestamp satisfies `first >= Math.trunc(start - 1) + 1`, with exact equality for `milliseconds`). Compute `const effectiveStart = Math.trunc(start - 1) + 1` and enforce `checkRange(fn, effectiveStart, stop, step, unitMs)` before invoking the original interval function so any input capable of emitting `> 10,000` items (including fractional `milliseconds` and boundary-straddling coarser units) is rejected prior to allocation while exact 10,000-item ranges remain accepted.
  - **Rejected alternative:** Adding a flat `+1` fudge margin to `checkRange` was rejected because it would falsely reject valid exact 10,000-item integer ranges such as `timeSequence('milliseconds', 1, 10001)` and `timeSequence('seconds', 1000, 10001000)`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Read the matching manuals before editing.
- Follow `rule.unified-test-wait-criteria` for every new or modified test: no per-test JS timeout literals (`node:test` `{ timeout }`) or fixed sleeps; rely on inherited harness defaults.
- Keep `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` untouched (zero golden diff; `TestBoardJSONGoldenParity` must remain green).
- **Out of scope (tracked separately per `006f68d5-01-findings.md` `## Follow-ups`):**
  - Baseline quarter `timeUnit` transform (`agents-plugin-tool/frontend/src/ws-view/chart.ts:285`).
  - Optional minor follow-ups (`chart.ts:328`, `ws_view_lint.go:390,392`, `ws_view_lint_test.go:374`, `vega-expr-barrier.test.ts:125,264`).

## Prior Decisions

- 261215-bug-sweep12-chart-expression-tickcount-and-test-hardening (2026-12-15, Decisions): Runtime Vega expression barrier must bound `timeSequence`/`utcSequence` to `<= 10,000` items before allocation and preserve valid non-regex expression calculations; inline data rows remain exempt from spec-property rejections while keeping URL and prototype-key guards. — bearing: constrains `S12R4-I1`, `S12R4-I2`, and `S12R4-I3`.
- 261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget (2026-12-15, Decisions): Restrict top-level `spec.datasets` inline-data handling to `depth === 1 && key === "datasets"` while charging `1` row for single-object entries and preserving URL/prototype checks. — bearing: constrains `S12R4-I1`.
- 261214-feat-ws-view-vega-lite-chart-primitive (2026-12-15, Result): Pinned `vega@5.33.1`, `vega-lite@5.23.0`, `vega-interpreter@1.2.1` (`d3-time` `interval.ceil` truncates `start - 1` via `new Date(start - 1)`). — bearing: constrains `S12R4-I3`.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | chart.ts, chart-guards.test.ts, vega-expr-barrier.ts, vega-expr-barrier.test.ts, plus rebuilt embedded frontend bundles |
| scope.surface | single-module | agents-plugin-tool/frontend/src/ws-view (with generated dashboard/whiteboard bundle sync) |
| scope.new_public_symbol | no | Modifies internal walkSpec, stringSplit, and boundedTimeSequence only |
| scope.new_type_contract | no | Preserves validateAndSanitizeChartSpec and installExpressionBarrier signatures |
| scope.test_surface | existing | Adds regression tests in chart-guards.test.ts and vega-expr-barrier.test.ts |
| complexity.reuse_points | confirmed | Reuses walkSpec inValues, inlineRows, stringSplit, checkRange, and evalSignal/sanitize test helpers |
| complexity.side_effect_risk | low | Surgical guard/coercion/bound fixes atop verified R4 branch 277986e26250 |
| risk.correctness | moderate | Must preserve exact 10,000-row and 10,000-item boundaries across positive, negative, and coarser-unit timestamps |
| risk.fit | low | Continues cleanly on impl/develop/curly-dish-await with ticket-worker-elevated provenance |
| risk.test | low | Real Vega interpreter and sanitize helpers already exist in chart-guards.test.ts and vega-expr-barrier.test.ts |
| risk.security_or_contract | moderate | Enforces 10,000-item pre-allocation DoS ceiling and inline-data/non-regex behavioral contracts |

## Phases

### Phase 1: Fix `S12R4-I1`, `S12R4-I2`, and `S12R4-I3` with regression tests and bundle sync

1. **Branch and prerequisite continuity:**
   - Continue on `impl/develop/curly-dish-await` atop `277986e262504b6652ae5ccafb1d3ec46b3559f4` after merging this promoted ticket commit from `develop`. Verify both `261215-bug-sweep12-chart-expression-tickcount-and-test-hardening` and `261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget` are in `ai-docs/tickets/.done/` on the branch and `955af3f41410` remains absent.
2. **`S12R4-I1` — Prevent inline-row double counting (`agents-plugin-tool/frontend/src/ws-view/chart.ts:267-269`):**
   - Change line 269 from `if (own(v, "values")) st.rows += inlineRows(v.values);` to `if (!inValues && own(v, "values")) st.rows += inlineRows(v.values);`.
   - Keep `own(v, "url")`, `own(v, "sequence")`, `own(v, "graticule")`, top-level `spec.datasets` single-object/array row counting (`chart.ts:294-301`), and recursive `FORBIDDEN_KEYS` prototype-key rejection (`chart.ts:264-266`) intact.
   - Add regression tests in `agents-plugin-tool/frontend/src/ws-view/chart-guards.test.ts` (and real Vega interpreter check in `vega-expr-barrier.test.ts` where helpful):
     - Top-level `datasets.data` containing 10,000 rows `[{ x: 0, values: { v: 1 } }, { x: 1 }, ...]` is accepted with exact row count `10000` (and genuine overflow control: 10,000 rows plus one additional row is rejected for exceeding `10000` rows).
     - `data.values` containing 5,001 rows `{ x: i, data: { values: { v: i } } }` is accepted with exact row count `5001`, a 1-row control reports exact row count `1`, and a 10,001-row control is rejected.
     - Confirm URL rejection (`datasets.data` or `data.url`), single-object dataset row counting, and nested prototype-key rejection remain enforced.
3. **`S12R4-I2` — Preserve explicit `null` `split` limit coercion (`agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts:141-143,173`):**
   - Update `stringSplit` so `limit` defaults to `undefined` only when `args[2] === undefined` (`args[2] === undefined ? undefined : Number(args[2])`), letting `null` coerce to `0` (`[]`) while keeping `rejectRegExpArgs` intact.
   - Add real Vega interpreter regression tests in `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.test.ts` on a one-row chart (`s = "abc"`) with calculate transforms `split(datum.s, '', <limit>)` and `length(...)` verifying:
     - `null` -> `[]` and length `0`
     - `0` -> `[]` and length `0`
     - omitted -> `["a", "b", "c"]` and length `3`
     - `2` -> `["a", "b"]` and length `2`
     - `RegExp` argument remains rejected.
4. **`S12R4-I3` — Bound effective first timestamp in `timeSequence` / `utcSequence` (`agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts:94-110`):**
   - In `boundedTimeSequence`, validate `start = Number(args[1])` and `stop = Number(args[2])` are finite (retaining `checkRange`'s non-finite error behavior), compute `const effectiveStart = Math.trunc(start - 1) + 1`, and pass `effectiveStart` to `checkRange(fn, effectiveStart, stop, step, unitMs)` before calling `orig(...)`.
   - Confirm quarter-date checks and non-positive/non-finite step validation remain intact.
   - Add regression tests in `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.test.ts` for both `timeSequence` (local) and `utcSequence` (UTC):
     - Fractional millisecond overflows `('milliseconds', 1.5, 10001.5)`, `('milliseconds', 1.9, 10001.1)`, and `('milliseconds', -10001.5, -0.5)` are rejected **before** calling a sentinel original function (verifying zero invocation / pre-allocation refusal).
     - Coarser-unit boundary overflow `('seconds', 1000.9, 10001000.1)` is rejected before calling a sentinel original function.
     - Exact 10,000-item ranges `('milliseconds', 1, 10001)`, `('milliseconds', 1.5, 10001)`, `('milliseconds', -10001.5, -1.5)`, and `('seconds', 1000, 10001000)` remain accepted and return `10000` dates in the real Vega interpreter.
5. **Rebuild embedded frontend assets and verify:**
   - Run heavy checks via `ws/exec.locked` (repo root for Node/Python, `agents-plugin-tool/` for Go):
     - `node agents-plugin-tool/frontend/build.mjs --install`
     - `npm run --prefix agents-plugin-tool/frontend typecheck`
     - `npm run --prefix agents-plugin-tool/frontend verify`
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py` and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     - `git diff --check` clean; `go test -race -count=1 ./internal/wsdashboard/... ./internal/wswhiteboard/... ./internal/frontendcontract/...` (confirming `TestBoardJSONGoldenParity` and `TestJSTestwaitRatchet` pass with zero changes to `golden-steps.json`).
   - Run independent pre-closure reviews (`code-review-lite` + `code-review-performance:medium`) before writing `### Result` and closing this ticket to `.done/`.
