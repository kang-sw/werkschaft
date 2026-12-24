    function syncVrma(key, clipEntry, isSentinel) {
      if (!mixer || !S.vrm) return;
      const clipFile = clipEntry && clipEntry.source !== "animations" ? (clipEntry.file || "") : "";
      const cacheKey = clipFile ? ("clip:" + clipFile) : key;
      const wanted = key && !vrmaFailed.has(cacheKey) && (clipFile || (S.pack?.animations && Object.hasOwn(S.pack.animations, key))) ? key : "";
      const wantedCache = wanted ? cacheKey : "";
      if (wanted !== wantedVrmaKey || wantedCache !== wantedVrmaCacheKey) {
        vrmaSyncGen++;
        wantedVrmaKey = wanted;
        wantedVrmaCacheKey = wantedCache;
      }
      if (!wanted) {
        if (activeVrmaAction) {
          syncBoneCacheFromRig();
          activeVrmaAction.fadeOut(0.18);
          activeVrmaAction.stop();
          activeVrmaAction = null;
          activeVrmaKey = "";
          activeVrmaIsSentinel = false;
          activeVrmaClip = null;
          activeVrmaLoop = true;
          activeVrmaCacheKey = "";
          resetExtraVrmaBones();
          S.clipRt?.suspend?.(false);
        }
        return;
      }
      const isOneShot = !!(clipEntry && clipEntry.loop === false);
      if (wanted === activeVrmaKey && activeVrmaAction && activeVrmaCacheKey === cacheKey && activeVrmaLoop === !isOneShot) return;
      const clip = vrmaClips.get(cacheKey);
      if (!clip) {
        const gen = vrmaSyncGen;
        ensureVrmaClip(wanted, clipFile).then(loaded => {
          if (loaded && !S.disposed && gen === vrmaSyncGen && wantedVrmaKey === wanted && wantedVrmaCacheKey === cacheKey) {
            syncVrma(wanted, clipEntry, isSentinel);
          }
        });
        return;
      }
      const nextAction = mixer.clipAction(clip);
      nextAction.reset();
      if (isOneShot) {
        if (S.runtime?.THREE?.LoopOnce !== undefined && typeof nextAction.setLoop === "function") {
          nextAction.setLoop(S.runtime.THREE.LoopOnce, 1);
        }
        nextAction.clampWhenFinished = true;
      } else {
        if (S.runtime?.THREE?.LoopRepeat !== undefined && typeof nextAction.setLoop === "function") {
          nextAction.setLoop(S.runtime.THREE.LoopRepeat, Infinity);
        }
        nextAction.clampWhenFinished = false;
      }
      nextAction.fadeIn(0.18);
      nextAction.play();
      if (activeVrmaAction && activeVrmaAction !== nextAction) {
        activeVrmaAction.crossFadeTo(nextAction, 0.18, false);
      }
      activeVrmaAction = nextAction;
      activeVrmaKey = wanted;
      activeVrmaIsSentinel = !!isSentinel;
      activeVrmaClip = clip;
      activeVrmaLoop = !isOneShot;
      activeVrmaCacheKey = cacheKey;
      S.clipRt?.suspend?.(true, wanted);
    }

    function isVrmaOneShotActive() {
      if (!activeVrmaAction || activeVrmaIsSentinel) return false;
      if (!activeVrmaLoop) {
        if (typeof activeVrmaAction.isRunning === "function" && !activeVrmaAction.isRunning()) return false;
        const dur = activeVrmaAction.getClip?.()?.duration ?? activeVrmaClip?.duration;
        if (Number.isFinite(dur) && dur > 0 && Number.isFinite(activeVrmaAction.time) && activeVrmaAction.time >= dur - 1e-4) return false;
      }
      return true;
    }

    function setBoneEuler(boneName, rx, ry, rz) {
      const node = S.vrm?.humanoid?.getNormalizedBoneNode(boneName);
      if (!node) return;
      const [cx, cy, cz] = conjugateVrm0Euler(rx, ry, rz, isVrm0);
      boneRotations.set(boneName, [cx, cy, cz]);
      node.rotation.set(cx, cy, cz, "XYZ");
    }

    function followPose(targets, dt, rotations) {
      const alpha = 1 - Math.exp(-8.5 * dt);
      const sign = isVrm0 && !rotations ? -1 : 1;
      for (const boneName of rotations ? rotations.keys() : POSE_BONES) {
        const node = S.vrm.humanoid?.getNormalizedBoneNode(boneName);
        if (!node) continue;
        let rawTarget = targets?.[boneName] || ZERO_EULER;
        if (rotations) {
          // Clip V2 already crossfades in the mixer; apply its authored pose without lag.
          const THREE = S.runtime.THREE;
          clipFollowQ ||= new THREE.Quaternion();
          clipFollowEuler ||= new THREE.Euler();
          const tq = clipFollowQ.fromArray(rotations.get(boneName));
          if (![tq.x, tq.y, tq.z, tq.w].every(Number.isFinite) || tq.lengthSq() < 1e-12) tq.set(0, 0, 0, 1);
          tq.normalize();
          // Seed procedural smoothing from the actual pose when Clip V2 exits.
          clipFollowEuler.setFromQuaternion(tq, "XYZ");
          boneRotations.set(boneName, [clipFollowEuler.x, clipFollowEuler.y, clipFollowEuler.z]);
          node.quaternion.copy(tq);
          continue;
        }
        const tx = sign * (Number.isFinite(rawTarget[0]) ? rawTarget[0] : 0);
        const ty = Number.isFinite(rawTarget[1]) ? rawTarget[1] : 0;
        const tz = sign * (Number.isFinite(rawTarget[2]) ? rawTarget[2] : 0);
        let cur = boneRotations.get(boneName);
        if (!cur) {
          cur = [tx, ty, tz];
          boneRotations.set(boneName, cur);
        } else {
          cur[0] += (tx - cur[0]) * alpha;
          cur[1] += (ty - cur[1]) * alpha;
          cur[2] += (tz - cur[2]) * alpha;
        }
        node.rotation.set(cur[0], cur[1], cur[2], "XYZ");
      }
    }

    function headWorldPosition(out) {
      out.set(0, cameraFraming.headY, 0);
      S.vrm.humanoid?.getNormalizedBoneNode("head")?.getWorldPosition(out);
      return out;
    }

    function resolveWorldGaze() {
      const { THREE } = S.runtime;
      gazeWorld ||= new THREE.Vector3();
      if (worldGazeKey === "camera" && S.camera?.getWorldPosition) {
        S.camera.getWorldPosition(gazeWorld);
      } else if (worldGazePropId) {
        const object = S.props?.getPropObject?.(worldGazePropId);
        if (!object) return null;
        for (let node = object; node; node = node.parent) if (node.visible === false) return null;
        const point = S.props.getPropAnchorWorld?.(THREE, worldGazeAnchorId, "screen", gazeWorld) ||
          S.props.getPropAnchorWorld?.(THREE, worldGazeAnchorId, "grip", gazeWorld);
        if (point) gazeWorld.copy(point);
        else {
          gazeRestQ ||= new THREE.Quaternion();
          const rest = S.props.getPropRestWorld?.(worldGazeAnchorId, gazeWorld, gazeRestQ)?.pos;
          if (!rest) return null;
          if (Array.isArray(rest)) gazeWorld.fromArray(rest); else gazeWorld.copy(rest);
        }
      } else return null;
      return Number.isFinite(gazeWorld.x) && Number.isFinite(gazeWorld.y) && Number.isFinite(gazeWorld.z) ? gazeWorld : null;
    }

    function stepDirectionalGaze(gaze, dt) {
      const active = gaze?.target === "dir" && Number.isFinite(gaze.x) && Number.isFinite(gaze.y);
      const weight = active ? C.clamp(gaze.weight ?? 1, 0, 1) : 0;
      const x = active ? C.clamp(gaze.x, -1, 1) : dirGoalX;
      const y = active ? C.clamp(gaze.y, -1, 1) : dirGoalY;
      if (weight !== dirGoalWeight || x !== dirGoalX || y !== dirGoalY) {
        dirDuration = weight < dirWeight ? 0.25 : 0.15;
        // Retargeting an active reaction eases its direction as well as strength.
        if (dirWeight === 0) { dirX = x; dirY = y; }
        dirFromWeight = dirWeight; dirGoalWeight = weight;
        dirFromX = dirX; dirFromY = dirY; dirGoalX = x; dirGoalY = y;
        dirTime = 0;
      }
      dirTime = Math.min(dirDuration, dirTime + dt);
      const t = dirTime / dirDuration;
      const eased = t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
      dirWeight = dirFromWeight + (dirGoalWeight - dirFromWeight) * eased;
      dirX = dirFromX + (dirGoalX - dirFromX) * eased;
      dirY = dirFromY + (dirGoalY - dirFromY) * eased;
    }

    function applyDirectionalHead() {
      if (!(dirWeight > 0)) return;
      const { THREE } = S.runtime;
      directionalQ ||= new THREE.Quaternion();
      directionalEuler ||= new THREE.Euler();
      const sign = isVrm0 ? -1 : 1;
      const neck = S.vrm.humanoid?.getNormalizedBoneNode("neck");
      const head = S.vrm.humanoid?.getNormalizedBoneNode("head");
      // This delta is applied to the completed pose, never fed into followPose's
      // cache. Both the clip and the procedural fallback rebuild it each frame.
      if (neck) {
        directionalQ.setFromEuler(directionalEuler.set(sign * 5 * dirY * DEG * dirWeight * 0.35,
          13 * dirX * DEG * dirWeight * 0.35, sign * -2 * dirX * DEG * dirWeight * 0.35, "XYZ"));
        neck.quaternion.multiply(directionalQ);
      }
      if (head) {
        directionalQ.setFromEuler(directionalEuler.set(sign * 5 * dirY * DEG * dirWeight * 0.65,
          13 * dirX * DEG * dirWeight * 0.65, sign * -2 * dirX * DEG * dirWeight * 0.65, "XYZ"));
        head.quaternion.multiply(directionalQ);
      }
    }

    function updatePoseAndLook(dt, currentGaze, physics, extra) {
      if (!S.vrm || !S.runtime) return null;
      const { THREE } = S.runtime;
      S.elapsed += dt;
      S.clipBase = null;
      eyesStepped = false;

      if (S.props) {
        const domRid = deps.readDocRid();
        if (domRid) {
          const curRid = S.props.getCoLeadState().activeSessionId;
          if (!curRid) S.props.syncInitialSession(domRid);
          else if (domRid !== curRid) S.props.onSessionSwitch(domRid, { source: "shell-rid" });
        }
      }

      let gx = C.clamp(Number.isFinite(currentGaze?.x) ? currentGaze.x : S.gaze.x, -1, 1);
      let gy = C.clamp(Number.isFinite(currentGaze?.y) ? currentGaze.y : S.gaze.y, -1, 1);

      let clipEyeOverride = null;

      const directedBeat = extra?.playing?.entry?.priority === 62 ? extra.playing.beat : null;
      const directedOwnsBase = !!(directedBeat && (S.clipRt?.hasDirectedClip
        ? S.clipRt.hasDirectedClip(directedBeat) : C.clipV2?.hasDirectedClip?.(S.pack, directedBeat)));
      const scriptOwnsBase = !!S.mixerState && !directedOwnsBase && S.mixerState.base !== undefined;
      const scriptOwnsGaze = !!(S.mixerState && S.mixerState.gaze && directedBeat?.gaze === undefined);
      S.scriptOwnsGaze = scriptOwnsGaze;

      S.props?.step({ dt });
      const gaze = extra?.beat?.gaze ?? directedBeat?.gaze ?? S.mixerState?.gaze;
      stepDirectionalGaze(gaze, dt);
      const nextWorldKey = typeof gaze === "string" ? gaze : undefined;
      if (nextWorldKey !== worldGazeKey) {
        worldGazeKey = nextWorldKey;
        worldGazePropId = nextWorldKey?.startsWith("prop:") ? nextWorldKey.slice(5) : "";
        worldGazeAnchorId = worldGazePropId === "phone" ? "smartphone" : worldGazePropId;
      }
      const point = resolveWorldGaze();
      if (point) {
        gazeHead ||= new THREE.Vector3();
        const head = headWorldPosition(gazeHead);
        const dx = point.x - head.x, dy = point.y - head.y, dz = point.z - head.z;
        gx = C.clamp(Math.atan2(dx, dz) / (12 * DEG), -1, 1);
        gy = C.clamp(-Math.atan2(dy, Math.hypot(dx, dz)) / (8 * DEG), -1, 1);
      }
      S.breakout.step(dt);
      activeSentinelKey = scriptOwnsBase ? "" : "idle";
      const allowLegacyVrma = !scriptOwnsBase;
      const hasAnimation = key => key && Object.hasOwn(S.pack?.animations || {}, key);
      const poseAnimation = allowLegacyVrma && hasAnimation(S.activePose) ? S.activePose : "";
      const gestureAnimation = allowLegacyVrma && hasAnimation(S.activeGesture) ? S.activeGesture : "";
      const clipSync = S.clipRt?.sync(S.activeGesture, activeSentinelKey, undefined,
        S.clipTriggerSeq, !!(poseAnimation || gestureAnimation), directedBeat ? { directedBeat } : undefined);
      const legacyVrmaKey = clipSync?.vrmaEntry || clipSync?.clipEntry ? "" :
        gestureAnimation || poseAnimation;
      if (clipSync?.vrmaEntry) syncVrma(clipSync.vrmaEntry.key, clipSync.vrmaEntry, clipSync.isSentinel);
      else if (legacyVrmaKey || activeVrmaAction) syncVrma(legacyVrmaKey, null, false);
      if (activeVrmaAction) S.clipRt?.suspend?.(true, activeVrmaKey || "vrma");
      else if (!wantedVrmaKey) S.clipRt?.suspend?.(false);

      if (activeVrmaAction && mixer) {
        S.exprCtrl.setClipTargets(null);
        mixer.update(dt);
        syncBoneCacheFromRig();
        S.breakout.applyPose(S.vrm, isVrm0);
        applyDirectionalHead();
      } else {
        const headFollowAlpha = 1 - Math.exp(-5.2 * dt);
        smoothedHead.yaw += (gx * 12 * DEG - smoothedHead.yaw) * headFollowAlpha;
        smoothedHead.pitch += (gy * 8 * DEG - smoothedHead.pitch) * headFollowAlpha;
        const targets = C.vrmCoLeadPose.computeCoLeadTargets({
          elapsed: S.elapsed, headYaw: smoothedHead.yaw, headPitch: smoothedHead.pitch
        });
        const steppedClip = S.clipRt ? S.clipRt.step(dt) : null;
        if (steppedClip && C.vrmClip?.applySampleToTargets) {
          const headNode = S.vrm.humanoid?.getNormalizedBoneNode("head");
          const hp = S.headPosVec || (S.headPosVec = new THREE.Vector3(0, cameraFraming.headY, 0));
          if (headNode) headNode.getWorldPosition(hp); else hp.set(0, cameraFraming.headY, 0);
          const applied = C.vrmClip.applySampleToTargets(steppedClip.sample, targets, steppedClip.weight, {
            vrm: S.vrm, THREE, camera: S.camera, chains: armChains, headPos: [hp.x, hp.y, hp.z],
            getPropAnchorWorld: (pid, anc) => S.props?.getPropAnchorWorld?.(THREE, pid, anc)
          });
          S.exprCtrl.setClipTargets(applied?.expressionTargets || null);
          if (applied && (applied.eyeYaw !== null || applied.eyePitch !== null)) clipEyeOverride = applied;
        } else {
          S.exprCtrl.setClipTargets(null);
        }

        const afterPose = (pose, deskIK) => {
          poseOwnership ||= S.clipRt?.mixerEngine?.()?.createPoseOwnership?.(setBoneEuler);
          poseOwnership?.update(pose);
          // The clip pose and IK are complete. Lean once, then compensate desk IK.
          const breakout = S.breakout;
          const lockArms = breakout.deskLockArms(pose, deskIK, poseOwnership);
          const deskLockW = breakout.target === "rail-alert" && (lockArms.hand_l || lockArms.hand_r)
            ? breakout.frame.env : 0;
          if (deskLockW > 0.002) {
            deskArmLock ||= C.vrmDeskMotion?.createDeskArmLock(THREE, S.vrm.humanoid);
            deskArmLock?.capture(breakout.allowLockArm);
          } else {
            deskArmLock?.reset();
          }
          breakout.applyPose(S.vrm, isVrm0);
          if (deskLockW > 0.002) deskArmLock?.apply(deskLockW, breakout.allowLockArm);

          const gestureHandler = S.activeGesture ? vrmGestures.get(S.activeGesture) : null;
          if (gestureHandler) {
            const ctx = {
              vrm: S.vrm,
              THREE,
              isVrm0,
              dt,
              elapsed: S.elapsed,
              progress: Number.isFinite(extra?.progress) ? extra.progress : 0,
              physics,
              extra,
              setBoneEuler: poseOwnership?.setBoneEuler || setBoneEuler
            };
            if (typeof gestureHandler === "function") gestureHandler(ctx);
            else gestureHandler.update(ctx);
          }
          applyDirectionalHead();
        };
        if (S.clipRt?.mixerEngine?.() && C.createClipRig) {
          S.clipBase = {
            targets, afterPose,
            follow: bones => followPose(null, dt, bones),
            fallback() { followPose(targets, dt); afterPose(); }
          };
        } else {
          followPose(targets, dt);
          afterPose();
        }
      }

      targetEyeYaw = clipEyeOverride?.eyeYaw ?? gx * 26 * DEG;
      targetEyePitch = clipEyeOverride?.eyePitch ?? -gy * 16 * DEG;
    }

    function stepEyeReflexes(dt) {
      if (eyesStepped) return;
      eyesStepped = true;
      const eyes = eyeActuator.step(dt, S.exprCtrl.resolvedReflex("blink"), S.exprCtrl.resolvedReflex("saccade"));
      S.exprCtrl.setBlinkPulse(eyes.blink);
    }

    function applyEyeTarget(dt) {
      const look = eyeActuator.follow(targetEyeYaw, targetEyePitch, dt);
      if (!S.vrm.lookAt || !S.lookTarget) return;
      const world = resolveWorldGaze();
      if (world) { S.lookTarget.position.copy(world); return; }
      const headNode = S.vrm.humanoid?.getNormalizedBoneNode("head");
      const headPos = S.headPosVec || (S.headPosVec = new S.runtime.THREE.Vector3());
      headPos.set(0, cameraFraming.headY, 0);
      if (headNode) headNode.getWorldPosition(headPos);
      const dist = 1.6;
      S.lookTarget.position.set(headPos.x + Math.sin(look.yaw) * dist, headPos.y + Math.sin(look.pitch) * dist,
        headPos.z + Math.cos(look.yaw) * Math.cos(look.pitch) * dist);
    }

    function applyDirectionalEyes() {
      if (!(dirWeight > 0) || !S.lookTarget) return;
      gazeHead ||= new S.runtime.THREE.Vector3();
      const head = headWorldPosition(gazeHead);
      const yaw = 7 * dirX * DEG, pitch = -4 * dirY * DEG;
      const p = S.lookTarget.position;
      p.x += (head.x + Math.sin(yaw) * 1.6 - p.x) * dirWeight;
      p.y += (head.y + Math.sin(pitch) * 1.6 - p.y) * dirWeight;
      p.z += (head.z + Math.cos(yaw) * Math.cos(pitch) * 1.6 - p.z) * dirWeight;
    }

    function convergePhoneEyes(weight) {
      phoneGaze ||= C.vrmPhoneTap.createPhoneGaze(S.runtime.THREE);
      return phoneGaze.convergeEyes(S.vrm, S.lookTarget, weight);
    }

    return {
      disposeVrmState,
      applyImmediateStandPose,
      autoFrameBust,
      calibrateHeadroom,
      maybeCalibrateHeadroom,
      parseVrmBuffer,
      ensureVrmaClip,
      resetExtraVrmaBones,
      syncVrma,
      isVrmaOneShotActive,
      syncBoneCacheFromRig,
      setBoneEuler,
      followPose, setVrm0: flag => { isVrm0 = !!flag; },
      updatePoseAndLook, stepEyeReflexes, applyEyeTarget,
      applyDirectionalEyes, getDirectionalGazeWeight: () => dirWeight,
      convergePhoneEyes,
      getCameraFraming: () => cameraFraming,
      getBaseTransform: () => baseTransform,
      getDebugFields: () => ({
        isVrm0,
        activeVrmaKey,
        activeSentinel: activeSentinelKey,
        framing: { ...cameraFraming },
        fingerBoneCount,
        deskArmLock: deskArmLock ? { ...deskArmLock.stats } : null,
        headroomCalibPending: calibFrames > 0,
        materialStats: materialStats ? { ...materialStats } : null,
        headCrown: S.headCrown ? { local: S.headCrown.local.toArray(), source: S.headCrown.source, samples: S.headCrown.samples } : null
      })
    };
  }

  // deepDispose frees GPU buffers but not CPU-side ImageBitmaps from GLTFLoader.
  // Close each unique bitmap once; disposal must never mask the caller's error.
  function disposeVrmScene(scene, VRMUtils) {
    if (!scene) return;
    const seen = new Set();
    const closeImage = tex => {
      if (!tex || typeof tex !== "object" || seen.has(tex)) return;
      seen.add(tex);
      try {
        const img = tex.image;
        if (img && typeof img.close === "function") img.close();
      } catch (_) { /* ignore */ }
    };
    try {
      scene.traverse?.(obj => {
        const mats = Array.isArray(obj.material) ? obj.material : [obj.material];
        for (const mat of mats) {
          if (!mat || typeof mat !== "object") continue;
          for (const key of Object.keys(mat)) {
            const v = mat[key];
            if (v && typeof v === "object" && v.isTexture) closeImage(v);
          }
        }
      });
    } catch (_) { /* ignore */ }
    try { VRMUtils?.deepDispose?.(scene); } catch (_) { /* ignore */ }
  }

  C.vrmAvatar = {
    create,
    disposeVrmScene,
    createDeskArmLock: (...args) => C.vrmDeskMotion.createDeskArmLock(...args),
    BASE_BONES,
    POSE_BONES,
    EXTRA_VRMA_BONES,
    ZERO_EULER,
    computeStandTargets,
    computeHeadCrown,
    normalizeDockedVrmMaterials: (...args) => C.vrmStudio.normalizeDockedVrmMaterials(...args)
  };
})(window.WsCompanion);
