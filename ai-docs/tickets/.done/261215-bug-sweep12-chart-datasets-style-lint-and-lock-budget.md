---
title: "스윕 12 R4 차트 datasets 스타일 눈금 상한·Go 린트 정합성 및 wslock 대기 예산 보강"
blocked-by:
  - 261215-bug-sweep12-chart-expression-tickcount-and-test-hardening
  - 261214-feat-unified-go-test-wait-criteria-and-static-guards
related:
  261215-bug-sweep12-chart-expression-tickcount-and-test-hardening: prior Sweep 12 repair ticket on impl/develop/thud-bless-limes (up to 4f96eee2a85a)
  261214-feat-unified-go-test-wait-criteria-and-static-guards: settled unified WaitContext budget contract governing S12R3-C1
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 861b60e995404efd
sage-review-completeness-reviewed: 861b60e995404efd
completed: 2026-12-15
---

# Sweep 12 R4: Chart `datasets` Style Tick Cap, Go Lint Parity, and `wslock` Wait Budget Hardening

## Background

Immediate Review Sweep 12 (`0563dc8830dc4de22bb669c1c1c5ae8283893c6c..8b823baa0b82136d82e525f73543685d31379f65`) R2 targeted re-review (`7dd12ea6-01-findings.md` at `4f96eee2a85a61a20709c39a3f5af8b1cbbed2ff`) closed `S12R-C1`/`S12R-I1` and reported two regressions (`S12R2-I1` constant-time millisecond offsets rejected on non-quarter units; `S12R2-I2` object-valued named `datasets` entries rejected as spec nodes).

The R3 repair commit `955af3f41410852902260e5eff831fb8c66e3cd1` closed both R2 items, but R3 targeted re-review (`be89adfb-01-findings.md`) returned `"Fix required"` with three blocking findings:

1. **`S12R3-C1` (Critical — repeated suite failure):** `TestFlatDirectory1000Acquisitions` (`agents-plugin-tool/internal/wslock/lock_test.go:90`) exhausted its legacy 30s `wstestutil.Deadline(t, 30*time.Second)` budget twice at ~720/1,000 sequential acquisitions under heavy `-race` load (`context deadline exceeded`).
2. **`S12R3-I1` (Important — `config.style.datasets` bypasses `tickCount` cap):** `955af3f41410` exempted every child of any object named `datasets` regardless of nesting depth (`chart.ts:322-324`), allowing `config.style.datasets.tickCount: 125` to bypass `S12-I2`'s finite `[0, 100]` tick cap, while `internal/wswhiteboard/ws_view_lint.go:739` unconditionally skips any nested `datasets` or `values` key.
3. **`S12R3-FIT-I1` (Important — Delegation Gate provenance):** `955af3f41410` touched 4 files (`+70/-5`) via direct lead-level `delegate-implementer:large` instead of a ticketed `ticket-worker-elevated` run (`AGENTS.md` `### Delegation Gate`, `(3823)=a`).

This follow-up ticket replaces `955af3f41410` with a clean `ticket-worker-elevated` candidate branched from `4f96eee2a85a61a20709c39a3f5af8b1cbbed2ff` (and cleanly merged with current `develop`), resolving all three R3 findings plus Go advisory parity and the nested-prototype-key test follow-up so Sweep 12 can clear and stamp `PASS`.

## Decisions

