---
title: "고정 갤러리 새 탭(+) 3D 초원·하늘 테라스 배경 (기본 OFF · 지연 로딩)"
sage-review-design: pending
sage-review-completeness: pending
related:
  261203-feat-companion-weather-season-backdrop: follow-up hook — a later weather ticket feeds applyWeatherState(payload) / wmoToWeatherState(code); this ticket ships the entry points with no sky refactor needed
  261204-feat-pinned-gallery-new-panel-and-3-section-rail: sibling — also edits the .gal-plus surface and cards-gallery.js / dashboard-gallery.css; this ticket touches neither file
  261123-bug-ws-dashboard-webview-idle-cpu: constraint — idle CPU/GPU budget; 0 FPS whenever the stage is not visible
---

# 고정 갤러리 새 탭(+) 3D 초원·하늘 테라스 배경 (기본 OFF · 지연 로딩)

## Background

The trailing `+` page of the Pinned Gallery (`div.gal-page.gal-plus[data-page="+"]`, built at `cards-gallery.js:533-535`) is a mostly empty pane holding the quick-launch cards from `gal-launch.js` (`attach` at `gal-launch.js:57-83`, mounted at `cards-gallery.js:538-544`). This ticket adds an optional, user-enabled panoramic scenery behind those cards: the approved v4.3 WebGL2 sky plus alpine meadow, mountains, lake and birds (`ai-docs/assets/mockups/261204/sky-base-meadow-v4/`, commit `d06cfa700`). The owner approved the visual baseline `(2278)=ok`.

The scenery is **default OFF**. While OFF it loads 0 bytes of scenery JS and creates 0 WebGL contexts. The owner chose this because the target is corporate iGPU laptops (`ai-docs/manuals/performance.md:45-65`, `261123-bug-ws-dashboard-webview-idle-cpu`).

Mockup facts that drive the plan (measured on this checkout):

| Mockup file | Bytes | Consequence |
| --- | --- | --- |
| `sky-base.js` | 85,553 | exceeds the 40,960 B file guard; split in the TS port |
| `ground-meadow.js` | 75,409 | exceeds the guard; split |
| `sky-shaders.js` | 53,187 | exceeds the guard; split |
| `ground-neutral.js` | 8,692 | exists already; likely the second `GroundAdapter` implementation, usable as the registry's fallback or test double |
| `math-utils.js` | 6,684 | fits |

The mockup already exposes `applyWeatherState` (`sky-base.js:1240`; `app.js:631`), `wmoToWeatherState` (`sky-base.js:218`), `defaultDailySeed` (`sky-base.js:62`), `SKY_ARCHETYPES` (`sky-base.js:31`), `webglcontextlost` handling (`sky-base.js:1086`, `app.js:851`), and `DPR_CAP=1.25` / `PIXEL_BUDGET=2.1M` (`app.js:2`). The port keeps these contracts.

## Decisions

1. **Scenario #1 is the approved v4.3 mockup, verbatim (`(2278)=ok`).** Port the v4.3 sky shaders and the 7 daily-seed archetypes (`mega_anvil`, `cumulus_street`, `billowing_wall`, `sky_sea_deck`, `flanking_drama`, `high_cirrus_scattered`, `alpine_lenticular`) without redesigning the sky.
   - *Rejected:* reusing the Three.js `companion-scene/` engine (`frontend/src/companion-scene/*`, `tod.ts`). The idea draft proposed it, but the approved mockup is raw WebGL2 with its own cloud pipeline. Merging the two means a rewrite and a Three.js dependency on a tiny page.
   - *Rejected:* a 2D animated wallpaper. It was the exploratory prototype and the owner moved past it.
2. **Runtime continuous atmosphere blending (`(2278)=ok`).** `runtime-blend.ts` drifts slow parameters only: gentle cloud-base altitude breathing, slow wind/evolution drift, daily seed from local `YYYYMMDD`, and smooth local-clock interpolation `dawn -> day -> golden -> blue`. It also maps the local calendar month to a hemisphere-neutral season (spring/summer/autumn/winter). `applyWeatherState(payload)` and `wmoToWeatherState(code)` stay exported from the module so `261203-feat-companion-weather-season-backdrop` plugs in with no sky changes.
   - *Rejected:* stepping between presets on a timer, which pops visibly. *Rejected:* a Settings weather/ToD HUD (see decision 5).
3. **Pluggable ground (`(2278)=ok`).** `sky-base.ts` knows nothing about scenery. A `GroundAdapter` interface plus `ground-registry.ts` registers `"meadow"` (`ground-meadow.ts`) as Scenario #1, so a future landscape or 3D mesh set registers itself without touching sky code.
   - *Rejected:* keeping the mockup's direct import of ground code inside sky code.
