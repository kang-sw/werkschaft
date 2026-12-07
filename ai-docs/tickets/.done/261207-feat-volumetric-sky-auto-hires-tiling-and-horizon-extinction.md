---
title: "새 탭 볼류메트릭 하늘 뷰포트 연동 고해상도·세분화 타일링 및 지평선 대기 소광"
related:
  261205-feat-shared-sky-weather-shader-module-and-left-backdrop: prior sky engine, profiles and shared SKY_BASE_GLSL contract this ticket extends
  261205-feat-scenery-persistent-cache-and-json-loaf-slicing: prior LoAF budget and cold-frame preview behavior this ticket must keep
  261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3: ShaderPack v1 sampler-unit ABI (WS_SKY_UNITS) this ticket grows
  261204-feat-pinned-gallery-new-page-3d-terrace-window: new-page scenery host whose backing-store caps this ticket makes viewport-adaptive
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c455df61eee5064e
sage-review-completeness-reviewed: c455df61eee5064e
completed: 2026-12-07
---

# New-tab volumetric sky: viewport-adaptive high-res tier, finer tiling, and horizon extinction

## Background

The new-tab scenery sky bakes each cloud layer and the cloud-shadow map into
RGBA8 render targets and shows them through `sampleBakedSkyRGBA`
(`agents-plugin-tool/frontend/src/scenery/sky-shaders-contract.ts:211-243`).
On QHD and 4K displays the result looks soft and stair-stepped, morph
transitions visibly "tick" in coarse tiles, and cloud layers stay crisp right
down to the horizon instead of dissolving into haze. The owner (2026-12-07)
settled the direction in whiteboard items (2765) and (2766); this Track A
ticket carries it to `/lead-run`.

Current behavior the change builds on (all paths under
`agents-plugin-tool/frontend/src/`):

- **Profiles.** `scenery/sky-profile.ts` defines `FULL_SKY_PROFILE`
  (cirrus 1024×256, hero 2048×512, near 1024×256, shadow 256; `burstTiles: 2`,
  `maxFadesPerFrame: 5`, `maxDpr: 1.25`, `maxBackingPixels: 2_100_000`) and
  `RAIL_COMPACT_SKY_PROFILE` (layers ×0.5, `burstTiles: 1`, `maxDpr: 1.25`,
  `maxBackingPixels: 450_000`). `cloneLayer(layer, scale)` scales `w`/`h` and
  divides `texelRad` by `scale`, so `scale = 2` yields hero 4096×1024
  (`texelRad` 0.00085) and near 2048×512 (0.00165). `TARGETS_PER_UNIT = 4`
  (A, B, S, D) drives `estimateSkyVramBytes`; the full profile totals
  ~26.1 MiB. `SkyQualityProfileId` (`'full' | 'rail-compact'`) is also the
  ws-sky manifest profile enum in `shader-pack/engine-types.ts:55` and
  `EnvironmentState.profileId`.
- **Engine.** `scenery/sky-base.ts` (38,370 bytes) resolves the profile once
  in `createSkyBase` and `buildSkyResources` allocates `A`, `B`, `S`, `D`
  per unit. Bakes are scissored `TILE_W × TILE_H` = 128×64 tiles
  (`scenery/sky-presets.ts:360-374`); a burst bakes `profile.burstTiles`
  tiles per frame in `BURST_ORDER`, ambient morph walks `ROUND_ROBIN` and in
  slow mode bakes one tile every third frame (`runBakes`, `sky-base.ts`
  ~705-728). `updateFades` blits `MIX_FRAGMENT` into `D` each fading frame
  and `sky-draw.ts:14` shows `A` at fade 0, `D` while fading, `B` at fade 1.
  `MORPH_FADE` is `{slow 2.4, normal 1.2, off 1.2}` s, `BURST_FADE` 0.3 s.
- **Stage timing.** `startStage` predicts
  `lead = frames * frameDt + fade * 0.5` with
  `frames = burst ? ceil(tiles / burstTiles) : tiles * (slow ? 3 : 1)`
  (`sky-base.ts:620-626`); `frameDelta` clamps its EMA to `[1/144, 1/8]` s
  (`sky-base.ts:513-521`), so at the 6 fps idle cadence the prediction is
  short by ~25%.
- **Cold frame.** `previewUnit` renders `PREVIEW_QUALITY` `[28,3,0]` at full
  target size into `unit.B`, and `previewAll` runs it synchronously for every
  layer on the cold frame (`sky-base.ts:656-686`).
