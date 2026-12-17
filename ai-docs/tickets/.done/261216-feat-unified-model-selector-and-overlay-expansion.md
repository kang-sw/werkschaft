---
title: 모델 셀렉터 UI 통일 및 긴 모델명 우측 확장 오버레이
related:
  261216-feat-pirpc-openrouter-model-catalog-refresh: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261216-feat-pirpc-openrouter-actual-cost-ledger: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 6527fb2de8076fcc
sage-review-design-reviewed: 6527fb2de8076fcc
completed: 2026-12-17
---

# Unified Model Selector Component and Right-Expanding Overlay

## Background

During dogfooding of `pi-rpc` with OpenRouter models (2026-12-16), long model identifiers such as `openrouter/openai/gpt-6.2-...` paired with display labels like `OpenAI: GPT-6.2 ...` become unreadable inside the composer "Model & Effort" fuzzy search popup. Both columns shrink independently and ellipsize at uneven widths, producing jagged truncation where sibling models cannot be distinguished.

Verified codebase evidence:

- Outer composer card `.harness-popover` uses a fixed `356px` width (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-harness-popover.js:94`).
- Inner model popup `.lmenu-model-pop` is sized by `lmenuFloat(pop, trig, 0)` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-hero.js:277`), locking popup width to the narrow trigger width without measuring row content.
- Inside `.lmenu-model-opt`, both `.lmenu-model-oname` and `.lmenu-model-osub` apply `flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-harness-selector.css:85-93`).
- Across the dashboard, model selection is currently fragmented across six distinct implementations:
  1. Composer, tracker support, and session menu: `lmenuHero` / `lmenuPicker` (`dashboard-lead-hero.js`, `dashboard-harness-popover.js`, `dashboard-tracker-support.js`, `dashboard-lead-menu.js`).
  2. Settings tier matrix and bundle editor: `WsSettingsCombobox` (`dashboard-settings-combobox.js`, `dashboard-settings-tier-matrix.js`, `dashboard-settings-tiers-bundle-modal.js`), which supports editable custom IDs and `dialog || body` portaling (with bundle `popupMinWidth: 380` and `max-width: min(560px, calc(100vw - 24px))` wrapping), but drops model display labels.
  3. New-session / spawn modal: `nsCombo` (`dashboard-new-session.js`, `dashboard-tier-picker.js`), rendered inline (`left:0; right:0`) without a portal and using substring filtering.
  4. Hire session modal and hidden legacy session-menu rows: native `<select>` built by `leadRows` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-permissions.js:497`), used by `dashboard-session-hire.js:328` and the hidden legacy rows in `dashboard-lead-menu.js:80,87-88`.
  5. Onboarding tier configuration: native `<select>` (`dashboard-onboarding-tiers.js`).
  6. Command modal harness/model override: native `<select>` (`agents-plugin-tool/frontend/src/lib/command-modal-render.ts`).
- Voice OpenRouter transcription model selection (`dashboard-settings-voice-model.js:264-326`) is an intentional inline radio list rather than a floating dropdown.

## Decisions

- **(5487) [technical]:** Replace the model-specific `lmenuPicker` implementation in `dashboard-lead-hero.js` and its unused model-only CSS with the shared TypeScript picker; replace model selection call sites/branches of `WsSettingsCombobox.attach`, `nsCombo`, and `leadRows` with thin adapters. Retain `lmenuHero` as the harness/model/effort card wrapper, `WsSettingsCombobox` catalog/cache/reload helpers and generic non-model controls, `nsCombo` named-tier control, and `leadRows` non-model harness/effort/mode fields. Rejected: deleting whole shared helpers/files, which would remove non-model functionality outside confirmed (4564)/(5475) scope.

- **(4564)=a (Owner confirmed 2026-12-16):** Build a shared strict-TypeScript model picker component under `agents-plugin-tool/frontend/src/` and unify floating/dropdown model selection across composer/tracker/session menu, settings tier matrix & bundle modal, new-session modal, and compatible native `<select>` model override surfaces via thin mode-preserving adapters (immediate selection of advertised models vs editable custom model ID entry). Widen the popup overlay itself smoothly to the right from the trigger's left edge based on content width (`min(max(trigger width, content width, min width), viewport width - margins)`), shifting left only near the viewport's right edge and wrapping long IDs at the viewport cap while preserving both model ID and display label.
  - *Rejected:* Composer-only width patch deferring cross-surface unification (leaves six inconsistent selector implementations, preserves display-name loss in Settings, and keeps divergent portal/clipping bugs).
  - *Rejected:* Per-row `overflow: visible` protruding beyond the popup box (conflicts with vertical scroll containment and detaches overflowing text from hover and selection backgrounds).
  - *Rejected:* Reusing legacy `WsSettingsCombobox` everywhere as-is (discards display names and differs in fuzzy ranking and editing semantics).
- **(5475)=a (Owner confirmed 2026-12-17):** Proceed directly to `ready/` promotion without a separate pre-implementation `/lead-mockup` round, using these settled UI/migration defaults:
  - **Inner row layout:** Two-line card layout — line 1 displays the primary model label (or canonical ID when display label equals ID) plus thinking/availability/default badges and right-aligned selected checkmark; line 2 displays the canonical model ID / provider secondary metadata so long OpenRouter IDs never collide with display names in uneven horizontal columns.
  - **Width bounds & viewport clamp:** Default `min-width = max(trigger width, 320px)` (retaining `380px` minimum in the Settings bundle editor modal where editable custom IDs appear) and `max-width = min(max(trigger width, measured content width, min-width), calc(100vw - 24px))`, anchored to the trigger's left edge and shifting left only when needed to remain within `12px` viewport margins, wrapping long IDs only once the viewport cap is reached.
  - **Native `<select>` and generic-field migration boundary:** Migrate the three explicit native `<select>` model surfaces — hire modal (`dashboard-session-hire.js`) + legacy session-menu rows (`dashboard-lead-menu.js`), onboarding tier configuration (`dashboard-onboarding-tiers.js`), and command modal harness/model override (`frontend/src/lib/command-modal-render.ts`) — via thin adapters; keep non-model free-text/generic fields in `dashboard-settings-extras.js` out of scope unless explicitly bound as harness-scoped model choice fields.
  - *Rejected:* Producing an interactive `/lead-mockup` comparing two-line vs aligned two-column grid before `ready/` promotion (`(5475)=b`).
- **Explicit non-target:** Keep voice transcription settings (`dashboard-settings-voice-model.js`) as an inline radio list outside the floating dropdown migration.
- **Compatibility tier:** T0 transparent — pure frontend UI refactor with no wire protocol or persisted store format change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Required manuals before editing (per `AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/config-settings-ui.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- Author new picker logic in strict TypeScript under `agents-plugin-tool/frontend/src/`, using the document scheduler for DOM geometry read/write phases and bounded ownership/disposal for listeners and overlays (`frontend-authoring.md`).
- Follow `dashboard-style.md` borderless tonal surfaces, canonical shadow/card tokens, focus rings, and documented stacking tokens (do not copy legacy `z-index: 4000`).
- Portal overlays to `document.body` for standard popovers and inside the active native `<dialog>` top layer for modal dialogs (such as Bundle editor `bm-dialog`), updating ancestor outside-click and focus dismissal guards (e.g., `.harness-popover` `p.el.contains(...)`) so portaled interactions do not prematurely dismiss the parent popover.
- All new or modified frontend/Playwright tests must satisfy `rule.unified-test-wait-criteria` (condition-based waits only; no fixed sleeps or per-test timeout literals).

