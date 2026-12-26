// A view across central Seoul. All opaque geometry projects from one eye.
import { FS_QUAD_VERT } from '../companion-stage/shader-common.ts';
import { stageLighting, precipitationActive } from '../companion-stage/sky-adapter.ts';
import { createStagePrecip } from '../companion-stage/sky-precip.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { createPastureDrawKit, FULL_TRIANGLE } from './ground-pasture-draw.ts';
import type { PastureScene } from './ground-pasture-draw.ts';
import { pastureFrame, PASTURE_PRECIP_COUNT } from './ground-pasture.ts';
import { buildCity, prism, waterTank } from './ground-namsan-city.ts';
import { buildLandscape, buildTree, EYE, LENS } from './ground-namsan-land.ts';
import { createForest } from './ground-namsan-forest.ts';
import { createCityView } from './ground-namsan-view.ts';
import { visibleLandscape, visibleLots } from './ground-namsan-visible.ts';
import * as shader from './ground-namsan-shaders.ts';
import { DEG, dot3 } from './math-utils.ts';
import type { GroundAdapter, GroundFrameInput, SeasonPhase, SkyBaseGroundView, SkyCameraState, Vec3, Vec4 } from './types.ts';

export function seasonWeights({ from, to, t }: SeasonPhase): Vec4 {
  const weight = (id: SeasonPhase['from']) => (id === from ? 1-t : 0) + (id === to ? t : 0);
  return [weight('spring'),weight('summer'),weight('autumn'),weight('winter')];
}

function buildScene(gl: WebGL2RenderingContext, scene: PastureScene) {
  const kit = createPastureDrawKit(gl, scene);
  const texture = gl.createTexture(), target = gl.createFramebuffer();
  let disposeView: (() => void) | undefined;
  let disposeForest: (() => void) | undefined;
  function dispose() {
    disposeForest?.();
    disposeView?.();
    kit.dispose();
    gl.deleteFramebuffer(target);
    gl.deleteTexture(texture);
  }
  try {
    if (!texture || !target) throw new Error('Namsan shadow allocation failed');
    const size = Math.min(3072, gl.getParameter(gl.MAX_TEXTURE_SIZE));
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
      throw new Error('Namsan shadow framebuffer incomplete');
    }

    let caster = false, season: Vec4 = [1,0,0,0], direction: Vec3 = [0,0,0];
    function configure(p: WebGLProgram) {
      const loc = (name: string) => gl.getUniformLocation(p,name);
      const mode = loc('uCaster'), depth = loc('uDepth'), sun = loc('uShadowDir'), weights = loc('uSeason');
      return () => {
        gl.uniform1i(mode, caster ? 1 : 0);
        gl.uniform3f(sun,...direction);
        gl.uniform4f(weights,...season);
        if (!caster) {
          gl.activeTexture(gl.TEXTURE0+10);
          gl.bindTexture(gl.TEXTURE_2D,texture);
          gl.uniform1i(depth,10);
          gl.activeTexture(gl.TEXTURE0);
        }
      };
    }
    const city = buildCity(), land = buildLandscape(), tree = buildTree(), cube = prism(false), roof = prism(true);
    const sky = kit.pass(FS_QUAD_VERT,shader.SKY,[[FULL_TRIANGLE,[2]]],3);
    const blocks = (shadow: boolean, mesh: typeof cube, instances: Float32Array) => kit.pass(shader.CITY,
      shadow ? shader.DEPTH : shader.CITY_FRAG, [[mesh.vertices,[3,3]], [instances,[4,4,4],1]],
      0,instances.length/12,mesh.indices,undefined,configure);
    const quads = new Float32Array([0,1,2].flatMap(i => [-.5,0,i,0, .5,0,i,0, -.5,1,i,0, .5,1,i,0]));
    const lots = visibleLots(city.blocks);
    const facades = kit.pass(shader.FACADES,shader.CITY_FRAG,[[quads,[3,1]],[lots,[4,4,4],1]],
      0,lots.length/12,cube.indices.subarray(0,18),undefined,configure);
    const shadowTree = buildTree(true);
    const forest = createForest(gl,kit,city.trees,tree,configure,size);
    disposeForest = forest.dispose;
    function passes(shadow: boolean) {
      return [
        shadow ? blocks(true,cube,city.blocks) : facades,
        blocks(shadow,roof,shadow ? city.roofs : visibleLots(city.roofs)),
        blocks(shadow,waterTank(!shadow),shadow ? city.tanks : visibleLots(city.tanks)),
        shadow ? kit.pass(shader.TREE,shader.DEPTH,
          [[shadowTree.vertices,[3,3,1]], [city.trees,[4,4],1]],0,city.trees.length/8,shadowTree.indices,undefined,configure) : forest.draw,
        kit.pass(shader.LAND,shadow ? shader.DEPTH : shader.LAND_FRAG,
          [[land.vertices,[3,3,2]]],0,1,shadow ? land.indices : visibleLandscape(land),undefined,configure),
      ];
    }
    const main = passes(false), shadows = passes(true);
    const glass = blocks(false,cube,city.glass);
    const view = createCityView(gl,kit,scene);
    disposeView = view.dispose;
    function draw(frame: Frame, key: Vec3, phase: SeasonPhase) {
      season = seasonWeights(phase);
      gl.clearDepth(1);
      gl.depthFunc(gl.LESS);
      const retained = view.begin(frame,season);
      const changed = !retained?.reuse && forest.prepare(frame,season[3]);
      let count = changed ? 1 : 0;
      // Each texel spans about 0.8 m. Keep the same projection for
      // sampling and casting until the moving sun shifts by .02 degrees.
      if (!retained?.reuse && (dot3(key,direction) < Math.cos(.02*DEG) || changed)) {
        direction = key;
        caster = true;
        gl.bindFramebuffer(gl.FRAMEBUFFER,target);
        gl.viewport(0,0,size,size);
        gl.clear(gl.DEPTH_BUFFER_BIT);
        for (const pass of shadows) pass(frame);
        count += shadows.length;
        caster = false;
      }
      gl.bindFramebuffer(gl.FRAMEBUFFER,retained?.target ?? null);
      gl.viewport(0,0,frame.w,frame.h);
      if (retained?.reuse) {
        // Only panes that won the original depth test reflect the live sky.
        gl.depthFunc(gl.EQUAL);
        gl.depthMask(false);
        glass(frame);
        count++;
      } else {
        gl.clear(gl.DEPTH_BUFFER_BIT);
        for (const pass of main) pass(frame);
        count += main.length;
      }
      gl.depthFunc(gl.LEQUAL);
      sky(frame);
      if (retained) {
        view.present(frame);
        count++;
      }
      return count+1;
    }
    return { draw, dispose, forget: kit.forget };
  } catch (error) {
    dispose();
    throw error;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
  }
}