- **Weather.** `applyWeatherState` sets `palette = null; presetChanged = true;
  compositionDirty = true;` on every call (`sky-base.ts:296`), so a minor
  coverage or sun update re-previews the whole sky instead of morphing.
- **Host.** `scenery/scenery-host.ts:240-241` hardcodes
  `dpr = min(devicePixelRatio, 1.25)` and the 2,100,000 px backing cap
  instead of reading `sky.getProfile()`. Under `prefers-reduced-motion` the
  tick loop stops (`:279`, `:299`) and wake renders once with `render(0)`
  (`:307`), leaving the sky on the low-quality preview forever.
- **Sampling.** `cloudLayerFetch` (`sky-shaders-contract.ts:161-166`) is one
  bilinear tap. HERO and PUFF latch the shading normal and rim on the first
  sample with `dens > 0.18` (`scenery/sky-shaders-bake.ts:365`, `:483`).
  HERO attenuates by `exp(-hazeOD(t, dir.y))` (`:374`) while PUFF uses
  `exp(-t / 18000.0)` (`:491`). `sampleBakedSkyRGBA` applies a low-haze
  floor of `clamp((uHaze - 0.85) * 0.35 + uAtmosphereExt.x * 0.92, 0, 0.96)`
  scaled by `exp(-max(d.y, 0) * mix(16, 3.2, fogBoost))` (~5% at default
  haze) and no elevation-based extinction of cloud layers.
- **Sampler ABI.** `bindSamplers` (`scenery/sky-draw.ts:17-37`) binds five
  units (`uCloudLayer0..3`, `uCloudShadowMap`) from `firstTextureUnit`.
  Native consumers bind at unit 0 (`scenery/ground-meadow.ts:98-160`,
  `scenery/ground-neutral.ts:213`, `companion-stage/sky-adapter.ts:67`).
  ShaderPack reserves `WS_SKY_UNITS = {first 0, atlas 0, shadow 4,
  blueNoise 5, noise3D 6, count 7}` (`shader-pack/sky-samplers.ts`) and
  assigns pack inputs `unit = WS_SKY_UNITS.count + index`
  (`shader-pack/engine-passes.ts:70`) without checking the unit limit.
- **Companion stage.** `companion-stage/shader-meadow.ts:91-93` mixes the
  sky toward `stageHaze(rd) + uGlow * 0.06` with
  `exp(-max(rd.y, 0) * 40) * hw` below its own horizon band; other stage
  scenes sample the same baked sky through `TERRESTRIAL_SKY_HEADER`.

## Decisions

- **(2765)=c, owner 2026-12-07 — five-part sky quality plan.**
  1. *Viewport-adaptive auto tier, `FULL_SKY_PROFILE` only.* RAIL_COMPACT and
     the companion stage stay decoupled at ≤ 12 MiB. FHD-or-smaller viewports
     keep the 1× baseline (hero 2048×512, near 1024×256, cirrus 1024×256,
     shadow 256; canvas cap 2.1 M px). QHD/4K promote to 2× (hero 4096×1024
     `texelRad` 0.00085, near 2048×512 0.00165, shadow 256; cap 4,000,000 px,
     `maxDpr` 1.5), clamped against `MAX_TEXTURE_SIZE`, with hysteresis so a
     resize near the boundary does not thrash FBO reallocation.
     `scenery-host.ts` reads `sky.getProfile().maxDpr` / `maxBackingPixels`
     instead of its hardcoded numbers. A three-target (A/B/S) direct
     crossfade inside `cloudLayerFetch` replaces the `D` target and the
     `MIX_FRAGMENT` blits (≈ 19.9 MiB at 1×, ≈ 65–74 MiB at 2×).
  2. *64×64 tiles.* Burst 4 tiles/frame (16,384 px; a 2× burst finishes in
     ~10–13 s at 30 fps); ambient morph 1–2 tiles/frame, time-aware across
     the 30↔6 fps cadences, ~25–50 s cycles; `MORPH_FADE` lengthened to
     4.0–5.0 s; fix the `startStage` `lead` prediction; fix
     `prefers-reduced-motion` so the sky does not stay on `PREVIEW_QUALITY`.
  3. *Low-res warm-up.* Bake the cold preview at low resolution (0.5× or
     ≤ 1.64 M px) and `blitFramebuffer` it with `LINEAR` into `unit.B`. In
     `applyWeatherState`, minor updates that keep seed and archetype
     burst-bake into `S` instead of setting `compositionDirty`.
  4. *Anti-stairstep.* Bicubic (Catmull-Rom) filtering in `cloudLayerFetch`;
     replace the binary `dens > 0.18` normal/rim latch in HERO and PUFF with
     a smooth one; PUFF stays unjittered.
  5. *Horizon extinction.* In `sampleBakedSkyRGBA` apply
     `horizonVis = smoothstep(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), el)`
     to the cloud layers; strengthen the low-haze floor; align HERO distance
     attenuation with PUFF; harmonize the companion-stage meadow horizon fog
     (`shader-meadow.ts:92-93`) with `stageHaze(rd)` / `uGroundFog.rgb`.
     `.gal-plus` ridges at `el ≥ 0.12` stay unchanged.
