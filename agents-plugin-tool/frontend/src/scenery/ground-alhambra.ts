// Court of the Myrtles, viewed from just above the south end of the pool.
import { precipitationActive, stageLighting } from '../companion-stage/sky-adapter.ts';
import { createStagePrecip } from '../companion-stage/sky-precip.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { cullToWedge } from './ground-gyeonghoeru-mesh.ts';
import { buildCourt, poolEnd, poolWidth } from './ground-alhambra-mesh.ts';
import * as shader from './ground-alhambra-shaders.ts';
import { createPastureDrawKit, FULL_TRIANGLE } from './ground-pasture-draw.ts';
import type { PastureScene } from './ground-pasture-draw.ts';
import { pastureFrame, PASTURE_PRECIP_COUNT } from './ground-pasture.ts';
import type { GroundAdapter, GroundFrameInput, SeasonId, SeasonPhase, SkyBaseGroundView, SkyCameraState, Vec3 } from './types.ts';

const EYE = .437;
const tints: Record<SeasonId, Vec3> = {
  winter: [.814, .918, 1.219], spring: [1.074, 1.192, .925],
  summer: [1, 1, 1], autumn: [1.218, .937, .79],
};

export function courtyardTint(phase: SeasonPhase): Vec3 {
  const a = tints[phase.from], b = tints[phase.to];
  return [a[0]+(b[0]-a[0])*phase.t, a[1]+(b[1]-a[1])*phase.t, a[2]+(b[2]-a[2])*phase.t];
}

