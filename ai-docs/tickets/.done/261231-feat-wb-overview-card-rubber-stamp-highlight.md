---
title: "화이트보드 한 눈에 보기 카드 고무도장(rubber-stamp) 강조 표시"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7da77170f7146ee9
sage-review-completeness-reviewed: 7da77170f7146ee9
promoted: 2026-12-31
completed: 2026-12-31
---

# Whiteboard Overview Card Rubber-Stamp Highlighting

## Background

In the regular whiteboard view (`internal/wswhiteboard/assets/page.tmpl#L44`, `page-sticky.css#L90-L100`, `page-items.css#L101-L108`, `page.css#L25-L36`), open topics with rubber-stamp enabled (`TopicView.RubberStamp`, rendered as `.wb-topic-rubber-stamp[data-stamp-committed="on"]`) stand out immediately via a 3px amber left rail, a warm tonal header wash, and a top-right amber stamp icon (`#i-stamp` + `#i-stamp-pad`).

In the Whiteboard Quick Look ("한 눈에 보기") overlay (`internal/wsdashboard/assets/overview-cards.js#L458-L605`, `dashboard-overview.css#L15-L32`), each `.d-ov-card` is generated client-side from the source board DOM (`#bcol`) and currently never reads `data-stamp-committed` or `data-stamp-pending`, nor defines any rubber-stamp visual styling. As a result, rubber-stamped topics look indistinguishable from ordinary topics in Overview — especially when also selected as the current topic (`.d-ov-here`, which applies a blue `inset 4px 0` left rail, inset selection ring, and blue wash at `dashboard-overview.css#L18,L20`).

Outer `dashboard.tmpl#L60` already includes `sprite.svg#L52-L53`, which defines `#i-stamp` and `#i-stamp-pad`, so Overview cards can display rubber-stamp status purely in frontend assets without any Go template, API, or store schema changes.

## Decisions

