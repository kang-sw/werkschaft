---
title: "컴패니언 Clip V2 AnimNotify(clip:mark) 기반 본·중점 앵커 2D 스티커 및 파티클 스폰"
related:
  261201-feat-ws-companion-clip-v2-schema-evaluator-porting: "Clip V2 `[\"mark\", name]` opcode and the `onMark` half-open edge-trigger contract this ticket consumes"
  261202-feat-ws-companion-sandbox-state-machine-and-optimize-skill: "sandboxed pack state-machine contract (events, intents, Worker budgets) this ticket extends additively"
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

Verified current state (at `e0787bd9f`):

- Marks validate, compile, and play: `cueForms` admits `["mark", 1, 1]` and the
  operand check requires a non-empty name
  (`agents-plugin-tool/frontend/src/lib/companion-clip-v2/validate.ts:38-41,191-225`);
  `compileClip` collects `{ tick, name }` into `CompiledClip.marks`
  (`compile.ts:79,165-191`); `emitMarks` fires the half-open `[prev, curr)`
  range across loop wraps and the release tail with a 256-per-frame budget
  (`clock.ts:53-94`); `evaluate` calls it only when `!options.scrub`
  (`playback.ts:24-25,143-163`). The callback receives the mark name only.
- The VRM stage already forwards `options.onClipMark` as the runtime's
  `onMark` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js:347-359`),
  but no caller passes it, so marks are dropped.
- The SM contract has no clip event or spawn channel: `StateMachineEvent`,
  `EVENT_PAYLOAD_KEYS`, and `CompanionPropSpec`
  (`agents-plugin-tool/frontend/src/lib/companion-state-machine/types.ts:19-31,108-138`);
  intent validation drops unknown top-level keys and unknown prop fields with
  a warning (`intent.ts:7,85-110,151`), so older hosts ignore a new intent
  field cleanly. `sanitizeEvent` admits only listed kinds and payload keys
  (`dto.ts:228-240`). Host calls run one at a time with `CALL_QUEUE_MAX = 32`
  and tick coalescing (`host.ts:12-13,56,499-513`).
- Anchor resolution already exists host-side: `anchor(name)` resolves
  `hand_l|r`, `palm_l|r` (palm frame), `shoulder_l|r`, humanoid bone names,
  `head#cheek|chin`, `camera`, and built-in prop anchors
  (`dashboard-companion-vrm-clip-rig.js:68-92,121-161`), exposed on the rig
  host object (`:291-302`).
- Sandbox boundary: the script runs in a classic blob: Worker inside an
  opaque-origin `sandbox="allow-scripts"` iframe
  (`agents-plugin-tool/frontend/src/companion-state-machine-bridge.ts:3-24`),
  with network, timer, channel, and storage globals neutered before the pack
  script loads (`lib/companion-state-machine/worker-main.ts:3-15,28-36`). The
  script never sees THREE, the DOM, or URLs.
- Pack ZIPs already admit top-level `.png`/`.webp` files and reject nested
  directories other than the clip folders
  (`agents-plugin-tool/internal/wsdashboard/companion_pack_zip.go:307-331`).
  Rasters use `validCompanionRaster` and the 2 MiB `companionAssetCap`
  (`companion_pack_schema.go:28`, `companion_pack_store.go:24`), load into
  `pack.assets` through the manifest's `files` set
  (`companion_pack_vrm.go:59-104`), and are served by
  `GET /api/companion/packs/{id}/assets/{file}` (`companion_pack_routes.go:18,71-87`).
- Prior art for 2D anime accents: `dashboard-companion-vrm-fx.js`
  (`drawFourPointStar`, dizzy spirals) paints with Canvas2D; it is an
  overlay-canvas renderer for beat `fx`, not an anchor-following instance
  system.

## Decisions

- **(2531) Phase scope (owner, 2026-12-06, `a`).** This ticket ships the
  `clip:mark` event bridge, declarative host-owned spawns of pack-declared
  2D billboard stickers (`.png`/`.webp`) anchored to a bone, socket, or
  midpoint, and built-in particle presets. Rejected for this ticket: custom
  3D `.glb` prop loading (deferred to a future follow-up ticket); script-side
  rendering access of any kind.
