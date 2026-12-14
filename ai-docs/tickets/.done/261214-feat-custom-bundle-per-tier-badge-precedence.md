---
title: "커스텀 번들 티어별 배지 분기(티어 커스텀·하네스·번들 폴백) 추가"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 0fc69c7f996ea957
completed: 2026-12-14
---

# Custom Bundle Per-Tier Badge Precedence (Tier Custom, Tier Harness, and Bundle Fallback)

## Background

Custom routing bundles currently carry only a single bundle-level badge in `agent.tier_routing_badges[slug]` (`TierRoutingBadge{Text, Color}` in `agents-plugin-tool/internal/wsconfig/tier_routing_badges.go`). As a result, every tier slot (`small`, `medium`, `large`, `xlarge`) inside a multi-tier bundle renders the exact same bundle badge across the session rail, session header (`#head-hb`), compact composer trigger, HUD, new-session tier picker, and settings views—even when a multi-tier bundle intentionally routes different tiers to different harnesses (for example, Codex on `large`, Claude on `medium`, and AgY/Qwen on `small`).

Verified codebase state on `develop` (`77def82db968`):
1. **Strict config schema on `agent.tier_routing_badges`:** `ParseTierRoutingBadges` (`agents-plugin-tool/internal/wsconfig/tier_routing_badges.go:49-77`) decodes each slug entry with `dec.DisallowUnknownFields()` (`line 64`) across all write paths (`SetStructuredIf`, `SetGlobalTierRoutingIf`, `dashboard_settings_config.go:152`, `config_tier_routing_badges.go:40`). Adding nested fields inside `agent.tier_routing_badges[slug]` would cause older binaries to reject or fail writes.
2. **Tier-size provenance gap across subagents and leads:**
   - Spawned subagents already store both `Tier` (`small | medium | large | xlarge`) and `TierBundle` on `Record` (`agents-plugin-tool/internal/wsagent/record.go:228-229`) and `AgentRecordSnapshot` (`runner_meta.go:308-309`), but downstream projections (`AgentSessionMeta`, `wslive.Event`/`Agent`, `pageInputs`, `SessionView`, `RailRow`, `HUDNode`, `resolveTierBadge`) carry only `TierBundle` (bare bundle slug) and drop the tier size.
   - Lead sessions currently send and store only `tier_bundle` (`dashboard-tier-picker.js:378-383`, `dashboard-new-session.js:554,617-621`, `http.go:161-177,272-275`, `claude_import.go:49,90`, `runner_create.go:62-63,422`, `tier_bundle.go:12-45`), without recording which bundle tier slot was selected.
3. **Badge rendering consumers:** Server-side `resolveTierBadge` (`agents-plugin-tool/internal/wsdashboard/pageview_tier_badges.go:19-28,104-131`), `dashboard.tmpl:625,773`, `dashboard-leads.js:785-816` (`composerSync`), `dashboard-compact-composer.js:381-396`, `dashboard-hud.js:114-116,177-180`, `dashboard-tier-picker.js:179-261`, `dashboard-settings-combobox.js:455-466`, and `dashboard-settings-tiers-{badges,bundle-matrix,bundle-modal,graph}.js`.

## Decisions

- **`(3873)=a` (confirmed 2026-12-14) — 3-level per-tier badge precedence with 3-way per-tier selector:**
  - On custom multi-tier bundles, each tier slot (`small | medium | large | xlarge`) supports a 3-way badge mode:
    1. **`inherit` (default — bundle fallback):** inherit the bundle-level badge from `agent.tier_routing_badges[slug]`. Existing configured multi-tier bundles preserve their current displayed badge with zero unexpected visual change.
    2. **`harness` (tier backend harness badge):** render the badge of the backend harness assigned to that tier slot.
    3. **`custom` (per-tier custom badge):** render a tier-specific custom badge (`text` and `color`, following the same validation bounds as bundle badges).
  - Effective badge resolution precedence for a `(bundleSlug, tierSize)` pair:
    1. Per-tier custom badge (when tier mode is `custom` and has a valid tier badge);
    2. Tier backend harness badge (when tier mode is `harness` and the tier slot resolves to a concrete backend harness);
    3. Bundle fallback badge (`agent.tier_routing_badges[slug]`, used for `inherit` mode, single-tier bundles, bundle-level list views, or sessions whose tier size is absent/unknown).
  - **Surfaces:** Settings custom-bundle editor modal, bundle matrix, and tier routing graph; new-session / lead tier picker (`/support/choices` + `dashboard-tier-picker.js`); session rail (`RailRow`); session header (`#head-hb` / `SessionView`); compact composer trigger (`composerSync` / `dashboard-compact-composer.js`); and HUD (`HUDNode` / `dashboard-hud.js`).
