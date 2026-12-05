---
title: "Rig Studio Phase 1 저작 워크플로우(55본 FK·접이식 인스펙터·키프레임 잠금) 및 AI 스튜디오 인지 패킷(4분할 캡처)"
related:
  261203-feat-companion-rig-studio-4pane-ai-workbench: "4-pane AI-first Rig Studio workbench foundation"
  261201-feat-ws-companion-rig-studio-v2-coauthor: "v2 clip co-authoring studio bridge"
---

# Rig Studio Phase 1 Authoring Workflow & AI Studio Awareness Packet

## Background

Live dogfooding of the 4-pane AI-first Rig Studio workbench (`261203-feat-companion-rig-studio-4pane-ai-workbench`, `avatarsample_m2`) exposed core authoring friction for both human posing and human↔AI co-authoring:

1. **Limited human posing & editing:** The stage currently exposes only 14 base humanoid bones plus imported fingers (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js#L14-L20`), `TransformControls` attaches only to IK/pole/look/prop helpers rather than general bone nodes (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-gizmos.js#L125-L139`; `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/stage.ts#L24-L60`), every edit directly mutates and autosaves clip steps without an explicit draft-pose / Auto-Key workflow (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts#L155-L171`, `#L722-L738`), and `timeline.ts` lacks keyframe insert/duplicate/delete/retime/easing/seam operations (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/timeline.ts#L16-L43`).
2. **Cramped viewport/timeline layout:** `#inspBody` currently sits inside the bottom `#studioDrawer` (`agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl#L238-L243`). Keeping a persistent inspector column consumes scarce canvas/timeline space; the owner approved the interactive Phase 1 mockup (`ai-docs/assets/mockups/261205/rig-studio-workflow-v1/`, merged at `c072bfab3`) with the explicit layout adjustment `(2344)` that the Inspector should start **collapsed** on the right edge of the viewport and encroach **only on the viewport** when opened, leaving the bottom Timeline spanning the full central-editor width.
3. **Blind AI co-authoring handoff:** The Rig Studio AI currently receives basic clip/playhead/tweak metadata via `<ws-studio-context>` and `studio.inspect` (`agents-plugin-tool/internal/wsdashboard/companion_studio_context.go#L36-L56`, `#L208-L265`; `agents-plugin-tool/internal/wsdashboard/companion_studio_tools.go#L36-L66`, which also omits `selected_at_s`), has no way to visually inspect the 3D stage from multiple angles on demand, and has no awareness of user-locked anchor keyframes or dirty draft poses when asked to continue an animation.

## Decisions

1. **Three-phase roadmap — this ticket owns Phase 1 in full** (owner `(2333)`, `(2336)=a`, `(2344)=ok`):
   - **In scope (Phase 1):** Editor core basics (layout, 5 framing cameras, grid, 55-bone normalized humanoid picking & FK gizmos, draft pose / Auto-Key OFF, timeline keyframe CRUD / easing / seam / partial loop preservation, keyframe locks) **plus** the AI Studio Awareness Packet (additive context fields, `🧠 Studio Context` chip, lock-and-continue handoff, and `studio.capture` 4-View offscreen WebGL quad capture).
   - **Explicitly deferred to Phase 2 / Phase 3:** Cascadeur-style full-body 55-bone Pin-and-Pull IK/FK solver, endpoint-solving Finger IK authoring layer (baking to standard v2 `pose`/`bone` tracks, T0), and Onion Skinning belong to Phase 2 (a disabled reserved slot is rendered in the Phase 1 toolbar); curve/graph editor and pose preset libraries belong to Phase 3. Phase 1 already unlocks direct 55-bone FK editing of every individual finger bone.
   - *Rejected alternative:* Deferring AI Awareness / `studio.capture` to Phase 2 (owner `(2336)=a` explicitly prioritized human+AI co-authoring handoff in Phase 1).

2. **Viewport-local collapsible Inspector & full-width central Timeline** (owner `(2344)=ok` superseding mockup's persistent 4th column):
   - Keep the three outer page columns (`library | .rs-center | AI chat`, `dashboard-companion-rig-studio.css#L260-L277`). Do NOT add a fourth outer column.
   - Inside `.rs-center` (`companion-rig-studio.tmpl#L113`, `dashboard-companion-rig-studio.css#L404-L414`), introduce a horizontal `.rs-vp-row` containing `#vp` on the left and a collapsible right-edge Inspector drawer on the right (**collapsed by default**).
   - Keep `#studioDrawer` (Timeline + existing v1/calibration/state-machine tabs, `companion-rig-studio.tmpl#L181-L265`) as the next vertical sibling below `.rs-vp-row` so the Timeline ALWAYS spans the full width of `.rs-center`. Opening/closing the Inspector encroaches ONLY on `#vp` width and triggers a clean stage resize.
   - Relocate v2 transform/bone/prop/keyframe inspection controls into this collapsible Inspector while preserving v1, calibration, and state-machine drawer tabs intact.

3. **Approved viewport toolbar & camera controls** (aligned with `ai-docs/assets/mockups/261205/rig-studio-workflow-v1/`):
   - Top viewport toolbar groups:
     - **5 framing camera presets** matching `ai-docs/assets/mockups/261205/rig-studio-workflow-v1/app.js#L132`: `Full Body`, `Upper Body`, `Face`, `Left Hand`, `Right Hand` — plus existing Camera Reset and a Floor Grid toggle.
     - **Transform controls:** Mode Rotate (`E`) / Translate (`W`) and coordinate space `Local` / `World`.
     - **Pose actions:** Reset (selected bone or full pose), Mirror L↔R, Copy Pose, Paste Pose.
     - **Studio & utility actions:** `4-View` quad capture button, Inspector collapse/expand toggle (default collapsed), and a disabled Phase 2 reserved slot (`Pin-and-Pull / Finger IK / Onion Skin`).
   - Preserve existing slot-framing (`220`/`280`/`360`), prop preview, chat restore, and PiP preview controls (`companion-rig-studio.tmpl#L120-L155`).

4. **55-bone normalized humanoid FK editing, explicit Draft Pose (Auto-Key OFF default), and single undo history**:
   - Enumerate and allow picking across the full 55-bone VRM normalized humanoid vocabulary accepted by clip-v2 (`companion_pack_clips_v2.go#L265-L282`, `frontend/src/lib/companion-clip-v2/validate.ts#L26-L34`) via `vrm.humanoid.getNormalizedBoneNode(...)`, gracefully hiding/skipping optional bones absent on the loaded VRM.
   - Extend `TransformControls` (`dashboard-companion-rig-studio-stage-gizmos.js#L125-L139`, `A/stage.ts#L24-L60`) so selecting a bone attaches Rotate (`E`) by default (Translate `W` for `hips`, IK effectors, pole targets, look target, and props) in `Local` or `World` space, synced bidirectionally with the collapsible Inspector sliders/numeric fields.
   - Authoring state model: **Auto-Key defaults to OFF**. With Auto-Key OFF, gizmo drags and Inspector edits mutate an explicit **Draft Pose** preview at the current `playhead_s` (marking dirty state) without mutating clip steps until the user commits via **Key (`K`)** (or enables Auto-Key). Committing writes standard `ws-companion-clip/v2` `pose`/`bone`/`ik`/`prop` opcodes at `playhead_s` while strictly avoiding duplicate `bone`/`pose` entries for the same bone at the same cue time (`companion_pack_clips_v2.go#L451-L457`).
   - **Single undo stack:** Route all pose commits, keyframe CRUD, and timeline edits through the existing classic history manager (`dashboard-companion-rig-studio-history.js#L225-L237`, `#L504-L521`). Do NOT introduce a second independent undo stack.
   - **Partial loop preservation:** All timeline mutations MUST preserve remembered partial `loop: [a, b]` ranges (`A/workspace.ts#L456-L481`, landed in `94e8d5f14`).

5. **Authoring-only Keyframe Locks (outside clip-v2 JSON, T0)**:
   - Never add `locked` fields or non-standard keys into `ws-companion-clip/v2` JSON (`companion_pack_clips_v2.go#L138-L142`, `V/validate.ts#L4-L25`); note the mockup's JSON preview (`M/app.js#L47`) is illustrative only and MUST NOT alter the production clip-v2 grammar.
   - Store per-clip keyframe locks in browser `sessionStorage` keyed by `(pack_id, clip_key)` using stable client key IDs that follow retiming, together with a local snapshot of the locked cue's pose/channels. Mirror bounded lock metadata to the daemon via `POST /api/companion/studio/context`.
   - Enforce locks in browser authoring mutations (block edit, commit, delete, retime, easing change, reset, paste on locked keyframes with clear inline feedback).
   - On external/AI file reloads (`A/workspace.ts#L404-L435`), detect if any locked keyframe's timestamp or pose drifted from its lock snapshot; surface a non-destructive drift banner with a one-click **"Restore locked keyframe"** action (pushing through history) rather than silently dropping the rest of the AI's clip edits.

6. **AI Studio Awareness Packet & `studio.capture` 4-View Offscreen Quad Capture (T0)**:
   - **Additive context & ambient parity:** Extend `POST /api/companion/studio/context` (within its existing 32 KiB limit, `companion_studio_context.go#L36-L56`, `#L84-L176`), `studio.inspect` (`companion_studio_tools.go#L36-L66`), and `<ws-studio-context>` (`companion_studio_context.go#L208-L265`, `wsagent/ambient.go#L119-L120`) with bounded optional fields: `selected_at_s` (already posted, now surfaced in `studio.inspect`), `selected_bone`, `selected_prop`, `selected_key_id`, `camera` (`preset`, `position`, `target`), `locked_keyframes` (bounded timestamp/key/bone summary), `draft_pose` (`dirty`, `auto_key`, bounded bone/prop delta summary), and `last_capture` (`attachment_path`, `captured_at`, `clip_key`, `playhead_s`, `context_rev`).
   - Add the **`🧠 Studio Context` summary chip** in the chat/context header (upgrading `#studioAmbient`, `A/workspace.ts#L305-L310`) plus a **"Lock & Continue with AI"** action that locks the current keyframe, triggers a 4-View capture, flushes context via the existing `before-send.ts` bridge (`A/before-send.ts#L20-L52`), and hands off to chat.
   - Update `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go#L31`) to explain the awareness packet, locked-keyframe preservation rules, and `studio.capture`.
   - **Additive `studio.capture` MCP tool & SSE/Waiter bridge:**
     - Declare `studio.capture` in `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, regenerate `tools_generated.go` (`server_schemas.go#L6`), wire dispatch in `studio_tools.go` & `server_dispatch.go`, and add to `RigStudioToolset` and preapproved read-only classification in `agents-plugin-tool/internal/wsagent/rig_studio_permission.go#L24-L34`, `#L65-L89`.
     - Reuse the existing SSE push + correlation-ID waiter pattern (`companion_studio_events.go#L153-L213`, `companion_studio_tools.go#L304-L355`) with a new named event `studio-capture` and a bounded 15-second timeout (distinct from the 3-second preview timeout). Return graceful `{connected: false, ...}` when no browser stage is connected.
     - Browser offscreen compositor: clone the live `PerspectiveCamera` (preserving exact angle & `orbit.target`), build 3 temporary `OrthographicCamera` views (`Front`, `Side`, `Top`) framed cleanly around model bounds / `orbit.target`, render all 4 into temporary `WebGLRenderTarget`s (following `dashboard-companion-vrm-studio.js#L158-L181`), vertically flip pixels into a hidden 2D canvas, composite a labeled 2×2 PNG (1024×1024 or 1280×1280: Current Perspective + Front + Side + Top + clip/time header), encode with `canvas.toBlob("image/png")`, and restore renderer target/viewport/clear state/camera/controls in a `finally` block without flashing the visible canvas or mutating the live camera.
     - Upload the PNG via a trusted same-origin daemon endpoint (`POST /api/companion/studio/capture`, size-capped and PNG-validated), store it as a **retained inbox image attachment** under the Rig Studio session's `inbox/attachments/` (referenced via inbox attachment retention rules, `internal/wsinbox/inbox.go#L60-L70`, `#L161-L196`, so cleanup never deletes it prematurely and both native `read_file` [`wsagent/companion_permission.go#L92-L100`] and browser attachment routes [`attachment_route.go#L10-L66`] can access it), resolve the waiting `studio.capture` call, and return `{connected, captured, capture_id, attachment_path, attachment_url, width, height, clip_key, playhead_s, note}`.
     - Reuse the exact same compositor for the manual viewport **`4-View`** button (attaching the captured PNG to the chat composer / preview).

7. **Compatibility Tier — T0 (Transparent Additive)**:
   - `ws-companion-clip/v2` file format is completely unchanged.
   - `POST /api/companion/studio/context` and `studio.inspect` additions are optional JSON fields safely ignored by older decoders (`companion_studio_context.go#L146-L151` uses standard `json.Unmarshal`, memory-only state).
   - `studio-capture` SSE event is safely ignored by older browser pages; `studio.capture` is an additive MCP tool discoverable through `tools/list` (older daemons omit it cleanly without breaking existing tools).

## Constraints

- **Applicable manuals** (read before editing matching paths per `AGENTS.md`):
  - `ai-docs/manuals/frontend-typescript.md` (all new pure authoring/editor/capture logic MUST be authored in strict TypeScript under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/`, compiled via `npm run verify` / frontend build before `go test` embedding)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, canonical CSS tokens, zero arbitrary hairlines, Dark/Light parity)
  - `ai-docs/manuals/ws-mcp.md` (TS SOT in `toolsot/03_studio.d.ts` -> regenerate `tools_generated.go`)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification)
  - `ai-docs/manuals/performance.md` (no idle polling/timers, bounded capture & context payloads, dispose `WebGLRenderTarget`s promptly)
  - `ai-docs/manuals/testing.md` (event-driven sync, no fixed sleeps)
  - `ai-docs/manuals/companion-pet-rigging.md` (update studio tool/context docs if behavior changes)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral prompt text in `RigStudioPrompt()`)
- **40 KiB file-size budget & modularity (CRITICAL):**
  - `A/workspace.ts` is already 38,268B (2,692B below 40,960B) and `D/assets/dashboard-companion-rig-studio.js` is 37,196B (3,764B below 40,960B). Extract ALL new Phase 1 logic into focused TS modules under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` (e.g. `camera-presets.ts`, `bone-gizmo.ts`, `pose-draft.ts`, `timeline-ops.ts`, `locks.ts`, `inspector-panel.ts`, `quad-capture.ts`) and keep EVERY edited non-exempt source file strictly under 40,960 bytes with LF line endings. Do NOT edit `.gitattributes`.
- **11-locale i18n completeness:**
  - Add every new UI string under `js.companion.rig_studio.*` (`companion_rig_studio.go#L184`) across all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`) and pass `internal/wsi18n` completeness tests.
- **No silent clip-v2 corruption:**
  - Never write duplicate `bone`/`pose` entries for the same bone at the same cue time, never emit non-v2 fields into `.clip2.json`, and preserve partial `loop: [a, b]` across `toggleLoop()` and all timeline edits.

## Prior Art

- Approved interactive Phase 1 mockup: `ai-docs/assets/mockups/261205/rig-studio-workflow-v1/` (merged at `c072bfab3`; superseded ONLY in layout by owner `(2344)` collapsible right-viewport Inspector + full-width central Timeline).
- Existing Rig Studio shell & authoring bundle: `internal/wsdashboard/assets/companion-rig-studio.tmpl`, `dashboard-companion-rig-studio.css`, `dashboard-companion-rig-studio.js`, `dashboard-companion-rig-studio-stage.js`, `dashboard-companion-rig-studio-stage-gizmos.js`, `dashboard-companion-rig-studio-history.js`, `frontend/src/lib/companion-rig-studio-author/`.
- Existing offscreen `WebGLRenderTarget` capture & state restore precedent: `internal/wsdashboard/assets/dashboard-companion-vrm-studio.js#L158-L181`.
- Existing SSE command push & correlation-ID waiter: `internal/wsdashboard/companion_studio_events.go#L153-L213`, `companion_studio_tools.go#L304-L355`, `companion_studio_context.go#L138-L172`.
- Existing Rig Studio attachment permission root & native `read_file` allowance: `internal/wsagent/companion_permission.go#L92-L100`, `internal/wsagent/rig_studio_permission.go#L99-L110`, `internal/wsinbox/inbox.go#L60-L70`.

## Phases

### Phase 1: Collapsible Right-Viewport Inspector, Full-Width Timeline Layout & Viewport Toolbar

Restructure `.rs-center` per `(2344)` and build the Phase 1 toolbar & framing cameras without breaking existing drawer tabs or PiP/slot previews:

1. **`.rs-vp-row` & Collapsed-by-Default Right-Viewport Inspector:**
   - Wrap `#vp` inside `.rs-vp-row` in `companion-rig-studio.tmpl` with a right-docked collapsible Inspector panel (default collapsed, toggled from the viewport toolbar).
   - Relocate v2 transform/bone/prop/keyframe inspection from `#inspBody` into the collapsible Inspector module (`frontend/src/lib/companion-rig-studio-author/inspector-panel.ts`), keeping `#studioDrawer` below `.rs-vp-row` at full `.rs-center` width with Timeline, v1, calibration, and state-machine tabs intact.
   - Ensure opening/closing the Inspector resizes `#vp` cleanly via `ResizeObserver` / stage resize without altering `#studioDrawer` width or overflowing Dark/Light themes.
2. **Viewport Top Toolbar & 5 Framing Camera Presets:**
   - Add the viewport toolbar groups: 5 framing cameras (`Full Body`, `Upper Body`, `Face`, `Left Hand`, `Right Hand` in `camera-presets.ts` computed from loaded VRM humanoid bounds/targets), Camera Reset, Floor Grid toggle (`THREE.GridHelper` / stage grid), Transform mode Rotate (`E`) / Translate (`W`), Space `Local` / `World`, Pose actions (`Reset`, `Mirror L↔R`, `Copy`, `Paste`), `4-View` capture button, Inspector toggle, and disabled Phase 2 reserved slot.
   - Add all new `js.companion.rig_studio.*` strings across all 11 locale tables under `internal/wsi18n/tables/*.json`.

### Phase 2: 55-Bone Humanoid FK Picking, Draft Pose / Auto-Key, Timeline Keyframe CRUD & Locks

Build modular TS authoring engines integrated with the existing classic history manager and clip-v2 compiler:

1. **55-Bone Normalized Humanoid Picking & FK Gizmo (`bone-gizmo.ts` + stage hooks):**
   - Expand stage bone discovery/selection to all 55 VRM normalized humanoid bones (`companion_pack_clips_v2.go#L265-L282`), skipping optional bones absent on the loaded VRM.
   - Attach `TransformControls` to selected bone proxies in Rotate (`E`) mode by default (Translate `W` for `hips`/IK/pole/look/props) supporting `Local` and `World` space, synced live with the collapsible Inspector sliders and skeleton/bone selector.
   - Implement `Reset` (selected bone or pose), `Mirror L↔R` (symmetric humanoid left/right bone mapping with handedness sign flip), `Copy Pose`, and `Paste Pose`.
2. **Explicit Draft Pose & Auto-Key (Default OFF) (`pose-draft.ts`):**
   - With Auto-Key OFF (default), gizmo/Inspector edits update a live draft pose overlay at `playhead_s` and mark dirty state without overwriting clip steps.
   - Pressing `K` / clicking Key (or editing with Auto-Key ON) commits the draft pose cleanly into standard `ws-companion-clip/v2` `pose`/`bone`/`ik`/`prop` cues via the single existing classic history manager (`dashboard-companion-rig-studio-history.js`), deduplicating per-bone entries at the same cue time (`companion_pack_clips_v2.go#L451-L457`) and triggering the normal v2 save debounce.
3. **Timeline Keyframe CRUD, Easing, Seam Match & Locks (`timeline-ops.ts`, `locks.ts`):**
   - Implement Keyframe Insert (`K`), Duplicate, Delete, Drag-retime, Prev/Next navigation, Easing selector (the 7 valid v2 easings), and Seam Match (sync start/end poses) on the full-width Timeline, preserving remembered partial `loop: [a, b]` ranges (`A/workspace.ts#L456-L481`).
   - Implement `sessionStorage`-persisted Keyframe Locks keyed by `(pack_id, clip_key)` with stable key IDs across retimes: block local mutations on locked keys with inline feedback, and detect/flag external AI reload drift on locked keys with a one-click **"Restore locked keyframe"** action.

### Phase 3: AI Studio Awareness Packet & `studio.capture` 4-View Offscreen Quad Capture

Wire end-to-end human↔AI spatial and pose awareness across browser, daemon, and MCP:

1. **Additive Studio Awareness Packet (Browser ↔ Daemon ↔ Agent):**
   - Extend `A/context.ts`, `companion_studio_context.go`, `companion_studio_tools.go`, and `ambient.go` (`<ws-studio-context>`) with bounded optional fields: `selected_at_s` (surfaced in `studio.inspect`), `selected_bone`, `selected_prop`, `selected_key_id`, `camera`, `locked_keyframes`, `draft_pose`, and `last_capture`.
   - Upgrade `#studioAmbient` into the `🧠 Studio Context` chip (clickable popover/summary of active clip, playhead, selection, lock count, dirty draft) + **"Lock & Continue with AI"** action (locks current key, captures 4-View, flushes context via `before-send.ts`, hands off to chat).
   - Update `RigStudioPrompt()` (`cmd/ws-mcp/companion_studio.go#L31`) and `ai-docs/manuals/companion-pet-rigging.md` for the awareness packet, locked-keyframe anchor rules, and `studio.capture`.
2. **`studio.capture` MCP Tool, SSE Waiter & Offscreen 2×2 WebGL Compositor (`quad-capture.ts`):**
   - Add `studio.capture` to `internal/mcp/toolsot/03_studio.d.ts`, regenerate `tools_generated.go`, wire `studio_tools.go` & `server_dispatch.go`, and register in `RigStudioToolset` + preapproved read-only permissions in `internal/wsagent/rig_studio_permission.go`.
   - Add `studio-capture` SSE event (`companion_studio_events.go`), 15s correlation-ID waiter (`companion_studio_tools.go`), and `POST /api/companion/studio/capture` (same-origin, size-capped PNG upload saved as a retained inbox image attachment under the Rig Studio session's `inbox/attachments/`).
   - Implement `quad-capture.ts` + stage offscreen helper: clone live `PerspectiveCamera` + create temporary Front/Side/Top `OrthographicCamera`s around model bounds/`orbit.target`, render via temporary `WebGLRenderTarget`s, flip rows and composite a labeled 2×2 PNG (Current + Front + Side + Top), restore all WebGL/camera/controls state in `finally` with zero canvas flash, and share the compositor between `studio.capture` SSE commands and the manual viewport `4-View` toolbar button.
3. **Verification:**
   - **Frontend TS & Unit tests:** `npm run verify` & frontend build (`agents-plugin-tool/frontend/`), unit tests for 55-bone mirror/pose commit dedupe, draft pose Auto-Key OFF vs ON, partial `loop: [a, b]` preservation across CRUD/retime, lock enforcement & drift restoration, and quad-capture camera/state restoration.
   - **Go unit/integration tests:** `go test ./internal/wsi18n/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsdashboard/... ./cmd/ws-mcp/...` (targeted suites covering `tool_catalog_test.go`, `rig_studio_role_test.go`, `rig_studio_permission_test.go`, `companion_studio_context` additive fields & `selected_at_s` parity, `studio.capture` SSE waiter + retained inbox attachment + disconnected browser graceful response + timeout) and `GOOS=windows go vet ./...`.
   - **Real-browser Chromium E2E test:** Verify Dark & Light themes, Inspector starts collapsed while Timeline spans full `.rs-center` width, opening Inspector reduces ONLY `#vp` width without shrinking `#studioDrawer`, 5 framing camera buttons + Grid toggle, selecting a humanoid bone + Inspector/gizmo edit under Auto-Key OFF -> Key (`K`) commit -> Undo/Redo -> Lock blocks delete/edit -> manual `4-View` capture produces a non-empty PNG attachment -> `🧠 Studio Context` reflects live state. Verify all non-exempt edited files remain `< 40,960B` with LF line endings.
