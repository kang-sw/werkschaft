---
title: "컴패니언 5종·갤러리 알파인 호수·공용 하늘/구름 7종 배경 오버홀"
completed: 2026-12-24
---

# Overhaul Companion Stages, Gallery Alpine Lake, and Shared Sky/Cloud Shaders

## Background

Iterative visual, shader, and GPU-efficiency overhaul of Werkschaft's Companion
Stage presets (`meadow`, `ocean`, `cloud`, `city`, `forest`, plus shared
`sky`/`neutral`/`earth` support) and Gallery fixed backdrop, authored under
Owner-supervised `live-source` iteration on Office PC (`리서치` WB topic
`companion-sky-meadow-rendering`) and handed off to Home Mac on branch
`origin/impl/develop/fe-companion-sky-meadow` (initially at
`46f6666da666de092e1a22c5e808299ecb86b90a`, then polished through 3 Home Mac
live-source passes to final candidate
`2286c09d67a9eab629f40614a8dd67d2cb1e3c9b`, 20 commits ahead of merge-base
`09b32942eb2fde46f7af09264225c44e5c0af666`; 49 files changed: 47 under
`agents-plugin-tool/frontend/` and 2 tracked generated bundles under
`agents-plugin-tool/internal/wsdashboard/assets/generated/`; `+11,334/-5,487`;
`git -c merge.directoryRenames=false merge-tree --write-tree origin/develop HEAD`
clean with 0 conflicts at tree `10283ab5f9280dc93b67842ce5bfcfcd94b5ad6b`).

Because the change spans 49 files (`+11,814/-5,485`) across WebGL2 shaders,
geometry modules, shader-pack contracts, and generated bundles, `AGENTS.md`
`### Delegation Gate` requires a tracking ticket before formal review and
integration onto `develop`.

**Decision ID Collision Renumbering (reported once):** Five settled Owner
decisions on Office `리서치` WB `companion-sky-meadow-rendering` (`(6846)`–
`(6850)`) collided with unrelated Office Main `office-pc-canary` / P0 `v0.56.1`
IDs (`(6846)`–`(6849)`). Preserving verbatim Office `리서치` board provenance,
those five items are renumbered cleanly above the Home global floor (`6903`):

- Office `리서치` `(6846)` -> `(6904)`
- Office `리서치` `(6847)` -> `(6905)`
- Office `리서치` `(6848)` -> `(6906)`
- Office `리서치` `(6849)` -> `(6907)`
- Office `리서치` `(6850)` -> `(6908)`

Office `리서치` `(6765)` belonged to closed topic `mailbox-ui-polish` and is
excluded from this ticket.

## Decisions

- `(6909) [settled] [announced]` (Home `논의` WB `companion-grassland-live-preview`, `2026-12-23T22:57+09:00`, exact reply `"6909=ok"`): Compatibility tier T0 transparent and placement as standalone feat ticket `261223-feat-companion-and-gallery-7scenery-overhaul` in `todo/` tracking branch `impl/develop/fe-companion-sky-meadow` (`46f6666da666`), with colliding Office `리서치` IDs `(6846)`–`(6850)` renumbered to `(6904)`–`(6908)`.
  - Citation: `AGENTS.md` `### Delegation Gate` (`>2` files — 49 files, `+11,814/-5,485`), Home WB `(6901)=a` (`2026-12-23T22:42+09:00`), and `ai-docs/manuals/release-compatibility.md` (pure frontend TypeScript/WebGL2 shader & generated `.mjs` asset bundle updates under `agents-plugin-tool/frontend/` and `agents-plugin-tool/internal/wsdashboard/assets/generated/`; zero Go code, wire protocol, MCP tool/hello, config key, schema, or `wsi18n` changes).
- `(6762) [settled] [policy]` (Office `리서치` WB `companion-sky-meadow-rendering`, `2026-12-23T05:22:55Z`, exact reply `"6762=c"`): Replace the mushroom-shaped cumulonimbus cloud archetype outright with soft stratus/cumulus variants.
  - Rejected: `a` (restrict cumulonimbus to storms/non-winter and soften), `b` (keep rarely at <=5–10% with softer silhouette).