- **Unified Overview rubber-stamp visual treatment with `.d-ov-here` coexistence (`(10838)=a`):** Highlight rubber-stamped `.d-ov-card` items consistently with the regular whiteboard view using a left amber rail, subtle warm amber tonal wash, and a stamp icon badge in the card header (reusing `#i-stamp` and `#i-stamp-pad`). When a rubber-stamped card is also the currently active/selected topic (`.d-ov-here`), preserve `.d-ov-here`'s blue selection outline/wash (`--wb-primary` per `dashboard-style.md`) while keeping both states simultaneously distinguishable via the amber stamp badge and amber/dual rail accent.
  - *Rejected:* `(10838)=b` (header stamp badge and subtle wash only, omitting any left rail); `(10838)=c` (unconditionally overriding `.d-ov-here`'s left rail with amber and indicating selection solely via a blue outer ring).
- **Read-only indicator preserving click-to-jump navigation (`(10839)=a`):** Render the Overview card stamp icon as a read-only visual indicator rather than an interactive toggle button so clicking anywhere on `.d-ov-card` (`div[role="button"]`, `overview.js#L309-L319`) keeps its existing click-to-jump behavior without nested-button accessibility defects or accidental toggles. Pending rubber-stamp states (`staged-on`, `staged-off`, `held-on`, `held-off`, `dashboard-composer.js#L71-L93`, `page-sticky.css#L102-L120`) mirror the regular view's subtle indicator treatment.
  - *Rejected:* `(10839)=b` (interactive ON/OFF rubber-stamp toggling directly from Overview cards via composer/topic-close pending flow).
- **Skip `/lead-mockup` and proceed directly to implementation (`(10840)=a`):** Because this polishes an existing card using the established regular-view rubber-stamp tokens and SVG iconography, skip `/lead-mockup` and move straight to ticketed implementation.
  - *Rejected:* `(10840)=b` (creating a standalone `/lead-mockup` comparison before ticketing).
- **Standalone single-phase T0 packaging and immediate `ready/` promotion (`(10846)=ok`, `(10848)=a`, confirmed under active rubber-stamp audit `e12711`):** Package as standalone single-phase `feat` ticket `261231-feat-wb-overview-card-rubber-stamp-highlight` under **T0 transparent** compatibility (pure frontend assets + browser tests under `internal/wsdashboard/`, zero Go template, API, or durable store changes; Delegation Gate `>2` files -> `/lead-run`), targeting `ready/` promotion via `ticket-handler` and immediate `/lead-run` handoff to Home Main.
  - *Rejected:* Parking in `todo/` backlog (`(10848)=b`).
- **Shared root CSS tokens, card data attributes, and live-refresh signature (`(10847)=B`, confirmed by lead under verified active rubber-stamp on 2026-12-31):** Reuse existing shared whiteboard root `--rs-on*`, OFF, and held theme tokens already loaded into the outer dashboard document; do not duplicate their light/dark declarations in `dashboard-overview.css`. Evidence: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L53-L60`, `pages.go#L1325-L1326`, `agents-plugin-tool/internal/wswhiteboard/render_assets.go#L29-L43`, and `assets/page.css#L32-L43,L106-L117,L156-L167`. One shared source prevents color/theme drift between regular topics and Overview cards. This supersedes the earlier `(10847)=ok` explicit-declaration choice, whose rationale incorrectly assumed outer-document token unavailability.
  - Preserve the confirmed mirroring of `data-stamp-committed` and optional `data-stamp-pending` onto `.d-ov-card`, both attributes in `sourcePresence` (`overview-cards.js#L148-L161`) and `syncCardData`, and live-refresh updates including pending mutations. The signature guard controls full-content extraction/remeasurement (`overview-refresh.js#L318-L325`); reused cards still call `syncCardData` every refresh (`#L389-L393`).
  - *Rejected:* Option A, duplicating light/dark `--rs-on*` declarations in `dashboard-overview.css` despite the shared root tokens already being loaded; updating card DOM only inside the gated content-refresh branch without adding stamp attributes to `sourcePresence`.

- **Targeted pending refresh (`(10849)`, auto-confirmed autonomous design clarification):** Add a guarded `window.WsOverview.refresh()` request from `dashboard-composer.js` `syncStampButtons()` when the source stamp projection changes, coalesced once per synchronization pass and absent when unchanged. This uses the existing scheduled Overview refresh rather than adding an observation mechanism. Rejected: relying on board swaps alone for local staged/held mutations.
- **Pending ring test boundary (`(10850)`, auto-confirmed autonomous design clarification):** Scope the no-dashed-border assertion in `testdata/overview-preview-shape.test.cjs#L673` to the `.overview-placeholder` rule, preserving its existing placeholder contract while permitting the confirmed dashed pending/dotted held stamp indicator. Rejected: replacing the regular-view pending visual contract to satisfy a stylesheet-wide assertion.
- **Existing CSS and fixture contracts (`(10851)`, auto-confirmed autonomous design clarification):** Retain no-`:has()` and the 40960-byte stylesheet ceiling from `overview-preview-shape.test.cjs#L665` and `css-layers.test.cjs#L21,L60-L66`; add the existing SVG sprite to the translucent-overlay fixture if that fixture is used for stamp glyph verification. Rejected: weakening these guards or treating an unresolved `<use>` reference as visible glyph proof.
- **Lightweight stamp extraction (`(10852)`, auto-confirmed autonomous design clarification):** Read the source topic header stamp with `:scope > .tophead > .tbar > .wb-tbar-actions > .wb-topic-rubber-stamp` and populate stamp fields outside the `full` branch of `readCardData`, so reused cards receive them during lightweight refresh. Rejected: a descendant selector that can capture embedded topics, or extracting stamp state only during full-content refresh.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Borderless tonal styling (`dashboard-style.md`):** Preserve `.d-ov-card`'s borderless tonal elevation (`var(--wb-card)`, `var(--wb-shadow)`), `color-mix()` tonal washes, and `--wb-primary` reservation for selection/focus (`.d-ov-here`, hover, focus ring) in both light and dark themes.
- **Classic asset contract (`frontend-authoring.md`, `live-ui-workflow.md`):** Edit existing classic assets (`overview-cards.js`, `dashboard-overview.css`, and the targeted `dashboard-composer.js` stamp-refresh hook) in place without rewriting unrelated overview modules; keep changes pure asset + test so `live-source` preview works before Go rebuild.
- **No backend/template/store churn (T0 transparent):** Do not modify Go templates, JSON wire payloads, or durable whiteboard schemas; reuse existing `#i-stamp` / `#i-stamp-pad` symbols from outer `sprite.svg#L52-L53` and source DOM attributes from `page.tmpl#L44`.
- **Closed topics excluded:** Closed topics do not render `.wb-topic-rubber-stamp` (`page.tmpl#L44`) and must never display rubber-stamp highlighting in Overview.
- **Deterministic browser tests (`testing.md`, `frontend-authoring.md`):** Use condition-based waits only (no raw sleeps) and keep `TestWindowsTestStaticGuards` clean.

## Grounded Facts

- Regular topic rubber-stamp pipeline: `agents-plugin-tool/internal/wswhiteboard/view.go#L225-L227` (`TopicView.RubberStamp`), `view_build.go#L125-L131`, `assets/page.tmpl#L44` (`.wb-topic-rubber-stamp` with `data-stamp-committed="on|off"` and `#i-stamp`/`#i-stamp-pad`), `assets/page-sticky.css#L90-L128` (committed and pending `staged-on`/`staged-off`/`held-on`/`held-off` styles), `assets/page-items.css#L101-L108` (3px amber left rail and header wash), `assets/page.css#L32-L43,L106-L117,L156-L167` (committed ON, OFF, and held tokens under document-root light and dark theme selectors).
- Outer dashboard SVG sprite & Overview mount: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L60,L81-L84,L114-L116`, `agents-plugin-tool/internal/wsdashboard/assets/sprite.svg#L52-L53` (`#i-stamp`, `#i-stamp-pad`), `dashboard-board-mount.js#L208-L210,L461-L466`, `overview.js#L31-L48,L120-L130,L309-L319`.
- Overview card data extraction, live-refresh signature, and DOM sync: `agents-plugin-tool/internal/wsdashboard/assets/overview-cards.js#L148-L161` (`sourcePresence`), `#L458-L475` (`readCardData`), `#L545-L605` (`syncCardData`, `createCardEl`); `overview-refresh.js#L313-L325`; `dashboard-board-swap.js#L332-L342`; `agents-plugin-tool/internal/wswhiteboard/assets/pill.js#L224-L230,L262-L277` (`adoptHolds`); `dashboard-board.js#L66-L71` (`holdEcho`); `dashboard-composer.js#L71-L93,L154-L182` (pending source mutations, with no Overview refresh call in these hooks).
- Overview card CSS: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview.css#L15-L32` (`.d-ov-card`, hover, focus, `.d-ov-here`, `.d-ov-previewing`, `.d-ov-head`, `.d-ov-dot`, `.d-ov-title`, `.d-ov-ago`, `.d-ov-badges`).
- Existing test anchors: `agents-plugin-tool/internal/wsdashboard/overview_test.go#L9` (`TestOverviewPageIntegration`); `overview_browser_test.go` (other contract/lifecycle tests); `overview_shortcut_browser_test.go#L39-L40` (`TestBoardOverviewTranslucentOverlayBrowser`, invokes `testdata/overview-translucent-overlay.browser.cjs`); `board_rubber_stamp_browser_test.go#L43-L93` (`TestBoardRubberStampBrowser`, invokes `testdata/board-rubber-stamp.browser.cjs`); `agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206-L216` (`TestWindowsTestStaticGuards`). Browser wrappers require the `browser` build tag, Node, and Playwright; they must not be counted as passed when skipped.

## Prior Decisions

- 261230-refactor-wb-realtime-scroll-stability (2026-12-30, commit e75ac8b6edec): "The separate JSON renderer and browser leaves own the remaining loaded JSON fallback and browser contracts. No transport or storage changes." — bearing: constrains
- 8e747bb9a2dd (2026-12-29, commit): "Keep the replaceable Overview destination and the shell-return job independent. Release each slot before invoking user code so synchronous reentry and thrown retries can register again." — bearing: constrains
- 261229-bug-wb-update-badge-nav-resilience (2026-12-29, Decisions): "Preemptive structural hardening + diagnostic state recording" — bearing: constrains
- 261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions (2026-12-28, commit 85ceffd113ec): "Compat tier: T0 transparent vs v0.57.0 (Row 140); v0.57.2+ develop queue only, excluded from release/0.57.1." — bearing: supports
- 261224-refactor-split-dashboard-rail-overview-usage-assets (2026-12-24, commit e57f606b7a4a): "Separated dashboardOverviewLeadScriptFiles" — bearing: constrains
- 615c0cae0c8a (2026-12-07, commit): "Reuse the live time.tago[data-at] attributes and text so the body-mounted Overview layer is refreshed by ago.js without a second timer or API change." — bearing: constrains
- 261202-refactor-ws-dashboard-board-viewport-controller (2026-12-03, commit 6b161698dee6): "standalone translucent fixed overlay (.d-ov-layer/.d-ov-scrim/.d-ov-panel/.d-ov-scroll/.d-ov-list/.d-ov-card)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names overview-cards.js, dashboard-overview.css, dashboard-composer.js, and existing dashboard Go/Node/browser tests. |
| scope.surface | internal | Existing dashboard Overview consumes whiteboard DOM state; no backend, template, wire, or store changes under the confirmed T0 boundary. |
| scope.new_public_symbol | no | Phase 1 extends existing readCardData, sourcePresence, syncCardData and card CSS; no new API export is required. |
| scope.new_type_contract | no | Existing data-stamp-committed and data-stamp-pending are mirrored onto existing cards; no wire or durable-store type is added. |
| scope.test_surface | existing | overview_test.go#L9; overview_shortcut_browser_test.go#L39-L40; board_rubber_stamp_browser_test.go#L43-L93; overview-preview-shape.test.cjs; css-layers.test.cjs. Dedicated cases remain an allowed implementation option. |
| complexity.reuse_points | confirmed | overview-cards.js#L18-L25,L477-L528 supplies changed-only attributes and accessible SVG badge synchronization; sprite.svg#L52-L53 supplies stamp symbols. |
| complexity.side_effect_risk | moderate | overview-refresh.js#L318-L325,L389-L393 combines signature-gated extraction with unconditional card sync; dashboard-composer.js#L71-L93 mutates pending state without scheduling Overview refresh. |
| risk.correctness | moderate | Committed and pending states differ; page-items.css#L101-L108 preserves committed highlight during pending OFF, while closed topics lack buttons at page.tmpl#L44. |
| risk.fit | moderate | dashboard-overview.css#L18-L20 already combines current and previewing selection cues; shared root token availability is verified by dashboard.tmpl#L53-L60 and token reuse is confirmed under decision 10847. |
| risk.test | moderate | overview-translucent-overlay.browser.cjs#L12-L59 lacks stamp fixtures and pins dark theme; Phase 1 requires both themes, pending states, live updates, and click navigation. |
| risk.security_or_contract | low | Confirmed read-only indicator preserves overview.js#L309-L319 capture navigation; no toggle action, backend, wire, or durable-store change is permitted. |

## Phases

### Phase 1: Overview Card Rubber-Stamp State Sync, Visual Highlighting, and Browser Verification

#### Goals

Make rubber-stamped open topics immediately recognizable in the Whiteboard Quick Look ("한 눈에 보기") overlay (`.d-ov-card`) across both regular and `.d-ov-here` (current-topic) states, in both light and dark themes, while keeping card navigation click-to-jump and refreshing live when rubber-stamp status changes.

#### Intended Behavior & Technical Requirements

1. **Source DOM extraction and live-refresh sync (`internal/wsdashboard/assets/overview-cards.js`, `dashboard-composer.js`):**
   - Read `.wb-topic-rubber-stamp` attributes (`data-stamp-committed`, `data-stamp-pending`) from each open source topic element into card data (`readCardData`), mirror them onto `.d-ov-card`, and include both attributes in `sourcePresence` (`(10847)`) as well as `syncCardData` so the next scheduled `WsOverview.refresh()` synchronizes stamp state on existing rendered cards, including after `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` `adoptHolds` + `dashboard-board-swap.js` refresh. Full-content extraction/remeasurement is signature-gated (`overview-refresh.js#L318-L325`), while reused-card `syncCardData` is unconditional (`#L389-L393`). Pending source mutations currently have no Overview refresh call in `dashboard-composer.js#L71-L93,L154-L182`; preserve the confirmed live-update requirement for those transitions as well as server-applied committed changes.
   - Extract stamp fields on every `readCardData` call, including `full=false`, using the direct header selector in `(10852)`; do not capture stamp controls from nested content. Add the targeted guarded refresh request in `dashboard-composer.js` `syncStampButtons()` per `(10849)` when source stamp projection changes, once per synchronization pass. Preserve no-op behavior when unchanged and let the existing refresh scheduler coalesce work.
   - Sync a read-only stamp indicator element inside `.d-ov-head` (reusing `<svg viewBox="0 0 16 16"><use class="wb-stamp-body" href="#i-stamp"/><use href="#i-stamp-pad"/></svg>`, hidden/absent when uncommitted and no pending state, with appropriate accessible label/title and non-interactive pointer behavior so clicking anywhere on `.d-ov-card` still jumps to the topic).
   - Keep closed topics and topics lacking `.wb-topic-rubber-stamp` cleanly unmarked.

2. **Visual highlighting and `.d-ov-here` coexistence (`internal/wsdashboard/assets/dashboard-overview.css`):**
   - Reuse the existing shared whiteboard root ON/OFF/held theme tokens from `internal/wswhiteboard/assets/page.css#L32-L43,L106-L117,L156-L167`, already loaded into the outer dashboard document. Do not add duplicate light/dark `--rs-on*` declarations to `dashboard-overview.css` (`(10847)=B`).
   - Style committed rubber-stamp cards (`data-stamp-committed="on"`) with an amber left rail, subtle warm amber tonal background wash, and amber stamp icon badge in `.d-ov-head` matching the regular whiteboard view's color palette across both light and dark themes.
   - When a card is simultaneously `.d-ov-here` (currently active topic) and rubber-stamped (`data-stamp-committed="on"`), preserve `.d-ov-here`'s `--wb-primary` blue selection outline/wash while keeping the amber stamp badge and amber/dual rail accent clearly visible so both "currently viewed" and "rubber-stamp active" are unmistakable at a glance (`(10838)=a`).
   - Preserve hover, keyboard focus ring, and `.d-ov-previewing` legibility without introducing harsh high-contrast borders (`dashboard-style.md`).
   - Preserve no-`:has()` and the existing 40960-byte stylesheet ceiling. Narrow the existing no-dashed-placeholder assertion to `.overview-placeholder` in `testdata/overview-preview-shape.test.cjs` per `(10850)`; keep the placeholder unchanged while allowing pending stamp dashed rings and held dotted rings.
   - Mirror the regular view's subtle indicator treatment (`page-sticky.css#L102-L120`) for pending states (`staged-on`, `held-on`, `staged-off`, `held-off`) without falsely applying the full committed amber highlight when `data-stamp-committed="off"` (`(10839)=a`).

#### Verification Boundary

- Extend existing Overview / rubber-stamp browser tests under `agents-plugin-tool/internal/wsdashboard/` (`overview_shortcut_browser_test.go` + `testdata/overview-translucent-overlay.browser.cjs`, or dedicated Overview rubber-stamp browser case) and `overview_test.go`:
  - If extending `testdata/overview-translucent-overlay.browser.cjs`, load existing `sprite.svg` into its fixture alongside stamp-bearing source buttons; its current fixture has neither the stamp controls nor sprite, and pins dark theme. Exercise light and dark themes explicitly.
  1. **Committed ON card rendering (non-current & `.d-ov-here`):** Verify an open topic with `data-stamp-committed="on"` renders the Overview card's read-only stamp icon (`#i-stamp`/`#i-stamp-pad`), amber left rail, and warm wash; verify that when the same card is `.d-ov-here`, both blue selection cues and amber rubber-stamp cues remain visibly present (computed styles/attributes verified in both light and dark themes).
  2. **Unmarked & closed topics:** Verify open topics with `data-stamp-committed="off"` and no pending state, and all closed topics, render no rubber-stamp highlight or stamp badge.
  3. **Pending states:** Verify `staged-on`/`held-on`/`staged-off`/`held-off` render the subtle pending indicator cleanly without falsely claiming full committed-ON styling when `data-stamp-committed="off"`.
  4. **Live update while Overview is open/refreshed:** Verify toggling `data-stamp-committed` on the source topic and triggering `WsOverview.refresh()` updates the existing `.d-ov-card` after its scheduled read/write cycle without stale full-content signatures. Also verify live source pending-state transitions while Overview remains open; a signature change alone does not schedule refresh.
  5. **Click-to-jump preserved:** Verify clicking on the stamp icon badge inside `.d-ov-card` still jumps to the topic and does NOT toggle rubber-stamp state.
  6. **Static & unit guards:** Verify affected Overview Go/Node/browser tests, `overview-preview-shape.test.cjs`, `css-layers.test.cjs`, and `TestWindowsTestStaticGuards` pass. Keep placeholder no-dashed, global no-`:has()`, and stylesheet size contracts intact. Exercise pending staging/unstaging and held echoes without a board swap, and prove no refresh request on unchanged stamp projection. Use targeted browser gates per the frontend manual; do not require unfiltered package browser sweeps.

### Result (fbdceca41b) - 2026-12-31

Landed: Overview cards read `data-stamp-committed` / `data-stamp-pending` from the topic header control, mirror them onto `.d-ov-card`, and show a read-only stamp badge. Committed cards get the amber rail, wash and badge (coexisting with `.d-ov-here`); pending poses get the subtle treatment. `syncStampButtons()` requests one coalesced Overview refresh when a pending pose changes. Added `overview_rubber_stamp_browser_test.go` with `testdata/overview-rubber-stamp.browser.cjs`. Compatibility: T0.

Verification on fbdceca41b: frontend build with clean diff, package-assets check, `npm test` (5889 pass, 0 fail, 0 skip), typecheck, frontend contract, JS testwait ratchet, harness-name guard, Windows and testwait guards, targeted wsdashboard Go tests (212 PASS lines, 0 FAIL, 0 SKIP): pass. Overview (light, dark) and board rubber-stamp browser tests: pass.

Known failures outside this change:
- `test:node`: 1 of 5742 failed (`frontend-history-cache.test.js`, batch name order; 3 skipped); passed 3 of 3 isolated and in `npm test`.
- `TestBoardOverviewShortcutBrowser`: a Ctrl+Q keypress is dropped. It also fails on base assets (5 of 5, 4 at the same line as head).

Review: lite (lead-selected), correctness/test and performance both clean.

Decisions: the badge keeps default pointer events so its title tooltip works, and clicks still navigate; labels reuse existing `js.wb.stamp.*` keys.
