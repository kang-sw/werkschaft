import { evalExpr, expandSelfClosing, exprReferencesStateKey, extractTermBodies, parseStateSpec, stripQuotes } from "./dsl.ts";
import { EMBED_BLOCK_TAGS, isChipEvent } from "./sanitize.ts";
import { preserveCodeBinding } from "./code-blocks.ts";
import { errorText, renderErrorReporter } from "./feedback.ts";
import type { ViewContinuity } from "./continuity.ts";
import type { ChartBlockSpec, ChartController, DiagramController, LocatorEntry, PopoverEntry, PreprocessResult, TermController, ViewState, WsViewGlobal } from "./types.ts";

export type CompiledElement = (HTMLElement | SVGElement) & { __wsvPortaled?: boolean };
export type CompiledNode = CompiledElement | (DocumentFragment & { __wsvPortaled?: boolean });

export interface TabButtonEntry {
  btn: HTMLButtonElement;
  val: string;
  choice: string;
  panel: HTMLDivElement | null;
}

export interface TabGroupMeta {
  stateKey: string;
  groupId: string;
  buttons: TabButtonEntry[];
  inlinePanels: HTMLDivElement[];
}

// Internal runtime shared by the compiler facade, helpers, and tag handlers.
export interface CompilerRuntime {
  readonly doc: Document;
  readonly global: WsViewGlobal;
  readonly mountTarget: HTMLElement;
  readonly viewEl: HTMLDivElement;
  readonly viewSeq: number;
  readonly prep: PreprocessResult;
  readonly state: ViewState;
  readonly continuity: ViewContinuity;
  readonly termController: TermController;
  readonly tabGroupMeta: WeakMap<HTMLElement, TabGroupMeta>;
  readonly watchers: Array<() => void>;
  readonly popovers: PopoverEntry[];
  readonly mermaidControllers: DiagramController[];
  readonly chartControllers: ChartController[];
  readonly stepStack: Array<{ count: number }>;
  readonly cleanups: Array<() => void>;
  readonly hasDiff: boolean;
  readonly nodeToLoc: Map<Element, string> | null;
  readonly locatorMap: Map<string, Element> | null;
  readonly containerBodyMap: Map<string, LocatorEntry> | null;
  readonly diffDelContainers: Set<string> | null;
  tabGroupSeq: number;
  svgContextDepth: number;
  hasTerms: boolean;
  recordLocator(srcEl: Element, outEl: Element, headEl?: Element | null, bodyHost?: Element): void;
  hydrateViewMath(target?: Element): void;
  sync(): void;
  compileElement(el: Element, prevSibling: CompiledNode | null): CompiledNode | null;
  compileChildren(srcParent: Node, destParent: Node, mode?: "prose" | "figure"): void;
  compileEditorialChildren(srcParent: Element, destParent: HTMLElement, useProseBox: boolean): void;
  compileHtmlFragment(htmlStr: string, destEl: HTMLElement): void;
  bindInteractiveAttrs(srcEl: Element, outEl: HTMLElement | SVGElement): boolean;
  positionPopover(entry: PopoverEntry): void;
}

const CHART_FALLBACK_PREVIEW_CHARS = 4000;

// The chart runtime lives in the lazy wb-vega-lite bundle (bridge.mountChart),
// so ws-view and Remote Chat never carry it. Without that bundle a chart
// degrades to this inert card: title, reason and a text-only raw JSON preview.
export function chartFallback(doc: Document, block: ChartBlockSpec, reason: string): ChartController {
  const title = String((block.attrs && block.attrs.title) || "").trim();
  const shell = doc.createElement("div");
  shell.className = "wsv-chart-shell";
  shell.setAttribute("role", "figure");
  shell.setAttribute("aria-label", title || "Chart");
  const card = doc.createElement("div");
  card.className = "wsv-chart-err";
  card.setAttribute("role", "alert");
  const head = doc.createElement("div");
  head.className = "wsv-chart-err-title";
  head.textContent = title ? "Chart unavailable: " + title : "Chart unavailable";
  const why = doc.createElement("div");
  why.className = "wsv-chart-err-reason";
  why.textContent = reason;
  card.appendChild(head);
  card.appendChild(why);
  const source = String(block.source || "").trim();
  if (source) {
    const details = doc.createElement("details");
    const summary = doc.createElement("summary");
    summary.textContent = "Vega-Lite spec";
    const pre = doc.createElement("pre");
    const code = doc.createElement("code");
    code.textContent = source.length > CHART_FALLBACK_PREVIEW_CHARS ? source.slice(0, CHART_FALLBACK_PREVIEW_CHARS - 1) + "…" : source;
    pre.appendChild(code);
    details.appendChild(summary);
    details.appendChild(pre);
    card.appendChild(details);
  }
  shell.appendChild(card);
  return { el: shell, render() {}, refreshTheme() {}, destroy() {} };
}

