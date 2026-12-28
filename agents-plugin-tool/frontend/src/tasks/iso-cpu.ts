import { ageLabel, label, line, tint, trace, type Palette, type Row, type Surface } from "./charts.ts";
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

function axes(s: Surface, rows: CoreRow[], active?: Selection) {
  if (!rows.length) return;
  const first = rows[0]!, back = rows.at(-1)!;
  const { x, y, dx, dy, height } = first;
  for (const value of [0, 50, 100]) {
    const offset = value * height / 100;
    label(s, value + "%", 32, y - offset, "right");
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
      label(s, ageLabel(s.tr, WINDOW_MS * (12 - i) / 12), x + time, y + slope + 13, "center", s.colors.ink, dx * stride / 12 - 3);
    }
  }
  const step = Math.max(1, Math.ceil(rows.length / (y - back.y < 56 ? 2 : 4)));
  const selected = active && rows[active.core];
  rows.forEach((r, i) => {
    if (i % Math.ceil(rows.length / 32) === 0) line(s, r.x, r.y, r.x + dx, r.y + dy);
    const show = i === 0 || i === rows.length - 1 || (i + 1) % step === 0;
    if (r === selected || (show && (!selected || Math.abs(r.y - selected.y) > 11))) {
      label(s, s.tr("js.tasks.perf.core_short", pad(i + 1)), r.x + dx + 9, r.y + dy, "left",
        r === selected ? s.colors.network : s.colors.ink, 34);
    }
  });
}

function ridge(s: Surface, history: TaskHistory, row: Row, i: number, n: number, active?: Selection) {
  const { ctx, colors } = s;
  const { x, y, dx, dy, height } = row;
  const selected = i === active?.core;
  const crowded = n > 64 && dy !== 0;
  const slope = dy / dx;
  const gradient = () => ctx.createLinearGradient(x, y, x + height * slope, y - height);
  const stroke = gradient();
  const fill = !crowded || selected ? gradient() : undefined;
  // Keep threshold bands parallel to the sloping floor.
  const stops = [
    [0, colors.cpu], [.36, colors.cpu], [.67, colors.network], [.70, colors.network],
    [.705, colors.disk], [.90, colors.disk], [.905, colors.hot], [1, colors.hot],
  ] as const;
  for (const [at, c] of stops) {
    const offset = at / (1 + slope ** 2);
    stroke.addColorStop(offset, c);
    fill?.addColorStop(offset, tint(c, at === 0 ? 3 : selected ? 58 : n > 8 ? 20 : 35));
  }
  const opacity = crowded ? Math.min(1, 64 / n) : 1;
  ctx.globalAlpha = selected ? 1 : opacity * (active ? .28 : 1);
  trace(ctx, history, row, history.live, p => p.core_pct[i] ?? null, 100, stroke, fill,
    selected ? 2.5 : n > 8 ? 1.1 : 1.6, selected ? .25 : crowded ? 0 : .105);
  ctx.globalAlpha = 1;
}

export function drawCPU(s: Surface, history: TaskHistory, rows: CoreRow[], mode: Projection,
  active: Selection | undefined, pinned: boolean) {
  if (mode === "grid") grid(s, rows, history);
  else axes(s, rows, active);
  for (let i = rows.length - 1; i >= 0; i--) {
    if (i !== active?.core) ridge(s, history, rows[i]!, i, rows.length, active);
  }
  if (!active) return;
  const { core, ts } = active;
  const row = rows[core]!;
  ridge(s, history, row, core, rows.length, active);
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
