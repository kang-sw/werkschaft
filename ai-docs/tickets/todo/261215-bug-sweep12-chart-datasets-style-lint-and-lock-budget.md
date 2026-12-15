---
title: "스윕 12 R3 차트 datasets 스타일 틱캡·Go 린트 정합성 및 wslock 대기 예산 하드닝"
related:
  261215-bug-sweep12-chart-expression-tickcount-and-test-hardening: prior Sweep 12 repair ticket on impl/develop/thud-bless-limes (up to 4f96eee2a85a)
  261214-feat-unified-go-test-wait-criteria-and-static-guards: settled unified WaitContext budget contract governing S12R3-C1
---

# Sweep 12 R4: Chart `datasets` Style Tick Cap, Go Lint Parity, and `wslock` Wait Budget Hardening

## Background

Immediate Review Sweep 12 (`0563dc8830dc4de22bb669c1c1c5ae8283893c6c..8b823baa0b82136d82e525f73543685d31379f65`) R2 targeted re-review (`7dd12ea6-01-findings.md` at `4f96eee2a85a61a20709c39a3f5af8b1cbbed2ff`) closed `S12R-C1`/`S12R-I1` and reported two regressions (`S12R2-I1` constant-time millisecond offsets rejected on non-quarter units; `S12R2-I2` object-valued named `datasets` entries rejected as spec nodes).

The R3 repair commit `955af3f41410852902260e5eff831fb8c66e3cd1` closed both R2 items, but R3 targeted re-review (`be89adfb-01-findings.md`) returned `outcome: fix` with three blocking findings:

1. **`S12R3-C1` (Critical — repeated suite failure):** `TestFlatDirectory1000Acquisitions` (`agents-plugin-tool/internal/wslock/lock_test.go:90`) exhausted its legacy 30s `wstestutil.Deadline(t, 30*time.Second)` budget twice at ~720/1,000 sequential acquisitions under heavy `-race` load (`context deadline exceeded`).
2. **`S12R3-I1` (Important — `config.style.datasets` bypasses `tickCount` cap):** `955af3f41410` exempted every child of any object named `datasets` regardless of nesting depth (`chart.ts:322-324`), allowing `config.style.datasets.tickCount: 125` to bypass `S12-I2`'s finite `[0, 100]` tick cap, while `internal/wswhiteboard/ws_view_lint.go:739` unconditionally skips any nested `datasets` or `values` key.
3. **`S12R3-FIT-I1` (Important — Delegation Gate provenance):** `955af3f41410` touched 4 files (`+70/-5`) via direct lead-level `delegate-implementer:large` instead of a ticketed `ticket-worker-elevated` run (`AGENTS.md` `### Delegation Gate`, `(3823)=a`).

This follow-up ticket replaces `955af3f41410` with a clean `ticket-worker-elevated` candidate branched from `4f96eee2a85a61a20709c39a3f5af8b1cbbed2ff` (and cleanly merged with current `develop`), resolving all three R3 findings plus Go advisory parity and the nested-prototype-key test follow-up so Sweep 12 can clear and stamp `PASS`.

## Decisions

- **Compatibility Tier — T0 transparent:** Pure frontend chart validator/barrier, Go advisory linter, and Go test wait-budget hardening with zero on-disk, wire, or MCP schema changes.
- **Settled Authority & Provenance (`261215-bug-sweep12-chart-expression-tickcount-and-test-hardening`, `(3823)=a` `AGENTS.md` `### Delegation Gate`, `be89adfb-01-findings.md`):**
  - Execute via `ticket-worker-elevated` from **`4f96eee2a85a61a20709c39a3f5af8b1cbbed2ff`** (excluding non-compliant direct-delegate commit `955af3f41410`) and cleanly merge current `develop` so the repair branch carries 100% `ticket-worker-elevated` provenance across `4f96eee2a85a..<head>` with zero conflicts/overlaps against `develop`.
  - Enforce `S12-I1` expression-barrier bounds (`S12R2-I1`: narrow `effectiveTimeStep` and `checkQuarterDate` in `boundedTimeOffset` to `unit === "quarter"`, keeping finite-step validation for other known units and full `boundedTimeSequence` bounds).
  - Enforce `S12-I2` finite `tickCount` in `[0, 100]` on all `config.style.*` entries including `config.style.datasets`, while treating named array and object `datasets` entries as inline data **only** at the actual top-level `spec.datasets` map (`depth === 1 && key === "datasets"` with root at `depth === 0`), keeping URL and prototype-key checks active (`S12R2-I2` + `S12R3-I1`), and applying the matching inline-data boundary in `internal/wswhiteboard/ws_view_lint.go`.
  - Enforce `rule.unified-test-wait-criteria` (`261214-feat-unified-go-test-wait-criteria-and-static-guards`) on `TestFlatDirectory1000Acquisitions` (`internal/wslock/lock_test.go:90`) by replacing its legacy 30s `wstestutil.Deadline(t, 30*time.Second)` budget with unified `wstestutil.WaitContext(t)`.

## Constraints

