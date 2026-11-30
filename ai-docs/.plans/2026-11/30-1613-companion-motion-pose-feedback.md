# Plan: Companion VRM Motion & Expression Polish (3 Feedback Items)

Branch: `impl/develop/companion-motion-pose-feedback` (base `develop` @ `973e30567`)
Compatibility Tier: **T0 transparent** (pure procedural frontend JS + additive `sessionInactive` boolean on internal `companion-context` message; zero backend API/schema/config/wire breaking changes; works across all VRM packs).

## Owner-Settled Scope (`(16)=a`, 2026-11-30)

Implement three focused procedural VRM companion improvements in `agents-plugin-tool/internal/wsdashboard/assets/`:

### 1. Inactive (`closed`/`stopped`/`ended`/`archived`) Session -> Phone Browse + Scroll Motion + Occasional Yawn
- **Current gap:** `dashboard.tmpl` and `pageview_rail_row.go` already render `.rs.ended`, `.rs.stopped`, `.rs.archived`, `#r-head .ended-chip`, `.nolive`, `.host.stopped`, and `data-mode="history"`, but `dashboard-companion-relay.js` and `shell.js` (`companionContext`) do not pass lifecycle/inactive state to the companion. Consequently, inactive sessions fall back to `"idle"`, where `dashboard-companion-vrm-colead.js` cycles `"reading" <-> "typing"` on the laptop.
- **Required changes:**
  1. **Session lifecycle detection (`dashboard-companion-relay.js`, `shell.js`, `dashboard-companion-stage-signals.js`):**
     - Detect whether the currently viewed session is inactive (not live/running): `data-mode="history"`, `#r-head .ended-chip`, `#r-head .nolive`, `#r-head .host.stopped`, or the active/selected rail row (`.rs[data-rid="<current>"]` / `.rs.active` / `.rs.on`) matching `.ended`, `.stopped`, or `.archived`.
     - Propagate `sessionInactive: boolean` cleanly through `relay.js` -> `shell.js` (`companion-context` / `companionContext`) -> `stage-signals.js` -> VRM co-lead controller. Keep `false` on live active sessions and non-session views (home/settings).
     - When viewing an inactive session, do **not** let another working background rail row override the companion back into `"tool"` laptop typing (`dashboard-companion-stage-signals.js:88-101`); still allow urgent alerts (`ask.open`, `session.error`, `permission`) and explicit Messenger/phone interactions to interrupt cleanly.
  2. **Procedural `phoneMode = "browse"` (`dashboard-companion-vrm-colead.js`, `dashboard-companion-vrm-pose.js`, `dashboard-companion-vrm-props.js`):**
     - Add `phoneMode = "browse"` (distinct from `"pickup"` / `"typing"` / `"buzz"`).
     - When `sessionInactive === true` and no higher-priority interaction is active (no Messenger open/`phoneSnapHeld`, no urgent alert/reaction/breakout/drag):
       - Enter `"browse"` smoothly, holding the smartphone in the left hand (`phoneHoldW -> 1`) with `phoneTypingWeight = 0` (right-hand tap IK stays OFF — NO phone-typing gesture!) and `aimAtPhone` directing head/eyes naturally at the phone screen.
       - Bypass the `0.45s` `"pickup" -> "typing"` auto-advance (`colead.js:234-236`) and the `4s` `PHONE_UNCONFIRMED_GRACE` revert-to-putdown timer (`colead.js:245-251`) while in `"browse"`.
       - Stop laptop typing (`wantTyping = false`, `keyboardW -> 0` while holding phone).
       - **Subtle scroll feel:** Apply an intermittent, gentle up-and-down micro-rock/pitch/Y oscillation on the left wrist/forearm holding the phone (e.g., 1–2 subtle vertical scroll flicks every ~2.5–5.0s with smooth easing and natural jitter) so it reads visually as scrolling with the hidden thumb — NOT rapid typing.
     - **Occasional yawn:**
       - While in `"browse"`, schedule an occasional yawn (e.g., every ~18–30s with jitter, ~2.6–3.0s duration; suppressed while lip-sync speech or urgent expression/alert is active).
       - Blend a natural yawn: gentle upward/tilted head pitch-back + relaxing eye close (`kBlink ~ 0.80`, `kRelaxed ~ 0.25`) + open mouth (`kAa ~ 0.65`, `kOh ~ 0.35`, smoothly eased in/hold/out) while suppressing automatic blink during the yawn peak.
       - Call `markVrmActivity()` (in `dashboard-companion-stage.js`) during the yawn envelope so 6fps idle throttling does not chop the yawn animation.
     - **Clean transitions:** Opening Messenger (`phone_pickup` / `phoneSnapHeld`), receiving an urgent alert/reaction, or switching back to a live session immediately exits `"browse"` into the appropriate active phone/laptop mode without getting stuck. Integrate cleanly with `stage.js` 45s `doze` (do not let `doze` awkwardly fight or hide the browse/yawn loop when user is actively viewing an inactive session).

