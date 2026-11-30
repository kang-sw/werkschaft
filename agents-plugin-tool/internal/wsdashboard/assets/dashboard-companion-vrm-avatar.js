(function (C) {
  "use strict";

  // ============================================================================
  // VRM Avatar Rigging, Framing, VRMA Playback, Pose & LookAt Controller
  // ============================================================================

  const {
    DEG,
    BASE_FOV,
    vrmGestures
  } = C.vrmExprInternals;
  const { conjugateVrm0Euler } = C.vrmMath;

  // ============================================================================
  // Calm Standing Bust Rest Pose + Subtle Breathing + Clamped Head/Eye Gaze
  // ============================================================================
  const BASE_BONES = [
    "spine", "chest", "upperChest", "neck", "head",
    "leftShoulder", "rightShoulder",
    "leftUpperArm", "leftLowerArm", "rightUpperArm", "rightLowerArm",
    "leftHand", "rightHand"
  ];
  // Body bones + 30 humanoid finger bones (rigs missing finger bones skip them).
  const POSE_BONES = Object.freeze(BASE_BONES.concat(C.vrmCoLeadPose?.FINGER_BONES || []));
  const ZERO_EULER = Object.freeze([0, 0, 0]);
  const EXTRA_VRMA_BONES = [
    "hips",
    "leftUpperLeg", "rightUpperLeg", "leftLowerLeg", "rightLowerLeg",
    "leftFoot", "rightFoot", "leftToes", "rightToes"
  ];
  const VRM_TEXTURE_SLOTS = Object.freeze([
    "map", "shadeMultiplyTexture", "shadingShiftTexture",
    "rimMultiplyTexture", "emissiveMap", "normalMap", "matcapTexture",
    "roughnessMap", "metalnessMap"
  ]);

  // One-time load normalization for the docked rail companion stage:
  // 1. Hide MToon back-face outline sub-materials (isOutline) so Three.js
  //    projectObject skips their draw calls cleanly (avoids sub-pixel dot/speckle
  //    collapse in the ~200-240px rail slot while preserving deepDispose).
  // 2. Enable hardware MSAA alphaToCoverage on alpha-cutout (MASK) materials.
  // 3. Normalize 2D textures once (anisotropy <= 4, WebGL2 linear mipmap minFilter).
  function normalizeDockedVrmMaterials(THREE, root, renderer) {
    const stats = { outlinesHidden: 0, alphaToCoverageEnabled: 0, texturesNormalized: 0 };
    if (!root || typeof root.traverse !== "function") return stats;
    const caps = renderer?.capabilities || null;
    const isWebGL2 = !!caps?.isWebGL2;
    const rawMaxAniso = typeof caps?.getMaxAnisotropy === "function" ? caps.getMaxAnisotropy() : 1;
    const targetAniso = Math.min(4, Math.max(1, Number.isFinite(rawMaxAniso) ? rawMaxAniso : 1));
    const mipFilter = THREE?.LinearMipmapLinearFilter;
    const seenMats = new Set();
    const seenTextures = new Set();

    const processMat = mat => {
      if (!mat || seenMats.has(mat)) return;
      seenMats.add(mat);
      if (mat.isOutline) {
        if (mat.visible !== false) {
          mat.visible = false;
          stats.outlinesHidden++;
        }
        return;
      }
      if (!mat.transparent && Number.isFinite(mat.alphaTest) && mat.alphaTest > 0) {
        if (!mat.alphaToCoverage) {
          mat.alphaToCoverage = true;
          mat.needsUpdate = true;
          stats.alphaToCoverageEnabled++;
        }
      }
      for (let i = 0; i < VRM_TEXTURE_SLOTS.length; i++) {
        const tex = mat[VRM_TEXTURE_SLOTS[i]];
        if (!tex || seenTextures.has(tex)) continue;
        seenTextures.add(tex);
        if (tex.isCompressedTexture || tex.isVideoTexture || tex.isRenderTargetTexture ||
            tex.isDepthTexture || tex.isCubeTexture || tex.isData3DTexture || tex.isDataArrayTexture) {
          continue;
        }
        let changed = false;
        const curAniso = Number.isFinite(tex.anisotropy) ? tex.anisotropy : 1;
        if (curAniso !== targetAniso) {
          tex.anisotropy = targetAniso;
          changed = true;
        }
        if (isWebGL2 && !tex.isDataTexture && mipFilter !== undefined) {
          if (tex.minFilter !== mipFilter) {
            tex.minFilter = mipFilter;
            changed = true;
          }
          if (tex.generateMipmaps !== true) {
            tex.generateMipmaps = true;
            changed = true;
          }
        }
        if (changed) {
          tex.needsUpdate = true;
          stats.texturesNormalized++;
        }
      }
    };

    root.traverse(obj => {
      if (!obj || !obj.material) return;
      if (Array.isArray(obj.material)) {
        for (let i = 0; i < obj.material.length; i++) processMat(obj.material[i]);
      } else {
        processMat(obj.material);
      }
    });
    return stats;
  }

  // Relaxed lowered-arm bust stand with gentle chest/spine/shoulder breathing.
  // Normalized VRM 1.0 axes (+X character-left, +Y up, +Z forward):
  //   leftUpperArm Z < 0 lowers arm naturally along the side;
  //   rightUpperArm Z > 0 lowers arm naturally along the side.
  function computeStandTargets(t, headPitchCue, headGazeYaw, headGazePitch, swayScale) {
    const breath = Math.sin(t * 1.45);
    const sway = Math.sin(t * 0.72) * (swayScale ?? 1);
    const neckPitch = headPitchCue * 0.42 + headGazePitch * 0.35;
    const headPitch = headPitchCue * 0.58 + headGazePitch * 0.65;
    const neckYaw = headGazeYaw * 0.35;
    const headYaw = headGazeYaw * 0.65 + sway * 0.016;
    return {
      spine: [breath * 0.012, sway * 0.010, 0],
      chest: [breath * 0.018, 0, 0],
      upperChest: [breath * 0.010, 0, 0],
      neck: [neckPitch, neckYaw, 0],
      head: [headPitch, headYaw, sway * 0.012],
      leftShoulder: [0, 0, -0.04 + breath * 0.014],
      rightShoulder: [0, 0, 0.04 - breath * 0.014],
      leftUpperArm: [0.04, 0.03, -1.26 - breath * 0.010],
      leftLowerArm: [0.04, -0.08, -0.08],
      rightUpperArm: [0.04, -0.03, 1.26 + breath * 0.010],
      rightLowerArm: [0.04, 0.08, 0.08],
      leftHand: [0, 0, 0.04],
      rightHand: [0, 0, -0.04]
    };
  }

  // Head crown anchor, computed once per VRM load: head-weighted skinned
  // vertices (raw head + descendants, weight >= 0.5, outline meshes skipped)
  // in normalized `head` bone-local space. A skull-sized column around the
  // head axis drops twin-tails and side ribbons, hanging hair never raises
  // the top, and a 99.5th percentile drops stray ahoge tips. x stays 0 so
  // the anchor is centered on the head; without samples a bust-scaled
  // fallback is used. The scratch vector serves per-frame projection.
  const CROWN_EXCLUDE = /outline/i;
  const wcomp = (a, i, k) => (k === 0 ? a.getX(i) : k === 1 ? a.getY(i) : k === 2 ? a.getZ(i) : a.getW(i));
  function pct(list, q) {
    const s = Float64Array.from(list).sort();
    return s.length ? s[Math.round((s.length - 1) * q)] : NaN;
  }

  function computeHeadCrown(THREE, vrm, bustSpan) {
    const h = vrm?.humanoid;
    const node = h?.getNormalizedBoneNode?.("head");
    if (!node || !vrm.scene || typeof THREE?.Vector3 !== "function") return null;
    try { h.update?.(); } catch (_) { /* ignore */ }
    vrm.scene.updateMatrixWorld(true);
    const raw = h.getRawBoneNode?.("head") || node;
    const headSet = new Set();
    const walk = n => { if (n && !headSet.has(n)) { headSet.add(n); for (const c of n.children || []) walk(c); } };
    walk(raw);
    const inv = node.matrixWorld.clone().invert();
    const unit = 1 / Math.max(1e-6, node.matrixWorld.getMaxScaleOnAxis?.() || 1);
    const xs = [], ys = [], zs = [], dx = [], dz = [];
    const p = new THREE.Vector3();
    vrm.scene.traverseVisible(obj => {
      if (!obj.isSkinnedMesh || CROWN_EXCLUDE.test(obj.name || "") || typeof obj.getVertexPosition !== "function") return;
      const g = obj.geometry, pa = g?.attributes?.position, si = g?.attributes?.skinIndex, sw = g?.attributes?.skinWeight;
      const bones = obj.skeleton?.bones;
      if (!pa || !si || !sw || !bones) return;
      for (let i = 0; i < pa.count; i++) {
        let w = 0, wd = 0;
        for (let k = 0; k < 4; k++) {
          const wk = wcomp(sw, i, k), b = wk > 0 ? bones[wcomp(si, i, k)] : null;
          if (b && headSet.has(b)) { w += wk; if (b === raw) wd += wk; }
        }
        if (w < 0.5) continue;
        obj.getVertexPosition(i, p).applyMatrix4(obj.matrixWorld).applyMatrix4(inv);
        if (!Number.isFinite(p.x + p.y + p.z)) continue;
        xs.push(p.x); ys.push(p.y); zs.push(p.z);
        if (wd >= 0.5) { dx.push(Math.abs(p.x)); dz.push(p.z); }
      }
    });
    const fallbackY = Math.max(0.12, (Number.isFinite(bustSpan) && bustSpan > 0 ? bustSpan : 0.27) * 0.8) * unit;
    let y = fallbackY, z = 0, source = "fallback";
    if (ys.length >= 12) {
      // Skull column from the head bone's own (face/scalp) vertices.
      const skullX = dx.length >= 12 ? dx : xs.map(Math.abs), skullZ = dz.length >= 12 ? dz : zs;
      const zc = pct(skullZ, 0.5);
      const rx = Math.max(0.04 * unit, pct(skullX, 0.98) * 1.15);
      const rz = Math.max(0.04 * unit, pct(skullZ.map(v => Math.abs(v - zc)), 0.98) * 1.15);
      const cy = [], cz = [];
      for (let i = 0; i < ys.length; i++) {
        if (Math.abs(xs[i]) <= rx && Math.abs(zs[i] - zc) <= rz) { cy.push(ys[i]); cz.push(zs[i]); }
      }
      const top = cy.length >= 8 ? pct(cy, 0.995) : NaN;
      if (top > 0.02 * unit) {
        let sum = 0, n = 0;
        for (let i = 0; i < cy.length; i++) if (cy[i] >= top - 0.03 * unit) { sum += cz[i]; n++; }
        y = top;
        z = n ? sum / n : zc;
        source = "mesh";
      }
    }
    if (!Number.isFinite(y) || !Number.isFinite(z)) { y = fallbackY; z = 0; source = "fallback"; }
    return { node, local: new THREE.Vector3(0, y, z), scratch: new THREE.Vector3(), source, samples: ys.length };
  }

  function createKeyboardReach(THREE, humanoid) {
    const key = new THREE.Vector3(), palmRay = new THREE.Vector3(), elbow = new THREE.Vector3();
    const axis = new THREE.Vector3(), scale = new THREE.Vector3();
    const rotation = new THREE.Quaternion();
    const arms = [];
    for (const side of ["left", "right"]) {
      const lower = humanoid?.getNormalizedBoneNode(side + "LowerArm");
      const finger = humanoid?.getNormalizedBoneNode(side + "MiddleDistal") ||
        humanoid?.getNormalizedBoneNode(side + "IndexDistal");
      const tip = finger || humanoid?.getNormalizedBoneNode(side + "Hand");
      if (lower?.parent && tip) arms.push({ lower, tip, minHover: finger ? 0.003 : 0.016, maxHover: finger ? 0.014 : 0.035 });
    }
    return (coLead, sink, weight) => {
      if (!coLead?.readKeyboardWorld(key)) return;
      for (let i = 0; i < arms.length; i++) {
        const { lower, tip, minHover, maxHover } = arms[i];
        tip.updateWorldMatrix(true, false);
        elbow.setFromMatrixPosition(lower.matrixWorld);
        palmRay.setFromMatrixPosition(tip.matrixWorld).sub(elbow);
        const reach = Math.hypot(palmRay.y, palmRay.z);
        if (!Number.isFinite(reach) || !(reach >= 0.04) || !(palmRay.z >= 0.03)) continue;
        // Rotate the whole forearm and hand together. Preserve the FK tap
        // height above the keys and keep the wrist's existing articulation.
        const hover = C.clamp(elbow.y + palmRay.y + sink - key.y, minHover, maxHover);
        const lift = C.clamp((key.y + hover - elbow.y) / reach, -1, 1);
        const pitch = C.clamp(Math.atan2(palmRay.y, palmRay.z) - Math.asin(lift), -0.52, 0.52);
        lower.parent.matrixWorld.decompose(axis, rotation, scale);
        axis.set(1, 0, 0).applyQuaternion(rotation.invert());
        lower.quaternion.premultiply(rotation.setFromAxisAngle(axis, pitch * weight));
      }
    };
  }

  // Rail-alert desk arm lock: the peek turns and bends the spine chain toward
  // the rail while both hands stay where they rested on the keys. Each wrist
  // is pinned to a hips-relative anchor captured on the first locked frame
  // (so the lock starts with zero jump), the elbow is re-solved by the law of
  // cosines with an outward/down pole, and the hand keeps its anchored world
  // orientation with half of the residual twist moved into the forearm.
  // Swing rotations (setFromUnitVectors) replace a hinge axis so the left and
  // right arms need no per-side sign convention. Scratch is preallocated: the
  // per-frame solve allocates nothing.
  function createDeskArmLock(THREE, humanoid) {
    const hips = humanoid?.getNormalizedBoneNode("hips") || null;
    const arms = [];
    for (const side of ["left", "right"]) {
      const upper = humanoid?.getNormalizedBoneNode(side + "UpperArm");
      const lower = humanoid?.getNormalizedBoneNode(side + "LowerArm");
      const hand = humanoid?.getNormalizedBoneNode(side + "Hand");
      if (!upper?.parent || !lower || !hand) continue;
      const twistAxis = new THREE.Vector3().copy(hand.position);
      if (twistAxis.lengthSq() > 1e-12) twistAxis.normalize(); else twistAxis.set(0, 0, 0);
      arms.push({ upper, lower, hand, twistAxis, anchorPos: new THREE.Vector3(), anchorQ: new THREE.Quaternion() });
    }
    const S = new THREE.Vector3(), E = new THREE.Vector3(), W = new THREE.Vector3();
    const Et = new THREE.Vector3(), Wt = new THREE.Vector3(), n = new THREE.Vector3(), pole = new THREE.Vector3();
    const v1 = new THREE.Vector3(), v2 = new THREE.Vector3(), mid = new THREE.Vector3(), sc = new THREE.Vector3();
    const qP = new THREE.Quaternion(), qU = new THREE.Quaternion(), qL = new THREE.Quaternion(), qH = new THREE.Quaternion();
    const qHips = new THREE.Quaternion(), sw1 = new THREE.Quaternion(), sw2 = new THREE.Quaternion();
    const qTmp = new THREE.Quaternion(), qTw = new THREE.Quaternion();
    const hipsInv = new THREE.Matrix4();
    let armed = false;
    const stats = { active: false, armed: false, weight: 0, frames: 0, residual: 0, maxResidual: 0, clamped: false };

    function reset() {
      armed = false;
      stats.active = false;
      stats.armed = false;
      stats.weight = 0;
    }

    function solveArm(arm, w) {
      const { upper, lower, hand } = arm;
      upper.parent.matrixWorld.decompose(v1, qP, sc);
      upper.matrixWorld.decompose(S, qU, sc);
      lower.matrixWorld.decompose(E, qL, sc);
      hand.matrixWorld.decompose(W, qH, sc);
      const a = E.distanceTo(S), b = W.distanceTo(E);
      if (!(a > 1e-4 && b > 1e-4)) return false;
      Wt.copy(arm.anchorPos).applyMatrix4(hips.matrixWorld);
      n.subVectors(Wt, S);
      const reach = n.length();
      if (!(reach > 1e-5)) return false;
      n.multiplyScalar(1 / reach);
      const d = C.clamp(reach, Math.abs(a - b) + 1e-4, (a + b) * 0.999);
      if (d !== reach) stats.clamped = true;
      // Elbow pole: keep the FK elbow side, biased outward from the chest
      // and down so the forearm clears both the torso and the laptop lid.
      pole.subVectors(E, S).addScaledVector(n, -v1.subVectors(E, S).dot(n));
      if (pole.lengthSq() > 1e-12) pole.normalize().multiplyScalar(0.6);
      v2.subVectors(S, mid);
      if (v2.lengthSq() > 1e-12) pole.addScaledVector(v2.normalize(), 0.5);
      pole.addScaledVector(v2.set(0, -1, 0).applyQuaternion(qHips), 0.5);
      pole.addScaledVector(n, -pole.dot(n));
      if (pole.lengthSq() < 1e-12) {
        pole.set(0, -1, 0).addScaledVector(n, n.y);
        if (pole.lengthSq() < 1e-12) pole.set(1, 0, 0).addScaledVector(n, -n.x);
      }
      pole.normalize();
      const cosA = C.clamp((a * a + d * d - b * b) / (2 * a * d), -1, 1);
      const sinA = Math.sqrt(Math.max(0, 1 - cosA * cosA));
      Et.copy(S).addScaledVector(n, a * cosA).addScaledVector(pole, a * sinA);
      Wt.copy(S).addScaledVector(n, d);
      // Upper arm swings its FK elbow onto the solved elbow; the forearm then
      // swings its (already carried) FK wrist onto the anchor.
      v1.subVectors(E, S).normalize();
      v2.subVectors(Et, S).normalize();
      sw1.setFromUnitVectors(v1, v2);
      qU.premultiply(sw1);
      v1.subVectors(W, E).applyQuaternion(sw1).normalize();
      v2.subVectors(Wt, Et).normalize();
      sw2.setFromUnitVectors(v1, v2);
      qL.premultiply(sw1).premultiply(sw2);
      qH.copy(qHips).multiply(arm.anchorQ);
      // Move half of the wrist's twist about the forearm axis into the forearm.
      if (arm.twistAxis.lengthSq() > 0) {
        qTmp.copy(qL).invert().multiply(qH);
        if (qTmp.w < 0) qTmp.set(-qTmp.x, -qTmp.y, -qTmp.z, -qTmp.w);
        const ax = arm.twistAxis;
        const tw = 2 * Math.atan2(qTmp.x * ax.x + qTmp.y * ax.y + qTmp.z * ax.z, qTmp.w);
        if (Number.isFinite(tw)) qL.multiply(qTw.setFromAxisAngle(ax, tw * 0.5));
      }
      upper.quaternion.slerp(qTmp.copy(qP).invert().multiply(qU), w);
      lower.quaternion.slerp(qTmp.copy(qU).invert().multiply(qL), w);
      hand.quaternion.slerp(qTmp.copy(qL).invert().multiply(qH), w);
      return true;
    }

    function apply(weight) {
      const w = C.clamp(Number.isFinite(weight) ? weight : 0, 0, 1);
      if (!hips || !arms.length || !(w > 0.002)) { reset(); return false; }
      // One refresh per arm: shoulders now carry this frame's FK spine lean.
      for (let i = 0; i < arms.length; i++) arms[i].hand.updateWorldMatrix(true, false);
      hips.matrixWorld.decompose(v1, qHips, sc);
      if (!armed) {
        hipsInv.copy(hips.matrixWorld).invert();
        for (let i = 0; i < arms.length; i++) {
          const arm = arms[i];
          arm.hand.matrixWorld.decompose(arm.anchorPos, qTmp, sc);
          arm.anchorPos.applyMatrix4(hipsInv);
          arm.anchorQ.copy(qHips).invert().multiply(qTmp);
        }
        armed = true;
        stats.maxResidual = 0;
      }
      mid.set(0, 0, 0);
      for (let i = 0; i < arms.length; i++) mid.add(v1.setFromMatrixPosition(arms[i].upper.matrixWorld));
      mid.multiplyScalar(1 / arms.length);
      stats.clamped = false;
      let residual = 0;
      for (let i = 0; i < arms.length; i++) {
        const arm = arms[i];
        if (!solveArm(arm, w)) continue;
        arm.hand.updateWorldMatrix(true, false);
        v1.setFromMatrixPosition(arm.hand.matrixWorld);
        residual = Math.max(residual, v1.distanceTo(v2.copy(arm.anchorPos).applyMatrix4(hips.matrixWorld)));
      }
      stats.active = true;
      stats.armed = armed;
      stats.weight = w;
      stats.frames++;
      stats.residual = residual;
      if (w > 0.98) stats.maxResidual = Math.max(stats.maxResidual, residual);
      return true;
    }

    return { apply, reset, stats, arms };
  }

  function create(deps) {
    const S = deps.state;
    let isVrm0 = false, fingerBoneCount = 0, calibFrames = 0, calibPasses = 0;
    let mixer = null, activeVrmaAction = null, activeVrmaKey = "";
    const vrmaClips = new Map(), vrmaLoading = new Set(), vrmaFailed = new Set();
    let armChains = null, activeSentinelKey = "", activeVrmaIsSentinel = false, activeVrmaClip = null, activeVrmaLoop = true, activeVrmaCacheKey = "";
    let vrmaSyncGen = 0, wantedVrmaKey = "", wantedVrmaCacheKey = "";
    let vrmBasePos = { x: 0, y: 0, z: 0 }, vrmBaseRot = { x: 0, y: 0, z: 0 };
    const smoothedLook = { yaw: 0, pitch: 0 }, smoothedHead = { yaw: 0, pitch: 0 };
    const boneRotations = new Map();
    let phoneGaze = null;
    let keyboardReach = null, avatarSinkY = 0, deskArmLock = null;
    let bustAnchors = null;
    let materialStats = null;
    let cameraFraming = {
      headY: 1.45, chestY: 1.18, waistY: 0.98, topY: 1.72,
      centerX: 0, headZ: 0,
      bustSpan: 0.27, targetY: 1.38, frameHeight: 0.85,
      headroomRatio: 0.13, cameraZ: 1.85, usedBox3: false
    };

    function disposeVrmState() {
      bustAnchors = null;
      materialStats = null;
      keyboardReach = null;
      deskArmLock = null;
      setBustSink(0);
      phoneGaze = null;
      vrmaSyncGen++;
      wantedVrmaKey = "";
      wantedVrmaCacheKey = "";
      if (activeVrmaAction) {
        activeVrmaAction.stop();
        activeVrmaAction = null;
        activeVrmaKey = "";
      }
      activeVrmaIsSentinel = false;
      activeVrmaClip = null;
      activeVrmaLoop = true;
      activeVrmaCacheKey = "";
      if (mixer) {
        mixer.stopAllAction();
        mixer = null;
      }
      vrmaClips.clear();
      vrmaLoading.clear();
      vrmaFailed.clear();
      boneRotations.clear();
      S.headCrown = null;
    }

    function applyImmediateStandPose(loadedVrm, vrm0Flag) {
      const targets = (S.coLead && C.vrmStudio?.typingFramingTargets?.()) || computeStandTargets(0, 0, 0, 0, 1);
      for (const boneName of POSE_BONES) {
        const node = loadedVrm.humanoid?.getNormalizedBoneNode(boneName);
        if (!node) continue;
        const rawTarget = targets[boneName] || ZERO_EULER;
        const [tx, ty, tz] = conjugateVrm0Euler(rawTarget[0], rawTarget[1], rawTarget[2], vrm0Flag);
        boneRotations.set(boneName, [tx, ty, tz]);
        node.rotation.set(tx, ty, tz, "XYZ");
      }
      loadedVrm.update(0);
      loadedVrm.scene.updateMatrixWorld(true);
    }

    function autoFrameBust(loadedVrm) {
      if (!loadedVrm || !S.camera || !S.runtime) return;
      const { THREE } = S.runtime;
      setBustSink(0);
      S.badge?.resetDockedClearance?.();
      loadedVrm.scene.updateMatrixWorld(true);
      if (!bustAnchors) bustAnchors = C.vrmStudio.measureBust(THREE, loadedVrm);
      const { centerX, headZ } = bustAnchors;
      const anchorRect = S.vp.getAnchorRect();
      const slotAspect = Math.max(0.45, anchorRect.width / Math.max(1, anchorRect.height));
      S.camera.aspect = slotAspect;
      const fr = C.vrmStudio.solveBustFraming({ ...bustAnchors, aspect: slotAspect, fov: BASE_FOV });
      setBustCamera(fr, centerX, headZ);
      cameraFraming = {
        ...bustAnchors, targetY: fr.targetY, frameHeight: fr.frameHeight, headroomRatio: fr.headroomRatio,
        cameraZ: headZ + fr.dist, fov: fr.fov, limitedBy: fr.limitedBy, keyboardCrop: fr.keyboardCrop,
        silhouetteTopY: bustAnchors.topY, avatarSinkY: 0
      };
      cameraFraming.qa = C.vrmStudio.measureFraming(THREE, S.camera, cameraFraming);
      S.coLead?.layoutProp(cameraFraming, S.camera);
      S.studio?.attachPropEnvironment(S.coLead?.getPropObjects?.());
      S.vp.markLaptopBoundsDirty();
      calibFrames = 6;
      calibPasses = 0;
    }

    function setBustCamera(framing, centerX, headZ) {
      S.camera.fov = framing.fov;
      S.camera.position.set(centerX, framing.targetY, headZ + framing.dist);
      S.camera.lookAt(centerX, framing.targetY, headZ);
      S.camera.updateProjectionMatrix();
    }

    function setBustSink(next) {
      if (!Number.isFinite(next) || !S.vrm?.scene) return;
      const dy = avatarSinkY - next;
      avatarSinkY = next;
      cameraFraming.avatarSinkY = next;
      if (dy === 0) return;
      vrmBasePos.y += dy;
      S.vrm.scene.position.y += dy;
      S.vp.invalidateBounds();
    }

    // Pixel-true headroom: once per framing, read the docked slot alpha after render
    // so the visible silhouette lands on the solved headroom ratio. The solver
    // keeps the deck pinned whenever the crop is limited by height.
    function calibrateHeadroom(R, bounds) {
      const fr = cameraFraming;
      if (!S.camera || !(fr.frameHeight > 0)) return;
      const { width, height, overlayMode } = S.vp.getDimensions();
      const rect = overlayMode ? R : { left: 0, top: 0, width, height };
      const probe = C.vrmStudio?.measureAlphaTopRow?.(S.renderer.getContext?.(), rect, overlayMode ? bounds.vh : height, S.renderer.getPixelRatio?.() || 1);
      if (!probe || probe.ratio < 0) {
        // Unreadable or empty slot (e.g. a frame before the avatar shows): bounded retry.
        if (++calibPasses <= 2) calibFrames = 4;
        return;
      }
      const err = probe.ratio - fr.headroomRatio;
      fr.qa = { ...(fr.qa || {}), pixelHeadroomPct: Number((probe.ratio * 100).toFixed(2)), calibPasses };
      if (fr.fixedLaptopProjection && fr.limitedBy === "height" &&
          probe.ratio >= C.vrmStudio.HEADROOM_MIN && probe.ratio <= C.vrmStudio.HEADROOM_MAX) return;
      if (Math.abs(err) < 0.006 || calibPasses >= 2) return;
      // Clamp so a mis-read can never throw the avatar out of frame.
      const dy = C.clamp(err, -0.06, 0.08) * fr.frameHeight;
      if (fr.keyboardCrop) {
        fr.silhouetteTopY -= dy;
        // Out-of-band geometry gets the same calibrated framing fallback as
        // models whose avatar scale hit a safety bound.
        if (fr.limitedBy === "height") fr.fixedLaptopProjection = false;
        const solved = C.vrmStudio.solveBustFraming({ ...fr, topY: fr.silhouetteTopY, aspect: S.camera.aspect });
        setBustCamera(solved, fr.centerX, fr.headZ);
        fr.targetY = solved.targetY;
        fr.frameHeight = solved.frameHeight;
        fr.cameraZ = fr.headZ + solved.dist;
        fr.limitedBy = solved.limitedBy;
      } else {
        S.camera.position.y -= dy;
        fr.targetY -= dy;
      }
      S.camera.updateMatrixWorld?.(true);
      calibPasses++;
      calibFrames = 2;
      S.coLead?.layoutProp(fr, S.camera);
      S.vp.markLaptopBoundsDirty();
    }

    function maybeCalibrateHeadroom(R, bounds) {
      if (calibFrames > 0 && S.vp.getRenderMode() === "docked" && --calibFrames === 0) {
        calibrateHeadroom(R, bounds);
        // Finish the reference framing before seating the avatar so the
        // existing camera and laptop projection survive alpha calibration.
        if (calibFrames === 0 && cameraFraming.keyboardCrop) {
          setBustSink(C.vrmCoLeadProps.solveBustSink(cameraFraming));
          if (avatarSinkY > 0) {
            S.coLead?.layoutProp(cameraFraming, S.camera);
            if (S.badge?.fitDockedClearance) {
              S.badge.fitDockedClearance(S.camera, S.coLead?.getCoLeadState().laptopTopViewportPct);
            }
          }
        }
      }
    }

    async function parseVrmBuffer(buffer) {
      if (S.disposed || !S.runtime || !S.scene) return;
      const { GLTFLoader, VRMLoaderPlugin, VRMAnimationLoaderPlugin, VRMUtils, THREE } = S.runtime;
      const loader = new GLTFLoader();
      loader.register(parser => new VRMLoaderPlugin(parser));
      loader.register(parser => new VRMAnimationLoaderPlugin(parser));
      const gltf = await loader.parseAsync(buffer.slice(0), "");
      if (S.disposed || !S.scene) return;
      const loaded = gltf.userData?.vrm;
      if (!loaded) throw new Error("Asset does not contain a valid VRM payload");

      VRMUtils.removeUnnecessaryVertices(gltf.scene);
      VRMUtils.combineSkeletons(gltf.scene);
      VRMUtils.rotateVRM0(loaded);

      deps.disposeVrmOnly();
      loaded.scene.traverse(obj => { obj.frustumCulled = false; });
      materialStats = normalizeDockedVrmMaterials(THREE, loaded.scene, S.renderer);
      vrmBasePos = { x: loaded.scene.position?.x || 0, y: loaded.scene.position?.y || 0, z: loaded.scene.position?.z || 0 };
      vrmBaseRot = { x: loaded.scene.rotation?.x || 0, y: loaded.scene.rotation?.y || 0, z: loaded.scene.rotation?.z || 0 };
      S.scene.add(loaded.scene);
      S.vrm = loaded;
      isVrm0 = String(loaded.meta?.metaVersion ?? "") === "0";
      fingerBoneCount = POSE_BONES.slice(BASE_BONES.length).filter(n => loaded.humanoid?.getNormalizedBoneNode(n)).length;
      if (loaded.lookAt && S.lookTarget) loaded.lookAt.target = S.lookTarget;
      mixer = new THREE.AnimationMixer(loaded.scene);

      S.exprCtrl.attach(loaded);
      S.exprCtrl.setState(S.activeExpression);
      // Lower the arms and update the skinned mesh before measuring the slot.
      applyImmediateStandPose(loaded, isVrm0);
      bustAnchors = C.vrmStudio.normalizeAvatar?.(THREE, loaded, S.renderer);
      if (S.coLead && C.vrmCoLeadProps && typeof THREE.Quaternion === "function") keyboardReach = createKeyboardReach(THREE, loaded.humanoid);
      if (C.vrmIk) armChains = { left: C.vrmIk.measureArmChain(loaded, "left", THREE), right: C.vrmIk.measureArmChain(loaded, "right", THREE) };
      autoFrameBust(loaded);
      // One-time head crown anchor for the above-head pill/quip (O(1) per frame).
      try { S.headCrown = computeHeadCrown(THREE, loaded, cameraFraming.bustSpan); } catch (_) { S.headCrown = null; }
      // One-time CI lapel pin surface fit; bone-parented, zero per-frame cost.
      S.badge?.attach(loaded);
      S.studio?.attachPropEnvironment(S.badge?.getPropObjects());
      S.vp.invalidateBounds();
      deps.setOverlay("");
      deps.renderTick(0.016, S.gaze, null, S.activeBeatMeta);
      S.options.onReady?.();
    }

    async function ensureVrmaClip(key, clipFile) {
      const fromClip = !!clipFile;
      const cacheKey = fromClip ? ("clip:" + clipFile) : key;
      if (!S.vrm || !S.runtime || (!fromClip && (!S.pack?.animations || !Object.hasOwn(S.pack.animations, key)))) return null;
      if (vrmaClips.has(cacheKey)) return vrmaClips.get(cacheKey);
      if (vrmaLoading.has(cacheKey) || vrmaFailed.has(cacheKey)) return null;
      vrmaLoading.add(cacheKey);
      try {
        const fetched = fromClip
          ? await C.fetchPackClip(S.pack, clipFile, S.loadCancel.signal)
          : await C.fetchPackAsset(S.pack, S.pack.animations[key], S.loadCancel.signal);
        if (S.disposed || !S.vrm || !S.runtime) return null;
        const { GLTFLoader, VRMAnimationLoaderPlugin, createVRMAnimationClip } = S.runtime;
        const loader = new GLTFLoader();
        loader.register(parser => new VRMAnimationLoaderPlugin(parser));
        const gltf = await loader.parseAsync(fetched.buffer.slice(0), "");
        if (S.disposed || !S.vrm || !S.runtime) return null;
        const anims = gltf.userData?.vrmAnimations;
        if (anims && anims.length) {
          const clip = createVRMAnimationClip(anims[0], S.vrm);
          vrmaClips.set(cacheKey, clip);
          return clip;
        }
        vrmaFailed.add(cacheKey);
      } catch (_) {
        if (!S.disposed && !S.loadCancel.signal.aborted) vrmaFailed.add(cacheKey);
      } finally {
        vrmaLoading.delete(cacheKey);
      }
      return null;
    }

    function resetExtraVrmaBones() {
      if (!S.vrm?.humanoid) return;
      for (const boneName of EXTRA_VRMA_BONES) {
        const node = S.vrm.humanoid.getNormalizedBoneNode(boneName);
        if (node) node.rotation.set(0, 0, 0, "XYZ");
      }
    }

    function syncBoneCacheFromRig() {
      if (!S.vrm) return;
      for (const boneName of POSE_BONES) {
        const node = S.vrm.humanoid?.getNormalizedBoneNode(boneName);
        if (node) boneRotations.set(boneName, [node.rotation.x, node.rotation.y, node.rotation.z]);
      }
    }

    function syncVrma(key, clipEntry, isSentinel) {
      if (!mixer || !S.vrm) return;
      const clipFile = clipEntry && clipEntry.source !== "animations" ? (clipEntry.file || "") : "";
      const cacheKey = clipFile ? ("clip:" + clipFile) : key;
      const wanted = key && !vrmaFailed.has(cacheKey) && (clipFile || (S.pack?.animations && Object.hasOwn(S.pack.animations, key))) ? key : "";
      const wantedCache = wanted ? cacheKey : "";
      if (wanted !== wantedVrmaKey || wantedCache !== wantedVrmaCacheKey) {
        vrmaSyncGen++;
        wantedVrmaKey = wanted;
        wantedVrmaCacheKey = wantedCache;
      }
      if (!wanted) {
        if (activeVrmaAction) {
          syncBoneCacheFromRig();
          activeVrmaAction.fadeOut(0.18);
          activeVrmaAction.stop();
          activeVrmaAction = null;
          activeVrmaKey = "";
          activeVrmaIsSentinel = false;
          activeVrmaClip = null;
          activeVrmaLoop = true;
          activeVrmaCacheKey = "";
          resetExtraVrmaBones();
        }
        return;
      }
      const isOneShot = !!(clipEntry && clipEntry.loop === false);
      if (wanted === activeVrmaKey && activeVrmaAction && activeVrmaCacheKey === cacheKey && activeVrmaLoop === !isOneShot) return;
      const clip = vrmaClips.get(cacheKey);
      if (!clip) {
        const gen = vrmaSyncGen;
        ensureVrmaClip(wanted, clipFile).then(loaded => {
          if (loaded && !S.disposed && gen === vrmaSyncGen && wantedVrmaKey === wanted && wantedVrmaCacheKey === cacheKey) {
            syncVrma(wanted, clipEntry, isSentinel);
          }
        });
        return;
      }
      const nextAction = mixer.clipAction(clip);
      nextAction.reset();
      if (isOneShot) {
        if (S.runtime?.THREE?.LoopOnce !== undefined && typeof nextAction.setLoop === "function") {
          nextAction.setLoop(S.runtime.THREE.LoopOnce, 1);
        }
        nextAction.clampWhenFinished = true;
      } else {
        if (S.runtime?.THREE?.LoopRepeat !== undefined && typeof nextAction.setLoop === "function") {
          nextAction.setLoop(S.runtime.THREE.LoopRepeat, Infinity);
        }
        nextAction.clampWhenFinished = false;
      }
      nextAction.fadeIn(0.18);
      nextAction.play();
      if (activeVrmaAction && activeVrmaAction !== nextAction) {
        activeVrmaAction.crossFadeTo(nextAction, 0.18, false);
      }
      activeVrmaAction = nextAction;
      activeVrmaKey = wanted;
      activeVrmaIsSentinel = !!isSentinel;
      activeVrmaClip = clip;
      activeVrmaLoop = !isOneShot;
      activeVrmaCacheKey = cacheKey;
    }

    function isVrmaOneShotActive() {
      if (!activeVrmaAction || activeVrmaIsSentinel) return false;
      if (!activeVrmaLoop) {
        if (typeof activeVrmaAction.isRunning === "function" && !activeVrmaAction.isRunning()) return false;
        const dur = activeVrmaAction.getClip?.()?.duration ?? activeVrmaClip?.duration;
        if (Number.isFinite(dur) && dur > 0 && Number.isFinite(activeVrmaAction.time) && activeVrmaAction.time >= dur - 1e-4) return false;
      }
      return true;
    }

    function setBoneEuler(boneName, rx, ry, rz) {
      const node = S.vrm?.humanoid?.getNormalizedBoneNode(boneName);
      if (!node) return;
      const [cx, cy, cz] = conjugateVrm0Euler(rx, ry, rz, isVrm0);
      boneRotations.set(boneName, [cx, cy, cz]);
      node.rotation.set(cx, cy, cz, "XYZ");
    }

    function updatePoseAndLook(dt, currentGaze, physics, extra) {
      if (!S.vrm || !S.runtime) return null;
      const { THREE } = S.runtime;
      S.elapsed += dt;

      if (S.coLead) {
        const domRid = deps.readDocRid();
        if (domRid) {
          const curRid = S.coLead.getCoLeadState().activeSessionId;
          if (!curRid) S.coLead.syncInitialSession(domRid);
          else if (domRid !== curRid) S.coLead.onSessionSwitch(domRid, { source: "shell-rid" });
        }
      }

      const gx = C.clamp(Number.isFinite(currentGaze?.x) ? currentGaze.x : S.gaze.x, -1, 1);
      const gy = C.clamp(Number.isFinite(currentGaze?.y) ? currentGaze.y : S.gaze.y, -1, 1);

      let coState = null;
      let clipEyeOverride = null;
      let headPitchCue = 0;
      if (S.activeExpression === "idle_doze") headPitchCue = 0.12 + Math.sin(S.elapsed * 0.85) * 0.04;
      else if (S.activeExpression === "cry") headPitchCue = 0.11;
      else if (S.activeExpression === "half_lid" || S.activeExpression === "oo") headPitchCue = -0.03;
      else if (S.activeExpression === "focused") headPitchCue = 0.02;

      if (S.coLead) {
        const domHover = !!(S.container?.closest?.(".ws-companion")?.dataset?.hover === "1");
        coState = S.coLead.step({
          dt, elapsed: S.elapsed, expression: S.activeExpression, rawPose: S.rawPose, rawGesture: S.rawGesture,
          scenarioId: extra?.playing?.entry?.id || "", beat: extra?.beat || null,
          gazeX: gx, gazeY: gy, headPitchCue, hover: domHover, modalDim: !!extra?.modalDim,
          sessionInactive: extra?.sessionInactive === true, urgent: !!extra?.urgent, speaking: !!extra?.speaking
        });
        const br = coState?.breakout;
        if (br) S.vp.applyBreakoutTransition(br);
      }
      activeSentinelKey = coState?.activeSentinel || "";
      const clipSync = S.clipRt ? S.clipRt.sync(S.activeGesture, activeSentinelKey, durs => S.coLead?.setSentinelDurations?.(durs), S.clipTriggerSeq) : null;
      const legacyVrmaKey = !clipSync?.vrmaEntry && !clipSync?.clipEntry
        ? ((S.activeGesture && S.pack?.animations && Object.hasOwn(S.pack.animations, S.activeGesture))
            ? S.activeGesture
            : (S.activePose && S.pack?.animations && Object.hasOwn(S.pack.animations, S.activePose)) ? S.activePose : "")
        : "";
      if (clipSync?.vrmaEntry) syncVrma(clipSync.vrmaEntry.key, clipSync.vrmaEntry, clipSync.isSentinel);
      else if (legacyVrmaKey || activeVrmaAction) syncVrma(legacyVrmaKey, null, false);

      if (activeVrmaAction && mixer) {
        S.exprCtrl.setCoLeadOverlay(null);
        S.exprCtrl.setClipTargets(null);
        mixer.update(dt);
        syncBoneCacheFromRig();
      } else {
        let targets;
        if (coState) {
          S.exprCtrl.setCoLeadOverlay(coState.exprOverlay);
          targets = coState.boneTargets;
        } else {
          S.exprCtrl.setCoLeadOverlay(null);
          const gazeScale = S.activeExpression === "idle_doze" ? 0.15 : 1.0;
          const headFollowAlpha = 1 - Math.exp(-5.2 * dt);
          smoothedHead.yaw += (gx * 12 * DEG * gazeScale - smoothedHead.yaw) * headFollowAlpha;
          smoothedHead.pitch += (gy * 8 * DEG * gazeScale - smoothedHead.pitch) * headFollowAlpha;
          targets = computeStandTargets(S.elapsed, headPitchCue, smoothedHead.yaw, smoothedHead.pitch, S.activeExpression === "focused" ? 0.45 : 1);
        }
        const steppedClip = S.clipRt ? S.clipRt.step(dt) : null;
        if (steppedClip && C.vrmClip?.applySampleToTargets) {
          const headNode = S.vrm.humanoid?.getNormalizedBoneNode("head");
          const hp = S.headPosVec || (S.headPosVec = new THREE.Vector3(0, cameraFraming.headY, 0));
          if (headNode) headNode.getWorldPosition(hp); else hp.set(0, cameraFraming.headY, 0);
          const applied = C.vrmClip.applySampleToTargets(steppedClip.sample, targets, steppedClip.weight, {
            vrm: S.vrm, THREE, camera: S.camera, chains: armChains, headPos: [hp.x, hp.y, hp.z],
            getPropAnchorWorld: (pid, anc) => S.coLead?.getPropAnchorWorld?.(THREE, pid, anc)
          });
          S.exprCtrl.setClipTargets(applied?.expressionTargets || null);
          if (applied && (applied.eyeYaw !== null || applied.eyePitch !== null)) clipEyeOverride = applied;
        } else {
          S.exprCtrl.setClipTargets(null);
        }

        const lerpAlpha = 1 - Math.exp(-8.5 * dt);
        // Inline VRM 0.x conjugation ([-x, y, -z]) so the 45-bone loop allocates nothing.
        const conjSign = isVrm0 ? -1 : 1;
        for (const boneName of POSE_BONES) {
          const node = S.vrm.humanoid?.getNormalizedBoneNode(boneName);
          if (!node) continue;
          const rawTarget = targets[boneName] || ZERO_EULER;
          const tx = conjSign * (Number.isFinite(rawTarget[0]) ? rawTarget[0] : 0);
          const ty = Number.isFinite(rawTarget[1]) ? rawTarget[1] : 0;
          const tz = conjSign * (Number.isFinite(rawTarget[2]) ? rawTarget[2] : 0);
          let cur = boneRotations.get(boneName);
          if (!cur) {
            cur = [tx, ty, tz];
            boneRotations.set(boneName, cur);
          } else {
            cur[0] += (tx - cur[0]) * lerpAlpha;
            cur[1] += (ty - cur[1]) * lerpAlpha;
            cur[2] += (tz - cur[2]) * lerpAlpha;
          }
          node.rotation.set(cur[0], cur[1], cur[2], "XYZ");
        }
        if (avatarSinkY > 0 && coState?.keyboardW > 0.002 && !steppedClip) {
          keyboardReach?.(S.coLead, avatarSinkY, coState.keyboardW);
        }
        // Rail-alert peek: pin both hands on the keys while the spine leans.
        const br = coState?.breakout;
        const deskLockW = br?.reason === "rail-alert" && !steppedClip && !coState.swapActive && !coState.dizzyActive &&
          coState.phoneHoldW < 0.01 ? (br.env || 0) * C.clamp(coState.keyboardW, 0, 1) : 0;
        if (deskLockW > 0.002) {
          deskArmLock ||= createDeskArmLock(THREE, S.vrm.humanoid);
          deskArmLock.apply(deskLockW);
        } else {
          deskArmLock?.reset();
        }
        // Phone-typing right arm: world-space quaternion IK over the FK pose.
        S.coLead?.applyArmIK?.(S.vrm, THREE, dt);

        // Clean gesture extension seam: invokes a registered gesture handler when present.
        const gestureHandler = S.activeGesture ? vrmGestures.get(S.activeGesture) : null;
        if (gestureHandler) {
          const ctx = {
            vrm: S.vrm,
            THREE,
            isVrm0,
            dt,
            elapsed: S.elapsed,
            progress: Number.isFinite(extra?.progress) ? extra.progress : 0,
            expression: S.activeExpression,
            physics,
            extra,
            setBoneEuler
          };
          if (typeof gestureHandler === "function") gestureHandler(ctx);
          else gestureHandler.update(ctx);
        }
      }

      // Clamped LookAt eye tracking wired to Co-Lead gaze choreography or normalized gaze.{x, y}.
      if (S.vrm.lookAt && S.lookTarget) {
        const headNode = S.vrm.humanoid?.getNormalizedBoneNode("head");
        const headPos = S.headPosVec || (S.headPosVec = new THREE.Vector3());
        headPos.set(0, cameraFraming.headY, 0);
        if (headNode) headNode.getWorldPosition(headPos);
        const targetYaw = clipEyeOverride?.eyeYaw ?? (coState ? coState.eyeYaw : gx * 26 * DEG);
        const targetPitch = clipEyeOverride?.eyePitch ?? (coState ? coState.eyePitch : -gy * 16 * DEG);
        const la = 1 - Math.exp(-9.0 * dt);
        smoothedLook.yaw += (targetYaw - smoothedLook.yaw) * la;
        smoothedLook.pitch += (targetPitch - smoothedLook.pitch) * la;
        const dist = 1.6;
        S.lookTarget.position.set(
          headPos.x + Math.sin(smoothedLook.yaw) * dist,
          headPos.y + Math.sin(smoothedLook.pitch) * dist,
          headPos.z + Math.cos(smoothedLook.yaw) * Math.cos(smoothedLook.pitch) * dist
        );
      }
      return coState;
    }

    function aimAtPhone(weight) {
      if (!S.vrm.lookAt || !S.lookTarget || !C.vrmPhoneTap?.createPhoneGaze) return false;
      phoneGaze ||= C.vrmPhoneTap.createPhoneGaze(S.runtime.THREE);
      return phoneGaze.apply(S.vrm, S.coLead.getPhoneScreenWorld, S.lookTarget, weight, S.elapsed);
    }

    return {
      disposeVrmState,
      applyImmediateStandPose,
      autoFrameBust,
      calibrateHeadroom,
      maybeCalibrateHeadroom,
      parseVrmBuffer,
      ensureVrmaClip,
      resetExtraVrmaBones,
      syncVrma,
      isVrmaOneShotActive,
      syncBoneCacheFromRig,
      setBoneEuler,
      updatePoseAndLook, aimAtPhone,
      convergePhoneEyes: weight => phoneGaze?.convergeEyes(S.vrm, S.lookTarget, weight),
      getCameraFraming: () => cameraFraming,
      getBaseTransform: () => ({ pos: vrmBasePos, rot: vrmBaseRot }),
      getDebugFields: () => ({
        isVrm0,
        activeVrmaKey,
        activeSentinel: activeSentinelKey,
        framing: { ...cameraFraming },
        fingerBoneCount,
        deskArmLock: deskArmLock ? { ...deskArmLock.stats } : null,
        headroomCalibPending: calibFrames > 0,
        materialStats: materialStats ? { ...materialStats } : null,
        headCrown: S.headCrown ? { local: S.headCrown.local.toArray(), source: S.headCrown.source, samples: S.headCrown.samples } : null
      })
    };
  }

  C.vrmAvatar = {
    create,
    createDeskArmLock,
    BASE_BONES,
    POSE_BONES,
    EXTRA_VRMA_BONES,
    ZERO_EULER,
    computeStandTargets,
    computeHeadCrown,
    normalizeDockedVrmMaterials
  };
})(window.WsCompanion);
