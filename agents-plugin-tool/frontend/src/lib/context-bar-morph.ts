// Morphing context bar above the session composer (#r-ctx). Hovering, or
// keyboard-focusing, the fixed 32px .sb-top row morphs the slim meter into a
// full-width segmented bar-pie with inline labels, elbow-leader callouts and
// a self-only telemetry strip; everything the reveal paints is
// pointer-events:none, so the row is the only hit zone and its box never
// changes. A click (or Enter/Space on the meter) announces
// ws:session-usage-open for the session telemetry view. The server re-renders
// #r-ctx on every SSE tick, so every listener is delegated from the document
// and the open state lives on the region, re-applied to swapped-in markup.
// Geometry is planned by context-bar-morph-layout.ts.

import {
  defaultReadout,
  freeReadout,
  inkFor,
  LANE_H,
  layoutBar,
  planScrub,
  parseCssColor,
  segmentReadout,
  CHIP_PAD,
  type BarFigures,
  type Callout,
  type FontKind,
  type Layout,
  type LayoutInput,
  type LaneName,
  type Measure,
  type PlacedSegment,
  type ReadoutVariant,
  type SegmentInput,
} from "./context-bar-morph-layout.ts";
import { dispatchSessionUsageOpen } from "./session-usage-events.ts";

const SVGNS = "http://www.w3.org/2000/svg";
const ROW = "#r-ctx .sb-top";

/** Hover intent: the row opens only after the pointer rests on it this long. */
export const HOVER_OPEN_DELAY_MS = 1000;

/** CSS fonts of each measured role; S and M stand for the sans and mono stacks. */
const FONTS: Record<FontKind, string> = {
  name: "700 11px S",
  pct: "800 11px S",
  sub: "600 10px M",
  cname: "600 10.5px S",
  cpct: "800 10.5px S",
  ctok: "500 10px M",
  ro: "600 11px S",
  robig: "800 13px S",
  romono: "600 11px M",
  th: "600 10px S",
  thb: "700 10px M",
};

interface Planned {
  layout: Layout;
  segEls: HTMLElement[];
  figures: BarFigures;
  /** Resting layout input (default readout) and the inks, kept for scrub re-planning. */
  input: LayoutInput;
  inks: string[];
  /** Layout currently painted (the resting one or a scrub re-plan). */
  applied: Layout;
}

interface State {
  hover: boolean;
  /** Hover-intent timer scheduled but not yet elapsed. */
  hoverPending: boolean;
  hoverTimer: number | null;
  focus: boolean;
  /** Last pointer x inside the row (client coordinates), replayed after a swap. */
  lastX: number | null;
  scrubKey: string | null;
  planned: Planned | null;
  region: HTMLElement | null;
  moRegion: MutationObserver | null;
  moHost: MutationObserver | null;
  ro: ResizeObserver | null;
  frame: number;
}

const mounted = new WeakSet<Document>();

