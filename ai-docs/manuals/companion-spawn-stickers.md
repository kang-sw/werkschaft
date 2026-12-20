---
summary: Companion clip:mark events, spawn intents and MixerState.spawns, manifest stickers, built-in comic-bubble presets and cues, anchors, pop(), caps, lifecycle, and the Rig Studio preview.
---

# Companion Clip Marks, Spawns, Stickers and Cues

Detail contract for the cosmetic accent layer of `ws-companion-vrm/v1` packs.
The pack and Studio overview lives in
[VRM rigging](companion-pet-rigging.md); this manual holds the exact limits.
The layer is data-only for scripts: the host resolves anchors and renders;
no THREE object, DOM node, URL, file name, or texture reaches the Worker.
Release tier: see the matching row in
[release compatibility](release-compatibility.md) (T1 at most, cosmetic).

## `clip:mark` event

A Clip V2 `["mark", name]` cue becomes the event
`{ kind: "clip:mark", atMs, payload: { clip, mark, timeSec } }`.

- `clip` is the clip key of the mixer layer that emitted the mark (base or
  overlay); `mark` is the mark name; `timeSec` is that layer's playhead,
  rounded to the millisecond, in `0..600`. `clip` and `mark` are timing IDs of
  at most 64 characters; a mark whose name fails the check is not forwarded.
- Bounds: at most 4 forwarded per frame and 16 per second per stage; the
  excess is dropped and counted in the SM diagnostics.
  Scrubbing never fires marks, so Studio scrubbing emits nothing.
- Delivery: `update` scripts receive it in their event batch; legacy scripts
  get one `onEvent` call per forwarded mark. The built-in engine ignores it
  (returns `null`). Older hosts never emit it, so scripts treat it as optional.

## `spawn` intent field and `MixerState.spawns[]`

Legacy intents (and intent steps) take `spawn?: CompanionSpawn | CompanionSpawn[]`
(at most 4 entries; a spawn-only intent is valid). `update` scripts return the
same entries as `MixerState.spawns[]` (at most 16) with a required
`seq`; each `(id, seq)` fires once. Both paths share one validator
(`frontend/src/lib/companion-state-machine/spawn.ts`).

`CompanionSpawn`: `{ id, kind, assetId, anchor?, offset?, scale?, ttlMs, action? }`.

| Field | Rule |
|---|---|
| `id` | Timing-ID instance key. A `spawn` with a live `id` replaces that instance. |
| `action` | `"spawn"` (default) or `"despawn"`; `despawn` needs only `id`. |
| `kind` | `"sticker"` or `"particle"`. Omitted with a preset `assetId` means `particle`. Every preset renders as one comic-bubble sprite. |
| `assetId` | A manifest `stickers` key for `sticker`; a built-in preset ID for `particle`. Unknown IDs drop the entry with a warning. |
| `anchor` | Anchor name or `["midpoint", a, b]` (see Anchors). Omitted takes the preset default; a sticker with no same-ID preset needs one or the entry drops. |
| `offset` | `[x, y, z]` metres in anchor-local space, each clamped to `±0.5`. |
| `scale` | Clamped to `0.25..4`; default `0.75` for Group 1 `particle` presets, otherwise `1` (see Built-in presets). |
| `ttlMs` | Required for `spawn`; clamped to `100..10000`. |

A wrong field type is a `Violation` (the intent or state is rejected); an
invalid ID, unknown action, or unknown key drops that entry or field with a
warning. `ctx.catalog.stickers` (manifest IDs) and `ctx.catalog.particles`
(the 14 preset IDs) list valid `assetId` values; both are optional on older
hosts.

## Anchors

Anchors are resolved by the host through the clip rig's allocation-free
`anchorInto`. Names: humanoid bone names, `hand_l|r`, `palm_l|r`,
`shoulder_l|r`, `head`, `head#cheek|chin`, `chest`, prop anchors in
`<prop>#<anchor>` form (`smartphone#screen`, `phone#screen` as its alias,
`laptop#keyboard`, `coffee#grip`), and the desk anchors below.
`camera` is refused: the spawn validator refuses `camera` and every
`camera#*` anchor (the part before `#` must not be `camera`), whereas the
renderer helper rejects only the literal `camera`. Scripts must therefore
not rely on a `camera#*` anchor surviving validated intent or mixer spawns.
Three anchors were added:

