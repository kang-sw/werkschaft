---
title: "티어 라우터 커스텀 2글자 번들 아이콘·전용 폰트 서브셋 및 전역 배지 표시"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 341d6ca10896cdbd
sage-review-design-reviewed: 341d6ca10896cdbd
---

# Tier Router Custom 2-Character Bundle Icons, Dedicated Font Subset, and Global Badge Display

## Background

Tier routing bundles currently lack custom visual identifiers on `.hb` harness badges: all sessions and subagents routed through a bundle display only the underlying harness's default icon, making it hard to distinguish which tier-routing bundle a session or subagent came from at a glance. Additionally, `Nunito-ExtraBold-subset.woff2` (`WsHarnessBadge` in `internal/wsdashboard/harness_font.go`) only maps 18 characters (`ClPioAg?0123456789`; 19 glyphs including `.notdef`, verified from the embedded WOFF2 cmap and glyph order; `agents-plugin-tool/internal/wsdashboard/assets/harness-font/README.md`), which cannot render arbitrary 2-character alphanumeric bundle badges without falling back to system fonts.

This ticket introduces customizable 2-character bundle badges with color presets and custom `#RRGGBB` colors, expands the embedded `WsHarnessBadge` font subset to cover all `[A-Za-z0-9?π]` glyphs, propagates T0-transparent `tier_bundle` provenance to agent records and dashboard views, and renders the custom badges across both the Tier Router Settings UI and global dashboard surfaces.

## Decisions

- **(3109)=a — Separate Global-only T0 key `agent.tier_routing_badges`:**
  Store custom 2-character bundle badges in a separate Global-only T0 structured config key `agent.tier_routing_badges` with schema `{ "<bundle-slug>": { "text": "^[A-Za-z0-9]{2}$", "color": "^#[0-9a-fA-F]{6}$" } }`, leaving `agent.tier_routing` (`ParseTierRouting` with `DisallowUnknownFields()`) unchanged to preserve T0 patch compatibility.
  - *Rejected:* Embedding badge fields inside `bundles.<name>` (would fail `DisallowUnknownFields()` in older binaries and trigger a T3 minor-bump lockout).

- **(3110)=a — Global badge display, presets/picker, tooltip attribution, and automatic fallback:**
  Display custom 2-char bundle icons across BOTH the Tier Router Settings UI (bundle matrix, edit modal, reference dropdown, tier picker) AND Dashboard global surfaces (session rail, subagent cards, composer). Show the actual execution harness in the tooltip; provide 8 color presets + a custom `#RRGGBB` color picker + reset; fall back automatically to the default harness `.hb` icon when the bundle is deleted or when model/harness/effort is manually overridden away from the bundle slot.
  - *Rejected:* Settings-UI-only badge display.

- **(3122)=ok — 64-glyph `Nunito-ExtraBold-subset.woff2` expansion:**
  Expand `Nunito-ExtraBold-subset.woff2` (`WsHarnessBadge`, `internal/wsdashboard/harness_font.go`) from 18 mapped characters (19 glyphs including `.notdef`; `ClPioAg?0123456789`, 2,184 B; `agents-plugin-tool/internal/wsdashboard/assets/harness-font/Nunito-ExtraBold-subset.woff2`) to 64 glyphs (`A-Za-z0-9?π`, est. ~4–6 KB, layout features off) so all `[A-Za-z0-9]{2}` custom badges, `?`, and legacy `pi` (`π`) render in a single unified typeface (served via hash-versioned URL `harness-badge-<hex(sha256_bytes[:6])>.woff2` that auto-invalidates on byte change; the suffix is 12 hexadecimal characters, `agents-plugin-tool/internal/wsdashboard/harness_font.go#L27-L30`).
  - *Rejected:* 63-glyph `A-Za-z0-9?` subset leaving `π` on system font fallback.

- **(3123)=ok — Global-only config registration and atomic rename/delete sync:**
  Register `agent.tier_routing_badges` as a Global-only T0 structured key across `wsconfig`, `config_registry.go`, `config_structured.go`, `config_tier_routing.go`, `config_tuning_catalog.go`, `dashboard_settings_config.go`, `dashboard-settings-catalog.json`, and all 11 `internal/wsi18n/tables/*.json` locale tables (excluded from manifests per the `agent.*` reserved prefix). Synchronize `bundle_rename` and bundle deletion atomically inside `POST /api/config/set`'s `TierRoutingAt` fence and single `updateConfigFile` lock.
  - *Rejected:* Project-scope allowance or separate non-atomic two-step writes.

