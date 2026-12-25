# Companion Pet Rigging: Historical 2D Schema Field Reference

Archived from `ai-docs/manuals/companion-pet-rigging.md`
(`## Historical 2D schema field reference`) during the 2026-12-25 doc audit
(phase 3). Retired `ws-companion/v1` provenance only; the live manual covers
`ws-companion-vrm/v1`. See also [historical art and rigging](../ref/companion-2d-art-history.md)
and [historical pack and runtime behavior](../ref/companion-2d-runtime-history.md).

## `pack.json` Field Reference (Names Used by the Schema)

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
