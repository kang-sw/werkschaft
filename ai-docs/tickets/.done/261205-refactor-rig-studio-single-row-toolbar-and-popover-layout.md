---
title: "Rig Studio 1단 미니멀 툴바·팝오버 레이아웃 리팩터 (clean-v2 목업 기준)"
related:
  261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness: "prerequisite: Phase 1 foundation whose additive controls caused 4-row toolbar wrapping and duplicate affordances"
  261205-feat-rig-studio-multiframe-sequence-capture: "sibling: agent-only studio.capture extension with no UI toolbar changes"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e2d8b832fc08105f
sage-review-completeness-reviewed: e2d8b832fc08105f
completed: 2026-12-06
---

# Rig Studio Single-Row Minimal Toolbar & Popover Layout Refactor (`clean-v2`)

## Background

Live dogfooding of Rig Studio Phase 1 (`1485fc3ee`; `rg --files | rg '05782361c6db0977-1'` returned nothing for the cited screenshot) revealed severe visual and ergonomic clutter across the viewport and timeline areas:

- The live template accumulated **83 static `<button>` elements** (versus 37 in the Phase 1 mockup), plus dynamically generated deck, authoring, inspector, and AST controls.
- The owner reported **4 top rows** and **2 bottom timeline rows** in live dogfooding; the screenshot is unavailable in this checkout, so exact rendered counts remain historical observations. Source confirms wrapping rules in `dashboard-companion-rig-studio-author.css`, with the reported top rows (topbar, wrapped viewport toolbar, 3rd wrapped row with a permanently disabled `#btnPhase2Tools` "2단계 도구" placeholder, and a 4th floating canvas overlay row for gizmo modes, prop preview, and 220/280/360 slot framing) plus **2 bottom timeline rows**.
- Controls were duplicated across surfaces: `authoring-panel.ts` mounted two separate Key/Lock button pairs (Inspector and Timeline), metadata/JSON/rows controls appeared in both the drawer header and Inspector, and `캘리브레이션` / `상태 머신` navigation appeared in both the left clip-rail footer and the bottom drawer tabs.
- The authoring stage currently creates 55-bone pick markers but initializes them hidden (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-gizmos.js#L65-L84`); the default-OFF behavior is therefore already present in this checkout rather than an ON-by-default current behavior.

To resolve this structurally rather than patching individual margins, the owner requested (`(2383)=a`) and approved (`(2387)=ok`) a 1:1 interactive redesign mockup at `ai-docs/assets/mockups/261205/rig-studio-clean-v2/index.html` (committed on `develop` at `d72e4000e`, headless Chromium verified at 960×720, 1280×800, and 1440×900 with 0 console errors and 0 horizontal overflow).

## Decisions

1. **1:1 Visual & Structural Contract Anchored on `rig-studio-clean-v2` (`(2383)=a`, `(2387)=ok`, owner policy):**
   - Implement the approved `ai-docs/assets/mockups/261205/rig-studio-clean-v2/` layout faithfully across `companion-rig-studio.tmpl`, `dashboard-companion-rig-studio*.css`, `dashboard-companion-rig-studio*.js`, and `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/`:
     - **Topbar (`40px`, single-row, non-wrapping):** Pack switcher (`▾`), clip name/type meta, Undo/Redo, single-button Dark/Light theme toggle, Save status indicator, AI Studio panel toggle (`✦`), and existing desktop titlebar controls.
     - **Viewport Toolbar (`40px`, strictly single-row, non-wrapping):**
       - Left: Camera preset dropdown (`전신 ▾` housing Front/Side/Back/Top/3/4/Reset), Transform segment (`회전 E` | `이동 W`), Space toggle (`로컬` / `월드`).
       - Center: Pose dropdown (`포즈 ▾` housing T-Pose/Rest/Mirror/Copy/Paste/Reset), View/Scene popover (`보기 ▾` housing Floor Grid, **55-bone joint dots toggle**, Gizmo display chips [Hand IK / Pole / Look / Prop], Prop preview [None / Laptop / Phone / Both], Frame slot size [220 / 280 / 360], and PiP preview toggle).
       - Right: `4분할` split capture button + `▾` popover (`소품 포함 캡처`, `소품 숨기고 캡처`), `인스펙터` toggle.
       - Responsive CSS container query on the bar collapses text labels/key hints to icons below ~700px bar width so it **never wraps** even at `960px` viewport width.
     - **Remove cluttered/ghost surfaces:**
       - Remove the permanently disabled `#btnPhase2Tools` ("2단계 도구") placeholder button.
       - Remove the 4th floating canvas overlay control row (all of its controls now live inside `보기 ▾`, keeping only the subtle bottom-left viewport hint text and conditional Fork/Override notice when applicable).
       - Remove duplicate `캘리브레이션` / `상태 머신` footer buttons from the left clip rail (the bottom drawer segmented tabs are the sole navigation entry point).
       - Replace inline per-clip `Convert` / `Delete` clutter on left-rail clip rows with a clean per-row `⋯` action menu.
     - **Collapsible Right-Edge Inspector (flex sibling of `#vp`, collapsed by default):**
       - Mounted as a flex sibling of `#vp` inside `.rs-vp-row` so opening Inspector shrinks only `#vp` while `#studioDrawer` keeps full center-column width.
       - Houses selected bone/prop transform sliders, numeric inputs, Auto-Key toggle, and selected keyframe details (time + prev/next `‹ ›`, easing, duplicate, loop seam, delete, AST/metadata/JSON details as appropriate).
       - Clicking a timeline keyframe auto-opens the Inspector and populates the selected keyframe panel.
       - Displays only a **read-only lock status badge** synchronized to the timeline's sole authoritative Lock button (eliminating duplicate Key/Lock buttons).
     - **Timeline Drawer Header (`40px`, strictly single-row, non-wrapping):**
       - Left: Segmented drawer tabs (`타임라인` | `캘리브레이션` | `상태 머신`).
       - Center: Play/Pause, Loop toggle, Time readout, Speed dropdown (`1.0x ▾`).
       - Right: Sole primary `+ 키 K`, sole authoritative `잠금` toggle, and `⋯` overflow menu (Expose/Unpublish, Metadata, JSON source, Rows/Chips view toggle, Expand, Delete, Legacy v1 Convert).
       - Keyframe track horizontal inset padding prevents endpoint markers (e.g. `3.35s` at 100%) from overflowing horizontally at `960px`–`1440px`.
     - **Top-level viewport-clamped popovers & monochrome icon discipline:**
       - Render all dropdowns/popovers (`전신 ▾`, `포즈 ▾`, `보기 ▾`, `4분할 ▾`, `1.0x ▾`, timeline `⋯`, clip `⋯`, pack `▾`) in a fixed top-level layer with viewport clamping and flip-up so neither `#vp` nor `#studioDrawer` clips them.
       - Use crisp monochrome `currentColor` inline SVG icons matching the topbar and `ai-docs/manuals/dashboard-style.md` (zero OS color emojis, borderless Material tonal surfaces, whisper hairline on popover edges only, no pill-on-pill borders).
   - *Rejected alternative:* Tweaking CSS `flex-wrap` margins while leaving all 83 controls exposed inline (still wraps on 1280px/960px viewports and retains duplicate Key/Lock/navigation affordances).

2. **55-Bone Joint Dots Overlay Defaults to OFF (owner-approved in `(2387)=ok`):**
   - Initialize the Three.js Rig Studio 55-bone joint pick-dot overlay to **OFF** on page load so the VRM model and props are visually unobstructed.
   - Bind the overlay live to the `55본 조인트 점` toggle inside the `보기 ▾` popover (persisting/applying cleanly without breaking bone selection via Inspector selector, gizmo drag, or enabling the dot overlay on demand).
   - Ensure `studio.capture` offscreen captures continue to hide editor helpers/joint dots regardless of the user's live toggle state.
   - *Rejected alternative:* Keeping all 55 bone dots permanently ON (creates a noisy dot cloud across hands/face/torso in default editing and preview).

3. **AI Chat Panel Narrow-Viewport Auto-Collapse & 4-View Attachment Card Polish (technical, aligned with `rig-studio-clean-v2`):**
   - Below `1100px` viewport width, start the right AI Studio chat panel collapsed so the center 3D viewport + timeline stay usable; the topbar `✦` toggle opens/restores it at any time.
   - Render 4-View capture attachment thumbnails inside the AI chat composer as clean tonal cards with non-overlapping captions (Current Perspective / Front / Side / Top, in the existing compositor order and localized via `wsi18n`) in both Dark and Light themes.

4. **Compatibility Tier — T0 (Transparent Frontend Refactor):**
   - Pure dashboard frontend template, CSS, TypeScript/JS, and additive 11-locale `wsi18n` changes.
   - No MCP tool schema, SSE event, HTTP route, or on-disk clip/pack format changes. Existing `studio.*` tools (`studio.capture`, `studio.preview`, `studio.write`, etc.) and AI awareness packet contracts continue working identically.
   - All existing Rig Studio features (pack switching, v2/v1/VRMA playback, gizmo editing, prop preview, slot framing, calibration, state machine, PiP, export/import modals, AI chat & capture attachments) remain reachable through their consolidated homes without functional regression.

5. **Capture caption accuracy (`(2390)`, technical, auto-confirmed autonomous design finding):** Preserve the existing Current Perspective / Front / Side / Top camera order and matching localized captions from `quad-capture.ts`. Rejected: Front / Side / Back / Top captions, which misidentify the existing tiles and contradict the unchanged capture contract in Decision 4.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- **40 KiB file-size cap & LF endings:** Every edited non-exempt file must stay strictly under `40,960` bytes with LF-only line endings. Do not edit `.gitattributes`. Note that `dashboard-companion-rig-studio-stage.js` is near the 40 KiB ceiling — keep new popover/toolbar/joint-dot UI wiring in focused TypeScript modules under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` rather than bloating legacy JS files.
- **Strict 11-locale `wsi18n` parity:** Every new or renamed UI string key must exist across all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`), and removed unused keys must be cleaned up so `go test ./internal/wsi18n/...` passes cleanly (`TestEveryUsedKeyIsInTheEnglishTable` & `TestEveryEnglishKeyIsUsed`).
- **Visual parity & single-row invariant:** At `960×720`, `1280×800`, and `1440×900` (both Dark and Light modes), topbar, viewport toolbar, and timeline header must remain strictly single-row (`~40px` height, zero wrapping) with `document.documentElement.scrollWidth <= window.innerWidth` (0px horizontal overflow) and zero popover clipping.