export function mountChart(doc: Document, global: WsViewGlobal, block: ChartBlockSpec, view: number, chart: number): ChartController {
  const onError = renderErrorReporter(doc, global, view, chart);
  const bridge = global.__wbVegaLite;
  let reason = "chart renderer is not loaded";
  if (bridge && typeof bridge.mountChart === "function") {
    try {
      return bridge.mountChart(block, { doc, global, onError });
    } catch (e) {
      reason = "render failed: " + errorText(e);
    }
  }
  onError(reason);
  return chartFallback(doc, block, reason);
}

export function collectAttachedWhenNodes(nodes: Node[], startIdx: number, stateKey: string): Array<{ index: number; el: Element }> {
  const matched: Array<{ index: number; el: Element }> = [];
  for (let j = startIdx; j < nodes.length; j++) {
    const n = nodes[j]!;
    if (n.nodeType === 8) continue;
    if (n.nodeType === 3) {
      if (n.textContent && n.textContent.trim()) break;
      continue;
    }
    if (n.nodeType !== 1) continue;
    const el = n as Element;
    if (el.tagName.toLowerCase() === "v:when" && exprReferencesStateKey(el.getAttribute("expr"), stateKey)) {
      matched.push({ index: j, el });
      continue;
    }
    break;
  }
  return matched;
}

export function bindInteractiveAttrs(rt: CompilerRuntime, srcEl: Element, outEl: HTMLElement | SVGElement): boolean {
  const { state, continuity, watchers } = rt;
  let wsSet = srcEl.getAttribute("ws-set");
  let wsToggle = srcEl.getAttribute("ws-toggle");
  let activeWhen = srcEl.getAttribute("active-when");
  const hasAction = !!(wsSet || wsToggle);
  const pairs = wsSet ? Object.entries(parseStateSpec(wsSet)) : [];
  const t = (wsToggle || "").trim(), eq = t.indexOf("=");
  const toggleKey = eq < 0 ? t : t.slice(0, eq).trim();
  const toggleValue = eq < 0 ? "true" : stripQuotes(t.slice(eq + 1).trim());
  if (wsSet) {
    outEl.setAttribute("data-ws-set", wsSet);
    for (const [name, value] of pairs) continuity.action("set", name, value);
  }
  if (wsToggle) {
    outEl.setAttribute("data-ws-toggle", wsToggle);
    continuity.action("toggle", toggleKey, toggleValue);
  }
  function applyAction() {
    let changed = false;
    pairs.forEach(([name, value], index) => {
      if (state[name] !== value) { state[name] = value; changed = true; }
      continuity.choose("set", name, value, !wsToggle && index === pairs.length - 1);
    });
    if (wsToggle) {
      const active = eq < 0 ? !!state[toggleKey] : state[toggleKey] === toggleValue;
      state[toggleKey] = active ? "" : toggleValue;
      continuity.choose("toggle", toggleKey, toggleValue);
      changed = true;
    }
    if (changed) rt.sync();
  }
  if (hasAction) {
    if (outEl.tagName !== "BUTTON") {
      outEl.setAttribute("role", "button");
      outEl.setAttribute("tabindex", "0");
      outEl.addEventListener("keydown", function (event) {
        const ev = event as KeyboardEvent;
        if (isChipEvent(ev)) return;
        if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); applyAction(); }
      });
    }
    outEl.addEventListener("click", function (ev) { if (isChipEvent(ev)) return; ev.stopPropagation(); applyAction(); });
  }
  if (activeWhen || wsSet || wsToggle) {
    preserveCodeBinding(outEl);
    watchers.push(function () {
      let isAct = false;
      if (activeWhen) isAct = evalExpr(activeWhen, state);
      else if (wsToggle) isAct = eq < 0 ? !!state[toggleKey] : state[toggleKey] === toggleValue;
      else if (pairs.length) isAct = pairs.every(([name, value]) => String(state[name] || "") === value);
      outEl.setAttribute("data-ws-active", isAct ? "true" : "false");
      if (outEl.tagName === "BUTTON" || outEl.getAttribute("role") === "button") {
        outEl.setAttribute("aria-pressed", isAct ? "true" : "false");
      }
    });
  }
  return hasAction;
}

