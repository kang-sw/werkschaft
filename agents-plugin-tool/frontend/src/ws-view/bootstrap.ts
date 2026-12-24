import { bindContinuity } from "./continuity.ts";
import { createView, focusDiagram, refreshTheme } from "./compiler.ts";
import { nextViewNumber, renderErrorReporter } from "./feedback.ts";
import { evalExpr } from "./dsl.ts";
import { initSharedMermaid } from "./i18n-theme.ts";
import type { DiffPayload, ViewInstance, WsViewGlobal } from "./types.ts";

/** Synchronous classic-script initialization, kept callable for fixture tests. */
export function bootstrapClassicViews(globalObj: WsViewGlobal, doc: Document): ViewInstance[] {
  const instances: ViewInstance[] = [];
  initSharedMermaid(globalObj);
  const themeObserver = new MutationObserver(function (muts) {
    let themeChanged = false;
    for (let i = 0; i < muts.length; i++) {
      if (muts[i]!.attributeName === "data-theme") themeChanged = true;
    }
    if (themeChanged) void refreshTheme().catch(() => { /* Initial failures are reported per view. */ });
  });
  themeObserver.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-theme"] });

  doc.querySelectorAll('script[type="text/ws-view"][data-wsv-escape]').forEach(function (source) {
    const target = doc.createElement("div");
    target.className = "wsv-mount";
    source.parentNode!.insertBefore(target, source.nextSibling);
    const escape = source.getAttribute("data-wsv-escape")!;
    const diffAttr = source.getAttribute("data-wsv-diff");
    let diffPayload: DiffPayload | null = null;
    if (diffAttr) {
      try { diffPayload = JSON.parse(diffAttr) as DiffPayload; } catch { diffPayload = null; }
    }
    const view = nextViewNumber(doc);
    const onError = renderErrorReporter(doc, globalObj, view);
    try {
      const instance = createView((source.textContent || "").split(escape).join("<"), target, diffPayload, source, view);
      if (instance) {
        instances.push(instance);
        void instance.ready.catch(onError);
      } else onError("view has no root element");
      globalObj.wbPanelDiff?.rebind?.(source, target);
    } catch (e) {
      onError(e);
    }
  });
  if (globalObj.wbDocViews) bindContinuity(instances, globalObj.wbDocViews);
  globalObj.WsView = { mount: createView, refreshTheme, focusDiagram, evalExpr };
  // A parent that removes the iframe (router card collapse/update/eviction) unloads the document; tear
  // down document listeners, observers and per-view timers deterministically instead of relying on GC.
  // A persisted (bfcache) pagehide keeps the document alive, so it must keep its views.
  let released = false;
  const release = function (event: Event): void {
    if (released || (event as PageTransitionEvent).persisted) return;
    released = true;
    globalObj.removeEventListener("pagehide", release);
    themeObserver.disconnect();
    for (const instance of instances) {
      try { instance.destroy(); } catch { /* One failed view must not keep the others alive. */ }
    }
  };
  globalObj.addEventListener("pagehide", release);
  return instances;
}
