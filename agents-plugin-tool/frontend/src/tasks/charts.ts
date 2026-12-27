import type { Measurement, Translator } from "./contract.ts";
import { WINDOW_MS, type TaskHistory } from "./history.ts";
import { megabits, sum, type Metric } from "./metrics.ts";

export type Palette = Record<Metric | "ink" | "grid" | "wash" | "hot", string>;

export interface Surface {
  ctx: CanvasRenderingContext2D;
  w: number;
  h: number;
  colors: Palette;
  tr: Translator;
}

export function surface(canvas: HTMLCanvasElement, w: number, h: number, scale: number, colors: Palette,
  tr: Translator): Surface | undefined {
  if (w < 2 || h < 2) return;
  const width = Math.round(w * scale), height = Math.round(h * scale);
  if (canvas.width !== width) canvas.width = width;
  if (canvas.height !== height) canvas.height = height;
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  ctx.setTransform(scale, 0, 0, scale, 0, 0);
  ctx.clearRect(0, 0, w, h);
  ctx.font = "10px system-ui, sans-serif";
  ctx.textBaseline = "middle";
  ctx.lineJoin = ctx.lineCap = "round";
  return { ctx, w, h, colors, tr };
}

export function line({ ctx, colors }: Surface, x: number, y: number, endX: number, endY: number, color = colors.grid) {
  ctx.strokeStyle = color;
  ctx.lineWidth = 1;
  ctx.beginPath();
  ctx.moveTo(x, y);
  ctx.lineTo(endX, endY);
  ctx.stroke();
}

export function label({ ctx, colors }: Surface, text: string, x: number, y: number,
  align: CanvasTextAlign = "left", color = colors.ink, maxWidth = 90) {
  ctx.fillStyle = color;
  ctx.textAlign = align;
  ctx.fillText(text, x, y, maxWidth);
}

export function ageLabel(tr: Translator, ms: number): string {
  return ms === 0 ? tr("js.tasks.perf.now") : tr("js.tasks.perf.ago", Number((ms / 1000).toFixed(1)));
}

export function tint(color: string, opacity: number): string {
  return "color-mix(in srgb, " + color + " " + opacity + "%, transparent)";
}

export interface Row {
  x: number;
  y: number;
  dx: number;
  dy: number;
  height: number;
}

type Paint = string | CanvasGradient;

// Each run closes against its own baseline. An isolated reading is a dot,
// including on the first pull when only the ring has a full history.
export function trace<T extends { ts: number; gap: boolean }>(ctx: CanvasRenderingContext2D,
  history: TaskHistory, row: Row, points: readonly T[], value: (point: T) => Measurement,
  max: number, stroke: Paint, fill: Paint | undefined, weight: number, halo = 0): void {
  let length = 0, startX = 0, startY = 0, endX = 0, endY = 0, lastY = 0;
  const finish = () => {
    if (!length) return;
    if (length === 1) {
      ctx.fillStyle = stroke;
      ctx.beginPath();
      ctx.arc(endX, lastY, Math.max(1.3, weight), 0, 2 * Math.PI);
      ctx.fill();
    } else {
      ctx.strokeStyle = stroke;
      ctx.lineWidth = weight;
      ctx.stroke();
      if (halo) {
        const alpha = ctx.globalAlpha;
        ctx.globalAlpha *= halo;
        ctx.lineWidth = weight * 3;
        ctx.stroke();
        ctx.globalAlpha = alpha;
      }
      if (fill) {
        ctx.lineTo(endX, endY);
        ctx.lineTo(startX, startY);
        ctx.closePath();
        ctx.fillStyle = fill;
        ctx.fill();
      }
    }
    length = 0;
  };
  for (const point of points) {
    const v = value(point);
    if (point.gap || v === null) finish();
    if (v === null) continue;
    const t = history.x(point.ts, 1);
    endX = row.x + row.dx * t;
    endY = row.y + row.dy * t;
    lastY = endY - row.height * v / max;
    if (length++ === 0) {
      startX = endX;
      startY = endY;
      ctx.beginPath();
      ctx.moveTo(endX, lastY);
    } else ctx.lineTo(endX, lastY);
  }
  finish();
}

const mb = (n: Measurement) => n === null ? null : n / 1e6;

export function lines(s: Surface, history: TaskHistory, metric: Metric, mini = false): void {
  const { w, h, ctx, colors, tr } = s;
  if (metric === "gpu") return;
  const dual = metric === "network" || metric === "disk";
  const points = metric === "network"
    ? history.live.map(p => ({ ts: p.ts, gap: p.gap, a: megabits(p.net_rx_bps), b: megabits(p.net_tx_bps) }))
    : history.aggregate.map(p => ({
      ts: p.ts, gap: p.gap,
      a: metric === "cpu" ? p.cpu_pct : metric === "ram" ? p.mem_pct : p.disk_unverified ? null : mb(p.disk_read_bps),
      b: p.disk_unverified ? null : mb(p.disk_write_bps),
    }));
  if (mini && dual) for (const p of points) p.a = sum(p.a, p.b);
  let peak = 0;
  for (const p of points) peak = Math.max(peak, p.a ?? 0, dual && !mini ? p.b ?? 0 : 0);
  const max = mini ? Math.max(peak, 1) * 1.08 : dual ? Math.max(1, Math.ceil(peak / 8)) * 8 : 100;
  const x = mini ? 1 : 35, end = w - (mini ? 1 : 20);
  const top = mini ? 2 : 16, base = h - (mini ? 1 : 24);
  const row = { x, y: base, dx: end - x, dy: 0, height: base - top };
  if (!mini) {
    for (let i = 0; i <= 4; i++) {
      const y = base - row.height * i / 4;
      line(s, x, y, end, y);
      label(s, String(max * i / 4), x - 7, y, "right", colors.ink, 27);
    }
    for (let i = 0; i <= 6; i++) {
      const px = x + row.dx * i / 6;
      line(s, px, top, px, base);
      if (i % 2 === 0) label(s, ageLabel(tr, WINDOW_MS * (6 - i) / 6), px, base + 13, "center", colors.ink, i === 6 ? 39 : 68);
    }
  }
  const draw = (field: "a" | "b", color: string) => {
    const wash = ctx.createLinearGradient(0, top, 0, base);
    wash.addColorStop(0, tint(color, 33));
    wash.addColorStop(1, tint(color, 2));
    trace(ctx, history, row, points, p => p[field], max, color, wash, mini ? 1.25 : 1.8);
  };
  draw("a", colors[metric]);
  if (dual && !mini) draw("b", colors.cpu);
}
