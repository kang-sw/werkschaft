// DOM-free conversation-motion engine: simulation, particle state and canvas
// raster for the #r-convlive thinking cloud / tool sway runner, the entry
// Sumi strokes and the ws/do spawn butterflies. It never touches document,
// window or layout: the DOM adapter (dashboard-conv-motion.js) measures
// geometry on dirty events and posts it as ConvMotionInbound messages; the
// engine answers with ConvMotionOutbound events (loop state, landed/retired
// entries, spawn flocks). The same module runs on the main thread
// (local-port.ts) or inside a DedicatedWorker over an OffscreenCanvas.
import type {
  ConvMotionContext2D, ConvMotionInbound, ConvMotionOutbound, ConvMotionRunnerMode, ConvMotionSurface,
  ConvMotionTheme,
} from "./protocol.ts";

import {
  MONO_FONT, MOTION_REGISTRY, PALETTES, SUMI, clamp, inkFor, lerp, mixRgb, paintArc, paintSweep, paletteCategory,
  rgba,
  type Arrival, type Ctx, type MotionCategory, type MotionPalette, type MotionState, type Rng, type SpawnFxState,
  type Swoop,
} from "./core-paint.ts";
import {
  BFLY_EXTENT, BFLY_SIZE, BUTTERFLY_DUR, BUTTERFLY_LAND, BUTTERFLY_MAX, SPAWN_COLORS, SPAWN_RING_MAX,
  butterflyBeat, butterflyFlight, butterflyGap, butterflyPath, butterflyTime, butterflyWingFlap, dotAt, drawButterfly,
  easeOut, flutterPoint, ringAt, shuffleMotionBag, swoopTone,
  type SpawnColors, type SwoopTone,
} from "./core-butterfly.ts";

export {
  DEFAULT_STALE_MS, MOTION_REGISTRY, PALETTES, STEP_FPS, classifyTool, evalHermite2D, isToolInk,
  type ButterflyFlightSpec, type ButterflyFlutter, type ButterflyPathData, type ButterflyVariant, type ButterflyWing,
  type HermiteSegment, type MotionCategory, type MotionHandler, type MotionPalette, type MotionState,
} from "./core-paint.ts";
export {
  BFLY_FORE, BFLY_HIND, BUTTERFLY_DUR, BUTTERFLY_LAND, BUTTERFLY_MAX, SPAWN_MOTIONS, SPAWN_RING_MAX,
  butterflyBeat, butterflyFlight, butterflyGap, butterflyPath, butterflyPoint, butterflyTime, butterflyWingFlap,
  flutterPoint, shuffleMotionBag,
  type ButterflyPoint,
} from "./core-butterfly.ts";

// --- Engine ----------------------------------------------------------------

export interface ConvMotionCoreOptions {
  rng?: Rng | null;
  /** Optional worker telemetry; called only when the active impact count changes. */
  onImpactCount?: ((count: number) => void) | null;
  emit?: ((msg: ConvMotionOutbound) => void) | null;
  /** Resolves the 2D context of an attached surface (supplied by the port). */
  contextFor?: ((surface: ConvMotionSurface) => ConvMotionContext2D | null) | null;
}

export interface ConvMotionPopupSnapshot { text: string; t: number; dur: number; hex: string; x: number; y: number; entryId: number | null }

export interface ConvMotionSnapshot {
  runnerMode: ConvMotionRunnerMode;
  catId: string;
  arrivals: string[];
  impacts: number;
  popups: ConvMotionPopupSnapshot[];
  spawnFx: string[][];
  anchorX: number;
  anchorY: number;
  anchorVisible: boolean;
  W: number;
  H: number;
  theme: ConvMotionTheme;
  canAnimate: boolean;
  hasSurface: boolean;
}

export interface ConvMotionCore {
  /** Applies one inbound message (wake/frame are runner concerns and are ignored here). */
  handle(msg: ConvMotionInbound): void;
  step(dt: number): void;
  render(): void;
  canAnimate(): boolean;
  hasActiveWork(): boolean;
  /** Bursts (strokes, butterflies, rings, sparks) need every display frame. */
  highFps(): boolean;
  /** Changes whenever the next frame would draw something new. */
  drawKey(nowT: number): string;
  clearSurface(): void;
  snapshot(): ConvMotionSnapshot;
}

