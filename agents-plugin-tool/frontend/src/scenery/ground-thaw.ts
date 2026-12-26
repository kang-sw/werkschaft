// A lake at ice-out. All coordinates in metres with +Z across the lake,
// Y=0 the water surface and mirror plane. The gallery owns sky and clock.
import { MEADOW_CAMERA } from '../companion-stage/geometry.ts';
import { focalLength, horizon } from '../companion-stage/window-geometry.ts';
import { FS_QUAD_VERT } from '../companion-stage/shader-common.ts';
import { stageLighting, precipitationActive } from '../companion-stage/sky-adapter.ts';
import { createStagePrecip } from '../companion-stage/sky-precip.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { createPastureDrawKit, FULL_TRIANGLE } from './ground-pasture-draw.ts';
import type { PastureDraw, PastureScene } from './ground-pasture-draw.ts';
import { pastureFrame, PASTURE_ELEVATION, PASTURE_PARALLAX_SHIFT, PASTURE_PRECIP_COUNT } from './ground-pasture.ts';
import { DEG } from './math-utils.ts';
import { buildIce, iceState } from './ground-thaw-ice.ts';
import { buildShore } from './ground-thaw-range.ts';
import * as shader from './ground-thaw-shaders.ts';
import { WATER, WATER_DEPTH } from './ground-thaw-water.ts';
import type { GroundAdapter, GroundFrameInput, SkyBaseGroundView, SkyCameraState, Vec3, Vec4, WeatherModeId } from './types.ts';

const EYE = MEADOW_CAMERA.eye + MEADOW_CAMERA.climb * PASTURE_ELEVATION;
const TILT = MEADOW_CAMERA.tilt + MEADOW_CAMERA.pitch * PASTURE_ELEVATION;
const MAIN = 0, MIRROR = 1, SHADOW = 2, HEIGHT = 3, SHORE = 4, BACKDROP = 5;

// Resolve the short contact shadows even as the key moves rapidly from
// sun to moon. A larger step can make the thin edges flicker at dusk.
const SHADOW_COS = Math.cos(.002 * DEG);

function reuseShadow(baked: Vec3, key: Vec3, still: boolean, size: number) {
  const [x, y, z] = key, [bx, by, bz] = baked;
  if (x === bx && y === by && z === bz) return true;
  if (still || y <= 0 || by <= 0 || x * bx + y * by + z * bz < SHADOW_COS) return false;
  // Grazing light can stretch even a small angular drift into a visible
  // jump. Bound the shift for a metre of relief to half a shadow texel
  // on the shorter axis (24 m in sunSpace).
  return Math.hypot(x / y - bx / by, z / y - bz / by) < 12 / size;
}

// Accommodate the 826 x 480 gallery at 1.25 DPR, including maximum
// down-tilt. Only the rows below the horizon can contain plates.
const BANK_WIDTH = 1056, BANK_HEIGHT = 384;
const BANK_FRAG = `#version 300 es
precision highp float;
uniform highp sampler2D uBank;
out vec4 outColor;
void main() { outColor = texelFetch(uBank,ivec2(gl_FragCoord.xy),0); }
`;

// Allow the small clock-driven changes in daylight and calendar snow
// that survive float32 upload. Measure against the last draw, so many
// small steps cannot walk away from it. Keep the camera exact.
function sameIceView(inputs: Float32Array, drawn: Float32Array, still: boolean) {
  for (let i = 0; i < inputs.length; i++) {
    if (inputs[i] === drawn[i]) continue;
    if (still || i < 8 || i >= 24) return false;
    // HDR key RGB spans several times the ambient range. A 1e-5
    // step there is attenuated by the ice's diffuse coefficient.
    const tolerance = i >= 11 && i < 14 ? 1e-5 : 1e-6;
    if (Math.abs(inputs[i]! - drawn[i]!) > tolerance) return false;
  }
  return true;
}

