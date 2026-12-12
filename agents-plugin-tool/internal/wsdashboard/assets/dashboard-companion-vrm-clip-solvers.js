(function (C) {
  "use strict";
  const clamp = (x, lo, hi) => Math.max(lo, Math.min(hi, x));

  const smoothstep = (lo, hi, x) => {
    const t = clamp((x - lo) / (hi - lo), 0, 1);
    return t * t * (3 - 2 * t);
  };
  const TAU = 2 * Math.PI;
  function createArmState() {
    return { hasTwist: false, twist: 0, twistBranch: 0, twistBias: 0,
      hasPole: false, pole: [0, 0, 0], hasFrame: false, upper: [0, 0, 0, 1], lower: [0, 0, 0, 1] };
  }
  function copyArmState(dst, src) {
    dst.hasTwist = src.hasTwist; dst.twist = src.twist; dst.twistBranch = src.twistBranch;
    dst.twistBias = src.twistBias; dst.hasPole = src.hasPole; dst.hasFrame = src.hasFrame;
    for (let i = 0; i < 4; i++) {
      if (i < 3) dst.pole[i] = src.pole[i];
      dst.upper[i] = src.upper[i]; dst.lower[i] = src.lower[i];
    }
  }
  function rememberFrame(state, pole, upper, lower) {
    if (!state) return;
    pole.toArray(state.pole); upper.toArray(state.upper); lower.toArray(state.lower);
    state.hasPole = state.hasFrame = true;
  }
  // The same lift and conditioning apply to clip IK and anchored desk wrists.
  function twistAllocation(lower, hand, axis, residual, bias) {
    residual.copy(lower).invert().multiply(hand);
    const p = residual.x * axis.x + residual.y * axis.y + residual.z * axis.z;
    const gain = smoothstep(0.05, 0.2, Math.hypot(residual.w, p));
    return gain * 0.5 * Math.sin(2 * Math.atan2(p, residual.w) - bias);
  }
  function shareTwist(lower, hand, axis, state, residual, share, reference) {
    const bias = state?.twistBias || 0;
    const referenceAlpha = reference ? twistAllocation(lower, reference, axis, residual, bias) : 0;
    residual.copy(lower).invert().multiply(hand);
    if (residual.w < 0) residual.set(-residual.x, -residual.y, -residual.z, -residual.w);
    const p = residual.x * axis.x + residual.y * axis.y + residual.z * axis.z;
    const m = Math.hypot(residual.w, p);
    const gain = smoothstep(0.05, 0.2, m);
    let principal = 2 * Math.atan2(p, residual.w);
    if (principal <= -Math.PI) principal += TAU;
    const previous = state?.hasTwist ? state.twist : 0;
    const k = state?.hasTwist ? Math.round((previous - principal) / TAU) : 0;
    let branch = k, angle = principal + TAU * k;
    if (state?.hasTwist) {
      let best = Math.abs(angle - previous);
      for (let i = k - 1; i <= k + 1; i++) {
        const distance = Math.abs(principal + TAU * i - previous);
        if (distance < best) { branch = i; best = distance; }
      }
      const retained = principal + TAU * state.twistBranch;
      if (Math.abs(retained - previous) <= best + 0.15) branch = state.twistBranch;
      angle = principal + TAU * branch;
      // An undefined twist at a perpendicular half turn must not erase its lift.
      if (gain === 0) angle = previous;
    }
    if (state && gain > 0) {
      state.twist = angle; state.twistBranch = branch; state.hasTwist = true;
    }
    // Fractional multiplication of a lifted angle turns a 2π branch into a
    // physical π flip. Periodic allocation stays bounded and smooth at seams.
    // setWorld below keeps the exact requested world hand orientation.
    const alpha = gain * 0.5 * Math.sin(angle - bias) - referenceAlpha;
    lower.multiply(share.setFromAxisAngle(axis, alpha));
  }

  function createKeyboardReach(THREE, humanoid) {
    const key = new THREE.Vector3(), palmRay = new THREE.Vector3(), elbow = new THREE.Vector3();
    const axis = new THREE.Vector3(), scale = new THREE.Vector3();
    const rotation = new THREE.Quaternion();
    const arms = new Map();
    for (const side of ["left", "right"]) {
      const lower = humanoid?.getNormalizedBoneNode(side + "LowerArm");
      const finger = humanoid?.getNormalizedBoneNode(side + "MiddleDistal") ||
        humanoid?.getNormalizedBoneNode(side + "IndexDistal");
      const tip = finger || humanoid?.getNormalizedBoneNode(side + "Hand");
      if (lower?.parent && tip) arms.set(side === "left" ? "hand_l" : "hand_r",
        { lower, tip, minHover: finger ? 0.003 : 0.016, maxHover: finger ? 0.014 : 0.035 });
    }
    function reachToPlane(arm, surfaceY, sink, weight) {
      if (!arm) return false;
      const { lower, tip, minHover, maxHover } = arm;
      tip.updateWorldMatrix(true, false);
      elbow.setFromMatrixPosition(lower.matrixWorld);
      palmRay.setFromMatrixPosition(tip.matrixWorld).sub(elbow);
      const reach = Math.hypot(palmRay.y, palmRay.z);
      if (!Number.isFinite(reach) || !(reach >= 0.04) || !(palmRay.z >= 0.03)) return false;
      // Keep the FK tap height and articulation while lifting to the desk plane.
      const hover = clamp(elbow.y + palmRay.y + sink - surfaceY, minHover, maxHover);
      const lift = clamp((surfaceY + hover - elbow.y) / reach, -1, 1);
      const pitch = clamp(Math.atan2(palmRay.y, palmRay.z) - Math.asin(lift), -0.52, 0.52);
      lower.parent.matrixWorld.decompose(axis, rotation, scale);
      axis.set(1, 0, 0).applyQuaternion(rotation.invert());
      lower.quaternion.premultiply(rotation.setFromAxisAngle(axis, pitch * weight));
      lower.updateWorldMatrix(false, true);
      return true;
    }
    return {
      apply(props, sink, weight, allowArm) {
        if (!props?.readKeyboardWorld(key)) return;
        for (const [name, arm] of arms) {
          if (!allowArm || allowArm(name)) reachToPlane(arm, key.y, sink, weight);
        }
      },
      applyTarget: (effector, point, weight) => reachToPlane(arms.get(effector), point[1], 0, weight)
    };
  }

  // Rail-alert desk arm lock: the peek turns and bends the spine chain toward
  // the rail while both hands stay where they rested on the keys. Each wrist
  // is pinned to a hips-relative anchor captured on the first locked frame
  // (so the lock starts with zero jump), the elbow is re-solved by the law of
  // cosines with an outward/down pole, and the hand keeps its anchored world
  // orientation with half of the residual twist moved into the forearm.
  // Swing rotations (setFromUnitVectors) replace a hinge axis so the left and
  // right arms need no per-side sign convention. Scratch is preallocated: the
  // per-frame solve allocates nothing.
  function createDeskArmLock(THREE, humanoid) {
    const hips = humanoid?.getNormalizedBoneNode("hips") || null;
    const arms = [];
    for (const side of ["left", "right"]) {
      const upper = humanoid?.getNormalizedBoneNode(side + "UpperArm");
      const lower = humanoid?.getNormalizedBoneNode(side + "LowerArm");
      const hand = humanoid?.getNormalizedBoneNode(side + "Hand");
      if (!upper?.parent || !lower || !hand) continue;
      const twistAxis = new THREE.Vector3().copy(hand.position);
      if (twistAxis.lengthSq() > 1e-12) twistAxis.normalize(); else twistAxis.set(0, 0, 0);
      arms.push({ upper, lower, hand, twistAxis, effector: side === "left" ? "hand_l" : "hand_r",
        anchorPos: new THREE.Vector3(), anchorQ: new THREE.Quaternion(), state: createArmState() });
    }
    const S = new THREE.Vector3(), E = new THREE.Vector3(), W = new THREE.Vector3();
    const Et = new THREE.Vector3(), Wt = new THREE.Vector3(), n = new THREE.Vector3(), pole = new THREE.Vector3();
    const v1 = new THREE.Vector3(), v2 = new THREE.Vector3(), mid = new THREE.Vector3(), sc = new THREE.Vector3();
    const qP = new THREE.Quaternion(), qU = new THREE.Quaternion(), qL = new THREE.Quaternion(), qH = new THREE.Quaternion();
    const qHips = new THREE.Quaternion(), sw1 = new THREE.Quaternion(), sw2 = new THREE.Quaternion();
    const qTmp = new THREE.Quaternion(), qTw = new THREE.Quaternion();
    const hipsInv = new THREE.Matrix4();
    const stats = { active: false, armed: false, weight: 0, frames: 0, residual: 0, maxResidual: 0, clamped: false };

    function reset() {
      for (const arm of arms) arm.armed = false;
      stats.active = false;
      stats.armed = false;
      stats.weight = 0;
    }

    function solveArm(arm, w, point, rotation, state) {
      const { upper, lower, hand } = arm;
      upper.parent.matrixWorld.decompose(v1, qP, sc);
      upper.matrixWorld.decompose(S, qU, sc);
      lower.matrixWorld.decompose(E, qL, sc);
      hand.matrixWorld.decompose(W, qH, sc);
      const a = E.distanceTo(S), b = W.distanceTo(E);
      if (!(a > 1e-4 && b > 1e-4)) return false;
      if (point) Wt.fromArray(point);
      else Wt.copy(arm.anchorPos).applyMatrix4(hips.matrixWorld);
      n.subVectors(Wt, S);
      const reach = n.length();
      if (!(reach > 1e-5)) return false;
      n.multiplyScalar(1 / reach);
      const d = clamp(reach, Math.abs(a - b) + 1e-4, (a + b) * 0.999);
      if (d !== reach) stats.clamped = true;
      // Elbow pole: keep the FK elbow side, biased outward from the chest
      // and down so the forearm clears both the torso and the laptop lid.
      pole.subVectors(E, S).addScaledVector(n, -v1.subVectors(E, S).dot(n));
      if (pole.lengthSq() > 1e-12) pole.normalize().multiplyScalar(0.6);
      v2.subVectors(S, mid);
      if (v2.lengthSq() > 1e-12) pole.addScaledVector(v2.normalize(), 0.5);
      pole.addScaledVector(v2.set(0, -1, 0).applyQuaternion(qHips), 0.5);
      pole.addScaledVector(n, -pole.dot(n));
      if (pole.lengthSq() < 1e-12) {
        pole.set(0, -1, 0).addScaledVector(n, n.y);
        if (pole.lengthSq() < 1e-12) pole.set(1, 0, 0).addScaledVector(n, -n.x);
      }
      pole.normalize();
      const cosA = clamp((a * a + d * d - b * b) / (2 * a * d), -1, 1);
      const sinA = Math.sqrt(Math.max(0, 1 - cosA * cosA));
      Et.copy(S).addScaledVector(n, a * cosA).addScaledVector(pole, a * sinA);
      Wt.copy(S).addScaledVector(n, d);
      // Upper arm swings its FK elbow onto the solved elbow; the forearm then
      // swings its (already carried) FK wrist onto the anchor.
      v1.subVectors(E, S).normalize();
      v2.subVectors(Et, S).normalize();
      sw1.setFromUnitVectors(v1, v2);
      qU.premultiply(sw1);
      v1.subVectors(W, E).applyQuaternion(sw1).normalize();
      v2.subVectors(Wt, Et).normalize();
      sw2.setFromUnitVectors(v1, v2);
      qL.premultiply(sw1).premultiply(sw2);
      if (rotation) qH.copy(rotation);
      else if (!point) qH.copy(qHips).multiply(arm.anchorQ);
      rememberFrame(state, pole, qU, qL);
      if (arm.twistAxis.lengthSq() > 0) shareTwist(qL, qH, arm.twistAxis, state, qTmp, qTw);
      upper.quaternion.slerp(qTmp.copy(qP).invert().multiply(qU), w);
      lower.quaternion.slerp(qTmp.copy(qU).invert().multiply(qL), w);
      hand.quaternion.slerp(qTmp.copy(qL).invert().multiply(qH), w);
      return true;
    }

    function capture(allowArm) {
      if (!hips || !arms.length) return false;
      for (const arm of arms) arm.hand.updateWorldMatrix(true, false);
      hips.matrixWorld.decompose(v1, qHips, sc);
      let hasArm = false, hasInverse = false;
      for (const arm of arms) {
        if (allowArm && !allowArm(arm.effector)) {
          arm.armed = false;
          continue;
        }
        hasArm = true;
        if (arm.armed) continue;
        if (!hasInverse) {
          hipsInv.copy(hips.matrixWorld).invert();
          hasInverse = true;
        }
        arm.hand.matrixWorld.decompose(arm.anchorPos, qTmp, sc);
        arm.anchorPos.applyMatrix4(hipsInv);
        arm.anchorQ.copy(qHips).invert().multiply(qTmp);
        arm.state.hasTwist = arm.state.hasPole = arm.state.hasFrame = false;
        arm.armed = true;
      }
      return hasArm;
    }

    function apply(weight, allowArm) {
      const w = clamp(Number.isFinite(weight) ? weight : 0, 0, 1);
      if (!(w > 0.002) || !capture(allowArm)) { reset(); return false; }
      if (!stats.active) stats.maxResidual = 0;
      mid.set(0, 0, 0);
      for (let i = 0; i < arms.length; i++) mid.add(v1.setFromMatrixPosition(arms[i].upper.matrixWorld));
      mid.multiplyScalar(1 / arms.length);
      stats.clamped = false;
      let residual = 0;
      for (let i = 0; i < arms.length; i++) {
        const arm = arms[i];
        if (!arm.armed || !solveArm(arm, w, undefined, undefined, arm.state)) continue;
        arm.hand.updateWorldMatrix(true, false);
        v1.setFromMatrixPosition(arm.hand.matrixWorld);
        residual = Math.max(residual, v1.distanceTo(v2.copy(arm.anchorPos).applyMatrix4(hips.matrixWorld)));
      }
      stats.active = true;
      stats.armed = true;
      stats.weight = w;
      stats.frames++;
      stats.residual = residual;
      if (w > 0.98) stats.maxResidual = Math.max(stats.maxResidual, residual);
      return true;
    }

    function applyTarget(effector, point, rotation, weight, state) {
      let arm;
      for (let i = 0; i < arms.length; i++) if (arms[i].effector === effector) arm = arms[i];
      if (!hips || !arm || !(weight > 0)) return false;
      arm.hand.updateWorldMatrix(true, false);
      // The hand refresh above already includes the hips.
      hips.matrixWorld.decompose(mid, qHips, sc);
      if (!solveArm(arm, weight, point, rotation, state)) return false;
      arm.upper.updateWorldMatrix(false, true);
      return true;
    }

    return { apply, applyTarget, capture, reset, stats, arms };
  }

  function createWorldSolvers(THREE, vrm, boneBasis) {
    const { Vector3, Quaternion } = THREE;
    const v = () => new Vector3();
    const q = () => new Quaternion();
    const node = name => vrm.humanoid?.getNormalizedBoneNode(name);
    const chest = node("chest") || node("spine") || vrm.scene;
    const neck = node("neck"), headBone = node("head");
    const arms = Object.create(null);
    const signature = ["ik:2"];
    const twistReference = q();
    const restMatrix = new THREE.Matrix4(), restCross = v();
    const forward = v().set(0, 0, 1).applyQuaternion(boneBasis);
    for (const side of ["left", "right"]) {
      const clavicle = node(side + "Shoulder");
      const upper = node(side + "UpperArm"), lower = node(side + "LowerArm"), hand = node(side + "Hand");
      if (!upper?.parent || !lower || !hand) continue;
      const indexMCP = node(side + "IndexProximal"), littleMCP = node(side + "LittleProximal");
      for (const bone of [upper, lower, hand, indexMCP, littleMCP]) {
        if (bone) signature.push(side, ...bone.position.toArray());
      }
      const upperAxis = v().copy(lower.position).normalize(), lowerAxis = v().copy(hand.position).normalize();
      const upperBend = v().crossVectors(upperAxis, forward);
      if (upperBend.lengthSq() < 1e-12) upperBend.crossVectors(upperAxis, restCross.set(0, 1, 0));
      upperBend.normalize();
      const lowerBend = v().copy(upperBend).addScaledVector(lowerAxis, -upperBend.dot(lowerAxis)).normalize();
      const upperRest = q().setFromRotationMatrix(restMatrix.makeBasis(upperAxis, upperBend,
        restCross.crossVectors(upperAxis, upperBend))).invert();
      const lowerRest = q().setFromRotationMatrix(restMatrix.makeBasis(lowerAxis, lowerBend,
        restCross.crossVectors(lowerAxis, lowerBend))).invert();
      arms[side === "left" ? "hand_l" : "hand_r"] = {
        side, clavicle, upper, lower, hand, indexMCP, littleMCP, upperAxis, lowerAxis, upperRest, lowerRest,
        distal: node(side + "IndexDistal"), intermediate: node(side + "IndexIntermediate"),
        blendBones: [clavicle, upper, lower, hand].filter(Boolean).map(bone => ({
          bone, baseline: q(), outgoing: q()
        })),
        blendState: createArmState()
      };
    }

    const shoulder = v(), elbow = v(), wrist = v(), center = v(), point = v(), dir = v(), pole = v();
    const targetElbow = v(), targetWrist = v(), a = v(), b = v();
    const tip = v(), tipLocal = v(), palmForward = v();
    const qUpper = q(), qLower = q(), qHand = q(), qParent = q(), qChest = q();
    const upperSwing = q(), local = q(), twist = q(), lowerFK = q(), previousQ = q();
    const fallback = v(), anatomical = v(), prior = v(), projected = v(), hinge = v(), cross = v();
    const frame = new THREE.Matrix4();
    const palmX = v(), palmY = v(), palmZ = v(), palmAcross = v();
    const palmIndex = v(), palmLittle = v();
    const desiredPalm = q(), avatarPalm = q(), palmHand = q();
    const restSignature = signature.join(":");
    const deskReach = createKeyboardReach(THREE, vrm.humanoid);
    const deskLock = createDeskArmLock(THREE, vrm.humanoid);

    function frames(bound, candidate, l1, cos, d) {
      targetElbow.copy(shoulder).addScaledVector(dir, l1 * cos)
        .addScaledVector(candidate, l1 * Math.sqrt(Math.max(0, 1 - cos * cos)));
      targetWrist.copy(shoulder).addScaledVector(dir, d);
      hinge.crossVectors(candidate, dir).normalize();
      a.subVectors(targetElbow, shoulder).normalize();
      qUpper.setFromRotationMatrix(frame.makeBasis(a, hinge, cross.crossVectors(a, hinge))).multiply(bound.upperRest);
      a.subVectors(targetWrist, targetElbow).normalize();
      qLower.setFromRotationMatrix(frame.makeBasis(a, hinge, cross.crossVectors(a, hinge))).multiply(bound.lowerRest);
    }
    function frameDistance(state) {
      return 2 * Math.acos(clamp(Math.abs(qUpper.dot(previousQ.fromArray(state.upper))), 0, 1)) +
        2 * Math.acos(clamp(Math.abs(qLower.dot(previousQ.fromArray(state.lower))), 0, 1));
    }
    function alignFallback(candidate, gain, c) {
      if (c <= 1e-12) return;
      // Weight the hemisphere reflection by conditioning. Angular blending in
      // the target plane keeps opposite poles from cancelling to a zero vector.
      const dot = candidate.dot(projected);
      if (dot < 0) {
        b.copy(candidate).addScaledVector(projected, -2 * dot);
        const reflection = Math.atan2(dir.dot(cross.crossVectors(candidate, b)), candidate.dot(b));
        candidate.applyAxisAngle(dir, gain * reflection);
      }
      const angle = Math.atan2(dir.dot(cross.crossVectors(candidate, projected)), candidate.dot(projected));
      candidate.applyAxisAngle(dir, gain * angle).normalize();
    }
    function conditionedPole(bound, state, l1, cos, d) {
      pole.normalize();
      projected.copy(pole).addScaledVector(dir, -pole.dot(dir));
      const c = projected.length(), gain = smoothstep(0.04, 0.22, c);
      if (gain === 1) { pole.copy(projected).normalize(); return; }
      // Chest-frame down/back remains anatomical through world-up crossings.
      anatomical.set(0, -0.7, -0.3).normalize().applyQuaternion(qChest);
      anatomical.addScaledVector(dir, -anatomical.dot(dir));
      const primary = anatomical.length();
      b.set(bound.upperAxis.x >= 0 ? 1 : -1, 0, 0).applyQuaternion(qChest);
      b.addScaledVector(dir, -b.dot(dir));
      anatomical.addScaledVector(b, 1 - smoothstep(0, 0.3, primary)).normalize();
      if (c > 1e-12) projected.multiplyScalar(1 / c);
      alignFallback(anatomical, gain, c);
      fallback.copy(anatomical);
      if (state?.hasPole) {
        prior.fromArray(state.pole);
        prior.addScaledVector(dir, -prior.dot(dir));
        if (prior.lengthSq() > 0.04 * 0.04) {
          prior.normalize();
          alignFallback(prior, gain, c);
          fallback.copy(prior);
          if (state.hasFrame) {
            frames(bound, prior, l1, cos, d);
            const priorDistance = frameDistance(state);
            frames(bound, anatomical, l1, cos, d);
            if (frameDistance(state) < priorDistance) fallback.copy(anatomical);
          }
        }
      }
      pole.copy(fallback);
    }

    function setWorld(bone, value, weight) {
      bone.parent.getWorldQuaternion(qParent);
      bone.quaternion.slerp(local.copy(qParent).invert().multiply(value), weight);
      // Subsequent world reads refresh their own chain; do not walk fingers
      // and sibling branches after each individual joint rotation.
      bone.updateWorldMatrix(false, false);
    }

    function orientIndex(arm, target, phoneFrame) {
      const { hand, distal, intermediate } = arm;
      if (!distal) return false;
      distal.getWorldPosition(tip);
      if (intermediate) {
        intermediate.getWorldPosition(a);
        tip.addScaledVector(a.subVectors(tip, a), 0.65);
      }
      tipLocal.copy(tip).sub(wrist).applyQuaternion(local.copy(qHand).invert());
      if (tipLocal.lengthSq() < 1e-8) return false;
      palmForward.subVectors(target, shoulder).normalize();
      if (phoneFrame) {
        a.set(0, 0, -1).applyQuaternion(local.fromArray(phoneFrame.rotation));
        palmForward.lerp(a, 0.48).normalize();
      }
      a.copy(tipLocal).applyQuaternion(qHand).normalize();
      qHand.premultiply(twist.setFromUnitVectors(a, palmForward));
      return true;
    }

    // Three-point form of computePalmFrame: MCP midpoint replaces middle MCP.
    // Scratch is shared by the desired world frame and the avatar's own frame.
    function finitePoint(point) {
      return Number.isFinite(point.x) && Number.isFinite(point.y) && Number.isFinite(point.z);
    }
    function palmBasis(wrist, index, little, side, rotation) {
      if (!finitePoint(wrist) || !finitePoint(index) || !finitePoint(little)) return 0;
      palmY.addVectors(index, little).multiplyScalar(0.5).sub(wrist);
      palmAcross.subVectors(index, little);
      const length = palmY.length(), width = palmAcross.length();
      if (!Number.isFinite(length) || !Number.isFinite(width) || length < 1e-5 || width < 1e-5) return 0;
      palmY.multiplyScalar(1 / length); palmAcross.multiplyScalar(1 / width);
      palmZ.crossVectors(palmY, palmAcross).multiplyScalar(side === "right" ? -1 : 1);
      if (palmZ.lengthSq() < 1e-10) return 0;
      palmZ.normalize();
      palmX.crossVectors(palmY, palmZ).normalize();
      palmY.crossVectors(palmZ, palmX);
      rotation.setFromRotationMatrix(frame.makeBasis(palmX, palmY, palmZ));
      return length;
    }

    function orientPalm(bound, target) {
      if (!target.palmIndex || !target.palmLittle || target.pinned ||
          (target.tip && target.tip !== "wrist") || (target.solver && target.solver !== "two_bone") ||
          !bound.indexMCP || !bound.littleMCP) return false;
      palmIndex.fromArray(target.palmIndex); palmLittle.fromArray(target.palmLittle);
      const authoredLength = palmBasis(point, palmIndex, palmLittle, bound.side, desiredPalm);
      if (!authoredLength) return false;
      bound.indexMCP.getWorldPosition(palmIndex); bound.littleMCP.getWorldPosition(palmLittle);
      const avatarLength = palmBasis(wrist, palmIndex, palmLittle, bound.side, avatarPalm);
      if (!avatarLength) return false;
      bound.hand.getWorldQuaternion(palmHand);
      // Keep the authored MCP midpoint as contact, without resizing the avatar.
      // The phone grip scales its prop instead, so its offset constants do not apply.
      point.addScaledVector(palmY.set(0, 1, 0).applyQuaternion(desiredPalm), authoredLength - avatarLength);
      // avatarLocalFrame = inverse(handWorld) * avatarWorldFrame.
      palmHand.premultiply(avatarPalm.invert()).premultiply(desiredPalm);
      return true;
    }

    function solveArm(target, weight, phoneFrame, state) {
      const bound = arms[target.effector];
      if (!bound) return;
      const { clavicle, upper, lower, hand } = bound;
      if (target.solver === "desk_reach") {
        if (deskReach.applyTarget(target.effector, target.point, weight)) return;
      } else if (target.solver === "desk_lock") {
        const rotation = target.rotation && qHand.fromArray(target.rotation).multiply(boneBasis);
        if (deskLock.applyTarget(target.effector, target.point, rotation, weight, state)) return;
      }
      hand.updateWorldMatrix(true, false);
      shoulder.setFromMatrixPosition(upper.matrixWorld);
      elbow.setFromMatrixPosition(lower.matrixWorld);
      wrist.setFromMatrixPosition(hand.matrixWorld);
      point.fromArray(target.point);
      const reach = shoulder.distanceTo(elbow) + elbow.distanceTo(wrist);
      if (reach < 1e-5) return;
      const palm = orientPalm(bound, target);

      if (clavicle && shoulder.distanceTo(point) > reach * 0.86) {
        const travel = clamp((shoulder.distanceTo(point) / reach - 0.86) * 1.1, 0, 0.27);
        clavicle.getWorldPosition(center);
        a.subVectors(shoulder, center).normalize();
        b.subVectors(point, center).normalize();
        clavicle.getWorldQuaternion(qUpper);
        qUpper.premultiply(upperSwing.setFromUnitVectors(a, b));
        setWorld(clavicle, qUpper, weight * travel);
        hand.updateWorldMatrix(true, false);
        shoulder.setFromMatrixPosition(upper.matrixWorld);
        elbow.setFromMatrixPosition(lower.matrixWorld);
        wrist.setFromMatrixPosition(hand.matrixWorld);
      }

      const l1 = shoulder.distanceTo(elbow), l2 = elbow.distanceTo(wrist);
      if (l1 < 1e-5 || l2 < 1e-5) return;
      const armLength = l1 + l2;
      hand.getWorldQuaternion(qHand);
      const index = target.tip === "index" && orientIndex(bound, point, target.solver === "phone_tap" ? phoneFrame : undefined);
      if (palm) qHand.copy(palmHand);
      else if (target.rotation) qHand.fromArray(target.rotation).multiply(boneBasis);
      if (index) point.sub(tipLocal.applyQuaternion(qHand));

      const distance = dir.subVectors(point, shoulder).length();
      if (distance < 1e-5) return;
      dir.multiplyScalar(1 / distance);
      const soft = armLength * 0.94, span = armLength * 0.055;
      const d = Math.max(Math.abs(l1 - l2) + 1e-5, target.pinned
        ? Math.min(distance, armLength - 1e-7)
        : distance <= soft ? distance : soft + span * -Math.expm1(-(distance - soft) / span));

      chest.getWorldQuaternion(qChest).multiply(boneBasis);
      chest.getWorldPosition(center);
      if (target.pole) pole.fromArray(target.pole).sub(shoulder);
      else {
        pole.subVectors(shoulder, center).normalize();
        pole.add(a.set(0, -0.7, -0.15).applyQuaternion(qChest));
        pole.addScaledVector(a.subVectors(elbow, shoulder).normalize(), 0.25);
      }
      pole.normalize();
      if (target.avoid) {
        const attenuation = target.pole ? 0.35 : 1;
        pole.addScaledVector(a.subVectors(shoulder, center).normalize(), 0.28 * attenuation);
        if (headBone) {
          headBone.getWorldPosition(a);
          const away = 0.28 * (1 - smoothstep(0.55, 0.75, point.distanceTo(a) / armLength));
          pole.addScaledVector(b.subVectors(shoulder, a).normalize(), away * attenuation);
        }
      }
      const cos = clamp((l1 * l1 + d * d - l2 * l2) / (2 * l1 * d), -1, 1);
      conditionedPole(bound, state, l1, cos, d);
      lower.getWorldQuaternion(lowerFK);
      frames(bound, pole, l1, cos, d);
      rememberFrame(state, pole, qUpper, qLower);
      if (!target.rotation && !index && !palm) qHand.premultiply(local.copy(lowerFK).invert()).premultiply(qLower);
      else {
        const reference = target.twistRef && twistReference.fromArray(target.twistRef).multiply(boneBasis);
        shareTwist(qLower, qHand, bound.lowerAxis, state, local, twist, reference);
      }

      setWorld(upper, qUpper, weight);
      setWorld(lower, qLower, weight);
      setWorld(hand, qHand, weight);
    }

    function restoreBaseline(bound, state) {
      for (const saved of bound.blendBones) saved.bone.quaternion.copy(saved.baseline);
      if (state) copyArmState(state, bound.blendState);
      (bound.clavicle || bound.upper).updateWorldMatrix(true, false);
    }

    // The outgoing chain is linear, even for interrupted transitions. Reuse
    // one baseline and accumulator per bone at every depth; no frame scratch
    // objects or solver state escape into the next endpoint solve.
    function blendSolved(bound, target, weight, phoneFrame, state) {
      if (target.blendFrom && target.blendAlpha < 1) {
        blendSolved(bound, target.blendFrom, weight, phoneFrame, state);
        for (const saved of bound.blendBones) saved.outgoing.copy(saved.bone.quaternion);
        restoreBaseline(bound, state);
        solveArm(target, weight, phoneFrame, state);
        for (const saved of bound.blendBones) {
          saved.outgoing.slerp(saved.bone.quaternion, clamp(target.blendAlpha, 0, 1));
          saved.bone.quaternion.copy(saved.outgoing);
        }
      } else {
        restoreBaseline(bound, state);
        solveArm(target, weight, phoneFrame, state);
      }
    }

    function arm(target, weight, phoneFrame, state) {
      const bound = arms[target.effector];
      if (!bound || !target.blendFrom || !(target.blendAlpha < 1)) {
        solveArm(target, weight, phoneFrame, state);
        return;
      }
      for (const saved of bound.blendBones) saved.baseline.copy(saved.bone.quaternion);
      if (state) copyArmState(bound.blendState, state);
      blendSolved(bound, target, weight, phoneFrame, state);
      (bound.clavicle || bound.upper).updateWorldMatrix(true, true);
    }

    function head(target, weight) {
      if (!headBone?.parent) return;
      headBone.getWorldPosition(center);
      point.fromArray(target.point).sub(center);
      if (point.lengthSq() < 1e-8) return;
      chest.getWorldQuaternion(qChest).multiply(boneBasis);
      a.copy(point).applyQuaternion(local.copy(qChest).invert());
      const yaw = clamp(Math.atan2(a.x, a.z), -0.8, 0.8);
      const pitch = clamp(-Math.atan2(a.y, Math.hypot(a.x, a.z)), -0.75, 0.7);
      qHand.copy(qChest).multiply(twist.setFromAxisAngle(b.set(0, 1, 0), yaw))
        .multiply(twist.setFromAxisAngle(b.set(1, 0, 0), pitch));
      if (target.rotation) qHand.fromArray(target.rotation);
      qHand.multiply(boneBasis);
      if (neck?.parent) setWorld(neck, qHand, weight * target.split);
      setWorld(headBone, qHand, weight * (neck ? 1 - target.split : 1));
    }

    return { arm, head, createArmState, copyArmState, restSignature };
  }

  C.vrmDeskMotion = { createKeyboardReach, createDeskArmLock };
  C.createClipWorldSolvers = createWorldSolvers;
  C.clipSolverVersion = 5;
})(window.WsCompanion);
