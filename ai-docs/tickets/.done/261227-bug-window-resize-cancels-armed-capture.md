---
title: "창 크기를 바꾸면 준비 중이던 창 캡처가 '세션이 바뀌었다'며 취소되는 문제"
related:
  261226-bug-footer-left-right-overlap-narrow-breakpoints: found during its browser tests; its fit test holds back the repeated ready messages (uncommitted in worktree impale-caviar-curler, window-camera.browser.cjs:1115-1121)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e6e664d8ec553e81
sage-review-completeness-reviewed: e6e664d8ec553e81
promoted: 2026-12-27
completed: 2026-12-27
---

# A window resize cancels an armed window capture

## Background

Every resize of the window cancels an armed window capture with the toast
"Window capture cancelled: the session changed", although the session did not
change. Confirmed by the call stack at `camera.cancel` in the browser tests of
the related ticket and verified by static code inspection at develop
`54418a0ed8`.

Verified cause (hand-written classic JS under
`agents-plugin-tool/internal/wsdashboard/assets/`, concatenated by
`pages.go:61,245-249`; TS sources under `agents-plugin-tool/frontend/src/` for
`window-camera*.ts` and `insights-page.ts`):

- On every resize event (no debounce), the shell sends `sync` to the active
  session frame (`dashboard-scenery-shell.js:174-178`, bound at
  `dashboard-shell-controls.js:224-225`). Other `sync` senders are
  `shSwapped` (`dashboard-shell-host.js:342`) and `shShellInit`
  (`dashboard-shell-bridge.js:520`).
- The session frame answers `sync` with `postReady()` unless `compact`
  (`dashboard-shell-bridge.js:474-478`; `postReady` at `:5-7` sends
  `{ hideAck: true }` plus `swap: 1`, with no document identity). A second
  `ready` sender exists in `frontend/src/insights-page.ts:104-105` (`announce()`,
  called at boot and on `sync` `:482`).
- The shell's `ready` handler (`dashboard-shell-shortcuts.js:322-342`) treats
  every `ready` as a new document (`// A ready is a new document in the frame:
  a new camera generation`) and calls `shCamBump(ent)` (`:326`).
- `shCamBump(ent)` (`dashboard-shell-controls.js:46-49`) increments
  `ent.camGen` and calls `shCamSync()` (`:52-54`) -> `shCamCtl.check()`, which
  fails `shCamAlive` (`:41-45`) and calls `abort()`
  (`frontend/src/lib/window-camera.ts:494-497,215-238`), cancelling the capture.

Verified impact on open capture review and window picker (confirmed from code):

- An open capture review (`state === 'review'`) DOES close on resize today:
  `shCamBump` -> `check()` -> `abort('js.camera.cancelled')` ->
  `overlay.close('cancel')` (`frontend/src/lib/window-camera-overlay.ts:522-542`,
  no confirm prompt), dropping annotations, aborting any pending Apply,
  releasing the native capture, and showing the "session changed" toast.
- The window picker (`state === 'picking'`) also silently closes on resize
  (`abort(null)`), despite having its own `onResize -> place()`.

Complete audit of shell `ready` message consumers across the codebase:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-shortcuts.js:322-342`
   (only active production consumer; reached via `:274-277`, `:316-317` for
   frames in `shFrames`): sets `ent.ready = true`, clears `ent.el.inert` +
   calls `shRailFlush()` when active, calls `shCamBump(ent)`, calls
   `shCommandFallback()` when active, updates `ent.hideAck` / `ent.swap` /
   one-shot `ent.lateHash`, and resets `settingsSent`/`shownSent` to re-send
   `shSettings(ent)` (+ `ideRailNotifyFrames`) and `shown: true` (or
   `shShow(ent)` for `shWant`; re-send is pinned by
   `testdata/shell-lifecycle.test.cjs:535-545`). Only `shCamBump(ent)` must
   become conditional on a new or absent document identity.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js:849`
   (dormant production consumer; listener from `:834` for `e.source === S.brainFrame`):
   calls `syncAppearance()` on every `ready` with no first/repeat distinction.
   Currently dormant because `brainFrame` loads `?frame=1&compact=1` (`:516`)
   and compact frames never post `ready`; keeping message type `ready` preserves
   this consumer unchanged.
