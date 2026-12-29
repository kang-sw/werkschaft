import type { Measurement, Translator } from "./contract.ts";
import { WINDOW_MS, type TaskHistory } from "./history.ts";
import { megabits, sum, type Metric } from "./metrics.ts";

export type Palette = Record<Metric | "ink" | "grid" | "wash" | "hot" | "plot" | "fg", string>;

export const loadStops = [
  [0, "cpu"], [36, "cpu"], [67, "network"], [70, "network"],
  [70.5, "disk"], [90, "disk"], [90.5, "hot"], [100, "hot"],
] as const;

type RGB = [number, number, number];
type Hue = (value: number) => RGB;
const white: RGB = [255, 255, 255];
const blend = (a: RGB, b: RGB, u: number): RGB => [
  a[0] + (b[0] - a[0]) * u, a[1] + (b[1] - a[1]) * u, a[2] + (b[2] - a[2]) * u,
];
const rgba = ([r, g, b]: RGB, a: number) => `rgba(${r | 0},${g | 0},${b | 0},${a})`;

function lighting(probe: HTMLCanvasElement, colors: Palette) {
  probe.width = probe.height = 1;
  const ctx = probe.getContext("2d", { willReadFrequently: true })!;
  function rgb(color: string): RGB {
    ctx.fillStyle = color;
    ctx.fillRect(0, 0, 1, 1);
    const data = ctx.getImageData(0, 0, 1, 1).data;
    return [data[0]!, data[1]!, data[2]!];
  }
  const luma = ([r, g, b]: RGB) => .3 * r + .59 * g + .11 * b;
  const dark = luma(rgb(colors.plot)) < 128;
  function saturated(color: string): RGB {
    const c = rgb(color), grey = luma(c);
    const push = (v: number) => Math.max(0, Math.min(255, grey + (v - grey) * (dark ? 1.45 : 1.2)));
    return [push(c[0]), push(c[1]), push(c[2])];
  }
  const neon = {
    cpu: saturated(colors.cpu), ram: saturated(colors.ram), disk: saturated(colors.disk),
    network: saturated(colors.network), hot: saturated(colors.hot),
  };
  const ramp: Hue = v => {
    for (let i = 1; i < loadStops.length; i++) {
      const [end, to] = loadStops[i]!;
      if (v > end) continue;
      const [start, from] = loadStops[i - 1]!;
      return from === to ? neon[to] : blend(neon[from], neon[to], (v - start) / (end - start));
    }
    return neon.hot;
  };
  return { colors, dark, soft: dark ? 1 : .8, neon, ramp };
}

// Owned by one performance lease. Resolve CSS colours only on the first paint
// after a theme change, outside the scheduler's read phase.
export class ChartLayers {
  readonly scratch: HTMLCanvasElement;
  readonly glow: HTMLCanvasElement;
  private readonly probe: HTMLCanvasElement;
  private cached?: ReturnType<typeof lighting>;

  constructor(doc: Document) {
    this.scratch = doc.createElement("canvas");
    this.glow = doc.createElement("canvas");
    this.probe = doc.createElement("canvas");
  }

  resolve(colors: Palette) {
    if (this.cached?.colors !== colors) this.cached = lighting(this.probe, colors);
    return this.cached;
  }

  release() {
    for (const canvas of [this.scratch, this.glow, this.probe]) canvas.width = canvas.height = 0;
    this.cached = undefined;
  }
}

export interface Surface {
  scale: number;
  layers: ChartLayers;
  lit: ReturnType<typeof lighting>;
  ctx: CanvasRenderingContext2D;
  w: number;
  h: number;
  colors: Palette;
  tr: Translator;
}

