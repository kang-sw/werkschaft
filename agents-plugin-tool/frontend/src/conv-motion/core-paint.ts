// Conversation-motion palette, tool classification, Hermite/paint primitives,
// MOTION_REGISTRY, and Sumi stroke painters (DOM-free; imported by core.ts).
import type { ConvMotionContext2D, ConvMotionRunnerMode } from "./protocol.ts";

export const STEP_FPS = 15;
const SWAY_PERIOD = 1.68;
export const DEFAULT_STALE_MS = 90000; // wslive.StaleAfterBeats (3) * HeartbeatInterval (30s)
export const MONO_FONT = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";

export type Ctx = ConvMotionContext2D;
export type Rgb = readonly number[];
export type Rng = () => number;

export interface MotionCategory {
  readonly id?: string;
  readonly hex: string;
  readonly rgb: Rgb;
  readonly hi: Rgb;
  readonly sway?: string;
  readonly swayAmp?: number;
}

export interface MotionPalette {
  readonly exec: MotionCategory;
  readonly tickets: MotionCategory;
  readonly agent: MotionCategory;
  readonly git: MotionCategory;
  readonly file: MotionCategory;
  readonly thinking: MotionCategory;
  readonly ok: MotionCategory;
  readonly fail: MotionCategory;
  readonly popupBg: string;
}

export const PALETTES: { dark: MotionPalette; light: MotionPalette } = {
  dark: {
    exec:     { id: "exec",     hex: "#e5b567", rgb: [229, 181, 103], hi: [253, 232, 188], sway: "spark",   swayAmp: 12.2 },
    tickets:  { id: "tickets",  hex: "#7aa2ff", rgb: [122, 162, 255], hi: [210, 220, 246], sway: "classic", swayAmp: 11.5 },
    agent:    { id: "agent",    hex: "#b392f0", rgb: [179, 146, 240], hi: [230, 217, 253], sway: "orbit",   swayAmp: 11.0 },
    git:      { id: "git",      hex: "#5ccfe6", rgb: [92, 207, 230],  hi: [198, 243, 252], sway: "weave",   swayAmp: 11.8 },
    file:     { id: "file",     hex: "#8ea6c8", rgb: [142, 166, 200], hi: [214, 226, 242], sway: "classic", swayAmp: 11.2 },
    thinking: { id: "thinking", hex: "#6d84ad", rgb: [109, 132, 173], hi: [185, 201, 230], sway: "cloud",   swayAmp: 0 },
    ok:       { hex: "#6cc39a", rgb: [108, 195, 154], hi: [200, 242, 220] },
    fail:     { hex: "#f0797e", rgb: [240, 121, 126], hi: [252, 206, 208] },
    popupBg:  "rgba(18, 21, 27, 0.72)",
  },
  light: {
    exec:     { id: "exec",     hex: "#b4690e", rgb: [180, 105, 14],  hi: [242, 198, 124], sway: "spark",   swayAmp: 12.2 },
    tickets:  { id: "tickets",  hex: "#2d5bd1", rgb: [45, 91, 209],   hi: [156, 186, 248], sway: "classic", swayAmp: 11.5 },
    agent:    { id: "agent",    hex: "#7248c7", rgb: [114, 72, 199],  hi: [196, 174, 246], sway: "orbit",   swayAmp: 11.0 },
    git:      { id: "git",      hex: "#0b7c96", rgb: [11, 124, 150],  hi: [130, 214, 232], sway: "weave",   swayAmp: 11.8 },
    file:     { id: "file",     hex: "#4b6484", rgb: [75, 100, 132],  hi: [168, 188, 212], sway: "classic", swayAmp: 11.2 },
    thinking: { id: "thinking", hex: "#4d63b8", rgb: [77, 99, 184],   hi: [170, 184, 238], sway: "cloud",   swayAmp: 0 },
    ok:       { hex: "#1d7348", rgb: [29, 115, 72],   hi: [132, 210, 168] },
    fail:     { hex: "#c0262d", rgb: [192, 38, 45],   hi: [244, 152, 156] },
    popupBg:  "rgba(255, 255, 255, 0.88)",
  },
};

