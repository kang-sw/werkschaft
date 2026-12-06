import { studioText } from "./inspector.ts";

export const BACKDROP_ORDER = ["viewport", "mid-gray", "light", "dark"] as const;
export type BackgroundId = (typeof BACKDROP_ORDER)[number];

export interface BackgroundSpec {
  css: string;
  stops: readonly [number, string][];
  centerX: number;
  centerY: number;
  ink: string;
}

export interface StudioBackdropState {
  get(): BackgroundSpec;
  id(): BackgroundId;
  label(): string;
  cycle(): void;
  set(id: BackgroundId): void;
  subscribe(fn: () => void): () => void;
}

export interface ResolveBackdropOptions {
  theme?: "dark" | "light";
  stageCss?: string;
  doc?: Document;
}

const DARK_INK = "#e7e7e4";
const LIGHT_INK = "#1b1d22";

const DEFAULT_VIEWPORT: Record<"dark" | "light", BackgroundSpec> = {
  dark: {
    css: "radial-gradient(ellipse at 50% 42%, #232732 0%, #16181f 62%, #111216 100%)",
    stops: [[0, "#232732"], [0.62, "#16181f"], [1, "#111216"]],
    centerX: 0.5,
    centerY: 0.42,
    ink: DARK_INK,
  },
  light: {
    css: "radial-gradient(ellipse at 50% 42%, #f4f4ef 0%, #e4e5e0 68%, #dadbd5 100%)",
    stops: [[0, "#f4f4ef"], [0.68, "#e4e5e0"], [1, "#dadbd5"]],
    centerX: 0.5,
    centerY: 0.42,
    ink: LIGHT_INK,
  },
};

const PRESETS: Record<Exclude<BackgroundId, "viewport">, BackgroundSpec> = {
  "mid-gray": {
    css: "radial-gradient(ellipse at 50% 42%, #5c6270 0%, #434854 100%)",
    stops: [[0, "#5c6270"], [1, "#434854"]],
    centerX: 0.5,
    centerY: 0.42,
    ink: DARK_INK,
  },
  light: DEFAULT_VIEWPORT.light,
  dark: DEFAULT_VIEWPORT.dark,
};

function isLightTheme(doc: Document | undefined): boolean {
  if (!doc) return false;
  const htmlTheme = doc.documentElement?.getAttribute?.("data-theme");
  const appTheme = doc.getElementById?.("studioApp")?.getAttribute?.("data-theme");
  return htmlTheme === "light" || appTheme === "light";
}

function readStageCss(doc: Document | undefined): string {
  if (!doc) return "";
  const view = doc.defaultView;
  const readFrom = typeof view?.getComputedStyle === "function"
    ? (el: Element) => view.getComputedStyle(el)
    : typeof getComputedStyle === "function"
      ? (el: Element) => getComputedStyle(el)
      : undefined;
  if (!readFrom) return "";
  for (const el of [doc.getElementById?.("vp"), doc.getElementById?.("studioApp"), doc.documentElement]) {
    if (!el) continue;
    try {
      const value = readFrom(el)?.getPropertyValue?.("--rs-stage-bg")?.trim();
      if (value) return value;
    } catch {
      // Minimal test document doubles may not implement full DOM Nodes.
    }
  }
  return "";
}

function splitTopLevel(input: string, delimiter: string): string[] {
  const out: string[] = [];
  let depth = 0, start = 0;
  for (let i = 0; i < input.length; i++) {
    const ch = input[i]!;
    if (ch === "(") depth++;
    else if (ch === ")" && depth > 0) depth--;
    else if (depth === 0 && ch === delimiter) {
      out.push(input.slice(start, i).trim());
      start = i + 1;
    }
  }
  out.push(input.slice(start).trim());
  return out.filter(Boolean);
}

