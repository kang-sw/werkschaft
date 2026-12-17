import {compileProgramSteps, mulberry32} from './math-utils.ts';
import {trackInitResources, withInitGeometry} from './init-tasks.ts';
import type {InitTasks} from './init-tasks.ts';
import {makeSolid, buildNoiseSteps, saveGL, restoreGL, withInitTexture, withInitTargets} from './sky-gl.ts';
import {makeAtmosphere} from './sky-atmosphere.ts';
import {TRANSMITTANCE_FRAGMENT, MULTIPLE_FRAGMENT, VIEW_FRAGMENT} from './sky-shaders-air.ts';
import {allocatedProfile, createUnitTargets, supportsHalfFloatTargets} from './sky-tier.ts';
import {SHADOW_UNIT} from './sky-presets.ts';
import type {SkyOptions, SkyResources} from './sky-engine-types.ts';
import type {resolveSkyProfile} from './sky-profile.ts';
import {FULLSCREEN_VERTEX, SKY_BACKDROP_VERTEX, SKY_BACKDROP_FRAGMENT, HERO_FRAGMENT, PUFF_FRAGMENT,
  CIRRUS_FRAGMENT, SHADOW_FRAGMENT, DEBUG_LAYER_FRAGMENT, PRECIP_VERTEX, PRECIP_FRAGMENT} from './sky-shaders.ts';

export function* buildSkyResources(context: WebGL2RenderingContext, profile: ReturnType<typeof resolveSkyProfile>, tasks: InitTasks, display?: SkyOptions['display']): Generator<string, SkyResources, void> {
  if (!context || typeof context.texStorage3D !== 'function') {
    throw new Error('sky-base.js requires a WebGL2 context');
  }
  const resources = trackInitResources(context), gl = resources.gl;
  const staged = !!tasks.signal;
  const saved = staged ? null : saveGL(gl);
  const made = { targets: [], programs: [], units: [], profile, noiseSize: profile.noiseSize, precipCount: profile.precipCount } as unknown as SkyResources;
  let complete = false;
  try {
    // Enabling a format extension after the noise draws can drain the GPU queue.
    const halfFloat = staged ? supportsHalfFloatTargets(gl) : undefined;
    if (!staged) gl.activeTexture(gl.TEXTURE0);
    made.vao = gl.createVertexArray();
    withInitTexture(gl, staged, gl.TEXTURE_2D, () => {
      made.fallbackLayer = makeSolid(gl, [0, 0, 0, 255], gl.CLAMP_TO_EDGE);
      made.fallbackShadow = makeSolid(gl, [255, 255, 255, 255], gl.REPEAT);
    });
    yield 'sky context prep';
    for (const [key, vs, fs] of [
      ['transmittance', FULLSCREEN_VERTEX, TRANSMITTANCE_FRAGMENT],
      ['multiple', FULLSCREEN_VERTEX, MULTIPLE_FRAGMENT],
      ['skyView', FULLSCREEN_VERTEX, VIEW_FRAGMENT],
      ['hero', FULLSCREEN_VERTEX, HERO_FRAGMENT],
      ['puff', FULLSCREEN_VERTEX, PUFF_FRAGMENT],
      ['cirrus', FULLSCREEN_VERTEX, CIRRUS_FRAGMENT],
      ['shadow', FULLSCREEN_VERTEX, SHADOW_FRAGMENT],
      ['backdrop', SKY_BACKDROP_VERTEX, display?.backdropFragment ?? SKY_BACKDROP_FRAGMENT],
      ['debug', FULLSCREEN_VERTEX, DEBUG_LAYER_FRAGMENT],
      ['precip', display?.precipVertex ?? PRECIP_VERTEX, PRECIP_FRAGMENT],
    ] as const) {
      made[key]! = yield* compileProgramSteps(gl, vs, fs, 'sky ' + key, tasks.parallelCompile);
      made.programs.push(made[key]!);
    }

    made.noise = yield* buildNoiseSteps(gl, made.vao, tasks.parallelCompile, profile.noiseSize, staged);
    const quad = new Float32Array([
      -1, -1, 1, -1, 1, 1,
      -1, -1, 1, 1, -1, 1,
    ]);
    const drops = new Float32Array(profile.precipCount * 4);
    const prng = mulberry32(9021);
    for (let i = 0; i < profile.precipCount; i++) {
      drops[i * 4 + 0]! = prng();
      drops[i * 4 + 1]! = prng();
      drops[i * 4 + 2]! = prng();

      drops[i * 4 + 3]! = (i + prng()) / profile.precipCount;
    }
    withInitGeometry(gl, staged, () => {
      made.precipVao = gl.createVertexArray();
      gl.bindVertexArray(made.precipVao);
      made.precipQuadBuf = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, made.precipQuadBuf);
      gl.bufferData(gl.ARRAY_BUFFER, quad, gl.STATIC_DRAW);
      gl.enableVertexAttribArray(0);
      gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
      made.precipInstBuf = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, made.precipInstBuf);
      gl.bufferData(gl.ARRAY_BUFFER, drops, gl.STATIC_DRAW);
      gl.enableVertexAttribArray(1);
      gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
      gl.vertexAttribDivisor(1, 1);
      gl.bindVertexArray(null);
    });
    yield 'sky precipitation geometry';
    for (let i = 0; i <= SHADOW_UNIT; i++) {
      if (i === 2 || !profile.enabledMask[i]) { made.units.push(null); continue; }
      const unit = withInitTargets(gl, staged, () => createUnitTargets(gl, profile, i, halfFloat));
      made.units.push(unit);
      made.targets.push(unit.A, unit.B, unit.S);
      yield 'sky render targets';
    }
    made.air = withInitTargets(gl, staged, () => makeAtmosphere(gl));
    made.profile = allocatedProfile(profile, made);
    complete = true;
    return made;
  } finally {
    if (complete) resources.release(); else resources.dispose();
    restoreGL(gl, saved);
  }
}

export function destroySkyResources(gl: WebGL2RenderingContext, res: SkyResources) {
  for (const t of [...res.targets, ...Object.values(res.air)]) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.tex); }
  for (const p of res.programs) gl.deleteProgram(p.program);
  for (const tex of [res.noise, res.fallbackLayer, res.fallbackShadow]) if (tex) gl.deleteTexture(tex);
  for (const vao of [res.vao, res.precipVao]) if (vao) gl.deleteVertexArray(vao);
  for (const buf of [res.precipQuadBuf, res.precipInstBuf]) if (buf) gl.deleteBuffer(buf);
}