## Prior Art

- Approved 1:1 interactive redesign mockup: `ai-docs/assets/mockups/261205/rig-studio-clean-v2/index.html`, `tokens.css`, `styles.css`, `app.js`, `mock-api.js` (merged on `develop @ d72e4000e`).
- Live Rig Studio template, Go handler, CSS, and assets: `agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl`, `agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go`, `dashboard-companion-rig-studio*.css`, `dashboard-companion-rig-studio*.js`.
- Phase 1 TypeScript authoring modules: `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` (`workspace.ts`, `deck.ts`, `authoring-panel.ts`, `authoring-timeline.ts`, `inspector.ts`, `capture-controller.ts`).
- Existing Chromium E2E tests: `agents-plugin-tool/internal/wsdashboard/companion_rig_studio_4pane_browser_test.go` and sibling Rig Studio browser tests.

## Prior Decisions

- 1485f32a6 (2026-12-05, commit): "Owner (2383)=a requested a 1:1 interactive redesign mockup before ticketing/implementing Rig Studio toolbar declutter after Phase 1 live screenshot showed 4 stacked top rows + 2 timeline rows + always-on 55-bone dots." — bearing: supports
- d72e4000e (2026-12-05, commit): "Docs-only mockup handoff from Art Lead (impl/develop/mockup-rig-studio-clean-v2 @ 1485f32a6, 5 text files under ai-docs/assets/mockups/261205/rig-studio-clean-v2/, no raster binaries)." — bearing: supports
- 261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness (2026-12-05, Decisions): "Three-phase roadmap — this ticket owns Phase 1 in full; Phase 2/3 defer Pin-and-Pull, Finger IK, Onion Skinning, curve/graph editing, and pose preset libraries." — bearing: constrains
- 261205-feat-rig-studio-multiframe-sequence-capture (2026-12-05, Decisions): "Agent MCP scope only — no user-facing `Strip` UI button; user-facing multi-frame staging remains out of scope." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | companion-rig-studio.tmpl, dashboard-companion-rig-studio-author.css, dashboard-companion-rig-studio*.js, frontend/src/lib/companion-rig-studio-author/, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | The phase edits ws dashboard assets plus frontend authoring modules; no new external API surface is named |
| scope.new_public_symbol | no | Decision 4 explicitly excludes MCP tool schema, SSE event, HTTP route, and on-disk format changes |
| scope.new_type_contract | no | The ticket defines a T0 frontend refactor and preserves existing studio.* tool and AI-awareness contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/companion_rig_studio_4pane_browser_test.go and sibling Rig Studio browser tests are named for update |
| complexity.reuse_points | confirmed | Reuses the existing template, .rs-vp-row/#studioDrawer layout, authoring-panel.ts/authoring-timeline.ts controls, and existing studio.* features |
| complexity.side_effect_risk | high | Removing duplicate controls and overlay surfaces while changing responsive layout can hide existing authoring, capture, calibration, or state-machine paths |
| risk.correctness | high | The phase must preserve all existing Rig Studio capabilities while changing toolbar, popover, Inspector, timeline, and joint-marker behavior |
| risk.fit | moderate | The approved mockup must be mapped onto the existing legacy template/CSS/JS and TypeScript authoring modules |
| risk.test | high | Verification spans npm/go gates, 11 locales, dark/light Chromium runs, three viewport sizes, overflow, clipping, and interaction invariants |
| risk.security_or_contract | low | Decision 4 states there are no MCP schema, SSE event, HTTP route, or on-disk clip/pack format changes |

