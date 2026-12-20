---
title: "리그 스튜디오 셀렉터 프롭 마스크의 클립 소유권 존중 및 hide_props 커피 컵 포함"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 81ff6f961073a1fe
sage-review-completeness-reviewed: 81ff6f961073a1fe
completed: 2026-12-21
---

# Respect Clip-Owned Prop Visibility in Rig Studio Selector Mask and Include Coffee Cup in hide_props

## Background

Two Rig Studio prop-visibility bugs break pack-authoring inspection and capture:

1. `enforceSelectorPropMask` (`dashboard-companion-rig-studio-stage.js:351-358`, invoked from `updatePropVisibility` `:375` and right after clip sampling in `applyClipV2` `:554-558`) unconditionally overwrites `ws-colead-laptop.visible` and `ws-colead-phone.visible` from `activePropId` (`none|laptop|smartphone|both`) without checking `userData.wsClipOwned`. In contrast, clip-rig sets `wsClipOwned = true` and drives clip visibility (`owners > 0 -> true`, `owners == 0 -> false`, `dashboard-companion-vrm-clip-rig.js:359,369-374`), and the live phone rest-visibility path skips clip-owned phones (`dashboard-companion-vrm-props.js#L590-L592`). As a result, previewing a clip that owns/shows the phone with `selector=laptop` (or `none`) hides the clip-owned phone, and a selector can force-show a prop a clip explicitly hid.

2. `studio.capture(..., hide_props: true)` hides `stage.getCaptureInputs().props` (`quad-capture.ts:266-267`, `sequence-capture.ts:60,84`), which today returns only `props.getPropObjects()` (laptop + phone, `vrm-props.js:646-651`) plus `badge.getPropObjects()` (`vrm-badge.js:592`) at `rig-studio-stage.js:754-758`. The clip-rig-owned coffee cup (`ws-clip-coffee`, `vrm-clip-rig.js:79-95,83`) is excluded, so `hide_props: true` captures still render the coffee cup.

The related `261220-bug-clip-v2-phone-hide-eye-fade-and-outgoing-handoff-stage` change already landed at `d7de30239d4f` without touching `rig-studio-stage.js`; this ticket covers the remaining Rig Studio selector-mask and capture-input ownership gaps.

Source paths: abbreviated dashboard JavaScript filenames above resolve under `agents-plugin-tool/internal/wsdashboard/assets/` (including the `dashboard-companion-` prefix); `quad-capture.ts` and `sequence-capture.ts` resolve under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/`. The merge-to-first-parent diff for `d7de30239d4f` contains no change to `dashboard-companion-rig-studio-stage.js`. Existing capture state restoration is at `quad-capture.ts#L258-L269` and `#L216-L217`, with sequence re-hiding after evaluation at `sequence-capture.ts#L56-L60` and cleanup at `#L121-L124`.

## Decisions

- **Compatibility tier: T0 transparent (`release-compatibility.md:62`).** Studio-local in-memory visibility and capture presentation only; the `hide_props` boolean wire argument and all MCP/store schemas are unchanged.
- **Respect `userData.wsClipOwned` in `enforceSelectorPropMask` (technical):** When `ws-colead-laptop` or `ws-colead-phone` has `userData.wsClipOwned === true`, skip overwriting its `visible` flag in `enforceSelectorPropMask` (preserving both clip-shown `owners > 0` and clip-hidden `owners == 0` states across all selector modes `none|laptop|smartphone|both`, matching the live phone rest-visibility guard at `dashboard-companion-vrm-props.js#L590-L592`). Non-clip-owned props (`!userData.wsClipOwned`) continue to obey `activePropId` (`none|laptop|smartphone|both`). Keep the selector UI enum unchanged (`none|laptop|smartphone|both`; do not add a coffee selector mode).
- **Include renderable clip-rig props (`ws-clip-coffee`) in `stage.getCaptureInputs().props` (technical):** Expose a dedicated getter on clip-rig (e.g. `getPropObjects()` / `getRenderablePropObjects()`) returning only the real scene-mounted clip-rig prop(s) (`ws-clip-coffee` when created), **strictly excluding** the off-scene scrub/replay stand-in `replayCup` (`vrm-clip-rig.js:500-503,544-546`). Merge those into `stage.getCaptureInputs().props` (`rig-studio-stage.js:754-758`) so `quad-capture.ts:266-267` hides coffee under `hide_props: true` and restores its prior `visible` state cleanly in `finally` (keeping badge capture-hidden and selector-untouched).
- **(6336) Refresh capture prop inventory after evaluation (technical, auto-confirmed from design review):** Forward the real-cup getter through the private preview wrapper and reconcile the bounded renderable prop inventory after every sequence evaluator or quad/sequence trace sample. Enroll newly discovered objects in capture visibility restoration before hiding them; restore through the existing `finally` paths. Preserve lazy coffee creation and exclude `replayCup`. Rejected: a one-time inventory merge alone, because coffee first created during capture would escape both hiding and restoration (`sequence-capture.ts#L56-L60`, `#L84-L85`; `quad-capture.ts#L182-L189`, `#L266-L269`).
- **Synthetic fixtures only:** Keep all tests synthetic and pack-neutral.
- **Rejected alternatives:** Adding `coffee` to the Studio selector dropdown (unneeded UI churn; coffee is clip-owned only), or hiding `replayCup` / exposing internal replay stand-ins as renderable props.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Follow `ai-docs/manuals/shipped-surface-boundary.md` for downstream-shipped text and workflow surfaces.
- Follow `ai-docs/manuals/release-compatibility.md` for the T0 decision and preservation of existing wire/store contracts.
- Follow `ai-docs/manuals/performance.md` for bounded scene inventories and avoiding redundant hot-path work.
- Follow `ai-docs/manuals/testing.md` and the unified test wait criteria: new or modified tests use condition-based waits and the repository's unified wait helpers; do not introduce fixed sleeps or unbounded polling.
- Follow `ai-docs/manuals/dashboard-style.md` for any dashboard-facing authoring changes.
- Follow `ai-docs/manuals/frontend-authoring.md` for TypeScript/frontend runtime, lifecycle, and bounded-residency changes.
- Follow `ai-docs/manuals/live-ui-workflow.md` for dashboard/whiteboard source and asset verification.
- Follow `ai-docs/manuals/companion-pet-rigging.md` for VRM companion prop ownership, Clip V2, and Rig Studio authoring behavior.
- Keep the selector enum and `hide_props` argument unchanged; keep tests synthetic and pack-neutral.

