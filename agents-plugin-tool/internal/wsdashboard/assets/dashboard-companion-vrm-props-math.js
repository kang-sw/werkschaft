(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead Prop Math: framing solvers, accent palette and color helpers, damping
  // utilities, and laptop measurement / projection / anchor helpers. Holds no mutable
  // module-level state: only constants and frozen tables; scratch objects are caller-supplied.
  // Loaded before dashboard-companion-vrm-props.js, which owns the prop lifecycle.
  // ============================================================================


  const DEG = Math.PI / 180;
  const DEFAULT_ACCENT = "#7aa2ff";
  const LID_TILT_RAD = 11 * DEG;
  const LAPTOP_WORLD_SCALE = 0.30;
  const KEYBOARD_Y = -0.32;
  const KEYBOARD_Z = -0.22;
  const lidCos = Math.cos(LID_TILT_RAD), lidSin = Math.sin(LID_TILT_RAD);
  const keyboardOffsetY = KEYBOARD_Y * lidCos - KEYBOARD_Z * lidSin;
  const keyboardOffsetZ = KEYBOARD_Y * lidSin + KEYBOARD_Z * lidCos;
  const lidTopOffsetY = 0.316 * lidCos + 0.013 * lidSin;
  const lidTopOffsetZ = 0.316 * lidSin + 0.013 * lidCos;
  const deckTop = 0.0065;
  const deckUnderside = 0.0335;
  const deckFront = 0.218;

  function solveTypingProp(framing) {
    const { headY, chestY, bustSpan, elbowY } = framing;
    if (framing.bustOnly || !Number.isFinite(elbowY) || !Number.isFinite(headY) ||
        !Number.isFinite(chestY) || !Number.isFinite(bustSpan)) return null;
    const elbowZ = Number.isFinite(framing.elbowZ) ? framing.elbowZ :
      Number.isFinite(framing.headZ) ? framing.headZ : 0;
    const reach = Number.isFinite(framing.armChainLen) && framing.armChainLen > 0 ? framing.armChainLen : bustSpan * 1.9;
    const armLen = Math.max(0.04, reach);
    const handY = Number.isFinite(framing.handY) ? framing.handY : elbowY - armLen * 0.18;
    const handZ = Number.isFinite(framing.handZ) ? framing.handZ : elbowZ + armLen * 0.5;
    const keyboardY = elbowY + clamp(handY - elbowY, -armLen * 0.48, armLen * 0.12) - armLen * 0.026;
    const keyboardZ = elbowZ + clamp(handZ - elbowZ, -armLen * 0.12, armLen * 0.78);
    const scale = LAPTOP_WORLD_SCALE;
    return {
      scale, keyboardY, keyboardZ,
      y: keyboardY - keyboardOffsetY * scale,
      z: keyboardZ - keyboardOffsetZ * scale,
      deckY: keyboardY - deckTop * scale,
      bottomY: keyboardY - deckUnderside * scale,
      frontZ: keyboardZ + deckFront * scale
    };
  }

  function solveBustSink(framing) {
    if (!Number.isFinite(framing?.targetY) || !Number.isFinite(framing.cameraZ) || !Number.isFinite(framing.headZ)) return 0;
    const prop = solveTypingProp(framing);
    if (!prop) return 0;
    const { targetY, cameraZ, headY, headZ, bustSpan, elbowY } = framing;
    const lidY = prop.y + lidTopOffsetY * prop.scale;
    const lidDepth = cameraZ - prop.z - lidTopOffsetZ * prop.scale;
    // Compare the lid and chin on the same camera ray, with room for a sleepy nod.
    const lidAtFace = targetY + (lidY - targetY) * (cameraZ - headZ - 0.08) / Math.max(0.04, lidDepth);
    const clearance = headY - lidAtFace - bustSpan * 0.38;
    return Math.max(0, Math.min(elbowY - prop.keyboardY, clearance, bustSpan * 0.4));
  }

  const SCREEN_BOUNCE_BASE = Object.freeze([224, 236, 255]);
  const OFFSET_KEYS = Object.freeze(["dx", "dy", "dz", "rx", "ry", "rz"]);
  const POSE_KEYS = Object.freeze(["x", "y", "z", "rx", "ry", "rz"]);

  // Curated 6-color dark-UI-friendly session laptop palette.
  const SESSION_ACCENT_PALETTE = Object.freeze([
    Object.freeze({ id: "sapphire",  hex: "#5b9eff", rim: "#a5cbff" }),
    Object.freeze({ id: "lavender",  hex: "#a78bfa", rim: "#d2c3ff" }),
    Object.freeze({ id: "mint-teal", hex: "#34d399", rim: "#96f0ce" }),
    Object.freeze({ id: "amber",     hex: "#f59e0b", rim: "#fcd37a" }),
    Object.freeze({ id: "coral",     hex: "#fb7185", rim: "#ffb3bf" }),
    Object.freeze({ id: "ice-cyan",  hex: "#38bdf8", rim: "#9be3ff" })
  ]);

  function clamp(v, lo, hi) {
    return v < lo ? lo : (v > hi ? hi : v);
  }

  function lerp(a, b, t) {
    return a + (b - a) * t;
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

  function normalizeHexColor(input) {
    if (typeof input === "number" && Number.isFinite(input)) {
      const clamped = Math.max(0, Math.min(0xffffff, Math.round(input)));
      return "#" + clamped.toString(16).padStart(6, "0");
    }
    if (typeof input !== "string") return null;
    const raw = input.trim();
    if (/^#[0-9a-fA-F]{6}$/.test(raw)) return raw.toLowerCase();
    if (/^#[0-9a-fA-F]{3}$/.test(raw)) {
      return "#" + raw[1] + raw[1] + raw[2] + raw[2] + raw[3] + raw[3];
    }
    return null;
  }

  function hexToRgb(hex, out) {
    const norm = normalizeHexColor(hex) || DEFAULT_ACCENT;
    const n = parseInt(norm.slice(1), 16);
    const rgb = out || [0, 0, 0];
    rgb[0] = (n >> 16) & 255;
    rgb[1] = (n >> 8) & 255;
    rgb[2] = n & 255;
    return rgb;
  }

  function mixRgbToHex(a, b, t) {
    const k = clamp(t, 0, 1);
    const r = Math.round(a[0] + (b[0] - a[0]) * k);
    const g = Math.round(a[1] + (b[1] - a[1]) * k);
    const bl = Math.round(a[2] + (b[2] - a[2]) * k);
    return (r << 16) | (g << 8) | bl;
  }

  // Deterministic FNV-1a 32-bit hash mapping each distinct session ID to one of
  // the 6 curated laptop accents (sequential IDs spread cleanly across all 6).
  function sessionAccentForKey(sessionKey) {
    const raw = typeof sessionKey === "string" ? sessionKey.trim() : "";
    if (!raw) return SESSION_ACCENT_PALETTE[0];
    let h = 2166136261 >>> 0;
    for (let i = 0; i < raw.length; i++) {
      h ^= raw.charCodeAt(i);
      h = Math.imul(h, 16777619) >>> 0;
    }
    return SESSION_ACCENT_PALETTE[(h >>> 0) % SESSION_ACCENT_PALETTE.length];
  }

  function findPaletteEntryByHex(hex) {
    const norm = normalizeHexColor(hex);
    if (!norm) return null;
    for (const entry of SESSION_ACCENT_PALETTE) {
      if (entry.hex === norm) return entry;
    }
    return null;
  }

  // Werkschaft CI prop textures are painted by dashboard-companion-vrm-props-
  // paint.js and the 3D builders live in dashboard-companion-vrm-props-models.js
  // (both loaded first); painters are re-exported for backwards-compatible callers.
  function painter(name, arg) {
    return THREE => (typeof C.vrmPropPaint?.[name] === "function" ? C.vrmPropPaint[name](THREE, arg) : null);
  }
  const makeLidTexture = painter("makeLidTexture");
  const makeEmblemGlowTexture = painter("makeCrestTexture");
  const makePhoneScreenTexture = painter("makePhoneScreenTexture", "dark");
  const makePhoneBackTexture = painter("makePhoneBackTexture");
  const makeContactShadowTexture = painter("makeContactShadowTexture");

  // Build a smooth rounded-rectangle THREE.Shape centered at (0, 0).
  function makeRoundedRectShape(THREE, w, h, radius) {
    return C.vrmPropModels?.makeRoundedRectShape?.(THREE, w, h, radius) || null;
  }

  // World-space drop that seats the lowest projected laptop lid vertex with a
  // small bottom bleed past the frame bottom. Measured at the pure base pose
  // (no live spring/calibration offsets) so repeated layouts are deterministic.
  // Measuring the full-width lid slab (rather than the narrower central hinge
  // barrel) with a ~1.2% bleed ensures subpixel rounding, lid bevel/corner
  // fillets, or typing/breathing hands never expose a sliver above the bottom
  // footer bar. Zero when project/boxes are unavailable (mocked THREE).
  const MAX_LAPTOP_DROP_FRAC = 0.09;
  const LAPTOP_DROP_OVERSHOOT_FRAC = 0.012;
  function lowestMeshNdc(scratchVec, root, cam, lowest) {
    if (!root || typeof root.traverse !== "function") return lowest;
    let out = lowest;
    root.traverse((o) => {
      const geo = o.isMesh ? o.geometry : null;
      if (!geo) return;
      if (!geo.boundingBox && typeof geo.computeBoundingBox === "function") geo.computeBoundingBox();
      const bb = geo.boundingBox;
      if (!bb || !bb.min || !bb.max) return;
      for (let i = 0; i < 8; i++) {
        scratchVec.set((i & 1) ? bb.max.x : bb.min.x, (i & 2) ? bb.max.y : bb.min.y, (i & 4) ? bb.max.z : bb.min.z)
          .applyMatrix4(o.matrixWorld).project(cam);
        if (Number.isFinite(scratchVec.y) && Number.isFinite(scratchVec.z) && scratchVec.z >= -1 && scratchVec.z <= 1 && scratchVec.y < out) out = scratchVec.y;
      }
    });
    return out;
  }
  function measureLaptopBottomDrop(scratchVec, laptopGroup, lidMesh, basePos, cam, visH) {
    if (!laptopGroup || !lidMesh || !scratchVec || !cam || typeof scratchVec.project !== "function" ||
        typeof scratchVec.applyMatrix4 !== "function" || typeof cam.updateMatrixWorld !== "function") return 0;
    laptopGroup.position.set(basePos.x, basePos.y, basePos.z);
    laptopGroup.rotation.set(LID_TILT_RAD, 0, 0, "XYZ");
    laptopGroup.updateMatrixWorld?.(true);
    cam.updateMatrixWorld(true);
    const lowestNdc = lowestMeshNdc(scratchVec, lidMesh, cam, Infinity);
    if (!Number.isFinite(lowestNdc)) return 0;
    const gapFrac = (lowestNdc + 1) * 0.5;
    const needFrac = gapFrac + LAPTOP_DROP_OVERSHOOT_FRAC;
    if (!(needFrac > 0)) return 0;
    return Math.min(visH * MAX_LAPTOP_DROP_FRAC, needFrac * visH);
  }

  // Fills `box` with the visible laptop's world AABB; false when unavailable.
  function expandLaptopBox(box, laptopGroup, lidMesh, laptopModel) {
    let hasBox = false;
    if (typeof box.setFromObject === "function") {
      // Box3 ignores visibility: union only the active lid slab + chassis.
      const chassis = laptopModel?.chassis?.[laptopModel.variant];
      if (lidMesh && chassis && typeof box.expandByObject === "function") {
        box.setFromObject(lidMesh);
        box.expandByObject(chassis);
        if (laptopModel.deck) box.expandByObject(laptopModel.deck);
      } else {
        box.setFromObject(laptopGroup);
      }
      hasBox = typeof box.isEmpty === "function" ? !box.isEmpty() : true;
    } else if (lidMesh?.geometry && typeof box.copy === "function" && typeof box.applyMatrix4 === "function") {
      if (!lidMesh.geometry.boundingBox && typeof lidMesh.geometry.computeBoundingBox === "function") lidMesh.geometry.computeBoundingBox();
      if (lidMesh.geometry.boundingBox && !lidMesh.geometry.boundingBox.isEmpty?.()) {
        box.copy(lidMesh.geometry.boundingBox).applyMatrix4(lidMesh.matrixWorld);
        hasBox = true;
      }
    }
    return hasBox && !!box.min && !!box.max;
  }

  function projectLaptopBounds(THREE, camera, laptopGroup, lidMesh, laptopModel, camOverride, scissorRect, anchorRect, overlayMode, scratchBox, scratchVec) {
    const cam = camOverride || camera;
    if (!laptopGroup || laptopGroup.visible === false || !cam) return null;
    const R = scissorRect || anchorRect;
    const w = Math.max(0, Math.round(R?.width || 0)), h = Math.max(0, Math.round(R?.height || 0));
    if (w <= 0 || h <= 0) return null;
    const box = scratchBox || (THREE && typeof THREE.Box3 === "function" ? new THREE.Box3() : null);
    const vec = scratchVec || (THREE && typeof THREE.Vector3 === "function" ? new THREE.Vector3() : null);
    if (!box || !vec || typeof vec.project !== "function") return null;
    laptopGroup.updateMatrixWorld?.(true);
    cam.updateMatrixWorld?.();
    if (!expandLaptopBox(box, laptopGroup, lidMesh, laptopModel)) return null;
    const min = box.min, max = box.max;
    if (!Number.isFinite(min.x) || !Number.isFinite(min.y) || !Number.isFinite(min.z) ||
        !Number.isFinite(max.x) || !Number.isFinite(max.y) || !Number.isFinite(max.z)) return null;
    let uMinX = Infinity, uMinY = Infinity, uMaxX = -Infinity, uMaxY = -Infinity, count = 0;
    for (let i = 0; i < 8; i++) {
      vec.set((i & 1) ? max.x : min.x, (i & 2) ? max.y : min.y, (i & 4) ? max.z : min.z).project(cam);
      if (!Number.isFinite(vec.x) || !Number.isFinite(vec.y) || !Number.isFinite(vec.z) || vec.z < -1 || vec.z > 1) continue;
      const sx = (vec.x * 0.5 + 0.5) * w, sy = (-vec.y * 0.5 + 0.5) * h;
      if (sx < uMinX) uMinX = sx;
      if (sx > uMaxX) uMaxX = sx;
      if (sy < uMinY) uMinY = sy;
      if (sy > uMaxY) uMaxY = sy;
      count++;
    }
    if (!count || uMaxX <= 0 || uMinX >= w || uMaxY <= 0 || uMinY >= h) return null;
    const x1 = clamp(Math.floor(uMinX), 0, w), y1 = clamp(Math.floor(uMinY), 0, h);
    const x2 = clamp(Math.ceil(uMaxX), 0, w), y2 = clamp(Math.ceil(uMaxY), 0, h);
    if (x2 - x1 < 8 || y2 - y1 < 8) return null;
    const vpX = (R.left || 0) + x1, vpY = (R.top || 0) + y1;
    return { x: overlayMode ? Math.round(vpX - (anchorRect?.left || 0)) : x1, y: overlayMode ? Math.round(vpY - (anchorRect?.top || 0)) : y1, width: x2 - x1, height: y2 - y1, viewportX: vpX, viewportY: vpY };
  }

  function normalizeCalEntry(raw) {
    const vec3 = (arr, lo, hi) => Array.isArray(arr) && arr.length >= 3
      ? [clamp(Number(arr[0]) || 0, lo, hi), clamp(Number(arr[1]) || 0, lo, hi), clamp(Number(arr[2]) || 0, lo, hi)]
      : [0, 0, 0];
    return {
      offset: vec3(raw?.offset, -2, 2),
      rotation_deg: vec3(raw?.rotation_deg, -180, 180),
      scale: Number.isFinite(raw?.scale) ? clamp(raw.scale, 0.25, 4.0) : 1
    };
  }

  function getPropAnchorWorld(THREE, laptopGroup, phoneGroup, baseScale, threeArg, propId, anchor, outVec) {
    const T = threeArg || THREE;
    const group = propId === "laptop" ? laptopGroup : (propId === "smartphone" ? phoneGroup : null);
    if (!group || !T || typeof T.Vector3 !== "function") return null;
    if (propId === "laptop" && anchor === "top") {
      for (let node = group; node; node = node.parent) if (node.visible === false) return null;
    }
    const v = outVec || new T.Vector3();
    if (propId === "smartphone") {
      if (anchor === "screen") v.set(0, 0, 0.016);
      else v.set(0, 0, 0);
    } else {
      if (anchor === "top") v.set(-0.48, 0.346, 0.013); // Raw lid-local top-left + 0.03 clearance; localToWorld applies tilt once.
      else if (anchor === "keyboard") v.set(0, KEYBOARD_Y, KEYBOARD_Z);
      else v.set(0, 0, -0.02);
    }
    // Object3D.localToWorld refreshes this node and its ancestors, without
    // walking the prop meshes. Refresh on every read: transforms can mutate.
    if (typeof group.localToWorld === "function") return group.localToWorld(v);
    return v.set(group.position.x + v.x * baseScale, group.position.y + v.y * baseScale, group.position.z + v.z * baseScale);
  }

  // Session id -> laptop seed (memoized): the initial session recalls the
  // hero (seed 0); later sessions always differ from the visible laptop.
  function laptopSeedForSession(seedMemo, laptopLook, laptopSeed, studioTheme, rid, initial) {
    const raw = typeof rid === "string" ? rid.trim() : "";
    const S = C.vrmPropStickers;
    if (initial || !raw || typeof S?.sessionSeed !== "function") {
      if (raw) seedMemo.set(raw, 0);
      return 0;
    }
    if (seedMemo.has(raw)) return seedMemo.get(raw);
    const s = S.sessionSeed(raw, laptopLook || S.deriveLaptopLook(laptopSeed, studioTheme), studioTheme);
    if (seedMemo.size >= 64) seedMemo.delete(seedMemo.keys().next().value);
    seedMemo.set(raw, s);
    return s;
  }

  function cloneCalibration(calibration) {
    return {
      laptop: { offset: calibration.laptop.offset.slice(), rotation_deg: calibration.laptop.rotation_deg.slice(), scale: calibration.laptop.scale },
      smartphone: { offset: calibration.smartphone.offset.slice(), rotation_deg: calibration.smartphone.rotation_deg.slice(), scale: calibration.smartphone.scale }
    };
  }

  C.vrmCoLeadPropsMath = {
    DEG, DEFAULT_ACCENT, LID_TILT_RAD, LAPTOP_WORLD_SCALE, KEYBOARD_Y, KEYBOARD_Z, lidCos, lidTopOffsetY, lidTopOffsetZ, SCREEN_BOUNCE_BASE, OFFSET_KEYS, POSE_KEYS, SESSION_ACCENT_PALETTE, clamp, lerp, easeInOutCubic, dampAlpha, damp, normalizeHexColor, hexToRgb, mixRgbToHex, sessionAccentForKey, findPaletteEntryByHex, makeLidTexture, makeEmblemGlowTexture, makePhoneScreenTexture, makePhoneBackTexture, makeContactShadowTexture, makeRoundedRectShape, solveTypingProp, solveBustSink, normalizeCalEntry, laptopSeedForSession, cloneCalibration, getPropAnchorWorld, measureLaptopBottomDrop, projectLaptopBounds
  };
})(window.WsCompanion);