## Phases

### Phase 1: Consolidate Rig Studio Layout, Single-Row Toolbars, Popovers, Inspector & Default-OFF 55-Bone Dots

Refactor the live Rig Studio frontend to match `ai-docs/assets/mockups/261205/rig-studio-clean-v2/` 1:1 while preserving all existing Rig Studio authoring, preview, calibration, state-machine, and AI awareness capabilities.

1. **Template & CSS Single-Row Architecture (`companion-rig-studio.tmpl`, `dashboard-companion-rig-studio*.css`):**
   - Restructure the topbar, viewport toolbar, `.rs-vp-row` (`#vp` + collapsible right-edge Inspector flex sibling), and `#studioDrawer` header to strict `40px` single-row non-wrapping flex bars with container-query compact icon fallback (`< 700px` bar width).
   - Remove `#btnPhase2Tools` ("2단계 도구"), the 4th floating canvas overlay control row, and duplicate left-rail footer `캘리브레이션` / `상태 머신` links.
   - Apply borderless Material tonal surfaces (`ai-docs/manuals/dashboard-style.md`), whisper-hairline popover edges only, monochrome `currentColor` inline SVG icons, and clean 4-View composer attachment cards in Dark and Light themes.
   - Add horizontal inset padding on the timeline keyframe rail so endpoint markers never cause horizontal overflow.

