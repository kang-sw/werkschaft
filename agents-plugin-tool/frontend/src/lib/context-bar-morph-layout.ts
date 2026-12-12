// Pure geometry of the morphing context bar (context-bar-morph.ts): where the
// segment labels go once the bar has morphed into the full-width bar-pie,
// which narrow segments are demoted to elbow-leader callouts in the lanes
// above and below the bar, and where the numeric readout sits. Nothing here
// touches the DOM; text widths come from an injected measure function so the
// node tests can drive it with a deterministic font model.

/** Lane height above/below the bar, callout chip height, and spacing (px). */
export const LANE_H = 28;
export const LBL_H = 17;
export const GAP = 6;
export const MIN_GAP = 4;
const PAD_A = 6;
const PAD_BC = 5;
/** The readout starts this far past the fill end and stops this far before the soft marker. */
export const RO_LEAD = 10;
export const RO_TRAIL = 8;
/** Horizontal padding inside the high-fill readout chip and its inset from the fill end. */
export const CHIP_PAD = 7;
export const CHIP_INSET = 6;
/** Clearance kept between the chip and any inline label. */
const CHIP_CLEAR = 4;
/** The hard threshold label sits this far from the bar end; the soft one this far past its marker. */
export const TH_HARD_RIGHT = 10;
export const TH_SOFT_LEAD = 7;
/** Gap between readout parts (the readout's flex gap). */
const PART_GAP = 6;
/**
 * Threshold label rows inside the 30px open bar: one centred row, or, when
 * the soft and hard labels would come closer than RO_TRAIL, soft above hard.
 * Centre y per row; dashboard-context-bar.css .sb-th / .sb-th.stk mirror it.
 */
export const BAR_H = 30;
export const TH_H = 10;
export const TH_ROW_Y = { mid: 15, hi: 8, lo: 22 } as const;

/** Font roles the layout measures; context-bar-morph.ts maps them to CSS fonts. */
export type FontKind = "name" | "pct" | "sub" | "cname" | "cpct" | "ctok" | "ro" | "robig" | "romono" | "th" | "thb";
export type Measure = (text: string, kind: FontKind) => number;

/** One breakdown segment as the server renders it (data attributes of .sb-segment). */
export interface SegmentInput {
  key: string;
  name: string;
  tokens: number;
  pctText: string;
  tokText: string;
  tokShort: string;
}

/** Inline label tiers: a = name over "~tok · pct", b = "name pct" on one line, c = name over pct. */
export type Tier = "a" | "b" | "c";

export interface PlacedSegment {
  key: string;
  input: SegmentInput;
  x0: number;
  x1: number;
  w: number;
  cx: number;
  tier: Tier | null;
  labelW: number;
  pad: number;
}

export interface Rect { x0: number; x1: number; y0: number; y1: number }
export type Point = [number, number];

export interface Callout {
  seg: PlacedSegment;
  /** Anchor x on the bar (segment centre). */
  ax: number;
  /** Chip width and left edge. */
  w: number;
  l: number;
  /** Where the leader meets the chip, and which way it bends (-1 left, 0 straight, 1 right). */
  cx: number;
  dir: -1 | 0 | 1;
  rank: number;
  /** Leader polyline in lane coordinates (0..LANE_H); the first point touches the bar. */
  pts: Point[];
  rect: Rect;
}

export type LaneName = "top" | "bot";

export interface BarPlan {
  W: number;
  fillEnd: number;
  segs: PlacedSegment[];
  lanes: Record<LaneName, Callout[]>;
}

export interface Span { x0: number; x1: number }

const overlaps = (a: Span, b: Span): boolean => a.x0 < b.x1 && b.x0 < a.x1;

/** labelSpan is the x-range an inline label paints, padding included. */
export function labelSpan(s: PlacedSegment): Span | null {
  if (!s.tier) return null;
  const half = s.labelW / 2 + s.pad;
  return { x0: s.cx - half, x1: s.cx + half };
}

/**
 * planBar lays the segments end to end inside the fill (fillFrac of W, split
 * by token share), picks each segment's inline label tier, and demotes the
 * rest, plus any whose label would intersect a reserved span (the high-fill
 * readout chip), to callouts alternating between the top and bottom lanes in
 * left-to-right order.
 */
