// Tiled ray-march scenery ground: a production GroundAdapter (see
// engine/scenery/types.js GroundAdapter) that the unmodified scenery-host
// mount() drives exactly like the meadow adapter.
//
// PORT: lands as agents-plugin-tool/frontend/src/scenery/ground-tiled.ts and is
// registered in ground-registry.ts (one id per variant, or this multiplexer).
//
//  Back FBO  : 4 x RGBA8 MRT (bg color premultiplied, bg packed z+mat+aux,
//              fg color, fg z+mat+aux) at canvas size x OVERSCAN; filled by
//              gl.scissor tiles, TILES_PER_FRAME per host frame.
//  Swap      : Back -> Front only after 16/16 tiles (atomic, never torn);
//              the old Front crossfades out over FADE_SEC.
//  Dirty     : scene, sun > 4 deg, weather/night/palette, viewport resize.
//  Composite : 1 full-screen quad per frame: depth-aware inverse warp of the
//              Front into the live pointer-parallax camera + live overlays;
//              writes gl_FragDepth so the host's sky backdrop early-Z rejects
//              and production precipitation still depth-tests.
import { buildCamera, DEG } from "./engine/scenery/math-utils.js";
import { createMeadowGround } from "./engine/scenery/ground-meadow.js";
import { BAKE_VS, BAKE_HEADER, BAKE_MAIN, COMPOSITE_VS, COMPOSITE_HEADER, COMPOSITE_MAIN, TILE_COLS, TILE_ROWS, OVERSCAN } from "./shader-common.js";

const TILES = TILE_COLS * TILE_ROWS;
const TILES_PER_FRAME = 2;
const VIS_FRAME_STRIDE = 4;   // bake-grid visualization: 2 tiles every 4th frame (~1 s bake)
const FADE_SEC = 0.45;
const SUN_REBAKE_DEG = 4;
const SAMPLER_UNITS = { uBgCol: 5, uBgDep: 6, uFgCol: 7, uFgDep: 8, uBkCol: 9, uBkDep: 10 };

const angleDeg = (a, b) => Math.acos(Math.max(-1, Math.min(1, a[0] * b[0] + a[1] * b[1] + a[2] * b[2]))) / DEG;
const colorDelta = (a, b) => Math.max(...a.map((v, i) => Math.abs(v - b[i]) / Math.max(0.08, Math.abs(b[i]))));

