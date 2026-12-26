---
title: 완성된 갤러리 풍경 장면을 develop에 합치기
---

# Land the finished gallery scenery scenes on develop

## Background

The Owner asked (2026-12-26 19:22 KST) to review and merge the finished gallery
scenes, as they stood just before the world-engine work, into `develop`, with the
manual weather pickers usable while live weather is OFF. The cut is `5b788f3c8d`.
Later art commits contain world-engine code and are not part of this landing.
A trial merge of the cut onto `develop` `e2266964df` applied without conflicts and
is on `impl/develop/epic-crane-knelt` as `b66784ef7a`; the work continues there.

## Open Decision Queue

Last ID: (130)

- (128) [open] [policy] Default ground after the old lake is deleted: a) pasture (recommended: lightest, about 60k triangles, no recorded extra graphics memory), b) alps (closest in mood to the old lake, about 236k triangles, up to 64 MiB of shadow memory), c) gyeonghoeru (keeps water in the default, about 145k triangles, one recorded over-budget spring run under load).
- (129) [open] [technical] An unknown ground id resolves to the default ground at the renderer and at the manager's shader-pack lookup, over rewriting the stored preference - covers both a stored `meadow` and a frame from an older daemon, and leaves user storage alone.
- (130) [open] [technical] Merge current `develop` into the landing branch before the final review, over rebasing the scene history - keeps the cut commit traceable and matches the trial merge.

## Decisions

- Source is exactly `5b788f3c8d`. Rejected: `89b9feccc`, the last live mount, because it registers the world-engine `auto` ground.
- The old lake (gallery ground id `meadow`) is deleted in this landing, per Owner answer (26)=a: kept during live work, deleted at landing once the new scene is approved. Rejected: keeping it as a permanent picker entry.
- Weather, city and season pickers land as they are, per Owner answer (127)=a. They stay usable while live weather is OFF.
- New picker strings move from the script-local dictionary to every `wsi18n` language table, per Owner answer (12)=ok.

## Constraints

- Out of scope: a time-of-day picker ((127)=a, later work); world-engine code and its two tickets (`261225-epic-scenery-world-engine`, `261225-feat-scenery-world-engine-skeleton`), which stay on the art branch; the scenery remount blink and portal menu arrow keys, which Owner answer (33)=b places right after landing.
- The companion stage has its own `meadow` preset (`companion-stage/shader-meadow.ts`, its settings and `companion_stage_scene.meadow` strings). It is a different scene and must keep working; never remove the string `meadow` wholesale.
- Keep modules the remaining grounds share with the old lake, including `gallery-atmosphere.ts` and `math-utils.ts`.
- `gallery-scenery.mjs` and `companion-stage-window.mjs` are tracked generated bundles. Rebuild them from the integrated tree and commit both; never hand-merge them.
- Compatibility tier at most T1 (cosmetic scenery).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Decisions

- d527bf5a54 (2026-12-24, commit): "Strings live in a temporary ko/en dict in gal-launch-helpers.js (js.pins.launch.scenery.pick/.ground.*); move them to wsi18n at landing." — bearing: supports
- ebe6f4c092 (2026-12-24, commit): "Strings use a temporary ko/en dict under js.pins.launch.scenery.city.* / .weather.*; move to wsi18n at landing (wsi18n edits were out of scope)." — bearing: supports
- 2e3b8aee55 (2026-12-25, commit): "labels stay in the temporary JS TEXT dict until wsi18n lands." — bearing: supports
- 42db16093f (2026-12-24, commit): "DEFAULT_GROUND_ID stays meadow." — bearing: constrains
- c20a89d019 (2026-12-05, commit): "Register meadow as Scenario #1 and neutral as a lightweight fallback while keeping sky modules free of ground imports." — bearing: contradiction-candidate
- 261223-feat-companion-and-gallery-7scenery-overhaul (2026-12-24, commit): "Owner visual acceptance settled under Home Discuss WB (6901)=a and (6903)=ok (2026-12-24 03:37 KST) after live-source preview" — bearing: constrains
- 261224-refactor-split-frontend-ts-wave2-batch3a (2026-12-24, commit): "companion-stage-window.mjs and gallery-scenery.mjs are the only two git-tracked generated/*.mjs files alongside PLACEHOLDER" — bearing: supports
- 261203-feat-companion-weather-season-backdrop (2026-12-03, Decisions): "Weather integration is **default OFF**, and **OFF means zero outbound network calls**" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/scenery, internal/wsdashboard/assets, internal/wsdashboard/testdata, internal/wsi18n/tables; the trial merge alone changes 69 files |
| scope.surface | cross-module | ground registry, scenery renderer, classic dashboard scripts, shell message validator, wsi18n tables |
| scope.new_public_symbol | yes | trial merge adds createPastureGround and seven other ground factories to the registry exported by frontend/src/gallery-scenery.ts |
| scope.new_type_contract | yes | optional groundId in the scenery presentation message and ground-menu and ground actions, assets/shell.js#L195-L202 |
| scope.test_surface | new-files | trial merge adds eight ground test files; the lake removal edits existing scenery and gallery tests |
| complexity.reuse_points | confirmed | GroundRegistry.has in ground-registry.ts, sceneryText and groundPreference in gal-launch-helpers.js, scenery-portal.browser.cjs |
| complexity.side_effect_risk | moderate | an unknown ground id reaches fail() and turns scenery off; sky-tier.ts is also bundled into the companion stage |
| risk.correctness | moderate | the default ground is set separately in the registry, the picker and four manager literals |
| risk.fit | moderate | picker strings must satisfy the wsi18n key sweep in both directions |
| risk.test | high | seven dashboard and two browser test failures on the trial merge are unclassified |
| risk.security_or_contract | moderate | shell.js message allowlist grows; mixed old and new dashboard versions exchange ground ids |

