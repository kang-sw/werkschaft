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
        S.props = C.createVrmCoLead({ THREE, scene: S.scene, camera: S.camera });
        if (pack?.calibration) S.props.setCalibration?.(pack.calibration);
        if (pendingInitialRid) S.props.syncInitialSession(pendingInitialRid);
        if (pendingUpdatePathActive !== null) S.props.setUpdatePathActive?.(pendingUpdatePathActive);
        if (pendingSessionSwitchCb !== null) S.props.setSessionSwitchCallback?.(pendingSessionSwitchCb);
        if (pendingSessionSwitch) {
          S.props.onSessionSwitch(pendingSessionSwitch.rid, pendingSessionSwitch.meta);
          pendingSessionSwitch = null;
        }
        if (pendingAccent !== null) S.props.setLaptopAccent(pendingAccent);
      }
      if (!S.breakout.hasPending) S.breakout.setManualMode(vp.getManualRenderMode());
      S.breakout.ready();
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

      const initialRid = readDocRid();
      if (initialRid) {
        lastSyncedRid = initialRid;
        pendingInitialRid = initialRid;
        S.props?.syncInitialSession(initialRid);
      }
      vrmLease?.dispose("remount");
      S.vrmLease = vrmLease = window.wsActivityLease?.register({
        owner: "companion-vrm",
        surface: "vrm-rig",
        releaseCondition: "document hidden, rig paused, or disposed",
        cancelScheduler: true,
        deferSync: true,
        isActive: () => !S.disposed && !S.paused,
        onActive({ reason }) { if (reason !== "init") syncDocRid(); vp.syncLightingResources(); },
        onSuspend() { cancelLighting(); }
      }) || null;
      if (typeof MutationObserver === "function" && doc?.documentElement) {
        try {
          ridObserver = new MutationObserver(() => {
            if (!S.disposed && (!vrmLease || vrmLease.isActive())) syncDocRid();
          });
          const ridOpts = { attributes: true, attributeFilter: ["data-rid"] };
          if (vrmLease) vrmLease.observe(ridObserver, doc.documentElement, ridOpts);
          else ridObserver.observe(doc.documentElement, ridOpts);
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
      vrmLease?.sync("init");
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
        S.rawPose = typeof pose === "string" && pose ? pose : "stand";
        S.rawGesture = typeof gesture === "string" && gesture ? gesture : null;
        const resolved = resolveScenario("", { pose, gesture, expression, prop: Array.isArray(props) ? props[0] : null }, pack);
        S.activePose = resolved.pose;
        S.activeGesture = resolved.gesture;
        S.activeExpression = resolved.expression;
        syncMixerFaultLatch();
        exprCtrl.setState(S.activeExpression);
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
        vp.requestLightingRedraw();
      },
      setGaze(next) {
        if (!next) return;
        S.gaze.x = C.clamp(Number.isFinite(next.x) ? next.x : 0, -1, 1);
        S.gaze.y = C.clamp(Number.isFinite(next.y) ? next.y : 0, -1, 1);
      },
      setLaptopAccent(hex) {
        pendingAccent = hex;
        return S.props ? S.props.setLaptopAccent(hex) : (C.vrmCoLeadMath?.normalizeHexColor(hex) || null);
      },
      setLaptopSeed(seed) { return S.props?.setLaptopSeed?.(seed) ?? null; },
      onSessionSwitch(sessionId, meta) {
        const rid = typeof sessionId === "string" ? sessionId.trim() : "";
        if (!rid) return S.props ? S.props.getCoLeadState() : null;
        lastSyncedRid = rid;
        if (vp.getRenderMode() !== "docked" || S.breakout.hasPending) rigApi.abortBreakout("session-switch");
        if (!S.props) {
          pendingSessionSwitch = { rid, meta };
          return {
            activeSessionId: rid,
            laptopAccent: C.vrmCoLeadMath?.sessionAccentForKey?.(rid)?.hex || null,
            swapped: false,
            dizzyTriggered: false
          };
        }
        return S.props.onSessionSwitch(rid, meta);
      },
      getCoLeadState() {
        return S.props ? S.props.getCoLeadState() : null;
      },
      setUpdatePathActive(flag) { pendingUpdatePathActive = flag === true; S.props?.setUpdatePathActive?.(pendingUpdatePathActive); },
      setSessionSwitchCallback(fn) { pendingSessionSwitchCb = typeof fn === "function" ? fn : null; S.props?.setSessionSwitchCallback?.(pendingSessionSwitchCb); },
      commitLaptopSwap(epoch) { return S.props?.commitLaptopSwap?.(epoch) ?? false; },
      setMixerState(state, breakoutAllowed = true) {
        if (!state) S.breakout.resetBreakoutDedupe();
        S.mixerState = state && typeof state === "object" ? state : null;
        if (syncMixerFaultLatch()) return;
        S.breakout.consume(S.mixerState?.breakout, breakoutAllowed && !S.paused && !S.docHidden);
        exprCtrl.setMixerReflex(S.mixerState?.reflex);
        const base = S.mixerState?.base || null;
        if (base !== spawnBase) { spawnBase = base; spawnOwnerKey = base ? [base.clip, base.section, base.startSec, base.endSec, base.seq].join("|") : null; }
        rawClipRt?.setMixerState?.(S.mixerState);
      },
      retryClipMixer() {
        const hadFault = !!mixerFault;
        mixerFault = null;
        if (hadFault && S.mixerState) rawClipRt?.setMixerState?.(S.mixerState);
        return hadFault;
      },
      spawn(e, o) { S.spawns?.spawn(e, o); },
      pop(s) { return S.spawns?.pop(s) ?? null; },
      clearSpawns(r) { S.spawns?.clear(r); },
      setClipMarkCallback(fn) { clipRt?.setMarkCallback?.(fn); },
      setMood(mood) {
        pendingMood = C.vrmMotion.normalizeMood(mood);
        return pendingMood;
      },
      getBreakoutState: () => S.breakout.getState(),
      triggerBreakout: (mode, spec) => S.breakout.trigger(mode, spec),
      abortBreakout: reason => S.breakout.abort(reason),
      resetBreakoutDedupe: () => S.breakout.resetBreakoutDedupe(),
      setViewport: vp.setViewport,
      setAnchorRect: vp.setAnchorRect,
      setRenderMode: vp.setRenderMode,
      setBleedPadding: vp.setBleedPadding,
      getRenderMode: vp.getRenderMode,
      getRenderMetrics: vp.getRenderMetrics,
      raycastAt: vp.raycastAt,
      resize: vp.resize,
      getCharacterBounds: vp.getCharacterBounds,
      getHeadAnchor: vp.getHeadAnchor,
      getLaptopBounds: vp.getLaptopBounds,
      pause() { S.paused = true; cancelLighting(); setScrollBounce(0); S.spawns?.clear("hide"); vrmLease?.sync("pause"); },
      resume() { S.paused = false; vrmLease?.sync("resume"); },
      isContextLost() { return S.contextLost; },
      isClipLoopActive() {
        const state = clipRt?.getState();
        // These default-pack loops are resting poses; phone/work/action loops
        // must keep their visible motion smooth even without new input edges.
        const resting = /^(?:std:motion\/)?(?:idle|idle_relaxed|sleepy|sleepy_deep)$/;
        return !!state && (state.layers || [state]).some(layer =>
          layer.loop && !layer.finished && !layer.holding && !layer.fadingOut &&
          layer.weight > 0 && !resting.test(layer.clip || layer.key));
      },
      isClipOneShotActive() { return !!(clipRt?.isOneShotActive?.() || avatar.isVrmaOneShotActive()); },
      setSpeechMouthDriver: speech.setSpeechMouthDriver,
      getSpeechMouthDriver: speech.getSpeechMouthDriver,
      startSpeech: speech.startSpeech,
      stopSpeech: speech.stopSpeech,
      isSpeaking: speech.isSpeaking,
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
          mixerFault: mixerFault ? { ...mixerFault } : null,
          spawns: S.spawns?.debugState(),
          activeSentinel: av.activeSentinel,
          surprisedStrategy: exprCtrl.surprisedStrategy,
          speech: {
            speaking: speech.isSpeaking(),
            driverName: speech.getSpeechMouthDriver()?.name || "custom",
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
          breakout: S.breakout.getState(),
          coLead: S.props ? S.props.debugState() : null,
          deskArmLock: av.deskArmLock,
          studio: S.studio ? S.studio.getState() : null,
          badge: S.badge ? S.badge.getDiagnostics() : null,
          fingerBoneCount: av.fingerBoneCount,
          headroomCalibPending: av.headroomCalibPending,
          materialStats: av.materialStats,
          slotPoints: S.runtime && S.vrm ? C.vrmStudio.measureSlotPoints(S.runtime.THREE, S.camera, S.vrm, S.props?.getPropObjects?.()) : null,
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
        exprCtrl.setMixerReflex(null);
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
        cancelLighting();
        vrmLease?.dispose("dispose");
        S.vrmLease = vrmLease = null;
        ridObserver?.disconnect();
        ridObserver = null;
        S.spawns?.dispose();
        clipRt?.dispose?.();
        mixerFault = null;
        clipWarnAt.clear();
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
    triggerGesture() { return false; },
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
