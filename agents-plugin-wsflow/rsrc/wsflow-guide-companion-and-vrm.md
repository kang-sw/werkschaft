---
guide_summary: Companion levels, Brain vs Puppeteer roles, step-by-step VRM avatar replacement, VRoid Studio and Hub tips, format/size limits, pack sources, Soul/memory, and Rig Studio boundaries.
---

# Companion, VRM Avatars, and Rig Studio

Reference for Companion activation levels, Brain vs Puppeteer responsibilities,
replacing or authoring 3D VRM avatars, pack sources and limits, Portable Soul
memory, and Rig Studio boundaries. Inspect live values with `config.get` or
`config.list`, and open the matching Settings page with `daemon.ui`
(`open_settings` with `companion`, `companion_avatars`, `companion_soul`,
`appearance`, or `scenery`).

For the full Settings section map and HTTP API overview, read
`infra.read(name: "wsflow-guide-werkschaft-product")`.

## Companion Levels and Roles

All Companion settings live in **Global** scope (`dashboard.companion_*`).
`dashboard.companion_enabled` and `dashboard.companion_mode` are deprecated
aliases of `dashboard.companion_level`.

- **`dashboard.companion_level`:**
  - `off`: Companion disabled (no Messenger Brain, no 3D avatar stage).
  - `messenger`: Companion Messenger, Full Lead (Brain), and Soul/Episodes
    memory run without the 3D avatar stage or Puppeteer.
  - `avatar`: Messenger plus the 3D VRM avatar stage (once a VRM pack is
    selected in `dashboard.companion_pack`) and optional Puppeteer.
  - Note: 3D stage scenery (`Settings > Appearance > Scenery`, section ID
    `scenery`, keys `dashboard.companion_stage_scene*`,
    `dashboard.companion_window_mode`, `dashboard.weather_*`) runs independently
    at any companion level.
- **Full Lead (Brain, `dashboard.companion_work_tier`):** powers Companion
  Messenger chat, background delegation, live UI guidance (`daemon.ui`), and
  Companion memory (`companion.recall_memory`, `companion.remember_soul`,
  `companion.remember_episode`). Stage choreography tools (`companion.face`,
  `companion.motion`, `companion.speak`) are intentionally unavailable to the
  Brain; leave avatar expressions and motion to the stage.
- **Stage Rules and Puppeteer (`dashboard.companion_director`, `dashboard.companion_body_tier`):**
  - `rules`: built-in stage rules drive expressions, gestures, phone posture,
    and reactions with zero extra model calls.
  - `agent`: adds a lightweight Puppeteer for visual overrides and stage
    dialogue alongside the rules, rate-limited by
    `dashboard.companion_agent_cooldown_seconds` and
    `dashboard.companion_agent_hourly_cap`.
  - Check current mode, limits, and defaults with `config.get` / `config.list`.

## Step-by-Step: Replacing or Adding a VRM Avatar Model

### 1. Quickest Path — Direct `.vrm` Upload (No `pack.json` or `.zip` Needed)

1. Open **Settings > Companion > Avatars & Packs** (`daemon.ui`
   `open_settings`, section `companion_avatars`, **Global** scope — pack
   management is read-only in non-global scopes).
2. In **Add an avatar**, drag and drop a `.vrm` file onto the dropzone or click
   to browse (`POST /api/companion/packs/import-vrm`). The daemon validates the
   binary and automatically wraps it into a local VRM pack with a generated
   `pack.json` — no manual manifest or `.zip` packaging is required.
3. Keep **Activate right after import** enabled so `dashboard.companion_pack`
   switches to the newly imported pack ID automatically.
4. Check `dashboard.companion_level` via `config.get` or **Settings > Companion
   > General** (`companion`) and set it to `avatar` if it is currently `off` or
   `messenger`.
   - **Important:** Settings upload updates `dashboard.companion_pack` only; it
     does not change `dashboard.companion_level`. (By contrast, Home
     Onboarding's **Bring your own `.vrm`** flow sets both
     `dashboard.companion_pack` and `dashboard.companion_level = avatar`.)

### 2. Where to Get or Author `.vrm` Models

- **VRoid Studio** (`https://vroid.com/studio`): create or edit a 3D character
  and export directly as `.vrm`.
- **VRoid Hub** (`https://hub.vroid.com/`): browse and download community
  `.vrm` avatars. Always check the model's download permission and license
  terms before importing or sharing.
- **Custom VRM exporters:** Blender (VRM Add-on), Unity (UniVRM), or other
  tools exporting standard binary GLB v2 `.vrm`.
- Both the Home Onboarding Companion setup step ("Bring your own `.vrm`") and
  the Settings `.vrm` dropzone display built-in VRoid Hub and VRoid Studio
  discovery links.

### 3. Format and Runtime Compatibility

- **Supported container and spec:** binary GLB v2 `.vrm` declaring **VRM 1.0**
  (`VRMC_vrm`) or **VRM 0.x** (`VRM`).
- **Runtime:** `@pixiv/three-vrm` 3.6.0 (and `@pixiv/three-vrm-animation` 3.6.0
  for `.vrma` clips). VRM 0.x models are automatically rotated
  (`VRMUtils.rotateVRM0`) so 0.x and 1.0 models face the same world direction.
