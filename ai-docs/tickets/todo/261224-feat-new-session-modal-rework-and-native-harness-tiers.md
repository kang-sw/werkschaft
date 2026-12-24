---
title: 새 세션 모달 반응형 UI 리워크 및 네이티브 하네스 티어 선택 추가
related:
  261224-feat-session-curl-access-toggle-and-ws-curl: shares New Session high-impact toggle grid and meter; coordinate visible toggle count when Hiring is hidden on surface=new
  261224-feat-bundle-caller-and-lead-tier-routing: sibling tier-routing catalog ticket; keep SupportTier contract aligned
  261224-feat-per-session-workflow-mode-selector: landed workflow mode selector preserved in the reworked New Session modal
---

# New Session Modal Responsive UI Rework and Native Harness Tier Selection

## Background

The dashboard New Session modal (`.ns-modal`) currently stacks workspace location, harness, tier/model/effort, workflow mode, permissions, plugins, session controls, and session name inside a cramped single column that overflows vertically, leaves left-column controls low-contrast against the modal surface, and renders a permanently disabled `Hiring` row on the New Session surface while another high-impact toggle (`curl_access` from `261224-feat-session-curl-access-toggle-and-ws-curl`) is queued.

In addition, the `.ns-tier` picker only lists configured custom bundles because backend `/support/choices` (`namedTiers()` in `internal/wsagent/support_answers.go`) iterates only `graph.BundleTokens()` (`internal/wsconfig/tier_routing_resolve.go`) and omits native harness tiers (`claude.small/medium/large/xlarge`, `agy.*`, `codex.*`, etc.), even though `TierGraph.Resolve` and `TierBindingResolver.Routed` already resolve native `harness.size` tokens.

## Decisions

- **(7273), (7278) — Unified responsive modal layout and approved v2 visual reference (`ai-docs/assets/mockups/261224/new-session-modal-rework/index.html`, WB panel `p1092`):**
  - Default desktop layout is a balanced 2-column Wide modal (~928px) that automatically collapses to a 1-column Narrow accordion layout (~600px, collapsible sections) at narrow viewports (`<= 820px`).
  - Left-column visual visibility matches the right column using symmetric recessed tonal wells, elevated borderless tonal cards, raised input/control surfaces, brighter labels, crisp dropdown chevrons, and higher-contrast active harness highlight (following `ai-docs/manuals/dashboard-style.md`).
  - Restore the Effort selector as an interactive 5-step discrete horizontal Jog slider (`o---o---o`) with filled primary rail, discrete stop dots, draggable/clickable circular thumb, clickable stop labels, and keyboard Arrow/Home/End/Backspace support.
  - Move the optional Session Name input (`0/64` counter, quote validation) from the left column into the bottom footer bar directly left of the primary Start CTA, replacing the duplicate model/effort text summary, balancing left/right column heights, preserving compact warning badges beside the import action, and wrapping cleanly onto two rows in narrow mode.
  - Preserve existing New Session controls and invariants: workspace/location selector, harness selector with the subtle 1-line AgY caption shown only when AgY is selected, grouped searchable `.ns-tier` dropdown, model/effort controls, workflow mode selector, permission level pills plus advanced native permission disclosure, plugins switch, Session Controls console, and Import Claude session button.
  - *Rejected:* Static A-only or B-only layouts without responsive collapse; segmented pill buttons for Effort; duplicate model/effort summary text in the footer; keeping Session Name in the left column with asymmetric height/scroll.
- **(7274) — Backend `/support/choices` catalog extension for native harness tiers:**
  - Extend backend `/support/choices` (`ChoicesAnswer.Tiers` / `namedTiers()` in `internal/wsagent/support_answers.go`) to emit resolved `SupportTier` entries for supported lead harnesses across the four canonical sizes in `wsconfig.TierSizes` (`small`, `medium`, `large`, `xlarge`), resolved via `TierGraph.Resolve` and `TierBindingResolver.Routed`, while honoring existing disabled-harness filtering.
  - Display custom bundles and native harness tiers in separate labeled groups inside the searchable `.ns-tier` dropdown (custom bundles first, native harness tiers second), applying the returned harness/provider/model/effort and launch provenance on selection.
  - *Rejected:* Frontend-only synthetic native tier list (lacks reliable tier-size-to-model/provider mapping in the current `Harnesses` payload).
- **(7275) — Hide disabled `Hiring` row on New Session surface and keep toggle grid `curl_access`-ready:**
  - Hide the permanently disabled `Hiring` row when `surface=new` (keep `Hiring` rendered and interactive in active-session controls).
  - Size the New Session high-impact toggle grid and segment meter dynamically from the visible toggles so `curl_access` (`261224-feat-session-curl-access-toggle-and-ws-curl`) integrates cleanly without overflow or mismatched meter segments (5 visible toggles with `curl_access`, 4 if landed before `curl_access`).
  - *Rejected:* Retaining the disabled `Hiring` row on the New Session surface.

## Constraints

