# Midwater visual and legacy pixel acceptance

Each reference PNG contains production on the left and the approved read-only
mockup on the right. Inline comparison contains inline on the left and pinned
on the right. Pane size is 500 x 320 CSS/backing pixels, DPR 1, time 6 s,
July 15 2026 local time, seed 20261206. Day is 13:00 / clear; night + rain
is 23:00 / thunderstorm.

The mockup has no authored night-rain preset. The fixture uses its unchanged
storm preset and substitutes hour 23 in its explicit civil Date constructor.
Production receives that identical weather and seed through applyWeatherState,
with its Date clock fixed to 23:00. Captured lighting, weather, cloud, wind and
sky-tint uniforms match; there is no unmatched environment input.

| Capture | Mean absolute RGB channel difference (0-255) | p99 | Max | Changed pixels |
| --- | ---: | ---: | ---: | ---: |
| [underwater](underwater.png) | 0.0000000000 | 0 | 0 | 0 |
| [meniscus](meniscus.png) | 0.0000000000 | 0 | 0 | 0 |
| [above](above.png) | 0.0000000000 | 0 | 0 | 0 |
| [emerge-0.4](emerge-0.4.png) | 0.0000000000 | 0 | 0 | 0 |
| [emerge-1.5](emerge-1.5.png) | 0.0000208333 | 0 | 4 | 2 |
| [emerge-3.5](emerge-3.5.png) | 0.0000020833 | 0 | 1 | 1 |
| [plunge-0.3](plunge-0.3.png) | 0.0000000000 | 0 | 0 | 0 |
| [night-rain](night-rain.png) | 0.0000000000 | 0 | 0 | 0 |
| [inline-pinned-meniscus](inline-pinned-meniscus.png) | 0.0000000000 | 0 | 0 | 0 |

The inline bay has aspect 1.5625 and an 80 px bottom clip. Comparison covers
rows [0, 240), all its visible rows: mean/p99/max are 0. Fish and waterline
remain fixed while clipping changes.

The final stored wet-lens captures retain two changed pixels at 1.5 s (max 4)
and one channel of one pixel at 3.5 s (max 1). Across independent runs, the
3.5 s residual varied from one to four pixels, mean at most 0.000161 and max
18, always p99 0. It is confined to wet-lens texture/raster edges. The CPU
fixed-step replay and field/trail GLSL match the mockup. A local transform
feedback diagnostic ruled out the proposed camera precision mismatch:
production bwCamera and the mock's uploaded uCam both resolve to
[0, 1, 0.0554167777299881, 0.5]; substituting those identical values did not
remove the residual. The evidence is consistent with a SwiftShader wet-lens
raster/filter rounding floor; its exact GPU subpass is not isolated. The
diagnostic override is not committed. No visible framing or weather
difference remains.

## Fixes

- Capture poses reset emerge/plunge seeds rather than inheriting live crossing
  history. The original plunge mismatch was mean 3.385 / p99 81.
- The capture clock also drives runtime weather blending and host precipitation.
  Holding only the engine clock left wind and rain on the live clock.
- Pack mesh projection excludes the legacy inline scroll offset, matching the
  already normalized uWin.z. Raw offset remains available in uScroll.w.
  Before this fix, fish shifted with inline scrolling (mean 8.896 / p99 88).
- Regression units cover capture seeds after live crossings, held sky blend,
  and normalized pack projection. Legacy mounting remains on its original path.

## Legacy T0

Historical baseline: 0ac3a1b9b. No scratch checkout or worktree was used.
shader-pack-legacy.py temporarily restored base versions of branch-changed
frontend sources, classic JS/CSS and pages.go, set aside additions, rebuilt
and captured. Its finally block ran git checkout HEAD on restored paths,
removed base-only shader-midwater.ts, verified restored addition bytes,
rebuilt, and confirmed an empty tracked diff. The capture harnesses were
untracked at this point. A final after capture ran again after all fixes.

The real Left mount modules render at fixed calendar time under reduced
motion; each receives 160 refresh frames for sky convergence. Comparison
covers all RGBA channels of the full backing canvas.

