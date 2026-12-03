---
title: "가이드 페이지 3단계: 컴패니언 하니스·티어 설정 추가"
---

# Home Guide Step 3: Companion Harness & Tier Configuration

## Compatibility

- **Expected tier: T0 (additive)** — verify concretely before `ready/` promotion.
- Reuses existing global config keys (`dashboard.companion_work_tier`, `dashboard.companion_body_tier` in `agents-plugin-wsflow/dashboard-config-manifest.json:298-312`) and existing HTTP endpoint (`GET /api/companion/agents` in `companion_agents_route.go:10-43`).
- Purely UI/client-layer wiring in `dashboard-onboarding-vrm.js` (plus optional shared frontend helper extracted from `dashboard-settings-companion-agents.js` and 11-locale i18n entries in `internal/wsi18n/tables/*.json`); no store, wire protocol, or config schema change is expected.

## Problem / Motivation

Home Guide Step 3 ("기본 · 7단계 중 3단계 — 컴패니언을 설정하세요", rendered by `WsOnboarding.vrm` in `dashboard-onboarding-vrm.js` and registered in `dashboard-onboarding.js`) currently lets a user choose only `dashboard.companion_level` (`off` | `messenger` | `avatar`) and 3D VRM avatar packs (`dashboard.companion_pack`). It omits any control or readback for which harness, tier, and model powers the Companion Co-Lead.

As a result, new users enabling Messenger or Avatar during onboarding must leave the guide and hunt down `/settings?section=companion` to inspect or change the Companion harness/tier, and cannot see whether an authenticated harness is actually available for Companion work.

## Grounded Codebase Surface

- **Home Guide Step 3 & Onboarding Host:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-vrm.js:24-31,142-158,304-325,495-522` — `WsOnboarding.vrm` Step 3 UI, `dashboard.companion_level`, and 3D VRM pack selector.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js:32,73-88,553,563-580,641-660` — step registration and `ctx` surface (`ctx.api`, `ctx.postJson`, `ctx.setConfig`, `ctx.resetConfig`, `ctx.config`, `ctx.openSettings`).
- **Config Keys & Live Companion Agent Resolution API:**
  - `agents-plugin-wsflow/dashboard-config-manifest.json:298-312` — global-only `dashboard.companion_work_tier` (Brain / Co-Lead: Messenger, Soul/Episodes memory, background orchestration; `auto` defaults to `medium` on first eligible auto harness) and `dashboard.companion_body_tier` (Puppeteer / 3D VRM reactions & stage quips; `auto` defaults to `small`).
  - `agents-plugin-tool/internal/wsdashboard/companion_config.go:52-53` and `agents-plugin-tool/internal/mcp/dashboard_config.go:96` — config accessors referencing the companion tier keys.
  - `agents-plugin-tool/internal/wsdashboard/companion_agents_route.go:10-43` — `GET /api/companion/agents` returning `resolved_agents.{work,body,options}` with `CompanionTierResolution` (`configured`, `harness`, `tier`, `bundle`, `model`, `effort`, `provider`, `available`, `fallback_reason`).
  - `agents-plugin-tool/cmd/ws-mcp/companion_tiers.go:16-59` and `agents-plugin-tool/cmd/ws-mcp/dashboard.go:486` — daemon wiring for companion tier resolution.
  - `agents-plugin-tool/internal/wsagent/companion_tier.go:61-155,262-310` — `ResolveCompanionTier` default fallback (`:135-140`) and `CompanionTierOptions` (`:262-310`).
- **Settings UI Reference & Localization:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-companion.js:330-348,392-419` — Companion section mounting for `work_tier` / `body_tier`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-companion-agents.js:10-224` — `<select>`, resolved readback pill, `fallback_reason`, and `agy` ACP terms notice.
  - `agents-plugin-tool/internal/wsi18n/tables/*.json` — 11-locale dashboard translation tables.

## Proposed Scope & Phases

