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

  function followEyeAngles(state, yaw, pitch, dt, native, reflex, forced) {
    const alpha = 1 - Math.exp(-9 * dt);
    const nativeYaw = native?.saccadeYaw || 0, nativePitch = native?.saccadePitch || 0;
    const micro = forced || native;
    state.yaw += (yaw - nativeYaw - state.yaw) * alpha;
    state.pitch += (pitch - nativePitch - state.pitch) * alpha;
    state.microYaw += ((micro?.saccadeYaw || 0) - state.microYaw) * alpha;
    state.microPitch += ((micro?.saccadePitch || 0) - state.microPitch) * alpha;
    return reflex === "off" ? [state.yaw, state.pitch] :
      [state.yaw + state.microYaw, state.pitch + state.microPitch];
  }

  function create(deps) {
    const S = deps.state;
    let isVrm0 = false, fingerBoneCount = 0, calibFrames = 0, calibPasses = 0;
    let mixer = null, activeVrmaAction = null, activeVrmaKey = "";
    const vrmaClips = new Map(), vrmaLoading = new Set(), vrmaFailed = new Set();
    let armChains = null, activeSentinelKey = "", activeVrmaIsSentinel = false, activeVrmaClip = null, activeVrmaLoop = true, activeVrmaCacheKey = "";
    let vrmaSyncGen = 0, wantedVrmaKey = "", wantedVrmaCacheKey = "";
    let vrmBasePos = { x: 0, y: 0, z: 0 }, vrmBaseRot = { x: 0, y: 0, z: 0 };
    const smoothedLook = { yaw: 0, pitch: 0, microYaw: 0, microPitch: 0 }, smoothedHead = { yaw: 0, pitch: 0 };
    let forcedEyes, poseOwnership;
    const boneRotations = new Map();
    let clipFollowQ, clipFollowEuler, clipFollowCur;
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
      if (!C.vrmStudio.calibrateBustHeadroom(fr, S.camera, probe, calibPasses)) return;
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
      if (S.coLead && C.vrmCoLeadProps && typeof THREE.Quaternion === "function") keyboardReach = C.vrmDeskMotion?.createKeyboardReach(THREE, loaded.humanoid);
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
          S.clipRt?.suspend?.(false);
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
      S.clipRt?.suspend?.(true, wanted);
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

    function followPose(targets, dt, rotations) {
      const alpha = 1 - Math.exp(-8.5 * dt);
      const sign = isVrm0 && !rotations ? -1 : 1;
      for (const boneName of rotations ? rotations.keys() : POSE_BONES) {
        const node = S.vrm.humanoid?.getNormalizedBoneNode(boneName);
        if (!node) continue;
        let rawTarget = targets?.[boneName] || ZERO_EULER;
        if (rotations) {
          // Mixer output is damped as a shortest-arc quaternion: component-wise Euler damping
          // flips the long way when the extracted XYZ angles cross a +-90deg Y gimbal boundary.
          const THREE = S.runtime.THREE;
          clipFollowQ ||= new THREE.Quaternion();
          clipFollowEuler ||= new THREE.Euler();
          clipFollowCur ||= new THREE.Quaternion();
          const tq = clipFollowQ.fromArray(rotations.get(boneName));
          if (![tq.x, tq.y, tq.z, tq.w].every(Number.isFinite) || tq.lengthSq() < 1e-12) tq.set(0, 0, 0, 1);
          tq.normalize();
          const prev = boneRotations.get(boneName);
          if (prev && prev.every(Number.isFinite)) {
            clipFollowEuler.set(prev[0], prev[1], prev[2], "XYZ");
            clipFollowCur.setFromEuler(clipFollowEuler);
            if (clipFollowCur.dot(tq) < 0) tq.set(-tq.x, -tq.y, -tq.z, -tq.w);
            clipFollowCur.slerp(tq, alpha).normalize();
          } else clipFollowCur.copy(tq);
          clipFollowEuler.setFromQuaternion(clipFollowCur, "XYZ");
          boneRotations.set(boneName, [clipFollowEuler.x, clipFollowEuler.y, clipFollowEuler.z]);
          node.quaternion.copy(clipFollowCur);
          continue;
        }
        const tx = sign * (Number.isFinite(rawTarget[0]) ? rawTarget[0] : 0);
        const ty = Number.isFinite(rawTarget[1]) ? rawTarget[1] : 0;
        const tz = sign * (Number.isFinite(rawTarget[2]) ? rawTarget[2] : 0);
        let cur = boneRotations.get(boneName);
        if (!cur) {
          cur = [tx, ty, tz];
          boneRotations.set(boneName, cur);
        } else {
          cur[0] += (tx - cur[0]) * alpha;
          cur[1] += (ty - cur[1]) * alpha;
          cur[2] += (tz - cur[2]) * alpha;
        }
        node.rotation.set(cur[0], cur[1], cur[2], "XYZ");
      }
    }

    function updatePoseAndLook(dt, currentGaze, physics, extra) {
      if (!S.vrm || !S.runtime) return null;
      const { THREE } = S.runtime;
      S.elapsed += dt;
      S.clipBase = null;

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

      const directedBeat = extra?.playing?.entry?.priority === 62 ? extra.playing.beat : null;
      const scriptOwnsBase = !!S.mixerState && !directedBeat && S.mixerState.base !== undefined;
      const scriptOwnsExpr = !!(S.mixerState && !directedBeat && S.mixerState.expression);
      const scriptOwnsGaze = !!(S.mixerState && !directedBeat && S.mixerState.gaze);
      S.scriptOwnsGaze = scriptOwnsGaze;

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
      activeSentinelKey = scriptOwnsBase ? "" : (coState?.activeSentinel || "");
      const allowLegacyVrma = !scriptOwnsBase;
      const hasAnimation = key => key && Object.hasOwn(S.pack?.animations || {}, key);
      const poseAnimation = allowLegacyVrma && hasAnimation(S.activePose) ? S.activePose : "";
      const gestureAnimation = allowLegacyVrma && hasAnimation(S.activeGesture) ? S.activeGesture : "";
      const clipSync = S.clipRt?.sync(S.activeGesture, activeSentinelKey, durs => S.coLead?.setSentinelDurations?.(durs),
        S.clipTriggerSeq, !!(poseAnimation || gestureAnimation), directedBeat ? { directedBeat } : undefined);
      const legacyVrmaKey = clipSync?.vrmaEntry || clipSync?.clipEntry ? "" :
        gestureAnimation || poseAnimation;
      if (clipSync?.vrmaEntry) syncVrma(clipSync.vrmaEntry.key, clipSync.vrmaEntry, clipSync.isSentinel);
      else if (legacyVrmaKey || activeVrmaAction) syncVrma(legacyVrmaKey, null, false);
      if (activeVrmaAction) S.clipRt?.suspend?.(true, activeVrmaKey || "vrma");
      else if (!wantedVrmaKey) S.clipRt?.suspend?.(false);

      if (activeVrmaAction && mixer) {
        S.exprCtrl.setCoLeadOverlay(null);
        S.exprCtrl.setClipTargets(null);
        mixer.update(dt);
        syncBoneCacheFromRig();
      } else {
        let targets;
        if (coState) {
          S.exprCtrl.setCoLeadOverlay(scriptOwnsExpr ? null : coState.exprOverlay);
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

        const afterPose = pose => {
          poseOwnership ||= S.clipRt?.mixerEngine?.()?.createPoseOwnership?.(setBoneEuler);
          poseOwnership?.update(pose);
          const leftOwned = poseOwnership?.left || false, rightOwned = poseOwnership?.right || false;
          const deskAvailable = !steppedClip && !pose?.full && !(leftOwned && rightOwned);
          const allowArm = poseOwnership?.allowArm;
          if (avatarSinkY > 0 && coState?.keyboardW > 0.002 && deskAvailable) {
            keyboardReach?.apply(S.coLead, avatarSinkY, coState.keyboardW, allowArm);
          }
          // Rail-alert peek: pin both hands on the keys while the spine leans.
          const br = coState?.breakout;
          const deskLockW = br?.reason === "rail-alert" && deskAvailable && !coState.swapActive && !coState.dizzyActive &&
            coState.phoneHoldW < 0.01 ? (br.env || 0) * C.clamp(coState.keyboardW, 0, 1) : 0;
          if (deskLockW > 0.002) {
            deskArmLock ||= C.vrmDeskMotion?.createDeskArmLock(THREE, S.vrm.humanoid);
            deskArmLock?.apply(deskLockW, allowArm);
          } else {
            deskArmLock?.reset();
          }
          // Phone-typing right arm: world-space quaternion IK over the FK pose.
          if (!rightOwned) S.coLead?.applyArmIK?.(S.vrm, THREE, dt);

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
              setBoneEuler: poseOwnership?.setBoneEuler || setBoneEuler
            };
            if (typeof gestureHandler === "function") gestureHandler(ctx);
            else gestureHandler.update(ctx);
          }
        };
        if (S.clipRt?.mixerEngine?.() && C.createClipRig) {
          S.clipBase = {
            targets, afterPose,
            follow: bones => followPose(null, dt, bones),
            fallback() { followPose(targets, dt); afterPose(); }
          };
        } else {
          followPose(targets, dt);
          afterPose();
        }
      }

      // Clamped LookAt eye tracking wired to Co-Lead gaze choreography or normalized gaze.{x, y}.
      if (S.vrm.lookAt && S.lookTarget) {
        const headNode = S.vrm.humanoid?.getNormalizedBoneNode("head");
        const headPos = S.headPosVec || (S.headPosVec = new THREE.Vector3());
        headPos.set(0, cameraFraming.headY, 0);
        if (headNode) headNode.getWorldPosition(headPos);
        const targetYaw = clipEyeOverride?.eyeYaw ?? (coState && !scriptOwnsGaze ? coState.eyeYaw : gx * 26 * DEG);
        const targetPitch = clipEyeOverride?.eyePitch ?? (coState && !scriptOwnsGaze ? coState.eyePitch : -gy * 16 * DEG);
        const baseEyes = reflex => {
          if (reflex === "on") forcedEyes ||= C.vrmMotion?.createEyeBehavior(1);
          else forcedEyes = undefined;
          const forced = forcedEyes?.step(dt, { allowBlink: false });
          const [yaw, pitch] = followEyeAngles(smoothedLook, targetYaw, targetPitch, dt,
            clipEyeOverride || scriptOwnsGaze ? undefined : coState?.eyeState, reflex, forced);
          if (headNode) headNode.getWorldPosition(headPos);
          const dist = 1.6;
          S.lookTarget.position.set(headPos.x + Math.sin(yaw) * dist, headPos.y + Math.sin(pitch) * dist,
            headPos.z + Math.cos(yaw) * Math.cos(pitch) * dist);
        };
        if (S.clipBase) S.clipBase.baseEyes = baseEyes;
        else baseEyes("auto");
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
      followPose, setVrm0: flag => { isVrm0 = !!flag; },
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

  // deepDispose frees GPU buffers but not CPU-side ImageBitmaps from GLTFLoader.
  // Close each unique bitmap once; disposal must never mask the caller's error.
  function disposeVrmScene(scene, VRMUtils) {
    if (!scene) return;
    const seen = new Set();
    const closeImage = tex => {
      if (!tex || typeof tex !== "object" || seen.has(tex)) return;
      seen.add(tex);
      try {
        const img = tex.image;
        if (img && typeof img.close === "function") img.close();
      } catch (_) { /* ignore */ }
    };
    try {
      scene.traverse?.(obj => {
        const mats = Array.isArray(obj.material) ? obj.material : [obj.material];
        for (const mat of mats) {
          if (!mat || typeof mat !== "object") continue;
          for (const key of Object.keys(mat)) {
            const v = mat[key];
            if (v && typeof v === "object" && v.isTexture) closeImage(v);
          }
        }
      });
    } catch (_) { /* ignore */ }
    try { VRMUtils?.deepDispose?.(scene); } catch (_) { /* ignore */ }
  }

  C.vrmAvatar = {
    create,
    disposeVrmScene,
    followEyeAngles,
    createDeskArmLock: (...args) => C.vrmDeskMotion.createDeskArmLock(...args),
    BASE_BONES,
    POSE_BONES,
    EXTRA_VRMA_BONES,
    ZERO_EULER,
    computeStandTargets,
    computeHeadCrown,
    normalizeDockedVrmMaterials: (...args) => C.vrmStudio.normalizeDockedVrmMaterials(...args)
  };
})(window.WsCompanion);
