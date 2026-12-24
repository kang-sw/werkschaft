---
title: "frontend/src Wave 1 TypeScript 대형 파일 3종 30KiB 이하 기계적 분할"
related:
  261224-refactor-split-wswhiteboard-view-css-and-popup-composer: "Coordination only: disjoint allowlist rows and shared frontend rebuild; no landing prerequisite"
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 1 parallel lane 4 (frontend/src TS)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ff076b7efe3e603b
sage-review-completeness-reviewed: ff076b7efe3e603b
completed: 2026-12-24
---

# Split Wave 1 Oversized frontend/src TypeScript Files Under 30 KiB

## Background

Three TypeScript source modules under `agents-plugin-tool/frontend/src/` exceed 60 KiB and combine multiple responsibilities in a single file:

- `agents-plugin-tool/frontend/src/ws-view/canvas.ts` (`63,510 B` / `1,495 L`)
- `agents-plugin-tool/frontend/src/board-json/patch.ts` (`62,280 B` / `1,738 L`)
- `agents-plugin-tool/frontend/src/conv-motion/core.ts` (`61,673 B` / `1,441 L`)

Under Owner decisions `(6927)=a`, `(6928)=a`, and the 2026-12-24 04:34 KST overnight autonomy directive (Wave 1 parallel lane 4 of `261127-refactor-split-oversized-multi-responsibility-files`), split these 3 files mechanically into cohesive sibling `.ts` modules, each `<= 30 KiB` (`30,720 B`), with zero behavior change.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change TypeScript splits. `agents-plugin-tool/frontend/build.mjs:78-84` discovers top-level `frontend/src/*.ts` entrypoints; explicit classic builds at `build.mjs:299-303,489-495` cover ws-view and conv-motion. All three bundle sibling modules transitively without editing an entrypoint list.
- **Exact split plans** (all slices `<= 26 KiB` before import/export glue; line ranges and byte counts reflect the pre-split source as evidence):
  1. `agents-plugin-tool/frontend/src/ws-view/canvas.ts` (`63,510 B` / `1,495 L`) -> 3 sibling files:
     - `canvas.ts` (`L1–573`, `24,826 B`): interfaces (`NodeBox`..`BeatItem`), `buildInteractiveCanvas`, shell/camera/minimap math, and drag/zoom controls.
     - `canvas-detail.ts` (`L574–1048`, `20,067 B`): detail popover/sheet, beat/focus navigation, `tileMap` setup and render-state variables (`buildDetailDom`..`tileCheckRaf`), currently nested inside `buildInteractiveCanvas`.
     - `canvas-layout.ts` (`L1049–1495`, `18,617 B`): tile measurement, SVG mounting, Mermaid rendering, resize/Escape lifecycle and controller registration (`measureFlowTiles`..`return shell; }`), currently nested inside `buildInteractiveCanvas`.
     - **Contract guard sync:** `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv:25-27,183` pins `buildInteractiveCanvas`, `buildInteractiveCanvas.renderDetailViews`, `buildInteractiveCanvas.scheduleTileHeightCheck`, and `scroll-listener` on `frontend/src/ws-view/canvas.ts`. The sites are at `canvas.ts:680,695,817,819,1091`, all outside `L1–573`; extracting the nested bodies requires closure-state plumbing. Either keep those rAF/scroll sites inside `canvas.ts` or update those exact existing `allowlist.tsv` rows to the moved paths/symbols in the same commit without adding new debt rows.
  2. `agents-plugin-tool/frontend/src/board-json/patch.ts` (`62,280 B` / `1,738 L`) -> 3 sibling files (keep `patch.ts` re-exporting all existing public exports so `agents-plugin-tool/frontend/src/board-json.ts:14-23` requires zero changes):
     - `patch-inspect.ts` (`L1–492`, `15,770 B`): exported types, constants, shell/DOM inspection, and `lisKeys`/`computeStationaryKeys`.
     - `patch-morph.ts` (`L493–1083`, `20,704 B`): ordering/panel transfer and 3-way DOM morphing (`boardOrderSlots`..`morphShellStaticParts`).
     - `patch.ts` (`L1084–1738`, `25,806 B`): conflict/skip/slot helpers, `patchTopicDOM`, and public re-exports.
  3. `agents-plugin-tool/frontend/src/conv-motion/core.ts` (`61,673 B` / `1,441 L`) -> 3 sibling files (keep `core.ts` re-exporting existing public symbols):
     - `core-paint.ts` (`L1–495`, `21,683 B`): constants, palettes, `classifyTool`, Hermite/paint primitives, `MOTION_REGISTRY`, `SUMI`/`paintSweep`/`paintArc`.
     - `core-butterfly.ts` (`L496–819`, `16,680 B`): pure butterfly spawn swoop geometry, timing, and drawing (`BUTTERFLY_*`..`drawButterfly`).
     - `core.ts` (`L820–1441`, `23,310 B`): engine types, `createConvMotionCore`, and public re-exports.
     - **Test sync:** update `agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js:12,470,472` (which reads raw text of `conv-motion/core.ts` to assert absence of `drawSpawnSweep`, `fillRect(`, `bw * .32`, and `bh * .7`) to concatenate and scan all 3 `conv-motion/core*.ts` files so invariant coverage is preserved.
