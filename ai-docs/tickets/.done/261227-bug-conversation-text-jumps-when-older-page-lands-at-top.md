---
title: "대화 맨 위에서 이전 대화를 불러오면 글이 한 번 튀는 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: repairs the mid-page case of the same test, which reports a move that the text does not make
  261227-research-browser-red-leftovers: the shard where the question came up
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 85b088f5aa19d2f9
sage-review-design-reviewed: 85b088f5aa19d2f9
promoted: 2026-12-27
completed: 2026-12-27
---

# At the top of the conversation, the text jumps when the older page lands

## Background

The conversation scroll code is frozen by the Owner decision (2038)=a until a real reproduction
exists. This ticket records one. It was measured on 2026-12-26 at `f5ade41063` in a headless
browser, three runs with identical numbers
(`ai-docs/ref/261227-browser-red-diagnosis-shard2.md`, section "Settling runs", run 1).

What a reader sees: scroll to the very top and wait. The older messages load above, and the text
on the screen moves up by 50.9 px (about two lines) one frame later. It does not move back.

| Case | Text before | Text after | Moves |
|---|---|---|---|
| At the top, older page ends on the same day | 69.9 px | 19 px | yes, 50.9 px |
| At the top, older page ends on another day | 69.9 px | 70 px | no |
| 56 px below the top, same day | 13.9 px | 13.8 px | no |

