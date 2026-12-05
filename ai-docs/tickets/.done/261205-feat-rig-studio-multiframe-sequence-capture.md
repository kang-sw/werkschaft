---
title: "Rig Studio 연속 프레임(애니메이션) 에이전트 캡처"
blocked-by: 261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness
related:
  261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness: "prerequisite: Phase 1 foundation providing studio.capture 4-View offscreen capture and SSE waiter bridge"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: d6c4aed2269cb088
sage-review-design-reviewed: d6c4aed2269cb088
completed: 2026-12-05
---

# Rig Studio Multi-Frame Sequence Capture for Agent Animation Analysis

## Background

Phase 1 (`261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness`, implemented on `impl/develop/limes-bonus-crumb` @ `74fb387fc`) adds single-frame 4-View offscreen capture via `studio.capture({ hide_props?, format? })` (`agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `agents-plugin-tool/internal/wsdashboard/companion_studio_capture.go`, `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/quad-capture.ts`). That tool inspects only the current viewport pose (`clipKey` and `playheadS` are header labels and do not seek or evaluate frames).

To analyze an animation clip directly (motion arcs, foot sliding, arm-bending depth, hand-to-prop contact, loop seams), an agent currently would have to chain `studio.preview(seek)` and `studio.capture` repeatedly — incurring 2N round-trips, N separate vision images, per-frame camera re-framing jitter, and leaving the user's live Rig Studio playback paused or displaced. Because the frontend already has synchronous offscreen WebGL rendering (`renderer.render` + `readRenderTargetPixels`), deterministic scrubbing (`playback.eval(..., { scrub: true })` + `rig.frame`), and `hide_props` temporary hide/restore, extending `studio.capture` to render a bounded multi-frame Contact Sheet PNG solves autonomous animation analysis cleanly in one round-trip.

## Decisions

1. **Single Contact Sheet PNG with configurable camera view (`(2376)=a`, owner policy):**
   - Multi-frame captures composite all sampled frames into **one** labeled Contact Sheet PNG (`<= 2048×2048`, staying well within the existing server `4096×4096` and `8 MiB` upload caps) and return the single attachment via the existing `last_capture` pinning and `/s/<reply-id>/attachment/<filename>` path.
   - Supported `view` values and per-view frame caps:
     - `"front_side"` (**default for multi-frame mode**, `2..6` frames): side-by-side Front + Side orthographic pair per frame (`512×456` per angle, `1024×480` per frame block including `24px` `#NN t=X.XXs · Front / Side` header; `1×N` for 2–3 frames, `2×ceil(N/2)` for 4–6 frames; max sheet `2048×1488` = `2048×1440` grid (three 480px rows) + `48px` global header). Captures 3D depth/arm-bend issues that a single angle hides.
     - Single-angle views `"current"`, `"front"`, `"side"`, `"top"` (`2..12` frames): one `512×456` tile per frame (`512×480` cell with `24px` `#NN t=X.XXs` header; `cols = N<=4 ? 2 : N<=6 ? 3 : 4`, `rows = ceil(N/cols)`; max sheet `2048×1488` = `2048×1440` grid (three 480px rows) + `48px` global header).
     - `"quad"` (**default for single-frame mode**; `2..4` frames in multi-frame mode): 2×2 Perspective + Front + Side + Top mini-quad per frame (`512×456` per angle, `1024×960` per frame block; `2×ceil(N/2)` grid; max sheet `2048×1968` = `2048×1920` grid (two 960px rows) + `48px` global header).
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
     - **Loop-end rule (`(2380)`, technical):** on a looping clip (v2 `cueClock` wraps once `total >= end`; VRMA `LoopRepeat` wraps through mixer time), the loop end is `E = min(D, loopEnd)` for v2 clips (a remembered partial `loop: [a, b]` wraps at `b < D`) and the unrounded `activeVrmaClip.duration` for VRMA (the timeline's `D` is `toFixed(2)`-rounded and can exceed the real duration by up to 5 ms; expose it through the allowed tiny `stage.js` accessor). For uniform sampling on a looping clip, clamp both `lo` and `hi` to at most `E - 0.001` before spreading the samples (a `start_sec >= E` therefore yields repeated pre-wrap poses plus the clamp note, never a reversed range), so the last tile lands on the pre-wrap pose and no slots repeat past `E`. Any explicit `times_sec` sample at `t >= E` evaluates at `E - 0.001` so the tile shows the pre-wrap final pose rather than a wrapped pose; `frame_times_s` reports the evaluated time and a `note` states the loop-end adjustment. Non-looping clips evaluate `D` directly. *Rejected:* evaluating `D` as-is (the last tile duplicates the loop start and hides the seam defects this feature targets); a per-evaluator "pre-wrap cue" flag (adds an evaluator API for a 1 ms difference).
   - **SSE & Upload & Response contract (T0 additive):**
     - `studio-capture` SSE payload adds optional `frames`, `start_sec`, `end_sec`, `times_sec`, `view` (omitted in default single-frame calls).
     - Server waiter timeout increases from `15s` (single-frame) to `30s` for multi-frame requests (`frames > 0 || len(times_sec) > 0`). The per-request wait drives all three current uses of `companionStudioCaptureWait` together: the waiter `deadline` checked by the atomic upload claim, the `captureTimer` test seam, and the "did not capture within N seconds" note (otherwise uploads arriving between 15s and 30s get a 409 while the timer still runs). Keep the existing atomic waiter-claim before disk write, `4096×4096` / `8 MiB` upload caps, `<16-hex>-1.png` storage, and `last_capture` `keepRefs` pinning unchanged.
     - `POST /api/companion/studio/capture` and `studio.capture` response JSON add optional additive fields `mode` (`"single"` | `"sequence"`), `view`, `frame_count`, and `frame_times_s` (`number[]`), preserving all existing fields (`connected`, `captured`, `capture_id`, `filename`, `attachment_path`, `attachment_url`, `width`, `height`, `clip_key`, `playhead_s`, `hide_props`, `focus_source`, `note`).
   - **Compatibility Tier — T0 (Transparent Additive):**
     - Existing callers sending `studio.capture({ hide_props?, format? })` hit the exact Phase 1 single-frame path (`03_studio.d.ts`, `studio_tools.go`, `companion_studio_capture.go`).
     - Added response fields (`mode`, `view`, `frame_count`, `frame_times_s`) are ignored by older JSON consumers; no on-disk clip format or persistent store shape changes.
     - If an older already-open browser tab receives the additive SSE fields and ignores them, it executes single-frame capture and uploads a valid single-frame PNG without error or data loss.
     - The response `mode` / `view` / `frame_count` / `frame_times_s` report what the browser actually rendered, taken from the upload metadata rather than echoed from the request; an upload without them (older tab) reports `mode: "single"`, `view: "quad"`, `frame_count: 1`, and the waiter response adds a `note` that the requested sequence was not rendered.
     - In-repo consumers of the response are the in-process `studio_tools.go` host and the frontend `uploadStudioCapture` cast; neither decodes it with `DisallowUnknownFields` (checked at `74fb387fc`).
   - *Rejected alternative:* Adding a separate `studio.capture_sequence` tool (duplicates waiter/upload/permission wiring and splits discoverability for agents inspecting Rig Studio).

4. **One-shot locked camera framing and non-destructive state restore (technical, settled):**
   - Before evaluating frames, snapshot `{ playing, playTime, propVisibility, helperVisibility, draftPoseActive }` and pause live rAF playback so ticks cannot interleave.
   - Apply `hide_props` (hide props and editor helpers when `hide_props: true`, always hide editor helpers/gizmos/grid) **once** before camera framing.
   - Evaluate frame 0 (`t_0`) via the deterministic pose evaluator for the item kind — v2: `playback.eval(t, ..., { scrub: true })` + `rig.frame`; VRMA: `activeVrmaAction.time = t` + `mixer.update(0)` (the existing `seekVrma` path); v1 `clip` items: `stage.applyClipSample(sample, keyframe)` with a sample the workspace computes at `t` (v1 has no mixer) — followed by `updateMatrixWorld(true)`, bypassing any uncommitted dirty draft overlay without discarding it; then compute the focus point (NDC `(0,0)` center raycast fallback `orbit.target` / model bounds) and construct the camera set **once** and reuse those exact locked camera transforms for every frame `0..N-1`.
   - In `finally`, restore exact `propVisibility`, `helperVisibility`, `playTime`, re-evaluate the original pose (re-applying any active draft pose overlay), resume `playing` if it was active, dispose all temporary `WebGLRenderTarget`s, and restore WebGL renderer target/viewport/clear state.
   - **Restore path (`(2381)`, technical):** the original pose and editor state are restored through the workspace's normal refresh/apply path for the selected item, not by calling the stage evaluator directly. `applyClipV2` (`dashboard-companion-rig-studio-stage.js`) also sets `clipEditable = false`, clears `currentSample` / `currentKeyframe`, detaches gizmos, and — when passed a different asset (committed clip vs. draft-overlay document) — resets to rest pose and rebuilds the preview rig (spring state); the workspace path re-establishes `clipEditable`, the selected bone, and gizmo attachment. *Rejected:* direct stage-evaluator restore (leaves the selected bone's gizmo detached after capture).
   - *Rejected alternative:* Re-running center raycast and ortho framing on every frame (camera jumps between frames, hiding root translation and foot sliding).

5. **Separate follow-up ticket sequenced after Phase 1 (announced default):**
   - `261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness` is already closed on `impl/develop/limes-bonus-crumb` (`74fb387fc`), so this work lands cleanly as a separate `v0.55.2` follow-up ticket blocked on Phase 1 rather than reopening Phase 1.

6. **No evaluable clip → single-frame fallback with note (technical, `(2378)`):**
   - When a multi-frame request arrives and the Studio has no selected clip, or the selected item kind has no deterministic evaluator, the browser captures the current viewport pose once in the requested `view` at single-frame size (Decision 7), uploads it through the normal claimed-waiter path with `mode: "single"`, `view`, `frame_count: 1`, and `note: "no evaluable clip selected; captured the current pose"`. No `D <= 0` branch: the timeline duration lookup (`dashboard-companion-rig-studio-timeline.js`, `Math.max(0.1, …)` with 2.0/1.0 defaults) never yields it.
   - This metadata is uploaded on every renderer path, including a `quad` fallback that runs `captureQuad` (whose baseline upload sends only `hide_props` / `focus_source`); otherwise the server would treat it as an older tab and replace the no-clip reason with the not-rendered note.
   - *Rejected:* failing locally in the browser — the baseline has no browser-to-daemon failure channel (`capture-controller.ts` agent errors only reach `options.error`), so the agent would wait the full `30s` timeout with no reason; adding a failure-report endpoint widens the T0 surface for one edge case.

7. **Explicit single-frame view sizes (technical, `(2379)`):**
   - Single-frame `view: "quad"` (explicit or default) runs the unchanged Phase 1 `captureQuad` path (`1024×1024`), preserving T0 byte-for-byte layout.
   - Single-frame `"front_side"` and single-angle views run the sequence compositor on the current viewport pose (no seek; the strip shows `#01 t=<current playhead>`): `front_side` → `1024×528` (one `1024×480` block + `48px` global header); single-angle → `1024×528` (one `1024×456` tile, subject fitted with the Phase 1 aspect-preserving viewport, + `24px` strip + `48px` global header), so the global header text is not truncated at 512px width.
   - *Rejected:* a `512×528` single-angle sheet — the global header (pack/clip/view/`hide_props` labels) does not fit 512px; reusing `1024×1024` for every view wastes vision tokens on blank area.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Strict TypeScript authoring & bundle build:** Implement pure sequence sampling, layout math, and offscreen contact-sheet composition in focused TypeScript module(s) under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` (e.g. `sequence-capture.ts`, sharing camera/raycast/prop-hide helpers with `quad-capture.ts`), compile via `npm run verify` / frontend build before running Go tests.
- **40 KiB file-size cap & LF endings:** Keep every edited non-exempt source file strictly under `40,960` bytes with LF-only line endings. Do not edit `.gitattributes`. `dashboard-companion-rig-studio-stage.js` is `39,840` bytes at `74fb387fc` (about 1.1 KiB headroom): put the evaluate-at-time / duration hook in TypeScript (`sequence-capture.ts` or a stage adapter module) and add at most a tiny accessor to `stage.js`.
- **Resource & memory hygiene:** Reuse a single `WebGLRenderTarget` (disposed in `finally`) across frames/tiles rather than allocating N×4 separate targets, and respect `ai-docs/manuals/performance.md` (zero idle timers, zero extra disk writes on rejected/duplicate `capture_id`).
- **Downstream-neutral prompt text:** Any additions to `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`) must satisfy `ai-docs/manuals/shipped-surface-boundary.md`.
- **No user UI / i18n bloat:** Do not add toolbar buttons or new `wsi18n` locale keys (`(2377)=a`).

## Prior Art

- Phase 1 `studio.capture` MCP schema, dispatch, SSE waiter, and upload pipeline (search `studio.capture` / `studio-capture` across `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `internal/mcp/studio_tools.go`, `internal/wsdashboard/companion_studio_events.go`, `internal/wsdashboard/companion_studio_capture.go`, landed via `261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness`) (pending 261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness; inspected with git show 74fb387fc, not merged into this checkout).
- Phase 1 offscreen WebGL compositor and capture controller (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/quad-capture.ts`, `capture-controller.ts`, `preview.ts`, `workspace.ts`).
- Rig Studio deterministic pose evaluation & clip duration helpers (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-preview.js`, `dashboard-companion-rig-studio-timeline.js`).

