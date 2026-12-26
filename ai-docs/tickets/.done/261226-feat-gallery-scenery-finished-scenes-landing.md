---
title: 완성된 갤러리 풍경 장면을 develop에 합치기
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: e28ffa023ca26acf
sage-review-design-reviewed: e28ffa023ca26acf
promoted: 2026-12-26
completed: 2026-12-26
---

# Land the finished gallery scenery scenes on develop

## Background

The Owner asked (2026-12-26 19:22 KST) to review and merge the finished gallery
scenes, as they stood just before the world-engine work, into `develop`, with the
manual weather pickers usable while live weather is OFF. The cut is `5b788f3c8d`.
Later art commits contain world-engine code and are not part of this landing.
A trial merge of the cut onto `develop` `e2266964df` applied without conflicts and
is on `impl/develop/epic-crane-knelt` as `b66784ef7a`; the work continues there.
The branch has since taken the sky-edge fix (`27615472a6`) and `develop`
`5cd583c3bf` (`f3a3d485cb`).

## Decisions

- Source is exactly `5b788f3c8d`. Rejected: `89b9feccc`, the last live mount, because it registers the world-engine `auto` ground.
- The old lake (gallery ground id `meadow`) is deleted in this landing, per Owner answer (26)=a: kept during live work, deleted at landing once the new scene is approved. Rejected: keeping it as a permanent picker entry.
- Weather, city and season pickers land as they are, per Owner answer (127)=a. They stay usable while live weather is OFF.
- New picker strings move from the script-local dictionary to every `wsi18n` language table, per Owner answer (12)=ok.
- (128) The default ground after the old lake is deleted is pasture, per Owner answer (128)=a (2026-12-26 19:54 KST). This supersedes 42db16093f ("DEFAULT_GROUND_ID stays meadow"): Owner answer (128)=a. In the picker it becomes the default by being first in the list once `meadow` is removed: no separate default constant there and no reorder. The registry's `DEFAULT_GROUND_ID` and the manager's `"meadow"` literals change to match. Rejected: alps (about 236k triangles, up to 64 MiB of shadow memory); gyeonghoeru (about 145k triangles).
- (129) An unknown or removed ground id resolves to the default ground in the renderer and in the manager's shader-pack lookup. The user's stored value is not rewritten. Each fallback leaves a diagnostic naming the requested and the resolved id (a console warning or an init-stats field), so a mistyped id does not pass for a normal mount. Valid ids come from the registry (`has`), not from a second hard-coded list. A registry that lacks the default too still fails as it does today. The fallback is the default ground, not `neutral`: `c20a89d019` registered `neutral` as a lightweight fallback, but a visible, selectable scene is expected here, and pasture is the lightest selectable one. Rejected: rewriting the stored preference.
- (130) Current `develop` is merged into the landing branch before the final review. The first such merge is `f3a3d485cb`; repeat it if `develop` has moved when the final review is due. Rejected: rebasing the scene history.
- (131) User or dev gallery shader packs with id `meadow` stop applying once the old lake is gone. No shipped pack uses that id, so there is no alias or migration. Rejected: keeping a `meadow` alias.
- (132) Pasture gets a staged async factory in this landing, and the two tests that mount the real lake (`scenery-host.test.ts`, `scenery-worker-selector.test.ts`) move to it. Its existing setup (geometry generation, then program compile and link) is split into bounded tasks through the same ground-registry staging seam the old lake uses. What pasture draws does not change, and its worker path changes only by sharing the factory. The target stays no init task over 50 ms on the main-thread fallback. Rejected: accepting pasture's one-task build, because it reverses 261205-feat-scenery-persistent-cache-and-json-loaf-slicing Decision 10 and 261216-bug-scenery-main-thread-webgl-init-and-tier-stall.

## Constraints