export function paletteCategory(pal: MotionPalette, id: string): MotionCategory {
  switch (id) {
    case "exec": return pal.exec;
    case "tickets": return pal.tickets;
    case "agent": return pal.agent;
    case "git": return pal.git;
    case "thinking": return pal.thinking;
    default: return pal.file;
  }
}

export function classifyTool(name: unknown): string {
  const original = String(name || "").trim();
  if (!original) return "file";
  // Validate the hashed alias on the original spelling before case folding.
  const unaliased = original.replace(/^mcp_ws(?:flow)?(?:_[0-9a-f]{8})?_/, "");
  const raw = unaliased.toLowerCase();
  // A prefix-like segment inside an AGY suffix belongs to the tool name.
  const norm = unaliased !== original ? raw : raw.replace(/^mcp_/, "").replace(/^ws[/.:_]/, "");
  if (/^exec([/.:_]|$)/.test(norm) || /(^|[/.:_ -])(shell|bash|zsh|powershell|terminal|run_command|exec_shell|exec_run|command)($|[/.:_ -])/.test(raw) || raw === "sh") {
    return "exec";
  }
  if (/^(tickets?|whiteboard|todo|agenda|note|route|review|playbook)([/.:_]|$)/.test(norm) || /(^|[/.:_ -])(tickets?|whiteboard)($|[/.:_ -])/.test(raw)) {
    return "tickets";
  }
  if (/^(agent|mailbox|swarm|subagent)([/.:_]|$)/.test(norm) || /(^|[/.:_ -])(subagent|swarm|mailbox|spawn)($|[/.:_ -])/.test(raw)) {
    return "agent";
  }
  if (/^(git|worktree|rationale)([/.:_]|$)/.test(norm) || /^git[/.:_ -]/.test(raw)) {
    return "git";
  }
  return "file";
}

export function clamp(v: number, lo: number, hi: number): number { return v < lo ? lo : v > hi ? hi : v; }
export function lerp(a: number, b: number, t: number): number { return a + (b - a) * t; }
// Spawn butterfly rendering blends palette tones through mixRgb.
export function mixRgb(a: Rgb, b: Rgb, t: number): number[] {
  return [
    Math.round(lerp(a[0] ?? 0, b[0] ?? 0, t)),
    Math.round(lerp(a[1] ?? 0, b[1] ?? 0, t)),
    Math.round(lerp(a[2] ?? 0, b[2] ?? 0, t)),
  ];
}
export function rgba(rgb: Rgb, a: number): string {
  return "rgba(" + rgb[0] + "," + rgb[1] + "," + rgb[2] + "," + clamp(a, 0, 1).toFixed(3) + ")";
}

export interface HermiteSegment { p0: number[]; m0: number[]; p1: number[]; m1: number[] }
interface Point { x: number; y: number }

export function evalHermite2D(segs: readonly HermiteSegment[], s: number): Point {
  s = clamp(s, 0, 1);
  const n = segs.length;
  const scaled = s * n;
  const idx = Math.min(n - 1, Math.floor(scaled));
  const u = scaled - idx;
  const seg = segs[idx]!;
  const u2 = u * u, u3 = u2 * u;
  const h00 = 2 * u3 - 3 * u2 + 1;
  const h10 = u3 - 2 * u2 + u;
  const h01 = -2 * u3 + 3 * u2;
  const h11 = u3 - u2;
  return {
    x: h00 * seg.p0[0]! + h10 * seg.m0[0]! + h01 * seg.p1[0]! + h11 * seg.m1[0]!,
    y: h00 * seg.p0[1]! + h10 * seg.m0[1]! + h01 * seg.p1[1]! + h11 * seg.m1[1]!,
  };
}