## Prior Decisions

- 0338d8724 (2026-12-05, commit): "T0 additive compatibility: existing handler and store formats remain unchanged; old callers retain their tools and calls." — bearing: constrains
- 273a80003 (2026-12-05, commit): "Owner settled (2336)=a: 3-phase workflow-first Rig Studio roadmap" — bearing: supports
- ea5299914 (2026-12-05, commit): "Owner settled (2354)=a as a T0 frontend fix; no protocol or persistent schema changes." — bearing: constrains
- 261204-bug-companion-rig-studio-qwen4-caught-followups (2026-12-04, Result (b7cd1cb4)): "Resolved all 7 Rig Studio follow-up defects" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts; agents-plugin-tool/internal/wsdashboard/companion_studio_capture.go; agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sequence-capture.ts; ai-docs/manuals/companion-pet-rigging.md |
| scope.surface | cross-module | Public studio.capture arguments and response cross MCP, daemon SSE/upload, and browser modules |
| scope.new_public_symbol | no | Extends studio.capture; no second MCP tool; proposed StudioCaptureArgs is illustrative, baseline uses inline arguments |
| scope.new_type_contract | yes | Optional frames, times_sec, view and sequence metadata extend the MCP/SSE/upload contracts |
| scope.test_surface | existing | At 74fb387fc: agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/quad-capture.test.ts, capture-controller.test.ts; agents-plugin-tool/internal/wsdashboard/companion_studio_capture_test.go and companion_rig_studio_4pane_browser_test.go |
| complexity.reuse_points | confirmed | Read captureQuad, createCaptureCommandGuard, CompanionStudioCapture and atomic upload claim via git show 74fb387fc; deterministic scrub in dashboard-companion-rig-studio-preview.js |
| complexity.side_effect_risk | high | Sampling temporarily changes live playback, draft overlay, prop visibility and renderer state; baseline workspace prepare flushes before capture |
| risk.correctness | high | Inclusive endpoint sampling and exact restoration span v2, VRMA and legacy evaluators |
| risk.fit | moderate | Shared compositor helpers must preserve manual quad capture and existing freshness/dedupe behavior |
| risk.test | high | Requires real WebGL image variation, camera locking and error-path restoration plus race-tested waiter/upload handling |
| risk.security_or_contract | high | New cross-version request metadata must remain correlated to the claimed waiter; old tabs ignore new fields and return a single image |

