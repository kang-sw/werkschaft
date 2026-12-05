# Historical 2D companion art and rigging

Retired design provenance. [Current VRM manual](../manuals/companion-pet-rigging.md).

## Historical Archive: Retired v3.1+ 2D Doll-Maker Spec (`ws-companion/v1`)

For earlier prototyping data and rejected experiments, see research ticket `261121-research-werkschaft-lead-companion-rig`.

### Production Workflow (Historical 2D Pipeline — Retired)

Asset production and engine development stay strictly decoupled via the `pack.json` contract so official art packs can be refined or swapped drop-in without modifying engine code:

1. **Stage 1 — Concept & Static SD Reference Lock (Complete for Standing Master)**
   - **Step 1-A (Character Concept — Locked):** Front + Back full-body turnaround illustration (`ai-docs/assets/companion-pet/mascot-stage1a-turnaround.png`).
   - **Step 1-B (Target Flat SD Style — Locked):** **Style D ("Lo-Fi Indie Zine Flat")** standing master (`ai-docs/assets/companion-pet/mascot-stage1b-standing-sd.png`): `1:1` square canvas, pure `#FFFFFF` background, ~2.92-head stylized mini-character proportion (h28: head anchor `[255, 184]`, feet pivot `[256, 503]` on the `512 × 512` canvas; owner 2026-11-22; the standing master itself measures 3.59 heads, so it is the style, line-weight and palette anchor but no longer the proportion reference), clean monoline dark-ink outlines (`#1e2433`), flat unshaded risograph-restrained muted palette, simplified cool half-almond amber eyes with tiny fang smirk, laid-back casual contrapposto stance.
2. **Stage 2 — Scenario, Timing-Asset Schema, Placement & Scope Contract (Locked)**
   - Governed by this manual: declares the open pose/gesture/expression/prop/FX dictionaries, fully assetized timing dictionaries (`easings`, `motions`, `stageEffects`, `propMotions`, `physics.drag`, `passive`, `scenarios`), hybrid global `#rail` + active-iframe observation, default left-rail-bottom home anchor, hover-only top-right resize handle, and T0 opt-in configuration knobs.
