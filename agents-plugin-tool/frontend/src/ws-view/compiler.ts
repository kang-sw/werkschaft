import { assignSourceLocators, evalExpr, expandSelfClosing, exprReferencesStateKey, extractPrimaryKey, extractTermBodies, parseStateSpec, preprocessDsl, stripQuotes } from "./dsl.ts";
import { DANGEROUS_TAGS, EMBED_BLOCK_TAGS, SAFE_TAGS, SVG_SAFE_ATTRS, SVG_SAFE_TAGS, isChipEvent, normalizeTone, safeClasses, safeURL, toneClass, validAct, validChip } from "./sanitize.ts";
import { enhanceCodeBlocks, preserveCodeBinding } from "./code-blocks.ts";
import { errorText, nextViewNumber, renderErrorReporter } from "./feedback.ts";
import { viewT } from "./i18n-theme.ts";
import { createTermController } from "./terms.ts";
import { createContinuity } from "./continuity.ts";
import { buildInteractiveCanvas } from "./canvas.ts";
import type { ChartBlockSpec, ChartController, DiagramController, DiffPayload, LocatorEntry, PopoverEntry, ResolvedDiffItem, TermChipElement, ViewFocusSnapshot, ViewInstance, WsViewGlobal } from "./types.ts";

type CompiledElement = (HTMLElement | SVGElement) & { __wsvPortaled?: boolean };
type CompiledNode = CompiledElement | (DocumentFragment & { __wsvPortaled?: boolean });
interface TabButtonEntry {
  btn: HTMLButtonElement;
  val: string;
  choice: string;
  panel: HTMLDivElement | null;
}
interface TabGroupMeta {
  stateKey: string;
  groupId: string;
  buttons: TabButtonEntry[];
  inlinePanels: HTMLDivElement[];
}
export interface MountTargetWithDiff extends HTMLElement {
  __wsvPanelDiff?: { source: Element | null; items: ResolvedDiffItem[] };
}
const activeViews: ViewInstance[] = [];
const CHART_FALLBACK_PREVIEW_CHARS = 4000;