## Phases

### Phase 1: Multi-Frame Contact Sheet Capture Extension on `studio.capture`

Extend the Phase 1 `studio.capture` pipeline end-to-end (MCP schema -> Go validation & SSE/waiter bridge -> frontend deterministic multi-frame offscreen compositor -> `RigStudioPrompt()` documentation) with full backward compatibility for single-frame calls.

1. **MCP Schema, Validation & Daemon Bridge (Go):**
   - Add optional `frames`, `start_sec`, `end_sec`, `times_sec`, and `view` fields to `studio.capture` in `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts` and regenerate `tools_generated.go`.
   - Validate argument combinations and per-view frame caps (`front_side <= 6`, `quad <= 4`, single-angle `<= 12`, `times_sec` entries in `0..600`) in `studio_tools.go` / `companion_studio_capture.go` before publishing SSE.
   - Extend the `studio-capture` SSE payload, raise the waiter timeout from `15s` to `30s` for multi-frame requests (one per-request wait value feeding the waiter `deadline`, `captureTimer`, and expiry note, per Decision 3), accept additive `mode`, `view`, `frame_count`, `frame_times_s`, and browser `note` (clamping / no-clip fallback) metadata on `POST /api/companion/studio/capture`, and surface them in the `studio.capture` JSON response and server-authoritative `last_capture`; an upload without them reports the single-frame defaults plus a not-rendered note (Decision 3).
   - Keep `RigStudioToolset` and preapproved read-only classification (`rig_studio_permission.go`) covering `studio.capture` unchanged.

