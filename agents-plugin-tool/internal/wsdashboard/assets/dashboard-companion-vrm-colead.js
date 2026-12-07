(function (C) {
  "use strict";

  // Glass-Wall Co-Lead Choreography State Machine
  // (constants + shared state: dashboard-companion-vrm-colead-state.js; frame solver: dashboard-companion-vrm-colead-frame.js)

  const V = C.vrmVariants;
  const Motion = C.vrmMotion;
  const St = C.vrmCoLeadState;
  const { SESSION_ACCENT_PALETTE, normalizeHexColor, sessionAccentForKey, findPaletteEntryByHex, createCoLeadProps } = C.vrmCoLeadProps;
  const { VALID_BEATS, SWAP_OUT_DURATION, SWAP_IN_DURATION, SWAP_SETTLE_DURATION, DIZZY_WINDOW_SEC, DIZZY_TRIGGER_COUNT, DIZZY_SWAY_DURATION, DIZZY_RECOVER_DURATION, DIZZY_COOLDOWN_SEC, KNOCK_WINDOW_SEC, KNOCK_ANNOYED_COUNT, KNOCK_STARTLE_DURATION, KNOCK_WAKEUP_DURATION, KNOCK_ANNOYED_DURATION, PHONE_PUTDOWN_DURATION, PHONE_MERONG_DURATION, PHONE_UNCONFIRMED_GRACE } = C.vrmCoLeadState.K;
  const { clamp, dampAlpha, damp, mirrorLR, classifyActivity, computeCoLeadTargets } = C.vrmCoLeadPose;

  function createVrmCoLead(opts = {}) {
    const props = createCoLeadProps(opts);
    const S = St.createState(props, opts);
    const { breakout, dirBag, dirOff, switchTimestamps, knockTimestamps, sentinelDurations } = S;
    const kit = St.createKit(S);
    const { advanceRhythm, enterBrowse, stepBrowse, resetBrowseTimelines, getCoLeadState } = kit;
    const frame = C.vrmCoLeadFrame.createFrameSolver(S, kit);
    // Per-frame beat flags handed to the solver (reused; zero allocation per frame).
    const F = {};
    let sessionSwitchCallback = null;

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
        S.lastObservedSec = Math.max(S.lastObservedSec, sec);
        return S.lastObservedSec;
      }
      const wallMs = readWallMs();
      let wallDelta = 0;
      if (wallMs > 0 && S.lastStepWallMs > 0 && wallMs > S.lastStepWallMs) {
        wallDelta = Math.min((wallMs - S.lastStepWallMs) / 1000, 5.0);
      } else if (wallMs > 0 && S.lastStepWallMs === 0 && S.simClockSec === 0) {
        S.lastStepWallMs = wallMs;
      }
      const next = S.simClockSec + wallDelta;
      S.lastObservedSec = Math.max(S.lastObservedSec, next);
      return S.lastObservedSec;
    }

    function pruneSwitchWindow(nowSec) {
      while (switchTimestamps.length && nowSec - switchTimestamps[0] > DIZZY_WINDOW_SEC) {
        switchTimestamps.shift();
      }
    }

    function layoutProp(framing, camOverride) {
      props.layoutProp(framing, camOverride, { accentHex: S.accentHex, phoneFaceDown: S.phoneFaceDown });
    }

    function isScriptBaseOwned() {
      if (typeof opts?.isScriptOwningBase === "function") return !!opts.isScriptOwningBase();
      const live = C.stateMachine?.scriptOwnsBase?.();
      return live === null || live === undefined ? S.scriptOwnsBase : !!live;
    }

    function syncPhoneToHand(palmProbeOrHandPos) {
      if (isScriptBaseOwned()) {
        props.syncPhoneToHand(null, 0);
        props.applyPhoneTransform?.();
        return;
      }
      const input = typeof palmProbeOrHandPos === "function" ? (S.phoneHoldWeight > 0.01 ? palmProbeOrHandPos() : null) : palmProbeOrHandPos;
      props.syncPhoneToHand(input, S.phoneHoldWeight);
    }
    // Phone-typing right index: closed-loop quaternion IK over the FK pose (vrm-phone-tap.js).
    function applyArmIK(vrm, THREE, dt) {
      if (!S.tapArm && (S.phoneTypingWeight < 0.002 || !C.vrmPhoneTap?.createPhoneTapArm)) return false;
      S.tapArm ||= C.vrmPhoneTap.createPhoneTapArm(THREE);
      return !!S.tapArm?.apply(vrm, props.getMetrics().palmGrip, S.phoneTypingWeight, dt);
    }

    function step(ctx) {
      const dt = Number.isFinite(ctx.dt) && ctx.dt > 0 ? Math.min(ctx.dt, 0.2) : 0.016;
      const elapsed = Number.isFinite(ctx.elapsed) ? ctx.elapsed : 0;
      const hovered = S.explicitHover !== null ? S.explicitHover : !!ctx.hover;
      const scriptOwnsBase = ctx.scriptOwnsBase !== undefined ? !!ctx.scriptOwnsBase : isScriptBaseOwned();
      S.scriptOwnsBase = scriptOwnsBase;
      const suppressChoreography = scriptOwnsBase && S.overrideBeat === "auto";
      if (scriptOwnsBase && S.breakoutActive) breakout.easeOut?.("script-owned");
      if (ctx.modalDim && S.breakoutMode !== "docked") abortBreakout("modal-open");

      S.simClockSec += dt;
      const wallMs = readWallMs();
      // Wall-clock delta keeps timed choreography (swap, breakout) on schedule
      // when slow frames make the stage clamp dt.
      const wallDt = wallMs > 0 && S.lastStepWallMs > 0 && wallMs > S.lastStepWallMs ? (wallMs - S.lastStepWallMs) / 1000 : 0;
      const clockDt = wallDt > dt ? Math.min(wallDt, 0.25) : dt;
      if (wallMs > 0) S.lastStepWallMs = wallMs;
      S.lastObservedSec = Math.max(S.lastObservedSec, S.simClockSec);
      pruneSwitchWindow(S.lastObservedSec);

      let activity = classifyActivity(ctx);
      if (S.overrideBeat === "working") activity = "working";
      else if (S.overrideBeat === "sleepy") activity = "sleepy";
      else if (S.overrideBeat !== "auto") activity = "idle";

      if (suppressChoreography) {
        S.knockKind = "";
        S.knockElapsed = S.knockDuration = 0;
        S.phoneMode = "desk";
        S.phoneAnimElapsed = S.phoneUnconfirmedElapsed = 0;
        resetBrowseTimelines();
      } else if (S.overrideBeat === "auto") {
        if (S.knockKind) {
          S.knockElapsed += dt;
          if (S.knockElapsed >= S.knockDuration) {
            S.knockKind = "";
            S.knockElapsed = 0;
            S.knockDuration = 0;
          }
        }
        if (S.phoneMode === "pickup" || S.phoneMode === "putdown" || S.phoneMode === "facedown-merong") {
          S.phoneAnimElapsed += dt;
          if (S.phoneMode === "pickup" && S.phoneAnimElapsed >= 0.45) {
            S.phoneMode = "typing";
            S.phoneAnimElapsed = 0;
          } else if (S.phoneMode === "putdown" && S.phoneAnimElapsed >= (sentinelDurations.phone_putdown || PHONE_PUTDOWN_DURATION)) {
            S.phoneMode = S.phoneUnreadAgent > 0 ? "buzz" : "desk";
            S.phoneAnimElapsed = 0;
          } else if (S.phoneMode === "facedown-merong" && S.phoneAnimElapsed >= (sentinelDurations.phone_facedown_merong || PHONE_MERONG_DURATION)) {
            S.phoneMode = S.phoneUnreadAgent > 0 ? "buzz" : "desk";
            S.phoneAnimElapsed = 0;
          }
        }
        if (S.phoneSnapHeld === false && (S.phoneMode === "pickup" || S.phoneMode === "typing") && !C.reflex?.isPhoneHoldActive?.()) {
          S.phoneUnconfirmedElapsed += dt;
          if (S.phoneUnconfirmedElapsed >= PHONE_UNCONFIRMED_GRACE) {
            S.phoneMode = S.phoneFaceDown ? "facedown-merong" : "putdown";
            S.phoneAnimElapsed = 0;
            S.phoneUnconfirmedElapsed = 0;
          }
        } else {
          S.phoneUnconfirmedElapsed = 0;
        }
        // An inactive session idles on the phone. Messenger, buzz, urgent
        // alerts, knocks, dizzy, swaps and breakouts all outrank it; when it
        // loses, the phone goes back down and the higher beat takes over.
        const browseOk = ctx.sessionInactive === true && !ctx.urgent && !S.knockKind && S.dizzyPhase === "none" &&
          !S.swapActive && !S.swapDeferred && !S.breakoutActive && activity !== "sleepy" && activity !== "reaction";
        if (S.phoneMode === "desk" && browseOk && S.phoneUnreadAgent === 0 && S.phoneSnapHeld !== true) {
          enterBrowse();
        } else if (S.phoneMode === "browse" && !browseOk) {
          S.phoneMode = "putdown";
          S.phoneAnimElapsed = 0;
        }
        if (S.phoneMode === "browse") {
          S.phoneAnimElapsed += dt;
          stepBrowse(dt, ctx);
        } else {
          resetBrowseTimelines();
        }
        if (S.dizzyPhase !== "none") {
          S.dizzyElapsed += dt;
          if (S.dizzyPhase === "sway" && S.dizzyElapsed >= DIZZY_SWAY_DURATION) {
            S.dizzyPhase = "recover";
            S.dizzyElapsed = 0;
            if (!S.updatePathActive && S.accentHex !== S.targetAccentHex) {
              S.accentHex = S.targetAccentHex;
              props.applyAccentVisuals(S.accentHex, false);
            }
          } else if (S.dizzyPhase === "recover" && S.dizzyElapsed >= DIZZY_RECOVER_DURATION) {
            S.dizzyPhase = "none";
            S.dizzyElapsed = 0;
            S.dizzyCooldownUntil = S.lastObservedSec + DIZZY_COOLDOWN_SEC;
            S.phase = "typing";
            S.phaseTimer = 1.8;
            // The dizzy spell interrupted the fetch: dive for the new laptop now
            // (or once a knock / phone beat that took over has cleared).
            if (!S.updatePathActive && S.laptopSeed !== props.getLaptopSeed()) {
              if (swapBlocked()) S.swapDeferred = true;
              else beginSwap();
            }
          }
        } else if (!S.updatePathActive && swapBlocked()) {
          // Park the fetch until the interrupt clears.
          if (S.swapActive) parkSwap();
        } else if (!S.updatePathActive && S.swapDeferred && !S.swapActive) {
          S.swapDeferred = false;
          if (S.laptopSeed !== props.getLaptopSeed()) beginSwap();
          else if (S.accentHex !== S.targetAccentHex) {
            S.accentHex = S.targetAccentHex;
            props.applyAccentVisuals(S.accentHex, false);
          }
        } else if (!S.updatePathActive && S.swapActive) {
          S.swapElapsed += clockDt;
          if (!S.swapSwitchedColor && S.swapElapsed >= S.swapOutDuration) {
            // Trough: the old laptop is below the desk edge, so the new chassis,
            // colorway, stickers and accent swap in without a visible pop.
            S.swapSwitchedColor = true;
            S.accentHex = S.targetAccentHex;
            props.applyAccentVisuals(S.accentHex, false);
            props.applyLaptopVariant(S.laptopSeed);
          }
          const totalDur = S.swapOutDuration + SWAP_IN_DURATION + SWAP_SETTLE_DURATION;
          if (S.swapElapsed >= totalDur) {
            S.swapActive = false;
            S.swapElapsed = 0;
            S.swapOutDuration = SWAP_OUT_DURATION;
            S.phase = "typing";
            S.phaseTimer = 1.8;
          }
        }
      }

      const forcedSwapOut = S.overrideBeat === "swap-out";
      const forcedSwapIn = S.overrideBeat === "swap-in";
      const forcedDizzy = S.overrideBeat === "dizzy";
      const forcedDizzyShake = S.overrideBeat === "dizzy-shake";
      const forcedDizzyRecover = S.overrideBeat === "dizzy-recover";
      const forcedKnockStartle = S.overrideBeat === "knock-startle";
      const forcedWakeupJolt = S.overrideBeat === "wakeup-jolt";
      const forcedAnnoyedTap = S.overrideBeat === "annoyed-tap";
      const forcedPhoneBuzz = S.overrideBeat === "phone-buzz";
      const forcedPhonePickup = S.overrideBeat === "phone-pickup";
      const forcedPhoneTyping = S.overrideBeat === "phone-typing";
      const forcedPhonePutdown = S.overrideBeat === "phone-putdown";
      const forcedPhoneMerong = S.overrideBeat === "phone-facedown-merong";
      const forcedPhoneBrowse = S.overrideBeat === "phone-browse";

      let inDizzySway = forcedDizzy || (S.overrideBeat === "auto" && S.dizzyPhase === "sway");
      let inDizzyShake = forcedDizzyShake || (S.overrideBeat === "auto" && S.dizzyPhase === "recover" && S.dizzyElapsed < DIZZY_RECOVER_DURATION * 0.48);
      let inDizzyRecover = forcedDizzyRecover || (S.overrideBeat === "auto" && S.dizzyPhase === "recover" && S.dizzyElapsed >= DIZZY_RECOVER_DURATION * 0.48);
      let inAnyDizzy = inDizzySway || inDizzyShake || inDizzyRecover;

      let activeKnockKind = forcedKnockStartle ? "knock-startle"
        : forcedWakeupJolt ? "wakeup-jolt"
          : forcedAnnoyedTap ? "annoyed-tap"
            : (S.overrideBeat === "auto" ? S.knockKind : "");
      let inAnyKnock = !inAnyDizzy && !!activeKnockKind;
      let gentleKnock = inAnyKnock && activeKnockKind === "knock-startle";
      let bodyKnock = inAnyKnock && !gentleKnock;

      let activePhoneStage = forcedPhoneBuzz ? "buzz"
        : forcedPhonePickup ? "pickup"
          : forcedPhoneTyping ? "typing"
            : forcedPhonePutdown ? "putdown"
              : forcedPhoneMerong ? "facedown-merong"
                : forcedPhoneBrowse ? "browse"
                  : (S.overrideBeat === "auto" ? S.phoneMode : "desk");
      let inPhoneAction = !inAnyDizzy && !bodyKnock && activePhoneStage !== "desk";
      let inSwap = !inAnyDizzy && !bodyKnock && !inPhoneAction && (forcedSwapOut || forcedSwapIn || (S.overrideBeat === "auto" && S.swapActive));

      if (!suppressChoreography && !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap) {
        advanceRhythm(dt, activity, hovered);
      }

      let wantPhoneHold = !inAnyDizzy && !bodyKnock && (
        activePhoneStage === "pickup" || activePhoneStage === "typing" || activePhoneStage === "browse" ||
        (activePhoneStage === "facedown-merong" && !forcedPhoneMerong && S.phoneAnimElapsed < (sentinelDurations.phone_facedown_merong || PHONE_MERONG_DURATION) * 0.48)
      );
      let wantPhoneTyping = !inAnyDizzy && !bodyKnock && activePhoneStage === "typing";
      let wantPhoneMerong = !inAnyDizzy && !bodyKnock && activePhoneStage === "facedown-merong";
      let wantKnockJolt = inAnyKnock && activeKnockKind === "wakeup-jolt";
      let wantAnnoyedTap = activeKnockKind === "annoyed-tap";

      let wantGlance = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && (S.overrideBeat === "glance-up" || (S.overrideBeat === "auto" && activity === "idle" && (hovered || S.phase === "glance-up")));
      let wantSleepy = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && activity === "sleepy";
      let wantReaction = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && activity === "reaction";
      let wantWorking = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && activity === "working";
      let wantTyping = !inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && !wantGlance && !wantSleepy && !wantReaction && (
        S.overrideBeat === "typing" ||
        S.overrideBeat === "working" ||
        (S.overrideBeat === "auto" && S.phase === "typing")
      );

      let moodDrowsyTarget = (!inAnyDizzy && !bodyKnock && !inPhoneAction && !inSwap && S.overrideBeat === "auto" && (activity === "idle" || activity === "working") && !hovered && S.moodProfile.drowsy)
        ? S.moodProfile.drowsyWeight * (activity === "idle" ? 0.78 : 0.48) : 0;

      if (suppressChoreography) {
        inDizzySway = inDizzyShake = inDizzyRecover = inAnyDizzy = false;
        inAnyKnock = gentleKnock = bodyKnock = inPhoneAction = inSwap = false;
        wantPhoneHold = wantPhoneTyping = wantPhoneMerong = wantKnockJolt = wantAnnoyedTap = false;
        wantGlance = wantSleepy = wantReaction = wantWorking = wantTyping = false;
        moodDrowsyTarget = 0;
        activeKnockKind = "";
        activePhoneStage = "desk";
      }

      S.typingWeight = damp(S.typingWeight, wantTyping ? 1 : 0, wantTyping ? 6.5 : 10.0, dt);
      S.glanceWeight = damp(S.glanceWeight, wantGlance ? 1 : 0, wantGlance ? 5.8 : 5.2, dt);
      S.sleepyWeight = damp(S.sleepyWeight, wantSleepy ? 1 : moodDrowsyTarget, 3.6, dt);
      S.reactionWeight = damp(S.reactionWeight, wantReaction ? 1 : 0, 8.0, dt);
      S.workingWeight = damp(S.workingWeight, wantWorking ? 1 : 0, 5.2, dt);
      S.swapWeight = damp(S.swapWeight, inSwap ? 1 : 0, inSwap ? 11.0 : 8.5, dt);
      const isWorking = !suppressChoreography && S.overrideBeat === "auto" && activity === "working";
      if (isWorking && !S.dirWasWorking && !S.dirFresh && !inSwap) S.workingDir = V.variantDir(dirBag.next());
      if (isWorking && !inSwap) S.dirFresh = false;
      S.dirWasWorking = isWorking;
      // Left/center/right variants live ONLY in evalSwapBeat (swapProfile(swapDir): laptop
      // pull-out from / stow below). Working/idle/interrupts keep zero direction weight.
      S.dirWeight = 0;
      S.dizzyWeight = damp(S.dizzyWeight, inDizzySway ? 1 : 0, inDizzySway ? 7.5 : 9.0, dt);
      S.phoneHoldWeight = damp(S.phoneHoldWeight, wantPhoneHold ? 1 : 0, wantPhoneHold ? 8.5 : 9.5, dt);
      S.phoneTypingWeight = damp(S.phoneTypingWeight, wantPhoneTyping ? 1 : 0, 8.0, dt);
      S.phoneMerongWeight = damp(S.phoneMerongWeight, wantPhoneMerong ? 1 : 0, 9.5, dt);
      S.knockJoltWeight = inAnyKnock && !wantKnockJolt ? 0 : damp(S.knockJoltWeight, wantKnockJolt ? 1 : 0, wantKnockJolt ? 16 : 9, dt);
      S.annoyedTapWeight = damp(S.annoyedTapWeight, wantAnnoyedTap ? 1 : 0, 10.0, dt);
      F.dt = dt;
      F.elapsed = elapsed;
      F.hovered = hovered;
      F.wallDt = wallDt;
      F.clockDt = clockDt;
      F.activity = activity;
      F.forcedSwapOut = forcedSwapOut;
      F.forcedSwapIn = forcedSwapIn;
      F.forcedDizzy = forcedDizzy;
      F.forcedDizzyShake = forcedDizzyShake;
      F.forcedDizzyRecover = forcedDizzyRecover;
      F.forcedKnockStartle = forcedKnockStartle;
      F.forcedWakeupJolt = forcedWakeupJolt;
      F.forcedAnnoyedTap = forcedAnnoyedTap;
      F.forcedPhoneMerong = forcedPhoneMerong;
      F.inDizzySway = inDizzySway;
      F.inDizzyShake = inDizzyShake;
      F.inDizzyRecover = inDizzyRecover;
      F.inAnyDizzy = inAnyDizzy;
      F.activeKnockKind = activeKnockKind;
      F.inAnyKnock = inAnyKnock;
      F.gentleKnock = gentleKnock;
      F.activePhoneStage = activePhoneStage;
      F.inPhoneAction = inPhoneAction;
      F.inSwap = inSwap;
      F.wantPhoneHold = wantPhoneHold;
      F.wantPhoneTyping = wantPhoneTyping;
      F.wantPhoneMerong = wantPhoneMerong;
      F.wantGlance = wantGlance;
      F.wantSleepy = wantSleepy;
      F.wantReaction = wantReaction;
      F.wantWorking = wantWorking;
      F.wantTyping = wantTyping;
      const solved = frame.solve(ctx, F);
      // The same stage clock bounds a pack that never requests its appearance commit.
      const pendingAgeSec = S.pendingLaptopSwapWallMs > 0 && wallMs > 0
        ? (wallMs - S.pendingLaptopSwapWallMs) / 1000 : currentClockSec() - S.pendingLaptopSwapAtSec;
      if (S.pendingLaptopSwap && (props.isLaptopHidden() || pendingAgeSec >= 1.5)) {
        commitLaptopSwap(S.pendingLaptopSwapEpoch);
      }
      return solved;
    }


    function setLaptopAccent(hex) {
      const norm = normalizeHexColor(hex);
      if (!norm) return S.accentHex;
      S.accentHex = norm;
      S.targetAccentHex = norm;
      S.accentId = findPaletteEntryByHex(norm)?.id || "custom";
      props.applyAccentVisuals(S.accentHex, true);
      return S.accentHex;
    }

    function setLaptopSeed(seed) {
      S.laptopSeed = Number.isFinite(seed) ? seed >>> 0 : 0;
      props.applyLaptopVariant(S.laptopSeed);
      return props.getMetrics().laptopLook;
    }

    function syncInitialSession(sessionId, meta) {
      const rid = typeof sessionId === "string" ? sessionId.trim() : "";
      if (!rid || S.activeSessionId) return getCoLeadState();
      S.activeSessionId = rid;
      S.activeSessionMeta = meta && typeof meta === "object" ? { ...meta } : null;
      const entry = sessionAccentForKey(rid);
      S.accentHex = entry.hex;
      S.targetAccentHex = entry.hex;
      S.accentId = entry.id;
      props.applyAccentVisuals(S.accentHex, true);
      S.laptopSeed = laptopSeedFor(rid, true);
      props.applyLaptopVariant(S.laptopSeed);
      dirBag.reset(rid, dirBag.getLast());
      return getCoLeadState();
    }

    function rememberLaptopSwap(nowSec) {
      const changed = S.targetAccentHex !== S.accentHex || S.laptopSeed !== props.getLaptopSeed();
      if (!S.pendingLaptopSwap && changed) {
        S.pendingLaptopSwapAtSec = nowSec;
        S.pendingLaptopSwapWallMs = readWallMs();
      }
      S.pendingLaptopSwap = changed;
      ++S.pendingLaptopSwapEpoch;
      return changed;
    }

    function commitLaptopSwap(epoch) {
      if (!S.pendingLaptopSwap || epoch !== S.pendingLaptopSwapEpoch) return false;
      S.accentHex = S.targetAccentHex;
      props.applyAccentVisuals(S.accentHex, false);
      props.applyLaptopVariant(S.laptopSeed);
      S.pendingLaptopSwap = false;
      return true;
    }

    function setUpdatePathActive(active) {
      active = active === true;
      if (!active) S.scriptOwnsBase = false;
      if (S.updatePathActive === active) return;
      S.updatePathActive = active;
      if (!active) return;
      const interrupted = S.swapActive || S.swapDeferred || S.dizzyPhase !== "none";
      S.swapActive = S.swapDeferred = false;
      S.swapElapsed = 0;
      S.swapOutDuration = SWAP_OUT_DURATION;
      switchTimestamps.length = 0;
      if (interrupted) rememberLaptopSwap(currentClockSec());
    }

    function setSessionSwitchCallback(callback) {
      sessionSwitchCallback = typeof callback === "function" ? callback : null;
    }

    function onSessionSwitch(sessionId, meta) {
      const rid = typeof sessionId === "string" ? sessionId.trim() : "";
      if (!rid) return { ...getCoLeadState(), swapped: false, dizzyTriggered: false };
      if (!S.activeSessionId) {
        syncInitialSession(rid, meta);
        return { ...getCoLeadState(), swapped: false, dizzyTriggered: false };
      }
      if (rid === S.activeSessionId) {
        if (meta && typeof meta === "object") {
          S.activeSessionMeta = { ...(S.activeSessionMeta || {}), ...meta };
        }
        return { ...getCoLeadState(), swapped: false, dizzyTriggered: false };
      }

      const nowSec = currentClockSec(meta?.nowMs);
      S.activeSessionId = rid;
      S.activeSessionMeta = meta && typeof meta === "object" ? { ...meta } : null;
      abortBreakout("session-switch");
      const entry = sessionAccentForKey(rid);
      S.targetAccentHex = entry.hex;
      S.accentId = entry.id;
      S.laptopSeed = laptopSeedFor(rid, false);
      if (S.updatePathActive) {
        const changed = rememberLaptopSwap(nowSec);
        sessionSwitchCallback?.(changed);
        return { ...getCoLeadState(), swapped: false, dizzyTriggered: false };
      }
      // A later classic switch supersedes an appearance pending from a yielded script.
      S.pendingLaptopSwap = false;

      pruneSwitchWindow(nowSec);
      switchTimestamps.push(nowSec);

      if (switchTimestamps.length >= DIZZY_TRIGGER_COUNT && S.dizzyPhase === "none" && nowSec >= S.dizzyCooldownUntil) {
        switchTimestamps.length = 0;
        parkSwap();
        S.swapDeferred = false;
        S.dizzyPhase = "sway";
        S.dizzyElapsed = 0;
        S.accentHex = S.targetAccentHex;
        props.applyAccentVisuals(S.accentHex, false);
        return { ...getCoLeadState(), swapped: false, dizzyTriggered: true };
      }

      if (S.dizzyPhase !== "none") {
        S.accentHex = S.targetAccentHex;
        props.applyAccentVisuals(S.accentHex, false);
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
    function swapBlocked() { return !!S.knockKind || (S.phoneMode !== "desk" && S.phoneMode !== "browse"); }

    function parkSwap() {
      S.swapActive = false;
      S.swapElapsed = 0;
      S.swapOutDuration = SWAP_OUT_DURATION;
      S.swapDeferred = true;
    }

    // Start (or restart mid-flight) the under-desk fetch from the live laptop pose;
    // a laptop already sunk part-way shortens the dive proportionally.
    function beginSwap() {
      S.swapDeferred = false;
      const pm = props.getMetrics();
      S.swapStartPose = { ...pm.liveLaptopOffset };
      S.swapStartPose.dx -= dirOff.dx; S.swapStartPose.ry -= dirOff.ry; // dirOff is 0 now
      const depthRatio = clamp(Math.abs(pm.liveLaptopOffset.dy) / Math.max(0.05, pm.baseVisH * 0.4), 0, 0.85);
      S.swapOutDuration = SWAP_OUT_DURATION * (1 - depthRatio * 0.45);
      S.swapDir = S.workingDir = V.variantDir(dirBag.next());
      S.dirFresh = true;
      S.swapActive = true;
      S.swapElapsed = 0;
      S.swapSwitchedColor = false;
    }

    function laptopSeedFor(rid, initial) {
      return typeof props.laptopSeedForSession === "function" ? props.laptopSeedForSession(rid, initial) : 0;
    }

    function zeroWeights() {
      S.typingWeight = S.glanceWeight = S.sleepyWeight = S.workingWeight = S.swapWeight = S.dizzyWeight = S.dizzyFxAlpha = 0;
      S.knockJoltWeight = S.annoyedTapWeight = S.phoneHoldWeight = S.phoneTypingWeight = S.phoneMerongWeight = S.duckWeight = S.reachWeight = S.dirWeight = 0;
    }

    // QA: pin the work side (left|center|right); null resumes the bag.
    function setWorkingDirOverride(v) {
      const n = dirBag.setOverride(v);
      if (n) S.swapDir = S.workingDir = V.variantDir(n);
      return n;
    }

    function setCoLeadBeat(beat) {
      if (beat === null || beat === undefined || beat === "") { S.overrideBeat = "auto"; return S.overrideBeat; }
      const key = String(beat).trim().toLowerCase();
      if (!VALID_BEATS.has(key)) return S.overrideBeat;
      S.overrideBeat = key;
      S.snapHeadNextFrame = true;
      if (key === "auto") {
        S.dizzyFxAlpha = S.dizzyPhase === "sway" ? 1 : 0;
        return S.overrideBeat;
      }
      if (key === "bleed" || key === "roam") {
        S.overrideBeat = "auto";
        triggerBreakout(key, { reason: "beat-" + key });
        return key;
      }
      zeroWeights();
      if (key === "glance-up") { S.glanceTiltDir = 1; S.glanceWeight = 1; }
      else if (key === "typing") S.typingWeight = 1;
      else if (key === "working") { S.typingWeight = 1; S.workingWeight = 1; S.dirWeight = 0; }
      else if (key === "sleepy") S.sleepyWeight = 1;
      else if (key === "reading-left" || key === "reading-right") S.typingWeight = 0.85;
      else if (key === "swap-out" || key === "swap-in") S.swapWeight = 1;
      else if (key === "dizzy") { S.dizzyWeight = 1; S.dizzyFxAlpha = 1; }
      else if (key === "dizzy-shake" || key === "dizzy-recover") S.dizzyFxAlpha = key === "dizzy-shake" ? 0.30 : 0;
      else if (key === "knock-startle" || key === "wakeup-jolt" || key === "annoyed-tap") {
        if (key === "knock-startle") S.knockX = S.knockY = undefined;
        S.knockJoltWeight = key === "wakeup-jolt" ? 1 : 0;
        S.annoyedTapWeight = key === "annoyed-tap" ? 1 : 0;
        S.actionFxKind = key === "knock-startle" ? "" : key;
        S.actionFxAlpha = S.actionFxKind ? 1 : 0;
      } else if (key.startsWith("phone-")) {
        S.phoneHoldWeight = (key === "phone-pickup" || key === "phone-typing" || key === "phone-browse") ? 1 : 0;
        S.phoneTypingWeight = key === "phone-typing" ? 1 : 0;
        S.phoneMerongWeight = key === "phone-facedown-merong" ? 1 : 0;
        S.phoneFaceDown = key === "phone-facedown-merong";
        S.actionFxKind = (key === "phone-buzz" || key === "phone-facedown-merong") ? key : "";
        S.actionFxAlpha = S.actionFxKind ? 1 : 0;
      }
      return S.overrideBeat;
    }

    function triggerKnock(opts = {}) {
      const nowSec = currentClockSec(opts?.nowMs);
      const scriptOwned = isScriptBaseOwned();
      while (knockTimestamps.length && nowSec - knockTimestamps[0] > KNOCK_WINDOW_SEC) knockTimestamps.shift();
      const isSleepy = opts?.sleepy ?? (S.overrideBeat === "sleepy" || S.lastActivity === "sleepy");
      if (S.overrideBeat === "sleepy") S.overrideBeat = "auto";
      knockTimestamps.push(nowSec);
      S.knockCount = knockTimestamps.length;

      if (isSleepy) {
        knockTimestamps.length = 0; S.knockCount = 1; S.sleepyWeight = 0;
        S.lastActivity = "idle";
        if (!scriptOwned) {
          S.knockKind = "wakeup-jolt"; S.knockElapsed = 0;
          S.knockDuration = sentinelDurations.wakeup_jolt || KNOCK_WAKEUP_DURATION;
        }
        if (!S.breakoutActive) triggerBreakout("bleed", { reason: "knock-recoil", duration: S.knockDuration });
        return { kind: "wakeup_jolt", count: 1, wokeFromSleepy: true };
      }
      S.knockJoltWeight = 0;
      if (knockTimestamps.length >= KNOCK_ANNOYED_COUNT) {
        knockTimestamps.length = 0;
        if (!scriptOwned) {
          S.knockKind = "annoyed-tap"; S.knockElapsed = 0; S.knockDuration = sentinelDurations.annoyed_tap || KNOCK_ANNOYED_DURATION;
        }
        return { kind: "annoyed_tap", count: S.knockCount, wokeFromSleepy: false };
      }
      if (!scriptOwned) {
        S.knockKind = "knock-startle"; S.knockElapsed = 0;
        S.knockX = Number.isFinite(opts?.dirX) ? clamp(opts.dirX, -1, 1) : undefined;
        S.knockY = Number.isFinite(opts?.dirY) ? clamp(opts.dirY, -1, 1) : 0;
        S.knockDuration = sentinelDurations.knock_startle || KNOCK_STARTLE_DURATION;
      }
      return { kind: "knock_startle", count: S.knockCount, wokeFromSleepy: false };
    }

    function setSentinelDurations(map) {
      for (const k of Object.keys(sentinelDurations)) delete sentinelDurations[k];
      if (!map || typeof map !== "object") return;
      for (const [k, v] of Object.entries(map)) {
        if (Number.isFinite(v) && v >= 0.1 && v <= 30) sentinelDurations[k] = v;
      }
    }

    function triggerGesture(gestureName) {
      if (isScriptBaseOwned()) return false;
      const g = typeof gestureName === "string" ? gestureName.trim().toLowerCase() : "";
      if (!g) return false;
      if (g === "phone_buzz") { S.phoneFaceDown = false; S.phoneMode = "buzz"; S.phoneAnimElapsed = 0; return true; }
      if (g === "phone_pickup") { S.phoneFaceDown = false; S.phoneMode = "pickup"; S.phoneAnimElapsed = 0; return true; }
      if (g === "phone_typing") { S.phoneFaceDown = false; S.phoneMode = "typing"; S.phoneAnimElapsed = 0; return true; }
      if (g === "phone_putdown") {
        if (S.phoneMode === "desk" || S.phoneMode === "buzz" || S.phoneMode === "putdown" || S.phoneMode === "browse") return true;
        S.phoneFaceDown = false; S.phoneMode = "putdown"; S.phoneAnimElapsed = 0; return true;
      }
      if (g === "phone_merong_facedown") {
        S.phoneFaceDown = true; S.phoneMode = "facedown-merong"; S.phoneAnimElapsed = 0;
        if (!S.breakoutActive) triggerBreakout("bleed", { reason: "merong-lean", duration: (sentinelDurations.phone_facedown_merong || PHONE_MERONG_DURATION) });
        return true;
      }
      if (g === "knock_startle") { S.knockKind = "knock-startle"; S.knockElapsed = 0; S.knockX = S.knockY = undefined; S.knockDuration = sentinelDurations.knock_startle || KNOCK_STARTLE_DURATION; return true; }
      if (g === "wakeup_jolt") { S.knockKind = "wakeup-jolt"; S.knockElapsed = 0; S.knockDuration = sentinelDurations.wakeup_jolt || KNOCK_WAKEUP_DURATION; return true; }
      if (g === "annoyed_tap") { S.knockKind = "annoyed-tap"; S.knockElapsed = 0; S.knockDuration = sentinelDurations.annoyed_tap || KNOCK_ANNOYED_DURATION; return true; }
      return false;
    }

    function setMood(rawMood) {
      S.moodProfile = Motion.deriveMoodProfile(rawMood);
      return { ...S.moodProfile.mood };
    }

    function triggerBreakout(mode, spec = {}) {
      const norm = mode === "roam" ? "roam" : (mode === "bleed" ? "bleed" : "docked");
      if (norm !== "docked" && isScriptBaseOwned()) return "docked";
      if (norm === "docked") { abortBreakout(spec?.reason || "docked"); return "docked"; }
      if (norm === "roam") breakout.triggerRoam(spec);
      else breakout.triggerBleed(spec);
      S.breakoutMode = norm;
      S.breakoutActive = true;
      return S.breakoutMode;
    }

    function abortBreakout(reason = "interrupted") {
      const was = breakout.abortBreakout(reason);
      S.breakoutMode = "docked";
      S.breakoutActive = false;
      return was;
    }

    function setPhoneState(snap) {
      if (!snap || typeof snap !== "object") return getCoLeadState();
      if (snap.mood && typeof snap.mood === "object") setMood(snap.mood);
      const prevState = S.phoneLastSnapState;
      const nextState = typeof snap.state === "string" && snap.state ? snap.state : "laptop_ambient";
      const nextPosture = typeof snap.posture === "string" && snap.posture ? snap.posture : "laptop";
      const unread = Number.isFinite(snap.unreadAgent) ? Math.max(0, snap.unreadAgent) : 0;
      const faceDown = !!snap.phoneFaceDown;
      S.phoneUnreadAgent = unread; S.phoneFaceDown = faceDown; S.phoneLastSnapState = nextState;
      S.phoneSnapHeld = nextState === "phone_active" || nextPosture === "phone";
      S.phoneUnconfirmedElapsed = 0;
      if (isScriptBaseOwned()) {
        S.phoneMode = "desk";
        return getCoLeadState();
      }

      if (S.phoneSnapHeld) {
        if (S.phoneMode !== "pickup" && S.phoneMode !== "typing") { S.phoneMode = "pickup"; S.phoneAnimElapsed = 0; }
      } else if (unread > 0) {
        S.phoneMode = "buzz"; S.phoneAnimElapsed = 0;
      } else if (prevState === "phone_active" || S.phoneMode === "pickup" || S.phoneMode === "typing" || S.phoneMode === "buzz") {
        S.phoneMode = faceDown ? "facedown-merong" : "putdown"; S.phoneAnimElapsed = 0;
        if (faceDown && !S.breakoutActive) triggerBreakout("bleed", { reason: "merong-lean", duration: (sentinelDurations.phone_facedown_merong || PHONE_MERONG_DURATION) });
      }
      return getCoLeadState();
    }

    function setHover(flag) {
      S.explicitHover = flag === null || flag === undefined ? null : !!flag;
    }

    function setBreakoutState(mode) {
      const next = breakout.setManualMode(mode);
      S.breakoutMode = next;
      S.breakoutActive = next !== "docked";
      return S.breakoutActive;
    }

    return {
      setUpdatePathActive, setSessionSwitchCallback, commitLaptopSwap,
      layoutProp, step, syncPhoneToHand, applyArmIK, setLaptopAccent, setLaptopSeed, syncInitialSession, onSessionSwitch,
      setCoLeadBeat, setWorkingDirOverride, setHover, setBreakoutState, triggerBreakout, abortBreakout, setMood,
      triggerKnock, triggerGesture, setPhoneState, setSentinelDurations,
      setCalibration: props.setCalibration, getPropAnchorWorld: props.getPropAnchorWorld,
      getPhoneScreenWorld: props.getPhoneScreenWorld, getPhoneScale: props.getPhoneScale, offsetHeldPhone: props.offsetHeldPhone,
      readKeyboardWorld: props.readKeyboardWorld,
      getLaptopObject: props.getLaptopObject, projectLaptopBounds: props.projectLaptopBounds,
      getPropRestWorld: props.getPropRestWorld, getPropObjects: props.getPropObjects, getCoLeadState, debugState: getCoLeadState, dispose: props.dispose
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
