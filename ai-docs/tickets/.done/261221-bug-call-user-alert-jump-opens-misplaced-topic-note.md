---
title: "알림창 '세션 바로가기' 클릭 시 메모 팝업 오동작 및 위치 계산 방어"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8be37c2a81bc8fff
sage-review-completeness-reviewed: 8be37c2a81bc8fff
completed: 2026-12-21
---

# Alert “Go to session” topic navigation opens a misplaced note popup

## Background

A topic-bearing user alert currently routes same-session navigation through `focusTopicNote`, whose normal behavior synthesizes a click on the topic pen. That behavior is correct for an explicit topic-chip, topic-note capsule, or pen-button action, but it is wrong for alert/hash navigation: opening a note editor is an unintended side effect, and a shell/frame reveal can leave the editor positioned from a zero-dimension or pre-layout anchor.

The verified current paths are:

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-references.js:208-227` — `focusTopicNote(ref)` activates and unfolds the topic, then focuses an already-open editor or synthesizes `pen.click()`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-references.js:234-241` — `topicJumpFromHash` calls `focusTopicNote(name)` for `#ws-topic=<topic>`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-notifications.js:97-107` — same-session `userAlertGo` calls `focusTopicNote(t)`.
- `agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer.js:1693-1760` — the popup composer’s `reposition()` currently accepts an unusable anchor rect and can clamp the popup to the minimum corner before the shell/frame has laid out.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js:813-835` — the shell `shown` handler reveals and mounts regions, but does not reposition an already-open `BoardPopupComposer` after the reveal.

## Decisions

Owner-confirmed decisions `(6428)=a` and geometry clarification `(6432)=a`:

1. Add a reveal-only option to `focusTopicNote(ref, opts)`, using `opts && opts.open === false` or `revealOnly`. Reveal-only navigation must:
   - switch to the board tab with `setTab("board")` when needed;
   - call `WsCards.activate(topic)` and `WsCards.unfoldTopic(topic)`;
   - call `anchor.select(card, { smooth: false })` or `scrollIntoView`;
   - focus the topic section;
   - never execute synthetic `pen.click()` and never re-focus an open note-editor popup.
2. `topicJumpFromHash` must invoke reveal-only mode. This covers cross-session navigation and shell cached-frame and cold-frame `#ws-topic=<topic>` jumps.
3. The same-session branch of `userAlertGo` must invoke reveal-only mode.
4. Explicit topic-chip, topic-note capsule, and direct pen-button actions retain their current note-editor behavior:
   - topic chip: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-actions.js:29-30`;
   - topic-note capsule: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:550-558`;
   - direct pen button: existing pen click behavior in `focusTopicNote`.
