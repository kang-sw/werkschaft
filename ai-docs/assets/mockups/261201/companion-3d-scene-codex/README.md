# A little elsewhere — companion worlds

Entry: `index.html`. Serve the repository root with `python -m http.server 8765` and open the entry path, or open it as a whiteboard bundle. A browser with WebGL2 is required. All rendering is local; no reference photographs, remote fonts, CDN resources, network APIs or persistent browser storage are used.

The Colosseum is the initial scene. Both worlds, their shader programs and their geometry are prepared before the loading screen clears. The auto ride makes a continuous cosine-eased round trip through three levels. Drag to orbit, use the wheel to adjust framing, or choose a camera preset. H toggles the HUD. Escape exits dock mode. Dock mode renders an actual 240 × 280 canvas and enables the companion, restoring the previous companion preference when leaving.

The mock API adapter owns settings, fixtures, validation and local file reading. The renderer and the view only consume its `{ data, error }` envelopes. Controls never perform file I/O. Module resources load once at startup. Local file picking reads the selected avatar once; all other state stays in memory. The authored files are type 5 Git assets under the performance manual's storage classification.

## Rendering

- Two curved Colosseum rings with extruded arched openings, engaged columns, cornice bands, ruined caps, recessed gallery shadows, stepped seating and hypogeum corridors.
- A curved glass elevator with transparent Fresnel reflections, steel rails, grating, floor indicator, anchored guide rails and moving counterweight.
- A 320 × 225 displaced alpine heightfield with six octaves of domain-warped ridged detail, slope-dependent snow, stone strata and depth haze.
- 850 instanced pines, each constructed from eleven irregular bough tiers, plus trunks, sculpted shoreline stones and pale driftwood.
- Fourteen-step raymarched layered clouds, directional silver lining and sun glow; drifting real 3D light particles.
- Multi-octave animated water normals, turquoise absorption, shoreline foam, glints and resolution-budgeted planar reflections with an oblique clipping plane.
- Linear half-float HDR render target, luminance-selected bloom, ACES filmic mapping, restrained grading and film grain. These are shader passes, not CSS filters.
- Original anime bust and desk stand-in, with matched scene lighting. Avatar and desk rendering uses a separate depth layer to prevent intersection with glass or scenery.

VRM files must be self-contained binary files below 80 MiB. Embedded data and buffer views are supported. External resource references are rejected before parsing. VRM 0 and 1 use the runtime loader; the normalizer adapts the model to the companion stage. Textured artists' avatars may require pose and framing refinements beyond the synthetic humanoid integration check.

## Runtime portability

The copied `companion-vrm-runtime.mjs` is vendor output and must be reported separately from authored source. It is intentionally untracked. The import tries the requested bundle-local path, then the supplied four-level fallback, then a five-level fallback: this assigned directory is five levels below the repository root. The final fallback makes a fresh pull work without committing the copied runtime. Whiteboard bundles use the first path.

## Verification

Run `node ai-docs/assets/mockups/261201/companion-3d-scene-codex/verify.mjs` from the repository root for syntax, runtime exports, API contracts, references, URL scan and bundle checks.

Run `node ai-docs/assets/mockups/261201/companion-3d-scene-codex/verify-browser.mjs` for a local headless Chrome WebGL2 smoke test. Set `CHROME_BIN` if Chrome is elsewhere. It starts a local fixture server, confines the temporary browser profile to this folder, then removes it. `--record` writes original screenshots into `visual-verification.md`; this evidence file is never used by the mockup renderer.

The scene is an art-directed reconstruction rather than surveyed geography or a photogrammetric model. The photo compositions informed the turquoise lake, alpine layering, Roman arches and glass-cabin framing. Literal photographic geometry and surface detail remain different. Hardware performance has not been benchmarked; the automated browser uses software WebGL. Hidden tabs stop frame scheduling; reduced-motion mode disables auto ride, parallax and environmental motion.

## Authored files

`index.html`, `styles.css`, `app.js`, `mock-api.js`, `shaders.js`, `scenes.js`, `README.md`, `verify.mjs`, `verify-browser.mjs`, `visual-verification.md`.

Vendor copy, separate: `companion-vrm-runtime.mjs`.

Browser environment note: all scene/control/VRM assertions passed in the recorded run. The automatic Chrome-profile cleanup intermittently exits with a Windows EPERM file lock after browser shutdown. The leftover profile was removed separately before the final folder verification.
