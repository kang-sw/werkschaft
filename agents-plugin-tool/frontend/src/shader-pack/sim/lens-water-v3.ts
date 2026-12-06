import { createBreachState, LENS_R } from "./lens-water-state.ts";
import { createLensWaterSim, ISO, HAZE_T } from "./lens-water-sim.ts";
import { createLensWaterGL } from "./lens-water-gl.ts";
import type { SimPreset } from "./types.ts";

const smoothstep = (a: number, b: number, x: number): number => {
  const t = Math.min(1, Math.max(0, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
};
export const lineOf = (camY: number): number => 0.5 - 0.5 * camY / LENS_R;

/** Trusted preset: state and arrays live across frames; captures replay off the live path. */
export function createLensWaterV3(gl: WebGL2RenderingContext): SimPreset {
  const breach = createBreachState(), water = createLensWaterSim();
  let waterGL = createLensWaterGL(gl), context = gl, lost = false;
  let width = 0, height = 0, emergeAge = 1e3, plungeAge = 1e3, poseKey = "";
  let trailDirty = false;
  const uniforms = {
    uBreach: new Float32Array(4), uBreachT: new Float32Array(4),
    uWater: new Float32Array([0, 0, 0, 1]), uWaterTex: new Float32Array([1, 1, ISO, 1]),
  };

  function pack(): void {
    const u = breach.snapshot();
    uniforms.uBreach.set(u.breach); uniforms.uBreachT.set(u.timers);
    const wet = water.isWet(), w = uniforms.uWater, tex = uniforms.uWaterTex;
    if (wet) {
      const t = water.time, info = waterGL.info();
      w[0] = t; w[1] = 1; w[2] = 0.8 * (1 - smoothstep(0.15, HAZE_T, t)); w[3] = info[2];
      tex[0] = info[0]; tex[1] = info[1]; tex[2] = ISO; tex[3] = info[3];
    } else {
      w[0] = w[1] = w[2] = 0; w[3] = 1;
      tex[0] = tex[1] = tex[3] = 1; tex[2] = ISO;
    }
  }
  function render(line: number): void {
    if (lost || !water.isWet()) return;
    if (trailDirty) { waterGL.clearTrail(); waterGL.restampAll(); trailDirty = false; }
    waterGL.render(water, line);
  }
  pack();
  return {
    id: "lens-water-v3",
    uniforms,
    ensure(w, h) {
      if (!(w > 0 && h > 0 && Number.isFinite(w) && Number.isFinite(h))) throw new RangeError("invalid lens water dimensions");
      width = w; height = h;
      water.prepare(w / h);
      if (!lost) waterGL.ensure(w, h);
      pack();
    },
    step(input) {
      if (input.width !== width || input.height !== height || !width || !height) {
        throw new Error("ensure lens water dimensions before step");
      }
      const u = input.hold ? breach.snapshot() : breach.update(input.camY, input.dtSeconds);
      const eAge = u.timers[0], pAge = u.timers[1], line = lineOf(u.camY), aspect = width / height;
      if (input.hold) {
        const key = eAge < 100 && u.camY > 0 ? `${eAge}|${u.timers[2]}|${aspect.toFixed(4)}|${line.toFixed(4)}` : "";
        if (key !== poseKey) {
          poseKey = key;
          if (key) water.advanceTo(eAge, u.timers[2], aspect, line, u.breach[1] > 0 ? 1 : 0);
          else water.clear();
          waterGL.restampAll();
        }
      } else {
        poseKey = "";
        if (pAge < plungeAge || u.camY < -0.05) water.clear();
        else if (eAge < emergeAge) {
          water.reset(u.timers[2], aspect, Math.max(0.62, u.breach[1]));
          if (!lost) waterGL.clearTrail(); else trailDirty = true;
        } else if (water.isWet()) water.step(input.dtSeconds, line);
      }
      emergeAge = eAge; plungeAge = pAge;
      render(line); pack();
    },
    publish(bank) {
      const u = breach.snapshot();
      bank.set("breachActive", Number(breach.isActive()));
      bank.set("lensWet", Number(water.isWet()));
      bank.set("emergeEnergy", u.breach[1]); bank.set("plungeEnergy", u.breach[2]);
      bank.set("camTilt", u.camera[2]);
    },
    outputTexture(name) { return lost ? null : waterGL.textures[name === "field" ? 0 : 1]; },
    isActive: () => breach.isActive() || water.isWet(),
    pose(input) { breach.pose(input); pack(); },
    advanceTo(age, seed, aspect, lineY, amp = 1) {
      water.advanceTo(age, seed, aspect, lineY, amp);
      trailDirty = true; render(lineY); pack();
    },
    snapshot() { return { id: "lens-water-v3", breach: breach.save(), water: water.snapshot(), emergeAge, plungeAge, poseKey }; },
    restore(saved) {
      breach.restore(saved.breach); water.restore(saved.water);
      emergeAge = saved.emergeAge; plungeAge = saved.plungeAge; poseKey = saved.poseKey;
      trailDirty = true; pack();
    },
    onContextLost() { lost = true; waterGL.onContextLost(); },
    onContextRestored(next = context) {
      context = next; waterGL = createLensWaterGL(context); lost = false;
      if (width && height) waterGL.ensure(width, height);
      trailDirty = true; render(lineOf(breach.snapshot().camY)); pack();
    },
    estimateBytes: (w, h) => waterGL.estimateBytes(w, h),
    dispose() { if (!lost) waterGL.dispose(); water.clear(); },
  };
}
