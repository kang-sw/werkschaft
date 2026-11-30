---
title: "티어 라우팅: 멀티티어 전역 번들 확장 및 컴팩트 매트릭스 UI (v0.55.0)"
related:
  261127-feat-ws-tier-routing-caller-target: sibling T3 v0.55.0 tier-routing feature sharing caller-harness sink semantics
  261119-feat-ws-named-custom-tiers: prior art introducing single-slot named bundles in agent.tier_routing
---

# Tier Routing: Multi-Tier Global Bundles and Compact Matrix UI (`v0.55.0`)

## Background

Today `agent.tier_routing` (`agents-plugin-tool/internal/wsconfig/tier_routing.go`)
supports named custom bundles only as single-slot definitions
(`{harness, provider?, model, effort?}`), mapping every requested size to the
same concrete model. Users who want reusable cross-project routing profiles
(for example, a `cost-saver` bundle mapping `small` and `medium` to cheaper
models across different harnesses while leaving `large` / `xlarge` on the
caller's own harness) cannot express per-size slots in a bundle and bind a
project pointer like `implement:* -> cost-saver:*` in one step.

In addition, as model catalogs grow across Claude, Codex, AgY, Werk, and Pi
(`pi-rpc`), the Tier Routing inspector needs a compact matrix overview/editor
and fuzzy-search model selection matching the `agents.tier` matrix editor.

## Decisions

- **Global-only multi-tier bundle schema (`(02)=a`, `(03)=a^` — T3 for `v0.55.0`):**
  - **Chosen:** Extend `agent.tier_routing` bundles — stored exclusively in
    Global config (`~/.ws/config.json`) — so a named bundle supports either:
    1. **Legacy single-slot mode:** `{harness, provider?, model, effort?}`
       (unchanged; every requested size resolves to that single slot).
    2. **Multi-tier mode:** per-size slot map over any non-empty subset of
       `small`, `medium`, `large`, `xlarge`, where each defined slot carries
       `{harness, provider?, model, effort?}` (with `provider` used for
       provider-scoped harnesses such as `werk`).
  - **Pointer syntax:** Route pointers may target `<bundle>` (bare legacy form,
    equivalent to `<bundle>:*`), `<bundle>:*` (size-preserving slot lookup), or
    `<bundle>:<size>` (pinned slot lookup, e.g. `cost-saver:medium`).
  - **Unmapped size sink (`(03)=a^`):** When a multi-tier bundle does not define
    a slot for the resolved size, resolution **always** sinks directly to the
    caller harness's default tier for that size (`caller.<requested-size>` ->
    `<callerHarness>.<requestedSize>` resolved via `agents.tier`). Bundles do
    not carry a separate configurable fallback/default model slot.
  - **Global-only ownership:** Bundles are defined and mutated only in Global
    scope. Project (and worktree) configs may point any role/group/custom/bare
    route at any Global bundle, but persisting a `bundles` definition in
    non-Global scope is rejected by config validation. In Project scope, the
    Settings UI displays Global bundles read-only with a one-click jump to
    Global settings.
  - **Rejected:**
    - Adding a configurable per-bundle `default` fallback model slot (owner
      `(03)=a^`: adds schema/UI surface with no value over deterministic
      `caller.<requested-size>` fallback).
    - Allowing project-scoped bundle definitions (causes cross-repo duplication
      and shadowing ambiguity).
    - Storing multi-tier bundles under a separate config key outside
      `agent.tier_routing` (fragments the routing graph and UI).
  - **Compatibility tier — T3 (explicit owner approval `(02)=a` for `v0.55.0`
    minor bump; DO NOT land in `v0.54.x` patch):**
    `0.54.x` binaries run `wsconfig.LoadTierGraph`
    (`agents-plugin-tool/internal/wsconfig/tier_routing.go`), which decodes only
    legacy single-slot `TierBundle` definitions and rejects `<bundle>:*` /
    `<bundle>:<size>` targets and multi-tier bundle objects during
    `parseTierTarget` / `TierGraph.validate`, causing `agent.spawn` and
    `agent.tiers` to fail when reading shared `~/.ws/config.json`. Therefore
    this feature must land on the `v0.55.0` minor boundary alongside
    `261127-feat-ws-tier-routing-caller-target`.
