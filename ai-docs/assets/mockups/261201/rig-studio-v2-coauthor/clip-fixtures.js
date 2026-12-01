// Official clip/v2 standard library & demo fixtures for Rig Studio v2 mockup.
(function (global) {
  "use strict";

  global.MockClipStdFixtures = {
    "std:motion/phone_check": {
      schema: "ws-companion-clip/v2",
      key: "phone_check",
      mask: "touched",
      dur: 2.74,
      fade: [0.22, 0.3],
      loop: [0.85, 2.2],
      steps: [
        ["at", 0],
        ["prop", "phone", ["attach", "desk#spot"], { show: true, rot_of: "desk#spot" }],
        ["blend", "std:fx/breath-calm", { id: "breath", mode: "add" }],
        ["at", 0.15],
        ["ik", "hand_l", ["pos_of", "phone#grip"], { rot_of: "phone#grip", arc: [0, 0.06, 0], dur: 0.25, ease: "ease_out" }],
        ["blend", "std:hand/phone-grip", { side: "left", dur: 0.2 }],
        ["at", 0.42],
        ["mark", "grab"],
        ["prop", "phone", ["attach", "palm_l"], { dur: 0.1 }],
        ["ik", "hand_l", ["rel", "chest", 0.16, 0.2, 0.29], { dur: 0.35, ease: "spring" }],
        ["ik", "head", ["pos_of", "phone#screen"], { split: 0.48, dur: 0.3 }],
        ["look", ["pos_of", "phone#screen"], { dur: 0.25 }],
        ["expr", "curious", 0.5, { dur: 0.25 }],
        ["at", 0.85],
        ["mark", "tap_loop"],
        ["ik", "hand_r", ["uv_of", "phone#screen", 0.45, 0.52, ["add", 0.025, ["pulse", -0.022, 3.2, 0.35]]], { tip: "index", solver: "phone_tap", dur: 0.28, ease: "spring" }],
        ["blend", "std:hand/point", { side: "right", dur: 0.2 }],
        ["at", 2.2],
        ["mark", "putdown"],
        ["ik_off", "hand_r", { dur: 0.28 }],
        ["blend_off", "std:hand/point", { side: "right", dur: 0.2 }],
        ["prop", "phone", ["attach", "desk#spot"], { rot_of: "desk#spot", dur: 0.25 }],
        ["ik_off", "hand_l", { dur: 0.3 }],
        ["ik_off", "head", { dur: 0.3 }],
        ["expr", "curious", 0, { dur: 0.25 }],
        ["at", 2.45],
        ["blend_off", "std:hand/phone-grip", { side: "left", dur: 0.25 }]
      ]
    },
    "std:motion/wave": {
      schema: "ws-companion-clip/v2",
      key: "wave",
      mask: "touched",
      dur: 1.35,
      fade: [0.15, 0.22],
      steps: [
        ["at", 0],
        ["pose", {
          rightUpperArm: [0, 14, 29],
          rightLowerArm: [-16, 6, -112],
          rightHand: [0, -8, 0]
        }, { dur: 0.27, ease: "ease_out" }],
        ["blend", "std:hand/open", { side: "right", dur: 0.2 }],
        ["expr", "happy", 0.38, { dur: 0.24 }],
        ["at", 0.27],
        ["bone", "rightHand", 0, -8, ["osc", 23, 2.7, 0.27], { dur: 0.12 }],
        ["at", 1.02],
        ["bone", "rightHand", 0, -8, 0, { dur: 0.12 }]
      ]
    },
    "std:motion/coffee": {
      schema: "ws-companion-clip/v2",
      key: "coffee",
      mask: "touched",
      dur: 2.72,
      fade: [0.15, 0.22],
      steps: [
        ["at", 0],
        ["prop", "coffee", ["attach", "desk#spot"], { show: true, pos: [-0.15, 0, 0] }],
        ["at", 0.1],
        ["ik", "hand_r", ["pos_of", "coffee#grip"], { rot_of: "coffee#grip", arc: [0, 0.04, 0], dur: 0.29, ease: "ease_out" }],
        ["look", ["pos_of", "coffee#grip"], { dur: 0.26, w: 0.7 }],
        ["blend", "std:hand/fist", { side: "right", w: 0.78, dur: 0.22 }],
        ["at", 0.41],
        ["mark", "grab"],
        ["prop", "coffee", ["attach", "palm_r"], { dur: 0.12 }],
        ["ik", "hand_r", ["rel", "head#chin", -0.13, -0.027, 0.23], { rot_of: "head", rot: [-12, 0, 0], dur: 0.48 }],
        ["at", 0.94],
        ["mark", "sip"],
        ["ik", "hand_r", ["rel", "head#chin", -0.11, -0.021, 0.2], { rot_of: "head", rot: [-27, 0, 0], dur: 0.24 }],
        ["expr", "half_lid", 0.37, { dur: 0.22 }],
        ["at", 1.45],
        ["ik", "hand_r", ["rel", "chest", -0.28, -0.26, 0.34], { rot: [0, 0, 0], dur: 0.4 }],
        ["look", ["pos_of", "desk#spot"], { dur: 0.35, w: 0.5 }],
        ["expr", "half_lid", 0, { dur: 0.3 }],
        ["at", 1.87],
        ["mark", "putdown"],
        ["prop", "coffee", ["attach", "desk#spot"], { pos: [-0.15, 0, 0], dur: 0.29 }],
        ["ik", "hand_r", ["pos_of", "coffee#grip"], { rot_of: "coffee#grip", dur: 0.29 }],
        ["at", 2.18],
        ["ik_off", "hand_r", { dur: 0.34 }],
        ["blend_off", "std:hand/fist", { side: "right", dur: 0.31 }],
        ["at", 2.49],
        ["prop", "coffee", ["attach", "desk#spot"], { show: false, pos: [-0.15, 0, 0] }]
      ]
    },
    "std:motion/headrub": {
      schema: "ws-companion-clip/v2",
      key: "headrub",
      mask: "touched",
      dur: 1.88,
      fade: [0.15, 0.22],
      steps: [
        ["at", 0],
        ["bone", "head", 9, -7, 8, { dur: 0.29 }],
        ["expr", "half_lid", 0.55, { dur: 0.29 }],
        ["ik", "hand_r", ["rel", "head#cheek", -0.105, 0.09, -0.055], { rot_of: "head", rot: [0, 12, -28], arc: [-0.06, 0.06, 0], dur: 0.34 }],
        ["blend", "std:hand/open", { side: "right", dur: 0.23 }],
        ["at", 0.34],
        ["ik", "hand_r", ["rel", "head#cheek", -0.105, ["add", 0.085, ["osc", 0.025, 2.5]], -0.055], { rot_of: "head", rot: [0, 12, ["add", -28, ["osc", 8, 2.5, 0.12]]], dur: 0.16 }],
        ["at", 1.47],
        ["ik_off", "hand_r", { dur: 0.36 }],
        ["blend_off", "std:hand/open", { side: "right", dur: 0.27 }]
      ]
    },
    "std:motion/point": {
      schema: "ws-companion-clip/v2",
      key: "point",
      mask: "touched",
      dur: 1.15,
      fade: [0.15, 0.22],
      steps: [
        ["at", 0],
        ["ik", "hand_r", ["rel", "shoulder_r", -0.6, -0.04, 0.69], { rot: [0, 48, 4], arc: [0, 0.04, 0], dur: 0.24, ease: "ease_out" }],
        ["blend", "std:hand/point", { side: "right", dur: 0.19 }],
        ["look", ["rel", "shoulder_r", -0.9, -0.04, 1.25], { w: 0.5, dur: 0.24 }],
        ["at", 0.82],
        ["ik_off", "hand_r", { dur: 0.28 }],
        ["blend_off", "std:hand/point", { side: "right", dur: 0.24 }]
      ]
    },
    "std:motion/cheer": {
      schema: "ws-companion-clip/v2",
      key: "cheer",
      mask: "touched",
      dur: 1.44,
      fade: [0.15, 0.22],
      steps: [
        ["at", 0],
        ["pose", { leftUpperArm: [0, -24, -32], rightUpperArm: [0, 24, 32], leftLowerArm: [0, -18, 68], rightLowerArm: [0, 18, -68] }, { dur: 0.11, ease: "ease_out" }],
        ["at", 0.11],
        ["pose", { leftUpperArm: [0, -12, 64], rightUpperArm: [0, 12, -64], leftLowerArm: [0, -8, 21], rightLowerArm: [0, 8, -21] }, { dur: 0.22, ease: "ease_out_back" }],
        ["blend", "std:hand/fist", { dur: 0.14 }],
        ["expr", "happy", 0.9, { dur: 0.22 }],
        ["at", 0.5],
        ["pose", { leftUpperArm: [0, -10, 32], rightUpperArm: [0, 10, -32], leftLowerArm: [0, -12, 42], rightLowerArm: [0, 12, -42] }, { dur: 0.14 }],
        ["at", 0.64],
        ["pose", { leftUpperArm: [0, -9, 57], rightUpperArm: [0, 9, -57], leftLowerArm: [0, -10, 26], rightLowerArm: [0, 10, -26] }, { dur: 0.2, ease: "ease_out" }],
        ["at", 0.88],
        ["blend", "std:hand/peace", { side: "right", dur: 0.18 }],
        ["blend_off", "std:hand/fist", { dur: 0.18 }]
      ]
    },
    "std:pose/idle-relaxed": {
      schema: "ws-companion-clip/v2",
      key: "idle_relaxed",
      mask: "touched",
      dur: 4,
      loop: true,
      steps: [
        ["at", 0],
        ["pose", {
          spine: [1.6, 0, 0],
          chest: [1.4, 0, 0],
          leftShoulder: [0, 0, -2],
          rightShoulder: [0, 0, 2],
          leftUpperArm: [0, -9, -72],
          rightUpperArm: [0, 9, 72],
          leftLowerArm: [0, -15, -5],
          rightLowerArm: [0, 15, 5]
        }, { dur: 0.3 }],
        ["blend", "std:fx/breath-calm", { mode: "add" }]
      ]
    },
    "std:hand/phone-grip": {
      schema: "ws-companion-clip/v2",
      key: "phone_grip",
      mask: "hands",
      dur: 1,
      steps: [
        ["at", 0],
        ["pose", {
          leftThumbMetacarpal: [59, -41, -19],
          leftIndexProximal: [0, 6, -66],
          leftMiddleProximal: [0, 4, -63],
          leftRingProximal: [0, 8, -63],
          leftLittleProximal: [0, 3, -60]
        }]
      ]
    },
    "std:hand/open": {
      schema: "ws-companion-clip/v2",
      key: "open",
      mask: "hands",
      dur: 1,
      steps: [
        ["at", 0],
        ["pose", {
          leftThumbMetacarpal: [9, 16, -6],
          leftIndexProximal: [0, -4, -5],
          rightThumbMetacarpal: [9, -16, 6],
          rightIndexProximal: [0, 4, 5]
        }]
      ]
    },
    "std:fx/breath-calm": {
      schema: "ws-companion-clip/v2",
      key: "breath_calm",
      mask: "touched",
      blend: "add",
      dur: 4,
      loop: true,
      steps: [
        ["at", 0],
        ["bone", "spine", ["osc", 0.45, 0.25], 0, 0],
        ["bone", "chest", ["osc", 0.72, 0.25, 0.08], 0, 0]
      ]
    },
    "std:fx/nod": {
      schema: "ws-companion-clip/v2",
      key: "nod",
      mask: "head",
      blend: "add",
      dur: 0.62,
      steps: [
        ["at", 0],
        ["bone", "head", 0, 0, 0],
        ["at", 0.08],
        ["bone", "head", 13, 0, 0, { dur: 0.18, ease: "ease_in" }],
        ["at", 0.26],
        ["bone", "head", -3, 0, 0, { dur: 0.2, ease: "ease_out" }],
        ["at", 0.46],
        ["bone", "head", 0, 0, 0, { dur: 0.16 }]
      ]
    }
  };
})(window);