2. **TypeScript Popover Layer, Consolidated Controls & Inspector Binding (`frontend/src/lib/companion-rig-studio-author/` & legacy bridge):**
   - Implement a shared fixed top-level popover manager (with viewport clamping, flip-up, Escape/outside-click dismiss, and ARIA state) powering `전신 ▾` (camera presets + reset), `포즈 ▾`, `보기 ▾` (floor grid, 55-bone joint dots, gizmo chips, prop preview, 220/280/360 slot framing, PiP), `4분할 ▾`, `1.0x ▾`, timeline `⋯` (expose, metadata, JSON source, rows/chips, expand, delete, legacy v1 convert), per-clip `⋯`, and pack `▾`.
   - Consolidate Key and Lock to a single primary `+ 키 K` + authoritative `잠금` toggle on the timeline header, rendering a synchronized read-only lock badge in the Inspector; clicking a keyframe auto-opens the Inspector without shrinking `#studioDrawer`.
   - Default the 55-bone joint dot overlay to OFF in the Three.js stage and wire live toggling from `보기 ▾` → `55본 조인트 점` (while keeping `studio.capture` helper-hiding intact).
   - Auto-collapse the AI Studio chat panel below `1100px` viewport width with topbar `✦` restore.
   - Recompile frontend bundles (`npm run verify` / build) and update all 11 `wsi18n` locale tables cleanly.