/** mount wires the controller to doc once; later calls are no-ops. */
export function mount(doc: Document): () => void {
  if (mounted.has(doc)) return () => {};
  mounted.add(doc);
  const view = doc.defaultView;
  if (!view) {
    mounted.delete(doc);
    return () => {};
  }
  const win: Window & typeof globalThis = view;
  const st: State = { hover: false, hoverPending: false, hoverTimer: null, focus: false, lastX: null, scrubKey: null, planned: null, region: null, moRegion: null, moHost: null, ro: null, frame: 0 };

  let canvas: CanvasRenderingContext2D | null = null;
  let fontCache = new Map<string, number>();
  const measure: Measure = (text, kind) => {
    const key = kind + "\u0000" + text;
    const hit = fontCache.get(key);
    if (hit !== undefined) return hit;
    if (!canvas) canvas = doc.createElement("canvas").getContext("2d");
    let w = text.length * 6.5;
    if (canvas) {
      const cs = win.getComputedStyle(doc.documentElement);
      const sans = cs.getPropertyValue("--wb-sans").trim() || "system-ui, sans-serif";
      const mono = cs.getPropertyValue("--wb-mono").trim() || "ui-monospace, monospace";
      const spec = FONTS[kind];
      canvas.font = spec.endsWith(" M") ? spec.slice(0, -1) + mono : spec.slice(0, -1) + sans;
      w = canvas.measureText(text).width;
    }
    fontCache.set(key, w);
    return w;
  };

  const compact = (): boolean => doc.documentElement.getAttribute("data-compact") === "1";
  const regionEl = (): HTMLElement | null => doc.getElementById("r-ctx");
  const rowIn = (region: HTMLElement | null): HTMLElement | null => (region ? region.querySelector<HTMLElement>(".sb-top") : null);
  const rowOf = (t: EventTarget | null): HTMLElement | null => (t instanceof win.Element ? t.closest<HTMLElement>(ROW) : null);

  const cancelHoverTimer = (): void => {
    if (st.hoverTimer !== null) {
      win.clearTimeout(st.hoverTimer);
      st.hoverTimer = null;
    }
    st.hoverPending = false;
  };

  const scheduleHoverOpen = (): void => {
    if (compact() || st.hover || st.hoverPending) return;
    st.hoverPending = true;
    st.hoverTimer = win.setTimeout(() => {
      st.hoverTimer = null;
      st.hoverPending = false;
      if (compact()) return;
      st.hover = true;
      update();
    }, HOVER_OPEN_DELAY_MS);
  };

  // measureClosed pins the resting bar between the percentage and the token
  // text; offsets ignore the open state's transforms, so it is valid either way.
  function measureClosed(region: HTMLElement): void {
    const row = rowIn(region);
    const ctx = row?.querySelector<HTMLElement>(".sb-ctx");
    const pct = ctx?.querySelector<HTMLElement>(":scope > .sb-pct");
    const tok = ctx?.querySelector<HTMLElement>(":scope > .sb-tok");
    if (!ctx || !pct || !tok || compact()) return;
    region.style.setProperty("--sb-bl", Math.ceil(pct.offsetLeft + pct.offsetWidth + 10) + "px");
    region.style.setProperty("--sb-br", Math.ceil(ctx.clientWidth - tok.offsetLeft + 10) + "px");
  }

  function figuresOf(row: HTMLElement): BarFigures {
    const d = row.dataset;
    const pct = d["pct"] ?? "?";
    return {
      pct,
      tokens: d["tokens"] ?? "",
      known: pct !== "?",
      used: Number(d["used"]) || 0,
      track: Number(d["track"]) || 0,
      soft: Number(d["soft"]) || 0,
    };
  }

  function segmentInput(el: HTMLElement): SegmentInput {
    const d = el.dataset;
    const tokText = d["tok"] ?? "";
    return {
      key: d["k"] ?? "",
      name: d["label"] ?? "",
      tokens: Number(d["tokens"]) || 0,
      pctText: d["pct"] ?? "",
      tokText,
      tokShort: tokText.replace(/^~/, ""),
    };
  }

  function text(tag: string, cls: string, s: string): HTMLElement {
    const e = doc.createElement(tag);
    if (cls) e.className = cls;
    e.textContent = s;
    return e;
  }

  function paintReadout(ro: HTMLElement, variant: ReadoutVariant, key: string | null): void {
    const nodes: Node[] = [];
    for (const p of variant) {
      if (p.role === "swatch") nodes.push(text("i", "sw cbd-k-" + (key ?? ""), ""));
      else if (p.role === "sep") nodes.push(text("span", "sb-sep", p.text));
      else nodes.push(text("span", p.kind === "robig" ? "big" : p.kind === "romono" ? "mono" : "", p.text));
    }
    ro.replaceChildren(...nodes);
  }

  function paintLane(host: HTMLElement, name: LaneName, items: readonly Callout[], W: number): void {
    const svg = doc.createElementNS(SVGNS, "svg");
    svg.setAttribute("width", String(W));
    svg.setAttribute("height", String(LANE_H));
    svg.setAttribute("viewBox", "0 0 " + W + " " + LANE_H);
    const chips: Node[] = [svg];
    for (const it of items) {
      const s = it.seg.input;
      const g = doc.createElementNS(SVGNS, "g");
      g.setAttribute("class", "cbd-k-" + s.key);
      const path = doc.createElementNS(SVGNS, "path");
      path.setAttribute("data-k", s.key);
      path.setAttribute("d", it.pts.map((p, i) => (i ? "L" : "M") + p[0].toFixed(1) + " " + p[1].toFixed(1)).join(" "));
      const tip = it.pts[0]!;
      const dir = name === "top" ? -1 : 1;
      const tri = doc.createElementNS(SVGNS, "polygon");
      tri.setAttribute("data-k", s.key);
      tri.setAttribute("points", [[tip[0] - 3, tip[1] + dir * 4.5], [tip[0] + 3, tip[1] + dir * 4.5], [tip[0], tip[1]]].map((p) => p[0]!.toFixed(1) + "," + p[1]!.toFixed(1)).join(" "));
      g.append(path, tri);
      svg.append(g);
      const co = doc.createElement("span");
      co.className = "sb-co cbd-k-" + s.key;
      co.dataset["k"] = s.key;
      co.style.left = it.l.toFixed(1) + "px";
      co.style.width = it.w + "px";
      co.append(doc.createElement("i"), s.name, text("strong", "", s.pctText), text("em", "", s.tokShort));
      chips.push(co);
    }
    host.replaceChildren(...chips);
  }

  // applyLayout paints a planned layout: inline labels, callout lanes and the
  // readout box with its variant. Used for the resting plan and scrub re-plans.
  function applyLayout(row: HTMLElement, P: Planned, layout: Layout, variant: ReadoutVariant, key: string | null): void {
    const W = P.input.W;
    layout.plan.segs.forEach((p: PlacedSegment, i) => {
      const sl = P.segEls[i]?.querySelector<HTMLElement>(".sb-sl");
      if (!sl) return;
      sl.className = "sb-sl " + P.inks[i] + (p.tier ? " t-" + p.tier + " fit" : "");
      const s = p.input;
      if (!p.tier) sl.replaceChildren();
      else if (p.tier === "a") sl.replaceChildren(text("b", "", s.name), text("em", "", s.tokText + " \u00b7 " + s.pctText));
      else sl.replaceChildren(text("b", "", s.name), text("strong", "", s.pctText));
    });
    const top = row.querySelector<HTMLElement>(".sb-lane.top");
    const bot = row.querySelector<HTMLElement>(".sb-lane.bot");
    if (top) paintLane(top, "top", layout.plan.lanes.top, W);
    if (bot) paintLane(bot, "bot", layout.plan.lanes.bot, W);
    const ro = row.querySelector<HTMLElement>(".sb-ro");
    const r = layout.readout;
    if (ro) {
      ro.classList.toggle("chip", r.mode === "chip");
      ro.style.left = r.x0.toFixed(1) + "px";
      ro.style.width = Math.max(0, r.x1 - r.x0).toFixed(1) + "px";
      paintReadout(ro, variant, key);
    }
    P.applied = layout;
  }

  // render plans the open bar once (per open, swap or resize): one read phase,
  // then one write phase.
  function render(region: HTMLElement): void {
    const row = rowIn(region);
    const ctx = row?.querySelector<HTMLElement>(".sb-ctx");
    if (!row || !ctx) { st.planned = null; return; }
    // read
    fontCache = new Map();
    const W = ctx.clientWidth;
    const segEls = Array.from(row.querySelectorAll<HTMLElement>(".sb-segment"));
    const segs = segEls.map(segmentInput);
    const inks = segEls.map((e) => {
      const rgb = parseCssColor(win.getComputedStyle(e).backgroundColor);
      return rgb ? inkFor(rgb) : "ink-l";
    });
    const thSoft = row.querySelector<HTMLElement>(".sb-th.soft");
    const thHard = row.querySelector<HTMLElement>(".sb-th.hard");
    const softLabelW = thSoft ? thSoft.offsetWidth : 0;
    const hardLabelW = thHard && thHard.textContent?.trim() ? thHard.offsetWidth : 0;
    const figures = figuresOf(row);
    const fillFrac = (Number(row.dataset["fill"]) || 0) / 100;
    const softFrac = figures.soft > 0 && figures.track > 0 && figures.soft < figures.track ? figures.soft / figures.track : null;
    const variants = defaultReadout(figures);
    const layout = layoutBar({ W, fillFrac, softFrac, softLabelW, hardLabelW, segs, readout: variants, measure });
    // write
    st.planned = { layout, segEls, figures, input: { W, fillFrac, softFrac, softLabelW, hardLabelW, segs, readout: variants, measure }, inks, applied: layout };
    applyLayout(row, st.planned, layout, variants[layout.readout.index] ?? [], null);
    // Threshold labels: the planned soft box (past or before its marker) and,
    // when one row cannot keep them apart, soft above hard (.stk rows).
    if (thSoft && layout.th.soft) thSoft.style.left = layout.th.soft.x0.toFixed(1) + "px";
    thSoft?.classList.toggle("stk", layout.th.stacked);
    thHard?.classList.toggle("stk", layout.th.stacked);
    thSoft?.classList.toggle("covered", layout.softCovered);
    thHard?.classList.toggle("covered", layout.hardCovered);
    st.scrubKey = null;
  }

  function clearScrub(region: HTMLElement | null): void {
    st.scrubKey = null;
    if (!region) return;
    region.classList.remove("sb-scrub");
    region.querySelectorAll(".sb-top .on").forEach((e) => e.classList.remove("on"));
    region.querySelector(".sb-lens")?.classList.remove("vis");
    const P = st.planned;
    const row = rowIn(region);
    if (P && row) showReadout(row, P, P.layout, null, null);
  }

  // showReadout paints a scrub (or resting) plan: a changed layout repaints
  // labels, lanes and the readout box; an unchanged one only the readout text.
  function showReadout(row: HTMLElement, P: Planned, layout: Layout, variants: readonly ReadoutVariant[] | null, key: string | null): void {
    const variant = (variants ?? P.input.readout)[layout.readout.index] ?? [];
    if (layout !== P.applied) {
      applyLayout(row, P, layout, variant, key);
      return;
    }
    const ro = row.querySelector<HTMLElement>(".sb-ro");
    if (ro) paintReadout(ro, variant, key);
  }

  function scrubAt(region: HTMLElement, clientX: number): void {
    const P = st.planned;
    const row = rowIn(region);
    const ctx = row?.querySelector<HTMLElement>(".sb-ctx");
    if (!P || !row || !ctx || !region.classList.contains("sb-open")) return;
    const x = clientX - ctx.getBoundingClientRect().left;
    const segs = P.layout.plan.segs;
    let found: PlacedSegment | null = null;
    for (const p of segs) if (p.w > 0 && x >= p.x0 && x < p.x1) found = p;
    const key = found ? found.key : "free";
    if (key === st.scrubKey) return;
    let variants: ReadoutVariant[] | null;
    if (found) variants = segmentReadout(found.input);
    else variants = freeReadout(P.figures, row.dataset["lFree"] ?? "", row.dataset["lToSoft"] ?? "");
    st.scrubKey = key;
    // Re-plan the readout for the scrub variants before the lanes are marked.
    const re = variants ? planScrub(P.input, P.layout, variants) : null;
    if (re && re.scrubbed) showReadout(row, P, re.layout, variants, found ? found.key : null);
    else showReadout(row, P, P.layout, null, null);
    region.classList.toggle("sb-scrub", !!found);
    P.segEls.forEach((e, i) => e.classList.toggle("on", !!found && segs[i]?.key === found.key));
    row.querySelectorAll<Element>(".sb-lane [data-k]").forEach((e) => e.classList.toggle("on", !!found && e.getAttribute("data-k") === found.key));
    const lens = row.querySelector<HTMLElement>(".sb-lens");
    if (lens) {
      if (found) {
        lens.className = "sb-lens vis cbd-k-" + found.key;
        lens.style.left = (found.x0 - 2).toFixed(1) + "px";
        lens.style.width = (Math.max(found.w, 3) + 4).toFixed(1) + "px";
      } else lens.classList.remove("vis");
    }
  }

  // setOpen applies the open state to the region; the plan is (re)built on
  // the closed→open edge only.
  function update(): void {
    const region = regionEl();
    if (!region) return;
    const open = !!rowIn(region) && !compact() && (st.hover || st.focus);
    const was = region.classList.contains("sb-open");
    if (open && !was) {
      measureClosed(region);
      render(region);
    }
    region.classList.toggle("sb-open", open);
    if (!open && was) clearScrub(region);
    if (open && st.lastX !== null) scrubAt(region, st.lastX);
  }

  function instant(region: HTMLElement): void {
    region.classList.add("sb-instant");
    win.requestAnimationFrame(() => win.requestAnimationFrame(() => region.classList.remove("sb-instant")));
  }

  // onSwap re-applies everything after the server replaced the row (or the
  // whole region): resting geometry, the open plan, scrub and focus.
  function onSwap(): void {
    watch();
    const region = st.region;
    if (!region) return;
    measureClosed(region);
    const open = !!rowIn(region) && !compact() && (st.hover || st.focus);
    if (!open) {
      region.classList.remove("sb-open");
      st.planned = null;
      return;
    }
    instant(region);
    region.classList.add("sb-open");
    render(region);
    if (st.lastX !== null) scrubAt(region, st.lastX);
    if (st.focus && (doc.activeElement === null || doc.activeElement === doc.body)) {
      restoring = true;
      region.querySelector<HTMLElement>(".sb-ctx")?.focus({ preventScroll: true });
      restoring = false;
    }
  }

  function onResize(): void {
    if (st.frame) return;
    st.frame = win.requestAnimationFrame(() => {
      st.frame = 0;
      const region = st.region;
      if (!region) return;
      measureClosed(region);
      if (region.classList.contains("sb-open")) {
        render(region);
        if (st.lastX !== null) scrubAt(region, st.lastX);
      }
    });
  }

  // watch follows the live region: its children (SSE swaps) and its parent's
  // children (the region element itself replaced), without a subtree.
  function watch(): void {
    const region = regionEl();
    if (region === st.region) return;
    st.moRegion?.disconnect();
    st.moHost?.disconnect();
    st.ro?.disconnect();
    st.region = region;
    st.planned = null;
    if (!region) return;
    st.moRegion = new win.MutationObserver(onSwap);
    st.moRegion.observe(region, { childList: true });
    if (region.parentNode) {
      st.moHost = new win.MutationObserver(() => { if (regionEl() !== st.region) onSwap(); });
      st.moHost.observe(region.parentNode, { childList: true });
    }
    if (typeof win.ResizeObserver === "function") {
      st.ro = new win.ResizeObserver(onResize);
      st.ro.observe(region);
    }
    measureClosed(region);
  }

  let restoring = false;
  const disposers: Array<() => void> = [];
  const on = <K extends keyof DocumentEventMap>(type: K, fn: (e: DocumentEventMap[K]) => void): void => {
    doc.addEventListener(type, fn as EventListener);
    disposers.push(() => doc.removeEventListener(type, fn as EventListener));
  };

  const announce = (row: HTMLElement): void => {
    cancelHoverTimer();
    dispatchSessionUsageOpen(doc, row.getAttribute("data-reply-id") ?? "");
  };

  on("mouseover", (e) => {
    const row = rowOf(e.target);
    if (row) {
      scheduleHoverOpen();
    } else if (st.hover || st.hoverPending) {
      cancelHoverTimer();
      st.hover = false;
      st.lastX = null;
      update();
    }
  });
  on("mouseout", (e) => {
    const row = rowOf(e.target);
    if (!row) return;
    const to = e.relatedTarget;
    if (to instanceof win.Node && row.contains(to)) return;
    cancelHoverTimer();
    st.hover = false;
    st.lastX = null;
    update();
  });
  on("mousemove", (e) => {
    const row = rowOf(e.target);
    if (!row) return;
    st.lastX = e.clientX;
    const region = regionEl();
    if (region) scrubAt(region, e.clientX);
  });
  on("focusin", (e) => {
    const row = rowOf(e.target);
    if (!row) return;
    const t = e.target as Element;
    if (restoring || t.matches(":focus-visible")) {
      cancelHoverTimer();
      st.focus = true;
      update();
    }
  });
  on("focusout", (e) => {
    const row = rowOf(e.target);
    if (!row || !st.focus) return;
    const to = e.relatedTarget;
    if (to instanceof win.Node && row.contains(to)) return;
    const t = e.target as Element;
    // A swap removes the focused meter; that is not the user leaving.
    queueMicrotask(() => {
      if (to === null && !t.isConnected) return;
      st.focus = false;
      update();
    });
  });
  on("click", (e) => {
    const row = rowOf(e.target);
    if (!row) return;
    if (compact() && !(e.target as Element).closest(".sb-ctx")) return;
    announce(row);
  });
  on("keydown", (e) => {
    if (e.key !== "Enter" && e.key !== " ") return;
    const t = e.target;
    if (!(t instanceof win.Element) || !t.matches("#r-ctx .sb-ctx")) return;
    const row = rowOf(t);
    if (!row) return;
    e.preventDefault();
    announce(row);
  });

  // The compact toggle flips data-compact on <html>: re-evaluate open state.
  const moCompact = new win.MutationObserver(() => {
    watch();
    if (compact()) {
      cancelHoverTimer();
      st.hover = false;
      st.lastX = null;
    }
    onResize();
    update();
  });
  moCompact.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-compact"] });
  disposers.push(() => moCompact.disconnect());

  if (doc.readyState === "loading") {
    const onReady = (): void => watch();
    doc.addEventListener("DOMContentLoaded", onReady, { once: true });
    disposers.push(() => doc.removeEventListener("DOMContentLoaded", onReady));
  } else {
    watch();
  }

  return () => {
    if (!mounted.has(doc)) return;
    mounted.delete(doc);
    cancelHoverTimer();
    if (st.frame) {
      const frame = st.frame;
      st.frame = 0;
      if (typeof win.cancelAnimationFrame === "function") win.cancelAnimationFrame(frame);
    }
    st.moRegion?.disconnect();
    st.moHost?.disconnect();
    st.ro?.disconnect();
    st.region = null;
    st.planned = null;
    for (const dispose of disposers.splice(0)) dispose();
  };
}