- **Rejected alternative:** Introducing new top-level `frontend/src/*.ts` entrypoints or barrel packages was rejected because `build.mjs` already bundles sibling modules transitively and existing importers already point at `canvas.ts`, `patch.ts`, and `core.ts`.

## Constraints

- **Compatibility:** `T0 transparent`; preserve every existing exported symbol, runtime DOM structure, and visual/motion behavior unchanged.
- **Generated assets:** Rebuild generated frontend bundles (`npm run --prefix agents-plugin-tool/frontend build`). `generate-package-assets.py --check` separately checks embedded wsflow package parity under `internal/wspackage/generated`.
- **Tracker relationship:** `261127-refactor-split-oversized-multi-responsibility-files` is an actionable coordination tracker, linked through `related:` rather than an epic `parent:`; it is not a hard prerequisite. Owner scope records `(6927)=a` and `(6928)=a` are quoted in commit `5be2c6455fff`; the complete implementation scope is restated here.
- **Shared edit surface:** `internal/frontendcontract/testdata/allowlist.tsv` is also named by `261224-refactor-split-wswhiteboard-view-css-and-popup-composer`; the rows are disjoint (this ticket: 25–27,183; whiteboard: 122,123,225). Both builds write `internal/wsdashboard/assets/generated/`; regenerate from the integrated sources and rerun `wswhiteboard/testdata/ws-view.test.cjs` after integrating both lanes.
- **Static guards:** Zero new `allowlist.tsv` debt rows; do not add test wait regressions or edit `.gitattributes`.
- **Required manuals** (read before editing covered paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/)

## Prior Decisions

