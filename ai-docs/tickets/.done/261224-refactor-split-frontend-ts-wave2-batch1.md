---
title: "frontend/src Wave 2 대형 TypeScript 파일 4종 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1A parallel lane 5 (frontend/src TS)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 208199763092364f
sage-review-completeness-reviewed: 208199763092364f
completed: 2026-12-24
---

# Split Wave 2 Oversized `frontend/src` TypeScript Files (`command-modal.ts`, `overview-agents.ts`, `ws-view/compiler.ts`, `scenery/ground-meadow-terrain.ts`) `<= 30 KiB`

## Background

Four clean production TypeScript source files under `agents-plugin-tool/frontend/src/` exceed the repository's `40 KiB` soft size limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`) on `develop @ 86b6c5b7a072` (byte-identical on current `HEAD c2cf60f4e060`, LF-only):

- `agents-plugin-tool/frontend/src/command-modal.ts` (`56,734 B`, `1,693` lines)
- `agents-plugin-tool/frontend/src/overview-agents.ts` (`54,142 B`, `971` lines)
- `agents-plugin-tool/frontend/src/ws-view/compiler.ts` (`52,808 B`, `1,235` lines)
- `agents-plugin-tool/frontend/src/scenery/ground-meadow-terrain.ts` (`49,498 B`, `1,049` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1A parallel lane 5 splits these 4 files mechanically into 11 cohesive sibling `.ts` modules, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior change, zero Go source edits, and zero `allowlist.tsv` edits.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change TypeScript splits. `agents-plugin-tool/frontend/build.mjs:79-85` discovers top-level `src/*.ts` entrypoints and compiles each into `internal/wsdashboard/assets/generated/<name>.mjs` (with explicit classic IIFE builds at `build.mjs:93-100,242,313,322,338,340,519`; `window.WsOverviewAgents` is bound at `build.mjs:340`). New helper modules extracted from top-level `src/command-modal.ts` and `src/overview-agents.ts` **must live in `src/lib/`** (not top-level `src/*.ts`) so `build.mjs` emits no extra standalone bundles.
- **Zero `allowlist.tsv` edits:** Keep `createController.enter` (`overview-agents.ts:932`) inside `frontend/src/overview-agents.ts` (`allowlist.tsv:180`, `scroll-listener`) and keep `createView.compileElementInner` (`compiler.ts:449`) including the `v:popover` branch (`L955–977`) with its sole `global.requestAnimationFrame` call (`L972`) inside `frontend/src/ws-view/compiler.ts` (`allowlist.tsv:28`, `raf`) so `TestFrontendSourceContract` passes with zero edits to `internal/frontendcontract/testdata/allowlist.tsv`.
- **`(6968)` & `(6969)` (auto-confirmed technical) Exact 11-file cohesive split layout, comment-attached terrain cut, and `v:popover` rAF retention** (verified on `develop @ 86b6c5b7a072` / `HEAD c2cf60f4e060`; preserve all existing public exports via re-exports on the original module paths so existing callers and tests require zero import edits):
  1. `agents-plugin-tool/frontend/src/command-modal.ts` (`56,734 B`, `1,693 L`) -> 3 files `<= 30,720 B` (already imports `./lib/command-modal-{state,adapters,render,host}.ts` at `L20,46,67,81`; zero `allowlist.tsv` rows):
     - `frontend/src/command-modal.ts` (`L1–414` + `L1365–1693`, `23,955 B` / `23.39 KiB`): facade retaining `installCommandModal` (`L98`) and auto-install (`L1692`).
     - `frontend/src/lib/command-modal-chat.ts` (`L415–839`, `13,679 B` / `13.36 KiB`): mini-chat, digest preview, and reset lifecycle (`destroyMiniBridge` `L415`..`sendDigest` `L772`).
     - `frontend/src/lib/command-modal-search-flow.ts` (`L840–1364`, `19,100 B` / `18.65 KiB`): board/quick-match/prefix search and results controller (`executeBoardPick` `L840`..`runAsyncPrefix` `L1332`).
  2. `agents-plugin-tool/frontend/src/overview-agents.ts` (`54,142 B`, `971 L`) -> 3 files `<= 30,720 B`:
     - `frontend/src/overview-agents.ts` (`L228–244` + `L301–514` + `L853–971`, `19,120 B` / `18.67 KiB`): keeps `ControllerOptions` (`L238`), `createController` (`L301`) including `createController.enter` (`L932`, `allowlist.tsv:180`), and re-exports all moved public types/functions so `overview-agents.test.ts` needs zero edits.
     - `frontend/src/lib/overview-agents-model.ts` (`L1–227` + `L245–300`, `16,368 B` / `15.98 KiB`): pure types, i18n helpers, status/formatting/parsing (`normalizeAgentStatus` `L107`..`parseOverviewAgentsPayload` `L216`), DOM builders, and warm-poll constants.
     - `frontend/src/lib/overview-agents-popover.ts` (`L515–852`, `18,654 B` / `18.22 KiB`): fit measurement (`fitPrepare`/`fitRead`/`fitApply`) and popover/detail rendering (`renderPopover`/`renderDetail`).
  3. `agents-plugin-tool/frontend/src/ws-view/compiler.ts` (`52,808 B`, `1,235 L`) -> 3 files `<= 30,720 B`:
     - `frontend/src/ws-view/compiler.ts` (`L1–28` + `L103–151` + `L437–451` + `L710–808` + `L955–977` + `L1064–1235`, `16,187 B` / `15.81 KiB`): keeps `MountTargetWithDiff` (`L25`), `createView` (`L103`) with `compileElementInner` dispatch (`L449`) and the inline `v:popover` branch (`L955–977`, containing `global.requestAnimationFrame` at `L972`, pinned by `allowlist.tsv:28`), `refreshTheme` (`L1185`), and `focusDiagram` (`L1192`).
     - `frontend/src/ws-view/compiler-helpers.ts` (`L29–102` + `L152–436`, `14,898 B` / `14.55 KiB`): chart fallback/mount, attached-when, and editorial/popover/interactive attribute helpers.
     - `frontend/src/ws-view/compiler-tags.ts` (`L452–709` + `L809–954` + `L978–1063`, `21,723 B` / `21.21 KiB`): editorial (`v:article` `L452`..`v:deep` `L647`) and interactive (`v:tabs` `L809`..`v:when` `L954`, `v:drawer` `L978`..`v:chart` `L999`) tag compilation handlers called from `compileElementInner`.
  4. `agents-plugin-tool/frontend/src/scenery/ground-meadow-terrain.ts` (`49,498 B`, `1,049 L`) -> 2 files `<= 30,720 B` (zero `allowlist.tsv` rows):
     - `frontend/src/scenery/ground-meadow-terrain.ts` (`L1–552`, `26,547 B` / `25.92 KiB`): terrain geometry/heightfield/palette builders plus re-exports of moved symbols so `ground-meadow.ts`, `ground-meadow-shaders-extra.ts`, and `ground-meadow-terrain.test.ts` require zero import edits.
     - `frontend/src/scenery/ground-meadow-flora.ts` (`L553–1049`, `22,951 B` / `22.41 KiB`): `L553–555` `Beach stones` section header + `STONE_COUNT` (`L556`), `buildShoreStones` (`L560`), `buildBladeTemplate` (`L618`), `buildGrassInstances` (`L667`), `buildMeadowRibbonTemplate` (`L753`), `buildSpruceTemplate` (`L807`), `uploadTemplate` (`L827`), `buildRibbonInstances` (`L847`), `buildLakeMesh` (`L968`), `buildBirdFlock` (`L994`).
- **Rejected alternatives:**
  - Placing new `command-modal-*` or `overview-agents-*` helper modules directly under `frontend/src/*.ts` was rejected because `build.mjs:79-85` would emit spurious top-level `generated/*.mjs` entrypoints.
  - Moving `createController.enter` (`overview-agents.ts:932`) or `v:popover`'s `global.requestAnimationFrame` (`ws-view/compiler.ts:972` inside `createView.compileElementInner`) out of their files was rejected because `fc.Validate` (`internal/frontendcontract/allowlist.go:68-83`) would fail with both an unallowlisted violation and a stale `allowlist.tsv` row.
  - Cutting `scenery/ground-meadow-terrain.ts` at `L555/556` was rejected because `L553–555` is the `Beach stones` heading for `STONE_COUNT` (`L556`).

## Constraints

- `T0 transparent`: zero behavior, DOM/CSS, Three.js/shader, `window.WsOverviewAgents`, or bundle export changes.
- Every resulting `.ts` file across all 11 split files must measure `<= 30,720 B` (`30 KiB`).
- Rebuild generated frontend bundles (`npm run --prefix agents-plugin-tool/frontend build`) and commit any regenerated `agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs` outputs cleanly without adding new top-level `generated/*.mjs` filenames.
- Zero edits to Go files, `internal/frontendcontract/testdata/allowlist.tsv`, or `.gitattributes`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- `261223-feat-companion-and-gallery-7scenery-overhaul` (2026-12-24, Result): "Soft-limit advisory for `agents-plugin-tool/frontend/src/scenery/ground-meadow-terrain.ts` (`49,498 B`, no `.gitattributes` exemption) logged in soft-limit backlog." — bearing: supports
- `f7f314b1` (2026-12-23, commit): "Slope forest is now drawn analytically in TERRAIN_FS (canopyRows) and shares colour, light and haze with the standing spruces, so there is no card geometry left to float or repeat." — bearing: constrains
- `a60754cd` (2026-12-21, commit): "Phase 1 explicitly preserves native and legacy fallback behavior, pinned by overview-agents.test.ts:46; rebuilt 95 frontend bundles, typechecked, and passed Overview + relay node tests." — bearing: constrains
- `261221-feat-subagent-active-time-include-wait-union` (2026-12-21, Decisions): "No new UI indicator; reuse existing cumulative active-time display (Owner `p149` pivot, `(6316)=a`)." — bearing: constrains
- `59ef2d10` (2026-12-17, commit): "A local source build can serve an empty classic script. Missing ownership must fall through to normal dismissal and controller teardown must tolerate absence." — bearing: constrains
- `afbc43e9` (2026-12-17, commit): "Scope explicit choices to the live panel, view key and kind. Keep a bounded scalar snapshot and validate the replacement's own targets before applying it without replaying actions." — bearing: constrains
- `261204-feat-pinned-gallery-new-page-3d-terrace-window` (2026-12-05, Result): "Aligned `GroundAdapter.render(camera, skyBase, layers?)` with the mockup's real `(camera, skyBase, layers)` contract using read-only `SkyBaseGroundView`." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 existing TS files split into 11 TS modules plus regenerated `internal/wsdashboard/assets/generated/*.mjs` |
| scope.surface | internal | Private module decomposition preserving all public exports, `window.WsOverviewAgents` (`build.mjs:340`), and bundle filenames |
| scope.new_public_symbol | no | All moved symbols are re-exported on original paths (`command-modal.ts`, `overview-agents.ts`, `ws-view/compiler.ts`, `scenery/ground-meadow-terrain.ts`) |
| scope.new_type_contract | no | Existing TS interfaces (`ControllerOptions`, `OverviewAgentsResponse`, `MountTargetWithDiff`, `AlpineHeightfield`) remain unchanged |
| scope.test_surface | existing | Verified via existing TS/Node suites (`command-modal-helpers.test.ts`, `overview-agents.test.ts`, `ws-view/{chart-mount,runtime}.test.ts`, `ground-meadow-terrain.test.ts`) and `TestDashboardAssetSourceAssembly` |
| complexity.reuse_points | confirmed | Follows existing `frontend/src/lib/command-modal-{state,adapters,render,host}.ts` pattern and landed Wave 1 split `261224-refactor-split-frontend-ts-wave1` |
| complexity.side_effect_risk | moderate | Mechanical split across 4 frontend modules plus bundle regeneration; zero Go, `allowlist.tsv`, or `.gitattributes` changes |
| risk.correctness | moderate | Closure state, module re-exports, `createController.enter` (`overview-agents.ts:932`), and `compileElementInner` (`compiler.ts:449`) must preserve exact runtime semantics |
| risk.fit | low | Directly mirrors Wave 1 TS split conventions (`261224-refactor-split-frontend-ts-wave1`) and `build.mjs:79-85` top-level entrypoint layout |
| risk.test | moderate | Full `npm run verify` (`typecheck`, `test`, `test:node`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`), `TestDashboardAssetSourceAssembly`, and `generate-package-assets.py --check` |
| risk.security_or_contract | moderate | Preserves `allowlist.tsv:28,180` pinned symbols, `build.mjs` entrypoint set, and `T0 transparent` bundle contract |

## Phases

### Phase 1: Split `command-modal.ts`, `overview-agents.ts`, `ws-view/compiler.ts`, and `scenery/ground-meadow-terrain.ts` `<= 30 KiB`

Extract the 7 helper modules listed in `## Decisions`, keep public re-exports and pinned allowlist symbols in place, rebuild frontend bundles, and verify zero regressions across TypeScript typecheck, unit tests, contract guards, and generated bundle parity.

Out of scope: other `frontend/src/**/*.ts` files (`lib/claude-import-picker.ts`, `lib/window-camera.ts`, `user-alert.ts`, etc.), visual/UI changes, Go code changes, and `.gitattributes`.

Verification:
1. `npm run --prefix agents-plugin-tool/frontend build` (via `ws/exec.locked`; confirm no new filenames under `internal/wsdashboard/assets/generated/`)
2. `npm run --prefix agents-plugin-tool/frontend typecheck`
3. `node --test agents-plugin-tool/frontend/src/lib/command-modal-helpers.test.ts agents-plugin-tool/frontend/src/overview-agents.test.ts agents-plugin-tool/frontend/src/ws-view/chart-mount.test.ts agents-plugin-tool/frontend/src/ws-view/runtime.test.ts agents-plugin-tool/frontend/src/scenery/ground-meadow-terrain.test.ts`
4. `npm run --prefix agents-plugin-tool/frontend verify` (run via `ws/exec.locked`; covers `typecheck`, `test`, `test:node`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`)
5. `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly' ./internal/wsdashboard)`
6. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
7. Confirm `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` is empty and `wc -c <= 30,720` on all 11 split `.ts` files.

### Result (580ed8cc) - 2026-12-24

Mechanically split all 4 oversized `agents-plugin-tool/frontend/src/` TypeScript files into 11 cohesive modules each `<= 30,720 B` (`T0 transparent`), preserved all public re-exports and pinned `allowlist.tsv` symbols with zero Go, test, `allowlist.tsv`, or `.gitattributes` edits, and rebuilt tracked `gallery-scenery.mjs`:

- `scenery/ground-meadow-terrain.ts` (`27,134 B`) + `scenery/ground-meadow-flora.ts` (`22,978 B`) (`7ce90fd8`): moved `L553–1049` (`Beach stones` heading through `buildBirdFlock`) into `ground-meadow-flora.ts`, kept `bandAltitude` and terrain/mirror/palette code untouched, and re-exported all moved values and types from `ground-meadow-terrain.ts`.
- `overview-agents.ts` (`20,549 B`) + `lib/overview-agents-model.ts` (`16,996 B`) + `lib/overview-agents-popover.ts` (`20,318 B`) (`9e76c2ce`): kept `ControllerOptions`, `createController`, `createController.enter` (`allowlist.tsv:180`), and public re-exports in `overview-agents.ts`; introduced typed `OverviewAgentsPopoverRuntime` bag; moved pure `fitEndedRow` math from `fitRead` into `fitApply` (write phase) so `fitRead` holds only DOM reads and passes `TestFrontendSourceContract` with zero `allowlist.tsv` edits.
- `command-modal.ts` (`13,357 B`) + `lib/command-modal-chat.ts` (`23,228 B`) + `lib/command-modal-search-flow.ts` (`28,007 B`) (`325fb7c2`): extracted mini-chat/bridge/picker/digest/reset and board/quick-match/prefix search controllers behind typed runtime bags (`CommandModalChatRuntime`, `CommandModalSearchRuntime`), keeping `installCommandModal` and auto-install in `command-modal.ts`.
- `ws-view/compiler.ts` (`15,928 B`) + `ws-view/compiler-helpers.ts` (`17,194 B`) + `ws-view/compiler-tags.ts` (`23,483 B`) (`e64ae0fa`): extracted chart/interactive/popover helpers and editorial/layout/interactive tag handlers behind `CompilerRuntime`, keeping `MountTargetWithDiff`, `createView`, `createView.compileElementInner` with inline `v:popover` rAF (`allowlist.tsv:28`), `refreshTheme`, and `focusDiagram` in `ws-view/compiler.ts`.
- `agents-plugin-tool/internal/wsdashboard/assets/generated/gallery-scenery.mjs` (`580ed8cc`): rebuilt via `node agents-plugin-tool/frontend/build.mjs --install` (99 bundles built, zero new top-level `generated/*.mjs` filenames; only tracked `gallery-scenery.mjs` changed).

Verification:
- `wc -c`: all 11 split `.ts` files `<= 30,720 B` (max `28,007 B` on `lib/command-modal-search-flow.ts`).
- `node agents-plugin-tool/frontend/build.mjs --install`: built 99 bundles, 0 new filenames in `generated/`.
- `npm run --prefix agents-plugin-tool/frontend verify`: exit 0 (`typecheck` pass, `test` 5,198 pass / 0 fail / 3 pre-existing skip, `test:node` 2,500 + 57 + 1 pass / 0 fail / 3 pre-existing skip, `TestFrontendSourceContract` + `TestJSTestwaitRatchet` ok in `6.845s`).
- Targeted `node --test` (5 ticket suites): 54 pass / 0 fail / 1 pre-existing skip (`overview-agents.test.ts`).
- `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly' ./internal/wsdashboard)`: ok (`3.991s`).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.
- `git diff d593496c5a29..580ed8cc69d1 -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv .gitattributes '*.go'`: empty.
- Pre-merge review (`full`, 4 `:large` independent read-only lenses over `d593496c5a299abf4e2ef8cb02ce155fc6025019..580ed8cc69d18c2e174a67beb17df89ab911f04a`): all 4 clean (`correctness`, `fit` [2 minor notes], `test`, `performance`), 0 Critical/Important findings, independent read-only receipts recorded.
