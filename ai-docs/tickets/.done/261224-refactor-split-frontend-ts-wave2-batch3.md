---
title: "frontend/src Wave 2 Batch 2A 대형 TypeScript 파일 5종 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2A parallel lane (frontend/src TS batch 3)"
  261224-refactor-split-frontend-ts-wave2-batch1: "disjoint sibling files in frontend/src"
  261224-refactor-split-frontend-ts-wave2-batch2: "disjoint sibling files in frontend/src"
  261224-refactor-split-frontend-ts-wave2-batch4: "disjoint sibling files in frontend/src"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0ba0468073767e7e
sage-review-completeness-reviewed: 0ba0468073767e7e
completed: 2026-12-24
---

# Split Wave 2 Oversized `frontend/src` TypeScript Files (`workflow-mode-ui.ts`, `remote-chat/adapters.ts`, `companion-launcher.ts`, `scenery/ground-meadow-shaders.ts`, `ws-view/chart.ts`) `<= 30 KiB`

## Background

Five clean production TypeScript source files under `agents-plugin-tool/frontend/src/` exceed the repository's `35 KiB` (`> 35,840 B`) Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB` = `<= 30,720 B`) on `develop @ d593496c5a29` (byte-identical on branch HEAD `dcec3e9856bf`, all verified LF-only with zero `\r` bytes):

