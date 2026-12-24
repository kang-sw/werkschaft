---
title: Wave 2 컴패니언 리그 스튜디오 JS 3종 기계적 분할 (rig-studio·stage·stage-gizmos)
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 821266d9cfa109c7
sage-review-completeness-reviewed: 821266d9cfa109c7
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Companion Rig Studio JS (`rig-studio`, `rig-studio-stage`, `rig-studio-stage-gizmos`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), three oversized first-party Rig Studio scripts live exclusively in `companionRigStudioScriptFiles` (`agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go:24-68`, entries `:60`, `:62`, `:67`) — completely disjoint from `pages.go` (`dashboardScriptFiles`, `companionScriptFiles`), `asset_source_test.go:40,108`, and active Office `ext-chat` work:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` (`39,823 B`, `951` lines, LF-only via `.gitattributes:9` and `git ls-files --eol` `i/lf w/lf`, `.gitattributes:71` `ws-size-guard-bytes=50K`, IIFE `(function (C) { ... })(window.WsCompanion);`, `allowlist.tsv:60-61` `raf`/`adapter` for `createStage.loop` at `L670-755` / `rAF` `L751` and `createStage.scheduleLoop` at `L163-168` / `rAF` `L166`).
   - Direct test readers: **8 unique test files / 10 read sites** (7 Node `.test.js`: `frontend-companion-rig-studio-stage.test.js:7`, `frontend-companion-rig-studio-replay.test.js:416`, `frontend-companion-rig-studio-history.test.js:349-351`, `frontend-companion-rig-studio.test.js:479-481,649`, `frontend-companion-rig-studio-gizmos-pivot.test.js:460,675`, `frontend-companion-rig-studio-pip.test.js:140`, `frontend-companion-clip-v2-runtime.test.js:390-391`; plus 1 frontend TS test: `frontend/src/lib/companion-rig-studio-author/bone-gizmo.test.ts:339-344`, which injects `__primeTest` at `"    return {\n      init,"` referencing closure-local `vrm`, `runtime`, and `captureVrmRestPose()`).
   - Raw textual cut at `L449` (`loadVrmaBuffer`) yields `18,071 B` + `21,752 B` but crosses 87 closure references (`81` A→B, `6` B→A) and would relocate `createStage.loop` (`allowlist.tsv:60`). Extracting VRM/VRMA/prop/pose/clip helpers (`L346-652` excluding `captureVrmRestPose` at `L528-535`, optionally including `L281-345` framing/camera helpers: `~13–16 KiB` + IIFE/context bridge) into a load-before-parent standalone IIFE sibling keeps `createStage`, `scheduleLoop`, `loop`, `captureVrmRestPose`, and `return { init, ... }` in `dashboard-companion-rig-studio-stage.js` (`~24–28 KiB`), requiring **zero `allowlist.tsv` edits** and keeping `bone-gizmo.test.ts:340-344` intact.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-gizmos.js` (`35,983 B`, `832` lines, LF-only via `.gitattributes:9` and `git ls-files --eol` `i/lf w/lf`, IIFE `(function (C) { ... })(window.WsCompanion);`, 0 `allowlist.tsv` rows).
   - Direct test readers: **8 unique test files / 10 read sites** (7 Node `.test.js`: `frontend-companion-rig-studio-joint-dots.test.js:41`, `frontend-companion-rig-studio-history.test.js:343-345`, `frontend-companion-rig-studio.test.js:473-475`, `frontend-companion-rig-studio-author-handles.test.js:70`, `frontend-companion-rig-studio-gizmos-pivot.test.js:208,458,673`, `frontend-companion-rig-studio-limb-handles.test.js:83`, `frontend-companion-rig-studio-pip.test.js:138`; plus 1 frontend TS test: `frontend/src/lib/companion-rig-studio-author/bone-gizmo.test.ts:203`).
   - Cohesive input/pointer/direct-drag subsystem (`L348-571`: `enterAltInputGuard` through `onCanvasPointerCancel` = `9,501 B` + IIFE/context bridge `~1.0–1.5 KiB` → `~11 KiB`) extracts cleanly into a load-before-parent standalone IIFE sibling, leaving `L1-347` (`14,667 B`) + `L572-832` (`11,815 B`) + bridge wiring (`~27 KiB`) in `dashboard-companion-rig-studio-stage-gizmos.js`.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js` (`38,907 B`, `984` lines, LF-only via `.gitattributes:9` and `git ls-files --eol` `i/lf w/lf`, primary IIFE `(function (C) { ... })(window.WsCompanion);` at `L1-955` using internal bridge `const S = C._rigStudio = C._rigStudio || {};` at `L268-298` and `C._rigStudio.mountTimeline(S)` at `L294`, followed by a second standalone desktop titlebar IIFE `(function () { ... })();` at `L958-984` (`1,627 B`) calling `window.WsDesktopTitlebarInset.set(root, detail.inset)` at `L976`; 0 `allowlist.tsv` rows).
   - Direct test readers: **6 unique JS/TS test files + 1 Go test** (5 Node `.test.js`: `frontend-companion-rig-studio-save.test.js:7-27` slicing contiguous `let explicitSave;` → `async function saveDirtyBatch(` → `async function deleteClipFromPack`, `frontend-companion-rig-studio-v2.test.js:98,122`, `frontend-companion-rig-studio-history.test.js:651-664`, `frontend-companion-rig-studio.test.js:259-262`, `frontend-companion-rig-studio-pip.test.js:505-510`; 1 frontend TS test: `frontend/src/lib/companion-rig-studio-author/viewport-shortcuts.test.ts:79-82` slicing `document.addEventListener?.("keydown", ...)` through `\n  window.WsRigStudio =`; plus Go test `titlebar_test.go:114-120` asserting `os.ReadFile("assets/dashboard-companion-rig-studio.js")` contains `"WsDesktopTitlebarInset.set("`).
   - Extracting pack persistence, reload, stage boot, and author mount (`L374-811`: `let explicitSave;` at `L374` through `saveAllDirty`, `saveDirtyBatch`, `deleteClipFromPack`, `ensureBuiltinSentinels`, `reloadPackCatalogOnly`, `ensureStage`, `mountAuthorIfAvailable`, `loadPackAndBoot` = `18,604 B` + IIFE/bridge `~1 KiB` → `~19.6 KiB`) into a load-before-parent standalone IIFE sibling (`C._rigStudio.mountPack(S)`) leaves `L1-373` (`12,550 B`) + `L812-955` (`6,126 B`) + titlebar IIFE `L956-984` (`1,627 B`) (`~20.3 KiB`) in `dashboard-companion-rig-studio.js` — preserving `titlebar_test.go:114-120` untouched, keeping `save.test.js:7-27`'s contiguous save/delete slice and bare identifier names intact inside `mountPack(S)`, and keeping `viewport-shortcuts.test.ts:79-82`'s contiguous `keydown`..`window.WsRigStudio` slice intact.

**CRITICAL DUAL-JOIN LOADER CONTRACT (`"\n;\n"` AND `""`):** Both `agents-plugin-tool/internal/wsdashboard/script_bundles.go:168` (`dashboardScriptParts(companionRigStudioScriptFiles, "\n;\n")`) and the live page renderer `agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go:185-193` (`:190-192`) join `companionRigStudioScriptFiles` with `"\n;\n"`, while `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:38-39` joins `fragments` entries with `.join('')` (no separator). A raw mid-IIFE text split would inject `;` inside a closure and cause a runtime `SyntaxError`. Therefore, every split sibling MUST be a **standalone IIFE** (`(function (C) { ... })(window.WsCompanion);` with terminating `;` and trailing LF) exchanging internal helpers/state via `C` / `C._rigStudio` (mirroring `dashboard-companion-rig-studio-timeline.js` `C._rigStudio.mountTimeline(S)`, `dashboard-companion-rig-studio-stage-{gizmos,quad}.js`, and `dashboard-settings-tiers-bundle-modal-{controls,render}.js`).

**Order, embed & leakage invariants to preserve:**
- `pages.go:29-31` (`//go:embed ... assets/dashboard-*.js ...`) already embeds all `assets/dashboard-*.js` files automatically (`companion_rig_studio.go:19-20` only embeds `assets/companion-rig-studio.tmpl`); zero `pages.go` edits are required.
- `companion_rig_studio_test.go:58-70` (`TestCompanionRigStudioBundleIsolationAndCaps`): studio-only files must NOT leak into `companionScriptFiles` (`:59-63`) or `dashboard.tmpl` (`:64-70`).
- `companion_rig_studio_test.go:93-107` (`TestCompanionRigStudioRouteSecurityAndRendering`): every script in `companionRigStudioScriptFiles` must exist and `dashboard-companion-rig-studio-pip.js` (`:55`) must remain ordered before `dashboard-companion-rig-studio-stage.js` (`:62`).
- `companion_rig_studio_test.go:280-292` (`:289`, `TestCompanionRigStudioSentinelScriptFollowsTimeline`): `dashboard-companion-rig-studio-timeline.js` (`:65`) must remain before `dashboard-companion-rig-studio-sentinel.js` (`:66`).
- `titlebar_test.go:114-120` (`TestDesktopTitlebarArchitecture`): `assets/dashboard-companion-rig-studio.js` must retain `WsDesktopTitlebarInset.set(`.
- `internal/wsagent/harness_name_scan_test.go` (`TestCommonCodeHasNoHarnessNameBranch`): 0 hits (avoid any harness tokens `werk`, `codex`, `claude`, `agy`, `pi` in new sibling filenames).

Shared dual-axis VRM files (`dashboard-companion-vrm-clip-rig.js`, `dashboard-companion-vrm-studio.js`) and `companion-rig-studio.tmpl` are intentionally kept out of this ticket so this ticket stays pure JS with zero `pages.go` touches.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal Rig Studio JS decomposition only; assembled studio runtime behavior, 3D stage gizmos, VRM/VRMA playback, save/history/replay flows, and external APIs (`window.WsRigStudio`, `C.rigStudioStage`, `C.rigStudioStageGizmos`) remain identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 3 Rig Studio JS files into 2 standalone IIFE siblings (`6` output `.js` files total), each strictly `<= 30,720 B` (`30 KiB`) with LF line endings preserved and syntactically valid individually, joined with `"\n;\n"` (`companion_rig_studio.go:190-192`, `script_bundles.go:168`), and joined with `""` (`asset-source.cjs:39`).
- **`(7080)` (technical, auto-confirmed) Load-before-parent standalone IIFE siblings with zero `allowlist.tsv` / `titlebar_test.go` churn:** Register each extracted standalone IIFE helper immediately **before** its parent in `companionRigStudioScriptFiles` and `asset-source.cjs` `fragments` (mirroring existing `stage-gizmos.js`/`stage-quad.js` before `stage.js`, `model`/`history`/`timeline`/`sentinel` before `rig-studio.js`, and commit `5b78f98e`):
  1. `dashboard-companion-rig-studio-stage-playback.js` before `dashboard-companion-rig-studio-stage.js` (after `stage-quad.js`, preserving `pip` before `stage`): extracts VRM/VRMA/prop/pose/clip helpers into a `C.rigStudioStagePlayback` standalone IIFE factory while keeping `createStage`, `scheduleLoop` (`allowlist.tsv:61`), `loop` (`allowlist.tsv:60`), `vrm`/`runtime`/`captureVrmRestPose`, and `return { init, ... }` (`bone-gizmo.test.ts:340-344`) in `dashboard-companion-rig-studio-stage.js`.
  2. `dashboard-companion-rig-studio-stage-gizmos-input.js` before `dashboard-companion-rig-studio-stage-gizmos.js` (after `preview.js`, before `stage-gizmos.js`): extracts the Alt input guard, direct-drag, keyboard axis lock, and pointer routing (`L348-571`) into a `C.rigStudioStageGizmosInput` standalone IIFE factory.
  3. `dashboard-companion-rig-studio-pack.js` before `dashboard-companion-rig-studio.js` (after `sentinel.js`, preserving `timeline` before `sentinel`): extracts `let explicitSave;` (`L374`) and `saveAllDirty`..`loadPackAndBoot` (`L374-811`) into `C._rigStudio.mountPack(S)` (mirroring `C._rigStudio.mountTimeline(S)`) with contiguous `explicitSave` / `saveAllDirty` / `saveDirtyBatch` / `deleteClipFromPack` bare identifiers preserved for `save.test.js:7-27`, while retaining UI bindings, `keydown`..`window.WsRigStudio` (`viewport-shortcuts.test.ts:79-82`), and the desktop titlebar IIFE (`L958-984`, `titlebar_test.go:114-120`) in `dashboard-companion-rig-studio.js`.
- **Centralize test asset reading in `asset-source.cjs`:** Register all 3 ordered `[sibling, parent]` pairs in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:38` `fragments` and migrate all 14 direct JS/TS test readers (12 Node `.test.js` files under `internal/wsdashboard/` + 2 frontend `.test.ts` files under `frontend/src/lib/companion-rig-studio-author/` via `createRequire(import.meta.url)`) to `readAssetSource('wsdashboard', ...)`.
- **Zero `allowlist.tsv` churn:** Because both `createStage.loop` (`allowlist.tsv:60`) and `createStage.scheduleLoop` (`allowlist.tsv:61`) stay inside `dashboard-companion-rig-studio-stage.js`, `allowlist.tsv` requires zero edits (verified by `go test -count=1 ./internal/frontendcontract`).
- **Rejected:** Raw mid-IIFE textual slicing (breaks under `"\n;\n"` join and splits `allowlist.tsv:60-61`); loading extracted factories after their parent (breaks load-time wiring and `asset-source.cjs` order); moving the titlebar IIFE out of `dashboard-companion-rig-studio.js` (breaks `titlebar_test.go:114-120`); modifying `pages.go` or bundling `companion-rig-studio.tmpl` / dual-axis `dashboard-companion-vrm-*.js` into this ticket.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Strict behavioral equivalence: mechanical split only — no 3D camera/gizmo/rigging logic changes, no DOM changes, no new globals outside the existing `window.WsCompanion` (`C` / `C._rigStudio`) internal namespace.
- Every modified and newly created `.js` asset file must be strictly `<= 30,720 B` (`30 KiB`), LF-only (`git ls-files --eol` `w/lf`), and syntactically valid individually (`node --check`), concatenated with `"\n;\n"`, and concatenated with `""`.
- Do not modify `pages.go`, `script_bundles.go`, `companion-rig-studio.tmpl`, `dashboard-companion-vrm-*.js`, `companion/default-pack/state-machine.js`, `allowlist.tsv`, `titlebar_test.go`, or `.gitattributes`.
- New sibling filenames must not contain harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`); verify `TestCommonCodeHasNoHarnessNameBranch`.
- Keep `allowlist.tsv:60-61` untouched (`createStage.loop` and `createStage.scheduleLoop` stay in `dashboard-companion-rig-studio-stage.js`), keep `WsDesktopTitlebarInset.set(` in `dashboard-companion-rig-studio.js` (`titlebar_test.go:114-120`), keep `"    return {\n      init,"` + closure-local `vrm`/`runtime`/`captureVrmRestPose()` in `dashboard-companion-rig-studio-stage.js` (`bone-gizmo.test.ts:340-344`), keep `let explicitSave;` .. `saveDirtyBatch` .. `deleteClipFromPack` contiguous with bare identifiers (`save.test.js:7-27`), and keep `document.addEventListener?.("keydown", ...)` .. `\n  window.WsRigStudio =` contiguous (`viewport-shortcuts.test.ts:79-82`).

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-playback.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-gizmos.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-gizmos-input.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-pack.js` (add)
- `agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go` (register the 3 new siblings immediately before their parents in `companionRigStudioScriptFiles` at `:60`, `:62`, `:67`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (register 3 ordered `[sibling, parent]` pairs in `fragments` at `:38`)
- 12 Node `.test.js` files under `agents-plugin-tool/internal/wsdashboard/` migrated from direct `fs.readFileSync` to `readAssetSource("wsdashboard", ...)`:
  - `frontend-companion-rig-studio.test.js` (`:259`, `:473-475`, `:479-481`, `:649`)
  - `frontend-companion-rig-studio-author-handles.test.js` (`:70`)
  - `frontend-companion-rig-studio-gizmos-pivot.test.js` (`:208`, `:458`, `:460`, `:673`, `:675`)
  - `frontend-companion-rig-studio-history.test.js` (`:343-345`, `:349-351`, `:651-664`)
  - `frontend-companion-rig-studio-joint-dots.test.js` (`:41`)
  - `frontend-companion-rig-studio-limb-handles.test.js` (`:83`)
  - `frontend-companion-rig-studio-pip.test.js` (`:138`, `:140`, `:505-510`)
  - `frontend-companion-rig-studio-replay.test.js` (`:416`)
  - `frontend-companion-rig-studio-save.test.js` (`:7`)
  - `frontend-companion-rig-studio-stage.test.js` (`:7`)
  - `frontend-companion-rig-studio-v2.test.js` (`:98`, `:122`)
  - `frontend-companion-clip-v2-runtime.test.js` (`:390-391`)
- 2 frontend `.test.ts` files under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` migrated via `createRequire(import.meta.url)("../../../../internal/wsdashboard/testdata/asset-source.cjs")`:
  - `bone-gizmo.test.ts` (`:203`, `:339`)
  - `viewport-shortcuts.test.ts` (`:79`)

