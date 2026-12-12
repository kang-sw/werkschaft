import type { CaptureContext } from "./window-capture-contract.ts";

export type CaptureProjection = {
  v: 1;
  method: "intersect" | "center";
  context: string[];
  ancestorsTruncated: boolean;
  center: string | null;
  items: { selector: string; text: string }[];
  itemsTruncated: boolean;
  budgetTruncated: boolean;
};
export const CAPTURE_DOM_BUDGET = 2048;
const encoder = new TextEncoder();
const controls = /[\x00-\x1f\x7f-\x9f\u2028\u2029]/;
// Match the wire grammar's Unicode whitespace set, including NEL, excluding BOM.
const spaces = /[\u0009-\u000d\u0020\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/;
const loneSurrogate = /[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/;
const entities: Record<string, string> = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" };
const protectImages = (s: string): string => s.replace(/\[Image #([1-9][0-9]{0,5})\]/g, "&#91;Image #$1]");
export function escapeCaptureText(s: string): string {
  return protectImages(s.replace(/[&<>]/g, c => entities[c]!));
}
export function escapeCaptureAttr(s: string): string {
  return protectImages(s.replace(/[&<>"]/g, c => entities[c]!));
}
export function serializeCaptureDOM(p: CaptureProjection): string {
  const lines = ['<ws:dom untrusted="page-data" method="' + p.method + '" incomplete="true"' +
    (p.itemsTruncated ? ' items-truncated="true"' : "") + (p.budgetTruncated ? ' budget-truncated="true"' : "") + ">"];
  if (p.context.length) lines.push("<ws:context" + (p.ancestorsTruncated ? ' ancestors-truncated="true"' : "") + ">" +
    escapeCaptureText(p.context.join(" > ")) + "</ws:context>");
  if (p.center !== null) lines.push('<ws:center selector="' + escapeCaptureAttr(p.center) + '"/>');
  for (const item of p.items) lines.push('<ws:item selector="' + escapeCaptureAttr(item.selector) + '">' +
    escapeCaptureText(item.text) + "</ws:item>");
  return [...lines, "</ws:dom>"].join("\n");
}
const fits = (p: CaptureProjection): boolean => encoder.encode(serializeCaptureDOM(p)).length <= CAPTURE_DOM_BUDGET;
function cut(s: string, units: number): string {
  const end = s.slice(0, units);
  return /[\ud800-\udbff]$/.test(end) ? end.slice(0, -1) : end;
}
function dropCodePoint(s: string): string {
  return cut(s, s.length - 1);
}
export function fitCaptureProjection(p: CaptureProjection): CaptureProjection {
  const out = { ...p, context: p.context.slice(), items: p.items.map(item => ({ ...item })) };
  for (let i = out.items.length - 1; i >= 0 && !fits(out); i--) {
    const item = out.items[i]!;
    while (item.text && !fits(out)) {
      out.budgetTruncated = true;
      item.text = dropCodePoint(item.text);
    }
  }
  while (out.context.length && !fits(out)) {
    out.context.shift();
    // The ancestor flag belongs to the optional context element.
    out.ancestorsTruncated = out.context.length > 0;
    out.budgetTruncated = true;
  }
  while (out.items.length > 1 && !fits(out)) {
    out.items.pop();
    out.itemsTruncated = out.budgetTruncated = true;
  }
  return out;
}
function exact(raw: unknown, keys: string[]): raw is Record<string, unknown> {
  if (raw === null || typeof raw !== "object" || Array.isArray(raw)) return false;
  const proto: unknown = Object.getPrototypeOf(raw);
  return (proto === Object.prototype || proto === null) && Reflect.ownKeys(raw).length === keys.length &&
    keys.every(k => Object.hasOwn(raw, k));
}
function list(raw: unknown, max: number): raw is unknown[] {
  return Array.isArray(raw) && raw.length <= max && Reflect.ownKeys(raw).length === raw.length + 1 &&
    Array.from({ length: raw.length }, (_, i) => Object.hasOwn(raw, i)).every(Boolean);
}
function segment(raw: unknown): raw is string {
  return typeof raw === "string" && raw.length > 0 && raw.length <= 120 &&
    !spaces.test(raw) && !controls.test(raw) && !loneSurrogate.test(raw);
}
function selector(raw: unknown): raw is string {
  return typeof raw === "string" && raw.length <= 120 && raw.split(" > ").every(segment);
}
function excerpt(raw: unknown): raw is string {
  return typeof raw === "string" && raw.length <= 80 && !controls.test(raw) && !loneSurrogate.test(raw);
}
export function validCaptureProjection(raw: unknown): CaptureProjection | null {
  if (!exact(raw, ["v", "method", "context", "ancestorsTruncated", "center", "items", "itemsTruncated", "budgetTruncated"]) ||
      raw.v !== 1 || (raw.method !== "intersect" && raw.method !== "center") ||
      !list(raw.context, 6) || !raw.context.every(segment) || typeof raw.ancestorsTruncated !== "boolean" ||
      (raw.ancestorsTruncated && !raw.context.length) || !(raw.center === null || selector(raw.center)) ||
      !list(raw.items, 5) || (!raw.items.length && raw.center === null) ||
      typeof raw.itemsTruncated !== "boolean" || typeof raw.budgetTruncated !== "boolean") return null;
  const items: CaptureProjection["items"] = [];
  for (const item of raw.items) {
    if (!exact(item, ["selector", "text"]) || !selector(item.selector) || !excerpt(item.text)) return null;
    items.push({ selector: item.selector, text: item.text });
  }
  return fitCaptureProjection({ v: 1, method: raw.method, context: raw.context.slice(),
    ancestorsTruncated: raw.ancestorsTruncated, center: raw.center, items,
    itemsTruncated: raw.itemsTruncated, budgetTruncated: raw.budgetTruncated });
}
function normalizedExcerpt(text: string): string {
  return cut(text.replace(/[\s\x00-\x1f\x7f-\x9f]+/g, " ").trim(), 80);
}
// The collector's segment is opaque for selectors. Only semantic matching
// reads its tag and syntactic .class suffixes; it never rewrites dot-bearing IDs.
// Card-like means a class token containing card/tile/item/row/entry/cell.
function semantic(s: string): boolean {
  return /^(button|a|input|select|textarea|label|li|tr)(?=[.#]|$)/i.test(s) ||
    [...s.matchAll(/\.([^.#]+)/g)].some(m => /card|tile|item|row|entry|cell/i.test(m[1]!));
}
export function projectCaptureContext(context: CaptureContext): CaptureProjection | null {
  type Node = CaptureContext["nodes"][number];
  const table = new Map(context.nodes.map(n => [n.id, n]));
  function path(node: Node): Node[] {
    const nodes: Node[] = [], seen = new Set<number>();
    for (let n: Node | undefined = node; n && !seen.has(n.id); n = n.parent === null ? undefined : table.get(n.parent)) {
      seen.add(n.id);
      nodes.push(n);
    }
    return nodes.reverse();
  }
  const candidates: { node: Node; hit: Node; path: Node[] }[] = [], seen = new Set<number>();
  for (const id of context.hits) {
    const hit = table.get(id);
    if (!hit) continue;
    const ownPath = path(hit);
    const node = ownPath.slice().reverse().find(n => semantic(n.segment)) ?? hit;
    if (seen.has(node.id)) continue;
    seen.add(node.id);
    candidates.push({ node, hit, path: path(node) });
  }
  // Identity is the recorded node ID, never the selector or excerpt. Remove
  // strict ancestor containers before applying the item cap; retain the centre.
  const leaves = candidates.filter(c => !candidates.some(other => other.node.id !== c.node.id &&
    other.path.some(n => n.id === c.node.id)));
  const kept = leaves.slice(0, 5);
  const first = candidates[0];
  const center = first && !kept.some(c => c.node.id === first.node.id) ? first : null;
  const targets = center ? [...kept, center] : kept;
  if (!targets.length) return null;
  let common = targets[0]!.path.slice();
  for (const target of targets.slice(1)) {
    let i = 0;
    while (i < common.length && common[i]!.id === target.path[i]?.id) i++;
    common = common.slice(0, i);
  }
  const lca = common.at(-1);
  const ancestors = lca && targets.some(c => c.node.id === lca.id) ? common.slice(0, -1) : common;
  function relative(c: typeof targets[number]): string {
    let segments = c.path.slice(common.length).map(n => n.segment);
    if (!segments.length) segments = [c.node.segment];
    while (segments.length > 1 && segments.join(" > ").length > 120) segments.shift();
    return segments.join(" > ");
  }
  return validCaptureProjection({ v: 1, method: "intersect", context: ancestors.slice(-6).map(n => n.segment),
    ancestorsTruncated: ancestors.length > 6, center: center ? relative(center) : null,
    items: kept.map(c => ({ selector: relative(c), text: normalizedExcerpt(c.node.text ?? c.hit.text ?? "") })),
    itemsTruncated: leaves.length > 5, budgetTruncated: false });
}
export function legacyLineageProjection(lineage: { chain: string[]; target: string; text: string } | null): CaptureProjection | null {
  if (!lineage || !selector(lineage.target)) return null;
  let context = lineage.chain.slice(-6);
  // Invalid roots cannot anchor a selector. Keep only the contiguous valid tail.
  let invalid = -1;
  for (let i = 0; i < context.length; i++) if (!segment(context[i])) invalid = i;
  context = context.slice(invalid + 1);
  return validCaptureProjection({ v: 1, method: "center", context,
    ancestorsTruncated: context.length > 0 && (lineage.chain.length > 6 || invalid >= 0), center: null,
    items: [{ selector: lineage.target, text: cut(lineage.text, 80) }], itemsTruncated: false, budgetTruncated: false });
}
// answered means every participating collector answered successfully; hits is
// their total hit count. timedOut requires positive deadline evidence, not just
// a partial snapshot (which can also mean unavailable frames or bounded work).
export function captureLineageState(
  projection: CaptureProjection | null, outcome: { timedOut?: boolean; answered?: boolean; hits?: number },
): "ok" | "empty" | "timeout" | "unavailable" {
  if (projection && (projection.items.length || projection.center !== null)) return "ok";
  if (outcome.timedOut) return "timeout";
  if (outcome.answered && outcome.hits === 0) return "empty";
  return "unavailable";
}