3. **Verification:**
   - Capture the implementation and approved mockup at matching viewport/theme settings and compare them side by side at all three viewport sizes in Dark and Light. Record captures and any justified differences in the Result.
   - **Frontend & Go unit/i18n gates:** `npm run verify` (typecheck + unit tests + build) in `agents-plugin-tool/frontend/`, `go test ./internal/wsi18n/...`, `go test -race ./internal/wsdashboard -run TestCompanionRigStudio`, and `GOOS=windows go vet ./...`.
   - **Real Chromium E2E layout & visual regression tests (`internal/wsdashboard`):** Update existing Rig Studio browser tests for the consolidated controls and add explicit layout invariant assertions across `960×720`, `1280×800`, and `1440×900` (Dark + Light):
     - Zero console/page/network errors and `scrollWidth <= innerWidth` (0px horizontal overflow).
     - Topbar, viewport toolbar, and timeline header each measure single-row (`<= 44px` height) with every visible control on a single row inside bounds.
     - `#btnPhase2Tools` does not exist; 55-bone joint dots default OFF and toggle ON live via `보기 ▾`; keyframe click auto-opens Inspector without shrinking `#studioDrawer`; `보기 ▾` and `4분할 ▾` popovers open fully inside viewport without clipping; `4분할` attachment card renders cleanly in both Dark and Light themes.

### Result (6be850228) - 2026-12-06

Landed on `impl/develop/growl-salsa-alibi` as `e9bdaec2d..6be850228` (8 commits):

- `a52f1e8b3` — 40px single-row topbar (pack `▾` → `#packMenu`, clip meta `.rs-ctx`, Undo/Redo, single `#btnThemeToggle`, `#btnSave`, `✦` `#studioChatToggle`) and 40px single-row viewport toolbar (`#btnCamMenu`/`#popCamera`, `#segXformMode` with E/W hints, `#btnXformSpace`, `#btnPoseMenu`/`#popPose`, `#btnViewMenu`/`#popView` housing grid, `#btnJointDots`, gizmo chips, prop preview, slot framing, PiP switch; `4분할` split + `#studioCaptureMenu`; `#btnInspectorToggle`) with `@container` icon collapse below 700px (and a ≤440px tier). New shared top-level popover layer `popover.ts` / `#studioPopLayer` (viewport clamp, flip-up, Escape/outside dismiss, ARIA). Stage `setJointDotsVisible`/`isJointDotsVisible`, default OFF (selected bone marker stays attachable; capture helper hiding unchanged). Chat pane auto-collapses below 1100px. Removed `#btnPhase2Tools` and the floating `.rs-f-tl`/`.rs-f-tr` rows. New CSS lives in `dashboard-companion-rig-studio-layout.css`.
- `e59468d41` — 40px single-row drawer header: tabs, play/loop/time, `1.0× ▾` `#popSpeed`, sole `+ 키 K` `#btnAddKey`, sole `잠금` `#btnLockKey`, `⋯` `#popTimelineMore` (expose, metadata, JSON source, rows/chips, expand, delete arm-confirm, v1 convert). Inspector split into "선택 본 / 소품" and "선택 키프레임" with read-only `#studioLockBadge`; duplicate Key/Lock and the drawer authoring row removed. Keyframe click opens the Inspector (drawer size unchanged). 44px timeline track inset shared by ruler/markers/playhead. Deck rows use `⋯` → `#popClip`; rail Pack-systems and roadmap sections removed (drawer tabs are the sole calibration/state-machine entry). `workspace.ts` split (`loop-memory.ts`, `studio-events.ts`) to 40,207 B.
- `f046f3def` — Inspector rebuild deferred while an AST chip drag gesture is active and re-rendered on `end()` (bug surfaced once chips became visible; covered by `workspace-gesture.test.ts`).
- `d0f12ab72` — 4-View attachment renders in the chat composer as a captioned four-tile tonal card (Current Perspective / Front / Side / Top, existing order and `capture.*` keys); non-quad attachments keep the plain chip.
- `b9511af0a`, `5b10da5bd`, `d0ab64715`, `6be850228` — browser-test gear selector disambiguation; flat Inspector (no card-on-card), rotation inputs fit `-180.000`, Light off-switch track; new `TestCompanionRigStudioLayoutBrowser` (960×720/1280×800/1440×900 × Dark/Light: zero console/page/network errors, no horizontal overflow, the three bars ≤44px single-row, `#btnPhase2Tools` absent, joint dots default OFF → ON via `보기 ▾`, keyframe → Inspector without drawer shrink, `#popView`/`#studioCaptureMenu` inside viewport, attachment card in both themes); lite-review fix so only intentional `net::ERR_ABORTED` cases are exempt from the network-error check.