- **(2766)=a, owner 2026-12-07 — delivery.** Proceed directly to this Track A
  `ready/` ticket with Sage review, for `/lead-run` handoff.
- **(2783)=a, owner 2026-12-07 — sampler ABI growth.** The direct crossfade
  exposes each crossfading unit's previous (`A`) and current (`B`) texture
  to every consumer shader: `bindSamplers` adds `uCloudPrev0`,
  `uCloudPrev1`, `uCloudPrev3` (bank stays disabled) and `uCloudShadowPrev`
  plus per-unit fade weights, growing the native sky sampler set from 5 to 9.
  Native consumers bind the previous set after the existing five (units
  5–8). ShaderPack keeps units 0–6 unchanged and appends the previous set
  at 7–10, so `WS_SKY_UNITS.count` becomes 11 and pack inputs start at 11,
  leaving 5 input slots under WebGL2's 16-unit minimum (the official
  midwater pack's widest pass, `lens.frag.glsl`, uses 3). Appending keeps
  the existing indices stable, as 3f2464c08 requires. A load-time guard
  quarantines any pack pass whose inputs exceed
  `MAX_TEXTURE_IMAGE_UNITS − reserved`.
  Rejected: keeping `D` and the MIX blits (≈ +6 MiB at 1×, +21 MiB at 2×,
  reverses part of (2765) part 1); a `sampler2DArray` (breaks
  `#define uWsSkyAtlas uCloudLayer0` as a `sampler2D` in pack sources).
- **(2784) technical — bicubic filter.** A 5-tap corner-dropped Catmull-Rom
  (bilinear taps at the centre cross, weights renormalized, result clamped
  to `[0, 1]` premultiplied) implements (2765) part 4. An exact Catmull-Rom
  needs 9 bilinear taps; 5 taps keep its sharpness at ~5/9 of the cost,
  doubled only while a unit crossfades.
  Rejected: a literal 4-tap bicubic, which is the blurring B-spline and
  would soften rather than sharpen.
- **(2785) technical — cirrus in the 2× tier.** Cirrus stays 1024×256
  (`texelRad` 0.004) in both tiers: it is the softest layer and its bake LOD
  follows `texelRad`. 2× total ≈ 64.9 MiB.
  Rejected: 2048×512 cirrus (+9 MiB to ≈ 73.9 MiB, +192 burst tiles).
- **(2786) technical — tier switching.** The host measures the uncapped
  backing size `P = cssW × cssH × devicePixelRatio²`; it promotes at
  `P ≥ 2,900,000` and demotes at `P ≤ 2,400,000` once the candidate tier has
  held for 1,500 ms, and promotes only when `MAX_TEXTURE_SIZE ≥ 4096` and
  `MAX_VIEWPORT_DIMS ≥ 4096`. The band sits between physical FHD (2.07 M)
  and QHD (3.69 M). The host's first valid size measurement selects the
  initial tier with no hold and passes it to `createSkyBase` /
  `createSkyBaseAsync` before any target is allocated, so a QHD/4K cold
  start allocates 2× targets once and warms up once; the hysteresis band and
  the 1,500 ms hold apply only to later changes. The hold re-check runs on
  the host's own timeout, not inside `tick()`, so a band crossing commits
  even while the loop is stopped (idle, hidden, reduced motion). On a
  change, `sky.setTier(tier)` reallocates unit targets and re-runs the
  warm-up.
  Rejected: a profile re-resolve or `createSkyBase` rebuild, which repeats
  WebGL initialization (~430 ms of long-animation-frame time measured in
  261205-feat-scenery-persistent-cache-and-json-loaf-slicing).
