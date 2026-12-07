(function (C) {
  "use strict";

  // ============================================================================
  // Shared Pose Math Primitives
  // ============================================================================
  // Loaded before dashboard-companion-vrm-pose.js, which owns the pure-FK
  // posture calculator, 30-bone finger presets, palm-frame solver, and the
  // unified C.vrmCoLeadPose surface.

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
      mirrorLR
    }
  });
})(window.WsCompanion);
