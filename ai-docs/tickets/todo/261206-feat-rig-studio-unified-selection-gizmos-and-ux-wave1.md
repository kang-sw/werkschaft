---
title: "Rig Studio 조작 체계 통합 · 소품/IK 회전 · 폴 뷰포트 조작 · ESC 해제 및 UX Quick Wins (Wave 1)"
related:
  261206-feat-rig-studio-active-channels-and-semantic-cue-editor-wave2: follow-up Wave 2 (active-channel inspector, semantic cue editor, timeline lanes, live onion-skin)
---

# Rig Studio Unified Selection, Viewport Gizmos, Rotation, Pole Manipulation, ESC Deselect, and UX Quick Wins (Wave 1)

## Background

Live user dogfooding on `avatarsample_m2` (post-`ca8e911c8`) revealed that Rig Studio's UI indicators, Eye-menu modes, `W`/`E` toolbar, Inspector cue rows, and 3D viewport gizmos felt completely disconnected. Two parallel read-only source audits at `develop @ 004448487` traced every symptom to six concrete architectural faults:

1. **Eight disconnected selection/mode state stores with no single source of truth (SoT)**:
   - Classic page `state.mode` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js:105-113`),
   - Stage `activeMode` (`dashboard-companion-rig-studio-stage.js:60,124-126`),
   - Workspace `selectedStep`/`selectedSlot` (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts:78-79`),
   - Inspector private WeakMap `selected={cueKey,slot}` (`inspector.ts:22-29`),
   - Authoring controller `activeCue` (`authoring-controller.ts:100-105`),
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
   - Inspector chips display raw relative AST paths (`[2][1][2]`, `[3].rot[0]` via `numbers.ts:23-42`) without semantic labels/units or `Shift`/`Alt` scrub modifiers, and toolbar button focus suppresses `W`/`E`/`K`/`C` shortcuts (`shortcuts.ts:5`) while `Space` lacks an `e.repeat` guard and numeric-input `ESC` can bubble into Inspector close (`inspector.ts:235` -> `inspector-panel.ts:21`).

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
  - Both Inspector numeric chip edits and 3D viewport gizmo drags MUST obey the same rule when playhead time != selected cue timestamp: by default, both edit the selected source cue in place (preventing accidental duplicate keyframe proliferation), and when the user explicitly toggles `[Key at Playhead]` (or presses `K` / activates Auto-Key), both insert/rebind a cue at the current playhead timestamp.
  - Display a clear target-time badge in the contextual bar / Inspector header showing whether edits target `Source @ t=0.00s` or `New key @ t=1.20s`.
  - *Rejected*: (b) Always auto-inserting a new cue at playhead on any edit; (c) Keeping the current numeric-vs-gizmo asymmetry with a warning badge only.
- **Compatibility tier (T0 frontend-only)**:
  - Zero Clip V2 schema, MCP tool, Go API, or persisted store format changes. Existing Clip V2 JSON documents (`rot`, `rot_of`, `aim`, `pole`, `prop`, `ik`, etc.) remain 100% unchanged and backward-compatible.

## Constraints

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
- **Expression-valued `rot` / `aim` safety**:
  - For `prop` and `ik` rotation writeback, compute local Euler XYZ `rot` from `inverse(baseRotation) * desiredWorldRotation` where `baseRotation` matches Clip V2 playback (`companion-clip-v2/track.ts:82-97,164-183`: socket orientation for attached props, `rot_of` orientation when present, `aim` basis when present, else identity).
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
- Existing Escape handling hierarchy: `popover.ts:52-57`, `inspector-panel.ts:20-27`, `inspector.ts:234-235`, `pack-modals.ts:320-325`, `studio-context-chip.ts:85`, `markup-controller.ts:239-249`.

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
- Retire the dead `IK / Pole / Look / Prop` (`segModes`) buttons from the Eye popover (`agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl:283-307` and its classic JS wiring in `dashboard-companion-rig-studio.js`). Keep grid, joint dots, prop preview, slot framing, and PiP intact.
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
  2. Active inline numeric input in Inspector -> cancels edit, restores prior value, calls `e.stopPropagation()` so it does NOT accidentally close the Inspector drawer (`inspector.ts:235` vs `inspector-panel.ts:21`).
  3. Active Rig Studio viewport selection (`kind !== "none"`) -> clears selection to `{ kind: "none", explicitNone: true }`, detaches `TransformControls`, clears Inspector row highlight, preserves any uncommitted Draft edits, and keeps the Inspector drawer open.
  4. Only when selection is already `none` (and focus is inside the Inspector drawer) may `ESC` close the Inspector drawer.

