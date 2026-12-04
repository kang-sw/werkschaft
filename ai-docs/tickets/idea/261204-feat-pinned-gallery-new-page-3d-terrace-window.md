---
title: "고정 갤러리 새 페이지 전면 3D 테라스 창문 (날씨·계절 배경 셰이더 후속)"
related:
  261203-feat-companion-weather-season-backdrop: prerequisite — shared companion-scene HDR weather, season, sunrise/sunset, cloud cover, and precipitation inputs
  261204-feat-pinned-gallery-new-panel-and-3-section-rail: sibling — shares the .gal-plus quick-launch surface; terrace background layer must stay decoupled from launcher card DOM
  261123-bug-ws-dashboard-webview-idle-cpu: constraint — idle CPU/GPU budget and 0-FPS invisible/idle frame-free discipline
---

# Pinned Gallery New Page Full-Height 3D Terrace Window (Weather Backdrop Follow-Up)

## Background

When a user opens the trailing `+` ("New Page") slot in the Pinned Gallery (`#bgal > .gal-viewport > .gal-plus`), Werkschaft renders a tall, full-height empty pane containing only the centered quick-launch cards (`새 터미널`, `새 파일 탐색기`, `새 웹 카드`). Because this pane occupies a large vertical canvas whenever no pinned card is active, turning it into a calm, interactive **full-height panoramic 3D terrace window** — reflecting the user's real local time-of-day, sunrise/sunset, season, cloud cover, and subtle weather — makes the empty workspace feel alive without cluttering active work.

An exploratory low-cost 1-pass 2D procedural WebGL2 + DOM balustrade prototype ([ai-docs/assets/mockups/261204/new-page-3d-window/index.html](../../../assets/mockups/261204/new-page-3d-window/index.html)) validated the `.gal-plus` full-height framing, translucent card overlay readability, and immediate `0 FPS` sleep when switching gallery pages, while also confirming that a flat 2D fragment shader lacks genuine 3D architectural depth. Because `261203-feat-companion-weather-season-backdrop` already plans to bring local sunrise/sunset, season, cloud cover, and subtle precipitation into the shared Three.js `companion-scene/` HDR engine, this follow-up idea builds on that shared weather/scene layer rather than introducing a second disconnected shader stack.

## Decisions

- **Weather-backdrop follow-up over standalone 2D wallpaper (`(02)=a`):** Position the Pinned Gallery `+` 3D terrace window as a follow-up to `261203-feat-companion-weather-season-backdrop`, reusing the shared Three.js `companion-scene` runtime and its weather/season/time-of-day state rather than shipping a separate flat 2D procedural wallpaper.
  - *Rejected:* Shipping the standalone 1-pass 2D procedural shader from the exploratory mockup as the final feature (feels like an animated 2D wallpaper rather than a 3D architectural terrace, and duplicates sky/ToD/weather logic).
- **Defer real-time wavy ocean; pivot next scenery to meadow, mountains, calm cloud-reflecting lake, and birds (`(12)=a`, 2026-12-04):** Full real-time crashing/wavy ocean (`ocean.js`) is too GPU-heavy for a low-load corporate-iGPU background window (distance LOD reduced sea cost by only −21% to −27% vs v2, short of the −35% to −45% target). Keep the v1–v3 ocean prototypes verbatim as references, retain the validated ultra-low-load v3 4-layer 2D cloud pipeline (with optional anime/photorealistic runtime switching), and direct future scenic exploration toward **meadow/grassland + distant mountain range + calm lake reflecting the baked clouds + flock of birds**, reusing the baked 2D cloud layers for calm lake reflection instead of heavy real-time ocean wave raymarching.

## Constraints

