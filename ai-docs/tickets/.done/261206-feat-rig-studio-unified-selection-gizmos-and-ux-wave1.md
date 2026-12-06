---
title: "Rig Studio 조작 체계 통합 · 소품/IK 회전 · 폴 뷰포트 조작 · ESC 해제 및 UX Quick Wins (Wave 1)"
related:
  261206-feat-rig-studio-active-channels-and-semantic-cue-editor-wave2: follow-up Wave 2 (active-channel inspector, semantic cue editor, timeline lanes, live onion-skin)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: d72b28b6aafff8f8
sage-review-design-reviewed: d72b28b6aafff8f8
completed: 2026-12-06
---

# Rig Studio Unified Selection, Viewport Gizmos, Rotation, Pole Manipulation, ESC Deselect, and UX Quick Wins (Wave 1)

## Background

Live user dogfooding on `avatarsample_m2` (post-`ca8e911c8`) revealed that Rig Studio's UI indicators, Eye-menu modes, `W`/`E` toolbar, Inspector cue rows, and 3D viewport gizmos felt completely disconnected. Two parallel read-only source audits at `develop @ 004448487` traced every symptom to six concrete architectural faults:

1. **Eight disconnected selection/mode state stores with no single source of truth (SoT)**:
   - Classic page `state.mode` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js:105-113`),
   - Stage `activeMode` (`dashboard-companion-rig-studio-stage.js:59,123-124`),
   - Workspace `selectedStep`/`selectedSlot` (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts:78-79`),
   - Inspector private WeakMap `selected={cueKey,slot}` (`inspector.ts:22-30`),
   - Authoring controller `activeCue` (`authoring-controller.ts:60-61`),
   - Stage gizmos `selectedBone`/`transformMode`/`authorBinding` (`dashboard-companion-rig-studio-stage-gizmos.js:24-39`),
   - Stage V2 authoring (`stage.ts:27-30`),
   - Toolbar private `mode="rotate"` (`toolbar.ts:35-49`).
2. **Inspector cue selection overwrites Eye mode and viewport hint to `"ik"`**:
   - Every Inspector cue click calls `selectAuthorBone(null)` (`workspace.ts:274`), which emits `onGizmoSelect({mode: "ik", bone: null})` (`dashboard-companion-rig-studio-stage-gizmos.js:117-130`), forcing the Eye-menu highlight and bottom viewport hint (`dashboard-companion-rig-studio-timeline.js:54-78`) to say hand IK even when editing a pole, prop, look, or pose cue.
3. **Eye-menu `IK / Pole / Look / Prop` modes are dead legacy switches in Clip V2**:
   - `syncStageMode()` sets `clipEditable = false` (`dashboard-companion-rig-studio-timeline.js:81-115`), and while `authorBinding` is active, legacy handle positioning and attachment return early (`dashboard-companion-rig-studio-stage-gizmos.js:433,463`). Clicking `Pole` in the Eye menu leaves the active gizmo stuck on the hand target instead of switching to the elbow pole.
4. **Single shared `"look"` sphere + invisible elbow pole + one-way picking**:
   - All Clip V2 cue kinds reuse one `"look"` sphere (`stage-gizmos.js:43-48,575-576`; `stage.ts:43-65`). Selecting `ik:hand_l` shows only the hand target; the elbow pole is unreachable in the viewport unless the user finds the `[폴]` button inside the Inspector row, and clicking the viewport handle only reattaches without updating Inspector highlight or mode.
5. **Fake `W`/`E` toolbar state + missing `prop` / `ik` rotation gizmo writeback**:
   - `toolbar.ts` updates its own button highlight while `setAuthorTransform()` hard-forces all non-bone cues to `translate` and `setAuthorGizmo()` resets TransformControls to `translate` (`stage-gizmos.js:105-113,597-606`). Although Clip V2 playback and schema (`companion-clip-v2/track.ts:82-97,164-183`; `validate.ts:44-46`) already evaluate `worldRotation = baseRotation * EulerXYZ(rot)` for `prop` and `ik` (`rot`, `rot_of`, `aim`), `gizmo.ts:20-28,181-209` has no rotation writeback channel.
6. **No viewport `ESC` deselect + stale `selectedSlot` on seek + asymmetric edit-away-from-cue-time**:
   - Pressing `ESC` has no viewport deselect handler (`none` selection state that survives `pose()` without clearing Draft edits), so an active gizmo keeps intercepting raycasts (`stage-gizmos.js:369-375`).
   - Seeking to another timestamp group does not reset `selectedSlot`, letting `"pole"` leak onto an auto-selected `prop`/`look` cue (`workspace.ts:330-348`).
   - When the playhead differs from the selected cue's timestamp, numeric chip edits patch the original cue (`authoring-controller.ts:561-591`) while viewport gizmo drags insert/rebind a new cue at the current playhead (`authoring-controller.ts:595-628`).
   - Inspector chips display raw relative AST paths (`[2][1][2]`, `[3].rot[0]` via `numbers.ts:23-42`) without semantic labels/units or `Shift`/`Alt` scrub modifiers, and toolbar button focus suppresses `W`/`E`/`K`/`C` shortcuts (`shortcuts.ts:5`) while `Space` lacks an `e.repeat` guard and numeric-input `ESC` can bubble into Inspector close (`inspector.ts:236` -> `inspector-panel.ts:21`).

