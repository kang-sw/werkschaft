import type { StudioBridge } from "./bridge.ts";

/** Move the existing inspection root, preserving classic references/listeners.
 * Without the new shell (older hosts), inspection stays in the drawer. */
export function mountStudioInspectorPanel(S: StudioBridge, doc: Document = document) {
  const pane = doc.getElementById("studioInspectorPane");
  const toggle = doc.getElementById("btnInspectorToggle");
  const close = doc.getElementById("btnInspectorClose");
  const properties = doc.getElementById("studioInspectorProperties");
  const root = S.ui.inspBody;
  const home = root.parentNode, next = root.nextSibling;
  const setOpen = (open: boolean) => {
    if (!pane) return;
    pane.hidden = !open;
    pane.dataset.collapsed = String(!open);
    toggle?.setAttribute("aria-expanded", String(open));
  };
  const onToggle = () => setOpen(pane?.hidden !== false);
  const onClose = () => { setOpen(false); toggle?.focus(); };
  const onKey = (event: KeyboardEvent) => {
    if (event.code === "Escape" && !event.defaultPrevented && S.author?.getSelection?.().kind === "none") { event.preventDefault(); onClose(); }
  };
  if (pane && properties) properties.append(root);
  setOpen(false);
  toggle?.addEventListener("click", onToggle);
  close?.addEventListener("click", onClose);
  pane?.addEventListener("keydown", onKey);
  return {
    setOpen,
    sync() {
      if (properties) properties.hidden = S.state.drawerMode !== "timeline-v2" || S.getSelectedItem()?.kind !== "clip-v2";
    },
    dispose() {
      setOpen(false);
      toggle?.removeEventListener("click", onToggle);
      close?.removeEventListener("click", onClose);
      pane?.removeEventListener("keydown", onKey);
      if (home) home.insertBefore(root, next);
    },
  };
}
