# Historical 2D companion packs and runtime

Retired design provenance. [Current VRM manual](../manuals/companion-pet-rigging.md).

### 4. Canonical `ws-companion/v1` `pack.json` Schema & Assetized Timing Grammar

A pack is a single self-contained `pack.json` plus relative WebP/PNG raster assets (`.svg` is rejected on pack asset routes; single-file `pack.json` minimizes file touches on Windows AV). Smart defaults keep minimal BYO packs to 7 lines while full packs can control every timing beat declaratively:

- **Smart defaults & mode inference:**
  - `z` defaults to `20`; `fallback` defaults to `"stand"`; `headScale` defaults to `1.0`.
  - Layer mode is inferred from keys when `mode` is omitted: `frames` present -> sprite frame loop (`fps`); `line`/`jacketFill`/`accentFill`/`skinFill`/`detail` present -> `semantic-split` (so is `fills`, in outfit columns and attachments only); `file` only -> `static` (untinted).
- **Slot replacement (`gestures.<id>.replaces`) & `handAnchor`:**
  - Gestures declare `pose` + optional `replaces: ["<layer-id>"]` (outfit gesture columns also match a layer's `slot`, §3a) + additive `layers[]` + optional `handAnchor: [x, y]` (logical canvas coordinates where launched props lift off / land; falls back to pose `handAnchor`, then `[canvasW * 0.5, canvasH * 0.48]`).
- **Non-rejecting safety-only Go validation & runtime sanitization (pure T0):**
  - None of the v2 timing/physics/anchor fields (`easings`, `stageEffects`, `propMotions`, `physics`, `passive`, `keyframes[].ease`, `handAnchor`, `swingWeight`, `swingLag`, `gazeTiltDeg`, `propGazeTiltDeg`) introduce file paths or security surfaces. Go's `validateCompanionManifest` remains strictly safety-only and **never** rejects a valid `ws-companion/v1` manifest for opaque/malformed timing extensions (preserving 100% unknown-field passthrough in both directions), exposing only a non-rejecting diagnostic linter (`lintCompanionTiming`) for tests/pack authoring; the JS runtime defensively validates and clamps every v2 field against the documented bounds below and falls back cleanly to built-in starter defaults on unexpected shapes.
- **Assetized `easings` dictionary (T0):**
  - Built-in named curves: `"linear"`, `"easeIn"`, `"easeOut"`, `"easeInOut"`, `"anticipate"` (`[0.36, -0.45, 0.65, 1]`), `"overshoot"` (`[0.34, 1.45, 0.64, 1]`), `"snapBounce"` (`[0.32, -0.35, 0.22, 1.32]`).
  - Packs may declare custom named cubic-bezier 4-tuples in top-level `"easings": { "<name>": [x1, y1, x2, y2] }` (or inline `[x1, y1, x2, y2]` on a keyframe), where `x1, x2 ∈ [0, 1]` and `y1, y2 ∈ [-4, 4]` allow anticipation (`< 0`) and overshoot (`> 1`).
- **Reusable `motions` & eased anchored tracks (around `pivot: [x, y]`):**
  - Reference a named motion (`"motion": "breathe"` or `{ "use": "leg-sway", "phase": 3.14 }`) or inline a track:
  - `{ "oscillate": { "rotDeg"?: [min, max], "tx"?: [min, max], "ty"?: [min, max], "sx"?: [min, max], "sy"?: [min, max], "hz": number, "phase"?: number, "ease"?: "sine" | "easeInOut" | "linear" } }` *(keep `oscillate.ease` within legacy values for T0 compatibility with older binaries; use `keyframes[].ease` for anticipation/overshoot curves)*.
  - `{ "keyframes": [{ "t": number, "rotDeg"?, "tx"?, "ty"?, "sx"?, "sy"?, "ease"?: string | [number,number,number,number] }], "loop"?: boolean }` — `t` is elapsed time in **seconds** (`>= 0`, nondecreasing); `ease` on key `i` shapes the transition from key `i` to key `i+1` (defaults to `"linear"` for backward compatibility); adjacent duplicate `t` values perform an instantaneous step jump at `t`.
- **Assetized `stageEffects` dictionary (T0):**
  - Whole-body choreography curves are normalized keyframe arrays over beat progress `p ∈ [0, 1]` (1–64 nondecreasing frames):
    `{ "keyframes": [{ "p": number, "lift"?: number, "tx"?: number, "sx"?: number, "sy"?: number, "rotDeg"?: number, "ease"?: string | [number,number,number,number] }] }`
    (`lift`/`tx` ∈ `[-2, 2]` in fractions of rendered character `size`, `sx`/`sy` ∈ `[0.1, 3]`, `rotDeg` ∈ `[-180, 180]`).
  - Built-in starter `stageEffects` (`stay`, `hop-bounce`, `double-hop`, `squash-pop`, `anticipate-launch`, `settle-sigh`) are themselves defined in this normalized-keyframe table using **"끙---차!" (crouch anticipation → crisp snap → overshoot → settle)** beats; packs may override any built-in ID or declare new stage effects purely in `pack.json`.
  - `"pendulum-drag"` remains a real-time physics mode driven by drag velocity, tuned via `physics.drag` and per-layer inertia below.
- **Assetized `propMotions` dictionary & per-beat `prop.motion` selector (T0):**
  - Prop trajectory curves are normalized keyframe arrays over beat progress `p ∈ [0, 1]` (1–64 nondecreasing frames):
    `{ "keyframes": [{ "p": number, "along"?: number, "arcY"?: number, "offsetX"?: number, "offsetY"?: number, "scale"?: number, "rotDeg"?: number, "alpha"?: number, "ease"?: string | [number,number,number,number] }], "edge"?: "away" | "left" | "right", "recoil"?: { "start": number, "peak": number, "end": number, "lift"?: number, "angle"?: number } }`
    (`along` ∈ `[-2, 3]`, `arcY`/`offsetX`/`offsetY` ∈ `[-3, 3]`, `scale` ∈ `[0, 4]`, `rotDeg` ∈ `[-720, 720]`, `alpha` ∈ `[0, 1]`; `recoil`: `0 <= start < peak < end <= 1`, `lift` ∈ `[-1, 1]`, `angle` ∈ `[-1.5, 1.5]`).
  - Built-in starter `propMotions` (`attach`, `orbit`, `hand-liftoff`, `arc-to-landmark`, `bonk-from-edge`, `burst`) are defined in this data table; packs may override or add new prop motions in `pack.json`.
  - A scenario beat's `prop` object may specify `"motion": "<propMotion-key>"` (for example `{ "id": "mail", "motion": "hand-liftoff", "from": "hand", "to": "hud-roster" }` on `mail_send` vs `{ "id": "mail", "motion": "bonk-from-edge" }` on `mailbox_bonk`), overriding the prop asset's default `behavior` (`beat.prop.motion || prop.data.behavior || "attach"`). Legacy string `prop: "mail"` continues to use `prop.data.behavior`.
- **Articulated Drag Inertia (`physics.drag` + per-layer `swingWeight`/`swingLag`, T0):**
  - Top-level `"physics": { "drag": { "stiffness": 42, "damping": 7.5, "impulse": 0.07, "maxDeg": 18, "bodyFallbackScale": 0.65 } }` tunes the spring integrator (bounds: `stiffness ∈ [5, 300]`, `damping ∈ [0.5, 40]`, `impulse ∈ [0, 0.5]`, `maxDeg ∈ [0, 45]`, `bodyFallbackScale ∈ [0, 1]`; restrained by default so motion stays subtle, never flailing).
  - Any pose layer (and `head` / `hair.back`) may declare optional `"swingWeight": number` (`[-2, 2]`, recommended artistic range `0.15–0.90`, e.g. `head: 0.45`, `torso: 0.55`, `arm-l/r: 0.85`, `leg-l/r: 1.15`, `hair.back: 1.0`) and `"swingLag": number` (`[-0.5, 0.5]`, recommended `0.03–0.14`, adds subtle phase lag from `swingVel`) to rotate around its own joint `pivot` during `pendulum-drag`. When a pose declares per-layer `swingWeight`, the stage disables rigid whole-body slab rotation so each limb swings independently around its anchor; packs without per-layer `swingWeight` fall back to gentle whole-body pendulum sway (`bodyFallbackScale`).
- **Assetized `passive` state map & Declarative `scenarios` (`1-beat` + `steps` + `when`):**
  - Top-level `"passive"` lets packs override the resting beat for `idle`, `doze`, `user_typing` (aliases `typing_user`), `thinking`, `tool`, `replying` (aliases `streaming`), `permission`, and `error` (defaults live in the engine's starter table).
  - Pack `"scenarios"` merge by ID over the built-in starter catalog (`"disabled": true` mutes a starter scenario; legacy starter IDs `mailbox_bonk` and `working_tatata` and event alias `session.streaming` remain supported); optional `when` guards allow only safe declarative predicates (`streak`, `windowMs`, `idleMs`, `hourRange`, `routeKind`, `pose`).
- **Safety-only Go validation & T0 unknown-field passthrough:** Never whitelist open dictionary keys or reject opaque extension fields; validate security/path/size/v1-structural invariants only in Go (`lintCompanionTiming` and `lintCompanionKit` are advisory/non-rejecting; the validator enumerates the rasters in `outfits.*.{poses,gestures}.*.layers`, `attachments.*.layers`, `attachments.*.columns.*.layers`, `eyesets.*` and the layer key `fills`) and sanitize optional timing extensions defensively in JS so future grammar extensions remain strictly T0.

### 5. Runtime Z-Stack Compositing Order (Back to Front)

```text
z10  Hair Back         (hair-*-back-fill/line — drapes behind body, optional subtle swingWeight)
z11  Tail Attachment   (body-bound slot `tail`, behind the body)
z19  Behind-Body Limbs (legacy-pack v1 usage: perched knee-sway legs, articulated dangle legs/arms behind torso)
z20  Body              (default for body layers: outfit-baked column layers, or the legacy pose torso / seated body / dangle torso; a deform column draws its meshed canvas here, at the lowest z of its static layers, §3b)
z21  Gesture Arm       (legacy-pack v1 usage: optional gesture arm such as cup_hands / wave / coffee with lineless shoulder cap + pivot track) · default of a body-bound custom attachment slot
z22  Static Prop       (legacy-pack v1 usage: e.g., prop-typing-desk — mode: static, untinted, stationary)
z24  Foreground Hands  (legacy-pack v1 usage: e.g., typing-hands 2-frame loop above desk, or foreground cup_hands palms)
z30  Head Egg          (head-egg-fill [skinColor] + head-egg-line)
z40  Face / Eyes       (Track 1 11-layer live eyes/mouth OR Track 2 anime decal)
z45  Ears Attachment   (head-bound slot `ears`)
z50  Hair Front        (hair-*-front-fill/line — masks upper eyelid travel)
z55  Hair Accessory    (hair-*-acc — untinted, independently toggleable)
z56  Headdress         (head-bound slot `headdress`)
z57  Accessory         (head-bound slot `accessory`) · default of a head-bound custom attachment slot
z60  Floating Props/FX (prop-drone, prop-mail, custom props, speech bubble / comic FX outside scaleX)
```

Outfit-baked body layers default to `z20`, below the fixed head band, and any layer or attachment may set an explicit `z`; there are no per-garment z bands.

## Mandatory Official Art & Motion Craft Gates

Every official shipped pack must satisfy all six gates before replacing dev fixtures:

1. **One-by-One Asset Crafting Cadence (Mandatory Workflow):** Never batch-generate and dump all poses/gestures/props at once. Author and present **one asset unit at a time** (1. `stand` + canonical head/eyes -> 2. `perched` -> 3. `typing` -> 4. articulated `dangle` -> 5. `cup_hands` launch gesture -> 6. remaining gestures one by one -> 7. `prop-drone` & `prop-mail` one by one -> 8. expressions/hair/presets), receiving live preview feedback and explicit owner sign-off on each asset before starting the next.
2. **Human Visual Sign-Off Required for Shipped Art:** Automated pixel/bbox/seam metrics verify technical invariants (`0.0px` head pop, transparent corners, tint isolation) but cannot catch anatomical awkwardness, elbow pinches, leftover hood fragments, or awkward grips. Every shipped official art pose, gesture, and prop requires explicit owner visual approval. Paper-doll checks: exposed skin matches the head-egg skin at four skin tints, with no outfit paint on `skinFill`; the neck tucks under the head with no gap or double edge at the head anchor; and `lintCompanionKit` reports clean.
3. **Uniform Canonical Head Pixel Scale Across All Poses (`headScale === 1.0`):** Every pose (`stand`, `typing`, `perched`, `dangle`, and any custom pose) must keep the exact same physical `head-egg` pixel diameter as `stand`; the canonical head diameter is the h28 head. Seated poses anchor naturally lower (`headAnchor.y`) rather than scaling up to fill `512 px`.
4. **Continuous Knee-Pivot Sway & Restrained Articulated Drag Inertia:** Avoid 2-frame binary swaps for relaxed idle limb motion (`perched` legs use continuous out-of-phase knee `oscillate`). For an outfit-baked `dangle`, deform the legs (hips and knees, ±6° safe) and add a whole-body roll (±2°) that hides the motionless arms: arms have **no joints** ([historical mesh deform](companion-2d-art-history.md#3b-mesh-deform-leg-and-breath-articulation-on-outfit-columns)). A legacy `dangle` stack may keep separate layers with differential `swingWeight` / `swingLag` ("과하지 않게"). **No `prop-grab` overlay** either way.
5. **"끙---차!" Cutout Paper-Doll Timing Philosophy (Anticipation → Snap → Overshoot → Settle):** Author joint `keyframes`, `stageEffects`, and `propMotions` with snappy cutout rhythm — a deliberate coiled anticipation dip (e.g., crouching before a hop, lowering shoulders+palms before lifting off a drone/letter), a crisp release snap, slight overshoot, and clean settle — rather than uniform linear or flat sinusoidal motion.
6. **Lineless Joint Cap & Post-Composite Silhouette Outline (R&D Track):**
   - *Active in v3.1+:* A legacy stack that pivots separate garment layers authors a **lineless rounded shoulder/hip cap** that overlaps the torso so no black cut line appears across rotation. An outfit-baked deform column has no cut segments and needs no cap: instead keep the shorts hem anchored and the shin region's notch above the shoe collar so the line never thins across a joint ([historical mesh deform](companion-2d-art-history.md#3b-mesh-deform-leg-and-breath-articulation-on-outfit-columns)).
   - *Future R&D Track:* Single-pass uniform `#1e2433` union-alpha silhouette outline shader over a lineless `bodyBuf`.

## Hybrid Cross-Session Observation & Starter Scenario Catalog (P1–P6, S1–S11)

### Hybrid Global `#rail` + Active Session Relay (`56=a`)
- **Outer Shell Global Layer (`#rail`, zero extra server/file I/O):** Observes live `.rs[data-rid]` rows streamed by `/rail/events` across all workspaces:
  - Tool approvals (`[data-ap]`, `.kap`)
  - New open whiteboard asks (`data-asks` ID-set additions)
  - Session failures (`.hb.err`)
  - Background turn completions (top-level live-row `data-busy="1"` clearing after a `data-active="1"` span, excluding approval/error transitions) and global active session count (`data-active="1"`)
  - Provides each background row's DOM rect as a shell-local landmark (`rail-alert`) so the companion glances/points toward the exact session row needing attention.
- **Active Iframe Local Layer (`dashboard-companion-relay.js`):** Observes fine-grained state in the currently viewed session:
  - Lead phase (`thinking` vs `tool` vs `replying` vs `permission` vs `error` vs `idle`) — excluding `holding` subagents from live/running counts so waiting children never cause false typing lock or ghost drone events
  - User composer typing (`#composer textarea`)
  - Subagent spawn/done (deduplicated across HUD and archived wake reports), peer mail send (`.mailline.sent`) & receive (genuine peer mail only — excluding system nudges, `.mail-block` duplicates, and `visibilitychange` baseline races), commits/tests (`session.celebrate`), and context compaction (`.sysline.compaction`).
- **Priority & Fallback Rule:** Urgent signals (approval wait, error, new ask, background completion) react immediately regardless of which session triggered them; ambient passive posture follows the active session, falling back gently to global busy (`tool` observation) when the active session is `idle` (or on home/settings routes) while another session is working.

### A. Built-In Passive States (`passive`, Priority Order)

| # | State Key | Trigger | Default Posture & Expression | Notes |
|---|---|---|---|---|
| P1 | `permission` | Active or any `#rail` session awaiting approval (`[data-ap]`, `.kap`) | `stand` + `oo` + target landmark/rail row gaze + `!` | Highest priority |
| P2 | `error` | Active or any `#rail` session failed (`.hb.err`, fail line) | `stand` + `cry` + `gaze: "down"` | Global |
| P3 | `thinking` | Active lead `phase === "thinking"` | `stand` + `gesture: "coffee"` + `half_lid` + `gaze: "up"` + ambient `ponder` (`…`) | Not masked by running subagents |
| P4 | `tool` | Active lead `phase === "tool"` (or active `idle` while another `#rail` session works) | `stand` + `focused` + `gaze: "scan"` | Separated from keyboard typing |
| P5 | `replying` | Active lead `phase === "replying"` | `typing` (fallback `stand`) + `focused` + `gaze: "scan"` | Keyboard typing reserved for text replies |
| P6 | `user_typing` / `idle` / `doze` | Composer input (active during `idle` or `thinking`) / idle / 45s+ idle | `user_typing`: `perched` + `gaze: "caret"`; `idle`: `stand` + cursor gaze with gentle periodic variety (`perched`/`coffee`/`doze` + `Zzz`) | Yields only to `permission`/`error` |

### B. Built-In One-Shot Starter Scenarios (`scenarios`, 11 Entries)

| # | Scenario ID | Default Trigger (`on`) | Choreography, Timing & Gaze |
|---|---|---|---|
| S1 | `attention_point` | `ask.open` (active or `#rail` global) | `cup_hands`/`point` or `wave` + `oo` + `hop-bounce` ("끙-차!") + `!` + gaze at ask card or `#rail` row |
| S2 | `subagent_dispatch` | `subagent.spawn` (`holding` excluded) | `cup_hands` shoulder+palm "끙-차!" lift -> `prop-drone` `hand-liftoff` from `handAnchor` to `#agisland` (`~2.4 s`) + visible eye & subtle head tracking (`gaze: "prop:drone"`) |
| S3 | `subagent_return` | `subagent.done` (deduplicated) | `prop-drone` returns from `#agisland` to `handAnchor` (`~2.2 s`) + eye/head tracking -> `happy` catch |
| S4 | `mail_send` | `mail.send` (`article.mail-block` + `details.mailline.sent`) | `cup_hands` shoulder+palm "끙-차!" lift -> `prop-mail` (`motion: "hand-liftoff"`, `from: "hand"`) outward (`~2.0 s`) + eye/head tracking (`gaze: "prop:mail"`) |
| S5 | `mailbox_bonk` | `mail.recv` (genuine peer mail only; preserves legacy starter ID) | `prop-mail` (`motion: "bonk-from-edge"`) (`~0.85 s` approach + "끙-차!" recoil/settle, total `~2.0 s`, coalesces bursts `×N`) + eye/head tracking |
| S6 | `celebrate_done` | `session.celebrate` (commit / merge / test PASS) | `double-hop` ("끙-차!" double jump) + `wave` + `happy` + `sparkle` |
| S7 | `gloom_fail` | `session.error` (active or `#rail` global) | `headrub` + `cry` + `gaze: "down"` (`2.1 s`) |
| S8 | `global_session_done` | `global.session_done` (background `#rail` session `working -> idle`) | Glance toward completed `#rail` row + light `wave` + `happy` (`1.6 s`) |
| S9 | `session_compacted` | `session.compacted` (`.sysline.compaction` success) | `settle-sigh` light stretch/exhale + `half_lid`/`happy` (`1.6 s`) |
| S10 | `route_switch` | `route.switch` (switching session in outer shell) | Light "끙-차!" landing hop + gaze reset (`0.9 s`) |
| S11 | `startled_poke` / `drag_dangle` | `user.poke` / `user.drag` | Click: `squash-pop` + `!?` (extensible streak secrets in pack). Drag: **no `prop-grab`**, articulated `dangle` + restrained per-joint `pendulum-drag` |

## App-Scoped Placement, Hover Resize UX & Repository Hygiene

- **App-Scoped Persistent Shell Mount:** Mounts once on the persistent Werkschaft outer shell (`position: fixed; inset: 0; pointer-events: none;`, hitbox `pointer-events: auto`), surviving session switches cleanly.
- **Default Home Anchor & Hover-Only Top-Right Resize Grip:**
  - Default resting perch sits on the left session rail bottom divider (immediately above `.rws-unreg` / `.rfoot`), reserving clearance via sibling margin (`--companion-slot`) without breaking `.rws-unreg`'s `margin-top: auto`; on collapsed `< 1600 px` viewports it perches above `composer-top` (or bottom-left corner on sessionless routes).
  - Default size targets **`~116 px`** when docked (scaling cleanly with rail width) and exposes a **subtle hover/focus-only top-right resize grip** on `.ws-companion-hit` (`opacity: 0.35`, `0.85` on grip hover) so users can drag to resize freely between **`64 px` and `240 px`**. Size persists in browser `localStorage` (zero file I/O, T0) and updates `--companion-slot` live; the right-click quick menu offers "Reset size" alongside "Return home".
- **Two-Speed AI:** Local 60 fps 0-token physics/state-machine engine (`rules`) + optional lead-unaware `agent` sidecar director: event-triggered (turn end, tool error, commit/merge, new board ask, long idle) under a user-tunable cooldown and hourly cap, a `small`-tier one-shot harness call per trigger, replies validated into a `companion-command` stream event that overrides the rules engine for a short TTL. The lead gets no companion tool or prompt text. Character voice comes from the pack's optional `persona` (`name`, `voice`, `quipLanguage`, and `voice_by_lang`, a map of up to 32 BCP-47 tags to per-language voice overlays of up to 800 characters each; malformed entries are dropped without rejecting the pack). Embedded official persona presets (`internal/wsdashboard/assets/companion/personas/*.json`, one file per preset, file stem = `id`, `official-default` first) cover the rest. Precedence: a user-written Soul `persona.md`, then an official preset the user picked for that Soul (stored in its `persona-preset` file, written only for a non-default pick; the pack's `name` still names the character), then the pack persona, then the `official-default` preset. Every inherited tier adds its `voice_by_lang` overlay for the normalized `workflow.lang`. Spec: `261122-feat-ws-companion-director`.
  - Focus: each shell rail stream hands its shell a `companion-focus` token; in `agent` mode the shell posts its visible session and resolved pack to `POST /api/companion/focus` on every switch and clears while hidden. The daemon keeps one report per live stream (dropped with the stream) and directs only the newest one's session.
  - The director's allowed IDs are the active pack's dictionaries plus the built-in scenarios and fx of `dashboard-companion-builtins.js`, the one source the shell bundle runs and the daemon parses.
  - Off and `rules` modes build no digest and spawn nothing; a dropped trigger touches no file. Cooldown and cap are charged only when a process spawns: a session whose harness has no one-shot mode (codex, agy today) drops its triggers from memory, and a `small` tier resolving to another harness drops without a call. Pack dictionary keys outside `[A-Za-z0-9_-]{1,64}` never enter the prompt's allowed-ID lists.
- **Opt-In Configuration (Default off, global-only):** Entries in `agents-plugin-wsflow/dashboard-config-manifest.json`, global layer only (synced layer once `261119-feat-ws-config-git-sync` lands):
  - Settings panel: `dashboard.companion_level` `off` (default) | `messenger` (the AI Messenger and its Brain only: no VRM stage, no Puppeteer, no relay/focus/reflex) | `avatar` (adds the VRM stage and, with a pack and the `agent` director, the Puppeteer); `dashboard.companion_director` `rules` (default) | `agent`. `dashboard.companion_enabled` and `dashboard.companion_mode` are deprecated aliases mirrored in the same file write (`wsdashboard/companion_legacy.go`).
  - Directed commands: the shell acts only on the visible session's `companion-command`, validates every ID against the active pack (its `fallback` chains, the shared default pack's props and fx, the built-in fx badges, and the scenario registry) and drops unknown fields; the directed beat (`runner.direct`) holds over the rules engine until its TTL (1-15 s; only a drag interrupts it), and its quip is plain text of at most 140 characters in a bubble that never takes the pointer.
  - Gear-opened floating modal (gear under the resize grip on hover): `dashboard.companion_pack` `default` (default) | `auto` | `<pack-id>`; `dashboard.companion_preset` `werkschaft-d1` (default) | `<preset-id>`; `dashboard.companion_agent_cooldown_seconds` (default 30); `dashboard.companion_agent_hourly_cap` (default 20); read-only persona; reset size; wardrobe picks `dashboard.companion_outfit`, `dashboard.companion_hair`, `dashboard.companion_eyes` (pack IDs; empty follows the preset), `dashboard.companion_attachments` (up to 16 `<slot>=<id>` pairs; `none` clears a slot) and `dashboard.companion_palette` (up to 16 `<channel>=#rrggbb` pairs), all global-only scalar strings defaulting to empty. The modal shows them as pickers: outfit, hair and eye selects with "follow preset", one select per attachment slot, a color input per channel, and "Reset colors".
- **Local BYO Pack Storage (`performance.md` Compliant):** User packs live at `<config-home>/companions/<pack-id>/pack.json` (honoring `WS_CONFIG_HOME`; `"default"` and `"auto"` reserved). Lazily indexed in memory on first companion pack request, refreshed only on `POST /api/companion/packs/reload`, with `ETag`/`304`, `409 Conflict` on stale `?rev=`, and strict raster-only/symlink guards. Packs reach that directory by hand or by source install (see **BYO Packs: Source Install and the Downstream Authoring Kit** below).
- **Public Repository IP Boundary:** The public repository ships **only** the companion engine, `pack.json` schema, IP-clean original default assets, and the reproducible pack recipe. Third-party or community character packs live strictly outside git under `<config-home>/companions/`. Local reproductions of third-party characters stay in local-only BYO packs. The authoring scaffold derived from the local reference is tracked as the official authoring scaffold (`ai-docs/assets/companion-pet/scaffold-upright.png`, owner 2026-11-22 (130)) and never ships in any pack; its derivation source and intermediates stay local. Shipped outfit-baked assets may carry body regions that trace back to it only with every identifying feature removed.

## BYO Packs: Source Install and the Downstream Authoring Kit

A user gets third-party packs the way plugin marketplaces work: add a **source**, look through the packs it lists, install one with a click. Werkschaft hosts and curates no third-party packs and runs no central registry; the public repository ships only IP-clean packs (see the IP boundary above).

### Sources

- **User sources:** the global-only config key `dashboard.companion_sources` holds a whitespace-separated list of `https:` source URLs (at most 16, each at most 2,048 characters). An invalid entry is shown as an error in the companion modal and skipped. The modal edits the list through `POST /api/config/set {scope:"global"}`.
- **Built-in official source:** an embedded marketplace manifest, not a config entry, so a user cannot delete it and it updates with the binary. It carries `official: true` (no user source can) and lists only Werkschaft's own IP-clean packs; at first only the embedded `default` pack, which has no install record and cannot be uninstalled.
- **Source kinds** feed one in-memory zip pipeline: (a) a **git** repository URL `https://<host>/<path>[#<ref>]` (default ref `HEAD`; the ref resolves to a commit through the smart-HTTP ref advertisement, then a zip of that commit is fetched from `<repo>/archive/<sha>.zip` or `<repo>/-/archive/<sha>/<name>-<sha>.zip`; the daemon never runs `git clone`); (b) an **https zip** URL ending in `.zip`; (c) a **local** zip imported from disk (the browser sends the bytes; needed because share links often return an HTML page). A `local` install has no source to re-fetch, so check and update are not offered; importing a newer zip replaces it.
- **Marketplace manifest** `marketplace.json` (`ws-companion-marketplace/v1`) sits at the zip root or in its single top-level folder and lists packs with `id`, `name`, `version`, optional `author`, `license`, `description`, and exactly one of `path` (a pack directory in the same zip) or `url` + `sha256` (an external pack zip, hash checked before it opens). Entries outside the listed pack directories are ignored.
- **Fetch and install run only on a user click.** The daemon does the fetching (HTTPS GET, 60 s total, redirects only to `https:`, at most 5; the dial-time address guard refuses loopback, link-local, unspecified, and multicast targets); every install route requires `TrustedWrite`; nothing is fetched at startup or while the companion is disabled.

### Install, Validation, and Updates

- **Data only:** an installable pack directory holds `pack.json` plus the PNG/WebP rasters it references and nothing else. Any other file fails that pack and nothing of it is stored. The referenced-file list `validateCompanionManifest` returns is the install allow-list, so schema growth carries over as long as new files stay rasters. That holds for the new binary only: an older binary collects only the raster fields it knows, so a pack whose new key is the sole reference to a file (such as `closedL`/`closedR`) is refused at zip install ("file is not referenced by pack.json"). Such a field is T3 on its own. Listing the file also under a key the older binary already collects (`head.mouths`, with an `eyeclosed-` prefix for the closed plates) restores T1: the older binary installs the pack and draws the rigid blink. A hand-placed directory loads on an older binary either way, since the local scan reads only the files its validator enumerates.
- **Safe extraction:** archive-level and pack-level rules (entry caps, name safety, no symlinks or nested directories, no case collisions, no Windows reserved device names, compression ratio 100:1, 64 MiB unpacked per operation, raster header and dimension checks) run on the in-memory zip; `loadCompanionPack` then applies the same validator and caps as the local scan, so a pack that installs is a pack that loads.
- **Validate preview:** `POST /api/companion/packs/validate` runs the same pipeline with no write and returns per-pack errors; the modal's import preview is its UI. An external `url` pack is downloaded and checked only when installed, not in the preview.
- **Install record:** each installed pack directory gets `.ws-install.json` (`source`, `kind` `git|zip|local`, `ref`, `commit`, `archiveSha256`, `packSha256`, `version`, `installedAt`, `official`), a plain file beside the pack so deleting the pack deletes its provenance. The store reads it only during a scan and exposes it as the catalog entry's `origin`; a malformed record is ignored and the pack still loads.
- **Update detection by content hash:** a pack shows an update only when its re-read content hash differs from the recorded `packSha256` (an external `url` pack: when the entry's `sha256` differs from the recorded `archiveSha256`). The `version` string is display-only, so an unrelated commit in a multi-pack repository raises no badge.
- **Hand-made packs are never touched:** an install or update refuses an ID whose directory has no install record, and uninstall removes only directories that carry one. The check is case-insensitive (a hand-made `Foo` blocks `foo` on a case-insensitive volume), and install and uninstall refuse a `companions` root that is a symlink or junction, as the scan does. A swap that cannot move the previous pack back keeps it in staging, and the next install or uninstall restores it before clearing staging; a leftover backup whose pack is in place is stale and is removed first (the operation is refused if it cannot be), and several backups of one missing pack are refused rather than guessed between.

### Downstream Authoring Kit

The daemon embeds a standalone guide and two JSON Schemas (draft 2020-12) for pack authors who work outside this repository, served on read routes of the companion route family: `/api/companion/authoring/guide.md`, `/api/companion/authoring/pack.schema.json` (`ws-companion/v1`), and `/api/companion/authoring/marketplace.schema.json` (`ws-companion-marketplace/v1`). The kit is shipped text under `shipped-surface-boundary.md`: it names no ticket, repository path, source file, commit, or real character, product, or company, and uses example names and `example.invalid` URLs.

This manual stays the canonical rigging contract; the kit is its downstream-facing subset. Drift tests keep them consistent: the guide's examples pass the real pipeline, the schemas' required fields match the validators in both directions, every cap the guide states matches its Go constant, and every property name in `pack.schema.json` must appear in this manual as a code span or quoted key. Change a field here and in the kit together; a new `pack.json` field (for example from the paper-doll work) is added to the schema as an open property, never with `additionalProperties: false`, because readers ignore unknown fields.

See [the retained schema field reference](../manuals/companion-pet-rigging.md#historical-2d-schema-field-reference).

## Generative Edit Toolkit (Erase-and-Infill)

Generative image editing is the core production tool for companion art. Rules and runtime transforms (mesh deform, rotates, layer motion) serve it; they never replace it (owner 2026-11-22 21:44). When a rule-based or runtime approach does not feel right, reach for an edit.

- **Erase-and-infill card.** Erase the region by image edit and let the editor infill it, instead of adding rules. The editor handles this best. Typical uses:
  - *Head removal:* the headless column master. The edit erases the head and hair and infills the collar, shoulder or hand they hid.
  - *A pose a deform cannot reach:* shoulder rotation, a large limb swing, or any motion past the safe-range table. Edit the column master: erase the limb and infill it at the new angle. Ship the result as an extra column or a `frames` entry.
  - *Regions a moving part uncovers:* infill what lies behind a limb or prop once it moves.
  - *Seams or awkward joints* that a transform leaves at the live preview.
- **Gate every edit against its master.** Measure it:
  - alpha IoU of the protected region;
  - edge displacement;
  - the anchor and sole rows.

  Add owner visual sign-off on top. The edit output becomes the new master; nothing is composited back onto the old one.
- **One edit of the whole column beats assembling independently generated parts.** Separate parts drift in outfit detail.
- **Spend generation passes, not audit turns.** Generation and edit passes are cheap; multi-turn rule-based visual audits and hand repairs by an agent cost more (owner 2026-11-22 22:14). Generate several candidates or rerun the edit, then close the unit with one scripted check and one contact sheet. A failed gate gets another generation pass, not a pixel-repair loop.
- **Split layers by edit, not by mask rules.** To split one generated asset into stacked layers (front and back hair, for example), run one erase edit per layer on the same source and keep what remains. The editor decides what is in front.
- **Choose by the live preview, not by rule.** A small runtime transform within its safe range, an erase-and-infill edit, or a full redraw from the dressed master are all valid cards. Use whichever looks better.

