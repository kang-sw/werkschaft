import type { CameraSpec, Knots, SlotId } from "./manifest-types.ts";

const DEG = Math.PI / 180;
const finite = (x: number, fallback = 0): number => Number.isFinite(x) ? x : fallback;
const clamp = (x: number, min: number, max: number): number => Math.min(max, Math.max(min, x));

/** Fritsch–Carlson, with arithmetic-mean interior slopes and the radius-3
 * limiter. Slopes are computed once; sample uses no scratch objects. */
export class MonotoneCubic {
  private readonly x: Float64Array;
  private readonly y: Float64Array;
  private readonly slopes: Float64Array;

  constructor(knots: Knots) {
    this.x = new Float64Array(knots.map(k => k[0]));
    this.y = new Float64Array(knots.map(k => k[1]));
    const n = knots.length, d = new Float64Array(n - 1), m = new Float64Array(n);
    for (let i = 0; i < n - 1; i++) d[i] = (this.y[i + 1]! - this.y[i]!) / (this.x[i + 1]! - this.x[i]!);
    m[0] = d[0]!; m[n - 1] = d[n - 2]!;
    for (let i = 1; i < n - 1; i++) m[i] = d[i - 1]! * d[i]! <= 0 ? 0 : (d[i - 1]! + d[i]!) / 2;
    for (let i = 0; i < n - 1; i++) {
      if (d[i] === 0) { m[i] = m[i + 1] = 0; continue; }
      const a = m[i]! / d[i]!, b = m[i + 1]! / d[i]!, s = a * a + b * b;
      if (s > 9) { const t = 3 / Math.sqrt(s); m[i] = t * a * d[i]!; m[i + 1] = t * b * d[i]!; }
    }
    this.slopes = m;
  }

  sample(input: number): number {
    const x = clamp(finite(input), this.x[0]!, this.x[this.x.length - 1]!);
    let i = 0;
    while (i < this.x.length - 2 && x > this.x[i + 1]!) i++;
    const h = this.x[i + 1]! - this.x[i]!, t = (x - this.x[i]!) / h, t2 = t * t, t3 = t2 * t;
    return (2 * t3 - 3 * t2 + 1) * this.y[i]! + (t3 - 2 * t2 + t) * h * this.slopes[i]! +
      (-2 * t3 + 3 * t2) * this.y[i + 1]! + (t3 - t2) * h * this.slopes[i + 1]!;
  }
}

export interface CameraFrame {
  /** Distance above chat bottom, total chat scroll range, and full aperture height. */
  distancePx: number;
  maxScrollPx: number;
  frameHeightPx: number;
  /** Raw inline pixel offset; pinned hosts pass 0. */
  offsetPx: number;
  dtSeconds: number;
  timeSeconds: number;
  /** Full aperture backing dimensions, including rows clipped by the host. */
  width: number;
  height: number;
  /** Normalized bottom-left coordinates, default centre. */
  pointerX?: number;
  pointerY?: number;
  pointerActive?: boolean;
  dragging?: boolean;
  reducedMotion?: boolean;
  /** Stage window vector. z is always cleared before exposing it to a pack. */
  win?: ArrayLike<number>;
}

export interface CameraUniforms {
  readonly uScroll: Float32Array;
  uAltitude: number;
  uAltitudeVel: number;
  readonly uCamPos: Float32Array;
  readonly uCamForward: Float32Array;
  uCamYaw: number;
  uCamPitch: number;
  uFovY: number;
  readonly uViewProj: Float32Array;
  readonly uInvViewProj: Float32Array;
  readonly uWin: Float32Array;
  readonly uPointer: Float32Array;
}

export interface CameraSnapshot {
  primed: boolean;
  screens: number;
  altitude: number;
  scrollVelocity: number;
  altitudeVelocity: number;
  pointerYaw: number;
  pointerPitch: number;
}

/** Pack camera convention: metres, +Y up, yaw 0 faces -Z, +yaw right,
 * +pitch up; angles are radians. Both slots use vertical FOV 50 degrees unless
 * gallery overrides it, full aperture width/height (never clipped row height),
 * near .35m / far 20000m, WebGL [-1,1] depth, column-major matrices.
 * Stage eye = [0, altitude, 0]; gallery's omitted eye is [0,0,0].
 * Pitch/FOV/tilt specific to a scene's lens remain in that scene's GLSL.
 * Every returned object and Float32Array is reused until this instance dies.
 */
