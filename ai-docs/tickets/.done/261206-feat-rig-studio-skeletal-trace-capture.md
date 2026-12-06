---
title: "Rig Studio 에이전트용 구간 스켈레톤 모션 리본 캡처(skeletal-trace) 모드"
related:
  261205-feat-rig-studio-snapshot-pencil-markup-and-zoom: capture pipeline
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c4e16d24767a4595
sage-review-completeness-reviewed: c4e16d24767a4595
completed: 2026-12-06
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
     - `trace_bones?: "key" | "full"` (default `"key"`; rejected if provided without `overlay: "skeletal_trace"`, symmetric with `trace_steps` *(auto-confirmed (2455))*)
   - *Compatibility verdict (corrected by lead steer, Review Sweep 39 R-I2; patch-safe, no T3 boundary, per `ai-docs/manuals/release-compatibility.md` "Tools and Protocol Mapping"):*
     1. Legacy `studio.capture` calls without `overlay` / `trace_steps` / `trace_bones` work unchanged (**T0**).
     2. Older daemons do **not** ignore the new arguments: the `studio.capture` input schema in `agents-plugin-tool/internal/mcp/tools_generated.go` declares no `additionalProperties`, so `schemaClosed` (`agents-plugin-tool/internal/mcp/tool_arguments.go`) treats it as closed and `precheckToolArguments` refuses unknown keys before the handler runs. External callers capability-gate on `tools/list` (or retry without the overlay arguments after an unknown-argument refusal). The embedded Rig Studio Agent prompt (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`) ships in the same binary as `tools_generated.go`, so it never sends `overlay` to an older daemon.
     3. Older frontend tabs ignore unrecognized SSE fields (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-controller.ts:31-56`) and upload without `overlay`, falling back to ordinary single/sequence PNG capture plus the daemon's `skeletal_trace overlay not rendered` note (**T1**).
   - **Response `overlay` reporting (required, additive)**: When the frontend actually renders the trace, it sends an `overlay=skeletal_trace` upload form field. The daemon validates that field (`none | skeletal_trace`, absent = `none`) without touching upload `mode` validation, and copies it into `CompanionStudioCaptureResult` and `lastCapture` as an `overlay` field that is present only when a trace was rendered. When the request asked for `skeletal_trace` but the upload carries no `overlay` (an older pre-overlay tab, or the Decision 7 skip), the daemon appends a `skeletal_trace overlay not rendered` note. It skips that note when the upload note already reports the skip, following the existing `waiter.multiFrame` legacy-fallback note (`companion_studio_capture.go:351-356`). This lets the agent tell a rendered trace from a skipped one.
   - *Rejected:* Adding `mode: "skeletal-trace"` to the upload contract (breaks older daemons with `400 invalid mode`, which would create a T3 boundary).
4. **Pose-only sub-stepping + Canvas 2D projection via each tile's exact camera**:
   - Evaluate `trace_steps` uniform sub-steps across each interval `[t_{k-1}, t_k]` using the shared `capture-evaluator.ts:12-23` path (supporting Clip V2, VRMA, and legacy clips) inside the existing single synchronous capture transaction. No stage suppression hook is added: the stage's `requestRender()` / `markActive()` (`dashboard-companion-rig-studio-stage.js:143-151`) only set a flag and schedule an animation frame, and that frame cannot fire during the synchronous capture (`captureSequence` already relies on this). The only WebGL draws are the per-tile ghost renders, which tests verify by counting `renderer.render` calls.
   - Collect world-space positions of normalized humanoid bones via `vrm.humanoid.getNormalizedBoneNode` + `getWorldPosition` after `updateMatrixWorld(true)` (`dashboard-companion-rig-studio-stage.js:687-709,743-755`, preserving VRM 0.x conjugation handling).
   - Project 3D joint positions through the exact camera used for that tile (perspective clone for `current`, generated orthographic cameras for `front`/`side`/`top` per `quad-capture.ts:186-200`; extend `CaptureCamera` or expose a camera projection helper cleanly). The perspective `current` tile renders into a centred letterboxed sub-viewport (`sequence-capture.ts` / `quad-capture.ts` `index === 0` viewport branch), so its NDC coordinates map onto that sub-rectangle, not the full tile.
   - Draw tapered ribbons, ghost sticks, end-pose skeleton, joint nodes, and jitter highlights on Canvas 2D for crisp anti-aliased variable-width ribbons without WebGL 1px line-width limits.
   - *Rejected:* Three.js `LineBasicMaterial` scene geometry (WebGL 1px line cap on Metal/ANGLE + scene mutation/disposal overhead); projecting with the live perspective camera alone (incorrect for orthographic `front`/`side`/`top` views).
