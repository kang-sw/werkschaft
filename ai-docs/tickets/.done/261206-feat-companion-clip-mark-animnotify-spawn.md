---
title: "컴패니언 Clip V2 AnimNotify(clip:mark) 기반 본·중점 앵커 2D 스티커 및 파티클 스폰"
blocked-by: 261206-feat-companion-animgraph-montage-declarative-mixer
related:
  261206-feat-companion-animgraph-montage-declarative-mixer: "prerequisite: its Phase 1 live `clip:mark` producer for `update` scripts, `MixerState.spawns[]` with `seq`, and layered per-layer clip keys; this ticket lands second and adapts to that seam (its Sequencing constraint and (2571))"
  261201-feat-ws-companion-clip-v2-schema-evaluator-porting: "Clip V2 `[\"mark\", name]` opcode and the `onMark` half-open edge-trigger contract this ticket consumes"
  261202-feat-ws-companion-sandbox-state-machine-and-optimize-skill: "sandboxed pack state-machine contract (events, intents, Worker budgets) this ticket extends additively"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 4fc82ed784bc341a
sage-review-design-reviewed: 4fc82ed784bc341a
completed: 2026-12-07
---

# Companion Clip V2 AnimNotify (`clip:mark`) bridge with bone/midpoint-anchored 2D stickers and particle spawns

## Background

Clip V2 already lets an author place named timeline markers (`["mark", name]`)
and the evaluator already fires them as edge-triggered callbacks during real
playback, but nothing downstream listens. The pack state machine therefore
cannot react to "the hand reaches the cup now" or "the clap lands now", and
packs have no way to show a small visual accent (a heart over the palm, a sweat
drop at the head, sparkles between both palms) tied to a clip moment.

The goal is an Unreal AnimNotify-style flow: a clip mark becomes a sandboxed
state-machine event, the script answers with a declarative spawn intent, and
the host (never the script) resolves a humanoid anchor and renders a
pack-declared 2D billboard sticker or a built-in particle preset there, with
strict caps and automatic cleanup.

Verified current state (at `5a9a78e61`; `git rev-parse --short=9 HEAD`):

- Marks validate, compile, and play: `cueForms` admits `["mark", 1, 1]` and the
  operand check requires a non-empty name
  (`agents-plugin-tool/frontend/src/lib/companion-clip-v2/validate.ts:38-41,191-225`);
  `compileClip` collects `{ tick, name }` into `CompiledClip.marks`
  (`compile.ts:79,165-191`); `emitMarks` fires the half-open `[prev, curr)`
  range across loop wraps and the release tail with a 256-per-frame budget
  (`clock.ts:53-94`); `evaluate` calls it only when `!options.scrub`
  (`playback.ts:24-25,143-163`). The callback receives the mark name only.
- The VRM stage already forwards `options.onClipMark` as the runtime's
  `onMark` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js#L347-L350`),
  but no production caller passes it, so live marks are dropped; the browser harness does pass it (`agents-plugin-tool/internal/wsdashboard/testdata/companion-clip-v2.browser.cjs#L104-L109`; `rg -n onClipMark agents-plugin-tool/internal/wsdashboard`).
- The SM contract has no clip event or spawn channel: `StateMachineEvent`,
  `EVENT_PAYLOAD_KEYS`, and `CompanionPropSpec`
  (`agents-plugin-tool/frontend/src/lib/companion-state-machine/types.ts#L57-L64; types.ts#L143-L179`);
  intent validation drops unknown top-level keys and unknown prop fields with
  a warning (`intent.ts:7,85-110,151`), so older hosts ignore a new intent
  field cleanly. `sanitizeEvent` admits only listed kinds and payload keys
  (`dto.ts#L270-L301`). Host calls run one at a time with `CALL_QUEUE_MAX = 32`
  and tick coalescing (`host.ts:12-13,56,499-513`).
- Anchor resolution already exists host-side: `anchor(name)` resolves
  `hand_l|r`, `palm_l|r` (palm frame), `shoulder_l|r`, humanoid bone names,
  `head#cheek|chin`, `camera`, and built-in prop anchors
  (`dashboard-companion-vrm-clip-rig.js#L104-L162`), exposed on the rig
  host object (`dashboard-companion-vrm-clip-rig.js#L302-L313`).
- Sandbox boundary: the script runs in a classic blob: Worker inside an
  opaque-origin `sandbox="allow-scripts"` iframe
  (`frontend/src/companion-state-machine-bridge.ts:3-24`) with network,
  timer, channel, and storage globals neutered
  (`worker-main.ts:3-15,28-36`); it never sees THREE, the DOM, or URLs.
- Pack ZIP filename filtering already admits top-level `.png`/`.webp` files, but preparation rejects any raster not referenced by a known manifest field (`agents-plugin-tool/internal/wsdashboard/companion_pack_zip.go#L400-L410`), and rejects nested
  directories other than the clip folders
  (`agents-plugin-tool/internal/wsdashboard/companion_pack_zip.go:307-331`).
  Rasters use `validCompanionRaster` and the 2 MiB `companionAssetCap`
  (`companion_pack_schema.go:28`, `companion_pack_store.go:24`), load into
  `pack.assets` through the manifest's `files` set
  (`companion_pack_vrm.go:59-104`), and are served by
  `GET /api/companion/packs/{id}/assets/{file}` (`companion_pack_routes.go:18,71-87`).
- Built-in notification reactions play full-body beats today:
  `subagent_dispatch` (`subagent.spawn`), `subagent_return`
  (`subagent.done`), and `mail_send` (`mail.send`) play `cup_hands` with a
  drone or mail prop flight, and `mailbox_bonk` (`mail.recv`) plays the
  mail bonk prop motion, all `pose: "stand"` at priority 54-57
  (`dashboard-companion-builtins.js#L74-L146`). The classic runner turns every registered entry
  into beats that occupy `playing` and clear `directed`
  (`dashboard-companion-scenarios.js`, `function fire`). The same four
  kinds also arrive from the 0-token Puppeteer SSE path as
  `brain_subagent_spawn|done` and `brain_mail_send|recv`
  (`dashboard-companion-reflex.js`, `BRAIN_SIGNAL_KINDS`). The daemon
  director reads only the scenario and fx IDs from this asset
  (`companion_director.go#L808-L838`, `companionBuiltins`), so scenario
  bodies can change without a director change.
- Laptop anchors: the clip rig resolves `desk#laptop` (the captured laptop
  rest) and `laptop#keyboard` (through `options.propPoint`, which is
  `getPropAnchorWorld`), and other `laptop#<x>` names fall to the laptop
  object's own transform (`dashboard-companion-vrm-clip-rig.js`,
  `function anchor`). `getPropAnchorWorld` knows only `keyboard` for the
  laptop (`dashboard-companion-vrm-props-math.js`); the lid-top offsets
  `lidTopOffsetY` / `lidTopOffsetZ` already exist there for bounds
  projection and already include `LID_TILT_RAD`
  (`dashboard-companion-vrm-props-math.js#L14-L22`); the laptop branch
  feeds `KEYBOARD_Y/Z` or `[0, 0, -0.02]` to `localToWorld` (`#L281-L295`).
  No anchor sits above the lid.

## Decisions

- **(2531) Phase scope (owner, 2026-12-06, `a`).** This ticket ships the
  `clip:mark` event bridge, declarative host-owned spawns of pack-declared
  2D billboard stickers (`.png`/`.webp`) anchored to a bone, socket, or
  midpoint, and built-in particle presets. Rejected for this ticket: custom
  3D `.glb` prop loading (deferred to a future follow-up ticket); script-side
  rendering access of any kind.
