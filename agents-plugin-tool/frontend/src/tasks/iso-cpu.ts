import {
  ageLabel, illuminate, label, line, loadStops, neon, surface, tint, trace,
  type Frontier, type Palette, type Row, type Surface,
} from "./charts.ts";
import type { Measurement } from "./contract.ts";
import { percent } from "./format.ts";
import { WINDOW_MS, type TaskHistory } from "./history.ts";

export type Projection = "iso" | "grid";
export interface Selection { core: number; ts: number }
interface CoreRow extends Row { top?: number }

const pad = (n: number) => String(n).padStart(2, "0");
const clamp = (n: number, last: number) => Math.max(0, Math.min(n, last));
const rounded = (v: Measurement) => v === null ? "—" : Math.round(v) + "%";

function color(c: Palette, value: Measurement): string {
  return value === null ? c.ink : value > 90 ? c.hot : value > 70 ? c.disk : value > 40 ? c.network : c.cpu;
}

function count(history: TaskHistory): number {
  return Math.min(512, history.live.at(-1)?.core_pct.length ?? 0);
}

// Only sample updates advance rank. Compare the same pair on successive ticks
// so one challenger cannot inherit another's lead when slots move.
export class CoreRanking {
  private ts: number | null = null;
  private previous: readonly Measurement[] = [];
  private slots: number[] = [];

  update(history: TaskHistory): readonly number[] {
    const ts = history.latestTs;
    const values = history.live.at(-1)?.core_pct ?? [];
    const sameTick = ts === this.ts;
    const reset = ts === null || this.ts === null || ts < this.ts;
    const incumbents = reset ? [] : this.slots.filter(i => values[i] != null);
    // A corrected snapshot can invalidate a core without advancing the clock.
    // Only refill vacancies in that case, never count it as another lead.
    if (sameTick && incumbents.length === this.slots.length) return this.slots;
    const next: number[] = [];
    const n = count(history);
    while (next.length < 3) {
      const incumbent = incumbents[0];
      let winner = incumbent;
      for (let i = 0; i < n; i++) {
        const v = values[i];
        if (v == null || next.includes(i)) continue;
        if (incumbent !== undefined) {
          const current = values[incumbent]!;
          if (sameTick || v <= current) continue;
          const prior = this.previous[i], priorIncumbent = this.previous[incumbent];
          const ledBefore = prior != null && priorIncumbent != null && prior > priorIncumbent;
          if (v < current + 3 && !ledBefore) continue;
        }
        if (winner === undefined || v > values[winner]! || (v === values[winner] && i < winner)) winner = i;
      }
      if (winner === undefined) break;
      next.push(winner);
      const index = incumbents.indexOf(winner);
      if (index >= 0) incumbents.splice(index, 1);
    }
    this.ts = ts;
    if (!sameTick) this.previous = values.slice(0, n);
    return this.slots = next;
  }
}

export function retained(history: TaskHistory, selection?: Selection): Selection | undefined {
  if (selection && selection.core < count(history) && history.live.some(p => p.ts === selection.ts)) return selection;
}

export function movePin(history: TaskHistory, key: string, active?: Selection): Selection | undefined {
  const n = count(history);
  if (!n || key === "Escape") return;
  const last = history.live.length - 1;
  const from = active ? history.live.findIndex(p => p.ts === active.ts) : last;
  const index = clamp((from < 0 ? last : from) + Number(key === "ArrowRight") - Number(key === "ArrowLeft"), last);
  const core = clamp((active?.core ?? 0) + Number(key === "ArrowUp") - Number(key === "ArrowDown"), n - 1);
  return { core, ts: history.live[index]!.ts };
}

export function coreRows(w: number, h: number, history: TaskHistory, mode: Projection): CoreRow[] {
  const n = count(history);
  if (mode === "grid") {
    // The 55px radio HUD and breathing room also fit the vertical total gauge.
    const area = w - 8 - 63;
    const cols = n <= 16 ? Math.min(n, 4) : n <= 32 ? 8 : Math.ceil(Math.sqrt(n * area / (h * 1.5)));
    const cw = area / cols, ch = (h - 6) / Math.ceil(n / cols);
    return Array.from({ length: n }, (_, i) => {
      const top = 3 + ch * Math.floor(i / cols);
      const dense = ch < 27 || cw < 24;
      return {
        x: 7 + cw * (i % cols), y: top + ch - (dense ? 2 : 5), top,
        dx: Math.max(1, cw - (dense ? 3 : 8)), dy: 0, height: Math.max(1, ch - (dense ? 4 : 21)),
      };
    });
  }

  // Time runs down-right, core index up-right. Leave the back ridge below the HUD.
  const depthX = w * .245, depthY = (h - 40) * .45;
  const dx = w - depthX - 84, dy = Math.max(22, (h - 40) * .15);
  const height = h - 40 - depthY - dy;
  return Array.from({ length: n }, (_, i) => {
    const t = i / Math.max(1, n - 1);
    return { x: 40 + depthX * t, y: h - 24 - dy - depthY * t, dx, dy, height };
  });
}

