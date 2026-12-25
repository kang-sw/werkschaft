---
summary: VRM companion manifests, Clip V2 sentinel defaults, Rig Studio authoring and previews
---

# Werkschaft Lead Companion: VRM Rigging

Live companion uses `ws-companion-vrm/v1` packs. Legacy `ws-companion/v1` packs
stay on disk, are skipped by scans, rejected by zip imports. Retired 2D
pipeline: [historical art and rigging](../ref/companion-2d-art-history.md),
[historical pack and runtime behavior](../ref/companion-2d-runtime-history.md).

## 3D VRM Control-Rig Studio, Action Catalog & Target Attach (`ws-companion-clip/v1`)

Local VRM packs (`ws-companion-vrm/v1`, hand-made or `Kind: "local"` imports)
support keyframe clips (`.clip.json`), imported `.vrma`, per-pack prop
calibration, and a dynamic Tier-1 action catalog, authored in Control-Rig
Studio at `/companion/studio?pack=<id>`.

### Additive `pack.json` Sections (T0)

- `actions`: ordered array (≤ 64) of `{ key, kind: "clip"|"vrma", file, description?, expression?, prop?, expose_to_agent?, loop?, duration_s? }`. Keys match `^[a-z][a-z0-9_]{0,31}$`; never the original seven reserved sentinels (`idle`, `laptop_work`, `phone_hold`, `phone_typing`, `phone_putdown`, `knock_startle`, `wakeup_jolt`) or Windows reserved names. The eight newer sentinel names route per declaration (declared action stays action; sentinel declaration routes as sentinel). Files: `clips/<key>.clip.json` (≤ 256 KiB) or `clips/<key>.vrma` (≤ 4 MiB).
- `sentinels`: optional map overriding any of the 15 built-in runtime states: `idle`, `laptop_work`, `phone_hold`, `phone_typing`, `phone_putdown`, `knock_startle`, `wakeup_jolt`, `sleepy`, `reaction`, `dizzy`, `dizzy_shake`, `dizzy_recover`, `annoyed_tap`, `phone_browse`, `phone_facedown_merong`. Driven by runtime beats; never in the agent `<<<ACTIONS>>>` catalog.
- `calibration`: optional `{ props: { <propId>: { offset?: [x,y,z], rotation_deg?: [x,y,z], scale?: 0.25..4 } } }` via `C.vrmCoLeadProps` for built-in props (`smartphone`, `laptop`); unknown subkeys preserved.
- `props`: reserved Stage 2/3 prop registry (`≤ 16` items, `rigid` | `chain`, `sockets`, `kit_offsets`, 5-state `lifecycle`); lenient validation; preserved byte-for-byte on Studio writes.

### `.clip.json` (`ws-companion-clip/v1`) & Target Attach Space Constraints

- `schema: "ws-companion-clip/v1"`, `key`, `duration_s` (`0.1..30`), `loop`, `easing`, optional `prop`, `keyframes` (`1..32`, strictly ascending `t`; Studio UI edits ≤ 8).
- `hands.<side>.ik`: wrist target in **chest-local space normalized by that side's arm chain length**; `pole` = elbow bend-plane direction. Multiply by the active VRM's arm chain length to retarget.
- `target_attach`: independent `gaze`, `head`, `hand_l`, `hand_r` constraints `{ space, offset?: [x,y,z], weight?: 0..1 }`; `space` = `free`, `camera`, `prop:<id>#<anchor>` (`prop:smartphone#grip`, `prop:smartphone#screen`, `prop:laptop#keyboard`, `prop:laptop#screen`), or `bone:<humanoidBone>`. Non-`free` overrides effector/look point with resolved world anchor + local offset (cross-kit contact convergence).
- `socket_handoff: { prop, to_socket }` preserved on keyframes for Stage 2 runtime.

### Instruction Clips (`ws-companion-clip/v2`, v2.1)

**Studio UI.** AI Asset Deck (left; tracks selection, flashes on chat nav) ·
3D Viewport (IK/Look/Pole/Prop gizmos, Live Dashboard PiP) · Context Drawer
(bottom; A clip/v2 timeline+cues, B legacy read-only playback+conversion, C
prop/badge calibration, D State Machine + Event Simulator) · Studio Agent chat
(right). Pack menu: `.vrm` drop/import, fork stock → local, activate on live
dashboard. Export: `GET /api/companion/packs/{id}/export-check` checklist →
`export.zip` (in memory); archives accept bounded depth-1 `clips-v2/`,
`clips/`. Quick menu/Settings → `/companion/studio?pack=<id>&tab=sm`.

**Agent links** `<ws:act name="studio.*">label</ws:act>`, params as attributes:
`studio.clip.focus` (`clip`; optional seconds `t` or 30fps `frame`; optional
cue index/mark `cue`) · `studio.bone.select` (`gizmo` `ik|look|pole|prop`
and/or `bone`/`target`) · `studio.tab.open` (`tab` `timeline|calibration|sm`,
`simulator` → `sm`; optional `prop` or `event`) · `studio.sm.focus` (optional
`event`/`state`) · `studio.export.open` (checklist). Simulator event IDs:
`lead_thinking`, `lead_tool`, `lead_replying`, `lead_idle`, `approval`,
`error`, `turn_done`, `subagent_spawn`, `subagent_return`, `unread_mail`,
`other_done`, `scroll`, `hover`, `window_mode`, `morning`, `afternoon`,
`evening`, `night`, `voice_on`, `voice_transcribing`, `voice_off`,
`typing_on`, `typing_off`, `clip_mark` (pickers fed from the selected clip's
compiled marks; [clip marks, spawns and stickers](companion-spawn-stickers.md)).
Iframe sends `wsHostAction: "invoke"` + request ID; Studio accepts only its own
same-origin chat frame, acks synchronously before preview loading, handles
every `studio.*` (invalid target → toast), answers others `handled: false`.
Links only navigate, preview, open modals; save, conversion, deletion,
download stay explicit user operations.