#### 5. Unified Edit-Away-From-Cue-Time Policy (`(2504)=a`)
- Unify `authoring-controller.ts:561-628` so Inspector numeric edits and 3D viewport gizmo drags follow the exact same timestamp targeting mode:
  - **Default (`edit-source` mode)**: when playhead `t` differs from the selected cue's group timestamp `t0`, both numeric chip edits AND viewport gizmo drags modify the selected cue at `t0` in place (with live pose re-evaluation at the playhead).
  - **Explicit new-key mode (`key-at-playhead` / `K` / Auto-Key toggle)**: both numeric chip edits AND viewport gizmo drags insert/rebind the cue at the current playhead `t`.
  - Surface the active mode clearly via the target-time badge (`Source @ t=0.00s` vs `Key @ t=1.20s`) with a one-click toggle and `K` shortcut support.

#### 6. Wave 1 UX Quick Wins (Inspector Labels, Precision Scrub, Keyboard Hygiene)
- **Semantic numeric chip labels & units** (`numbers.ts`, `inspector.ts` or new helper `cue-field-labels.ts`):
  - Map common Clip V2 numeric paths to concise human labels with units instead of raw AST indices like `[2][1][2]` or `[3].rot[0]`: e.g., `X`/`Y`/`Z` (`m`) for `pos`/`rel`/`offset`/`pole`/`via`, `Rx`/`Ry`/`Rz` (`°`) for `rot`/`bone`/`pose` angles, `Yaw`/`Pitch` (`°`) for `look dir`, `dur` (`s`), `w`, `arc`, `split`. Keep the full AST path in a secondary tooltip for power users/debugging.
- **Modifier scrubbing** (`inspector.ts:207-221`):
  - `Shift` + drag / arrow / stepper = fine precision (`0.1×` step, e.g., `0.1°`, `0.001 m`, `0.005 s`).
  - `Alt` + drag / arrow / stepper = coarse precision (`5×` or `10×` step, e.g., `10°`, `0.05 m`, `0.25 s`).
  - Default drag/arrow/stepper keeps existing baseline step.
- **Keyboard & focus hygiene** (`shortcuts.ts`, `toolbar.ts`, `dashboard-companion-rig-studio.js`):
  - Blur non-text toolbar toggle buttons after pointer activation (or refine `shortcuts.ts` guard) so `W`, `E`, `K`, `C` keep working right after clicking toolbar controls.
  - Add `if (e.repeat) return;` guard on `Space` play/pause (`dashboard-companion-rig-studio.js:915-924`).
  - Add standard Rig Studio shortcuts (guarded against text inputs/modals/IME):
    - `,` / `.` (step backward/forward 1 frame, e.g. `1/30 s`, or previous/next key with `Shift+,` / `Shift+.`),
    - `F` (focus camera orbit target on the currently selected handle/bone, falling back to full-body framing when `none`),
    - `H` (toggle 3D gizmo/helper visibility cleanly without losing selection).

#### 7. Verification Expectations
- **Unit & frontend tests**:
  - `npm --prefix agents-plugin-tool/frontend run verify` and `npm --prefix agents-plugin-tool/frontend test`:
    - Selection SoT state transitions (cue <-> pole <-> bone <-> `none`, `explicitNone` surviving `pose()`, `selectedSlot` reset on group change).
    - `prop` and `ik` rotation writeback math (`rot_of`, socket orientation, `aim`, readonly expression guard).
    - Unified edit-away-from-cue-time tests proving numeric edit and gizmo drag produce identical timestamp targeting in both `edit-source` and `key-at-playhead` modes.
    - Semantic label mapping (`[2][1][2]` -> `X`, `[3].rot[0]` -> `Rx`, etc.), `Shift`/`Alt` scrub step scaling, and `ESC` priority order (numeric input cancel does not close Inspector; viewport `ESC` sets `none` while preserving Draft).
- **Go & i18n gates**:
  - `go test ./internal/wsi18n/...` (all 11 locale tables pass).
  - `GOOS=windows go vet ./...` under `agents-plugin-tool`.
  - Existing Rig Studio Go/browser tests (`go test -v ./internal/wsdashboard -run "TestCompanionRigStudio|TestRigStudio"`), updating any obsolete Eye-mode assertions cleanly while verifying zero regressions.
- **Headless Chromium E2E**:
  - Verify live Rig Studio DOM + WebGL2 behavior: Eye popover has no dead `IK/Pole/Look/Prop` buttons; selecting `ik:hand_l` displays contextual strip + co-rendered pole handle + tether; clicking `[Pole]` or viewport pole handle switches slot cleanly; selecting `prop:phone` and pressing `E` switches TransformControls to `rotate` and mutates `rot`; pressing `ESC` clears selection (`none`) without discarding Draft edits; Inspector chips show semantic `X/Y/Z` & `Rx/Ry/Rz` labels.
- **Byte-limit check**:
  - Verify `wc -c` of every modified/added source file is strictly `< 40,960` bytes and LF-only.
