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
    const rawClipRt = C.clipV2?.createRuntime(pack, loadCancel.signal, options) || C.vrmClip?.createPackClipRuntime(pack, loadCancel.signal) || null;
    const clipRt = rawClipRt ? {
      ...rawClipRt,
      sync(...args) {
        if (syncMixerFaultLatch()) return null;
        return rawClipRt.sync(...args);
      },
      setMixerState(state) {
        if (syncMixerFaultLatch()) return;
        return rawClipRt.setMixerState?.(state);
      }
    } : null;
    let clipRig, clipContext, clipBoneBaseline = null;
    function captureClipBoneBaseline(vrm) {
      if (!vrm?.humanoid) return null;
      const poseSet = new Set(C.vrmAvatar?.POSE_BONES || []);
      const names = new Set(["hips", "spine", "chest", "upperChest", "neck", "head", "jaw", "leftEye", "rightEye"]);
      for (const name of Object.keys(vrm.humanoid.humanBones || {})) names.add(name);
      const entries = [];
      for (const name of names) {
        const node = vrm.humanoid.getNormalizedBoneNode?.(name);
        if (!node) continue;
        const pos = name === "hips" && node.position ? [node.position.x, node.position.y, node.position.z] : null;
        const quat = !poseSet.has(name) && node.quaternion ? [node.quaternion.x, node.quaternion.y, node.quaternion.z, node.quaternion.w] : null;
        if (pos || quat) entries.push({ node, pos, quat });
      }
      return entries;
    }
    function restoreClipBoneBaseline() {
      if (!clipBoneBaseline) return;
      for (let i = 0; i < clipBoneBaseline.length; i++) {
        const { node, pos, quat } = clipBoneBaseline[i];
        if (pos && node.position) node.position.set(pos[0], pos[1], pos[2]);
        if (quat && node.quaternion) node.quaternion.set(quat[0], quat[1], quat[2], quat[3]);
      }
      clipBoneBaseline = null;
    }
    function disposeClipRig() {
      try { clipRig?.dispose?.(); } catch (_) { /* ignore */ }
      clipRig = null;
      clipContext = null;
      restoreClipBoneBaseline();
    }
    const clipFrameHooks = { onMark: options.onClipMark, legacy: { resolveFingers: undefined } };
    const exprCtrl = new VrmExpressionController(pack?.expressionMap);
    const speech = C.vrmSpeech.createHost({ exprCtrl, options, getElapsed: () => S.elapsed });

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
      props: null,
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
      clipTriggerSeq: 0,
      mixerState: null,
      gaze: { x: 0, y: 0 },
      vp: null,
      avatar: null,
      headCrown: null // { node, local, scratch, source, samples } per VRM load
    };

    let spawnBase = null, spawnOwnerKey = null;
    S.spawns = C.vrmSpawn?.create({ getThree: () => S.runtime?.THREE, getScene: () => S.scene, getCamera: () => S.camera, getPack: () => S.pack, anchorInto: (n, p, q) => !!clipRig?.anchorInto?.(n, p, q), getOwner: () => spawnOwnerKey, wake: () => C.wakeStage?.() });
    clipRt?.setSpawnSink?.(e => { C.stateMachine?.recordSpawn?.(e, "mixer"); S.spawns?.fromMixer(e); });

    let cachedModel = null; // { key, buffer } retained across WebGL context loss
    let modelFetchPromise = null, loadEpoch = 0;
    let modelFetchCount = 0, framesRendered = 0;
    let lastSeconds = 0;
    let pendingAccent = null, pendingMood = null;
    let pendingInitialRid = "", pendingSessionSwitch = null, pendingUpdatePathActive = null, pendingSessionSwitchCb = null;
    let ridObserver = null, vrmLease = null, lastSyncedRid = "";
    let listenersCancel = null;
    let visDocRef = null;
    const CLIP_WARN_COOLDOWN_MS = 5000;
    const CLIP_WARN_MAX_ENTRIES = 64;
    const clipWarnAt = new Map();
    let mixerFault = null;

    function nowMs() {
      return typeof performance !== "undefined" && typeof performance.now === "function"
        ? performance.now()
        : Date.now();
    }

    function warnClipWithCooldown(fingerprint, prefix, error) {
      const now = nowMs();
      const prev = clipWarnAt.get(fingerprint);
      if (prev !== undefined && now - prev.at < CLIP_WARN_COOLDOWN_MS) {
        prev.suppressed++;
        return false;
      }
      const suppressed = prev ? prev.suppressed : 0;
      if (clipWarnAt.size >= CLIP_WARN_MAX_ENTRIES) {
        for (const [k, entry] of clipWarnAt) {
          if (now - entry.at >= CLIP_WARN_COOLDOWN_MS) clipWarnAt.delete(k);
        }
        if (clipWarnAt.size >= CLIP_WARN_MAX_ENTRIES) clipWarnAt.delete(clipWarnAt.keys().next().value);
      }
      clipWarnAt.set(fingerprint, { at: now, suppressed: 0 });
      const msg = error instanceof Error ? (error.message || String(error)) : String(error);
      const suffix = suppressed > 0 ? " (" + suppressed + " suppressed)" : "";
      if (typeof console !== "undefined") (console.warn || console.debug)?.call(console, prefix + suffix, msg, error);
      return true;
    }

    function stableValueSignature(val, seen) {
      if (val === null) return "null";
      const t = typeof val;
      if (t === "undefined") return "undef";
      if (t === "boolean" || t === "number" || t === "string") {
        if (t === "number" && Object.is(val, -0)) return "-0";
        return JSON.stringify(val);
      }
      if (t !== "object") return "[" + t + "]";
      if (!seen) seen = new Set();
      if (seen.has(val)) return "[cycle]";
      seen.add(val);
      try {
        if (Array.isArray(val)) {
          let out = "[";
          for (let i = 0; i < val.length; i++) {
            if (i > 0) out += ",";
            out += stableValueSignature(val[i], seen);
          }
          return out + "]";
        }
        const keys = Object.keys(val).sort();
        let out = "{";
        for (let i = 0; i < keys.length; i++) {
          const k = keys[i];
          if (i > 0) out += ",";
          out += JSON.stringify(k) + ":" + stableValueSignature(val[k], seen);
        }
        return out + "}";
      } finally {
        seen.delete(val);
      }
    }

    function currentClipFaultSignature() {
      const beat = S.activeBeatMeta?.playing?.entry?.priority === 62 ? S.activeBeatMeta.playing.beat : null;
      return [
        S.pack?.id || "",
        S.mixerState ? stableValueSignature(S.mixerState) : "classic",
        S.activeGesture || "",
        S.activePose || "",
        S.clipTriggerSeq || 0,
        beat ? stableValueSignature(beat) : ""
      ].join("|");
    }

    function syncMixerFaultLatch() {
      if (!mixerFault) return false;
      if (mixerFault.rev !== (S.pack?.rev || "") || mixerFault.sig !== currentClipFaultSignature()) {
        mixerFault = null;
        return false;
      }
      return true;
    }

    let lightingFrame = 0, lightingJob = null, lightingPending = false;
    function syncVrmResources() {
      vrmLease?.setResources({ raf: !S.disposed && vrmLease.isActive() && (lightingFrame || lightingJob) ? 1 : 0, timers: 0, listeners: 0 });
    }
    function cancelLighting() {
      lightingPending = false;
      lightingJob?.cancel?.();
      lightingJob = null;
      if (lightingFrame) cancelAnimationFrame(lightingFrame);
      lightingFrame = 0;
      syncVrmResources();
    }
    function redrawSceneLighting() {
      lightingPending = false;
      lightingJob = null;
      lightingFrame = 0;
      syncVrmResources();
      if (S.disposed || S.paused || S.docHidden || S.contextLost || !S.renderer || !S.vrm || S.container?.ownerDocument?.hidden || (vrmLease && !vrmLease.isActive())) return;
      const { rect, bounds } = vp.computeActiveScissorRect();
      vp.renderFrame(rect, bounds);
    }
    // Hidden tabs draw nothing; on wake the next render must not see a huge dt.
    function onVisibilityChange() {
      const hidden = !!(S.container?.ownerDocument || globalThis.document)?.hidden;
      if (hidden === S.docHidden) return;
      S.docHidden = hidden;
      if (hidden) cancelLighting();
      else lastSeconds = 0;
      vrmLease?.sync(hidden ? "hidden" : "visible");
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
    function syncDocRid() {
      const nextRid = readDocRid();
      if (nextRid && nextRid !== lastSyncedRid) rigApi.onSessionSwitch(nextRid, { source: "shell-rid" });
    }

    function disposeVrmOnly() {
      S.parseSeq = (S.parseSeq || 0) + 1;
      setScrollBounce(0);
      disposeClipRig();
      springStepper.clear();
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
      S.spawns?.reset();
      cancelLighting();
      disposeVrmOnly();
      if (forceLoss) S.pendingBreakout = null;
      vp.resetOnRendererDispose(forceLoss);
      if (S.props) {
        try { S.props.dispose(); } catch (_) { /* ignore */ }
        S.props = null;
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

    const springStepper = C.vrmSpring.createSpringStepper({ state: S });

    function renderClip(dt, kick, extra, velocity) {
      const engine = clipRt?.mixerEngine?.();
      if (!S.clipBase || !engine || !C.createClipRig) return false;
      const { THREE } = S.runtime;
      const look = S.vrm.lookAt;
      const prevLookAuto = look?.autoUpdate;
      if (syncMixerFaultLatch()) {
        disposeClipRig();
        try { S.clipBase.fallback(); } catch (_) { /* ignore */ }
        S.clipBase = null;
        try { clipRt?.stop?.(true); } catch (_) { /* ignore */ }
        if (look) look.target = S.lookTarget;
        exprCtrl.setClipTargets(null);
        exprCtrl.setClipReflexes(null);
        return false;
      }
      clipContext = { dt, kick };
      try {
        if (!clipRig) {
          clipBoneBaseline ||= captureClipBoneBaseline(S.vrm);
          clipRig = C.createClipRig(engine, {
          THREE, vrm: S.vrm, scene: S.scene, camera: S.camera, lookTarget: S.lookTarget,
          getProps: () => S.props?.getPropObjects?.(),
          getPropRestWorld: (n, p, q) => S.props?.getPropRestWorld?.(n, p, q),
          phoneScale: () => S.props?.getPhoneScale?.(),
          propPoint: (id, anchor, out) => S.props?.getPropAnchorWorld?.(THREE, id, anchor, out),
          framing: avatar.getCameraFraming,
          pose: bones => S.clipBase.follow(bones),
          afterPose(pose, deskIK) {
            S.clipBase.afterPose(pose, deskIK);
          },
          expressions(amounts, reflexes) {
            exprCtrl.setClipTargets(amounts.size ? Object.fromEntries(amounts) : null);
            exprCtrl.setClipReflexes(reflexes);
            avatar.stepEyeReflexes(clipContext.dt);
            speech.sample(clipContext.dt);
            exprCtrl.update(clipContext.dt);
          },
          spring(step) {
            if (step.reset) S.vrm.springBoneManager?.reset?.();
            const lookAt = S.vrm.lookAt;
            const auto = lookAt?.autoUpdate;
            if (lookAt) lookAt.autoUpdate = false;
            try {
              if (step.state === "off") {
                S.vrm.humanoid?.update?.();
                S.vrm.nodeConstraintManager?.update?.();
                S.vrm.expressionManager?.update?.();
              } else springStepper.update(step.dt, clipContext.kick);
            } finally { if (lookAt) lookAt.autoUpdate = auto; }
          },
          baseEyes() {
            avatar.applyEyeTarget(clipContext.dt);
          },
          finalEyes: () => avatar.applyDirectionalEyes(),
          eyes() {
            if (!S.vrm.lookAt?.autoUpdate) return;
            S.vrm.humanoid?.getRawBoneNode?.("head")?.updateWorldMatrix(true, false);
            S.lookTarget?.updateMatrixWorld(true);
            S.vrm.lookAt.update(clipContext.dt);
          },
          convergence(target, ownsPhone) {
            if (ownsPhone && target) avatar.convergePhoneEyes(1 - avatar.getDirectionalGazeWeight());
            S.vrm.lookAt?.applier?.expressions?.update();
          },
          eyeSmile: () => exprCtrl.applyEyeSmile()
        });
        }
        clipFrameHooks.legacy.resolveFingers = C.vrmIk?.resolveFingerSpec;
        const config = {
          targets: S.clipBase.targets, total: S.elapsed, dt,
          signals: {
            "mood.energy": Number.isFinite(pendingMood?.energy) ? pendingMood.energy : 0,
            "speech.amp": speech.getSample().amp || 0,
            "speech.env": speech.getSample().envelope || 0,
            "rail.vel": velocity,
            "rail.vel.smooth": extra?.railVelocitySmooth || velocity,
            "working.weight": 0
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
        const rev = S.pack?.rev || "";
        const sig = currentClipFaultSignature();
        const msg = error instanceof Error ? (error.message || String(error)) : String(error);
        mixerFault = { rev, sig, message: msg, at: nowMs() };
        warnClipWithCooldown("clip-fault|" + rev + "|" + sig + "|" + msg, "[companion-vrm] renderClip fault:", error);
        disposeClipRig();
        try { clipRt?.stop?.(true); } catch (_) { /* ignore */ }
        try { S.clipBase?.fallback?.(); } catch (_) { /* ignore */ }
        S.clipBase = null;
        if (look) {
          look.target = S.lookTarget;
          if (prevLookAuto !== undefined) look.autoUpdate = prevLookAuto;
        }
        exprCtrl.setClipTargets(null);
        exprCtrl.setClipReflexes(null);
        try { options.onClipError?.(error); } catch (cbError) {
          const cbMsg = cbError instanceof Error ? (cbError.message || String(cbError)) : String(cbError);
          warnClipWithCooldown("clip-error-cb|" + cbMsg, "[companion-vrm] onClipError callback failed:", cbError);
        }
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
      cancelLighting();
      let phaseAt = performance.now();
      springStepper.mark(phaseAt);
      const clampedDt = Math.min(Math.max(dt, 0.001), 0.1);
      const velocity = extra?.railVelocity || 0;
      const acceleration = extra?.railAcceleration || 0;
      // Keep rail scroll feedback strongly damped: a small transient in the
      // authored spring gravity, without a visible bob or rebound.
      const kick = C.clamp(velocity * 0.04 + acceleration * 0.05, -0.06, 0.06);
      // Pose, phone IK and LookAt evaluate against the rig's unshifted root.
      setScrollBounce(0);
      avatar.updatePoseAndLook(clampedDt, currentGaze, physics, extra);
      phaseAt = slowPhase("render.pose", phaseAt);
      if (!renderClip(clampedDt, kick, extra, velocity)) {
        exprCtrl.setClipReflexes(null);
        avatar.stepEyeReflexes(clampedDt);
        avatar.applyEyeTarget(clampedDt);
        avatar.applyDirectionalEyes();
        speech.sample(clampedDt);
        exprCtrl.update(clampedDt);
        springStepper.update(clampedDt, kick);
        exprCtrl.applyEyeSmile();
      }
      S.spawns?.frame(clampedDt);
      phaseAt = slowPhase("render.vrm", phaseAt);
      const { rect: R, bounds, primaryBounds } = vp.computeActiveScissorRect();
      phaseAt = slowPhase("render.scissor", phaseAt);
      vp.renderFrame(R, bounds);
      phaseAt = slowPhase("render.draw", phaseAt);
      if (!S.container?.ownerDocument?.documentElement?.hasAttribute?.("data-companion-resizing")) avatar.maybeCalibrateHeadroom(R, bounds);
      vp.syncCharBoundsAfterRender(primaryBounds);
      vp.syncLaptopBoundsIfDirty();
      phaseAt = slowPhase("render.bounds", phaseAt);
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
    S.breakout = C.vrmActuators.createBreakoutActuator({ state: S });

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
      vrmLease = window.wsActivityLease?.register({
        owner: "companion-vrm",
        surface: "vrm-rig",
        releaseCondition: "document hidden, rig paused, or disposed",
        cancelScheduler: true,
        deferSync: true,
        isActive: () => !S.disposed && !S.paused,
        onActive({ reason }) { if (reason !== "init") syncDocRid(); syncVrmResources(); },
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
        if (S.paused || S.docHidden || S.container?.ownerDocument?.hidden || (vrmLease && !vrmLease.isActive()) || lightingFrame || lightingJob || !S.renderer || S.contextLost) return;
        if (window.wsWritePhase) {
          lightingPending = true;
          lightingJob = window.wsWritePhase(redrawSceneLighting, { owner: "companion-vrm", key: "lighting" });
          if (!lightingPending || !lightingJob?.queued) { lightingPending = false; lightingJob = null; }
        } else lightingFrame = requestAnimationFrame(redrawSceneLighting);
        syncVrmResources();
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
        vrmLease = null;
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