- **Corporate iGPU & frame-free idle budget (`ai-docs/manuals/performance.md`, `261123-bug-ws-dashboard-webview-idle-cpu`):** Target users include integrated-GPU corporate laptops. Active rendering must stay lightweight (e.g., 1–2 forward passes, DPR capped around `1.0–1.25`, no heavy 12–16 pass bloom/cascade-shadow post-FX stack on the large gallery canvas). When `.gal-plus` slides off-screen (`--gal-off` / `inert` in `cards-gallery.js`), the document is hidden (`visibilitychange`), `prefers-reduced-motion` is enabled, or the user disables the feature in Settings, draw cost must drop to strictly `0 FPS`.
- **WebGL context discipline:** A normal dashboard document already hosts up to 2 WebGL contexts (VRM companion pet + rail scenic stage bay). Any `.gal-plus` 3D canvas must lazy-mount only when visible, handle `webglcontextlost`/`webglcontextrestored`, and avoid leaking contexts across gallery updates.
- **Decoupled from `.gal-plus` launcher DOM (`261204-feat-pinned-gallery-new-panel-and-3-section-rail`):** The terrace background layer must sit independently behind `.gl-wrap` / `.gl-cards` so future launcher card additions and drag-drop states (`data-bdrag`) remain unaffected.
- **Opt-in / disable toggle & T0 config:** Any new settings key must remain T0-compatible and allow turning the window off at zero cost.

## Prototype Findings (v1–v3, 2026-12-04)

### Preserved Prototype References

Keep these prototype references verbatim (never delete):

- **v1:** `ai-docs/assets/mockups/261204/ocean-terrace-volumetric/` (`f0aa9498645b8c126f3bd66df8491405dfcc5b56`)
- **v2:** `ai-docs/assets/mockups/261204/ocean-terrace-volumetric/` (`ed84a9c8664e8c2384dd9784a33d89c1d806028e`)
- **v3:** `ai-docs/assets/mockups/261204/ocean-terrace-v3-layered/` (`67784b93bf1983f86c5488bdf63c3ef9bf01607d`)

### v3 Layered Cloud Findings (Validated, Ultra-Low Load)

- **4-layer 2D alpha UV-sweep + shadow map:** `L0` cirrus `1024x256` (200°), `L1` hero cumulonimbus `2048x512` (180°), `L2` mid bank `2048x512` (165°), `L3` near puffs `1024x256` (150°), plus a 256² RGB shadow map. Non-harmonic periods prevent layer alignment, with seamless `u=0/1` wrap and rear seam blend.
- **Runtime sky pixel cost & morph budget:** Only 4 `textureLod` fetches (up to 8 at the rear wrap seam) plus ~15 ALU and zero raymarching. UV sweep is uniform-only (`uLayerShift`, 0 bake cost). Low-tick in-place morph is `off` at 0 px/f, `slow` at 2,731 px/f avg (1 128×64 tile per 3 frames), and `normal` at 8,192 px/f.
- **4-channel baked lighting:** `R` (self-shadow Beer-Lambert + powder + form), `G` (height/ambient), `B` (thin-edge rim), and `A` (opacity + haze) support live sun-angle silver-lining and phase response without rebaking (a 3° sun azimuth shift produces 0 px rebake and 82% live pixel change).
- **Verification (`w5090`):** Agent 1 37/37 checks PASS; Agent 2 E2E 0 console/page/GL errors; Page 1 and hidden tab `SLEEP 0 FPS`; 2.1 Mpx pixel budget and DPR ≤ 1.25 enforced.
- **Anime <-> Photorealistic Runtime Switching:** No architectural change needed. No stepped cel quantization exists in the cloud path; palette, silver-lining, and `oGrade` shoulder changes switch tone in 0 ms (uniforms only). Exposing 3–4 baker uniforms (higher gradient-fBM `wisp` erosion, lower `dome()` billow rounding, weaker form term / stronger multi-scattering, softer B-channel rim) switches full cloud morphology via the existing 328-tile burst pipeline (~28 frames ≈ 0.45s at 60 FPS with a 0.3s cross-fade).

### Ocean GPU Load Bottleneck (Why Real-Time Wavy Ocean Is Deferred)

