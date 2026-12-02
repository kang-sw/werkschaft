---
title: "리깅 스튜디오 v2 파일 기반 에이전트 공동 저작 및 큐 숫자 미세조정 UI"
parent: 261201-epic-ws-companion-clip-v2-animation-system
related:
  261201-feat-ws-companion-clip-v2-schema-evaluator-porting: prerequisite landed in .done/ (cd123b6e2)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 83492d52066769b4
sage-review-completeness-reviewed: 83492d52066769b4
completed: 2026-12-02
---

# Rig Studio v2 File-First Agent Co-Authoring & Per-Parameter Numeric Fine-Tuning UI

## Background

Child #1 (`261201-feat-ws-companion-clip-v2-schema-evaluator-porting`, `.done/`) shipped the hardened `ws-companion-clip/v2` schema, Go `clips-v2/` T0 storage/validator/transitive-closure loader, shared 5-slot evaluator/mixer, built-in `std:` asset library, and a read-only AST guard in Rig Studio.

Today, however, Rig Studio (`/companion/studio`) still treats `clips-v2/` clips as read-only, has no embedded AI co-authoring loop, blocks official marketplace (`origin: zip`) packs without a one-click fork-to-local flow, does not expose built-in `std:` assets for preview/unpacking, and has no inbound live-reload channel when an agent edits a clip file on disk.

This ticket delivers Child #2 of `261201-epic-ws-companion-clip-v2-animation-system`: a file-first Rig Studio v2 agent co-authoring workspace where a dedicated hosted agent edits `<pack>/clips-v2/<key>.clip2.json` directly while the user scrubs the timeline, fine-tunes numeric literals via inline chips or 3D gizmos (preserving all S-expr structures), and sees zero-polling live reloads with full Undo/Redo and live dashboard companion sync.

## Approved Visual Reference

- **Tracked interactive mockup**: `ai-docs/assets/mockups/261201/rig-studio-v2-coauthor/index.html` (landed at `45be3b626`, comprising `index.html`, `styles.css`, `clip-fixtures.js`, `mock-api.js`, `stage-render.js`, `inspector.js`, `app.js`).
- Verification must include a side-by-side comparison of live Playwright browser captures (at wide `>= 1440px` and narrow `<= 1280px` viewports) against this tracked mockup.

## Decisions

- **Codex read boundary (`(1908)`, lead-confirmed)**: Refuse Codex Studio: shell-off removes its file-read surface and convention-only MCP supplies none. Admit Claude/Agy; do not widen tools. Supersedes Codex alternatives above.
- **Dedicated Studio hosted agent session & narrow pack-scoped security profile (`(1870)=a`, `(1888)`, `(1890)=a`, T0)**:
  - Rig Studio spawns/reuses a dedicated hosted lead session scoped to the active local pack directory (`~/.ws/companions/<pack-id>/`, non-Git `plain` mode) using the existing `wsagent.Record` fields (`Root` set directly to the local pack directory so `Record.Cwd` stays empty like other daemon-started companion sessions, `CompanionRole: "rig-studio"`, `CompanionSystemPrompt`) with zero persisted session-schema changes (`(1888)`, technical: `MintCompanionLead` accepts any plain directory as `Root` per `internal/mcp/agent_keys.go#L123-L136` and `record.go#L69-L72`, avoiding unnecessary `LeadOptions.Cwd` plumbing unless a path constraint surfaces; rejected: plumbing a duplicate `LeadOptions.Cwd` when `Root` already scopes native `read`/`edit`/`write` tools to the pack folder).
  - **Narrow pack-scoped security & tool-permission contract (`(1890)=a`)**:
    - Register `CompanionRoleRigStudio = "rig-studio"` in `MintCompanionLead` and `EnsureCompanionLead` (`agents-plugin-tool/internal/mcp/agent_keys.go#L127-L143`).
    - In `companionMarkerAllowsTool` (`agents-plugin-tool/internal/mcp/server_inventory.go#L100-L119`), allow only `ws/convention.read` for `rig-studio` (refusing `agent.*`, `mailbox.*`, `companion.*`, `tickets.*`, `git.*`, `exec.*`, `config.*`, and all other ws MCP tools).
    - In `companionApprovalAllows` (`agents-plugin-tool/internal/wsagent/companion_permission.go#L66-L77`), refuse all shell/exec requests and auto-allow only `ws/convention.read` and native read/search/edit/write tools whose target paths stay strictly confined within the session's active local pack `Root` (refusing any path outside `Root` or without a resolvable pack-local path).
    - **Approval-gated launch mode (`(1897)`, technical)**: Pin `rig-studio` session launches to an approval-gated permission mode (never `acceptEdits`, `bypassPermissions`, or any harness mode that auto-approves file writes without prompting; see `internal/wsagent/claude_policy.go#L17-L26`) so every native edit/write is guaranteed to pass through `companionApprovalAllows` and its pack-`Root` confinement check. Rejected: launching in `acceptEdits`/`bypassPermissions` (bypasses `companionApprovalAllows` path confinement).
    - Rejected: mirroring `companion-work`'s broad MCP/tool surface (`agent.*`, `mailbox.*`, memory tools); interactive per-write approval cards inside the compact chat iframe.
  - Startup prompt injects a concise Rig Studio co-authoring manual, mandates calling `ws/convention.read(name: "ws-companion-anim-clip")` before authoring/editing clips, and explains the injected `<ws-ambient>` Studio context block.
  - Studio page CSP adds `frame-src 'self'` so the embedded right-side chat mounts cleanly via `<iframe src="/s/{replyId}?frame=1&compact=1&studio=1">`.
  - Rejected: reusing the general Companion Brain session (pollutes workspace chat and lacks pack-directory scope); building a bespoke non-hosted chat protocol without native file tools.
