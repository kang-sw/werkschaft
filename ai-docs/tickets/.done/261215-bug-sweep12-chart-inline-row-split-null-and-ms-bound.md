---
title: "스윕 12 R5 차트 인라인 행 중복 카운트·split null 제한 및 시간 시퀀스 분수 경계 보강"
blocked-by:
  - 261215-bug-sweep12-chart-expression-tickcount-and-test-hardening
  - 261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget
related:
  261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget: prior Sweep 12 R4 repair ticket (.done/ on impl/develop/curly-dish-await @ 277986e26250, ready/ on develop)
  261215-bug-sweep12-chart-expression-tickcount-and-test-hardening: ancestor Sweep 12 chart barrier and tickCount contract ticket (.done/ on impl/develop/curly-dish-await @ 277986e26250, ready/ on develop)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 268b2aab9c5748c3
sage-review-completeness-reviewed: 268b2aab9c5748c3
completed: 2026-12-15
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

- **Compatibility Tier — T0 transparent:** Pure frontend TypeScript chart validator/barrier and test fixes with rebuilt embedded frontend assets. Both versions read the same in-memory JSON without rewriting it (`chart.ts:415-444`, `vega-expr-barrier.ts:155-174` at `277986e26250`). No on-disk, wire, or MCP schema changes.
- **Settled Authority & Provenance (`006f68d5-01-findings.md`, `261215-bug-sweep12-chart-expression-tickcount-and-test-hardening`, `261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget`, `(3823)=a` `AGENTS.md` `### Delegation Gate`):**
  - Execute via `ticket-worker-elevated` continuing on `impl/develop/curly-dish-await` (with `277986e262504b6652ae5ccafb1d3ec46b3559f4` as ancestor and this promoted ticket commit cleanly merged from `develop`) so every R5 implementation commit carries `ticket-worker-elevated` provenance.
  - **`S12R4-I1` inline-row guard (`chart.ts:269`):** Guard `v.values` row counting with `!inValues` (`if (!inValues && own(v, "values")) st.rows += inlineRows(v.values)`). Preserve top-level/view-level `data.values` counting (`inValues === false`), top-level `spec.datasets.<name>` single-object and array counting (`chart.ts:299`), URL checks (`chart.ts:268,298`), and recursive `FORBIDDEN_KEYS` prototype-key checks (`chart.ts:264-266`). Do not relax `key === "data"` URL or prototype checks.
  - **`S12R4-I2` `split` null limit preservation (`vega-expr-barrier.ts:141-143`):** Default the `limit` argument only when `args[2] === undefined` (i.e. `args[2] === undefined ? undefined : Number(args[2])`), preserving JS / `vega-interpreter` coercion of explicit `null` to `0` (`[]`) while keeping `0`, omitted/`undefined`, positive limits, and `rejectRegExpArgs` unchanged.
  - **`S12R4-I3` time-sequence ceiling (`vega-expr-barrier.ts:39-47,94-110`).** Preserve validation of the original numeric bounds and effective step. Check direction against those bounds. For positive steps use the actual first timestamp from the corresponding local or UTC interval's `ceil(start)` after quarter checks. When `stop <= first`, the interval is empty. Otherwise reject before calling the original if `stop > first + CHART_MAX_ROWS * step * unitMs`. Keep the conservative calendar minima in `TIME_UNIT_MIN_MS`. Apply the local-time check below before forwarding the original arguments unchanged.
  - **(4850) Local interval count.** For local intervals where flooring can shorten a step, also check the actual sequence of timestamps with bounded, constant-space advancement before calling the original. Keep direct arithmetic for fixed-duration intervals. In `Asia/Kathmandu`, one hourly step took only 45 minutes on 1985-12-31 UTC. The direct comparison alone admits 10,001 dates in the Phase 1 regression.
  - **Rejected:** Using elapsed milliseconds alone as a proof of the local item count. A local offset change can invalidate that estimate even when the stop equals the calculated limit.
  - **Rejected:** Substituting `Math.trunc(start - 1) + 1` for the raw start in `checkRange` gives the wrong first second for `1001.5..10001001.5` (the first is 2000) and reverses the direction check for the empty millisecond range `-1.5..-1.25`. Subtracting the first timestamp from the stop also rounds `1e-13 - (-10000)` to 10000, losing an item.
  - **Rejected alternative:** Adding a flat `+1` fudge margin to `checkRange` was rejected because it would falsely reject valid exact 10,000-item integer ranges such as `timeSequence('milliseconds', 1, 10001)` and `timeSequence('seconds', 1000, 10001000)`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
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

