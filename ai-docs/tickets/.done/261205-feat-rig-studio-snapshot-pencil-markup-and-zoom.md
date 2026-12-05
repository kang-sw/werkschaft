---
title: "Rig Studio 4-View 스냅샷 연필 마킹·줌 후 AI 채팅 첨부"
related:
  261205-refactor-rig-studio-single-row-toolbar-and-popover-layout: "prerequisite: owns the single-row viewport toolbar where the `마킹` button lands beside `4분할` and `인스펙터`"
  261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness: "prerequisite: Phase 1 foundation providing the 4-View offscreen capture, upload route, and chat attach-ref bridge reused here"
  261205-feat-rig-studio-multiframe-sequence-capture: "sibling: agent-only capture extension; its upload metadata grammar is reused unchanged"
blocked-by: 261205-refactor-rig-studio-single-row-toolbar-and-popover-layout
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b2c405e9b54e841a
sage-review-completeness-reviewed: b2c405e9b54e841a
completed: 2026-12-06
---

# Rig Studio 4-View Snapshot Pencil Markup & Zoom

## Background

Today the `4분할` button renders one 1024x1024 four-tile PNG and stages it in the AI Studio chat composer, but the user cannot point at anything on it. Explaining "this hand position, here" costs a paragraph of text. The owner asked for a freeze-frame markup mode: freeze the 4-View sheet, draw on it with a pencil, zoom and pan to mark precisely, then attach the annotated PNG to the chat.

The owner approved a live interactive mockup (`(2392)=a`, `(2393)=a`, v2 zoom feedback, `(2412)=ok`) at `ai-docs/assets/mockups/261205/rig-studio-capture-markup/` (`index.html`, `styles.css`, `tokens.css`, `app.js`, `mock-api.js`; committed on `develop` at `46186781c`). It is the exact UX and interaction spec; this ticket ports it onto the live Rig Studio.

## Decisions

1. **Freeze-frame markup mode, toolbar entry (`(2392)=a`, owner policy):** a `마킹` button sits in the viewport toolbar right beside `4분할` and `인스펙터` (mockup `index.html` `data-act="markup"`). Entering freezes a 4-View snapshot; the live stage never receives drawing events, and the frozen bitmap and ink layer have independent lifetimes (mockup `app.js` comment above `inkActive`). Rejected: drawing directly over the live WebGL viewport (orbit/gizmo input conflicts, and the picture would not be a stable referent).

