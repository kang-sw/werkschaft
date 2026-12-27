---
title: "캡처 오버레이 Electron 하네스 Windows 화면 좌표 이식"
related:
  261225-feat-capture-overlay-clipboard-copy-and-paste-restore: origin; lead decision (8054) gated macOS-hardcoded geometry on win32
  261216-bug-electron-reload-will-prevent-unload-and-draft-guard: edits the same harness file (window-camera.electron.cjs, 4.source-close-frozen Leave workaround); no landing order
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 42886c57717bebe4
sage-review-completeness-reviewed: 42886c57717bebe4
promoted: 2026-12-26
completed: 2026-12-26
---

# Port the capture overlay real-Electron harness geometry checks to Windows

## Background

The capture overlay real-Electron acceptance harness asserts window and crop geometry with values hardcoded for the macOS display (search `window-camera.electron.cjs` for `macGeometry`; the step 4 secondary-display zoom/crop assertions in `applySecondary()`). On the ThinkPad Windows 11 host at 125% display scale, the step 4 secondary viewport measured 577x578 CSS px at zoom 1.25 (902x903 device px) where the macOS constants expect 576x576, so the harness reports `NOT-RUN 4.secondary-zoom-crop-geometry` in place of `PASS 4.secondary-zoom-crop-pinned-ack-retry`. The product behaviour was correct: the step-1, step-2, step-6 clipboard-copy and `4.stale-apply` checks passed on real Electron at `0e16fb9910`.

Lead decision (8054), 2026-12-25, accepted the ticket's surface evidence and had the origin ticket gate only the macOS-hardcoded geometry assertions on win32 as an explicit `not-run (mac-geometry)` result, never a silent pass. Product failures still block. This ticket removes that gate by making the geometry expectations platform-correct.

Host rule: windowed Electron runs happen on the ThinkPad interactive session, never on the Home Mac (machine rule `rule.no-windowed-electron-on-home-mac`). Code moves to the ThinkPad by git bundle or archive at a verified OID, never by pushing to origin.

## Decisions