Cause, read from the code and consistent with the numbers: the oldest loaded message carries the
date line inside its own box (`a4f8cf6afe`, 2026-12-20; `.conv-date-sep` inserted as first row
child at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation-dates.js:88`).
When an older page of the same day lands, the date line moves to the new oldest message, so the
box loses 51 px at its top. In the middle of the page the code holds the text
(`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation-dates.js:125-131`
`convoReadingAnchorFlow`,
`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation-residency.js:211-223`
`convoResidencyRead` compensation). At `scrollTop` 0 the first message starts 17 px below the edge
of the pane. The settling-run trace shows `scrollTop` has already moved `0 -> 9155` before the
`+51` step, so when `convoResidencyRead` runs (`:95-100,222`), `top > 0` already holds and
`convoDateAnchor` (`dashboard-conversation-dates.js:132-141`) likely picks a newly prepended row
in the 17 px gap above the pre-landing first visible row rather than that pre-landing row itself
(relaxing the `top > 0` guard alone therefore does not fix the jump; the pre-landing first visible
row must be carried from landing, e.g. `captureAnchor` at `dashboard-conv-navigation.js:113`, or
re-derived for the later pass). Not yet traced at runtime: which exact code path writes the last
`+51 px` to `scrollTop`.

Not known: whether this is the jump that led to (2038). It is one real jump, not a proof that it
is the only one.

`TestConvOlderScrollBrowser` (`agents-plugin-tool/internal/wsdashboard/conv_older_scroll_browser_test.go:24-51`,
driver `agents-plugin-tool/internal/wsdashboard/testdata/conv-older-scroll.browser.cjs:34-47,131-145`)
misses it: its `at-top` case passes because `textOffOf` is only used when `before.st > 0`, so at
`scrollTop` 0 it compares the box edge (`offOf`) and not the text.

## Decisions

- (8684) (Owner WB `(9584)=a`, 2026-12-27 09:35 KST): Repair only this 50.9 px top-jump case despite the `(2038)=a` scroll-code freeze. The scroll code changes only where the fixed point is chosen at the top of the pane.
  Rejected: `b` (keep the code frozen and only record the case).

- (8685) (Owner Main `(8685)`, WB `(9669)=ok`, confirmed 2026-12-27 10:36 KST): When the pane stands at the top, take the first message that was visible before the landing as the fixed point and hold its text, over giving the date line a row of its own. Rejected: giving the date line a row of its own, because it changes the row structure that folding, search, and page cuts read.

- T0. The fixed point changes only in the dashboard. No stored data, MCP or wire format changes.

## Constraints

- Conversation scroll code remains frozen by `(2038)=a` except for the scoped top-of-pane fixed-point repair approved under `(8684)=a`.
- The middle of the page keeps its behavior; it is correct today.
- Compatibility tier T0: internal dashboard conversation scroll/date JS only; no MCP, wire, or persisted-store changes.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 1126896337 (2026-12-27, commit): "Conv older scroll: a4f8cf6afe / 42a85c4aca keep the text still while the date line leaves the oldest row box. Text offset is compared only when before.st > 0; at scrollTop 0 the box-edge probe is unchanged." — bearing: supports
- 261224-refactor-split-dashboard-conv-and-stream-assets (2026-12-24, commit): "Governing contract: verbatim split of dashboard-conversation.js, dashboard-stream.js, and dashboard-conv-motion.js into 11 classic-JS fragments (< 35,840 B each, LF endings, zero new IIFE wrappers)" — bearing: constrains
- 45c02c76ad (2026-11-29, commit): "Root cause from trace 261129-1735.json: prepending older conversation history could replace the top anchor/summary row or cross a whiteboard-only cluster boundary with >32 hidden siblings" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation-dates.js, dashboard-conversation-residency.js, conv_older_scroll_browser_test.go, testdata/conv-older-scroll.browser.cjs |
| scope.surface | internal | internal dashboard conversation date/residency scroll anchor helpers (convoDateAnchor, convoReadingAnchorFlow, convoResidencyRead); no public API |
| scope.new_public_symbol | no | none; edits existing internal classic-JS conversation helpers and browser test |
| scope.new_type_contract | no | none; no wire, schema, or type contract changes |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/conv_older_scroll_browser_test.go and testdata/conv-older-scroll.browser.cjs |
| complexity.reuse_points | confirmed | reuses convoReadingAnchorFlow (dashboard-conversation-dates.js:125-131), convoDateAnchor (:132-141), and textOffOf (conv-older-scroll.browser.cjs:34-47) |
| complexity.side_effect_risk | moderate | edits frozen conversation scroll anchoring under (8684)=a exception; must preserve mid-page, momentum, and multi-page scroll stability |
| risk.correctness | moderate | writer of the +51 px post-landing scrollTop write is not yet traced; must hold text within 1 px across same-day, other-day, wheel, and phone cases |
| risk.fit | low | bounded to top-of-pane fixed-point selection in existing classic-JS fragments under 35,840 B cap |
| risk.test | moderate | requires headless Chromium Playwright run of TestConvOlderScrollBrowser covering day boundary, consecutive pages, wheel movement, and phone viewport |
| risk.security_or_contract | low | T0 internal UI scroll calculation only; no auth, network, MCP, or persisted-store changes |

## Phases

### Phase 1: Hold the text at the top of the pane

- First update the `at-top` case of `TestConvOlderScrollBrowser`
  (`agents-plugin-tool/internal/wsdashboard/testdata/conv-older-scroll.browser.cjs:30,44,131-145`)
  to measure the text below `.conv-date-sep` (`textOffOf`) without coarse rounding and with a
  `<= 1 px` bound (replacing the current `Math.round` / `<= 2` box-edge check at `st === 0`),
  reproduce the ~51 px failure, and record the exact code path that writes the last `+51 px` in
  `### Result`.
- Repair per confirmed `(8685)` within the `(8684)=a` exception (carrying or re-deriving the
  pre-landing first visible row into the post-landing compensation pass).
- Verification:
  - Existing `TestConvOlderScrollBrowser` covers same-day two-page `near-top` and `at-top`
    (after tightening `at-top` to `textOffOf` within `1 px`). Add new test coverage in
    `conv_older_scroll_browser_test.go` / `conv-older-scroll.browser.cjs` for: an older page
    ending on another day, a page landing while the reader is still wheeling (without waiting for
    quiescence before release, excluding the wheel's own scroll delta from the `<= 1 px` bound),
    and a phone-size pane. The mid-page (`near-top`) case stays as it is.
  - Run all three browser tests that share `conv-older-scroll.browser.cjs`:
    `go test -tags browser -count=1 ./internal/wsdashboard -run '^TestConvOlderScroll(Browser|TurnsBrowser|WhiteboardOnlyBrowser)$'`,
    plus `TestScriptLineStartMetadata` (`./internal/wsdashboard`) and
    `npm run --prefix agents-plugin-tool/frontend verify`.

### Result (6fe5a0554c) - 2026-12-27

- A temporary setter trace in headless Chromium on `1ac8ff7f5e` caught the same-day text moving
  from 69.9375 to 19.03125 px while the rounded row top stayed at 17. In `fetchHistoryPage`,
  `restoreAnchor` → `compensate` → `applyPlan` first moved scrollTop from 0 to 9155 with the
  date still present. After date removal, `ResizeObserver.onResize` → `compensateNow(false)`
  → `compensatePlan` → `applyPlan` wrote 9205.9375 (rounded to 9206) at
  `dashboard-convo-scroll-core.js:123`. A second trace after anchoring resize alone caught
  `convoResidencyRead`'s scheduled post-layout write at base
  `dashboard-conversation-residency.js:222` adding the same 51 px. A prepended row could
  occupy the gap above the original first row.
- The fix applies while the oldest date extends below the top of the pane in
  reading mode on ordinary older-page loads. The unchanged near-top wheel sequence reached
  5 px on cycle two after fixing cycle one. A base overlay at 5 px confirmed the same jump
  (65 to 14 px). Capture now holds the first stable body element below the date and carries the
  row key through the residency date write, including any intervening queued capture.
  Mid-page selection after the date scrolls out, residency fetches and other swaps keep the
  original path. T0 internal UI only.
- Headless Chromium passed all three `TestConvOlderScroll*` suites (12 subtests, zero skips).
  Two at-top loads moved 69.9375 to 70.03125 and 69.84375 px respectively. The near-top
  gesture landed at 0 (69.9375 to 70.03125) and 5 (64.9375 to 64.84375). The date-edge
  control landed at 45 (24.9375 to 25.03125, date bottom +8.9375) and 60
  (9.9375 to 9.84375, date bottom −6.0625). Each drift was 0.09375 px.
  Other-day, wheel after subtracting input, 390×844 phone, turns and whiteboard-only also
  stayed within 1 px.
- The first correctness review found three more shapes in the same date-visible path.
  In Chromium on `acf45c50b3`, a hidden keyed marker left the text 51.09375 px higher,
  unwrapping a card lost 50.90625 px, and a same-topic join hid a bar and lost 39.875 px.
  The repair skips hidden leading rows and holds a child that survives unwrapping or a
  change to the topic padding. The three cases now drift 0.09375, 0.09375 and 0.125 px
  respectively. The whiteboard join logic is unchanged.
- Build and package parity passed. Two existing esbuild size warnings concerned gallery-scenery
  and remote-chat. The four fragments were ≤24,992 bytes, CR=0. Typecheck, test:node
  (2,756 passed, 3 optional skips), full frontendcontract including TestJSTestwaitRatchet
  (no baseline additions), TestScriptLineStartMetadata, TestCSSClassesDoNotCollideAcrossModules
  and TestConvDateSeparatorDashboardScriptOrderAndAssets passed. `npm run --prefix
  agents-plugin-tool/frontend verify` stopped at 5,580 passed, 3 skipped and 2 failed.
  The unchanged VM at `capture-recovery.test.ts:327` omits `draftUseActive` used by
  `dashboard-drafts-recovery.js:285`. Both inputs match base and the lead assigned a
  separate repair. Remaining gates ran independently.
- Full review covered `1ac8ff7f5e..acf45c50b3`. Round 2 correctness closed all three
  Important findings on `acf45c50b3..6fe5a0554c`. The wheel test verifies net movement
  without forcing the queued capture to run during the date write. The card case covers
  the wrapper path shared with permission denials.
