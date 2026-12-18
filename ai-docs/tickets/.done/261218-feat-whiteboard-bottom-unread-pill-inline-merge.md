---
title: 화이트보드 하단 새 항목 알약 1줄 통합 및 보드 전용 문구 교체
blocked-by:
  - 261216-feat-whiteboard-realtime-inplace-update-and-motion
related:
  261216-feat-whiteboard-realtime-inplace-update-and-motion: follow-up layout and copy refinement for bottom unread pill
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3db3b58421c92502
sage-review-completeness-reviewed: 3db3b58421c92502
completed: 2026-12-18
---

# Merge Bottom Unread-Arrival Pill into a Single Row and Replace Reused Copy

## Background

The whiteboard's bottom unread-arrival control currently renders as a separate `.oq-unread` button and reuses the alarm-history i18n key `js.alerthist.unread_pill`. When a below-fold question is present, `agents-plugin-tool/internal/wswhiteboard/assets/page-sticky.css#L9-L11` keeps the 28px question `.oq-pill` at `bottom: 0` and moves only the sibling unread button to `bottom: 34px`, producing a 62px two-row stack. This follow-up refines the layout and wording on top of the landed realtime in-place update and motion work (`261216-feat-whiteboard-realtime-inplace-update-and-motion`).

Approved visual reference: `ai-docs/assets/mockups/261218/whiteboard-unread-pill/index.html` (Option A, commit `c11515b114d8`).

## Decisions

