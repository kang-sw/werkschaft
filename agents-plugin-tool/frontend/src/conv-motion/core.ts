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

export const STEP_FPS = 15;
const SWAY_PERIOD = 1.68;
export const DEFAULT_STALE_MS = 90000; // wslive.StaleAfterBeats (3) * HeartbeatInterval (30s)
const MONO_FONT = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";

type Ctx = ConvMotionContext2D;
type Rgb = readonly number[];
type Rng = () => number;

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

function paletteCategory(pal: MotionPalette, id: string): MotionCategory {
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

function clamp(v: number, lo: number, hi: number): number { return v < lo ? lo : v > hi ? hi : v; }
function lerp(a: number, b: number, t: number): number { return a + (b - a) * t; }
// Spawn butterfly rendering blends palette tones through mixRgb.
function mixRgb(a: Rgb, b: Rgb, t: number): number[] {
  return [
    Math.round(lerp(a[0] ?? 0, b[0] ?? 0, t)),
    Math.round(lerp(a[1] ?? 0, b[1] ?? 0, t)),
    Math.round(lerp(a[2] ?? 0, b[2] ?? 0, t)),
  ];
}
function rgba(rgb: Rgb, a: number): string {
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

interface Arrival {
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
interface Swoop {
  delay: number; dur: number; knots: number[][]; v: { motion: string; fan: number };
  flutter: ButterflyFlutter; wing: ButterflyWing; path: ButterflyPathData | null;
}
interface SpawnFxState {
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
const SUMI = {
  wb:    { rgb: [100, 123, 163], hi: [185, 201, 230], dur: 1.15, width: 14, wave: 7.5 },
  user:  { rgb: [109, 132, 173], hi: [182, 200, 232], dur: .68, width: 6.5, wave: 3.5 },
  lead:  { rgb: [122, 134, 156], hi: [204, 212, 224], dur: .68, width: 6.5, wave: 3.5 },
  spawn: { rgb: [124, 137, 166], hi: [193, 202, 219], dur: 1.48 },
  mail:  { rgb: [91, 110, 130], hi: [143, 159, 179], dur: .62, width: 2.6, wave: 2 },
  tool:  { rgb: [111, 117, 128], hi: [164, 173, 188], dur: 1.39 },
} satisfies Record<string, Ink>;

function inkFor(kind: string): Ink {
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

function paintSweep(ctx: Ctx, a: Arrival, ink: Ink): void {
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

function paintArc(ctx: Ctx, a: Arrival, ink: Ink, state: MotionState, pal: MotionPalette): void {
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

// --- Butterfly spawn swoop (pure geometry/timing; exported for tests) ---
// Each spawned agent flies from the row's robot badge into #sbadge along
// one of four trajectories (SPAWN_MOTIONS), drawn from a shuffled bag.
export const BUTTERFLY_DUR = 1.5;
export const BUTTERFLY_MAX = 4;
export const BUTTERFLY_LAND = .4;
// Largest launch-ring radius (px); anchors keep this clearance from the
// canvas edges.
export const SPAWN_RING_MAX = 26;
// Butterfly silhouette in unit body space (head toward -y, right wings
// toward +x, mirrored for the left): one closed cubic-bezier outline per
// wing, [x0, y0, (c1x, c1y, c2x, c2y, x, y) x2]. Forewings are the large
// pointed upper pair, hindwings the smaller rounded lower pair; their
// roots meet at the body, so the notch between them reads at any flap.
export const BFLY_FORE = [.06, -.12, .26, -.92, .98, -1.1, 1.02, -.62, 1.05, -.3, .62, -.02, .07, .04];
export const BFLY_HIND = [.07, .1, .55, .02, .86, .36, .66, .74, .5, .98, .2, .86, .05, .42];
// Farthest unit-space reach of any control point (wingtips, antennae).
const BFLY_EXTENT = 1.5;
// Half-wingspan in px at full size.
const BFLY_SIZE = 7.5;
// Wing-beat phase in cycles at tau seconds into a flight: the flight's
// own flap rate with a slow phase wobble, so the cadence never ticks
// like a metronome and no two butterflies beat in sync.
export function butterflyBeat(tau: number, wing?: ButterflyWing | null): number {
  const w = wing || {}, ph = w.phase || 0;
  return tau * (w.flap || 6.2) + ph / (Math.PI * 2) + (w.jitter || 0) * Math.sin(Math.PI * 2 * (w.jitterHz || 1.3) * tau + ph);
}
// Apparent wing width (0.18..1) at a beat phase in cycles: a quick
// accelerating downstroke folds the wings in the first 34% of a cycle,
// then a slower eased upstroke spreads them again (not a sine).
export function butterflyWingFlap(beat: number): number {
  const p = beat - Math.floor(beat);
  let k: number;
  if (p < .34) {
    k = Math.pow(p / .34, 1.6);
  } else {
    const r = (p - .34) / .66;
    k = 1 - r * r * (3 - 2 * r);
  }
  return 1 - .82 * k;
}
// Monotone cubic Hermite knots [u, progress, slope]: quick lift-off
// (0..0.30), buoyant hover around the loop crest (0.30..0.62), and an
// accelerating dive (0.62..1). Every segment meets the Fritsch-Carlson
// bound, so progress never runs backwards.
const BUTTERFLY_KNOTS = [[0, 0, 2], [.3, .42, .9], [.62, .66, .45], [1, 1, 1.7]];
export function butterflyTime(u: number, knots?: readonly (readonly number[])[] | null): number {
  const K = knots || BUTTERFLY_KNOTS;
  u = u <= 0 ? 0 : u >= 1 ? 1 : u;
  for (let i = 0; i < K.length - 1; i++) {
    const a = K[i]!, b = K[i + 1]!;
    const a0 = a[0]!, a1 = a[1]!, a2 = a[2]!, b0 = b[0]!, b1 = b[1]!, b2 = b[2]!;
    if (u > b0) continue;
    const h = b0 - a0, t = (u - a0) / h, t2 = t * t, t3 = t2 * t;
    return (2 * t3 - 3 * t2 + 1) * a1 + (t3 - 2 * t2 + t) * h * a2 + (-2 * t3 + 3 * t2) * b1 + (t3 - t2) * h * b2;
  }
  return 1;
}
// Butterfly trajectories, in bag order: M1 Flutter Rise, M2 Silk Glide,
// M3 Spiral Lift, M4 Breeze Hop.
export const SPAWN_MOTIONS: readonly string[] = Object.freeze(["m1", "m2", "m3", "m4"]);
// A Fisher-Yates permutation of SPAWN_MOTIONS (rng defaults to
// Math.random). Motions in avoid sink behind every other motion, so
// the bag never opens with one of them: avoid=[last] never repeats the
// previous flight, and a flock's own motions stay out of the slots its
// remaining butterflies draw next.
export function shuffleMotionBag(rng?: Rng | null, avoid?: readonly string[] | null): string[] {
  const r = typeof rng === "function" ? rng : Math.random;
  const bag = SPAWN_MOTIONS.slice(), skip = Array.isArray(avoid) ? avoid : [];
  for (let i = bag.length - 1; i > 0; i--) {
    let j = Math.floor(r() * (i + 1));
    if (j > i) j = i;
    const t = bag[i]!; bag[i] = bag[j]!; bag[j] = t;
  }
  for (let k = 0; k < bag.length; k++) {
    if (skip.indexOf(bag[k]!) < 0) continue;
    let m = k + 1;
    while (m < bag.length && skip.indexOf(bag[m]!) >= 0) m++;
    if (m >= bag.length) break;
    const s = bag[k]!; bag[k] = bag[m]!; bag[m] = s;
  }
  return bag;
}
// Catmull-Rom control points of a trajectory in a chord frame: s runs
// along start->target, h along the upward chord normal; fan offsets
// later butterflies of a multi-spawn so a flock never shares a line.
function motionCtrl(m: string | undefined, sx: number, sy: number, ex: number, ey: number, v: ButterflyVariant): number[][] | null {
  const dx = ex - sx, dy = ey - sy, L = Math.hypot(dx, dy);
  if (m === undefined || SPAWN_MOTIONS.indexOf(m) < 0 || !(L > 1)) return null;
  const ux = dx / L, uy = dy / L;
  let nx = -uy, ny = ux;
  if (ny > 0 || (ny === 0 && nx < 0)) { nx = -nx; ny = -ny; }
  const fan = v.fan || 0;
  const P = (s: number, h: number) => [sx + ux * s * L + nx * h, sy + uy * s * L + ny * h];
  const Q = (along: number, h: number) => [sx + ux * along + nx * h, sy + uy * along + ny * h];
  let a: number;
  if (m === "m1") {
    // Flutter Rise: lifts off the icon, crests, crosses the chord and
    // eases back up into the target (an S), plus a lateral weave.
    a = clamp(L * .16, 22, 80);
    return [P(0, 0), P(.05, a * .55 + fan * .4), P(.27, a + fan), P(.5, a * .2 + fan * .5), P(.74, -a * .32 + fan * .3), P(.92, -a * .1), P(1, 0)];
  }
  if (m === "m2") {
    // Silk Glide: one clean sweeping arc with a soft landing flare.
    a = clamp(L * .2, 26, 110);
    return [P(0, 0), P(.28, a * .8 + fan), P(.6, a * .8 + fan * .6), P(.88, a * .26 + fan * .2), P(1, 0)];
  }
  if (m === "m3") {
    // Spiral Lift: a small takeoff loop over the icon, then a crisp
    // upward arc darting to the target.
    const r = clamp(L * .05, 9, 16);
    a = clamp(L * .22, 30, 110);
    return [Q(0, 0), Q(r * 1.2, r * .9), Q(r * .4, r * 2.4), Q(-r * .9, r * 1.6), Q(-r * .3, r * .5), Q(r * 1.5, r * 1.2 + fan * .3), P(.45, a + fan), P(.8, a * .55 + fan * .5), P(1, 0)];
  }
  // m4 Breeze Hop: a quick low hop that never lingers over text.
  a = clamp(L * .07, 8, 26);
  return [P(0, 0), P(.3, a * .9 + fan * .5), P(.66, a + fan * .4), P(1, 0)];
}
// g: { x, y, tx, ty, bw, bh } start/end in canvas px; v: { motion, fan }
// from butterflyFlight. Returns an arc-length table of points kept
// inside the canvas; a degenerate chord flies straight.
export function butterflyPath(g: { x: number; y: number; tx: number; ty: number; bw?: number; bh?: number }, v?: ButterflyVariant | null): ButterflyPathData {
  const variant = v || {};
  const W = Math.max(40, g.bw || 0), H = Math.max(40, g.bh || 0), pad = 10;
  const sx = clamp(g.x, pad, W - pad), sy = clamp(g.y, pad, H - pad);
  const ex = clamp(g.tx, pad, W - pad), ey = clamp(g.ty, pad, H - pad);
  const ctrl = motionCtrl(variant.motion, sx, sy, ex, ey, variant) || [[sx, sy], [ex, ey]];
  const xs: number[] = [], ys: number[] = [], cum = [0], per = 12;
  for (let i = 0; i < ctrl.length - 1; i++) {
    const p0 = ctrl[Math.max(0, i - 1)]!, p1 = ctrl[i]!, p2 = ctrl[i + 1]!, p3 = ctrl[Math.min(ctrl.length - 1, i + 2)]!;
    const [x0 = 0, y0 = 0] = p0, [x1 = 0, y1 = 0] = p1, [x2 = 0, y2 = 0] = p2, [x3 = 0, y3 = 0] = p3;
    for (let k = 0; k < per; k++) {
      const t = k / per, t2 = t * t, t3 = t2 * t;
      const bx = .5 * (2 * x1 + (-x0 + x2) * t + (2 * x0 - 5 * x1 + 4 * x2 - x3) * t2 + (-x0 + 3 * x1 - 3 * x2 + x3) * t3);
      const by = .5 * (2 * y1 + (-y0 + y2) * t + (2 * y0 - 5 * y1 + 4 * y2 - y3) * t2 + (-y0 + 3 * y1 - 3 * y2 + y3) * t3);
      xs.push(clamp(bx, pad, W - pad));
      ys.push(clamp(by, pad, H - pad));
    }
  }
  xs.push(ex); ys.push(ey);
  for (let j = 1; j < xs.length; j++) cum.push(cum[j - 1]! + Math.hypot(xs[j]! - xs[j - 1]!, ys[j]! - ys[j - 1]!));
  return { xs, ys, cum, len: cum[cum.length - 1] || 0 };
}
// One randomized flight along trajectory motion (an unknown motion
// flies M1): duration, pacing (monotone Hermite knots), flock fan,
// flutter harmonics and wing rhythm. rng defaults to Math.random;
// i > 0 fans later butterflies of a flock.
export function butterflyFlight(rng: Rng | null | undefined, i: number, motion: string): ButterflyFlightSpec {
  const r = typeof rng === "function" ? rng : Math.random;
  const pick = (lo: number, hi: number) => lo + (hi - lo) * r();
  return motionFlight(SPAWN_MOTIONS.indexOf(motion) >= 0 ? motion : "m1", i, pick);
}
// Per-trajectory flight specs (see motionCtrl). Every knot table stays
// inside the Fritsch-Carlson bound, so progress is monotone.
function motionFlight(m: string, i: number, pick: (lo: number, hi: number) => number): ButterflyFlightSpec {
  const side = i ? (i % 2 ? 1 : -1) * Math.ceil(i / 2) : 0;
  const spec = m === "m1"
    ? { dur: [1.15, 1.3], knots: [[0, 0, 1.2], [.5, .52, 1.05], [1, 1, .8]], a1: [3.5, 6], f1: [2.2, 3.2], a2: [1, 2], f2: [4, 5.5], flap: [5.5, 6.5] }
    : m === "m2"
    ? { dur: [1, 1.15], knots: [[0, 0, 2.2], [.55, .8, .7], [1, 1, .25]], a1: [.5, 1.1], f1: [1.2, 1.8], a2: [.2, .5], f2: [2.5, 3.5], flap: [4.6, 5.4] }
    : m === "m3"
    ? { dur: [1.2, 1.35], knots: [[0, 0, 1.6], [.38, .4, .75], [1, 1, 1.4]], a1: [1, 2], f1: [1.6, 2.4], a2: [.4, 1], f2: [3.2, 4.2], flap: [6.5, 7.5] }
    : { dur: [.48, .55], knots: [[0, 0, 1.5], [1, 1, .6]], a1: [.4, .8], f1: [1, 1.4], a2: [.1, .3], f2: [2, 2.6], flap: null };
  const range = (pair: number[]) => pick(pair[0]!, pair[1]!);
  const dur = range(spec.dur);
  return {
    dur,
    knots: spec.knots,
    v: { motion: m, fan: side * pick(12, 18) },
    flutter: { a1: range(spec.a1), f1: range(spec.f1), p1: pick(0, 6.283), a2: range(spec.a2), f2: range(spec.f2), p2: pick(0, 6.283) },
    // Breeze Hop beats exactly twice per flight with no wobble.
    wing: { hz: pick(8.5, 11.5), phase: pick(0, 6.283), breathe: pick(.4, .9), flap: spec.flap ? range(spec.flap) : 2 / dur, jitter: spec.flap ? pick(.04, .1) : 0, jitterHz: pick(.9, 1.8) },
  };
}
// Gap before the next butterfly of a multi-spawn: a tight 75-90ms
// stagger.
export function butterflyGap(rng?: Rng | null): number {
  const r = typeof rng === "function" ? rng : Math.random;
  return .075 + .015 * r();
}
export interface ButterflyPoint { x: number; y: number; ax: number; ay: number }
// butterflyPoint plus an air-drift offset along the normal: two
// incommensurate sines enveloped by sin(pi*s)^1.4, so launch and
// landing stay exact.
export function flutterPoint(path: ButterflyPathData, s: number, fl?: ButterflyFlutter | null): ButterflyPoint {
  const p = butterflyPoint(path, s);
  if (!fl) return p;
  const env = Math.pow(Math.sin(Math.PI * clamp(s, 0, 1)), 1.4);
  const off = env * (fl.a1 * Math.sin(Math.PI * 2 * fl.f1 * s + fl.p1) + fl.a2 * Math.sin(Math.PI * 2 * fl.f2 * s + fl.p2));
  p.x += -p.ay * off;
  p.y += p.ax * off;
  return p;
}
// Point and unit tangent at arc-length fraction s of a butterflyPath.
export function butterflyPoint(path: ButterflyPathData, s: number): ButterflyPoint {
  const n = path.xs.length, target = clamp(s, 0, 1) * path.len;
  let lo = 0, hi = n - 1;
  while (hi - lo > 1) {
    const mid = (lo + hi) >> 1;
    if (path.cum[mid]! < target) lo = mid; else hi = mid;
  }
  const cl = path.cum[lo]!, seg = path.cum[hi]! - cl, f = seg > 0 ? (target - cl) / seg : 0;
  const xl = path.xs[lo]!, yl = path.ys[lo]!;
  const dx = path.xs[hi]! - xl, dy = path.ys[hi]! - yl, dl = Math.hypot(dx, dy) || 1;
  return { x: xl + dx * f, y: yl + dy * f, ax: dx / dl, ay: dy / dl };
}

function easeOut(u: number): number { return 1 - Math.pow(1 - clamp(u, 0, 1), 3); }
// Light theme neon keeps darker, saturated edges and a fainter halo so
// the butterfly does not wash out on a pale surface.
interface WingColors {
  edge: Rgb; hindEdge: Rgb; fill: Rgb; hindFill: Rgb; glow: Rgb; body: Rgb; core: Rgb;
  glowAlpha: number; glowWidth: number; fillAlpha: number; edgeWidth: number;
}
interface SpawnColors { violet: Rgb; blue: Rgb; hi: Rgb; spark: Rgb; wing: WingColors }
const SPAWN_COLORS: { light: SpawnColors; dark: SpawnColors } = {
  light: {
    violet: [98, 86, 214], blue: [45, 105, 214], hi: [176, 164, 250], spark: [190, 112, 32],
    wing: {
      edge: [74, 32, 196], hindEdge: [176, 20, 124], fill: [124, 92, 246], hindFill: [214, 92, 196],
      glow: [92, 60, 230], body: [36, 22, 84], core: [124, 92, 246],
      glowAlpha: .2, glowWidth: 3, fillAlpha: .3, edgeWidth: 1.25,
    },
  },
  dark: {
    violet: [168, 152, 255], blue: [112, 172, 255], hi: [232, 226, 255], spark: [255, 204, 128],
    wing: {
      edge: [118, 240, 255], hindEdge: [255, 128, 236], fill: [150, 128, 255], hindFill: [214, 120, 255],
      glow: [150, 200, 255], body: [244, 240, 255], core: [255, 255, 255],
      glowAlpha: .3, glowWidth: 3.6, fillAlpha: .38, edgeWidth: 1.1,
    },
  },
};
function ringAt(c: Ctx, x: number, y: number, r: number, width: number, col: Rgb, alpha: number): void {
  if (alpha <= .01 || r <= 0) return;
  c.beginPath();
  c.arc(x, y, r, 0, Math.PI * 2);
  c.lineWidth = width;
  c.strokeStyle = rgba(col, alpha);
  c.stroke();
}
function dotAt(c: Ctx, x: number, y: number, r: number, col: Rgb, alpha: number): void {
  if (alpha <= .01 || r <= 0) return;
  c.beginPath();
  c.arc(x, y, r, 0, Math.PI * 2);
  c.fillStyle = rgba(col, alpha);
  c.fill();
}
interface SwoopTone { tail: Rgb; lead: Rgb; head: Rgb; alpha: number }
function swoopTone(colors: SpawnColors): SwoopTone {
  return { tail: colors.violet, lead: colors.blue, head: colors.hi, alpha: .62 };
}
// Traces one wing outline (a BFLY_* shape) of a butterfly centered at
// (cx, cy) heading along the unit vector (ax, ay). Unit-space x spans
// the wing normal (-ay, ax), scaled by side (+1/-1) and the flap's
// apparent width; -y runs along the heading. Affine, so transformed
// bezier control points trace the exact transformed outline.
function traceWing(c: Ctx, shape: readonly number[], side: number, flap: number, S: number, cx: number, cy: number, ax: number, ay: number): void {
  const kx = side * flap * S, nx = -ay, ny = ax;
  const at = (i: number) => shape[i]!;
  c.moveTo(cx + at(0) * kx * nx - at(1) * S * ax, cy + at(0) * kx * ny - at(1) * S * ay);
  for (let i = 2; i + 5 < shape.length; i += 6) {
    c.bezierCurveTo(
      cx + at(i) * kx * nx - at(i + 1) * S * ax, cy + at(i) * kx * ny - at(i + 1) * S * ay,
      cx + at(i + 2) * kx * nx - at(i + 3) * S * ax, cy + at(i + 2) * kx * ny - at(i + 3) * S * ay,
      cx + at(i + 4) * kx * nx - at(i + 5) * S * ax, cy + at(i + 4) * kx * ny - at(i + 5) * S * ay);
  }
  c.closePath();
}
// One fluttering neon butterfly: a soft halo stroke under every wing,
// filled forewings and hindwings with crisp edge strokes in two neon
// tones, then the body, antennae and a bright thorax core. flap and
// hindFlap are apparent wing widths (0..1] around the body axis.
function drawButterfly(c: Ctx, cx: number, cy: number, ax: number, ay: number, S: number, flap: number, hindFlap: number, wing: WingColors, A: number): void {
  if (A <= .01 || S <= 0) return;
  c.lineJoin = "round";
  c.beginPath();
  traceWing(c, BFLY_FORE, 1, flap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_FORE, -1, flap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_HIND, 1, hindFlap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_HIND, -1, hindFlap, S, cx, cy, ax, ay);
  c.lineWidth = wing.glowWidth;
  c.strokeStyle = rgba(wing.glow, wing.glowAlpha * A);
  c.stroke();

  c.beginPath();
  traceWing(c, BFLY_FORE, 1, flap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_FORE, -1, flap, S, cx, cy, ax, ay);
  c.fillStyle = rgba(wing.fill, wing.fillAlpha * A);
  c.fill();
  c.lineWidth = wing.edgeWidth;
  c.strokeStyle = rgba(wing.edge, .95 * A);
  c.stroke();

  c.beginPath();
  traceWing(c, BFLY_HIND, 1, hindFlap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_HIND, -1, hindFlap, S, cx, cy, ax, ay);
  c.fillStyle = rgba(wing.hindFill, wing.fillAlpha * A);
  c.fill();
  c.lineWidth = wing.edgeWidth;
  c.strokeStyle = rgba(wing.hindEdge, .92 * A);
  c.stroke();

  // Body along the heading, antennae curling forward from the head.
  const nx = -ay, ny = ax, hx = cx + ax * .78 * S, hy = cy + ay * .78 * S;
  c.beginPath();
  c.moveTo(hx, hy);
  c.lineTo(cx - ax * .9 * S, cy - ay * .9 * S);
  c.lineWidth = 1.6;
  c.strokeStyle = rgba(wing.body, .95 * A);
  c.stroke();
  c.beginPath();
  for (let side = -1; side <= 1; side += 2) {
    c.moveTo(hx, hy);
    c.quadraticCurveTo(
      cx + nx * side * .08 * S + ax * 1.22 * S, cy + ny * side * .08 * S + ay * 1.22 * S,
      cx + nx * side * .36 * S + ax * 1.36 * S, cy + ny * side * .36 * S + ay * 1.36 * S);
  }
  c.lineWidth = .8;
  c.strokeStyle = rgba(wing.edge, .85 * A);
  c.stroke();
  dotAt(c, cx + ax * .2 * S, cy + ay * .2 * S, 1.3, wing.core, .9 * A);
}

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
