---
title: "Rig Studio 연속 프레임(애니메이션) 에이전트 캡처"
blocked-by: 261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness
related:
  261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness: "Phase 1 foundation providing studio.capture 4-View offscreen capture and SSE waiter bridge"
---

# Rig Studio Multi-Frame Sequence Capture for Agent Animation Analysis

## Background

Phase 1 (`261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness`, implemented on `impl/develop/limes-bonus-crumb` @ `74fb387fc`) adds single-frame 4-View offscreen capture via `studio.capture({ hide_props?, format? })` (`agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `agents-plugin-tool/internal/wsdashboard/companion_studio_capture.go`, `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/quad-capture.ts`). That tool inspects only the current viewport pose (`clipKey` and `playheadS` are header labels and do not seek or evaluate frames).

To analyze an animation clip directly (motion arcs, foot sliding, arm-bending depth, hand-to-prop contact, loop seams), an agent currently would have to chain `studio.preview(seek)` and `studio.capture` repeatedly — incurring 2N round-trips, N separate vision images, per-frame camera re-framing jitter, and leaving the user's live Rig Studio playback paused or displaced. Because the frontend already has synchronous offscreen WebGL rendering (`renderer.render` + `readRenderTargetPixels`), deterministic scrubbing (`playback.eval(..., { scrub: true })` + `rig.frame`), and `hide_props` temporary hide/restore, extending `studio.capture` to render a bounded multi-frame Contact Sheet PNG solves autonomous animation analysis cleanly in one round-trip.

## Decisions

1. **Single Contact Sheet PNG with configurable camera view (`(2376)=a`, owner policy):**
   - Multi-frame captures composite all sampled frames into **one** labeled Contact Sheet PNG (`<= 2048×2048`, staying well within the existing server `4096×4096` and `8 MiB` upload caps) and return the single attachment via the existing `last_capture` pinning and `/s/<reply-id>/attachment/<filename>` path.
   - Supported `view` values and per-view frame caps:
     - `"front_side"` (**default for multi-frame mode**, `2..6` frames): side-by-side Front + Side orthographic pair per frame (`512×456` per angle, `1024×480` per frame block including `24px` `#NN t=X.XXs · Front / Side` header; `1×N` for 2–3 frames, `2×ceil(N/2)` for 4–6 frames, max `2048×1488` + `48px` global header). Captures 3D depth/arm-bend issues that a single angle hides.
     - Single-angle views `"current"`, `"front"`, `"side"`, `"top"` (`2..12` frames): one `512×456` tile per frame (`512×480` cell with `24px` `#NN t=X.XXs` header; `cols = N<=4 ? 2 : N<=6 ? 3 : 4`, `rows = ceil(N/cols)`, max `2048×1488` + `48px` global header).
     - `"quad"` (**default for single-frame mode**; `2..4` frames in multi-frame mode): 2×2 Perspective + Front + Side + Top mini-quad per frame (`512×456` per angle, `1024×960` per frame block; `2×ceil(N/2)` grid, max `2048×1968` + `48px` global header).
   - *Rejected alternatives:* Returning multiple separate `1024×1024` 4-View PNGs per call (`attachment_paths[]`) multiplies vision token cost, splits temporal comparison across images, and complicates `last_capture` pinning; adding a dual `output: "files"` mode adds storage/cleanup complexity not needed when `front_side` (6 frames) and `quad` (4 frames) already render crisp `512×456` tiles in one sheet.

2. **Agent MCP scope only — no user-facing `Strip` UI button (`(2377)=a`, owner policy):**
   - This ticket extends only the agent-invoked `studio.capture` MCP tool, daemon SSE/upload bridge, frontend offscreen sequence compositor, and `RigStudioPrompt()` guidance.
   - No new Rig Studio toolbar button (`Strip` / `Seq`) or i18n keys are added in this ticket; user-facing multi-frame staging remains out of scope for potential later follow-up after dogfooding.
   - *Rejected alternative:* Bundling a user-facing `Strip` toolbar button and frame/range picker UI into this ticket (expands UI surface and 11-locale i18n scope beyond autonomous agent animation analysis).

3. **T0 additive extension on `studio.capture` (technical, settled):**
   - Extend the existing `studio.capture` MCP tool with optional parameters instead of introducing a second `studio.capture_sequence` tool:
     ```ts
     // agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts (additive optional args)
     interface StudioCaptureArgs {
       hide_props?: boolean;      // default false; applies across all captured frames
       frames?: number;           // uniform sample count (2..12; view-capped); mutually exclusive with times_sec
       start_sec?: number;        // range start in seconds (>= 0, <= 600, default 0); valid only with frames
       end_sec?: number;          // range end in seconds (> start_sec, <= 600, default clip duration); valid only with frames
       times_sec?: number[];      // explicit timestamps in seconds (2..12; view-capped, each 0..600); preserves caller order
       view?: "quad" | "front_side" | "current" | "front" | "side" | "top";
       format?: "json";
     }
     ```
   - **Validation rules (server-side fail-fast before SSE publish):**
     - Omitting `frames`, `start_sec`, `end_sec`, and `times_sec` executes Phase 1 single-frame capture (default `view: "quad"`; if an explicit single-frame `view` is supplied, render that view at single-frame size).
     - Reject `frames` combined with `times_sec`, `start_sec`/`end_sec` without `frames`, non-integer or out-of-range `frames` (`< 2` or above the effective view cap: `front_side <= 6`, `quad <= 4`, single-angle `<= 12`), `times_sec` length outside `2..viewCap` or any entry `< 0` / `> 600` / non-finite, `start_sec`/`end_sec` outside `0..600` or `end_sec <= start_sec` when both are given, or an unknown `view`.
   - **Uniform sampling math (browser-side against loaded clip duration `D`):**
     - Resolve `lo = clamp(start_sec ?? 0, 0, D)` and `hi = clamp(end_sec ?? D, lo, D)` using the studio timeline's existing duration lookup. For `i = 0 .. N-1`, sample `t_i = lo + (hi - lo) * (i / (N - 1))` so both endpoints (`lo` and `hi`) are included for loop-seam inspection. Clamp explicit `times_sec` entries to `[0, D]` (recording the actually evaluated `frame_times_s` rounded to 3 decimals in the response and tile headers, plus a `note` when clamping occurred).
   - **SSE & Upload & Response contract (T0 additive):**
     - `studio-capture` SSE payload adds optional `frames`, `start_sec`, `end_sec`, `times_sec`, `view` (omitted in default single-frame calls).
     - Server waiter timeout increases from `15s` (single-frame) to `30s` for multi-frame requests (`frames > 0 || len(times_sec) > 0`), keeping the existing atomic waiter-claim before disk write, `4096×4096` / `8 MiB` upload caps, `<16-hex>-1.png` storage, and `last_capture` `keepRefs` pinning unchanged.
     - `POST /api/companion/studio/capture` and `studio.capture` response JSON add optional additive fields `mode` (`"single"` | `"sequence"`), `view`, `frame_count`, and `frame_times_s` (`number[]`), preserving all existing fields (`connected`, `captured`, `capture_id`, `filename`, `attachment_path`, `attachment_url`, `width`, `height`, `clip_key`, `playhead_s`, `hide_props`, `focus_source`, `note`).
   - **Compatibility Tier — T0 (Transparent Additive):**
     - Existing callers sending `studio.capture({ hide_props?, format? })` hit the exact Phase 1 single-frame path (`03_studio.d.ts`, `studio_tools.go`, `companion_studio_capture.go`).
     - Added response fields (`mode`, `view`, `frame_count`, `frame_times_s`) are ignored by older JSON consumers; no on-disk clip format or persistent store shape changes.
     - If an older already-open browser tab receives the additive SSE fields and ignores them, it executes single-frame capture and uploads a valid single-frame PNG without error or data loss.
   - *Rejected alternative:* Adding a separate `studio.capture_sequence` tool (duplicates waiter/upload/permission wiring and splits discoverability for agents inspecting Rig Studio).

4. **One-shot locked camera framing and non-destructive state restore (technical, settled):**
   - Before evaluating frames, snapshot `{ playing, playTime, propVisibility, helperVisibility, draftPoseActive }` and pause live rAF playback so ticks cannot interleave.
   - Apply `hide_props` (hide props and editor helpers when `hide_props: true`, always hide editor helpers/gizmos/grid) **once** before camera framing.
   - Evaluate frame 0 (`t_0`) via the deterministic pose evaluator (v2 `playback.eval(t, ..., { scrub: true })` + `rig.frame`, or VRMA/legacy mixer `setTime(t)` + `update(0)`, followed by `updateMatrixWorld(true)` — bypassing any uncommitted dirty draft overlay without discarding it), then compute the focus point (NDC `(0,0)` center raycast fallback `orbit.target` / model bounds) and construct the camera set **once** and reuse those exact locked camera transforms for every frame `0..N-1`.
   - In `finally`, restore exact `propVisibility`, `helperVisibility`, `playTime`, re-evaluate the original pose (re-applying any active draft pose overlay), resume `playing` if it was active, dispose all temporary `WebGLRenderTarget`s, and restore WebGL renderer target/viewport/clear state.
   - *Rejected alternative:* Re-running center raycast and ortho framing on every frame (camera jumps between frames, hiding root translation and foot sliding).

5. **Separate follow-up ticket sequenced after Phase 1 (announced default):**
   - `261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness` is already closed on `impl/develop/limes-bonus-crumb` (`74fb387fc`), so this work lands cleanly as a separate `v0.55.2` follow-up ticket blocked on Phase 1 rather than reopening Phase 1.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- **Strict TypeScript authoring & bundle build:** Implement pure sequence sampling, layout math, and offscreen contact-sheet composition in focused TypeScript module(s) under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` (e.g. `sequence-capture.ts`, sharing camera/raycast/prop-hide helpers with `quad-capture.ts`), compile via `npm run verify` / frontend build before running Go tests.
- **40 KiB file-size cap & LF endings:** Keep every edited non-exempt source file strictly under `40,960` bytes with LF-only line endings. Do not edit `.gitattributes`.
- **Resource & memory hygiene:** Reuse a single `WebGLRenderTarget` (disposed in `finally`) across frames/tiles rather than allocating N×4 separate targets, and respect `ai-docs/manuals/performance.md` (zero idle timers, zero extra disk writes on rejected/duplicate `capture_id`).
- **Downstream-neutral prompt text:** Any additions to `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`) must satisfy `ai-docs/manuals/shipped-surface-boundary.md`.
- **No user UI / i18n bloat:** Do not add toolbar buttons or new `wsi18n` locale keys (`(2377)=a`).

## Prior Art

- Phase 1 `studio.capture` MCP schema, dispatch, SSE waiter, and upload pipeline (search `studio.capture` / `studio-capture` across `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `internal/mcp/studio_tools.go`, `internal/wsdashboard/companion_studio_events.go`, `internal/wsdashboard/companion_studio_capture.go`, landed via `261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness`).
- Phase 1 offscreen WebGL compositor and capture controller (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/quad-capture.ts`, `capture-controller.ts`, `preview.ts`, `workspace.ts`).
- Rig Studio deterministic pose evaluation & clip duration helpers (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-preview.js`, `dashboard-companion-rig-studio-timeline.js`).