4. **Placement and zero-conflict decoupling (`(2278)=ok`, `(2279)=a`, `(2280)=a`).**
   - Mount only on the `+` page. The host lives in `gal-launch.js` (8,051 B) and `dashboard-gallery-launch.css` (3,722 B). Do **not** edit `cards-gallery.js` (33,189 B) or `dashboard-gallery.css` (38,000 B): both are near the 40,960 B guard and the sibling ticket edits them.
   - Stage: `div.gl-scenery-bg` holding a `<canvas>`, a child of `.gal-plus` placed before `.gl-wrap`. Canvas is `pointer-events:none`; the page remains hit-tested by its rect as the file header of `gal-launch.js:1-7` requires. Use `border-radius: inherit; overflow: clip` so the dashed page outline (`dashboard-gallery.css:149-152`) stays visible. Dim the stage during drags with `:root[data-bdrag] .gl-scenery-bg { opacity: .35 }`, because the page's drag wash (`dashboard-gallery.css:151-152`) is painted under the canvas.
   - Legibility: when active (`.gal-plus[data-scenery]`), `.gl-card`, `.gl-form` and `.gl-hint` get a quiet frosted/tonal scrim in both Dark and Light themes. It uses `color-mix()` over `--wb-card`, and a `backdrop-filter` blur only if the idle-CPU check allows it (`dashboard-style.md` rule: tonal, borderless).
   - **Default OFF, per-device `localStorage` (`(2279)=a`).** Key `ws.gallery.scenery.v1`, value `"1"` for ON, read in `try/catch`, written the same way. This follows `dashboard-companion-stage.js:240` (read) and `:346` (write) for `ws.companion.characterHidden`.
   - **Controls (`(2280)=a`).** Directly below `.gl-cards`, inside `.gl-wrap`, one compact toggle pill: `풍경 활성화` when OFF, `풍경 끄기` when ON. When ON, a second compact `🎲 새 하늘` pill sits beside it and reseeds the sky. No weather/ToD/slider HUD on `.gal-plus`. Both are real `<button type="button">` elements (keyboard-accessible, `aria-pressed` on the toggle), localized through `t()` in all 11 `wsi18n` tables.
   - *Rejected:* a Settings (`dashboard.*`) key. It would touch the config manifest and its UI (`config-settings-ui.md`). A per-device client key avoids that and lets low-power browsers stay OFF independently.
   - *Rejected:* default ON.
5. **Lazy load and the 0-FPS discipline (decision 5 of the owner list).**
   - Source: `frontend/src/scenery/{math-utils,sky-shaders,sky-base,ground-registry,ground-meadow,runtime-blend,scenery-host}.ts`, each strictly `< 40,960 B`. Split `sky-shaders.ts` (mockup source is 53,187 B) and `ground-meadow.ts` (75,409 B) into sub-files; `sky-base.ts` likewise if needed.
   - Entry file: `frontend/src/gallery-scenery.ts`, which re-exports `mount()` from `scenery/scenery-host.ts`. **No `build.mjs` edit is needed:** `entryPoints()` (`build.mjs:68-74`) turns every top-level non-test `src/*.ts` into an entry, and subdirectories are not entries (`frontend-typescript.md:23,30`). The output is `generated/gallery-scenery.mjs`, and `pruneStale` (`build.mjs:77-87`) covers it automatically.
   - Serving follows the `board-audit` pattern verbatim, content-hashed and behind the existing guard: new `gallery_scenery_asset.go` (copy of `board_audit_asset.go:1-18`, using `hashFrontendModule`, `companion_vrm_asset.go:77-83`), a route block next to `page_routes.go:262-267`, `GallerySceneryFile` in the assets struct (`pages.go:520`), resolved at `pages.go:662`, assigned at `pages.go:763`, and a `data-gallery-scenery-module="/s/{{...}}"` attribute on `<html>` in `dashboard.tmpl:33`.
   - Client load follows `cards-toolbar.js:37-48`: read the attribute, `import(url)` once, cache the promise, `.catch` to `null`. A failed or missing module leaves the CSS fallback and no uncaught error.
   - OFF means no `import()`, no `<canvas>`, no observers, no timers.
   - ON: caps are `DPR <= 1.25`, `<= 2.1 MP`, `<= 7` draw calls dry and `<= 8` with precipitation (mockup `app.js:2,243,345-362`). `webglcontextlost` / WebGL2-unavailable gives a clean CSS fallback with zero uncaught errors. Frames run only while all of these hold: `document` is not hidden, `.gal-plus` has `data-active` and is not `inert` or `--gal-off` (`cards-gallery.js:433-446`), `IntersectionObserver` reports it visible with non-zero size, and `prefers-reduced-motion` is not `reduce` (same query as `cards-gallery.js:138`). With reduced motion the host draws one static frame and runs no continuous `requestAnimationFrame`. Toggling OFF or unmounting disposes GL resources and calls `WEBGL_lose_context.loseContext()`.
   - The host cannot edit `cards-gallery.js`, so it learns about page activation by watching `.gal-plus` attributes (`data-active`, `inert`, `style`) with a `MutationObserver` plus the `IntersectionObserver`. Both are created only while ON.
   - *Rejected:* a shipped always-loaded script. *Rejected:* keeping a paused context after page-leave on low-power devices; ON keeps the context paused at 0 FPS (cheaper than rebuilding programs per visit), but toggling OFF or unmounting releases it.