## Prior Decisions

- 261216-feat-tier-routing-ui-rework (2026-12-16, Decisions): "Keep the model selector column clean and uncluttered so `261216-feat-unified-model-selector-and-overlay-expansion` can replace the dropdown with an expansion overlay without conflict." — bearing: supports
- 261216-feat-pirpc-openrouter-model-catalog-refresh (2026-12-17, commit): "docs(tickets): apply Owner decisions (5474)=a and (5475)=a before ready promotion" — bearing: supports
- 261205-feat-unified-composer-harness-model-popover (2026-12-06, commit): "Phase 2 of 261205-feat-unified-composer-harness-model-popover: Tracker supplies its existing select endpoint through the same card/portal" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | new shared picker under agents-plugin-tool/frontend/src/ and command-modal-render.ts/command-modal-adapters.ts migration; dashboard-lead-hero.js, dashboard-harness-popover.js, dashboard-tracker-support.js, dashboard-lead-menu.js, dashboard-settings-combobox.js, dashboard-settings-tier-matrix.js, dashboard-settings-tiers-bundle-modal.js, dashboard-new-session.js, dashboard-tier-picker.js, dashboard-lead-permissions.js, dashboard-session-hire.js, dashboard-onboarding-tiers.js and affected model-only CSS |
| scope.surface | cross-module | shared TypeScript model picker consumed by composer, tracker support, session menu, settings tier matrix and bundle modal, new-session modal, hire modal, onboarding tiers, and command modal surfaces |
| scope.new_public_symbol | yes | new shared TypeScript model picker component export under agents-plugin-tool/frontend/src/ (exact symbol name not fixed in Phase 1) |
| scope.new_type_contract | yes | structured model identity carrying harness, provider, id, display label, and thinking/availability/default metadata |
| scope.test_surface | new-files | new unit tests for fuzzy matching, custom-ID input preservation, two-line row rendering, and overlay placement/viewport clamping plus targeted Playwright tests; exact test paths not named |
| complexity.reuse_points | confirmed | WsSettingsCombobox.loadChoices/modelOptions/reloadModels in dashboard-settings-combobox.js; lmenuHero/lmenuPicker in dashboard-lead-hero.js; body portal and generation-guarded composer supChoices loader in dashboard-harness-popover.js; leadChoices in dashboard-lead-permissions.js; dialog portal in dashboard-settings-combobox.js; sparse ID adapter in command-modal-adapters.ts |
| complexity.side_effect_risk | moderate | portal placement, outside-click and Escape dismissal, focus return, and native dialog top-layer behavior across all Phase 1 migration targets |
| risk.correctness | moderate | fuzzy ranking, mode-preserving adapters, custom ID entry, two-line rows, and viewport clamping/right-edge shift across all Phase 1 migration targets |
| risk.fit | moderate | replaces six divergent selector implementations while legacy retirement boundary touches many dashboard assets and dialogs |
| risk.test | moderate | requires new unit tests and targeted browser/Playwright tests across migrated surfaces and viewport cases |
| risk.security_or_contract | low | T0 transparent pure frontend UI refactor with no wire protocol or persisted store format change |

