---
title: "Rig Studio 뷰·포즈 피드백: 활성 채널 요약 · 타임라인 레인 · 실시간 어니언스킨 (Wave 2)"
related:
  261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1: completed in .done/; prerequisite Wave 1 unified selection SoT, gizmos, rotation, pole, ESC, and Quick Wins
  261206-feat-rig-studio-quad-viewport-mode: parallel related viewport work; not an implementation prerequisite
  261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter: parallel related IK/decluttering work; not an implementation prerequisite
  261206-feat-companion-animgraph-montage-declarative-mixer: "sequencing only: its Phase 3 lets the state-machine simulator drive the Studio preview and also edits the Rig Studio preview/timeline/stage adapters; not a prerequisite"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 38745b36d3f2ee15
sage-review-design-reviewed: 38745b36d3f2ee15
completed: 2026-12-07
---

# Rig Studio View and Pose Feedback: Active-Channel Summary, Timeline Lanes, and Live Onion-Skin (Wave 2)

## Background

Wave 1 unified selection, gizmos, rotation, pole, ESC, and Quick Wins are complete in `261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1`. Owner `(2503)=a` split Wave 2 for dedicated UI/UX design. Owner `(2541)=a` then narrowed it to view and pose feedback: humans manipulate poses through 3D handles; detailed semantic authoring stays with the Studio AI agent through MCP.

The former pre-ready mockup step is complete. Owner `(2548)=ok` approved interactive v2.1, merged to develop at `51d9d07859e710ff551f24dc7339bb239d7f3aa3`. The implementation phases below start at Phase 1; mockup production is historical design evidence, not outstanding implementation. Quad View and 4-point Multi-IK remain parallel coordination work, not prerequisites.

## Decisions

- **(2503)=a:** Split Wave 2 from Wave 1 for dedicated UI/UX design.
- **(2541)=a:** Keep timeline lanes, duration bars, frame-grid snapping, read-only Active Now diagnostics at playhead t (including inherited channels, authored @t links, and 3D-handle focus), and default-OFF lightweight onion-skin. Semantic property forms, per-cue CRUD, and calibration R scale gizmo remain Studio AI agent work through MCP.
- **(2548)=ok:** Implement approved v2.1 in the existing production shell, with zero new visual variants. The default is eight multi-row lanes inside the existing 232px drawer, filling its formerly unused bottom area. Offer All 8 lanes / Active only and an optional compact strip; do not make users opt into the multi-row timeline. Mount a read-only Active Now inspector card and a default-OFF viewport onion toggle at the integration points below.
- **Compatibility: T0 frontend-only.** Cosmetic Companion/Rig Studio display work changes no Clip V2 schema, MCP contract, daemon store, or session/worktree/whiteboard store. Existing clips load cleanly; ordinary old-version loading and reopening use unchanged clip bytes. Cosmetic fallback remains at most T1 display degradation, never a T3 minor-bump blocker. Diagnostics reflect actual player and authoring capabilities; mock fixtures do not establish new playback semantics.
- **(2554) Snapping applies to free movement only.** Frame-grid snapping (off/30/60) quantizes free scrubbing, ruler clicks, playback display and frame stepping. Diamond clicks, inherited-cue jumps and Active Now @t links land exactly on the authored time. Rejected: snapping every jump, as the mockup's `P.snap(c.at, …)` does. Editing needs the playhead to equal the group time exactly: `authoring-controller.ts` inserts a keyframe when no group sits at the playhead, `pose-draft.ts` discards a draft whose anchor differs, and `selection-sync.ts` and `context.ts` pick the latest group at or before t. A snapped jump would select the previous group and let the next drag insert an unintended keyframe.
- **(2555) The simulator suspends onion-skin and Active Now.** While the state-machine simulator (and, once landed, the layered mixer from `261206-feat-companion-animgraph-montage-declarative-mixer`) drives the preview, the onion toggle is disabled with a localized reason and draws no ghosts. Active Now shows a localized notice that the simulator owns the pose, not selected-clip diagnostics. Both resume when the simulator stops. Rejected: sampling neighbors of the selected clip and restoring by re-evaluation, which would overwrite the mixed pose on screen every frame, and leaving Active Now to describe a clip that is not on screen.
- **(2556) Lane mapping over real opcodes.** Each compiled entry (track cue, blend instance or mark) appears in exactly one lane:
  - Pose/FK: `pose` and `bone`, except head/neck/eye bones.
  - IK: `ik`/`ik_off` for `hand_l`/`hand_r`.
  - Look: `look`.
  - Head: `ik`/`ik_off` for effector `head`, plus `bone` cues on head, neck and eye bones (`leftEye`/`rightEye`).
  - Face: `expr`, and `reflex` `blink`/`saccade`.
  - Voice: `reflex` `lipsync`.
  - Motion/Osc: `hips`, `blend`/`blend_off`, and `reflex` `spring`.
  - Props/Mark: `prop` and `mark`.

  Diamonds are grouped per lane by source step, using the (2558) provenance. A `pose` step expands into one bone cue per bone, so it draws one diamond in Pose/FK, plus one in Head when it touches head/neck/eye bones, not one diamond per bone. The same mapping drives Active only. A cue whose value program oscillates stays in its own opcode lane and reports a duration/interpolating reason; it is not duplicated into Motion/Osc. Production never shows an "overridden by osc" reason. Rejected: the mockup's fixture `say` and channel-owning `osc` cues (`mock-api.js`), which have no Clip V2 opcode.