export function hit(history: TaskHistory, rows: CoreRow[], px: number, py: number): Selection | undefined {
  let found: Selection | undefined, closest = Infinity;
  for (const [core, row] of rows.entries()) {
    if (px < row.x - 4 || px > row.x + row.dx + 5) continue;
    if (row.top !== undefined && (py < row.top || py > row.y + 4)) continue;
    let distance = Infinity;
    let nearest;
    for (const point of history.live) {
      const d = Math.abs(px - row.x - history.x(point.ts, row.dx));
      if (d < distance) {
        nearest = point;
        distance = d;
      }
    }
    if (!nearest || distance > Math.max(6, row.dx * .05)) continue;
    const v = nearest.core_pct[core];
    if (v == null) continue;
    const base = row.y + history.x(nearest.ts, row.dy);
    const y = base - row.height * v / 100;
    if (row.top === undefined && (py > base + 10 || py < y - 16)) continue;
    const d = Math.hypot(distance, py - y);
    if (d < closest) {
      closest = d;
      found = { core, ts: nearest.ts };
    }
  }
  return found;
}

function grid(s: Surface, rows: CoreRow[], history: TaskHistory) {
  const { ctx, colors, w, h } = s;
  const total = history.aggregate.at(-1)?.cpu_pct ?? null;
  const center = w - 32, base = h - 24, bar = base - 41;
  ctx.fillStyle = colors.grid;
  ctx.fillRect(center - 6, 41, 12, bar);
  if (total !== null) {
    ctx.fillStyle = color(colors, total);
    ctx.fillRect(center - 6, base, 12, -bar * total / 100);
  }
  label(s, rounded(total), center, h - 12, "center", color(colors, total));
  const latest = history.live.at(-1);
  rows.forEach(({ x, top, y, dx }, i) => {
    const v = latest!.core_pct[i] ?? null;
    const dense = y - top! < 22 || dx < 16;
    ctx.fillStyle = colors.wash;
    ctx.beginPath();
    ctx.roundRect(x - 1, top!, dx + (dense ? 2 : 4), y - top! + (dense ? 1 : 2), dense ? 2 : 5);
    ctx.fill();
    if (!dense) {
      label(s, pad(i + 1), x + 3, top! + 9);
      if (dx >= 48) label(s, rounded(v), x + dx - 1, top! + 9, "right", color(colors, v));
    }
  });
}

function axes(s: Surface, rows: CoreRow[], badgeBottom: number, active?: Selection) {
  if (!rows.length) return;
  const first = rows[0]!, back = rows.at(-1)!;
  const { x, y, dx, dy, height } = first;
  for (const value of [0, 50, 100]) {
    const offset = value * height / 100;
    if (value !== 100 || y - offset > badgeBottom + 5) label(s, value + "%", 32, y - offset, "right");
    line(s, x, y - offset, back.x, back.y - offset);
    line(s, back.x, back.y - offset, back.x + dx, back.y + dy - offset);
  }
  line(s, x, y, x, y - height);
  line(s, back.x, back.y, back.x, back.y - height);
  const stride = dx < 230 ? 6 : 3;
  for (let i = 0; i <= 12; i++) {
    const time = dx * i / 12, slope = dy * i / 12;
    line(s, x + time, y + slope, back.x + time, back.y + slope);
    if (i % stride === 0) {
      const now = i === 12;
      label(s, ageLabel(s.tr, WINDOW_MS * (12 - i) / 12), x + time + (now ? 3 : 0), y + slope + 13,
        now ? "right" : "center", s.colors.ink, dx * stride / 12 - 3);
    }
  }
  const step = Math.max(1, Math.ceil(rows.length / (y - back.y < 56 ? 2 : 4)));
  const selected = active && rows[active.core];
  rows.forEach((r, i) => {
    if (i % Math.ceil(rows.length / 32) === 0) line(s, r.x, r.y, r.x + dx, r.y + dy);
    const show = i === 0 || i === rows.length - 1 || (i + 1) % step === 0;
    if (r === selected || (show && (!selected || Math.abs(r.y - selected.y) > 11))) {
      const ink = r === selected ? s.colors.network : s.colors.ink;
      const ex = r.x + dx, ey = r.y + dy;
      line(s, ex + 2.5, ey + 2, ex + 6, ey + 5, ink);
      label(s, s.tr("js.tasks.perf.core_short", pad(i + 1)), ex + 8, ey + 9, "left", ink, 34);
    }
  });
}

