(function (C) {
  "use strict";

  // Standalone 3D Control-Rig Studio viewport stage over C.vrmStudio (bust
  // framing, studio lighting, prop PMREM), C.vrmCoLeadProps, C.vrmBadge (CI
  // lapel pin), C.vrmIk and C.vrmClip. Renders on demand: 1 frame per edit;
  // rAF only during playback, gizmo drag or camera orbit/damping.

  const BASE_FOV = 26;
  const SLOT_ASPECT = 240 / 280;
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
    const pb = C.rigStudioStagePlayback.createPlayback({
      get vrm() { return vrm; }, set vrm(v) { vrm = v; },
      get runtime() { return runtime; }, set runtime(v) { runtime = v; },
      get scene() { return scene; }, set scene(v) { scene = v; },
      get camera() { return camera; }, set camera(v) { camera = v; },
      get renderer() { return renderer; }, set renderer(v) { renderer = v; },
      get studioLighting() { return studioLighting; }, set studioLighting(v) { studioLighting = v; },
      get props() { return props; }, set props(v) { props = v; },
      get badge() { return badge; }, set badge(v) { badge = v; },
      get lookTarget() { return lookTarget; }, set lookTarget(v) { lookTarget = v; },
      get onionRoot() { return onionRoot; }, set onionRoot(v) { onionRoot = v; },
      get isVrm0() { return isVrm0; }, set isVrm0(v) { isVrm0 = v; },
      get mixer() { return mixer; }, set mixer(v) { mixer = v; },
      get activeVrmaAction() { return activeVrmaAction; }, set activeVrmaAction(v) { activeVrmaAction = v; },
      get activeVrmaClip() { return activeVrmaClip; }, set activeVrmaClip(v) { activeVrmaClip = v; },
      get activeVrmaLoop() { return activeVrmaLoop; }, set activeVrmaLoop(v) { activeVrmaLoop = v; },
      get vrmLoadToken() { return vrmLoadToken; }, set vrmLoadToken(v) { vrmLoadToken = v; },
      get vrmaLoadToken() { return vrmaLoadToken; }, set vrmaLoadToken(v) { vrmaLoadToken = v; },
      get clipPreview() { return clipPreview; }, set clipPreview(v) { clipPreview = v; },
      get authorAsset() { return authorAsset; }, set authorAsset(v) { authorAsset = v; },
      get framing() { return framing; }, set framing(v) { framing = v; },
      get calibFrames() { return calibFrames; }, set calibFrames(v) { calibFrames = v; },
      get calibPasses() { return calibPasses; }, set calibPasses(v) { calibPasses = v; },
      get bustAnchors() { return bustAnchors; }, set bustAnchors(v) { bustAnchors = v; },
      get armChains() { return armChains; }, set armChains(v) { armChains = v; },
      get calibration() { return calibration; }, set calibration(v) { calibration = v; },
      get activePropId() { return activePropId; }, set activePropId(v) { activePropId = v; },
      get slotPx() { return slotPx; }, set slotPx(v) { slotPx = v; },
      get currentSample() { return currentSample; }, set currentSample(v) { currentSample = v; },
      get currentKeyframe() { return currentKeyframe; }, set currentKeyframe(v) { currentKeyframe = v; },
      get playingKind() { return playingKind; }, set playingKind(v) { playingKind = v; },
      get clipEditable() { return clipEditable; }, set clipEditable(v) { clipEditable = v; },
      get liveRenderGuarded() { return liveRenderGuarded; }, set liveRenderGuarded(v) { liveRenderGuarded = v; },
      get disposed() { return disposed; }, set disposed(v) { disposed = v; },
      get restHips() { return restHips; }, set restHips(v) { restHips = v; },
      BASE_FOV, POSE_BONES, pip, spawns, gizmoCtrl, previewExpressions,
      exprAvailable, exprMap, restRotations, scratchVec, scratchHandL, scratchHandR,
      rigCtx, rigCtxHeadPos, poseTargets, tetherPoolData, lastTethers,
      init, resetCamera, captureVrmRestPose, boneWorld, boneWorldInto,
      syncGizmoPositions, syncGizmoAttachment, requestRender, markActive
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

    function getCameraState() {
      return cameras?.state() || { preset: "reset", position: [0, 0, 0], target: [0, 0, 0] };
    }
    function setCameraView(view) { cameras?.view(view); }
    function resetCamera(replaceSaved = false) {
      cameras?.reset(replaceSaved);
      pb.layoutProps();
    }

    function captureVrmRestPose() {
      restRotations.clear();
      for (const name of POSE_BONES) {
        const node = vrm.humanoid?.getNormalizedBoneNode(name);
        if (node?.quaternion?.toArray) restRotations.set(name, node.quaternion.toArray());
      }
      restHips = vrm.humanoid?.getNormalizedBoneNode("hips")?.position.toArray?.();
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
            pb.layoutProps();
          }
          if (calibFrames === 0 && framing.keyboardCrop) {
            const sink = C.vrmCoLeadProps.solveBustSink(framing);
            vrm.scene.position.y += framing.avatarSinkY - sink;
            framing.avatarSinkY = sink;
            pb.layoutProps();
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
      loadVrm: pb.loadVrm,
      loadVrmaBuffer: pb.loadVrmaBuffer,
      setVrmaLoop: pb.setVrmaLoop,
      stopVrma: pb.stopVrma,
      applyClipSample: pb.applyClipSample,
      applyClipV2: pb.applyClipV2,
      setClipEditable(flag) {
        const next = !!flag;
        if (next === clipEditable) return;
        clipEditable = next;
        syncGizmoAttachment();
      },
      setSide(side) { activeSide = side === "left" ? "left" : "right"; syncGizmoAttachment(); },
      setSlot(px) { slotPx = Number(px) || 240;
        if (vrm) { vrm.scene.position.y += framing.avatarSinkY || 0; pb.computeBustFraming(vrm, false); }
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
        pb.updatePropVisibility();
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
      getHumanoidFramingPoints: pb.getHumanoidFramingPoints,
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
        pb.disposeVrmOnly();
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
