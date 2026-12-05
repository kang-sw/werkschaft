// Midwater rework — renderer delta, mirrored from
// agents-plugin-tool/frontend/src/companion-stage/renderer.ts.
//
// compile/program/pass/base/mesh below are line-for-line ports of renderer.ts
// (types erased) so the uniform binding the reworked shaders see here is exactly
// what production binds; layered() and render() are reduced to the arguments the
// midwater preset uses. Only the blocks tagged `PORT:` are new.
//
// Porting checklist (zero-distortion):
//  1. shader-midwater.ts  <- midwater-rework-shader.js (exports are a superset).
//  2. sky-adapter.ts      skyProfileKey(): drop `preset === "midwater" ||`, i.e.
//       return preset === "earth" ? null : preset === "cloud" ? "cirrus" : "ground";
//     (the mockup uses MOCKUP_PROFILE_ALIAS instead because it cannot edit the engine).
//  3. renderer.ts         build("midwater") unchanged in shape; add the occluder
//     pass (see `PORT: occluder`) and call it right before precip.render() when
//     preset === "midwater". Default precip camera/lens apply unchanged.
import { createStageSky, stageWeatherBinder, stageLighting, precipitationActive } from "./engine/companion-stage/sky-adapter.js";
import { createStagePrecip } from "./engine/companion-stage/sky-precip.js";
import { FS_QUAD_VERT } from "./engine/companion-stage/shader-common.js";
import { MIDWATER_FRAG, MIDWATER_OCCLUDER_FRAG, FISH_VERT, FISH_FRAG, fishGeometry } from "./midwater-rework-shader.js";

// MOCKUP SHIM: the real createStageSky() resolves profiles through the real
// skyProfileKey(), which still maps midwater -> null. Any ground preset yields
// the identical "ground" rail-compact sky (all 5 baked layers), so midwater
// borrows that key here. After step 2 of the checklist this alias disappears.
const MOCKUP_PROFILE_ALIAS = { midwater: "meadow" };

const triangle = new Float32Array([-1, -1, 3, -1, -1, 3]);

function compile(gl, type, source) {
  const shader = gl.createShader(type);
  if (!shader) throw new Error("Stage shader allocation failed");
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const log = gl.getShaderInfoLog(shader);
    gl.deleteShader(shader);
    throw new Error(log ?? "Stage shader compilation failed");
  }
  return shader;
}

