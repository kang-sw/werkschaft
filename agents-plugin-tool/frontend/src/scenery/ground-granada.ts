// An elevated view across the Darro. The stage supplies the same baked
// sky, weather and precipitation as the other gallery landscapes.
import type { Frame } from '../companion-stage/renderer.ts';
import { FS_QUAD_VERT } from '../companion-stage/shader-common.ts';
import { precipitationActive, stageLighting } from '../companion-stage/sky-adapter.ts';
import { createStagePrecip } from '../companion-stage/sky-precip.ts';
import { focalLength, horizon, projection } from '../companion-stage/window-geometry.ts';
import { buildCrown, buildLand, crownShadow, EYE } from './ground-granada-land.ts';
import * as shader from './ground-granada-shaders.ts';
import { buildTown, FIELD_DEPTH, FIELD_WIDTH } from './ground-granada-town.ts';
import { createPastureDrawKit, FULL_TRIANGLE, QUAD } from './ground-pasture-draw.ts';
import type { PastureDraw, PastureScene } from './ground-pasture-draw.ts';
import { pastureFrame, PASTURE_PRECIP_COUNT } from './ground-pasture.ts';
import { DEG, dot3 } from './math-utils.ts';
import type { GroundAdapter, GroundFrameInput, SeasonPhase, SkyBaseGroundView, SkyCameraState, Vec3, Vec4 } from './types.ts';

export function seasonWeights({ from, to, t }: SeasonPhase): Vec4 {
  const weight = (id: SeasonPhase['from']) => (from === id ? 1 - t : 0) + (to === id ? t : 0);
  return [weight('spring'), weight('summer'), weight('autumn'), weight('winter')];
}

// A two-metre grid records the nearest light for each street sample.
// Its position stays in metres so attenuation is continuous within a cell.
const COLS = 768, ROWS = 384;
function lightGrid(lights: Float32Array) {
  const grid = new Float32Array(COLS * ROWS * 4);
  for (let k = 0; k < lights.length; k += 4) {
    const x = lights[k]!, z = lights[k + 2]!;
    const u = Math.floor(x / 2) + COLS / 2, v = Math.floor(z / 2);
    for (let j = Math.max(v - 7, 0); j <= Math.min(v + 7, ROWS - 1); j++) {
      for (let i = Math.max(u - 7, 0); i <= Math.min(u + 7, COLS - 1); i++) {
        const a = (j * COLS + i) * 4, px = 2 * i + 1 - COLS, pz = 2 * j + 1;
        if (grid[a + 3] && (px - x) ** 2 + (pz - z) ** 2 >= (px - grid[a]!) ** 2 + (pz - grid[a + 2]!) ** 2) continue;
        grid.set(lights.subarray(k, k + 4), a);
      }
    }
  }
  return grid;
}

