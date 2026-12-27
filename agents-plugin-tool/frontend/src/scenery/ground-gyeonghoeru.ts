// Gallery "gyeonghoeru" ground: the Gyeonghoeru pavilion of Gyeongbokgung on
// its stone island in the lotus pond, old pines and willows on the islets and
// banks, palace walls and groves behind, and the granite peaks of Seoul beyond.
//
// The pavilion is a real mesh (ground-gyeonghoeru-pavilion.ts), so several
// camera views are possible (GYEONGHOERU_VIEWS). The pond reflection is
// geometric: the whole scene and the far hills are drawn mirrored in y from the
// same camera into a smaller texture which the water samples with ripple
// offsets. The baked gallery sky is sampled by the far-scene pass itself, so
// this ground implements renderFrame and the gallery skips its own backdrop and
// precipitation.
//
// Pointer steering orbits the eye a little around the view's focus point while
// turning it, so near pines slide against the pavilion and the far hills.
//
// Worker-safe: no DOM, window or document access.
import { precipitationActive, stageLighting, stageWeatherBinder } from '../companion-stage/sky-adapter.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { cullToWedge, MeshBuilder, rng, VERTEX_FLOATS } from './ground-gyeonghoeru-mesh.ts';
import type { CulledIndices, MeshData, V3 } from './ground-gyeonghoeru-mesh.ts';
import { buildArchitecture, SITE } from './ground-gyeonghoeru-pavilion.ts';
import { buildFlora, framingBranch } from './ground-gyeonghoeru-flora.ts';
import * as S from './ground-gyeonghoeru-shaders.ts';
import * as SW from './ground-gyeonghoeru-shaders-water.ts';
import * as SF from './ground-gyeonghoeru-shaders-far.ts';
import type {
  EnvironmentState, GroundAdapter, GroundCameraDefaults, GroundFrameInput, GroundRenderStats, QualityId,
  SkyBaseGroundView, SkyCameraState, SkyEnvironmentFrame,
} from './types.ts';

export const GYEONGHOERU_GROUND_ID = 'gyeonghoeru';
/** Scene-to-stage yaw: turns the scene so the day sun stands south-west of the pavilion. */
export const GYEONGHOERU_SCENE_YAW_DEG = 82;
/** Rain and snow particles drawn around the eye. */
export const GYEONGHOERU_PRECIP_COUNT = 1600;
/** Reflection texture scale per quality tier. */
export const GYEONGHOERU_REFLECTION_SCALE: Readonly<Record<QualityId, number>> = { lite: 0.33, balanced: 0.6, high: 0.85 };
/**
 * Multisampling of the reflection's architecture per quality tier, clamped to the context's MAX_SAMPLES.
 * Only the solid pass is multisampled: foliage and the far hills are soft-edged and draw after the resolve.
 */
export const GYEONGHOERU_REFLECTION_SAMPLES: Readonly<Record<QualityId, number>> = { lite: 0, balanced: 4, high: 4 };
/** Every view is framed for this wide-panel aspect; taller panels keep most of its horizontal field. */
const REF_ASPECT = 826 / 480;
const TALL_KEEP = 0.68;
const NEAR = 0.3, FAR = 5000;
const DEG = Math.PI / 180;
/** Pointer turn limits over the renderer's 3 / 1.8 deg, and the cull wedge's slack. */
const TURN_YAW = 3.5 * DEG, TURN_PITCH = 2.2 * DEG, CULL_MARGIN = 3 * DEG, CULL_HEADROOM = 4 * DEG;

export interface GyeonghoeruView {
  /** Eye in the scene frame: +x east, +z north, water at y = 0. */
  pos: V3;
  /** Degrees clockwise from north. */
  heading: number;
  /** Degrees up from level. */
  pitch: number;
  /** Vertical field of view in degrees at the wide reference aspect. */
  fov: number;
  /** Distance to the point pointer steering orbits around. */
  focus?: number;
  /** Extra pitch for the tallest panels, in degrees. */
  tallPitch?: number;
  /** Extra heading for the tallest panels, in degrees, to keep the pavilion in a narrow frame. */
  tallYaw?: number;
  /** Hang a branch of yellow leaves into the top of the view from this side. */
  branch?: 'left' | 'right';
  /** Side of the branch that only the tallest panels see (defaults to the side opposite `branch`, else left). */
  tallBranch?: 'left' | 'right';
}