## Phases

### Phase 1: Multi-Frame Contact Sheet Capture Extension on `studio.capture`

Extend the Phase 1 `studio.capture` pipeline end-to-end (MCP schema -> Go validation & SSE/waiter bridge -> frontend deterministic multi-frame offscreen compositor -> `RigStudioPrompt()` documentation) with full backward compatibility for single-frame calls.

1. **MCP Schema, Validation & Daemon Bridge (Go):**
   - Add optional `frames`, `start_sec`, `end_sec`, `times_sec`, and `view` fields to `studio.capture` in `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts` and regenerate `tools_generated.go`.
   - Validate argument combinations and per-view frame caps (`front_side <= 6`, `quad <= 4`, single-angle `<= 12`, `times_sec` entries in `0..600`) in `studio_tools.go` / `companion_studio_capture.go` before publishing SSE.
   - Extend the `studio-capture` SSE payload, raise the waiter timeout from `15s` to `30s` for multi-frame requests, accept additive `mode`, `view`, `frame_count`, and `frame_times_s` metadata on `POST /api/companion/studio/capture`, and surface them in the `studio.capture` JSON response and server-authoritative `last_capture`.
   - Keep `RigStudioToolset` and preapproved read-only classification (`rig_studio_permission.go`) covering `studio.capture` unchanged.

