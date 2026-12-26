// DOM rendering for the Updates popover. Every server or bridge string lands
// through textContent or an attribute value, never as markup. Controls carry
// `data-a` (action) and `data-n` (harness name); the controller delegates
// clicks and restores focus by that pair after each render.

import {
  checkedLabel,
  harnessRowKind,
  isSlim,
  planMatches,
  retryOpensPlan,
  type DesktopView,
  type Failure,
  type HarnessRowKind,
  type HarnessUpdate,
  type StopPlan,
  type UpdatesPayload,
} from "./updates-model.ts";

export type Translate = (key: string, ...args: Array<string | number>) => string;

export type HarnessStage = "idle" | "planning" | "plan" | "stopping" | "updating" | "stopped";

export interface HarnessUi {
  stage: HarnessStage;
  plan: StopPlan | null;
  failure: Failure | null;
  copied: boolean;
  stale: boolean;
}

export interface DesktopRender {
  view: DesktopView;
  running: string;
}

export interface PopoverModel {
  now: number;
  checking: boolean;
  /** Local viewer: the daemon's harness section is reachable. */
  local: boolean;
  payload: UpdatesPayload | null;
  loadFailed: boolean;
  desktop: DesktopRender | null;
  ui: (name: string) => HarnessUi;
}

const SVG = "http://www.w3.org/2000/svg";

function el<K extends keyof HTMLElementTagNameMap>(doc: Document, tag: K, cls?: string, text?: string): HTMLElementTagNameMap[K] {
  const n = doc.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined) n.textContent = text;
  return n;
}

function icon(doc: Document, d: string): SVGSVGElement {
  const s = doc.createElementNS(SVG, "svg");
  s.setAttribute("viewBox", "0 0 24 24");
  s.setAttribute("aria-hidden", "true");
  const p = doc.createElementNS(SVG, "path");
  p.setAttribute("d", d);
  s.appendChild(p);
  return s;
}

export const ICON_REFRESH = "M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7";
const ICON_CHECK = "M5 12.5l4.5 4.5L19 7.5";

function button(doc: Document, cls: string, action: string, label: string, name?: string, disabled?: boolean): HTMLButtonElement {
  const b = el(doc, "button", cls, label);
  b.type = "button";
  b.dataset.a = action;
  if (name) b.dataset.n = name;
  if (disabled) b.disabled = true;
  return b;
}

function badge(doc: Document, harness: string, label: string, small?: boolean): HTMLSpanElement {
  const b = el(doc, "span", small ? "hb sm" : "hb");
  b.dataset.h = harness;
  b.setAttribute("role", "img");
  b.setAttribute("aria-label", label);
  return b;
}

function bar(doc: Document): HTMLDivElement {
  const b = el(doc, "div", "upd-bar");
  b.appendChild(el(doc, "i"));
  return b;
}

function versions(doc: Document, from: string, to: string): HTMLSpanElement {
  const vs = el(doc, "span", "upd-vs");
  if (from) vs.appendChild(doc.createTextNode(from + " → "));
  vs.appendChild(el(doc, "b", "", to));
  return vs;
}

function row(doc: Document, cls: string, parts: Array<Node | null>, right: Array<Node | null>): HTMLDivElement {
  const r = el(doc, "div", cls);
  for (const p of parts) if (p) r.appendChild(p);
  const sp = el(doc, "span", "upd-sp");
  for (const p of right) if (p) sp.appendChild(p);
  r.appendChild(sp);
  return r;
}

function plan(doc: Document, q: string, body: Array<Node | null>, btns: Node[]): HTMLDivElement {
  const p = el(doc, "div", "upd-plan");
  p.appendChild(el(doc, "div", "upd-q", q));
  for (const n of body) if (n) p.appendChild(n);
  if (btns.length) {
    const b = el(doc, "div", "upd-btns");
    for (const n of btns) b.appendChild(n);
    p.appendChild(b);
  }
  return p;
}

