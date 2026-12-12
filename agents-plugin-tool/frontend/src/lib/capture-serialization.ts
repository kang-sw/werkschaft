import { validCaptureContext } from "./capture-context.ts";
import { validCaptureProjection } from "./capture-projection.ts";
import type { CaptureProjection } from "./capture-projection.ts";
import type { CaptureContext, CaptureLineageState } from "./window-capture-contract.ts";
import type { Rect } from "../preview-region-capture.ts";

const encoder = new TextEncoder();
const MAX_NOTE = 64 * 1024;
const MAX_CONTEXT = 16 * 1024;
const MAX_BLOCK = 6 * MAX_NOTE + MAX_CONTEXT + 512;
const bytes = (s: string): number => encoder.encode(s).length;
const object = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
// Escape syntax scanned by the inbox and composer, even inside JSON strings.
export function captureJSON(v: unknown): string {
  return JSON.stringify(v).replace(/"(?:\\.|[^"\\])*"/g, part => part.replace(/[\u005b<\u2028\u2029]/g, c => "\\u" + c.charCodeAt(0).toString(16).padStart(4, "0")));
}
export function boundedCaptureContext(raw: unknown, source: CaptureContext["source"]): CaptureContext | null {
  const valid = validCaptureContext(raw);
  if (!valid || valid.source !== source) return null;
  const nodes = valid.nodes.map(n => ({
    id: n.id, parent: n.parent, segment: n.segment, ...(n.text === undefined ? {} : { text: n.text }), children: n.children.slice(),
  }));
  const out: CaptureContext = { v: 1, source, hits: valid.hits.slice(), nodes, partial: valid.partial, truncated: valid.truncated };
  // Escapes can expand an otherwise valid context. Retain whole ancestor paths.
  while (bytes(captureJSON(out)) > MAX_CONTEXT && out.hits.length) {
    out.truncated = true;
    out.hits.pop();
    const table = new Map(out.nodes.map(n => [n.id, n])), used = new Set<number>();
    for (const hit of out.hits) {
      let id: number | null = hit;
      while (id !== null && !used.has(id)) { used.add(id); id = table.get(id)!.parent; }
    }
    out.nodes = out.nodes.filter(n => used.has(n.id)).map(n => ({
      id: n.id, parent: n.parent, segment: n.segment,
      ...(out.hits.includes(n.id) && n.text !== undefined ? { text: n.text } : {}),
      children: n.children.filter(id => used.has(id)),
    }));
  }
  return out;
}
export type WindowCapture = {
  card: "window"; rect: Rect; image: number | null; raster: "ok" | "image-removed";
  lineage: null; lineageState: CaptureLineageState; note: string; context?: CaptureContext; projection?: CaptureProjection | null;
};
export function boundedWindowCapture(raw: unknown): WindowCapture | null {
  if (!object(raw) || raw.card !== "window" || raw.path !== undefined ||
      raw.lineage !== null || typeof raw.lineageState !== "string" || !["none", "ok", "empty", "timeout", "unavailable"].includes(raw.lineageState) || typeof raw.note !== "string" ||
      raw.note.length > MAX_NOTE || bytes(raw.note) > MAX_NOTE || !object(raw.rect)) return null;
  const r = raw.rect;
  if (Object.keys(r).length !== 4 || !["x", "y", "width", "height"].every(k =>
    typeof r[k] === "number" && Number.isSafeInteger(r[k]) && r[k] >= 0 && r[k] <= 16384) || !r.width || !r.height) return null;
  const image = raw.image;
  if (!(image === null && raw.raster === "image-removed" ||
      typeof image === "number" && Number.isSafeInteger(image) && image > 0 && image <= 999999 && raw.raster === "ok")) return null;
  let context: CaptureContext | undefined;
  if (raw.context !== undefined) {
    if (!object(raw.context) || (raw.context.source !== "main" && raw.context.source !== "secondary")) return null;
    context = boundedCaptureContext(raw.context, raw.context.source) ?? undefined;
    if (!context) return null;
  }
  const projection = raw.projection == null ? raw.projection : validCaptureProjection(raw.projection);
  if (raw.projection != null && !projection) return null;
  return { card: "window", rect: { x: r.x as number, y: r.y as number, width: r.width as number, height: r.height as number },
    image: image as number | null, raster: image === null ? "image-removed" : "ok",
    lineage: null, lineageState: raw.lineageState as CaptureLineageState, note: raw.note,
    ...(context === undefined ? {} : { context }),
    ...(projection === undefined ? {} : { projection: projection as CaptureProjection | null }) };
}
export function windowCaptureBlock(raw: unknown): string {
  const c = boundedWindowCapture(raw);
  if (!c || !c.context) return "";
  const r = c.rect;
  return "Window capture v1 (" + r.width + "x" + r.height + " at " + r.x + "," + r.y + " css px) " +
    (c.image === null ? "[raster omitted: image removed]" : "[Image #" + c.image + "]") +
    "\nNote (JSON): " + captureJSON(c.note) + "\nContext (JSON): " + captureJSON(c.context) + "\nEnd window capture v1";
}
export type ReturnedWindowCapture = { start: number; end: number; capture: WindowCapture; imageSlots: number[] };
export function returnedWindowCaptureSlots(raw: unknown): ReturnedWindowCapture[] {
  if (!object(raw) || typeof raw.text !== "string") return [];
  const images = Array.isArray(raw.images) ? raw.images : [], nums = Array.isArray(raw.nums) ? raw.nums : [];
  if (raw.text.length > 65536 || images.length > 8 || nums.length > 8 ||
      (raw.nums !== undefined && (!Array.isArray(raw.nums) || nums.length !== images.length ||
        nums.some(n => typeof n !== "number" || !Number.isSafeInteger(n) || n <= 0 || n > 999999)))) return [];
  // Whole physical lines only. No parsing of a speculative prefix or arbitrary prose.
  const pattern = /^Window capture v1 \(([1-9][0-9]{0,4})x([1-9][0-9]{0,4}) at (0|[1-9][0-9]{0,4}),(0|[1-9][0-9]{0,4}) css px\) (?:\[Image #([1-9][0-9]{0,5})\]|(\[raster omitted: image removed\]))\nNote \(JSON\): ([^\n]*)\nContext \(JSON\): ([^\n]*)\nEnd window capture v1(?=\n|$)/gm;
  const out: ReturnedWindowCapture[] = [];
  for (const m of raw.text.matchAll(pattern)) {
    if (m[0].length > MAX_BLOCK || m[8]!.length > MAX_CONTEXT) continue;
    try {
      const image = m[5] ? Number(m[5]) : null;
      const capture = boundedWindowCapture({ card: "window", rect: { width: +m[1]!, height: +m[2]!, x: +m[3]!, y: +m[4]! },
        image, raster: image === null ? "image-removed" : "ok", lineage: null, lineageState: "none",
        note: JSON.parse(m[7]!), context: JSON.parse(m[8]!) });
      if (!capture || windowCaptureBlock(capture) !== m[0]) continue;
      const imageSlots: number[] = [];
      if (image !== null) {
        for (let i = 0; i < images.length; i++) if ((nums[i] || i + 1) === image) imageSlots.push(i);
        if (imageSlots.length !== 1 || typeof images[imageSlots[0]!] !== "string" || !images[imageSlots[0]!]) continue;
      }
      out.push({ start: m.index, end: m.index + m[0].length, capture, imageSlots });
    } catch { /* Malformed blocks stay literal. */ }
  }
  return out;
}