- **(2573) Laptop-top cues, body-less notification pops, and a reusable
  `pop` entry (owner, 2026-12-06, `a`, relayed by the lead).** The spawn
  renderer also ships:
  - a canonical `laptop#top` prop anchor, a point just above the laptop lid
    top, resolved beside `laptop#keyboard` and `desk#laptop`;
  - body-less popup cues for the 0-token built-in reactions to
    `mail.send`, `mail.recv`, `subagent.spawn`, and `subagent.done`: the
    four built-in scenarios stop playing body beats and pop a small icon
    cue at `laptop#top` instead, with zero body animation or posture
    interruption ((2575)-(2577)); `companion_puppeteer.go` stays untouched;
  - a standalone `pop({ id, at })` entry on the spawn module for the
    planned sibling `261206-feat-companion-body-asset-director-and-pop-command`
    (owner `(2572)=a` for that ticket), so it drives curated stickers and
    particles without duplicating renderer code.
- **(2532) Built-in presets (owner, 2026-12-06, `c`).** Fourteen built-in
  Canvas2D comic-bubble presets, all in `ctx.catalog.particles` and baked
  into the one preset atlas; a pack `stickers` entry with the same ID
  overrides a preset by name.
  - Group 1, four notification cues (body-less, at `laptop#top`, (2575)):
    `mail_sent` (`mail.send`), `mail_new` (`mail.recv`), `agent_spawn`
    (`subagent.spawn`), `agent_done` (`subagent.done`).
  - Group 2, ten emotion and accent presets: `sparkle`, `hearts`, `sweat`,
    `zzz`, `steam`, `confetti`, `exclaim` ("!"), `question` ("?"),
    `music_notes`, `anger_vein`.
  - Rejected: (a) the six accents plus `exclaim`/`question` only; (b) a
    minimal three.
- **(2585) Visual silhouette and motion (owner, 2026-12-06, `b`: S2 short
  curved sharp-pointed comic bubble).** Approved mockup:
  `ai-docs/assets/mockups/261206/companion-pop-stickers/index.html` (on
  `develop` since `819866e34`, tail shortened in `387c87150`; it supplies
  the 14 icon motifs and the motion reference, and the S2 tail geometry
  below supersedes its v1/v2 tail shapes).
  - Silhouette: a white circular bubble with a bold dark comic outline
    (`#15171C`) and a short concave-curved hook tail ending in a sharp
    miter tip (not blunt or rounded).
  - Canonical 128×128 tile, a two-pass seamless silhouette with no seam
    between circle and tail. Pass 1 (outer ink): `fillStyle` and
    `strokeStyle` `#15171C`, `lineWidth = 10` (about a 5 px visible rim),
    `lineJoin = "miter"`, `miterLimit = 10`; draw the circle
    `(cx = 58, cy = 56, r = 35)` plus the tail path
    `M 72 85 Q 84 90 96 93 Q 89 83 86 71 Z`. Pass 2 (inner white):
    `fillStyle = "#FFFFFF"`, fill the same circle and tail path. Pass 3
    (icon): centred at `(58, 56)`, bold `#15171C` stroke and crisp accent
    fills, motifs per the mockup.
  - Tail orientation: Group 1 cues sit up-left of `laptop#top` with the S2
    tail pointing down-right toward the laptop corner. Group 2 presets at
    `head#side` (screen-right of the head, per the mockup's "우측 배치") mirror the tail
    down-left toward the head; at `head#top` they use a bottom-centre tail
    (the S2 tail rotated about the circle centre to point straight down).
    Every other anchor (bones, props, midpoints, and a Group 1 cue on its
    `head#top` fallback) also uses the bottom-centre tail, with the bubble
    above the point.
  - Motion ("뿅 → 뿌웅"): an elastic pop-in over `0..200 ms` (scale
    `0 → 1.16 → 1.0`, spring overshoot), then a gentle `+Y` float and a
    smooth opacity fade across the TTL (default 1,200 ms for cues).
    Reduced motion follows (2533).
  - The mockup's Group 2 head bob is not part of this ticket: `pop()` and
    spawns never move the body (2578); body reactions belong to the
    director sibling.
- **(2586) Group 2 default anchor (owner, 2026-12-06, `a`).** A Group 2
  preset spawned without an anchor lands at `head#side`; a clip-mark spawn
  or a `pop()` call may name any other valid non-`camera` anchor (for
  example `head#top`). Group 1 cues stay fixed at `laptop#top` (up-left
  placement, down-right tail).
- **`head#top` and `head#side` anchors** (knock-on of (2578) and (2586)).
  The clip rig resolves them in its `head` branch beside `head#cheek|chin`,
  from the head bone position and the framing `bustSpan`: `head#top` lifts
  the point above the crown along world up; `head#side` shifts it to the
  head's screen-right along the camera's right axis (and slightly up), so it
  stays beside the head on screen whatever the head yaw. Both carry the
  head rotation; any `anchor()` consumer gains them.
- **(2533) Reduced motion (lead auto-confirmed, technical).** Under
  `prefers-reduced-motion: reduce` every spawn and pop (stickers, Group 2
  presets, Group 1 cues) shows static at its anchor for its TTL, with no
  pop-in, float, bob, or fade; the stage reads the media query once and on
  change. Rejected: suppressing all spawns (loses the clip's meaning and the
  notification signal); ignoring the preference (contradicts the scenery
  controller's existing `reducedMotion` handling,
  `agents-plugin-tool/frontend/src/companion-scene/controller.ts`).
- **(2575) Notification cue presets (lead auto-confirmed, announced).** The
  four Group 1 IDs above, each a (2585) bubble at `laptop#top` with the
  comic pop-in, `+Y` float, and fade, default TTL 1,200 ms. Citation:
  (2573) requires a popup cue for exactly these four kinds.
- **(2576) Cue entries (lead auto-confirmed, technical).** The four built-in
  scenarios become cue entries: a `pop: { id, at }` member and no body field
  (`pose`, `gesture`, `expression`, `gaze`, `stage`, `prop`, `fx`, `steps`).
  - The runner exposes a cue pass, `cue(event, now)`, that pops every
    matching entry with a `pop` member (cooldown and `when` as today) through
    an injected `onCue` hook and never touches `playing` or `directed`. The
    stage integration calls it on every arrival of the four kinds, before
    and independent of routing the event to the classic runner, a legacy
    script, or an `update` batch, so (2577) holds on every path. `fire()`
    arbitrates body beats over entries with body fields only, so no kind
    pops twice.
  - A directed cue-only scenario pops and takes no directed slot. The hook
    sits where the scenario is looked up, `C.directedCommand`
    (`dashboard-companion-stage-signals.js#L473-L488`), not in
    `runner.direct()`, which receives beats only. A directed command that
    pairs a cue scenario with body fields (for example `expression`) takes
    the directed slot and also pops. An entry with body fields and `pop` (a
    pack override) plays its beat through `fire()` and pops through the cue
    pass.
  - Retired: the four starter bodies and the `mail.recv` repeat-count branch
    in `fire()` (its `++playing.count` is the only read). The prop motions
    stay as director vocabulary.
  - Rejected: a `CompanionSpawn`-shaped member in the builtins JSON (no
    hidden-laptop fallback, verbose overrides); a zero-duration beat (still
    clears `directed` and preempts the playing beat).
- **(2577) Cues stay on under `update` scripts (owner, 2026-12-06, `a`).**
  The four Group 1 cues auto-fire by default on every path, including
  while a custom `update` script holds the stage. The prerequisite's (2535)
  bars competing body, expression, gaze, and beat mutations; these cues
  touch none of them (a pure host notification overlay).
  - Opt-out (T0): pack manifest `notifications: { auto_cues: false }`
    suppresses the cue pass for that pack whatever its script; the pack
    can then spawn its own `laptop#top` icon. A non-boolean value is
    ignored with a pack diagnostic (default `true`). The existing per-ID
    `scenarios.<id>.disabled: true` override still disables one cue, and a
    same-ID `stickers` entry restyles one.
  - Rejected: the draft's "no cue while an `update` script holds the
    stage"; an `update()` return flag (the prerequisite's `MixerState`
    carries exactly the (2535) fields).
