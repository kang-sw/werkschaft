import assert from "node:assert/strict";
import { test, type TestContext } from "node:test";
import { createGlobalDocking, type GlobalDockingBridge } from "../global-docking.ts";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";
import { installTasksDocking } from "./tasks-docking.ts";

const tasks = { kind: "tasks", data: { host_id: "local" } } as const;
const saved = { ...tasks, id: "local-tasks" };
const url = "/s/tasks-panel-example.mjs";
type Module = typeof import("../tasks-panel.ts");
type Snapshot = Parameters<GlobalDockingBridge["apply"]>[0];

class ElementStub extends TestElement {
  remove() { this.parentNode?.removeChild(this); }
  replaceChildren(...children: TestElement[]) {
    this.textContent = "";
    for (const child of children) this.appendChild(child);
  }
  focus() { (this.ownerDocument as Page).activeElement = this; }
}

class Page extends TestDocument {
  documentElement = this.body;
  activeElement: TestElement | null = null;
  opened: string[] = [];
  storage = new Map<string, string>();
  observers = 0;
  defaultView = {
    localStorage: { getItem: (key: string) => this.storage.get(key), setItem: (key: string, value: string) => this.storage.set(key, value) },
    ResizeObserver: class {
      page!: Page;
      observe(node: TestElement) { this.page = node.ownerDocument as Page; this.page.observers++; }
      disconnect() { this.page.observers--; }
    },
  };
  override createElement(tag: string) { return new ElementStub(tag, this); }
  override addEventListener(type: string, listener: Parameters<TestDocument["addEventListener"]>[1], opts?: AddEventListenerOptions) {
    super.addEventListener(type, listener);
    opts?.signal?.addEventListener("abort", () => this.removeEventListener(type, listener));
  }
  dispatchEvent(event: Event) { this.opened.push(event.type); this.emit(event.type); return true; }
}

