(function (C) {
  "use strict";
  const MAX_SPRING_STEP = 1 / 60;
  function createSpringStepper({ state: S }) {
    const springSnapshots = [];
    let lastMark = null;
    function mark(now) {
      if (lastMark !== null && now - lastMark > 250) S.vrm.springBoneManager?.reset?.();
      lastMark = now;
    }
    // Match three-vrm's subsystem order; only springs receive capped time.
    function update(dt, kick) {
      const vrm = S.vrm;
      vrm.humanoid.update();
      vrm.lookAt?.update(dt);
      vrm.expressionManager?.update();
      vrm.nodeConstraintManager?.update();
      updateSprings(dt, kick);
      if (vrm.materials) for (let i = 0; i < vrm.materials.length; i++) vrm.materials[i].update?.(dt);
    }
    function substep(dt) {
      const physicsDt = Math.min(dt, 0.05);
      const n = Math.min(4, Math.ceil(physicsDt / MAX_SPRING_STEP));
      for (let i = 0; i < n; i++) S.vrm.springBoneManager?.update(physicsDt / n);
    }
    function updateSprings(dt, kick) {
      const joints = kick && S.vrm.springBoneManager?.joints;
      if (!joints?.size) { substep(dt); return; }
      let count = 0;
      try {
        for (const { settings } of joints) {
          const { gravityPower, gravityDir } = settings;
          const saved = springSnapshots[count] ?? (springSnapshots[count] = {});
          count++;
          saved.settings = settings;
          saved.power = gravityPower;
          saved.x = gravityDir.x;
          saved.y = gravityDir.y;
          saved.z = gravityDir.z;
          // Add a bounded impulse to the authored gravity vector.
          gravityDir.multiplyScalar(gravityPower);
          gravityDir.y += kick;
          gravityDir.z += kick * 0.35;
          settings.gravityPower = gravityDir.length();
          gravityDir.normalize();
        }
        substep(dt);
      } finally {
        while (count) {
          const saved = springSnapshots[--count];
          saved.settings.gravityPower = saved.power;
          saved.settings.gravityDir.set(saved.x, saved.y, saved.z);
          saved.settings = null;
        }
      }
    }

    return { update, mark, clear() { springSnapshots.length = 0; lastMark = null; } };
  }
  C.vrmSpring = { createSpringStepper };
})(window.WsCompanion = window.WsCompanion || {});
