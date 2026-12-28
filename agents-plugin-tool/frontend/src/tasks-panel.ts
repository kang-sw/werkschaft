import { activityLeaseFor, type ActivityLeaseHandle } from "./lib/activity-lease.ts";
import type { ProcessTree, Snapshot, Translator } from "./tasks/contract.ts";
import { TaskHistory } from "./tasks/history.ts";
import { createPerformance } from "./tasks/performance.ts";
import { TaskPoller } from "./tasks/polling.ts";
import { createProcessTree } from "./tasks/process-tree.ts";

const icons = {
  pause: "M9 5v14m6-14v14",
  resume: "M6 4v16l13-8z",
  float: "M12 4H4v16h16v-8M13 11l8-8m-6 0h6v6",
  dock: "M3 4h18v16H3zM14 4v16",
};

function action(parent: HTMLElement, name: string) {
  const doc = parent.ownerDocument;
  const button = parent.appendChild(doc.createElement("button"));
  button.type = "button";
  button.className = name;
  const ns = "http://www.w3.org/2000/svg";
  const svg = button.appendChild(doc.createElementNS(ns, "svg"));
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = svg.appendChild(doc.createElementNS(ns, "path"));
  return {
    button,
    show(icon: keyof typeof icons, label: string) {
      path.setAttribute("d", icons[icon]);
      button.setAttribute("title", label);
      button.setAttribute("aria-label", label);
    },
  };
}

// Host-only samples omit the whole group. Keep only the last process pass,
// without retaining its host or history payload.
function processPass(snapshot: Snapshot): ProcessTree | undefined {
  const { processes, total_processes, truncated, attribution, process_status, process_ts } = snapshot;
  if (!processes || total_processes === undefined || truncated === undefined ||
      !attribution || !process_status || process_ts === undefined) return;
  return { processes, total_processes, truncated, attribution, process_status, process_ts };
}

/** The adapter moves both elements together and owns the surrounding shell. */
export function createTasksPanel(doc: Document, tr: Translator, transfer: () => void) {
  const win = doc.defaultView!;
  const root = doc.createElement("div");
  root.className = "tasks-panel";
  const charts = createPerformance(doc, tr);
  const processes = createProcessTree(doc, tr);
  root.appendChild(charts.root);
  const message = root.appendChild(doc.createElement("p"));
  message.className = "tasks-message";
  root.appendChild(processes.root);
  processes.root.hidden = true;

  const controls = doc.createElement("span");
  controls.className = "tasks-controls";
  controls.hidden = true;
  const status = controls.appendChild(doc.createElement("span"));
  status.className = "tasks-status";
  status.setAttribute("role", "status");
  const pause = action(controls, "tasks-pause");
  const move = action(controls, "tasks-transfer");
  function setMode(mode: "global" | "drawer"): void {
    if (mode === "global") move.show("float", tr("js.tasks.panel.float"));
    else move.show("dock", tr("js.tasks.panel.dock"));
  }
  setMode("global");

  const labels = {
    loading: tr("js.tasks.panel.loading"),
    live: tr("js.tasks.panel.live"),
    paused: tr("js.tasks.panel.paused"),
    stale: tr("js.tasks.panel.stale"),
    failed: tr("js.tasks.panel.failed"),
    denied: tr("js.tasks.panel.denied"),
    unsupported: tr("js.tasks.panel.unsupported"),
  };
  const history = new TaskHistory();
  let tree: ProcessTree | undefined;
  let state: keyof typeof labels = "loading";
  let paused = false;
  let disposed = false;
  let current: ActivityLeaseHandle | undefined;
  let stopViews: (() => void) | undefined;
  const terminal = () => state === "denied" || state === "unsupported";

  function renderStatus() {
    const visible = paused ? "paused" : state;
    if (status.dataset.state === visible) return;
    status.dataset.state = visible;
    status.title = status.textContent = labels[visible];
    pause.button.disabled = terminal();
    if (paused) pause.show("resume", tr("js.tasks.panel.resume"));
    else pause.show("pause", tr("js.tasks.panel.pause"));

    if (terminal()) {
      stopViews?.();
      charts.root.hidden = processes.root.hidden = true;
      message.hidden = false;
    }
    if (!message.hidden) {
      message.textContent = visible === "denied" ? tr("js.tasks.panel.denied_hint")
        : visible === "unsupported" ? tr("js.tasks.panel.unsupported_hint")
        : visible === "failed" ? tr("js.tasks.panel.failed_hint")
        : visible === "live" ? labels.loading : labels[visible];
    }
  }
  renderStatus();

  const poller = new TaskPoller({
    clock: () => win.performance.now(),
    fetch: (url, init) => win.fetch(url, init),
    onSample(snapshot) {
      history.append(snapshot);
      const pass = processPass(snapshot);
      if (pass) {
        tree = pass;
        processes.update(pass, snapshot.capabilities);
        if (processes.root.hidden) {
          processes.root.hidden = false;
          message.hidden = true;
        }
      }
      charts.update(snapshot, history, tree);
      state = "live";
      renderStatus();
    },
    onError(reason) {
      state = reason === "transient" ? (history.latestTs === null ? "failed" : "stale") : reason;
      renderStatus();
    },
  });

  function activate(lease: ActivityLeaseHandle) {
    controls.hidden = false;
    if (terminal()) return;

    const stopCharts = charts.resume(lease);
    const stopTree = processes.resume(lease);
    let stopPolling: (() => void) | undefined;
    function startPolling() {
      if (state === "live") state = "loading";
      stopPolling = poller.resume(lease);
    }
    if (!paused) startPolling();
    renderStatus();
    const off = lease.addListener(pause.button, "click", () => {
      paused = !paused;
      if (paused) stopPolling?.();
      else startPolling();
      renderStatus();
    });
    stopViews = () => {
      stopViews = undefined;
      stopPolling?.();
      stopCharts();
      stopTree();
      off();
    };
  }

  function resume(): () => void {
    if (disposed) return () => {};
    current?.release();
    const registry = activityLeaseFor(win);
    if (!registry) throw new Error("tasks-panel: missing activity lease registry");
    const handle = registry.register({
      owner: "tasks-panel",
      releaseCondition: "hidden, transferred or unmounted",
      active: true,
      onActive: ({ lease }) => activate(lease),
      onSuspend() {
        controls.hidden = true;
        stopViews?.();
      },
    });
    handle.addListener(move.button, "click", () => transfer());
    current = handle;
    return () => handle.release();
  }

  function dispose(): void {
    if (disposed) return;
    disposed = true;
    current?.release();
    current = undefined;
    controls.remove();
    root.remove();
  }

  return { root, controls, setMode, resume, dispose };
}
