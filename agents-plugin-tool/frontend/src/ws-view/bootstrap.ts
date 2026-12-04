import { createView, focusDiagram, refreshTheme } from "./compiler.ts";
import { evalExpr } from "./dsl.ts";
import { initSharedMermaid } from "./i18n-theme.ts";
import type { DiffPayload, WsViewGlobal } from "./types.ts";

/** Synchronous classic-script initialization, kept callable for fixture tests. */
export function bootstrapClassicViews(globalObj: WsViewGlobal, doc: Document): void {
  initSharedMermaid(globalObj);
  new MutationObserver(function (muts) {
    let themeChanged = false;
    for (let i = 0; i < muts.length; i++) {
      if (muts[i]!.attributeName === "data-theme") themeChanged = true;
    }
    if (themeChanged) void refreshTheme();
  }).observe(doc.documentElement, { attributes: true, attributeFilter: ["data-theme"] });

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
    createView((source.textContent || "").split(escape).join("<"), target, diffPayload, source);
    if (globalObj.wbPanelDiff && globalObj.wbPanelDiff.rebind) globalObj.wbPanelDiff.rebind(source, target);
  });
  globalObj.WsView = { mount: createView, refreshTheme, focusDiagram, evalExpr };
}