- Out of scope: a time-of-day picker ((127)=a, later work); world-engine code and its two tickets (`261225-epic-scenery-world-engine`, `261225-feat-scenery-world-engine-skeleton`), which stay on the art branch; the scenery remount blink and portal menu arrow keys, which Owner answer (33)=b places right after landing; staged factories for the other grounds, which are not the default and keep their current factories (follow-up to (132)).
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
- 261205-feat-scenery-persistent-cache-and-json-loaf-slicing (2026-12-05, Decisions): "split sky and ground (and per-program compile/link) into separate tasks with a target of no single Scenery init task over `50 ms` on the Chromium test runner" — bearing: constrains
- 261216-bug-scenery-main-thread-webgl-init-and-tier-stall (2026-12-16, Phases): "Require bounded steps and an actual task yield between batches, even if the original stall duration does not reproduce." — bearing: constrains
- 42db16093f (2026-12-24, commit): "DEFAULT_GROUND_ID stays meadow." — bearing: constrains
- c20a89d019 (2026-12-05, commit): "Register meadow as Scenario #1 and neutral as a lightweight fallback while keeping sky modules free of ground imports." — bearing: contradiction-candidate
- 261223-feat-companion-and-gallery-7scenery-overhaul (2026-12-24, commit): "Owner visual acceptance settled under Home Discuss WB (6901)=a and (6903)=ok (2026-12-24 03:37 KST) after live-source preview" — bearing: constrains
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
| risk.test | high | seven Go dashboard failures on the trial merge are still being compared with develop; the portal browser test stops before its picker steps |
| risk.security_or_contract | moderate | shell.js message allowlist grows; mixed old and new dashboard versions exchange ground ids |

## Phases

### Phase 1: Land the scenes with the old lake removed

Intended behavior:

- The gallery picker offers pasture, gyeonghoeru, alps, thaw, granada, namsan, alhambra and gwangalli, plus the weather, city and season pickers.
- The old lake is gone from the registry, picker, scenery manager and bundle. A stored or received ground id that no longer exists shows the default ground instead of turning scenery off.
- Pasture, as the default ground, builds in bounded tasks through a staged async factory registered in `ground-registry.ts`, and looks the same as before.
- The sky-edge streak fix from branch `impl/santa-shawl-said/sky-edge-streak` is merged in as the same commit the art branch takes.

Grounded facts (checked on `b66784ef7a`, rechecked after the `develop` merge on `f3a3d485cb`; paths under `agents-plugin-tool/`):

