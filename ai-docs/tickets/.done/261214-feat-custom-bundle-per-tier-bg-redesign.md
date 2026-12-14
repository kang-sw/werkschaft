---
title: "커스텀 번들 티어별 배경색 3모드 재설계 (글자 유지·배경 분기)"
related:
  261214-feat-custom-bundle-per-tier-badge-precedence: redesigns per-tier badge overrides from text+color to background-color-only
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3a18379cf810c4de
sage-review-completeness-reviewed: 3a18379cf810c4de
completed: 2026-12-15
---

# Custom Bundle Per-Tier Background Color 3-Mode Redesign

## Background

Commit `efb75e34655efaf304c2ec8eb8214ec65b87c5d1` (`261214-feat-custom-bundle-per-tier-badge-precedence`, landed on `0.55.9-dev` only) introduced per-tier badge overrides (`agent.tier_routing_tier_badges`) where `custom` mode required both a 2-character `text` and a `#RRGGBB` `color`, and `harness` mode replaced both text and background with the tier slot's native harness badge.

In practice, per-tier overrides should never replace the bundle's 2-character identity glyph — users want the bundle's 2-character text (or native harness glyph when the bundle badge is unset) to remain recognizable while using **background color only** to distinguish tier slots (`small`, `medium`, `large`, `xlarge`).

In addition, the immediate review sweep (`060097cb..efb75e34`) identified two correctness defects in `efb75e3465` that must be absorbed into this redesign:

1. **Routing-only modal save dirty-overwriting raw `tier_badges` on hex case:**
   - `dashboard-settings-tiers-badges.js:52-55` (`seed`) stores raw hex case from `WsBundleBadge.readTiers()` (`frontend/src/bundle-badge.ts:157`), while `seedModal()` (`line 264`) and `takeTiers()` (`line 329`) lowercase `color`, and `sameTiers()` (`line 113`) compares colors case-sensitively (`(xa.color || "") === (xb.color || "")`). Editing only routing in a bundle modal that has uppercase stored hex (e.g. `#ABCDEF`) falsely marks `tierBadges` dirty and overwrites raw `agent.tier_routing_tier_badges` JSON.
2. **Single-tier Project shadows leaking Global slot overrides on spawn and preview:**
   - `wsagent/spawn.go:159-162` blindly copies `rec.TierBundleTier = spec.Tier` whenever `spec.TierBundle != ""`, without checking whether the effective resolved bundle has `Slots != nil`; `wsagent/runner_state.go:272-283` (`bundleTier()`) and `wsagent/spawn_live.go:16-27` (`stateBundleTier()`) also synthesize `TierBundleTier = Tier` for any non-lead with `TierBundle != ""` and empty `TierBundleTier`. When a single-slot Project bundle (`Slots == nil`) shadows a multi-tier Global bundle of the same slug, spawned workers leak the Global multi-tier bundle's per-slot override.
   - `dashboard-settings-tiers-badges.js:202-214` (`syncRef` / `lookup`) passes `size` (for example from a bare-size row in `dashboard-settings-tiers-graph.js:224-225`) without checking whether the active view's effective bundle has `b.slots`, leaking Global per-tier overrides onto single-tier Project shadow previews.

Verified codebase state on `develop` (`15fe437685`):
- `git merge-base --is-ancestor efb75e34655efaf304c2ec8eb8214ec65b87c5d1 v0.55.8` is **false**: `v0.55.8` has zero references to `agent.tier_routing_tier_badges` or `TierBundleTier`, while `agent.tier_routing_badges` (`TierRoutingBadge{Text, Color}`) is live in `v0.55.8` with `dec.DisallowUnknownFields()` (`agents-plugin-tool/internal/wsconfig/tier_routing_badges.go:64`).
- `dashboard.css:236-237` currently couples background fill and `::before` text under the single selector `.hb[data-hb-text]`.
- `dashboard.tmpl:773` (`{{define "hb"}}`) emits both `data-hb-text` and `--hb-bg`/`--hb-fg` together whenever `.Badge` is non-nil across all 7 template call sites (`lines 289, 321, 333, 422, 595, 625, 632`).
- Commit `1542310e72` (`impl/develop/fix-hud-tier-pip-bundle-resolution`, `agents-plugin-tool/internal/wsdashboard/pageview_hud_tier.go`) resolves HUD tier pips from `TierBundle`/`TierBundleTier` and normalizes single-slot bundles (`Slots == nil`) to `("small", "bundle:" + name)`.

## Decisions