- **(2578) `pop({ id, at?, ttlMs?, scale? })` (lead auto-confirmed,
  technical).**
  - `id`: the active pack's sticker ID first, then a built-in preset ID;
    anything else returns `null` and spawns nothing.
  - `at`: aliases `head` → `head#top`, `side` → `head#side`, `laptop` →
    `laptop#top`, or any non-`camera` anchor name the spawn intent admits.
    Omitted `at` takes the preset's default anchor: `laptop#top` for
    Group 1, `head#side` for Group 2 (2586), and `head#side` for a pack
    sticker. An unknown or unresolved `at`, including `laptop#top` while the
    laptop is hidden or absent, falls back to `head#top`.
  - Instance key `pop:<id>`: a repeat pop of the same ID replaces the live
    one, so a mail burst shows one fresh cue. `ttlMs` defaults per preset
    (1,200 ms for cues) and clamps like the spawn intent; `scale` clamps to
    `0.25..4`.
  - Pops share the instance table, caps, reduced-motion rule, and every
    cleanup hook except clip ownership: they are TTL-owned. No body,
    expression, gaze, or beat state is touched. The stage exposes `pop` as
    a one-line `rigApi` delegation into the spawn module; it returns the
    instance key or `null`.
  - Rejected: a separate director renderer (duplicates the instance
    system); requiring full anchor names (the director needs a small
    curated vocabulary).
- **(2579) Spawn ownership under the layered mixer (lead auto-confirmed,
  technical).** A script spawn is owned by the base layer's identity
  `(clip, section or range, seq)` when it arrives and despawns when that
  identity changes or the base clears; with no base clip (`base: null`, an
  omitted base, or a legacy intent with no playing clip) it is TTL-owned.
  The owner is the base in effect after the carrying `MixerState` or intent
  is applied, so a state that changes `base` and spawns in one step keeps its
  spawn. A step-level `spawn` fires when that step begins (the runner gains
  a step-start hook; `advance()` has none today), owned by the base at that
  moment. A directed Puppeteer beat shown over the script's base does not
  change ownership: it follows the script's declared base. Rejected: ownership by the layer whose mark triggered it (a spawn entry
  carries no originating mark); overlay ownership (a re-triggered one-shot
  overlay would cut its own spawn short).
- **Event shape.** Additive event
  `{ kind: "clip:mark", atMs, payload: { clip, mark, timeSec } }`, the shape
  the prerequisite's (2564) adopts. `clip` is the clip key of the mixer layer
  that emitted the mark (the base or an overlay; a nested `blend` instance
  reports its layer's key), per the prerequisite's layered-marks rule;
  `mark` is the mark name; `timeSec` is that layer's playhead in seconds at
  the emitting frame, rounded to the millisecond. `EVENT_PAYLOAD_KEYS["clip:mark"] = ["clip", "mark", "timeSec"]`
  with `FIELD_CHECKS`: `clip` and `mark` are timing-ID shaped strings of at
  most 64 characters, `timeSec` a finite number in `0..600`. A mark whose name
  fails the check is not forwarded (clip validation stays as is: it admits any
  non-empty name). Rejected: extending `onMark(name)` to carry the compiled
  tick, which would change the evaluator signature for a frame-granular gain
  no consumer needs.
- **Forwarding bounds.** The host forwards at most 4 `clip:mark` events per
  frame and 16 per second per stage; the excess is dropped and counted in the
  SM diagnostics. Scrub never fires marks (existing `playback.ts` rule), so
  Rig Studio scrubbing emits nothing. Rejected: coalescing marks, which loses
  mark identity.
- **One mark producer, two deliveries.** The prerequisite's Phase 1 owns the
  live `onClipMark` wiring, the bounds above, and delivery to `update`
  scripts in their batch. This ticket reuses that producer and adds
  delivery to legacy `onEvent` scripts as one `clip:mark` call per
  forwarded mark (2571); it adds no second `onClipMark` subscriber.
- **Spawn intent.** Additive intent field `spawn?: CompanionSpawn | CompanionSpawn[]`
  (at most 4 entries per intent; also allowed on an intent step):
  `{ id, kind: "sticker" | "particle", assetId, anchor?, offset?, scale?, ttlMs, action?: "spawn" | "despawn" }`.
  `kind: "particle"` names a built-in (2532) preset; the name is kept for
  the contract although every preset renders as one comic-bubble sprite.
  - `id`: timing-ID shaped instance key. A `spawn` with a live `id` replaces
    that instance; `despawn` removes it (only `id` is required then).
  - `assetId`: a manifest `stickers` key for `kind: "sticker"`, a built-in
    preset ID for `kind: "particle"`. Unknown IDs drop the entry with a warning.
  - `anchor`: a name the clip rig's `anchor()` resolves (humanoid bone name,
    `hand_l|r`, `palm_l|r`, `shoulder_l|r`, `head`, `head#cheek|chin`,
    `head#top`, `head#side`, `chest`, built-in prop anchors in the rig's
    `<prop>#<anchor>` form such as `smartphone#screen`, `laptop#keyboard`,
    `laptop#top`, `coffee#grip`), or `["midpoint", a, b]` with two
    such names. `camera` is refused. An anchor that does not resolve on the
    active VRM skips the instance with a warning. An omitted `anchor` takes
    the preset's default (`laptop#top` for Group 1, `head#side` for Group 2,
    (2586)); a sticker with no same-ID preset needs an `anchor`, else the
    entry drops with a warning.
  - `offset`: `[x, y, z]` metres in anchor-local space, each clamped to
    `±0.5`. `scale`: clamped to `0.25..4`. `ttlMs`: required for `spawn`,
    clamped to `100..10000`.
  - Validation follows the existing intent rule: a wrong type is a
    `Violation`; an invalid ID or unknown key drops that entry or field with a
    warning.
  - `update` scripts send the same entries as the prerequisite's
    `MixerState.spawns[]` (plus its required `seq`, fired once per
    `(id, seq)`). This ticket replaces that ticket's interim `id`/`seq`-only
    check with the full `CompanionSpawn` validator and hands both paths to
    one spawn seam.