5. **Interval partitioning semantics**:
   - **`frames: N` (with optional `start_sec`/`end_sec`, defaulting to `[0, duration]`):** Partition `[rangeStart, rangeEnd]` into `N` contiguous intervals `[t_0, t_1], [t_1, t_2], ..., [t_{N-1}, t_N]`. Tile `k` (1-indexed) traces `[t_{k-1} -> t_k]`, renders the ghost avatar and crisp skeleton at `t_k`, and stamps the tile label `#k  <t_{k-1}>s → <t_k>s`.
   - **Explicit `times_sec: [t_0, t_1, ...]`** (Go validation already requires `2..cap` entries, `companion_studio_capture_options.go` `ValidateCompanionStudioCaptureOptions`): Tile `0` traces `[max(0, t_0 - lookback), t_0]` with `lookback = t_1 - t_0`, and tile `k >= 1` traces `[t_{k-1} -> t_k]`.
   - **Unordered or duplicate `times_sec`** *(auto-confirmed (2451))*: Requested order is preserved, as `resolveSequenceTimes` already does. When a tile's predecessor is not strictly earlier (`t_{k-1} >= t_k`, or `t_1 <= t_0` for tile 0's lookback), that tile traces the fallback lookback `[max(0, t_k - min(0.25, duration * 0.15)), t_k]`, so ribbons always run forward in time toward the sharp `t_k` pose. *Rejected:* rejecting unordered `times_sec` (narrows an input the current contract accepts); tracing backward in time (inverts the thin-to-bold taper semantics).
   - **Single-frame capture (no `frames` and no `times_sec`):** Traces `[max(0, currentTime - 0.25), currentTime]` (or `[0, min(0.25, duration)]` when `currentTime === 0`). In trace mode this includes the default single-frame `quad` view that today goes through `captureQuad`. That path runs inside the evaluator's `begin()` / restore, and the ghost avatar and sharp end skeleton are evaluated at `t_k = currentTime`, not taken from the live pose. This keeps ribbons and end pose on the same committed-asset track, so an unsaved draft or manual pose cannot create a false break.
   - **Clamp, loop end, and reported times** *(auto-confirmed (2452))*: Interval endpoints go through the existing `resolveSequenceTimes` clamp and loop pre-wrap rules (endpoints within `[0, duration]`; looping clips cap endpoints at `loopEnd - 0.001`), and the `frames` partition uses `N + 1` boundaries across that resolved `[lo, hi]`. Sub-steps stay inside each resolved interval and never wrap across the loop seam. `frameTimesS` reports each tile's end timestamp `t_k`, and the existing clamp / loop-adjust notes carry through. *Rejected:* wrap-around tracing across the loop seam (the seek evaluators do not model the wrap, so the seam would render as a false jitter spike).
6. **Visual encoding for VLM readability**:
   - **Color separation by side:** Left limbs (`leftShoulder..leftHand`, `leftUpperLeg..leftFoot`) = Cyan (`#38bdf8`); Right limbs = Amber/Orange (`#fb923c`); Center/Spine/Head (`hips`, `spine`, `chest`, `upperChest`, `neck`, `head`) = Mint/White (`#e2f8f0`).
   - **Temporal taper & opacity ramp:** Ribbons start thin and faint at `t_{k-1}` (`alpha ~ 0.12`, width `~1.5px`) and ramp smoothly to bold and opaque at `t_k` (`alpha = 1.0`, end skeleton lines `~2.5-3.0px`, joint dots `~3.5-4.5px`).
   - **Key-bone ribbons (`trace_bones: "key"`, default):** Draw the full connected humanoid stick skeleton at `t_k`, while drawing motion ribbons for key limbs/extremities (`hips`, `chest`, `head`, `leftShoulder`, `leftLowerArm`, `leftHand`, `rightShoulder`, `rightLowerArm`, `rightHand`, `leftLowerLeg`, `leftFoot`, `rightLowerLeg`, `rightFoot`) to prevent visual spaghetti. `trace_bones: "full"` draws ribbons for all present normalized humanoid bones.
   - **Direction-reversal / jitter spike accent:** When consecutive sub-step displacement vectors above a small pixel noise floor (e.g., `>= 1.5px`) reverse sharply (`dot(dir_prev, dir_next) < -0.25`), highlight that ribbon segment/vertex in Magenta/Red (`#f43f5e`) with a small tick marker so jitter and IK snaps are immediately visible.