## Decisions

- **(2502) Core viewport selection & handle model — Contextual viewport strip + unified Selection SoT + co-rendered active IK pole handle**:
  - Introduce a single Selection & Gizmo Controller (SoT) owning `{ kind: "cue" | "bone" | "calibration" | "none", cueKey, slot, transformMode, space }`. Inspector, viewport gizmos, `W`/`E` toolbar, and bottom hint derive from this state alone.
  - Remove the dead `IK / Pole / Look / Prop` (`segModes`) editing buttons from the Eye (View) popover; keep Eye strictly for view/display toggles (grid, joint dots, prop preview, slot framing, PiP).
  - Add a compact contextual viewport strip displaying the active target and live switches (e.g., `ik:hand_l -> [Target | Pole]`, `prop:phone -> [Move W | Rotate E]`, plus explicit readonly/disabled reasons when applicable).
  - When an IK cue with a pole is selected, co-render its elbow pole handle in the 3D viewport together with a dashed elbow-to-pole tether line so the user can click/drag either the hand target or the elbow pole directly in the viewport and automatically flip `slot` between `"target"` and `"pole"`.
  - Add an explicit `none` selection state that survives `pose()` refreshes without discarding Draft edits, reachable via `ESC`.
  - *Rejected*: (b) Persistent Maya/Blender-style always-on handles for every active cue (risks viewport clutter and requires cue auto-creation rules for absent cues); (c) Minimal patch without contextual bar or co-rendered viewport pole handle (leaves elbow pole discovery tied to Inspector `[폴]`).
- **(2503) Scope packaging — Wave 1 (unified manipulation + high-impact UX Quick Wins), splitting Wave 2 to a separate backlog ticket**:
  - Wave 1 bundles the unified selection/gizmo/rotation/pole/`ESC`/edit-time architecture together with localized, high-impact frontend Quick Wins: semantic axis/parameter labels (`X`/`Y`/`Z`, `Rx`/`Ry`/`Rz`, units `m`/`°`/`s`) replacing raw `[2][1][2]` paths, `Shift` (fine) / `Alt` (coarse) numeric scrubbing, shortcut focus hygiene (`W`/`E`/`K`/`C` after toolbar clicks, numeric `ESC` stopPropagation, `Space` `e.repeat` guard), and missing standard shortcuts (`,` / `.` frame step, `F` focus selection, `H` toggle gizmo visibility).
  - Wave 2 (active-channel Inspector across earlier timestamps, semantic cue editors for `expr`/`prop`/`reflex`/`blend` + per-cue CRUD, timeline channel lanes, live viewport onion-skin) is captured separately in `261206-feat-rig-studio-active-channels-and-semantic-cue-editor-wave2`.
  - *Rejected*: (b) Minimal manipulation-only slice deferring labels/scrub/shortcuts; (c) Single monolithic epic combining Wave 1 and Wave 2.
- **(2504) Edit-away-from-cue-time unification — Default edits the selected source cue; explicit key/toggle creates a new cue at current playhead**:
  - Both Inspector numeric chip edits and 3D viewport gizmo drags MUST obey the same rule when playhead time != selected cue timestamp: by default, both edit the selected source cue in place (preventing accidental duplicate keyframe proliferation), and when the user explicitly toggles `[Key at Playhead]`, both insert/rebind a cue at the current playhead timestamp. `K` / Auto-Key act as commit triggers under that targeting, as Decision (2511) specifies.
  - Display a clear target-time badge in the contextual bar / Inspector header showing whether edits target `Source @ t=0.00s` or `New key @ t=1.20s`.
  - *Rejected*: (b) Always auto-inserting a new cue at playhead on any edit; (c) Keeping the current numeric-vs-gizmo asymmetry with a warning badge only.
- **Compatibility tier (T0 frontend-only)**:
  - Zero Clip V2 schema, MCP tool, Go API, or persisted store format changes. Existing Clip V2 JSON documents (`rot`, `rot_of`, `aim`, `pole`, `prop`, `ik`, etc.) remain 100% unchanged and backward-compatible.
- **(2511) Targeting switch vs. commit triggers — a sticky `[Key at Playhead]` toggle is the sole targeting switch; `K` and Auto-Key stay commit triggers**:
  - This decision states how (2504)'s "`K` / Auto-Key" clause works under the existing Draft commit contract (`1e671dc71`: every numeric and gizmo cue edit enters the in-memory Draft overlay in `pose-draft.ts`, and only `key()` or Auto-Key commits it, through the classic history manager).
  - Targeting state `editTarget: "source" | "playhead"` lives in the Selection SoT and defaults to `"source"`. The sticky `[Key at Playhead]` toggle on the target-time pill is the only control that changes it. Auto-Key does not change it, and neither does `K`.
  - `K` (and Auto-Key at gesture end) commits the dirty Draft wherever it targets: the selected source cue at `t0` in `edit-source`, the playhead `t` in `key-at-playhead`. Commits keep going through the classic history manager.
  - `K` with no dirty Draft keys **only the currently selected FK bone** via the stage bone controller's `getAuthorBoneEdit()` (a single `bone` cue, plus a `hips` position cue when `hips` is selected) at the playhead. With no bone selected it is a no-op. It MUST NEVER call `getHumanoidPose()` or write a full 54-bone `pose` cue, and it must not wipe existing `pose` ASTs. This matches the P0 fix to `authoring-controller.ts` `function key` that the main lead is landing on `develop` ahead of Wave 1; rebase onto that fix rather than reintroducing the full-pose fallback. Pre-implementation check: if `grep -n getHumanoidPose agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/authoring-controller.ts` still shows the call inside `function key` on the implementation base, stop and report to the lead instead of reimplementing the P0 fix in parallel. At promotion time (`7294b8171` lineage) the fallback is still present.
  - *Rejected*: (b) Literal reading where `K`/Auto-Key force playhead targeting and source edits bypass the Draft (loses Draft preview/undo for source edits and leaves edit-source without a Draft commit path); (c) `K` forces playhead targeting plus a separate "Apply to source" verb (a second commit verb and shortcut).