- **Compatibility tier: T0 (transparent).**
  - **Sibling Global-only structured config key (`agent.tier_routing_tier_badges`):** Store per-tier badge settings in a new sibling Global-only structured config key rather than mutating `agent.tier_routing_badges[slug]`, because older binaries run `dec.DisallowUnknownFields()` in `ParseTierRoutingBadges` (`internal/wsconfig/tier_routing_badges.go:64`). Older binaries ignore unknown structured keys safely (T0) and keep reading/writing `agent.tier_routing_badges`. On read and sync, prune stale bundle slugs against live `routing.Bundles` (paralleling `GlobalTierRoutingBadges` at `tier_routing_badges.go:210-215`) in case an older binary renamed or deleted a bundle.
  - **Additive T0 tier-size provenance:** Keep `TierBundle` as the bare bundle slug everywhere (preserving slug-keyed lookups, `validLeadTierBundle`, `SyncTierRoutingBadges`, and `data-tier-bundle`) and add an optional additive tier-size field (e.g. `tier_bundle_tier` / `TierBundleTier`) across lead creation (`leadRequest`, `claude_import`, `LeadOptions`, `Record`), live state/projections (`State`, `AgentSessionMeta`, `AgentRecordSnapshot`, `wslive.Event`/`Agent`, `pageInputs`, `RailRow`, `SessionView`, `HUDNode`, `SupportTier`), and spawned subagents (propagating their tier size without changing `Record.Tier` spawn-cap semantics). Older binaries/clients ignore unknown JSON fields and fall back cleanly to the bundle badge.
  - **Additive API & catalog declarations:** Register the new `agent.*` config key across `config_registry.go`, `config_tuning_catalog.go`, `config_transfer_audit_test.go`, `dashboard_settings_config.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json` (with `"surface": "tier_routing"`, matching `agent.tier_routing_badges`; `validateManifestKey` in `agents-plugin-tool/internal/mcp/config_manifest.go#L246-L248` forbids `agent.*` keys in `agents-plugin-wsflow/*config-manifest.json`), and `GET /api/config/tier-routing` / `POST /api/config/set` / `POST /api/config/reset` (`dashboard_tier_routing.go`, `config_routes.go#L439`) as an optional additive field.
- **Rejected:**
  - `(3873)` option `b` (automatically defaulting all unset multi-tier bundle slots to their backend harness badge) — would unexpectedly alter the appearance of existing user-configured multi-tier bundles.
  - Nesting per-tier overrides inside `agent.tier_routing_badges[slug]` — breaks T0 because older binaries enforce `DisallowUnknownFields()`.
  - Encoding `"slug:tier"` into `TierBundle` — breaks existing slug-keyed lookups, `validLeadTierBundle`, `SyncTierRoutingBadges`, and `data-tier-bundle` attributes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for config registry/catalog, manifests, and dashboard settings routes/assets)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Zero extra hot-path disk I/O (`ai-docs/manuals/performance.md`):** Resolve tier badges purely from in-memory config and live snapshot state during rail, header, composer, and HUD renders.
