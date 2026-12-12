(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead Prop Lifecycle, Framing, Telemetry & Hand-Sync Helpers
  // ============================================================================
  // Owns the co-lead laptop (three chassis, seeded looks) + Pineapple Phone
  // lifecycle (built once via C.vrmPropModels, disposed here), session accent
  // visuals, telemetry LEDs, upward screen bounce light, the off-frame resting
  // phone, and prop AABB accessors consumed by the dynamic scissor overlay.
  const PM = C.vrmCoLeadPropsMath;
  const { DEG, DEFAULT_ACCENT, LID_TILT_RAD, LAPTOP_WORLD_SCALE, KEYBOARD_Y, KEYBOARD_Z, lidCos, lidTopOffsetY, lidTopOffsetZ, SCREEN_BOUNCE_BASE, OFFSET_KEYS, POSE_KEYS, SESSION_ACCENT_PALETTE, clamp, lerp, easeInOutCubic, dampAlpha, damp, normalizeHexColor, hexToRgb, mixRgbToHex, sessionAccentForKey, findPaletteEntryByHex, makeLidTexture, makeEmblemGlowTexture, makePhoneScreenTexture, makePhoneBackTexture, makeContactShadowTexture, makeRoundedRectShape, solveTypingProp, solveBustSink, normalizeCalEntry } = PM;

  function createCoLeadProps(opts = {}) {
    const THREE = opts.THREE || null;
    const scene = opts.scene || null;
    const camera = opts.camera || null;

    let laptopGroup = null;
    let lidMesh = null;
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
    const baseScale = LAPTOP_WORLD_SCALE;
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
    let keyboardBaseViewportPct = null;
    // World-space drop applied so the chassis reaches the slot bottom edge.
    let laptopDropY = 0;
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
    const hasQuat = !!(THREE && typeof THREE.Quaternion === "function" && typeof THREE.Euler === "function" && typeof THREE.Matrix4 === "function" && typeof THREE.Vector3 === "function");
    const palmFrame = { palmX: { x: 0, y: 0, z: 0 }, palmY: { x: 0, y: 0, z: 0 }, palmZ: { x: 0, y: 0, z: 0 }, center: { x: 0, y: 0, z: 0 } };
    const gripQuat = hasQuat ? new THREE.Quaternion() : null;
    // Palm-fitted grip math lives in props-models so the clip/v2 rig shares it.
    const phoneGrip = hasQuat && C.vrmPropModels?.createPhoneGrip ? C.vrmPropModels.createPhoneGrip(THREE) : null;
    const gripSolved = hasQuat ? { position: new THREE.Vector3(), quaternion: gripQuat } : null;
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

    function laptopSeedForSession(rid, initial) {
      return PM.laptopSeedForSession(seedMemo, laptopLook, laptopSeed, studioTheme, rid, initial);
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
        if (!laptopGroup.userData.wsClipOwned) laptopGroup.scale.set(ls, ls, ls);
        applyLaptopTransform();
      }
      // The next palm sync applies calibration to the held transform.
      if (phoneGroup && !phoneGroup.userData.wsClipOwned && palmGrip.mode !== "palm") {
        const ps = baseScale * calibration.smartphone.scale;
        phoneGroup.scale.set(ps, ps, ps);
        applyPhoneTransform();
      }
    }

    function getPropCalibration() { return PM.cloneCalibration(calibration); }

    function getPropAnchorWorld(threeArg, propId, anchor, outVec) {
      if (propId === "laptop" && anchor === "top" && isLaptopHidden()) return null;
      return PM.getPropAnchorWorld(THREE, laptopGroup, phoneGroup, baseScale, threeArg, propId, anchor, outVec);
    }

    function projectLaptopBounds(camOverride, scissorRect, anchorRect, overlayMode, scratchBox, scratchVec) {
      return PM.projectLaptopBounds(THREE, camera, laptopGroup, lidMesh, laptopModel, camOverride, scissorRect, anchorRect, overlayMode, scratchBox, scratchVec);
    }

    function getPhoneScreenWorld(out, x = 0, y = 0) {
      if (!phoneScreenMesh || palmGrip.mode === "none") return null;
      return phoneScreenMesh.localToWorld(out.set(x, y, 0));
    }

    let restScratch;
    // Canonical layout includes the measured laptop drop, but no live swap.
    function getPropRestWorld(name, outPos, outQuat) {
      if (name !== "laptop" || !laptopGroup) return null;
      const cal = calibration.laptop;
      restScratch ||= { pos: new THREE.Vector3(), quat: new THREE.Quaternion(), parent: new THREE.Quaternion(), euler: new THREE.Euler() };
      const { pos, quat, parent, euler } = restScratch;
      pos.set(basePos.x + cal.offset[0], basePos.y + cal.offset[1], basePos.z + cal.offset[2]);
      quat.setFromEuler(euler.set(
        LID_TILT_RAD + cal.rotation_deg[0] * DEG, cal.rotation_deg[1] * DEG, cal.rotation_deg[2] * DEG, "XYZ"));
      if (laptopGroup.parent) {
        laptopGroup.parent.localToWorld(pos);
        quat.premultiply(laptopGroup.parent.getWorldQuaternion(parent));
      }
      if (outPos && outQuat) { outPos.copy(pos); outQuat.copy(quat); return restScratch; }
      return { pos: pos.toArray(), quat: quat.toArray() };
    }

    function applyLaptopTransform() {
      if (!laptopGroup || laptopGroup.userData.wsClipOwned) return;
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
      if (!phoneGroup || phoneGroup.userData.wsClipOwned) return;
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

    function offsetHeldPhone(y) {
      if (phoneGroup && !phoneGroup.userData.wsClipOwned && palmGrip.mode !== "none") phoneGroup.position.y += y * easeInOutCubic(palmGrip.weight);
    }

    // Incomplete rigs use the knuckle anchor.
    function syncPhoneToHand(input, phoneHoldWeight) {
      if (phoneGroup?.userData.wsClipOwned) return;
      const w = clamp(Number.isFinite(phoneHoldWeight) ? phoneHoldWeight : 0, 0, 1);
      palmGrip.weight = w;
      if (!phoneGroup) return;
      const deskScale = baseScale * calibration.smartphone.scale;
      const probe = input?.wrist ? input : null;
      const holdBlend = easeInOutCubic(w);
      const computePalm = C.vrmCoLeadPose?.computePalmFrame;
      if (w > 0.01 && probe?.hasFingers && hasQuat && phoneGrip && typeof computePalm === "function" &&
          computePalm(probe.wrist, probe.index, probe.middle, probe.little, probe.side || "left", palmFrame)) {
        const scale = phoneGrip.solve(palmFrame, calibration.smartphone.scale, gripSolved);
        const cx = gripSolved.position.x, cy = gripSolved.position.y, cz = gripSolved.position.z;
        const blendedScale = (1 - holdBlend) * deskScale + holdBlend * scale;
        phoneGroup.scale.setScalar(blendedScale);
        gripAxisX.set(palmFrame.palmX.x, palmFrame.palmX.y, palmFrame.palmX.z);
        gripAxisY.set(palmFrame.palmY.x, palmFrame.palmY.y, palmFrame.palmY.z);
        gripAxisZ.set(palmFrame.palmZ.x, palmFrame.palmZ.y, palmFrame.palmZ.z);
        phoneGroup.position.set(
          lerp(livePhonePose.x, cx, holdBlend),
          lerp(livePhonePose.y, cy, holdBlend),
          lerp(livePhonePose.z, cz, holdBlend)
        );
        phoneGroup.quaternion.slerp(gripQuat, holdBlend);
        palmGrip.mode = "palm";
        palmGrip.side = palmFrame.side;
        gripAxisZ.set(0, 0, 1).applyQuaternion(gripQuat);
        palmGrip.normal.x = gripAxisZ.x; palmGrip.normal.y = gripAxisZ.y; palmGrip.normal.z = gripAxisZ.z;
        palmGrip.center.x = cx; palmGrip.center.y = cy; palmGrip.center.z = cz;
        palmGrip.phoneUpDot = gripAxisY.set(0, 1, 0).applyQuaternion(gripQuat).y;
        palmGrip.screenFacing = 0;
        // The tap solver tracks the rendered screen throughout the hold blend.
        const pq = phoneGroup.quaternion;
        putXYZ(palmGrip.origin, phoneGroup.position);
        putXYZ(palmGrip.axisX, gripAxisX.set(1, 0, 0).applyQuaternion(pq));
        putXYZ(palmGrip.axisY, gripAxisX.set(0, 1, 0).applyQuaternion(pq));
        putXYZ(palmGrip.axisZ, gripAxisX.set(0, 0, 1).applyQuaternion(pq));
        palmGrip.screenDepth = 0.0145 * blendedScale;
        palmGrip.halfW = 0.097 * blendedScale;
        palmGrip.halfH = 0.187 * blendedScale;
        if (probe.hasHead) {
          const hx = probe.head.x - cx, hy = probe.head.y - cy, hz = probe.head.z - cz;
          const hl = Math.hypot(hx, hy, hz) || 1;
          palmGrip.screenFacing = (gripAxisZ.x * hx + gripAxisZ.y * hy + gripAxisZ.z * hz) / hl;
        }
        return;
      }
      if (palmGrip.mode === "palm") phoneGroup.scale.setScalar(deskScale);
      if (!input || w <= 0.01) { palmGrip.mode = "none"; return; }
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
      const sink = lastFraming.avatarSinkY || 0;
      const elbowY = lastFraming.elbowY - sink;
      const elbowZ = Number.isFinite(lastFraming.elbowZ) ? lastFraming.elbowZ : headZ;
      const typingProp = solveTypingProp(lastFraming);
      const armLen = Math.max(0.04, lastFraming.armChainLen || bustSpan * 1.9);
      const laptopZ = typingProp?.z ?? headZ + Math.min(armLen * 0.77, camDist * 0.42);
      const dToCam = Math.max(0.04, camZ - laptopZ);
      const visHalfH = dToCam * tanHalf;
      const visHalfW = visHalfH * aspect;
      const lidScale = baseScale;
      const visH = visHalfH * 2;
      const rayY = camY + (targetY - camY) * (dToCam / camDist);
      const screenBottomY = rayY - visHalfH;

      const lidTopY = typingProp
        ? typingProp.y + lidTopOffsetY * lidScale
        : Math.min(chestY, screenBottomY + visH * 0.172);
      lidTopWorldY = lidTopY;
      lidTopWorldZ = laptopZ + lidTopOffsetZ * lidScale;
      basePos = { x: centerX, y: lidTopY - lidTopOffsetY * lidScale, z: laptopZ };
      baseVisH = visH;
      baseVisHalfW = visHalfW;

      deskPlaneY = typingProp ? typingProp.bottomY : null;
      const phoneDeskX = centerX + Math.min(lidScale * 0.67, Math.max(lidScale * 0.55, visHalfW - lidScale * 0.14));
      // The full deck supplies the desk plane. On bust rigs keep the tilted
      // phone above the viewport bottom where it can be seen.
      const phoneDeskY = deskPlaneY === null
        ? Math.max(basePos.y - 0.317 * lidScale * lidCos + 0.11 * lidScale, screenBottomY + 0.075 * lidScale)
        : deskPlaneY + lidScale * 0.17;
      const phoneDeskZ = laptopZ + lidScale * 0.045;
      phoneBasePos = { x: phoneDeskX, y: phoneDeskY, z: phoneDeskZ };
      // At rest the phone parks half a lid below the frame bottom (fully out of
      // the rail, bleed padding included); lifts/buzzes spring it up into view.
      frameBottomY = screenBottomY;
      phoneRestPos = { x: phoneDeskX, y: screenBottomY - lidScale * 0.5, z: phoneDeskZ };
      recomputeDirDxMax();

      let laptopDrop = 0;
      laptopDropY = 0;
      if (laptopGroup) {
        const ls = lidScale * calibration.laptop.scale;
        if (!laptopGroup.userData.wsClipOwned) laptopGroup.scale.set(ls, ls, ls);
        // Seat the chassis on the slot's bottom edge: fits that cannot reach the
        // canonical 98% deck line (wide hair, width-limited slots) would
        // otherwise leave the torso visible under the laptop.
        laptopDrop = PM.measureLaptopBottomDrop(scratchVec, laptopGroup, lidMesh, basePos, cam, visH);
        if (laptopDrop > 0) {
          laptopDropY = laptopDrop;
          basePos.y -= laptopDrop;
          lidTopWorldY -= laptopDrop;
          if (deskPlaneY !== null) {
            deskPlaneY -= laptopDrop;
            phoneBasePos.y -= laptopDrop;
          }
        }
        applyLaptopTransform();
      }
      if (phoneGroup && !phoneGroup.userData.wsClipOwned && palmGrip.mode !== "palm") {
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
      keyboardBaseViewportPct = null;
      if (scratchVec && typeof cam.updateMatrixWorld === "function" && typeof scratchVec.project === "function") {
        cam.updateMatrixWorld(true);
        const ndcToBottomPct = ndcY => clamp((ndcY + 1) * 50, -50, 150);
        scratchVec.set(centerX, lidTopWorldY, lidTopWorldZ).project(cam);
        lidTopViewportPct = ndcToBottomPct(scratchVec.y);        if (hasElbow) {
          scratchVec.set(centerX, elbowY, elbowZ).project(cam);
          elbowViewportPct = (1 - scratchVec.y) * 50;
        }

        if (typingProp) {
          scratchVec.set(centerX, typingProp.deckY - laptopDrop, typingProp.frontZ).project(cam);
          keyboardBaseViewportPct = (1 - scratchVec.y) * 50;
        }

        const chinEstY = headY - sink - bustSpan * 0.10;
        scratchVec.set(centerX, chinEstY, headZ + 0.08).project(cam);
        chinViewportPct = ndcToBottomPct(scratchVec.y);

        scratchVec.set(centerX, headY - sink, headZ).project(cam);
        headViewportPct = ndcToBottomPct(scratchVec.y);
      } else {
        lidTopViewportPct = clamp(((lidTopWorldY - screenBottomY) / Math.max(0.001, visH)) * 100, 0, 100);
        chinViewportPct = clamp((((headY - sink - bustSpan * 0.10) - screenBottomY) / Math.max(0.001, visH)) * 100, 0, 100);
        headViewportPct = clamp(((headY - sink - screenBottomY) / Math.max(0.001, visH)) * 100, 0, 100);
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
      if (!phoneGroup?.userData.wsClipOwned) syncPhoneRestVisibility(phoneTarget);
      if (phoneShadowMesh?.material) {
        const baseOpacity = phoneShadowMesh.material.userData?.studioOpacity ?? 0.3;
        // Face-down the decal flips to the camera-facing side so the desk contact stays grounded.
        const cosRy = Math.cos(livePhonePose.ry), flip = cosRy < 0 ? -1 : 1, sp = phoneShadowMesh.position;
        phoneShadowMesh.rotation.y = flip < 0 ? Math.PI : 0;
        sp.x = flip * Math.abs(sp.x); sp.z = -flip * Math.abs(sp.z);
        phoneShadowMesh.material.opacity = baseOpacity * clamp(1 - palmGrip.weight * 1.6, 0, 1) * Math.abs(cosRy);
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

    function readKeyboardWorld(out) {
      return laptopGroup?.visible && laptopModel?.deck ? laptopModel.deck.getWorldPosition(out) : null;
    }

    function getPropObjects() {
      const out = [];
      if (laptopGroup) out.push(laptopGroup);
      if (phoneGroup) out.push(phoneGroup);
      return out;
    }

    // Direct lookup for hot-path gaze without constructing the inventory array.
    function getPropObject(id) {
      return id === "laptop" ? laptopGroup : id === "smartphone" || id === "phone" ? phoneGroup : null;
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
      m.keyboardBaseViewportPct = keyboardBaseViewportPct;
      m.laptopDropY = laptopDropY;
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
      deskPlaneY = null;
      laptopDropY = 0;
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
      getPropCalibration, getPropRestWorld,
      getPhoneScale: () => calibration.smartphone.scale,
      getPropAnchorWorld,
      applyLaptopTransform,
      applyPhoneTransform,
      layoutProp,
      syncPhoneToHand, offsetHeldPhone, getPhoneScreenWorld,
      updateVisuals,
      getLaptopObject, readKeyboardWorld,
      projectLaptopBounds,
      getPropObjects,
      getPropObject,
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
      solveTypingProp, solveBustSink,
      createCoLeadProps
    }
  });
})(window.WsCompanion);
