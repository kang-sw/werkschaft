import { FS_QUAD_VERT } from '../companion-stage/shader-common.ts';
import { precipitationActive, stageLighting } from '../companion-stage/sky-adapter.ts';
import { createStagePrecip } from '../companion-stage/sky-precip.ts';
import { pastureFrame, PASTURE_PRECIP_COUNT } from './ground-pasture.ts';
import { createPastureDrawKit, FULL_TRIANGLE, QUAD } from './ground-pasture-draw.ts';
import type { PastureScene } from './ground-pasture-draw.ts';
import { prism } from './ground-namsan-city.ts';
import { seasonWeights } from './ground-namsan.ts';
import { buildBayTree, buildBusan, buildCoast } from './ground-gwangalli-city.ts';
import { fireworkPass, showTime } from './ground-gwangalli-fireworks.ts';
import * as shader from './ground-gwangalli-shaders.ts';
import type { GroundAdapter, GroundFrameInput, SkyBaseGroundView, SkyCameraState, Vec3, Vec4 } from './types.ts';

// Reframe the long lens toward the bridge on tall screens. Every pass,
// including the reflected view, uses the same eye and shifted principal point.
export function composeBay(w: number,h: number,yaw: number,pitch: number) {
  const tall = Math.max(0,Math.min(1,(1.52-w/h)/.89));
  const focal = Math.max(.81*w,(1.72-.13*tall)*h);
  const pan = Math.tan(yaw), tilt = Math.tan(pitch);
  const eye: Vec4 = [pan*89,shader.EYE+tilt*89,pan,tilt];
  const projection: Vec4 = [2*focal/w,2*focal/h,2*focal/w*(.18*tall-pan),.62-2*focal/h*tilt];
  return { eye, projection };
}