- `(6763) [settled] [policy]` (Office `리서치` WB `companion-sky-meadow-rendering`, `2026-12-23T05:22:55Z`, exact reply `"6763=a"`): Scope initial iteration to shared sky/clouds and Companion Stage meadow via dedicated worktree `live-source` swap on first green build, keeping the already-good dashboard full-background meadow untouched and preserving instant revert to embedded assets.
  - Rejected: `b` (build only, manual Owner swap), `c` (also tune dashboard full-background meadow before swap).
- `(6764) [settled] [policy]` (Office `리서치` WB `companion-sky-meadow-rendering`, `2026-12-23T06:12:25Z`, `[assumed]` from verbatim Owner quote with Tuscan reference image): Keep Pass 1 sky and rebuild Companion Stage meadow toward painterly Val d'Orcia / Tuscan rolling hills.
  - Rejected: `a` (ship Pass 1 as-is), `c` (revert `live-source` and park).
- `(6766) [settled] [policy]` (Office `리서치` WB `companion-sky-meadow-rendering`, `2026-12-23T06:39:50Z`, `[assumed]` from verbatim Owner quote with screenshot): Eliminate low-resolution background texture feel and thicken sparse distant/midground trees into continuous tree lines and groves.
  - Rejected: `a` (ship Pass 2 as-is), `c` (revert and park).
- `(6767) [settled] [policy]` (Office `리서치` WB `companion-sky-meadow-rendering`, `2026-12-23T07:25:25Z`, exact reply `"6767=b"`): Run Pass 4 close/midground grass texture and foreground transition polish.
  - Rejected: `a` (ship Pass 3 as-is), `c` (revert and park).
- `(6904) [settled] [policy]` *(renumbered from colliding Office `리서치` `(6846)`, `companion-sky-meadow-rendering`, `2026-12-23T07:49:22Z`, exact reply `"(6846)=b ..."`)*: Add coherent wind-wave motion across midground and distant meadow and trees in Pass 5, freezing cleanly under `prefers-reduced-motion`.
  - Rejected: `a` (lock after Pass 4), `c` (minor snow-seam/foreground wind tweak only).
- `(6905) [settled] [policy]` *(renumbered from colliding Office `리서치` `(6847)`, `companion-sky-meadow-rendering`, `2026-12-23T08:06:23Z`, `[assumed]` from verbatim Owner quote)*: Lock Meadow as final and parallelize visual overhauls across the Gallery fixed backdrop and all other Companion Stage sceneries (`ocean`, `cloud`, `city`, `forest`) on the live-mounted worktree.
  - Rejected: `b` (wind speed tweak only), `c` (Pass 6 meadow polish).
- `(6906) [settled] [policy]` *(renumbered from colliding Office `리서치` `(6848)`, `companion-sky-meadow-rendering`, `2026-12-23T10:06:00Z`, exact reply `"6848,6850=a"`)*: Companion City direction — high-angle aerial downtown matching Owner's reference (muted teal-slate glass/concrete towers, rooftop HVAC & glass rotunda dome, horizontal floor window bands, warm amber interior glow & red road traffic trails, subtle rooftop steam, misty distant river/harbor horizon across day/sunset/night, with realistic snow drifting and plowed dark wet roads rather than whitewashing).
  - Rejected: `b` (brighter/cleaner palette), `c` (wait for extra references).
- `(6907) [settled] [policy]` *(renumbered from colliding Office `리서치` `(6849)`, `companion-sky-meadow-rendering`, `2026-12-23T09:01:53Z`, exact reply `"6849=a"`)*: Companion Cloud direction — photorealistic alpine sea of clouds with 3D volumetric cloud deck, sharp snow peaks rising like islands, day/sunset/moonlit-aurora lighting, sharing the sparse crisp high cirrus layer.
  - Rejected: `b` (pure stratosphere cloud sea without peaks), `c` (Ghibli-style painterly cumulus).
- `(6908) [settled] [policy]` *(renumbered from colliding Office `리서치` `(6850)`, `companion-sky-meadow-rendering`, `2026-12-23T10:06:00Z`, exact reply `"6848,6850=a"`)*: Companion Forest direction — deep old-growth conifer & moss forest (layered cypress/fir trunks receding in mist, komorebi light shafts, ferns, wind motion, night fireflies, analytic floor, craggy mossy boulders, patchy winter rock snow, feathered needles/boughs).
  - Rejected: `b` (bright deciduous 4-season trail), `c` (mossy creek canyon).