2. **Frontend Sequence Sampler, Locked-Camera Compositor & Non-Destructive Restore (TypeScript):**
   - Extract shared framing/raycast/prop-visibility/tile-blit helpers from `quad-capture.ts` and add a focused `sequence-capture.ts` module under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/`.
   - Implement uniform `[start_sec, end_sec]` sampling (inclusive endpoints, clamped to clip duration) and explicit `times_sec` resolution (preserving caller order, clamped to clip duration with `note` when clamped).
   - Pause live playback, apply `hide_props`, evaluate frame 0 and lock the camera framing once for all frames, synchronously evaluate each timestamp (v2 `scrub: true`, VRMA, and legacy mixer paths; bypassing dirty draft overlay without discarding it), render into a reused offscreen `WebGLRenderTarget`, composite the labeled Contact Sheet PNG (`<= 2048×2048`) with global header and per-frame `#NN t=X.XXs` strips, and restore exact playback/playhead/draft/prop/helper/renderer state in `finally`.
   - Wire `capture-controller.ts` to route `studio-capture` SSE payloads carrying `frames` or `times_sec` (or explicit `view`) through the sequence compositor while preserving existing `issued_ms` freshness and `capture_id` dedupe guards.

3. **Agent Prompt & Docs:**
   - Update `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`) and `ai-docs/manuals/companion-pet-rigging.md` to document multi-frame sequence capture (`frames` / `times_sec`, default `view: "front_side"` for 3D motion inspection, `hide_props`).

