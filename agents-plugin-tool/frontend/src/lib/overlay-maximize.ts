import { inOverlayDraft } from "./overlay-mutations.ts";
import { getDocumentMutationHub } from "./document-mutation-hub.ts";
import type { Descriptor, Hooks, OverlayRouter } from "./overlay-protocol.ts";
type Request = (d: Descriptor, hooks?: Hooks) => ReturnType<OverlayRouter["request"]>;
/** Observe existing owners rather than copy live editors, frames or videos. */
export function installMaximizeAdapter(win: Window, request: Request) {
  if (win.parent === win) return;
  let handle: ReturnType<Request> | null = null;
  let owner: Element | null = null;
  let closing = false;
  const doc = win.document;
  const selector = ".bcard[data-max]:not([data-float]), section.topic[data-max], .entry-panel[data-max], .fpane[data-max], .gwin-back:not([hidden])";
  const owners = ".bcard, section.topic, .entry-panel, .fpane, .gwin-back";
  const childless = /^(BR|BUTTON|INPUT|TEXTAREA)$/;
  const sync = () => {
    const sheet = doc.querySelector<HTMLElement>(selector);
    if (sheet && !handle && !closing) {
      owner = sheet;
      handle = request({ kind: "frame-expand" }, {
        opened() { win.dispatchEvent(new Event("wsoverlayopened")); },
        closed() {
          handle = null;
          owner = null;
          if (!doc.querySelector(selector)) return;
          closing = true;
          doc.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", bubbles: true, cancelable: true }));
          closing = false;
        },
      });
    } else if (!sheet && handle) {
      const old = handle; handle = null; owner = null; old.close();
    } else if (sheet && handle) {
      owner = sheet;
    }
  };
  getDocumentMutationHub(win).subscribe({
    root: doc.body,
    options: { childList: true, subtree: true, attributes: true, attributeFilter: ["data-max", "data-float", "hidden"] },
    callback(records) {
      const relevant = records.some(record => {
        if (record.type === "attributes") {
          return record.target.nodeType === 1 && (record.target as Element).matches(owners);
        }
        if (record.type !== "childList") return false;
        // Track the active owner directly so board churn never scans subtrees
        // and removed wrappers (including SPANs) still reconcile a live handle.
        if (handle && owner) {
          for (const node of Array.from(record.removedNodes)) {
            if (node.nodeType !== 1) continue;
            const el = node as Element;
            if ((el === owner || (typeof el.contains === "function" && el.contains(owner))) && !inOverlayDraft(el)) return true;
          }
        }
        for (const node of Array.from(record.addedNodes)) {
          if (node.nodeType !== 1) continue;
          const el = node as Element;
          if (el.matches(selector) && !inOverlayDraft(el)) return true;
        }
        // Only direct-body wrappers are inspected as a cheap fallback for
        // nested owners; board-region child churn performs no subtree sweeps.
        if (record.target === doc.body) {
          for (const node of Array.from(record.addedNodes)) {
            if (node.nodeType !== 1) continue;
            const el = node as Element;
            if (childless.test(el.tagName) || inOverlayDraft(el)) continue;
            if (typeof el.querySelector === "function" && el.querySelector(selector)) return true;
          }
        }
        return false;
      });
      if (relevant) sync();
    },
  });
  sync();
}