- **Settings & catalog parity (`ai-docs/manuals/config-settings-ui.md`):** Keep `config_registry.go`, `config_registry_lookup.go`, `config_tuning_catalog.go`, `config_transfer_audit_test.go`, `dashboard_settings_config.go`, `wsdashboard/assets/dashboard-settings-catalog.json`, `wsdashboard/config_routes.go`, and settings UI/translations in strict lockstep (`agent.*` keys are excluded from `agents-plugin-wsflow/*config-manifest.json` per `agents-plugin-tool/internal/mcp/config_manifest.go#L246-L248`).
- **Localization:** Add/update all new per-tier badge UI labels and descriptions across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
- **Frontend fast-verification & remote Go tests:** Run `node agents-plugin-tool/frontend/build.mjs --install` (0 warnings), `npm run --prefix agents-plugin-tool/frontend verify`, `python agents-plugin-tool/scripts/generate-package-assets.py --check`, and run Go `-race` tests on `w5090` via `ws/exec.locked(profile: "w5090", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with `export PATH="$HOME/sdk/go/bin:$PATH"; GOMAXPROCS=8` and `go test -p 2 -parallel 4` (no unfiltered `-tags browser` sweeps).

## Prior Art

- `agents-plugin-tool/internal/wsconfig/tier_routing_badges.go` & `tier_routing_badges_write.go` (sibling Global-only structured key pattern, validation, `SyncTierRoutingBadges`, stale-slug pruning).
- `agents-plugin-tool/internal/mcp/config_tier_routing_badges.go` & `dashboard_settings_config.go` (MCP & dashboard config registration/validation).
- `agents-plugin-tool/internal/wsdashboard/pageview_tier_badges.go` (`resolveTierBadge` server-side badge resolution).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-{badges,bundle-modal,bundle-matrix,graph}.js` & `dashboard-tier-picker.js` (bundle badge rendering and editor controls).

## Prior Decisions