- `laptop#top`: lid top-left at local `(-0.48, 0.346, 0.013)`, including 0.03 m
  clearance in laptop-local space, routed through `propPoint`. Unresolved while
  the laptop is absent, not visible (including the Studio prop-selector mask),
  or in the swap trough.
- `head#top`: head position plus `0.55 * bustSpan` along world up.
- `head#side`: `0.48 * bustSpan` along the camera's right axis plus
  `0.12 * bustSpan` up, carrying the head rotation.
- `desk#laptop`: the laptop prop's rest-world transform (the canonical
  rest-world supplied by the prop staging when available, otherwise the
  laptop object's rest/world transform), rather than the live lid point
  used by `laptop#top`.
- `desk#spot` and `desk#surface`: framing-derived points in front of the
  companion on the desk plane, offset from the chest position by
  `bustSpan` (and framing centre when supplied) instead of naming a prop
  object. `desk#spot` carries a tilted rotation; `desk#surface` carries
  the identity rotation.
- `phone#screen`: alias for `smartphone#screen`; both spellings resolve to
  the phone/smartphone prop's screen point, offset slightly along its
  local `+Z`.

`["midpoint", a, b]` takes the average position and the first anchor's
rotation. An anchor that does not resolve skips that instance with a warning
(a spawn before the clip engine warms up skips too).

## Built-in presets

Fourteen presets, all Canvas2D comic bubbles baked lazily into one cached
atlas per (preset, tail); no image asset ships. A pack sticker with the same
ID overrides the preset and renders with its own manifest `layer`.

| Group | IDs | Default anchor |
|---|---|---|
| 1, notification cues | `mail_sent`, `mail_new`, `agent_spawn`, `agent_done` | `laptop#top` |
| 2, emotion and accent | `sparkle`, `hearts`, `sweat`, `zzz`, `steam`, `confetti`, `exclaim`, `question`, `music_notes`, `anger_vein` | `head#side` |

Look (S2): a white circular bubble with a bold `#15171C` outline and a short
concave hook tail ending in a sharp miter tip, 128x128 tile. Tail direction:
Group 1 at `laptop#top` points down-right; Group 2 at `head#side` points
down-left; every other anchor, any midpoint, and a cue's `head#top` fallback
use a bottom-centre tail. Presets draw without depth test.
Motion: elastic pop-in over 200 ms (scale `0 -> 1.16 -> 1.0`), a gentle upward
float, and a smooth opacity fade across the TTL. Pops never move the body.
Notification cues in Group 1 default to `0.75` scale, including their vertical
float lift; Group 2 presets remain at `1`. An explicit `scale` on `pop()` wins.
`MixerState.spawns` entries and `pop()` share one default scale, so a Group 1
spawn without `scale` renders like a pop. Only `kind: "particle"` Group 1
presets take the `0.75` default: a pack sticker (`kind: "sticker"`) defaults
to `1` even when its ID collides with a Group 1 preset.
The default pack's sleep emits a `zzz` spawn cadence (`id: "sleep_zzz"`,
`ttlMs` 2,400, on entry and every 3,000 ms) and despawns it on waking.

## Notification cues

The four Group 1 cues, `mail_new`, `mail_sent`, `agent_spawn`, and
`agent_done`, are emitted by the default conductor as `MixerState.spawns`
particles at `laptop#top` with `ttlMs` 1,200 and no body, posture, expression,
gaze, or beat change: `mail_new` on `mail:received`, `mail_sent` on
`mail:sent`, and `agent_spawn` / `agent_done` on a rise / fall of
`runningSubagents` in `lead:tool_activity`. Pack scripts own their cues; the
host runs no cue pass under `update`. The built-in scenarios `mail_send`,
`mailbox_bonk`, `subagent_dispatch`, and `subagent_return` remain body-less cue
entries (a `pop` member) that a directed command can name.

