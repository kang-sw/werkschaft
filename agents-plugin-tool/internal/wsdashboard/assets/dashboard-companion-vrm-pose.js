(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead Pure-FK Pose Target Calculator & Math Primitives
  // ============================================================================
  // Pure procedural FK (zero 2-bone IK) with frame-rate-independent exponential
  // damping (1 - Math.exp(-k * dt)). Every pose is authored in VRM 1.0
  // normalized humanoid coordinates (+X character-left, +Y up, +Z forward,
  // Euler XYZ) and conjugated for VRM 0.x by dashboard-companion-vrm.js.
  //
  // Extension hooks:
  //   - params.fingerPreset (force one finger curl preset on both hands)
  //   - params.fingerOut (caller-owned scratch map; the 30 finger target arrays are reused across frames)
  //   - params.breakoutPose (Phase 3: bleed/roam lean & walk overrides)

  const DEG = Math.PI / 180;
  const {
    clamp,
    lerp,
    easeInCubic,
    easeOutCubic,
    easeInOutCubic,
    dampAlpha,
    damp,
    hashPhase,
    mirrorLR
  } = C.vrmCoLeadPoseBeats;

  // 30 VRM humanoid finger bones (thumb Metacarpal/Proximal/Distal plus
  // Index/Middle/Ring/Little Proximal/Intermediate/Distal on both hands).
  const FINGER_DIGITS = Object.freeze(["Thumb", "Index", "Middle", "Ring", "Little"]);
  const FINGER_SEGMENTS = Object.freeze({
    Thumb: Object.freeze(["Metacarpal", "Proximal", "Distal"]),
    Index: Object.freeze(["Proximal", "Intermediate", "Distal"]),
    Middle: Object.freeze(["Proximal", "Intermediate", "Distal"]),
    Ring: Object.freeze(["Proximal", "Intermediate", "Distal"]),
    Little: Object.freeze(["Proximal", "Intermediate", "Distal"])
  });
  const FINGER_BONES = Object.freeze(["left", "right"].flatMap(side =>
    FINGER_DIGITS.flatMap(d => FINGER_SEGMENTS[d].map(seg => side + d + seg))
  ));

  // Per-digit segment curl (radians, base -> tip). Thumb adds an opposition swing
  // on its metacarpal; spread fans the proximal joints apart in the palm plane.
  const FINGER_PRESETS = Object.freeze({
    relaxed: Object.freeze({
      thumb: Object.freeze([0.16, 0.18, 0.14]), thumbOpp: 0.20,
      index: Object.freeze([0.20, 0.24, 0.14]), middle: Object.freeze([0.28, 0.32, 0.18]),
      ring: Object.freeze([0.34, 0.38, 0.22]), little: Object.freeze([0.40, 0.42, 0.26]), spread: 0.05
    }),
    typing: Object.freeze({
      thumb: Object.freeze([0.12, 0.20, 0.16]), thumbOpp: 0.30,
      index: Object.freeze([0.36, 0.50, 0.28]), middle: Object.freeze([0.40, 0.54, 0.30]),
      ring: Object.freeze([0.44, 0.56, 0.32]), little: Object.freeze([0.48, 0.58, 0.34]), spread: 0.07
    }),
    "phone-grip": Object.freeze({
      thumb: Object.freeze([0.26, 0.30, 0.24]), thumbOpp: 0.58,
      index: Object.freeze([0.86, 0.74, 0.40]), middle: Object.freeze([0.96, 0.84, 0.44]),
      ring: Object.freeze([1.02, 0.88, 0.48]), little: Object.freeze([1.08, 0.92, 0.50]), spread: 0.02
    }),
    point: Object.freeze({
      thumb: Object.freeze([0.46, 0.58, 0.44]), thumbOpp: 0.52,
      index: Object.freeze([0.04, 0.04, 0.02]), middle: Object.freeze([1.20, 1.26, 0.68]),
      ring: Object.freeze([1.26, 1.32, 0.70]), little: Object.freeze([1.30, 1.36, 0.72]), spread: 0.0
    })
  });
  const FINGER_SPREAD_SIGN = Object.freeze({ index: -1, middle: 0, ring: 0.5, little: 1 });
  const LEFT_PHONE_THUMB = [[1.03, -0.71, -0.34], [-0.04, -0.02, -0.08], [-0.05, 0, -0.10]];
  // VRM 1.0 right-hand XYZ: -Y brings the thumb across the palm and +Z flexes it.
  const RIGHT_PHONE_TAP_THUMB = [[0.16, -0.15, 0.17], [0.41, -0.66, 0.44], [0.38, -0.53, 0.42]];
  // Proximal yaw followed by the three flex angles that bring each pad to the rail.
  const LEFT_PHONE_FINGERS = {
    index: [0.11, 1.15, 0.16, 0.18], middle: [0.065, 1.10, 0.20, 0.34],
    ring: [0.14, 1.10, 0.36, 0.355], little: [0.045, 1.04, 0.56, 0.51]
  };

  function resolveFingerPreset(name) {
    return Object.hasOwn(FINGER_PRESETS, name) ? FINGER_PRESETS[name] : null;
  }

  // Blend relaxed -> typing -> phone-grip -> point for one hand and write the
  // 15 VRM 1.0 Euler targets into out (reusing existing arrays when present).
  // Left curls rotate -Z; the right hand mirrors across the YZ plane.
  function writeHandFingerTargets(side, blend, out) {
    const rel = FINGER_PRESETS.relaxed, typ = FINGER_PRESETS.typing;
    const grip = FINGER_PRESETS["phone-grip"], pt = FINGER_PRESETS.point;
    const wT = clamp(blend?.typing || 0, 0, 1);
    const wG = clamp(blend?.grip || 0, 0, 1);
    const wP = clamp(blend?.point || 0, 0, 1);
    const tap = Number.isFinite(blend?.tap) ? blend.tap : 0;
    const forced = blend?.preset ? resolveFingerPreset(blend.preset) : null;
    const mirror = side === "right" ? -1 : 1;
    const hold = side === "left" && !forced ? wG * (1 - wP) : 0;
    const phoneTap = side === "right" && blend?.phoneTap && !forced;
    const thumbWeight = phoneTap ? wP : hold;
    const thumbTarget = phoneTap ? RIGHT_PHONE_TAP_THUMB : LEFT_PHONE_THUMB;
    const thumbBase = phoneTap ? pt : grip;
    const mix = (key, i) => {
      if (forced) return i < 0 ? forced[key] : forced[key][i];
      const a = i < 0 ? rel[key] : rel[key][i];
      const b = i < 0 ? typ[key] : typ[key][i];
      const c = i < 0 ? grip[key] : grip[key][i];
      const d = i < 0 ? pt[key] : pt[key][i];
      return lerp(lerp(lerp(a, b, wT), c, wG), d, wP);
    };
    const put = (name, x, y, z) => {
      const arr = out[name];
      if (Array.isArray(arr) && arr.length >= 3) { arr[0] = x; arr[1] = y; arr[2] = z; }
      else out[name] = [x, y, z];
    };
    const spread = mix("spread", -1);
    const opp = mix("thumbOpp", -1);
    for (let i = 0; i < 3; i++) {
      const c = 0.7 * mix("thumb", i), baseCurl = 0.7 * thumbBase.thumb[i];
      const [x, y, z] = thumbTarget[i];
      put(side + "Thumb" + FINGER_SEGMENTS.Thumb[i],
        c + thumbWeight * (x - baseCurl),
        mirror * (i === 0 ? opp : 0) + thumbWeight * (y - (i === 0 ? mirror * thumbBase.thumbOpp : 0)),
        -mirror * c + thumbWeight * (z + mirror * baseCurl));
    }
    for (const key of ["index", "middle", "ring", "little"]) {
      const digit = key[0].toUpperCase() + key.slice(1);
      const tapCurl = (key === "index" || key === "middle") && !forced ? tap * 0.10 * wT : 0;
      const held = LEFT_PHONE_FINGERS[key];
      for (let i = 0; i < 3; i++) {
        const c = mix(key, i) + (i < 2 ? tapCurl : 0) + hold * (held[i + 1] - grip[key][i]);
        const y = i === 0 ? spread * FINGER_SPREAD_SIGN[key] + hold * (held[0] - grip.spread * FINGER_SPREAD_SIGN[key]) : 0;
        put(side + digit + FINGER_SEGMENTS[digit][i], 0, mirror * y, -mirror * c);
      }
    }
    return out;
  }

  // Compute all 30 finger Euler targets. weights = { left: blend, right: blend }
  // where blend = { typing, grip, point, tap, preset, phoneTap }.
  function computeFingerTargets(weights, out) {
    const target = out && typeof out === "object" ? out : {};
    writeHandFingerTargets("left", weights?.left || null, target);
    writeHandFingerTargets("right", weights?.right || null, target);
    return target;
  }

  // World-space orthonormal palm frame from wrist + index/middle/little proximal
  // joint positions ({x, y, z}). palmY runs wrist -> middle knuckle, palmZ is the
  // palm-surface normal (out of the palm), palmX = palmY x palmZ (right-handed).
  // Inputs are world positions, so the frame is identical on VRM 0.x (after
  // VRMUtils.rotateVRM0) and VRM 1.0. Returns false on degenerate input.
  function computePalmFrame(wrist, index, middle, little, side, out) {
    if (!wrist || !index || !middle || !little || !out) return false;
    for (const p of [wrist, index, middle, little]) {
      if (!Number.isFinite(p.x) || !Number.isFinite(p.y) || !Number.isFinite(p.z)) return false;
    }
    let yx = middle.x - wrist.x, yy = middle.y - wrist.y, yz = middle.z - wrist.z;
    const len = Math.hypot(yx, yy, yz);
    let ax = index.x - little.x, ay = index.y - little.y, az = index.z - little.z;
    const width = Math.hypot(ax, ay, az);
    if (len < 1e-5 || width < 1e-5) return false;
    yx /= len; yy /= len; yz /= len;
    ax /= width; ay /= width; az /= width;
    // Left palm normal = palmY x across; right = across x palmY (mirror).
    const s = side === "right" ? -1 : 1;
    let zx = s * (yy * az - yz * ay), zy = s * (yz * ax - yx * az), zz = s * (yx * ay - yy * ax);
    const zl = Math.hypot(zx, zy, zz);
    if (zl < 1e-5) return false;
    zx /= zl; zy /= zl; zz /= zl;
    let xx = yy * zz - yz * zy, xy = yz * zx - yx * zz, xz = yx * zy - yy * zx;
    const xl = Math.hypot(xx, xy, xz);
    xx /= xl; xy /= xl; xz /= xl;
    // Re-orthogonalize palmY = palmZ x palmX.
    yx = zy * xz - zz * xy; yy = zz * xx - zx * xz; yz = zx * xy - zy * xx;
    const set = (key, x, y, z) => {
      const v = out[key] || (out[key] = { x: 0, y: 0, z: 0 });
      v.x = x; v.y = y; v.z = z;
    };
    set("palmX", xx, xy, xz);
    set("palmY", yx, yy, yz);
    set("palmZ", zx, zy, zz);
    set("center",
      wrist.x + (middle.x - wrist.x) * 0.55,
      wrist.y + (middle.y - wrist.y) * 0.55,
      wrist.z + (middle.z - wrist.z) * 0.55);
    out.length = len;
    out.width = width;
    out.side = side === "right" ? "right" : "left";
    return true;
  }

  // Neutral seated base shared by live playback and Studio. Authored clips own
  // activity poses; only breathing, sway and explicit look targets remain here.
  const posePhases = new WeakMap();

  function computeCoLeadTargets(params) {
    const t = params.elapsed || 0;
    const phases = params.phases;
    const breath = Math.sin(Number.isFinite(phases?.breath) ? phases.breath : t * 1.42);
    const sway = Math.sin(Number.isFinite(phases?.sway) ? phases.sway : t * 0.68);
    const yaw = Number.isFinite(params.headYaw) ? params.headYaw : 0;
    const pitch = Number.isFinite(params.headPitch) ? params.headPitch : 0;
    const roll = Number.isFinite(params.extraHeadRoll) ? params.extraHeadRoll : 0;
    const targets = {
      spine: [0.036 + breath * 0.010, sway * 0.009, 0],
      chest: [0.028 + breath * 0.015, 0, 0],
      upperChest: [0.014 + breath * 0.008, 0, 0],
      neck: [pitch * 0.40, yaw * 0.36, roll * 0.35],
      head: [pitch * 0.60, yaw * 0.64 + sway * 0.012, roll * 0.65 + sway * 0.016],
      leftShoulder: [0.012, -0.048, -0.046 + breath * 0.018],
      rightShoulder: [0.012, 0.048, 0.046 - breath * 0.018],
      leftUpperArm: [-0.17, -0.12, -1.22 - breath * 0.008],
      rightUpperArm: [-0.17, 0.12, 1.22 + breath * 0.008],
      leftLowerArm: [0.16, -1.48, -0.28],
      rightLowerArm: [0.16, 1.48, 0.28],
      leftHand: [0.08, 0.05, 0.10], rightHand: [0.08, -0.05, -0.10]
    };
    const preset = typeof params.fingerPreset === "string" ? params.fingerPreset : "";
    const fingers = computeFingerTargets({ left: { preset }, right: { preset } }, params.fingerOut);
    for (const bone of FINGER_BONES) targets[bone] = fingers[bone];
    if (params.breakoutPose) {
      for (const bone of Object.keys(params.breakoutPose)) {
        const delta = params.breakoutPose[bone];
        if (!Array.isArray(delta) || delta.length < 3) continue;
        const base = targets[bone] || [0, 0, 0];
        targets[bone] = [base[0] + (delta[0] || 0), base[1] + (delta[1] || 0), base[2] + (delta[2] || 0)];
      }
    }
    if (phases) posePhases.set(targets, phases);
    return targets;
  }

  Object.assign(C, {
    vrmCoLeadPose: {
      clamp,
      lerp,
      easeInCubic,
      easeOutCubic,
      easeInOutCubic,
      dampAlpha,
      damp,
      hashPhase,
      mirrorLR,
      FINGER_BONES,
      FINGER_PRESETS,
      computeFingerTargets,
      computePalmFrame,
      computeCoLeadTargets,
      phasesFor: targets => posePhases.get(targets)
    }
  });
})(window.WsCompanion);