- **`laptop#top` anchor.** `getPropAnchorWorld(…, "laptop", "top")` returns
  the lid-top centre lifted by a small clearance in laptop-group local
  space (the existing `lidTopOffsetY` / `lidTopOffsetZ` already include tilt and are not raw local inputs to `localToWorld`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-props-math.js#L14-L22,281-L295`), and the clip
  rig routes `laptop#top` through `options.propPoint` like
  `laptop#keyboard`, with the laptop's world rotation. Rig consumers that
  already take `<prop>#<anchor>` names (spawn, clip IK targets) gain it
  for free. The anchor does not resolve while the laptop object is absent
  or not visible (including the Rig Studio prop-selector mask,
  `dashboard-companion-rig-studio-stage.js#L339-L345`) or `isLaptopHidden()`
  is true (swap trough).
- **Host-owned lifecycle.** The host re-resolves each instance's anchor every
  frame (stickers and preset bubbles follow the anchor). Caps: 8 active
  stickers and 4 active preset instances per stage; overflow evicts the
  oldest instance of that kind. (The draft's 256-particle cap is gone:
  under (2532) and (2585) every preset is one sprite, not an emitter.) Each script instance has an owner clip under the
  layered mixer (ownership rule: (2579)); `pop()` instances are TTL-owned
  (2578). An instance despawns (fade ≤ 150 ms)
  at TTL, when its owner clip stops or is superseded, on pack change or pack
  revision refresh, on SM generation reload or fallback, on companion hide,
  and on stage dispose. Rejected: script-managed lifetimes without a TTL
  (an unbounded leak path for a sandboxed script).
- **Rendering.** Stickers render in the VRM scene as `THREE.Sprite`
  billboards with `sizeAttenuation`; manifest `layer: "scene"` (default) is
  depth-tested so a hand can occlude a held sticker, `layer: "overlay"`
  disables depth test and draws last (for "!"-style emotes over the head).
  Each built-in preset instance is one pooled `THREE.Sprite` drawn without
  depth test (like `layer: "overlay"`) so a bubble stays readable; its tile
  is baked lazily per (preset, tail orientation) by the (2585) Canvas2D
  passes into one cached `CanvasTexture` atlas (mirrored tails may reuse a
  tile through a UV flip); no image asset ships for presets. A same-ID pack
  sticker renders with its own manifest `layer`. Rejected: drawing spawns on the 2D FX overlay
  canvas, which cannot be occluded by the avatar and must re-project every
  frame through the overlay/breakout viewport math.
- **Allocation-free anchors and resolver seam.** `anchor()` allocates today
  (`transform()` returns fresh arrays, `dashboard-companion-vrm-clip-rig.js#L44-L49`;
  the live `propPoint` calls `getPropAnchorWorld` without an `outVec`,
  `dashboard-companion-vrm.js#L293`). The clip rig gains an out-parameter
  path, for example `anchorInto(name, outPos, outQuat)`, and `propPoint`
  passes a preallocated `outVec`; the spawn renderer uses only that path.
  The clip rig is private to `makeVrmRig` and created lazily once the Clip V2
  engine warms (`dashboard-companion-vrm.js#L194-L195,282-L288`), so the
  stage exposes a stable resolver to the spawn module through a one-line
  `rigApi` / options delegation; a spawn or pop before the engine warms, or
  after it fails, skips cleanly (`pop()` returns `null`). Coordinate the
  clip-rig edit with the prerequisite, which also edits it.
- **Renderer module.** The spawn renderer lives in a new
  `dashboard-companion-vrm-spawn.js` asset loaded beside the stage, keeping the
  shared playback modules (`dashboard-companion-vrm-ik.js` +
  `dashboard-companion-vrm-clip.js`) inside their 24 KiB budget and leaving
  `companion-vrm-runtime.mjs` byte-identical (manual: Runtime Playback).
- **Pack manifest `stickers` (additive, `ws-companion-vrm/v1`).** Map of at
  most 32 entries from sticker ID (`^[a-z][a-z0-9_]{0,31}$`, the
  `companionVrmKeyID` pattern) to
  `{ file, size_m?, pivot?, layer? }`: `file` is a plain top-level filename
  passing `validCompanionRaster` (`.png`/`.webp`), within the existing 2 MiB
  raster cap and at most 1024 px per side; `size_m` is the world height in
  metres, `0.01..0.5`, default `0.08`; `pivot` is `[u, v]` in `0..1`, default
  `[0.5, 0.5]`; `layer` is `"scene"` or `"overlay"`, default `"scene"`.
  Sticker files join the manifest `files` set so they load into `pack.assets`
  and are served by the existing asset route; no ZIP filename-filter change (top-level
  rasters pass the filter, but must join `pack.assets` to pass the reference check, `agents-plugin-tool/internal/wsdashboard/companion_pack_zip.go#L330-L331,400-L410`). A malformed entry or missing file drops that
  entry with a pack diagnostic and the pack still loads (forward-tolerant
  cosmetic parsing). Rig Studio writes preserve the member byte-for-byte, and
  export includes every referenced sticker file. Rejected: a `stickers/`
  subdirectory, which would need a ZIP nesting change for no capability gain.
- **Texture memory.** A sticker texture decodes lazily on its first spawn,
  is cached per pack revision, and is disposed on pack change or stage
  dispose.
- **Power cadence.** Stickers ride the existing stage tick. While any preset
  bubble is animating (pop-in, float, or fade) the stage requests frames
  (bounded by `ttlMs ≤ 10 s`), then
  returns to the idle cadence; a looping clip that never spawns keeps today's
  cadence.
- **Built-in engine.** The built-in engine ignores `clip:mark` (returns
  `null`); only pack scripts opt in.
- **Compatibility verdict: T1 at most, patch-allowed** (owner `(2518)`,
  `ai-docs/manuals/release-compatibility.md` Rule 1 owner exception, clone
  note `policy.cosmetic-avatar-max-t1`). Per surface:
  - Manifest `stickers`: an older daemon's validator binds only its known
    keys and skips unknown ones (row 18: `validateCompanionVRMManifest`,
    `companionObject.field` / `fields`), so the pack loads and shows no
    stickers: T1 (display-degraded). The v0.55.0 and v0.55.1 ZIP installers
    reject the unreferenced sticker rasters (`companion_pack_zip.go#L374-L377`
    at v0.55.0, `#L400-L404` at v0.55.1), so a ZIP install of a sticker pack
    is refused there and changes no stored data. That refused write would
    be T3 (row 14 precedent) without `(2518)`, which caps it at T1. A
    hand-placed pack directory still loads there without stickers (T1).
  - `spawn` intent field: an older intent validator drops unknown
    top-level keys with a warning (`intent.ts`, unknown-key branch): T1.
  - `clip:mark` to legacy scripts and the `ctx.catalog` additions: an older
    host never emits the event and lacks the members; a script must treat
    both as optional: T0 for the host, T1 for the script's missing accent.
  - `clip_mark` simulator event: the canonical simulator event list in the
    shipped Studio prompt (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`)
    and the `studio.tab.open` / `studio.sm.focus` `event` values ship in the
    same binary as the dashboard that handles them; an unknown event on an
    older dashboard is ignored or refused with no stored change: T0, T1 at
    most.
  - Manifest `notifications.auto_cues`: an older daemon ignores the
    unknown member, and older binaries have no cues to suppress: T0.
  - Built-in cue migration and `laptop#top`: the builtins asset is embedded
    in the same binary and the director reads only scenario IDs, which stay
    unchanged (T0). A pack overriding one of the four scenario IDs with a
    flat `durationMs` override keeps its own body beat
    (`dashboard-companion-scenarios.js`, flat-override rule); a pack patch
    that only adjusts fields of the old starter now merges onto the cue
    entry (T1, display change).
  - No surface touches daemon, MCP, session, worktree, or whiteboard stores;
    an unknown sticker, preset, or anchor skips that spawn.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- Compatibility: at most T1 per the Compatibility verdict decision; record
  its row in `ai-docs/manuals/release-compatibility.md`.
- Sequencing: implementation starts after
  `261206-feat-companion-animgraph-montage-declarative-mixer` lands
  (`blocked-by`). The worker builds on its `clip:mark` producer,
  `mixer-state.ts` spawn validation, and layered mixer instead of the
  single-root seams cited in Background; if a cited seam moved, follow the
  prerequisite's code, not this ticket's coordinates.
- The script gains no new capability beyond data: no THREE, DOM, URL, file
  name, or texture handle crosses into the Worker. `ctx.catalog` gains
  `stickers: string[]` (manifest IDs) and `particles: string[]` (built-in
  preset IDs) so scripts can pick valid IDs.
- `performance.md`: no per-frame allocation in the spawn renderer
  (preallocated pools and scratch vectors); zero file operations and zero
  network requests per spawn, pop, or frame tick; sticker textures fetched
  once per pack revision through the existing `?rev=` cached asset URL and
  built-in preset and cue textures baked once per stage onto a cached
  `CanvasTexture` atlas.
- Source size and line endings: every hand-written file stays strictly
  under 40,960 bytes and LF-only; never edit `.gitattributes`. New behavior
  goes into new modules (`dashboard-companion-vrm-spawn.js`, a new SM
  `spawn.ts` validator, new test files). Tight targets at `5a9a78e61`
  (bytes, headroom): `dashboard-companion-vrm.js` 39,272 / 1,688 (one-line
  `rigApi` delegations only), `companion_director.go` 39,311 / 1,649 (do
  not edit), `dashboard-companion-stage-signals.js` 36,811 / 4,149,
  `dashboard-companion-vrm-avatar.js` 35,139 / 5,821,
  `dashboard-companion-rig-studio-stage.js` 35,741 / 5,219,
  `dashboard-companion-vrm-props.js` 34,983 / 5,977,
  `dashboard-companion-state-machine.js` 33,422 / 7,538. Re-measure after
  the prerequisite lands.
- Shipped surface: the SM `reference.js` and `optimize-prompt.md` under
  `agents-plugin-tool/internal/wsdashboard/assets/companion/state-machine/`
  ship to agents; follow `ai-docs/manuals/shipped-surface-boundary.md` when
  documenting `clip:mark` and `spawn` there.
- Out of scope: custom `.glb` props (2531); agent `<<<ACTIONS>>>` or
  `studio.*` link access to spawns, and the director's `pop` command itself
  (the sibling ticket consumes `pop()`); a Rig Studio sticker-placement
  gizmo; editing the bundled `std:` clips to add marks; any change to
  `companion_puppeteer.go` or the director's scenario allowlist.

## Prior Decisions

- 1547d3240 (2026-12-06, commit): "261206-feat-companion-animgraph-montage-declarative-mixer" — bearing: constrains
- ec97100e2 (2026-12-06, commit): "T0 runtime-only optional capturePropRest callback falls back to captureProp for existing hosts; no store, protocol, or clip schema changes." — bearing: constrains
- ee7b52c54 (2026-12-04, commit): "Phase 1B of 261203-feat-companion-rig-studio-4pane-ai-workbench; preserve Phase 1A commit 45072bd9f9" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | SM TypeScript, VRM assets, Go pack validators, simulator and manuals |
| scope.surface | cross-module | CompanionSpawn, clip:mark, manifest stickers and stage pop cross Worker, host and pack boundaries |
| scope.new_public_symbol | yes | CompanionSpawn and stage pop() are new script/stage-facing contracts |
| scope.new_type_contract | yes | CompanionSpawn, catalog.stickers/particles and manifest stickers |
| scope.test_surface | new-files | Phases require new validator and renderer test files; existing testdata/companion-clip-v2.browser.cjs is reused |
| complexity.reuse_points | confirmed | Read clip-rig anchor(), propPoint/getPropAnchorWorld, intent validation and ZIP preparation; layered mixer reuse awaits prerequisite |
| complexity.side_effect_risk | moderate | Changes scenario arbitration and GPU instance lifetime, bounded to companion rendering |
| risk.correctness | high | Anchor coordinate frames, ownership, dedupe and cleanup interact across layered playback |
| risk.fit | high | Builds on the unlanded prerequisite mixer contract and must keep cues body-less on every script path |
| risk.test | high | Requires Worker, browser, Go import/export, simulator and allocation checks |
| risk.security_or_contract | moderate | Extends pack manifest and sandbox DTO allowlists with bounded data |

## Phases

### Phase 1: legacy `clip:mark` delivery and the `spawn` contract

Goal: a legacy `onEvent` pack script receives `clip:mark`, and both the
legacy `spawn` intent field and the prerequisite's `MixerState.spawns[]`
validate through one `CompanionSpawn` validator, with no rendering yet.

- Reuse the prerequisite's live `clip:mark` producer (bounds and per-layer
  clip keys already applied) and add delivery to legacy `onEvent` scripts
  as one call per forwarded mark (2571); add no second `onClipMark`
  subscriber. Confirm the prerequisite's event kind, payload keys, and
  field checks match the Event shape decision; add any missing check
  rather than a parallel one.
- Add `CompanionSpawn` and its validator in a new SM module (for example
  `companion-state-machine/spawn.ts`); wire it into `intent.ts` for the
  `spawn` intent and step field, and into `mixer-state.ts` in place of the
  interim `id`/`seq`-only check, keeping `(id, seq)` dedupe.
- Add `catalog.stickers` / `catalog.particles` to `buildContext` (stickers
  empty until Phase 2 parses the manifest; particles the 14 (2532)
  preset IDs).
- Validated spawns from both paths reach one stage-integration spawn seam
  as data and are logged in SM diagnostics; the renderer is a no-op stub
  until Phase 2.

Verification: `node --test` cases for the validator (each field, clamps,
4-entry cap, `despawn` with only `id`, unknown key dropped, `laptop#top`,
`head#top`, `head#side`, and `["midpoint", a, b]` accepted, `camera`
refused, an omitted `anchor` taking the (2586) preset default and dropping
for a sticker with no same-ID preset), the `intent.ts` and
`mixer-state.ts` integrations (a `spawns[]` entry fires once per
`(id, seq)` and reaches the seam with the full shape), `dto` cases for
`clip:mark` (accept, strip unknown payload keys, reject bad
`timeSec`/names), and a stage-integration test that a legacy script gets
one `clip:mark` call per forwarded mark, an `update` script gets them only
in its batch, and scrub forwards none. `npm --prefix
agents-plugin-tool/frontend run verify` passes.

### Result (a361de8a7) - 2026-12-07

Commits `e2b536868`, `e63f2a357`, `a361de8a7`.

- **Spawn contract.** New `companion-state-machine/spawn.ts` holds
  `validateSpawn`, `validateSpawns`, `SPAWN_PRESET_IDS` (the 14 (2532) IDs),
  `SPAWN_DEFAULT_ANCHORS` ((2586) defaults) and `SPAWN_ENTRIES_MAX = 4`, and is
  now the shared home of `Violation`.
  - `intent.ts` accepts `spawn` on the intent and on steps, as one object or
    an array, and normalizes it to an array. A spawn-only intent is valid.
  - `mixer-state.ts` validates `spawns[]` with the full validator plus `seq`.
    The 16-entry cap is unchanged.
  - `scriptCatalog` and `buildContext` expose `catalog.stickers` (manifest map
    keys) and `catalog.particles`.
  - `clip:mark` `timeSec` is bounded to `0..600` and rounded to the
    millisecond.
- **Legacy delivery.** The single live mark producer routes by contract.
  `update` scripts keep batch `queueEvent`. Legacy scripts get one
  `clip:mark` `onEvent` call per forwarded mark through `wrapRunner.deliverMark`,
  applied only while the attachment is live and not blocked. The built-in engine
  ignores marks.
- **Spawn seam.** New `dashboard-companion-vrm-spawn.js` provides
  `C.vrmSpawn.create(deps)` with the full public API as a bounded no-render
  stub. It adds an optional `deps.getOwner()` for mixer base ownership.
  - Its `vrm.js` one-line delegations are: spawn/pop/clearSpawns, frame after
    `renderClip`, reset on renderer dispose, dispose, the cadence check via
    `isClipOneShotActive`, and `propPoint` passing an out vector.
  - `clip-v2.js` routes the layered mixer's `onSpawn` to `setSpawnSink`, and
    explicit Studio callbacks keep precedence.
- **Ownership (2579).**
  - The legacy owner token is the injected rule-entry identity. It stays the
    same across timeline steps, is not affected by directed overlays, and
    becomes null when the intent ends or is superseded.
  - The mixer owner is `clip|section|startSec|endSec|seq`, cached by base
    identity.
  - Step-level spawns use the new runner `hooks.onStep(beat, record)`.
  - `stop()` and fallback call `clearSpawns("sm")`.
- **Size.** The speech-driver hosting moved into `dashboard-companion-vrm-speech.js`
  (`createHost`). `dashboard-companion-vrm.js` went from 40,997 B to 39,736 B,
  and `dashboard-companion-state-machine.js` is 39,458 B. All files are LF-only.
- **Verification.**
  - Passed: `npm --prefix agents-plugin-tool/frontend run verify`;
    `node agents-plugin-tool/frontend/build.mjs` and `--check`; the new
    `stage-spawn-integration.test.ts` (10/10).
  - Passed: `env -u WS_MCP_NAMESPACE go test ./internal/wsdashboard` (599 s) and
    `./cmd/ws-mcp` (244 s, after `scripts/generate-package-assets.py` created
    the gitignored inventory).
  - The classic `frontend-companion*.test.js` suite has 5 failures. All 5 are
    reproduced with the pre-Leaf-B asset bytes, so they predate this work:
    - the Brain Escape relay;
    - two OrbitControls tests that need `Vector.sub`;
    - the FX test with no `setTimeout` mock;
    - the `celebrate_done` `wave` expectation, which no longer matches the
      built-ins.
  - The optional Chromium `TestCompanionClipV2Browser` failed: the directed
    `wave` gesture never activated. The rig stayed healthy (no page errors).
    Phase 2 owns the investigation.

### Phase 2: anchors, renderer, `pop()`, and manifest `stickers`

Depends on Phase 1's spawn seam.

- Go: parse `stickers` in `validateCompanionVRMManifest` per the decision
  (lenient drop with diagnostic), add files to the `files` set, preserve the
  member on Studio writes, and include referenced files in export and the
  export-check. Go tests cover valid entries, each invalid field, the
  32-entry and 1024 px caps, a missing file, ZIP import/export round trip,
  and an older manifest without the member.
- Anchors: add the `laptop#top` branch to `getPropAnchorWorld` and route it
  through `options.propPoint` in the clip rig (the `laptop#top` decision);
  add `head#top` and `head#side` to the clip rig's `head` branch (their
  decision); add the allocation-free `anchorInto` path and the stage's
  resolver delegation (the Allocation-free anchors decision).