export function planBar(W: number, fillFrac: number, segs: readonly SegmentInput[], measure: Measure, reserve: readonly Span[] = []): BarPlan {
  const fillEnd = W * clamp01(fillFrac);
  let sum = 0;
  for (const s of segs) sum += Math.max(0, s.tokens);
  const out: PlacedSegment[] = [];
  let x = 0;
  for (const s of segs) {
    const w = sum > 0 ? (Math.max(0, s.tokens) / sum) * fillEnd : 0;
    const seg: PlacedSegment = { key: s.key, input: s, x0: x, x1: x + w, w, cx: x + w / 2, tier: null, labelW: 0, pad: 0 };
    x += w;
    const nameW = measure(s.name, "name");
    const pctW = measure(s.pctText, "pct");
    const subW = measure(s.tokText + " · " + s.pctText, "sub");
    const oneW = nameW + 4 + pctW;
    if (Math.max(nameW, subW) + PAD_A * 2 <= w) { seg.tier = "a"; seg.labelW = Math.max(nameW, subW); seg.pad = PAD_A; }
    else if (oneW + PAD_BC * 2 <= w) { seg.tier = "b"; seg.labelW = oneW; seg.pad = PAD_BC; }
    else if (Math.max(nameW, pctW) + PAD_BC * 2 <= w) { seg.tier = "c"; seg.labelW = Math.max(nameW, pctW); seg.pad = PAD_BC; }
    const span = labelSpan(seg);
    if (span && reserve.some((r) => overlaps(span, r))) { seg.tier = null; seg.labelW = 0; seg.pad = 0; }
    out.push(seg);
  }
  const narrow = out.filter((s) => !s.tier && s.w > 0).sort((a, b) => a.cx - b.cx);
  const lanes: Record<LaneName, Callout[]> = { top: [], bot: [] };
  narrow.forEach((seg, i) => {
    const s = seg.input;
    const w = Math.ceil(6 + 6 + 4 + measure(s.name, "cname") + 4 + measure(s.pctText, "cpct") + 4 + measure(s.tokShort, "ctok") + 7);
    lanes[i % 2 === 0 ? "top" : "bot"].push({ seg, ax: seg.cx, w, l: 0, cx: seg.cx, dir: 0, rank: 0, pts: [], rect: { x0: 0, x1: 0, y0: 0, y1: 0 } });
  });
  placeLane(lanes.top, W, "top");
  placeLane(lanes.bot, W, "bot");
  return { W, fillEnd, segs: out, lanes };
}

/**
 * placeLane positions one lane's callouts: each prefers to start just left of
 * its anchor, is pushed right past its predecessor, then clamped back inside
 * the lane; leaders bend toward the chip at stepped heights so no two cross.
 * The bottom lane mirrors the top one vertically.
 */
export function placeLane(items: Callout[], W: number, name: LaneName): void {
  items.sort((a, b) => a.ax - b.ax);
  for (const it of items) it.l = it.ax - 12;
  for (let i = 0; i < items.length; i++) {
    const it = items[i]!;
    it.l = i === 0 ? Math.max(0, it.l) : Math.max(it.l, items[i - 1]!.l + items[i - 1]!.w + GAP);
  }
  for (let i = items.length - 1; i >= 0; i--) {
    const it = items[i]!;
    const maxL = i === items.length - 1 ? W - it.w : items[i + 1]!.l - GAP - it.w;
    if (it.l > maxL) it.l = maxL;
  }
  for (const it of items) {
    it.cx = Math.min(Math.max(it.ax, it.l + 8), it.l + it.w - 8);
    it.dir = it.cx > it.ax + 0.5 ? 1 : it.cx < it.ax - 0.5 ? -1 : 0;
  }
  const step = Math.min(2.5, (LANE_H - LBL_H - 6) / Math.max(1, items.length - 1));
  let rightRank = 0;
  let leftRank = 0;
  for (const it of items) if (it.dir >= 0) it.rank = rightRank++;
  for (let i = items.length - 1; i >= 0; i--) if (items[i]!.dir < 0) items[i]!.rank = leftRank++;
  for (const it of items) {
    const ey = LBL_H + 3 + it.rank * step;
    let pts: Point[] = it.dir === 0 ? [[it.ax, LANE_H], [it.ax, LBL_H]] : [[it.ax, LANE_H], [it.ax, ey], [it.cx, ey], [it.cx, LBL_H]];
    let rect: Rect = { x0: it.l, x1: it.l + it.w, y0: 0, y1: LBL_H };
    if (name === "bot") {
      pts = pts.map(([px, py]) => [px, LANE_H - py] as Point);
      rect = { x0: it.l, x1: it.l + it.w, y0: LANE_H - LBL_H, y1: LANE_H };
    }
    it.pts = pts;
    it.rect = rect;
  }
}

