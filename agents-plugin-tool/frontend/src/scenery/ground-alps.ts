// Gallery window from a high pasture looking up a glacial valley.
import { buildGrassBladeMesh, buildFlowerMesh, generateMeadowInstances, MEADOW_CAMERA } from '../companion-stage/geometry.ts';
import { FS_QUAD_VERT } from '../companion-stage/shader-common.ts';
import { MEADOW_GRASS_FRAG } from '../companion-stage/shader-meadow.ts';
import { precipitationActive, stageLighting } from '../companion-stage/sky-adapter.ts';
import { createStagePrecip } from '../companion-stage/sky-precip.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { createPastureDrawKit, FULL_TRIANGLE } from './ground-pasture-draw.ts';
import type { PastureDraw, PastureScene } from './ground-pasture-draw.ts';
import { pastureFrame, PASTURE_ELEVATION, PASTURE_PARALLAX_SHIFT, PASTURE_PRECIP_COUNT } from './ground-pasture.ts';
import { buildRange, buildValley, buildSpur, splitCliff, scatterTrees, scatterTussocks } from './ground-alps-terrain.ts';
import { buildFalls, buildLookout, buildSpruce, buildVillage } from './ground-alps-details.ts';
import { createForest } from './ground-alps-forest.ts';
import * as shader from './ground-alps-shaders.ts';
import { createNoise2D, DEG } from './math-utils.ts';
import type { GroundAdapter, GroundFrameInput, SkyBaseGroundView, SkyCameraState, Vec3 } from './types.ts';

const EYE = MEADOW_CAMERA.eye + MEADOW_CAMERA.climb * PASTURE_ELEVATION;
const TILT = MEADOW_CAMERA.tilt + MEADOW_CAMERA.pitch * PASTURE_ELEVATION;

// At 0.02 degrees, a kilometre of separation between caster and receiver
// moves the shadow by ~35 cm, well under one valley texel (1.63 m).
const SHADOW_COS = Math.cos(.02 * DEG);
const JUMP_COS = Math.cos(DEG);
const VALLEY_FADE_FRAMES = 6;

// The main and caster passes share the same subarrays and GL buffers.
// Split on whole trees so each slice has bounded vertex work.
function treeBatches(trees: Float32Array, count: number) {
  const stride = Math.ceil(trees.length / (8 * count)) * 8;
  return Array.from({ length: count }, (_, i) => trees.subarray(stride * i, stride * (i + 1)));
}

// Split at a fixed world depth once, independent of pan, time and canvas
// size. Keep the closest crowns and blades in the live vertex wind pass.
function splitFoliage(roots: Float32Array, depth: number) {
  let end = 0;
  for (let i = 0; i < roots.length; i += 8) {
    if (roots[i + 2]! >= depth) continue;
    for (let k = 0; k < 8; k++) {
      const value = roots[i + k]!;
      roots[i + k] = roots[end + k]!;
      roots[end + k] = value;
    }
    end += 8;
  }
  return { live: roots.subarray(0, end), cached: roots.subarray(end) };
}