3. Non-consumers verified: `assets/shell.js:111` (`ready: {}` validator table
   only; `message()` at `:171-181` does not reject extra fields on `ready`),
   `dashboard-shell-shortcuts.js:278-315` (settings modal branch has no `ready`
   case), `dashboard-settings.js:404`, `dashboard-onboarding.js:425`,
   `dashboard-scenery-manager.js:474`, `mini-frame-bridge.ts`/`mini-frame-emitter`
   (`wsMiniFrame` channel), `companion-state-machine` (`type`/`kind`), and
   `desktop/electron` (no `wsShell` reader).

Lifecycle clarification:

- A warm session swap keeps the SAME iframe document and per-document identity;
  capture cancellation on warm swap comes from `shSwap`'s own `shCamBump`
  (`dashboard-shell-host.js:280`) and `shCamAlive`'s `rid` check, not from
  `ready`. However, `shOpen` sets `ent.el.inert = true` before the swap
  (`dashboard-shell-host.js:496`) and `shSwapped` calls `shCamSync()` at `:337`
  *before* clearing `inert` at `:339`, leaving the camera button at `nosession`
  (`aria-disabled="true"`) until `shSwapped`'s `sync` (`:342`) triggers a
  `ready` that refreshes the button. Therefore a same-`docId` `ready` must
  still call `shCamSync()` (without incrementing `ent.camGen`) so the button
  returns to `data-camera="ready"` while any live capture pin survives
  `shCamCtl.check()`.
- Frame self-reload (`location.reload()`) keeps `ent.ready === true` so the
  iframe `load` listener (`dashboard-shell-host.js:423-429`) does NOT bump; the
  new document's fresh per-document identity in `ready` is what triggers
  `shCamBump` and `shCamCtl.check()`. Shell-driven reload/navigation/crash
  recovery (`shReload`, `shLoadIn`, `shSwapLoad`) also bump directly.

## Decisions

- `(8572)` [technical, auto-confirmed] Distinguish a repeated `ready` of the
  same document from the first `ready` of a new document by carrying a
  per-document identity (`docId`, minted once per document init, never per
  session swap or per `postReady` call) in `ready` messages from both
  `dashboard-shell-bridge.js` (`postReady`) and `frontend/src/insights-page.ts`
  (`announce`). In `dashboard-shell-shortcuts.js:322-342`:
  - Call `shCamBump(ent)` only when
    `typeof m.docId !== "string" || !m.docId || ent.docId !== m.docId`,
    recording `ent.docId = typeof m.docId === "string" && m.docId ? m.docId : null`
    (and clearing `ent.docId = null` when the shell starts a new document load
    in `shLoadIn`/`shSwapLoad`/`shReload`).
  - On a repeated same-`docId` `ready`, still call `shCamSync()` (without
    incrementing `ent.camGen`) so the camera button refreshes to
    `data-camera="ready"` after `shSwapped` clears `ent.el.inert`, while
    `shCamCtl.check()` leaves any live pin untouched.
  - Every other `ready` side effect and consumer (`settings`/`shown` re-send,
    `hideAck`, `swap`, `lateHash`, `shRailFlush`, `shCommandFallback`,
    companion `syncAppearance`) keeps its current behavior.
  - Rejected: answering `sync` with a different message type — breaks existing
    `ready` consumers and `testdata/shell-lifecycle.test.cjs:535-545`.
  - Rejected: skipping `shCamSync()` entirely on same-`docId` `ready` — leaves
    the camera button stuck at `nosession`/`aria-disabled="true"` after every
    warm session swap because `shSwapped` runs `shCamSync()` (`:337`) before
    clearing `ent.el.inert` (`:339`).
- `(8573)` [technical, auto-confirmed] Fix the false cancel in the shell-frame
  handshake, over delaying or filtering resize events — any other `sync` sender
  (such as `shSwapped` or `shShellInit`) would reintroduce the same false
  cancel otherwise.
  - Rejected: debouncing or suppressing `sync` on resize.
- Compatibility tier: **T0** against `v0.56.2`. Extra optional `docId` field on
  `wsShell: "ready"` is ignored by older shells (`shell.js:111,171-181`), and
  an older frame loaded before a daemon swap that omits `docId` falls back to
  today's unconditional `shCamBump` behavior.

