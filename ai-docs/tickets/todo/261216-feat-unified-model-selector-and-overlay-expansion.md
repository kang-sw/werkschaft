---
title: 모델 셀렉터 UI 통일 및 긴 모델명 우측 확장 오버레이
related:
  261216-feat-pirpc-openrouter-model-catalog-refresh: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261216-feat-pirpc-openrouter-actual-cost-ledger: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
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
  4. Hire session modal and hidden legacy session-menu rows: native `<select>` (`dashboard-session-hire.js`, `dashboard-lead-menu.js`).
  5. Onboarding tier configuration: native `<select>` (`dashboard-onboarding-tiers.js`).
  6. Command modal harness/model override: native `<select>` (`agents-plugin-tool/frontend/src/lib/command-modal-render.ts`).
- Voice OpenRouter transcription model selection (`dashboard-settings-voice-model.js:264-326`) is an intentional inline radio list rather than a floating dropdown.

## Decisions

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

## Phases

### Phase 1: Shared TypeScript model picker with content-aware right-expanding overlay and surface migration

Implement the shared strict-TypeScript model picker component under `agents-plugin-tool/frontend/src/` with structured model identity (`harness`, `provider`, `id`, display label, thinking/availability/default metadata), two-line row layout (primary label + badges + checkmark on line 1; canonical model ID / provider metadata on line 2), fuzzy ranking over both ID and display label, full-text accessible titles, and content-aware right-expanding floating placement (`320px` default / `380px` bundle-editor min width, clamped to `100vw - 24px` with right-edge left shift and viewport-cap wrapping); migrate composer/tracker/session menu, settings tier matrix & bundle modal, new-session modal, and the three agreed native `<select>` surfaces (hire modal + legacy session-menu rows, onboarding tier config, command modal) through thin mode-preserving adapters while retiring superseded legacy selector code.

Verification boundary:

- Frontend TypeScript build (`node frontend/build.mjs`), `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `go test ./internal/frontendcontract` (via remote `w5090`), and unit tests covering fuzzy matching (ID and display label), custom-ID input preservation, two-line row rendering, and right-expanding overlay placement / viewport clamping.
- Targeted browser/Playwright verification covering long OpenRouter model IDs, display-name-only search, selected-row checkmark spacing, right-edge viewport shift, nested Escape and outside-click dismissal, and native `<dialog>` top-layer placement (including during dialog entrance animation).