function drawPaintBlob(ctx: Ctx, x: number, y: number, r: number, angle: number, stretch: number, col: Rgb, hi: Rgb, alpha: number, wobbleSeed: number): void {
  if (alpha <= 0.01 || r <= 0.4) return;
  ctx.save();
  ctx.translate(x, y);
  ctx.rotate(angle);
  const rx = r * stretch;
  const ry = r / Math.sqrt(Math.max(0.55, stretch));
  const grad = ctx.createRadialGradient(-rx * 0.24, -ry * 0.24, 0, 0, 0, Math.max(rx, ry) * 1.15);
  grad.addColorStop(0, rgba(hi, alpha * 0.96));
  grad.addColorStop(0.52, rgba(col, alpha * 0.94));
  grad.addColorStop(1, rgba(col, alpha * 0.42));
  ctx.fillStyle = grad;
  ctx.beginPath();
  const steps = 16;
  for (let i = 0; i <= steps; i++) {
    const th = (i / steps) * Math.PI * 2;
    const wob = 1 + 0.08 * Math.sin(th * 3 + wobbleSeed) + 0.05 * Math.cos(th * 5 - wobbleSeed * 1.4);
    const px = Math.cos(th) * rx * wob;
    const py = Math.sin(th) * ry * wob;
    if (i === 0) ctx.moveTo(px, py); else ctx.lineTo(px, py);
  }
  ctx.closePath();
  ctx.fill();
  ctx.beginPath();
  ctx.ellipse(-rx * 0.26, -ry * 0.22, rx * 0.28, ry * 0.20, -0.3, 0, Math.PI * 2);
  ctx.fillStyle = rgba(hi, alpha * 0.62);
  ctx.fill();
  ctx.restore();
}

function drawBrushTail(ctx: Ctx, points: readonly Point[], baseWidth: number, col: Rgb, hi: Rgb, alpha: number, wobbleAmp: number): void {
  if (points.length < 2 || alpha <= 0.01) return;
  const n = points.length;
  const left: Point[] = [], right: Point[] = [];
  for (let i = 0; i < n; i++) {
    const frac = i / (n - 1);
    const p = points[i]!;
    const p0 = points[Math.max(0, i - 1)]!;
    const p1 = points[Math.min(n - 1, i + 1)]!;
    const dx = p1.x - p0.x, dy = p1.y - p0.y;
    const len = Math.hypot(dx, dy) || 1;
    const nx = -dy / len, ny = dx / len;
    const w = baseWidth * Math.pow(frac, 0.78) * (1 - 0.16 * Math.sin(frac * Math.PI));
    const wb = wobbleAmp ? Math.sin(i * 1.7 + p.x * 0.12) * wobbleAmp : 0;
    left.push({ x: p.x + nx * (w + wb), y: p.y + ny * (w + wb) });
    right.push({ x: p.x - nx * (w - wb), y: p.y - ny * (w - wb) });
  }
  const head = points[n - 1]!, tail = points[0]!;
  const grad = ctx.createLinearGradient(tail.x, tail.y, head.x, head.y);
  grad.addColorStop(0, rgba(col, 0.02 * alpha));
  grad.addColorStop(0.55, rgba(col, 0.54 * alpha));
  grad.addColorStop(1, rgba(hi, 0.88 * alpha));
  ctx.save();
  ctx.beginPath();
  ctx.moveTo(left[0]!.x, left[0]!.y);
  for (let j = 1; j < n; j++) ctx.lineTo(left[j]!.x, left[j]!.y);
  for (let k = n - 1; k >= 0; k--) ctx.lineTo(right[k]!.x, right[k]!.y);
  ctx.closePath();
  ctx.fillStyle = grad;
  ctx.fill();
  ctx.restore();
}