- **(2787) technical — time-driven cadence.** Bursts stay frame-counted at
  `profile.burstTiles` tiles per frame, so they progress under (2791)'s
  zero-`dt` ticks. Only the ambient morph is time-driven: tiles accrue as
  `debt += rate × dt`, capped at `profile.burstTiles` per frame. Full
  profile: burst 4 tiles/frame, ambient slow 24 and normal 48 tiles/s. Rail:
  burst 2 (keeps its 8,192 px/frame), 12 / 24 tiles/s. `MORPH_FADE` slow
  5.0 s, normal 4.0 s, off 4.0 s (inside the confirmed 4.0–5.0 s).
  `lead = max(tiles / min(rate, burstTiles / frameDt), remainingFade) +
  fade / 2`, where `remainingFade` is what is left of the unit's in-progress
  crossfade (a stage cannot promote before it ends, per (2788); this matters
  for single-layer skies such as `ABOVE_CLOUD_SEA_ENABLED_LAYERS`, whose
  16–64-tile cycles finish well inside a 4–5 s fade), with the
  `frameDelta` clamp widened to cover 6 fps. Expected: 2× burst 1,360 tiles
  ≈ 11.3 s at 30 fps; full ambient sweep at 2× ≈ 57 s slow / 28 s normal;
  1× burst 400 tiles ≈ 3.3 s.
  Rejected: the frame-counted "one tile every third frame", which ties
  cycle length to frame rate.
- **(2788) technical — promotion during a crossfade.** A stage that
  completes while its unit is still crossfading waits in `S` until the fade
  reaches 1; a burst shortens the in-progress fade to `BURST_FADE`.
  Rejected: a third display target, which is what dropping `D` removes.
- **(2789) technical — warm-up.** At the 2× tier the warm-up renders
  `PREVIEW_QUALITY` at the 1× baseline dimensions (≤ 1.64 M px across
  layers) into the lower-left corner of the unit's `S` target (viewport and
  `uRes` override in `sky-bake-setup.ts`, plus the 1× `texelRad` so
  `setCommon` bakes at the matching LOD), then `blitFramebuffer`s it with
  `LINEAR` into `B`; at the 1× tier it renders straight into `B` as today.
  Rejected: a separate low-res target, which adds VRAM for a one-frame use.
- **(2790) technical — weather invalidation.** `applyWeatherState` sets
  `compositionDirty` and `presetChanged` (either of which triggers
  `previewAll`) only when the seed or the resolved archetype changes;
  preset, coverage, base height, weather and sun changes go through the
  existing `scheduleChanges` / `differs` burst into `S`. `differs()` also
  compares `params.weather`, because `archetypeTraits(rArch, coverage,
  weather)` raises coalesce and deck boost for overcast, rain, thunderstorm
  and snow (`sky-presets.ts:145-149`); without it a weather change inside
  the 0.02 coverage tolerance would never rebake.
  Rejected: re-previewing on every update, which is what pops the sky today.
- **(2791) technical — reduced motion.** Under `prefers-reduced-motion` the
  host keeps ticking at the idle cadence while `sky.isTransitioning()` is
  true, with zero simulation `dt`; the sky snaps each promotion (fade = 1
  immediately) through a new reduced-motion setter; the host stops once
  nothing is transitioning.
  Rejected: the single `render(0)`, which leaves the preview on screen.
- **(2792) technical — smooth normals.** HERO and PUFF blend up to two normal
  evaluations (first sample with `dens > 0.04`, first with `dens > 0.30`),
  weighted by accumulated opacity, and derive rim from the blended normal.
  PUFF gains no identifier matching the `sky-shaders-bake.test.ts:12` regex
  and keeps 53af21336's radial windowing outside the SDF radius.
  Rejected: the single latch at `dens > 0.18`, which steps visibly at cloud
  edges.
- **(2793) technical — HERO attenuation.** HERO attenuates by
  `exp(-max(hazeOD(t, dir.y), t / 18000.0))`, so distant hero clouds fade at
  least as fast as PUFF while keeping height-aware haze.
  Rejected: PUFF's pure distance term, which drops HERO's height-aware haze.
- **(2794) announced — ridge boundary vs `horizonVis`.** Ridges are terrain
  geometry drawn by the ground passes, not through `sampleBakedSkyRGBA`
  (mountains do not call it), so `horizonVis` cannot change their geometry
  or shading. It scales cloud-layer contributions only; clouds just above an
  `el ≥ 0.12` ridge line keep at least ~98% (`horizonVis(0.12) ≈ 0.982` at
  the 0.13 upper bound). The confirmed formula stands as written.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- **Compatibility T0.** The change is client-side WebGL2 TypeScript under
  `frontend/src/scenery/`, `frontend/src/companion-stage/` and
  `frontend/src/shader-pack/`, compiled into the git-ignored
  `internal/wsdashboard/assets/generated/` bundle
  (`ai-docs/manuals/frontend-typescript.md`). No MCP tool, store shape,
  tracker event or manifest field changes: the high-res tier is an internal
  attribute of the `'full'` profile, so `SkyQualityProfileId`, the ws-sky
  manifest `profile` enum and `EnvironmentState.profileId` keep their values.
