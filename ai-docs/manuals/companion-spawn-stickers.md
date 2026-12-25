---
summary: Companion clip:mark events, spawns, manifest stickers, comic-bubble cues, Rig Studio preview
---

# Companion Clip Marks, Spawns, Stickers and Cues

Detail contract for the cosmetic accent layer of `ws-companion-vrm/v1` packs. Pack/Studio overview: [VRM rigging](companion-pet-rigging.md). Data-only for scripts: host resolves anchors and renders; no THREE object, DOM node, URL, file name, or texture reaches the Worker. Release tier: matching row in [release compatibility](release-compatibility.md) (T1 max, cosmetic).

## `clip:mark` event

Clip V2 `["mark", name]` cue → `{ kind: "clip:mark", atMs, payload: { clip, mark, timeSec } }`.

- `clip` = clip key of the emitting mixer layer (base or overlay); `mark` = mark name; `timeSec` = layer playhead, ms-rounded, `0..600`. `clip`/`mark` are timing IDs ≤64 chars; a failing name is not forwarded.
- Bounds per stage: ≤4 forwarded/frame, ≤16/s; excess dropped and counted in SM diagnostics. Scrubbing never fires marks (Studio scrubbing emits nothing).
- Delivery: `update` scripts get it in the event batch; legacy scripts get one `onEvent` per mark. Built-in engine ignores it (`null`). Older hosts never emit it → scripts treat as optional.

## `spawn` intent field and `MixerState.spawns[]`

Legacy intents/intent steps: `spawn?: CompanionSpawn | CompanionSpawn[]` (≤4; spawn-only intent valid). `update` scripts return `MixerState.spawns[]` (≤16) with required `seq`; each `(id, seq)` fires once. One shared validator: `frontend/src/lib/companion-state-machine/spawn.ts`.

`CompanionSpawn`: `{ id, kind, assetId, anchor?, offset?, scale?, ttlMs, action? }`.

| Field | Rule |
|---|---|
| `id` | Timing-ID instance key; a `spawn` with a live `id` replaces it. |
| `action` | `"spawn"` (default) or `"despawn"` (needs only `id`). |
| `kind` | `"sticker"` or `"particle"`; omitted with a preset `assetId` → `particle`. Every preset renders as one comic-bubble sprite. |
| `assetId` | Manifest `stickers` key (`sticker`) or built-in preset ID (`particle`). Unknown → entry dropped with warning. |
| `anchor` | Anchor name or `["midpoint", a, b]`. Omitted → preset default; a sticker with no same-ID preset needs one or entry drops. |
| `offset` | `[x, y, z]` metres, anchor-local, each clamped `±0.5`. |
| `scale` | Clamped `0.25..4`; default `0.75` for Group 1 `particle` presets, else `1`. |
| `ttlMs` | Required for `spawn`; clamped `100..10000`. |

Wrong field type = `Violation` (intent/state rejected); invalid ID, unknown action, or unknown key drops that entry/field with warning. `ctx.catalog.stickers` (manifest IDs) and `ctx.catalog.particles` (14 preset IDs) list valid `assetId`s; both optional on older hosts.

## Anchors

Resolved by host via the clip rig's allocation-free `anchorInto`. Names: humanoid bone names, `hand_l|r`, `palm_l|r`, `shoulder_l|r`, `head`, `head#cheek|chin`, `chest`, props `<prop>#<anchor>` (`smartphone#screen`, alias `phone#screen`, `laptop#keyboard`, `coffee#grip`), plus:

- `laptop#top`: lid top-left at laptop-local `(-0.48, 0.346, 0.013)` (includes 0.03 m clearance), via `propPoint`. Unresolved while laptop absent, not visible (incl. Studio prop-selector mask), or in swap trough.
- `head#top`: head position + `0.55 * bustSpan` along world up.
- `head#side`: `0.48 * bustSpan` along camera right + `0.12 * bustSpan` up, carrying head rotation.
- `desk#laptop`: laptop prop's rest-world transform (canonical rest-world from prop staging when available, else laptop object's rest/world transform), not the live lid point of `laptop#top`.
- `desk#spot`, `desk#surface`: framing-derived points in front of the companion on the desk plane, offset from chest by `bustSpan` (and framing centre when supplied). `desk#spot` has tilted rotation; `desk#surface` identity.
- `phone#screen`: alias of `smartphone#screen` (screen point offset slightly along local `+Z`).
- `camera`: refused. Spawn validator refuses `camera` and every `camera#*` (part before `#` must not be `camera`); renderer helper rejects only literal `camera`. Scripts must not rely on `camera#*` surviving validated spawns.

