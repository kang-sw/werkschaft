---
title: "리그 스튜디오 레이어드 리플레이 캡처 (Mode D 결정론적 시퀀스·이벤트·UI 버튼)"
related:
  261201-epic-ws-companion-clip-v2-animation-system: companion Rig Studio capture surface
  261221-feat-companion-sm-ephemeral-memory: ephemeral memory isolation during replay
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 617cc89e87300483
sage-review-completeness-reviewed: 617cc89e87300483
completed: 2026-12-21
---

# Studio Layered Replay Capture (Deterministic Mode D Sequence, Events, and UI Button)

## Background

Solo `studio.capture` samples the selected asset; its clip-v2 branch scrubs via `stage.applyClipV2(asset, t, 0)` (`createCaptureEvaluator` in `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-evaluator.ts#L6-L35`; separate branches seek VRMA or sample legacy clips), so neither headless companion pack agents nor Rig Studio authors can deterministically capture multi-layer silhouettes (base + overlay clips + fades), `clip:mark` timing, or mark-driven spawn/despawn alignment.

Owner approved WB `studio-layered-replay-capture` `(6326)=a` (`p159`, `e4969`, 2026-12-21): preserve existing solo `studio.capture` behavior 100%, add explicit opt-in additive MCP input (`T0`) for deterministic `times_sec` sampling of a recorded Mode D state-machine run returning a contact sheet plus timestamped event payload, and add a Mode D Studio UI button.

## Decisions

- `(6326)` [confirmed, WB `studio-layered-replay-capture` `e4969`]: Preserve solo `studio.capture` behavior 100%; add explicit opt-in MCP input (`T0 additive`) for deterministic `times_sec` sampling of a recorded Mode D run returning a contact sheet plus timestamped event payload, and add a Mode D Studio UI button.
  - Rejected: UI-button-only with unchanged MCP schema (blocks headless pack-agent alignment verification).