- **Decoupled profiles.** `RAIL_COMPACT_SKY_PROFILE` never promotes and stays
  ≤ 12 MiB; the companion stage keeps its rail-compact sky. Shared engine
  changes (three targets, 64×64 tiles, time-driven cadence, warm-up, weather,
  bicubic, horizon) apply to both profiles.
- **Merge size guard.** `sky-base.ts` is 38,370 bytes, close to the
  40,960-byte merge soft guard (`ai-docs/manuals/release-compatibility.md`).
  Move tier/target allocation and the stage/fade scheduler into new modules
  (for example `scenery/sky-tier.ts`, `scenery/sky-fade.ts`) rather than
  growing it; no touched file may cross the guard.
- **LoAF budget.** A tier switch reallocates targets only; it never
  recompiles bake programs or rebuilds noise. No cold-frame or switch frame
  may add a long animation frame beyond the current cold preview.
- **Regex contracts to preserve:** `sky-shaders-bake.test.ts:12`
  (`PUFF_FRAGMENT` must not match `/uRings|jitter|lastS|rFade|uSunScale/`),
  `sky-base.test.ts:250-251` and `:357`, `companion-stage/renderer.ts:128`
  (`fragment.includes("vec4 sampleBakedSkyRGBA")`), and
  `companion-stage-window.test.ts:506-528`.
