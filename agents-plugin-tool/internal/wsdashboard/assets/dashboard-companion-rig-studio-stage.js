(function (C) {
  "use strict";

  // Standalone 3D Control-Rig Studio viewport stage over C.vrmStudio (bust
  // framing, studio lighting, prop PMREM), C.vrmCoLeadProps, C.vrmBadge (CI
  // lapel pin), C.vrmIk and C.vrmClip. Renders on demand: 1 frame per edit;
  // rAF only during playback, gizmo drag or camera orbit/damping.

  const DEG = Math.PI / 180;
  const BASE_FOV = 26;
  const SLOT_ASPECT = 240 / 280;
  const ZERO_EULER = Object.freeze([0, 0, 0]);
  const POSE_BONES = [
    "hips", "spine", "chest", "upperChest", "neck", "head", "leftEye", "rightEye", "jaw",
    ...["left", "right"].flatMap(side => [
      "UpperLeg", "LowerLeg", "Foot", "Toes", "Shoulder", "UpperArm", "LowerArm", "Hand",
      "ThumbMetacarpal", "ThumbProximal", "ThumbDistal",
      ...["Index", "Middle", "Ring", "Little"].flatMap(finger =>
        ["Proximal", "Intermediate", "Distal"].map(segment => finger + segment)),
    ].map(part => side + part))
  ];

  function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }

  function createStage(opts) {
    const canvas = opts.canvas;
    const overlaySvg = opts.overlaySvg;
    const viewportEl = opts.viewportEl;
    let runtime = null;
    let renderer = null;
    let scene = null;
    let camera = null;
    let orbit = null;
    let studioLighting = null;
    let grid = null, gridVisible = true, onionRoot = null;
    let cameras = null, quadRequested = false;
    let props = null, badge = null;
    let vrm = null;
    let isVrm0 = false;
    let mixer = null;
    let activeVrmaAction = null;
    let activeVrmaClip = null;
    let lookTarget = null;
    const pip = opts.pipViewEl && C.rigStudioPip?.createPipController?.({
      canvas,
      pipViewEl: opts.pipViewEl || null,
      onInvalidate: () => markActive()
    }) || null;

    let framing = {
      headY: 1.45, chestY: 1.18, waistY: 0.90, topY: 1.72, centerX: 0, headZ: 0,
      bustSpan: 0.27, targetY: 1.36, frameHeight: 0.9, headroomRatio: 0.12, cameraZ: 1.9
    };
    let calibFrames = 0, calibPasses = 0, bustAnchors = null;
    let pipCollapsed = false;
    let armChains = { left: null, right: null };
    let calibration = { props: {} };
    let activeSide = "right"; // "left" | "right"
    let activePropId = "none"; // "none" | "smartphone" | "laptop" | "both"
    let calibrationPropId = "";
    let slotPx = 240;
    let theme = "dark";
    let currentSample = null;
    let currentKeyframe = null;
    let isPlaying = false;
    let playingKind = "clip"; // "clip" | "vrma"
    let lastFrameAt = 0;
    let rafId = 0;
    let inLoop = false;
    let renderRequested = false;
    let vpWidth = 640;
    let vpHeight = 480;
    let renderCount = 0;
    let disposed = false;
    let resizeObserver = null;
    let vrmLoadToken = 0;
    let vrmaLoadToken = 0;
    let activeVrmaLoop = true;
    let clipEditable = false;
    let frameDriver = null;

    const exprAvailable = new Set();
    const exprMap = Object.create(null);
    const previewExpressions = C.rigStudioPreview?.createExpressions(exprAvailable, exprMap);
    let clipPreview, authorAsset, restHips;
    let spawnContext = null, replaySpawnContext = null;
    let spawnsSuspended = false, liveRenderGuarded = false, spawnLifecycleCb = null;
    const spawns = C.vrmSpawn?.create({
      getThree: () => runtime?.THREE,
      getScene: () => scene, getCamera: () => camera,
      anchorInto: (name, pos, quat) => clipPreview?.anchorInto(name, pos, quat) || false,
      getPack: () => spawnContext?.getPack(),
      // Replay ownership wins while a replay context is installed; the live
      // spawn context itself is never replaced or clobbered.
      getOwner: () => replaySpawnContext ? replaySpawnContext.getOwner?.() : spawnContext?.getOwner(),
      onSpawnLifecycle: event => { try { spawnLifecycleCb?.(event); } catch { /* observer faults must not break rendering */ } },
      wake: requestRender
    });
    const restRotations = new Map();
    const disposables = [];
    const scratchVec = { a: null, b: null, head: null };
    const scratchBone = [0, 0, 0];
    const scratchHandL = [0, 0, 0];
    const scratchHandR = [0, 0, 0];
    const rigCtxHeadPos = [0, 1.45, 0];
    const rigCtx = {
      vrm: null,
      THREE: null,
      camera: null,
      chains: armChains,
      headPos: rigCtxHeadPos,
      getPropAnchorWorld: (propId, anchor, outVec) => {
        if (!props || !runtime) return null;
        if (propId !== "smartphone" && propId !== "laptop") return null;
        return props.getPropAnchorWorld(runtime.THREE, propId, anchor, outVec);
      }
    };
    const poseTargets = Object.create(null);
    for (const bone of POSE_BONES) poseTargets[bone] = [0, 0, 0];
    const tetherPoolData = [];
    const lastTethers = [];
    const overlay = C.rigStudioPip?.createTetherOverlay?.(overlaySvg);
    const gizmoCtrl = C.rigStudioStageGizmos.createController({
      getVrm: () => vrm,
      getBoneNames: () => POSE_BONES,
      getRuntime: () => runtime,
      getProps: () => props,
      getFraming: () => framing,
      getArmChains: () => armChains,
      getCalibration: () => calibration,
      getActiveSide: () => activeSide,
      setActiveSide: side => { activeSide = side; },
      getActivePropId: () => activePropId,
      getClipEditable: () => clipEditable,
      getPlayingKind: () => playingKind,
      getCurrentSample: () => currentSample,
      getCurrentKeyframe: () => currentKeyframe,
      isPlaying: () => isPlaying,
      isInLoop: () => inLoop,
      getClipPreview: () => clipPreview,
      getAuthorAsset: () => authorAsset,
      getCalibrationPropId: () => calibrationPropId,
      getPivotProps: () => [...(props?.getPropObjects?.() || []), ...(badge?.getPropObjects?.() || [])],
      boneWorld,
      requestRender,
      markActive,
      onCameraPivot: (pt, source) => cameras?.pivot(pt, source),
      onGizmoSelect: opts.onGizmoSelect,
      onGizmoDrag: opts.onGizmoDrag,
      onGizmoDragState: opts.onGizmoDragState
    });

    function requestRender() {
      if (disposed) return;
      renderRequested = true;
      scheduleLoop();
    }

    function markActive() {
      requestRender();
    }

    function scheduleLoop() {
      if (disposed || inLoop || rafId || (typeof document !== "undefined" && document.hidden)) return;
      lastFrameAt = performance.now();
      rafId = requestAnimationFrame(loop);
    }

    function stopLoop() {
      if (rafId) {
        cancelAnimationFrame(rafId);
        rafId = 0;
      }
    }

    async function init() {
      if (runtime) return runtime;
      if (typeof C.vrmRuntimeLoader !== "function") {
        throw new Error("Studio VRM runtime loader is not configured");
      }
      runtime = await C.vrmRuntimeLoader();
      if (disposed) return null;
      const { THREE, OrbitControls, TransformControls } = runtime;
      scene = new THREE.Scene();
      onionRoot = new THREE.Group(); onionRoot.name = "ws-onion"; scene.add(onionRoot);
      grid = new THREE.GridHelper(6, 30, 0x777b84, 0x777b84);
      grid.visible = gridVisible;
      grid.material.transparent = true;
      grid.material.opacity = theme === "light" ? 0.18 : 0.12;
      grid.material.depthWrite = false;
      scene.add(grid);
      disposables.push(grid.geometry, grid.material);
      const rect = viewportEl.getBoundingClientRect();
      vpWidth = Math.max(120, Math.round(rect.width || 640));
      vpHeight = Math.max(120, Math.round(rect.height || 480));
      camera = new THREE.PerspectiveCamera(BASE_FOV, vpWidth / vpHeight, 0.05, 30);
      camera.position.set(0, 1.38, 1.9);

      renderer = new THREE.WebGLRenderer({ canvas, alpha: true, antialias: true, powerPreference: "high-performance" });
      renderer.outputColorSpace = THREE.SRGBColorSpace;
      renderer.toneMapping = THREE.NoToneMapping;
      renderer.shadowMap.enabled = false;
      renderer.setClearColor(0x000000, 0);
      renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
      renderer.setSize(vpWidth, vpHeight, false);

      studioLighting = C.vrmStudio?.createStudioLighting?.({ THREE, scene, renderer }) || null;
      studioLighting?.applyTheme(theme);

      props = C.vrmCoLeadProps?.createCoLeadProps?.({ THREE, scene, camera }) || null;
      badge = C.vrmBadge?.createBadgeController?.({ THREE }) || null;
      lookTarget = new THREE.Object3D();
      scene.add(lookTarget);

      scratchVec.a = new THREE.Vector3();
      scratchVec.b = new THREE.Vector3();
      scratchVec.head = new THREE.Vector3();

      orbit = new OrbitControls(camera, canvas);
      orbit.target.set(0, 1.36, 0);
      cameras = C.rigStudioQuad.createController({
        THREE, OrbitControls, camera, orbit, canvas, viewportEl, overlaySvg,
        gizmos: gizmoCtrl, getFraming: () => framing,
        isInLoop: () => inLoop, requestRender, onCameraChange: opts.onCameraChange
      });
      cameras.resize(vpWidth, vpHeight);

      pip?.init(THREE);
      pip?.setViewportSize(vpWidth, vpHeight);
      pip?.setSlot(slotPx, framing);
      pip?.setTheme(theme);

      gizmoCtrl.init({
        THREE,
        TransformControls,
        scene,
        camera,
        canvas,
        disposables,
        getOrbit: () => cameras.orbit()
      });
      cameras.setEnabled(quadRequested);
      if (typeof ResizeObserver === "function") {
        resizeObserver = new ResizeObserver(entries => resize(entries && entries[0]));
        resizeObserver.observe(viewportEl);
      }
      document.addEventListener("visibilitychange", onVisibilityChange);
      requestRender();
      return runtime;
    }

    function onVisibilityChange() {
      if (document.hidden) stopLoop();
      else requestRender();
    }

    function stopVrmaAction(clear = true) {
      if (activeVrmaAction) {
        try { activeVrmaAction.stop(); } catch (_) {}
        if (clear) activeVrmaAction = null;
      }
      if (clear) activeVrmaClip = null;
    }

    function resize(entry) {
      if (!renderer || !camera || !viewportEl) return;
      const cr = entry?.contentRect;
      const src = (cr && cr.width > 0 && cr.height > 0) ? cr : viewportEl.getBoundingClientRect();
      const w = Math.max(120, Math.round(src.width || 640));
      const h = Math.max(120, Math.round(src.height || 480));
      vpWidth = w; vpHeight = h;
      pip?.setViewportSize(w, h);
      cameras?.resize(w, h);
      camera.aspect = w / h;
      camera.updateProjectionMatrix();
      renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
      renderer.setSize(w, h, false);
      requestRender();
    }

    function disposeVrmOnly() {
      clipPreview?.dispose();
      clipPreview = null;
      vrmaLoadToken++;
      stopVrmaAction(true);
      if (mixer && vrm) { try { mixer.stopAllAction(); mixer.uncacheRoot(vrm.scene); } catch (_) {} }
      mixer = null;
      badge?.detach();
      if (vrm && scene) { try { scene.remove(vrm.scene); runtime?.VRMUtils?.deepDispose?.(vrm.scene); } catch (_) {} }
      vrm = null;
      onionRoot?.dispatchEvent({ type: "onion-reset" });
      exprAvailable.clear();
    }

    function collectExpressions(loaded, manifestExprMap) {
      exprAvailable.clear();
      for (const k of Object.keys(exprMap)) delete exprMap[k];
      if (manifestExprMap && typeof manifestExprMap === "object") Object.assign(exprMap, manifestExprMap);
      const mgr = loaded?.expressionManager;
      if (!mgr) return;
      for (const ex of mgr.expressions || []) if (ex?.expressionName) exprAvailable.add(ex.expressionName);
      if (mgr.presetExpressionMap) for (const k of Object.keys(mgr.presetExpressionMap)) exprAvailable.add(k);
      if (mgr.customExpressionMap) for (const k of Object.keys(mgr.customExpressionMap)) exprAvailable.add(k);
    }

    function computeBustFraming(loaded, remeasure = true) {
      const { THREE } = runtime;
      loaded.scene.updateMatrixWorld(true);
      if (remeasure || !bustAnchors) bustAnchors = C.vrmStudio.normalizeAvatar?.(THREE, loaded, renderer) || C.vrmStudio.measureBust(THREE, loaded);
      const anchors = bustAnchors;
      const fr = C.vrmStudio.solveBustFraming({ ...anchors, aspect: slotPx / 280, fov: BASE_FOV });
      framing = {
        ...anchors, targetY: fr.targetY, frameHeight: fr.frameHeight, headroomRatio: fr.headroomRatio,
        cameraZ: anchors.headZ + fr.dist, fov: fr.fov, limitedBy: fr.limitedBy, keyboardCrop: fr.keyboardCrop, silhouetteTopY: anchors.topY, avatarSinkY: 0
      };
      calibFrames = 6; calibPasses = 0;
      pip?.updateFraming(framing, slotPx);
      resetCamera(true);
    }

    function getHumanoidFramingPoints() {
      if (!vrm || !runtime) return {};
      vrm.scene.updateMatrixWorld(true);
      const points = {};
      for (const name of ["hips", "chest", "head", "leftHand", "rightHand"]) {
        const point = boneWorld(name);
        if (point) points[name] = point.slice();
      }
      const box = new runtime.THREE.Box3().setFromObject(vrm.scene);
      if (!box.isEmpty()) {
        points.min = [box.min.x, box.min.y, box.min.z];
        points.max = [box.max.x, box.max.y, box.max.z];
      }
      return points;
    }

    function getCameraState() {
      return cameras?.state() || { preset: "reset", position: [0, 0, 0], target: [0, 0, 0] };
    }
    function setCameraView(view) { cameras?.view(view); }
    function resetCamera(replaceSaved = false) {
      cameras?.reset(replaceSaved);
      layoutProps();
    }

    function layoutProps() {
      if (!props || !camera) return;
      const referenceCamera = pip?.getCamera?.() || camera;
      props.layoutProp(framing, referenceCamera, { accentHex: "#7aa2ff" });
      props.setCalibration(calibration);
      studioLighting?.attachPropEnvironment(props.getPropObjects());
      updatePropVisibility();
    }

    function enforceSelectorPropMask(objs) {
      if (!objs) return;
      const both = activePropId === "both";
      for (const o of objs) {
        // Clip-owned props keep clip-driven visibility (shown or explicitly
        // hidden) across every selector mode; the mask only governs
        // props no clip currently owns.
        if (o.userData?.wsClipOwned === true) continue;
        if (o.name === "ws-colead-laptop") o.visible = activePropId === "laptop" || both;
        else if (o.name === "ws-colead-phone") o.visible = activePropId === "smartphone" || both;
      }
    }

    function updatePropVisibility() {
      if (!props) return;
      const objs = props.getPropObjects();
      if (activePropId !== "none") {
        const both = activePropId === "both", held = activePropId === "smartphone" || both, lit = activePropId === "laptop" || both;
        props.updateVisuals({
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
      syncGizmoPositions();
      markActive();
    }

    async function loadVrm(modelUrl, manifestExprMap, packCalibration) {
      spawns?.reset();
      const token = ++vrmLoadToken;
      await init();
      if (disposed || token !== vrmLoadToken) return null;
      const resp = await fetch(modelUrl, { credentials: "same-origin" });
      if (!resp.ok) throw new Error("Failed to fetch VRM asset (" + resp.status + ")");
      const buf = await resp.arrayBuffer();
      if (disposed || token !== vrmLoadToken) return null;

      const { GLTFLoader, VRMLoaderPlugin, VRMAnimationLoaderPlugin, VRMUtils, THREE } = runtime;
      const loader = new GLTFLoader();
      loader.register(p => new VRMLoaderPlugin(p));
      loader.register(p => new VRMAnimationLoaderPlugin(p));
      const gltf = await loader.parseAsync(buf.slice(0), "");
      if (disposed || token !== vrmLoadToken) {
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
      scene.add(loaded.scene);
      vrm = loaded;
      isVrm0 = String(loaded.meta?.metaVersion ?? "") === "0";
      if (loaded.lookAt && lookTarget) loaded.lookAt.target = lookTarget;
      mixer = new THREE.AnimationMixer(loaded.scene);
      collectExpressions(loaded, manifestExprMap);
      calibration = packCalibration && typeof packCalibration === "object" ? packCalibration : { props: {} };

      // Measure the same typing pose as the dashboard, then restore the edit pose.
      applyNeutralRestPose(C.vrmStudio.typingFramingTargets?.());
      computeBustFraming(loaded);
      applyNeutralRestPose();
      captureVrmRestPose();
      if (C.vrmIk) {
        armChains = {
          left: C.vrmIk.measureArmChain(loaded, "left", THREE),
          right: C.vrmIk.measureArmChain(loaded, "right", THREE)
        };
      }
      badge?.attach(loaded, calibration);
      studioLighting?.attachPropEnvironment(badge?.getPropObjects());
      if (currentSample) applyClipSample(currentSample, currentKeyframe);
      markActive();
      return {
        isVrm0,
        metaVersion: String(loaded.meta?.metaVersion ?? "1"),
        name: String(loaded.meta?.name ?? loaded.meta?.title ?? ""),
        bones: POSE_BONES.filter(name => loaded.humanoid?.getNormalizedBoneNode(name)).sort(),
        chains: armChains,
        expressions: Array.from(exprAvailable).sort()
      };
    }

    async function loadVrmaBuffer(arrayBuffer, loop) {
      if (!vrm || !runtime || !mixer) return null;
      const token = ++vrmaLoadToken;
      const curVrm = vrm, curMixer = mixer;
      const { GLTFLoader, VRMAnimationLoaderPlugin, createVRMAnimationClip, THREE } = runtime;
      const loader = new GLTFLoader();
      loader.register(p => new VRMAnimationLoaderPlugin(p));
      const gltf = await loader.parseAsync(arrayBuffer.slice(0), "");
      if (disposed || token !== vrmaLoadToken || vrm !== curVrm || mixer !== curMixer) return null;
      const anims = gltf.userData?.vrmAnimations;
      if (!anims || !anims.length) throw new Error("No VRMC_vrm_animation tracks in file");
      const clip = createVRMAnimationClip(anims[0], vrm);
      stopVrmaAction(false);
      clearClipPreview();
      activeVrmaClip = clip;
      activeVrmaLoop = loop !== false;
      activeVrmaAction = mixer.clipAction(clip);
      activeVrmaAction.reset();
      activeVrmaAction.setLoop?.(activeVrmaLoop ? THREE.LoopRepeat : THREE.LoopOnce, activeVrmaLoop ? Infinity : 1);
      activeVrmaAction.clampWhenFinished = !activeVrmaLoop;
      activeVrmaAction.paused = false;
      activeVrmaAction.play();
      mixer.update(0);
      vrm.update(0);
      playingKind = "vrma";
      syncGizmoAttachment();
      return { duration_s: Number((clip.duration || 1).toFixed(2)) };
    }

    function setVrmaLoop(loop) {
      activeVrmaLoop = !!loop;
      if (!activeVrmaAction || !runtime?.THREE) return;
      const { THREE } = runtime;
      activeVrmaAction.setLoop?.(activeVrmaLoop ? THREE.LoopRepeat : THREE.LoopOnce, activeVrmaLoop ? Infinity : 1);
      activeVrmaAction.clampWhenFinished = !activeVrmaLoop;
      if (activeVrmaLoop && activeVrmaAction.paused) {
        activeVrmaAction.paused = false;
        activeVrmaAction.play?.();
      }
      markActive();
    }

    function stopVrma() {
      vrmaLoadToken++;
      stopVrmaAction(true);
      playingKind = "clip";
      syncGizmoAttachment();
    }

    function applyPoseRotations(targets) {
      const conjSign = isVrm0 ? -1 : 1;
      for (let i = 0; i < POSE_BONES.length; i++) {
        const bone = POSE_BONES[i];
        const node = vrm.humanoid?.getNormalizedBoneNode(bone);
        if (!node) continue;
        const t = targets[bone] || ZERO_EULER;
        node.rotation.set(conjSign * t[0], t[1], conjSign * t[2], "XYZ");
      }
    }

    function applyNeutralRestPose(base = C.rigStudioPreview?.neutralTargets() || {}) {
      if (!vrm?.humanoid) return;
      applyPoseRotations(base);
      vrm.update(0);
      vrm.scene.updateMatrixWorld(true);
    }

    function updateRigContext() {
      const headNode = vrm?.humanoid?.getNormalizedBoneNode("head");
      if (headNode && scratchVec.head) {
        headNode.getWorldPosition(scratchVec.head);
        rigCtxHeadPos[0] = scratchVec.head.x; rigCtxHeadPos[1] = scratchVec.head.y; rigCtxHeadPos[2] = scratchVec.head.z;
      } else {
        rigCtxHeadPos[0] = framing.centerX; rigCtxHeadPos[1] = framing.headY; rigCtxHeadPos[2] = framing.headZ;
      }
      rigCtx.vrm = vrm; rigCtx.THREE = runtime?.THREE || null; rigCtx.camera = camera; rigCtx.chains = armChains;
      return rigCtx;
    }

    function captureVrmRestPose() {
      restRotations.clear();
      for (const name of POSE_BONES) {
        const node = vrm.humanoid?.getNormalizedBoneNode(name);
        if (node?.quaternion?.toArray) restRotations.set(name, node.quaternion.toArray());
      }
      restHips = vrm.humanoid?.getNormalizedBoneNode("hips")?.position.toArray?.();
    }

    function applyClipV2(asset, total, dt = 0) {
      // Preview rigs capture their base when created. Recompiling a draft must
      // start from this VRM's rest snapshot, never the preceding draft's pose.
      if (asset !== authorAsset && vrm) {
        for (const [name, value] of restRotations) vrm.humanoid?.getNormalizedBoneNode(name)?.quaternion.fromArray(value);
        if (restHips) vrm.humanoid?.getNormalizedBoneNode("hips")?.position.fromArray(restHips);
        vrm.scene.updateMatrixWorld(true);
      }
      authorAsset = asset;
      currentSample = null;
      currentKeyframe = null;
      lastTethers.length = 0;
      if (clipEditable) { clipEditable = false; syncGizmoAttachment(false); }
      if (!vrm || !runtime || !asset) return;
      const hadPreview = !!clipPreview;
      if (!clipPreview) {
        clipPreview = C.rigStudioPreview?.createClip({
          vrm, THREE: runtime.THREE, scene, camera, lookTarget,
          getProps: () => props?.getPropObjects(),
          getPropRestWorld: (name, pos, quat) => props?.getPropRestWorld?.(name, pos, quat),
          phoneScale: () => props?.getPhoneScale?.(),
          propPoint: rigCtx.getPropAnchorWorld,
          framing: () => framing,
          expressionMap: exprMap, expressions: previewExpressions
        });
        if (clipPreview && liveRenderGuarded) clipPreview.setReplayIsolation?.(true);
      }
      if (!hadPreview && clipPreview) updatePropVisibility();
      clipPreview?.sample(asset, total, dt);
      if (!gizmoCtrl.isDragging()) gizmoCtrl.syncGizmoAttachment(false);
      // Preserve clip-owned transforms; enforce selector visibility mask.
      if (activePropId === "none") updatePropVisibility();
      else enforceSelectorPropMask(props?.getPropObjects());
      requestRender();
    }

    function clearClipPreview() {
      authorAsset = null;
      if (!clipPreview) return;
      clipPreview.dispose();
      clipPreview = null;
      updatePropVisibility();
    }

    function applyClipSample(sample, keyframe, editable) {
      clearClipPreview();
      currentSample = sample || null;
      currentKeyframe = keyframe || null;
      if (editable !== undefined && !!editable !== clipEditable) {
        clipEditable = !!editable;
        if (!gizmoCtrl.isDragging()) gizmoCtrl.syncGizmoAttachment(false);
      }
      if (!vrm || !runtime || !sample || playingKind === "vrma") return;
      // Seed the relaxed base into pooled poseTargets (no GC).
      const base = C.rigStudioPreview?.neutralTargets() || {};
      for (let i = 0; i < POSE_BONES.length; i++) {
        const bone = POSE_BONES[i];
        const src = base[bone] || ZERO_EULER;
        const dst = poseTargets[bone];
        dst[0] = src[0];
        dst[1] = src[1];
        dst[2] = src[2];
      }

      const ctx = updateRigContext();
      const res = C.vrmClip?.applySampleToTargets?.(sample, poseTargets, 1, ctx);
      applyPoseRotations(poseTargets);

      // Apply gaze / lookAt target.
      if (lookTarget) {
        const yaw = res && Number.isFinite(res.eyeYaw) ? res.eyeYaw : ((sample.head?.yaw_deg || 0) * DEG * 0.45);
        const pitch = res && Number.isFinite(res.eyePitch) ? -res.eyePitch : ((sample.head?.pitch_deg || 0) * DEG * 0.45);
        const dist = 1.4;
        lookTarget.position.set(
          ctx.headPos[0] + Math.sin(yaw) * dist,
          ctx.headPos[1] - Math.sin(pitch) * dist,
          ctx.headPos[2] + Math.cos(yaw) * dist
        );
      }

      previewExpressions?.(vrm, res?.expressionTargets || sample.expression || null);
      vrm.update(0);
      vrm.scene.updateMatrixWorld(true);

      // Target Attach tether endpoints (pooled).
      lastTethers.length = 0;
      if (sample.target_attach && C.vrmIk) {
        const handL = boneWorldInto("leftHand", scratchHandL);
        const handR = boneWorldInto("rightHand", scratchHandR);
        let tIdx = 0;
        for (const slot in sample.target_attach) {
          if (!Object.hasOwn(sample.target_attach, slot)) continue;
          const origin = (slot === "gaze" || slot === "head")
            ? ctx.headPos
            : (slot === "hand_l" ? handL : (slot === "hand_r" ? handR : null));
          if (!origin) continue;
          const resolved = C.vrmIk.resolveTargetAttach(sample.target_attach[slot], ctx);
          if (!resolved) continue;
          let entry = tetherPoolData[tIdx];
          if (!entry) {
            entry = { slot: "", space: "", from: [0, 0, 0], to: [0, 0, 0] };
            tetherPoolData[tIdx] = entry;
          }
          entry.slot = slot;
          entry.space = resolved.space;
          entry.from[0] = origin[0]; entry.from[1] = origin[1]; entry.from[2] = origin[2];
          entry.to[0] = resolved.x; entry.to[1] = resolved.y; entry.to[2] = resolved.z;
          lastTethers.push(entry);
          tIdx++;
        }
      }

      if (!gizmoCtrl.isDragging()) gizmoCtrl.syncGizmoPositions();
      requestRender();
    }

    function boneWorldInto(name, out) {
      const node = vrm?.humanoid?.getNormalizedBoneNode(name);
      if (!node || !scratchVec.a) return null;
      node.getWorldPosition(scratchVec.a);
      out[0] = scratchVec.a.x;
      out[1] = scratchVec.a.y;
      out[2] = scratchVec.a.z;
      return out;
    }

    function boneWorld(name) {
      return boneWorldInto(name, scratchBone);
    }

    function syncGizmoPositions() { gizmoCtrl.syncGizmoPositions(); }
    function syncGizmoAttachment(triggerActive = true) { gizmoCtrl.syncGizmoAttachment(triggerActive); }

    function loop(now) {
      rafId = 0;
      if (disposed || !renderer || !scene || !camera) return;
      inLoop = true;
      let referenceRendered = false;
      try {
        // Replay render guard: while an async replay capture yields
        // between worker/readiness awaits, the shared live rAF must not
        // step transport/spawns or render (its target may be a capture
        // target). Unguarding requests a render to resume the loop.
        if (liveRenderGuarded) return;
        const dt = Math.min(0.1, Math.max(0.001, (now - lastFrameAt) / 1000));
        lastFrameAt = now;

        cameras.tick(now);
        if (typeof frameDriver === "function") {
          frameDriver(now);
        } else if (isPlaying) {
          if (playingKind === "vrma" && mixer && vrm) {
            const speed = opts.getSpeed ? opts.getSpeed() : 1;
            if (activeVrmaAction) {
              if (activeVrmaAction.paused) activeVrmaAction.paused = false;
              mixer.update(dt * speed);
              vrm.update(dt);
              const dur = Math.max(0.01, Number(activeVrmaClip?.duration) || 1);
              const curT = Number.isFinite(activeVrmaAction.time) ? activeVrmaAction.time : 0;
              const notRunning = typeof activeVrmaAction.isRunning === "function" && !activeVrmaAction.isRunning();
              const finished = !activeVrmaLoop && (notRunning || curT >= dur - 1e-4);
              const reportedT = finished ? dur : (activeVrmaLoop ? (((curT % dur) + dur) % dur) : clamp(curT, 0, dur));
              if (finished) {
                isPlaying = false;
                syncGizmoAttachment(false);
              }
              opts.onPlayStep?.(reportedT, finished, "vrma");
            } else {
              isPlaying = false;
              opts.onPlayStep?.(0, true, "vrma");
            }
          } else {
            opts.onPlayStep?.(dt);
          }
        }
        if (!spawnsSuspended) spawns?.frame(dt);
        renderRequested = false;
        cameras.render(renderer, scene);
        // The grid belongs to the editor, not the Live slot reference or its
        // alpha-based headroom calibration.
        if (grid) grid.visible = false;
        const onionVisible = onionRoot.visible; onionRoot.visible = false;
        try { referenceRendered = !!pip?.renderPass(renderer, scene, gizmoCtrl.getGroup(), gizmoCtrl.getTcRoot(), calibFrames > 0); }
        finally { if (grid) grid.visible = gridVisible; onionRoot.visible = onionVisible; }
        if (viewportEl) {
          overlay?.(vpWidth, vpHeight, theme, camera, scratchVec.b, cameras.enabled() ? [] : lastTethers);
          cameras.drawOverlay(theme, scratchVec.b, lastTethers);
        }
        if (referenceRendered && calibFrames > 0 && --calibFrames === 0) {
          const rect = pip.getDebugState().rect;
          const probe = rect && C.vrmStudio.measureAlphaTopRow?.(renderer.getContext?.(),
            { left: rect.x, top: vpHeight - rect.y - rect.h, width: rect.w, height: rect.h },
            vpHeight, renderer.getPixelRatio?.() || 1);
          if (!probe || probe.ratio < 0) {
            if (++calibPasses <= 2) calibFrames = 4;
          } else if (C.vrmStudio.calibrateBustHeadroom(framing, pip.getCamera(), probe, calibPasses)) {
            calibPasses++; calibFrames = 2;
            layoutProps();
          }
          if (calibFrames === 0 && framing.keyboardCrop) {
            const sink = C.vrmCoLeadProps.solveBustSink(framing);
            vrm.scene.position.y += framing.avatarSinkY - sink;
            framing.avatarSinkY = sink;
            layoutProps();
            badge?.fitDockedClearance?.(pip.getCamera(), props?.getCoLeadState?.().laptopTopViewportPct);
          }
        }
        renderCount++;
      } finally {
        inLoop = false;
      }

      if (!liveRenderGuarded && !rafId && !disposed && !(typeof document !== "undefined" && document.hidden) &&
          ((referenceRendered && !pipCollapsed && calibFrames > 0) || isPlaying || typeof frameDriver === "function" || gizmoCtrl.isDragging() || cameras.busy() || spawns?.active() || renderRequested)) {
        rafId = requestAnimationFrame(loop);
      }
    }

    return {
      init,
      setSpawnContext(context) { spawnContext = context; },
      setReplaySpawnContext(context) { replaySpawnContext = context || null; },
      spawn: (entries, owner) => spawns?.spawn(entries, owner),
      spawnFromMixer: entry => spawns?.fromMixer(entry),
      pop: spec => spawns?.pop(spec) ?? null,
      setSpawnsSuspended(on) {
        spawnsSuspended = !!on;
        spawns?.setSuspended?.(spawnsSuspended);
      },
      frameSpawns(dtSec) { spawns?.frame?.(dtSec, true); },
      setLiveRenderGuarded(on) {
        const next = !!on;
        const changed = next !== liveRenderGuarded;
        liveRenderGuarded = next;
        if (changed) clipPreview?.setReplayIsolation?.(liveRenderGuarded);
        if (!liveRenderGuarded) requestRender();
      },
      spawnsReady(options) {
        return spawns?.ready?.(options) || Promise.resolve({ ready: [], pending: [], failed: [] });
      },
      setSpawnLifecycle(cb) { spawnLifecycleCb = typeof cb === "function" ? cb : null; },
      clearSpawns(reason) {
        const changed = spawns?.active();
        spawns?.clear(reason);
        if (changed) requestRender();
      },
      getOnionHost() {
        if (!onionRoot || disposed) return;
        return { THREE: runtime.THREE, root: onionRoot, humanoid: vrm?.humanoid, requestRender };
      },
      getCaptureInputs() {
        if (!vrm || !renderer || !scene || !camera || !orbit || disposed) return;
        // Fresh on every call: the clip-rig coffee cup is created lazily
        // during evaluation, so captures re-read this inventory after
        // each evaluator/trace sample instead of trusting the snapshot.
        const captureProps = () => [...(props?.getPropObjects() || []), ...(badge?.getPropObjects() || []), ...(clipPreview?.getPropObjects?.() || [])];
        return { quadCameras: cameras.getCaptureCameras(), THREE: runtime.THREE, renderer, scene, camera: cameras.perspective().camera, orbit: cameras.perspective().orbit, model: vrm.scene, humanoid: vrm.humanoid,
          props: captureProps(), getProps: captureProps,
          helpers: [grid, onionRoot, gizmoCtrl.getGroup(), gizmoCtrl.getTcRoot()].filter(Boolean) };
      },
      setAuthorGizmo: gizmoCtrl.setAuthorGizmo,
      setHelpersVisible: gizmoCtrl.setHelpersVisible,
      isHelpersVisible: gizmoCtrl.isHelpersVisible,
      focusSelection: gizmoCtrl.focusSelection,
      selectAuthorBone: gizmoCtrl.selectAuthorBone,
      getSelectedAuthorBone: gizmoCtrl.getSelectedAuthorBone,
      setAuthorBoneEditable: gizmoCtrl.setAuthorBoneEditable,
      setAuthorTransform: gizmoCtrl.setAuthorTransform,
      setJointDotsVisible: gizmoCtrl.setJointDotsVisible,
      isJointDotsVisible: gizmoCtrl.isJointDotsVisible,
      getHumanoidPose: gizmoCtrl.getHumanoidPose,
      getAuthorHipsPosition: gizmoCtrl.getAuthorHipsPosition,
      getAuthorBoneEdit: gizmoCtrl.getAuthorBoneEdit,
      ...gizmoCtrl.authorMethods(),
      loadVrm,
      loadVrmaBuffer,
      setVrmaLoop,
      stopVrma,
      applyClipSample,
      applyClipV2,
      setClipEditable(flag) {
        const next = !!flag;
        if (next === clipEditable) return;
        clipEditable = next;
        syncGizmoAttachment();
      },
      setSide(side) { activeSide = side === "left" ? "left" : "right"; syncGizmoAttachment(); },
      setSlot(px) { slotPx = Number(px) || 240;
        if (vrm) { vrm.scene.position.y += framing.avatarSinkY || 0; computeBustFraming(vrm, false); }
        else pip?.setSlot(slotPx, framing);
        markActive(); },
      setTheme(next) {
        theme = next === "light" ? "light" : "dark";
        studioLighting?.applyTheme(theme);
        if (grid) grid.material.opacity = theme === "light" ? 0.18 : 0.12;
        pip?.setTheme(theme);
        markActive();
      },
      setPipCollapsed(flag) { pipCollapsed = !!flag; pip?.setCollapsed(pipCollapsed); markActive(); },
      setProp(propId) {
        activePropId = propId === "laptop" || propId === "smartphone" || propId === "both" ? propId : "none";
        updatePropVisibility();
        syncGizmoAttachment();
      },
      setCalibrationProp(propId) {
        calibrationPropId = typeof propId === "string" ? propId : "";
        syncGizmoAttachment();
      },
      setCalibration(cal) {
        calibration = cal && typeof cal === "object" ? cal : { props: {} };
        props?.setCalibration?.(calibration);
        badge?.setCalibration(calibration);
        studioLighting?.attachPropEnvironment(badge?.getPropObjects());
        syncGizmoPositions();
        markActive();
      },
      setFrameDriver(fn) {
        frameDriver = typeof fn === "function" ? fn : null;
        if (frameDriver || isPlaying) requestRender();
      },
      setPlaying(flag, kind) {
        const wasPlaying = isPlaying;
        isPlaying = !!flag;
        if (kind) playingKind = kind;
        if (isPlaying && playingKind === "vrma" && activeVrmaAction) {
          const dur = Number(activeVrmaClip?.duration) || 0;
          if (activeVrmaAction.paused || (!activeVrmaLoop && dur > 0 && activeVrmaAction.time >= dur - 1e-4)) {
            activeVrmaAction.paused = false;
            if (!activeVrmaLoop && dur > 0 && activeVrmaAction.time >= dur - 1e-4) activeVrmaAction.time = 0;
            activeVrmaAction.play?.();
          }
        }
        if (wasPlaying !== isPlaying && !gizmoCtrl.isDragging()) syncGizmoAttachment(true);
        if (isPlaying) requestRender();
      },
      getVrmaDuration() { return activeVrmaClip ? Number(activeVrmaClip.duration) || 0 : 0; },
      seekVrma(timeSec) {
        if (activeVrmaAction && mixer && vrm) {
          activeVrmaAction.paused = false;
          activeVrmaAction.time = Number(timeSec) || 0;
          mixer.update(0);
          vrm.update(0);
          markActive();
        }
      },
      resetCamera,
      setCameraView,
      getCameraState,
      setQuadView(on) {
        quadRequested = cameras ? cameras.setEnabled(on) : !!on;
        return quadRequested;
      },
      isQuadView() { return cameras ? cameras.enabled() : quadRequested; },
      getHumanoidFramingPoints,
      setGridVisible(on) { gridVisible = !!on; if (grid) grid.visible = gridVisible; requestRender(); },
      isGridVisible() { return gridVisible; },
      resize,
      markActive,
      getDebugState() {
        return {
          ...gizmoCtrl.getDebugState(),
          orbit: camera ? { position: [camera.position.x, camera.position.y, camera.position.z],
            target: orbit ? [orbit.target.x, orbit.target.y, orbit.target.z] : null } : null,
          camera: getCameraState(), gridVisible, quad: cameras?.debug() || null,
          spawns: spawns?.debugState() || null,
          ready: !!vrm,
          isVrm0,
          metaVersion: vrm ? String(vrm.meta?.metaVersion ?? "1") : "",
          framing,
          calibration: { framesPending: calibFrames, passes: calibPasses },
          chains: armChains,
          activeSide,
          slotPx,
          theme,
          propId: activePropId,
          phoneScale: props?.getPhoneScale?.() ?? null,
          propsVisible: Object.fromEntries((props?.getPropObjects() || []).map(o => [o.name, o.visible])),
          renderCount,
          rafActive: !!rafId,
          frameDriverActive: typeof frameDriver === "function",
          playing: isPlaying,
          playingKind,
          vrmaLoaded: !!activeVrmaClip,
          vrmaLoop: activeVrmaLoop,
          clipEditable,
          attachedGizmo: gizmoCtrl.getAttachedGizmo(),
          selectedBone: gizmoCtrl.getSelectedAuthorBone(),
          pip: pip?.getDebugState?.() || null,
          tetherCount: lastTethers.length,
          badge: badge?.getDiagnostics() || null
        };
      },
      dispose() {
        disposed = true;
        spawns?.dispose();
        frameDriver = null;
        stopLoop();
        resizeObserver?.disconnect?.();
        pip?.dispose?.();
        document.removeEventListener("visibilitychange", onVisibilityChange);
        cameras?.dispose();
        gizmoCtrl.dispose();
        disposeVrmOnly();
        props?.dispose?.();
        badge?.dispose();
        studioLighting?.dispose?.();
        orbit?.dispose?.();
        for (const d of disposables) { try { d.dispose?.(); } catch (_) {} }
        renderer?.dispose?.();
      }
    };
  }

  Object.assign(C, { rigStudioStage: { createStage } });
})(window.WsCompanion);