### Phase 1: Expose Companion Harness/Tier Controls & Live Readback in Guide Step 3

**Goal:** Allow users to inspect and configure the Companion harness/tier directly inside Home Guide Step 3 without navigating away to `/settings?section=companion`.

**Planned Changes:**
1. **Shared Control / Onboarding Adapter:** Because `dashboard-settings-companion-agents.js` depends on Settings-specific `ctx.submitConfig`, `ctx.byKey`, `ctx.specFor`, and `ctx.renderKeyProvenance`, extract a shared rendering/resolution helper or build a lightweight onboarding adapter in `dashboard-onboarding-vrm.js` using `GET /api/companion/agents` plus `ctx.setConfig` / `ctx.resetConfig`.
2. **Role Selector Visibility & Layout:** Render the selected role tier control(s) (`dashboard.companion_work_tier` and, depending on `(78)`, `dashboard.companion_body_tier`) with live resolved readback pill (`harness` / `tier` / `model` / `effort`), `fallback_reason`, `available === false` warning state, and `agy` ACP terms notice consistent with `dashboard-settings-companion-agents.js`.
3. **Default-Model Harness UX Gap:** Address `CompanionTierOptions` (`companion_tier.go:262-310`) only listing `<harness>.<tier>` when `slot.Model != ""`, whereas `auto` falls back to the harness default model (`companion_tier.go:135-140`). Ensure clear UX when a user's authenticated harness (detected in Step 1 via `/support/choices` & `/api/account/status`) has no explicit `agents.tier` override yet.
4. **11-Locale Parity:** Add and verify localized strings across all 11 tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (keeping `dashboard-onboarding-vrm.js` aligned with i18n tests).

**Verification:**
- Go i18n & dashboard asset/API tests (`internal/wsi18n/...`, `internal/wsdashboard/...`, `internal/wsagent/...`).
- Browser/Playwright check verifying Step 3 renders resolved companion readback, updates `dashboard.companion_work_tier` (and `body_tier` per `(78)`) via `ctx.setConfig` / `ctx.resetConfig`, handles `available === false` and unconfigured `agents.tier` harnesses clearly, and links cleanly to `/settings?section=companion` via `ctx.openSettings` when needed.

## Constraints

- **Global-only keys:** `dashboard.companion_work_tier` and `dashboard.companion_body_tier` are global-only (`dashboard-config-manifest.json:298-312`); onboarding writes must use global config semantics and stay consistent with `/settings?section=companion`.
- **No duplicated resolution logic:** Reuse `GET /api/companion/agents` (`CompanionTierResolution` and `options`) as the source of truth rather than duplicating tier/harness resolution in client JS.
- **11-locale parity:** Maintain complete translation coverage across all 11 `internal/wsi18n/tables/*.json` files.
- **Do not break Settings companion panel:** Any helper extraction from `dashboard-settings-companion-agents.js` must preserve Settings' `ctx.submitConfig`, provenance, and reset behavior.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Open Decision Queue

Last ID: (79)

- (78) [open] [policy] Role selectors shown in Guide Step 3 (`dashboard.companion_work_tier` alone vs both `work_tier` and `body_tier`).
  - a) Show `dashboard.companion_work_tier` (Brain / Co-Lead) alone whenever `level !== "off"` for simpler onboarding, leaving `body_tier` in `/settings?section=companion`.
  - b) Show `dashboard.companion_work_tier` whenever `level !== "off"` AND `dashboard.companion_body_tier` whenever `level === "avatar"`, matching Settings.
- (79) [open] [policy] Step 3 completion rule and layout placement for the Companion harness/tier controls.
  - a) Keep `auto` valid out-of-the-box (non-blocking, showing the live resolved harness/model pill and a warning when `available === false`) and place controls directly under `dashboard.companion_level` above the 3D VRM avatar cards.
  - b) Require explicit selection (blocking Step 3 completion when `auto` or `available === false`) or use a different placement inside Step 3.
