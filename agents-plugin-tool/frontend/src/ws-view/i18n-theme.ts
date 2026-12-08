import type { MermaidConfig, Palette, Rgb, SharedMermaidState, WsViewGlobal } from "./types.ts";

export const VIEW_I18N: Record<string, string> = {
  "js.wb.copy": "Copy",
  "js.wb.copy.wrap": "Wrap long lines",
  "js.wb.copy.done": "Copied",
  "js.wb.view.cam.exit_fullscreen": "Exit fullscreen",
  "js.wb.view.cam.expand": "Expand",
  "js.wb.view.cam.fit": "Fit",
  "js.wb.view.cam.fit_title": "Fit diagram",
  "js.wb.view.cam.fullscreen": "Fullscreen",
  "js.wb.view.cam.reset": "Reset",
  "js.wb.view.cam.reset_title": "Reset position",
  "js.wb.view.cam.zoomin": "Zoom in",
  "js.wb.view.cam.zoomout": "Zoom out",
  "js.wb.view.deep.prefix": "Details",
  "js.wb.view.term.close": "Close",
  "js.wb.view.term.dialog": "Term details",
  "js.wb.view.term.hint.hover": "Click to pin · Hover card to keep open",
  "js.wb.view.term.hint.pinned": "Click chip again or press Esc to unpin",
  "js.wb.view.term.pinned": "Pinned"
};

export function viewT(key: string, ...args: unknown[]): string {
  var global = globalThis as unknown as WsViewGlobal;
  if (typeof global.wsT === "function") {
    var resolved = global.wsT.call(global, key, ...args);
    if (resolved && resolved !== key) return resolved;
  }
  var tpl = Object.prototype.hasOwnProperty.call(VIEW_I18N, key) ? VIEW_I18N[key]! : key;
  return tpl.replace(/\{(\d+)\}/g, function (m, idx) {
    var n = parseInt(idx, 10);
    return n >= 0 && n < args.length ? String(args[n]) : m;
  });
}


export const FALLBACK: Record<"dark" | "light", Palette> = {
  dark: {
    bg: "#121418", fg: "#e7e7e4", card: "#1e2024", muted: "#23262c", mutedFg: "#a2a6ad",
    primary: "#7aa2ff", primaryFg: "#0c1424", now: "#243457", onNow: "#d3defb",
    ok: "#6cc39a", fail: "#f0797e", warn: "#e0a36c", hot: "#fb923c", technical: "#26385e",
    announced: "#1f4433", onAnnounced: "#c6ead6", phThink: "#3d2f6b", onPhThink: "#ddd3fb"
  },
  light: {
    bg: "#f4f4f1", fg: "#1b1d21", card: "#ffffff", muted: "#e9e8e3", mutedFg: "#5f646b",
    primary: "#2b62d9", primaryFg: "#ffffff", now: "#2b62d9", onNow: "#ffffff",
    ok: "#1d7348", fail: "#c0262d", warn: "#c27a00", hot: "#d95d16", technical: "#2457c5",
    announced: "#1d7348", onAnnounced: "#ffffff", phThink: "#6a4fc4", onPhThink: "#ffffff"
  }
};