## Prior Decisions

- 1eca686f (2026-12-24, commit): "T0 transparent verbatim classic-JS split under Wave 2 Batch 1A pages.go Slot 1. All 6 fragments are <= 30,720 B, LF-only. Zero allowlist.tsv, .gitattributes, or harness_name_scan_test.go edits." — bearing: supports
- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "Execute Bucket A production-first mechanical split in 2 waves (Wave 1 >= 60 KiB, Wave 2 35-60 KiB); target <= 30 KiB (<= 30,720 B); T0 transparent behavior-preserving mechanical split." — bearing: constrains
- aaf3a7ee (2026-12-21, commit): "Chose a narrow replay-only seam inside dashboard-companion-rig-studio-preview.js and dashboard-companion-rig-studio-stage.js triggered by the existing liveRenderGuarded flag." — bearing: constrains
- 1e32875e (2026-12-13, commit): "Reused the existing dashboard and whiteboard serving lists and extracted shared frame, viewer, document-frame, answer, and settings assembly helpers to prevent manifest drift." — bearing: constrains
- 5b78f98e (2026-12-03, commit): "Wired new files before their parents in pages.go, companion_rig_studio.go, asset_source_test.go, and Node test loaders; split rig-studio-stage into stage + stage-gizmos; behavior preserved." — bearing: supports
- e775ea01 (2026-11-29, commit): "Kept reloadPackCatalogOnly, pointercancel scrub cleanup, and stage?.setVrmaLoop?.(item.loop) in dashboard-companion-rig-studio.js to preserve frontend-companion-rig-studio.test.js source assertions." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Three Rig Studio JS assets split into 6 standalone IIFE files plus companion_rig_studio.go, asset-source.cjs, 12 Node .test.js files, and 2 frontend .test.ts files. |
| scope.surface | cross-module | Touches internal/wsdashboard assets and Go bundle wiring, internal/wsdashboard/testdata/asset-source.cjs, frontend/src/lib/companion-rig-studio-author tests, and internal/frontendcontract allowlist invariants. |
| scope.new_public_symbol | no | Public window.WsRigStudio, C.rigStudioStage, and C.rigStudioStageGizmos APIs remain identical; new siblings expose internal C.* / C._rigStudio.* factory hooks only. |
| scope.new_type_contract | no | Reuses existing C._rigStudio.mountTimeline(S) and C.rigStudioStage* controller delegation patterns; zero wire, DOM, schema, or manifest changes. |
| scope.test_surface | existing | Covered by existing companion_rig_studio_test.go, titlebar_test.go, asset_source_test.go, internal/frontendcontract, harness_name_scan_test.go, 12 Node .test.js suites, and 2 frontend .test.ts suites. |
| complexity.reuse_points | confirmed | companion_rig_studio.go#L24-L68 companionRigStudioScriptFiles, companion_rig_studio.go#L185-L193 and script_bundles.go#L168 join, asset-source.cjs#L38-L39 fragments, rig-studio.js#L268-L298 C._rigStudio.mountTimeline. |
| complexity.side_effect_risk | moderate | Shared closure state across 3 large IIFEs plus "\n;\n" bundle join and "" test-helper join require clean standalone IIFE factory bridges with zero state duplication. |
| risk.correctness | moderate | Preserving mutable closure bindings, rAF loop/replay guard state, direct-drag pointer handlers, and save/history/boot flows across extracted standalone IIFEs without behavioral drift. |
| risk.fit | low | Mirrors established load-before-parent Rig Studio module pattern (stage-gizmos, stage-quad, model, history, timeline, sentinel) and asset-source.cjs fragments map. |
| risk.test | moderate | Fourteen JS/TS test files read these 3 assets directly including source-slice VM harnesses (save.test.js, bone-gizmo.test.ts, viewport-shortcuts.test.ts) plus Go titlebar_test.go direct file read. |
| risk.security_or_contract | moderate | Must preserve companionScriptFiles isolation, pip-before-stage and timeline-before-sentinel ordering, allowlist.tsv:60-61 rAF adapters, titlebar inset check, and 0 harness-token scan hits. |