7. **No evaluable clip → ordinary capture with a note** *(auto-confirmed (2453))*: When `createCaptureEvaluator` returns `undefined` (no selected item, no loaded VRMA, or no sampler), `overlay: "skeletal_trace"` degrades to the existing ordinary single/sequence capture path. The result note gains `skeletal_trace skipped: no evaluable clip selected`, and the response carries no `overlay` field. *Rejected:* rendering ghost + end skeleton without ribbons (looks like a trace result but carries no motion information).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- **Applicable manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`)
  - `ai-docs/manuals/companion-pet-rigging.md` (Studio capture documentation)
- **File size & modularity:** Keep every modified or created hand-authored file strictly `< 40,960 bytes` (the `git.merge_size_soft_bytes` default). Generated outputs are exempt *(auto-confirmed (2454), announced)*: `.gitattributes` already marks `agents-plugin-tool/internal/mcp/tools_generated.go` `-ws-size-guard-bytes` (about 318 KB today), and frontend bundles are git-ignored build output. `dashboard-companion-rig-studio-stage.js` is already 40,049 bytes (under 1 KB of headroom), so its change stays a minimal accessor (for example `humanoid: vrm.humanoid` or a normalized-bone-node getter added to `getCaptureInputs()`). Bone sampling, projection, and drawing live in TS modules. Place trace sampling, projection, jitter detection, and Canvas 2D drawing in dedicated modules (e.g., `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/skeletal-trace.ts` and `skeletal-trace-render.ts`) rather than bloating `sequence-capture.ts` or `quad-capture.ts`.
- **Line endings & repo hygiene:** LF-only; never edit `.gitattributes`.
- **Deterministic pose sampling & clean state restoration:** Seek evaluation uses `vrm.update(0)` (`dashboard-companion-rig-studio-stage.js#L708-L709, dashboard-companion-rig-studio-stage.js#L925-L931`), so `skeletal_trace` intentionally measures deterministic keyframe/IK humanoid bone trajectories (excluding elapsed physical spring-bone simulation). Run sub-steps inside the synchronous capture transaction (no extra stage hooks, per Decision 4) and restore the stage's original playback time, camera, and helper visibility in `finally` even on errors.
- **Backdrop & color parity:** Composite the ghost avatar (~20–25% alpha) + skeleton + ribbons cleanly over the capture backdrop that the tile renderer already uses. No `BackgroundSpec` exists on this branch, and `sequence-capture.ts` clears tiles to `0x16181d`. If a unified backdrop or sRGB capture conversion lands first, follow it.
- **Codegen sync:** Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` from `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts` via `go generate` (`internal/mcp/server_schemas.go` `//go:generate go run ../../cmd/ws-toolgen`) and commit both. Frontend bundles under `agents-plugin-tool/internal/wsdashboard/assets/generated/` are git-ignored build output: build them locally for browser tests and never commit them (`frontend-typescript.md`).

## Prior Art

