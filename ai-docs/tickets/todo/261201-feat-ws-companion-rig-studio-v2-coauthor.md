---
title: "리깅 스튜디오 v2 파일 기반 에이전트 공동 저작 및 큐 숫자 미세조정 UI"
parent: 261201-epic-ws-companion-clip-v2-animation-system
related:
  261201-feat-ws-companion-clip-v2-schema-evaluator-porting: prerequisite landed in .done/ (cd123b6e2)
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

- **Dedicated Studio hosted agent session (`(1870)=a`, T0)**:
  - Rig Studio spawns/reuses a dedicated hosted lead session scoped to the active local pack directory (`~/.ws/companions/<pack-id>/`, non-Git `plain` mode) using the existing `wsagent.Record` fields (`Cwd`, `CompanionRole: "rig-studio"`, `CompanionSystemPrompt`) with zero persisted session-schema changes.
  - Plumb `Cwd` through `LeadOptions` into `Record.Cwd` where needed so the agent's native `read`/`edit`/`write` tools operate directly inside the active local pack folder.
  - Startup prompt injects a concise Rig Studio co-authoring manual, mandates calling `ws/convention.read(name: "ws-companion-anim-clip")` before authoring/editing clips, and explains the injected `<ws-ambient>` Studio context block.
  - Studio page CSP adds `frame-src 'self'` so the embedded right-side chat mounts cleanly via `<iframe src="/s/{replyId}?frame=1&compact=1">`.
  - Rejected: reusing the general Companion Brain session (pollutes workspace chat and lacks pack-directory `Cwd`); building a bespoke non-hosted chat protocol without native file tools.
- **File-first single source of truth & zero-polling hot reload (`(1871)=b`)**:
  - `<pack-dir>/clips-v2/<key>.clip2.json` is the sole authoritative file shared between Rig Studio and the Studio agent.
  - **Agent -> Studio (zero polling, zero new Go deps)**: Do not add `fsnotify` or background timer polling. Hook Studio agent file-write tool completion and turn-end in the daemon to inspect changed `clips-v2/*.clip2.json` under the active pack, re-validate with `ValidateClipV2`, swap the in-memory pack snapshot, and broadcast an SSE event on `/api/companion/studio/events`.
  - On SSE update, Rig Studio hot-reloads the clip in place while preserving `playhead_s` and orbit camera, pushes the pre/post revision onto the Undo/Redo stack (`Ctrl+Z` reverts agent edits as well as user edits), and publishes `companion-packs-changed` on `BroadcastChannel("ws-companion-packs")` to update the live dashboard companion stage.
  - On validation failure, Rig Studio keeps the last valid preview active, displays a non-destructive validation error banner, and forwards `last_validation_error` in the next turn's `<ws-ambient>` so the agent can self-correct.
  - **User -> File -> Agent**: Slider/chip/gizmo dragging updates only in-memory 60fps preview (**0 disk I/O while dragging**). On release (300ms debounce) AND immediately before chat message submission, Studio persists once via `PUT /api/companion/packs/{id}/clips-v2/{key}` with `If-Match` revision checking so the agent's `read_file` always observes the latest user tweaks.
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
- **Non-destructive 3D gizmo `opts.offset` patching (`(1879)`, technical)**:
  - Connecting existing `TransformControls` gizmos (`ik`, `pole`, `prop`, `look`) to `clip/v2` cues must patch `opts.offset` incrementally on anchor-based (`pos_of` / `uv_of`) cues instead of flattening/expanding them to static `rel` coordinates, preserving VRM proportion invariance and the original S-expr AST.
- **Official pack fork-to-local & built-in `std:` catalog unpack**:
  - Add `POST /api/companion/packs/{id}/fork-local` to clone an installed official/non-local (`origin: zip`) pack into an editable local pack under `~/.ws/companions/<new-id>/` and open it in Rig Studio.
  - Left Clip Rail lists both `Pack clips-v2/` (editable local clips) and `Built-in std:` (`motion/*`, `pose/*`, `hand/*`, `fx/*` — clickable read-only preview with one-click **Unpack to `clips-v2/`** and **Unpack All** actions).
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
  body: { "refs": ["std:motion/phone_check", ...] }   // or { "all": true }
  -> 200 { "unpacked": ["phone_check", ...], "skipped": [...], "catalog": [...] }

POST /api/companion/studio/session
  body: { "pack_id": "<local-pack-id>" }
  -> 200 { "reply_id": "<replyId>", "session_key": "<key>", "pack_id": "<id>", "cwd": "<abs-pack-dir>", "frame_url": "/s/<replyId>?frame=1&compact=1" }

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
  data: { "pack_id": "...", "key": "phone_check", "path": "clips-v2/phone_check.clip2.json", "error": "..." }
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