export function positionPopover(rt: CompilerRuntime, entry: PopoverEntry): void {
  const { viewEl, global } = rt;
  let pop = entry.el;
  if (pop.hidden) return;
  let anchor = entry.anchorEl;
  if (!anchor || ((anchor as HTMLElement).offsetWidth === 0 && (anchor as HTMLElement).offsetHeight === 0)) {
    pop.setAttribute("data-ws-open", "false");
    pop.hidden = true;
    return;
  }
  let frame = viewEl.closest(".wsv-panel-frame") || viewEl;
  let fr = frame.getBoundingClientRect();
  let bound = {
    left: Math.max(0, fr.left), top: Math.max(0, fr.top),
    right: Math.min(global.innerWidth!, fr.right), bottom: Math.min(global.innerHeight!, fr.bottom)
  };
  let vr = viewEl.getBoundingClientRect(), ar = anchor.getBoundingClientRect();
  let gap = 6, margin = 8;
  let popW = pop.offsetWidth || 240, popH = pop.offsetHeight || 120;
  let spaceBelow = bound.bottom - ar.bottom - gap - margin;
  let spaceAbove = ar.top - bound.top - gap - margin;
  let placement = "bottom", topVp = ar.bottom + gap;
  let maxH = Math.max(110, Math.min(320, spaceBelow));
  if (spaceBelow < popH && spaceAbove > spaceBelow) {
    placement = "top";
    maxH = Math.max(110, Math.min(320, spaceAbove));
    topVp = Math.max(bound.top + margin, ar.top - gap - Math.min(popH, maxH));
  }
  let prefLeft = entry.align === "right" ? (ar.right - popW) : ar.left;
  let maxLeft = Math.max(bound.left + margin, bound.right - margin - popW);
  let leftVp = Math.min(Math.max(prefLeft, bound.left + margin), maxLeft);
  pop.setAttribute("data-placement", placement);
  pop.style.left = Math.round(leftVp - vr.left) + "px";
  pop.style.top = Math.round(topVp - vr.top) + "px";
  pop.style.maxHeight = Math.round(maxH) + "px";
}

export function attachFollowingWhens(rt: CompilerRuntime, nodes: Node[], startIdx: number, wrapEl: HTMLElement): { lastIndex: number; lastBuilt: CompiledNode | null } {
  const { tabGroupMeta, doc, watchers } = rt;
  const meta = tabGroupMeta.get(wrapEl);
  if (!meta) return { lastIndex: startIdx - 1, lastBuilt: null };
  const matches = collectAttachedWhenNodes(nodes, startIdx, meta.stateKey);
  if (!matches.length) return { lastIndex: startIdx - 1, lastBuilt: null };

  const whenPanelId = meta.groupId + "-when-panel";
  const whenPanel = doc.createElement("div");
  whenPanel.className = "wsv-tab-panel wsv-tabs-when-panel";
  whenPanel.setAttribute("role", "tabpanel");
  whenPanel.setAttribute("id", whenPanelId);
  wrapEl.appendChild(whenPanel);

  meta.buttons.forEach(function (entry) {
    if (!entry.panel && !entry.btn.getAttribute("aria-controls")) {
      entry.btn.setAttribute("aria-controls", whenPanelId);
    }
  });

  const whenEls: HTMLElement[] = [];
  let lastIndex = startIdx - 1;
  let lastBuilt: CompiledNode | null = null;
  let whenPrevOut: CompiledNode | null = null;
  matches.forEach(function (m) {
    const builtWhen = rt.compileElement(m.el, whenPrevOut);
    if (builtWhen && !builtWhen.__wsvPortaled) {
      whenPanel.appendChild(builtWhen);
      whenPrevOut = builtWhen;
      lastBuilt = builtWhen;
      if (builtWhen.nodeType === 1) whenEls.push(builtWhen as HTMLElement);
    }
    lastIndex = m.index;
  });

  // Run after matched <v:when> watchers so .hidden flags reflect the current sync() pass.
  watchers.push(function () {
    const anyWhenVisible = whenEls.some(function (w) { return !w.hidden; });
    whenPanel.hidden = !anyWhenVisible;
    const activeEntry = meta.buttons.find(function (b) { return b.btn.getAttribute("data-ws-active") === "true"; });
    const activeTabId = activeEntry?.btn.getAttribute("id");
    if (activeTabId && anyWhenVisible) {
      whenPanel.setAttribute("aria-labelledby", activeTabId);
    } else {
      whenPanel.removeAttribute("aria-labelledby");
    }
    const anyInlineVisible = meta.inlinePanels.some(function (p) { return !p.hidden; });
    wrapEl.classList.toggle("wsv-tabs-attached", anyInlineVisible || anyWhenVisible);
  });

  return { lastIndex, lastBuilt };
}