- `(6901) [settled] [policy]` (Home `논의` WB `companion-grassland-live-preview`, `2026-12-23T22:42+09:00`, exact reply `"6897,6900,6901=a"`): Verify `origin/impl/develop/fe-companion-sky-meadow @ 46f6666da666` via Home Mac pooled-worktree `live-source` preview, supersede and delete the frozen 0-commit `impl/develop/companion-meadow-polish` branch, prepare this tracking ticket, and defer Home Main's formal 4-lens `:large` review + `origin/develop` merge until after Home Mac live preview (`(6903)`) clears.
  - Rejected: `b` (skip Home preview and go straight to review/merge), `c` (preview only while retaining `companion-meadow-polish` and holding review/merge).
- `(6903) [settled] [check]` (Home `논의` WB `companion-grassland-live-preview`, `2026-12-24T03:37+09:00`, exact reply `"6903,6912,6920,6921,6924=ok"`): After Owner's City/Gallery live-preview feedback and three Home Mac polish passes (`540b6d91b2` foreground fill & softer alpine lake reflections, `acca50c661` street-level framing beneath a curved skybridge, `2286c09d67` deeper storefront lighting and street shadows under unchanged draw/geometry budget), Owner approved `origin/impl/develop/fe-companion-sky-meadow @ 2286c09d67a9eab629f40614a8dd67d2cb1e3c9b`. Home Mac `live-source` reverted (`active: False`, `generation: 6`), preview worktree released, and branch handed off to Home Main for native 4-lens `:large` review and merge.

Additional Owner visual directives recorded on Office `리서치` WB (`companion-sky-meadow-rendering`) governing the same branch:

- **Large-screen Gallery cloud clarity (`p94`, `2026-12-23T09:02:39Z`):** Remove baked canvas/grid grain on large-screen gallery clouds at `+0` extra VRAM.
- **Gallery Alpine Lake & Forest Pass 3 (`e2820`/`e2821` `09:50:51Z`, `e2867` `10:07:38Z`):** Rebuild Gallery backdrop as an alpine glacial lake with one continuous slope spruce forest, eliminating flat floating 2D grove sticker cards, comb-like uniform shoreline trees, lake depth seam, and blocky winter reflections.
- **High Cirrus & Upper Sky Overhaul (`e2833`/`e2834` `09:55:24Z`, `e2846` `09:58:11Z`):** Replace thick muddy parallel dusk bands and blurry low-res grid cirrus with sparse, crisp per-pixel high-res wisps across both Gallery and Companion Sky, and tune zenith low-cumulus fade (`30-49 deg -> 20-28 deg`) to remove upper-sky smears on Meadow/Ocean while preserving Gallery fullness.
- **Companion Ocean (`e2722` `09:15:31Z`, `e2811` `09:47:11Z`):** Deliver real 3D heightfield waves, emerald subsurface light, open-sea horizon, golden-hour horizon-hump fix, night double-specular fix, and storm shimmer below baseline.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Pure frontend asset surface (`live-ui-workflow.md` Trap 4):** Scope stays strictly within `agents-plugin-tool/frontend/` and the two tracked bundles (`agents-plugin-tool/internal/wsdashboard/assets/generated/companion-stage-window.mjs`, `gallery-scenery.mjs`). Zero Go handlers/structs, HTTP routes, wire protocol, MCP tool schemas, config keys, or `wsi18n` edits; dashboard full-background meadow stays untouched per `(6763)`.
- **WebGL2 GPU, VRAM, and temporal-stability guardrails (headless WebGL2 measurements on `46f6666da666`):**
  - Shared Sky & High Cirrus: `+0` VRAM for large-screen clarity; per-pixel cirrus `-25%` GPU (gallery `0.187 -> 0.140 ms`, rail `0.0155 -> 0.0117 ms`); zenith fade `0.066 -> 0.062 ms`, shimmer `0.002%` meadow / `0.000%` ocean.
  - Meadow (locked): `0.064 ms` GPU (`3-4.2x` faster than original baseline), `-21%` VRAM, `+0 ms` from Pass 5 mid/far wind waves, `prefers-reduced-motion` freezes wind cleanly, 3s full-bake sky crossfade, rain/snow precipitation fixed.
  - Gallery Alpine Lake & Forest: `0.72-0.79 ms` GPU after Pass 3 continuous slope spruce forest.
  - Ocean: rail `0.08-0.095 ms` GPU, shimmer `4-100x` lower than baseline, 40% horizon swell taper, storm 30fps shimmer `0.49%` (`< 0.54%` original).
  - Cloud: rail `0.108-0.124 ms` GPU (`960x540` `0.536 ms`), golden shimmer `0.003%`.
  - City: rail `0.109-0.124 ms` GPU, frozen-clock diff `0` across all 10 cases, realistic plowed wet asphalt and drifted patchy roof snow.
  - Forest: analytic floor cuts `960x540` GPU `-53%` (`0.767 -> 0.358 ms`, Pass 2 `0.363 ms`; rail `0.206-0.214 ms`), rain canopy shimmer `0.1392%` (`<= 0.1409%` baseline), frozen-clock max diff `1/255` MSAA foliage.
