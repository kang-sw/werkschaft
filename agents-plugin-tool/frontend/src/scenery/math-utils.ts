import { runInitSync } from './init-tasks.ts';
import type { ParallelCompile } from './init-tasks.ts';
import type { Vec3, SkyCameraParams, SkyCameraState } from './types.ts';

// Shared lightweight 3D math, deterministic procedural noise, and WebGL2 program helpers.
// Zero external dependencies; designed for sandboxed standalone mockups.

export const DEG: number = Math.PI / 180;
export const TAU: number = Math.PI * 2;

export const clamp = (x: number, lo: number, hi: number): number => (x < lo ? lo : x > hi ? hi : x);
// Bounded exponential response; snap removes the settled tail entirely.
export function dampAngle(current: number, target: number, dt: number): number {
  const next = current + (target - current) * (1 - Math.exp(-5 * clamp(finite(dt, 0), 0, .1)));
  return Math.abs(target - next) < 1e-5 ? target : next;
}

export const lerp = (a: number, b: number, t: number): number => a + (b - a) * t;
export const mod = (x: number, m: number): number => ((x % m) + m) % m;
export const finite = (x: number, fb: number): number => (Number.isFinite(x) ? x : fb);

export function smoothstep(e0: number, e1: number, x: number): number {
  const t = clamp((x - e0) / (e1 - e0), 0, 1);
  return t * t * (3 - 2 * t);
}

export function smax(a: number, b: number, k: number): number {
  const h = clamp(0.5 + 0.5 * (a - b) / k, 0, 1);
  return lerp(b, a, h) + k * h * (1 - h);
}

export function normalize3(v: Vec3): Vec3 {
  const l = Math.hypot(v[0], v[1], v[2]) || 1;
  return [v[0] / l, v[1] / l, v[2] / l];
}

export function cross3(a: Vec3, b: Vec3): Vec3 {
  return [
    a[1] * b[2] - a[2] * b[1],
    a[2] * b[0] - a[0] * b[2],
    a[0] * b[1] - a[1] * b[0],
  ];
}

export function dot3(a: Vec3, b: Vec3): number {
  return a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
}