function buildScene(gl: WebGL2RenderingContext, scene: PastureScene) {
  const kit = createPastureDrawKit(gl, scene);
  const terrain = createPastureDrawKit(gl, scene);
  const textures: WebGLTexture[] = [], targets: WebGLFramebuffer[] = [];
  const buffers: WebGLRenderbuffer[] = [];
  function dispose() {
    terrain.dispose();
    kit.dispose();
    for (const fbo of targets) gl.deleteFramebuffer(fbo);
    for (const tex of textures) gl.deleteTexture(tex);
    for (const buffer of buffers) gl.deleteRenderbuffer(buffer);
  }
  function target(pass: number, w: number, h: number) {
    const fbo = gl.createFramebuffer();
    if (!fbo) throw new Error('Thaw framebuffer allocation failed');
    targets.push(fbo);
    gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
    function attach(depth: boolean) {
      const tex = gl.createTexture();
      if (!tex) throw new Error('Thaw texture allocation failed');
      textures.push(tex);
      gl.bindTexture(gl.TEXTURE_2D, tex);
      gl.texStorage2D(gl.TEXTURE_2D, 1, depth ? gl.DEPTH_COMPONENT24 : gl.RGBA8, w, h);
      const filter = depth && pass !== SHADOW ? gl.NEAREST : gl.LINEAR;
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      if (pass === SHADOW) {
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_MODE, gl.COMPARE_REF_TO_TEXTURE);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_FUNC, gl.LEQUAL);
      }
      gl.bindTexture(gl.TEXTURE_2D, null);
      gl.framebufferTexture2D(gl.FRAMEBUFFER, depth ? gl.DEPTH_ATTACHMENT : gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
      return tex;
    }
    const depth = pass === BACKDROP ? null : attach(true);
    const texture = pass === SHADOW || pass === HEIGHT ? depth! : attach(false);
    if (texture === depth) {
      gl.drawBuffers([gl.NONE]);
      gl.readBuffer(gl.NONE);
    }
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) throw new Error('Thaw framebuffer incomplete');
    return { pass, w, h, texture, depth, fbo };
  }

  function createBank() {
    // Match the drawing buffer's coverage samples exactly. With four
    // samples the two renderbuffers and resolved colour cost 13.92 MiB.
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    const samples = gl.getParameter(gl.SAMPLES);
    if (!samples || samples > 4) return null;
    for (const format of [gl.RGBA8, gl.DEPTH_COMPONENT24]) {
      if (!gl.getInternalformatParameter(gl.RENDERBUFFER, format, gl.SAMPLES).includes(samples)) return null;
    }
    const colour = target(BACKDROP, BANK_WIDTH, BANK_HEIGHT);
    const ms = gl.createFramebuffer();
    if (!ms) throw new Error('Thaw multisample framebuffer allocation failed');
    targets.push(ms);
    gl.bindFramebuffer(gl.FRAMEBUFFER, ms);
    for (const depth of [false, true]) {
      const buffer = gl.createRenderbuffer();
      if (!buffer) throw new Error('Thaw renderbuffer allocation failed');
      buffers.push(buffer);
      gl.bindRenderbuffer(gl.RENDERBUFFER, buffer);
      gl.renderbufferStorageMultisample(gl.RENDERBUFFER, samples, depth ? gl.DEPTH_COMPONENT24 : gl.RGBA8,
        BANK_WIDTH, BANK_HEIGHT);
      gl.framebufferRenderbuffer(gl.FRAMEBUFFER, depth ? gl.DEPTH_ATTACHMENT : gl.COLOR_ATTACHMENT0,
        gl.RENDERBUFFER, buffer);
    }
    gl.bindRenderbuffer(gl.RENDERBUFFER, null);
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) return null;
    const plane = kit.pass(FS_QUAD_VERT, WATER_DEPTH, [[FULL_TRIANGLE, [2]]], 3);
    const resolve = kit.pass(FS_QUAD_VERT, BANK_FRAG, [[FULL_TRIANGLE, [2]]], 3, 0, undefined, undefined, p => {
      const bank = gl.getUniformLocation(p, 'uBank');
      return () => {
        gl.activeTexture(gl.TEXTURE0 + 12);
        gl.bindTexture(gl.TEXTURE_2D, colour.texture);
        gl.uniform1i(bank, 12);
        gl.activeTexture(gl.TEXTURE0);
      };
    });
    return { ms, colour, plane, resolve };
  }

  try {
    const bank = createBank();
    let bankReady = false, weather: WeatherModeId | undefined;
    const limit = gl.getParameter(gl.MAX_TEXTURE_SIZE);
    const size = Math.min(3072, limit);
    const shadow = target(SHADOW, size, size);
    const height = target(HEIGHT, 2048, 2048);
    const mirror = target(MIRROR, 1792, 1280);
    const backdrop = target(BACKDROP, mirror.w, mirror.h);
    const clear = new Float32Array(4);
    // Snapshot both views together after an ice draw. Sky
    // and weather vectors can be mutated in place between frames.
    const inputs = new Float32Array(26), reflectedIce = new Float32Array(26);
    const shore = target(SHORE, Math.min(8192, limit), 384);
    let mode = MAIN, ice: Vec4;
    let shadowDir: Vec3 = [0, 0, 0];
    function configure(p: WebGLProgram) {
      const loc = (name: string) => gl.getUniformLocation(p, name);
      const pass = loc('uPass'), phase = loc('uIce'), extent = loc('uMirrorSize');
      const direction = loc('uShadowDir');
      const material = loc('uShore'), range = loc('uShoreDepth');
      const iceReflection = loc('uReflectedIce');
      const light = loc('uShadow'), top = loc('uHeight'), reflected = loc('uMirror');
      function sample(location: WebGLUniformLocation | null, unit: number, texture: WebGLTexture) {
        if (location === null) return;
        gl.activeTexture(gl.TEXTURE0 + unit);
        gl.bindTexture(gl.TEXTURE_2D, texture);
        gl.uniform1i(location, unit);
      }
      return () => {
        gl.uniform1i(pass, mode);
        gl.uniform4f(phase, ...ice);
        gl.uniform3f(direction, ...shadowDir);
        gl.uniform2f(extent, backdrop.w, backdrop.h);
        if (mode === MAIN || mode === MIRROR) {
          sample(light, 10, shadow.texture);
          sample(top, 11, height.texture);
          sample(material, 13, shore.texture);
          sample(range, 14, shore.depth!);
          sample(iceReflection, 15, mirror.texture);
          if (mode === MAIN) sample(reflected, 12, backdrop.texture);
        }
        gl.activeTexture(gl.TEXTURE0);
      };
    }
    const field = buildIce();
    const full = (frag: string) =>
      kit.pass(FS_QUAD_VERT, frag, [[FULL_TRIANGLE, [2]]], 3, 0, undefined, undefined, configure);
    const floes = (frag: string) => kit.pass(shader.ICE_VERT, frag, [[field.vertices, [3, 3, 4, 4]]],
      0, 1, field.indices, undefined, configure);
    const sky = full(shader.SKY), water = full(WATER);
    function prepareShore() {
      const range = buildShore();
      return terrain.pass(shader.SHORE_VERT, shader.SHORE_FRAG, [[range.vertices, [3, 3]]], 0, 1, range.indices);
    }
    let capture: PastureDraw | null = prepareShore();
    const plates = floes(shader.ICE_FRAG), depth = floes(shader.DEPTH);

    function draw(frame: Frame, current: Vec4, key: Vec3, still: boolean) {
      // The mesh is immutable for this GL context. Both depth passes use
      // world space and only the four uploaded ice weights deform the mesh.
      const changed = !ice || current.some((v, i) => Math.fround(v) !== Math.fround(ice[i]!));
      const refresh = changed || !reuseShadow(shadowDir, key, still, size);
      if (refresh) shadowDir = key;
      ice = current;
      // ICE_FRAG reads no time, wind or sky textures. Track only the
      // uploaded inputs that can change its lighting and projection.
      // Shadow and contact maps are covered by refresh and changed.
      const env = scene.env!;
      inputs.set(frame.projection);
      inputs.set(scene.parallax, 4);
      inputs.set(key, 8);
      inputs.set(env.keyCol, 11);
      inputs.set(env.ambientColor, 14);
      inputs.set(env.fogColor, 17);
      inputs[20] = env.nightFactor;
      inputs[21] = env.overcast;
      inputs[22] = env.fogBoost;
      inputs[23] = env.snowCover;
      inputs[24] = frame.w;
      inputs[25] = frame.h;
      // Match the water shader's snow relief threshold. Rain and snow
      // particles need per-sample ice depth in the drawing buffer.
      // Lightning varies the exposed surface only, so draw it directly.
      const line = (horizon + TILT - focalLength * scene.parallax[3]) * frame.win[1] / frame.h;
      const bankRows = Math.min(frame.h, Math.ceil(frame.h * line) + 2);
      const useBank = bank && frame.w <= BANK_WIDTH && bankRows > 0 && bankRows <= BANK_HEIGHT
        && current[0] + env.snowCover * .12 < .32 && !precipitationActive(env) && !env.lightning;
      const redraw = refresh || weather !== env.weather || (useBank && !bankReady)
        || !sameIceView(inputs, reflectedIce, still);
      let drawCalls = 4;
      gl.clearDepth(1);
      gl.depthFunc(gl.LESS);
      if (capture) {
        // Only geometry goes into the strip. Both views relight it with
        // the current snow, weather and key, including on a preset jump.
        gl.bindFramebuffer(gl.FRAMEBUFFER, shore.fbo);
        gl.viewport(0, 0, shore.w, shore.h);
        gl.clearBufferfv(gl.COLOR, 0, clear);
        gl.clear(gl.DEPTH_BUFFER_BIT);
        capture(frame);
        capture = null;
        terrain.dispose();
        drawCalls++;
      }
      for (const map of [shadow, height]) {
        if (map === shadow ? !refresh : !changed) continue;
        mode = map.pass;
        gl.bindFramebuffer(gl.FRAMEBUFFER, map.fbo);
        gl.viewport(0, 0, map.w, map.h);
        gl.clear(gl.DEPTH_BUFFER_BIT);
        depth(frame);
        drawCalls++;
      }
      mode = MIRROR;
      gl.depthFunc(gl.LEQUAL);
      if (redraw) {
        gl.bindFramebuffer(gl.FRAMEBUFFER, mirror.fbo);
        gl.viewport(0, 0, mirror.w, mirror.h);
        gl.clearBufferfv(gl.COLOR, 0, clear);
        gl.clear(gl.DEPTH_BUFFER_BIT);
        plates(frame);
        reflectedIce.set(inputs);
        weather = env.weather;
        drawCalls++;
      }
      // Refresh the sky on uncovered rays only. The mirror guard
      // band (.033), rain displacement (.04) and widest filter (.034)
      // all fit within a .12 margin above the projected horizon.
      gl.bindFramebuffer(gl.FRAMEBUFFER, backdrop.fbo);
      gl.viewport(0, 0, backdrop.w, backdrop.h);
      const rows = Math.ceil(backdrop.h * Math.min(1, Math.max(0, line + .12)));
      gl.enable(gl.SCISSOR_TEST);
      gl.scissor(0, 0, backdrop.w, rows);
      try { sky(frame); } finally { gl.disable(gl.SCISSOR_TEST); }
      mode = MAIN;
      gl.viewport(0, 0, frame.w, frame.h);
      if (!useBank) bankReady = false;
      else if (redraw) {
        // Resolve RGBA against transparent black. Draw the water plane
        // into depth first, so submerged MSAA samples stay transparent.
        gl.bindFramebuffer(gl.FRAMEBUFFER, bank.ms);
        gl.clearBufferfv(gl.COLOR, 0, clear);
        gl.clear(gl.DEPTH_BUFFER_BIT);
        bank.plane(frame);
        plates(frame);
        gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, bank.colour.fbo);
        gl.blitFramebuffer(0, 0, frame.w, bankRows, 0, 0, frame.w, bankRows, gl.COLOR_BUFFER_BIT, gl.NEAREST);
        bankReady = true;
        drawCalls += 2;
      }
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      sky(frame); water(frame);
      if (useBank) {
        gl.disable(gl.DEPTH_TEST);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
        gl.enable(gl.SCISSOR_TEST);
        gl.scissor(0, 0, frame.w, bankRows);
        try { bank.resolve(frame); } finally {
          gl.disable(gl.SCISSOR_TEST);
          gl.disable(gl.BLEND);
          gl.enable(gl.DEPTH_TEST);
        }
      } else plates(frame);
      return drawCalls;
    }
    return { draw, dispose, forget() { kit.forget(); terrain.forget(); } };
  } catch (error) {
    dispose();
    throw error;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
  }
}