- `agents-plugin-tool/internal/mcp/studio_tools.go#L125-L205` — `parseStudioCaptureOptions` MCP option parsing.
- `agents-plugin-tool/internal/wsdashboard/companion_studio_capture_options.go:25-87` — Go capture option validation and frame caps (`quad: 4`, `front_side: 6`, single view: `12`).
- `agents-plugin-tool/internal/wsdashboard/companion_studio_events.go:296-317` — `studio-capture` SSE payload dispatch.
- `agents-plugin-tool/internal/wsdashboard/companion_studio_capture.go:50-70,225-260,351-355` — upload metadata validation (`mode: single|sequence`) and legacy fallback note.
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-evaluator.ts:12-23` — unified Clip V2 / VRMA / legacy pose evaluator.
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sequence-capture.ts:24-97` & `quad-capture.ts:20-29,186-221` — sequence timestamp resolution, camera factory (`current`/`front`/`side`/`top`), and capture state save/restore.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js:663-755,846-852` — `getNormalizedBoneNode`, `getWorldPosition`, `getCaptureInputs`.
- `agents-plugin-tool/cmd/ws-mcp/companion_studio.go:12-30` — embedded Rig Studio agent system prompt.

## Prior Decisions

- 4cb408c86 (2026-12-05, commit): "Use one synchronous offscreen capture transaction and one reused target so camera transforms remain fixed across animation samples and renderer/workspace restoration runs after partial render failures." — bearing: constrains
- 7ae5be46d (2026-12-01, commit): "Use one rig bridge for world anchors, arm/head IK, prop placement, and ordered face/spring/eye callbacks. Measure the legacy chest offset from the current rig matrix." — bearing: constrains
- 9f46b6adf (2026-11-29, commit): "Owner-approved (1809)=a scope for Control-Rig Studio P0-P2 frame performance optimizations and pure in-memory slice Undo/Redo." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/studio_tools.go, agents-plugin-tool/internal/wsdashboard/companion_studio_capture_options.go, agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/skeletal-trace.ts |
| scope.surface | cross-module | studio.capture optional arguments cross MCP, Go SSE and frontend capture |
| scope.new_public_symbol | no | existing studio.capture tool and upload endpoint; new optional fields rather than a new tool |
| scope.new_type_contract | yes | overlay, trace_steps and trace_bones extend MCP arguments, Go options and SSE payload |
| scope.test_surface | new-files | Phase 1 names dedicated skeletal-trace.test.ts plus existing studio_tools_test.go and companion_studio_capture_test.go |
| complexity.reuse_points | confirmed | capture-evaluator.ts, captureCameras and saveCaptureState in quad-capture.ts, sequence-capture.ts read |
| complexity.side_effect_risk | high | dense seeks mutate live stage pose, gizmos and render scheduling before restoration |
| risk.correctness | high | interval endpoints, loop wrapping, camera letterboxing and world projection must agree |
| risk.fit | moderate | new TS modules bridge legacy stage methods and the shared capture queue |
| risk.test | high | real VRM Chromium pixel assertions and pose restoration span Go, TS and WebGL |
| risk.security_or_contract | moderate | additive MCP/SSE/upload metadata must preserve old-tab fallback and upload validation |

## Phases

### Phase 1: Implement `skeletal_trace` overlay mode end-to-end across MCP/Go, Frontend capture, and Studio Agent docs

1. **MCP & Go options / SSE / metadata (T0/T1):**
   - Extend `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts` and regenerate `tools_generated.go` to expose optional `overlay?: "none" | "skeletal_trace"`, `trace_steps?: number`, and `trace_bones?: "key" | "full"` on `studio.capture`.
   - Parse and validate the new optional fields in `studio_tools.go` and `companion_studio_capture_options.go` (defaulting `overlay` to `"none"`, `trace_steps` to `12` with bounds `4..24`, `trace_bones` to `"key"`; reject invalid enum values or out-of-range `trace_steps`).
   - Forward `overlay`, `trace_steps`, and `trace_bones` in the `studio-capture` SSE payload (`companion_studio_events.go`).
   - Keep upload `mode` strictly `"single" | "sequence"` (`companion_studio_capture.go`). Accept and validate the additive `overlay` upload form field, copy it into `CompanionStudioCaptureResult` / `lastCapture`, and append the `skeletal_trace overlay not rendered` note per Decision 3's response-reporting rule.
2. **Frontend pose-only sub-stepper & Canvas 2D ribbon compositor:**
   - Extend `capture-controller.ts` SSE parsing to forward `overlay`, `trace_steps`, and `trace_bones`.
   - Expose a minimal normalized-bone accessor on the stage's `getCaptureInputs()` (stage file headroom per Constraints). Implement the world-position reader and the camera-to-viewport 2D projection (including the letterboxed `current` sub-viewport) in TS, without leaking live gizmos or adding stage render hooks.
   - Send the `overlay=skeletal_trace` upload form field only when the trace was actually rendered (Decision 3), and the Decision 7 skip note otherwise.
   - Implement `skeletal-trace.ts` (interval partitioner for `frames`, `times_sec`, and single capture; pose-only sub-step collector; 3D->2D projection; direction-reversal jitter detector) and `skeletal-trace-render.ts` (20–25% ghost avatar compositing + side-colored tapered ribbons + sharp `t_k` humanoid skeleton sticks & joints + magenta jitter reversal markers + `#k  t0s → t1s` interval label).
   - Wire into `sequence-capture.ts` and `quad-capture.ts` so `skeletal_trace` works across all existing `view` presets (`quad`, `front_side`, `current`, `front`, `side`, `top`) and frame caps.
   - Rebuild generated frontend assets locally (`npm run build` under `agents-plugin-tool/frontend/`) for browser tests; the output stays uncommitted.
