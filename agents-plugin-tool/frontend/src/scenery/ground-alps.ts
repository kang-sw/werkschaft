// Gallery window from a high pasture looking up a glacial valley.
import { buildGrassBladeMesh, buildFlowerMesh, generateMeadowInstances, MEADOW_CAMERA } from '../companion-stage/geometry.ts';
import { FS_QUAD_VERT } from '../companion-stage/shader-common.ts';
import { MEADOW_FLOWER_VERT, MEADOW_GRASS_VERT, MEADOW_GRASS_FRAG } from '../companion-stage/shader-meadow.ts';
import { precipitationActive, stageLighting } from '../companion-stage/sky-adapter.ts';
import { createStagePrecip } from '../companion-stage/sky-precip.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { createPastureDrawKit, FULL_TRIANGLE } from './ground-pasture-draw.ts';
import type { PastureDraw, PastureScene } from './ground-pasture-draw.ts';
import { pastureFrame, PASTURE_ELEVATION, PASTURE_PARALLAX_SHIFT, PASTURE_PRECIP_COUNT } from './ground-pasture.ts';
import { buildRange, buildValley, buildSpur, scatterTrees, scatterTussocks } from './ground-alps-terrain.ts';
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
    const valley = cascade(Math.min(4096, limit), 2940, 3330);
    const range = cascade(Math.min(3072, limit), 8540, 10400);
    let shadow: typeof valley | null = null;
    let shadowDir: Vec3 = [0, 0, 0]; // invalid until both maps have been drawn
    function configure(program: WebGLProgram) {
      const u = (name: string) => gl.getUniformLocation(program, name);
      const direction = u('uShadowDir');
      const span = u('uShadowSpan'), a = u('uValleyMap'), b = u('uRangeMap');
      const near = u('uValleySpan'), far = u('uRangeSpan');
      return () => {
        gl.uniform3f(direction, ...shadowDir);
        gl.uniform2f(span, shadow?.centre ?? 0, shadow?.radius ?? 0);
        if (shadow) return;
        gl.uniform2f(near, valley.centre, valley.radius);
        gl.uniform2f(far, range.centre, range.radius);
        gl.uniform1i(a, 0);
        gl.uniform1i(b, 1);
      };
    }
    const casts: PastureDraw[] = [], lit: PastureDraw[] = [];
    function solid(vs: string, fs: string, data: Float32Array, widths: number[],
      indices?: Uint16Array | Uint32Array, instances?: Float32Array) {
      const attrs: Parameters<typeof kit.pass>[2] = [[data, widths]];
      if (instances) attrs.push([instances, [4, 4], 1]);
      const draw = (frag: string) => kit.pass(vs, frag, attrs, indices ? 0 : data.length / widths.reduce((a, b) => a + b, 0),
        instances ? instances.length / 8 : 1, indices, undefined, configure);
      casts.push(draw(shader.DEPTH));
      lit.push(draw(fs));
    }
    const sky = kit.pass(FS_QUAD_VERT, shader.SKY, [[FULL_TRIANGLE, [2]]], 3);
    const spur = buildSpur(), land = [spur, buildValley(), buildRange()];
    for (const mesh of land) solid(shader.LAND, shader.TERRAIN, mesh.vertices, [3, 3, 4, 2], mesh.indices);
    const tussocks = scatterTussocks(spur);
    solid(shader.TUSSOCK, shader.SWARD, new Float32Array([
      -1, 0, -1, 1, 0, -1, 0, 1, -1,
      -1, 0,  0, 1, 0,  0, 0, 1,  0,
      -1, 0,  1, 1, 0,  1, 0, 1,  1,
    ]), [3], new Uint16Array([0, 1, 2, 3, 4, 5, 6, 7, 8]), tussocks);
    const trees = scatterTrees(land), near = buildSpruce(true), far = buildSpruce(false);
    solid(shader.SPRUCE, shader.NEEDLES, near.vertices, [4], near.indices, trees.near);
    casts.push(kit.pass(shader.SPRUCE, shader.DEPTH, [[far.vertices, [4]], [trees.forest, [4, 4], 1]],
      0, trees.forest.length / 8, far.indices, undefined, configure));
    forest = createForest(gl, kit, scene, configure, far.vertices, far.indices, trees.forest, land, limit);
    solid(shader.LAND, shader.HOUSES, buildVillage().vertices, [3, 3, 4]);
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
      kit.mesh(shader.LOOKOUT, MEADOW_GRASS_FRAG, ridge.vertices, [2], ridge.indices, 1),
      kit.mesh(MEADOW_GRASS_VERT, MEADOW_GRASS_FRAG, grass.verts, [3], grass.idx, d.grassN, d.gPos, d.gVar),
      kit.mesh(MEADOW_FLOWER_VERT, MEADOW_GRASS_FRAG, flowers.verts, [3], flowers.idx, d.flowerN, d.fPos, d.fVar),
    ];

    function draw(frame: Frame, light: Vec3) {
      // Both cascades are fixed in world space. Compare unit vectors against
      // the last bake, never against the previous frame, so slow drift adds up.
      const alignment = shadowDir[0] * light[0] + shadowDir[1] * light[1] + shadowDir[2] * light[2];
      const refresh = alignment < SHADOW_COS;
      if (refresh) {
        gl.depthFunc(gl.LESS);
        gl.clearDepth(1);
        shadowDir = light;
        // Wind deflects the foliage by less than one depth texel. Keep the
        // caster pose stable across refreshes while visible branches sway.
        const still = { ...frame, time: 0 };
        for (const map of [valley, range]) {
          shadow = map;
          gl.bindFramebuffer(gl.FRAMEBUFFER, map.target);
          gl.viewport(0, 0, map.size, map.size);
          gl.clear(gl.DEPTH_BUFFER_BIT);
          for (const pass of casts) pass(still);
        }
        shadow = null;
      }
      const baked = forest.prepare(frame);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, frame.w, frame.h);
      gl.depthFunc(gl.ALWAYS);
      sky(frame);
      gl.depthFunc(gl.LEQUAL);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, range.texture);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, valley.texture);
      // Split at the empty gap between the lookout and the spur. The valley
      // gets metre-scale depth precision even on the distant village roofs.
      gl.depthRange(.5, 1);
      for (const pass of lit) pass(frame);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      forest.draw(frame);
      gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
      gl.depthMask(false);
      water(frame);
      gl.depthMask(true);
      gl.disable(gl.BLEND);
      gl.depthRange(0, .5);
      for (const pass of lookout) pass(frame);
      return (refresh ? 2 * casts.length : 0) + baked + lit.length + 3 + lookout.length;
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
      let drawCalls = resources.draw(frame, light);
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
