---
summary: Maintain the dashboard settings catalog, adapter declarations, and translations together so every supported setting remains inspectable.
---

# Dashboard Settings Catalog

Update the settings catalog when a key changes in the MCP registry or an
adapter manifest. Put the row in the section a user would look for it, choose
a control that matches its value and selectors, and add its label and
description to all dashboard locale tables. The drift test compares the
explicit catalog against the registry and all three embedded manifests in
both directions.

Use the daemon's packaged wsflow manifest and its conservative defaults
when inspecting an adapter. Run the package-assets generator after changing
a canonical manifest. Its check and package tests verify that a standalone
daemon has the same declarations without an installed adapter.

The page projects per-layer availability and scope restrictions from the
snapshot. The control needs both the exact selected override and the
effective value because a higher layer or harness bucket can win. Keep
labels and help text in the dashboard locale tables so MCP listing responses
retain their existing contract.

A repo edit becomes a draft proposal for the selected worktree's lead,
or a patch the user can copy. Profiles use the server-redacted snapshot for
the card and raw JSON. Prompt diffs compare the packaged seed with the
editor in memory. The planned Git Sync Layer tracks
`261119-feat-ws-config-git-sync`.

From the repository root, check generated assets and the registry and
translation references.

## Adding or Changing a Setting Key

Follow this checklist whenever a `wsconfig` key is added, renamed, or changes
type or selectors:

1. **Declare the key in its canonical source.**
   - Core keys:
     - `agents-plugin-tool/internal/mcp/config_registry.go`
     - `agents-plugin-tool/internal/mcp/config_registry_tail.go`
     - `agents-plugin-tool/internal/mcp/config_registry_lookup.go`
     - `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`
     - `agents-plugin-tool/internal/mcp/computer_use_config.go`
   - Adapter manifests:
     - `agents-plugin-wsflow/config-manifest.json`
     - `agents-plugin-wsflow/agy-config-manifest.json`
     - `agents-plugin-wsflow/dashboard-config-manifest.json`
   - After editing any canonical manifest, regenerate embedded daemon assets:
     `python3 agents-plugin-tool/scripts/generate-package-assets.py`