- `(6340)` [auto-confirmed technical]: **Flat additive MCP input contract and validation caps** (`agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `studio_tools.go`, `companion_studio_capture_options.go`, `companion_studio_events.go`):
  ```ts
  // Additive optional fields on studio.capture args (all omitted/false => 100% existing solo behavior)
  type StudioLayeredInputEvent = {
    at_sec: number;                     // finite, 0 <= at_sec <= effectiveDurationSec
    kind: string;                       // non-empty trimmed string, <= 64 chars
    payload?: Record<string, unknown>;  // optional JSON object payload
  };

  // Added to StudioCaptureArgs:
  // layered?: boolean;
  // layered_events?: StudioLayeredInputEvent[]; // max 64 events
  // layered_preset?: "smoke";                   // runs SMOKE_SEQUENCE from sm-smoke.ts
  // layered_duration_sec?: number;              // optional horizon; default max(times_sec)
  ```
  Validation rules in `ValidateCompanionStudioCaptureOptions` (mirrored in `createCaptureCommandGuard`):
  - `layered_events`, `layered_preset`, and `layered_duration_sec` require `layered: true`.
  - `layered_events` and `layered_preset` are mutually exclusive. When neither is supplied with `layered: true`, the reset SM runs pure elapsed progression from `t = 0` with no injected external events.
  - `layered: true` is mutually exclusive with `overlay: "skeletal_trace"`, `trace_steps`, `trace_bones`, `frames`, `start_sec`, and `end_sec`.
  - `layered: true` requires `times_sec` with `2 <= len(times_sec) <= viewLimit` (`quad`: 4, `front_side`: 6, single views: 12), each value finite in `[0, 30.0]`, and **non-decreasing** (`times_sec[i] >= times_sec[i-1]`), because SM/mixer/spawn `seq` state is forward-only and cannot rewind.
  - `layered_duration_sec`, when provided, must be finite and satisfy `max(times_sec) <= layered_duration_sec <= 30.0`. Capping simulation duration at `30.0s` bounds work to at most 600 fixed 50ms SM ticks. Wall-clock completion and cancellation are governed separately by (6354).
  - Simulation clock is a replay-only explicit UTC epoch (`2026-01-15T10:00:00Z`); reuse the smoke sequence with timestamp rebasing per (6352).
  - Rejected: nested config object (inconsistent with existing flat `studio.capture` arguments); allowing `times_sec` up to 600s in layered mode (12,000 worker round-trips exceed the 30s capture deadline).

- `(6341)` [auto-confirmed technical]: **Deterministic forward-only simulation, spawn TTL stepping, and live-state isolation**:
  - Place the replay driver and mixer/event diff collector in new dedicated module(s) under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` (e.g. `layered-replay-capture.ts`), keeping `workspace.ts` (already 40,539 B) at or below its current size and keeping `sm-session.ts` changes limited to a narrow replay seam.
  - Construct an isolated replay instance of the currently bound pack's loaded SM (or a fresh builtin engine when the pack uses builtin/inherited default, matching `sm-session.ts` `engine()`), with isolated/manual mixer scheduling per (6356) and contract branching per (6358). If the SM is still loading or unavailable, fail cleanly (`captured: false` with an explicit `note` rather than hanging).
  - Isolation and restore (guaranteed in `finally`):
    - Hold the live 20Hz update ticker and mixer scheduled frame without resetting the live engine/driver. Replay has no live memory sink and never mutates live RAM memory or mirrors to the daemon. Preserve the live script closure, mixer timing/state, `sim` ctx, `clockOverride`, `pendingLaptopSwap`/`pendingSwapEpoch`, `markSignals`, and live playhead/playing/selected-bone state; restore execution in `finally` per (6356).
    - Expose `frameSpawns?(dtSec: number): void` and `setSpawnsSuspended?(suspended: boolean): void` on the Rig Studio stage bridge (`bridge.ts` + `dashboard-companion-rig-studio-stage.js`). During replay, call `setSpawnsSuspended(true)` so the live stage rAF loop cannot double-age sprites between `stepUpdate` worker round-trips; call `clearSpawns("reset")` before replay starts and again on restore.
  - Clip & sticker readiness: add a `ready(clips: string[]): Promise<void>` await seam on `sm-stage-driver.ts` (reusing `warmClip`) so every base/overlay clip referenced by a mixer state is loaded before sampling tiles; if any referenced sticker texture is still loading (`dashboard-companion-vrm-spawn.js`), perform a bounded readiness await before tile render and record any still-unloaded texture in `note`.
  - Forward-only stepping loop:
    - Start a clean isolated replay generation and advance in fixed `50ms` SM ticks (update contract: `stepUpdate(50, stepEvents, ctx)`; builtin/legacy: `onEvent`/`tick` plus simulation-time legacy beat adaptation per (6358); with `replayUtcClockMs + simMs` per (6352)), injecting any `layered_events` with `at_sec` in `(prevSimSec, simSec]` (and `t == 0` on tick 0) and routing replay-fired `clip:mark` events back into subsequent SM ticks without requiring `panelActive`.
    - For each 50ms SM tick, apply the resulting `MixerState` to the mixer driver, await clip readiness, and sub-step `mixerDriver.step(dt)` followed by `stage.frameSpawns(dt)` (preserving the exact live order at `dashboard-companion-rig-studio-stage.js` where `spawns.frame(dt)` runs immediately before camera render), splitting steps at requested `times_sec` boundaries so each sampled tile lands on its exact requested timestamp; zero/duplicate timestamps do not advance time per (6356).
    - Capture each tile through the existing `captureSequence` contact-sheet/tile pipeline (`quad`, `front_side`, or single view).
  - Rejected: best-effort wall-clock spawn ageing during replay (breaks deterministic spawn alignment validation); reusing random-access `SequenceEvaluator.evaluate(t)` seek semantics (cannot replay forward-only SM/spawn `seq` state).

- `(6342)` [auto-confirmed technical]: **Additive event timeline schema and multipart upload budget**:
  ```ts
  type CompanionStudioLayeredEvent =
    | { t_sec: number; type: "layer"; lane: string; clip: string; action: "enter" | "exit" | "change"; seq?: number }
    | { t_sec: number; type: "fade"; lane: string; clip: string; phase: "in" | "out" | "crossfade"; weight: number }
    | { t_sec: number; type: "mark"; clip: string; mark: string; lane?: string; payload?: Record<string, unknown> }
    | { t_sec: number; type: "spawn"; id: string; action: "spawn" | "despawn"; kind?: string; asset_id?: string; anchor?: string; seq: number; ttl_ms?: number };
  ```
  - Collect `layer` and `fade` transitions from per-step `driver.mixerState()` diffs (`layered-mixer.ts`), `mark` events from the replay `onMark` tap, and `spawn` events from mixer emissions reconciled with actual renderer lifecycle observations per (6357), covering natural expiry, owner changes and eviction without duplicates.
  - Cap recorded events at `256` entries and `64 KiB` serialized JSON; set `layered_events_truncated: true` if either cap is exceeded.
  - Upload (`POST /api/companion/studio/capture`): add `layered` (`"1"`), `layered_events` (JSON array), and `layered_events_truncated` (`"1"` when true) multipart fields; see (6355). In Go `companionStudioReadCapture` (`companion_studio_capture.go`), allow up to `64 KiB` specifically for the `layered_events` part (and raise total multipart body cap by `64 KiB` accordingly) while keeping all other non-image metadata parts capped at `1 KiB`.
  - Add `Layered bool` (`json:"layered,omitempty"`), `LayeredEvents []CompanionStudioLayeredEvent` (`json:"layered_events,omitempty"`), and `LayeredEventsTruncated bool` (`json:"layered_events_truncated,omitempty"`) to `CompanionStudioCaptureResult` and `companionStudioCaptureMeta`, then regenerate `internal/mcp/tools_generated.go`.

- `(6343)` [auto-confirmed technical]: **Mode D Studio UI button and preview**:
  - Add a Mode D layered replay capture button (`data-sim-action="layered-capture"`) beside Run/Stop in `sm-panel.ts` (`#studioSim` top controls), sharing the existing capture controller serial queue and busy-button synchronization.
  - Add i18n key `js.companion.rig_studio.author.sim.layered_capture` (and any preview copy/summary label) to all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` files.
  - Clicking the button runs deterministic layered replay using `layered_preset: "smoke"` sampled across 4 evenly spaced timestamps (within the `<= 30s` cap) in `front_side` view. When Studio chat is available, it stages via the existing capture upload path; when chat is unavailable (or upload fails), `showCapturePreview` renders the contact sheet alongside an expandable/copyable JSON view of `layered_events`.

- `(6344)` [auto-confirmed announced, `ai-docs/manuals/release-compatibility.md`]: **Compatibility Tier: T0 (transparent) / T1 display-degraded on older Rig Studio tab**:
  - Old caller -> new binary: optional fields omitted; solo `studio.capture` path is 100% unchanged (`companion_studio_capture_options.go:38-47`, `tool_arguments.go:127-159`).
  - New caller (`layered: true`) -> old binary: closed generated schema precheck refuses `unknown argument` before handler execution (`tool_arguments.go:161-171`, `do_tool.go:162-167`).
  - New daemon (`layered: true`) -> old Rig Studio tab: old `createCaptureCommandGuard` ignores unknown SSE keys (`capture-controller.ts:77-98`) and uploads a solo PNG without `layered=1` upload metadata; daemon tracks `layered: true` on the pending capture waiter and, when upload metadata lacks `layered=1`, sets degraded note `"layered replay not rendered (older Rig Studio tab)"` while returning the PNG (matching the `skeletal_trace` precedent at `companion_studio_capture.go:364-376`).
  - New tab -> old daemon: solo captures never send `layered` or `layered_events`; old daemons never emit `layered: true` over SSE; manual Mode D button against an old daemon gracefully falls back to local preview on upload rejection (`capture-controller.ts:304-307`).

- `(6352)` [auto-confirmed technical, lead 2026-12-21]: Use a replay-only UTC clock `Date.UTC(2026, 0, 15, 10, 0, 0)` and rebase timestamp-bearing smoke inputs to that epoch. Keep the existing local-time `SMOKE_CLOCK_MS` behavior for ordinary smoke runs. Rejected: treating the local-time constructor as UTC or changing ordinary smoke semantics; both defeat isolation or cross-timezone reproducibility.
- `(6353)` [auto-confirmed technical, lead 2026-12-21]: Add an explicit layered-only awaitable sampling seam to `captureSequence` in `sequence-capture.ts`. Await replay stepping and clip/sticker readiness before initial framing and each tile, then reuse the existing camera, render, tile and restoration pipeline. Preserve the ordinary synchronous evaluator path and its ordering. Rejected: passing a Promise into the existing void evaluator without awaiting it; tiles could capture stale poses.
- `(6354)` [auto-confirmed technical, lead 2026-12-21]: Keep the existing 30-second multi-frame wall-clock deadline; the 30-second simulation horizon is a bounded workload, not a completion guarantee. Carry the remaining capture deadline to the frontend command; a local Mode D capture uses the same bounded budget. Cancellation/deadline checks cover queue entry, worker updates, readiness waits, sampling and upload. On expiry, abort the replay, fence late worker/asset callbacks, run restoration in `finally`, release the serial queue, and return an explicit failure note; the daemon rejects late uploads under the existing waiter deadline. Rejected: relying on the 600-tick cap alone or extending solo capture deadlines. Verify both a representative successful run and stalled worker/readiness cancellation with restored state.
- `(6355)` [auto-confirmed technical, lead 2026-12-21]: Add multipart `layered_events_truncated` (`"1"` when true, omitted when false), parsed as a boolean under the ordinary 1 KiB metadata-part limit. Propagate it through the capture result and stored metadata, and include it in local JSON preview. Keep `layered_events` alone at 64 KiB, with its existing count and serialization bounds. Rejected: inferring truncation from event count; the byte cap can truncate before 256 events.

- `(6356)` [auto-confirmed technical, autonomous design correction]: Construct an isolated replay engine from the bound pack's loaded source (or a fresh builtin engine) and an isolated mixer driver with a manual scheduler. Hold the existing live engine/driver without resetting either: pause SM updates and cancel/hold the driver's scheduled frame while preserving script closure state, mixer elapsed/fade state and resume timing. Restore the original live execution in `finally`; disposal and epoch guards prevent late replay callbacks from touching it. At t=0 and duplicate timestamps, render without advancing time; provide an explicit zero-delta evaluation seam because current `step(0)` advances 1/60 s. Rejected: resetting the live host and restoring only ctx, or merely pausing its ticker while mixer rAF continues.
- `(6357)` [auto-confirmed technical, autonomous design correction]: Observe actual renderer sprite lifecycle through a bounded callback or active-instance diff seam, in addition to mixer commands. Timestamp actual spawn/removal on the replay clock, including TTL expiry, owner changes, explicit despawn and budget eviction; deduplicate commands against lifecycle events using bounded instance identity/seq bookkeeping. Preserve the event schema and 256-event/64 KiB caps. Rejected: reporting only processSpawns commands, which misses renderer-owned disappearance. Verify TTL, owner-change and eviction timelines against rendered tiles.
- `(6358)` [auto-confirmed technical, autonomous design correction]: Branch isolated replay by engine contract: update engines use `stepUpdate`, while legacy/builtin engines use `onEvent`/`tick` and the existing legacy-to-MixerState adapter. Schedule legacy intent beats and holds using simulation time rather than IntentPlayer wall-clock delays. Apply the same fixed clock, timestamped events, manual mixer/spawn stepping and capture boundaries to both contracts. Rejected: silently excluding the promised builtin/legacy engines or waiting real-time holds during replay. Verify deterministic builtin and custom legacy samples as well as update-engine replay.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Manuals governing edited paths (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/dashboard-style.md`
- File-size discipline: do not grow `workspace.ts` (40,539 B) or push `sm-session.ts` (33,126 B) past the 40 KiB soft limit; place new layered replay logic in dedicated module(s).
- Unified test wait criteria (`testing.md`, `frontend-authoring.md`): no new raw `time.Sleep`, fixed `page.waitForTimeout`, or per-test timeout literals.
- Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` (`go generate ./internal/mcp/...`) and frontend bundles (`node agents-plugin-tool/frontend/build.mjs`), keeping `return_shape_struct_test.go` and `return_shape_bound_hosts_test.go` green.
- Update `ai-docs/manuals/companion-pet-rigging.md` and `ai-docs/manuals/companion-spawn-stickers.md` where `studio.capture` options/preview capabilities are documented.

- Verified baseline (2026-12-21): `SMOKE_CLOCK_MS` is constructed in local time with `new Date(2026, 0, 15, 10, 0, 0)` (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sm-smoke.ts#L49`), rather than an explicit UTC epoch. Decision (6352) reconciles this baseline with the UTC requirement in (6340).
- Verified isolation baseline: Studio omits the optional memory sink; `commitMemory` is injected only for the live primary conductor (`agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts#L156-L164`; `update-host.ts#L343-L345`). Replay must preserve this existing isolation; it does not need to disable a Studio daemon mirror that is already running.
- Verified capture baseline: multi-frame wait is 30 wall-clock seconds (`agents-plugin-tool/internal/wsdashboard/companion_studio_capture.go#L95-L101`); multipart total cap is `companionStudioCaptureMax + (16<<10)` and metadata parts are 1024 bytes (`companion_studio_capture.go#L171-L203`). A 30-second simulation horizon alone does not establish completion within that wait.