/** Draft views: 1 across the pond, 2 pond corner, 3 water line, 4 pine islet, 5 far and wide. */
export const GYEONGHOERU_VIEWS: Readonly<Record<string, GyeonghoeruView>> = Object.freeze({
  '1': { pos: [-38, 2.7, -73.5], heading: 24, pitch: 3.5, fov: 36, focus: 80, tallPitch: -1, tallYaw: 4, branch: 'right' },
  '2': { pos: [38, 3.0, -72], heading: -30, pitch: 4, fov: 40, focus: 75, tallPitch: -1 },
  '3': { pos: [-14, 0.75, -60], heading: 14, pitch: 6, fov: 40, focus: 60, tallPitch: 0 },
  '4': { pos: [-106, 3.0, -2], heading: 84, pitch: 3, fov: 42, focus: 100, tallPitch: -1, branch: 'left' },
  '5': { pos: [-100, 14, -90], heading: 44, pitch: -2, fov: 42, focus: 135, tallPitch: 1 },
});
export const GYEONGHOERU_DEFAULT_VIEW = '2';

export interface GyeonghoeruOptions {
  /** A view key of GYEONGHOERU_VIEWS or a custom view. */
  view?: string | GyeonghoeruView;
  seed?: number;
}

export interface GyeonghoeruCamera {
  eye: V3; fwd: V3; right: V3; up: V3;
  tanX: number; tanY: number;
  viewProj: Float32Array;
}

const dot = (a: V3, b: V3) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];

/**
 * Camera for a view, a panel size and the renderer's pointer offsets (radians).
 * Steering orbits the eye around the focus point by part of the turn, which
 * gives near layers real parallax against the far ones.
 */
export function gyeonghoeruCamera(view: GyeonghoeruView, width: number, height: number,
  yaw = 0, pitch = 0, bob = 0, out?: GyeonghoeruCamera): GyeonghoeruCamera {
  const w = Math.max(1, width), h = Math.max(1, height), aspect = w / h;
  const tall = Math.min(1, Math.max(0, (REF_ASPECT - aspect) / (REF_ASPECT - 351 / 558)));
  const tanY0 = Math.tan(view.fov * DEG / 2), refTanX = tanY0 * REF_ASPECT;
  let tanX = tanY0 * aspect, tanY = tanY0;
  if (tanX < TALL_KEEP * refTanX) { tanX = TALL_KEEP * refTanX; tanY = tanX / aspect; }
  const focus = view.focus ?? 70;
  const h0 = (view.heading + (view.tallYaw ?? 0) * tall) * DEG, p0 = (view.pitch + (view.tallPitch ?? 0) * tall) * DEG;
  const fwd0: V3 = [Math.sin(h0) * Math.cos(p0), Math.sin(p0), Math.cos(h0) * Math.cos(p0)];
  const center: V3 = [view.pos[0] + fwd0[0] * focus, view.pos[1] + fwd0[1] * focus, view.pos[2] + fwd0[2] * focus];
  // orbit by 60% of the turn: the eye swings opposite to the look
  const orbitYaw = h0 + yaw * 0.6, orbitPitch = p0 - pitch * 0.4;
  const back: V3 = [Math.sin(orbitYaw) * Math.cos(orbitPitch), Math.sin(orbitPitch), Math.cos(orbitYaw) * Math.cos(orbitPitch)];
  const eye: V3 = [center[0] - back[0] * focus, Math.max(0.35, center[1] - back[1] * focus + bob), center[2] - back[2] * focus];
  const hd = h0 + yaw, pc = p0 + pitch;
  const fwd: V3 = [Math.sin(hd) * Math.cos(pc), Math.sin(pc), Math.cos(hd) * Math.cos(pc)];
  const right: V3 = [Math.cos(hd), 0, -Math.sin(hd)];
  const up: V3 = [fwd[1] * right[2] - fwd[2] * right[1], fwd[2] * right[0] - fwd[0] * right[2], fwd[0] * right[1] - fwd[1] * right[0]];
  const m = out?.viewProj ?? new Float32Array(16);
  const A = (FAR + NEAR) / (FAR - NEAR), B = -2 * FAR * NEAR / (FAR - NEAR);
  // column-major: rows are right / tanX, up / tanY, depth, forward distance
  for (let c = 0; c < 3; c++) {
    m[c * 4] = right[c]! / tanX;
    m[c * 4 + 1] = up[c]! / tanY;
    m[c * 4 + 2] = A * fwd[c]!;
    m[c * 4 + 3] = fwd[c]!;
  }
  m[12] = -dot(right, eye) / tanX;
  m[13] = -dot(up, eye) / tanY;
  m[14] = -A * dot(fwd, eye) + B;
  m[15] = -dot(fwd, eye);
  const cam = out ?? { eye, fwd, right, up, tanX, tanY, viewProj: m };
  cam.eye = eye; cam.fwd = fwd; cam.right = right; cam.up = up; cam.tanX = tanX; cam.tanY = tanY; cam.viewProj = m;
  return cam;
}

