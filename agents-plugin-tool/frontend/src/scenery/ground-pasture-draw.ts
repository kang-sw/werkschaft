// Small draw kit for the gallery pasture ground. It mirrors the private pass /
// mesh / billboard / layered closures of companion-stage/renderer.ts so the
// stage's meadow shaders run unchanged, without reaching into that renderer
// (which also owns its own sky). Every GL object it allocates is tracked and
// released by dispose(); after a context loss, forget() drops the handles.
import { stageWeatherBinder } from '../companion-stage/sky-adapter.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { withInitGeometry } from './init-tasks.ts';
import type { InitTasks } from './init-tasks.ts';
import { compileProgramSteps } from './math-utils.ts';
import type { SkyBaseGroundView, SkyEnvironmentFrame } from './types.ts';

export type PastureDraw = (frame: Frame) => void;
type Attribute = [Float32Array, number[], number?];
/** x, eye, climb, pitch, zFar, level: the mote pass's camera rig. */
export type MoteCamera = [number, number, number, number, number, number?];

export interface PastureScene {
  env: SkyEnvironmentFrame | null;
  sky: SkyBaseGroundView | null;
  lighting: Frame['tp'] | null;
  /** uParallax: eye shift x, y (m), pan, tilt (tangent units); zero holds the stage framing. */
  parallax: [number, number, number, number];
}

export const FULL_TRIANGLE = new Float32Array([-1, -1, 3, -1, -1, 3]);
export const QUAD = new Float32Array([-1, -1, 1, -1, 1, 1, -1, -1, 1, 1, -1, 1]);

/** attributes, vertex count, instances, indices, mote camera, extra uniform binder. */
export type PassGeometry = [attributes: Attribute[], count: number, instances?: number, indices?: Uint16Array | Uint32Array,
  moteCamera?: MoteCamera, configure?: (p: WebGLProgram) => () => void];
export const billboardGeometry = (pos: Float32Array, vars: Float32Array, count: number, camera?: MoteCamera): PassGeometry =>
  [[[QUAD, [2]], [pos, [4], 1], [vars, [4], 1]], 6, count, undefined, camera];

function compile(gl: WebGL2RenderingContext, type: number, source: string) {
  const shader = gl.createShader(type);
  if (!shader) throw new Error('Pasture shader allocation failed');
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const log = gl.getShaderInfoLog(shader);
    gl.deleteShader(shader);
    throw new Error(log || 'Pasture shader compilation failed');
  }
  return shader;
}

