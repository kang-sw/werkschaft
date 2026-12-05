---
title: "Rig Studio Phase 1 저작 워크플로우(55본 FK·접이식 인스펙터·키프레임 잠금) 및 AI 스튜디오 인지 패킷(4분할 캡처)"
related:
  261203-feat-companion-rig-studio-4pane-ai-workbench: "4-pane AI-first Rig Studio workbench foundation"
  261201-feat-ws-companion-rig-studio-v2-coauthor: "v2 clip co-authoring studio bridge"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: faeaa367fe6f20fd
sage-review-completeness-reviewed: faeaa367fe6f20fd
completed: 2026-12-05
---

# Rig Studio Phase 1 Authoring Workflow & AI Studio Awareness Packet

## Background

Live dogfooding of the 4-pane AI-first Rig Studio workbench (`261203-feat-companion-rig-studio-4pane-ai-workbench`, `avatarsample_m2`) exposed core authoring friction for both human posing and human↔AI co-authoring:

1. **Limited human posing & editing:** The stage currently exposes only 14 base humanoid bones plus imported fingers (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js#L14-L20`), `TransformControls` attaches only to IK/pole/look/prop helpers rather than general bone nodes (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-gizmos.js#L125-L139`; `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/stage.ts#L24-L60`), every edit directly mutates and autosaves clip steps without an explicit draft-pose / Auto-Key workflow (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts#L155-L171`, `#L722-L738`), and `timeline.ts` lacks keyframe insert/duplicate/delete/retime/easing/seam operations (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/timeline.ts#L16-L43`).
2. **Cramped viewport/timeline layout:** `#inspBody` currently sits inside the bottom `#studioDrawer` (`agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl#L238-L243`). Keeping a persistent inspector column consumes scarce canvas/timeline space; the owner approved the interactive Phase 1 mockup (`ai-docs/assets/mockups/261205/rig-studio-workflow-v1/`, merged at `c072bfab3`) with the explicit layout adjustment `(2344)` that the Inspector should start **collapsed** on the right edge of the viewport and encroach **only on the viewport** when opened, leaving the bottom Timeline spanning the full central-editor width.
3. **Blind AI co-authoring handoff:** The Rig Studio AI currently receives basic clip/playhead/tweak metadata via `<ws-studio-context>` and `studio.inspect` (`agents-plugin-tool/internal/wsdashboard/companion_studio_context.go#L36-L56`, `#L208-L265`; `agents-plugin-tool/internal/wsdashboard/companion_studio_tools.go#L36-L66`, which also omits `selected_at_s`), has no way to visually inspect the 3D stage from multiple angles on demand, and has no awareness of user-locked anchor keyframes or dirty draft poses when asked to continue an animation.

## Approved Visual Reference

- **Tracked interactive mockup (`(2344)=ok`, `(2353)`):** `ai-docs/assets/mockups/261205/rig-studio-workflow-v1/index.html` (with `tokens.css`, `styles.css`, `app.js`, `mock-api.js`, merged at `c072bfab3`), superseded in two explicit respects:
  1. **Layout (`(2344)`):** Keep the Inspector collapsed by default as a right-edge collapsible drawer inside `.rs-vp-row` so expanding it encroaches only on `#vp`, while `#studioDrawer` (Timeline) spans the full width of `.rs-center` at all times.
  2. **Decoupled AI primitives (`(2353)`):** Omit the mockup's compound `"Lock & Continue with AI"` button (`M/app.js#L125`); keep `studio.capture`, manual `4-View` staging, Keyframe Lock, and ambient AI awareness strictly independent with zero auto-send.
- **Verification obligation:** Real-browser Chromium E2E verification must capture the live Rig Studio workspace in Dark and Light themes (both Inspector collapsed and Inspector expanded) and compare captures side by side against `ai-docs/assets/mockups/261205/rig-studio-workflow-v1/index.html` (accounting for the `(2344)` collapsible right-viewport Inspector / full-width Timeline and `(2353)` decoupled primitives without the compound handoff button).

## Decisions

1. **Three-phase roadmap — this ticket owns Phase 1 in full** (owner `(2333)`, `(2336)=a`, `(2344)=ok`, `(2353)`):
   - **In scope (Phase 1):** Editor core basics (layout, 5 framing cameras, grid, 55-bone normalized humanoid picking & FK gizmos, draft pose / Auto-Key OFF, timeline keyframe CRUD / easing / seam / partial loop preservation, standalone keyframe locks) **plus** the AI Studio Awareness Packet (additive context fields, `🧠 Studio Context` chip, standalone manual `4-View` composer ref staging, and `studio.capture` 4-View offscreen WebGL quad capture).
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
   - **Draft Pose lifecycle (`(2350)`, technical):** A dirty Draft Pose is anchored to its starting timestamp `draft_at_s` on the active clip. Scrubbing/seeking away from `draft_at_s`, starting playback, switching clips/packs, or receiving an external/AI SSE reload (`clip-v2-updated`) clears the uncommitted Draft Pose overlay without mutating clip JSON (surfacing a non-destructive inline notice when an external reload clears a dirty draft; use `Copy Pose` / `Paste Pose` to transfer poses across timestamps or `K` to commit first). Plain chat sends (`before-send.ts`) flush committed clip edits and leave the active Draft Pose intact while reporting `draft_pose` (`dirty`, `auto_key`, `draft_at_s`, bounded deltas) in `<ws-studio-context>`. Standalone Keyframe Lock applies to committed keyframes on the timeline (if the user invokes Lock while an uncommitted dirty Draft Pose exists at `playhead_s` and that timestamp is unlocked, commit the draft first via one history entry before locking so the lock snapshot always matches persisted clip bytes). *Rejected:* pinning dirty drafts across scrub/playback (freezes edited bones over animation playback) or auto-committing on scrub/clip switch (violates Auto-Key OFF).
   - **Single undo stack:** Route all pose commits, keyframe CRUD, and timeline edits through the existing classic history manager (`dashboard-companion-rig-studio-history.js#L225-L237`, `#L504-L521`). Do NOT introduce a second independent undo stack.
   - **Partial loop preservation:** All timeline mutations MUST preserve remembered partial `loop: [a, b]` ranges (`A/workspace.ts#L456-L481`, landed in `94e8d5f14`).

5. **Authoring-only Keyframe Locks (outside clip-v2 JSON, T0)**:
   - Never add `locked` fields or non-standard keys into `ws-companion-clip/v2` JSON (`companion_pack_clips_v2.go#L138-L142`, `V/validate.ts#L4-L25`); note the mockup's JSON preview (`M/app.js#L47`) is illustrative only and MUST NOT alter the production clip-v2 grammar.
   - Store per-clip keyframe locks in browser `sessionStorage` keyed by `(pack_id, clip_key)` using stable client key IDs that follow retiming, together with a local snapshot of the locked cue's pose/channels. Mirror bounded lock metadata to the daemon via `POST /api/companion/studio/context`. Keep the Lock toggle strictly independent on the Timeline and Inspector (never bundled with capture or chat send per `(2353)`).
   - Enforce locks in browser authoring mutations (block edit, commit, delete, retime, easing change, reset, paste on locked keyframes with clear inline feedback).
   - On external/AI file reloads (`A/workspace.ts#L404-L435`), detect if any locked keyframe's timestamp or pose drifted from its lock snapshot; surface a non-destructive drift banner with a one-click **"Restore locked keyframe"** action (pushing through history) rather than silently dropping the rest of the AI's clip edits.

6. **AI Studio Awareness Packet & `studio.capture` 4-View Offscreen Quad Capture (T0)**:
   - **Additive context & ambient parity:** Extend `POST /api/companion/studio/context` (within its existing 32 KiB limit, `companion_studio_context.go#L36-L56`, `#L84-L176`), `studio.inspect` (`companion_studio_tools.go#L36-L66`), and `<ws-studio-context>` (`companion_studio_context.go#L208-L265`, `wsagent/ambient.go#L119-L120`) with bounded optional browser-reported fields: `selected_at_s` (already posted, now surfaced in `studio.inspect`), `selected_bone`, `selected_prop`, `selected_key_id`, `camera` (`preset`, `position`, `target`), `locked_keyframes` (bounded timestamp/key/bone summary), and `draft_pose` (`dirty`, `auto_key`, `draft_at_s`, bounded bone/prop delta summary).
   - **Server-authoritative `last_capture` (`(2351)`, technical):** Keep `last_capture` (`capture_id`, `filename`, `attachment_path`, `attachment_url`, `captured_at`, `clip_key`, `playhead_s`, `context_rev`) strictly server-authoritative on `companionStudioBinding` (never accepted from browser `POST /api/companion/studio/context`, which replaces `binding.context` on every 180ms debounce at `companion_studio_context.go#L159-L160`). Write `last_capture` ONLY inside `POST /api/companion/studio/capture` with server-derived paths, and project it into both `studio.inspect` and `<ws-studio-context>`. *Rejected:* putting `last_capture` on `/api/companion/studio/context` (lets debounced browser posts wipe MCP capture state and allows untrusted client `attachment_path` injection).
   - **Decoupled composable AI primitives — zero compound macro & zero auto-send (`(2353)`, owner policy, superseding mockup `M/app.js#L125`):**
     - **Remove the compound `"Lock & Continue with AI"` button entirely.** No toolbar or Studio control may auto-dispatch an LLM turn.
     - Keep the four primitives strictly independent and composable:
       1. **`studio.capture` MCP tool:** AI calls it independently on demand for a 4-View visual check.
       2. **Standalone manual `4-View` toolbar button:** Runs the shared offscreen 2×2 compositor -> uploads via `POST /api/companion/studio/capture` (without `capture_id`) -> if `#studioChat` is mounted and open, sends a small generic same-origin parent→iframe `postMessage` (`wsCompanionCompact: "attach-ref"`, keeping shared conversation chrome free of Rig Studio business logic per `(1950)=a`) handled by `dashboard-composer-images.js` to stage ONLY the pre-uploaded image ref (`[Image #N]`) into `imgs` / `#ctext` (NO prompt prefill, NO auto-send, NO forced keyframe locking). When `#studioChat` is unavailable or closed (official unforked pack, pending `/session`, or stopped/closed session), opens the 4-View preview dialog with a local PNG download button and an inline notice to open/fork local Studio chat.
       3. **Standalone Keyframe Lock toggle:** Independent Timeline and Inspector control (unrelated to capture or chat send).
       4. **Automatic Ambient AI Awareness:** Locked keyframes, dirty `draft_pose`, `selected_*`, `camera`, and server-authoritative `last_capture` flow automatically into `<ws-studio-context>` (flushed on normal user send via existing `before-send.ts`), `studio.inspect`, and the **`🧠 Studio Context` summary chip** (upgrading `#studioAmbient`, `A/workspace.ts#L305-L310`), so the user locks any keyframes they choose and chats naturally.
     - *Rejected:* Bundling lock + capture + prompt prefill/auto-send into a compound `"Lock & Continue with AI"` button (couples unrelated actions and risks unintended LLM turn dispatch).
   - Update `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go#L31`) to explain the awareness packet, locked-keyframe preservation rules, and `studio.capture`.
   - **Additive `studio.capture` MCP tool & SSE/Waiter bridge:**
     - Declare `studio.capture` in `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, regenerate `tools_generated.go` (`server_schemas.go#L6`), wire dispatch in `studio_tools.go` & `server_dispatch.go`, and add to `RigStudioToolset` and preapproved read-only classification in `agents-plugin-tool/internal/wsagent/rig_studio_permission.go#L24-L34`, `#L65-L89`.
     - Reuse the existing SSE push + correlation-ID waiter pattern (`companion_studio_events.go#L153-L213`, `companion_studio_tools.go#L304-L355`) with a new named event `studio-capture` and a bounded 15-second timeout (distinct from the 3-second preview timeout). Return graceful `{connected: false, ...}` when no browser stage is connected.
     - Browser offscreen compositor: clone the live `PerspectiveCamera` (preserving exact angle & `orbit.target`), build 3 temporary `OrthographicCamera` views (`Front`, `Side`, `Top`) framed cleanly around model bounds / `orbit.target`, render all 4 into temporary `WebGLRenderTarget`s (following `dashboard-companion-vrm-studio.js#L158-L181`), vertically flip pixels into a hidden 2D canvas, composite a labeled 2×2 PNG (1024×1024 or 1280×1280: Current Perspective + Front + Side + Top + clip/time header), encode with `canvas.toBlob("image/png")`, and restore renderer target/viewport/clear state/camera/controls in a `finally` block without flashing the visible canvas or mutating the live camera.
     - Upload the PNG via a trusted same-origin daemon endpoint (`POST /api/companion/studio/capture`, size-capped and PNG-validated), write it under the Rig Studio session's `wsinbox.AttachmentsDir(sessionInbox(d.dir, replyID))` using the standard `wsinbox.ValidAttachmentName` format (`<16-hex>-1.png`, `internal/wsinbox/inbox.go#L145`) so both native `read_file` (`wsagent/companion_permission.go#L92-L101`) and `GET /s/<reply-id>/attachment/<name>` (`attachment_route.go#L28-L66`) can access it, resolve the waiting `studio.capture` call, and return `{connected, captured, capture_id, attachment_path, attachment_url, width, height, clip_key, playhead_s, note}`.
     - **Capture attachment retention & sweep lifecycle (`(2349)`, `(2351)`, technical):** `wsinbox.SweepAttachments` (`internal/wsinbox/attachments_cleanup.go#L110-L135`) runs inside `Daemon.sendMessage` (`internal/wsdashboard/inbox_routes.go#L522,#L667,#L733`), deletes only unreferenced files older than `attachmentSweepAge` (`24 * time.Hour`, `inbox_routes.go#L73`), and spares filenames passed in `keepRefs`. Thread `replyID` (or the bound Studio session's active `last_capture.filename` looked up via `d.companionStudio.byReply[replyID]`) into `Daemon.sendMessage`'s `keepRefs` so MCP-only `studio.capture` files stay retained for at least `attachmentSweepAge` AND stay pinned while active as `last_capture`, then are reclaimed by normal `SweepAttachments` once superseded and aged past `attachmentSweepAge` (zero synthetic inbox entries, zero unbounded disk growth). For manual `4-View` chat attachments, the composer attaches the staged uploaded filename via `messageRequest.Refs` (`inbox_routes.go#L107`), binding it to the sent inbox entry under standard `DrainedCap` retention. *Rejected:* creating synthetic hidden inbox entries for MCP-only captures (pollutes drained history) or pinning only at upload time without `sendMessage` `keepRefs` wiring (allows later chat sends past 24h to sweep an active capture).
     - **Atomic capture waiter claim & SSE freshness/dedupe guard (`(2352)`, technical):** Because `companionStudioEventHub.publish` (`companion_studio_events.go#L78-L91,#L188-L203`) broadcasts to up to 16 connected tabs per pack and replays buffered events on `Last-Event-ID` reconnect, `POST /api/companion/studio/capture` with a `capture_id` MUST atomically claim and consume the active waiter under `d.companionStudio.mu` BEFORE writing PNG bytes to disk — rejecting duplicate, unknown, or post-timeout `capture_id` uploads with zero disk writes (manual user-initiated `4-View` uploads omit `capture_id` and validate active Studio session binding, same-origin, and PNG size cap). On the browser side, the `studio-capture` SSE listener applies an `issued_ms` freshness and per-`capture_id` dedupe guard matching `parseStudioPreview` so reconnecting tabs never re-execute stale capture commands. *Rejected:* writing PNG files before checking the waiter (causes duplicate disk writes from multi-tab broadcast or SSE replay).
     - Reuse the exact same compositor for the standalone manual viewport **`4-View`** button (staging only the uploaded image ref into `#studioChat` via `wsCompanionCompact: "attach-ref"` -> `messageRequest.Refs`, or opening the 4-View preview/download dialog when `#studioChat` is unavailable per `(2353)`).

7. **Compatibility Tier — T0 (Transparent Additive)**:
   - `ws-companion-clip/v2` file format is completely unchanged.
   - `POST /api/companion/studio/context` and `studio.inspect` additions are optional JSON fields safely ignored by older decoders (`companion_studio_context.go#L146-L151` uses standard `json.Unmarshal`, memory-only state).
   - `studio-capture` SSE event is safely ignored by older browser pages; `studio.capture` is an additive MCP tool discoverable through `tools/list` (older daemons omit it cleanly without breaking existing tools).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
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

- Approved interactive Phase 1 mockup: `ai-docs/assets/mockups/261205/rig-studio-workflow-v1/` (merged at `c072bfab3`; superseded in layout by owner `(2344)` collapsible right-viewport Inspector + full-width central Timeline, and in AI handoff controls by owner `(2353)` removing the compound `"Lock & Continue with AI"` button).
- Existing Rig Studio shell & authoring bundle: `internal/wsdashboard/assets/companion-rig-studio.tmpl`, `dashboard-companion-rig-studio.css`, `dashboard-companion-rig-studio.js`, `dashboard-companion-rig-studio-stage.js`, `dashboard-companion-rig-studio-stage-gizmos.js`, `dashboard-companion-rig-studio-history.js`, `frontend/src/lib/companion-rig-studio-author/`.
- Existing offscreen `WebGLRenderTarget` capture & state restore precedent: `internal/wsdashboard/assets/dashboard-companion-vrm-studio.js#L158-L181`.
- Existing SSE command push & correlation-ID waiter: `internal/wsdashboard/companion_studio_events.go#L153-L213`, `companion_studio_tools.go#L304-L355`, `companion_studio_context.go#L138-L172`.
- Existing Rig Studio attachment permission root & native `read_file` allowance: `internal/wsagent/companion_permission.go#L92-L100`, `internal/wsagent/rig_studio_permission.go#L99-L110`, `internal/wsinbox/inbox.go#L60-L70`.

## Prior Decisions

- 273a80003 (2026-12-05, commit): "Owner settled (2336)=a: 3-phase workflow-first Rig Studio roadmap" — bearing: supports
- 55fa382a1 (2026-12-05, commit): "Remember partial loop ranges per clip, clear them on pack/reset/reload/delete boundaries, clamp valid ranges to the current duration, and use a safe full-duration fallback otherwise." — bearing: constrains
- 261203-feat-companion-rig-studio-4pane-ai-workbench (2026-12-04, commit): "Deleted legacy dashboard-companion-rig-studio-inspector.js and removed it from companionRigStudioScriptFiles" — bearing: constrains
- de0e77b24 (2026-12-02, commit): "T0 additive compatibility: studio.* tools are hidden from the shipped runtime.json capabilities inventory, the same way fs.* is hidden." — bearing: constrains
- 9f46b6adf (2026-11-29, commit): "Owner-approved (1809)=a scope for Control-Rig Studio P0-P2 frame performance optimizations and pure in-memory slice Undo/Redo." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/, agents-plugin-tool/internal/wsdashboard/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsagent/ |
| scope.surface | cross-module | Browser authoring, HTTP/SSE transport, studio.capture MCP tool, hosted context and inbox retention |
| scope.new_public_symbol | yes | studio.capture; POST /api/companion/studio/capture |
| scope.new_type_contract | yes | Optional context fields, studio-capture event and capture result payload in Decision 6 |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.test.ts; agents-plugin-tool/internal/wsagent/rig_studio_permission_test.go; Phase 3 extends coverage |
| complexity.reuse_points | confirmed | Read classic history manager, companion_studio_tools.go preview waiter, companion_studio_context.go and dashboard-companion-vrm-studio.js render target helper |
| complexity.side_effect_risk | high | Pose and timeline mutations autosave shared clip files while external agent reloads update history |
| risk.correctness | high | Dedupe, partial loops, draft commits and lock restoration must preserve clip AST semantics |
| risk.fit | high | Inspector layout and bone gizmos integrate classic stage code with modular TS authoring and one history |
| risk.test | high | Real Chromium, VRM rendering, cross-frame handoff, asynchronous capture and Go permissions span runtimes |
| risk.security_or_contract | high | New upload endpoint and MCP capture persist session attachments and extend preapproved tool access |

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
3. **Phase 1 Verification:**
   - Run `npm run verify` & frontend build (`agents-plugin-tool/frontend/`) and `go test ./internal/wsi18n/... ./internal/wsdashboard/...` covering template rendering, 11-locale completeness, and `.rs-vp-row` / collapsed-by-default Inspector layout without breaking existing drawer tabs or file-size limits (`< 40,960B`, LF).

### Result (9394e7475) - 2026-12-05

- **Landed:**
  - `8b041d6f1`, `b8c10cc8d`, `9394e7475`: Restructured `.rs-center` with horizontal `.rs-vp-row` wrapping `#vp` and right-docked collapsible `#studioInspectorPane` (collapsed by default, encroaching only on `#vp` via `ResizeObserver`), while keeping `#studioDrawer` (Timeline, v1, calibration, state-machine tabs) at full `.rs-center` width.
  - Added viewport top toolbar (5 framing cameras `Full Body`/`Upper Body`/`Face`/`Left Hand`/`Right Hand` in `camera-presets.ts`, Camera Reset, Floor Grid toggle via `THREE.GridHelper`, Transform Mode `Rotate (E)`/`Translate (W)`, Space `Local`/`World`, Pose actions `Reset`/`Mirror L↔R`/`Copy`/`Paste`, `4-View`, Inspector toggle, disabled Phase 2 reserved slot) with zero compound `"Lock & Continue with AI"` button and zero auto-send.
  - Extracted modular TS helpers (`camera-presets.ts`, `inspector-panel.ts`, `toolbar.ts`, `agent-view.ts`) shrinking `workspace.ts` to 39,817B (`< 40,960B`) and keeping all edited non-locale files `< 40,960B` with LF endings.
  - Added 32 `js.companion.rig_studio.*` keys across all 11 repository locale tables (`en`, `ko`, `ja`, `zh-Hans`, `zh-Hant`, `es`, `fr`, `de`, `pt-BR`, `ru`, `it`).
  - Applied owner `#vp` overlay directive (`9394e7475`): added exact-center `(50%, 50%)` 16px/1px gap-centered `pointer-events: none` DOM/SVG crosshair and retired the redundant dashed `SLOT 240px · 13% HEADROOM` safe-frame overlay while preserving target tethers, PiP, and 220/240/360 slot controls.
- **Verification:**
  - `cd agents-plugin-tool/frontend && npm run verify && node build.mjs`: 941 pass, 2 skip, 0 fail; 29 bundles built.
  - `cd agents-plugin-tool && go test ./internal/wsi18n/... ./internal/wsdashboard/... -run 'TestRigStudio|TestCompanionRigStudio|TestCSSInfiniteAnimationBudget|TestEvery|TestLocale|TestI18n'`: PASS (`internal/wsi18n` 2.500s, `internal/wsdashboard` 5.006s).
  - `node --test internal/wsdashboard/frontend-companion-rig-studio-pip.test.js internal/wsdashboard/frontend-companion-rig-studio-history.test.js`: 9/9 pass.
  - Real Chromium `TestCompanionRigStudio4PaneBrowser`: PASS (47.72s) across Dark/Light themes and collapsed/expanded Inspector states, crosshair `<0.01px` centering, absent safe-frame overlay, zero console/page errors.
- **Note for Phase 2 polish:** When `#studioInspectorPane` expands on narrower viewports, `.rs-vp-toolbar` / `.rs-f-tl` rows can slightly clip their rightmost buttons (`Paste`, `Phone`/`Both`); Phase 2 will wrap those toolbar rows cleanly.

### Phase 2: 55-Bone Humanoid FK Picking, Draft Pose / Auto-Key, Timeline Keyframe CRUD & Locks

Build modular TS authoring engines integrated with the existing classic history manager and clip-v2 compiler:

1. **55-Bone Normalized Humanoid Picking & FK Gizmo (`bone-gizmo.ts` + stage hooks):**
   - Expand stage bone discovery/selection to all 55 VRM normalized humanoid bones (`companion_pack_clips_v2.go#L265-L282`), skipping optional bones absent on the loaded VRM.
   - Attach `TransformControls` to selected bone proxies in Rotate (`E`) mode by default (Translate `W` for `hips`/IK/pole/look/props) supporting `Local` and `World` space, synced live with the collapsible Inspector sliders and skeleton/bone selector.
   - Implement `Reset` (selected bone or pose), `Mirror L↔R` (symmetric humanoid left/right bone mapping with handedness sign flip), `Copy Pose`, and `Paste Pose`.
2. **Explicit Draft Pose & Auto-Key (Default OFF) (`pose-draft.ts`):**
   - With Auto-Key OFF (default), gizmo/Inspector edits update a live draft pose overlay anchored at `draft_at_s` (`playhead_s`) and mark dirty state without overwriting clip steps; scrubbing/seeking away from `draft_at_s`, starting playback, switching clips/packs, or receiving an external/AI SSE reload clears the uncommitted draft overlay without mutating clip JSON (surfacing an inline notice if an external reload discarded a dirty draft).
   - Pressing `K` / clicking Key (or editing with Auto-Key ON) commits the draft pose cleanly into standard `ws-companion-clip/v2` `pose`/`bone`/`ik`/`prop` cues via the single existing classic history manager (`dashboard-companion-rig-studio-history.js`), deduplicating per-bone entries at the same cue time (`companion_pack_clips_v2.go#L451-L457`) and triggering the normal v2 save debounce.
3. **Timeline Keyframe CRUD, Easing, Seam Match & Locks (`timeline-ops.ts`, `locks.ts`):**
   - Implement Keyframe Insert (`K`), Duplicate, Delete, Drag-retime, Prev/Next navigation, Easing selector (the 7 valid v2 easings), and Seam Match (sync start/end poses) on the full-width Timeline, preserving remembered partial `loop: [a, b]` ranges (`A/workspace.ts#L456-L481`).
   - Implement `sessionStorage`-persisted Keyframe Locks keyed by `(pack_id, clip_key)` with stable key IDs across retimes: block local mutations on locked keys with inline feedback, and detect/flag external AI reload drift on locked keys with a one-click **"Restore locked keyframe"** action.
4. **Phase 2 Verification:**
   - Run `npm run verify` & frontend build (`agents-plugin-tool/frontend/`) including unit tests for 55-bone mirror/pose commit dedupe, Draft Pose lifecycle (Auto-Key OFF vs ON, scrub/clip-switch/reload discard, single classic history stack), timeline CRUD/easing/seam with partial `loop: [a, b]` preservation, and keyframe lock enforcement & external-reload drift restoration; verify all edited non-exempt files remain `< 40,960B` with LF endings.

### Result (c2f1e7beb) - 2026-12-05

- **Landed:**
  - `d1bffb754..c2f1e7beb` (18 commits):
    - **55-Bone Normalized Humanoid FK Picking & Gizmos (`bone-gizmo.ts`, `dashboard-companion-rig-studio-stage.js`, `dashboard-companion-rig-studio-stage-gizmos.js`, `stage.ts`, `bridge.ts`):** Expanded bone discovery/selection to all 55 VRM normalized humanoid bones accepted by clip-v2 (skipping absent optional bones), attached `TransformControls` (Rotate `E` default for bones, Translate `W` for `hips`/IK/pole/look/props, `Local`/`World` space), synced bidirectionally with the collapsible Inspector (`authoring-panel.ts`), and wired `Reset`, `Mirror L↔R`, `Copy Pose`, `Paste Pose`, and keyboard shortcuts (`shortcuts.ts`, preserving Q3 interactive-focus handling).
    - **Explicit Draft Pose & Auto-Key OFF (`pose-draft.ts`, `authoring-controller.ts`):** Auto-Key defaults to OFF; edits update a live draft overlay anchored at `draft_at_s` without mutating clip JSON until `K`/Key commit (or Auto-Key ON); scrub/playback/clip-switch/external-reload clears uncommitted drafts (with non-destructive reload notice); commits write strict deduplicated `ws-companion-clip/v2` cues via the single existing classic history manager (`dashboard-companion-rig-studio-history.js`).
    - **Timeline CRUD, Easing, Seam Match & Keyframe Locks (`timeline-ops.ts`, `locks.ts`, `authoring-timeline.ts`, `dashboard-companion-rig-studio-timeline.js`):** Added Insert (`K`), Duplicate, Delete, Drag-retime, Prev/Next, all 7 valid v2 easings, and Seam Match preserving remembered partial `loop: [a, b]` ranges; implemented `sessionStorage`-persisted Keyframe Locks keyed by `(pack_id, clip_key)` with stable key IDs across retimes, commit-before-lock in one history entry, mutation blocking with inline feedback, and external-reload drift banner with one-click **"Restore locked keyframe"** (zero non-v2 fields written to clip JSON; zero compound handoff button or auto-send).
    - **Toolbar wrap polish & 11-locale i18n:** Fixed responsive toolbar wrapping when `#studioInspectorPane` is expanded and translated all new Phase 2 strings across all 11 locale tables (`en`, `ko`, `ja`, `zh-Hans`, `zh-Hant`, `es`, `fr`, `de`, `pt-BR`, `ru`, `it`).
- **Verification:**
  - `cd agents-plugin-tool/frontend && npm run verify && node build.mjs`: 1,008 pass, 2 skip, 0 fail; 29 bundles built.
  - `cd agents-plugin-tool && go test ./internal/wsi18n/... ./internal/wsdashboard/... -run 'TestRigStudio|TestCompanionRigStudio|TestCSSInfiniteAnimationBudget|TestEvery|TestLocale|TestI18n'`: PASS (`internal/wsi18n` 2.414s, `internal/wsdashboard` 3.419s).
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio-pip.test.js agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio-history.test.js`: 9/9 pass.
  - Real Chromium `TestCompanionRigStudio4PaneBrowser`: PASS (50.76s) covering Phase 2 draft/commit/undo/redo/lock/seek/easing/retime, responsive Dark/Light 1440/1120 layouts, and all existing Phase 1 / Q1–Q7 suites with zero console/page errors.
  - All 41 changed files are LF-only and every non-exempt file is `< 40,960B` (`workspace.ts` 40,606B, `workspace.test.ts` 39,990B, `stage.js` 39,452B).

### Phase 3: AI Studio Awareness Packet & `studio.capture` 4-View Offscreen Quad Capture

Wire end-to-end human↔AI spatial and pose awareness across browser, daemon, and MCP:

1. **Additive Studio Awareness Packet (Browser ↔ Daemon ↔ Agent):**
   - Extend `A/context.ts`, `companion_studio_context.go`, `companion_studio_tools.go`, and `ambient.go` (`<ws-studio-context>`) with bounded optional browser-reported fields: `selected_at_s` (surfaced in `studio.inspect`), `selected_bone`, `selected_prop`, `selected_key_id`, `camera`, `locked_keyframes`, and `draft_pose` (`dirty`, `auto_key`, `draft_at_s`, deltas), while keeping `last_capture` strictly server-authoritative on `companionStudioBinding` (written only by `POST /api/companion/studio/capture` and projected into `studio.inspect` and `<ws-studio-context>`).
   - Upgrade `#studioAmbient` into the `🧠 Studio Context` chip (clickable popover/summary of active clip, playhead, selection, lock count, dirty draft) relying on automatic `<ws-studio-context>` flush via existing `before-send.ts` on normal user sends — do NOT add a compound `"Lock & Continue with AI"` button (`(2353)`).
   - Add a small generic same-origin parent→iframe `postMessage` handler (`wsCompanionCompact: "attach-ref"`, validating `event.origin === location.origin && event.source === window.parent` in compact embed mode, zero Rig Studio business logic in shared chrome) in `dashboard-composer-images.js` so the standalone `4-View` toolbar button can stage ONLY a pre-uploaded attachment filename into `imgs` / `[Image #N]` (no prompt prefill, no auto-send, no forced locking).
   - Update `RigStudioPrompt()` (`cmd/ws-mcp/companion_studio.go#L31`) and `ai-docs/manuals/companion-pet-rigging.md` for the awareness packet, locked-keyframe anchor rules, and `studio.capture`.
2. **`studio.capture` MCP Tool, SSE Waiter & Offscreen 2×2 WebGL Compositor (`quad-capture.ts`):**
   - Add `studio.capture` to `internal/mcp/toolsot/03_studio.d.ts`, regenerate `tools_generated.go`, wire `studio_tools.go` & `server_dispatch.go`, and register in `RigStudioToolset` + preapproved read-only permissions in `internal/wsagent/rig_studio_permission.go`.
   - Add `studio-capture` SSE event (`companion_studio_events.go`), 15s correlation-ID waiter (`companion_studio_tools.go`), and `POST /api/companion/studio/capture` (same-origin, size-capped PNG upload that atomically claims any `capture_id` waiter before writing `<16-hex>-1.png` under the Rig Studio session's `inbox/attachments/`, records server-authoritative `last_capture` on `companionStudioBinding`, and threads `last_capture.filename` into `Daemon.sendMessage`'s `keepRefs` for `wsinbox.SweepAttachments` until superseded and aged past `attachmentSweepAge`, or referenced by a chat send via `messageRequest.Refs`).
   - Implement `quad-capture.ts` + stage offscreen helper with an `issued_ms` freshness and `capture_id` dedupe guard matching `parseStudioPreview`: clone live `PerspectiveCamera` + create temporary Front/Side/Top `OrthographicCamera`s around model bounds/`orbit.target`, render via temporary `WebGLRenderTarget`s, flip rows and composite a labeled 2×2 PNG (Current + Front + Side + Top), restore all WebGL/camera/controls state in `finally` with zero canvas flash, and share the compositor between `studio.capture` SSE commands and the standalone manual viewport `4-View` toolbar button (staging only the uploaded ref into `#studioChat` when open, or opening the 4-View preview dialog with a PNG download action and inline notice when `#studioChat` is unavailable/closed per `(2353)`).
3. **Verification:**
   - **Frontend TS & Unit tests:** `npm run verify` & frontend build (`agents-plugin-tool/frontend/`), unit tests for 55-bone mirror/pose commit dedupe, draft pose Auto-Key OFF vs ON, partial `loop: [a, b]` preservation across CRUD/retime, lock enforcement & drift restoration, generic `attach-ref` composer staging & unavailable-chat fallback, and quad-capture camera/state restoration.
   - **Go unit/integration tests:** `go test ./internal/wsi18n/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsdashboard/... ./cmd/ws-mcp/...` (targeted suites covering `tool_catalog_test.go`, `rig_studio_role_test.go`, `rig_studio_permission_test.go`, `companion_studio_context` additive fields & `selected_at_s` parity, server-authoritative `last_capture` non-overwrite + `sendMessage` `keepRefs` pinning, `studio.capture` SSE waiter + atomic claim dedupe + disconnected browser graceful response + timeout) and `GOOS=windows go vet ./...`.
   - **Real-browser Chromium E2E test:** Capture Dark & Light themes (both Inspector collapsed and expanded) and compare side by side against `ai-docs/assets/mockups/261205/rig-studio-workflow-v1/index.html` (accounting for the `(2344)` collapsible right-viewport Inspector / full-width Timeline and `(2353)` decoupled primitives without the compound handoff button). Verify Inspector starts collapsed while Timeline spans full `.rs-center` width, opening Inspector reduces ONLY `#vp` width without shrinking `#studioDrawer`, 5 framing camera buttons + Grid toggle, selecting a humanoid bone + Inspector/gizmo edit under Auto-Key OFF -> Key (`K`) commit -> Undo/Redo -> Lock blocks delete/edit -> standalone manual `4-View` capture stages a non-empty PNG ref into `#studioChat` without auto-sending (and shows preview + download fallback when chat is unavailable) -> `🧠 Studio Context` reflects live state. Verify all non-exempt edited files remain `< 40,960B` with LF line endings.

### Result (261a9231f) - 2026-12-05

- **Landed:**
  - **Phase 3A Go Backend, MCP `studio.capture`, Permissions & Docs (`76b4f12f8`, `3d612d92e`, `b6a957aa3`, `3b1ba5b65`):**
    - Extended `POST /api/companion/studio/context` (within 32 KiB cap), `studio.inspect`, and `<ws-studio-context>` with additive bounded awareness fields (`selected_at_s` in `studio.inspect`, `selected_bone`, `selected_prop`, `selected_key_id`, `camera`, `locked_keyframes`, `draft_pose`) while keeping `last_capture` strictly server-authoritative on `companionStudioBinding` (never overwritten by debounced `/context` posts, written only by `POST /api/companion/studio/capture`, projected into `studio.inspect` and `<ws-studio-context>`).
    - Declared `studio.capture` (including owner-directed optional `hide_props?: boolean`, default `false`) in `internal/mcp/toolsot/03_studio.d.ts`, regenerated `tools_generated.go`, wired `studio_tools.go` & `server_dispatch.go`, and registered `studio.capture` in `RigStudioToolset` + preapproved read-only permissions (`internal/wsagent/rig_studio_permission.go`).
    - Added `studio-capture` SSE event (`companion_studio_events.go`), 15-second correlation-ID waiter (`companion_studio_tools.go`, `companion_studio_capture.go`), and `POST /api/companion/studio/capture` with atomic `capture_id` waiter claim BEFORE disk write (zero disk writes on duplicate/unknown/post-timeout `capture_id`), PNG validation, `<16-hex>-1.png` storage under session `wsinbox.AttachmentsDir`, and `Daemon.sendMessage` `keepRefs` pinning (`inbox_routes.go`, 39,235B) so active MCP captures survive `SweepAttachments` until superseded and aged.
    - Updated `RigStudioPrompt()` (`cmd/ws-mcp/companion_studio.go`, downstream-neutral) and `ai-docs/manuals/companion-pet-rigging.md`.
  - **Phase 3B Frontend AI Awareness, `quad-capture.ts`, `attach-ref` & Chromium E2E (`e3b827e5f..261a9231f`):**
    - Wired additive awareness fields in `context.ts` (never posting `last_capture`) and upgraded `#studioAmbient` into the clickable `🧠 Studio Context` chip (`studio-context-chip.ts`, zero compound `"Lock & Continue with AI"` button, zero auto-send).
    - Implemented offscreen 2×2 `WebGLRenderTarget` compositor (`quad-capture.ts`, `capture-controller.ts`, `dashboard-companion-rig-studio-stage.js`) incorporating both owner directives: (1) center-screen `NDC (0,0)` raycast first-hit against visible subject meshes only (excluding `GridHelper`, gizmos, hidden meshes, and hit proxies) with clamped ortho frustum and `orbit.target`/bounds fallback (`focus_source: "raycast" | "fallback"`), and (2) optional `hide_props` temporarily hiding stage props during raycast & capture with `"No Props"` header indicator and guaranteed visibility restoration in `finally`.
    - Upgraded `4-View` toolbar button into a compact split button (`4-View (with Props)` / `4-View (Avatar Only / No Props)`) across all 11 locales, staging only `[Image #N]` ref via generic same-origin parent→iframe `wsCompanionCompact: "attach-ref"` in `dashboard-composer-images.js` (compact mode only, no prompt prefill/auto-send) or opening a 4-View preview + PNG download dialog when `#studioChat` is unavailable/closed.
    - Deduplicated Inspector `Auto-Key` and `Bone` controls and shrank `workspace.ts` to 38,826B.
- **Verification:**
  - `cd agents-plugin-tool/frontend && npm run verify && node build.mjs`: 1,023 pass, 2 skip, 0 fail; 29 bundles built.
  - `cd agents-plugin-tool && go test ./internal/mcp ./internal/wsagent ./cmd/ws-mcp -run "TestStudio|TestRigStudio|TestToolCatalog|TestToolsGeneratedFreshness|TestCompanionStudio" -count=1`: PASS.
  - `cd agents-plugin-tool && go test -race ./internal/wsdashboard -run TestCompanionStudio -count=1`: PASS (6.562s).
  - `cd agents-plugin-tool && go test ./internal/wsi18n/... ./internal/wsdashboard/... -run 'TestRigStudio|TestCompanionRigStudio|TestCompanionStudio|TestCSSInfiniteAnimationBudget|TestComposerTextRefsBehavior|TestEvery|TestLocale|TestI18n'`: PASS (`internal/wsi18n` 3.688s, `internal/wsdashboard` 5.952s).
  - `cd agents-plugin-tool && GOOS=windows go vet ./...`: PASS (clean).
  - Real Chromium `TestCompanionRigStudio4PaneBrowser`: PASS (54.04s, zero `console.error` / `pageerror`), covering Phase 1/2/3 + `studio.capture` SSE (`hide_props` false/true) + manual `4-View` (with Props / No Props) + `attach-ref` staging + unavailable-chat preview/download fallback + `🧠 Studio Context` + all legacy suites.
  - Visual comparison: compared `/private/tmp/rig-phase3-captures/phase3-{dark,light}-{collapsed,expanded}.png` vs `/private/tmp/rig-phase3-captures/mockup-{dark,light}.png` (`ai-docs/assets/mockups/261205/rig-studio-workflow-v1/index.html`): **match** (with approved owner overrides `(2344)` collapsible right-viewport Inspector / full-width Timeline, `(2353)` decoupled primitives without compound handoff button, centered `#vp` crosshair, and removed dashed safe-frame overlay).
  - All edited non-exempt source files are `< 40,960B`, LF-only, zero added `time.Sleep`, `go.mod` remains `go 1.23.0`.

#### Edition (2b2e5adff) - 2026-12-05

- Resolved the single Important finding from independent `code-review-lite` (`b7068124f`): reconciled the keyframe lock sidecar in `authoring-controller.ts` across classic history undo/redo while preserving stable keyframe IDs across retime undo/redo, and extended `authoring-controller.test.ts` to cover post-undo easing and post-redo deletion.
- Fixed a real-browser Q1 `stdRef` preview lock-store mismatch exposed by the reconciliation (`2b2e5adff`): guarded `ensureLocks()` so read-only `std:*` preview items whose namespaced `item.key` differs from `clip.key` do not attach a pack keyframe lock store.
- Post-fix verification: `npm run verify && node build.mjs` (1,024 pass, 2 skip, 0 fail; 29 bundles), targeted Go + `-race` (`internal/wsi18n`, `internal/mcp`, `internal/wsagent`, `cmd/ws-mcp`, `internal/wsdashboard`) + `GOOS=windows go vet ./...` PASS, and real Chromium `TestCompanionRigStudio4PaneBrowser` PASS (52.91s, zero `console.error`/`pageerror`).


## Resolution (2026-12-05)

Implemented all 3 phases (collapsible right-viewport Inspector & toolbar, 55-bone FK / Draft Pose / Timeline CRUD & Locks, AI Studio Awareness Packet & studio.capture 4-View offscreen compositor with center-screen raycast and hide_props), resolved code-review-lite finding, and passed full verification including real Chromium E2E.