- **(2512) Eye-mode retirement inventory — delete the legacy mode store outright over keeping a hidden compatibility mode**:
  - Retire together: `#segModes` markup in `companion-rig-studio.tmpl` (`grep -n segModes`), classic `ui.segModes` lookup, its click listener and `setGizmoMode()` in `dashboard-companion-rig-studio.js`, the `segModes` button loop in `syncStageMode()` (`dashboard-companion-rig-studio-timeline.js`), the stage `activeMode` variable with `getActiveMode`/`setActiveMode` (`dashboard-companion-rig-studio-stage.js`) and their readers in `dashboard-companion-rig-studio-stage-gizmos.js`, plus the now-unused i18n keys `js.companion.rig_studio.gizmo_modes` and `js.companion.rig_studio.mode.{ik,pole,look,prop}` from all 11 locale tables (confirm each key has no remaining reader first).
  - Classic `state.mode` survives only as a read-only value derived from the Selection SoT (so `window.WsRigStudio.getState().mode` and hint lookups keep a defined value for existing browser tests); nothing writes it from the Eye popover or `onGizmoSelect`.
  - Prop calibration keeps working only through the calibration drawer (`kind: "calibration"`), which already bypasses mode routing (`onGizmoDragState` `(1994)` branch). The non-calibration `state.mode === "prop"` legacy branch in `syncStageMode()`/`onGizmoDragState` is removed.
  - Stage `activeMode` readers to retire or re-derive (`grep -n "activeMode\|ActiveMode\|setMode(mode"` across `dashboard-companion-rig-studio-stage.js`, `-stage-gizmos.js`, `-preview.js`): stage `setMode(mode)` and the `getDebugState` `activeMode` field; the stage-gizmos legacy attach/drag branches keyed on `activeMode`; and `syncLegacyGizmoPositions({ activeMode })` in `dashboard-companion-rig-studio-preview.js`. `dashboard-companion-vrm-colead-frame.js` has an unrelated local `activeMode` and stays untouched.
  - The legacy `ik`/`pole`/`look` gizmo visibility, attachment and drag branches are deleted, not derived. They only run when `clipEditable` is true, and its sole caller (`syncStageMode()` in `dashboard-companion-rig-studio-timeline.js`) always passes `false`. The legacy `prop` gizmo visibility and attachment stay, but are driven by Selection SoT `kind === "calibration"` (with the existing `setCalibrationProp` target) instead of `activeMode === "prop"`, so calibration-drawer prop editing keeps working.
  - Update the obsolete `segModes` -> `popView` assertion in `internal/wsdashboard/companion_rig_studio_phase1_test.go` (`grep -n segModes`), plus every reference to the retired symbols in the classic JS tests (`grep -ln "activeMode\|ActiveMode\|segModes\|setMode" internal/wsdashboard/frontend-companion-rig-studio*.test.js`; at review time: `-gizmos-pivot`, `-history`, `-joint-dots`, `-pip`, `-v2`, and the base `frontend-companion-rig-studio.test.js`). Keep assertions that test TransformControls `setMode`. The `-pip` test's `applyClipSample(..., true)` cases (production never passes `editable: true`) that exercise legacy `ik`/`pole`/`look` gizmos are deleted along with those branches. Any calibration prop-gizmo assertion is preserved or re-pointed to the `kind === "calibration"` drive so that coverage is not lost.
  - *Rejected*: Keeping `activeMode` as a hidden fallback store — it would reintroduce a second selection source of truth, which (2502) removes.
- **(2513) Byte-budget placement — new behavior lives in new TS modules and new test files over extending near-limit files**:
  - `workspace.test.ts` (40,415 bytes) and `authoring-controller.test.ts` (40,490 bytes) have under 550 bytes of headroom: new tests go into new focused files (for example `selection-controller.test.ts`, `rotation-writeback.test.ts`, `edit-target.test.ts`, `cue-field-labels.test.ts`, `viewport-shortcuts.test.ts`). Existing test files receive only deletions or minimal assertion updates.
  - The classic `dashboard-companion-rig-studio.js` (2,526 bytes headroom) receives only the Eye-wiring deletions, the `Space` `e.repeat` guard, and at most a thin bridge call. The new `,`/`.`/`F`/`H` shortcuts, the `Escape` priority chain, and the contextual strip are implemented in TS modules under `companion-rig-studio-author/`.
  - *Rejected*: Raising or bypassing the 40,960-byte limit, or splitting existing test files as a side refactor.