- **Event shape.** Additive event
  `{ kind: "clip:mark", atMs, payload: { clip, mark, timeSec } }`.
  `clip` is the top-level playing clip key (marks emitted by a nested `blend`
  instance report the top-level key); `mark` is the mark name; `timeSec` is
  the top-level clip playhead in seconds at the emitting frame, rounded to the
  millisecond. `EVENT_PAYLOAD_KEYS["clip:mark"] = ["clip", "mark", "timeSec"]`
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
- **Spawn intent.** Additive intent field `spawn?: CompanionSpawn | CompanionSpawn[]`
  (at most 4 entries per intent; also allowed on an intent step):
  `{ id, kind: "sticker" | "particle", assetId, anchor, offset?, scale?, ttlMs, action?: "spawn" | "despawn" }`.
  - `id`: timing-ID shaped instance key. A `spawn` with a live `id` replaces
    that instance; `despawn` removes it (only `id` is required then).
  - `assetId`: a manifest `stickers` key for `kind: "sticker"`, a built-in
    preset ID for `kind: "particle"`. Unknown IDs drop the entry with a warning.
  - `anchor`: a name the clip rig's `anchor()` resolves (humanoid bone name,
    `hand_l|r`, `palm_l|r`, `shoulder_l|r`, `head`, `head#cheek|chin`,
    `chest`, built-in prop anchors in the rig's `<prop>#<anchor>` form such as
    `smartphone#screen`, `laptop#keyboard`, `coffee#grip`), or `["midpoint", a, b]` with two
    such names. `camera` is refused. An anchor that does not resolve on the
    active VRM skips the instance with a warning.
  - `offset`: `[x, y, z]` metres in anchor-local space, each clamped to
    `±0.5`. `scale`: clamped to `0.25..4`. `ttlMs`: required for `spawn`,
    clamped to `100..10000`.
  - Validation follows the existing intent rule: a wrong type is a
    `Violation`; an invalid ID or unknown key drops that entry or field with a
    warning.
- **Host-owned lifecycle.** The host re-resolves each instance's anchor every
  frame (stickers follow the bone; particle emitters move with the anchor and
  emit world-space particles). Caps: 8 active stickers and 4 active particle
  emitters per stage, 256 live particles in total; overflow evicts the oldest
  instance of that kind. Each instance is owned by the clip playing when it
  spawned, or by the intent run when no clip plays; it despawns (fade ≤ 150 ms)
  at TTL, when its owner clip stops or is superseded, on pack change or pack
  revision refresh, on SM generation reload or fallback, on companion hide,
  and on stage dispose. Rejected: script-managed lifetimes without a TTL
  (an unbounded leak path for a sandboxed script).
- **Rendering.** Stickers render in the VRM scene as `THREE.Sprite`
  billboards with `sizeAttenuation`; manifest `layer: "scene"` (default) is
  depth-tested so a hand can occlude a held sticker, `layer: "overlay"`
  disables depth test and draws last (for "!"-style emotes over the head).
  Particle presets are pooled sprites or one `THREE.Points` per emitter with
  textures baked once onto a `CanvasTexture` from Canvas2D helpers (reusing
  the `dashboard-companion-vrm-fx.js` star drawing where it fits); no image
  asset ships for presets. Rejected: drawing spawns on the 2D FX overlay
  canvas, which cannot be occluded by the avatar and must re-project every
  frame through the overlay/breakout viewport math.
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
  and are served by the existing asset route; no ZIP layout change (top-level
  rasters are already admitted). A malformed entry or missing file drops that
  entry with a pack diagnostic and the pack still loads (forward-tolerant
  cosmetic parsing). Rig Studio writes preserve the member byte-for-byte, and
  export includes every referenced sticker file. Rejected: a `stickers/`
  subdirectory, which would need a ZIP nesting change for no capability gain.
- **Texture memory.** A sticker texture decodes lazily on its first spawn,
  is cached per pack revision, and is disposed on pack change or stage
  dispose.
- **Power cadence.** Stickers ride the existing stage tick. While any particle
  emitter is live the stage requests frames (bounded by `ttlMs ≤ 10 s`), then
  returns to the idle cadence; a looping clip that never spawns keeps today's
  cadence.
- **Built-in engine.** The built-in engine ignores `clip:mark` (returns
  `null`); only pack scripts opt in.

## Constraints

- Compatibility tier T0/T1, capped at T1 by `policy.cosmetic-avatar-max-t1`
  (owner directive `(2518)`): nothing here may crash the daemon or touch core
  MCP, session, worktree, or whiteboard stores; the worst case is a skipped
  spawn or sticker. Older binaries ignore the `stickers` manifest member and
  never emit `clip:mark`; an older host's intent validator drops the `spawn`
  key with a warning (`intent.ts:7,151`). A newer script on an older host
  simply never receives `clip:mark`. Record the scenario in
  `ai-docs/manuals/release-compatibility.md`.
- The script gains no new capability beyond data: no THREE, DOM, URL, file
  name, or texture handle crosses into the Worker. `ctx.catalog` gains
  `stickers: string[]` (manifest IDs) and `particles: string[]` (built-in
  preset IDs) so scripts can pick valid IDs.
- `performance.md`: no per-frame allocation in the spawn renderer
  (preallocated pools and scratch vectors), no per-frame file or network I/O,
  textures fetched once per pack revision through the existing `?rev=` cached
  asset URL.
- Shipped surface: the SM `reference.js` and `optimize-prompt.md` under
  `agents-plugin-tool/internal/wsdashboard/assets/companion/state-machine/`
  ship to agents; follow `ai-docs/manuals/shipped-surface-boundary.md` when
  documenting `clip:mark` and `spawn` there.
- Out of scope: custom `.glb` props (2531); agent `<<<ACTIONS>>>` or
  `studio.*` link access to spawns; a Rig Studio sticker-placement gizmo;
  editing the bundled `std:` clips to add marks.

## Open Decision Queue

Last ID used: (2533)