6. **Compatibility tier T0 transparent, additive only.** Evidence:
   - The tier definition is `release-compatibility.md:62` (the old binary ignores additions) and `:76` (a new optional addition is T0).
   - New generated module and route: purely additive. The hashed name is derived at render time, and nothing reads it unless the attribute exists (`cards-toolbar.js:37-48` shape).
   - New `localStorage` key `ws.gallery.scenery.v1`: client-only, ignored by any other version (`dashboard-companion-stage.js:240` precedent).
   - New `wsi18n` keys: JSON tables (`wsi18n/tables/en.json:2036-2043` is the neighboring block); no wire or store format.
   - No MCP tool or argument, no config registry/manifest field, no `/mcp` hello change, no persisted store or tracker event shape change. The implementer must restate this against the diff in the Phase 2 Result.

## Constraints

- **AGENTS.md Implementation Conventions that apply** (`AGENTS.md:170-183`): `agents-plugin-tool/` -> `shipped-surface-boundary.md`, `performance.md`, `testing.md`; `agents-plugin-tool/internal/` -> `release-compatibility.md`; `wsdashboard/assets/` and `ai-docs/assets/mockups/` -> `dashboard-style.md`; `frontend/`, `assets/generated/`, `generated_assets.go` -> `frontend-typescript.md`. `config-settings-ui.md` does not apply because no setting is added.
- **File size:** every touched or new source file stays `< 40,960 B` (guard described at `release-compatibility.md:128`). `cards-gallery.js` and `dashboard-gallery.css` are not edited at all.
- **TypeScript rule:** strict ESM under `frontend/src/`; relative imports spell `.ts`; no enums or parameter properties (`erasableSyntaxOnly`, `frontend/tsconfig.json`). Compiled output is never committed except `PLACEHOLDER` (`frontend-typescript.md:77-82`). `gal-launch.js` stays a classic script and is not converted (`frontend-typescript.md:14-17`).
- **Idle budget:** no stage frame work when hidden, invisible, or reduced-motion (`performance.md:45-65`). No `innerHTML` rebuilds on refresh; patch the toggle and reseed buttons by reference (`performance.md:61-63`).
- **Style:** borderless Material tonal surfaces and `--wb-*` tokens only; no new hairlines; pills follow the "Compact Controls & Pills" pattern (`dashboard-style.md:151`).
- **Tests:** event-driven synchronization and CI-aware bounded waits (`testing.md:12-63`); no sleeps. Playwright checks wait on observable state (attribute, GL context count, fetch count).
- **Shipped text:** strings the module emits to the UI are localized keys; no ticket stems or repo paths in them (`shipped-surface-boundary.md:20-38`).
- **`gal-launch.js` contract:** the cards, form and hint DOM and the `{reset, refresh, cards, form, input}` return shape (`gal-launch.js:176-179`) stay unchanged; the scenery controls are additive, and the page's drop hit-testing stays rect-based.

## Prior Art

- `ai-docs/assets/mockups/261204/sky-base-meadow-v4/` (`index.html`, `app.js`, `sky-base.js`, `sky-shaders.js`, `ground-meadow.js`, `ground-neutral.js`, `math-utils.js`): the approved baseline. The port keeps its exports and caps. The exploratory ocean prototypes (`ocean-terrace-volumetric/`, `ocean-terrace-v3-layered/`) stay untouched as references; the wavy ocean was deferred `(12)=a` as too GPU-heavy.
- `board-audit` lazy module: `board_audit_asset.go`, `page_routes.go:262-267`, `pages.go:520,662,763`, `dashboard.tmpl:33`, `cards-toolbar.js:37-48`, `frontend/src/board-audit.ts` (+ `board-audit.test.ts`).
- `generated_assets.go:39-59`: allow-list regex `^[A-Za-z0-9._-]+\.mjs$`, `generatedAsset` / `generatedAssetFrom`, dev root vs embedded.
- `frontend/src/companion-stage/shader-meadow.ts`, `shader-sky.ts` and `companion-scene/tod.ts` (`TOD_ANCHORS`): other sky/meadow work in this repo. Consult for anchors and naming, but do not couple to them (decision 1).
- `testdata/gallery-launch.test.cjs` (vm unit tests of `gal-launch.js`, loads it at `:30-31`, reads the CSS at `:316`) and `testdata/gallery-launch.browser.cjs` (Playwright): extend these for the host.
- `.gal-plus` visibility mechanics: `cards-gallery.js:433-454` (`data-active`, `--gal-off`, `inert`, `aria-hidden`), `dashboard-gallery.css:109-110` (viewport clip, `translateY(--gal-off)`).