- Frontend: expose the manifest sticker IDs to `ctx.catalog.stickers`; add
  `dashboard-companion-vrm-spawn.js` with the instance table, caps,
  eviction, owner tracking per (2579), TTL and fade, per-frame anchor
  resolution through the allocation-free `anchorInto` path (never the
  allocating `anchor()`) plus the `["midpoint", a, b]` average into
  preallocated vectors (position average, rotation from the first anchor), sprite
  stickers with `layer`, the 14 (2532) presets drawn by the (2585) S2
  passes (ink, white, icon) into a lazily baked, cached atlas per (preset,
  tail orientation), the (2585) pop-in / float / fade motion, and the
  (2533) static rule.
- `pop()` per (2578), exposed on the stage through a one-line `rigApi`
  delegation in `dashboard-companion-vrm.js`.
- Cleanup hooks: owner clip stop or supersede, pack change and revision
  refresh, SM generation reload or fallback, companion hide, stage dispose.

Verification: unit tests on a stub rig for anchor and midpoint resolution,
`laptop#top` above the lid top (and unresolved while the laptop is hidden),
`head#top` above the crown and `head#side` on the head's screen-right under
head yaw, `laptop#top` unresolved while the laptop is invisible, an owner
taken after the carrying state applies (a base change plus spawn in one
state survives) and a step-level spawn firing at step start, the
bottom-centre tail for other anchors, a pop before engine warm-up returning
`null`, cap eviction order, owner cleanup per (2579), TTL expiry, the
pop-in scale curve (`0 → 1.16 → 1.0` within 200 ms) and fade, the static
reduced-motion branch, and dispose freeing every texture and geometry;
atlas tests that each of the 14 presets bakes once per tail orientation
and that the S2 tile uses the (2585) circle, tail path, `#15171C` ink, and
miter join; `pop()` tests for pack-sticker-first ID resolution, each alias,
the per-group default `at`, fallback to `head#top` for an unknown `at` and
a hidden laptop, `null` for an unknown ID, `pop:<id>`
replacement, and that a pop changes no beat, pose, expression, or gaze
state; a perf test that steady-state spawn frames allocate nothing (reused
pools) and that no `fetch` or asset load runs per spawn after the first
texture load. A browser check through the existing VRM test harness
(`testdata/companion-clip-v2.browser.cjs`, which passes `onClipMark`
through `C.makeVrmRig`) spawns a `palm_r` sticker and a
`["midpoint", "palm_l", "palm_r"]` `sparkle` on marks and asserts that
they follow their anchors, that `layer: "scene"` is depth-tested, and that
interrupting the clip cleans them up. Visual reference: the same harness
captures each of the 14 presets at its default anchor (Group 1 at
`laptop#top` with the down-right tail, Group 2 at `head#side` with the
down-left tail, plus one Group 2 preset at `head#top`) on a dark and a light
stage, and the capture sheet is compared side by side with the approved
mockup `ai-docs/assets/mockups/261206/companion-pop-stickers/index.html`
(silhouette, tail direction, icon motif, placement), recorded in the
Result. `go test ./internal/wsdashboard` and the frontend verify pass.