- (2532) [open] [policy] Which built-in particle presets ship in this ticket?
  - Context: preset IDs are host constants visible to scripts through
    `ctx.catalog.particles`; adding IDs later is additive (T0), removing one
    breaks scripts that name it (they degrade to a skipped spawn).
  - Alternatives: (a) six presets `sparkle`, `hearts`, `sweat`, `zzz`,
    `steam`, `confetti`; (b) a minimal three `sparkle`, `hearts`, `sweat`;
    (c) (a) plus `music_notes` and `anger_vein`.
  - Recommendation: (a). It covers the common anime accents for the existing
    sentinels (`sleepy` → `zzz`, `annoyed_tap` → `steam`, `turn_done` →
    `confetti`) without growing the renderer much; more can follow additively.
- (2533) [open] [policy] What happens to spawns under `prefers-reduced-motion: reduce`?
  - Context: the companion scenery controller already reads the media query
    and passes `reducedMotion` to scenes
    (`agents-plugin-tool/frontend/src/companion-scene/controller.ts:25,123`);
    the VRM stage itself does not branch on it today.
  - Alternatives: (a) suppress particle emitters, keep stickers static (no
    fade or bob); (b) suppress all spawns; (c) ignore the preference.
  - Recommendation: (a). Stickers carry the clip's meaning without motion;
    particles are pure motion.

## Phases

### Phase 1: `clip:mark` runtime bridge and SM contract

Goal: a pack script receives `clip:mark` for live dashboard clip playback and
its `spawn` intent validates, with no rendering yet.

- Wire `options.onClipMark` in the live companion host where it builds the
  VRM stage options, tagging each mark with the top-level clip key and
  playhead, applying the forwarding bounds, and dispatching through the SM
  host as a `clip:mark` event.
- Add the event kind, payload keys, and field checks to `types.ts` / `dto.ts`;
  add `CompanionSpawn`, the `spawn` intent and step field, and its validation
  to `intent.ts`; add `catalog.stickers` / `catalog.particles` to
  `buildContext` (stickers empty until Phase 2 parses the manifest; particles
  the settled preset list).
- The validated `spawn` reaches the stage-integration seam as data and is
  logged in SM diagnostics; the renderer is a no-op stub until Phase 2.

Verification: `node --test` cases in `dto.test.ts` (accept, strip unknown
payload keys, reject bad `timeSec`/names), `intent.test.ts` (each `spawn`
field, clamps, entry cap, `despawn` with only `id`, unknown key dropped), and a
host test that a clip with marks across a loop wrap and release forwards the
expected events within the per-frame and per-second bounds and forwards none
under scrub. `npm run verify` in `agents-plugin-tool/frontend` passes.

### Phase 2: anchor resolver, sticker and particle renderer, manifest `stickers`

Depends on Phase 1's validated `spawn` data.

- Go: parse `stickers` in `validateCompanionVRMManifest` per the decision
  (lenient drop with diagnostic), add files to the `files` set, preserve the
  member on Studio writes, and include referenced files in export and the
  export-check. Go tests cover valid entries, each invalid field, the 32-entry
  and 1024 px caps, a missing file, ZIP import/export round trip, and an older
  manifest without the member.
- Frontend: expose the manifest sticker IDs to `ctx.catalog.stickers`; add
  `dashboard-companion-vrm-spawn.js` with the instance table, caps, eviction,
  owner tracking, TTL and fade, per-frame anchor resolution through the clip
  rig `anchor()` plus the `["midpoint", a, b]` average (position average,
  rotation from the first anchor), sprite stickers with `layer`, and the
  settled particle presets; apply the (2533) reduced-motion rule.
- Cleanup hooks: clip stop or supersede, pack change and revision refresh,
  SM generation reload or fallback, companion hide, stage dispose.

Verification: unit tests for anchor and midpoint resolution on a stub rig,
cap eviction order, owner-clip cleanup, TTL expiry, and dispose freeing every
texture and geometry; a manual dashboard check with a local pack whose script
spawns a `palm_r` sticker and a `["midpoint", "palm_l", "palm_r"]` `sparkle`
on marks, confirming follow, occlusion for `layer: "scene"`, and cleanup when
the clip is interrupted.

### Phase 3: Rig Studio simulator, Clip V2 preview, and docs

Depends on Phase 2's renderer.

- Rig Studio Mode D adds a `clip_mark` simulator event (clip and mark pickers
  fed from the selected clip's compiled marks) and shows resulting spawns in
  the Studio viewport through the same renderer; Clip V2 preview playback in
  Mode A forwards marks to the simulator (scrub stays silent).
- Add `clip_mark` to the canonical simulator event IDs and accept it in
  `studio.tab.open` / `studio.sm.focus` `event` parameters.
- Docs: update `ai-docs/manuals/companion-pet-rigging.md` (manifest
  `stickers` row, `clip:mark` and `spawn` contract, caps, lifecycle,
  simulator event), the shipped SM `reference.js` and `optimize-prompt.md`,
  and the release-compatibility scenario.

Verification: Studio tests for the simulator event and preview forwarding,
the Studio bundle staying within its 360 KiB gz budget, and a manual Studio
check that playing a clip with marks spawns the scripted sticker while
scrubbing across the mark does not.
