---
title: 풍경 월드 생성 엔진 (자동)
sage-review-design: required
---
# Epic: Scenery world engine ('자동' procedural ground)

## Scope

Add a procedural world engine to the gallery scenery as a new `자동` entry in the scene picker, next to the hand-curated grounds. One fixed world per device; every day the device travels to a new location inside it. Generation runs in Rust compiled to WASM inside background workers. The world is a cube-sphere planet streamed as per-face quadtree tiles; rivers and watersheds are computed coarsely at globe scale and followed by detail tiles; settlements are placed by WFC inside a tile. Results are cached in browser storage and tomorrow's location is pre-generated today. A physical, altitude-aware sky applies to `자동` only.

Authority: Owner decisions (79)-(95) on whiteboard topic `scenery-daily-procedural` (2026-12-25 KST); panels p61 world-engine, p63 compute-budget, p64 atmosphere, p65 travel-gesture, p62 opt-lessons.

## Non-Scope

- Any change to the hand-curated grounds (`meadow`, `neutral`, `pasture`, `gyeonghoeru`, `alps`, `thaw`, `granada`, `namsan`, `alhambra`, `gwangalli`) or to the shared sky shader modules they render with.
- `SharedArrayBuffer`, COOP/COEP, or any page security-header change.
- A dedicated `.wasm` serving route (a separate decision, only if the inlined size becomes a problem).
- The GPU generation backend itself in the first pass (the seam is in scope from the skeleton; the backend is a later child).
- Moving worlds between devices (worlds persist per device per (82)).

## Child Tickets

Planned; stems are minted at creation and checked unique against `develop` via `tickets.query`.