- **(5027)=a (Owner confirmed 2026-12-16):** While reading history, hold viewport drift <= 1px, show an unread-arrival indicator without stealing scroll, and smooth-follow only at the live tail.
- **(5856)=a (Owner confirmed 2026-12-18):** Preview layout and wording alternatives in an interactive HTML mockup (`ai-docs/assets/mockups/261218/whiteboard-unread-pill/index.html`) before implementation.
- **(5857)=a (Owner confirmed 2026-12-18):** Adopt **Option A — Unified 1-row bottom capsule**: integrate the new-arrival click segment into the existing 28px bottom `.oq-pill` (`[ ↓ 새 항목 N | 미결 · 보류 · ... ]`, separated by a subtle divider and primary-tinted segment wash, mirroring the top capsule's 1-row `보드 업데이트` integration); collapse cleanly to `[ ↓ 새 항목 N ]` when no below-fold questions are present, and remove the old 2-story vertical stacking offset (`.oq-pill:not([hidden]) + .oq-unread { bottom: 34px; }`).
  - Rejected: Option B (bottom-right corner dock), Option C (1-row side-by-side separate pills), and removing the unread capsule altogether.
- **(5858)=a (Owner confirmed 2026-12-18):** Replace the reused alarm-history i18n key (`js.alerthist.unread_pill`, Korean `'{0} 미확인'`) with a dedicated whiteboard i18n label: Korean **`새 항목 {0}`** (rendered with leading arrow `↓ 새 항목 N`), leaving `js.alerthist.unread_pill` untouched for alarm history.
  - Rejected: `↓ 새 업데이트 N`, `↓ 새 소식 N`, and minimal `↓ N`.

- **(5863) [announced]:** Record the landed realtime predecessor as `blocked-by:` as well as `related:`. Ticket Conventions (Epic Tickets) and promotion dependency closure require hard implementation prerequisites to be gated; a soft link alone cannot protect dispatch. The predecessor is already `.done/`.
- **(5864) [technical]:** Use `js.pill.unread_arrivals` for the dedicated label in all 11 locale tables, following the existing `js.pill.*` namespace (`pill.js:574-591`). Rejected: a new parallel board namespace or reuse of the alarm-history key; these obscure capsule ownership or violate (5858). Korean remains `새 항목 {0}` with the arrow rendered by the control.
- **(5865) [technical]:** Confirm T0 for the specified change. `pill.js:656-669` reads browser-local unread state and a localized string; `wsi18n/i18n.go:31-35,72-125` embeds and loads locale maps per binary. Old binaries retain their own assets/tables, new binaries render the additive key, and neither writes a new shared record. Reopening either version uses unchanged canonical data, with no recovery or migration needed. Rejected: T1–T3 classification, since no unknown shared value or old-version boundary is introduced. Stop and re-grade if implementation needs a wire/store/config change.

- **(5873) [technical]:** Translate `js.pill.unread_arrivals` in each locale to the confirmed meaning “new items {0}”; retain exactly one `{0}` placeholder and render the arrow separately. Verify all 11 keys and placeholders, and inspect translations for semantic consistency with Korean. Rejected: placeholder or copied Korean fallback values for other locales; these do not supply the requested dedicated localized label.
- **(5874) [technical]:** Extend `TestBoardJSONAnchorBrowser` assertions to exercise overview mode and reduced-motion presentation after the capsule merge. Rejected: relying only on CSS inspection, because the shared capsule DOM and CSS can regress visibility or animation behavior.

## Constraints

- **Compatibility tier T0:** Pure UI DOM/CSS and an additive `wsi18n` key; no wire, store, API, or config schema changes. `js.alerthist.unread_pill` is preserved intact for alarm history in `agents-plugin-tool/internal/wsi18n/supplemental/alert_history.json` and all call sites outside the whiteboard. See confirmed decision (5865).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Applicable manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/testing.md`
- **Implementation search targets (symbols/queries, not fragile line numbers):**
  - `agents-plugin-tool/internal/wswhiteboard/assets/pill.js`: search for `.oq-unread`, `showUnread`, `clearUnread`, `wrapper("bot")`, `.oq-pill`, `.oq-updates`, `KINDS`, `segLabel`, `click("bot")`, `st.tail`, and `js.alerthist.unread_pill`.
  - `agents-plugin-tool/internal/wswhiteboard/assets/page-sticky.css`: search for `.oq-wrap.wb-oq-bot`, `.oq-pill`, `.oq-unread`, and `.oq-pill:not([hidden]) + .oq-unread`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js`: search for `showUnread`, `goToTail`, `window.wbPill.tail`, and `pill.showUnread`.
  - `agents-plugin-tool/internal/wsi18n/`: search for `js.alerthist.unread_pill`; add the dedicated `js.pill.unread_arrivals` key to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`: `de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`.
  - Existing bottom-unread coverage to update: `agents-plugin-tool/internal/wsdashboard/testdata/board-json-anchor.browser.cjs` (search `.wb-oq-bot button.oq-unread`, `bottom.unread`, `bottom.label`), driven by `agents-plugin-tool/internal/wsdashboard/board_json_rich_browser_test.go` (`TestBoardJSONAnchorBrowser`).
  - Existing adjacent top-capsule regression: `agents-plugin-tool/internal/wsdashboard/board_hold_pill_browser_test.go` (`TestBoardHoldPillBrowser`) runs `testdata/board-hold-pill.browser.cjs` and checks the top `.oq-pill` / `.oq-updates`; it does not currently cover the bottom unread control.
- **Click and interaction invariants:**
  - Clicking the new-arrival segment invokes `st.tail()` and resets unread to `0`.
  - Clicking the `미결` / `보류` / `응답` / `노트` segments preserves existing below-fold question jump behavior.
  - When `unread === 0`, the bottom capsule matches prior question-only behavior.
  - When no below-fold questions exist and `unread > 0`, the bottom capsule shows only the new-arrival segment at 28px height.
  - Overview mode (`:root[data-overview]`) and reduced-motion behavior (`prefers-reduced-motion: reduce`, paused animation) are preserved.
- **Visual reference check:** Verification must include a side-by-side comparison of a result capture against `ai-docs/assets/mockups/261218/whiteboard-unread-pill/index.html` (Option A).
- **Verification boundary (fast-verification-first):**
  - `node frontend/build.mjs --install` when dependency/install state needs refresh.
  - `npm run --prefix frontend verify`.
  - `scripts/generate-package-assets.py` (or the repository's `generate-package-assets.py` invocation) when generated package assets are affected.
  - `go test ./internal/wsi18n/... ./internal/frontendcontract/...`.
  - Targeted browser coverage: run `TestBoardJSONAnchorBrowser` for single-row 28px geometry with both below-fold questions and unread arrivals visible, click-to-tail reset, and question-segment clicks; retain `TestBoardHoldPillBrowser` as the adjacent top-capsule regression when shared pill code changes.
  - In `TestBoardJSONAnchorBrowser`, add explicit overview-mode and reduced-motion probes: toggle `:root[data-overview]` and verify the capsule remains suppressed, then exit overview and verify normal visibility returns; emulate `prefers-reduced-motion: reduce` and verify readable, clickable capsule segments without motion while preserving existing paused-animation behavior. Use condition-based waits and inherited harness budgets.
  - Verify all 11 `js.pill.unread_arrivals` translations convey “new items {0}”, contain exactly one `{0}`, and keep the rendered arrow separate; inspect per-locale values and run the named `wsi18n` checks.
  - Full unfiltered browser suites are omitted per project policy; record that omission in the Phase Result.

## Prior Art

- Top capsule single-row `보드 업데이트` integration in `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` (`.oq-pill` containing `.oq-updates` alongside `.oq-seg` buttons).
- Bottom question capsule segments (`KINDS`: open, held, answered, noted) and jump targeting in `pill.js`.
- Scroll owner/unread publication via `showUnread`, `window.wbPill.tail`, and `goToTail` in `dashboard-board-gesture.js`.

## Prior Decisions

- c11515b114 (2026-12-18, commit): "Owner approved (5027)=a and (5856)=a for an interactive HTML mockup comparing bottom placement and Korean wording before implementation." — bearing: supports
- a32c6bb969 (2026-12-18, commit): "Ticket 261216-feat-whiteboard-realtime-inplace-update-and-motion closed to .done/." — bearing: supports
- f90c8426f1 (2026-12-17, commit): "Use a scalar unread count and the existing zero-height sticky wrapper to avoid retaining changed cards or disturbing layout." — bearing: constrains
- 19f8e848e0 (2026-11-15, commit): "Follow the accepted one-capsule mockup and restored Board updates N text rather than resurrecting a standalone badge; preserve existing open/answered/noted navigation and idle-at-home visibility." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/assets/pill.js, agents-plugin-tool/internal/wswhiteboard/assets/page-sticky.css, agents-plugin-tool/internal/wsi18n/tables/, agents-plugin-tool/internal/wsdashboard/testdata/board-json-anchor.browser.cjs |
| scope.surface | cross-module | Whiteboard DOM/CSS, dashboard scroll bridge, and 11 wsi18n locale tables |
| scope.new_public_symbol | no | Existing window.wbPill bridge and internal DOM/CSS only |
| scope.new_type_contract | no | No signature or persisted type changes named |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/board-json-anchor.browser.cjs and TestBoardJSONAnchorBrowser |
| complexity.reuse_points | confirmed | Existing .oq-pill segments, .oq-updates integration pattern, window.wbPill.tail, and 11 locale tables |
| complexity.side_effect_risk | moderate | Shared sticky capsule geometry feeds the board scroll owner and question navigation |
| risk.correctness | moderate | Integrated visibility and tail reset must preserve unread count and below-fold targeting |
| risk.fit | moderate | The unified row must follow the approved mockup and existing one-capsule pattern |
| risk.test | high | Chromium geometry, click routing, overview, and reduced-motion behavior need targeted evidence |
| risk.security_or_contract | moderate | The additive locale-key change must preserve the alarm-history key and T0 boundary |

## Phases

### Phase 1: Unified 1-row Bottom Unread Segment and Dedicated Board Copy

Implement Option A from the approved mockup: merge the unread-arrival control into the existing bottom `.oq-pill` as a 28px single-row capsule, visually separated by a subtle divider and primary-tinted segment wash, with the existing below-fold question segments following it. Remove the separate `.oq-unread` floating button and the `.oq-pill:not([hidden]) + .oq-unread { bottom: 34px; }` stacking offset. Preserve all click/interaction invariants, overview mode, and reduced-motion behavior listed under Constraints.

Replace the whiteboard's use of `js.alerthist.unread_pill` with the dedicated `js.pill.unread_arrivals` i18n key added to all 11 `internal/wsi18n/tables/*.json` locale tables; the Korean label is `새 항목 {0}`, rendered as `↓ 새 항목 N`. Leave `js.alerthist.unread_pill` and its alarm-history usage untouched.

Update existing tests referenced under Constraints and add targeted browser assertions for the unified capsule geometry, interactions, overview suppression/restoration, and reduced-motion presentation. Verify all 11 dedicated locale values and placeholders per (5873). Run the fast-verification boundary under Constraints, capture the result for side-by-side comparison with `ai-docs/assets/mockups/261218/whiteboard-unread-pill/index.html`, and record verification evidence plus the omitted full-browser-suite note in the Phase Result.

### Result (bf944a023f) - 2026-12-18

Merged the bottom unread-arrival control into the single 28px bottom `.oq-pill` per Option A: the integrated `.oq-unread` button (separate `.oq-unread-arr` arrow and `.oq-unread-label`), the `.oq-div` divider when below-fold questions coexist, and the existing question arrow/segments now share one row. Removed the floating `.wb-oq-bot > .oq-unread` sibling and the 34px stacking offset. `syncUnread()` keeps arrival visibility, divider visibility, and the question-arrow yield in sync; `show()` includes unread state in the capsule hide/shape keys. Added `js.pill.unread_arrivals` to all 11 locale tables with exactly one `{0}` placeholder (`새 항목 {0}` in ko, `new items {0}` in en, and semantically matched translations in de/es/fr/it/ja/pt-BR/ru/zh-Hans/zh-Hant); `js.alerthist.unread_pill` and alarm history remain intact.

- Verification from `agents-plugin-tool/` exited 0: `go test ./internal/wsi18n -count=1`; `go test ./internal/frontendcontract -count=1` (including `TestJSTestwaitRatchet` and pill.js allowlist discipline); `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' -count=1`; `go test ./internal/wswhiteboard -run 'Pill' -count=1`; `node testdata/pill-layout.test.cjs`; `npm run --prefix frontend verify` (typecheck, node suites, source contract). All passed.
- Targeted Chromium coverage passed with the durable Playwright environment: `go test -tags browser ./internal/wsdashboard -run '^TestBoardJSONAnchorBrowser$' -count=1` (16.13s) and `TestBoardHoldPillBrowser` (93.27s, all 9 viewport/theme/motion/document configs). The anchor test now asserts single-row 28px geometry with unread + below-fold open/held questions, separate arrow/label gap, 1x14 divider, no floating sibling, click-to-tail reset, question-segment jumps, `:root[data-overview]` suppression/restoration, and `prefers-reduced-motion: reduce` readability/zero motion.
- Visual comparison: compared `board-bottom-capsule-pill.png` vs `mockup-option-a-pill.png` from Option A `ai-docs/assets/mockups/261218/whiteboard-unread-pill/index.html`: match (28px capsule, 22px segments, primary-tinted arrival wash, 4px arrow/label gap, 1x14 divider, amber open and muted held segments). Captures are in `/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/cardiacboundlessdiametergoldmine/shots-261218/`.
- Omitted: full unfiltered browser suites per project policy (documented verification boundary); targeted Playwright tests above cover the changed capsule. `pill-hold.test.cjs` has an unrelated pre-existing in-card find failure and was not used as a gate.
- R1 clearance (2026-12-18): lead independent 4-lens uncapped `:large` full-branch review over `55908c66272bd0163dddc8d766e78a8876d5b2b8..441309053852eb53d39ee94f4b7f7574fb0610b4` cleared at `441309053852` with 0 Critical / 0 Important (Correctness/Fit/Performance clean), 2 non-blocking Test Minors T-01 and T-02, and baseline-only B-01 `pill-hold.test.cjs:974` confirmed pre-existing. Consolidated findings: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/874c71dd-01-findings.md`.