3. **Studio Agent prompt & manual update:**
   - Update `agents-plugin-tool/cmd/ws-mcp/companion_studio.go` and `ai-docs/manuals/companion-pet-rigging.md` to document `overlay: "skeletal_trace"` (plus `trace_steps` / `trace_bones`) as the go-to diagnostic capture for detecting inter-frame jitter, IK snaps, and motion-arc kinks. Include reading guidance: a single reversal highlight at a motion extreme (end of a wave swing or a nod) is a normal direction change, while repeated zigzag highlights along one ribbon indicate jitter. This keeps the agent from "fixing" correct motion.
4. **Verification:**
   - Go unit tests: `studio_tools_test.go`, `companion_studio_capture_test.go` covering option parsing, validation errors (including `trace_steps` / `trace_bones` without `overlay: "skeletal_trace"`), SSE payload propagation, `overlay` upload field validation and its copy into the result / `lastCapture`, and backward compatibility (an old frontend upload without `overlay` for a trace request yields the `skeletal_trace overlay not rendered` note; upload `mode` stays `single`/`sequence`).
   - Frontend unit tests: dedicated `skeletal-trace.test.ts` covering interval partitioning (`frames` with `N + 1` boundaries, `times_sec` including unordered/duplicate fallback lookback, single, clamp and loop pre-wrap endpoints, `frameTimesS` = tile end times), the no-evaluator fallback note, key vs full bone selection, orthographic & perspective 3D->2D projection (including the letterboxed `current` sub-viewport mapping), jitter reversal detection (smooth arc produces 0 jitter spikes; oscillating trajectory triggers reversal highlights), single-frame trace end pose taken from the evaluator at `currentTime` inside `begin()`/restore, and pose-only sub-stepping without intermediate WebGL draws (`renderer.render` call count equals tiles × angles).
   - Headless Chromium / browser integration test (extending `companion_rig_studio_4pane_browser_test.go` or sibling browser test) verifying a real `studio.capture` with `overlay: "skeletal_trace"` produces a non-empty PNG with distinct skeleton/ribbon pixels, ghosted avatar visibility, zero console errors, and clean stage state restoration.
   - Run `go test` on affected packages (`internal/mcp`, `internal/wsdashboard`, `cmd/ws-mcp`), `GOOS=windows go vet`, and frontend `npm run verify` (typecheck + tests) + `npm run build`.

### Result (504f43784) - 2026-12-06

Landed on `impl/develop/sleep-sage-afoot` (`7c30dff12..504f43784`):

- **Spine (`22b855c35`):** capture types gained `CaptureOverlay` / `TraceBones`, the `SequenceRequest` trace fields, `SequenceResult.overlay`, camera matrices on `CaptureCamera`, and `QuadCaptureInputs.humanoid`. The stage `getCaptureInputs()` gained only `humanoid: vrm.humanoid` (stage file 40,073 B, under the 40,960 B cap).
- **MCP/Go/docs (`c005f01df`):** `03_studio.d.ts` and the regenerated `tools_generated.go` expose `overlay` / `trace_steps` / `trace_bones`. The `tools_golden.json` fixture changed only for `studio.capture`.
  - **Option validation:** `companion_studio_capture_options.go` applies defaults and the 4..24 bound, and rejects trace fields without `overlay: "skeletal_trace"`.
  - **SSE:** the `studio-capture` payload sends the effective `trace_steps` / `trace_bones` values.
  - **Upload:** the `overlay` field is validated and copied into the result and `lastCapture`, and upload `mode` stays `single|sequence`.
  - **Note:** a trace request whose upload lacks `overlay` gets the `skeletal_trace overlay not rendered` note, unless the upload note already contains `skeletal_trace skipped`.
  - **Docs:** the Studio Agent prompt (`cmd/ws-mcp/companion_studio.go`) and `companion-pet-rigging.md` document the overlay, plus reading guidance: one reversal at a motion extreme is normal; a repeated zigzag is jitter.
