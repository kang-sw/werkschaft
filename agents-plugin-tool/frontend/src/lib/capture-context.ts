import type { Rect, Size } from "../preview-region-capture.ts";
import type { CaptureContext, FrozenDOM, FrozenNode } from "./window-capture-contract.ts";

// Native readback starts at prepared paint. Review waits for the pixels
// and for metadata or this deadline, whichever comes first.
export const COLLECT_DEADLINE_MS = 750;
export const CONTEXT_MAX_HITS = 40;
export const CONTEXT_MAX_NODES = 1500;
export const FROZEN_MAX_EDGE = 16384;
export const LINEAGE_MAX_SEGMENTS = 12;
export const LINEAGE_SEGMENT_MAX = 120;
export const LINEAGE_TEXT_MAX = 200;
export const LINEAGE_MAX_CLASSES = 3;
const MAX_CHILDREN = 8;
const MAX_BYTES = 16 * 1024;
const MAX_FROZEN_BYTES = 2 * 1024 * 1024;
const encoder = new TextEncoder();
const bytes = (v: unknown): number => encoder.encode(JSON.stringify(v)).length;

// The root carries "hidden" while painting. Only the empty attribute marks controls.
export const CHROME_SELECTOR = '[data-camera-chrome=""],#camera,.wcam-layer,[data-pv-camera],[data-pv-capture-layer],.bpc-pop[data-kind="capture-note"]';
const excluded = '[hidden],[aria-hidden="true"],[data-ws-dom-exclude="1"],[data-daemon-confirm],[contenteditable]:not([contenteditable="false"]),[role="textbox"],[role="searchbox"]';
const privateTag = /^(form|fieldset|input|textarea|select|option|optgroup|output|datalist|script|style|template|noscript|meta|link|head|title|desc|defs|symbol|object|embed)$/i;
const sensitive = /password|passwd|secret|token|api[-_\s]?key|credential|cookie|bearer|private[-_\s]?key|auth[-_\s]?key|[?&]login=|ws_dashboard_|(?:sk-|ghp_|AIza)[\w-]{10,}|:\/\/|\b(?:blob|data|mailto):/i;
const controls = /[\x00-\x1f\x7f-\x9f\u202a-\u202e\u2066-\u2069]/;
const identifier = /^[a-z_][a-z0-9_-]{0,47}$/i;
const safeIdentifier = (v: string): boolean => identifier.test(v) && !sensitive.test(v) &&
  !/(?:[0-9a-f]{12}|\d{8}|[a-z0-9_]{24})/i.test(v);

export function safeCaptureText(v: string): boolean {
  return !sensitive.test(v) && !controls.test(v);
}

function record(v: unknown): v is Record<string, unknown> {
  return !!v && typeof v === "object" && !Array.isArray(v);
}
function exact(v: unknown, keys: string[]): v is Record<string, unknown> {
  if (!record(v) || Object.prototype.toString.call(v) !== "[object Object]") return false;
  for (const k in v) if (!Object.hasOwn(v, k) || !keys.includes(k)) return false;
  return true;
}
function list(v: unknown, max: number): v is unknown[] {
  if (!Array.isArray(v) || v.length > max) return false;
  let i = 0;
  for (const k in v) if (!Object.hasOwn(v, k) || k !== String(i++)) return false;
  return i === v.length;
}
function edge(v: unknown): v is number {
  return typeof v === "number" && Number.isFinite(v) && v > 0 && v <= FROZEN_MAX_EDGE;
}
export function validSize(v: unknown): v is Size {
  return record(v) && edge(v.width) && edge(v.height);
}
export function validRect(v: unknown): v is Rect {
  return exact(v, ["x", "y", "width", "height"]) && edge(v.width) && edge(v.height) &&
    Number.isFinite(v.x) && Number.isFinite(v.y) && (v.x as number) >= 0 && (v.y as number) >= 0;
}
const contains = (a: Rect, b: Rect): boolean => a.x <= b.x && a.y <= b.y &&
  a.x + a.width >= b.x + b.width && a.y + a.height >= b.y + b.height;