export class PackCamera {
  readonly uniforms: CameraUniforms = {
    uScroll: new Float32Array(4), uAltitude: 0, uAltitudeVel: 0,
    uCamPos: new Float32Array(3), uCamForward: new Float32Array([0, 0, -1]),
    uCamYaw: 0, uCamPitch: 0, uFovY: 50 * DEG,
    uViewProj: new Float32Array(16), uInvViewProj: new Float32Array(16),
    uWin: new Float32Array(4), uPointer: new Float32Array([0.5, 0.5, 0, 0]),
  };
  private readonly slot: SlotId;
  private readonly spec: CameraSpec;
  private readonly altitudeCurve: MonotoneCubic | null;
  private readonly pitchCurve: MonotoneCubic | null;
  private readonly view = new Float32Array(16);
  private readonly projection = new Float32Array(16);
  private readonly world = new Float32Array(16);
  private readonly inverseProjection = new Float32Array(16);
  private primed = false;
  private screens = 0;
  private altitude = 0;
  private scrollVelocity = 0;
  private altitudeVelocity = 0;
  private pointerYaw = 0;
  private pointerPitch = 0;
  private sourceOverride: number | null = null;

  constructor(slot: SlotId, spec: CameraSpec = {}) {
    this.slot = slot; this.spec = spec;
    this.altitudeCurve = spec.companionStage ? new MonotoneCubic(spec.companionStage.altitudeKnots) : null;
    this.pitchCurve = spec.companionStage?.pitchKnots ? new MonotoneCubic(spec.companionStage.pitchKnots) : null;
  }

  update(frame: CameraFrame): CameraUniforms {
    const u = this.uniforms, dt = Math.max(0, finite(frame.dtSeconds));
    const distance = finite(frame.distancePx), maxScroll = finite(frame.maxScrollPx);
    const progress = maxScroll > 0 ? clamp(distance / maxScroll, 0, 1) : 0;
    const screens = frame.frameHeightPx > 0 ? distance / frame.frameHeightPx : 0;
    const stage = this.spec.companionStage, gallery = this.spec.gallery;
    const input = clamp(this.sourceOverride ?? (stage?.source === "progress" ? progress : screens), 0, stage?.clampMax ?? 1);
    const altitude = this.slot === "companionStage" ? this.altitudeCurve?.sample(input) ?? 0 : 0;
    if (this.primed && dt > 0) {
      const blend = -Math.expm1(-dt / 0.08);
      this.scrollVelocity += ((screens - this.screens) / dt - this.scrollVelocity) * blend;
      this.altitudeVelocity += ((altitude - this.altitude) / dt - this.altitudeVelocity) * blend;
    }
    this.screens = screens; this.altitude = altitude; this.primed = true;
    u.uScroll[0] = progress; u.uScroll[1] = screens;
    u.uScroll[2] = this.scrollVelocity; u.uScroll[3] = finite(frame.offsetPx);
    u.uAltitude = altitude; u.uAltitudeVel = this.altitudeVelocity;

    const px = clamp(finite(frame.pointerX ?? 0.5, 0.5), 0, 1);
    const py = clamp(finite(frame.pointerY ?? 0.5, 0.5), 0, 1);
    const active = !!frame.pointerActive && !frame.dragging && !frame.reducedMotion;
    const nx = active ? px * 2 - 1 : 0, ny = active ? py * 2 - 1 : 0;
    const yawAmplitude = this.slot === "companionStage" ? stage?.pointerYawDeg ?? 0 : gallery?.pointerYawDeg ?? 3;
    const pitchAmplitude = this.slot === "gallery" ? gallery?.pointerPitchDeg ?? 1.8 : 0;
    const blend = -Math.expm1(-5 * dt);
    this.pointerYaw += (nx * yawAmplitude * DEG - this.pointerYaw) * blend;
    this.pointerPitch += (ny * pitchAmplitude * DEG - this.pointerPitch) * blend;
    if (frame.reducedMotion) this.pointerYaw = this.pointerPitch = 0;
    u.uPointer[0] = px; u.uPointer[1] = py;
    u.uPointer[2] = Number(!!frame.pointerActive); u.uPointer[3] = Number(!!frame.dragging);

    if (this.slot === "companionStage") {
      u.uCamPos[0] = 0; u.uCamPos[1] = altitude; u.uCamPos[2] = 0;
      u.uCamYaw = this.pointerYaw;
      u.uCamPitch = (this.pitchCurve?.sample(input) ?? 0) * DEG;
      u.uFovY = 50 * DEG;
    } else {
      const eye = gallery?.eye;
      const bob = frame.reducedMotion || frame.dragging ? 0 :
        Math.sin(finite(frame.timeSeconds) * 0.42) * (gallery?.idleBobMeters ?? 0.025);
      u.uCamPos[0] = eye?.[0] ?? 0; u.uCamPos[1] = (eye?.[1] ?? 0) + bob; u.uCamPos[2] = eye?.[2] ?? 0;
      u.uCamYaw = (gallery?.yawDeg ?? 0) * DEG + this.pointerYaw;
      u.uCamPitch = (gallery?.pitchDeg ?? 0) * DEG + this.pointerPitch;
      u.uFovY = (gallery?.fovYDeg ?? 50) * DEG;
    }
    u.uWin[0] = frame.win?.[0] ?? 0; u.uWin[1] = frame.win?.[1] ?? 0;
    u.uWin[2] = 0; u.uWin[3] = frame.win?.[3] ?? 0;
    this.matrices(Math.max(1, finite(frame.width, 1)) / Math.max(1, finite(frame.height, 1)));
    return u;
  }