type Seg2 = [Point, Point];

function segsOf(pts: readonly Point[]): Seg2[] {
  const r: Seg2[] = [];
  for (let i = 1; i < pts.length; i++) r.push([pts[i - 1]!, pts[i]!]);
  return r;
}

/** segHit reports whether two axis-aligned segments touch (0.75px tolerance). */
export function segHit(a: Seg2, b: Seg2): boolean {
  const ax0 = Math.min(a[0][0], a[1][0]), ax1 = Math.max(a[0][0], a[1][0]), ay0 = Math.min(a[0][1], a[1][1]), ay1 = Math.max(a[0][1], a[1][1]);
  const bx0 = Math.min(b[0][0], b[1][0]), bx1 = Math.max(b[0][0], b[1][0]), by0 = Math.min(b[0][1], b[1][1]), by1 = Math.max(b[0][1], b[1][1]);
  return ax0 <= bx1 + 0.75 && bx0 <= ax1 + 0.75 && ay0 <= by1 + 0.75 && by0 <= ay1 + 0.75;
}

function segInRect(sg: Seg2, r: Rect): boolean {
  const x0 = Math.min(sg[0][0], sg[1][0]), x1 = Math.max(sg[0][0], sg[1][0]), y0 = Math.min(sg[0][1], sg[1][1]), y1 = Math.max(sg[0][1], sg[1][1]);
  return x0 < r.x1 - 0.5 && x1 > r.x0 + 0.5 && y0 < r.y1 - 0.5 && y1 > r.y0 + 0.5;
}

// ---- readout -------------------------------------------------------------

export interface ReadoutPart {
  text: string;
  kind: FontKind;
  /** swatch renders a colour chip instead of text; sep a muted separator. */
  role?: "swatch" | "sep";
}
export type ReadoutVariant = readonly ReadoutPart[];

/** Width of a swatch part (the readout's 8px colour chip). */
const SWATCH_W = 8;

export function readoutWidth(parts: ReadoutVariant, measure: Measure): number {
  let w = 0;
  for (const p of parts) w += p.role === "swatch" ? SWATCH_W : measure(p.text, p.kind);
  return w + PART_GAP * Math.max(0, parts.length - 1);
}

export interface Fit { index: number; width: number; fits: boolean }

/** pickFit is the first (richest) variant that fits avail, else the last one, flagged as not fitting. */
export function pickFit(variants: readonly ReadoutVariant[], avail: number, measure: Measure): Fit {
  for (let i = 0; i < variants.length; i++) {
    const width = readoutWidth(variants[i]!, measure);
    if (width <= avail) return { index: i, width, fits: true };
  }
  const last = Math.max(0, variants.length - 1);
  return { index: last, width: variants.length ? readoutWidth(variants[last]!, measure) : 0, fits: false };
}

// ---- threshold labels ----------------------------------------------------

export type ThRow = keyof typeof TH_ROW_Y;

/** One threshold label box: its x-range, row, and whether the fill hides it. */
export interface ThLabel extends Span { row: ThRow; covered: boolean }

export interface ThresholdPlan {
  /** Soft marker x, or null without a soft threshold inside the track. */
  softX: number | null;
  soft: ThLabel | null;
  hard: ThLabel | null;
  /** Soft sits above hard because one row cannot keep them RO_TRAIL apart. */
  stacked: boolean;
}