function fixture(t: TestContext) {
  const doc = new Page();
  doc.documentElement.setAttribute("data-tasks-panel-module", url);
  const card = doc.body.appendChild(doc.createElement("section"));
  const actions = card.appendChild(doc.createElement("span"));
  actions.className = "bc-acts";
  const body = card.appendChild(doc.createElement("main"));
  const win = { document: doc.doc, WsGalLaunch: { register() {}, unregister() {} } } as unknown as Window;
  const state = { allowed: true, active: false, panels: [saved] as Snapshot["panels"], revision: 1 };
  const bridge: GlobalDockingBridge = {
    rev: () => state.revision, panels: () => state.panels, body: () => body.dom,
    allowed: () => state.allowed, active: () => state.active ? state.panels[0]?.id ?? null : null,
    writable: () => true, epoch: () => 0, ready: async () => true,
    placeholder: () => { body.textContent = "unavailable"; },
    show: () => state.active = true,
    dismiss: () => { state.panels = []; },
    read: async () => ({ rev: state.revision, panels: state.panels }),
    async post(change) {
      const panel = change.action === "add" ? { ...saved, id: change.id! } : undefined;
      return { rev: state.revision + 1, panels: panel ? [panel] : [], panel };
    },
    apply(snap) {
      state.revision = snap.rev;
      if (!snap.panels.length) state.active = false;
      state.panels = snap.panels;
      dock.reconcile();
    },
  };
  const dock = createGlobalDocking(win, bridge);
  const loads: Array<ReturnType<typeof deferred<Module>>> = [];
  const stats = { created: 0, active: 0, disposed: 0, modes: [] as string[] };
  const module: Module = {
    createTasksPanel() {
      stats.created++;
      const root = doc.createElement("div");
      root.className = "tasks-panel";
      const controls = doc.createElement("span");
      controls.className = "tasks-controls";
      return {
        root: root.dom as HTMLDivElement, controls: controls.dom as HTMLSpanElement,
        setMode(mode) { stats.modes.push(mode); },
        resume() {
          controls.hidden = false;
          stats.active++;
          return () => { controls.hidden = true; stats.active--; };
        },
        dispose() { stats.disposed++; controls.remove(); root.remove(); },
      };
    },
  };
  const install = () => installTasksDocking(dock, doc.doc, key => key, src => {
    assert.equal(src, url);
    const pending = deferred<Module>();
    loads.push(pending);
    return pending.promise;
  });
  t.after(() => {
    dock.dispose();
    assert.equal(stats.active, 0);
    assert.equal(stats.created, stats.disposed);
    assert.equal(doc.observers, 0);
    for (const listeners of doc.listeners.values()) assert.equal(listeners.size, 0);
    assert.equal(doc.querySelector(".tasks-drawer,.tasks-controls,.tasks-host"), null);
  });
  return { doc, dock, install, state, body, actions, loads, stats, module, bridge };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

test("only a current visible interval may finish a lazy Tasks import", async t => {
  const { doc, dock, state, install, loads, module, stats, body } = fixture(t);
  doc.documentElement.removeAttribute("data-tasks-panel-module");
  assert.equal(install(), false);
  doc.documentElement.setAttribute("data-tasks-panel-module", url);
  assert.ok(install());
  assert.equal(install(), false);
  assert.equal(loads.length, 0);
  state.active = true;
  dock.syncVisibility();
  const root = body.firstChild;
  assert.equal(loads.length, 1);
  state.allowed = false;
  dock.reconcile();
  loads[0]!.resolve(module);
  await loads[0]!.promise;
  assert.equal(stats.created, 0);
  assert.equal(body.firstChild, root);
  state.allowed = true;
  dock.reconcile();
  assert.ok(await dock.floatGlobal(tasks));
  loads[1]!.resolve(module);
  await loads[1]!.promise;
  assert.equal(stats.created, 0);
  assert.equal(loads.length, 3);
  dock.dispose();
  loads[2]!.resolve(module);
  await loads[2]!.promise;
  assert.equal(stats.created, 0);
});

test("Tasks retains the controller, body and controls through a refused Float, restriction and Dock", async t => {
  const { doc, dock, state, install, loads, module, stats, body, actions, bridge } = fixture(t);
  assert.ok(install());
  assert.ok(await dock.focusOrCreateGlobal(tasks));
  loads[0]!.resolve(module);
  await loads[0]!.promise;
  const panel = body.querySelector(".tasks-panel"), controls = actions.firstChild;
  assert.ok(panel && controls);
  assert.equal(stats.active, 1);
  const post = bridge.post;
  const pending = deferred<Snapshot>(), entered = deferred<void>();
  bridge.post = () => { entered.resolve(); return pending.promise; };
  const floating = dock.floatGlobal(tasks);
  await entered.promise;
  assert.equal(actions.firstChild, null);
  assert.equal(doc.querySelector(".tasks-drawer-actions")?.firstChild, controls);
  doc.emit("keydown", { key: "Escape" });
  assert.equal(stats.active, 0);
  assert.equal(doc.observers, 0);
  pending.resolve({ rev: 2, panels: [saved] });
  assert.equal(await floating, false);
  bridge.post = post;
  assert.ok(await dock.focusOrCreateGlobal(tasks));
  assert.equal(body.querySelector(".tasks-panel"), panel);
  assert.equal(actions.firstChild, controls);
  assert.equal(doc.querySelector(".tasks-drawer"), null);
  assert.ok(await dock.floatGlobal(tasks));
  const sheet = doc.querySelector(".tasks-drawer")!;
  assert.ok(sheet.contains(panel));
  assert.deepEqual(doc.opened.slice(-2), ["ws:drawer-open", "tk:drawer-open"]);
  sheet.querySelector(".tasks-resize-handle")!.emit("keydown", { key: "ArrowLeft" });
  assert.equal(sheet.style.width, "560px");
  assert.equal(doc.storage.get("ws.tasks.drawerWidth"), "560");
  state.allowed = false;
  dock.reconcile();
  assert.ok(sheet.hidden && controls.hidden);
  assert.equal(stats.active, 0);
  assert.equal(doc.observers, 0);
  state.allowed = true;
  dock.reconcile();
  assert.equal(stats.active, 1);
  assert.ok(await dock.dockGlobal(tasks));
  assert.equal(actions.firstChild, controls);
  assert.equal(body.querySelector(".tasks-panel"), panel);
  assert.equal(doc.observers, 0);
  assert.equal(stats.created, 1);
  assert.equal(stats.active, 1);
  assert.deepEqual(stats.modes, ["global", "drawer", "global", "drawer", "global"]);
  assert.equal(loads.length, 1);
});

for (const event of ["click", "ws:drawer-open", "tk:drawer-open"]) {
  test("Tasks immediately suspends and releases the drawer on outside " + event, async t => {
    const { doc, dock, install, loads, module, stats } = fixture(t);
    assert.ok(install());
    assert.ok(await dock.floatGlobal(tasks));
    loads[0]!.resolve(module);
    await loads[0]!.promise;
    assert.equal(stats.active, 1);
    doc.emit(event, { target: doc.body });
    assert.equal(stats.active, 0);
    assert.equal(doc.observers, 0);
    // Coalesces with the queued guarded removal.
    assert.ok(await dock.removeGlobalPanel(tasks));
    assert.equal(stats.disposed, 1);
    assert.equal(doc.querySelector(".tasks-drawer"), null);
  });
}
