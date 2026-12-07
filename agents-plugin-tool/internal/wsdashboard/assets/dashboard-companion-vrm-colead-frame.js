(function (C) {
  "use strict";

  // ============================================================================
  // Glass-Wall Co-Lead Frame Solver: per-frame pose targets, eye/head springs,
  // dizzy/swap/knock/phone beat evaluation and the stage-facing step() result.
  // Runs over the shared state bag S from dashboard-companion-vrm-colead-state.js;
  // the choreography state machine in dashboard-companion-vrm-colead.js feeds it
  // the per-frame beat flags (f).
  // ============================================================================

  const V = C.vrmVariants;
  const { DEG, SWAP_OUT_DURATION, SWAP_IN_DURATION, SWAP_SETTLE_DURATION, DUCK_DROP, DIZZY_RECOVER_DURATION, PHONE_MERONG_DURATION, BROWSE_FLICK_DURATION, BROWSE_FLICK_GAP, workingWOffset, smooth01 } = C.vrmCoLeadState.K;
  const { clamp, damp, hashPhase, computeCoLeadTargets, evalDizzyBeat, evalSwapBeat, evalKnockBeat, evalPhoneBeat, evalPhonePropTarget } = C.vrmCoLeadPose;

  function createFrameSolver(S, kit) {
    const { phaseClock, headSpring, eyeBehavior, breakout, dirOff, fingerScratch } = S;
    const { props } = S;

    // Yawn envelope: ease in over the first 35%, hold to 70%, ease out.
    function yawnShape(u) {
      if (!(u >= 0) || u >= 1) return 0;
      if (u < 0.35) return smooth01(u / 0.35);
      if (u < 0.70) return 1;
      return smooth01((1 - u) / 0.30);
    }

    function solve(ctx, f) {
      const { dt, elapsed, hovered, wallDt, clockDt, activity, forcedSwapOut, forcedSwapIn, forcedDizzy, forcedDizzyShake, forcedDizzyRecover, forcedKnockStartle, forcedWakeupJolt, forcedAnnoyedTap, forcedPhoneMerong, inDizzySway, inDizzyShake, inDizzyRecover, inAnyDizzy, activeKnockKind, inAnyKnock, gentleKnock, activePhoneStage, inPhoneAction, inSwap, wantPhoneHold, wantPhoneTyping, wantPhoneMerong, wantGlance, wantSleepy, wantReaction, wantWorking, wantTyping } = f;
      // Step monotonic phase accumulators with mood-scaled cadence (zero phase jump on rate shift).
      const cadence = S.moodProfile.cadenceScale;
      const phases = phaseClock.step(dt, {
        // Winded panting after the dizzy spin / deep fetch (faster breath).
        breath: Math.max(0.55, (1.42 - S.sleepyWeight * 0.42 + S.workingWeight * 0.14 + S.dizzyWeight * 1.9 + Math.abs(S.duckWeight) * 0.9) * cadence),
        sway: 0.68 * (0.85 + cadence * 0.15),
        idleRoll: 0.48 * cadence,
        sleepyNod: 0.82,
        typing: (6.2 + S.workingWeight * 3.4) * cadence,
        readingA: (wantWorking ? 1.55 : 0.88) * S.moodProfile.scanSteadiness,
        readingB: (wantWorking ? 2.8 : 1.45) * S.moodProfile.scanSteadiness,
        thumb: 10.5 * cadence,
        tapGlass: 11.0,
        flickerA: 9.3 * cadence,
        flickerB: 15.7 * cadence,
        phoneVibA: 52.0,
        phoneVibB: 46.0,
        phoneGlow: 14.0,
        dizzy: 3.6
      });

      const gx = clamp(Number.isFinite(ctx.gazeX) ? ctx.gazeX : 0, -1, 1);
      const gy = clamp(Number.isFinite(ctx.gazeY) ? ctx.gazeY : 0, -1, 1);

      let readingScan = (Math.sin(phases.readingA) * (wantWorking ? 0.58 : 0.42) +
        Math.sin(phases.readingB + 1.1) * 0.18) * S.moodProfile.scanSteadiness;
      if (S.overrideBeat === "reading-left") readingScan = -0.82;
      else if (S.overrideBeat === "reading-right") readingScan = 0.82;

      const screenYaw = readingScan * 8.6 * DEG + gx * 3.5 * DEG;
      const screenPitch = (5.6 + workingWOffset(S.workingWeight)) * DEG + gy * 1.8 * DEG;
      const glanceYaw = gx * 4.5 * DEG;
      const glancePitch = -1.8 * DEG + gy * 2.2 * DEG;
      const reactionYaw = gx * 11 * DEG;
      const reactionPitch = gy * 7 * DEG;

      let wantHeadYaw = screenYaw * (1 - S.glanceWeight) + glanceYaw * S.glanceWeight;
      let wantHeadPitch = screenPitch * (1 - S.glanceWeight) + glancePitch * S.glanceWeight;
      let extraHeadRoll = 0;
      let swapSweep = 0;
      if (S.reactionWeight > 0.01) {
        wantHeadYaw = wantHeadYaw * (1 - S.reactionWeight) + reactionYaw * S.reactionWeight;
        wantHeadPitch = wantHeadPitch * (1 - S.reactionWeight) + reactionPitch * S.reactionWeight;
      }
      if (S.sleepyWeight > 0.01) {
        wantHeadYaw *= (1 - S.sleepyWeight * 0.82);
        wantHeadPitch *= (1 - S.sleepyWeight * 0.85);
      }

      const eyeYawScreen = readingScan * 13.0 * DEG + gx * 6 * DEG;
      const eyePitchScreen = -9.5 * DEG;
      const eyeYawGlance = gx * 8 * DEG;
      const eyePitchGlance = 1.5 * DEG - gy * 4 * DEG;
      const eyeYawReaction = gx * 22 * DEG;
      const eyePitchReaction = -gy * 14 * DEG;

      let eyeYaw = eyeYawScreen * (1 - S.glanceWeight) + eyeYawGlance * S.glanceWeight;
      let eyePitch = eyePitchScreen * (1 - S.glanceWeight) + eyePitchGlance * S.glanceWeight;
      if (S.reactionWeight > 0.01) {
        eyeYaw = eyeYaw * (1 - S.reactionWeight) + eyeYawReaction * S.reactionWeight;
        eyePitch = eyePitch * (1 - S.reactionWeight) + eyePitchReaction * S.reactionWeight;
      }
      if (S.sleepyWeight > 0.01) {
        eyeYaw *= (1 - S.sleepyWeight * 0.85);
        eyePitch = eyePitch * (1 - S.sleepyWeight) + (-12 * DEG) * S.sleepyWeight;
      }

      // Thinking (fx "ponder" / gaze "up"): open eyes roll up and dart side to
      // side with short holds instead of reading the screen; the head lifts
      // and follows a little so the look still reads at rail size.
      const thinkingCue = S.overrideBeat === "auto" && (ctx.beat?.fx === "ponder" || ctx.beat?.gaze === "up" || activity === "thinking");
      const wantThink = thinkingCue && !inAnyDizzy && !inAnyKnock && !inPhoneAction && !inSwap && !wantSleepy && !wantReaction;
      S.thinkWeight = damp(S.thinkWeight, wantThink ? 1 : 0, 4.0, dt);
      if (S.thinkWeight < 1e-3 && !wantThink) S.thinkWeight = 0;
      if (S.thinkWeight > 0) {
        S.thinkHold -= dt;
        if (S.thinkHold <= 0) {
          S.thinkCycle++;
          S.thinkSide = -S.thinkSide;
          S.thinkYawGoal = S.thinkSide * (6 + hashPhase(S.thinkCycle * 7 + 3) * 6) * DEG;
          S.thinkPitchGoal = (13 + hashPhase(S.thinkCycle * 7 + 1) * 5) * DEG;
          S.thinkHold = 0.6 + hashPhase(S.thinkCycle * 7 + 5) * 0.8 + 0.3;
        }
        S.thinkYaw = damp(S.thinkYaw, S.thinkYawGoal, 5.5, dt);
        S.thinkPitch = damp(S.thinkPitch, S.thinkPitchGoal, 3.0, dt);
        eyeYaw += (S.thinkYaw - eyeYaw) * S.thinkWeight;
        eyePitch += (S.thinkPitch - eyePitch) * S.thinkWeight;
        wantHeadPitch += (-6 * DEG - wantHeadPitch) * S.thinkWeight;
        wantHeadYaw += S.thinkYaw * 0.35 * S.thinkWeight;
        extraHeadRoll += S.thinkYaw * 0.18 * S.thinkWeight;
      } else {
        S.thinkHold = 0;
      }

      const pm = props.getMetrics();
      const { basePos, baseScale, baseVisH, baseVisHalfW, phoneBasePos, lidTopWorldY } = pm;

      let targetOffset = { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 };
      let immediateOffset = false;
      let swapStage = "none";
      let swapProgress = 0;
      let dizzyTime = elapsed;
      let targetDizzyFxAlpha = 0;
      let exprOverlay = null;
      let glowMultiplier = 1.0;
      let duckGoal = 0, reachGoal = 0;

      if (inAnyDizzy) {
        const res = evalDizzyBeat({
          inDizzySway, forcedDizzy, forcedDizzyShake, forcedDizzyRecover,
          dizzyElapsed: S.dizzyElapsed, recoverDur: DIZZY_RECOVER_DURATION, elapsed, gx, baseScale, baseVisH
        });
        dizzyTime = res.dizzyTime;
        wantHeadYaw = res.wantHeadYaw;
        wantHeadPitch = res.wantHeadPitch;
        extraHeadRoll = res.extraHeadRoll;
        eyeYaw = res.eyeYaw;
        eyePitch = res.eyePitch;
        targetOffset = res.targetOffset;
        targetDizzyFxAlpha = res.targetDizzyFxAlpha;
        glowMultiplier = res.glowMultiplier;
        exprOverlay = res.exprOverlay;
      } else if (inSwap) {
        const outDur = forcedSwapOut || forcedSwapIn ? SWAP_OUT_DURATION : S.swapOutDuration;
        const res = evalSwapBeat({
          forcedSwapOut, forcedSwapIn, outDur, inDur: SWAP_IN_DURATION, settleDur: SWAP_SETTLE_DURATION,
          swapElapsed: S.swapElapsed, swapDir: S.swapDir, swapStartPose: S.swapStartPose, gx, baseScale, baseVisH,
          lidDrop: Number.isFinite(pm.frameBottomY) ? lidTopWorldY - pm.frameBottomY + baseVisH * 0.10 : 0
        });
        swapStage = res.swapStage;
        swapProgress = res.swapProgress;
        duckGoal = res.duck;
        reachGoal = res.reach;
        targetOffset = res.targetOffset;
        immediateOffset = res.immediateOffset;
        swapSweep = res.swapSweep;
        wantHeadYaw = res.wantHeadYaw;
        wantHeadPitch = res.wantHeadPitch;
        extraHeadRoll = res.extraHeadRoll;
        eyeYaw = res.eyeYaw;
        eyePitch = res.eyePitch;
        glowMultiplier = res.glowMultiplier;
        exprOverlay = res.exprOverlay;
      }

      // Duck/reach follow the beat with a short lag so interrupts never snap.
      if (forcedSwapOut || forcedSwapIn) { S.duckWeight = duckGoal; S.reachWeight = reachGoal; }
      else { S.duckWeight = damp(S.duckWeight, duckGoal, 16.0, clockDt); S.reachWeight = damp(S.reachWeight, reachGoal, 14.0, clockDt); }
      if (Math.abs(S.duckWeight) < 1e-4) S.duckWeight = 0;
      if (S.reachWeight < 1e-4) S.reachWeight = 0;
      // An active or parked laptop swap waits for its own trough.
      if (!S.pendingLaptopSwap && S.laptopSeed !== props.getLaptopSeed() && !S.swapDeferred && !(S.swapActive && !S.swapSwitchedColor) && (!pm.hasLaptopProp || props.isLaptopHidden())) props.applyLaptopVariant(S.laptopSeed);

      let targetActionFxKind = "";
      let targetActionFxAlpha = 0;

      if (inPhoneAction) {
        const res = evalPhoneBeat({ activePhoneStage, baseScale, baseVisH });
        if (res) {
          if (res.targetOffset) targetOffset = res.targetOffset;
          wantHeadYaw = res.wantHeadYaw;
          wantHeadPitch = res.wantHeadPitch;
          extraHeadRoll = res.extraHeadRoll;
          eyeYaw = res.eyeYaw;
          eyePitch = res.eyePitch;
          exprOverlay = res.exprOverlay;
          if (res.targetActionFxKind) targetActionFxKind = res.targetActionFxKind;
          if (res.targetActionFxAlpha !== undefined) targetActionFxAlpha = res.targetActionFxAlpha;
        }
      }

      let knockMix = 0;
      if (inAnyKnock) {
        const res = evalKnockBeat({
          activeKnockKind, forcedWakeupJolt, forcedAnnoyedTap, forcedKnockStartle,
          knockElapsed: S.knockElapsed, knockDuration: S.knockDuration, gx, knockX: S.knockX, knockY: S.knockY
        });
        knockMix = res.mix ?? 1;
        wantHeadYaw += (res.wantHeadYaw - wantHeadYaw) * knockMix;
        wantHeadPitch += (res.wantHeadPitch - wantHeadPitch) * knockMix;
        extraHeadRoll += (res.extraHeadRoll - extraHeadRoll) * knockMix;
        eyeYaw += (res.eyeYaw - eyeYaw) * knockMix;
        eyePitch += (res.eyePitch - eyePitch) * knockMix;
        exprOverlay = res.exprOverlay;
        targetActionFxKind = res.targetActionFxKind || "";
        targetActionFxAlpha = res.targetActionFxAlpha || 0;
      }

      // Browse scroll flick: a smooth thumb-push bump per flick in the burst.
      S.scrollFlick = 0;
      if (activePhoneStage === "browse" && S.scrollBurstElapsed >= 0) {
        const u = (S.scrollBurstElapsed % (BROWSE_FLICK_DURATION + BROWSE_FLICK_GAP)) / BROWSE_FLICK_DURATION;
        if (u < 1) S.scrollFlick = Math.sin(Math.PI * u) ** 2 * S.scrollAmp;
      }
      // Yawn: head tips back, eyes ease shut, mouth opens; the damped envelope
      // also fades an interrupted yawn out instead of snapping it.
      const yawnGoal = activePhoneStage === "browse" && S.yawnElapsed >= 0 ? yawnShape(S.yawnElapsed / S.yawnDuration) : 0;
      S.yawnEnv = damp(S.yawnEnv, yawnGoal, 10.0, dt);
      if (S.yawnEnv < 1e-3 && yawnGoal === 0) S.yawnEnv = 0;
      const yawnW = !inAnyDizzy && !inAnyKnock ? S.yawnEnv : 0;
      if (yawnW > 0) {
        wantHeadPitch -= yawnW * 14 * DEG;
        extraHeadRoll += yawnW * 4 * DEG;
        const base = exprOverlay || {};
        exprOverlay = {
          mode: "yawn",
          happy: (base.happy || 0) * (1 - yawnW),
          relaxed: Math.max(base.relaxed || 0, 0.25 * yawnW),
          blink: 0.80 * yawnW, aa: 0.65 * yawnW, oh: 0.35 * yawnW,
          yawn: yawnW
        };
      }

      const merongDuration = S.sentinelDurations.phone_facedown_merong || PHONE_MERONG_DURATION;
      const phoneIsFacedownNow = forcedPhoneMerong
        ? true
        : (activePhoneStage === "facedown-merong" && S.phoneAnimElapsed >= merongDuration * 0.48) ||
          (activePhoneStage === "desk" && S.phoneFaceDown);
      const { phoneTarget, targetPhoneGlow, targetBuzzRingAlpha } = evalPhonePropTarget({
        activePhoneStage, wantPhoneHold, wantPhoneTyping, phoneIsFacedownNow,
        elapsed, phases, basePos, baseScale, baseVisH, baseVisHalfW, phoneBasePos, lidTopWorldY, phoneRestPos: pm.phoneRestPos
      });
      // No persistent work-side slide/yaw (dirOff stays 0); swap trough comes from evalSwapBeat.
      V.laptopDirOffset(0, baseScale, pm.dirDxMax, dirOff);
      targetOffset.dx += dirOff.dx; targetOffset.ry += dirOff.ry;
      if (!wantPhoneHold) phoneTarget.x += dirOff.dx;

      const keyFlicker = (Math.sin(phases.flickerA) * 0.5 + Math.sin(phases.flickerB + 1.2) * 0.5) * 0.016 * S.typingWeight;
      let targetGlow = 0.13 + keyFlicker * 0.5;
      if (wantSleepy) targetGlow = 0.03;
      else if (wantWorking) targetGlow = 0.24 + keyFlicker;
      else if (wantGlance) targetGlow = 0.12;
      else if (wantReaction) targetGlow = 0.11;
      targetGlow *= glowMultiplier;

      const emblemTarget = wantSleepy ? 0.26 : (inDizzySway ? 0.42 : (wantWorking ? 0.96 : 0.88));

      props.updateVisuals({
        dt, elapsed, accentHex: S.accentHex, targetOffset, immediateOffset,
        phoneTarget, targetPhoneGlow, targetBuzzRingAlpha, targetGlow, emblemTarget
      });

      // Step eye micro-saccades + single/double blink and live breakout choreography.
      const allowEyeSaccade = S.overrideBeat === "auto" && !inAnyDizzy && !wantSleepy && !inAnyKnock && !wantPhoneMerong;
      const allowEyeBlink = !wantSleepy && !inDizzySway && !inDizzyShake && !inAnyKnock && !wantPhoneMerong && activePhoneStage !== "buzz";
      const eyeState = eyeBehavior.step(dt, {
        allowSaccade: allowEyeSaccade,
        allowBlink: allowEyeBlink,
        focus: S.moodProfile.mood.focus,
        energy: S.moodProfile.mood.energy,
        stress: S.moodProfile.mood.stress
      });
      eyeYaw += eyeState.saccadeYaw;
      eyePitch += eyeState.saccadePitch;

      const allowIdleRoam = !S.scriptOwnsBase && S.overrideBeat === "auto" && activity === "idle" && !hovered &&
        !inAnyDizzy && !inAnyKnock && !inPhoneAction && !inSwap && !ctx.modalDim && !ctx.disableIdleRoam;
      const br = breakout.step(dt, { allowIdleRoam, clockDt: wallDt, duckDy: -Math.max(0, S.duckWeight) * baseVisH * DUCK_DROP, duckDz: -S.duckWeight * baseScale * 0.15 });
      S.breakoutMode = br.mode;
      S.breakoutActive = br.active;
      // Seated hands stay on the desk through pauses between keystrokes. The
      // rail-alert peek is a seated torso lean, so its hands stay on the keys
      // (avatar.js pins them there with the desk arm lock).
      const awayFromDesk = Math.max(S.phoneHoldWeight, S.annoyedTapWeight, S.sleepyWeight, S.dizzyWeight, S.knockJoltWeight, S.swapWeight,
        br.active && br.reason !== "rail-alert" ? 1 : 0);
      S.keyboardW = damp(S.keyboardW, 1 - awayFromDesk, 12, dt);

      // Critically damped spring follower for head yaw/pitch/roll (snapped on forced beats).
      const headGoal = { yaw: wantHeadYaw, pitch: wantHeadPitch, roll: extraHeadRoll };
      const headLive = (S.overrideBeat !== "auto" && S.snapHeadNextFrame)
        ? headSpring.snap(headGoal)
        : headSpring.step(headGoal, gentleKnock ? 14 : inAnyKnock ? 24 : 16, dt);
      S.snapHeadNextFrame = false;

      if (targetActionFxKind) S.actionFxKind = targetActionFxKind;
      S.actionFxAlpha = damp(S.actionFxAlpha, targetActionFxAlpha, targetActionFxAlpha > S.actionFxAlpha ? 14.0 : 10.0, dt);
      if (S.actionFxAlpha < 0.01) {
        S.actionFxAlpha = 0;
        if (!targetActionFxKind) S.actionFxKind = "";
      }

      S.dizzyFxAlpha = forcedDizzy ? 1.0 : damp(S.dizzyFxAlpha, targetDizzyFxAlpha, targetDizzyFxAlpha > S.dizzyFxAlpha ? 10.0 : 12.0, dt);
      if (S.dizzyFxAlpha < 0.002) S.dizzyFxAlpha = 0;

      if (!exprOverlay) {
        if (S.overrideBeat === "sleepy") {
          exprOverlay = { mode: "sleepy", blink: 0.92, relaxed: 0.44, happy: 0.0 };
        } else if (activity === "idle" || activity === "working") {
          const baseHappy = Math.min(0.25, Math.max(activity === "working" ? 0.08 : 0.15, S.moodProfile.smileBias));
          const baseRelaxed = (activity === "working" ? 0.06 : 0.08) + S.moodProfile.postureSoftening * 0.06;
          exprOverlay = {
            mode: wantGlance ? "glance-up" : activity,
            happy: clamp(baseHappy * (1 - S.glanceWeight) + 0.42 * S.glanceWeight, 0, 1),
            relaxed: clamp(baseRelaxed * (1 - S.glanceWeight) + 0.14 * S.glanceWeight, 0, 1),
            allowBlink: true,
            autoBlink: eyeState.blink,
            lidDroop: S.moodProfile.lidDroop * (1 - S.glanceWeight)
          };
        }
      } else if (exprOverlay.allowBlink) {
        exprOverlay.autoBlink = eyeState.blink;
      }

      const boneTargets = computeCoLeadTargets({
        elapsed, phases, moodProfile: S.moodProfile, breakoutPose: br.poseDelta,
        typingWeight: S.typingWeight, glanceWeight: S.glanceWeight, sleepyWeight: S.sleepyWeight, reactionWeight: S.reactionWeight, workingWeight: S.workingWeight,
        swapSweep, swapWeight: S.swapWeight, dizzyWeight: S.dizzyWeight, dizzyTime, duckWeight: S.duckWeight, reachWeight: S.reachWeight, dirWeight: 0,
        phoneHoldWeight: S.phoneHoldWeight, phoneTypingWeight: S.phoneTypingWeight, phoneMerongWeight: S.phoneMerongWeight, phoneScroll: S.scrollFlick,
        knockJoltWeight: S.knockJoltWeight, annoyedTapWeight: S.annoyedTapWeight,
        extraHeadRoll: headLive.roll,
        tiltDir: S.glanceTiltDir,
        headYaw: headLive.yaw,
        headPitch: headLive.pitch,
        headPitchCue: ctx.headPitchCue || 0,
        fingerOut: fingerScratch
      });

      const activeMode = S.overrideBeat !== "auto"
        ? S.overrideBeat
        : inDizzySway ? "dizzy"
          : (inDizzyShake || inDizzyRecover) ? "dizzy-recover"
            : inAnyKnock ? activeKnockKind
              : inPhoneAction ? ("phone-" + activePhoneStage)
                : swapStage !== "none" ? swapStage
                  : wantSleepy ? "sleepy"
                    : wantReaction ? "reaction"
                      : wantGlance ? "glance-up"
                        : wantWorking ? (wantTyping ? "working" : "working-read")
                          : (wantTyping ? "typing" : "reading");

      const activeSentinel = inDizzySway ? "dizzy"
        : inDizzyShake ? "dizzy_shake"
          : inDizzyRecover ? "dizzy_recover"
            : inAnyKnock ? (activeKnockKind === "knock-startle" ? "knock_startle"
              : activeKnockKind === "wakeup-jolt" ? "wakeup_jolt" : "annoyed_tap")
              : inPhoneAction ? (activePhoneStage === "facedown-merong" ? "phone_facedown_merong"
                : activePhoneStage === "typing" ? "phone_typing"
                  : activePhoneStage === "putdown" ? "phone_putdown"
                    : activePhoneStage === "pickup" ? "phone_hold"
                      : activePhoneStage === "browse" ? "phone_browse" : "")
                : inSwap ? ""
                  : wantSleepy ? "sleepy"
                    : wantReaction ? "reaction"
                      : wantWorking ? "laptop_work" : "idle";

      const phoneHoldW = S.phoneHoldWeight * (1 - S.phoneMerongWeight);
      return {
        beat: activeMode, mode: activeMode, activeSentinel, activity, boneTargets,
        eyeYaw, eyePitch, eyeState, exprOverlay, screenGlow: props.getMetrics().screenGlow,
        typing: S.typingWeight > 0.35, glanceUp: S.glanceWeight > 0.35,
        keyboardW: S.keyboardW,
        swapActive: inSwap, swapProgress, dizzyActive: inAnyDizzy, dizzyFxAlpha: S.dizzyFxAlpha, dizzyTime,
        actionFxKind: S.actionFxKind, actionFxAlpha: S.actionFxAlpha, breakoutActive: S.breakoutActive, breakoutMode: S.breakoutMode, breakout: br,
        mood: S.moodProfile.mood,
        phonePose: wantPhoneHold ? "held" : (activePhoneStage === "buzz" ? "buzz" : (phoneIsFacedownNow ? "facedown" : "desk")),
        phoneHoldW, phoneGazeW: phoneHoldW * (1 - knockMix) * (1 - yawnW * 0.7), phoneFaceDown: phoneIsFacedownNow, hover: hovered,
        sessionInactive: ctx.sessionInactive === true, phoneScroll: S.scrollFlick,
        yawnActive: yawnW > 0.02, yawnWeight: yawnW, browseMotionActive: kit.browseMotionActive(), thinkingWeight: S.thinkWeight
      };
    }

    return { solve };
  }

  C.vrmCoLeadFrame = { createFrameSolver };
})(window.WsCompanion);
