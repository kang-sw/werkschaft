---
summary: VRM companion manifests, Clip V2 sentinel defaults, and Rig Studio authoring and previews.
---

# Werkschaft Lead Companion: VRM Rigging

The live companion uses `ws-companion-vrm/v1` packs. Legacy
`ws-companion/v1` packs remain on disk, are skipped by scans, and are rejected
by zip imports. The retired 2D pipeline is preserved in
[historical art and rigging](../ref/companion-2d-art-history.md) and
[historical pack and runtime behavior](../ref/companion-2d-runtime-history.md).

## 3D VRM Control-Rig Studio, Action Catalog & Target Attach (`ws-companion-clip/v1`)

Local 3D VRM packs (`ws-companion-vrm/v1`, hand-made or `Kind: "local"` imported packs) support authored keyframe clips (`.clip.json`), imported `.vrma` binary animations, per-pack prop calibration, and a dynamic Tier-1 action catalog, authored through the standalone Control-Rig Studio at `/companion/studio?pack=<id>`.

### Additive `pack.json` Sections (T0)

- `actions`: ordered array (≤ 64 entries) of `{ key, kind: "clip"|"vrma", file, description?, expression?, prop?, expose_to_agent?, loop?, duration_s? }`. Keys match `^[a-z][a-z0-9_]{0,31}$` and cannot collide with the original seven reserved sentinel names (`idle`, `laptop_work`, `phone_hold`, `phone_typing`, `phone_putdown`, `knock_startle`, `wakeup_jolt`) or Windows reserved names. For the eight newer sentinel names, routing follows the declaration: an explicitly declared action remains an action; a sentinel declaration routes as a sentinel. Files live under `clips/<key>.clip.json` (≤ 256 KiB) or `clips/<key>.vrma` (≤ 4 MiB).
- `sentinels`: optional map overriding any of the 15 built-in runtime states: `idle`, `laptop_work`, `phone_hold`, `phone_typing`, `phone_putdown`, `knock_startle`, `wakeup_jolt`, `sleepy`, `reaction`, `dizzy`, `dizzy_shake`, `dizzy_recover`, `annoyed_tap`, `phone_browse`, `phone_facedown_merong`. Sentinels are driven automatically by runtime beats and never appear in the agent `<<<ACTIONS>>>` catalog.
- `calibration`: optional `{ props: { <propId>: { offset?: [x,y,z], rotation_deg?: [x,y,z], scale?: 0.25..4 } } }` applied through `C.vrmCoLeadProps` for built-in props (`smartphone`, `laptop`). Unknown subkeys are preserved.
- `props`: reserved Stage 2/3 prop registry (`≤ 16` items, `rigid` | `chain`, `sockets`, `kit_offsets`, 5-state `lifecycle`). Validated leniently and preserved byte-for-byte on Studio writes.

### `.clip.json` (`ws-companion-clip/v1`) & Target Attach Space Constraints

- Each clip carries `schema: "ws-companion-clip/v1"`, `key`, `duration_s` (`0.1..30`), `loop`, `easing`, optional `prop`, and `keyframes` (`1..32` strictly ascending `t`; Studio UI edits up to 8).
- `hands.<side>.ik` stores the wrist target in **chest-local space normalized by that side's arm chain length**, with `pole` giving the elbow bend-plane direction. Multiplying by the active VRM's arm chain length retargets clips across models with different proportions.
- `target_attach` supports independent `gaze`, `head`, `hand_l`, and `hand_r` space constraints: `{ space, offset?: [x,y,z], weight?: 0..1 }` where `space` is `free`, `camera`, `prop:<id>#<anchor>` (`prop:smartphone#grip`, `prop:smartphone#screen`, `prop:laptop#keyboard`, `prop:laptop#screen`), or `bone:<humanoidBone>`. Non-`free` targets override the effector or look point with the resolved world anchor plus local offset, guaranteeing cross-kit contact convergence.
- `socket_handoff: { prop, to_socket }` is preserved on keyframes for Stage 2 runtime support.

### Instruction Clips (`ws-companion-clip/v2`, v2.1)

Rig Studio uses four panes: the left AI Asset Deck, the center 3D Viewport with
IK/Look/Pole/Prop gizmos and Live Dashboard PiP, the center bottom Context
Drawer, and the right embedded Studio Agent chat. The drawer has Mode A for
clip/v2 timeline and cue tuning, Mode B for legacy read-only playback and
conversion, Mode C for prop/badge calibration, and Mode D for the State Machine
and Event Simulator. The deck follows the selection and flashes on chat navigation.

The pack menu supports `.vrm` drop/import, forking stock packs into local copies,
and activating the viewed pack on the live dashboard. Export opens a checklist
using `GET /api/companion/packs/{id}/export-check`; the user can then request
`export.zip`. Both export operations build in memory. Archive validation accepts
bounded depth-1 `clips-v2/` and `clips/` entries. The main dashboard companion
quick menu and Settings link to `/companion/studio?pack=<id>&tab=sm` to open Mode D.

Studio Agent links use `<ws:act name="studio.*">label</ws:act>` with parameters
as attributes: `studio.clip.focus` takes `clip`, optional seconds `t` or 30fps
`frame`, and optional cue index/mark `cue`; `studio.bone.select` takes `gizmo`
(`ik|look|pole|prop`) and/or `bone`/`target`; `studio.tab.open` takes `tab`
(`timeline|calibration|sm`, with `simulator` normalized to `sm`), optional `prop`
or `event`; `studio.sm.focus` takes optional `event`/`state`; and
`studio.export.open` opens the checklist. Canonical simulator event IDs are
`lead_thinking`, `lead_tool`, `lead_replying`, `lead_idle`, `approval`, `error`,
`turn_done`, `subagent_spawn`, `subagent_return`, `unread_mail`, `other_done`,
`scroll`, `hover`, `window_mode`, `morning`, `afternoon`, `evening`, `night`,
`voice_on`, `voice_transcribing`, `voice_off`, `typing_on`, `typing_off`, and
`clip_mark` (clip and mark pickers fed from the selected clip's compiled marks;
see [clip marks, spawns and stickers](companion-spawn-stickers.md)).
The iframe sends `wsHostAction: "invoke"` with a request ID; Studio accepts only
its own same-origin chat frame and synchronously acknowledges before preview
loading. All `studio.*` requests are handled, with invalid targets reported by
a toast; other namespaces receive `handled: false`. Links only navigate,
preview, or open modals. Saving, conversion, deletion, and download remain
explicit user operations.

