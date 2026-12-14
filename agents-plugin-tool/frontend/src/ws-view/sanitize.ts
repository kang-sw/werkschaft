import type { ViewTone } from "./types.ts";

export const DANGEROUS_TAGS = new Set("script iframe object embed style link form base meta template foreignobject".split(" "));
export const SAFE_TAGS = new Set("a abbr b blockquote br button caption code col colgroup dd del details div dl dt em figcaption figure h1 h2 h3 h4 h5 h6 hr i img kbd li mark ol p pre s samp small span strong sub summary sup table tbody td th thead time tr u ul var".split(" "));
export const SVG_SAFE_TAGS = new Set("svg g path circle ellipse rect line polyline polygon text tspan defs marker".split(" "));
export const SVG_SAFE_ATTRS = /^(?:viewbox|width|height|d|cx|cy|r|rx|ry|x|y|x1|x2|y1|y2|dx|dy|points|fill|fill-opacity|stroke|stroke-width|stroke-dasharray|stroke-linecap|stroke-linejoin|stroke-opacity|opacity|font-size|font-family|font-weight|text-anchor|transform|aria-hidden|role)$/;
export const TONE_ALIASES: Record<string, ViewTone> = { danger: "red", accent: "blue", ok: "green", warn: "amber" };
export const VALID_TONES: Record<string, boolean> = { default: true, blue: true, amber: true, green: true, purple: true, red: true, muted: true };
export const EMBED_BLOCK_TAGS = new Set("v:deep v:mermaid v:chart v:compare v:split v:grid v:figure v:callout v:card v:tabs v:steps v:stack v:row v:drawer v:when v:metric".split(" "));

/** Code styling is inert and restricted to the renderer's exact vocabulary. */
export function safeClasses(el: Element, value: string, chip: boolean, act: boolean, math: boolean): string {
  const tag = el.tagName.toLowerCase();
  const code = tag === "span" ? el.closest("code") : null;
  const inCode = code?.parentElement?.tagName.toLowerCase() === "pre";
  return value.split(/\s+/).filter(c => {
    if (/^(?:wbref(?:-ico|-lbl)?|is-paired|is-inline)$/.test(c)) return chip;
    if (/^wsact(?:-(?:default|blue|green|amber|red|muted|ico|lbl))?$/.test(c)) return act;
    if (/^ws-math(?:-(?:inline|block))?$/.test(c)) return math;
    if (tag === "code" && /^language-[a-z0-9_+-]+$/.test(c)) return true;
    if (inCode && /^(?:wb-diff-(?:add|remove|hunk|file|meta|context)|wb-hl-(?:k|kt|kc|nf|nt|na|s|m|c|cp))$/.test(c)) return true;
    return /^(?:wsv-mono|wsv-muted)$/.test(c);
  }).join(" ");
}
export function normalizeTone(tone: string | null | undefined, fallback?: ViewTone): ViewTone {
  var t = String(tone || "").trim().toLowerCase();
  if (Object.prototype.hasOwnProperty.call(TONE_ALIASES, t)) t = TONE_ALIASES[t]!;
  if (VALID_TONES[t]) return t as ViewTone;
  return fallback || "default";
}
export function safeURL(value: string): boolean {
  var normalized = String(value).replace(/[\u0000-\u0020\u007f-\u009f]/g, "");
  var scheme = /^([a-z][a-z0-9+.-]*):/i.exec(normalized);
  return !scheme || /^(?:https?|mailto|tel)$/i.test(scheme[1]!);
}
export function validChip(el: Element | null | undefined): boolean {
  if (!el || !el.classList || !el.classList.contains("wbref") || !/^(A|SPAN)$/.test(el.tagName)) return false;
  if (!/^(?:q|p|topic|e)$/.test(el.getAttribute("data-kind") || "")) return false;
  if (el.children.length !== 2 || !el.children[0]!.matches("span.wbref-ico") || !el.children[1]!.matches("span.wbref-lbl")) return false;
  if (!el.children[0]!.querySelector("svg") || el.children[1]!.querySelector("*")) return false;
  if (el.tagName === "SPAN") return el.getAttribute("data-missing") === "true" && !el.hasAttribute("href");
  return /^#(?:item-[1-9]\d*|p[1-9]\d*|topic-(?:[a-f0-9]{2})+|e[1-9]\d*)$/.test(el.getAttribute("href") || "") &&
    el.getAttribute("data-wb-nav") === (el.getAttribute("href") || "").slice(1) && /^topic-(?:[a-f0-9]{2})+$/.test(el.getAttribute("data-wb-topic") || "");
}
export function validAct(el: Element | null | undefined, actToken: string | null | undefined): boolean {
  if (typeof actToken !== "string" || actToken === "" || !el || el.nodeType !== 1 ||
      el.tagName.toLowerCase() !== "span" || el.getAttribute("role") !== "button" || el.getAttribute("tabindex") !== "0" ||
      !el.classList.contains("wsact") || el.getAttribute("data-ws-act-trust") !== actToken ||
      !/^[a-z0-9][a-z0-9._:-]{0,63}$/.test(el.getAttribute("data-ws-act") || "")) return false;
  var raw = el.getAttribute("data-ws-act-params");
  if (raw === null) return true;
  if (new TextEncoder().encode(raw).length > 1024) return false;
  try {
    var params = JSON.parse(raw);
    return !!params && typeof params === "object" && !Array.isArray(params) &&
      Object.keys(params).every(function (key) { return typeof params[key] === "string"; });
  } catch (e) { return false; }
}
export function isChipEvent(ev: { target: EventTarget | null }): boolean {
  const target = ev.target as Element | null;
  return !!(target && target.closest && target.closest(".wbref, .wsact"));
}
export function toneClass(tone: string | null | undefined, fallback?: ViewTone): string {
  return "wsv-tone-" + normalizeTone(tone, fallback || "default");
}
