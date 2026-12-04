---
title: "가이드 페이지 3단계: 컴패니언 하니스·티어 설정 및 아바타 페르소나 안내 추가"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 94bf5810612ab6f0
sage-review-completeness-reviewed: 94bf5810612ab6f0
completed: 2026-12-04
---

# Home Guide Step 3: Companion Harness/Tier Configuration & Avatar Persona Guidance

## Compatibility

- **Compatibility tier: T0 (transparent / additive).**
- **Cross-version surfaces verified:**
  - Config keys: reuses existing global-only keys `dashboard.companion_work_tier` and `dashboard.companion_body_tier` (`agents-plugin-wsflow/dashboard-config-manifest.json:298-312`) via existing `POST /api/config/set` and `POST /api/config/reset`. No new config keys, schema changes, or manifest pattern changes.
  - HTTP API: reuses existing `GET /api/companion/agents` (`agents-plugin-tool/internal/wsdashboard/companion_agents_route.go:10-43`) returning `resolved_agents.{work,body,options}`. No endpoint, wire shape, or `/mcp` hello change.
  - Older-daemon degradation: if an older daemon lacks `GET /api/companion/agents` (a missing route may return a generic 404; the current daemon returns `404 upgrade_required` when no readback callback is bound, `agents-plugin-tool/internal/wsdashboard/companion_agents_route.go#L12-L13`, `agents-plugin-tool/internal/wsdashboard/companion_agents_route.go#L37-L41`), the Step 3 tier block shows the non-blocking `load_failed` warning pill while preserving level selection, VRM pack import/activation, and persona deep-link behavior.
  - Client & i18n assets: purely additive JS/CSS changes in `dashboard-onboarding-vrm.js`, `dashboard-onboarding.css`, optional shared helper extracted from `dashboard-settings-companion-agents.js` (wired in `pages.go` if split), and additive keys across all 11 locale files in `agents-plugin-tool/internal/wsi18n/tables/*.json`. No persistent store format changes.

## Background

Home Guide Step 3 ("Basic · Step 3 of 7 — Set up your Companion", rendered by `WsOnboarding.vrm` in `dashboard-onboarding-vrm.js` and registered in `dashboard-onboarding.js`) currently lets a user choose only `dashboard.companion_level` (`off` | `messenger` | `avatar`) and 3D VRM avatar packs (`dashboard.companion_pack`). Two onboarding gaps result:

1. **No Companion harness/tier control or live availability readback:** Users enabling Messenger or Avatar during onboarding must leave the guide and navigate to `/settings?section=companion` to inspect or change which harness, tier, and model powers the Companion Co-Lead (`dashboard.companion_work_tier`) or 3D Puppeteer (`dashboard.companion_body_tier`), and cannot see whether an authenticated harness is actually available.
2. **Avatar mode omits Companion Persona guidance:** In `dashboard-onboarding-vrm.js:290-303,321-322`, the `data-onboarding-persona` deep-link button (`-> /settings?section=companion_soul`) is rendered only inside `messengerReady()` and omitted in `"avatar"` mode (both before and after choosing a VRM pack). However, backend persona resolution (`companion_persona.go:24-26,478-481,492-498`, `cmd/ws-mcp/companion_runtime.go:346-349`) works identically in `"avatar"` mode with precedence `user persona.md > picked preset > active VRM pack persona > embedded default`. Avatar-mode users are left with the impression that a 3D VRM pack fixes their Companion's persona, or must discover `/settings?section=companion_soul` on their own.

## Grounded Codebase Surface

- **Home Guide Step 3 & Onboarding Host:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-vrm.js:24-31,142-158,290-325,495-522` — `WsOnboarding.vrm` Step 3 UI, `dashboard.companion_level`, `messengerReady()` (`data-onboarding-persona` -> `/settings?section=companion_soul`), and 3D VRM pack selector.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js:32,73-88,133,553,563-580,641-663` — step registration, completion rule (`level === "messenger" || (level === "avatar" && !!f.companionPack)`), and `ctx` surface (`ctx.api`, `ctx.postJson`, `ctx.setConfig`, `ctx.resetConfig`, `ctx.config`, `ctx.remember`, `ctx.openSettings`).
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.css#L100-L109, #L179-L189` — `.wob-ready`, `.wob-ready-actions`, `.wob-tier`, `.wob-tier-note`, `.wob-link-pill`.
  - `agents-plugin-tool/internal/wsdashboard/pages.go:156-166,759` — Home/dashboard script list (`dashboardScriptFiles`, includes `dashboard-onboarding-vrm.js`) vs Settings-only script list (`SettingsScript`, includes `dashboard-settings-companion-agents.js`).