function buildScene(gl: WebGL2RenderingContext, scene: PastureScene) {
  const kit = createPastureDrawKit(gl, scene);
  const target = gl.createFramebuffer();
  if (!target) throw new Error('Granada shadow framebuffer allocation failed');
  let capture: WebGLFramebuffer | null = null;
  const textures: WebGLTexture[] = [];
  function dispose() {
    kit.dispose();
    gl.deleteFramebuffer(target);
    if (capture) gl.deleteFramebuffer(capture);
    for (const map of textures) gl.deleteTexture(map);
  }
  function texture(filter: number) {
    const map = gl.createTexture();
    if (!map) throw new Error('Granada texture allocation failed');
    textures.push(map);
    gl.bindTexture(gl.TEXTURE_2D, map);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    return map;
  }

  try {
    const size = Math.min(3072, gl.getParameter(gl.MAX_TEXTURE_SIZE));
    const depth = texture(gl.LINEAR);
    gl.texStorage2D(gl.TEXTURE_2D, 1, gl.DEPTH_COMPONENT16, size, size);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_MODE, gl.COMPARE_REF_TO_TEXTURE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_FUNC, gl.LEQUAL);
    gl.bindFramebuffer(gl.FRAMEBUFFER, target);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.TEXTURE_2D, depth, 0);
    gl.drawBuffers([gl.NONE]);
    gl.readBuffer(gl.NONE);
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) throw new Error('Granada shadow map incomplete');
    const town = buildTown();
    const masonry = texture(gl.LINEAR);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, FIELD_WIDTH, FIELD_DEPTH, 0, gl.RED, gl.UNSIGNED_BYTE, town.heights);
    const lights = texture(gl.NEAREST);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA32F, COLS, ROWS, 0, gl.RGBA, gl.FLOAT, lightGrid(town.lights));
    gl.bindTexture(gl.TEXTURE_2D, null);
    let casting = false, sun: Vec3 = [0, 0, 0], seasons: Vec4 = [0, 1, 0, 0];
    function configure(program: WebGLProgram) {
      const u = (name: string) => gl.getUniformLocation(program, name);
      const direction = u('uShadowDir'), cast = u('uCasting'), weights = u('uSeasons');
      const shade = u('uShade'), lamps = u('uLanterns'), heights = u('uMasonry');
      return () => {
        gl.uniform3f(direction, ...sun);
        gl.uniform1f(cast, casting ? 1 : 0);
        if (!casting) {
          gl.uniform4f(weights, ...seasons);
          gl.uniform1i(shade, 0);
          gl.uniform1i(lamps, 1);
          gl.uniform1i(heights, 2);
        }
      };
    }
    const casters: PastureDraw[] = [], lit: PastureDraw[] = [];
    function solid(vs: string, fs: string, mesh: ReturnType<typeof buildLand> | ReturnType<typeof buildTown>, widths: number[]) {
      const pass = (frag: string, indices: Uint32Array) => kit.pass(vs, frag, [[mesh.vertices, widths]], 0, 1, indices, undefined, configure);
      casters.push(pass(shader.DEPTH, mesh.indices));
      lit.push(pass(fs, mesh.visible));
    }
    solid(shader.LAND, shader.HILL, buildLand(), [3, 3]);
    solid(shader.TOWN, shader.HOUSES, town, [3, 3, 4, 2, 3]);

    // Once per context, keep surface data across the entire moving window.
    capture = gl.createFramebuffer();
    if (!capture) throw new Error('Granada grove framebuffer allocation failed');
    gl.bindFramebuffer(gl.FRAMEBUFFER, capture);
    const width = Math.min(2688, size), height = 1600;
    function attach(format: number, attachment: number) {
      const map = texture(gl.NEAREST);
      gl.texStorage2D(gl.TEXTURE_2D, 1, format, width, height);
      gl.framebufferTexture2D(gl.FRAMEBUFFER, attachment, gl.TEXTURE_2D, map, 0);
      return map;
    }
    const data = attach(gl.RGBA8, gl.COLOR_ATTACHMENT0), distance = attach(gl.DEPTH_COMPONENT24, gl.DEPTH_ATTACHMENT);
    gl.bindTexture(gl.TEXTURE_2D, null);
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) throw new Error('Granada grove map incomplete');
    const crowns: PastureDraw[] = [];
    for (const trees of [town.olives, town.spires]) {
      const mesh = buildCrown(trees === town.spires);
      const pass = (shape: typeof mesh, roots: Float32Array, vs: string, fs: string, setup?: typeof configure) =>
        kit.pass(vs, fs, [[shape.vertices, [3, 3]], [roots, [4, 4], 1]], 0, roots.length / 8, shape.indices, undefined, setup);
      // The bank below the eye fills the bottom of the window. Preserve
      // the individual shadows of its interlocking branches.
      const bank: number[] = [], hill: number[] = [];
      for (let k = 0; k < trees.length; k += 8) {
        const group = trees[k + 2]! < 165 ? bank : hill;
        group.push(...trees.subarray(k, k + 8));
      }
      if (bank.length) casters.push(pass(mesh, new Float32Array(bank), shader.TREE, shader.DEPTH, configure));
      casters.push(pass(crownShadow(mesh.vertices), new Float32Array(hill), shader.TREE, shader.DEPTH, configure));
      crowns.push(pass(mesh, trees, shader.CAPTURE, shader.MATERIAL));
    }
    const leaves = kit.pass(shader.GROVE_VIEW, shader.LEAVES, [[QUAD, [2]]], 6, 3, undefined, undefined, program => {
      const lighting = configure(program);
      const material = gl.getUniformLocation(program, 'uCrownMaterial'), z = gl.getUniformLocation(program, 'uCrownDepth');
      return () => {
        lighting();
        gl.activeTexture(gl.TEXTURE3);
        gl.bindTexture(gl.TEXTURE_2D, data);
        gl.uniform1i(material, 3);
        gl.activeTexture(gl.TEXTURE4);
        gl.bindTexture(gl.TEXTURE_2D, distance);
        gl.uniform1i(z, 4);
        gl.activeTexture(gl.TEXTURE0);
      };
    });
    const sky = kit.pass(FS_QUAD_VERT, shader.SKY, [[FULL_TRIANGLE, [2]]], 3);
    const flare = kit.pass(shader.FLARE, shader.HALO, [[QUAD, [2]], [town.lights, [4], 1]], 6, town.lights.length / 4);

    function draw(frame: Frame, direction: Vec3, current: Vec4) {
      seasons = current;
      let draws = 0;
      if (capture) {
        gl.bindFramebuffer(gl.FRAMEBUFFER, capture);
        gl.viewport(0, 0, width, height);
        gl.clearDepth(1);
        gl.clear(gl.DEPTH_BUFFER_BIT);
        gl.depthFunc(gl.LESS);
        for (const pass of crowns) pass(frame);
        gl.deleteFramebuffer(capture);
        capture = null;
        draws += crowns.length;
      }
      if (dot3(direction, sun) < Math.cos(.02 * DEG)) {
        sun = direction;
        casting = true;
        gl.bindFramebuffer(gl.FRAMEBUFFER, target);
        gl.viewport(0, 0, size, size);
        gl.clearDepth(1);
        gl.clear(gl.DEPTH_BUFFER_BIT);
        gl.depthFunc(gl.LESS);
        for (const pass of casters) pass(frame);
        casting = false;
        draws += casters.length;
      }
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, frame.w, frame.h);
      gl.depthFunc(gl.ALWAYS);
      sky(frame);
      gl.depthFunc(gl.LEQUAL);
      gl.activeTexture(gl.TEXTURE2);
      gl.bindTexture(gl.TEXTURE_2D, masonry);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, lights);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, depth);
      for (const pass of lit) pass(frame);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      leaves(frame);
      gl.disable(gl.BLEND);
      draws++;
      if (scene.env!.nightFactor > .09) {
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE);
        flare(frame);
        gl.disable(gl.BLEND);
        gl.depthMask(true);
        draws++;
      }
      return draws + lit.length + 1;
    }
    return { draw, dispose, forget: kit.forget };
  } catch (error) {
    dispose();
    throw error;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
  }
}