## Phases

### Phase 1: Land the scenes with the old lake removed

Intended behavior:

- The gallery picker offers pasture, gyeonghoeru, alps, thaw, granada, namsan, alhambra and gwangalli, plus the weather, city and season pickers.
- The old lake is gone from the registry, picker, scenery manager and bundle. A stored or received ground id that no longer exists shows the default ground instead of turning scenery off.
- The sky-edge streak fix from branch `impl/santa-shawl-said/sky-edge-streak` is merged in as the same commit the art branch takes.

Grounded facts (checked on `b66784ef7a`; paths under `agents-plugin-tool/`):

- Lake-only sources are `frontend/src/scenery/ground-meadow*.ts`: six modules (119,795 bytes) and `ground-meadow-terrain.test.ts`. Outside that set, only `ground-registry.ts` and `sky-shaders-bake.test.ts` (`LAKE_FS`) import them.
- The default ground is set in three places: `DEFAULT_GROUND_ID` in `ground-registry.ts`; the first entry of `SCENERY_GROUNDS` in `internal/wsdashboard/assets/gal-launch-helpers.js`; and four `"meadow"` literals in `internal/wsdashboard/assets/dashboard-scenery-manager.js`.
- The picker already reads an unknown stored id as its first entry without rewriting storage. Below the picker there is no fallback: `registry.create` throws `Unknown ground id`, the renderer reports `webgl2-init-failed`, and the manager's `fail()` turns scenery off. Worker and main-thread rendering both resolve the id in `scenery-renderer.ts`.
- The manager looks up gallery shader packs by `mountedGroundId`. No shipped gallery pack uses id `meadow`; the browser fixture `testdata/shader-pack/browser/gallery/shader-pack.json` does.
- Release `v0.56.2` and `develop` `e2266964df` never send `groundId` from the gallery frame, so a received `meadow` comes only from builds of the art branch or this landing.
- Two script-local dictionaries hold the picker strings: `SCENERY_TEXT` in `gal-launch-helpers.js` and `TEXT` in `gal-launch-weather.js`. Without the lake that is 36 keys: 1 `pick`, 8 ground, 12 city, 9 weather, 6 season. None is in a `wsi18n` table yet.
- `TestEveryEnglishKeyIsUsed` rejects table keys with no double-quoted full-key literal in the scanned sources. The city, weather and season keys have none today, and the ground keys lose theirs when `SCENERY_TEXT` goes. `usedKeys` in `internal/wsi18n/keys_test.go` already registers some run-time keys explicitly.
- Tests that assert the lake or its default: `ground-registry.test.ts`, `ground-pasture.test.ts`, `sky-shaders-bake.test.ts`, `scenery-host.test.ts` and `scenery-worker-selector.test.ts` (both mount the real lake), `testdata/gallery-launch.test.cjs` (also asserts the script-local labels), and `testdata/scenery-portal.browser.cjs`. Other scenery and shader-pack tests use `meadow` only as a fixture id; find them with a search for the quoted id.
- The sky-edge fix is commit `66ff224ae1`, a direct child of `5b788f3c8d` that the art branch took in `4437a80d20`. It changes `sky-tier.ts` and `sky-tier-fade.test.ts`. `sky-tier.ts` is in both tracked bundles, so the companion bundle changes too.
- `testdata/scenery-portal.browser.cjs` already changes city, weather and season and checks the message sent to the shell. Whether its fixture runs with live weather OFF was not confirmed.
- Besides the key sweep, seven dashboard tests and two browser tests failed on the trial merge. They are unclassified: a comparison against plain `develop` was still running when this was written.

Verification:

- `node agents-plugin-tool/frontend/build.mjs --check` exits 0. It only compiles in memory and does not compare the tracked bundles, so staleness is checked separately: after a normal `node agents-plugin-tool/frontend/build.mjs`, `git diff` shows no change to either committed bundle.
- Scenery and companion-stage node tests, the full dashboard package and `wsi18n` Go tests, and the headless portal and gallery browser tests run without skips. Any failure left over is shown to fail the same way on plain `develop`.
- `TestEveryUsedKeyIsInTheEnglishTable` passes; the trial merge failed it on `js.pins.launch.scenery.pick` and nine `js.pins.launch.scenery.ground.*` keys (the old lake's included). It does not see the city, weather and season keys, which are built at run time.
- `TestEveryEnglishKeyIsUsed` and `TestOtherTablesHoldEveryEnglishKey` pass with the new keys in all 11 tables.
- A headless browser check with live weather OFF changes weather, city and season and sees each one applied.
- A check with a stored `meadow` id shows the default ground.
- Report both bundle sizes before and after. Committed at both `e2266964df` and `b66784ef7a`: `gallery-scenery.mjs` 1,134,879 bytes, `companion-stage-window.mjs` 578,737 bytes. The merge did not rebuild them: the committed gallery bundle registers only `meadow` and `neutral`.