- **(8138) Derive expected geometry at runtime from Electron display metrics (`(7602)=ok`):** Confirmed by Owner. Compute expected geometry at runtime from Electron display metrics (`scaleFactor`, work area, window content bounds) and assert relationships and tolerances. *Rejected:* per-OS constant tables (tables break on each new display scale or host, while derived expectations follow the display the test actually runs on).
- **(8139) Windows acceptance matrix covers 100%, 125%, and 150% display scaling (`(7603)=b`):** Confirmed by Owner. Verify on the ThinkPad interactive session at 100%, 125%, and 150% display scales, temporarily switching the ThinkPad display scale during the run and restoring the original ThinkPad display scale afterward (superseding `(8054)`'s no-settings-change default for this ticket's acceptance run only). *Rejected:* `(8139)` (a) testing only the ThinkPad's current 125% display scale.
- **(8140) Placement (`(7604)=ok`):** Confirmed by Owner. Standalone `todo/` backlog chore, stem `261226-chore-capture-overlay-windows-harness-geometry`, related to `261225-feat-capture-overlay-clipboard-copy-and-paste-restore` (`.done`; not a child because the origin landed with the explicit not-run gate under `(8042)`/`(8054)`).
- **(8180) macOS verification via a headless derivation unit test (`(7623)=a`):** Confirmed by Owner. Extract the expectation derivation into a pure helper used by the harness and verify it with a headless `node:test` under `desktop/test/` fed the recorded macOS metrics (scaleFactor 2, 720x720 / 1100x720 content at zoom 1.25 -> 576x576, [880,576], rect {40,96,128,64}, 128x64 * density) and the measured Windows 125% metrics (902x903 device px -> 577x578 CSS). No live macOS Electron run (`rule.no-windowed-electron-on-home-mac`). *Rejected:* (b) one Owner-supervised windowed Home Mac run; (c) a Linux Electron run under a virtual display on `wsl-build` as the non-Windows proxy.
- **(8182) Derivation inputs, tolerance and drag inputs:** Auto-confirmed (technical, design review). Derive expected viewports, preview offset, drag inputs and crop rect/size together from native metrics (`getContentBounds()`, the matching display's `scaleFactor` and work area) and the applied zoom, never from the renderer-measured viewport or rect under assertion. Tolerance: at most 1 CSS px from the derived value to absorb fractional device-px rounding; exact when the inputs are integer at the scale (the macOS scaleFactor 2 unit case). *Rejected:* deriving from the measured viewport (circular) and a fixed tolerance against the macOS constants (Windows 125% measured 578 against 576).
- **(8181) Retire only the mac-geometry gate symbols; keep the generic not-run reporting:** Auto-confirmed (technical). Remove `MAC_GEOMETRY`, `macGeometry`, the two `if (macGeometry)` guards in `applySecondary()`, and its `skipped('4.secondary-zoom-crop-geometry', ...)` branch so the step always reports `pass('4.secondary-zoom-crop-pinned-ack-retry', ...)`. Keep the platform-neutral `notRun` array, `skipped()` helper, `checks.json` `notRun` field, and the `ACCEPTANCE INCOMPLETE` exit-2 path. *Rejected:* deleting the not-run plumbing too, because it is the `(8054)` mechanism that keeps any future platform gate explicit (never a silent pass) and the `checks.json` evidence shape stays stable at no runtime cost.

## Constraints

- Test-harness change only; no product behaviour change. Keep every non-geometry assertion and the existing macOS expectations passing.
- Remove the win32 `not-run (mac-geometry)` gate only once the Windows expectations pass on real Electron across the settled 100%, 125%, and 150% matrix; no silent skips.
- Read `ai-docs/manuals/frontend-authoring.md`, `live-ui-workflow.md` and `testing.md` before editing; JS waits are condition-based only.
- After any ThinkPad run, restore host state (original display scale, clipboard, scheduled tasks, git `safe.directory` entries) and record evidence.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 4ddf75a126 (2026-12-25, commit): "Step 4 secondary geometry (576x576 secondary, [880,576] main, crop rect {40,96,128,64}, 128*density size) assumes macOS window metrics; Windows 125% scale rounds content to 902x903 px (577x578 CSS at zoom 1.25)." — bearing: supports
- 4ddf75a126 (2026-12-25, commit): "finish() writes notRun into checks.json and, when any check was not run, prints 'ACCEPTANCE INCOMPLETE ...' and exits 2, so the Go wrapper fails explicitly; darwin/linux behaviour is unchanged (macGeometry true)." — bearing: constrains
- 2caed42b85 (2026-12-26, commit): "real-Electron evidence green on ThinkPad win32 125% (3 consecutive full runs, 38 checks, 1 NOT-RUN 4.secondary-zoom-crop-geometry mac-geometry per (8054); harness port filed 261226-chore-capture-overlay-windows-harness-geometry)." — bearing: supports
- 2caed42b85 (2026-12-26, commit): "No Mac windowed Electron (Owner directive)." — bearing: constrains
- b0e3e2dd82 (2026-12-26, commit): "The wrapper now drops only the first camera-ack and reinstates the native postMessage immediately; later acks travel natively (e.source === receiver)" — bearing: constrains
- 261216-bug-electron-reload-will-prevent-unload-and-draft-guard (2026-12-26, Constraints): "Do not loosen the capture-overlay harness `knownVeto()` check; once this lands, the `(8141)` harness Leave confirmation for `4.source-close-frozen` should be removable" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/test/acceptance/window-camera.electron.cjs plus a test-only derivation helper and a new desktop/test/*.test.cjs per (8180) |
| scope.surface | internal | test harness only; no product, IPC, preload or release-compat symbol touched |
| scope.new_public_symbol | no | none; harness-local helpers only |
| scope.new_type_contract | no | none; checks.json shape and the ACCEPTANCE PASS marker the Go wrapper greps stay unchanged |
| scope.test_surface | new-files | new desktop/test/*.test.cjs picked up by the desktop npm test glob test/*.test.cjs (desktop/package.json#L9); window-camera.electron.cjs run by TestWindowCameraElectronAcceptance (internal/wsdashboard/window_camera_electron_browser_test.go#L36-L91); TestJSTestwaitRatchet scans desktop/test/** |
| complexity.reuse_points | confirmed | screen already destructured from electron in runElectron (window-camera.electron.cjs#L81); devicePixelRatio already read (#L641); drag() zoom conversion (#L479-L486); Electron screen.getDisplayMatching and BrowserWindow.getContentBounds |
| complexity.side_effect_risk | moderate | acceptance run switches the ThinkPad display scale across 100/125/150 and must restore it plus clipboard, scheduled tasks and safe.directory; no product code change |
| risk.correctness | moderate | derivation must reproduce the macOS constants exactly while tolerating Windows fractional rounding 902x903 px to 577x578 CSS; ThinkPad resolution unrecorded so a 1100x720 window may be work-area clamped at 150% |
| risk.fit | low | gate is confined to window-camera.electron.cjs#L91-L96, #L586-L589, #L642-L645, #L660-L662; no other macGeometry use |
| risk.test | high | macOS covered only by the (8180) headless derivation test, no live macOS Electron run; Windows matrix needs remote interactive display-scale switching with no existing script |
| risk.security_or_contract | low | test-only; Go wrapper contract (ACCEPTANCE PASS marker, window_camera_electron_browser_test.go#L85-L90) unchanged |

## Phases

### Phase 1: Platform-correct geometry expectations

Replace the hardcoded macOS geometry in the step 4 secondary-display zoom/crop checks (`applySecondary()`: the secondary viewport, main viewport, crop rect and crop image size assertions; no later step is mac-geometry-gated) with expectations derived from runtime display metrics per `(8138)`, computed by a pure test-only helper under `desktop/test/` (never `desktop/electron/`) that the harness calls, then remove the win32 gate per `(8181)`. The hardcoded `drag(192, 96, 320, 160)` inputs in `applySecondary()` derive together with the expected rect per `(8182)`. Record the measured content bounds, work area and `scaleFactor` in the check detail; if the work area clamps a window at a given scale, the expectation follows the clamped bounds and the clamp is reported in that detail, never silently accepted.

Verification:

- macOS per `(8180)`: a headless `node:test` file under `desktop/test/` (matched by the desktop `npm test` glob) asserts the helper reproduces the recorded macOS constants (scaleFactor 2: 576x576 secondary, [880,576] main, rect {40,96,128,64}, 128x64 * density) and accepts the measured Windows 125% metrics (902x903 device px -> 577x578 CSS); no live macOS Electron run.
- Windows per `(8139)`: full real-Electron acceptance on the ThinkPad interactive session at 100%, 125%, and 150% display scaling, each ending `ACCEPTANCE PASS` with `4.secondary-zoom-crop-pinned-ack-retry` passed and an empty `notRun`; record the original ThinkPad display scale before the first switch and restore it on every exit path (including a failed run or dropped SSH session, e.g. restore in `finally` plus a scheduled-task safety net), then record the restored scale in evidence.
- Desktop `npm test` and `TestJSTestwaitRatchet` stay green.

Report each step pass/fail per scale with evidence paths.

### Result (75e03e6e6d) - 2026-12-26

Landed (test-only, `agents-plugin-tool/desktop/test/`):

- `acceptance/window-camera-geometry.cjs` (e426cf48e6): pure helper `deriveSecondaryCrop({main, secondary, zoom, target?})` / `compareSecondaryCrop(derived, measured)` deriving the drag inputs, secondary/main viewports, crop rect and crop image size from native content bounds, work area and `scaleFactor` plus the applied zoom (`(8138)`, `(8182)`); exact at integral density, 1 CSS px tolerance otherwise.
- `window-camera-geometry.test.cjs` (7d288c41f4): 9 headless `node:test` cases pinning the macOS constants and accepting the measured Windows 125% metrics (`(8180)`).
- `acceptance/window-camera.electron.cjs`: helper wired into `applySecondary()`; check detail records requested/measured content bounds, work area, `scaleFactor` and `clamped`; `MAC_GEOMETRY`/`macGeometry` gate and its skipped branch removed, `notRun`/exit-2 plumbing kept (`(8181)`, 7d288c41f4). 5.T0 peer full-capture size now uses the exact `visualViewport` (80fa9d535d; fixed a 603 vs 602 mismatch under the 150% work-area clamp). Per lead `(8308)`, the staleApply `retired receiver` wait null-safes `#camera` and treats only an `executeJavaScript` "Script failed to execute" rejection during shell navigation as not-yet, still bounded by the shared deadline with both conditions required (75e03e6e6d); this mid-navigation stall had blocked 125%/150% before step 4.
- develop merged twice (12eb007b15 for feb211ee01 leave guard, conflict resolved keeping `requestedSize` and `leaveGuard` wiring; 3b66e8c524 for 3dfc76cf61).

Verification:

- Local (Home Mac, at 75e03e6e6d): `node --check` on the harness ok; `node --test test/window-camera-geometry.test.cjs` 9/9; desktop `npm test` 1256 tests / 1250 pass / 0 fail / 6 skipped, 0 warnings; `go test ./internal/frontendcontract -run '^TestJSTestwaitRatchet$'` ok; acceptance SKIP path without `WS_ELECTRON_ACCEPTANCE` ok. No live macOS Electron run (`(8180)`).
- ThinkPad Windows interactive session (attempt 4, OID 75e03e6e6d verified, merged harness incl. leave-guard steps), original scale 125% recorded, restore in `finally` plus scheduled-task safety net:
  - 100%: ACCEPTANCE PASS 42 named checks; `4.secondary-zoom-crop-pinned-ack-retry` exact (tolerance 0), rect {40,96,128,64}, size [160,80], unclamped.
  - 125%: ACCEPTANCE PASS 42; density 1.5625, tolerance 1; derived rect {39,95,129,66} vs measured {39,95,130,66}, size [201,101], viewports 577x578 / [883,578], unclamped.
  - 150%: ACCEPTANCE PASS 42; work area 1280x672 clamps both windows (requested 1100x720 / 720x720 -> 1100x636 / 720x636 DIP, `clamped: true` in detail); density 1.875, tolerance 1; rect {40,95,129,66}, size [241,121]; 5.T0 passed.
  - Restored scale 125% (read back 125, AppliedDPI 120); clipboard unchanged (empty before and after). Earlier attempts 2-3 at prior heads: 100% passed, 125%/150% hit the retired-receiver stall fixed above. Logs kept locally (attempts 2-4); the ThinkPad clone and evidence were deleted after the run per lead.
- Review: lite (`code-review-lite`, medium) over 3dfc76cf61..75e03e6e6d clean, receipt recorded; one Minor: the tolerance applies to all compared values once any input is inexact (lead decision `(8182)`).