function drawThinkingCloud(ctx: Ctx, x: number, y: number, tq: number, scale: number, alpha: number, pal: MotionPalette): void {
  if (alpha <= 0.01 || scale <= 0.05) return;
  const col = pal.thinking.rgb;
  const hi = pal.thinking.hi;
  const breath = 1 + 0.14 * Math.sin(tq * 2.1);
  const rOuter = 13.5 * breath * scale;
  const rMid = 8.8 * (1 + 0.10 * Math.cos(tq * 2.6 + 0.7)) * scale;
  const rCore = 4.8 * (1 + 0.08 * Math.sin(tq * 3.1 + 1.3)) * scale;

  const halo = ctx.createRadialGradient(x, y, 0, x, y, rOuter * 1.45);
  halo.addColorStop(0, rgba(hi, 0.24 * alpha));
  halo.addColorStop(0.55, rgba(col, 0.18 * alpha));
  halo.addColorStop(1, rgba(col, 0));
  ctx.fillStyle = halo;
  ctx.beginPath();
  ctx.arc(x, y, rOuter * 1.45, 0, Math.PI * 2);
  ctx.fill();

  drawPaintBlob(ctx, x + Math.sin(tq * 1.5) * 1.6 * scale, y + Math.cos(tq * 1.3) * 1.0 * scale, rMid, tq * 0.35, 1.08, col, hi, 0.54 * alpha, tq * 1.6);
  drawPaintBlob(ctx, x - Math.cos(tq * 1.9) * 1.0 * scale, y + Math.sin(tq * 1.7) * 0.8 * scale, rCore, -tq * 0.42, 1.04, col, hi, 0.88 * alpha, tq * 2.4 + 2.1);
}

// --- Engine state shapes -------------------------------------------------

interface Ink { rgb: Rgb; hi: Rgb; dur: number; width?: number; wave?: number }

export interface Arrival {
  id: number; kind: string; ink: Ink; t: number; seed: number; reverse: boolean; braid: boolean;
  visible: boolean; gone: boolean; left: number; width: number; x: number; y: number;
  badge: boolean; label: string; landed: boolean;
}
interface Impact { kind: "okring"; entry: Arrival | null; x: number; y: number; t: number; dur: number; fail?: boolean }
interface Popup { text: string; entry: Arrival | null; x: number; y: number; t: number; dur: number; hex: string; jitter?: boolean }
interface Particle { x: number; y: number; vx: number; vy: number; r: number; col: Rgb; age: number; life: number; grav?: number }
interface PopIn { t: number; dur: number; cloudCondense: boolean }

export interface ButterflyPathData { xs: number[]; ys: number[]; cum: number[]; len: number }
export interface ButterflyVariant { motion?: string; fan?: number }
export interface ButterflyFlutter { a1: number; f1: number; p1: number; a2: number; f2: number; p2: number }
export interface ButterflyWing { hz?: number; phase?: number; breathe?: number; flap?: number; jitter?: number; jitterHz?: number }
export interface ButterflyFlightSpec {
  dur: number; knots: number[][]; v: { motion: string; fan: number }; flutter: ButterflyFlutter; wing: ButterflyWing;
}
export interface Swoop {
  delay: number; dur: number; knots: number[][]; v: { motion: string; fan: number };
  flutter: ButterflyFlutter; wing: ButterflyWing; path: ButterflyPathData | null;
}
export interface SpawnFxState {
  id: number; count: number; hasTarget: boolean; t: number; dur: number; swoops: Swoop[]; pathKey: string;
  visible: boolean; gone: boolean; x: number; y: number; tx: number; ty: number; badgeIn: boolean;
}

/** Simulation state handed to MOTION_REGISTRY handlers. */
export interface MotionState {
  W: number; H: number; dpr: number;
  anchorX: number; anchorY: number; anchorVisible: boolean;
  runnerMode: ConvMotionRunnerMode;
  catId: string;
  runnerT: number;
  lastStepFrame: number;
  swayTrail: Point[];
  swayWeave: Point[];
  popIn: PopIn | null;
  arrivals: Arrival[];
  impacts: Impact[];
  popups: Popup[];
  drops: Particle[];
  motes: Particle[];
  spawnFx: SpawnFxState[];
  rng: Rng;
}

export interface MotionHandler {
  fps: number;
  category(toolName?: string): string;
  step(st: MotionState, dt: number, pal: MotionPalette): number | void;
  draw(ctx: Ctx, st: MotionState, pal: MotionPalette): void;
}