3. **Stage 3 — Engine v2 Delivery & 1-by-1 Official Art Pack Crafting**
   - Technical architecture validated in live Canvas + Werkschaft outer shell (`261122-feat-ws-companion-shell-engine`, extended by `261122-feat-ws-companion-engine-v2`).
   - **Dev Fixture vs. Ship Art Boundary:** Embedded technical fixtures validate engine behavior only. Official shipped art must be authored **one asset at a time** (never batch-dumped) and pass all [Mandatory Official Art & Motion Craft Gates](companion-2d-runtime-history.md#mandatory-official-art--motion-craft-gates) (including per-asset owner visual sign-off) before release.

## Locked Default Mascot (Stage 1-A & 1-B)

- **Canonical Turnaround (Stage 1-A):** `ai-docs/assets/companion-pet/mascot-stage1a-turnaround.png` (`1536 × 1024`, Front + Back full-body turnaround, IP-clean original Werkschaft mascot).
- **Canonical Standing Official Master (Stage 1-B — Family A, Style D Lo-Fi Indie Zine Flat, D1 Street Scrunchie High Bun):** `ai-docs/assets/companion-pet/mascot-stage1b-standing-sd.png` (`1024 × 1024`, pure `#FFFFFF` background, `#1e2433` monoline ink, flat risograph-muted palette). Use this image as the visual style, line-weight, and palette anchor for all pose families, engine-shared props, and BYO packs; the canonical head size is the h28 head (§3a).
- **Engine-Shared Props (`1024 × 1024`, pure `#FFFFFF`):**
  - `prop-drone`: `ai-docs/assets/companion-pet/prop-drone.png` (compact ivory/navy mini-drone with amber rotor and glowing pixel visor; refreshed to Style D monoline flat in pack assembly; padded cleanly at ~`340/512` so it stays crisp and legible at rail scale).
  - `prop-mail`: `ai-docs/assets/companion-pet/prop-mail.png` (chunky ivory envelope with vermilion wax seal + amber pentagon stamp).
  - *Retired:* `prop-grab` is removed from built-in `drag_dangle` choreography (owner review 2026-11-22: pinch/hand overlay covered the silhouette and felt cluttered; dragging uses articulated `dangle` pendulum inertia alone).
- **Prior Pre-Style-D Pose References (Historical Staging Only — Superseded by Style D D1 Doll-Maker Spec):**
  - `mascot-stage1b-pose-b-typing.png`, `mascot-stage1b-pose-c-perched.png`, `mascot-stage1b-pose-d-dangle.png`, and retired `mascot-stage1b-pose-w-sidewalk.png`.
- **Palette Harmony:** Deep midnight navy (`#1e2433`), warm cream ivory (`#f2e5d4`), vermilion-coral (`#e2582c`), golden amber (`#e6aa34`), coral-peach hair (`#ec8468`), warm peach skin (`#f4cdb4`), and amber eyes (`#dfa040`).
- **Silhouette & Outfit Anchors:**
  - Messy coral-peach **high top bun** with wispy bangs and shoulder-grazing side locks, wrapped in a **pleated deep-navy streetwear fabric scrunchie with ochre-gold piping and a dangling gold pentagon charm on the side**, paired with cool half-lidded amber eyes and a tiny-fang smirk.
  - Off-shoulder cropped cream-ivory hoodie with golden-amber hood lining, drawstrings, **circular open-ring gold zipper pull**, deep navy shoulder trim, double vermilion-coral sleeve stripes, navy/amber ribbed cuffs, and a **clean ivory hoodie back**.
  - Dark midnight-navy inner crop top, suspender straps with gold buckles, cuffed dark navy cargo shorts with amber pocket trim, **left-thigh dark navy strap carrying a golden-amber pentagon keystone + dangling circular open metallic ring**, knee-high striped socks, and chunky streetwear sneakers.
- **CI Integration Rule:** Geometric Werkschaft brand motifs (open rings, pentagon keystone, chevron notch, 4-color palette) appear organically as streetwear hardware and trims — never pasted as a literal dark rounded-square app-icon badge.

## v3.1+ Doll-Maker Architecture & Fully Assetized `pack.json` Contract

Instead of fragile bare-skin limb articulation, side-view walk cycles, or hardcoded JS animation formulas, the companion engine follows the **Assetize-First, Expand-Grammar-Incrementally** principle (`58=a`, 2026-11-22): every timing curve, easing, stage choreography, prop trajectory, passive state, and drag-inertia parameter is expressible as declarative data in `pack.json`, with sensible built-in engine defaults and T0 backward-compatible grammar expansion whenever new expressive needs arise.

1. **Fixed Engine Primitive Layer (Code):** Only generic evaluators, real-time physical input integration, and security/structural invariants live in code:
   - Layer compositing modes (`static`, `semantic-split`, `semantic-split-frames`, `head-egg`)
   - Unified **Cubic-Bezier Easing & Keyframe Evaluator** driving part `motions`, whole-body `stageEffects`, and `propMotions`
   - Real-time cursor-velocity spring integrator for `pendulum-drag` feeding a live `physics` channel (`swing`, `swingVel`) into per-layer joint inertia (`swingWeight`, `swingLag`)
   - Safety-only Go `pack.json` validation (enforces `stand` presence, safe relative filenames, zero symlinks, size/numeric bounds, and **preserves unknown extension keys**, so future non-raster grammar additions stay T0; a field that references a new raster file is not T0 for an older binary, see [Install](companion-2d-runtime-history.md#install-validation-and-updates)).
2. **Open Asset & Timing Dictionaries (`pack.json`):** `poses`, `gestures`, `expressions`, `props`, `fx`, `hairs`, `outfits`, `eyesets`, `attachments`, `presets`, **`easings`**, **`motions`**, **`stageEffects`**, **`propMotions`**, **`physics`**, and **`passive`** are open registries with built-in starter defaults and declarative `fallback` chains.
3. **Declarative Scenario Registry (`scenarios`):** Built-in scenarios live as a starter data table (not hardcoded `switch` branches). Packs may override, disable (`"disabled": true`), or declare new pack-specific scenarios and easter eggs purely in `pack.json`.

### 1. Open `poses` & `gestures` Maps (4 Canonical Starter Poses + Launch Gesture)

Side-view walking (`W. Side-Walk`) is retired from v1/v3.1. Locomotion between landmarks uses **`hop-bounce`** arcs with anticipation-overshoot timing. `poses` is an open map (`stand` required; `typing`, `perched`, `dangle` recommended/optional; custom poses freely declarable with `fallback`). `gestures` is an open map (`cup_hands`, `wave`, `coffee`, `point`, `headrub`, or any custom ID). Every pose ID and gesture ID is a **column** a scenario can request; these top-level maps are the column registry, and outfit packs bind outfit-baked art to the same columns (§3a). The table below describes the layer composition of the legacy (and implicit single-outfit) stack:

| Starter Pose / Gesture ID | Visual Role | Layer Composition & Anchored Motion | Requirement & Fallback |
|---|---|---|---|
| **`stand`** (Family A) | Default resting, observation (`tool`), greeting, celebration, dispatch | Full headless standing body (`idle`), plus optional open `gestures` using **lineless shoulder caps** + `oscillate` / eased `keyframes` on `pivot` | **Required** (baseline for every pack) |
| **`typing`** (Family B) | Active lead `replying` text streaming only (separated from `tool` calls) | 3-layer stack: `z20` seated character (`semantic-split`), `z22` stationary untinted `prop-typing-desk` (`static`), `z24` alternating typing hands (`semantic-split-frames`, elbows pixel-locked) | **Recommended** (falls back to `stand`) |
| **`perched`** (Family C) | Sitting on left-rail divider, composer top (`user.typing`), or idle rest (`seatY`) | Seated upper torso + **separated left/right lower legs below the knee** driven by smooth out-of-phase continuous `oscillate` (`rotDeg: [-7, 7]`, `hz: 0.6`, `phase: 0 / π`) — **no stiff 2-frame snapping** | **Optional** (falls back to `stand`) |
| **`dangle`** (Family D) | Pointer drag-and-drop pick-up (`drag_dangle`) — **no `prop-grab`** | **Articulated hanging body**: separated torso, left/right arms, and left/right legs with shoulder/hip `pivot`s and subtle differential `swingWeight` / `swingLag` inertia driven by drag spring physics (not rigid slab rotation) | **Optional** (falls back to `stand` + gentle whole-body `pendulum-drag`) |
| **`cup_hands`** (Gesture) | Launching/receiving `prop-drone` (`subagent.spawn`/`done`) and `prop-mail` (`mail.send`) | Cupped-hands + lifted-shoulders arm layers with **"끙---차!" (anticipation dip → crisp upward lift → settle)** keyframe motion and explicit `handAnchor: [x, y]` so props visibly lift off from the character's palms | **Recommended** (falls back to `stand` + pose/default `handAnchor`) |

The layer compositions above describe the legacy stack. An outfit-baked column is one layer stack that articulates by mesh deform (§3b); it is not cut into separate limb layers.

### 2. Canonical Egg-Head, Open `expressions` Dictionary & Visible Prop Gaze (`0.0px` Silhouette Shift)

All poses share one standardized **canonical egg-head** (`head-egg-fill` + `head-egg-line`) positioned by each pose's `headAnchor: [x, y]` and `headScale` (see the [Uniform Head Scale Gate](companion-2d-runtime-history.md#mandatory-official-art--motion-craft-gates)). `expressions` is an open map unifying both expression tracks:

- **Track 1 — Live Idle & Parametric Recipes (11 Base Raster Layers):**
  - `eye-sclera`, `eye-iris-fill` (runtime tintable), `eye-iris-line`, `eye-frame-lower`, `eye-lid-cover-l/r` (skin-synced), `eye-lid-lash-l/r`, `eye-brow-l/r`, `mouth-idle`; optional `closedL`/`closedR` closed-eye stickers replace the open stack at the blink peak.
  - Irises clip cleanly to `eye-sclera` alpha and pan smoothly (`maxPan: [x, y]`, recommended `[9, 6]` in official art) toward cursor, flying `prop:drone`/`prop:mail`, active `#rail` row, or typing caret.
  - **Head follow tilt (`head.gazeTiltDeg` / `head.propGazeTiltDeg`):** Ambient cursor gaze applies a subtle head micro-tilt (default ~`1.5°`), while active `prop:*` tracking applies a clearly readable but restrained head follow tilt (default ~`6°`, pack-tunable) with snappier gaze easing so both pupils and head visibly follow flying drones and letters across the viewport.
  - Any custom expression entry without `"decal"` tunes `{ lid, lidL, lidR, brow, mouth, blinkHz, overlay }` on top of live eye tracking.
- **Track 2 — Full-Face Anime Decals (Instant Mood Swaps):**
  - Any expression entry with `"decal"` composites a face decal directly inside the exact `head-egg` mask (`0.0px` silhouette shift).

### 3. Hair & Runtime Raster Tinting (Fill / Line / Acc Split)

To preserve Style D's crisp `#1e2433` monoline ink while enabling instant runtime palette customization:

- Every tintable region is split into a **neutral white-base Fill mask** (`*-fill.webp`) and a **fixed dark-ink Line layer** (`*-line.webp`), plus optional untinted **Detail / Accessory** layers (`*-detail.webp`, `*-acc.webp`).
- At runtime, each Fill mask is multiplied by its target hex color on a cached offscreen `512 × 512` canvas (`multiply` + `destination-in`, keyed by `(assetId, colorHex)`).
- **Hair layers:** `hair-front-fill/line` (`z50`), `hair-back-fill/line` (`z10`, strictly behind body; may declare subtle `swingWeight` for drag inertia), and optional `hair-acc` (`z55`).
- **Synced Full-Body Skin & Outfit Channels:** `hair`, `eye`, `skin` (shared identically across `head-egg-fill`, `eye-lid-cover-l/r`, and every pose's `skinFill`), `outfitPrimary` (`jacketFill`), and `outfitAccent` (`accentFill`). The `fills` layer key (§3a) generalizes this to any named channel.

### 3a. Paper Doll: Head Set, Outfit-Baked Columns & Authoring Recipe

All keys below are optional sections under `ws-companion/v1`; a pack without `outfits` is an implicit single-outfit kit and renders `poses.<id>.layers` as before.

- **Head set vs. body set:** the head set (hair | eyes | attachments | colors) combines freely. The body set is an **outfit**: a map from column (pose and gesture IDs) to outfit-baked layers. Slot-level garment mixing and a shared base-body layering model (base library, garment split against base masks, joints, binds, z bands) are not part of this contract.
- **Outfit-baked column art:** each column's shipped body art already contains its outfit: `line`, outfit fills (`jacketFill`, `accentFill`, `fills`) and a pure-white `skinFill` tinted at runtime by `skin`, the same channel as the head egg and lid covers. No outfit paints skin, and there is no `shade` raster (Style D is flat and unshaded). The neck belongs to the body art and tucks under the head, because the head band draws above every body layer.
- **Shape:** `outfits.<outfitId>.{poses,gestures}.<column>` plus `outfits.<outfitId>.palette` and a pack-level `defaultOutfit`. A column entry carries `layers`, `headAnchor`, optional `handAnchor`/`seatY`, optional `feetPivot` and, for gestures, `replaces`. Omitted fields are inherited (judged by key presence) from the same-named top-level `poses.<column>`/`gestures.<column>` entry, which also supplies `pose` and `fallback`. That top-level entry is the **column registry**: scenarios, the director and allowed-ID validation read the top-level dictionaries, so a column bound only under `outfits.*` still needs one (it may be layer-less). `layers` is never inherited: the top-level `layers` are the default outfit's legacy projection, and a column is bound only when the outfit entry has `layers`. A second way to perform a motion (for example a slouching stand) is a further column ID with a `fallback` chain, not a variant of the same column.
- **Resolution:** requested column, then the active outfit's binding. An unbound column follows the column's `fallback` chain within the same outfit, including the implicit `stand` step. If nothing is bound, the compositor draws the legacy projection stack. It never borrows another outfit's column and never draws nothing.
- **Gestures are columns:** an outfit gesture column draws its own layers, and `replaces` removes layers of the same outfit's pose stack whose `id` or `slot` matches (`slot` matching applies only in outfit mode, so legacy stacks are byte-identical). An outfit that does not bind a requested gesture keeps the gesture's `pose` and anchors but draws no gesture layers; its `replaces` still applies only when the legacy gesture entry has no layers (a pure removal). A declared gesture `headAnchor` positions the head in outfit mode. A held prop is baked into the gesture column art or draws above the hands at `handAnchor`; there are no held-prop grips.
- **Anchors & registration:** each outfit column declares its own `headAnchor`; seated columns anchor lower with `headScale` `1.0`. `feetPivot` is lint-only registration; the engine keeps bounds-based alignment. An optional pack-level `registration: { headAnchor: [x, y], feetPivot: [x, y], tolerance?: px }` (default tolerance `4`; the h28 values are `[255, 184]` and `[256, 503]`, a BYO pack declares its own) is what `lintCompanionKit` compares against, using each column's resolved (declared or inherited) value: `stand` on both axes, every other column on x only. No `registration` means no drift findings.
- **Attachments:** top-level `attachments.<id> = { slot, bind: "head" | "body", layers, columns? }`. Slots: head `headdress` | `ears` | `accessory`, body `tail`; extendable with slot IDs matching `^[a-z][a-z0-9_-]{0,31}$`. One attachment per slot. A `head` binding uses the on-head transform. A `body` binding draws `columns.<column>.layers` for the gesture column first, then the resolved pose column, then falls back to `layers`. Hair `acc` stays the legacy hair-bound accessory. Default z by slot: `tail` 11, `ears` 45, `headdress` 56, `accessory` 57; an extended slot defaults to 57 when head-bound and 21 when body-bound; an explicit `z` wins.
- **Tint channels:** `fills: { "<channel>": "<file>" }` on any layer, each file tinted by `palette[<channel>]`. Built-ins: `skin`, `hair`, `eye`, `outfitPrimary`, `outfitAccent`; custom channel IDs match `^[a-zA-Z][a-zA-Z0-9_-]{0,31}$`. Precedence: built-in < pack `palette` < outfit `palette` < preset `palette` < user config. A channel with no color draws untinted. A `fills`-only layer or frame is valid only in the new sections (outfit columns, attachments); legacy `poses.*.layers` keep the v1 rule.
- **Eye sets:** `eyesets.<id>` takes the same keys as `head.eyes`, which stays the implicit default. The iris buffer follows the selected eye block. The optional `closedL`/`closedR` keys turn a blink into a two-frame sticker swap when both exist: at a blink value of 0.5, or a held lid of 0.95 on both sides, the sclera, iris, lid covers and lash are hidden and the plates drawn (drawn as authored, untinted; `frameLower` and brows stay). Without both plates, or on a one-sided wink, the lid slide stays. Register each plate also under `head.mouths` as an `eyeclosed-*` key (never drawn as a mouth) so an older binary still installs the pack, see [Install](companion-2d-runtime-history.md#install-validation-and-updates).
- **Presets & selection:** presets gain `outfit`, `eyes` (IDs), `attachments` (`{ "<slot>": "<id>" | "none" }`) and `palette` (`{ "<channel>": "#rrggbb" }`). Selection order is config key > preset > pack default (outfit: `defaultOutfit`, then the first sorted key; hair: the existing default-hair behavior; eyes: `head.eyes`; attachments: none; palette: pack `palette`). Attachments merge per slot and palette per channel across the sources, and `none` clears a slot. An ID the active pack lacks falls back to the preset. Outfit, hair, eye-set and attachment IDs match `^[a-z0-9][a-z0-9_-]{0,63}$`, and `none` is reserved. A wardrobe change clears the view, tinted and decal caches, and a live config broadcast re-dresses without a reload.
- **Old-daemon projection (T0):** every outfit pack keeps `poses.stand.layers` flattened from the default outfit, using only v1 raster keys (`line`, `jacketFill`, `accentFill`, `skinFill`, `detail`, `file`). An older daemon ignores the new sections, serves only the files it enumerates, and renders that projection.
- **Kit lint:** non-rejecting `lintCompanionKit` (never changes validation) reports a legacy-projection layer or frame whose only rasters are `fills`; an outfit that binds no `stand` column; an outfit column with no top-level `poses`/`gestures` entry; registration drift; mesh-deform findings (§3b); outfit, hair, eye-set and attachment IDs the config patterns cannot select; an attachment slot that does not match the slot pattern; and a pack defining the reserved attachment ID `none`.

#### Authoring recipe (per outfit)

1. **Starter scaffold:** the tracked official authoring scaffold (`ai-docs/assets/companion-pet/scaffold-upright.png`; its derivation source stays local), never shipped in any pack and referenced by no schema field, test or pack file: a neutral tee and shorts with a generic placeholder bob and face, redrawn upright and front-facing. The bob and face only balance outfit design.
2. **Dress** the starter outfit over the scaffold by image edit, keeping exposed skin a flat tint distinct from every outfit fill so light outfit parts stay separable.
3. **Redraw** the dressed asset into each pose and gesture; a dressed redraw keeps outfit details consistent where per-pose dressing drifts.
4. **Split skin:** flat skin color to a pure-white `skinFill` mask.
5. **Remove the head** by image edit into a headless column master: erase the head and hair and infill the collar, shoulder or hand they hid, so the neck tucks under the head anchor (the [Generative Edit Toolkit](companion-2d-runtime-history.md#generative-edit-toolkit-erase-and-infill) head-removal card). Nothing is cut apart.
6. **Assemble** with the head set and register the column (feet pivot, head anchor). Each articulated column then declares its mesh-deform regions on that headless master (§3b).

Articulated columns (`perched` knees, `dangle` hips and knees, the shoulder breath, the `typing` hand tap) keep the whole dressed redraw as one outfit-baked layer stack and move by **mesh deform** declared on the column (§3b); the redraw is never cut apart, so no wedge or hole opens at a joint and no overlap region needs repair. A pose or motion past the deform's safe range is an erase-and-infill edit of the column master shipped as an extra column or `frames` entry (see the [Generative Edit Toolkit](companion-2d-runtime-history.md#generative-edit-toolkit-erase-and-infill)). No split/assemble tool is committed: the pipeline is image-edit driven, and `lintCompanionKit` checks the assembled pack.

### 3b. Mesh Deform: Leg and Breath Articulation on Outfit Columns

An outfit column may declare an optional `deform`. The compositor deforms the column's composed body layers (line, outfit fills, tinted `skinFill`) together through a grid mesh (linear blend skinning), so `perched` knees, `dangle` hips and knees, a shoulder breath and the `typing` hand tap move without cutting the art apart. It is an additive pack field (T0): the Go validator ignores it and serves the bytes unchanged, an older engine renders the rigid column, and `lintCompanionKit` only warns.

```json
"deform": {
  "grid": [12, 16],
  "bones": {
    "hipL":  { "pivot": [235, 330], "region": [[200, 300], [260, 300], [260, 420], [200, 420]], "feather": 24, "motion": "dangle-hip-l" },
    "kneeL": { "pivot": [238, 410], "parent": "hipL", "region": [[200, 400], [260, 400], [260, 500], [200, 500]],
               "motion": { "oscillate": { "rotDeg": [-6, 6], "hz": 0.8, "phase": 0.17 } } }
  },
  "roll": { "pivot": [256, 184], "motion": { "oscillate": { "rotDeg": [-2, 2], "hz": 0.5 } } }
}
```

- **`grid`:** mesh columns and rows over the composed column's opaque bounds; default `[12, 16]`, each value clamped to `2..32`. Fully transparent cells draw nothing.
- **Bones:** at most 16 per column, ID `^[a-z][a-zA-Z0-9_-]{0,31}$`. `pivot` is in canvas pixels. `parent` is optional; a child's transform composes after its parent's, so a knee rotates after its hip. `region` is a polygon of at least 3 canvas-pixel points (at most 64 are read).
- **Weights:** a vertex has weight 1 inside the region and falls to 0 over `feather` px outside it (default 24, clamped `0..256`) on a smoothstep. Weights are normalized per sibling set (bones sharing a parent), and weight left over among top-level bones stays on the rest pose. A child blends its parent's chain transform `(1 - w)` against its own `(w)`, so a shin vertex inside both the `hipL` and `kneeL` regions takes the full knee chain, not a hip/knee average. Vertex weights are sampled on the grid and interpolated across each triangle, so keep a feather no tighter than about one grid cell.
- **Bone `motion`:** a named entry of `motions` (or a built-in alias) or an inline motion, evaluated like a layer motion. Only `tx`, `ty` and `rotDeg` apply (canvas pixels and degrees); scale channels are ignored. `swingWeight` / `swingLag` on a bone add drag inertia the same way a layer's do.
- **`roll`:** a rigid rotation of the whole composed stack (body, head, attachments and held props) about `pivot` (default the column's `headAnchor`, the neck point). Only `rotDeg` applies. It runs once, so it softens lines less than a mesh pass. The `stage` `physics.drag` pendulum is cursor-driven and cannot set an autonomous per-column amplitude and rate from `pack.json`, which is why the column declares `roll`.
- **Head:** the head set is not meshed; its anchor is displaced by the deform field at the column's `headAnchor`, so the head rises with the breath and stays seated on the neck.
- **Static vs. rigid layers:** the composed canvas holds the column's static layers only. Layers with `frames`, a motion track (`oscillate` / `keyframes`) or `swingWeight`, body attachments (such as `tail`) and gesture `replaces` removals are drawn rigidly at their own z and are never meshed. The meshed canvas draws at the **lowest z of its static layers**; a rigid layer whose z lies between static layers is unsupported and lint warns on it.
- **Per column, no inheritance:** each outfit pose or gesture column declares its own `deform` (a `deform` on a top-level registry column is ignored, and lint says so). A gesture column's own static layers mesh under its own `deform`; only the layers it `replaces` on the pose column are removed. `roll` comes from the gesture column's `deform` when that column declares one, else from the pose column's; the head displacement follows the `deform` of the column that supplies the head anchor.
- **Cost:** a column with no `deform`, or whose bones are all at rest, draws as a single rigid `drawImage`. A deformed frame costs one clipped, 0.5 px-expanded affine `drawImage` per moving triangle, plus one clip for the still cells.

#### Safe amplitudes (probe-measured)

Measured on the D1 outfit sheet with linear blend skinning on a grid mesh: folds 0 and no alpha holes inside these ranges. Only the rows marked *engine-verified* were re-checked by the engine's own captures (the synthetic fixture); the rest are labelled **probe-measured, not engine-verified**.

| Motion | Safe range | Status |
|---|---|---|
| `perched` / `dangle` knee | ±10° | probe-measured, not engine-verified |
| hip | ±8° and ±15° | probe-measured, not engine-verified |
| `dangle` legs with whole-body roll | ±6° legs, ±2° roll | engine-verified (±10° / ±4° is borderline: the line thins to 0.59×) |
| shoulder breath on `stand`, `typing` (hands pinned) | up to +4 px (512-canvas units) | engine-verified |
| shoulder breath on `coffee` (hands pinned) | up to +2 px | probe-measured, not engine-verified |
| shoulder breath on other columns | +2 px | probe-measured, not engine-verified |
| `typing` hand tap | 1 px alternating, one bone per hand, opposite phases | probe-measured, not engine-verified |
| shoulder rotation (±25°) | **unsupported**: no torso is drawn behind the sleeve | use an erase-and-infill edit |

"Pinned" means the hand regions carry no breath motion: each hand is its own bone, or lies outside every breath region. The official pack's starting values (`dangle` legs ±6° with roll ±2°, breath +4 px on `stand` and `typing`, +2 px on `coffee` and the other columns) are `pack.json` values, never hardcoded in the engine.

#### Region authoring

1. **Author on the headless column master**, not on the dressed head: remove the head by image edit first (§3a recipe step 5), then draw each region on that master.
2. Keep the shorts hem anchored: the hip region ends above the hem and the hem sits in no leg region's falloff.
3. Keep the shin region's notch above the shoe collar so the sock and shoe do not shear.
4. Feather the knee and hip regions into each other so the child's weight reaches 1 inside the shin.
5. **Preview** at the manual's preview sizes (at least 160 px and 240 px) at rest and at the extreme of each motion, looking for seam hairlines, tears and thin lines.
6. A pose or motion past the safe range, or a seam the deform leaves, is **not** fixed by adding bones or cutting segments: use the [Generative Edit Toolkit (Erase-and-Infill)](companion-2d-runtime-history.md#generative-edit-toolkit-erase-and-infill) on the column master and ship the result as an extra column or a `frames` entry.


Continued in [historical pack and runtime behavior](companion-2d-runtime-history.md).