- **(2514) Frame-step and shortcut key matching — `,`/`.` step ±1/30 s, `Shift+,`/`Shift+.` jump to the previous/next key, matched by `event.code` over `event.key`**:
  - `,`/`.` seek ±1/30 s, clamped to `[0, duration]` through the existing seek path. `Shift+,`/`Shift+.` reuse the existing `actions.previous()`/`actions.next()` keyframe navigation. Matching uses `event.code` (`Comma`/`Period`, `KeyF`, `KeyH`) because `Shift+,` yields `<` in `event.key` on US layouts. All new shortcuts go through `canUseStudioShortcut()`.
  - `H` hides gizmo/helper rendering and picking without changing the Selection SoT. `F` frames the selected handle or bone, or the full body when the selection is `none`.
  - *Rejected*: Treating the ticket's "frame step *or* previous/next key" wording as a single overloaded key.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- **Implementation Conventions manuals (read before editing matching paths)**:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-typescript.md`
  - `ai-docs/manuals/companion-pet-rigging.md`
- **40,960-byte single-file source limit & LF-only line endings**:
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` is currently **40,355 bytes** (only **605 bytes** headroom) and `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts` is **38,299 bytes** (only **2,661 bytes** headroom).
  - Do NOT bloat `stage.js` or `workspace.ts`. Put the new unified Selection & Gizmo Controller, rotation gizmo adapter, semantic label mapper, and contextual viewport strip into dedicated focused TypeScript modules under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` (and keep every touched file strictly `< 40,960` bytes, LF-only, never editing `.gitattributes`).
  - Source-byte audit (2026-12-06; raw file bytes, all 13 files have zero CR bytes). Headroom is distance to 40,960; strict compliance permits one fewer added byte. “Little” means less than 4,096 bytes (10% of the limit).

  | Edit target | Bytes | Headroom | Flag |
  |---|---:|---:|---|
  | agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js | 40,355 | 605 | little headroom |
  | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts | 38,299 | 2,661 | little headroom |
  | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/inspector.ts | 15,357 | 25,603 | below limit |
  | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/authoring-controller.ts | 30,731 | 10,229 | below limit |
  | agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-gizmos.js | 27,642 | 13,318 | below limit |
  | agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-timeline.js | 16,042 | 24,918 | below limit |
  | agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js | 38,434 | 2,526 | little headroom |
  | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/gizmo.ts | 10,804 | 30,156 | below limit |
  | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/stage.ts | 5,864 | 35,096 | below limit |
  | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/toolbar.ts | 6,263 | 34,697 | below limit |
  | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/shortcuts.ts | 786 | 40,174 | below limit |
  | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/numbers.ts | 5,905 | 35,055 | below limit |
  | agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl | 34,736 | 6,224 | below limit |

