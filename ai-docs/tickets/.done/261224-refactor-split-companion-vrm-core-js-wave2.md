---
title: Wave 2 컴패니언 VRM 코어 JS 4종 기계적 분할 (vrm·avatar·clip-rig·studio)
blocked-by:
  - 261224-refactor-split-companion-stage-relay-js-wave2
  - 261224-refactor-split-companion-rig-studio-js-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-companion-stage-relay-js-wave2: "prerequisite (pages.go serialization)"
  261224-refactor-split-companion-rig-studio-js-wave2: "prerequisite (companion_rig_studio.go serialization)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6cece63cb467a498
sage-review-completeness-reviewed: 6cece63cb467a498
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Companion VRM Core JS (`vrm`, `vrm-avatar`, `vrm-clip-rig`, `vrm-studio`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four remaining unblocked oversized first-party Companion VRM JS files in `agents-plugin-tool/internal/wsdashboard/assets/` exceed `35 KiB` (`35,840 B`) at baseline `HEAD` (`6a3d4c70c880`), have **0 `allowlist.tsv` rows**, and are LF-only (0 CR bytes). Landing this ticket completes **100% of all unblocked Companion JS (`11/11`)** (with only `dashboard-companion-messenger-control.js` deferred behind live `ready/` `261210-feat-electron-ctrl-r-card-routing` per `261127:79`, and `dashboard-companion-vrm-props.js` already below threshold at `35,421 B`, `767` lines):

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js` (`40,620 B`, `955` lines, 0 CR bytes; single-axis IIFE `(function (C) { ... })(window.WsCompanion);` in `companionScriptFiles` at `pages.go:283`, joined with `""`; 0 `allowlist.tsv` rows; absent from `companion_rig_studio.go`, `frame_assets.go`, and `dashboardScriptFiles`).
   - Inside `makeVrmRig` (`L55`), `initSceneAndRenderer` begins at `L514` (`L1..513` = `20,236 B`, `L514..955` = `20,384 B`). Because this file is exclusively `""`-joined, a **verbatim no-separator fragment split** preserves the lexical closure with exact `cmp` parity (`dashboard-companion-vrm.js` `20,236 B` + `dashboard-companion-vrm-scene.js` `20,384 B`).
   - Note: `frontend-companion-vrm-spring.test.js:106-112` enforces a per-file raw byte guard (`< 40,960 B`) on `dashboard-companion-{vrm,vrm-spring,vrm-avatar,vrm-viewport}.js` — keeping that check raw continues to pass (`20,236 B < 40,960 B`), while its source-slice test at `:94` migrates to `readAssetSource`.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js` (`39,925 B`, `873` lines, 0 CR bytes; single-axis IIFE `(C)` in `companionScriptFiles` at `pages.go:282`, joined with `""`; 0 `allowlist.tsv` rows; absent from `companion_rig_studio.go`, `frame_assets.go`, and `dashboardScriptFiles`).
   - Inside `create(deps)` (`L131`), `syncVrma` begins at `L432` (`L1..431` = `20,114 B`, `L432..873` = `19,811 B`). Exclusively `""`-joined -> **verbatim no-separator fragment split** (`dashboard-companion-vrm-avatar.js` `20,114 B` + `dashboard-companion-vrm-avatar-sync.js` `19,811 B`).
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-rig.js` (`40,231 B`, `797` lines, 0 CR bytes; IIFE `(C)` `L1..797`, **DUAL-AXIS**: registered in BOTH `companionScriptFiles` at `pages.go:271` with `""` join AND `companionRigStudioScriptFiles` at `companion_rig_studio.go:51` with **`"\n;\n"` join** at `companion_rig_studio.go:190-192` & `script_bundles.go:168`; 0 `allowlist.tsv` rows).
   - `createClipRig(engine, options)` opens at `L4` and spans the full file (`host` at `L429..471`, `mixer` at `L473`, replay/checkpoint/trajectory engine at `L477..795` = `~16.6 KiB`, `C.createClipRig = createClipRig` at `L796`). Raw mid-IIFE text slicing is **unsafe** under `"\n;\n"`. Extracting the cohesive replay/checkpoint/trajectory subsystem (`L477..795`: `replayHost`, `replayMixer`, `replayCup`, `baseInputKey`, `replayBatch`, `solveAt`, `capturePin`, `captureTip`, `preceding`, `advance`, `prepareTrajectory`, `canonical`, `live`) into a **load-before-parent standalone IIFE** (`dashboard-companion-vrm-clip-rig-replay.js`, `~17.5 KiB`, publishing `C._createClipRigReplay`) leaves `dashboard-companion-vrm-clip-rig.js` (`~23.5 KiB`) with `createClipRig`, bone/prop/anchor/palm/pose/legacy/prop/eyes `host`, `mixer`, and `C.createClipRig`.
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-studio.js` (`36,363 B`, `825` lines, 0 CR bytes; IIFE `(C)` `L1..825`, **DUAL-AXIS**: registered in BOTH `companionScriptFiles` at `pages.go:256` with `""` join AND `companionRigStudioScriptFiles` at `companion_rig_studio.go:37` with **`"\n;\n"` join**; 0 `allowlist.tsv` rows).
   - `L1..293` (`14,581 B`) are pure top-level framing helpers (`DEG`, `HEADROOM_*`, `TYPING_*`, `ENV_METALNESS_MIN`, `clamp`, `typingFramingTargets`, `measureBust`, `normalizeAvatar`, `probeTypingCrown`, `solveBustFraming`, `measureFraming`, `alphaPixels`, `measureAlphaTopRow`, `scanAlphaTopRow`), cleanly separated at `L294` from `STUDIO_PRESETS` (`L301`), `createStudioLighting` (`L392`), `createPalmProbe`/`samplePalmProbe`/`measureSlotPoints` (`L596..672`), `normalizeDockedVrmMaterials` (`L705`), `calibrateBustHeadroom` (`L773`, which already references `C.vrmStudio.HEADROOM_MIN/MAX` and `C.vrmStudio.solveBustFraming`), and `Object.assign(C, ...)` (`L803..824`). Extracting `L1..293` into a **load-before-parent standalone IIFE** (`dashboard-companion-vrm-studio-framing.js`, `~15.0 KiB`, publishing `C._vrmStudioFraming`) leaves `dashboard-companion-vrm-studio.js` (`~22.0 KiB`) as a clean standalone IIFE merging framing exports into `C.vrmStudio`.

**CRITICAL DUAL-JOIN LOADER HAZARD (`"\n;\n"` AND `""`):**
Both `dashboard-companion-vrm-clip-rig.js` and `dashboard-companion-vrm-studio.js` are served in BOTH `companionScriptFiles` (`pages.go`, `""` join) AND `companionRigStudioScriptFiles` (`companion_rig_studio.go:190-192` & `script_bundles.go:168`, **`"\n;\n"` join**). Raw mid-closure text slicing causes a runtime `SyntaxError` in Rig Studio when `";"` is injected mid-IIFE. Therefore, following `261224-refactor-split-companion-rig-studio-js-wave2` (`(7080)`), split siblings for BOTH dual-axis files MUST be **standalone IIFEs** (`(function (C) { ... })(window.WsCompanion);` with terminating `;` and trailing LF), loaded immediately before their parent in BOTH `pages.go` (`companionScriptFiles`) and `companion_rig_studio.go` (`companionRigStudioScriptFiles`), exchanging internal helpers via `C`.

**Order, embed & guard invariants to preserve:**
- `pages.go:29` (`//go:embed ... assets/dashboard-*.js ...`) automatically embeds all 4 new `assets/dashboard-companion-*.js` files without touching `//go:embed`.
- `asset_source_test.go:54` pins `companionScriptFiles` order.
- `companion_director_test.go:191-194` pins the 4-file `companionScriptFiles` prefix before builtins.
- `companion_rig_studio_test.go:58-70` forbids `rig-studio`/`rig_studio` files from leaking into `companionScriptFiles` (shared `vrm-*` siblings belong in both lists, matching existing `vrm-clip-rig.js` and `vrm-studio.js`).
- `companion_rig_studio_test.go:93-107,280-292` checks `companionRigStudioScriptFiles` existence and ordering (`pip` before `stage`, `timeline` before `sentinel`).
- `internal/wsagent/harness_name_scan_test.go:294-318`: 0 hits — all 4 new filenames (`dashboard-companion-vrm-scene.js`, `dashboard-companion-vrm-avatar-sync.js`, `dashboard-companion-vrm-clip-rig-replay.js`, `dashboard-companion-vrm-studio-framing.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal Companion VRM JS decomposition only; assembled VRM stage, avatar, FK/clip-rig, studio lighting/outline, and Rig Studio runtime behavior remain identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 VRM JS files into 2 files (`8` output `.js` files total), each strictly `<= 30,720 B` (`30 KiB`) and LF-only.
- **`(7131)` (auto-confirmed technical) Hybrid verbatim (single-axis `""`) + load-before-parent standalone IIFE (dual-axis `""` + `"\n;\n"`) seams and exhaustive dynamic-stem reader migration:**
  - Single-axis `companionScriptFiles`-only files (`vrm.js`, `vrm-avatar.js`): split **verbatim** with `""` join (`dashboard-companion-vrm.js` `L1..513` `20,236 B` + `dashboard-companion-vrm-scene.js` `L514..955` `20,384 B`; `dashboard-companion-vrm-avatar.js` `L1..431` `20,114 B` + `dashboard-companion-vrm-avatar-sync.js` `L432..873` `19,811 B`) over introducing synthetic `C` bridges at mid-function seams, preserving exact lexical closures and `cmp` byte parity.
  - Dual-axis files (`vrm-clip-rig.js`, `vrm-studio.js`): split into **load-before-parent standalone IIFEs** (`dashboard-companion-vrm-clip-rig-replay.js` exposing `C._createClipRigReplay` before `dashboard-companion-vrm-clip-rig.js`; `dashboard-companion-vrm-studio-framing.js` exposing `C._vrmStudioFraming` before `dashboard-companion-vrm-studio.js`), syntactically valid individually, joined with `"\n;\n"` (`companionRigStudioScriptFiles`), and joined with `""` (`companionScriptFiles` & `asset-source.cjs:39`).
  - Register all 4 ordered fragment arrays in `testdata/asset-source.cjs:39` `fragments` map and migrate **every** literal reader AND **every** dynamic-stem (`dashboard-companion-${name}.js`) JS/TS test reader loading `vrm`, `vrm-avatar`, `vrm-clip-rig`, or `vrm-studio` to `readAssetSource("wsdashboard", ...)`, while keeping `frontend-companion-vrm-spring.test.js:106-112` raw per-file byte-guard (`< 40,960 B`) intact (passing because each split file is `<= 30,720 B`).
  - *Rejected:* Raw mid-IIFE text slicing on `vrm-clip-rig.js` or `vrm-studio.js` (breaks under `"\n;\n"` join); rewriting `vrm.js`/`vrm-avatar.js` closures unnecessarily when single-axis verbatim split has exact `cmp` parity; converting `vrm-spring.test.js:106-112`'s per-file byte guard into a concatenated read.
- **Dual serialization (`blocked-by`):** Blocked by both `261224-refactor-split-companion-stage-relay-js-wave2` (`pages.go` / `asset_source_test.go` / `asset-source.cjs`) and `261224-refactor-split-companion-rig-studio-js-wave2` (`companion_rig_studio.go`) to guarantee zero merge conflicts across both loader lists.
- **Rejected:** Touching `companion-rig-studio.tmpl`, `dashboard-companion-messenger-control.js`, `allowlist.tsv`, `frame_assets.go`, `script_bundles.go`, `pages_script_map.go`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral equivalence (`T0`): mechanical split only — zero 3D/VRM/FK/shader logic changes and zero new globals outside `window.WsCompanion` (`C`).
- Every modified and newly created `.js` file (all 8 files) must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Verbatim `cmp` parity must exit 0 for `vrm.js` + `vrm-scene.js` and `vrm-avatar.js` + `vrm-avatar-sync.js`; all 4 dual-axis files (`vrm-clip-rig-replay.js`, `vrm-clip-rig.js`, `vrm-studio-framing.js`, `vrm-studio.js`) must pass `node --check` individually, joined with `"\n;\n"`, and joined with `""`.
- New sibling filenames (`dashboard-companion-vrm-scene.js`, `dashboard-companion-vrm-avatar-sync.js`, `dashboard-companion-vrm-clip-rig-replay.js`, `dashboard-companion-vrm-studio-framing.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`); verify `TestCommonCodeHasNoHarnessNameBranch`.
- Preserve `frontend-companion-vrm-spring.test.js:106-112` raw per-file `< 40,960 B` byte guard.
- Do not modify `allowlist.tsv`, `companion-rig-studio.tmpl`, `dashboard-companion-messenger-control.js`, `companion/default-pack/state-machine.js`, `companion-*-runtime.mjs`, `frame_assets.go`, `script_bundles.go`, `pages_script_map.go`, or `.gitattributes`.
- Cited line numbers reflect baseline `6a3d4c70c880`; rebase onto `develop` after both `blocked-by` prerequisites land and locate insertion points by filename/symbol rather than fixed line numbers.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js` (modify) + `dashboard-companion-vrm-scene.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js` (modify) + `dashboard-companion-vrm-avatar-sync.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-rig-replay.js` (add) + `dashboard-companion-vrm-clip-rig.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-studio-framing.js` (add) + `dashboard-companion-vrm-studio.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`companionScriptFiles` at `:256,271,282,283`)
- `agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go` (`companionRigStudioScriptFiles` at `:37,51` for `vrm-studio-framing.js` and `vrm-clip-rig-replay.js`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`companionScriptFiles` at `:54`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments` entries at `:39` for all 4 logical filenames)
- Direct literal & dynamic-stem Node test/support readers under `agents-plugin-tool/internal/wsdashboard/` (34 raw files — 9 literal + 25 dynamic-stem, including shared helper `testdata/companion-vrm-test-support.cjs` — to migrate to `readAssetSource("wsdashboard", ...)`, noting some dynamic loops already switched in `4A` if shared):
  - Literal direct readers: `frontend-companion-props-variants.test.js` (`:21,65,306`), `frontend-companion-vrm-cadence.test.js` (`:80`; `:149` dynamic loop), `frontend-companion-vrm-clip.test.js` (`:23-29,678,1065,1159`), `frontend-companion-vrm-spring.test.js` (`:94` only; keep `:106-112` raw byte guard!), `frontend-companion-live-mixer.test.js` (`:347-348`), `frontend-companion-clip-v2-runtime.test.js` (`:17,390-391`), `frontend-companion-vrm-outline.test.js` (`:8-12`), `frontend-companion-rig-studio-pip.test.js` (`:598-601`), `testdata/companion-vrm-fk-parity.test.cjs` (`:11-14`)
  - Dynamic stem-loop (`dashboard-companion-${name}.js`) readers: `frontend-companion-cues.test.js` (`:9-10`), `frontend-companion-director.test.js` (`:9`), `frontend-companion-messenger.test.js` (`:156-157`), `frontend-companion-motion.test.js` (`:22-24`), `frontend-companion-phone-grip.test.js` (`:71`), `frontend-companion-prop-ownership.test.js` (`:64-66`), `frontend-companion-props-models.test.js` (`:64-66`), `frontend-companion-rig-studio-replay.test.js` (`:50`), `frontend-companion-sources.test.js` (`:604-605`), `frontend-companion-studio.test.js` (`:22-23`), `frontend-companion-vrm-clip-anchors.test.js` (`:16-17`), `frontend-companion-vrm-lifecycle.test.js` (`:9,68`), `frontend-companion-vrm-speech.test.js` (`:21-27`), `frontend-companion-window-modes.test.js` (`:166-167`), `frontend-companion.test.js` (`:9-10`), `testdata/companion-directional-gaze.test.cjs` (`:16-20`), `testdata/companion-dogfood-fixes.test.cjs` (`:10-14`), `testdata/companion-head-anchor.test.cjs` (`:18-24`), `testdata/companion-motion-pose-feedback.test.cjs` (`:19-20,33,388,445-447`), `testdata/companion-phone-typing-ik.test.cjs` (`:16,30,142`), `testdata/companion-thinking-slerp.test.cjs` (`:18,50,93`), `testdata/companion-visibility-lifecycle.test.cjs` (`:135-136`), `testdata/companion-vrm-polish-1778.test.cjs` (`:13,35`), `testdata/companion-vrm-test-support.cjs` (`:17-18`), `testdata/companion-vrm-variants.test.cjs` (`:16,31`)
  - (Verified already using `readAssetSource` — served transparently once `asset-source.cjs:39` is updated: `frontend-companion-default-conductor.test.js`, `frontend-companion-host-authority.test.js:10`, `testdata/companion-alert-away.test.cjs:17`.)
- Direct & dynamic-stem frontend TS test readers (5 files under `agents-plugin-tool/frontend/src/lib/`, migrated via `createRequire(import.meta.url)` to `readAssetSource("wsdashboard", ...)`):
  - `companion-pose-ownership.test.ts` (`:55-57`)
  - `companion-clip-v2/ownership-runtime.test.ts` (`:15-16`)
  - `companion-clip-v2/palm-solver.test.ts` (`:13-14`)
  - `companion-clip-v2/studio-runtime.test.ts` (`:14-15`)
  - `companion-rig-studio-author/limb-fixture.test.ts` (`:18-19`)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `261224-refactor-split-companion-rig-studio-js-wave2` (2026-12-24, Decisions): "`(7080)` Load-before-parent standalone IIFE siblings safe under both `"\n;\n"` (`companionRigStudioScriptFiles`) and `""` (`asset-source.cjs`), sharing internal hooks on `C`." — bearing: supports
- `e182c97aa5e3` (2026-12-21, commit): "Clip-rig `getPropObjects` returns only real scene-mounted `ws-clip-coffee` (`cup && cup.parent`), never forces `cupModel()` lazy creation and never exposes `replayCup`; `enforceSelectorPropMask` skips `userData.wsClipOwned === true`." — bearing: constrains
- `08dd69e4431a` (2026-12-13, commit): "`frontend-companion-vrm-spring.test.js` enforces `'modified VRM assets remain below the byte guard'` (`< 40,960 B` per raw file) on `vrm`, `vrm-spring`, `vrm-avatar`, `vrm-viewport`." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 Companion VRM JS assets split into 8 files plus pages.go, companion_rig_studio.go, asset_source_test.go, testdata/asset-source.cjs, 34 Node test/support files, and 5 frontend TS tests |
| scope.surface | cross-module | Touches internal/wsdashboard assets and dual Go loaders (companionScriptFiles and companionRigStudioScriptFiles), testdata/asset-source.cjs, and frontend/src/lib companion TS tests |
| scope.new_public_symbol | no | Public WsCompanion VRM exports (makeVrmRig, vrmAvatar, createClipRig, vrmStudio) remain identical; dual-axis siblings publish internal C._* hooks only |
| scope.new_type_contract | no | Zero wire, VRM pack, Clip V2, DOM, or manifest schema changes |
| scope.test_surface | existing | Updates existing asset_source_test.go, testdata/asset-source.cjs, and literal plus dynamic-stem JS/TS test readers while keeping vrm-spring.test.js raw byte guard |
| complexity.reuse_points | confirmed | Reuses Wave 1 verbatim split for single-axis "" files and Rig Studio (7080) load-before-parent standalone IIFE pattern for dual-axis "" + "\n;\n" files |
| complexity.side_effect_risk | moderate | Dual-axis "\n;\n" vs "" loader safety across pages.go and companion_rig_studio.go plus 39 literal and dynamic-stem JS/TS test/support files |
| risk.correctness | moderate | Preserving mutable closure/replay/checkpoint state across C._createClipRigReplay bridge, replayCup isolation (e182c97aa5e3), and exact "" parity for vrm and vrm-avatar |
| risk.fit | low | Completes 100% of unblocked Companion JS following established Wave 2 serialization and standalone IIFE conventions |
| risk.test | moderate | High dynamic-stem loader fan-out (25+ dashboard-companion-${name}.js VM loops and 5 frontend TS tests) plus source-slice tests and vrm-spring raw byte guard |
| risk.security_or_contract | moderate | Preserves companionScriptFiles isolation, pip-before-stage and timeline-before-sentinel ordering, zero allowlist.tsv edits, and zero harness-token filenames |

## Phases

### Phase 1: Mechanically split the 4 Companion VRM Core JS files into <= 30 KiB files

Before editing any file (after rebasing onto both `261224-refactor-split-companion-stage-relay-js-wave2` and `261224-refactor-split-companion-rig-studio-js-wave2`), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for verbatim parity and untouched-path checks in `## Verification`.

1. **Split the 4 VRM JS files into `8` `<= 30,720 B` LF-only files per `(7131)`:**
   - **Single-axis verbatim `""` splits:**
     - `dashboard-companion-vrm.js` (`40,620 B`, `955` L): retain `L1..513` (`20,236 B`) in `dashboard-companion-vrm.js`; move `L514..955` (`20,384 B`, starting at `initSceneAndRenderer`) into `dashboard-companion-vrm-scene.js`.
     - `dashboard-companion-vrm-avatar.js` (`39,925 B`, `873` L): retain `L1..431` (`20,114 B`) in `dashboard-companion-vrm-avatar.js`; move `L432..873` (`19,811 B`, starting at `syncVrma`) into `dashboard-companion-vrm-avatar-sync.js`.
   - **Dual-axis load-before-parent standalone IIFE splits (`(function (C) { ... })(window.WsCompanion);` + LF):**
     - `dashboard-companion-vrm-clip-rig-replay.js` (`~17.5 KiB`, loaded **before** parent): standalone IIFE publishing `C._createClipRigReplay(ctx)` encapsulating the replay/checkpoint/trajectory engine (`L477..795`: `replayHost`, `replayMixer`, `replayCup` kept internal per `e182c97aa5e3`, `baseInputKey`, `replayBatch`, `solveAt`, `capturePin`, `captureTip`, `preceding`, `advance`, `prepareTrajectory`, `canonical`, `live`), where `ctx` supplies `{ THREE, engine, host, mixer, bones, solvers, propBaselines, stagedProps, restWorld, syncBones, anchorInto, palmInto, getFrameState, setFrameState }` (read/write accessors for mutable `createClipRig` closure locals) and returns `{ canonical, live, reset, ... }` matching `createClipRig`'s exported replay/trajectory methods.
     - `dashboard-companion-vrm-clip-rig.js` (`~23.5 KiB`): standalone IIFE retaining `createClipRig`, bone/prop/anchor/palm/pose/legacy/prop/eyes `host`, `mixer`, delegating replay/trajectory methods to `C._createClipRigReplay(...)`, and exporting `C.createClipRig`.
     - `dashboard-companion-vrm-studio-framing.js` (`~15.0 KiB`, loaded **before** parent): standalone IIFE extracting pure top-level framing constants and helpers (`L1..293`: `DEG`, `HEADROOM_*`, `TYPING_*`, `ENV_METALNESS_MIN`, `clamp`, `typingFramingTargets`, `measureBust`, `normalizeAvatar`, `probeTypingCrown`, `solveBustFraming`, `measureFraming`, `alphaPixels`, `measureAlphaTopRow`, `scanAlphaTopRow`) onto `C._vrmStudioFraming`.
     - `dashboard-companion-vrm-studio.js` (`~22.0 KiB`): standalone IIFE reading `C._vrmStudioFraming`, retaining `STUDIO_PRESETS`, `createStudioLighting`, palm probe, `measureSlotPoints`, `normalizeDockedVrmMaterials`, `calibrateBustHeadroom`, and assembling the identical `Object.assign(C, { vrmStudio: { ... } })` export.
2. **Register siblings in Go (locate by filename/symbol after rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go` (`companionScriptFiles`):
     - Insert `"dashboard-companion-vrm-studio-framing.js"` **before** `"dashboard-companion-vrm-studio.js"` (`:256`).
     - Insert `"dashboard-companion-vrm-clip-rig-replay.js"` **before** `"dashboard-companion-vrm-clip-rig.js"` (`:271`).
     - Insert `"dashboard-companion-vrm-avatar-sync.js"` **after** `"dashboard-companion-vrm-avatar.js"` (`:282`).
     - Insert `"dashboard-companion-vrm-scene.js"` **after** `"dashboard-companion-vrm.js"` (`:283`).
   - `agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go` (`companionRigStudioScriptFiles`):
     - Insert `"dashboard-companion-vrm-studio-framing.js"` **before** `"dashboard-companion-vrm-studio.js"` (`:37`).
     - Insert `"dashboard-companion-vrm-clip-rig-replay.js"` **before** `"dashboard-companion-vrm-clip-rig.js"` (`:51`).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror the 4 `companionScriptFiles` insertions (`:54`).
3. **Register in `testdata/asset-source.cjs:39` & migrate all literal + dynamic-stem JS/TS test readers:**
   - Add 4 ordered entries to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:39`:
     - `"dashboard-companion-vrm.js": ["dashboard-companion-vrm.js", "dashboard-companion-vrm-scene.js"]`
     - `"dashboard-companion-vrm-avatar.js": ["dashboard-companion-vrm-avatar.js", "dashboard-companion-vrm-avatar-sync.js"]`
     - `"dashboard-companion-vrm-clip-rig.js": ["dashboard-companion-vrm-clip-rig-replay.js", "dashboard-companion-vrm-clip-rig.js"]`
     - `"dashboard-companion-vrm-studio.js": ["dashboard-companion-vrm-studio-framing.js", "dashboard-companion-vrm-studio.js"]`
   - Migrate all literal and dynamic-stem Node test readers in `## Affected Files` to `readAssetSource("wsdashboard", ...)` (retaining `frontend-companion-vrm-spring.test.js:106-112` raw per-file `< 40,960 B` check untouched).
   - Migrate all 5 frontend TS test readers (`companion-pose-ownership.test.ts`, `companion-clip-v2/{ownership-runtime,palm-solver,studio-runtime}.test.ts`, `companion-rig-studio-author/limb-fixture.test.ts`) via `createRequire(import.meta.url)` to `readAssetSource("wsdashboard", ...)`.

### Result (615c77358c52) - 2026-12-24

- Split the 4 Companion VRM core JS files into 8 LF-only files, each strictly `<= 30,720 B` (`56a776bd7382`):
  - Single-axis verbatim `""`-join splits: `dashboard-companion-vrm.js` (`20,236 B`) + `dashboard-companion-vrm-scene.js` (`20,384 B`, SHA-256 `254efd027f7300317445fb44659608bb1fdacda292d79445a183f18e91331bdf` matches base `294b80b360d6`); `dashboard-companion-vrm-avatar.js` (`20,114 B`) + `dashboard-companion-vrm-avatar-sync.js` (`19,811 B`, SHA-256 `bab4ec51cffabba431c69d9169bea1d50ff05c98334b25393a9221c3b3ddf154` matches base `294b80b360d6`).
  - Dual-axis standalone IIFE load-before-parent splits (safe under both `"\n;\n"` and `""` joins): `dashboard-companion-vrm-clip-rig-replay.js` (`16,032 B`, publishing `C._createClipRigReplay`, keeping `replayCup` internal) + `dashboard-companion-vrm-clip-rig.js` (`25,870 B`, shared mutable `rs` object); `dashboard-companion-vrm-studio-framing.js` (`14,867 B`, publishing `C._vrmStudioFraming`, calling `C.vrmStudio.normalizeDockedVrmMaterials`) + `dashboard-companion-vrm-studio.js` (`22,072 B`).
- Registered fragments in `pages.go`, `companion_rig_studio.go`, `asset_source_test.go`, and `testdata/asset-source.cjs`. Zero edits to `allowlist.tsv`, templates, bundles, `frame_assets.go`, `script_bundles.go`, `pages_script_map.go`, or `.gitattributes`. Preserved raw `< 40,960 B` guard in `frontend-companion-vrm-spring.test.js:106-112`.
- Migrated all literal and dynamic-stem JS/CJS/TS test readers to `readAssetSource("wsdashboard", ...)`, including 4 additional missed dynamic-stem readers caught by Round 1 `correctness` and `test` review (`615c77358c52`): `testdata/companion-vrm-polish-1778.test.cjs`, `testdata/companion-vrm-elbow-framing.test.cjs`, `frontend/src/lib/companion-clip-v2/anchor-pin.test.ts`, and `frontend/src/lib/companion-clip-v2/ik-determinism.test.ts` (restoring `const step = 1 / 30` rewrite moved to `vrm-clip-rig-replay.js:12`).
- Verification:
  - Sizes/CR/cmp/SHA-256/dual-axis `node --check`/untouched-files `git diff --exit-code`/`go vet ./internal/wsdashboard`: PASS.
  - `go test -count=1 -run 'TestAssetSource|TestCompanion|TestScriptBundle|TestPage' ./internal/wsdashboard`: ok (`86.243s`).
  - `go test -count=1 ./internal/frontendcontract`: ok (`6.237s`); `TestCommonCodeHasNoHarnessNameBranch`: ok (`2.964s`); `TestTestwaitRatchet|TestWindowsTestStaticGuards`: ok (`4.616s`).
  - Full unfiltered `./internal/wsdashboard` hit default 10m Go timeout progressing at `TestRailLayoutRoute` (3s); 2 rail failures during that loaded run (`TestExecJobsChangedReachesTheRailStream`, `TestRailHistorySeqRegionPreservesKeyedRailRows`) passed in isolation (`ok 9.602s`).
  - Frontend TS tests: initial 5 files `19/19` pass + Round 2 `anchor-pin.test.ts` & `ik-determinism.test.ts` `39/39` pass.
  - Node/CJS tests: `385/392` pass (`companion-vrm-variants` `3/3` pass; Round 2 `polish-1778` + `elbow-framing` `13/13` pass); 7 failures across 3 pre-existing baseline tests reproduced verbatim on base `294b80b360d6`: `testdata/companion-thinking-slerp.test.cjs` (4x step 0 jump 13.6deg), `frontend-companion-clip-v2-runtime.test.js:341` (pending state uses procedural), and `frontend-companion.test.js:407,427` (relay tests).
- Review (`full`, medium-clamped, 2 rounds, zero `escalation:` signals):
  - Round 1 (`56a776bd7382`): `performance` clean (`55577df2-01-findings.md`), `fit` clean with 1 minor (`84b57576-01-findings.md`), `correctness` (`b28a71ef-01-findings.md`) and `test` (`a22bdd21-01-findings.md`) flagged 4 missed raw readers.
  - Round 2 (`615c77358c52`): `correctness` clean (`5a16e36f-01-findings.md`), `test` clean with 4 minor unused `fs`/`path` imports in untouched files (`b5136a3d-01-findings.md`). Clean receipts recorded on `294b80b360d6644660a1fbdff6297fee77088655..615c77358c520b7da52b49a50a7c71f2b1f7a4eb`.

## Verification

1. **Byte-size, LF-only EOL, verbatim parity, syntax, and untouched-file guards** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)`:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 8 `.js` files.
   - Verify verbatim `cmp` exits 0 for single-axis splits:
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-scene.js)`
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar-sync.js)`
   - Verify dual-axis standalone IIFE syntax (`node --check`) individually, joined with `"\n;\n"`, and joined with `""` for both `vrm-clip-rig` and `vrm-studio` pairs.
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/state-machine.js agents-plugin-tool/internal/wsdashboard/frame_assets.go agents-plugin-tool/internal/wsdashboard/script_bundles.go agents-plugin-tool/internal/wsdashboard/pages_script_map.go`.
2. **Go suites** (`ws/exec.locked` for full/multi-package suites per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestCompanionRigStudio|TestCompanionDirector|TestDashboardAssetSource|TestScriptBundles' ./internal/wsdashboard)` (+ full `go test ./internal/wsdashboard` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
3. **Node & Frontend TS suites:**
   - Run all migrated Node `.test.js`/`.test.cjs` suites under `agents-plugin-tool/internal/wsdashboard/`:
     - `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-companion-props-variants.test.js frontend-companion-vrm-cadence.test.js frontend-companion-vrm-clip.test.js frontend-companion-vrm-spring.test.js frontend-companion-live-mixer.test.js frontend-companion-clip-v2-runtime.test.js frontend-companion-vrm-outline.test.js frontend-companion-rig-studio-pip.test.js frontend-companion-cues.test.js frontend-companion-director.test.js frontend-companion-messenger.test.js frontend-companion-motion.test.js frontend-companion-phone-grip.test.js frontend-companion-prop-ownership.test.js frontend-companion-props-models.test.js frontend-companion-rig-studio-replay.test.js frontend-companion-sources.test.js frontend-companion-studio.test.js frontend-companion-vrm-clip-anchors.test.js frontend-companion-vrm-lifecycle.test.js frontend-companion-vrm-speech.test.js frontend-companion-window-modes.test.js frontend-companion.test.js frontend-companion-default-conductor.test.js frontend-companion-host-authority.test.js testdata/companion-vrm-fk-parity.test.cjs testdata/companion-directional-gaze.test.cjs testdata/companion-alert-away.test.cjs testdata/companion-dogfood-fixes.test.cjs testdata/companion-head-anchor.test.cjs testdata/companion-motion-pose-feedback.test.cjs testdata/companion-phone-typing-ik.test.cjs testdata/companion-thinking-slerp.test.cjs testdata/companion-visibility-lifecycle.test.cjs testdata/companion-vrm-polish-1778.test.cjs testdata/companion-vrm-variants.test.cjs)`
   - Run `(cd agents-plugin-tool/frontend && node --test src/lib/companion-pose-ownership.test.ts src/lib/companion-clip-v2/ownership-runtime.test.ts src/lib/companion-clip-v2/palm-solver.test.ts src/lib/companion-clip-v2/studio-runtime.test.ts src/lib/companion-rig-studio-author/limb-fixture.test.ts)`.