### 2. Thinking State -> Remove Half-Closed Eyes, Roll/Dart Eyes Upward Left & Right
- **Current double bug:**
  1. `dashboard-companion-scenarios.js:20` sets `passive.thinking = { pose: "stand", gesture: "coffee", expression: "half_lid", gaze: "up", fx: "ponder" }`, where `half_lid` (`dashboard-companion-vrm-expr.js:413-416`) forces `kBlink = 0.50` (half-closed eyelids) and suppresses blinking (`BLINK_SUPPRESSED`).
  2. `dashboard-companion-vrm-pose.js:252-256` classifies `half_lid` / `ponder` as `"working"`, and `dashboard-companion-vrm-colead.js:440,446-447` forces `eyePitchScreen = -9.5 * DEG`, completely ignoring `ctx.gazeY` (`gy = -1` from `gaze: "up"`).
- **Required changes:**
  1. **Remove `half_lid` from `passive.thinking`** (`dashboard-companion-scenarios.js:20`): use an open-eyed expression (e.g. `"idle"` or clean open-eye thinking overlay with normal natural blinking enabled). Keep `"half_lid"` itself in `VrmExpressionController` / `VRM_EXPRESSIONS` for backward compatibility with `ws/companion.face("half_lid")` and `session_compacted`.
  2. **Honor `gaze: "up"` / `thinking` with upward left-right eye rolling (`dashboard-companion-vrm-colead.js`, `dashboard-companion-vrm-avatar.js`, `dashboard-companion-vrm-pose.js`):**
     - Detect thinking / `gaze === "up"` (`beat?.fx === "ponder"` or `beat?.gaze === "up"` or `activity === "thinking"`).
     - Stop clamping `eyePitch` to `-9.5 * DEG` (`eyePitchScreen`) in thinking mode; instead drive positive upward `eyePitch` (e.g., `+13°..+18°`) combined with a smooth, organic asymmetric horizontal eye-roll/dart (`eyeYaw` oscillating/shifting between e.g. `-12°` and `+12°` with brief holds, like searching memory/thinking).
     - Because VRoid/VRM bone rigs often clamp `rangeMapVerticalUp.outputScale` to ~`5°–12°`, pair the upward eye roll with a subtle upward + gentle side-tilt head cue (`headPitch` slightly up, tiny `headYaw`/`headRoll` following the eye roll) so the thinking look reads clearly at 180–240px rail size.
     - Keep natural blinking active while thinking (`allowBlink: true`), and call `markVrmActivity()` appropriately if needed so the eye roll animates smoothly rather than stepping at 6fps.

