// Inline SVG charts for the Insights page, built as VNodes (vdom.ts) from
// plain numbers: no chart library, no external URL, no DOM. Each builder is
// pure, so the same input yields an equal tree and a re-render patches only
// the bars whose geometry changed. Colours are token references.

import { h } from "./vdom.ts";
import type { VNode } from "./vdom.ts";

const r1 = (n: number): string => (Math.round(n * 10) / 10).toString();

function svg(viewBox: string, label: string, kids: VNode[], cls = "d-ins-chart"): VNode {
  return h("svg", { class: cls, viewBox, role: "img", "aria-label": label, preserveAspectRatio: cls === "d-ins-chart" ? null : "none" }, kids);
}

// sparkPoints maps values onto a w×h box over a zero baseline (3px inset),
// so equal days draw a flat line and a quiet day sits on the floor.
export function sparkPoints(vals: number[], w: number, hgt: number): [number, number][] {
  const max = Math.max(0, ...vals);
  const step = vals.length > 1 ? w / (vals.length - 1) : 0;
  return vals.map((v, i) => [i * step, max > 0 ? hgt - 3 - (v / max) * (hgt - 6) : hgt - 3]);
}

export function spark(vals: number[], color: string, label: string, w = 120, hgt = 24, cls = "d-ins-spark"): VNode {
  if (vals.length < 2) return svg(`0 0 ${w} ${hgt}`, label, [], cls);
  const d = sparkPoints(vals, w, hgt)
    .map(([x, y], i) => (i ? "L" : "M") + r1(x) + " " + r1(y))
    .join("");
  return svg(`0 0 ${w} ${hgt}`, label, [
    h("path", { d: d + `L${w} ${hgt}L0 ${hgt}Z`, fill: color, opacity: ".12" }),
    h("path", { d, fill: "none", stroke: color, "stroke-width": "1.6", "stroke-linejoin": "round", "vector-effect": "non-scaling-stroke" }),
  ], cls);
}

export interface BarItem {
  key: string;
  name: string;
  value: number;
  color: string;
  label: string;
}

const ROW = 26;
const TRACK_X = 62;
const TRACK_W = 170;

// barWidth scales value against max over the track; a non-zero value keeps a
// visible 3px stub, zero draws nothing.
export function barWidth(value: number, max: number, track = TRACK_W): number {
  if (!(value > 0) || !(max > 0)) return 0;
  return Math.max(3, (track * Math.min(value, max)) / max);
}

export function hbars(items: BarItem[], label: string): VNode {
  const max = Math.max(0, ...items.map((it) => it.value));
  return svg(`0 0 300 ${items.length * ROW + 4}`, label, items.map((it, i) => {
    const y = i * ROW + 2;
    const w = barWidth(it.value, max);
    return h("g", { key: it.key },
      h("text", { x: 0, y: y + 14, class: "d-ins-tx-n" }, it.name),
      h("rect", { x: TRACK_X, y: y + 5, width: TRACK_W, height: 9, rx: 4.5, fill: "var(--wb-muted)" }),
      w > 0 ? h("rect", { x: TRACK_X, y: y + 5, width: r1(w), height: 9, rx: 4.5, fill: it.color }) : null,
      h("text", { x: 298, y: y + 14, "text-anchor": "end", class: "d-ins-tx-v" }, it.label),
    );
  }));
}

export interface LatItem {
  key: string;
  name: string;
  p50: number | null;
  p95: number | null;
  color: string;
  label: string;
}

export function latbars(items: LatItem[], label: string): VNode {
  const max = Math.max(0, ...items.map((it) => it.p95 ?? it.p50 ?? 0));
  return svg(`0 0 300 ${items.length * ROW + 4}`, label, items.map((it, i) => {
    const y = i * ROW + 2;
    const w95 = barWidth(it.p95 ?? 0, max);
    const w50 = barWidth(it.p50 ?? 0, max);
    return h("g", { key: it.key },
      h("text", { x: 0, y: y + 14, class: "d-ins-tx-n" }, it.name),
      h("rect", { x: TRACK_X, y: y + 5, width: TRACK_W, height: 9, rx: 4.5, fill: "var(--wb-muted)" }),
      w95 > 0 ? h("rect", { key: "p95", x: TRACK_X, y: y + 5, width: r1(w95), height: 9, rx: 4.5, fill: it.color, opacity: ".35" }) : null,
      w50 > 0 ? h("rect", { key: "p50", x: TRACK_X, y: y + 5, width: r1(w50), height: 9, rx: 4.5, fill: it.color }) : null,
      h("text", { x: 298, y: y + 14, "text-anchor": "end", class: "d-ins-tx-v" }, it.label),
    );
  }));
}

