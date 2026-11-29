(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead Prop Lifecycle, Framing, Telemetry & Hand-Sync Helpers
  // ============================================================================
  // Owns the co-lead laptop (three chassis, seeded looks) + Pineapple Phone
  // lifecycle (built once via C.vrmPropModels, disposed here), session accent
  // visuals, telemetry LEDs, upward screen bounce light, the off-frame resting
  // phone, and prop AABB accessors consumed by the dynamic scissor overlay.

  const DEG = Math.PI / 180;
  const DEFAULT_ACCENT = "#7aa2ff";
  const LID_TILT_RAD = 11 * DEG;
  const KEYBOARD_Y = -0.32;
  const KEYBOARD_Z = -0.22;
  const lidCos = Math.cos(LID_TILT_RAD), lidSin = Math.sin(LID_TILT_RAD);
  const keyboardOffsetY = KEYBOARD_Y * lidCos - KEYBOARD_Z * lidSin;
  const keyboardOffsetZ = KEYBOARD_Y * lidSin + KEYBOARD_Z * lidCos;
  const lidTopOffsetY = 0.316 * lidCos + 0.013 * lidSin;
  const lidTopOffsetZ = 0.316 * lidSin + 0.013 * lidCos;
  // Palm grip tuning: phone center slides GRIP_ALONG x palm length toward the
  // fingers, lifts off the palm by half the hand depth (relative to palm width)
  // plus the phone back depth (local units x lid scale), and rolls GRIP_ROLL.
  const GRIP_ALONG = 0.15;
  const GRIP_HAND_HALF_DEPTH = 0.2;
  const PHONE_BACK_DEPTH = 0.016;
  const GRIP_ROLL = 0;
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

  function createCoLeadProps(opts = {}) {
    const THREE = opts.THREE || null;
    const scene = opts.scene || null;
    const camera = opts.camera || null;

    let laptopGroup = null;
    let lidMesh = null;
    let deskTop = null, deskApron = null;
    let deskPlaneY = null;
    let phoneGroup = null;
    let phoneScreenMesh = null;
    let phoneBuzzGlowMesh = null;
    let screenLight = null;
    let laptopModel = null;
    let phoneModel = null;
    // Stable stats object (mutated in place; never re-wrapped per frame).
    const propStats = { triangles: 0, laptopTriangles: 0, phoneTriangles: 0, drawCalls: 0, textures: 0 };
    // Seeded laptop look: applied seed, derived look, painted look key, theme.
    let laptopSeed = 0;
    let laptopLook = null;
    let lidPaintKey = "";
    let studioTheme = "dark";
    const seedMemo = new Map();
    const geometries = [];
    const materials = [];
    const textures = [];
    const kit = { geometries, materials, textures };

    let lastFraming = null;
    let basePos = { x: 0, y: 0, z: 0 };
    let baseScale = 0.4;
    let baseVisH = 0.85;
    let baseVisHalfW = 0.45;
    let phoneBasePos = { x: 0.25, y: 0, z: 0 };
    // Resting phone parks just below the frame bottom (hidden) until lifted.
    let phoneRestPos = { x: 0.25, y: -1, z: 0 };
    let frameBottomY = -Infinity;
    let phoneRestHidden = false;
    let dirDxMax = 0;
    const laptopSpring = C.vrmMotion?.createSpringSet?.(["dx", "dy", "dz", "rx", "ry", "rz"]) || null;
    const phoneSpring = C.vrmMotion?.createSpringSet?.(["x", "y", "z", "rx", "ry", "rz"], { x: 0.25, y: 0, z: 0, rx: -48 * DEG, ry: -12 * DEG, rz: -6 * DEG }) || null;
    const liveLaptopOffset = laptopSpring ? laptopSpring.values : { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 };
    let livePhonePose = phoneSpring ? phoneSpring.values : { x: 0.25, y: 0, z: 0, rx: -48 * DEG, ry: -12 * DEG, rz: -6 * DEG };
    let phonePoseInitialized = false;
    let lidTopWorldY = 0;
    let lidTopWorldZ = 0;
    let lidTopViewportPct = 0;
    let elbowViewportPct = null;
    let chinViewportPct = 0;
    let headViewportPct = 0;
    let screenGlow = 0.13;
    let phoneScreenGlow = 0.14;
    // Accent RGB caches mutated in place (zero allocation per frame). The LED
    // tone always reads the goal accent (one shared array).
    const bounceColorRgb = hexToRgb(DEFAULT_ACCENT);
    let goalAccentHex = DEFAULT_ACCENT;
    const goalAccentRgb = hexToRgb(DEFAULT_ACCENT);
    let ledAccentRgb = goalAccentRgb;
    let emblemLevel = 0.88;
    let telemetryClock = 0;
    let telemetryState = "idle";
    let phoneShadowMesh = null;
    // Preallocated per-frame animation inputs (zero allocation per frame).
    const laptopAnim = { state: "idle", clock: 0, level: 0.88, accentRgb: ledAccentRgb };
    const phoneAnim = { buzz: 0, clock: 0 };
    const calibration = {
      laptop: { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 },
      smartphone: { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 }
    };
    const scratchVec = THREE && typeof THREE.Vector3 === "function" ? new THREE.Vector3() : null;
    // Preallocated palm-grip scratch (zero allocation per frame).
    const hasQuat = !!(THREE && typeof THREE.Quaternion === "function" && typeof THREE.Matrix4 === "function" && typeof THREE.Vector3 === "function");
    const palmFrame = { palmX: { x: 0, y: 0, z: 0 }, palmY: { x: 0, y: 0, z: 0 }, palmZ: { x: 0, y: 0, z: 0 }, center: { x: 0, y: 0, z: 0 } };
    const gripBasis = hasQuat ? new THREE.Matrix4() : null;
    const gripQuat = hasQuat ? new THREE.Quaternion() : null;
    const gripRoll = hasQuat ? new THREE.Quaternion() : null;
    const gripAxisX = hasQuat ? new THREE.Vector3() : null;
    const gripAxisY = hasQuat ? new THREE.Vector3() : null;
    const gripAxisZ = hasQuat ? new THREE.Vector3() : null;
    // origin/axisX/axisY/axisZ: live (post-blend) phone frame; screenDepth/halfW/halfH:
    // scaled screen plate (models: 0.194 x 0.374 at local z 0.0145) for the tap IK.
    const palmGrip = {
      mode: "none", side: "left", weight: 0, screenFacing: 0, normal: { x: 0, y: 0, z: 0 }, center: { x: 0, y: 0, z: 0 }, phoneUpDot: 0,
      origin: { x: 0, y: 0, z: 0 }, axisX: { x: 1, y: 0, z: 0 }, axisY: { x: 0, y: 1, z: 0 }, axisZ: { x: 0, y: 0, z: 1 }, screenDepth: 0, halfW: 0, halfH: 0
    };
    const putXYZ = (o, v) => { o.x = v.x; o.y = v.y; o.z = v.z; };

    function canBuild3DProp() {
      return !!(
        THREE &&
        scene &&
        typeof THREE.Group === "function" &&
        typeof THREE.Shape === "function" &&
        typeof THREE.ExtrudeGeometry === "function" &&
        typeof THREE.Mesh === "function" &&
        typeof THREE.MeshStandardMaterial === "function" &&
        typeof C.vrmPropModels?.buildLaptopModel === "function"
      );
    }

    // The session accent drives the idle telemetry LED tone and the upward
    // screen bounce tint only; the goal accent updates too so updateVisuals()
    // keeps the same LED/bounce goal afterwards.
    function applyAccentVisuals(accentHex, immediateBounce = true) {
      goalAccentHex = normalizeHexColor(accentHex) || DEFAULT_ACCENT;
      hexToRgb(goalAccentHex, goalAccentRgb);
      ledAccentRgb = goalAccentRgb;
      if (laptopModel) animateLaptopNow();
      if (immediateBounce) {
        bounceColorRgb[0] = goalAccentRgb[0];
        bounceColorRgb[1] = goalAccentRgb[1];
        bounceColorRgb[2] = goalAccentRgb[2];
      }
      if (screenLight?.color?.setHex) {
        screenLight.color.setHex(mixRgbToHex(SCREEN_BOUNCE_BASE, bounceColorRgb, 0.26));
      }
    }

    function animateLaptopNow() {
      laptopAnim.state = telemetryState;
      laptopAnim.clock = telemetryClock;
      laptopAnim.level = emblemLevel;
      laptopAnim.accentRgb = ledAccentRgb;
      C.vrmPropModels.animateLaptop(laptopModel, laptopAnim);
    }

    // ---- Seeded laptop looks (variant x colorway x stickers) ----------------
    // Derive + apply the look for seed; the lid canvas is repainted (one reused
    // canvas + CanvasTexture) only when (variant, colorway, stickerSeed, theme)
    // changes. Returns the applied look (null before the model exists).
    function applyLaptopVariant(seed) {
      laptopSeed = Number.isFinite(seed) ? seed >>> 0 : 0;
      const S = C.vrmPropStickers;
      if (!laptopModel || typeof S?.deriveLaptopLook !== "function") return null;
      if (laptopLook && laptopLook.seed === laptopSeed && laptopLook.theme === studioTheme) return laptopLook;
      laptopLook = S.deriveLaptopLook(laptopSeed, studioTheme);
      C.vrmPropModels.setLaptopVariant(laptopModel, laptopLook.variant, laptopLook.colorway);
      lidMesh = laptopModel.lid;
      repaintLid();
      refreshPropStats();
      return laptopLook;
    }

    function repaintLid() {
      const tex = laptopModel?.lidMat?.map;
      const ctx = tex?.userData?.ctx;
      const cv = tex?.image || ctx?.canvas;
      if (!laptopLook || !ctx || !cv || lidPaintKey === laptopLook.key) return;
      const S = C.vrmPropStickers;
      if (typeof S?.paintLaptopLid !== "function") return;
      ctx.setTransform?.(1, 0, 0, 1, 0, 0);
      ctx.clearRect?.(0, 0, cv.width, cv.height);
      S.paintLaptopLid(ctx, cv.width, cv.height, laptopLook);
      tex.needsUpdate = true;
      lidPaintKey = laptopLook.key;
    }

    function getLaptopSeed() { return laptopSeed; }

    // True when the laptop is fully below the frame (mid under-desk swap) or
    // absent, so a pending look can switch invisibly.
    function isLaptopHidden() {
      if (!laptopGroup || laptopGroup.visible === false) return true;
      return lidTopWorldY + liveLaptopOffset.dy + calibration.laptop.offset[1] < frameBottomY - baseScale * 0.02;
    }

    // Session id -> laptop seed (memoized): the initial session recalls the
    // hero (seed 0); later sessions always differ from the visible laptop.
    function laptopSeedForSession(rid, initial) {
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

    function refreshPropStats() {
      if (!laptopGroup || !phoneGroup) { propStats.textures = textures.length; return; }
      const M = C.vrmPropModels;
      const lap = M.countTriangles(laptopGroup);
      const ph = M.countTriangles(phoneGroup);
      propStats.triangles = lap.triangles + ph.triangles;
      propStats.laptopTriangles = lap.triangles;
      propStats.phoneTriangles = ph.triangles;
      propStats.drawCalls = lap.drawCalls + ph.drawCalls;
      propStats.textures = textures.length;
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

    // Working-direction slide limit from the last layout: the lid and the desk
    // phone sliding with it stay in view. Re-run on layout and calibration.
    function recomputeDirDxMax() {
      const V = C.vrmVariants, lc = calibration.laptop, pc = calibration.smartphone;
      dirDxMax = V ? V.laptopDirDxMax(baseVisHalfW, baseScale * lc.scale * V.LID_HALF_W + Math.abs(lc.offset[0]),
        Math.abs(phoneBasePos.x - basePos.x + pc.offset[0]) + baseScale * pc.scale * V.PHONE_HALF_W) : 0;
    }

    function setCalibration(cal) {
      const propsCal = cal?.props && typeof cal.props === "object" ? cal.props : (cal || {});
      calibration.laptop = normalizeCalEntry(propsCal.laptop);
      calibration.smartphone = normalizeCalEntry(propsCal.smartphone);
      // Before the first layout the base metrics are placeholders; keep 0.
      if (lastFraming) recomputeDirDxMax();
      if (laptopGroup) {
        const ls = baseScale * calibration.laptop.scale;
        laptopGroup.scale.set(ls, ls, ls);
        applyLaptopTransform();
      }
      if (phoneGroup) {
        const ps = baseScale * calibration.smartphone.scale;
        phoneGroup.scale.set(ps, ps, ps);
        applyPhoneTransform();
      }
    }

    function getPropCalibration() {
      return {
        laptop: { offset: calibration.laptop.offset.slice(), rotation_deg: calibration.laptop.rotation_deg.slice(), scale: calibration.laptop.scale },
        smartphone: { offset: calibration.smartphone.offset.slice(), rotation_deg: calibration.smartphone.rotation_deg.slice(), scale: calibration.smartphone.scale }
      };
    }

    function getPropAnchorWorld(threeArg, propId, anchor, outVec) {
      const T = threeArg || THREE;
      const group = propId === "laptop" ? laptopGroup : (propId === "smartphone" ? phoneGroup : null);
      if (!group || !T || typeof T.Vector3 !== "function") return null;
      const v = outVec || new T.Vector3();
      if (propId === "smartphone") {
        if (anchor === "screen") v.set(0, 0, 0.016);
        else v.set(0, 0, 0);
      } else {
        if (anchor === "keyboard") v.set(0, KEYBOARD_Y, KEYBOARD_Z);
        else v.set(0, 0, -0.02);
      }
      group.updateMatrixWorld?.(true);
      if (typeof group.localToWorld === "function") return group.localToWorld(v);
      return v.set(group.position.x + v.x * baseScale, group.position.y + v.y * baseScale, group.position.z + v.z * baseScale);
    }

    function applyLaptopTransform() {
      if (!laptopGroup) return;
      const cal = calibration.laptop;
      laptopGroup.position.set(
        basePos.x + liveLaptopOffset.dx + cal.offset[0],
        basePos.y + liveLaptopOffset.dy + cal.offset[1],
        basePos.z + liveLaptopOffset.dz + cal.offset[2]
      );
      laptopGroup.rotation.set(
        LID_TILT_RAD + liveLaptopOffset.rx + cal.rotation_deg[0] * DEG,
        liveLaptopOffset.ry + cal.rotation_deg[1] * DEG,
        liveLaptopOffset.rz + cal.rotation_deg[2] * DEG,
        "XYZ"
      );
    }

    function applyPhoneTransform() {
      if (!phoneGroup) return;
      const cal = calibration.smartphone;
      phoneGroup.position.set(
        livePhonePose.x + cal.offset[0],
        livePhonePose.y + cal.offset[1],
        livePhonePose.z + cal.offset[2]
      );
      phoneGroup.rotation.set(
        livePhonePose.rx + cal.rotation_deg[0] * DEG,
        livePhonePose.ry + cal.rotation_deg[1] * DEG,
        livePhonePose.rz + cal.rotation_deg[2] * DEG,
        "XYZ"
      );
    }

    function setDeskDocked(docked) {
      if (deskTop) deskTop.visible = deskApron.visible = docked && deskPlaneY !== null;
    }

    function layoutDesk(x, y, z, scale, halfWidth, height) {
      if (!deskTop) {
        const geometry = new THREE.BoxGeometry(1, 1, 1);
        const topMaterial = new THREE.MeshBasicMaterial({ color: 0x2c2e33, toneMapped: false });
        const apronMaterial = new THREE.MeshBasicMaterial({ color: 0x202126, toneMapped: false });
        geometries.push(geometry);
        materials.push(topMaterial, apronMaterial);
        deskTop = new THREE.Mesh(geometry, topMaterial);
        deskApron = new THREE.Mesh(geometry, apronMaterial);
        scene.add(deskTop, deskApron);
        themeDesk();
      }
      const depth = scale * 0.89;
      const lip = scale * 0.05;
      deskTop.position.set(x, y - lip * 0.5, z - depth * 0.5);
      deskTop.scale.set(halfWidth * 2.06, lip, depth);
      deskApron.position.set(x, y - lip - height * 0.5, z - lip * 0.65);
      deskApron.scale.set(halfWidth * 2.06, height, lip);
      setDeskDocked(true);
    }

    function themeDesk() {
      if (!deskTop) return;
      deskTop.material.color.setHex(studioTheme === "light" ? 0xdadad7 : 0x2c2e33);
      deskApron.material.color.setHex(studioTheme === "light" ? 0xe6e6e3 : 0x202126);
    }

    function buildPropIfNeeded(accentHex) {
      if (laptopGroup || !THREE || !scene) return;
      // Guard against a re-entrant build (light-only fallback) adding a second light.
      if (!screenLight && typeof THREE.PointLight === "function") {
        screenLight = new THREE.PointLight(0xdceaff, screenGlow, 1.85, 0.65);
        scene.add(screenLight);
      }
      if (!canBuild3DProp()) {
        applyAccentVisuals(accentHex);
        return;
      }
      const M = C.vrmPropModels;

      // Co-lead laptop: three lid slabs (children[0..2]) + chassis groups; the
      // seeded look picks the visible one and paints the shared lid canvas.
      laptopModel = M.buildLaptopModel(THREE, kit, LID_TILT_RAD, KEYBOARD_Y, KEYBOARD_Z);
      laptopGroup = laptopModel.group;
      lidMesh = laptopModel.lid;
      laptopGroup.rotation.set(LID_TILT_RAD, 0, 0, "XYZ");
      scene.add(laptopGroup);

      // Pineapple Phone ("ws-colead-phone"); rests off-frame until lifted.
      phoneModel = M.buildPhoneModel(THREE, kit);
      phoneGroup = phoneModel.group;
      phoneScreenMesh = phoneModel.screen;
      phoneBuzzGlowMesh = phoneModel.glow;
      phoneShadowMesh = phoneModel.shadow;
      scene.add(phoneGroup);
      propStats.textures = textures.length;

      // Studio theme hooks (createStudioLighting.attachPropEnvironment registers
      // them); a disposed prop answers false so the studio prunes the hook.
      laptopGroup.userData.onStudioTheme = mode => {
        if (!laptopModel) return false;
        studioTheme = M.applyLaptopTheme(laptopModel, mode);
        themeDesk();
        applyLaptopVariant(laptopSeed);
        return true;
      };
      phoneGroup.userData.onStudioTheme = mode => {
        if (!phoneModel) return false;
        M.applyPhoneTheme(THREE, kit, phoneModel, mode);
        propStats.textures = textures.length;
        return true;
      };

      laptopLook = null;
      lidPaintKey = "";
      applyLaptopVariant(laptopSeed);
      refreshPropStats();
      applyAccentVisuals(accentHex);
    }

    // Held phone grip (post-vrm.update). Given a palm probe (wrist + index/middle/
    // little proximal world positions) the phone sits flush in the palm: screen
    // normal = palm normal (palmZ), long axis along palmY, centered on the palm and
    // lifted by half the hand + phone thickness, so VRM 0.x and 1.0 hold it
    // identically. Rigs without finger bones (or a bare Vector3 input) keep the
    // legacy position-only knuckle anchor and the authored Euler orientation.
    function syncPhoneToHand(input, phoneHoldWeight) {
      const w = clamp(Number.isFinite(phoneHoldWeight) ? phoneHoldWeight : 0, 0, 1);
      palmGrip.weight = w;
      if (!phoneGroup || !input || w <= 0.01) { palmGrip.mode = "none"; return; }
      const probe = input.wrist ? input : null;
      const holdBlend = easeInOutCubic(w);
      const computePalm = C.vrmCoLeadPose?.computePalmFrame;
      if (probe?.hasFingers && hasQuat && typeof computePalm === "function" &&
          computePalm(probe.wrist, probe.index, probe.middle, probe.little, probe.side || "left", palmFrame)) {
        const px = palmFrame.palmX, py = palmFrame.palmY, pz = palmFrame.palmZ, pc = palmFrame.center;
        gripAxisX.set(px.x, px.y, px.z);
        gripAxisY.set(py.x, py.y, py.z);
        gripAxisZ.set(pz.x, pz.y, pz.z);
        gripBasis.makeBasis(gripAxisX, gripAxisY, gripAxisZ);
        gripQuat.setFromRotationMatrix(gripBasis);
        if (GRIP_ROLL !== 0) {
          gripAxisZ.set(0, 0, 1);
          gripRoll.setFromAxisAngle(gripAxisZ, GRIP_ROLL);
          gripQuat.multiply(gripRoll);
        }
        const along = palmFrame.length * GRIP_ALONG;
        const lift = palmFrame.width * GRIP_HAND_HALF_DEPTH + PHONE_BACK_DEPTH * baseScale;
        const cx = pc.x + py.x * along + pz.x * lift;
        const cy = pc.y + py.y * along + pz.y * lift;
        const cz = pc.z + py.z * along + pz.z * lift;
        phoneGroup.position.set(
          lerp(livePhonePose.x, cx, holdBlend),
          lerp(livePhonePose.y, cy, holdBlend),
          lerp(livePhonePose.z, cz, holdBlend)
        );
        phoneGroup.quaternion.slerp(gripQuat, holdBlend);
        palmGrip.mode = "palm";
        palmGrip.side = palmFrame.side;
        palmGrip.normal.x = pz.x; palmGrip.normal.y = pz.y; palmGrip.normal.z = pz.z;
        palmGrip.center.x = cx; palmGrip.center.y = cy; palmGrip.center.z = cz;
        palmGrip.phoneUpDot = py.y;
        const pq = phoneGroup.quaternion, ps = phoneGroup.scale.x || baseScale;
        putXYZ(palmGrip.origin, phoneGroup.position);
        putXYZ(palmGrip.axisX, gripAxisX.set(1, 0, 0).applyQuaternion(pq));
        putXYZ(palmGrip.axisY, gripAxisX.set(0, 1, 0).applyQuaternion(pq));
        putXYZ(palmGrip.axisZ, gripAxisX.set(0, 0, 1).applyQuaternion(pq));
        palmGrip.screenDepth = 0.0145 * ps; palmGrip.halfW = 0.097 * ps; palmGrip.halfH = 0.187 * ps;
        if (probe.hasHead) {
          const hx = probe.head.x - cx, hy = probe.head.y - cy, hz = probe.head.z - cz;
          const hl = Math.hypot(hx, hy, hz) || 1;
          palmGrip.screenFacing = (pz.x * hx + pz.y * hy + pz.z * hz) / hl;
        }
        return;
      }
      const handWorldPos = probe ? (probe.anchor || probe.wrist) : input;
      if (!Number.isFinite(handWorldPos.x) || !Number.isFinite(handWorldPos.y) || !Number.isFinite(handWorldPos.z)) return;
      palmGrip.mode = "anchor";
      palmGrip.screenFacing = 0;
      const anchorX = handWorldPos.x + baseScale * 0.012;
      const anchorY = Math.max(handWorldPos.y + baseScale * 0.145, lidTopWorldY + baseScale * 0.13);
      const anchorZ = Math.max(handWorldPos.z + baseScale * 0.025, basePos.z - baseScale * 0.24);
      phoneGroup.position.set(
        lerp(livePhonePose.x, anchorX, holdBlend),
        lerp(livePhonePose.y, anchorY, holdBlend),
        lerp(livePhonePose.z, anchorZ, holdBlend)
      );
    }

    // Position the sleek laptop lid strictly in the bottom ~16-18% of the bust slot,
    // always clearly below chin, neck, and upper chest on both VRM 0.x and VRM 1.0.
    function layoutProp(framing, camOverride, state = {}) {
      lastFraming = framing || lastFraming;
      const cam = camOverride || camera;
      if (!lastFraming || !cam) return;
      buildPropIfNeeded(state.accentHex || DEFAULT_ACCENT);

      const headY = Number.isFinite(lastFraming.headY) ? lastFraming.headY : 1.45;
      const chestY = Number.isFinite(lastFraming.chestY) ? lastFraming.chestY : 1.18;
      const bustSpan = Math.max(0.04, Number.isFinite(lastFraming.bustSpan) ? lastFraming.bustSpan : (headY - chestY));
      const targetY = Number.isFinite(lastFraming.targetY) ? lastFraming.targetY : 1.38;
      const headZ = lastFraming.headZ || 0;
      const centerX = lastFraming.centerX || 0;
      const camZ = Number.isFinite(cam.position?.z) ? cam.position.z : (lastFraming.cameraZ || 1.85);
      const camY = Number.isFinite(cam.position?.y) ? cam.position.y : targetY;
      const camDist = Math.max(0.04, camZ - headZ);
      const tanHalf = Math.tan((cam.fov || 26) * DEG * 0.5);
      const aspect = Math.max(0.45, cam.aspect || 1.4);

      const hasElbow = Number.isFinite(lastFraming.elbowY);
      const elbowY = hasElbow ? lastFraming.elbowY : chestY - bustSpan * 0.5;
      const elbowZ = Number.isFinite(lastFraming.elbowZ) ? lastFraming.elbowZ : headZ;
      const armLen = Math.max(0.04, lastFraming.armChainLen || bustSpan * 1.9);
      const handY = lastFraming.handY ?? elbowY - armLen * 0.28;
      const handZ = lastFraming.handZ ?? elbowZ + armLen * 0.5;
      const keyboardY = elbowY + clamp(handY - elbowY, -armLen * 0.48, armLen * 0.12) - armLen * 0.026;
      const keyboardZ = elbowZ + clamp(handZ - elbowZ, -armLen * 0.12, armLen * 0.68);
      const maxSafeTopY = Math.min(chestY, headY - bustSpan * 0.60);

      // Width and face clearance can shrink the laptop while the keyboard stays in reach.
      const lidScale = Math.max(0.04, Math.min(
        armLen * 0.94, (camZ - keyboardZ) * tanHalf * aspect * 1.55,
        (maxSafeTopY - keyboardY) / (lidTopOffsetY - keyboardOffsetY)
      ));
      const laptopZ = Math.min(keyboardZ - keyboardOffsetZ * lidScale, camZ - camDist * 0.38);
      const dToCam = Math.max(0.04, camZ - laptopZ);
      const visHalfH = dToCam * tanHalf;
      const visHalfW = visHalfH * aspect;
      const visH = visHalfH * 2;
      const rayY = camY + (targetY - camY) * (dToCam / camDist);
      const screenBottomY = rayY - visHalfH;

      // Incomplete bust-only rigs have no lower-body reference for the desk.
      const desiredTopY = hasElbow && !lastFraming.bustOnly
        ? keyboardY + (lidTopOffsetY - keyboardOffsetY) * lidScale
        : screenBottomY + visH * 0.172;
      const lidTopY = Math.min(maxSafeTopY, Math.max(screenBottomY + visH * 0.10, desiredTopY));
      lidTopWorldY = lidTopY;
      lidTopWorldZ = laptopZ + lidTopOffsetZ * lidScale;
      basePos = { x: centerX, y: lidTopY - lidTopOffsetY * lidScale, z: laptopZ };
      baseScale = lidScale;
      baseVisH = visH;
      baseVisHalfW = visHalfW;

      const hasDesk = opts.dockedDesk === true && hasElbow && !lastFraming.bustOnly && laptopGroup;
      deskPlaneY = hasDesk ? basePos.y + (keyboardOffsetY - 0.034) * lidScale : null;
      if (hasDesk) {
        const deskFrontZ = laptopZ + lidScale * 0.20;
        layoutDesk(centerX, deskPlaneY, deskFrontZ, lidScale, (camZ - deskFrontZ) * tanHalf * aspect, visH);
      } else {
        setDeskDocked(false);
      }

      const phoneDeskX = centerX + Math.min(lidScale * 0.67, Math.max(lidScale * 0.55, visHalfW - lidScale * 0.14));
      const phoneDeskY = deskPlaneY === null ? lidTopY - lidScale * 0.03 : deskPlaneY + lidScale * 0.17;
      const phoneDeskZ = laptopZ + lidScale * 0.045;
      phoneBasePos = { x: phoneDeskX, y: phoneDeskY, z: phoneDeskZ };
      // At rest the phone parks half a lid below the frame bottom (fully out of
      // the rail, bleed padding included); lifts/buzzes spring it up into view.
      frameBottomY = screenBottomY;
      phoneRestPos = { x: phoneDeskX, y: screenBottomY - lidScale * 0.5, z: phoneDeskZ };
      recomputeDirDxMax();

      if (laptopGroup) {
        const ls = lidScale * calibration.laptop.scale;
        laptopGroup.scale.set(ls, ls, ls);
        applyLaptopTransform();
      }
      if (phoneGroup) {
        const ps = lidScale * calibration.smartphone.scale;
        phoneGroup.scale.set(ps, ps, ps);
        if (!phonePoseInitialized) {
          const initPose = { x: phoneRestPos.x, y: phoneRestPos.y, z: phoneRestPos.z, rx: -46 * DEG, ry: state.phoneFaceDown ? 168 * DEG : -12 * DEG, rz: -6 * DEG };
          if (phoneSpring) phoneSpring.snap(initPose);
          else Object.assign(livePhonePose, initPose);
          phonePoseInitialized = true;
          if (phoneGroup.visible !== false) {
            phoneGroup.visible = false;
            phoneRestHidden = true;
          }
        }
        applyPhoneTransform();
      }

      if (screenLight) {
        screenLight.position.set(
          centerX,
          lidTopY + bustSpan * 0.32,
          laptopZ + Math.min(0.18, bustSpan * 0.55)
        );
        screenLight.distance = Math.max(1.4, bustSpan * 6.5);
      }

      // Elbow is measured from the top; the existing lid and chin metrics use the bottom.
      elbowViewportPct = hasElbow
        ? 50 + (rayY - elbowY) * 50 / (Math.max(0.04, camZ - elbowZ) * tanHalf)
        : null;
      if (scratchVec && typeof cam.updateMatrixWorld === "function" && typeof scratchVec.project === "function") {
        cam.updateMatrixWorld(true);
        const ndcToBottomPct = ndcY => clamp((ndcY + 1) * 50, -50, 150);
        scratchVec.set(centerX, lidTopWorldY, lidTopWorldZ).project(cam);
        lidTopViewportPct = ndcToBottomPct(scratchVec.y);
        if (hasElbow) {
          scratchVec.set(centerX, elbowY, elbowZ).project(cam);
          elbowViewportPct = (1 - scratchVec.y) * 50;
        }

        const chinEstY = headY - bustSpan * 0.10;
        scratchVec.set(centerX, chinEstY, headZ + 0.08).project(cam);
        chinViewportPct = ndcToBottomPct(scratchVec.y);

        scratchVec.set(centerX, headY, headZ).project(cam);
        headViewportPct = ndcToBottomPct(scratchVec.y);
      } else {
        lidTopViewportPct = clamp(((lidTopWorldY - screenBottomY) / Math.max(0.001, visH)) * 100, 0, 100);
        chinViewportPct = clamp((((headY - bustSpan * 0.10) - screenBottomY) / Math.max(0.001, visH)) * 100, 0, 100);
        headViewportPct = clamp(((headY - screenBottomY) / Math.max(0.001, visH)) * 100, 0, 100);
      }
    }

    // Hide the phone while it is parked below the frame (and not gripped); only
    // a self-hidden phone is re-shown, so host-driven visibility (Rig Studio
    // prop preview) is never overridden.
    function syncPhoneRestVisibility(phoneTarget) {
      if (!phoneGroup) return;
      const ps = baseScale * calibration.smartphone.scale;
      const parkY = frameBottomY - ps * 0.22;
      const parked = palmGrip.weight < 0.01 &&
        livePhonePose.y + calibration.smartphone.offset[1] < parkY &&
        Number(phoneTarget?.y) < parkY;
      if (parked) {
        if (phoneGroup.visible !== false) {
          phoneGroup.visible = false;
          phoneRestHidden = true;
        }
      } else if (phoneRestHidden) {
        phoneGroup.visible = true;
        phoneRestHidden = false;
      }
    }

    function updateVisuals(params) {
      const { dt, accentHex, targetOffset, immediateOffset, phoneTarget, targetPhoneGlow, targetBuzzRingAlpha, targetGlow, emblemTarget } = params;

      if (laptopSpring) {
        if (immediateOffset) laptopSpring.snap(targetOffset);
        else laptopSpring.step(targetOffset, 15.0, dt);
      } else if (immediateOffset) {
        Object.assign(liveLaptopOffset, targetOffset);
      } else {
        const la = dampAlpha(9.5, dt);
        for (let i = 0; i < 6; i++) { const k = OFFSET_KEYS[i]; liveLaptopOffset[k] += (targetOffset[k] - liveLaptopOffset[k]) * la; }
      }
      applyLaptopTransform();

      if (phoneSpring) {
        phoneSpring.step(phoneTarget, 16.5, dt);
      } else {
        const phoneA = dampAlpha(11.0, dt);
        for (let i = 0; i < 6; i++) { const k = POSE_KEYS[i]; livePhonePose[k] += (phoneTarget[k] - livePhonePose[k]) * phoneA; }
      }
      applyPhoneTransform();
      syncPhoneRestVisibility(phoneTarget);
      if (phoneShadowMesh?.material) {
        const baseOpacity = phoneShadowMesh.material.userData?.studioOpacity ?? 0.3;
        phoneShadowMesh.material.opacity = baseOpacity * clamp(1 - palmGrip.weight * 1.6, 0, 1) * Math.max(0, Math.cos(livePhonePose.ry));
      }

      phoneScreenGlow = damp(phoneScreenGlow, targetPhoneGlow, 10.0, dt);
      if (phoneScreenMesh?.material) {
        // Textured HUD: keep a lit floor and cap highlights below clipping.
        phoneScreenMesh.material.emissiveIntensity = phoneScreenMesh.material.emissiveMap
          ? clamp(0.42 + phoneScreenGlow * 0.55, 0.3, 1.05)
          : phoneScreenGlow;
      }
      if (phoneBuzzGlowMesh?.material) {
        phoneBuzzGlowMesh.material.opacity = damp(phoneBuzzGlowMesh.material.opacity ?? 0, targetBuzzRingAlpha, 12.0, dt);
      }

      if (typeof accentHex === "string" && accentHex !== goalAccentHex) {
        goalAccentHex = accentHex;
        hexToRgb(accentHex, goalAccentRgb);
      }
      ledAccentRgb = goalAccentRgb;
      const colA = dampAlpha(9.0, dt);
      for (let i = 0; i < 3; i++) bounceColorRgb[i] += (goalAccentRgb[i] - bounceColorRgb[i]) * colA;
      if (screenLight?.color?.setHex) {
        screenLight.color.setHex(mixRgbToHex(SCREEN_BOUNCE_BASE, bounceColorRgb, 0.26));
      }

      screenGlow = damp(screenGlow, targetGlow, 6.0, dt);
      if (screenLight) screenLight.intensity = screenGlow;

      // CI telemetry: crest glow, hinge LED strip/pip and the rear phone status cue.
      const safeDt = Number.isFinite(dt) && dt > 0 ? Math.min(dt, 0.2) : 0.016;
      telemetryClock += safeDt;
      emblemLevel = damp(emblemLevel, Number.isFinite(emblemTarget) ? emblemTarget : 0.88, 6.0, dt);
      telemetryState = C.vrmPropModels?.classifyTelemetry?.(emblemTarget) || "idle";
      if (laptopModel) animateLaptopNow();
      if (phoneModel) {
        phoneAnim.buzz = phoneBuzzGlowMesh?.material?.opacity ?? 0;
        phoneAnim.clock = telemetryClock;
        C.vrmPropModels.animatePhone(phoneModel, phoneAnim);
      }
    }

    function getLaptopObject() { return laptopGroup; }

    function projectLaptopBounds(camOverride, scissorRect, anchorRect, overlayMode, scratchBox, scratchVec) {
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
      if (!hasBox || !box.min || !box.max) return null;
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

    function getPropObjects() {
      const out = [];
      if (laptopGroup) out.push(laptopGroup);
      if (phoneGroup) out.push(phoneGroup);
      return out;
    }

    // One metrics view refreshed in place per call (zero allocation per frame);
    // callers read it immediately and never retain it across frames.
    const metrics = { liveLaptopOffset, propStats, palmGrip };

    function getMetrics() {
      const m = metrics;
      m.basePos = basePos;
      m.baseScale = baseScale;
      m.baseVisH = baseVisH;
      m.baseVisHalfW = baseVisHalfW;
      m.phoneBasePos = phoneBasePos;
      m.phoneRestPos = phoneRestPos;
      m.dirDxMax = dirDxMax;
      m.frameBottomY = frameBottomY;
      m.deskPlaneY = deskPlaneY;
      m.lidTopWorldY = lidTopWorldY;
      m.lidTopViewportPct = lidTopViewportPct;
      m.elbowViewportPct = elbowViewportPct;
      m.chinViewportPct = chinViewportPct;
      m.headViewportPct = headViewportPct;
      m.screenGlow = screenGlow;
      m.phoneScreenGlow = phoneScreenGlow;
      m.hasLaptopProp = !!laptopGroup;
      m.hasPhoneProp = !!phoneGroup;
      m.phoneRestHidden = phoneRestHidden;
      m.telemetry = telemetryState;
      m.phoneScreenTheme = phoneModel?.screenMode || null;
      m.laptopLook = laptopLook;
      m.laptopSeed = laptopSeed;
      return m;
    }

    function dispose() {
      if (laptopGroup && scene) scene.remove(laptopGroup);
      if (phoneGroup && scene) scene.remove(phoneGroup);
      if (screenLight && scene) scene.remove(screenLight);
      if (deskTop) scene.remove(deskTop, deskApron);
      deskTop = deskApron = deskPlaneY = null;
      if (laptopGroup) delete laptopGroup.userData.onStudioTheme;
      if (phoneGroup) delete phoneGroup.userData.onStudioTheme;
      for (const g of geometries) { try { g.dispose?.(); } catch (_) { /* ignore */ } }
      for (const m of materials) { try { m.dispose?.(); } catch (_) { /* ignore */ } }
      for (const tx of textures) { try { tx.dispose?.(); } catch (_) { /* ignore */ } }
      geometries.length = 0;
      materials.length = 0;
      textures.length = 0;
      laptopGroup = lidMesh = laptopModel = null;
      phoneGroup = phoneScreenMesh = phoneBuzzGlowMesh = phoneModel = null;
      screenLight = phoneShadowMesh = null;
      propStats.triangles = propStats.laptopTriangles = propStats.phoneTriangles = 0;
      propStats.drawCalls = propStats.textures = 0;
      palmGrip.mode = "none";
      palmGrip.weight = 0;
      lastFraming = null;
      phonePoseInitialized = false;
      phoneRestHidden = false;
      frameBottomY = -Infinity;
      laptopLook = null;
      lidPaintKey = "";
    }

    return {
      buildPropIfNeeded,
      applyAccentVisuals,
      setCalibration,
      getPropCalibration,
      getPropAnchorWorld,
      applyLaptopTransform,
      applyPhoneTransform,
      layoutProp,
      setDeskDocked,
      syncPhoneToHand,
      updateVisuals,
      getLaptopObject,
      projectLaptopBounds,
      getPropObjects,
      getMetrics,
      applyLaptopVariant,
      getLaptopSeed,
      isLaptopHidden,
      laptopSeedForSession,
      dispose
    };
  }

  Object.assign(C, {
    sessionAccentForKey,
    vrmCoLeadProps: {
      DEFAULT_ACCENT,
      SESSION_ACCENT_PALETTE,
      LID_TILT_RAD,
      normalizeHexColor,
      hexToRgb,
      mixRgbToHex,
      sessionAccentForKey,
      findPaletteEntryByHex,
      makeLidTexture,
      makeEmblemGlowTexture,
      makePhoneScreenTexture,
      makePhoneBackTexture,
      makeContactShadowTexture,
      makeRoundedRectShape,
      createCoLeadProps
    }
  });
})(window.WsCompanion);
