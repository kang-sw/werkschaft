// Dynamic waterline-breach midwater — renderer delta, mirrored from
// agents-plugin-tool/frontend/src/companion-stage/renderer.ts.
//
// compile/program/pass/base/mesh are line-for-line ports of renderer.ts (types
// erased); pass() additionally binds the breach uniforms. Blocks tagged `PORT:`
// are new for production.
//
// Porting checklist (zero-distortion):
//  1. shader-midwater.ts      <- midwater-breach-shader.js (+ midwater-breach-lens.js)
//  2. midwater-breach-state.ts <- midwater-breach-state.js (pure, no DOM/GL)
//     midwater-breach-sim.ts   <- midwater-breach-sim.js (pure lens-water physics)
//     shader-midwater-water.ts <- midwater-breach-water.js (field + trail targets)
//  3. sky-adapter.ts          skyProfileKey(): midwater -> "ground" (the mockup
//     aliases midwater to meadow below because it cannot edit the engine).
//  4. renderer.ts             build("midwater") draws into the scene target, then
//     the lens pass resolves to the canvas (see `PORT: scene target`/`PORT: lens`).
//     needsActiveCadence() ORs breach.isActive() and the lens water's isWet(),
//     so companion-stage-window's activeFPS() runs 30 FPS only while a breach
//     effect decays or water is still on the glass, 6 FPS when idle; a dry
//     glass skips the sim and both offscreen water passes entirely.
import { createStageSky, stageWeatherBinder, stageLighting, precipitationActive } from "./engine/companion-stage/sky-adapter.js";
import { createStagePrecip } from "./engine/companion-stage/sky-precip.js";
import { FS_QUAD_VERT } from "./engine/companion-stage/shader-common.js";
import { BREACH_SCENE_FRAG, BREACH_OCCLUDER_FRAG, FISH_VERT, FISH_FRAG, fishGeometry } from "./midwater-breach-shader.js";
import { BREACH_LENS_FRAG } from "./midwater-breach-lens.js";
import { createBreachState, LENS_R } from "./midwater-breach-state.js";
import { createLensWaterSim, ISO, HAZE_T } from "./midwater-breach-sim.js";
import { createLensWaterGL } from "./midwater-breach-water.js";

// MOCKUP SHIM: the real skyProfileKey() still maps midwater -> null. Any ground
// preset yields the identical "ground" rail-compact sky (all 5 baked layers).
const MOCKUP_PROFILE_ALIAS = { midwater: "meadow" };

const triangle = new Float32Array([-1, -1, 3, -1, -1, 3]);
const ss = (a, b, x) => { const t = Math.min(1, Math.max(0, (x - a) / (b - a))); return t * t * (3 - 2 * t); };
// Mean waterline on the glass in pane heights (the shader adds the wave shape).
const lineOf = (camY) => 0.5 - 0.5 * camY / LENS_R;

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