- 2ca7b142286595c3f96a4589be0fb3cc0b98a1e1 (2026-12-18, commit): "Post-morph canonical restoration is the sole pressed-choice reconciliation path, so the redundant restoreChoiceState parameter was removed from the three morph helpers and their call chain." — bearing: constrains
- acd5519665128996a23cb55f17f288f1370a12c6 (2026-12-15, commit): "Invariant: only local-port.ts (createLocalConvMotionPort.resolveContext, lazily on the first canvas message, and only for its own canvas) calls getContext." — bearing: constrains
- 28c18657a6ac7053f56f46f62a1c7f2b0fd9770b (2026-12-04, commit): "Preserve camera framing, offscreen tile measurement, bounded height and degenerate-layout retries, native-detail views, scene/beat navigation, focus snapshots, and Escape guards" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Nine split TypeScript files plus frontend-wsdo-preview.test.js and existing allowlist rows. |
| scope.surface | internal | frontend/build.mjs#L78-L84; frontend/build.mjs#L299-L303; frontend/build.mjs#L489-L495; existing bundle exports preserved. |
| scope.new_public_symbol | no | Existing canvas.ts, patch.ts and core.ts entry exports retained; sibling exports are internal. |
| scope.new_type_contract | no | board-json.ts#L14-L23 and conv-motion/classic-api.ts#L11 retain existing caller contracts. |
| scope.test_surface | existing | ws-view/runtime.test.ts; board-json/*.test.ts; conv-motion/*.test.ts; frontend-wsdo-preview.test.js. |
| complexity.reuse_points | confirmed | Existing esbuild entrypoints and package.json verify script; existing canvas caller and patch/core import paths. |
| complexity.side_effect_risk | moderate | canvas.ts#L574-L1495 closes over live DOM, camera, render-state and lifecycle bindings. |
| risk.correctness | moderate | canvas.ts#L15-L1495 contains a single exported function; extracted nested bodies require equivalent state sharing. |
| risk.fit | low | Sibling ws-view, board-json and conv-motion modules already bundle transitively through build.mjs. |
| risk.test | moderate | Existing tests cover runtime and guards; moved lexical symbols require exact allowlist reconciliation. |
| risk.security_or_contract | moderate | Existing DOM/export contracts and debt ceiling must survive nested closure extraction; allowlist.tsv#L25-L27 and #L183. |

## Phases

### Phase 1: Split ws-view/canvas.ts, board-json/patch.ts, and conv-motion/core.ts <= 30 KiB

Split each of the 3 oversized TypeScript modules into the 3 cohesive sibling modules listed in `## Decisions`, keep public re-exports intact in `patch.ts` and `core.ts` (and `buildInteractiveCanvas` in `canvas.ts`), sync `internal/frontendcontract/testdata/allowlist.tsv` only if pinned rAF/scroll sites move, update `agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js` to concatenate all 3 `conv-motion/core*.ts` files, and rebuild generated frontend bundles.

Deferred scope: no behavior, CSS, API, or entrypoint changes; other oversized files remain in sibling Wave 1 tickets referenced under `261127-refactor-split-oversized-multi-responsibility-files`.

Verification:
- `npm run --prefix agents-plugin-tool/frontend build`
- `npm run --prefix agents-plugin-tool/frontend typecheck`
- `node --test agents-plugin-tool/frontend/src/ws-view/runtime.test.ts agents-plugin-tool/frontend/src/board-json/*.test.ts agents-plugin-tool/frontend/src/conv-motion/*.test.ts agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js`
- `npm run --prefix agents-plugin-tool/frontend verify` (run via `ws/exec.locked`; includes `TestFrontendSourceContract` and `TestJSTestwaitRatchet`)
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- Confirm `wc -c <= 30,720 B` on all 9 split `.ts` files:
  - `agents-plugin-tool/frontend/src/ws-view/canvas.ts`, `canvas-detail.ts`, `canvas-layout.ts`
  - `agents-plugin-tool/frontend/src/board-json/patch-inspect.ts`, `patch-morph.ts`, `patch.ts`
  - `agents-plugin-tool/frontend/src/conv-motion/core-paint.ts`, `core-butterfly.ts`, `core.ts`

### Result (a744f794f2) - 2026-12-24

- **What landed** (`0540075555..a744f794f2` on `impl/develop/stage-oboe-yard`):
  - `d6d84a2000` (`board-json`): split `patch.ts` into `patch-inspect.ts` (`15,359 B`), `patch-morph.ts` (`21,367 B`), and `patch.ts` (`27,198 B`), preserving all existing public exports and the post-morph canonical restoration invariant.
  - `af6c09a3c1` (`conv-motion`): split `core.ts` into `core-paint.ts` (`21,277 B`), `core-butterfly.ts` (`17,062 B`), and `core.ts` (`25,372 B`), preserving all existing public exports and the DOM-free/no-`getContext` invariant; updated `agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js` to concatenate and scan all 3 `conv-motion/core*.ts` files.
  - `a744f794f2` (`ws-view`): split `canvas.ts` into `canvas.ts` (`27,680 B`), `canvas-detail.ts` (`21,246 B`), and `canvas-layout.ts` (`20,001 B`) using shared `CanvasRuntime`/`CanvasDetailApi` state wiring (`buildInteractiveCanvas` public signature unchanged), and updated only the 4 pinned `ws-view/canvas.ts` rows (`L25–27`, `L183`) in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (243 debt rows unchanged).
- **Verification**:
  - `npm run --prefix agents-plugin-tool/frontend build`: pass (exit 0).
  - `npm run --prefix agents-plugin-tool/frontend verify` (`ws/exec.locked`): pass (exit 0; `typecheck` 0 errors, `test` 5,197 pass / 0 fail / 3 pre-existing skips, `test:node` 2,500 + 57 + 1 pass / 0 fail / 3 pre-existing skips, `contract` `TestFrontendSourceContract` + `TestJSTestwaitRatchet` pass in `6.218s`).
  - `node --test agents-plugin-tool/frontend/src/ws-view/runtime.test.ts agents-plugin-tool/frontend/src/board-json/*.test.ts agents-plugin-tool/frontend/src/conv-motion/*.test.ts agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js`: 187 pass, 0 fail, 0 skipped.
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: pass (exit 0).
  - `wc -c`: all 9 split `.ts` files `<= 30,720 B` (max `27,680 B`).
- **Decisions & Review**:
  - Updated the 4 existing `allowlist.tsv` rows (`L25–27`, `L183`) in place to match moved symbols in `canvas-detail.ts` and `canvas-layout.ts` rather than leaving wrapper rAF/scroll shims in `canvas.ts` (`DebtCeiling = 243` unchanged, zero net new debt).
  - Full 4-lens `:large` review (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`) over `0540075555..a744f794f2` completed clean (0 Critical, 0 Important; non-blocking Minor follow-ups noted: unused destructured `deps` / `CanvasRuntime` fields and redundant `detail` parameter in `ws-view/canvas*.ts`, plus optional populated-canvas render->select->rerender test `TST-01`).
