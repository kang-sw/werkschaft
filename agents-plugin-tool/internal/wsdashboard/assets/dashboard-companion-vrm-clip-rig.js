(function (C) {
  "use strict";

  function createClipRig(engine, options) {
    const { THREE, vrm, scene, camera, lookTarget } = options;
    const { Vector3, Quaternion, Euler, Matrix4 } = THREE;
    const zero = [0, 0, 0];
    const identity = [0, 0, 0, 1];
    const v = new Vector3(), tmp = new Vector3(), q = new Quaternion(), e = new Euler();
    const basis = new Matrix4(), px = new Vector3(), py = new Vector3(), pz = new Vector3();
    const initial = new Map(), bones = new Map();
    const palm = {};
    const phoneGrip = C.vrmPropModels?.createPhoneGrip?.(THREE);
    const solved = { position: new Vector3(), quaternion: new Quaternion() }, wristAt = new Vector3();
    let restScale = 1, gripped = false;
    const isVrm0 = String(vrm.meta?.metaVersion) === "0";
    const names = new Set(C.vrmAvatar?.POSE_BONES || []);
    for (const name of Object.keys(vrm.humanoid?.humanBones || {})) names.add(name);
    for (const name of ["hips", "spine", "chest", "upperChest", "neck", "head", "jaw", "leftEye", "rightEye"]) names.add(name);
    for (const name of names) {
      const bone = vrm.humanoid?.getNormalizedBoneNode(name);
      if (!bone || !bone.quaternion) continue;
      bones.set(name, bone);
      initial.set(name, toVrm1(bone.quaternion.toArray()));
    }
    const hips = bones.get("hips");
    const hipsRest = hips?.position.clone();
    const hipsRatio = Math.abs(hipsRest?.y || 1);
    // rotateVRM0 turns the normalized skeleton by pi. Bone anchors in authored
    // clips use the same forward and lateral directions on both rig versions.
    const boneBasis = isVrm0 ? new Quaternion(0, 1, 0, 0) : new Quaternion();
    const solvers = C.createClipWorldSolvers(THREE, vrm, boneBasis);
    const chains = {
      left: C.vrmIk?.measureArmChain(vrm, "left", THREE),
      right: C.vrmIk?.measureArmChain(vrm, "right", THREE)
    };
    const clockRates = { typing: 6.2, breath: 1.42, idle: 0.48 };
    let cup, baseTargets, worldHips, signalValues, time, phases, propObjects;
    let clipOwnsPhone = false, clipPhoneGazeWeight = 0, headLook, posed, inFrame = false;
    const deskIK = { hand_l: undefined, hand_r: undefined };
    const matrixNodes = new Set(), worldScale = new Vector3();
    // Only normalized bones and their ancestors are needed for clip solving.
    // updateMatrixWorld(false) still descends through every mesh/spring chain
    // when matrixAutoUpdate is on; refresh each required node exactly once.
    function syncNode(node) {
      if (!node || matrixNodes.has(node)) return;
      syncNode(node.parent);
      node.updateWorldMatrix(false, false);
      matrixNodes.add(node);
    }
    function syncBones() {
      matrixNodes.clear();
      for (const node of bones.values()) syncNode(node);
    }

    function toVrm1(quaternion) {
      return isVrm0 ? [-quaternion[0], quaternion[1], -quaternion[2], quaternion[3]] : quaternion;
    }
    function transform(node, basis) {
      if (!node) return undefined;
      if (!inFrame) matrixNodes.clear();
      syncNode(node);
      node.matrixWorld.decompose(v, q, worldScale);
      if (basis) q.multiply(basis);
      return { position: v.toArray(), rotation: q.toArray() };
    }
    function worldPosition(node, target) {
      if (!inFrame) matrixNodes.clear();
      syncNode(node);
      return target.setFromMatrixPosition(node.matrixWorld);
    }
    function worldQuaternion(node, target) {
      if (!inFrame) matrixNodes.clear();
      syncNode(node);
      node.matrixWorld.decompose(worldAt, target, worldScale);
      return target;
    }
    const worldAt = new Vector3();
    function cupModel() {
      if (cup) return cup;
      const { Group, CylinderGeometry, TorusGeometry, Mesh, MeshStandardMaterial } = THREE;
      cup = new Group();
      cup.name = "ws-clip-coffee";
      const ceramic = new MeshStandardMaterial({ color: 0xe4c8af, roughness: 0.42, metalness: 0.04 });
      const dark = new MeshStandardMaterial({ color: 0x523427, roughness: 0.5 });
      const shell = new Mesh(new CylinderGeometry(0.034, 0.027, 0.072, 20), ceramic);
      const surface = new Mesh(new CylinderGeometry(0.0305, 0.0305, 0.002, 20), dark);
      surface.position.y = 0.0365;
      const handle = new Mesh(new TorusGeometry(0.021, 0.005, 7, 16), ceramic);
      handle.position.x = 0.039;
      cup.visible = false;
      cup.add(shell, surface, handle);
      scene.add(cup);
      return cup;
    }

    function propObject(id) {
      if (id === "coffee") return cup || (replaying ? replayCup : undefined);
      const label = id === "phone" || id === "smartphone" ? "phone" : id;
      const target = "ws-colead-" + label;
      if (propObjects) for (const object of propObjects) if (object.name === target) return object;
    }

    function propAnchor(id, name, at) {
      const obj = propObject(id);
      const phone = id === "phone" || id === "smartphone";
      const suffix = name.split("#")[1] || "";
      if (id !== "coffee" && !obj) return undefined;
      const position = at.position;
      const rotation = at.rotation;
      const relativeScale = obj ? obj.getWorldScale(v).x : 1;
      if (phone && suffix === "screen") {
        obj.getWorldScale(v);
        const dims = C.vrmPropModels?.PHONE_DIMS;
        const surface = [(dims?.w || 0.19) * v.x, (dims?.h || 0.36) * v.y];
        tmp.set(0, 0, 0.016 * v.z).applyQuaternion(q.fromArray(rotation)).add(v.fromArray(position));
        return { position: tmp.toArray(), rotation, surface, relativeScale };
      }
      if (id === "coffee" && suffix === "grip") {
        tmp.set(0.047, 0, 0).applyQuaternion(q.fromArray(rotation)).add(v.fromArray(position));
        return { position: tmp.toArray(), rotation, relativeScale };
      }
      return { position, rotation, relativeScale };
    }

    // Fills `palm` from the wrist and index/middle/little proximal world positions
    // (the same frame Live's palm grip uses; identical on VRM 0.x and 1.0).
    function palmFrame(side, wristPosition) {
      const i = bones.get(side + "IndexProximal"), m = bones.get(side + "MiddleProximal"), l = bones.get(side + "LittleProximal");
      return !!(i && m && l && C.vrmCoLeadPose?.computePalmFrame(
        wristPosition, worldPosition(i, px), worldPosition(m, py), worldPosition(l, pz), side, palm
      ));
    }

    function anchor(name) {
      if (name === "desk#laptop") return capturePropRest("laptop");
      if (name === "desk#spot") {
        const framing = options.framing?.() || {};
        const span = framing.bustSpan || 0.3;
        const chest = transform(bones.get("chest") || bones.get("spine") || hips);
        const [x, y, z] = chest?.position || zero;
        return { position: [(framing.centerX ?? x) + span * 0.67, (framing.chestY ?? y) - span * 0.52, (framing.headZ ?? z) + span * 0.91],
          rotation: q.setFromEuler(e.set(-0.7, -0.18, -0.08, "XYZ")).toArray() };
      }
      if (name === "desk#surface") {
        const framing = options.framing?.() || {};
        const span = framing.bustSpan || 0.3;
        const chest = transform(bones.get("chest") || bones.get("spine") || hips);
        const [x, y, z] = chest?.position || zero;
        return { position: [(framing.centerX ?? x) + span * 0.67, (framing.chestY ?? y) - span * 0.52, (framing.headZ ?? z) + span * 0.91],
          rotation: identity.slice() };
      }
      if (name === "camera") return transform(camera);
      const [part, sub] = name.split("#");
      const match = /^(hand|palm|shoulder)_([lr])$/.exec(part);
      if (match) {
        const side = match[2] === "l" ? "left" : "right";
        const upper = bones.get(side + "UpperArm");
        const lower = bones.get(side + "LowerArm");
        const wrist = bones.get(side + "Hand");
        if (match[1] === "shoulder") {
          const result = transform(upper, boneBasis), chest = bones.get("chest") || bones.get("spine");
          if (!result || !lower || !wrist || !chest) return result;
          worldPosition(lower, v);
          const length = v.distanceTo(tmp.fromArray(result.position)) + v.distanceTo(worldPosition(wrist, tmp));
          return { ...result, relativeScale: length, relativeRotation: worldQuaternion(chest, q).multiply(boneBasis).toArray() };
        }
        const result = transform(wrist, boneBasis);
        if (match[1] !== "palm" || !result) return result;
        if (palmFrame(side, tmp.fromArray(result.position))) {
          basis.makeBasis(px.copy(palm.palmX), py.copy(palm.palmY), pz.copy(palm.palmZ));
          return { position: [palm.center.x, palm.center.y, palm.center.z], rotation: q.setFromRotationMatrix(basis).toArray() };
        }
        return result;
      }

      const bone = bones.get(part);
      if (bone) {
        const result = transform(bone, boneBasis);
        if (part !== "head" || !sub) return result;
        if (sub === "top" || sub === "side") {
          anchorInto(name, tmp, q);
          return { ...result, position: tmp.toArray() };
        }
        const span = options.framing?.().bustSpan || 0.3;
        tmp.set(sub === "cheek" ? -span * 0.23 : 0, -span * (sub === "chin" ? 0.12 : 0.01), span * 0.17)
          .applyQuaternion(q.fromArray(result.rotation)).add(v.fromArray(result.position));
        return { ...result, position: tmp.toArray() };
      }

      const object = propObject(part);
      if (part === "laptop" && (sub === "keyboard" || sub === "top")) {
        const point = options.propPoint?.(part, sub);
        if (point && object) return { position: point.toArray(), rotation: worldQuaternion(object, q).toArray(),
          relativeScale: object.getWorldScale(v).x };
      }
      if (part === "laptop" && sub === "top") return undefined;
      const at = transform(object);
      return at && propAnchor(part, name, at);
    }

    // Caller-owned output and rig-owned scratch keep spawn frames allocation-free.
    const anchorRight = new Vector3(), anchorRotation = new Quaternion();
    const emptyFraming = {};
    const palmAcross = new Vector3(), palmMiddle = new Vector3();
    function palmInto(side, outPos, outQuat) {
      const i = bones.get(side + "IndexProximal"), m = bones.get(side + "MiddleProximal"), l = bones.get(side + "LittleProximal");
      if (!i || !m || !l) return false;
      worldPosition(m, palmMiddle);
      py.copy(palmMiddle).sub(outPos);
      worldPosition(i, palmAcross); worldPosition(l, px); palmAcross.sub(px);
      if (py.length() < 1e-5 || palmAcross.length() < 1e-5) return false;
      py.normalize(); palmAcross.normalize();
      pz.crossVectors(py, palmAcross).multiplyScalar(side === "right" ? -1 : 1);
      if (pz.length() < 1e-5) return false;
      pz.normalize(); px.crossVectors(py, pz).normalize(); py.crossVectors(pz, px).normalize();
      basis.makeBasis(px, py, pz);
      outPos.lerp(palmMiddle, 0.55); outQuat.setFromRotationMatrix(basis);
      return true;
    }
    function anchorInto(name, outPos, outQuat) {
      if (typeof name !== "string") return false;
      if (name === "desk#laptop") {
        const canonical = options.getPropRestWorld?.("laptop", outPos, outQuat);
        if (canonical) {
          // Legacy adapters can ignore the optional outputs and return arrays.
          if (Array.isArray(canonical.pos)) { outPos.fromArray(canonical.pos); outQuat.fromArray(canonical.quat); }
          return true;
        }
        const object = propObject("laptop"), rest = restWorld.get(object);
        if (rest) { outPos.fromArray(rest.position); outQuat.fromArray(rest.rotation); return true; }
        if (!object) return false;
        worldPosition(object, outPos); worldQuaternion(object, outQuat);
        return true;
      }
      if (name === "desk#spot" || name === "desk#surface") {
        const f = options.framing?.() || emptyFraming, span = f.bustSpan || 0.3;
        const chest = bones.get("chest") || bones.get("spine") || hips;
        if (chest) worldPosition(chest, outPos); else outPos.set(0, 0, 0);
        outPos.set((f.centerX ?? outPos.x) + span * 0.67, (f.chestY ?? outPos.y) - span * 0.52,
          (f.headZ ?? outPos.z) + span * 0.91);
        if (name === "desk#spot") outQuat.setFromEuler(e.set(-0.7, -0.18, -0.08, "XYZ"));
        else outQuat.set(0, 0, 0, 1);
        return true;
      }
      const hash = name.indexOf("#"), part = hash < 0 ? name : name.slice(0, hash), sub = hash < 0 ? "" : name.slice(hash + 1);
      let node = name === "camera" ? camera : bones.get(part), side, palmAnchor = false;
      if (part === "hand_l" || part === "palm_l" || part === "shoulder_l") side = "left";
      if (part === "hand_r" || part === "palm_r" || part === "shoulder_r") side = "right";
      if (side) { palmAnchor = part.startsWith("palm"); node = bones.get(side + (part.startsWith("shoulder") ? "UpperArm" : "Hand")); }
      if (node) {
        worldPosition(node, outPos); worldQuaternion(node, outQuat);
        if (name !== "camera") outQuat.multiply(boneBasis);
        if (palmAnchor) palmInto(side, outPos, outQuat);
        else if (part === "head" && sub) {
          const span = options.framing?.()?.bustSpan || 0.3;
          if (sub === "top") outPos.y += span * 0.55;
          else if (sub === "side") {
            if (camera) worldQuaternion(camera, anchorRotation); else anchorRotation.set(0, 0, 0, 1);
            outPos.add(anchorRight.set(1, 0, 0).applyQuaternion(anchorRotation).multiplyScalar(span * 0.48));
            outPos.y += span * 0.12;
          } else outPos.add(anchorRight.set(sub === "cheek" ? -span * 0.23 : 0,
            -span * (sub === "chin" ? 0.12 : 0.01), span * 0.17).applyQuaternion(outQuat));
        }
        return true;
      }
      const object = propObject(part);
      if (!object) return false;
      if (part === "laptop" && (sub === "top" || sub === "keyboard")) {
        const point = options.propPoint?.(part, sub, outPos);
        if (point) { outPos.copy(point); worldQuaternion(object, outQuat); return true; }
        if (sub === "top") return false;
      }
      worldPosition(object, outPos); worldQuaternion(object, outQuat);
      if ((part === "phone" || part === "smartphone") && sub === "screen") {
        object.getWorldScale(worldScale);
        outPos.add(anchorRight.set(0, 0, 0.016 * worldScale.z).applyQuaternion(outQuat));
      } else if (part === "coffee" && sub === "grip") {
        outPos.add(anchorRight.set(0.047, 0, 0).applyQuaternion(outQuat));
      }
      return true;
    }

    function base() {
      const rotations = new Map(initial);
      for (const [name, angles] of Object.entries(baseTargets || {})) {
        rotations.set(name, q.setFromEuler(e.set(angles[0], angles[1], angles[2], "XYZ")).toArray());
      }
      return { bones: rotations, hips: worldHips, hipsHeightRatio: hipsRatio };
    }
    function pose(result) {
      if (options.pose) options.pose(result.bones, time.dt);
      else for (const [name, value] of result.bones) bones.get(name)?.quaternion.fromArray(value);
      if (hipsRest && result.hips) hips.position.copy(hips.parent.worldToLocal(v.fromArray(result.hips)));
      posed = result;
      deskIK.hand_l = deskIK.hand_r = undefined;
      syncBones();
    }

    function legacy(sample, weight, mode, basePose) {
      const targets = Object.create(null);
      for (const [name, value] of basePose.bones) {
        e.setFromQuaternion(q.fromArray(value), "XYZ");
        targets[name] = [e.x, e.y, e.z];
      }
      const result = C.vrmClip?.applySampleToTargets(sample, targets, weight, {
        vrm, THREE, camera, chains, headPos: anchor("head")?.position || zero,
        getPropAnchorWorld: options.propPoint
      });
      const output = new Map();
      for (const [name, angles] of Object.entries(targets)) {
        const next = q.setFromEuler(e.set(angles[0], angles[1], angles[2], "XYZ")).toArray();
        const prior = basePose.bones.get(name);
        if (!prior || next.some((value, i) => Math.abs(prior[i] - value) > 1e-8)) output.set(name, next);
      }
      const expression = new Map(Object.entries(result?.expressionTargets || {}));
      const look = result && (result.eyeYaw !== null || result.eyePitch !== null)
        ? { kind: "look", yaw: (result.eyeYaw || 0) * 180 / Math.PI, pitch: (result.eyePitch || 0) * 180 / Math.PI }
        : undefined;
      return { bones: output, expression, look };
    }

    // Save local scene defaults before the first clip mutation, including scale
    // and visibility. A released channel and a disposed preview share this path.
    const propBaselines = new Map();
    // Clip channel names may alias one scene object (phone/smartphone).
    // Releases run after staging: restore only objects with no staged channel.
    const stagedProps = new Set();
    const restWorld = new Map();
    function capturePropRest(name) {
      const canonical = options.getPropRestWorld?.(name);
      if (canonical) return { position: canonical.pos, rotation: canonical.quat };
      const object = name === "coffee" ? (replaying ? cup || replayCup : cupModel()) : propObject(name);
      return restWorld.get(object) || transform(object);
    }
    function restoreProp(object) {
      const saved = propBaselines.get(object);
      if (!saved) return;
      object.position.copy(saved.position);
      object.quaternion.copy(saved.quaternion);
      object.scale.copy(saved.scale);
      object.visible = saved.visible;
      object.updateWorldMatrix(false, false);
      matrixNodes.clear();
      object.userData.wsClipOwned = false;
      propBaselines.delete(object);
      restWorld.delete(object);
    }

    function prop(target, weight, owners) {
      const object = target.name === "coffee" && owners
        ? (replaying ? cup || replayCup : cupModel()) : propObject(target.name);
      if (!object) return;
      const phone = target.name === "phone" || target.name === "smartphone";
      // Capture lazily at the first write, including replay and lazy coffee creation.
      if (!restWorld.has(object)) restWorld.set(object, transform(object));
      stagedProps.add(object);
      // Explicit hidden channels also own placement until release.
      if (!replaying) object.userData.wsClipOwned = true;
      if (phone) {
        clipOwnsPhone ||= owners > 0;
        const gazeWeight = Number(target.phoneGazeWeight);
        if (Number.isFinite(gazeWeight)) clipPhoneGazeWeight = Math.min(1, Math.max(0, clipPhoneGazeWeight + gazeWeight));
      }
      if (!replaying && !propBaselines.has(object)) propBaselines.set(object, {
        position: object.position.clone(), quaternion: object.quaternion.clone(),
        scale: object.scale.clone(), visible: object.visible
      });
      if (!owners) {
        if (phone && gripped) { object.scale.setScalar(restScale); gripped = false; }
        object.visible = false;
        return;
      }
      object.visible = true;
      const { position, rotation } = target.transform;
      const blend = time.scrub || target.name === "coffee" ? 1 : weight;
      v.fromArray(position);
      q.fromArray(rotation);
      if (target.name === "coffee" && target.socket?.startsWith("palm")) {
        v.add(tmp.set(-0.043, 0, 0).applyQuaternion(q));
      }
      if (phone) {
        // Fit size to the palm; authored transforms already place the handset.
        const side = target.socket === "palm_l" ? "left" : "right";
        const wrist = target.socket?.startsWith("palm") && bones.get(side + "Hand");
        const held = !!(wrist && phoneGrip && palmFrame(side, worldPosition(wrist, wristAt)));
        let next = restScale;
        if (held) {
          next = phoneGrip.solve(palm, options.phoneScale?.() ?? 1, solved);
          if (!target.authoredTransform) {
            v.copy(solved.position);
            q.copy(solved.quaternion);
          }
          if (!gripped) { restScale = object.scale.x; gripped = true; }
        }
        if (gripped) {
          object.scale.setScalar(object.scale.x + (next - object.scale.x) * blend);
          if (!held && blend >= 0.999) gripped = false;
        }
      }
      if (object.parent) {
        object.parent.worldToLocal(v);
        object.parent.getWorldQuaternion(qParent).invert();
        q.premultiply(qParent);
      }
      object.position.lerp(v, blend);
      object.quaternion.slerp(q, blend);
      object.updateWorldMatrix(false, false);
      matrixNodes.clear();
    }
    const qParent = new Quaternion();

    function eyes(look, weight, saccade) {
      options.baseEyes?.(look, saccade, time);
      if (lookTarget && look) {
        const head = anchor("head")?.position || zero;
        if ("point" in look) v.fromArray(look.point);
        else {
          const yaw = look.yaw * Math.PI / 180, pitch = look.pitch * Math.PI / 180;
          v.set(head[0] + Math.sin(yaw) * 1.6, head[1] + Math.sin(pitch) * 1.6, head[2] + Math.cos(yaw) * Math.cos(pitch) * 1.6);
        }
        lookTarget.position.lerp(v, weight);
      }
      headLook = look;
      options.finalEyes?.();
      options.eyes?.(look, weight, saccade, time);
    }

    const host = {
      vrm0: isVrm0, anchor, anchorInto, base, pose, legacy, prop, propAnchor,
      releaseProp(name) {
        const object = propObject(name);
        if (stagedProps.has(object)) return;
        restoreProp(object);
        if (name === "phone" || name === "smartphone") gripped = false;
      },
      capturePin,
      captureRevision: () => captureRevision,
      captureIK: (effector, cueTime, frame) => capturePin(effector, cueTime, "", "wrist", frame)?.target,
      captureEffector: effector => transform(bones.get(effector === "head" ? "head" : effector === "hand_l" ? "leftHand" : "rightHand"), boneBasis),
      captureProp: name => transform(propObject(name)),
      capturePropRest,
      camera: () => transform(camera)?.position,
      signal: name => signalValues?.[name],
      clock: name => phases?.[name === "idle" ? "idleRoll" : name] ?? time.total * clockRates[name],
      arm(target, weight, state) {
        if (captureTargets) captureTargets[target.effector] = target;
        // Only validated IK reaches this hook. Any non-desk contributor wins
        // over a desk contributor, including a solver handoff still in flight.
        const desk = target.solver === "desk_reach" && (!target.blendFrom || target.blendFrom.solver === "desk_reach" || target.blendAlpha >= 1);
        deskIK[target.effector] = desk && deskIK[target.effector] !== false;
        solvers.arm(target, weight, target.solver === "phone_tap" || target.blendFrom ? anchor("phone#screen") : undefined,
          state || frameStates[target.effector]);
        matrixNodes.clear();
      },
      head(target, weight) {
        if (captureTargets) captureTargets[target.effector] = target;
        solvers.head(target, weight);
        matrixNodes.clear();
      },
      expressions(amounts, reflexes) {
        // IK staging validates its samples and completes touched before the
        // procedural gates run. Replay overrides this presentation hook.
        options.afterPose?.(posed, deskIK);
        syncBones();
        options.expressions?.(amounts, reflexes, time);
      },
      spring: step => options.spring?.(step),
      eyes,
      convergence: () => options.convergence?.(headLook, clipOwnsPhone, time, clipPhoneGazeWeight),
      eyeSmile: () => options.eyeSmile?.()
    };
    const mixer = engine.createMixer(host);

    // Checkpoints contain only canonical, unbiased solver state. Final samples
    // use a deep copy so neither sampling cadence nor seek direction enters it.
    const step = 1 / 30, checkpointEvery = 15, checkpointLimit = 128, tau = 2 * Math.PI;
    const effectors = ["hand_l", "hand_r"];
    const pair = () => ({ hand_l: solvers.createArmState(), hand_r: solvers.createArmState() });
    function copyPair(dst, src) {
      for (const name of effectors) solvers.copyArmState(dst[name], src[name]);
    }
    const fresh = pair(), head = pair(), peek = pair(), carry = pair(), loopStart = pair(), loopEnd = pair();
    let frameStates = peek, replaying = false, headStep = -1, spacing = checkpointEvery;
    let trajectoryKey, trajectoryInputs, trajectoryRest, trajectoryVersion, trajectoryScrub, windingReady = false;
    let seeking = false;
    const winding = { hand_l: 0, hand_r: 0 }, checkpoints = new Map();
    const replayTime = { total: 0, dt: step, scrub: true };
    const noop = () => {};
    const replayHost = { ...host,
      pose(result) {
        for (const [name, value] of result.bones) bones.get(name)?.quaternion.fromArray(value);
        if (hipsRest && result.hips) hips.position.copy(hips.parent.worldToLocal(v.fromArray(result.hips)));
        syncBones();
      },
      expressions: noop, spring: noop, eyes: noop, baseEyes: noop,
      convergence: noop, eyeSmile: noop, releaseProp: noop
    };
    const replayMixer = engine.createMixer(replayHost);
    // An invisible transform stand-in gives replay the same coffee anchors
    // without constructing or attaching a render model during a seek.
    const replayCup = new THREE.Object3D();
    replayCup.parent = scene;
    const batches = [];
    let batchDepth = 0, batchState;
    const pinCaptures = new Map(), seekPinCaptures = new Map();
    let continuity, captureTargets, captureRevision = 0;
    const baseInputValues = new Map();
    let baseInputRevision = 0;
    function baseInputKey() {
      let changed = false, count = 0;
      for (const name in baseTargets) {
        const angles = baseTargets[name];
        let saved = baseInputValues.get(name);
        if (!saved) { saved = []; baseInputValues.set(name, saved); changed = true; }
        for (let i = 0; i < 3; i++) {
          if (!Object.is(saved[i], angles[i])) { saved[i] = angles[i]; changed = true; }
        }
        count++;
      }
      if (count !== baseInputValues.size) {
        for (const name of baseInputValues.keys()) if (!Object.hasOwn(baseTargets, name)) baseInputValues.delete(name);
        changed = true;
      }
      if (changed) baseInputRevision++;
      return baseInputRevision;
    }
    function newBatch() {
      return { bones: Array.from(bones.values(), object => ({ object, position: [], rotation: [] })), props: new Map() };
    }
    function saveObject(object) {
      let saved = batchState.props.get(object);
      if (!saved) batchState.props.set(object, saved = { position: [], rotation: [], scale: [] });
      object.position.toArray(saved.position); object.quaternion.toArray(saved.rotation); object.scale.toArray(saved.scale);
      saved.visible = object.visible;
    }
    function replayBatch(run) {
      const parentBatch = batchState, savedReplay = replaying, savedStates = frameStates, savedTotal = replayTime.total;
      const savedCapture = captureTargets;
      batchState = batches[batchDepth] || (batches[batchDepth] = newBatch());
      batchDepth++;
      const savedTime = time, savedGrip = gripped, savedScale = restScale;
      const savedPhone = clipOwnsPhone, savedPhoneGaze = clipPhoneGazeWeight, savedLook = headLook, savedStaged = Array.from(stagedProps);
      for (const object of propObjects) saveObject(object);
      if (cup) saveObject(cup);
      else saveObject(replayCup);
      for (const saved of batchState.bones) {
        saved.object.position.toArray(saved.position); saved.object.quaternion.toArray(saved.rotation);
      }
      replaying = true;
      try { run(); } finally {
        for (const object of propObjects) restoreObject(object);
        restoreObject(cup || replayCup);
        for (const saved of batchState.bones) {
          saved.object.position.fromArray(saved.position); saved.object.quaternion.fromArray(saved.rotation);
        }
        syncBones();
        time = savedTime; gripped = savedGrip; restScale = savedScale;
        clipOwnsPhone = savedPhone; clipPhoneGazeWeight = savedPhoneGaze; headLook = savedLook;
        stagedProps.clear(); for (const object of savedStaged) stagedProps.add(object);
        replaying = savedReplay; frameStates = savedStates; replayTime.total = savedTotal;
        batchDepth--; batchState = parentBatch; captureTargets = savedCapture;
      }
    }
    function restoreObject(object) {
      const saved = batchState.props.get(object);
      object.position.fromArray(saved.position); object.quaternion.fromArray(saved.rotation); object.scale.fromArray(saved.scale);
      object.visible = saved.visible; object.updateWorldMatrix(false, false);
      matrixNodes.clear();
    }
    function solveAt(descriptor, total, states) {
      frameStates = states;
      time = replayTime; replayTime.total = total;
      stagedProps.clear(); clipOwnsPhone = false; clipPhoneGazeWeight = 0; headLook = undefined;
      replayMixer.frame(descriptor.at(total, replayHost), replayTime);
    }
    function capturePin(effector, cueTime, name, tip, valueFrame) {
      const descriptor = continuity && valueFrame?.timelineReplay
        ? { at: valueFrame.timelineReplay } : continuity;
      if (!descriptor) {
        const at = anchor(name), captured = captureTip(effector, tip);
        return at && captured ? { effector: captured, anchor: at } : undefined;
      }
      const owner = valueFrame?.timelineKey || continuity.key;
      if (seeking && owner === continuity.key && continuity.periodic !== false && continuity.loop && cueTime >= continuity.loop[1]) {
        const [a, b] = continuity.loop;
        cueTime = a + (cueTime - a) % (b - a);
      }
      const tick = cueTime * 1000, nearest = Math.round(tick);
      if (Math.abs(tick - nearest) <= 1e-6) cueTime = nearest / 1000;
      const key = effector + ":" + cueTime + ":" + name + ":" + tip;
      // Canonical replay may visit future cues while measuring winding.
      // Those synthetic entries must never seed an actual live grip.
      const owners = seeking ? seekPinCaptures : pinCaptures;
      let captures = owners.get(owner);
      if (!captures) {
        // Crossfading slots have separate owners; retired slots must not retain
        // captures forever even when the active live trajectory never resets.
        if (owners.size >= 32) owners.delete(owners.keys().next().value);
        owners.set(owner, captures = new Map());
      }
      if (captures.has(key)) return captures.get(key);
      // Pending captures are cache hits too: ancestry or anchor re-entry must
      // never start the same boundary replay before its first solve completes.
      captures.set(key, undefined);
      let captured;
      try { replayBatch(() => {
        const states = pair();
        const k = preceding(cueTime);
        let best = seeking ? -1 : k;
        if (!seeking) copyPair(states, carry);
        if (seeking && owner === continuity.key) {
          if (headStep <= k) { best = headStep; copyPair(states, head); }
          for (const [index, saved] of checkpoints) if (index <= k && index > best) {
            best = index; copyPair(states, saved);
          }
        }
        for (let i = best + 1; i <= k; i++) solveAt(descriptor, i * step, states);
        // Select at the exact boundary, but solve the outgoing IK cues there.
        // Props keep their entry-time placement, so anchor and hand are sampled
        // together even for boundaries between fixed replay grid points.
        time = replayTime; replayTime.total = cueTime;
        const sources = descriptor.at(cueTime, replayHost).map(source => ({
          ...source, tracks: source.tracks.flatMap(track => {
            if ((track.cue.kind !== "ik" && track.cue.kind !== "ik_off") || Math.abs(track.frame.total - track.totalAtCue) > 1e-8) return [track];
            let cue = track.previous;
            // Later writes replace every earlier write at the same timestamp.
            // Entry capture must reach the cue before that entire timestamp.
            while (cue && cue.tick === track.cue.tick) cue = cue.prior;
            if (!cue) return [];
            return [{ ...track, cue, previous: cue.prior, memory: {}, blendWeight: 1, maskWeight: 1,
              totalAtCue: track.totalAtCue - (track.cue.tick - cue.tick) / 1000,
              fraction: cue.duration > 0 ? Math.min(1, (track.cue.tick - cue.tick) / cue.duration) : 1 }];
          })
        }));
        frameStates = states; time = replayTime; replayTime.total = cueTime;
        captureTargets = Object.create(null);
        replayMixer.frame(sources, replayTime);
        const at = name ? anchor(name) : {}, hand = captureTip(effector, tip);
        if (at && hand) captured = { effector: hand, anchor: at, target: captureTargets[effector] };
      }); } finally { captures.delete(key); }
      if (captured) {
        if (captures.size >= 256) captures.delete(captures.keys().next().value);
        captures.set(key, captured);
      }
      return captured;
    }
    function captureTip(effector, tip) {
      const side = effector === "hand_l" ? "left" : "right";
      const at = transform(bones.get(effector === "head" ? "head" : side + "Hand"), boneBasis);
      if (at && tip === "index" && effector !== "head") {
        const distal = bones.get(side + "IndexDistal"), intermediate = bones.get(side + "IndexIntermediate");
        if (distal) {
          worldPosition(distal, v);
          if (intermediate) v.addScaledVector(tmp.subVectors(v, worldPosition(intermediate, tmp)), 0.65);
          at.position = v.toArray();
        }
      }
      return at;
    }
    function preceding(total) {
      // Strict inequality at grid points: the final solve reproduces S_k,
      // rather than applying the same grid sample twice.
      let k = Math.ceil(total / step) - 1;
      while (k >= 0 && k * step >= total) k--;
      while ((k + 1) * step < total) k++;
      return k;
    }
    function advance(descriptor, k) {
      let best = headStep <= k ? headStep : -1, saved;
      for (const [index, state] of checkpoints) if (index <= k && index > best) { best = index; saved = state; }
      if (best !== headStep) { copyPair(head, saved || fresh); headStep = best; }
      for (let index = headStep + 1; index <= k; index++) {
        for (const name of effectors) head[name].twistBias = 0;
        solveAt(descriptor, index * step, head);
        headStep = index;
        if (index % spacing === 0 && !checkpoints.has(index)) {
          const state = pair(); copyPair(state, head); checkpoints.set(index, state);
          if (checkpoints.size > checkpointLimit) {
            spacing *= 2;
            for (const key of checkpoints.keys()) if (key % spacing !== 0) checkpoints.delete(key);
          }
        }
      }
    }
    function prepareTrajectory(descriptor) {
      // Procedural breathing/gaze is a live input, never a seek-cache revision.
      // Studio supplies an authored identity (or compares authored targets).
      const inputsKey = descriptor.inputs ?? (seeking ? baseInputKey() : null);
      if (trajectoryKey !== descriptor.key || trajectoryInputs !== inputsKey || trajectoryScrub !== seeking ||
          trajectoryRest !== solvers.restSignature || trajectoryVersion !== C.clipSolverVersion) {
        const resetCaptures = seeking || trajectoryScrub !== seeking || trajectoryInputs !== inputsKey ||
          trajectoryRest !== solvers.restSignature || trajectoryVersion !== C.clipSolverVersion;
        trajectoryKey = descriptor.key; trajectoryInputs = inputsKey;
        trajectoryRest = solvers.restSignature; trajectoryVersion = C.clipSolverVersion;
        headStep = -1; spacing = checkpointEvery; checkpoints.clear();
        // An outgoing slot still owns its entry grip during a live crossfade.
        // Its owner-keyed captures expire under the same bounded cache policy.
        seekPinCaptures.clear();
        if (resetCaptures) { pinCaptures.clear(); captureRevision++; }
        copyPair(head, fresh); windingReady = false; trajectoryScrub = seeking;
        return true;
      }
      return false;
    }
    function canonical(descriptor) {
      const total = Math.max(0, descriptor.time), loop = descriptor.periodic === false ? null : descriptor.loop;
      let local = descriptor.loop && !loop ? total : Math.min(total, descriptor.duration);
      replayBatch(() => {
        if (loop) {
          const [a, b] = loop, period = b - a;
          local = total;
          if (total >= a && !windingReady) {
            advance(descriptor, preceding(a)); copyPair(loopStart, head); solveAt(descriptor, a, loopStart);
            advance(descriptor, preceding(b)); copyPair(loopEnd, head); solveAt(descriptor, b, loopEnd);
            for (const name of effectors) winding[name] = loopStart[name].hasTwist && loopEnd[name].hasTwist
              ? tau * Math.round((loopEnd[name].twist - loopStart[name].twist) / tau) : 0;
            windingReady = true;
          }
          if (total >= b) local = a + (total - a) % period;
        }
        advance(descriptor, preceding(local)); copyPair(peek, head);
      });
      for (const name of effectors) {
        const w = windingReady && loop ? winding[name] : 0;
        // Remove the entire lifted winding within the canonical cycle before
        // conditioning. Equal phases then share an angle for every gain.
        peek[name].twistBias = loop ? w * Math.max(0, (local - loop[0]) / (loop[1] - loop[0])) : 0;
      }
      frameStates = peek;
    }

    function live(descriptor, changed) {
      if (changed) copyPair(carry, fresh);
      // Periodic winding is a property of one finite authored cycle. An intro
      // may enter that cycle many frames after the trajectory first starts.
      // Live non-periodic clips never bootstrap from 0..elapsed.
      if (descriptor.periodic && descriptor.loop && !windingReady && descriptor.time >= descriptor.loop[0]) {
        seeking = true;
        try { canonical(descriptor); } finally { seeking = false; }
        copyPair(carry, peek);
        const [a, b] = descriptor.loop;
        const cycles = Math.max(0, Math.floor((descriptor.time - a) / (b - a)));
        for (const name of effectors) carry[name].twist += cycles * winding[name];
      }
      for (const name of effectors) {
        const loop = descriptor.periodic && descriptor.loop;
        carry[name].twistBias = loop && windingReady
          ? winding[name] * Math.max(0, (descriptor.time - loop[0]) / (loop[1] - loop[0])) : 0;
      }
      frameStates = carry;
    }

    return {
      anchorInto,
      // Only the real scene-mounted coffee cup: created lazily by
      // cupModel(), never the off-scene replayCup stand-in, and only
      // while parented (mirrors the badge parent guard). Must not call
      // cupModel() here or inventory reads would force creation.
      getPropObjects() { return cup && cup.parent ? [cup] : []; },
      authorFrame() { return { host, total: time?.total || 0 }; },
      frame(evaluate, config) {
        time = config;
        inFrame = true; matrixNodes.clear();
        try {
          seeking = config.scrub === true;
          baseTargets = config.targets;
          signalValues = config.signals;
          phases = C.vrmCoLeadPose?.phasesFor?.(baseTargets);
          propObjects = options.getProps?.() || [];
          stagedProps.clear();
          clipOwnsPhone = false; clipPhoneGazeWeight = 0;
          headLook = undefined;
          worldHips = hipsRest ? hips.parent.localToWorld(v.copy(hipsRest)).toArray() : undefined;
          const sources = evaluate(host);
          continuity = config.continuity;
          if (continuity) {
            const changed = prepareTrajectory(continuity);
            if (seeking) canonical(continuity);
            else live(continuity, changed);
          }
          else if (config.scrub) { copyPair(peek, fresh); frameStates = peek; }
          else frameStates = carry;
          return mixer.frame(sources, config);
        } finally { continuity = undefined; inFrame = false; }
      },
      dispose() {
        for (const object of propBaselines.keys()) restoreProp(object);
        gripped = false;
        cup?.traverse(object => { object.geometry?.dispose(); object.material?.dispose(); });
        if (cup) scene.remove(cup);
      }
    };
  }

  C.createClipRig = createClipRig;
})(window.WsCompanion);