export function createMidwaterBreachRenderer(gl, options = {}) {
  const buffers = new Map();
  const arrays = [];
  const programs = [];
  const sky = createStageSky(gl);
  const breach = options.breach ?? createBreachState();
  let environment = null;
  let lighting = null;
  let precip = null;
  let scene = null;
  let previousTime;
  // PORT: scene target (tonemapped RGBA8 + depth for the fish / precipitation).
  const target = { fbo: null, tex: null, depth: null, w: 0, h: 0 };
  // PORT: lens water (physics + offscreen metaball field / wet-trail targets).
  const water = createLensWaterSim();
  const waterGL = createLensWaterGL(gl);
  const lw = { emergeAge: 1e3, plungeAge: 1e3, poseKey: "", on: false };   // 1e3 = "never" (state timers)

  function bind(t, data) {
    const existing = buffers.get(data);
    if (existing) { gl.bindBuffer(t, existing); return; }
    const buffer = gl.createBuffer();
    if (!buffer) throw new Error("Stage buffer allocation failed");
    buffers.set(data, buffer);
    gl.bindBuffer(t, buffer);
    gl.bufferData(t, data, gl.STATIC_DRAW);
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
    // PORT: breach uniforms
    const uBreach = uniform("uBreach"), uBreachT = uniform("uBreachT"), uCam = uniform("uCam"), uScene = uniform("uScene");
    const uField = uniform("uField"), uTrail = uniform("uTrail"), uWater = uniform("uWater"), uWaterTex = uniform("uWaterTex");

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
      if (frame.breach) {
        gl.uniform4f(uBreach, ...frame.breach);
        gl.uniform4f(uBreachT, ...frame.breachT);
        gl.uniform4f(uCam, ...frame.cam);
      }
      if (uScene) {
        gl.activeTexture(gl.TEXTURE0);
        gl.bindTexture(gl.TEXTURE_2D, target.tex);
        gl.uniform1i(uScene, 0);
      }
      if (uField && frame.water) {
        const [fieldTex, trailTex] = waterGL.textures;
        gl.activeTexture(gl.TEXTURE1); gl.bindTexture(gl.TEXTURE_2D, fieldTex); gl.uniform1i(uField, 1);
        gl.activeTexture(gl.TEXTURE2); gl.bindTexture(gl.TEXTURE_2D, trailTex); gl.uniform1i(uTrail, 2);
        gl.activeTexture(gl.TEXTURE0);
        gl.uniform4f(uWater, ...frame.water);
        gl.uniform4f(uWaterTex, ...frame.waterTex);
      }
      gl.bindVertexArray(vao);
      if (indices) gl.drawElementsInstanced(gl.TRIANGLES, indices.length, gl.UNSIGNED_SHORT, 0, instances);
      else if (instances) gl.drawArraysInstanced(gl.TRIANGLES, 0, count, instances);
      else gl.drawArrays(gl.TRIANGLES, 0, count);
    };
  }

  const base = (fragment) => pass(FS_QUAD_VERT, fragment, [[triangle, [2]]], 3);
  const mesh = (vs, fs, data, widths, idx, count, ...instanceData) =>
    pass(vs, fs, [[data, widths], ...instanceData.map((a) => [a, [4], 1])], 0, count, idx);

  function build() {
    const fish = fishGeometry();
    return {
      world: base(BREACH_SCENE_FRAG),
      fish: mesh(FISH_VERT, FISH_FRAG, fish.vertices, [3], fish.indices, fish.instances.length / 4, fish.instances),
      occluder: base(BREACH_OCCLUDER_FRAG),
      lens: base(BREACH_LENS_FRAG),
    };
  }

  function ensureTarget(w, h) {
    if (target.fbo && target.w === w && target.h === h) return;
    target.tex ??= gl.createTexture();
    target.depth ??= gl.createRenderbuffer();
    target.fbo ??= gl.createFramebuffer();
    gl.bindTexture(gl.TEXTURE_2D, target.tex);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, w, h, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.bindRenderbuffer(gl.RENDERBUFFER, target.depth);
    gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT24, w, h);
    gl.bindRenderbuffer(gl.RENDERBUFFER, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, target.tex, 0);
    gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, target.depth);
    const status = gl.checkFramebufferStatus(gl.FRAMEBUFFER);
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    if (status !== gl.FRAMEBUFFER_COMPLETE) throw new Error(`breach scene target incomplete: 0x${status.toString(16)}`);
    target.w = w; target.h = h; target.mip = false;
  }

  // PORT: lens water lifecycle. An emerge crossing (emergeAge restarts) seeds
  // the sim; a plunge or a submerged lens washes it off. Held poses replay the
  // physics deterministically from the crossing to emergeAge in 16 ms steps.
  function updateWater(u, dt, hold, aspect) {
    const eAge = u.timers[0], pAge = u.timers[1], line = lineOf(u.camY);
    if (hold) {
      const key = eAge < 100 && u.camY > 0 ? `${eAge}|${u.timers[2]}|${aspect.toFixed(4)}|${line.toFixed(4)}` : "";
      if (key !== lw.poseKey) {
        lw.poseKey = key;
        if (key) water.advanceTo(eAge, u.timers[2], aspect, line, u.breach[1] > 0 ? 1 : 0);
        else water.clear();
        waterGL.restampAll();
      }
    } else {
      lw.poseKey = "";
      if (pAge < lw.plungeAge || u.camY < -0.05) water.clear();
      else if (eAge < lw.emergeAge) { water.reset(u.timers[2], aspect, Math.max(0.62, u.breach[1])); waterGL.clearTrail(); }
      else water.step(dt, line);
    }
    lw.emergeAge = eAge; lw.plungeAge = pAge;
    lw.on = water.isWet();
    return line;
  }

  const profilePreset = (preset) => MOCKUP_PROFILE_ALIAS[preset] ?? preset;
  return {
    breach,
    setPreset: (preset) => sky.setPreset(profilePreset(preset)),
    applyWeatherState: sky.applyWeatherState,
    setRuntimeBlend: sky.setRuntimeBlend,
    // PORT: cadence hook — breach decay needs 30 FPS, otherwise the sky decides.
    needsActiveCadence: () => breach.isActive() || water.isWet() || sky.needsActiveCadence(),
    water, // mockup inspection only (sim stats)
    getProfileKey: sky.getProfileKey,
    getEnvironment: () => environment, // mockup inspection only
    skyBusy: () => sky.needsActiveCadence(), // mockup capture hook: sky bake still refining
    // frame.hold: keep the breach state as posed (deterministic captures).
    render(preset, frame) {
      if (preset !== "midwater") throw new Error(`breach mockup only builds midwater, got ${preset}`);
      sky.setPreset(profilePreset(preset));
      environment = sky.update(frame.time);
      lighting = environment ? stageLighting(environment) : null;
      const dt = previousTime === undefined ? 0 : Math.max(0, frame.time - previousTime);
      previousTime = frame.time;
      const u = frame.hold ? breach.snapshot() : breach.update(frame.win[3], dt);
      frame.breach = u.breach; frame.breachT = u.timers; frame.cam = u.camera;
      scene ??= build();
      const camY = u.camY;

      // PORT: lens water — offscreen field + trail, skipped while the glass is dry.
      const line = updateWater(u, dt, frame.hold, frame.w / frame.h);
      waterGL.ensure(frame.w, frame.h);   // allocation only (no-op unless resized)
      if (lw.on) {
        waterGL.render(water, line);
        const t = water.time;
        const info = waterGL.info();
        frame.water = [t, 1, 0.8 * (1 - ss(0.15, HAZE_T, t)), info[2]];
        frame.waterTex = [info[0], info[1], ISO, info[3]];
      } else frame.water = [0, 0, 0, 1], frame.waterTex = [1, 1, ISO, 1];

      ensureTarget(frame.w, frame.h);
      gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo); // PORT: scene target
      gl.disable(gl.BLEND);
      gl.disable(gl.CULL_FACE);
      gl.enable(gl.SCISSOR_TEST);
      gl.viewport(0, 0, frame.w, frame.h);
      gl.scissor(0, 0, frame.w, frame.h);
      gl.enable(gl.DEPTH_TEST);
      gl.depthMask(true);
      gl.depthFunc(gl.ALWAYS);
      gl.clear(gl.DEPTH_BUFFER_BIT);
      scene.world(frame);
      gl.depthFunc(gl.LEQUAL);
      if (camY < LENS_R + 0.4) scene.fish(frame);
      if (sky.getProfileKey() === "ground" && precipitationActive(environment) && camY > -LENS_R - 0.25) {
        precip ??= createStagePrecip(gl);
        if (camY < LENS_R + 0.4) {
          gl.colorMask(false, false, false, false);
          gl.depthFunc(gl.ALWAYS);
          scene.occluder(frame);
          gl.colorMask(true, true, true, true);
        }
        const camera = [0, Math.max(0.4, camY), 0];
        const lens = [frame.cam[2], 0.15, 90];
        precip.render(frame, environment, sky.getPrecipCount(), true, camera, lens);
      }

      // PORT: lens — resolve the scene target through the glass to the canvas.
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      // Lens water samples a minified scene: mipmaps only while the glass is wet.
      if (lw.on || target.mip) {
        gl.bindTexture(gl.TEXTURE_2D, target.tex);
        if (lw.on) gl.generateMipmap(gl.TEXTURE_2D);
        if (lw.on !== target.mip) gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, lw.on ? gl.LINEAR_MIPMAP_LINEAR : gl.LINEAR);
        target.mip = lw.on;
        gl.bindTexture(gl.TEXTURE_2D, null);
      }
      gl.disable(gl.DEPTH_TEST);
      gl.disable(gl.BLEND);
      gl.viewport(0, frame.y, frame.w, frame.rows);
      gl.scissor(0, frame.y, frame.w, frame.rows);
      scene.lens(frame);
      for (const unit of [gl.TEXTURE2, gl.TEXTURE1, gl.TEXTURE0]) { gl.activeTexture(unit); gl.bindTexture(gl.TEXTURE_2D, null); }
      gl.bindVertexArray(null);
      gl.depthMask(true);
      gl.disable(gl.SCISSOR_TEST);
    },
    dispose() {
      sky.dispose();
      precip?.dispose();
      precip = null;
      waterGL.dispose();
      water.clear();
      gl.useProgram(null);
      for (const vao of arrays) gl.deleteVertexArray(vao);
      for (const buffer of buffers.values()) gl.deleteBuffer(buffer);
      for (const p of programs) gl.deleteProgram(p);
      if (target.fbo) { gl.deleteFramebuffer(target.fbo); gl.deleteTexture(target.tex); gl.deleteRenderbuffer(target.depth); }
      target.fbo = target.tex = target.depth = null;
      scene = null;
      arrays.length = programs.length = 0;
      buffers.clear();
    },
  };
}
