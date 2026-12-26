// Gallery "pasture" ground: the companion-stage Val d'Orcia meadow (closed-form
// Tuscan hills, cypress-lined lane, wooded ridges, drawn grass blades and one
// shared wind) rendered inside the gallery scenery canvas and lit by the
// gallery's own baked sky and weather.
//
// The stage camera is a fixed window rig, not the gallery's free camera: it has
// no drag. The gallery's pointer yaw/pitch pan and tilt it and slide the eye the
// same way (uParallax), so the sky and far hills move least and the near knoll,
// its grass and flowers most. Its base pass samples the baked sky for every sky
// pixel, so this ground implements renderFrame (the gallery then skips its sky
// backdrop and precipitation, avoiding a second full-screen sky draw) and draws
// the stage's own precipitation in the same window projection.
//
// Worker-safe: no DOM, window or document access.
import * as geometry from '../companion-stage/geometry.ts';
import * as meadow from '../companion-stage/shader-meadow.ts';
import { palette } from '../companion-stage/palette.ts';
import { precipitationActive, stageLighting } from '../companion-stage/sky-adapter.ts';
import { createStagePrecip } from '../companion-stage/sky-precip.ts';
import { frameHeight, projection } from '../companion-stage/window-geometry.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { smoothstep } from './math-utils.ts';
import * as pasture from './ground-pasture-shaders.ts';
import { runInitAsync, runInitSync } from './init-tasks.ts';
import type { InitTasks } from './init-tasks.ts';
import { billboardGeometry, createPastureDrawKit, FULL_TRIANGLE } from './ground-pasture-draw.ts';
import type { PastureDraw, PastureDrawKit, PastureScene } from './ground-pasture-draw.ts';
import type {
  GroundAdapter, GroundCameraDefaults, GroundFrameInput, GroundRenderStats, QualityId,
  SkyBaseGroundView, SkyCameraState, EnvironmentState,
} from './types.ts';

export const PASTURE_GROUND_ID = 'pasture';
/** Fixed stage elevation: lifts the eye enough to show the lane and the hills over the knoll in a tall panel. */
export const PASTURE_ELEVATION = 0.35;
/** Stage rain/snow particles; the gallery profile count is not exposed to grounds. */
export const PASTURE_PRECIP_COUNT = 1400;
/** Metres the eye slides per tangent unit of pointer pan or tilt (about 0.14 m at the 3 degree limit). */
export const PASTURE_PARALLAX_SHIFT = 2.6;
const PASTURE_DRAW_CALLS = 6;

interface PastureResources {
  kit: PastureDrawKit;
  draw: PastureDraw;
  grassN: number;
}

type Scene = PastureScene & { spring: number };

function* buildSceneSteps(gl: WebGL2RenderingContext, scene: Scene, tasks: InitTasks = {}): Generator<string, PastureResources, void> {
  const kit = createPastureDrawKit(gl, scene);
  let complete = false;
  try {
    const d = geometry.generateMeadowInstances(), view = geometry.MEADOW_CAMERA;
    const grass = geometry.buildGrassBladeMesh(), flower = geometry.buildFlowerMesh(), cypress = geometry.buildCypressMesh();
    yield 'pasture instances';
    const bindSpring = (program: WebGLProgram) => {
      const spring = gl.getUniformLocation(program, 'uSpring');
      return () => gl.uniform1f(spring, scene.spring);
    };
    const plants = (label: string, vert: string, mesh: typeof grass, count: number, pos: Float32Array, vars: Float32Array) =>
      kit.passSteps(label, tasks, vert, meadow.MEADOW_GRASS_FRAG, [[mesh.verts, [3]], [pos, [4], 1], [vars, [4], 1]], 0,
        count, mesh.idx, undefined, bindSpring);
    const base = yield* kit.passSteps('pasture-terrain', tasks, pasture.BASE_VERT, pasture.BASE_FRAG,
      [[FULL_TRIANGLE, [2]]], 3, 0, undefined, undefined, bindSpring);
    const solids = [
      yield* plants('pasture-grass', pasture.GRASS_VERT, grass, d.grassN, d.gPos, d.gVar),
      yield* plants('pasture-trees', pasture.CYPRESS_VERT, cypress, d.treeN, d.tPos, d.tVar),
      yield* plants('pasture-flowers', pasture.FLOWER_VERT, flower, d.flowerN, d.fPos, d.fVar),
    ];
    const motes = yield* kit.passSteps('pasture-motes', tasks, meadow.MOTE_VERT, meadow.MOTE_FRAG,
      ...billboardGeometry(d.mPos, d.mVar, d.moteN, [0, view.eye, view.climb, view.pitch, view.far, view.tilt]));
    const shadows = yield* kit.passSteps('pasture-shadows', tasks, meadow.MEADOW_SHADOW_VERT, meadow.MEADOW_SHADOW_FRAG,
      ...billboardGeometry(d.tPos, d.tVar, d.treeN));
    const resources = { kit, draw: kit.layered(base, solids, motes, shadows), grassN: d.grassN };
    complete = true;
    return resources;
  } finally {
    // An aborted, failed or lost build owns every object created so far.
    if (!complete) {
      if (gl.isContextLost()) kit.forget();
      else kit.dispose();
    }
  }
}