function buildScene(gl: WebGL2RenderingContext,scene: PastureScene) {
  const kit = createPastureDrawKit(gl,scene);
  const frame = pastureFrame(1,1,0);
  const buffers: WebGLFramebuffer[] = [], textures: WebGLTexture[] = [];
  const limit = Math.min(3072,gl.getParameter(gl.MAX_TEXTURE_SIZE));
  function dispose() {
    kit.dispose();
    for (const texture of textures) gl.deleteTexture(texture);
    for (const buffer of buffers) gl.deleteFramebuffer(buffer);
  }
  function target(shadow = false) {
    const buffer = gl.createFramebuffer();
    if (!buffer) throw new Error('Gwangalli framebuffer allocation failed');
    buffers.push(buffer);
    function attachment(depth: boolean) {
      const texture = gl.createTexture();
      if (!texture) throw new Error('Gwangalli texture allocation failed');
      textures.push(texture);
      gl.bindTexture(gl.TEXTURE_2D,texture);
      const filter = depth && !shadow ? gl.NEAREST : gl.LINEAR;
      gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MIN_FILTER,filter);
      gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MAG_FILTER,filter);
      gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_WRAP_S,gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_WRAP_T,gl.CLAMP_TO_EDGE);
      if (shadow) {
        gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_COMPARE_MODE,gl.COMPARE_REF_TO_TEXTURE);
        gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_COMPARE_FUNC,gl.LEQUAL);
      }
      return texture;
    }
    const depth = attachment(true), color = shadow ? null : attachment(false);
    let width = 0, height = 0;
    function begin(w: number,h: number) {
      gl.bindFramebuffer(gl.FRAMEBUFFER,buffer);
      if (width!==w || height!==h) {
        for (const tex of [depth,color]) if (tex) {
          const z = tex===depth;
          gl.bindTexture(gl.TEXTURE_2D,tex);
          gl.texImage2D(gl.TEXTURE_2D,0,z ? gl.DEPTH_COMPONENT24 : gl.RGBA8,w,h,0,
            z ? gl.DEPTH_COMPONENT : gl.RGBA,z ? gl.UNSIGNED_INT : gl.UNSIGNED_BYTE,null);
          gl.framebufferTexture2D(gl.FRAMEBUFFER,z ? gl.DEPTH_ATTACHMENT : gl.COLOR_ATTACHMENT0,gl.TEXTURE_2D,tex,0);
        }
        if (shadow) {
          gl.readBuffer(gl.NONE);
          gl.drawBuffers([gl.NONE]);
        }
        if (gl.checkFramebufferStatus(gl.FRAMEBUFFER)!==gl.FRAMEBUFFER_COMPLETE)
          throw new Error('Incomplete Gwangalli framebuffer');
        width=w;
        height=h;
      }
      gl.viewport(0,0,w,h);
      gl.clear(gl.DEPTH_BUFFER_BIT | (shadow ? 0 : gl.COLOR_BUFFER_BIT));
    }
    return { begin, depth, color };
  }
  try {
    const shadow = target(true), city = target(), mirror = target();
    const blocks = buildBusan(), cube = prism(false), trees = buildBayTree(), coast = buildCoast();
    // Start with the +X, +Z and +Y faces of the shared unit prism. In
    // each instance the vertex shader reflects them towards the eye.
    const faces = cube.indices.filter(i => {
      const n = i*6+3;
      return cube.vertices[n]!>0 || cube.vertices[n+1]!>0 || cube.vertices[n+2]!>0;
    });
    let pass = 0, season: Vec4 = [1,0,0,0], direction: Vec3 = [0,1,0];
    function configure(program: WebGLProgram) {
      const loc = (name: string) => gl.getUniformLocation(program,name);
      const mode = loc('uPass'), weights = loc('uSeason'), light = loc('uLight');
      const depth = loc('uDepth'), image = loc('uCity'), reflected = loc('uMirror'), z = loc('uZ');
      function sampler(uniform: WebGLUniformLocation | null, unit: number, tex: WebGLTexture | null) {
        if (!uniform) return;
        gl.activeTexture(gl.TEXTURE0+unit);
        gl.bindTexture(gl.TEXTURE_2D,tex);
        gl.uniform1i(uniform,unit);
      }
      return () => {
        gl.uniform1i(mode,pass);
        gl.uniform4f(weights,...season);
        gl.uniform3f(light,...direction);
        if (pass!==2) sampler(depth,10,shadow.depth);
        if (pass===3) {
          sampler(image,11,city.color);
          sampler(reflected,12,mirror.color);
          sampler(z,13,city.depth);
        }
        gl.activeTexture(gl.TEXTURE0);
      };
    }
    function passes(cast: boolean, reflected = false) {
      const indices = cast ? cube.indices : faces;
      const geometry = reflected ? blocks.mirror : blocks;
      const land = reflected ? buildCoast(true) : coast;
      const frag = (fs: string) => cast ? shader.DEPTH : fs;
      const draws = [
        kit.pass(shader.CITY,frag(shader.CITY_FRAG),[[cube.vertices,[3,3]],[geometry.buildings,[4,4,4],1]],
          0,geometry.buildings.length/12,indices,undefined,configure),
        kit.pass(shader.BEAM,frag(shader.BEAM_FRAG),[[cube.vertices,[3,3]],[geometry.beams,[4,4,2],1]],
          0,geometry.beams.length/10,indices,undefined,configure),
        kit.pass(shader.COAST,frag(shader.COAST_FRAG),[[land.vertices,[3,3]]],0,1,land.indices,undefined,configure),
      ];
      if (!reflected) draws.push(kit.pass(shader.TREE,cast ? shader.TREE_DEPTH : shader.TREE_FRAG,
        [[trees.vertices,[3,3,1]],[blocks.trees,[4,2],1]],0,blocks.trees.length/6,trees.indices,undefined,configure));
      return draws;
    }
    const main = passes(false), caster = passes(true);
    const reflected = passes(false,true);
    const lights = (data: Float32Array) => kit.pass(shader.LAMP,shader.LAMP_FRAG,[[QUAD,[2]],[data,[4,2],1]],
      6,data.length/6,undefined,undefined,configure);
    const lamps = lights(blocks.lights), reflectedLamps = lights(blocks.mirror.lights);
    const bay = kit.pass(FS_QUAD_VERT,shader.BAY,[[FULL_TRIANGLE,[2]]],3,0,undefined,undefined,configure);
    const fireworks = fireworkPass(kit,gl,scene);
    const previous = new Float32Array(32).fill(NaN), inputs = new Float32Array(32);
    let shadowWinter = -1;
    function draw(weights: Vec4, key: Vec3, seconds: number | null) {
      const env = scene.env!;
      let draws = 0;
      gl.clearDepth(1);
      gl.depthFunc(gl.LESS);
      gl.clearColor(0,0,0,0);

      // Cache only the opaque geometry and lamps. The sky, weather,
      // wave field and shells remain live over both views. Tolerate
      // slow sub-texel solar drift, never camera or viewport changes.
      inputs.set(frame.projection);
      inputs.set(scene.parallax,4);
      inputs[8]=frame.w; inputs[9]=frame.h;
      inputs.set(weights,10);
      inputs.set(key,14);
      inputs.set(env.keyCol,17);
      inputs.set(env.ambientColor,20);
      inputs.set(env.fogColor,23);
      inputs[26]=env.nightFactor; inputs[27]=env.overcast;
      inputs[28]=env.fogBoost; inputs[29]=env.snowCover;
      inputs[30]=env.lightning; inputs[31]=env.wetness;
      const changed = inputs.some((v,i) => i<10 || i>=30 ? v!==previous[i]! : Math.abs(v-previous[i]!)>.00031);
      if (changed) {
        const cast = env.nightFactor<.87;
        const refresh = shadowWinter<0 || key.some((v,i)=>Math.abs(v-direction[i]!)>.00031)
          || Math.abs(weights[3]-shadowWinter)>.00031;
        season=weights;
        if (cast && refresh) {
          direction=key;
          pass=2;
          shadow.begin(limit,limit);
          for (const render of caster) render(frame);
          draws+=caster.length;
          shadowWinter=weights[3];
        } else if (!cast && shadowWinter<0) {
          // The shadow sampler still needs a complete comparison texture.
          shadow.begin(1,1);
        }
        const scale = Math.min(2,limit/Math.max(frame.w,frame.h),Math.sqrt(3900000/(frame.w*frame.h)));
        for (const view of [city,mirror]) {
          pass=view===city ? 0 : 1;
          const size = view===city ? scale : scale*.5;
          const drawsForView = view===city ? main : reflected;
          view.begin(Math.max(1,Math.round(frame.w*size)),Math.max(1,Math.round(frame.h*size)));
          for (const render of drawsForView) render(frame);
          draws+=drawsForView.length;
          if (env.nightFactor>.14) {
            gl.enable(gl.BLEND);
            gl.blendFunc(gl.ONE,gl.ONE);
            gl.depthMask(false);
            (view===city ? lamps : reflectedLamps)(frame);
            draws++;
            gl.disable(gl.BLEND);
            gl.depthMask(true);
          }
        }
        previous.set(inputs);
      }
      pass=3;
      gl.bindFramebuffer(gl.FRAMEBUFFER,null);
      gl.viewport(0,0,frame.w,frame.h);
      gl.depthFunc(gl.ALWAYS);
      bay(frame);
      gl.depthFunc(gl.LEQUAL);
      if (seconds!==null) draws+=fireworks(frame,seconds);
      return draws+1;
    }
    return { draw, frame, dispose, forget:kit.forget };
  } catch (error) {
    dispose();
    throw error;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
  }
}