- 89c6800fec (2026-12-15, commit): "Real Vega renders one mark for a single object in data.values or a named dataset. The regression exposed a zero count, so include it in the shared 10000-row cap." — bearing: constrains
- 53f9d9b820 (2026-12-15, commit): "Only root datasets entries carry inline rows, including object rows. Keep checking URL and prototype keys recursively and apply the tick cap to style names such as datasets and values." — bearing: constrains
- 261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget (2026-12-15, Result): "53f9d9b820 and 89c6800fec limit offset magnitude and date headroom checks to quarters, preserve sequence bounds, and distinguish root datasets from styles." — bearing: constrains
- 261215-bug-sweep12-chart-expression-tickcount-and-test-hardening (2026-12-15, Result): "228496025c: new frontend/src/ws-view/vega-expr-barrier.ts (installExpressionBarrier, CHART_MAX_PAD_LENGTH = 256), installed by vega-lite-classic.ts before publishing window.__wbVegaLite." — bearing: constrains
- 261215-bug-sweep12-chart-expression-tickcount-and-test-hardening (2026-12-15, Decisions): "reject zero/non-finite steps, steps whose direction never reaches `stop`, or generated lengths exceeding `CHART_MAX_ROWS` (`10000`) by throwing before allocation." — bearing: constrains `S12R4-I3`.
- 261214-feat-ws-view-vega-lite-chart-primitive (2026-12-15, Result): "Lazy bundle spine (ded045a): pinned vega@5.33.1, vega-lite@5.23.0, vega-interpreter@1.2.1 (the 1.x line pairs with vega-util 1.x / vega 5; 2.x targets vega 6)." — bearing: constrains
- 20b72c2297 (2026-12-15, commit): "Repair leaf for lead review fc8f62fe-01 (frontend slice): Important walkSpec/CHART_MAX_ROWS bypass, Minor clampViewSizes step/config.view gaps, Minor TS half of Go/TS chart scanner parity." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | chart.ts, chart-guards.test.ts, vega-expr-barrier.ts, vega-expr-barrier.test.ts, plus rebuilt embedded frontend bundles |
| scope.surface | internal | agents-plugin-tool/frontend/src/ws-view (with generated dashboard/whiteboard bundle sync) |
| scope.new_public_symbol | no | Only internal walkSpec, stringSplit, boundedTimeSequence and range helpers change |
| scope.new_type_contract | no | Preserves validateAndSanitizeChartSpec and installExpressionBarrier signatures |
| scope.test_surface | existing | Adds regression tests in chart-guards.test.ts and vega-expr-barrier.test.ts |
| complexity.reuse_points | confirmed | Reuses walkSpec inValues, inlineRows, stringSplit, checkRange validation, the pinned Vega intervals and evalSignal/sanitize test helpers |
| complexity.side_effect_risk | low | Local changes to validation and expression wrappers at 277986e26250, without state or interface changes |
| risk.correctness | moderate | Must preserve exact 10,000-row and 10,000-item boundaries across positive, negative, and coarser-unit timestamps |
| risk.fit | low | Continues cleanly on impl/develop/curly-dish-await with ticket-worker-elevated provenance |
| risk.test | low | Real Vega interpreter and sanitize helpers already exist in chart-guards.test.ts and vega-expr-barrier.test.ts |
| risk.security_or_contract | moderate | Enforces 10,000-item pre-allocation DoS ceiling and inline-data/non-regex behavioral contracts |

## Phases

### Phase 1: Fix `S12R4-I1`, `S12R4-I2`, and `S12R4-I3` with regression tests and bundle sync

1. **Branch and prerequisite continuity:**
   - Merge the promoted ticket from `develop` into `impl/develop/curly-dish-await` before dispatch. Verify the promotion commit and `277986e262504b6652ae5ccafb1d3ec46b3559f4` are ancestors, both `blocked-by` tickets are in `ai-docs/tickets/.done/` in that checkout and `955af3f41410` remains absent. R4 replaced this four-file R3 commit because its direct `delegate-implementer` run violated the Delegation Gate (`S12R3-FIT-I1` in `261215-bug-sweep12-chart-datasets-style-lint-and-lock-budget`). Check the `ticket-worker-elevated` trailers on R5 implementation commits before handoff.