## Phases

### Phase 1: Strict TypeScript scenery engine, adapter registry and asset route

- Port the mockup to `frontend/src/scenery/*.ts` (decision 5), preserving the v4.3 shaders and 7 archetypes. Add `GroundAdapter` and `ground-registry.ts` with `"meadow"` registered; `sky-base.ts` imports no ground code (decision 3).
- Add `runtime-blend.ts` (decision 2) and export `applyWeatherState` / `wmoToWeatherState` unchanged in signature from `gallery-scenery.ts`.
- `scenery-host.ts` exposes `mount({ host, t, reduced, onFallback })` returning `{ setActive(bool), reseed(), dispose() }` with the caps, visibility gating and context-loss handling from decision 5.
- Add `gallery_scenery_asset.go`, the `page_routes.go` route, the `pages.go` field and assignment, and the `dashboard.tmpl` attribute, following the `board-audit` shape.
- Verification:
  - `npm run typecheck` and `npm run build` in `agents-plugin-tool/frontend/`; confirm `generated/gallery-scenery.mjs` appears with no `build.mjs` change.
  - Node unit tests (`*.test.ts`, run by `npm test`) for: daily seed from local `YYYYMMDD` is stable within a day and varies across days; each of the 7 archetypes resolves; runtime blend is continuous (no step discontinuity across ToD boundaries and across month boundaries); ground registry register/lookup/duplicate/unknown-id; host lifecycle with a fake GL (zero rAF when hidden, inactive or reduced; one static frame when reduced; `loseContext` on dispose).
  - A tracked Go test reads the module through `generatedAssetFrom` with a temp dev root (`frontend-typescript.md:69-75`, `generated_assets_test.go`) and checks the hashed name, the route, and the `dashboard.tmpl` attribute.
  - File-size check: every new `.ts` file under `frontend/src/scenery/` and `gallery-scenery.ts` is `< 40,960 B`.

### Phase 2: `.gal-plus` host, default-OFF toggle, scrim, i18n and browser verification

- In `gal-launch.js`, add the toggle pill and (when ON) the `🎲 새 하늘` pill below `.gl-cards` inside `.gl-wrap`. Read and write `ws.gallery.scenery.v1`. Create `div.gl-scenery-bg`, `<canvas>` and the observers only when ON. Set `data-scenery` on `host` when active. The cached `import()` follows `cards-toolbar.js:37-48`. Keep `refresh()` free of scenery work.
- In `dashboard-gallery-launch.css`, add the stage layering (`z-index`, `pointer-events:none`, `border-radius: inherit`, drag dim), the scrim for `.gl-card` / `.gl-form` / `.gl-hint` under `[data-scenery]` in Dark and Light, and the pill styles.
- Add the toggle-on, toggle-off and reseed label keys to all 11 `wsi18n` tables next to `wsi18n/tables/*.json:2036-2043` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`). Run `go test ./internal/wsi18n/...` for key-parity checks.
- Extend `testdata/gallery-launch.test.cjs` (default OFF: no `import`, no canvas, no localStorage write; ON persists; failed `import()` leaves fallback) and `testdata/gallery-launch.browser.cjs`.
- Playwright Chromium side-by-side verification (Dark and Light), recording evidence:
  - OFF (default): 0 requests for `gallery-scenery-*.mjs`, 0 WebGL contexts.
  - ON: live WebGL2 canvas; launcher cards legible over bright cloud and dark twilight skies; drag wash visible (`data-bdrag`).
  - `🎲 새 하늘` swaps the seed and the archetype changes.
  - Hidden tab and a non-active gallery page: frames stop (0 FPS); returning resumes.
  - Toggling OFF: canvas removed and context lost (context count back to 0).
  - `prefers-reduced-motion: reduce`: one static frame, no continuous `requestAnimationFrame`.
  - `webglcontextlost` and WebGL2-unavailable: fallback, no uncaught errors.
- Final gates: `go test -race ./internal/wsdashboard/... ./internal/wsi18n/...`, `GOOS=windows go vet ./...` (from `agents-plugin-tool/`), `npm run verify`, and the size check on every touched file (`< 40,960 B`; confirm `cards-gallery.js` and `dashboard-gallery.css` have no diff).
- Result must restate the T0 proof from decision 6 against the actual diff.