4. **Verification:**
   - **Go unit & race tests:** Schema/codegen parity (`tools_generated.go` fresh), server-side validation matrix (all invalid combinations, per-view frame caps, range errors), SSE payload emission, 30s multi-frame waiter timeout selection, atomic waiter claim, additive metadata round-trip, and T0 backward-compatibility (omitted args -> identical single-frame SSE/response). Run with `go test -race` on `internal/mcp`, `internal/wsdashboard`, `internal/wsagent`, and `cmd/ws-mcp`, plus `GOOS=windows go vet ./...`.
   - **Frontend TypeScript unit tests (Vitest / `npm run verify`):** Uniform & explicit timestamp sampling math (including `start_sec`/`end_sec` clamping, 0s clip edge case, caller-order preservation), contact sheet grid dimensions for all `view` modes (`<= 2048×2048`), one-shot camera lock verification (raycast called once across N frames), `hide_props` toggle & restore, and `finally` restoration of `{ playing, playTime, draftPose }` including on mid-capture render error.
   - **Real Chromium E2E test:** Add/extend a Rig Studio browser test (`internal/wsdashboard`) triggering `studio.capture` in multi-frame mode (`frames: 4, view: "front_side", hide_props: true` and `times_sec: [0, 0.5, 1.0], view: "current"`), asserting valid uploaded PNG dimensions (`<= 2048×2048`), non-empty pixel variation across timestamps, `frame_times_s` / `mode: "sequence"` metadata, `hide_props: true`, and preserved live playhead/playing state after capture completes.
