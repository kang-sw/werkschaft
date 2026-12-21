---
title: "알림창 '세션 바로가기' 클릭 시 메모 팝업 오동작 및 위치 계산 방어"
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

Owner-confirmed decision `(6428)=a`:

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
5. Harden `BoardPopupComposer.reposition()` against zero-dimension, hidden, and pre-layout/off-layout anchor rects (including `width === 0 && height === 0`). Defer to a bounded next-frame retry using the existing scheduler/rAF pattern. Pending rAF must be cancelled on close/destroy, with no timer or listener leak. An open popup must not remain stranded at `(minLeft, margin)` after its anchor becomes usable.
6. In the shell `shown` handler, reposition any currently open `BoardPopupComposer` after the hidden shell iframe becomes visible, mirroring the `entryJumpRunPending()` reveal timing so deferred reveals do not leave the popup at pre-reveal coordinates.
7. Compatibility tier: T0 transparent. This is internal dashboard/whiteboard UI JavaScript only; it changes no MCP tool or argument, `/mcp` hello, shared store shape, tracker event type, or manifest field.
8. The global decision floor is `6428`; if a later decision ID is needed, it starts at `6429`. There is no open decision queue for this ticket.

## Constraints

- Frontend authoring: preserve the existing scheduling and lifecycle contract. Coalesce callbacks, use the existing requestAnimationFrame scheduler, bound retries, cancel pending callbacks on close/destroy, and keep the open/closed/destroyed state checks inside deferred work. Do not introduce fixed sleeps, unbounded polling, timer leaks, or a popup that can remain open at a fallback corner.
- Dashboard style: this is a behavioral/layout fix, not a visual redesign. Preserve the existing borderless Material tonal surfaces, canonical CSS tokens, focus-visible behavior, and current popup sizing/edge constraints; only correct reveal-time anchoring and placement.
- Live UI workflow: edit the source asset files, not generated output alone. After source edits, run the package asset generation path and inspect the generated diff. Keep any required generated asset update synchronized with its source.
- Testing: all waits must be condition-based and use the existing browser/test harness defaults. Do not add `time.Sleep`, fixed `page.waitForTimeout`, arbitrary per-test timeout literals, raw timer waits, or unfiltered browser suites. New or modified Go tests must use the unified wait criteria and OS/CI-safe assertions.
- Shipped-surface boundary: do not add project-specific workflow instructions, host-specific assumptions, or new agent-facing protocol text. Keep the implementation within the existing dashboard/whiteboard runtime contracts.

## Prior Art

The existing standalone placement test loads the actual popup source from `agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer.js`:

- `agents-plugin-tool/internal/wsdashboard/testdata/board-popup-placement.test.cjs:1-24` runs Node’s test runner against the popup source and covers rail/viewport placement.
- `agents-plugin-tool/internal/wsdashboard/testdata/board-popup-composer.browser.cjs` and `agents-plugin-tool/internal/wsdashboard/board_popup_composer_browser_test.go:22-69` provide the Chromium fixture and Go browser runner.
- `agents-plugin-tool/internal/wsdashboard/testdata/alert-history.browser.cjs:1-3, 47-53` and `agents-plugin-tool/internal/wsdashboard/alert_history_browser_test.go:59-64` provide the real shell-page Playwright fixture for alert navigation.

## Phases

### Phase 1: Make alert/hash navigation reveal-only and harden popup repositioning

Update `focusTopicNote(ref, opts)` so reveal-only callers perform board reveal, topic activation/unfolding, anchor selection or scrolling, and topic-section focus without opening or re-focusing a note editor. Route `topicJumpFromHash` and same-session `userAlertGo` through reveal-only mode while leaving explicit chip, capsule, and pen actions unchanged.

In the verified source location `agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer.js`, make `reposition()` defer unusable anchor rects to a bounded next-frame retry and cancel that pending work when the popup closes or is destroyed. Update the `shown` handler in `dashboard-shell-bridge.js` to reposition an open popup after shell visibility and frame layout are restored.

Extend the existing placement/browser coverage to prove:

- same-session `userAlertGo` and cold/hash `#ws-topic=<topic>` navigation reveal and activate the topic without opening `.bpc-pop`;
- explicit pen, topic-chip, and topic-note capsule actions still open `.bpc-pop`, anchored to the pen;
- `reposition()` recovers from a zero/pre-reveal anchor rect;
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
go test ./internal/wsdashboard/... -run 'TestBoardPopupComposer|TestAlertHistoryBrowser'
node --test internal/wsdashboard/testdata/board-popup-placement.test.cjs
go test -tags browser ./internal/wsdashboard -run 'TestBoardPopupComposerBrowser|TestAlertHistoryBrowser'
```

For the browser command, use the repository’s configured Playwright module/browser environment and run only the named tests; never run unfiltered `-tags browser`. After generation, inspect:

```text
git diff -- agents-plugin-tool/internal/wsdashboard/generated_assets.go agents-plugin-tool/internal/wsdashboard/assets agents-plugin-tool/internal/wswhiteboard/assets
```

If the generation step updates `generated_assets.go` or another embedded asset, include the required generated output with the source change; if it produces no relevant diff, leave generated output unchanged and record that result.

