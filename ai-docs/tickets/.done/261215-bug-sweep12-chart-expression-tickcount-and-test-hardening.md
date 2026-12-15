---
title: "스윕 12 <v:chart> 표현식 생성기 우회·tickCount 상한·컴파일러 테스트·live asset 제거 경합 보강"
related:
  261214-feat-ws-view-vega-lite-chart-primitive: Immediate Review Sweep 12 findings repair (S12-I1, S12-I2, S12-I3, S12-I4, S12-M9, S12-M12)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: dd55684bdfbbf43f
sage-review-completeness-reviewed: dd55684bdfbbf43f
completed: 2026-12-15
---

# Sweep 12 `<v:chart>` Expression-Generator Guard, `tickCount` Bound, Compiler Lifecycle Tests, and Live-Asset Removal Sync

## Background

Immediate Review Sweep 12 (`0563dc8830dc4de22bb669c1c1c5ae8283893c6c..8b823baa0b82136d82e525f73543685d31379f65`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/a2e9e94e-01-findings.md`) reviewed `261214-feat-ws-view-vega-lite-chart-primitive` and returned `outcome: fix` with 0 Critical and 4 Important findings (`S12-I1` through `S12-I4`), plus tightly coupled Minor findings `S12-M9` and `S12-M12`:

1. **`S12-I1` — Bypassable expression-generator guard:** `EXPR_KEYS` (`agents-plugin-tool/frontend/src/ws-view/chart.ts:55`) and `chartExprKeys` (`agents-plugin-tool/internal/wswhiteboard/ws_view_lint.go:387`) omit `"on"` and `"clear"`, and `EXPR_SEQUENCE_CALL` (`/\bsequence\s*\(/`, `chart.ts:56`) / `chartExprSequenceRE` (`ws_view_lint.go:386`) are case-sensitive and only match literal `sequence(`. An attacker or malformed chart can freeze or OOM the view frame via `\u`-escaped identifiers (`sequen\u0063e(0, 1e9)`), `timeSequence(...)` / `utcSequence(...)`, `pad('', 4e8)`, catastrophic `regexp(...)`, or `sequence()` inside `params[].select.on` / `clear` event-stream filters.
2. **`S12-I2` — Unbounded literal `tickCount`:** Neither `walkSpec` (`chart.ts:222-314`) nor `lintChartSpecNode` (`ws_view_lint.go:601-717`) caps literal `tickCount` under `axis`, `legend`, `scale`, `config.axis*`, or `config.legend`. A literal `{"axis":{"tickCount":10000000}}` or temporal interval object `{"interval":"millisecond","step":1}` generates unbounded scenegraph/SVG ticks and freezes/OOMs the frame.
3. **`S12-I3` (+ `S12-M9`) — Untested `compiler.ts` chart mount/fallback/lifecycle path & index-less body drop:** `agents-plugin-tool/frontend/src/ws-view/runtime.test.ts` has zero `<v:chart>` tests, while `chart.test.ts:440-452` (via `controllerFixture` `bridgeOverride` at `:416-434`) tests an unreachable `bridge: null` branch. None of the production `compiler.ts` paths (missing `window.__wbVegaLite`, throwing `mountChart`, sibling survival, `render()` on mount, `refreshTheme()` forwarding, `destroy()` cleanup) are unit-tested. In addition, `compiler.ts:994` falls back to `source: ""` instead of `el.textContent || ""` when `prep.chartBlocks[chartIdx]` is absent (`S12-M9`).
4. **`S12-I4` — Stale live-snapshot race in `TestWSViewModuleDevRoot`:** `agents-plugin-tool/internal/wsdashboard/generated_assets_test.go:605-607` calls raw `os.Remove(filepath.Join(gen, wsViewVegaLiteClassicModule))` instead of the package's `removeLiveAsset` helper (`devassets_test.go:67-84`), racing the live dev-assets watcher whenever the embedded module is absent (`absent chart bundle in live root did not degrade cleanly`).

Because the repair spans >2 files across TypeScript, Go lint, and Go dashboard tests, it follows the surgical-only Delegation Gate (`(3823)=a`) as a dedicated bugfix ticket executed by `ticket-worker-elevated`.

## Decisions

All behavior below implements the already-settled `<v:chart>` bounded-generator and lifecycle contract from `261214-feat-ws-view-vega-lite-chart-primitive` (Phase 1 §3.2 and Edition `d16f784e58`) and `ai-docs/manuals/testing.md`:

- **Compatibility tier:** T0 transparent. All edits are client-side sanitizer/runtime guards, advisory Go lint checks, and unit tests; zero wire, MCP schema, store, or manifest changes.
- **S12-I1 runtime + static defense-in-depth:**
  - Runtime barrier lives in a small exported installer module (`agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts`, e.g. `installExpressionBarrier(expressionFunction)`) that `vega-lite-classic.ts` calls once before publishing `window.__wbVegaLite` and that the real-vega unit test imports directly (`vega-lite-classic.ts` assigns `window.__wbVegaLite` on import, so `node --test` cannot import it). The installer re-registers Vega expression functions via Vega's `expressionFunction` registry (verified live through `vega-interpreter` `expressionInterpreter`):
    - `sequence`, `timeSequence`, `utcSequence`: reject zero/non-finite steps, steps whose direction never reaches `stop`, or generated lengths exceeding `CHART_MAX_ROWS` (`10000`) by throwing before allocation.
    - `pad`: reject non-finite or `length > 256` by throwing before allocation.
    - `regexp`: throw `"regexp() expressions are not allowed"` at runtime (falling back to strict pattern-length `<= 128` + nested-quantifier rejection ONLY if `npm run verify` or `TestWSViewChartBrowser` proves Vega-Lite 5.23.0's compiler emits internal `regexp()` calls, documenting evidence in `### Result`).
    - Regex literals (`test(/(a+)+$/, datum.s)`, `replace(datum.s, /(a+)+$/, '')`) bypass `regexp()`: the barrier also wraps `test`, `replace`, and `split` (and any other expression function accepting a `RegExp` argument) to throw on `RegExp`-valued arguments, under the same Vega-Lite-internal-use fallback rule as `regexp`. If the interpreter resolves these builtins ahead of registered `expressionFunction` entries so the override cannot take effect, reject `regexp(`/`test(` calls and regex-literal tokens fail-closed in the static sanitizer instead and record the evidence in `### Result`; a `/`-delimited token counts as a regex literal only where an operand is expected (expression start, or after `(`, `,`, or an operator), so ordinary division such as `datum.a / 2 / datum.b` stays valid.
  - Static sanitizer (`chart.ts`) and Go lint mirror (`ws_view_lint.go`):
    - Extend `EXPR_KEYS` / `chartExprKeys` with the event-stream selector keys `"on"`, `"clear"`, `"translate"`, and `"zoom"` (string values only; boolean `translate`/`zoom` stay valid), and scan the string value of `params[].bind.legend`, since their `[...]` filters are Vega expressions.
    - Unescape JS `\uXXXX` and `\u{X...}` Unicode identifier escapes before regex matching so escaped identifiers like `sequen\u0063e(0, 1e9)` are rejected early.
    - Match case-insensitively `\b(?:(?:time|utc)?sequence|pad|regexp)\s*\(` in both `chart.ts` (fail-closed rejection error) and `ws_view_lint.go` (advisory warning).
    - Replace hardcoded `10000` / `20` in `ws_view_lint.go` lint strings with `chartMaxRows` / `chartMaxRegressionOrder` (`S12-M12`).
- **S12-I2 bounded literal `tickCount`:**
  - Define `CHART_MAX_TICK_COUNT = 100` (`chart.ts`) and `chartMaxTickCount = 100` (`ws_view_lint.go`).
  - Validate the `tickCount` key wherever it appears outside inline `values`/`datasets` (covering `axis`, `legend`, `scale`, `config.axis*`, `config.legend`, and `config.style.<name>` entries referenced via axis/legend `style`); `tickCount` has no other meaning in Vega-Lite. Allow only finite numeric `tickCount` in `[0, 100]`; reject numeric values `< 0`, `> 100`, or non-finite, and reject interval object (`{"interval": ...}`), string interval, and ExprRef (`{"expr": ...}`) forms in `chart.ts` (fail-closed) with a mirrored advisory warning in `ws_view_lint.go`.
  - Rejected: a location allow-list (`axis`/`legend`/`scale`/`config.axis*`/`config.legend`) - misses `config.style` entries carrying axis properties.
- **S12-I3 + S12-M9 compiler fallback and lifecycle test coverage:**
  - Update `agents-plugin-tool/frontend/src/ws-view/compiler.ts:994` fallback from `source: ""` to `source: el.textContent || ""` so index-less `<v:chart>` elements preserve their raw body in the error card.
  - Place new S12-I1/S12-I2 sanitizer vectors table-driven in a dedicated `agents-plugin-tool/frontend/src/ws-view/chart-guards.test.ts` (keeps `chart.test.ts` at 33.3 KiB below the 40 KiB soft limit).
  - Place new compiler-level `createView` tests in a dedicated `agents-plugin-tool/frontend/src/ws-view/chart-mount.test.ts` (avoiding growth in `runtime.test.ts` 44.0 KiB or pushing `chart.test.ts` 33.3 KiB past the 40 KiB soft limit) and replace/relabel the unreachable `bridge: null` assertion in `chart.test.ts:440-452` (and `controllerFixture` `bridgeOverride` at `:416-434`).
- **S12-I4 deterministic live-asset removal:**
  - Replace raw `os.Remove(filepath.Join(gen, wsViewVegaLiteClassicModule))` at `agents-plugin-tool/internal/wsdashboard/generated_assets_test.go:605` with `if err := removeLiveAsset(t, filepath.Join(gen, wsViewVegaLiteClassicModule)); err != nil { t.Fatal(err) }` (`removeLiveAsset` returns an `error`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Implementation Conventions (`AGENTS.md`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`: keep shipped sanitizer errors, lint advisories, and runtime code downstream-neutral.
  - `ai-docs/manuals/release-compatibility.md`: T0 transparent; preserve existing `<v:chart>` markup and valid Vega-Lite spec rendering.
  - `ai-docs/manuals/performance.md`: keep expression/tickCount checks O(spec nodes) with zero extra DOM/file I/O on normal charts.
  - `ai-docs/manuals/testing.md`: follow unified test wait criteria (no new `time.Sleep`, `time.After`, raw timers, per-test JS timeout literals, or fixed sleeps; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass).
  - `ai-docs/manuals/frontend-authoring.md`: follow TypeScript, lifecycle (`destroy`/`refreshTheme`), and `npm run verify` contract (`TestFrontendSourceContract`, `TestJSTestwaitRatchet`).
  - `ai-docs/manuals/live-ui-workflow.md` and `ai-docs/manuals/dashboard-style.md`: preserve `.wsv-chart-err` card markup and styling.
- **File size guards:** Keep `chart.ts` (currently 33.1 KiB), `chart.test.ts`, `chart-guards.test.ts`, `chart-mount.test.ts`, and `ws_view_lint.go` strictly below the 40 KiB soft limit; limit `compiler.ts` (currently 50.8 KiB) to the 1-line `S12-M9` change.
- **Go 1.23.0 module compatibility:** Do not introduce Go 1.24+ APIs (such as `t.Context()`).
- **No untagged `node` exec in Go tests:** Keep any Node/Playwright execution strictly in `//go:build browser` tests or `npm run verify`.

## Prior Decisions

- 20b72c2297 (2026-12-15, commit): "dsl.ts is inlined into frame HTML (view-frame-assets guard), so the comment opener is detected by char checks, never spelled as a string literal." — bearing: constrains
- 261214-feat-ws-view-vega-lite-chart-primitive (2026-12-15, Result): "The chart runtime (chart.ts) ships inside the lazy bundle and is exposed as window.__wbVegaLite.mountChart; compiler.ts keeps only the placeholder and a missing-renderer card." — bearing: constrains
- 0dd8040213 (2026-12-15, commit): "Skipped k == \"datasets\" in lintChartSpecNode after validating datasets.<name>.url so inline dataset row arrays are treated like data.values without redundant traversal..." — bearing: constrains
- d16f784e58 (2026-12-15, commit): "Checked Vega-Lite v5/v6 schema definitions (vega-lite-schema.json, parameter.js) to confirm VariableParameter.value is a literal unless wrapped in {expr}, while labelExpr and toggle are expression..." — bearing: constrains
- 5a31e29e9f (2026-12-15, commit): "Rejected alternative for B: a dynamic import() split. ws-view runs as a synchronous classic IIFE in opaque-origin frames, and the lazy wb-vega-lite classic script already loads before ws-view..." — bearing: constrains
- d206477058 (2026-12-15, commit): "Added release asset existence check in build-release-assets.sh and unit/route/dev-root tests covering injection ordering, immutable LAN public serving, and absent-bundle degradation." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/ws-view/vega-lite-classic.ts, vega-expr-barrier.ts (new), chart.ts, compiler.ts, chart.test.ts, chart-guards.test.ts (new), chart-mount.test.ts (new), vega-expr-barrier.test.ts (new), internal/wswhiteboard/ws_view_lint.go, ws_view_lint_test.go, internal/wsdashboard/generated_assets_test.go |
| scope.surface | cross-module | Shared frontend ws-view compiler and vega-lite-classic runtime, internal/wswhiteboard lint, and internal/wsdashboard asset tests |
| scope.new_public_symbol | no | Hardens existing __wbVegaLite, EXPR_KEYS, walkSpec, lintChartSpecNode, and compiler fallback; new chart-mount.test.ts exports no public runtime API |
| scope.new_type_contract | no | Preserves VegaLiteBridge, ChartController, and lintChartBody signatures |
| scope.test_surface | new-files | New frontend/src/ws-view/chart-mount.test.ts, chart-guards.test.ts, and vega-expr-barrier.test.ts plus updates to chart.test.ts, ws_view_lint_test.go, and generated_assets_test.go |
| complexity.reuse_points | confirmed | Reuses Vega expressionFunction registry, chart.ts walkSpec, ws_view_lint.go lintChartSpecNode, and devassets_test.go removeLiveAsset |
| complexity.side_effect_risk | moderate | Runtime expressionFunction overrides and static tickCount/expr guards could reject valid Vega-Lite specs if compiled output uses them |
| risk.correctness | moderate | Must unescape Unicode identifier escapes cleanly, preserve valid Vega-Lite compiled expressions, and cover index-less fallback in compiler.ts |
| risk.fit | moderate | Must keep chart.ts, chart.test.ts, chart-mount.test.ts, and ws_view_lint.go below 40 KiB, compiler.ts to a 1-line diff, and test waits compliant with testing.md |
| risk.test | moderate | Requires real vega + vega-interpreter execution tests, compiler mount/lifecycle tests, Go lint/dev-root tests, and targeted TestWSViewChartBrowser verification |
| risk.security_or_contract | high | Closes DoS/OOM expression-generator and tickCount bypasses inside un-CSP'd srcdoc chart frames while preserving T0 compatibility |

## Phases

### Phase 1: Harden `<v:chart>` expression/tickCount guards, add compiler lifecycle tests, and fix `TestWSViewModuleDevRoot`

- **Intended behavior:**
  1. **Runtime expression barrier (`agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts`, called from `vega-lite-classic.ts`):**
     - Export an idempotent installer that registers `expressionFunction` guards for `sequence`, `timeSequence`, `utcSequence` (bounded to `<= CHART_MAX_ROWS`, rejecting zero/non-finite steps and steps that never reach `stop`; negative steps stay valid), `pad` (bounded to `length <= 256`), `regexp` (rejected at runtime unless proven required by Vega-Lite internal compilation, in which case strictly bounded and documented in `### Result`), and `test`/`replace`/`split` (rejecting `RegExp`-valued arguments, same fallback rule); `vega-lite-classic.ts` calls it once before publishing `window.__wbVegaLite`.
     - Add `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.test.ts` importing the installer (not `vega-lite-classic.ts`) and executing real `vega` + `vega-interpreter` (`expressionInterpreter`) confirming that `sequen\u0063e(0, 1e9)`, `timeSequence(...)`, `utcSequence(...)`, `pad('', 4e8)`, `regexp(...)`, and regex literals (`test(/(a+)+$/, ...)`, `replace(..., /(a+)+$/, '')`, `split(..., /(a+)+$/)`) are stopped by the runtime barrier even if static sanitization were bypassed.
  2. **Static sanitizer & Go lint parity (`agents-plugin-tool/frontend/src/ws-view/chart.ts`, `agents-plugin-tool/internal/wswhiteboard/ws_view_lint.go`):**
     - Add `"on"`, `"clear"`, `"translate"`, and `"zoom"` (string values) to `EXPR_KEYS` and `chartExprKeys`, and scan string `params[].bind.legend`.
     - Add JS Unicode escape unescaping (`\uXXXX` and `\u{X...}`) before matching case-insensitive `\b(?:(?:time|utc)?sequence|pad|regexp)\s*\(` in both TS and Go.
     - Add `CHART_MAX_TICK_COUNT = 100` (`chart.ts`) and `chartMaxTickCount = 100` (`ws_view_lint.go`) checking the `tickCount` key wherever it appears outside `values`/`datasets` (including `config.style.<name>`), rejecting numeric values outside `[0, 100]`, non-finite numbers, interval objects (`{"interval": ...}`), string intervals, and ExprRef forms.
     - Replace hardcoded `10000` / `20` in `ws_view_lint.go` chart lint messages with `chartMaxRows` / `chartMaxRegressionOrder` (`S12-M12`).
     - Add table-driven positive and negative unit tests in `agents-plugin-tool/frontend/src/ws-view/chart-guards.test.ts` and `agents-plugin-tool/internal/wswhiteboard/ws_view_lint_test.go` covering every `S12-I1` bypass vector (`\u` escape, `timeSequence`, `utcSequence`, `pad`, `regexp`, `params[].select.on`/`clear`/`translate`/`zoom`, `bind.legend`), every `S12-I2` `tickCount` location/form (numeric `<=100` pass, numeric `>100` / negative / interval object / string / ExprRef fail, including a `config.style` entry referenced via axis `style`), and valid unaffected specs (boolean `translate`/`zoom`, negative-step `sequence`, and division such as `datum.a / 2 / datum.b` if the static regex-literal fallback is triggered).
  3. **Compiler mount/fallback/lifecycle coverage & `S12-M9` (`agents-plugin-tool/frontend/src/ws-view/compiler.ts`, `agents-plugin-tool/frontend/src/ws-view/chart-mount.test.ts`, `agents-plugin-tool/frontend/src/ws-view/chart.test.ts`):**
     - Change `compiler.ts:994` fallback from `source: ""` to `source: el.textContent || ""`.
     - Add `agents-plugin-tool/frontend/src/ws-view/chart-mount.test.ts` testing `createView` with `<v:card>` + `<v:chart>`, stubbing `__wbVegaLite` on the `WsViewGlobal` object passed to `createView` (`compiler.ts` `mountChart` reads `global.__wbVegaLite`, not `globalThis`), for: (a) absent `__wbVegaLite`, (b) throwing `mountChart`, (c) recording stub verifying `render()` after mount, `refreshTheme()` forwarding, and `destroy()` on `instance.destroy()`, and (d) index-less `<v:chart>` preserving `el.textContent`.
     - Update/replace the unreachable `bridge: null` assertion in `chart.test.ts:440-452` (and `controllerFixture` `bridgeOverride` at `:416-434`).
  4. **Deterministic absent-chart dev-root test (`agents-plugin-tool/internal/wsdashboard/generated_assets_test.go`):**
     - Replace `os.Remove(filepath.Join(gen, wsViewVegaLiteClassicModule))` at line 605 with `removeLiveAsset(t, filepath.Join(gen, wsViewVegaLiteClassicModule))`, failing the test on its returned error.
- **Deferred scope:** Remaining Sweep 12 Minor follow-ups (`S12-M1`..`S12-M8`, `S12-M10`, `S12-M11`, `S12-M13`..`S12-M15`) stay tracked as review followups on the Sweep 12 ledger commit rather than widening this repair. Under the same rule, the d3-format unbounded-width vector (`format(x, '0999999999d')` or a literal axis/legend/text `format` compiled into label expressions) and the missing cumulative cross-row bound on per-call `sequence` lengths are recorded as review follow-ups, not handled here.
- **Verification boundary:**
  - `node agents-plugin-tool/frontend/build.mjs --install` (inside `ws/exec.locked`).
  - `npm run --prefix agents-plugin-tool/frontend verify` (typecheck, `node --test` including `chart.test.ts`, `chart-guards.test.ts`, `chart-mount.test.ts`, and `vega-expr-barrier.test.ts`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`).
  - `go test -race -count=1 ./internal/wswhiteboard ./internal/wsdashboard` (inside `ws/exec.locked`) — explicitly including `TestWSViewModuleDevRoot` and `ws_view_lint` tests.
  - `go test -tags browser -count=1 -run TestWSViewChartBrowser ./internal/wswhiteboard` (inside `ws/exec.locked`, using `env.playwright-local-path`) confirming valid charts still render cleanly under the new runtime `expressionFunction` barrier.
  - `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` (or `scripts/ci-test-shard.sh verify`) and `GOOS=windows go vet ./...`.

### Result (fca15a143c) - 2026-12-15

**Landed** (`b8ea7b2648..fca15a143c`):

- `228496025c`: new `frontend/src/ws-view/vega-expr-barrier.ts` (`installExpressionBarrier`, `CHART_MAX_PAD_LENGTH = 256`), installed by `vega-lite-classic.ts` before publishing `window.__wbVegaLite`. It re-registers `sequence`/`timeSequence`/`utcSequence` (throws on non-finite bounds, zero step, a step that never reaches stop, or more than `CHART_MAX_ROWS` items; time units use per-unit minimum durations), `pad` (length and pad string at most 256), `regexp` and `test` (always rejected), and `replace`/`split` (RegExp-valued arguments rejected).
- `f4ad8dd392`: `chart.ts` adds `on`/`clear`/`translate`/`zoom` to `EXPR_KEYS` and scans string `bind.legend`. It unescapes `\uXXXX` and `\u{...}` before matching the case-insensitive `\b((?:time|utc)?sequence|pad|regexp)\s*\(`, and adds `CHART_MAX_TICK_COUNT = 100`: any `tickCount` outside inline data rows must be a finite number in `[0, 100]`. The tests are in the new `chart-guards.test.ts` and `vega-expr-barrier.test.ts`; the barrier test runs real `vega` + `vega-interpreter`.
- `16b5b74d1c`: `ws_view_lint.go` gets the same rules as advisory warnings (`chartExprForbiddenRE`, `chartUnescapeUnicode`, `chartMaxTickCount`, and an `inBind` flag for the `bind.legend` scan). S12-M12: lint strings now derive their limits from `chartMaxRows`/`chartMaxRegressionOrder`, with identical text. Adds `TestViewSchemaChartExpressionGuardAndTickCount`. `TestWSViewModuleDevRoot` now uses `removeLiveAsset`.
- `b2c54540e2`: the `compiler.ts` fallback is now `source: el.textContent || ""` (S12-M9, a 1-line diff). The new `chart-mount.test.ts` drives `createView` through four cases: absent `__wbVegaLite`, a throwing `mountChart`, the render/refreshTheme/destroy lifecycle, and an index-less chart. The test fails against the old `source: ""`. In `chart.test.ts`, the unreachable `bridge: null` half was removed and the test retitled to the sandbox-rejection case.
- `fca15a143c`: review-lite Minor fix. The barrier now looks up time units with `Object.hasOwn`.

**Decisions / evidence:**

- **Runtime overrides work, so the static regex-literal fallback was not needed.** In vega 5.33.1 / vega-interpreter 1.2.1, the interpreter's `CallExpression` resolves `$.fn[name]` (`Object.create(functionContext)`) before its builtin table, and `buildFunctions` copies `functionContext` over codegen builtins. `expressionFunction` overrides therefore take effect in both modes.
- **Vega-Lite 5.23.0 only emits `sequence()`.** It uses it in `scale/range.js` `interpolateRange` and for impute keyvals, both bounded. It never emits `regexp`/`test`/`replace`/`split`/`pad`, so `regexp` is rejected outright with no fallback.
- **`test()` is rejected entirely, not just for RegExp arguments.** Its pattern argument is always compiled to a `RegExp`, so string patterns can cause catastrophic backtracking too.
- **Barrier errors show up in the logger, not as rejections.** They do not reject `view.runAsync()`: Vega logs them through the view logger, and the barrier test asserts via a capturing logger.

**Verification:**

- `node frontend/build.mjs --install` (exec.locked): built 78 bundles.
- `npm run --prefix frontend verify`: exit 0 (typecheck; node tests 3979 pass / 0 fail / 3 skipped (pre-existing); `TestFrontendSourceContract` + `TestJSTestwaitRatchet` ok; 0 warnings).
- `go test -race -count=1 -timeout 40m ./internal/wswhiteboard ./internal/wsdashboard` (exec.locked): ok (642s / 1973s), which includes `TestWSViewModuleDevRoot` and the lint tests.
- `WS_PLAYWRIGHT_MODULE=... WS_REQUIRE_FRONTEND_BUILD=1 go test -tags browser -count=1 -run TestWSViewChartBrowser ./internal/wswhiteboard`: PASS; every valid chart rendered with `err:false` under the barrier.
- `go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`: ok. `GOOS=windows go vet` on the touched packages: clean.
- After `fca15a143c`: `npm run typecheck`, the barrier + guards node tests (6/6), and `node build.mjs --check` passed.
- Reviews: code-review-performance:medium clean; code-review-lite clean with 2 Minor findings. One is fixed in `fca15a143c`. The other, `_`-prefixed aliases such as `_sequence(` slipping past the static `\b` match, is not exploitable: the Vega parser rejects unregistered function names, and the runtime barrier catches the stripped name.
