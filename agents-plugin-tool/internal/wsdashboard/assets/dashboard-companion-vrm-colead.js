(function (C) {
  "use strict";

  // Glass-Wall Co-Lead Choreography State Machine

  const DEG = Math.PI / 180;
  const Props = C.vrmCoLeadProps;
  const Pose = C.vrmCoLeadPose;
  const Motion = C.vrmMotion;
  const V = C.vrmVariants;

  const { DEFAULT_ACCENT, SESSION_ACCENT_PALETTE, normalizeHexColor, sessionAccentForKey, findPaletteEntryByHex, createCoLeadProps } = Props;
  const { clamp, dampAlpha, damp, hashPhase, mirrorLR, classifyActivity, computeCoLeadTargets, evalDizzyBeat, evalSwapBeat, evalKnockBeat, evalPhoneBeat, evalPhonePropTarget } = Pose;

  const VALID_BEATS = new Set([
    "auto", "typing", "glance-up", "working", "sleepy", "reading-left", "reading-right",
    "swap-out", "swap-in", "dizzy", "dizzy-shake", "dizzy-recover",
    "knock-startle", "annoyed-tap", "wakeup-jolt",
    "phone-buzz", "phone-pickup", "phone-typing", "phone-putdown", "phone-facedown-merong", "phone-browse",
    "bleed", "roam"
  ]);

  // Deep under-desk fetch: dive + hidden trough hold, heave up, crisp settle bounce.
  const SWAP_OUT_DURATION = 0.62, SWAP_IN_DURATION = 0.42, SWAP_SETTLE_DURATION = 0.30, DUCK_DROP = 0.42;
  const DIZZY_WINDOW_SEC = 2.8, DIZZY_TRIGGER_COUNT = 4, DIZZY_SWAY_DURATION = 2.85, DIZZY_RECOVER_DURATION = 0.75;
  const DIZZY_TOTAL_DURATION = DIZZY_SWAY_DURATION + DIZZY_RECOVER_DURATION, DIZZY_COOLDOWN_SEC = 1.2;
  const KNOCK_WINDOW_SEC = 4.0, KNOCK_ANNOYED_COUNT = 3, KNOCK_STARTLE_DURATION = 1.75, KNOCK_WAKEUP_DURATION = 1.35, KNOCK_ANNOYED_DURATION = 1.85;
  const PHONE_PUTDOWN_DURATION = 0.72, PHONE_MERONG_DURATION = 1.75;
  // Inactive-session browse: 1-2 thumb-scroll flicks every 2.5-5s, a yawn every
  // 18-30s; motion is pre-armed so the stage leaves 6fps idle before it starts.
  const BROWSE_FLICK_DURATION = 0.38, BROWSE_FLICK_GAP = 0.12, BROWSE_MOTION_PREARM = 0.4;
  const YAWN_INTERVAL_MIN = 18, YAWN_INTERVAL_SPAN = 12, YAWN_DURATION_MIN = 2.6, YAWN_DURATION_SPAN = 0.4;
  const workingWOffset = w => w * 1.1;
  const smooth01 = x => x * x * (3 - 2 * x);

  function createVrmCoLead(opts = {}) {
    const props = createCoLeadProps(opts);
    let accentHex = DEFAULT_ACCENT, targetAccentHex = DEFAULT_ACCENT, accentId = "sapphire";
    let activeSessionId = "", activeSessionMeta = null, overrideBeat = "auto", explicitHover = null;
    // Monotonic clock bridging simulated step(dt) and live browser wall time.
    let simClockSec = 0, lastStepWallMs = 0, lastObservedSec = 0;
    // Rhythm state machine ('typing' | 'reading' | 'glance-up').
    let phase = "typing", phaseTimer = 2.1, phaseCycle = 0, timeSinceGlance = 0, nextGlanceInterval = 8.4, glanceTiltDir = 1, lastActivity = "idle";
    // Session-switch laptop swap choreography (~1.35s deep duck, smoothly interruptible).
    let swapActive = false, swapElapsed = 0, swapOutDuration = SWAP_OUT_DURATION, swapDir = 0, swapSwitchedColor = false, swapDeferred = false;
    // Per-session laptop look seed (chassis/colorway/stickers) and duck/reach blend weights.
    let laptopSeed = 0, duckWeight = 0, reachWeight = 0;
    let swapStartPose = { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 };
    const dirBag = V.createDirectionBag(""), dirOff = { dx: 0, ry: 0 };
    let workingDir = 0, dirWeight = 0, dirFresh = true, dirWasWorking = false;
    const switchTimestamps = [];
    let dizzyPhase = "none", dizzyElapsed = 0, dizzyCooldownUntil = -Infinity, dizzyFxAlpha = 0;
    const knockTimestamps = [];
    let knockKind = "", knockElapsed = 0, knockDuration = 0, knockCount = 0, knockX, knockY;
    let phoneMode = "desk", phoneFaceDown = false, phoneAnimElapsed = 0, phoneUnreadAgent = 0, phoneLastSnapState = "laptop_ambient";
    // Server-confirmed hold: null until the first snapshot, then whether the
    // latest snapshot said the phone is held. A pickup/typing pose the server
    // does not confirm within PHONE_UNCONFIRMED_GRACE is put back down, so a
    // lost putdown command can never strand the phone in hand.
    let phoneSnapHeld = null, phoneUnconfirmedElapsed = 0;
    const PHONE_UNCONFIRMED_GRACE = 4;
    let phoneHoldWeight = 0, phoneTypingWeight = 0, phoneMerongWeight = 0, knockJoltWeight = 0, annoyedTapWeight = 0, actionFxKind = "", actionFxAlpha = 0;
    // Phase 3 organic motion: phase accumulators, head spring, eye saccades/blink, Soul mood, breakout.
    const phaseClock = Motion.createPhaseClock(), headSpring = Motion.createSpringSet(["yaw", "pitch", "roll"]);
    const eyeBehavior = Motion.createEyeBehavior(1), breakout = Motion.createBreakoutController(opts);
    let moodProfile = Motion.deriveMoodProfile(null), snapHeadNextFrame = false;
    let breakoutActive = false, breakoutMode = "docked";
    const sentinelDurations = Object.create(null);
    let typingWeight = 1.0, glanceWeight = 0.0, sleepyWeight = 0.0, reactionWeight = 0.0, workingWeight = 0.0, swapWeight = 0.0, dizzyWeight = 0.0;
    let keyboardW = 1;
    // Browse loop: scroll burst (-1 = idle) and yawn (-1 = idle) timelines.
    let browseCycle = 0, scrollTimer = 0, scrollBurstElapsed = -1, scrollBurstFlicks = 0, scrollAmp = 1, scrollFlick = 0;
    let yawnCycle = 0, yawnTimer = 0, yawnElapsed = -1, yawnDuration = YAWN_DURATION_MIN, yawnEnv = 0;
    // Thinking: eyes roll up and dart side to side with short holds.
    let thinkWeight = 0, thinkCycle = 0, thinkSide = 1, thinkHold = 0, thinkYawGoal = 0, thinkYaw = 0;
    let thinkPitch = 15 * DEG, thinkPitchGoal = 15 * DEG;

    function readWallMs() {
      if (typeof performance !== "undefined" && typeof performance.now === "function") {
        const ms = performance.now();
        if (Number.isFinite(ms) && ms > 0) return ms;
      }
      return 0;
    }

    function currentClockSec(overrideMs) {
      if (Number.isFinite(overrideMs)) {
        const sec = overrideMs / 1000;
        lastObservedSec = Math.max(lastObservedSec, sec);
        return lastObservedSec;
      }
      const wallMs = readWallMs();
      let wallDelta = 0;
      if (wallMs > 0 && lastStepWallMs > 0 && wallMs > lastStepWallMs) {
        wallDelta = Math.min((wallMs - lastStepWallMs) / 1000, 5.0);
      } else if (wallMs > 0 && lastStepWallMs === 0 && simClockSec === 0) {
        lastStepWallMs = wallMs;
      }
      const next = simClockSec + wallDelta;
      lastObservedSec = Math.max(lastObservedSec, next);
      return lastObservedSec;
    }

    function pruneSwitchWindow(nowSec) {
      while (switchTimestamps.length && nowSec - switchTimestamps[0] > DIZZY_WINDOW_SEC) {
        switchTimestamps.shift();
      }
    }

    function layoutProp(framing, camOverride) {
      props.layoutProp(framing, camOverride, { accentHex, phoneFaceDown });
    }

    const fingerScratch = {};
    function syncPhoneToHand(palmProbeOrHandPos) {
      const input = typeof palmProbeOrHandPos === "function" ? (phoneHoldWeight > 0.01 ? palmProbeOrHandPos() : null) : palmProbeOrHandPos;
      props.syncPhoneToHand(input, phoneHoldWeight);
    }
    // Phone-typing right index: closed-loop quaternion IK over the FK pose (vrm-phone-tap.js).
    let tapArm = null;
    function applyArmIK(vrm, THREE, dt) {
      if (!tapArm && (phoneTypingWeight < 0.002 || !C.vrmPhoneTap?.createPhoneTapArm)) return false;
      tapArm ||= C.vrmPhoneTap.createPhoneTapArm(THREE);
      return !!tapArm?.apply(vrm, props.getMetrics().palmGrip, phoneTypingWeight, dt);
    }

    function advanceRhythm(dt, activity, hovered) {
      if (activity !== lastActivity) {
        if (activity === "working") {
          phase = "typing";
          phaseTimer = 2.4;
        } else if (activity === "idle" && lastActivity !== "idle") {
          phase = "reading";
          phaseTimer = 1.6;
        }
        lastActivity = activity;
      }

      if (overrideBeat !== "auto") {
        if (overrideBeat === "glance-up") phase = "glance-up";
        else if (overrideBeat === "typing" || overrideBeat === "working") phase = "typing";
        else phase = "reading";
        return;
      }

      if (activity === "sleepy" || activity === "reaction") {
        phase = "reading";
        timeSinceGlance = 0;
        return;
      }

      if (activity === "working") {
        timeSinceGlance = 0;
        phaseTimer -= dt;
        if (phaseTimer <= 0) {
          phaseCycle++;
          const r = hashPhase(phaseCycle);
          if (phase === "typing") {
            phase = "reading";
            phaseTimer = 0.55 + r * 0.60;
          } else {
            phase = "typing";
            phaseTimer = 1.85 + r * 1.55;
          }
        }
        return;
      }

      if (hovered) {
        if (phase !== "glance-up") glanceTiltDir = -glanceTiltDir;
        phase = "glance-up";
        timeSinceGlance = 0;
        phaseTimer = 0.45;
        return;
      }

      if (phase === "glance-up") {
        phaseTimer -= dt;
        if (phaseTimer <= 0) {
          phaseCycle++;
          phase = "typing";
          phaseTimer = 1.4 + hashPhase(phaseCycle) * 1.0;
          timeSinceGlance = 0;
          nextGlanceInterval = (7.4 + hashPhase(phaseCycle + 17) * 3.2) / moodProfile.glanceFreqScale;
        }
        return;
      }

      timeSinceGlance += dt * moodProfile.glanceFreqScale;
      if (timeSinceGlance >= nextGlanceInterval) {
        phaseCycle++;
        glanceTiltDir = -glanceTiltDir;
        phase = "glance-up";
        phaseTimer = 2.4 + hashPhase(phaseCycle + 31) * 0.55;
        timeSinceGlance = 0;
        return;
      }

      phaseTimer -= dt;
      if (phaseTimer <= 0) {
        phaseCycle++;
        const r = hashPhase(phaseCycle);
        if (phase === "typing") {
          phase = "reading";
          phaseTimer = (2.5 + r * 2.1) * moodProfile.gazeHoldScale;
        } else {
          phase = "typing";
          phaseTimer = 1.25 + r * 1.15;
        }
      }
    }

    function enterBrowse() {
      phoneFaceDown = false;
      phoneMode = "browse";
      phoneAnimElapsed = 0;
      browseCycle++;
      scrollBurstElapsed = -1;
      scrollTimer = 1.2 + hashPhase(browseCycle * 3 + 11) * 1.0;
      yawnElapsed = -1;
      yawnCycle++;
      yawnTimer = YAWN_INTERVAL_MIN + hashPhase(yawnCycle * 5 + 2) * YAWN_INTERVAL_SPAN;
    }

    // Browse timelines: scroll flick bursts and the yawn schedule. A yawn waits
    // out speech and urgent alerts, and one already playing fades out early.
    function stepBrowse(dt, ctx) {
      const quiet = !ctx.speaking && !ctx.urgent;
      if (scrollBurstElapsed < 0) {
        scrollTimer -= dt;
        if (scrollTimer <= 0) {
          browseCycle++;
          scrollBurstFlicks = hashPhase(browseCycle * 3 + 1) < 0.55 ? 1 : 2;
          scrollAmp = 0.8 + hashPhase(browseCycle * 3 + 2) * 0.4;
          scrollBurstElapsed = 0;
        }
      } else {
        scrollBurstElapsed += dt;
        if (scrollBurstElapsed >= scrollBurstFlicks * (BROWSE_FLICK_DURATION + BROWSE_FLICK_GAP) - BROWSE_FLICK_GAP) {
          scrollBurstElapsed = -1;
          scrollTimer = 2.5 + hashPhase(browseCycle * 3 + 3) * 2.5;
        }
      }
      if (yawnElapsed < 0) {
        yawnTimer -= dt;
        if (yawnTimer <= 0) {
          if (quiet) {
            yawnElapsed = 0;
            yawnDuration = YAWN_DURATION_MIN + hashPhase(yawnCycle * 5 + 4) * YAWN_DURATION_SPAN;
          } else {
            yawnTimer = 3;
          }
        }
      } else {
        yawnElapsed += dt;
        if (!quiet || yawnElapsed >= yawnDuration) {
          yawnElapsed = -1;
          yawnCycle++;
          yawnTimer = YAWN_INTERVAL_MIN + hashPhase(yawnCycle * 5 + 2) * YAWN_INTERVAL_SPAN;
        }
      }
    }

    function resetBrowseTimelines() {
      scrollBurstElapsed = -1;
      yawnElapsed = -1;
    }

    // Yawn envelope: ease in over the first 35%, hold to 70%, ease out.
    function yawnShape(u) {
      if (!(u >= 0) || u >= 1) return 0;
      if (u < 0.35) return smooth01(u / 0.35);
      if (u < 0.70) return 1;
      return smooth01((1 - u) / 0.30);
    }

    function step(ctx) {
      const dt = Number.isFinite(ctx.dt) && ctx.dt > 0 ? Math.min(ctx.dt, 0.2) : 0.016;
      const elapsed = Number.isFinite(ctx.elapsed) ? ctx.elapsed : 0;
      const hovered = explicitHover !== null ? explicitHover : !!ctx.hover;
      if (ctx.modalDim && breakoutMode !== "docked") abortBreakout("modal-open");

      simClockSec += dt;
      const wallMs = readWallMs();
      // Wall-clock delta keeps timed choreography (swap, breakout) on schedule
      // when slow frames make the stage clamp dt.
      const wallDt = wallMs > 0 && lastStepWallMs > 0 && wallMs > lastStepWallMs ? (wallMs - lastStepWallMs) / 1000 : 0;
      const clockDt = wallDt > dt ? Math.min(wallDt, 0.25) : dt;
      if (wallMs > 0) lastStepWallMs = wallMs;
      lastObservedSec = Math.max(lastObservedSec, simClockSec);
      pruneSwitchWindow(lastObservedSec);

      let activity = classifyActivity(ctx);
      if (overrideBeat === "working") activity = "working";
      else if (overrideBeat === "sleepy") activity = "sleepy";
      else if (overrideBeat !== "auto") activity = "idle";

      if (overrideBeat === "auto") {
        if (knockKind) {
          knockElapsed += dt;
          if (knockElapsed >= knockDuration) {
            knockKind = "";
            knockElapsed = 0;
            knockDuration = 0;
          }
        }
        if (phoneMode === "pickup" || phoneMode === "putdown" || phoneMode === "facedown-merong") {
          phoneAnimElapsed += dt;
          if (phoneMode === "pickup" && phoneAnimElapsed >= 0.45) {
            phoneMode = "typing";
            phoneAnimElapsed = 0;
          } else if (phoneMode === "putdown" && phoneAnimElapsed >= (sentinelDurations.phone_putdown || PHONE_PUTDOWN_DURATION)) {
            phoneMode = phoneUnreadAgent > 0 ? "buzz" : "desk";
            phoneAnimElapsed = 0;
          } else if (phoneMode === "facedown-merong" && phoneAnimElapsed >= PHONE_MERONG_DURATION) {
            phoneMode = phoneUnreadAgent > 0 ? "buzz" : "desk";
            phoneAnimElapsed = 0;
          }
        }
        if (phoneSnapHeld === false && (phoneMode === "pickup" || phoneMode === "typing") && !C.reflex?.isPhoneHoldActive?.()) {
          phoneUnconfirmedElapsed += dt;
          if (phoneUnconfirmedElapsed >= PHONE_UNCONFIRMED_GRACE) {
            phoneMode = phoneFaceDown ? "facedown-merong" : "putdown";
            phoneAnimElapsed = 0;
            phoneUnconfirmedElapsed = 0;
          }
        } else {
          phoneUnconfirmedElapsed = 0;
        }
        // An inactive session idles on the phone. Messenger, buzz, urgent
        // alerts, knocks, dizzy, swaps and breakouts all outrank it; when it
        // loses, the phone goes back down and the higher beat takes over.
        const browseOk = ctx.sessionInactive === true && !ctx.urgent && !knockKind && dizzyPhase === "none" &&
          !swapActive && !swapDeferred && !breakoutActive && activity !== "sleepy" && activity !== "reaction";
        if (phoneMode === "desk" && browseOk && phoneUnreadAgent === 0 && phoneSnapHeld !== true) {
          enterBrowse();
        } else if (phoneMode === "browse" && !browseOk) {
          phoneMode = "putdown";
          phoneAnimElapsed = 0;
        }
        if (phoneMode === "browse") {
          phoneAnimElapsed += dt;
          stepBrowse(dt, ctx);
        } else {
          resetBrowseTimelines();
        }
        if (dizzyPhase !== "none") {
          dizzyElapsed += dt;
          if (dizzyPhase === "sway" && dizzyElapsed >= DIZZY_SWAY_DURATION) {
            dizzyPhase = "recover";
            dizzyElapsed = 0;
            if (accentHex !== targetAccentHex) {
              accentHex = targetAccentHex;
              props.applyAccentVisuals(accentHex, false);
            }
          } else if (dizzyPhase === "recover" && dizzyElapsed >= DIZZY_RECOVER_DURATION) {
            dizzyPhase = "none";
            dizzyElapsed = 0;
            dizzyCooldownUntil = lastObservedSec + DIZZY_COOLDOWN_SEC;
            phase = "typing";
            phaseTimer = 1.8;
            // The dizzy spell interrupted the fetch: dive for the new laptop now
            // (or once a knock / phone beat that took over has cleared).
            if (laptopSeed !== props.getLaptopSeed()) {
              if (swapBlocked()) swapDeferred = true;
              else beginSwap();
            }
          }
        } else if (swapBlocked()) {
          // Park the fetch until the interrupt clears.
          if (swapActive) parkSwap();
        } else if (swapDeferred && !swapActive) {
          swapDeferred = false;
          if (laptopSeed !== props.getLaptopSeed()) beginSwap();
          else if (accentHex !== targetAccentHex) {
            accentHex = targetAccentHex;
            props.applyAccentVisuals(accentHex, false);
          }
        } else if (swapActive) {
          swapElapsed += clockDt;
          if (!swapSwitchedColor && swapElapsed >= swapOutDuration) {
            // Trough: the old laptop is below the desk edge, so the new chassis,
            // colorway, stickers and accent swap in without a visible pop.
            swapSwitchedColor = true;
            accentHex = targetAccentHex;
            props.applyAccentVisuals(accentHex, false);
            props.applyLaptopVariant(laptopSeed);
          }
          const totalDur = swapOutDuration + SWAP_IN_DURATION + SWAP_SETTLE_DURATION;
          if (swapElapsed >= totalDur) {
            swapActive = false;
            swapElapsed = 0;
            swapOutDuration = SWAP_OUT_DURATION;
            phase = "typing";
            phaseTimer = 1.8;
          }
        }
      }

      const forcedSwapOut = overrideBeat === "swap-out";
      const forcedSwapIn = overrideBeat === "swap-in";
      const forcedDizzy = overrideBeat === "dizzy";
      const forcedDizzyShake = overrideBeat === "dizzy-shake";
      const forcedDizzyRecover = overrideBeat === "dizzy-recover";
      const forcedKnockStartle = overrideBeat === "knock-startle";
      const forcedWakeupJolt = overrideBeat === "wakeup-jolt";
      const forcedAnnoyedTap = overrideBeat === "annoyed-tap";
      const forcedPhoneBuzz = overrideBeat === "phone-buzz";
      const forcedPhonePickup = overrideBeat === "phone-pickup";
      const forcedPhoneTyping = overrideBeat === "phone-typing";
      const forcedPhonePutdown = overrideBeat === "phone-putdown";
      const forcedPhoneMerong = overrideBeat === "phone-facedown-merong";
      const forcedPhoneBrowse = overrideBeat === "phone-browse";

      const inDizzySway = forcedDizzy || (overrideBeat === "auto" && dizzyPhase === "sway");
      const inDizzyShake = forcedDizzyShake || (overrideBeat === "auto" && dizzyPhase === "recover" && dizzyElapsed < DIZZY_RECOVER_DURATION * 0.48);
      const inDizzyRecover = forcedDizzyRecover || (overrideBeat === "auto" && dizzyPhase === "recover" && dizzyElapsed >= DIZZY_RECOVER_DURATION * 0.48);
      const inAnyDizzy = inDizzySway || inDizzyShake || inDizzyRecover;

      const activeKnockKind = forcedKnockStartle ? "knock-startle"
        : forcedWakeupJolt ? "wakeup-jolt"
          : forcedAnnoyedTap ? "annoyed-tap"
            : (overrideBeat === "auto" ? knockKind : "");
      const inAnyKnock = !inAnyDizzy && !!activeKnockKind;
      const gentleKnock = inAnyKnock && activeKnockKind === "knock-startle";
      const bodyKnock = inAnyKnock && !gentleKnock;

      const activePhoneStage = forcedPhoneBuzz ? "buzz"
        : forcedPhonePickup ? "pickup"
          : forcedPhoneTyping ? "typing"
            : forcedPhonePutdown ? "putdown"
              : forcedPhoneMerong ? "facedown-merong"
                : forcedPhoneBrowse ? "browse"
                  : (overrideBeat === "auto" ? phoneMode : "desk");
      const inPhoneAction = !inAnyDizzy && !bodyKnock && activePhoneStage !== "desk";
      const inSwap = !inAnyDizzy && !bodyKnock && !inPhoneAction && (forcedSwapOut || forcedSwapIn || (overrideBeat === "auto" && swapActive));

      if (!inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap) {
        advanceRhythm(dt, activity, hovered);
      }

      const wantPhoneHold = !inAnyDizzy && !bodyKnock && (
        activePhoneStage === "pickup" || activePhoneStage === "typing" || activePhoneStage === "browse" ||
        (activePhoneStage === "facedown-merong" && !forcedPhoneMerong && phoneAnimElapsed < PHONE_MERONG_DURATION * 0.48)
      );
      const wantPhoneTyping = !inAnyDizzy && !bodyKnock && activePhoneStage === "typing";
      const wantPhoneMerong = !inAnyDizzy && !bodyKnock && activePhoneStage === "facedown-merong";
      const wantKnockJolt = inAnyKnock && activeKnockKind === "wakeup-jolt";
      const wantAnnoyedTap = activeKnockKind === "annoyed-tap";

      const wantGlance = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && (overrideBeat === "glance-up" || (overrideBeat === "auto" && activity === "idle" && (hovered || phase === "glance-up")));
      const wantSleepy = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && activity === "sleepy";
      const wantReaction = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && activity === "reaction";
      const wantWorking = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && activity === "working";
      const wantTyping = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && !wantGlance && !wantSleepy && !wantReaction && (
        overrideBeat === "typing" ||
        overrideBeat === "working" ||
        (overrideBeat === "auto" && phase === "typing")
      );

      const moodDrowsyTarget = (!inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && overrideBeat === "auto" && (activity === "idle" || activity === "working") && !hovered && moodProfile.drowsy)
        ? moodProfile.drowsyWeight * (activity === "idle" ? 0.78 : 0.48) : 0;

      typingWeight = damp(typingWeight, wantTyping ? 1 : 0, wantTyping ? 6.5 : 10.0, dt);
      glanceWeight = damp(glanceWeight, wantGlance ? 1 : 0, wantGlance ? 5.8 : 5.2, dt);
      sleepyWeight = damp(sleepyWeight, wantSleepy ? 1 : moodDrowsyTarget, 3.6, dt);
      reactionWeight = damp(reactionWeight, wantReaction ? 1 : 0, 8.0, dt);
      workingWeight = damp(workingWeight, wantWorking ? 1 : 0, 5.2, dt);
      swapWeight = damp(swapWeight, inSwap ? 1 : 0, inSwap ? 11.0 : 8.5, dt);
      const isWorking = overrideBeat === "auto" && activity === "working";
      if (isWorking && !dirWasWorking && !dirFresh && !inSwap) workingDir = V.variantDir(dirBag.next());
      if (isWorking && !inSwap) dirFresh = false;
      dirWasWorking = isWorking;
      // Left/center/right variants live ONLY in evalSwapBeat (swapProfile(swapDir): laptop
      // pull-out from / stow below). Working/idle/interrupts keep zero direction weight.
      dirWeight = 0;
      dizzyWeight = damp(dizzyWeight, inDizzySway ? 1 : 0, inDizzySway ? 7.5 : 9.0, dt);
      phoneHoldWeight = damp(phoneHoldWeight, wantPhoneHold ? 1 : 0, wantPhoneHold ? 8.5 : 9.5, dt);
      phoneTypingWeight = damp(phoneTypingWeight, wantPhoneTyping ? 1 : 0, 8.0, dt);
      phoneMerongWeight = damp(phoneMerongWeight, wantPhoneMerong ? 1 : 0, 9.5, dt);
      knockJoltWeight = inAnyKnock && !wantKnockJolt ? 0 : damp(knockJoltWeight, wantKnockJolt ? 1 : 0, wantKnockJolt ? 16 : 9, dt);
      annoyedTapWeight = damp(annoyedTapWeight, wantAnnoyedTap ? 1 : 0, 10.0, dt);

      // Step monotonic phase accumulators with mood-scaled cadence (zero phase jump on rate shift).
      const cadence = moodProfile.cadenceScale;
      const phases = phaseClock.step(dt, {
        // Winded panting after the dizzy spin / deep fetch (faster breath).
        breath: Math.max(0.55, (1.42 - sleepyWeight * 0.42 + workingWeight * 0.14 + dizzyWeight * 1.9 + Math.abs(duckWeight) * 0.9) * cadence),
        sway: 0.68 * (0.85 + cadence * 0.15),
        idleRoll: 0.48 * cadence,
        sleepyNod: 0.82,
        typing: (6.2 + workingWeight * 3.4) * cadence,
        readingA: (wantWorking ? 1.55 : 0.88) * moodProfile.scanSteadiness,
        readingB: (wantWorking ? 2.8 : 1.45) * moodProfile.scanSteadiness,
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
        Math.sin(phases.readingB + 1.1) * 0.18) * moodProfile.scanSteadiness;
      if (overrideBeat === "reading-left") readingScan = -0.82;
      else if (overrideBeat === "reading-right") readingScan = 0.82;

      const screenYaw = readingScan * 8.6 * DEG + gx * 3.5 * DEG;
      const screenPitch = (5.6 + workingWOffset(workingWeight)) * DEG + gy * 1.8 * DEG;
      const glanceYaw = gx * 4.5 * DEG;
      const glancePitch = -1.8 * DEG + gy * 2.2 * DEG;
      const reactionYaw = gx * 11 * DEG;
      const reactionPitch = gy * 7 * DEG;

      let wantHeadYaw = screenYaw * (1 - glanceWeight) + glanceYaw * glanceWeight;
      let wantHeadPitch = screenPitch * (1 - glanceWeight) + glancePitch * glanceWeight;
      let extraHeadRoll = 0;
      let swapSweep = 0;
      if (reactionWeight > 0.01) {
        wantHeadYaw = wantHeadYaw * (1 - reactionWeight) + reactionYaw * reactionWeight;
        wantHeadPitch = wantHeadPitch * (1 - reactionWeight) + reactionPitch * reactionWeight;
      }
      if (sleepyWeight > 0.01) {
        wantHeadYaw *= (1 - sleepyWeight * 0.82);
        wantHeadPitch *= (1 - sleepyWeight * 0.85);
      }

      const eyeYawScreen = readingScan * 13.0 * DEG + gx * 6 * DEG;
      const eyePitchScreen = -9.5 * DEG;
      const eyeYawGlance = gx * 8 * DEG;
      const eyePitchGlance = 1.5 * DEG - gy * 4 * DEG;
      const eyeYawReaction = gx * 22 * DEG;
      const eyePitchReaction = -gy * 14 * DEG;

      let eyeYaw = eyeYawScreen * (1 - glanceWeight) + eyeYawGlance * glanceWeight;
      let eyePitch = eyePitchScreen * (1 - glanceWeight) + eyePitchGlance * glanceWeight;
      if (reactionWeight > 0.01) {
        eyeYaw = eyeYaw * (1 - reactionWeight) + eyeYawReaction * reactionWeight;
        eyePitch = eyePitch * (1 - reactionWeight) + eyePitchReaction * reactionWeight;
      }
      if (sleepyWeight > 0.01) {
        eyeYaw *= (1 - sleepyWeight * 0.85);
        eyePitch = eyePitch * (1 - sleepyWeight) + (-12 * DEG) * sleepyWeight;
      }

      // Thinking (fx "ponder" / gaze "up"): open eyes roll up and dart side to
      // side with short holds instead of reading the screen; the head lifts
      // and follows a little so the look still reads at rail size.
      const thinkingCue = overrideBeat === "auto" && (ctx.beat?.fx === "ponder" || ctx.beat?.gaze === "up" || activity === "thinking");
      const wantThink = thinkingCue && !inAnyDizzy && !inAnyKnock && !inPhoneAction && !inSwap && !wantSleepy && !wantReaction;
      thinkWeight = damp(thinkWeight, wantThink ? 1 : 0, 4.0, dt);
      if (thinkWeight < 1e-3 && !wantThink) thinkWeight = 0;
      if (thinkWeight > 0) {
        thinkHold -= dt;
        if (thinkHold <= 0) {
          thinkCycle++;
          thinkSide = -thinkSide;
          thinkYawGoal = thinkSide * (6 + hashPhase(thinkCycle * 7 + 3) * 6) * DEG;
          thinkPitchGoal = (13 + hashPhase(thinkCycle * 7 + 1) * 5) * DEG;
          thinkHold = 0.6 + hashPhase(thinkCycle * 7 + 5) * 0.8 + 0.3;
        }
        thinkYaw = damp(thinkYaw, thinkYawGoal, 5.5, dt);
        thinkPitch = damp(thinkPitch, thinkPitchGoal, 3.0, dt);
        eyeYaw += (thinkYaw - eyeYaw) * thinkWeight;
        eyePitch += (thinkPitch - eyePitch) * thinkWeight;
        wantHeadPitch += (-6 * DEG - wantHeadPitch) * thinkWeight;
        wantHeadYaw += thinkYaw * 0.35 * thinkWeight;
        extraHeadRoll += thinkYaw * 0.18 * thinkWeight;
      } else {
        thinkHold = 0;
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
          dizzyElapsed, recoverDur: DIZZY_RECOVER_DURATION, elapsed, gx, baseScale, baseVisH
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
        const outDur = forcedSwapOut || forcedSwapIn ? SWAP_OUT_DURATION : swapOutDuration;
        const res = evalSwapBeat({
          forcedSwapOut, forcedSwapIn, outDur, inDur: SWAP_IN_DURATION, settleDur: SWAP_SETTLE_DURATION,
          swapElapsed, swapDir, swapStartPose, gx, baseScale, baseVisH,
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
      if (forcedSwapOut || forcedSwapIn) { duckWeight = duckGoal; reachWeight = reachGoal; }
      else { duckWeight = damp(duckWeight, duckGoal, 16.0, clockDt); reachWeight = damp(reachWeight, reachGoal, 14.0, clockDt); }
      if (Math.abs(duckWeight) < 1e-4) duckWeight = 0;
      if (reachWeight < 1e-4) reachWeight = 0;
      // An active or parked laptop swap waits for its own trough.
      if (laptopSeed !== props.getLaptopSeed() && !swapDeferred && !(swapActive && !swapSwitchedColor) && (!pm.hasLaptopProp || props.isLaptopHidden())) props.applyLaptopVariant(laptopSeed);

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
          knockElapsed, knockDuration, gx, knockX, knockY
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
      scrollFlick = 0;
      if (activePhoneStage === "browse" && scrollBurstElapsed >= 0) {
        const u = (scrollBurstElapsed % (BROWSE_FLICK_DURATION + BROWSE_FLICK_GAP)) / BROWSE_FLICK_DURATION;
        if (u < 1) scrollFlick = Math.sin(Math.PI * u) ** 2 * scrollAmp;
      }
      // Yawn: head tips back, eyes ease shut, mouth opens; the damped envelope
      // also fades an interrupted yawn out instead of snapping it.
      const yawnGoal = activePhoneStage === "browse" && yawnElapsed >= 0 ? yawnShape(yawnElapsed / yawnDuration) : 0;
      yawnEnv = damp(yawnEnv, yawnGoal, 10.0, dt);
      if (yawnEnv < 1e-3 && yawnGoal === 0) yawnEnv = 0;
      const yawnW = !inAnyDizzy && !inAnyKnock ? yawnEnv : 0;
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

      const phoneIsFacedownNow = forcedPhoneMerong
        ? true
        : (activePhoneStage === "facedown-merong" && phoneAnimElapsed >= PHONE_MERONG_DURATION * 0.48) ||
          (activePhoneStage === "desk" && phoneFaceDown);
      const { phoneTarget, targetPhoneGlow, targetBuzzRingAlpha } = evalPhonePropTarget({
        activePhoneStage, wantPhoneHold, wantPhoneTyping, phoneIsFacedownNow,
        elapsed, phases, basePos, baseScale, baseVisH, baseVisHalfW, phoneBasePos, lidTopWorldY, phoneRestPos: pm.phoneRestPos
      });
      // No persistent work-side slide/yaw (dirOff stays 0); swap trough comes from evalSwapBeat.
      V.laptopDirOffset(0, baseScale, pm.dirDxMax, dirOff);
      targetOffset.dx += dirOff.dx; targetOffset.ry += dirOff.ry;
      if (!wantPhoneHold) phoneTarget.x += dirOff.dx;

      const keyFlicker = (Math.sin(phases.flickerA) * 0.5 + Math.sin(phases.flickerB + 1.2) * 0.5) * 0.016 * typingWeight;
      let targetGlow = 0.13 + keyFlicker * 0.5;
      if (wantSleepy) targetGlow = 0.03;
      else if (wantWorking) targetGlow = 0.24 + keyFlicker;
      else if (wantGlance) targetGlow = 0.12;
      else if (wantReaction) targetGlow = 0.11;
      targetGlow *= glowMultiplier;

      const emblemTarget = wantSleepy ? 0.26 : (inDizzySway ? 0.42 : (wantWorking ? 0.96 : 0.88));

      props.updateVisuals({
        dt, elapsed, accentHex, targetOffset, immediateOffset,
        phoneTarget, targetPhoneGlow, targetBuzzRingAlpha, targetGlow, emblemTarget
      });

      // Step eye micro-saccades + single/double blink and live breakout choreography.
      const allowEyeSaccade = overrideBeat === "auto" && !inAnyDizzy && !wantSleepy && !inAnyKnock && !wantPhoneMerong;
      const allowEyeBlink = !wantSleepy && !inDizzySway && !inDizzyShake && !inAnyKnock && !wantPhoneMerong && activePhoneStage !== "buzz";
      const eyeState = eyeBehavior.step(dt, {
        allowSaccade: allowEyeSaccade,
        allowBlink: allowEyeBlink,
        focus: moodProfile.mood.focus,
        energy: moodProfile.mood.energy,
        stress: moodProfile.mood.stress
      });
      eyeYaw += eyeState.saccadeYaw;
      eyePitch += eyeState.saccadePitch;

      const allowIdleRoam = overrideBeat === "auto" && activity === "idle" && !hovered &&
        !inAnyDizzy && !inAnyKnock && !inPhoneAction && !inSwap && !ctx.modalDim && !ctx.disableIdleRoam;
      const br = breakout.step(dt, { allowIdleRoam, clockDt: wallDt, duckDy: -Math.max(0, duckWeight) * baseVisH * DUCK_DROP, duckDz: -duckWeight * baseScale * 0.15 });
      breakoutMode = br.mode;
      breakoutActive = br.active;
      // Seated hands stay on the desk through pauses between keystrokes. The
      // rail-alert peek is a seated torso lean, so its hands stay on the keys
      // (avatar.js pins them there with the desk arm lock).
      const awayFromDesk = Math.max(phoneHoldWeight, annoyedTapWeight, sleepyWeight, dizzyWeight, knockJoltWeight, swapWeight,
        br.active && br.reason !== "rail-alert" ? 1 : 0);
      keyboardW = damp(keyboardW, 1 - awayFromDesk, 12, dt);

      // Critically damped spring follower for head yaw/pitch/roll (snapped on forced beats).
      const headGoal = { yaw: wantHeadYaw, pitch: wantHeadPitch, roll: extraHeadRoll };
      const headLive = (overrideBeat !== "auto" && snapHeadNextFrame)
        ? headSpring.snap(headGoal)
        : headSpring.step(headGoal, gentleKnock ? 14 : inAnyKnock ? 24 : 16, dt);
      snapHeadNextFrame = false;

      if (targetActionFxKind) actionFxKind = targetActionFxKind;
      actionFxAlpha = damp(actionFxAlpha, targetActionFxAlpha, targetActionFxAlpha > actionFxAlpha ? 14.0 : 10.0, dt);
      if (actionFxAlpha < 0.01) {
        actionFxAlpha = 0;
        if (!targetActionFxKind) actionFxKind = "";
      }

      dizzyFxAlpha = forcedDizzy ? 1.0 : damp(dizzyFxAlpha, targetDizzyFxAlpha, targetDizzyFxAlpha > dizzyFxAlpha ? 10.0 : 12.0, dt);
      if (dizzyFxAlpha < 0.002) dizzyFxAlpha = 0;

      if (!exprOverlay) {
        if (overrideBeat === "sleepy") {
          exprOverlay = { mode: "sleepy", blink: 0.92, relaxed: 0.44, happy: 0.0 };
        } else if (activity === "idle" || activity === "working") {
          const baseHappy = Math.min(0.25, Math.max(activity === "working" ? 0.08 : 0.15, moodProfile.smileBias));
          const baseRelaxed = (activity === "working" ? 0.06 : 0.08) + moodProfile.postureSoftening * 0.06;
          exprOverlay = {
            mode: wantGlance ? "glance-up" : activity,
            happy: clamp(baseHappy * (1 - glanceWeight) + 0.42 * glanceWeight, 0, 1),
            relaxed: clamp(baseRelaxed * (1 - glanceWeight) + 0.14 * glanceWeight, 0, 1),
            allowBlink: true,
            autoBlink: eyeState.blink,
            lidDroop: moodProfile.lidDroop * (1 - glanceWeight)
          };
        }
      } else if (exprOverlay.allowBlink) {
        exprOverlay.autoBlink = eyeState.blink;
      }

      const boneTargets = computeCoLeadTargets({
        elapsed, phases, moodProfile, breakoutPose: br.poseDelta,
        typingWeight, glanceWeight, sleepyWeight, reactionWeight, workingWeight,
        swapSweep, swapWeight, dizzyWeight, dizzyTime, duckWeight, reachWeight, dirWeight: 0,
        phoneHoldWeight, phoneTypingWeight, phoneMerongWeight, phoneScroll: scrollFlick,
        knockJoltWeight, annoyedTapWeight,
        extraHeadRoll: headLive.roll,
        tiltDir: glanceTiltDir,
        headYaw: headLive.yaw,
        headPitch: headLive.pitch,
        headPitchCue: ctx.headPitchCue || 0,
        fingerOut: fingerScratch
      });

      const activeMode = overrideBeat !== "auto"
        ? overrideBeat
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

      const activeSentinel = activeKnockKind === "knock-startle" ? "knock_startle"
        : activeKnockKind === "wakeup-jolt" ? "wakeup_jolt"
          : activePhoneStage === "typing" ? "phone_typing"
            : activePhoneStage === "putdown" ? "phone_putdown"
              : activePhoneStage === "pickup" ? "phone_hold"
                : (!inAnyDizzy && !inAnyKnock && !inPhoneAction && !inSwap && wantWorking) ? "laptop_work"
                  : (!inAnyDizzy && !inAnyKnock && !inPhoneAction && !inSwap && !wantSleepy && !wantReaction) ? "idle" : "";

      const phoneHoldW = phoneHoldWeight * (1 - phoneMerongWeight);
      return {
        beat: activeMode, mode: activeMode, activeSentinel, activity, boneTargets,
        eyeYaw, eyePitch, eyeState, exprOverlay, screenGlow: props.getMetrics().screenGlow,
        typing: typingWeight > 0.35, glanceUp: glanceWeight > 0.35,
        keyboardW,
        swapActive: inSwap, swapProgress, dizzyActive: inAnyDizzy, dizzyFxAlpha, dizzyTime,
        actionFxKind, actionFxAlpha, breakoutActive, breakoutMode, breakout: br,
        mood: moodProfile.mood,
        phonePose: wantPhoneHold ? "held" : (activePhoneStage === "buzz" ? "buzz" : (phoneIsFacedownNow ? "facedown" : "desk")),
        phoneHoldW, phoneGazeW: phoneHoldW * (1 - knockMix) * (1 - yawnW * 0.7), phoneFaceDown: phoneIsFacedownNow, hover: hovered,
        sessionInactive: ctx.sessionInactive === true, phoneScroll: scrollFlick,
        yawnActive: yawnW > 0.02, yawnWeight: yawnW, browseMotionActive: browseMotionActive(), thinkingWeight: thinkWeight
      };
    }

    // Scroll flicks and yawns need full frame rate; arm it shortly before each.
    function browseMotionActive() {
      if (phoneMode !== "browse" || overrideBeat !== "auto") return false;
      return scrollBurstElapsed >= 0 || yawnElapsed >= 0 || yawnEnv > 0.005 ||
        scrollTimer <= BROWSE_MOTION_PREARM || yawnTimer <= BROWSE_MOTION_PREARM;
    }

    function setLaptopAccent(hex) {
      const norm = normalizeHexColor(hex);
      if (!norm) return accentHex;
      accentHex = norm;
      targetAccentHex = norm;
      accentId = findPaletteEntryByHex(norm)?.id || "custom";
      props.applyAccentVisuals(accentHex, true);
      return accentHex;
    }

    function setLaptopSeed(seed) {
      laptopSeed = Number.isFinite(seed) ? seed >>> 0 : 0;
      props.applyLaptopVariant(laptopSeed);
      return props.getMetrics().laptopLook;
    }

    function syncInitialSession(sessionId, meta) {
      const rid = typeof sessionId === "string" ? sessionId.trim() : "";
      if (!rid || activeSessionId) return getCoLeadState();
      activeSessionId = rid;
      activeSessionMeta = meta && typeof meta === "object" ? { ...meta } : null;
      const entry = sessionAccentForKey(rid);
      accentHex = entry.hex;
      targetAccentHex = entry.hex;
      accentId = entry.id;
      props.applyAccentVisuals(accentHex, true);
      laptopSeed = laptopSeedFor(rid, true);
      props.applyLaptopVariant(laptopSeed);
      dirBag.reset(rid, dirBag.getLast());
      return getCoLeadState();
    }

    function onSessionSwitch(sessionId, meta) {
      const rid = typeof sessionId === "string" ? sessionId.trim() : "";
      if (!rid) return { ...getCoLeadState(), swapped: false, dizzyTriggered: false };
      if (!activeSessionId) {
        syncInitialSession(rid, meta);
        return { ...getCoLeadState(), swapped: false, dizzyTriggered: false };
      }
      if (rid === activeSessionId) {
        if (meta && typeof meta === "object") {
          activeSessionMeta = { ...(activeSessionMeta || {}), ...meta };
        }
        return { ...getCoLeadState(), swapped: false, dizzyTriggered: false };
      }

      const nowSec = currentClockSec(meta?.nowMs);
      activeSessionId = rid;
      activeSessionMeta = meta && typeof meta === "object" ? { ...meta } : null;
      abortBreakout("session-switch");
      const entry = sessionAccentForKey(rid);
      targetAccentHex = entry.hex;
      accentId = entry.id;
      laptopSeed = laptopSeedFor(rid, false);

      pruneSwitchWindow(nowSec);
      switchTimestamps.push(nowSec);

      if (switchTimestamps.length >= DIZZY_TRIGGER_COUNT && dizzyPhase === "none" && nowSec >= dizzyCooldownUntil) {
        switchTimestamps.length = 0;
        parkSwap();
        swapDeferred = false;
        dizzyPhase = "sway";
        dizzyElapsed = 0;
        accentHex = targetAccentHex;
        props.applyAccentVisuals(accentHex, false);
        return { ...getCoLeadState(), swapped: false, dizzyTriggered: true };
      }

      if (dizzyPhase !== "none") {
        accentHex = targetAccentHex;
        props.applyAccentVisuals(accentHex, false);
        return { ...getCoLeadState(), swapped: false, dizzyTriggered: false };
      }

      if (swapBlocked()) {
        parkSwap();
        return { ...getCoLeadState(), swapped: false, swapDeferred: true, dizzyTriggered: false };
      }
      beginSwap();
      return { ...getCoLeadState(), swapped: true, dizzyTriggered: false };
    }

    // Knock and phone beats (like the dizzy spell) own the body, so the laptop
    // fetch waits: no on-desk look pop and no mid-flight swap-in snap. Idle
    // browsing is not such a beat: the swap ends it (putdown, then fetch).
    function swapBlocked() { return !!knockKind || (phoneMode !== "desk" && phoneMode !== "browse"); }

    function parkSwap() {
      swapActive = false;
      swapElapsed = 0;
      swapOutDuration = SWAP_OUT_DURATION;
      swapDeferred = true;
    }

    // Start (or restart mid-flight) the under-desk fetch from the live laptop pose;
    // a laptop already sunk part-way shortens the dive proportionally.
    function beginSwap() {
      swapDeferred = false;
      const pm = props.getMetrics();
      swapStartPose = { ...pm.liveLaptopOffset };
      swapStartPose.dx -= dirOff.dx; swapStartPose.ry -= dirOff.ry; // dirOff is 0 now
      const depthRatio = clamp(Math.abs(pm.liveLaptopOffset.dy) / Math.max(0.05, pm.baseVisH * 0.4), 0, 0.85);
      swapOutDuration = SWAP_OUT_DURATION * (1 - depthRatio * 0.45);
      swapDir = workingDir = V.variantDir(dirBag.next());
      dirFresh = true;
      swapActive = true;
      swapElapsed = 0;
      swapSwitchedColor = false;
    }

    function laptopSeedFor(rid, initial) {
      return typeof props.laptopSeedForSession === "function" ? props.laptopSeedForSession(rid, initial) : 0;
    }

    function zeroWeights() {
      typingWeight = glanceWeight = sleepyWeight = workingWeight = swapWeight = dizzyWeight = dizzyFxAlpha = 0;
      knockJoltWeight = annoyedTapWeight = phoneHoldWeight = phoneTypingWeight = phoneMerongWeight = duckWeight = reachWeight = dirWeight = 0;
    }

    // QA: pin the work side (left|center|right); null resumes the bag.
    function setWorkingDirOverride(v) {
      const n = dirBag.setOverride(v);
      if (n) swapDir = workingDir = V.variantDir(n);
      return n;
    }

    function setCoLeadBeat(beat) {
      if (beat === null || beat === undefined || beat === "") { overrideBeat = "auto"; return overrideBeat; }
      const key = String(beat).trim().toLowerCase();
      if (!VALID_BEATS.has(key)) return overrideBeat;
      overrideBeat = key;
      snapHeadNextFrame = true;
      if (key === "auto") {
        dizzyFxAlpha = dizzyPhase === "sway" ? 1 : 0;
        return overrideBeat;
      }
      if (key === "bleed" || key === "roam") {
        overrideBeat = "auto";
        triggerBreakout(key, { reason: "beat-" + key });
        return key;
      }
      zeroWeights();
      if (key === "glance-up") { glanceTiltDir = 1; glanceWeight = 1; }
      else if (key === "typing") typingWeight = 1;
      else if (key === "working") { typingWeight = 1; workingWeight = 1; dirWeight = 0; }
      else if (key === "sleepy") sleepyWeight = 1;
      else if (key === "reading-left" || key === "reading-right") typingWeight = 0.85;
      else if (key === "swap-out" || key === "swap-in") swapWeight = 1;
      else if (key === "dizzy") { dizzyWeight = 1; dizzyFxAlpha = 1; }
      else if (key === "dizzy-shake" || key === "dizzy-recover") dizzyFxAlpha = key === "dizzy-shake" ? 0.30 : 0;
      else if (key === "knock-startle" || key === "wakeup-jolt" || key === "annoyed-tap") {
        if (key === "knock-startle") knockX = knockY = undefined;
        knockJoltWeight = key === "wakeup-jolt" ? 1 : 0;
        annoyedTapWeight = key === "annoyed-tap" ? 1 : 0;
        actionFxKind = key === "knock-startle" ? "" : key;
        actionFxAlpha = actionFxKind ? 1 : 0;
      } else if (key.startsWith("phone-")) {
        phoneHoldWeight = (key === "phone-pickup" || key === "phone-typing" || key === "phone-browse") ? 1 : 0;
        phoneTypingWeight = key === "phone-typing" ? 1 : 0;
        phoneMerongWeight = key === "phone-facedown-merong" ? 1 : 0;
        phoneFaceDown = key === "phone-facedown-merong";
        actionFxKind = (key === "phone-buzz" || key === "phone-facedown-merong") ? key : "";
        actionFxAlpha = actionFxKind ? 1 : 0;
      }
      return overrideBeat;
    }

    function triggerKnock(opts = {}) {
      const nowSec = currentClockSec(opts?.nowMs);
      while (knockTimestamps.length && nowSec - knockTimestamps[0] > KNOCK_WINDOW_SEC) knockTimestamps.shift();
      const isSleepy = opts?.sleepy ?? (overrideBeat === "sleepy" || lastActivity === "sleepy");
      if (overrideBeat === "sleepy") overrideBeat = "auto";
      knockTimestamps.push(nowSec);
      knockCount = knockTimestamps.length;

      if (isSleepy) {
        knockTimestamps.length = 0; knockCount = 1; sleepyWeight = 0;
        lastActivity = "idle";
        knockKind = "wakeup-jolt"; knockElapsed = 0;
        knockDuration = sentinelDurations.wakeup_jolt || KNOCK_WAKEUP_DURATION;
        if (!breakoutActive) triggerBreakout("bleed", { reason: "knock-recoil", duration: knockDuration });
        return { kind: "wakeup_jolt", count: 1, wokeFromSleepy: true };
      }
      knockJoltWeight = 0;
      if (knockTimestamps.length >= KNOCK_ANNOYED_COUNT) {
        knockTimestamps.length = 0;
        knockKind = "annoyed-tap"; knockElapsed = 0; knockDuration = KNOCK_ANNOYED_DURATION;
        return { kind: "annoyed_tap", count: knockCount, wokeFromSleepy: false };
      }
      knockKind = "knock-startle"; knockElapsed = 0;
      knockX = Number.isFinite(opts?.dirX) ? clamp(opts.dirX, -1, 1) : undefined;
      knockY = Number.isFinite(opts?.dirY) ? clamp(opts.dirY, -1, 1) : 0;
      knockDuration = sentinelDurations.knock_startle || KNOCK_STARTLE_DURATION;
      return { kind: "knock_startle", count: knockCount, wokeFromSleepy: false };
    }

    function setSentinelDurations(map) {
      for (const k of Object.keys(sentinelDurations)) delete sentinelDurations[k];
      if (!map || typeof map !== "object") return;
      for (const [k, v] of Object.entries(map)) {
        if (Number.isFinite(v) && v >= 0.1 && v <= 30) sentinelDurations[k] = v;
      }
    }

    function triggerGesture(gestureName) {
      const g = typeof gestureName === "string" ? gestureName.trim().toLowerCase() : "";
      if (!g) return false;
      if (g === "phone_buzz") { phoneFaceDown = false; phoneMode = "buzz"; phoneAnimElapsed = 0; return true; }
      if (g === "phone_pickup") { phoneFaceDown = false; phoneMode = "pickup"; phoneAnimElapsed = 0; return true; }
      if (g === "phone_typing") { phoneFaceDown = false; phoneMode = "typing"; phoneAnimElapsed = 0; return true; }
      if (g === "phone_putdown") {
        if (phoneMode === "desk" || phoneMode === "buzz" || phoneMode === "putdown" || phoneMode === "browse") return true;
        phoneFaceDown = false; phoneMode = "putdown"; phoneAnimElapsed = 0; return true;
      }
      if (g === "phone_merong_facedown") {
        phoneFaceDown = true; phoneMode = "facedown-merong"; phoneAnimElapsed = 0;
        if (!breakoutActive) triggerBreakout("bleed", { reason: "merong-lean", duration: PHONE_MERONG_DURATION });
        return true;
      }
      if (g === "knock_startle") { knockKind = "knock-startle"; knockElapsed = 0; knockX = knockY = undefined; knockDuration = sentinelDurations.knock_startle || KNOCK_STARTLE_DURATION; return true; }
      if (g === "wakeup_jolt") { knockKind = "wakeup-jolt"; knockElapsed = 0; knockDuration = sentinelDurations.wakeup_jolt || KNOCK_WAKEUP_DURATION; return true; }
      if (g === "annoyed_tap") { knockKind = "annoyed-tap"; knockElapsed = 0; knockDuration = KNOCK_ANNOYED_DURATION; return true; }
      return false;
    }

    function setMood(rawMood) {
      moodProfile = Motion.deriveMoodProfile(rawMood);
      return { ...moodProfile.mood };
    }

    function triggerBreakout(mode, spec = {}) {
      const norm = mode === "roam" ? "roam" : (mode === "bleed" ? "bleed" : "docked");
      if (norm === "docked") { abortBreakout(spec?.reason || "docked"); return "docked"; }
      if (norm === "roam") breakout.triggerRoam(spec);
      else breakout.triggerBleed(spec);
      breakoutMode = norm;
      breakoutActive = true;
      return breakoutMode;
    }

    function abortBreakout(reason = "interrupted") {
      const was = breakout.abortBreakout(reason);
      breakoutMode = "docked";
      breakoutActive = false;
      return was;
    }

    function setPhoneState(snap) {
      if (!snap || typeof snap !== "object") return getCoLeadState();
      if (snap.mood && typeof snap.mood === "object") setMood(snap.mood);
      const prevState = phoneLastSnapState;
      const nextState = typeof snap.state === "string" && snap.state ? snap.state : "laptop_ambient";
      const nextPosture = typeof snap.posture === "string" && snap.posture ? snap.posture : "laptop";
      const unread = Number.isFinite(snap.unreadAgent) ? Math.max(0, snap.unreadAgent) : 0;
      const faceDown = !!snap.phoneFaceDown;
      phoneUnreadAgent = unread; phoneFaceDown = faceDown; phoneLastSnapState = nextState;
      phoneSnapHeld = nextState === "phone_active" || nextPosture === "phone";
      phoneUnconfirmedElapsed = 0;

      if (phoneSnapHeld) {
        if (phoneMode !== "pickup" && phoneMode !== "typing") { phoneMode = "pickup"; phoneAnimElapsed = 0; }
      } else if (unread > 0) {
        phoneMode = "buzz"; phoneAnimElapsed = 0;
      } else if (prevState === "phone_active" || phoneMode === "pickup" || phoneMode === "typing" || phoneMode === "buzz") {
        phoneMode = faceDown ? "facedown-merong" : "putdown"; phoneAnimElapsed = 0;
        if (faceDown && !breakoutActive) triggerBreakout("bleed", { reason: "merong-lean", duration: PHONE_MERONG_DURATION });
      }
      return getCoLeadState();
    }

    function setHover(flag) {
      explicitHover = flag === null || flag === undefined ? null : !!flag;
    }

    function setBreakoutState(mode) {
      const next = breakout.setManualMode(mode);
      breakoutMode = next;
      breakoutActive = next !== "docked";
      return breakoutActive;
    }

    function currentModeName() {
      if (overrideBeat !== "auto") return overrideBeat;
      if (dizzyPhase === "sway") return "dizzy";
      if (dizzyPhase === "recover") return "dizzy-recover";
      if (swapActive) {
        if (swapElapsed < swapOutDuration) return "swap-out";
        if (swapElapsed < swapOutDuration + SWAP_IN_DURATION) return "swap-in";
        return "swap-settle";
      }
      return phase;
    }

    function getCoLeadState() {
      const mode = currentModeName();
      const totalSwapDur = swapOutDuration + SWAP_IN_DURATION + SWAP_SETTLE_DURATION;
      const swapProg = overrideBeat === "swap-out" ? 0.22
        : overrideBeat === "swap-in" ? 0.56
          : swapActive ? clamp(swapElapsed / Math.max(0.05, totalSwapDur), 0, 1) : 0;
      const dizzyActiveNow = overrideBeat === "dizzy" || overrideBeat === "dizzy-shake" || overrideBeat === "dizzy-recover" || dizzyPhase !== "none";
      const dizzyProg = overrideBeat === "dizzy" ? 0.45
        : overrideBeat === "dizzy-shake" ? 0.84
          : overrideBeat === "dizzy-recover" ? 0.94
            : dizzyPhase === "sway" ? clamp(dizzyElapsed / DIZZY_TOTAL_DURATION, 0, 1)
              : dizzyPhase === "recover" ? clamp((DIZZY_SWAY_DURATION + dizzyElapsed) / DIZZY_TOTAL_DURATION, 0, 1) : 0;
      const pm = props.getMetrics();
      const brState = breakout.getState();
      return {
        mode, beat: mode, overrideBeat, activity: lastActivity, activeSessionId,
        typing: typingWeight > 0.35, typingWeight: Number(typingWeight.toFixed(3)),
        glanceUp: glanceWeight > 0.35, glanceWeight: Number(glanceWeight.toFixed(3)),
        sleepyWeight: Number(sleepyWeight.toFixed(3)), workingWeight: Number(workingWeight.toFixed(3)),
        hover: explicitHover === true,
        laptopAccent: accentHex, targetLaptopAccent: targetAccentHex, laptopAccentId: accentId,
        swapActive: overrideBeat === "swap-out" || overrideBeat === "swap-in" || swapActive, swapDeferred,
        swapProgress: Number(swapProg.toFixed(3)),
        laptopSeed, laptopVariant: pm.laptopLook?.variant || "", laptopColorway: pm.laptopLook?.colorway || "",
        laptopStickers: pm.laptopLook?.stickers?.length || 0, laptopHidden: props.isLaptopHidden(),
        duckWeight: Number(duckWeight.toFixed(3)),
        liveLaptopOffsetY: Number(pm.liveLaptopOffset.dy.toFixed(4)),
        liveLaptopOffsetX: Number(pm.liveLaptopOffset.dx.toFixed(4)),
        workingDir: V.variantName(workingDir), workingDirOverride: dirBag.getOverride(), swapDir,
        dirWeight: Number(dirWeight.toFixed(3)), laptopDirDx: Number(dirOff.dx.toFixed(4)), dirDxMax: Number((pm.dirDxMax || 0).toFixed(4)),
        dizzyActive: dizzyActiveNow,
        dizzyPhase: overrideBeat === "dizzy" ? "sway" : (overrideBeat === "dizzy-shake" || overrideBeat === "dizzy-recover") ? "recover" : dizzyPhase,
        dizzyProgress: Number(dizzyProg.toFixed(3)), dizzyFxAlpha: Number(dizzyFxAlpha.toFixed(3)),
        recentSwitchCount: switchTimestamps.length,
        screenGlow: Number(pm.screenGlow.toFixed(3)), hasLaptopProp: pm.hasLaptopProp, hasPhoneProp: pm.hasPhoneProp, phoneHidden: pm.phoneRestHidden === true,
        phoneMode: overrideBeat.startsWith("phone-") ? overrideBeat : phoneMode,
        phonePose: phoneHoldWeight > 0.35 ? "held" : (overrideBeat === "phone-buzz" || phoneMode === "buzz") ? "buzz" : (overrideBeat === "phone-facedown-merong" || phoneFaceDown) ? "facedown" : "desk",
        phoneFaceDown: overrideBeat === "phone-facedown-merong" ? true : phoneFaceDown,
        phoneScreenGlow: Number(pm.phoneScreenGlow.toFixed(3)),
        knockActive: !!knockKind || overrideBeat === "knock-startle" || overrideBeat === "wakeup-jolt" || overrideBeat === "annoyed-tap",
        knockKind: (overrideBeat === "knock-startle" || overrideBeat === "wakeup-jolt" || overrideBeat === "annoyed-tap") ? overrideBeat : knockKind,
        knockCount, knockJoltWeight: Number(knockJoltWeight.toFixed(3)),
        breakoutActive, breakoutMode, breakoutReason: brState.reason, breakoutPhase: brState.phase,
        breakoutAbortCount: brState.abortCount, breakoutLastAbortReason: brState.lastAbortReason,
        breakout: brState,
        mood: { ...moodProfile.mood },
        eyeBehavior: { blinkCount: eyeBehavior.state.blinkCount, doubleBlinkCount: eyeBehavior.state.doubleBlinkCount },
        laptopTopViewportPct: Number(pm.lidTopViewportPct.toFixed(2)),
        elbowViewportPct: pm.elbowViewportPct === null ? null : Number(pm.elbowViewportPct.toFixed(2)),
        keyboardBaseViewportPct: pm.keyboardBaseViewportPct === null ? null : Number(pm.keyboardBaseViewportPct.toFixed(2)),
        chinViewportPct: Number(pm.chinViewportPct.toFixed(2)),
        headViewportPct: Number(pm.headViewportPct.toFixed(2)),
        palmGrip: { mode: pm.palmGrip.mode, side: pm.palmGrip.side, weight: Number(pm.palmGrip.weight.toFixed(3)), screenFacing: Number(pm.palmGrip.screenFacing.toFixed(3)), phoneUpDot: Number(pm.palmGrip.phoneUpDot.toFixed(3)) },
        phoneTap: tapArm ? { ...tapArm.stats } : null,
        browseMotionActive: browseMotionActive(), yawnActive: yawnEnv > 0.02, yawnWeight: Number(yawnEnv.toFixed(3)),
        thinkingWeight: Number(thinkWeight.toFixed(3))
      };
    }

    return {
      layoutProp, step, syncPhoneToHand, applyArmIK, setLaptopAccent, setLaptopSeed, syncInitialSession, onSessionSwitch,
      setCoLeadBeat, setWorkingDirOverride, setHover, setBreakoutState, triggerBreakout, abortBreakout, setMood,
      triggerKnock, triggerGesture, setPhoneState, setSentinelDurations,
      setCalibration: props.setCalibration, getPropAnchorWorld: props.getPropAnchorWorld, getPhoneScreenWorld: props.getPhoneScreenWorld,
      readKeyboardWorld: props.readKeyboardWorld,
      getLaptopObject: props.getLaptopObject, projectLaptopBounds: props.projectLaptopBounds,
      getPropObjects: props.getPropObjects, getCoLeadState, debugState: getCoLeadState, dispose: props.dispose
    };
  }

  Object.assign(C, {
    createVrmCoLead,
    sessionAccentForKey,
    vrmCoLeadMath: {
      SESSION_ACCENT_PALETTE,
      sessionAccentForKey,
      computeCoLeadTargets,
      classifyActivity,
      mirrorLR,
      normalizeHexColor,
      dampAlpha
    }
  });
})(window.WsCompanion);
