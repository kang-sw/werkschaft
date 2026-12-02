# Werkschaft Companion 3D Scene Look-Dev Prototype

Standalone, zero-external-network Three.js (`0.187.0`) + custom GLSL WebGL2 look-dev prototype for the Werkschaft bottom-left 3D companion stage, inspired by Makoto Shinkai theatrical anime lighting and two real-world reference scenes.

## Files

- `index.html` — Entry HTML document with dark Werkschaft tonal HUD chrome, wide vs `240×280` docked rail slot switcher, elevator transport controls, and `.vrm` drag-and-drop overlay.
- `styles.css` — Borderless Material dark tonal surface styling (`#111216` / `#141518` / `#1e2024` / `#2b2d32`, translucent HUD glass pills, tabular numeric telemetry).
- `postfx.mjs` — Pure Three.js WebGL2 HDR (`HalfFloatType` with `UnsignedByteType` fallback) multi-pass Kawase/tent soft bloom + screen-space solar corona & anamorphic lens streak + live `포토리얼 ↔ 극장판 애니` filmic color grading composite pass.
- `scene-moraine.mjs` — **Scene 1: Moraine Lake Alpine Outlook** — Valley of the Ten Peaks displaced granite/strata snowfields, Shinkai backlit cumulus sky dome, animated glacial turquoise water with reflections & star sparkles, 500+ wind-swaying instanced conifers + foreground spruce pair + two cove canoes, sculpted granite boulders with turquoise lake bounce light, and sunlit pollen motes.
- `scene-colosseum.mjs` — **Scene 2: Colosseum Panoramic Glass Elevator** — 3-sided panoramic glass cabin, hammered wave-rippled mirror stainless-steel ceiling, brushed steel handrails (procedural brushed texture + PMREM reflections), live-updating LED floor/altitude column (`L1 ARENA` → `L4 ATTICO`, `0.0m → 24.0m`), smooth S-curve vertical ascent/descent cinematic with physical micro-sway, scrolling stone shaft & steel guide rails, multi-tiered instanced Colosseum amphitheater with hypogeum, umbrella pines, tiny strolling visitors, and volumetric sun god-rays.
- `avatar-stage.mjs` — Camera-locked companion bust foreground pass (stylized cel-shaded anime stand-in + open aluminum Werkschaft laptop) plus real local `.vrm` file loading (`GLTFLoader` + `VRMLoaderPlugin`) with bust framing normalization and live scene lighting sync.
- `app.mjs` — WebGL2 renderer orchestration, zero-allocation animation loop, mouse parallax + click-drag orbit, viewport layout switching, and VRM drag-and-drop controller.
- `companion-vrm-runtime.mjs` — Vendored local copy of `agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs` (kept untracked in git, matching the local mockup vendor convention).

## Controls

- **Scene Switcher:** `1. 모레인 호수 알파인` ↔ `2. 콜로세움 유리 엘리베이터` (default).
- **Framing Switcher:** `와이드 시네마틱` ↔ `좌하단 슬롯 (240×280)` (shows live Werkschaft rail docking).
- **Look-Dev Drawer:** Time-of-day (`정오 청명` / `골든아워` / `황혼 매직`), `포토리얼 ↔ 극장판 애니` style balance slider, bloom intensity slider, mouse parallax toggle, and camera reset.
- **Elevator Controls (Scene 2):** `↑ 상승`, `↓ 하강`, `일시정지 / 자동왕복`, and direct `0m–24m` altitude scrubber.
- **Companion & VRM:** Toggle `아바타 + 노트북` or load any local `.vrm` via button or drag-and-drop onto the canvas.
- **Camera:** Move mouse for smooth 3D parallax, click-drag to look around, double-click to reset.