**Storage and routes.**

- `clips-v2/<key>.clip2.json` (≤ 256 KiB), declared in optional `clips_v2` member: `actions` array + `sentinels` object keyed by sentinel ID; entries `key`, `description`, `expression`, `prop`, `expose`, `loop`, `duration_s`; path from key; `expose: true` lists for agents.
- Header `schema: "ws-companion-clip/v2"` + matching `key`; optional blend mode, mask, duration (`dur`), fades, loop. `steps` = instruction arrays; cues at absolute `["at", seconds]` on the integer-millisecond grid; `loop: [start, end]` repeats the half-open body, tail plays on release. Cue value slots take typed scalar, vector, world-point expressions.
- `blend` cue → pack key or bundled `std:<group>/<name>` (hand presets, effects, poses, motions e.g. `std:motion/wave`, `std:motion/phone_check`). Closure ≤ 4 dependency edges, ≤ 32 expanded instances. Pack deps resolve v2 first, legacy v1 if the v2 key is absent.
- `GET /api/companion/packs/{id}/clips-v2/{key}.clip2.json?rev={rev}` (rev from pack catalog); bundled `/api/companion/clips-v2/std/{group}/{name}.clip2.json`. Local same-origin `PUT`/`DELETE /api/companion/packs/{id}/clips-v2/{key}` with `If-Match: "{rev}"`; PUT `{ "clip": {...}, "entry": {...} }` validates clip + closure before publishing a new pack revision.
- `POST /api/companion/packs/{id}/clips-v2/{key}/convert-v1`: T0 backup conversion; `clips/<key>.clip.json` untouched; lossy/unsupported input → `warnings[]`.
- Separate namespace = T0 downgrade/re-upgrade. Key-creating routes reject v1/v2 collisions; loader picks v2 if an older writer made a colliding v1 key. Same-ID install guard protects packs with authored clips; downgrade-only reinstall = release-compatibility scenario 33.

**Authoring.**

- clip/v2 is the sole authoring workflow; legacy v1 and VRMA are read-only playback. Editors: numeric chips, structured rows, stage gizmos, collapsible JSON source. Timeline groups keep their `at` and `mark` instructions; Undo/Redo restores the editable AST and recompiles against the cached closure. Drags stay in memory; release schedules a save after 300 ms. Metadata/exposure use the same v2 PUT.
- Body edits of a declared clip do **not** recompute `loop`/`duration_s` on its `pack.json` `clips_v2` entry, even after a successful revision refresh and accurate preview. When timing/loop changed, align both explicitly, preserving unrelated entry metadata (preview uses clip timing; some readers fall back to the manifest).
- Draft pose Undo/Redo outranks AST history; Key clears draft history after committing. Alt+Click = orbit pivot. IK cues: in-place editing, stage picking of targets/poles. Inspector accordions group controls.
- `std:` clips preview read-only; Unpack one/all into the active local pack to edit (new entries `expose: false`). Official/nonlocal packs: read-only + Fork to Local (editable copy, source preserved).

**Studio Agent.**

- Real session iframe for the local pack. Before send, Studio flushes dirty clips + calibration and submits selection + recent tweaks to session memory context; save failure keeps the draft. Agent file changes arrive via SSE, keep playhead, accumulated loop time, orbit, and become Undo/Redo steps. Invalid agent bytes → validation error, last valid preview kept; undoing it saves the valid snapshot at the fresh revision.
- Context also: selection, playhead/playback, selected cue/target, recent tweaks, validation errors, VRM bones and expressions.
- Pack-bound MCP tools (connection pinned to the bound pack; hidden and refused elsewhere; compact text, `format:"json"` for structured):
  `studio.std_list` (embedded std templates) · `studio.std_read` (one template, always verbatim bytes) · `studio.unpack` (template → `clips-v2/` + catalog to seed a new/custom clip; existing key needs `overwrite:true`) · `studio.materialize` (inherited `clip_key` → `clips-v2/<key>.clip2.json` + `pack.json`, or `state_machine: true` → `state-machine.js` + `pack.json`) · `studio.inspect` (pack + live Studio snapshot incl. `local_clips_v2`, `inherited_clips_v2`, `state_machine_source`) · `studio.capture` (below) · `studio.view_attachment` (session inbox/attachments image by bare filename or absolute path in that session root; regular PNG/JPEG/WebP/GIF ≤ 10 MiB) · `studio.preview` (`select` local/inherited `clip_key` or `std_ref`, `play`, `pause`, `seek`, `reload` on the open tab; `acked:false` if no tab, bounded wait missed, or apply failed).
- **Sparse inheritance workflow:** `ws-companion-vrm/v1` packs inherit embedded default Clip V2 actions/sentinels and default `state-machine.js` without local copies; inherited assets play, resolve as `blend` deps, preview via `studio.preview`; forks/exports stay sparse. Local edit: `studio.inspect` → `studio.materialize` (`clip_key` or `state_machine: true`) → `fs.read` / `fs.edit` → `studio.preview` / `studio.capture`. `GET /api/companion/state-machine/reference.js` only when no effective script exists (`state_machine_source: "none"`).
- Awareness (`studio.inspect` + model-only `<ws-studio-context>`): `selected_at_s`, `selected_bone`, `selected_prop`, `selected_key_id`, `camera` (`preset`, `position`, `target`), bounded `locked_keyframes`, `draft_pose` (`dirty`, `auto_key`, `draft_at_s`, bounded deltas), server-authoritative `last_capture`. Browser context posts cannot set capture attachment paths. Preserve locked poses/timestamps (authoring metadata outside clip-v2 JSON). Chat keeps the uncommitted draft; seek, playback, clip/pack switch, external reload clear it — commit with Key or copy the pose first.

**`studio.capture`** — preapproved read-only, bound Rig Studio role only,
omitted from shipped `runtime.json`:

```ts
studio.capture({hide_props?: boolean, overlay?: "none" | "skeletal_trace", trace_steps?: number, trace_bones?: "key" | "full", frames?: number, start_sec?: number, end_sec?: number, times_sec?: number[], view?: "quad" | "front_side" | "current" | "front" | "side" | "top", layered?: boolean, layered_events?: [{ at_sec, kind, payload? }], layered_preset?: "smoke", layered_duration_sec?: number})
```

- `hide_props` default `false` (`true` = no prop occlusion). Solo → offscreen 2×2 PNG (Current Perspective, Front, Side, Top); multi-frame/layered → labeled Contact Sheet ([Multi-frame Studio capture](#multi-frame-studio-capture)). Live camera, pose, playhead preserved. Wait ≤ 15 s single, ≤ 30 s sequence/layered; no stage → `connected:false`.
- Result: `connected`, `captured`, `capture_id`, `filename`, `attachment_path`, `attachment_url`, `width`, `height`, `clip_key`, `playhead_s`, `hide_props`, `focus_source`, `note` (+ sequence/layered metadata). Structured JSON in both output modes; inline `ImageContent` when the attachment is readable; text-only clients (`werk mcpclient`) use `attachment_path`.
- Upload `POST /api/companion/studio/capture` (multipart; or raw `image/png` with metadata as query params): `pack_id`, optional `reply_id`, `capture_id`, `hide_props`, `focus_source`, file `image`. Layered adds `layered` (`1`), optional `layered_events` (JSON array ≤ 64 KiB), `layered_events_truncated` (`1`). Layered failure: `layered` (`1`) + non-empty `layered_error` (≤ 1 KiB) + bound `capture_id`, no image → `captured:false`, no attachment, `last_capture` unchanged.
- Server checks same-origin, active Studio binding, PNG bytes, layered timeline shape (fits requested horizon), size. MCP upload must claim its active `capture_id` waiter before writing; duplicate/unknown/timed-out IDs write nothing. Manual `4-View` omits `capture_id`. Standard session attachment names/URLs; active `last_capture` pinned through normal sweeps until superseded and aged out.
- Capture, Keyframe Lock, chat send are independent; captures never lock keys or dispatch an AI turn. Manual `4-View` stages an attachment ref in open Studio chat without sending (no chat → PNG preview/download). Mode D `Layered Capture` stages a layered upload when chat is available; contact-sheet + event-JSON preview ([Rig Studio preview](companion-spawn-stickers.md#rig-studio-preview)) only when chat is unavailable or upload fails before the 30 s deadline. Automated captures report failures instead.

**State-machine input.** `user:voice_activity` on voice active/stage changes;
`user:typing_activity` on typing active edges. Optional `ctx.input.voice` /
`ctx.input.typing` carry bounded activity metadata; `ctx.ui.composerTyping` =
main-composer typing. Typing clears on empty input or blur, and after 2500 ms
idle; IME composition holds active until commit, cancel, blur. Payloads: only
source/surface/stage enums, active booleans, bounded timestamps. Tolerate
`ctx.input === undefined` (older daemons).

#### Clip V2 `ik` palm options and validation

`ik` can bind a native four-point Arm/Palm constraint; each point is a single
Point (normal grammar, incl. prop/socket anchors).

| Constraint point | Option |
|---|---|
| Elbow | `pole` |
| Wrist | `ik` target with `tip:"wrist"` |
| Index MCP | `palm_index` |
| Little MCP | `palm_little` |

- `palm_index` + `palm_little` together only; the palm frame (Wrist, Index MCP, Little MCP) then fixes hand orientation, overriding `rot`, `rot_of`, `aim` in palm-aware readers. Authoring writes `rot` = solved orientation, so palm-unaware readers run plain wrist IK.
- Hand-size retargeting keeps the authored MCP midpoint as contact, shifting the wrist along the palm axis.
- Hard errors: only one of the pair; palm options with `tip:"index"`, non-`two_bone` solver, `["pin"]` target, or `head` effector; palm Point anchored to the cue's own IK owner (e.g. `palm_l`, `leftHand`, left finger bone on `hand_l`). Cross-cue anchor cycles fail compile; a runtime cycle across blended clips drops only palm anchors (plain wrist IK, written `rot`).

**Forward-tolerant validation** (TS and Go validators agree): unknown data warns
and is ignored; raw `steps` AST and stored bytes untouched, so supported
rewrites keep it.

- Warn+ignore: unknown header fields, opcodes, operand literals of known opcodes (reserved/unknown `ik` effectors like `foot_l`/`foot_r`, unknown reflex channel/state, unknown prop placement kind), option names, enum literals of known options (option dropped, default applies), mask members (dropped; unknown string mask → empty). Ignored steps add no cue, duration, loop span.
- Hard errors: unknown humanoid bones in `bone` steps and `pose` keys; wrong arity/value type for known opcode/option; duplicate or inherited keys; existing mutual-exclusion rules; palm rules.
- Optional `warnings` list on clip PUT, unpack, `studio.unpack`, `studio.inspect`, Studio events; MCP text adds a warnings line only when nonempty.
- Cost (T1 display-degraded): 0.55.0/0.55.1 readers hard-reject palm-option clips; authoring writes them only when the user applies a four-point palm binding.

### Runtime Playback, Isolation & Live Refresh

- Matching v2 entry beats legacy (legacy order: sentinel overrides, actions, binary animations). Per sentinel: pack `clips_v2.sentinels` → pack legacy v1/VRMA sentinel → `std:motion/<key>` → procedural. Bundled sentinel defaults are overlays (pack pose/gesture VRMA keeps priority; explicit pack sentinel wins). Missing/failed/cold playback → procedural base. Laptop swap and additive breathing, sway, gaze, eye (blink/saccade gated by resolved reflex), FX, breakout stay procedural. Procedural arm/hand writes yield only on bones the active sample owns; a clip prop opcode owns its prop transform until release.
- Looping sentinel clips (e.g. `idle` override) run on the existing VRM stage tick without `markVrmActivity` (idle power cadence kept). Loop default true: `idle`, `laptop_work`, `phone_typing`, `sleepy`, `reaction`, `dizzy`, `phone_browse`; others one-shot. Studio seeds each override from its `std:motion/<key>`.
- Studio bundle `/s/companion-rig-studio-<hash>.mjs` (≤ 360 KiB gz) is separate so `companion-vrm-runtime.mjs` stays byte-identical and free of `OrbitControls`/`TransformControls`. Shared `dashboard-companion-vrm-ik.js` + `dashboard-companion-vrm-clip.js` ≤ 24 KiB unminified.
- After clip save/import/delete, Studio posts `{ type: "companion-packs-changed", pack, rev }` on `BroadcastChannel("ws-companion-packs")`; open dashboards refresh the pack snapshot in place.

### VRM Pack Manifest Field Reference (`ws-companion-vrm/v1`)

Legacy 2D packs (`ws-companion/v1`) and the built-in 2D `default` pack are
retired (owner decision `(1777)=a`, T0/T1); local scan silently skips legacy 2D
directories without deleting them.

| Field | Role |
|---|---|
| `schema` | Required: `"ws-companion-vrm/v1"`. |
| `id` | Required; equals directory name (`^[a-z0-9][a-z0-9_-]{0,63}$`; `default`, `auto` reserved). |
| `name` | Required non-blank display name. |
| `model` | Required plain `.vrm` filename (GLB v2 with `VRM` 0.x or `VRMC_vrm` 1.0 extension, ≤ 32 MiB). |
| `thumbnail` | Optional plain `.png`/`.webp` (≤ 2 MiB, ≤ 4096 px per side). |
| `vroidSourceUrl` | Optional `https://` link to the original model page. |
| `autoMatch` | Optional `{ "harnesses": [...], "models": [...] }` hint tags (≤ 32 each, 1–128 printable ASCII chars). |
| `persona` | Optional untrusted character voice `{ "name", "voice", "quipLanguage", "voice_by_lang" }`. |
| `expressionMap` | Optional map (≤ 16) expression ID → `{ "preset" \| "custom", "weight"? }` (`weight` `0..1`). |
| `animations` | Optional map (≤ 16) animation ID → plain `.vrma` (GLB v2 with `VRMC_vrm_animation`, ≤ 4 MiB). |
| `stateMachine` | Optional plain `.js` (canonically `state-machine.js`; ≤ 64 KiB, UTF-8, no NUL). Omitted/empty → inherits embedded default (`state_machine_source: "inherited"`); `studio.materialize` `state_machine: true` copies it and adds `"stateMachine": "state-machine.js"`. Daemon checks limits only, never executes; runs only in the dashboard browser Worker sandbox. Missing/invalid → non-fatal diagnostic, last-good stays served. Forks author via Studio simulator or `PUT /api/companion/packs/{id}/state-machine`, which adds `"props": []` when absent so older binaries treat the pack as authored and never replace it. |
| `stickers` | Optional map (≤ 32) sticker ID (`^[a-z][a-z0-9_]{0,31}$`) → `{ "file", "size_m"?, "pivot"?, "layer"? }`: top-level `.png`/`.webp` (≤ 2 MiB, ≤ 1024 px); `size_m` `0.01..0.5` (default `0.08`); `pivot` `[u, v]` (default `[0.5, 0.5]`); `layer` `scene` (default) or `overlay`. Bad entries drop with a diagnostic; files join pack assets; Studio writes/export preserve them. [Stickers](companion-spawn-stickers.md). |
| `notifications` | Optional `{ "auto_cues"?: boolean }`; `auto_cues: false` gates pack-emitted notification cues via `ctx.notifications.autoCues` (default on; no host cue pass under `update`); non-boolean ignored with a diagnostic. |

### Multi-frame Studio capture

- Sampling: `frames` uniform over optional `start_sec` (default 0)..`end_sec` (default clip duration), or ordered `times_sec`. Finite, 0..600 s; ranges need `frames` and end > start. `hide_props` applies sheet-wide.
- Frame limits: `front_side` (sequence default) 2..6; `quad` 2..4; `current`/`front`/`side`/`top` 2..12. One labeled Contact Sheet PNG: front/side and single-angle ≤ 2048×1488, quad ≤ 2048×1968. Single capture: default 1024×1024 quad; explicit front/side or single-angle 1024×528.
- Samples clamp to loaded duration; looping samples at/after loop end use pre-wrap time (end − 0.001 s), incl. partial v2 loops and unrounded VRMA duration. `frame_times_s` and `note` report actual times. No evaluable clip → current pose once + explanatory note.
- Framing locks once; playback, playhead, draft pose, selected bone, gizmos, visibility restore via the editor's normal refresh path, even after render errors.
- Uploads report actual `mode`, `view`, `frame_count`, `frame_times_s`, `note`; an older tab ignoring sequence args is identified as a single quad capture.

#### Skeletal trace overlay

`overlay:"skeletal_trace"` (default `"none"`) exposes inter-frame jitter, IK
snaps, motion-arc kinks. `trace_steps` integer 4..24 (default 12);
`trace_bones` `"key"` (default) | `"full"`; both require the overlay; unknown
values, bad types/ranges rejected.

- Intervals: `frames:N` → N+1 boundaries over the range; each tile traces its interval into a sharp end-of-interval skeleton over a ~22% ghost avatar. `times_sec`: tile 0 looks back t1−t0, later tiles start at the preceding timestamp; order preserved; unordered/duplicate predecessors look back min(0.25, duration*0.15). Single capture traces [max(0, playhead−0.25), playhead] ([0, min(0.25, duration)] at playhead 0). Endpoints clamped and loop-pre-wrapped; sub-steps never cross the loop seam; `frame_times_s` = tile end times. Deterministic `vrm.update(0)` seeks, no spring-bone physics.
- Look: tapered bones, side-colored sockets, green/rose/amber paths with growing frame beads, bottom legend; backdrop-adaptive colors. Magenta rings mark reversals past a tile-scaled minimum swing (~7 px at 512 px). Key: body bones + 13 key paths; full adds finger bones, sockets, subdued paths. Capture popover: Off (default) / Trace Body / Trace Body+Fingers, remembered per browser.
- Upload `mode` strictly `single|sequence`; additive `overlay` form/query accepts absent, empty, `none`, `skeletal_trace`, else 400 `invalid overlay`. Result and `last_capture` carry `overlay:"skeletal_trace"` only for a rendered trace. No evaluable clip → `skeletal_trace skipped: no evaluable clip selected`; older tab without overlay → `skeletal_trace overlay not rendered` (suppressed by the skip note).
- Compat: no-trace calls unchanged (T0). Older daemons reject new args at MCP argument precheck; external callers discover via `tools/list` or retry without overlay args after an unknown-argument refusal. Studio Agent prompt/schema ship in the same binary. Older tabs ignore additive SSE fields → ordinary PNG + daemon fallback note (T1 display degradation).

#### Layered Mode D replay capture

`layered: true` = deterministic forward-only replay of the bound state machine
and mixer across `times_sec`: same Contact Sheet + timestamped event timeline.
Omitted/`false` = unchanged solo capture.

- **Limits.** `times_sec` required: 2..view limit (`quad` 4, `front_side` 6, single views 12), finite 0..30 s, non-decreasing; duplicates/zero render without advancing time. `layered_events`, `layered_preset: "smoke"`, `layered_duration_sec` require `layered: true`; events (≤ 64) and smoke are mutually exclusive; no `frames`, `start_sec`, `end_sec`, or trace options. Views, sheet sizes, `hide_props` as multi-frame. Effective duration = last `times_sec`, extendable to 30 s via `layered_duration_sec`. Event `{ at_sec, kind, payload? }`: `at_sec` within duration, trimmed `kind` 1..64 chars, optional JSON-object `payload`; serialized list ≤ 64 KiB.
- **Input handling.** Not delivered verbatim: sanitized against known kinds and per-kind payload fields; unknown kinds/invalid payloads skip; known fields validated, clamped, or defaulted; unlisted keys drop. No events or preset → reset state machine from `t = 0`. Inputs apply at the first 50 ms tick ≥ `at_sec` (`at_sec: 0` on the initial zero-delta tick); pending inputs at a non-grid horizon flush in one final partial tick.
- **Clock/presets.** Sim clock/event times at UTC epoch `2026-01-15T10:00:00Z` (timezone-independent); smoke preset replays the standard smoke sequence there, rebasing timestamp-bearing payloads (ordinary smoke runs unchanged). Update and built-in/legacy machines replay deterministically, holds in sim time; replay-fired `clip:mark` feeds later ticks. Example event: `{ "at_sec": 0, "kind": "lead:state_change", "payload": { "phase": "thinking", "inactive": false } }`.
- **Isolation.** Fresh isolated state machine; memory writes dropped (no live memory, no daemon mirror). Live updates and mixer scheduling hold during replay, then resume with script, mixer, playhead, playback, selected bone, editor state. Live spawn sprites cleared on replay start and exit. Clips awaited before sampling; sticker textures wait ≤ 2 s or remaining deadline, stragglers noted in `note`. Loading/unavailable state machine or replay engine, fallback, or pack change fails cleanly.
- **Result/events.** `layered: true`; `layered_events` only when non-empty; `layered_events_truncated: true` only when the 256-entry or 64 KiB serialized cap drops later events. `t_sec` keeps fractional sim seconds, clamped non-decreasing within horizon. Every event: `t_sec`, `type`; `layer` + `lane`, `clip`, `action` (`enter`|`exit`|`change`); `fade` + `lane`, `clip`, `phase` (`in`|`out`|`crossfade`), `weight` 0..1; `mark` + `clip`, `mark`, optional `lane`; `spawn` + `id`, `seq`, `action` (`spawn`|`despawn`), optional `kind`, `asset_id`, `anchor`, `ttl_ms` — from actual sprite lifetimes reconciled with mixer commands, deduplicated; includes TTL expiry, owner change, explicit despawn, budget eviction; omits reset, dispose, hide releases.
- **Deadlines/failures.** Shares the 30 s wall-clock deadline (queueing, replay, sampling, upload). 30 s sim horizon bounds work to ≤ 600 ticks, not completion. Expiry/cancel aborts replay, restores live execution, releases the capture queue. No tab or disconnect before publish → `connected: false` + note. After publish, silent disconnect or 30 s timeout → `connected: true`, `captured: false` + note (`the Rig Studio stage did not capture within 30 seconds`). A failed layered capture posted for a bound request resolves at once as `captured: false` with its note, no attachment or `last_capture` change; expired captures do not post it; late uploads rejected.
- **Compatibility.** Solo/older callers unchanged. `layered` to an older binary → unknown-argument rejection. Older Rig Studio tab → plain PNG, `captured: true`, note `layered replay not rendered (older Rig Studio tab)`, no timeline. Older daemon rejects layered upload → manual `Layered Capture` uses the local preview fallback if its deadline has not expired.

## Historical 2D schema field reference

Retired `ws-companion/v1` `pack.json` field table:
[archived 2D schema field reference](../.old/companion-pet-rigging-legacy-2d.md).

## Brain activity in state machines

- `ctx.brain` optionally exposes only `phase`, `runningSubagents`, `runningExecJobs` (`ctx.lead` still = workspace lead). Priority: Brain's own turn (`working`) → running children (`waiting_subagent`) → background exec (`bg_job`) → `idle`. Close, dispose, Brain session handoff, absent Brain clear it; viewed-workspace navigation keeps the separate Brain snapshot.
- `brain:phase` (`{kind, atMs, payload}`; payload `prev`, `next`, both counts) fires only on phase change and, with `ctx.brain`, is the phase authority; `brain:state` stays informational, not driving phase in the default pack.
- Suggested: phone_hold → phone_browse/phone_typing while working; phone_putdown → laptop clips otherwise. Simulator presets `brain_working`, `brain_waiting_subagent`, `brain_bg_job`, `brain_idle`. Additive metadata, T0.

## Declarative conductor and shared layered mixer

**Entry points.** `update(dtMs, events, ctx)` replaces legacy
`onEvent`/`tick` (preferred when both exist). Live host runs only `update`;
legacy-only scripts render via the default conductor (T1 display change). Keep
legacy exports: older hosts fall update-only scripts back to built-ins (T1
display degradation). Existing clips unchanged (T0); sandbox still
metadata-only.

**Tick.** 20 Hz; ≤ 32 batched events; returns replacement MixerState
`{ base?, overlays?, gaze?, expression?, spawns?, breakout?, reflex?, nextTickMs? }`.
In-budget `null`/`undefined` = hold, no Worker result reply — unless the tick
called `ctx.swapLaptop()` or `ctx.setMemory(...)`, which still emits
`update-result` for commit. Liveness replies 1 Hz. Hidden/collapsed stages
pause; one wake update carries elapsed dtMs + pending events. `nextTickMs`
slows to 50..1000 ms; an event pulls forward to the next 50 ms boundary.
`{ fallback:true }` restores built-ins (default conductor) until the next
desired state.

**`breakout`** `{ mode: bleed|roam|docked, target?, reason?, durationMs?, seq }`
(`durationMs` 250..10000): seq-deduped like spawns, fires once per new seq;
`docked` aborts an active one. Host guards stay (companion + rail visible,
document visible, no modal dim); a guard-blocked seq is consumed, not replayed.
Rail-alert desk lock keys off target `"rail-alert"`. Older host warns and drops
it (no lean; T1 display degradation).

**`reflex`** `{ blink?, saccade?: auto|on|off }` (omitted = auto). Per reflex
and frame: clip on/off > MixerState; auto/no cue → `MixerState.reflex`; default
on. Clip value = mixer's resolved reflex over base and all overlays (additive
too). `off` stops blink pulse / freezes micro-saccades; gaze targets and the
expression's own lid weight still apply. Older hosts drop it with a warning
(T0).

**Directed beats.** Only a directed (Puppeteer) beat with a resolvable clip
replaces the script's base (taking base ownership while playing), may carry a
breakout (same actuator), and sets the face. Clip-less directed beats keep the
script's base and overlays, contribute gaze, quip, fx; their breakout and
expression are ignored under update. Face order: resolvable directed beat →
`MixerState.expression` → idle; host picks no face from posture.

**Default conductor** = embedded default pack's update script
(`GET /api/companion/default-pack/state-machine`). Runs for legacy
`onEvent`/`tick` packs, declared `stateMachine` missing/never loaded, script
load/fetch failure, built-in engine preference. If it fails to load or requests
fallback: static sentinel selection, no behavior or cues, reported once. A
running pack's `{ fallback:true }` lazily spawns one second sandbox running the
default conductor on the same event stream, driving the rig while the pack
still receives events; the pack's next non-fallback state, a pack switch, or
stop disposes it. Every authority switch resets spawns and breakout seq dedupe
(a returning pack's lower seqs are not suppressed).

**Base ownership.** Script owns `base` when `update` is active,
`MixerState.base` is not omitted (`base !== undefined`, incl. `base: null`),
and no resolvable directed beat plays. Omitted `base` → static `idle` sentinel
(sentinel selection above, down to procedural neutral targets), no co-lead
weights; overlays/spawns still apply. `base: null` → procedural neutral
targets. Host runs no co-lead choreography for any pack: no activity weights,
phone modes or browse, idle roam, merong, knock recoil, session-switch dizzy,
phone-arm IK, ghost-palm sync, avatar keyboard reach, 45 s doze timer, passive
doze beat. Host keeps only:

- Props, laptop accent and seed, pending laptop swap; rail-alert desk lock (while a breakout targets `"rail-alert"`); the 45 s `ui:idle` cadence.
- Knock feedback: classify `knock_startle`, `wakeup_jolt` (current MixerState declares the sleep face `idle_doze`), or `annoyed_tap` (third poke inside 4 s); FX ring, label, `POST /api/companion/knock`. Script gets `ui:pointer` payload `knock: { kind, count, dirX?, dirY? }` (pre-update hosts omit `knock`; pre-directional omit `dirX`/`dirY`).
- Dynamic viewport scissor + roam/bleed breakout renderer (actuator foundation for every pack, driven by `MixerState.breakout` and resolvable directed beats).

**Frame-rate tiers:** breakout 60 fps > active 30 fps (playing one-shot,
non-resting loop, typing via shared inputState, pending laptop swap, knock FX,
speech) > idle 6 fps after 90 s inactivity. Resting loops (idle, idle_relaxed,
sleepy, sleepy_deep) permit idle cadence; other loops stay active while
unfinished, unheld, not fading out, weight > 0. Speech end resets the activity
clock.

**`createLayeredClipMixer`** (live VRM + Studio simulator): base + four ordered
overlays, each keeping clip mask and blend mode. Identity (id, clip,
section/range, seq): same state keeps clocks; changed seq replays a one-shot.
Weight/speed ramp over `crossfadeMs` (default 200 ms); clip/section changes
crossfade; removed overlays fade out; a base switching to an uncached clip
holds the current base until resolved, then crossfades. Layer may pick a named
section (first mark → next mark or clip end) or `startSec`/`endSec`;
`loop:true` wraps within; `speed:0` freezes. VRMA stays exclusive and freezes
desired layer clocks until it ends. spawns dedupe by (id,seq), render via the
host spawn renderer ([contract](companion-spawn-stickers.md)).

**Metadata and events.** Alerts, messenger state, route/focus/visibility,
input, scenery, lifecycle, Brain state, session switches; new event kinds reach
update scripts only.

- `mail:received` (empty payload, one per lead mail.recv) arrives beside `messenger:unread` (keeps the Brain messenger count).
- `ctx.notifications` = `{ autoCues, disabled }`: `autoCues` false when manifest `notifications.auto_cues: false`; `disabled` = notification cue IDs whose scenario is `disabled: true`. No host cue pass under update; script owns cues ([cues](companion-spawn-stickers.md)).
- Every playing layer queues `clip:mark {clip,mark,timeSec}`; scrub silent; ≤ 4 marks/frame, ≤ 16/s. Studio simulator also forwards each mark to legacy `onEvent` scripts as one `clip:mark` call (built-in engine ignores it). Scripts answer via declarative `spawn` intent or `MixerState.spawns[]`; host renders host-resolved stickers and comic-bubble presets (caps, anchors, `pop()`, Studio `clip_mark` preview: [clip marks, spawns and stickers](companion-spawn-stickers.md)).
- `session:switch`: visible laptop unchanged while `ctx.pendingLaptopSwap`; pack calls Worker-local `ctx.swapLaptop()` at its chosen mark; clean return commits accent + variant together. Fallback: hidden-laptop check + 1500 ms first-switch deadline. Epoch checks drop stale replies. Studio records pending state and helper calls without a laptop mesh; its simulator renders the same mixer without changing inspected selection, playhead, play state.

### Ephemeral state-machine memory

Optional `ctx.memory` / `ctx.setMemory` persist a small snapshot across full
page refresh: host-page RAM + async daemon RAM mirror; no disk or browser
storage; empty after daemon restart; no new capability or sandbox change.

```ts
ctx.memory?: { schema: 1, value: Record<string, unknown>, savedAtMs: number }
ctx.setMemory?(payload: { schema: 1, value: Record<string, unknown>, ttlMs?: number } | null): void
// e.g. ctx.setMemory?.({ schema: 1, value: { count: (ctx.memory?.value?.count ?? 0) + 1 }, ttlMs: 60000 });
```

- **API.** `ctx.memory` omitted when unset/expired; `savedAtMs` = host-stamped epoch ms. Guard both for older hosts. `ctx.setMemory?.(null)` clears; last valid call per tick wins.
- **Limits.** `value` plain JSON object: no array root, functions, symbols, `undefined`, `NaN`, `Infinity`; depth ≤ 4; no `__proto__`, `constructor`, `prototype` keys. Envelope `{ schema, value, ttlMs? }` and snapshot `{ schema, value, savedAtMs }` each ≤ 1024 UTF-8 JSON bytes. `ttlMs` finite in `(0, 1800000]`, default 1800000 ms; invalid → rejected, not clamped. Invalid call warn-drops, no strike; rest of update survives.
- **Commits.** Only on a clean, in-budget `update()` return (incl. hold). `savedAtMs` stamped once; original absolute deadline kept in RAM. Unexpired identical heartbeat keeps snapshot and deadline. In-flight/coalesced mirror writes may be lost on full refresh.
- **Bootstrap.** Daemon snapshot fetch parallel to script fetch, ≤ 500 ms; failure/malformed/expired → empty, never stalls boot. Restore keeps the original deadline and finishes before `host.load()` (outside Worker init), so the first `update()` reads `ctx.memory` synchronously.
- **Isolation/privacy.** Slot key = local principal + pack ID; no LAN sharing. Never put session IDs, conversation content, or persistent browser identifiers in payloads, keys, logs, telemetry. Only the primary live conductor reads/writes; default/fallback conductors get empty reads, dropped writes. Rig Studio is sim-local (`setMemory` harmless, never strikes).
- **Compat.** Packs not using it: unchanged (T0). Guarded newer pack on older host → cold start (T0/T1). Newer browser + older daemon → missing route = empty, host RAM only (T0). Older browser + newer daemon → daemon RAM stays empty (T0).

### Knock coordinates, directional `MixerState.gaze`, and live 3D gaze parity

- **`ui:pointer` `payload.knock` (`dirX`, `dirY`):** `Knock` = `{ kind: "knock_startle" | "wakeup_jolt" | "annoyed_tap", count: number, dirX?: number, dirY?: number }`; with `rect = S.hit.getBoundingClientRect()` and pointer client `(fxX, fxY)`: `dirX = clamp(2 * (fxX - rect.left) / rect.width - 1, -1, 1)`, `dirY = clamp(2 * (fxY - rect.top) / rect.height - 1, -1, 1)`. Left/top `-1`, center `0`, right/bottom `+1` (`+dirX` right, `+dirY` down). Omitted on keyboard activation, missing/non-finite coords, nonpositive `rect.width`/`rect.height`. DTO sanitation (`frontend/src/lib/companion-state-machine/dto.ts`) keeps `{ kind, count }`, clamps finite `dirX`/`dirY` to `[-1, 1]`, drops only malformed coords — never `knock`, `count`, or the event (T0).
- **`MixerState.gaze` (`GazeTarget`):** string (`"cursor"`, `"camera"`, `"prop:<id>"`, landmark IDs, `"scan"`, `"up"`, `"down"`, …) or `DirectionalGazeTarget` `{ target: "dir", x: number, y: number, weight?: number }` (`+x` right, `+y` down). `mixer-state.ts`: `target === "dir"`, finite `x`/`y` clamped `[-1, 1]`, optional finite `weight` clamped `[0, 1]` (default `1.0`). Malformed/unknown `gaze` (wrong `target`, bad `x`/`y`/`weight`, non-string non-object) drops only `gaze` via `warn(...)` — never a `Violation` or strike. Rig Studio clip preview reads Clip V2 layered-mixer gaze (`loaded.gaze()`), not `MixerState.gaze`.
- **Post-clip composition:** string `gaze` keeps passive behavior. Directional: strength `g = clamp(weight ?? 1.0, 0, 1)` (`0` inactive), bypassing passive `smoothedHead` and `eyeActuator.follow`; host ramps scalar `gEff` → `g` with cubic-eased attack ~`0.15` s / release ~`0.25` s (scalar state, no per-frame allocation, no single-frame steps), applied **after** clip evaluation: head/neck blend toward yaw `13 * x`, pitch `5 * y`, roll `-2 * x` deg; eye look target toward yaw `7 * x`, pitch `-4 * y` deg (or 3D world-space equivalent); phone-screen eye convergence × `(1 - gEff)` (settling `(1 - g)`), so `phone_browse` (`0.85` + convergence) and `laptop_work` (`0.45`) visibly turn head and eyes toward the knock.
- **Live 3D parity (`"camera"`, `"prop:<id>"`):** resolved in 3D world space, same order as Rig Studio preview. `"camera"` = actual camera world position (framing offsets kept; never 2D screen projection, which yields `NaN` at `w = 0`). `"prop:<id>"`: `screen` anchor → `grip` anchor → `rest` position (ancestor transforms refreshed via prop anchor lookup). Hidden/missing prop → head and eyes fall back to passive/cursor gaze, no throw. Head tracks the same point: yaw/pitch from head bone world position (`getNormalizedBoneNode("head")`) through passive gains (`gx = yaw_right / 12 deg`, `gy = -pitch_up / 8 deg`, clamped `[-1, 1]`, or angle-space equivalent), so the head never stays on the cursor while eyes fix on camera/prop.
- **External pack compatibility gate:** emit `{ target: "dir", x: knock.dirX, y: knock.dirY }` only when `Number.isFinite(knock?.dirX) && Number.isFinite(knock?.dirY)`, else a string target such as `"camera"`. Older hosts never set `dirX`/`dirY`, and older `mixer-state.ts` rejects non-string `MixerState.gaze` with `Violation` + strike (3 consecutive strikes → fallback replaces the pack); the gate also covers keyboard knocks and nonpositive hit rects. Packs deduping `MixerState` by string key serialize directional gaze explicitly (e.g. `dir:<x>,<y>[,<weight>]`), never `[object Object]`.

## Body Asset Director catalog and commands

Director sidecar turns session and Brain triggers into directed Clip V2, gaze,
sticker `pop`, and `quip` commands against the resolved pack's catalog.

### Manifest `tags` on `clips_v2.actions[]`

Optional `tags`: ≤ 8 strings `^[a-z][a-z0-9_]{0,23}$` (Director selection
hints). Non-array/`null`, invalid/duplicate, and past-eighth tags drop with a
pack clip warning; the action still loads. Ignored on `clips_v2.sentinels`.
Author in `pack.json` (no Studio tag editor); a Studio metadata save
(`PUT /api/companion/packs/{id}/clips-v2/{key}`) omitting `tags` preserves
them, `tags: []` clears, every Go manifest write path keeps them.

### Director catalog

- Lazily built from the resolved (persona-supplying) pack, local VRM only (`Source: "local"`, local origin), cached per `(pack ID, rev)`; pack/rev change rebuilds once; turns do zero file I/O.
- Lists exposed, loaded `clips_v2.actions`; excludes sentinels, click-only gestures, `std:` motions. Legacy v1 exposed actions under `Legacy gestures:` as `gesture` IDs.
- One line per action: key; mask (header enum, `custom` for array, `touched` if omitted); duration (header `dur` → manifest `duration_s` → omitted); `loop` if looping; sections (root `["mark", name]` names in step order, first occurrence, timing-ID shaped ≤ 64 chars, each to the next strictly later mark or clip end); `tags`; description cut to 60 runes. E.g. `- wave [upper 1.8s] §enter,peak #greet,happy — waves both hands`.
- Block budget 6,000 runes (clip lines, legacy gestures, pop vocabulary). Over budget: drop clip and legacy-gesture descriptions, then trailing clip lines (`(+N more)`), then trailing legacy-gesture lines. Pop vocabulary (pack `stickers` IDs, 4 cue presets, 10 accent presets, anchors `head`, `side`, `laptop`) never cut.

### Director reply fields and `noop`

- **`clip` / `section`:** exposed, loaded Clip V2 action driving the base layer; supersedes `scenario` and non-`phone_*` `gesture` in the same reply (`phone_*` keep reflex-hold). Optional `section` = one of its marks; plays to the next strictly later mark or clip end.
- **`overlay`:** exposed, loaded action whose header `mask` ≠ `full`; plays as overlay `id: "directed"`, `seq` = command `seq`, above script overlays. With 4 script overlays, `directed` takes the fourth slot (on 32-instance overflow the last script overlay is refused first); the displaced overlay fades out keeping identity and clock, then resumes at elapsed time (live one-shot), stays finished (completed/would-have-finished one-shot), or fades back in (loop), never replaying.
- **`gaze`:** `cursor`, `caret`, `scan`, `up`, `down`, `composer-top`, `whiteboard-ask`, `hud-roster`.
- **`pop`:** `"sweat"` or `{ id, at }` (`{"id":"confetti","at":"side"}`). Unknown `id` drops the pop; `at` outside `head`/`side`/`laptop` drops only `at` (preset default anchor). Pop-only commands valid. Renders only while character, rail, document visible, independent of directed-beat acceptance ([clip marks, spawns and stickers](companion-spawn-stickers.md)).
- **`noop`:** `{"noop":true}` (even with other fields) or `{}` publishes nothing, adds no failure backoff (quiet call accounting still runs). Empty-string/`null` action fields count as absent (`{"clip":"","pop":null}` = `noop`); `ttl_ms`, `breakout_target` alone are not actions. Prompt prefers `noop` for routine turns. All-invalid/malformed named fields still discard with failure backoff.
- **TTL & anti-repetition:** no `ttl_ms` → one-shot `clip` (else `overlay`) uses `section` span or clip duration; looping/duration-less `6000` ms; clamped `1000..15000` ms (explicit `ttl_ms` applies before clamping). 8-entry in-memory ring of published commands (cleared on pack/rev change; `noop` omitted) prepends a newest-first `recent:` line against repeating a clip or pop.