## Phases

### Phase 1: Mechanically split the 3 Companion Rig Studio JS files into <= 30 KiB standalone IIFEs

1. **Split the 3 Rig Studio scripts into 6 `<= 30,720 B` LF-only standalone IIFE files:**
   - **`dashboard-companion-rig-studio-stage-playback.js` + `dashboard-companion-rig-studio-stage.js`:** Extract cohesive VRM/VRMA/prop/pose/clip helpers (`L346-652` excluding `captureVrmRestPose`, optionally including `L281-345` framing/camera helpers for balanced headroom) into standalone IIFE `dashboard-companion-rig-studio-stage-playback.js` exporting an internal factory on `C` (e.g., `C.rigStudioStagePlayback`), wired via a compact shared state/accessor bridge from `createStage`. Retain `createStage`, `scheduleLoop` (`allowlist.tsv:61`), `loop` (`allowlist.tsv:60`), `vrm`/`runtime`/`captureVrmRestPose`, and `return { init, ... }` (`bone-gizmo.test.ts:340-344`) inside `dashboard-companion-rig-studio-stage.js` so `allowlist.tsv` needs zero edits.
   - **`dashboard-companion-rig-studio-stage-gizmos-input.js` + `dashboard-companion-rig-studio-stage-gizmos.js`:** Extract the Alt input guard, direct-drag press/move/end, keyboard axis lock, and canvas/document pointer routing (`L348-571`) into standalone IIFE `dashboard-companion-rig-studio-stage-gizmos-input.js` exporting an internal factory on `C` (e.g., `C.rigStudioStageGizmosInput`), wired from `createController` in `dashboard-companion-rig-studio-stage-gizmos.js`.
   - **`dashboard-companion-rig-studio-pack.js` + `dashboard-companion-rig-studio.js`:** Extract pack persistence, reload, stage boot, and author mount (`L374-811`: `let explicitSave;` at `L374`, `saveAllDirty`, `saveDirtyBatch`, `deleteClipFromPack`, `ensureBuiltinSentinels`, `reloadPackCatalogOnly`, `ensureStage`, `mountAuthorIfAvailable`, `loadPackAndBoot`) into standalone IIFE `dashboard-companion-rig-studio-pack.js` registering `C._rigStudio.mountPack(S)` (mirroring `C._rigStudio.mountTimeline(S)`), preserving contiguous `let explicitSave;` → `saveAllDirty` → `saveDirtyBatch` → `deleteClipFromPack` and their bare identifier names (`state`, `C`, `S`, `history`, `dirtyItems`, etc.) for `frontend-companion-rig-studio-save.test.js:7-27`. Retain UI refs/state/chrome/modes/undo-redo, UI event bindings (`pointercancel`/`stopScrub`, `setVrmaLoop`), contiguous `document.addEventListener?.("keydown", ...)` .. `\n  window.WsRigStudio =` (`viewport-shortcuts.test.ts:79-82`), and the desktop titlebar IIFE (`L958-984`, `WsDesktopTitlebarInset.set(`, `titlebar_test.go:114-120`) in `dashboard-companion-rig-studio.js`.