## Constraints

- A real document or session change (frame self-reload, shell reload, warm
  session swap, crash/failed-swap recovery) must still cancel an armed capture
  and close an open review with today's toast (`js.camera.cancelled`).
- Shell and frame come from the same build in one page load, but a frame loaded
  before a daemon swap can answer a newer shell. A `ready` without `docId` (or
  with a non-string/empty `docId`) must behave as today (T0).
- All other `ready` behaviors and consumers keep their exact behavior (including
  `testdata/shell-lifecycle.test.cjs:535-545` re-sending `settings` + `shown`
  on repeated `ready`).
- Preserve function extraction compatibility in
  `testdata/session-swap-cancel-fallback.test.cjs:664-697`.
- Waits in tests are condition-based (`ai-docs/manuals/testing.md`); use
  headless Playwright only on the Home Mac.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- b17612aa66 (2026-12-17, commit): "Keep Electron IPC and stored drafts unchanged (T0). A revocable same-origin iframe check binds queued messages to the exact receiver document and generation." — bearing: constrains
- 9ac94cb916 (2026-12-24, commit): "dashboard-shell-shortcuts.js + dashboard-shell-bridge.js are \"\"-joined verbatim halves... Keep each half <= 30,720 bytes" — bearing: constrains
- 261225-feat-capture-overlay-clipboard-copy-and-paste-restore (2026-12-26, Result): "capture overlay, review release, and window-camera lifecycle landed on develop; window-camera.browser.cjs and window-camera-shell.test.ts pin cancel/review semantics" — bearing: supports
- 261214-feat-capture-shared-drawing-annotation (2026-12-15, Result): "closed any open full-window capture note before entering Step 2 on handle resize in window-camera.ts" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-shell-bridge.js, assets/dashboard-shell-shortcuts.js, assets/dashboard-shell-host.js, frontend/src/insights-page.ts (plus generated bundle), shell/camera unit and browser tests |
| scope.surface | internal | internal shell-to-iframe postMessage ready handshake (wsShell); no MCP, HTTP, store, or external API change |
| scope.new_public_symbol | no | optional internal message field docId on wsShell ready only |
| scope.new_type_contract | no | T0; shell.js:111,171-181 already allows extra fields on ready |
| scope.test_surface | existing | testdata/shell-lifecycle.test.cjs:289-627, testdata/shell-camera-shortcut.test.cjs:344-540, testdata/session-swap-cancel-fallback.test.cjs:664-697, shell_frame_browser_test.go:246,307, testdata/window-camera.browser.cjs, window_camera_browser_test.go:31 |
| complexity.reuse_points | confirmed | postReady dashboard-shell-bridge.js:5-7, ready switch dashboard-shell-shortcuts.js:322-342, shCamBump dashboard-shell-controls.js:46-49, insights announce frontend/src/insights-page.ts:104-105 |
| complexity.side_effect_risk | low | gates only shCamBump on repeated same-document ready while preserving every other ready consumer and side effect |
| risk.correctness | moderate | must not miss bumping on in-place frame location.reload() or pre-swap frames omitting docId; must clear ent.docId on shell navigation |
| risk.fit | low | isolated to shell handshake and insights announce; zero file overlap with 261227-bug-reload-after-session-swap-spurious-leave-prompt; window-camera.browser.cjs overlaps only with 261226-bug-footer-left-right-overlap-narrow-breakpoints fit test |
| risk.test | low | existing pure-Node shell-lifecycle/camera-shortcut tests and headless Playwright window-camera.browser.cjs cover the full path |
| risk.security_or_contract | low | T0; same-origin postMessage internal field, no auth, MCP, or store impact |

## Phases

### Phase 1: Cancel a capture only when the document really changed

Acceptance:

- Arming a window capture and then resizing the window, once and repeatedly,
  keeps the capture armed; the capture taken afterwards is of the right window
  and size.
- An open capture review (confirmed to close on resize today) survives a window
  resize with its annotations intact; an open window picker (`picking`) also
  survives resize.
- A frame self-reload (`location.reload()`), shell reload, warm session swap,
  crash recovery, and an older frame that omits `docId` still cancel an armed
  capture or open review as today.