export function createConvMotionCore(opts: ConvMotionCoreOptions = {}): ConvMotionCore {
  const rng: Rng = typeof opts.rng === "function" ? opts.rng : Math.random;
  const emit = typeof opts.emit === "function" ? opts.emit : () => {};
  const contextFor = typeof opts.contextFor === "function" ? opts.contextFor : () => null;

  let surface: ConvMotionSurface | null = null;
  let ctx: ConvMotionContext2D | null = null;
  let theme: ConvMotionTheme = "dark";
  let enabled = true, reduced = false, visible = true, stale = false, convoShown = true;
  let disposed = false;
  let reportedImpacts = 0;

  function reportImpactCount(): void {
    const count = state.impacts.length;
    if (count === reportedImpacts) return;
    reportedImpacts = count;
    opts.onImpactCount?.(count);
  }

  const state: MotionState = {
    W: 0, H: 0, dpr: 1,
    anchorX: 28, anchorY: 100, anchorVisible: false,
    runnerMode: "idle",
    catId: "file",
    runnerT: 0,
    lastStepFrame: -1,
    swayTrail: [],
    swayWeave: [],
    popIn: null,
    arrivals: [],
    impacts: [],
    popups: [],
    drops: [],
    motes: [],
    spawnFx: [],
    rng,
  };

  function palette(): MotionPalette { return theme === "light" ? PALETTES.light : PALETTES.dark; }
  function spawnColors(): SpawnColors { return theme === "light" ? SPAWN_COLORS.light : SPAWN_COLORS.dark; }

  function canAnimate(): boolean {
    return !disposed && enabled && !reduced && visible && !stale && convoShown;
  }

  function hasActiveWork(): boolean {
    return state.runnerMode !== "idle" ||
      state.arrivals.length > 0 ||
      state.impacts.length > 0 ||
      state.popups.length > 0 ||
      state.drops.length > 0 ||
      state.motes.length > 0 ||
      state.spawnFx.length > 0 ||
      state.popIn !== null;
  }

  function highFps(): boolean {
    return state.arrivals.length > 0 ||
      state.spawnFx.length > 0 ||
      state.impacts.length > 0 ||
      state.popups.length > 0 ||
      state.drops.length > 0 ||
      state.popIn !== null;
  }

  function retireArrival(a: Arrival): void { emit({ type: "entryRetired", id: a.id }); }
  function finishSpawnFx(fx: SpawnFxState): void { emit({ type: "spawnFxDone", id: fx.id }); }

  function clearSpawnFx(): void {
    const live = state.spawnFx.splice(0);
    live.forEach(finishSpawnFx);
  }

  function clearTransientParticles(): void {
    const arrivals = state.arrivals.splice(0);
    arrivals.forEach(retireArrival);
    state.impacts.length = 0;
    reportImpactCount();
    state.popups.length = 0;
    state.drops.length = 0;
    state.motes.length = 0;
    clearSpawnFx();
    state.swayTrail.length = 0;
    state.swayWeave.length = 0;
    state.popIn = null;
  }

  function applySize(w: number, h: number, dpr: number): void {
    if (!(w > 0 && h > 0) || !Number.isFinite(w) || !Number.isFinite(h)) return;
    const ratio = Number.isFinite(dpr) && dpr > 0 ? dpr : 1;
    if (state.W === w && state.H === h && state.dpr === ratio) return;
    state.W = w;
    state.H = h;
    state.dpr = ratio;
    if (surface) {
      surface.width = Math.round(w * ratio);
      surface.height = Math.round(h * ratio);
    }
    if (ctx && typeof ctx.setTransform === "function") ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
  }

  function spawnPopIn(cat: MotionCategory, wasThinking: boolean): void {
    state.popIn = { t: 0, dur: 0.24, cloudCondense: !!wasThinking };
    for (let i = 0; i < 3; i++) {
      const a = -Math.PI * 0.85 + i * (Math.PI * 0.42) + (rng() - 0.5) * 0.25;
      const spd = 28 + rng() * 24;
      state.drops.push({
        x: state.anchorX, y: state.anchorY,
        vx: Math.cos(a) * spd, vy: Math.sin(a) * spd,
        r: 1.4 + rng() * 0.8,
        col: i === 1 ? cat.hi : cat.rgb,
        grav: 28, age: 0, life: 0.26 + rng() * 0.12,
      });
    }
  }

  // Trajectory bag (see shuffleMotionBag): every butterfly draws the
  // next motion, so consecutive flights never repeat, each run of four
  // draws plays all four, and one flock never shares a trajectory.
  let motionBag: string[] = [], lastMotion = "";
  function drawSpawnMotion(flockUsed: string[]): string {
    if (!motionBag.length) motionBag = shuffleMotionBag(rng, [lastMotion].concat(flockUsed).filter(Boolean));
    lastMotion = motionBag.shift() || "m1";
    return lastMotion;
  }

  function planSpawnFx(id: number, rawCount: number, hasTarget: boolean): void {
    const count = Math.max(1, Math.min(9, rawCount || 1));
    // One butterfly per agent (capped). Each draws its trajectory from
    // the bag, plus its own duration, flutter and wing rhythm, and later
    // butterflies launch on a tight stagger.
    const n = Math.min(BUTTERFLY_MAX, count), swoops: Swoop[] = [], used: string[] = [];
    let delay = 0, end = 0;
    for (let i = 0; i < n; i++) {
      const motion = drawSpawnMotion(used);
      used.push(motion);
      if (i) delay += butterflyGap(rng);
      const fl = butterflyFlight(rng, i, motion);
      swoops.push({ delay, dur: fl.dur, knots: fl.knots, v: fl.v, flutter: fl.flutter, wing: fl.wing, path: null });
      end = Math.max(end, delay + fl.dur);
    }
    if (state.spawnFx.length >= 6) {
      const old = state.spawnFx.shift();
      if (old) finishSpawnFx(old);
    }
    state.spawnFx.push({
      id, count, hasTarget,
      t: 0, dur: end + BUTTERFLY_LAND,
      swoops, pathKey: "",
      visible: false, gone: false, x: 0, y: 0, tx: 0, ty: 0, badgeIn: false,
    });
    emit({ type: "spawnFxPlanned", id, firstDur: swoops[0] ? swoops[0].dur : 0 });
  }

  function applyGeometry(msg: Extract<ConvMotionInbound, { type: "geometry" }>): void {
    state.anchorX = Number.isFinite(msg.anchorX) ? msg.anchorX : state.anchorX;
    state.anchorY = Number.isFinite(msg.anchorY) ? msg.anchorY : state.anchorY;
    state.anchorVisible = !!msg.anchorVisible;
    const entries = msg.entries || [];
    for (const g of entries) {
      const a = state.arrivals.find(x => x.id === g.id);
      if (!a) continue;
      if (g.gone) { a.gone = true; a.visible = false; continue; }
      a.visible = !!g.visible;
      a.left = g.left; a.width = g.width; a.x = g.x; a.y = g.y;
      a.badge = !!g.badge;
      a.label = String(g.label || "");
    }
    const pad = SPAWN_RING_MAX + 2;
    for (const g of msg.spawnFx || []) {
      const fx = state.spawnFx.find(x => x.id === g.id);
      if (!fx) continue;
      if (g.gone) fx.gone = true;
      const bw = Math.max(20, g.bw || 0), bh = Math.max(20, g.bh || 0);
      fx.tx = clamp(g.tx, 12, bw - 12);
      fx.ty = clamp(g.ty, 10, bh - 10);
      fx.badgeIn = !!g.badgeIn;
      if (!g.visible) { fx.visible = false; continue; }
      // Keep every ring fully inside the canvas so none is cut off.
      fx.x = clamp(g.ax, pad, Math.max(pad, bw - pad));
      fx.y = clamp(g.ay, pad, Math.max(pad, bh - pad));
      fx.visible = true;
      // Paths are pure math over measured points; rebuild them only when
      // the geometry moves (scroll, resize).
      const key = [g.ax, g.ay, fx.tx, fx.ty, bw, bh].map(Math.round).join(",");
      if (fx.pathKey !== key) {
        fx.pathKey = key;
        fx.swoops.forEach(sw => {
          sw.path = butterflyPath({ x: g.ax, y: g.ay, tx: fx.tx, ty: fx.ty, bw, bh }, sw.v);
        });
      }
    }
  }

  function handle(msg: ConvMotionInbound): void {
    if (!msg || disposed) return;
    switch (msg.type) {
      case "canvas":
        surface = msg.canvas;
        ctx = surface ? contextFor(surface) : null;
        state.W = 0; state.H = 0; state.dpr = 1;
        applySize(msg.width, msg.height, msg.dpr);
        return;
      case "size":
        applySize(msg.width, msg.height, msg.dpr);
        return;
      case "theme":
        theme = msg.theme === "light" ? "light" : "dark";
        return;
      case "visibility": visible = !!msg.visible; return;
      case "reducedMotion": reduced = !!msg.reduced; return;
      case "enabled": enabled = !!msg.enabled; return;
      case "stale": stale = !!msg.stale; return;
      case "convo": convoShown = !!msg.shown; return;
      case "runner": {
        state.runnerMode = msg.mode === "thinking" || msg.mode === "sway" ? msg.mode : "idle";
        state.catId = String(msg.catId || "file");
        if (msg.reset || state.runnerMode === "idle") {
          if (msg.reset) { state.runnerT = 0; state.lastStepFrame = -1; }
          state.swayTrail.length = 0;
          state.swayWeave.length = 0;
          // A fresh tool keeps an in-flight pop-in unless it plays a new one.
          if (state.runnerMode !== "sway") state.popIn = null;
        }
        if (msg.popIn && state.runnerMode === "sway") {
          spawnPopIn(paletteCategory(palette(), state.catId), !!msg.popIn.cloudCondense);
        }
        return;
      }
      case "geometry":
        applyGeometry(msg);
        return;
      case "arrival": {
        const kind = String(msg.kind || "tool");
        const a: Arrival = {
          id: msg.id, kind, ink: inkFor(kind), t: 0, seed: rng() * 6,
          reverse: kind === "user" || kind === "recv", braid: !!msg.braid,
          visible: false, gone: false, left: 0, width: 0, x: 0, y: 0, badge: false, label: "", landed: false,
        };
        if (state.arrivals.length >= 12) {
          const old = state.arrivals.shift();
          if (old) retireArrival(old);
        }
        state.arrivals.push(a);
        return;
      }
      case "spawnFx":
        planSpawnFx(msg.id, msg.count, !!msg.hasTarget);
        return;
      case "cancelSpawnFx":
        clearSpawnFx();
        return;
      case "pulse":
        state.impacts = state.impacts.filter(imp => imp.entry);
        state.impacts.push({ kind: "okring", entry: null, x: state.anchorX, y: state.anchorY, t: 0, dur: 0.46, fail: !!msg.fail });
        reportImpactCount();
        return;
      case "clear":
        clearTransientParticles();
        return;
      case "dispose":
        clearTransientParticles();
        clearSurface();
        state.runnerMode = "idle";
        surface = null;
        ctx = null;
        disposed = true;
        return;
      default:
        return;
    }
  }

  function stepEntries(dt: number, pal: MotionPalette): void {
    for (let i = state.arrivals.length - 1; i >= 0; i--) {
      const a = state.arrivals[i]!;
      a.t += dt;
      if (a.t >= a.ink.dur || a.gone) {
        state.arrivals.splice(i, 1);
        retireArrival(a);
        continue;
      }
      if (a.ink !== SUMI.tool || a.t < .44 || a.landed) continue;
      a.landed = true;
      if (!a.visible) continue;
      state.impacts.push({ kind: "okring", entry: a, x: a.x, y: a.y, t: 0, dur: .48 });
      if (a.badge) {
        emit({ type: "entryLanded", id: a.id });
        const label = a.label;
        if (label[0] === "+") state.popups.push({ text: label, entry: a, x: a.x, y: a.y, t: 0, dur: .95, hex: pal.ok.hex });
      }
    }
  }

  function stepSpawnFx(dt: number): void {
    for (let i = state.spawnFx.length - 1; i >= 0; i--) {
      const fx = state.spawnFx[i]!;
      fx.t += dt;
      if (fx.t >= fx.dur || fx.gone) {
        state.spawnFx.splice(i, 1);
        finishSpawnFx(fx);
      }
    }
  }

  function step(dt: number): void {
    const pal = palette();
    stepEntries(dt, pal);
    stepSpawnFx(dt);
    if (state.runnerMode === "thinking" || state.runnerMode === "sway") {
      state.runnerT += dt;
      const handler = MOTION_REGISTRY.get(state.runnerMode === "thinking" ? "thinking" : "tool");
      if (handler && handler.step) handler.step(state, dt, pal);
    }

    if (state.popIn) {
      state.popIn.t += dt;
      if (state.popIn.t >= state.popIn.dur + (state.popIn.cloudCondense ? 0.08 : 0)) {
        state.popIn = null;
      }
    }

    for (let ii = state.impacts.length - 1; ii >= 0; ii--) {
      const imp = state.impacts[ii]!;
      imp.t += dt;
      if (imp.t >= imp.dur) state.impacts.splice(ii, 1);
    }

    reportImpactCount();

    for (let pi = state.popups.length - 1; pi >= 0; pi--) {
      const pop = state.popups[pi]!;
      pop.t += dt;
      if (pop.t >= pop.dur) state.popups.splice(pi, 1);
    }

    for (let dri = state.drops.length - 1; dri >= 0; dri--) {
      const dObj = state.drops[dri]!;
      dObj.age += dt;
      dObj.x += dObj.vx * dt;
      dObj.y += dObj.vy * dt;
      dObj.vy += (dObj.grav || 0) * dt;
      if (dObj.age >= dObj.life) state.drops.splice(dri, 1);
    }

    for (let mi = state.motes.length - 1; mi >= 0; mi--) {
      const mt = state.motes[mi]!;
      mt.age += dt;
      mt.x += mt.vx * dt;
      mt.y += mt.vy * dt;
      if (mt.age >= mt.life) state.motes.splice(mi, 1);
    }
  }

  // One butterfly swoop: a tapered ribbon trail with alpha falloff, the
  // fluttering neon butterfly oriented along the flight tangent, then a
  // landing ring (or a tiny dissolve when the badge sits outside the
  // canvas).
  function drawSwoop(c: Ctx, fx: SpawnFxState, sw: Swoop, tone: SwoopTone): void {
    const tau = fx.t - sw.delay, path = sw.path, dur = sw.dur || BUTTERFLY_DUR, fl = sw.flutter, wing = sw.wing;
    if (tau < 0 || !path || !(path.len > 0)) return;
    const u = tau / dur;
    const land = u >= 1 ? clamp((tau - dur) / BUTTERFLY_LAND, 0, 1) : 0;
    if (land >= 1) return;
    const p = butterflyTime(u, sw.knots), trail = .2;
    const tail = u >= 1 ? 1 - trail * (1 - land) : Math.max(0, p - trail);
    const fadeIn = clamp(u / .06, 0, 1), A = tone.alpha * fadeIn * (1 - land);
    c.lineCap = "round";
    if (p - tail > .002) {
      const steps = 18;
      let prev = flutterPoint(path, tail, fl);
      for (let i = 1; i <= steps; i++) {
        const k = i / steps, cur = flutterPoint(path, tail + (p - tail) * k, fl);
        c.beginPath();
        c.moveTo(prev.x, prev.y);
        c.lineTo(cur.x, cur.y);
        c.lineWidth = .5 + 2.6 * k;
        c.strokeStyle = rgba(mixRgb(tone.tail, tone.lead, k), Math.pow(k, 1.4) * .8 * A);
        c.stroke();
        prev = cur;
      }
    }
    if (u < 1) {
      // The butterfly emerges small from the robot badges, flies full
      // size, and folds slightly smaller as it dives into #sbadge. Its
      // heading banks a little around the flight tangent.
      const h = flutterPoint(path, p, fl);
      const ph = wing ? wing.phase || 0 : 0;
      const S = BFLY_SIZE * (.55 + .45 * easeOut(u / .12)) * (u > .9 ? 1 - .35 * (u - .9) / .1 : 1);
      const bank = .12 * Math.sin(tau * 2.3 + ph), cb = Math.cos(bank), sb = Math.sin(bank);
      const hax = h.ax * cb - h.ay * sb, hay = h.ax * sb + h.ay * cb;
      const beat = butterflyBeat(tau, wing);
      // Keep every wingtip, antenna and halo inside the canvas.
      const R = BFLY_EXTENT * S + 2;
      const bx = state.W > 2 * R ? clamp(h.x, R, state.W - R) : h.x;
      const by = state.H > 2 * R ? clamp(h.y, R, state.H - R) : h.y;
      drawButterfly(c, bx, by, hax, hay, S, butterflyWingFlap(beat), butterflyWingFlap(beat - .07), spawnColors().wing, A);
      return;
    }
    const ex = path.xs[path.xs.length - 1]!, ey = path.ys[path.ys.length - 1]!;
    if (fx.badgeIn) {
      ringAt(c, ex, ey, 4 + 13 * easeOut(land), 1.6 * (1 - land) + .4, tone.head, (1 - land) * .85 * tone.alpha);
      if (sw.v && sw.v.motion === "m4") {
        // Breeze Hop: a subtle four-ray arrival sparkle.
        const sc = spawnColors();
        for (let q = 0; q < 4; q++) {
          const qa = Math.PI / 4 + q * Math.PI / 2, q0 = 3 + 7 * easeOut(land), q1 = q0 + 3.5 * (1 - land);
          c.beginPath();
          c.moveTo(ex + Math.cos(qa) * q0, ey + Math.sin(qa) * q0);
          c.lineTo(ex + Math.cos(qa) * q1, ey + Math.sin(qa) * q1);
          c.lineWidth = 1.3;
          c.strokeStyle = rgba(q % 2 ? sc.spark : sc.hi, (1 - land) * .9 * tone.alpha);
          c.stroke();
        }
      }
      return;
    }
    for (let j = 0; j < 5; j++) {
      const ang = Math.PI + (j + .5) * Math.PI / 5, rr = 3 + 9 * easeOut(land);
      // The badge sits off-canvas here, so keep the dissolve inside.
      dotAt(c, clamp(ex + Math.cos(ang) * rr, 1.2, Math.max(1.2, state.W - 1.2)), clamp(ey + Math.sin(ang) * rr, 1.2, Math.max(1.2, state.H - 1.2)), 1.2, tone.head, (1 - land) * .7 * tone.alpha);
    }
  }

  function drawSpawnFx(c: Ctx): void {
    if (!state.spawnFx.length) return;
    const colors = spawnColors();
    state.spawnFx.forEach(fx => {
      if (!fx.visible) return;
      // Ink ripple launch ornament at the row, then the butterfly
      // swoops.
      const u = clamp(fx.t / 1.1, 0, 1);
      c.save();
      if (u < 1) {
        const ink = mixRgb(colors.violet, colors.blue, .45);
        ringAt(c, fx.x, fx.y, 5 + (SPAWN_RING_MAX - 6) * easeOut(u), 2.2 * (1 - u) + .5, ink, Math.pow(1 - u, 1.6) * .5);
        ringAt(c, fx.x, fx.y, 3 + 12 * easeOut(u), 1.2, colors.hi, Math.pow(1 - u, 2) * .35);
      }
      const tone = swoopTone(colors);
      (fx.swoops || []).forEach(sw => { drawSwoop(c, fx, sw, tone); });
      c.restore();
    });
  }

  function render(): void {
    const c = ctx;
    if (!c || state.W <= 0 || state.H <= 0) return;
    const pal = palette();
    c.clearRect(0, 0, state.W, state.H);

    // 1. Live thinking / tool runner
    if (state.runnerMode !== "idle" && state.anchorVisible) {
      const handler = MOTION_REGISTRY.get(state.runnerMode === "thinking" ? "thinking" : "tool");
      if (handler && handler.draw) handler.draw(c, state, pal);
    }

    // 2. Drifting thought motes
    for (let mi = 0; mi < state.motes.length; mi++) {
      const mt = state.motes[mi]!;
      const ma = Math.sin((mt.age / mt.life) * Math.PI) * 0.72;
      if (ma > 0.01) {
        c.beginPath();
        c.arc(mt.x, mt.y, mt.r, 0, Math.PI * 2);
        c.fillStyle = rgba(mt.col, ma);
        c.fill();
      }
    }

    state.arrivals.forEach(a => {
      if (!a.visible) return;
      if (a.ink.width) paintSweep(c, a, a.ink);
      else paintArc(c, a, a.ink, state, pal);
    });
    drawSpawnFx(c);

    // 3. Impact rings (arrival landing / counter-only anchor pulse)
    for (let ii = 0; ii < state.impacts.length; ii++) {
      const imp = state.impacts[ii]!;
      if (imp.entry) {
        if (!imp.entry.visible) continue;
        imp.x = imp.entry.x; imp.y = imp.entry.y;
      }
      const iu = clamp(imp.t / imp.dur, 0, 1);
      if (imp.kind === "okring") {
        const rc = imp.fail ? pal.fail : pal.ok;
        const rOut = 4 + 17 * (1 - Math.pow(1 - iu, 2.4));
        const aOut = (1 - iu) * 0.82;
        c.save();
        c.beginPath();
        c.arc(imp.x, imp.y, rOut, 0, Math.PI * 2);
        c.strokeStyle = rgba(rc.rgb, aOut);
        c.lineWidth = Math.max(0.8, 2.4 * (1 - iu));
        c.stroke();
        c.beginPath();
        c.arc(imp.x, imp.y, 4.5 * (1 - iu), 0, Math.PI * 2);
        c.fillStyle = rgba(rc.hi, aOut * 0.72);
        c.fill();
        c.restore();
      }
    }

    // 4. Pop-in sparks
    for (let dri = 0; dri < state.drops.length; dri++) {
      const dObj = state.drops[dri]!;
      const da = clamp(1 - dObj.age / dObj.life, 0, 1);
      c.beginPath();
      c.arc(dObj.x, dObj.y, dObj.r * (0.45 + 0.55 * da), 0, Math.PI * 2);
      c.fillStyle = rgba(dObj.col, da * 0.88);
      c.fill();
    }

    // 6. RPG floating "+m" damage-number popups
    for (let pi = 0; pi < state.popups.length; pi++) {
      const pop = state.popups[pi]!;
      if (pop.entry) {
        if (!pop.entry.visible) continue;
        pop.x = pop.entry.x; pop.y = pop.entry.y;
      }
      const pu = clamp(pop.t / pop.dur, 0, 1);
      const riseY = pop.y - (8 + 20 * (1 - Math.pow(1 - pu, 2.2)));
      const popAlpha = pu < 0.14 ? (pu / 0.14) : (pu > 0.62 ? clamp(1 - (pu - 0.62) / 0.38, 0, 1) : 1);
      const scale = pu < 0.16 ? lerp(0.65, 1.16, pu / 0.16) : (pu < 0.30 ? lerp(1.16, 1.0, (pu - 0.16) / 0.14) : 1.0);
      const jx = pop.jitter ? Math.sin(pop.t * 58) * 1.6 * (1 - pu) : 0;
      const px = clamp(pop.x + jx, 22, Math.max(24, state.W - 24));
      c.save();
      c.translate(px, riseY);
      c.scale(scale, scale);
      c.font = "700 11.5px " + MONO_FONT;
      c.textAlign = "center";
      c.textBaseline = "middle";
      c.globalAlpha = popAlpha;
      const tw = typeof c.measureText === "function" ? c.measureText(pop.text).width : 28;
      c.fillStyle = pal.popupBg;
      if (typeof c.beginPath === "function") {
        const bw = tw + 10, bh = 16, bx = -bw * 0.5, by = -bh * 0.5;
        c.beginPath();
        c.rect(bx, by, bw, bh);
        c.fill();
      }
      c.fillStyle = pop.hex;
      c.fillText(pop.text, 0, 0.5);
      c.restore();
    }
  }

  function drawKey(nowT: number): string {
    // Throttle canvas raster to 15fps when only thinking/sway is active.
    return highFps()
      ? String(nowT)
      : (state.runnerMode + ":" + state.catId + ":" + state.lastStepFrame + ":" + state.motes.length + ":" + state.W + "x" + state.H + ":" + Math.round(state.anchorX) + "," + Math.round(state.anchorY));
  }

  function clearSurface(): void {
    if (ctx && state.W > 0 && state.H > 0) ctx.clearRect(0, 0, state.W, state.H);
  }

  function snapshot(): ConvMotionSnapshot {
    return {
      runnerMode: state.runnerMode,
      catId: state.catId,
      arrivals: state.arrivals.map(a => a.kind),
      impacts: state.impacts.length,
      popups: state.popups.map(p => ({ text: p.text, t: p.t, dur: p.dur, hex: p.hex, x: p.x, y: p.y, entryId: p.entry ? p.entry.id : null })),
      spawnFx: state.spawnFx.map(fx => fx.swoops.map(s => s.v.motion)),
      anchorX: state.anchorX,
      anchorY: state.anchorY,
      anchorVisible: state.anchorVisible,
      W: state.W,
      H: state.H,
      theme,
      canAnimate: canAnimate(),
      hasSurface: !!ctx,
    };
  }

  return { handle, step, render, canAnimate, hasActiveWork, highFps, drawKey, clearSurface, snapshot };
}