- **Compatibility Tier — T0 transparent:** Pure frontend chart validator/barrier, Go advisory linter, and Go test wait-budget hardening with zero on-disk, wire, or MCP schema changes.
- **(4298) Go forbidden-key parity.** Phase 1 step 4 requires inspecting forbidden keys alongside URLs. `lintChartSpecNode` at `4f96eee2a85a` lacks the prototype-key check, so mirror `walkSpec` (`chart.ts:35,262-265`) with an advisory for `__proto__`, `constructor`, or `prototype`, including inside inline rows. Preserve the ordinary datum-field exemptions in `TestViewSchemaChartDatasetsRowsAndURL`.
- **Settled Authority & Provenance (`261215-bug-sweep12-chart-expression-tickcount-and-test-hardening`, `(3823)=a` `AGENTS.md` `### Delegation Gate`, `be89adfb-01-findings.md`):**
  - Execute via `ticket-worker-elevated` from **`4f96eee2a85a61a20709c39a3f5af8b1cbbed2ff`** (excluding non-compliant direct-delegate commit `955af3f41410`) and cleanly merge current `develop` so all new R4 implementation commits in `4f96eee2a85a..<head>` carry `ticket-worker-elevated` provenance. Exclude inherited `develop` history from the R4 authorship check. Resolve any overlaps with `develop` before handoff.
  - Enforce `S12-I1` expression-barrier bounds (`S12R2-I1`: narrow `effectiveTimeStep` and `checkQuarterDate` in `boundedTimeOffset` to `unit === "quarter"`, keeping finite-step validation for other known units and full `boundedTimeSequence` bounds).
  - Enforce `S12-I2` finite `tickCount` in `[0, 100]` on all `config.style.*` entries including `config.style.datasets`, while treating named array and object `datasets` entries as inline data **only** at the actual top-level `spec.datasets` map (`depth === 1 && key === "datasets"` with root at `depth === 0`), keeping URL and prototype-key checks active (`S12R2-I2` + `S12R3-I1`), and applying the matching inline-data boundary in `internal/wswhiteboard/ws_view_lint.go`.
  - Enforce `rule.unified-test-wait-criteria` (`261214-feat-unified-go-test-wait-criteria-and-static-guards`) on `TestFlatDirectory1000Acquisitions` (`internal/wslock/lock_test.go:90`) by replacing its legacy 30s `wstestutil.Deadline(t, 30*time.Second)` budget with unified `wstestutil.WaitContext(t)`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Read the matching manuals before editing and preserve chart error styling per `ai-docs/manuals/dashboard-style.md`.
- Follow `rule.unified-test-wait-criteria` for every new or modified test. Use inherited JS test timeouts and condition-based waits. Keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows and Go 1.23.0 compatibility (no `t.Context()`).
- **Out of scope (tracked separately per `be89adfb-01-findings.md` `## Follow-ups`):**
  - `agents-plugin-tool/frontend/src/ws-view/chart.ts:285` quarter `timeUnit` transform follow-up ("Track separately").
  - Unrelated transient rerun observations (`conv_host_test.go:298`, `lock_remote_controller_retained_test.go:186`).

## Prior Decisions

- 0dd8040213 (2026-12-15, commit): "Skipped k == \"datasets\" in lintChartSpecNode after validating datasets.<name>.url so inline dataset row arrays are treated like data.values without redundant traversal..." — bearing: constrains
- 20b72c2297 (2026-12-15, commit): "Repair leaf for lead review fc8f62fe-01 (frontend slice): Important walkSpec/CHART_MAX_ROWS bypass, Minor clampViewSizes step/config.view gaps, Minor TS half of Go/TS chart scanner parity." — bearing: supports
- 261215-bug-sweep12-chart-expression-tickcount-and-test-hardening (2026-12-15, Decisions): "Validate the `tickCount` key wherever it appears outside inline `values`/`datasets`" — bearing: constrains `config.style.<name>` even when the style name is `datasets` or `values`.
- 261215-fix-wslock-darwin-churn-and-waiter-poisoning (2026-12-15, commit): "Inherit the unified WaitContext budget through context.WithCancel while mapping synchronous fake expiry to DeadlineExceeded; use one checked cleanup per successful lease instead of double release." — bearing: supports
- 261214-feat-ws-view-vega-lite-chart-primitive (2026-12-15, Result): "Lazy bundle spine (ded045a): pinned vega@5.33.1, vega-lite@5.23.0, vega-interpreter@1.2.1 (the 1.x line pairs with vega-util 1.x / vega 5; 2.x targets vega 6)." — bearing: constrains
- 261214-feat-unified-go-test-wait-criteria-and-static-guards (2026-12-14, Decisions): "(3957) WaitContext stall logging uses a joined goroutine: WaitContext starts one breadcrumb goroutine driven by the injectable waitClock" — bearing: constrains
- 261214-feat-unified-go-test-wait-criteria-and-static-guards (2026-12-14, Result): "Legacy positive-budget `WaitFor`/`Deadline` keep `requested x ciWaitScale` and ignore the override (3956)." — bearing: constrains the replacement of `testContext(t)` at the 1,000-acquisition call site.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | vega-expr-barrier.ts, vega-expr-barrier.test.ts, chart.ts, ws_view_lint.go, ws_view_lint_test.go, lock_test.go, plus generated_assets_test.go during merge reconciliation |
| scope.surface | cross-module | frontend/src/ws-view, internal/wswhiteboard, internal/wslock, internal/wsdashboard |
| scope.new_public_symbol | no | Modifies internal boundedTimeOffset, walkSpec, lintChartSpecNode, and TestFlatDirectory1000Acquisitions only |
| scope.new_type_contract | no | Preserves existing validateAndSanitizeChartSpec, installExpressionBarrier, and Go lint signatures |
| scope.test_surface | existing | Adds regression tests in vega-expr-barrier.test.ts and ws_view_lint_test.go, and updates lock_test.go |
| complexity.reuse_points | confirmed | Reuses effectiveTimeStep, checkQuarterDate, walkSpec inValues, lintChartSpecNode, and wstestutil.WaitContext |
| complexity.side_effect_risk | moderate | Branches from 4f96eee2a85a, merges develop, rebuilds embedded frontend bundles, and changes chart validation/lint traversal |
| risk.correctness | moderate | Subtle Vega-Lite datasets vs config.style.datasets recursion depth and boundedTimeOffset unit branching |
| risk.fit | moderate | Must integrate cleanly onto develop (generated_assets_test.go overlap) with ticket-worker-elevated provenance |
| risk.test | moderate | Covers Vega interpreter execution, Go advisory parity, TestTestwaitRatchet, and -race wslock wait budget |
| risk.security_or_contract | high | Guards untrusted chart specs against tick-count DoS, expression DoS, and prototype-key bypasses |