export function createNamsanGround(gl: WebGL2RenderingContext): GroundAdapter {
  const scene: PastureScene = { env: null, sky: null, lighting: null, parallax: [0,0,0,0] };
  let resources: ReturnType<typeof buildScene> | null = buildScene(gl,scene);
  let precip: ReturnType<typeof createStagePrecip> | null = null;
  let disposed = false, width = 1, height = 1, elapsed = 0;
  const frame = pastureFrame(1,1,0);
  function renderFrame(camera: SkyCameraState, sky: SkyBaseGroundView, input?: GroundFrameInput) {
    if (!resources || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = sky.getEnvironmentFrame(), light = stageLighting(env);
    const [x,y,z] = light.keyDir, c = Math.cos(shader.HEADING), s = Math.sin(shader.HEADING);
    light.keyDir = [x*c-z*s,y,x*s+z*c];
    scene.lighting = light;
    scene.sky = sky;
    scene.env = env;
    const reduced = input?.reducedMotion;
    pastureFrame(input?.width ?? camera.width ?? width, input?.height ?? camera.height ?? height,
      reduced ? 0 : input?.elapsed ?? elapsed,frame);
    const p = scene.parallax;
    p[2] = reduced ? 0 : Math.tan(camera.yaw || 0);
    p[3] = reduced ? 0 : Math.tan(camera.pitch || 0);
    p[0] = p[2]*85;
    p[1] = p[3]*85;
    // A long lens with vertical shift keeps the uprights parallel. Hold
    // the skyline's fraction of the height through portrait crops.
    const focal = LENS*Math.max(frame.h/507,frame.w/1070);
    frame.projection[0] = 2*focal/frame.w;
    frame.projection[1] = 2*focal/frame.h;
    frame.projection[2] = -p[2]*frame.projection[0];
    frame.projection[3] = .144-p[3]*frame.projection[1];
    gl.disable(gl.BLEND);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.SCISSOR_TEST);
    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    try {
      const phase = input?.seasonPhase ?? { from: env.season, to: env.season, t: 0 };
      let drawCalls = resources.draw(frame,light.keyDir,phase);
      // All stage precipitation lies within 42 m, in front of the first street.
      if (precipitationActive(env)) {
        precip ??= createStagePrecip(gl);
        precip.render(frame,env,PASTURE_PRECIP_COUNT,false,[p[0],EYE+p[1],0],[0,.15,50]);
        drawCalls++;
      }
      return { drawCalls, grassInstances: 0 };
    } finally {
      gl.bindFramebuffer(gl.FRAMEBUFFER,null);
      gl.bindVertexArray(null);
      gl.disable(gl.BLEND);
      gl.enable(gl.DEPTH_TEST);
      gl.depthFunc(gl.LESS);
      gl.depthMask(true);
      scene.sky = null;
    }
  }
  return {
    id: 'namsan', label: '남산',
    getCameraDefaults: () => ({ eye: [0,EYE,0], yaw: 0, pitch: 0, fovYDeg: 2*Math.atan(507/(2*LENS))/DEG }),
    getGrassCount: () => 0,
    setQuality() {},
    resize(w,h) { width = w; height = h; },
    update(time) { elapsed = time; },
    render: (camera,sky) => renderFrame(camera,sky), renderFrame,
    onContextLost() { resources?.forget(); resources = precip = null; },
    onContextRestored(next) {
      if (disposed) return;
      gl = next;
      resources = buildScene(next,scene);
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