function clip(a: Rect, b: Rect): Rect | null {
  const x = Math.max(a.x, b.x), y = Math.max(a.y, b.y);
  const width = Math.min(a.x + a.width, b.x + b.width) - x;
  const height = Math.min(a.y + a.height, b.y + b.height) - y;
  return width > 0 && height > 0 ? { x, y, width, height } : null;
}
function bounded(s: unknown, n: number): s is string {
  return typeof s === "string" && s.length <= 2 * n && Array.from(s).length <= n && safeCaptureText(s);
}
function validLabel(n: Record<string, unknown>): boolean {
  if (!bounded(n.segment, LINEAGE_SEGMENT_MAX) || (n.text !== undefined && !bounded(n.text, LINEAGE_TEXT_MAX))) return false;
  const [base, ...classes] = n.segment.split(".");
  const [tag, id, extra] = base!.split("#");
  return !!tag && safeIdentifier(tag) && !privateTag.test(tag) && extra === undefined &&
    (id === undefined || safeIdentifier(id)) && classes.length <= LINEAGE_MAX_CLASSES && classes.every(safeIdentifier);
}

// Check shape and scalar limits before encoding anything from another realm.
export function validSnapshot(raw: unknown, viewport?: Size): FrozenDOM | null {
  if (!exact(raw, ["viewport", "nodes", "partial", "truncated"]) ||
      !exact(raw.viewport, ["width", "height"]) || !validSize(raw.viewport) ||
      (viewport && (viewport.width !== raw.viewport.width || viewport.height !== raw.viewport.height)) ||
      typeof raw.partial !== "boolean" || typeof raw.truncated !== "boolean" ||
      !list(raw.nodes, CONTEXT_MAX_NODES)) return null;
  const ids = new Set<number>(), bounds = { x: 0, y: 0, ...raw.viewport };
  for (const n of raw.nodes) {
    if (!exact(n, ["id", "parent", "segment", "text", "rect", "textRect", "rank"]) ||
        typeof n.id !== "number" || !Number.isSafeInteger(n.id) || ids.has(n.id) ||
        !(n.parent === null || typeof n.parent === "number" && ids.has(n.parent)) ||
        !Number.isFinite(n.rank) || !validLabel(n) || !validRect(n.rect) || !contains(bounds, n.rect) ||
        (n.text !== undefined) !== (n.textRect !== undefined) ||
        (n.textRect !== undefined && (!validRect(n.textRect) || !contains(n.rect, n.textRect)))) return null;
    ids.add(n.id);
  }
  return bytes(raw) <= MAX_FROZEN_BYTES ? raw as FrozenDOM : null;
}

export function validCaptureContext(raw: unknown): CaptureContext | null {
  if (!exact(raw, ["v", "source", "hits", "nodes", "partial", "truncated"]) || raw.v !== 1 || (raw.source !== "frame" && raw.source !== "main" && raw.source !== "secondary") ||
      typeof raw.partial !== "boolean" || typeof raw.truncated !== "boolean" ||
      !list(raw.hits, CONTEXT_MAX_HITS) || !raw.hits.every(Number.isSafeInteger) ||
      !list(raw.nodes, raw.hits.length * (1 + LINEAGE_MAX_SEGMENTS))) return null;
  const hits = new Set(raw.hits as number[]);
  if (hits.size !== raw.hits.length) return null;
  const table = new Map<number, CaptureContext["nodes"][number]>();
  for (const n of raw.nodes) {
    if (!exact(n, ["id", "parent", "segment", "text", "children"]) || !validLabel(n) ||
        typeof n.id !== "number" || !Number.isSafeInteger(n.id) || table.has(n.id) ||
        !(n.parent === null || typeof n.parent === "number" && table.get(n.parent)?.children.includes(n.id)) ||
        !list(n.children, MAX_CHILDREN) || !n.children.every(Number.isSafeInteger) ||
        new Set(n.children).size !== n.children.length || (!hits.has(n.id) && n.text !== undefined)) return null;
    table.set(n.id, n as CaptureContext["nodes"][number]);
  }
  for (const n of table.values()) if (n.children.some(id => table.get(id)?.parent !== n.id)) return null;
  const used = new Set<number>();
  for (const id of hits) {
    let node = table.get(id);
    if (!node) return null;
    for (let depth = 0; node; depth++) {
      if (depth > LINEAGE_MAX_SEGMENTS) return null;
      used.add(node.id);
      node = node.parent === null ? undefined : table.get(node.parent);
    }
  }
  return used.size === table.size && bytes(raw) <= MAX_BYTES ? raw as CaptureContext : null;
}

