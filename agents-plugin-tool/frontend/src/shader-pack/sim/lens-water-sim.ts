/** Fixed-step lens physics in pane-height glass coordinates (+y up). */
export interface LensWaterSnapshot {
  arrays: Float32Array[];
  state: Uint8Array;
  moving: Uint8Array;
  segments: Float32Array;
  wet: Float32Array;
  scalar: { t: number; acc: number; aspect: number; seed: number; live: boolean;
    segCount: number; lastSeg: number; alive: number; ww: number; wh: number; key: string };
  rng: number;
}
export const SIM_STEP = 0.016;   // s, fixed physics step (pose replays use the same)
export const KS = 1.4;           // kernel support / visible radius
export const ISO = (() => { const d = 1 / KS; return (1 - d) ** 3 * (1 + 3 * d); })();
export const R_NORM = 0.04;      // thickness-weight normaliser shared with the shaders
export const FILM_END = 0.7;     // s, the draining sheet has fully dewetted
export const TRAIL_T = 3.2;      // s, one wiped-track stamp dries out
export const HAZE_T = 3.4;       // s, damp-glass soft focus is gone
export const DRY_T = [3.0, 4.6] as const; // s, the whole pane dries (trails fade globally)
export const TIME_NORM = 10;     // s, trail stamp time encoding range
export const MAX_DROPS = 340;
export const MAX_KERNELS = MAX_DROPS * 6;
export const MAX_SEGS = 40000;
const HARD_END = 7.0;            // s, safety: nothing outlives this

const GRAV = 0.95;               // G/s^2, effective gravity along the glass
const PIN = 1.2e-4 * GRAV;       // static pinning: critical radius ~0.011 G
const KINETIC = 0.58;            // kinetic / static pinning ratio (stick-slip)
const VISC = 0.032;              // viscous drag: a = -VISC * v / r
const LATERAL = 0.022;           // -grad(friction) steering strength
const EVAP = 0.003;              // G/s, dr/dt = -EVAP * (0.2 + (t / 3)^4): slow, then the pane dries
const WET_CELL = 0.012;

const ss = (a: number, b: number, x: number) => { const t = Math.min(1, Math.max(0, (x - a) / (b - a))); return t * t * (3 - 2 * t); };

function mulberry32(a: number) {
  const rng = { state: a, next: () => {
    a = rng.state;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    rng.state = a;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  } };
  return rng;
}

// Glass micro-roughness: smooth multi-frequency value noise (C1 quintic fade).
function makeFriction(seed: () => number) {
  const h = (ix: number, iy: number, o: number) => {
    let n = Math.imul(ix + o * 131, 374761393) ^ Math.imul(iy - o * 71, 668265263) ^ Math.imul(seed(), 2246822519);
    n = Math.imul(n ^ (n >>> 13), 1274126177);
    return ((n ^ (n >>> 16)) >>> 0) / 4294967296;
  };
  const fade = (t: number) => t * t * t * (t * (t * 6 - 15) + 10);
  const vn = (x: number, y: number, o: number) => {
    const ix = Math.floor(x), iy = Math.floor(y), fx = fade(x - ix), fy = fade(y - iy);
    const a = h(ix, iy, o), b = h(ix + 1, iy, o), c = h(ix, iy + 1, o), d = h(ix + 1, iy + 1, o);
    return a + (b - a) * fx + (c - a) * fy + (a - b - c + d) * fx * fy;
  };
  // Mean 1, range ~[0.45, 1.55]: streaky (stretched along y) grime + fine pits.
  return (x: number, y: number) => 0.45 + 1.1 * (0.55 * vn(x * 7, y * 4.5, 1) + 0.3 * vn(x * 19, y * 15, 2) + 0.15 * vn(x * 53, y * 47, 3));
}