2. **Register in `companion_rig_studio.go`:** Insert each extracted sibling immediately before its parent in `companionRigStudioScriptFiles` (`agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go:24-68`):
   - `"dashboard-companion-rig-studio-stage-gizmos-input.js"` immediately before `"dashboard-companion-rig-studio-stage-gizmos.js"` (`:60`)
   - `"dashboard-companion-rig-studio-stage-playback.js"` immediately before `"dashboard-companion-rig-studio-stage.js"` (`:62`, after `stage-quad.js` and after `pip.js` at `:55`)
   - `"dashboard-companion-rig-studio-pack.js"` immediately before `"dashboard-companion-rig-studio.js"` (`:67`, after `sentinel.js` at `:66`, preserving `timeline` before `sentinel`)
   - Verify `pages.go:29` (`assets/dashboard-*.js`) covers all 3 new files without editing `pages.go`, and verify `allowlist.tsv:60-61` and `titlebar_test.go:114-120` remain untouched.
3. **Register in `asset-source.cjs` & migrate all 14 direct JS/TS test readers:**
   - Add the 3 ordered `[sibling, parent]` pairs to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:38`:
     - `"dashboard-companion-rig-studio-stage.js": ["dashboard-companion-rig-studio-stage-playback.js", "dashboard-companion-rig-studio-stage.js"]`
     - `"dashboard-companion-rig-studio-stage-gizmos.js": ["dashboard-companion-rig-studio-stage-gizmos-input.js", "dashboard-companion-rig-studio-stage-gizmos.js"]`
     - `"dashboard-companion-rig-studio.js": ["dashboard-companion-rig-studio-pack.js", "dashboard-companion-rig-studio.js"]`
   - Migrate all 12 direct Node `.test.js` readers under `agents-plugin-tool/internal/wsdashboard/` (`frontend-companion-rig-studio.test.js`, `frontend-companion-rig-studio-{author-handles,gizmos-pivot,history,joint-dots,limb-handles,pip,replay,save,stage,v2}.test.js`, `frontend-companion-clip-v2-runtime.test.js`) to `readAssetSource("wsdashboard", ...)`.
   - Migrate the 2 frontend TS test readers (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/bone-gizmo.test.ts:203,339` and `viewport-shortcuts.test.ts:79`) to `readAssetSource("wsdashboard", ...)` via `createRequire(import.meta.url)("../../../../internal/wsdashboard/testdata/asset-source.cjs")` (matching `frontend/src/lib/rail-label-feedback.test.ts:12-14`).
