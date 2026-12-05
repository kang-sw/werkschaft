(function (C, W) {
  "use strict";
  // Canonical sentinel registry shared by live playback and Rig Studio.
  const SENTINEL_REGISTRY = Object.freeze([
    ["idle", true, "none", "idle / ambient"],
    ["laptop_work", true, "laptop", "laptop working"],
    ["phone_hold", false, "smartphone", "phone held"],
    ["phone_typing", true, "smartphone", "phone typing"],
    ["phone_putdown", false, "smartphone", "phone putdown"],
    ["knock_startle", false, "none", "glass knock"],
    ["wakeup_jolt", false, "none", "wake from doze"],
    ["sleepy", true, "none", "sleepy"],
    ["reaction", true, "none", "reaction"],
    ["dizzy", true, "none", "dizzy"],
    ["dizzy_shake", false, "none", "dizzy shake"],
    ["dizzy_recover", false, "none", "dizzy recover"],
    ["annoyed_tap", false, "none", "annoyed tap"],
    ["phone_browse", true, "smartphone", "phone browse"],
    ["phone_facedown_merong", false, "smartphone", "phone facedown merong"]
  ]);
  const SENTINEL_KEYS = Object.freeze(SENTINEL_REGISTRY.map(row => row[0]));
  const SENTINEL_DEFAULTS = Object.freeze(Object.fromEntries(SENTINEL_REGISTRY.map(([key, loop, prop, beat]) => [key, Object.freeze({ loop, prop, beat })])));
  const SENTINEL_LOOP_DEFAULT = Object.freeze(Object.fromEntries(SENTINEL_REGISTRY.map(([key, loop]) => [key, loop])));
  const SENTINEL_STD_SEED = Object.freeze(Object.fromEntries(SENTINEL_KEYS.map(key => [key, "std:motion/" + key])));
  // These seven names were reserved before full-body sentinels shipped.
  const RESERVED_SENTINEL_KEYS = Object.freeze(["idle", "laptop_work", "phone_hold", "phone_typing", "phone_putdown", "knock_startle", "wakeup_jolt"]);
  C.vrmSentinels = { RESERVED_SENTINEL_KEYS, SENTINEL_KEYS, SENTINEL_DEFAULTS, SENTINEL_LOOP_DEFAULT, SENTINEL_STD_SEED };

  // ============================================================================
  // Laptop Pull-Out / Stow Direction Variants (left / center / right)
  // ============================================================================
  // Variants apply ONLY to the swap beat (evalSwapBeat: laptop sinks below the
  // frame and rises back on the chosen side). Steady working/idle keep zero
  // direction weight: the WORK/applyWorkingDirection/laptopDirOffset helpers
  // below are weight-driven and colead.js feeds them 0 outside the swap.
  // Pure, allocation-free helpers shared by dashboard-companion-vrm-pose.js
  // and dashboard-companion-vrm-colead.js (direction bag, swapDir).
  //
  // Directions are viewer-relative: "left" is dir -1 (world -X, the character's
  // right hand side), "center" is 0, "right" is +1. A yaw, a laptop slide (dx)
  // and a laptop yaw (ry) toward the side all share the sign of dir; leaning
  // toward the side is a roll of -dir. Bone deltas are authored once for
  // "right" in VRM 1.0 normalized coordinates and are linear in the signed
  // weight, so "left" is their exact sagittal mirror (mirrorLR: [rx, -ry, -rz]).
  // VRM 0.x conjugation ([-x, y, -z]) happens downstream in vrm-avatar.js, so no
  // direction math here branches on the VRM version.

  const DEG = Math.PI / 180;
  const VARIANTS = Object.freeze(["left", "center", "right"]);
  const DIR_OF = Object.freeze({ left: -1, center: 0, right: 1 });
  // The hero session (laptop seed 0) and every fresh rig start centered, so
  // baseline snapshots keep the symmetric pose until a direction is drawn.
  const HERO_VARIANT = "center";

  function clamp(v, lo, hi) {
    return v < lo ? lo : (v > hi ? hi : v);
  }

  // "left" | "center" | "right" (case-insensitive) or a signed number -> name; else null.
  function normalizeVariant(v) {
    if (typeof v === "number") return Number.isFinite(v) ? variantName(v) : null;
    const key = typeof v === "string" ? v.trim().toLowerCase() : "";
    return Object.hasOwn(DIR_OF, key) ? key : null;
  }

  function variantName(dir) {
    return dir < -0.5 ? "left" : (dir > 0.5 ? "right" : "center");
  }

  function variantDir(v) {
    const name = normalizeVariant(v);
    return name ? DIR_OF[name] : 0;
  }

  // FNV-1a 32-bit hash of a string key (numbers pass through as uint32).
  function fnv1a(key) {
    if (typeof key === "number" && Number.isFinite(key)) return key >>> 0;
    const raw = typeof key === "string" ? key : "";
    let h = 2166136261 >>> 0;
    for (let i = 0; i < raw.length; i++) {
      h ^= raw.charCodeAt(i);
      h = Math.imul(h, 16777619) >>> 0;
    }
    return h >>> 0;
  }

  // 32-bit integer finalizer (lowbias32): a well-spread deterministic hash.
  function mix32(x) {
    x = (x ^ (x >>> 16)) >>> 0;
    x = Math.imul(x, 0x7feb352d) >>> 0;
    x = (x ^ (x >>> 15)) >>> 0;
    x = Math.imul(x, 0x846ca68b) >>> 0;
    return (x ^ (x >>> 16)) >>> 0;
  }

  // Deterministic Fisher-Yates shuffle of the 3-bag seeded by (seed ^ cycle).
  // The first element never equals `avoid` (the last emitted variant), so a
  // refill never repeats the direction that was just shown. Writes into out.
  function shuffleBag(seed, cycle, avoid, out) {
    const bag = Array.isArray(out) ? out : [];
    bag.length = 3;
    bag[0] = VARIANTS[0]; bag[1] = VARIANTS[1]; bag[2] = VARIANTS[2];
    const base = mix32(((seed >>> 0) ^ Math.imul((cycle >>> 0) + 1, 0x9e3779b1)) >>> 0);
    for (let i = bag.length - 1; i > 0; i--) {
      const j = mix32((base + i * 0x85ebca6b) >>> 0) % (i + 1);
      const tmp = bag[i]; bag[i] = bag[j]; bag[j] = tmp;
    }
    if (bag[0] === avoid) {
      const k = 1 + (base & 1);
      bag[0] = bag[k]; bag[k] = avoid;
    }
    return bag;
  }

  // Non-repeating per-rig direction bag. next() draws the next variant (never
  // the one emitted last, across refills, overrides and resets); an override
  // pins every draw to one variant for QA / Rig Studio inspection.
  function createDirectionBag(seedKey) {
    let seed = fnv1a(seedKey), cycle = 0, index = 3, last = HERO_VARIANT, override = null;
    const bag = [];
    function refill() {
      shuffleBag(seed, cycle, last, bag);
      cycle = (cycle + 1) >>> 0;
      index = 0;
    }
    function next() {
      if (override) { last = override; return last; }
      if (index >= 3) refill();
      if (bag[index] === last) {
        // Only after an override or reset: skip ahead inside the bag (or refill).
        if (index < 2) { const tmp = bag[index]; bag[index] = bag[index + 1]; bag[index + 1] = tmp; }
        else refill();
      }
      last = bag[index++];
      return last;
    }
    function reset(key, lastVariant) {
      seed = fnv1a(key);
      cycle = 0;
      index = 3;
      last = normalizeVariant(lastVariant) || HERO_VARIANT;
    }
    function setOverride(v) {
      override = normalizeVariant(v);
      if (override) last = override;
      return override;
    }
    function state() {
      return { seed, cycle, index, last, override, bag: bag.slice() };
    }
    return { next, reset, setOverride, getOverride: () => override, getLast: () => last, state };
  }

  // ---- Pull-out (evalSwapBeat) direction profiles ---------------------------
  // trough: where the laptop sinks (swap-out) and rises back from (swap-in):
  // dx/dz in lid-scale units, rx/ry/rz in radians, the same trough on both
  // halves so the laptop path is continuous even below the frame. yaw/wiggle/
  // roll/eye: head + eye lean toward the side (peak, radians); sweep: torso,
  // shoulder and reaching-arm swing (swapSweep). nod/tuck: center's extra deep
  // nod and forward tuck (duck) for the straight-down peek under the front
  // edge. settleYaw/settleRoll: the cute nodPulse tilt toward the work side.
  function makeSwapProfile(dir) {
    const s = dir < 0 ? -1 : (dir > 0 ? 1 : 0);
    const c = s === 0 ? 1 : 0;
    return Object.freeze({
      dir: s,
      name: variantName(s),
      dx: s * 0.23,
      dz: -0.035 - c * 0.01,
      rx: (11 + c * 4) * DEG,
      ry: -s * 9.5 * DEG,
      rz: -s * 8 * DEG,
      yaw: s * 9.5 * DEG,
      wiggle: (s || 1) * 2.5 * DEG,
      roll: s * 4.2 * DEG,
      eye: s * 14 * DEG,
      sweep: s * 0.85,
      nod: c * 4.5 * DEG,
      tuck: c * 0.07,
      settleYaw: s * 3 * DEG,
      settleRoll: (s ? -s : 1) * 2.4 * DEG
    });
  }
  const SWAP_PROFILES = Object.freeze({ left: makeSwapProfile(-1), center: makeSwapProfile(0), right: makeSwapProfile(1) });

  function swapProfile(dir) {
    return dir < 0 ? SWAP_PROFILES.left : (dir > 0 ? SWAP_PROFILES.right : SWAP_PROFILES.center);
  }

  // ---- Settled working posture ---------------------------------------------
  // Deltas for w = +1 ("right"), radians, VRM 1.0 normalized. Torso yaw + roll
  // spread over spine/chest/upperChest (pitch untouched), a ~4 deg head yaw
  // bias split like computeCoLeadTargets' headYaw (neck 0.36 / cranium 0.64),
  // and the same upper-arm yaw on both arms so the forearms swing together
  // over the angled keyboard. swapLean rolls the torso into the dive side.
  const WORK = Object.freeze({
    spineYaw: 2.8 * DEG,
    chestYaw: 2.2 * DEG,
    upperChestYaw: 1.4 * DEG,
    spineRoll: -1.4 * DEG,
    chestRoll: -1.0 * DEG,
    headYaw: 4.0 * DEG,
    eyeYaw: 3.0 * DEG,
    armYaw: 0.075,
    swapLean: -3.4 * DEG
  });

  function addYawRoll(v, y, z) {
    if (v) { v[1] += y; v[2] += z; }
  }

  // Add the signed working-direction weight w (-1..1) and the live swap sweep
  // (-1..1) to computeCoLeadTargets' targets in place (no allocation).
  function applyWorkingDirection(targets, w, sweep) {
    const dw = Number.isFinite(w) ? clamp(w, -1, 1) : 0;
    const lean = Number.isFinite(sweep) ? clamp(sweep, -1, 1) * WORK.swapLean : 0;
    if (!targets || (dw === 0 && lean === 0)) return targets;
    addYawRoll(targets.spine, dw * WORK.spineYaw, dw * WORK.spineRoll + lean);
    addYawRoll(targets.chest, dw * WORK.chestYaw, dw * WORK.chestRoll + lean * 0.6);
    addYawRoll(targets.upperChest, dw * WORK.upperChestYaw, 0);
    addYawRoll(targets.neck, dw * WORK.headYaw * 0.36, 0);
    addYawRoll(targets.head, dw * WORK.headYaw * 0.64, 0);
    addYawRoll(targets.leftUpperArm, dw * WORK.armYaw, 0);
    addYawRoll(targets.rightUpperArm, dw * WORK.armYaw, 0);
    return targets;
  }

  // ---- Laptop & phone layout --------------------------------------------------
  // Working slide (fraction of the lid scale) and yaw so the lid faces the
  // angled torso/head. LID_HALF_W is the laptop's widest local half-width
  // (lid 1.012 wide) padded for the yawed silhouette; PHONE_HALF_W is the
  // desk phone's projected half-width (body 0.22 wide, tilted and yawed).
  const LAPTOP_DX = 0.12;
  const LAPTOP_RY = 8 * DEG;
  const LID_HALF_W = 0.53;
  const PHONE_HALF_W = 0.13;

  // Widest |dx| (symmetric, so left/right stay mirrored) that keeps both the
  // lid (half-width lidHalf around the laptop center) and the desk phone,
  // which slides with it (outer edge phoneEdge from that center), inside the
  // visible half-width visHalfW at the laptop's depth. Computed once per layout.
  function laptopDirDxMax(visHalfW, lidHalf, phoneEdge) {
    if (!Number.isFinite(visHalfW) || !Number.isFinite(lidHalf)) return 0;
    const room = visHalfW - lidHalf;
    const phoneRoom = Number.isFinite(phoneEdge) ? visHalfW - phoneEdge : room;
    return Math.max(0, Math.min(room, phoneRoom));
  }

  // Signed weight -> { dx, ry } laptop offset (written into out). The caller
  // folds it into the laptop target scaled by (1 - swapWeight), so it never
  // compounds with evalSwapBeat's own dx/ry, and shifts the desk/rest phone by
  // the same dx so it stays beside the laptop.
  function laptopDirOffset(w, baseScale, dirDxMax, out) {
    const o = out || { dx: 0, ry: 0 };
    const dw = Number.isFinite(w) ? clamp(w, -1, 1) : 0;
    const lim = Number.isFinite(dirDxMax) ? Math.max(0, dirDxMax) : Infinity;
    const bs = Number.isFinite(baseScale) ? baseScale : 0;
    o.dx = clamp(dw * bs * LAPTOP_DX, -lim, lim);
    o.ry = dw * LAPTOP_RY;
    return o;
  }

  const api = Object.freeze({
    VARIANTS,
    HERO_VARIANT,
    SWAP_PROFILES,
    WORK,
    LAPTOP_DX,
    LAPTOP_RY,
    LID_HALF_W,
    PHONE_HALF_W,
    normalizeVariant,
    variantName,
    variantDir,
    fnv1a,
    shuffleBag,
    createDirectionBag,
    swapProfile,
    applyWorkingDirection,
    laptopDirDxMax,
    laptopDirOffset
  });
  C.vrmVariants = api;
  W.WsCompanionVrmVariants = api;
})(window.WsCompanion, window);