- **Config Keys & Live Companion Agent Resolution API:**
  - `agents-plugin-wsflow/dashboard-config-manifest.json:298-312` — global-only `dashboard.companion_work_tier` (Brain / Co-Lead: Messenger, Soul/Episodes memory, background orchestration; `auto` defaults to `medium` on first eligible auto harness) and `dashboard.companion_body_tier` (Puppeteer / 3D VRM reactions & stage quips; `auto` defaults to `small`).
  - `agents-plugin-tool/internal/wsdashboard/companion_config.go:52-53` and `agents-plugin-tool/internal/mcp/dashboard_config.go:96` — config accessors referencing the companion tier keys.
  - `agents-plugin-tool/internal/wsdashboard/companion_agents_route.go:10-43` — `GET /api/companion/agents` returning `resolved_agents.{work,body,options}` with `CompanionTierResolution` (`configured`, `harness`, `tier`, `bundle`, `model`, `effort`, `provider`, `available`, `fallback_reason`).
  - `agents-plugin-tool/cmd/ws-mcp/companion_tiers.go:16-59` and `agents-plugin-tool/cmd/ws-mcp/dashboard.go#L508` — daemon wiring for companion tier resolution.
  - `agents-plugin-tool/internal/wsagent/companion_tier.go#L61-L155, #L221-L235, #L255-L318` — `ResolveCompanionTier` (`auto` default-model fallback at `:135-140`, explicit slot lookup at `:226-229`, with missing-slot rejection in `agents-plugin-tool/internal/wsagent/agent_tools.go#L772-L790`) and `CompanionTierOptions` (`:262-318`, listing `auto` plus explicit `agents.tier` slots where `slot.Model != ""`, aliases, and routing bundles).
- **Backend Persona Resolution:**
  - `agents-plugin-tool/internal/wsdashboard/companion_persona.go:24-26,478-481,492-498` — mode-independent Soul persona precedence: user `persona.md` > picked preset > active pack persona > embedded default preset.
  - `agents-plugin-tool/cmd/ws-mcp/companion_runtime.go#L346-L350` reads the resolved persona name; Brain launch reads the full persona through `CompanionBrainLaunchPrompt` (`agents-plugin-tool/cmd/ws-mcp/companion_runtime.go#L430-L433`, `agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L178-L183`) in both messenger and avatar modes.
- **Settings UI Reference, Localization & Tests:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-companion.js:330-348,392-425` — Companion section mounting for `work_tier` (Brain) and `body_tier` (Body / Puppeteer).
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-companion-agents.js:10-224` — `<select>`, resolved readback pill, `fallback_reason`, and `agy` ACP terms notice (`js.lead.agy.terms`).
  - `agents-plugin-tool/internal/wsi18n/tables/*.json` — 11-locale dashboard translation tables; `js.onboarding.vrm.pick_persona` already exists in all 11 locales (line 1892), alongside `js.settings.companion.agents.*`, `js.settings.key.dashboard.companion_work_tier.label`, `js.settings.key.dashboard.companion_body_tier.label`, and `js.lead.agy.terms`.
  - `agents-plugin-tool/internal/wsdashboard/testdata/onboarding-companion.test.cjs` — Step 3 unit tests (fake DOM; `ONBOARDING_FILES` in `testdata/onboarding-fake-dom.cjs`; note `onboarding-fake-dom.cjs` currently lacks `Option`/`<select>` option-value semantics).
  - `agents-plugin-tool/internal/wsdashboard/testdata/onboarding.browser.cjs:283-346` — Playwright end-to-end assertions for Step 3 (`off` -> `messenger` -> `avatar` + VRM import).

## Decisions

- **(2107) [confirmed, renumbered from (78)] Role selectors shown in Guide Step 3 = option (b):** Show `dashboard.companion_work_tier` (Brain / Co-Lead) whenever `level !== "off"` AND `dashboard.companion_body_tier` (Puppeteer / Body) whenever `level === "avatar"`, matching `/settings?section=companion`.
  - Rejected: option (a) — showing `dashboard.companion_work_tier` alone in Step 3 and leaving `body_tier` only in Settings.
