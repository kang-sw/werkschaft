---
title: "Rig Studio 에이전트용 구간 스켈레톤 모션 리본 캡처(skeletal-trace) 모드"
related:
  261205-feat-rig-studio-snapshot-pencil-markup-and-zoom: capture pipeline
---

# Rig Studio Agent Interval Skeletal Motion-Ribbon Capture (`skeletal_trace`)

## Background

When the Rig Studio agent inspects VRM animations via `studio.capture` (`frames` / `times_sec`), discrete still snapshots sample only sparse timestamps (`t0, t1, ...`). Inter-frame high-frequency jitter, IK pole-vector snaps, wrist-twist pops, and sawtooth micro-oscillations between sampled frames are difficult or impossible to detect reliably from static frames alone.

This ticket adds an agent-facing **`skeletal_trace` overlay mode** to `studio.capture`: when capturing a multi-frame sequence (e.g., `frames: 6`), each tile traces the entire time interval `[t_{k-1} -> t_k]` via dense pose-only sub-stepping and draws tapered, time-fading motion ribbons leading into a sharp, crisp skeleton at `t_k` over a semi-transparent ghost silhouette of the avatar. Smooth arcs read as clean curved ribbons, while jitter or snaps immediately jump out as zigzag kinks and reversal highlights in a single PNG.

## Decisions

1. **Ghost silhouette (20–25% opacity) + sharp end skeleton & motion ribbons** *(owner `(2449)=a`)*:
   - Each tile renders the avatar once at the interval's end timestamp `t_k` and composites it at ~20–25% opacity behind the sharp `t_k` humanoid skeleton sticks/joints and tapered motion ribbons. This preserves front/back orientation and hand-to-prop spatial context (laptop/phone alignment) while keeping ribbons unmistakable.
   - *Rejected:* Pure skeleton without mesh (loses body facing and prop alignment context); adding a separate pure-vs-ghost parameter toggle in v1.
2. **Agent-only `studio.capture` mode without a separate UI toggle or preceding mockup** *(owner `(2450)=a`)*:
   - Implement directly in `studio.capture` (MCP/Go options, SSE payload, frontend sampler/renderer, and Studio Agent prompt/docs) so it can immediately accelerate animation dogfooding.
   - *Rejected:* Building an interactive mockup first; adding an owner-facing viewport/4-split UI toggle button in this ticket.
