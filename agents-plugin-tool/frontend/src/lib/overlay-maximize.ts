import type { Descriptor, Hooks, OverlayRouter } from "./overlay-protocol.ts";
type Request = (d: Descriptor, hooks?: Hooks) => ReturnType<OverlayRouter["request"]>;
/** Observe existing owners rather than copy live editors, frames or videos. */
export function installMaximizeAdapter(win: Window, request: Request) {
  if (win.parent === win) return;
  let handle: ReturnType<Request> | null = null;
  let closing = false;
  const doc = win.document;
  const sync = () => {
    const sheet = doc.querySelector<HTMLElement>(".bcard[data-max]:not([data-float]), section.topic[data-max], details.entry-panel[data-max], .fpane[data-max], .gwin-back:not([hidden])");
    if (sheet && !handle && !closing) {
      handle = request({ kind: "frame-expand" }, {
        opened() { win.dispatchEvent(new Event("wsoverlayopened")); },
        closed() {
          handle = null;
          if (!doc.querySelector(".bcard[data-max]:not([data-float]), section.topic[data-max], details.entry-panel[data-max], .fpane[data-max], .gwin-back:not([hidden])")) return;
          closing = true;
          doc.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", bubbles: true, cancelable: true }));
          closing = false;
        },
      });
    } else if (!sheet && handle) {
      const old = handle; handle = null; old.close();
    }
  };
  const observer = new MutationObserver(sync);
  observer.observe(doc.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["data-max", "data-float", "hidden"] });
  sync();
}