- **(3124)=ok — T0 `tier_bundle` provenance propagation and override clearing:**
  Propagate T0 additive `tier_bundle` (`omitempty`) provenance:
  - Subagents: `routedBundle` -> `SpawnSpec` -> `wsagent.Record` / `State`.
  - Modal leads: `leadBody` -> `leadRequest` -> `LeadOptions`.
  - RAM projection via `AgentRecordSnapshot` / `wslive.Event` / `Agent` and `RailRow` / `SessionView`, joining existing `AgentMeta` with a once-per-page cached badge map (zero extra file I/O per row).
  - Clear `tier_bundle` when `settingsRequest` overrides model or effort (`internal/wsagent/http.go#L127-L139`) or when `Runner.SwitchHarness` / `POST /agents/<id>/harness` switches harness (`internal/wsagent/harness_switch.go#L47-L63`) away from the bundle slot.

- **(3141) [auto-confirmed: technical] — Flat Global slug badge lookup for Project-shadowed bundle names:**
  Join `tier_bundle` directly against the once-per-page cached Global `agent.tier_routing_badges` map by bundle slug rather than suppressing badges per project when a Project `agent.tier_routing` defines a bundle shadowing a Global slug (`agents-plugin-tool/internal/wsconfig/tier_routing.go#L957-L970`, `tier_routing_scope.go#L79-L83`). A Project bundle sharing a Global slug inherits that slug's Global badge, preserving visual continuity and `(3124)=ok`'s zero-extra-file-I/O multi-project rail projection; Project-only slugs absent from `agent.tier_routing_badges` fall back automatically to the default harness `.hb` icon.
  - *Rejected:* Per-project shadow suppression (would require loading each project's `agent.tier_routing` during global rail rendering, violating zero per-row file I/O, or dropping `tier_bundle` provenance on project-routed spawns).

- **(3142) [auto-confirmed: technical] — Rename record retention, external-edit orphan hygiene, server-validated lead provenance, and canonical `.hb` carrier:**
  - *Existing records on bundle rename:* Existing `wsagent.Record.TierBundle` values are not bulk-rewritten when a bundle is renamed; those historical sessions automatically fall back to the default harness `.hb` per `(3110)=a` (zero disk churn across closed/inactive records).
  - *MCP/CLI edit sync:* Bundle deletions or renames routed through `config.tune` / `config_tier_routing.go` also prune or sync affected `agent.tier_routing_badges` entries so recreating a deleted slug never inherits an orphaned badge.
  - *Lead provenance & scope:* The server validates client-supplied `leadBody.tier_bundle` against the resolved bundle slot rather than blindly trusting client input; the Tier Router Settings badge editor is shown only for Global bundles (not Project-scope bundles, per Global-only `(3109)`/`(3123)`).
  - *Canonical `.hb` styling & atomic multi-key write:* Carry custom 2-char badge text and contrast-aware colors on canonical `span.hb` via a data attribute (read by CSS `attr()` on `.hb::before`) plus CSS custom properties — no separate JS map or bespoke chip class (preserving Prior Decisions `dddec48bf` and `261207`). Add a multi-key atomic writer under one `updateConfigFile` lock so `agent.tier_routing` and `agent.tier_routing_badges` commit atomically (`config_routes.go#L497-L552`).
  - *Rejected:* Bulk-rewriting all existing session `wsagent.Record` files on rename, trusting unvalidated client `tier_bundle`, showing badge editor on Project-scope bundles, bespoke badge classes outside `.hb`, or non-atomic two-step writes.

## Constraints

- **Compatibility Tier — T0 transparent (patch-safe; T2 recovery on ephemeral `wslive` snapshot rewrite):**
  - `agent.tier_routing_badges`: optional Global-only structured config key ignored by older binaries; `ParseTierRouting` (`DisallowUnknownFields()` in `agents-plugin-tool/internal/wsconfig/tier_routing.go`) remains untouched (T0).
  - `tier_bundle` (`omitempty`) on `wsagent.Record` (`agents-plugin-tool/internal/wsagent/record.go#L321-L379`, legacy fixture `testdata/permission-legacy/wsagent-record.go.txt#L134-L169`): top-level additive field ignored by older readers and preserved verbatim in `rec.unknown` on rewrite (T0).
  - `tier_bundle` (`omitempty`) on `wslive.Event` / `wslive.Agent` (`agents-plugin-tool/internal/wslive/snapshot.go#L394,L560`, `ring_store.go#L480,L528,L1028`): decoded via plain `json.Unmarshal` without `DisallowUnknownFields`; if an older daemon rewrites an ephemeral snapshot, reopening with the new daemon re-projects `tier_bundle` from durable `wsagent.Record` (patch-safe).
  - `AgentRecordSnapshot`, `RailRow`, `SessionView`: in-memory / rendered-HTML projections only, never persisted on disk (T0).
- **Config & Settings UI (`ai-docs/manuals/config-settings-ui.md`):** Keep `config_registry`, `config_tuning_catalog`, `dashboard-settings-catalog.json`, and all 11 `internal/wsi18n/tables/*.json` locale tables in lockstep.
- **Frontend TypeScript (`ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/live-ui-workflow.md`):** Author TypeScript sources under `agents-plugin-tool/frontend/src` and rebuild generated assets with `node frontend/build.mjs`.
- **Visual Style (`ai-docs/manuals/dashboard-style.md`):** Use canonical tonal tokens and ensure WCAG AA contrast on custom `#RRGGBB` badge colors via contrast-aware foreground calculation.
- **Performance (`ai-docs/manuals/performance.md`):** Zero extra per-row file I/O; join badge metadata via a once-per-page cached badge map lookup.
- **Applicable Manuals:** `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/ws-mcp.md`.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)