## Phases

### Phase 1: Remediate Sweep 12 R3 findings (`S12R3-C1`, `S12R3-I1`, `S12R3-FIT-I1`) and Go lint parity

1. **Clean elevated branch base (`S12R3-FIT-I1`):**
   - Start the ticket implementation branch from `4f96eee2a85a61a20709c39a3f5af8b1cbbed2ff` (excluding direct-delegate commit `955af3f41410`) and merge current `develop` cleanly after this promotion lands. The prior chart ticket is `ready/` on the draft branch and `.done/` at the required base. Verify both prerequisites are `.done/` on the integrated implementation branch before worker dispatch. Preserve both `TestWSViewModuleDevRoot` removal synchronization and the `develop` asset tests in `generated_assets_test.go`.
2. **Preserve constant-time offsets while keeping quarter and sequence bounds (`S12R2-I1`):**
   - Site: `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts:79-88,146` and `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.test.ts` (on `4f96eee2a85a`; absent on `develop`).
   - In `boundedTimeOffset`, narrow `effectiveTimeStep(fn, args[2])` and `checkQuarterDate(fn, args[1], ...)` to `unit === "quarter"`, reject non-finite steps (`!Number.isFinite(Number(args[2] ?? 1))`) for other `TIME_UNIT_MIN_MS` units, preserve `boundedTimeSequence` (`lines 90-106` on `4f96eee2a85a`) unchanged, and cover local/UTC ±60,000ms offsets plus 10,001-quarter rejection in unit/interpreter tests.
3. **Restrict inline `datasets` exemption to top-level `spec.datasets` (`S12R2-I2`, `S12R3-I1`, `955af3f41410:vega-expr-barrier.test.ts:177`):**
   - Site: `agents-plugin-tool/frontend/src/ws-view/chart.ts:238-340,429-431` (`walkSpec` / `validateAndSanitizeChartSpec` on `4f96eee2a85a`).
   - Restrict inline-data handling for `datasets` to the actual top-level `spec.datasets` map (`depth === 1 && key === "datasets"` with root at `depth === 0`), treating both single-object and array entries under `spec.datasets.<name>` as inline data (`inValues` / `nextValues`) while continuing to check `url` and forbidden prototype keys recursively.
   - Ensure `k === "values"` only enters `nextValues` under `key === "data"` or top-level `datasets`, never under `config.style.datasets` or `config.style.values`.
   - Add tests verifying:
     - `{"width":400,"mark":"point","data":{"values":[{"x":0},{"x":125}]},"encoding":{"x":{"field":"x","type":"quantitative","axis":{"style":"datasets"}}},"config":{"style":{"datasets":{"tickCount":125}}}}` is **rejected** with the `tickCount` diagnostic. Repeat for the style name `values`.
     - Valid top-level `spec.datasets.<name>` entries (both single-object and array rows containing fields named `tickCount: 125`, `scale.base: 101`, `formatType: "sequence"`) are **accepted** and render rows normally. Assert the resulting mark rows and empty logger errors in the real interpreter, since `runAsync()` can resolve on dataflow errors.
     - A nested forbidden prototype key (e.g. `__proto__` / `constructor`) inside a named object dataset row is **rejected** as a new negative case. The test at `955af3f41410:vega-expr-barrier.test.ts:177` covers positive rows only. Use raw JSON or a computed own key to preserve `__proto__` through parsing.
