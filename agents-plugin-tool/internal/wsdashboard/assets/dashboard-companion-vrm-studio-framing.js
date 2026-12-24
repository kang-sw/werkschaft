(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead Studio: Bust Framing Solver, Theme-Adaptive Lighting, Prop-Only
  // PMREM Environment, Contact Shadows, Palm Probes & Procedural Prop Textures
  // ============================================================================
  // Loaded after dashboard-companion-vrm-fx.js and before the props/pose/colead
  // modules. Every per-frame helper here is allocation-free; textures, lights,
  // and the PMREM environment are built once per renderer and disposed with it.

  const DEG = Math.PI / 180;
  const HEADROOM_RATIO = 0.12;
  const HEADROOM_MIN = 0.10;
  const HEADROOM_MAX = 0.14;
  const TYPING_FOV = 15;
  const TYPING_HEADROOM = 0.125;
  const KEYBOARD_SLOT_RATIO = 0.98;
  // Crown-to-key span at the typing camera's perspective. M2 at this span
  // corresponds to a roughly 1.58 m avatar and a 30 cm laptop.
  const TYPING_REFERENCE_SPAN = 0.59;
  const TYPING_CONE = 2 * Math.tan(TYPING_FOV * DEG * 0.5);
  const TYPING_POSE = Object.freeze({
    elapsed: 0, typingWeight: 1, glanceWeight: 0, sleepyWeight: 0, reactionWeight: 0,
    workingWeight: 0, tiltDir: 1, headYaw: 0, headPitch: 5.6 * DEG
  });
  const ENV_METALNESS_MIN = 0.3;

  function clamp(v, lo, hi) {
    return v < lo ? lo : (v > hi ? hi : v);
  }

  // ---------------------------------------------------------------------------
  // Bust framing
  // ---------------------------------------------------------------------------
  function typingFramingTargets() {
    return (C.vrmCoLeadPose || C.vrmCoLeadMath)?.computeCoLeadTargets?.(TYPING_POSE);
  }

  // The dashboard and Rig Studio measure the same lowered reference pose.
  function measureBust(THREE, vrm) {
    const bone = name => vrm.humanoid?.getNormalizedBoneNode(name);
    const at = node => node?.getWorldPosition(new THREE.Vector3());
    const head = at(bone("head")) || new THREE.Vector3(0, 1.45, 0);
    const chest = at(bone("upperChest") || bone("chest") || bone("spine")) || new THREE.Vector3(0, 1.18, 0);
    const hips = at(bone("hips"));
    const torsoSpan = Math.max(0.04, head.y - chest.y);
    const waistY = hips && hips.y < chest.y
      ? hips.y + (chest.y - hips.y) * 0.32
      : chest.y - torsoSpan * 1.05;

    let elbowY = 0, elbowZ = 0, elbowCount = 0;
    let armChainLen = 0, chainCount = 0;
    let handY = 0, handZ = 0, handCount = 0;
    const shoulders = [];
    for (const side of ["left", "right"]) {
      const shoulder = at(bone(side + "UpperArm"));
      if (shoulder) shoulders.push(shoulder.x);
      const elbow = at(bone(side + "LowerArm"));
      if (!elbow) continue;
      elbowY += elbow.y;
      elbowZ += elbow.z;
      elbowCount++;
      const wrist = at(bone(side + "Hand"));
      if (!shoulder || !wrist) continue;
      armChainLen += Math.hypot(shoulder.x - elbow.x, shoulder.y - elbow.y, shoulder.z - elbow.z)
        + Math.hypot(wrist.x - elbow.x, wrist.y - elbow.y, wrist.z - elbow.z);
      chainCount++;
      const fingers = at(bone(side + "MiddleDistal") || bone(side + "IndexDistal"));
      handY += fingers?.y ?? wrist.y;
      handZ += fingers?.z ?? wrist.z;
      handCount++;
    }

    let fullBox, upperBox;
    if (typeof THREE.Box3 === "function") {
      fullBox = new THREE.Box3();
      upperBox = new THREE.Box3();
      const meshBox = new THREE.Box3();
      vrm.scene.traverse(obj => {
        if (!obj.isMesh || obj.visible === false || !obj.geometry) return;
        if (obj.isSkinnedMesh) obj.computeBoundingBox?.();
        else if (!obj.geometry.boundingBox) obj.geometry.computeBoundingBox?.();
        const box = obj.isSkinnedMesh ? obj.boundingBox : obj.geometry.boundingBox;
        if (!box || box.isEmpty()) return;
        meshBox.copy(box).applyMatrix4(obj.matrixWorld);
        if (!Number.isFinite(meshBox.min.y) || !Number.isFinite(meshBox.max.y)) return;
        fullBox.union(meshBox);
        if (meshBox.min.y >= waistY - torsoSpan * 0.55) upperBox.union(meshBox);
      });
    }

    const usedBox3 = !!fullBox && !fullBox.isEmpty();
    const height = usedBox3 ? fullBox.max.y - fullBox.min.y : torsoSpan * 6;
    const bustSpan = Math.max(torsoSpan, height * 0.075);
    const shoulderSpan = Math.max(bustSpan * 1.25, shoulders.length === 2 ? Math.abs(shoulders[0] - shoulders[1]) : 0);
    let topY = head.y + bustSpan * 0.72;
    let frontOffset = bustSpan * 0.45;
    let upperWidth = shoulderSpan * 1.85;
    if (usedBox3) {
      topY = Math.max(topY, fullBox.max.y);
      frontOffset = clamp(fullBox.max.z - head.z, bustSpan * 0.3, height * 0.24);
      if (!upperBox.isEmpty()) {
        const halfWidth = Math.max(Math.abs(upperBox.max.x - head.x), Math.abs(upperBox.min.x - head.x));
        upperWidth = Math.max(upperWidth, Math.min(halfWidth * 2.12, shoulderSpan * 3.2));
      }
    }
    return {
      headY: head.y, chestY: chest.y, waistY, topY, centerX: head.x, headZ: head.z,
      bustSpan, upperWidth, frontOffset, usedBox3, modelHeight: height,
      bustOnly: !!(usedBox3 && Number.isFinite(hips?.y) && fullBox.min.y >= hips.y),
      elbowY: elbowCount ? elbowY / elbowCount : null,
      elbowZ: elbowCount ? elbowZ / elbowCount : head.z,
      armChainLen: chainCount ? armChainLen / chainCount : null,
      handY: handCount ? handY / handCount : null,
      handZ: handCount ? handZ / handCount : null
    };
  }

  function normalizeAvatar(THREE, vrm, renderer) {
    C.vrmStudio.normalizeDockedVrmMaterials(THREE, vrm.scene, renderer);
    const { scene } = vrm;
    scene.scale?.setScalar?.(1);
    scene.updateMatrixWorld(true);
    const raw = measureBust(THREE, vrm);
    const validRig = scene.scale?.setScalar && vrm.humanoid?.getNormalizedBoneNode("head") &&
      Number.isFinite(raw.armChainLen) && raw.armChainLen > 0.04;
    const typingProp = validRig ? C.vrmCoLeadProps?.solveTypingProp?.(raw) : null;
    const span = typingProp && raw.topY - typingProp.keyboardY +
      (TYPING_HEADROOM - 0.5) * TYPING_CONE * (typingProp.keyboardZ - raw.headZ);
    const fit = Number.isFinite(span) && span > 0.04 ? TYPING_REFERENCE_SPAN / span : 1;
    let avatarScale = clamp(fit, 0.65, 1.85);
    scene.scale?.setScalar?.(avatarScale);
    scene.updateMatrixWorld(true);
    let anchors = avatarScale === 1 ? raw : measureBust(THREE, vrm);
    let fixedLaptopProjection = !!typingProp && span > 0.04 && fit === avatarScale;
    if (fixedLaptopProjection && renderer?.readRenderTargetPixels) {
      const frame = solveBustFraming({ ...anchors, fixedLaptopProjection, aspect: 2 });
      const ratio = probeTypingCrown(THREE, scene, renderer, anchors, frame);
      if (ratio > 0 && (ratio < 0.11 || ratio > 0.13)) {
        // Hair cards and crown depth can move the rendered top inside their
        // bounds. Correct the fit while the lens is still fixed to the laptop.
        const projectedSpan = TYPING_REFERENCE_SPAN - (ratio - HEADROOM_RATIO) * frame.frameHeight;
        const corrected = avatarScale * TYPING_REFERENCE_SPAN / projectedSpan;
        if (Number.isFinite(corrected) && corrected > 0) {
          avatarScale = clamp(corrected, 0.65, 1.85);
          scene.scale.setScalar(avatarScale);
          scene.updateMatrixWorld(true);
          anchors = measureBust(THREE, vrm);
          fixedLaptopProjection = avatarScale === corrected;
        }
      }
    }
    if (avatarScale !== 1) vrm.springBoneManager?.reset?.();
    return { ...anchors, avatarScale, rawHeight: raw.modelHeight, fixedLaptopProjection };
  }

  function probeTypingCrown(THREE, avatarRoot, renderer, anchors, frame) {
    const width = 480, height = 240;
    const near = C.vrmOverlayMath?.CAMERA_NEAR ?? 0.35;
    const far = C.vrmOverlayMath?.CAMERA_FAR ?? 12;
    const camera = new THREE.PerspectiveCamera(frame.fov, frame.aspect, near, far);
    camera.position.set(anchors.centerX, frame.targetY, anchors.headZ + frame.dist);
    camera.lookAt(anchors.centerX, frame.targetY, anchors.headZ);
    const target = new THREE.WebGLRenderTarget(width, height);
    const previousTarget = renderer.getRenderTarget();
    const color = renderer.getClearColor(new THREE.Color());
    const alpha = renderer.getClearAlpha();
    try {
      renderer.setRenderTarget(target);
      renderer.setClearColor(0, 0);
      renderer.clear();
      renderer.render(avatarRoot, camera);
      const pixels = alphaPixels(width, height);
      renderer.readRenderTargetPixels(target, 0, 0, width, height, pixels);
      return scanAlphaTopRow(pixels, width, height).ratio;
    } finally {
      renderer.setRenderTarget(previousTarget);
      renderer.setClearColor(color, alpha);
      target.dispose();
    }
  }

  // Fit the crown and keyboard deck at their different depths. A narrower
  // lens keeps the nearer laptop and the face closer to the same scale.
  function solveBustFraming(input) {
    const typingProp = input && C.vrmCoLeadProps?.solveTypingProp?.(input);
    const fov = typingProp ? TYPING_FOV : Number.isFinite(input?.fov) && input.fov > 1 ? input.fov : 26;
    const tanHalf = Math.tan(fov * DEG * 0.5);
    const aspect = Math.max(0.45, Number.isFinite(input?.aspect) ? input.aspect : 1.2);
    const canonical = typingProp && input.fixedLaptopProjection;
    const ratio = canonical ? TYPING_HEADROOM :
      clamp(Number.isFinite(input?.headroomRatio) ? input.headroomRatio : typingProp ? TYPING_HEADROOM : HEADROOM_RATIO, HEADROOM_MIN, HEADROOM_MAX);
    const topY = Number.isFinite(input?.topY) ? input.topY : 1.6;
    const waistY = Number.isFinite(input?.waistY) ? input.waistY : topY - 0.6;
    const bustSpan = Math.max(0.04, Number.isFinite(input?.bustSpan) ? input.bustSpan : 0.3);
    const frontOffset = Math.max(0, Number.isFinite(input?.frontOffset) ? input.frontOffset : bustSpan * 0.45);
    const upperWidth = Math.max(0.04, Number.isFinite(input?.upperWidth) ? input.upperWidth : bustSpan * 2.3);

    const visibleBustSpan = Math.max(bustSpan * 2.1, topY - waistY);
    const keyboardPct = KEYBOARD_SLOT_RATIO;
    const headZ = Number.isFinite(input?.headZ) ? input.headZ : 0;
    const keyboardDepth = typingProp ? typingProp.frontZ - headZ : 0;
    let heightFrame = typingProp
      ? (topY - typingProp.deckY + (keyboardPct - 0.5) * 2 * tanHalf * keyboardDepth) / (keyboardPct - ratio)
      : visibleBustSpan / (1 - ratio);
    if (canonical) {
      // The normalized avatar has the reference span, so keep the lens at a
      // fixed distance from the laptop. Its rigid shape projects identically.
      heightFrame = (TYPING_REFERENCE_SPAN + typingProp.keyboardY - typingProp.deckY +
        (keyboardPct - 0.5) * TYPING_CONE * (typingProp.frontZ - typingProp.keyboardZ)) / (keyboardPct - ratio) +
        TYPING_CONE * (typingProp.keyboardZ - headZ);
    }
    const distForHeight = Math.max(bustSpan, heightFrame) * 0.5 / tanHalf;
    // Width must fit on the front plane, including the nearer laptop lid.
    const bodyDist = (upperWidth / aspect) * 0.5 / tanHalf + frontOffset;
    const laptopDist = typingProp ? (typingProp.scale / aspect) * 0.55 / tanHalf + typingProp.z - headZ : 0;
    const distForWidth = Math.max(bodyDist, laptopDist);
    const limitedBy = distForWidth > distForHeight ? "width" : "height";
    const dist = Math.max(distForHeight, distForWidth);
    const frameHeight = 2 * dist * tanHalf;
    // When width sets the distance, place the extra space below the crown.
    const targetY = typingProp && limitedBy === "height"
      ? typingProp.deckY + (keyboardPct - 0.5) * 2 * tanHalf * (dist - keyboardDepth)
      : topY + frameHeight * (ratio - 0.5);
    const frameTopY = targetY + frameHeight * 0.5;
    return { dist, frameHeight, frameTopY, targetY, keyboardCrop: !!typingProp, headroomRatio: ratio, limitedBy, aspect, fov };
  }

  // Load-time framing QA metrics (slot percentages) from the solved camera.
  function measureFraming(THREE, camera, framing) {
    if (!THREE || typeof THREE.Vector3 !== "function" || !camera || !framing) return null;
    const v = new THREE.Vector3();
    if (typeof v.project !== "function") return null;
    camera.updateMatrixWorld?.(true);
    const cx = framing.centerX || 0;
    const z = framing.headZ || 0;
    v.set(cx, framing.topY, z).project(camera);
    const headroomPct = (1 - v.y) * 50;
    const halfW = Math.max(0, (framing.upperWidth || 0) * 0.5);
    v.set(cx + halfW, framing.chestY, z).project(camera);
    const rightEdge = v.x;
    v.set(cx - halfW, framing.chestY, z).project(camera);
    const leftEdge = v.x;
    const sideMarginPct = Math.min(1 - rightEdge, 1 + leftEdge) * 50;
    return {
      headroomPct: Number(headroomPct.toFixed(2)),
      sideMarginPct: Number(sideMarginPct.toFixed(2)),
      limitedBy: framing.limitedBy || "height"
    };
  }

  // One-shot pixel-true headroom probe (never per frame). Reads the docked slot's
  // alpha right after renderer.render (same task, so preserveDrawingBuffer is not
  // needed) and returns the first visible row from the top as a slot ratio. This
  // catches alpha-cut hair/ear/hat cards whose geometry bounds sit above the
  // visible silhouette. rect is CSS px (top-left origin) inside a viewport vh tall.
  let alphaProbeBuf = null;
  function alphaPixels(width, height) {
    const need = width * height * 4;
    if (!alphaProbeBuf || alphaProbeBuf.length < need) alphaProbeBuf = new Uint8Array(need);
    return alphaProbeBuf;
  }

  function measureAlphaTopRow(gl, rect, vh, dpr) {
    if (!gl || typeof gl.readPixels !== "function" || !rect || !(rect.width > 0) || !(rect.height > 0)) return null;
    const s = Number.isFinite(dpr) && dpr > 0 ? dpr : 1;
    const x = Math.max(0, Math.round(rect.left * s));
    const y = Math.max(0, Math.round((vh - rect.top - rect.height) * s));
    const w = Math.max(1, Math.round(rect.width * s));
    const h = Math.max(1, Math.round(rect.height * s));
    const pixels = alphaPixels(w, h);
    try {
      gl.readPixels(x, y, w, h, gl.RGBA, gl.UNSIGNED_BYTE, pixels);
    } catch (_) {
      return null;
    }
    return scanAlphaTopRow(pixels, w, h);
  }

  function scanAlphaTopRow(pixels, w, h) {
    // GL rows are bottom-up; two pixels keep isolated antialiasing specks out.
    for (let row = h - 1; row >= 0; row--) {
      let hits = 0;
      const base = row * w * 4;
      for (let i = 0; i < w; i++) {
        if (pixels[base + i * 4 + 3] > 12 && ++hits >= 2) break;
      }
      if (hits >= 2) return { topRow: h - 1 - row, height: h, ratio: (h - 1 - row) / h };
    }
    return { topRow: -1, height: h, ratio: -1 };
  }

  C._vrmStudioFraming = {
    HEADROOM_RATIO,
    HEADROOM_MIN,
    HEADROOM_MAX,
    ENV_METALNESS_MIN,
    clamp,
    typingFramingTargets,
    measureBust,
    normalizeAvatar,
    solveBustFraming,
    measureFraming,
    measureAlphaTopRow
  };
})(window.WsCompanion);