- **Required manuals (read before editing matching paths per `AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`, `TestTestwaitRatchet` with zero new baseline rows, `TestWindowsTestStaticGuards`, Go `1.23.0` module compatibility — no Go 1.24+ APIs such as `t.Context()`)
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Out of scope (tracked separately per `be89adfb-01-findings.md` `## Follow-ups`):**
  - `agents-plugin-tool/frontend/src/ws-view/chart.ts:285` quarter `timeUnit` transform follow-up ("Track separately").
  - Unrelated transient rerun observations (`conv_host_test.go:298`, `lock_remote_controller_retained_test.go:186`).

## Phases

### Phase 1: Remediate Sweep 12 R3 findings (`S12R3-C1`, `S12R3-I1`, `S12R3-FIT-I1`) and Go lint parity

1. **Clean elevated branch base (`S12R3-FIT-I1`):**
   - Start the ticket implementation branch from `4f96eee2a85a61a20709c39a3f5af8b1cbbed2ff` (excluding direct-delegate commit `955af3f41410`) and merge current `develop` cleanly (resolving any `generated_assets_test.go` overlap cleanly so the branch is merge-ready onto `develop`).
2. **Preserve constant-time offsets while keeping quarter and sequence bounds (`S12R2-I1`):**
   - Site: `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.ts:79-90,148` and `agents-plugin-tool/frontend/src/ws-view/vega-expr-barrier.test.ts`.
   - In `boundedTimeOffset`, narrow `effectiveTimeStep(fn, args[2])` and `checkQuarterDate(fn, args[1], ...)` to `unit === "quarter"`, reject non-finite steps (`!Number.isFinite(Number(args[2] ?? 1))`) for other `TIME_UNIT_MIN_MS` units, preserve `boundedTimeSequence` (`lines 92-108`) unchanged, and cover local/UTC ±60,000ms offsets plus 10,001-quarter rejection in unit/interpreter tests.
3. **Restrict inline `datasets` exemption to top-level `spec.datasets` (`S12R2-I2`, `S12R3-I1`, `vega-expr-barrier.test.ts:177`):**
   - Site: `agents-plugin-tool/frontend/src/ws-view/chart.ts:238-340,429-431` (`walkSpec` / `validateAndSanitizeChartSpec`).
   - Restrict inline-data handling for `datasets` to the actual top-level `spec.datasets` map (`depth === 1 && key === "datasets"` with root at `depth === 0`), treating both single-object and array entries under `spec.datasets.<name>` as inline data (`inValues` / `nextValues`) while continuing to check `url` and forbidden prototype keys recursively.
   - Ensure `k === "values"` only enters `nextValues` under `key === "data"` or top-level `datasets`, never under `config.style.datasets` or `config.style.values`.
   - Add tests verifying:
     - `{"width":400,"mark":"point","data":{"values":[{"x":0},{"x":125}]},"encoding":{"x":{"field":"x","type":"quantitative","axis":{"style":"datasets"}}},"config":{"style":{"datasets":{"tickCount":125}}}}` is **rejected** with the `tickCount` diagnostic.
     - Valid top-level `spec.datasets.<name>` entries (both single-object and array rows containing fields named `tickCount: 125`, `scale.base: 101`, `formatType: "sequence"`) are **accepted** and render rows normally.
     - A nested forbidden prototype key (e.g. `__proto__` / `constructor`) inside a named object dataset row is **rejected** (`vega-expr-barrier.test.ts:177`).
4. **Go advisory linter parity (`ws_view_lint.go:695-706,736-741`):**
   - Site: `agents-plugin-tool/internal/wswhiteboard/ws_view_lint.go` (`lintChartSpecNode`) and `ws_view_lint_test.go`.
   - Restrict the `datasets` URL check (`lines 695-706`) to top-level `depth == 0` and replace the unconditional `if k == "values" || k == "datasets" { continue }` (`lines 736-741`) so only actual inline data (`k == "datasets"` at `depth == 0`, or `k == "values"` under `parentKey == "data"` or top-level `datasets`) skips spec-property warnings while still inspecting `config.style.datasets` / `config.style.values` and URL/forbidden keys.
   - Add regression tests in `ws_view_lint_test.go` covering `config.style.datasets` / `config.style.values` advisory checks vs top-level `spec.datasets` array and object rows.
5. **Unified wait budget for `TestFlatDirectory1000Acquisitions` (`S12R3-C1`):**
   - Site: `agents-plugin-tool/internal/wslock/lock_test.go:37-43,86-114`.
   - Replace `TestFlatDirectory1000Acquisitions`'s legacy 30s `wstestutil.Deadline(t, 30*time.Second)` context with `wstestutil.WaitContext(t)` (honoring the global 1m local / 3m CI / `WS_TEST_WAIT_TIMEOUT` budget per `ai-docs/manuals/testing.md`). Remove any now-unused legacy baseline row if `testContext` itself is retired; never add new baseline rows.
6. **Rebuild assets and verify:**
   - `node agents-plugin-tool/frontend/build.mjs`
   - `npm run --prefix agents-plugin-tool/frontend typecheck`
   - `npm run --prefix agents-plugin-tool/frontend verify`
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py` and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - `gofmt -l` clean; `git diff --check` clean; `go vet ./...` and `GOOS=windows go vet ./...` (from `agents-plugin-tool/`)
   - `go test -race -count=1 ./internal/wswhiteboard/... ./internal/wslock/... ./internal/wstestutil/... ./internal/frontendcontract/...`
   - Independent pre-closure review (`code-review-lite` + `code-review-performance:medium`) before writing `### Result` and closing to `.done/`.