### Result (d0a28dc8e) - 2026-12-07

Commits `92440318b`, `cf5f98437`, `541747cde`, `d0a28dc8e`.

- **Go manifest `stickers`.** Parsed by the new `companion_vrm_stickers.go`.
  - It enforces the key pattern, `.png`/`.webp` top-level files, the 2 MiB and
    1024 px caps (checked from the header only), `size_m`/`pivot`/`layer`
    defaults, and the 32-entry cap.
  - Parsing is lenient: a bad entry drops with a pack diagnostic.
  - Sticker files join `files`/`pack.assets`.
  - The browser `pack.json` serves the normalized effective manifest. The raw
    `pack.manifest` member is preserved byte-for-byte on Studio writes and ZIP
    export, and export-check accepts the files.
  - `notifications.auto_cues` keeps booleans. An invalid value is dropped with
    a diagnostic, and absence means on.
- **Anchors.** The clip rig gains `anchorInto(name, outPos, outQuat)`, which
  writes into the caller's objects and returns false when unresolved.
  - `head#top` = head + 0.55·bustSpan up.
  - `head#side` = camera-right 0.48·bustSpan + 0.12·bustSpan up, carrying head
    rotation.
  - `laptop#top` = lid crown + 0.03 m clearance in laptop-local space, routed
    through `propPoint`. It is unresolved while the laptop is absent, has
    `visible=false` (the Studio selector mask), or `isLaptopHidden()` is true.
  - `getPropRestWorld` gained optional out params so `desk#laptop` allocates
    nothing. The `vrm.js` change is a one-line forward.
- **Renderer.** `dashboard-companion-vrm-spawn.js` (22,680 B) replaces the stub
  with the same API. The new `dashboard-companion-vrm-spawn-atlas.js`
  (11,258 B) holds the (2585) S2 tile and the 14 icon motifs.
  - Lifecycle: caps of 8 stickers and 4 presets with oldest-of-kind eviction,
    TTL with a ≤150 ms fade, and owner capture on the first frame per (2579).
  - Anchors resolve through `anchorInto` only. A midpoint uses the average
    position and the first anchor's rotation.
  - Sprites: stickers render with their `layer`. Presets use pooled sprites
    without depth test.
  - Atlas: one lazily baked atlas per (preset, tail). There is no UV-flip
    reuse, because a flip would mirror asymmetric icons.
  - Motion: pop-in 0→1.16→1.0 within 200 ms, float, and fade. Under reduced
    motion everything is static.
  - `pop()` follows (2578): pack sticker first, the aliases, `head#top`
    fallback, `pop:<id>` replacement, and null before warm-up or for an unknown
    ID.
  - Sticker textures load once per pack revision through `C.fetchPackAsset`.
  - Cleanup: `pause()` (companion hide) now clears with reason `"hide"`. A pack
    change rebuilds the rig, and a pack id/rev mismatch flushes the cache.
  - Power cadence: `animating()` stays true while a preset is alive or any
    instance is fading.
  - `vrm.js` is 39,769 B.
