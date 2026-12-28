import type { DockAdapter, DockHost, GlobalDocking } from "./global-docking-contract.ts";
import { moveRoot } from "./global-docking-helpers.ts";
import type { Translator } from "../tasks/contract.ts";
import { createTasksDrawer, type TasksDrawer } from "../tasks/drawer.ts";

type PanelModule = typeof import("../tasks-panel.ts");
type TasksHandle = {
  root: HTMLElement;
  host: DockHost;
  panel?: ReturnType<PanelModule["createTasksPanel"]>;
  granted: boolean;
  stop?: () => void;
  closing?: DockHost;
};

declare global {
  interface Window {
    installTasksDocking?: typeof installTasksDocking;
  }
}

const local = { kind: "tasks", data: { host_id: "local" } } as const;

function attach(handle: TasksHandle, host: DockHost) {
  handle.host = host;
  moveRoot(host.body, handle.root);
  if (!handle.panel) return;
  const actions = host.mode === "drawer" ? (host as TasksDrawer).actions
    : host.body.parentElement!.querySelector<HTMLElement>(".bc-acts")!;
  moveRoot(actions, handle.panel.controls);
  handle.panel.setMode(host.mode);
}

export function installTasksDocking(cards: GlobalDocking, doc: Document, tr: Translator,
  load: (url: string) => Promise<PanelModule> = url => import(url)) {
  const url = doc.documentElement.getAttribute("data-tasks-panel-module");
  if (!url) return false;

  // Stop synchronously, even while the core queues the guarded removal
  // behind a pending Float write. A failed Float can restore the card.
  function close(handle: TasksHandle) {
    const host = handle.host;
    if (host.mode !== "drawer" || handle.closing) return;
    handle.closing = host;
    handle.stop?.();
    host.body.removeAttribute("open");
    void cards.removeGlobalPanel(local).then(removed => {
      handle.closing = undefined;
      if (removed || handle.host !== host || !host.body.isConnected) return;
      host.body.setAttribute("open", "");
      if (handle.granted) start(handle);
    });
  }

  function createPanel(module: PanelModule, handle: TasksHandle) {
    return module.createTasksPanel(doc, tr, () => {
      if (handle.host.mode === "global") void cards.floatGlobal(local);
      else void cards.dockGlobal(local);
    });
  }

  function start(handle: TasksHandle) {
    if (handle.closing === handle.host) return;
    const off = handle.host.mode === "drawer" ? (handle.host as TasksDrawer).listen(() => close(handle)) : undefined;
    let release: (() => void) | undefined;
    const stop = () => {
      handle.stop = undefined;
      off?.();
      release?.();
    };
    handle.stop = stop;
    if (handle.panel) {
      release = handle.panel.resume();
      return;
    }
    // The stable observation root can move or disappear while import is
    // pending. Only this exact visible interval may create or resume a panel.
    void load(url!).then(module => {
      if (handle.stop !== stop) return;
      const panel = createPanel(module, handle);
      handle.panel = panel;
      handle.root.replaceChildren(panel.root);
      attach(handle, handle.host);
      release = panel.resume();
    }).catch(() => {
      if (handle.stop !== stop) return;
      handle.panel?.dispose();
      handle.panel = undefined;
      handle.root.textContent = tr("js.tasks.panel.load_failed");
    });
  }

  function suspend(handle: TasksHandle) {
    handle.granted = false;
    handle.stop?.();
  }

  const adapter: DockAdapter<TasksHandle> = {
    icon: "zap",
    pickerLabel: tr("js.tasks.panel.title"),
    drawer: () => createTasksDrawer(doc, tr),
    mount(host) {
      const root = doc.createElement("div");
      root.className = "tasks-host";
      root.tabIndex = -1;
      root.setAttribute("aria-label", tr("js.tasks.panel.title"));
      root.textContent = tr("js.tasks.panel.loading");
      host.body.appendChild(root);
      return { root, host, granted: false };
    },
    focus({ root }) {
      if (!root.contains(doc.activeElement)) root.focus({ preventScroll: true });
    },
    detach(handle, source) {
      return handle.root.parentElement === source.body ? handle : false;
    },
    attach,
    shown(handle) { handle.granted = true; },
    resume(handle) {
      start(handle);
      return () => suspend(handle);
    },
    hidden: suspend,
    closing: handle => !handle.closing || handle.host === handle.closing,
    unmount(handle) {
      suspend(handle);
      handle.panel?.dispose();
      handle.root.remove();
    },
  };
  return cards.registerGlobalKind("tasks", adapter) && !!cards.registerGlobalTarget(local);
}