- **(2108) [confirmed, renumbered from (79)] Step 3 completion rule & layout placement = option (a):** Keep `auto` valid out-of-the-box (non-blocking Step 3 completion — `dashboard-onboarding.js:133` remains unchanged — while showing the live resolved harness/model pill and an explicit warning when `available === false`) and place the Companion harness/tier controls directly under the `dashboard.companion_level` section above the 3D VRM avatar cards.
  - Rejected: option (b) — blocking Step 3 completion when `auto` or `available === false`, or placing the tier controls elsewhere.
- **Avatar-mode Persona guidance (owner requirement):** Extend Step 3 so `"avatar"` mode also surfaces Companion Persona guidance and the `data-onboarding-persona` deep-link button (`-> /settings?section=companion_soul`, NOT a heavy inline persona editor), visible in `"avatar"` mode both before and after a 3D VRM pack is selected. Include clear localized copy stating that the Soul's persona can be customized independently of the 3D VRM pack's default persona. Reuse existing `js.onboarding.vrm.pick_persona` (already present in all 11 locales) for the button label and add a dedicated localized guidance-note key across all 11 locale tables.
- **Compatibility Tier:** `T0` (transparent / additive) — see `## Compatibility`.
- **Default-model harness UX (client-side, backend unchanged):** Keep `CompanionTierOptions` (`companion_tier.go:262-318`) unchanged so explicit `<harness>.<tier>` choices continue to require a configured `agents.tier` slot (`companion_tier.go:226-229`; missing-slot rejection: `agents-plugin-tool/internal/wsagent/agent_tools.go#L772-L790`). When `GET /api/companion/agents` returns only the `auto` option (no explicit launchable choices are offered; this alone does not establish harness authentication or availability, `agents-plugin-tool/internal/wsagent/companion_tier.go#L262-L285`), inspect role `available` separately: if a visible role is `available === true`, render the live resolved readback pill (e.g., `<harness> · harness default model`) with a concise localized note explaining that `auto` uses the harness default model and linking to `/settings?section=agents` (matching Step 1's tier drawer at `dashboard-onboarding-tiers.js:551-553`, where `agents.tier` slots can actually be defined) to configure explicit tier overrides; if `available === false`, rely on the unavailable warning state instead of claiming an active default model.

## Prior Decisions

- 261130-feat-ws-companion-three-tier-activation (2026-11-30, commit b6f43372): "The persona title is left out of Home's messenger confirmation to avoid fetching /api/companion/soul on Home." — bearing: constrains
- c1368614 (2026-11-28, commit): "Tier-2 (companion-work Brain) is an unlisted Mobile Full Lead owning direct Messenger, Persona, Soul" — bearing: supports
- ca060e8b (2026-12-02, commit): "Implemented Option A ((2047)=a) inline 4-tier & effort mapping drawer (small, medium, large, xlarge) in Step 1 Harness Setup" — bearing: constrains
- 7a1dae19 (2026-11-28, commit): "Zero writes on read paths; persona-preset is <=256 B, written only for a non-default pick, and excluded from ZIP export." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-onboarding-vrm.js, dashboard-onboarding.css, 11 internal/wsi18n/tables/*.json files and existing onboarding tests |
| scope.surface | public-interface | Home Guide controls and localized copy; existing config and HTTP contracts reused |
| scope.new_public_symbol | no | no new config key or endpoint; optional helper is internal to dashboard scripts |
| scope.new_type_contract | no | existing CompanionTierResolution and CompanionTierOption shapes reused |
| scope.test_surface | existing | internal/wsdashboard/testdata/onboarding-companion.test.cjs, onboarding.browser.cjs, frontend-settings-companion-agents.test.js |
| complexity.reuse_points | confirmed | read WsSettingsCompanionAgents formatting, global setConfig/resetConfig, companionAgentsRoute and persona resolver |
| complexity.side_effect_risk | moderate | writes daemon-wide companion launch bindings and asynchronously refreshes readback |
| risk.correctness | moderate | stale save/readback ordering, missing options and unavailable harness states must preserve selection and completion |
| risk.fit | moderate | settings-only helper context differs from onboarding; role visibility and avatar guidance must fit existing cast layout |
| risk.test | moderate | fake DOM, browser modes, bundle wiring and 11-locale parity all need coverage |
| risk.security_or_contract | moderate | global launch configuration and agy terms are exposed through existing same-origin APIs |

## Phases

### Phase 1: Expose Companion Harness/Tier Controls, Live Readback & Avatar Persona Guidance in Guide Step 3

**Goal:** Let users inspect and configure Companion harness/tier bindings directly inside Home Guide Step 3 and discover independent Soul Persona customization in `"avatar"` mode, without navigating away to hunt through Settings.

**Planned Changes:**
1. **Shared Companion-Agent Formatting Helper or Lightweight Onboarding Adapter:**
   - Because `dashboard-settings-companion-agents.js` is only bundled into `SettingsScript` (`pages.go:759`) and couples to Settings-only `ctx.submitConfig`, `ctx.byKey`, `ctx.specFor`, and `ctx.renderKeyProvenance`, either extract a pure formatting/option-building helper (included in both `dashboardScriptFiles` and `SettingsScript` in `pages.go` plus `ONBOARDING_FILES` in `testdata/onboarding-fake-dom.cjs`) or implement a compact onboarding adapter directly inside `dashboard-onboarding-vrm.js` using `GET /api/companion/agents`, `ctx.config(...)`, `ctx.setConfig(...)`, `ctx.resetConfig(...)`, and `ctx.remember(...)`.
   - Selecting `auto` (`""`) resets the global config key via `ctx.resetConfig(key)` (mirroring `dashboard-settings-companion-agents.js:120`); selecting an explicit option saves via `ctx.setConfig(key, value)` (global scope), updates cached snapshot state via `ctx.remember(...)`, and refreshes `GET /api/companion/agents` without flickering back to `auto`.
   - If the configured value is absent from `options` (unavailable or custom), keep it selectable with the existing `js.settings.companion.agents.custom` label so `fallback_reason` can explain it.
2. **Tier Control Visibility, Layout & Readback States (`(2107)=b`, `(2108)=a`):**
   - Render a Companion Harness/Tier section directly below the `dashboard.companion_level` (`choice()`) section and above the 3D VRM avatar cards (`cast()` / `optIn()`) whenever `st.level !== "off"` (hidden when `st.level === "off"`).
   - When `st.level === "messenger"`, show the Brain / Co-Lead selector (`dashboard.companion_work_tier`). When `st.level === "avatar"`, show both `dashboard.companion_work_tier` (Brain / Co-Lead) and `dashboard.companion_body_tier` (Puppeteer / Body), matching `/settings?section=companion`.
   - For each shown role, display the `<select>`, live resolved readback pill (`harness · model · effort`, using `js.settings.companion.agents.default_model` when `model === ""`, `ok` / `warn` / `fail` styling), `fallback_reason` line when present, `available === false` warning state, and the `agy` ACP terms notice (`js.lead.agy.terms`) once whenever any visible role's configured value targets `agy` (matching `valueHarness(currentValue) === "agy"` in `dashboard-settings-companion-agents.js:156-179`; `auto` never triggers it).
   - When `options` contains only `auto` and at least one visible role resolves with `available === true` (inspect role `available` separately, `agents-plugin-tool/internal/wsagent/companion_tier.go#L262-L285`), surface a concise localized note explaining that `auto` uses the harness default model and how to define explicit `agents.tier` slots in Agents Settings, with a deep-link button to `/settings?section=agents` via `ctx.openSettings` (matching `dashboard-onboarding-tiers.js:551-553`). When a visible role has `available === false`, render the unavailable warning state (and its `fallback_reason` if present) rather than the default-model note.
   - Keep Step 3 completion (`dashboard-onboarding.js:133`) non-blocking on `auto` and `available === false`, and never wake or load the companion brain.
3. **Avatar-Mode Persona Guidance (Owner Requirement):**
   - Extend `"avatar"` mode in `dashboard-onboarding-vrm.js` so the Companion Persona guidance and deep-link button (`data-onboarding-persona="1"` -> `ctx.openSettings("/settings?section=companion_soul")`, using `js.onboarding.vrm.pick_persona`) appear in `"avatar"` mode both when no VRM pack is active yet and after a VRM pack is active (preserving `"messenger"` mode's existing `data-onboarding-persona` button and `open_messenger` shell action).
   - Pair the button in `"avatar"` mode with concise localized guidance text stating that the Soul's persona can be customized independently of the 3D VRM pack's default persona. Do NOT add an inline persona editor in Step 3 and do NOT fetch `/api/companion/soul` on Home (preserving `261130-feat-ws-companion-three-tier-activation`).
4. **11-Locale Parity & Styling:**
   - Reuse existing 11-locale keys (`js.onboarding.vrm.pick_persona`, `js.settings.companion.agents.*`, `js.settings.key.dashboard.companion_work_tier.label`, `js.settings.key.dashboard.companion_body_tier.label`, `js.lead.agy.terms`) wherever wording fits cleanly, and add all new Step 3 tier-section and avatar-persona guidance keys across all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/*.json`.
   - Style the Step 3 tier controls, readback pills, warning/fallback notes, and avatar persona guidance in `dashboard-onboarding.css` following Werkschaft's borderless Material tonal surface tokens (`ai-docs/manuals/dashboard-style.md`) for both dark and light themes with zero horizontal overflow.

**Verification:**
- Unit tests in `agents-plugin-tool/internal/wsdashboard/testdata/onboarding-companion.test.cjs` (extending `testdata/onboarding-fake-dom.cjs` with minimal `<select>`/`<option>` value support — e.g. `Option`, `select.add`, `options`, and `value` — as needed to drive `<select>` changes in fake DOM, and keeping `onboarding-companion.test.cjs` under 40,960 bytes; split only if needed) verifying:
  - `off`: tier controls hidden, no `data-onboarding-persona`.
  - `messenger`: `dashboard.companion_work_tier` shown (`body_tier` hidden), live resolved readback pill rendered, changing to explicit tier calls `POST /api/config/set` (global scope) and re-fetches `/api/companion/agents`, resetting to `auto` calls `POST /api/config/reset`, `available === false` and `fallback_reason` render warning/fallback states without blocking Step 3 completion, explicit `agy` selection shows `js.lead.agy.terms` (while `auto` does not), `options` containing only `auto` with `available === true` shows the default-model hint linking to `/settings?section=agents` (and `available === false` does not show the default-model hint), and `data-onboarding-persona` routes to `/settings?section=companion_soul`.
  - `avatar` (both without an active pack and with an active pack): both `dashboard.companion_work_tier` and `dashboard.companion_body_tier` shown directly below `dashboard.companion_level` and above the 3D VRM avatar cards; `data-onboarding-persona` button and independent-of-VRM-pack persona guidance are rendered and route to `/settings?section=companion_soul`; Step 3 completion still depends only on selecting a VRM pack (non-blocking on `auto`/`available === false`), and the companion brain is never woken.
  - Older-daemon 404 on `/api/companion/agents` degrades cleanly to `load_failed` without breaking Step 3.
- Settings regression test (`agents-plugin-tool/internal/wsdashboard/frontend-settings-companion-agents.test.js`) passing if any helper is extracted from `dashboard-settings-companion-agents.js`.
- Go i18n & dashboard asset/API test suites (`internal/wsi18n/...`, `internal/wsdashboard/...`) verifying 11-locale key parity and script bundling.
- Playwright browser test (`agents-plugin-tool/internal/wsdashboard/testdata/onboarding.browser.cjs`) extended to assert:
  - `messenger` mode: `work_tier` visible, `body_tier` hidden, live readback pill visible, `data-onboarding-persona` visible.
  - `avatar` mode (before and after VRM pack import): both `work_tier` and `body_tier` visible above the cast cards, live readback pills visible, `data-onboarding-persona` visible and independent-persona guidance present, dark & light theme screenshots with no overflow (`checkNoOverflow`).

### Result (b2cf52288) - 2026-12-04

Implemented the single in-scope phase in `b2cf52288`.

- Added a compact onboarding adapter inside `dashboard-onboarding-vrm.js`, leaving the Settings companion adapter and backend resolution unchanged. Brain appears in Messenger and Avatar; Puppeteer appears only in Avatar. Both controls sit immediately below the level choice and above the VRM cast.
- Global explicit saves use `ctx.setConfig`; Auto uses `ctx.resetConfig`. Local snapshot values own the selected option, writes are serialized, and sequence tokens discard stale readbacks. Missing/custom bindings remain selectable. Readback covers resolving, available, fallback, unavailable and older-daemon 404 states.
- Added available-role-only Auto/default-model guidance and the Agents settings link. The agy ACP notice appears once for visible explicit bindings, including aliases, bundles and missing explicit agy slots.
- Added avatar persona guidance and the Soul settings link before and after pack selection. Messenger keeps its existing open action. Completion at `dashboard-onboarding.js:133` is unchanged; Home never fetches Soul or wakes the Brain.
- Added two native translations in each of the eleven locale tables. The existing Home/frame i18n keep list now retains the companion-agent strings and the two role labels, verified against the served asset table.
- Extended the fake DOM with select/option values and deferred route responses. Split the existing browser Step 3 section into `testdata/onboarding-companion.browser.cjs` to keep the browser runner below 40,960 bytes. Final source sizes: VRM adapter 31,105 bytes; Companion unit suite 29,610 bytes; browser runner 39,679 bytes.
- Fixed one stale tier-drawer test assertion after reproducing it against base `b3d974bf1`: onboarding loads one global and one project snapshot; the drawer must not add another read. No production workaround was introduced.

Verification:

- Local focused Node: Companion + Settings companion-agent suites passed 31/31; related onboarding, tier drawer, release-notes and VRM discovery suites passed 39/39. No local Go tests or builds ran.
- w5090 preparation: `node frontend/build.mjs --install` and `python3 scripts/generate-package-assets.py` passed; final gofmt and generated-package checks passed.
- w5090: `go test -count=1 ./internal/wsi18n/...` passed, including eleven-locale parity. Targeted non-short dashboard API/asset/Home/onboarding/i18n suites and `TestOnboardingWizardBrowser` passed.
- w5090 final scoped gate: `go test -short -race -count=1 ./internal/wsi18n/... ./internal/wsdashboard/...` passed (74.033s / 247.930s); `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wsi18n/...` passed; `go test -count=1 -v ./internal/wsdashboard/... -run '^TestOnboardingWizardBrowser$'` passed (28.54s, six tour steps).
- Browser assertions cover off/Messenger/Avatar role visibility, readback pills, persona guidance before and after import, order above cast cards, and dark/light overflow. Inspected top and scrolled-control captures under `ai-docs/assets/captures/261204-guide-step3/` (ignored generated PNGs), including `f2-step2-avatar-agents-dark.png` and `f2-step2-avatar-agents-light.png`. No approved visual reference is linked, so reference comparison is n/a.
- Fresh independent `code-review-lite`: clean, no Critical or Important findings. Full artifact: `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@070b7e1d/review-paths/f0722f83-01-findings.md`. Reviewer performed static correctness/test-integrity review; no duplicate test run or separate fit review was allocated.
- Broader `bash scripts/ci-test-shard.sh lite all` failed at pre-existing `internal/wsrsrc/TestValidateRealTree`: required `lead-discuss/lead-discuss.md` is absent from the checkout and base `b3d974bf1`; this branch changes no `rsrc/` files. The daemon restart made that job's full retained output unavailable through `exec.tail`; no module-wide pass is claimed. Per lead direction, recorded this unrelated baseline observation and completed only the remaining affected scoped checks, without another broad run.

Decisions: retained T0 additive compatibility and settled decisions (2107)=b / (2108)=a. No new API/config contract, shared helper extraction, backend resolution change, merge, push, release, or live daemon/app mutation. Generated captures and logs remain ignored; only task files were committed.

Unresolved: the unrelated baseline `wsrsrc/TestValidateRealTree` failure above. No in-scope acceptance or review findings remain.

Omitted: visual-reference comparison (none linked); broader-suite rerun (lead explicitly directed scoped verification after the baseline failure); independent fit review (not allocated by lite).

## Constraints

- **Global-only keys:** `dashboard.companion_work_tier` and `dashboard.companion_body_tier` are global-only (`dashboard-config-manifest.json:298-312`); onboarding writes must use global scope (`ctx.setConfig` / `ctx.resetConfig`) and stay consistent with `/settings?section=companion`.
- **No duplicated resolution logic:** Reuse `GET /api/companion/agents` (`CompanionTierResolution` and `options`) as the sole source of truth rather than duplicating tier/harness resolution in client JS.
- **Never wake the Companion Brain or fetch Soul on Home:** Step 3 must not call any brain/warm endpoint (enforced by `onboarding-companion.test.cjs:101`) and must not fetch `/api/companion/soul` on Home (`261130-feat-ws-companion-three-tier-activation`).
- **11-locale parity:** Maintain complete translation coverage across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` files.
- **Do not break Settings companion panel:** Any helper extraction from `dashboard-settings-companion-agents.js` must preserve Settings' `ctx.submitConfig`, provenance drawer, and reset behavior.
- **File size cap:** Keep `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-vrm.js` (~23.8 KB) and `agents-plugin-tool/internal/wsdashboard/testdata/onboarding-companion.test.cjs` (~17.9 KB) each under the 40,960-byte merge-size guard (extract a small shared helper or split test file if approaching the limit).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