## Prior Decisions

- 261220-bug-clip-v2-phone-hide-eye-fade-and-outgoing-handoff-stage (2026-12-20, commit): "Auto-confirmed (6286)-(6287); Compatibility Tier T0 transparent (closes dogfood #102/#103 without altering manifests or user packs)." — bearing: constrains
- d353435c75 (2026-12-20, commit): "boolean ownership (owners > 0) and mesh visibility stay independent of gaze attenuation; in-memory only (T0)." — bearing: constrains. The commit's production-#102-only/no-test-edits restriction was local to that earlier work, not a restriction on this ticket's regression coverage.
- 96fffbd771 (2026-12-06, commit): "Capturing at the prop write boundary covers lazy creation and replay while removing snapshots entirely from frames without prop tracks." — bearing: constrains
- 52a5f86184 (2026-12-06, commit): "T0 FE only: no Clip V2 schema, MCP, Go API, or persisted format changes." — bearing: supports
- 261205-feat-two-bone-ik-continuity-and-deterministic-hysteresis (2026-12-05, commit): "Invalidate on playback object, base-target object identity, avatar rest signature, and solver version." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names stage, clip-rig and preview assets plus quad-capture.ts, sequence-capture.ts and regression tests |
| scope.surface | cross-module | Clip-rig inventory must reach stage capture inputs through the preview wrapper; dashboard-companion-rig-studio-preview.js#L68-L94 and #L225-L228 currently encapsulate rig |
| scope.new_public_symbol | no | Dedicated getter is an internal browser module interface; no new MCP tool or external argument is planned |
| scope.new_type_contract | yes | Phase 1 requires a clip-rig getter forwarded through preview and refreshed capture inventory returning real scene-mounted props, excluding replayCup |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/quad-capture.test.ts and sequence-capture.test.ts; agents-plugin-tool/internal/wsdashboard/frontend-companion-prop-ownership.test.js and frontend-companion-clip-v2-runtime.test.js |
| complexity.reuse_points | confirmed | Existing props/badge getPropObjects inventories and quad-capture.ts saveCaptureState; sequence-capture.ts re-hides inventory after evaluation |
| complexity.side_effect_risk | moderate | Shared clip-rig serves Live and Studio; lazy coffee creation and replay must remain isolated from capture inventory |
| risk.correctness | moderate | Both shown and explicitly hidden clip-owned props must survive selector enforcement, with exact capture visibility restoration |
| risk.fit | moderate | Inventory crosses private preview rig ownership; getter must preserve lazy creation and exclude off-scene replayCup |
| risk.test | moderate | Selector ownership matrix, late coffee creation during evaluator/trace samples, and success/failure restoration require synthetic JS host and TypeScript capture coverage |
| risk.security_or_contract | low | Confirmed T0 scope changes only in-memory presentation and an internal getter; existing hide_props boolean and persisted schemas remain unchanged |

## Phases

### Phase 1: Preserve clip-owned prop visibility in Rig Studio selector mask, include coffee cup in capture hide_props, and add regression tests