export function createGwangalliGround(gl: WebGL2RenderingContext): GroundAdapter {
  const scene: PastureScene = { env:null, sky:null, lighting:null, parallax:[0,0,0,0] };
  let resources: ReturnType<typeof buildScene> | null = buildScene(gl,scene);
  let precip: ReturnType<typeof createStagePrecip> | null = null;
  let disposed = false, elapsed = 0, width = 1, height = 1;
  function renderFrame(camera: SkyCameraState,sky: SkyBaseGroundView,input?: GroundFrameInput) {
    if (!resources || gl.isContextLost()) return { drawCalls:0, grassInstances:0 };
    const env = sky.getEnvironmentFrame(), light = stageLighting(env);
    const [x,y,z] = light.keyDir, c = Math.cos(shader.HEADING), s = Math.sin(shader.HEADING);
    light.keyDir = [x*c-z*s,y,x*s+z*c];
    const reduced = input?.reducedMotion ?? false;
    const frame = pastureFrame(input?.width ?? camera.width ?? width,input?.height ?? camera.height ?? height,
      reduced ? 0 : input?.elapsed ?? elapsed,resources.frame);
    const view = composeBay(frame.w,frame.h,reduced ? 0 : camera.yaw,reduced ? 0 : camera.pitch);
    scene.parallax=view.eye;
    frame.projection=view.projection;
    scene.lighting=frame.tp=light;
    scene.sky=sky;
    scene.env=env;
    gl.disable(gl.BLEND);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.SCISSOR_TEST);
    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    try {
      const phase = input?.seasonPhase ?? { from:env.season,to:env.season,t:0 };
      let drawCalls = resources.draw(seasonWeights(phase),light.keyDir,showTime(Date.now(),env.nightFactor,reduced));
      if (precipitationActive(env)) {
        precip ??= createStagePrecip(gl);
        precip.render(frame,env,PASTURE_PRECIP_COUNT,false,[view.eye[0],view.eye[1],0],[0,.15,50]);
        drawCalls++;
      }
      return { drawCalls, grassInstances:0 };
    } finally {
      gl.bindFramebuffer(gl.FRAMEBUFFER,null);
      gl.bindVertexArray(null);
      gl.disable(gl.BLEND);
      gl.enable(gl.DEPTH_TEST);
      gl.depthFunc(gl.LESS);
      gl.depthMask(true);
      scene.sky=null;
    }
  }
  return {
    id:'gwangalli',label:'광안리',
    getCameraDefaults: () => ({ eye:[0,shader.EYE,0],yaw:0,pitch:0,fovYDeg:32.42 }),
    getGrassCount: () => 0,
    setQuality() {},
    resize(w,h) { width=w; height=h; },
    update(time) { elapsed=time; },
    render:(camera,sky) => renderFrame(camera,sky), renderFrame,
    onContextLost() { resources?.forget(); resources=precip=null; },
    onContextRestored(next) {
      if (disposed) return;
      gl=next;
      resources=buildScene(next,scene);
    },
    dispose() {
      if (disposed) return;
      disposed=true;
      if (!gl.isContextLost()) { resources?.dispose(); precip?.dispose(); }
      resources=precip=null;
      scene.env=scene.sky=scene.lighting=null;
    },
  };
}
