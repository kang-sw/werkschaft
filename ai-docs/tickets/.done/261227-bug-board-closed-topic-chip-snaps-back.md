---
title: "칩으로 닫힌 토픽의 글로 이동하면 곧바로 이전 토픽으로 되돌아감"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed this red; its allow-list needs this stem until the fix lands
  261209-feat-wb-reply-panel-pairing: introduced quiet cross-topic boardJump routing for .wb-rechip clicks
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ac4071400bcd0f64
sage-review-completeness-reviewed: ac4071400bcd0f64
promoted: 2026-12-27
completed: 2026-12-27
---

# A chip into a later closed page snaps back to the old topic

## Background

A click on a reply chip that points into a closed topic beyond the first page of
closed topics flashes the target, and then the board is on the old topic again.
The target is not shown.

`TestBoardClosedPageChipBrowser`
(`agents-plugin-tool/internal/wsdashboard/board_closed_chip_browser_test.go:19-23,74-79`)
fails on both hosts because of this (`testdata/board-closed-chip.browser.cjs:63-71`
passes `waitForFunction(() => window.__closedChipArrival)`, while `:73-84` times out at
`panel.waitFor({ state: 'visible' })`; final assertion at `:85-95`). In the logged state
from the prior run (`WsBoardAnchor.key()` diagnostic at `:81`), the anchor key is the
source topic (`t:source`), the target entry (`'#' + ids.entry` at `:62`, logged as `#e1`
at runtime) is absent, and the destination is virtualized outside the window.

Verified against HEAD `5cc18185d409` (initial diagnosis in
`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`, Part A; all assets below are
hand-written classic JS with no TS source under `agents-plugin-tool/frontend/`):

- Chip click entry: `agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js:240-258`
  (`chipJump` delegates `.wb-rechip` clicks to `window.wbBoardJump(id, { quiet: true })`).