- **Obsolete code & branch retirement:** Dead `generateCityInstances` and `buildBoxMesh` (`-119` lines) removed from `companion-stage/geometry.ts`, `shader-pack/contract-types.ts` uniform comments synchronized (`8e6caf8db8`), and superseded 0-commit local branch `impl/develop/companion-meadow-polish` deleted (`bccca28f61`).
- **Preview-before-review gate (`(6901)`):** Formal 4-lens `:large` `review-handler` runs natively on Home Mac (via Home Main, generating same-daemon clone-local review receipts for clean `tickets.close`) only after Owner clears Home Mac live-source preview `(6903)`.

## Phases

### Phase 1: Overhaul Companion Stages, Gallery Alpine Lake, and Shared Sky/Cloud Shaders with Refreshed Bundles

Implement and verify the 7-scenery shader, geometry, and bundle overhaul on
`impl/develop/fe-companion-sky-meadow` (final Owner-approved candidate head
`2286c09d67a9eab629f40614a8dd67d2cb1e3c9b`, 20 commits ahead of
`09b32942eb2fde46f7af09264225c44e5c0af666`, 49 files):

1. **Shared sky, high cirrus, and upper-sky baking (`agents-plugin-tool/frontend/src/scenery/`, `companion-stage/shader-sky.ts`, `sky-adapter.ts`, `sky-precip.ts`, `shader-pack/`):**
   Replace mushroom cumulonimbus with soft stratus/cumulus (`(6762)`), remove
   large-screen baked cloud grain at `+0` VRAM, render sparse crisp per-pixel
   high cirrus across Gallery and Companion stages, tune zenith low-cumulus
   fade (`20-28 deg`), and support 3s full-bake sky crossfades with fixed
   rain/snow precipitation.
2. **Gallery backdrop (`agents-plugin-tool/frontend/src/scenery/ground-meadow*.ts`):**
   Rebuild the Gallery fixed backdrop as an alpine glacial lake encircled by a
   continuous slope spruce forest with fixed lake depth seam and winter
   reflections, while keeping the dashboard full-background meadow untouched
   (`(6763)`).
3. **Companion Stage presets (`agents-plugin-tool/frontend/src/companion-stage/`):**
   - `meadow`: painterly Val d'Orcia / Tuscan rolling hills with thickened tree
     lines, sharp midground/foreground grass transition, and Pass 5 coherent
     mid/far wind waves respecting `prefers-reduced-motion` (`(6764)`, `(6766)`,
     `(6767)`, `(6904)`, `(6905)`).
   - `ocean`: 3D heightfield wave relief, open-sea horizon, emerald subsurface
     light, settled far swells, and storm foam flicker below baseline.
   - `cloud`: alpine sea of clouds with volumetric deck, sharp snow peaks,
     shared sparse cirrus, and day/sunset/moonlit-aurora lighting (`(6907)`).
   - `city`: teal-and-amber downtown with street-level canyon framing beneath a
     curved skybridge, warm storefront lighting and street shadows, rooftop
     HVAC/rotunda detail, traffic trails, steam, harbor horizon, and realistic
     snow drifting and plowed roads (`(6906)`, `(6903)`), retiring dead
     `generateCityInstances` and `buildBoxMesh`.
   - `forest`: deep old-growth conifer & moss forest with analytic floor,
     craggy mossy boulders, patchy winter snow, feathered boughs, komorebi light
     shafts, ferns, and night fireflies (`(6908)`).