4. **Verify:**
   - Verify all 6 `.js` files are strictly `<= 30,720 B` (`wc -c`), LF-only (`git ls-files --eol` / zero `\r`), and pass `node --check` individually, joined with `"\n;\n"`, and joined with `""`.
   - Verify `git diff --name-only` confirms none of the forbidden files were modified (`pages.go`, `script_bundles.go`, `companion-rig-studio.tmpl`, `dashboard-companion-vrm-*.js`, `companion/default-pack/state-machine.js`, `allowlist.tsv`, `titlebar_test.go`, `.gitattributes`).
   - Run Go verification (using `ws/exec.locked` for multi-package/full-package runs per `policy.exec-locked-discipline`):
     - `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`
     - `(cd agents-plugin-tool && go test -count=1 -run 'TestCompanionRigStudio|TestDashboardAssetSource|TestDesktopTitlebarArchitecture' ./internal/wsdashboard)`
     - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
     - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
     - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
   - Run all 12 Node `.test.js` suites and both frontend `.test.ts` suites:
     - `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio.test.js agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio-{author-handles,gizmos-pivot,history,joint-dots,limb-handles,pip,replay,save,stage,v2}.test.js agents-plugin-tool/internal/wsdashboard/frontend-companion-clip-v2-runtime.test.js`
     - `node --test agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/bone-gizmo.test.ts agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/viewport-shortcuts.test.ts`