- Navigation & reveal: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js:23-120`
  (`boardJump` opens `BoardViewport.beginUpdate("board-jump")` at `:40-41`, calls
  `window.wbHistory.loadTarget(...)` at `:50-54` defined in
  `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js:57-121` where
  `loadTarget` -> `landTarget` -> `navigate` already calls `anchor.select(card, { smooth: false })`,
  runs local `reveal` at `:86-117` before `WsCards.revealTopic` at `:113-117`, and commits
  the batch in `finally` at `:119-120`).
- Viewport controller & anchor: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture-frame.js`
  (`publish` `:159`, `select` `:192-223`, `beginUpdate`/`commitUpdate` `:322-372`),
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js`, and
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-anchor.js:269-281,290-309,361-370`.
- Closed-page load & settle: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-closed.js:23-31`
  (`closedSettled` calling `WsBoardAnchor.settle()` at `:28`), `:36-58` (`loadClosedTopic`),
  and `:60-133` (`loadClosed` calling `closedSettled()` at `:120-122`).
- History (all four commits verified in git history; `d344e3965f..4b9a6e11d5` is a valid
  8,381-commit ancestry bisect range): `1031293793` (2026-12-09) fixed this same eviction
  and added the test, `d344e3965f` (2026-12-10) records it passing, and `684dc15936`
  (2026-12-26) records it failing already at `4b9a6e11d5` (2026-12-26). The commit that
  broke it is not known.

## Decisions

- (8628) Find the breaking commit first, by a bisect of `d344e3965f..4b9a6e11d5` with
  this one test, and repair the cause it shows.
  Rejected: a direct change in the frame navigation from the symptom alone, because the
  same eviction was fixed once before and came back.
- Compatibility tier: **T0** against `v0.56.2` (internal browser JS navigation/anchor
  fix only; no MCP, HTTP, or persistent store contract change).

## Constraints

- The test keeps its expectation: after the click the target topic is selected and the
  target entry is visible (`{ folded: true, topic: 'destination', inView: true, paged: true }`).
- Selecting an open topic, a chip into the first closed page, and quiet cross-topic chip
  jumps (`9fb36dec60`) behave as before.
- Keep edited Wave 2 split JS fragments (such as `assets/dashboard-frames-nav.js`,
  `assets/dashboard-board-gesture-frame.js`, and `assets/dashboard-board-gesture.js`)
  within the `<= 30,720 B` LF-only ceiling (`186d725cdf`).
- New/modified test waits are condition-based (`ai-docs/manuals/testing.md`); use headless
  Playwright only on the Home Mac.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)

## Prior Decisions

- 9fb36dec60 (2026-12-09, commit): "dashboard-frames.js boardJump accepts optional { quiet: true }, forwards lopts to loadTarget, skips opening entry-panel during reveal when quiet, and calls WsCards.revealTopic." — bearing: constrains
- 186d725cdf (2026-12-24, commit): "dashboard-frames.js is now a 3-way split (frames / frames-nav / frames-remount); assembled dashboard.js byte-identical, each fragment <= 30,720 B." — bearing: constrains
- 02d9f94dbb (2026-12-16, commit): "fix(palette): resolve missing draft targets and reject stale closed topics (dashboard-conv-closed.js)." — bearing: supports
- 28393b157d (2026-12-16, commit): "seek palette hits into bounded history with wbHistory.seekPalette; protect only the target row until the seek settles (stream-navigation.js)." — bearing: constrains
- 83ef4d0017 (2026-12-05, commit): "reconcile board-viewport-center-anchor-sot; preserved flowJump, LoAF stubSettle batching, and navNow MOUNTING guard (dashboard-board-anchor.js)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-frames-nav.js, assets/dashboard-conv-closed.js, assets/dashboard-board-gesture-frame.js, assets/dashboard-board-gesture.js, assets/dashboard-board-anchor.js, and/or internal/wswhiteboard/assets/stream-navigation.js, plus browser test verification |
| scope.surface | internal | internal browser board navigation, viewport controller, anchor selection, and closed-page settle logic only; no MCP, HTTP, or store contract change |
| scope.new_public_symbol | no | internal navigation/anchor fix only |
| scope.new_type_contract | no | T0 internal browser JS fix only |
| scope.test_surface | existing | board_closed_chip_browser_test.go:19-79, testdata/board-closed-chip.browser.cjs, board_paired_panel_browser_test.go:135-140, testdata/board-cross-topic-chip.browser.cjs |
| complexity.reuse_points | confirmed | boardJump/reveal dashboard-frames-nav.js:23-120; publish/select/beginUpdate/commitUpdate dashboard-board-gesture-frame.js:159,192-223,322-372; closedSettled/loadClosed dashboard-conv-closed.js:23-133; anchorSelect/anchorSettle dashboard-board-anchor.js:269-309; loadTarget/landTarget/navigate wswhiteboard/assets/stream-navigation.js:57-121 |
| complexity.side_effect_risk | moderate | changing BoardViewport batching, anchorSelect/anchorSettle, or closedSettled can affect open-topic, first-closed-page, and palette-seek navigation |
| risk.correctness | moderate | breaking commit in d344e3965f..4b9a6e11d5 is unknown until bisect runs and the same eviction regressed once before |
| risk.fit | low | no file overlap with sibling 261227 browser-red tickets |
| risk.test | low | existing TestBoardClosedPageChipBrowser and TestBoardCrossTopicChipBrowser directly exercise closed-page and cross-topic chip jumps |
| risk.security_or_contract | low | T0; browser DOM navigation and anchor state only |

## Phases

### Phase 1: Keep the destination selected until the closed page has settled

The phase title states the required user-visible outcome; per Decision `(8628)`, the actual
repair follows whatever cause(s) the bisect of `d344e3965f..4b9a6e11d5` identifies.

Bisect protocol:

- Confirm both endpoints (`d344e3965f` passes, `4b9a6e11d5` fails) before bisecting.
- Use each tested commit's own test files (do not cherry-pick HEAD's test, since `684dc15936`
  changed the fold storage key). Pass `WS_PLAYWRIGHT_MODULE` (and `PLAYWRIGHT_BROWSERS_PATH`
  when HOME is isolated) and `-tags browser` on commits from `7c4f35ff3d` onward so `go test`
  cannot silently skip with exit 0.
- Classify a commit as `good` only on an explicit `--- PASS: TestBoardClosedPageChipBrowser`,
  as `bad` only on the logged failure signature (arrival seen, target panel never visible),
  and as `skip` on build failures or unrelated errors.

Likely candidate files (to inspect per bisect result): under
`agents-plugin-tool/internal/wsdashboard/assets/`, `dashboard-board-gesture-frame.js`
(`publish`/`select`/`beginUpdate`/`commitUpdate`), `dashboard-board-gesture.js`,
`dashboard-frames-nav.js` (`boardJump`/`reveal`), `dashboard-conv-closed.js`
(`closedSettled`/`loadClosed`), and `dashboard-board-anchor.js`; under
`agents-plugin-tool/internal/wswhiteboard/assets/`, `stream-navigation.js`
(`loadTarget`/`landTarget`/`navigate`, which already calls `anchor.select(card, { smooth: false })`
— investigate why that selection is lost or not applied rather than adding a duplicate select).

Verification:

- `TestBoardClosedPageChipBrowser` runs with Playwright enabled (explicit `--- PASS`, not
  skipped) five times in a row on the fix, and fails with the logged signature on the base
  commit. Also verify via a condition-based wait that `WsBoardAnchor.key()` remains on the
  destination topic after closed-page loading settles (preventing a late snap-back).
- Regression browser tests pass with Playwright enabled (explicit `--- PASS`, no skips):
  `TestBoardCrossTopicChipBrowser` (`board_paired_panel_browser_test.go:135-140`) and
  `TestBoardStubContracts` (or any sibling closed-topic/board-viewport tests touched by the
  bisected code).
- If the browser sweep lane allow-list from `261226-feat-browser-playwright-sweep-lane-and-skip-visibility`
  has landed on `develop` before this ticket closes, remove this ticket's
  `TestBoardClosedPageChipBrowser` entry from it (per decision `(9369)` of `261226`; if the
  allow-list has not landed yet, note that in the Result).
- The Result names the breaking commit (or each breaking commit if the bisect range contains
  more than one break).

### Result (91d913e41f) - 2026-12-27

- **Breaking commit:** `84bf00ced40009e25371ba678c8cbd3eb1d08018` (`feat(wsdashboard): add default "Open" board state filter`), proven by a 13-step, 0-skip bisect of `d344e3965f..4b9a6e11d5` (confirmed endpoints: `d344e3965f` PASS 1.94s, `4b9a6e11d5` FAIL 12.55s; base `51cb113aaf85` FAIL 12.38s with anchor stuck on `t:source` and destination virtualized off-window).
- **Root cause & fix:**
  1. `1477bdcac9` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js`, 29,601 B LF-only, `<= 30,720 B` ceiling): default `stateFilter='open'` marks closed topics with `data-state-filtered`, so `boardJump` calls `WsCards.revealTopic(target, reveal)` -> `selectFilter('all')` -> `countTopics()` -> `WsBoardAnchor.settle()` -> `virtualReconcile({full:true})`, which collapsed the off-window destination and detached `#e1` before `reveal()` selected it. `boardJump` now acquires `virtualHoldTarget(topicKey(holdTopic))` across `WsCards.revealTopic`, releases it in callback `finally`, on synchronous throw, and on `cancelBoardJump`, and retries lookup once if `target.isConnected === false`. `testdata/board-closed-chip.browser.cjs` adds condition-based waits confirming `WsBoardAnchor.key() === 't:destination'` and that destination stays unvirtualized/unfiltered after closed-page settle; `waiting_on_navigation_test.go` adds `TestBoardJumpHoldsFilteredTopicAcrossReveal`.
  2. `199542244d` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js`, 24,584 B LF-only): `wbHistory.loadTarget` -> `landTarget` -> `navigate()` ran `kit.jump` on a `display:none` filtered topic, flushing `BoardViewport` and collapsing the destination before `boardJump` reached `revealTopic`. `navigate()` now returns early when the node's `.topic` has `data-state-filtered` so the caller reveals the topic first and navigates once visible; `stream_script_test.go` adds a focused Node fixture case.
  3. `724acdd711`: merged `develop` `f5ade4106362a409a983672087ac2cd29eaf1592` into `impl/develop/spray-cold-take`.
  4. `91d913e41f` (`agents-plugin-tool/internal/wsdashboard/waiting_on_navigation_test.go`): expanded `TestBoardJumpHoldsFilteredTopicAcrossReveal` per review to cover synchronous reveal callback, throwing `reveal()` callback, removed-target single retry without acquiring a second hold, skipped-callback cancellation, and extracted `dashboard.js` lifecycle wiring (`visibilitychange` visible/hidden, `pagehide`, `popstate`, `close`, `onSessionReset`).
- **Compatibility tier:** **T0** against `v0.56.2` (browser JS navigation/anchor fix only; no MCP, HTTP, or persistent store contract change).
- **Allow-list note (`261226`):** The browser-sweep `(9369)` allow-list file from `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` has not landed on base (`51cb113aaf85`) or integrated `develop` (`f5ade4106362`) and was not created here. Once it lands, it must **drop** `TestBoardClosedPageChipBrowser`.
- **Verification:**
  - Pre-merge (`199542244d`): `TestBoardClosedPageChipBrowser` `-count=5` 5/5 PASS (2.92s, 2.26s, 2.10s, 2.16s, 2.00s); `TestBoardCrossTopicChipBrowser` PASS (2.16s); `TestBoardStubContracts` PASS (72/72); `TestBoardJSONGoldenParity`, `TestCSSClassesDoNotCollideAcrossModules`, `TestBoardStateFilterOpen`, `TestWaitingOnTopicFilterReveal`, `TestBoardJumpHoldsFilteredTopicAcrossReveal`, `TestWaitingOnTopicFragmentBridge`, `TestBoardEntryFrameBridgeStaysNarrow` PASS; `wswhiteboard` `TestHistoryScriptWholeItemWindowsAndGapNavigationUnderNode` PASS (1.12s) and `go test -short ./internal/wswhiteboard` PASS.
  - Integrated head (`724acdd711`, frontend built, `WS_REQUIRE_FRONTEND_BUILD=1`): `TestBoardClosedPageChipBrowser` PASS (2.06s), `TestBoardJSONGoldenParity` PASS (0.05s), `TestCSSClassesDoNotCollideAcrossModules` PASS (0.03s), `TestBoardStubContracts` PASS (72/72, 1.08s), `TestScriptLineStartMetadata` PASS (0.19s, compact source map 353,212 B, ran not skipped).
  - Final code head (`91d913e41f`, `WS_REQUIRE_FRONTEND_BUILD=1`): `TestBoardJSONGoldenParity` PASS (0.14s), `TestCSSClassesDoNotCollideAcrossModules` PASS (0.03s), `TestScriptLineStartMetadata` PASS (0.44s), `TestWaitingOnTopicFilterReveal` PASS (0.11s), `TestBoardJumpHoldsFilteredTopicAcrossReveal` PASS (0.08s), `TestWaitingOnTopicFragmentBridge` PASS (0.07s).
- **Review:** Lead-approved `lite` (`code-review-lite` + `code-review-performance:medium`) over `f5ade4106362..724acdd711`: both clean (no Critical/Important; Q1 confirmed every reachable path releases `virtualHoldTarget`; Q2 confirmed `wbHistory.navigate` early return swallows no caller's jump); both emitted `escalation:` for hold lifecycle/cancellation/retry requiring uncapped `:large` review-handler clearance before merge.