function guides(s: Surface, rows: CoreRow[]) {
  const front = rows[0]!, back = rows.at(-1)!;
  const x = back.x + back.dx;
  for (const value of [0, 50, 100]) {
    const offset = front.height * value / 100;
    const y = back.y + back.dy - offset;
    s.ctx.globalAlpha = (value === 50 ? .34 : .5) * .6;
    line(s, front.x + front.dx, front.y + front.dy - offset, x, y, s.colors.ink);
    s.ctx.globalAlpha = 1;
    if (value) label(s, String(value), x + 7, y);
  }
}

function badges(s: Surface, values: readonly Measurement[], top: readonly number[], y0: number) {
  const { ctx, colors } = s;
  top.forEach((core, i) => {
    const value = values[core];
    if (value == null) return;
    const x = 6, y = y0 + 16 * i, c = color(colors, value);
    ctx.fillStyle = tint(c, 17);
    ctx.beginPath();
    ctx.roundRect(x, y, 61, 14, 7);
    ctx.fill();
    label(s, s.tr("js.tasks.perf.core_short", pad(core + 1)), x + 7, y + 7.5, "left", colors.fg, 24);
    label(s, rounded(value), x + 55, y + 7.5, "right", `color-mix(in srgb, ${c} 82%, ${colors.fg})`, 24);
  });
}

// All iso ridges are translations of one another. Bake the time mask into
// their shared load paints, avoiding a scratch readback for every core.
function ridgePaint(s: Surface, row: Row, n: number, selected: boolean, masked: boolean) {
  const { ctx, colors, layers, scale } = s;
  const { dx, dy, height } = row;
  const iso = dy !== 0, slope = dy / dx;
  const x = masked ? 5 : row.x, y = masked ? 5 + height : row.y;
  const gradient = () => ctx.createLinearGradient(x, y, x + height * slope, y - height);
  const stroke = gradient();
  const fill = !iso || n <= 64 || selected ? gradient() : undefined;
  const area = iso ? 12 : 20;
  for (const [at, key] of loadStops) {
    const offset = at / 100 / (1 + slope ** 2);
    stroke.addColorStop(offset, colors[key]);
    fill?.addColorStop(offset, tint(colors[key], at === 0 ? 3 : selected ? 58 : n > 8 ? area : area * 1.75));
  }
  if (!masked) return { stroke, fill };

  const w = dx + 10, h = height + dy + 10;
  const g = surface(layers.scratch, w, h, scale, colors, s.tr, layers)!.ctx;
  const mask = g.createLinearGradient(x, 0, x + dx, 0);
  const old = selected ? 1 : .55;
  mask.addColorStop(0, "transparent");
  mask.addColorStop(.03, `rgba(0,0,0,${.1 * old})`);
  mask.addColorStop(.115, `rgba(0,0,0,${old})`);
  mask.addColorStop(.78, `rgba(0,0,0,${old})`);
  mask.addColorStop(1, "black");
  function maskedPaint(paint: CanvasGradient) {
    g.clearRect(0, 0, w, h);
    g.fillStyle = paint;
    g.fillRect(0, 0, w, h);
    g.globalCompositeOperation = "destination-in";
    g.fillStyle = mask;
    g.fillRect(0, 0, w, h);
    g.globalCompositeOperation = "source-over";
    return ctx.createPattern(layers.scratch, "no-repeat")!;
  }
  const outline = maskedPaint(stroke), wash = fill && maskedPaint(fill);
  return {
    stroke: outline, fill: wash,
    place(r: Row) {
      const matrix = { a: 1 / scale, d: 1 / scale, e: r.x - x, f: r.y - y };
      outline.setTransform(matrix);
      wash?.setTransform(matrix);
    },
  };
}

interface Tip {
  live: Frontier;
  strong: boolean;
  dim: boolean;
}