3. **Compatibility Tier T0/T1 via additive optional request parameters (no T3 boundary)**:
   - Keep the existing upload `mode` enum strictly `"single" | "sequence"` (`agents-plugin-tool/internal/wsdashboard/companion_studio_capture.go:225-260` rejects unknown `mode` values with `400 invalid mode`).
   - Add optional request & SSE parameters:
     - `overlay?: "none" | "skeletal_trace"` (default `"none"`)
     - `trace_steps?: number` (integer `4..24`, default `12`; rejected if provided without `overlay: "skeletal_trace"` or out of range)
     - `trace_bones?: "key" | "full"` (default `"key"`)
   - *Compatibility verdict:* Older daemons ignore unrecognized MCP arguments (`agents-plugin-tool/internal/mcp/studio_tools.go:131-190`), and older frontends ignore unrecognized SSE fields (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-controller.ts:31-56`), safely falling back to ordinary single/sequence PNG capture (**T1 display-degraded on old binary, T0 additive wire fields; patch-safe, no minor bump**). Optionally include a non-breaking additive response/note metadata field (e.g., `overlay` in capture response JSON when present) without altering upload `mode` validation.
   - *Rejected:* Adding `mode: "skeletal-trace"` to the upload contract (breaks older daemons with `400 invalid mode`, which would create a T3 boundary).
4. **Pose-only sub-stepping + Canvas 2D projection via each tile's exact camera**:
   - Evaluate `trace_steps` uniform sub-steps across each interval `[t_{k-1}, t_k]` using the shared `capture-evaluator.ts:12-23` path (supporting Clip V2, VRMA, and legacy clips) while suppressing intermediate `requestRender()` / `markActive()` WebGL draws.
   - Collect world-space positions of normalized humanoid bones via `vrm.humanoid.getNormalizedBoneNode` + `getWorldPosition` after `updateMatrixWorld(true)` (`dashboard-companion-rig-studio-stage.js:687-709,743-755`, preserving VRM 0.x conjugation handling).
   - Project 3D joint positions through the exact camera used for that tile (perspective clone for `current`, generated orthographic cameras for `front`/`side`/`top` per `quad-capture.ts:186-200`; extend `CaptureCamera` or expose a camera projection helper cleanly).
   - Draw tapered ribbons, ghost sticks, end-pose skeleton, joint nodes, and jitter highlights on Canvas 2D for crisp anti-aliased variable-width ribbons without WebGL 1px line-width limits.
   - *Rejected:* Three.js `LineBasicMaterial` scene geometry (WebGL 1px line cap on Metal/ANGLE + scene mutation/disposal overhead); projecting with the live perspective camera alone (incorrect for orthographic `front`/`side`/`top` views).
5. **Interval partitioning semantics**:
   - **`frames: N` (with optional `start_sec`/`end_sec`, defaulting to `[0, duration]`):** Partition `[rangeStart, rangeEnd]` into `N` contiguous intervals `[t_0, t_1], [t_1, t_2], ..., [t_{N-1}, t_N]`. Tile `k` (1-indexed) traces `[t_{k-1} -> t_k]`, renders the ghost avatar and crisp skeleton at `t_k`, and stamps the tile label `#k  <t_{k-1}>s → <t_k>s`.
   - **Explicit `times_sec: [t_0, t_1, ...]`:** Tile `0` traces `[max(0, t_0 - lookback), t_0]` (where `lookback = t_1 - t_0` when `len >= 2`, else `min(0.25, duration * 0.15)`), and tile `k >= 1` traces `[t_{k-1} -> t_k]`.
   - **Single-frame capture (no `frames` and no `times_sec`):** Traces `[max(0, currentTime - 0.25), currentTime]` (or `[0, min(0.25, duration)]` when `currentTime === 0`).
6. **Visual encoding for VLM readability**:
   - **Color separation by side:** Left limbs (`leftShoulder..leftHand`, `leftUpperLeg..leftFoot`) = Cyan (`#38bdf8`); Right limbs = Amber/Orange (`#fb923c`); Center/Spine/Head (`hips`, `spine`, `chest`, `upperChest`, `neck`, `head`) = Mint/White (`#e2f8f0`).
   - **Temporal taper & opacity ramp:** Ribbons start thin and faint at `t_{k-1}` (`alpha ~ 0.12`, width `~1.5px`) and ramp smoothly to bold and opaque at `t_k` (`alpha = 1.0`, end skeleton lines `~2.5-3.0px`, joint dots `~3.5-4.5px`).
   - **Key-bone ribbons (`trace_bones: "key"`, default):** Draw the full connected humanoid stick skeleton at `t_k`, while drawing motion ribbons for key limbs/extremities (`hips`, `chest`, `head`, `leftShoulder`, `leftLowerArm`, `leftHand`, `rightShoulder`, `rightLowerArm`, `rightHand`, `leftLowerLeg`, `leftFoot`, `rightLowerLeg`, `rightFoot`) to prevent visual spaghetti. `trace_bones: "full"` draws ribbons for all present normalized humanoid bones.
   - **Direction-reversal / jitter spike accent:** When consecutive sub-step displacement vectors above a small pixel noise floor (e.g., `>= 1.5px`) reverse sharply (`dot(dir_prev, dir_next) < -0.25`), highlight that ribbon segment/vertex in Magenta/Red (`#f43f5e`) with a small tick marker so jitter and IK snaps are immediately visible.

## Constraints

- **Applicable manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`)
  - `ai-docs/manuals/companion-pet-rigging.md` (Studio capture documentation)
- **File size & modularity:** Keep every modified or created file strictly `< 40,960 bytes`. Place trace sampling, projection, jitter detection, and Canvas 2D drawing in dedicated modules (e.g., `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/skeletal-trace.ts` and `skeletal-trace-render.ts`) rather than bloating `sequence-capture.ts` or `quad-capture.ts`.
- **Line endings & repo hygiene:** LF-only; never edit `.gitattributes`.
- **Deterministic pose sampling & clean state restoration:** Seek evaluation uses `vrm.update(0)` (`dashboard-companion-rig-studio-stage.js:708-709,929-930`), so `skeletal_trace` intentionally measures deterministic keyframe/IK humanoid bone trajectories (excluding elapsed physical spring-bone simulation). Suppress intermediate render scheduling during sub-steps and restore the stage's original playback time, camera, and helper visibility in `finally` even on errors.
- **Backdrop & color parity:** Composite the ghost avatar (~20–25% alpha) + skeleton + ribbons cleanly over the active Studio backdrop (respecting the unified `BackgroundSpec` and sRGB capture conversion if already present on `develop`).
- **Codegen sync:** Keep `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `agents-plugin-tool/internal/mcp/tools_generated.go`, and built frontend bundles (`agents-plugin-tool/internal/wsdashboard/assets/generated/`) synchronized via the repo's generators/build scripts.

## Prior Art

- `agents-plugin-tool/internal/mcp/studio_tools.go:131-190` — `parseStudioCaptureOptions` MCP option parsing.
- `agents-plugin-tool/internal/wsdashboard/companion_studio_capture_options.go:25-87` — Go capture option validation and frame caps (`quad: 4`, `front_side: 6`, single view: `12`).
- `agents-plugin-tool/internal/wsdashboard/companion_studio_events.go:296-317` — `studio-capture` SSE payload dispatch.
- `agents-plugin-tool/internal/wsdashboard/companion_studio_capture.go:50-70,225-260,351-355` — upload metadata validation (`mode: single|sequence`) and legacy fallback note.
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-evaluator.ts:12-23` — unified Clip V2 / VRMA / legacy pose evaluator.
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sequence-capture.ts:24-97` & `quad-capture.ts:20-29,186-221` — sequence timestamp resolution, camera factory (`current`/`front`/`side`/`top`), and capture state save/restore.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js:663-755,846-852` — `getNormalizedBoneNode`, `getWorldPosition`, `getCaptureInputs`.
- `agents-plugin-tool/cmd/ws-mcp/companion_studio.go:12-30` — embedded Rig Studio agent system prompt.

## Phases

### Phase 1: Implement `skeletal_trace` overlay mode end-to-end across MCP/Go, Frontend capture, and Studio Agent docs

1. **MCP & Go options / SSE / metadata (T0/T1):**
   - Extend `toolsot/03_studio.d.ts` and regenerate `tools_generated.go` to expose optional `overlay?: "none" | "skeletal_trace"`, `trace_steps?: number`, and `trace_bones?: "key" | "full"` on `studio.capture`.
   - Parse and validate the new optional fields in `studio_tools.go` and `companion_studio_capture_options.go` (defaulting `overlay` to `"none"`, `trace_steps` to `12` with bounds `4..24`, `trace_bones` to `"key"`; reject invalid enum values or out-of-range `trace_steps`).
   - Forward `overlay`, `trace_steps`, and `trace_bones` in the `studio-capture` SSE payload (`companion_studio_events.go`).
   - Keep upload `mode` strictly `"single" | "sequence"` (`companion_studio_capture.go`); record additive `overlay` info in response metadata/note when `skeletal_trace` was rendered.
2. **Frontend pose-only sub-stepper & Canvas 2D ribbon compositor:**
   - Extend `capture-controller.ts` SSE parsing to forward `overlay`, `trace_steps`, and `trace_bones`.
   - Expose a lightweight world-position bone reader and camera-to-viewport 2D projection hook on the stage/capture inputs without leaking live gizmos or scheduling extra renders during sub-steps.
   - Implement `skeletal-trace.ts` (interval partitioner for `frames`, `times_sec`, and single capture; pose-only sub-step collector; 3D->2D projection; direction-reversal jitter detector) and `skeletal-trace-render.ts` (20–25% ghost avatar compositing + side-colored tapered ribbons + sharp `t_k` humanoid skeleton sticks & joints + magenta jitter reversal markers + `#k  t0s → t1s` interval label).
   - Wire into `sequence-capture.ts` and `quad-capture.ts` so `skeletal_trace` works across all existing `view` presets (`quad`, `front_side`, `current`, `front`, `side`, `top`) and frame caps.
   - Rebuild generated frontend assets (`npm run build` under `agents-plugin-tool/frontend/`).
3. **Studio Agent prompt & manual update:**
   - Update `agents-plugin-tool/cmd/ws-mcp/companion_studio.go` and `ai-docs/manuals/companion-pet-rigging.md` to document `overlay: "skeletal_trace"` (plus `trace_steps` / `trace_bones`) as the go-to diagnostic capture for detecting inter-frame jitter, IK snaps, and motion-arc kinks.
4. **Verification:**
   - Go unit tests: `studio_tools_test.go`, `companion_studio_capture_test.go` covering option parsing, validation errors, SSE payload propagation, and backward compatibility (old frontend fallback without `overlay`, upload `mode` stays `single`/`sequence`).
   - Frontend unit tests: dedicated `skeletal-trace.test.ts` covering interval partitioning (`frames`, `times_sec`, single), key vs full bone selection, orthographic & perspective 3D->2D projection, jitter reversal detection (smooth arc produces 0 jitter spikes; oscillating trajectory triggers reversal highlights), and pose-only sub-stepping without intermediate WebGL draws.
   - Headless Chromium / browser integration test (extending `companion_rig_studio_4pane_browser_test.go` or sibling browser test) verifying a real `studio.capture` with `overlay: "skeletal_trace"` produces a non-empty PNG with distinct skeleton/ribbon pixels, ghosted avatar visibility, zero console errors, and clean stage state restoration.
   - Run `go test` on affected packages (`internal/mcp`, `internal/wsdashboard`, `cmd/ws-mcp`), `GOOS=windows go vet`, and frontend `npm test` + `npm run build`.