5. Per `(6432)=a`, harden `BoardPopupComposer.reposition()` against unusable live-element geometry: zero-dimension, hidden, and pre-layout/off-layout measurements (including `width === 0 && height === 0`). Scope retry/rejection strictly to unusable live-element measurements; preserve finite explicit snapshot point anchors with width and height both zero, as used by selection memos in `dashboard-composer-selections.js:408-422`. Defer unusable live-element measurements to a bounded next-frame retry using the existing scheduler/rAF pattern. Pending rAF must be cancelled on close/destroy, with no timer or listener leak. An open popup must not remain stranded at `(minLeft, margin)` after its anchor becomes usable.
6. In the shell `shown` handler, reposition any currently open `BoardPopupComposer` after the hidden shell iframe becomes visible, mirroring the `entryJumpRunPending()` reveal timing so deferred reveals do not leave the popup at pre-reveal coordinates.
7. Compatibility tier: T0 transparent. This is internal dashboard/whiteboard UI JavaScript only; it changes no MCP tool or argument, `/mcp` hello, shared store shape, tracker event type, or manifest field.
8. The global decision floor is `6432`; any later decision ID starts at `6433`. The geometry clarification `(6432)=a` settles the reopened portion of `(6428)`; there is no open decision queue.
9. Rejected: applying zero-size rejection to finite explicit snapshot point anchors or redesigning selection-memo anchoring; `(6432)=a` preserves that existing behavior and confines the fix to unusable live-element geometry.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Frontend authoring: preserve the existing scheduling and lifecycle contract. Coalesce callbacks, use the existing requestAnimationFrame scheduler, bound retries, cancel pending callbacks on close/destroy, and keep the open/closed/destroyed state checks inside deferred work. Do not introduce fixed sleeps, unbounded polling, timer leaks, or a popup that can remain open at a fallback corner.
- Geometry scope (`(6432)=a`): retry/rejection applies strictly to unusable live-element measurements. Finite explicit snapshot point anchors, including selection memos with `width === 0 && height === 0`, remain valid and must place immediately without waiting for dimensions they never acquire.
- Dashboard style: this is a behavioral/layout fix, not a visual redesign. Preserve the existing borderless Material tonal surfaces, canonical CSS tokens, focus-visible behavior, and current popup sizing/edge constraints; only correct reveal-time anchoring and placement.
- Live UI workflow: edit the source asset files, not generated output alone. After source edits, run the package asset generation path and inspect the generated diff. Keep any required generated asset update synchronized with its source.
- Testing: all waits must be condition-based and use the existing browser/test harness defaults. Do not add `time.Sleep`, fixed `page.waitForTimeout`, arbitrary per-test timeout literals, raw timer waits, or unfiltered browser suites. New or modified Go tests must use the unified wait criteria and OS/CI-safe assertions.
- Shipped-surface boundary: do not add project-specific workflow instructions, host-specific assumptions, or new agent-facing protocol text. Keep the implementation within the existing dashboard/whiteboard runtime contracts.

## Prior Art

The existing standalone placement test loads the actual popup source from `agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer.js`:

- `agents-plugin-tool/internal/wsdashboard/testdata/board-popup-placement.test.cjs:1-24` runs Node’s test runner against the popup source and covers rail/viewport placement.
- `agents-plugin-tool/internal/wsdashboard/testdata/board-popup-composer.browser.cjs` and `agents-plugin-tool/internal/wsdashboard/board_popup_composer_browser_test.go:22-69` provide the Chromium fixture and Go browser runner.
- `agents-plugin-tool/internal/wsdashboard/testdata/alert-history.browser.cjs:1-3, 47-53` and `agents-plugin-tool/internal/wsdashboard/alert_history_browser_test.go:59-64` provide the real shell-page Playwright fixture for alert navigation.

## Prior Decisions

- 218d2053 (2026-12-18, commit): "Chosen approach adds wbPill.beforeNavigate for best-effort pending acknowledgment and only active Overview exit coordination; boardHeldNow remains for background staging and lifecycle shell return." — bearing: constrains
- 078cd565 (2026-12-08, commit): "Reserve rail space only when at least 280px remains; otherwise use the viewport and existing lifted iframe to paint above the rail." — bearing: constrains
- 261205-feat-board-unified-note-popup-and-voice-provenance (2026-12-05, commit): "Assembled answers.js + board-popup-composer.js in SharedAssets.AnswersScript ahead of FormScript" — bearing: constrains
- 261203-feat-user-alarm-and-call-user (2026-12-04, commit): "Wired topic navigation through a #ws-topic=<encoded> hash and wsTopicJumpFromHash mirroring the existing #entry= / wsEntryJumpFromHash path" — bearing: supports
- 261123-feat-ws-dashboard-main-panel-snap-deck (2026-11-23, commit): "2-level jump-to-ask/item navigation (outer WsBoardAnchor.select before inner topic scroll across wbHistory.navigate and direct callers)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Four runtime files in Background plus existing placement/browser fixtures. |
| scope.surface | cross-module | Dashboard navigation and shell bridge call shared whiteboard BoardPopupComposer. |
| scope.new_public_symbol | no | Existing focusTopicNote, topicJumpFromHash, userAlertGo and reposition; no new exported name planned. |
| scope.new_type_contract | yes | Phase 1 adds optional reveal-only opts to focusTopicNote(ref, opts). |
| scope.test_surface | existing | internal/wsdashboard/testdata/board-popup-placement.test.cjs, board-popup-composer.browser.cjs and alert-history.browser.cjs under agents-plugin-tool/. |
| complexity.reuse_points | confirmed | dashboard-composer-references.js#L208-L241; board-popup-composer.js#L1008-L1046 scheduler and cancellation. |
| complexity.side_effect_risk | moderate | Deferred geometry work must survive shell reveal and cancel on popup close/destroy. |
| risk.correctness | moderate | Navigation must retain beforeNavigate continuation and explicit editor actions while carrying reveal-only opts. |
| risk.fit | moderate | Shared popup serves dashboard and standalone whiteboard; preserve mobile rail fallback at board-popup-composer.js#L1711-L1759. |
| risk.test | moderate | Zero-rect retries and cached/cold shell navigation require real browser coverage beyond Node geometry. |
| risk.security_or_contract | moderate | Changes UI focus/open contract across callers; Decisions 7 limits compatibility scope to internal UI. |