2. **Frontend Sequence Sampler, Locked-Camera Compositor & Non-Destructive Restore (TypeScript):**
   - Extract shared framing/raycast/prop-visibility/tile-blit helpers from `quad-capture.ts` and add a focused `sequence-capture.ts` module under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/`.
   - Implement uniform `[start_sec, end_sec]` sampling (inclusive endpoints, clamped to clip duration) and explicit `times_sec` resolution (preserving caller order, clamped to clip duration with `note` when clamped), applying the Decision 3 loop-end rule on looping clips.
   - Pause live playback, apply `hide_props`, evaluate frame 0 and lock the camera framing once for all frames, synchronously evaluate each timestamp (v2 `scrub: true`, VRMA `seekVrma`, and v1 `applyClipSample` paths per Decision 4; bypassing dirty draft overlay without discarding it), render into a reused offscreen `WebGLRenderTarget`, composite the labeled Contact Sheet PNG (`<= 2048×2048`) with global header and per-frame `#NN t=X.XXs` strips, and restore exact playback/playhead/draft/prop/helper/renderer state in `finally` through the workspace refresh/apply path (Decision 4).
   - Keep the evaluate-at-time / duration hook in TypeScript; `dashboard-companion-rig-studio-stage.js` gets at most a tiny accessor (40 KiB constraint).
   - With no evaluable clip (none selected, or no evaluator for the item kind), fall back to a single-frame capture in the requested view with the Decision 6 metadata and note, on every renderer path including `captureQuad`.
   - Wire `capture-controller.ts` to route `studio-capture` SSE payloads carrying `frames` or `times_sec`, or an explicit non-`quad` `view`, through the sequence compositor (single-frame sizes per Decision 7; default and explicit single-frame `quad` stay on `captureQuad`) while preserving existing `issued_ms` freshness and `capture_id` dedupe guards.

