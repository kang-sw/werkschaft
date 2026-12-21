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
    function createPresentationState() {
      return {
        faceCtrl: null, eyeActuator: null, breakoutActuator: null,
        joy: 0, phoneGaze: null, phoneOwned: false,
        lastAsset: null, expressionSignature: null
      };
    }
    const livePresentation = createPresentationState();
    let replayIsolated = false;
    let replayPresentation = null;
    let replaySnapshot = null;
    function activePresentation() {
      return replayIsolated && replayPresentation ? replayPresentation : livePresentation;
    }
    function expressionManagerNames() {
      const mgr = vrm?.expressionManager;
      const names = new Set();
      if (!mgr) return names;
      for (const ex of mgr.expressions || []) if (ex?.expressionName) names.add(ex.expressionName);
      if (mgr.presetExpressionMap) for (const k of Object.keys(mgr.presetExpressionMap)) names.add(k);
      if (mgr.customExpressionMap) for (const k of Object.keys(mgr.customExpressionMap)) names.add(k);
      return names;
    }
    function readManagerValue(mgr, name) {
      if (typeof mgr?.getValue === "function") {
        try {
          const v = mgr.getValue(name);
          if (typeof v === "number" && Number.isFinite(v)) return v;
        } catch (_) { /* ignore manager faults */ }
      }
      let expression;
      if (typeof mgr?.getExpression === "function") {
        try { expression = mgr.getExpression(name); } catch (_) { /* ignore manager faults */ }
      }
      if (!expression && mgr?.expressions) {
        expression = Array.isArray(mgr.expressions)
          ? mgr.expressions.find(ex => ex?.expressionName === name)
          : mgr.expressions[name];
      }
      if (!expression) expression = mgr?.presetExpressionMap?.[name] || mgr?.customExpressionMap?.[name];
      for (const key of ["weight", "value"]) {
        const v = expression?.[key];
        if (typeof v === "number" && Number.isFinite(v)) return v;
      }
      return undefined;
    }
    function snapshotSharedPresentation() {
      const mgr = vrm?.expressionManager;
      const values = new Map();
      if (mgr) {
        for (const name of expressionManagerNames()) {
          const v = readManagerValue(mgr, name);
          if (v !== undefined) values.set(name, v);
        }
      }
      const liveWeights = livePresentation.faceCtrl?.weights;
      if (liveWeights) {
        for (const [name, v] of liveWeights) {
          if (!values.has(name) && typeof v === "number" && Number.isFinite(v)) values.set(name, v);
        }
      }
      const smile = eyeSmile.map(([weights, index]) => [weights, index, Number.isFinite(weights[index]) ? weights[index] : 0]);
      return { values, smile };
    }
    function restoreSharedPresentation(snapshot) {
      if (!snapshot) return;
      const mgr = vrm?.expressionManager;
      if (mgr && typeof mgr.setValue === "function") {
        for (const [name, v] of snapshot.values) {
          try { mgr.setValue(name, v); } catch (_) { /* ignore manager faults */ }
        }
      }
      for (const [weights, index, v] of snapshot.smile) {
        try { weights[index] = v; } catch (_) { /* ignore detached morphs */ }
      }
    }
    function replayExpressionSignature(state, reflex, values, reflexes, blinkPulse) {
      const sortedValues = values ? Object.keys(values).sort().map(k => [k, values[k]]) : null;
      const sortedReflex = reflex && typeof reflex === "object"
        ? Object.keys(reflex).sort().map(k => [k, reflex[k]]) : (reflex ?? null);
      const sortedReflexes = reflexes && typeof reflexes.entries === "function"
        ? [...reflexes.entries()].map(([k, v]) => [String(k), v]).sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0))
        : null;
      return JSON.stringify([state, sortedReflex, sortedValues, sortedReflexes, blinkPulse]);
    }
    function setReplayIsolation(on) {
      const next = !!on;
      if (next === replayIsolated) return;
      if (next) {
        replaySnapshot = snapshotSharedPresentation();
        replayIsolated = true;
        replayPresentation = createPresentationState();
      } else {
        replayIsolated = false;
        replayPresentation = null;
        const snapshot = replaySnapshot;
        replaySnapshot = null;
        restoreSharedPresentation(snapshot);
      }
    }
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
        const presentation = activePresentation();
        if (!asset || (!isMixer && asset.document?.schema !== C.clipV2.schema)) {
          presentation.breakoutActuator = null;
          return;
        }
        if (!isMixer && loaded?.kind === "layered-mixer" && typeof loaded.active === "function" && loaded.active()) return;
        if (loaded !== asset) {
          rig?.dispose();
          if (presentation.lastAsset !== asset) {
            presentation.breakoutActuator = null;
            presentation.lastAsset = asset;
          }
          loaded = asset;
          playback = isMixer ? null : asset.engine.createPlayback(asset.program);
          rig = C.createClipRig(asset.engine, {
            ...options,
            expressions(amounts, reflexes, time) {
              const isMixer = loaded?.kind === "layered-mixer";
              const fallbackExpr = isMixer ? loaded.expression() : null;
              const values = amounts.size ? Object.fromEntries(amounts) : null;
              if (isMixer) {
                const current = activePresentation();
                if (!current.faceCtrl) {
                  current.faceCtrl = new C.VrmExpressionController(options.expressionMap);
                  current.faceCtrl.attach(vrm);
                  current.eyeActuator = C.vrmActuators.createEyeActuator();
                }
                const face = current.faceCtrl;
                const state = fallbackExpr || "idle";
                if (face.currentState !== state) face.setState(state);
                const reflex = loaded.reflex();
                if (face.mixerReflex !== reflex) face.setMixerReflex(reflex);
                face.setClipTargets(values);
                face.setClipReflexes(reflexes);
                if (replayIsolated && current === replayPresentation) {
                  const dt = Number.isFinite(time.dt) && time.dt > 0 ? time.dt : 0;
                  if (dt > 0) {
                    const eyes = current.eyeActuator.step(dt, face.resolvedReflex("blink"), face.resolvedReflex("saccade"));
                    face.setBlinkPulse(eyes.blink);
                    face.update(dt);
                    current.expressionSignature = replayExpressionSignature(state, reflex, values, reflexes, eyes.blink);
                  } else {
                    const eyes = current.eyeActuator.state;
                    face.setBlinkPulse(eyes.blink);
                    const signature = replayExpressionSignature(state, reflex, values, reflexes, eyes.blink);
                    if (current.expressionSignature !== signature) {
                      // Held/duplicate and initial t=0 samples apply the current
                      // targets instantaneously without stepping the eye or
                      // breakout timers or inheriting update(0)'s dt floor.
                      face.update(1);
                      face.speechBlink?.reset?.();
                      current.expressionSignature = signature;
                    }
                  }
                } else {
                  const eyes = current.eyeActuator.step(time.dt, face.resolvedReflex("blink"), face.resolvedReflex("saccade"));
                  face.setBlinkPulse(eyes.blink);
                  face.update(time.dt);
                }
              } else {
                options.expressions?.(vrm, values);
              }
              for (const [weights, index] of eyeSmile) weights[index] = 0;
              const blink = reflexes.get("blink");
              const current = activePresentation();
              const resolvedBlink = blink === "on" || blink === "off" ? blink : isMixer ? current.faceCtrl.resolvedReflex("blink") : "on";
              current.joy = resolvedBlink === "off" ? 0 : (values?.happy || 0) * 0.6;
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
              const activeEyes = activePresentation().eyeActuator;
              if (loaded?.kind === "layered-mixer" && activeEyes) {
                position.x += Math.sin(activeEyes.state.saccadeYaw) * 1.4;
                position.y += Math.sin(activeEyes.state.saccadePitch) * 1.4;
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
              const current = activePresentation();
              current.phoneOwned = ownsPhone;
              if (!ownsPhone || !options.lookTarget) return;
              current.phoneGaze ||= C.vrmPhoneTap?.createPhoneGaze(THREE);
              current.phoneGaze?.convergeEyes(vrm, options.lookTarget, phoneGazeWeight);
            },
            eyeSmile() {
              const current = activePresentation();
              for (const [weights, index] of eyeSmile) weights[index] = Math.max(weights[index], current.joy);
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
          if (!breakout) presentation.breakoutActuator = null;
          else {
            presentation.breakoutActuator ||= C.vrmActuators.createBreakoutActuator();
            presentation.breakoutActuator.consume(breakout, true);
            const replayMode = replayIsolated && presentation === replayPresentation;
            if (!(replayMode && safeDt <= 0)) presentation.breakoutActuator.step(safeDt);
            presentation.breakoutActuator.applyPose(vrm, String(vrm.meta?.metaVersion ?? "") === "0");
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
      ownsPhone: () => activePresentation().phoneOwned,
      setReplayIsolation,
      authorFrame() { return rig?.authorFrame(); },
      dispose() {
        const snapshot = replaySnapshot;
        replaySnapshot = null;
        if (replayIsolated) {
          replayIsolated = false;
          replayPresentation = null;
          restoreSharedPresentation(snapshot);
        }
        for (const p of [livePresentation, replayPresentation]) {
          if (!p) continue;
          p.faceCtrl = null; p.eyeActuator = null; p.breakoutActuator = null; p.phoneGaze = null;
          p.lastAsset = null; p.expressionSignature = null;
        }
        rig?.dispose(); rig = null; loaded = undefined; playback = null; eyeSmile.length = 0;
      }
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