// peakIndex is the first maximum's index, or -1 when every value is zero.
export function peakIndex(vals: number[]): number {
  let at = -1;
  let max = 0;
  vals.forEach((v, i) => {
    if (v > max) {
      max = v;
      at = i;
    }
  });
  return at;
}

export interface HourGeom {
  x: number;
  y: number;
  w: number;
  h: number;
}

const HW = 640;
const HH = 170;
const HPAD = 8;
const HTOP = 14;
const HBOT = 22;

export function hourGeometry(vals: number[]): HourGeom[] {
  const max = Math.max(0, ...vals);
  const bw = (HW - 2 * HPAD) / 24;
  const ch = HH - HTOP - HBOT;
  return vals.map((v, i) => {
    const bh = max > 0 ? (ch * v) / max : 0;
    return { x: HPAD + i * bw + 3, y: HTOP + ch - bh, w: bw - 6, h: bh };
  });
}

export function hours(vals: number[], color: string, peakLabel: string, label: string): VNode {
  const geo = hourGeometry(vals);
  const peak = peakIndex(vals);
  const ch = HH - HTOP - HBOT;
  const kids: VNode[] = [0, 0.5, 1].map((f) => {
    const y = r1(HTOP + ch * (1 - f));
    return h("line", { key: "g" + f, x1: HPAD, x2: HW - HPAD, y1: y, y2: y });
  });
  geo.forEach((g, i) => {
    kids.push(h("rect", { key: "b" + i, x: r1(g.x), y: r1(g.y), width: r1(g.w), height: r1(g.h), rx: 3, fill: color, opacity: i === peak ? "1" : ".55" }));
    if (i % 3 === 0) kids.push(h("text", { key: "t" + i, x: r1(g.x + g.w / 2), y: HH - 6, "text-anchor": "middle" }, (i < 10 ? "0" : "") + i));
  });
  const pg = peak >= 0 ? geo[peak] : undefined;
  if (pg) kids.push(h("text", { key: "peak", x: r1(pg.x + pg.w / 2), y: r1(Math.max(10, pg.y - 3)), "text-anchor": "middle", class: "d-ins-tx-peak" }, peakLabel));
  return svg(`0 0 ${HW} ${HH}`, label, kids);
}

export interface ColOpts {
  width?: number;
  height: number;
  color: string;
  first?: string;
  last?: string;
  // labels/values draw a caption under and a value over every bar (a short
  // series such as a week of commits).
  labels?: string[];
  values?: string[];
  gap?: number;
}

export function colGeometry(vals: number[], width: number, plot: number, base: number, gap: number): HourGeom[] {
  const max = Math.max(0, ...vals);
  const w = vals.length > 0 ? width / vals.length : 0;
  return vals.map((v, i) => {
    const bh = max > 0 && v > 0 ? Math.max(1.5, (plot * v) / max) : 0;
    return { x: i * w + gap, y: base - bh, w: Math.max(1, w - 2 * gap), h: bh };
  });
}

export function cols(vals: number[], o: ColOpts, label: string): VNode {
  const width = o.width ?? 300;
  const captions = !!o.labels;
  const top = o.values ? 12 : 2;
  const base = o.height - (captions || o.first || o.last ? 12 : 2);
  const geo = colGeometry(vals, width, base - top, base, o.gap ?? 2);
  const kids: VNode[] = [];
  geo.forEach((g, i) => {
    if (g.h > 0) kids.push(h("rect", { key: "b" + i, x: r1(g.x), y: r1(g.y), width: r1(g.w), height: r1(g.h), rx: 2.5, fill: o.color, opacity: ".85" }));
    const cx = r1(g.x + g.w / 2);
    const cap = o.labels?.[i];
    if (cap !== undefined) kids.push(h("text", { key: "l" + i, x: cx, y: o.height - 1, "text-anchor": "middle" }, cap));
    const val = o.values?.[i];
    if (val !== undefined && g.h > 0) kids.push(h("text", { key: "v" + i, x: cx, y: r1(g.y - 3), "text-anchor": "middle", class: "d-ins-tx-peak" }, val));
  });
  if (!captions && o.first) kids.push(h("text", { key: "first", x: 0, y: o.height - 1 }, o.first));
  if (!captions && o.last) kids.push(h("text", { key: "last", x: width, y: o.height - 1, "text-anchor": "end" }, o.last));
  return svg(`0 0 ${width} ${o.height}`, label, kids);
}
