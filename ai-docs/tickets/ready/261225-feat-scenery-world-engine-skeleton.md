---
title: 풍경 월드 엔진 뼈대 (자동)
parent: 261225-epic-scenery-world-engine
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: cc27e1c556c81075
sage-review-design-reviewed: cc27e1c556c81075
---
# Scenery world engine skeleton ('자동' ground, thin vertical slice)

## Background

First child of epic `261225-epic-scenery-world-engine`. A thin vertical slice proves the whole pipeline end to end before stage work fans out in parallel: date seed -> Rust terrain generation on a cube-sphere globe -> WASM in background workers -> a new `자동` entry in the gallery scene picker that draws the result with the existing sky. It also opens the generation-stage backend seam that a later GPU backend plugs into without structural change, and wires Rust into the frontend build for every builder.

## Decisions

Confirmed by the Owner on whiteboard topic `scenery-daily-procedural` (2026-12-25 KST); the epic's Cross-Child Decisions carry the full text and verbatim notes.

- `자동` is a new entry in the scene picker; the hand-curated grounds stay unchanged ((79)=a).
- One fixed world whose location changes daily ((80)=a). In this skeleton the world is the default world and the location comes from the local date only; `새 세계` / `새 위치`, travel, persistence, and next-day pre-generation belong to later children ((82)=a; epic child 5).
- Rust compiled to WASM, run in background workers ((81)=b). Several workers split the work by region and exchange tile-sized transferable buffers; no `SharedArrayBuffer` and no page header changes ((83) items 1 and 7).
- The WASM is inlined in the scenery worker bundle; no new serving route; Rust source lives under `agents-plugin-tool/` ((83) item 2).
- Determinism: integer RNG and self-implemented math functions; the same date gives the same terrain on every device ((83) item 3).
- Cube-sphere planet with per-face quadtree tiles; tile content depends only on `(world seed, tile position)`; the skeleton reuses the current sky ((87)=ok).
- GPU acceleration must attach later without structural change, so the seam exists from this skeleton ((85)=a, hard constraint). Owner: "네, GPU 붙일 때 "구조를 바꾸지 않고" 이거 강한 제약으로- 즉 room은 지금부터 뚫어놔주세요."
- Build: no committed `.wasm`; `Cargo.lock` is committed ((91)=b). Rust is mandatory at every frontend builder and a build without it fails ((93)=a).
  Rejected: committing the built `.wasm` with a source-hash stamp ((91) option a); optional local Rust with a stub fallback ((93) option b).
- Toolchain: `rust-toolchain.toml` pinned to `1.95.0` with target `wasm32-unknown-unknown` and a minimal profile; `rust-version` in `Cargo.toml` ((95)=ok).
- Browser storage, if the skeleton stores anything, is T0: versioned DB and key names, forward-tolerant parsing, bounded cache with eviction ((92)=ok).
- (96) The Rust/wasm32 preflight guards the default dashboard build only; `node build.mjs --target=site` (used by `.github/workflows/pages.yml`) keeps building without Rust, because that target bundles only `src/remote-chat.ts` and does not load the `worker-source:` plugin (`agents-plugin-tool/frontend/build.mjs#L261-L275`), and the pages builder is not in the (93) builder list.
  Rejected: requiring Rust for `--target=site` too (no engine code is built there).
- (97) GPU seam shape, so a WebGPU/WebGL compute backend fits later without restructuring ((85)): the generation-stage backend interface is defined at the TypeScript orchestration level, not inside the crate; its stage calls are async; stages exchange tile-sized transferable buffers only (world seed, tile key and parent buffers in; typed arrays out), never WASM memory pointers or Rust types. The CPU/WASM backend is one implementation behind it. The seam test's second backend is a non-WASM JS implementation; the test checks that the stage callers and pipeline run unchanged and produce well-formed tiles, and does not pin hashes across backends (cross-backend precision is settled by the GPU child, epic child 10).
  Rejected: a Rust trait inside the WASM pipeline as the seam (a JS-side async GPU backend could not plug into it); pinning identical hashes across backends (commits the GPU child to bit-exact float output).