// Extensible motion registry: all #r-convlive live states share one canvas
// host and register their step/draw handlers here (future permwait /
// compacting states plug in without rewriting the loop).
export const MOTION_REGISTRY = {
  _handlers: Object.create(null) as Record<string, MotionHandler | undefined>,
  register(phase: string, handler: MotionHandler): void {
    if (!phase || !handler) return;
    this._handlers[phase] = handler;
  },
  get(phase: string): MotionHandler | null {
    return this._handlers[phase] || null;
  },
  list(): string[] {
    return Object.keys(this._handlers);
  },
};

MOTION_REGISTRY.register("thinking", {
  fps: STEP_FPS,
  category() { return "thinking"; },
  step(st, _dt, pal) {
    const tq = Math.floor(st.runnerT * STEP_FPS) / STEP_FPS;
    const stepIdx = Math.floor(st.runnerT * STEP_FPS);
    if (stepIdx !== st.lastStepFrame) {
      st.lastStepFrame = stepIdx;
      if (stepIdx % 4 === 0 && st.motes.length < 10) {
        const ang = st.rng() * Math.PI * 2;
        st.motes.push({
          x: st.anchorX + Math.cos(ang) * (4 + st.rng() * 6),
          y: st.anchorY + Math.sin(ang) * (2.5 + st.rng() * 3.5),
          vx: Math.cos(ang) * (4 + st.rng() * 6),
          vy: -6 - st.rng() * 8,
          r: 1.2 + st.rng() * 1.1,
          age: 0,
          life: 0.72 + st.rng() * 0.38,
          col: st.rng() > 0.45 ? pal.thinking.hi : pal.thinking.rgb,
        });
      }
    }
    return tq;
  },
  draw(ctx, st, pal) {
    const tq = Math.floor(st.runnerT * STEP_FPS) / STEP_FPS;
    drawThinkingCloud(ctx, st.anchorX, st.anchorY, tq, 1, 1, pal);
  },
});