- Update `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` so `enforceSelectorPropMask` skips `ws-colead-laptop` and `ws-colead-phone` when `userData.wsClipOwned === true`, while non-clip-owned props retain the existing `none|laptop|smartphone|both` selector behavior.
- Add a clip-rig getter in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-rig.js` for only real, scene-mounted renderable clip-rig props, including `ws-clip-coffee` after creation and never `replayCup`; forward it through `dashboard-companion-rig-studio-preview.js` and merge into `stage.getCaptureInputs().props` in `rig-studio-stage.js` without changing selector UI or badge behavior.
- In `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/quad-capture.ts` and `sequence-capture.ts`, replace the static-only prop snapshot assumption with inventory reconciliation after every evaluator or trace sample, including quad skeletal-trace sampling. Record each newly discovered object's visibility before capture hides it, then restore enrolled objects through existing `finally` cleanup. Keep the existing inventory callers supported and preserve lazy creation, helper hiding, and `hide_props: false` behavior.
- Add synthetic regression coverage for the selector x `wsClipOwned` matrix: `selector=laptop` with a clip-owned phone, `selector=none` with clip-owned phone and laptop, clip-hidden `owners===0` props not being force-shown, and non-clip-owned props continuing to obey the selector.
- Add synthetic capture regression coverage that `hide_props: true` hides `ws-clip-coffee`, restores its prior visibility after capture on success and injected failure, keeps badge capture-hidden, and never exposes or hides `replayCup` as a renderable capture prop. Cover coffee existing at capture start and coffee first created during sequence evaluation or quad/sequence trace sampling, both initially shown and hidden states, and `hide_props: false`. Exercise the existing quad/sequence capture paths and relevant Rig Studio/Clip V2 ownership fixtures.
- Verify with `npm run --prefix agents-plugin-tool/frontend verify`, the focused browser/node tests covering Rig Studio stage ownership, Clip V2 runtime, prop ownership, quad capture, and sequence capture, and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

### Result (e182c97a) - 2026-12-21

- `enforceSelectorPropMask` (rig-studio-stage.js) now skips props with `userData.wsClipOwned === true`, preserving clip-shown and clip-hidden (`owners == 0`) laptop/phone visibility across all selector modes; non-owned props keep `none|laptop|smartphone|both` behavior. Selector enum and `hide_props` wire contract unchanged (T0).
- Clip-rig exposes `getPropObjects()` returning only the real scene-mounted `ws-clip-coffee` (`cup && cup.parent`, mirroring the badge guard): never calls `cupModel()` (lazy creation preserved, including the `capturePropRest` non-replaying path) and never returns `replayCup`. Forwarded through rig-studio-preview (`rig?.getPropObjects?.()`) into `stage.getCaptureInputs()` as both the `props` snapshot and a fresh `getProps()` getter.
- Capture reconciliation: `saveCaptureState` returns `CaptureStateRestore` with `reconcileProps()` that re-reads `getProps() ?? props`, enrolls each newly discovered object at its discovered visibility before hiding (helpers always, props only under `hide_props`), and restores all enrolled objects through the existing `finally` paths. Sequence reconciles after every evaluator call and trace sample; quad reconciles after the trace sample before focus/render. The pre-enrollment evaluator fallback now re-hides helpers only (hiding props pre-enrollment would record capture-hidden instead of discovered visibility). Static `props` callers remain supported via fallback.
- Verification: `node agents-plugin-tool/frontend/build.mjs --install` exit 0 (95 bundles); `npm run --prefix agents-plugin-tool/frontend verify` exit 0 (incl. `TestFrontendSourceContract` / `TestJSTestwaitRatchet`, warnings none observed in tail); focused TS quad/sequence/skeletal-trace capture tests 48 pass; JS pip stage tests 5 pass (selector x wsClipOwned matrix + capture inventory), prop-ownership 1 pass, clip-rig inventory 1 pass; `generate-package-assets.py --check` exit 0; `git diff --check` exit 0.
- Independent review: lead-approved `full` four-lens review (correctness/fit/test/performance, pinned `0040dde5b825a5e5aa95e38858a145364597482e..e182c97aa5e32280e6e19f2afd308d09011a84ef`) clean, no Critical/Important, no escalation signals. One Minor test-coverage note (stage-level coffee contribution exercised via clip-rig/preview unit tests + injected capture inventories rather than a stage-integrated coffee fixture) recorded without a runtime defect.
- Pre-existing failure: `frontend-companion-clip-v2-runtime.test.js` "failed and pending sentinel loads" fails identically on base HEAD assets (backup/restore head check, same assertion at line 352); unrelated to this diff.
- Compatibility: T0 transparent; studio-local in-memory visibility/capture presentation only.