4. **Go advisory linter parity (`ws_view_lint.go:695-706,736-741`):**
   - Site: `agents-plugin-tool/internal/wswhiteboard/ws_view_lint.go` (`lintChartSpecNode`) and `ws_view_lint_test.go`.
   - Restrict the `datasets` URL check (`lines 695-706`) to top-level `depth == 0` and replace the unconditional `if k == "values" || k == "datasets" { continue }` (`lines 736-741`) so only actual inline data (`k == "datasets"` at `depth == 0`, or `k == "values"` under `parentKey == "data"` or top-level `datasets`) skips spec-property warnings while retaining spec checks on `config.style.datasets` and `config.style.values`. Preserve the external `data.url` and `datasets.<name>.url` advisories. Add the recursive prototype-key advisory from (4298) even where spec checks are skipped. Keep the existing depth bound and warning deduplication pattern.
   - Add regression tests in `ws_view_lint_test.go` covering `config.style.datasets` / `config.style.values` advisory checks vs top-level `spec.datasets` array and object rows. Assert a nested forbidden key warns inside a named row and keep `TestViewSchemaChartDatasetsRowsAndURL` passing, including ordinary `url`, `background`, `image`, and `mark` row fields.
5. **Unified wait budget for `TestFlatDirectory1000Acquisitions` (`S12R3-C1`):**
   - Site: `agents-plugin-tool/internal/wslock/lock_test.go:37-43,86-114`.
   - Replace `TestFlatDirectory1000Acquisitions`'s legacy 30s `wstestutil.Deadline(t, 30*time.Second)` context with `ctx, cancel := wstestutil.WaitContext(t)` and `defer cancel()` once before the loop (honoring the global 1m local / 3m CI / `WS_TEST_WAIT_TIMEOUT` budget per `ai-docs/manuals/testing.md`). Remove any now-unused legacy baseline row if `testContext` itself is retired; never add new baseline rows.
6. **Rebuild assets and verify:**
   - Verify the base and merged `develop` tip are ancestors of the candidate, `955af3f41410` is absent from its ancestry, and the R4 implementation commits carry the required playbook trailer.
   - Run heavy checks via `ws/exec.locked`. Use the repo root for Node and Python commands and `agents-plugin-tool/` for Go commands.
   - `node agents-plugin-tool/frontend/build.mjs --install`
   - `npm run --prefix agents-plugin-tool/frontend typecheck`
   - `npm run --prefix agents-plugin-tool/frontend verify`
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py` and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - `gofmt -l` clean; `git diff --check` clean; `go vet ./...` and `GOOS=windows go vet ./...` (from `agents-plugin-tool/`)
   - `go test -race -count=1 -timeout 40m ./internal/wswhiteboard/... ./internal/wslock/... ./internal/wstestutil/... ./internal/frontendcontract/...`
   - Independent pre-closure review (`code-review-lite` + `code-review-performance:medium`) before writing `### Result` and closing to `.done/`.

### Result (df5fcace66) - 2026-12-15

- Verified both prerequisites closed and both `4f96eee2a85a` and `4bbe2b39f00d` in the ancestry of integration base `da572794eb`. The excluded `955af3f41410` is absent. All five implementation commits carry the `ticket-worker-elevated` trailer.
- `53f9d9b820` and `89c6800fec` limit offset magnitude and date headroom checks to quarters, preserve sequence bounds, and distinguish root datasets from styles. The real interpreter rendered one mark for an object in either a named dataset or `data.values` while the validator counted zero. Each now contributes one row to the combined cap. Tests compare mark data and logged errors, exercise both style names, and reject nested prototype keys.
- `078c927a6e` and `0ccefaf5d7` keep Go advisories active on styles, check forbidden keys recursively with one warning per chart, and preserve ordinary datum fields and entry URL checks. T0 remains unchanged. Both versions consume the same chart JSON in memory with no persistence or protocol changes.
- `df5fcace66` gives the 1,000-acquisition loop one unified wait context with deferred cancellation. The merged helper already used that budget, and its legacy baseline rows had already been removed. No new baseline rows.
- Frontend build produced 80 bundles. Typecheck, verify (4,137 passed, 3 unrelated optional browser skips), source contracts, asset generation and parity passed. With frontend assets required, the embed smoke, synchronized live chart removal and rail session migration route tests passed.
- Native and Windows vet, gofmt and diff checks passed. The requested four-package race run passed with 1,267 top-level passes and seven skips (six optional historical or fixture checks and one Linux-only check). The acquisition test passed in 0.81s under race detection. Both Go static guards passed. Zero warnings across verification.
- Independent correctness and performance reviews of `da572794eb..df5fcace66` were clean. No outstanding findings. Broad browser suites and a live swap were outside this validator-only frontend change. Quarter `timeUnit` transforms remain separate as planned.
