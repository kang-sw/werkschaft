---
title: "스윕 12 <v:chart> 표현식 생성기 우회·tickCount 상한·컴파일러 테스트·live asset 제거 경합 보강"
related:
  261214-feat-ws-view-vega-lite-chart-primitive: Immediate Review Sweep 12 findings repair (S12-I1, S12-I2, S12-I3, S12-I4, S12-M9, S12-M12)
---

# Sweep 12 `<v:chart>` Expression-Generator Guard, `tickCount` Bound, Compiler Lifecycle Tests, and Live-Asset Removal Sync

## Background

Immediate Review Sweep 12 (`0563dc8830dc4de22bb669c1c1c5ae8283893c6c..8b823baa0b82136d82e525f73543685d31379f65`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/a2e9e94e-01-findings.md`) reviewed `261214-feat-ws-view-vega-lite-chart-primitive` and returned `outcome: fix` with 0 Critical and 4 Important findings (`S12-I1` through `S12-I4`), plus tightly coupled Minor findings `S12-M9` and `S12-M12`:

1. **`S12-I1` — Bypassable expression-generator guard:** `EXPR_KEYS` (`agents-plugin-tool/frontend/src/ws-view/chart.ts:55`) and `chartExprKeys` (`agents-plugin-tool/internal/wswhiteboard/ws_view_lint.go:387`) omit `"on"` and `"clear"`, and `EXPR_SEQUENCE_CALL` (`/\bsequence\s*\(/`, `chart.ts:56`) / `chartExprSequenceRE` (`ws_view_lint.go:386`) are case-sensitive and only match literal `sequence(`. An attacker or malformed chart can freeze or OOM the view frame via `\u`-escaped identifiers (`sequen\u0063e(0, 1e9)`), `timeSequence(...)` / `utcSequence(...)`, `pad('', 4e8)`, catastrophic `regexp(...)`, or `sequence()` inside `params[].select.on` / `clear` event-stream filters.
2. **`S12-I2` — Unbounded literal `tickCount`:** Neither `walkSpec` (`chart.ts:222-314`) nor `lintChartSpecNode` (`ws_view_lint.go:601-717`) caps literal `tickCount` under `axis`, `legend`, `scale`, `config.axis*`, or `config.legend`. A literal `{"axis":{"tickCount":10000000}}` or temporal interval object `{"interval":"millisecond","step":1}` generates unbounded scenegraph/SVG ticks and freezes/OOMs the frame.
3. **`S12-I3` (+ `S12-M9`) — Untested `compiler.ts` chart mount/fallback/lifecycle path & index-less body drop:** `agents-plugin-tool/frontend/src/ws-view/runtime.test.ts` has zero `<v:chart>` tests, while `chart.test.ts:398-419` tests an unreachable `{ bridge: null }` branch. None of the production `compiler.ts` paths (missing `window.__wbVegaLite`, throwing `mountChart`, sibling survival, `render()` on mount, `refreshTheme()` forwarding, `destroy()` cleanup) are unit-tested. In addition, `compiler.ts:994` falls back to `source: ""` instead of `el.textContent || ""` when `prep.chartBlocks[chartIdx]` is absent (`S12-M9`).
4. **`S12-I4` — Stale live-snapshot race in `TestWSViewModuleDevRoot`:** `agents-plugin-tool/internal/wsdashboard/generated_assets_test.go:605-607` calls raw `os.Remove(filepath.Join(gen, wsViewVegaLiteClassicModule))` instead of the package's `removeLiveAsset` helper (`devassets_test.go:67-84`), racing the live dev-assets watcher whenever the embedded module is absent (`absent chart bundle in live root did not degrade cleanly`).

Because the repair spans >2 files across TypeScript, Go lint, and Go dashboard tests, it follows the surgical-only Delegation Gate (`(3823)=a`) as a dedicated bugfix ticket executed by `ticket-worker-elevated`.

## Decisions

All behavior below implements the already-settled `<v:chart>` bounded-generator and lifecycle contract from `261214-feat-ws-view-vega-lite-chart-primitive` (Phase 1 §3.2 and Edition `d16f784e58`) and `ai-docs/manuals/testing.md`:

- **Compatibility tier:** T0 transparent. All edits are client-side sanitizer/runtime guards, advisory Go lint checks, and unit tests; zero wire, MCP schema, store, or manifest changes.
- **S12-I1 runtime + static defense-in-depth:**
  - Runtime barrier in `agents-plugin-tool/frontend/src/ws-view/vega-lite-classic.ts` runs once before publishing `window.__wbVegaLite`, re-registering Vega expression functions via Vega's `expressionFunction` registry (verified live through `vega-interpreter` `expressionInterpreter`):
    - `sequence`, `timeSequence`, `utcSequence`: reject non-finite/non-positive step or generated lengths exceeding `CHART_MAX_ROWS` (`10000`) by throwing before allocation.
    - `pad`: reject non-finite or `length > 256` by throwing before allocation.
    - `regexp`: throw `"regexp() expressions are not allowed"` at runtime (falling back to strict pattern-length `<= 128` + nested-quantifier rejection ONLY if `npm run verify` or `TestWSViewChartBrowser` proves Vega-Lite 5.23.0's compiler emits internal `regexp()` calls, documenting evidence in `### Result`).
  - Static sanitizer (`chart.ts`) and Go lint mirror (`ws_view_lint.go`):
    - Extend `EXPR_KEYS` / `chartExprKeys` with `"on"` and `"clear"`.
    - Unescape JS `\uXXXX` and `\u{X...}` Unicode identifier escapes before regex matching so escaped identifiers like `sequen\u0063e(0, 1e9)` are rejected early.
    - Match case-insensitively `\b(?:(?:time|utc)?sequence|pad|regexp)\s*\(` in both `chart.ts` (fail-closed rejection error) and `ws_view_lint.go` (advisory warning).
    - Replace hardcoded `10000` / `20` in `ws_view_lint.go` lint strings with `chartMaxRows` / `chartMaxRegressionOrder` (`S12-M12`).
- **S12-I2 bounded literal `tickCount`:**
  - Define `CHART_MAX_TICK_COUNT = 100` (`chart.ts`) and `chartMaxTickCount = 100` (`ws_view_lint.go`).
  - Under `axis`, `legend`, `scale`, `config.axis*` (key `axis` or prefix `axis`), and `config.legend` (outside `values`/`datasets`), allow only finite numeric `tickCount` in `[0, 100]`; reject numeric values `< 0`, `> 100`, or non-finite, and reject interval object (`{"interval": ...}`) and string interval forms in `chart.ts` (fail-closed) with a mirrored advisory warning in `ws_view_lint.go`.
- **S12-I3 + S12-M9 compiler fallback and lifecycle test coverage:**
  - Update `agents-plugin-tool/frontend/src/ws-view/compiler.ts:994` fallback from `source: ""` to `source: el.textContent || ""` so index-less `<v:chart>` elements preserve their raw body in the error card.
  - Place new compiler-level `createView` tests in a dedicated `agents-plugin-tool/frontend/src/ws-view/chart-mount.test.ts` (avoiding growth in `runtime.test.ts` 45.1 KiB or pushing `chart.test.ts` 33.3 KiB past the 40 KiB soft limit) and replace/relabel the unreachable `bridge: null` assertion in `chart.test.ts:398-419`.
- **S12-I4 deterministic live-asset removal:**
  - Replace raw `os.Remove(filepath.Join(gen, wsViewVegaLiteClassicModule))` at `agents-plugin-tool/internal/wsdashboard/generated_assets_test.go:605` with `removeLiveAsset(t, filepath.Join(gen, wsViewVegaLiteClassicModule))`.

## Constraints

- **Implementation Conventions (`AGENTS.md`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`: keep shipped sanitizer errors, lint advisories, and runtime code downstream-neutral.
  - `ai-docs/manuals/release-compatibility.md`: T0 transparent; preserve existing `<v:chart>` markup and valid Vega-Lite spec rendering.
  - `ai-docs/manuals/performance.md`: keep expression/tickCount checks O(spec nodes) with zero extra DOM/file I/O on normal charts.
  - `ai-docs/manuals/testing.md`: follow unified test wait criteria (no new `time.Sleep`, `time.After`, raw timers, per-test JS timeout literals, or fixed sleeps; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass).
  - `ai-docs/manuals/frontend-authoring.md`: follow TypeScript, lifecycle (`destroy`/`refreshTheme`), and `npm run verify` contract (`TestFrontendSourceContract`, `TestJSTestwaitRatchet`).
  - `ai-docs/manuals/live-ui-workflow.md` and `ai-docs/manuals/dashboard-style.md`: preserve `.wsv-chart-err` card markup and styling.
- **File size guards:** Keep `chart.ts`, `chart.test.ts`, `chart-mount.test.ts`, and `ws_view_lint.go` strictly below the 40 KiB soft limit; limit `compiler.ts` (currently 50.8 KiB) to the 1-line `S12-M9` change.
- **Go 1.23.0 module compatibility:** Do not introduce Go 1.24+ APIs (such as `t.Context()`).
- **No untagged `node` exec in Go tests:** Keep any Node/Playwright execution strictly in `//go:build browser` tests or `npm run verify`.

## Phases

### Phase 1: Harden `<v:chart>` expression/tickCount guards, add compiler lifecycle tests, and fix `TestWSViewModuleDevRoot`

- **Intended behavior:**
  1. **Runtime expression barrier (`agents-plugin-tool/frontend/src/ws-view/vega-lite-classic.ts`):**
     - Install idempotent `expressionFunction` guards before publishing `window.__wbVegaLite` for `sequence`, `timeSequence`, `utcSequence` (bounded to `<= CHART_MAX_ROWS`, rejecting zero/non-finite step), `pad` (bounded to `length <= 256`), and `regexp` (rejected at runtime unless proven required by Vega-Lite internal compilation, in which case strictly bounded and documented in `### Result`).
     - Add a unit test executing real `vega` + `vega-interpreter` (`expressionInterpreter`) confirming that `sequen\u0063e(0, 1e9)`, `timeSequence(...)`, `utcSequence(...)`, `pad('', 4e8)`, and `regexp(...)` are stopped by the runtime barrier even if static sanitization were bypassed.
  2. **Static sanitizer & Go lint parity (`agents-plugin-tool/frontend/src/ws-view/chart.ts`, `agents-plugin-tool/internal/wswhiteboard/ws_view_lint.go`):**
     - Add `"on"` and `"clear"` to `EXPR_KEYS` and `chartExprKeys`.
     - Add JS Unicode escape unescaping (`\uXXXX` and `\u{X...}`) before matching case-insensitive `\b(?:(?:time|utc)?sequence|pad|regexp)\s*\(` in both TS and Go.
     - Add `CHART_MAX_TICK_COUNT = 100` (`chart.ts`) and `chartMaxTickCount = 100` (`ws_view_lint.go`) checking `tickCount` under `axis`, `legend`, `scale`, `config.axis*`, and `config.legend` (outside `values`/`datasets`), rejecting numeric values outside `[0, 100]`, non-finite numbers, interval objects (`{"interval": ...}`), and string intervals.
     - Replace hardcoded `10000` / `20` in `ws_view_lint.go` chart lint messages with `chartMaxRows` / `chartMaxRegressionOrder` (`S12-M12`).
     - Add positive and negative unit tests in `agents-plugin-tool/frontend/src/ws-view/chart.test.ts` and `agents-plugin-tool/internal/wswhiteboard/ws_view_lint_test.go` covering every `S12-I1` bypass vector (`\u` escape, `timeSequence`, `utcSequence`, `pad`, `regexp`, `params[].select.on`/`clear`), every `S12-I2` `tickCount` location/form (numeric `<=100` pass, numeric `>100` / negative / interval object / string fail), and valid unaffected specs.
  3. **Compiler mount/fallback/lifecycle coverage & `S12-M9` (`agents-plugin-tool/frontend/src/ws-view/compiler.ts`, `agents-plugin-tool/frontend/src/ws-view/chart-mount.test.ts`, `agents-plugin-tool/frontend/src/ws-view/chart.test.ts`):**
     - Change `compiler.ts:994` fallback from `source: ""` to `source: el.textContent || ""`.
     - Add `agents-plugin-tool/frontend/src/ws-view/chart-mount.test.ts` testing `createView` with `<v:card>` + `<v:chart>` for: (a) absent `globalThis.__wbVegaLite`, (b) throwing `mountChart`, (c) recording stub verifying `render()` after mount, `refreshTheme()` forwarding, and `destroy()` on `instance.destroy()`, and (d) index-less `<v:chart>` preserving `el.textContent`.
     - Update/replace the unreachable `bridge: null` assertion in `chart.test.ts:398-419`.
  4. **Deterministic absent-chart dev-root test (`agents-plugin-tool/internal/wsdashboard/generated_assets_test.go`):**
     - Replace `os.Remove(filepath.Join(gen, wsViewVegaLiteClassicModule))` at line 605 with `removeLiveAsset(t, filepath.Join(gen, wsViewVegaLiteClassicModule))`.
- **Deferred scope:** Remaining Sweep 12 Minor follow-ups (`S12-M1`..`S12-M8`, `S12-M10`, `S12-M11`, `S12-M13`..`S12-M15`) stay tracked as review followups on the Sweep 12 ledger commit rather than widening this repair.
- **Verification boundary:**
  - `node agents-plugin-tool/frontend/build.mjs --install` (inside `ws/exec.locked`).
  - `npm run --prefix agents-plugin-tool/frontend verify` (typecheck, `node --test` including `chart.test.ts` + `chart-mount.test.ts`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`).
  - `go test -race -count=1 ./internal/wswhiteboard ./internal/wsdashboard` (inside `ws/exec.locked`) — explicitly including `TestWSViewModuleDevRoot` and `ws_view_lint` tests.
  - `go test -tags browser -count=1 -run TestWSViewChartBrowser ./internal/wswhiteboard` (inside `ws/exec.locked`, using `env.playwright-local-path`) confirming valid charts still render cleanly under the new runtime `expressionFunction` barrier.
  - `go test -count=1 ./internal/wsdashboard -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` (or `scripts/ci-test-shard.sh verify`) and `GOOS=windows go vet ./...`.