- (98) The WASM binary is bundled exactly once, inside the generation-worker source string; the `자동` ground reaches it through the existing init path instead of importing it, so neither the main-thread registry copy (`scenery-renderer.ts` imports `defaultGroundRegistry`) nor the render-worker IIFE string carries another copy. The inner `esbuild.build` of the `worker-source:` plugin (`agents-plugin-tool/frontend/build.mjs`, today without plugins or loaders) is extended only as far as that layout needs.
  Rejected: importing the WASM from the ground module registered in `createDefaultGroundRegistry()` (two or three base64 copies against the ~2 MiB budget).
- (99) Memory: the skeleton implements the adaptive worker count ((89)=a) by self-accounting (each worker's WASM `memory.buffer.byteLength` plus in-flight tile buffers), because `performance.measureUserAgentSpecificMemory` needs `crossOriginIsolated` (COOP/COEP), which (83) items 1 and 7 exclude. The reported peak memory including workers comes from the headless harness through CDP per target or process.
  Rejected: the browser memory API (needs header changes); report-only memory without runtime adaptation (contradicts the (89)=a constraint).
- (100) A stale bundle without the new ground (for example a Rust-less launcher build, which keeps the previous `assets/generated/` after `Stage fallback`) must not break the picker. The primary guard lives in the always-current static dashboard JS that hands `groundId` to the loaded module, at both call sites (`gal-launch.js` `groundId:state.groundId`, `dashboard-scenery-shell.js` `groundId:p.groundId`): when the loaded module's exported `defaultGroundRegistry` (`frontend/src/gallery-scenery.ts` exports it today) lacks the id, the picker default is used instead. A second layer in the renderer (`scenery-renderer.ts`, where `groundId` defaults to `DEFAULT_GROUND_ID`) also falls back for an unknown id; `registry.create` keeps throwing `Unknown ground id` (pinned by `ground-registry.test.ts`). The new id is appended to the end of `SCENERY_GROUNDS`, since index 0 is the picker default.
  Rejected: a fallback only inside the bundle or inside `registry.create` (a stale bundle does not contain it); relying on the launcher note alone.
- (101) Harness rules: before/after ground captures freeze time through the main-thread `now`/`raf`/`isIdle` hooks in `scenery-mount.ts` and use fixed clear-midday weather, so animated grounds compare byte for byte; the JS determinism test through the built WASM fails, never skips, when the cargo artifact is missing.
  Rejected: skipping the JS WASM test without the artifact (CI is `pull_request`-only, so a skip would hide a broken build on the art branch).

## Constraints

- Budgets ((84)=b, (85)=a, (89)=a, (28), (83) item 6): first screen about 10 s and full generation within 3 min at full CPU load; memory 150 MiB best-effort and 200 MiB hard cap including generation-time memory, with the worker count adapting to stay inside it; rendering at portrait 351x558, headless, DPR 1, wall median <= 1.3 ms on the direct/pan path with main triangles < 240k; engine code chunk about 2 MiB. In the skeleton the 200 MiB hard cap and the render bar are pass/fail; the other figures are measured and reported (Phase 1 Verification).
- Hand-curated grounds stay pixel-identical; the shared sky shader modules are not edited ((79), (86)).
- Crate placement (Main): under `agents-plugin-tool/`, no `.go` files inside the crate, its own `target/` ignore, outside the Go package walk, and clear of the code-index Rust path. The only existing crate is `agents-plugin-tool/desktop/native/speech` (`Cargo.toml` `rust-version = "1.95"`, standalone `[workspace]`, own `.gitignore` `/target/`); the root `.gitignore` has no `target` entry, and no `rust-toolchain.toml` exists in the repository yet.
- `agents-plugin-tool/frontend/build.mjs` is the single entry every frontend builder runs, so the engine build must be reachable from it. Callers: `scripts/dev.py` via `scripts/dev_lib/build.py` (`#L95`, `#L142-L143`); `agents-plugin-tool/scripts/build-release-assets.sh#L26` (also the `ws-mcp-release.yml#L328-L332` path); `.github/workflows/ws-mcp-ci.yml#L226` (`prep` job); `.github/workflows/ws-canary.yml#L352`; the wsflow launcher's local devenv runtime build (`agents-plugin-wsflow/bin/ws-mcp-launcher.py#L718-L725`, which logs a frontend build failure as `Stage fallback` and still runs `go build`). `.github/workflows/pages.yml#L127` runs only `--target=site` (see (96)). GHA workflow toolchain steps are out of scope here (epic child 11); today only the `desktop` job installs Rust (`ws-mcp-ci.yml#L638-L639`), so the `prep`, canary and release builds have no Rust until child 11 lands.
- `gallery-scenery.mjs` and `companion-stage-window.mjs` under `agents-plugin-tool/internal/wsdashboard/assets/generated/` are being untracked on develop ((94)=a); never commit them on this branch. This supersedes the earlier practice of committing rebuilt tracked bundles (46f6666da6, 58992d8f71); leave the dirty copies in the worktree as they are.
- Cosmetic feature: compatibility tier at most T1; it must not be able to crash the daemon or corrupt core stores.
- Picker facts: the scene picker list is `SCENERY_GROUNDS` in `agents-plugin-tool/internal/wsdashboard/assets/gal-launch-helpers.js` (nine ids; `neutral` is registry-only), labels live in `SCENERY_TEXT` (ko/en, keys `js.pins.launch.scenery.ground.<id>`), the selection persists under `ws.gallery.sceneryGround.v1`, and `testdata/gallery-launch.test.cjs` pins the list and labels. Ground ids registered through `GroundRegistry.register` must match `^[a-z][a-z0-9-]*$`, so `자동` is the label of an ASCII ground id. The ten registry grounds are in `createDefaultGroundRegistry()` (`frontend/src/scenery/ground-registry.ts`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Captures go under `ai-docs/assets/captures/261225/world-engine/` (untracked; never commit).

## Prior Decisions

- 261202-feat-ws-companion-sandbox-state-machine-and-optimize-skill (2026-12-02, commit 0c6ac6db): "Worker is CLASSIC, bootstrap bundled as IIFE: headless Chromium probe showed a module Worker (blob: or data:) fails to start from the opaque-origin, CSP-sandboxed bridge" — bearing: constrains
- 46f6666da6 (2026-12-23, commit): "Commit final rebuilt companion-stage-window.mjs and gallery-scenery.mjs after the 7-way scenery overhaul and Pass 2 final bundle sync." — bearing: constrains (superseded by (94)=a)
- 58992d8f71 (2026-12-24, commit): "Rejected reverting the two tracked bundles with git checkout because doing so would leave stale pre-split sky-base.ts code in git and dirty the working tree on every subsequent frontend build." — bearing: constrains (superseded by (94)=a)
- 40027495e8 (2026-12-23, commit): "The generated bundle gallery-scenery.mjs is left out of this commit at the lead's request, so it must be rebuilt after merging." — bearing: supports
- 261224-refactor-split-frontend-ts-wave2-batch3a (2026-12-24, commit 26d0abac41): "Governing constraints: mechanical split of sky-base.ts into two cohesive acyclic modules <= 30,720 B each, LF-only (CR=0), zero behavioral change" — bearing: constrains
- 261224-refactor-split-frontend-ts-wave2-batch1 (2026-12-24, commit 7ce90fd8b8): "Kept bandAltitude and all terrain heightfield, mesh, mirror, and palette logic untouched in ground-meadow-terrain.ts." — bearing: supports
- e9621a7153 (2026-12-25, commit): "Owner settled (79)-(87),(89) on whiteboard topic scenery-daily-procedural 2026-12-25; epic records them verbatim-faithfully as the design record for the '자동' procedural ground." — bearing: supports
- 335cf868f2 (2026-12-25, commit): "(90)=ok and (91)=b (commit Cargo.lock, no committed .wasm) answered 2026-12-25 20:33 KST." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | new crate under agents-plugin-tool/; frontend/build.mjs; frontend/src/scenery/ground-registry.ts and new scenery modules; internal/wsdashboard/assets/gal-launch-helpers.js, gal-launch.js and dashboard-scenery-shell.js; internal/wsdashboard/testdata/gallery-launch.test.cjs |
| scope.surface | cross-module | Rust crate + esbuild build.mjs + scenery TS runtime/workers + dashboard picker JS |
| scope.new_public_symbol | yes | new ground id in createDefaultGroundRegistry and SCENERY_GROUNDS; new picker label in SCENERY_TEXT; new value under ws.gallery.sceneryGround.v1 |
| scope.new_type_contract | yes | generation-stage backend interface; worker tile-buffer messages beside frontend/src/scenery/worker-protocol.ts |
| scope.test_surface | new-files | Rust determinism tests, JS WASM hash test and second-backend seam test are new; existing gallery-launch.test.cjs pins SCENERY_GROUNDS and labels; scenery node tests under frontend/src/scenery/*.test.ts |
| complexity.reuse_points | confirmed | GroundAdapter and GroundAdapterFactory in frontend/src/scenery/types.ts; GroundRegistry.register and AsyncGroundAdapterFactory in ground-registry.ts; worker-source: plugin in build.mjs#L146-L178; startBlobWorker in lib/offscreen-worker.ts via scenery-worker-proxy.ts |
| complexity.side_effect_risk | high | mandatory Rust gate in build.mjs reaches every builder (dev_lib/build.py#L95 and #L142-L143, build-release-assets.sh#L26, ws-mcp-ci.yml#L226 prep, ws-canary.yml#L352, ws-mcp-launcher.py#L718-L725) while only the ws-mcp-ci desktop job installs Rust (#L638-L639); WASM inlined into gallery-scenery.mjs which is go:embed-ed via generated_assets.go |
| risk.correctness | moderate | cross-device determinism needs integer RNG and own math; cube-sphere tile addressing and multi-worker region split must reproduce byte-identical hashes |
| risk.fit | moderate | first Rust-to-WASM build step in the frontend pipeline; Main crate-placement rule cites a code-index Rust path that no Go source in agents-plugin-tool references (empty search for rs/rust language handling, no tree-sitter in go.mod) |
| risk.test | moderate | no existing harness for 826x480 clear-midday captures or the 1.3 ms wall-median bar (empty search in scripts/ and build.mjs); triangle counts at 351x558 exist only inside per-ground node tests such as ground-alhambra.test.ts#L165-L170; no chunk-size check in build.mjs |
| risk.security_or_contract | moderate | picker storage key ws.gallery.sceneryGround.v1 gains a value older builds do not know; WASM compiles inside a blob classic worker whose host CSP is not traced for the gallery page (session pages set only frame-src and frame-ancestors in page_history_routes.go#L286-L291); T0 browser storage per (92) |

## Phases

### Phase 1: Date seed to '자동' terrain on screen

Goals:
- A Rust crate under `agents-plugin-tool/` builds to WASM with the pinned toolchain from the frontend build, and the WASM is inlined into the scenery worker bundle.
- The default world seed plus the local date deterministically choose a location; background workers generate the cube-sphere globe and the terrain tiles around that location; the `자동` ground draws them with the existing sky.
- Generation stages run through a backend interface whose only implementation today is the CPU/WASM backend; stage callers do not depend on which backend runs them. The interface shape follows (97).
- The WASM is bundled once (98); the worker count adapts to the memory cap by self-accounting (99); an unknown ground id falls back to the default ground (100).

Verification:
- Determinism: fixed seeds produce pinned terrain hashes in Rust tests and through the built WASM in a JS test that fails when the artifact is missing (101); repeated runs match byte for byte.
- GPU seam: a test runs the same stage pipeline through a second, non-WASM JS test backend without changing the stage callers (97); no cross-backend hash pin.
- Bundle: the built `gallery-scenery.mjs` contains the WASM exactly once (98).
- Fallback: the static-JS guard, given a loaded module whose registry lacks the selected id (the stale-bundle case), passes the picker default at both call sites; the renderer layer maps an unknown id to `DEFAULT_GROUND_ID`; the existing `registry.create` throw test stays (100).
- Build: the frontend build fails with a clear message when Rust or the wasm32 target is missing.
- The ten hand-curated registry grounds (`createDefaultGroundRegistry()`: the nine picker grounds plus registry-only `neutral`) are byte-identical in captures at 826x480 clear midday before and after, with time frozen per (101).
- Hard limits hold already in the skeleton: peak memory including workers <= 200 MiB ((84)=b, (89)=a) and the render bar - portrait 351x558, headless, DPR 1, wall median <= 1.3 ms on the direct/pan path, main triangles < 240k ((28)). First-screen time, full generation time, the 150 MiB best-effort figure, and code chunk size are measured and reported in this phase's `### Result`, with any miss explained; the epic's Completion Criteria hold their final pass bar. The new render harness records host, headless mode and renderer (GPU or software), warm-up and sample count, and measures render ms in the steady state after the first-screen tiles are on screen (generation-time worker load excluded); the 200 MiB peak covers the whole generation window.
- All scenery tests, typecheck, frontend build, and `node --check` of the built bundle pass.
- Portrait and landscape captures of `자동` for the Owner check.
