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

  C.vrmActuators = { createEyeActuator };
})(window.WsCompanion);
