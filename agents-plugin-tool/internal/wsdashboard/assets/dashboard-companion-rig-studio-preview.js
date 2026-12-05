(function (C) {
  "use strict";
  const NEUTRAL_POSE_ARGS = Object.freeze({
    elapsed: 0, typingWeight: 0, glanceWeight: 0, sleepyWeight: 0,
    reactionWeight: 0, workingWeight: 0, tiltDir: 1, headYaw: 0, headPitch: 0, headPitchCue: 0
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
    let joy = 0, phoneGaze, phoneOwned = false;
    return {
      sample(asset, total, dt) {
        if (!asset || asset.document.schema !== C.clipV2.schema) return;
        if (loaded !== asset) {
          rig?.dispose();
          loaded = asset;
          playback = asset.engine.createPlayback(asset.program);
          rig = C.createClipRig(asset.engine, {
            ...options,
            expressions(amounts, reflexes) {
              const values = amounts.size ? Object.fromEntries(amounts) : null;
              options.expressions?.(vrm, values);
              for (const [weights, index] of eyeSmile) weights[index] = 0;
              joy = reflexes.get("blink") === "off" ? 0 : (values?.happy || 0) * 0.6;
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
              const head = vrm.humanoid?.getNormalizedBoneNode("head");
              if (head) head.getWorldPosition(position); else position.set(0, 0, 0);
              position.z += 1.4;
            },
            eyes(_target, _weight, _saccade, time) {
              const target = options.lookTarget;
              if (!target || !vrm.lookAt) return;
              vrm.humanoid?.getRawBoneNode?.("head")?.updateWorldMatrix(true, false);
              target.updateMatrixWorld(true);
              vrm.lookAt.update(time.dt);
              vrm.lookAt.applier?.expressions?.update();
            },
            convergence: (_target, ownsPhone) => {
              phoneOwned = ownsPhone;
              if (!ownsPhone || !options.lookTarget) return;
              phoneGaze ||= C.vrmPhoneTap?.createPhoneGaze(THREE);
              phoneGaze?.convergeEyes(vrm, options.lookTarget, 1);
            },
            eyeSmile() {
              for (const [weights, index] of eyeSmile) weights[index] = Math.max(weights[index], joy);
            }
          });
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
      ownsPhone: () => phoneOwned,
      authorFrame() { return rig?.authorFrame(); },
      dispose() { rig?.dispose(); rig = null; loaded = undefined; playback = null; eyeSmile.length = 0; }
    };
  }

    function syncLegacyGizmoPositions({ gizmos, C, vrm, currentKeyframe, currentSample, armChains, boneWorld, framing, DEG, activePropId, props, runtime, clipEditable, playingKind, activeMode }) {
      if (!gizmos.group || !C.vrmIk || !vrm) return;
      const kf = currentKeyframe || currentSample;
      const lChain = armChains.left;
      const rChain = armChains.right;
      const setIkMesh = (mesh, side, chain) => {
        const ik = kf?.hands?.[side]?.ik;
        if (ik && chain) {
          const w = C.vrmIk.chestLocalToWorld(ik, chain);
          mesh.position.set(w[0], w[1], w[2]);
        } else {
          const bw = boneWorld(side + "Hand");
          if (bw) mesh.position.set(bw[0], bw[1], bw[2]);
        }
      };
      const setPoleMesh = (mesh, side, chain) => {
        const pole = kf?.hands?.[side]?.pole || [side === "left" ? 0.3 : -0.3, -0.35, -0.85];
        const elbow = boneWorld(side + "LowerArm") || (chain ? [chain.chestPos[0] + chain.shoulderOffset[0], chain.chestPos[1] - 0.1, chain.chestPos[2]] : [0, 1.1, 0]);
        const len = Math.hypot(pole[0], pole[1], pole[2]) || 1;
        mesh.position.set(elbow[0] + (pole[0] / len) * 0.24, elbow[1] + (pole[1] / len) * 0.24, elbow[2] + (pole[2] / len) * 0.24);
      };
      setIkMesh(gizmos.ikLeft, "left", lChain);
      setIkMesh(gizmos.ikRight, "right", rChain);
      setPoleMesh(gizmos.poleLeft, "left", lChain);
      setPoleMesh(gizmos.poleRight, "right", rChain);

      const headW = boneWorld("head") || [framing.centerX, framing.headY, framing.headZ];
      const yaw = (kf?.head?.yaw_deg || 0) * DEG;
      const pitch = (kf?.head?.pitch_deg || 0) * DEG;
      gizmos.look.position.set(headW[0] + Math.sin(yaw) * 0.42, headW[1] - Math.sin(pitch) * 0.42, headW[2] + Math.cos(yaw) * 0.42);

      if (activePropId === "smartphone" || activePropId === "laptop") {
        const p = props?.getPropAnchorWorld?.(runtime?.THREE, activePropId, activePropId === "smartphone" ? "grip" : "screen");
        if (p) gizmos.prop.position.set(p.x, p.y, p.z);
      }

      const showClipGizmos = clipEditable && playingKind !== "vrma";
      gizmos.ikLeft.visible = showClipGizmos && activeMode === "ik";
      gizmos.ikRight.visible = showClipGizmos && activeMode === "ik";
      gizmos.poleLeft.visible = showClipGizmos && activeMode === "pole";
      gizmos.poleRight.visible = showClipGizmos && activeMode === "pole";
      gizmos.look.visible = showClipGizmos && activeMode === "look";
      gizmos.prop.visible = activeMode === "prop" && activePropId !== "none";
    }


  C.rigStudioPreview = { syncLegacyGizmoPositions, createClip, createExpressions, neutralTargets: getNeutralBaseTargets };
})(window.WsCompanion);
