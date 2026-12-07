---
title: "볼류메트릭 하늘 떠다니는 구름(near) 바이큐빅 블록화·저해상도 회귀 핫픽스"
related:
  261207-feat-volumetric-sky-auto-hires-tiling-and-horizon-extinction: prior auto hi-res tiling, bicubic filtering, and horizon extinction change whose near-cloud regression this hotfix resolves
completed: 2026-12-07
---

# Volumetric sky: near floating-cloud bicubic blockiness and low-res regression hotfix

## Background

Commits `4ef3228c40` / `72899e482` (on top of `c6a50bc67`) introduced a visual and structural regression on the near floating-cumulus layer (`uCloudLayer3`):

1. **Bicubic overshoot on sparse texels.** `cloudFetchBicubic` (`agents-plugin-tool/frontend/src/scenery/sky-shaders-contract.ts:167-207`) replaced bilinear `textureLod` with a 5-tap corner-dropped Catmull-Rom filter on all baked cloud layers (`0`, `1`, `3`). While hero (`uCloudLayer1`, `2048x512` over `240 deg x 52.4 deg` = `8.53 x 9.77 texels/deg` at Tier 1) is dense enough for Catmull-Rom, near (`uCloudLayer3`, floating cumulus) was widened in `c6a50bc67` to `360 deg x 91.7 deg` while remaining `1024x256` (`2.84 texels/deg` at Tier 1) and `512x128` (`1.42 texels/deg` in `rail-compact`). Small `1-1.5 deg` floating puffs occupy only `1x1` to `2x1` texels. Catmull-Rom center overshoot (`w1+w2 = 1.125`) and negative outer lobes (`-0.125`) combined with `clamp(0, 1)` clip the soft bilinear skirt into steep-walled, flat-topped, axis-aligned Minecraft rectangles — most glaring in the tall narrow Companion rail (`rail-compact`) and sub-2.9M-px Pinned Gallery (Tier 1).
2. **Flattened normal relief (secondary amplifier).** `PUFF_FRAGMENT` (`agents-plugin-tool/frontend/src/scenery/sky-shaders-bake.ts:500-517`) mixes `N` from `vec3(0,1,0)` toward `edgeN` over `smoothstep(0.0, 0.25, opacity - edgeOpacity)`, flattening small or thin puffs into uniform top-lit white tiles.
3. **Texel-radius mismatch.** `LAYERS[3].texelRad = 0.0033` is half the actual `1024x256` angular texel size (`2*pi/1024 = 0.00614 rad`), causing high-frequency single-texel aliasing spikes.
4. **Tier-2 first-impression lag.** `BURST_ORDER = [1, 2, 3, 0, SHADOW_UNIT]` (`agents-plugin-tool/frontend/src/scenery/sky-presets.ts:367`) bakes all 1024 hero tiles (~8.5s at 30fps) before baking near.

## Decisions

- **Compatibility tier: T0 transparent.** Pure frontend WebGL shader/profile constants and unit tests; no wire, store, API, or config changes.
- **Open Decision Queue: empty (0 open items).** Pure regression bug fix honoring the prior `(2785)` 64-75 MiB Tier-2 cap, `<= 12 MiB` `rail-compact` cap, `1.64M` cold warm-up LoAF cap, and `df8c3bc78` rim-halo fix.

## Constraints

- **Implementation Conventions:**
  - `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`: read `ai-docs/manuals/frontend-typescript.md` before editing and rebuild generated `.mjs` bundles.
  - `agents-plugin-tool/` (if any shipped surface text is touched): `ai-docs/manuals/shipped-surface-boundary.md`.
- **Verified VRAM, tile, and LoAF budgets:**
  - `rail-compact`: near = `1024x256` (`2.84 texels/deg`), total VRAM = `7.08 MiB` (`<= 12 MiB` cap, `75.5%` savings `>= 70%`), `148` tiles (`74` frames / `2.47s`).
  - `full` Tier 1: near = `2048x512` (`5.69 texels/deg`), total VRAM = `28.89 MiB`, `592` tiles (`148` frames / `4.93s`).
  - `full` Tier 2: near = `2048x512` (`5.69 texels/deg`), total VRAM = `64.89 MiB` (exact match to `(2785)` `64-75 MiB` cap), `1,360` tiles (unchanged).
  - Cold-frame warm-up pixel budget stays at `1,638,400 px` (zero cold LoAF regression vs `2.69M px`).
  - Preserve `df8c3bc78` outer-wisp rim-halo fix.

## Phases

### Phase 1: Fix near cloud sampling, resolution cap, normal relief, and burst order

1. **`agents-plugin-tool/frontend/src/scenery/sky-shaders-contract.ts`**
   - In `LAYERS[3]` (line 23): bump near base dimensions to `w: 2048, h: 512` and set `texelRad: 0.0031` (matching `2*pi/2048 = 0.00307` and `(pi/2 + 0.03)/512 = 0.00313`).
   - In `cloudLayerFetch` (lines 194-207): use bilinear `textureLod(uCloudLayer3, uv, 0.0)` (and `uCloudPrev3` when crossfading) for `i == 3` (near) to eliminate Catmull-Rom ringing/blockiness and save 4 texture taps per ray, while keeping `cloudFetchBicubic` on hero (`i == 1`) and cirrus (`i == 0`).

