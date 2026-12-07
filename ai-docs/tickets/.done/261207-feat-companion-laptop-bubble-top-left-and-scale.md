---
title: "컴패니언 노트북 말풍선(스폰 스티커) 좌상단 앵커 이동 및 75% 스케일 조정"
completed: 2026-12-07
---

# Companion Laptop Comic-Bubble Top-Left Anchor and 75% Default Cue Scale

## Background

The 4 built-in notification comic-bubble cues (`agent_spawn` / `agent_done` / `mail_sent` / `mail_new`, triggered by `subagent_dispatch` / `subagent_return` / `mail_send` / `mailbox_bonk` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-builtins.js:74-107`) resolve `at: "laptop"` -> `"laptop#top"` on the 3D `ws-colead-laptop` group.

Currently, `getPropAnchorWorld("laptop", "top", out)` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-props-math.js:293` places `"laptop#top"` at lid local `(0, 0.346, 0.013)` — the top-center of the rounded-rect lid whose local bounds are `x in [-0.506, +0.506]` (`-X` = screen-left), `y in [-0.316, +0.316]`, `z = 0.013` per `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-props-models.js:159-186,244`. Combined with the down-right tail pivot (`PIVOTS.right ~= [0.77, 0.25]`) and full `PRESET_SIZE_M = 0.16` (`scale = 1`), notification bubbles rise directly in front of the character's chin/collar at a large size.

## Decisions

- **Compatibility Tier:** T0 (purely visual/cosmetic client-side anchor coordinate and default preset scale; no protocol, manifest, or stored data schema changes).
- **Keep `"laptop#top"` anchor name:** Keep the anchor identifier unchanged rather than introducing a new anchor name so existing `ALIASES`, `tailFor`, `SPAWN_DEFAULT_ANCHORS`, and contracts remain intact.
- **Default `0.75` scale scoped to Group 1 cues:** Apply `CUE_SCALE = 0.75` only when `isCue(id)` is true and `spec.scale` is not explicitly provided (`spec.scale ?? (isCue(id) ? CUE_SCALE : 1)`), leaving Group 2 emotion bubbles (`head#side`), pack stickers, 2D DOM `fx`, and glass-knock words at 100%.

## Constraints

- Do NOT edit `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-builtins.js` or `reference.js` (preserving `WsCompanionBuiltins.scenarios` parity).
- Preserve explicit `spec.scale` overrides.
- Follow `ai-docs/manuals/dashboard-style.md` (Implementation Conventions for `agents-plugin-tool/internal/wsdashboard/assets/`).

## Phases

### Phase 1: Move `laptop#top` anchor to lid top-left and default Group 1 cue scale to 0.75

1. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-props-math.js:293`:**
   - Move the `laptop` `"top"` local anchor point from `(0, 0.346, 0.013)` to the top-left corner of the lid `(-0.48, 0.346, 0.013)` using `laptopGroup.localToWorld(v)`, so laptop scale calibration, `LID_TILT_RAD`, swap tilt, and Rig Studio previews follow automatically.
   - With `"right"` tail pointing down-right at the top-left corner, the bubble rises up-left clear of the character's face/torso. Keep anchor name `"laptop#top"` unchanged.

2. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-spawn.js:29,314`:**
   - Add `const CUE_SCALE = 0.75;` and default `scale` for Group 1 notification cues (`isCue(id)`) to `CUE_SCALE` when `spec.scale` is not explicitly provided (`spec.scale ?? (isCue(id) ? CUE_SCALE : 1)`).
   - Scale both rendered height `h` and vertical `lift` proportionally to 75% while preserving explicit `spec.scale` overrides and leaving Group 2 emotion bubbles (`head#side`), pack stickers, 2D DOM `fx`, and glass-knock words at 100%.

3. **Tests:**
   - Update/add focused assertions in `agents-plugin-tool/internal/wsdashboard/frontend-companion-props-models.test.js` (assert `laptop#top` lies at the negative-X left edge above the lid top).
   - Update/add focused assertions in `agents-plugin-tool/internal/wsdashboard/frontend-companion-vrm-spawn.test.js` (assert Group 1 cues default to `0.75` scale while Group 2 presets default to `1` and explicit `scale` overrides still win).
   - Re-run `frontend-companion-vrm-clip-anchors.test.js`, `frontend-companion-vrm-matrix.test.js`, and `frontend-companion-input-wiring.test.js`.


## Resolution (2026-12-07)

Merged commit 3976657bd via 4e91a79b90cd199b317762c257988315cc2e18a0 into develop: shifted laptop#top anchor to (-0.48, 0.346, 0.013), set Group 1 cue CUE_SCALE to 0.75, updated tests (Node 53/53, w5090 TestCompanionRigStudioSpawnBrowser PASS, Windows vet exit 0) and companion-spawn-stickers manual; code-review-lite CLEAN (b054ba8c-01-findings.md).
