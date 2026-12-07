(function (C) {
  "use strict";

  // ============================================================================
  // Phase 3 Organic Motion, Springs, Eye Saccades/Blink, Soul Mood & Breakout
  // ============================================================================
  // Keeps per-frame updates allocation-free and cleanly under 1,000 lines:
  //   1. Monotonic phase accumulators (zero phase jump when cadence changes)
  //   2. Critically damped analytical spring followers (C1 continuous, stable at 6-60fps)
  //   3. Subtle horizontal/vertical eye micro-saccades + natural single/double blink
  //   4. Soul 5-axis [0, 1] mood ambient bridge (energy/focus/rapport/stress/empathy)
  //   5. Live bleed/roam metafiction choreography & immediate abortBreakout safety

  const DEG = Math.PI / 180;
  const clamp = (v, lo, hi) => (v < lo ? lo : (v > hi ? hi : v));
  const lerp = (a, b, t) => a + (b - a) * t;
  const smoothstep = t => {
    const u = clamp(t, 0, 1);
    return u * u * (3 - 2 * u);
  };

  function hashUnit(n) {
    const x = Math.sin((n + 1) * 12.9898 + 78.233) * 43758.5453;
    return x - Math.floor(x);
  }

  // ----------------------------------------------------------------------------
  // 1. Monotonic Phase Accumulator Clock
  // ----------------------------------------------------------------------------
  const PHASE_KEYS = Object.freeze([
    "breath", "sway", "idleRoll", "sleepyNod", "typing",
    "readingA", "readingB", "thumb", "tapGlass",
    "flickerA", "flickerB", "phoneVibA", "phoneVibB", "phoneGlow", "dizzy"
  ]);

  function createPhaseClock() {
    const p = Object.create(null);
    for (let i = 0; i < PHASE_KEYS.length; i++) p[PHASE_KEYS[i]] = 0;
    return {
      phases: p,
      step(dt, rates) {
        const safeDt = Number.isFinite(dt) && dt > 0 ? Math.min(dt, 0.2) : 0.016;
        if (rates && typeof rates === "object") {
          for (let i = 0; i < PHASE_KEYS.length; i++) {
            const k = PHASE_KEYS[i];
            const r = rates[k];
            if (Number.isFinite(r) && r > 0) p[k] += safeDt * r;
          }
        }
        return p;
      },
      reset() {
        for (let i = 0; i < PHASE_KEYS.length; i++) p[PHASE_KEYS[i]] = 0;
      }
    };
  }

  // ----------------------------------------------------------------------------
  // 2. Critically Damped Analytical Spring Followers
  // ----------------------------------------------------------------------------
  function createSpring(initial = 0) {
    const x = Number.isFinite(initial) ? initial : 0;
    return { x, v: 0 };
  }

  function snapSpring(state, value) {
    const x = Number.isFinite(value) ? value : 0;
    state.x = x;
    state.v = 0;
    return x;
  }

  function stepSpring(state, target, omega, dt) {
    const safeDt = Number.isFinite(dt) && dt > 0 ? Math.min(dt, 0.2) : 0.016;
    const goal = Number.isFinite(target) ? target : state.x;
    const w = Number.isFinite(omega) && omega > 0 ? omega : 10;
    const dx = state.x - goal;
    const v = state.v;
    const exp = Math.exp(-w * safeDt);
    const k = v + w * dx;
    const nextX = goal + (dx + k * safeDt) * exp;
    const nextV = (v - k * w * safeDt) * exp;
    state.x = Number.isFinite(nextX) ? nextX : goal;
    state.v = Number.isFinite(nextV) ? nextV : 0;
    return state.x;
  }

  function createSpringSet(keys, initial) {
    const states = Object.create(null);
    const values = Object.create(null);
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      const v0 = initial && Number.isFinite(initial[k]) ? initial[k] : 0;
      states[k] = createSpring(v0);
      values[k] = v0;
    }
    return {
      values,
      states,
      step(targets, omega, dt) {
        for (let i = 0; i < keys.length; i++) {
          const k = keys[i];
          const w = typeof omega === "object" && omega !== null
            ? (Number.isFinite(omega[k]) ? omega[k] : 10)
            : omega;
          values[k] = stepSpring(states[k], targets[k], w, dt);
        }
        return values;
      },
      snap(targets) {
        for (let i = 0; i < keys.length; i++) {
          const k = keys[i];
          values[k] = snapSpring(states[k], targets ? targets[k] : 0);
        }
        return values;
      }
    };
  }

  // ----------------------------------------------------------------------------
  // 3. Eye Micro-Saccades & Natural Single/Double Blink
  // ----------------------------------------------------------------------------
  function createEyeBehavior(seed = 1) {
    let saccadeTick = seed | 0;
    let saccadeTimer = 0.55;
    let saccadeGoalYaw = 0;
    let saccadeGoalPitch = 0;
    const yawSpring = createSpring(0);
    const pitchSpring = createSpring(0);

    let blinkTick = (seed * 7 + 3) | 0;
    let blinkTimer = 2.6;
    let blinkProgress = -1;
    let blinkDuration = 0.155;
    let doubleBlinkPending = false;
    let blinkCount = 0;
    let doubleBlinkCount = 0;

    const out = {
      saccadeYaw: 0,
      saccadePitch: 0,
      blink: 0,
      isDoubleBlink: false,
      blinkCount: 0,
      doubleBlinkCount: 0
    };

    function step(dt, opts) {
      const safeDt = Number.isFinite(dt) && dt > 0 ? Math.min(dt, 0.2) : 0.016;
      const allowSaccade = opts?.allowSaccade !== false;
      const allowBlink = opts?.allowBlink !== false;
      const focus = clamp(Number.isFinite(opts?.focus) ? opts.focus : 0.55, 0, 1);
      const energy = clamp(Number.isFinite(opts?.energy) ? opts.energy : 0.70, 0, 1);
      const stress = clamp(Number.isFinite(opts?.stress) ? opts.stress : 0.15, 0, 1);

      if (allowSaccade) {
        saccadeTimer -= safeDt;
        if (saccadeTimer <= 0) {
          saccadeTick++;
          const r1 = hashUnit(saccadeTick * 3 + 1);
          const r2 = hashUnit(saccadeTick * 3 + 2);
          const r3 = hashUnit(saccadeTick * 3 + 3);
          const ampScale = clamp(1.12 - focus * 0.58 + stress * 0.22, 0.40, 1.25);
          saccadeGoalYaw = (r1 * 2 - 1) * 2.1 * DEG * ampScale;
          saccadeGoalPitch = (r2 * 2 - 1) * 1.15 * DEG * ampScale;
          const holdScale = clamp(0.78 + focus * 0.65 - stress * 0.22, 0.52, 1.55);
          saccadeTimer = (0.48 + r3 * 0.92) * holdScale;
        }
        out.saccadeYaw = stepSpring(yawSpring, saccadeGoalYaw, 28, safeDt);
        out.saccadePitch = stepSpring(pitchSpring, saccadeGoalPitch, 28, safeDt);
      }

      let blinkVal = 0;
      if (allowBlink) {
        if (blinkProgress >= 0) {
          blinkProgress += safeDt;
          if (blinkProgress >= blinkDuration) {
            blinkProgress = -1;
            if (doubleBlinkPending) {
              doubleBlinkPending = false;
              blinkTick++;
              blinkTimer = 0.10 + hashUnit(blinkTick * 5 + 4) * 0.06;
              blinkDuration = 0.13;
              out.isDoubleBlink = true;
            } else {
              blinkTick++;
              const rGap = hashUnit(blinkTick * 5 + 1);
              const rDbl = hashUnit(blinkTick * 5 + 2);
              const intervalScale = clamp(0.82 + focus * 0.36 - (1 - energy) * 0.18, 0.65, 1.35);
              blinkTimer = (2.7 + rGap * 2.1) * intervalScale;
              blinkDuration = energy <= 0.35 ? 0.195 : 0.155;
              doubleBlinkPending = rDbl < 0.24;
              out.isDoubleBlink = false;
            }
          } else {
            const u = clamp(blinkProgress / Math.max(0.05, blinkDuration), 0, 1);
            blinkVal = Math.pow(Math.sin(Math.PI * Math.pow(u, 0.82)), 1.35);
          }
        } else {
          blinkTimer -= safeDt;
          if (blinkTimer <= 0) {
            blinkProgress = 0;
            blinkCount++;
            if (out.isDoubleBlink) doubleBlinkCount++;
          }
        }
      } else {
        blinkProgress = -1;
        doubleBlinkPending = false;
        out.isDoubleBlink = false;
      }

      out.blink = blinkVal;
      out.blinkCount = blinkCount;
      out.doubleBlinkCount = doubleBlinkCount;
      return out;
    }

    return { step, state: out };
  }

  // ----------------------------------------------------------------------------
  // 4. Soul 5-Axis Mood Ambient Bridge
  // ----------------------------------------------------------------------------
  const DEFAULT_MOOD = Object.freeze({
    energy: 0.70,
    focus: 0.55,
    rapport: 0.60,
    stress: 0.15,
    empathy: 0.60,
    label: "calm"
  });

  function computeMoodLabel(m) {
    if (m.stress >= 0.50 && m.empathy >= 0.65) return "concerned-supportive";
    if (m.stress >= 0.50) return "tense-focused";
    if (m.energy <= 0.35) return "sleepy";
    if (m.focus >= 0.75) return "deep-focus";
    if (m.energy >= 0.78 && m.rapport >= 0.68) return "upbeat-warm";
    if (m.rapport >= 0.75) return "warm";
    if (m.energy >= 0.78) return "upbeat";
    return "calm";
  }

  function normalizeMood(raw) {
    if (!raw || typeof raw !== "object") return { ...DEFAULT_MOOD };
    const unit = (v, fb) => (v !== null && v !== "" && typeof v !== "boolean" && Number.isFinite(Number(v)) ? clamp(Number(v), 0, 1) : fb);
    const m = {
      energy: unit(raw.energy, DEFAULT_MOOD.energy),
      focus: unit(raw.focus, DEFAULT_MOOD.focus),
      rapport: unit(raw.rapport, DEFAULT_MOOD.rapport),
      stress: unit(raw.stress, DEFAULT_MOOD.stress),
      empathy: unit(raw.empathy, DEFAULT_MOOD.empathy),
      label: ""
    };
    const rawLabel = typeof raw.label === "string" ? raw.label.trim() : "";
    m.label = rawLabel || computeMoodLabel(m);
    return m;
  }

  // Maps the 5-axis [0, 1] Soul mood vector to bounded ambient motion parameters:
  //   - energy -> cadenceScale + drowsiness threshold (<= 0.35)
  //   - focus -> reading-scan steadiness + gaze hold
  //   - rapport -> glance-up frequency + warm smile bias (strictly <= 0.25)
  //   - stress/empathy -> posture tension / softening
  function deriveMoodProfile(raw) {
    const m = normalizeMood(raw);
    const drowsy = m.energy <= 0.35;
    const drowsyWeight = drowsy ? clamp((0.35 - m.energy) / 0.35, 0.25, 1.0) : 0;
    const cadenceScale = clamp(0.68 + m.energy * 0.52, 0.68, 1.22);
    const scanSteadiness = clamp(1.0 - m.focus * 0.55, 0.38, 1.0);
    const gazeHoldScale = clamp(0.75 + m.focus * 0.65, 0.75, 1.40);
    const glanceFreqScale = clamp(0.72 + m.rapport * 0.68, 0.72, 1.40);
    const smileBias = clamp(((m.rapport - 0.35) / 0.65) * 0.25, 0, 0.25);
    const postureTension = clamp(m.stress * 0.85 - m.empathy * 0.25, 0, 1);
    const postureSoftening = clamp(m.empathy * 0.75 - m.stress * 0.20, 0, 1);
    const lidDroop = drowsy ? clamp(drowsyWeight * 0.24, 0, 0.24) : 0;
    return {
      mood: m,
      drowsy,
      drowsyWeight,
      cadenceScale,
      scanSteadiness,
      gazeHoldScale,
      glanceFreqScale,
      smileBias,
      postureTension,
      postureSoftening,
      lidDroop
    };
  }

  // ----------------------------------------------------------------------------
  // 5. Live Bleed / Roam Metafiction Breakout Choreography Controller
  // ----------------------------------------------------------------------------
  const BLEED_MAX_PX = 48;

  function parseBreakoutTarget(target) {
    if (typeof target === "string") {
      const key = target.trim().toLowerCase();
      if (key === "rail-alert" || key === "right" || key === "stage") return { dirX: 1, dirY: 0.18, reach: 1.0, label: key };
      if (key === "top" || key === "topbar") return { dirX: 0.45, dirY: 0.45, reach: 0.9, label: key };
      if (key === "prop-fetch" || key === "coffee" || key === "note") return { dirX: 1, dirY: 0.12, reach: 1.0, label: key };
      const coords = key.match(/^(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)$/);
      if (coords) {
        const nx = clamp(parseFloat(coords[1]), -1, 1);
        const ny = clamp(parseFloat(coords[2]), -1, 1);
        return { dirX: nx === 0 ? 0.85 : nx, dirY: ny, reach: 1.0, label: key };
      }
      return { dirX: 1, dirY: 0.15, reach: 1.0, label: key };
    }
    if (target && typeof target === "object") {
      const nx = Number.isFinite(target.x) ? clamp(target.x, -1, 1) : 1;
      const ny = Number.isFinite(target.y) ? clamp(target.y, -1, 1) : 0.15;
      return { dirX: nx === 0 ? 0.85 : nx, dirY: ny, reach: 1.0, label: typeof target.label === "string" ? target.label : "coords" };
    }
    return { dirX: 1, dirY: 0.15, reach: 1.0, label: "" };
  }

  function createBreakoutController(opts = {}) {
    const idleRoamInterval = Number.isFinite(opts.idleRoamInterval) && opts.idleRoamInterval > 5
      ? opts.idleRoamInterval : 75;

    let mode = "docked"; // 'docked' | 'bleed' | 'roam'
    let reason = "";
    let manualOverride = false;
    let phase = "idle"; // 'idle' | 'expand' | 'hold' | 'return'
    let elapsed = 0;
    let duration = 0;
    let targetSpec = parseBreakoutTarget("");
    let idleAcc = 0;
    let idleRoamCooldown = idleRoamInterval;
    let abortCount = 0;
    let lastAbortReason = "";
    let stridePhase = 0;

    const offsetSpring = createSpringSet(["dx", "dy", "dz", "yaw", "pitch", "roll"]);
    const pad = { top: 0, right: 0, bottom: 0, left: 0 };
    const goalOffset = { dx: 0, dy: 0, dz: 0, yaw: 0, pitch: 0, roll: 0 };
    // Reused output so the additive duck offset never mutates spring state.
    const outOffset = { dx: 0, dy: 0, dz: 0, yaw: 0, pitch: 0, roll: 0 };
    const poseDelta = {
      spine: [0, 0, 0],
      chest: [0, 0, 0],
      upperChest: [0, 0, 0],
      neck: [0, 0, 0],
      head: [0, 0, 0],
      leftUpperArm: [0, 0, 0],
      rightUpperArm: [0, 0, 0]
    };

    const poseKeys = Object.keys(poseDelta);
    const output = { active: false, mode: "docked", reason: "", phase: "idle", manualOverride: false,
      progress: 0, env: 0, pad, worldOffset: outOffset, poseDelta: null, abortCount: 0, lastAbortReason: "" };

    function zeroPoseDelta() {
      for (let i = 0; i < poseKeys.length; i++) {
        const k = poseKeys[i];
        poseDelta[k][0] = 0;
        poseDelta[k][1] = 0;
        poseDelta[k][2] = 0;
      }
    }

    function setManualMode(nextMode) {
      const norm = nextMode === "bleed" || nextMode === "roam" ? nextMode : "docked";
      if (norm === "docked") {
        abortBreakout("manual-docked");
        return mode;
      }
      mode = norm;
      manualOverride = true;
      reason = "manual";
      phase = "hold";
      elapsed = 0;
      duration = 0;
      idleAcc = 0;
      if (norm === "bleed") {
        pad.top = 40;
        pad.right = 44;
        pad.bottom = 16;
        pad.left = 12;
      }
      return mode;
    }

    function triggerBleed(spec = {}) {
      mode = "bleed";
      manualOverride = false;
      reason = typeof spec.reason === "string" && spec.reason ? spec.reason : "directed-bleed";
      targetSpec = parseBreakoutTarget(spec.target);
      duration = clamp(Number.isFinite(spec.duration) ? spec.duration : 2.6, 0.9, 12.0);
      elapsed = 0;
      phase = "expand";
      idleAcc = 0;
      return true;
    }

    function triggerRoam(spec = {}) {
      mode = "roam";
      manualOverride = false;
      reason = typeof spec.reason === "string" && spec.reason ? spec.reason : "directed-roam";
      targetSpec = parseBreakoutTarget(spec.target);
      duration = clamp(Number.isFinite(spec.duration) ? spec.duration : 4.6, 1.8, 12.0);
      elapsed = 0;
      phase = "expand";
      idleAcc = 0;
      return true;
    }

    function easeOut(easeReason = "script-owned") {
      if (mode === "docked") return false;
      const wasManual = manualOverride;
      if (wasManual) {
        manualOverride = false;
        duration = mode === "roam" ? 1.8 : 0.9;
      }
      const roam = mode === "roam";
      const totalDur = Math.max(roam ? 1.0 : 0.4, duration);
      const expandT = Math.min(roam ? 0.75 : 0.42, totalDur * (roam ? 0.28 : 0.24));
      const returnT = Math.min(roam ? 0.80 : 0.55, totalDur * (roam ? 0.28 : 0.26));
      const holdEnd = Math.max(expandT, totalDur - returnT);
      if (wasManual) elapsed = totalDur - returnT;
      else if (elapsed >= holdEnd) return true;
      else if (elapsed < expandT) {
        const u = clamp(elapsed / Math.max(0.05, expandT), 0, 1);
        elapsed = totalDur - u * returnT;
      } else elapsed = holdEnd;
      phase = "return";
      return true;
    }

    function abortBreakout(abortReason = "interrupted") {
      const wasActive = mode !== "docked";
      mode = "docked";
      manualOverride = false;
      reason = "";
      phase = "idle";
      elapsed = 0;
      duration = 0;
      idleAcc = 0;
      stridePhase = 0;
      pad.top = 0;
      pad.right = 0;
      pad.bottom = 0;
      pad.left = 0;
      goalOffset.dx = 0;
      goalOffset.dy = 0;
      goalOffset.dz = 0;
      goalOffset.yaw = 0;
      goalOffset.pitch = 0;
      goalOffset.roll = 0;
      offsetSpring.snap(goalOffset);
      zeroPoseDelta();
      if (wasActive) {
        abortCount++;
        lastAbortReason = String(abortReason || "interrupted");
      }
      return wasActive;
    }

    function step(dt, ctx = {}) {
      const safeDt = Number.isFinite(dt) && dt > 0 ? Math.min(dt, 0.2) : 0.016;
      // Breakout timelines run on wall time when the caller supplies it: the
      // stage clamps per-frame dt (50 ms), so a slow renderer would otherwise
      // stretch a 1.8 s roam far past its nominal duration.
      const clockDt = Number.isFinite(ctx.clockDt) && ctx.clockDt > safeDt ? Math.min(ctx.clockDt, 0.5) : safeDt;
      const allowIdleRoam = !!ctx.allowIdleRoam && !manualOverride && mode === "docked";

      if (allowIdleRoam) {
        idleAcc += safeDt;
        if (idleAcc >= idleRoamCooldown) {
          idleAcc = 0;
          idleRoamCooldown = idleRoamInterval * (0.9 + hashUnit(abortCount + 11) * 0.4);
          triggerRoam({ reason: "idle-prop-fetch", target: "prop-fetch", duration: 4.8 });
        }
      } else if (mode === "docked") {
        idleAcc = 0;
      }

      zeroPoseDelta();
      goalOffset.dx = 0;
      goalOffset.dy = 0;
      goalOffset.dz = 0;
      goalOffset.yaw = 0;
      goalOffset.pitch = 0;
      goalOffset.roll = 0;
      // Live expand/hold/return envelope (0..1) of an automatic breakout.
      let liveEnv = 0;

      if (mode === "bleed") {
        if (!manualOverride) {
          elapsed += clockDt;
          const totalDur = Math.max(0.4, duration);
          const expandT = Math.min(0.42, totalDur * 0.24);
          const returnT = Math.min(0.55, totalDur * 0.26);
          const holdEnd = Math.max(expandT, totalDur - returnT);
          let env;
          if (elapsed < expandT) {
            phase = "expand";
            env = smoothstep(elapsed / Math.max(0.05, expandT));
          } else if (elapsed < holdEnd) {
            phase = "hold";
            env = 1.0;
          } else {
            phase = "return";
            env = smoothstep((totalDur - elapsed) / Math.max(0.05, returnT));
          }
          liveEnv = env;
          const dir = targetSpec.dirX >= 0 ? 1 : -1;
          if (reason === "knock-recoil") {
            pad.top = Math.round(44 * env);
            pad.right = Math.round(24 * env);
            pad.bottom = 0;
            pad.left = Math.round(12 * env);
            goalOffset.dy = 0.036 * env;
            goalOffset.dz = -0.025 * env;
            goalOffset.pitch = -4.0 * DEG * env;
          } else if (reason === "merong-lean") {
            pad.top = Math.round(36 * env);
            pad.right = Math.round(44 * env);
            pad.bottom = 0;
            pad.left = 0;
            goalOffset.dx = 0.045 * env;
            goalOffset.dy = 0.016 * env;
            goalOffset.dz = 0.042 * env;
            goalOffset.roll = -6.5 * DEG * env;
            poseDelta.chest[2] = -0.055 * env;
            poseDelta.head[1] = 0.08 * env;
          } else if (reason === "rail-alert") {
            // Seated peek: hips stay behind the laptop (no root move), the
            // spine chain bends and turns toward the rail, and the hands stay
            // on the keys (avatar.js desk arm lock absorbs the shoulder shift).
            pad.top = Math.round(40 * env);
            pad.right = Math.round(BLEED_MAX_PX * env);
            pad.bottom = 0;
            pad.left = 0;
            poseDelta.spine[1] = 0.07 * dir * env;
            poseDelta.spine[2] = -0.03 * dir * env;
            poseDelta.chest[1] = 0.06 * dir * env;
            poseDelta.chest[2] = -0.035 * dir * env;
            poseDelta.upperChest[1] = 0.04 * dir * env;
            poseDelta.upperChest[2] = -0.025 * dir * env;
            poseDelta.neck[1] = 0.07 * dir * env;
            poseDelta.neck[2] = -0.02 * dir * env;
            poseDelta.head[0] = -0.04 * env;
            poseDelta.head[1] = 0.14 * dir * env;
            poseDelta.head[2] = -0.03 * dir * env;
          } else {
            // directed-bleed: lean smoothly past top/right slot rim
            pad.top = Math.round(40 * env);
            pad.right = Math.round(BLEED_MAX_PX * env);
            pad.bottom = 0;
            pad.left = 0;
            goalOffset.dx = 0.068 * dir * env;
            goalOffset.dy = 0.024 * env;
            goalOffset.dz = 0.032 * env;
            goalOffset.yaw = 9.5 * DEG * dir * env;
            goalOffset.roll = -4.6 * DEG * dir * env;
            poseDelta.spine[1] = 0.08 * dir * env;
            poseDelta.head[1] = 0.15 * dir * env;
            poseDelta.head[2] = -0.05 * dir * env;
          }
          if (elapsed >= totalDur) {
            mode = "docked";
            reason = "";
            phase = "idle";
            elapsed = 0;
            pad.top = pad.right = pad.bottom = pad.left = 0;
          }
        }
      } else if (mode === "roam") {
        if (!manualOverride) {
          elapsed += clockDt;
          const totalDur = Math.max(1.0, duration);
          const expandT = Math.min(0.75, totalDur * 0.28);
          const returnT = Math.min(0.80, totalDur * 0.28);
          const holdEnd = Math.max(expandT, totalDur - returnT);
          let env;
          if (elapsed < expandT) {
            phase = "expand";
            env = smoothstep(elapsed / Math.max(0.05, expandT));
          } else if (elapsed < holdEnd) {
            phase = "hold";
            env = 1.0;
          } else {
            phase = "return";
            env = smoothstep((totalDur - elapsed) / Math.max(0.05, returnT));
          }
          liveEnv = env;
          const dir = targetSpec.dirX >= 0 ? 1 : -1;
          const moveEnv = phase === "hold" ? 0.15 : 1.0;
          stridePhase += safeDt * 7.2 * (0.4 + 0.6 * moveEnv);
          const stride = Math.sin(stridePhase) * moveEnv * env;
          const bob = Math.abs(Math.sin(stridePhase)) * 0.018 * moveEnv * env;
          const holdSpan = Math.max(0.1, holdEnd - expandT);
          const reach = phase === "hold" ? Math.sin(clamp((elapsed - expandT) / holdSpan, 0, 1) * Math.PI) : 0;

          // Step/glide cleanly right/up out of #rail-companion-slot into viewport
          // while staying safely away from the near plane (dz <= +0.08).
          goalOffset.dx = 0.42 * dir * env;
          goalOffset.dy = 0.052 * clamp(targetSpec.dirY + 0.45, 0, 1) * env + bob;
          goalOffset.dz = 0.065 * env;
          goalOffset.yaw = (phase === "return" ? -14 : 16) * DEG * dir * env;
          goalOffset.roll = -4.2 * DEG * dir * env + stride * 1.8 * DEG;

          poseDelta.spine[0] = 0.04 * env;
          poseDelta.spine[1] = 0.11 * dir * env;
          poseDelta.head[1] = 0.17 * dir * env;
          poseDelta.leftUpperArm[0] = -0.26 * reach + stride * 0.14;
          poseDelta.rightUpperArm[0] = -0.14 * reach - stride * 0.14;

          if (elapsed >= totalDur) {
            mode = "docked";
            reason = "";
            phase = "idle";
            elapsed = 0;
          }
        }
      } else {
        pad.top = pad.right = pad.bottom = pad.left = 0;
      }

      const omega = mode === "roam" ? 11 : 14;
      const live = offsetSpring.step(goalOffset, omega, safeDt);
      outOffset.dx = live.dx;
      outOffset.dy = live.dy + (Number.isFinite(ctx.duckDy) ? ctx.duckDy : 0);
      outOffset.dz = live.dz + (Number.isFinite(ctx.duckDz) ? ctx.duckDz : 0);
      outOffset.yaw = live.yaw;
      outOffset.pitch = live.pitch;
      outOffset.roll = live.roll;

      output.active = mode !== "docked";
      output.mode = mode;
      output.reason = reason;
      output.phase = phase;
      output.manualOverride = manualOverride;
      output.progress = duration > 0 ? clamp(elapsed / duration, 0, 1) : 0;
      output.env = output.active && !manualOverride ? clamp(liveEnv, 0, 1) : 0;
      output.poseDelta = output.active && !manualOverride ? poseDelta : null;
      output.abortCount = abortCount;
      output.lastAbortReason = lastAbortReason;
      return output;
    }

    function getState() {
      return {
        active: mode !== "docked",
        mode,
        reason,
        phase,
        manualOverride,
        progress: duration > 0 ? Number(clamp(elapsed / duration, 0, 1).toFixed(3)) : 0,
        pad: { ...pad },
        worldOffset: { ...offsetSpring.values },
        abortCount,
        lastAbortReason
      };
    }

    return {
      setManualMode,
      triggerBleed,
      triggerRoam,
      easeOut,
      abortBreakout,
      step,
      getState
    };
  }

  Object.assign(C, {
    vrmMotion: {
      PHASE_KEYS,
      DEFAULT_MOOD,
      BLEED_MAX_PX,
      createPhaseClock,
      createSpring,
      snapSpring,
      stepSpring,
      createSpringSet,
      createEyeBehavior,
      computeMoodLabel,
      normalizeMood,
      deriveMoodProfile,
      createBreakoutController
    }
  });
})(window.WsCompanion);