### Result (2a81dcbf) - 2026-12-24

- **Landed commits (`7b639017d1..2a81dcbf63`):**
  - `2e2b99cc`: Registered the 3 ordered `[sibling, parent]` pairs in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (preserving existing `dashboard-settings.css` and `wswhiteboardFragments` entries) and migrated the 14 planned direct JS/TS test readers (12 Node `.test.js` + 2 frontend `.test.ts`) to `readAssetSource("wsdashboard", ...)`.
  - `2732cb2b`: Mechanically split `dashboard-companion-rig-studio-stage-gizmos.js` (`21,930 B`) and extracted standalone IIFE `dashboard-companion-rig-studio-stage-gizmos-input.js` (`16,834 B`, `C.rigStudioStageGizmosInput`), registered before its parent in `companion_rig_studio.go`.
  - `db254926`: Mechanically split `dashboard-companion-rig-studio-stage.js` (`27,636 B`) and extracted standalone IIFE `dashboard-companion-rig-studio-stage-playback.js` (`17,355 B`, `C.rigStudioStagePlayback`), registered before its parent in `companion_rig_studio.go` while retaining `createStage`, `scheduleLoop` (`allowlist.tsv:61`), `loop` (`allowlist.tsv:60`), `vrm`/`runtime`/`captureVrmRestPose`, and `return { init, ... }` in `stage.js`.
  - `8bcdf376`: Mechanically split `dashboard-companion-rig-studio.js` (`20,520 B`) and extracted standalone IIFE `dashboard-companion-rig-studio-pack.js` (`20,593 B`, `C._rigStudio.mountPack(S)`), registered before its parent in `companion_rig_studio.go` while retaining UI bindings, `keydown`..`window.WsRigStudio`, and the desktop titlebar IIFE (`WsDesktopTitlebarInset.set(`) in `rig-studio.js`.
  - `2a81dcbf`: Round 1 review repair — migrated a 15th dynamic-filename direct reader (`agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio-quad.test.js`) to `readAssetSource("wsdashboard", ...)` and moved `const { readAssetSource } = createRequire(...)` below static ESM import declarations in `bone-gizmo.test.ts` and `viewport-shortcuts.test.ts`.