- **Expressions:** automatic expression detection scans preset and custom
  expression maps, including VRoid fallbacks (such as
  `surprised` -> `Surprised` -> `Fcl_ALL_Surprised` -> `oh`+open-eyes, and
  VRoid `Fcl_EYE_Joy` eye-only smile). Custom packs can override mappings via
  `expressionMap` in `pack.json`.

### 4. Size Limits and Re-upload Behavior

Limits are enforced on actual unpacked bytes:

| Limit | Value |
|---|---|
| One `.vrm` model file | 32 MiB |
| One `.vrma` animation file | 4 MiB |
| One thumbnail (`.png` / `.webp`) | 2 MiB (max 4096 px width/height) |
| One pack directory (total) | 40 MiB |
| All installed local packs (total) | 128 MiB |
| Installed local packs (count) | 32 |
| Custom remote sources (`dashboard.companion_sources`) | 16 URLs |

- **Re-uploading the same filename:** Settings direct upload derives a slug
  from the filename and appends `-2`, `-3`, ... whenever that pack ID already
  exists — it creates a separate local pack instead of overwriting in place
  (passing an occupied explicit `id` returns HTTP 409). When replacing an
  avatar, hold-to-confirm delete on the old pack row in **Installed Packs**
  (`POST /api/companion/packs/{id}/uninstall`) after activating the new one.

## Escalation Paths: Official Cast, Sources, `.zip` Bundles, and Manual Packs

- **Official cast:** browse the built-in `official` source in **Settings >
  Companion > Avatars & Packs** (or Onboarding) to install the official VRM 1.0
  avatars (`Hana`, pack ID `hana`; `Suho`, pack ID `suho`). Official packs are
  downloaded only on click and verified by SHA-256.
- **Remote marketplace sources (`dashboard.companion_sources`):** add up to 16
  `https:` git repository URLs (optional `#ref`) or direct `.zip` URLs holding
  `marketplace.json` (`ws-companion-marketplace/v1`). Sources are fetched and
  updated only on explicit user action (no background fetches); updates compare
  content hashes rather than version strings alone.
- **Local `.zip` bundles:** expand **Advanced** in `companion_avatars` to
  validate (`POST /api/companion/packs/validate`, dry-run preview) and import
  (`POST /api/companion/packs/import`) a local marketplace `.zip` containing
  `marketplace.json` and one or more packs.
- **Manual pack folder:** create `~/.ws/companions/<pack-id>/` (or
  `$WS_CONFIG_HOME/companions/<pack-id>/`) with `pack.json`
  (`ws-companion-vrm/v1`), the `.vrm` model, and optional thumbnail, `.vrma` or
  `clips-v2/` animations, and `stateMachine` script. Hand-created folders
  without an install record (`.ws-install.json`) are never overwritten or
  deleted by source installs.
- **Full authoring references:**
  - Read `infra.read(name: "companion-pack-authoring-guide")` for the complete
    single-source pack and marketplace specification (also served at
    `/api/companion/authoring/guide.md` alongside `pack.schema.json` and
    `marketplace.schema.json`).
  - Read `convention.read(name: "ws-companion-anim-clip")` for Clip V2
    animation format and authoring rules.

## Rig Studio (`/companion/studio`) and Boundaries

Open Rig Studio from the Active Avatar card in **Settings > Companion > Avatars
& Packs** (`?pack=<id>`, or `?pack=<id>&tab=sm` for the state-machine tab). Rig
Studio is available for installed VRM packs (not builtin/non-VRM entries).

- **What Rig Studio does:** authors and previews Clip V2 animations
  (`clips-v2/<key>.clip2.json`), imports `.vrma` clips, adjusts pose/calibration
  and expression/spawn beats, edits and simulates pack `stateMachine` scripts,
  supports hosted co-authoring, and exports packs
  (`/api/companion/packs/{id}/export.zip`).
- **Editing official or remote packs:** remote and official packs open
  read-only; fork the pack to a local copy (`POST /api/companion/packs/{id}/fork-local`)
  before saving clip or state-machine changes.
- **What Rig Studio does not do:** it cannot edit `.vrm` 3D meshes, textures,
  materials, blendshape geometry, or skeleton bone hierarchies. Modify those in
  an external VRM authoring tool (VRoid Studio, Blender, Unity) and re-import
  the updated `.vrm`.

## Persona, Soul, and Memory (`companion_soul`)

Managed in **Settings > Companion > Soul & Memory** (`companion_soul`, Global
scope):

- **Soul identity (`dashboard.companion_soul`):** auto-seeded from the active
  pack's starter persona on first use without overwriting an existing Soul.
- **Tabs:** **Soul** (`persona.md` with embedded official presets and an
  8,192-byte launch-prompt budget meter, `profile.md`, recent shards),
  **Approvals** (held memory writes awaiting confirmation), **Episodes**
  (machine-local project summaries), and **Sync & Backup**
  (`dashboard.companion_soul_dir`, plus ZIP export and import).
- Check current Soul ID, directory path, and defaults with `config.get` /
  `config.list`.
