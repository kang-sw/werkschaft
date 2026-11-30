(function (C) {
  "use strict";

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
      const hover = C.clamp(elbow.y + palmRay.y + sink - surfaceY, minHover, maxHover);
      const lift = C.clamp((surfaceY + hover - elbow.y) / reach, -1, 1);
      const pitch = C.clamp(Math.atan2(palmRay.y, palmRay.z) - Math.asin(lift), -0.52, 0.52);
      lower.parent.matrixWorld.decompose(axis, rotation, scale);
      axis.set(1, 0, 0).applyQuaternion(rotation.invert());
      lower.quaternion.premultiply(rotation.setFromAxisAngle(axis, pitch * weight));
      lower.updateWorldMatrix(false, true);
      return true;
    }
    return {
      apply(coLead, sink, weight, allowArm) {
        if (!coLead?.readKeyboardWorld(key)) return;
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
        anchorPos: new THREE.Vector3(), anchorQ: new THREE.Quaternion() });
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

    function solveArm(arm, w, point, rotation) {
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
      const d = C.clamp(reach, Math.abs(a - b) + 1e-4, (a + b) * 0.999);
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
      const cosA = C.clamp((a * a + d * d - b * b) / (2 * a * d), -1, 1);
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
      // Move half of the wrist's twist about the forearm axis into the forearm.
      if (arm.twistAxis.lengthSq() > 0) {
        qTmp.copy(qL).invert().multiply(qH);
        if (qTmp.w < 0) qTmp.set(-qTmp.x, -qTmp.y, -qTmp.z, -qTmp.w);
        const ax = arm.twistAxis;
        const tw = 2 * Math.atan2(qTmp.x * ax.x + qTmp.y * ax.y + qTmp.z * ax.z, qTmp.w);
        if (Number.isFinite(tw)) qL.multiply(qTw.setFromAxisAngle(ax, tw * 0.5));
      }
      upper.quaternion.slerp(qTmp.copy(qP).invert().multiply(qU), w);
      lower.quaternion.slerp(qTmp.copy(qU).invert().multiply(qL), w);
      hand.quaternion.slerp(qTmp.copy(qL).invert().multiply(qH), w);
      return true;
    }

    function apply(weight, allowArm) {
      const w = C.clamp(Number.isFinite(weight) ? weight : 0, 0, 1);
      if (!hips || !arms.length || !(w > 0.002)) { reset(); return false; }
      // One refresh per arm: shoulders now carry this frame's FK spine lean.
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
        arm.armed = true;
      }
      if (!hasArm) { reset(); return false; }
      if (!stats.active) stats.maxResidual = 0;
      mid.set(0, 0, 0);
      for (let i = 0; i < arms.length; i++) mid.add(v1.setFromMatrixPosition(arms[i].upper.matrixWorld));
      mid.multiplyScalar(1 / arms.length);
      stats.clamped = false;
      let residual = 0;
      for (let i = 0; i < arms.length; i++) {
        const arm = arms[i];
        if (!arm.armed || !solveArm(arm, w)) continue;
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

    function applyTarget(effector, point, rotation, weight) {
      const arm = arms.find(entry => entry.effector === effector);
      if (!hips || !arm || !(weight > 0)) return false;
      arm.hand.updateWorldMatrix(true, false);
      hips.getWorldPosition(mid);
      hips.getWorldQuaternion(qHips);
      if (!solveArm(arm, weight, point, rotation)) return false;
      arm.upper.updateWorldMatrix(false, true);
      return true;
    }

    return { apply, applyTarget, reset, stats, arms };
  }

  function createWorldSolvers(THREE, vrm, boneBasis) {
    const { Vector3, Quaternion } = THREE;
    const v = () => new Vector3();
    const q = () => new Quaternion();
    const node = name => vrm.humanoid?.getNormalizedBoneNode(name);
    const chest = node("chest") || node("spine") || vrm.scene;
    const neck = node("neck"), headBone = node("head");
    const arms = Object.create(null);
    for (const side of ["left", "right"]) {
      const clavicle = node(side + "Shoulder");
      const upper = node(side + "UpperArm"), lower = node(side + "LowerArm"), hand = node(side + "Hand");
      if (!upper?.parent || !lower || !hand) continue;
      arms[side === "left" ? "hand_l" : "hand_r"] = {
        clavicle, upper, lower, hand,
        distal: node(side + "IndexDistal"), intermediate: node(side + "IndexIntermediate")
      };
    }

    const shoulder = v(), elbow = v(), wrist = v(), center = v(), point = v(), dir = v(), pole = v();
    const targetElbow = v(), targetWrist = v(), a = v(), b = v();
    const tip = v(), tipLocal = v(), palmForward = v();
    const qUpper = q(), qLower = q(), qHand = q(), qParent = q(), qChest = q();
    const upperSwing = q(), lowerSwing = q(), local = q(), twist = q();
    const clamp = (x, lo, hi) => Math.max(lo, Math.min(hi, x));
    let deskReach, deskLock;

    function setWorld(bone, value, weight) {
      bone.parent.getWorldQuaternion(qParent);
      bone.quaternion.slerp(local.copy(qParent).invert().multiply(value), weight);
      bone.updateWorldMatrix(false, true);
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

    function arm(target, weight, phoneFrame) {
      const bound = arms[target.effector];
      if (!bound) return;
      const { clavicle, upper, lower, hand } = bound;
      if (target.solver === "desk_reach") {
        deskReach ||= createKeyboardReach(THREE, vrm.humanoid);
        if (deskReach.applyTarget(target.effector, target.point, weight)) return;
      } else if (target.solver === "desk_lock") {
        deskLock ||= createDeskArmLock(THREE, vrm.humanoid);
        const rotation = target.rotation && qHand.fromArray(target.rotation).multiply(boneBasis);
        if (deskLock.applyTarget(target.effector, target.point, rotation, weight)) return;
      }
      upper.getWorldPosition(shoulder);
      lower.getWorldPosition(elbow);
      hand.getWorldPosition(wrist);
      point.fromArray(target.point);
      const reach = shoulder.distanceTo(elbow) + elbow.distanceTo(wrist);
      if (reach < 1e-5) return;

      if (clavicle && shoulder.distanceTo(point) > reach * 0.86) {
        const travel = clamp((shoulder.distanceTo(point) / reach - 0.86) * 1.1, 0, 0.27);
        clavicle.getWorldPosition(center);
        a.subVectors(shoulder, center).normalize();
        b.subVectors(point, center).normalize();
        clavicle.getWorldQuaternion(qUpper);
        qUpper.premultiply(upperSwing.setFromUnitVectors(a, b));
        setWorld(clavicle, qUpper, weight * travel);
        upper.getWorldPosition(shoulder);
        lower.getWorldPosition(elbow);
        hand.getWorldPosition(wrist);
      }

      const l1 = shoulder.distanceTo(elbow), l2 = elbow.distanceTo(wrist);
      if (l1 < 1e-5 || l2 < 1e-5) return;
      const armLength = l1 + l2;
      hand.getWorldQuaternion(qHand);
      const index = target.tip === "index" && orientIndex(bound, point, target.solver === "phone_tap" ? phoneFrame : undefined);
      if (target.rotation) qHand.fromArray(target.rotation).multiply(boneBasis);
      if (index) point.sub(tipLocal.applyQuaternion(qHand));

      const distance = dir.subVectors(point, shoulder).length();
      if (distance < 1e-5) return;
      dir.multiplyScalar(1 / distance);
      const soft = armLength * 0.94, span = armLength * 0.055;
      const d = Math.max(Math.abs(l1 - l2) + 1e-5,
        distance <= soft ? distance : soft + span * -Math.expm1(-(distance - soft) / span));

      chest.getWorldQuaternion(qChest).multiply(boneBasis);
      chest.getWorldPosition(center);
      if (target.pole) pole.fromArray(target.pole).sub(shoulder);
      else {
        pole.subVectors(shoulder, center).normalize();
        pole.add(a.set(0, -0.7, -0.15).applyQuaternion(qChest));
        pole.addScaledVector(a.subVectors(elbow, shoulder).normalize(), 0.25);
      }
      if (target.avoid) {
        pole.addScaledVector(a.subVectors(shoulder, center).normalize(), 0.28);
        if (headBone) {
          headBone.getWorldPosition(a);
          if (point.distanceTo(a) < armLength * 0.65) pole.addScaledVector(b.subVectors(shoulder, a).normalize(), 0.28);
        }
      }
      pole.addScaledVector(dir, -pole.dot(dir));
      if (pole.lengthSq() < 1e-8) pole.set(0, -1, 0).addScaledVector(dir, dir.y);
      if (pole.lengthSq() < 1e-8) pole.set(1, 0, 0).addScaledVector(dir, -dir.x);
      pole.normalize();
      const cos = clamp((l1 * l1 + d * d - l2 * l2) / (2 * l1 * d), -1, 1);
      targetElbow.copy(shoulder).addScaledVector(dir, l1 * cos).addScaledVector(pole, l1 * Math.sqrt(1 - cos * cos));
      targetWrist.copy(shoulder).addScaledVector(dir, d);

      upper.getWorldQuaternion(qUpper);
      lower.getWorldQuaternion(qLower);
      upperSwing.setFromUnitVectors(a.subVectors(elbow, shoulder).normalize(), b.subVectors(targetElbow, shoulder).normalize());
      lowerSwing.setFromUnitVectors(a.subVectors(wrist, elbow).applyQuaternion(upperSwing).normalize(),
        b.subVectors(targetWrist, targetElbow).normalize());
      qUpper.premultiply(upperSwing);
      qLower.premultiply(upperSwing).premultiply(lowerSwing);
      if (!target.rotation && !index) qHand.premultiply(upperSwing).premultiply(lowerSwing);
      else {
        a.copy(hand.position).normalize();
        twist.copy(qLower).invert().multiply(qHand);
        if (twist.w < 0) twist.set(-twist.x, -twist.y, -twist.z, -twist.w);
        const half = Math.atan2(twist.x * a.x + twist.y * a.y + twist.z * a.z, twist.w);
        qLower.multiply(twist.setFromAxisAngle(a, half));
      }

      setWorld(upper, qUpper, weight);
      setWorld(lower, qLower, weight);
      setWorld(hand, qHand, weight);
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

    return { arm, head };
  }

  C.vrmDeskMotion = { createKeyboardReach, createDeskArmLock };
  C.createClipWorldSolvers = createWorldSolvers;
})(window.WsCompanion);