export function createTiledSceneryGround(gl, { scenes, initial, onError } = {}) {
  const parallel = gl.getExtension("KHR_parallel_shader_compile");
  const timerExt = gl.getExtension("EXT_disjoint_timer_query_webgl2");
  const vao = gl.createVertexArray();
  const records = new Map(scenes.map((def) => [def.id, { def, bake: null, comp: null }]));
  const meadowDef = { id: "meadow", camera: null };
  let sceneId = initial ?? scenes[0].id;
  let meadow = null, meadowErr = null;
  let view = "none";            // what is on screen: "none" | "tiled" | "meadow"
  let front = null, back = null, job = null;
  let fade = null;              // { from: {kind, target?, recycle}, t }
  let forced = false, visualize = false, visTick = 0;
  let width = 1, height = 1, frame = 0, glErrors = 0, swaps = 0, disposed = false;
  let lastEnv = null, timeSec = 0, dtSec = 0;
  let lastCam = { yaw: 0, pitch: 0 }, camSettled = true;
  const tele = { lastBakeMs: 0, lastBakeFrames: 0, cpuMs: 0, gpuBakeMs: null, gpuCompMs: null, tileMs: 0, compileMs: {} };

  // ---------------------------------------------------------------- programs
  function startProgram(vs, fs, label) {
    const p = gl.createProgram(), shaders = [];
    for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {
      const s = gl.createShader(type);
      gl.shaderSource(s, src); gl.compileShader(s); gl.attachShader(p, s); shaders.push(s);
    }
    gl.linkProgram(p);
    return { p, shaders, label, ready: false, failed: false, u: null, t0: performance.now() };
  }
  function poll(e) {
    if (!e || e.failed) return false;
    if (e.ready) return true;
    if (parallel && !gl.getProgramParameter(e.p, parallel.COMPLETION_STATUS_KHR)) return false;
    if (!gl.getProgramParameter(e.p, gl.LINK_STATUS)) {
      const log = e.shaders.map((s) => gl.getShaderInfoLog(s)).filter(Boolean).join("\n") || gl.getProgramInfoLog(e.p);
      e.failed = true;
      onError?.(new Error(`${e.label}: ${log}`));
      return false;
    }
    e.u = {};
    const n = gl.getProgramParameter(e.p, gl.ACTIVE_UNIFORMS);
    for (let i = 0; i < n; i++) {
      const name = gl.getActiveUniform(e.p, i).name.replace(/\[0\]$/, "");
      e.u[name] = gl.getUniformLocation(e.p, name);
    }
    for (const s of e.shaders) gl.deleteShader(s);
    e.shaders = [];
    e.ready = true;
    tele.compileMs[e.label] = Math.round(performance.now() - e.t0);
    return true;
  }
  function ensure(rec) {
    if (!rec.bake) {
      rec.bake = startProgram(BAKE_VS, BAKE_HEADER + rec.def.bake + BAKE_MAIN, `${rec.def.id}-bake`);
      rec.comp = startProgram(COMPOSITE_VS, COMPOSITE_HEADER + rec.def.live + COMPOSITE_MAIN, `${rec.def.id}-composite`);
    }
    const a = poll(rec.bake), b = poll(rec.comp);
    return a && b;
  }

  // ----------------------------------------------------------------- targets
  function createTarget(w, h) {
    const fbo = gl.createFramebuffer();
    gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
    const tex = [];
    for (let i = 0; i < 4; i++) {
      const t = gl.createTexture();
      gl.bindTexture(gl.TEXTURE_2D, t);
      gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);
      const filter = i % 2 === 0 ? gl.LINEAR : gl.NEAREST; // colors filter, packed depth must not
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0 + i, gl.TEXTURE_2D, t, 0);
      tex.push(t);
    }
    gl.drawBuffers([gl.COLOR_ATTACHMENT0, gl.COLOR_ATTACHMENT1, gl.COLOR_ATTACHMENT2, gl.COLOR_ATTACHMENT3]);
    const status = gl.checkFramebufferStatus(gl.FRAMEBUFFER);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    if (status !== gl.FRAMEBUFFER_COMPLETE) throw new Error(`bake target incomplete 0x${status.toString(16)}`);
    return { fbo, tex, w, h, meta: null };
  }
  function deleteTarget(t) {
    if (!t) return;
    gl.deleteFramebuffer(t.fbo);
    for (const x of t.tex) gl.deleteTexture(x);
  }
  function recycle(t) {
    if (!t || t === front) return;
    if (!back && t.w === bakeSize()[0] && t.h === bakeSize()[1]) back = t; else deleteTarget(t);
  }
  const bakeSize = () => [Math.max(4, Math.round(width * OVERSCAN)), Math.max(4, Math.round(height * OVERSCAN))];

  // ------------------------------------------------------------------ baking
  function envKey(env) {
    return {
      sun: env.sunDir.slice(), weather: env.weather, night: env.nightFactor, overcast: env.overcast,
      wet: env.wetness, snow: env.snowCover, sunColor: env.sunColor.slice(), ambient: env.ambientColor.slice(),
    };
  }
  function dirtyReason(env) {
    const ref = job ? job.meta : front?.meta;
    const [bw, bh] = bakeSize();
    if (forced) return "retrigger";
    if (!ref) return "cold";
    if (ref.sceneId !== sceneId) return "scene";
    if (ref.w !== bw || ref.h !== bh) return "resize";
    const k = ref.env;
    if (angleDeg(k.sun, env.sunDir) > SUN_REBAKE_DEG) return "sun";
    if (k.weather !== env.weather || Math.abs(k.night - env.nightFactor) > 0.06 || Math.abs(k.overcast - env.overcast) > 0.06 ||
      Math.abs(k.wet - env.wetness) > 0.08 || Math.abs(k.snow - env.snowCover) > 0.08) return "weather";
    if (colorDelta(k.sunColor, env.sunColor) > 0.12 || colorDelta(k.ambient, env.ambientColor) > 0.12) return "palette";
    return null;
  }
  function baseCamera(def, w, h) {
    const c = def.camera;
    return buildCamera({ eye: c.eye, yaw: c.yaw, pitch: c.pitch, fovYDeg: c.fovYDeg, width: w, height: h, near: 0.35, far: 20000 });
  }
  function startJob(env, reason) {
    const [bw, bh] = bakeSize();
    if (back && (back.w !== bw || back.h !== bh)) { deleteTarget(back); back = null; }
    if (!back) back = createTarget(bw, bh);
    const def = records.get(sceneId).def;
    const cam = baseCamera(def, width, height);
    back.meta = { sceneId, w: bw, h: bh, env: envKey(env), cam, tan: [cam.tanHalfX * OVERSCAN, cam.tanHalfY * OVERSCAN] };
    job = { meta: back.meta, done: 0, frames: 0, started: performance.now(), reason, gpu: 0 };
    forced = false;
  }
  function tileRect(i, w, h) {
    const tx = i % TILE_COLS, ty = TILE_ROWS - 1 - Math.floor(i / TILE_COLS); // top row first
    const x0 = Math.floor(tx * w / TILE_COLS), x1 = Math.floor((tx + 1) * w / TILE_COLS);
    const y0 = Math.floor(ty * h / TILE_ROWS), y1 = Math.floor((ty + 1) * h / TILE_ROWS);
    return { bit: ty * TILE_COLS + tx, x: x0, y: y0, w: x1 - x0, h: y1 - y0 };
  }
  function tileMask(count) {
    let m = 0;
    for (let i = 0; i < count; i++) m |= 1 << tileRect(i, 1, 1).bit;
    return m;
  }
  let inflight = 0;
  function bakeTiles(skyBase) {
    const rec = records.get(job.meta.sceneId), e = rec.bake, u = e.u, m = job.meta, cam = m.cam;
    const env = m.env;
    gl.bindFramebuffer(gl.FRAMEBUFFER, back.fbo);
    gl.viewport(0, 0, back.w, back.h);
    gl.disable(gl.DEPTH_TEST); gl.disable(gl.BLEND); gl.disable(gl.CULL_FACE); gl.depthMask(false);
    gl.useProgram(e.p);
    skyBase.bindSamplers(gl, e.p, 0);
    gl.uniform3fv(u.uEye, cam.eye); gl.uniform3fv(u.uFwd, cam.forward); gl.uniform3fv(u.uRight, cam.right); gl.uniform3fv(u.uUp, cam.up);
    gl.uniform2f(u.uTan, m.tan[0], m.tan[1]);
    gl.uniform2f(u.uRes, back.w, back.h);
    gl.uniform1f(u.uPix, 2 * m.tan[1] / back.h);
    gl.uniform3fv(u.uSunColor, env.sunColor); gl.uniform3fv(u.uAmbientColor, env.ambient);
    gl.uniform4f(u.uEnvB, env.night, env.wet, env.overcast, env.snow);
    gl.bindVertexArray(vao);
    gl.enable(gl.SCISSOR_TEST);
    const before = job.done;
    const q = timerBegin();
    for (let k = 0; k < TILES_PER_FRAME && job.done < TILES; k++) {
      const r = tileRect(job.done, back.w, back.h);
      gl.scissor(r.x, r.y, r.w, r.h);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      job.done++;
    }
    timerEnd(q, (ms) => { tele.gpuBakeMs = ms; });
    gl.disable(gl.SCISSOR_TEST);
    gl.depthMask(true);
    inflight = tileMask(job.done) & ~tileMask(before);
  }
  function swap() {
    tele.lastBakeMs = Math.round(performance.now() - job.started);
    tele.lastBakeFrames = job.frames;
    tele.lastReason = job.reason;
    const from = view === "meadow" ? { kind: "meadow" } : front ? { kind: "target", target: front, recycle: true } : { kind: "sky" };
    if (fade?.from.kind === "target" && fade.from.recycle) recycle(fade.from.target);
    front = back; back = null; job = null; swaps++;
    fade = { from, t: 0 };
    view = "tiled";
  }

  // --------------------------------------------------------------- composite
  function liveCamera(meta, camera) {
    const def = records.get(meta.sceneId).def, c = def.camera, px = def.parallax;
    const dy = camera.yaw - c.yaw, dp = camera.pitch - c.pitch;
    const orbit = buildCamera({ eye: c.eye, yaw: c.yaw + dy, pitch: c.pitch + dp, fovYDeg: c.fovYDeg, width, height });
    const f0 = meta.cam.forward, k = px.pivot * px.orbit;
    const eye = [0, 1, 2].map((i) => c.eye[i] + (f0[i] - orbit.forward[i]) * k);
    return buildCamera({ eye, yaw: c.yaw + dy * px.rot, pitch: c.pitch + dp * px.rot, fovYDeg: c.fovYDeg, width, height, near: 0.35, far: 20000 });
  }
  function bindTex(unit, tex) { gl.activeTexture(gl.TEXTURE0 + unit); gl.bindTexture(gl.TEXTURE_2D, tex); }
  function composite(target, alpha, camera, skyBase, env, opts = {}) {
    // Sky-only fills reuse the program of whichever Front is around (always compiled).
    const owner = target ?? opts.owner ?? front;
    if (!owner) return;
    const rec = records.get(owner.meta.sceneId), def = rec.def, e = rec.comp, u = e.u;
    gl.useProgram(e.p);
    skyBase.bindSamplers(gl, e.p, 0);
    const meta = target?.meta;
    const live = meta ? liveCamera(meta, camera) : camera;
    const src = target ?? front ?? back;
    if (src) {
      bindTex(5, src.tex[0]); bindTex(6, src.tex[1]); bindTex(7, src.tex[2]); bindTex(8, src.tex[3]);
      const bk = opts.vis && job && back ? back : src;
      bindTex(9, bk.tex[0]); bindTex(10, bk.tex[1]);
    }
    gl.activeTexture(gl.TEXTURE0);
    for (const [name, unit] of Object.entries(SAMPLER_UNITS)) if (u[name]) gl.uniform1i(u[name], unit);
    if (meta) {
      const c0 = meta.cam;
      gl.uniform3fv(u.uE0, c0.eye); gl.uniform3fv(u.uF0, c0.forward); gl.uniform3fv(u.uR0, c0.right); gl.uniform3fv(u.uU0, c0.up);
      gl.uniform2f(u.uT0, meta.tan[0], meta.tan[1]);
      gl.uniform2f(u.uTexel, 1 / target.w, 1 / target.h);
    }
    gl.uniform3fv(u.uE1, live.eye); gl.uniform3fv(u.uF1, live.forward); gl.uniform3fv(u.uR1, live.right); gl.uniform3fv(u.uU1, live.up);
    gl.uniform2f(u.uT1, live.tanHalfX, live.tanHalfY);
    gl.uniform2f(u.uNearFar, 0.35, 20000);
    gl.uniform2f(u.uView, width, height);
    gl.uniform1f(u.uTime, timeSec);
    gl.uniform1f(u.uAlpha, alpha);
    gl.uniform1f(u.uSkyOnly, opts.skyOnly || !target ? 1 : 0);
    gl.uniform1f(u.uHasFg, def.hasFg ? 1 : 0);
    gl.uniform4f(u.uLive, env.nightFactor, env.rainIntensity, env.lightning, env.overcast);
    gl.uniform3fv(u.uSunColor, env.sunColor); gl.uniform3fv(u.uAmbientColor, env.ambientColor);
    const vis = !!opts.vis;
    gl.uniform2i(u.uTileMask, vis && job ? tileMask(job.done) : 0, vis && job ? inflight : 0);
    gl.uniform2f(u.uVis, vis ? 1 : 0, vis && job && job.meta.sceneId === def.id ? 1 : 0);
    if (alpha < 1) { gl.enable(gl.BLEND); gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA); } else gl.disable(gl.BLEND);
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(opts.skyOnly ? gl.LEQUAL : gl.ALWAYS);
    gl.depthMask(opts.depthWrite !== false);
    gl.disable(gl.CULL_FACE);
    gl.bindVertexArray(vao);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    gl.disable(gl.BLEND);
    gl.depthFunc(gl.LESS);
    gl.depthMask(true);
  }

  // ------------------------------------------------------------- GPU timers
  const timers = [];
  function timerBegin() {
    if (!timerExt || timers.some((t) => t.open)) return null;
    const q = gl.createQuery();
    gl.beginQuery(timerExt.TIME_ELAPSED_EXT, q);
    return { q, open: true };
  }
  function timerEnd(t, cb) {
    if (!t) return;
    gl.endQuery(timerExt.TIME_ELAPSED_EXT);
    t.open = false; t.cb = cb;
    timers.push(t);
  }
  function pollTimers() {
    if (!timerExt) return;
    const disjoint = gl.getParameter(timerExt.GPU_DISJOINT_EXT);
    for (let i = timers.length - 1; i >= 0; i--) {
      const t = timers[i];
      if (!gl.getQueryParameter(t.q, gl.QUERY_RESULT_AVAILABLE)) continue;
      if (!disjoint) t.cb(gl.getQueryParameter(t.q, gl.QUERY_RESULT) / 1e6);
      gl.deleteQuery(t.q);
      timers.splice(i, 1);
    }
  }

  // ------------------------------------------------------------ adapter API
  function currentDef() { return sceneId === "meadow" ? meadowDef : records.get(sceneId).def; }
  function ensureMeadow() {
    if (meadow || meadowErr) return !!meadow;
    try { meadow = createMeadowGround(gl); meadow.setQuality("balanced"); } catch (err) { meadowErr = err; onError?.(err); }
    return !!meadow;
  }
  // The real meadow adapter; the host's sky backdrop fills the rest afterwards.
  // While a tiled Front fades over it, the sky is filled here first so the
  // fading layer never blends over the cleared color.
  function drawMeadow(camera, skyBase, env, owner) {
    meadow.render(camera, skyBase);
    if (owner) composite(null, 1, camera, skyBase, env, { skyOnly: true, owner });
  }

  function render(camera, skyBase) {
    if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const t0 = performance.now();
    const env = lastEnv ?? skyBase.getEnvironmentState();
    pollTimers();
    camSettled = Math.abs(camera.yaw - lastCam.yaw) < 1e-6 && Math.abs(camera.pitch - lastCam.pitch) < 1e-6;
    lastCam = { yaw: camera.yaw, pitch: camera.pitch };
    inflight = 0;
    if (sceneId === "meadow") {
      if (job) job = null;
      if (ensureMeadow() && view !== "meadow") {
        if (fade?.from.kind === "target" && fade.from.recycle) recycle(fade.from.target);
        fade = { from: view === "tiled" && front ? { kind: "target", target: front, recycle: false } : { kind: "sky" }, t: 0 };
        view = "meadow";
      }
    } else if (ensure(records.get(sceneId))) {
      const reason = dirtyReason(env);
      if (reason) {
        if (fade?.from.kind === "target" && fade.from.recycle) { recycle(fade.from.target); fade = null; }
        startJob(env, reason);
      }
      if (job) {
        job.frames++;
        if (!visualize || visTick++ % VIS_FRAME_STRIDE === 0) bakeTiles(skyBase);
        if (job.done >= TILES) swap();
      }
    }
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.viewport(0, 0, width, height);
    if (fade) fade.t = Math.min(1, fade.t + dtSec / FADE_SEC);
    const q = timerBegin();
    const f = fade ? fade.t * fade.t * (3 - 2 * fade.t) : 1;
    if (view === "meadow") {
      const from = fade && f < 1 && fade.from.kind === "target" ? fade.from.target : null;
      drawMeadow(camera, skyBase, env, from);
      if (from) composite(from, 1 - f, camera, skyBase, env, { depthWrite: false });
    } else if (view === "tiled") {
      if (fade && f < 1) {
        if (fade.from.kind === "meadow" && meadow) drawMeadow(camera, skyBase, env, front);
        else if (fade.from.kind === "target") composite(fade.from.target, 1, camera, skyBase, env);
        else composite(null, 1, camera, skyBase, env, { skyOnly: true, owner: front });
        composite(front, f, camera, skyBase, env, { vis: visualize });
      } else composite(front, 1, camera, skyBase, env, { vis: visualize });
    }
    // view "none" (cold, first bake in flight): the host's sky backdrop alone.
    timerEnd(q, (ms) => { tele.gpuCompMs = ms; });
    if (fade && fade.t >= 1) {
      if (fade.from.kind === "target" && fade.from.recycle) recycle(fade.from.target);
      fade = null;
    }
    gl.bindVertexArray(null);
    frame++;
    if (frame < 6 || frame % 30 === 0) {
      const err = gl.getError();
      if (err !== gl.NO_ERROR) { glErrors++; onError?.(new Error(`WebGL error 0x${err.toString(16)} at frame ${frame}`)); }
    }
    tele.cpuMs = performance.now() - t0;
    return { drawCalls: 1 + (job ? TILES_PER_FRAME : 0), grassInstances: 0 };
  }

  return {
    id: "tiled-scenery",
    label: "타일 레이마칭 풍경",
    getCameraDefaults() {
      const def = currentDef();
      if (def === meadowDef) return meadow?.getCameraDefaults() ?? { eye: [0, 30, 0], yaw: 0, pitch: 0.078, fovYDeg: 52 };
      const c = def.camera;
      return { eye: c.eye.slice(), yaw: c.yaw, pitch: c.pitch, fovYDeg: c.fovYDeg };
    },
    setQuality(q) { meadow?.setQuality(q); },
    getGrassCount: () => (sceneId === "meadow" && meadow ? meadow.getGrassCount() : 0),
    resize(w, h) { width = w; height = h; },
    update(t, dt, env) { timeSec = t; dtSec = dt; lastEnv = env; meadow?.update?.(t, dt, env); },
    render,
    // ---- mockup controls (PORT: become scenery-manager settings) ----
    setScene(id) {
      if (id !== "meadow" && !records.has(id)) throw new Error(`unknown scene ${id}`);
      sceneId = id;
      if (id !== "meadow") ensure(records.get(id));
    },
    getScene: () => sceneId,
    retrigger() { forced = true; },
    setVisualize(on) { visualize = !!on; if (on) forced = true; },
    busy: () => !!job || !!fade || (sceneId !== "meadow" && !(records.get(sceneId).comp?.ready)),
    stats() {
      return {
        scene: sceneId, view, front: front?.meta?.sceneId ?? null, baking: !!job,
        tilesDone: job ? job.done : front ? TILES : 0, tiles: TILES, tilesPerFrame: TILES_PER_FRAME,
        bakeReason: job?.reason ?? tele.lastReason ?? null,
        lastBakeMs: tele.lastBakeMs, lastBakeFrames: tele.lastBakeFrames,
        gpuBakeMs: tele.gpuBakeMs, gpuCompMs: tele.gpuCompMs, cpuMs: tele.cpuMs, timerQuery: !!timerExt,
        bakeSize: front ? [front.w, front.h] : null, view0: [width, height], swaps, fading: !!fade,
        glErrors, frame, camSettled, compileMs: { ...tele.compileMs }, meadowError: meadowErr ? String(meadowErr) : null,
      };
    },
    onContextLost() { front = back = job = fade = null; for (const r of records.values()) { r.bake = r.comp = null; } },
    dispose() {
      if (disposed) return;
      disposed = true;
      meadow?.dispose();
      for (const t of [front, back, fade?.from.target]) deleteTarget(t);
      for (const r of records.values()) for (const e of [r.bake, r.comp]) if (e) gl.deleteProgram(e.p);
      gl.deleteVertexArray(vao);
    },
  };
}