- **Verification:**
  - File budgets & EOL: all 6 split `.js` files strictly `<= 30,720 B` (`16,834` / `21,930` / `17,355` / `27,636` / `20,593` / `20,520` B), `CR=0` (`git ls-files --eol` `i/lf w/lf`), and passed `node --check` individually, joined with `"\n;\n"`, and joined with `""`.
  - Forbidden-file check: `git diff --name-only 7b639017d1..2a81dcbf63` confirmed zero edits to `pages.go`, `script_bundles.go`, `companion-rig-studio.tmpl`, `dashboard-companion-vrm-*.js`, `companion/default-pack/state-machine.js`, `allowlist.tsv`, `titlebar_test.go`, and `.gitattributes`.
  - Go checks: `go vet ./internal/wsdashboard` (pass), `go test -count=1 -run 'TestCompanionRigStudio|TestDashboardAssetSource|TestDesktopTitlebarArchitecture' ./internal/wsdashboard` (pass), `go test -count=1 ./internal/frontendcontract` (pass), `go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent` (pass), `go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil` (pass).
  - Frontend TS checks: `npm --prefix agents-plugin-tool/frontend run test` (`5198/5198` pass), `node --test bone-gizmo.test.ts viewport-shortcuts.test.ts` (`13/13` pass on `2a81dcbf`), `npm --prefix agents-plugin-tool/frontend run typecheck` (exit 0 on `2a81dcbf`).
  - Node suites: 10 migrated suites (`73/73` pass) + `frontend-companion-rig-studio-quad.test.js` (`10/10` pass on `2a81dcbf`) + focused `gizmos-pivot` (`2/2` pass) + focused `clip-v2-runtime` (`1/1` pass). Three pre-existing failures (`frontend-companion-clip-v2-runtime.test.js:341`, `frontend-companion-rig-studio-gizmos-pivot.test.js:393,545`) were independently reproduced on base HEAD `7b639017d1` with identical failure output.
- **Review:** Full 4-lens `:large` review (`review_scope: full`, `review_covered: 7b639017d1b481f71c0cf3805e23d523dd808270..2a81dcbf63c10ba80957be0defd793259beaca87`): Round 1 `fit` clean (1 minor, fixed in `2a81dcbf`), `performance` clean, `correctness` & `test` flagged missed quad reader (fixed in `2a81dcbf`); Round 2 fresh `:large` `correctness` and `test` both clean with authenticated read-only receipts at `2a81dcbf63`.
- **Decisions:** Added `frontend-companion-rig-studio-quad.test.js` as a 15th migrated test reader because its dynamic filename loop (`"dashboard-companion-rig-studio-" + name + ".js"`) loaded `stage-gizmos.js` directly without `stage-gizmos-input.js` (`2a81dcbf`).