/**
 * planThresholds places the soft label TH_SOFT_LEAD past its marker, or the
 * same distance before it when that would run past the hard label's inset
 * (clipping at the bar end or meeting the hard marker); the hard label stays
 * TH_HARD_RIGHT from the bar end. Each is covered once the fill reaches it
 * (soft: 2px before its start, hard: 4px). When both are visible and closer
 * than RO_TRAIL, they stack: soft in the upper row, hard in the lower.
 */
export function planThresholds(W: number, fillEnd: number, softFrac: number | null, softLabelW: number, hardLabelW: number): ThresholdPlan {
  const softX = softFrac === null ? null : W * softFrac;
  let soft: ThLabel | null = null;
  if (softX !== null && softLabelW > 0) {
    let x0 = softX + TH_SOFT_LEAD;
    if (x0 + softLabelW > W - TH_HARD_RIGHT) x0 = Math.max(0, softX - TH_SOFT_LEAD - softLabelW);
    soft = { x0, x1: x0 + softLabelW, row: "mid", covered: fillEnd > x0 - 2 };
  }
  let hard: ThLabel | null = null;
  if (hardLabelW > 0) {
    const x1 = W - TH_HARD_RIGHT;
    hard = { x0: x1 - hardLabelW, x1, row: "mid", covered: fillEnd > x1 - hardLabelW - 4 };
  }
  const stacked = !!soft && !!hard && !soft.covered && !hard.covered && soft.x0 < hard.x1 + RO_TRAIL && hard.x0 < soft.x1 + RO_TRAIL;
  if (stacked) { soft!.row = "hi"; hard!.row = "lo"; }
  return { softX, soft, hard, stacked };
}

/** thBox is a threshold label's box in bar coordinates (TH_H tall, centred on its row). */
export function thBox(l: ThLabel): Rect {
  const cy = TH_ROW_Y[l.row];
  return { x0: l.x0, x1: l.x1, y0: cy - TH_H / 2, y1: cy + TH_H / 2 };
}

/**
 * gutterSpan is where the readout may sit beside the fill: from fill end +
 * RO_LEAD to the soft marker - RO_TRAIL, or, once the fill has passed the soft
 * marker (or there is none), to the bar end short of the hard label. A visible
 * soft label the readout would meet ends the gutter RO_TRAIL before it, or,
 * when the fill end already sits inside it, moves the start RO_LEAD past it.
 */
export function gutterSpan(W: number, fillEnd: number, th: ThresholdPlan): Span {
  let x0 = fillEnd + RO_LEAD;
  let x1 = th.hard ? th.hard.x0 - RO_TRAIL : W - RO_TRAIL;
  if (th.softX !== null && fillEnd < th.softX) x1 = Math.min(x1, th.softX - RO_TRAIL);
  const s = th.soft;
  if (s && !s.covered && s.x1 + RO_LEAD > x0) {
    if (s.x0 - RO_TRAIL >= x0) x1 = Math.min(x1, s.x0 - RO_TRAIL);
    else x0 = s.x1 + RO_LEAD;
  }
  return { x0, x1 };
}

export interface ReadoutPlan {
  mode: "gutter" | "chip";
  index: number;
  /** Box the readout occupies (the chip includes its padding). */
  x0: number;
  x1: number;
  /** Content width of the chosen variant. */
  width: number;
  /** False when even the narrowest variant overflows its box (it would clip). */
  fits: boolean;
}

/**
 * planReadout places the readout in the gutter when even its narrowest
 * variant fits there; otherwise (decision 2694) it becomes a contrast-backed
 * chip right-aligned inside the fill, carrying the richest variant that fits.
 */
