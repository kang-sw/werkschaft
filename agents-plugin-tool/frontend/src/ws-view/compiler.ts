import { assignSourceLocators, evalExpr, extractPrimaryKey, parseStateSpec, preprocessDsl } from "./dsl.ts";
import { DANGEROUS_TAGS, SAFE_TAGS, SVG_SAFE_ATTRS, SVG_SAFE_TAGS, safeClasses, safeURL, validAct, validChip } from "./sanitize.ts";
import { enhanceCodeBlocks } from "./code-blocks.ts";
import { nextViewNumber } from "./feedback.ts";
import { createTermController } from "./terms.ts";
import { createContinuity } from "./continuity.ts";
import { bindInteractiveAttrs, compileChildren, compileEditorialChildren, compileHtmlFragment, positionPopover } from "./compiler-helpers.ts";
import { compileTagElement } from "./compiler-tags.ts";
import type { CompiledNode, CompilerRuntime, TabGroupMeta } from "./compiler-helpers.ts";
import type { ChartController, DiagramController, DiffPayload, LocatorEntry, PopoverEntry, ResolvedDiffItem, ViewFocusSnapshot, ViewInstance, WsViewGlobal } from "./types.ts";

export interface MountTargetWithDiff extends HTMLElement {
  __wsvPanelDiff?: { source: Element | null; items: ResolvedDiffItem[] };
}

const activeViews: ViewInstance[] = [];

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

  const tabGroupMeta = new WeakMap<HTMLElement, TabGroupMeta>();
  let state = parseStateSpec(srcRoot.getAttribute("state"));
  const continuity = createContinuity(srcRoot, state, sync);
  let watchers: Array<() => void> = [];
  let popovers: PopoverEntry[] = [];
  let mermaidControllers: DiagramController[] = [];
  let chartControllers: ChartController[] = [];
  let stepStack: Array<{ count: number }> = [];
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

  const rt: CompilerRuntime = {
    doc,
    global,
    mountTarget,
    viewEl,
    viewSeq,
    prep,
    state,
    continuity,
    termController,
    tabGroupMeta,
    watchers,
    popovers,
    mermaidControllers,
    chartControllers,
    stepStack,
    cleanups,
    hasDiff,
    nodeToLoc,
    locatorMap,
    containerBodyMap,
    diffDelContainers,
    tabGroupSeq: 0,
    svgContextDepth: 0,
    hasTerms: false,
    recordLocator,
    hydrateViewMath,
    sync,
    compileElement,
    compileChildren: (srcParent, destParent, mode) => compileChildren(rt, srcParent, destParent, mode),
    compileEditorialChildren: (srcParent, destParent, useProseBox) => compileEditorialChildren(rt, srcParent, destParent, useProseBox),
    compileHtmlFragment: (htmlStr, destEl) => compileHtmlFragment(rt, htmlStr, destEl),
    bindInteractiveAttrs: (srcEl, outEl) => bindInteractiveAttrs(rt, srcEl, outEl),
    positionPopover: (entry) => positionPopover(rt, entry)
  };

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
      let pBody = doc.createElement("div"); pBody.className = "wsv-popover-body"; rt.compileChildren(el, pBody, "prose"); pop.appendChild(pBody);
      pop.addEventListener("click", function (ev) { ev.stopPropagation(); });
      let entry = { el: pop, expr: popExpr, stateKey: popKey, anchorEl: prevSibling as Element | null, align: el.getAttribute("align") || "left" };
      popovers.push(entry); viewEl.appendChild(pop);
      watchers.push(function () {
        if (evalExpr(popExpr, state)) {
          pop.hidden = false; rt.positionPopover(entry);
          global.requestAnimationFrame(function () { rt.positionPopover(entry); pop.setAttribute("data-ws-open", "true"); });
        } else { pop.setAttribute("data-ws-open", "false"); pop.hidden = true; }
      });
      pop.__wsvPortaled = true;
      return pop;
    }

    const tagged = compileTagElement(rt, tag, el);
    if (tagged !== undefined) return tagged;

    if (DANGEROUS_TAGS.has(tag)) return null;
    let chip = validChip(el);
    let inChip = chip || validChip(el.closest(".wbref"));
    let act = validAct(el, actToken);
    let inAct = act || Boolean(el.closest && validAct(el.closest(".wsact"), actToken));
    let svgAllowed = inChip || inAct || rt.svgContextDepth > 0;
    let svgTag = SVG_SAFE_TAGS.has(tag);
    let mathMode = el.getAttribute("data-ws-math");
    let isMathEl = (tag === "span" || tag === "div") && el.classList && el.classList.contains("ws-math") && (mathMode === "inline" || mathMode === "block");
    if (!SAFE_TAGS.has(tag) && !(svgTag && svgAllowed)) {
      let fragment = doc.createDocumentFragment();
      rt.compileChildren(el, fragment);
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
    rt.compileChildren(el, clone);
    rt.bindInteractiveAttrs(el, clone);
    return clone;
  }

  function sync() {
    watchers.forEach(function (fn) { fn(); });
    if (global.wbPanelDiff && global.wbPanelDiff.relayout) global.wbPanelDiff.relayout(mountTarget);
  }

  rt.compileChildren(srcRoot, viewEl);
  if (rt.hasTerms) termController.attachTermInteractions();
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
        // A removed block belongs beside the generated run, never inside it.
        const reference = anchor?.closest("p.wsv-prose-run") || anchor;
        if (anchor && reference?.parentNode) {
          resolvedItems.push({
            change: change,
            block: anchor,
            insertHost: reference.parentNode,
            insertBefore: it.after ? null : reference,
            insertAfter: it.after ? reference : null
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
