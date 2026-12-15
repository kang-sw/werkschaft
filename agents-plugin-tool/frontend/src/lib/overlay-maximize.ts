import { inOverlayDraft, changedElements } from "./overlay-mutations.ts";
import { getDocumentMutationHub } from "./document-mutation-hub.ts";
import type { Descriptor, Hooks, OverlayRouter } from "./overlay-protocol.ts";
type Request = (d: Descriptor, hooks?: Hooks) => ReturnType<OverlayRouter["request"]>;
/** Observe existing owners rather than copy live editors, frames or videos. */
export function installMaximizeAdapter(win: Window, request: Request) {
  if (win.parent === win) return;
  let handle: ReturnType<Request> | null = null;
  let closing = false;
  const doc = win.document;
  const selector = ".bcard[data-max]:not([data-float]), section.topic[data-max], .entry-panel[data-max], .fpane[data-max], .gwin-back:not([hidden])";
  const owners = ".bcard, section.topic, .entry-panel, .fpane, .gwin-back";
  const sync = () => {
    const sheet = doc.querySelector<HTMLElement>(selector);
    if (sheet && !handle && !closing) {
      handle = request({ kind: "frame-expand" }, {
        opened() { win.dispatchEvent(new Event("wsoverlayopened")); },
        closed() {
          handle = null;
          if (!doc.querySelector(".bcard[data-max]:not([data-float]), section.topic[data-max], .entry-panel[data-max], .fpane[data-max], .gwin-back:not([hidden])")) return;
          closing = true;
          doc.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", bubbles: true, cancelable: true }));
          closing = false;
        },
      });
    } else if (!sheet && handle) {
      const old = handle; handle = null; old.close();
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
        if (record.type !== "childList" || inOverlayDraft(record.target)) return false;
        // A detached owner may already have lost data-max in this batch.
        // Removed wrappers (including SPANs) must still reconcile a live handle.
        if (handle && Array.from(record.removedNodes).some(node =>
          node.nodeType === 1 && !inOverlayDraft(node) &&
          ((node as Element).matches(owners) || !!(node as Element).querySelector(owners)))) return true;
        return changedElements(record).some(el => !inOverlayDraft(el) &&
          (el.matches(selector) || (!/^(SPAN|BR|BUTTON|INPUT|TEXTAREA)$/.test(el.tagName) && !!el.querySelector(selector))));
      });
      if (relevant) sync();
    },
  });
  sync();
}