## Prior Decisions

- dddec48bf (2026-11-19, commit): "Shared definition lives in dashboard.css (label via ::before, colors per data-h); JS and templates only emit span.hb[data-h]. No JS map needed." — bearing: constrains
- 261207-feat-settings-tier-router-bundle-editor-ux (2026-12-07, Decisions): "Harness, effort, mode and fallback badges reuse the repository's canonical shared badge and harness-badge classes and tokens; no bespoke chips." — bearing: constrains
- 1f0f4f43c (2026-11-30, commit): "Owner approved interactive mockup v2 ((09)=ok: compact Global Bundles matrix, 4-row inline bundle editor, fuzzy model combobox reference, 4-size Live Resolution Preview)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsconfig/, internal/mcp/, internal/wsdashboard/, internal/wsagent/, internal/wslive/, frontend/src and 11 locale tables |
| scope.surface | cross-module | New config key and tier_bundle JSON provenance cross wsconfig, wsagent, wslive and dashboard boundaries |
| scope.new_public_symbol | yes | agent.tier_routing_badges config key and tier_bundle serialized field |
| scope.new_type_contract | yes | Badge map text/color schema and additive provenance fields in SpawnSpec, Record, State, LeadOptions and projections |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-ui.test.cjs and tier-routing.browser.cjs exist; extend Go and browser coverage |
| complexity.reuse_points | confirmed | harness_font.go hash/embed; dashboard.css .hb; config_routes.go TierRoutingAt fence; wsconfig/config.go updateConfigFile; pageview_rail_row.go AgentMeta lookup |
| complexity.side_effect_risk | high | Atomic graph and badge writes, persisted provenance and manual override clearing cross multiple lifecycles |
| risk.correctness | high | Rename/delete synchronization and bundle-slot attribution must stay correct under concurrent writes and overrides |
| risk.fit | moderate | Settings and global badge rendering must preserve canonical .hb styles, modal draft semantics and Project shadowing |
| risk.test | high | Serialization, concurrency, font cmap, zero-I/O projections and multiple live browser surfaces need coverage |
| risk.security_or_contract | high | New structured config and shared JSON fields require directional compatibility and validated custom text/color handling |

## Phases

### Phase 1: Font Subset, `agent.tier_routing_badges` Config & Provenance, and Global `.hb` Badge UI

Implement the expanded badge font subset, Global-only config registration with atomic sync, `tier_bundle` provenance propagation, Settings UI badge editor, global `.hb` rendering, 11-locale i18n, and full unit + browser verification:

1. **Font subset regeneration:**
   - Regenerate `agents-plugin-tool/internal/wsdashboard/assets/harness-font/Nunito-ExtraBold-subset.woff2` with the 64-glyph set (`A-Za-z0-9?π`, wght 800, layout features off) and update `assets/harness-font/README.md`. Verify `harnessFontName()` hash-based cache busting (`harness-badge-<hex(sha256_bytes[:6])>.woff2`, 12 hexadecimal characters; `agents-plugin-tool/internal/wsdashboard/harness_font.go#L27-L30`).

2. **Config key registration & atomic `POST /api/config/set` sync:**
   - Register `agent.tier_routing_badges` as a Global-only T0 structured key (`{ "<bundle-slug>": { "text": "^[A-Za-z0-9]{2}$", "color": "^#[0-9a-fA-F]{6}$" } }`) across `internal/wsconfig` (`structured.go`, `tier_routing.go`, `tier_routing_scope.go`), `internal/mcp` (`config_registry.go`, `config_structured.go`, `config_tier_routing.go`, `config_tuning_catalog.go`, `dashboard_settings_config.go`), and `internal/wsdashboard/assets/dashboard-settings-catalog.json` (excluded from manifests per `agent.*` reserved prefix).
   - In `POST /api/config/set` (`internal/wsdashboard/config_routes.go#L497-L552`), add a multi-key atomic writer under one `updateConfigFile` lock so `bundle_rename` and bundle deletion synchronize `agent.tier_routing` and `agent.tier_routing_badges` atomically inside the `TierRoutingAt` fence. Also prune/sync orphaned `agent.tier_routing_badges` entries when Global bundles are deleted/renamed via `config.tune` / `config_tier_routing.go`.

3. **T0 `tier_bundle` provenance & override clearing:**
   - Propagate `tier_bundle` (`omitempty`) through `routedBundle` -> `SpawnSpec` -> `wsagent.Record`/`State` for subagents, and `leadBody` -> `leadRequest` -> `LeadOptions` for modal leads (validating client-supplied `tier_bundle` on the server against the resolved bundle slot).
   - Project `tier_bundle` in RAM via `AgentRecordSnapshot`, `wslive.Event`, `wslive.Agent`, `RailRow`, and `SessionView`, joining `AgentMeta` with a once-per-page cached badge map (zero extra file I/O per row; unhydrated cold rail rows under lazy restore fall back cleanly to default `.hb`).
   - Clear `tier_bundle` when `settingsRequest` overrides model or effort (`internal/wsagent/http.go#L127-L139`) OR when `Runner.SwitchHarness` / `POST /agents/<id>/harness` switches harness (`internal/wsagent/harness_switch.go#L47-L63`) away from the bundle slot.

4. **Settings UI badge editor, global `.hb` rendering & i18n:**
   - Build the badge editor in Tier Router Settings UI for Global bundles only (8 color presets, custom `#RRGGBB` color picker, reset, 2-char validation, WCAG AA contrast calculation) and display custom badges in the bundle matrix, edit modal, reference dropdown, and tier picker (`frontend/src` -> `node frontend/build.mjs`).
   - Render custom 2-char `.hb` badges on global dashboard surfaces (session rail, subagent cards, composer) using canonical `span.hb` with data attribute (`attr()` on `::before`) + contrast-aware CSS custom properties (no bespoke chip class or separate JS map), with actual execution harness shown in the tooltip, falling back to the default harness `.hb` when the bundle is deleted/renamed or overridden.
   - Update all 11 `internal/wsi18n/tables/*.json` locale tables in lockstep.

5. **Verification:**
   - Go unit tests covering `agent.tier_routing_badges` schema validation, Global-only enforcement, atomic multi-key `bundle_rename`/deletion sync under `TierRoutingAt` (plus `config.tune` orphan cleanup), server-side `leadRequest.tier_bundle` validation, `tier_bundle` T0 serialization/propagation, override clearing on BOTH `settingsRequest` (model/effort) and `Runner.SwitchHarness` (harness), zero-I/O `RailRow`/`SessionView` badge map lookup, font subset embed/hash, and `internal/wsi18n` key tests.
   - Node / Chromium Playwright browser tests (`tier-routing-ui.test.cjs`, `tier-routing.browser.cjs`, and rail/subagent/composer badge tests on active/hydrated sessions without assuming unhydrated cold rows show custom badges) verifying Global-only badge editing, color contrast, canonical `.hb` rendering, tooltip harness attribution, and fallback on bundle deletion or manual override.