- **Browser.** The new `TestCompanionClipV2BrowserSpawn` passes:
  - a `palm_r` scene sticker follows the right hand and is depth-tested;
  - a `["midpoint","palm_l","palm_r"]` sparkle follows the palm midpoint and is
    not depth-tested;
  - both spawns are owner-despawned when the base swaps;
  - `pop()` returns `pop:sparkle` for a known ID and `null` for an unknown one;
  - a pop leaves the clip and pose unchanged.

  The old `TestCompanionClipV2Browser` failed on the directed `wave` because
  of harness drift. Packs now inherit the default `update` script, and
  `stage.js` replaces a gesture-only directed beat with `ruleBeat()`, which
  predates this ticket. The fix: its `activate()` opts into the built-in engine
  through `localStorage`, so that test covers the built-in directed path again.
- **Visual comparison.** The QA shots in `/tmp/261206-clip-mark-qa` are not
  committed.
  - compared `/tmp/261206-clip-mark-qa/capture-sheet-dark.png` vs
    `ai-docs/assets/mockups/261206/companion-pop-stickers/index.html`
    (`mockup.png`, side by side in `side-by-side.png`): match.
  - compared `capture-sheet-light.png` vs the same mockup: match.
  - The per-criterion results are:
    - Silhouette: the S2 white bubble, ink outline and short hooked tail match.
    - Tails: Group 1 at `laptop#top` points down-right, Group 2 at `head#side`
      points down-left, and `head#top` is centred.
    - Icons: all 14 motifs match.
    - Placement: Group 1 sits up-left of the lid top, Group 2 sits on the
      head's screen-right, and `head#top` sits above the crown.
  - Docked mode shows no clipping. Bleed mode was not captured.
- **Verification.**
  - Passed: `npm --prefix agents-plugin-tool/frontend run verify` (2305 tests,
    0 failures); `env -u WS_MCP_NAMESPACE go test ./internal/wsdashboard
    -timeout 20m` (697 s); the new spawn unit tests (17/17, including a
    120-frame zero-allocation check and one fetch per sticker).
  - The classic `frontend-companion*.test.js` suite: 514 of 519 pass, and the
    5 failures are the ones that predate this work.
  - The Chromium browser tests both pass without QA shots. With
    `WS_CLIP_V2_QA_SHOTS` set, the old harness's coffee-prop visibility
    assertion fails for vrm0, because the cup sits below the docked frame at
    1.2 s. This is QA-only and predates this ticket.

#### Edition (6e091604a) - 2026-12-07

The lite review raised two Important findings, fixed in `3c3f3044d` and
`6e091604a`.

- **Owner capture at arrival (2579).** The renderer now reads the owner
  identity once, when it accepts the spawn. It no longer waits for the first
  frame, and each frame only compares the current owner against the captured
  one. Two state applications before the first frame (A→null, A→B) now
  despawn the spawn instead of handing it to TTL or to B.
  - Rig Studio's mixer driver now runs `onState` before `mixer.setState`, so
    the owner is in place before the synchronous spawn emission.
  - The dashboard mixer, legacy intent, step-hook and Studio legacy paths were
    already in the right order.
- **ZIP sticker tolerance.** ZIP preparation now treats raster names declared
  by any `stickers` entry, including dropped ones, as referenced. Two such
  packs now import instead of being refused: one with invalid sticker metadata,
  one with a raster wider than 1024 px. The bad entry is dropped with a
  warning, and its bytes are not stored. An undeclared raster is still
  rejected.
- **Verification at `6e091604a`.**
  - Passed: `npm --prefix agents-plugin-tool/frontend run verify` (2310 pass,
    3 skipped); `node agents-plugin-tool/frontend/build.mjs --check` (37
    bundles).
  - Passed: the full `env -u WS_MCP_NAMESPACE go test ./internal/wsdashboard
    -count=1 -timeout 20m` (591 s).
  - Passed: `TestCompanionClipV2Browser` (103 s),
    `TestCompanionClipV2BrowserSpawn` (22 s) and
    `TestCompanionRigStudioSpawnBrowser` (19 s).
  - The classic suite: 519 of 524 pass, and the 5 failures predate this work.

### Phase 3: body-less built-in notification cues

Depends on Phase 2's `pop()`.

- `dashboard-companion-builtins.js`: replace the `subagent_dispatch`,
  `subagent_return`, `mail_send`, and `mailbox_bonk` bodies with cue
  entries per (2576), keeping their IDs, `on` kinds, and cooldowns and
  popping the (2575) icons at `at: "laptop"`; the text after `= ` stays
  strict JSON.
- `dashboard-companion-scenarios.js`: the `cue(event, now)` pass with the
  injected `onCue` hook and `fire()` limited to entries with body fields
  (2576); retire the `mail.recv` repeat-count branch. The directed cue rule
  goes in `C.directedCommand` (`dashboard-companion-stage-signals.js`).
  Rewrite the runner tests that assert the old bodies
  (`frontend-companion.test.js#L118-L137`).
- Stage wiring: the stage integration calls the cue pass on every arrival
  of the four kinds before routing the event, on every script path
  including an active `update` script (2577); `onCue` calls the stage
  `pop()`. The pack opt-out `notifications.auto_cues: false` skips the cue
  pass; read it from the pack manifest the way the stage reads
  `pack.manifest.scenarios`, and if the VRM manifest validator does not
  pass the member through, parse it there leniently (non-boolean ignored
  with a diagnostic). `companion_puppeteer.go` and the director's
  allowlist stay untouched.

Verification: runner tests that each of the four kinds pops its icon at
`laptop` and leaves `playing`, `directed`, and the current beat unchanged
(a playing `working_tatata` beat keeps running through a `mail.recv`
burst), that a directed cue-only scenario takes no directed slot while one
paired with body fields takes it and pops, that
cooldowns hold, and that a pack flat override of `mail_send` with
`durationMs` still plays its body beat; a stage-integration test of the
(2577) gating (one pop per arrival with no script, a legacy script whether
or not its intent is null, and an active `update` script, whose batch
still receives the event and whose `MixerState` is untouched; none with
`notifications.auto_cues: false`; one cue disabled by
`scenarios.mail_send.disabled: true`); a Go test that
`companionBuiltins` still parses and lists the same scenario IDs; and a
browser check that an SSE `brain_mail_recv` pops `mail_new` above the lid
with no pose change.

### Result (9aa50610c) - 2026-12-07

Commits `ee9026b4d`, `9aa50610c`.

- **Built-ins.** `subagent_dispatch`, `subagent_return`, `mail_send` and
  `mailbox_bonk` are now body-less cue entries per (2576). They keep their IDs,
  `on` kinds and cooldowns, and pop the (2575) icons at `laptop`. The shipped
  SM `reference.js` mirrors them, as its parity tests require.
- **Runner.** `fire()` considers only entries with body fields. `durationMs`
  and `spawn` count as body, so a flat pack override like `mail_send` with
  `durationMs` keeps its body beat.
  - `cue(event, now, state, onCue)` has its own `cueStarts` and history, so a
    cue's cooldown never blocks `fire()` and vice versa.
  - The `mail.recv` repeat-count branch is retired.
  - `C.directedCommand` lives in `dashboard-companion-scenarios.js`, not
    `stage-signals` as the ticket says. A cue-only directed scenario returns a
    pop with zero beats and takes no directed slot; one with body fields takes
    the slot and also pops.
  - The TypeScript built-in engine skips body-less entries.
- **Stage wiring (2577).** The cue pass runs in `stage-signals` `fire()` before
  `S.runner.fire`, and `onCue` calls `S.rig.pop`. Every arrival of the four
  kinds passes there on every script path:
  - no script;
  - a legacy script, whether its intent is null (falls through) or not
    (injects after the cue);
  - an `update` script, which queues the event and returns after the cue,
    without mutating `MixerState`.

  `notifications.auto_cues: false` skips the pass, and
  `scenarios.<id>.disabled` removes that cue. `stage.js`,
  `state-machine.js`, the director and the puppeteer are untouched.