| Preset | 335 x 335 max channel diff | 500 x 320 | 360 x 720 |
| --- | ---: | ---: | ---: |
| ocean | 0 | 0 | 0 |
| cloud | 0 | 0 | 0 |
| meadow | 0 | 0 | 0 |
| city | 0 | 0 | 0 |
| forest | 0 | 0 | 0 |
| earth | 0 | 0 | 0 |
| colosseum | 0 | 0 | 0 |
| moraine | 0 | 0 | 0 |

Raw before captures remain outside Git in /private/tmp/shader-legacy/.
[legacy-metrics.json](legacy-metrics.json) retains all 24 comparisons.
Right gallery meadow/neutral with no installed pack is covered by passing
TestGalleryLaunchBrowser and TestCompanionWindowModesBrowser.

## Verification

From agents-plugin-tool/frontend/:

- npm run verify: both TypeScript projects pass; 1614 tests pass, 2 existing
  skips, 0 failures.
- node build.mjs --check: 32 bundles pass.
- node build.mjs ran before browser captures; generated bundles are not staged.

From agents-plugin-tool/:

- go test ./internal/wsdashboard/ -run 'SceneryPack|ShaderPack|Midwater' -count=1:
  pass (includes embedded pack validation).
- TestShaderPackVisual with WS_SHADER_VISUAL_DIR and WS_PLAYWRIGHT_MODULE:
  full eight reference poses plus inline overlap pass.
- TestShaderPackBrowser: pass, including live reload, exact GLSL error line,
  state retention, context recovery, quarantine/reload, Settings shadowing,
  gallery pack and zero console/page/GL errors.
- TestCompanionWindowModesBrowser and TestGalleryLaunchBrowser: pass.
- TestTestwaitRatchet: pass.

git diff --check passes. Every touched text/code file is LF-only and below
40960 bytes; the largest is companion-stage-window.test.ts at 40768 bytes.
PNG captures are exempt from the size cap. No pack asset was edited, so no
additional post-edit pack validation was needed. Compatibility remains T0 for
legacy renderers; the fixes affect pack captures and pack inline projection.

Reproduce from the repository root, setting absolute capture directories:

~~~sh
node agents-plugin-tool/frontend/build.mjs
WS_PLAYWRIGHT_MODULE=<playwright-module> WS_SHADER_VISUAL_DIR=<absolute-output-dir> \
  go -C agents-plugin-tool test ./internal/wsdashboard -run '^TestShaderPackVisual$' -v -count=1 -timeout 20m
WS_PLAYWRIGHT_MODULE=<playwright-module> WS_SHADER_VISUAL_DIR=<absolute-temp-dir> \
  python3 agents-plugin-tool/internal/wsdashboard/testdata/shader-pack-legacy.py
~~~

The historical driver requires an empty tracked diff and restores sources in
finally. It never stages generated bundles. During reference captures the
inactive page yields the GPU: otherwise simultaneous SwiftShader rendering
can legitimately trigger the production watchdog's 200 ms limit. Watchdog
behavior remains enabled. The reference server never writes mockup files.

## Non-touch audit

~~~sh
git diff --stat 0ac3a1b9b..HEAD -- \
  agents-plugin-tool/frontend/src/companion-scene/ \
  agents-plugin-tool/frontend/src/companion-scene-colosseum.ts \
  agents-plugin-tool/frontend/src/companion-scene-moraine.ts \
  agents-plugin-tool/frontend/src/companion-stage/window-geometry.ts \
  agents-plugin-tool/frontend/src/companion-stage/palette.ts \
  agents-plugin-tool/frontend/src/companion-stage/shader-sky.ts \
  agents-plugin-tool/frontend/src/companion-stage/shader-meadow.ts \
  agents-plugin-tool/frontend/src/companion-stage/shader-city.ts \
  agents-plugin-tool/frontend/src/companion-stage/shader-forest.ts \
  agents-plugin-tool/frontend/src/companion-stage/shader-earth.ts \
  ai-docs/assets/mockups/ .gitattributes
~~~

Output: empty (0 bytes). The current diff also leaves the ShaderPack spine
engine-types.ts, contract-types.ts and manifest-types.ts unchanged.
