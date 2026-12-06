---
title: "Rig Studio 뷰·포즈 피드백: 활성 채널 요약 · 타임라인 레인 · 실시간 어니언스킨 (Wave 2)"
related:
  261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1: completed in .done/; prerequisite Wave 1 unified selection SoT, gizmos, rotation, pole, ESC, and Quick Wins
  261206-feat-rig-studio-quad-viewport-mode: parallel related viewport work; not an implementation prerequisite
  261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter: parallel related IK/decluttering work; not an implementation prerequisite
---

# Rig Studio View and Pose Feedback: Active-Channel Summary, Timeline Lanes, and Live Onion-Skin (Wave 2)

## Background

Wave 1 unified selection, gizmos, rotation, pole, ESC, and Quick Wins are complete in `261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1`. Owner `(2503)=a` split Wave 2 for dedicated UI/UX design. Owner `(2541)=a` then narrowed it to view and pose feedback: humans manipulate poses through 3D handles; detailed semantic authoring stays with the Studio AI agent through MCP.

The former pre-ready mockup step is complete. Owner `(2548)=ok` approved interactive v2.1, merged to develop at `51d9d07859e710ff551f24dc339bb239d7f3aa3`. The implementation phases below start at Phase 1; mockup production is historical design evidence, not outstanding implementation. Quad View and 4-point Multi-IK remain parallel coordination work, not prerequisites.

## Decisions

- **(2503)=a:** Split Wave 2 from Wave 1 for dedicated UI/UX design.
- **(2541)=a:** Keep timeline lanes, duration bars, frame-grid snapping, read-only Active Now diagnostics at playhead t (including inherited channels, authored @t links, and 3D-handle focus), and default-OFF lightweight onion-skin. Semantic property forms, per-cue CRUD, and calibration R scale gizmo remain Studio AI agent work through MCP.
- **(2548)=ok:** Implement approved v2.1 in the existing production shell, with zero new visual variants. The default is eight multi-row lanes inside the existing 232px drawer, filling its formerly unused bottom area. Offer All 8 lanes / Active only and an optional compact strip; do not make users opt into the multi-row timeline. Mount a read-only Active Now inspector card and a default-OFF viewport onion toggle at the integration points below.
- **Compatibility: T0 frontend-only.** Cosmetic Companion/Rig Studio display work changes no Clip V2 schema, MCP contract, daemon store, or session/worktree/whiteboard store. Existing clips load cleanly; ordinary old-version loading and reopening use unchanged clip bytes. Cosmetic fallback remains at most T1 display degradation, never a T3 minor-bump blocker. Diagnostics reflect actual player and authoring capabilities; mock fixtures do not establish new playback semantics.

## Visual Reference

Approved [interactive mockup v2.1](../../assets/mockups/261206/rig-studio-wave2-view/index.html), develop merge `51d9d0785` (full hash above). Adjacent `app.js`, `mock-api.js`, `stage.js`, `rig-shell.css`, and `wave2.css` supply interaction, fixtures, stage stand-in, production shell, and additions. The mockup's Mount Map exposes four outlined integration targets: drawer content, drawer controls, inspector card, and viewport toolbar (with popover layer). Its SVG stage and mock API are reference stand-ins, not production modules or APIs to introduce.

## Source-Verified Integration Map

Paths below were checked against this branch's real source. Asset paths are relative to `agents-plugin-tool/internal/wsdashboard/assets/`; author paths are relative to `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/`.

| Zone | Existing source and mount | Approved addition |
| --- | --- | --- |
| Drawer content | `companion-rig-studio.tmpl`: `#studioDrawer.rs-drawer > .rs-drawer-body > #drawerTrackWrap.rs-track-wrap`; existing `#track`, `#ruler`, `#lane`, `#playhead`. `dashboard-companion-rig-studio.css` sets drawer height/flex basis to 232px. | Multi-row timeline by default inside this wrapper; keep compact strip as optional fallback without growing the shell. |
| Drawer controls | Same template: `.rs-drawer-bar`, `#drawerTransport`, `#btnDrawerMore`. | Mockup `#btnLaneScope` and `#btnCompact` before More; All 8 lanes / Active only and compact toggle. |
| Inspector | Same template: `#studioInspectorPane > .rs-inspector-scroll > #studioInspectorProperties`; `inspector-panel.ts` moves existing `#inspBody` into Properties. `dashboard-companion-rig-studio-layout.css` defines `.rs-insp-sec`, `.rs-insp-sec-h`, `.rs-sec-t`, `.rs-lock-badge`. | Read-only `#w2ActiveNow` card alongside existing inspection sections, preserving their lifecycle. There is no literal production `#studioInspector`; use Properties inside the pane. |
| Viewport toolbar | Same template: `#studioViewportToolbar.rs-vp-bar`, after `#btnViewMenu` and the grow spacer, before `#btnStudioBackdrop`; existing `#studioPopLayer` contains `.rs-pop`. | `#w2OnionGroup`, default OFF, reusing split button and chevron patterns; options in the existing popover layer. The actual toolbar class is `.rs-vp-bar`, not `.rs-tb`. |

