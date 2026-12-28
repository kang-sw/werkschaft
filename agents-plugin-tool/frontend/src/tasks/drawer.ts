import type { DockHost } from "../lib/global-docking-contract.ts";
import type { Translator } from "./contract.ts";

const widthKey = "ws.tasks.drawerWidth";
const defaultWidth = 540;
const minWidth = 320;
const maxWidth = 1200;

export type TasksDrawer = Extract<DockHost, { mode: "drawer" }> & {
  actions: HTMLElement;
  listen(close: () => void): () => void;
};

// The whole sheet is the host body, so the core also conceals the header
// during a restricted session. Each float gets its own disposable sheet.
export function createTasksDrawer(doc: Document, tr: Translator): TasksDrawer {
  const sheet = doc.createElement("section");
  sheet.id = "tasksdrawer";
  sheet.className = "tasks-drawer";
  sheet.setAttribute("open", "");
  const header = sheet.appendChild(doc.createElement("header"));
  const title = header.appendChild(doc.createElement("strong"));
  title.textContent = tr("js.tasks.panel.title");
  sheet.setAttribute("aria-label", title.textContent);
  const actions = header.appendChild(doc.createElement("span"));
  actions.className = "tasks-drawer-actions";
  const exit = header.appendChild(doc.createElement("button"));
  exit.type = "button";
  exit.className = "tasks-drawer-close";
  exit.textContent = "×";
  exit.title = tr("js.tasks.panel.close");
  exit.setAttribute("aria-label", exit.title);
  const grip = sheet.appendChild(doc.createElement("div"));
  grip.className = "tasks-resize-handle";
  grip.tabIndex = 0;
  grip.setAttribute("role", "separator");
  grip.setAttribute("aria-orientation", "vertical");
  grip.setAttribute("aria-label", tr("js.tasks.panel.resize"));
  grip.setAttribute("aria-valuemin", String(minWidth));
  grip.setAttribute("aria-valuemax", String(maxWidth));

  let preferred = defaultWidth;
  try {
    const saved = Number(doc.defaultView!.localStorage.getItem(widthKey));
    if (Number.isFinite(saved) && saved > 0) preferred = saved;
  } catch { /* Storage can be disabled. */ }
  let width = defaultWidth;
  function apply(next: number, save = false) {
    width = Math.round(Math.max(minWidth, Math.min(maxWidth, next)));
    sheet.style.width = width + "px";
    grip.setAttribute("aria-valuenow", String(width));
    if (!save) return;
    preferred = width;
    try { doc.defaultView!.localStorage.setItem(widthKey, String(width)); } catch { /* Keep in memory. */ }
  }
  apply(preferred);
  doc.body.appendChild(sheet);

  function listen(close: () => void) {
    const events = new AbortController();
    const { signal } = events;
    const fit = new doc.defaultView!.ResizeObserver(entries => {
      if (!signal.aborted && entries[0]) width = entries[0].contentRect.width;
    });
    fit.observe(sheet);
    let drag: { id: number; x: number; width: number } | undefined;
    grip.addEventListener("pointerdown", e => {
      if (e.button !== 0 || drag) return;
      drag = { id: e.pointerId, x: e.clientX, width };
      grip.setPointerCapture(e.pointerId);
      e.preventDefault();
    }, { signal });
    grip.addEventListener("pointermove", e => {
      if (drag?.id === e.pointerId) apply(drag.width + drag.x - e.clientX);
    }, { signal });
    grip.addEventListener("pointerup", e => {
      if (drag?.id !== e.pointerId) return;
      apply(drag.width + drag.x - e.clientX, true);
      drag = undefined;
    }, { signal });
    grip.addEventListener("lostpointercapture", () => {
      if (drag) apply(preferred);
      drag = undefined;
    }, { signal });
    grip.addEventListener("dblclick", () => apply(defaultWidth, true), { signal });
    grip.addEventListener("keydown", e => {
      if (e.key === "Home") apply(defaultWidth, true);
      else if (e.key === "ArrowLeft" || e.key === "ArrowRight") apply(width + (e.key === "ArrowLeft" ? 20 : -20), true);
      else return;
      e.preventDefault();
    }, { signal });
    exit.addEventListener("click", close, { signal });
    doc.addEventListener("keydown", e => {
      if (e.key !== "Escape" || e.isComposing || e.defaultPrevented || doc.querySelector("dialog[open]")) return;
      e.preventDefault();
      close();
    }, { signal });
    doc.addEventListener("click", e => {
      const target = e.target as Element | null;
      if (!target || sheet.contains(target) || target.closest("[data-launch],.gal-plus,.gal-dot.empty,dialog")) return;
      close();
    }, { capture: true, signal });
    for (const name of ["ws:drawer-open", "tk:drawer-open"]) {
      doc.dispatchEvent(new CustomEvent(name, { detail: { tasks: true } }));
      doc.addEventListener(name, close, { signal });
    }
    return () => {
      events.abort();
      fit.disconnect();
      if (drag) apply(preferred);
    };
  }
  return { mode: "drawer", body: sheet, actions, listen, release: () => sheet.remove() };
}