- 261209-feat-tier-routing-custom-bundle-badges (2026-12-10, Decisions): "Store custom 2-character bundle badges in a separate Global-only T0 structured config key agent.tier_routing_badges ... leaving agent.tier_routing ... unchanged to preserve T0 patch compatibility." — bearing: supports
- 182f86320 (2026-12-10, commit): "loader publication still advances the refresh deadline but replaces the map and bumps rev only when maps.Equal reports a content change (nil and empty compare equal)." — bearing: constrains
- 79ee1f76f (2026-12-10, commit): "Resolve S109-P01 using the existing watched Global RAM snapshot instead of fresh inspection reads at each badge refresh." — bearing: constrains
- 7b626f5cd (2026-12-09, commit): "An older binary that deletes a Global bundle leaves its badge behind (it ignores agent.tier_routing_badges); pruning only against the new routing would let a recreated slug inherit that orphan" — bearing: constrains
- cd86d7c97 (2026-12-09, commit): "Settings clear provenance only when submitted model/effort actually changes; harness switch clears both provisional and committed records and restores it during rollback." — bearing: constrains
- fa08f27cc (2026-12-09, commit): "stale stored badges whose bundle no longer exists are reconciled out at seed (else a fresh page reads dirty); hex normalized to lowercase; typed text never overwritten by the suggestion" — bearing: constrains
- 261130-feat-ws-tier-routing-multi-tier-bundles (2026-11-30, commit): "Owner approved interactive mockup v2 ((09)=ok: compact Global Bundles matrix, 4-row inline bundle editor, fuzzy model combobox reference, 4-size Live Resolution Preview)" — bearing: constrains
- 261119-feat-ws-named-custom-tiers (2026-11-22, commit): "All resolution, validation, depth, and traces come from the daemon view (GET /api/config/tier-routing, POST .../preview); the client never re-implements resolution" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsconfig/, internal/mcp/, internal/wsagent/, internal/wslive/, internal/wsdashboard/, frontend/src/, and 11 internal/wsi18n/tables/*.json files |
| scope.surface | cross-module | New Global-only config key, additive tier_bundle_tier JSON field, and resolved TierBadge cross wsconfig, mcp, wsagent, wslive, and wsdashboard boundaries |
| scope.new_public_symbol | yes | agent.tier_routing_tier_badges config key and additive tier_bundle_tier serialized field |
| scope.new_type_contract | yes | Per-tier badge schema with mode inherit/harness/custom and additive TierBundleTier fields on LeadOptions, Record, State, AgentRecordSnapshot, SupportTier, wslive.Event, wslive.Agent, and dashboard views |
| scope.test_surface | existing | agents-plugin-tool/internal/wsconfig/tier_routing_badges_test.go, internal/mcp/config_tier_routing_badges_test.go, internal/wsdashboard/pageview_tier_badges_test.go, tier_routing_badges_ui_test.go, and testdata/tier-routing-badges-ui.test.cjs |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsconfig/tier_routing_badges.go, tier_routing_badges_write.go, internal/wsdashboard/pageview_tier_badges.go, frontend/src/bundle-badge.ts, and dashboard-settings-tiers-badges.js |
| complexity.side_effect_risk | high | Atomic multi-key Global config writes, bundle rename/delete sync, lead/subagent provenance propagation, and override clearing across daemon and UI surfaces |
| risk.correctness | high | 3-level precedence resolution, stale-slug pruning, manual model/effort/harness override clearing, and slot matching in validLeadTierBundle must stay consistent |
| risk.fit | moderate | Per-tier controls must fit dashboard-style.md and existing WsTierBadges/WsBundleBadge, matrix, modal, graph, rail, header, composer, and HUD contracts |
| risk.test | high | Config validation, T0 downgrade/omit compatibility, precedence matrix, zero-I/O cache, catalog/i18n parity, and frontend sync tests all require coverage |
| risk.security_or_contract | high | New Global-only config schema, GET /api/config/tier-routing and POST /api/config/set payloads, and shared cross-version JSON fields require strict validation and directional T0 compatibility |

## Phases

### Phase 1: T0 Per-Tier Badge Storage, Session Provenance, Server Resolution, and Dashboard/Settings UI

**Goal:** Enable custom multi-tier bundles to configure per-tier badge overrides (`inherit` fallback [default] | `harness` backend badge | `custom` tier badge), propagate additive T0 tier-size provenance for leads and subagents, and render the resolved 3-level badge precedence consistently across settings, pickers, session rail, header, compact composer, and HUD.

**Scope:**
1. **Config storage, validation & API (`internal/wsconfig/`, `internal/mcp/`, `internal/wsdashboard/assets/dashboard-settings-catalog.json`, `internal/wsdashboard/config_routes.go`):**
   - Introduce Global-only structured config key `agent.tier_routing_tier_badges` (keyed by bundle slug -> tier size `small|medium|large|xlarge` -> `{ mode: "inherit"|"harness"|"custom", text?, color? }`, omitting/pruning `inherit` defaults and stale bundle slugs against live `routing.Bundles`, keeping `agent.tier_routing_badges` untouched for T0 safety).
   - Register the key in `config_registry.go`, `config_tuning_catalog.go`, `config_transfer_audit_test.go`, `dashboard_settings_config.go`, `dashboard-settings-catalog.json` (excluded from `agents-plugin-wsflow/*config-manifest.json` per `agent.*` namespace rule at `config_manifest.go#L246-L248`), and `GET /api/config/tier-routing` / `POST /api/config/set` / `POST /api/config/reset` (`dashboard_tier_routing.go`, `config_routes.go#L439`, atomically syncing with bundle rename/delete while remaining backward-compatible when omitted).
2. **Additive T0 tier-size provenance (`internal/wsagent/`, `internal/wslive/`, `internal/wsdashboard/`):**
   - Preserve bare slug `TierBundle` and carry an optional additive tier-size field (`tier_bundle_tier` / `TierBundleTier`) through lead creation (`leadRequest`, `claude_import`, `LeadOptions`, `validLeadTierBundle`, `Record`), spawned subagent projections (from existing `Record.Tier`), `State`, `AgentSessionMeta`, `AgentRecordSnapshot`, `wslive.Event`/`Agent`, `pageInputs`, `RailRow`, `SessionView`, `HUDNode`, and `/support/choices` (`SupportTier`).
   - Implement server-side 3-level badge resolution (`tier custom -> tier backend harness -> bundle fallback`) in `pageview_tier_badges.go` and emit the resolved badge for rail, header, HUD, and live state updates without added disk I/O.
3. **Settings & Dashboard UI (`internal/wsdashboard/assets/`, `frontend/`, `internal/wsi18n/tables/*.json`):**
   - Add per-tier 3-way badge controls (`Bundle fallback [default]` / `Tier harness` / `Custom badge` with text + color picker) per tier slot inside the custom bundle modal (`dashboard-settings-tiers-bundle-modal.js`), and reflect per-tier resolved badges in the bundle matrix, routing graph, and `WsTierBadges` preview (`dashboard-settings-tiers-{badges,bundle-matrix,graph}.js`) following `dashboard-style.md`.
   - Update new-session / lead tier picker (`dashboard-tier-picker.js`, `dashboard-new-session.js`) to preview the resolved per-tier badge on each tier option and submit the selected `tier_bundle_tier` alongside `tier_bundle`.
   - Update `composerSync` (`dashboard-leads.js`), `dashboard-compact-composer.js`, `dashboard-hud.js`, and `dashboard.tmpl` (`#head-hb` / rail `hb`) so tier-resolved badges stay synchronized without clobbering on state updates or harness switches.
   - Add localized strings across all 11 `wsi18n` locale tables.
   - Leave `dashboard-settings-combobox.js` unchanged: it paints whatever `opt.badge` its caller supplies, and its bundle option rows are bundle-level list views that keep the bundle fallback badge per `(3873)` precedence item 3.
4. **Verification:**
   - Go unit tests (on `w5090` with `-race -p 2 -parallel 4` and explicit `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`): config parsing/validation/stale-slug pruning, T0 backward compatibility (old `agent.tier_routing_badges` unchanged, missing tier size degrades to bundle fallback), 3-level precedence matrix (`custom` > `harness` > `bundle fallback`), lead + subagent provenance plumbing, config registry/catalog parity tests, `wsi18n`, and `frontendcontract`.
   - Frontend fast gates: `node agents-plugin-tool/frontend/build.mjs --install` (0 warnings), `npm run --prefix agents-plugin-tool/frontend verify`, `python agents-plugin-tool/scripts/generate-package-assets.py --check`, plus unit tests covering tier-picker badge resolution, bundle modal per-tier badge controls, and `composerSync` / HUD badge sync.
   - Record `### Result` and report `next: merge`.

### Result (c8a341135e) - 2026-12-14

The Global routing editor now offers Bundle default, Tier harness and Custom badge on configured multi-tier slots. The matrix, routing graph, lead picker, session rail, header, compact composer and HUD use the same precedence. Invalid or missing slot hints fall back to the bundle badge. Updated the settings manual and all eleven locale tables.

- Added `agent.tier_routing_tier_badges` as a Global sibling with strict writes, forgiving display reads, normalized inheritance and stale-slot pruning. The dashboard revision includes both maps. Tuning and transfer support the new key. Omission synchronizes renames and removals, while an explicit `{}` clears the map. Included `internal/wsconfigservice` for atomic mutation and transfer. The dashboard adapters live in `internal/mcp`. The existing registry lookup handles static entries.
- Kept the bare slug and added optional `tier_bundle_tier` display metadata. Lead and import requests retain a size only for an exact slot match. Spawn limits still use the existing rank. Settings changes and harness switches clear or restore both fields together. Each render reuses one cached snapshot.
- T0 evidence at `df2bfc1217` spans `internal/wsconfig/config.go:54,847` (raw structured overrides survive older updates) and `internal/wsagent/record.go:351,388` (unknown record fields survive rewrites). On reopen, `internal/wsconfig/tier_routing_badges.go:118,269` filters stale slots against routing and `internal/wsagent/runner_state.go:272` uses the recorded tier only for bundled children without explicit size. Old-writer config tests and the pinned legacy record round trip passed.

Verification included the frontend install build (76 bundles), npm verify (3,872 passed, three unrelated skips), package asset check, 154 dashboard Node tests and two focused Chromium tests. The multi-tier capture showed all three previews without overflow. Local locked Go race checks with `GOMAXPROCS=8 -p 2 -parallel 4` passed across nine packages (210 top-level tests, no skips). No remote lock profile was configured. All checks emitted zero warnings.

Independent correctness and performance reviews found no Critical or Important issues. The settings preview for a bare route to a single-tier bundle may carry the row size as a DOM attribute. Launch metadata still omits it. The reported missing harness tooltip was ruled out because `paint` restores the title immediately after clearing the custom badge.