3. **Agent Prompt & Docs:**
   - Update `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`) and `ai-docs/manuals/companion-pet-rigging.md` to document multi-frame sequence capture (`frames` / `times_sec`, default `view: "front_side"` for 3D motion inspection, `hide_props`).

4. **Verification:**
   - **Go unit & race tests:** Schema/codegen parity (`tools_generated.go` fresh), server-side validation matrix (all invalid combinations, per-view frame caps, range errors), SSE payload emission, 30s multi-frame waiter timeout selection (including an upload claimed between 15s and 30s succeeding, and the expiry note naming 30 seconds), atomic waiter claim, additive metadata round-trip (including browser `note`), an upload lacking sequence metadata for a multi-frame request reporting `mode: "single"` / `view: "quad"` with the not-rendered note, and T0 backward-compatibility (omitted args -> identical single-frame SSE/response). Run with `go test -race` on `internal/mcp`, `internal/wsdashboard`, `internal/wsagent`, and `cmd/ws-mcp`, plus `GOOS=windows go vet ./...`.
   - **Frontend TypeScript unit tests (Node test runner / `npm run verify`, agents-plugin-tool/frontend/package.json#L8-L13):** Uniform & explicit timestamp sampling math (including `start_sec`/`end_sec` clamping, caller-order preservation), the loop-end rule (full-duration looping clip: a sample at `D` evaluates `D - 0.001`, reports it, and adds the note; v2 partial `loop: [a, b]`: uniform samples spread over `[lo, b - 0.001]` with no repeated tiles, `start_sec >= b` clamps `lo` to `b - 0.001` with the note, and explicit samples at `t >= b` evaluate `b - 0.001`; VRMA: threshold from the unrounded clip duration; non-looping clip evaluates `D`), no-clip / no-evaluator fallback to a single frame with the Decision 6 metadata and note (including the `quad` / `captureQuad` path), v1 `clip`, v2, and VRMA evaluator branches, contact sheet grid dimensions for all `view` modes (`<= 2048×2048`) and the Decision 7 single-frame sizes (`front_side` / single-angle `1024×528`, `quad` unchanged `1024×1024`), one-shot camera lock verification (raycast called once across N frames), `hide_props` toggle & restore, and `finally` restoration of `{ playing, playTime, draftPose }` plus selected bone and gizmo attachment, including on mid-capture render error.
   - **Real Chromium E2E test:** Add/extend a Rig Studio browser test (`internal/wsdashboard`) triggering `studio.capture` in multi-frame mode (`frames: 4, view: "front_side", hide_props: true` and `times_sec: [0, 0.5, 1.0], view: "current"`), asserting valid uploaded PNG dimensions (`<= 2048×2048`), non-empty pixel variation across timestamps, `frame_times_s` / `mode: "sequence"` metadata, `hide_props: true`, and preserved live playhead/playing state after capture completes.

### Result (709ed61b) - 2026-12-05

Implemented multi-frame sequence Contact Sheet capture end-to-end as a T0 transparent additive extension on `studio.capture` across three logical commits (`1647d45e9`, `4cb408c86`, `709ed61b3`):

- **MCP Schema, Validation & Daemon Bridge (`1647d45e9`):**
  - Added optional `frames`, `start_sec`, `end_sec`, `times_sec`, and `view` to `studio.capture` in `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts` and regenerated `tools_generated.go` (keeping `studio.capture` out of `agents-plugin-wsflow/runtime.json`).
  - Added `CompanionStudioCaptureOptions` and fail-fast `ValidateCompanionStudioCaptureOptions` in `agents-plugin-tool/internal/wsdashboard/companion_studio_capture_options.go` and strict JSON argument parsing in `agents-plugin-tool/internal/mcp/studio_tools.go`.
  - Extended `studio-capture` SSE emission (`companion_studio_events.go`, omitting new fields on default single-frame calls), raised multi-frame waiter timeout to `30s` driving deadline, `captureTimer`, and expiry note together (`companion_studio_capture.go`), accepted additive `mode`, `view`, `frame_count`, `frame_times_s`, and sanitized browser `note` on `POST /api/companion/studio/capture`, surfaced them in responses and server-authoritative `last_capture`, and added the older-tab missing-metadata single-quad fallback with not-rendered note.
  - Updated downstream-neutral `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`) and `ai-docs/manuals/companion-pet-rigging.md`.