- Verified sampling baseline: plain multi-frame capture evaluates `timing.times[0]` before framing, then evaluates subsequent timestamps in order (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sequence-capture.ts#L96-L112`); it does not seek the horizon before initial sampling. The integration gap is asynchronous replay: `SequenceEvaluator.evaluate(time): void` and its caller are synchronous (`sequence-capture.ts#L18-L22`, `#L59-L60`), whereas `stepUpdate` returns a Promise (`agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts#L153-L154`) and clip readiness must also be awaited.

## Prior Decisions

- 261221-feat-companion-sm-ephemeral-memory (2026-12-21, Decisions): "Studio keeps its own sim-local context" — bearing: constrains
- 3b1ba5b65c (2026-12-05, commit): "Parse multipart in memory so an unclaimed" — bearing: constrains
- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06, commit): "Preserve selectedKey, playhead, total, and playing state" — bearing: supports
- 535621712f (2026-12-06, commit): "Render-count invariant: renderer.render runs exactly tiles x angles times; sub-steps only evaluate the pose and never draw." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names MCP toolsot, Go bridge, frontend replay modules, stage JS, locale tables, and manuals. |
| scope.surface | public-interface | studio.capture input and CompanionStudioCaptureResult cross MCP, SSE, and multipart upload. |
| scope.new_public_symbol | yes | Planned StudioLayeredInputEvent and CompanionStudioLayeredEvent. |
| scope.new_type_contract | yes | Optional layered fields and timestamped layer/fade/mark/spawn event union in Decisions 6340 and 6342. |
| scope.test_surface | new-files | Phase 1 adds replay unit/browser coverage; existing studio_tools_test.go and companion_studio_capture_test.go are also extended. |
| complexity.reuse_points | confirmed | captureSequence in agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sequence-capture.ts; stepUpdate in agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts#L153-L154; warmClip and step in sm-stage-driver.ts. |
| complexity.side_effect_risk | high | Replay creates an isolated engine/manual mixer while temporarily holding live execution and owning shared stage transport/spawn ageing; restoration and callback fencing cross module boundaries. |
| risk.correctness | high | Exact sample boundaries, asynchronous clip readiness, marks, and spawn TTL must stay deterministic and restore on errors. |
| risk.fit | moderate | SequenceEvaluator.evaluate returns void and captureSequence does not await it; asynchronous stepUpdate and clip readiness require an integration seam while preserving solo behavior. |
| risk.test | high | Browser worker scheduling, asset readiness, restored state, and deadline behavior require integrated coverage. |
| risk.security_or_contract | high | Additive MCP/SSE/upload contracts require bounded validation and isolation from live RAM memory. |