- **Tests.** The old-body runner tests moved to `frontend-companion-cues.test.js`.
  The pre-existing oversized `frontend-companion.test.js` only shrank, from
  68,721 B to 67,484 B.
  - The new `stage-cue-integration.test.ts` covers the (2577) gating.
  - Parity tests now list the exact expectations instead of loose floors: 18
    body events, plus 9 host pops from 12 cue arrivals, where 3 repeats fall
    inside the 500 ms cooldown.
  - The Go `companion_cue_builtins_test.go` checks that the built-in scenario
    IDs are unchanged.
  - The browser spawn harness checks that a real SSE `brain_mail_recv` pops
    `mail_new` at a resolved `laptop#top` above the lid, with the pose and clip
    layers unchanged.
- **Verification.**
  - Passed: `npm --prefix agents-plugin-tool/frontend run verify` (2306 pass,
    3 skipped); `node agents-plugin-tool/frontend/build.mjs --check`.
  - Passed: both `TestCompanionClipV2Browser` and
    `TestCompanionClipV2BrowserSpawn` (126 s). One earlier run hit an
    intermittent vrm1 coffee timeout in the old harness; it did not recur.
  - Passed: `env -u WS_MCP_NAMESPACE go test ./internal/wsdashboard -timeout
    20m` (606 s), with `PATH` selecting Homebrew Python 3.15. One launcher test
    fails under the old system Python; that is an environment issue outside
    this ticket.
  - The classic `frontend-companion*.test.js` suite: 516 of 521 pass, and the
    5 failures are the ones that predate this work.

### Phase 4: Rig Studio simulator, Clip V2 preview, and docs

Depends on Phase 2's renderer.

- Rig Studio Mode D adds a manual `clip_mark` simulator event (clip and mark
  pickers fed from the selected clip's compiled marks) beside the
  prerequisite's mixer-playback mark queuing (2570), and shows resulting
  spawns and pops in the Studio viewport through the same renderer. Studio
  has a laptop prop (`dashboard-companion-rig-studio-stage.js#L195`), so
  `laptop` pops land on it while it is shown and fall back to `head#top`
  while the prop selector hides it. The simulator's notification events
  (`unread_mail`, `subagent_spawn`, `subagent_return`) run the cue pass, so
  authors preview the cues.
- Add `clip_mark` to the canonical simulator event IDs, including the
  shipped list in `agents-plugin-tool/cmd/ws-mcp/companion_studio.go`
  (a shipped-surface edit), and accept it in `studio.tab.open` /
  `studio.sm.focus` `event` parameters.
- Docs: update `ai-docs/manuals/companion-pet-rigging.md` (manifest
  `stickers` row, `notifications.auto_cues`, `clip:mark` and `spawn`
  contract, `laptop#top` / `head#top` / `head#side`, the 14 presets and
  cues with the S2 look, `pop()`, caps, lifecycle, simulator event), the
  shipped SM
  `reference.js` and `optimize-prompt.md` (per
  `shipped-surface-boundary.md`), and the release-compatibility row
  carrying the Compatibility verdict with its source citations.

Verification: Studio tests for the simulator event and spawn rendering,
`laptop` pops on the shown and the hidden Studio laptop, cue pops from the
simulator notification events,
the Studio bundle staying within its 360 KiB gz budget, and a headless
Studio check that playing a clip with marks spawns the scripted sticker
while scrubbing across the mark does not. Every touched file is under
40,960 bytes and LF-only; `go test ./internal/wsdashboard -run
"TestCompanionRigStudio|TestRigStudio"` and the frontend verify pass.

### Result (49f96714f) - 2026-12-07

Commits `bf6d43d6f` (Studio), `49f96714f` (docs).

- **Studio renderer.** Rig Studio hosts the same `C.vrmSpawn` renderer as the
  dashboard, fed with Studio's Three, scene, camera, pack, owner and
  `clipPreview.anchorInto`.
  - It frames after pose evaluation in the existing stage rAF, resets on model
    load and on SM reload, stop or fallback, and disposes with the stage.
  - Prop anchor and rest adapters now forward their optional output objects.
  - The renderer gained an additive `active()` query. Static stickers and
    reduced-motion pops still need TTL frames while `animating()` is false.
- **`clip_mark` simulator.** The new `sm-clip-mark-controls.ts` adds a Mode D
  row with clip and mark pickers fed from compiled root marks, including
  unsaved drafts. The selected clip is the default, and cold loads leave the
  editor selection and playhead alone.
  - Firing delivers one `clip:mark` with the compiled `timeSec`, to legacy
    `onEvent` or to the `update` event batch.
  - Playback marks keep their bounds; scrubbing stays silent.
  - Legacy top-level and step spawns, and validated mixer spawns, reach the
    shared renderer through `sm-spawn-preview.ts`.
  - The simulator notification events run the shared `scenarioRunner.cue`
    whatever the script contract. They respect `notifications.auto_cues:
    false` and scenario overrides.
  - The canonical `clip_mark` preset, the shipped `cmd/ws-mcp` list and the
    `studio.tab.open` / `studio.sm.focus` validators already accepted
    `clip_mark`. They are verified unchanged, so `cmd/ws-mcp` has no edit.
- **Docs.** The detailed contract went to a new sibling manual,
  `ai-docs/manuals/companion-spawn-stickers.md`, because
  `companion-pet-rigging.md` had only about 7 KB of headroom.
  - Its sections: `clip:mark`, `spawn` and `MixerState.spawns[]`, anchors, the
    14 presets, cues, manifest `stickers`, `pop()`, caps and lifecycle, and the
    Studio preview.
  - The rigging manual gained `stickers` and `notifications` manifest rows,
    `clip_mark` in the simulator list, and links to the sibling manual. Its
    stale wording that spawns only log until a renderer exists was replaced.
  - The shipped SM `optimize-prompt.md` gained the spawn types, the catalog
    members, the `clip:mark` union member and paragraphs on spawn, delivery and
    cues. `reference.js` gained comments only.
  - `release-compatibility.md` row 42 carries the T1 verdict with source
    citations, per (2518) and `policy.cosmetic-avatar-max-t1`. The
    `companion-spawn-stickers.md` `summary:` frontmatter feeds the generated
    manual index, so `AGENTS.md` has no edit.
- **Size decision.** Every authored file is LF-only and under 40,960 B except
  `release-compatibility.md`. That shared compatibility ledger was already
  85,948 B on the base; the required row 42 adds about 3.6 KB.
- **Verification.**
  - Passed: `npm --prefix agents-plugin-tool/frontend run verify` (2310 pass,
    3 skipped); `node agents-plugin-tool/frontend/build.mjs --check`.
  - Passed: the new Studio TS tests (4/4) and the focused runtime and
    integration tests (26/26).
  - Passed: the new `TestCompanionRigStudioSpawnBrowser`, initially and on two
    contextual reruns. It covers compiled pickers, one mark firing one visible
    pack sticker, playback spawning while scrubbing stays silent, the shown and
    hidden laptop with its `head#top` fallback, three notification cue pops,
    and reduced-motion TTL.
  - Passed: the full `env -u WS_MCP_NAMESPACE go test ./internal/wsdashboard
    -count=1 -timeout 20m` (688 s).
  - Studio bundle budget: gzip 259,720 / 368,640 B; shared playback 24,360 /
    24,576 B.
  - The broad Studio browser run has four failures that reproduce exactly on a
    clean `fc73e30be` base archive: 4Pane Q5 conflict inline, live `wave_qa`
    timeout, Markup upload failure, and Quad slot saved pose. One new spawn
    test timeout in that broad run did not recur.
  - The classic suite: 516 of 521 pass, and the 5 failures predate this work.