## Phases

### Phase 1: Make alert/hash navigation reveal-only and harden popup repositioning

Update `focusTopicNote(ref, opts)` so reveal-only callers perform board reveal, topic activation/unfolding, anchor selection or scrolling, and topic-section focus without opening or re-focusing a note editor. Route `topicJumpFromHash` and same-session `userAlertGo` through reveal-only mode while leaving explicit chip, capsule, and pen actions unchanged.

In the verified source location `agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer.js`, make `reposition()` defer unusable live-element anchor measurements to a bounded next-frame retry and cancel that pending work when the popup closes or is destroyed. Per `(6432)=a`, preserve finite explicit snapshot point anchors (including zero-width, zero-height selection-memo coordinates); they must not enter retries merely because they are points. Update the `shown` handler in `dashboard-shell-bridge.js` to reposition an open popup after shell visibility and frame layout are restored.

Extend the existing placement/browser coverage to prove:

- same-session `userAlertGo` and cold/hash `#ws-topic=<topic>` navigation reveal and activate the topic without opening `.bpc-pop`;
- explicit pen, topic-chip, and topic-note capsule actions still open `.bpc-pop`, anchored to the pen;
- `reposition()` recovers from a zero/pre-reveal live-element anchor measurement;
- finite explicit zero-size snapshot point anchors still place selection-memo popups correctly without waiting for nonzero dimensions (`(6432)=a`);
- shell `shown` repositions an open popup cleanly after reveal.

Use condition-based waits only. Keep the tests independently runnable.

#### Verification

Run these commands from the repository root unless noted:

```text
cd agents-plugin-tool
node frontend/build.mjs --install
npm run --prefix frontend verify
python3 scripts/generate-package-assets.py
go test ./internal/frontendcontract/...
go test ./internal/wsdashboard/... -run 'TestBrowserTagGuard'
node --test internal/wsdashboard/testdata/board-popup-placement.test.cjs
go test -tags browser ./internal/wsdashboard -run 'TestBoardPopupComposerBrowser|TestAlertHistoryBrowser'
```

Extend `board-popup-placement.test.cjs` with valid finite zero-size snapshot-point placement coverage alongside the unusable live-element retry cases, and verify the existing selection-memo caller in the browser fixture.

The untagged command checks the static browser isolation guard; both named browser runners require `//go:build browser` (`agents-plugin-tool/internal/wsdashboard/board_popup_composer_browser_test.go#L1-L22`, `agents-plugin-tool/internal/wsdashboard/alert_history_browser_test.go#L1-L59`).

For the browser command, use the repository’s configured Playwright module/browser environment and run only the named tests; never run unfiltered `-tags browser`. After generation, inspect:

```text
git diff -- agents-plugin-tool/internal/wsdashboard/generated_assets.go agents-plugin-tool/internal/wsdashboard/assets agents-plugin-tool/internal/wswhiteboard/assets
```

If the generation step updates `generated_assets.go` or another embedded asset, include the required generated output with the source change; if it produces no relevant diff, leave generated output unchanged and record that result.

### Result (5b1ce132) - 2026-12-21

Phase 1 landed in two commits on `impl/develop/reply-fog-cone` (base `03d89fe3a016f15e73ae50c0c2fe93eac99abcab`): `b3294ef6f9` (reveal-only alert/hash navigation + popup anchoring hardening) and `5b1ce1327d` (Round 1 review-minor repairs).