## Phases

### Phase 1: Deterministic Mode D layered replay capture (MCP + frontend driver + Mode D UI button)

Implement the end-to-end layered replay capture feature under Decisions `(6326)`, `(6340)`–`(6344)`, and `(6352)`–`(6358)`:

1. **MCP & Go bridge (`internal/mcp/`, `internal/wsdashboard/`)**:
   - Extend `03_studio.d.ts`, regenerate `tools_generated.go`, parse & validate `layered`, `layered_events`, `layered_preset`, `layered_duration_sec`, and non-decreasing `times_sec` (`<= 30s`) in `studio_tools.go` and `companion_studio_capture_options.go`.
   - Forward layered fields in `publishCompanionStudioCapture` (`companion_studio_events.go`).
   - Track waiter `layered` expectation, accept `layered` + `layered_events` (up to `64 KiB` part cap) in `companionStudioReadCapture`, populate `CompanionStudioCaptureResult` + `companionStudioCaptureMeta`, and emit the old-tab degraded note when `layered` metadata is absent.
2. **Stage bridge & deterministic replay driver (`assets/dashboard-companion-rig-studio-stage.js`, `frontend/src/lib/companion-rig-studio-author/`)**:
   - Expose `frameSpawns(dtSec)` and `setSpawnsSuspended(suspended)` on the stage bridge; add `ready(clips)` on `sm-stage-driver.ts`; add narrow replay & memory-suppression seam on `sm-session.ts` / `update-host.ts`.
   - Implement `layered-replay-capture.ts`: hold/restore live execution without resetting its engine or mixer, construct isolated replay engine and manual-scheduler mixer, start a clean replay generation, step forward deterministically at `50ms` SM ticks (the replay-only UTC epoch from (6352)), feed replay `clip:mark` events back into SM, branch update versus builtin/legacy contracts with simulation-time beat scheduling per (6358), step mixer + `frameSpawns(dt)` in live order, capture tiles at exact `times_sec` via `captureSequence`, and record `layer`/`fade`/`mark`/`spawn` events (capped at 256 / 64 KiB), reconciling renderer lifecycle removals per (6357).
   - Add the layered-only awaitable sampling seam in `sequence-capture.ts` per (6353), preserving first-sample framing and the solo evaluator path.
   - Extend `createCaptureCommandGuard` and `capture-controller.ts` to dispatch layered commands and upload `layered` + `layered_events` + `layered_events_truncated`; propagate the flag through Go result/meta per (6355).
   - Carry and enforce the remaining wall-clock deadline across queued replay work, worker/readiness awaits, tile sampling and upload; cancellation fences late completions and restores state per (6354).