2. **Tool palette (`(2393)=a`, owner policy):** a left floating vertical palette with Pencil (`P`, also `B`), four colors (Black `#18181b`, Red `#ef4444`, Green `#22c55e`, Blue `#3b82f6`; default Red; the approved mockup's `index.html` swatches are authoritative, so Black is `#18181b`, not the `#111827` that appeared in the task brief - `(2423)`, technical), a fixed stroke of 3.5 CSS px scaled to canvas pixels (no brush-size slider), an ink-only Eraser (`E`, `destination-out` on the ink canvas, 36 px, never touches the snapshot canvas), Undo (`Cmd/Ctrl+Z`), and Clear All. Rejected: brush-size slider, shapes/text tools (not requested).

3. **Smooth cursor-anchored zoom and clamped pan (owner v2 feedback, `(2412)=ok`):** zoom 100%-400%; trackpad pinch (`wheel` with `ctrlKey`, plus Safari `gesturestart/change/end`), mouse wheel, top floating-bar `-`/`+` buttons and `-`/`+`/`=` keys; animated toward a goal transform (mockup `animateZoom`, 0.24 easing); panning only while zoomed via `Space`+drag, middle-button drag, or right-button drag with the context menu suppressed; the pan is clamped so the sheet never leaves the stage (`clampView`); a top-bar `NNN% ↺` badge (hidden at <=101%) and the `0` key return to 100%. Pencil/eraser input maps screen to canvas through `getBoundingClientRect()` of the transformed `#ink` (mockup `point()`), so strokes land correctly while zoomed and panned, and the stroke width divides out the zoom scale. Zoom and pan reset immediately on Cancel, Attach, and any exit. Zoom is ignored while a stroke, a pan, or an attach is in flight.

4. **Snapshot source is the existing `captureQuad` (technical, `(2416)`):** on entry, call `S.stage.getCaptureInputs()` (`dashboard-companion-rig-studio-stage.js`, `getCaptureInputs()`), run `captureQuad` (`quad-capture.ts`) after the shared queue's `options.prepare()` and with the same evaluator, labels, clip key, and playhead as the manual `4분할` path (`capture-controller.ts` `captureSequence` call, single quad), so the frozen sheet shows exactly the pose `4분할` would produce; props visible, and draw the resulting PNG blob into the snapshot canvas. `captureQuad` already renders all four tiles offscreen (Current Perspective / Front / Side / Top, perspective tile letterboxed to the live camera), hides editor helpers, and restores the stage, so there is no single-viewport fallback to build: when `getCaptureInputs()` returns nothing, show the existing `capture.unavailable` text and do not enter the mode. Rejected: screenshotting the live canvas (would include gizmos and joint dots, and only one view); a separate renderer path.

5. **Attach composites base + ink and reuses the manual upload (technical, `(2417)`):** `첨부` (`Enter`) draws the snapshot canvas then the ink canvas into one 1024x1024 canvas, encodes PNG, and passes `{ blob, width: 1024, height: 1024, hideProps: false, focusSource }` to the existing `uploadStudioCapture` (mode `single`, view `quad`), then posts the existing `wsCompanionCompact: "attach-ref"` message to the studio chat frame, so the composer shows the removable thumbnail and the user sends it with a prompt through the unchanged chat path. Attach never dispatches a chat turn (same contract as `mountStudioCapture`). If `studioChatAvailable` is false, fall back to the existing `showCapturePreview` (download) as the manual path does, and exit markup mode. Attach re-checks the `valid()` pack/reply guard and, if the pack or reply changed during the session, exits the mode without uploading. At entry, if the chat is unavailable or collapsed (`studioChatAvailable` false, e.g. `.rsa-chat-collapsed` below 1100px), expand the chat panel first when it is merely collapsed; if it is otherwise unavailable, still enter the mode and rely on the download-preview fallback at attach. On upload failure keep the mode, the ink, and the zoom, re-enable `첨부`, and surface the error through the existing error path. The 1024 px size equals the existing capture size, under the composer's 8-image / 10 MiB limits (`dashboard-composer-images.js` `IMG_MAX`, `IMG_BYTES`). Rejected: a new HTTP route or a new multipart field for annotated captures.

6. **Wiring avoids `workspace.ts` and shares the capture queue (technical, `(2418)`):** `workspace.ts` is already 42,634 bytes, over the 40,960-byte cap, so no lines are added to it. A new `markup-controller.ts` is mounted from `mountStudioCapture` (`capture-controller.ts`, 11,854 bytes), which owns `prepare()`, the pack/reply `valid()` guard, the serial `work` queue, and the upload/attach step; the freeze runs through that same queue so it cannot interleave with a manual or agent capture, and `#btnQuadCapture` plus the `마킹` button stay disabled while a capture or markup session is active. Agent-requested SSE `studio-capture` commands keep rendering offscreen and never touch the overlay. Pure logic lives in separately testable modules: `markup-zoom.ts` (clamp, anchored zoom math, wheel/gesture normalization) and `markup-ink.ts` (screen-to-canvas mapping, segment drawing, bounded undo history). Each new or modified file stays under 40,960 bytes with LF endings. Rejected: adding the controller to `workspace.ts`, or one monolithic module.

7. **Keyboard isolation (technical, `(2419)`):** while active, a capture-phase `keydown` handler consumes the markup keys (`P`/`B`/`E`/`Enter`/`Escape`/`Cmd|Ctrl+Z`, `Space`, `0`, `+`/`=`/`-`, as in the mockup) and, unlike the mockup, also swallows every other unmodified key (`W`, `K`, `I`, `R`, ...) with `stopImmediatePropagation`, ignoring only input/textarea/select targets and the browser-owned chords (copy/cut/paste/select-all, reload, find, print, devtools, tab/window management). Every other Ctrl/Cmd chord is consumed, including `Cmd|Ctrl+Shift+Z`, `Ctrl+Y` (the legacy handler's redo, `dashboard-companion-rig-studio.js` document keydown near L884-L904) and `Cmd|Ctrl+S` (save), so editor history and saves cannot change under the frozen sheet. The mockup's consumed-key list alone would leave the toolbar's `W` and `K` live (`toolbar.ts#L56-L62`; `canUseStudioShortcut` has no markup-overlay guard, `shortcuts.ts#L2-L9`), letting the editor key a frame or change transform mode under the frozen sheet. Keys, pointer handlers, the `Space` held flag, and the `blur` reset are detached on exit. Rejected: consume-list only (leaves `W`/`K` active); relying on `canUseStudioShortcut`'s `dialog[open]` guard, which would require turning the overlay into a modal dialog and would not stop capture-phase conflicts. Verification asserts `W`, `K`, undo/redo chords, and `Cmd|Ctrl+S` under the overlay change nothing.

8. **Undo memory is bounded and released (technical, `(2420)`):** keep the mockup's 20-entry `ImageData` history (4 MiB per 1024x1024 entry, 80 MiB worst case) and drop the whole history, both canvases, and the decoded bitmap on exit. Rejected: unbounded history; vector stroke replay (more code for no owner-visible gain).

9. **Compatibility Tier T0 (technical, `(2421)`):** frontend behavior plus Go CSS asset assembly (agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go#L128-L132). The upload reuses `POST /api/companion/studio/capture` with `mode=single`, `view=quad` (`companion_studio_capture.go` field validation, `mode` accepted as `single`/`sequence`), a PNG within the server's 8 MiB (`companionStudioCaptureMax`) and 4096 px (`png.DecodeConfig` check) limits. No MCP tool schema, SSE event, HTTP route, store shape, or manifest field changes; `studio.capture` agent behavior is unchanged. Additive 11-locale `wsi18n` keys only.

10. **Styles live in a new CSS file (technical, `(2422)`):** add `dashboard-companion-rig-studio-markup.css`, appended in the existing CSS assembly (`companion_rig_studio.go`, where `dashboard-companion-rig-studio-author.css` is appended), instead of growing `dashboard-companion-rig-studio-author.css` (24,049 bytes), which the toolbar refactor reworks heavily. Follows `ai-docs/manuals/dashboard-style.md` (borderless tonal surfaces, existing `--wb-*` tokens, monochrome icons). The overlay DOM is built by `markup-controller.ts`; only the `마킹` button is added to `companion-rig-studio.tmpl`. Rejected: appending to the author CSS (merge conflicts with the blocking refactor).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- **Landing order:** do not dispatch before `261205-refactor-rig-studio-single-row-toolbar-and-popover-layout` is in `.done/` (`blocked-by`). Place the `마킹` button in that refactor's `4분할` / `인스펙터` toolbar group (pending 261205-refactor-rig-studio-single-row-toolbar-and-popover-layout); do not reintroduce the old `#studioViewportToolbar` row layout.
- **40 KiB cap, LF endings:** every new or modified file stays strictly under 40,960 bytes. `workspace.ts` is already over and must not grow.
- **Strict 11-locale `wsi18n` parity** (`internal/wsi18n/tables/*.json`): every new key (button, tool tooltips, color names, zoom labels, help line, attach states, preview header) exists in all 11 tables with `TestEveryUsedKeyIsInTheEnglishTable` and `TestEveryEnglishKeyIsUsed` passing.
- Out of scope: shapes/text/brush-size, markup of the `소품 숨기고` (no-props) variant, multi-image sessions, touch multi-finger pan (pinch zoom via `gesture*`/`ctrlKey` wheel only), persisting ink across sessions, changes to agent `studio.capture`.
- Performance (`ai-docs/manuals/performance.md`): no per-pointermove allocation beyond the coalesced event loop; zoom animation runs only while the goal differs from the current transform.

## Prior Art

- Approved mockup: `ai-docs/assets/mockups/261205/rig-studio-capture-markup/` (`app.js` ink/zoom/attach logic, `styles.css` markup section, `index.html` overlay DOM, `mock-api.js` compositing contract).
- Capture and attach pipeline: `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/quad-capture.ts` (`captureQuad`), `capture-controller.ts` (`mountStudioCapture`, `uploadStudioCapture`, `studioChatAvailable`, `showCapturePreview`), `bridge.ts` (`stage.getCaptureInputs`), composer receiver `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-images.js` (`wsCompanionCompact: "attach-ref"`), server route `agents-plugin-tool/internal/wsdashboard/companion_studio_capture.go`.
- Existing tests to extend: `capture-controller.test.ts`, `shortcuts.test.ts`, `companion_rig_studio_4pane_browser_test.go`, `companion_studio_capture_test.go`.

## Prior Decisions

- eac881efc (2026-12-05, commit): "Owner requested smooth trackpad pinch + mouse wheel + +/- zoom and a top-bar reset-zoom badge for higher precision when marking up snapshots on touchpads or mice." — bearing: supports
- 0d5905700 (2026-12-05, commit): "Owner settled (2392)=a (mark directly on frozen 2x2 4-View sheet) and (2393)=a (interactive mockup first with Black+RGB 4-color pencil at ~3.5px fixed width, Eraser, Clear on left-edge viewport rail)." — bearing: supports
- 4cb408c86 (2026-12-05, commit): "Keep the original single-frame quad compositor and reuse framing, visibility/state restoration and pixel readback helpers." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/lib/companion-rig-studio-author/markup-*.ts, companion-rig-studio.tmpl, new markup CSS, companion_rig_studio.go, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | frontend controller, dashboard template/CSS assembly, composer attachment bridge |
| scope.new_public_symbol | no | no new MCP tool, HTTP route, SSE event, or manifest field; existing uploadStudioCapture is reused |
| scope.new_type_contract | yes | Phase 1 extends mountStudioCapture's returned object with queue/freeze/attach operations |
| scope.test_surface | unknown | existing capture-controller.test.ts and shortcuts.test.ts are named; Phase 1 permits a new or extended browser test without settling test file placement |
| complexity.reuse_points | confirmed | captureQuad, mountStudioCapture serial work queue, uploadStudioCapture, showCapturePreview, composer attach-ref receiver read in tree |
| complexity.side_effect_risk | high | shared capture queue and overlay input lifecycle can interfere with live manual/SSE capture or editor shortcuts |
| risk.correctness | high | transformed pointer mapping, clamped zoom/pan, bounded undo and asynchronous attach teardown must agree |
| risk.fit | moderate | new modules must integrate the pending toolbar refactor and existing capture-controller ownership without growing workspace.ts |
| risk.test | high | pixel-level Chromium tests, gesture normalization, keyboard isolation, upload failure and 11-locale parity span multiple suites |
| risk.security_or_contract | moderate | existing authenticated same-origin upload and parent-frame attachment validation must remain intact; attach must never send a chat turn |

## Phases

### Phase 1: Snapshot Markup Mode, Zoom/Pan, and Chat Attach

Port the approved mockup onto live Rig Studio.

1. **Modules (`frontend/src/lib/companion-rig-studio-author/`):** `markup-zoom.ts`, `markup-ink.ts`, `markup-controller.ts`, mounted from `mountStudioCapture`; extend its returned object with what the controller needs (freeze through the serial queue, attach through the shared upload/attach step) without changing existing manual or SSE capture behavior.
2. **Template, CSS, i18n:** `마킹` button in `companion-rig-studio.tmpl` (post-refactor toolbar), new `dashboard-companion-rig-studio-markup.css` plus its loader line, and the new keys in all 11 locale tables.
3. **Behavior:** entering freezes the sheet, hides nothing else it must restore, and focuses the overlay; Cancel/Escape/Attach tear down zoom, pan, keys, and canvases and return focus to the `마킹` button; a busy attach blocks tool input, Cancel, and a second attach.
4. **Verification:**
   - Unit tests (`npm run verify` in `agents-plugin-tool/frontend/`): zoom clamp and cursor anchoring at 100%/400%, wheel vs `ctrlKey` normalization, pan clamp, screen-to-canvas mapping at zoom 1/2/4 with offsets, eraser composite affecting only the ink canvas, undo depth cap, and keyboard isolation (`E`, `W`, `K`, `I`, `Cmd|Ctrl+Shift+Z`, `Ctrl+Y`, and `Cmd|Ctrl+S` keydowns while active never reach the toolbar listener or alter editor state).
   - Go gates: `go test ./internal/wsi18n/...`, `go test -race ./internal/wsdashboard -run 'TestCompanionRigStudio|TestCompanionStudioCapture'`, `GOOS=windows go vet ./...`.
   - Real Chromium E2E (new or extended Rig Studio browser test): enter markup, draw red and erase with `E`, zoom with `ctrlKey` wheel to 200%, pan with `Space`+drag, assert the badge reads `200% ↺` and `0` returns to 100%, draw while zoomed and assert the committed pixel lands at the pointer's canvas position, attach with `Enter`, and assert exactly one `POST /api/companion/studio/capture` with a 1024x1024 PNG whose pixels contain the ink color, a composer thumbnail appears and is removable, and the stage is unchanged. Also assert a pack change mid-session exits without uploading, a collapsed chat is expanded on entry, Cancel uploads nothing, and an upload failure keeps ink and zoom.
   - Capture the live markup mode (Dark and Light) and compare side by side against the mockup at 1280x800; record captures and justified differences in the Result.

### Result (65223568e) - 2026-12-06

Implemented frozen 4-View markup through the existing serial capture queue and upload/attach-ref bridge. The entry expands collapsed chat, freezes the same offscreen quad as manual capture, and stages a removable PNG composer attachment without sending a chat turn. Added separate ink/zoom/shortcut modules, bounded 20-entry undo, four colors, ink-only erasing, smooth anchored zoom and clamped pan, busy-input and pack/reply guards, retry-preserving upload failures, and exit cleanup/focus restoration. The toolbar remains one row; follow-up commits c2c6a6290 and 8a92c7193 fix narrow-width clipping and preserve readable compact E/W labels.

Verification completed:

- Frontend: temporary bundles built before browser tests; npm run verify passed 1,193 tests, with 2 existing skips, plus strict browser/test TypeScript checks.
- Go: go test ./internal/wsi18n/... passed, including key usage and 11-locale parity. go test -race ./internal/wsdashboard -run 'TestCompanionRigStudio|TestCompanionStudioCapture' passed, including a rerun after the toolbar repair. GOOS=windows go vet ./... passed.
- Chromium: Markup passed twice, including real red/green/blue pixels, ink-only erasure, undo/clear, cursor mapping at 200% after pan, reset, document bubble shortcut isolation, gated busy attach, retry after HTTP 500, decoded 1024x1024 upload pixels, removable composer card, unchanged stage, collapsed chat expansion, Cancel/Escape, and pack invalidation. Existing base Studio and PhoneParity browser suites passed. 4Pane and Layout passed after the repair, including all six viewport/theme states, unclipped controls and rendered E/W labels.
- Independent code-review-lite used exact fork base 9107d01a68cff051def7ec2e4443f08186828d27 through final code head 8a92c7193052804c7dc72b921cdc93254f89f680. Initial report 0fb6467c-01-findings.md was clean. Repair re-review 4e374a0e-01-findings.md found one Important compact-label issue, resolved in 8a92c7193; final report 25c1e86a-01-findings.md is clean with no findings. Artifacts are under /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/.

Broader verification limitations, reproduced independently on the unchanged fork base:

- Full go test -count=1 ./internal/wsdashboard ran and failed 12 existing test groups: TestLucideIconsAreVendoredWithTheirLicense, TestCompanionClickOnlyGesturesNeverDirected, TestCompanionPackForRendererAndPersona, TestCompanionStudioUnpackAllPrecedenceAndDefaults, TestCompanionPhoneParityNodeSuite, TestRigStudioClassicNodeSuites/frontend-companion-phone-grip.test.js, TestConversationSendRearmsBottomFollow, TestRailHarnessIcon, TestSessionPagesCarryScriptHooks, TestTopicUserCloseUnderNode, TestOutboxBubbleHydratesUserCommandCard, and TestWhiteboardOnlyClientContracts. The same failures reproduce at the exact fork base in a separate clean checkout. They cover existing icon/phone asset expectations and unrelated client-test harness drift; no corresponding source was changed here.
- TestCompanionRigStudioCoauthorBrowser also fails on the fork base: its phone_check chip boundingBox is null. The implementation run reached a later assertion after Invalid AST path, so a fully green coauthor result is not claimed. The test and phone asset/authoring sources are unchanged.
- Retained local logs: /tmp/markup-dashboard.log (full package), /tmp/markup-rig-studio-chromium.log (all Studio browsers), /tmp/markup-windows-vet.log (successful empty vet output), and /tmp/markup-fork-baseline.log (exact-base reproduction). Baseline issues were reported to the parent for next-cycle triage; they were not expanded into this feature.

Visual comparison: captured live Dark and Light markup at 1280x800 and inspected them side by side against the approved mockup. Text comparison: ../assets/261205-feat-rig-studio-snapshot-pencil-markup-and-zoom/comparison.html. Local captures remain in /tmp/rig-studio-markup-shots/: markup-1280x800-{dark,light}.png, mockup-1280x800-{dark,light}.png, and comparison.png. Justified differences: the live sheet uses the actual existing quad renderer and test VRM/props instead of a drawn mannequin, current English locale labels instead of mockup Korean, and the landed toolbar/deck/chat proportions. The left palette, four swatches, floating actions, fitted sheet, and help line follow the approved interactions. PNGs are excluded from the final Git tree per parent instruction; the comparison HTML explicitly points to local evidence.

Hygiene: LF-only authored files, all touched authored sources strictly below 40,960 bytes (locale tables exempt; largest source is the 33,788-byte template), zero added time.Sleep calls, go.mod remains go 1.23.0, workspace.ts untouched. Removed all 30 temporary generated .mjs bundles and frontend/node_modules before closure; tracked PLACEHOLDER preserved. Compatibility remains T0: no route, multipart grammar, MCP/SSE, manifest or store change. No push, merge, or release.


## Resolution (2026-12-06)

Implemented snapshot pencil/eraser markup, zoom/pan and guarded chat attachment; affected gates pass and exact-base review is clean. Broad dashboard/coauthor baseline failures reproduced separately and recorded in Phase Result.