- **Assertions that change with the design:** `sky-profile.test.ts`
  (full dims, "four RGBA8 targets", `26 < full.totalMiB < 27`,
  `rail.totalMiB <= 12`, `rail.burstTiles === 1`), `sky-base.test.ts:126`,
  `:127-128` (`createFramebuffer` / `createTexture` counts), `:135` (target
  count and preview pixels), `:142` and `:296-297` (draws using `uMix`),
  `:319` and `:329` (compact preview and the "one compact burst tile
  <= 128*64" bound), `scenery-host.test.ts:749`
  (`<= 2_100_000`) and the reduced-motion host tests (`:115`, `:213`, `:320`,
  `:427`). Update them to the new contract; do not delete coverage.
- **Verification hosts.** `npm run verify`, builds and browser runs go to
  w5090 through `D:/sys_lock.sh remote w5090 parallel-run …` per the worker
  notes; local runs are limited to tiny focused node tests.

## Prior Decisions

- 3f2464c08 (2026-12-05, commit): "Keep all five sampler indices stable with null disabled units and transparent/white fallback bindings rather than compacting indices or allocating unused targets." — bearing: constrains
- e12993eee (2026-12-05, commit): "Split GL resource management, bake setup, draw passes, presets, composition, and engine types to keep every new module below 35,000 bytes and preserve the 40,960-byte ceiling." — bearing: supports
- 53af21336 (2026-12-06, commit): "Visual comparison showed density attenuation alone retained the upper geometric stair seam" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/scenery/, companion-stage/, shader-pack/; proposed sky-tier.ts and sky-fade.ts |
| scope.surface | cross-module | Shared SKY_BASE_GLSL and bindSamplers feed scenery, companion stage and ShaderPack |
| scope.new_public_symbol | yes | Proposed sky.setTier and reduced-motion setter extend the cross-module engine API |
| scope.new_type_contract | yes | Resolved profile tier and ShaderPack sky binding signatures change in Phase 1 |
| scope.test_surface | existing | scenery/sky-profile.test.ts, sky-base.test.ts, scenery-host.test.ts, sky-shaders-bake.test.ts; companion-stage-window.test.ts |
| complexity.reuse_points | confirmed | Read sky-profile.ts, sky-base.ts#L620-L767, sky-gl.ts, sky-bake-setup.ts and shader-pack/sky-samplers.ts |
| complexity.side_effect_risk | high | Target reallocation, fade promotion and texture bindings affect shared GPU state and lifecycle |
| risk.correctness | high | Cadence, weather invalidation and three-target promotion must remain coherent across hosts |
| risk.fit | moderate | All choices are settled ((2783)–(2794)); the sampler ABI growth narrows pack input headroom from 9 to 5 |
| risk.test | high | Fixtures cannot establish visual filtering quality, hardware limits or LoAF cost |
| risk.security_or_contract | moderate | Sampler reservation growth reduces pack input slots and needs an overflow policy |

## Phases

### Phase 1: Three-target engine, viewport tier, 64×64 tiling and cadence

Goal: the engine, ABI and host side of (2765) parts 1–3 plus the
reduced-motion and `lead` fixes of part 2. Visible output at 1× must match
today's look apart from smoother transitions.

- **Targets and crossfade.** Drop `D`: `TARGETS_PER_UNIT = 3`, remove the
  `MIX_FRAGMENT` blit path in `updateFades`, and expose each unit's previous
  and current textures plus a per-unit fade weight. `cloudLayerFetch` and
  `sampleCloudShadow` mix previous and current by that weight (single-tap in
  this phase). Promotion rules per (2788). Update `bindSamplers`, the
  ShaderPack binder (`sky-samplers.ts`, `WS_SKY_UNITS`, `engine-passes.ts`
  input base, `frame-data.ts` / `pack-host.ts` / `sky-host-*.ts` binding
  signatures) and every native consumer per (2783), including the
  pack-input overflow guard. Update the comments in `sky-samplers.ts` and
  `contract-types.ts` (~153): raw `uWsSkyAtlas` / `uCloudLayer0` is now the
  current target, not a blended one, and the crossfaded path goes through
  `sampleWsSky` / `cloudLayerFetch` (no shipped pack samples the raw atlas).
- **Tier.** Add a tier attribute to the resolved `'full'` profile
  (1× baseline / 2× per (2765) part 1 and (2785)), `sky.setTier` per
  (2786), and VRAM accounting through `estimateSkyVramBytes`. The host reads
  `maxDpr` / `maxBackingPixels` from `sky.getProfile()` and owns the
  initial-tier selection, the hysteresis decision and its hold timeout, as
  (2786) specifies. Rail-compact ignores tier requests.
- **Tiles and cadence.** `TILE_W = TILE_H = 64`; frame-counted burst and
  time-driven ambient cadence, `MORPH_FADE` and the `lead` formula per (2787).
- **Warm-up and weather.** Low-res warm-up per (2789); weather routing per
  (2790).
- **Reduced motion** per (2791).
- **Module split** per the merge-size constraint.

Verification:

- Update the unit tests named in Constraints to the new contract and add
  tests for: a 2560×1440 cold start allocating 2× targets once with a
  single warm-up, tier promotion/demotion with hysteresis and the 1,500 ms
  hold, the hold committing while the tick loop is stopped, the `MAX_TEXTURE_SIZE` / `MAX_VIEWPORT_DIMS` gate, rail-compact
  ignoring the tier, three targets per unit with VRAM ≈ 19.9 MiB (1×) and
  within 64–75 MiB (2×), burst cadence (4 tiles/frame full, 2 rail,
  including under zero `dt`), time-based ambient debt at 30 and 6 fps,
  `lead` within 10% of the simulated completion time at both cadences and
  for a cirrus-only sky whose stage waits on an in-progress fade, warm-up
  viewport/`uRes`/`texelRad` override and blit at 2×, minor weather updates
  setting neither `compositionDirty` nor `presetChanged`, a weather-only
  change within the coverage tolerance scheduling a rebake, reduced motion
  reaching full quality and its loop stopping once the sky settles, and
  pack input
  units starting at 11, the previous-set samplers at 7–10 in packs and 5–8
  natively, and the guard quarantining a pass with more inputs than
  `MAX_TEXTURE_IMAGE_UNITS − 11` while other passes keep running.
- `npm run verify` on w5090 passes.
- Browser run on w5090 (Playwright per the worker notes) at 1920×1080 DPR 1
  and 2560×1440 DPR 1: 1× vs 2× tier reported by the sky, no FBO
  reallocation while resizing between 2,400,000 and 2,900,000 px, and a
  long-animation-frame trace showing no switch frame above the current cold
  preview's.

### Result (3a18d272b) - 2026-12-07

Landed in `197280236`, `796bd8a58`, `ae34a2cd9`, `5166defa2`, `9d9deecea`, `7d5a889d7`, `3a18d272b` (plus frozen-clock fade settling fix `40541f628`):

- **Three-target engine & module split.** Dropped target `D` (`TARGETS_PER_UNIT = 3`, removed `MIX_FRAGMENT` blits), split tier/target reallocation (`scenery/sky-tier.ts`), fade/cadence scheduler (`scenery/sky-fade.ts`), and GL resource setup (`scenery/sky-resources.ts`), bringing `scenery/sky-base.ts` from 38,370 B down to 28,530 B. Direct A/B crossfade runs in `cloudLayerFetch` and `sampleCloudShadow` with `uCloudPrev0/1/3`, `uCloudShadowPrev`, and `uCloudFade`; promotion waits in `S` while fading and bursts shorten active fades to `BURST_FADE`.
- **Viewport-adaptive tier, hysteresis & reduced motion.** Added `SkyTier = 1 | 2` on `FULL_SKY_PROFILE` (1× ≈ 19.9 MiB; 2× ≈ 64.9 MiB with 4096×1024 hero, 2048×512 near, 1024×256 cirrus, `maxDpr: 1.5`, `maxBackingPixels: 4_000_000`), leaving `RAIL_COMPACT_SKY_PROFILE` decoupled at ≤ 12 MiB and ignoring tier requests. `scenery-host.ts` reads `maxDpr`/`maxBackingPixels` from `sky.getProfile()`, selects initial tier from raw physical pixels without hold before allocating targets, gates 2× on `MAX_TEXTURE_SIZE >= 4096` and `MAX_VIEWPORT_DIMS >= 4096`, enforces 2.9 M / 2.4 M px hysteresis with an independent 1,500 ms hold timeout, and settles reduced-motion bursts at 6 fps with `dt = 0` until `!isTransitioning()`.
- **64×64 tiling, cadence, warm-up & weather.** Switched to `TILE_W = TILE_H = 64`, frame-counted bursts (4/2 tiles/frame), time-driven ambient debt (24/48 full, 12/24 rail), `MORPH_FADE = { slow: 5.0, normal: 4.0, off: 4.0 }`, widened `frameDelta` clamp for 6 fps, corrected `stageLead` with `remainingFade`, 2× baseline-LOD warm-up into `S` + `LINEAR` `blitFramebuffer` into `B`, weather invalidation limited to seed/resolved-archetype changes (`differs` compares `params.weather`), and frozen-clock zero-`dt` fade snapping (`40541f628`) so `pose({ time: 42 })` settles cleanly.
- **ShaderPack 11-unit ABI & overflow guard.** Expanded `WS_SKY_UNITS` (`prevFirst: 7`, `count: 11`), forwarded native previous samplers on units 5–8 and pack previous samplers on 7–10, updated comments in `sky-samplers.ts` and `contract-types.ts`, retained the 3-texture fallback trio, and added load-time per-pass input overflow quarantine (`> MAX_TEXTURE_IMAGE_UNITS - 11`) while valid passes continue running.
- **Verification (w5090):**
  - `npm run verify`: 2,443/2,443 pass at `3a18d272b` (and 2,448/2,448 pass, 0 fail, 0 skipped at final HEAD `df8c3bc78`); `build.mjs --install` built 39 bundles in 157 ms.
  - Playwright 1920×1080 DPR 1: `canvas: 1920x1080`, `tier: 1`, `transitioning: false`, `fbCreates: 13`, `maxLoaf: 115`.
  - Playwright 2560×1440 DPR 1: `canvas: 2560x1440` (vs `1932x1086` baseline), `tier: 2`, `transitioning: false`, `fbCreates: 13` (single cold allocation), `coldMaxLoaf: 113`; hysteresis band (`1650x1650`, `1600x1550`, `1700x1650`) `deltaFb: 0`; tier switch demote (`1600x900`) `tier: 1`, `switchLoafs: []`; promote (`2560x1440`) `tier: 2`, `switchLoafs: []`.
  - Go browser tests on w5090: `TestSceneryPortalBrowser` PASS (170.62 s); `TestShaderPackBrowser` passed all 11 behavioral assertions including wet/breach 30 fps -> idle dry 6 fps and `glErrors: []` (only 2 unrelated SwiftShader console entries at line 369: `/api/alerts/history` 503 and `THREE.WebGLRenderer: KHR_parallel_shader_compile`). `TestCompanionStageWindowBrowser` timed out on w5090 SwiftShader in `verifyInertia:195` (scene-off VRM inertia before `companion-stage-window.mjs` is imported; `moduleRequests.length === 0`, `contexts === 0`).

### Phase 2: Bicubic sampling, smooth normals and horizon extinction

Goal: the shader side of (2765) parts 4–5, built on Phase 1's two-texture
`cloudLayerFetch`.

- **Bicubic** per (2784), applied to both the previous and current fetch.
- **Smooth normals** per (2792) in HERO and PUFF; PUFF stays unjittered.
- **Horizon.** `horizonVis` as decided in (2765) part 5 multiplies each
  cloud layer's premultiplied contribution in `sampleBakedSkyRGBA`;
  strengthen the low-haze floor; HERO attenuation per (2793). Ground
  shading (`applyAerialPerspective`) and the `.gal-plus` ridges at
  `el ≥ 0.12` stay unchanged.
- **Companion stage.** Harmonize `shader-meadow.ts:92-93` horizon fog with
  `stageHaze(rd)` / `uGroundFog.rgb` so the stage horizon matches the
  new-tab extinction.

Verification:

- Shader tests: `cloudLayerFetch` contains the 5-tap Catmull-Rom for both
  fetches; `sampleBakedSkyRGBA` contains the `horizonVis` smoothstep with the
  decided constants; HERO and PUFF no longer contain `dens > 0.18`; HERO
  line contains the `max(hazeOD(...), t / 18000.0)` term; the preserved
  regex contracts in Constraints still pass.
- `npm run verify` on w5090 passes.
- Browser captures on w5090 at 2560×1440 before and after, compared side by
  side: cloud edges free of 64-texel stair-steps, layers fading into haze
  between elevation 0.004 and the `horizonVis` upper bound, ridges unchanged,
  and the companion-stage meadow horizon matching.

### Result (df8c3bc78) - 2026-12-07

Landed in `72899e482` and `df8c3bc78`:

- **Bicubic sampling (`scenery/sky-shaders-contract.ts`).** Added `cloudFetchBicubic` implementing the 5-tap corner-dropped Catmull-Rom filter with horizontal wrap, vertical half-texel clamp, weight renormalization, `[0, 1]` clamp, and premultiplied `c.rgb = min(c.rgb, vec3(c.a))` guard, applied to both current (`uCloudLayer0/1/3`) and previous (`uCloudPrev0/1/3`) fetches while keeping the `f >= 0.999` single-bank fast path.
- **Smooth normals & HERO attenuation (`scenery/sky-shaders-bake.ts`).** Removed the binary `dens > 0.18` latch in both `HERO_FRAGMENT` and `PUFF_FRAGMENT`, blending up to two normal evaluations (`dens > 0.04` edge and `dens > 0.30` core) continuously by accumulated opacity and weighting `rimF` by `edgeWeight` (`df8c3bc78`) to eliminate wispy outer-edge haloing caught during visual inspection. Preserved PUFF unjittered contract (`/uRings|jitter|lastS|rFade|uSunScale/`) and radial windowing (`wr`). Updated HERO distance attenuation to `exp(-max(hazeOD(t, dir.y), t / 18000.0))`.
- **Horizon extinction & companion-stage meadow (`scenery/sky-shaders-contract.ts`, `companion-stage/shader-meadow.ts`).** Applied `horizonVis = smoothstep(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), el)` to cloud layers in `sampleBakedSkyRGBA`, strengthened the localized low-haze floor (`horizonMist` 32% at default haze with `exp(-max(d.y, 0.0) * 32.0)` combined with `valleyMist`) without altering `applyAerialPerspective` or alpine ridges, and harmonized `MEADOW_BASE_FRAG` sky-horizon fog with `stageHaze(rd)` / `uGroundFog.rgb` over the same extinction band.
- **Verification (w5090) & review:**
  - `npm run verify` on w5090 at `df8c3bc78`: `tsc -p tsconfig.json && tsc -p tsconfig.test.json && node --test "src/**/*.test.ts"` — 2,448 tests, 2,448 pass, 0 fail, 0 skipped, 0 todo (15,949.7 ms); `build.mjs --install` built 39 bundles in 157 ms.
  - Side-by-side visual comparison (Playwright on w5090 at 2560×1440 DPR 1 and companion-stage meadow, seed `4242`, `cumulus_street`, `coverage: 0.55`, `tod: "day"`, baseline `78f351c6` vs branch; temporary PNGs in `D:/Temp/volumetric-sky/` inspected and deleted): blocky 64-texel cloud stair-steps eliminated, clouds fade smoothly into haze across the `horizonVis` band, alpine ridges (`el >= 0.12`) unchanged, and companion-stage meadow horizon blends seamlessly without dark cloud-base cutoffs.
  - Independent `code-review-lite` over `78f351c6..df8c3bc78` returned clean with no findings (`cc9357d6-01-findings.md`). All touched production modules remain ≤ 28,680 B (< 40,960 B merge guard).