export function planReadout(W: number, fillEnd: number, th: ThresholdPlan, variants: readonly ReadoutVariant[], measure: Measure): ReadoutPlan {
  const g = gutterSpan(W, fillEnd, th);
  const narrowest = variants.length ? readoutWidth(variants[variants.length - 1]!, measure) : 0;
  if (narrowest <= g.x1 - g.x0) {
    const f = pickFit(variants, g.x1 - g.x0, measure);
    return { mode: "gutter", index: f.index, x0: g.x0, x1: g.x1, width: f.width, fits: true };
  }
  const x1 = fillEnd - CHIP_INSET;
  const f = pickFit(variants, Math.max(0, x1 - 2 * CHIP_PAD), measure);
  return { mode: "chip", index: f.index, x0: Math.max(0, x1 - f.width - 2 * CHIP_PAD), x1, width: f.width, fits: f.fits };
}

export interface LayoutInput {
  W: number;
  fillFrac: number;
  softFrac: number | null;
  softLabelW: number;
  hardLabelW: number;
  segs: readonly SegmentInput[];
  readout: readonly ReadoutVariant[];
  measure: Measure;
}

export interface Layout {
  plan: BarPlan;
  readout: ReadoutPlan;
  /** Threshold label boxes and rows; the controller positions the soft label and the rows from it. */
  th: ThresholdPlan;
  /** Threshold labels the fill paints over; the controller hides them. */
  softCovered: boolean;
  hardCovered: boolean;
}

/** layoutBar plans the threshold labels, then the readout, then the segments with the chip (if any) reserved. */
export function layoutBar(inp: LayoutInput): Layout {
  const fillEnd = inp.W * clamp01(inp.fillFrac);
  const th = planThresholds(inp.W, fillEnd, inp.softFrac, inp.softLabelW, inp.hardLabelW);
  const readout = planReadout(inp.W, fillEnd, th, inp.readout, inp.measure);
  const reserve: Span[] = readout.mode === "chip" ? [{ x0: readout.x0 - CHIP_CLEAR, x1: readout.x1 + CHIP_CLEAR }] : [];
  const plan = planBar(inp.W, inp.fillFrac, inp.segs, inp.measure, reserve);
  // A soft threshold without a label still covers nothing; one with a label follows its box.
  const softCovered = th.soft ? th.soft.covered : th.softX !== null && fillEnd > th.softX + TH_SOFT_LEAD - 2;
  const hardCovered = th.hard ? th.hard.covered : false;
  return { plan, readout, th, softCovered, hardCovered };
}

/**
 * planScrub re-plans the bar for a scrub readout with the gutter rule of the
 * resting one: a readout whose narrowest variant misses the gutter becomes the
 * in-fill chip, and inline labels the chip intersects are demoted to callouts.
 * When even the chip cannot hold the scrub readout without clipping, the
 * resting layout is returned unchanged (the caller keeps the resting readout).
 */
export function planScrub(base: LayoutInput, resting: Layout, variants: readonly ReadoutVariant[]): { layout: Layout; scrubbed: boolean } {
  if (variants.length === 0) return { layout: resting, scrubbed: false };
  const layout = layoutBar({ ...base, readout: variants });
  return layout.readout.fits ? { layout, scrubbed: true } : { layout: resting, scrubbed: false };
}

export interface Verdict { ok: boolean; issues: string[]; minGap: number | null }

/**
 * verifyLayout checks the invariants the controller relies on: inline labels
 * fit their segments, callouts stay inside the lanes at least MIN_GAP apart,
 * no leader crosses another leader or a foreign chip, the readout fits its
 * gutter or chip, no inline label meets the chip, and visible threshold
 * labels stay inside the bar, the soft one beside its marker, clear of the readout, and
 * either RO_TRAIL apart in one row or in disjoint stacked rows.
 */