const PHRASING_TAGS = new Set("a abbr b br button code del em i img kbd mark s samp small span strong sub sup time u var".split(" "));

// Group sanitized output, not source tags. Keep the last real element as the
// popover anchor even when an unknown tag expands to a fragment or nothing.
function proseAppender(doc: Document, getHost: () => Node, figure = false) {
  let run: HTMLParagraphElement | null = null;
  let space = false;
  return function append(node: Node, previous: CompiledNode | null): CompiledNode | null {
    if (node.nodeType === 11) {
      for (const child of Array.from(node.childNodes)) previous = append(child, previous);
      return previous;
    }
    if (node.nodeType === 3 && !node.textContent?.trim()) {
      space = true;
      return previous;
    }
    const host = getHost();
    if (node.nodeType === 1) {
      const el = node as CompiledElement;
      const tag = el.tagName.toLowerCase();
      previous = el;
      if (!PHRASING_TAGS.has(tag) || (figure && tag === "img") || el.getAttribute("data-ws-math") === "block") {
        run = null;
        host.appendChild(el);
        return el;
      }
    }
    // An editorial embed starts a fresh prose box on the next output.
    if (!run || run.parentNode !== host) {
      run = doc.createElement("p");
      run.className = "wsv-prose-run";
      host.appendChild(run);
    } else if (space) {
      run.appendChild(doc.createTextNode(" "));
    }
    space = false;
    run.appendChild(node);
    return previous;
  };
}

export function compileChildren(rt: CompilerRuntime, srcParent: Node, destParent: Node, mode?: "prose" | "figure"): void {
  const { doc } = rt;
  const appendProse = mode && proseAppender(doc, () => destParent, mode === "figure");
  let prevOut: CompiledNode | null = null;
  const nodes = Array.from(srcParent.childNodes);
  for (let i = 0; i < nodes.length; i++) {
    const child = nodes[i]!;
    if (child.nodeType === 3) {
      if (appendProse) appendProse(doc.createTextNode(child.textContent || ""), prevOut);
      else if (child.textContent && (child.textContent.trim() || (srcParent as Element).closest?.("pre"))) destParent.appendChild(doc.createTextNode(child.textContent));
      else if (child.textContent && destParent.childNodes.length) destParent.appendChild(doc.createTextNode(" "));
      continue;
    }
    if (child.nodeType !== 1) continue;
    const childEl = child as Element;
    const built = rt.compileElement(childEl, prevOut);
    if (built && !built.__wsvPortaled) {
      prevOut = appendProse ? appendProse(built, prevOut) : destParent.appendChild(built);
      if (childEl.tagName.toLowerCase() === "v:tabs" && built.nodeType === 1) {
        const attached = attachFollowingWhens(rt, nodes, i + 1, built as HTMLElement);
        if (attached.lastIndex > i) {
          i = attached.lastIndex;
          if (attached.lastBuilt) prevOut = attached.lastBuilt;
        }
      }
    }
  }
}