- `ocean.js` dominates GPU workload over `clouds.js`: per-ray wave intersection (≤6 bands × 2–4 steps) + ≤14 swell bands (~3 transcendentals each) + 3 ripple octaves + glints + shadow/sky fetches.
- Distance LOD cut sea cost by only −21% to −27% vs v2 (GPU-fence measured on `w5090`, short of the −35% to −45% target) because ~70% of sea pixels lie within the 90m near-field where waves must remain detailed, and ~15% of the remaining cost is the sky reflection fetch.
- **Owner conclusion `(12)=a` (2026-12-04):** Full real-time crashing/wavy ocean is too heavy for a low-load corporate-iGPU background window. Keep v1–v3 ocean prototypes verbatim as references.

### Next Scenery Direction (Owner `(12)=a`)

- Future scenic exploration should pair the proven ultra-light v3 layered 2D clouds (with optional anime/photorealistic style switching) with a much lighter panoramic composition: **meadow/grassland + distant mountain range + calm lake reflecting the baked clouds + flock of birds** — reusing the baked 2D cloud layers for calm lake reflection instead of heavy real-time ocean wave raymarching.

## Candidate Architecture (Unsettled — To Settle When Moving to `todo/`)

These technical directions emerged during brainstorming and remain open proposals until promoted to `todo/`:

1. **Full-height 3D Terrace + Off-Axis Frustum ("Portal Window") Projection:**
   - Render real low-poly / instanced 3D foreground terrace geometry (deck floor, balustrade, glass door jambs/pillars) plus distant landscape/skyline using a lightweight 1–2 pass forward Three.js pipeline (skipping heavy multi-pass bloom and dual shadow cascades).
   - Treat the gallery pane as a physical window plane and shift an off-axis camera frustum with pointer position so foreground columns/railings and distant scenery exhibit genuine 3D perspective parallax.
2. **Time-Sliced Volumetric Sky Baking & Continuous Cloud Shadow Map (`R8`):**
   - Instead of per-frame volumetric raymarching or single-shot multi-hundred-ms background draws (which stall the shared GPU queue / risk Windows TDR), bake a `512×256` volumetric cloud sky dome (or 2 altitude layers) across **16–32 scissor tiles** (~1 ms/frame) inside the same WebGL context into `Prev`/`Next` textures, then smoothly UV-shift and cross-fade over 10–30 seconds.
   - Simultaneously bake a low-resolution (`256×256` single-channel `R8`) continuous optical-depth **cloud transmittance shadow map** projected along the sun vector. Sample it once in the terrace floor/railing/terrain shader so soft cloud shadows drift naturally across the terrace in sync with `261203-feat-companion-weather-season-backdrop` cloud cover and sun elevation.
   - For coastal/water presets, reflect the baked sky dome with dual scrolling wave normal maps and multiply by the cloud shadow map in a single lightweight pass rather than a live mirror render pass.
3. **Open Questions for Future Settlement:**
   - Whether `.gal-plus` shares a dedicated `window-lite` preset of existing `companion-scene` worlds (`colosseum`/`moraine`) or adds a terrace-specific 3D foreground stage.
   - Whether `.gal-plus` WebGL context is disposed on page-leave vs kept paused at `0 FPS`.
   - Launcher card overlay treatment (`translucent tint` without `backdrop-filter` vs subtle blur) and dashed drop border visibility (drag-only vs always).
   - Default enabled/disabled posture and T0 settings key naming under `dashboard.*`.

## Phases

### Phase 1: Full-Height 3D Terrace Window Host & Shared Weather-Linked Scene Integration

- Introduce a decoupled `.gal-plus` background stage host gated by `IntersectionObserver`, `visibilitychange`, `prefers-reduced-motion`, and a T0 setting toggle (`0 FPS` when hidden or disabled).
- Integrate a lightweight forward 3D terrace preset (reusing `companion-scene` + weather/season/ToD signals from `261203-feat-companion-weather-season-backdrop`), including off-axis window parallax and (if settled) time-sliced volumetric sky + `R8` cloud shadow projection.
- Verify frame budget, idle `0 FPS` quiescence, WebGL context-loss recovery, and `.gl-card` readability/drag-drop compatibility via Playwright browser checks.