export function surface(canvas: HTMLCanvasElement, w: number, h: number, scale: number, colors: Palette,
  tr: Translator, layers: ChartLayers): Surface | undefined {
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
  return { ctx, w, h, colors, tr, scale, layers, lit: layers.resolve(colors) };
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

type Paint = string | CanvasGradient | CanvasPattern;

interface Point { t: number; v: number; m: number }

// Fritsch–Carlson in time/value space. Projecting first would let the sloping
// floor move extrema, especially where a flat run meets a sharp spike.
function tangents(run: Point[]) {
  const d: number[] = [];
  for (let i = 1; i < run.length; i++) {
    const a = run[i - 1]!, b = run[i]!;
    d.push((b.v - a.v) / (b.t - a.t));
  }
  run[0]!.m = d[0]!;
  run.at(-1)!.m = d.at(-1)!;
  for (let i = 1; i < d.length; i++) {
    const left = d[i - 1]!, right = d[i]!;
    run[i]!.m = left * right <= 0 ? 0 : (left + right) / 2;
  }
  for (const [i, slope] of d.entries()) {
    const a = run[i]!, b = run[i + 1]!;
    if (!slope) {
      a.m = b.m = 0;
      continue;
    }
    const q = (a.m / slope) ** 2 + (b.m / slope) ** 2;
    if (q > 9) {
      const factor = 3 / Math.sqrt(q);
      a.m *= factor;
      b.m *= factor;
    }
  }
}

function curve(ctx: CanvasRenderingContext2D, row: Row, max: number, run: Point[], start = 0) {
  const x = (t: number) => row.x + row.dx * t;
  const y = (t: number, v: number) => row.y + row.dy * t - row.height * v / max;
  const first = run[start]!;
  ctx.beginPath();
  ctx.moveTo(x(first.t), y(first.t, first.v));
  for (let i = start + 1; i < run.length; i++) {
    const a = run[i - 1]!, b = run[i]!, h = (b.t - a.t) / 3;
    ctx.bezierCurveTo(x(a.t + h), y(a.t + h, a.v + h * a.m),
      x(b.t - h), y(b.t - h, b.v - h * b.m), x(b.t), y(b.t, b.v));
  }
}

export interface Frontier {
  row: Row;
  run: Point[];
  max: number;
  x: number;
  y: number;
  v: number;
}

// Each run closes against its own baseline. Only the run ending at Now can
// supply a tail. Keep its tangents so the overlay follows exactly the same path.
export function trace<T extends { ts: number; gap: boolean }>(ctx: CanvasRenderingContext2D,
  history: TaskHistory, row: Row, points: readonly T[], value: (point: T) => Measurement,
  max: number, stroke: Paint, fill: Paint | undefined, weight: number, halo = 0): Frontier | undefined {
  let run: Point[] = [];
  function finish(): Frontier | undefined {
    const first = run[0], last = run.at(-1);
    if (!first || !last) return;
    const x = row.x + row.dx * last.t, base = row.y + row.dy * last.t;
    const y = base - row.height * last.v / max;
    if (run.length === 1) {
      ctx.fillStyle = stroke;
      ctx.beginPath();
      ctx.arc(x, y, Math.max(1.3, weight), 0, 2 * Math.PI);
      ctx.fill();
    } else {
      tangents(run);
      curve(ctx, row, max, run);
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
        ctx.lineTo(x, base);
        ctx.lineTo(row.x + row.dx * first.t, row.y + row.dy * first.t);
        ctx.closePath();
        ctx.fillStyle = fill;
        ctx.fill();
      }
    }
    if (last.t === 1) return { row, max, run, x, y, v: last.v };
  }
  for (const point of points) {
    const v = value(point);
    if ((point.gap || v === null) && run.length) {
      finish();
      run = [];
    }
    if (v !== null) run.push({ t: history.x(point.ts, 1), v, m: 0 });
  }
  return finish();
}

const TAIL = 1 - 12_000 / WINDOW_MS;
const MINI_BLOOM = 4;
const falloff = [[1, .035], [.86, .045], [.72, .055], [.59, .07], [.47, .09], [.36, .12], [.26, .17]] as const;

// A horizontal gradient tracks time even in the isometric projection.
function sweep(ctx: CanvasRenderingContext2D, { row, run }: Frontier, hue: Hue, start: number, samples: number) {
  const gradient = ctx.createLinearGradient(row.x + row.dx * start, 0, row.x + row.dx, 0);
  let j = 1;
  for (let i = 0; i <= samples; i++) {
    const u = i / samples, t = start + (1 - start) * u;
    while (j < run.length - 1 && run[j]!.t < t) j++;
    const a = run[j - 1]!, b = run[j]!, h = b.t - a.t;
    const f = Math.max(0, (t - a.t) / h), g = 1 - f;
    const v = a.v + (b.v - a.v) * f * f * (3 - 2 * f) + h * f * g * (g * a.m - f * b.m);
    gradient.addColorStop(u, rgba(hue(v), u * u * (3 - 2 * u)));
  }
  return gradient;
}