## Phases

### Phase 1: Shared TypeScript model picker with content-aware right-expanding overlay and surface migration

Implement the shared strict-TypeScript model picker component under `agents-plugin-tool/frontend/src/` with structured model identity (`harness`, `provider`, `id`, display label, thinking/availability/default metadata), two-line row layout (primary label + badges + checkmark on line 1; canonical model ID / provider metadata on line 2), fuzzy ranking over both ID and display label, full-text accessible titles, and content-aware right-expanding floating placement (`320px` default / `380px` bundle-editor min width, clamped to `100vw - 24px` with right-edge left shift and viewport-cap wrapping); migrate composer/tracker/session menu, settings tier matrix & bundle modal, new-session modal, and the three agreed native `<select>` surfaces (hire modal + legacy session-menu rows, onboarding tier config, command modal) through thin mode-preserving adapters while retiring the model-only `lmenuPicker` implementation and unused model-only styles, and replacing model branches/call sites in `WsSettingsCombobox.attach`, `nsCombo`, and `leadRows` as specified in (5487); retain their non-model callers and the shared catalog/cache/reload API.

- Adapter compatibility: command-modal string-only IDs use the ID as fallback label and retain unknown metadata as unknown; preserve held model values and submission when catalogs are empty or no longer advertise the value (`command-modal-adapters.ts`, `leadRows` in `dashboard-lead-permissions.js`). Integrate nested portal dismissal with `lmenuLayerSet`, `lmenuLayerDrop`, and the hero `back()` contract as well as containment guards.
- Preserve adapter-owned catalogs, including composer `supChoices`/`leadChoices`; a companion refresh must use the composer's generation-guarded loader after POST rather than only updating Settings `choicesData`. Either companion ticket may land first.