function header(doc: Document, m: PopoverModel, t: Translate): HTMLElement {
  const hd = el(doc, "div", "upd-hd");
  hd.appendChild(el(doc, "h3", "", t("js.updates.title")));
  const label = m.payload ? checkedLabel(m.now, m.payload.checkedAt) : null;
  hd.appendChild(el(doc, "span", "upd-chk", m.checking ? t("js.updates.checking") : label ? t(label.key, ...label.args) : ""));
  const b = button(doc, "upd-ibtn", "check", "", undefined, m.checking);
  b.setAttribute("aria-label", t("js.updates.check_now"));
  b.title = t("js.updates.check_now");
  if (m.checking) b.appendChild(el(doc, "span", "spin"));
  else b.appendChild(icon(doc, ICON_REFRESH));
  hd.appendChild(b);
  return hd;
}

function desktopCard(doc: Document, d: DesktopRender, t: Translate): HTMLElement {
  const card = el(doc, "section", "upd-card");
  card.setAttribute("aria-label", t("js.updates.desktop"));
  card.appendChild(el(doc, "h4", "upd-card-t", t("js.updates.desktop")));
  const v = d.view, run = d.running ? "v" + d.running : "";
  const nm = el(doc, "span", "upd-nm", t("js.updates.desktop.stable"));
  const p = v.primary;
  if (p.kind === "unchecked") {
    card.appendChild(row(doc, "upd-row", [nm, run ? el(doc, "span", "upd-vs", run) : null], [button(doc, "upd-act", "d-check", t("js.update.check"))]));
  } else if (p.kind === "latest") {
    const vs = el(doc, "span", "upd-vs");
    if (run) {
      vs.appendChild(el(doc, "b", "", run));
      vs.appendChild(doc.createTextNode(" · " + t("js.updates.desktop.stable_latest")));
    } else vs.textContent = t("js.update.state.none");
    const ok = el(doc, "span", "upd-mut");
    ok.appendChild(icon(doc, ICON_CHECK));
    card.appendChild(row(doc, "upd-row", [nm, vs], [ok]));
  } else if (p.kind === "offer") {
    const vs = run ? versions(doc, run, "v" + p.version) : el(doc, "span", "upd-vs", t("js.update.state.available", p.version));
    if (p.skipped) vs.appendChild(doc.createTextNode(" " + t("js.update.skipped")));
    card.appendChild(row(doc, "upd-row", [nm, vs], [p.downloading
      ? button(doc, "upd-act", "d-download", t("js.updates.desktop.downloading"), undefined, true)
      : button(doc, "upd-act", "d-download", t("js.updates.desktop.download"))]));
    if (p.downloading) card.appendChild(bar(doc));
  } else {
    const vs = run ? versions(doc, run, "v" + p.version) : el(doc, "span", "upd-vs", t("js.update.state.ready", p.version));
    card.appendChild(row(doc, "upd-row", [nm, vs], [button(doc, "upd-act", "d-restart", t("js.update.restart"))]));
  }
  const s = v.selection;
  const dl = (label: string, downloading: boolean): Node[] => [downloading
    ? button(doc, "upd-act", "d-download", t("js.updates.desktop.downloading"), undefined, true)
    : button(doc, "upd-act", "d-download", label)];
  if (s.kind === "canary-confirm") {
    card.appendChild(plan(doc, t("js.updates.canary.q"), [el(doc, "div", "", t("js.updates.canary.note"))],
      [button(doc, "upd-act upd-ghost", "c-cancel", t("js.updates.cancel")), button(doc, "upd-act", "c-check", t("js.updates.canary.check"))]));
  } else if (s.kind === "canary-offer") {
    card.appendChild(plan(doc, t("js.update.canary.state", s.version), [s.downloading ? bar(doc) : null], dl(t("js.updates.canary.get"), s.downloading)));
  } else if (s.kind === "stable-offer") {
    card.appendChild(plan(doc, t("js.update.stable.state", s.version), [s.downloading ? bar(doc) : null], dl(t("js.update.stable.install", s.version), s.downloading)));
  } else if (s.kind === "canary-ready" || s.kind === "stable-ready") {
    card.appendChild(plan(doc, t("js.update.state.ready", s.version), [], [button(doc, "upd-act", "d-restart", t("js.update.restart"))]));
  }
  if (v.canaryLink || v.stableReturn) {
    const under = el(doc, "div", "upd-under");
    if (v.stableReturn) {
      const b = button(doc, "upd-lnk", "d-stable", t("js.updates.desktop.back_to_stable"));
      b.title = t("js.update.stable.hint", d.running);
      under.appendChild(b);
    }
    if (v.canaryLink) {
      const b = button(doc, "upd-lnk", "c-open", t("js.updates.canary.link"));
      b.title = t("js.update.canary.hint");
      under.appendChild(b);
    }
    card.appendChild(under);
  }
  return card;
}