2. **Add or update the UI catalog row** in
   `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`:
   ```json
   {
     "key": "workflow.lang",
     "section": "workflow",
     "control": "text",
     "label": "js.settings.key.workflow.lang.label",
     "description": "js.settings.key.workflow.lang.description",
     "selectors": []
   }
   ```
   - **`key`**: exact key, or `<prefix>.*` for a wildcard family (for example `preference.*`, `agent.profile.*`).
   - **`section`**: one of `workflow`, `agents`, `tiers`, `tier_routing`, `account`, `execution`, `compaction`, `review`, `prompts`, `hosted`, `claude`, `agy`, `dashboard`, `appearance`, `companion`. Keys starting with `claude.`, `agy.`, or `dashboard.` **must** use that adapter name as `section` (except `dashboard.companion*` keys, which use `"section": "companion"`, with the single named exception `dashboard.companion_messenger_theme` in `"section": "appearance"` documented below). `tier_routing` is its own page: the `agent.tier_routing` graph editor renders first, above the `agent.tier_routing_expose` and `agent.reject_bare_spawn_tier` toggles and `agent.tier_routing_guidance` textarea (catalog order decides; `agent.tier_routing_dynamic` and `agent.tier_routing_dynamic_classifier` remain reserved there with `"surface": "unimplemented"`), and a stored value of the deprecated `agent.tier_aliases` (surface `deprecated`) appears there only as a clear banner. The Companion left-rail group maps catalog `"section": "companion"` entries onto three machine-wide sub-pages (`companion`, `companion_avatars`, `companion_soul`), hides the scope precedence strip and filter bar, and forces writes to `scope: "global"`. The tier routing editor follows the Settings page's unified scope selection (`{scope, target, context}`) with no per-card scope switch: `global` edits the machine-wide graph (sending the selected workspace's worktree settings ID in `context.worktree` so the server can report `project_override` and bundle-removal preconditions for that workspace without setting `target`), `project` edits the selected workspace's per-clone project file (passing its workspace settings ID as `target`), `builtin` is read-only, and `repo`/`session` render a read-only unsupported-scope guidance banner with navigation links to Global and Project without issuing a `/api/config/tier-routing` request. The single-row slim editor header shows compact scope identity with a precedence tooltip (`<workspace>` > Global > Package defaults), subtle `agent.tier_routing` metadata, a truncated save path (full path on hover), an attention-only status badge for a project override, shadowed global value, or validation error (hidden when valid and unshadowed), and right-aligned Transfer, Reset, and scope-navigation controls where applicable. A project-scope `agent.tier_routing` replaces the global routes wholesale where `agent.spawn` runs (precedence `<workspace>` > Global > Package defaults); editing an inheriting project copies the global graph silently on the first edit, and Reset stages the unset of the project layer as an undoable draft that Save commits through `/api/config/reset`. The project value alone may carry a `bare` map that re-points bare sizes (`{"bare":{"large":"claude.large"}}`), edited in a project-only 2x2 row card (inline select, `x` reset, drag port onto a harness, size chip, or bundle); a global draft refuses it. The graph uses Option A name-first visual encoding: left kind and destination-hue indicators, color-coded wires, a below-node smart tooltip, and an interactive destination legend strip with hover preview, click-to-pin highlighting, and a compact kind/exception key. Dynamic routes display harness-neutral labels (`Caller bundle or harness`, `Root lead bundle or harness`); the UI has no simulation selector toolbar, while backend optional `harness` / `lead_harness` and `caller_bundle` / `lead_bundle` API parameters remain supported. A node with an explicit `@caller`/`@lead` pointer shows a Bundle first inspector section listing, per visible bundle, which sizes stay on that bundle and which fall back to the harness, read from the view's per-bundle `dynamic` preview. A unified `Caller` palette card sits alongside `@lead` (`Root lead`), with a secondary inspector toggle for project `bare` bypass (`@caller`). The drag-and-drop surface (5px threshold, rubber band, invalid targets dimmed with a reason toast, Esc cancels) keeps floating inspectors and creation forms below their triggers to preserve canvas width. In the node inspector, per-size exceptions sit behind a switch: it is on while the edited scope stores any (packaged size defaults do not count), opening it writes nothing, and turning it off with stored exceptions asks first and clears them as one undoable edit. The default pointer and each size choose Tier or Concrete independently, and a size can also follow the default. Incomplete concrete input stays in editor state and reaches the draft only once it is valid. A concrete model is stored as an ordinary single-slot Global bundle named `ws-pin-<id>`, with no schema or save-route difference: every dashboard bundle list hides it (agent-facing token lists are outside this editor and still carry it), except that a select keeps a pin that is its own stored value (a companion's model, or a project bare size). Group and bundle names cannot use the prefix, and the pointer is labelled with its harness, provider (when there is one), model, and effort. Editing a pin that several pointers share copies it first. Only Global scope authors concrete models; project scope shows them read-only with a link to Global and can switch the pointer to Tier or Follow default. The editor deletes a pin it created once no draft pointer names it, but keeps a saved one, because a project it has not loaded may still point at it. A pointer whose pin is missing keeps its stored value and shows as unresolved. Read and write pins through `window.WsTierPins` (`frontend/src/tier-pins.ts`); without that module the editor offers ordinary bundles only. The editor is split across `dashboard-settings-tiers-{model-reach,model,graph-layout,graph,tip,drag,inspector-helpers,inspector,badges,bundle-ops,bundle-matrix,bundle-modal-controls,bundle-modal-render,bundle-modal}.js`, `dashboard-settings-tiers.js`, and `dashboard-settings-tiers{,-tokens,-graph,-bundle}.css`. On every Settings section at project scope, whenever `snapshot.legacy_copy` is present on a clone's project config file, `frontend/src/settings-project-notice.ts` renders an inline notice showing the legacy source path and copy date with a confirmed "Clear project overrides" action (`POST /api/config/project/clear`) and a "Keep" action (`POST /api/config/project/keep`), refreshing the snapshot after either action. The `agents.tier` matrix shows a stored harness-own row whose backend names another harness as that harness's own backend (the harness `agent.spawn` launches), so saving the displayed row works.
   - **`control`**: enforced daemon-type mappings are `boolean` -> `toggle`, `integer` -> `number`, `enum` -> `choice`, `tier` -> `tier`; specialized controls are `text`, `textarea`, `threshold`, `prompt`, `profile` (for `agent.profile.*` / `worktree.profile.*` under `agents` / `execution`, respectively), and `tier_routing` (the `agent.tier_routing` graph editor in `dashboard-settings-tiers.js`, which draws and previews the graph through `/api/config/tier-routing` and saves through the ordinary set/reset routes; its catalog rule sets `Editable` so a structured key is not shown read-only), and `werk_endpoints` (the Account section reads the global `agent.werk_endpoints` projection and writes one endpoint through `/api/account/endpoints`). Add `"unit"` when displaying a numeric unit.
   - **`surface`** (optional): names the UI that renders the row when it is not the settings panel. Allowed values are `"deprecated"`, `"unimplemented"`, `"voice"`, `"extensions"`, and `"tier_routing"`; an absent field means the settings panel (including specialized section renderers such as `dashboard-settings-companion.js` for the `companion` section). The panel skips a row with a surface (`sectionEntries` in `dashboard-settings.js`), and settings search (`dashboard-settings-search.js`) explicitly skips `"deprecated"`, `"unimplemented"`, `"tier_routing"`, and `"appearance"` (whose dedicated renderer owns both its panel and search entries). `"deprecated"` names no UI, so deprecated alias keys (`dashboard.companion_mode`, `agent.tier_aliases`, `workflow.profile`) stay declared, cataloged and inspectable through `config.list` without a control. `"unimplemented"` is the T0 reservation pattern for keys whose feature or UI is not yet shipped (`agent.tier_routing_dynamic`, `agent.tier_routing_dynamic_classifier`): keep existing `section` and `subgroup` metadata intact in `dashboard-settings-catalog.json` (so promoting them later only requires removing `"surface": "unimplemented"`), and mark the `configKeyEntry` in `agents-plugin-tool/internal/mcp/config_registry.go` with `Unimplemented: true` (which implies `HideFromDiscovery`, omitting the key from `config.list` and `lead-tune` while keeping direct `config.tune` writes working for dev/dogfood testing). Do **not** add any new JSON field to `agents-plugin-wsflow/*config-manifest.json` (`configManifestKey` uses `DisallowUnknownFields()`, which would create a T3 compatibility boundary). The voice and extensions surfaces render in their dedicated panels. The `"tier_routing"` surface reserves `agent.tier_routing_badges` (bundle defaults, also used as fallback when a session's tier size is missing) and `agent.tier_routing_tier_badges` (per-slot background color overrides — `inherit`, `harness`, or `custom` `#RRGGBB` color only — on multi-tier bundles) for the Global bundle editor inside the tier routing graph; neither has an independent settings row or search entry. The Global graph revision covers `agent.tier_routing` and both sibling badge keys, and a Global save may carry optional complete `badges` and `tier_badges` objects alongside `bundle_rename` for one atomic write (omitting either syncs bundle renames and deletes across the retained key, while `{}` clears it). Optional `subgroup` IDs use lowercase words separated by hyphens to organize rows within a section. Legacy `profiles` links resolve to `execution`. The row still lives in this catalog with its section, control, and i18n strings, so the registry/manifest comparison and inspectability are unchanged. Do not use another `section` value merely to hide a row from the panel (dedicated section renderers such as `appearance` own their panel and search surface explicitly). The drift test (`dashboard_settings_ui_catalog_test.go`) rejects any other surface value, so a new surface needs its allowed value added there and its renderer.
   - **`selectors`**: must match the daemon entry's selectors exactly (for example `[]` or `["harness"]`).
   - **`label` / `description`**: distinct i18n IDs starting with `js.settings.key.` (convention: `js.settings.key.<key>.label` and `js.settings.key.<key>.description`).

3. **Add translations** for both `label` and `description` to every dashboard
   locale table under `agents-plugin-tool/internal/wsi18n/tables/` (`en.json`,
   `ko.json`, and any additional locale tables).

4. **Verify drift and asset parity** from the repository root:

```sh
python3 agents-plugin-tool/scripts/generate-package-assets.py --check
go -C agents-plugin-tool test ./internal/mcp ./internal/wsi18n ./internal/wspackage -run 'Settings|Manifest'
```

The named companion-section exception is `dashboard.companion_messenger_theme`: its choice row belongs to `appearance`, where the dedicated gallery renders it. Both companion-section catalog checks exempt this key; the companion panel row inventory excludes it.

The `scenery` sidebar section (listed under Appearance) is a page-level view, not a catalog section. Its rows are the `dashboard.companion_stage_scene*` and `dashboard.companion_window_mode` keys, which stay in catalog section `companion` so the drift rule that pins `dashboard.companion*` keys there holds; `WsSettingsCompanion.sceneryKeys` routes them to the Scenery panel, and its Weather and ShaderPack cards come from their own modules. A new section id must be added to the page's section list and nav group, `allowedUISettingsSection` (`daemon_dom_ui.go`), the `open_settings` enum in `17_daemon.d.ts` with `tools_generated.go` and the tool golden regenerated, and the `js.settings.section*`/`search.panel` keys in every locale table.
