(function (C) {
  "use strict";

  function createEyeActuator(seed = 1) {
    const eyes = C.vrmMotion.createEyeBehavior(seed);
    const gates = { allowBlink: true, allowSaccade: true };
    const look = { yaw: 0, pitch: 0 };
    let yaw = 0, pitch = 0;
    return {
      state: eyes.state,
      step(dt, blink, saccade) {
        gates.allowBlink = blink !== "off";
        gates.allowSaccade = saccade !== "off";
        return eyes.step(dt, gates);
      },
      follow(targetYaw, targetPitch, dt) {
        const alpha = 1 - Math.exp(-9 * dt);
        yaw += (targetYaw - yaw) * alpha;
        pitch += (targetPitch - pitch) * alpha;
        look.yaw = yaw + eyes.state.saccadeYaw;
        look.pitch = pitch + eyes.state.saccadePitch;
        return look;
      }
    };
  }

  // One physical controller per rig, shared with the remaining legacy triggers.
  function createBreakoutActuator(opts = {}) {
    const controller = C.vrmMotion.createBreakoutController(opts);
    const rig = opts.state;
    let latestSeq = -Infinity, target = "", source = "", pending = null, active = false, starts = 0;
    let current = controller.step(0.001, { allowIdleRoam: false });
    const declaredSpec = { target: "", reason: "", duration: undefined };
    const poseKeys = ["spine", "chest", "upperChest", "neck", "head", "leftUpperArm", "rightUpperArm"];
    const stepContext = { allowIdleRoam: false, clockDt: 0, duckDy: 0, duckDz: 0 };
    const lockArms = { hand_l: false, hand_r: false };
    const allowLockArm = name => lockArms[name] === true;

    function abort(reason = "interrupted") {
      const hadPending = !!pending;
      pending = null;
      target = source = "";
      active = false;
      const was = controller.abortBreakout(reason);
      if (rig) {
        rig.vp.setManualRenderMode("docked");
        return rig.vp.abortBreakoutViewport(was, hadPending);
      }
      return was || hadPending;
    }

    function trigger(mode, spec = {}, owner = "declared") {
      const norm = mode === "bleed" || mode === "roam" ? mode : "docked";
      if (norm === "docked") { abort(spec.reason || "docked"); return norm; }
      if (rig && !rig.scene) {
        pending = { mode: norm, spec: { ...spec }, owner };
        return rig.vp.getRenderMode();
      }
      pending = null;
      target = spec.target || "";
      source = owner;
      active = true;
      starts++;
      if (norm === "roam") controller.triggerRoam(spec);
      else controller.triggerBleed(spec);
      if (rig) {
        rig.vp.setManualRenderMode("docked");
        rig.vp.applyTriggeredRenderMode(norm);
      }
      return norm;
    }

    function consume(declared, allowed = true) {
      if (!declared || !Number.isInteger(declared.seq) || declared.seq <= latestSeq) return false;
      latestSeq = declared.seq;
      // Blocked edges are consumed, never replayed after visibility recovers.
      if (declared.mode === "docked") { abort(declared.reason || "declared-docked"); return true; }
      if (!allowed) return false;
      declaredSpec.target = declared.target || "";
      declaredSpec.reason = declared.reason || "";
      declaredSpec.duration = Number.isFinite(declared.durationMs) ? declared.durationMs / 1000 : undefined;
      trigger(declared.mode, declaredSpec);
      return true;
    }

    function step(dt, ctx) {
      stepContext.allowIdleRoam = !!ctx?.allowIdleRoam;
      stepContext.clockDt = ctx?.clockDt || 0;
      stepContext.duckDy = ctx?.duckDy || 0;
      stepContext.duckDz = ctx?.duckDz || 0;
      current = controller.step(dt, stepContext);
      active = current.active;
      if (current.active && !source) source = "legacy";
      if (!current.active) target = source = "";
      if (rig) rig.vp.applyBreakoutTransition(current);
      return current;
    }

    function applyPose(vrm, vrm0) {
      const delta = current.poseDelta;
      if (!delta) return;
      const sign = vrm0 ? -1 : 1;
      for (let i = 0; i < poseKeys.length; i++) {
        const name = poseKeys[i], d = delta[name];
        if (!d || !(d[0] || d[1] || d[2])) continue;
        const q = vrm.humanoid?.getNormalizedBoneNode(name)?.quaternion;
        if (!q) continue;
        // Multiply the already mixed local quaternion by the additive XYZ delta.
        const x = d[0] * sign * 0.5, y = d[1] * 0.5, z = d[2] * sign * 0.5;
        const c1 = Math.cos(x), c2 = Math.cos(y), c3 = Math.cos(z);
        const s1 = Math.sin(x), s2 = Math.sin(y), s3 = Math.sin(z);
        const dx = s1 * c2 * c3 + c1 * s2 * s3, dy = c1 * s2 * c3 - s1 * c2 * s3;
        const dz = c1 * c2 * s3 + s1 * s2 * c3, dw = c1 * c2 * c3 - s1 * s2 * s3;
        q.set(q.x * dw + q.w * dx + q.y * dz - q.z * dy,
          q.y * dw + q.w * dy + q.z * dx - q.x * dz,
          q.z * dw + q.w * dz + q.x * dy - q.y * dx,
          q.w * dw - q.x * dx - q.y * dy - q.z * dz);
      }
    }

    // Ordinary arm ownership stays intact. Desk IK alone permits compensation
    // after the lean; full masks and authored non-desk arm motion always win.
    function deskLockArms(pose, deskIK, ownership) {
      lockArms.hand_l = !pose?.full && (deskIK?.hand_l === true || !ownership?.left);
      lockArms.hand_r = !pose?.full && (deskIK?.hand_r === true || !ownership?.right);
      return lockArms;
    }

    return {
      trigger, abort, consume, step, applyPose, deskLockArms, allowLockArm,
      get active() { return active; },
      get target() { return target; },
      get source() { return source; },
      get hasPending() { return !!pending; },
      get frame() { return current; },
      ready() { if (pending) { const p = pending; trigger(p.mode, p.spec, p.owner); } },
      resetBreakoutDedupe() { latestSeq = -Infinity; abort("authority-reset"); },
      easeOut(reason) { return source === "legacy" && controller.easeOut(reason); },
      abortBreakout: abort,
      setManualMode(mode) { pending = null; target = ""; source = "legacy"; const next = controller.setManualMode(mode); active = next !== "docked"; return next; },
      getState() { return { ...controller.getState(), target, source, seq: latestSeq, env: current.env, starts, deskLeft: lockArms.hand_l, deskRight: lockArms.hand_r }; }
    };
  }

  function classifyKnock({ nowMs, taps, asleep }) {
    if (asleep) {
      taps.length = 0;
      return { kind: "wakeup_jolt", count: 1 };
    }
    while (taps.length && nowMs - taps[0] > 4000) taps.shift();
    taps.push(nowMs);
    const count = taps.length;
    if (count >= 3) {
      taps.length = 0;
      return { kind: "annoyed_tap", count };
    }
    return { kind: "knock_startle", count };
  }

  C.vrmActuators = { createEyeActuator, createBreakoutActuator, classifyKnock };
})(window.WsCompanion);