The w2 IDs and drawer toggle IDs above are approved mockup additions, not claims that those nodes already exist in production. Reuse the existing shell CSS and tonal tokens rather than copying a second shell stylesheet.

Production ownership and navigation:

- `dashboard-companion-rig-studio-timeline.js` owns classic transport/legacy playback; clip/v2 timeline authoring belongs to TypeScript. `timeline.ts` supplies `groupTimeline` and `selectTimelineGroup`; `authoring-timeline.ts` and `timeline-ops.ts` are the existing authoring timeline modules.
- `selection-controller.ts`, `selection-sync.ts`, `transform-capability.ts`, `context-strip.ts`, `inspector.ts`, and `inspector-panel.ts` own selection, capability and inspector integration. Route authored-time navigation and handle focus through the Wave 1 Selection SoT; do not create another selection store or enable editing on inherited cues merely by focusing them.
- `dashboard-companion-rig-studio-stage.js` creates the production stage; `dashboard-companion-rig-studio-preview.js` bridges preview. Author `stage.ts`, `preview.ts`, `skeletal-trace.ts`, and `skeletal-trace-render.ts` provide existing stage/preview/trace context. Live onion-skin is a display overlay, distinct from the existing capture trace feature.
- `agents-plugin-tool/internal/wsi18n/tables/` contains `de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`. Key-use guards are in `agents-plugin-tool/internal/wsi18n/keys_test.go`.

## Constraints

- Read applicable manuals before implementation: `ai-docs/manuals/frontend-typescript.md` for TS/new independent logic and generated assets; `ai-docs/manuals/dashboard-style.md` for all UI assets; `ai-docs/manuals/companion-pet-rigging.md` for Clip V2 authoring/player behavior; `ai-docs/manuals/testing.md` for Go tests/support; `ai-docs/manuals/shipped-surface-boundary.md` for shipped templates/assets and agent-facing text. The repository's tooling-wide `performance.md` and internal `release-compatibility.md` obligations also apply. Keep ticket paths, approval IDs and commit citations out of shipped UI/agent text.
- New independent frontend modules and pure logic use strict TypeScript under `agents-plugin-tool/frontend/src/`; preserve classic JS adapters. Build via `node frontend/build.mjs --install` from `agents-plugin-tool/`; generated assets remain ignored and are not committed.
- LF-only text; 40,960 B per-file soft limit for implementation source. Split cohesive helpers rather than expanding oversized modules; record byte counts and any existing baseline overage separately.
- All visible labels, reasons, tooltips, aria text and empty/error states require 11-locale parity. Use existing translation conventions, including the English key-use guards; do not hardcode mockup Korean strings in shipped logic.
- Keep existing drawer modes, legacy v1/VRMA read-only preview, clip/v2 load/save, locks, drafts, Undo/Redo, contextual strip, chat and inspector toggles functional. View navigation must not rewrite cue fields or dirty/save the AST.
- Onion-skin defaults OFF, samples at most two neighbors on each side, and renders skeleton/wireframe only with zero skinned-mesh duplication. Bound sampling, reuse/dispose resources, restore current live pose after neighbor evaluation, and safely show the normal viewport if sampling is unavailable or fails. Preserve on-demand rendering when idle/OFF.

## Non-Goals

No semantic property form editors (`expr` sliders, `prop` attach/world/detach/show, `reflex`, or optional `ik`/`look`/`blend` fields); no per-cue add/delete/duplicate/reset/mute/solo; no calibration R scale gizmo. These remain Studio AI agent work via existing MCP. No Clip V2 schema, MCP API, persistence format, new shell variant, Quad View, or 4-point Multi-IK implementation is introduced here.

