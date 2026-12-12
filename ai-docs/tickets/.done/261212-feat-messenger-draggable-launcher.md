---
title: "메신저 플로팅 버튼을 좌하단에서 시작하고 배치별로 위치 기억"
related:
  261205-feat-companion-brain-remote-chat-toggle: "Preserve the docked controls and coupled gear and remote visibility from (2342)."
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8de7b97c732d775c
sage-review-completeness-reviewed: 8de7b97c732d775c
completed: 2026-12-12
---

# Draggable floating Companion Messenger launcher

## Background

The undocked launcher can cover the board toolbar at the upper right. The earlier fixed lower-left placement covered the composer when the conversation started at the left edge (358e4ffb1481). The owner wants a movable launcher that starts at the lower left in both layouts.

In `agents-plugin-tool/internal/wsdashboard/assets/`, find `railDocked`, `want` and `placePopup` in `dashboard-companion-messenger-host.js`. At f6306e8c19 lines 145–182 select the rail or the upper-right fallback. The old float commentary and above-only popup branch at 219–233 do not describe an active choice. The 1600px rail condition differs from the automatic 1100px and explicit 760px split thresholds in `dashboard-layout.css` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css#L109-L119). The launcher lives in the shell while the board, dial and composer belong to the active session frame. See `testdata/companion-narrow-entry.browser.cjs` (42–64) for coordinate translation.

## Decisions

- (3549)=a. When the messenger launcher is undocked, retain the blue 44×44px button and unread badge. In a two-column session start at the lower left of the **right board**, above the bottom bar and clear of the microphone, composer, toolbar and dial. Enable dragging, remember its position in `localStorage`, clamp on resize and let the popup open above, below, left or right according to available space.
  - Rejected: fixed floating placement, a small bottom-bar slot and an upper-right toolbar adjustment. The owner chose to keep a full-sized button that can be moved away from content.
- (3575)=a. In floating mode show only the launcher and badge. Keep both the settings gear and remote-binding phone control hidden there. Preserve existing popup settings access and docked controls.
  - Rejected: moving a permanent auxiliary group with the button or adding new popup controls. Keep the floating footprint small.
- (3576)=a with the owner's explicit correction. One-column sessions also support dragging and start at the **lower left**. Keep one- and two-column preferences separate.
  - Rejected: the proposed upper-right start and the fixed one-column fallback. Both layouts should start on the left.
- (3578)=ok. Track this work as one standalone feature ticket (`feat`) with one phase and dedicated ticket commits. The new launcher entry-position contract requires Ticket under the Delegate gate, and the behavior forms one independently verifiable slice with no epic dependency.
- (3579)=ok. Anchor defaults to measured visible content in shell coordinates, with temporary clamping that preserves each saved layout preference. In one-column mode start at the left edge just above the composer and nearby controls, or above the bottom bar if no composer is visible; in two-column mode start at the lower-left corner of the visible right board. Recalculate on frame, layout and size changes (including composer growth) without polling. Preserve the original preferred position through temporary viewport clamps and docking transitions. Store validated one- and two-column layout entries separately outside the popup size key; ignore malformed or unavailable storage and remain usable in memory. Compatibility tier T0: the current host (`dashboard-companion-messenger-host.js:145–182`) does not consume launcher coordinates and the existing size reader/writer (`dashboard-companion-messenger-resize.js:47–86`) uses only the size preference, so older builds ignore the new key and leave it available on return.
  - Rejected: width-only layout rules (explicit split, forced tabs and the rail have different thresholds) and overwriting saved coordinates during temporary viewport clamping.
- (3580)=ok. Distinguish drag from click activation using a movement threshold, pointer capture and cancellation handling, saving only committed changes. On Escape, pointer cancellation, unexpected capture loss, blur or layout teardown discard the pending move and release handlers. Preserve focus and existing keyboard activation; while the launcher is focused use arrow keys for movement and Home to reset the current layout to its default, following the messenger resize precedent. Reposition an open popup with its anchor, preferring a side with room and constraining it to visible bounds when none fits.
  - Rejected: per-move storage writes (which risk accidental toggles and persisting partial moves).
- (3581)=a. In two-column mode allow dragging the launcher across both columns inside the shell content area, clear of fixed bars (while keeping the starting anchor at the lower left of the right board).
  - Rejected: b (restricting drag to the right board area only), which leaves less room to clear content on a narrow board.