- **Approval-capable harness gate (`(1899)`, announced/technical, lead-confirmed)**: Launch `rig-studio` only when the harness catalog advertises native tool approval; refuse `pi-rpc` and any harness with `ItemApproval == GradeUnsupported` with an actionable error naming approval-capable alternatives. This follows the fail-closed pack-Root write confinement in `(1890)=a`: `PiRPCCatalog` explicitly reports no native approval prompt (`agents-plugin-tool/internal/wsagent/pirpc.go:172-173`). Verify gated launch and pack confinement on approval-capable harnesses, plus refusal on unsupported harnesses. A new Pi RPC pre-tool approval transport is out of scope.
- **Native editing capability boundary (`(1907)`, announced/technical, lead-confirmed)**: Extend the fail-closed Studio launch gate to refuse `werk`, whose file editing calls authenticated MCP `fs.edit` / `fs.write` (`internal/werk/approval.go` and `file_calls.go`). The settled Studio inventory permits only `convention.read`, so this adapter cannot coauthor without forbidden inventory widening. Refuse it alongside `pi-rpc` and harnesses lacking native approval editing, with actionable `claude` / `codex` / `agy` alternatives. Preserve approval spelling policy tests; do not claim Werk end-to-end editing support or add a new transport.
- **File-first single source of truth, auto-cataloging & zero-polling hot reload (`(1871)=b`, `(1883)`, `(1884)`, `(1886)`, `(1889)`, `(1891)=a`)**:
  - `<pack-dir>/clips-v2/<key>.clip2.json` is the authoritative clip payload file shared between Rig Studio and the Studio agent, backed by automatic `pack.json` `clips_v2.actions` registration (`(1891)=a`).
  - **Auto-cataloging on daemon hook & unpack (`(1891)=a`, `(1895)`, `(1896)`)**: Because `loadCompanionLocalV2Clips` (`companion_pack_clip_v2_load.go#L239-L262`) only loads clips declared in `pack.json`'s `clips_v2` catalog (and `PUT /clips-v2/{key}` returns 409 on uncatalogued existing files per `companion_pack_clip_v2_routes.go#L270-L273`), whenever the daemon's Studio hook validates a new uncatalogued `clips-v2/<key>.clip2.json` written by the Studio agent — or `POST /api/companion/packs/{id}/clips-v2/unpack` writes one — the daemon automatically registers a `clips_v2.actions` entry in `pack.json` with derived `duration_s` and `loop`, `description: ""` (or built-in metadata when unpacked), and **`expose: false`** by default so new drafts/unpacked clips do not immediately enter the live companion `<<<ACTIONS>>>` catalog until explicitly toggled/exposed in Studio. If a newly agent-written file's key collides with an existing v1 catalog entry or `clips/` file (`(1865)`), registration is rejected and the daemon emits `clip-v2-error` + records `last_validation_error` so the agent can rename or fix it.
    - **Sentinel-key exclusion (`(1895)`, announced — forced by `(1891)=a` & `companion_pack_clip_v2_catalog.go#L136`)**: Keys in `companionSentinelKeys` (`idle`, `laptop_work`, `phone_hold`, `phone_typing`, `phone_putdown`, `knock_startle`, `wakeup_jolt` per `companion_pack_clips.go#L47`) are dropped if placed in `clips_v2.actions`, and placing them in `clips_v2.sentinels` would immediately override live companion behavior with no `expose` gate. Therefore, never auto-catalog sentinel keys: `unpack` skips sentinel-key refs (such as `std:motion/laptop_work`) and records them in `skipped` with a clear reason, and the daemon hook rejects newly agent-written sentinel-key `.clip2.json` files with `clip-v2-error` + `last_validation_error`.
    - **Actions catalog cap (`(1896)`, technical)**: Respect `companionActionsMax = 64` (`companion_pack_clips.go#L33`, `companion_pack_clip_v2_catalog.go#L146-L147`): when `clips_v2.actions` is at the 64-entry cap, refuse additional auto-registrations cleanly (`skipped` with cap reason in `unpack`, or `clip-v2-error` + `last_validation_error` in the daemon hook) instead of writing entries that silently drop on load.
    - Rejected: `expose: true` default (leaks unfinished drafts into live companion actions); forcing the agent to hand-edit `pack.json` (breaks file-first ergonomics and triggers 409 on Studio `PUT`); auto-registering sentinel keys under `clips_v2.sentinels` (bypasses `expose: false`).
  - **Agent -> Studio (zero polling, zero new Go deps)**: Do not add `fsnotify` or background timer polling. Hook Studio agent file-write tool completion and turn-end in the daemon to inspect changed `clips-v2/*.clip2.json` under the active pack, re-validate with `validateCompanionClipV2` (agents-plugin-tool/internal/wsdashboard/companion_pack_clips_v2.go#L22-L25), swap the in-memory pack snapshot, and broadcast an SSE event on `/api/companion/studio/events`.
  - On SSE update, Rig Studio hot-reloads the clip in place while preserving `playhead_s` and orbit camera, pushes the pre/post revision onto the Undo/Redo stack (`Ctrl+Z` reverts agent edits as well as user edits), and publishes `companion-packs-changed` on `BroadcastChannel("ws-companion-packs")` to update the live dashboard companion stage.
  - On validation failure (`(1886)`, technical): the daemon hook still reloads the pack snapshot so `pack.info.Rev` records the rejected file's digest (`companion_pack_clip_v2_load.go#L218-L235`) and sends the refreshed `etag` in `clip-v2-error`; Rig Studio keeps the last valid preview active, updates its cached `If-Match` revision so a subsequent user repair `PUT` or `Ctrl+Z` revert never deadlocks on `409 Conflict`, displays a non-destructive validation error banner, and forwards `last_validation_error` in the next turn's `<ws-ambient>` so the agent can self-correct. Rejected: skipping snapshot reload on validation error (traps Studio on 409 until the agent fixes disk bytes).
  - **User -> File -> Agent**: Slider/chip/gizmo dragging updates only in-memory 60fps preview (**0 disk I/O while dragging**). On release (300ms debounce) AND immediately before chat message submission, Studio persists once via `PUT /api/companion/packs/{id}/clips-v2/{key}` with `If-Match` revision checking so the agent's `read_file` always observes the latest user tweaks.
  - **Concurrent edits during active agent turn (`(1889)`, technical)**: Keep local scrubbing/chip/gizmo editing unlocked while an agent turn is running, display a subtle "Agent editing..." status indicator, and rely on the Undo/Redo stack's pre/post SSE snapshot (`Ctrl+Z`) to recover if an active-turn agent write overwrites an in-flight user save. Rejected: soft-locking the Studio inspector/viewport during long agent turns (blocks live preview tweaking).
  - **Pre-send cross-frame flush & failure handling (`(1883)`, technical)**: Rig Studio mounts the compact chat frame with `&studio=1` (`/s/{replyId}?frame=1&compact=1&studio=1`). When `&studio=1` is active, `dashboard-composer-delivery.js` pauses `sendMessage()` before `outboxAdd()` and performs a same-origin `postMessage` handshake (`wsCompanionCompact: "before-send"` -> parent awaits dirty `PUT /clips-v2/{key}` flush -> `wsCompanionCompact: "before-send-ack"` with `{ reqId, ok, error? }` and a bounded 5s timeout). If the flush fails (`409 Conflict`, validation/network error, or timeout), the composer aborts submission, keeps the draft intact, and Studio surfaces the save/conflict error banner rather than letting the agent read stale bytes. Non-Studio compact embeds (Companion Messenger, without `&studio=1`) bypass the handshake with zero delay. Rejected: fire-and-forget post-send `user-send` flush (races `PUT` against agent `read_file`); continuing chat send after a failed `PUT` (agent overwrites unsaved tweaks).
  - **Reload trigger boundary (`(1884)`, announced — forced by `(1871)=b`)**: Because `(1871)=b` forbids `fsnotify` and timer polling, hot reload observes strictly Studio-agent file-write tool completion and turn-end hooks (plus explicit `PUT /clips-v2/` and `unpack` routes). Watching arbitrary external-editor writes outside the Studio agent session has no declared trigger and stays out of scope.
  - Rejected: RAM-only draft store requiring custom MCP clip-mutation tools; `fsnotify` / background filesystem polling (extra dependency + Windows AV scan overhead).
- **Minimal manual UI + per-parameter numeric fine-tuning chips (`(1872)=a`, `(1878)=a`)**:
  - Lift Child #1's read-only guard for editable local `clips-v2/` clips while keeping `std:` assets read-only until unpacked and non-local/official packs read-only until forked.
  - Timeline exposes playback controls (`play`/`pause`, `loop`, `0.5x`/`1x`), `playhead_s` scrubber, and clickable `at` / `mark` markers that jump playhead and highlight active cues at that timestamp.
  - Cue Inspector defaults to **Compact Inline Chips (`컴팩트 칩`)** with a toggle to **Structured Param Rows (`구조화 행`)** (`(1878)=a`). Every numeric literal inside a cue — bone X/Y/Z degrees (`±1°`), IK/prop/anchor coordinates & `arc`/`offset` (`±0.01`), `uv_of` (`±0.01`), `at`/`dur` (`±0.05s`), `w`/`split`/`expr` (`±0.05`), and numeric arguments nested inside S-exprs (`[osc ...]`, `[add, [pos_of, ...], [...]]`, `pulse`, `noise`, `clamp`, `remap`) — renders as an interactive scrub/stepper/double-click chip with a modified indicator, preserving surrounding S-expr opcodes, references, and marks intact. Provide a collapsible **JSON Source** drawer for raw inspection/editing.
  - Rejected: full multi-track keyframe/curve DAW editor; structured-rows-only layout (too tall for dense 5–6 cue timestamps like `phone_check` `0.42s`); compact-only without structured fallback toggle.
- **Responsive hybrid chat docking (`(1877)=a`)**:
  - Wide desktop (`>= 1440px`): 4-column layout (`Left Clip Rail | 3D Stage + Timeline | Cue Inspector | Studio Agent Chat`) with collapsible/resizable chat column.
  - Narrow / laptop (`<= 1280px`): automatically collapses to 3 columns where the right pane switches between vertical split (Inspector top / Chat bottom) and tabs (Inspector / Chat), keeping the 3D viewport usable.
  - Rejected: always-4-column (crushes 3D stage at `<= 1280px`); always-tabbed (hides chat while tweaking numbers on wide displays).
- **Non-destructive 3D gizmo `opts.offset` patching & frozen v2.1 option set (`(1879)`, `(1892)=a`)**:
  - Keep the `ws-companion-clip/v2` (v2.1) closed option set frozen (`companion_pack_clips_v2.go#L295-L299`): `TransformControls` gizmos patch `opts.offset` incrementally on anchor-based (`pos_of` / `uv_of`) `ik`, `prop`, and `hips` cues (instead of flattening/expanding them to static `rel` coordinates), preserving VRM proportion invariance and the original S-expr AST.
  - For `look` (whose v2.1 option set is `{dur, ease, w}` with no `offset`) and `ik.pole` (a `Point` option value with no dedicated offset key): `rel`/literal cues remain directly draggable by patching their numeric coordinates, while anchor-based (`pos_of` / `uv_of`) `look` and `pole` gizmos render as **read-only reference markers** (with numeric fine-tuning chips available for any numeric literal arguments inside the cue).
  - Rejected: wrapping anchor-based `look`/`pole` targets in `["add", <anchor>, [dx, dy, dz]]` (grows AST depth and breaks `(1879)`); extending the v2.1 schema with `look.offset` / `ik.pole_offset` (breaks compatibility with `0.54.x` closed-option validators).
- **Official pack fork-to-local & built-in `std:` catalog unpack (`(1885)`, `(1887)`)**:
  - Add `POST /api/companion/packs/{id}/fork-local` to clone an installed official/non-local (`origin: zip`) pack into an editable local pack under `~/.ws/companions/<new-id>/` and open it in Rig Studio.
  - Left Clip Rail lists both `Pack clips-v2/` (editable local clips) and `Built-in std:` (`motion/*`, `pose/*`, `hand/*`, `fx/*` — clickable read-only preview with one-click **Unpack to `clips-v2/`** and **Unpack All** actions).
  - **Unpack overwrite & collision policy (`(1885)`, `(1887)`, technical)**: `POST /api/companion/packs/{id}/clips-v2/unpack` accepts optional `"overwrite": false` (default `false`; only `true` replaces an existing local `clips-v2/` clip). When `all: true`, unpack processes embedded groups in deterministic precedence order `motion` -> `pose` -> `hand` -> `fx` (alphabetical within each group), skipping any ref whose target key collides with an already-unpacked higher-precedence group (e.g., `motion/nod` wins over `fx/nod`, `motion/point` wins over `hand/point`), an existing `clips-v2/` clip (when `overwrite: false`), or an existing v1 catalog key (`(1865)`), recording each skipped ref and reason in `skipped` rather than silently renaming keys. Rejected: silent key renaming on collision (breaks `std:` -> local key correspondence); arbitrary filesystem iteration order.
- **Canonical built-in unpack key (`(1900)`, announced/technical, lead-confirmed)**: Derive the local target key/file from the validated embedded document's own canonical `key`, preserving exact embedded bytes and identity. Real refs `std:pose/idle-relaxed`, `std:hand/phone-grip`, and `std:fx/breath-calm` declare `idle_relaxed`, `phone_grip`, and `breath_calm`; local keys forbid hyphens. Apply existing overwrite/collision/group-precedence policy to that canonical key, with regression tests for all three refs. This uses existing identity rather than synthesizing a renamed key.
- **Embedded `ws-companion-anim-clip` convention (`T0`)**:
  - Add `agents-plugin-tool/internal/wsdoc/conventions/ws-companion-anim-clip.md` and register `"ws-companion-anim-clip"` in `conventionCanonicalNames` (`agents-plugin-tool/internal/wsdoc/conventions.go`). No new MCP tool is required because `ws/convention.read` already dispatches to `wsdoc.ReadConvention`.
- **In-memory bidirectional Studio `<ws-ambient>` context (0 disk I/O)**:
  - Add memory-only `POST /api/companion/studio/context` keyed by Studio session so debounced browser state (`pack_id`, `pack_dir`, `clip_key`, `clip_path`, `source_kind`, `playhead_s`, `selected_at_s`, `selected_cue_index`, `selected_target`, `recent_user_tweaks`, `last_validation_error`) is appended into `<ws-ambient>` via `wsagent/ambient.go` on turns for `CompanionRole == "rig-studio"`, without polluting chat history or writing files.
- **Compatibility tier: T0 transparent (`(1854)=a`)**:
  - Zero changes to persisted `wsagent.Record` schema, zero changes to `clips/` v1 files, zero new MCP tools/arguments, and strictly additive HTTP/SSE routes + embedded convention doc. Old binaries ignore new routes/docs and continue reading/writing existing packs and sessions cleanly; no minor bump or migration boundary.

## Agreed Contracts & Interfaces

### HTTP / SSE Endpoints

```text
POST /api/companion/packs/{id}/fork-local
  -> 200 { "pack": <CompanionPackSummary>, "id": "<new-local-pack-id>", "dir": "<abs-pack-dir>" }

POST /api/companion/packs/{id}/clips-v2/unpack
  body: { "refs": ["std:motion/phone_check", ...], "overwrite": false }   // or { "all": true, "overwrite": false }
  -> 200 { "unpacked": ["phone_check", ...], "skipped": [{ "ref": "std:fx/nod", "key": "nod", "reason": "..." }, ...], "catalog": [...] }

POST /api/companion/studio/session
  body: { "pack_id": "<local-pack-id>" }
  -> 200 { "reply_id": "<replyId>", "session_key": "<key>", "pack_id": "<id>", "cwd": "<abs-pack-dir>", "frame_url": "/s/<replyId>?frame=1&compact=1&studio=1" }

POST /api/companion/studio/context
  body: {
    "pack_id": "my-vrm-local",
    "clip_key": "phone_check",
    "clip_path": "clips-v2/phone_check.clip2.json",
    "source_kind": "pack" | "std",
    "playhead_s": 0.42,
    "selected_at_s": 0.42,
    "selected_cue_index": 2,
    "selected_target": "ik:r_hand",
    "recent_user_tweaks": [
      { "path": "steps[4][2].offset[2]", "before": 0.14, "after": 0.17, "at": "2026-12-01T13:10:00Z" }
    ],
    "last_validation_error": ""
  }
  -> 204 No Content   // memory-only; 0 disk I/O

GET /api/companion/studio/events?pack_id=<local-pack-id>
  Content-Type: text/event-stream
  event: clip-v2-updated
  data: { "pack_id": "...", "key": "phone_check", "etag": "...", "source": "agent" | "put" | "unpack", "clip": { ... } }
  event: clip-v2-error
  data: { "pack_id": "...", "key": "phone_check", "path": "clips-v2/phone_check.clip2.json", "etag": "...", "error": "..." }
```

### Injected `<ws-ambient>` Studio Block (Memory-Only)

```text
<ws-studio-context>
pack_id: my-vrm-local
pack_dir: /Users/.../.ws/companions/my-vrm-local
clip_key: phone_check
clip_path: clips-v2/phone_check.clip2.json
source_kind: pack
playhead_s: 0.42
selected_at_s: 0.42
selected_cue_index: 2
selected_target: ik:r_hand
recent_user_tweaks:
- steps[4][2].offset[2]: 0.14 -> 0.17
last_validation_error: (none)
</ws-studio-context>
```

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- **Applicable manuals** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md` — convention doc and agent prompt text must remain downstream-first (zero devenv-only paths/rules).
  - `ai-docs/manuals/skill-authoring.md` — apply invariant checklist when authoring `ws-companion-anim-clip.md` and the Studio session system prompt.
  - `ai-docs/manuals/release-compatibility.md` — preserve T0 compatibility across all Go routes, session records, and pack files.
  - `ai-docs/manuals/performance.md` — memory-only Studio context, zero polling, zero disk I/O while dragging sliders/chips/gizmos, minimal file touches on save/reload.
  - `ai-docs/manuals/dashboard-style.md` — Werkschaft borderless Material tonal surface system & canonical CSS tokens.
  - `ai-docs/manuals/frontend-typescript.md` — TypeScript authoring and generated bundle build pipeline (`agents-plugin-tool/frontend/` -> `internal/wsdashboard/assets/generated/`).
- **Zero new Go dependencies**: `agents-plugin-tool/go.mod` must not add `fsnotify` or other third-party libraries.
- **File size limit**: Keep every non-exempt source file strictly under `40,960` bytes; split cleanly across focused modules. Never edit `.gitattributes` directly.
- **AST fidelity**: Numeric fine-tuning chips and gizmo drags must mutate only the targeted numeric literal or `opts.offset` (on `ik`/`prop`/`hips` anchor cues; anchor-based `look`/`pole` gizmos remain read-only per `(1892)=a`) inside the authoritative JSON `steps` AST; never flatten S-exprs, strip marks, or coerce `loop` ranges.
- **Non-regression**: Legacy `ws-companion-clip/v1` `.clip.json` authoring/playback, live dashboard companion rendering, and Tauri packaging remain intact.
- **Deferred epic scope items**: Expression Pills with explicit Bake to Literal, signal pinning, and structured human-to-agent patch/snapshot feedback mentioned in `261201-epic-ws-companion-clip-v2-animation-system` Scope item 2 are deliberately deferred/superseded by this ticket's confirmed file-first agent co-authoring and per-parameter numeric fine-tuning chips design (`(1871)=b`, `(1872)=a`, `(1878)=a`); they are out of scope for Child #2.
- **Real VRM verification**: Final browser verification must run against real VRM 0.x and VRM 1.0 avatars and compare captures side by side against `ai-docs/assets/mockups/261201/rig-studio-v2-coauthor/index.html`.

## Prior Decisions

- 45be3b626 (2026-12-01, commit): "Owner approved (1876)=a to review an interactive Rig Studio v2 co-authoring mockup before Child #2 ticket/implementation." — bearing: supports
- 054341ba (2026-12-01, commit): "Read raw JSON into null-prototype records so duplicate and inherited keys cannot be concealed by normal object decoding." — bearing: constrains
- 261128-feat-ws-companion-control-rig-studio-and-action-catalog (2026-11-28, Result (7f5d37af5) - 2026-11-28): "Added second esbuild entry `assets/companion-rig-studio-runtime.mjs`" — bearing: constrains
- 261201-feat-ws-companion-3d-docked-background-scenes (2026-12-01, Decisions): "Capture in `todo/` now and defer `ready/` promotion and implementation until Child #2 (`261201-feat-ws-companion-rig-studio-v2-coauthor`) lands." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/, internal/wsagent/ambient.go, internal/wsdoc/conventions.go, internal/wsdashboard/companion_rig_studio.go under agents-plugin-tool/ |
| scope.surface | cross-module | Hosted sessions, pack storage, HTTP/SSE routes, embedded conventions, and Studio frontend |
| scope.new_public_symbol | yes | New caller-visible studio/session, studio/context, studio/events, fork-local and unpack HTTP routes |
| scope.new_type_contract | yes | Studio context payload and clip-v2-updated / clip-v2-error event contracts |
| scope.test_surface | new-files | Planned ws_companion_anim_clip_convention_test.go and new AST numeric-chip Node tests; existing companion_pack_clip_v2_routes_test.go |
| complexity.reuse_points | confirmed | Read wsagent/ambient.go, wsdoc/conventions.go, companion_pack_clip_v2_routes.go, companion_pack_clip_v2_load.go and frontend/src/lib/companion-clip-v2/mixer.ts under agents-plugin-tool/ |
| complexity.side_effect_risk | high | Agent and browser writes coordinate authoritative clip bytes, revisions, cached packs and SSE delivery |
| risk.correctness | high | AST fidelity, concurrent revisions and Undo/Redo across agent edits must agree |
| risk.fit | high | Dedicated hosted session and embedded chat must integrate with existing session and Studio lifecycles |
| risk.test | high | Cross-frame pre-send flush, zero-polling reload and real VRM 0.x/1.0 browser verification span multiple runtimes |
| risk.security_or_contract | high | Hosted file tools access local pack paths and additive write routes must preserve author gates and T0 storage isolation |

## Phases

### Phase 1: Backend Studio Session, Fork/Unpack, Convention, Ambient & Zero-Polling SSE Plumbing

Implement the T0 Go backend surface and embedded documentation needed for file-first Rig Studio v2 co-authoring:

1. **Embedded `ws-companion-anim-clip` convention**:
   - Create `agents-plugin-tool/internal/wsdoc/conventions/ws-companion-anim-clip.md` documenting the live `ws-companion-clip/v2` schema (envelope, 13 cue opcodes, 22 value opcodes, 3 static types, hard limits, 55 humanoid bones, anchors/sockets, VRM 0.x/1.0 coordinate rules, common pitfalls, and concise authoring recipes).
   - Register `"ws-companion-anim-clip"` in `agents-plugin-tool/internal/wsdoc/conventions.go` and add contract tests (`ws_companion_anim_clip_convention_test.go`) verifying stem/filename resolution and key grammar sections.
2. **Official pack fork-to-local & `std:` unpack routes (`(1885)`, `(1887)`, `(1891)=a`, `(1895)`, `(1896)`)**:
   - Add `POST /api/companion/packs/{id}/fork-local` to duplicate a non-local/official pack into a new local pack directory under the companion packs root, rewriting origin metadata cleanly as `local` without mutating the source pack.
   - Add `POST /api/companion/packs/{id}/clips-v2/unpack` supporting single/multi `std:` refs, `all: true`, and optional `"overwrite": false` (default `false`), applying deterministic group precedence `motion` -> `pose` -> `hand` -> `fx` (alphabetical within group), recording collisions (duplicate key from lower-precedence group, existing `clips-v2/` without `overwrite: true`, v1 key collision per `(1865)`, sentinel keys such as `std:motion/laptop_work` per `(1895)`, or `clips_v2.actions` at the `companionActionsMax = 64` cap per `(1896)`) in `skipped` without renaming or writing dropped entries, registering each newly unpacked clip in `pack.json` `clips_v2.actions` with derived `duration_s`/`loop` and `expose: false` default (`(1891)=a`), refreshing the in-memory pack snapshot, and returning the updated catalog.
3. **Dedicated Studio hosted session, narrow role gates & CSP (`(1888)`, `(1890)=a`, `(1897)`)**:
   - Register `CompanionRoleRigStudio = "rig-studio"` across the companion role gates (`(1890)=a`): accept `"rig-studio"` in `MintCompanionLead` / `EnsureCompanionLead` (`internal/mcp/agent_keys.go`), allow only `ws/convention.read` in `companionMarkerAllowsTool` (`internal/mcp/server_inventory.go`), and in `companionApprovalAllows` (`internal/wsagent/companion_permission.go`) refuse all shell/exec requests while auto-allowing only `ws/convention.read` and native read/search/edit/write tools whose target paths resolve strictly inside the session's active local pack `Root`. Pin `rig-studio` launch permission mode to approval-gated mode (never `acceptEdits`/`bypassPermissions` or equivalent auto-approve sandbox, `(1897)`) so every edit/write routes through `companionApprovalAllows`.
   - Add `POST /api/companion/studio/session` (and runtime wiring alongside `agents-plugin-tool/cmd/ws-mcp/companion_runtime.go`) to create or reuse one dedicated hosted lead session per active local pack (`CompanionRole: "rig-studio"`, `Record.Root` set directly to the local pack directory in non-Git `plain` mode so `Record.Cwd` stays empty, startup `CompanionSystemPrompt` instructing the Studio co-authoring workflow and mandatory `ws/convention.read(name: "ws-companion-anim-clip")`).
   - Update Rig Studio CSP (`companion_rig_studio.go`) to allow `frame-src 'self'` for embedding `/s/{replyId}?frame=1&compact=1&studio=1`.
4. **Memory-only Studio `<ws-ambient>` context**:
   - Add an in-memory Studio context store + `POST /api/companion/studio/context` route (0 disk I/O).
   - Extend `wsagent/ambient.go` to inject the `<ws-studio-context>` block into `<ws-ambient>` on turns for `CompanionRole == "rig-studio"` sessions without altering visible chat history.
5. **Zero-polling agent-write/turn-end validation, auto-cataloging & SSE push (`(1886)`, `(1891)=a`, `(1895)`, `(1896)`)**:
   - Add `GET /api/companion/studio/events?pack_id=<id>` SSE stream.
   - Hook Studio agent file-write tool completions and turn-end notifications (plus `PUT /clips-v2/` and `unpack` routes) to detect modified `clips-v2/*.clip2.json` files in the active pack (comparing mtime/size/hash in memory, zero timer polling, zero `fsnotify`), validate via `validateCompanionClipV2` (agents-plugin-tool/internal/wsdashboard/companion_pack_clips_v2.go#L22-L25), and:
     - On valid new uncatalogued clip (`(1891)=a`, `(1895)`, `(1896)`): reject with `clip-v2-error` + `last_validation_error` if the key collides with a v1 clip/catalog entry (`(1865)`), is a sentinel key (`companionSentinelKeys`, `(1895)`), or `clips_v2.actions` is already at the `companionActionsMax = 64` cap (`(1896)`); otherwise auto-register a `clips_v2.actions` entry in `pack.json` with derived `duration_s`/`loop` and `expose: false` before reloading the snapshot so the clip is served and Studio's subsequent `PUT` never hits 409.
     - Reload the pack store snapshot on **both** success and validation failure (so `pack.info.Rev` covers rejected-file digests and subsequent `If-Match` `PUT` / `Ctrl+Z` revert never sticks on 409): emit `clip-v2-updated` on success, or emit `clip-v2-error` (carrying the refreshed `etag`) + record `last_validation_error` in the in-memory Studio context on failure.
- **Verification**: Go unit and HTTP/SSE route tests covering `ws-companion-anim-clip` convention lookup, `fork-local`, `clips-v2/unpack` (including `overwrite: false`/`true`, `motion`>`pose`>`hand`>`fx` built-in `nod`/`point` collisions, v1 collision skipping, `std:motion/laptop_work` sentinel-key skipping per `(1895)`, `companionActionsMax = 64` cap skipping per `(1896)`, and `pack.json` `clips_v2.actions` registration with `expose: false`), `CompanionRoleRigStudio` gates (`MintCompanionLead`/`EnsureCompanionLead`, `companionMarkerAllowsTool` allowing only `ws/convention.read`, approval-gated launch-mode pinning per `(1897)`, and `companionApprovalAllows` allowing pack-scoped read/search/edit/write while refusing shell and out-of-pack paths across harnesses), `studio/session` (T0 `Record` round-trip, `Root`, `CompanionRole`), `studio/context` ambient injection, zero-polling agent-write -> `validateCompanionClipV2` (agents-plugin-tool/internal/wsdashboard/companion_pack_clips_v2.go#L22-L25) -> auto-cataloging new agent-written clips with `expose: false` (and v1-collision, sentinel-key, and 64-cap rejections) -> SSE `clip-v2-updated` / `clip-v2-error` (including snapshot/etag refresh on failure so repair `PUT` succeeds), and Studio CSP `frame-src 'self'`. Run `GOOS=windows go vet ./...` and targeted `go test`.

### Result (95929f4e1) - 2026-12-02

Landed T0 sessions/gates, convention, fork/unpack, RAM ambient and validation/SSE. Build, Windows vet, focused Go/race47 and wsdoc passed. Lite review a4aa63a5 Important fixed in 8b40cea85; event ordering fixed in 95929f4e1. Agy universal read/search confinement remains unverified. No schema/dependency change.

### Phase 2: Rig Studio v2 Co-Authoring UI, Numeric Fine-Tuning Chips, Gizmo Offset Patching & Real-VRM E2E

Build the Rig Studio v2 frontend co-authoring experience matching `ai-docs/assets/mockups/261201/rig-studio-v2-coauthor/index.html` on top of Phase 1's landed backend APIs (pending 261201-feat-ws-companion-rig-studio-v2-coauthor#phase1):

1. **Responsive hybrid layout & embedded Studio Agent chat**:
   - Upgrade `/companion/studio` template and styles (`ai-docs/manuals/dashboard-style.md` tokens) to the approved responsive hybrid layout (`(1877)=a`): 4-column docked (`Left Clip Rail | 3D Stage + Timeline | Cue Inspector | Studio Agent Chat`) with collapsible/resizable chat at `>= 1440px`, auto-switching at `<= 1280px` to 3 columns with a right-pane vertical-split / tab switcher.
   - Mount `<iframe src="/s/{replyId}?frame=1&compact=1&studio=1">` via `POST /api/companion/studio/session` when an editable local pack is active, with a compact collapsible live `<ws-ambient>` status bar showing synced pack/clip/playhead/tweaks.
2. **Official pack fork banner & `std:` library rail**:
   - When an official/non-local (`origin: zip`) pack is selected, show a non-destructive read-only banner with a one-click **Fork to Local Pack** action (`POST /api/companion/packs/{id}/fork-local`) that forks and switches immediately into editable mode.
   - Populate the Left Clip Rail with both `Pack clips-v2/` (editable) and `Built-in std:` (`motion/*`, `pose/*`, `hand/*`, `fx/*` read-only preview + one-click **Unpack** and **Unpack All** actions).
3. **AST-preserving numeric fine-tuning chips & timeline markers (`(1872)=a`, `(1878)=a`)**:
   - Lift the read-only guard on local `clips-v2/` clips while keeping `std:` and non-local packs read-only.
   - Render clickable `at` and `mark` markers on the timeline to jump `playhead_s` and list active cues at the selected timestamp.
   - Implement a pure AST numeric-literal extractor and patcher (in `agents-plugin-tool/frontend/` TypeScript with Node unit tests) exposing every numeric literal inside cues — including nested S-expr arguments (`osc`, `add`, `pos_of`, `uv_of`, `pulse`, `noise`, `clamp`, `remap`) — as interactive scrub/stepper/double-click chips (`컴팩트 칩` default + `구조화 행` toggle) with modified indicators and a collapsible **JSON Source** drawer.
4. **Non-destructive 3D gizmo `opts.offset` patching (`(1879)`, `(1892)=a`)**:
   - Connect `TransformControls` gizmos to active `clip/v2` cues so drags preview at 60fps in memory (0 disk I/O): patch `opts.offset` incrementally on anchor-based (`pos_of`/`uv_of`) `ik`, `prop`, and `hips` cues without flattening anchors to `rel`; allow direct numeric coordinate dragging on `rel`/literal `look` and `pole` cues; and render anchor-based (`pos_of`/`uv_of`) `look` and `pole` gizmos as read-only reference markers (preserving the frozen v2.1 schema).
5. **Live file-first synchronization, Undo/Redo & pre-chat flush (`(1871)=b`, `(1883)`, `(1886)`, `(1889)`, `(1891)=a`)**:
   - Debounced release save (300ms) + opt-in `&studio=1` cross-frame `before-send` / `before-send-ack` pre-chat-send flush via `PUT /api/companion/packs/{id}/clips-v2/{key}` with `If-Match` handling (aborting submission and preserving composer draft + surfacing error banner on flush failure/409). Keep local editing unlocked with a subtle active-turn indicator while the agent is busy, relying on Undo/Redo to recover if an active-turn agent write overwrites a concurrent save (`(1889)`).
   - Subscribe to `GET /api/companion/studio/events?pack_id=<id>`: hot-reload preview preserving `playhead_s` and orbit camera, push Undo/Redo stack entries (`Ctrl+Z` / `Ctrl+Shift+Z` undoing both user and agent edits), broadcast `companion-packs-changed` on `BroadcastChannel("ws-companion-packs")`, and display a non-destructive red validation error banner on `clip-v2-error` (updating cached `etag` so repair/Undo `PUT` succeeds) while keeping the last valid pose intact.
   - Push debounced Studio context snapshots to `POST /api/companion/studio/context` (including `recent_user_tweaks`).
- **Verification**:
  - Frontend TypeScript build + Node unit tests for `clip/v2` AST numeric-chip extraction/patching (S-expr preservation, `opts.offset` non-destructive gizmo patch on `ik`/`prop`/`hips`, read-only anchor `look`/`pole` vs draggable `rel`/literal `look`/`pole` per `(1892)=a`), Undo/Redo across agent SSE reloads and concurrent active-turn saves (`(1889)`), `&studio=1` pre-send flush/abort-on-error handshake (`(1883)`), `clip-v2-error` etag refresh (`(1886)`), and ambient payload serialization.
  - Playwright headless Chromium E2E against a real running daemon and real VRM 0.x & VRM 1.0 avatars covering: official pack fork-to-local, `std:` unpack (confirming `expose: false` default in catalog), `phone_check` numeric chip scrubbing + Undo/Redo, Studio-agent clip write + daemon hook trigger -> zero-polling SSE hot-reload preserving `playhead_s` + `clip-v2-error` banner (`(1884)`), embedded chat iframe load without CSP violations, and side-by-side capture comparison against `ai-docs/assets/mockups/261201/rig-studio-v2-coauthor/index.html` at both `1440px` and `1280px`.

### Result (95929f4e1) - 2026-12-02

Landed responsive coauthoring, AST chips/gizmos, history/SSE and pre-send flush. Strict frontend194, build7, VM26, event/race4, i18n22 and real VRM0/1 coauthor E2E passed; legacy E2E passed at909f00cac. Broad run initially failed namespace/load-sensitive tests and unused Saved key; isolated reruns and restored-toast checks passed. Compared /tmp/rig-studio-review-ui-qa/actual-{1440,1280-split,1280-tabs}.png vs /tmp/rig-studio-v2-qa/reference-{1440,1280-split,1280-tabs}.png: mismatch (headers, controls, timeline, source footer, narrow fold); responsive structure matches. No re-review under lite policy.