export function createGranadaGround(gl: WebGL2RenderingContext): GroundAdapter {
  const scene: PastureScene = { env: null, sky: null, lighting: null, parallax: [0, 0, 0, 0] };
  let resources: ReturnType<typeof buildScene> | null = buildScene(gl, scene);
  let precip: ReturnType<typeof createStagePrecip> | null = null;
  let disposed = false, width = 1, height = 1, elapsed = 0;
  const frame = pastureFrame(1, 1, 0);

  function renderFrame(camera: SkyCameraState, sky: SkyBaseGroundView, input?: GroundFrameInput) {
    if (!resources || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = sky.getEnvironmentFrame(), light = stageLighting(env);
    const [x, y, z] = light.keyDir, c = Math.cos(shader.HEADING), s = Math.sin(shader.HEADING);
    const direction: Vec3 = [x*c-z*s, y, x*s+z*c];
    light.keyDir = direction;
    scene.lighting = light;
    scene.env = env;
    scene.sky = sky;
    const reduced = input?.reducedMotion;
    pastureFrame(input?.width ?? camera.width ?? width, input?.height ?? camera.height ?? height,
      reduced ? 0 : input?.elapsed ?? elapsed, frame);
    // Hold the ridge at 40% from the top. Open the lens a little in
    // portrait so both towers stay inside the window as it pans.
    const scale = Math.max(.986 * frame.h, Math.min(frame.w, 1.08 * frame.h), .54 * frame.w);
    frame.win[1] = scale;
    frame.win[2] = .60 * frame.h - horizon * scale;
    frame.projection = projection(frame.w, frame.h, frame.w, scale, frame.win[2]);
    const p = scene.parallax;
    p[2] = reduced ? 0 : Math.tan(camera.yaw || 0);
    p[3] = reduced ? 0 : Math.tan(camera.pitch || 0);
    p[0] = p[2] * 22;
    p[1] = p[3] * 22;
    frame.projection[2] -= frame.projection[0] * p[2];
    frame.projection[3] -= frame.projection[1] * p[3];
    gl.disable(gl.BLEND);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.SCISSOR_TEST);
    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    try {
      const phase = input?.seasonPhase ?? { from: env.season, to: env.season, t: 0 };
      let drawCalls = resources.draw(frame, direction, seasonWeights(phase));
      if (precipitationActive(env)) {
        precip ??= createStagePrecip(gl);
        precip.render(frame, env, PASTURE_PRECIP_COUNT, true, [p[0], EYE + p[1], 0], [0, 1, 10000]);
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
    id: 'granada', label: '그라나다',
    getCameraDefaults: () => ({ eye: [0, EYE, 0], yaw: 0, pitch: 0, fovYDeg: 2 * Math.atan(.5 / (1.08 * focalLength)) / DEG }),
    getGrassCount: () => 0,
    setQuality() {},
    resize(w, h) { width = w; height = h; },
    update(time) { elapsed = time; },
    render: (camera, sky) => renderFrame(camera, sky), renderFrame,
    onContextLost() { resources?.forget(); resources = precip = null; },
    onContextRestored(next) {
      if (disposed) return;
      gl = next;
      resources = buildScene(gl, scene);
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