export function createThawGround(gl: WebGL2RenderingContext): GroundAdapter {
  const scene: PastureScene = { env: null, sky: null, lighting: null, parallax: [0, 0, 0, 0] };
  let resources: ReturnType<typeof buildScene> | null = buildScene(gl, scene);
  let precip: ReturnType<typeof createStagePrecip> | null = null;
  let disposed = false, width = 1, height = 1, elapsed = 0;
  const frame = pastureFrame(1, 1, 0);
  function renderFrame(camera: SkyCameraState, sky: SkyBaseGroundView, input?: GroundFrameInput) {
    if (!resources || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = sky.getEnvironmentFrame(), light = stageLighting(env);
    const [x, y, z] = light.keyDir, c = Math.cos(shader.HEADING), s = Math.sin(shader.HEADING);
    const key: Vec3 = [x*c-z*s, y, x*s+z*c];
    light.keyDir = key;
    scene.lighting = light;
    scene.sky = sky;
    scene.env = env;
    const reduced = input?.reducedMotion;
    pastureFrame(input?.width ?? camera.width ?? width, input?.height ?? camera.height ?? height,
      reduced ? 0 : input?.elapsed ?? elapsed, frame);
    const p = scene.parallax;
    p[2] = reduced ? 0 : Math.tan(camera.yaw || 0);
    p[3] = reduced ? 0 : Math.tan(camera.pitch || 0);
    p[0] = p[2] * PASTURE_PARALLAX_SHIFT;
    p[1] = p[3] * PASTURE_PARALLAX_SHIFT;
    frame.projection[2] -= frame.projection[0] * p[2];
    frame.projection[3] -= frame.projection[1] * p[3];
    gl.disable(gl.BLEND);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.SCISSOR_TEST);
    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    try {
      const phase = input?.seasonPhase ?? { from: env.season, to: env.season, t: 0 };
      let drawCalls = resources.draw(frame, iceState(phase), key, !!reduced);
      if (precipitationActive(env)) {
        precip ??= createStagePrecip(gl);
        precip.render(frame, env, PASTURE_PRECIP_COUNT, true, [p[0], EYE + p[1], 0], [TILT, .15, MEADOW_CAMERA.far]);
        drawCalls++;
      }
      return { drawCalls, grassInstances: 0 };
    } finally {
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.bindVertexArray(null);
      gl.disable(gl.BLEND);
      gl.depthFunc(gl.LESS);
      gl.depthMask(true);
      scene.sky = null;
    }
  }
  return {
    id: 'thaw', label: '해빙',
    getCameraDefaults: () => ({ eye: [0, EYE, 0], yaw: 0, pitch: 0, fovYDeg: 45 }),
    getGrassCount: () => 0,
    setQuality() {},
    resize(w, h) { width = w; height = h; },
    update(time) { elapsed = time; },
    render: (camera, sky) => renderFrame(camera, sky), renderFrame,
    onContextLost() { resources?.forget(); resources = precip = null; },
    onContextRestored(next) {
      if (disposed) return;
      gl = next;
      resources = buildScene(next, scene);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      if (!gl.isContextLost()) { resources?.dispose(); precip?.dispose(); }
      resources = precip = null;
      scene.env = scene.sky = scene.lighting = null;
    },
  };
}
