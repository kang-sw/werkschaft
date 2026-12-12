---
title: "컴패니언 노크 방향 시선(Single Authority) · 라이브 gaze 패리티"
related:
  261201-epic-ws-companion-clip-v2-animation-system: host companion gaze and clip v2 mixing contract
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b03dc94f6b5c0b00
sage-review-completeness-reviewed: b03dc94f6b5c0b00
completed: 2026-12-13
---

# Companion Directional Knock Gaze (Single Authority) and Live Gaze Parity

## Background

When a user knocks (clicks/taps) on the VRM companion body, the legacy `knockBody` path previously passed normalized hit-box coordinates (`dirX`, `dirY`) so the character turned both head and eyes toward the knock location. Since the state-machine migration (`e5a98386c4`), `knockBody` still reads `S.hit.getBoundingClientRect()` but forwards only `{ kind, count }`, and `default-pack/state-machine.js` falls back to static `"camera"` gaze.

In addition, two host-side gaps block packs (including external packs such as `avatarsample_m2`) from authoring reliable gaze reactions across working clips and live runtime:

1. **Working-clip look & phone-convergence dominance:** `laptop_work.clip2.json` uses look weight `0.45` and `phone_browse.clip2.json` uses look weight `0.85` (leaving only 15% host eye blend in `vrm-clip-rig.js`, followed by phone-screen eye convergence in `vrm.js`), while Clip V2 pose tracks own head/neck separately from eye look. Simply updating passive `S.gaze` or suppressing clip look weight does not turn both head and eyes reliably during `phone_browse` / `laptop_work`.
2. **Live runtime `"camera"` / `"prop:<id>"` parity gap:** Rig Studio preview (`dashboard-companion-rig-studio-preview.js`) resolves `"camera"` to the real 3D camera world position and `"prop:<id>"` via `screen -> grip -> rest` anchors, whereas the live runtime (`dashboard-companion-stage-signals.js` `look()` and `dashboard-companion-vrm.js` base eye target) lacks `"camera"` and `"prop:<id>"` 3D resolution and falls back to cursor coordinates.

This ticket extends the host companion state-machine contract so packs remain the single authority choosing reactions while the host supplies normalized knock coordinates, directional post-clip gaze blending, and 3D `"camera"` / `"prop:<id>"` live parity.

## Decisions

1. **Restore normalized hit-box knock coordinates on `ui:pointer` `payload.knock` (T0 additive):**
   ```ts
   // Extend the existing `Knock` type alias (`frontend/src/lib/companion-state-machine/types.ts#L56`, used at `types.ts#L227`);
   // keep the literal `kind` union unchanged; no new `KnockPayload` symbol.
   export type Knock = {
     kind: "knock_startle" | "wakeup_jolt" | "annoyed_tap";
     count: number;
     dirX?: number; // finite, clamped to [-1, 1], relative to S.hit.getBoundingClientRect()
     dirY?: number; // finite, clamped to [-1, 1], relative to S.hit.getBoundingClientRect()
   };
   ```
   Compute coordinates from pointer client coordinates `(fxX, fxY)` against `rect = S.hit.getBoundingClientRect()`:
   ```js
   dirX = clamp(2 * (fxX - rect.left) / rect.width - 1, -1, 1)
   dirY = clamp(2 * (fxY - rect.top) / rect.height - 1, -1, 1)
   ```
   - Axes: left/top = `-1`, center = `0`, right/bottom = `+1`.
   - Omit `dirX`/`dirY` (`undefined`) on keyboard activation, missing pointer coordinates, or nonpositive `rect.width` / `rect.height`.
   - DTO sanitation (`frontend/src/lib/companion-state-machine/dto.ts`): preserve legacy `{ kind, count }`; clamp finite `dirX`/`dirY` to `[-1, 1]`; drop only malformed optional coordinates without rejecting or dropping the `knock` classification, count, or pointer event.
   - **Rejected:** Silhouette-relative or projected-head-relative knock normalization (`S.bodyBox`) — restores the historical `knockBody` hit-rect contract directly; silhouette-relative normalization is a separate future choice.

2. **Extend `MixerState.gaze` with a normalized-screen directional target union (T1 cosmetic):**
   ```ts
   export type DirectionalGazeTarget = {
     target: "dir";
     x: number;       // finite normalized screen direction [-1, 1], +x right
     y: number;       // finite normalized screen direction [-1, 1], +y down
     weight?: number; // finite [0, 1], default 1.0
   };

   export type GazeTarget = string | DirectionalGazeTarget;
   // MixerState.gaze?: GazeTarget
   ```
   - Preserve 100% backward compatibility for all existing string values (`"cursor"`, `"camera"`, `"prop:<id>"`, landmark IDs, `"scan"`, `"up"`, `"down"`, etc.).
   - Validate directional objects strictly in `mixer-state.ts`: require `target === "dir"` and finite `x` / `y`, each clamped to `[-1, 1]`; optional `weight` must be finite and is clamped to `[0, 1]`, defaulting to `1.0` when absent.
   - Forward-tolerant gaze parsing: a malformed or unknown gaze object (wrong `target`, non-finite or missing `x` / `y`, non-finite `weight`, or any non-string, non-object value) drops only the `gaze` field with a `warn(...)`; it never throws `Violation`. This intentionally departs from the `mixer-state.ts` header rule ("wrong types, non-finite numbers ... fail validation as a Violation") for the `gaze` field only, so a future gaze shape never strikes a pack. Per `policy.cosmetic-avatar-max-t1` ("prefer forward-tolerant parsing in 0.55.2+").
   - Rig Studio preview is untouched: it reads the Clip V2 layered-mixer gaze (`loaded.gaze()` at `dashboard-companion-rig-studio-preview.js#L142`), not `MixerState.gaze`.
   - **Rejected:** Reusing Clip V2's angular `["dir", yaw, pitch]` degree syntax directly in `MixerState.gaze` — Clip V2 look is degree-based and eye-only, whereas host knock reactions use normalized screen directions `[-1, 1]` and require coordinated head/neck + eye + phone-convergence blending.