4. **Tracked bundle refresh & verification:**
   - Rebuild and track `companion-stage-window.mjs` and `gallery-scenery.mjs`
     via `node agents-plugin-tool/frontend/build.mjs --install` and confirm
     `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     exits 0.
   - Pass `npm run --prefix agents-plugin-tool/frontend verify` (`typecheck`,
     `npm test`, `npm run test:node`, `npm run contract`) and Go tests
     `go test ./internal/frontendcontract/... ./internal/wsdashboard/...`
     (plus zero WebGL/console errors across visual captures).
   - Owner Home Mac live-source preview check `(6903)` cleared at
     `2286c09d67a9eab629f40614a8dd67d2cb1e3c9b` (`2026-12-24`); pass Home Main's
     native 4-lens `:large` `review-handler` before landing on
     `origin/develop`.

### Result (941dd2b29a0b) - 2026-12-24

- **Landed:** Merged `impl/develop/fe-companion-sky-meadow` (`2286c09d67a9eab629f40614a8dd67d2cb1e3c9b`, 20 commits ahead of `09b32942eb2fde46f7af09264225c44e5c0af666`, 49 pure-FE files: 47 TypeScript source/test files under `agents-plugin-tool/frontend/` and 2 tracked generated bundles `companion-stage-window.mjs` and `gallery-scenery.mjs`; 0 Go/protocol/schema/wsi18n edits; T0 transparent) onto `develop` at commit `941dd2b29a0b44db8abe20e19631813f57112575` (`pre_review: full`, 0 conflicts, 0 overlaps).
- **Owner visual acceptance:** Home Mac `live-source` preview cleared by Owner under `(6901)=a` and `(6903)=ok` (`2026-12-24 03:37 KST`); `live-source` verified reverted OFF (`active: False`, `generation: 6`, 0 watchers).
- **Review:** Native 4-lens `:large` full branch review (`id:gurglebloomingunbuttonembassy`, findings `43f457f0-01-findings.md`) returned `outcome: clear` — 0 Critical, 0 Important, 3 non-blocking Minor follow-ups (`R-M1` `shader-city.test.ts:79`, `R-M2` `geometry-city.ts:22` helper consolidation, baseline-only `B-M1` `ai-docs/manuals/frontend-authoring.md:47`); 4/4 clean same-daemon read-only `ws/review.receipt` entries recorded for `261223-feat-companion-and-gallery-7scenery-overhaul` over `09b32942eb2f..2286c09d67a9`; in-memory `esbuild` `write:false` production parity verified byte-identical for both tracked bundles (`companion-stage-window.mjs` `576,636 B`, `gallery-scenery.mjs` `1,130,221 B`).
- **Verification (`2286c09d67a9`):**
  - `npm run --prefix agents-plugin-tool/frontend verify`: exit 0 (`typecheck` pass, `test` 5,172 pass / 0 fail / 3 skipped, `test:node` 2,498+57+1 pass / 0 fail, `contract` `internal/frontendcontract` pass).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.
  - `go test ./internal/frontendcontract/...`: ok (`10.426s`).
  - `go test -short ./internal/wsdashboard/...`: ok (`240.387s`, 0 failures); `go test -run TestRailRowsInvisibleWakesReuseRender ./internal/wsdashboard/...`: ok (`9.584s`).
- **Follow-ups:** Soft-limit advisory for `agents-plugin-tool/frontend/src/scenery/ground-meadow-terrain.ts` (`49,498 B`, no `.gitattributes` exemption) logged in soft-limit backlog (`#140`) and relayed to Home Discuss for the Owner >35 KiB file-split audit rather than splitting unilaterally.


## Resolution (2026-12-24)

Merged to develop at 941dd2b29a0b44db8abe20e19631813f57112575 after Owner (6903)=ok live-preview acceptance, native 4-lens :large CLEAR review (43f457f0-01-findings.md, 4/4 clone-local receipts on impl/develop/fe-companion-sky-meadow@2286c09d67a9), and passing frontend/package-asset/Go verification.