/** Widest horizontal angle (radians, from the view heading) a panel of this size can show at any pointer turn. */
export function gyeonghoeruViewHalfAngle(view: GyeonghoeruView, width: number, height: number) {
  let worst = 0;
  for (const yaw of [-TURN_YAW, TURN_YAW]) for (const pitch of [-TURN_PITCH, TURN_PITCH]) {
    const c = gyeonghoeruCamera(view, width, height, yaw, pitch);
    for (const sx of [-1, 1]) for (const sy of [-1, 1]) {
      const dx = c.fwd[0] + c.right[0] * sx * c.tanX + c.up[0] * sy * c.tanY;
      const dz = c.fwd[2] + c.right[2] * sx * c.tanX + c.up[2] * sy * c.tanY;
      const a = Math.atan2(dx, dz) - view.heading * DEG;
      worst = Math.max(worst, Math.abs(Math.atan2(Math.sin(a), Math.cos(a))));
    }
  }
  return worst + CULL_MARGIN;
}

/** Triangles a view can reach within a half-angle; the apex sits back to cover the eye orbit, sway and riding boughs. */
export function cullGyeonghoeruView(mesh: MeshData, view: GyeonghoeruView, half: number): CulledIndices {
  const h = view.heading * DEG, reach = (view.focus ?? 70) * Math.sin(TURN_YAW * 0.6) + 2;
  const pull = reach / Math.max(Math.sin(half), 0.05);
  return cullToWedge(mesh, [view.pos[0] - Math.sin(h) * pull, 0, view.pos[2] - Math.cos(h) * pull], h, half);
}

function resolveView(view: GyeonghoeruOptions['view']): GyeonghoeruView {
  if (view && typeof view === 'object') return view;
  return GYEONGHOERU_VIEWS[view ?? GYEONGHOERU_DEFAULT_VIEW] ?? GYEONGHOERU_VIEWS[GYEONGHOERU_DEFAULT_VIEW]!;
}

/** The whole scene mesh: architecture, flora with every view kept clear, and the framing branch of each `framed` view. */
export function buildGyeonghoeruMesh(seed = 20261224, views: readonly GyeonghoeruView[] = Object.values(GYEONGHOERU_VIEWS),
  framed: readonly GyeonghoeruView[] = views): MeshData {
  const m = new MeshBuilder();
  buildArchitecture(m);
  buildFlora(m, views.map(v => v.pos), seed);
  const r = rng(seed ^ 0x5eed);
  const v0 = m.vertexCount;
  for (const v of framed) {
    tallBough(m, v, r);
    if (!v.branch) continue;
    const cam = gyeonghoeruCamera(v, 826, 480);
    // enters just outside the top corner and reaches about a third of the way in
    const side = v.branch === 'right' ? 1 : -1, d = 2.6;
    const at = (k: number) => cam.eye[k]! + cam.fwd[k]! * d + cam.right[k]! * side * cam.tanX * d * 1.04 + cam.up[k]! * cam.tanY * d * 1.02;
    const outDir: V3 = [-cam.right[0] * side + cam.fwd[0] * 0.2, 0, -cam.right[2] * side + cam.fwd[2] * 0.2];
    framingBranch(m, [at(0), at(1), at(2)], outDir, r, cam.tanX * d * 0.75);
  }
  // framing boughs ride with the eye's pointer orbit (the vertex shader decodes -1 - sway)
  for (let k = v0; k < m.vertexCount; k++) m.v[k * VERTEX_FLOATS + 13] = -1 - m.v[k * VERTEX_FLOATS + 13]!;
  return m.build();
}

/**
 * A branch of yellow leaves hanging into the top corner of the tallest panels only: it is placed in
 * the tall frame's top band and then lifted until it sits above the wide frame's top edge (with
 * room for the pointer pitch), so wide panels never see it.
 */