2. **`S12R4-I1` — Prevent inline-row double counting (`agents-plugin-tool/frontend/src/ws-view/chart.ts:267-269`):**
   - In `walkSpec` under `key === "data"`, change `if (own(v, "values")) st.rows += inlineRows(v.values);` to `if (!inValues && own(v, "values")) st.rows += inlineRows(v.values);`.
   - Keep `own(v, "url")`, `own(v, "sequence")`, `own(v, "graticule")`, top-level `spec.datasets` single-object/array row counting (`chart.ts:294-301`), and recursive `FORBIDDEN_KEYS` prototype-key rejection (`chart.ts:264-266`) intact.
   - Add regression tests in `agents-plugin-tool/frontend/src/ws-view/chart-guards.test.ts` (and real Vega interpreter check in `vega-expr-barrier.test.ts` where helpful):
     - Top-level `datasets.data` containing 10,000 rows `[{ x: 0, values: { v: 1 } }, { x: 1 }, ...]` is accepted with exact row count `10000` (and genuine overflow control: 10,000 rows plus one additional row is rejected for exceeding `10000` rows).
     - `data.values` containing 5,001 rows `{ x: i, data: { values: { v: i } } }` reports exactly 5001 rows. A one-row control reports 1. For the separate 10,001-row overflow control use compact rows such as `{ x: i }`. Keep both overflow fixtures below 256 KiB of UTF-8 JSON and assert the 10000-row diagnostic so the byte limit cannot mask failure.
     - Confirm URL rejection (`datasets.data` or `data.url`), single-object dataset row counting, and nested prototype-key rejection remain enforced.
3. **`S12R4-I2` — Preserve explicit `null` `split` limit coercion (`agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts:141-143,173`):**
   - Update `stringSplit` so `limit` defaults to `undefined` only when `args[2] === undefined` (`args[2] === undefined ? undefined : Number(args[2])`), letting `null` coerce to `0` (`[]`) while keeping `rejectRegExpArgs` intact.
   - Add real Vega interpreter regression tests in `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.test.ts` on a one-row chart (`s = "abc"`) with calculate transforms `split(datum.s, '', <limit>)` and `length(...)` verifying:
     - Inspect the calculated mark datum after `runAsync()` and assert no captured logger errors for each successful case. Finalize each view.
     - `null` -> `[]` and length `0`
     - `0` -> `[]` and length `0`
     - omitted -> `["a", "b", "c"]` and length `3`
     - `2` -> `["a", "b"]` and length `2`
     - `RegExp` argument remains rejected with the logged regular-expression diagnostic.
4. **`S12R4-I3` — Bound effective first timestamp in `timeSequence` / `utcSequence` (`agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts:94-110`):**
   - In `boundedTimeSequence`, keep the existing known-unit guard, step normalization, quarter date/headroom checks and finite, zero-step and wrong-direction diagnostics. Check direction using `start = Number(args[1])`, `stop = Number(args[2])` and the effective step before alignment. Separate validation from counting so the old raw-length estimate cannot veto valid time ranges. Preserve the ordinary numeric `sequence` behavior and existing descending checks.
   - For positive steps obtain `first` with the pinned interval's local or UTC `ceil(start)` semantics for that unit. Do not generate a range to measure it. Allow an empty range when `stop <= first`. For `stop > first`, compare the exclusive stop directly with `first + CHART_MAX_ROWS * step * unitMs` and reject above this limit. Use the existing item-cap diagnostic. This comparison suffices for fixed-duration intervals.
   - For (4850), before accepting a local interval whose floor can shorten a step, follow pinned `d3-time@3.1.1` (`dist/d3-time.mjs:29-36,142-146`). Start at `first` and apply the unit's offset by the effective step followed by its local floor. Stop at the exclusive bound, invalid date or lack of forward progress. Reject if a strictly advancing 10,001st timestamp would be below `stop`. Use at most `CHART_MAX_ROWS` advances with constant scratch space, no range allocation and no call to the original during preflight. Keep quarter headroom checks ahead of interval operations. Forward unchanged arguments only on success.
   - Preserve the existing quarter, offset and step bounds. Use the sentinel registrar for pre-allocation checks and `evalSignal` for real interpreter checks, including empty error logs on success.
   - Add regression tests in `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.test.ts` for both `timeSequence` (local) and `utcSequence` (UTC):
     - Reject millisecond ranges `1.5..10001.5`, `1.9..10001.1`, `-10001.5..-0.5` and `-10000..1e-13` with the item-cap diagnostic and zero original calls.
     - Coarser-unit boundary overflow `('seconds', 1000.9, 10001000.1)` is rejected before calling a sentinel original function.
     - Accept millisecond ranges `1..10001`, `1.5..10001`, `-10001.5..-1.5` and second ranges `1000..10001000`, `1001.5..10001001.5`. Assert 10,000 dates in each case and the first timestamp of 2000 in the last case.
     - Accept `('milliseconds', -1.5, -1.25)` with an empty array and no direction error.
   - Isolate the timezone regression with `TZ=Asia/Kathmandu` so it cannot affect other tests. Assert `timeSequence('hours', 473365799999.5, 509365800000)` rejects before the sentinel original runs. Here `first = 473365800000` and the 10,001st timestamp would be `509364900000`. Check the same inputs with `utcSequence` return 10,000 dates and no logged errors.