export function createMidwaterReworkRenderer(gl) {
  const buffers = new Map();
  const arrays = [];
  const programs = [];
  const scenes = new Map();
  const sky = createStageSky(gl);
  let environment = null;
  let lighting = null;
  let precip = null;
  let occluder = null;

  function bind(target, data) {
    const existing = buffers.get(data);
    if (existing) { gl.bindBuffer(target, existing); return; }
    const buffer = gl.createBuffer();
    if (!buffer) throw new Error("Stage buffer allocation failed");
    buffers.set(data, buffer);
    gl.bindBuffer(target, buffer);
    gl.bufferData(target, data, gl.STATIC_DRAW);
  }

  function program(vertex, fragment) {
    const p = gl.createProgram();
    if (!p) throw new Error("Stage program allocation failed");
    programs.push(p);
    const vs = compile(gl, gl.VERTEX_SHADER, vertex);
    try {
      const fs = compile(gl, gl.FRAGMENT_SHADER, fragment);
      gl.attachShader(p, vs);
      gl.attachShader(p, fs);
      gl.deleteShader(fs);
      gl.linkProgram(p);
    } finally {
      gl.deleteShader(vs);
    }
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p) ?? "Stage program link failed");
    return p;
  }

  function pass(vertex, fragment, attributes, count, instances = 0, indices) {
    const p = program(vertex, fragment);
    const vao = gl.createVertexArray();
    if (!vao) throw new Error("Stage vertex array allocation failed");
    arrays.push(vao);
    gl.bindVertexArray(vao);
    let index = 0;
    for (const [data, widths, divisor = 0] of attributes) {
      bind(gl.ARRAY_BUFFER, data);
      const stride = widths.reduce((sum, width) => sum + width, 0) * 4;
      let offset = 0;
      for (const width of widths) {
        gl.enableVertexAttribArray(index);
        gl.vertexAttribPointer(index, width, gl.FLOAT, false, stride, offset);
        gl.vertexAttribDivisor(index, divisor);
        index++;
        offset += width * 4;
      }
    }
    if (indices) bind(gl.ELEMENT_ARRAY_BUFFER, indices);
    gl.bindVertexArray(null);

    const bakedSky = fragment.includes("vec4 sampleBakedSkyRGBA");
    const weather = stageWeatherBinder(gl, p);
    const uniform = (name) => gl.getUniformLocation(p, name);
    const res = uniform("uRes"), dpr = uniform("uDpr"), time = uniform("uTime"), win = uniform("uWin");
    const proj = uniform("uProjection");
    const sunDir = uniform("uSunDir"), sunCol = uniform("uSunCol"), moonDir = uniform("uMoonDir"), moonCol = uniform("uMoonCol");
    const keyDir = uniform("uKeyDir"), keyCol = uniform("uKeyCol"), zen = uniform("uZen"), hor = uniform("uHor");
    const glow = uniform("uGlow"), amb = uniform("uAmb"), misc = uniform("uMisc");

    return (frame) => {
      const tp = lighting ?? frame.tp;
      gl.useProgram(p);
      if (bakedSky) sky.bind(p);
      if (environment) weather(environment);
      gl.uniform2f(res, frame.w, frame.h);
      gl.uniform1f(dpr, frame.dpr);
      gl.uniform1f(time, frame.time);
      gl.uniform4f(win, ...frame.win);
      gl.uniform4f(proj, ...frame.projection);
      if (!bakedSky) gl.uniform3f(sunDir, tp.sunDir[0], tp.sunDir[1], tp.sunDir[2]);
      gl.uniform3f(sunCol, tp.sunCol[0], tp.sunCol[1], tp.sunCol[2]);
      if (!bakedSky) gl.uniform3f(moonDir, tp.moonDir[0], tp.moonDir[1], tp.moonDir[2]);
      gl.uniform3f(moonCol, tp.moonCol[0], tp.moonCol[1], tp.moonCol[2]);
      gl.uniform3f(keyDir, tp.keyDir[0], tp.keyDir[1], tp.keyDir[2]);
      gl.uniform3f(keyCol, tp.keyCol[0], tp.keyCol[1], tp.keyCol[2]);
      gl.uniform3f(zen, tp.zen[0], tp.zen[1], tp.zen[2]);
      gl.uniform3f(hor, tp.hor[0], tp.hor[1], tp.hor[2]);
      gl.uniform3f(glow, tp.glow[0], tp.glow[1], tp.glow[2]);
      gl.uniform3f(amb, tp.amb[0], tp.amb[1], tp.amb[2]);
      gl.uniform4f(misc, tp.stars, tp.night, frame.timeOfDay, tp.mist);
      gl.bindVertexArray(vao);
      if (indices) gl.drawElementsInstanced(gl.TRIANGLES, indices.length, gl.UNSIGNED_SHORT, 0, instances);
      else if (instances) gl.drawArraysInstanced(gl.TRIANGLES, 0, count, instances);
      else gl.drawArrays(gl.TRIANGLES, 0, count);
    };
  }

  const base = (fragment) => pass(FS_QUAD_VERT, fragment, [[triangle, [2]]], 3);
  const mesh = (vs, fs, data, widths, idx, count, ...instanceData) =>
    pass(vs, fs, [[data, widths], ...instanceData.map((a) => [a, [4], 1])], 0, count, idx);

  function layered(background, solids) {
    return (frame) => {
      background(frame);
      gl.depthFunc(gl.LEQUAL);
      for (const draw of solids) draw(frame);
    };
  }

  function build(preset) {
    if (preset !== "midwater") throw new Error(`rework mockup only builds midwater, got ${preset}`);
    // build("midwater") — identical shape to renderer.ts; only the shader module changed.
    const fish = fishGeometry();
    return layered(base(MIDWATER_FRAG), [
      mesh(FISH_VERT, FISH_FRAG, fish.vertices, [3], fish.indices, fish.instances.length / 4, fish.instances),
    ]);
  }

  // PORT: occluder — depth-only full-screen pass; writes depth 0 below the
  // waterline so the shared precipitation (LEQUAL) never falls underwater.
  function waterOccluder(frame) {
    occluder ??= base(MIDWATER_OCCLUDER_FRAG);
    gl.colorMask(false, false, false, false);
    gl.depthMask(true);
    gl.depthFunc(gl.ALWAYS);
    occluder(frame);
    gl.colorMask(true, true, true, true);
  }

  const profilePreset = (preset) => MOCKUP_PROFILE_ALIAS[preset] ?? preset;
  return {
    setPreset: (preset) => sky.setPreset(profilePreset(preset)),
    applyWeatherState: sky.applyWeatherState,
    setRuntimeBlend: sky.setRuntimeBlend,
    needsActiveCadence: sky.needsActiveCadence,
    getProfileKey: sky.getProfileKey,
    getEnvironment: () => environment, // mockup inspection only
    render(preset, frame) {
      sky.setPreset(profilePreset(preset));
      environment = sky.update(frame.time);
      lighting = environment ? stageLighting(environment) : null;
      let draw = scenes.get(preset);
      if (!draw) { draw = build(preset); scenes.set(preset, draw); }
      if (environment) {
        gl.bindFramebuffer(gl.FRAMEBUFFER, null);
        gl.disable(gl.BLEND);
        gl.disable(gl.CULL_FACE);
      }
      gl.enable(gl.SCISSOR_TEST);
      gl.viewport(0, 0, frame.w, frame.h);
      gl.scissor(0, frame.y, frame.w, frame.rows);
      gl.enable(gl.DEPTH_TEST);
      gl.depthMask(true);
      gl.depthFunc(gl.ALWAYS);
      gl.clear(gl.DEPTH_BUFFER_BIT);
      draw(frame);
      if (sky.getProfileKey() === "ground" && precipitationActive(environment)) {
        precip ??= createStagePrecip(gl);
        if (preset === "midwater") waterOccluder(frame); // PORT: occluder hook
        const elev = frame.win[3];
        const camera = [0, 1.3 + 3.7 * elev, 0];
        const lens = [0.02 + 0.12 * elev, 0.15, 90];
        precip.render(frame, environment, sky.getPrecipCount(), preset !== "ocean", camera, lens);
      }
      gl.bindVertexArray(null);
      gl.depthMask(true);
      gl.disable(gl.DEPTH_TEST);
      gl.disable(gl.SCISSOR_TEST);
    },
    dispose() {
      sky.dispose();
      precip?.dispose();
      precip = null;
      gl.useProgram(null);
      for (const vao of arrays) gl.deleteVertexArray(vao);
      for (const buffer of buffers.values()) gl.deleteBuffer(buffer);
      for (const p of programs) gl.deleteProgram(p);
      scenes.clear();
      arrays.length = programs.length = 0;
      buffers.clear();
    },
  };
}