function disc(ctx: CanvasRenderingContext2D, live: Frontier, r: number, paint: Paint) {
  ctx.fillStyle = paint;
  ctx.beginPath();
  ctx.arc(live.x, live.y, r, 0, 2 * Math.PI);
  ctx.fill();
}

// Draw soft light, crisp strokes and dots in separate passes on overlapping
// ridges. The two stroke passes share one Balanced-intensity gradient.
export function neon(s: Surface, live: Frontier, hue: Hue, width: number, radius: number,
  crisp: number, dot: number, strength = 1, bloom = .6) {
  const { ctx, lit } = s;
  const { x, y, row, run, max } = live;
  const c = hue(live.v);
  let start = 0;
  while (start < run.length - 2 && run[start + 1]!.t <= TAIL) start++;
  const tail = run.length > 1 && sweep(ctx, live, hue, TAIL, 20);
  return {
    soft(g: CanvasRenderingContext2D) {
      const alpha = g.globalAlpha;
      if (tail) {
        curve(g, row, max, run, start);
        g.strokeStyle = tail;
        for (const [part, opacity] of falloff) {
          g.lineWidth = width * part;
          g.globalAlpha = alpha * opacity * strength * lit.soft;
          g.stroke();
        }
        g.globalAlpha = alpha;
      }
      const glow = g.createRadialGradient(x, y, 0, x, y, radius);
      const a = Math.min(.95, bloom * strength * lit.soft);
      glow.addColorStop(0, rgba(c, a));
      glow.addColorStop(.3, rgba(c, a * .52));
      glow.addColorStop(.62, rgba(c, a * .16));
      glow.addColorStop(1, rgba(c, 0));
      disc(g, live, radius, glow);
    },
    crisp() {
      if (!tail) return;
      curve(ctx, row, max, run, start);
      ctx.strokeStyle = tail;
      ctx.lineWidth = crisp;
      ctx.stroke();
      if (lit.dark) {
        const alpha = ctx.globalAlpha;
        ctx.strokeStyle = sweep(ctx, live, v => blend(hue(v), white, .72), .92, 8);
        ctx.lineWidth = crisp * .42;
        ctx.globalAlpha = alpha * .8;
        ctx.stroke();
        ctx.globalAlpha = alpha;
      }
    },
    dot() {
      disc(ctx, live, dot, rgba(c, 1));
      disc(ctx, live, dot * (lit.dark ? .58 : .4), rgba(blend(c, white, lit.dark ? .85 : .35), 1));
    },
  };
}

export function illuminate(ctx: CanvasRenderingContext2D, light: ReturnType<typeof neon>) {
  light.soft(ctx);
  light.crisp();
  light.dot();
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
  const x = mini ? 1 : 35, end = w - (mini ? MINI_BLOOM : 20);
  const top = mini ? Math.max(2, MINI_BLOOM) : 16, base = h - (mini ? MINI_BLOOM : 24);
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
  const series: ["a" | "b", typeof metric][] = [["a", metric]];
  if (dual && !mini) series.push(["b", "cpu"]);
  ctx.globalAlpha = .72;
  const lights = series.map(([field, key]) => {
    const color = colors[key];
    const wash = ctx.createLinearGradient(0, top, 0, base);
    wash.addColorStop(0, tint(color, 33));
    wash.addColorStop(1, tint(color, 2));
    const live = trace(ctx, history, row, points, p => p[field], max, color, wash, mini ? 1.25 : 1.8);
    return live && neon(s, live, () => s.lit.neon[key], mini ? 4.6 : 11, mini ? MINI_BLOOM : 11,
      mini ? 1.6 : 2.2, mini ? 1.6 : 3);
  });
  ctx.globalAlpha = 1;
  for (const light of lights) if (light) illuminate(ctx, light);
}
