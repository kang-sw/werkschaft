(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead Pose Math Primitives & Pure Choreography Beat Evaluators
  // ============================================================================
  // Loaded before dashboard-companion-vrm-pose.js, which owns the pure-FK
  // posture calculator, 30-bone finger presets, palm-frame solver, and the
  // unified C.vrmCoLeadPose surface.

  const DEG = Math.PI / 180;

  function clamp(v, lo, hi) {
    return v < lo ? lo : (v > hi ? hi : v);
  }

  function lerp(a, b, t) {
    return a + (b - a) * t;
  }

  function easeInCubic(t) {
    const u = clamp(t, 0, 1);
    return u * u * u;
  }

  function easeOutCubic(t) {
    const u = 1 - clamp(t, 0, 1);
    return 1 - u * u * u;
  }

  function easeInOutCubic(t) {
    const u = clamp(t, 0, 1);
    return u < 0.5 ? 4 * u * u * u : 1 - Math.pow(-2 * u + 2, 3) / 2;
  }

  function dampAlpha(rate, dt) {
    const safeDt = Number.isFinite(dt) && dt > 0 ? Math.min(dt, 0.2) : 0.016;
    return 1 - Math.exp(-rate * safeDt);
  }

  function damp(cur, target, rate, dt) {
    const a = dampAlpha(rate, dt);
    return cur + (target - cur) * a;
  }

  // Deterministic pseudo-random in [0, 1) for natural non-metronomic burst lengths.
  function hashPhase(n) {
    const x = Math.sin((n + 1) * 12.9898 + 78.233) * 43758.5453;
    return x - Math.floor(x);
  }

  // Mirror a VRM 1.0 left-side XYZ Euler triple to the right side across the YZ plane.
  function mirrorLR(rx, ry, rz) {
    return [rx, -ry, -rz];
  }

  // Pure choreography pose/target evaluators shared by dashboard-companion-vrm-colead.js.
  function evalDizzyBeat(p) {
    const { inDizzySway, forcedDizzy, forcedDizzyShake, forcedDizzyRecover, dizzyElapsed, recoverDur, elapsed, gx, baseScale, baseVisH } = p;
    if (inDizzySway) {
      const dizzyTime = forcedDizzy ? (elapsed > 0.01 ? elapsed : 0.65) : dizzyElapsed;
      const env = forcedDizzy ? 1.0 : clamp(dizzyElapsed / 0.28, 0, 1);
      const flutter = 0.14 + 0.14 * (0.5 + 0.5 * Math.sin(dizzyTime * 5.2));
      return {
        dizzyTime,
        wantHeadYaw: Math.sin(dizzyTime * 3.6) * 8.8 * DEG * env,
        wantHeadPitch: (3.4 + Math.sin(dizzyTime * 7.2) * 3.0) * DEG * env,
        extraHeadRoll: Math.cos(dizzyTime * 3.6) * 8.5 * DEG * env,
        eyeYaw: Math.sin(dizzyTime * 4.4) * 11.5 * DEG * env,
        eyePitch: (2.0 + Math.cos(dizzyTime * 4.4) * 5.8) * DEG * env,
        targetOffset: { dx: -baseScale * 0.03 * env, dy: -baseVisH * 0.062 * env, dz: -baseScale * 0.01 * env, rx: 3.5 * DEG * env, ry: 0, rz: -5.2 * DEG * env },
        targetDizzyFxAlpha: env,
        glowMultiplier: 0.48,
        exprOverlay: { mode: "dizzy", surprised: 0.36 * env, sad: 0.22 * env, relaxed: 0.10 * env, blink: flutter * env, allowBlink: false }
      };
    }
    const r = forcedDizzyShake ? 0.24 : (forcedDizzyRecover ? 0.78 : clamp(dizzyElapsed / recoverDur, 0, 1));
    const liftE = easeOutCubic(clamp(r / 0.78, 0, 1));
    const targetOffset = {
      dx: lerp(-baseScale * 0.03, 0, liftE), dy: lerp(-baseVisH * 0.062, 0, liftE), dz: lerp(-baseScale * 0.01, 0, liftE),
      rx: lerp(3.5 * DEG, 0, liftE), ry: 0, rz: lerp(-5.2 * DEG, 0, liftE)
    };
    const targetDizzyFxAlpha = clamp(1 - r / 0.34, 0, 1);
    if (r < 0.48) {
      const u = r / 0.48;
      const blink1 = Math.exp(-Math.pow((u - 0.26) / 0.14, 2));
      const blink2 = Math.exp(-Math.pow((u - 0.72) / 0.14, 2));
      return {
        dizzyTime: elapsed,
        wantHeadYaw: forcedDizzyShake ? 7.4 * DEG : Math.sin(u * Math.PI * 2.5) * 8.2 * DEG * (1 - u * 0.35),
        wantHeadPitch: 2.5 * DEG,
        extraHeadRoll: forcedDizzyShake ? -4.2 * DEG : Math.sin(u * Math.PI * 2.0) * 3.8 * DEG * (1 - u * 0.4),
        eyeYaw: 0, eyePitch: 0, targetOffset, targetDizzyFxAlpha,
        glowMultiplier: lerp(0.52, 0.92, u),
        exprOverlay: { mode: "dizzy-shake", blink: forcedDizzyShake ? 0.78 : clamp(Math.max(blink1, blink2) * 0.88, 0, 0.9), sad: 0.14 * (1 - u), relaxed: 0.18 + 0.12 * u, happy: 0.14 * u, allowBlink: false }
      };
    }
    const u = (r - 0.48) / 0.52;
    const smileEnv = forcedDizzyRecover ? 1.0 : Math.sin(clamp(u, 0, 1) * Math.PI * 0.85 + 0.15);
    return {
      dizzyTime: elapsed,
      wantHeadYaw: gx * 3.0 * DEG,
      wantHeadPitch: lerp(0.5 * DEG, 4.2 * DEG, forcedDizzyRecover ? 0.22 : u),
      extraHeadRoll: 7.5 * DEG * smileEnv,
      eyeYaw: gx * 5 * DEG,
      eyePitch: lerp(1.8 * DEG, -6.5 * DEG, forcedDizzyRecover ? 0.12 : u),
      targetOffset, targetDizzyFxAlpha, glowMultiplier: 1.0,
      exprOverlay: { mode: "dizzy-recover", happy: 0.54 * smileEnv, relaxed: 0.22 * smileEnv, allowBlink: true }
    };
  }

  // Deep under-desk fetch. swap-out: a small anticipation rise, then the hips
  // drop and the torso pitches deep while both arms reach below the desk and
  // the laptop sinks fully out of frame (trough by SWAP_DIVE_END), followed by
  // a rummaging hold; the caller swaps the look at the end of swap-out. swap-in
  // heaves back up (laptop pops ~3.5% of the view past rest); swap-settle is a
  // decaying bounce into typing. duck (-0.08..1) / reach (0..1) drive the body
  // (computeCoLeadTargets + hips drop); immediateOffset keeps the laptop exact.
  const SWAP_ANTICIPATION_END = 0.1;
  const SWAP_DIVE_END = 0.56;
  const SWAP_TROUGH_DEPTH = 0.48;
  const ZERO_OFFSET = Object.freeze({ dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 });
  // Without vrm-variants.js the dive falls back to a plain vertical sink.
  const FLAT_SWAP = Object.freeze({ dx: 0, dz: 0, rx: 0, ry: 0, rz: 0, yaw: 0, wiggle: 0, roll: 0, eye: 0, sweep: 0, nod: 0, tuck: 0, settleYaw: 0, settleRoll: 0 });
  function evalSwapBeat(p) {
    const { forcedSwapOut, forcedSwapIn, outDur, inDur, settleDur, swapElapsed, swapDir, swapStartPose, gx, baseScale, baseVisH, lidDrop = 0 } = p;
    const totalDur = outDur + inDur + settleDur;
    const tSwap = forcedSwapOut ? outDur * 0.72 : (forcedSwapIn ? outDur + inDur * 0.34 : clamp(swapElapsed, 0, totalDur));
    const swapProgress = clamp(tSwap / totalDur, 0, 1);
    // Direction profile (swapDir -1 left / 0 center / +1 right, vrm-variants.js):
    // the laptop sinks and heaves back on one side, so its path never jumps;
    // head/eye/sweep curves run on from the dive into the heave.
    const P = C.vrmVariants?.swapProfile?.(swapDir) || FLAT_SWAP;
    const tr = { dx: P.dx * baseScale, dy: -Math.max(baseVisH * SWAP_TROUGH_DEPTH, lidDrop), dz: P.dz * baseScale, rx: P.rx, ry: P.ry, rz: P.rz };
    if (tSwap < outDur) {
      const u = clamp(tSwap / Math.max(0.05, outDur), 0, 1);
      const ant = u < SWAP_ANTICIPATION_END ? Math.sin((u / SWAP_ANTICIPATION_END) * Math.PI) : 0;
      const e = easeInOutCubic((u - SWAP_ANTICIPATION_END) / (SWAP_DIVE_END - SWAP_ANTICIPATION_END));
      const hold = u > SWAP_DIVE_END ? (u - SWAP_DIVE_END) / (1 - SWAP_DIVE_END) : 0;
      const wiggle = hold > 0 ? Math.sin(hold * Math.PI * 3) : 0;
      const sp = forcedSwapOut ? ZERO_OFFSET : swapStartPose;
      const follow = Math.sin(clamp(u / SWAP_DIVE_END, 0, 1) * Math.PI * 0.5);
      return {
        swapStage: "swap-out", swapProgress, immediateOffset: true,
        duck: -0.08 * ant + e * (1 + 0.03 * wiggle + P.tuck),
        reach: easeInOutCubic((u - 0.16) / 0.4),
        targetOffset: {
          dx: lerp(sp.dx, tr.dx, e) + wiggle * baseScale * 0.01,
          dy: lerp(sp.dy, tr.dy, e) + ant * baseVisH * 0.012,
          dz: lerp(sp.dz, tr.dz, e), rx: lerp(sp.rx, tr.rx, e), ry: lerp(sp.ry, tr.ry, e), rz: lerp(sp.rz, tr.rz, e)
        },
        swapSweep: P.sweep * follow,
        wantHeadYaw: P.yaw * follow + P.wiggle * wiggle, wantHeadPitch: (6.8 + 7.2 * e) * DEG + P.nod * e, extraHeadRoll: P.roll * follow,
        eyeYaw: P.eye * follow, eyePitch: -11.5 * DEG, glowMultiplier: lerp(1.0, 0.25, e),
        exprOverlay: { mode: "swap-out", happy: 0.16 * (1 - e), relaxed: 0.10, surprised: 0.18 * e, allowBlink: true }
      };
    }
    if (tSwap < outDur + inDur) {
      const v = clamp((tSwap - outDur) / inDur, 0, 1);
      const e = easeOutCubic(v);
      // Heave: rises fast while the side slide/tilt lag (a lively arc), then
      // overshoots rest late; its exit slope matches the settle bounce's entry
      // so the hand-off reads as one spring.
      const ex = easeInOutCubic(v);
      const pop = Math.sin(v * Math.PI) * v * v;
      const sweepIn = 1 - e;
      return {
        swapStage: "swap-in", swapProgress, immediateOffset: true,
        duck: sweepIn * (1 + P.tuck) - 0.14 * pop,
        reach: 1 - easeOutCubic(v / 0.7),
        targetOffset: { dx: lerp(tr.dx, 0, ex), dy: lerp(tr.dy, 0, e) + pop * baseVisH * 0.08, dz: lerp(tr.dz, 0, e), rx: lerp(tr.rx, 0, e), ry: lerp(tr.ry, 0, ex), rz: lerp(tr.rz, 0, ex) },
        swapSweep: P.sweep * sweepIn,
        wantHeadYaw: P.yaw * sweepIn, wantHeadPitch: (5.4 + 8.6 * sweepIn) * DEG + P.nod * sweepIn, extraHeadRoll: P.roll * sweepIn,
        eyeYaw: P.eye * sweepIn, eyePitch: lerp(-11.5, -9.2, e) * DEG, glowMultiplier: lerp(0.25, 1.08, e),
        exprOverlay: { mode: "swap-in", happy: 0.22 + 0.08 * e, relaxed: 0.12, allowBlink: true }
      };
    }
    const w = clamp((tSwap - outDur - inDur) / settleDur, 0, 1);
    const nodPulse = Math.sin(w * Math.PI);
    const bounce = Math.sin(w * Math.PI * 2) * Math.exp(-4.5 * w);
    return {
      swapStage: "swap-settle", swapProgress, immediateOffset: true,
      duck: 0.14 * bounce, reach: 0,
      targetOffset: { dx: 0, dy: -baseVisH * 0.03 * bounce, dz: 0, rx: 0, ry: 0, rz: 0 }, swapSweep: 0,
      wantHeadYaw: gx * 2.5 * DEG + P.settleYaw * nodPulse, wantHeadPitch: (5.4 + 3.2 * nodPulse) * DEG, extraHeadRoll: P.settleRoll * nodPulse,
      eyeYaw: gx * 4.5 * DEG, eyePitch: -9.2 * DEG, glowMultiplier: 1.05,
      exprOverlay: { mode: "swap-settle", happy: 0.16 + 0.18 * nodPulse, relaxed: 0.09 + 0.08 * nodPulse, allowBlink: true }
    };
  }

  function evalKnockBeat(p) {
    const { activeKnockKind, forcedWakeupJolt, forcedAnnoyedTap, forcedKnockStartle, knockElapsed, knockDuration, gx, knockX, knockY } = p;
    if (activeKnockKind === "wakeup-jolt") {
      const env = forcedWakeupJolt ? 1.0 : Math.sin(clamp(knockElapsed / Math.max(0.2, knockDuration), 0, 1) * Math.PI);
      return {
        wantHeadYaw: gx * 4 * DEG, wantHeadPitch: -4.2 * DEG * env, extraHeadRoll: 4.0 * DEG * env,
        eyeYaw: gx * 6 * DEG, eyePitch: 4.5 * DEG,
        exprOverlay: { mode: "wakeup-jolt", surprised: 1.0, blink: 0.0, allowBlink: false },
        targetActionFxKind: "wakeup-jolt", targetActionFxAlpha: Math.max(0.25, env)
      };
    }
    if (activeKnockKind === "annoyed-tap") {
      const env = forcedAnnoyedTap ? 1.0 : clamp(1 - knockElapsed / Math.max(0.3, knockDuration) * 0.25, 0.3, 1);
      return {
        wantHeadYaw: -5.5 * DEG, wantHeadPitch: -1.2 * DEG, extraHeadRoll: -6.8 * DEG * env,
        eyeYaw: -3.0 * DEG, eyePitch: 2.0 * DEG,
        exprOverlay: { mode: "annoyed-tap", angry: 0.62, blink: 0.10, allowBlink: false },
        targetActionFxKind: "annoyed-tap", targetActionFxAlpha: env
      };
    }
    const t = forcedKnockStartle ? 1.05 : 1.75 * knockElapsed / knockDuration;
    const mix = easeOutCubic(t / 0.28) * easeInOutCubic((1.75 - t) / 0.35);
    const eyeSmile = easeInOutCubic((t - 0.7) / 0.14) * easeInOutCubic((1.4 - t) / 0.14);
    const x = knockX ?? gx * 0.6, y = knockY ?? 0;
    return {
      mix, wantHeadYaw: x * 13 * DEG, wantHeadPitch: y * 5 * DEG, extraHeadRoll: -x * 2 * DEG,
      eyeYaw: x * 7 * DEG, eyePitch: -y * 4 * DEG,
      exprOverlay: { mode: "knock-startle", eyeSmile }
    };
  }

  function evalPhoneBeat(p) {
    const { activePhoneStage, baseScale, baseVisH } = p;
    if (activePhoneStage === "buzz") {
      return {
        wantHeadYaw: 12.5 * DEG, wantHeadPitch: 8.5 * DEG, extraHeadRoll: 4.5 * DEG,
        eyeYaw: 18.0 * DEG, eyePitch: -11.5 * DEG,
        exprOverlay: { mode: "phone-buzz", surprised: 0.36, happy: 0.16, blink: 0.0, allowBlink: false },
        targetActionFxKind: "phone-buzz", targetActionFxAlpha: 1.0
      };
    }
    if (activePhoneStage === "pickup" || activePhoneStage === "typing") {
      return {
        targetOffset: { dx: -baseScale * 0.03, dy: -baseVisH * 0.032, dz: 0, rx: 1.8 * DEG, ry: 0, rz: 0 },
        // Pickup cues blend into the live screen aim with the grip weight.
        wantHeadYaw: 10.5 * DEG, wantHeadPitch: 6.2 * DEG, extraHeadRoll: 5.4 * DEG,
        eyeYaw: 14.5 * DEG, eyePitch: -8.5 * DEG,
        exprOverlay: { mode: activePhoneStage === "typing" ? "phone-typing" : "phone-pickup", happy: 0.28, relaxed: 0.16, allowBlink: true }
      };
    }
    if (activePhoneStage === "browse") {
      // Idle phone browse on an inactive session: same hold, calmer face, no typing.
      return {
        targetOffset: { dx: -baseScale * 0.03, dy: -baseVisH * 0.032, dz: 0, rx: 1.8 * DEG, ry: 0, rz: 0 },
        wantHeadYaw: 9.0 * DEG, wantHeadPitch: 8.0 * DEG, extraHeadRoll: 4.0 * DEG,
        eyeYaw: 12.0 * DEG, eyePitch: -10.0 * DEG,
        exprOverlay: { mode: "phone-browse", happy: 0.10, relaxed: 0.22, allowBlink: true }
      };
    }
    if (activePhoneStage === "facedown-merong") {
      return {
        wantHeadYaw: 4.5 * DEG, wantHeadPitch: -1.8 * DEG, extraHeadRoll: 10.5 * DEG,
        eyeYaw: 3.5 * DEG, eyePitch: 2.0 * DEG,
        exprOverlay: { mode: "phone-facedown-merong", wink: 1.0, happy: 0.72, merong: 0.85, allowBlink: false },
        targetActionFxKind: "phone-facedown-merong", targetActionFxAlpha: 1.0
      };
    }
    if (activePhoneStage === "putdown") {
      return {
        wantHeadYaw: 7.5 * DEG, wantHeadPitch: 7.2 * DEG, extraHeadRoll: 2.2 * DEG,
        eyeYaw: 11.0 * DEG, eyePitch: -10.0 * DEG,
        exprOverlay: { mode: "phone-putdown", happy: 0.22, relaxed: 0.14, allowBlink: true }
      };
    }
    return null;
  }

  // Phone prop target: buzz and the face-down merong gag present the phone on
  // the desk beside the laptop, holds lift it into the palm, and every other
  // state parks it off-frame at phoneRestPos (props hides it once parked).
  function evalPhonePropTarget(p) {
    const { activePhoneStage, wantPhoneHold, wantPhoneTyping, phoneIsFacedownNow, elapsed, phases, basePos, baseScale, baseVisH, baseVisHalfW, phoneBasePos, lidTopWorldY } = p;
    const rest = p.phoneRestPos && Number.isFinite(p.phoneRestPos.y) ? p.phoneRestPos : phoneBasePos;
    if (activePhoneStage === "buzz") {
      const vib = Math.sin(Number.isFinite(phases?.phoneVibA) ? phases.phoneVibA : elapsed * 52);
      const vib2 = Math.cos(Number.isFinite(phases?.phoneVibB) ? phases.phoneVibB : elapsed * 46);
      const glow = 0.5 + 0.5 * Math.sin(Number.isFinite(phases?.phoneGlow) ? phases.phoneGlow : elapsed * 14);
      return {
        phoneTarget: { x: phoneBasePos.x + vib * baseScale * 0.016, y: phoneBasePos.y + Math.abs(vib2) * baseScale * 0.008, z: phoneBasePos.z + 0.005, rx: -32 * DEG, ry: -14 * DEG, rz: -6 * DEG + vib * 6.5 * DEG },
        targetPhoneGlow: 0.95 + 0.30 * glow,
        targetBuzzRingAlpha: 0.42 + 0.28 * glow
      };
    }
    if (wantPhoneHold) {
      const thumbAng = Number.isFinite(phases?.thumb) ? phases.thumb : elapsed * 11;
      const thumbJiggle = wantPhoneTyping ? Math.sin(thumbAng) * baseScale * 0.006 : 0;
      const heldX = basePos.x + Math.min(baseScale * 0.46, Math.max(baseScale * 0.34, baseVisHalfW - baseScale * 0.28));
      const heldY = lidTopWorldY + baseVisH * 0.195 + thumbJiggle;
      return {
        phoneTarget: { x: heldX, y: heldY, z: basePos.z - baseScale * 0.03, rx: -8 * DEG, ry: 144 * DEG, rz: 12 * DEG + (wantPhoneTyping ? Math.sin(thumbAng * 0.85) * 2.5 * DEG : 0) },
        targetPhoneGlow: 0.72,
        targetBuzzRingAlpha: 0.0
      };
    }
    if (activePhoneStage === "facedown-merong") {
      return {
        phoneTarget: { x: phoneBasePos.x, y: phoneBasePos.y + baseScale * 0.015, z: phoneBasePos.z + baseScale * 0.01, rx: -36 * DEG, ry: 168 * DEG, rz: -5 * DEG },
        targetPhoneGlow: 0.04,
        targetBuzzRingAlpha: 0.0
      };
    }
    return {
      phoneTarget: { x: rest.x, y: rest.y, z: rest.z, rx: phoneIsFacedownNow ? -44 * DEG : -46 * DEG, ry: phoneIsFacedownNow ? 168 * DEG : -12 * DEG, rz: -6 * DEG },
      targetPhoneGlow: 0.14,
      targetBuzzRingAlpha: 0.0
    };
  }

  Object.assign(C, {
    vrmCoLeadPoseBeats: {
      clamp,
      lerp,
      easeInCubic,
      easeOutCubic,
      easeInOutCubic,
      dampAlpha,
      damp,
      hashPhase,
      mirrorLR,
      evalDizzyBeat,
      evalSwapBeat,
      evalKnockBeat,
      evalPhoneBeat,
      evalPhonePropTarget
    }
  });
})(window.WsCompanion);