/** Stage frame for a gallery canvas in device pixels (uDpr 1 keeps every px-derived term consistent). */
export function pastureFrame(width: number, height: number, time: number, out?: Frame): Frame {
  const w = Math.max(1, Math.floor(width)), h = Math.max(1, Math.floor(height));
  const scale = frameHeight(w, h, true);
  const frame = out ?? {
    w, h, dpr: 1, y: 0, rows: h, win: [w, scale, 0, PASTURE_ELEVATION], projection: [0, 0, 0, 0],
    time, timeOfDay: 12, tp: palette(12),
  };
  frame.w = w; frame.h = h; frame.dpr = 1; frame.y = 0; frame.rows = h;
  frame.win[0] = w; frame.win[1] = scale; frame.win[2] = 0; frame.win[3] = PASTURE_ELEVATION;
  frame.projection = projection(w, h, w, scale, 0);
  frame.time = time;
  return frame;
}

const newScene = (): Scene => ({ spring: 0, env: null, sky: null, lighting: null, parallax: [0, 0, 0, 0] });

export function createPastureGround(gl: WebGL2RenderingContext): GroundAdapter {
  const scene = newScene();
  return pastureAdapter(gl, scene, runInitSync(buildSceneSteps(gl, scene)));
}

/** The same scene built in bounded init tasks: one program compile, link query or upload per task. */
export async function createPastureGroundAsync(gl: WebGL2RenderingContext, tasks: InitTasks): Promise<GroundAdapter> {
  const scene = newScene();
  return pastureAdapter(gl, scene, await runInitAsync(buildSceneSteps(gl, scene, tasks), tasks));
}

function pastureAdapter(gl: WebGL2RenderingContext, scene: Scene, built: PastureResources): GroundAdapter {
  let context = gl;
  let resources: PastureResources | null = built;
  let precip: ReturnType<typeof createStagePrecip> | null = null;
  let disposed = false, lost = false;
  let width = 1, height = 1, elapsed = 0;
  const frame = pastureFrame(1, 1, 0);
  const idle: GroundRenderStats = { drawCalls: 0, grassInstances: 0 };

  function getCameraDefaults(): GroundCameraDefaults {
    const view = geometry.MEADOW_CAMERA;
    return { eye: [0, view.eye + view.climb * PASTURE_ELEVATION, 0], yaw: 0, pitch: 0, fovYDeg: 45 };
  }

  function renderFrame(camera: SkyCameraState, skyBase: SkyBaseGroundView, input?: GroundFrameInput): GroundRenderStats {
    if (disposed || lost || !resources || context.isContextLost()) return idle;
    const g = context;
    const env = skyBase.getEnvironmentFrame();
    scene.sky = skyBase;
    scene.env = env;
    scene.lighting = stageLighting(env);
    const { from, to, t } = input?.seasonPhase ?? { from: env.season, to: env.season, t: 0 };
    scene.spring = smoothstep(0.50, 0.95, (from === 'spring' ? 1 - t : 0) + (to === 'spring' ? t : 0));
    const w = input?.width ?? camera.width ?? width, h = input?.height ?? camera.height ?? height;
    const reduced = input?.reducedMotion ?? false;
    // prefers-reduced-motion holds every wind, blade and mote at time 0.
    pastureFrame(w, h, reduced ? 0 : input?.elapsed ?? elapsed, frame);
    // Pointer pan/tilt in tangent units: the base pass turns its rays, the meshes
    // shift their projection by the same amount, and both see the slid eye.
    const pan = reduced ? 0 : Math.tan(camera.yaw || 0), tilt = reduced ? 0 : Math.tan(camera.pitch || 0);
    const p = scene.parallax;
    p[0] = pan * PASTURE_PARALLAX_SHIFT; p[1] = tilt * PASTURE_PARALLAX_SHIFT; p[2] = pan; p[3] = tilt;
    frame.projection[2] -= pan * frame.projection[0];
    frame.projection[3] -= tilt * frame.projection[1];

    g.bindFramebuffer(g.FRAMEBUFFER, null);
    g.viewport(0, 0, frame.w, frame.h);
    g.disable(g.BLEND);
    g.disable(g.CULL_FACE);
    g.disable(g.SCISSOR_TEST);
    g.enable(g.DEPTH_TEST);
    g.depthMask(true);
    resources.draw(frame);
    let drawCalls = PASTURE_DRAW_CALLS;
    if (precipitationActive(env)) {
      precip ??= createStagePrecip(g);
      const view = geometry.MEADOW_CAMERA;
      precip.render(frame, env, PASTURE_PRECIP_COUNT, true, [p[0], view.eye + view.climb * PASTURE_ELEVATION + p[1], 0],
        [view.tilt + view.pitch * PASTURE_ELEVATION, 0.15, view.far]);
      drawCalls++;
    }
    g.bindVertexArray(null);
    g.disable(g.BLEND);
    g.depthMask(true);
    g.depthFunc(g.LESS);
    scene.sky = null;
    return { drawCalls, grassInstances: resources.grassN };
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    if (!lost && !context.isContextLost()) {
      resources?.kit.dispose();
      precip?.dispose();
    } else {
      resources?.kit.forget();
    }
    resources = null;
    precip = null;
    scene.env = scene.sky = scene.lighting = null;
  }

  return {
    id: PASTURE_GROUND_ID,
    label: '초원',
    getCameraDefaults,
    setQuality(_quality: QualityId) {},
    getGrassCount: () => resources?.grassN ?? 0,
    render: (camera, skyBase) => renderFrame(camera, skyBase),
    renderFrame,
    resize(w: number, h: number) { width = w; height = h; },
    update(timeSec: number, _dt: number, _env: EnvironmentState) { elapsed = timeSec; },
    onContextLost() {
      lost = true;
      resources?.kit.forget();
      resources = null;
      precip = null;
    },
    onContextRestored(next: WebGL2RenderingContext) {
      if (disposed) return;
      context = next;
      lost = false;
      resources = runInitSync(buildSceneSteps(context, scene));
    },
    dispose,
  };
}