function neonCPU(s: Surface, rows: CoreRow[], tips: Tip[]) {
  const { ctx, lit, layers, scale } = s;
  const a = rows[0]!, b = rows.at(-1)!;
  const gap = rows.length === 1 ? Infinity : Math.hypot(b.x - a.x, b.y - a.y) / (rows.length - 1);
  const space = Math.max(.28, Math.min(1, gap / 9));
  // With no additive pass, source-over is associative. Paint the soft
  // strokes directly in the same order and skip the intermediate copy.
  const additive = lit.dark ? clamp((space - .28) / .4, 1) : 0;
  const g = additive ? surface(layers.glow, s.w, s.h, scale, s.colors, s.tr, layers)!.ctx : ctx;
  const lights = tips.sort((a, b) => Number(a.strong) - Number(b.strong)).map(({ live, strong, dim }) => {
    const size = strong ? 1 : space;
    const dot = strong ? 2.9 : gap >= 6 ? 2.6 : gap >= 3 ? 1.7 : 1.1;
    const light = neon(s, live, lit.ramp, 3.4 + 6.6 * size, strong ? 11 : 3.5 + 5.5 * size,
      1.1 + .7 * size, dot, .4 + .6 * size, .62);
    g.globalAlpha = dim ? .2 : 1;
    light.soft(g);
    return { light, dim };
  });
  g.globalAlpha = 1;
  if (additive) {
    for (const mode of ["source-over", "lighter"] as const) {
      ctx.globalAlpha = mode === "lighter" ? additive : 1 - additive;
      if (!ctx.globalAlpha) continue;
      ctx.globalCompositeOperation = mode;
      ctx.drawImage(layers.glow, 0, 0, layers.glow.width / scale, layers.glow.height / scale);
    }
    ctx.globalCompositeOperation = "source-over";
  }
  for (const { light, dim } of lights) {
    ctx.globalAlpha = dim ? .2 : 1;
    light.crisp();
  }
  for (const { light, dim } of lights) {
    ctx.globalAlpha = dim ? .4 : 1;
    light.dot();
  }
  ctx.globalAlpha = 1;
}

export function drawCPU(s: Surface, history: TaskHistory, rows: CoreRow[], mode: Projection,
  active: Selection | undefined, pinned: boolean, top: readonly number[], badgeY: number) {
  const iso = mode === "iso", n = rows.length;
  if (iso) axes(s, rows, badgeY + top.length * 16 - 2, active);
  else grid(s, rows, history);
  const values = history.live.at(-1)?.core_pct ?? [];
  const tips: Tip[] = [];
  let shared: ReturnType<typeof ridgePaint> | undefined;
  function draw(i: number) {
    const row = rows[i]!;
    const strong = i === active?.core || (top.includes(i) && (values[i] ?? 0) > 70);
    const masked = iso && (n <= 64 || strong);
    const selected = i === active?.core, crowded = iso && n > 64;
    const paint = masked && !selected
      ? shared ??= ridgePaint(s, row, n, false, true)
      : ridgePaint(s, row, n, selected, masked);
    paint.place?.(row);
    const opacity = crowded ? 64 / n : iso ? 1 : .72;
    s.ctx.globalAlpha = selected ? 1 : opacity * (active ? .28 : 1);
    const live = trace(s.ctx, history, row, history.live, p => p.core_pct[i] ?? null, 100, paint.stroke, paint.fill,
      selected ? 2.5 : n > 8 ? 1.1 : 1.6, selected ? .25 : crowded ? 0 : .105);
    s.ctx.globalAlpha = 1;
    if (live && (masked || (!iso && row.y - row.top! >= 22 && row.dx >= 30))) {
      tips.push({ live, strong, dim: !!active && !strong });
    }
  }
  for (let i = n - 1; i >= 0; i--) if (i !== active?.core) draw(i);
  if (active) draw(active.core);
  if (iso && n) {
    guides(s, rows);
    if (tips.length) neonCPU(s, rows, tips);
    badges(s, values, top, badgeY);
  } else {
    for (const { live, dim } of tips) {
      s.ctx.globalAlpha = dim ? .4 : 1;
      illuminate(s.ctx, neon(s, live, s.lit.ramp, 6, 6.5, 1.6, 1.9));
    }
    s.ctx.globalAlpha = 1;
  }
  if (!active) return;
  const { core, ts } = active;
  const row = rows[core]!;
  const value = history.live.find(p => p.ts === ts)?.core_pct[core] ?? null;
  const x = row.x + history.x(ts, row.dx);
  const base = row.y + history.x(ts, row.dy);
  let y = base;
  if (value !== null) {
    y -= row.height * value / 100;
    line(s, x, y, x, base, s.colors.ink);
    s.ctx.fillStyle = color(s.colors, value);
    s.ctx.beginPath();
    s.ctx.arc(x, y, 3.5, 0, Math.PI * 2);
    s.ctx.fill();
  }
  let peak: Measurement = null;
  for (const p of history.live) {
    const v = p.core_pct[core];
    if (v != null && (peak === null || v > peak)) peak = v;
  }
  const text = [
    s.tr("js.tasks.perf.core", pad(core + 1)), percent(value), s.tr("js.tasks.perf.peak", rounded(peak)),
    ageLabel(s.tr, history.age(ts)), pinned ? s.tr("js.tasks.perf.pinned") : "",
  ].filter(Boolean).join(" · ");
  return { x, y, text };
}