- Opt-outs reach scripts through `ctx.notifications: { autoCues, disabled }`.
  `notifications: { auto_cues: false }` in the manifest sets `autoCues` false
  (a pack can spawn its own icon). `auto_cues` is boolean, default `true`;
  another type is ignored with a pack diagnostic. `scenarios.<id>.disabled: true`
  adds that cue's preset ID to `disabled`. The default pack skips a cue when
  `autoCues` is false or its ID is listed; a same-ID `stickers` entry restyles
  it.
- A mixer spawn despawns at its TTL or when the base layer changes; `pop()`
  lives its full TTL.
- A pack override of a cue scenario with body fields (`pose`, `gesture`,
  `durationMs`, `steps`, `spawn`, and so on) plays its body beat when a
  directed command names it. A cue-only directed scenario pops and takes no
  directed slot.

## Manifest `stickers`

`pack.json` member `stickers`: a map of at most 32 entries from an ID
(`^[a-z][a-z0-9_]{0,31}$`) to `{ file, size_m?, pivot?, layer? }`.

| Field | Rule |
|---|---|
| `file` | Plain top-level `.png` or `.webp` filename (`validCompanionRaster`), at most 2 MiB and 1024 px per side (read from the header only). |
| `size_m` | World height in metres, `0.01..0.5`, default `0.08`. |
| `pivot` | `[u, v]` in `0..1`, default `[0.5, 0.5]`. |
| `layer` | `"scene"` (default, depth-tested so a hand can occlude it) or `"overlay"` (no depth test, drawn last). |

Parsing is lenient (`wsdashboard/companion_vrm_stickers.go`): a malformed
entry, bad key, over-cap entry, or missing file drops that entry with a pack
diagnostic and the pack still loads. Sticker files join the manifest `files`
set, so they load into `pack.assets` and are served by the existing asset
route; the browser `pack.json` shows the normalized effective manifest. Studio
writes preserve the raw member byte-for-byte, and ZIP export and export-check
include the referenced files. Textures decode lazily on first spawn, are cached
per pack revision, and are disposed on pack change or stage dispose.

## `pop()`

The stage exposes `pop({ id, at?, ttlMs?, scale? })` (used by cues and by
other host code; scripts cannot call it).

- `id`: the active pack's sticker ID first, then a built-in preset ID;
  anything else returns `null` and spawns nothing.
- `at`: aliases `head` -> `head#top`, `side` -> `head#side`, `laptop` ->
  `laptop#top`, or any non-`camera` anchor name. Omitted `at` takes the preset
  default (`laptop#top` Group 1, `head#side` Group 2 and pack stickers). An
  unknown or unresolved `at`, including `laptop#top` with the laptop hidden,
  falls back to `head#top`.
- `ttlMs` defaults to 1,200 ms for cues and 2,000 ms otherwise, clamped like
  a spawn; `scale` is clamped to `0.25..4` and defaults to `0.75` for Group 1
  notification cues or `1` for other presets and stickers.
- Returns the instance key `pop:<id>` (a repeat pop of the same ID replaces
  the live one) or `null` (unknown ID, or before the clip engine warms up).

## Caps and lifecycle

- Caps per stage: 8 active stickers and 4 active preset instances; overflow
  evicts the oldest instance of that kind.
- Each instance is re-anchored every frame. A despawn fades over at most
  150 ms. Instances end at TTL, when the owner stops or is superseded, on pack
  change or revision refresh, on SM reload or fallback, on companion hide
  (a hidden stage drops instead of fading), and on stage dispose.
- Owner rule: a script spawn belongs to the identity of the script's declared
  base (`clip`, section or range, `seq`) in effect after the carrying state or
  intent applies; it despawns when that identity changes or the base clears.
  With no base it is TTL-owned. A step-level `spawn` fires when the step
  begins. Directed beats do not change ownership. `pop()` instances are
  TTL-owned.
