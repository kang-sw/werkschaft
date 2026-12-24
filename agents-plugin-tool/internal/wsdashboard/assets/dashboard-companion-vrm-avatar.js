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
  // Relaxed lowered-arm bust stand with gentle chest/spine/shoulder breathing.
  // Normalized VRM 1.0 axes (+X character-left, +Y up, +Z forward):
  //   leftUpperArm Z < 0 lowers arm naturally along the side;
  //   rightUpperArm Z > 0 lowers arm naturally along the side.
  function computeStandTargets(t, headGazeYaw, headGazePitch) {
    const breath = Math.sin(t * 1.45);
    const sway = Math.sin(t * 0.72);
    const neckPitch = headGazePitch * 0.35;
    const headPitch = headGazePitch * 0.65;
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

  function create(deps) {
    const S = deps.state;
    let isVrm0 = false, fingerBoneCount = 0, calibFrames = 0, calibPasses = 0;
    let mixer = null, activeVrmaAction = null, activeVrmaKey = "";
    const vrmaClips = new Map(), vrmaLoading = new Set(), vrmaFailed = new Set();
    let armChains = null, activeSentinelKey = "", activeVrmaIsSentinel = false, activeVrmaClip = null, activeVrmaLoop = true, activeVrmaCacheKey = "";
    let vrmaSyncGen = 0, wantedVrmaKey = "", wantedVrmaCacheKey = "";
    let vrmBasePos = { x: 0, y: 0, z: 0 }, vrmBaseRot = { x: 0, y: 0, z: 0 };
    const baseTransform = { get pos() { return vrmBasePos; }, get rot() { return vrmBaseRot; } };
    const smoothedHead = { yaw: 0, pitch: 0 };
    const eyeActuator = C.vrmActuators.createEyeActuator();
    let targetEyeYaw = 0, targetEyePitch = 0, eyesStepped = false;
    let worldGazeKey;
    let worldGazePropId = "", worldGazeAnchorId = "";
    let gazeWorld, gazeHead, gazeRestQ, directionalQ, directionalEuler;
    let dirWeight = 0, dirFromWeight = 0, dirGoalWeight = 0, dirTime = 0, dirDuration = 0.15;
    let dirX = 0, dirY = 0, dirFromX = 0, dirFromY = 0, dirGoalX = 0, dirGoalY = 0;
    let poseOwnership;
    const boneRotations = new Map();
    let clipFollowQ, clipFollowEuler;
    let phoneGaze = null;
    let avatarSinkY = 0, deskArmLock = null;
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
      deskArmLock = null;
      setBustSink(0);
      phoneGaze = null;
      worldGazeKey = undefined;
      worldGazePropId = worldGazeAnchorId = "";
      dirWeight = dirFromWeight = dirGoalWeight = dirTime = 0;
      dirX = dirY = dirFromX = dirFromY = dirGoalX = dirGoalY = 0;
      vrmaSyncGen++;
      wantedVrmaKey = "";
      wantedVrmaCacheKey = "";
      if (activeVrmaAction) {
        activeVrmaAction.stop();
        activeVrmaAction = null;
        activeVrmaKey = "";
        S.clipRt?.suspend?.(false);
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
      const targets = (S.props && C.vrmStudio?.typingFramingTargets?.()) || computeStandTargets(0, 0, 0);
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
      S.props?.layoutProp(cameraFraming, S.camera);
      S.studio?.attachPropEnvironment(S.props?.getPropObjects?.());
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
      S.vrm.springBoneManager?.reset?.();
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
      if (!C.vrmStudio.calibrateBustHeadroom(fr, S.camera, probe, calibPasses)) return;
      calibPasses++;
      calibFrames = 2;
      S.props?.layoutProp(fr, S.camera);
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
            S.props?.layoutProp(cameraFraming, S.camera);
            if (S.badge?.fitDockedClearance) {
              S.badge.fitDockedClearance(S.camera, S.props?.getCoLeadState().laptopTopViewportPct);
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
      // Same S.scene can host overlapping parses; a counter orders them.
      const sceneAtStart = S.scene;
      let seq = S.parseSeq = (S.parseSeq || 0) + 1;
      const isStale = () => S.disposed || S.contextLost || S.loadCancel.signal.aborted ||
        !S.scene || S.scene !== sceneAtStart || S.parseSeq !== seq;
      const gltf = await loader.parseAsync(buffer.slice(0), "");
      if (isStale()) {
        disposeVrmScene(gltf?.scene, VRMUtils);
        return;
      }
      const loaded = gltf.userData?.vrm;
      if (!loaded) {
        disposeVrmScene(gltf.scene, VRMUtils);
        throw new Error("Asset does not contain a valid VRM payload");
      }

      const jank = window.WsJank?.mode?.() !== "none" ? window.WsJank : null;
      jank?.crumb("vrm.parseDone", { generation: seq });
      const reduceStart = jank ? performance.now() : 0;
      const textureCount = await C.vrmTextures?.reduceVrmTextures(gltf.scene, { vrm: loaded, isStale });
      if (isStale()) { disposeVrmScene(gltf.scene, VRMUtils); return; }
      if (jank) jank.stage("vrm.reduceTextures", { count: textureCount, generation: seq }, reduceStart, performance.now() - reduceStart);
      VRMUtils.removeUnnecessaryVertices(gltf.scene);
      VRMUtils.combineSkeletons(gltf.scene);
      VRMUtils.rotateVRM0(loaded);

      deps.disposeVrmOnly();
      // Replacing the old rig invalidates its parses, then transfers ownership
      // to this candidate before the next asynchronous boundary.
      seq = S.parseSeq;
      loaded.scene.traverse(obj => { obj.frustumCulled = false; });
      materialStats = C.vrmStudio.normalizeDockedVrmMaterials(THREE, loaded.scene, S.renderer);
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
      if (C.vrmIk) armChains = { left: C.vrmIk.measureArmChain(loaded, "left", THREE), right: C.vrmIk.measureArmChain(loaded, "right", THREE) };
      autoFrameBust(loaded);
      // One-time head crown anchor for the above-head pill/quip (O(1) per frame).
      try { S.headCrown = computeHeadCrown(THREE, loaded, cameraFraming.bustSpan); } catch (_) { S.headCrown = null; }
      // One-time CI lapel pin surface fit; bone-parented, zero per-frame cost.
      S.badge?.attach(loaded);
      S.studio?.attachPropEnvironment(S.badge?.getPropObjects());
      S.vp.invalidateBounds();
      // Compile while detached: the animation loop cannot upload the new VRM
      // ahead of this yield, and stale parses never dispose a successor's rig.
      S.scene.remove(loaded.scene);
      S.vrm = null;
      const discardStale = () => {
        if (!isStale()) return false;
        disposeVrmScene(loaded.scene, VRMUtils);
        return true;
      };
      await new Promise(resolve => setTimeout(resolve, 0));
      if (discardStale()) return;
      const compileStart = jank ? performance.now() : 0;
      try {
        if (typeof S.renderer?.compileAsync === "function") {
          await S.renderer.compileAsync(loaded.scene, S.camera, S.scene);
          if (discardStale()) return;
        }
      } catch (_) {
        if (discardStale()) return;
        // Older drivers retain the ordinary first-draw compilation fallback.
      }
      if (jank) jank.stage("vrm.compileAsync", { generation: seq }, compileStart, performance.now() - compileStart);
      S.scene.add(loaded.scene);
      S.vrm = loaded;
      deps.setOverlay("");
      const drawStart = jank ? performance.now() : 0;
      deps.renderTick(0.016, S.gaze, null, S.activeBeatMeta);
      if (jank) jank.stage("vrm.firstDraw", { generation: seq }, drawStart, performance.now() - drawStart);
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