2. **`agents-plugin-tool/frontend/src/scenery/sky-profile.ts`**
   - In `FULL_SKY_PROFILE_2X` (line 91): scale only hero/bank-slot (`i === 1 || i === 2 ? 2 : 1`) so near stays capped at `2048x512` in Tier 2 (NOT `4096x1024`).

3. **`agents-plugin-tool/frontend/src/scenery/sky-tier.ts`**
   - In `warmUpUnit` (lines 71-98): render near (`unit.index === 3`) warm-up at `1024x256` (half-res preview blit to `2048x512` on Tier 1/2) so cold-frame warm-up stays at `1,638,400 px`.

4. **`agents-plugin-tool/frontend/src/scenery/sky-shaders-bake.ts`**
   - In `PUFF_FRAGMENT` (lines 500-517) and `HERO_FRAGMENT` (lines 368-384): once `haveEdgeN` is latched (`dens > 0.04`), compute `N = normalize(mix(edgeN, coreN, coreWeight))` directly without mixing from flat `vec3(0,1,0)` (retain `vec3(0,1,0)` only while `!haveEdgeN`), while keeping `rimF = edgeWeight * pow(1.0 - clamp(dot(N, -vL), 0.0, 1.0), 2.0)` (with `smoothstep(0.0, 0.15, opacity - edgeOpacity)` or `0.25`) so `df8c3bc78`'s outer-wisp halo fix stays intact and small floating puffs regain 3D relief.

5. **`agents-plugin-tool/frontend/src/scenery/sky-presets.ts`**
   - Update `BURST_ORDER` (line 367) to `[3, 1, 2, 0, SHADOW_UNIT]` so near floating clouds bake first (~2.13s full / ~1.07s rail) instead of waiting ~8.5s behind 1024 hero tiles on Tier 2.

6. **Unit tests & generated asset rebuild**
   - Update `agents-plugin-tool/frontend/src/scenery/sky-profile.test.ts`: assert full Tier 1 VRAM ~`28.89 MiB`, `rail-compact` `<= 12 MiB` / `>= 70%` savings, Tier 2 exact `64.89 MiB`, and near dimensions `2048x512` (Tier 1/2) and `1024x256` (`rail-compact`).
   - Update `agents-plugin-tool/frontend/src/scenery/sky-tier-fade.test.ts`: assert cold warm-up px stays `1,638,400` and burst frame counts (`148` Tier 1 / `74` `rail-compact`).
   - Update `agents-plugin-tool/frontend/src/scenery/sky-shaders-bake.test.ts`: assert `cloudFetchBicubic` on `0` & `1`, bilinear `textureLod` on `3`, updated normal ramp assertions, and a regression test verifying `i == 3` does not call `cloudFetchBicubic`.
   - Rebuild frontend TypeScript bundles (`agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs`) per `ai-docs/manuals/frontend-typescript.md`, and run `vitest` plus relevant Go asset/scenery checks on `w5090`.

### Result (e9f3fac622) - 2026-12-07

Implemented in `e9f3fac622e40b1affa70c4c6e97b1df7ac42bca` on
`impl/develop/volumetric-sky-near-cloud-hotfix`. Near current/previous banks use
bilinear sampling; hero/cirrus retain bicubic. Near is 2048x512 at both full
tiers and 1024x256 on rail. Captured normals retain relief while edgeWeight
still suppresses outer-wisp rim halos. Near burst work runs first.

Regression tests pin full VRAM 28.89 MiB, Tier 2 64.89 MiB, compact cap and
savings, 1,638,400 warm-up pixels, and 148/74 burst frames. Tier-1 near preview
now requires one upscale blit; its stale test expectation was updated.

Verification on w5090 through async remote parallel-run (no local Go tests):

- `npm test`: 2,451 tests, 2,448 passed, 3 skipped, 0 failed.
- `npm run build` and `npm run typecheck`: passed.
- `go test ./internal/wsdashboard -run "TestScenery|TestFrontend|TestAsset"`:
  only unrelated `TestFrontendDumpClientContracts` (dashboard-shell-host.js
  41,180-byte size assertion) and `TestFrontendLoafPhase2Contracts`
  (`railToast is not defined`) failed. Both reproduced after restoring all
  eight changed source/test files to base `7d89c7063` on the remote checkout.
- `go test -v ./internal/wsdashboard -run "TestScenery|TestAsset"`: PASS,
  0.244s; all executed tests passed. `TestSceneryPortalBrowser` skipped because
  WS_PLAYWRIGHT_MODULE was unset. No visual/browser acceptance claimed.
- `git diff --check`: passed.

Evidence: async exec jobs `exec_unpledged-relation-residue` (frontend and
broad Go gate) and `exec_tremor-watch-corrosive` (base confirmation and focused
Go gate). The initial frontend run exposed the stale blit assertion, corrected
before the passing frontend gate.

Generated companion-stage-window.mjs and gallery-scenery.mjs were built remotely,
fetched back, and committed at the owner's explicit request, overriding the
usual ignored-output policy. Local build was unavailable due to missing esbuild.
Empty 0-byte plan stub omitted as instructed. Compatibility remains T0.


## Resolution (2026-12-07)

Fixed near-cloud bicubic ringing and flat-normal blend regression