export function createLensWaterSim() {
  const N = MAX_DROPS;
  const x = new Float32Array(N), y = new Float32Array(N), vx = new Float32Array(N), vy = new Float32Array(N);
  const r = new Float32Array(N), wob = new Float32Array(N), ph = new Float32Array(N), shed = new Float32Array(N);
  const sx = new Float32Array(N), sy = new Float32Array(N), sh = new Float32Array(N);
  const state = new Uint8Array(N);   // 0 free, 1 waiting for the waterline, 2 on the glass
  const moving = new Uint8Array(N);
  const segs = new Float32Array(MAX_SEGS * 8);
  const S = { t: 0, acc: 0, aspect: 1.6, seed: 0, live: false, segCount: 0, lastSeg: -1e9, alive: 0, rng: Math.random, friction: (_x: number, _y: number) => 1, wet: new Float32Array(0), ww: 0, wh: 0, key: "" };
  const rng = mulberry32(0);
  S.rng = rng.next;
  S.friction = makeFriction(() => S.seed | 0);
  // Fixed hash buckets preserve ascending insertion order without per-step lists.
  const used = new Uint8Array(1024), keys = new Float64Array(1024);
  const heads = new Int32Array(1024), tails = new Int32Array(1024), next = new Int32Array(N);
  function bucketSlot(key: number): number {
    let slot = Math.imul(key | 0, 2654435761) >>> 22;
    while (used[slot] && keys[slot] !== key) slot = (slot + 1) & 1023;
    return slot;
  }
  let spareWet: Float32Array<ArrayBuffer> = new Float32Array(0);
  function prepare(aspect: number): void {
    const size = (Math.ceil(Math.max(0.2, aspect) / WET_CELL) + 1) * (Math.ceil(1 / WET_CELL) + 1);
    if (S.wet.length !== size && spareWet.length !== size) spareWet = new Float32Array(size);
  }

  function alloc() { for (let i = 0; i < N; i++) if (state[i]! === 0) return i; return -1; }
  function add(px: number, py: number, pr: number, st: number) {
    const i = alloc();
    if (i < 0) return -1;
    x[i] = px; y[i] = py; vx[i] = vy[i] = 0; r[i] = pr; wob[i] = 0; ph[i] = S.rng() * 6.283; shed[i] = 0; sh[i] = S.rng();
    sx[i] = px; sy[i] = py; state[i] = st; moving[i] = 0;
    return i;
  }
  function seg(x0: number, y0: number, x1: number, y1: number, rad: number) {
    if (S.segCount >= MAX_SEGS) return;
    const o = S.segCount++ * 8;
    segs[o] = x0; segs[o + 1] = y0; segs[o + 2] = x1; segs[o + 3] = y1;
    segs[o + 4] = rad * 1.05; segs[o + 5] = rad * 0.42; segs[o + 6] = (S.t + 0.05) / TIME_NORM; segs[o + 7] = 0.9 / TIME_NORM;
    S.lastSeg = S.t;
  }
  function flushSeg(i: number) {
    const d = Math.hypot(x[i]! - sx[i]!, y[i]! - sy[i]!);
    if (d > 1e-4) seg(sx[i]!, sy[i]!, x[i]!, y[i]!, r[i]!);
    sx[i] = x[i]!; sy[i] = y[i]!;
  }
  function kill(i: number) { if (moving[i]!) flushSeg(i); state[i] = 0; moving[i] = 0; }

  function clear() {
    state.fill(0); moving.fill(0);
    S.live = false; S.t = 0; S.acc = 0; S.segCount = 0; S.lastSeg = -1e9; S.alive = 0; S.key = "";
  }

  // Power-law sizes, n(r) ~ r^-2: a few heavy runners, many pinned beads.
  function reset(seed: number, aspect: number, amp = 1) {
    clear();
    S.seed = Math.floor((Number(seed) || 0) * 4294967296) >>> 0;
    rng.state = S.seed ^ 0x9e3779b9;
    S.aspect = Math.max(0.2, aspect);
    S.ww = Math.ceil(S.aspect / WET_CELL) + 1; S.wh = Math.ceil(1 / WET_CELL) + 1;
    if (S.wet.length !== S.ww * S.wh) {
      const old = S.wet;
      S.wet = spareWet.length === S.ww * S.wh ? spareWet : new Float32Array(S.ww * S.wh);
      spareWet = old;
    }
    S.wet.fill(-1e9);
    S.live = true;
    const count = Math.round(Math.min(200, Math.max(44, 98 * S.aspect)) * (0.7 + 0.3 * Math.min(1, amp)));
    const rMin = 0.0028, rMax = 0.031, a = 1 / rMin, b = 1 / rMax;
    for (let k = 0; k < count; k++) {
      const u = S.rng();
      const pr = 1 / (a - u * (a - b));
      // Micro-beads crowd the pane edges; heavier water sits low (it drained).
      let px = S.rng() * S.aspect, py = 0.03 + 0.99 * S.rng();
      if (pr < 0.0045 && S.rng() < 0.35) px = S.rng() < 0.5 ? S.rng() * 0.12 : S.aspect - S.rng() * 0.12;
      if (pr > 0.014) py = 0.25 + 0.8 * Math.sqrt(S.rng());
      add(px, py, pr, 1);
    }
  }

  const wetIdx = (px: number, py: number) => {
    const cx = Math.floor(px / WET_CELL), cy = Math.floor(py / WET_CELL);
    return cx < 0 || cy < 0 || cx >= S.ww || cy >= S.wh ? -1 : cy * S.ww + cx;
  };
  // Approximate sheet front (the shader adds the finger lobes on top).
  const filmFront = (t: number) => 1.06 - Math.pow(t, 1.2) * 1.3;

  function substep(lineY: number) {
    const h = SIM_STEP;
    S.t += h;
    const t = S.t, A = S.aspect, fr = S.friction;
    let alive = 0;
    for (let i = 0; i < N; i++) {
      if (state[i]! === 1) {
        if (y[i]! < lineY + 0.025) continue;   // still under the waterline
        state[i] = 2; sx[i] = x[i]!; sy[i] = y[i]!;
      }
      if (state[i]! !== 2) continue;
      // Evaporation: dr/dt const => relative loss ~ 1/r (tiny beads go first).
      r[i]! -= EVAP * (0.2 + (t / 3) ** 4) * h;
      if (r[i]! < 0.0016 || y[i]! < lineY - 0.04 || t > HARD_END) { kill(i); continue; }
      const ri = r[i]!, ri2 = ri * ri;
      wob[i]! *= Math.exp(-h / 0.32);
      ph[i]! += h * 6.283 * (9 + 0.004 / ri);
      // Stick-slip adhesion on the rough glass.
      const f = fr(x[i]!, y[i]!);
      const e = 0.004;
      const gx = (fr(x[i]! + e, y[i]!) - fr(x[i]! - e, y[i]!)) / (2 * e);
      const wi = wetIdx(x[i]!, y[i]!);
      const wetLube = wi < 0 ? 0 : Math.exp(-(t - S.wet[wi]!) / 1.4);
      const filmLube = t < FILM_END && y[i]! < filmFront(t) ? 1 - ss(0, FILM_END, t) : 0;
      const pinS = PIN * f * (1 - 0.45 * wetLube) * (1 - 0.6 * filmLube) * (1 - 0.75 * Math.min(1, wob[i]!)) / ri2;
      const dx = -LATERAL * gx * GRAV * Math.min(1, 0.012 / ri), dy = -GRAV;
      const drive = Math.hypot(dx, dy);
      const sp = Math.hypot(vx[i]!, vy[i]!);
      if (!moving[i]!) {
        if (drive <= pinS) continue;
        moving[i] = 1; sx[i] = x[i]!; sy[i] = y[i]!; shed[i] = 0;
      }
      const ux = sp > 1e-5 ? vx[i]! / sp : 0, uy = sp > 1e-5 ? vy[i]! / sp : -1;
      const fk = pinS * KINETIC;
      vx[i]! += (dx - ux * fk - vx[i]! * VISC / ri) * h;
      vy[i]! += (dy - uy * fk - vy[i]! * VISC / ri) * h;
      const sp2 = Math.hypot(vx[i]!, vy[i]!);
      if (sp2 < 0.012 && drive < pinS * 0.98) {   // caught on a rough patch: stick
        vx[i] = vy[i] = 0; flushSeg(i); moving[i] = 0; continue;
      }
      x[i]! += vx[i]! * h; y[i]! += vy[i]! * h;
      if (wi >= 0) S.wet[wi] = t;
      // Mass shedding: a fast runner leaves residual beads on the glass.
      shed[i]! += sp2 * h;
      if (sp2 > 0.11 && ri > 0.0075 && shed[i]! > ri * (3.2 + 2.8 * S.rng())) {
        shed[i] = 0;
        const rb = ri * (0.15 + 0.15 * S.rng());
        const back = (ri + rb) * 1.05, lat = (S.rng() - 0.5) * ri * 0.8;
        const j = add(x[i]! - (vx[i]! / sp2) * back + (-vy[i]! / sp2) * lat, y[i]! - (vy[i]! / sp2) * back + (vx[i]! / sp2) * lat, rb, 2);
        if (j >= 0) r[i] = Math.cbrt(ri * ri * ri - rb * rb * rb);
      }
      if (Math.hypot(x[i]! - sx[i]!, y[i]! - sy[i]!) > Math.max(0.35 * r[i]!, 0.003)) flushSeg(i);
      if (y[i]! < -0.06 || x[i]! < -0.06 || x[i]! > A + 0.06) kill(i);
    }
    // Coalescence: overlapping drops merge, conserving volume and momentum.
    used.fill(0);
    const cell = 0.07;
    for (let i = 0; i < N; i++) {
      if (state[i]! !== 2) continue;
      alive++;
      const k = Math.floor(x[i]! / cell) * 4096 + Math.floor(y[i]! / cell);
      const slot = bucketSlot(k);
      next[i] = -1;
      if (used[slot]) next[tails[slot]!] = i;
      else { used[slot] = 1; keys[slot] = k; heads[slot] = i; }
      tails[slot] = i;
    }
    for (let i = 0; i < N; i++) {
      if (state[i]! !== 2) continue;
      const cx = Math.floor(x[i]! / cell), cy = Math.floor(y[i]! / cell);
      for (let ox = -1; ox <= 1 && state[i]! === 2; ox++) for (let oy = -1; oy <= 1 && state[i]! === 2; oy++) {
        const slot = bucketSlot((cx + ox) * 4096 + cy + oy);
        if (!used[slot]) continue;
        for (let j = heads[slot]!; j >= 0; j = next[j]!) {
          if (j === i || state[j]! !== 2) continue;
          const d = Math.hypot(x[j]! - x[i]!, y[j]! - y[i]!);
          if (d >= (r[i]! + r[j]!) * 0.88) continue;
          const p = r[i]! >= r[j]! ? i : j, q = p === i ? j : i;
          const mp = r[p]! ** 3, mq = r[q]! ** 3, m = mp + mq;
          if (moving[p]!) flushSeg(p);
          x[p] = (x[p]! * mp + x[q]! * mq) / m; y[p] = (y[p]! * mp + y[q]! * mq) / m;
          vx[p] = (vx[p]! * mp + vx[q]! * mq) / m; vy[p] = (vy[p]! * mp + vy[q]! * mq) / m;
          r[p] = Math.cbrt(m);
          wob[p] = Math.min(1.2, wob[p]! + 0.45 + 0.9 * mq / mp);
          sx[p] = x[p]!; sy[p] = y[p]!;
          kill(q); alive--;
          if (p !== i) break;
        }
      }
    }
    S.alive = alive;
  }

  function hasPending() { for (let i = 0; i < N; i++) if (state[i]! === 1) return true; return false; }
  function isWet() {
    if (!S.live) return false;
    const t = S.t;
    if (t > HARD_END) return false;
    return S.alive > 0 || (t < DRY_T[1] && t - S.lastSeg < TRAIL_T) || t < Math.max(FILM_END, HAZE_T) || (t < 1.5 && hasPending());
  }

  let kernelCount = 0;
  let kernelOut: Float32Array = new Float32Array(0);
  const put = (px: number, py: number, pr: number, amp: number) => {
    if (kernelCount >= MAX_KERNELS) return;
    const o = kernelCount++ * 6;
    kernelOut[o] = px; kernelOut[o + 1] = py; kernelOut[o + 2] = pr * KS;
    kernelOut[o + 3] = amp; kernelOut[o + 4] = pr / R_NORM; kernelOut[o + 5] = 0;
  };

  return {
    reset, clear, isWet, prepare,
    snapshot(): LensWaterSnapshot {
      return {
        arrays: [x, y, vx, vy, r, wob, ph, shed, sx, sy, sh].map(a => a.slice()),
        state: state.slice(), moving: moving.slice(),
        segments: segs.slice(0, S.segCount * 8), wet: S.wet.slice(),
        scalar: { t: S.t, acc: S.acc, aspect: S.aspect, seed: S.seed, live: S.live,
          segCount: S.segCount, lastSeg: S.lastSeg, alive: S.alive, ww: S.ww, wh: S.wh, key: S.key },
        rng: rng.state,
      };
    },
    restore(saved: LensWaterSnapshot): void {
      [x, y, vx, vy, r, wob, ph, shed, sx, sy, sh].forEach((a, i) => a.set(saved.arrays[i]!));
      state.set(saved.state); moving.set(saved.moving); segs.set(saved.segments);
      S.wet = saved.wet.slice(); Object.assign(S, saved.scalar); rng.state = saved.rng;
    },
    get time() { return S.t; },
    get alive() { return S.alive; },
    get aspect() { return S.aspect; },
    get seedUnit() { return S.seed / 4294967296; },
    get key() { return S.key; },
    set key(v: string) { S.key = v; },
    // Advance by dt seconds in fixed SIM_STEP substeps; lineY = waterline (G).
    step(dt: number, lineY: number) {
      if (!S.live) return;
      S.acc += Math.min(0.25, Math.max(0, dt));
      while (S.acc >= SIM_STEP) { S.acc -= SIM_STEP; substep(lineY); }
      if (!isWet()) clear();
    },
    // Deterministic replay from the crossing to `age` (headless poses).
    advanceTo(age: number, seed: number, aspect: number, lineY: number, amp = 1) {
      reset(seed, aspect, amp);
      const n = Math.round(Math.max(0, age) / SIM_STEP);
      for (let k = 0; k < n; k++) substep(lineY);
      if (!isWet()) { clear(); return; }
    },
    // Metaball kernels: [x, y, support, amp] + [thickness radius / R_NORM, 0].
    // Real contact lines are never circles: drops above ~7 px carry two
    // off-centre lobes (fixed per drop, from the pinning history), moving
    // drops trail 2-4 closely spaced, slowly shrinking kernels along -v with a
    // slight per-drop curl (an egg-shaped slug, rounded tail, no tip), and
    // merged blobs wobble between round and elongated.
    kernels(out: Float32Array) {
      kernelCount = 0; kernelOut = out;
      for (let i = 0; i < N; i++) {
        if (state[i]! !== 2) continue;
        const ri = r[i]!, sp = moving[i]! ? Math.hypot(vx[i]!, vy[i]!) : 0, q = sh[i]!;
        const ux = sp > 1e-4 ? vx[i]! / sp : 0, uy = sp > 1e-4 ? vy[i]! / sp : -1;
        const w = Math.min(1, wob[i]!) * Math.sin(ph[i]!);
        const el = ri * 0.3 * w;   // + elongated along the motion axis, - squat
        const big = ri > 0.007;
        put(x[i]! + ux * el * 0.5, y[i]! + uy * el * 0.5, ri * (big ? 0.9 : 1) * (1 - 0.05 * w), 1);
        if (Math.abs(el) > ri * 0.04) put(x[i]! - ux * el * 0.5, y[i]! - uy * el * 0.5, ri * 0.84, 0.8);
        if (big) {
          for (let k = 0; k < 2; k++) {
            const a = q * 6.283 + k * (2.0 + q) + (sp > 0 ? 0.6 * Math.sin(S.t * 1.7 + q * 9) : 0);
            const d = ri * (0.26 + 0.12 * ((q * (k + 3) * 7.13) % 1));
            put(x[i]! + Math.cos(a) * d, y[i]! + Math.sin(a) * d, ri * (0.62 + 0.1 * k), 0.85);
          }
        }
        if (sp > 0.03 && ri > 0.004) {
          const k = Math.min(1, sp / 0.55);
          const gap = ri * (0.2 + 0.2 * k);
          const tails = sp > 0.22 ? 4 : sp > 0.08 ? 3 : 2;
          const curl = (q - 0.5) * 0.22 * ri;
          for (let s = 1; s <= tails; s++) {
            const lat = curl * s * s * 0.5;
            put(x[i]! - ux * gap * s - uy * lat, y[i]! - uy * gap * s + ux * lat, ri * (0.95 - 0.07 * s), 0.95 - 0.05 * s);
          }
        }
      }
      return kernelCount;
    },
    segments: segs,
    get segCount() { return S.segCount; },
    stats() {
      let moving_ = 0, pending = 0, big = 0;
      for (let i = 0; i < N; i++) { if (state[i]! === 2 && moving[i]!) moving_++; if (state[i]! === 1) pending++; if (state[i]! === 2 && r[i]! > 0.011) big++; }
      return { t: +S.t.toFixed(3), alive: S.alive, moving: moving_, pending, big, segs: S.segCount, wet: isWet() };
    },
  };
}

export type LensWaterSim = ReturnType<typeof createLensWaterSim>;