// Keep the existing preview-only contract; shared callers validate all sources.
export function validFrameContext(raw: unknown): CaptureContext | null {
  const context = validCaptureContext(raw);
  return context?.source === "frame" ? context : null;
}

export function regionContext(snapshot: FrozenDOM | null, rect: Rect, source: CaptureContext["source"]): CaptureContext {
  const out: CaptureContext = { v: 1, source, hits: [], nodes: [], partial: true, truncated: false };
  if (!snapshot || !validRect(rect)) return out;
  out.partial = snapshot.partial;
  out.truncated = snapshot.truncated;
  const x = rect.x + rect.width / 2, y = rect.y + rect.height / 2;
  const table = new Map(snapshot.nodes.map(n => [n.id, n]));
  const matches: FrozenNode[] = [];
  let centre: FrozenNode | undefined;
  for (const n of snapshot.nodes) {
    if (!clip(rect, n.rect)) continue;
    if (matches.length < CONTEXT_MAX_HITS) matches.push(n);
    else out.truncated = true;
    const r = n.rect;
    if (x >= r.x && y >= r.y && x < r.x + r.width && y < r.y + r.height &&
        (!centre || n.rank >= centre.rank)) centre = n;
  }
  if (centre) {
    // If the centre came after the cap, displace the last document-order hit.
    matches.splice(matches.indexOf(centre), 1);
    matches.unshift(centre);
  }

  // Admit whole paths, centre first. Each shared ancestor is stored once.
  const rows = new Map<number, CaptureContext["nodes"][number]>(), depths = new Map<number, number>();
  for (const hit of matches) {
    const path: FrozenNode[] = [];
    let n: FrozenNode | undefined = hit;
    while (n && !rows.has(n.id) && path.length <= LINEAGE_MAX_SEGMENTS) {
      path.push(n);
      n = n.parent === null ? undefined : table.get(n.parent);
    }
    let parent = n && rows.get(n.id);
    if (path.length && n && (!parent || depths.get(n.id)! + path.length > LINEAGE_MAX_SEGMENTS ||
        parent.children.length === MAX_CHILDREN)) {
      out.truncated = true;
      parent = undefined;
    }
    for (const item of path.reverse()) {
      const row: CaptureContext["nodes"][number] = {
        id: item.id, parent: parent?.id ?? null, segment: item.segment, children: [],
      };
      parent?.children.push(row.id);
      depths.set(row.id, parent ? depths.get(parent.id)! + 1 : 0);
      rows.set(row.id, row);
      parent = row;
    }
    const row = rows.get(hit.id)!;
    if (hit.text && hit.textRect && contains(rect, hit.textRect)) row.text = hit.text;
    out.hits.push(hit.id);
    out.nodes = [...rows.values()];
    if (bytes(out) > MAX_BYTES) {
      out.truncated = true;
      out.hits.pop();
      delete row.text;
      for (const item of path) rows.delete(item.id);
      const first = path[0];
      if (first?.parent != null && rows.get(first.parent)?.children.at(-1) === first.id) rows.get(first.parent)!.children.pop();
      out.nodes = [...rows.values()];
      break;
    }
  }
  return out;
}

export type CollectGuards = {
  deadline: number;
  maxNodes: number;
  exclude?: (el: Element) => boolean;
  visible?: (el: Element) => boolean;
  sensitiveInput?: (el: Element) => boolean;
  redact?: (text: string) => string;
  activeFrame?: Element;
  centre?: Element | null;
  onCentre?: (id: number) => void;
};

function segment(el: Element, state: FrozenDOM): string {
  let label = el.localName.toLowerCase();
  if (!safeIdentifier(label)) label = "element";
  const id = el.getAttribute("id");
  if (id && id.length > 48) state.truncated = true;
  if (id && safeIdentifier(id)) label += "#" + id;
  const raw = el.getAttribute("class") || "";
  const classes = raw.slice(0, 512).trim().split(/\s+/, LINEAGE_MAX_CLASSES + 1);
  if (raw.length > 512 || classes.length > LINEAGE_MAX_CLASSES) state.truncated = true;
  for (const c of classes.slice(0, LINEAGE_MAX_CLASSES)) {
    if (c.length > 48) state.truncated = true;
    if (!safeIdentifier(c)) continue;
    if (label.length + c.length + 1 > LINEAGE_SEGMENT_MAX) { state.truncated = true; break; }
    label += "." + c;
  }
  return label;
}

