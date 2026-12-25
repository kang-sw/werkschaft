---
title: 풍경 월드 엔진 뼈대 (자동)
parent: 261225-epic-scenery-world-engine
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
- GPU acceleration must attach later without structural change, so the seam exists from this skeleton ((85)=a, hard constraint). Owner: "네, GPU 붙일 때 "구조를 바꾸지 않고" 이거 강한 제약으로- 즉 room은 지금부터 뚫어놓아주세요."
- Build: no committed `.wasm`; `Cargo.lock` is committed ((91)=b). Rust is mandatory at every frontend builder and a build without it fails ((93)=a).
  Rejected: committing the built `.wasm` with a source-hash stamp ((91) option a); optional local Rust with a stub fallback ((93) option b).
- Toolchain: `rust-toolchain.toml` pinned to `1.95.0` with target `wasm32-unknown-unknown` and a minimal profile; `rust-version` in `Cargo.toml` ((95)=ok).
- Browser storage, if the skeleton stores anything, is T0: versioned DB and key names, forward-tolerant parsing, bounded cache with eviction ((92)=ok).

## Constraints

- Budgets ((84)=b, (85)=a, (89)=a, (28), (83) item 6): first screen about 10 s and full generation within 3 min at full CPU load; memory 150 MiB best-effort and 200 MiB hard cap including generation-time memory, with the worker count adapting to stay inside it; rendering at portrait 351x558, headless, DPR 1, wall median <= 1.3 ms on the direct/pan path with main triangles < 240k; engine code chunk about 2 MiB. The skeleton measures and reports each of these for what it generates.
- Hand-curated grounds stay pixel-identical; the shared sky shader modules are not edited ((79), (86)).
- Crate placement (Main): under `agents-plugin-tool/`, no `.go` files inside the crate, its own `target/` ignore, outside the Go package walk, and clear of the code-index Rust path.
- `agents-plugin-tool/frontend/build.mjs` is the single entry every frontend builder runs (`scripts/dev.py`, `scripts/dev_lib/build.py`, `agents-plugin-tool/scripts/build-release-assets.sh`, CI prep, canary), so the engine build must be reachable from it. GHA workflow toolchain steps are out of scope here (epic child 11).
- `gallery-scenery.mjs` and `companion-stage-window.mjs` under `agents-plugin-tool/internal/wsdashboard/assets/generated/` are being untracked on develop ((94)=a); never commit them on this branch.
- Cosmetic feature: compatibility tier at most T1; it must not be able to crash the daemon or corrupt core stores.
- Matching manuals: `frontend-authoring.md`, `live-ui-workflow.md`, `dashboard-style.md`, `performance.md`, `testing.md`; `release-compatibility.md` if any `agents-plugin-tool/internal/` Go file changes.
- Captures go under `ai-docs/assets/captures/261225/world-engine/` (untracked; never commit).

## Phases

### Phase 1: Date seed to '자동' terrain on screen

Goals:
- A Rust crate under `agents-plugin-tool/` builds to WASM with the pinned toolchain from the frontend build, and the WASM is inlined into the scenery worker bundle.
- The default world seed plus the local date deterministically choose a location; background workers generate the cube-sphere globe and the terrain tiles around that location; the `자동` ground draws them with the existing sky.
- Generation stages run through a backend interface whose only implementation today is the CPU/WASM backend; stage callers do not depend on which backend runs them.

Verification:
- Determinism: fixed seeds produce pinned terrain hashes in Rust tests and through the built WASM in a JS test; repeated runs match byte for byte.
- GPU seam: a test runs the same stage pipeline through a second (test) backend without changing the stage callers.
- Build: the frontend build fails with a clear message when Rust or the wasm32 target is missing.
- The ten hand-curated grounds are byte-identical in captures at 826x480 clear midday before and after.
- Budgets measured and reported: first-screen time, full generation time, peak memory including workers, render ms and main triangle count, code chunk size.
- All scenery tests, typecheck, frontend build, and `node --check` of the built bundle pass.
- Portrait and landscape captures of `자동` for the Owner check.
