// One companion stage canvas. measure()/render() mirror
// agents-plugin-tool/frontend/src/companion-stage-window.ts for a pinned
// ("scene-front") bay: DPR <= 1.25 under the 2.1M backing-pixel budget,
// uWin = [paneW, frameHeight(paneW, paneH, true), 0, elevation], window projection.
import { createRenderer } from "./engine/companion-stage/renderer.js";
import { palette } from "./engine/companion-stage/palette.js";
import { frameHeight, projection } from "./engine/companion-stage/window-geometry.js";
import { evaluateRuntimeBlend } from "./engine/scenery/runtime-blend.js";
import { createMidwaterBreachRenderer } from "./midwater-breach-pass.js";

const PRESET = "midwater";

export function createStageView({ canvas, pane, kind, onError }) {
  const gl = canvas.getContext("webgl2", { alpha: false, antialias: true, depth: true, preserveDrawingBuffer: true });
  if (!gl) throw new Error("WebGL2 unavailable");
  const renderer = kind === "before" ? createRenderer(gl) : createMidwaterBreachRenderer(gl);
  const state = { w: 1, h: 1, dpr: 1, y: 0, rows: 0, win: [1, 1, 0, 0], projection: [0, 0, 0, 0], time: 0, timeOfDay: 0, tp: palette(0), hold: false };
  let envKey = "", appliedSeed, failed = false, frames = 0, lastMs = 0, glErrors = 0;

  function measure(elevation) {
    const rect = pane.getBoundingClientRect();
    if (!rect.width || !rect.height) return false;
    let dpr = Math.min(devicePixelRatio || 1, 1.25);
    dpr *= Math.min(1, Math.sqrt(2_100_000 / (rect.width * rect.height * dpr * dpr)));
    const w = Math.max(1, Math.round(rect.width * dpr)), h = Math.max(1, Math.round(rect.height * dpr));
    state.w = w; state.h = h; state.dpr = dpr; state.y = 0; state.rows = h;
    const scale = frameHeight(rect.width, rect.height, true);
    state.win = [rect.width, scale, 0, elevation];
    state.projection = projection(w / dpr, h / dpr, rect.width, scale, 0);
    if (canvas.width !== w) canvas.width = w;
    if (canvas.height !== h) canvas.height = h;
    return true;
  }

  // env: { date: Date, payload: WeatherStatePayload, key: string } from mock-api.
  function applyEnvironment(env, time) {
    state.timeOfDay = env.date.getHours() + env.date.getMinutes() / 60;
    state.tp = palette(state.timeOfDay);
    if (kind === "before") return; // legacy midwater has no shared sky (skyProfileKey -> null)
    const blend = evaluateRuntimeBlend(env.date, time, env.payload);
    if (env.key !== envKey || appliedSeed !== blend.seed) {
      renderer.applyWeatherState({ ...blend.weatherState, seed: blend.seed, archetype: blend.archetype });
      appliedSeed = blend.seed;
    }
    renderer.setRuntimeBlend(blend);
    envKey = env.key;
  }

  return {
    kind,
    breach: renderer.breach ?? null,
    water: renderer.water ?? null, // lens-water sim (inspection only)
    get frames() { return frames; },
    get lastMs() { return lastMs; },
    get dpr() { return state.dpr; },
    get size() { return [state.w, state.h]; },
    get failed() { return failed; },
    get glErrors() { return glErrors; },
    busy: () => !!renderer.needsActiveCadence?.(),
    skyBusy: () => !!(renderer.skyBusy ?? renderer.needsActiveCadence)?.(),
    environment: () => renderer.getEnvironment?.() ?? null,
    render(env, time, elevation, refreshEnv, hold = false) {
      if (failed || !measure(elevation)) return false;
      const t0 = performance.now();
      try {
        if (refreshEnv || env.key !== envKey) applyEnvironment(env, time);
        state.time = time;
        state.hold = hold;
        renderer.render(PRESET, state);
        const err = frames < 3 || frames % 60 === 0 ? gl.getError() : gl.NO_ERROR;
        if (err !== gl.NO_ERROR) { glErrors++; throw new Error(`WebGL error 0x${err.toString(16)} after ${kind} frame ${frames}`); }
        frames++;
      } catch (error) {
        failed = true;
        onError?.(kind, error);
      }
      lastMs = performance.now() - t0;
      return true;
    },
    dispose() { renderer.dispose(); },
  };
}