- Store v2 instructions in `clips-v2/<key>.clip2.json` (≤ 256 KiB). Declare them in the optional `clips_v2` manifest member with an `actions` array and a `sentinels` object keyed by sentinel ID. Entries take `key`, `description`, `expression`, `prop`, `expose`, `loop`, and `duration_s`. The file path comes from the key. Use `expose: true` to list an action for agents.
- The clip header uses `schema: "ws-companion-clip/v2"` and matching `key`. Optional fields select the blend mode, mask, duration (`dur`), fades, and loop. `steps` holds instruction arrays. Place cues at absolute `["at", seconds]` timestamps on the integer-millisecond grid. `loop: [start, end]` repeats the half-open loop body and plays the tail on release. Cue value slots accept typed expressions for scalar, vector, and world-point values.
- A `blend` cue references a pack key or a bundled `std:<group>/<name>` clip. The bundled library provides hand presets, effects, poses, and built-in motions such as `std:motion/wave` and `std:motion/phone_check`. The reachable closure is limited to four dependency edges and 32 expanded instances. Pack dependencies resolve to v2 first and use legacy v1 when the v2 key is absent.
- Fetch pack clips from `GET /api/companion/packs/{id}/clips-v2/{key}.clip2.json?rev={rev}` using the revision returned by the pack catalog. Read bundled assets at `/api/companion/clips-v2/std/{group}/{name}.clip2.json`. Local same-origin authors can `PUT` or `DELETE /api/companion/packs/{id}/clips-v2/{key}` with `If-Match: "{rev}"`. A PUT uses `{ "clip": {...}, "entry": {...} }` and validates the clip and its closure before publishing a new pack revision.
- Rig Studio edits local v2 instructions through compact numeric chips, structured rows, stage gizmos, and a collapsible JSON source editor. Timeline groups retain their `at` and `mark` instructions; Undo/Redo restores the editable AST and recompiles against the cached closure. Pointer drags stay in memory and release schedules a save after 300 ms. Metadata and exposure changes use the same v2 PUT contract. The sole authoring workflow is clip/v2; legacy v1 and VRMA clips retain read-only playback. Convert v1 with `POST /api/companion/packs/{id}/clips-v2/{key}/convert-v1`: this T0 backup conversion leaves `clips/<key>.clip.json` untouched and reports lossy or unsupported input through `warnings[]`.
- Editing the body of an already declared clip does not recompute its `loop` or `duration_s` in the `pack.json` `clips_v2` manifest entry. A successful pack revision refresh and an accurate Studio preview do not change this. If timing or loop behavior changed, check and align `loop` and `duration_s` on that entry explicitly and preserve unrelated entry metadata. Loaded preview uses clip timing, while some readers can fall back to the manifest fields.
- Draft pose Undo/Redo takes priority over AST history; Key clears draft history after committing the pose. Alt+Click sets the orbit pivot. IK cues support in-place editing and stage picking for targets and poles. Inspector accordion sections group the authoring controls.
- Bundled `std:` clips preview read-only. Unpack one or all into the active local pack to edit them; new catalog entries default to `expose: false`. Official and other nonlocal packs preview read-only with Fork to Local, which switches to an editable copy while preserving the source pack.
- The Studio Agent chat is a real session iframe for the local pack. Before sending, Studio flushes dirty clips and calibration and submits the current selection and recent tweaks to the session's memory context. A save failure leaves the draft intact. Agent file changes arrive through SSE, retain playhead, accumulated loop time, and orbit, and become Undo/Redo steps. Invalid agent bytes show a validation error while retaining the last valid preview; undoing that error saves the valid snapshot with the fresh revision.
- The Studio Agent's context also carries the selection state, playhead and playback, selected cue and target, recent tweaks, validation errors, and the VRM's bones and expressions. Its Rig Studio connection is pinned to the bound pack and gets pack-bound MCP tools, hidden and refused on any other connection: `studio.std_list` (embedded std templates), `studio.std_read` (one template verbatim), `studio.unpack` (copy a template into `clips-v2/` and the catalog to seed a new or custom clip; refuses an existing key without `overwrite:true`), `studio.materialize` (copy an inherited base `clip_key` into `clips-v2/<key>.clip2.json` and `pack.json`, or `state_machine: true` into `state-machine.js` and `pack.json` before local editing), `studio.inspect` (pack and live Studio snapshot including `local_clips_v2`, `inherited_clips_v2`, and `state_machine_source`), `studio.capture` (four-view/contact-sheet PNG inspection, including optional skeletal trace or layered replay), `studio.view_attachment` (inspect an image in the session inbox/attachments; accepts a bare filename or an absolute path within that session root, regular PNG/JPEG/WebP/GIF up to 10 MiB), and `studio.preview` (`select` by local or inherited `clip_key` or `std_ref`, `play`, `pause`, `seek`, `reload` on the open tab). `studio.preview` returns `acked:false` when no tab is open, the tab does not answer within the bounded wait, or the tab failed to apply the command. Output is compact text by default; pass `format:"json"` for structured output (`studio.std_read` always returns the template bytes).
- **Sparse inheritance workflow:** `ws-companion-vrm/v1` packs inherit embedded default Clip V2 actions/sentinels and the embedded default `state-machine.js` without storing local copies on disk; inherited assets already play, resolve as `blend` dependencies, and preview via `studio.preview` without local files, keeping forks and exports sparse. To edit an inherited asset locally, follow `studio.inspect` → `studio.materialize` (`clip_key` or `state_machine: true`) → `fs.read` / `fs.edit` → `studio.preview` / `studio.capture`. Use `GET /api/companion/state-machine/reference.js` only when no effective script exists (`state_machine_source: "none"`).
- Awareness is shared by `studio.inspect` and the model-only `<ws-studio-context>` packet: `selected_at_s`, `selected_bone`, `selected_prop`, `selected_key_id`, `camera` (`preset`, `position`, `target`), bounded `locked_keyframes`, `draft_pose` (`dirty`, `auto_key`, `draft_at_s`, bounded deltas), and server-authoritative `last_capture`. Browser context posts cannot set capture attachment paths. Preserve locked poses and timestamps; locks remain authoring metadata outside clip-v2 JSON. Normal chat preserves the uncommitted draft. Seek, playback, clip/pack switch, and external reload clear it, so commit with Key or copy the pose before those operations.
- `studio.capture({hide_props?: boolean, overlay?: "none" | "skeletal_trace", trace_steps?: number, trace_bones?: "key" | "full", frames?: number, start_sec?: number, end_sec?: number, times_sec?: number[], view?: "quad" | "front_side" | "current" | "front" | "side" | "top", layered?: boolean, layered_events?: [{ at_sec, kind, payload? }], layered_preset?: "smoke", layered_duration_sec?: number})` is a preapproved read-only tool available only to the bound Rig Studio role and omitted from the shipped `runtime.json` inventory. `hide_props` defaults to `false`; use `true` to inspect the pose without prop occlusion. A solo request returns an offscreen 2×2 PNG (Current Perspective, Front, Side, Top); multi-frame and layered requests return a labeled Contact Sheet (see [Multi-frame Studio capture](#multi-frame-studio-capture)). Capture preserves the live camera, pose, and playhead. The wait is bounded to 15 seconds for one frame and 30 seconds for a sequence (including layered replay) and returns `connected:false` when no stage is connected. The result carries `connected`, `captured`, `capture_id`, `filename`, `attachment_path`, `attachment_url`, `width`, `height`, `clip_key`, `playhead_s`, `hide_props`, `focus_source`, and `note`, plus sequence metadata when applicable and, in layered mode, `layered: true` with `layered_events` and `layered_events_truncated` when true. Capture returns structured JSON in both output modes and, when the attachment is readable, also returns the rendered image inline as `ImageContent`; text-only clients such as `werk mcpclient` can use `attachment_path`.
- Upload captures to `POST /api/companion/studio/capture` as multipart form data with fields `pack_id`, optional `reply_id`, `capture_id`, `hide_props`, and `focus_source`, plus the PNG file field `image`; layered uploads add `layered` (`1`), optional `layered_events` (JSON array, ≤ 64 KiB) and `layered_events_truncated` (`1` when true). An explicit layered failure posts `layered: "1"` and a non-empty `layered_error` note (≤ 1 KiB) with the bound `capture_id` and no image, resolving that waiter as `captured:false` without writing an attachment or changing `last_capture`. Raw `image/png` bodies with the same metadata in query parameters are also supported. The endpoint validates same-origin access, the active Studio binding, PNG bytes, event timeline shape, and payload size; ordinary non-image metadata parts stay capped at 1 KiB while the multipart body cap is raised by 64 KiB for `layered_events`. An MCP upload must claim its active `capture_id` waiter before writing; duplicate, unknown, and timed-out IDs write nothing, and a layered timeline is re-checked against the waiter's horizon before claiming. Manual `4-View` uploads omit `capture_id`. Stored images use standard session attachment names and URLs; the active `last_capture` stays pinned during normal attachment sweeps until superseded and aged out.
- Capture, Keyframe Lock, and normal chat send are independent controls. Manual `4-View` stages an attachment ref in open Studio chat without sending; with chat unavailable it offers PNG preview/download. The Mode D `Layered Capture` button stages a layered upload when chat is available and otherwise opens the contact-sheet plus event-JSON preview described under [Rig Studio preview](companion-spawn-stickers.md#rig-studio-preview). Captures do not lock keys or dispatch an AI turn.
- The separate namespace is T0 for ordinary downgrade and re-upgrade. Key-creating routes reject v1/v2 collisions, and the loader selects v2 if an older writer created a colliding v1 key. The same-ID install guard protects packs containing authored clips. See scenario 33 in the release compatibility manual for the downgrade-only reinstall case.

State-machine scripts receive `user:voice_activity` on voice active/stage changes
and `user:typing_activity` on typing active edges. Optional `ctx.input.voice`
and `ctx.input.typing` expose bounded activity metadata; `ctx.ui.composerTyping`
reflects main-composer typing. Typing clears immediately on empty input or blur,
and after 2500 ms without input; IME composition holds active until commit,
cancel, or blur. Payloads carry only source/surface/stage enums, active booleans,
and bounded timestamps. Scripts running on older daemons must tolerate
`ctx.input === undefined`.

#### Clip V2 `ik` palm options and validation

The `ik` cue can bind a native four-point Arm/Palm constraint. Each point is a
single Point, so it may use the normal Point grammar, including prop or socket
anchors.

| Constraint point | Option |
|---|---|
| Elbow | `pole` |
| Wrist | `ik` target with `tip:"wrist"` |
| Index MCP | `palm_index` |
| Little MCP | `palm_little` |

- `palm_index` and `palm_little` must appear together. When both are present,
  the palm frame (Wrist, Index MCP, Little MCP) fully determines hand
  orientation and overrides `rot`, `rot_of`, and `aim` in readers that support
  palm options.
- Authoring writes `rot` set to the solved hand orientation, so a reader that
  ignores the palm options keeps the authored orientation and runs the cue as
  plain wrist IK.
- Hand-size retargeting keeps the authored MCP midpoint as contact and shifts
  the wrist along the palm axis for differently sized hands.
- Hard errors: only one of `palm_index`/`palm_little`; palm options with
  `tip:"index"`, with a solver other than `two_bone`, with a `["pin"]` target,
  or on the `head` effector; and a palm Point anchored to the cue's own IK
  owner (for example `palm_l`, `leftHand`, or a left finger bone on `hand_l`).
- Anchor cycles across multiple cues are rejected when the clip compiles. At
  runtime, a cycle formed across blended clips drops only the palm anchors, so
  the cue plays as plain wrist IK with its written `rot`.

**Forward-tolerant validation.** The TypeScript and Go validators agree on
this scope. Unknown data warns and is ignored; the raw `steps` AST and stored
bytes stay untouched, so supported rewrites keep it.

- Warn and ignore: unknown header fields; unknown opcodes; unknown operand
  literals of known opcodes (reserved or unknown `ik` effectors such as
  `foot_l`/`foot_r`, unknown reflex channel or state, unknown prop placement
  kind); unknown option names; unknown literals of known enum options (the
  option is dropped and its default applies); unknown mask members (dropped).
  An unknown string mask becomes an empty mask.
- An ignored step contributes no cue, duration, or loop span.
- Still hard errors: unknown humanoid bone names in `bone` steps and `pose`
  keys; wrong arity or value type for a known opcode or option; duplicate or
  inherited keys; the existing mutual-exclusion rules; and the palm rules above.
- Warnings return as an optional `warnings` list on clip PUT, unpack,
  `studio.unpack`, `studio.inspect`, and Studio events. MCP text adds a
  warnings line only when the list is nonempty.
- Cost (T1 display-degraded): 0.55.0 and 0.55.1 readers still hard-reject clips
  that use palm options. Authoring writes the palm options only when the user
  applies a four-point palm binding.

### Runtime Playback, Isolation & Live Refresh

- Runtime resolution uses the requested beat or gesture. A matching v2 entry takes precedence over the legacy entry. Legacy resolution checks sentinel overrides, actions, and binary animations. For each sentinel, selection follows pack `clips_v2.sentinels` → pack legacy v1/VRMA sentinel entry → `std:motion/<key>` → procedural motion. Every bundled sentinel default is an overlay: a pack pose/gesture VRMA animation keeps priority over it. An explicit pack sentinel entry wins. Missing, failed, or cold clip playback uses the procedural base. Laptop swap and additive breathing, sway, gaze, eye (blink and saccade, gated by the resolved reflex), FX and breakout layers remain procedural. Procedural arm/hand writes yield only on bones owned by the active sample; a clip prop opcode owns its prop transform until release.
- Looping sentinel clips (such as an `idle` override) animate on the existing VRM stage tick without calling `markVrmActivity`, preserving idle power cadence. Loop defaults are true for `idle`, `laptop_work`, `phone_typing`, `sleepy`, `reaction`, `dizzy`, and `phone_browse`; the other sentinels are one-shots. Studio seeds every override from its matching `std:motion/<key>`.
- The Studio uses a separate esbuild runtime bundle (`/s/companion-rig-studio-<hash>.mjs`, ≤ 360 KiB gz) so the main dashboard VRM bundle (`companion-vrm-runtime.mjs`) stays byte-identical and free of `OrbitControls`/`TransformControls`. Shared dashboard playback modules (`dashboard-companion-vrm-ik.js` + `dashboard-companion-vrm-clip.js`) stay within 24 KiB unminified.
- After saving, importing, or deleting a clip in `/companion/studio`, the Studio posts `{ type: "companion-packs-changed", pack, rev }` on `BroadcastChannel("ws-companion-packs")`; open dashboards refresh their pack snapshot in place with no page reload.

### VRM Pack Manifest Field Reference (`ws-companion-vrm/v1`)

Legacy 2D companion packs (`ws-companion/v1`) and the built-in 2D `default` pack are retired (owner decision `(1777)=a`, T0/T1); local scan silently skips legacy 2D directories on disk without deleting them. Active packs use `ws-companion-vrm/v1`:

| Field | Role |
|---|---|
| `schema` | Required format marker: `"ws-companion-vrm/v1"`. |
| `id` | Required pack ID matching the directory name (`^[a-z0-9][a-z0-9_-]{0,63}$`; `default` and `auto` reserved). |
| `name` | Required non-blank display name. |
| `model` | Required plain `.vrm` filename in the pack directory (GLB v2 with `VRM` 0.x or `VRMC_vrm` 1.0 extension, ≤ 32 MiB). |
| `thumbnail` | Optional plain `.png` or `.webp` preview filename (≤ 2 MiB, ≤ 4096 px per side). |
| `vroidSourceUrl` | Optional `https://` link to the original character model page. |
| `autoMatch` | Optional `{ "harnesses": [...], "models": [...] }` hint tags (≤ 32 tags each, 1–128 printable ASCII chars). |
| `persona` | Optional untrusted character voice `{ "name", "voice", "quipLanguage", "voice_by_lang" }`. |
| `expressionMap` | Optional map (≤ 16 entries) from expression ID to `{ "preset" | "custom", "weight"? }` (`weight` in `0..1`). |
| `animations` | Optional map (≤ 16 entries) from animation ID to plain `.vrma` filename (GLB v2 with `VRMC_vrm_animation`, ≤ 4 MiB). |
| `stateMachine` | Optional plain `.js` filename in the pack directory (canonically `state-machine.js`; ≤ 64 KiB, UTF-8, no NUL). When omitted or empty on a `ws-companion-vrm/v1` pack, the pack inherits the embedded default script (`state_machine_source: "inherited"`); `studio.materialize` with `state_machine: true` copies it to `state-machine.js` and adds `"stateMachine": "state-machine.js"` for local editing. The daemon only checks those limits and never executes it; the script runs only in the dashboard's browser Worker sandbox. A missing or invalid file is a non-fatal diagnostic: the last-good script stays served. Local forks author it through the Studio simulator or `PUT /api/companion/packs/{id}/state-machine`, which also adds `"props": []` when absent so an older binary treats the pack as authored and never replaces it. |
| `stickers` | Optional map (≤ 32 entries) from sticker ID (`^[a-z][a-z0-9_]{0,31}$`) to `{ "file", "size_m"?, "pivot"?, "layer"? }`: a top-level `.png`/`.webp` (≤ 2 MiB, ≤ 1024 px), `size_m` `0.01..0.5` (default `0.08`), `pivot` `[u, v]` (default `[0.5, 0.5]`), `layer` `scene` (default) or `overlay`. Bad entries drop with a pack diagnostic; files join pack assets; Studio writes and export preserve the member and files. See [clip marks, spawns and stickers](companion-spawn-stickers.md). |
| `notifications` | Optional `{ "auto_cues"?: boolean }`. `auto_cues: false` gates the pack-emitted notification cues through `ctx.notifications.autoCues` (default on; the host runs no cue pass under `update`); a non-boolean value is ignored with a diagnostic. |



### Multi-frame Studio capture

`studio.capture` accepts `frames` for uniform samples with optional `start_sec`
(default 0) and `end_sec` (default clip duration), or ordered `times_sec`.
Times must be finite and in 0..600 seconds; ranges require `frames` and an end
strictly after the start. `hide_props` applies across the sheet.

The default sequence view is `front_side` (2..6 frames); `quad` supports 2..4;
`current`, `front`, `side`, and `top` support 2..12. One labeled Contact Sheet
PNG is returned. Front/side and single-angle sheets reach at most 2048×1488;
quad sheets reach 2048×1968. Single capture defaults to the unchanged 1024×1024
quad; explicit front/side or single-angle capture is 1024×528.

Samples clamp to the loaded duration. Looping samples at or beyond the loop end
use the pre-wrap time (end minus 0.001 seconds), including partial v2 loops and
the unrounded VRMA duration. The returned `frame_times_s` and `note` describe
actual evaluated times. With no evaluable clip, the current pose is captured
once and a note explains the fallback. Capture locks camera framing once and
restores playback, playhead, draft pose, selected bone, gizmos and visibility
through the editor's normal refresh path, including after rendering errors.
Uploads report actual `mode`, `view`, `frame_count`, `frame_times_s` and `note`;
an older tab which ignores sequence arguments is identified as a single quad
capture. Single requests wait 15 seconds; sequence requests wait 30 seconds.

#### Layered Mode D replay capture

`layered: true` opts into deterministic forward-only replay of the bound
state machine and mixer over `times_sec`, returning the same Contact Sheet
pipeline plus a timestamped event timeline. Omitting `layered` or passing
`false` preserves solo capture behavior unchanged. Layered input rules (MCP
and the SSE command guard enforce the same limits):

- `layered: true` requires `times_sec` with 2..view-limit entries (`quad` 4,
  `front_side` 6, single views 12), each finite in `[0, 30]` and
  non-decreasing; `layered_events`, `layered_preset`, and
  `layered_duration_sec` require `layered: true`. Forward-only
  SM/mixer/spawn `seq` state cannot rewind; duplicate or zero timestamps render
  without advancing time.
- Layered capture excludes `frames`, `start_sec`, `end_sec`, `overlay:
  "skeletal_trace"`, `trace_steps`, and `trace_bones`. Supported views are the
  same `quad`, `front_side` (default for sequences), `current`, `front`,
  `side`, and `top`, with the same sheet dimensions and `hide_props` behavior.
- `layered_events` (at most 64 entries) and `layered_preset: "smoke"` are
  mutually exclusive; the other layered fields require `layered: true`. Each
  input event is `{ at_sec, kind, payload? }` with finite `at_sec` in
  `[0, effectiveDurationSec]`, a trimmed non-empty `kind` of at most 64
  characters, and an optional JSON-object `payload` preserved verbatim; the
  serialized list is at most 64 KiB. Supplying neither events nor preset runs
  the reset state machine as pure elapsed progression from `t = 0`. A custom
  event is delivered at the first 50 ms grid tick at or after `at_sec`
  (`at_sec: 0` on the initial zero-delta tick), and inputs still pending at a
  non-grid horizon flush in one partial final tick ending at the horizon.
- `layered_duration_sec`, when provided, must be finite and satisfy
  `max(times_sec) <= layered_duration_sec <= 30`; it widens the horizon events
  may fall on. Effective duration defaults to `max(times_sec)`. The simulation
  horizon is capped at 30 seconds, bounding work to at most 600 fixed 50 ms
  state-machine ticks.

A minimal custom-event request and the built-in smoke preset:

```json
{
  "layered": true,
  "view": "front_side",
  "times_sec": [0, 0.5, 1],
  "layered_events": [
    { "at_sec": 0, "kind": "lead:state_change", "payload": { "phase": "thinking", "inactive": false } },
    { "at_sec": 0.5, "kind": "mail:received" }
  ]
}
```

```json
{ "layered": true, "view": "front_side", "layered_preset": "smoke", "times_sec": [0, 1.15, 2.3, 3.45] }
```

**Clock, smoke, and engine contracts.** Layered replay runs under a replay-only
UTC epoch `2026-01-15T10:00:00Z` (`Date.UTC(2026, 0, 15, 10, 0, 0)`): replay
`ctx.ui.clockMs`/`utcClock` and event `atMs` use it. `layered_preset: "smoke"`
schedules the fixed `SMOKE_SEQUENCE` at cumulative simulation times (event steps
occupy one 50 ms tick, tick steps their `tickMs`) and rebases timestamp-bearing
smoke payloads and context patches to the UTC epoch without mutating the shared
sequence; ordinary smoke runs keep local-time `SMOKE_CLOCK_MS`. Both engine
contracts replay: `update` engines via `stepUpdate`, and legacy or built-in
engines via `onEvent`/`tick` with the legacy-to-`MixerState` adapter. Legacy
intent beats and holds use simulation time instead of wall-clock delays, intent
end stops the mixer, and replay-fired `clip:mark` events feed back into later
state-machine ticks without requiring `panelActive`.

**Isolation and readiness.** Replay builds a fresh isolated state machine from
the bound pack's loaded source (or a fresh built-in engine, matching Studio's
engine selection) with a reset context and no memory sink: replay memory writes
are dropped and never touch live RAM memory or mirror to the daemon. The live
20 Hz update ticker and mixer scheduled frame are held without resetting the
live engine or driver; the live script closure, mixer timing/state, `sim` ctx,
`clockOverride`, pending laptop-swap state, mark signals, playhead, playback,
selected bone, and spawn state are preserved and restored in `finally` on every
success, error, abort, or deadline outcome. During replay the stage render guard
and spawn suspension prevent the live rAF loop from rendering into the capture
target or double-ageing sprites; spawns are cleared before replay and on
restore, and `frameSpawns(dt)` runs after each mixer step in live order (then at
zero delta before each tile). Every base/overlay clip is awaited ready before
the mixer state applies, and sticker textures get a bounded readiness await
(remaining deadline, at most 2 seconds); still-loading texture names are
recorded in `note`. A loading or unavailable state machine, unavailable
isolated engine, engine fallback, or pack/revision change during replay fails
the capture cleanly with restoration.

**Event timeline and bounds.** The result adds `layered: true`,
`layered_events`, and `layered_events_truncated: true` only when a cap was hit
(omitted or false otherwise). Timeline entries are clamped non-decreasing and
within `[0, horizon]`; `t_sec` keeps fractional simulation seconds rather than
rounding to milliseconds:

```ts
type CompanionStudioLayeredEvent =
  | { t_sec: number; type: "layer"; lane: string; clip: string; action: "enter" | "exit" | "change"; seq?: number }
  | { t_sec: number; type: "fade"; lane: string; clip: string; phase: "in" | "out" | "crossfade"; weight: number }
  | { t_sec: number; type: "mark"; clip: string; mark: string; lane?: string; payload?: Record<string, unknown> }
  | { t_sec: number; type: "spawn"; id: string; action: "spawn" | "despawn"; kind?: string; asset_id?: string; anchor?: string; seq: number; ttl_ms?: number };
```

- `layer`/`fade` events come from per-step mixer-state diffs (`enter`, `exit`,
  `change`; fade `in`, `out`, `crossfade` with weight `0..1`), `mark` from the
  replay mark tap, and `spawn` from mixer emissions reconciled with actual
  renderer sprite lifecycle observations (natural TTL expiry, owner changes,
  explicit despawn, and budget eviction) and deduplicated per instance. `seq`
  and `ttl_ms` are non-negative integers; a midpoint anchor string uses
  `midpoint:<a>:<b>`.
- The timeline is capped at 256 entries and 64 KiB of serialized UTF-8 JSON
  (array delimiters and commas included), whichever is reached first; later
  events are dropped and `layered_events_truncated` is set. Accepted uploads
  also require the per-variant fields only, string fields at most 256
  characters, and the timeline to fit the waiter's horizon.

Illustrative timeline fragment:

```json
[
  { "t_sec": 0, "type": "layer", "lane": "base", "clip": "idle", "action": "enter" },
  { "t_sec": 0.05, "type": "mark", "clip": "idle", "mark": "done", "lane": "base" },
  { "t_sec": 0.1, "type": "spawn", "id": "spark", "action": "spawn", "kind": "particle", "asset_id": "sparkle", "anchor": "head", "seq": 3, "ttl_ms": 800 },
  { "t_sec": 0.9, "type": "spawn", "id": "spark", "action": "despawn", "kind": "particle", "asset_id": "sparkle", "anchor": "head", "seq": 3, "ttl_ms": 800 },
  { "t_sec": 1, "type": "fade", "lane": "base", "clip": "idle", "phase": "out", "weight": 0 },
  { "t_sec": 1, "type": "layer", "lane": "base", "clip": "idle", "action": "exit" }
]
```

**Deadlines, degradation, and failures.** The existing 30-second multi-frame
wall-clock deadline stays authoritative: the 30-second simulation horizon bounds
work (at most 600 ticks) but does not guarantee completion. Layered SSE commands
carry `deadline_unix_ms` (capped at 30 seconds from issue), and the local Mode D
button uses the same budget; deadline checks cover queue entry, preparation,
worker updates and engine creation, readiness awaits, sampling, PNG encode, and
upload. Expiry or cancellation aborts replay, fences late worker/asset
callbacks, restores live state in `finally`, and releases the capture serial
queue. A bound layered failure is posted as `layered=1` plus `layered_error`
with no image, so the daemon immediately resolves the waiter as
`connected: true, captured: false, layered: true` with the bounded note and no
attachment or `last_capture` change; an already-expired capture skips that post
and the daemon rejects late uploads. With no connected tab the result is
`connected: false` with an explanatory note; a disconnected stage or the 30-second
wait timeout returns `connected: true, captured: false` with a note (`the Rig
Studio stage did not capture within 30 seconds` on timeout).

Compatibility is directional: solo calls and old callers stay T0. A new caller
sending `layered` to an old binary hits the closed MCP argument precheck. A new
daemon driving an older Rig Studio tab receives an ordinary PNG upload without
layered metadata and reports `captured: true` with note `layered replay not
rendered (older Rig Studio tab)` and no timeline (T1 display degradation). A
manual Mode D button against an old daemon falls back to its local preview when
the layered upload is rejected.

## Historical 2D schema field reference

### `pack.json` Field Reference (Names Used by the Schema)

Fields the validator reads strictly (a wrong type fails the pack) are marked *strict*; everything else passes through.

| Field | Meaning |
|---|---|
| `schema`, `id`, `name`, `canvas` | *Strict.* Format marker `ws-companion/v1`; the pack ID (equals the directory name); display name; logical canvas `[width, height]`, each 64 to 2048. |
| `poses` | *Strict.* Open map; `stand` with at least one layer is required. |
| `gestures` | *Strict.* Open map of gesture groups. |
| `layers` | *Strict.* List of drawn layers inside a pose, gesture, prop, or fx entry (see the layer keys in the [historical timing grammar](../ref/companion-2d-runtime-history.md)). |
| `replaces` | Gesture group: layer IDs of the pose the gesture swaps out. |
| `headAnchor` | Pose group: `[x, y]` head position (see the [historical art gates](../ref/companion-2d-runtime-history.md#mandatory-official-art--motion-craft-gates)). |
| `autoMatch` | *Strict.* Optional hint object: `harnesses` and `models`, each at most 32 printable-ASCII tags of 1 to 128 characters. |
| `harnesses`, `models` | The two `autoMatch` tag lists. |
| `head` | *Strict.* Shared head: `egg` (the egg-head channels), `eyes` (`sclera`, `irisFill`, `irisLine`, `frameLower`, `lidCoverL`, `lidCoverR`, `lidLashL`, `lidLashR`, `browL`, `browR`), and `mouths` (a map of mouth name to raster). |
| `egg`, `eyes`, `mouths` | The three `head` parts above. |
| `sclera`, `irisFill`, `irisLine`, `frameLower`, `lidCoverL`, `lidCoverR`, `lidLashL`, `lidLashR`, `browL`, `browR` | Raster file names of the live-eye layers (Track 1 expressions). |
| `hairs` | *Strict.* Hair styles by ID, each with `back`, `front`, and `acc` channel objects. |
| `back`, `front`, `acc` | The hair layers at `z10`, `z50`, and `z55`. |
| `hairFill` | Fill channel of a hair layer, next to the layer channels `file`, `line`, `jacketFill`, `accentFill`, `skinFill`, `detail`. |
| `scenarios` | *Strict.* Scenario overrides by ID. Keys: `on`, `when`, `steps` (each with `ms` and a beat), `priority`, `cooldownMs`, `durationMs`, `disabled`. |
| `ms`, `priority`, `cooldownMs`, `durationMs` | Scenario step time in milliseconds; scenario priority; cooldown and total duration in milliseconds (nonnegative). |
| `expression`, `gesture`, `gaze`, `stage`, `quip` | Beat fields of a scenario or step (`pose` is the sixth): the expression, gesture, gaze target, stage effect, and quip text to play. |
| `fills` | *Strict.* Tint channel to raster on any layer, frame, egg, or hair part ([historical outfit recipe](../ref/companion-2d-art-history.md#3a-paper-doll-head-set-outfit-baked-columns--authoring-recipe)). A `fills`-only layer or frame is valid only in `outfits` columns and `attachments`. |
| `outfits` | *Strict.* Outfits by ID: `poses` and `gestures` maps of columns (`layers`, `headAnchor`, `handAnchor`, `feetPivot`, `replaces`) plus a `palette`. Only `layers` is checked; the rest pass through ([historical outfit recipe](../ref/companion-2d-art-history.md#3a-paper-doll-head-set-outfit-baked-columns--authoring-recipe)). |
| `attachments` | *Strict.* Attachments by ID: `slot`, `bind`, `z`, `layers`, and `columns` (per-column `layers` for a body item). Only the layer lists are checked; `slot` and `bind` are lint and runtime fields. |
| `eyesets` | *Strict.* Eye sets by ID, each with the `head.eyes` keys. |
| `palette`, `defaultOutfit`, `registration` | Pack palette (`<channel>` to `#rrggbb`), default outfit ID, and the lint registration (`headAnchor`, `feetPivot`, `tolerance`). Pass through. |

For the fields a pack may add on top (`persona`, `props`, `fx`, `motions`, `presets`, `easings`, `stageEffects`, `propMotions`, `physics`, `passive`, `mode`, `fps`, `frames`, `motion`, `z`, `pivot`, `pose`, `fallback`, `headScale`, `handAnchor`, `decal`, `disabled`, `when`, `steps`), see the [historical art contract](../ref/companion-2d-art-history.md) and [timing grammar](../ref/companion-2d-runtime-history.md).

For inter-frame jitter, IK snaps and motion-arc kinks, request
`overlay:"skeletal_trace"` (default `"none"`). `trace_steps` is an integer
4..24 (default 12); `trace_bones` is `"key"` (default) or `"full"`.
Both trace options require the skeletal_trace overlay; unknown values and
invalid types or ranges are rejected.

In trace mode, `frames:N` uses N+1 boundaries over the resolved range.
Each tile traces its interval into a sharp skeleton at the interval end over
a ~22% ghost avatar. With `times_sec`, tile 0 looks back by t1-t0 and later
tiles start at the preceding timestamp. Requested order is preserved;
unordered or duplicate predecessors use a lookback of min(0.25, duration*0.15).
Single capture traces [max(0, playhead-0.25), playhead], or
[0, min(0.25, duration)] at playhead 0, with the end pose at the interval end.
Endpoints are clamped and loop-pre-wrapped; sub-steps never cross the loop
seam. `frame_times_s` reports tile end times. Sampling uses deterministic
`vrm.update(0)` seeks and excludes spring-bone physics.

The trace uses neutral tapered armature bones, side-colored circular sockets,
and separate green/rose/amber motion paths with growing frame beads. The
compact bottom legend identifies bones, sockets, paths, start, end and reversal
markers. Colors adapt to the resolved capture backdrop. Magenta rings mark
direction reversals after a tile-scaled minimum swing (about 7 px at 512 px),
suppressing micro-jitter. Key mode keeps body bones and 13 key paths; full mode
adds miniature finger bones, sockets and subdued finger paths.

The Capture popover offers Off, Trace Body and Trace Body+Fingers. It
remembers the local browser choice and defaults to Off.

Upload `mode` remains strictly `single|sequence`. The additive form/query
`overlay` accepts absent, empty or `none`, or `skeletal_trace`; other values
return 400 `invalid overlay`. Result and server-owned `last_capture` carry
`overlay:"skeletal_trace"` only when the upload reports a rendered trace.
Without an evaluable clip the ordinary capture carries
`skeletal_trace skipped: no evaluable clip selected`. An older tab answering
a trace request without overlay gets `skeletal_trace overlay not rendered`;
the explicit skip note suppresses that extra warning.

Compatibility is directional: legacy calls without trace arguments remain
unchanged (T0). Older daemons reject the new arguments in MCP argument
precheck; external callers must discover support through `tools/list` or
retry without overlay arguments after an unknown-argument refusal. The
embedded Studio Agent prompt and schema ship in the same binary. Older tabs
ignore the additive SSE fields and return an ordinary PNG with the daemon's
fallback note (T1 display degradation).

## Brain activity in state machines

`ctx.brain` optionally exposes only `phase`, `runningSubagents`, and
`runningExecJobs`; `ctx.lead` continues to describe the workspace lead. Phase
priority is the Brain’s own active turn (`working`), then running children
(`waiting_subagent`), then background exec (`bg_job`), then `idle`. A close,
dispose, Brain session handoff, or absent Brain clears activity. Viewed
workspace navigation preserves the separate Brain snapshot.

`brain:phase` uses the usual `{kind, atMs, payload}` event envelope; payload
contains `prev`, `next`, and both counts. Only a phase change emits an edge.
`brain:phase` (together with `ctx.brain`) is the phase authority, while
`brain:state` stays emitted as an informational event and does not drive phase in
the default pack. Pack authors can prioritize phone_hold followed by
phone_browse/phone_typing while working, and phone_putdown followed by laptop
clips otherwise. Rig Studio simulator presets `brain_working`,
`brain_waiting_subagent`, `brain_bg_job`, and `brain_idle` exercise these
transitions. These additive metadata fields are T0: older readers ignore them
and existing packs continue loading.


## Declarative conductor and shared layered mixer

A pack may export update(dtMs, events, ctx) instead of legacy onEvent/tick.
The host prefers update when both exist. The live host runs only update: a
legacy-only script renders through the default conductor below (T1 display
change). Keep the legacy exports to support older hosts: update-only scripts
fall back to built-ins on older binaries (T1 display degradation). Existing
clips keep their behavior (T0). The browser sandbox still exposes metadata
only.

At 20 Hz the host batches up to 32 events and accepts a replacement MixerState:
{ base?, overlays?, gaze?, expression?, spawns?, breakout?, reflex?,
nextTickMs? }. A plain in-budget null or undefined return holds the previous
state without a Worker result reply. A clean hold that called
`ctx.swapLaptop()` or `ctx.setMemory(...)` still emits an `update-result` so
the host can commit it. Liveness replies occur at 1 Hz. Hidden/collapsed stages
pause updates and one wake update carries elapsed dtMs and pending events.
nextTickMs slows the tick to 50..1000ms; an event brings it forward to the next
50ms boundary. { fallback:true } restores built-ins until the next desired
state; built-ins means the default conductor below.

breakout is { mode: bleed|roam|docked, target?, reason?, durationMs?, seq }
(durationMs clamps to 250..10000). It dedupes by seq like spawns and fires once
per new seq; docked aborts an active breakout. The host keeps its viewport
guards: the companion and rail visible, the document visible, and no modal dim.
A seq a guard blocks is consumed, not replayed. The rail-alert desk lock keys
off target "rail-alert". Only a directed beat with a resolvable clip may carry
a breakout; it enters the same actuator, and a clip-less directed beat's
breakout is ignored under update. An older host warns and drops the field, so
the pack gets no lean (T1 display degradation).

reflex is { blink?, saccade?: auto|on|off }; omitted means auto. Per reflex and
frame, a clip's on/off wins over MixerState, auto or no cue defers to
MixerState.reflex, and the default is on. The clip value comes from the mixer's
resolved reflex across the base and every overlay, additive overlays included.
off stops the blink pulse or freezes micro-saccades; gaze targets still apply,
and the expression's own lid weight stays part of the face. Older hosts drop
the field with a warning (T0).

The face under update is the resolvable directed beat's expression, then
MixerState.expression, then idle. The host picks no face from posture; a
clip-less directed beat's expression is ignored.

The default conductor is the embedded default pack's update script, served by
`GET /api/companion/default-pack/state-machine`. It runs for a legacy
onEvent/tick pack, a declared `stateMachine` that is missing or never loaded,
a script load or fetch failure, and the built-in engine preference. If the
default conductor itself fails to load or requests fallback, the static
sentinel selection shows with no behavior and no cues, reported once. When a
running pack requests { fallback:true }, a lazily created second sandbox runs
the default conductor on the same event stream and drives the rig while the
pack keeps receiving events; the pack's next non-fallback state disposes it.
At most one exists, and a pack switch or stop disposes it. Every authority
switch resets the spawns and breakout seq dedupe, so a returning pack with
lower seq values is not suppressed.

A script owns the `base` when `update` is active, `MixerState.base` is not
omitted (`base !== undefined`, including `base: null`), and no directed beat
with a resolvable clip is playing. The host runs no co-lead choreography for
any pack: there are no activity weights, phone modes or browse, idle roam,
merong, knock recoil, session-switch dizzy, phone-arm IK, ghost-palm sync, or
avatar keyboard reach, and no host 45 s doze timer or passive doze beat. What
remains:

- Props, the laptop accent and seed, and the pending laptop swap.
- The rail-alert desk lock, active while a breakout targets "rail-alert".
- Knock feedback: classification into `knock_startle`, `wakeup_jolt`, or
  `annoyed_tap` (the third poke inside 4 s; `wakeup_jolt` when the current
  MixerState declares the sleep face, `idle_doze`), the FX ring, the label, and
  `POST /api/companion/knock`. The script receives the classified knock as the
  `ui:pointer` payload field `knock: { kind, count, dirX?, dirY? }` (pre-update
  hosts omit `knock`; pre-directional hosts omit `dirX`/`dirY`; see below).
- The 45 s `ui:idle` cadence.

Omitting `base` selects the static `idle` sentinel (the sentinel selection
above, down to procedural neutral targets) with no co-lead weights; overlays
and spawns still apply. base:null leaves procedural neutral targets.

The dynamic viewport scissor and the roam/bleed breakout renderer remain the
host actuator foundation. MixerState.breakout and the directed beats of
resolvable clips drive it, and it is available to every pack.

Frame-rate tiers: breakout (60 fps) over active (30 fps: a playing one-shot
clip, a non-resting loop, typing from shared inputState, a pending laptop
swap, knock FX, or speech) over idle (6 fps after 90 s without activity).
Resting loops (idle, idle_relaxed, sleepy, sleepy_deep) permit idle cadence;
other loops stay active while unfinished, unheld, not fading out, and weighted
above zero. Speech ending also resets the activity clock.

createLayeredClipMixer is shared by the live VRM and Studio simulator. A base
and four ordered overlays retain each clip's mask and blend mode. Identity is
(id, clip, section/range, seq); repeated states preserve clocks, and changed
seq replays a one-shot. Weight and speed ramp over crossfadeMs (200ms by
default); clip/section changes crossfade, and removed overlays fade out. When a
base layer switches to an uncached clip, the mixer keeps the current base active
until the new clip resolves, then crossfades. A layer may select a named section
(its first mark through the next mark or clip end) or a numeric
startSec/endSec range. loop:true wraps within that range; speed:0 freezes.
Omitted base delegates to the static sentinel selection, while base:null leaves
procedural neutral targets. Only directed Puppeteer beats carrying a resolvable
clip replace the script's base (and yield script base ownership while playing);
directed beats without a resolvable clip keep the script's base and overlays
active while contributing their gaze, quip, and fx. VRMA remains
exclusive and freezes desired layer clocks until it ends. spawns dedupe by
(id,seq) and render through the host spawn renderer
([contract](companion-spawn-stickers.md)).

Live metadata includes alerts, messenger state, route/focus/visibility, input,
scenery, lifecycle, Brain state and session switches. New event kinds reach
update scripts only. `mail:received` (empty payload, one per lead mail.recv)
arrives next to `messenger:unread`, which keeps the companion Brain messenger
count. ctx.notifications is { autoCues, disabled }: autoCues is false when the
manifest sets `notifications.auto_cues: false`, and disabled lists the
notification cue IDs whose scenario is `disabled: true`. The host runs no cue
pass under update; the script owns its cues
([cues](companion-spawn-stickers.md)). Every playing layer queues
clip:mark {clip,mark,timeSec}; scrub stays silent, with four marks per frame
and sixteen per second maximum.
In the Studio simulator, legacy `onEvent` scripts also get one `clip:mark`
call per forwarded mark; the built-in engine ignores it. Scripts answer with
the declarative `spawn` intent field or `MixerState.spawns[]`, and the host
renders host-resolved stickers
and comic-bubble presets (details, caps, anchors, `pop()`, and the Studio
`clip_mark` preview: [clip marks, spawns and stickers](companion-spawn-stickers.md)).
On session:switch the visible laptop stays unchanged while
ctx.pendingLaptopSwap is true. A pack calls the Worker-local ctx.swapLaptop()
at its chosen mark; a clean return commits accent and variant together.
The hidden-laptop check and 1500ms first-switch deadline provide a fallback.
Epoch checks discard stale replies. Studio records pending state and helper
calls without a laptop mesh. Its simulator renders the same mixer without
changing the inspected selection, playhead or play state.

### Ephemeral state-machine memory

Update scripts may persist a small snapshot across a full page refresh through
optional `ctx.memory` and `ctx.setMemory`. It lives in host-page RAM and an
asynchronous daemon RAM mirror, writes no disk or browser storage, starts
empty after a daemon restart, and adds no script capability or sandbox change.

- **Optional API.** The literal shapes are

  ```ts
  ctx.memory?: { schema: 1, value: Record<string, unknown>, savedAtMs: number }
  ctx.setMemory?(payload: { schema: 1, value: Record<string, unknown>, ttlMs?: number } | null): void
  ```

  `ctx.memory` is omitted when unset or expired. `savedAtMs` is the host-stamped
  epoch-ms write time. Guard both members for older hosts.

  ```js
  const count = (ctx.memory?.value?.count ?? 0) + 1;
  ctx.setMemory?.({ schema: 1, value: { count }, ttlMs: 60000 });
  ```

  Clear the slot with `ctx.setMemory?.(null)`. The last valid call in a tick
  wins.

- **Limits and validation.** `value` must be a plain JSON object, with no
  array root, no functions, symbols, `undefined`, `NaN`, or `Infinity`, depth
  at most 4, and no `__proto__`, `constructor`, or `prototype` keys. The write
  envelope `{ schema, value, ttlMs? }` and host-stamped snapshot
  `{ schema, value, savedAtMs }` each fit at most 1024 UTF-8 JSON bytes.
  `ttlMs` is optional, finite, and in `(0, 1800000]` when present, defaults to
  1800000 ms, and rejects invalid provided values without clamping. An invalid
  call warn-drops without a strike and the rest of the update survives.
- **Commits and deadlines.** A write commits only on a clean, in-budget
  `update()` return, including a hold. The host stamps `savedAtMs` once and
  keeps the original absolute deadline in RAM. An unexpired identical heartbeat
  keeps the existing snapshot and deadline. In-flight or coalesced mirror
  writes may be lost on a full page refresh.
- **Bootstrap.** On startup, the daemon snapshot fetch runs in parallel with
  the script fetch and is bounded to 500 ms. A failed fetch or malformed or
  expired data resolves as empty and never stalls boot. Restore keeps the original
  deadline and completes before `host.load()`, outside the Worker init window,
  so the first `update()` reads `ctx.memory` synchronously.
- **Isolation and privacy.** The slot key is the local principal plus pack ID
  only, with no LAN sharing. Never put session IDs, conversation content, or
  persistent browser identifiers in payloads, keys, logs, or telemetry. Only
  the primary live conductor reads or writes the slot. Default and fallback
  conductors get empty reads and dropped writes. Rig Studio stays sim-local and
  never touches the live slot (`setMemory` there is harmless and never strikes).
- **Compatibility (T0/T1).** Older packs that never touch these members run
  unchanged on a newer host (T0). A newer pack guards with `ctx.memory` and
  `ctx.setMemory?.(...)` and silently degrades to cold start on a host without
  them (T0/T1). A newer browser on an older daemon treats the missing route as
  empty memory and runs host RAM only (T0). An older browser on a newer daemon
  never calls the route and leaves daemon RAM empty (T0).

### Knock coordinates, directional `MixerState.gaze`, and live 3D gaze parity

- **`ui:pointer` `payload.knock` (`dirX`, `dirY`):** `Knock` is
  `{ kind: "knock_startle" | "wakeup_jolt" | "annoyed_tap", count: number, dirX?: number, dirY?: number }`.
  On pointer knocks, the host normalizes pointer client coordinates `(fxX, fxY)`
  against `rect = S.hit.getBoundingClientRect()`:

  ```js
  dirX = clamp(2 * (fxX - rect.left) / rect.width - 1, -1, 1)
  dirY = clamp(2 * (fxY - rect.top) / rect.height - 1, -1, 1)
  ```

  Axes follow normalized screen space: left/top = `-1`, center = `0`,
  right/bottom = `+1` (`+dirX` right, `+dirY` down). `dirX` and `dirY` are
  omitted (`undefined`) on keyboard activation, missing or non-finite pointer
  coordinates, or nonpositive `rect.width` / `rect.height`. DTO sanitation
  (`frontend/src/lib/companion-state-machine/dto.ts`) preserves `{ kind, count }`,
  clamps finite `dirX`/`dirY` to `[-1, 1]`, and drops only malformed optional
  coordinates without dropping `knock`, `count`, or the pointer event (T0).
- **`MixerState.gaze` (`GazeTarget`):** accepts either a string (`"cursor"`,
  `"camera"`, `"prop:<id>"`, landmark IDs, `"scan"`, `"up"`, `"down"`, etc.) or
  a `DirectionalGazeTarget` object
  `{ target: "dir", x: number, y: number, weight?: number }` (`+x` right, `+y`
  down). `mixer-state.ts` requires `target === "dir"` and finite `x` / `y`
  clamped to `[-1, 1]`; optional `weight` must be finite and clamps to `[0, 1]`,
  defaulting to `1.0` when omitted. Parsing is forward-tolerant for `gaze` only:
  any malformed or unknown `gaze` value (wrong `target`, missing or non-finite
  `x`/`y`, non-finite `weight`, or any non-string, non-object value) drops only
  `gaze` with a warning (`warn(...)`) and never throws a `Violation` (no strike;
  the rest of `MixerState` survives). Rig Studio clip preview reads the Clip V2
  layered-mixer gaze (`loaded.gaze()`), not `MixerState.gaze`.
- **Post-clip head/eye composition and phone attenuation:** ordinary string
  `gaze` retains existing passive behavior. An active directional object sets
  target strength `g = clamp(weight ?? 1.0, 0, 1)` (`0` when inactive) and
  bypasses the passive `smoothedHead` and `eyeActuator.follow` smoothing; the
  host ramps an internal scalar `gEff` toward `g` using a cubic-eased attack
  (~`0.15` s) and release (~`0.25` s) with scalar state only (no per-frame
  allocation, avoiding single-frame steps) and composes **after** clip
  evaluation:
  - Blends the completed clip head/neck pose toward the directional head target
    (yaw `13 * x` deg, pitch `5 * y` deg, roll `-2 * x` deg) by `gEff`.
  - Blends the final eye look target toward the directional eye target (yaw
    `7 * x` deg, pitch `-4 * y` deg, or the equivalent 3D world-space
    directional eye target) by `gEff`.
  - Attenuates phone-screen eye convergence by `(1 - gEff)` (settling at
    `(1 - g)`), so clips with strong look weights and phone convergence such as
    `phone_browse` (`0.85` plus convergence) and `laptop_work` (`0.45`) visibly
    turn both head and eyes toward the knock direction.
- **Live 3D parity for `"camera"` and `"prop:<id>"`:** live runtime resolves
  `"camera"` and `"prop:<id>"` directly in 3D world space using the same order
  as Rig Studio preview: `"camera"` uses the actual 3D camera world position
  (preserving framing offsets, never 2D screen projection which collapses the
  camera's own position at `w = 0` to `NaN`); `"prop:<id>"` checks `screen`
  anchor -> `grip` anchor -> `rest` position (refreshing ancestor transforms via
  prop anchor lookup). When the named prop is hidden or missing, both head and
  eyes fall back safely to passive/cursor gaze without throwing or staring at a
  hidden anchor. For resolved 3D targets, the head tracks the same point by
  computing head-to-target yaw and pitch from the head bone's world position
  (`getNormalizedBoneNode("head")`) and mapping them through the passive head
  gains (`gx = yaw_right / 12 deg`, `gy = -pitch_up / 8 deg`, clamped to
  `[-1, 1]`, or equivalent angle-space target) so the head does not stay on the
  cursor while the eyes fix on the camera or prop.
- **External pack compatibility gate:** to support older hosts, external packs should gate
  emitting `{ target: "dir", x: knock.dirX, y: knock.dirY }` on finite
  `knock.dirX` and `knock.dirY` (`Number.isFinite(knock?.dirX) && Number.isFinite(knock?.dirY)`),
  falling back to a string target such as `"camera"` when coordinates are
  absent. Older hosts never populate `dirX`/`dirY` on `payload.knock`, and older
  `mixer-state.ts` validators reject any non-string `MixerState.gaze` with a
  `Violation` + strike (replacing the pack with the fallback after 3 consecutive
  strikes); gating on finite `dirX`/`dirY` prevents older hosts from receiving
  object gaze and also handles keyboard knocks or nonpositive hit rects on
  current hosts. Packs that dedupe emitted `MixerState` values by string key
  should serialize directional gaze explicitly (e.g. `dir:<x>,<y>[,<weight>]`)
  instead of interpolating the object as `[object Object]`.

## Body Asset Director catalog and commands

The Body Asset Director sidecar turns session and Brain triggers into directed
Clip V2, gaze, sticker `pop`, and `quip` commands against the resolved pack's
catalog.

### Manifest `tags` on `clips_v2.actions[]`

- Entries in `clips_v2.actions[]` accept an optional `tags` array of at most 8
  strings matching `^[a-z][a-z0-9_]{0,23}$` to give the Director structured
  selection hints.
- Non-array or `null` values, invalid or duplicate tags, and tags past the
  eighth drop with a pack clip warning while the action entry still loads.
  `tags` on `clips_v2.sentinels` entries are ignored.
- Author `tags` directly in `pack.json` (Rig Studio has no tag editor). A
  Studio metadata save (`PUT /api/companion/packs/{id}/clips-v2/{key}`) that
  omits `tags` preserves existing tags, an explicit `tags: []` clears them,
  and every Go manifest write path keeps them.

### Director catalog

- Built lazily from the resolved pack (the pack supplying the persona), for
  local VRM packs only (`Source: "local"` with local origin), and cached per
  `(pack ID, rev)`. A pack change or revision bump rebuilds it once; Director
  turns perform zero file I/O.
- Lists exposed, loaded `clips_v2.actions` entries; sentinels, click-only
  gestures, and bundled `std:` motions are excluded. Legacy v1 exposed actions
  remain listed under `Legacy gestures:` as `gesture` IDs.
- Each Clip V2 action renders on one line with its key, mask (header enum,
  `custom` for an array mask, or `touched` when omitted), duration (`dur` from
  the clip header, else manifest `duration_s`, else omitted), `loop` when
  looping, sections (root clip `["mark", name]` names in step order, first
  occurrence kept, timing-ID shaped names up to 64 characters, each spanning to
  the next strictly later mark or the clip end), `tags`, and description cut to
  60 runes:

  `- wave [upper 1.8s] §enter,peak #greet,happy — waves both hands`

- The whole catalog block (clip lines, legacy gestures, and pop vocabulary) is
  budgeted to 6,000 runes. Over budget, clip and legacy-gesture descriptions
  drop first, then trailing clip lines are cut with `(+N more)`, then trailing
  legacy-gesture lines. The pop vocabulary (pack `stickers` IDs, 4 cue
  presets, 10 accent presets, and anchors `head`, `side`, `laptop`) is never
  cut.

### Director reply fields and `noop`

- **`clip` / `section`:** `clip` names an exposed, loaded Clip V2 action and
  drives the base layer, superseding `scenario` and any non-`phone_*` `gesture`
  in the same reply (`phone_*` gestures keep their reflex-hold behavior).
  Optional `section` names one of that clip's marks and plays from that mark to
  the next strictly later mark or the clip end.
- **`overlay`:** names an exposed, loaded Clip V2 action whose header `mask` is
  not `full`. It plays as overlay layer `id: "directed"` with `seq` from the
  command's `seq`, drawn on top after script overlays. When 4 script overlays
  are already active, `directed` takes the fourth slot (and on a 32-instance
  budget overflow, the last script overlay is refused first); the displaced
  script overlay fades out while keeping its identity and clock, then later
  resumes at its elapsed time (live one-shot), stays finished (completed or
  would-have-finished one-shot), or fades back in (loop) without replaying.
- **`gaze`:** one of `cursor`, `caret`, `scan`, `up`, `down`, `composer-top`,
  `whiteboard-ask`, or `hud-roster`.
- **`pop`:** string ID (`"sweat"`) or `{ id, at }` (`{"id":"confetti","at":"side"}`).
  Unknown `id` values drop the pop; an invalid `at` (anything outside `head`,
  `side`, `laptop`) drops only `at` so the pop takes its preset default anchor.
  Pop-only commands are valid (no body beat or `quip` needed). On the stage, a
  pop renders only while the character, rail, and document are visible,
  independent of whether the body accepts a directed beat; see
  [clip marks, spawns and stickers](companion-spawn-stickers.md) for presets,
  anchors, caps, and `pop()` rendering.
- **`noop`:** `{"noop":true}` (even beside other fields) or `{}` means do
  nothing: nothing is published and no failure backoff step is added (quiet
  call accounting still runs). Action fields that are empty strings or `null`
  count as absent, so `{"clip":"","pop":null}` is also a `noop`; `ttl_ms` and
  `breakout_target` alone do not count as actions. The Director prompt prefers
  `noop` for routine turns. Replies whose named fields are all invalid or
  malformed still discard with failure backoff.
- **TTL & anti-repetition:** without `ttl_ms`, a command carrying a one-shot
  `clip` (or `overlay` when `clip` is absent) takes the `section` span or whole
  clip duration, while looping or duration-less clips default to `6000` ms; the
  result is clamped to `1000..15000` ms (an explicit `ttl_ms` wins before
  clamping). An 8-entry in-memory ring of published Director commands (cleared
  on pack or revision change; `noop` omitted) prepends a `recent:` line newest
  first to discourage repeating a clip or pop.