- **Applicable manuals** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md` — convention doc and agent prompt text must remain downstream-first (zero devenv-only paths/rules).
  - `ai-docs/manuals/skill-authoring.md` — apply invariant checklist when authoring `ws-companion-anim-clip.md` and the Studio session system prompt.
  - `ai-docs/manuals/release-compatibility.md` — preserve T0 compatibility across all Go routes, session records, and pack files.
  - `ai-docs/manuals/performance.md` — memory-only Studio context, zero polling, zero disk I/O while dragging sliders/chips/gizmos, minimal file touches on save/reload.
  - `ai-docs/manuals/dashboard-style.md` — Werkschaft borderless Material tonal surface system & canonical CSS tokens.
  - `ai-docs/manuals/frontend-typescript.md` — TypeScript authoring and generated bundle build pipeline (`agents-plugin-tool/frontend/` -> `internal/wsdashboard/assets/generated/`).
- **Zero new Go dependencies**: `agents-plugin-tool/go.mod` must not add `fsnotify` or other third-party libraries.
- **File size limit**: Keep every non-exempt source file strictly under `40,960` bytes; split cleanly across focused modules. Never edit `.gitattributes` directly.
- **AST fidelity**: Numeric fine-tuning chips and gizmo drags must mutate only the targeted numeric literal or `opts.offset` inside the authoritative JSON `steps` AST; never flatten S-exprs, strip marks, or coerce `loop` ranges.
- **Non-regression**: Legacy `ws-companion-clip/v1` `.clip.json` authoring/playback, live dashboard companion rendering, and Tauri packaging remain intact.
- **Real VRM verification**: Final browser verification must run against real VRM 0.x and VRM 1.0 avatars and compare captures side by side against `ai-docs/assets/mockups/261201/rig-studio-v2-coauthor/index.html`.

## Phases

### Phase 1: Backend Studio Session, Fork/Unpack, Convention, Ambient & Zero-Polling SSE Plumbing

Implement the T0 Go backend surface and embedded documentation needed for file-first Rig Studio v2 co-authoring:

1. **Embedded `ws-companion-anim-clip` convention**:
   - Create `agents-plugin-tool/internal/wsdoc/conventions/ws-companion-anim-clip.md` documenting the live `ws-companion-clip/v2` schema (envelope, 13 cue opcodes, 22 value opcodes, 3 static types, hard limits, 55 humanoid bones, anchors/sockets, VRM 0.x/1.0 coordinate rules, common pitfalls, and concise authoring recipes).
   - Register `"ws-companion-anim-clip"` in `agents-plugin-tool/internal/wsdoc/conventions.go` and add contract tests (`ws_companion_anim_clip_convention_test.go`) verifying stem/filename resolution and key grammar sections.
2. **Official pack fork-to-local & `std:` unpack routes**:
   - Add `POST /api/companion/packs/{id}/fork-local` to duplicate a non-local/official pack into a new local pack directory under the companion packs root, rewriting origin metadata cleanly as `local` without mutating the source pack.
   - Add `POST /api/companion/packs/{id}/clips-v2/unpack` supporting single/multi `std:` refs and `all: true`, writing validated `.clip2.json` files into `<pack>/clips-v2/` without clobbering existing clips unless explicitly requested, refreshing the in-memory pack snapshot, and returning the updated catalog.
3. **Dedicated Studio hosted session & CSP**:
   - Add `POST /api/companion/studio/session` (and runtime wiring alongside `companion_runtime.go`) to create or reuse one dedicated hosted lead session per active local pack (`CompanionRole: "rig-studio"`, `Record.Cwd` set to the local pack directory in non-Git `plain` mode, startup `CompanionSystemPrompt` instructing the Studio co-authoring workflow and mandatory `ws/convention.read(name: "ws-companion-anim-clip")`).
   - Update Rig Studio CSP (`companion_rig_studio.go`) to allow `frame-src 'self'` for embedding `/s/{replyId}?frame=1&compact=1`.
4. **Memory-only Studio `<ws-ambient>` context**:
   - Add an in-memory Studio context store + `POST /api/companion/studio/context` route (0 disk I/O).
   - Extend `wsagent/ambient.go` to inject the `<ws-studio-context>` block into `<ws-ambient>` on turns for `CompanionRole == "rig-studio"` sessions without altering visible chat history.
5. **Zero-polling agent-write/turn-end validation & SSE push**:
   - Add `GET /api/companion/studio/events?pack_id=<id>` SSE stream.
   - Hook Studio agent file-write tool completions and turn-end notifications (plus `PUT /clips-v2/` and `unpack` routes) to detect modified `clips-v2/*.clip2.json` files in the active pack (comparing mtime/size/hash in memory, zero timer polling, zero `fsnotify`), validate via `ValidateClipV2`, update the pack store snapshot on success and emit `clip-v2-updated`, or emit `clip-v2-error` + record `last_validation_error` in the in-memory Studio context on failure.
- **Verification**: Go unit and HTTP/SSE route tests covering `ws-companion-anim-clip` convention lookup, `fork-local`, `clips-v2/unpack`, `studio/session` (T0 `Record` round-trip, `Cwd`, `CompanionRole`), `studio/context` ambient injection, zero-polling agent-write -> `ValidateClipV2` -> SSE `clip-v2-updated` / `clip-v2-error` delivery, and Studio CSP `frame-src 'self'`. Run `GOOS=windows go vet ./...` and targeted `go test`.

### Phase 2: Rig Studio v2 Co-Authoring UI, Numeric Fine-Tuning Chips, Gizmo Offset Patching & Real-VRM E2E

Build the Rig Studio v2 frontend co-authoring experience matching `ai-docs/assets/mockups/261201/rig-studio-v2-coauthor/index.html` on top of Phase 1's landed backend APIs:

1. **Responsive hybrid layout & embedded Studio Agent chat**:
   - Upgrade `/companion/studio` template and styles (`ai-docs/manuals/dashboard-style.md` tokens) to the approved responsive hybrid layout (`(1877)=a`): 4-column docked (`Left Clip Rail | 3D Stage + Timeline | Cue Inspector | Studio Agent Chat`) with collapsible/resizable chat at `>= 1440px`, auto-switching at `<= 1280px` to 3 columns with a right-pane vertical-split / tab switcher.
   - Mount `<iframe src="/s/{replyId}?frame=1&compact=1">` via `POST /api/companion/studio/session` when an editable local pack is active, with a compact collapsible live `<ws-ambient>` status bar showing synced pack/clip/playhead/tweaks.
2. **Official pack fork banner & `std:` library rail**:
   - When an official/non-local (`origin: zip`) pack is selected, show a non-destructive read-only banner with a one-click **Fork to Local Pack** action (`POST /api/companion/packs/{id}/fork-local`) that forks and switches immediately into editable mode.
   - Populate the Left Clip Rail with both `Pack clips-v2/` (editable) and `Built-in std:` (`motion/*`, `pose/*`, `hand/*`, `fx/*` read-only preview + one-click **Unpack** and **Unpack All** actions).
3. **AST-preserving numeric fine-tuning chips & timeline markers (`(1872)=a`, `(1878)=a`)**:
   - Lift the read-only guard on local `clips-v2/` clips while keeping `std:` and non-local packs read-only.
   - Render clickable `at` and `mark` markers on the timeline to jump `playhead_s` and list active cues at the selected timestamp.
   - Implement a pure AST numeric-literal extractor and patcher (in `agents-plugin-tool/frontend/` TypeScript with Node unit tests) exposing every numeric literal inside cues — including nested S-expr arguments (`osc`, `add`, `pos_of`, `uv_of`, `pulse`, `noise`, `clamp`, `remap`) — as interactive scrub/stepper/double-click chips (`컴팩트 칩` default + `구조화 행` toggle) with modified indicators and a collapsible **JSON Source** drawer.
4. **Non-destructive 3D gizmo `opts.offset` patching (`(1879)`)**:
   - Connect `TransformControls` gizmos (`ik`, `pole`, `prop`, `look`) to active `clip/v2` cues so drags preview at 60fps in memory (0 disk I/O) and patch `opts.offset` incrementally on `pos_of`/`uv_of` cues without flattening anchors to `rel`.
5. **Live file-first synchronization, Undo/Redo & pre-chat flush (`(1871)=b`)**:
   - Debounced release save (300ms) + pre-chat-send flush via `PUT /api/companion/packs/{id}/clips-v2/{key}` with `If-Match` handling.
   - Subscribe to `GET /api/companion/studio/events?pack_id=<id>`: hot-reload preview preserving `playhead_s` and orbit camera, push Undo/Redo stack entries (`Ctrl+Z` / `Ctrl+Shift+Z` undoing both user and agent edits), broadcast `companion-packs-changed` on `BroadcastChannel("ws-companion-packs")`, and display a non-destructive red validation error banner on `clip-v2-error` while keeping the last valid pose intact.
   - Push debounced Studio context snapshots to `POST /api/companion/studio/context` (including `recent_user_tweaks`).
- **Verification**:
  - Frontend TypeScript build + Node unit tests for `clip/v2` AST numeric-chip extraction/patching (S-expr preservation, `opts.offset` non-destructive gizmo patch), Undo/Redo across agent SSE reloads, and ambient payload serialization.
  - Playwright headless Chromium E2E against a real running daemon and real VRM 0.x & VRM 1.0 avatars covering: official pack fork-to-local, `std:` unpack, `phone_check` numeric chip scrubbing + Undo/Redo, simulated external file write -> zero-polling SSE hot-reload preserving `playhead_s` + `clip-v2-error` banner, embedded chat iframe load without CSP violations, and side-by-side capture comparison against `ai-docs/assets/mockups/261201/rig-studio-v2-coauthor/index.html` at both `1440px` and `1280px`.