3. **Post-clip head/neck + eye composition and phone-convergence attenuation:**
   - Ordinary string `gaze` retains existing passive behavior.
   - Explicit `DirectionalGazeTarget` applies strength `g = clamp(weight ?? 1.0, 0, 1)` **after** clip evaluation:
     - Compose the completed clip head/neck pose toward the directional head target (historical knock proportions: head yaw `13 * x` deg, head pitch `5 * y` deg, roll `-2 * x` deg) by `g`.
     - Compose the final eye look target toward the directional eye target (historical knock eye proportions: eye yaw `7 * x` deg, eye pitch `-4 * y` deg, or the equivalent 3D world-space directional eye target) by `g`.
     - Attenuate phone-screen eye convergence by `(1 - g)` so `phone_browse` (`look` weight `0.85` plus convergence) and `laptop_work` (`0.45`) visibly turn both head and eyes toward the knock direction.
     - Ease the effective strength over time instead of stepping it: the post-clip composition bypasses the existing smoothing (`smoothedHead` in `dashboard-companion-vrm-avatar.js`, `eyeActuator.follow`). Ramp an internal `gEff` toward the target `g` (`0` when no directional gaze is active) with a cubic-eased attack of about 0.15 s and release of about 0.25 s. This mirrors the historical knock envelope `easeOutCubic(t / 0.28) * easeInOutCubic((1.75 - t) / 0.35)` (`e5a98386c4^:dashboard-companion-vrm-pose-beats.js`). Keep scalar state only, with no per-frame allocation. The exact times are tunable at implementation; the requirement is no single-frame step of up to 13 deg yaw.
   - **Rejected:** Only updating passive `S.gaze` or zeroing Clip V2 look weight — Clip V2 pose tracks own head/neck independently of eye look and phone convergence runs post-mix, so `phone_browse` would still suppress the reaction.