- **Core Redesign (Owner 2026-12-14 23:31 KST) — Per-tier overrides control background color only (3 modes):**
  - Per-tier overrides NEVER override badge text/glyph — ONLY background color.
  - Each configured slot (`small | medium | large | xlarge`) of a multi-tier Global bundle supports 3 modes in `agent.tier_routing_tier_badges[slug][size]`:
    1. **`inherit`** (default when omitted/pruned): follow the bundle's default background color (`agent.tier_routing_badges[slug].color`, or native harness CSS when bundle badge is unset). Single-slot bundles remain bundle-level only.
    2. **`harness`**: follow the assigned tier slot's backend harness default background color (and harness foreground/borders via CSS `.hb[data-h]`).
    3. **`custom`**: direct `#RRGGBB` background color (`color` only; `text` field removed from schema and UI) with WCAG AA 4.5:1 auto-contrast foreground (`#ffffff` or `#000000`).
  - Supersedes `efb75e34655e` (`261214-feat-custom-bundle-per-tier-badge-precedence`): per-tier overrides are background-only; its `custom` = `text`+`color` and `harness` = replace text+background decisions are reversed.
  - **Rejected:** Retaining a per-tier 2-character `text` override in `custom` mode — breaks visual bundle identity across tiers and adds unnecessary input clutter to each slot row in the bundle editor modal.

- **`(4201)=a` (Owner confirmed) — Allow per-tier `custom` background color when bundle-level badge is unset:**
  - When `agent.tier_routing_badges[slug]` is unset and a tier slot is set to `mode: "custom"` with a valid `#RRGGBB` `color`, render the **native harness glyph** (`Cl`/`Co`/`Ag`/etc. from `.hb[data-h]::before`, no `data-hb-text`) over the tier's custom background (`data-hb-bg="1"`, `--hb-bg`, and WCAG AA 4.5:1 `--hb-fg`).
  - **Rejected:** Ignoring per-tier `custom` color whenever the bundle-level badge is unset — prevents users from color-coding tiers while keeping familiar native harness glyphs.

- **`(4202)=a` (Owner confirmed) — Direct CSS `.hb[data-h]` inheritance for `harness` mode (zero duplicated harness color map):**
  - In `harness` mode with a concrete harness, emit ONLY `[data-hb-text]` (when bundle badge text is set) and omit `[data-hb-bg]` / `--hb-bg` / `--hb-fg`, so CSS `.hb[data-h]` directly supplies the harness background, foreground color, opacity, and borders (`codex_openai` `1.5px #2f6f5e` inset ring, `pi-rpc` `1px #5a5a5a` border, `agy` `#fff`, `pi` theme CSS vars `var(--wb-wash)` / `var(--wb-muted-fg)` / `var(--wb-line)`).
  - **Rejected:** Duplicating a Go/TS lookup table of harness background/foreground/border colors — drifts from `dashboard.css` theme tokens and loses special harness borders/opacity (`codex_openai`, `pi-rpc`, `pi`).

- **`(4203)=a` (Owner confirmed) — Orthogonal to HUD tier-pip bundle resolution (`1542310e72`):**
  - `impl/develop/fix-hud-tier-pip-bundle-resolution` (`1542310e72`, `pageview_hud_tier.go`) is orthogonal; preserve `TierBundle` / `TierBundleTier` / `Slots == nil` single-slot vs multi-tier provenance semantics cleanly without altering `pageview_hud_tier.go`.
  - **Rejected:** Coupling HUD tier-pip rank logic into badge resolution or modifying `TierBundleTier` semantics in ways that conflict with `1542310e72`.