function buildScene(gl: WebGL2RenderingContext, scene: PastureScene) {
  const kit = createPastureDrawKit(gl, scene);
  let forest: ReturnType<typeof createForest>;
  const textures: WebGLTexture[] = [], targets: WebGLFramebuffer[] = [];
  function dispose() {
    forest?.dispose();
    kit.dispose();
    for (const fbo of targets) gl.deleteFramebuffer(fbo);
    for (const tex of textures) gl.deleteTexture(tex);
  }
  function cascade(size: number, centre: number, radius: number) {
    const texture = gl.createTexture();
    if (!texture) throw new Error('Alps depth allocation failed');
    textures.push(texture);
    const target = gl.createFramebuffer();
    if (!target) throw new Error('Alps shadow framebuffer allocation failed');
    targets.push(target);
    gl.bindTexture(gl.TEXTURE_2D, texture);
    gl.texStorage2D(gl.TEXTURE_2D, 1, gl.DEPTH_COMPONENT24, size, size);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_MODE, gl.COMPARE_REF_TO_TEXTURE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_FUNC, gl.LEQUAL);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, target);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.TEXTURE_2D, texture, 0);
    gl.drawBuffers([gl.NONE]);
    gl.readBuffer(gl.NONE);
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
      throw new Error('Alps shadow framebuffer incomplete');
    }
    return { texture, target, size, centre, radius };
  }

  try {
    const limit = gl.getParameter(gl.MAX_TEXTURE_SIZE);
    let valley = cascade(Math.min(4096, limit), 2940, 3330);
    const range = cascade(Math.min(3072, limit), 8540, 10400);
    let spare = cascade(valley.size, valley.centre, valley.radius);
    let shadow: typeof valley | null = null;
    let valleyDir: Vec3 = [0, 0, 0], rangeDir = valleyDir;
    let baking = valleyDir, slice = 0, spareClear = false;
    let previous = valleyDir, fade = 0;
    let spring = 0;
    function season(program: WebGLProgram) {
      const weight = gl.getUniformLocation(program, 'uSpring');
      return () => gl.uniform1f(weight, spring);
    }
    function configure(program: WebGLProgram) {
      const bindSeason = season(program);
      const u = (name: string) => gl.getUniformLocation(program, name);
      const direction = u('uShadowDir'), rangeDirection = u('uRangeDir');
      const old = u('uPreviousMap'), oldDirection = u('uPreviousDir'), weight = u('uPreviousWeight');
      const span = u('uShadowSpan'), a = u('uValleyMap'), b = u('uRangeMap');
      const near = u('uValleySpan'), far = u('uRangeSpan');
      return () => {
        gl.uniform3f(direction, ...(shadow ? baking : valleyDir));
        gl.uniform2f(span, shadow?.centre ?? 0, shadow?.radius ?? 0);
        if (shadow) return;
        bindSeason();
        gl.uniform3f(rangeDirection, ...rangeDir);
        gl.uniform1f(weight, fade / VALLEY_FADE_FRAMES);
        gl.uniform1i(old, fade ? 4 : 0);
        if (fade) gl.uniform3f(oldDirection, ...previous);
        gl.uniform2f(near, valley.centre, valley.radius);
        gl.uniform2f(far, range.centre, range.radius);
        gl.uniform1i(a, 0);
        gl.uniform1i(b, 1);
      };
    }
    const landCasters: PastureDraw[] = [], lit: PastureDraw[] = [];
    const valleyCasters: PastureDraw[] = [];
    const slices: PastureDraw[][] = [landCasters, valleyCasters];
    const materials: PastureDraw[] = [];
    function solid(passes: PastureDraw[], vs: string, fs: string, data: Float32Array, widths: number[],
      indices?: Uint16Array | Uint32Array, instances?: Float32Array, casters = landCasters) {
      const attrs: Parameters<typeof kit.pass>[2] = [[data, widths]];
      if (instances) attrs.push([instances, [4, 4], 1]);
      const draw = (frag: string) => kit.pass(vs, frag, attrs, indices ? 0 : data.length / widths.reduce((a, b) => a + b, 0),
        instances ? instances.length / 8 : 1, indices, undefined, configure);
      casters.push(draw(shader.DEPTH));
      passes.push(draw(fs));
    }
    const sky = kit.pass(FS_QUAD_VERT, shader.SKY, [[FULL_TRIANGLE, [2]]], 3);
    const spur = buildSpur(), trough = buildValley(), land = [spur, trough, buildRange()];
    // Keep the 1.6M-triangle trough out of the same refresh slice as
    // the snow range and the spur. They share the same projection.
    const cliff = splitCliff(trough);
    for (const mesh of land) {
      solid(materials, shader.LAND, shader.TERRAIN, mesh.vertices, [3, 3, 4, 2],
        mesh === trough ? cliff.cached : mesh.indices, undefined, mesh === trough ? valleyCasters : landCasters);
    }
    materials.push(kit.pass(shader.LAND, shader.CLIFF_MATERIAL, [[cliff.patch, [3, 3, 4, 2]]],
      0, 1, cliff.live, undefined, configure));
    solid(lit, shader.LAND, shader.CLIFF, cliff.patch, [3, 3, 4, 2], cliff.live, undefined, valleyCasters);
    const tussocks = scatterTussocks(spur);
    const clumpsOnSpur = splitFoliage(tussocks, 115);
    const tuft = new Float32Array([
      -1, 0, -1, 1, 0, -1, 0, 1, -1,
      -1, 0,  0, 1, 0,  0, 0, 1,  0,
      -1, 0,  1, 1, 0,  1, 0, 1,  1,
    ]);
    const blades = new Uint16Array([0, 1, 2, 3, 4, 5, 6, 7, 8]);
    solid(lit, shader.tussock(false), shader.SWARD, tuft, [3], blades, clumpsOnSpur.live);
    // Share the smaller grass batch with the first tree slice, keeping
    // the initial depth clear and landscape draw under the same budget.
    const grassCasters: PastureDraw[] = [];
    solid(materials, shader.tussock(true), shader.SWARD_MATERIAL, tuft, [3], blades, clumpsOnSpur.cached, grassCasters);
    const trees = scatterTrees(land), near = buildSpruce(true), far = buildSpruce(false);
    const stands = splitFoliage(trees.near, 160);
    for (const [index, batch] of treeBatches(stands.cached, 3).entries()) {
      const casters: PastureDraw[] = index === 0 ? grassCasters : [];
      solid(materials, shader.spruce(true), shader.BOUGH_MATERIAL, near.vertices, [4], near.indices, batch, casters);
      slices.push(casters);
    }
    solid(lit, shader.spruce(false), shader.NEEDLES, near.vertices, [4], near.indices, stands.live);
    for (const batch of treeBatches(trees.forest, 4)) {
      const casters: PastureDraw[] = [];
      solid(materials, shader.spruce(false), shader.FOREST_MATERIAL, far.vertices, [4], far.indices, batch, casters);
      slices.push(casters);
    }
    forest = createForest(gl, kit, scene, configure, materials, limit);
    solid(lit, shader.LAND, shader.HOUSES, buildVillage().vertices, [3, 3, 4]);
    const falls = buildFalls();
    const water = kit.pass(shader.FALL, shader.WATER, [[falls.vertices, [3, 2]]], 0, 1, falls.indices, undefined, configure);
    const ridge = buildLookout(), grass = buildGrassBladeMesh(), flowers = buildFlowerMesh(), d = generateMeadowInstances();
    // The exposed lookout grows in wind-combed clumps. Modify only this
    // ground's fresh instance arrays so the shared pasture stays unchanged.
    const clumps = createNoise2D(5519);
    for (let i = 0; i < d.grassN * 4; i += 4) {
      const x = d.gPos[i]!, z = d.gPos[i + 1]!;
      const tuft = clumps(1.6 * x + .7 * z, .8 * z - .6 * x);
      d.gPos[i + 2] = d.gPos[i + 2]! * (.71 + .44 * tuft);
      d.gPos[i + 3] = d.gPos[i + 3]! * 1.36;
      d.gVar[i] = d.gVar[i]! * .69 + 1.4 * tuft;
      d.gVar[i + 1] = d.gVar[i + 1]! * .38 - .1;
      d.gVar[i + 2] = d.gVar[i + 2]! * .33 + .67 * tuft;
    }
    const lookout = [
      kit.pass(shader.LOOKOUT, MEADOW_GRASS_FRAG, [[ridge.vertices, [2]]], 0, 1, ridge.indices, undefined, season),
      kit.pass(shader.LOOKOUT_GRASS, MEADOW_GRASS_FRAG, [[grass.verts, [3]], [d.gPos, [4], 1], [d.gVar, [4], 1]],
        0, d.grassN, grass.idx, undefined, season),
      kit.pass(shader.FLOWERS, MEADOW_GRASS_FRAG, [[flowers.verts, [3]], [d.fPos, [4], 1], [d.fVar, [4], 1]],
        0, d.flowerN, flowers.idx, undefined, season),
    ];

    function updateShadows(frame: Frame, light: Vec3, reduced: boolean) {
      const alignment = rangeDir[0] * light[0] + rangeDir[1] * light[1] + rangeDir[2] * light[2];
      if (!slice && alignment >= SHADOW_COS) {
        // Metal's first reuse of the spare after the initial frame can cost
        // more than the entire refresh. Prepare it on the first free frame,
        // then leave it untouched until the next valley bake starts.
        if (!spareClear && !reduced) {
          gl.bindFramebuffer(gl.FRAMEBUFFER, spare.target);
          gl.clearDepth(1);
          gl.clear(gl.DEPTH_BUFFER_BIT);
          spareClear = true;
        }
        return 0;
      }
      // A reduced-motion draw may be the last one. Initial setup and large
      // jumps in the clock also need both projections available immediately.
      const immediate = reduced || alignment < JUMP_COS;
      // Long sunset shadows can sparkle at a hard swap. Keep the previous
      // valley in the spare for a brief dissolve before reusing it for the range.
      if (immediate) fade = 0;
      if (fade && --fade) return 0;
      if (!slice || immediate) baking = light;
      const still = { ...frame, time: 0 };
      gl.depthFunc(gl.LESS);
      gl.clearDepth(1);
      const count = slices.length;
      if (immediate) slice = 0;
      let draws = 0;
      do {
        const map = slice < count ? valley : range;
        const batch = slices[slice % count]!;
        shadow = map;
        gl.bindFramebuffer(gl.FRAMEBUFFER, spare.target);
        gl.viewport(0, 0, map.size, map.size);
        if (slice % count === 0 && !spareClear) gl.clear(gl.DEPTH_BUFFER_BIT);
        spareClear = false;
        for (const pass of batch) pass(still);
        draws += batch.length;
        shadow = null;
        slice++;
        // Never expose partial depths. Both maps use the pinned light but
        // each receiver follows its own published projection until the swap.
        if (slice === count) {
          [valley, spare] = [spare, valley];
          previous = valleyDir;
          valleyDir = baking;
          if (!immediate) fade = VALLEY_FADE_FRAMES - 1;
        } else if (slice === 2 * count) {
          // Reuse the released valley target for the smaller range. Only
          // its bottom-left viewport contains range depths.
          gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, range.target);
          const s = range.size;
          gl.blitFramebuffer(0, 0, s, s, 0, 0, s, s, gl.DEPTH_BUFFER_BIT, gl.NEAREST);
          rangeDir = baking;
          slice = 0;
        }
      } while (immediate && slice);
      return draws;
    }

    function draw(frame: Frame, light: Vec3, reduced: boolean, springWeight: number) {
      spring = springWeight;
      const shadowDraws = updateShadows(frame, light, reduced);
      const baked = forest.prepare(frame);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, frame.w, frame.h);
      gl.depthFunc(gl.ALWAYS);
      sky(frame);
      gl.depthFunc(gl.LEQUAL);
      if (fade) {
        gl.activeTexture(gl.TEXTURE4);
        gl.bindTexture(gl.TEXTURE_2D, spare.texture);
      }
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, range.texture);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, valley.texture);
      // Split at the empty gap between the lookout and the spur. The valley
      // gets metre-scale depth precision even on the distant village roofs.
      gl.depthRange(.5, 1);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      forest.draw(frame);
      gl.disable(gl.BLEND);
      for (const pass of lit) pass(frame);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
      gl.depthMask(false);
      water(frame);
      gl.depthMask(true);
      gl.disable(gl.BLEND);
      gl.depthRange(0, .5);
      for (const pass of lookout) pass(frame);
      return shadowDraws + baked + lit.length + 3 + lookout.length;
    }
    return { draw, dispose, forget: kit.forget, grass: d.grassN + tussocks.length / 8 };
  } catch (err) {
    dispose();
    throw err;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
  }
}

