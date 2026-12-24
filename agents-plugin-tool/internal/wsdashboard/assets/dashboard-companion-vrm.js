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

    const cancelLighting = () => vp.cancelLighting();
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
          convergence(target, ownsPhone, _time, phoneGazeWeight) {
            if (ownsPhone && target) avatar.convergePhoneEyes((1 - avatar.getDirectionalGazeWeight()) * phoneGazeWeight);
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