export function parseColor(s: string | null | undefined): Rgb | null {
  var h = /^#([0-9a-f]{6})$/i.exec(String(s || "").trim());
  if (h) return [parseInt(h[1]!.slice(0, 2), 16), parseInt(h[1]!.slice(2, 4), 16), parseInt(h[1]!.slice(4, 6), 16), 1];
  var n = String(s || "").match(/-?[\d.]+(?:e-?\d+)?%?/g);
  if (!n || n.length < 3) return null;
  var v = n.map(function (x) { return x.slice(-1) === "%" ? parseFloat(x) / 100 : parseFloat(x); });
  if (/^color\(/i.test(s || "")) v = [v[0]! * 255, v[1]! * 255, v[2]! * 255, v.length > 3 ? v[3]! : 1];
  else if (v.length < 4) v.push(1);
  return v as Rgb;
}

export function toHex(v: readonly number[]): string {
  return "#" + [0, 1, 2].map(function (i) {
    var x = Math.max(0, Math.min(255, Math.round(v[i]!)));
    return (x < 16 ? "0" : "") + x.toString(16);
  }).join("");
}

export function mix(fg: string, bg: string, w: number): string {
  const a = parseColor(fg), b = parseColor(bg);
  if (!a || !b) return fg;
  return toHex([0, 1, 2].map(function (i) { return a[i]! * w + b[i]! * (1 - w); }));
}

export function alpha(c: string, a: number): string {
  var v = parseColor(c);
  if (!v) return c;
  return "rgba(" + Math.round(v[0]!) + ", " + Math.round(v[1]!) + ", " + Math.round(v[2]!) + ", " + a + ")";
}

export function isDarkTheme(doc: Document = document): boolean {
  return doc.documentElement.getAttribute("data-theme") !== "light";
}

export function resolvePalette(dark: boolean, doc: Document = document): Palette {
  var rootEl = doc.documentElement;
  var fb = FALLBACK[dark ? "dark" : "light"];
  var probe = doc.createElement("span");
  probe.style.display = "none";
  doc.body.appendChild(probe);
  var rootStyle = getComputedStyle(rootEl);
  function c(name: string, key: keyof Palette): string {
    if (!rootStyle.getPropertyValue(name).trim()) return fb[key];
    probe.style.color = "var(" + name + ")";
    var val = parseColor(getComputedStyle(probe).color);
    return val ? toHex(val) : fb[key];
  }
  var p = {
    bg: c("--wb-bg", "bg"), fg: c("--wb-fg", "fg"), card: c("--wb-card", "card"),
    muted: c("--wb-muted", "muted"), mutedFg: c("--wb-muted-fg", "mutedFg"),
    primary: c("--wb-primary", "primary"), primaryFg: c("--wb-primary-fg", "primaryFg"),
    now: c("--wb-now", "now"), onNow: c("--wb-on-now", "onNow"),
    ok: c("--wb-ok", "ok"), fail: c("--wb-fail", "fail"), warn: c("--wb-warn", "warn"), hot: c("--wb-hot", "hot"),
    technical: c("--wb-technical", "technical"), announced: c("--wb-announced", "announced"),
    onAnnounced: c("--wb-on-announced", "onAnnounced"), phThink: c("--wb-ph-think", "phThink"),
    onPhThink: c("--wb-on-ph-think", "onPhThink")
  };
  doc.body.removeChild(probe);
  return p;
}

export function buildMermaidConfig(dark: boolean, p: Palette, font: string): MermaidConfig {
  var container = dark ? "#121418" : "#f4f4f1";
  var nodeBg = dark ? "#21242b" : "#ffffff";
  var lineStrong = alpha(p.fg, dark ? 0.14 : 0.22);
  var edge = dark ? "#687082" : mix(p.fg, p.mutedFg, 0.25);
  var edgeLabelBg = dark ? "#1a1d24" : "#ffffff";
  var edgeLabelBorder = dark ? "rgba(255,255,255,0.09)" : "rgba(27,29,33,0.12)";
  var cluster = mix(p.primary, dark ? "#181b22" : "#ffffff", dark ? 0.06 : 0.04);
  var clusterBorder = mix(p.primary, container, dark ? 0.26 : 0.24);

  var css = [
    ".flowchart-link,.edgePath .path,.relation,.transition{stroke:" + edge + ";stroke-width:1.45px;}",
    'marker.flowchart-v2 .arrowMarkerPath,.arrowheadPath{fill:' + edge + ";stroke:" + edge + ";}",
    ".edgeLabel,.edgeLabel p,.edgeLabel span,.labelBkg{background:" + edgeLabelBg + " !important;background-color:" + edgeLabelBg + " !important;color:" + p.mutedFg + " !important;opacity:1 !important;}",
    ".edgeLabel .labelBkg:not(:has(> .edgeLabel:empty)){padding:2px 8px !important;border-radius:999px !important;border:1px solid " + edgeLabelBorder + " !important;}",
    'g.edgeLabel:has(> .label > foreignObject[width="0"]),.edgeLabel .labelBkg:has(> .edgeLabel:empty),.edgeLabel foreignObject[width="0"],.edgeLabel foreignObject[height="0"]{display:none !important;padding:0 !important;border:0 !important;background:transparent !important;}',
    ".edgeLabel,.edgeLabel p,.edgeLabel span{font-size:11px !important;font-weight:600 !important;line-height:1.3 !important;}",
    ".edgeLabel rect{fill:" + edgeLabelBg + " !important;opacity:1 !important;}",
    ".node rect.label-container,.node circle.label-container,.node ellipse.label-container{fill:" + nodeBg + ";stroke:" + lineStrong + ";stroke-width:1px;}",
    ".node rect.basic{rx:10px;ry:10px;}",
    ".node .label,.nodeLabel{color:" + p.fg + ";fill:" + p.fg + ";font-size:12.5px;}",
    ".cluster rect{fill:" + cluster + " !important;stroke:" + clusterBorder + " !important;stroke-width:1px !important;rx:12px;ry:12px;}",
    ".cluster-label .nodeLabel{color:" + p.primary + " !important;font-size:11.5px !important;font-weight:650 !important;}"
  ].join("");

  return {
    startOnLoad: false,
    securityLevel: "strict",
    theme: "base",
    darkMode: dark,
    fontFamily: font,
    suppressErrorRendering: true,
    flowchart: { htmlLabels: true, curve: "basis", nodeSpacing: 46, rankSpacing: 64, padding: 14 },
    themeVariables: {
      darkMode: dark,
      background: container,
      fontFamily: font,
      fontSize: "13px",
      primaryColor: nodeBg, primaryTextColor: p.fg, primaryBorderColor: lineStrong,
      lineColor: edge, edgeLabelBackground: edgeLabelBg,
      clusterBkg: cluster, clusterBorder: clusterBorder
    },
    themeCSS: css
  };
}

// Static fences and views preserve the same queue regardless of script order.
export function getSharedMermaid(globalObj: WsViewGlobal = globalThis as unknown as WsViewGlobal): SharedMermaidState {
  return globalObj.__wbMermaid || (globalObj.__wbMermaid = {});
}

export function initSharedMermaid(globalObj: WsViewGlobal = globalThis as unknown as WsViewGlobal): SharedMermaidState {
  if (globalObj.mermaid) globalObj.mermaid.startOnLoad = false;
  const shared = getSharedMermaid(globalObj);
  if (!shared.lock) shared.lock = Promise.resolve();
  if (!shared.enqueue) shared.enqueue = function <T>(fn: () => T | Promise<T>): Promise<T> {
    const next = shared.lock!.then(fn, fn);
    shared.lock = next.catch(function () {});
    return next;
  };
  return shared;
}

export function enqueueMermaid<T>(fn: () => T | Promise<T>, globalObj?: WsViewGlobal): Promise<T> {
  return initSharedMermaid(globalObj).enqueue!(fn);
}

let mmdSeq = 0;
export function nextMermaidSeq(): number { return ++mmdSeq; }