function splitWhitespaceTopLevel(input: string): string[] {
  const out: string[] = [];
  let depth = 0, start = -1;
  for (let i = 0; i < input.length; i++) {
    const ch = input[i]!;
    if (ch === "(") depth++;
    else if (ch === ")" && depth > 0) depth--;
    if (depth === 0 && /\s/.test(ch)) {
      if (start >= 0) {
        out.push(input.slice(start, i));
        start = -1;
      }
    } else if (start < 0) {
      start = i;
    }
  }
  if (start >= 0) out.push(input.slice(start));
  return out;
}

function parsePercentToken(token: string): number | undefined {
  const trimmed = token.trim().toLowerCase();
  if (trimmed === "0") return 0;
  const match = /^([+-]?(?:\d+\.?\d*|\.\d+))%$/.exec(trimmed);
  if (!match) return undefined;
  const value = Number(match[1]);
  return Number.isFinite(value) ? value / 100 : undefined;
}

function parseCenter(prelude: string): { centerX: number; centerY: number } {
  const atMatch = /\bat\s+(.+)$/i.exec(prelude);
  if (!atMatch) return { centerX: 0.5, centerY: 0.5 };
  const tokens = splitWhitespaceTopLevel(atMatch[1]!);
  const parsePos = (tok: string | undefined, axis: "x" | "y"): number | undefined => {
    if (!tok) return undefined;
    const lower = tok.toLowerCase();
    if (lower === "center") return 0.5;
    if (axis === "x") {
      if (lower === "left") return 0;
      if (lower === "right") return 1;
    } else {
      if (lower === "top") return 0;
      if (lower === "bottom") return 1;
    }
    return parsePercentToken(tok);
  };
  if (tokens.length === 1) {
    const only = tokens[0]!.toLowerCase();
    if (only === "top") return { centerX: 0.5, centerY: 0 };
    if (only === "bottom") return { centerX: 0.5, centerY: 1 };
    return { centerX: parsePos(tokens[0], "x") ?? 0.5, centerY: 0.5 };
  }
  return {
    centerX: parsePos(tokens[0], "x") ?? 0.5,
    centerY: parsePos(tokens[1], "y") ?? 0.5,
  };
}

function parseRgbChannels(color: string): [number, number, number] | undefined {
  const value = color.trim().toLowerCase();
  const hex = /^#([0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$/.exec(value);
  if (hex) {
    const digits = hex[1]!;
    if (digits.length === 3 || digits.length === 4) {
      return [
        parseInt(digits[0]! + digits[0]!, 16),
        parseInt(digits[1]! + digits[1]!, 16),
        parseInt(digits[2]! + digits[2]!, 16),
      ];
    }
    return [
      parseInt(digits.slice(0, 2), 16),
      parseInt(digits.slice(2, 4), 16),
      parseInt(digits.slice(4, 6), 16),
    ];
  }
  const rgb = /^rgba?\(\s*([^)]+)\s*\)$/.exec(value);
  if (rgb) {
    const parts = rgb[1]!.split(/[\s,/]+/).filter(Boolean);
    if (parts.length >= 3) {
      const ch = (s: string) => s.endsWith("%") ? Math.round(parseFloat(s) * 2.55) : Math.round(parseFloat(s));
      const r = ch(parts[0]!), g = ch(parts[1]!), b = ch(parts[2]!);
      if (Number.isFinite(r) && Number.isFinite(g) && Number.isFinite(b)) return [r, g, b];
    }
  }
  return undefined;
}

