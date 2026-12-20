(function (C) {
  "use strict";
  const NEUTRAL_POSE_ARGS = Object.freeze({
    elapsed: 0, typingWeight: 0, glanceWeight: 0, sleepyWeight: 0,
    reactionWeight: 0, workingWeight: 0, tiltDir: 1, headYaw: 0, headPitch: 0
  });
  const EXPR_ALIAS_MAP = Object.freeze({
    happy: Object.freeze(["happy", "joy"]),
    relaxed: Object.freeze(["relaxed", "fun"]),
    sad: Object.freeze(["sad", "sorrow"]),
    angry: Object.freeze(["angry"]),
    surprised: Object.freeze(["surprised", "Surprised", "Fcl_ALL_Surprised", "oh", "o"]),
    oo: Object.freeze(["surprised", "Surprised", "Fcl_ALL_Surprised", "oh", "o"]),
    blink: Object.freeze(["blink"]),
    half_lid: Object.freeze(["blink"]),
    wink: Object.freeze(["blinkLeft", "Blink_L", "blinkRight", "Blink_R"]),
    neutral: Object.freeze(["neutral"])
  });
  let cachedNeutralBase = null;

  function getNeutralBaseTargets() {
    if (!cachedNeutralBase) {
      cachedNeutralBase = C.vrmCoLeadPose?.computeCoLeadTargets
        ? C.vrmCoLeadPose.computeCoLeadTargets(NEUTRAL_POSE_ARGS)
        : {};
    }
    return cachedNeutralBase;
  }

  function createExpressions(exprAvailable, exprMap) {
    function resolveExprAlias(key) {
      if (Object.hasOwn(exprMap, key) && exprAvailable.has(exprMap[key])) return exprMap[key];
      if (exprAvailable.has(key)) return key;
      const list = EXPR_ALIAS_MAP[key];
      if (!list) return null;
      for (let i = 0; i < list.length; i++) if (exprAvailable.has(list[i])) return list[i];
      return null;
    }

    function applyExpressions(vrm, exprObj) {
      const mgr = vrm?.expressionManager;
      if (!mgr) return;
      for (const name of exprAvailable) mgr.setValue(name, 0);
      if (!exprObj) {
        const kN = resolveExprAlias("neutral");
        if (kN) mgr.setValue(kN, 1);
        return;
      }
      for (const k in exprObj) {
        if (!Object.hasOwn(exprObj, k)) continue;
        const val = Math.min(1, Math.max(0, Number(exprObj[k]) || 0));
        if (val <= 0.001) continue;
        if (k === "half_lid") {
          const kb = resolveExprAlias("blink");
          if (kb) mgr.setValue(kb, Math.max(mgr.getValue?.(kb) || 0, val * 0.55));
          continue;
        }
        const resolved = resolveExprAlias(k);
        if (resolved) mgr.setValue(resolved, val);
      }
    }

    return applyExpressions;
  }

  function createClip(options) {
    const { vrm, THREE } = options;
    let loaded, playback, rig, eyeSmile = [];
    vrm.scene.traverse(node => {
      const index = node.morphTargetDictionary?.Fcl_EYE_Joy;
      if (Number.isInteger(index) && node.morphTargetInfluences) eyeSmile.push([node.morphTargetInfluences, index]);
    });
    let joy = 0, phoneGaze, phoneOwned = false, faceCtrl, eyeActuator, breakoutActuator;
    const EMPTY_SOURCES = [];
    const liveLegacy = { resolveFingers: null };
    const liveHooks = { scrub: false, legacy: liveLegacy };
    const liveContinuity = { periodic: false, key: null, inputs: null, time: 0, duration: 0, loop: null, at: null };
    const liveFrameOpts = { total: 0, dt: 0, scrub: false, targets: null, continuity: null };
    let liveAsset = null, liveDt = 0;
    const liveSampleFn = inputs => liveAsset.frame(liveDt, inputs, liveHooks) || EMPTY_SOURCES;
    return {
      sample(asset, total, dt) {
        const isMixer = !!asset && asset.kind === "layered-mixer" && typeof asset.frame === "function";
        if (!asset || (!isMixer && asset.document?.schema !== C.clipV2.schema)) {
          breakoutActuator = null;
          return;
        }
        if (!isMixer && loaded?.kind === "layered-mixer" && typeof loaded.active === "function" && loaded.active()) return;
        if (loaded !== asset) {
          rig?.dispose();
          breakoutActuator = null;
          loaded = asset;
          playback = isMixer ? null : asset.engine.createPlayback(asset.program);
          rig = C.createClipRig(asset.engine, {
            ...options,
            expressions(amounts, reflexes, time) {
              const isMixer = loaded?.kind === "layered-mixer";
              const fallbackExpr = isMixer ? loaded.expression() : null;
              const values = amounts.size ? Object.fromEntries(amounts) : null;
              if (isMixer) {
                if (!faceCtrl) {
                  faceCtrl = new C.VrmExpressionController(options.expressionMap);
                  faceCtrl.attach(vrm);
                  eyeActuator = C.vrmActuators.createEyeActuator();
                }
                const state = fallbackExpr || "idle";
                if (faceCtrl.currentState !== state) faceCtrl.setState(state);
                const reflex = loaded.reflex();
                if (faceCtrl.mixerReflex !== reflex) faceCtrl.setMixerReflex(reflex);
                faceCtrl.setClipTargets(values);
                faceCtrl.setClipReflexes(reflexes);
                const eyes = eyeActuator.step(time.dt, faceCtrl.resolvedReflex("blink"), faceCtrl.resolvedReflex("saccade"));
                faceCtrl.setBlinkPulse(eyes.blink);
                faceCtrl.update(time.dt);
              } else {
                options.expressions?.(vrm, values);
              }
              for (const [weights, index] of eyeSmile) weights[index] = 0;
              const blink = reflexes.get("blink");
              const resolvedBlink = blink === "on" || blink === "off" ? blink : isMixer ? faceCtrl.resolvedReflex("blink") : "on";
              joy = resolvedBlink === "off" ? 0 : (values?.happy || 0) * 0.6;
            },
            spring({ dt, reset, settleTicks, state }) {
              const gaze = vrm.lookAt;
              const auto = gaze?.autoUpdate;
              if (gaze) gaze.autoUpdate = false;
              try {
                if (state === "off") {
                  vrm.humanoid?.update?.();
                  vrm.expressionManager?.update?.();
                  return;
                }
                vrm.update(0);
                if (reset) vrm.springBoneManager?.reset?.();
                for (let i = 0; i < settleTicks; i++) vrm.update(1 / 60);
                if (!settleTicks && dt > 0) vrm.update(dt);
              } finally { if (gaze) gaze.autoUpdate = auto; }
            },
            baseEyes() {
              const position = options.lookTarget?.position;
              if (!position) return;
              const gaze = loaded?.kind === "layered-mixer" ? loaded.gaze() : null;
              let point;
              if (gaze === "camera" && options.camera?.getWorldPosition) {
                options.camera.getWorldPosition(position);
              } else if (typeof gaze === "string" && gaze.startsWith("prop:") &&
                (point = options.propPoint?.(gaze.slice(5), "screen") || options.propPoint?.(gaze.slice(5), "grip") || options.getPropRestWorld?.(gaze.slice(5))?.pos)) {
                if (Array.isArray(point)) position.set(point[0], point[1], point[2]);
                else position.copy(point);
              } else {
                const head = vrm.humanoid?.getNormalizedBoneNode("head");
                if (head) head.getWorldPosition(position); else position.set(0, 0, 0);
                position.z += 1.4;
              }
              if (loaded?.kind === "layered-mixer" && eyeActuator) {
                position.x += Math.sin(eyeActuator.state.saccadeYaw) * 1.4;
                position.y += Math.sin(eyeActuator.state.saccadePitch) * 1.4;
              }
            },
            eyes(_target, _weight, _saccade, time) {
              const target = options.lookTarget;
              if (!target || !vrm.lookAt) return;
              vrm.humanoid?.getRawBoneNode?.("head")?.updateWorldMatrix(true, false);
              target.updateMatrixWorld(true);
              vrm.lookAt.update(time.dt);
              vrm.lookAt.applier?.expressions?.update();
            },
            convergence: (_target, ownsPhone, _time, phoneGazeWeight) => {
              phoneOwned = ownsPhone;
              if (!ownsPhone || !options.lookTarget) return;
              phoneGaze ||= C.vrmPhoneTap?.createPhoneGaze(THREE);
              phoneGaze?.convergeEyes(vrm, options.lookTarget, phoneGazeWeight);
            },
            eyeSmile() {
              for (const [weights, index] of eyeSmile) weights[index] = Math.max(weights[index], joy);
            }
          });
        }
        if (isMixer) {
          const safeDt = Number.isFinite(dt) && dt > 0 ? dt : 0;
          const targets = getNeutralBaseTargets();
          liveLegacy.resolveFingers = C.vrmIk?.resolveFingerSpec;
          liveAsset = asset;
          liveDt = safeDt;
          const cont = typeof asset.continuity === "function" ? asset.continuity() : null;
          if (cont) {
            liveContinuity.periodic = cont.periodic;
            liveContinuity.key = cont.key;
            liveContinuity.inputs = targets;
            liveContinuity.time = cont.time;
            liveContinuity.duration = cont.duration;
            liveContinuity.loop = cont.loop;
            liveContinuity.at = cont.at;
            liveFrameOpts.continuity = liveContinuity;
          } else {
            liveFrameOpts.continuity = null;
          }
          liveFrameOpts.total = total;
          liveFrameOpts.dt = safeDt;
          liveFrameOpts.targets = targets;
          rig.frame(liveSampleFn, liveFrameOpts);
          const breakout = loaded.breakout?.();
          if (!breakout) breakoutActuator = null;
          else {
            breakoutActuator ||= C.vrmActuators.createBreakoutActuator();
            breakoutActuator.consume(breakout, true);
            breakoutActuator.step(safeDt);
            breakoutActuator.applyPose(vrm, String(vrm.meta?.metaVersion ?? "") === "0");
          }
          vrm.scene.updateMatrixWorld(true);
          return;
        }
        const legacy = { resolveFingers: C.vrmIk?.resolveFingerSpec };
        // Preview fixes signals and neutral clock inputs, so reactive clips can replay canonically here.
        rig.frame(inputs => playback.eval(total, inputs, { scrub: true, legacy }).sources, {
          total, dt, scrub: true, targets: getNeutralBaseTargets(),
          continuity: {
            periodic: playback.periodic, key: playback, inputs: getNeutralBaseTargets(), time: total, duration: playback.info.duration / 1000,
            loop: Array.isArray(playback.info.loop) ? playback.info.loop.map(t => t / 1000) : null,
            at: (t, inputs) => playback.eval(t, inputs, { scrub: true, legacy }).sources
          }
        });
        vrm.scene.updateMatrixWorld(true);
      },
      anchorInto: (name, pos, quat) => rig?.anchorInto(name, pos, quat) || false,
      // Scene-mounted clip-rig props only (ws-clip-coffee when created);
      // forwards the rig getter without forcing lazy creation.
      getPropObjects: () => rig?.getPropObjects?.() || [],
      ownsPhone: () => phoneOwned,
      authorFrame() { return rig?.authorFrame(); },
      dispose() { rig?.dispose(); rig = null; breakoutActuator = null; loaded = undefined; playback = null; eyeSmile.length = 0; }
    };
  }

    function syncLegacyGizmoPositions({ gizmos, vrm, calibrationPropId, props, runtime }) {
      if (!gizmos.group || !vrm) return;
      gizmos.ikLeft.visible = false;
      gizmos.ikRight.visible = false;
      gizmos.poleLeft.visible = false;
      gizmos.poleRight.visible = false;
      gizmos.look.visible = false;
      const p = (calibrationPropId === "smartphone" || calibrationPropId === "laptop")
        ? props?.getPropAnchorWorld?.(runtime?.THREE, calibrationPropId, calibrationPropId === "smartphone" ? "grip" : "screen")
        : null;
      gizmos.prop.visible = !!p;
      if (p) gizmos.prop.position.set(p.x, p.y, p.z);
    }


  C.rigStudioPreview = { syncLegacyGizmoPositions, createClip, createExpressions, neutralTargets: getNeutralBaseTargets };
})(window.WsCompanion);