### 3. Notification Peek-Out (`bleed` / `rail-alert`) -> Anchor Both Arms on Laptop via Dual-Arm World-Space IK
- **Current issue:** On `ask.open` / `session.error`, `dashboard-companion-stage-signals.js:342-345` triggers `triggerBreakout("bleed", { reason: "rail-alert", target: "rail-alert", duration: 2.6 })`. `dashboard-companion-vrm-motion.js:501-515` + `dashboard-companion-vrm-viewport.js:435-464` translate/rotate the entire `S.vrm.scene` (`dx = +0.068, yaw = +9.5°, roll = -4.6°`) while `dashboard-companion-vrm-colead.js:598-599` sets `keyboardW -> 0`, pulling both arms off the laptop into mid-air.
- **Required changes:**
  1. **Upper-body/head-led peek for `rail-alert` bleed (`dashboard-companion-vrm-motion.js`):**
     - For `reason === "rail-alert"` (and seated desk bleed where hands are on laptop), keep `vrm.scene` root translation (`goalOffset.dx/dy/dz/yaw/roll`) at zero or very minimal so the hips stay seated behind the laptop, and express the side peek-out primarily through torso/head `poseDelta` (`spine`, `chest`, `upperChest`, `neck`, `head` lateral roll/yaw + scissor `pad` expansion), clamped safely within comfortable arm reach slack so neither elbow hyperextends or snaps.
  2. **Keep `keyboardW` active during `rail-alert` bleed (`dashboard-companion-vrm-colead.js:598`):**
     - Exclude `rail-alert` bleed from forcing `awayFromDesk = 1` (while still disabling keyboard anchoring if phone is held, swapping, dizzy, knocked, or playing a VRMA clip).
  3. **Post-FK Dual-Arm World-Space 2-Bone + Wrist Quaternion IK (`dashboard-companion-vrm-avatar.js`, reusing/extracting the solver pattern from `dashboard-companion-vrm-phone-tap.js`):**
     - Right after FK `boneRotations` are applied (`dashboard-companion-vrm-avatar.js:688`), when `rail-alert` bleed is active (`env > 0.002`) and hands are on the keyboard (`phoneHoldW < 0.01 && !swapActive && !dizzyActive && !bodyKnock && !activeVrmaAction`):
       - Call `upper.parent.updateWorldMatrix(true, false)` after the FK spine/chest/upperChest rotations so shoulder world positions reflect the exact current peek frame (zero 1-frame lag).
       - Solve world-space 2-bone IK + forearm twist + wrist quaternion (`qP⁻¹ * qU`, `qU⁻¹ * qL`, `qL⁻¹ * qH`, matching `dashboard-companion-vrm-phone-tap.js:171-236`) for **both** left and right arms toward fixed world anchors on `laptopModel.deck` (derived from `deck.matrixWorld`, or captured from the rested/home-row pre-bleed hand world poses on the laptop deck so there is zero jump at `env = 0` -> `env > 0`!).
       - Blend smoothly by `env` (or full anchor during bleed with smooth ease-in/out) using outward/downward elbow pole vectors (`torso`-space outward & down) so arms clear both torso and laptop lid without clipping or elbow lock.

## Required Manuals & Standards
- Read `ai-docs/manuals/companion-pet-rigging.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/shipped-surface-boundary.md`, and `ai-docs/manuals/release-compatibility.md` before editing.
- Keep `agents-plugin-tool/internal/wsdashboard/assets/` changes clean, zero extra file I/O, zero unnecessary allocations in per-frame loops (reuse pre-allocated `THREE.Vector3` / `THREE.Quaternion` / `THREE.Matrix4` scratch objects inside `avatar.js` / IK solver!).

## Verification Plan
1. Add/update automated unit tests covering:
   - Inactive session detection (`ended`/`stopped`/`archived`/`history`/`ended-chip`/`nolive`) -> `sessionInactive` propagation -> `phoneMode === "browse"` (no typing weight, no 4s revert, scroll motion, periodic yawn) and clean exit on active session / Messenger pickup / urgent alert.
   - Thinking state -> no `half_lid` (`kBlink` not stuck at `0.50`, blinking allowed), positive upward `eyePitch` + oscillating `eyeYaw` instead of `-9.5°` laptop clamp.
   - `rail-alert` bleed -> `keyboardW` remains active, `goalOffset` stays bounded/seated, and dual-arm IK keeps both hands anchored near the laptop deck world positions with finite/non-NaN quaternions and zero jump at `env = 0`.
2. Run Node JS test suite (check existing tests under `agents-plugin-tool/internal/wsdashboard/assets/` or `tests/` / `scripts/`).
3. Run Go verification **remotely on `w5090`** (NEVER run `go test` locally due to AhnLab V3!):
   ```bash
   bash D:/sys_lock.sh remote w5090 run companion-pose3 15 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/ascend-exhaust-enactment' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go vet ./internal/wsdashboard/... && go test -count=1 ./internal/wsdashboard -run "Test.*Companion|TestRail"'
   ```
4. Check `python agents-plugin-tool/scripts/generate-package-assets.py --check` if any generated/embedded package asset is affected.
5. Commit cleanly on `impl/develop/companion-motion-pose-feedback` via `ws/git.commit` (leave branch unmerged for lead).