- **Expression-valued `rot` / `aim` safety**:
  - For `prop` and `ik` rotation writeback, compute local Euler XYZ `rot` from `inverse(baseRotation) * desiredWorldRotation` where `baseRotation` matches Clip V2 playback (`companion-clip-v2/track.ts:82-97,164-183`: attached socket or captured/inherited prop orientation, pinned IK orientation, then `rot_of` override and finally `aim` override, else identity; agents-plugin-tool/frontend/src/lib/companion-clip-v2/track.ts#L82-L97, agents-plugin-tool/frontend/src/lib/companion-clip-v2/track.ts#L147-L181).
  - When `rot` is a non-literal expression or `aim` prevents unambiguous static Euler writeback, do NOT silently overwrite the expression; mark rotation readonly and surface an explicit reason in the contextual strip.
- **Draft preservation on `ESC` deselect**:
  - Clearing selection (`kind: "none"`) MUST preserve uncommitted Draft edits (never call `authoring.clear()`).
- **i18n parity across all 11 locales**:
  - Any new user-facing string (contextual strip labels, target/pole badges, edit-time badge, readonly reasons, shortcut tooltips) MUST be added to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` and pass `go test ./internal/wsi18n/...`.
- **Dashboard styling discipline**:
  - Follow `ai-docs/manuals/dashboard-style.md` (tonal surfaces, canonical CSS tokens, zero hardcoded hex colors outside tokens, dark + light theme legibility).
- **Out of scope (deferred to Wave 2 `261206-feat-rig-studio-active-channels-and-semantic-cue-editor-wave2`)**:
  - Active-channel Inspector listing cues from earlier timestamps, semantic cue editors (`expr` facial sliders, `prop` attach/show dropdowns, `reflex`/`blend` editors, per-cue add/delete/mute/duplicate), timeline channel lanes/duration bars, live viewport onion-skin/ghost overlay, and calibration-strip 3D scale gizmo.

## Prior Art

- Existing Clip V2 playback rotation composition: `agents-plugin-tool/frontend/src/lib/companion-clip-v2/track.ts:82-97,147-183`.
- Existing IK-over-FK raycast hit preference and Alt+Click orbit pivot: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage-gizmos.js:278-356`.
- Existing gesture transaction and cue-identity preservation: `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts:744-773` and `authoring-controller.ts:594-649`.
- Existing Escape handling hierarchy: `popover.ts:52-57`, `inspector-panel.ts:20-27`, `inspector.ts:235-236`, `pack-modals.ts:320-325`, `studio-context-chip.ts:85`, `markup-controller.ts:239-249`.

## Prior Decisions

- 52a5f8618 (2026-12-06, commit): "Draft overlays drive inspector and gizmo selection; native cue identity rebinding avoids DOM click workarounds and stale committed-document indices." — bearing: constrains
- 1e671dc71 (2026-12-05, commit): "Use the existing classic history manager for Key, Auto-Key gestures, all timeline mutations, and lock restoration. Locks remain session sidecars and never enter the v2 AST." — bearing: constrains (contradiction candidate resolved by Decision (2511))

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/, agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl and classic JS assets, agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | Selection state crosses TypeScript authoring and classic stage/toolbar bridges; no new external API planned |
| scope.new_public_symbol | no | Decisions exclude MCP, Go API and Clip V2 schema changes |
| scope.new_type_contract | yes | New internal canonical selection shape and rotation GizmoEdit channel replace the current translation/direction union in agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/gizmo.ts#L20-L28 |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/authoring-controller.test.ts, workspace-gesture.test.ts, gizmo.test.ts; agents-plugin-tool/internal/wsdashboard/companion_rig_studio_4pane_browser_test.go |
| complexity.reuse_points | confirmed | Read workspace pose/gesture flow, stage authoring adapter, gizmo edit union, playback orientation(), toolbar and shortcut guard |
| complexity.side_effect_risk | high | Rebinding selection and edit timestamps changes draft/history behavior across numeric and viewport edits |
| risk.correctness | high | Quaternion composition, expression preservation, cue identity and source/playhead targeting must agree |
| risk.fit | high | Unified state replaces eight distributed stores across classic JS and TypeScript while preserving calibration and overlay behavior |
| risk.test | high | WebGL picking/rotation, event propagation, drafts, 11 locales and Chromium interaction coverage span runtimes |
| risk.security_or_contract | moderate | Serialized schema stays fixed but rotation writes and K/Auto-Key must preserve expressions, locks and existing draft commit contracts |

## Phases

### Phase 1: Unified Selection SoT, Rotation & Co-Rendered Pole Gizmos, ESC Deselect, Edit-Time Unification, and UX Quick Wins

#### 1. Single Selection & Gizmo Controller (SoT) + Eye Menu Cleanup
- Add a focused TS module (e.g., `selection-controller.ts`) owning the canonical selection state:
  - `kind`: `"cue" | "bone" | "calibration" | "none"`
  - `cueKey`: stable cue identity (when `kind === "cue"`)
  - `slot`: `"target" | "pole"` (for IK cues; automatically reset to `"target"` whenever `cueKey` or `kind` changes — fixes the stale `"pole"` leak on timeline seek)
  - `bone`: VRM humanoid bone name (when `kind === "bone"`)
  - `transformMode`: `"translate" | "rotate"` (clamped to the active target's real capability set so `W`/`E` toolbar state NEVER disagrees with `TransformControls`)
  - `space`: `"local" | "world"`
  - `explicitNone`: boolean flag set by `ESC` / empty-click deselect so `pose()` refreshes do NOT auto-reselect another cue until the user explicitly selects a cue/bone or switches clips.
- Retire the dead `IK / Pole / Look / Prop` (`segModes`) buttons from the Eye popover (`agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl:283-307` and its classic JS wiring in `dashboard-companion-rig-studio.js`), deleting the full inventory in Decision (2512). Keep grid, joint dots, prop preview, slot framing, and PiP intact.
- Remove the forced `{ mode: "ik", bone: null }` side effect when clearing bone selection (`dashboard-companion-rig-studio-stage-gizmos.js:117-130`); derive viewport hints (`dashboard-companion-rig-studio-timeline.js:54-78`) directly from the unified selection state.
- Make selection bidirectional across Inspector and Viewport:
  - Clicking a `bone` cue row in Inspector selects that FK bone in the viewport (and highlights the row).
  - Clicking an active 3D viewport handle (IK target, co-rendered pole, prop, look, or FK bone marker) updates the Selection SoT, highlights the corresponding Inspector row (when present in the current group), and syncs the contextual strip and toolbar.

#### 2. Contextual Viewport Strip + Co-Rendered IK Pole Handle & Tether
- Render a compact contextual strip in the Rig Studio viewport header/HUD showing:
  - Active selection identity (e.g., `ik:hand_l`, `prop:phone`, `look`, `bone:rightUpperArm`, or `No selection`),
  - Inline `[Target | Pole]` switcher whenever the selected IK cue supports a pole (including a clear readonly reason if the pole expression is anchor-bound/readonly),
  - Capability-aware `[Move W | Rotate E]` buttons reflecting actual TransformControls capability (disabling/explaining unavailable modes instead of lying),
  - Target edit-time pill (`Source @ t=0.00s` vs `New key @ t=1.20s`, wired to Deliverable 5).
- Replace the ambiguous single `"look"` sphere metadata for V2 cues with target-accurate visual/pickable handles:
  - When an `ik` cue is selected and has a resolved `pole` point, render BOTH the hand target handle AND a distinct elbow pole handle (octahedron or distinct accent marker) plus a subtle dashed tether line from the evaluated elbow joint to the pole handle.
  - Clicking either the target handle or the pole handle in the 3D viewport immediately switches `slot` (`"target"` <-> `"pole"`) and attaches `TransformControls` to the clicked handle (respecting readonly pole expressions cleanly).
  - Ensure clicking a non-active co-rendered handle or bone is not blindly blocked by an unrelated `TransformControls` hover state when the pointer is clearly on a distinct pickable target.

#### 3. Viewport Rotation Gizmo for `prop` and `ik` (`W`/`E` Sync)
- Extend the V2 gizmo binding/edit adapter (`gizmo.ts`, `stage.ts`, and a dedicated rotation helper module if needed) with a rotation writeback channel alongside translation:
  - Support `transformMode: "translate" | "rotate"` on `prop` cues (writing `rot: [rx, ry, rz]` in degrees) and `ik` cues (writing `rot: [rx, ry, rz]` in degrees), plus `hips` (already dual-mode) and FK bones (`rotate` only).
  - During rotate drag, derive local Euler XYZ degrees using `inverse(baseRotation) * desiredWorldRotation`, matching `companion-clip-v2/track.ts:82-97,164-183` for `rot_of`, attached prop sockets, and `aim`.
  - If `rot` is absent on a `prop`/`ik` cue and the user rotates it via gizmo, materialize/update literal `rot: [rx, ry, rz]` cleanly inside the cue's options object (preserving `rot_of` and other options).
  - If `rot` or `aim` is a non-literal expression that cannot be safely reduced to static Euler angles, disallow rotation drag with a clear readonly reason in the contextual strip rather than clobbering the expression.
  - Sync `W` (Translate) and `E` (Rotate) hotkeys and toolbar buttons directly with `SelectionController.setTransformMode(...)` so TransformControls switches immediately and button active/disabled states always match reality.

#### 4. `ESC` Priority Chain & Clean Deselect
- Establish a deterministic, non-leaking `Escape` handling order:
  1. Active popover / context chip / modal / markup session -> closes that overlay and stops propagation.
  2. Active inline numeric input in Inspector -> cancels edit, restores prior value, calls `e.stopPropagation()` so it does NOT accidentally close the Inspector drawer (`inspector.ts:236` vs `inspector-panel.ts:21`).
  3. Active Rig Studio viewport selection (`kind !== "none"`) -> clears selection to `{ kind: "none", explicitNone: true }`, detaches `TransformControls`, clears Inspector row highlight, preserves any uncommitted Draft edits, and keeps the Inspector drawer open.
  4. Only when selection is already `none` (and focus is inside the Inspector drawer) may `ESC` close the Inspector drawer.

#### 5. Unified Edit-Away-From-Cue-Time Policy (`(2504)=a`)
- Unify `authoring-controller.ts:561-628` so Inspector numeric edits and 3D viewport gizmo drags follow the exact same timestamp targeting mode:
  - **Default (`edit-source` mode)**: when playhead `t` differs from the selected cue's group timestamp `t0`, both numeric chip edits AND viewport gizmo drags modify the selected cue at `t0` in place (with live pose re-evaluation at the playhead).
  - **Explicit new-key mode (`key-at-playhead`, set only by the sticky `[Key at Playhead]` toggle per Decision (2511))**: both numeric chip edits AND viewport gizmo drags insert/rebind the cue at the current playhead `t`.
  - Surface the active mode clearly via the target-time badge (`Source @ t=0.00s` vs `Key @ t=1.20s`); clicking the badge toggles `[Key at Playhead]`.
  - Commit semantics per Decision (2511): `K` and Auto-Key commit the dirty Draft to whichever target it currently has. `K` with a clean Draft keys only the selected FK bone via `getAuthorBoneEdit()` (no-op when no bone is selected), and never calls `getHumanoidPose()` or writes a full-body `pose`.

#### 6. Wave 1 UX Quick Wins (Inspector Labels, Precision Scrub, Keyboard Hygiene)
- **Semantic numeric chip labels & units** (`numbers.ts`, `inspector.ts` or new helper `cue-field-labels.ts`):
  - Map common Clip V2 numeric paths to concise human labels with units instead of raw AST indices like `[2][1][2]` or `[3].rot[0]`: e.g., `X`/`Y`/`Z` (`m`) for `pos`/`rel`/`offset`/`pole`/`via`, `Rx`/`Ry`/`Rz` (`°`) for `rot`/`bone`/`pose` angles, `Yaw`/`Pitch` (`°`) for `look dir`, `dur` (`s`), `w`, `arc`, `split`. Keep the full AST path in a secondary tooltip for power users/debugging.
- **Modifier scrubbing** (`inspector.ts:207-221`):
  - `Shift` + drag / arrow / stepper = fine precision: a single constant `0.1×` of the chip's baseline `chip.step` (`numbers.ts` unit increments).
  - `Alt` + drag / arrow / stepper = coarse precision: a single constant `10×` of the chip's baseline `chip.step`.
  - Default drag/arrow/stepper keeps the existing baseline `chip.step`. The multipliers are exported constants covered by the new scrub test; per-unit example values follow from the baseline increments and are not separate rules.
- **Keyboard & focus hygiene** (`shortcuts.ts`, `toolbar.ts`, `dashboard-companion-rig-studio.js`):
  - Blur non-text toolbar toggle buttons after pointer activation (or refine `shortcuts.ts` guard) so `W`, `E`, `K`, `C` keep working right after clicking toolbar controls.
  - Add `if (e.repeat) return;` guard on `Space` play/pause (`dashboard-companion-rig-studio.js:915-924`).
  - Add standard Rig Studio shortcuts (guarded against text inputs/modals/IME; key matching and semantics per Decision (2514)):
    - `,` / `.` (step backward/forward 1 frame, e.g. `1/30 s`, or previous/next key with `Shift+,` / `Shift+.`),
    - `F` (focus camera orbit target on the currently selected handle/bone, falling back to full-body framing when `none`),
    - `H` (toggle 3D gizmo/helper visibility cleanly without losing selection).

#### 7. Verification Expectations
- **Unit & frontend tests**:
  - `npm --prefix agents-plugin-tool/frontend run verify` and `npm --prefix agents-plugin-tool/frontend test`:
    - Selection SoT state transitions (cue <-> pole <-> bone <-> `none`, `explicitNone` surviving `pose()`, `selectedSlot` reset on group change).
    - `prop` and `ik` rotation writeback math (`rot_of`, socket orientation, `aim`, readonly expression guard).
    - Unified edit-away-from-cue-time tests proving numeric edit and gizmo drag produce identical timestamp targeting in both `edit-source` and `key-at-playhead` modes; `K` and Auto-Key commit a source-targeted Draft to the source cue and a playhead-targeted Draft to the playhead without changing `editTarget`; `K` with a clean Draft writes only the selected bone's cue (no-op with no bone selected), and no `pose` cue with every humanoid bone appears.
    - Semantic label mapping (`[2][1][2]` -> `X`, `[3].rot[0]` -> `Rx`, etc.), `Shift`/`Alt` scrub step scaling, and `ESC` priority order (numeric input cancel does not close Inspector; viewport `ESC` sets `none` while preserving Draft).
- **Go & i18n gates**:
  - `go test ./internal/wsi18n/...` (all 11 locale tables pass).
  - `GOOS=windows go vet ./...` under `agents-plugin-tool`.
  - Existing Rig Studio Go/browser tests (`go test -v ./internal/wsdashboard -run "TestCompanionRigStudio|TestRigStudio"`), updating any obsolete Eye-mode assertions cleanly while verifying zero regressions.
- **Headless Chromium E2E**:
  - Verify live Rig Studio DOM + WebGL2 behavior: Eye popover has no dead `IK/Pole/Look/Prop` buttons; selecting `ik:hand_l` displays contextual strip + co-rendered pole handle + tether; clicking `[Pole]` or viewport pole handle switches slot cleanly; selecting `prop:phone` and pressing `E` switches TransformControls to `rotate` and mutates `rot`; pressing `ESC` clears selection (`none`) without discarding Draft edits; Inspector chips show semantic `X/Y/Z` & `Rx/Ry/Rz` labels.
- **Byte-limit check**:
  - Verify `wc -c` of every modified/added source and test file is strictly `< 40,960` bytes and LF-only. New tests go into new files per Decision (2513).

### Result (30e327cf5) - 2026-12-06

Branch `impl/develop/whiny-take-roast`, range `7e5693152..30e327cf5`. The Decision (2511) pre-check passed: the P0 FK `+Key` fix 7e5693152 was already on base.

**What landed (by commit)**
- `ed08997fb`, `dab96bc79` — spine:
  - `selection-controller.ts` types.
  - Rotation `GizmoEdit` and `GizmoTransform.orientation` in `gizmo.ts`.
  - In `bridge.ts`: `AuthorGizmoView`, `StageGizmoPick`, `setAuthorGizmo(binding, target, view)`, `setHelpersVisible`/`isHelpersVisible`, `focusSelection`, `StudioWorkspace.gizmoSelect`, `getSelection`.
- `9728463aa` — Selection SoT (`createSelectionController`):
  - Cue/bone/calibration/none states, `explicitNone`, slot reset on identity change.
  - Sticky preferred transform mode clamped by capability; `editTarget` toggle.
  - `rotation-writeback.ts`: `inverse(base) * desired` → literal `rot` Euler XYZ degrees, preserving `rot_of` and other options.
  - `transform-capability.ts`, with `strip.reason.*` i18n keys in all 11 locales.
- `641b1de74` — Eye-mode store and dead `IK/Pole/Look/Prop` buttons retired (Decision 2512 inventory). The forced `{mode:"ik"}` bone-clear side effect was removed. Classic `onGizmoSelect` now calls `S.author.gizmoSelect`.
- `f944e368f` — stage handles:
  - Co-rendered IK target and pole octahedron with a dashed elbow tether.
  - View-driven TransformControls mode/space/editable; oriented basis for rotation edits.
  - `H` hides helpers; `F` focuses the selection.
- `3daa5ef94` — workspace wiring through the new `selection-sync.ts` projection:
  - W/E toolbar driven by the SoT, blurring after pointer activation.
  - Viewport hint derived from the selection.
  - Host-action explicit gizmo filter.
- `e214d8d8b` — edit-target unification (Decision 2504/2511):
  - Numeric edits and gizmo drags share `selected()`/`editTarget()`: source edits in place at t0; playhead inserts at t.
  - Inspector `readInspectorCue` and the `activeCue` cache removed.
  - `K` with a clean Draft keys only the selected FK bone (hips writes rotation + position); no full-body `pose`.
- `4416756f3`:
  - Inspector highlight derived from the SoT; a bone row selects the FK bone.
  - `cue-field-labels.ts`: semantic `X/Y/Z` (m), `Rx/Ry/Rz` (°), `Yaw/Pitch`, `dur`, etc., with the AST path as a tooltip.
  - `Shift` 0.1× / `Alt` 10× scrubbing for drag, arrow and stepper.
- `adc41c573`:
  - `viewport-shortcuts.ts`: `,`/`.` frame seek, `Shift+,`/`Shift+.` previous/next key, `F`, `H`, Escape deselect.
  - Numeric Escape stops propagation; the Inspector panel closes only when selection is `none`.
  - Classic `Space` ignores `e.repeat`.
- `090c2ff83` — `context-strip.ts`: selection identity, `[Target | Pole]` with readonly reason, capability-aware `[Move | Rotate]` with reasons, and a `Source @ t` / `New key @ t` pill that toggles `editTarget`. 12 `strip.*` keys added to all 11 locales.
- `39a42a057` — Chromium E2E (`companion_rig_studio_selection_browser_test.go` + `testdata/companion-rig-studio-selection.browser.cjs`). It covers:
  - No dead Eye buttons.
  - `ik:hand_l` strip, pole handle and tether.
  - `[Pole]` and viewport pole pick switch the slot.
  - `prop:phone` + `E` → rotate ring pointer drag mutates `rot`.
  - Escape → `none` with the Draft preserved.
  - Semantic labels with units.

  Adds read-only `targetScreen`/`tetherVisible` stage diagnostics. Three classic Node `Vector3` stubs gained `clone`.
- `30e327cf5` — lite-review fixes:
  - Escape has its own guard, so it deselects when focus is on an Inspector button; text inputs and modals keep ownership.
  - The strip refreshes on every `rebindPlayhead`, so the `New key @ t` pill tracks in-group seeks.
  - The context chip's Escape runs in the capture phase with `preventDefault` + `stopPropagation`, so the overlay closes before selection clears.
  - Real-browser regressions added for all three.

**Verification** (at `30e327cf5`, full output read)
- `npm run verify`: 1393 pass, 0 fail, 2 skipped (1395 tests); `node build.mjs`: 32 bundles.
- `go test ./internal/wsi18n/...`: ok.
- `GOOS=windows go vet ./...`: clean.
- `WS_PLAYWRIGHT_MODULE=… go test -v ./internal/wsdashboard -run 'TestCompanionRigStudio|TestRigStudio'`: every browser and Node suite passes, including 4Pane, Selection and Coauthor. The one exception is the pre-existing `frontend-companion-phone-grip.test.js` `leftUpperArm` assertion, which already fails at base (b67d50dd3 replaced its FK cues with IK); left untouched.
- Byte/LF audit over `7e5693152..HEAD`:
  - Every non-locale file is < 40,960 B with no CR; `git diff --check` is clean.
  - Locale tables are LF-only and valid JSON.
  - Largest files: `authoring-controller.test.ts` 40,630, `stage.js` 40,306, `workspace.test.ts` 40,052, `workspace.ts` 38,538, `dashboard-companion-rig-studio.js` 37,210.
- Lite review (`code-review-lite`): 0 Critical, 2 Important. Both are fixed in `30e327cf5`, as is the extra context-chip Escape leak found during the fix audit.

**Decisions**
- Selection rules:
  - `aim` present ⇒ rotation read-only (a valid `aim` is a Point).
  - The transform-mode preference is sticky across selections, starts at translate, and is clamped by capability.
  - `editTarget` changes only via the toggle or pill; clip-switch `reset()` keeps it.
- Scope extensions:
  - Eye retirement also touched `calibration-strip`, `host-actions`, `bone-gizmo.test` and `keys_test.go`; the hint key scanner now covers the hint family.
  - The `host-actions` explicit gizmo request filters by opcode first (pole ⇒ `ik` + `pole` option).
- Test changes:
  - The 4Pane fixture seeds a real look cue. `legacy_wave` has none, and the old pass relied on the retired Eye store.
  - Pre-(2504) always-insert-at-playhead assertions migrated to source-in-place; playhead-intent tests opt into `editTarget: "playhead"`.
  - The Coauthor `data-selected` assertion moved to the `rsa-cue-active` class.
- Implementation choices:
  - The Inspector WeakMap is kept only for accordion UI state.
  - The frame-seek clamp uses `asset.duration` (`v2Total` is elapsed time).
  - The strip pole reason comes from `cueTransformCapability(doc, step, "pole")`.
  - When `Shift` and `Alt` are both held, `Shift` (fine) wins.
- Locale tables are exempt from the 40,960 B cap (LF-only and valid JSON still enforced).

**Known / follow-up**
- The 4Pane 150 ms ACK latency check failed once under daemon-swap load (284.8 ms) and passed on every rerun; it is load-sensitive.
- Minor: the toolbar orders `Rotate | Move` while the strip orders `Move | Rotate`.
- Only a dark-theme screenshot of the strip was reviewed; no light-theme capture was taken.