  private matrices(aspect: number): void {
    const u = this.uniforms, sy = Math.sin(u.uCamYaw), cy = Math.cos(u.uCamYaw);
    const sp = Math.sin(u.uCamPitch), cp = Math.cos(u.uCamPitch);
    const fx = sy * cp, fy = sp, fz = -cy * cp;
    // Analytic yaw/pitch basis stays nonsingular even at a vertical pitch.
    const rx = cy, rz = sy, ux = -sy * sp, uy = cp, uz = cy * sp;
    const x = u.uCamPos[0]!, y = u.uCamPos[1]!, z = u.uCamPos[2]!;
    u.uCamForward[0] = fx; u.uCamForward[1] = fy; u.uCamForward[2] = fz;
    const v = this.view, w = this.world;
    v[0] = rx; v[4] = 0; v[8] = rz; v[12] = -(rx * x + rz * z);
    v[1] = ux; v[5] = uy; v[9] = uz; v[13] = -(ux * x + uy * y + uz * z);
    v[2] = -fx; v[6] = -fy; v[10] = -fz; v[14] = fx * x + fy * y + fz * z;
    v[3] = v[7] = v[11] = 0; v[15] = 1;
    w[0] = rx; w[1] = 0; w[2] = rz; w[3] = 0;
    w[4] = ux; w[5] = uy; w[6] = uz; w[7] = 0;
    w[8] = -fx; w[9] = -fy; w[10] = -fz; w[11] = 0;
    w[12] = x; w[13] = y; w[14] = z; w[15] = 1;
    const p = this.projection, inv = this.inverseProjection;
    const f = 1 / Math.tan(u.uFovY / 2), near = 0.35, far = 20000;
    const c = (far + near) / (near - far), d = 2 * far * near / (near - far);
    p.fill(0); p[0] = f / aspect; p[5] = f; p[10] = c; p[11] = -1; p[14] = d;
    inv.fill(0); inv[0] = aspect / f; inv[5] = 1 / f; inv[11] = 1 / d; inv[14] = -1; inv[15] = c / d;
    multiply(u.uViewProj, p, v);
    multiply(u.uInvViewProj, w, inv);
  }

  snapshot(): CameraSnapshot {
    return { primed: this.primed, screens: this.screens, altitude: this.altitude,
      scrollVelocity: this.scrollVelocity, altitudeVelocity: this.altitudeVelocity,
      pointerYaw: this.pointerYaw, pointerPitch: this.pointerPitch };
  }

  /** Capture altitude without replacing the live host's scroll ABI. */
  setSourceOverride(source: number | null): void {
    const next = source === null ? null : finite(source);
    if (next === this.sourceOverride) return;
    this.sourceOverride = next;
    this.primed = false;
    this.scrollVelocity = this.altitudeVelocity = 0;
  }

  restore(state: CameraSnapshot): void {
    this.primed = state.primed; this.screens = state.screens; this.altitude = state.altitude;
    this.scrollVelocity = state.scrollVelocity; this.altitudeVelocity = state.altitudeVelocity;
    this.pointerYaw = state.pointerYaw; this.pointerPitch = state.pointerPitch;
  }
}

function multiply(out: Float32Array, a: Float32Array, b: Float32Array): void {
  for (let col = 0; col < 4; col++) {
    const c = col * 4, b0 = b[c]!, b1 = b[c + 1]!, b2 = b[c + 2]!, b3 = b[c + 3]!;
    out[c] = a[0]! * b0 + a[4]! * b1 + a[8]! * b2 + a[12]! * b3;
    out[c + 1] = a[1]! * b0 + a[5]! * b1 + a[9]! * b2 + a[13]! * b3;
    out[c + 2] = a[2]! * b0 + a[6]! * b1 + a[10]! * b2 + a[14]! * b3;
    out[c + 3] = a[3]! * b0 + a[7]! * b1 + a[11]! * b2 + a[15]! * b3;
  }
}