export function compileHtmlFragment(rt: CompilerRuntime, htmlStr: string, destEl: HTMLElement): void {
  let protectedHtml = extractTermBodies(htmlStr, rt.prep.termBodies);
  let frag = new DOMParser().parseFromString(expandSelfClosing(protectedHtml), "text/html");
  compileChildren(rt, frag.body, destEl);
}

function nextElementSkippingWs(nodes: Node[], startIdx: number): number {
  for (let j = startIdx; j < nodes.length; j++) {
    let n = nodes[j]!;
    if (n.nodeType === 3) {
      if (n.textContent && n.textContent.trim()) return -1;
      continue;
    }
    if (n.nodeType === 1) return j;
  }
  return -1;
}

export function compileEditorialChildren(rt: CompilerRuntime, srcParent: Element, destParent: HTMLElement, useProseBox: boolean): void {
  const { doc } = rt;
  let nodes = Array.from(srcParent.childNodes);
  let proseBox: HTMLDivElement | null = null;
  let prevOut: CompiledNode | null = null;

  function targetProse() {
    if (!proseBox) {
      proseBox = doc.createElement("div");
      proseBox.className = "wsv-beat-prose-box";
      destParent.appendChild(proseBox);
    }
    return proseBox;
  }

  const appendProse = useProseBox && proseAppender(doc, targetProse);
  for (let i = 0; i < nodes.length; i++) {
    let child = nodes[i]!;
    if (child.nodeType === 3) {
      if (appendProse) appendProse(doc.createTextNode(child.textContent || ""), prevOut);
      else if (child.textContent?.trim()) destParent.appendChild(doc.createTextNode(child.textContent));
      continue;
    }
    if (child.nodeType !== 1) continue;
    let childTag = (child as Element).tagName.toLowerCase();

    if (childTag === "v:lead") {
      let leadEl = rt.compileElement(child as Element, prevOut);
      let nextIdx = nextElementSkippingWs(nodes, i + 1);
      if (nextIdx !== -1) {
        let nextTag = (nodes[nextIdx] as Element).tagName.toLowerCase();
        if (nextTag === "ul" || nextTag === "ol") {
          let listEl = rt.compileElement(nodes[nextIdx] as Element, leadEl);
          if (listEl && (listEl as Element).tagName === "UL") (listEl as Element).classList.add("wsv-scannable-list");
          let blk = doc.createElement("div");
          blk.className = "wsv-beat-block";
          if (leadEl && !leadEl.__wsvPortaled) blk.appendChild(leadEl);
          if (listEl && !listEl.__wsvPortaled) blk.appendChild(listEl);
          prevOut = appendProse ? appendProse(blk, prevOut) : destParent.appendChild(blk);
          i = nextIdx;
          continue;
        }
      }
      if (leadEl && !leadEl.__wsvPortaled) {
        prevOut = appendProse ? appendProse(leadEl, prevOut) : destParent.appendChild(leadEl);
      }
      continue;
    }

    if (useProseBox && EMBED_BLOCK_TAGS.has(childTag)) {
      proseBox = null;
      let embedEl = rt.compileElement(child as Element, prevOut);
      if (embedEl && !embedEl.__wsvPortaled) {
        destParent.appendChild(embedEl);
        prevOut = embedEl;
        if (childTag === "v:tabs" && embedEl.nodeType === 1) {
          const attached = attachFollowingWhens(rt, nodes, i + 1, embedEl as HTMLElement);
          if (attached.lastIndex > i) {
            i = attached.lastIndex;
            if (attached.lastBuilt) prevOut = attached.lastBuilt;
          }
        }
      }
      continue;
    }

    let built = rt.compileElement(child as Element, prevOut);
    if (built && !built.__wsvPortaled) {
      if ((built as Element).tagName === "UL") (built as Element).classList.add("wsv-scannable-list");
      prevOut = appendProse ? appendProse(built, prevOut) : destParent.appendChild(built);
      if (childTag === "v:tabs" && built.nodeType === 1) {
        const attached = attachFollowingWhens(rt, nodes, i + 1, built as HTMLElement);
        if (attached.lastIndex > i) {
          i = attached.lastIndex;
          if (attached.lastBuilt) prevOut = attached.lastBuilt;
        }
      }
    }
  }
}