3. **Mode D Studio UI button & i18n (`sm-panel.ts`, `capture-controller.ts`, `internal/wsi18n/tables/*.json`)**:
   - Add `data-sim-action="layered-capture"` button to Mode D top controls, wire busy-state & `layered_preset: "smoke"` capture, show contact sheet + copyable/expandable `layered_events` JSON in local preview when chat is unavailable, and add i18n keys across all 11 locale tables.
4. **Docs & Verification**:
   - Update `ai-docs/manuals/companion-pet-rigging.md` and `ai-docs/manuals/companion-spawn-stickers.md` if referencing `studio.capture`.
   - Go tests: `internal/mcp/studio_tools_test.go` (parsing/rejections + return-shape tests), `internal/wsdashboard/companion_studio_capture_test.go` (validation caps, `layered_events` multipart upload & 64 KiB cap, truncation flag, old-tab degradation note, solo regression untouched).
   - Frontend unit tests: guard validation, UTC reproducibility and smoke timestamp rebasing, awaited first/subsequent sampling, truncation flag propagation, deadline cancellation during worker/asset waits and queue release, deterministic forward stepping across update/builtin/legacy contracts, zero/duplicate timestamps without time advancement, held live mixer scheduling and closure-state preservation, renderer TTL/owner/eviction removal deduplication, event timeline capture (`layer`/`fade`/`mark`/`spawn`), spawn `frameSpawns(dt)` + rAF suppression, ephemeral-memory non-mutation, and full live-state restoration on success and error.
   - Browser test (Playwright): one end-to-end Rig Studio Mode D layered replay capture verifying contact-sheet PNG output, non-empty timestamped `mark`/`spawn`/`layer` events, deterministic spawn alignment, and restored studio/memory state; cover bounded cancellation without late state mutation or upload. No approved visual reference was supplied; validate the added button and preview alongside a baseline result capture.

