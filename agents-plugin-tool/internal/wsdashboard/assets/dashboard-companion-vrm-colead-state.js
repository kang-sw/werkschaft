(function (C) {
  "use strict";

  // ============================================================================
  // Glass-Wall Co-Lead Choreography State: tunable constants, the shared mutable
  // state bag (S) and the state-bound rhythm / browse timelines / telemetry kit.
  // dashboard-companion-vrm-colead-frame.js solves each frame over the same S and
  // dashboard-companion-vrm-colead.js owns the choreography state machine.
  // ============================================================================

  const DEG = Math.PI / 180;
  const V = C.vrmVariants;
  const Motion = C.vrmMotion;
  const { DEFAULT_ACCENT } = C.vrmCoLeadProps;
  const { hashPhase, clamp } = C.vrmCoLeadPose;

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
  const PHONE_UNCONFIRMED_GRACE = 4;

  // props: createCoLeadProps instance; opts: breakout controller options.
  function createState(props, opts) {
    const S = {
      props,
      accentHex: DEFAULT_ACCENT, targetAccentHex: DEFAULT_ACCENT, accentId: "sapphire",
      activeSessionId: "", activeSessionMeta: null, overrideBeat: "auto", explicitHover: null,
      // Monotonic clock bridging simulated step(dt) and live browser wall time.
      simClockSec: 0, lastStepWallMs: 0, lastObservedSec: 0,
      // Rhythm state machine ('typing' | 'reading' | 'glance-up').
      phase: "typing", phaseTimer: 2.1, phaseCycle: 0, timeSinceGlance: 0, nextGlanceInterval: 8.4, glanceTiltDir: 1, lastActivity: "idle",
      // Session-switch laptop swap choreography (~1.35s deep duck, smoothly interruptible).
      swapActive: false, swapElapsed: 0, swapOutDuration: SWAP_OUT_DURATION, swapDir: 0, swapSwitchedColor: false, swapDeferred: false,
      // Per-session laptop look seed (chassis/colorway/stickers) and duck/reach blend weights.
      scriptOwnsBase: false, updatePathActive: false, pendingLaptopSwap: false, pendingLaptopSwapEpoch: 0, pendingLaptopSwapAtSec: 0, pendingLaptopSwapWallMs: 0,
      laptopSeed: 0, duckWeight: 0, reachWeight: 0,
      swapStartPose: { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 },
      dirBag: V.createDirectionBag(""), dirOff: { dx: 0, ry: 0 },
      workingDir: 0, dirWeight: 0, dirFresh: true, dirWasWorking: false,
      switchTimestamps: [],
      dizzyPhase: "none", dizzyElapsed: 0, dizzyCooldownUntil: -Infinity, dizzyFxAlpha: 0,
      knockTimestamps: [],
      knockKind: "", knockElapsed: 0, knockDuration: 0, knockCount: 0, knockX: undefined, knockY: undefined,
      phoneMode: "desk", phoneFaceDown: false, phoneAnimElapsed: 0, phoneUnreadAgent: 0, phoneLastSnapState: "laptop_ambient",
      // Release unconfirmed holds after the grace period so a lost putdown cannot strand the phone.
      phoneSnapHeld: null, phoneUnconfirmedElapsed: 0,
      phoneHoldWeight: 0, phoneTypingWeight: 0, phoneMerongWeight: 0, knockJoltWeight: 0, annoyedTapWeight: 0, actionFxKind: "", actionFxAlpha: 0,
      // Phase 3 organic motion: phase accumulators, head spring, eye saccades/blink, Soul mood, breakout.
      phaseClock: Motion.createPhaseClock(), headSpring: Motion.createSpringSet(["yaw", "pitch", "roll"]),
      eyeBehavior: Motion.createEyeBehavior(1), breakout: Motion.createBreakoutController(opts),
      moodProfile: Motion.deriveMoodProfile(null), snapHeadNextFrame: false,
      breakoutActive: false, breakoutMode: "docked",
      sentinelDurations: Object.create(null),
      typingWeight: 1.0, glanceWeight: 0.0, sleepyWeight: 0.0, reactionWeight: 0.0, workingWeight: 0.0, swapWeight: 0.0, dizzyWeight: 0.0,
      keyboardW: 1,
      // Browse loop: scroll burst (-1 = idle) and yawn (-1 = idle) timelines.
      browseCycle: 0, scrollTimer: 0, scrollBurstElapsed: -1, scrollBurstFlicks: 0, scrollAmp: 1, scrollFlick: 0,
      yawnCycle: 0, yawnTimer: 0, yawnElapsed: -1, yawnDuration: YAWN_DURATION_MIN, yawnEnv: 0,
      // Thinking: eyes roll up and dart side to side with short holds.
      thinkWeight: 0, thinkCycle: 0, thinkSide: 1, thinkHold: 0, thinkYawGoal: 0, thinkYaw: 0,
      thinkPitch: 15 * DEG, thinkPitchGoal: 15 * DEG,
      fingerScratch: {},
      // Phone-typing right index IK arm (lazy; vrm-phone-tap.js).
      tapArm: null
    };
    return S;
  }

  function createKit(S) {
    const { props } = S;
    const { eyeBehavior, breakout, dirBag, dirOff, switchTimestamps } = S;

    function advanceRhythm(dt, activity, hovered) {
      if (activity !== S.lastActivity) {
        if (activity === "working") {
          S.phase = "typing";
          S.phaseTimer = 2.4;
        } else if (activity === "idle" && S.lastActivity !== "idle") {
          S.phase = "reading";
          S.phaseTimer = 1.6;
        }
        S.lastActivity = activity;
      }

      if (S.overrideBeat !== "auto") {
        if (S.overrideBeat === "glance-up") S.phase = "glance-up";
        else if (S.overrideBeat === "typing" || S.overrideBeat === "working") S.phase = "typing";
        else S.phase = "reading";
        return;
      }

      if (activity === "sleepy" || activity === "reaction") {
        S.phase = "reading";
        S.timeSinceGlance = 0;
        return;
      }

      if (activity === "working") {
        S.timeSinceGlance = 0;
        S.phaseTimer -= dt;
        if (S.phaseTimer <= 0) {
          S.phaseCycle++;
          const r = hashPhase(S.phaseCycle);
          if (S.phase === "typing") {
            S.phase = "reading";
            S.phaseTimer = 0.55 + r * 0.60;
          } else {
            S.phase = "typing";
            S.phaseTimer = 1.85 + r * 1.55;
          }
        }
        return;
      }

      if (hovered) {
        if (S.phase !== "glance-up") S.glanceTiltDir = -S.glanceTiltDir;
        S.phase = "glance-up";
        S.timeSinceGlance = 0;
        S.phaseTimer = 0.45;
        return;
      }

      if (S.phase === "glance-up") {
        S.phaseTimer -= dt;
        if (S.phaseTimer <= 0) {
          S.phaseCycle++;
          S.phase = "typing";
          S.phaseTimer = 1.4 + hashPhase(S.phaseCycle) * 1.0;
          S.timeSinceGlance = 0;
          S.nextGlanceInterval = (7.4 + hashPhase(S.phaseCycle + 17) * 3.2) / S.moodProfile.glanceFreqScale;
        }
        return;
      }

      S.timeSinceGlance += dt * S.moodProfile.glanceFreqScale;
      if (S.timeSinceGlance >= S.nextGlanceInterval) {
        S.phaseCycle++;
        S.glanceTiltDir = -S.glanceTiltDir;
        S.phase = "glance-up";
        S.phaseTimer = 2.4 + hashPhase(S.phaseCycle + 31) * 0.55;
        S.timeSinceGlance = 0;
        return;
      }

      S.phaseTimer -= dt;
      if (S.phaseTimer <= 0) {
        S.phaseCycle++;
        const r = hashPhase(S.phaseCycle);
        if (S.phase === "typing") {
          S.phase = "reading";
          S.phaseTimer = (2.5 + r * 2.1) * S.moodProfile.gazeHoldScale;
        } else {
          S.phase = "typing";
          S.phaseTimer = 1.25 + r * 1.15;
        }
      }
    }

    function enterBrowse() {
      S.phoneFaceDown = false;
      S.phoneMode = "browse";
      S.phoneAnimElapsed = 0;
      S.browseCycle++;
      S.scrollBurstElapsed = -1;
      S.scrollTimer = 1.2 + hashPhase(S.browseCycle * 3 + 11) * 1.0;
      S.yawnElapsed = -1;
      S.yawnCycle++;
      S.yawnTimer = YAWN_INTERVAL_MIN + hashPhase(S.yawnCycle * 5 + 2) * YAWN_INTERVAL_SPAN;
    }

    // Browse timelines: scroll flick bursts and the yawn schedule. A yawn waits
    // out speech and urgent alerts, and one already playing fades out early.
    function stepBrowse(dt, ctx) {
      const quiet = !ctx.speaking && !ctx.urgent;
      if (S.scrollBurstElapsed < 0) {
        S.scrollTimer -= dt;
        if (S.scrollTimer <= 0) {
          S.browseCycle++;
          S.scrollBurstFlicks = hashPhase(S.browseCycle * 3 + 1) < 0.55 ? 1 : 2;
          S.scrollAmp = 0.8 + hashPhase(S.browseCycle * 3 + 2) * 0.4;
          S.scrollBurstElapsed = 0;
        }
      } else {
        S.scrollBurstElapsed += dt;
        if (S.scrollBurstElapsed >= S.scrollBurstFlicks * (BROWSE_FLICK_DURATION + BROWSE_FLICK_GAP) - BROWSE_FLICK_GAP) {
          S.scrollBurstElapsed = -1;
          S.scrollTimer = 2.5 + hashPhase(S.browseCycle * 3 + 3) * 2.5;
        }
      }
      if (S.yawnElapsed < 0) {
        S.yawnTimer -= dt;
        if (S.yawnTimer <= 0) {
          if (quiet) {
            S.yawnElapsed = 0;
            S.yawnDuration = YAWN_DURATION_MIN + hashPhase(S.yawnCycle * 5 + 4) * YAWN_DURATION_SPAN;
          } else {
            S.yawnTimer = 3;
          }
        }
      } else {
        S.yawnElapsed += dt;
        if (!quiet || S.yawnElapsed >= S.yawnDuration) {
          S.yawnElapsed = -1;
          S.yawnCycle++;
          S.yawnTimer = YAWN_INTERVAL_MIN + hashPhase(S.yawnCycle * 5 + 2) * YAWN_INTERVAL_SPAN;
        }
      }
    }

    function resetBrowseTimelines() {
      S.scrollBurstElapsed = -1;
      S.yawnElapsed = -1;
    }

    // Scroll flicks and yawns need full frame rate; arm it shortly before each.
    function browseMotionActive() {
      if (S.phoneMode !== "browse" || S.overrideBeat !== "auto") return false;
      return S.scrollBurstElapsed >= 0 || S.yawnElapsed >= 0 || S.yawnEnv > 0.005 ||
        S.scrollTimer <= BROWSE_MOTION_PREARM || S.yawnTimer <= BROWSE_MOTION_PREARM;
    }

    function currentModeName() {
      if (S.overrideBeat !== "auto") return S.overrideBeat;
      if (S.dizzyPhase === "sway") return "dizzy";
      if (S.dizzyPhase === "recover") return "dizzy-recover";
      if (S.swapActive) {
        if (S.swapElapsed < S.swapOutDuration) return "swap-out";
        if (S.swapElapsed < S.swapOutDuration + SWAP_IN_DURATION) return "swap-in";
        return "swap-settle";
      }
      return S.phase;
    }

    function getCoLeadState() {
      const mode = currentModeName();
      const totalSwapDur = S.swapOutDuration + SWAP_IN_DURATION + SWAP_SETTLE_DURATION;
      const swapProg = S.overrideBeat === "swap-out" ? 0.22
        : S.overrideBeat === "swap-in" ? 0.56
          : S.swapActive ? clamp(S.swapElapsed / Math.max(0.05, totalSwapDur), 0, 1) : 0;
      const dizzyActiveNow = S.overrideBeat === "dizzy" || S.overrideBeat === "dizzy-shake" || S.overrideBeat === "dizzy-recover" || S.dizzyPhase !== "none";
      const dizzyProg = S.overrideBeat === "dizzy" ? 0.45
        : S.overrideBeat === "dizzy-shake" ? 0.84
          : S.overrideBeat === "dizzy-recover" ? 0.94
            : S.dizzyPhase === "sway" ? clamp(S.dizzyElapsed / DIZZY_TOTAL_DURATION, 0, 1)
              : S.dizzyPhase === "recover" ? clamp((DIZZY_SWAY_DURATION + S.dizzyElapsed) / DIZZY_TOTAL_DURATION, 0, 1) : 0;
      const pm = props.getMetrics();
      const brState = breakout.getState();
      return {
        mode, beat: mode, overrideBeat: S.overrideBeat, activity: S.lastActivity, activeSessionId: S.activeSessionId,
        typing: S.typingWeight > 0.35, typingWeight: Number(S.typingWeight.toFixed(3)),
        glanceUp: S.glanceWeight > 0.35, glanceWeight: Number(S.glanceWeight.toFixed(3)),
        sleepyWeight: Number(S.sleepyWeight.toFixed(3)), workingWeight: Number(S.workingWeight.toFixed(3)),
        hover: S.explicitHover === true,
        scriptOwnsBase: S.scriptOwnsBase,
        pendingLaptopSwap: S.pendingLaptopSwap, pendingLaptopSwapEpoch: S.pendingLaptopSwapEpoch,
        laptopAccent: S.accentHex, targetLaptopAccent: S.targetAccentHex, laptopAccentId: S.accentId,
        swapActive: S.overrideBeat === "swap-out" || S.overrideBeat === "swap-in" || S.swapActive, swapDeferred: S.swapDeferred,
        swapProgress: Number(swapProg.toFixed(3)),
        laptopSeed: S.laptopSeed, laptopVariant: pm.laptopLook?.variant || "", laptopColorway: pm.laptopLook?.colorway || "",
        laptopStickers: pm.laptopLook?.stickers?.length || 0, laptopHidden: props.isLaptopHidden(),
        duckWeight: Number(S.duckWeight.toFixed(3)),
        liveLaptopOffsetY: Number(pm.liveLaptopOffset.dy.toFixed(4)),
        liveLaptopOffsetX: Number(pm.liveLaptopOffset.dx.toFixed(4)),
        workingDir: V.variantName(S.workingDir), workingDirOverride: dirBag.getOverride(), swapDir: S.swapDir,
        dirWeight: Number(S.dirWeight.toFixed(3)), laptopDirDx: Number(dirOff.dx.toFixed(4)), dirDxMax: Number((pm.dirDxMax || 0).toFixed(4)),
        dizzyActive: dizzyActiveNow,
        dizzyPhase: S.overrideBeat === "dizzy" ? "sway" : (S.overrideBeat === "dizzy-shake" || S.overrideBeat === "dizzy-recover") ? "recover" : S.dizzyPhase,
        dizzyProgress: Number(dizzyProg.toFixed(3)), dizzyFxAlpha: Number(S.dizzyFxAlpha.toFixed(3)),
        recentSwitchCount: switchTimestamps.length,
        screenGlow: Number(pm.screenGlow.toFixed(3)), hasLaptopProp: pm.hasLaptopProp, hasPhoneProp: pm.hasPhoneProp, phoneHidden: pm.phoneRestHidden === true,
        phoneMode: S.overrideBeat.startsWith("phone-") ? S.overrideBeat : S.phoneMode,
        phonePose: S.phoneHoldWeight > 0.35 ? "held" : (S.overrideBeat === "phone-buzz" || S.phoneMode === "buzz") ? "buzz" : (S.overrideBeat === "phone-facedown-merong" || S.phoneFaceDown) ? "facedown" : "desk",
        phoneFaceDown: S.overrideBeat === "phone-facedown-merong" ? true : S.phoneFaceDown,
        phoneScreenGlow: Number(pm.phoneScreenGlow.toFixed(3)),
        knockActive: !!S.knockKind || S.overrideBeat === "knock-startle" || S.overrideBeat === "wakeup-jolt" || S.overrideBeat === "annoyed-tap",
        knockKind: (S.overrideBeat === "knock-startle" || S.overrideBeat === "wakeup-jolt" || S.overrideBeat === "annoyed-tap") ? S.overrideBeat : S.knockKind,
        knockCount: S.knockCount, knockJoltWeight: Number(S.knockJoltWeight.toFixed(3)),
        breakoutActive: S.breakoutActive, breakoutMode: S.breakoutMode, breakoutReason: brState.reason, breakoutPhase: brState.phase,
        breakoutAbortCount: brState.abortCount, breakoutLastAbortReason: brState.lastAbortReason,
        breakout: brState,
        mood: { ...S.moodProfile.mood },
        eyeBehavior: { blinkCount: eyeBehavior.state.blinkCount, doubleBlinkCount: eyeBehavior.state.doubleBlinkCount },
        laptopTopViewportPct: Number(pm.lidTopViewportPct.toFixed(2)),
        elbowViewportPct: pm.elbowViewportPct === null ? null : Number(pm.elbowViewportPct.toFixed(2)),
        keyboardBaseViewportPct: pm.keyboardBaseViewportPct === null ? null : Number(pm.keyboardBaseViewportPct.toFixed(2)),
        chinViewportPct: Number(pm.chinViewportPct.toFixed(2)),
        headViewportPct: Number(pm.headViewportPct.toFixed(2)),
        palmGrip: { mode: pm.palmGrip.mode, side: pm.palmGrip.side, weight: Number(pm.palmGrip.weight.toFixed(3)), screenFacing: Number(pm.palmGrip.screenFacing.toFixed(3)), phoneUpDot: Number(pm.palmGrip.phoneUpDot.toFixed(3)) },
        phoneTap: S.tapArm ? { ...S.tapArm.stats } : null,
        browseMotionActive: browseMotionActive(), yawnActive: S.yawnEnv > 0.02, yawnWeight: Number(S.yawnEnv.toFixed(3)),
        thinkingWeight: Number(S.thinkWeight.toFixed(3))
      };
    }

    return { advanceRhythm, enterBrowse, stepBrowse, resetBrowseTimelines, browseMotionActive, getCoLeadState };
  }

  C.vrmCoLeadState = {
    K: {
      DEG, VALID_BEATS, SWAP_OUT_DURATION, SWAP_IN_DURATION, SWAP_SETTLE_DURATION, DUCK_DROP, DIZZY_WINDOW_SEC, DIZZY_TRIGGER_COUNT, DIZZY_SWAY_DURATION, DIZZY_RECOVER_DURATION, DIZZY_TOTAL_DURATION, DIZZY_COOLDOWN_SEC, KNOCK_WINDOW_SEC, KNOCK_ANNOYED_COUNT, KNOCK_STARTLE_DURATION, KNOCK_WAKEUP_DURATION, KNOCK_ANNOYED_DURATION, PHONE_PUTDOWN_DURATION, PHONE_MERONG_DURATION, BROWSE_FLICK_DURATION, BROWSE_FLICK_GAP, BROWSE_MOTION_PREARM, YAWN_INTERVAL_MIN, YAWN_INTERVAL_SPAN, YAWN_DURATION_MIN, YAWN_DURATION_SPAN, workingWOffset, smooth01, PHONE_UNCONFIRMED_GRACE
    },
    createState,
    createKit
  };
})(window.WsCompanion);
