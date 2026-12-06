(function (C) {
  "use strict";

  // ============================================================================
  // Pure-VRM Companion Renderer Adapter (Coordinator)
  // ============================================================================
  // Mirrors the 2D rig seam consumed by dashboard-companion-stage.js and adds
  // only the WebGL/VRM lifecycle hooks required by the outer shell:
  //
  //   Properties:
  //     renderer: "vrm"
  //     width:    number (logical bust width, default 240)
  //     height:   number (logical bust height, default 280)
  //
  //   Stage-driven seam (identical to 2D C.makeRig):
  //     view(pose, gesture, expression, props) -> {
  //       pose, gesture, expression, props,
  //       handAnchor: [x, y], articulatedDrag: boolean, seat: number,
  //       bounds: [0, 0, 1, 1],
  //       render(seconds, gaze, physics, extra) -> void
  //     }
  //     prop(id, registry) -> { data, drawable: false, draw() {} }
  //     setPreset(id)      -> void (no-op for VRM)
  //     setWardrobe(next)  -> void (no-op for VRM)
  //     wardrobe()         -> null
  //
  //   VRM lifecycle & gesture extension seam:
  //     mount(container, options?) -> Promise<void>
  //     setGaze({ x, y })          -> void
  //     resize(width, height, dpr) -> void
  //     pause()                    -> void
  //     resume()                   -> void
  //     dispose()                  -> void
  //     resolveScenario(id, beat)  -> { id, mode, pose, gesture, expression, prop, stage }
  //     debugState()               -> read-only telemetry snapshot
  //     C.registerVrmGesture(name, handler) / C.unregisterVrmGesture(name)
  // ============================================================================

  const {
    BASE_FOV,
    LOGICAL_W,
    LOGICAL_H,
    BUILTIN_VRM_GESTURES,
    loadVrmRuntime
  } = C.vrmExprInternals;
  const { VrmExpressionController, resolveVrmScenario: resolveScenario } = C;

  let activeVrmRig = null;

  function slowPhase(op, start) {
    const end = performance.now();
    if (end - start > 16 && typeof WsJank !== "undefined" && WsJank) WsJank.stage?.("companion", op, start, end - start);
    return end;
  }

  function makeVrmRig(pack, options = {}) {
    const loadCancel = new AbortController();
    const clipRt = C.clipV2?.createRuntime(pack, loadCancel.signal, options) || C.vrmClip?.createPackClipRuntime(pack, loadCancel.signal) || null;
    let clipRig, clipContext;
    const clipFrameHooks = { onMark: options.onClipMark, legacy: { resolveFingers: undefined } };
    const exprCtrl = new VrmExpressionController(pack?.expressionMap);
    const silentSample = C.vrmSpeech?.SILENT_SAMPLE || { aa: 0, ih: 0, ou: 0, ee: 0, oh: 0, speaking: false, boundary: "" };

    const S = {
      pack,
      options,
      loadCancel,
      clipRt,
      exprCtrl,
      mounted: false,
      disposed: false,
      paused: false,
      docHidden: false,
      contextLost: false,
      container: null,
      canvasWrap: null,
      canvas: null,
      dissolveGrid: null,
      fxCanvas: null,
      fxCtx: null,
      overlay: null,
      runtime: null,
      renderer: null,
      scene: null,
      camera: null,
      vrm: null,
      coLead: null,
      studio: null,
      sceneLighting: null,
      badge: null,
      lookTarget: null,
      headPosVec: null,
      projHeadVec: null,
      palmProbe: null,
      palmSampler: null,
      projMeshBox: null,
      projCornerVec: null,
      raycaster: null,
      rayNdcVec: null,
      elapsed: 0,
      activePose: "stand",
      activeGesture: null,
      activeExpression: "idle",
      rawPose: "stand",
      rawGesture: null,
      activeBeatMeta: null,
      scrollBounceY: 0,
      pendingBreakout: null,
      clipTriggerSeq: 0,
      mixerState: null,
      gaze: { x: 0, y: 0 },
      vp: null,
      avatar: null,
      headCrown: null // { node, local, scratch, source, samples } per VRM load
    };

    let cachedModel = null; // { key, buffer } retained across WebGL context loss
    let modelFetchPromise = null, loadEpoch = 0;
    let modelFetchCount = 0, framesRendered = 0;
    let lastSeconds = 0;
    let pendingAccent = null, pendingCoLeadBeat = null, pendingWorkingDir = null, pendingHover = null, pendingPhoneState = null, pendingMood = null, pendingGesture = "";
    // Arrival order of the buffered gesture and phone state (0 = none).
    let pendingOrder = 0, pendingGestureOrder = 0, pendingPhoneOrder = 0;
    let pendingInitialRid = "", pendingSessionSwitch = null, pendingUpdatePathActive = null, pendingSessionSwitchCb = null;
    let ridObserver = null;
    let speechDriver = C.vrmSpeech?.createProceduralMouthDriver?.() || null;
    let lastSpeechSample = silentSample;
    let speechMouthOnly = false;
    let listenersCancel = null;
    let visDocRef = null;

    // Hidden tabs draw nothing; on wake the next render must not see a huge dt.
    function onVisibilityChange() {
      const hidden = !!(S.container?.ownerDocument || globalThis.document)?.hidden;
      if (hidden === S.docHidden) return;
      S.docHidden = hidden;
      if (hidden) {
        if (lightingFrame) cancelAnimationFrame(lightingFrame);
        lightingFrame = 0;
      } else {
        lastSeconds = 0;
      }
    }
    let lightingFrame = 0;

    function safeIsSpeaking() {
      if (!speechDriver) return false;
      try {
        return !!(typeof speechDriver.isActive === "function" ? speechDriver.isActive() : lastSpeechSample.speaking);
      } catch (_) {
        return false;
      }
    }

    function sampleSpeechDriver(dt) {
      if (!speechDriver || typeof speechDriver.sample !== "function") {
        lastSpeechSample = silentSample;
        exprCtrl.setSpeechSample(lastSpeechSample, speechMouthOnly);
        return;
      }
      try {
        const raw = speechDriver.sample(dt, S.elapsed * 1000);
        lastSpeechSample = C.vrmSpeech?.normalizeMouthSample ? C.vrmSpeech.normalizeMouthSample(raw) : (raw || silentSample);
      } catch (_) {
        lastSpeechSample = silentSample;
      }
      exprCtrl.setSpeechSample(lastSpeechSample, speechMouthOnly);
    }

    function bufferGesture(name) {
      pendingGesture = name;
      pendingGestureOrder = ++pendingOrder;
    }

    function setOverlay(text) {
      if (!S.overlay) return;
      S.overlay.textContent = text || "";
      S.overlay.hidden = !text;
    }

    function readDocRid() {
      const rootEl = S.container?.ownerDocument?.documentElement;
      if (!rootEl) return "";
      const fromData = rootEl.dataset?.rid;
      if (typeof fromData === "string" && fromData.trim()) return fromData.trim();
      if (typeof rootEl.getAttribute === "function") {
        const attr = rootEl.getAttribute("data-rid");
        if (typeof attr === "string" && attr.trim()) return attr.trim();
      }
      return "";
    }

    function disposeVrmOnly() {
      S.parseSeq = (S.parseSeq || 0) + 1;
      setScrollBounce(0);
      clipRig?.dispose();
      clipRig = null;
      springSnapshots.length = 0;
      avatar.disposeVrmState();
      // Unparent the CI pin first so deepDispose never frees its GPU resources.
      S.badge?.detach();
      if (S.vrm && S.scene && S.runtime) {
        S.scene.remove(S.vrm.scene);
        const dispose = C.vrmAvatar?.disposeVrmScene;
        if (dispose) dispose(S.vrm.scene, S.runtime.VRMUtils);
        else try { S.runtime.VRMUtils.deepDispose(S.vrm.scene); } catch (_) { /* ignore */ }
      }
      S.vrm = null;
      vp.resetVrmBounds();
    }

    function disposeRendererOnly(forceLoss) {
      if (lightingFrame) cancelAnimationFrame(lightingFrame);
      lightingFrame = 0;
      disposeVrmOnly();
      if (forceLoss) S.pendingBreakout = null;
      vp.resetOnRendererDispose(forceLoss);
      if (S.coLead) {
        try { S.coLead.dispose(); } catch (_) { /* ignore */ }
        S.coLead = null;
      }
      try { S.badge?.dispose(); } catch (_) { /* ignore */ }
      S.badge = null;
      try { S.studio?.dispose(); } catch (_) { /* ignore */ }
      S.studio = null;
      if (S.renderer) {
        try { S.renderer.dispose(); } catch (_) { /* ignore */ }
        if (forceLoss) {
          try { S.renderer.forceContextLoss(); } catch (_) { /* ignore */ }
        }
        S.renderer = null;
      }
      S.scene = null;
      S.camera = null;
      S.lookTarget = null;
      S.headPosVec = null;
      S.projHeadVec = null;
      S.palmProbe = null;
      S.palmSampler = null;
      S.projMeshBox = null;
      S.projCornerVec = null;
      S.raycaster = null;
      S.rayNdcVec = null;
      vp.resetScissorState();
    }

    const springSnapshots = [];

    function updateVrm(dt, kick) {
      const joints = kick && S.vrm.springBoneManager?.joints;
      if (!joints?.size) {
        S.vrm.update(dt);
        return;
      }
      let count = 0;
      try {
        for (const { settings } of joints) {
          const { gravityPower, gravityDir } = settings;
          const saved = springSnapshots[count] ?? (springSnapshots[count] = {});
          count++;
          saved.settings = settings;
          saved.power = gravityPower;
          saved.x = gravityDir.x;
          saved.y = gravityDir.y;
          saved.z = gravityDir.z;
          // Add a bounded impulse to the authored gravity vector.
          gravityDir.multiplyScalar(gravityPower);
          gravityDir.y += kick;
          gravityDir.z += kick * 0.35;
          settings.gravityPower = gravityDir.length();
          gravityDir.normalize();
        }
        S.vrm.update(dt);
      } finally {
        while (count) {
          const saved = springSnapshots[--count];
          saved.settings.gravityPower = saved.power;
          saved.settings.gravityDir.set(saved.x, saved.y, saved.z);
          saved.settings = null;
        }
      }
    }

    function renderClip(dt, kick, coState, extra, velocity) {
      const engine = clipRt?.mixerEngine?.();
      if (!S.clipBase || !engine || !C.createClipRig) return false;
      const { THREE } = S.runtime;
      const look = S.vrm.lookAt;
      clipContext = { dt, kick, coState };
      clipRig ||= C.createClipRig(engine, {
        THREE, vrm: S.vrm, scene: S.scene, camera: S.camera, lookTarget: S.lookTarget,
        getProps: () => S.coLead?.getPropObjects?.(),
        getPropRestWorld: name => S.coLead?.getPropRestWorld?.(name),
        phoneScale: () => S.coLead?.getPhoneScale?.(),
        propPoint: (id, anchor) => S.coLead?.getPropAnchorWorld?.(THREE, id, anchor),
        framing: avatar.getCameraFraming,
        pose: bones => S.clipBase.follow(bones),
        afterPose(pose) {
          S.clipBase.afterPose(pose);
        },
        expressions(amounts, reflexes) {
          exprCtrl.setClipTargets(amounts.size ? Object.fromEntries(amounts) : null);
          exprCtrl.setClipReflexes(reflexes);
          sampleSpeechDriver(clipContext.dt);
          exprCtrl.update(clipContext.dt);
        },
        spring(step) {
          const lookAt = S.vrm.lookAt;
          const auto = lookAt?.autoUpdate;
          if (lookAt) lookAt.autoUpdate = false;
          try {
            if (step.state === "off") {
              S.vrm.humanoid?.update?.();
              S.vrm.nodeConstraintManager?.update?.();
              S.vrm.expressionManager?.update?.();
            } else updateVrm(step.dt, clipContext.kick);
          } finally { if (lookAt) lookAt.autoUpdate = auto; }
        },
        baseEyes(target, saccade) {
          S.clipBase.baseEyes?.(saccade);
          if (!target && !S.scriptOwnsGaze && clipContext.coState?.phoneHoldW > 0.01) avatar.aimAtPhone(clipContext.coState.phoneGazeW);
        },
        eyes() {
          if (!S.vrm.lookAt?.autoUpdate) return;
          S.vrm.humanoid?.getRawBoneNode?.("head")?.updateWorldMatrix(true, false);
          S.lookTarget?.updateMatrixWorld(true);
          S.vrm.lookAt.update(clipContext.dt);
        },
        convergence(target, ownsPhone) {
          if (!ownsPhone) S.coLead?.syncPhoneToHand?.(S.palmSampler);
          if (ownsPhone && target) avatar.convergePhoneEyes(1);
          else if (!target && !S.scriptOwnsGaze && clipContext.coState?.phoneHoldW > 0.01) avatar.convergePhoneEyes(clipContext.coState.phoneGazeW);
          S.vrm.lookAt?.applier?.expressions?.update();
        },
        eyeSmile: () => exprCtrl.applyEyeSmile()
      });
      try {
        clipFrameHooks.legacy.resolveFingers = C.vrmIk?.resolveFingerSpec;
        const config = {
          targets: S.clipBase.targets, total: S.elapsed, dt,
          signals: {
            "mood.energy": Number.isFinite(coState?.mood?.energy) ? coState.mood.energy : 0,
            "speech.amp": lastSpeechSample.amp || 0,
            "speech.env": lastSpeechSample.envelope || 0,
            "rail.vel": velocity,
            "rail.vel.smooth": extra?.railVelocitySmooth || velocity,
            "working.weight": coState?.keyboardW || 0
          }
        };
        clipRig.frame(inputs => {
          const sources = clipRt.frame(dt, inputs, clipFrameHooks);
          const continuity = clipRt.continuity();
          config.continuity = continuity && {
            ...continuity, at: (t, frameInputs) => continuity.at(t, frameInputs, clipFrameHooks.legacy)
          };
          return sources;
        }, config);
        return true;
      } catch (error) {
        options.onClipError?.(error);
        clipRt.stop(true);
        S.clipBase.fallback();
        S.clipBase.baseEyes?.("auto");
        if (look) look.target = S.lookTarget;
        return false;
      }
    }

    function setScrollBounce(next) {
      if (next === S.scrollBounceY) return;
      if (S.vrm?.scene) S.vrm.scene.position.y += next - S.scrollBounceY;
      S.scrollBounceY = next || 0;
    }

    function renderTick(dt, currentGaze, physics, extra) {
      if (S.disposed || S.paused || S.docHidden || S.contextLost || !S.renderer || !S.scene || !S.camera || !S.vrm) return;
      if (lightingFrame) cancelAnimationFrame(lightingFrame);
      lightingFrame = 0;
      let phaseAt = performance.now();
      const clampedDt = Math.min(Math.max(dt, 0.001), 0.1);
      const velocity = extra?.railVelocity || 0;
      const acceleration = extra?.railAcceleration || 0;
      // Keep rail scroll feedback strongly damped: a small transient in the
      // authored spring gravity, without a visible bob or rebound.
      const kick = C.clamp(velocity * 0.04 + acceleration * 0.05, -0.06, 0.06);
      // Pose, phone IK and LookAt evaluate against the rig's unshifted root.
      setScrollBounce(0);
      const coState = avatar.updatePoseAndLook(clampedDt, currentGaze, physics, extra);
      phaseAt = slowPhase("render.pose", phaseAt);
      if (!renderClip(clampedDt, kick, coState, extra, velocity)) {
        exprCtrl.setClipReflexes(null);
        const syncPhone = S.palmSampler && typeof S.coLead?.syncPhoneToHand === "function";
        const held = syncPhone && !S.scriptOwnsGaze && coState?.phoneHoldW > 0.01;
        if (held) S.coLead.syncPhoneToHand(S.palmSampler);
        const look = S.vrm.lookAt;
        const rawHead = held && look?.autoUpdate && S.vrm.humanoid?.getRawBoneNode?.("head");
        sampleSpeechDriver(clampedDt);
        exprCtrl.update(clampedDt);
        if (rawHead && avatar.aimAtPhone(coState.phoneGazeW)) {
          // VRM.update transfers the posed normalized bones to the raw rig. LookAt
          // reads the raw head matrix, so flush it before evaluating the new target.
          look.autoUpdate = false;
          try { updateVrm(clampedDt, kick); } finally { look.autoUpdate = true; }
          rawHead.updateWorldMatrix(true, false);
          S.lookTarget.updateMatrixWorld(true);
          look.update(clampedDt);
          avatar.convergePhoneEyes(coState.phoneGazeW);
          look.applier?.expressions?.update();
        } else {
          updateVrm(clampedDt, kick);
        }
        exprCtrl.applyEyeSmile();
        if (syncPhone && !held) S.coLead.syncPhoneToHand(S.palmSampler);
      }
      phaseAt = slowPhase("render.vrm", phaseAt);
      const { rect: R, bounds, primaryBounds } = vp.computeActiveScissorRect();
      phaseAt = slowPhase("render.scissor", phaseAt);
      vp.renderFrame(R, bounds);
      phaseAt = slowPhase("render.draw", phaseAt);
      if (!S.container?.ownerDocument?.documentElement?.hasAttribute?.("data-companion-resizing")) avatar.maybeCalibrateHeadroom(R, bounds);
      vp.syncCharBoundsAfterRender(primaryBounds);
      vp.syncLaptopBoundsIfDirty();
      phaseAt = slowPhase("render.bounds", phaseAt);
      vp.renderDizzyFxOverlay(coState);
      slowPhase("render.fx", phaseAt);
      framesRendered++;
    }

    const vp = C.vrmViewport.create({ state: S });
    const avatar = C.vrmAvatar.create({
      state: S,
      disposeVrmOnly,
      setOverlay,
      readDocRid,
      renderTick
    });
    S.vp = vp;
    S.avatar = avatar;

    function initSceneAndRenderer(rt) {
      const { THREE } = rt;
      const anchorRect = vp.getAnchorRect();
      S.scene = new THREE.Scene();
      const camNear = C.vrmOverlayMath?.CAMERA_NEAR ?? 0.35;
      const camFar = C.vrmOverlayMath?.CAMERA_FAR ?? 12;
      S.camera = new THREE.PerspectiveCamera(BASE_FOV, anchorRect.width / Math.max(1, anchorRect.height), camNear, camFar);
      S.camera.position.set(0, 1.38, 1.85);
      S.lookTarget = new THREE.Object3D();
      S.headPosVec = new THREE.Vector3();
      S.projHeadVec = new THREE.Vector3();
      S.palmProbe = C.vrmStudio?.createPalmProbe?.(THREE, "left") || null;
      S.palmSampler = () => (S.palmProbe && S.vrm && C.vrmStudio.samplePalmProbe(S.vrm.humanoid, S.palmProbe) ? S.palmProbe : null);
      S.projMeshBox = typeof THREE.Box3 === "function" ? new THREE.Box3() : null;
      S.projCornerVec = typeof THREE.Vector3 === "function" ? new THREE.Vector3() : null;
      S.raycaster = typeof THREE.Raycaster === "function" ? new THREE.Raycaster() : null;
      S.rayNdcVec = typeof THREE.Vector2 === "function" ? new THREE.Vector2() : null;
      S.scene.add(S.lookTarget);

      S.renderer = new THREE.WebGLRenderer({
        canvas: S.canvas,
        alpha: true,
        antialias: true,
        powerPreference: "default"
      });
      S.renderer.outputColorSpace = THREE.SRGBColorSpace;
      S.renderer.toneMapping = THREE.NoToneMapping;
      S.renderer.shadowMap.enabled = false;
      S.renderer.setClearColor(0x000000, 0);

      // Theme-adaptive key/fill/rim + hemisphere studio lighting (live data-theme)
      // with a prop-only PMREM env; avatar MToon untouched.
      S.studio = C.vrmStudio?.createStudioLighting?.({ THREE, scene: S.scene, renderer: S.renderer }) || null;
      S.studio?.setSceneLightingOverride?.(S.sceneLighting);
      // Werkschaft CI lapel pin: raycast-fitted once per VRM load (avatar.js).
      S.badge = C.vrmBadge?.createBadgeController?.({ THREE }) || null;
      S.badge?.setCalibration(pack?.calibration);

      if (typeof C.createVrmCoLead === "function") {
        S.coLead = C.createVrmCoLead({ THREE, scene: S.scene, camera: S.camera });
        if (pack?.calibration) S.coLead.setCalibration?.(pack.calibration);
        if (clipRt) S.coLead.setSentinelDurations?.(clipRt.getDurations());
        S.coLead.setBreakoutState?.(vp.getManualRenderMode());
        if (pendingInitialRid) S.coLead.syncInitialSession(pendingInitialRid);
        if (pendingUpdatePathActive !== null) S.coLead.setUpdatePathActive?.(pendingUpdatePathActive);
        if (pendingSessionSwitchCb !== null) S.coLead.setSessionSwitchCallback?.(pendingSessionSwitchCb);
        if (pendingSessionSwitch) {
          S.coLead.onSessionSwitch(pendingSessionSwitch.rid, pendingSessionSwitch.meta);
          pendingSessionSwitch = null;
        }
        if (pendingAccent !== null) S.coLead.setLaptopAccent(pendingAccent);
        if (pendingWorkingDir !== null) S.coLead.setWorkingDirOverride?.(pendingWorkingDir);
        if (pendingCoLeadBeat !== null) S.coLead.setCoLeadBeat(pendingCoLeadBeat);
        if (pendingHover !== null) S.coLead.setHover(pendingHover);
        if (pendingMood !== null) S.coLead.setMood?.(pendingMood);
        // Replay buffered gesture and phone state in arrival order so neither
        // overwrites the other: a gesture that arrived before the latest phone
        // snapshot plays first and the snapshot settles the final posture.
        const gesture = pendingGesture;
        pendingGesture = "";
        if (gesture && pendingGestureOrder < pendingPhoneOrder) S.coLead.triggerGesture(gesture);
        if (pendingPhoneState !== null) S.coLead.setPhoneState(pendingPhoneState);
        if (gesture && pendingGestureOrder >= pendingPhoneOrder) S.coLead.triggerGesture(gesture);
        if (S.pendingBreakout) {
          const br = S.pendingBreakout;
          S.pendingBreakout = null;
          const next = S.coLead.triggerBreakout?.(br.mode, br.spec);
          vp.applyTriggeredRenderMode(next);
        }
      }

      vp.applyViewportResize(true);
    }

    async function mount(targetContainer, mountOptions = {}) {
      if (S.disposed || S.mounted) return;
      if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("vrm.mount", { reason: "mount" });
      S.mounted = true;
      S.container = targetContainer;
      vp.initMountViewport(mountOptions);

      const doc = S.container.ownerDocument || document;
      S.canvasWrap = doc.createElement("div");
      S.canvasWrap.className = "ws-companion-vrm-canvas-wrap";
      S.canvas = doc.createElement("canvas");
      S.canvas.className = "ws-companion-vrm-canvas";
      S.canvas.setAttribute("aria-hidden", "true");
      S.canvasWrap.append(S.canvas);

      S.dissolveGrid = doc.createElement("div");
      S.dissolveGrid.className = "ws-dissolve-grid";
      S.dissolveGrid.setAttribute("aria-hidden", "true");

      S.fxCanvas = doc.createElement("canvas");
      S.fxCanvas.className = "ws-companion-vrm-fx";
      S.fxCanvas.setAttribute("aria-hidden", "true");
      S.fxCanvas.hidden = true;
      if (S.fxCanvas.style) {
        Object.assign(S.fxCanvas.style, { position: "absolute", inset: "0", width: "100%", height: "100%", pointerEvents: "none", zIndex: "1" });
      }
      S.fxCtx = typeof S.fxCanvas.getContext === "function" ? S.fxCanvas.getContext("2d") : null;
      if (vp.getDimensions().overlayMode) { S.fxCanvas.width = S.fxCanvas.height = 0; } else vp.syncFxCanvasSize();

      S.overlay = doc.createElement("div");
      S.overlay.className = "ws-companion-vrm-overlay";
      S.overlay.hidden = true;

      S.container.replaceChildren(S.canvasWrap, S.dissolveGrid, S.fxCanvas, S.overlay);

      // Sync initial session ID silently (no swap animation) and observe shell data-rid changes.
      const initialRid = readDocRid();
      if (initialRid) {
        pendingInitialRid = initialRid;
        S.coLead?.syncInitialSession(initialRid);
      }
      if (typeof MutationObserver === "function" && doc?.documentElement) {
        try {
          ridObserver = new MutationObserver(() => {
            if (S.disposed) return;
            const nextRid = readDocRid();
            if (nextRid) rigApi.onSessionSwitch(nextRid, { source: "shell-rid" });
          });
          ridObserver.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-rid"] });
        } catch (_) {
          ridObserver = null;
        }
      }

      async function ensureCachedModel() {
        const cacheKey = (pack?.id || "") + ":" + (pack?.rev || "");
        if (cachedModel && cachedModel.key === cacheKey) return cachedModel;
        if (!modelFetchPromise) {
          modelFetchCount++;
          modelFetchPromise = C.fetchPackAsset(pack, pack.modelFile, loadCancel.signal)
            .then(fetched => {
              cachedModel = { key: (pack?.id || "") + ":" + fetched.rev, buffer: fetched.buffer };
              return cachedModel;
            })
            .finally(() => { modelFetchPromise = null; });
        }
        return modelFetchPromise;
      }

      async function loadAndParse(isRestore) {
        const myEpoch = ++loadEpoch;
        if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("vrm.loadStart", { reason: isRestore ? "contextRestored" : "mount", generation: myEpoch });
        try {
          if (!S.runtime) S.runtime = await loadVrmRuntime();
          if (S.disposed || S.contextLost || myEpoch !== loadEpoch) return;
          if (isRestore) {
            // Do not call forceContextLoss() on the newly restored canvas context.
            disposeRendererOnly(false);
          }
          if (!S.renderer) initSceneAndRenderer(S.runtime);
          const cached = await ensureCachedModel();
          if (S.disposed || S.contextLost || myEpoch !== loadEpoch) return;
          if (!S.renderer) initSceneAndRenderer(S.runtime);
          await avatar.parseVrmBuffer(cached.buffer);
        } catch (err) {
          if (!S.disposed && !S.contextLost && !loadCancel.signal.aborted && myEpoch === loadEpoch) {
            setOverlay(isRestore ? "VRM restore failed" : "VRM unavailable");
            if (!isRestore) options.onError?.(err);
          }
        }
      }

      listenersCancel = new AbortController();
      const sig = { signal: listenersCancel.signal };
      const visDoc = S.container.ownerDocument || globalThis.document;
      S.docHidden = !!visDoc?.hidden;
      visDoc?.addEventListener?.("visibilitychange", onVisibilityChange, sig);
      visDocRef = visDoc;
      S.canvas.addEventListener("webglcontextlost", event => {
        event.preventDefault();
        if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("vrm.contextLost", "webglcontextlost");
        S.parseSeq = (S.parseSeq || 0) + 1;
        S.contextLost = true;
        setOverlay("Paused");
        options.onContextLost?.();
      }, sig);
      S.canvas.addEventListener("webglcontextrestored", () => {
        if (S.disposed) return;
        if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("vrm.contextRestored", "webglcontextrestored");
        S.contextLost = false;
        setOverlay("");
        options.onContextRestored?.();
        loadAndParse(true);
      }, sig);

      clipRt?.warm?.();
      await loadAndParse(false);
    }

    const viewObj = {
      pose: "stand",
      gesture: null,
      expression: "idle",
      props: [],
      handAnchor: [LOGICAL_W * 0.5, LOGICAL_H * 0.62],
      articulatedDrag: false,
      seat: 1,
      bounds: [0, 0, 1, 1],
      render(seconds, currentGaze, physics, extra) {
        const dt = lastSeconds && seconds >= lastSeconds ? Math.max(0.001, seconds - lastSeconds) : 0.016;
        lastSeconds = seconds;
        S.activeBeatMeta = extra || null;
        if (currentGaze) {
          S.gaze.x = Number.isFinite(currentGaze.x) ? currentGaze.x : 0;
          S.gaze.y = Number.isFinite(currentGaze.y) ? currentGaze.y : 0;
        }
        renderTick(dt, S.gaze, physics, extra);
        return S.canvas;
      }
    };

    const rigApi = {
      renderer: "vrm",
      width: LOGICAL_W,
      height: LOGICAL_H,
      mount(targetContainer, mountOptions) {
        activeVrmRig = rigApi;
        return mount(targetContainer, mountOptions);
      },
      view(pose, gesture, expression, props) {
        const prevGesture = S.rawGesture;
        S.rawPose = typeof pose === "string" && pose ? pose : "stand";
        S.rawGesture = typeof gesture === "string" && gesture ? gesture : null;
        const resolved = resolveScenario("", { pose, gesture, expression, prop: Array.isArray(props) ? props[0] : null }, pack);
        S.activePose = resolved.pose;
        S.activeGesture = resolved.gesture;
        S.activeExpression = resolved.expression;
        exprCtrl.setState(S.activeExpression);
        if (S.rawGesture && S.rawGesture !== prevGesture && Object.hasOwn(BUILTIN_VRM_GESTURES, S.rawGesture)) {
          if (S.coLead) S.coLead.triggerGesture(S.rawGesture);
          else bufferGesture(S.rawGesture);
        }
        viewObj.pose = S.activePose;
        viewObj.gesture = S.activeGesture;
        viewObj.expression = S.activeExpression;
        viewObj.props = [];
        return viewObj;
      },
      prop() {
        return { data: null, drawable: false, draw() {} };
      },
      setSceneLighting(snapshot) {
        if (S.disposed) return;
        S.sceneLighting = snapshot ?? null;
        S.studio?.setSceneLightingOverride?.(S.sceneLighting);
        // A single redraw also covers paused and idle overlays without advancing
        // the clip mixer or spring state. Coalesce scene emissions within a frame.
        if (!lightingFrame && S.renderer && !S.contextLost) lightingFrame = requestAnimationFrame(function redrawSceneLighting() {
          lightingFrame = 0;
          if (S.disposed || S.contextLost || !S.renderer || !S.vrm || S.container?.ownerDocument?.hidden) return;
          const { rect, bounds } = vp.computeActiveScissorRect();
          vp.renderFrame(rect, bounds);
        });
      },
      setGaze(next) {
        if (!next) return;
        S.gaze.x = C.clamp(Number.isFinite(next.x) ? next.x : 0, -1, 1);
        S.gaze.y = C.clamp(Number.isFinite(next.y) ? next.y : 0, -1, 1);
      },
      setLaptopAccent(hex) {
        pendingAccent = hex;
        return S.coLead ? S.coLead.setLaptopAccent(hex) : (C.vrmCoLeadMath?.normalizeHexColor(hex) || null);
      },
      setLaptopSeed(seed) { return S.coLead?.setLaptopSeed?.(seed) ?? null; },
      onSessionSwitch(sessionId, meta) {
        const rid = typeof sessionId === "string" ? sessionId.trim() : "";
        if (!rid) return S.coLead ? S.coLead.getCoLeadState() : null;
        if (vp.getRenderMode() !== "docked" || S.pendingBreakout) rigApi.abortBreakout("session-switch");
        if (!S.coLead) {
          pendingSessionSwitch = { rid, meta };
          return {
            activeSessionId: rid,
            laptopAccent: C.vrmCoLeadMath?.sessionAccentForKey?.(rid)?.hex || null,
            swapped: false,
            dizzyTriggered: false
          };
        }
        return S.coLead.onSessionSwitch(rid, meta);
      },
      getCoLeadState() {
        return S.coLead ? S.coLead.getCoLeadState() : null;
      },
      setUpdatePathActive(flag) { pendingUpdatePathActive = flag === true; S.coLead?.setUpdatePathActive?.(pendingUpdatePathActive); },
      setSessionSwitchCallback(fn) { pendingSessionSwitchCb = typeof fn === "function" ? fn : null; S.coLead?.setSessionSwitchCallback?.(pendingSessionSwitchCb); },
      commitLaptopSwap(epoch) { return S.coLead?.commitLaptopSwap?.(epoch) ?? false; },
      setMixerState(state) { S.mixerState = state && typeof state === "object" ? state : null; clipRt?.setMixerState?.(S.mixerState); },
      setClipMarkCallback(fn) { clipRt?.setMarkCallback?.(fn); },
      setCoLeadBeat(beat) {
        pendingCoLeadBeat = beat;
        return S.coLead ? S.coLead.setCoLeadBeat(beat) : String(beat || "auto");
      },
      // QA seam: pin the laptop work side ("left" | "center" | "right"); null resumes the shuffle bag.
      setWorkingDirOverride(v) {
        pendingWorkingDir = C.vrmVariants?.normalizeVariant?.(v) ?? null;
        return S.coLead ? (S.coLead.setWorkingDirOverride?.(v) ?? null) : pendingWorkingDir;
      },
      setHover(flag) {
        pendingHover = flag;
        S.coLead?.setHover(flag);
      },
      triggerKnock(opts) {
        S.clipTriggerSeq++;
        return S.coLead ? S.coLead.triggerKnock(opts) : null;
      },
      triggerGesture(name) {
        if (!name) return false;
        S.clipTriggerSeq++;
        if (S.coLead) return S.coLead.triggerGesture(name);
        bufferGesture(String(name));
        return true;
      },
      setPhoneState(snap) {
        pendingPhoneState = snap || null;
        pendingPhoneOrder = ++pendingOrder;
        if (snap?.mood && typeof snap.mood === "object") pendingMood = snap.mood;
        if (!S.coLead && /^phone_/.test(pendingGesture)) {
          // A newer phone snapshot is authoritative over a buffered phone
          // gesture (a stale pickup must not replay over a putdown).
          pendingGesture = "";
        }
        return S.coLead ? S.coLead.setPhoneState(snap) : null;
      },
      setMood(mood) {
        pendingMood = mood || null;
        return S.coLead ? S.coLead.setMood?.(mood) : (C.vrmMotion?.normalizeMood?.(mood) || null);
      },
      triggerBreakout(mode, spec) {
        const norm = mode === "bleed" || mode === "roam" ? mode : "docked";
        if (!S.coLead) {
          if (norm === "docked") {
            S.pendingBreakout = null;
            if (vp.getRenderMode() !== "docked") rigApi.abortBreakout(spec?.reason || "docked");
            return "docked";
          }
          // Buffer timed breakouts until coLead mounts instead of polluting
          // renderMode (which initSceneAndRenderer passes to setManualMode).
          S.pendingBreakout = {
            mode: norm,
            spec: spec && typeof spec === "object" ? { ...spec } : undefined
          };
          return vp.getRenderMode();
        }
        S.pendingBreakout = null;
        vp.setManualRenderMode("docked");
        const next = S.coLead.triggerBreakout?.(mode, spec) ?? "docked";
        vp.applyTriggeredRenderMode(next);
        return next || "docked";
      },
      abortBreakout(reason) {
        const hadPending = !!S.pendingBreakout;
        S.pendingBreakout = null;
        vp.setManualRenderMode("docked");
        const was = S.coLead ? !!S.coLead.abortBreakout?.(reason) : false;
        return vp.abortBreakoutViewport(was, hadPending);
      },
      setViewport: vp.setViewport,
      setAnchorRect: vp.setAnchorRect,
      setRenderMode(mode) {
        S.pendingBreakout = null;
        return vp.setRenderMode(mode);
      },
      setBleedPadding: vp.setBleedPadding,
      getRenderMode: vp.getRenderMode,
      getRenderMetrics: vp.getRenderMetrics,
      raycastAt: vp.raycastAt,
      resize: vp.resize,
      getCharacterBounds: vp.getCharacterBounds,
      getHeadAnchor: vp.getHeadAnchor,
      getLaptopBounds: vp.getLaptopBounds,
      pause() { S.paused = true; setScrollBounce(0); },
      resume() { S.paused = false; },
      isContextLost() { return S.contextLost; },
      isClipOneShotActive() { return !!(clipRt?.isOneShotActive?.() || avatar.isVrmaOneShotActive()); },
      setSpeechMouthDriver(driver) {
        try { speechDriver?.stop?.(); } catch (_) { /* ignore */ }
        speechMouthOnly = false;
        lastSpeechSample = silentSample;
        exprCtrl.setSpeechSample(lastSpeechSample);
        if (driver == null) {
          speechDriver = C.vrmSpeech?.createProceduralMouthDriver?.() || null;
          return speechDriver;
        }
        if (C.vrmSpeech?.isValidMouthDriver ? C.vrmSpeech.isValidMouthDriver(driver) : typeof driver.sample === "function") {
          speechDriver = driver;
          return speechDriver;
        }
        return null;
      },
      getSpeechMouthDriver() {
        return speechDriver;
      },
      startSpeech(text, speechOpts) {
        if (!speechDriver) speechDriver = C.vrmSpeech?.createProceduralMouthDriver?.() || null;
        if (!speechDriver) return false;
        try { speechDriver.start?.(text, speechOpts); } catch (_) { return false; }
        speechMouthOnly = speechOpts?.mouthOnly === true;
        const active = safeIsSpeaking();
        if (active) options.onSpeechStart?.();
        return active;
      },
      stopSpeech() {
        try { speechDriver?.stop?.(); } catch (_) { /* ignore */ }
        speechMouthOnly = false;
        lastSpeechSample = silentSample;
        exprCtrl.setSpeechSample(lastSpeechSample);
        options.onSpeechStop?.();
      },
      isSpeaking() {
        return safeIsSpeaking();
      },
      setPreset() {},
      setWardrobe() {},
      wardrobe() { return null; },
      resolveScenario: (id, beat) => resolveScenario(id, beat, pack),
      debugState() {
        const av = avatar.getDebugFields();
        const activeClip = clipRt ? clipRt.getState() : null;
        return {
          loaded: !!S.vrm,
          vrmVersion: exprCtrl.version,
          isVrm0: av.isVrm0,
          pose: S.activePose,
          gesture: S.activeGesture,
          expression: S.activeExpression,
          prop: null,
          activeVrmaKey: av.activeVrmaKey,
          activeClip,
          layers: activeClip?.layers || [],
          activeSentinel: av.activeSentinel,
          surprisedStrategy: exprCtrl.surprisedStrategy,
          speech: {
            speaking: safeIsSpeaking(),
            driverName: speechDriver?.name || "custom",
            visemes: exprCtrl.getVisemeWeights(),
            attenuation: exprCtrl.lastVisemeAttenuation,
            speechBlink: exprCtrl.lastSpeechBlink,
            blinkWeight: exprCtrl.weights.get(exprCtrl.resolveAlias("blink")) ?? 0,
            resolvedVisemes: exprCtrl.getResolvedVisemeKeys()
          },
          framing: av.framing,
          projectedBounds: vp.getCharacterBounds(),
          headAnchor: vp.getHeadAnchor(),
          headCrown: av.headCrown,
          laptopBounds: vp.getLaptopBounds(),
          renderMetrics: rigApi.getRenderMetrics(),
          coLead: S.coLead ? S.coLead.debugState() : null,
          deskArmLock: av.deskArmLock,
          studio: S.studio ? S.studio.getState() : null,
          badge: S.badge ? S.badge.getDiagnostics() : null,
          fingerBoneCount: av.fingerBoneCount,
          headroomCalibPending: av.headroomCalibPending,
          materialStats: av.materialStats,
          slotPoints: S.runtime && S.vrm ? C.vrmStudio.measureSlotPoints(S.runtime.THREE, S.camera, S.vrm, S.coLead?.getPropObjects?.()) : null,
          contextLost: S.contextLost,
          paused: S.paused,
          disposed: S.disposed,
          framesRendered,
          modelFetchCount,
          drawCalls: S.renderer?.info?.render?.calls ?? 0,
          triangles: S.renderer?.info?.render?.triangles ?? 0
        };
      },
      dispose() {
        if (S.disposed) return;
        S.disposed = true;
        S.parseSeq = (S.parseSeq || 0) + 1;
        S.sceneLighting = null;
        S.mixerState = null;
        pendingSessionSwitchCb = null;
        rigApi.stopSpeech();
        if (activeVrmRig === rigApi) activeVrmRig = null;
        loadEpoch++;
        loadCancel.abort();
        listenersCancel?.abort();
        listenersCancel = null;
        visDocRef?.removeEventListener?.("visibilitychange", onVisibilityChange);
        visDocRef = null;
        S.docHidden = false;
        ridObserver?.disconnect();
        ridObserver = null;
        clipRt?.dispose?.();
        disposeRendererOnly(true);
        cachedModel = null;
        modelFetchPromise = null;
        if (S.container) S.container.replaceChildren();
        S.container = S.canvasWrap = S.canvas = S.dissolveGrid = S.fxCanvas = S.fxCtx = S.overlay = null;
      }
    };
    return rigApi;
  }

  Object.assign(C, {
    makeVrmRig,
    setLaptopAccent(hex) { return activeVrmRig?.setLaptopAccent?.(hex) ?? null; },
    // QA seam: show a specific deterministic laptop look (chassis/colorway/stickers).
    setLaptopSeed(seed) { return activeVrmRig?.setLaptopSeed?.(seed) ?? null; },
    onSessionSwitch(sessionId, meta) { return activeVrmRig?.onSessionSwitch?.(sessionId, meta) ?? null; },
    getCoLeadState() { return activeVrmRig?.getCoLeadState?.() ?? null; },
    setCoLeadBeat(beat) { return activeVrmRig?.setCoLeadBeat?.(beat) ?? null; },
    setWorkingDirOverride(v) { return activeVrmRig?.setWorkingDirOverride?.(v) ?? null; },
    setVrmHover(flag) { activeVrmRig?.setHover?.(flag); },
    triggerKnock(opts) { return activeVrmRig?.triggerKnock?.(opts) ?? null; },
    triggerGesture(name) { return activeVrmRig?.triggerGesture?.(name) ?? false; },
    setPhoneState(snap) { return activeVrmRig?.setPhoneState?.(snap) ?? null; },
    setSpeechMouthDriver(driver) { return activeVrmRig?.setSpeechMouthDriver?.(driver) ?? null; },
    getSpeechMouthDriver() { return activeVrmRig?.getSpeechMouthDriver?.() ?? null; },
    startSpeech(text, speechOpts) { return activeVrmRig?.startSpeech?.(text, speechOpts) ?? false; },
    stopSpeech() { activeVrmRig?.stopSpeech?.(); },
    isSpeaking() { return activeVrmRig?.isSpeaking?.() ?? false; },
    setVrmRenderMode(mode) { return activeVrmRig?.setRenderMode?.(mode) ?? "docked"; },
    setVrmBleedPadding(pad) { return activeVrmRig?.setBleedPadding?.(pad) ?? null; },
    getVrmRenderMetrics() { return activeVrmRig?.getRenderMetrics?.() ?? null; },
    setCompanionMood(mood) { return activeVrmRig?.setMood?.(mood) ?? null; },
    triggerVrmBreakout(mode, spec) { return activeVrmRig?.triggerBreakout?.(mode, spec) ?? "docked"; },
    abortVrmBreakout(reason) { return activeVrmRig?.abortBreakout?.(reason) ?? false; },
    raycastVrmAt(x, y) { return activeVrmRig?.raycastAt?.(x, y) ?? null; }
  });
})(window.WsCompanion);