// Hit testing never returns these SVG containers, only their painted
// descendants; the outermost <svg> is returned. Rank them like
// pointer-transparent boxes: structure only, never an unseen layer.
const SVG_NS = "http://www.w3.org/2000/svg";
function svgContainer(el: Element): boolean {
  return el.namespaceURI === SVG_NS && (el.localName === "g" || el.localName === "a" || el.localName === "switch" ||
    (el.localName === "svg" && !!(el as SVGSVGElement).ownerSVGElement));
}

type Projection = { x: number; y: number; sx: number; sy: number; clip: Rect; current: () => boolean; omitText?: boolean };
function project(r: Rect, p: Projection): Rect {
  return { x: p.x + p.sx * r.x, y: p.y + p.sy * r.y, width: p.sx * r.width, height: p.sy * r.height };
}

// Computed colors may retain nonzero RGB channels at zero alpha, or use
// modern color spaces. Read their alpha without a canvas or layout probe.
// Paint servers and other unresolved paint are ambiguous: omit the excerpt.
function visiblePaint(paint: string): boolean {
  const match = /^(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color)\((.*)\)$/.exec(paint);
  if (!match) return false;
  const value = match[1]!;
  const alpha = value.includes("/") ? value.split("/").at(-1)! :
    /^(rgba|hsla)\(/.test(paint) ? value.split(",").at(-1)! : "1";
  return Number.parseFloat(alpha) > 0;
}

// Ranges report layout bounds even when these effects suppress all paint.
// Arbitrary clips/masks cannot prove an entire text node is visible. Keep
// their structure, but carry text suppression through the existing traversal.
function obscuresText(style: CSSStyleDeclaration): boolean {
  return !!(style.clip && style.clip !== "auto" || style.clipPath && style.clipPath !== "none" ||
    style.maskImage && style.maskImage !== "none" ||
    /url\(/.test(style.filter) || /opacity\(\s*0(?:\.0*)?%?\s*\)/.test(style.filter));
}

function visibleTextPaint(el: Element, style: CSSStyleDeclaration): boolean {
  if (style.fontSize === "0px" || style.getPropertyValue("-webkit-text-security") !== "none") return false;
  if (el.namespaceURI === "http://www.w3.org/2000/svg") {
    return visiblePaint(style.fill) && Number.parseFloat(style.fillOpacity) > 0 ||
      visiblePaint(style.stroke) && Number.parseFloat(style.strokeOpacity) > 0 && Number.parseFloat(style.strokeWidth) > 0;
  }
  return visiblePaint(style.webkitTextFillColor || style.color);
}

// Range bounds refer to the entire direct text node. Never shorten a box to
// fit the crop, or read an ancestor's aggregate text (including private children).
function directText(node: Text, row: FrozenNode, p: Projection, guards: CollectGuards, state: FrozenDOM): void {
  if (node.length > 2048) { state.truncated = true; return; }
  const raw = node.data.replace(/\s+/g, " ").trim();
  if (!raw) return;
  if (row.text) { state.truncated = true; return; }
  const clean = guards.redact ? guards.redact(raw) : raw;
  if (!clean || !safeCaptureText(clean)) return;
  const range = node.ownerDocument.createRange();
  range.selectNodeContents(node);
  const box = project(range.getBoundingClientRect(), p);
  if (!validRect(box) || !contains(p.clip, box) || !contains(row.rect, box)) return;
  const chars = Array.from(clean);
  if (chars.length > LINEAGE_TEXT_MAX) state.truncated = true;
  row.text = chars.slice(0, LINEAGE_TEXT_MAX).join("");
  row.textRect = box;
}

export function previewFrame(frame: HTMLIFrameElement): boolean {
  if (!frame.matches('.pv-sand-stage > iframe[sandbox="allow-scripts"]:not([srcdoc])')) return false;
  const url = new URL(frame.src, frame.ownerDocument.baseURI);
  return url.origin === frame.ownerDocument.defaultView?.origin && /^\/s\/[^/]+\/fs\/(?:o?cap|mock)\/[^/]+\//.test(url.pathname);
}

type SnapshotOwner = Window & {
  wsPreviewSnapshotOwner?: (frame: HTMLIFrameElement, token: string, maxNodes: number, remaining: number) => boolean;
};

// This function must be created in the direct owner's realm: Chromium uses
// the incumbent realm for MessageEvent.source, even for a same-origin caller.
export function registerPreviewSnapshotOwner(doc: Document): void {
  if (doc !== document) return;
  (window as SnapshotOwner).wsPreviewSnapshotOwner = (frame, token, maxNodes, remaining) => {
    if (!(frame instanceof HTMLIFrameElement) || doc !== window.document || !doc.documentElement.isConnected || frame.ownerDocument !== doc ||
        !frame.isConnected || !previewFrame(frame) || !frame.contentWindow ||
        typeof token !== "string" || !/^[a-f0-9-]{36}$/.test(token) ||
        !Number.isSafeInteger(maxNodes) || maxNodes <= 0 || maxNodes > CONTEXT_MAX_NODES ||
        !Number.isFinite(remaining) || remaining <= 0 || remaining > COLLECT_DEADLINE_MS) return false;
    const style = window.getComputedStyle(frame), box = frame.getBoundingClientRect();
    if (style.display === "none" || style.visibility !== "visible" || Number(style.opacity) === 0 ||
        box.width <= 0 || box.height <= 0) return false;
    // Construct the sole permitted payload here; never forward caller objects.
    frame.contentWindow.postMessage({ wsPreviewSnapshot: { token, maxNodes, remaining } }, "*");
    return true;
  };
}

// A WindowProxy survives navigation. Pin the owner chain, opaque origin,
// nonce, viewport and geometry, and invalidate the pending request on load.
function requestSnapshot(frame: HTMLIFrameElement, viewport: Size, maxNodes: number, deadline: number,
  current: () => boolean): Promise<FrozenDOM | null> {
  const owner = frame.ownerDocument.defaultView! as SnapshotOwner, target = frame.contentWindow;
  if (!target || !current() || !previewFrame(frame)) return Promise.resolve(null);
  const token = crypto.randomUUID();
  return new Promise(resolve => {
    const remaining = Math.max(0, deadline - performance.now());
    const timer = setTimeout(failed, remaining);
    function finish(value: FrozenDOM | null) {
      clearTimeout(timer);
      owner.removeEventListener("message", receive);
      frame.removeEventListener("load", failed);
      resolve(value);
    }
    function failed() { finish(null); }
    function receive(e: MessageEvent) {
      if (e.source !== target || e.origin !== "null" || e.data?.wsPreviewSnapshot?.token !== token) return;
      const raw = e.data.wsPreviewSnapshot.snapshot;
      try {
        finish(performance.now() < deadline && current() && previewFrame(frame) && target === frame.contentWindow &&
          Array.isArray(raw?.nodes) && raw.nodes.length <= maxNodes ? validSnapshot(raw, viewport) : null);
      } catch { failed(); } // A same-origin owner may have navigated away.
    }
    frame.addEventListener("load", failed);
    owner.addEventListener("message", receive);
    try {
      if (!current() || !previewFrame(frame)) { failed(); return; }
      if (owner.wsPreviewSnapshotOwner) {
        if (!owner.wsPreviewSnapshotOwner(frame, token, maxNodes, remaining)) failed();
      } else if (owner === window) {
        // Standalone/browser documents predate owner registration.
        target.postMessage({ wsPreviewSnapshot: { token, maxNodes, remaining } }, "*");
      } else failed();
    } catch { failed(); }
  });
}

type Entry = { row: FrozenNode; element?: Element; nested?: Entry[] };
type Layer = { row: FrozenNode; above: number; below: Layer[]; seen: boolean };
type PaintBudget = { probes: number; hits: number; deadline: number };

// One rank per box can represent ordinary stacking, including overlapping
// siblings whose own centres miss each other. Sample each distinct overlap
// while the document is frozen. Only adjacent admitted hits need an edge.
function rankDocument(entries: Entry[], doc: Document, p: Projection, budget: PaintBudget, state: FrozenDOM) {
  const layers = new Map<Element, Layer>();
  const boxes = new Map<string, Rect>();
  const repeated = new Set<Rect>();
  for (const { element, row } of entries) {
    if (!element) continue; // Pointer-transparent boxes still contribute structure.
    layers.set(element, { row, above: 0, below: [], seen: false });
    const r = row.rect;
    const key = [r.x, r.y, r.width, r.height].join();
    const existing = boxes.get(key);
    if (existing) repeated.add(existing);
    else boxes.set(key, r);
  }
  const sampled = new Set<string>();
  // Reserve some probes for the containing page when a busy session is visited first.
  const reserve = entries[0]?.row.parent == null ? 0 : Math.floor(budget.probes / 4);
  function sample(r: Rect) {
    const x = r.x + r.width / 2, y = r.y + r.height / 2;
    const key = x + "," + y;
    if (sampled.has(key)) return true;
    if (budget.probes <= reserve || budget.hits <= 0 || performance.now() >= budget.deadline) return false;
    budget.probes--;
    sampled.add(key);
    const hits = doc.elementsFromPoint((x - p.x) / p.sx, (y - p.y) / p.sy);
    const length = Math.min(hits.length, budget.hits, CONTEXT_MAX_NODES);
    budget.hits -= length;
    const seen = new Set<Layer>();
    let previous: Layer | undefined;
    for (let i = 0; i < length; i++) {
      const layer = layers.get(hits[i]!);
      if (!layer || seen.has(layer)) continue;
      seen.add(layer);
      layer.seen = true;
      if (previous) {
        previous.below.push(layer);
        layer.above++;
      }
      previous = layer;
    }
    return length === hits.length && performance.now() < budget.deadline;
  }

  // Sweep by left edge. Bound even unsuccessful comparisons (e.g. a
  // column of disjoint rows), distinct probes and total stack entries.
  const rects = [...boxes.values()].sort((a, b) => a.x - b.x);
  function measure() {
    // Prioritize coincident boxes and narrow crossings over ordinary
    // containment, which a probe at the inner box centre already covers.
    for (const r of repeated) if (!sample(r)) return false;
    let pairs = entries.length * 16;
    sweep: for (let i = 0; i < rects.length; i++) {
      const r = rects[i]!;
      for (let j = i + 1; j < rects.length && rects[j]!.x < r.x + r.width; j++) {
        if (--pairs < 0) { state.partial = true; break sweep; }
        if (pairs % 256 === 0 && performance.now() >= budget.deadline) return false;
        const other = rects[j]!;
        if (contains(r, other) || contains(other, r)) continue;
        const overlap = clip(r, other);
        if (overlap && !sample(overlap)) return false;
      }
    }
    return rects.every(sample);
  }
  let complete = false;
  try { complete = measure(); } catch { /* Unavailable hit testing. */ }
  if (!complete) state.partial = true;

  // Topological order keeps every sampled stack intact. A shape missed
  // by all samples or conflicting stacks (e.g. crossing 3D planes) cannot
  // be represented reliably by one rank. Keep the boxes and signal partial.
  const ready: Layer[] = [];
  for (const layer of layers.values()) {
    if (!layer.seen && complete) { state.partial = true; continue; }
    if (!layer.above) ready.push(layer);
  }
  ready.reverse();
  for (let i = 0; i < ready.length; i++) {
    const layer = ready[i]!;
    layer.row.rank = layers.size - i;
    for (const lower of layer.below) {
      lower.above--;
      if (!lower.above) ready.push(lower);
    }
  }
  for (const layer of layers.values()) if (layer.above) state.partial = true;
}

export async function collectFrozenDOM(doc: Document, guards: CollectGuards): Promise<FrozenDOM | null> {
  const view = doc.defaultView;
  if (!view || !Number.isFinite(guards.deadline) || !Number.isSafeInteger(guards.maxNodes)) return null;
  const viewport = { width: view.innerWidth, height: view.innerHeight };
  if (!validSize(viewport) || guards.maxNodes <= 0) return null;
  const state: FrozenDOM = { viewport, nodes: [], truncated: false, partial: false };
  const limit = Math.min(CONTEXT_MAX_NODES, guards.maxNodes);
  // Leave time for validation, JSON encoding and IPC inside the host budget.
  const deadline = Math.min(performance.now() + COLLECT_DEADLINE_MS, guards.deadline) - 45;
  const pending: Promise<void>[] = [];
  const paintBudget = { probes: Math.min(128, limit * 2), hits: limit * 8, deadline };
  let centre: FrozenNode | undefined;
  let visits = 0, count = 0, nextID = 0;
  const priority = new Map<Element, Element>();
  // Visit the displayed session before long rails or parked frames, then
  // splice it back into document order. No initial query over the whole DOM.
  let active = guards.activeFrame ?? guards.centre;
  while (active?.parentElement && priority.size < 96) {
    priority.set(active.parentElement, active);
    active = active.parentElement;
  }
  function exhausted(): boolean {
    if (performance.now() >= deadline) state.partial = true;
    else if (count < limit && visits < 6 * limit) return false;
    state.truncated = true;
    return true;
  }

  function frameChildren(frame: HTMLIFrameElement, entry: Entry, p: Projection, depth: number) {
    const width = frame.clientWidth, height = frame.clientHeight;
    if (!width || !height || !frame.offsetWidth || !frame.offsetHeight) return;
    const box = project(frame.getBoundingClientRect(), p);
    const sx = box.width / frame.offsetWidth, sy = box.height / frame.offsetHeight;
    const x = box.x + frame.clientLeft * sx, y = box.y + frame.clientTop * sy;
    const visible = clip({ x, y, width: width * sx, height: height * sy }, entry.row.rect);
    if (!visible) return;
    const ownerDoc = frame.ownerDocument, owner = ownerDoc.defaultView!;
    const target = frame.contentWindow, child = frame.contentDocument;
    const signature = () => {
      const r = frame.getBoundingClientRect();
      return [r.x, r.y, r.width, r.height, frame.clientWidth, frame.clientHeight,
        frame.clientLeft, frame.clientTop, frame.offsetWidth, frame.offsetHeight,
        frame.getAttribute("src"), frame.getAttribute("srcdoc"), frame.getAttribute("sandbox"),
        owner.innerWidth, owner.innerHeight, ownerDoc.documentElement.getAttribute("data-rid"),
        ownerDoc.documentElement.getAttribute("data-mode"), child?.documentElement.getAttribute("data-rid")].join("|");
    };
    const pinned = signature();
    const current = () => p.current() && owner.document === ownerDoc && ownerDoc.documentElement.isConnected &&
      frame.isConnected && frame.ownerDocument === ownerDoc && frame.contentWindow === target &&
      frame.contentDocument === child && signature() === pinned &&
      (!frame.matches("iframe.sframe") || (frame === guards.activeFrame && frame.matches(".on"))) &&
      !guards.exclude?.(frame);
    const nested: Projection = { x, y, sx, sy, clip: visible, current, omitText: p.omitText };
    if (child?.documentElement) {
      entry.nested = walk(child.documentElement, nested, entry.row.id, depth + 1);
      rankDocument(entry.nested, child, nested, paintBudget, state);
      return;
    }
    if (!previewFrame(frame)) { state.partial = true; return; }
    if (pending.length >= 8 || count >= limit) { state.partial = state.truncated = true; return; }
    // Reserve a share before dispatch so concurrent replies cannot overflow
    // the single native snapshot. IDs and order are independent of arrival.
    const budget = Math.min(limit - count, 256);
    const base = nextID;
    count += budget;
    nextID += budget;
    pending.push(requestSnapshot(frame, { width, height }, budget, deadline, current).then(snapshot => {
      if (!snapshot) { state.partial = true; return; }
      state.partial ||= snapshot.partial;
      state.truncated ||= snapshot.truncated;
      const ids = new Map<number, number>();
      entry.nested = [];
      for (const n of snapshot.nodes) {
        const rect = clip(project(n.rect, nested), visible);
        if (!rect) continue;
        const id = base + entry.nested.length + 1;
        const parent = n.parent === null ? entry.row.id : ids.get(n.parent) ?? entry.row.id;
        ids.set(n.id, id);
        const row: FrozenNode = { id, parent, segment: n.segment, rank: n.rank, rect };
        if (!nested.omitText && n.textRect && n.text) {
          const textRect = project(n.textRect, nested);
          if (contains(rect, textRect)) { row.text = n.text; row.textRect = textRect; }
        }
        entry.nested.push({ row });
      }
    }));
  }

  function walk(el: Element, p: Projection, parent: number | null, depth: number): Entry[] {
    if (depth >= 96) { state.truncated = true; return []; }
    if (exhausted()) return [];
    visits++;
    const name = el.getAttribute("id");
    // Some dashboard predicates inspect all input attributes. A larger
    // input still falls through to the unconditional form-control exclusion.
    if ((name && sensitive.test(name.slice(0, 128))) || el.matches(CHROME_SELECTOR + "," + excluded) || guards.exclude?.(el) ||
        (el.attributes.length <= 64 && guards.sensitiveInput?.(el)) || privateTag.test(el.localName) || (el as HTMLElement).isContentEditable) return [];
    const style = el.ownerDocument.defaultView!.getComputedStyle(el);
    if (style.display === "none" || style.visibility !== "visible" || style.contentVisibility === "hidden" ||
        Number(style.opacity) === 0 || (style.display !== "contents" && guards.visible && !guards.visible(el))) return [];
    if (!p.omitText && obscuresText(style)) p = { ...p, omitText: true };
    const r = project(el.getBoundingClientRect(), p);
    const rect = clip(r, p.clip);
    const result: Entry[] = [];
    let row: FrozenNode | undefined;
    if (rect && validRect(rect)) {
      row = { id: ++nextID, parent, segment: segment(el, state), rank: 0, rect };
      count++;
      const entry = { row, element: style.pointerEvents === "none" || svgContainer(el) ? undefined : el };
      if (el === guards.centre) {
        guards.onCentre?.(row.id);
        centre = row;
      }
      result.push(entry);
      parent = row.id;
      if (el.localName === "iframe") {
        try { frameChildren(el as HTMLIFrameElement, entry, p, depth); }
        catch { state.partial = true; }
        return result;
      }
    }
    if (el.localName === "iframe") return result;
    const cx = style.overflowX !== "visible", cy = style.overflowY !== "visible";
    if (style.display !== "contents" && (cx || cy)) {
      const element = el as HTMLElement;
      const sx = element.offsetWidth ? r.width / element.offsetWidth : p.sx;
      const sy = element.offsetHeight ? r.height / element.offsetHeight : p.sy;
      const visible = clip(p.clip, {
        x: cx ? r.x + el.clientLeft * sx : p.clip.x, y: cy ? r.y + el.clientTop * sy : p.clip.y,
        width: cx ? el.clientWidth * sx : p.clip.width, height: cy ? el.clientHeight * sy : p.clip.height,
      });
      if (!visible) return result;
      p = { ...p, clip: visible };
    }
    const first = priority.get(el);
    let preferred = first && walk(first, p, parent, depth + 1);
    for (let node = el.firstChild; node; node = node.nextSibling) {
      if (node === first) {
        if (preferred) result.push(...preferred);
        preferred = undefined;
      } else if (node.nodeType === 1) {
        if (exhausted()) break;
        result.push(...walk(node as Element, p, parent, depth + 1));
      } else {
        if (exhausted()) break;
        visits++;
        if (row && node.nodeType === 3 && !p.omitText && visibleTextPaint(el, style)) {
          directText(node as Text, row, p, guards, state);
        }
      }
    }
    if (preferred) result.push(...preferred);
    return result;
  }

  const root: Projection = { x: 0, y: 0, sx: 1, sy: 1, clip: { x: 0, y: 0, ...viewport },
    current: () => view.document === doc && doc.documentElement.isConnected &&
      view.innerWidth === viewport.width && view.innerHeight === viewport.height };
  const entries = walk(doc.documentElement, root, null, 0);
  // Finish every local probe before yielding to asynchronous frame replies.
  if (!centre) rankDocument(entries, doc, root, paintBudget, state);
  await Promise.all(pending);
  const ordered: Entry[] = [];
  function flatten(items: Entry[]) {
    for (const item of items) {
      ordered.push(item);
      if (item.nested) flatten(item.nested);
    }
  }
  flatten(entries);
  // A frame occupies one position in its owner's stack. Its contents
  // outrank the frame itself but cannot escape above the next sibling.
  let rank = 0;
  function compose(items: Entry[], interactive: boolean) {
    for (const { row, nested } of items.slice().sort((a, b) => a.row.rank - b.row.rank)) {
      row.rank = interactive && row.rank ? ++rank : 0;
      if (nested) compose(nested, row.rank > 0);
    }
  }
  compose(entries, true);
  // A preview query already hit-tested its exact centre in the responder.
  if (centre) centre.rank = rank + 1;
  let size = bytes(state);
  for (const { row } of ordered) {
    size += bytes(row) + 1;
    if (size > MAX_FROZEN_BYTES) { state.truncated = true; break; }
    state.nodes.push(row);
  }
  return state;
}
