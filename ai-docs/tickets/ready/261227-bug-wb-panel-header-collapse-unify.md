---
title: "화이트보드 패널 헤더 본문 클릭 접힘 제거 및 단일 핸들러·템플릿 구조 통합"
related:
  261227-bug-wb-virtual-stub-recovery-and-dump-collector: "sibling whiteboard runtime assets"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a90723fbdefc7c41
sage-review-completeness-reviewed: a90723fbdefc7c41
promoted: 2026-12-27
---

# Eliminate Whiteboard Panel Header-Body Click Collapse and Unify Panel Handler and Template

## Background

The "clicking a whiteboard panel header collapses the panel instead of scrolling to top" regression has recurred repeatedly despite the settled `(2905)=a` / `233258375d` rule (header-body click only opens a closed panel or scrolls an open panel to top; dedicated fold controls `.pmark`/`.pchev` fold/unfold — narrowed by `(9755)=a` to the right-side `.pchev` collapse arrow only).

Codebase audit traced the root cause to a structural split between standalone and paired panels:

1. **Dual HTML/template structure:** Standalone panels render as native `<details class="entry-panel" open><summary>...</summary>...</details>` (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:94`), whereas paired reply-card panels render as `<div class="entry-panel" data-open><button class="entry-panel-head">...</button><span class="entry-panel-tools">...</span>...</div>` (`agents-plugin-tool/internal/wswhiteboard/assets/page-pair.tmpl:3`).
2. **Duplicate JS click handlers with opposite semantics:** Standalone panels use `panelHeader` (`stream-panels.js:113-195`, with `intend` at `:199-203` and listeners at `:204-209`), which intercepts `<summary>` clicks to open closed panels or scroll open panels to top while restricting collapse to `.pmark`/`.pchev`. Paired panels use a separate `.entry-panel-head` handler (`stream-panels.js:230-239`) that toggles collapse in BOTH directions on any header click — and `reply-pair.browser.cjs:403-412` plus `board-paired-panel.browser.cjs:141-144` explicitly pinned that broken toggle behavior.
3. **Asymmetric collapse arrow & scattered `details.entry-panel` branches:** Standalone panels embed `<span role="button">` controls inside `<summary>`, while paired panels use a plain `<span class="pchev">` inside `.entry-panel-head`, forcing ~25 production CSS, JS, TypeScript `patch-morph.ts`, and template files plus ~35 Go, Node, TS, and browser test files to branch on `details.entry-panel[open]` vs `div.entry-panel[data-open]`.

## Decisions

- **(9728)=a (preserving `(2905)=a`) — Eliminate header-body click collapse, retain dedicated right-side collapse arrow, and unify handler + Go template:**
  - Delete the duplicate paired-panel click handler (`stream-panels.js:230-239`) and route both standalone and paired panel headers through ONE shared header activation handler:
    - Closed panel header-body click -> opens the panel.
    - Open panel header-body click -> keeps the panel open and scrolls it to the top of the viewport (NEVER collapses).
    - Dedicated right-side collapse arrow -> toggles collapse/reopen and preserves collapse-state persistence (`ws.whiteboard.panels.v2`).
  - Fix the conflicting paired-header browser assertions (`reply-pair.browser.cjs:400-414`, `board-paired-panel.browser.cjs`) and add a `{standalone, paired} × {natural, sticky}` browser contract matrix.
  - Unify standalone and paired panel headers into ONE shared Go template: migrate standalone `.entry-panel` off native `<details>`/`<summary>` to ordinary `<div>`/`<button>` markup (`div.entry-panel[data-open]` + `<button class="entry-panel-head">` + `.entry-panel-tools`) and place the dedicated collapse arrow inside the `.entry-panel-tools` flex row.
  - *Rejected:* `(9728)=b` (removing panel collapse entirely, including the right-side arrow and collapse-state persistence), which breaks intentional manual panel folding preserved since `(2905)=a`.
- **(9742)=ok (announced) — Ticket placement, stem, and Compatibility Tier T0:**
  - Standalone `bug` ticket `261227-bug-wb-panel-header-collapse-unify`, drafted on `docs/261227-bug-wb-panel-header-collapse-unify` for `ready/` promotion.
  - Compatibility Tier **T0** (`ai-docs/manuals/release-compatibility.md`, baseline `v0.56.2`): rendered HTML/CSS/JS DOM and client interaction cleanup only; no durable store, wire JSON schema, or `ws.whiteboard.panels.v2` `localStorage` format breakage.
- **(9743)=ok (technical) — Persisted collapse-state write semantics on header-body open vs dedicated arrow:**
  - Preserve existing standalone header-body persistence semantics (`stream-panels.js:42-48,199-205`): clicking the header body of a closed panel opens it and clears persisted `folded` (`folded: false`), clicking the header body of an open panel scrolls to top without altering persisted state, and only the dedicated right-side `.pchev` arrow writes both collapse (`folded: true`) and reopen (`folded: false`) transitions, matching existing `board-panel-fold.browser.cjs` contracts and `(2905)=a`'s header-body persistence rules (with `233258375d`'s `.pmark` fold trigger narrowly superseded by `(9755)=a`).
  - *Rejected:* Arrow-only persistence (which would re-collapse a panel on page refresh after the reader explicitly opened it via its header).
- **(9744)=ok (technical) — Accessible `<button type="button">` collapse arrow inside `.entry-panel-tools` and `.entry-panel`-scoped `<details>` migration:**
  - Replace standalone `<span role="button">` (`page.tmpl:94`) and paired plain `<span class="pchev">` (`page-pair.tmpl:3`) with a single accessible `<button type="button" class="wb-panel-collapse">` (or unified `.pchev` button) inside `.entry-panel-tools` carrying explicit `aria-expanded` and accessible label.
  - Migrate ONLY `.entry-panel` selectors/handlers/morph (`page.tmpl`, `page-pair.tmpl`, `page-stream*.css`, `page-fold.css`, `dashboard-board*.css`, `dashboard-layout.css`, `stream*.js`, `rail.js`, `card-find.js`, `cards-*.js`, `dashboard-board-sheetkeep.js`, `panelcard.js`, `frontend/src/board-json/patch-morph.ts`, Go/browser tests & `testdata/board-json-legacy/`) while keeping unrelated native `<details>` disclosures (`.system-run`, `details.panel`, `details.folded`, dashboard topic-toolbar disclosures) intact.
  - *Rejected:* Keeping `<span role="button">` or migrating unrelated `<details>` disclosures (risks keyboard/a11y regressions or breaking system/history folds).
- **(9745)=ok (technical) — Sequence implementation after b3r lands on `develop` *(dispatch gate and line numbers superseded by `(9760)`)*:**
  - Dispatch implementation after b3r lands on `develop` because b3r modifies overlapping `page.tmpl`, `page-pair.tmpl`, and `page-fold.css` (standalone `.entry-panel` `summary`/`[open]` selectors; see `(9760)` for the verified content gate and current line numbers), avoiding template merge conflicts and letting Phase 2 replace b3r's `summary`/`[open]` selectors cleanly in one pass.
  - *Rejected:* Running concurrently with b3r.
- **(9746)=a (policy) — Ticket readiness promotion:**
  - Run `ticket-handler` fact population + Sage review and promote `261227-bug-wb-panel-header-collapse-unify` to `ready/` immediately (queued behind the `(9760)` b3r landing gate on `develop`).
  - *Rejected:* `(9746)=b` (keeping the ticket in `todo/` backlog).
- **(9755)=a (was `(9747)`, remapped for live-board ID collision) (policy) — Retire `.pmark` fold toggle and reserve collapse exclusively for right-side `.pchev` starting in Phase 1:**
  - `supersedes 233258375d:` Commit `233258375d` (`(2905)=a`) kept both `.pmark` (left mail icon) and `.pchev` (right chevron) as fold triggers (`stream-panels.js:116,171-174`). Because HTML5 forbids nesting interactive controls inside `<button type="button" class="entry-panel-head">`, `.pmark` becomes a plain non-interactive status icon inside the header body (clicking it opens closed panels and scrolls open panels to top; NEVER folds), reserving fold/unfold exclusively for the dedicated right-side `.pchev` control starting in **Phase 1** (so Phase 1 and Phase 2 share one consistent fold control across standalone and paired panels).
  - Explicitly classify updates to `agents-plugin-tool/internal/wswhiteboard/testdata/panel-header-rows.browser.cjs:668`, `agents-plugin-tool/internal/wswhiteboard/testdata/panel-versions.browser.cjs:136,147`, `agents-plugin-tool/internal/wswhiteboard/panel_identity_test.go:48`, and `agents-plugin-tool/internal/wswhiteboard/testdata/reply-pair.browser.cjs:438-452` as intentional behavior changes (switching fold triggers from `.pmark` to `.pchev` and asserting `.pmark` acts as header body), not mere selector migrations.
  - *Rejected:* `(9755)=b` (keeping `.pmark` as a fold trigger by placing it outside `<button class="entry-panel-head">` as a second `<button type="button">` sibling, which alters the unified grid/template contract and keeps two collapse buttons); `(9755)=c` (keeping `.pmark` folding for standalone panels in Phase 1 and removing it in Phase 2, which leaves standalone vs paired fold controls asymmetric during Phase 1).
- **(9756)=a (was `(9748)`, remapped for live-board ID collision) (policy) — Preserve inline emphasis/`<code>` and flatten links in `.entry-recap` inside `<button class="entry-panel-head">`:**
  - Render inline emphasis and `<code>` formatting for **BOTH** standalone and paired `.entry-recap` inside `<button type="button" class="entry-panel-head">` while flattening links (`<a>`) and item references to non-interactive plain text, preserving zero nested interactive controls inside `<button>` (HTML5 / `136ddb2026` / `reply_pair_render_test.go:173-200`).
  - Explicitly record that links and item references inside panel `.entry-recap` titles are no longer clickable once rendered inside the unified header button, and add a Go render test covering **both** standalone and paired panels verifying that inline emphasis/`<code>` is preserved while zero interactive descendants (`<a>`, `<button>`, `[role="button"]`) appear inside `<button class="entry-panel-head">`.
  - *Rejected:* `(9756)=b` (rendering plain escaped `{{.Recap}}` for both standalone and paired panels, which would show literal `**bold**` and backticks in standalone titles); `(9756)=c` (moving `.entry-recap` outside `<button>` with a delegated click handler to keep clickable title links, abandoning the native `<button class="entry-panel-head">` contract from `(9728)=a` and `page-pair.tmpl:3`).
- **(9760) (was `(9749)`, remapped for live-board ID collision) (technical, confirmed) — Content-based b3r landing gate and Phase 1+2 sequencing alignment:**
  - Gate implementation dispatch of BOTH Phase 1 and Phase 2 (aligning with `(9745)=ok`) on a checkable content condition on `develop`: presence of the b3r standalone `.entry-panel` `summary`/`[open]` rules in `agents-plugin-tool/internal/wswhiteboard/assets/page-fold.css` (currently staged on `impl/develop/fe-live-ui-preview`, 333 lines, at `:211-212,220`, NOT `:1451-1464`), because `impl/develop/wb-b3r-and-about-summary-integration` tip `515a2236d0` is already an ancestor of `develop` with a 79-line `page-fold.css` containing zero b3r rules.
  - *Rejected:* Checking `impl/develop/wb-b3r-and-about-summary-integration` git ancestry alone (already evaluates true before b3r lands, risking early Phase 2 dispatch and broken b3r selectors on later merge).
- **(9761) (was `(9750)`, remapped for live-board ID collision) (technical, confirmed) — Defer paired-arrow keyboard collapse assertion to Phase 2:**
  - Keep Phase 1 strictly scoped to JS handler unification and tests without modifying `page-pair.tmpl`; in Phase 1, the `{standalone, paired} × {natural, sticky}` matrix asserts paired keyboard Enter/Space on `<button class="entry-panel-head">` (open closed / scroll open without collapse) plus paired pointer click on `.pchev` (collapse/reopen), alongside full standalone `.pchev` pointer + keyboard collapse, explicitly recording the temporary Phase 1 paired keyboard-collapse gap that Phase 2 closes by extracting `<button type="button" class="pchev">` into `.entry-panel-tools`.
  - *Rejected:* Pulling `page-pair.tmpl`/CSS/legacy-parity markup edits forward into Phase 1 (mixes Phase 2 template churn into Phase 1).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/frontend-authoring.md` (bound frontend surface, TypeScript `patch-morph.ts`, classic-script fragment rules, contract gates)
  - `ai-docs/manuals/live-ui-workflow.md` (template compilation & asset refresh contract)
  - `ai-docs/manuals/dashboard-style.md` (borderless tonal ladder, focus/active primary tokens, preserve locked-in b3r Compact Card styling)
  - `ai-docs/manuals/testing.md` (unified waits, no raw sleeps, Windows parity guards)
  - `ai-docs/manuals/release-compatibility.md` (T0 compatibility contract)
  - `ai-docs/manuals/performance.md` (bounded residency & state caches)
  - `ai-docs/manuals/shipped-surface-boundary.md` (no devenv-only text in shipped assets/tests)
- **Strict non-regression invariants:**
  - NEVER remove or alter unrelated native `<details>` disclosures (`.system-run` at `page-fold.tmpl:10`, `.wb-lfold` at `page-fold.tmpl:10` / `page-fold.css:5-29,79`, `details.panel` at `page.tmpl:161`, `details.folded` at `page-panels.css:14-18`, dashboard topic-toolbar `details > :not(summary)` at `dashboard-board.css:71`, `dashboard-layout.css:54-55`).
  - NEVER edit frozen historical T0 snapshot fixtures (`agents-plugin-tool/internal/wsdashboard/testdata/pre_convo/cards.js` and `agents-plugin-tool/internal/wsdashboard/testdata/pre_gallery/cards.js`, verified by `cards_convo_t0_test.go` and `cards_contracts_2_test.go`).
  - Preserve `ws.whiteboard.panels.v2` (`stream-panels.js:14`) and `ws.dashboard.panelshut.v2` (`dashboard.js:386`) explicit-fold-only `_wbPanelIntent` persistence (`684dc15936`), unread-badge restoration (`stream-panels.js:49-69`), sticky header rail behavior (`rail.js`), fullscreen maximize/zoom/sheetkeep behavior (`dashboard-board*.css`, `cards-*.js`, `stream-hold.js`), card-find bar insertion (`card-find.js`), and BoardJSON-vs-legacy byte parity (`TestBoardJSONParityAndLegacyBytes`).
  - Headless `chrome-headless-shell` ONLY for Playwright/browser tests on Home Mac (`rule.no-windowed-electron-on-home-mac`).

## Prior Art

- `agents-plugin-tool/internal/wswhiteboard/assets/page-pair.tmpl:3` and `page-stream-paired.css:7-59`: existing `div.entry-panel[data-open]` + `<button class="entry-panel-head">` + `.entry-panel-tools` + `[data-panel-note-slot]` grid shell.
- `agents-plugin-tool/internal/wswhiteboard/assets/stream.js:34-48`: `isPanelOpen` / `setPanelOpen` helpers and synthetic `toggle` event dispatch for `div.entry-panel`.
- `agents-plugin-tool/internal/wswhiteboard/testdata/topic-recap-sticky.browser.cjs`: existing sticky header natural-vs-paired browser test pattern.

## Prior Decisions

- `3996e0affe` (2026-12-27, commit): "patch-morph treats iframe.doc-frame and its server div.doc-frame as one node keyed by data-doc-key. It diverges only that frame when data-srcdoc, key or data-sandbox changes." — bearing: constrains
- `684dc15936` (2026-12-26, commit): "Explicit-fold-only invariant: stream-panels.js and dashboard.js write a fold record only when panelState.intend()/header/pmark/pchev marks _wbPanelIntent {user:true} and the toggle matches that intent." — bearing: constrains
- `d6d84a2000` (2026-12-24, commit): "Ticket 261224-refactor-split-frontend-ts-wave1 specifies a T0 transparent mechanical split of board-json/patch.ts into patch-inspect.ts, patch-morph.ts, and patch.ts with zero behavior change." — bearing: constrains
- `f9402d6838` (2026-12-17, commit): "Dedicated sibling grid row (grid-column: 1 / -1; grid-row: 2) prevents long note pills from expanding .entry-panel-tools and squeezing .entry-recap; rail.js probes clone head and tools only." — bearing: constrains
- `f1ec5da5d2` (2026-12-11, commit): "Shared shell/leaf dispatch renders children before cache closures so NodeReuse is never nested; preserve the committed wire DTO and TS mirror, legacy bytes, and existing template entry names." — bearing: constrains
- `136ddb2026` (2026-12-09, commit): "Cosmetic DOM refinement: the paired disclosure is the first direct button child, followed by entry-panel-tools. Interactive diff/version/note/fullscreen controls cannot nest inside a button." — bearing: supports
- `069a06e424` (2026-12-09, commit): "Phase 2d (L4b) of 261209-feat-wb-reply-panel-pairing: paired div.entry-panel card gets fold, d-max/d-min sheet, pfmention, version links, unread markers, zoom group, lazy frame mount, rail sticky head." — bearing: supports
- `233258375d` (2026-12-08, commit): "Implement owner (2905)=a + closed-header expand hybrid: dedicated .pmark/.pchev controls always toggle, collapsed summary body clicks expand, open summary body clicks top-align." — bearing: constrains (narrowly superseded for .pmark folding by (9755)=a)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wswhiteboard/assets/{page.tmpl,page-pair.tmpl,page-stream*.css,page-fold.css,stream*.js,rail.js,card-find.js,panel-diff.js}`, `internal/wsdashboard/assets/{dashboard*.css,dashboard.js,cards-*.js,dashboard-board-*.js,dashboard-frames-nav.js,panelcard.js}`, `frontend/src/board-json/patch-morph.ts`, plus Go/Node/TS/browser tests and `testdata/board-json-legacy/` |
| scope.surface | cross-module | Spans Go template rendering (`internal/wswhiteboard`), classic-JS/CSS runtime across `internal/wswhiteboard` and `internal/wsdashboard`, and TypeScript morphing (`frontend/src/board-json/patch-morph.ts`) via shared DOM/event contract (`window.wbPanel`, `.entry-panel[data-open]`, `.entry-panel-head`, `.entry-panel-tools`, `.pchev`) |
| scope.new_public_symbol | no | Preserves existing internal classic-JS globals (`window.wbPanel`, `window.wbHistory`) and Go template entrypoints; no new exported Go or MCP API symbols |
| scope.new_type_contract | no | T0 rendered HTML/CSS/JS template unification only; preserves `ws.whiteboard.panels.v2` and `ws.dashboard.panelshut.v2` storage schemas, BoardJSON wire DTO, and Go/MCP interfaces |
| scope.test_surface | new-files | Updates ~35 existing Go, pure-Node, TS, and Playwright test files across `wswhiteboard`, `wsdashboard`, and `frontend`, and adds a new `{standalone, paired} x {natural, sticky}` browser contract matrix test |
| complexity.reuse_points | confirmed | Reuses `page-pair.tmpl:3` `div.entry-panel[data-open]` + `.entry-panel-head` + `.entry-panel-tools` + `[data-panel-note-slot]` grid shell, `stream.js:34-48` `isPanelOpen`/`setPanelOpen`, `stream-panels.js:113-205` `panelHeader`/`intend`, `dashboard.js:388-396` `isFold`/`foldOpen`/`setFoldOpen`, and `topic-recap-sticky.browser.cjs` |
| complexity.side_effect_risk | high | Unifying standalone `<details class="entry-panel">` to `div.entry-panel[data-open]` touches sticky rail cloning (`rail.js`), fullscreen sheet maximize/zoom/sheetkeep (`cards-*.js`, `dashboard-board*.css`), virtualizer open-state capture (`dashboard-board-virtual.js`), frame navigation (`dashboard-frames-nav.js`), BoardJSON morph (`patch-morph.ts`), and `TestBoardJSONParityAndLegacyBytes`, while keeping unrelated native `<details>` disclosures and frozen `pre_convo`/`pre_gallery` T0 fixtures intact |
| risk.correctness | high | Must remove paired header-body collapse and retire `.pmark` folding (`(9755)=a`) while preserving `_wbPanelIntent` explicit-fold-only persistence (`ws.whiteboard.panels.v2`, `ws.dashboard.panelshut.v2`), `aria-expanded` sync on `.entry-panel-head` and `.entry-panel-tools > .pchev` across morphs/toggles, inline emphasis/`<code>` with flattened non-interactive links in `.entry-recap` (`(9756)=a`, zero nested interactive elements inside `<button>`), and `.msg` (`not .HasBody`) semantics |
| risk.fit | moderate | Must stay within classic-JS fragment size/allowlist contracts (`TestFrontendSourceContract`, `TestJSTestwaitRatchet`), preserve `render_assets.go:438` template assembly and `testdata/board-json-legacy/` parity, and gate dispatch (`(9760)`) on b3r standalone `.entry-panel` `summary`/`[open]` selectors landing in `develop`'s `page-fold.css` (currently on `impl/develop/fe-live-ui-preview` at `:211-212,220`) |
| risk.test | high | Updates two conflicting paired-header assertions (`reply-pair.browser.cjs:403-412`, `board-paired-panel.browser.cjs:141-144`) and four intentional `.pmark`-to-`.pchev` behavior-change tests (`(9755)=a`), adds a standalone+paired `.entry-recap` emphasis/no-nested-link Go render test (`(9756)=a`), migrates ~35 Go/TS/Node/browser suites off `details.entry-panel` while excluding frozen `pre_convo`/`pre_gallery` T0 fixtures, preserves `TestBoardJSONParityAndLegacyBytes`, and runs headless Playwright suites across `wswhiteboard` and `wsdashboard` |
| risk.security_or_contract | moderate | T0 transparent against `v0.56.2` baseline; preserves `ws.whiteboard.panels.v2` and `ws.dashboard.panelshut.v2` persistence contracts, `TestBoardJSONParityAndLegacyBytes` parity, and accessible `<button type="button">` semantics with `aria-expanded` and zero nested interactive controls |

## Phases

### Phase 1: Unify Panel Header Activation Handler & Add Contract Matrix

*(Dispatch gate per `(9745)` / `(9760)`: wait until the b3r standalone `.entry-panel` `summary`/`[open]` selectors currently staged on `impl/develop/fe-live-ui-preview` at `page-fold.css:211-212,220` have landed on `develop`'s `agents-plugin-tool/internal/wswhiteboard/assets/page-fold.css`; do NOT gate on `impl/develop/wb-b3r-and-about-summary-integration` git ancestry alone, whose tip `515a2236d0` is already an ancestor of `develop` without b3r CSS.)*

#### Goals & Contract

1. **Single shared header activation handler (`stream-panels.js`):**
   - Delete the duplicate paired-panel toggle handler (`agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js:230-239`).
   - Retire `.pmark` as a fold control starting in Phase 1 per `(9755)=a` (`supersedes 233258375d` for `.pmark` folding): remove `.pmark` from the fold-control selector in `stream-panels.js:116` (and action-zone exclusion at `:130`) so clicking or Enter/Space-activating `.pmark` behaves as ordinary header body (opens a closed panel, scrolls an open panel to top, NEVER collapses), leaving the right-side `.pchev` control as the sole fold/unfold trigger for both standalone and paired panels. Because standalone `page.tmpl:94` retains `role="button" tabindex="0" aria-expanded="..."` on `.pmark` until Phase 2 migrates standalone onto the unified template (keeping Phase 1 JS+tests-only without template/legacy-parity churn), Phase 1 MUST (a) exempt `.pmark` from the `[role="button"]` early-return guard at `stream-panels.js:120` so clicks on `.pmark` are not swallowed, (b) allow `keydown` Enter/Space on `.pmark` at `stream-panels.js:117` to run the header-body path, and (c) keep `aria-expanded` sync for `.pmark` at `stream-panels.js:174,208` active during Phase 1 so `.pmark` does not carry stale `aria-expanded` between phases. Phase 2 strips `role="button"`, `tabindex="0"`, and `aria-expanded` from `.pmark` in the unified template (`page.tmpl`, `page-pair.tmpl`, `testdata/board-json-legacy/`) and removes the temporary Phase 1 `.pmark` guard/sync carve-outs.
   - Route both standalone and paired panel header activation through ONE shared handler function:
     - Clicking the header body (including `.pmark` and `.entry-recap`, or pressing Enter/Space on the header body) when the panel is **closed**: opens the panel (and updates persisted state per `(9743)` and `_wbPanelIntent` explicit-fold-only rules).
     - Clicking the header body (including `.pmark`) when the panel is **open**: keeps the panel open and scrolls the panel article to the top of the viewport (NEVER collapses).
     - Clicking (or keyboard-activating, where focusable) the dedicated right-side `.pchev` collapse arrow control: toggles open/collapsed and persists the user's explicit choice in `ws.whiteboard.panels.v2` (and `ws.dashboard.panelshut.v2` via dashboard toggle host).
     - Clicking any other control inside `.entry-panel-tools` (maximize, pin, zoom, versions, copy, etc.) NEVER toggles panel collapse.
2. **Fix conflicting assertions, apply intentional `.pmark` behavior-change updates, & add full 2×2 browser contract matrix:**
   - Update conflicting paired-header collapse assertions in `agents-plugin-tool/internal/wswhiteboard/testdata/reply-pair.browser.cjs:403-412` (also `:414-419`) and `agents-plugin-tool/internal/wsdashboard/testdata/board-paired-panel.browser.cjs:141-144` (preserving `:155-168` reload persistence and `:191-198` maximized header checks).
   - Apply intentional behavior-change updates per `(9755)=a` (replacing `.pmark` fold triggers with `.pchev` and asserting `.pmark` behaves as header body): `agents-plugin-tool/internal/wswhiteboard/testdata/panel-header-rows.browser.cjs:668`, `agents-plugin-tool/internal/wswhiteboard/testdata/panel-versions.browser.cjs:136,147`, `agents-plugin-tool/internal/wswhiteboard/panel_identity_test.go:48`, and `agents-plugin-tool/internal/wswhiteboard/testdata/reply-pair.browser.cjs:438-452`.
   - Add a comprehensive browser contract test covering `{standalone, paired} × {natural, sticky}` asserting:
     - Closed header-body click (including `.pmark`) -> opens panel.
     - Open header-body click (including `.pmark`) -> stays open and scrolls to top (no collapse).
     - Dedicated right-side `.pchev` arrow click -> collapses and reopens cleanly, persisting across reload.
     - Keyboard Enter/Space activation & focus behavior per `(9761)`:
       - Standalone: Enter/Space on header body opens closed / scrolls open without collapse; Enter/Space on `<span role="button" tabindex="0" class="pchev">` collapses and reopens.
       - Paired: Enter/Space on `<button type="button" class="entry-panel-head">` opens closed / scrolls open without collapse; paired dedicated-arrow keyboard collapse is explicitly deferred to Phase 2 (because paired `.pchev` remains a non-focusable `<span>` inside `<button class="entry-panel-head">` until Phase 2 extracts `<button type="button" class="pchev">` into `.entry-panel-tools`, leaving a temporary Phase 1 paired keyboard-collapse gap closed in Phase 2).
     - Non-collapse clicks on sibling `.entry-panel-tools` buttons.

#### Verification (Phase 1)

- `go test -count=1 ./internal/wswhiteboard/... ./internal/frontendcontract/...`
- `go test -tags browser -count=1 ./internal/wswhiteboard/...` (including updated `reply-pair.browser.cjs`, `topic-recap-sticky.browser.cjs`, `panel-header-rows.browser.cjs`, `panel-versions.browser.cjs`, `panel-nav-top-align.browser.cjs`, and the new `{standalone, paired} × {natural, sticky}` matrix)
- Targeted dashboard browser tests (`board-panel-fold.browser.cjs`, `board-paired-panel.browser.cjs`) and pure-Node test `agents-plugin-tool/internal/wsdashboard/testdata/title-click-scroll-top.test.cjs` (`npm run test:node` in `agents-plugin-tool/frontend`)

### Phase 2: Unify Standalone & Paired Panel Go Template and Eliminate `details.entry-panel` Split

*(Depends on Phase 1's shared handler/matrix and the content-based b3r landing gate per `(9745)` / `(9760)`: `develop`'s `agents-plugin-tool/internal/wswhiteboard/assets/page-fold.css` contains the b3r standalone `.entry-panel` `summary`/`[open]` selectors currently staged on `impl/develop/fe-live-ui-preview` at `:211-212,220`.)*

#### Goals & Contract

1. **Unified Go template and ordinary button markup:**
   - Extract ONE shared Go template partial used by both `page.tmpl:94` (standalone) and `page-pair.tmpl:3` (paired), emitting ordinary non-`<details>` panel structure (preserving `render_assets.go:438` template assembly):
     ```html
     <div class="entry-panel" data-key="entry:eN" id="pN" data-open>
       <button type="button" class="entry-panel-head" aria-expanded="true" aria-label="...">
         <!-- plain non-interactive .pmark status icon ((9755)=a), .entry-recap (emphasis/code only, links flattened per (9756)=a), .pmeta (non-interactive metadata only) -->
       </button>
       <span class="entry-panel-tools">
         <!-- interactive action buttons/links (.pdg-chip, .pfnewer/.mref, .d-max, .d-min, .pfmention, etc.) -->
         <button type="button" class="pchev" aria-expanded="true" aria-label="...">...</button>
       </span>
       <span class="bpc-pill-slot" data-panel-note-slot></span>
       <!-- optional .wb-pair-reply (paired only), .pfoldnote, .doc-body.entry-body, .pfprev -->
       <div class="doc-body entry-body ...">...</div>
     </div>
     ```
     (Exact class/data attributes, sibling `[data-panel-note-slot]` grid row 2 per `f9402d6838`, zero nested interactive controls inside `<button class="entry-panel-head">` per `136ddb2026` / `reply_pair_render_test.go:144-200`, message-only `.msg` / `not .HasBody` exceptions, `ws.whiteboard.panels.v2` + `ws.dashboard.panelshut.v2` persistence, and `data-open`/`hidden` body hiding are preserved. Outer `<article class="wb-entry panel" data-panel="pN" data-entry="eN">` keeps panel/entry identity. Both `stream.js:34-48` `setPanelOpen` and `patch-morph.ts:117-165` keep `aria-expanded` synchronized on BOTH `.entry-panel-head` and `.entry-panel-tools > .pchev`.)
   - **Recap inline formatting & flattened links (`(9756)=a`):** Render inline emphasis and `<code>` formatting for BOTH standalone and paired `.entry-recap` inside `<button type="button" class="entry-panel-head">`, flattening links (`<a>`) and item references to non-interactive plain text (explicitly dropping clickable title links inside the button). Add a Go render test covering both standalone and paired panels asserting inline emphasis/`<code>` is preserved and zero interactive descendants (`<a>`, `<button>`, `[role="button"]`) appear inside `<button class="entry-panel-head">`.
   - **Plain `.pmark` status icon (`(9755)=a`):** Emit `<span class="pmark">{{icon "mail"}}{{icon "mail-open"}}</span>` without `role="button"`, `tabindex`, or `aria-expanded` for both standalone and paired panels, and remove the temporary Phase 1 `.pmark` `[role="button"]`/keydown/`aria-expanded` carve-outs from `stream-panels.js`.
   - Close the temporary Phase 1 paired keyboard-collapse gap (`(9761)`) by extending the `{standalone, paired} × {natural, sticky}` browser matrix to assert Enter/Space collapse and reopen on the dedicated `<button type="button" class="pchev">` inside `.entry-panel-tools` for BOTH standalone and paired panels.
   - Update `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/{page.tmpl,page-pair.tmpl}` parity templates in lockstep so `TestBoardJSONParityAndLegacyBytes` (`board_json_test.go:100`) retains full parity across fixtures, lazy modes, and locales.

2. **Migrate all `.entry-panel` CSS, JS, TypeScript morph, and tests to unified `[data-open]` + `.entry-panel-head` + `.entry-panel-tools`:**
   - **Whiteboard CSS:** `page-stream.css:181-224,235-243,251-262,268`, `page-stream-paired.css:7-59,62-70,83-84,168-218,226-249,266-275`, and b3r `page-fold.css` standalone `.entry-panel` `summary`/`[open]` selectors (staged on `impl/develop/fe-live-ui-preview` at `:211-212,220` of its 333-line file; on current `develop` HEAD, `page-fold.css` is 79 lines with unrelated `.wb-lfold` rules only; leave `.wb-lfold` rules at `:233-241` untouched).
   - **Dashboard CSS:** `dashboard-board.css:108-121,132-146,154-195`, `dashboard-board-controls.css:217`, `dashboard-layout.css:183`, `dashboard-gallery-dock.css:50-53` (keep `dashboard-board.css:71` topic-toolbar disclosure and `dashboard-layout.css:54-55` untouched).
   - **Whiteboard & dashboard JS + TS frontend:** `stream.js:27-48`, `stream-panels.js:113-239`, `stream-lazy.js:325-345`, `stream-navigation.js:54-55,88-90,167,292-295,297`, `stream-payload.js:35,62-65`, `rail.js:70-75`, `card-find.js:31,217-219`, `stream-hold.js:4`, `stream-events.js:57,105-106`, `stream-view.js:431-434,466,469`, `panel-diff.js:172-173`, `cards-mount.js:623`, `cards-sheet.js:191-205,232-263,351-363`, `cards-unit.js:41-75,219-228`, `cards-zoom.js:133-144,192-205`, `dashboard.js:388-396,461-477`, `dashboard-board-sheetkeep.js:9-19,36-58,84-96,110-114`, `dashboard-board-virtual.js:189-210`, `dashboard-frames-nav.js:88-95`, `panelcard.js:68-82,329-345,355-369`, and `agents-plugin-tool/frontend/src/board-json/patch-morph.ts:117-165` (plus `agents-plugin-tool/frontend/src/board-json/patch.test.ts:1215`, `agents-plugin-tool/frontend/src/board-json/rich.test.ts:29,31`, and `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` if fixture bytes change).
   - **Go & browser test contracts:** update `internal/wswhiteboard` Go tests (`default_open_test.go`, `panel_identity_test.go`, `recap_display_test.go`, `regions_test.go`, `render_test.go`, `stream_script_test.go`, `reply_pair_render_test.go`, `board_json_test.go` + `testdata/board-json-legacy/`), `internal/wsdashboard` Go tests (`board_frame_lazy_browser_test.go:88`, `cards_contracts_3_test.go:200,205,227,264`, `css_collision_test.go:108`), and all Node/browser tests & fixtures referencing `details.entry-panel` / `.entry-panel > summary` (`panel-header-rows`, `topic-recap-sticky`, `reply-pair`, `reply-pair-cross-topic`, `panel-versions`, `panel-nav-top-align`, `ask-pager`, `rail-scroll-deferral`, `wb-refresh`, `history_range_click.test.cjs`, `pill-hold.test.cjs`, `session-reset-retention.test.cjs`, `board-panel-fold`, `board-paired-panel`, `board-chat-small-ux`, `board-panel-frames`, `panel-recap-head`, `title-click-scroll-top.test.cjs`, `article-escape-restore`, `article-math-hosts`, `board-topic-close-admission`, `composite-budget`, `panelcard.test.cjs`, `raw-img-relay`, `session-swap`, `topic-range-regressions`, `whiteboard-reply-pair-browser`, and fullscreen/residency/snap-deck/overlay/virtualize fixtures).
   - Confirm via grep that ZERO `details.entry-panel` or `.entry-panel > summary` references remain anywhere in production assets or active tests (excluding frozen historical T0 snapshot fixtures `internal/wsdashboard/testdata/pre_convo/cards.js` and `internal/wsdashboard/testdata/pre_gallery/cards.js`), while unrelated `<details>` disclosures (`.system-run`, `.wb-lfold`, `details.panel`, `details.folded`, dashboard topic-toolbar) remain intact and tested.

#### Verification (Phase 2)

- `node agents-plugin-tool/frontend/build.mjs --install && node agents-plugin-tool/frontend/build.mjs --check`
- `npm run typecheck && npm run contract && npm run test:node && npm test` in `agents-plugin-tool/frontend`
- `go test -count=1 ./internal/wswhiteboard/... ./internal/frontendcontract/...`
- `go test -tags browser -count=1 ./internal/wswhiteboard/...` (including `{standalone, paired} × {natural, sticky}` matrix, `TestBoardJSONParityAndLegacyBytes`, `TestHistoryFoldBarBrowser`, `reply-pair`, `topic-recap-sticky`, `panel-header-rows`, `panel-versions`)
- Targeted `internal/wsdashboard` browser tests covering `board-panel-fold`, `board-paired-panel`, `board-panel-frames`, `board-panel-fullscreen-*`, `board-chat-small-ux`, `panel-recap-head`, `board-snap-deck-*`, plus pure-Node `title-click-scroll-top.test.cjs`.
