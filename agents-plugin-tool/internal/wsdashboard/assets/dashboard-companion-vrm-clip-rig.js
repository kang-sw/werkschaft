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
    // Shared mutable frame/prop/replay state exchanged with C._createClipRigReplay.
    const rs = {
      cup: undefined,
      baseTargets: undefined,
      time: undefined,
      propObjects: undefined,
      clipOwnsPhone: false,
      clipPhoneGazeWeight: 0,
      headLook: undefined,
      restScale: 1,
      gripped: false,
      replaying: false,
      replayCup: undefined,
      captureTargets: undefined,
      captureRevision: 0,
      frameStates: undefined
    };
    let worldHips, signalValues, phases, posed, inFrame = false;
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
      if (rs.cup) return rs.cup;
      const { Group, CylinderGeometry, TorusGeometry, Mesh, MeshStandardMaterial } = THREE;
      const cup = new Group();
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
      rs.cup = cup;
      return cup;
    }

    function propObject(id) {
      if (id === "coffee") return rs.cup || (rs.replaying ? rs.replayCup : undefined);
      const label = id === "phone" || id === "smartphone" ? "phone" : id;
      const target = "ws-colead-" + label;
      if (rs.propObjects) for (const object of rs.propObjects) if (object.name === target) return object;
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
      for (const [name, angles] of Object.entries(rs.baseTargets || {})) {
        rotations.set(name, q.setFromEuler(e.set(angles[0], angles[1], angles[2], "XYZ")).toArray());
      }
      return { bones: rotations, hips: worldHips, hipsHeightRatio: hipsRatio };
    }
    function pose(result) {
      if (options.pose) options.pose(result.bones, rs.time.dt);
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
      const object = name === "coffee" ? (rs.replaying ? rs.cup || rs.replayCup : cupModel()) : propObject(name);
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
        ? (rs.replaying ? rs.cup || rs.replayCup : cupModel()) : propObject(target.name);
      if (!object) return;
      const phone = target.name === "phone" || target.name === "smartphone";
      // Capture lazily at the first write, including replay and lazy coffee creation.
      if (!restWorld.has(object)) restWorld.set(object, transform(object));
      stagedProps.add(object);
      // Explicit hidden channels also own placement until release.
      if (!rs.replaying) object.userData.wsClipOwned = true;
      if (phone) {
        rs.clipOwnsPhone ||= owners > 0;
        const gazeWeight = Number(target.phoneGazeWeight);
        if (Number.isFinite(gazeWeight)) rs.clipPhoneGazeWeight = Math.min(1, Math.max(0, rs.clipPhoneGazeWeight + gazeWeight));
      }
      if (!rs.replaying && !propBaselines.has(object)) propBaselines.set(object, {
        position: object.position.clone(), quaternion: object.quaternion.clone(),
        scale: object.scale.clone(), visible: object.visible
      });
      if (!owners) {
        if (phone && rs.gripped) { object.scale.setScalar(rs.restScale); rs.gripped = false; }
        object.visible = false;
        return;
      }
      object.visible = true;
      const { position, rotation } = target.transform;
      const blend = rs.time.scrub || target.name === "coffee" ? 1 : weight;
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
        let next = rs.restScale;
        if (held) {
          next = phoneGrip.solve(palm, options.phoneScale?.() ?? 1, solved);
          if (!target.authoredTransform) {
            v.copy(solved.position);
            q.copy(solved.quaternion);
          }
          if (!rs.gripped) { rs.restScale = object.scale.x; rs.gripped = true; }
        }
        if (rs.gripped) {
          object.scale.setScalar(object.scale.x + (next - object.scale.x) * blend);
          if (!held && blend >= 0.999) rs.gripped = false;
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
      options.baseEyes?.(look, saccade, rs.time);
      if (lookTarget && look) {
        const head = anchor("head")?.position || zero;
        if ("point" in look) v.fromArray(look.point);
        else {
          const yaw = look.yaw * Math.PI / 180, pitch = look.pitch * Math.PI / 180;
          v.set(head[0] + Math.sin(yaw) * 1.6, head[1] + Math.sin(pitch) * 1.6, head[2] + Math.cos(yaw) * Math.cos(pitch) * 1.6);
        }
        lookTarget.position.lerp(v, weight);
      }
      rs.headLook = look;
      options.finalEyes?.();
      options.eyes?.(look, weight, saccade, rs.time);
    }

    let replay;
    const host = {
      vrm0: isVrm0, anchor, anchorInto, base, pose, legacy, prop, propAnchor,
      releaseProp(name) {
        const object = propObject(name);
        if (stagedProps.has(object)) return;
        restoreProp(object);
        if (name === "phone" || name === "smartphone") rs.gripped = false;
      },
      capturePin: (effector, cueTime, name, tip, valueFrame) => replay.capturePin(effector, cueTime, name, tip, valueFrame),
      captureRevision: () => rs.captureRevision,
      captureIK: (effector, cueTime, frame) => replay.capturePin(effector, cueTime, "", "wrist", frame)?.target,
      captureEffector: effector => transform(bones.get(effector === "head" ? "head" : effector === "hand_l" ? "leftHand" : "rightHand"), boneBasis),
      captureProp: name => transform(propObject(name)),
      capturePropRest,
      camera: () => transform(camera)?.position,
      signal: name => signalValues?.[name],
      clock: name => phases?.[name === "idle" ? "idleRoll" : name] ?? rs.time.total * clockRates[name],
      arm(target, weight, state) {
        if (rs.captureTargets) rs.captureTargets[target.effector] = target;
        // Only validated IK reaches this hook. Any non-desk contributor wins
        // over a desk contributor, including a solver handoff still in flight.
        const desk = target.solver === "desk_reach" && (!target.blendFrom || target.blendFrom.solver === "desk_reach" || target.blendAlpha >= 1);
        deskIK[target.effector] = desk && deskIK[target.effector] !== false;
        solvers.arm(target, weight, target.solver === "phone_tap" || target.blendFrom ? anchor("phone#screen") : undefined,
          state || rs.frameStates[target.effector]);
        matrixNodes.clear();
      },
      head(target, weight) {
        if (rs.captureTargets) rs.captureTargets[target.effector] = target;
        solvers.head(target, weight);
        matrixNodes.clear();
      },
      expressions(amounts, reflexes) {
        // IK staging validates its samples and completes touched before the
        // procedural gates run. Replay overrides this presentation hook.
        options.afterPose?.(posed, deskIK);
        syncBones();
        options.expressions?.(amounts, reflexes, rs.time);
      },
      spring: step => options.spring?.(step),
      eyes,
      convergence: () => options.convergence?.(rs.headLook, rs.clipOwnsPhone, rs.time, rs.clipPhoneGazeWeight),
      eyeSmile: () => options.eyeSmile?.()
    };
    const mixer = engine.createMixer(host);
    replay = C._createClipRigReplay({
      THREE, engine, scene, host, bones, solvers, boneBasis, hips, hipsRest,
      matrixNodes, stagedProps, v, tmp, transform, worldPosition, syncBones, anchor,
      state: rs
    });

    return {
      anchorInto,
      // Only the real scene-mounted coffee cup: created lazily by
      // cupModel(), never the off-scene replayCup stand-in, and only
      // while parented (mirrors the badge parent guard). Must not call
      // cupModel() here or inventory reads would force creation.
      getPropObjects() { return rs.cup && rs.cup.parent ? [rs.cup] : []; },
      authorFrame() { return { host, total: rs.time?.total || 0 }; },
      frame(evaluate, config) {
        rs.time = config;
        inFrame = true; matrixNodes.clear();
        try {
          replay.setSeeking(config.scrub === true);
          rs.baseTargets = config.targets;
          signalValues = config.signals;
          phases = C.vrmCoLeadPose?.phasesFor?.(rs.baseTargets);
          rs.propObjects = options.getProps?.() || [];
          stagedProps.clear();
          rs.clipOwnsPhone = false; rs.clipPhoneGazeWeight = 0;
          rs.headLook = undefined;
          worldHips = hipsRest ? hips.parent.localToWorld(v.copy(hipsRest)).toArray() : undefined;
          const sources = evaluate(host);
          replay.prepareFrame(config);
          return mixer.frame(sources, config);
        } finally { replay.endFrame(); inFrame = false; }
      },
      dispose() {
        for (const object of propBaselines.keys()) restoreProp(object);
        rs.gripped = false;
        rs.cup?.traverse(object => { object.geometry?.dispose(); object.material?.dispose(); });
        if (rs.cup) scene.remove(rs.cup);
      }
    };
  }

  C.createClipRig = createClipRig;
})(window.WsCompanion);
