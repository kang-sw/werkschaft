(function (C) {
  "use strict";

  // Standalone Control-Rig Studio VRM/VRMA, prop framing, pose, and clip
  // playback helpers. Loaded before dashboard-companion-rig-studio-stage.js,
  // which owns the Three.js scene, closure state, rAF loop, and gizmo wiring.

  const DEG = Math.PI / 180;
  const ZERO_EULER = Object.freeze([0, 0, 0]);

  function createPlayback(st) {
    function stopVrmaAction(clear = true) {
      if (st.activeVrmaAction) {
        try { st.activeVrmaAction.stop(); } catch (_) {}
        if (clear) st.activeVrmaAction = null;
      }
      if (clear) st.activeVrmaClip = null;
    }

    function disposeVrmOnly() {
      st.clipPreview?.dispose();
      st.clipPreview = null;
      st.vrmaLoadToken++;
      stopVrmaAction(true);
      if (st.mixer && st.vrm) { try { st.mixer.stopAllAction(); st.mixer.uncacheRoot(st.vrm.scene); } catch (_) {} }
      st.mixer = null;
      st.badge?.detach();
      if (st.vrm && st.scene) { try { st.scene.remove(st.vrm.scene); st.runtime?.VRMUtils?.deepDispose?.(st.vrm.scene); } catch (_) {} }
      st.vrm = null;
      st.onionRoot?.dispatchEvent({ type: "onion-reset" });
      st.exprAvailable.clear();
    }

    function collectExpressions(loaded, manifestExprMap) {
      st.exprAvailable.clear();
      for (const k of Object.keys(st.exprMap)) delete st.exprMap[k];
      if (manifestExprMap && typeof manifestExprMap === "object") Object.assign(st.exprMap, manifestExprMap);
      const mgr = loaded?.expressionManager;
      if (!mgr) return;
      for (const ex of mgr.expressions || []) if (ex?.expressionName) st.exprAvailable.add(ex.expressionName);
      if (mgr.presetExpressionMap) for (const k of Object.keys(mgr.presetExpressionMap)) st.exprAvailable.add(k);
      if (mgr.customExpressionMap) for (const k of Object.keys(mgr.customExpressionMap)) st.exprAvailable.add(k);
    }

    function computeBustFraming(loaded, remeasure = true) {
      const { THREE } = st.runtime;
      loaded.scene.updateMatrixWorld(true);
      if (remeasure || !st.bustAnchors) st.bustAnchors = C.vrmStudio.normalizeAvatar?.(THREE, loaded, st.renderer) || C.vrmStudio.measureBust(THREE, loaded);
      const anchors = st.bustAnchors;
      const fr = C.vrmStudio.solveBustFraming({ ...anchors, aspect: st.slotPx / 280, fov: st.BASE_FOV });
      st.framing = {
        ...anchors, targetY: fr.targetY, frameHeight: fr.frameHeight, headroomRatio: fr.headroomRatio,
        cameraZ: anchors.headZ + fr.dist, fov: fr.fov, limitedBy: fr.limitedBy, keyboardCrop: fr.keyboardCrop, silhouetteTopY: anchors.topY, avatarSinkY: 0
      };
      st.calibFrames = 6; st.calibPasses = 0;
      st.pip?.updateFraming(st.framing, st.slotPx);
      st.resetCamera(true);
    }

    function getHumanoidFramingPoints() {
      if (!st.vrm || !st.runtime) return {};
      st.vrm.scene.updateMatrixWorld(true);
      const points = {};
      for (const name of ["hips", "chest", "head", "leftHand", "rightHand"]) {
        const point = st.boneWorld(name);
        if (point) points[name] = point.slice();
      }
      const box = new st.runtime.THREE.Box3().setFromObject(st.vrm.scene);
      if (!box.isEmpty()) {
        points.min = [box.min.x, box.min.y, box.min.z];
        points.max = [box.max.x, box.max.y, box.max.z];
      }
      return points;
    }

    function layoutProps() {
      if (!st.props || !st.camera) return;
      const referenceCamera = st.pip?.getCamera?.() || st.camera;
      st.props.layoutProp(st.framing, referenceCamera, { accentHex: "#7aa2ff" });
      st.props.setCalibration(st.calibration);
      st.studioLighting?.attachPropEnvironment(st.props.getPropObjects());
      updatePropVisibility();
    }

    function enforceSelectorPropMask(objs) {
      if (!objs) return;
      const both = st.activePropId === "both";
      for (const o of objs) {
        // Clip-owned props keep clip-driven visibility (shown or explicitly
        // hidden) across every selector mode; the mask only governs
        // props no clip currently owns.
        if (o.userData?.wsClipOwned === true) continue;
        if (o.name === "ws-colead-laptop") o.visible = st.activePropId === "laptop" || both;
        else if (o.name === "ws-colead-phone") o.visible = st.activePropId === "smartphone" || both;
      }
    }

    function updatePropVisibility() {
      if (!st.props) return;
      const objs = st.props.getPropObjects();
      if (st.activePropId !== "none") {
        const both = st.activePropId === "both", held = st.activePropId === "smartphone" || both, lit = st.activePropId === "laptop" || both;
        const framing = st.framing;
        st.props.updateVisuals({
          dt: 1, accentHex: "#7aa2ff", immediateOffset: true,
          targetOffset: { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 },
          phoneTarget: held
            ? { x: framing.centerX - 0.14, y: framing.chestY + framing.bustSpan * 0.18, z: framing.headZ + 0.34, rx: -18 * DEG, ry: 22 * DEG, rz: 4 * DEG }
            : { x: 0.25, y: 0, z: 0, rx: -48 * DEG, ry: -12 * DEG, rz: -6 * DEG },
          targetPhoneGlow: held ? 0.28 : 0.1, targetBuzzRingAlpha: 0,
          targetGlow: lit ? 0.2 : 0.08, emblemTarget: lit ? 0.92 : 0.7
        });
      }
      enforceSelectorPropMask(objs);
      st.syncGizmoPositions();
      st.markActive();
    }

    async function loadVrm(modelUrl, manifestExprMap, packCalibration) {
      st.spawns?.reset();
      const token = ++st.vrmLoadToken;
      await st.init();
      if (st.disposed || token !== st.vrmLoadToken) return null;
      const resp = await fetch(modelUrl, { credentials: "same-origin" });
      if (!resp.ok) throw new Error("Failed to fetch VRM asset (" + resp.status + ")");
      const buf = await resp.arrayBuffer();
      if (st.disposed || token !== st.vrmLoadToken) return null;

      const { GLTFLoader, VRMLoaderPlugin, VRMAnimationLoaderPlugin, VRMUtils, THREE } = st.runtime;
      const loader = new GLTFLoader();
      loader.register(p => new VRMLoaderPlugin(p));
      loader.register(p => new VRMAnimationLoaderPlugin(p));
      const gltf = await loader.parseAsync(buf.slice(0), "");
      if (st.disposed || token !== st.vrmLoadToken) {
        try { VRMUtils?.deepDispose?.(gltf?.userData?.vrm?.scene || gltf?.scene); } catch (_) {}
        return null;
      }
      const loaded = gltf.userData?.vrm;
      if (!loaded) throw new Error("Invalid VRM payload");

      VRMUtils.removeUnnecessaryVertices(gltf.scene);
      VRMUtils.combineSkeletons(gltf.scene);
      VRMUtils.rotateVRM0(loaded);

      disposeVrmOnly();
      loaded.scene.traverse(o => { if (o && o.isSkinnedMesh) o.frustumCulled = false; });
      st.scene.add(loaded.scene);
      st.vrm = loaded;
      st.isVrm0 = String(loaded.meta?.metaVersion ?? "") === "0";
      if (loaded.lookAt && st.lookTarget) loaded.lookAt.target = st.lookTarget;
      st.mixer = new THREE.AnimationMixer(loaded.scene);
      collectExpressions(loaded, manifestExprMap);
      st.calibration = packCalibration && typeof packCalibration === "object" ? packCalibration : { props: {} };

      // Measure the same typing pose as the dashboard, then restore the edit pose.
      applyNeutralRestPose(C.vrmStudio.typingFramingTargets?.());
      computeBustFraming(loaded);
      applyNeutralRestPose();
      st.captureVrmRestPose();
      if (C.vrmIk) {
        st.armChains = {
          left: C.vrmIk.measureArmChain(loaded, "left", THREE),
          right: C.vrmIk.measureArmChain(loaded, "right", THREE)
        };
      }
      st.badge?.attach(loaded, st.calibration);
      st.studioLighting?.attachPropEnvironment(st.badge?.getPropObjects());
      if (st.currentSample) applyClipSample(st.currentSample, st.currentKeyframe);
      st.markActive();
      return {
        isVrm0: st.isVrm0,
        metaVersion: String(loaded.meta?.metaVersion ?? "1"),
        name: String(loaded.meta?.name ?? loaded.meta?.title ?? ""),
        bones: st.POSE_BONES.filter(name => loaded.humanoid?.getNormalizedBoneNode(name)).sort(),
        chains: st.armChains,
        expressions: Array.from(st.exprAvailable).sort()
      };
    }

    async function loadVrmaBuffer(arrayBuffer, loop) {
      if (!st.vrm || !st.runtime || !st.mixer) return null;
      const token = ++st.vrmaLoadToken;
      const curVrm = st.vrm, curMixer = st.mixer;
      const { GLTFLoader, VRMAnimationLoaderPlugin, createVRMAnimationClip, THREE } = st.runtime;
      const loader = new GLTFLoader();
      loader.register(p => new VRMAnimationLoaderPlugin(p));
      const gltf = await loader.parseAsync(arrayBuffer.slice(0), "");
      if (st.disposed || token !== st.vrmaLoadToken || st.vrm !== curVrm || st.mixer !== curMixer) return null;
      const anims = gltf.userData?.vrmAnimations;
      if (!anims || !anims.length) throw new Error("No VRMC_vrm_animation tracks in file");
      const clip = createVRMAnimationClip(anims[0], st.vrm);
      stopVrmaAction(false);
      clearClipPreview();
      st.activeVrmaClip = clip;
      st.activeVrmaLoop = loop !== false;
      st.activeVrmaAction = st.mixer.clipAction(clip);
      st.activeVrmaAction.reset();
      st.activeVrmaAction.setLoop?.(st.activeVrmaLoop ? THREE.LoopRepeat : THREE.LoopOnce, st.activeVrmaLoop ? Infinity : 1);
      st.activeVrmaAction.clampWhenFinished = !st.activeVrmaLoop;
      st.activeVrmaAction.paused = false;
      st.activeVrmaAction.play();
      st.mixer.update(0);
      st.vrm.update(0);
      st.playingKind = "vrma";
      st.syncGizmoAttachment();
      return { duration_s: Number((clip.duration || 1).toFixed(2)) };
    }

    function setVrmaLoop(loop) {
      st.activeVrmaLoop = !!loop;
      if (!st.activeVrmaAction || !st.runtime?.THREE) return;
      const { THREE } = st.runtime;
      st.activeVrmaAction.setLoop?.(st.activeVrmaLoop ? THREE.LoopRepeat : THREE.LoopOnce, st.activeVrmaLoop ? Infinity : 1);
      st.activeVrmaAction.clampWhenFinished = !st.activeVrmaLoop;
      if (st.activeVrmaLoop && st.activeVrmaAction.paused) {
        st.activeVrmaAction.paused = false;
        st.activeVrmaAction.play?.();
      }
      st.markActive();
    }

    function stopVrma() {
      st.vrmaLoadToken++;
      stopVrmaAction(true);
      st.playingKind = "clip";
      st.syncGizmoAttachment();
    }

    function applyPoseRotations(targets) {
      const conjSign = st.isVrm0 ? -1 : 1;
      for (let i = 0; i < st.POSE_BONES.length; i++) {
        const bone = st.POSE_BONES[i];
        const node = st.vrm.humanoid?.getNormalizedBoneNode(bone);
        if (!node) continue;
        const t = targets[bone] || ZERO_EULER;
        node.rotation.set(conjSign * t[0], t[1], conjSign * t[2], "XYZ");
      }
    }

    function applyNeutralRestPose(base = C.rigStudioPreview?.neutralTargets() || {}) {
      if (!st.vrm?.humanoid) return;
      applyPoseRotations(base);
      st.vrm.update(0);
      st.vrm.scene.updateMatrixWorld(true);
    }

    function updateRigContext() {
      const headNode = st.vrm?.humanoid?.getNormalizedBoneNode("head");
      if (headNode && st.scratchVec.head) {
        headNode.getWorldPosition(st.scratchVec.head);
        st.rigCtxHeadPos[0] = st.scratchVec.head.x; st.rigCtxHeadPos[1] = st.scratchVec.head.y; st.rigCtxHeadPos[2] = st.scratchVec.head.z;
      } else {
        st.rigCtxHeadPos[0] = st.framing.centerX; st.rigCtxHeadPos[1] = st.framing.headY; st.rigCtxHeadPos[2] = st.framing.headZ;
      }
      st.rigCtx.vrm = st.vrm; st.rigCtx.THREE = st.runtime?.THREE || null; st.rigCtx.camera = st.camera; st.rigCtx.chains = st.armChains;
      return st.rigCtx;
    }

    function applyClipV2(asset, total, dt = 0) {
      // Preview rigs capture their base when created. Recompiling a draft must
      // start from this VRM's rest snapshot, never the preceding draft's pose.
      if (asset !== st.authorAsset && st.vrm) {
        for (const [name, value] of st.restRotations) st.vrm.humanoid?.getNormalizedBoneNode(name)?.quaternion.fromArray(value);
        if (st.restHips) st.vrm.humanoid?.getNormalizedBoneNode("hips")?.position.fromArray(st.restHips);
        st.vrm.scene.updateMatrixWorld(true);
      }
      st.authorAsset = asset;
      st.currentSample = null;
      st.currentKeyframe = null;
      st.lastTethers.length = 0;
      if (st.clipEditable) { st.clipEditable = false; st.syncGizmoAttachment(false); }
      if (!st.vrm || !st.runtime || !asset) return;
      const hadPreview = !!st.clipPreview;
      if (!st.clipPreview) {
        st.clipPreview = C.rigStudioPreview?.createClip({
          vrm: st.vrm, THREE: st.runtime.THREE, scene: st.scene, camera: st.camera, lookTarget: st.lookTarget,
          getProps: () => st.props?.getPropObjects(),
          getPropRestWorld: (name, pos, quat) => st.props?.getPropRestWorld?.(name, pos, quat),
          phoneScale: () => st.props?.getPhoneScale?.(),
          propPoint: st.rigCtx.getPropAnchorWorld,
          framing: () => st.framing,
          expressionMap: st.exprMap, expressions: st.previewExpressions
        });
        if (st.clipPreview && st.liveRenderGuarded) st.clipPreview.setReplayIsolation?.(true);
      }
      if (!hadPreview && st.clipPreview) updatePropVisibility();
      st.clipPreview?.sample(asset, total, dt);
      if (!st.gizmoCtrl.isDragging()) st.gizmoCtrl.syncGizmoAttachment(false);
      // Preserve clip-owned transforms; enforce selector visibility mask.
      if (st.activePropId === "none") updatePropVisibility();
      else enforceSelectorPropMask(st.props?.getPropObjects());
      st.requestRender();
    }

    function clearClipPreview() {
      st.authorAsset = null;
      if (!st.clipPreview) return;
      st.clipPreview.dispose();
      st.clipPreview = null;
      updatePropVisibility();
    }

    function applyClipSample(sample, keyframe, editable) {
      clearClipPreview();
      st.currentSample = sample || null;
      st.currentKeyframe = keyframe || null;
      if (editable !== undefined && !!editable !== st.clipEditable) {
        st.clipEditable = !!editable;
        if (!st.gizmoCtrl.isDragging()) st.gizmoCtrl.syncGizmoAttachment(false);
      }
      if (!st.vrm || !st.runtime || !sample || st.playingKind === "vrma") return;
      // Seed the relaxed base into pooled poseTargets (no GC).
      const base = C.rigStudioPreview?.neutralTargets() || {};
      for (let i = 0; i < st.POSE_BONES.length; i++) {
        const bone = st.POSE_BONES[i];
        const src = base[bone] || ZERO_EULER;
        const dst = st.poseTargets[bone];
        dst[0] = src[0];
        dst[1] = src[1];
        dst[2] = src[2];
      }

      const ctx = updateRigContext();
      const res = C.vrmClip?.applySampleToTargets?.(sample, st.poseTargets, 1, ctx);
      applyPoseRotations(st.poseTargets);

      // Apply gaze / lookAt target.
      if (st.lookTarget) {
        const yaw = res && Number.isFinite(res.eyeYaw) ? res.eyeYaw : ((sample.head?.yaw_deg || 0) * DEG * 0.45);
        const pitch = res && Number.isFinite(res.eyePitch) ? -res.eyePitch : ((sample.head?.pitch_deg || 0) * DEG * 0.45);
        const dist = 1.4;
        st.lookTarget.position.set(
          ctx.headPos[0] + Math.sin(yaw) * dist,
          ctx.headPos[1] - Math.sin(pitch) * dist,
          ctx.headPos[2] + Math.cos(yaw) * dist
        );
      }

      st.previewExpressions?.(st.vrm, res?.expressionTargets || sample.expression || null);
      st.vrm.update(0);
      st.vrm.scene.updateMatrixWorld(true);

      // Target Attach tether endpoints (pooled).
      st.lastTethers.length = 0;
      if (sample.target_attach && C.vrmIk) {
        const handL = st.boneWorldInto("leftHand", st.scratchHandL);
        const handR = st.boneWorldInto("rightHand", st.scratchHandR);
        let tIdx = 0;
        for (const slot in sample.target_attach) {
          if (!Object.hasOwn(sample.target_attach, slot)) continue;
          const origin = (slot === "gaze" || slot === "head")
            ? ctx.headPos
            : (slot === "hand_l" ? handL : (slot === "hand_r" ? handR : null));
          if (!origin) continue;
          const resolved = C.vrmIk.resolveTargetAttach(sample.target_attach[slot], ctx);
          if (!resolved) continue;
          let entry = st.tetherPoolData[tIdx];
          if (!entry) {
            entry = { slot: "", space: "", from: [0, 0, 0], to: [0, 0, 0] };
            st.tetherPoolData[tIdx] = entry;
          }
          entry.slot = slot;
          entry.space = resolved.space;
          entry.from[0] = origin[0]; entry.from[1] = origin[1]; entry.from[2] = origin[2];
          entry.to[0] = resolved.x; entry.to[1] = resolved.y; entry.to[2] = resolved.z;
          st.lastTethers.push(entry);
          tIdx++;
        }
      }

      if (!st.gizmoCtrl.isDragging()) st.gizmoCtrl.syncGizmoPositions();
      st.requestRender();
    }

    return {
      stopVrmaAction,
      disposeVrmOnly,
      collectExpressions,
      computeBustFraming,
      getHumanoidFramingPoints,
      layoutProps,
      enforceSelectorPropMask,
      updatePropVisibility,
      loadVrm,
      loadVrmaBuffer,
      setVrmaLoop,
      stopVrma,
      applyPoseRotations,
      applyNeutralRestPose,
      updateRigContext,
      applyClipV2,
      clearClipPreview,
      applyClipSample
    };
  }

  Object.assign(C, { rigStudioStagePlayback: { createPlayback } });
})(window.WsCompanion);
