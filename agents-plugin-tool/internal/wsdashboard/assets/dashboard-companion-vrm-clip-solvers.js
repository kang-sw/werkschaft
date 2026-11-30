(function (C) {
  "use strict";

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
        const desk = target.solver === "desk_reach" || target.solver === "desk_lock";
        pole.add(a.set(0, desk ? -0.95 : -0.7, desk ? 0.2 : -0.15).applyQuaternion(qChest));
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

  C.createClipWorldSolvers = createWorldSolvers;
})(window.WsCompanion);