export function verifyLayout(L: Layout): Verdict {
  const p = L.plan;
  const issues: string[] = [];
  let minGap = Infinity;
  for (const s of p.segs) {
    if (s.tier && s.labelW + 2 * s.pad > s.w + 0.01) issues.push("inline label overflows " + s.key);
    if (s.tier && s.x1 > p.fillEnd + 0.01) issues.push("inline label beyond fill " + s.key);
  }
  for (const name of ["top", "bot"] as const) {
    const lane = p.lanes[name];
    lane.forEach((a, i) => {
      if (a.l < -0.01 || a.l + a.w > p.W + 0.01) issues.push(name + " callout clipped " + a.seg.key);
      for (let j = i + 1; j < lane.length; j++) {
        const b = lane[j]!;
        const gap = Math.max(b.l - (a.l + a.w), a.l - (b.l + b.w));
        minGap = Math.min(minGap, gap);
        if (gap < MIN_GAP) issues.push(name + " callouts collide " + a.seg.key + "/" + b.seg.key);
        for (const sa of segsOf(a.pts)) for (const sb of segsOf(b.pts)) if (segHit(sa, sb)) issues.push(name + " leaders cross " + a.seg.key + "/" + b.seg.key);
        for (const sa of segsOf(a.pts)) if (segInRect(sa, b.rect)) issues.push(name + " leader " + a.seg.key + " crosses label " + b.seg.key);
        for (const sb of segsOf(b.pts)) if (segInRect(sb, a.rect)) issues.push(name + " leader " + b.seg.key + " crosses label " + a.seg.key);
      }
    });
  }
  const ro = L.readout;
  if (ro.mode === "gutter") {
    if (ro.width > ro.x1 - ro.x0 + 0.01) issues.push("readout overflows gutter");
  } else {
    if (ro.x0 < -0.01 || ro.x1 > p.fillEnd + 0.01) issues.push("readout chip outside fill");
    for (const s of p.segs) {
      const span = labelSpan(s);
      if (span && overlaps(span, { x0: ro.x0, x1: ro.x1 })) issues.push("inline label " + s.key + " under chip");
    }
  }
  const th = L.th;
  const visible: Array<[string, ThLabel]> = [];
  if (th.soft && !th.soft.covered) visible.push(["soft", th.soft]);
  if (th.hard && !th.hard.covered) visible.push(["hard", th.hard]);
  for (const [name, l] of visible) {
    const b = thBox(l);
    if (b.x0 < -0.01 || b.x1 > p.W - TH_HARD_RIGHT + 0.01 || b.y0 < 0 || b.y1 > BAR_H) issues.push(name + " threshold label clipped");
    if (b.x0 < p.fillEnd - 0.01) issues.push(name + " threshold label under the fill");
    // The soft label sits beside its own marker; a hard label over it masks the line (CSS backdrop).
    if (name === "soft" && th.softX !== null && b.x0 < th.softX && b.x1 > th.softX) issues.push("soft threshold label crosses its marker");
    const ro = L.readout;
    if (ro.x1 > ro.x0 && overlaps({ x0: ro.x0, x1: ro.x1 }, b)) issues.push("readout meets " + name + " threshold label");
  }
  if (visible.length === 2) {
    const a = thBox(visible[0]![1]), b = thBox(visible[1]![1]);
    const xGap = Math.max(b.x0 - a.x1, a.x0 - b.x1);
    const yGap = Math.max(b.y0 - a.y1, a.y0 - b.y1);
    if (th.stacked ? yGap < 0 || visible[0]![1].row !== "hi" || visible[1]![1].row !== "lo" : xGap < RO_TRAIL - 0.01) issues.push("threshold labels collide");
  }
  return { ok: issues.length === 0, issues, minGap: minGap === Infinity ? null : minGap };
}

// ---- text and colour -----------------------------------------------------

/** ABSENT is the placeholder for a figure the server did not send. */
export const ABSENT = "—";

/** orAbsent is s, or the placeholder for an empty or missing figure. */
export function orAbsent(s: string | null | undefined): string {
  return s === null || s === undefined || s.trim() === "" ? ABSENT : s;
}

/** formatMatrixTokens matches usage-token-matrix.js: 842, 12.3K, 143K, 1.2M. */
export function formatMatrixTokens(n: number): string {
  const v = Math.round(Number(n) || 0);
  if (v <= 0) return "0";
  if (v < 1000) return String(v);
  if (v < 999500) {
    const k = v / 1000;
    return (k >= 100 ? String(Math.round(k)) : k.toFixed(1).replace(/\.0$/, "")) + "K";
  }
  const m = v / 1e6;
  return (m >= 100 ? String(Math.round(m)) : m.toFixed(1).replace(/\.0$/, "")) + "M";
}

/** commafy is n with thousands separators. */
export function commafy(n: number): string {
  return Math.round(n).toLocaleString("en-US");
}