export function createAlpsGround(gl: WebGL2RenderingContext): GroundAdapter {
  const scene: PastureScene = { env: null, sky: null, lighting: null, parallax: [0, 0, 0, 0] };
  let resources: ReturnType<typeof buildScene> | null = buildScene(gl, scene);
  let precip: ReturnType<typeof createStagePrecip> | null = null;
  let disposed = false, width = 1, height = 1, elapsed = 0;
  const frame = pastureFrame(1, 1, 0);
  function renderFrame(camera: SkyCameraState, sky: SkyBaseGroundView, input?: GroundFrameInput) {
    if (!resources || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = sky.getEnvironmentFrame();
    scene.env = env;
    scene.sky = sky;
    const tp = stageLighting(env);
    const [x, y, z] = tp.keyDir, c = Math.cos(shader.HEADING), s = Math.sin(shader.HEADING);
    const light: Vec3 = [x! * c - z! * s, y!, x! * s + z! * c];
    tp.keyDir = light;
    scene.lighting = tp;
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
      const spring = (phase.from === 'spring' ? 1 - phase.t : 0) + (phase.to === 'spring' ? phase.t : 0);
      let drawCalls = resources.draw(frame, light, !!reduced, spring);
      if (precipitationActive(env)) {
        precip ??= createStagePrecip(gl);
        precip.render(frame, env, PASTURE_PRECIP_COUNT, true, [p[0], EYE + p[1], 0], [TILT, .15, MEADOW_CAMERA.far]);
        drawCalls++;
      }
      return { drawCalls, grassInstances: resources.grass };
    } finally {
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.bindVertexArray(null);
      gl.disable(gl.BLEND);
      gl.depthRange(0, 1);
      gl.depthMask(true);
      gl.depthFunc(gl.LESS);
      scene.sky = null;
    }
  }

  return {
    id: 'alps', label: '알프스',
    getCameraDefaults: () => ({ eye: [0, EYE, 0], yaw: 0, pitch: 0, fovYDeg: 45 }),
    getGrassCount: () => resources?.grass ?? 0,
    setQuality() {},
    resize(w, h) { width = w; height = h; },
    update(time) { elapsed = time; },
    render: (camera, sky) => renderFrame(camera, sky),
    renderFrame,
    onContextLost() {
      resources?.forget();
      resources = precip = null;
    },
    onContextRestored(next) {
      if (disposed) return;
      gl = next;
      resources = buildScene(gl, scene);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      if (!gl.isContextLost()) {
        resources?.dispose();
        precip?.dispose();
      }
      resources = precip = null;
      scene.env = scene.sky = scene.lighting = null;
    },
  };
}