const slimText: Partial<Record<HarnessRowKind, string>> = {
  missing: "js.updates.not_installed",
  latest: "js.updates.latest",
  unsupported: "js.updates.remote.unsupported",
  disabled: "js.updates.remote.disabled",
  error: "js.updates.remote.error",
};

function failureText(f: Failure, t: Translate): string {
  switch (f.kind) {
    case "locked": return t("js.updates.locked");
    case "busy": return t("js.updates.busy");
    case "changed": return t("js.updates.changed");
    case "manual": return t("js.updates.manual");
    case "unsupported": return t("js.updates.manual");
    case "timeout": return t("js.updates.timeout");
    case "failed": return f.detail ? t("js.updates.failed_code", f.detail) : t("js.updates.failed");
    default: return t("js.updates.error", f.detail);
  }
}

function cmdBlock(doc: Document, cmd: string): HTMLDivElement {
  return el(doc, "div", "upd-cmd", cmd);
}

function copyButton(doc: Document, h: HarnessUpdate, ui: HarnessUi, t: Translate, cls = "upd-act"): HTMLButtonElement {
  return button(doc, ui.copied ? cls + " upd-ghost" : cls, "h-copy", ui.copied ? t("js.updates.copied") : t("js.updates.copy"), h.name);
}

function harnessRows(doc: Document, h: HarnessUpdate, platform: string, ui: HarnessUi, t: Translate): Node[] {
  const kind = harnessRowKind(h, platform);
  const hb = badge(doc, h.name, h.label);
  if (isSlim(kind)) {
    return [row(doc, "upd-row slim dim", [hb, el(doc, "span", "upd-nm", h.label), h.current ? el(doc, "span", "upd-vs", h.current) : null],
      [el(doc, "span", "upd-mut", t(slimText[kind] || "js.updates.latest"))])];
  }
  const head = (right: Array<Node | null>): HTMLDivElement =>
    row(doc, "upd-row", [hb, el(doc, "span", "upd-nm", h.label), versions(doc, h.current, h.latest)], right);
  const cmd = ui.failure?.kind === "manual" && ui.failure.detail ? ui.failure.detail : h.cmd;
  const out: Node[] = [];
  if (ui.stage === "stopping" || ui.stage === "updating") {
    out.push(head([el(doc, "span", "upd-mut", t(ui.stage === "stopping" ? "js.updates.stopping" : "js.updates.updating"))]), bar(doc));
    return out;
  }
  if (ui.stage === "planning") return [head([el(doc, "span", "upd-mut", t("js.updates.checking"))])];
  if (ui.stage === "plan" && planMatches(ui.plan, h)) {
    const p = ui.plan;
    const list: Node[] = p.sessions.length
      ? p.sessions.map(s => {
        const line = el(doc, "div", "upd-sess");
        line.appendChild(badge(doc, h.name, h.label, true));
        line.appendChild(el(doc, "span", "", s.title || s.id));
        return line;
      })
      : [el(doc, "div", "upd-sub", t("js.updates.plan.none"))];
    if (p.external.length) list.push(el(doc, "div", "upd-sub", t("js.updates.plan.external", p.external.length)));
    const auto = kind === "auto";
    out.push(head([]), plan(doc, t(auto ? "js.updates.plan.q" : "js.updates.plan.q_manual"), list, [
      button(doc, "upd-act upd-ghost", "h-cancel", t("js.updates.cancel"), h.name),
      button(doc, "upd-act", "h-go", t(auto ? "js.updates.stop_update" : "js.updates.stop_only"), h.name),
    ]));
    return out;
  }
  const f = ui.failure;
  if (f) {
    const right = retryOpensPlan(f.kind) && platform === "windows"
      ? button(doc, "upd-act", "h-plan", t("js.updates.retry"), h.name)
      : f.kind === "manual" || f.kind === "unsupported" ? (cmd ? copyButton(doc, h, ui, t) : null)
        : button(doc, "upd-act upd-ghost", "check", t("js.updates.recheck"));
    const manual = f.kind === "manual" || f.kind === "unsupported";
    out.push(head([right]), el(doc, "div", "upd-sub upd-warn", manual && !cmd ? t("js.updates.manual.unknown") : failureText(f, t)));
    if (manual && cmd) out.push(cmdBlock(doc, cmd));
    if (f.output) {
      const det = el(doc, "details", "upd-out");
      det.appendChild(el(doc, "summary", "", t("js.updates.output")));
      det.appendChild(el(doc, "pre", "", f.output));
      out.push(det);
    }
    return out;
  }
  if (ui.stage === "stopped") {
    out.push(head([cmd ? copyButton(doc, h, ui, t) : null]), el(doc, "div", "upd-sub", t("js.updates.stopped")));
    if (cmd) out.push(cmdBlock(doc, cmd));
    return out;
  }
  if (kind === "auto") out.push(head([button(doc, "upd-act", "h-plan", t("js.updates.stop_update"), h.name)]));
  else if (kind === "manual-windows") {
    out.push(head([button(doc, "upd-act", "h-plan", t("js.updates.stop_only"), h.name)]),
      el(doc, "div", "upd-sub", t(cmd ? "js.updates.manual" : "js.updates.manual.unknown")));
    if (cmd) {
      out.push(cmdBlock(doc, cmd));
      const under = el(doc, "div", "upd-under");
      under.appendChild(copyButton(doc, h, ui, t, "upd-lnk"));
      out.push(under);
    }
  } else if (kind === "copy") {
    out.push(head([copyButton(doc, h, ui, t)]), cmdBlock(doc, cmd));
  } else {
    out.push(head([]), el(doc, "div", "upd-sub", t("js.updates.manual.unknown")));
  }
  if (ui.stale) out.push(el(doc, "div", "upd-sub upd-warn", t("js.updates.plan.stale")));
  return out;
}