function tallBough(m: MeshBuilder, v: GyeonghoeruView, r: () => number) {
  const tc = gyeonghoeruCamera(v, 351, 558), cw = gyeonghoeruCamera(v, 826, 480);
  const side = (v.tallBranch ?? (v.branch === 'left' ? 'right' : 'left')) === 'right' ? 1 : -1, d = 3.2;
  const eye = tc.eye;
  const at = (k: number) => eye[k]! + tc.fwd[k]! * d + tc.right[k]! * side * tc.tanX * d * 1.04 + tc.up[k]! * tc.tanY * d * 0.97;
  const outDir: V3 = [-tc.right[0] * side + tc.fwd[0] * 0.2, 0, -tc.right[2] * side + tc.fwd[2] * 0.2];
  const start = m.vertexCount;
  framingBranch(m, [at(0), at(1), at(2)], outDir, r, tc.tanX * d * 1.15);
  // a second, higher spray from the same corner, reaching more steeply down, fills the corner out
  const at2 = (k: number) => at(k) + tc.up[k]! * tc.tanY * d * 0.1 - tc.fwd[k]! * 0.4;
  const outDir2: V3 = [outDir[0] * 0.8 + tc.fwd[0] * 0.3, 0, outDir[2] * 0.8 + tc.fwd[2] * 0.3];
  framingBranch(m, [at2(0), at2(1), at2(2)], outDir2, r, tc.tanX * d * 0.8);
  let lift = 0;
  const ceil = cw.tanY + 0.06;
  for (let k = start; k < m.vertexCount; k++) {
    const o = k * VERTEX_FLOATS;
    const q: V3 = [m.v[o]! - cw.eye[0], m.v[o + 1]! - cw.eye[1], m.v[o + 2]! - cw.eye[2]];
    const depth = dot(q, cw.fwd), height = dot(q, cw.up);
    lift = Math.max(lift, (ceil * depth - height) / Math.max(0.2, 1 - ceil * dot(cw.up, cw.fwd)));
  }
  if (lift <= 0) return;
  for (let k = start; k < m.vertexCount; k++) {
    const o = k * VERTEX_FLOATS;
    m.v[o] = m.v[o]! + cw.up[0] * lift; m.v[o + 1] = m.v[o + 1]! + cw.up[1] * lift; m.v[o + 2] = m.v[o + 2]! + cw.up[2] * lift;
  }
}

// ---- GL resources -----------------------------------------------------------

function compile(gl: WebGL2RenderingContext, type: number, source: string) {
  const shader = gl.createShader(type);
  if (!shader) throw new Error('Gyeonghoeru shader allocation failed');
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const log = gl.getShaderInfoLog(shader);
    gl.deleteShader(shader);
    throw new Error(log || 'Gyeonghoeru shader compilation failed');
  }
  return shader;
}

interface Program {
  p: WebGLProgram;
  u: (name: string) => WebGLUniformLocation | null;
  weather: (e: SkyEnvironmentFrame) => void;
}

function createKit(gl: WebGL2RenderingContext) {
  const programs: WebGLProgram[] = [], buffers: WebGLBuffer[] = [], arrays: WebGLVertexArrayObject[] = [];
  const textures: WebGLTexture[] = [], renderbuffers: WebGLRenderbuffer[] = [], framebuffers: WebGLFramebuffer[] = [];
  function program(vertex: string, fragment: string): Program {
    const p = gl.createProgram();
    if (!p) throw new Error('Gyeonghoeru program allocation failed');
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
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p) || 'Gyeonghoeru program link failed');
    const cache = new Map<string, WebGLUniformLocation | null>();
    const u = (name: string) => {
      if (!cache.has(name)) cache.set(name, gl.getUniformLocation(p, name));
      return cache.get(name)!;
    };
    return { p, u, weather: stageWeatherBinder(gl, p) };
  }
  function buffer(target: number, data: ArrayBufferView) {
    const b = gl.createBuffer();
    if (!b) throw new Error('Gyeonghoeru buffer allocation failed');
    buffers.push(b);
    gl.bindBuffer(target, b);
    gl.bufferData(target, data, gl.STATIC_DRAW);
    return b;
  }
  function vao() {
    const a = gl.createVertexArray();
    if (!a) throw new Error('Gyeonghoeru vertex array allocation failed');
    arrays.push(a);
    gl.bindVertexArray(a);
    return a;
  }
  function texture() {
    const t = gl.createTexture();
    if (!t) throw new Error('Gyeonghoeru texture allocation failed');
    textures.push(t);
    return t;
  }
  function renderbuffer() {
    const r = gl.createRenderbuffer();
    if (!r) throw new Error('Gyeonghoeru renderbuffer allocation failed');
    renderbuffers.push(r);
    return r;
  }
  function framebuffer() {
    const f = gl.createFramebuffer();
    if (!f) throw new Error('Gyeonghoeru framebuffer allocation failed');
    framebuffers.push(f);
    return f;
  }
  function forget() {
    programs.length = buffers.length = arrays.length = 0;
    textures.length = renderbuffers.length = framebuffers.length = 0;
  }
  function dispose() {
    gl.useProgram(null);
    gl.bindVertexArray(null);
    for (const a of arrays) gl.deleteVertexArray(a);
    for (const b of buffers) gl.deleteBuffer(b);
    for (const p of programs) gl.deleteProgram(p);
    for (const t of textures) gl.deleteTexture(t);
    for (const r of renderbuffers) gl.deleteRenderbuffer(r);
    for (const f of framebuffers) gl.deleteFramebuffer(f);
    forget();
  }
  const counts = () => ({ programs: programs.length, buffers: buffers.length, arrays: arrays.length,
    textures: textures.length, renderbuffers: renderbuffers.length, framebuffers: framebuffers.length });
  return { program, buffer, vao, texture, renderbuffer, framebuffer, forget, dispose, counts };
}