- **(2557) Multi-row diamonds and the compact `#lane` strip.** Per-cue diamonds in the multi-row view carry `data-at` (authored time) and lock state, and a click jumps exactly to the authored time (2554) and selects through the Selection SoT. Timestamp-group drag-retime stays on the existing compact `#lane` markers (`authoring-timeline.ts`) and the `#studioAuthoringRetime` control, so no capability is lost. Browser suites that wait for or click `#lane [data-at]` / `.rsa-marker` either switch to compact mode or target the multi-row diamonds explicitly. Citation: the approved v2.1 (2548) multi-row lanes offer click-to-jump diamonds without drag-retime, and keep the existing `#lane` strip as the compact fallback.
- **(2558) Source of truth for "active at t".** Active Now and lane activity derive from the compiled clip in `companion-clip-v2/compile.ts`, the engine authority for holds (`ik` until `ik_off`, `dur` transitions): `CompiledClip.tracks` for cues, `CompiledClip.blends` for `blend`/`blend_off`, and `CompiledClip.marks` for marks. Every compiled track cue, blend instance and mark gets in-memory step provenance (source step index and authored time) that drives @t links and Selection SoT focus. The provenance is never serialized and is ignored by playback; schema and bytes are unchanged. Blocked/overridden reasons use the FK/IK owner rule that is current when this ticket is implemented (Wave 1's active-cue rule, or the `261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter` owner rule if that has landed), so Active Now and the inspector agree. Rejected: re-walking the authoring steps in a parallel resolver, which duplicates hold and transition semantics and drifts from the engine. Rejected: the mockup's same-lane hold rule (`mock-api.js`). `selectTimelineGroup` stays inspector-group selection only, as 5fb796e90 set.
- **(2559) Onion ghosts stay out of captures and PiP.** Ghosts are scene-space skeleton/wireframe objects in the main viewport, so Quad panes render them per pane once `261206-feat-rig-studio-quad-viewport-mode` lands. Any 2D overlay must be projected per pane. Ghosts are hidden from agent captures (quad, sequence and skeletal capture through `capture-evaluator.ts`) and from the PiP reference pass. Onion sampling is suspended while a capture moves the playhead. Rejected: letting ghosts leak into captures or PiP, which would pollute agent evidence and the reference camera.
- **(2560) Persistence of the view toggles.** Lane scope, compact mode and snap fps persist as optional fields in `ws.rig-studio.layout.v1` (`layout.ts`), following the convention ccf69f356 set for view toggles. Onion neighbor-count and spacing options may persist the same way. Onion ON/OFF never persists: every load starts OFF. A saved layout without the new fields loads with defaults: All 8 lanes, multi-row, snap off, onion OFF.
- **Code placement.** Lane projection, active-at-t projection and onion sampling live in new strict-TypeScript modules under `companion-rig-studio-author/`, behind thin hooks in the classic adapters. `dashboard-companion-rig-studio-stage.js` is near the soft limit, and the parallel mixer, Multi-IK and Quad tickets also edit it, so it gains only a hook and no logic.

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

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Read applicable manuals before implementation: `ai-docs/manuals/frontend-typescript.md` for TS/new independent logic and generated assets; `ai-docs/manuals/dashboard-style.md` for all UI assets; `ai-docs/manuals/companion-pet-rigging.md` for Clip V2 authoring/player behavior; `ai-docs/manuals/testing.md` for Go tests/support; `ai-docs/manuals/shipped-surface-boundary.md` for shipped templates/assets and agent-facing text. The repository's tooling-wide `performance.md` and internal `release-compatibility.md` obligations also apply. Keep ticket paths, approval IDs and commit citations out of shipped UI/agent text.
- New independent frontend modules and pure logic use strict TypeScript under `agents-plugin-tool/frontend/src/`; preserve classic JS adapters. Build via `node frontend/build.mjs --install` from `agents-plugin-tool/`; generated assets remain ignored and are not committed.
- LF-only text; 40,960 B per-file soft limit for implementation source. Split cohesive helpers rather than expanding oversized modules; record byte counts and any existing baseline overage separately.
- All visible labels, reasons, tooltips, aria text and empty/error states require 11-locale parity. Use existing translation conventions, including the English key-use guards; do not hardcode mockup Korean strings in shipped logic.
- Keep existing drawer modes, legacy v1/VRMA read-only preview, clip/v2 load/save, locks, drafts, Undo/Redo, contextual strip, chat and inspector toggles functional. View navigation must not rewrite cue fields or dirty/save the AST.
- Onion-skin defaults OFF, samples at most two neighbors on each side, and renders skeleton/wireframe only with zero skinned-mesh duplication. Bound sampling, reuse/dispose resources, restore current live pose after neighbor evaluation, and safely show the normal viewport if sampling is unavailable or fails. Preserve on-demand rendering when idle/OFF.

## Non-Goals

No semantic property form editors (`expr` sliders, `prop` attach/world/detach/show, `reflex`, or optional `ik`/`look`/`blend` fields); no per-cue add/delete/duplicate/reset/mute/solo; no calibration R scale gizmo. These remain Studio AI agent work via existing MCP. No Clip V2 schema, MCP API, clip or store persistence format (the optional `ws.rig-studio.layout.v1` view fields in (2560) excepted), new shell variant, Quad View, or 4-point Multi-IK implementation is introduced here.

## Prior Decisions

- 2a2141b6c (2026-12-06, commit): "Mount Map A callout updated; Mount B/C untouched" — bearing: supports
- 261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1 (2026-12-06, Decisions): "Scope packaging — Wave 1 (unified manipulation + high-impact UX Quick Wins), splitting Wave 2 to a separate backlog ticket" — bearing: supports
- 5fb796e90 (2026-12-02, commit): "Expose timestamp-group selection only for the inspector; the parent confirmed that persistent evaluated tracks remain engine authority." — bearing: constrains
- e775ea015 (2026-11-29, commit): "Separated pure data/validators (model, exporting unchanged C.rigStudio), UI store/timeline/rail/shared inspector helpers (timeline, establishing internal C._rigStudio bridge)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Template, CSS, author TypeScript modules, classic stage/preview adapters and eleven locale tables |
| scope.surface | cross-module | Classic stage and transport bridge to TypeScript authoring, selection and evaluated playback |
| scope.new_public_symbol | no | Decisions exclude MCP API, schema and store changes |
| scope.new_type_contract | yes | Internal only: (2558) adds in-memory step provenance to compiled track cues, blend instances and marks in `companion-clip-v2/compile.ts`; never serialized, so no schema or MCP contract |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/selection-controller.test.ts; agents-plugin-tool/internal/wsdashboard/testdata/companion-rig-studio-selection.browser.cjs |
| complexity.reuse_points | confirmed | Read groupTimeline/selectTimelineGroup, mountStudioInspectorPanel, createSelectionSync and cueTransformCapability |
| complexity.side_effect_risk | high | Neighbor pose evaluation must restore live pose without changing draft, selection or playback |
| risk.correctness | high | Inherited channels, duration boundaries and sampling restoration must agree with runtime evaluation |
| risk.fit | high | Default lanes and inspector lifecycle share shell and selection seams with parallel viewport/IK work |
| risk.test | high | Real Chromium/WebGL, eleven locales, visual matching and restoration require integrated coverage |
| risk.security_or_contract | moderate | Read-only navigation and sampling must preserve AST bytes, dirty state and existing load/save contracts |

## Phases

### Phase 1: Default Eight-Lane Timeline and Active-Channel Inspector View

Implement the approved multi-row timeline in `#drawerTrackWrap` within the existing 232px `#studioDrawer`, with ruler, continuous playhead, authored-time diamonds, `dur` bars, read/scrub/click-to-jump, and frame-grid snapping (off/30/60 as in v2.1). Snapping applies to free movement only; authored-time jumps land exactly, per (2554). Display the eight approved rows in order: Pose/FK, IK, Look, Head, Face, Voice, Motion/Osc, Props/Mark. They are view groupings over existing opcodes using the (2556) mapping, not new schema channels. Multi-row diamonds and the compact `#lane` strip follow (2557). Include the All 8 lanes / Active only filter and optional compact strip. Switching views retains playhead and selection. Persist the view toggles per (2560). Preserve calibration/state-machine drawer behavior.

Mount `#w2ActiveNow` in `#studioInspectorProperties`. Derive the read-only summary from real cues active at t, including cues inherited from earlier timestamp groups. Read the compiled tracks and the in-memory step provenance described in (2558); playback ignores the provenance and existing `companion-clip-v2` engine tests stay green. While the simulator drives the preview, show the (2555) notice instead. Explain authored/editable, inherited/held, duration/interpolating, locked/read-only, and blocked/overridden channels where supported by actual runtime capability and ownership. Include authored @t navigation and focus links only for corresponding real 3D handles. Explain why an IK/prop/look channel cannot be edited at t without inventing an editor or copying fixture ownership rules into production.

Verify empty and loaded clips, overlapping channels and duration boundaries, inherited cues away from their authored timestamp, locks/read-only/blocked states, authored-time navigation, handle focus, frame snapping, filters and compact switching. Check that, with snapping on, a diamond or @t jump to an off-grid key (for example 0.35 s at 30 fps) lands exactly on that key, selects that group, and creates no keyframe on a later handle drag. Check the lane assignment of each opcode in (2556), the simulator notice in (2555), and loading saved layouts with and without the (2560) fields. Update suites that rely on `#lane [data-at]` per (2557). Assert view interactions preserve clip bytes/dirty state and Wave 1 selection/capability behavior. Add meaningful focused frontend tests at the existing author timeline/selection/inspector boundaries and localize Phase 1 controls as they are introduced. Phase 2 builds on this timeline/playhead projection.

### Result (56d03699b) - 2026-12-07

Landed in 4a4b1dd51, 089ed5bc8, b9d2b65ec, ad68fad9d, 8828b5270, 51561a2bc, 1467a0448, 03fd8e0d7, 56d03699b:

- `companion-clip-v2/compile.ts` attaches a non-enumerable, in-memory `StepSource {step, atS}` to track cues, blend instances, blend stop controls and marks (2558). It is never serialized, and the engine tests stay green. `value.ts` adds an optional `ValueProgram.timeVarying` flag (set by osc/pulse/noise/clock/sig, including nested programs) so fixed-frequency oscillators show as interpolating. `dynamic` is unchanged.
- Pure projections live in `companion-rig-studio-author/`:
  - `lanes.ts`: the (2556) mapping and grouped diamonds carrying dur/locked/dynamic.
  - `active-now.ts`: `activeAt` uses `latestAt` per track. Reasons are authored, inherited, interpolating, locked, read-only and blocked; blocked comes from the `ik-ownership.ts` rule. `ik_off` releases after its duration, blends stay active until stop tick + stop duration, and marks are active only at their tick.
  - `frame-snap.ts`: off/30/60.
- `wave2.ts` + `wave2-timeline.ts` draw the default eight-lane grid inside `#drawerTrackWrap` of the 232px drawer:
  - Contents: ruler, continuous playhead, diamonds, labeled dur bars, dotted holds and a four-token legend.
  - Drawer bar: `#btnLaneScope` (All 8 / Active only) and `#btnCompact` sit before More.
  - Compact mode keeps the existing `#lane` strip and drag-retime (2557).
  - Snapping applies only to free scrub, ruler clicks, playback display and frame stepping. Diamond and @t jumps land exactly (2554).
  - `layout.ts` persists laneScope, compact, snapFps, onionCount and onionStride (2560).
  - `workspace.ts` adds only one mount call plus sync/time hooks. The classic transport snaps through the optional `S.author.snapTime`.
- `active-now-panel.ts` mounts the read-only `#w2ActiveNow` card first in `#studioInspectorProperties`, with owner chips, reasons, @t links and focus links only for real 3D handles.
  - During playback it refreshes in ~4 Hz frame buckets, including IK ownership. The timeline never samples the limb context.
  - While the simulator drives the preview, a localized notice replaces the diagnostics. The card stays visible in the simulator drawer and returns to Properties when the simulator stops (2555).
- 70 new keys localized in all 11 locale tables.

Decisions:

- Snapping uses `Math.round` (0.35 s at 30 fps → 11/30) and applies to free movement only.
- Added `timeVarying` instead of widening `dynamic`, so playback semantics stay unchanged.
- Duration boundaries:
  - t == tick: authored.
  - tick < t < tick+dur: interpolating, with a fraction.
  - t ≥ end: inherited.
  - Dynamic or time-varying cues: interpolating for the whole hold.
- Global read-only and locks apply to every item. Intrinsic transform-capability read-only applies only to bone/ik/look/hips/prop.
- Blend stop provenance tells a replacing blend apart from an explicit `blend_off`. A child's done flag does not retire an instance.
- wave2 watches `#studioSim` `data-playback` because the simulator status callback reports only badge transitions.
- The v2.1 mockup's cue filter is not implemented. It is not among the approved additions, and semantic browsing is Studio agent work (2541).
- Lite review found one Important issue: playback-time diagnostics skipped IK ownership, so FK cues overridden by IK showed as held. Fixed in 56d03699b, which adds a paused → playing → paused regression asserting the blocked reason, blockedBy link and owner row.

Verification (full outputs read; integrated runs are in the Phase 2 Result):

- Focused node tests for lanes/active-now/frame-snap/wave2/active-now-panel/layout pass (27/27 for active-now-panel/wave2/active-now after 56d03699b).
- Integrated Chromium Wave 2 acceptance passes:
  - Under Snap 30, diamond and Active Now @t jumps to the off-grid 0.35 s key land exactly and select that group. A later real handle drag makes a dirty draft at 0.35 s and adds no timestamp.
  - Free scrub, Snap 30 arrow steps, Active only and compact keep time and selection.
  - Lanes follow (2556).
  - Shown reasons include inherited, interpolating, locked, read-only and FK blocked by hand IK.
  - The simulator notice appears and diagnostics resume after it stops.
  - Old and new saved layouts load.
  - View operations preserve clip bytes and dirty state.

### Phase 2: Lightweight Default-OFF Live Onion-Skin, 11-Locale Parity, and Visual Verification

Add `#w2OnionGroup` to the actual viewport toolbar and options to `#studioPopLayer`, matching approved v2.1. Render previous/next skeleton or wireframe ghosts with distinct reference colors and neighboring-frame controls; keep at most two samples per side, clamped to valid clip times. Respect the reference's spacing options without treating them as new clip fields. Reuse the real evaluated pose path and preserve current pose, playhead, draft and selection after sampling. Handle clip switching, disabled state, missing rig/evaluable clip and disposal without leaked resources or duplicated skinned meshes. Suspend the onion while the simulator drives the preview (2555). Keep ghosts out of agent captures and the PiP pass, and do not resample while a capture moves the playhead (2559).

Complete 11-locale parity and exercise the integrated UI in Chromium using the existing browser-test patterns under `agents-plugin-tool/internal/wsdashboard/testdata/` (notably `companion-rig-studio-4pane.browser.cjs`, `companion-rig-studio-layout.browser.cjs`, and `companion-rig-studio-selection.browser.cjs`). Verify the following before recording the Result:

- Capture the implementation and approved v2.1 mockup at matching viewport size, theme, playhead and comparable fixture state; compare them side by side. Record artifact paths and any explained differences. Check default eight lanes, filled drawer space, Active only, compact mode, Active Now reasons/links, and onion OFF/ON/options; check dark/light and narrow layouts for clipping or overlap.
- Confirm onion defaults OFF on initial load, previous/next samples track scrubbing/playback, boundary times are safe, OFF restores ordinary viewport rendering, and missing/failed samples fall back cleanly. Confirm zero skinned-mesh duplication and no mutation of clips, drafts, locks, selection or stores by the overlay. Confirm the onion stays OFF after reload even when it was ON before (2560). Confirm it is disabled while the simulator runs and resumes afterwards (2555). Confirm agent captures and the PiP view contain no ghosts (2559).
- Run `npm run --prefix frontend verify` and `node frontend/build.mjs --check` from `agents-plugin-tool/`, plus focused Rig Studio frontend/browser regressions for changed behavior. Use event-driven browser readiness and the testing manual's bounded waits for any Go support changes.
- From `agents-plugin-tool/`, run `go test ./internal/wsi18n -run 'TestEveryUsedKeyIsInTheEnglishTable|TestEveryEnglishKeyIsUsed' -count=1` and check all eleven locale tables have the new keys. Verify labels, diagnostics, accessible names and fallback states in Chromium.
- Reopen existing clip/v2 fixtures and legacy read-only clips successfully; verify unchanged schema/MCP/store contracts. Record LF checks and per-file byte sizes against the 40,960 B soft limit. Separate pre-existing failures from regressions with evidence.

### Result (72a26aa7c) - 2026-12-07

Landed in 28bfbaebd, cf11b75cc, 229b5ea64, 72a26aa7c (the Phase 1 fixes 1467a0448, 03fd8e0d7 and 56d03699b were verified together with this phase):

- `onion.ts` + `onion-control.ts` add a default-OFF skeleton onion.
  - `#w2OnionGroup` sits in `.rs-vp-bar`; its options are in `#studioPopLayer`.
  - Ghosts are previous (cyan) and next (amber) line skeletons, at most two per side, clamped to valid clip times.
  - Count and stride persist; ON never does.
  - It samples the real preview asset and restores the live pose through `evaluateCurrentPose`. Sampling is frame-keyed and runs at most 4 Hz during playback.
  - While the simulator runs, the toggle is disabled with a localized reason (2555).
  - The stage hook in `dashboard-companion-rig-studio-stage.js` (+457 B) exposes `getOnionHost()` and a `ws-onion` scene group. That group is hidden around the PiP pass and is part of the capture helpers.
  - `capture-busy.ts` suspends sampling while an agent capture moves the playhead (2559).
  - No skinned meshes are copied.
- Browser coverage:
  - New `companion-rig-studio-wave2.browser.cjs` plus Go wrapper: integrated acceptance, with optional captures via `WS_RIG_STUDIO_QA_SHOTS`.
  - New `companion-rig-studio-onion.browser.cjs` plus Go wrapper.
  - The layout/markup/phase2/phase3/clip-v2/phone-parity/coauthor suites no longer rely on `#lane [data-at]` (2557).
  - The classic Node Three.js stubs now model `dispatchEvent`.

Decisions:

- Onion and springs: paused sampling reuses the existing dt=0 scrub spring settle. Resampling during playback (at most 4 Hz) re-settles springs; there is no private spring snapshot. This is accepted as T1 cosmetic behavior behind a default-OFF toggle.
- Explained differences from the v2.1 mockup:
  - No cue filter (see Phase 1).
  - Compact keeps the existing timestamp chips instead of a new compact variant.
  - The onion popover uses production anchoring and translated frame labels, without the mockup-only hint text.
  - The desktop shell clips at 390px. This predates the ticket: the grid at `dashboard-companion-rig-studio.css:244-246` is untouched by this branch, and the new legend and rows fit inside the existing drawer.
  - The real VRM, fixtures and live chat differ from the mock content.

Verification (full outputs read):

- `npm run --prefix frontend verify`: pass at 72a26aa7c (lead rerun) and again at 56d03699b.
- `node frontend/build.mjs --install` then `--check`: pass, 37 bundles.
- `go test ./internal/wsi18n -count=1`: pass.
  - 70 scoped keys × 11 tables with equal placeholder sets (/private/tmp/wave2-visual/locale-parity.tsv).
  - ko-KR, ja-JP and de-DE labels, aria, fallback and bounds checked in Chromium at 1440/1120/960 and phone widths, dark and light.
- `go vet ./internal/wsdashboard ./internal/wsi18n`, `gofmt -l` and `git diff --check`: pass.
- `go test ./internal/wsdashboard -count=1 -timeout=20m` without the browser env: pass (709 s).
- Chromium `CompanionRigStudio|CompanionClipV2` full selector: only the four pre-existing failures listed below.
  - Passing: layout, selection, onion, limb, quad, mixer, coauthor, phone and Wave 2.
  - After 56d03699b, the Wave 2 and Onion wrappers pass again (61.4 s).
- Visual comparison. References are Chromium captures of the approved v2.1 mockup; the implementation uses real fixtures. Both at t=0.60, 30 fps, matching viewport and theme. Every pair was inspected as PNGs.
  - compared /private/tmp/wave2-visual/impl-default.png vs /private/tmp/wave2-visual/ref-default.png: match
  - compared /private/tmp/wave2-visual/impl-active.png vs /private/tmp/wave2-visual/ref-active.png: match
  - compared /private/tmp/wave2-visual/impl-compact.png vs /private/tmp/wave2-visual/ref-compact.png: mismatch (explained: existing compact chips)
  - compared /private/tmp/wave2-visual/impl-onion.png vs /private/tmp/wave2-visual/ref-onion.png: match
  - compared /private/tmp/wave2-visual/impl-options.png vs /private/tmp/wave2-visual/ref-options.png: mismatch (explained: production popover anchoring, translated labels, no mockup hint)
  - compared /private/tmp/wave2-visual/impl-light.png vs /private/tmp/wave2-visual/ref-light.png: match
  - compared /private/tmp/wave2-visual/impl-narrow1120.png vs /private/tmp/wave2-visual/ref-narrow1120.png: match
  - compared /private/tmp/wave2-visual/impl-narrow960.png vs /private/tmp/wave2-visual/ref-narrow960.png: match
  - Also inspected: narrow light, ja/de at 1440, and ko/ja/de phone dark/light captures in the same directory.
- Onion acceptance:
  - Defaults OFF and stays OFF after reload.
  - Samples track scrubbing and playback; boundary times are safe.
  - OFF restores normal rendering, and a missing rig falls back cleanly.
  - No skinned-mesh duplication, and no mutation of clips, drafts, locks, selection or stores.
  - Disabled while the simulator runs, resumes afterward.
  - No ghosts in agent captures or PiP.
- Bytes and LF:
  - 56 files, +3779/−43. All 45 authored code files are under 40,960 B and LF-only.
  - Largest: `workspace.ts` 39,522 B. Others near the limit: `dashboard-companion-rig-studio.js` 38,686 B, `companion-rig-studio.tmpl` 37,778 B, `dashboard-companion-rig-studio-stage.js` 36,574 B.
  - The 11 locale JSON tables already exceeded the limit at base (/private/tmp/wave2-visual/byte-lf.tsv).
  - No new `time.Sleep`/`time.After` in Go tests.
- Compatibility T0: no Clip V2 schema, MCP, daemon-store or session-store change. Std, v2 and legacy read-only clips reopen unchanged.

Pre-existing failures (reproduced at 089ed5bc8, not regressions):

- ClipV2 motion, cjs 152/256.
- Classic Studio, cjs 228.
- Markup busy-upload, cjs 496.
- 4-pane followups, cjs 198. With that step skipped locally, the baseline also times out at `action():355` after `studio.sm.focus` with `frameDriverActive=true` (/private/tmp/wave2-visual/baseline-4pane-focus.log).
- `companion-stage-window-pending.test.ts:86`: a minute-boundary timer flake in files this branch does not touch; a rerun passes.


## Resolution (2026-12-07)

Phase 1 eight-lane timeline + Active Now and Phase 2 onion/locale parity/visual verification landed; lite review Important fixed.
