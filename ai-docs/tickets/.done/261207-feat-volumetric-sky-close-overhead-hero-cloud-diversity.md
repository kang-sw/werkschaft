---
title: "볼류메트릭 하늘 적란운·중상층 구름 근경·상공 배치 다양성 확장"
related:
  261207-feat-volumetric-sky-auto-hires-tiling-and-horizon-extinction: prior auto hi-res tiling, bicubic filtering, and horizon extinction change whose contrast curve and elMax bounds this ticket builds on
  261207-bug-volumetric-sky-near-cloud-bicubic-blocky-regression: prior near-cloud sampling and resolution hotfix in the same volumetric sky pipeline
completed: 2026-12-07
---

# 볼류메트릭 하늘 적란운·중상층 구름 근경·상공 배치 다양성 확장

## Background

All 7 existing sky composition archetypes in `agents-plugin-tool/frontend/src/scenery/sky-composition.ts:123-304` (`mega_anvil`, `cumulus_street`, `billowing_wall`, `sky_sea_deck`, `flanking_drama`, `high_cirrus_scattered`, `alpine_lenticular`) place hero clouds at 12.5–48 km (most at 18–46 km). Three downstream factors combine to make those skies feel pinned to the distant horizon:

1. **Terrain occlusion:** The alpine massif and ridge relief in `agents-plugin-tool/frontend/src/scenery/ground-meadow-terrain.ts:153-201` occlude roughly 0–13° above the horizon.
2. **Horizon fade:** `sampleBakedSkyRGBA` in `agents-plugin-tool/frontend/src/scenery/sky-shaders-contract.ts:258,272` applies `horizonVis = smoothstep(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), el)`, fading clouds over 0.2°–7.5°.
3. **Atmospheric extinction:** The hero bake shader in `agents-plugin-tool/frontend/src/scenery/sky-shaders-bake.ts:387` applies `exp(-max(hazeOD(t, dir.y), t / 18000.0))`, washing 18.5–25.5 km clouds down to ~0.24–0.36 contrast.

At runtime, `cloudLayerSample` in `agents-plugin-tool/frontend/src/scenery/sky-shaders-contract.ts:55,215` only shifts pre-baked 2D layer textures horizontally in azimuth via `uLayerShift`, so bringing hero clouds closer and adding elevated mid-sky clusters incurs **zero** runtime fragment cost. Meanwhile, keeping `elMax = 0.88` rad (50.42°) on the `hero` layer (`sky-shaders-contract.ts:21`) already covers 100% of both target viewports (+23.4° Companion rail, +30.5°/+32.3° Pinned Gallery) while preserving 100% vertical texel sharpness and avoiding zenith pole pinching.

## Decisions

- **Owner decision `(2863)=a`:** Scope is restricted to `sky-composition.ts` and archetype pool diversity expansion (`types.ts`, `sky-presets.ts`), with zero runtime cost increase, keeping `elMax = 0.88` rad (50.42°), no shader or texture structural changes, and deferring near-over-hero depth tuning. Zero open decision queue items.
- **Compatibility tier — T0 transparent:** `ConcreteSkyArchetypeId` (`types.ts:9`), `SKY_ARCHETYPES` (`sky-presets.ts:28-37`), `CONCRETE_ARCHETYPES` (`sky-presets.ts:39-47`), and `WEATHER_ARCHETYPE_POOLS` (`sky-presets.ts:49-57`) are frontend-only scenery symbols. Outside `agents-plugin-tool/frontend/src/scenery/`, only `agents-plugin-tool/frontend/src/gallery-scenery.ts:3` re-exports `SKY_ARCHETYPES`, `CONCRETE_ARCHETYPES`, and `resolveArchetype`, and `agents-plugin-tool/frontend/src/shader-pack/glsl-binders.test.ts:53` contains a test fixture (`archetype: "auto", resolvedArchetype: "cumulus_street"`). Neither Go (`agents-plugin-tool/internal/`, `agents-plugin-tool/cmd/`) nor any config, database, or `/mcp` hello surface persists or enumerates `SkyArchetype`. Moreover, `resolveArchetype` (`sky-presets.ts:90-97`) and `sky-base.ts:47,345` default to `'auto'` and fall back safely to `WEATHER_ARCHETYPE_POOLS[weather] || CONCRETE_ARCHETYPES` for unknown strings.

## Constraints

- **`ai-docs/manuals/frontend-typescript.md`:** Author all TypeScript under `agents-plugin-tool/frontend/src/` (`strict: true`, ESM, `.ts` relative imports, `erasableSyntaxOnly`). Rebuild generated bundles (`agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs`) and verify with `npm run verify` / vitest; never commit generated `.mjs` files.
- **240° azimuth wrap-safety invariant:** `heroRho(uHeroA[i].xy, az)` in `sky-shaders-bake.ts:194-197,299` wraps hero centers across `uPeriod` (240°, `sky-shaders-contract.ts:21`). Every hero cloud emitted by `buildSeededComposition` must satisfy `dist >= bound * 1.25` so its bounding sphere never wraps around itself across the 240° period seam.
- **No shader, profile, or VRAM changes:** `sky-profile.ts`, `sky-shaders-bake.ts`, `sky-shaders-contract.ts`, and `sky-fade.ts` remain untouched.

## Phases

### Phase 1: Close-range and mid-sky hero cloud archetype diversity

Expand `buildSeededComposition` and the archetype registry to break distant-horizon pinning without increasing runtime cost or altering shaders:

1. **Add 2 new composition archetypes** in `agents-plugin-tool/frontend/src/scenery/sky-composition.ts` and register them in `ConcreteSkyArchetypeId` (`agents-plugin-tool/frontend/src/scenery/types.ts:9`), `SKY_ARCHETYPES`, `CONCRETE_ARCHETYPES`, `WEATHER_ARCHETYPE_POOLS`, and `archetypeTraits` (`agents-plugin-tool/frontend/src/scenery/sky-presets.ts:28-57,110-153`):
   - `close_overhang`: Closer looming cumulonimbus/anvil monolith at ~9.5–14.5 km (with bounding radius scaled/clamped so `dist >= bound * 1.25` strictly holds to prevent 240° azimuth wrap seams in `heroRho`) whose crown/overhang rises to +25–42° across the upper viewport with crisp 0.45–0.59 atmospheric contrast, balanced by 1–2 asymmetric mid/far flanking banks (18–36 km).
   - `mid_sky_towers`: Detached mid/upper-sky volumetric cumulus/altocumulus clusters floating at elevated altitudes (~2.2–4.8 km, above the `uLocal.x` condensation base, reusing the detached-lobe placement pattern proven by `makeLenticularLobes` at 3.6–5.4 km in `sky-composition.ts:105-113,284`) at ~7.5–16 km distance, spanning ~14–36° cleanly above the 0–13° mountain ridgeline.
2. **Broaden distance & altitude diversity in existing archetypes** (`mega_anvil`, `flanking_drama`, `cumulus_street`, `billowing_wall`, `alpine_lenticular`) in `sky-composition.ts:123-304` so seeded compositions span closer foreground and higher-elevation silhouettes while preserving classic distant-panorama outputs and strictly enforcing `dist >= bound * 1.25` across all emitted heroes.
3. **Add/update unit tests** under `agents-plugin-tool/frontend/src/scenery/`:
   - Deterministic seed sweep (50+ seeds per archetype across all 9 archetypes) asserting `dist >= bound * 1.25` for every hero cloud (no 240° wrap-around).
   - Verify `close_overhang` and `mid_sky_towers` produce hero clouds reaching well into the upper viewport (> 20–25° upper elevation) with elevated bases (> 2.0 km for `mid_sky_towers`), and resolve cleanly from `WEATHER_ARCHETYPE_POOLS` via `resolveArchetype`.
   - Confirm no shader/profile/VRAM regressions (existing `sky-profile.test.ts`, `sky-shaders-bake.test.ts`, and `sky-tier-fade.test.ts` remain untouched and green).
4. **Rebuild & verify:** Rebuild generated frontend bundles (`agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs`) per `ai-docs/manuals/frontend-typescript.md` and run the frontend test suite (vitest / `npm run verify`) on `w5090`.


### Result (dc2783dd5) - 2026-12-07

- Added `close_overhang` and `mid_sky_towers` to the frontend registry, weather pools, traits and composition builder. Close monoliths retain asymmetric distant banks; detached towers have elevated lobe bases and a 7.5–8.5 km central cluster. Broadened distances for the five requested existing archetypes and heights for monoliths and lenticular clouds while retaining distant outputs.
- The shared packer scales horizontal lobe offsets, radii and anvil breadth when the final coverage-expanded bound plus density padding would violate the wrap limit. A 1.251 divisor leaves Float32 rounding margin for the required `dist >= bound * 1.25` invariant without moving close clouds farther away.
- Added 11 tests: a deterministic sweep of 128 seeds per archetype, eight coverage boundaries and three cloud bases (27,648 compositions), packed geometry containment, actual upper lobe/anvil elevations above 25 degrees, detached lobe bottoms above 2 km, weather-pool reachability, and explicit/unknown archetype resolution. The sparse central tower initially reached only 24.87 degrees; narrowing its distance fixed the geometry rather than weakening the assertion.
- Verification on w5090: `node build.mjs --install` built 39 bundles; `npm run verify` passed both TypeScript projects and the full frontend suite: 2,463 tests total, 2,460 passed, three unrelated browser acceptance tests skipped, zero failures. All existing profile, bake and tier/fade tests passed unchanged. Local focused tests: 11 passed. Remote job: `exec_unselect-plunder-clumsy`, exit 0. Fetched build outputs and committed only the two already-tracked changed bundles, following the lead's clarification; no ignored outputs were force-added.
- T0 remains frontend-only with unchanged unknown-ID `auto` fallback, zero Go/shader/profile/texture changes, unchanged VRAM and `elMax = 0.88`. Independent review and merge remain with the lead; no develop merge or worktree release performed. The zero-byte delegate-plan stub was excluded as explicitly instructed.


## Resolution (2026-12-07)

Implemented and verified in dc2783dd5; Phase 1 Result records the w5090 build and full frontend verification.


#### Edition (6830524e2) - 2026-12-07

- Addressed the Important independent-review finding: seed 122 at cloud base 600 m and coverage 0 placed a detached lobe bottom at 1748.7 m. The original altitude assertion only exercised the 1200 m base.
- Measure the packed lower envelope after coverage scaling and wrap clamping, then translate the entire detached hero upward to a 2800 m floor when necessary. The margin preserves both the strict >2000 m lower envelope and >25-degree upper silhouette at sparse, low-base extremes. Horizontal offsets, radii, distances and wrap bounds remain unchanged.
- Expanded altitude tests across 128 seeds (including 122), cloud bases 600, 800, 1200, 1600 and 2000 m, and seven coverage levels including 0 and 1. The existing all-archetype wrap sweep additionally checks the lower envelope of every emitted detached lobe, including bridging banks.
- Rebuilt on w5090 and fetched both tracked bundles: `node build.mjs --install` built 39 bundles; `npm run verify` passed both TypeScript projects and the full frontend suite (2463 total, 2460 passed, three unrelated browser skips, zero failed). Remote job `exec_ride-copper-customer` exited 0. Local focused tests passed 11/11. No shader, Go, texture, VRAM or elMax changes.