Verification (final head): `npm --prefix agents-plugin-tool/frontend run verify` — 1089 tests, 1087 pass, 0 fail, 2 skipped; `npm run build` OK; `go test ./internal/wsi18n/...` ok; `go test -race ./internal/wsdashboard -run 'TestCompanionRigStudio|TestCSS|TestRigStudioClassicNodeSuites'` ok; `GOOS=windows go vet ./...` exit 0; Chromium (`WS_PLAYWRIGHT_MODULE=… go test ./internal/wsdashboard -run TestCompanionRigStudio`) — LayoutBrowser, 4PaneBrowser, CoauthorBrowser, PhoneParityBrowser and all non-browser Rig Studio tests PASS. All edited non-table files < 40,960 B, LF-only; no `time.Sleep`; `go.mod` untouched.

Visual comparison: 16 implementation/mockup pairs at 960×720, 1280×800, 1440×900 × Dark/Light (page, `보기 ▾`, drawer popovers, attachment card) — all `match` with justified differences: real VRM vs mockup SVG figure and fixture data/locale, Inspector header/close and AST cue list, labels collapsing to icons per the container query, Live view PiP kept, dashboard light tokens, Save/Activate topbar controls, tiles cropped from the real composite, chat iframe follows dashboard theme. Captures were session-local (`/tmp/rig-studio-clean-v2-leaves/compare/`), not committed.

Decisions: middle slot stays 240 (phone parity / PiP 240×280) rather than the mockup's 280; PiP keeps its existing default-visible state; gizmo chips stay single-select; speed menu offers 0.25–2.0. i18n (all 11 locales): added `toolbar.{camera_menu,chat_toggle,joint_dots,pose_menu,rotate_short,scene,theme_toggle,translate_short,view,view_title}`, `drawer.{more,clip_actions,make_public,make_private,key_short}`, `authoring.{sec_bone,sec_keyframe,no_key,lock_open,lock_closed}`; removed phase2/theme-segment/chat_expand, deck systems/roadmap, and `tag.private` keys.

Known pre-existing failures (not introduced here): `TestCompanionRigStudioBrowser` stale PiP height expectation at `companion-rig-studio.browser.cjs:278` (aspect-ratio since `ea5299914`); full `./internal/wsdashboard/...` has unrelated failures (lucide vendoring, gesture lists, conversation send, rail icon, session hooks, shell stream timeout) in files this branch does not touch.


## Resolution (2026-12-06)

Single-row topbar/viewport toolbar/drawer header, shared popover layer, consolidated Inspector, joint dots default OFF, chat auto-collapse, 4-View card; verified in Chromium across 3 viewports x Dark/Light (e9bdaec2d..6be850228).