- `agents-plugin-tool/frontend/src/workflow-mode-ui.ts` (`41,479 B`, `1,217` lines, top-level entrypoint)
- `agents-plugin-tool/frontend/src/remote-chat/adapters.ts` (`38,684 B`, `771` lines)
- `agents-plugin-tool/frontend/src/companion-launcher.ts` (`37,300 B`, `1,148` lines, top-level entrypoint)
- `agents-plugin-tool/frontend/src/scenery/ground-meadow-shaders.ts` (`36,841 B`, `726` lines)
- `agents-plugin-tool/frontend/src/ws-view/chart.ts` (`35,942 B`, `853` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket splits all 5 files mechanically into 10 cohesive TypeScript modules, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior change, zero Go source edits, and zero `allowlist.tsv` edits.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change TypeScript splits. `agents-plugin-tool/frontend/build.mjs:79–85` auto-discovers every top-level `src/*.ts` file (excluding `*.test.ts`/`*.d.ts`) as an entrypoint and compiles it into `internal/wsdashboard/assets/generated/<name>.mjs` (with classic IIFE bundles for `companion-launcher-classic.mjs` and `workflow-mode-ui-classic.mjs` at `build.mjs:114,117,242,451,484`, publishing `window.WsCompanionLauncher` and `window.WsWorkflowModeUI`). Therefore, helper modules extracted from top-level `src/workflow-mode-ui.ts` and `src/companion-launcher.ts` **must live in `frontend/src/lib/`** so `build.mjs` emits no extra standalone bundles.
- **Zero `allowlist.tsv` edits:** Across all 5 files, only `frontend/src/companion-launcher.ts` appears in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (`L2`: `raf` / `createDragController.raf`). Keeping `createDragController` (`companion-launcher.ts:755`) inside `frontend/src/companion-launcher.ts` guarantees `TestFrontendSourceContract` passes with zero edits to `allowlist.tsv`.
- **Preserve all public exports via re-exports:** Each original module path must continue exporting every symbol previously exported from it so existing importers and tests (`remote-chat.ts:7,13,15`, `79` `remote-chat/*.test.ts` files with `69` importing `./adapters`, `workflow-mode-ui.test.ts:33`, `companion-launcher.test.ts:29`, `scenery/ground-meadow.ts:6`, `scenery/ground-meadow-shaders-extra.ts:3`, `ws-view/{vega-lite-classic,vega-expr-barrier,chart-sources}.ts`, and `ws-view/{chart,chart-guards,vega-expr-barrier}.test.ts`) require zero import-path edits.
- **`(7110)` (auto-confirmed technical) Exact 10-file strictly acyclic DAG split layout** (raw slice sizes verified on `develop @ d593496c5a29` / `HEAD dcec3e9856bf`; each original path sits at the top of a 1-way DAG importing and re-exporting from its extracted lower-layer helper module, preventing ESM top-level TDZ initialization hazards and bidirectional cycles while giving every slice `>= 7.9 KiB` raw headroom below `30,720 B` so every final module stays `<= 30,720 B` after adding imports/re-exports):
  1. `agents-plugin-tool/frontend/src/workflow-mode-ui.ts` (`41,479 B`, `1,217 L`, top-level) -> 2 files:
     - `frontend/src/lib/workflow-mode-ui-core.ts` (`L1–665` minus `tier-mode-filter.ts` re-exports at `L7–48`, `~21.3 KiB`, `0` refs to `L666+`): types, constants, pure mode/snapshot helpers, DOM readers, `resolveShellWorkspaceContext`, and `renderWorkflowModeSummary` (`L608–664`).
     - `frontend/src/workflow-mode-ui.ts` (`L666–1217` + `tier-mode-filter.ts` imports/re-exports at `L7–48` + imports/re-exports from `./lib/workflow-mode-ui-core.ts`, `~20.2 KiB`): starts at `export function syncWorkspaceFallbackBadge(` (`L666`), retaining `syncWorkspaceFallbackBadge`, `createWorkspaceFallbackBadgeController`, `renderModeBar`, `renderPage0`, and `renderTierModeFilterBar` (`L1157–1217`) plus re-exports of all public symbols (alternative acyclic seam `L1–491` `16,060 B` in `lib/workflow-mode-ui-core.ts` / `L492–1217` `25,419 B` in `workflow-mode-ui.ts` at `export function resolveShellWorkspaceContext(` is also valid).
  2. `agents-plugin-tool/frontend/src/remote-chat/adapters.ts` (`38,684 B`, `771 L`) -> 2 files:
     - `frontend/src/remote-chat/adapters-base.ts` (`L1–384`, `17,347 B`, `0` refs to `L385+`): `AdapterOptions`, `AdapterEvent`, `AdapterSocket`, `AdapterTimers`, `browserTimers`, shared helpers (`object`, `sequence`, `hostEnvelope`, `relayEndpoint`), and the `SocketHostAdapter` base class (`L188`).
     - `frontend/src/remote-chat/adapters.ts` (`L385–771`, `21,337 B` + imports/re-exports from `./adapters-base.ts`): starts at `export interface LocalAdapterOptions extends AdapterOptions {` (`L385`) through `LocalDaemonHostAdapter`, `RemoteRelayHostAdapter`, and `LocalRemoteAPI` (`L771`), re-exporting all public symbols from `./adapters-base.ts`.
  3. `agents-plugin-tool/frontend/src/companion-launcher.ts` (`37,300 B`, `1,148 L`, top-level) -> 2 files:
     - `frontend/src/lib/companion-launcher-layout.ts` (`L1–626`, `20,294 B`, `0` refs to `L627+`): constants, layout/drag types, and pure position/storage/geometry helpers (`readStoredPositions` `L229` through `computeFloatingPopupRect` `L626`).
     - `frontend/src/companion-launcher.ts` (`L627–1148`, `17,006 B` + imports/re-exports from `./lib/companion-launcher-layout.ts`): starts at `function readVisibleElementRect` (`L627`), retains `createDragController` (`L755`, keeping `allowlist.tsv:2` untouched) and entrypoint wiring, and re-exports all public symbols from `./lib/companion-launcher-layout.ts`.
  4. `agents-plugin-tool/frontend/src/scenery/ground-meadow-shaders.ts` (`36,841 B`, `726 L`) -> 2 files:
     - `frontend/src/scenery/ground-meadow-shaders-common.ts` (`L1–181` + `L555–726`, `17,012 B`, `0` refs to terrain shaders): exports `MEADOW_WIND`, `MEADOW_COMMON_GLSL`, `GRASS_VS`, and `GRASS_FS`.
     - `frontend/src/scenery/ground-meadow-shaders.ts` (`L182–554`, `19,829 B` + imports/re-exports from `./ground-meadow-shaders-common.ts`): starts at the `TERRAIN_VS` banner (`L182`) through `TERRAIN_VS` (`L185`) and `TERRAIN_FS` (ending before `GRASS_VS` `L555`), interpolating imported `MEADOW_COMMON_GLSL`, and re-exporting `MEADOW_WIND`, `MEADOW_COMMON_GLSL`, `GRASS_VS`, and `GRASS_FS`.
  5. `agents-plugin-tool/frontend/src/ws-view/chart.ts` (`35,942 B`, `853 L`) -> 2 files:
     - `frontend/src/ws-view/chart-sanitize.ts` (`L1–444` `20,732 B` + 3-line pure `clip` helper `L573–575` `~115 B`, `~20,847 B`, `0` refs to runtime/mounting): constants, `JsonObject`, `ChartSpecResult`, `own`, `finiteNumber`, `clampSize`, `walkSpec` (`L232`), `clampSizeEntry` (`L343`), `clampStepEntry` (`L355`), `clampViewSizes` (`L362`), `clampConfigView` (`L383`), `parseChartHeightAttr` (`L395`), `validateAndSanitizeChartSpec` (`L409–443`), and `clip` (`L573–575`).
     - `frontend/src/ws-view/chart.ts` (`L445–853` minus `clip`, `~15,095 B` + imports/re-exports from `./chart-sanitize.ts`): starts at `cloneJson` (`L445`) through `chartFitsContainer` (`L450`), `prepareChartSpec` (`L458`), `rejectingLoader` (`L476`), `buildVegaThemeConfig` (`L495`), `createChartView` (`L541`), and `createChartController` (`L593–853`), re-exporting all public constants/types/functions from `./chart-sanitize.ts`.
- **Rejected alternatives:**
  - Placing helpers for `workflow-mode-ui.ts` or `companion-launcher.ts` at top-level `frontend/src/*.ts` was rejected because `frontend/build.mjs:79–85` would bundle them as unintended standalone assets.
  - Moving `createDragController` (`companion-launcher.ts:755`) out of `companion-launcher.ts` was rejected because it would churn `internal/frontendcontract/testdata/allowlist.tsv:2`.
  - Orienting `adapters-hosts.ts` or `ground-meadow-shaders-terrain.ts` downstream of their original barrel modules was rejected because ESM evaluates imported modules before the parent finishes initializing `class SocketHostAdapter` (`adapters.ts:188`) and `const MEADOW_COMMON_GLSL` (`ground-meadow-shaders.ts:20`), causing top-level TDZ `ReferenceError` crashes (`extends SocketHostAdapter`, `${MEADOW_COMMON_GLSL}`).
  - Cutting `ws-view/chart.ts` at `L1–337` / `L338–853` was rejected because `L1–337` contains spec-validation constants and `walkSpec` (not mounting helpers), while `L338–853` spans both `validateAndSanitizeChartSpec` (`L409–443`) and mounting (`L445–853`), producing a bidirectional cycle.

## Constraints

- `T0 transparent`: zero runtime, DOM, shader, chart-sanitization, remote-chat adapter, `window.WsWorkflowModeUI` / `window.WsCompanionLauncher`, or public export changes.
- Every resulting TypeScript file (all 10 files) must measure `<= 30,720 B` (`30 KiB`) and remain LF-only (zero `\r` bytes).
- Zero Go source edits, zero `frontend/build.mjs` edits, zero `.gitattributes` edits, and zero `internal/frontendcontract/testdata/allowlist.tsv` edits.
- New helper modules for top-level entrypoints (`workflow-mode-ui.ts`, `companion-launcher.ts`) must reside under `agents-plugin-tool/frontend/src/lib/`.
- Rebuild generated frontend assets (`npm run --prefix agents-plugin-tool/frontend build` via `ws/exec.locked`). `internal/wsdashboard/assets/generated/*` is gitignored (`.gitignore:30–31`, except tracked `PLACEHOLDER`, `companion-stage-window.mjs`, and `gallery-scenery.mjs`); commit regenerated tracked `gallery-scenery.mjs` if its bundle output changes (`gallery-scenery.ts` transitively bundles `scenery/ground-meadow-shaders.ts`), and confirm no new top-level `generated/*.mjs` filenames are emitted.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- `261223-feat-companion-and-gallery-7scenery-overhaul` (2026-12-24, Result): "Merged to develop at 941dd2b29a0b44db8abe20e19631813f57112575 after Owner (6903)=ok live-preview acceptance." — bearing: constrains
- `f7f314b1` (2026-12-23, commit): "Slope forest is now drawn analytically in TERRAIN_FS (canopyRows) and shares colour, light and haze with the standing spruces, so there is no card geometry left to float or repeat." — bearing: constrains
- `f6752f3f` (2026-12-23, commit): "Kept mode filtering pure in frontend/src/lib/tier-mode-filter.ts and exported via frontend/src/workflow-mode-ui.ts (window.WsWorkflowModeUI)." — bearing: supports
- `261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui` (2026-12-23, commit): "Hooked railMarks() in dashboard-rail.js instead of dashboard-board.js because both merged and full rail swaps already invoke railMarks()." — bearing: constrains
- `0ff8f28d` (2026-12-17, commit): "Vega can resolve runAsync after a dataflow or renderer error. A per-view logger in the lazy bundle preserves normal warnings and the sandbox without changing the bridge or intercepting console output." — bearing: constrains
- `261216-bug-wsview-katex-dollar-boundary-and-chart-feedback` (2026-12-17, Result): "Added keyed browser feedback, bounded per-session deduplication and warning delivery on the next accepted ordinary or sidecar update." — bearing: constrains
- `c20a89d0` (2026-12-05, commit): "Preserve approved mockup shaders and geometry rather than redesigning scenery; split shaders from terrain and adapter orchestration to keep each file below 35 KB." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 5 existing TS files split into 10 TS modules plus generated bundle rebuild (`gallery-scenery.mjs` tracked) |
| scope.surface | internal | Private module decomposition preserving all public exports, classic globals (`window.WsWorkflowModeUI`, `window.WsCompanionLauncher`), and bundle filenames |
| scope.new_public_symbol | no | All moved symbols are re-exported on original module paths (`workflow-mode-ui.ts`, `remote-chat/adapters.ts`, `companion-launcher.ts`, `scenery/ground-meadow-shaders.ts`, `ws-view/chart.ts`) |
| scope.new_type_contract | no | Existing TS interfaces and shader/chart contracts remain unchanged |
| scope.test_surface | existing | Verified via existing TS/Node suites (`workflow-mode-ui.test.ts`, 79 `remote-chat/*.test.ts`, `companion-launcher.test.ts`, `scenery/sky-shaders-bake.test.ts`, `ws-view/{chart,chart-guards,chart-mount,vega-expr-barrier}.test.ts`) and wsdashboard/frontendcontract Go tests |
| complexity.reuse_points | confirmed | Follows existing `frontend/src/lib/` extraction pattern (`lib/tier-mode-filter.ts` -> `workflow-mode-ui.ts`) and landed Wave 1 split `261224-refactor-split-frontend-ts-wave1` |
| complexity.side_effect_risk | moderate | Mechanical split across 5 frontend modules plus bundle regeneration (`gallery-scenery.mjs` tracked); zero Go, `allowlist.tsv`, or `.gitattributes` changes |
| risk.correctness | moderate | ESM evaluation order (`SocketHostAdapter` inheritance, `MEADOW_COMMON_GLSL` template interpolation), re-export completeness, and `createDragController` retention must preserve exact runtime semantics |
| risk.fit | low | Directly mirrors Wave 1 / Batch 1A TS split conventions (`261224-refactor-split-frontend-ts-wave1`, `261224-refactor-split-frontend-ts-wave2-batch1`) and `build.mjs:79-85` entrypoint layout |
| risk.test | moderate | Full `npm run verify` (`typecheck`, `test`, `test:node`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`), wsdashboard asset tests, and `generate-package-assets.py --check` |
| risk.security_or_contract | moderate | Preserves `allowlist.tsv:2` (`createDragController.raf`), `build.mjs:79-85,114,117,242,451,484` entrypoint/IIFE contracts, chart sanitizer guards, and `T0 transparent` bundle contract |

## Phases

### Phase 1: Mechanical split of 5 `frontend/src` TypeScript modules

Split the 5 TypeScript files along the strictly acyclic seams in `## Decisions`, preserving all public exports via re-exports on the original module paths and keeping `createDragController` (`companion-launcher.ts:755`) inside `frontend/src/companion-launcher.ts`.

Out of scope: other `frontend/src/**/*.ts` files, runtime/UI/shader behavior changes, Go source files, `frontend/build.mjs`, `internal/frontendcontract/testdata/allowlist.tsv`, and `.gitattributes`.

Verification:
1. All 10 resulting `.ts` files measure `<= 30,720 B` (`wc -c`) and contain zero CR (`\r`) bytes.
2. `git diff --stat` confirms zero edits to Go source files (`*.go`), `agents-plugin-tool/frontend/build.mjs`, `.gitattributes`, and `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (only the 10 intended TS modules plus tracked `gallery-scenery.mjs` if regenerated).
3. Record pre-build `ls agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs | sort`, run `npm run --prefix agents-plugin-tool/frontend build` (via `ws/exec.locked`), and verify the post-build filename list is identical (zero new top-level `generated/*.mjs` entry bundles); commit regenerated tracked `gallery-scenery.mjs` if changed.
4. `npm run --prefix agents-plugin-tool/frontend typecheck` (runs both `tsconfig.json` and `tsconfig.test.json`).
5. Targeted unit tests covering all 5 modules (Node `>=24` native TypeScript execution, quoting globs for `zsh` safety): `(cd agents-plugin-tool/frontend && node --test "src/workflow-mode-ui.test.ts" "src/remote-chat/adapters*.test.ts" "src/remote-chat/adapter-*.test.ts" "src/companion-launcher.test.ts" "src/scenery/sky-shaders-bake.test.ts" "src/ws-view/chart.test.ts" "src/ws-view/chart-guards.test.ts" "src/ws-view/chart-mount.test.ts" "src/ws-view/vega-expr-barrier.test.ts")`.
6. `npm run --prefix agents-plugin-tool/frontend verify` (via `ws/exec.locked`; runs `typecheck`, full `test` including all 79 `remote-chat/*.test.ts`, `test:node`, and `contract` = `TestFrontendSourceContract|TestJSTestwaitRatchet`).
7. `(cd agents-plugin-tool && go test -count=1 -run 'TestWorkflowModeUI|TestCompanionLauncher|TestDashboardAssetSourceAssembly' ./internal/wsdashboard)`.
8. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

### Result (45dd181a) - 2026-12-24

Mechanically split all 5 oversized `agents-plugin-tool/frontend/src` TypeScript files into 10 strictly acyclic LF-only (`0` CR bytes) modules `<= 30,720 B` with `T0 transparent` parity, preserving 100% of public exports on the original module paths and keeping `createDragController` inside `frontend/src/companion-launcher.ts`:

- `agents-plugin-tool/frontend/src/workflow-mode-ui.ts` (22,878 B, 724 L) + `agents-plugin-tool/frontend/src/lib/workflow-mode-ui-core.ts` (20,803 B, 590 L)
- `agents-plugin-tool/frontend/src/remote-chat/adapters.ts` (22,799 B, 422 L) + `agents-plugin-tool/frontend/src/remote-chat/adapters-base.ts` (16,549 B, 370 L)
- `agents-plugin-tool/frontend/src/companion-launcher.ts` (18,715 B, 608 L) + `agents-plugin-tool/frontend/src/lib/companion-launcher-layout.ts` (20,308 B, 626 L)
- `agents-plugin-tool/frontend/src/scenery/ground-meadow-shaders.ts` (19,821 B, 379 L) + `agents-plugin-tool/frontend/src/scenery/ground-meadow-shaders-common.ts` (17,249 B, 356 L)
- `agents-plugin-tool/frontend/src/ws-view/chart.ts` (16,876 B, 463 L) + `agents-plugin-tool/frontend/src/ws-view/chart-sanitize.ts` (20,228 B, 437 L)
- Regenerated tracked `agents-plugin-tool/internal/wsdashboard/assets/generated/gallery-scenery.mjs` (updated source-path comments and independent grass/terrain shader declaration order; 99/99 `generated/*.mjs` bundle filename parity). Zero edits to `*.go`, `frontend/build.mjs`, `.gitattributes`, or `internal/frontendcontract/testdata/allowlist.tsv`.

Verification (on `45dd181ae13959929a2f44597ff7cb4509dc18bf`):
- Size & LF check: all 10 TS files `<= 30,720 B` (max `22,878 B`), `CR=0`.
- Runtime export parity across all 5 entrypoints: exact match (`41`/`5`/`17`/`6`/`22` runtime exports; `63`/`16`/`39`/`6`/`25` including types).
- `npm run --prefix agents-plugin-tool/frontend typecheck`: pass (exit 0).
- Targeted `node --test` across all 5 modules: `154/154` pass, `0` fail, `0` skipped (`882.6ms`).
- `npm run --prefix agents-plugin-tool/frontend build` (`ws/exec.locked`): `99` bundle(s) in `346ms`, 100% pre/post filename parity.
- `npm run --prefix agents-plugin-tool/frontend verify` (`ws/exec.locked`): pass (`2503` frontend tests with `3` pre-existing unrelated skips + `57` ws-view + `1` wswhiteboard + `TestFrontendSourceContract|TestJSTestwaitRatchet` `ok 8.301s`).
- `(cd agents-plugin-tool && go test -count=1 -run 'TestWorkflowModeUI|TestCompanionLauncher|TestDashboardAssetSourceAssembly' ./internal/wsdashboard)`: `ok 4.565s`.
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: pass (exit 0).
- Full partitioned `:large` review (`537fb76137376b773907bafe0f1262ee0c246d38..45dd181ae13959929a2f44597ff7cb4509dc18bf`): all 4 read-only lenses clean (`correctness`, `fit`, `test`, `performance`; 1 minor note in `fit` about unused `own` import in `chart.ts:28`, left untouched to preserve pure mechanical split).