interface Resources {
  kit: ReturnType<typeof createKit>;
  solid: Program; leaf: Program; water: Program; sky: Program; precip: Program;
  sceneVao: WebGLVertexArrayObject; waterVao: WebGLVertexArrayObject; skyVao: WebGLVertexArrayObject; emptyVao: WebGLVertexArrayObject;
  solidCount: number; leafCount: number; triangles: number;
  refl: {
    tex: WebGLTexture; depth: WebGLRenderbuffer; fbo: WebGLFramebuffer; w: number; h: number;
    /** Multisampled colour and depth resolved into tex by a blit while samples > 0. */
    msFbo: WebGLFramebuffer; msColor: WebGLRenderbuffer; msDepth: WebGLRenderbuffer; samples: number;
  };
}

const REFL_UNIT = 11;

function buildResources(gl: WebGL2RenderingContext, mesh: MeshData): Resources {
  const kit = createKit(gl);
  try {
    const solid = kit.program(S.SCENE_VERT, S.SOLID_FRAG);
    const leaf = kit.program(S.SCENE_VERT, S.LEAF_FRAG);
    const water = kit.program(SW.WATER_VERT, SW.WATER_FRAG);
    const sky = kit.program(SF.SKY_VERT, SF.SKY_FRAG);
    const precip = kit.program(SW.PRECIP_VERT, SW.PRECIP_FRAG);
    const sceneVao = kit.vao();
    kit.buffer(gl.ARRAY_BUFFER, mesh.verts);
    const stride = 14 * 4;
    const attrib = (index: number, size: number, offset: number) => {
      gl.enableVertexAttribArray(index);
      gl.vertexAttribPointer(index, size, gl.FLOAT, false, stride, offset);
    };
    attrib(0, 3, 0); attrib(1, 3, 12); attrib(2, 4, 24); attrib(3, 4, 40);
    kit.buffer(gl.ELEMENT_ARRAY_BUFFER, mesh.idx);
    const p = SITE.pond, pad = 1.5;
    const waterVao = kit.vao();
    kit.buffer(gl.ARRAY_BUFFER, new Float32Array([
      p.x0 - pad, p.z0 - pad, p.x1 + pad, p.z0 - pad, p.x1 + pad, p.z1 + pad,
      p.x0 - pad, p.z0 - pad, p.x1 + pad, p.z1 + pad, p.x0 - pad, p.z1 + pad,
    ]));
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 8, 0);
    const skyVao = kit.vao();
    kit.buffer(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]));
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 8, 0);
    const emptyVao = kit.vao();
    gl.bindVertexArray(null);
    const refl = { tex: kit.texture(), depth: kit.renderbuffer(), fbo: kit.framebuffer(), w: 0, h: 0,
      msFbo: kit.framebuffer(), msColor: kit.renderbuffer(), msDepth: kit.renderbuffer(), samples: -1 };
    return { kit, solid, leaf, water, sky, precip, sceneVao, waterVao, skyVao, emptyVao,
      solidCount: mesh.solidCount, leafCount: mesh.leafCount, triangles: mesh.triangles, refl };
  } catch (error) {
    kit.dispose();
    throw error;
  }
}

function ensureReflection(gl: WebGL2RenderingContext, refl: Resources['refl'], w: number, h: number, want: number) {
  const max = want > 0 ? Number(gl.getParameter(gl.MAX_SAMPLES)) || 0 : 0;
  const samples = Math.max(0, Math.min(want, max));
  if (refl.w === w && refl.h === h && refl.samples === samples) return;
  refl.w = w; refl.h = h; refl.samples = samples;
  if (samples > 0) {
    gl.bindRenderbuffer(gl.RENDERBUFFER, refl.msColor);
    gl.renderbufferStorageMultisample(gl.RENDERBUFFER, samples, gl.RGBA8, w, h);
    gl.bindRenderbuffer(gl.RENDERBUFFER, refl.msDepth);
    gl.renderbufferStorageMultisample(gl.RENDERBUFFER, samples, gl.DEPTH_COMPONENT24, w, h);
    gl.bindRenderbuffer(gl.RENDERBUFFER, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, refl.msFbo);
    gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.RENDERBUFFER, refl.msColor);
    gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, refl.msDepth);
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
  }
  const active = gl.getParameter(gl.ACTIVE_TEXTURE) as number;
  gl.activeTexture(gl.TEXTURE0 + REFL_UNIT);
  gl.bindTexture(gl.TEXTURE_2D, refl.tex);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, w, h, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
  gl.bindTexture(gl.TEXTURE_2D, null);
  gl.activeTexture(active);
  gl.bindRenderbuffer(gl.RENDERBUFFER, refl.depth);
  gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT24, w, h);
  gl.bindRenderbuffer(gl.RENDERBUFFER, null);
  gl.bindFramebuffer(gl.FRAMEBUFFER, refl.fbo);
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, refl.tex, 0);
  gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, refl.depth);
  gl.bindFramebuffer(gl.FRAMEBUFFER, null);
}