- Reduced motion (`prefers-reduced-motion: reduce`, read once and on change):
  every instance shows static at its anchor for its TTL, with no pop-in,
  float, or fade, and is released at once on despawn.
- Power cadence: stickers ride the stage tick. While a preset bubble is
  animating or any instance is fading, the stage requests frames (bounded by
  a TTL of at most 10 s), then returns to the idle cadence.
- Performance: steady-state frames allocate nothing (pooled sprites and
  scratch vectors); no file operation or network request happens per spawn,
  pop, or frame.

## Rig Studio preview

The Event Simulator (Mode D) has a manual `clip_mark` event: clip and mark
pickers are fed from the selected clip's compiled marks, including unsaved
drafts, and fire the `clip:mark` payload above. Spawns and pops render in the
Studio viewport through the same renderer. `laptop` pops land on the Studio
laptop while it is shown and fall back to `head#top` while the prop selector
hides it. The notification events `unread_mail`, `subagent_spawn`, and
`subagent_return` pop their cue only for a non-update preview (the built-in
engine or a legacy script, honoring `auto_cues: false`); an active `update`
preview skips it. The simulated `ctx` carries `notifications`. `clip_mark`
is also a valid `event` for `studio.tab.open` and `studio.sm.focus`. Playing a
clip with marks spawns its scripted accents; scrubbing across a mark does not.

The Mode D top controls also expose the **Layered Capture** button
(`data-sim-action="layered-capture"`, i18n key
`js.companion.rig_studio.author.sim.layered_capture`) beside Run/Stop. It shares
the capture controller's serial queue and busy-button synchronization. A click
runs deterministic layered replay with `layered_preset: "smoke"` in
`front_side` view at four evenly spaced timestamps `0`, `1.15`, `2.3`, and
`3.45` seconds (`SMOKE_LAYERED_TIMES_SEC`), with `hide_props: false` and the
30-second capture deadline. With Studio chat available it stages the layered
upload (`layered=1`, `layered_events`, and `layered_events_truncated` when true)
through the existing upload path and requires the server response to
acknowledge `layered: true`; otherwise it opens the local preview dialog,
reporting upload or acknowledgement errors. The preview shows the contact
sheet alongside an expandable/copyable pretty-printed JSON view of
`layered_events`, plus an explicit truncation notice when
`layered_events_truncated` is true. It never sends a chat turn or dispatches an
AI turn. See
[VRM rigging](companion-pet-rigging.md#layered-mode-d-replay-capture) for
layered input rules, event schema and bounds, isolation, and deadline or
degraded outcomes.

### Layered replay event and tile alignment

- Replay tiles render the state at each requested `times_sec`; the printed
tile label and `frame_times_s` show that timestamp rounded for display, while
timeline `t_sec` values keep exact simulation seconds. Match `layer`, `fade`,
`mark`, and `spawn` entries against tile labels rather than wall-clock time.
- The timeline covers the full effective horizon. When `layered_duration_sec`
extends past `max(times_sec)`, replay advances to the horizon after the last
tile and records later events with no matching tile. Custom inputs requested
between 50 ms grid ticks apply at the first tick at or after `at_sec`, and
non-grid horizon inputs flush in one final partial tick, so event `t_sec` is
the simulation instant when the replay observed the transition.
- `clip:mark` timeline entries (`clip`, `mark`, and optional `lane`) come from
the replay mark tap and are fed back as `clip:mark` events into the next
state-machine tick; marks fired at a sampled instant are part of that instant's
mixer timeline. Scrubbing still never fires marks.
- `spawn` entries record `spawn`/`despawn` from the actual renderer sprite
lifecycle, reconciled with mixer spawn commands and deduplicated: natural TTL
expiry, explicit despawn, owner changes, and budget eviction all appear at
their simulation timestamp with instance `id`, `seq`, and available `kind`,
`asset_id`, `anchor`, and `ttl_ms`. Use `(id, seq)` plus `t_sec` to check that a
sticker appears or disappears at the expected tile; reset, dispose, and hide
releases are omitted. `layer`/`fade` entries carry the replay mixer's
lane/clip transitions and weights.