What landed:
- `focusTopicNote(ref, opts)` gained a reveal-only mode (`opts.revealOnly` / `opts.open === false`): switches to the board tab, activates/unfolds the topic, selects/anchors or scrolls, and focuses the topic section without opening or re-focusing `.bpc-pop`. Callers without `opts` keep explicit-open behavior (topic chip, topic-note capsule, conv-navigation chip/capsule, pen button) — all callers audited.
- `topicJumpFromHash` and same-session `userAlertGo` route through reveal-only mode; opts survive the deferred `beforeNavigate` gate continuation.
- `BoardPopupComposer.reposition()` defers unusable live-element measurements (zero-size/hidden/off-layout) to a bounded next-frame retry (60 attempts, one pending frame, cancelled on close/apply/discard/reset/destroy); a fresh external `reposition()` cancels the stale pending frame and resets the budget. Finite explicit zero-size snapshot point anchors (selection memos) bypass retries and place immediately.
- Shell `shown` handler repositions any currently open composer after reveal.
- Tests: direct `userAlertGo` reveal-only Node coverage, shared `waitUntil` reveal predicate with expected rid/tabindex, retry-cancellation placement cases, explicit-open preservation cases; browser fixtures extended. `frontendcontract` allowlist repointed one-for-one.

Verification (at `5b1ce1327d`, inputs unchanged since):
- `npm run --prefix frontend verify`: pass
- `go test ./internal/frontendcontract/...`: pass
- `node board-popup-placement.test.cjs`: 12 pass / 0 fail; `node board-navigation.test.cjs`: 61 pass / 0 fail (73 total, re-run this session)
- `go test -tags browser ./internal/wsdashboard -run 'TestBoardPopupComposerBrowser|TestAlertHistoryBrowser'`: PASS (both named runners)
- `python3 scripts/generate-package-assets.py --check`: pass (exit 0, re-run this session)

Review: full scope, two rounds, four lenses each round (read-only :large).
- Round 1 over `03d89fe3..b3294ef6f9b575f9c904c459998f6228c2cf1abb`: correctness clean (1 Minor: retry-budget reset), fit clean (1 Minor: shared wait), test clean (3 Minors: direct userAlertGo coverage, focus/rid predicate, wait budget), performance clean (0). Receipts: base=`03d89fe3a016f15e73ae50c0c2fe93eac99abcab` head=`b3294ef6f9b575f9c904c459998f6228c2cf1abb` verdict=clean, reviewer_reply_ids `vowelfidgetingchefblubber` (correctness), `dukesatiricalfrequentdoubling` (fit), `perjurydevouringlatediscover` (test), `sharplyaudaciouscompacterspinster` (performance).
- Round 2 over `03d89fe3..5b1ce1327dbc0e5d1631bff48d84678544c42fee` (repair range `b3294ef6..5b1ce132`): correctness clean/pass (0 findings, R1 Minor closed), fit clean/pass (0, closed), performance clean/pass (0), test clean/pass gate with 2 Minors remaining (retained partial: reveal predicate checks rid but lacks a causal focus-event witness; new: retry test makes anchor usable too early to prove renewed budget). Receipts: base=`03d89fe3a016f15e73ae50c0c2fe93eac99abcab` head=`5b1ce1327dbc0e5d1631bff48d84678544c42fee` verdict=clean, reviewer_reply_ids `handwashperfectlyunderwireurethane` (correctness), `octanesubmittermathwildlife` (fit), `boastingovertakepoxungodly` (test), `singingpedicuresquireschematic` (performance). No `escalation:` signals emitted by any reviewer. The 2 remaining Test Minors are test-witness quality only (no production defect); recorded here per Minor-in-summary policy, not fixed to keep reviewed HEAD `5b1ce132` intact.

Decisions: reveal-only expressed as an opt-in `opts` flag so all explicit callers keep default open behavior; snapshot point anchors distinguished from live elements by measurement source, not size alone; retry budget resets only on fresh external reposition, scheduled retries keep the shared 60-attempt cap.