export function createPastureDrawKit(gl: WebGL2RenderingContext, scene: PastureScene) {
  // Weak keys: large scenes hold around 100 MB of geometry that is not needed after the upload.
  let shared = new WeakMap<Float32Array | Uint16Array | Uint32Array, WebGLBuffer>();
  const buffers: WebGLBuffer[] = [];
  const arrays: WebGLVertexArrayObject[] = [];
  const programs: WebGLProgram[] = [];

  function bind(target: number, data: Float32Array | Uint16Array | Uint32Array) {
    const existing = shared.get(data);
    if (existing) { gl.bindBuffer(target, existing); return; }
    const buffer = gl.createBuffer();
    if (!buffer) throw new Error('Pasture buffer allocation failed');
    shared.set(data, buffer);
    buffers.push(buffer);
    gl.bindBuffer(target, buffer);
    gl.bufferData(target, data, gl.STATIC_DRAW);
  }

  function program(vertex: string, fragment: string) {
    const p = gl.createProgram();
    if (!p) throw new Error('Pasture program allocation failed');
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
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) {
      throw new Error(gl.getProgramInfoLog(p) || 'Pasture program link failed');
    }
    return p;
  }

  function assemble(p: WebGLProgram, fragment: string, attributes: Attribute[], count: number,
    instances = 0, indices?: Uint16Array | Uint32Array, moteCamera?: MoteCamera,
    configure?: (p: WebGLProgram) => () => void): PastureDraw {
    const vao = gl.createVertexArray();
    if (!vao) throw new Error('Pasture vertex array allocation failed');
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
    // The draw keeps the count and type only, not the index array.
    const indexCount = indices?.length ?? 0, indexType = indices instanceof Uint32Array ? gl.UNSIGNED_INT : gl.UNSIGNED_SHORT;
    gl.bindVertexArray(null);

    // The base pass samples the gallery's baked sky itself, so the gallery
    // backdrop is never drawn behind it (see ground-pasture.ts).
    const bakedSky = fragment.includes('vec4 sampleBakedSkyRGBA');
    const bindExtra = configure?.(p);
    const weather = stageWeatherBinder(gl, p);
    const uniform = (name: string) => gl.getUniformLocation(p, name);
    const res = uniform('uRes'), dpr = uniform('uDpr'), time = uniform('uTime'), win = uniform('uWin');
    const proj = uniform('uProjection');
    const sunDir = uniform('uSunDir'), sunCol = uniform('uSunCol'), moonDir = uniform('uMoonDir'), moonCol = uniform('uMoonCol');
    const keyDir = uniform('uKeyDir'), keyCol = uniform('uKeyCol'), zen = uniform('uZen'), hor = uniform('uHor');
    const glow = uniform('uGlow'), amb = uniform('uAmb'), misc = uniform('uMisc');
    const camera = uniform('uCamPos'), tilt = uniform('uTilt'), far = uniform('uZFar'), parallax = uniform('uParallax');

    return (frame: Frame) => {
      const tp = scene.lighting ?? frame.tp;
      gl.useProgram(p);
      if (bakedSky && scene.sky) scene.sky.bindSamplers(gl, p, 0);
      if (scene.env) weather(scene.env);
      gl.uniform2f(res, frame.w, frame.h);
      gl.uniform1f(dpr, frame.dpr);
      gl.uniform1f(time, frame.time);
      gl.uniform4f(win, ...frame.win);
      gl.uniform4f(proj, ...frame.projection);
      const shift = scene.parallax;
      if (parallax) gl.uniform4f(parallax, ...shift);
      if (!bakedSky) gl.uniform3f(sunDir, tp.sunDir[0]!, tp.sunDir[1]!, tp.sunDir[2]!);
      gl.uniform3f(sunCol, tp.sunCol[0]!, tp.sunCol[1]!, tp.sunCol[2]!);
      if (!bakedSky) gl.uniform3f(moonDir, tp.moonDir[0]!, tp.moonDir[1]!, tp.moonDir[2]!);
      gl.uniform3f(moonCol, tp.moonCol[0]!, tp.moonCol[1]!, tp.moonCol[2]!);
      gl.uniform3f(keyDir, tp.keyDir[0]!, tp.keyDir[1]!, tp.keyDir[2]!);
      gl.uniform3f(keyCol, tp.keyCol[0]!, tp.keyCol[1]!, tp.keyCol[2]!);
      gl.uniform3f(zen, tp.zen[0]!, tp.zen[1]!, tp.zen[2]!);
      gl.uniform3f(hor, tp.hor[0]!, tp.hor[1]!, tp.hor[2]!);
      gl.uniform3f(glow, tp.glow[0]!, tp.glow[1]!, tp.glow[2]!);
      gl.uniform3f(amb, tp.amb[0]!, tp.amb[1]!, tp.amb[2]!);
      gl.uniform4f(misc, tp.stars, tp.night, frame.timeOfDay, tp.mist);
      if (moteCamera) {
        const [x, y, rise, pitch, zFar, level = 0.02] = moteCamera;
        gl.uniform3f(camera, x + shift[0], y + rise * frame.win[3] + shift[1], 0);
        gl.uniform1f(tilt, level + pitch * frame.win[3]);
        gl.uniform1f(far, zFar);
      }
      bindExtra?.();
      gl.bindVertexArray(vao);
      if (indexCount) gl.drawElementsInstanced(gl.TRIANGLES, indexCount, indexType, 0, instances);
      else if (instances) gl.drawArraysInstanced(gl.TRIANGLES, 0, count, instances);
      else gl.drawArrays(gl.TRIANGLES, 0, count);
    };
  }

  function pass(vertex: string, fragment: string, ...rest: PassGeometry): PastureDraw {
    return assemble(program(vertex, fragment), fragment, ...rest);
  }
  /** `pass` as init stages: `<label> compile`, `<label> wait`, `<label> uniforms`, `<label> buffers`. */
  function* passSteps(label: string, tasks: InitTasks, vertex: string, fragment: string, ...rest: PassGeometry): Generator<string, PastureDraw, void> {
    const { program: p } = yield* compileProgramSteps(gl, vertex, fragment, label, tasks.parallelCompile);
    programs.push(p);
    const draw = withInitGeometry(gl, !!tasks.signal, () => assemble(p, fragment, ...rest));
    yield label + ' buffers';
    return draw;
  }

  const billboard = (vs: string, fs: string, pos: Float32Array, vars: Float32Array, count: number, camera?: MoteCamera) =>
    pass(vs, fs, ...billboardGeometry(pos, vars, count, camera));
  const mesh = (vs: string, fs: string, data: Float32Array, widths: number[], idx: Uint16Array,
    count: number, ...instanceData: Float32Array[]) =>
    pass(vs, fs, [[data, widths], ...instanceData.map((a): Attribute => [a, [4], 1])], 0, count, idx);

  /** Background with ALWAYS depth, then multiplicative shadows, solids and additive particles. */
  function layered(background: PastureDraw, solids: PastureDraw[], particles?: PastureDraw, shadows?: PastureDraw): PastureDraw {
    return (frame) => {
      gl.depthFunc(gl.ALWAYS);
      background(frame);
      gl.depthFunc(gl.LEQUAL);
      if (shadows) {
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ZERO, gl.SRC_COLOR);
        shadows(frame);
        gl.disable(gl.BLEND);
        gl.depthMask(true);
      }
      for (const draw of solids) draw(frame);
      if (particles) {
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE);
        particles(frame);
        gl.disable(gl.BLEND);
        gl.depthMask(true);
      }
    };
  }

  /** Drop handles that died with a lost context, without GL calls. */
  function forget() {
    arrays.length = 0;
    programs.length = 0;
    buffers.length = 0;
    shared = new WeakMap();
  }
  /** Delete every tracked GL object. */
  function dispose() {
    gl.useProgram(null);
    gl.bindVertexArray(null);
    for (const vao of arrays) gl.deleteVertexArray(vao);
    for (const buffer of buffers) gl.deleteBuffer(buffer);
    for (const p of programs) gl.deleteProgram(p);
    forget();
  }

  return {
    pass,
    passSteps,
    billboard,
    mesh,
    layered,
    counts: () => ({ programs: programs.length, arrays: arrays.length, buffers: buffers.length }),
    dispose,
    forget,
  };
}
export type PastureDrawKit = ReturnType<typeof createPastureDrawKit>;