export function sub3(a: Vec3, b: Vec3): Vec3 {
  return [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
}

// Column-major 4x4 perspective matrix (WebGL clip space z in [-1, 1]).
export function mat4Perspective(fovYRad: number, aspect: number, near: number, far: number): Float32Array {
  const f = 1 / Math.tan(fovYRad * 0.5);
  const nf = 1 / (near - far);
  const out = new Float32Array(16);
  out[0] = f / Math.max(aspect, 1e-4);
  out[5] = f;
  out[10] = (far + near) * nf;
  out[11] = -1;
  out[14] = 2 * far * near * nf;
  return out;
}

// Column-major 4x4 lookAt view matrix.
export function mat4LookAt(eye: Vec3, target: Vec3, worldUp: Vec3 = [0, 1, 0]): { mat: Float32Array; forward: Vec3; right: Vec3; up: Vec3 } {
  const f = normalize3(sub3(target, eye));
  const r = normalize3(cross3(f, worldUp));
  const u = cross3(r, f);
  const out = new Float32Array(16);
  out[0] = r[0]; out[4] = r[1]; out[8] = r[2]; out[12] = -dot3(r, eye);
  out[1] = u[0]; out[5] = u[1]; out[9] = u[2]; out[13] = -dot3(u, eye);
  out[2] = -f[0]; out[6] = -f[1]; out[10] = -f[2]; out[14] = dot3(f, eye);
  out[15] = 1;
  return { mat: out, forward: f, right: r, up: u };
}

// Column-major 4x4 multiply: a * b.
export function mat4Multiply(a: Float32Array, b: Float32Array): Float32Array {
  const out = new Float32Array(16);
  for (let col = 0; col < 4; col++) {
    const c = col * 4;
    const b0 = b[c]!, b1 = b[c + 1]!, b2 = b[c + 2]!, b3 = b[c + 3]!;
    out[c]     = a[0]! * b0 + a[4]! * b1 + a[8]!  * b2 + a[12]! * b3;
    out[c + 1] = a[1]! * b0 + a[5]! * b1 + a[9]!  * b2 + a[13]! * b3;
    out[c + 2] = a[2]! * b0 + a[6]! * b1 + a[10]! * b2 + a[14]! * b3;
    out[c + 3] = a[3]! * b0 + a[7]! * b1 + a[11]! * b2 + a[15]! * b3;
  }
  return out;
}

// Build complete camera frame from eye, yaw (rad, 0 = -Z, + right), pitch (rad, + up).
export function buildCamera({ eye, yaw = 0, pitch = 0, fovYDeg = 50, width = 1280, height = 720, near = 0.35, far = 20000 }: SkyCameraParams): SkyCameraState {
  const aspect = width / Math.max(1, height);
  const fovY = fovYDeg * DEG;
  const cp = Math.cos(pitch), sp = Math.sin(pitch);
  const sy = Math.sin(yaw), cy = Math.cos(yaw);
  const forward: Vec3 = [sy * cp, sp, -cy * cp];
  const target: Vec3 = [eye[0] + forward[0], eye[1] + forward[1], eye[2] + forward[2]];
  const proj = mat4Perspective(fovY, aspect, near, far);
  const look = mat4LookAt(eye, target);
  const viewProj = mat4Multiply(proj, look.mat);
  const tanHalfY = Math.tan(fovY * 0.5);
  const tanHalfX = tanHalfY * aspect;
  return {
    eye: [eye[0], eye[1], eye[2]],
    forward: look.forward,
    right: look.right,
    up: look.up,
    yaw, pitch, fovY, aspect, near, far,
    tanHalfY, tanHalfX,
    width, height,
    proj, view: look.mat, viewProj,
  };
}

// Deterministic PRNG (Mulberry32).
export function mulberry32(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a |= 0; a = (a + 0x6D2B79F5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// Fast deterministic 2D value noise, FBM, and ridged multifractal (CPU terrain & grass).
export function createNoise2D(seed: number): (x: number, z: number) => number {
  const s = (seed * 1664525 + 1013904223) >>> 0;
  function hash(ix: number, iz: number): number {
    let h = (Math.imul(ix | 0, 374761393) + Math.imul(iz | 0, 668265263) + s) | 0;
    h = Math.imul(h ^ (h >>> 13), 1274126177);
    return ((h ^ (h >>> 16)) >>> 0) / 4294967296;
  }
  return function noise2(x: number, z: number): number {
    const ix = Math.floor(x), iz = Math.floor(z);
    const fx = x - ix, fz = z - iz;
    const ux = fx * fx * (3 - 2 * fx);
    const uz = fz * fz * (3 - 2 * fz);
    const a = hash(ix, iz);
    const b = hash(ix + 1, iz);
    const c = hash(ix, iz + 1);
    const d = hash(ix + 1, iz + 1);
    return (a + (b - a) * ux) + ((c - a) + (a - b - c + d) * ux) * uz;
  };
}

export function fbm2D(noise: (x: number, z: number) => number, x: number, z: number, octaves = 4): number {
  let sum = 0, amp = 0.5, freq = 1, norm = 0;
  for (let i = 0; i < octaves; i++) {
    sum += amp * (noise(x * freq, z * freq) * 2 - 1);
    norm += amp;
    amp *= 0.5;
    freq *= 2.03;
  }
  return sum / norm;
}

export function ridged2D(noise: (x: number, z: number) => number, x: number, z: number, octaves = 5): number {
  let sum = 0, amp = 0.5, freq = 1, weight = 1, norm = 0;
  for (let i = 0; i < octaves; i++) {
    let n = 1 - Math.abs(noise(x * freq, z * freq) * 2 - 1);
    n = n * n * weight;
    weight = clamp(n * 1.85, 0, 1);
    sum += n * amp;
    norm += amp;
    amp *= 0.5;
    freq *= 2.07;
  }
  return sum / norm;
}

// Compile and link a WebGL2 program, caching active uniform locations.
export function compileProgram(gl: WebGL2RenderingContext, vsSrc: string, fsSrc: string, label: string) {
  return runInitSync(compileProgramSteps(gl, vsSrc, fsSrc, label));
}

export function* compileProgramSteps(gl: WebGL2RenderingContext, vsSrc: string, fsSrc: string, label: string, parallel?: ParallelCompile | null): Generator<string, { program: WebGLProgram; u: Record<string, WebGLUniformLocation | null> }, void> {
  const program = gl.createProgram()!;
  const shaders: WebGLShader[] = [];
  let complete = false;
  try {
    for (const [type, src] of [[gl.VERTEX_SHADER, vsSrc], [gl.FRAGMENT_SHADER, fsSrc]] as const) {
      const sh = gl.createShader(type)!;
      shaders.push(sh);
      gl.shaderSource(sh, src);
      gl.compileShader(sh);
      gl.attachShader(program, sh);
    }
    gl.linkProgram(program);
    yield label + ' compile';
    if (parallel) {
      while (!gl.getProgramParameter(program, parallel.COMPLETION_STATUS_KHR)) yield label + ' wait';
    }
    // Status and uniform queries can block until the driver finishes linking.
    for (const sh of shaders) {
      if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS) && !gl.isContextLost()) {
        throw new Error(label + ' compile error: ' + gl.getShaderInfoLog(sh));
      }
    }
    if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
      throw new Error(label + ' link error: ' + gl.getProgramInfoLog(program));
    }
    const u: Record<string, WebGLUniformLocation | null> = {};
    const count = gl.getProgramParameter(program, gl.ACTIVE_UNIFORMS) || 0;
    for (let i = 0; i < count; i++) {
      const info = gl.getActiveUniform(program, i);
      if (!info) continue;
      const name = info.name.replace(/\[0\]$/, '');
      u[name] = gl.getUniformLocation(program, name);
    }
    yield label + ' uniforms';
    complete = true;
    return { program, u };
  } finally {
    if (!complete) gl.deleteProgram(program);
    for (const sh of shaders) gl.deleteShader(sh);
  }
}