- **Compact Matrix UI and Fuzzy-Search Model Combobox (`(09)=ok`):**
  - **Chosen:** Implement the Tier Routing UI following the approved interactive
    mockup at
    `ai-docs/assets/mockups/261130/tier-routing-multi-tier-bundles/index.html`
    (with sibling `styles.css`, `app.js`, `mock-api.js`):
    - Compact DAG with 1-line terminal palette rows (`claude`, `codex`, `agy`,
      `werk`, `pi-rpc`, and global bundles).
    - Scannable 6-column **Global Bundles Matrix** table (`Bundle | S | M | L | XL | Refs`)
      directly below the DAG showing harness chips (`Cl`, `Cx`, `Ag`, `Wk`, `Pi`),
      amber `· caller` sink cells for unset slots, and a 4-column spanning badge
      for legacy single-slot bundles.
    - Dense 4-row inline matrix editor (`Tier | Harness | Model (inline Werk provider) | Effort | Action`)
      where active rows fit on one line with `×` reset-to-caller, and unset rows
      span columns 2–4 with `→ Caller default (caller.<size>)` + `+ Assign`.
    - Compact 4-column (`S | M | L | XL`) Live Resolution Preview strip.
    - **Selector controls (`(09)` owner directive):** Harness, tier/size, and
      effort controls stay standard dropdowns, while **model selection MUST use
      the existing fuzzy-search combobox (`dashboard-settings-combobox.js`,
      matching the `agents.tier` matrix editor)** to stay ergonomic as model
      counts grow across all harnesses.
  - **Rejected:**
    - Stacked per-slot form cards (v1 mockup rejected by owner as too tall and
      visually noisy compared to a compact matrix).
    - Plain `<select>` dropdown for model selection (owner `(09)` directive:
      unusable as per-harness model lists grow).

## Constraints

- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - T3 minor-bump boundary (`v0.55.0` only; never cherry-pick or merge into
    `v0.54.x` patch releases).