function buildScene(gl: WebGL2RenderingContext, scene: PastureScene) {
  const kit = createPastureDrawKit(gl, scene);
  const buffers: WebGLFramebuffer[] = [], textures: WebGLTexture[] = [];
  function dispose() {
    kit.dispose();
    for (const fbo of buffers) gl.deleteFramebuffer(fbo);
    for (const tex of textures) gl.deleteTexture(tex);
  }
  function target(w: number, h: number, kind: 'shadow' | 'mirror' | 'lattice') {
    const shadow = kind === 'shadow';
    const fbo = gl.createFramebuffer();
    if (!fbo) throw new Error('Alhambra framebuffer allocation failed');
    buffers.push(fbo);
    gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
    function attach(depth: boolean) {
      const tex = gl.createTexture();
      if (!tex) throw new Error('Alhambra texture allocation failed');
      textures.push(tex);
      gl.bindTexture(gl.TEXTURE_2D, tex);
      const format = depth ? gl.DEPTH_COMPONENT24 : kind === 'lattice' ? gl.RG8 : gl.RGBA8;
      gl.texStorage2D(gl.TEXTURE_2D, 1, format, w, h);
      const filter = depth && !shadow ? gl.NEAREST : gl.LINEAR;
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      if (shadow) {
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_MODE, gl.COMPARE_REF_TO_TEXTURE);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_COMPARE_FUNC, gl.LEQUAL);
      }
      gl.bindTexture(gl.TEXTURE_2D, null);
      gl.framebufferTexture2D(gl.FRAMEBUFFER, depth ? gl.DEPTH_ATTACHMENT : gl.COLOR_ATTACHMENT0,
        gl.TEXTURE_2D, tex, 0);
      return tex;
    }
    if (kind === 'mirror') attach(true);
    const texture = attach(shadow);
    if (shadow) {
      gl.drawBuffers([gl.NONE]);
      gl.readBuffer(gl.NONE);
    }
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE)
      throw new Error('Alhambra framebuffer incomplete');
    return { w, h, fbo, texture };
  }
  try {
    const shadow = target(2048, 2048, 'shadow'), mirror = target(1536, 1152, 'mirror');
    // The court and its rotated noise octaves fit the integer grid
    // [-1024,512) × [-256,1024). No repeating or screen-space detail.
    const lattice = target(1536, 1280, 'lattice');
    const bake = kit.pass(shader.SKY_VERT, shader.BAKE, [[FULL_TRIANGLE, [2]]], 3);
    let baked = false;
    let reflected = false;
    let season: Vec3 = [1, 1, 1], shadowDir: Vec3 = [0, 0, 0];
    function configure(p: WebGLProgram) {
      const loc = (name: string) => gl.getUniformLocation(p, name);
      const pass = loc('uMirrorPass'), size = loc('uTarget'), tint = loc('uSeason');
      const wind = loc('uBreeze'), direction = loc('uShadowDir');
      const depth = loc('uShadow'), image = loc('uReflection'), noise = loc('uLattice');
      function sampler(name: WebGLUniformLocation, unit: number, texture: WebGLTexture) {
        gl.activeTexture(gl.TEXTURE0+unit);
        gl.bindTexture(gl.TEXTURE_2D, texture);
        gl.uniform1i(name, unit);
        gl.activeTexture(gl.TEXTURE0);
      }
      return () => {
        gl.uniform1i(pass, reflected ? 1 : 0);
        gl.uniform2f(size, reflected ? mirror.w : frame.w, reflected ? mirror.h : frame.h);
        gl.uniform3f(tint, ...season);
        gl.uniform3f(direction, ...shadowDir);
        if (wind && scene.env) gl.uniform2f(wind, ...scene.env.windVec);
        if (depth) sampler(depth, 10, shadow.texture);
        if (image) sampler(image, 11, mirror.texture);
        if (noise) sampler(noise, 12, lattice.texture);
      };
    }
    const mesh = buildCourt();
    const solids = (vs: string, fs: string, indices: Uint32Array = mesh.indices) =>
      kit.pass(vs, fs, [[mesh.vertices, [3, 3, 3, 1, 2, 1, 1]]], 0, 1, indices, undefined, configure);
    const caster = solids(shader.DEPTH_VERT, shader.DEPTH_FRAG);
    // A second index list shares the vertex buffer. Its sides enclose
    // the portrait frustum plus the full pan and eye shift. Off-camera
    // objects still cast shadows, even when using the narrower list.
    const slope = .36, shift = .6;
    const narrow = cullToWedge({
      verts: mesh.vertices, idx: mesh.indices, solidCount: mesh.indices.length,
      leafCount: 0, triangles: mesh.indices.length/3,
    }, [0, 0, -shift/slope], 0, Math.atan(slope));
    const portrait = solids(shader.COURT_VERT, shader.COURT_FRAG, narrow.idx);
    const full = solids(shader.COURT_VERT, shader.COURT_FRAG);
    const sky = kit.pass(shader.SKY_VERT, shader.SKY, [[FULL_TRIANGLE, [2]]], 3, 0, undefined, undefined, configure);
    const x = poolWidth/2;
    const plane = new Float32Array([-x, 0, x, 0, x, poolEnd, -x, 0, x, poolEnd, -x, poolEnd]);
    const pool = kit.pass(shader.POOL_VERT, shader.POOL_FRAG, [[plane, [2]]], 6, 0, undefined, undefined, configure);
    const frame = pastureFrame(1, 1, 0);
    function draw(light: Vec3, tint: Vec3) {
      season = tint;
      gl.clearDepth(1);
      gl.depthFunc(gl.LESS);
      let draws = 5;
      if (!baked) {
        gl.bindFramebuffer(gl.FRAMEBUFFER, lattice.fbo);
        gl.viewport(0, 0, lattice.w, lattice.h);
        bake(frame);
        baked = true;
        draws++;
      }
      // The architecture is static. Reuse the light-space depth until a
      // 30 m shadow would move about one texel. Both views sample that pose.
      if (Math.hypot(light[0]-shadowDir[0], light[1]-shadowDir[1], light[2]-shadowDir[2]) > .0006) {
        shadowDir = light;
        gl.bindFramebuffer(gl.FRAMEBUFFER, shadow.fbo);
        gl.viewport(0, 0, shadow.w, shadow.h);
        gl.clear(gl.DEPTH_BUFFER_BIT);
        caster(frame);
        draws++;
      }
      gl.depthFunc(gl.LEQUAL);
      // The mirror sees a slightly wider angle. Fall back to the full
      // court for either a wider aspect ratio or an outlying camera.
      const reach = (1/shader.MIRROR_MARGIN + Math.abs(frame.projection[2])) / frame.projection[0];
      const court = reach <= slope && Math.abs(scene.parallax[0]) <= shift ? portrait : full;
      reflected = true;
      gl.bindFramebuffer(gl.FRAMEBUFFER, mirror.fbo);
      gl.viewport(0, 0, mirror.w, mirror.h);
      // Water is below the projected horizon. Leave 6% for the mirror
      // inset (1.55%), maximum ripple offset (<4%) and bilinear taps.
      const horizon = .5 + frame.projection[3]*.5;
      const top = scene.parallax[1] > 0 ? Math.min(1, Math.max(0, horizon+.06)) : 1;
      gl.enable(gl.SCISSOR_TEST);
      try {
        gl.scissor(0, 0, mirror.w, Math.ceil(top*mirror.h));
        gl.clear(gl.DEPTH_BUFFER_BIT);
        court(frame);
        sky(frame);
      } finally {
        gl.disable(gl.SCISSOR_TEST);
        reflected = false;
      }
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, frame.w, frame.h);
      court(frame);
      pool(frame);
      sky(frame);
      return draws;
    }
    return { frame, draw, dispose, forget: kit.forget };
  } catch (error) {
    dispose();
    throw error;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
  }
}