4. **Live runtime 3D parity for `"camera"` and `"prop:<id>"`:**
   Resolve `"camera"` and `"prop:<id>"` directly inside the live 3D host using the same world-space sequence as Rig Studio preview (`dashboard-companion-rig-studio-preview.js`):
   1. `"camera"` -> actual 3D camera world position (preserving framing offsets).
   2. `"prop:<id>"` -> `screen` anchor -> `grip` anchor -> `rest` position (refreshing ancestor transforms via existing prop anchor lookup).
   3. Hidden or missing prop -> safely fall back to passive/cursor gaze without throwing or staring at a hidden prop anchor.
   4. Head follows the same resolved point, by angle rather than by screen projection: compute yaw/pitch from the head bone's world position (`getNormalizedBoneNode("head")`, as in `applyEyeTarget` in `dashboard-companion-vrm-avatar.js`) to the resolved world point. Convert to the passive head target's units using the existing passive head gains (`gx = yaw_right / 12 deg`, where `yaw_right = atan2(dx, dz)` in world space, positive toward world +X (screen/viewer right, the character's left), matching `applyEyeTarget`'s `headPos.x + sin(yaw)`; `gy = -pitch_up / 8 deg`; positive `gy` means look down, matching `wantHeadPitch = gy * 8 deg` in the `smoothedHead` mapping in `dashboard-companion-vrm-avatar.js`, while a world-space (Y-up) pitch is positive for targets above the head), clamped to `[-1, 1]` (or drive the head target in angle space directly). One rule serves both camera and props, so the head does not keep tracking the cursor while the eyes fix on the camera/prop. The fallback cases in (3) use the passive/cursor target for both head and eyes.
   - **Rejected:** Projecting the resolved world point through the camera to 2D screen space — for `"camera"` the point is the camera's own position, which projects to `w = 0` (NaN/Inf). `look()`'s clamp does not remove NaN, so it would reach `S.gaze` and the head pose.
   - **Rejected:** Eyes-only parity (Studio's `baseEyes` scope) — every existing default-pack `"camera"` step, including the knock fallback, would show a cursor-tracking head with camera-fixed eyes.
   - **Rejected:** Approximating `"camera"` as neutral `(0, 0)` screen coordinates — camera framing offsets diverge from true camera world position, and live `dashboard-companion-vrm.js` already exposes camera and prop anchors.

5. **Update built-in `default-pack` knock reaction:**
   - In `agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/state-machine.js`, emit `{ target: "dir", x: knock.dirX, y: knock.dirY }` on classified knock when both `dirX` and `dirY` are finite numbers, falling back to `"camera"` when coordinates are absent (such as keyboard activation) and restoring normal base gaze afterward.
   - Gating on finite `knock.dirX` / `knock.dirY` is also the feature probe for older hosts: those hosts never deliver the fields, so a pack following this pattern never emits an object `gaze` there. The manuals recommend the same gate to external pack authors.
   - Serialize a directional gaze into the default-pack emit dedupe keys (`${cur.gaze ?? ""}` in the additive and steady key builders) as `dir:<x>,<y>[,<weight>]` instead of the implicit `[object Object]`.

6. **Compatibility tier: T1 (display-degraded, patch-allowed under `policy.cosmetic-avatar-max-t1`):**
   - `payload.knock` additive `dirX`/`dirY` is **T0**: older DTO sanitation (`frontend/src/lib/companion-state-machine/dto.ts:316-320`) reconstructs `{ kind, count }` and silently drops unknown fields.
   - `MixerState.gaze` directional object is **T1**: older validators (`frontend/src/lib/companion-state-machine/mixer-state.ts:267-271`) throw `Violation` on non-string `gaze`. `update-host.ts` then rejects that update's whole MixerState and calls `strike`; after `STRIKE_LIMIT` (3) consecutive strikes, `host.ts` replaces the pack with the fallback. A pack that keeps re-emitting an object gaze on an older host therefore loses its state machine to the fallback pack. That outcome is still cosmetic: it does not crash the daemon or corrupt core MCP/session/worktree/whiteboard stores, so it stays within the T1 cap (`ai-docs/manuals/release-compatibility.md#L237-L246`, `policy.cosmetic-avatar-max-t1`). Mitigation: the bundled default-pack ships with its host, and Decision 5's `dirX`/`dirY` gate keeps conforming external packs off the object form on older hosts. The new validator's forward-tolerant drop (Decision 2) prevents a repeat for future gaze shapes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Required Implementation Convention manuals:** Follow `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/companion-pet-rigging.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- **Generated TypeScript bundles:** Rebuild generated frontend bundles via the `agents-plugin-tool/frontend/` build pipeline (`node build.mjs` / npm scripts); never hand-edit generated files under `agents-plugin-tool/internal/wsdashboard/assets/generated/`.
- **Single authority & non-scope:** Keep reaction selection inside pack state machines (no host-hardcoded knock beat scheduler); do not alter Clip V2 file format or `companion-spawn-stickers.md` spawn semantics.
- **No per-frame allocations / I/O regressions:** Keep live 3D gaze/anchor resolution allocation-light on the animation frame hot path and free of disk I/O.

## Prior Decisions

- 65a36edcd4 (2026-11-29, commit): "Replace startling knock reaction when awake with a gentle head turn and 0.7s-delayed 0.7s eye-smile while keeping startled bounce exclusively for dozing state." — bearing: supports
- 5608b139118 (2026-11-29, commit): "Use the screen mesh transform and existing hold weight so gaze follows the current grip with zero extra per-frame allocations and preserves other beats." — bearing: constrains
- 3fdb89471d (2026-11-29, commit): "The synthetic gaze test covers the authored range and the 12-degree ceiling on both VRM versions." — bearing: constrains
- 8c1ac5433f (2026-12-01, commit): "Separate base eye angles from Co-Lead saccade offsets so the mixer can suppress visible saccades without suppressing ordinary gaze. Studio uses a fresh neutral gaze each sample." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend companion-state-machine TS, dashboard-companion-stage-signals.js, dashboard-companion-vrm*.js, default-pack/state-machine.js, two manuals |
| scope.surface | cross-module | payload.knock DTO and MixerState.gaze cross the TS state machine, pack scripts and host VRM |
| scope.new_public_symbol | yes | DirectionalGazeTarget, GazeTarget (existing Knock at types.ts#L56 gains optional dirX/dirY) |
| scope.new_type_contract | yes | MixerState.gaze union and knock dirX/dirY |
| scope.test_surface | existing | dto-update, contract-surface, live-classic-producers, mixer-state, stage-update-integration tests exist; host VRM tests may add files |
| complexity.reuse_points | confirmed | rig-studio-preview.js#L144-L149 camera/prop resolution; vrm.js#L367-L369 getPropRestWorld/propPoint |
| complexity.side_effect_risk | moderate | post-clip head/eye and phone convergence blend touch the per-frame hot path |
| risk.correctness | moderate | phone_browse look w 0.85 plus convergence must be attenuated by 1-g |
| risk.fit | moderate | must stay a pack-authority contract; no host beat scheduler |
| risk.test | moderate | host 3D blending needs new VRM tests; existing JS harness coverage is unconfirmed |
| risk.security_or_contract | moderate | cross-version MixerState.gaze shape, T1 per policy.cosmetic-avatar-max-t1 |

## Phases

### Phase 1: Host Knock Coordinates, Directional Gaze Blending, Live 3D Parity, and Default-Pack Wiring

Implement the full T1 host contract, built-in `default-pack` adoption, generated bundle rebuild, documentation updates, and verification tests:

1. **Signal & state-machine contracts (`frontend/src/lib/companion-state-machine/` + `dashboard-companion-stage-signals.js`):**
   - Restore hit-box `dirX`/`dirY` normalization in `knockBody` (omitting on keyboard/missing coords/nonpositive rect) and forward through live signals (`live-signals.ts`).
   - Extend the existing `Knock` type alias in `types.ts` (keeping its literal `kind` union) and sanitize/clamp optional `dirX`/`dirY` in `dto.ts` while preserving legacy `{ kind, count }` and dropping malformed optional coordinates independently of knock classification.
   - Extend `MixerState.gaze` in `types.ts` and `mixer-state.ts` to accept `string | { target: "dir"; x: number; y: number; weight?: number }`. Clamp finite `x` / `y` / `weight`, default `weight = 1.0`, and drop malformed or unknown gaze values with a warning instead of a `Violation`.
   - Update the `mixer-state.ts` header comment to name the `gaze` exception (malformed or unknown gaze drops with a warning, never a `Violation`).
   - Make `S.mixerBeat.gaze` consumers (`composeBeat` in `dashboard-companion-state-machine.js`, `look()` / `gazeMark` in `dashboard-companion-stage-signals.js`) branch explicitly on the directional object.
   - Checkpoint: step 1 is independently verifiable through the Vitest files below before step 2 starts.
2. **Host 3D blending & live parity (`dashboard-companion-vrm-avatar.js`, `dashboard-companion-vrm.js`, `dashboard-companion-vrm-clip-rig.js`, `dashboard-companion-stage-signals.js`):**
   - Implement post-clip directional head/neck (`13x°` yaw, `5y°` pitch, `-2x°` roll) and eye (`7x°` yaw, `-4y°` pitch / equivalent 3D target) blending by strength `g`, plus `(1 - g)` attenuation of phone-screen convergence so directional gaze visibly overrides both `laptop_work` (`0.45`) and `phone_browse` (`0.85`).
   - Ease the effective directional strength with scalar attack/release state (Decision 3).
   - Implement live 3D resolution for `"camera"` (real camera world position) and `"prop:<id>"` (`screen -> grip -> rest` anchors) with explicit hidden/missing prop visibility checks falling back safely to passive/cursor gaze. Drive the head toward the resolved point through head-to-target yaw/pitch mapped by the passive head gains (Decision 4 item 4), never through screen projection.
3. **Default pack, bundles, and docs:**
   - Wire `default-pack/state-machine.js` classified knock gaze to `{ target: "dir", x: knock.dirX, y: knock.dirY }` with `"camera"` fallback, and serialize directional gaze in its dedupe keys (Decision 5).
   - Rebuild generated TS bundles under `agents-plugin-tool/frontend/`.
   - Update `ai-docs/manuals/companion-pet-rigging.md` (updated `payload.knock` and `MixerState.gaze` contract) and `ai-docs/manuals/release-compatibility.md` (T1 scenario entry under cosmetic companion surface). The scenario entry states the real older-host behavior from Decision 6 (whole MixerState rejected, strike, fallback pack after 3) and the `dirX`/`dirY` feature-gate guidance for pack authors.
4. **Verification:**
   - Extend frontend Vitest/unit tests (`dto-update.test.ts`, `contract-surface.test.ts`, `live-classic-producers.test.ts`, `mixer-state.test.ts`, `stage-update-integration.test.ts`) covering `dirX`/`dirY` clamping & malformed-coord drop, and directional `MixerState.gaze` validation & defaults. That includes a malformed or unknown gaze object being dropped with a warning and no `Violation`, and the rest of the state surviving. Also cover `default-pack` knock directional gaze + `"camera"` fallback and the dedupe key distinguishing successive directional targets.
   - Add host VRM unit/integration tests (extend the existing Node fake-DOM harnesses such as `wsdashboard/testdata/companion-head-anchor.test.cjs` / `companion-phone-typing-ik.test.cjs` driven from their `companion_*_test.go` wrappers, or add a sibling `.test.cjs` in the same pattern; `companion-body-click.browser.cjs` covers knock click flow) proving: (a) both head/neck AND eyes rotate toward directional gaze during `laptop_work` and `phone_browse` (including phone convergence attenuation), (b) `"camera"` tracks actual offset camera world position in live runtime, (c) `"prop:<id>"` resolves `screen -> grip -> rest`, and (d) hidden/missing props fall back safely to passive/cursor gaze. Use observable assertions:
     - At steady state with `g = 1`, the composed head yaw is within a small tolerance of `13 * x` deg relative to the clip pose, and the eye yaw within tolerance of `7 * x` deg.
     - Phone convergence weight equals the clip's convergence weight times `(1 - g)`.
     - During the attack and release, no single 1/60 s step changes the head yaw by more than 50% of the full directional delta (`13 * x * g` deg).
     - For `"camera"` / `"prop:<id>"`, the eye world target equals the resolved point. The head yaw/pitch target is within tolerance of the head-to-target angles mapped through the passive gains, and finite (no NaN) for `"camera"`. Place targets above and below head height and left and right of the head so a pitch- or yaw-sign error fails.
     - Hidden/missing props produce the passive/cursor target with no throw.
   - Run frontend build + frontend test suite + Go dashboard asset/package tests to verify embedded bundle parity.

### Result (94fe8efd99) - 2026-12-13

Implemented in `7f776ce132`, `94fe8efd99`, and verification correction
`0e85d5b179` on `impl/develop/imply-ivy-chafe`.

- Knock metadata carries finite hit-rectangle `dirX`/`dirY`; the HTTP knock
  classification body stays unchanged. DTO sanitation preserves legacy knocks
  and drops malformed optional coordinates independently. Existing
  `live-signals.ts` already forwards through that sanitation, so no edit was
  needed there.
- `MixerState.gaze` accepts the normalized directional union, defaults weight
  to 1, clamps finite coordinates/weight, and warns/drops invalid gaze without
  striking the pack. Default-pack selects directional gaze only with both
  finite knock coordinates and serializes directional dedupe values.
- Host composition adds the directional delta after clip pose/IK/gestures and
  blends eyes after clip look, attenuating phone convergence by `1 - gEff`.
  Scalar cubic transitions use 0.15 s attack and 0.25 s release, including
  active direction retargets. Reused scratch math objects and cached prop IDs
  keep added steady-frame work allocation-free and free of I/O.
- Live camera/prop gaze uses actual world points and angle-space passive head
  gains, with prop visibility checks and screen/grip/rest fallback. A direct
  prop-object lookup avoids allocating the prop inventory on this hot path.
  Rig Studio and Clip V2 formats remain unchanged. Both manuals document the
  T0 knock addition, T1 cosmetic directional contract, real older-host
  strike/fallback behavior, and recommended finite-coordinate feature gate.

Verification (all commands exited 0; **0 emitted warnings**):

- `node frontend/build.mjs --install`: 72 generated bundles rebuilt; generated
  bundles remain ignored and were never hand-edited.
- `npm run --prefix frontend verify`: 3,711 passed, 0 failed, 3 pre-existing
  skips (optional Chromium acceptance and delayed-SSE coverage).
- Five focused state-machine test files: 31 passed, 0 skipped. Invalid gaze
  fixtures each assert exactly one captured warning; valid gaze asserts none.
- Six focused classic companion suites (authority/live mixer/breakout/props):
  75 passed, 0 skipped, including 36 default-pack authority tests.
- `node --test testdata/companion-directional-gaze.test.cjs`: 5 passed,
  0 skipped. Real THREE/live host and shipped catalog prove local
  `phone_browse`/`laptop_work` identity, total neck/head deltas, eye targets,
  full/partial/zero/default strength, attack/release/opposite retarget,
  convergence, camera signs/gains, prop priority, transform refresh and
  hidden/missing fallback.
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -tags browser -short -count=1 -v
  ./internal/wsdashboard -run '^TestCompanionDirectionalGazeContracts$'`:
  passed, all 5 Node tests executed, 0 skipped. The new wrapper invokes Node
  directly because shared `runNodeTestSuite` intentionally skips under
  `-short`; that shared policy was preserved.
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -tags browser -count=1 -v
  ./internal/wsdashboard -run
  '^(TestFrontendCompanionAuthorityContracts|TestFrontendCompanionFrameCostContracts)$'`:
  passed, 0 skipped.
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -short -count=1 ./internal/wsdashboard
  -run '^(TestCompanionVrmAssetBundleAndRoute|TestGeneratedAsset.*|TestBrowserTagGuard|TestCompanionStateMachine.*|TestCompanionPack.*)$'`:
  passed. Go runs unset `WS_MCP_NAMESPACE` and `WS_RSRC_DEV_CHECKOUT`.
- `python3 scripts/generate-package-assets.py --check`: passed after preparing
  the clean worktree's ignored package assets with the generator.
- `git diff --check`: passed. No dedicated suite covers these manual edits.

Fresh read-only lite and performance reviews of `a714f1155b..94fe8efd99` found
no Critical or Important issues. The minor mandatory-gate wording finding was
fixed in `0e85d5b179`. Remaining minor notes: camera/prop eye targets switch
directly as required by world-target parity; partial-strength eye interpolation,
VRM0 directional signs, and the phone alias lack separate assertions.

Pre-existing optional regression debt: `frontend-companion-vrm-clip.test.js`
has two fixtures missing `vrm-spring`; `frontend-companion-vrm-colead-props.test.js`
reads the captured scene before rendering. All three failures reproduce with
every changed host JS file overlaid from `a714f1155b` (13 tests: 10 passed,
3 failed). No legacy-fixture repair is retained; the lead was notified. Full
backend race suites and Chromium visual acceptance were outside this bounded
frontend/asset phase. The implementation branch is retained for Home Main
integration; the worker did not merge.