/** Turns a stage-frame direction into the scene frame (the inverse of the shaders' toWorld). */
export function stageToScene(d: readonly number[], yawDeg = GYEONGHOERU_SCENE_YAW_DEG): V3 {
  const c = Math.cos(yawDeg * DEG), s = Math.sin(yawDeg * DEG);
  return [d[0]! * c - d[2]! * s, d[1]!, d[0]! * s + d[2]! * c];
}

// ---- adapter ----------------------------------------------------------------

export function createGyeonghoeruGround(gl: WebGL2RenderingContext, options: GyeonghoeruOptions = {}): GroundAdapter {
  let context = gl;
  const view = resolveView(options.view);
  const mesh = buildGyeonghoeruMesh(options.seed, Object.values(GYEONGHOERU_VIEWS).concat(Object.values(GYEONGHOERU_VIEWS).includes(view) ? [] : [view]), [view]);
  let res: Resources | null = buildResources(context, mesh);
  let quality: QualityId = 'balanced';
  let disposed = false, lost = false;
  let width = 1, height = 1, elapsed = 0;
  const idle: GroundRenderStats = { drawCalls: 0, grassInstances: 0 };
  let cam: GyeonghoeruCamera | undefined;
  // the scene index buffer holds only what the view can reach at the current panel shape
  let cullHalf = Math.PI, cullKey = '';
  function ensureCull(r: Resources, w: number, h: number) {
    const key = w + 'x' + h;
    if (key === cullKey) return;
    cullKey = key;
    const need = gyeonghoeruViewHalfAngle(view, w, h);
    if (need <= cullHalf && need > cullHalf - 2 * CULL_HEADROOM) return;
    cullHalf = need + CULL_HEADROOM;
    const c = cullGyeonghoeruView(mesh, view, cullHalf);
    context.bindVertexArray(r.sceneVao);
    context.bufferData(context.ELEMENT_ARRAY_BUFFER, c.idx, context.STATIC_DRAW);
    context.bindVertexArray(null);
    r.solidCount = c.solidCount;
    r.leafCount = c.leafCount;
  }
  const rot = [Math.cos(GYEONGHOERU_SCENE_YAW_DEG * DEG), Math.sin(GYEONGHOERU_SCENE_YAW_DEG * DEG)] as const;

  function getCameraDefaults(): GroundCameraDefaults {
    // The renderer adds its pointer yaw/pitch and the eye bob to these zeros; renderFrame reads them back as offsets.
    return { eye: [0, 0, 0], yaw: 0, pitch: 0, fovYDeg: view.fov };
  }

  function bindCommon(prog: Program, skyBase: SkyBaseGroundView, env: SkyEnvironmentFrame, tp: Frame['tp'],
    c: GyeonghoeruCamera, mirror: boolean, w: number, h: number, time: number, again = false) {
    const g = context, u = prog.u;
    if (again) {
      // second pass of a program this frame: its uniforms and the sky's units still hold
      g.useProgram(prog.p);
      passUniforms(prog, c, mirror, w, h);
      return;
    }
    skyBase.bindSamplers(g, prog.p, 0);
    prog.weather(env);
    // uSunDir / uMoonDir stay in the baked-sky frame (set by bindSamplers); only the key light turns into the scene
    const key = stageToScene(tp.keyDir);
    g.uniform1f(u('uDpr'), 1);
    g.uniform1f(u('uTime'), time);
    g.uniform3f(u('uKeyDir'), key[0], key[1], key[2]);
    g.uniform3f(u('uKeyCol'), tp.keyCol[0]!, tp.keyCol[1]!, tp.keyCol[2]!);
    g.uniform3f(u('uSunCol'), tp.sunCol[0]!, tp.sunCol[1]!, tp.sunCol[2]!);
    g.uniform3f(u('uMoonCol'), tp.moonCol[0]!, tp.moonCol[1]!, tp.moonCol[2]!);
    g.uniform3f(u('uZen'), tp.zen[0]!, tp.zen[1]!, tp.zen[2]!);
    g.uniform3f(u('uHor'), tp.hor[0]!, tp.hor[1]!, tp.hor[2]!);
    g.uniform3f(u('uGlow'), tp.glow[0]!, tp.glow[1]!, tp.glow[2]!);
    g.uniform3f(u('uAmb'), tp.amb[0]!, tp.amb[1]!, tp.amb[2]!);
    g.uniform4f(u('uMisc'), tp.stars, tp.night, 12, tp.mist);
    g.uniformMatrix4fv(u('uViewProj'), false, c.viewProj);
    passUniforms(prog, c, mirror, w, h);
    const e = c.eye;
    g.uniform3f(u('uEyeShift'), (e[0] - view.pos[0]) * 0.92, (e[1] - view.pos[1]) * 0.92, (e[2] - view.pos[2]) * 0.92);
    g.uniform2f(u('uRot'), rot[0], rot[1]);
    const wind = stageToScene([env.windVec[0], 0, env.windVec[1]]);
    g.uniform2f(u('uWind'), wind[0], wind[2]);
    g.uniform1i(u('uRefl'), REFL_UNIT);
    g.uniform3f(u('uCamF'), c.fwd[0], c.fwd[1], c.fwd[2]);
    g.uniform3f(u('uCamR'), c.right[0], c.right[1], c.right[2]);
    g.uniform3f(u('uCamU'), c.up[0], c.up[1], c.up[2]);
    g.uniform2f(u('uCamTan'), c.tanX, c.tanY);
  }

  /** The uniforms that differ between the reflection and the screen pass. */
  function passUniforms(prog: Program, c: GyeonghoeruCamera, mirror: boolean, w: number, h: number) {
    const g = context, u = prog.u, e = c.eye;
    g.uniform2f(u('uRes'), w, h);
    g.uniform3f(u('uEye'), e[0], mirror ? -e[1] : e[1], e[2]);
    g.uniform1f(u('uMirror'), mirror ? 1 : 0);
    g.uniform4f(u('uFrame'), 2 * c.tanY / h, 1 / GYEONGHOERU_REFLECTION_SCALE[quality], res && res.refl.samples > 0 ? 0 : 1, 0);
  }

  function renderFrame(camera: SkyCameraState, skyBase: SkyBaseGroundView, input?: GroundFrameInput): GroundRenderStats {
    if (disposed || lost || !res || context.isContextLost()) return idle;
    const g = context, r = res;
    const env = skyBase.getEnvironmentFrame();
    const tp = stageLighting(env);
    const w = Math.max(1, Math.floor(input?.width ?? camera.width ?? width)), h = Math.max(1, Math.floor(input?.height ?? camera.height ?? height));
    const reduced = input?.reducedMotion ?? false;
    const time = reduced ? 0 : input?.elapsed ?? elapsed;
    cam = gyeonghoeruCamera(view, w, h, reduced ? 0 : camera.yaw ?? 0, reduced ? 0 : camera.pitch ?? 0, reduced ? 0 : camera.eye?.[1] ?? 0, cam);
    const scale = GYEONGHOERU_REFLECTION_SCALE[quality];
    const rw = Math.max(1, Math.round(w * scale)), rh = Math.max(1, Math.round(h * scale));
    ensureReflection(g, r.refl, rw, rh, GYEONGHOERU_REFLECTION_SAMPLES[quality]);
    ensureCull(r, w, h);

    g.disable(g.BLEND);
    g.disable(g.CULL_FACE);
    g.disable(g.SCISSOR_TEST);
    g.enable(g.DEPTH_TEST);
    g.depthMask(true);
    g.depthFunc(g.LEQUAL);

    // reflection: the scene and the far hills mirrored in the water plane
    g.bindFramebuffer(g.FRAMEBUFFER, r.refl.samples > 0 ? r.refl.msFbo : r.refl.fbo);
    g.viewport(0, 0, rw, rh);
    g.clearColor(0, 0, 0, 1);
    g.clearDepth(1);
    g.clear(g.COLOR_BUFFER_BIT | g.DEPTH_BUFFER_BIT);
    // the reflection binds each program in full; the screen pass reuses those bindings
    const solids = (mirror: boolean, vw: number, vh: number) => {
      g.bindVertexArray(r.sceneVao);
      bindCommon(r.solid, skyBase, env, tp, cam!, mirror, vw, vh, time, !mirror);
      g.drawElements(g.TRIANGLES, r.solidCount, g.UNSIGNED_INT, 0);
    };
    const leaves = (mirror: boolean, vw: number, vh: number) => {
      if (r.leafCount <= 0) return;
      g.bindVertexArray(r.sceneVao);
      bindCommon(r.leaf, skyBase, env, tp, cam!, mirror, vw, vh, time, !mirror);
      if (mirror) {
        const { from, to, t } = input?.seasonPhase ?? { from: env.season, to: env.season, t: 0 };
        g.uniform1f(r.leaf.u('uSpring'), (from === 'spring' ? 1 - t : 0) + (to === 'spring' ? t : 0));
      }
      g.drawElements(g.TRIANGLES, r.leafCount, g.UNSIGNED_INT, r.solidCount * 4);
    };
    const far = (mirror: boolean, vw: number, vh: number) => {
      g.depthMask(false);
      g.bindVertexArray(r.skyVao);
      bindCommon(r.sky, skyBase, env, tp, cam!, mirror, vw, vh, time, !mirror);
      g.drawArrays(g.TRIANGLES, 0, 3);
      g.depthMask(true);
    };
    // architecture and far hills multisample (smooth eaves on the sky); alpha-cut foliage gains nothing from it
    solids(true, rw, rh);
    far(true, rw, rh);
    if (r.refl.samples > 0) {
      g.bindFramebuffer(g.READ_FRAMEBUFFER, r.refl.msFbo);
      g.bindFramebuffer(g.DRAW_FRAMEBUFFER, r.refl.fbo);
      g.blitFramebuffer(0, 0, rw, rh, 0, 0, rw, rh, g.COLOR_BUFFER_BIT, g.NEAREST);
      g.blitFramebuffer(0, 0, rw, rh, 0, 0, rw, rh, g.DEPTH_BUFFER_BIT, g.NEAREST);
      g.bindFramebuffer(g.FRAMEBUFFER, r.refl.fbo);
    }
    leaves(true, rw, rh);
    let drawCalls = r.leafCount > 0 ? 3 : 2;

    // screen
    g.bindFramebuffer(g.FRAMEBUFFER, null);
    g.viewport(0, 0, w, h);
    solids(false, w, h);
    leaves(false, w, h);
    g.bindVertexArray(r.waterVao);
    bindCommon(r.water, skyBase, env, tp, cam, false, w, h, time);
    const active = g.getParameter(g.ACTIVE_TEXTURE) as number;
    g.activeTexture(g.TEXTURE0 + REFL_UNIT);
    g.bindTexture(g.TEXTURE_2D, r.refl.tex);
    g.activeTexture(active);
    g.drawArrays(g.TRIANGLES, 0, 6);
    far(false, w, h);
    drawCalls += r.leafCount > 0 ? 4 : 3;

    if (precipitationActive(env)) {
      g.enable(g.BLEND);
      g.blendFunc(g.SRC_ALPHA, g.ONE_MINUS_SRC_ALPHA);
      g.depthMask(false);
      g.bindVertexArray(r.emptyVao);
      bindCommon(r.precip, skyBase, env, tp, cam, false, w, h, time);
      g.uniform4f(r.precip.u('uPrecip'), env.precipType, env.precipIntensity, time, 0);
      g.drawArraysInstanced(g.TRIANGLES, 0, 6, GYEONGHOERU_PRECIP_COUNT);
      g.disable(g.BLEND);
      g.depthMask(true);
      drawCalls++;
    }
    // leave the reflection texture unbound so the next sampler user cannot feed back into it
    const prev = g.getParameter(g.ACTIVE_TEXTURE) as number;
    g.activeTexture(g.TEXTURE0 + REFL_UNIT);
    g.bindTexture(g.TEXTURE_2D, null);
    g.activeTexture(prev);
    g.bindVertexArray(null);
    g.depthFunc(g.LESS);
    return { drawCalls, grassInstances: 0 };
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    if (!lost && !context.isContextLost()) res?.kit.dispose();
    else res?.kit.forget();
    res = null;
  }

  return {
    id: GYEONGHOERU_GROUND_ID,
    label: '경회루',
    getCameraDefaults,
    setQuality(next: QualityId) { if (next in GYEONGHOERU_REFLECTION_SCALE) quality = next; },
    getGrassCount: () => 0,
    render: (camera, skyBase) => renderFrame(camera, skyBase),
    renderFrame,
    resize(w: number, h: number) { width = w; height = h; },
    update(timeSec: number, _dt: number, _env: EnvironmentState) { elapsed = timeSec; },
    onContextLost() {
      lost = true;
      res?.kit.forget();
      res = null;
    },
    onContextRestored(next: WebGL2RenderingContext) {
      if (disposed) return;
      context = next;
      lost = false;
      res = buildResources(context, mesh);
      cullHalf = Math.PI;
      cullKey = '';
    },
    dispose,
  };
}

/** Triangle count of the default scene, for budgets and tests. */
export function gyeonghoeruTriangleCount(seed?: number) {
  return buildGyeonghoeruMesh(seed).triangles;
}
