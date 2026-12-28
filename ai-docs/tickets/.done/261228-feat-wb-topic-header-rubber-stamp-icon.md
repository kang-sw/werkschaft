---
title: "화이트보드 토픽 헤더 러버스탬프 단일 버튼 표시 및 호버 트레이 시프트 전환"
related:
  261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions: prior art (supersedes the span.wb-stamp-active text-capsule clause of (9959)=a while retaining 3px left bar and 8% tint)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9fcb2f6ff93f05bb
sage-review-completeness-reviewed: 9fcb2f6ff93f05bb
promoted: 2026-12-28
completed: 2026-12-28
---

# Replace Whiteboard Topic Header Autonomy Capsule with Single Smooth-Shifting Rubber-Stamp Button

## Background

The whiteboard topic header currently indicates committed rubber-stamp autonomy via a display-only text capsule `span.wb-stamp-active` (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:45`, `page-items.css:110-120`) placed inside `span.tlead` next to `.tname`. Although the approved v3 mockup (`ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/styles.css:340-364`) gave `.rs-active-pill` `flex: none`, the shipped CSS applies `min-width: 0; max-width: 60%; overflow: hidden; text-overflow: ellipsis`, causing `"자율 승인"` to shrink into `"● 자율 ..."` while stealing width from the topic title.

Meanwhile, the interactive 26px icon-only toggle `button.wb-topic-rubber-stamp` (using existing SVG sprite symbols `#i-stamp` and `#i-stamp-pad` in `wswhiteboard/assets/sprite.svg:3-6` and `wsdashboard/assets/sprite.svg:52-55`) already lives inside the collapsible action tray `span.wb-tbar-actions`.

Per Owner directive on `wb-rubber-stamp-header-icon-261228` (`(10217)`, `(10218)`), remove the `"자율 ..."` text capsule completely and keep the single `button.wb-topic-rubber-stamp` button visible directly to the left of the right-side chevron (`button.wb-tbar-toggle`, `'‹'`) whenever active, smoothly shifting into its normal slot inside the action tray when the tray opens.

## Decisions

- **(10217)=a (Owner WB `(10217)=a` with Owner UX note) — Single non-hidden rubber-stamp button directly left of `'‹'` when active, smoothly shifting into its tray slot on open:**
  - Remove the display-only `span.wb-stamp-active` text capsule (`"자율 ..."`).
  - Keep `button.wb-topic-rubber-stamp` itself unhidden when pressed/active, positioned directly to the left of the right-side chevron (`button.wb-tbar-toggle`, `'‹'`) while the action tray is closed, and smoothly shifting into its normal position inside the action tray when opened.
  - *Rejected:* Keeping a separate display-only `span.wb-stamp-active` icon that hides or duplicates the tray toggle button; keeping any text capsule inside `.tlead`.

- **(10218)=a (Owner WB `(10218)=a`) — Direct single small ticket and `ready/` promotion without separate `/lead-mockup`, retaining the 3px left bar and 8% amber header tint:**
  - Implement directly via a single ticket promoted to `ready/` for execution via Home Main without an extra `/lead-mockup` round.
  - Preserve the existing 3px left amber bar and 8% amber header tint (`wswhiteboard/assets/page-items.css:101-109`).
  - *Rejected:* Option `b` (running `/lead-mockup` first); Option `c` (parking in `todo/` backlog).

- **(10310)=ok (Owner WB `(10219)=ok`, also under active rubber-stamp ON on `wb-rubber-stamp-header-icon-261228`) — Ticket placement, `T0` compatibility tier, and single-phase structure:**
  - Stem `261228-feat-wb-topic-header-rubber-stamp-icon`, standalone actionable `feat` ticket, single `Phase 1`.
  - **Compatibility tier: T0 vs `v0.57.1`:** Pure whiteboard/dashboard template, CSS, JS, and test update with zero wire-protocol, MCP tool, HTTP API, store, or config changes (no new Compat Ledger row required).

- **(10311)=ok (Owner WB `(10220)=ok`, also under active rubber-stamp ON on `wb-rubber-stamp-header-icon-261228`) — Single-button smooth-shift DOM/CSS/SSR mechanics, resting visibility predicate, standalone display, and hover-shift accidental-click guard:**
  - **Remove dead capsule hooks:** Remove `span.wb-stamp-active` from `page.tmpl:45`, its rules from `page-items.css:110-120`, and its attribute-skip predicate at `pill.js:228` plus the unguarded capsule dereference at `pill.js:264` (the latter would throw `TypeError` on a committed-state change after capsule removal).
  - **DOM order:** Move `button.wb-tbar-toggle` (`'‹'`) immediately after `span.wb-tbar-actions` in `page.tmpl:45` (yielding `[tray / resting stamp] [‹] [.board-hold-tag]`), keeping keyboard tab order identical to visual order and keeping `.board-hold-tag` cleanly to the right of `'‹'`.
  - **Container neutralization + animated sibling collapse:** Because `opacity`, `clip-path`, `transform`, and negative `margin-left` sit on `.wb-tbar-actions` (`page-sticky.css:98-104`), neutralize those container properties when closed and active (`.wb-tbar-actions:has(> .wb-topic-rubber-stamp:is([data-stamp-committed=on],[data-stamp-pending]):not([hidden]))`), and collapse inactive direct sibling buttons (`> button:not(.wb-topic-rubber-stamp)`) via animated width, min-width (`0`), margin/gap, and opacity — preserving smooth shift transitions, keyboard focusability, dynamic `.tpin`/`.d-max`/`.d-min` insertion (`cards-unit.js:21-30`), and `dashboard-board.css:132-138` `.d-min`/`[data-max]` display rules, while respecting `prefers-reduced-motion` (`page-sticky.css:147,155`).
  - **Resting visibility predicate:** Keep the single stamp button visible in the closed header whenever committed ON (`data-stamp-committed="on"`) **or** pending/staged (`[data-stamp-pending]`: `staged-on`, `staged-off`, `held-on`, `held-off`), so staging ON remains visibly pinned on the header before send.
  - **SSR & standalone/composer-less pages:** Render `button.wb-topic-rubber-stamp` unhidden and `disabled` in SSR whenever `.RubberStamp` is true (using `js.wb.stamp.active` as `title`/`aria-label`), while keeping off-state topics SSR `hidden` until composer registration. `dashboard-composer.js` removes `disabled` on registration and restores `disabled` when composer disconnects/becomes non-current. Keep `js.wb.stamp.active` in all 11 `internal/wsi18n/tables/*.json` locales.
  - **Hover-shift accidental-click guard (Trap D):** Keep the existing tray button order (`... .tnote-toggle -> .wb-topic-rubber-stamp -> .wb-topic-hold -> .wb-topic-close`) so Close remains at the far right edge and the stamp shifts smoothly left (~42px) into its normal slot on hover. Keep collapsed/opening sibling buttons `pointer-events: none` until the tray is open (alongside existing reversible staged Hold and guarded Close), preventing accidental clicks mid-shift; on touch devices (no hover media), tapping the resting stamp button fires the existing toggle behavior directly: committed ON with no pending state stages OFF, tapping a staged state cancels the staged action, and tapping a held state shows the existing held notice; none commits silently. This touch-clause clarification was confirmed by the Lead under active rubber-stamp ON (audit reply e11147).
  - *Rejected:* CSS `order` over DOM order for `button.wb-tbar-toggle`; `display: none` over animated width/min-width/margin/opacity sibling collapse (breaks smooth transition and `.d-min`/`[data-max]` rules); `data-stamp-committed="on"` alone over committed-or-pending resting visibility; leaving standalone/composer-less pages with only the 3px bar + tint over SSR `disabled` stamp visibility; reordering tray buttons to place stamp next to Close over keeping Close at far right with `pointer-events: none` guard during shift; overriding pending click/tap behavior to always stage OFF.

- **(10312) [technical] — Preserve stamp hidden/disabled differences in the hold-only patch path (auto-confirmed autonomous design finding):** Extend `holdAttrSkip` together with `adoptHolds`, and assert the stamp echo remains in place. Rejected: allowing SSR hidden/disabled differences to force section replacement and remount frames.
- **(10313) [technical] — Use the SSR active label for a disabled committed-ON fallback (auto-confirmed autonomous design finding):** When the composer is non-current or disconnected, use `js.wb.stamp.active` for title/aria-label and verify the lifecycle test. Rejected: advertising the unavailable disable action on a read-only button.
- **(10314) [technical] — Require affected hold/stamp checks green and no new whole-file failures against the supplied base (auto-confirmed autonomous design finding):** Compare the explicit whole-file `pill-hold.test.cjs` run with base `19c19e267e40b4770adf45af4711684fe83adfa0`; affected hold/stamp echo checks must pass and no new failures are permitted. Record unchanged unrelated failures for `261213-chore-wire-pure-node-dashboard-tests-into-verify`. Rejected: making this header change own unrelated existing fixture repairs.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- **Direct-child invariant:** Keep `button.wb-topic-rubber-stamp` a direct child of `.wb-tbar-actions` so `:has(> .wb-tbar-actions > [data-stamp-committed=on])` (`wswhiteboard/assets/page-items.css:103-109`) continues driving the 3px left amber bar and 8% header tint without regression.
- **Dynamic button compatibility:** Never set `display` in tray collapse/restore rules on `.d-min` / `.d-max` / `.tpin` (must respect `wsdashboard/assets/dashboard-board.css:132-138` `[data-max]` toggling and `cards-unit.js:21-30` dynamic insertion). Verify overview/gallery header clones (`wsdashboard/assets/overview-cards.js:206-250`) do not regress.
- **Browser test hygiene (`testing.md`):** Use condition-based waits (update opacity-only tray waits in `board-rubber-stamp.browser.cjs` and `board-topic-close-admission.browser.cjs` where container opacity is already 1 in active-closed state; audit the width-based (>30px) wait in `board-popup-composer.browser.cjs:128-132`); never run unfiltered `go test -tags browser ./...`.

## Prior Art

- Whiteboard template, CSS, and JS: `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:45`, `page-sticky.css:94-163`, `page-items.css:4-6,101-120`, `page.css:32-35,106-109,156-159`, `sprite.svg:3-6`, `pill.js:228,259-270`, `topic-close.js:5,10-48,194-225`.
- Dashboard integration & CSS: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.js:40-172`, `cards-unit.js:16-30`, `dashboard-board.css:8,66-72,132-138`, `dashboard-board-staging.js:497-500`, `overview-cards.js:206-250`, `sprite.svg:52-55`, `wsdashboard/css_collision_test.go:52`.
- Existing tests & golden: `internal/wswhiteboard/deps_render_test.go:34,59`, `topic_user_close_render_test.go:95-127`, `topic_header_hover_test.go:12-13`, `testdata/pill-hold.test.cjs:506-590`, `testdata/topic-header-hover.cjs:10-94`; `internal/wsdashboard/board_rubber_stamp_browser_test.go`, `testdata/board-rubber-stamp.browser.cjs:33-37,54-64,90`, `testdata/board-topic-close-admission.browser.cjs:34,48`, `testdata/board-popup-composer.browser.cjs:129-132`; `internal/mcp/dashboard_board_rubber_stamp_test.go`; `frontend/src/board-json/testdata/golden-steps.json`.

## Prior Decisions

- 261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions (2026-12-28, Decisions): "Subtle '자율 승인' tonal pill with a 1px inset ring and a small lit dot" — bearing: contradiction-candidate
- f211e9363262 (2026-12-28, commit): "Keep the button hidden until a matching composer registers" — bearing: contradiction-candidate
- b2802956c632 (2026-12-28, commit): "Keep committed approval owned by the whiteboard." — bearing: constrains

The confirmed (10217) and (10311) supersede 261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions: replace only the (9959) text capsule and the (9985)/Phase 2 composer-less hidden presentation with the single visible disabled committed-ON button. The confirmed (10311) also supersedes f211e9363262: composer-less committed ON is visible but disabled. Staging and delivery-time authority remain governed by the existing composer.

## Grounded Facts

- Relations: 261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions is .done, with Phase 1 and Phase 2 Results. The overlapping ready ticket 261213-chore-wire-pure-node-dashboard-tests-into-verify changes the Node runner and wrapper coverage; it is context, not a landing prerequisite. At this HEAD, `pill-hold.test.cjs` still needs its explicit Node command.
- Existing transitions animate clip-path, opacity and delayed transform, not width, flex-basis or margin-left (`agents-plugin-tool/internal/wswhiteboard/assets/page-sticky.css#L98-L109`). The smooth width/spacing shift in (10311) is new work.
- Existing `syncStampButtons` changes hidden/pending/title/aria-label but not disabled (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.js#L71-L90`). The existing composer lifecycle test expects committed-ON buttons hidden after a non-current board or disposal (`agents-plugin-tool/internal/wsdashboard/testdata/composer-note-chips.test.cjs#L156-L193`).
- Existing `holdAttrSkip` does not skip stamp hidden/disabled attributes, and `adoptHolds` updates only committed/pressed/label attributes (`agents-plugin-tool/internal/wswhiteboard/assets/pill.js#L224-L270`). `holdEcho` depends on `holdOnly(prev, n)` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js#L63-L69`); SSR hidden/disabled differences therefore need coverage when verifying the confirmed in-place patch contract.
- Existing pending clicks remove a staged action or show the held-action notice; only committed ON without pending state stages OFF on click (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.js#L97-L110`). This is the confirmed touch/resting-stamp behavior under (10311).
- `js.wb.stamp.active` exists in all 11 locale tables: de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant (`agents-plugin-tool/internal/wsi18n/tables/*.json#L7987`).
- The shared header byte oracle is `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl#L39`; `TestBoardJSONParityAndLegacyBytes` compares it with current rendering (`agents-plugin-tool/internal/wswhiteboard/board_json_test.go#L19-L33`, `#L100-L115`).
- `generate-package-assets.py` packages rsrc, skills and manifests into `internal/wspackage/generated`; it does not regenerate whiteboard assets (`agents-plugin-tool/scripts/generate-package-assets.py#L17-L27`, `#L244`). Retain it below as a package-generation check.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names page.tmpl, page-sticky.css, page-items.css, pill.js, dashboard-composer.js and their tests. |
| scope.surface | cross-module | Shared wswhiteboard header is consumed by wsdashboard composer and overview clones; assets/page.tmpl#L45, dashboard-composer.js#L71-L90, overview-cards.js#L206-L250. |
| scope.new_public_symbol | no | Phase 1 reuses button.wb-topic-rubber-stamp and existing i-stamp/i-stamp-pad; no new exported API is specified in (10310). |
| scope.new_type_contract | no | (10310) specifies no wire, API, store or config changes; existing committed and pending attributes are reused. |
| scope.test_surface | existing | deps_render_test.go, topic_user_close_render_test.go, board_json_test.go, topic_header_hover_browser_test.go and existing Node/browser suites. |
| complexity.reuse_points | confirmed | node-head template, holdOnly/adoptHolds, syncStampButtons, existing sprite symbols and existing test fixtures. |
| complexity.side_effect_risk | moderate | SSR hidden/disabled changes meet composer lifecycle and holdOnly patch preservation; pill.js#L224-L270, dashboard-board.js#L63-L69. |
| risk.correctness | moderate | Committed and staged/held state, closed/open tray geometry and pointer targets change together; dashboard-composer.js#L71-L110, page-sticky.css#L98-L155. |
| risk.fit | moderate | Shared headers receive dynamic pin/max/min buttons and inert overview clones; cards-unit.js#L21-L30, dashboard-board.css#L132-L138, overview-cards.js#L206-L250. |
| risk.test | moderate | Byte oracle, JSON golden, lifecycle expectations and opacity-based tray waits encode the current presentation; board_json_test.go#L19-L33, board_json_golden_test.go#L370-L399, composer-note-chips.test.cjs#L156-L193. |
| risk.security_or_contract | moderate | The visible control stages approval-related actions, with a confirmed accidental-click guard and disabled composer-less fallback; existing stageStamp checks current board/incarnation and never commits here, dashboard-composer.js#L97-L110. |

## Phases

### Phase 1: Replace `.wb-stamp-active` Capsule with Smooth-Shifting Single Rubber-Stamp Button

**Goals:**
1. **Template & live patch cleanup (`page.tmpl`, `pill.js`):**
   - Remove `span.wb-stamp-active` from `wswhiteboard/assets/page.tmpl:45`.
   - Update the shared header byte oracle in `wswhiteboard/testdata/board-json-legacy/page.tmpl:39` alongside the template, preserving `TestBoardJSONParityAndLegacyBytes`.
   - Move `button.wb-tbar-toggle` (`'‹'`) immediately after `span.wb-tbar-actions` in `page.tmpl:45`.
   - Render `button.wb-topic-rubber-stamp` unhidden and `disabled` in SSR when `.RubberStamp` is true (with `title`/`aria-label` from `js.wb.stamp.active`), while keeping off-state topics SSR `hidden` until composer registration.
   - Remove dead `.wb-stamp-active` references in `wswhiteboard/assets/pill.js:228,264` extend `holdAttrSkip` to skip stamp `hidden` and `disabled` differences in the hold-only comparison, and ensure `adoptHolds` keeps `button.wb-topic-rubber-stamp` visibility/disabled/committed state cleanly synced on in-place patches. Assert the existing stamp-echo case in `testdata/pill-hold.test.cjs:577` takes this path without replacing the section or remounting frames.
2. **Smooth-shift tray CSS & composer sync (`page-sticky.css`, `page-items.css`, `dashboard-composer.js`):**
   - Remove `.wb-stamp-active` pill CSS (`page-items.css:110-120`) while preserving `:has(> .wb-tbar-actions > [data-stamp-committed=on])` 3px left bar + 8% header tint (`:101-109`).
   - Update `page-sticky.css` so that when the tray is closed and `.wb-topic-rubber-stamp` is active (`[data-stamp-committed=on]` or `[data-stamp-pending]` and `:not([hidden])`), `.wb-tbar-actions` stays visible at the stamp button's width directly left of `'‹'`, inactive sibling buttons collapse smoothly via width/min-width/margin/opacity (zero collapsed gap bleed, `pointer-events: none` while collapsed, never touching `display` so `.d-min`/`[data-max]` keeps working), and opening the tray smoothly shifts the single stamp button into its normal slot between `.tnote-toggle` and `.wb-topic-hold` (respecting `prefers-reduced-motion`).
   - Update `wsdashboard/assets/dashboard-composer.js:71-90` so composer registration removes `disabled` on active topics (and unhides off-state topics as before), while non-current/disconnected composer falls back to `disabled` read-only visibility on committed-ON topics instead of hiding them, restoring the SSR `js.wb.stamp.active` title/aria-label for the disabled fallback. Assert that label in `composer-note-chips.test.cjs`.
   - Audit `wsdashboard/assets/overview-cards.js` header clones and `.board-hold-tag` / folded header padding so no layout breakage occurs.
3. **Tests, golden fixture, frontend build, and package-generation check:**
   - Update `wswhiteboard/deps_render_test.go`, `topic_user_close_render_test.go`, and `testdata/pill-hold.test.cjs` for removal of `.wb-stamp-active` and SSR active-button rendering.
   - Update `wsdashboard/testdata/composer-note-chips.test.cjs:156-193` lifecycle expectations for the confirmed visible disabled committed-ON fallback on non-current/disposed/hidden composer states.
   - Extend the Go fixture in `wswhiteboard/topic_header_hover_browser_test.go` to supply active committed-ON headers, and extend `wswhiteboard/testdata/topic-header-hover.cjs` with an active rubber-stamp case verifying closed-state resting geometry (stamp visible directly left of `'‹'`, collapsed siblings at 0 width / non-interactive) and open-state shift geometry (all buttons visible in order `... note -> stamp -> hold -> close`, toggle collapsed to 0 width).
   - Update `wsdashboard/testdata/board-rubber-stamp.browser.cjs` (and sibling-level tray-open waits in `board-topic-close-admission.browser.cjs` / `board-popup-composer.browser.cjs` if affected) to verify the single resting stamp icon directly left of `'‹'`, smooth shift on tray open, and zero text capsule.
   - In the same browser suites, check resting visibility for staged-on, staged-off, held-on and held-off; emulate touch/no-hover to check committed-ON/no-pending tap stages OFF, staged tap cancels and held tap shows the notice, without immediate committed-state mutation; emulate reduced motion to check resting/open geometry without animated transitions.
   - Regenerate `frontend/src/board-json/testdata/golden-steps.json` with `WS_UPDATE_BOARD_JSON_GOLDEN=1 go test -count=1 ./internal/wsdashboard -run '^TestBoardJSONGoldenParity$'` from `agents-plugin-tool/`, then run `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `python3 scripts/generate-package-assets.py`.

**Verification:**
- From the repository root: `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify`, and `python3 agents-plugin-tool/scripts/generate-package-assets.py` pass with clean generated diffs.
- All commands below run from `agents-plugin-tool/`.
- Targeted Go tests pass: `go test -count=1 ./internal/wswhiteboard ./internal/wsi18n`, `go test -count=1 ./internal/wsdashboard -run '^Test(CSSClassesDoNotCollideAcrossModules|Board|HTTPAuth)'`, and `go test -count=1 ./internal/mcp -run '^TestDashboardBoardRubberStamp'`.
- Targeted Playwright browser tests pass (with `NODE_PATH`, `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`, `WS_REQUIRE_FRONTEND_BUILD=1`): `go test -tags browser -count=1 ./internal/wsdashboard -run '^Test(BoardRubberStamp|BoardTopicCloseAdmission|BoardPopupComposer)'` and `go test -tags browser -count=1 ./internal/wswhiteboard -run '^TestTopicHeaderHoverBrowser$'`. The latter Go wrapper supplies the fixture and script arguments required by `topic-header-hover.cjs`.
- Run `node --test internal/wswhiteboard/testdata/pill-hold.test.cjs` explicitly; the current Node runner does not include it. Compare its whole-file outcome with base `19c19e267e40b4770adf45af4711684fe83adfa0`: affected hold/stamp checks must pass and no new failures are allowed; record unchanged unrelated fixture failures for `261213-chore-wire-pure-node-dashboard-tests-into-verify`. Require `node --test --test-name-pattern='^(holdOnly|stamp echoes)' internal/wswhiteboard/testdata/pill-hold.test.cjs` to pass.
- The named browser suites cover committed, staged and held resting visibility, touch behavior and reduced-motion geometry as listed in Goal 3.

### Result (dc84b256a3) - 2026-12-28

The header now uses one stamp button between Note and Hold. Committed and pending states remain beside the chevron at rest. Close stays last in the tray. The title regains the capsule space. The 3px bar and 8% tint still follow committed state alone.

- Reused the tray selector and animated sibling widths, gap and chevron width. The shift measures 42px at full width. A rendered sibling only accepts pointer input after the shift. Keyboard-visible focus keeps touch focus from moving the stamp before click. Reduced motion skips transitions.
- SSR and disconnected composers expose committed ON as a disabled button with the active label. In-place echoes keep the live button, frames and pending pose. The inert overview header clone retains the same direct children. The hold tag still appends after the chevron and folded padding is unchanged.
- Updated the legacy template and regenerated board JSON after the final CSS revision. A reopened popup waits for fresh microphone eligibility before measuring indent.
- Frontend build produced 107 bundles with two size notices. Package generation and check passed. Frontend verify passed with 5,692 frontend tests, Node groups of 2,853 and 58 passes plus one TAP pass, three Chromium-only skips and zero warnings. Source and JS wait guards passed. Explicit pill-hold passed 17/17 on the unchanged base and candidate, including 2/2 filtered. The composer lifecycle fixture passed.
- Whiteboard and localization passed 1,270 tests with six historical or fixture skips. Dashboard Go selection passed 132 tests, MCP passed four and static guards passed three. All four requested headless browser tests passed without skips, including live and standalone popup checks. Darwin arm64, Linux amd64 and Windows amd64 vet passed. The remote SSH transport issued one key exchange warning per invocation. The remote job without Node was superseded by local verification. No added wait baselines or additional CSS :has() occurrences.
- Compared light and dark captures against the v3 stamp mockup. Retained icon states match. The capsule is intentionally absent under (10217). Used isolated fixtures with live-source off.

#### Edition (a3a1e56340) - 2026-12-28

Merged develop at 0555ed92de before review. Kept the migrated Node assertions for strip visibility and the stamp lifecycle checks. The composer refreshes chip visibility independently of the stamp button. The popup fixture now waits for voice eligibility on every live open after a late initial state interrupted simulated recording before Escape.

- Local build produced 107 bundles. Both esbuild notices concern unchanged inputs for gallery-scenery.mjs (1.9 MB) and remote-chat.mjs (1.1 MB). The sole frontend change is the board JSON test golden.
- Frontend verify passed with 5,698 frontend passes and 5,540 dashboard plus 322 whiteboard passes, including the composer and pill-hold suites. Six optional browser cases skipped in this Node lane. The nine frontend contract checks passed again after the fixture adjustment.
- Local Go tests passed with 1,265 whiteboard and localization passes, six historical or fixture skips, 132 selected dashboard passes and nine MCP and static guard passes. All four requested headless browser tests passed without skips, including the isolated popup rerun for live and standalone.