function relativeLuminance([r, g, b]: [number, number, number]): number {
  const lin = (v: number) => {
    const c = Math.max(0, Math.min(255, v)) / 255;
    return c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function pickInk(stops: readonly [number, string][], fallbackTheme: "dark" | "light"): string {
  let sum = 0, count = 0;
  for (const [, color] of stops) {
    const rgb = parseRgbChannels(color);
    if (rgb) {
      sum += relativeLuminance(rgb);
      count++;
    }
  }
  if (!count) return fallbackTheme === "light" ? LIGHT_INK : DARK_INK;
  return sum / count > 0.179 ? LIGHT_INK : DARK_INK;
}

function mixHex(a: [number, number, number], b: [number, number, number]): string {
  const hex = (n: number) => Math.max(0, Math.min(255, Math.round(n))).toString(16).padStart(2, "0");
  return `#${hex((a[0] + b[0]) / 2)}${hex((a[1] + b[1]) / 2)}${hex((a[2] + b[2]) / 2)}`;
}

function parseStageCss(css: string, fallbackTheme: "dark" | "light"): BackgroundSpec | undefined {
  const trimmed = css.trim();
  if (!trimmed) return undefined;
  const gradMatch = /^radial-gradient\(\s*([\s\S]*)\s*\)$/i.exec(trimmed);
  if (!gradMatch) {
    return {
      css: trimmed,
      stops: [[0, trimmed], [1, trimmed]],
      centerX: 0.5,
      centerY: 0.42,
      ink: pickInk([[0, trimmed]], fallbackTheme),
    };
  }
  const parts = splitTopLevel(gradMatch[1]!, ",");
  if (parts.length < 2) return undefined;
  const first = parts[0]!;
  const hasPrelude = /\b(ellipse|circle|closest-side|closest-corner|farthest-side|farthest-corner|at)\b/i.test(first);
  const { centerX, centerY } = hasPrelude ? parseCenter(first) : { centerX: 0.5, centerY: 0.5 };
  const rawStops = hasPrelude ? parts.slice(1) : parts;
  type ParsedStop = { color?: string; pos: number | null; hint?: number };
  const parsed: ParsedStop[] = [];
  for (const segment of rawStops) {
    const tokens = splitWhitespaceTopLevel(segment);
    if (!tokens.length) continue;
    const onlyPct = tokens.length === 1 ? parsePercentToken(tokens[0]!) : undefined;
    if (onlyPct !== undefined) {
      parsed.push({ pos: null, hint: onlyPct });
      continue;
    }
    const color = tokens[0]!;
    const positions = tokens.slice(1).map(parsePercentToken).filter((v): v is number => v !== undefined);
    if (!positions.length) {
      parsed.push({ color, pos: null });
    } else {
      for (const pos of positions) parsed.push({ color, pos });
    }
  }
  const colorEntries = parsed.filter((item): item is { color: string; pos: number | null } => item.color !== undefined);
  if (!colorEntries.length) return undefined;

  // Fill implicit positions per CSS Images 3: 0% first, 100% last, linear interpolation between.
  const firstEntry = colorEntries[0]!;
  const lastEntry = colorEntries[colorEntries.length - 1]!;
  if (firstEntry.pos === null) firstEntry.pos = 0;
  if (lastEntry.pos === null) lastEntry.pos = 1;
  let maxPos = firstEntry.pos;
  for (let i = 1; i < colorEntries.length; i++) {
    const item = colorEntries[i]!;
    if (item.pos !== null) {
      if (item.pos < maxPos) item.pos = maxPos;
      maxPos = item.pos;
    }
  }
  for (let i = 0; i < colorEntries.length;) {
    if (colorEntries[i]!.pos !== null) {
      i++;
      continue;
    }
    let j = i;
    while (j < colorEntries.length && colorEntries[j]!.pos === null) j++;
    const startPos = colorEntries[i - 1]!.pos!;
    const endPos = colorEntries[j]!.pos!;
    const span = j - i + 1;
    for (let k = i; k < j; k++) {
      colorEntries[k]!.pos = startPos + ((endPos - startPos) * (k - i + 1)) / span;
    }
    i = j;
  }

  // Synthesize explicit CSS color-interpolation midpoint hints between resolved stops.
  const resolved: [number, string][] = [];
  let entryIdx = 0;
  for (let i = 0; i < parsed.length; i++) {
    const item = parsed[i]!;
    if (item.color !== undefined) {
      const entry = colorEntries[entryIdx++]!;
      resolved.push([Math.max(0, Math.min(1, entry.pos!)), entry.color]);
      continue;
    }
    if (item.hint !== undefined && resolved.length > 0 && entryIdx < colorEntries.length) {
      const prevColor = resolved[resolved.length - 1]![1];
      const nextColor = colorEntries[entryIdx]!.color;
      const a = parseRgbChannels(prevColor), b = parseRgbChannels(nextColor);
      if (a && b) resolved.push([Math.max(0, Math.min(1, item.hint)), mixHex(a, b)]);
    }
  }
  return {
    css: trimmed,
    stops: resolved,
    centerX,
    centerY,
    ink: pickInk(resolved, fallbackTheme),
  };
}

export function resolveBackdrop(
  id: BackgroundId,
  options?: ResolveBackdropOptions | "dark" | "light",
): BackgroundSpec {
  if (id !== "viewport") return PRESETS[id];
  const opts: ResolveBackdropOptions = typeof options === "string" ? { theme: options } : options ?? {};
  const theme: "dark" | "light" = opts.theme ?? (isLightTheme(opts.doc) ? "light" : "dark");
  const liveCss = opts.stageCss !== undefined ? opts.stageCss : readStageCss(opts.doc);
  return parseStageCss(liveCss, theme) ?? DEFAULT_VIEWPORT[theme];
}

/** Paints `spec` onto a Canvas2D context, matching CSS `radial-gradient(ellipse farthest-corner at cx cy, ...)`. */
export function paintBackdrop(ctx: CanvasRenderingContext2D, w: number, h: number, spec: BackgroundSpec): void {
  if (!(w > 0 && h > 0) || !Number.isFinite(w) || !Number.isFinite(h)) return;
  const stops = spec.stops;
  if (!stops.length) {
    ctx.fillStyle = spec.css || PRESETS.dark.css;
    ctx.fillRect(0, 0, w, h);
    return;
  }
  const firstColor = stops[0]![1];
  if (stops.length === 1 || stops.every(([, color]) => color === firstColor)) {
    ctx.fillStyle = firstColor;
    ctx.fillRect(0, 0, w, h);
    return;
  }
  const cx = spec.centerX * w;
  const cy = spec.centerY * h;
  const dx = Math.max(cx, w - cx);
  const dy = Math.max(cy, h - cy);
  const rx = dx * Math.SQRT2;
  const ry = dy * Math.SQRT2;
  const r = Math.max(rx, ry);
  if (!(r > 0) || !Number.isFinite(r)) {
    ctx.fillStyle = firstColor;
    ctx.fillRect(0, 0, w, h);
    return;
  }
  const sx = rx / r;
  const sy = ry / r;
  ctx.save();
  ctx.translate(cx, cy);
  ctx.scale(sx, sy);
  const grad = ctx.createRadialGradient(0, 0, 0, 0, 0, r);
  for (const [offset, color] of stops) {
    grad.addColorStop(Math.max(0, Math.min(1, offset)), color);
  }
  ctx.fillStyle = grad;
  ctx.fillRect(-cx / sx, -cy / sy, w / sx, h / sy);
  ctx.restore();
}

interface InternalBackdropRecord {
  state: StudioBackdropState;
  observe(doc: Document): void;
  readonly mountedButtons: WeakSet<object>;
  readonly mountedDocs: WeakSet<object>;
}

const backdropRegistry = new WeakMap<Document, InternalBackdropRecord>();

export function studioBackdrop(doc: Document = document): StudioBackdropState {
  const existing = backdropRegistry.get(doc);
  if (existing) return existing.state;

  let index = 0;
  const listeners = new Set<() => void>();
  const observed = new WeakSet<object>();
  let observer: MutationObserver | undefined;

  const notify = () => {
    for (const fn of [...listeners]) fn();
  };

  const observe = (targetDoc: Document) => {
    const ObserverCtor = targetDoc.defaultView?.MutationObserver
      ?? (typeof MutationObserver === "function" ? MutationObserver : undefined);
    if (typeof ObserverCtor !== "function") return;
    if (!observer) {
      observer = new ObserverCtor(() => {
        if (BACKDROP_ORDER[index] === "viewport") notify();
      });
    }
    for (const target of [targetDoc.documentElement, targetDoc.getElementById?.("studioApp")]) {
      if (!target || typeof target !== "object" || observed.has(target)) continue;
      try {
        observer.observe(target, { attributes: true, attributeFilter: ["data-theme"] });
        observed.add(target);
      } catch {
        // Ignore minimal mock elements that are not DOM Nodes.
      }
    }
  };

  const state: StudioBackdropState = {
    get() {
      return resolveBackdrop(BACKDROP_ORDER[index]!, { doc });
    },
    id() {
      return BACKDROP_ORDER[index]!;
    },
    label() {
      return backdropLabel(BACKDROP_ORDER[index]!);
    },
    set(id: BackgroundId) {
      const next = BACKDROP_ORDER.indexOf(id);
      if (next >= 0 && next !== index) { index = next; notify(); }
    },
    cycle() {
      index = (index + 1) % BACKDROP_ORDER.length;
      notify();
    },
    subscribe(fn: () => void) {
      listeners.add(fn);
      return () => {
        listeners.delete(fn);
      };
    },
  };

  observe(doc);
  backdropRegistry.set(doc, {
    state,
    observe,
    mountedButtons: new WeakSet<object>(),
    mountedDocs: new WeakSet<object>(),
  });
  return state;
}

const BACKDROP_PRESET_KEYS: Record<BackgroundId, string> = {
  viewport: "js.companion.rig_studio.backdrop.viewport",
  "mid-gray": "js.companion.rig_studio.backdrop.mid_gray",
  light: "js.companion.rig_studio.backdrop.light",
  dark: "js.companion.rig_studio.backdrop.dark",
};

/** Localized tooltip/aria-label for the active backdrop preset. */
export function backdropLabel(state: StudioBackdropState | BackgroundId): string {
  const id = typeof state === "string" ? state : state.id();
  const preset = studioText(BACKDROP_PRESET_KEYS[id]);
  const tooltip = studioText("js.companion.rig_studio.backdrop.tooltip", preset);
  // Keep distinct preset identity when wsT is absent (tests without i18n runtime).
  return tooltip === "js.companion.rig_studio.backdrop.tooltip"
    ? `${studioText("js.companion.rig_studio.backdrop.label")}: ${preset}`
    : tooltip;
}

export function mountStudioBackdrop(doc: Document = document): StudioBackdropState {
  const state = studioBackdrop(doc);
  const record = backdropRegistry.get(doc)!;
  record.observe(doc);

  const button = doc.getElementById?.("btnStudioBackdrop") as HTMLElement | null;

  const sync = () => {
    const id = state.id();
    const spec = state.get();
    const label = backdropLabel(state);
    const vp = doc.getElementById?.("vp") as HTMLElement | null;
    if (vp) {
      vp.style.background = spec.css;
      if (vp.dataset) vp.dataset.backgroundId = id;
    }
    const btn = doc.getElementById?.("btnStudioBackdrop") as HTMLElement | null;
    if (btn) {
      btn.style?.setProperty?.("--rsa-backdrop", spec.css);
      if (btn.dataset) btn.dataset.backgroundId = id;
      btn.title = label;
      btn.setAttribute?.("aria-label", label);
    }
  };

  if (button && !record.mountedButtons.has(button)) {
    record.mountedButtons.add(button);
    button.addEventListener("click", () => state.cycle());
  }
  if (!record.mountedDocs.has(doc)) {
    record.mountedDocs.add(doc);
    state.subscribe(sync);
  }
  sync();
  return state;
}