- **CSS Decoupling (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.css:236-237`):**
  - Decouple text override from background override on `.hb`:
    ```css
    .hb[data-hb-bg]{background:var(--hb-bg);color:var(--hb-fg);box-shadow:none;opacity:1}
    .hb[data-hb-text]::before{content:attr(data-hb-text)}
    ```
  - Both rules appear after `.hb[data-h="..."]` (`lines 216-235`) with equal specificity (`(0,2,0)` and `(0,2,1)`), so they override only their respective axis on every `.hb` surface.

- **Exact 6-Case Resolution Matrix (`resolveTierBadge` & `WsBundleBadge.resolveTier`):**

  | Bundle Badge (`agent.tier_routing_badges[slug]`) | Tier Mode (`agent.tier_routing_tier_badges[slug][size]`) | `TierBadge` payload | DOM attributes on `span.hb[data-h="<harness>"]` | Rendered glyph & fill |
  |---|---|---|---|---|
  | Set (`{Text, Color}`) | `inherit` (or omitted / single-slot / unknown `size`) | `{Text, Color, FG}` | `data-hb-text="<Text>" data-hb-bg="1" style="--hb-bg:<Color>;--hb-fg:<FG>"` | Bundle text + bundle color |
  | Set (`{Text, Color}`) | `harness` (`harness != ""`) | `{Text}` (`Color:""`, `FG:""`) | `data-hb-text="<Text>"` (no `data-hb-bg`, no `--hb-bg`/`--hb-fg`) | Bundle text + native `.hb[data-h]` bg/fg/borders (`(4202)=a`) |
  | Set (`{Text, Color}`) | `custom` (`{Color: C}`) | `{Text, Color: C, FG: fg(C)}` | `data-hb-text="<Text>" data-hb-bg="1" style="--hb-bg:<C>;--hb-fg:<fg(C)>"` | Bundle text + tier custom color |
  | Unset | `inherit` (or omitted / single-slot / unknown `size`) | `nil` | none | Native harness glyph + native `.hb[data-h]` bg/fg/borders |
  | Unset | `harness` (`harness != ""`) | `nil` | none | Native harness glyph + native `.hb[data-h]` bg/fg/borders |
  | Unset | `custom` (`{Color: C}`) | `{Color: C, FG: fg(C)}` (`Text:""`) | `data-hb-bg="1" style="--hb-bg:<C>;--hb-fg:<fg(C)>"` (no `data-hb-text`) | Native harness glyph + tier custom color + WCAG AA fg (`(4201)=a`) |

  *(When `mode == "harness"` and `harness == ""` [no concrete harness], fall back to `inherit` behavior: bundle default if set, else `nil`.)*

- **Exact Schema & Wire Contracts:**
  - Go config struct (`agents-plugin-tool/internal/wsconfig/tier_routing_tier_badges.go:19-23`):
    ```go
    type TierRoutingTierBadge struct {
        Mode  string `json:"mode"`
        Color string `json:"color,omitempty"`
    }
    ```
  - Strict write validation (`ParseTierRoutingTierBadges` in `internal/wsconfig/tier_routing_tier_badges.go:31-119` & `tierRoutingTierBadgesValueSchema` in `internal/mcp/config_tier_routing_badges.go:58-88`):
    - `mode: "inherit"` or `mode: "harness"`: forbids `color`, `text`, and any unknown field (`inherit` entries and empty slugs are omitted/pruned on write).
    - `mode: "custom"`: requires valid `#RRGGBB` `color` (`^#[0-9a-fA-F]{6}$`), forbids `text` and any unknown field.
  - Forgiving display read (`ReadTierRoutingTierBadges` in `internal/wsconfig/tier_routing_tier_badges.go:123-160` and `readTiers` in `frontend/src/bundle-badge.ts:139-164`):
    - For `mode: "harness"`: returns `{Mode: "harness"}` (ignores unknown/legacy fields).
    - For `mode: "custom"`: validates `color` against `^#[0-9a-fA-F]{6}$`, forgivingly ignores legacy `text` written by local `0.55.9-dev` builds running `efb75e3465`, and drops entries lacking a valid `color` (e.g. text-only/malformed entries degrade to `inherit`).
  - Render-only `TierBadge` JSON (`agents-plugin-tool/internal/wsdashboard/pageview_tier_badges.go:21-25`):
    ```go
    type TierBadge struct {
        Text  string `json:"text,omitempty"`
        Color string `json:"color,omitempty"`
        FG    string `json:"fg,omitempty"`
    }
    ```
  - HTML template (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:773`):
    ```gotemplate
    {{define "hb"}}data-h="{{.Harness}}"{{if .Badge}} data-tier-bundle="{{.TierBundle}}"{{with .TierBundleTier}} data-tier-bundle-tier="{{.}}"{{end}}{{with .Badge.Text}} data-hb-text="{{.}}"{{end}}{{if .Badge.Color}} data-hb-bg="1" style="--hb-bg:{{.Badge.Color}};--hb-fg:{{.Badge.FG}}"{{end}} title="{{t "js.hb.bundle.title" .TierBundle .Harness}}"{{end}}{{end}}
    ```
  - `WsBundleBadge` TS API (`agents-plugin-tool/frontend/src/bundle-badge.ts`):
    - `TierBadge` becomes `{ mode: TierMode; color?: string }` (remove `text`).
    - `ApplyOptions` / `Carried` / `resolveTier` / `apply` / `sync` accept partial overrides (`text?: string`, `color?: string`) when at least one of `validText(text)` or `validColor(color)` is present and no supplied non-empty field is invalid.
    - `apply()` sets/removes `data-hb-text` independently of `data-hb-bg` + `--hb-bg` + `--hb-fg`; `clear()` removes `data-hb-bg` as well; `carried()` reads `data-hb-text` and `data-hb-bg` + `--hb-bg` independently; `sync()` checks `data-hb-bg` when clearing and compares `text` and lowercased `color` for idempotency.

- **Compatibility Tier: T0 (transparent vs released `v0.55.8`, patch-allowed):**
  - `efb75e34655efaf304c2ec8eb8214ec65b87c5d1` is on `0.55.9-dev` only (`git merge-base --is-ancestor efb75e34655efaf304c2ec8eb8214ec65b87c5d1 v0.55.8` is false). `v0.55.8` has zero `agent.tier_routing_tier_badges` or `TierBundleTier` code.
  - **`agent.tier_routing_badges` untouched:** `v0.55.8` `ParseTierRoutingBadges` (`internal/wsconfig/tier_routing_badges.go:64`) enforces `dec.DisallowUnknownFields()` on `{text, color}`; keeping `agent.tier_routing_badges` unchanged guarantees T0 compatibility with `v0.55.8`.
  - **`agent.tier_routing_tier_badges` sibling key preserved by `v0.55.8`:** `v0.55.8` stores unknown structured overrides verbatim in `Config.StructuredOverrides` (`v0.55.8:agents-plugin-tool/internal/wsconfig/config.go:54`) and preserves unknown members across read-modify-write via `updateConfigFile` / `preserveConfigMembers` (`v0.55.8:agents-plugin-tool/internal/wsconfig/config.go:847-868`); `v0.55.8` ignores the key on read. Reopening with `0.55.9+` reads the retained key and prunes stale slugs/slots against live routing (`internal/wsconfig/tier_routing_badges.go:307-308`).
  - **`Record.TierBundleTier` preserved by `v0.55.8`:** `v0.55.8` `Record.UnmarshalJSON` (`v0.55.8:agents-plugin-tool/internal/wsagent/record.go:351-384`) captures unknown top-level JSON fields in `rec.unknown` and `Record.MarshalJSON` (`v0.55.8:agents-plugin-tool/internal/wsagent/record.go:388-404`) re-emits them unchanged on rewrite.
  - **`TierBadge` JSON:** render-only payload embedded in HTML/HUD responses served by the matching daemon binary; never persisted to shared stores.
  - **Local `0.55.9-dev` upgrade tolerance:** forgiving readers (`ReadTierRoutingTierBadges` and `WsBundleBadge.readTiers`) ignore legacy `"text"` fields left by local `efb75e3465` dev builds while retaining valid `"color"` values; strict writers forbid `"text"`.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for config registry/catalog, manifests, and dashboard settings routes/assets)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Zero added hot-path disk I/O (`ai-docs/manuals/performance.md`):** Badge resolution and spawn/state projections remain strictly in-memory using existing watched config snapshots and record/state fields.
- **Unified Go test wait criteria & OS/CI parity (`ai-docs/manuals/testing.md`):** All new or modified Go tests must follow unified `wstestutil` wait primitives (no new `time.Sleep`, `time.After`, raw timers/tickers, or non-browser `context.WithTimeout`), and must pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`. All new/modified JS/TS/Playwright tests must avoid per-test timeout literals and `page.waitForTimeout`.
- **Settings catalog & localization lockstep (`ai-docs/manuals/config-settings-ui.md`):** Keep `config_tier_routing_badges.go` schemas/descriptions, `dashboard-settings-catalog.json`, `ai-docs/manuals/config-settings-ui.md`, and all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json`) synchronized. Do not add `agent.*` keys to `agents-plugin-wsflow/*config-manifest.json` (`validateManifestKey` forbids them).
- **Dashboard styling (`ai-docs/manuals/dashboard-style.md`):** Keep all bundle editor modal CSS scoped under `.tr-card` (enforced by `TestTierRoutingStylesAreScoped`) and use canonical `--wb-*` / `--tr-*` borderless tonal tokens; keep `.hb` rules canonical in `dashboard.css`.
- **Host-neutral execution discipline (`(3909)=a`):** Never hardcode machine-specific lock profile names in tracked files; use `ws/exec.locked` with host-appropriate configuration for heavy Go `-race` / frontend builds / Playwright runs, and `ws/exec.shell` for fast narrow checks.

## Prior Art

- `agents-plugin-tool/internal/wsconfig/tier_routing_tier_badges.go` and `tier_routing_badges.go` (Global-only sibling key, strict write vs forgiving read, WCAG AA `Foreground()`, stale-slot pruning).
- `agents-plugin-tool/internal/wsagent/support.go:659-661` and `tier_bundle.go:41-46` (existing `Slots != nil` gating for `TierBundleTier` on lead choices and launch validation).
- `agents-plugin-tool/frontend/src/bundle-badge.ts` (shared pure badge helpers compiled into `window.WsBundleBadge`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-badges.js` (Global draft seeding, dirty detection, reference carriers, and bundle modal controls).

## Prior Decisions

- 261214-feat-custom-bundle-per-tier-badge-precedence (2026-12-14, commit): "Match Go ReadTierRoutingTierBadges and resolveTierBadge semantics in readTiers and resolveTier ... rather than letting missing backends or invalid slots hide the bundle fallback." — bearing: constrains
- 17a67c9c (2026-12-14, commit): "ParseTierRoutingTierBadges decodes each slot into map[string]json.RawMessage instead of struct-only json.Decoder so exact lower-case field names are enforced..." — bearing: constrains
- 261209-feat-tier-routing-custom-bundle-badges (2026-12-10, commit): "sync() skips writes when the span already carries the same slug/text/colour/title so HUD refresh ticks do not thrash style attributes; the HUD ignores JSON fg and recomputes the ink via foreground()" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsconfig/, internal/mcp/, internal/wsagent/, internal/wsdashboard/, frontend/src/, 11 internal/wsi18n/tables/*.json files, and ai-docs/manuals/config-settings-ui.md |
| scope.surface | cross-module | agent.tier_routing_tier_badges schema, TierBadge JSON, SpawnSpec.TierBundleTier, and WsBundleBadge API cross wsconfig, mcp, wsagent, wsdashboard, and frontend boundaries |
| scope.new_public_symbol | yes | SpawnSpec.TierBundleTier in wsagent and potentially ValidTierBadgeColor / TierBadgeForeground in wsconfig |
| scope.new_type_contract | yes | TierRoutingTierBadge loses Text, TierBadge fields become optional, and WsBundleBadge TierBadge/apply/sync accept partial badges |
| scope.test_surface | existing | agents-plugin-tool/internal/wsconfig/tier_routing_tier_badges_test.go, internal/mcp/config_tier_routing_badges_test.go, internal/wsagent/tier_bundle_test.go, internal/wsdashboard/pageview_tier_badges_test.go, frontend/src/bundle-badge.test.ts, and testdata/{tier-routing-badges-ui,bundle-badge-surfaces,lead-popover}.test.cjs |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsconfig/tier_routing_badges.go, tier_routing_tier_badges.go, internal/wsdashboard/pageview_tier_badges.go, frontend/src/bundle-badge.ts, and dashboard-settings-tiers-badges.js |
| complexity.side_effect_risk | high | Schema change, decoupled .hb CSS/DOM attributes across 7 template sites and 5 JS surfaces, and single-slot shadow guards across spawn and live state |
| risk.correctness | high | 6-case resolution matrix, single-slot Project shadow gating across spawn/live state/syncRef, and case-insensitive hex dirty check must stay aligned |
| risk.fit | moderate | Decoupled .hb[data-hb-bg] and .hb[data-hb-text] rules must preserve native .hb[data-h] borders/theme tokens and scoped .tr-card modal layout |
| risk.test | high | All 6 resolution cases, 4 DOM attribute states, T0 legacy text tolerance, spawn shadow regression, and Playwright computed CSS checks need coverage |
| risk.security_or_contract | high | Strict write vs forgiving read on agent.tier_routing_tier_badges, MCP schema, TierBadge JSON, and T0 compatibility vs v0.55.8 must hold |

## Phases

### Phase 1: Per-Tier Background-Only Schema, Decoupled CSS/DOM Rendering, Settings UI, i18n, and Review-Sweep Fixes

**Goal:** Redesign `agent.tier_routing_tier_badges` so per-tier overrides control background color only (`inherit` | `harness` | `custom` `#RRGGBB`), decouple `[data-hb-text]` from `[data-hb-bg]` across all server and client badge surfaces, remove the per-tier 2-char text input from the Settings bundle modal, update all 11 locale tables and `config-settings-ui.md`, and absorb both `efb75e3465` review-sweep correctness fixes.

**Scope:**

1. **Backend Config Schema, Validation & MCP Catalog (`internal/wsconfig/`, `internal/mcp/`, `internal/wsconfigservice/`):**
   - `agents-plugin-tool/internal/wsconfig/tier_routing_tier_badges.go`:
     - Remove `Text` from `TierRoutingTierBadge` (`{Mode, Color}` only).
     - Update `parseTierRoutingTierBadgeSlot` (`lines 72-119`): `custom` requires valid `#RRGGBB` `color` and rejects `text` or any other field; `inherit` and `harness` reject `color`, `text`, and any other field.
     - Update `ReadTierRoutingTierBadges` (`lines 123-160`): `custom` validates `tierBadgeColorPattern.MatchString(badge.Color)` and forgivingly ignores legacy `text` (or future fields) from `0.55.9-dev` `efb75e3465`, dropping custom slots without a valid `#RRGGBB` `color`.
     - Expose or reuse `ValidTierBadgeColor` / `TierBadgeForeground(color)` (same WCAG AA 4.5:1 formula as `TierRoutingBadge.Foreground()` at `tier_routing_badges.go:243-251`).
   - `agents-plugin-tool/internal/mcp/config_tier_routing_badges.go`:
     - Update `tierRoutingTierBadgesEntry` (`lines 26-31`), `tierRoutingTierBadgesValueSchema` (`lines 58-88` — `custom` branch requires `["mode", "color"]` with `additionalProperties: false`, no `text`; build the `custom` branch's own `{mode, color}` property map instead of copying `tierBadgeProperties()` (`lines 33-38`), and leave `tierBadgeProperties()` unchanged because it also feeds the T0 `agent.tier_routing_badges` schema), and `tierRoutingTierBadgesTuningKnob` (`lines 170-179`) descriptions.
   - Keep `agent.tier_routing_badges` (`{text, color}`, `DisallowUnknownFields()`) completely unchanged.

2. **Single-Tier Shadow Fix on Spawn & Live Projections (`internal/wsagent/`):**
   - `agents-plugin-tool/internal/wsagent/agent_tools.go:630,743-756` (`resolveTierWithBundle`, `routedBundle`), `web_research_routing.go:14-18,75-174` (`WebResearchTarget`, `ResolveWebResearchTarget`), and `agent_spawn.go:69-88,203-228`:
     - Propagate `TierBundleTier` alongside `TierBundle` ONLY when the effective resolved bundle in `graph.Routing().Bundles[res.Bundle]` has `Slots != nil` (empty `""` for single-slot bundles, including Project single-slot shadows of multi-tier Global bundles), without altering `SpawnSpec.Tier` (`res.Rank()`) spawn-cap semantics. The propagated value is `res.Size` (matching `support.go:659-661`), never `res.Rank()` / `spec.Tier` — `Rank()` synthesizes `"xlarge"` for an empty `Size` (`tier_routing.go:620-625`), which is the synthetic-slot leak being fixed; empty-slot records then fall through to `1542310e72`'s bundle-scoped HUD lookup (`(4203)=a`).
   - `agents-plugin-tool/internal/wsagent/spawn.go:102-104,158-162`:
     - Add `TierBundleTier string` to `SpawnSpec`; in `apply(rec *Record)`, set `rec.TierBundleTier = spec.TierBundleTier` when `spec.TierBundle != ""` (never unconditionally `spec.Tier`).
   - `agents-plugin-tool/internal/wsagent/runner_state.go:272-283` (`bundleTier()`) and `agents-plugin-tool/internal/wsagent/spawn_live.go:16-27` (`stateBundleTier()`):
     - Remove the unconditional `!Lead -> Tier` fallback so single-slot bundles (`TierBundleTier == ""`) never synthesize a slot size and leak Global per-tier overrides; emit `TierBundleTier` only when `TierBundle != ""` and `TierBundleTier != ""`.
   - Preserve `1542310e72` (`pageview_hud_tier.go`) semantics untouched per `(4203)=a`.
   - Out of scope: records already persisted by `0.55.9-dev` `efb75e3465` builds with a leaked `tier_bundle_tier` for single-slot Project shadows keep that stored value until closed; this is unreleased dev-only residue, so add no migration (note it in the Result).

3. **Server Badge Resolution, HTML Template & CSS Decoupling (`internal/wsdashboard/`):**
   - `agents-plugin-tool/internal/wsdashboard/pageview_tier_badges.go:21-54`:
     - Add `omitempty` to `TierBadge` JSON tags (`Text`, `Color`, `FG`).
     - Implement the 6-case resolution table in `resolveTierBadge`:
       - `custom` with valid `slot.Color`: return `&TierBadge{Text: bundleText, Color: slot.Color, FG: fg}` (where `bundleText` is `entry.Text` if `entry.Valid()`, else `""` per `(4201)=a`).
       - `harness` with `harness != ""`: if `entry.Valid()`, return `&TierBadge{Text: entry.Text}` (`Color:""`, `FG:""` per `(4202)=a`); else return `nil`.
       - Otherwise (`inherit`, missing slot, `harness == ""`): return bundle default if `entry.Valid()`, else `nil`.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.css:236-237`:
     - Replace `.hb[data-hb-text]{background:var(--hb-bg);color:var(--hb-fg);box-shadow:none;opacity:1}` with `.hb[data-hb-bg]{background:var(--hb-bg);color:var(--hb-fg);box-shadow:none;opacity:1}` while keeping `.hb[data-hb-text]::before{content:attr(data-hb-text)}`.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:773`:
     - Emit `data-hb-text` conditionally on `.Badge.Text` and `data-hb-bg="1" style="--hb-bg:...;--hb-fg:..."` conditionally on `.Badge.Color`, covering all 7 template surfaces (`#head-hb`, `#r-tree`, `agent`, `composerpills`, `r-workspace-admission`, `rrow`, `session-hover`).

4. **Shared TS Helper & All Frontend Badge Surfaces (`frontend/src/bundle-badge.ts`, `internal/wsdashboard/assets/`):**
   - `agents-plugin-tool/frontend/src/bundle-badge.ts`:
     - Remove `text` from `TierBadge`; update `readTiers()` to validate `validColor(entry.color)` and forgivingly ignore legacy `text`.
     - Update `resolveTier()` to match the 6-case resolution table (returning `{text?, color?}` partial badges or `null`).
     - Update `apply()`, `clear()`, `carried()`, and `sync()` to handle decoupled `data-hb-text` and `data-hb-bg` / `--hb-bg` / `--hb-fg` independently across all 4 DOM states.
   - Badge consumers:
     - `dashboard-leads.js:894-901` (`composerSync`): verify partial `carried(#head-hb)` propagates cleanly to composer `.hud-emblem`.
     - `dashboard-compact-composer.js:385-396`: guard cache key for partial `bdg` (`(bdg.text || "") + "\u0002" + (bdg.color || "")`) and pass partial `bdg` to `WsBundleBadge.sync`.
     - `dashboard-hud.js:114-116,177-180`: pass partial `node.badge` through `WsBundleBadge.sync`.
     - `dashboard-tier-picker.js:57-66,197-213`: pass partial `resolveTier` output (`text?`, `color?`) to `WsBundleBadge.apply`, keeping `native: true` fallback when bundle badge is unset and `isHarness` is true.
     - `dashboard-settings-combobox.js:462-463`: guard `WsBundleBadge.apply` on `opt.badge.text || opt.badge.color` (bundle-level combobox items keep bundle defaults).
   - Settings bundle modal, preview, and review-sweep fixes (`dashboard-settings-tiers-badges.js`, `dashboard-settings-tiers-bundle.css`):
     - Remove `.bm-tier-badge-text` input, listeners, `entry.text`, `textErr`, and `.bm-tier-badge-text` CSS rules (`dashboard-settings-tiers-bundle.css:158,165,169,172`). Keep 3-mode selector (`inherit` | `harness` | `custom`), color picker (`<input type="color">`, hidden unless `custom`), live preview (`span.hb.sm`), and error span.
     - **Fix hex-case dirty overwrite:** Compare hex case-insensitively in `sameTiers()` (`line 113`) and `same()` (`line 102`), and preserve raw stored `src.color` in `seedModal()` (`line 264`, lowercasing only for the native color input's `.value` attribute until edited) so a routing-only modal save never marks `tierBadges` dirty or overwrites raw `tier_badges`.
     - **Fix single-tier Project shadow preview leak:** In `syncRef()` (`line 206`), gate slot resolution on the effective bundle in `S.view.bundles` having `b.slots` (passing `""` when `!b || !b.slots`), while keeping Global bundle matrix (`dashboard-settings-tiers-bundle-matrix.js`) previews of `view.global_bundles` multi-tier rows intact.

5. **Localization & Manual (`internal/wsi18n/tables/*.json`, `ai-docs/manuals/config-settings-ui.md`):**
   - Update all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) for `js.settings.key.agent.tier_routing_tier_badges.{label,description}` and `js.settings.tier_routing.badge.mode.{label,inherit,harness,custom}` so wording accurately reflects per-tier background color selection (never badge text override).
   - Update `ai-docs/manuals/config-settings-ui.md:67` to document that `agent.tier_routing_tier_badges` controls per-slot background color (`inherit`, `harness`, or `custom` `#RRGGBB` color only).

### Result (457fb33513) - 2026-12-15

Implemented the three per-tier background modes. Custom accepts only a validated `#RRGGBB` color. Legacy reads ignore per-tier text. Bundle defaults keep their original text and color contract. The server, shared TypeScript helper, modal, picker, HUD and composers can carry text and background independently. The settings manual and 11 locale tables use the existing catalog IDs.

The lead included Sweep 4 findings S4-02 through S4-07 in this phase. Routing-only edits and renames omit unchanged badge maps, preserving uppercase hex and unrelated raw fields. Spawn and web-research paths retain admission rank separately from the actual multi-tier slot. Project single-tier shadows cannot pick up a Global slot in graph or inspector previews. The Global matrix remains independent. Missing legacy slot metadata stays absent. No migration rewrites previously recorded development data.

The palette reuses resolved bundles. The measured 1,000-bundle render made 1,000 lookups without overrides and 1,004 with four overrides. Draft projection, comparison and staging live in strict TypeScript. Undo retains the latest 50 snapshots per scope and shares immutable badge maps. The dashboard test harness now preserves `WS_BUNDLE_BADGE_SHOTS` for retained browser captures.

#### Verification evidence

- Both independent reviewers cleared `6045594ed7..457fb33513` with no findings.
- The frontend build, both TypeScript checks and the source contract passed. Of 3,897 frontend tests, 3,894 passed and three unrelated Chromium opt-ins skipped. The build emitted zero diagnostics and one existing 1.0 MB size advisory for `remote-chat.mjs`. All 36 badge, picker and composer VM tests passed.
- Both requested Chromium suites passed twice. The second run retained 17 captures. Inspected the native glyphs on custom backgrounds, bundle text with the native pi-rpc ring, HUD and composer fallback after deletion. Computed styles covered all four states, real save and reload, and modal overflow.
- The package asset check, diff check, TestTestwaitRatchet and TestWindowsTestStaticGuards passed. The MCP race filter `TierRouting|Settings|Manifest|Transfer|TierBundle` passed. The aggregate race run passed wsconfig, wsconfigservice, wslive, wsi18n and wspackage.
- The aggregate run exposed stale cached fixture data in TestWebResearchRoutingBundleSlots. The two new shadow fixtures now call InvalidatePath after writing raw legacy Project config. Both tests passed three times with and without the race detector.
- The full wsagent race run failed in TestPooledSummaryActionIODelta (base still expects record.go:530, actual site :532), TestCloseSlotConcurrentWakeNoRaceOrPanic, TestLeverHoldWaitsForTheCompaction and TestRecoveryInstalledWhiteboardGuidance/companion_work (Git subprocess failures), plus the corrected fixture above. The independent rerun excluded only the known pooled test. Git segfaulted in TestWorktreeReleaseRefusesSpawnsThatResolveIntoIt and TestBuiltinAgentWorkerProfiles. TestChildWaitingExpiryRetriesAfterFailedClose timed out and TestAuthRefreshQueueWaitsForBackgroundTasks/queue failed. The rerun had zero routing failures and zero race warnings, plus two compaction fixture log warnings. The lead confirmed those unrelated failures are outside this phase.
- The initial wsdashboard run hit Go's ten-minute package timeout. It reported two races in TestCompanionBrainUnreadRailSSE and TestCompanionDirectorNoOneShotChargesNothing against loadLockProfiles, plus failures in TestCompanionRemoteBindingAndDirectoryTransitions and TestEntryRowsStreams.
- The independent wsdashboard race run with a 40-minute timeout finished in 2160.839s with zero routing failures, zero race warnings and five net/http cookie diagnostics. Only TestOutsideListingDoesNotExecuteGitFilters/{clean,process} (missing control marker) and TestProxyHTTPBodyLimitsAndShapes (client timeout) failed. The lead confirmed these are out of scope. Both passed together in isolation with `-race -count=1` in 14.061s, including clean and process, with no skips or warnings.
- The final wsagent and wsdashboard race filter `TierBundle|TierBadge|TierRouting.*Badge|TierRoutingStylesAreScoped|WebResearchRouting|CompanionTier` passed all 45 top-level tests with zero skips and warnings. The two unfiltered package suites remain non-green as detailed above.

## Verification

1. **Go unit, race, parity, i18n, and static-guard suites** (run heavy `-race` suites via `ws/exec.locked`, narrow checks via `ws/exec.shell`):
   - `go -C agents-plugin-tool test -race -count=1 ./internal/wsconfig ./internal/wsconfigservice ./internal/wsagent ./internal/wslive ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage`
   - `go -C agents-plugin-tool test -race -count=1 ./internal/mcp -run 'TierRouting|Settings|Manifest|Transfer|TierBundle'`
   - `go -C agents-plugin-tool test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - Required Go test coverage:
     - `wsconfig`: strict `ParseTierRoutingTierBadges` rejects `text` on `custom`/`harness`/`inherit` and accepts `custom` with `#RRGGBB` `color` only; `ReadTierRoutingTierBadges` forgivingly ignores legacy `0.55.9-dev` `text` and drops missing/invalid `color`; `agent.tier_routing_badges` T0 schema unchanged.
     - `mcp`: `tierRoutingTierBadgesValueSchema` and `config.tune` / transfer / catalog drift tests pass.
     - `wsagent`: `TestTierBundleSpawnProjections` and `TestTierBundleLegacyRecordAndLeadFallback` updated; new regression test confirming a single-slot Project bundle shadowing a multi-tier Global bundle emits `TierBundleTier == ""` across `Spawn`, `Record`, `State`, `closedState`, `durableHistoryProjection`, and `SpawnAgentEvent`.
     - `wsdashboard`: `pageview_tier_badges_test.go` verifies all 6 resolution cases (including `(4201)=a` unset-bundle + `custom` -> `{Color, FG}` with empty `Text`, and `(4202)=a` set-bundle + `harness` -> `{Text}` with empty `Color`/`FG`), plus HTML rendering checks on `{{template "hb"}}` (`data-hb-text` and `data-hb-bg` emitted independently) and `TestTierRoutingStylesAreScoped`.
2. **Frontend build, contract, and unit tests:**
   - `node agents-plugin-tool/frontend/build.mjs --install` (0 warnings)
   - `npm run --prefix agents-plugin-tool/frontend verify` (`tsc` browser + test, `node --test "src/**/*.test.ts"` including updated `bundle-badge.test.ts` covering all 6 resolution cases + 4 DOM attribute states + forgiving legacy `text` read, and `npm run contract`)
   - Dashboard Node `vm` suites covering `testdata/bundle-badge-surfaces.test.cjs`, `testdata/tier-routing-badges-ui.test.cjs`, and `testdata/lead-popover.test.cjs`, including:
     - No `.bm-tier-badge-text` input rendered in the bundle modal.
     - Routing-only modal edit with uppercase stored hex (`#ABCDEF`) does not dirty `tierBadges` or emit `request.tier_badges`.
     - Single-tier Project shadow in `syncRef` (bare row / inspector) does not leak Global per-tier override.
     - Partial badges (`text`-only and `color`-only) synchronize cleanly across `#head-hb` -> `composerSync`, compact composer, HUD, and tier picker.
3. **Playwright browser visual & behavioral verification** (using condition-based waits, no `waitForTimeout`):
   - Run `testdata/tier-routing-badges.browser.cjs` and `testdata/bundle-badge-surfaces.browser.cjs` (or updated Playwright assertions) verifying computed CSS styles across all 4 `.hb` states:
     - Bundle set + `harness` mode (`(4202)=a`): `::before` renders bundle 2-char text while computed `background-color`, `color`, and `box-shadow` match native `.hb[data-h]` (including `codex_openai` green inset ring / `pi-rpc` border).
     - Bundle unset + `custom` mode (`(4201)=a`): `::before` renders native harness glyph (`Cl`/`Co`/`Ag`) while computed `background-color` and WCAG AA `color` match the tier's custom color with `box-shadow: none`.
     - Bundle modal slot editor shows mode selector + color picker (no text input) without layout overflow.