`["midpoint", a, b]` = average position, first anchor's rotation. Unresolved anchor skips that instance with warning (a spawn before clip engine warm-up skips too).

## Built-in presets

14 presets, Canvas2D comic bubbles baked lazily into one cached atlas per (preset, tail); no image asset ships. A pack sticker with the same ID overrides the preset and renders with its own manifest `layer`.

| Group | IDs | Default anchor |
|---|---|---|
| 1, notification cues | `mail_sent`, `mail_new`, `agent_spawn`, `agent_done` | `laptop#top` |
| 2, emotion/accent | `sparkle`, `hearts`, `sweat`, `zzz`, `steam`, `confetti`, `exclaim`, `question`, `music_notes`, `anger_vein` | `head#side` |

- Look (S2): white circular bubble, bold `#15171C` outline, short concave hook tail with sharp miter tip, 128x128 tile. Tail: Group 1 at `laptop#top` down-right; Group 2 at `head#side` down-left; every other anchor, any midpoint, and a cue's `head#top` fallback bottom-centre. No depth test.
- Motion: elastic pop-in 200 ms (scale `0 -> 1.16 -> 1.0`), gentle upward float, smooth opacity fade across TTL. Pops never move the body.
- Scale: Group 1 defaults `0.75` (including vertical float lift); Group 2 `1`. Explicit `scale` on `pop()` wins. `MixerState.spawns` and `pop()` share the default, so a Group 1 spawn without `scale` renders like a pop. Only `kind: "particle"` Group 1 presets take `0.75`; a pack sticker (`kind: "sticker"`) defaults `1` even on an ID collision.
- Default pack sleep emits `zzz` spawn (`id: "sleep_zzz"`, `ttlMs` 2,400, on entry and every 3,000 ms), despawned on waking.

## Notification cues

Default conductor emits the four Group 1 cues as `MixerState.spawns` particles at `laptop#top`, `ttlMs` 1,200, no body/posture/expression/gaze/beat change: `mail_new` on `mail:received`, `mail_sent` on `mail:sent`, `agent_spawn`/`agent_done` on rise/fall of `runningSubagents` in `lead:tool_activity`. Pack scripts own their cues; host runs no cue pass under `update`. Built-in scenarios `mail_send`, `mailbox_bonk`, `subagent_dispatch`, `subagent_return` remain body-less cue entries (a `pop` member) a directed command can name.

- Opt-outs via `ctx.notifications: { autoCues, disabled }`. Manifest `notifications: { auto_cues: false }` sets `autoCues` false (pack spawns own icon); `auto_cues` boolean, default `true`, other type ignored with pack diagnostic. `scenarios.<id>.disabled: true` adds that cue's preset ID to `disabled`. Default pack skips a cue when `autoCues` false or ID listed; a same-ID `stickers` entry restyles it.
- Mixer spawn despawns at TTL or when base layer changes; `pop()` lives full TTL.
- A pack override of a cue scenario with body fields (`pose`, `gesture`, `durationMs`, `steps`, `spawn`, ...) plays its body beat when a directed command names it. A cue-only directed scenario pops and takes no directed slot.

## Manifest `stickers`

`pack.json` member `stickers`: map ≤32 entries, ID `^[a-z][a-z0-9_]{0,31}$` → `{ file, size_m?, pivot?, layer? }`.

| Field | Rule |
|---|---|
| `file` | Plain top-level `.png`/`.webp` filename (`validCompanionRaster`), ≤2 MiB and ≤1024 px per side (header only). |
| `size_m` | World height m, `0.01..0.5`, default `0.08`. |
| `pivot` | `[u, v]` in `0..1`, default `[0.5, 0.5]`. |
| `layer` | `"scene"` (default; depth-tested, hand can occlude) or `"overlay"` (no depth test, drawn last). |

Lenient parsing (`wsdashboard/companion_vrm_stickers.go`): malformed entry, bad key, over-cap entry, or missing file drops that entry with pack diagnostic; pack still loads. Sticker files join manifest `files` → `pack.assets`, served by the existing asset route; browser `pack.json` shows normalized effective manifest. Studio writes preserve the raw member byte-for-byte; ZIP export and export-check include referenced files. Textures decode lazily on first spawn, cached per pack revision, disposed on pack change or stage dispose.

## `pop()`