1. Skeleton (first, alone): date seed -> Rust cube-sphere globe/terrain (deterministic integer RNG, own math) -> WASM inlined in the scenery worker bundle -> `자동` entry draws with the existing sky. Includes the generation-stage backend seam that a later GPU backend plugs into ((85)). One Codex `xlarge` worker ((83) item 5). Build per (91)=b: no committed `.wasm`; `Cargo.lock` is committed. Stem `261225-feat-scenery-world-engine-skeleton`.
2. Hydrology and erosion: globe-scale rivers/watersheds; tile erosion with edge overlap.
3. Biomes and vegetation.
4. Settlements: WFC inside a tile (villages, fields, buildings).
5. Location, camera, daily travel, `새 세계` / `새 위치` buttons, per-device persistence, next-day pre-generation.
6. Bake pipeline / shared optimization library (lessons in p62).
7. Travel gesture ("projection cursor", panel p65), understanding confirmed by (90)=ok: after the skeleton, starting with a mockup before implementation; the child ticket copies the p65 gesture details literally.
8. Altitude-aware physical atmosphere (`자동` only, (86)).
9. Clouds seen from above.
10. GPU generation backend (later; plugs into the skeleton's seam without structural change, (85)).
11. Builder toolchain: rustup + `wasm32-unknown-unknown` steps in `ws-mcp-ci` prep, `ws-canary` build and windows-smoke, and `ws-mcp-release` build per (93)=a; pooled worktree provisioning (the `full` profile generates frontend assets on acquire, on Home Mac and Office) must have Rust + the wasm32 target, verified in acceptance; one-time installs on wsl-build (Main) and Office Windows (Office); lands with the art landing; reviewed by Main.

After the skeleton, children run in parallel under the art pipeline rule of at most 3 concurrent new scenes ((62)=a).

## Cross-Child Decisions

Owner decisions on whiteboard topic `scenery-daily-procedural` (2026-12-25 KST). Owner notes are quoted verbatim.

- (79)=a: Hand-curated scenes stay as they are; the engine ships as a `자동` entry in the scene picker (replacing the earlier '오늘의 세계' name). Owner: "ㄱ그래서 지금 고정해둔 장면은 그냥 그대로 두고, 만든 김에 ... 선택할 수 있는 것중에 "자동" 옵션을 하나 둬서 이쪽에다가 생성 엔진을 싣자, 뭐 그런 취지죠. 그래서 "새 하늘" 말고도 "새 지형" 뭐 이런 걸 만들 수 있게 ..." The single `새 지형` button from this answer is superseded by (82).
- (80)=a: One fixed world; the device travels to a new location in it every day.
- (81)=b: Generation in Rust compiled to WASM, run in background workers. Owner: "일단 무거울 거 같아서요. 백그라운드 스레드 활용 가능하면 rust가 브라우저 스레드 활용하기 더 좋을 거 같기도 하고. 프론트엔드 작업 방해 안 하면서. 어차피 빌드 도구 늘어나는 건 큰 부담은 아니니 + wasm 도입 시작점 끊기에도 좋은 아이템이기도 하고요)"
- (82)=a: Two buttons on two axes: `새 세계` (new world, persisted per device, with a way back to the default world) and `새 위치` (new location in the current world).
- (83)=ok, technical bundle:
  1. Parallelism: several background workers, each running WASM, split the work by region. No shared-memory threads.
  2. Build and deploy: WASM is inlined in the scenery worker bundle first (no new serving route and no daemon rebuild for live-source delivery; about 1.33x size). A dedicated `.wasm` route is decided separately only if size becomes an issue. Rust source lives under `agents-plugin-tool/`.
  3. Determinism: integer RNG and self-implemented math functions, so the same day gives the same place on every device.
  4. Storage: generated results are cached in browser storage; tomorrow's location is pre-generated today.
  5. Order: one skeleton by one Codex `xlarge` worker first, then per-stage parallel work under (62).
  6. Design record: this epic, `todo`, on the art integration branch; it lands with the art landing and records (79)-(81), the performance bar, and the 2 MiB code budget.
  7. Threads exchange tile-sized transferable buffers; `SharedArrayBuffer` is unavailable with the current server headers and frame structure, and headers are not changed.
  Rejected: shared-memory threads via `SharedArrayBuffer` (needs page security-header changes).
- (84)=b: Memory budget 150 MiB best-effort, 200 MiB hard cap. Owner: "느슨한 제약으로, 150MiB best effort, 200MiB 하드 캡으로요."
- (89)=a: The 200 MiB hard cap includes generation-time memory; the worker count adapts to stay inside it.
- (90)=ok: The lead's understanding of the travel gesture in panel p65 is confirmed; it becomes a child after the skeleton and starts with a mockup.
- (91)=b: The built `.wasm` is not committed; builders that build the engine need Rust; `Cargo.lock` is committed. Owner: "cargo lock을 커밋하는 방향으로 해요"
  Rejected: committing the built `.wasm` plus a source-hash stamp so builders without Rust keep working (option a).
- (92)=ok: Browser storage (generation cache, per-device world) is compatibility tier T0 - browser-only, regenerable data. Conditions: versioned DB and key names; forward-tolerant parsing that ignores unknown fields; bounded cache with eviction; on a broken cache regenerate, and with no stored world fall back to the default world. Agreed with Main.
  Rejected: T1/T2 (no durable data outside the browser is involved).
- (93)=a: Rust is mandatory at every frontend builder: Home Mac dev builds, remote dev builds (wsl-build, Office Windows) and local Windows frontend builds, GHA `ws-mcp-ci` prep, `ws-canary` build and windows-smoke, `ws-mcp-release` build. A build without Rust fails.
  Rejected: Rust optional locally with a stub fallback and mandatory only in CI/canary/release (option b).
- (94)=a: The tracked generated bundles `gallery-scenery.mjs` and `companion-stage-window.mjs` (a 2026-12-07 Owner hotfix exception that contradicts `frontend-authoring.md`) are untracked on develop by Main before the art landing, so the engine WASM never rides in a committed bundle.
  Rejected: untracking only the gallery bundle (option b); keeping both tracked and accepting the WASM inside with a stamp check (option c).
- (95)=ok: `rust-toolchain.toml` pins `1.95.0` with target `wasm32-unknown-unknown` and a minimal profile; `rust-version` is set in `Cargo.toml`; this matches the existing `desktop/native/speech` crate and the Tauri CI pin.
  Rejected: the newer local toolchain 1.100.1 (two Rust versions in one repo).
- (85)=a: Time budget: first screen about 10 s, the full world within 3 min at full CPU load. GPU acceleration must attach later without structural change; this is a hard constraint, so the seam exists from the skeleton. Owner: "네, GPU 붙일 때 "구조를 바꾸지 않고" 이거 강한 제약으로- 즉 room은 지금부터 뚫어놓아주세요."
- (86)=a: The physical, altitude-aware sky applies only to `자동` scenes; existing scenes keep their sky.
- (87)=ok, world structure:
  - The planet is a cube-sphere; each face subdivides into quadtree tiles.
  - Tile content depends only on `(world seed, tile position)`; randomness is used only to choose where to go.
  - Rivers and watersheds are computed coarsely over the whole world at the globe stage; detail tiles follow their parent's heights and river positions. Erosion runs per tile with edge overlap.
  - WFC is used only for villages, fields and buildings inside a tile.
  - The first skeleton reuses the current sky; the altitude-aware sky is a later stage.
  Rejected: flat world (does not fit high-altitude horizons and atmosphere); independent per-tile erosion/rivers (rivers break at tile seams); WFC propagating across tiles (results depend on generation order, so revisiting does not reproduce the scene); full-world high-resolution simulation (exceeds the time and memory budgets).

### Inherited Constraints

- Performance bar for the `자동` ground ((28)): portrait 351x558, headless, DPR 1, wall median <= 1.3 ms on the direct/pan path; main triangles < 240k.
- Engine code chunk budget about 2 MiB ((83) item 6).
- Hand-curated grounds stay pixel-identical; the shared sky shader modules are not edited. The altitude-aware sky goes through its own path owned by the `자동` ground ((79), (86)).
- Cosmetic feature: compatibility tier at most T1, and it must not be able to crash the daemon or corrupt core stores (Owner (2518)).
- Rust crate placement (Main, 2026-12-25 11:28Z): under `agents-plugin-tool/`, no `.go` files inside the crate, `target/` gitignored, and clear of the code-index Rust path.
- Matching manuals (AGENTS.md `### Implementation Conventions`): `agents-plugin-tool/` -> `performance.md`, `testing.md`; `agents-plugin-tool/internal/` -> `release-compatibility.md`; frontend and dashboard assets -> `frontend-authoring.md`, `live-ui-workflow.md`, `dashboard-style.md`; `agents-plugin-wsflow/` and `agents-plugin-tool/` -> `shipped-surface-boundary.md`.
- Before the art landing, develop untracks the two generated bundles ((94)=a); art branches never commit them.

## Completion Criteria

- Done: the `자동` entry shows a daily location in a fixed per-device world, with `새 세계` and `새 위치`; first screen about 10 s and the full world within 3 min at full CPU load; memory within the 200 MiB hard cap including generation (150 MiB best-effort); the performance bar is met; hand-curated grounds are pixel-identical; the GPU backend seam exists and is covered by a test; every child is Done, Dropped, or Deferred with its reason; the epic lands with the art integration.
- Dropped / Deferred: list each child with its reason (the GPU backend may be deferred).