- Lake-only sources are `frontend/src/scenery/ground-meadow*.ts`: six modules (119,795 bytes) and `ground-meadow-terrain.test.ts`. Outside that set, only `ground-registry.ts` and `sky-shaders-bake.test.ts` (`LAKE_FS`) import them.
- The default ground is set in three places: `DEFAULT_GROUND_ID` in `ground-registry.ts`; the first entry of `SCENERY_GROUNDS` in `internal/wsdashboard/assets/gal-launch-helpers.js`; and four `"meadow"` literals in `internal/wsdashboard/assets/dashboard-scenery-manager.js`.
- The picker already reads an unknown stored id as its first entry without rewriting storage. Below the picker there is no fallback: `registry.create` throws `Unknown ground id`, the renderer reports `webgl2-init-failed`, and the manager's `fail()` turns scenery off. Worker and main-thread rendering both resolve the id in `scenery-renderer.ts`.
- The manager looks up gallery shader packs by `mountedGroundId`. No shipped gallery pack uses id `meadow`; the browser fixture `testdata/shader-pack/browser/gallery/shader-pack.json` does.
- Release `v0.56.2` and `develop` `5cd583c3bf` never send `groundId` from the gallery frame, so a received `meadow` comes only from builds of the art branch or this landing.
- Two script-local dictionaries hold the picker strings: `SCENERY_TEXT` in `gal-launch-helpers.js` and `TEXT` in `gal-launch-weather.js`. Without the lake that is 36 keys: 1 `pick`, 8 ground, 12 city, 9 weather, 6 season. None is in a `wsi18n` table yet.
- `TestEveryEnglishKeyIsUsed` rejects table keys with no double-quoted full-key literal in the scanned sources. The city, weather and season keys have none today, and the ground keys lose theirs when `SCENERY_TEXT` goes. `usedKeys` in `internal/wsi18n/keys_test.go` already registers some run-time keys explicitly.
- Tests that assert the lake or its default: `ground-registry.test.ts`, `ground-pasture.test.ts`, `sky-shaders-bake.test.ts`, `scenery-host.test.ts` and `scenery-worker-selector.test.ts` (both mount the real lake), `testdata/gallery-launch.test.cjs` (also asserts the script-local labels), and `testdata/scenery-portal.browser.cjs`. Other scenery and shader-pack tests use `meadow` as a fixture id; find them with a search for the quoted id. Some of these also depend on the default: `scenery-host.test.ts:82`, `scenery-host-tier.test.ts:42`, `scenery-renderer.test.ts:23` and `testing/pack-host-fixture.ts:33` register only a `meadow` fixture, so a mount without `groundId` reaches it through `DEFAULT_GROUND_ID` (`scenery-renderer.ts:450`). Rename those fixture ids or pass `groundId`.
- `meadow` is the only ground registered with a staged async factory (`ground-registry.ts:57`). The others, pasture included, go through the one-step wrapper in `createAsync` (`ground-registry.ts:37-41`): `buildScene` in `ground-pasture.ts` generates the geometry and compiles and links its programs in one task. A successful worker mount keeps that off the main thread; the main-thread fallback does not. `scenery-worker-selector.test.ts:160` requires one `linkProgram` per compile stage, so pasture as it stands would fail it. The staging seam (the third argument of `register`, `runInitAsync` in `init-tasks.ts`) stays when the lake modules go.
- The compile and link work to stage is in `createPastureDrawKit` (`ground-pasture-draw.ts`), which alhambra, alps, granada, gwangalli, namsan and thaw also call synchronously. Those grounds keep their factories, so add staging alongside the synchronous path.
- The manager gets the registry from the bundle's exported `defaultGroundRegistry`. The fake module in `testdata/scenery-manager-pack.test.cjs` returns only `mount`; extend it when the manager starts calling `has`.
- The sky-edge fix is commit `66ff224ae1`, a direct child of `5b788f3c8d` that the art branch took in `4437a80d20`. It changes `sky-tier.ts` and `sky-tier-fade.test.ts`. `sky-tier.ts` is in both tracked bundles, so the companion bundle changes too. It is already merged here as `27615472a6`; the bundle rebuild is still to do.
- `testdata/scenery-portal.browser.cjs` already changes city, weather and season and checks the message sent to the shell. Its fixture sets no weather config, so live weather is OFF there (`weatherEnabled` in `internal/wsdashboard/daemon.go` starts false). Those steps come after line 232, where the test currently stops (next item).
- `TestGalleryLaunchBrowser` (config snapshot HTTP 500) and `TestSceneryPortalBrowser` (portal hide timeout at `scenery-portal.browser.cjs:232`) fail with the same errors on plain `develop` `5cd583c3bf`, so this branch did not cause them.
- Seven Go dashboard tests also failed on the trial merge. They are unclassified: the comparison against plain `develop` is still running. If its result is not recorded here when the work starts, rerun the full dashboard package on plain `develop` and compare by test name.
- Known failure on `develop` itself: `testdata/session-swap-layout.test.cjs:603` (reported 2026-12-26 19:51 KST).
- The ten keys the sweep reported missing include the old lake's `js.pins.launch.scenery.ground.meadow`. That key goes away with the lake, so it is not added; the other nine go into every language table along with the 27 city, weather and season keys.

Verification:

- `node agents-plugin-tool/frontend/build.mjs --check` exits 0. It only compiles in memory and does not compare the tracked bundles, so staleness is checked separately: after a normal `node agents-plugin-tool/frontend/build.mjs`, `git diff` shows no change to either committed bundle.
- Scenery and companion-stage node tests, the full dashboard package and `wsi18n` Go tests, and the headless portal and gallery browser tests run without skips. Any failure left over is shown to fail the same way on plain `develop`.
- `TestEveryUsedKeyIsInTheEnglishTable` passes; the trial merge failed it on `js.pins.launch.scenery.pick` and nine `js.pins.launch.scenery.ground.*` keys (the old lake's included). It does not see the city, weather and season keys, which are built at run time.
- `TestEveryEnglishKeyIsUsed` and `TestOtherTablesHoldEveryEnglishKey` pass with the new keys in all 11 tables.
- A headless browser check with live weather OFF changes weather, city and season and sees each one applied. Run this and the stored-id check below as a separate picker check, so the known stop at `scenery-portal.browser.cjs:232` cannot hide them; a run that ends at that stop does not count. Fixing the stop itself is not part of this landing.
- A check with a stored `meadow` id shows the default ground, leaves the stored value as it was, and leaves the diagnostic with both ids. A manager test covers the same fallback in the shader-pack lookup.
- Pasture draws the same through the staged and the synchronous factory: compare the uploaded geometry and draw calls in a test, or captures of the same frame.
- `scenery-host.test.ts` and `scenery-worker-selector.test.ts` mount the real pasture ground through its staged factory and keep their current staging and cancellation assertions, including one `linkProgram` per compile stage. Only the lake-specific stage names in them (`meadow-terrain compile`, `meadow grass instances` and the like) change to pasture's.
- Measure pasture's longest init task on the main-thread fallback before (one-task build) and after staging, and record both numbers in the Result. The target is no init task over 50 ms; if a single indivisible driver call exceeds it, report that call separately, as 261216 did.
- Report both bundle sizes before and after. Committed at both `e2266964df` and `b66784ef7a`: `gallery-scenery.mjs` 1,134,879 bytes, `companion-stage-window.mjs` 578,737 bytes. The merge did not rebuild them: the committed gallery bundle registers only `meadow` and `neutral`.

### Result (7d26871c08) - 2026-12-26

What landed (review base `5cd583c3bf`; merge-base with `develop` after the last merge: `27e7fd4cb2`):

- The gallery offers pasture, gyeonghoeru, alps, thaw, granada, namsan, alhambra and gwangalli, with weather, city and season pickers that work while live weather is off. The old lake is gone from the registry, picker, manager and bundle. The companion stage's own `meadow` scene is unchanged.
- An unknown or removed ground id opens pasture. The stored value stays as it was, and a console warning and `initStats.groundFallback` name the requested and the resolved id. A registry that lacks the default still fails.
- Pasture builds through a staged async factory. The other grounds keep their factories.
- The 36 picker strings are in all 11 `wsi18n` tables.
- Decision (130) is met by the merge of `5cd583c3bf`. `080b6281c0` then merges `develop` `27e7fd4cb2` without conflicts, and the bundles needed no rebuild. Later `develop` commits share no changed file with this branch, so they are not merged here.

Review:

- Clearing review: four lenses at large tier over `27e7fd4cb2..7d26871c08`, dispatched by the lead. Clear: no Critical or Important, 17 Minor (listed below).
- First round: four lenses at large tier over `5cd583c3bf..c472fabfbf`. Test and fit were clean. Correctness and performance each found problems that `2bae602da3` repairs: a window resize dropped the weather choice, and other open sessions kept an old ground choice and rebuilt the scene on every switch.
- Second round: correctness and performance over `c472fabfbf..2bae602da3`, both clean.
- A lite review of the picker test change `080b6281c0..57cdf0a6a6` found that a scene which never settles would end the run without a useful message, and asked for a large review. `7d26871c08` repairs it.
- Product code is unchanged after `2bae602da3`, apart from what the `develop` merge brings. The two later code commits, `57cdf0a6a6` and `7d26871c08`, change only the picker browser test.

Measurements:

- Pasture's longest init task on the main-thread fallback, target 50 ms. Before is the one-task build of this branch's source before staging, because the merge base has no pasture. After is the committed bundle at `7d26871c08`. Six fresh headless Chromium runs each, alternating, same machine and settings:

  | Rendering | Before | After |
  |---|---|---|
  | M3 Max GPU (Metal) | 39.2-49.6 ms (`initialization finalize`) | 2.2-2.7 ms (`pasture instances`) |
  | Software (SwiftShader) | 22.7-25.8 ms (`initialization finalize`) | 8.5-9.5 ms (`pasture-terrain uniforms`) |

  Pasture's own tasks are under the target in both. On the GPU so is every init task (longest 3.4 ms). In software one step still exceeds it: the shared sky's `sky render targets`, 60-66 ms before and 61-71 ms after. It is a single step in unchanged sky code.
- Bundles: `gallery-scenery.mjs` 1,134,879 to 2,019,793 bytes; `companion-stage-window.mjs` 578,737 to 579,634 bytes. A normal build leaves no diff in either.
- Closed or hidden gallery: no recurring frames or timers. One storage listener runs only when another window stores a scenery choice. The worker, WebGL context and graphics memory stay allocated.
- After a scene opens, the sky keeps refining for 148 frames at 6 fps under reduced motion: 28 s on the GPU, 76-81 s in software. Thaw is ready about 4 s after it is picked, so it is slow to finish, not stuck. `sky-base.ts` and `sky-fade.ts` are unchanged since `5cd583c3bf`, so `develop` should refine equally long; that is read from the code, not measured.
- Correction to Decision (128): Alps uses about 164 MiB of shadow maps, not 64 MiB, and about 260 MiB of graphics memory in total. Thaw uses about 116 MiB. These figures are computed from texture and buffer sizes, not measured.

Verification:

- Before the merge of `27e7fd4cb2`: frontend typecheck and all 2,588 TypeScript tests pass. The full node suite passed 5,472 and failed 2: `session-swap-layout.test.cjs:603`, a known `develop` failure, and "swap boot" in `board-scroll-controller.test.cjs`, which failed once in the full suite and passed 4 of 4 alone. The second is not proven to predate this branch.
- Full dashboard package on Linux, on the tree before the `2bae602da3` repairs: 4,435 pass, 11 skipped, 2 failed (`TestBoardJSONGoldenParity`, `TestCSSClassesDoNotCollideAcrossModules`). The `develop` merge brings the repairs for both.
- On the merged tree `080b6281c0`: typecheck, 712 scenery and companion TypeScript tests, and 530 dashboard Go tests pass, including `TestGallerySceneryAsset` and the two repaired tests. `wsi18n`, `frontendcontract`, `wswhiteboard` and `go vet` pass. In the scenery and companion node tests 548 pass and 4 fail, all in `companion-thinking-slerp.test.cjs`; the same four fail on plain `develop` `5ad9352a01`. The full dashboard package was not repeated on this tree.
- `TestSceneryPickerBrowser` passes on `7d26871c08` in worker and main-thread rendering (425 s, under Go's 10 minute limit). With live weather off, the weather, season and city choices change the picture by 4.71 to 79.10 on a 0-255 scale. Fog is still there after a window resize, with a difference of 0.03 against a limit of 2. A stored `meadow` opens pasture, stays in storage and leaves one warning that names both ids.
- Negative control: with the resize repair taken out, the same test fails at 76.00 on the test file before `57cdf0a6a6`. The repeat on the final test file is pending; its figure goes into the merge request.
- `TestGalleryLaunchBrowser` still fails at the config snapshot (HTTP 500), as on `develop`. With the fixture repair `3106e0130b` laid over this branch it passes completely. `TestSceneryPortalBrowser` stops at `scenery-portal.browser.cjs:232`, as on `develop`.
- `TestInsightsWatermarkRestartEmptyModifiedAndNoop`, which failed twice on the trial merge, passed 4 of 4 here. The cause of the earlier failures is unknown.

Follow-ups, not done here. M numbers are the Minor findings of the clearing review.

- M6, first among these: `gal-launch.js:32`. If a scene cannot start on a device, scenery turns off and the picker hides while the failing id stays stored, so another scene is hard to choose. No such device or scene is known.
- M11: Thaw's winter water is the heaviest shader and has no timing on an integrated GPU.
- M3: browser tests mount only pasture and thaw, so a shader compile error in the other six scenes would pass.
- M9: scene time never wraps, so the water in gyeonghoeru and gwangalli can turn streaky after a calculated 3-10 h of drawing.
- Release the memory of heavy scenes while the gallery is closed.
- After every window resize the sky refines again although the weather has not changed: 146 extra frames, about 28 s at 6 fps under reduced motion. The picture ends up the same. A tried change that hands the weather back to the same launcher at once cut this to 1-4 frames; it was left out because it only saves background work.
- M1, M2: the picker test can miss the last scene state when a scene draws very slowly, and a very slow machine could fail a healthy scene.
- M4: the menu focus, outside press and reload checks sit after the stop at `scenery-portal.browser.cjs:232` and do not run.
- M5: untested are two quick scene clicks during a pending mount, the neutral scene's DPR exception, and passing `seasonPhase` to the ground.
- M7: after a resize while the launcher is hidden, reopening can briefly show default weather.
- M8: the menus' height limit follows the window, so a short panel in a tall window can cut one off.
- M10: `pow()` can get a slightly negative base in gyeonghoeru and the gwangalli fireworks; at most a rare dark pixel.
- M12: Alps redraws its cached valley at each new size while a window edge is dragged.
- M13: Alps refreshes its shadows often while idle, and several scenes probably keep some source geometry after upload.
- M14: the gallery bundle is 78% larger and carries all eight scenes. It loads only when scenery is on.
- M15: the Brazilian Portuguese picker label says "paisagem" beside labels that say "cenário".
- M16, M17: unused exports, draft views and one stale comment; helpers that are duplicated or named after one scene, so a link failure can name the wrong scene.
- Staged factories for the other grounds, and compiling the rain and snow programs before the first wet frame.
- The place picker of a second open launcher does not follow a change made in the first.