Stage exposes `pop({ id, at?, ttlMs?, scale? })` (cues and host code; scripts cannot call).

- `id`: active pack's sticker ID first, then built-in preset ID; else returns `null`, spawns nothing.
- `at`: aliases `head` → `head#top`, `side` → `head#side`, `laptop` → `laptop#top`, or any non-`camera` anchor. Omitted → preset default (`laptop#top` Group 1; `head#side` Group 2 and pack stickers). Unknown/unresolved `at` (incl. `laptop#top` with laptop hidden) falls back to `head#top`.
- `ttlMs` default 1,200 for cues, 2,000 otherwise, clamped like a spawn; `scale` clamped `0.25..4`, default `0.75` Group 1 cues else `1`.
- Returns instance key `pop:<id>` (repeat pop of same ID replaces live one) or `null` (unknown ID, or before clip engine warm-up).

## Caps and lifecycle

- Caps per stage: 8 active stickers, 4 active preset instances; overflow evicts oldest of that kind.
- Re-anchored every frame. Despawn fades ≤150 ms. Instances end at TTL, when owner stops/is superseded, on pack change or revision refresh, SM reload or fallback, companion hide (hidden stage drops instead of fading), stage dispose.
- Owner rule: a script spawn belongs to the identity of the script's declared base (`clip`, section or range, `seq`) in effect after the carrying state/intent applies; despawns when that identity changes or base clears. No base → TTL-owned. Step-level `spawn` fires when the step begins. Directed beats do not change ownership. `pop()` instances are TTL-owned.
- Reduced motion (`prefers-reduced-motion: reduce`, read once and on change): static at anchor for TTL, no pop-in/float/fade, released at once on despawn.
- Power: stickers ride the stage tick; while a preset bubble animates or any instance fades, stage requests frames (bounded by TTL ≤10 s), then returns to idle cadence.
- Performance: steady-state frames allocate nothing (pooled sprites, scratch vectors); no file operation or network request per spawn, pop, or frame.

## Rig Studio preview

Event Simulator (Mode D) has a manual `clip_mark` event: clip/mark pickers fed from the selected clip's compiled marks (incl. unsaved drafts), firing the `clip:mark` payload above. Spawns and pops render in the Studio viewport via the same renderer. `laptop` pops land on the Studio laptop while shown, fall back to `head#top` while the prop selector hides it. Events `unread_mail`, `subagent_spawn`, `subagent_return` pop their cue only for a non-update preview (built-in engine or legacy script, honoring `auto_cues: false`); an active `update` preview skips it. Simulated `ctx` carries `notifications`. `clip_mark` is also a valid `event` for `studio.tab.open` and `studio.sm.focus`. Playing a clip with marks spawns its accents; scrubbing across a mark does not.

Mode D top controls include **Layered Capture** beside Run/Stop. Shares the capture queue and busy-button state; runs the `smoke` preset in `front_side` view at `0`, `1.15`, `2.3`, `3.45` s, props shown, 30-second deadline. Never sends or dispatches a chat turn. With Studio chat available it stages the layered upload and requires the response to acknowledge `layered: true`. Only this manual button falls back to local preview, and only when chat is unavailable or upload fails before the deadline. Agent-triggered captures never open this preview. Preview shows contact sheet, expandable/copyable `layered_events` JSON, and a truncation notice when `layered_events_truncated` is true. Input rules, event fields, limits, isolation, deadlines: [VRM rigging](companion-pet-rigging.md#layered-mode-d-replay-capture).

### Layered replay events and tiles

- Tiles show state at each requested `times_sec`. Tile labels and `frame_times_s` round for display; event `t_sec` keeps exact simulation seconds → compare events with tile labels, not wall-clock.
- Timeline covers the effective horizon: when `layered_duration_sec` exceeds the last requested time, replay continues past the last tile and records later events with no matching tile.
- Inputs apply at the first 50 ms tick at/after `at_sec`; inputs pending at a non-grid horizon flush in one final partial tick. `t_sec` = simulation instant when replay observed the transition.
- `clip:mark` events are recorded and fed into the next SM tick, so marks at a sampled instant belong to that instant. Scrubbing still never fires marks.
- `spawn` entries come from actual sprite lifecycles reconciled with mixer commands, deduplicated: natural TTL expiry, explicit despawn, owner change, budget eviction. Match `(id, seq)` and `t_sec` to see appear/disappear at a tile. Reset, dispose, hide releases omitted. `layer` and `fade` entries carry mixer lane and clip transitions and weights.
