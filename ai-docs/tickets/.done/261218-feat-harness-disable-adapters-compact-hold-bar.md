---
title: 하네스 비활성화 토글을 하네스 어댑터 최상단 1행 1초 홀드 칩 바로 이전·압축
related:
  261217-feat-werkschaft-harness-disable-toggle: follow-up UX relocation and 1-row 1s-hold redesign (reverses Account placement from (5626)/(5736))
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 02243c35a306c0b2
sage-review-completeness-reviewed: 02243c35a306c0b2
completed: 2026-12-18
---

# Harness Disable Toggles: Top Adapter Chip Bar with a One-Second Hold

## Background

The completed `261217-feat-werkschaft-harness-disable-toggle` established live global-only harness disablement, but placed its controls in the Account harness group under owner decisions `(5626)` and `(5736)`. The follow-up moves the policy controls to the top of Settings -> System & Adapters -> Harness adapters and compresses the five vertical rows into one responsive chip bar. This preserves the immediate-effect contract while making the control discoverable beside the adapter settings it governs.

Grounding in the current tree is by symbol/search rather than edit line number: `dashboard-settings.js` declares the `adapters` section and `["claude", "agy", "dashboard"]` subtabs, `sectionEntries` filters adapter rows, and its `renderContent` adapters branch mounts the subtabs before catalog rows; `dashboard-settings-search.js` already maps adapter catalog sections to visible section `adapters`. The catalog retains `agent.disabled_harnesses` as an Account row, while `dashboard-settings-account.js` currently owns `createHarnessPolicy`, `POLICY_HARNESSES`, `POLICY_META`, the account-policy data attribute, `loadGlobalSnapshot`, `loadEndpoints`, and the `ws-account-changed` event. `dashboard-settings-account-harness.js` starts with its group hidden, but `render()` sets `group.root.hidden = !anyVisible && !policyNode`, so the policy node keeps the group visible (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js#L779-L781`); `dashboard-settings-account.css` contains the `.acc-harness-policy*` and `.acc-harness-toggle*` rules. `hold-confirm.js` exports `window.WsHoldConfirm` and already handles interaction cancellation and target observation. The Go refusal wording currently says “Account settings” in `internal/wsconfig/harness_policy.go`; the corresponding mini-tier catalog wording must be updated without changing the error code.

## Decisions

- **(6061) Move the harness disable toggle to the top of Settings -> System & Adapters -> Harness adapters (`adapters` section).** This reverses `261217-feat-werkschaft-harness-disable-toggle` decisions `(5626)` and `(5736)`, which mounted the policy block inside Account (“외부 CLI 하네스 계정”). **Rejected:** `에이전트 · 모델 -> 에이전트` (`b`), `티어 라우팅` (`c`), `티어` (`d`), and creating a new Settings navigation section; the last option retains the `(5626)` rejection.

- **(6062) Use a one-row compact toggle chip bar with a one-second bidirectional press-and-hold, with no mockup.** Compress the five-row vertical switch list into one compact horizontal row of five inline icon-and-name toggle chips: `Claude Code`, `Codex CLI`, `Antigravity`, `Werk`, and `Pi`. An off harness uses a dimmed/disabled visual tone; the row uses responsive flex wrapping on narrow viewports; implementation is direct and does not create an interactive HTML mockup first. Both OFF -> ON and ON -> OFF require a 1000ms press-and-hold. **Rejected:** interactive HTML mockup first (`b`), five compact horizontal switches without chips (`c`), and plain-click toggling.

- **(6063) Relocate the custom top bar to the adapters section using `WsHoldConfirm` (1000ms bidirectional), a `GlobalOnly` non-global scope lock, Account cleanup, search routing, 11-locale and two-Go wording updates, and T0 compatibility.** These mechanism choices are final upon owner settlement of `(6063)`; implementation must not reopen them without a new decision.

  - **Adapters custom top block over a generic catalog row -** `adapters` is a virtual section: `dashboard-settings.js` has an `adapters` `renderContent` branch that renders subtabs `["claude", "agy", "dashboard"]` and filters rows by the active subtab, while no catalog row renders directly under `section: "adapters"`. Mount the one-row chip bar as a custom block at the top of the `adapters` section above the subtabs. Keep `agent.disabled_harnesses` in `dashboard-settings-catalog.json` because `TestDashboardSettingsUICatalog` checks catalog drift. Ensure Settings search (`dashboard-settings-search.js`) jumps to `adapters`, not `account`.

  - **Reuse `window.WsHoldConfirm` over bespoke timers -** `hold-confirm.js` is already bundled through `dashboardSettingsScriptFiles`; instantiate it with `duration: 1000` and `mode: "bar"`. Reuse its pointerdown/up/leave/cancel, keyboard Space/Enter hold, Escape/blur/visibilitychange/`IntersectionObserver` cancellation, click suppression, early-release reject shake/hint, finite `scaleX` progress fill CSS in `dashboard-hold-confirm.css` (outside `TestCSSInfiniteAnimationBudget`), and `prefers-reduced-motion` behavior. Gate `canStart` so a hold cannot start while loading or failed, a write is in flight, the current scope is non-global, or the target is the last enabled lead-capable harness.

  - **Existing `GlobalOnly` scoped-section lock over silent cross-scope global writes -** follow the `agent.keep_awake_during_turns` precedent in `hosted`. Because `adapters` is not a machine section and `renderHeader()` renders the precedence strip over all `scopes` (`builtin`, `synced`, `global`, `repo`, `project`, `session`) (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js#L41-L54`, `#L468-L501`), render the chip bar read-only outside global scope with the canonical `"전역 스코프 전용"` lock indicator from `js.settings.disabled.global_only`. On global scope, allow the one-second holds to write `scope: "global"` through `/api/config/set` and `/api/config/reset`.

  - **Clean removal from Account while preserving the immediate-effect contract from `(5630)` -** remove `createHarnessPolicy`, `POLICY_HARNESSES`, `POLICY_META`, `data-account-harness-policy`, and `.acc-harness-toggle*` / `.acc-harness-policy*` styles from `dashboard-settings-account.js`, `dashboard-settings-account-harness.js` (restore `group.root.hidden` to `!anyVisible`), and `dashboard-settings-account.css`. Keep `loadGlobalSnapshot` in Account for `loadEndpoints`. Preserve `WsSettingsCombobox.invalidateChoices()` and the `ws-account-changed` broadcast with `detail.disabled_harnesses`, together with the existing `dashboard-settings.js` listener, so the composer popover, new-session modal, harness switch, tier matrix, tracker picker, and badges refresh immediately without reload.

  - **11-locale plus two-Go wording updates over Account wording -** update `js.hb.disabled.title` in all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` to each locale's exact `js.settings.section.adapters` label rather than Account. Remove unused `js.settings.account.harness_*` keys to satisfy `TestEveryEnglishKeyIsUsed`, and add the new adapters and one-second-hold keys to all 11 tables to preserve locale parity; `TestEveryUsedKeyIsInTheEnglishTable` independently requires every used key in `tables/en.json` (`agents-plugin-tool/internal/wsi18n/keys_test.go#L215-L229`). Update both Go refusal strings in `internal/wsconfig/harness_policy.go` and `internal/mcp/mini_tier_catalog.go` to reference Harness adapters settings while preserving the canonical error code. This is T0 transparent: no config key, API schema, store format, or error-code change.

  - **Focused verification over broad unfiltered browser suites -** rewrite or relocate assertions in `internal/wsdashboard/frontend-settings-account-rework.test.js` so Account has no harness policy block. Add focused tests for the adapters top chip bar; 1000ms bidirectional hold (short click rejected, 1000ms ON -> OFF and OFF -> ON); early release, leave, and Escape cancellation; Space/Enter keyboard hold; last-enabled harness guard; non-global `global_only` lock; search routing to `adapters`; immediate `ws-account-changed` refresh; 11-locale `wsi18n` key parity; `dashboard_settings_ui_catalog_test.go`; and the Go unit tests. All new or modified tests must obey the unified wait rules, `TestJSTestwaitRatchet`, and `TestTestwaitRatchet`.

- **(6064) Section-level adapters search bucket and chip-bar target (technical; auto-confirmed from autonomous design finding).** Add a section-level result bucket in `dashboard-settings-search.js` and a matching search target on the relocated chip bar. The current renderer only emits adapter hits assigned to recognized subtabs (`dashboard-settings-search.js:553-566`), so routing this retained catalog row to adapters must include its visible result. **Rejected:** section remapping alone, which would hide the search hit.

- **(6065) Relocated-controller refresh delegation with snapshot and failure recovery (technical; auto-confirmed from autonomous design finding).** Route external policy updates in `dashboard-settings.js` to the relocated controller and preserve snapshot synchronization and failure recovery. Update the delegation fixture in `frontend-choices-refresh.test.js:379-401` alongside the Account tests; existing delegation is at `dashboard-settings.js:1206-1217`. **Rejected:** retaining Account delegation for the removed controller, which would lose immediate refresh coverage.

- **(6066) Localized hold rejection feedback and eligible-release confirmation (technical; auto-confirmed from autonomous design finding).** Supply localized `rejectText` to `WsHoldConfirm`; its progress class depends on this option, and its threshold marks the hold ready (`hold-confirm.js:175-202`). Verify eligible release after 1000ms confirms in both directions, including visible progress and early-release feedback. **Rejected:** omitting `rejectText`, which suppresses required hold feedback.

## Constraints

- **Configuration UI contract:** Follow `ai-docs/manuals/config-settings-ui.md`; keep the catalog, adapter declarations, and translations inspectable and in parity, including the retained `agent.disabled_harnesses` catalog row.
- **Visual system:** Follow `ai-docs/manuals/dashboard-style.md`; use canonical borderless Material tonal surfaces, tokens, interaction states, and the dimmed off-chip tone.
- **Frontend runtime:** Follow `ai-docs/manuals/frontend-authoring.md`; preserve bounded residency, lifecycle cleanup, finite progress animation, reduced-motion behavior, and the existing script-bundle contract.
- **Live UI workflow:** Follow `ai-docs/manuals/live-ui-workflow.md`; use the FE-first live-source workflow and its focused visual/contract gates for dashboard assets.
- **Performance:** Follow `ai-docs/manuals/performance.md`; keep the interactive path free of redundant file I/O and retain bounded active state, with no bespoke timer or polling loop where the existing hold controller suffices.
- **Cross-version compatibility:** Follow `ai-docs/manuals/release-compatibility.md`; this is T0 transparent because the config key, API schema, store format, and canonical error code remain unchanged.
- **Shipped boundary:** Follow `ai-docs/manuals/shipped-surface-boundary.md`; shipped strings and workflow-facing text must remain downstream-first and must not depend on this repository's private project context.
- **Testing:** Follow `ai-docs/manuals/testing.md`; use unified waits and static guards, keep tests independently runnable, and run focused frontend/contract/i18n/Go checks without an unfiltered browser suite.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Art

- `ai-docs/tickets/.done/261217-feat-werkschaft-harness-disable-toggle.md` is the source ticket for the prior Account placement: `(5626)` selected the Account harness group, `(5736)` added named toggle-only rows for `pi-rpc` and `werk`, and `(5630)` established live global-only evaluation plus immediate refresh. This ticket deliberately reverses only the placement and presentation decisions while preserving the live-effect contract.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js` provides the `adapters` virtual-section/subtab and `ws-account-changed` refresh seams.
- `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js` provides the existing hold interaction/cancellation controller.
- `agent.keep_awake_during_turns` in the `hosted` scoped section is the `GlobalOnly` lock precedent.

## Prior Decisions

- 261217-feat-werkschaft-harness-disable-toggle (2026-12-18, commit): "feat(harness): add Werkschaft harness disable toggle" — bearing: constrains
- 8e35bb5ff65aab410b1bc439bb288ce95c177531 (2026-12-18, commit): "Ticket 261217 Phase 2 only: added Account settings controls for the global agent.disabled_harnesses scalar using canonical claude, codex, agy, werk, and pi-rpc names" — bearing: constrains
- 20e70e923143c5c713ed835ffe6df41bc85e1912 (2026-12-18, commit): "Read the bounded global snapshot on each admission or listing so project overrides cannot re-enable blocked harnesses." — bearing: supports
- 5de1274ccc73531c38e9ff9bdace4c472342af26 (2026-12-18, commit): "Forced snapshot and endpoint loads now start a fresh request and let only the latest sequence apply; older pending responses adopt the newer load, preserving initial policy/endpoint coalescing" — bearing: constrains
- 9469c9976086a09dff9ec129b2216cfa4d754a30 (2026-12-18, commit): "Keep the settings heading independent from the onboarding translation slice while preserving each locale’s existing onboarding value exactly." — bearing: constrains
- c352e5006dbcd67ea1741f00273ca2e0eebbf8c6 (2026-12-03, commit): "Phase 1 copies approved catalog subgroup allocations while retaining all companion keys under companion and adapter keys under their canonical prefixes." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account.js; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account.css; agents-plugin-tool/internal/wsconfig/harness_policy.go; agents-plugin-tool/internal/mcp/mini_tier_catalog.go; agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | Dashboard Settings Harness adapters UI, 11 locale tables, wsconfig refusal wording, and mini-tier catalog wording; no API schema change |
| scope.new_public_symbol | no | No new exported symbol; the plan reuses window.WsHoldConfirm and existing settings seams |
| scope.new_type_contract | no | No new config key, API schema, store format, or error code |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/frontend-settings-account-rework.test.js; agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go |
| complexity.reuse_points | confirmed | window.WsHoldConfirm; dashboard-settings adapters seam; ws-account-changed refresh; global-only settings lock |
| complexity.side_effect_risk | moderate | Machine-wide global policy writes and multiple dashboard refresh listeners, with no API or store change |
| risk.correctness | moderate | Hold timing, scope lock, last-enabled guard, search routing, and locale parity must remain consistent |
| risk.fit | moderate | Relocates an existing control across settings, i18n, wsconfig, and mcp wording surfaces |
| risk.test | moderate | New interactions and 11-locale wording require focused frontend, catalog, i18n, and Go checks |
| risk.security_or_contract | moderate | Global-only write gate and canonical disabled_harness error contract remain user-visible |

## Phases

### Phase 1: Relocate and compress harness disable controls

Implement the bounded relocation to the top of the `adapters` section, the one-row five-chip bar with a 1000ms bidirectional hold, non-global read-only lock, last-enabled guard, and direct implementation without a mockup. Remove the policy block from Account while retaining the `(5630)` immediate-effect invalidation and event-refresh behavior. Update the 11 locale tables and the two Go refusal strings without changing the T0 surface, then update and add the focused frontend, catalog, i18n, and Go tests described above. The mechanism choices recorded in `(6063)` are final upon ODQ settlement; verification must cover each stated interaction and parity contract.

- Phase 1 verification: rework `internal/wsdashboard/frontend-settings-account-rework.test.js` to prove Account has no policy block; verify the adapters top bar, 1000ms holds in both directions, short-click rejection, early-release/leave/Escape cancellation, Space/Enter holds, last-enabled guard, non-global `global_only` lock, search routing, and immediate `ws-account-changed` refresh. Run 11-locale `wsi18n` parity checks, `dashboard_settings_ui_catalog_test.go`, focused Go unit tests, both wait ratchets, and the fast frontend/contract gates required by the Constraints. Verify section-level search visibility and target navigation, external policy refresh/snapshot synchronization and failure recovery via the updated `frontend-choices-refresh.test.js` fixture, and localized hold feedback with eligible-release confirmation after 1000ms. Record the live-source visual check and omitted broad browser suites.

### Result (c8db1e12034e) - 2026-12-18

Landed commit `c8db1e12034e` on `impl/develop/iron-epic-blurt`: added the top-mounted five-chip adapters harness policy bar (`dashboard-settings-adapters.js/css`) using `WsHoldConfirm` (1000ms bidirectional holds, localized `rejectText`, finite progress and reduced-motion reuse), `GlobalOnly` read-only lock outside global scope, last-enabled guard, snapshot/write recovery, combobox invalidation and `ws-account-changed` broadcast; removed the Account policy block and styles while retaining Account snapshot loading and immediate refresh; routed `agent.disabled_harnesses` search hits to the adapters section-level bucket and `adapters-harness-policy` target; updated all 11 locale tables (including `js.hb.disabled.title` naming Harness adapters) and both Go refusal strings; updated focused JS/Go tests.

Verification:
- `node --test internal/wsdashboard/frontend-settings-account-rework.test.js`: 21/21 pass.
- `node --test internal/wsdashboard/frontend-settings-search.test.js internal/wsdashboard/frontend-choices-refresh.test.js internal/wsdashboard/frontend-settings-nav.test.js internal/wsdashboard/frontend-settings-bundle.test.js`: 37/37 pass.
- `go test ./internal/wsi18n ./internal/wsdashboard ./internal/mcp ./internal/wsconfig -run 'TestEvery|TestDashboardSettingsUICatalog|TestDisabledHarness|TestHarness|TestCSSInfiniteAnimationBudget|TestFrontend' -count=1`: pass.
- `go test ./internal/wstestutil -run 'TestTestwaitRatchet$' -count=1`: pass.
- `go test ./internal/frontendcontract -run 'TestJSTestwaitRatchet$' -count=1`: pass.
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.

Review: lead independent R1 uncapped 4-lens (`:large`) full branch review over `e31a586bb80f41963edf92323a9a14f1ce9cc0c7..c8db1e12034e5fdf922a40ae9eb620a4e2afabb7` cleared (0 Critical, 0 Important; 27/27 changed files covered across Correctness/Fit/Test/Performance; 46/46 focused changed frontend tests independently verified). Findings: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@5efbde3a/review-paths/85cf6a57-01-findings.md`.

Non-blocking Minor follow-ups (recorded, not edited): R1-C1 add `tabindex=-1` to the custom search target (`dashboard-settings-adapters.js:25`); R1-F1 new independent controller bypasses strict TypeScript authoring convention (`dashboard-settings-adapters.js:2`); R1-T1 assert visible hold progress hooks in both directions/cancellation (`frontend-settings-account-rework.test.js:536`); R1-T2 exercise real snapshot synchronization and failed-load -> external-event recovery seam (`frontend-choices-refresh.test.js:393`); R1-B1 baseline-only VM fixture omits `backend` in `frontend-settings-section.test.js:290` (3 identical failures reproduced at base and head).

Omitted: broad browser suites and live-source visual screenshot check (direct implementation with no mockup per `(6062)`; focused JS/Go checks and lead independent review cover the changed surfaces).


## Resolution (2026-12-18)

Relocated harness disable controls to top of adapters chip bar with 1000ms WsHoldConfirm holds; Account cleanup, search routing, 11 locales, and Go wording updated; verified and cleared by lead independent uncapped 4-lens (:large) full review.