### Result (aaf3a7eef5) - 2026-12-21

Implemented opt-in layered `studio.capture` across MCP, SSE, the Studio replay driver and the existing contact sheet upload. The Mode D button runs the smoke sequence at 0, 1.15, 2.30 and 3.45 seconds in front and side views. The local preview shows a downloadable PNG and expandable, copyable timeline. Updated all 11 locales and both Rig Studio manuals. Solo requests retain their existing path. Older tabs can return a solo PNG with a T1 degradation note.

- The isolated engine uses the replay UTC epoch and 50 ms ticks. A partial final tick handles pending inputs at an off-grid horizon. Replay holds live playback and isolates facial, eye and breakout controllers, including zero-time samples. It clears sprites on entry and exit without writing live memory.
- A 64 KiB input limit bounds event data in the SSE ring. The command carries the existing absolute deadline in `deadline_unix_ms`. A bound `layered_error` multipart response can settle a failed replay without writing an image. The returned timeline is capped at 256 events and 64 KiB with explicit truncation.
- `workspace.ts` is 40,537 B, `sm-session.ts` 39,721 B and `layered-replay-capture.ts` 32,162 B. The event and session modules are 5,650 and 5,702 B.

Verification

- MCP generation was clean. The package asset check, 95 frontend bundles, 151 focused Go tests including return shapes and wait guards, full i18n and frontend contract packages, and targeted capture race tests passed.
- `npm run --prefix frontend verify` passed 7,377 tests. Three skipped Chromium checks passed separately. All 36 focused classic Node tests passed, including the registered stage, replay and spawn suites.
- Playwright passed layered capture, mixer and spawn. It checked 38 timestamped events, sticker pixels only at 1.15 and 2.30 seconds, live memory and playback restoration, and cancellation with no late upload. Compared `mode-d-controls.png` and `layered-preview-events.png` with `solo-baseline.png` in Chromium. The button aligns with Run and Stop and the expanded event panel keeps Copy JSON visible. No live daemon swap. Zero warnings.
- Two supplementary failures reproduced on untouched `db4f0eef33`. The clip runtime pending sentinel failed at `frontend-companion-clip-v2-runtime.test.js:352` (16/17 passed). The separate scriptless stage fixture expected no active engine at `companion-state-machine-studio.browser.cjs:136` before opening Studio.
- Full review covered `db4f0eef33266cd2ac2925480e6f63b8defe2af2..aaf3a7eef5e21d84aa8986cab6bfcd0deeffe81e`. Round 1 found presentation drift on zero-time samples and a missing VM test registration. Commit `aaf3a7eef5` resolved both. Four fresh large read-only reviewers recorded clean receipts over the final range. No escalation was requested.