- **Dashboard settings catalog & i18n (`ai-docs/manuals/config-settings-ui.md`):**
  - Add all new `js.settings.tier_routing.*` strings across every locale table
    under `agents-plugin-tool/internal/wsi18n/tables/` (`en.json`, `ko.json`,
    etc.), keep manifest/catalog parity, and pass
    `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
- **Visual design & mockup fidelity (`ai-docs/manuals/dashboard-style.md`):**
  - Follow Werkschaft's borderless Material tonal surface tokens and existing
    `dashboard-settings-tiers*.css` structure.
  - Approved visual reference:
    `ai-docs/assets/mockups/261130/tier-routing-multi-tier-bundles/index.html`.
    Phase 2 verification MUST capture rendered Chromium screenshots and compare
    them side-by-side against the approved mockup.
- **Shipped surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):**
  - Keep all validation error messages, trace descriptions, and UI strings
    downstream-generic with zero devenv-only references.
- **Performance & Frontend (`ai-docs/manuals/performance.md`, `ai-docs/manuals/frontend-typescript.md`):**
  - Keep interactive preview and graph projection off unnecessary file I/O, keep
    DOM updates minimal, and follow TypeScript build rules if touching TS
    modules.

## Phases

### Phase 1: Backend Schema, Validation, Resolver & Graph API (`wsconfig`, `wsagent`, `mcp`)

1. **Multi-tier bundle schema & parser (`internal/wsconfig/tier_routing.go`):**
   - Extend `TierBundle` JSON/config decoding and validation to accept both
     legacy single-slot bundles (`{harness, provider?, model, effort?}`) and
     multi-tier per-size bundles (`slots` mapping any non-empty subset of
     `small`, `medium`, `large`, `xlarge` to `{harness, provider?, model, effort?}`),
     rejecting mixed/ambiguous shapes or unknown size keys cleanly.
   - Extend `parseTierTarget` and `TierGraph.validate` to support `<bundle>`,
     `<bundle>:*`, and `<bundle>:<size>` pointer targets (while rejecting
     `<bundle>:<size>` when targeting a non-existent bundle or unknown size).
   - Enforce global-only bundle ownership: reject `bundles` definitions in
     `project` (or any non-global) config scope during validation and config
     writes, while permitting project pointers to reference global bundles.
2. **Resolution & caller-harness sink (`wsconfig` / `wsagent` / `mcp`):**
   - Resolve `<bundle>` and `<bundle>:*` against the requested size's slot (or
     the single slot for legacy bundles), and `<bundle>:<size>` against the
     pinned slot.
   - When the looked-up slot is unset in a multi-tier bundle, sink to
     `<callerHarness>.<requestedSize>` (or `<callerHarness>.<pinnedSize>` if
     pinned) via the caller harness's `agents.tier` resolution chain, recording
     an explicit `caller_sink` trace step so `config.resolve_agent` and
     dashboard preview make the fallback transparent.
   - Preserve cycle detection, hop-limit checks, and reference-updating bundle
     renames across both legacy and multi-tier bundle pointers.
3. **Dashboard Tier Routing API projection (`internal/mcp/dashboard_tier_routing.go`, `internal/wsdashboard/config_routes.go`):**
   - Project multi-tier bundle mode, per-size slot payloads, inbound reference
     counts, global-only scope metadata (read-only indicator in Project scope),
     and 4-size (`small..xlarge`) preview resolution results (including
     `caller_sink` state and resolved harness/provider/model/effort) via
     `/api/config/tier-routing` and `/api/config/tier-routing/preview`.
4. **Verification:**
   - Unit tests in `internal/wsconfig/`, `internal/wsagent/`, `internal/mcp/`,
     and `internal/wsdashboard/` covering legacy single-slot round-trip parity,
     partial multi-tier bundles, `<bundle>:*` vs `<bundle>:<size>`,
     `caller.<size>` sink across all 5 harnesses (`claude`, `codex`, `agy`,
     `werk`, `pi-rpc`), project-scope bundle write rejection, rename reference
     rewriting, cycle/hop-limit safety, and API preview payloads.

### Phase 2: Compact Matrix Settings UI, Fuzzy-Search Model Combobox & Translations (`wsdashboard`, `wsi18n`)

*Depends on Phase 1 backend schema and `/api/config/tier-routing` API contract.*

1. **Global Bundles Matrix & Compact DAG (`dashboard-settings-tiers*.js`, `dashboard-settings-tiers*.css`):**
   - Render the 6-column Global Bundles Matrix (`Bundle | S | M | L | XL | Refs`)
     below the DAG with harness chips (`Cl`, `Cx`, `Ag`, `Wk`, `Pi`), amber
     `· caller` sink cells, and 4-column spanning badges for legacy single-slot
     bundles.
   - In Project scope, render the Global Bundles Matrix read-only with a
     one-click `Edit in Global ↗` navigation action while allowing Project
     pointers to target any global bundle (`*` or pinned `<size>`).
   - Keep DAG terminal palette rows compact (1-line) with `pi-rpc` always
     visible alongside `claude`, `codex`, `agy`, `werk`, and global bundles.
2. **Dense 4-Row Inline Bundle Editor & Fuzzy Model Combobox:**
   - Implement the 4-row inline matrix editor (`Tier | Harness | Model | Effort | Action`)
     with inline Werk provider selector, `×` reset-to-caller on active rows, and
     spanned `→ Caller default (caller.<size>)` + `+ Assign` on unset rows, plus
     a mode switch between multi-tier and legacy single-slot bundles.
   - Wire every bundle slot's **Model** input to the existing fuzzy-search
     combobox (`dashboard-settings-combobox.js`, populated from the selected
     harness's model catalog), while keeping Harness, Tier/Size, and Effort as
     standard dropdowns.
   - Render the compact 4-column (`S | M | L | XL`) Live Resolution Preview
     strip in the inspector.
3. **Translations (`internal/wsi18n/tables/`):**
   - Add all new `js.settings.tier_routing.*` keys to `en.json`, `ko.json`, and
     any other locale tables, verifying parity with `wsi18n` and `wspackage`
     tests and `generate-package-assets.py --check`.
4. **Verification:**
   - JS unit/model tests (`TestTierRoutingModel`, `TestTierRoutingUI`),
     real Chromium Playwright tests (`TestTierRoutingUIBrowser`) verifying the
     Global Bundles Matrix, 4-row inline editor, fuzzy-search model combobox
     filtering/selection, `caller.<size>` sink preview, project-scope read-only
     guard, and side-by-side visual capture comparison against
     `ai-docs/assets/mockups/261130/tier-routing-multi-tier-bundles/index.html`,
     plus `GOOS=windows go vet ./internal/wsconfig/... ./internal/wsagent/... ./internal/mcp/... ./internal/wsdashboard/... ./internal/wsi18n/...`.
