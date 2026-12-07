import { button, el } from "./ui-dom.ts";

const paths = {
  chat: "M21 11.5a8.4 8.4 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.4 8.4 0 0 1-3.8-.9L3 21l1.9-5.7a8.4 8.4 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.4 8.4 0 0 1 3.8-.9H13a8.5 8.5 0 0 1 8 8v.5Z",
  addressbook: "M4 3h15v18H4z M2 7h4M2 12h4M2 17h4 M9 16c0-4 7-4 7 0 M15 8a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0",
  serve: "M5 5a10 10 0 0 0 0 14M19 5a10 10 0 0 1 0 14M8 8a6 6 0 0 0 0 8M16 8a6 6 0 0 1 0 8M12 11v10 M13 10a1 1 0 1 1-2 0 1 1 0 0 1 2 0",
  settings: "M9 3h6l1 3 3 1 2 5-2 5-3 1-1 3H9l-1-3-3-1-2-5 2-5 3-1z M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0",
  addPc: "M14 17H3V4h18v8 M8 21h5M10 17v4M19 15v6M16 18h6",
  sun: "M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.5M17.5 17.5 19 19M5 19l1.5-1.5M17.5 6.5 19 5",
  moon: "M21 13A9 9 0 1 1 11 3a7 7 0 0 0 10 10Z",
  bell: "M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9M10 21h4",
  bellOff: "M18 8a6 6 0 0 0-9.3-5M6 8c0 7-3 7-3 9h14M10 21h4M3 3l18 18",
  backup: "M4 4h16v16H4z M8 4v6h8V4 M8 20v-6h8v6",
  close: "M6 6l12 12M6 18 18 6",
  back: "M15 5l-7 7 7 7",
  more: "M5 11v2M12 11v2M19 11v2",
  send: "m3 3 19 9-19 9 4-9-4-9Zm4 9h15",
  copy: "M9 9h12v12H9zM15 5V3H3v12h2",
  refresh: "M20 7v5h-5 M4 17v-5h5 M6 6a8 8 0 0 1 14 6M18 18A8 8 0 0 1 4 12",
  reset: "M3 4v6h6 M3 10a9 9 0 1 1 1 8",
  warning: "m12 3 10 18H2L12 3ZM12 9v5M12 17v1",
  lock: "M5 10h14v11H5zM8 10V6a4 4 0 0 1 8 0v4",
  plus: "M12 4v16M4 12h16",
  member: "M9 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8M2 21v-2a7 7 0 0 1 14 0v2M20 8v6M17 11h6",
  hold: "M8 4v16M16 4v16",
  forward: "m14 5 7 7-7 7M3 12h18",
  trash: "M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7M14 10v7",
  attach: "M21 11.5 12.5 20a5 5 0 0 1-7-7L14 4.5a3.5 3.5 0 0 1 5 5L10.5 18a2 2 0 0 1-3-3L15 7.5",
  file: "M14 3H6v18h12V7l-4-4ZM14 3v4h4",
  download: "M12 4v11M7 10l5 5 5-5M5 20h14",
  subagents: "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75",
  bgtasks: "m12 2 10 5-10 5-10-5 10-5ZM2 12l10 5 10-5M2 17l10 5 10-5",
} as const;
export type RemoteIcon = keyof typeof paths;

export function icon(doc: Document, name: RemoteIcon): SVGSVGElement | HTMLSpanElement {
  if (typeof doc.createElementNS !== "function") {
    const fallback = el(doc, "span", "rc-icon-fallback");
    fallback.setAttribute("aria-hidden", "true");
    return fallback;
  }
  const svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("class", "rc-icon"); svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none"); svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.7"); svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round"); svg.setAttribute("aria-hidden", "true");
  const path = doc.createElementNS("http://www.w3.org/2000/svg", "path");
  path.setAttribute("d", paths[name]); svg.append(path); return svg;
}
export function iconButton(doc: Document, name: RemoteIcon, label: string, action: () => void, className = "rc-ibtn"): HTMLButtonElement {
  const btn = button(doc, "", action, className);
  btn.title = label; btn.setAttribute("aria-label", label); btn.append(icon(doc, name)); return btn;
}