## Phases

### Phase 1: Default Eight-Lane Timeline and Active-Channel Inspector View

Implement the approved multi-row timeline in `#drawerTrackWrap` within the existing 232px `#studioDrawer`, with ruler, continuous playhead, authored-time diamonds, `dur` bars, read/scrub/click-to-jump, and frame-grid snapping (off/30/60 as in v2.1). Display the eight approved rows in order: Pose/FK, IK, Look, Head, Face, Voice, Motion/Osc, Props/Mark. These are view groupings over existing opcodes, including `ik`, `prop`, `look`, `expr`, and `blend`, not new schema channels. Include the All 8 lanes / Active only filter and optional compact strip; switching views retains playhead and selection. Preserve calibration/state-machine drawer behavior.

Mount `#w2ActiveNow` in `#studioInspectorProperties`. Derive the read-only summary from real cues active at t, including cues inherited from earlier timestamp groups. Explain authored/editable, inherited/held, duration/interpolating, locked/read-only, and blocked/overridden channels where supported by actual runtime capability and ownership. Include authored @t navigation and focus links only for corresponding real 3D handles. Explain why an IK/prop/look channel cannot be edited at t without inventing an editor or copying fixture ownership rules into production.

Verify empty and loaded clips, overlapping channels and duration boundaries, inherited cues away from their authored timestamp, locks/read-only/blocked states, authored-time navigation, handle focus, frame snapping, filters and compact switching. Assert view interactions preserve clip bytes/dirty state and Wave 1 selection/capability behavior. Add meaningful focused frontend tests at the existing author timeline/selection/inspector boundaries and localize Phase 1 controls as they are introduced. Phase 2 builds on this timeline/playhead projection.

### Phase 2: Lightweight Default-OFF Live Onion-Skin, 11-Locale Parity, and Visual Verification

Add `#w2OnionGroup` to the actual viewport toolbar and options to `#studioPopLayer`, matching approved v2.1. Render previous/next skeleton or wireframe ghosts with distinct reference colors and neighboring-frame controls; keep at most two samples per side, clamped to valid clip times. Respect the reference's spacing options without treating them as new clip fields. Reuse the real evaluated pose path and preserve current pose, playhead, draft and selection after sampling. Handle clip switching, disabled state, missing rig/evaluable clip and disposal without leaked resources or duplicated skinned meshes.

Complete 11-locale parity and exercise the integrated UI in Chromium using the existing browser-test patterns under `agents-plugin-tool/internal/wsdashboard/testdata/` (notably `companion-rig-studio-4pane.browser.cjs`, `companion-rig-studio-layout.browser.cjs`, and `companion-rig-studio-selection.browser.cjs`). Verify the following before recording the Result:

- Capture the implementation and approved v2.1 mockup at matching viewport size, theme, playhead and comparable fixture state; compare them side by side. Record artifact paths and any explained differences. Check default eight lanes, filled drawer space, Active only, compact mode, Active Now reasons/links, and onion OFF/ON/options; check dark/light and narrow layouts for clipping or overlap.
- Confirm onion defaults OFF on initial load, previous/next samples track scrubbing/playback, boundary times are safe, OFF restores ordinary viewport rendering, and missing/failed samples fall back cleanly. Confirm zero skinned-mesh duplication and no mutation of clips, drafts, locks, selection or stores by the overlay.
- Run `npm run --prefix frontend verify` and `node frontend/build.mjs --check` from `agents-plugin-tool/`, plus focused Rig Studio frontend/browser regressions for changed behavior. Use event-driven browser readiness and the testing manual's bounded waits for any Go support changes.
- From `agents-plugin-tool/`, run `go test ./internal/wsi18n -run 'TestEveryUsedKeyIsInTheEnglishTable|TestEveryEnglishKeyIsUsed' -count=1` and check all eleven locale tables have the new keys. Verify labels, diagnostics, accessible names and fallback states in Chromium.
- Reopen existing clip/v2 fixtures and legacy read-only clips successfully; verify unchanged schema/MCP/store contracts. Record LF checks and per-file byte sizes against the 40,960 B soft limit. Separate pre-existing failures from regressions with evidence.