function harnessCard(doc: Document, m: PopoverModel, t: Translate): HTMLElement {
  const card = el(doc, "section", "upd-card");
  card.setAttribute("aria-label", t("js.updates.harness"));
  card.appendChild(el(doc, "h4", "upd-card-t", t("js.updates.harness")));
  if (!m.payload) {
    card.appendChild(el(doc, "div", "upd-sub", m.loadFailed ? t("js.updates.unavailable") : t("js.updates.checking")));
    return card;
  }
  for (const h of m.payload.harnesses) for (const n of harnessRows(doc, h, m.payload.platform, m.ui(h.name), t)) card.appendChild(n);
  return card;
}

/** Rebuild the popover body. Returns the fragment; the caller swaps it in. */
export function renderPopover(doc: Document, m: PopoverModel, t: Translate): DocumentFragment {
  const frag = doc.createDocumentFragment();
  frag.appendChild(header(doc, m, t));
  if (m.local && (m.loadFailed || (m.payload && m.payload.remoteCheckEnabled && m.payload.checkError))) {
    const n = el(doc, "div", "upd-notice", m.loadFailed ? t("js.updates.unavailable") : t("js.updates.partial"));
    n.setAttribute("role", "status");
    n.appendChild(button(doc, "upd-act upd-ghost", "check", t("js.updates.recheck")));
    frag.appendChild(n);
  }
  if (m.desktop) frag.appendChild(desktopCard(doc, m.desktop, t));
  if (m.local) frag.appendChild(harnessCard(doc, m, t));
  return frag;
}