- **Frontend Sequence Sampler, Compositor & Non-Destructive Restore (`4cb408c86`):**
  - Added tiny `getVrmaDuration()` accessor to `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` (39,935 B, `< 40,960` B).
  - Extracted shared framing/raycast/prop-hide/renderer-restore/blit helpers in `quad-capture.ts` (preserving `1024×1024` `captureQuad`), added `sequence-capture.ts` and `capture-evaluator.ts` implementing Contact Sheet layouts (`<= 2048×2048` and Decision 7 `1024×528` single-frame sizes), uniform/explicit sampling with the Decision 3 loop-end rule (v2 full & partial `loop: [a, b]`, VRMA unrounded duration, v1 looping), no-clip single-frame fallback (including `quad` / `captureQuad` metadata), one-shot locked camera framing, single reused `WebGLRenderTarget`, and `finally` restore through the workspace refresh/apply path (`workspace.ts` 38,985 B, `< 40,960` B).
  - Extended `capture-controller.ts`, `bridge.ts`, and `studio-context-chip.ts` for SSE validation/routing and multipart metadata upload with zero new user-facing toolbar buttons or i18n keys.
- **Real Chromium E2E & Verification (`709ed61b3`):**
  - Extended `agents-plugin-tool/internal/wsdashboard/companion_rig_studio_4pane_browser_test.go` and `testdata/companion-rig-studio-phase3.browser.cjs` for paused dirty-draft `frames: 4, view: "front_side", hide_props: true` (`2048×1008`) and active-playing `times_sec: [0, 0.5, 1.0], view: "current"` (`1024×1008`) with Go-decoded label-excluded frame pixel variation checks and exact state/playback restoration.
  - Verification passed:
    - `npm --prefix agents-plugin-tool/frontend ci && npm --prefix agents-plugin-tool/frontend run verify`: 1,049 passed, 2 existing opt-in browser skips, 0 failures; `npm run build` produced 30 bundles (removed `node_modules` and untracked bundles before committing).
    - `WS_PLAYWRIGHT_MODULE=... go -C agents-plugin-tool test -v -timeout 10m -run '^TestCompanionRigStudio4PaneBrowser$' ./internal/wsdashboard`: PASS (`64.24s`, package `65.266s`, zero console/page errors).
    - `go -C agents-plugin-tool test -race ./internal/mcp -run 'TestStudio|TestRigStudio|TestCompanion|TestToolsGeneratedFreshness|TestGeneratedToolsMutationIsolation|TestListedToolSchemasFitByteCap'`: PASS (`20.368s`).
    - `go -C agents-plugin-tool test -race ./internal/wsdashboard -run 'TestCompanionStudio|TestCompanionRig'`: PASS (`9.191s`).
    - `go -C agents-plugin-tool test -race ./internal/wsagent -run 'TestRigStudio|TestCompanion'`: PASS (`4.847s`).
    - `go -C agents-plugin-tool test -race ./cmd/ws-mcp -run 'TestCompanion|TestRigStudio|TestStudio'`: PASS (`17.331s`).
    - `GOOS=windows go -C agents-plugin-tool vet ./...`: PASS; all non-exempt edited files `< 40,960` B and LF-only; `agents-plugin-tool/go.mod` unchanged (`go 1.23.0`); `agents-plugin-wsflow/runtime.json` untouched; zero `time.Sleep` added.
    - Independent `code-review-lite:review:medium` over `55b3e38c2..709ed61b3`: clean (0 blocking findings).
- **Decisions:** None deviating from ticket Decisions 1–7. Note: pre-existing `TestToolsGoldenParity` (`golden=162/current=163`, missing Phase 1 `studio.capture` on fork base `55b3e38c2`) and unrelated pre-existing `internal/wsdashboard` failures were not modified out of scope.