MOTION_REGISTRY.register("tool", {
  fps: STEP_FPS,
  category(toolName) { return classifyTool(toolName); },
  step(st, _dt, pal) {
    const cat = paletteCategory(pal, st.catId);
    const amp = cat.swayAmp || 13.5;
    const omega = (2 * Math.PI) / SWAY_PERIOD;
    const stepIdx = Math.floor(st.runnerT * STEP_FPS);
    if (stepIdx !== st.lastStepFrame) {
      st.lastStepFrame = stepIdx;
      const tq = stepIdx / STEP_FPS;
      const rx = st.anchorX + amp * Math.sin(omega * tq);
      const ry = st.anchorY + 2.0 * (1 - Math.cos(2 * omega * tq));
      st.swayTrail.push({ x: rx, y: ry });
      if (st.swayTrail.length > 10) st.swayTrail.shift();

      if (cat.sway === "weave") {
        const wx = st.anchorX + amp * 0.85 * Math.sin(omega * tq - 0.55);
        const wy = st.anchorY - 3.0 * Math.sin(2 * omega * tq);
        st.swayWeave.push({ x: wx, y: wy });
        if (st.swayWeave.length > 9) st.swayWeave.shift();
      } else {
        st.swayWeave.length = 0;
      }

      if (cat.sway === "spark" && stepIdx % 3 === 0 && st.drops.length < 24) {
        const spAng = (st.rng() - 0.5) * 2.4 - Math.PI * 0.5;
        st.drops.push({
          x: rx, y: ry,
          vx: Math.cos(spAng) * (18 + st.rng() * 24),
          vy: Math.sin(spAng) * (14 + st.rng() * 22),
          r: 1.2 + st.rng() * 0.8,
          col: st.rng() > 0.4 ? cat.hi : cat.rgb,
          grav: 42, age: 0, life: 0.24 + st.rng() * 0.14,
        });
      }
    }
  },
  draw(ctx, st, pal) {
    const cat = paletteCategory(pal, st.catId);
    const amp = cat.swayAmp || 13.5;
    const omega = (2 * Math.PI) / SWAY_PERIOD;
    const tq = Math.floor(st.runnerT * STEP_FPS) / STEP_FPS;
    const rx = st.anchorX + amp * Math.sin(omega * tq);
    const ry = st.anchorY + 2.0 * (1 - Math.cos(2 * omega * tq));
    const vx = amp * omega * Math.cos(omega * tq);
    const vy = 4.0 * omega * Math.sin(2 * omega * tq);
    const ang = Math.atan2(vy, vx);
    const spd = Math.hypot(vx, vy);

    let popScale = 1.0;
    if (st.popIn) {
      const p = st.popIn;
      if (p.cloudCondense && p.t < 0.14) {
        const cu = p.t / 0.14;
        drawThinkingCloud(ctx, st.anchorX, st.anchorY, tq, 1 - 0.72 * cu, 1 - cu, pal);
      }
      const pt = p.cloudCondense ? Math.max(0, p.t - 0.08) : p.t;
      const pu = clamp(pt / p.dur, 0, 1);
      // Spring pop-in: 0 -> ~1.27 -> 0.94 -> 1.0
      popScale = pu >= 1 ? 1.0 : (1 - Math.exp(-9.5 * pu) * Math.cos(9.8 * pu) + 0.34 * Math.sin(Math.PI * pu) * Math.exp(-2.8 * pu));
      if (pu > 0 && pu < 1) {
        ctx.save();
        ctx.beginPath();
        ctx.arc(rx, ry, 5 + 14 * pu, 0, Math.PI * 2);
        ctx.strokeStyle = rgba(cat.rgb, (1 - pu) * 0.55);
        ctx.lineWidth = Math.max(0.7, 2.0 * (1 - pu));
        ctx.stroke();
        ctx.restore();
      }
    }

    if (cat.sway === "weave" && st.swayWeave.length >= 2) {
      drawBrushTail(ctx, st.swayWeave, 2.4 * popScale, cat.rgb, cat.hi, 0.55, 0.25);
    }
    if (st.swayTrail.length >= 2) {
      drawBrushTail(ctx, st.swayTrail, 3.6 * popScale, cat.rgb, cat.hi, 0.78, 0.2);
    }
    drawPaintBlob(ctx, rx, ry, 5.4 * popScale, ang, 1 + clamp(spd / 220, 0, 0.28), cat.rgb, cat.hi, 0.95, tq * 5.0);

    if (cat.sway === "orbit") {
      const oa = tq * 5.2;
      const ox2 = rx + Math.cos(oa) * 10.5 * popScale;
      const oy2 = ry + Math.sin(oa) * 5.2 * popScale;
      drawPaintBlob(ctx, ox2, oy2, 2.5 * popScale, oa, 1.12, cat.hi, cat.hi, 0.85, tq * 3.0);
    }
  },
});

// Each arrival has one target. Sample a tapered brush along the current
// curve so scroll can move the entire tail and landing together.
export const SUMI = {
  wb:    { rgb: [100, 123, 163], hi: [185, 201, 230], dur: 1.15, width: 14, wave: 7.5 },
  user:  { rgb: [109, 132, 173], hi: [182, 200, 232], dur: .68, width: 6.5, wave: 3.5 },
  lead:  { rgb: [122, 134, 156], hi: [204, 212, 224], dur: .68, width: 6.5, wave: 3.5 },
  spawn: { rgb: [124, 137, 166], hi: [193, 202, 219], dur: 1.48 },
  mail:  { rgb: [91, 110, 130], hi: [143, 159, 179], dur: .62, width: 2.6, wave: 2 },
  tool:  { rgb: [111, 117, 128], hi: [164, 173, 188], dur: 1.39 },
} satisfies Record<string, Ink>;

export function inkFor(kind: string): Ink {
  switch (kind) {
    case "wb": return SUMI.wb;
    case "user": return SUMI.user;
    case "lead": return SUMI.lead;
    case "spawn": return SUMI.spawn;
    case "mail": case "recv": case "send": return SUMI.mail;
    default: return SUMI.tool;
  }
}