- After a warm session swap, the camera button refreshes to
  `data-camera="ready"` (`aria-disabled="false"`) and responds to clicks
  (not stuck at `nosession`).
- Repeated `ready` from the same document still re-sends `settings` and `shown`
  (`testdata/shell-lifecycle.test.cjs:535-545`) and keeps every other `ready`
  consumer unchanged.
- `dashboard-shell-shortcuts.js` and `dashboard-shell-bridge.js` stay within
  the 30,720-byte half-file limit (`9ac94cb916`). Note that
  `dashboard-shell-bridge.js` currently sits at 30,651 bytes (69 bytes
  headroom): collapse the two payload literals in `postReady` or mint `docId`
  in a companion fragment (e.g. `shell.js`) so the file stays `<= 30,720` bytes.

Verification:

- Unit tests of the handshake (`testdata/shell-lifecycle.test.cjs`,
  `testdata/shell-camera-shortcut.test.cjs`, and/or
  `shell_frame_browser_test.go`) covering same `docId` (no `camGen` bump,
  `shCamSync()` still runs so the button refreshes after warm swap, and
  `settings`+`shown` still re-sent), new `docId` (bumps), and missing/empty
  `docId` (bumps for T0).
- One headless browser test in `testdata/window-camera.browser.cjs` resizing
  the viewport while armed (once and repeatedly) and while a capture review is
  open, verifying a frame reload still cancels, and verifying the camera button
  is `data-camera="ready"` and clickable after a warm session swap.
- Landing-order rule for the fit-test hold-back in
  `testdata/window-camera.browser.cjs` (staged at lines 1115-1121 in worktree
  `impale-caviar-curler` for `261226-bug-footer-left-right-overlap-narrow-breakpoints`):
  whichever of this ticket or `261226-bug-footer-left-right-overlap-narrow-breakpoints`
  lands second removes the hold-back and confirms `TestWindowCameraBrowser/fit`
  passes without it. If this ticket lands first while `261226` is unlanded,
  Phase 1 closes without that step and `261226` drops the hold-back on rebase/landing.
- Run `node frontend/build.mjs --install` (for `insights-page.ts`),
  `npm run --prefix frontend verify`,
  `go test -run '^(TestShell|TestFrontendContract)' ./internal/wsdashboard ./internal/frontendcontract`,
  and targeted `go test -tags browser -run '^(TestShellFrame|TestWindowCameraBrowser)$' ./internal/wsdashboard`.

### Result (352f1fb0bc) - 2026-12-27

Landed (commits up to 352f1fb0bc; fix in 5a399123e1):

- `wsShell` `ready` carries a per-document `docId` from `dashboard-shell-bridge.js` and `insights-page.ts`. The shell bumps the camera generation only for a missing or changed `docId`; a repeated one only runs `shCamSync`. `shLoadIn`, `shSwapLoad` and `shReload` clear it.
- Develop 2f4942252811 (footer overlap fix) was merged on the lead's order, so this ticket landed second: the fit-test repeated-`ready` hold-back is removed and `TestWindowCameraBrowser/fit` passes without it.
- Layout expectation updated to `#gear`, `#upbtn`, `#camera`: de36754531 put the Updates button between gear and camera.
- Modal scenario was a test race, not lost focus: the default Account section has no search box. The test now opens `?section=workflow`. No product change.

Verification (Home Mac): `TestWindowCameraBrowser` 21 scenarios pass at 75d2066a47; shell frame browser tests pass; shell and related node tests 415/415; `npm run verify` passed before the develop merge; `TestShell`/`TestFrontendContract` Go tests pass except `TestScriptLineStartMetadata` (accepted red by the lead: 501837 bytes here, 501665 on base, limit 500000); `TestBoardJSONGoldenParity` and `TestCSSClassesDoNotCollideAcrossModules` pass at 352f1fb0bc.

Review: full (correctness, fit, test, performance) over 2f4942252811..75d2066a47, all at medium tier; no Critical or Important findings. 352f1fb0bc is a later comment-only move. A large-tier review of the capture-cancel rule is still requested before merge.

Minor gaps left open: no test pins the insights frame's `docId`; the `resize` scenario's image-size assert only shows the supplied image is rendered.