- **Release compatibility (`T0` — transparent):** Adding native harness tier entries and optional group metadata (e.g. bundle vs native discriminator) to `/support/choices` `SupportTier` is strictly additive and backward-compatible; older clients ignore unknown JSON fields and already render all returned `SupportTier` items. No route removal or breaking wire change.
- **Approved visual reference:** Tracked at `ai-docs/assets/mockups/261224/new-session-modal-rework/index.html`. Do not diverge from its layout proportions, contrast hierarchy, Jog slider interaction, or footer composition without Owner approval.
- **Manuals & build boundaries:**
  - Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surface system; no decorative 1px card borders).
  - Follow `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md` (no hardcoded sleeps/timeout literals in JS/TS/Playwright tests; unified Go wait criteria).
  - Follow `ai-docs/manuals/live-ui-workflow.md` (Trap 4): rebuild `session-controls-classic.mjs` via `node frontend/build.mjs --install` for `frontend/src/lib/session-controls-panel.ts` changes, and rebuild the Go daemon because `internal/wsi18n/tables/*.json` is embedded via `go:embed` and `/support/choices` is Go backend code.
- **Localization:** Add any new UI strings (tier group headers, narrow accordion section titles, footer name accessibility labels) across all locale tables in `internal/wsi18n/tables/*.json`, using double-quoted full-key literals in JS/TS so `TestEveryEnglishKeyIsUsed` passes.

## Phases

### Phase 1: Extend `/support/choices` with native harness tiers and implement responsive New Session modal rework

- **Goal:** Emit resolved native harness tiers from `/support/choices` alongside custom bundles and rework the New Session modal to match the approved responsive v2 visual reference (`ai-docs/assets/mockups/261224/new-session-modal-rework/index.html`).
- **Required changes:**
  1. **Backend `/support/choices` native harness tiers (`internal/wsagent/support_answers.go`, `internal/wsagent/support.go`, `internal/wsconfig/tier_routing*.go`):**
     - Emit resolved `SupportTier` records for enabled lead harnesses across `wsconfig.TierSizes` (`small`, `medium`, `large`, `xlarge`) using `TierGraph.Resolve` and `TierBindingResolver.Routed`, tagged with group metadata distinguishing custom bundles from native harness tiers (with additive optional fields so older clients remain unaffected).
     - Exclude disabled or unsupported harnesses consistently with existing `Harnesses` availability and pin filtering.
  2. **Grouped searchable `.ns-tier` picker and discrete Effort Jog slider (`internal/wsdashboard/assets/dashboard-tier-picker.js`, `internal/wsdashboard/assets/dashboard-new-session.js`):**
     - Render custom bundles and native harness tiers in two labeled groups inside the searchable dropdown popover (preserving search across token/name/model/harness and concrete harness/provider/model/effort application on selection).
     - Replace the Effort selector control with the 5-step discrete horizontal Jog slider supporting click, pointer drag with live preview, clickable stop labels, and keyboard Arrow/Home/End/Backspace navigation with focus retention.
  3. **Responsive 2-column Wide / 1-column Narrow modal layout, left-column visibility, and footer inline Session Name (`internal/wsdashboard/assets/dashboard-new-session.js`, `internal/wsdashboard/assets/dashboard-new-session.css`, `internal/wsdashboard/assets/dashboard-lead-permissions.js`, `internal/wsdashboard/assets/dashboard-session-controls.css`):**
     - Implement the responsive desktop 2-column (~928px) -> narrow 1-column accordion (`<= 820px`, ~600px) layout with symmetric recessed tonal wells, elevated borderless tonal cards, raised input/control surfaces, brighter labels, and high-contrast active harness selection per `ai-docs/manuals/dashboard-style.md` and the approved mockup.
     - Keep the subtle 1-line AgY caption shown only when AgY is active.
     - Relocate the optional Session Name input (`0/64`, quote validation) into the bottom footer directly left of the primary Start CTA, removing the duplicate model/effort footer text while keeping compact warning badges beside the import button and clean 2-row wrapping on narrow viewports.
  4. **Hide `Hiring` on `surface=new` and keep toggle meter dynamic (`frontend/src/lib/session-controls-panel.ts`, rebuilt `session-controls-classic.mjs`, `internal/wsi18n/tables/*.json`):**
     - Omit the disabled `Hiring` row when `surface=new` while preserving `Hiring` on active-session controls.
     - Derive toggle grid layout and segment meter count from visible toggles so `curl_access` integrates seamlessly regardless of landing order.
     - Add any new i18n keys across all locale tables under `internal/wsi18n/tables/*.json`.
- **Verification:**
  - Go unit tests covering `/support/choices` native harness tier emission, bundle-vs-native group metadata, disabled-harness exclusion, and concrete model/provider/effort resolution (`go test ./internal/wsagent/... ./internal/wsconfig/... ./internal/wsi18n/... ./internal/wsdashboard/...`).
  - Fast frontend gates: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py --check` (or regenerate + verify clean), `go test ./internal/frontendcontract/...`.
  - Targeted browser/Playwright checks covering grouped `.ns-tier` search and selection, Effort Jog slider click/drag/keyboard interaction, AgY-only caption toggling, hidden `Hiring` on `surface=new` vs visible on active session controls, footer Session Name validation and Start submission, and responsive auto-collapse at `<= 820px`.
  - **Side-by-side visual capture comparison** against the tracked approved mockup `ai-docs/assets/mockups/261224/new-session-modal-rework/index.html` at desktop wide (`1280x800` / `1920x1080`) and narrow (`760x800`) viewports verifying balanced column heights, zero unwanted body scroll, zero horizontal clipping, and tonal contrast parity.