/** True when an entry of this data-sumi kind paints the tool arc (which lands on a badge). */
export function isToolInk(kind: string): boolean {
  return inkFor(kind) === SUMI.tool;
}

export function paintSweep(ctx: Ctx, a: Arrival, ink: Ink): void {
  const wb = a.kind === "wb", mail = ink === SUMI.mail;
  const width = ink.width || 0, wave = ink.wave || 0;
  const u = Math.min(1, a.t / (wb ? 1.05 : ink.dur));
  const fade = Math.min(1, u / .18) * (1 - Math.pow(u, 1.6));
  const end = 1 - Math.pow(1 - Math.min(1, u / .68), 2.3);
  const points: Point[] = [];
  for (let i = 0; i <= 14; i++) {
    const f = lerp(Math.max(0, (u - .18) / .82), end, i / 14);
    const x = a.left + (a.reverse ? 1 - f : f) * a.width;
    const y = a.y + Math.sin(f * 6.6 + a.seed) * wave;
    points.push({ x, y });
  }
  const head = points[14]!;
  drawBrushTail(ctx, points, width, ink.rgb, ink.hi, fade * (wb ? .44 : mail ? .36 : .26), width * .13);
  drawPaintBlob(ctx, head.x, head.y, width + 1, .2, 1.36, ink.rgb, ink.hi, fade * (wb ? .48 : .32), u * 5);
  if (wb) {
    const b = a.t / ink.dur;
    drawPaintBlob(ctx, a.left + .22 * a.width, a.y, 26 + 34 * b, .3, 1.9,
      ink.rgb, ink.hi, .24 * Math.sin(Math.PI * b), a.seed + 2 * b);
  }
}

export function paintArc(ctx: Ctx, a: Arrival, ink: Ink, state: MotionState, pal: MotionPalette): void {
  const spawn = a.kind === "spawn", count = a.braid ? 3 : 1;
  const start = state.anchorVisible ? [state.anchorX, state.anchorY] : [28, state.H - 22];
  for (let i = 0; i < count; i++) {
    const u = (a.t - i * .045) / (spawn ? .56 : .44 + i * .03);
    if (u < 0 || u >= 1) continue;
    const spread = (i - (count - 1) / 2) * 55;
    const path: HermiteSegment[] = [{ p0: start, m0: spawn ? [140, -220] : [180 + spread, -190 - i * 28],
      p1: [a.x, a.y], m1: spawn ? [-160, -90] : [90, -110 + spread * .4] }];
    const tint: { rgb: Rgb; hi: Rgb } = i === 1 ? pal.ok : ink, points: Point[] = [];
    for (let j = 0; j <= 14; j++) {
      const f = lerp(Math.max(0, u - .44), u, j / 14);
      const pt = evalHermite2D(path, 1 - Math.pow(1 - f, 2.1));
      if (count > 1) pt.y += 6 * Math.sin(4 * Math.PI * f + i * 2.1) * Math.sin(Math.PI * f);
      points.push(pt);
    }
    const head = points[14]!, prev = points[13]!;
    drawBrushTail(ctx, points, spawn ? 4.4 : 2.9, tint.rgb, tint.hi, .86, .25);
    drawPaintBlob(ctx, head.x, head.y, spawn ? 5.6 : 3.6, Math.atan2(head.y - prev.y, head.x - prev.x),
      1.24, tint.rgb, tint.hi, .94, a.t * 14);
  }
  if (spawn && a.t >= .56) {
    const b = (a.t - .56) / .92, angle = a.seed + b * 6.9;
    const dx = Math.cos(angle) * (5 + 6 * b), dy = Math.sin(angle) * (5 + 6 * b);
    const alpha = Math.sin(Math.PI * b);
    drawPaintBlob(ctx, a.x + dx, a.y + dy, 6 + 4 * b, angle, 1.25, ink.rgb, ink.hi, .72 * alpha, b * 5);
    drawPaintBlob(ctx, a.x - dx, a.y - dy, 5 + 3 * b, -angle, 1.18, ink.hi, ink.rgb, .62 * alpha, 2 + b * 4);
  }
}