// The chart runtime lives in the lazy wb-vega-lite bundle (bridge.mountChart),
// so ws-view and Remote Chat never carry it. Without that bundle a chart
// degrades to this inert card: title, reason and a text-only raw JSON preview.
function chartFallback(doc: Document, block: ChartBlockSpec, reason: string): ChartController {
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

function mountChart(doc: Document, global: WsViewGlobal, block: ChartBlockSpec, view: number, chart: number): ChartController {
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

function collectAttachedWhenNodes(nodes: Node[], startIdx: number, stateKey: string): Array<{ index: number; el: Element }> {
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

export function createView(
  rawDsl: string, mountTarget: HTMLElement, diffPayload?: DiffPayload | null, sourceEl?: Element | null,
  viewSeq = nextViewNumber(mountTarget.ownerDocument)
): ViewInstance | null {
  const doc = mountTarget.ownerDocument;
  const global = (doc.defaultView || globalThis) as unknown as WsViewGlobal;
  let actToken = sourceEl && sourceEl.getAttribute ? (sourceEl.getAttribute("data-wsv-act-token") || "") : "";
  let prep = preprocessDsl(rawDsl);
  let parsed = new DOMParser().parseFromString(prep.html, "text/html");
  let srcRoot = parsed.body.querySelector("ws\\:view") || parsed.body.firstElementChild;
  if (!srcRoot) return null;

  let tabGroupSeq = 0;
  const tabGroupMeta = new WeakMap<HTMLElement, TabGroupMeta>();
  let state = parseStateSpec(srcRoot.getAttribute("state"));
  const continuity = createContinuity(srcRoot, state, sync);
  let watchers: Array<() => void> = [];
  let popovers: PopoverEntry[] = [];
  let mermaidControllers: DiagramController[] = [];
  let chartControllers: ChartController[] = [];
  let stepStack: Array<{ count: number }> = [];
  let svgContextDepth = 0;
  let hasTerms = false;
  let cleanups: Array<() => void> = [];

  let viewEl = doc.createElement("div");
  viewEl.className = "wsv-view";

  let hasDiff = !!(diffPayload && Array.isArray(diffPayload.items) && diffPayload.items.length);
  let nodeToLoc = hasDiff ? assignSourceLocators(srcRoot) : null;
  let locatorMap = hasDiff ? new Map<string, Element>() : null;
  let containerBodyMap = hasDiff ? new Map<string, LocatorEntry>() : null;
  let diffDelContainers = hasDiff ? new Set<string>() : null;
  if (hasDiff) {
    locatorMap!.set("", mountTarget);
    containerBodyMap!.set("", { host: viewEl, block: mountTarget });
    diffPayload!.items.forEach(function (it) {
      if (it && it.k === "del" && it.cont) diffDelContainers!.add(it.cont);
    });
  }
  function recordLocator(srcEl: Element, outEl: Element, headEl?: Element | null, bodyHost?: Element) {
    if (!hasDiff || !outEl || outEl.nodeType !== 1) return;
    let loc = nodeToLoc!.get(srcEl);
    if (loc === undefined) return;
    locatorMap!.set(loc, outEl);
    if (headEl !== undefined) locatorMap!.set(loc + "/@head", headEl || outEl);
    containerBodyMap!.set(loc, { host: bodyHost || outEl, block: outEl });
  }

  function hydrateViewMath(target?: Element) {
    if (global.WsMath && typeof global.WsMath.render === "function") {
      global.WsMath.render(target || viewEl);
    }
  }

  const termController = createTermController({ doc, global, viewEl, cleanups, hydrateViewMath });

  function bindInteractiveAttrs(srcEl: Element, outEl: HTMLElement | SVGElement) {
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
      if (changed) sync();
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

  function positionPopover(entry: PopoverEntry) {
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

  function attachFollowingWhens(nodes: Node[], startIdx: number, wrapEl: HTMLElement): { lastIndex: number; lastBuilt: CompiledNode | null } {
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
      const builtWhen = compileElement(m.el, whenPrevOut);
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

  function compileChildren(srcParent: Node, destParent: Node) {
    let prevOut: CompiledNode | null = null;
    const nodes = Array.from(srcParent.childNodes);
    for (let i = 0; i < nodes.length; i++) {
      const child = nodes[i]!;
      if (child.nodeType === 3) {
        if (child.textContent && (child.textContent.trim() || (srcParent as Element).closest?.("pre"))) destParent.appendChild(doc.createTextNode(child.textContent));
        else if (child.textContent && destParent.childNodes.length) destParent.appendChild(doc.createTextNode(" "));
        continue;
      }
      if (child.nodeType !== 1) continue;
      const childEl = child as Element;
      const built = compileElement(childEl, prevOut);
      if (built && !built.__wsvPortaled) {
        destParent.appendChild(built);
        prevOut = built;
        if (childEl.tagName.toLowerCase() === "v:tabs" && built.nodeType === 1) {
          const attached = attachFollowingWhens(nodes, i + 1, built as HTMLElement);
          if (attached.lastIndex > i) {
            i = attached.lastIndex;
            if (attached.lastBuilt) prevOut = attached.lastBuilt;
          }
        }
      }
    }
  }

  function compileHtmlFragment(htmlStr: string, destEl: HTMLElement) {
    let protectedHtml = extractTermBodies(htmlStr, prep.termBodies);
    let frag = new DOMParser().parseFromString(expandSelfClosing(protectedHtml), "text/html");
    compileChildren(frag.body, destEl);
  }

  function nextElementSkippingWs(nodes: Node[], startIdx: number) {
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

  function compileEditorialChildren(srcParent: Element, destParent: HTMLElement, useProseBox: boolean) {
    let nodes = Array.from(srcParent.childNodes);
    let proseBox: HTMLDivElement | null = null;
    let prevOut: CompiledNode | null = null;

    function targetProse() {
      if (!useProseBox) return destParent;
      if (!proseBox) {
        proseBox = doc.createElement("div");
        proseBox.className = "wsv-beat-prose-box";
        destParent.appendChild(proseBox);
      }
      return proseBox;
    }

    for (let i = 0; i < nodes.length; i++) {
      let child = nodes[i]!;
      if (child.nodeType === 3) {
        if (child.textContent && child.textContent.trim()) {
          targetProse().appendChild(doc.createTextNode(child.textContent));
        }
        continue;
      }
      if (child.nodeType !== 1) continue;
      let childTag = (child as Element).tagName.toLowerCase();

      if (childTag === "v:lead") {
        let leadEl = compileElement(child as Element, prevOut);
        let nextIdx = nextElementSkippingWs(nodes, i + 1);
        if (nextIdx !== -1) {
          let nextTag = (nodes[nextIdx] as Element).tagName.toLowerCase();
          if (nextTag === "ul" || nextTag === "ol") {
            let listEl = compileElement(nodes[nextIdx] as Element, leadEl);
            if (listEl && (listEl as Element).tagName === "UL") (listEl as Element).classList.add("wsv-scannable-list");
            let blk = doc.createElement("div");
            blk.className = "wsv-beat-block";
            if (leadEl && !leadEl.__wsvPortaled) blk.appendChild(leadEl);
            if (listEl && !listEl.__wsvPortaled) blk.appendChild(listEl);
            targetProse().appendChild(blk);
            prevOut = blk;
            i = nextIdx;
            continue;
          }
        }
        if (leadEl && !leadEl.__wsvPortaled) {
          targetProse().appendChild(leadEl);
          prevOut = leadEl;
        }
        continue;
      }

      if (useProseBox && EMBED_BLOCK_TAGS.has(childTag)) {
        proseBox = null;
        let embedEl = compileElement(child as Element, prevOut);
        if (embedEl && !embedEl.__wsvPortaled) {
          destParent.appendChild(embedEl);
          prevOut = embedEl;
          if (childTag === "v:tabs" && embedEl.nodeType === 1) {
            const attached = attachFollowingWhens(nodes, i + 1, embedEl as HTMLElement);
            if (attached.lastIndex > i) {
              i = attached.lastIndex;
              if (attached.lastBuilt) prevOut = attached.lastBuilt;
            }
          }
        }
        continue;
      }

      let built = compileElement(child as Element, prevOut);
      if (built && !built.__wsvPortaled) {
        if ((built as Element).tagName === "UL") (built as Element).classList.add("wsv-scannable-list");
        let host = useProseBox ? targetProse() : destParent;
        host.appendChild(built);
        prevOut = built;
        if (childTag === "v:tabs" && built.nodeType === 1) {
          const attached = attachFollowingWhens(nodes, i + 1, built as HTMLElement);
          if (attached.lastIndex > i) {
            i = attached.lastIndex;
            if (attached.lastBuilt) prevOut = attached.lastBuilt;
          }
        }
      }
    }
  }

  function compileElement(el: Element, prevSibling: CompiledNode | null): CompiledNode | null {
    let built = compileElementInner(el, prevSibling);
    if (hasDiff && built && built.nodeType === 1) {
      let loc = nodeToLoc!.get(el);
      if (loc !== undefined && !locatorMap!.has(loc)) {
        locatorMap!.set(loc, built as Element);
        containerBodyMap!.set(loc, { host: built as Element, block: built as Element });
      }
    }
    return built;
  }

  function compileElementInner(el: Element, prevSibling: CompiledNode | null): CompiledNode | null {
    let tag = el.tagName.toLowerCase();

    if (tag === "v:article") {
      let art = doc.createElement("article");
      art.className = "wsv-art-root";
      let eyebrow = el.getAttribute("eyebrow");
      let artTitle = el.getAttribute("title");
      let subtitle = el.getAttribute("subtitle");
      let header = null;
      if (eyebrow || artTitle || subtitle) {
        header = doc.createElement("header");
        header.className = "wsv-art-header";
        if (eyebrow) {
          let eb = doc.createElement("span");
          eb.className = "wsv-art-eyebrow";
          eb.textContent = eyebrow;
          header.appendChild(eb);
        }
        if (artTitle) {
          let h1 = doc.createElement("h1");
          h1.className = "wsv-art-h1";
          h1.textContent = artTitle;
          header.appendChild(h1);
        }
        if (subtitle) {
          let sub = doc.createElement("p");
          sub.className = "wsv-art-subtitle";
          sub.textContent = subtitle;
          header.appendChild(sub);
        }
        art.appendChild(header);
      }

      let beatsStack = doc.createElement("div");
      beatsStack.className = "wsv-beats-stack";
      compileEditorialChildren(el, beatsStack, false);
      art.appendChild(beatsStack);
      recordLocator(el, art, header || art, beatsStack);

      return art;
    }

    if (tag === "v:beat") {
      let sec = doc.createElement("section");
      sec.className = "wsv-beat-section";
      let beatId = el.getAttribute("id");
      if (beatId && /^[a-zA-Z0-9_-]+$/.test(beatId)) sec.id = beatId;
      let bNum = el.getAttribute("num");
      let bTitle = el.getAttribute("title");
      let bHead = null;
      if (bNum || bTitle) {
        bHead = doc.createElement("div");
        bHead.className = "wsv-beat-head";
        if (bNum) {
          let nEl = doc.createElement("span");
          nEl.className = "wsv-beat-num";
          nEl.textContent = bNum;
          bHead.appendChild(nEl);
        }
        if (bTitle) {
          let tEl = doc.createElement("h2");
          tEl.className = "wsv-beat-title";
          tEl.textContent = bTitle;
          bHead.appendChild(tEl);
        }
        sec.appendChild(bHead);
      }
      compileEditorialChildren(el, sec, true);
      recordLocator(el, sec, bHead || sec, sec);
      return sec;
    }

    if (tag === "v:lead") {
      let leadP = doc.createElement("p");
      leadP.className = "wsv-beat-lead";
      let tmpLead = doc.createElement("div");
      compileChildren(el, tmpLead);
      let leadChildren = Array.from(tmpLead.childNodes);
      let meaningful = leadChildren.filter(function (n) {
        return n.nodeType !== 3 || (n.textContent && n.textContent.trim());
      });
      if (meaningful.length === 1 && meaningful[0]!.nodeType === 1 && (meaningful[0] as Element).tagName === "P") {
        while (meaningful[0]!.firstChild) leadP.appendChild(meaningful[0]!.firstChild!);
      } else {
        let pIdx = 0;
        leadChildren.forEach(function (n) {
          if (n.nodeType === 1 && (n as Element).tagName === "P") {
            if (pIdx > 0) leadP.appendChild(doc.createElement("br"));
            while (n.firstChild) leadP.appendChild(n.firstChild);
            pIdx++;
          } else {
            leadP.appendChild(n);
          }
        });
      }
      return leadP;
    }

    if (tag === "v:steps") {
      let stepsEl = doc.createElement("div");
      stepsEl.className = "wsv-steps wsv-beats-stack";
      stepStack.push({ count: 0 });
      compileChildren(el, stepsEl);
      stepStack.pop();
      return stepsEl;
    }

    if (tag === "v:step") {
      let stepCtx = stepStack.length ? stepStack[stepStack.length - 1] : null;
      if (stepCtx) stepCtx.count++;
      let sNum = el.getAttribute("num");
      if (!sNum && stepCtx) {
        sNum = stepCtx.count < 10 ? "0" + stepCtx.count : String(stepCtx.count);
      }
      let sTone = normalizeTone(el.getAttribute("tone"), "blue");
      let stepSec = doc.createElement("section");
      stepSec.className = "wsv-step wsv-beat-section " + toneClass(sTone, "blue");
      let stepId = el.getAttribute("id");
      if (stepId && /^[a-zA-Z0-9_-]+$/.test(stepId)) stepSec.id = stepId;
      let sTitle = el.getAttribute("title");
      let sHead = null;
      if (sNum || sTitle) {
        sHead = doc.createElement("div");
        sHead.className = "wsv-beat-head";
        if (sNum) {
          let snEl = doc.createElement("span");
          snEl.className = "wsv-beat-num";
          snEl.textContent = sNum;
          sHead.appendChild(snEl);
        }
        if (sTitle) {
          let stEl = doc.createElement("h2");
          stEl.className = "wsv-beat-title";
          stEl.textContent = sTitle;
          sHead.appendChild(stEl);
        }
        stepSec.appendChild(sHead);
      }
      compileEditorialChildren(el, stepSec, true);
      recordLocator(el, stepSec, sHead || stepSec, stepSec);
      return stepSec;
    }

    if (tag === "v:em") {
      let emTone = normalizeTone(el.getAttribute("tone"), "blue");
      if (emTone === "default") emTone = "blue";
      let emSpan = doc.createElement("span");
      emSpan.className = "wsv-em wsv-em-" + emTone;
      compileChildren(el, emSpan);
      return emSpan;
    }

    if (tag === "v:term") {
      hasTerms = true;
      if (viewEl.isConnected) termController.attachTermInteractions();
      let termTone = normalizeTone(el.getAttribute("tone"), "blue");
      let label = el.getAttribute("label") || el.getAttribute("title") || "";
      let termTitle = el.getAttribute("title") || label;
      let termTag = el.getAttribute("tag") || "";
      let termFormula = el.getAttribute("formula") || "";

      let bodyTemplate = doc.createElement("div");
      svgContextDepth++;
      let termIdx = parseInt(el.getAttribute("data-wsv-term-idx") || "", 10);
      if (Object.prototype.hasOwnProperty.call(prep.termBodies, termIdx)) {
        compileHtmlFragment(prep.termBodies[termIdx]!, bodyTemplate);
      } else {
        compileChildren(el, bodyTemplate);
      }
      svgContextDepth--;

      let chipBtn: HTMLButtonElement & TermChipElement = doc.createElement("button");
      chipBtn.type = "button";
      chipBtn.className = "wsv-term-chip " + toneClass(termTone, "blue");
      chipBtn.setAttribute("aria-haspopup", "dialog");
      chipBtn.setAttribute("aria-expanded", "false");
      chipBtn.setAttribute("data-open", "false");
      chipBtn.setAttribute("data-pinned", "false");

      let chipDot = doc.createElement("i");
      chipDot.className = "wsv-term-chip-dot";
      chipDot.setAttribute("aria-hidden", "true");
      let chipLbl = doc.createElement("span");
      chipLbl.textContent = label || termTitle;
      chipBtn.appendChild(chipDot);
      chipBtn.appendChild(chipLbl);

      chipBtn.__wsvTermData = {
        tone: termTone,
        title: termTitle,
        tag: termTag,
        formula: termFormula,
        bodyTemplate: bodyTemplate
      };
      return chipBtn;
    }

    if (tag === "v:deep") {
      let deepTone = normalizeTone(el.getAttribute("tone"), "blue");
      let initOpen = el.hasAttribute("open") && el.getAttribute("open") !== "false";
      let rail = doc.createElement("div");
      rail.className = "wsv-deep-rail " + toneClass(deepTone, "blue");
      rail.setAttribute("data-open", initOpen ? "true" : "false");

      let trigBtn = doc.createElement("button");
      trigBtn.type = "button";
      trigBtn.className = "wsv-deep-trigger";
      trigBtn.setAttribute("aria-expanded", initOpen ? "true" : "false");

      let trigLeft = doc.createElement("span");
      trigLeft.className = "wsv-deep-trigger-left";
      let caret = doc.createElement("span");
      caret.className = "wsv-deep-caret";
      caret.setAttribute("aria-hidden", "true");
      caret.textContent = "▸";
      let lblSpan = doc.createElement("span");
      lblSpan.className = "wsv-deep-label";
      let prefix = viewT("js.wb.view.deep.prefix");
      let rawSum = (el.getAttribute("summary") || "").trim();
      lblSpan.textContent = rawSum ? el.getAttribute("summary")! : prefix;
      trigLeft.appendChild(caret);
      trigLeft.appendChild(lblSpan);
      trigBtn.appendChild(trigLeft);

      let deepBadge = el.getAttribute("badge");
      if (deepBadge) {
        let dbSpan = doc.createElement("span");
        dbSpan.className = "wsv-deep-badge";
        dbSpan.textContent = deepBadge;
        trigBtn.appendChild(dbSpan);
      }
      rail.appendChild(trigBtn);

      let deepPanel = doc.createElement("div");
      deepPanel.className = "wsv-deep-panel";
      let deepClip = doc.createElement("div");
      deepClip.className = "wsv-deep-clip";
      let deepBody = doc.createElement("div");
      deepBody.className = "wsv-deep-body";
      compileChildren(el, deepBody);
      deepClip.appendChild(deepBody);
      deepPanel.appendChild(deepClip);
      rail.appendChild(deepPanel);

      let open = initOpen;
      trigBtn.addEventListener("click", function () {
        open = !open;
        rail.setAttribute("data-open", open ? "true" : "false");
        trigBtn.setAttribute("aria-expanded", open ? "true" : "false");
        if (open) hydrateViewMath(rail);
        if (global.wbPanelDiff && global.wbPanelDiff.relayout) global.wbPanelDiff.relayout(mountTarget);
      });
      deepPanel.addEventListener("transitionend", function (ev) {
        if (ev.target === deepPanel && global.wbPanelDiff && global.wbPanelDiff.relayout) {
          global.wbPanelDiff.relayout(mountTarget);
        }
      });
      return rail;
    }

    if (tag === "v:compare") {
      let cmp = doc.createElement("div");
      let cmpCols = (el.getAttribute("cols") || "1:1").trim();
      cmp.className = "wsv-compare-grid";
      if (cmpCols && cmpCols !== "1:1" && /^[1-9]:[1-9]$/.test(cmpCols)) {
        cmp.className += " wsv-compare-" + cmpCols.replace(":", "-");
      }
      compileChildren(el, cmp);
      return cmp;
    }

    if (tag === "v:figure") {
      let figTone = normalizeTone(el.getAttribute("tone"), "default");
      let fig = doc.createElement("figure");
      fig.className = "wsv-figure " + toneClass(figTone, "default");
      let figTitle = el.getAttribute("title");
      if (figTitle) {
        let fHead = doc.createElement("div");
        fHead.className = "wsv-figure-head";
        let fTitle = doc.createElement("div");
        fTitle.className = "wsv-figure-title";
        fTitle.textContent = figTitle;
        fHead.appendChild(fTitle);
        fig.appendChild(fHead);
      }
      let fBody = doc.createElement("div");
      fBody.className = "wsv-figure-body";
      svgContextDepth++;
      compileChildren(el, fBody);
      svgContextDepth--;
      fig.appendChild(fBody);
      let figCaption = el.getAttribute("caption");
      if (figCaption) {
        let fCap = doc.createElement("figcaption");
        fCap.className = "wsv-figure-caption";
        fCap.textContent = figCaption;
        fig.appendChild(fCap);
      }
      return fig;
    }

    if (tag === "v:metric") {
      let metTone = normalizeTone(el.getAttribute("tone"), "muted");
      let met = doc.createElement("div");
      met.className = "wsv-metric " + toneClass(metTone, "muted");
      let metLabel = el.getAttribute("label");
      if (metLabel) {
        let ml = doc.createElement("div");
        ml.className = "wsv-metric-label";
        ml.textContent = metLabel;
        met.appendChild(ml);
      }
      let valRow = doc.createElement("div");
      valRow.className = "wsv-metric-val-row";
      let valEl = doc.createElement("span");
      valEl.className = "wsv-metric-value";
      let metVal = el.getAttribute("value");
      if (metVal !== null) valEl.textContent = metVal;
      else compileChildren(el, valEl);
      valRow.appendChild(valEl);
      let metUnit = el.getAttribute("unit");
      if (metUnit) {
        let mu = doc.createElement("span");
        mu.className = "wsv-metric-unit";
        mu.textContent = metUnit;
        valRow.appendChild(mu);
      }
      let metDelta = el.getAttribute("delta");
      if (metDelta) {
        let md = doc.createElement("span");
        md.className = "wsv-metric-delta";
        md.textContent = metDelta;
        valRow.appendChild(md);
      }
      met.appendChild(valRow);
      return met;
    }

    if (tag === "v:split") {
      let d = doc.createElement("div");
      d.className = "wsv-split wsv-split-" + (el.getAttribute("cols") || "1:1").replace(":", "-");
      compileChildren(el, d);
      return d;
    }
    if (tag === "v:grid") {
      let g = doc.createElement("div");
      g.className = "wsv-grid wsv-grid-" + (el.getAttribute("cols") || "2");
      compileChildren(el, g);
      return g;
    }
    if (tag === "v:stack" || tag === "v:row") {
      let box = doc.createElement("div");
      box.className = tag === "v:stack" ? "wsv-stack" : "wsv-row";
      let align = el.getAttribute("align");
      if (align === "between") box.className += " wsv-row-between";
      if (align === "end") box.className += " wsv-row-end";
      compileChildren(el, box);
      return box;
    }
    if (tag === "v:tabs") {
      let sk = el.getAttribute("state") || "tab";
      let groupId = "wsv-t-" + viewSeq + "-" + (++tabGroupSeq);
      let wrap = doc.createElement("div");
      wrap.className = "wsv-tabs-wrap";
      let bar = doc.createElement("div");
      bar.className = "wsv-tabs";
      bar.setAttribute("role", "tablist");
      wrap.appendChild(bar);
      let buttons: TabButtonEntry[] = [];
      let inlinePanels: HTMLDivElement[] = [];
      Array.from(el.children).filter(function (c) { return c.tagName.toLowerCase() === "v:tab"; }).forEach(function (tabSrc, idx) {
        const explicit = tabSrc.getAttribute("value"), label = tabSrc.getAttribute("label");
        const val = explicit || String(idx);
        const choice = explicit ? "value:" + explicit : label ? "label:" + label : "";
        continuity.tab(sk, choice, val);
        if (state[sk] === undefined && idx === 0) state[sk] = val;
        let tabId = groupId + "-tab-" + idx;
        let btn = doc.createElement("button");
        btn.type = "button";
        btn.className = "wsv-tab";
        btn.setAttribute("id", tabId);
        btn.setAttribute("role", "tab");
        btn.textContent = tabSrc.getAttribute("label") || val;
        btn.addEventListener("click", function () { state[sk] = val; continuity.choose("tab", sk, choice); sync(); });
        btn.addEventListener("keydown", function (event) {
          const ev = event as KeyboardEvent;
          if (ev.altKey || ev.ctrlKey || ev.metaKey || !buttons.length) return;
          let nextIdx = -1;
          if (ev.key === "ArrowRight") nextIdx = (idx + 1) % buttons.length;
          else if (ev.key === "ArrowLeft") nextIdx = (idx - 1 + buttons.length) % buttons.length;
          else if (ev.key === "Home") nextIdx = 0;
          else if (ev.key === "End") nextIdx = buttons.length - 1;
          if (nextIdx < 0) return;
          ev.preventDefault();
          const target = buttons[nextIdx]!;
          (target.btn as HTMLElement & { focus?: () => void }).focus?.();
          (target.btn as HTMLElement & { scrollIntoView?: (opts?: ScrollIntoViewOptions) => void }).scrollIntoView?.({ block: "nearest", inline: "nearest" });
          state[sk] = target.val;
          continuity.choose("tab", sk, target.choice);
          sync();
        });
        bar.appendChild(btn);
        let tabLoc = hasDiff ? nodeToLoc!.get(tabSrc) : undefined;
        let panel: HTMLDivElement | null = null;
        if (tabSrc.innerHTML.trim() || (tabLoc && diffDelContainers!.has(tabLoc))) {
          let panelId = groupId + "-panel-" + idx;
          panel = doc.createElement("div");
          panel.className = "wsv-tab-panel";
          panel.setAttribute("id", panelId);
          panel.setAttribute("role", "tabpanel");
          panel.setAttribute("aria-labelledby", tabId);
          btn.setAttribute("aria-controls", panelId);
          compileChildren(tabSrc, panel);
          wrap.appendChild(panel);
          inlinePanels.push(panel);
        }
        if (hasDiff && tabLoc !== undefined) {
          let tabTarget = panel || wrap;
          locatorMap!.set(tabLoc, tabTarget);
          containerBodyMap!.set(tabLoc, { host: tabTarget, block: tabTarget });
        }
        buttons.push({ btn, val, choice, panel });
      });
      watchers.push(function () {
        let anyActive = false;
        let anyInlineVisible = false;
        buttons.forEach(function (entry) {
          const active = String(state[sk] || "") === entry.val;
          if (active) anyActive = true;
          entry.btn.setAttribute("data-ws-active", active ? "true" : "false");
          entry.btn.setAttribute("aria-selected", active ? "true" : "false");
          entry.btn.setAttribute("tabindex", active ? "0" : "-1");
          if (entry.panel) {
            entry.panel.hidden = !active;
            if (active) anyInlineVisible = true;
          }
        });
        if (!anyActive && buttons.length) buttons[0]!.btn.setAttribute("tabindex", "0");
        wrap.classList.toggle("wsv-tabs-attached", anyInlineVisible);
      });
      tabGroupMeta.set(wrap, { stateKey: sk, groupId, buttons, inlinePanels });
      recordLocator(el, wrap, bar, wrap);
      return wrap;
    }
    if (tag === "v:card") {
      let card = doc.createElement("div");
      let tone = el.getAttribute("tone") || "default";
      card.className = "wsv-card " + toneClass(tone);
      if (bindInteractiveAttrs(el, card)) card.classList.add("wsv-interactive");
      let title = el.getAttribute("title"), subtitle = el.getAttribute("subtitle"), badge = el.getAttribute("badge");
      if (title || subtitle || badge) {
        let head = doc.createElement("div"); head.className = "wsv-card-head";
        let titles = doc.createElement("div"); titles.className = "wsv-card-titles";
        if (title) { let h = doc.createElement("div"); h.className = "wsv-card-title"; h.textContent = title; titles.appendChild(h); }
        if (subtitle) { let sub = doc.createElement("div"); sub.className = "wsv-card-sub"; sub.textContent = subtitle; titles.appendChild(sub); }
        head.appendChild(titles);
        if (badge) { let b = doc.createElement("span"); b.className = "wsv-badge " + toneClass(el.getAttribute("badge-tone") || tone); b.textContent = badge; head.appendChild(b); }
        card.appendChild(head);
      }
      let body = doc.createElement("div"); body.className = "wsv-card-body";
      compileChildren(el, body);
      if (body.childNodes.length) card.appendChild(body);
      return card;
    }
    if (tag === "v:callout") {
      let co = doc.createElement("div");
      co.className = "wsv-callout " + toneClass(el.getAttribute("tone") || "blue");
      if (el.getAttribute("title")) { let cth = doc.createElement("div"); cth.className = "wsv-callout-title"; cth.textContent = el.getAttribute("title"); co.appendChild(cth); }
      let cbody = doc.createElement("div"); compileChildren(el, cbody); co.appendChild(cbody);
      return co;
    }
    if (tag === "v:badge") {
      let bd = doc.createElement("span");
      bd.className = "wsv-badge " + toneClass(el.getAttribute("tone") || "default");
      if (el.hasAttribute("dot")) { let dot = doc.createElement("span"); dot.className = "wsv-badge-dot"; bd.appendChild(dot); }
      compileChildren(el, bd);
      bindInteractiveAttrs(el, bd);
      return bd;
    }
    if (tag === "v:kv") {
      let row = doc.createElement("div"); row.className = "wsv-kv";
      let kEl = doc.createElement("span"); kEl.className = "wsv-kv-k"; kEl.textContent = el.getAttribute("k") || el.getAttribute("label") || "";
      let vEl = doc.createElement("span"); vEl.className = "wsv-kv-v";
      if (el.hasAttribute("mono")) vEl.classList.add("wsv-mono");
      if (el.getAttribute("tone")) vEl.classList.add(toneClass(el.getAttribute("tone")));
      let vAttr = el.getAttribute("v") || el.getAttribute("value");
      if (vAttr) vEl.textContent = vAttr;
      else { compileChildren(el, vEl); if (vEl.childNodes.length) row.classList.add("wsv-kv-block"); }
      row.appendChild(kEl); row.appendChild(vEl);
      return row;
    }
    if (tag === "v:trigger") {
      let trig = doc.createElement("button"); trig.type = "button";
      trig.className = "wsv-trigger wsv-var-" + (el.getAttribute("variant") || "subtle");
      compileChildren(el, trig);
      bindInteractiveAttrs(el, trig);
      return trig;
    }
    if (tag === "v:when") {
      let expr = el.getAttribute("expr") || "";
      let w = doc.createElement("div"); w.className = "wsv-when";
      compileChildren(el, w);
      watchers.push(function () { w.hidden = !evalExpr(expr, state); });
      return w;
    }
    if (tag === "v:popover") {
      let popExpr = el.getAttribute("when") || "", popKey = extractPrimaryKey(popExpr);
      let pop: HTMLDivElement & { __wsvPortaled?: boolean } = doc.createElement("div"); pop.className = "wsv-popover"; pop.hidden = true; pop.setAttribute("role", "dialog");
      if (el.getAttribute("title")) {
        let pHead = doc.createElement("div"); pHead.className = "wsv-popover-head";
        let pT = doc.createElement("span"); pT.className = "wsv-popover-title"; pT.textContent = el.getAttribute("title");
        let pX = doc.createElement("button"); pX.type = "button"; pX.className = "wsv-popover-close"; pX.textContent = "×";
        pX.addEventListener("click", function (ev) { ev.stopPropagation(); if (popKey) { state[popKey] = ""; sync(); } });
        pHead.appendChild(pT); pHead.appendChild(pX); pop.appendChild(pHead);
      }
      let pBody = doc.createElement("div"); pBody.className = "wsv-popover-body"; compileChildren(el, pBody); pop.appendChild(pBody);
      pop.addEventListener("click", function (ev) { ev.stopPropagation(); });
      let entry = { el: pop, expr: popExpr, stateKey: popKey, anchorEl: prevSibling as Element | null, align: el.getAttribute("align") || "left" };
      popovers.push(entry); viewEl.appendChild(pop);
      watchers.push(function () {
        if (evalExpr(popExpr, state)) {
          pop.hidden = false; positionPopover(entry);
          global.requestAnimationFrame(function () { positionPopover(entry); pop.setAttribute("data-ws-open", "true"); });
        } else { pop.setAttribute("data-ws-open", "false"); pop.hidden = true; }
      });
      pop.__wsvPortaled = true;
      return pop;
    }
    if (tag === "v:drawer") {
      let drExpr = el.getAttribute("when") || "";
      let dr = doc.createElement("div"); dr.className = "wsv-drawer"; dr.setAttribute("data-ws-open", "false");
      let clip = doc.createElement("div"); clip.className = "wsv-drawer-clip";
      let inner = doc.createElement("div"); inner.className = "wsv-drawer-inner";
      let dt = null;
      if (el.getAttribute("title")) { dt = doc.createElement("div"); dt.className = "wsv-drawer-title"; dt.textContent = el.getAttribute("title"); inner.appendChild(dt); }
      compileChildren(el, inner); clip.appendChild(inner); dr.appendChild(clip);
      watchers.push(function () { dr.setAttribute("data-ws-open", evalExpr(drExpr, state) ? "true" : "false"); });
      dr.addEventListener("transitionend", function (ev) {
        if (ev.target === dr && global.wbPanelDiff && global.wbPanelDiff.relayout) {
          global.wbPanelDiff.relayout(mountTarget);
        }
      });
      recordLocator(el, dr, dt || dr, inner);
      return dr;
    }
    if (tag === "v:mermaid") {
      let idx = parseInt(el.getAttribute("data-wsv-mmd-idx") || "", 10);
      return prep.mmdBlocks[idx] ? buildInteractiveCanvas(prep.mmdBlocks[idx]!, { doc, global, state, continuity, cleanups, popovers, mermaidControllers, termController, compileHtmlFragment, hydrateViewMath }) : null;
    }
    if (tag === "v:chart") {
      // The JSON body never reaches the HTML parser; an index-less chart is unclosed.
      const chartIdx = parseInt(el.getAttribute("data-wsv-chart-idx") || "", 10);
      const extracted = prep.chartBlocks[chartIdx];
      const block = extracted || { attrs: { title: el.getAttribute("title") || "" }, source: el.textContent || "" };
      const ordinal = extracted ? chartIdx + 1 : prep.chartBlocks.length + 1;
      const chart = mountChart(doc, global, block, viewSeq, ordinal);
      chartControllers.push(chart);
      cleanups.push(function () { chart.destroy(); });
      recordLocator(el, chart.el);
      return chart.el;
    }

    if (DANGEROUS_TAGS.has(tag)) return null;
    let chip = validChip(el);
    let inChip = chip || validChip(el.closest(".wbref"));
    let act = validAct(el, actToken);
    let inAct = act || Boolean(el.closest && validAct(el.closest(".wsact"), actToken));
    let svgAllowed = inChip || inAct || svgContextDepth > 0;
    let svgTag = SVG_SAFE_TAGS.has(tag);
    let mathMode = el.getAttribute("data-ws-math");
    let isMathEl = (tag === "span" || tag === "div") && el.classList && el.classList.contains("ws-math") && (mathMode === "inline" || mathMode === "block");
    if (!SAFE_TAGS.has(tag) && !(svgTag && svgAllowed)) {
      let fragment = doc.createDocumentFragment();
      compileChildren(el, fragment);
      return fragment;
    }
    let clone = svgTag ? doc.createElementNS("http://www.w3.org/2000/svg", tag) : doc.createElement(tag);
    Array.from(el.attributes).forEach(function (a) {
      let key = a.name.toLowerCase(), value = a.value;
      if (/^on/.test(key) || key === "style" || key === "srcdoc") return;
      if (key === "data-ws-act-trust") return;
      if (key === "data-ws-act" || key === "data-ws-act-params") {
        if (act) clone.setAttribute(key, value);
        return;
      }
      if (key === "data-ws-math") {
        if (isMathEl) clone.setAttribute("data-ws-math", value);
        return;
      }
      if (key === "data-wb-nav" || key === "data-wb-topic" || key === "data-kind" || key === "data-missing") {
        if (chip) clone.setAttribute(key, value);
        return;
      }
      if (key === "href" || key === "src") {
        if (svgTag) return;
        if (safeURL(value) && (key !== "href" || value.charAt(0) !== "#" || !el.classList.contains("wbref") || chip)) clone.setAttribute(key, value);
        return;
      }
      if (key === "class") {
        let classes = safeClasses(el, value, !!inChip, inAct, !!isMathEl);
        if (classes) clone.setAttribute("class", classes);
        return;
      }
      if (svgTag && svgAllowed) {
        if (SVG_SAFE_ATTRS.test(key) || (inAct && key === "focusable" && value === "false")) {
          clone.setAttribute(key === "viewbox" ? "viewBox" : key, value);
        }
        return;
      }
      if (/^(?:title|alt|width|height|colspan|rowspan|scope|start|reversed|open|type|disabled|aria-[a-z-]+)$/.test(key) ||
          ((chip || act) && /^(?:role|tabindex)$/.test(key))) {
        clone.setAttribute(key, value);
      }
    });
    if (tag === "a") clone.setAttribute("rel", "noopener noreferrer");
    compileChildren(el, clone);
    bindInteractiveAttrs(el, clone);
    return clone;
  }

  function sync() {
    watchers.forEach(function (fn) { fn(); });
    if (global.wbPanelDiff && global.wbPanelDiff.relayout) global.wbPanelDiff.relayout(mountTarget);
  }

  compileChildren(srcRoot, viewEl);
  if (hasTerms) termController.attachTermInteractions();
  mountTarget.innerHTML = "";
  mountTarget.appendChild(viewEl);
  cleanups.push(enhanceCodeBlocks(viewEl));
  hydrateViewMath(viewEl);
  sync();
  chartControllers.forEach(function (c) { c.render(); });

  if (hasDiff) {
    let resolvedItems: ResolvedDiffItem[] = [];
    diffPayload!.items.forEach(function (it) {
      if (!it || (it.k !== "new" && it.k !== "mod" && it.k !== "del")) return;
      let loc = typeof it.loc === "string" ? it.loc : "";
      let change: ResolvedDiffItem["change"] = { k: it.k };
      if (it.after) change.after = true;
      if (typeof it.old === "string" && it.old) change.old = it.old;
      if (Array.isArray(it.words) && it.words.length) change.words = it.words;
      if (it.wd) change.wd = true;

      if (it.k === "del") {
        let anchor = loc ? locatorMap!.get(loc) : null;
        if (anchor && anchor.parentNode) {
          resolvedItems.push({
            change: change,
            block: anchor,
            insertHost: anchor.parentNode,
            insertBefore: it.after ? null : anchor,
            insertAfter: it.after ? anchor : null
          });
        } else {
          let contKey = typeof it.cont === "string" ? it.cont : "";
          let cont = containerBodyMap!.get(contKey) || containerBodyMap!.get("");
          if (!cont) return;
          change.after = true;
          resolvedItems.push({
            change: change,
            block: cont.block,
            insertHost: cont.host,
            insertBefore: null,
            insertAfter: null
          });
        }
        return;
      }

      let targetEl = locatorMap!.get(loc);
      if (!targetEl && loc.slice(-6) === "/@head") {
        targetEl = locatorMap!.get(loc.slice(0, -6));
      }
      if (!targetEl) {
        targetEl = mountTarget;
      }
      resolvedItems.push({
        change: change,
        block: targetEl
      });
    });
    if (resolvedItems.length) {
      if (global.wbPanelDiff && typeof global.wbPanelDiff.registerView === "function") {
        global.wbPanelDiff.registerView(sourceEl || null, mountTarget, resolvedItems);
      } else {
        (mountTarget as MountTargetWithDiff).__wsvPanelDiff = { source: sourceEl || null, items: resolvedItems };
      }
    }
  }

  let readyPromise = Promise.all(mermaidControllers.map(function (c) { return c.render(); })).then(function () {
    sync();
  });

  function onDocClick() {
    let closed = false;
    popovers.forEach(function (e) { if (!e.el.hidden && e.stateKey) { state[e.stateKey] = ""; closed = true; } });
    if (closed) sync();
  }
  function onDocKey(ev: KeyboardEvent) {
    if (ev.key !== "Escape") return;
    let closed = false;
    popovers.forEach(function (e) { if (!e.el.hidden && e.stateKey) { state[e.stateKey] = ""; closed = true; } });
    if (closed) { ev.preventDefault(); sync(); }
  }
  doc.addEventListener("click", onDocClick);
  doc.addEventListener("keydown", onDocKey);

  let instance: ViewInstance = {
    el: viewEl,
    state: state,
    continuity,
    diagrams: mermaidControllers,
    charts: chartControllers,
    ready: readyPromise,
    sync: sync,
    rerenderMermaid: function () { return Promise.all(mermaidControllers.map(function (c) { return c.render(); })).then(sync); },
    destroy: function () {
      continuity.destroy();
      termController.closeTermPopover();
      termController.clearTermTimers();
      doc.removeEventListener("click", onDocClick);
      doc.removeEventListener("keydown", onDocKey);
      cleanups.forEach(function (fn) { try { fn(); } catch (e) { /* noop */ } });
      let i = activeViews.indexOf(instance);
      if (i !== -1) activeViews.splice(i, 1);
    }
  };
  activeViews.push(instance);
  return instance;
}


export function refreshTheme(): Promise<void[]> {
  return Promise.all(activeViews.map(function (v) {
    v.charts.forEach(function (c) { c.refreshTheme(); });
    return v.rerenderMermaid();
  }));
}

export async function focusDiagram(snapshot: ViewFocusSnapshot | null, docArg?: Document): Promise<boolean> {
  if (!snapshot || !Number.isInteger(snapshot.diagramIndex) || snapshot.diagramIndex < 0) return false;
  let shell: Element | undefined;
  let view: ViewInstance | undefined;
  let origShellParent: Node | null = null, origShellNext: Node | null = null;
  let origViewParent: Node | null = null, origViewNext: Node | null = null;
  let rootEl: HTMLElement | undefined;
  try {
    const doc = docArg || document;
    rootEl = doc.documentElement;
    shell = doc.querySelectorAll(".wsv-canvas-shell")[snapshot.diagramIndex];
    view = activeViews.find(function (v) { return v.diagrams.some(function (c) { return c.el === shell; }); });
    if (!view || !shell) return false;
    const controller = view.diagrams.find(function (c) { return c.el === shell; });
    if (!controller) return false;
    origShellParent = shell.parentNode; origShellNext = shell.nextSibling;
    origViewParent = view.el.parentNode; origViewNext = view.el.nextSibling;
    // Reparent within this document to preserve live listeners and bindings.
    view.el.appendChild(shell);
    shell.classList.add("wsv-focused-diagram");
    view.el.classList.add("wsv-focus-root");
    doc.body.appendChild(view.el);
    rootEl.classList.add("wsv-focused");
    if (snapshot.state && typeof snapshot.state === "object" && !Array.isArray(snapshot.state)) {
      for (const key of Object.keys(snapshot.state)) view.state[key] = snapshot.state[key]!;
      view.sync();
    }
    await view.ready;
    await controller.focus(snapshot);
    view.sync();
    return true;
  } catch {
    rootEl?.classList.remove("wsv-focused");
    view?.el.classList.remove("wsv-focus-root");
    shell?.classList.remove("wsv-focused-diagram");
    if (shell && origShellParent) {
      origShellParent.insertBefore(shell, origShellNext?.parentNode === origShellParent ? origShellNext : null);
    }
    if (view && origViewParent) {
      origViewParent.insertBefore(view.el, origViewNext?.parentNode === origViewParent ? origViewNext : null);
    }
    return false;
  }
}