// Off-axis architectural projection keeps the uprights parallel as the
// horizon moves. A small counter-motion of the eye separates near and far.
function pose(frame: Frame, p: PastureScene['parallax'], yaw: number, pitch: number) {
  const { w, h } = frame;
  const wide = Math.min(1, Math.max(0,(w/h-.63)/1.09));
  const focal = Math.min(w*1.733, h*(1.089+.763*wide));
  const pan = Math.tan(yaw), tilt = Math.tan(pitch);
  p[0] = -10*pan;
  p[1] = EYE-3.2*tilt;
  p[2] = pan;
  p[3] = tilt;
  frame.projection = [2*focal/w, 2*focal/h, -2*pan*focal/w, -.038-.322*wide-2*tilt*focal/h];
}

export function createAlhambraGround(gl: WebGL2RenderingContext): GroundAdapter {
  const scene: PastureScene = { env: null, sky: null, lighting: null, parallax: [0, 0, 0, 0] };
  let resources: ReturnType<typeof buildScene> | null = buildScene(gl, scene);
  let precip: ReturnType<typeof createStagePrecip> | null = null;
  let disposed = false, width = 1, height = 1, elapsed = 0;
  function renderFrame(camera: SkyCameraState, sky: SkyBaseGroundView, input?: GroundFrameInput) {
    if (!resources || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = sky.getEnvironmentFrame(), light = stageLighting(env);
    const [x, y, z] = light.keyDir, c = Math.cos(shader.HEADING), s = Math.sin(shader.HEADING);
    const dir: Vec3 = [x*c-z*s, y, x*s+z*c];
    light.keyDir = dir;
    const frame = resources.frame;
    scene.lighting = frame.tp = light;
    scene.env = env;
    scene.sky = sky;
    const reduced = input?.reducedMotion;
    pastureFrame(input?.width ?? camera.width ?? width, input?.height ?? camera.height ?? height,
      reduced ? 0 : input?.elapsed ?? elapsed, frame);
    const p = scene.parallax;
    pose(frame, p, reduced ? 0 : camera.yaw || 0, reduced ? 0 : camera.pitch || 0);
    gl.disable(gl.BLEND);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.SCISSOR_TEST);
    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    try {
      const phase = input?.seasonPhase ?? { from: env.season, to: env.season, t: 0 };
      let drawCalls = resources.draw(dir, courtyardTint(phase));
      if (precipitationActive(env)) {
        precip ??= createStagePrecip(gl);
        precip.render(frame, env, PASTURE_PRECIP_COUNT, true, [p[0], p[1], 0], [0, .15, 100]);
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
    id: 'alhambra', label: '알함브라',
    getCameraDefaults: () => ({ eye: [0, EYE, 0], yaw: 0, pitch: 0, fovYDeg: 30.21 }),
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