- (3594)=ok. supersedes 358e4ffb1481: replace the undocked top-chrome fallback for overlay/collapsed rails with measured, draggable lower-left defaults that keep composer clearance; the persistent rail footer slot and wide expanded docking stay.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Keep the existing choice of whether to show a launcher at all. Preserve Home's rail slot, wide expanded rail docking, scenery ownership, the avatar takeover and Companion off. Preserve remote-binding behavior per `261205-feat-companion-brain-remote-chat-toggle` decision (2342). The new floating placement replaces the old undocked top placement for this visibility rule.
- Keep popup sizing preferences independent of launcher placement. Preserve the existing mobile sheet behavior and shortcuts. No changes to chat, pairing or daemon protocols.
- Apply the matching conventions in `ai-docs/manuals/`: `shipped-surface-boundary.md`, `release-compatibility.md`, `performance.md`, `testing.md`, `dashboard-style.md`, `frontend-typescript.md` and `live-ui-workflow.md`. Author new independent logic in strict TypeScript under `agents-plugin-tool/frontend/src/`. Keep classic host integration narrow and generated bundles untracked. Retire the obsolete float comments and dead placement logic when replacing the fallback.
- Use the existing-surface workflow (2869). Build before any live-source swap. An agent-triggered swap requires explicit owner approval under (2870). Without it, prepare the build and provide the exact swap command. No separate approved visual mockup.

## Prior Art

- `dashboard-companion-messenger-resize.js` for persisted preferences, clamp, pointer capture and cancellation. `dashboard-companion-stage-geometry.js` for cancellation and keyboard handling.
- `dashboard-companion-messenger-md.js` for beside-anchor geometry. `dashboard-companion-messenger-host.css` for the 44px control and auxiliary visibility.

## Prior Decisions

- 7ea4b1b587 (2026-12-08, commit): "Fix: the entry still wants 'rail' and rides inside the slot" — bearing: constrains
- 358e4ffb1481 (2026-12-05, commit): "Companion entry remains in the persistent rail footer; overlay/collapsed rails use existing top chrome after Chromium exposed the old fixed fallback overlapping the composer." — bearing: constrains
- c2d7974a7e (2026-11-30, commit): "entry is a body child at place float, no native title, label body_open/body_close, popup opens above the entry" — bearing: supports
- 30937125f0 (2026-11-29, commit): "Shared composer is a standalone global in mentionParts (inlined into compact iframe and companion bundle)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 changes frontend/src logic, classic messenger host assets and existing browser tests under agents-plugin-tool/ |
| scope.surface | cross-module | Shell entry measures active session frame geometry and repositions the shared Messenger popup |
| scope.new_public_symbol | unknown | New TypeScript logic is required; its exported integration symbols are unspecified |
| scope.new_type_contract | yes | Decision 3579 requires validated separate one-column and two-column persisted position entries under a new storage key |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/frontend-companion-messenger-host.test.js; testdata/companion-narrow-entry.browser.cjs; testdata/companion-messenger-level.browser.cjs |
| complexity.reuse_points | confirmed | dashboard-companion-messenger-resize.js readStored, preferred sizing, cancellation and keyboard handlers; dashboard-companion-messenger-md.js computePopupRect |
| complexity.side_effect_risk | moderate | Pointer capture, focus, popup anchoring and persisted preferences span shell/frame lifecycle transitions |
| risk.correctness | high | Coordinate translation, temporary clamp preservation and click suppression must survive layout and docking changes |
| risk.fit | moderate | Existing shell entry must integrate new strict TypeScript geometry while preserving rail and scenery ownership |
| risk.test | high | Requires Chromium hit testing across layouts plus drag cancellation, persistence and remote-toggle regression coverage |
| risk.security_or_contract | moderate | Preserve decision 2342 coupled gear/remote visibility and independent T0 storage without changing pairing protocols |

## Phases

### Phase 1: Move, remember and reopen the undocked launcher

Deliver the launcher and its popup together. Use the visible layout, including explicit split and forced tabs. Allow dragging within the shell content area clear of fixed bars across both columns in two-column mode, while keeping the control usable across active frame changes, rail collapse, resize and reload. Preserve a click or keyboard activation as a single toggle and ensure completing a drag never toggles the popup.

Verification:

- Exercise the geometry and interaction with frontend tests, including click versus drag, cancellation (Escape, pointer cancel, capture loss, blur, teardown), arrow-key movement and Home reset, independent saved positions, resizing with temporary clamp preservation, missing or unusable storage, four popup directions and constrained viewports. Run frontend verification and build. Update the affected classic host and messenger tests without relaxing unrelated assertions.
- Extend Chromium coverage under `internal/wsdashboard/testdata/` including `companion-narrow-entry.browser.cjs` and `companion-messenger-level.browser.cjs`. Update old top-placement expectations where superseded. Preserve composer dimensions and hit testing. Test one column on narrow screens, manual split from 760px, automatic two-column at 1280px (above the 1100px threshold in agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css#L115-L119), forced tabs, a collapsed rail at 1680px, expanded dock, Home and avatar takeover.
- Assert actual shell and frame rectangles and hit targets at the defaults, including the microphone, send button, dial, board toolbar and bottom bar. Verify dragging across the two-column divider within shell content bounds clear of fixed bars, reload persistence, resize, frame changes and dock transitions. Check popup visibility, unread badge and both auxiliary controls in floating and docked states. Exercise remote-toggle regression coverage. Run routine Go and Playwright checks on w5090 via `exec.locked`. Record executed tests, warnings, skips and results.
- After integration and a verified live reload, request the owner's visual check for both starting positions, dragging, re-entry and popup placement.

### Result (ecf5c0b98a) - 2026-12-12

- **Landed:**
  - `a5ea02638d` — Added strict TypeScript module `agents-plugin-tool/frontend/src/companion-launcher.ts` (and `companion-launcher.test.ts`), bundled as `companion-launcher-classic.mjs` via `frontend/build.mjs` and prepended onto `CompanionScript` via `readWithWordNavFor` in `internal/wsdashboard/pages.go` (covered by `companion_launcher_assets_test.go`). Replaced undocked `data-place="top"` with draggable `data-place="float"` in `dashboard-companion-messenger-host.js` and `.css`: measured lower-left defaults for one-column (`single`, above visible composer or `#shell-bottom`) and two-column (`split`, lower-left of visible right board `#bcol`, clear of mic/send/composer/toolbar/dial), cross-column dragging within shell content bounds clear of fixed bars, separate validated `single`/`split` preferences in `ws.companion.launcher.position` (T0, independent of `ws.companion.messenger.size`) preserved across temporary clamping and docking, 6px drag threshold with pointer capture and cancellation (`Escape`, `pointercancel`, `lostpointercapture`, `blur`, teardown), Arrow/Shift+Arrow movement and `Home` reset, 4-direction popup placement (`above`/`below`/`right`/`left` with constrained fallback), and hidden gear + remote controls while floating while preserving docked rail/Home/scenery/avatar-takeover/remote-toggle behavior. Updated classic VM and Chromium browser tests.
  - `5d06edc79b` — Fixed `S.brainFrameLoaded` / `about:blank` / `contentWindow.focus()` Settings shortcut focus timing in `dashboard-companion-messenger-control.js` and `dashboard-companion-messenger.js` so `TestSettingsSideChatBrowser/messenger` passes reliably alongside the launcher changes.
  - `ecf5c0b98a` — Resolved both lite-review Important findings: disconnected active frame `MutationObserver`/`ResizeObserver` and `load` listener immediately on leaving floating mode (`clearFrameWatch()` in `dashboard-companion-messenger-host.js`), and held post-cancellation click suppression until the initiating pointer actually releases (`armSuppressUntilRelease()` in `companion-launcher.ts`), with unit and Chromium regression tests.
- **Verification:**
  - Local `cd agents-plugin-tool/frontend && node build.mjs && npm run verify`: pass (61 bundles built including `companion-launcher-classic.mjs`; strict `tsc` clean; 3201 tests: 3198 pass, 0 fail, 3 skipped; 0 warnings).
  - Local `cd agents-plugin-tool/internal/wsdashboard && node --test frontend-companion-messenger-host.test.js frontend-companion-narrow-entry.test.js testdata/settings-side-chat.test.cjs`: pass (36/36 pass, 0 fail, 0 skipped, 0 warnings).
  - Remote `w5090` (`ws/exec.locked`): `node frontend/build.mjs --install && python3 scripts/generate-package-assets.py` + `go test -v -count=1 ./internal/wsdashboard -run "TestDashboardAssetSourceAssembly|TestReadWithWordNavServesCompanionLauncher|TestCompanionLauncherShipsInCompanionBundle|TestCompanionRemoteGeneratedAssetDevRoot|TestCompanionStageWindowAssetRoute"` (all pass, 0 skips) + `go test -v -count=1 -tags browser -timeout=30m ./internal/wsdashboard -run "TestCompanionNarrowEntryBrowser|TestCompanionMessengerLevelBrowser|TestCompanionMessengerPolishBrowser|TestCompanionRemoteToggleBrowser|TestDaemonConfirmInlineBrowser|TestSettingsSideChatBrowser"` (all 6 suites pass across dark/light, messenger/avatar-nopack/off, 0 skips) + `GOOS=windows go vet ./internal/wsdashboard/...` (pass, 0 warnings).
- **Decisions & follow-up:**
  - Storage key `ws.companion.launcher.position` (`{ single?: { x, y }, split?: { x, y } }`) remains T0 and strictly separate from `ws.companion.messenger.size`.
  - Live-source swap (`POST /api/dev/live-source/swap`) was not triggered automatically per (2870); local frontend build is ready for owner-approved swap and visual verification of both starting positions, dragging, re-entry, and 4-direction popup placement.