- **Ticket correction (`c5820117b`):** Decision 3's compatibility verdict now states that older daemons refuse the new args (closed schema / `precheckToolArguments`). Legacy calls are T0; old frontend tabs ignore the additive SSE fields, get the daemon note, and are T1.
- **`skeletal-trace.ts` (`a13723c85`):** pure functions for interval planning (`frames` N+1 boundaries, `times_sec` with fallback lookback, single), key/full bone selection with anatomical edges, pose-only `sampleTrace`, letterbox-aware projection with view depth, and reversal detection.
- **`skeletal-trace-render.ts` + wiring (`535621712`, `84ab9bbfa`):**
  - **Compositing:** a ghost avatar at 0.22 alpha, side-coloured tapered ribbons, magenta reversal segments and rings, and the haloed end skeleton (sticks and joints), all painted far to near by view depth.
  - **Labels:** each tile is labelled `#k  t0s → t1s`.
  - **Wiring:** `sequence-capture.ts` and `quad-capture.ts` run the trace inside the evaluator `begin()`/restore transaction for every `view`, with one WebGL render per tile and angle. `capture-controller.ts` parses the SSE fields and sends `overlay=skeletal_trace` only when the trace rendered.
- **Chromium acceptance (`0219c77bd`, `8849ea2c9`, `504f43784`):** a real `studio.capture` exercises `front_side` key, `current` full with 6 steps, and a non-zero single quad. It checks the decoded per-tile palette (side tiles require the near-side palette only), compares the faint ghost pixel by pixel against an ordinary capture, and checks state and playback restoration and zero console errors.

Verification:
- `npm --prefix agents-plugin-tool/frontend run build`: exit 0
- `npm --prefix agents-plugin-tool/frontend run verify`: exit 0 (1298 pass, 0 fail, 2 skipped)
- `go -C agents-plugin-tool generate ./internal/mcp/`: no diff
- `GOOS=windows go -C agents-plugin-tool vet ./...` and native `vet` of `internal/wsdashboard`, `internal/mcp` and `cmd/ws-mcp`: exit 0
- `go -C agents-plugin-tool test ./internal/mcp/ -count=1 -timeout 30m`: ok (795 s)
- `go -C agents-plugin-tool test ./cmd/ws-mcp/ -count=1`: ok (226 s)
- `go -C agents-plugin-tool test ./internal/wsdashboard/ -run 'Studio|Capture'`: ok, apart from one skipped pre-existing failure (below)
- Playwright `TestCompanionRigStudio4PaneBrowser`: PASS (65.7 s), including the `PASS skeletal_trace capture` line
- Hygiene: LF only, no new `time.Sleep`, `git diff --check` clean
- `code-review-lite`: clean (no findings)

Decisions:
- **Single-capture trace end pose:** the interval end, which is the playhead. At playhead 0 the interval is a forward preview `[0, min(0.25, D, loop cap)]`, and the end pose is that interval's end.
- **Malformed SSE trace fields:** the frontend guard degrades instead of dropping the command. An unknown overlay falls back to an ordinary capture; bad steps or bones fall back to their defaults.
- **Missing humanoid:** a missing humanoid, or zero traceable bones, gives `skeletal_trace skipped: humanoid unavailable`.
- **Painter order:** depth-ordered far-to-near painting was added after the Chromium side view showed the right limbs painting over the left in symmetric poses.
- **Go test file:** the Go trace coverage lives in a new `companion_studio_capture_trace_test.go` rather than `companion_studio_capture_test.go` (cosmetic).
- **Generated outputs:** frontend bundles and package assets were built locally and not committed.

Pre-existing, out of scope:
- Develop commit `b67d50dd3`, an ancestor of the base, replaced `phone_check`'s FK arm bones with IK. That breaks three tests whenever generated bundles and Playwright are present: `TestRigStudioClassicNodeSuites/frontend-companion-phone-grip.test.js`, `TestCompanionVrmPhase2StudioBrowser` (phone not held) and `TestCompanionRigStudioCoauthorBrowser` (`Invalid AST path` on `phone_check`).
- This branch touches no phone, prop, clip or coauthor paths.