5. **Rebuild embedded frontend assets and verify:**
   - Run heavy checks via `ws/exec.locked` (repo root for Node/Python, `agents-plugin-tool/` for Go):
     - `node agents-plugin-tool/frontend/build.mjs --install`
     - `npm run --prefix agents-plugin-tool/frontend typecheck`
     - `npm run --prefix agents-plugin-tool/frontend verify`
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py` and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     - Run `go test -race -count=1 -timeout 40m ./internal/wsdashboard/...` in its own locked invocation per `ai-docs/manuals/testing.md`. Separately run `go test -race -count=1 ./internal/wswhiteboard/... ./internal/frontendcontract/...`. Confirm `TestBoardJSONGoldenParity` and `TestJSTestwaitRatchet` pass, `golden-steps.json` has zero diff and `git diff --check` is clean.
   - Run independent pre-closure reviews (`code-review-lite` + `code-review-performance:medium`) before writing `### Result` and closing this ticket to `.done/`.

### Result (5e895cbb4f) - 2026-12-15

- Continued on `impl/develop/curly-dish-await` with the lead's no-rename policy. Verified both predecessors closed, promotion `fa4d9745bc30` and R4 `277986e26250` in the ancestry of `94abdd1edb`, and `955af3f41410` absent. Both R5 implementation commits carry the `ticket-worker-elevated` trailer.
- `387bf570c9` counts inline metadata once, retains recursive URL and prototype checks, and preserves the zero limit for explicit `null` in `split`. Positive time ranges use the pinned Vega interval's first timestamp and a direct exclusive-stop comparison. Local minutes and coarser units also follow at most 10,000 offset and floor steps in constant space. Numeric and descending checks and quarter safeguards remain in place. T0 is unchanged. Both versions consume the same chart JSON in memory.
- `5e895cbb4f` adds compact overflow controls, real mark and signal assertions, and sentinel checks before allocation. Isolated Kathmandu coverage includes the 1985 hour and 1919 minute offset changes. Both test files passed together and separately (21 tests).
- Rebuilt 80 frontend bundles. Package asset generation and `--check`, typecheck, frontend verification and the static contracts passed. All 4,143 default passes plus three optional tests run separately with Playwright passed. Chromium `TestWSViewChartBrowser` passed with built assets required. One existing size warning for the 1.1 MB remote-chat bundle, zero other warnings.
- Dashboard race suite with `-timeout 40m` passed (3,572 top-level passes, 25 skips). All 17 Python-dependent skips passed separately under race detection with Python 3.15. Whiteboard and frontend-contract race suites passed (1,030 top-level passes, six skips). Eight dashboard and six whiteboard opt-in, historical or fixture cases remained skipped. `TestBoardJSONGoldenParity` and `TestJSTestwaitRatchet` passed explicitly. The golden file is unchanged and `git diff --check` passed.
- Independent correctness and performance reviews of `94abdd1edb..5e895cbb4f` found no outstanding issues. The baseline quarter transform and optional R4 follow-ups remain separate. No visual changes or live swap.