export type RGB = readonly [number, number, number];

/** parseCssColor reads a computed colour: rgb()/rgba() or color(srgb r g b). */
export function parseCssColor(s: string): RGB | null {
  const rgb = /^rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)/.exec(s);
  if (rgb) return [Number(rgb[1]), Number(rgb[2]), Number(rgb[3])];
  const srgb = /^color\(srgb\s+([\d.e-]+)\s+([\d.e-]+)\s+([\d.e-]+)/.exec(s);
  if (srgb) return [Number(srgb[1]) * 255, Number(srgb[2]) * 255, Number(srgb[3]) * 255];
  return null;
}

/** luminance is the WCAG relative luminance of an sRGB colour. */
export function luminance(rgb: RGB): number {
  const a = rgb.map((c) => {
    const v = Math.min(255, Math.max(0, c)) / 255;
    return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * a[0]! + 0.7152 * a[1]! + 0.0722 * a[2]!;
}

export const INK_DARK: RGB = [21, 23, 27];
export const INK_LIGHT: RGB = [241, 241, 238];

/** contrast is the WCAG contrast ratio of two colours. */
export function contrast(a: RGB, b: RGB): number {
  const la = luminance(a), lb = luminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** inkFor picks the inline label ink with the higher WCAG contrast on bg. */
export function inkFor(bg: RGB): "ink-d" | "ink-l" {
  return contrast(bg, INK_DARK) >= contrast(bg, INK_LIGHT) ? "ink-d" : "ink-l";
}

function clamp01(v: number): number {
  return Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : 0;
}

// ---- readout variants ----------------------------------------------------

/** BarFigures are the r-ctx row's data attributes the readout needs. */
export interface BarFigures {
  /** "47%", or "?" when the current count is unknown. */
  pct: string;
  /** "142,609 / 300K" (the server's Tokens text). */
  tokens: string;
  known: boolean;
  used: number;
  track: number;
  soft: number;
}

const big = (text: string): ReadoutPart => ({ text: orAbsent(text), kind: "robig" });
const mono = (text: string): ReadoutPart => ({ text: orAbsent(text), kind: "romono" });
const word = (text: string): ReadoutPart => ({ text, kind: "ro" });
const SEP: ReadoutPart = { text: "·", kind: "ro", role: "sep" };
const SWATCH: ReadoutPart = { text: "", kind: "ro", role: "swatch" };

/** defaultReadout is the resting readout, richest first: "47% 142,609 / 300K", "47% 142.6K", "47%". */
export function defaultReadout(f: BarFigures): ReadoutVariant[] {
  const short = f.known && f.used > 0 ? formatMatrixTokens(f.used) : ABSENT;
  return [[big(f.pct), mono(f.tokens)], [big(f.pct), mono(short)], [big(f.pct)]];
}

/** segmentReadout is the scrub readout over one segment. */
export function segmentReadout(s: SegmentInput): ReadoutVariant[] {
  return [
    [SWATCH, word(s.name), SEP, mono(s.tokText), SEP, big(s.pctText)],
    [SWATCH, word(s.name), mono(s.tokText), big(s.pctText)],
    [SWATCH, word(s.name), big(s.pctText)],
  ];
}

/** freeReadout is the scrub readout over the empty track; null without a known scale. */
export function freeReadout(f: BarFigures, freeLabel: string, toSoftLabel: string): ReadoutVariant[] | null {
  if (!f.known || f.track <= 0) return null;
  const free = Math.max(0, f.track - f.used);
  const toSoft = f.soft > 0 ? f.soft - f.used : 0;
  if (toSoft > 0) {
    return [
      [word(freeLabel), mono(commafy(free)), SEP, word(toSoftLabel), mono(formatMatrixTokens(toSoft))],
      [word(freeLabel), mono(formatMatrixTokens(free)), word(toSoftLabel), mono(formatMatrixTokens(toSoft))],
      [word(freeLabel), mono(formatMatrixTokens(free))],
    ];
  }
  return [[word(freeLabel), mono(commafy(free))], [word(freeLabel), mono(formatMatrixTokens(free))]];
}