Verification boundary:

- Regression-test sparse string-only model data, held-value submission with an empty catalog, and newly refreshed composer row selection/submission with correct provider/model and effort, including when the catalog-refresh companion has already landed.

- Verify keyboard Arrow/Enter selection, Home/End navigation and typed search/typeahead, ARIA combobox/listbox roles and active/selected state, and focus return to the trigger on dismissal or selection across migrated modes, including native-dialog adapters.
- Regression-check retained non-model harness/provider/effort/tier/mode controls and the shared choices load/invalidate/reload APIs, including account-change invalidation. Cover every named Phase 1 migration target, rather than treating the six implementation families as six individual UI surfaces.

- Frontend TypeScript build (`node frontend/build.mjs`), `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `go test ./internal/frontendcontract` (via the configured build/test profile), and unit tests covering fuzzy matching (ID and display label), custom-ID input preservation, two-line row rendering, and right-expanding overlay placement / viewport clamping.
- Targeted browser/Playwright verification covering long OpenRouter model IDs, display-name-only search, selected-row checkmark spacing, right-edge viewport shift, nested Escape and outside-click dismissal, and native `<dialog>` top-layer placement (including during dialog entrance animation).

### Result (59ef2d1066) - 2026-12-17

The shared TypeScript picker now serves the composer, tracker, session menu, tier matrix, bundle editor, concrete inspector, New Session, hire, onboarding and command override. Two-line rows show the display label and model identity, search matches both fields, and the overlay grows right from the trigger before shifting or wrapping at the viewport margins. The default minimum is 320 px and the bundle minimum is 380 px. The adapters retain their own catalogs, provider-qualified values, custom IDs, effort and permission controls. The refresh regression uses a mocked Settings POST followed by the composer's generation-guarded loader. The refresh UI remains with the companion ticket.

- `pre_review: full` cleared the implementation range `b5577b7c98fd..59ef2d10663d`. Lead R1 (`a5ee5124-01-findings.md`) covered all 81 files through `dcbc6544a85b`. Lead R2 (`1e27a417-01-findings.md`) covered all 18 repair files with four independent reviewers and confirmed R1-01 resolved. No Critical or Important findings remain.
- Repair `59ef2d10663de4bbb91381c82b0016f41c99cad9` handles local builds without the generated picker. New Session and Settings retain native text entry, hire and legacy rows, onboarding and command use native selects, and the harness card shows the held model read-only. Escape and outside clicks still dismiss unrelated menus.
- The lead deferred two Minor fixture cleanups. R1-02 concerns reuse of the asset reader in `testdata/model-picker-fixture.cjs:6–25`. R1-03 concerns the duplicated selector matcher in `new-session-fixture.cjs:11–49`.
- At the repair commit, the 90-bundle build, package asset parity, frontend contracts, JS and Go wait guards, Windows static guards and targeted dashboard asset checks passed. Frontend verification passed 6,844 tests with six skips. All 221 focused VM tests passed, including both missing-script regressions. There were zero compiler or test warnings and one existing esbuild size notice for `remote-chat.mjs`.
- Eight Chromium checks passed after repair across the composer, tracker, hire, New Session, permissions, command override, Settings and tier routing. Earlier checks also covered the mounted companion, refreshed model submission, onboarding tier save and reset, and placement during dialog entrance. Light and dark screenshots stayed outside Git.
- Separate baseline failures remain. Three unrelated label and catalog assertions in `frontend-settings.test.js` also failed on the starting commit. The full onboarding wizard reached Chapter 2 and waited for the whiteboard toggle removed in `7afe30160a`. Its fixture also logged HTTP 503 responses for locks and alerts. The isolated picker chapter passed with those two services stubbed. No live swap or backend race sweep was run.
