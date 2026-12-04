---
title: "설정 창 좌측 섹션·워크플로우 IA 재정비 및 통합 검색 도입"
blocked-by:
  - 261203-feat-home-tutorial-hub-and-compaction-ux
related:
  - 261203-feat-home-tutorial-hub-and-compaction-ux: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 02b16a859f5c0a53
sage-review-completeness-reviewed: 02b16a859f5c0a53
completed: 2026-12-03
---

# `/settings` Left-Rail IA Reorganization, Cross-Section Search & Unified Compaction Widget Hosting

## Background

`/settings` currently mixes workflow, system, adapter, and legacy knobs in a rail with 5 existing groups / 13 section entries and section-local key/label/description search, and exposes `workflow.profile` targeted for deprecation (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-nav.js#L8-L17; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js#L608-L625; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json#L7-L7). A full 114+-key audit and interactive dark-theme visual mockup (`ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html` @ `fdcee97a19dc`) were reviewed and approved by the owner (`(26)=ok`).

In parallel, `e65d9ab18175` merged `ws-ext` into `develop`, adding the `extensions` section and `dashboard.extension_sources` (currently also cataloged in the `dashboard` adapter tab without a surface annotation; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json#L84-L84), bringing the planned reorganized rail to **5 groups / 15 sections** (the approved mockup has 5 groups / 14 sections before this Extensions addition; ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/catalog-data.js#L4-L30). Prerequisite ticket `261203-feat-home-tutorial-hub-and-compaction-ux` (now in `ready/`) adds the global boolean marker key `dashboard.lang_seeded` and owns replacing the 4 legacy bare compaction threshold inputs in `/settings` with the single-source compaction threshold K-input widget (preserving per-key scope/harness/reset/provenance/proposals/sibling rows per Ticket 1 `(47)`). This ticket aligns `dashboard.lang_seeded` catalog placement with Ticket 1 and relocates/hosts that already-mounted shared compaction widget inside the reorganized Workflow / Compaction section with cross-section search integration (zero duplicate widget implementation or UI divergence between Home Tutorial Ch.5 and `/settings`) (pending 261203-feat-home-tutorial-hub-and-compaction-ux).

## Decisions

- **(17)=a:** Option A lifecycle split across workflow sections (`workflow` -> `execution` -> `compaction` -> `review` -> `prompts`, T0; keep all legacy `?section=...` URL and `open_settings` section aliases working, mapping retired `profiles` -> `execution`).
- **(18)=a:** Add instant cross-section search across all `/settings` keys, localized labels, descriptions, group/section/subgroup names, and adapter tabs (upgrading the current section-local search in `dashboard-settings.js`).
- **(19)=a & (26)=ok:** Approved visual mockup `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html` (`fdcee97a19dc`, with sibling `catalog-data.js`, `app.js`, `styles.css`) is the canonical layout and key-reallocation reference (14 sections in mockup + `extensions` from `e65d9ab18175` = 15 sections).
- **(21)=a:** T0 UI deprecation of `workflow.profile` (`surface: "deprecated"`: hidden from default settings UI while backend/config parsing stays intact).
- **(22)=a + `e65d9ab18175` delta:** Full key reallocation into **5 left-rail `.snav-group-lbl` groups / 15 sections** with lightweight **in-section `.sgroup-head` subgroup headers**:
  - `workflow` (`워크플로`): `workflow` (`기본 · 화이트보드`: `basic`, `whiteboard`), `execution` (`실행 · 워크트리`: `worktree` incl. `worktree.profile.*`, `merge-guard`), `compaction` (`컴팩션`), `review` (`리뷰 · 티켓`: `review-policy`, `ticket-policy`), `prompts` (`프롬프트`).
  - `agents-models` (`에이전트 · 모델`): `agents` (`에이전트 · 티어`: matrix, `delegation` incl. `agent.profile.*`, `supervisor`, `werk-search`), `tier_routing` (`티어 라우팅`).
  - `account-auth` (`계정 · 음성`): `account` (`계정`), `voice` (`음성`).
  - `companion` (`컴패니언`): `companion` (`일반`), `companion_avatars` (`아바타 · 팩`), `companion_soul` (`소울 · 메모리`).
  - `system-adapters` (`시스템 · 어댑터`): `hosted` (`호스팅 세션`), `adapters` (`하네스 어댑터`: `claude`, `agy`, `dashboard`), `extensions` (`확장`).
  - `dashboard.extension_sources` gets `surface: "extensions"` and `dashboard.voice_*` (6 keys) get `surface: "voice"` (keeping `section: "dashboard"` per `dashboard_settings_ui_catalog_test.go` adapter-prefix rule, extending `catalogSurfaces` to accept `"deprecated"`, `"voice"`, `"extensions"`), so the `Dashboard` adapter tab retains its 10 baseline visible keys (`dash-net`, `dash-notify`, `dash-audit`).
  - Retire the standalone `profiles` section by moving `worktree.profile.*` into `execution` (`worktree` subgroup) and `agent.profile.*` into `agents` (`delegation` subgroup), updating `dashboard-settings-extras.js` profile editor mounting accordingly.
- **(56) [technical] `dashboard.lang_seeded` inherits Ticket 1's catalog surface and `adapters/dashboard` (`dash-notify`) subgroup when visible:** `dashboard.lang_seeded` is owned by prerequisite `261203-feat-home-tutorial-hub-and-compaction-ux` and must keep `section: "dashboard"` per `dashboard_settings_ui_catalog_test.go:90-92`. Preserve whichever `surface` annotation Ticket 1 lands: if Ticket 1 leaves `dashboard.lang_seeded` visible (parallel to `dashboard.onboarding_completed`), assign it to the `dash-notify` (`알림 · 초기 설정`) subgroup of the `Dashboard` adapter tab (10 baseline keys + `dashboard.lang_seeded` = 11 visible keys); if Ticket 1 assigns a dedicated hidden surface, preserve that surface (extending `catalogSurfaces` if needed) so the `Dashboard` adapter tab remains at 10 visible keys. *Rejected:* abusing `surface: "deprecated"` on a live non-deprecated key, or omitting `dashboard.lang_seeded` from the catalog.
- **Compaction widget single-source hosting (deduplicated with `261203-feat-home-tutorial-hub-and-compaction-ux`):** `261203-feat-home-tutorial-hub-and-compaction-ux` owns building the shared single-source K-input compaction widget (`70% / 80%` safety cap per Ticket 1 `(33)=a`, `type="text" inputmode="numeric"`, zero native spinners, auto-select full number on focus/click, free typing with zero mid-keystroke clamping, clamp & `soft < hard` on blur/Enter only, Escape reverts, live `200k` and `1M` context-window preview, zero developer/compat disclaimers in user-facing copy) and replacing the 4 legacy bare inputs in `/settings` while preserving per-key scope, per-harness (`selectors: ["harness"]`), reset-to-inherit, provenance, repo proposals, and sibling compaction rows per Ticket 1 `(47)`. This ticket relocates/hosts that already-mounted shared widget cleanly inside the new Workflow / Compaction section and integrates its 4 keys into cross-section search without duplicating bare-input replacement.
- **Compatibility tier: T0.** No config key renames, deletions, or schema breaks; `workflow.profile` remains readable/writable by backend (`config_registry.go` / `wsconfig`); legacy `?section=` routes and `ws/daemon.ui_action(open_settings)` section enum (`daemon_tools.go`, `daemon_dom_ui.go`) keep `"profiles"` accepted as an alias resolving to `execution` while adding `"execution"`, `"review"`, `"hosted"`, and `"extensions"`. Verified old-binary safety: `dashboard-settings-catalog.json` is an embedded UI asset bundled with the dashboard binary, and adding new optional `open_settings` enum values while preserving legacy values is additive T0.

## Constraints

- Read `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` before editing.
- Maintain catalog/manifest/i18n parity across all 11 dashboard locales (`config_registry.go`, `config-manifest.json`, `agy-config-manifest.json`, `dashboard-config-manifest.json`, `dashboard-settings*`, and locale bundles) per `config-settings-ui.md`.
- Rebase implementation on `develop >= e65d9ab18175` (and after `261203-feat-home-tutorial-hub-and-compaction-ux` lands) so the `extensions` section, `dashboard.extension_sources` (planned `surface=extensions`; current row has no surface — agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json#L84-L84), `dashboard.lang_seeded`, and the shared compaction widget module are preserved intact.
- Do NOT duplicate compaction threshold UI logic or bare-input replacement owned by `261203-feat-home-tutorial-hub-and-compaction-ux`; relocate/host the already-mounted shared widget in the reorganized Workflow / Compaction section while preserving per-key scope/harness/reset/provenance/proposals/sibling rows per Ticket 1 `(47)`.
- Follow w5090 verification policy (no local `go test`; run Go + Playwright/TS checks on w5090).

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

## Prior Decisions

- fdcee97a (2026-12-03, commit): "Owner settled (17)=a, (18)=a, (21)=a, (22)=a, and (19)=a (visual mockup first) on settings-workflow-ia-reorg." — bearing: supports
- 261203-feat-home-tutorial-hub-and-compaction-ux (2026-12-03, commit): "Unblocks 논의's next promotion branch impl/develop/ticket-settings-workflow-ia-reorg dependency-closure gate on develop." — bearing: constrains
- 261203-fix-compaction-native-fallback-threshold-120pct (2026-12-03, commit): "T0 additive compaction.native_fallback_percent >= 100 default 120" — bearing: constrains
- 261123-feat-ws-dashboard-workflow-settings-modal (2026-11-23, commit): "Consume Escape during capture for active comboboxes and search clearing, and leave open inner dialogs to native cancel" — bearing: constrains
- 50809b30 (2026-11-29, commit): "3 left-rail sub-pages under a Companion group heading" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json, agents-plugin-tool/frontend/, locale bundles |
| scope.surface | cross-module | MCP catalog, manifests, dashboard navigation and persisted settings controls |
| scope.new_public_symbol | no | no new config key owned here; dashboard.lang_seeded belongs to prerequisite |
| scope.new_type_contract | no | optional UI-only `subgroup` field and existing `surface`/`section` fields in `dashboard-settings-catalog.json` (ignored by Go test structs); no new config value type |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/config_settings_browser_test.go, agents-plugin-tool/internal/wsdashboard/frontend-settings-nav.test.js, agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go |
| complexity.reuse_points | unconfirmed | existing WsSettingsNav and sectionEntries read; shared compaction widget awaits prerequisite |
| complexity.side_effect_risk | moderate | moving controls must retain scope, harness, proposal and save behavior |
| risk.correctness | high | complete key allocation, aliases and widget search must preserve per-key persistence |
| risk.fit | high | approved 14-section mockup needs Extensions and shared widget integration into 15-section target |
| risk.test | high | navigation, responsive layout, locale parity and pending widget require browser integration coverage |
| risk.security_or_contract | moderate | legacy routes and persisted values must remain T0 compatible |

## Phases

### Phase 1: Catalog, Surface Annotations, 5-Group / 15-Section Reallocation & `workflow.profile` Deprecation

**Goal:** Reallocate all settings keys into the approved 5-group / 15-section taxonomy (incorporating `e65d9ab18175`'s `extensions` section and `261203-feat-home-tutorial-hub-and-compaction-ux`'s `dashboard.lang_seeded`), mark `workflow.profile` as `surface: "deprecated"`, and preserve T0 section-route and `open_settings` aliases.

**Changes:**
- Update `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json` (plus `agents-plugin-tool/internal/mcp/config_registry.go` / `agents-plugin-tool/internal/wsdashboard/config_routes.go` and config manifests if any section metadata lives there) to map every catalog key to its target section and optional `subgroup` per `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/catalog-data.js` plus the `e65d9ab18175` `extensions` delta:
  - Retire standalone `profiles` section by moving `worktree.profile.*` into `execution` (`worktree` subgroup) and `agent.profile.*` into `agents` (`delegation` subgroup).
  - Assign `surface: "extensions"` to `dashboard.extension_sources` and `surface: "voice"` to the 6 `dashboard.voice_*` keys (keeping `section: "dashboard"` per the adapter-prefix invariant), extending `catalogSurfaces` in `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go` to accept `"deprecated"`, `"voice"`, and `"extensions"`.
  - Keep `compaction.native_fallback_percent` and any landed ready-ticket compaction keys (`compaction.idle_nudge_tokens`, `compaction.idle_nudge_seconds` from `261203-feat-idle-compaction-nudge`) in `compaction`, assign `hosted.lead_idle_timeout_seconds` (from `261203-feat-rail-child-sleep-and-lead-parking-timeout-15m`, if landed) to `hosted`, and preserve `dashboard.lang_seeded` per `(56)`.
- Mark `workflow.profile` with `surface: "deprecated"` so default `/settings` omits it while backend config reads/writes remain T0-compatible; update `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go` to add `workflow.profile` to `deprecatedKeys` and update the unprojected profile-row section checks (`worktree.profile.*` -> `execution`, `agent.profile.*` -> `agents`).
- Update section lists, navigation groups (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-nav.js`, `dashboard-settings.js`), and `open_settings` allowed sections (`agents-plugin-tool/internal/mcp/daemon_tools.go`, `agents-plugin-tool/internal/wsdashboard/daemon_dom_ui.go` `allowedUISettingsSection`, which currently also lacks `extensions`) to include the 15 canonical sections (`workflow`, `execution`, `compaction`, `review`, `prompts`, `agents`, `tier_routing`, `account`, `voice`, `companion`, `companion_avatars`, `companion_soul`, `hosted`, `adapters`, `extensions`) while preserving legacy `?section=` and `open_settings` aliases (`profiles` -> `execution`, `account&provider=voice` -> `voice`).
- Update all 11 dashboard locale bundles (`agents-plugin-tool/internal/wsi18n/tables/`) with localized group headings, section titles/notes, in-section `.sgroup-head` subgroup labels, and cross-section search UI copy per `config-settings-ui.md`.

**Verification:**
- Targeted `go test ./internal/mcp/... ./internal/wsdashboard/...` on w5090 verifying catalog completeness (zero orphaned/missing keys, including `dashboard.lang_seeded` and `compaction.native_fallback_percent`), `surface` validation (`deprecated`/`voice`/`extensions`), `profiles` retirement & `open_settings` alias compatibility, and 11-locale i18n parity.

### Result (c352e5006) - 2026-12-03

- Reallocated every catalog key in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json` into the 5-group / 15-section taxonomy with `subgroup` and `surface` metadata: retired standalone `profiles` (`worktree.profile.*` -> `execution`/`worktree`, `agent.profile.*` -> `agents`/`delegation`), marked `workflow.profile` as `surface: "deprecated"` (UI-only, backend T0 intact), annotated `dashboard.voice_*` (`surface: "voice"`) and `dashboard.extension_sources` (`surface: "extensions"`) while preserving `section: "dashboard"` and keeping `dashboard.lang_seeded` visible under `dashboard`/`dash-notify` per `(56)` (11 visible Dashboard adapter keys), and retained `compaction.native_fallback_percent` in `compaction`.
- Updated `dashboard-settings-nav.js` (5 groups / 15 sections), `dashboard-settings.js` (`?section=profiles` -> `execution`, adapter tab badge count excludes `spec.surface`), `daemon_tools.go`, `daemon_dom_ui.go` (`open_settings` adds `execution`, `review`, `hosted`, `extensions`; keeps `profiles` T0 alias), `dashboard_settings_ui_catalog_test.go`, `frontend-settings-nav.test.js`, `frontend-settings-section.test.js`, `frontend-settings.test.js`, `settings_bundle_client_test.go`, all 11 locale tables under `internal/wsi18n/tables/`, and `ai-docs/manuals/config-settings-ui.md`.
- Verified locally on macOS (per lead task override): `go -C agents-plugin-tool test -race -count=1 ./internal/mcp/... -run 'Settings|Catalog|OpenSettings|DaemonTool'` PASS; `go -C agents-plugin-tool test -race -count=1 ./internal/wsdashboard -run 'Settings|Onboarding|DaemonUI|ConfigSummary|Nav|I18n'` PASS; `go -C agents-plugin-tool test ./internal/wsi18n` reported zero new missing/unused settings keys (only pre-existing `gear.theme.auto`/`.sub` and `chip.bulk.ack`/`policy`/`open`).

### Phase 2: Left-Rail `.snav-group-lbl` Grouping, In-Section `.sgroup-head` Headers & Cross-Section Live Search UI

**Goal:** Implement the approved 5-group / 15-section rail layout, in-section subgroup headers, migrated profile editors, and instant cross-section search matching `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html` (`fdcee97a`) and `dashboard-style.md`.

**Changes:**
- Update `/settings` frontend modules (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`, plus `agents-plugin-tool/frontend/` + generated assets if touched per `frontend-typescript.md`) to render the 5 `.snav-group-lbl` left-rail groups / 15 sections, lightweight `.sgroup-head` in-section subgroup headers, and borderless tonal surfaces (`dashboard-style.md`).
- Update `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-extras.js` so `worktree.profile.*` mounts in `execution` (`worktree` subgroup) and `agent.profile.*` mounts in `agents` (`delegation` subgroup), removing the obsolete `section === "profiles"` branch.
- Upgrade the settings search input (`dashboard-settings.js`) from section-local filtering to instant cross-section search across all 15 sections (matching key ID, localized title, description, group/section/subgroup labels, and adapter tabs; excluding `surface: "deprecated"` rows while keeping dedicated-surface keys discoverable under their owning `voice`/`extensions` sections only when that panel is visible via `ctx.visible(section)` — e.g. omitting `voice` hits when the account/voice runtime panel is absent), rendering grouped cross-section matches with match counts and highlight marks (`.qhit`), jumping to & highlighting the target setting row/section (or adapter tab, or custom panel section such as `voice`, `extensions`, `account`, `companion_avatars`, `companion_soul`) on selection, and clearing on `Escape` during capture per `261123-feat-ws-dashboard-workflow-settings-modal`.
- Ensure narrow/responsive viewports (`960px` and narrower) keep search, rail navigation, and section switching clean.

**Verification:**
- Targeted Go/Node/Playwright settings UI tests on w5090 (including `frontend-settings-nav.test.js`, `frontend-settings.test.js`, `settings_bundle_client_test.go`, and `config_settings_browser_test.go`, plus TypeScript build/asset parity check if `frontend/` is touched).
- Side-by-side visual capture comparison (wide 1280px and narrow 960px viewports) against `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html` (commit `fdcee97a`).

### Result (2d3ffd183) - 2026-12-03

- Added `dashboard-settings-search.js` and `dashboard-settings-search.css` (registered in `pages.go`), rendering lightweight `.sgroup-head` subgroup headers, instant cross-section search across all 15 sections (excluding `surface: "deprecated"`, gating `voice`/`extensions` and custom panels by `ctx.visible(section)`, highlighting `<mark class="qhit">`, dimming/highlighting `.snav-btn`, jumping with `.krow-jump` + adapter tab / compaction role-tab / companion subpage activation, and capture-phase `Escape` clearing), and shrunk `dashboard-settings.js` to 53,566 B (-354 B vs baseline 53,920 B).
- Updated `dashboard-settings-extras.js` to mount `worktree.profile.*` in `execution`/`worktree` and `agent.profile.*` in `agents`/`delegation`, removing the retired `section === "profiles"` branch. Added all 28 subgroup/search i18n keys across all 11 locale tables and unit tests in `frontend-settings-search.test.js` (wired into `settings_bundle_client_test.go`).
- Follow-up polish (`39cd07ffd`) hid the native WebKit search cancel button beside `.search-clear` and tuned `.sbody` to 184px (176px at <=960px) with `.snav-btn` ellipsis. Post-review fix (`a3d17f0fe`) routed companion subpage keys (`dashboard.companion_soul`, `dashboard.companion_soul_dir`, `dashboard.companion_sources`, `dashboard.companion_pack`) to `companion_soul` / `companion_avatars` with Sync tab activation and `reapplyJump()` across async companion rerenders.
- Verified: Node unit tests (5 files: nav, section, search, onboarding, multiline-row) 61/61 PASS; all guardrails pass (33 touched files, zero new `:has(`, zero new `typeof` in asset JS, LF-only, `git diff --check` clean). Visual side-by-side comparison vs `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html`: match at wide and 960px viewports.

### Phase 3: Relocate & Integrate Shared Single-Source Compaction Widget in Workflow / Compaction Section

**Goal:** Host the shared single-source compaction widget introduced and wired into `/settings` by `261203-feat-home-tutorial-hub-and-compaction-ux` cleanly inside the reorganized Workflow / Compaction section and verify end-to-end IA + search + compaction integration.

**Changes:**
- Relocate/host the already-mounted shared compaction threshold widget from `261203-feat-home-tutorial-hub-and-compaction-ux` inside the reorganized Workflow / Compaction section alongside `compaction.lead_mode`, `compaction.worker_mode`, `compaction.summary_mode`, `compaction.native_fallback_percent`, and any sibling compaction rows — preserving per-key scope, per-harness selector (`selectors: ["harness"]`), reset-to-inherit, provenance drawers, repo-proposal drafts, and untouched legacy custom-% key preservation per Ticket 1 `(45)` and `(47)` without duplicating bare-input replacement.
- Ensure cross-section search matches the 4 compaction threshold keys and navigates/highlights cleanly into the hosted compaction widget inside the Workflow / Compaction section.
- Verify (and update if Ticket 1 pointed Ch. 7 at `?section=workflow` before `review` existed) that the landed Home Tutorial Hub deep links (Ch. 5 compaction -> `?section=compaction`, Ch. 6 worktree -> `?section=execution` / `?section=profiles` alias, Ch. 7 review -> `?section=review`) open the reorganized sections holding those keys.
- Add end-to-end/Playwright verification covering 5-group / 15-section navigation, cross-section search (including custom-panel jumps and hidden-panel gating when `voice` is unavailable), `workflow.profile` hidden, `extensions` section and `dashboard.lang_seeded` intact, legacy `?section=` alias resolution, Home Tutorial Hub Ch. 5–7 deep-link alignment, and hosted shared compaction widget editing/saving/search jump in `/settings`.

**Verification:**
- Targeted `go test -race ./internal/mcp/... ./internal/wsdashboard/...` + Playwright settings verification on w5090.
- Final side-by-side visual capture comparison (wide 1280px and narrow 960px viewports) against `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html` (commit `fdcee97a`), confirming the reorganized rail, search bar, and hosted compaction section match the approved reference.

### Result (a3d17f0fe) - 2026-12-03

- Confirmed the shared single-source `WsCompactionWidget` mounts cleanly inside the reorganized Workflow / Compaction section alongside `compaction.lead_mode`, `compaction.worker_mode`, `compaction.summary_mode`, and `compaction.native_fallback_percent`, preserving per-key scope, per-harness selectors, provenance drawers, reset-to-inherit, repo-proposal drafts, and untouched legacy custom-% values (`77%|250k`).
- Updated Home Tutorial Hub deep links in `dashboard-onboarding.js` (Ch. 6 `worktree` -> `/settings?section=execution`, Ch. 7 `review-gates` -> `/settings?section=review`; Ch. 5 `compaction` already `/settings?section=compaction`) and aligned `testdata/onboarding.browser.cjs` (-1 B) and `testdata/settings.browser.cjs` (including repo-scope compaction proposal check and deterministic `#gmenu` visibility wait in `0d151b030`).
- Added `settings_ia_reorg_browser_test.go` and `testdata/settings-ia-reorg.browser.cjs` (`7b4ddc947`, `d3415d806`, `39cd07ffd`, `af80792f9`, `a3d17f0fe`) verifying 5-group / 15-section rail with account/voice enabled and absent, subgroup headers, profile editors, `workflow.profile` hidden, `extensions` + `dashboard.lang_seeded` (11 Dashboard keys), cross-section search + jump highlights (adapters, voice gating, all 4 companion subpage keys against the real companion renderer, all 4 compaction widget roles), `?section=profiles` alias, hosted compaction persistence/reset/provenance/Claude harness/legacy 77% preservation, Ch. 5–7 tutorial deep links, and 960x800 responsive layout.
- Verified locally on macOS (`-count=1`): `go -C agents-plugin-tool test -race -count=1 ./internal/mcp/... -run 'Settings|Catalog|OpenSettings|DaemonTool'` PASS (6.721s); `go -C agents-plugin-tool test -race -count=1 ./internal/wsdashboard -run 'Settings|Onboarding|DaemonUI|ConfigSummary|Nav|I18n'` PASS (22.071s); Chromium Playwright suite (`TestExtensionSettingsBrowser`, `TestAccountSettingsBrowser`, `TestSettingsInteractionBrowser`, `TestOnboardingWizardBrowser`, `TestSettingsIAReorgBrowser/false`, `TestSettingsIAReorgBrowser/true`) all PASS (56.195s); visual captures at 1440px and 960px match `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html`.


## Resolution (2026-12-03)

Completed Phases 1-3 on impl/develop/salad-press-crown (c352e5006..a3d17f0fe): reorganized /settings catalog and left-rail navigation into 5 groups / 15 sections with T0 aliases and UI-only deprecation of workflow.profile, implemented in-section subgroup headers and instant cross-section live search (including companion subpage routing and async-rerender jump highlight preservation from code-review-lite), verified the hosted single-source compaction widget and Home Tutorial Hub Ch. 5-7 deep links in Chromium across all affected suites, and confirmed visual match against the approved mockup.
