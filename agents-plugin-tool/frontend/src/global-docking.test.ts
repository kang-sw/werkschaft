import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test, type TestContext } from "node:test";
import { createContext, runInContext } from "node:vm";
import { buildSync } from "esbuild";
import { waitUntil } from "../../internal/wstestutil/js/testwait.mjs";
import type { GlobalDockingBridge } from "./global-docking.ts";
import type { DockAdapter, DockSpec } from "./lib/global-docking-contract.ts";
import { activityLeaseFor } from "./lib/activity-lease.ts";
import { residencyLedgerFor } from "./lib/residency-ledger.ts";
import { TestDocument, TestElement } from "./ws-view/test-dom.ts";

type Mutation = Parameters<GlobalDockingBridge["post"]>[0];
type Snapshot = Parameters<GlobalDockingBridge["apply"]>[0];
type Panel = Snapshot["panels"][number];
type Picker = NonNullable<Window["WsGalLaunch"]>;
type Entry = Parameters<Picker["register"]>[0];

const scripts = ["activity-lease", "residency-ledger"].map(name =>
  readFileSync(new URL("../../internal/wswhiteboard/assets/" + name + ".js", import.meta.url), "utf8")).join("\n");
const dockingBundle = buildSync({
  absWorkingDir: import.meta.dirname, entryPoints: ["global-docking.ts"],
  bundle: true, write: false, format: "iife",
}).outputFiles[0]!.text;

const chat = { kind: "ext-chat", data: { drawer_id: "service/1" }, title: "Chat" } as const;
const mail = { kind: "ext-mail", data: { drawer_id: "service/1" }, title: "Mail" } as const;
const tracker = (store_id: string): DockSpec => ({ kind: "tracker", data: { store_id } });
const extra = { filters: { labels: ["one", "two"], unread: true }, cursor: null };

class Page extends TestDocument {
  documentElement = this.body;
  activeElement: TestElement | null = null;
  visibility(hidden: boolean) {
    this.hidden = hidden;
    this.emit("visibilitychange");
  }
}

class Editor extends TestElement {
  value = "";
  scrollTop = 0;
  selectionStart = 0;
  selectionEnd = 0;
  selectionDirection = "none";
  setSelectionRange(start: number, end: number, direction = "none") {
    this.selectionStart = start;
    this.selectionEnd = end;
    this.selectionDirection = direction;
    this.emit("select");
  }
  focus() {
    const doc = this.ownerDocument as Page;
    if (doc.activeElement === this) return;
    doc.activeElement?.emit("focusout", { relatedTarget: this });
    doc.activeElement = this;
    this.emit("focusin");
  }
}

class Body extends TestElement {
  inert = false;
  replaceChildren() {
    for (const node of [...this.children]) this.removeChild(node);
  }
  override removeChild(child: TestElement) {
    // Simulate a non-state-preserving append. Core has to restore focus and selection.
    const doc = this.ownerDocument as Page;
    if (child instanceof Editor && doc.activeElement === child) {
      doc.activeElement = null;
      child.emit("focusout");
      child.setSelectionRange(0, 0);
    }
    return super.removeChild(child);
  }
}

function listenerCount(node: TestElement) {
  return [...node.listeners.values()].reduce((n, listeners) => n + listeners.size, 0);
}

function renderer(doc: Page) {
  const mounts: View[] = [];
  const drawers = new Set<Body>();
  const jobs = new Set<() => void>();
  const subscribers = new Set<View>();
  const flags = { cancel: false, failAttach: false, close: true };
  const selections: string[] = [];
  const calls = { detach: 0, attach: 0, closing: 0, released: 0 };

  function view(target: DockSpec) {
    const input = new Editor("textarea", doc);
    return {
      input, root: input.dom, store: target.kind === "tracker" ? target.data.store_id : "",
      states: new Map<string, { value: string; scrollTop: number }>(),
      shown: 0, hidden: 0, resumed: 0, stopped: 0, disposed: 0, focused: 0,
      urgent: 0, rendered: 0, geometry: 0, subview: "list",
    };
  }
  type View = ReturnType<typeof view>;
  const adapter: DockAdapter<View> = {
    drawer() {
      const body = new Body("aside", doc);
      body.style.display = "grid";
      doc.body.appendChild(body);
      drawers.add(body);
      return {
        mode: "drawer", body: body.dom,
        release() {
          calls.released++;
          drawers.delete(body);
          body.parentNode?.removeChild(body);
        },
      };
    },
    mount(host, target) {
      const v = view(target);
      mounts.push(v);
      subscribers.add(v);
      host.body.appendChild(v.root);
      return v;
    },
    focus(v) { v.focused++; v.input.focus(); },
    detach(v) { calls.detach++; return flags.cancel ? false : v; },
    attach(v, host) {
      calls.attach++;
      host.body.appendChild(v.root);
      if (flags.failAttach) {
        flags.failAttach = false;
        throw new Error("failed after moving root");
      }
    },
    selectStore(v, id) {
      selections.push(id);
      v.states.set(v.store, { value: v.input.value, scrollTop: v.input.scrollTop });
      v.store = id;
      Object.assign(v.input, v.states.get(id) ?? { value: "", scrollTop: 0 });
    },
    shown(v) { v.shown++; v.rendered = v.urgent; },
    hidden(v) { v.hidden++; },
    resume(v) {
      v.resumed++;
      const job = () => { v.geometry++; v.rendered = v.urgent; };
      jobs.add(job);
      return () => { v.stopped++; jobs.delete(job); };
    },
    async closing() { calls.closing++; return flags.close; },
    unmount(v) {
      v.disposed++;
      subscribers.delete(v);
      v.input.parentNode?.removeChild(v.input);
    },
  };
  function holdClose() {
    let resolve!: (ok: boolean) => void;
    const decision = new Promise<boolean>(done => { resolve = done; });
    const entered = new Promise<void>(start => {
      adapter.closing = () => { calls.closing++; start(); return decision; };
    });
    return { entered, resolve };
  }
  function pulse() {
    for (const v of subscribers) v.urgent++;
    for (const job of jobs) job();
  }
  return { adapter, mounts, drawers, flags, calls, selections, jobs, subscribers, pulse, holdClose };
}

// The server can commit and broadcast a snapshot while its POST reply is in flight.
function server(initial: Panel[]) {
  let panels = structuredClone(initial), rev = 0;
  const writes: Mutation[] = [];
  function publish(next: Panel[]): Snapshot {
    panels = structuredClone(next);
    return { rev: ++rev, panels: structuredClone(panels) };
  }
  function commit(payload: Mutation): Snapshot {
    let panel: Panel | undefined;
    if (payload.action === "add") {
      const { action, id = "gp-" + rev, ...fields } = payload;
      assert.match(id, /^[a-zA-Z0-9_-]{1,64}$/);
      assert.ok(!panels.some(p => p.id === id));
      panel = { id, ...fields };
      panels.push(panel);
    } else {
      const index = panels.findIndex(p => p.id === payload.id);
      assert.notEqual(index, -1);
      if (payload.action === "remove") panels.splice(index, 1);
      else {
        panel = { ...panels[index]!, data: payload.data };
        panels[index] = panel;
      }
    }
    return { ...publish(panels), panel: structuredClone(panel), ok: true, writable: true };
  }

  let nextPost: ((payload: Mutation) => Promise<Snapshot>) | undefined;
  function hold() {
    assert.equal(nextPost, undefined);
    let resolve!: (s: Snapshot) => void, reject!: (e: Error) => void;
    const response = new Promise<Snapshot>((ok, fail) => { resolve = ok; reject = fail; });
    const entered = new Promise<Mutation>(start => {
      nextPost = payload => { start(payload); return response; };
    });
    return { entered, resolve, fail: (status?: number) => reject(Object.assign(new Error("POST failed"), { status })) };
  }
  async function post(input: Mutation) {
    const payload: Mutation = JSON.parse(JSON.stringify(input));
    writes.push(payload);
    const blocked = nextPost;
    nextPost = undefined;
    return blocked ? blocked(payload) : commit(payload);
  }
  async function read(): Promise<Snapshot> {
    return { rev, panels: structuredClone(panels) };
  }
  return { hold, post, read, writes, publish, commit, persisted: () => structuredClone(panels) };
}

function fixture(t: TestContext, initial: Panel[] = [], trackerAdapter: "stub" | "production" = "stub") {
  const doc = new Page();
  const entries = new Map<string, Entry>();
  const errors: unknown[][] = [];
  const observers = new Set<Observer>();
  class Observer {
    callback: IntersectionObserverCallback;
    target!: Element;
    constructor(callback: IntersectionObserverCallback) { this.callback = callback; }
    observe(root: Element) { this.target = root; observers.add(this); }
    disconnect() { observers.delete(this); }
    // Deliberately allow delivery after disconnect to exercise stale callbacks.
    emit(isIntersecting: boolean) {
      this.callback([{ target: this.target, isIntersecting } as IntersectionObserverEntry],
        this as unknown as IntersectionObserver);
    }
  }
  type Change = { target: TestElement; addedNodes?: TestElement[]; removedNodes?: TestElement[] };
  const mutations = new Map<Node, (...changes: Change[]) => void>();
  class Changes {
    callback: MutationCallback;
    root!: Node;
    constructor(callback: MutationCallback) { this.callback = callback; }
    observe(root: Node, options: MutationObserverInit) {
      if (!options.childList || !options.subtree) return;
      this.root = root;
      mutations.set(root, (...changes) => {
        const records = changes.map(change => ({ type: "childList", addedNodes: [], removedNodes: [], ...change }));
        this.callback(records as unknown as MutationRecord[], this as unknown as MutationObserver);
      });
    }
    disconnect() { mutations.delete(this.root); }
  }
  const picker: Picker = {
    register(entry) { entries.set(entry.id, entry); },
    unregister(id) { entries.delete(id); },
  };
  const log = { error(...args: unknown[]) { errors.push(args); } };
  const win = {
    document: doc.doc, IntersectionObserver: Observer, MutationObserver: Changes, WsGalLaunch: picker, crypto,
    console: log,
  } as unknown as Window;
  (win as unknown as { window: Window }).window = win;
  const context = createContext(win as unknown as Record<string, unknown>);
  runInContext(dockingBundle, context);
  const api = server(initial);
  const ui = renderer(doc);
  const state = {
    history: false, remote: false, writable: true, epoch: 1,
    active: null as string | null, reveals: [] as string[], rev: -1, panels: [] as Panel[],
  };
  const menus: string[] = [];
  const shells = new Map<string, Body>();
  const shell = (id: string) => shells.get(id)!;
  function deliver(snap: Snapshot) {
    if (snap.rev < state.rev) return;
    if (dock.intercept(snap)) {
      if (snap.writable === false) state.writable = false;
      return;
    }
    state.rev = snap.rev;
    state.panels = structuredClone([...snap.panels, ...dock.retain(snap.panels)]);
    state.writable = snap.writable ?? state.writable;
    for (const [id, body] of shells) {
      if (state.panels.some(p => p.id === id)) continue;
      doc.body.removeChild(body);
      shells.delete(id);
      if (state.active === id) state.active = null;
    }
    for (const { id } of state.panels) {
      if (shells.has(id)) continue;
      const body = new Body("section", doc);
      shells.set(id, body);
      doc.body.appendChild(body);
    }
    dock.reconcile();
  }
  const bridge: GlobalDockingBridge = {
    rev: () => state.rev, panels: () => state.panels, body: id => shell(id)?.dom ?? null,
    placeholder(id) {
      const body = shell(id);
      body.replaceChildren();
      body.appendChild(doc.createElement("unavailable"));
    },
    apply: deliver, post: api.post, read: () => api.read(), ready: async () => true,
    dismiss(id) {
      state.panels = state.panels.filter(p => p.id !== id);
      doc.body.removeChild(shell(id));
      shells.delete(id);
      if (state.active === id) state.active = null;
      dock.reconcile();
    },
    allowed: () => !state.history && !state.remote,
    writable: () => state.writable, active: () => state.active, epoch: () => state.epoch,
    show(id) {
      if (!shells.has(id)) return false;
      state.active = id;
      state.reveals.push(id);
      return true;
    },
    menuChanged(id, moved) { menus.push(id + (moved ? " moved" : "")); },
  };
  const dock = win.createGlobalDocking!(win, bridge);
  for (const kind of ["tracker", "ext-chat", "ext-mail"] as const) {
    if (kind === "tracker" && trackerAdapter === "production") continue;
    assert.ok(dock.registerGlobalKind(kind, ui.adapter));
  }
  // Production loads the docking controller before the document-level residency
  // and activity registries install, then delivers the initial snapshot.
  runInContext(scripts, context);
  const activity = activityLeaseFor(win)!;
  const ledger = residencyLedgerFor(win)!;
  const baseline = listenerCount(doc);
  deliver({ rev: 0, panels: initial });

  function register(spec: DockSpec) {
    const release = dock.registerGlobalTarget(spec);
    assert.ok(release);
    return release;
  }
  function observer(index = 0) {
    const found = [...observers].find(o => o.target === ui.mounts[index]!.root);
    assert.ok(found, "missing active observer");
    return found;
  }
  function activate(id: string | null) {
    state.active = id;
    dock.syncVisibility();
  }
  function drained() {
    assert.equal(ui.drawers.size, 0);
    assert.equal(ui.jobs.size, 0);
    assert.equal(ui.subscribers.size, 0);
    assert.equal(observers.size, 0);
    assert.equal(listenerCount(doc), baseline);
    assert.equal(activity.snapshot().totals.leases, 0);
    assert.equal(mutations.size, 0);
    const { connectedNodes, protectedResidency } = ledger.snapshot();
    assert.equal(connectedNodes.total, 0);
    assert.equal(protectedResidency.nodes, 0);
    assert.equal(protectedResidency.leaseCount, 0);
    for (const v of ui.mounts) {
      assert.equal(v.disposed, 1);
      assert.equal(v.input.parentNode, null);
      assert.equal(listenerCount(v.input), 0);
      assert.equal(v.shown, v.hidden);
      assert.equal(v.resumed, v.shown);
      assert.equal(v.stopped, v.resumed);
    }
    assert.deepEqual(errors, []);
  }
  t.after(() => {
    dock.dispose();
    assert.equal(entries.size, 0);
    drained();
  });
  return { doc, entries, errors, observers, mutations, activity, ledger, api, ui, state, menus, shells, shell, dock,
    register, observer, activate, deliver, drained, installTrackerDocking: win.installTrackerDocking! };
}

test("Tasks picker shares a single local owner without persisting its translated label", async t => {
  const { dock, api, ui, entries, register, state, shell } = fixture(t, [
    { id: "malformed", kind: "tasks", data: { drawer_id: "local" } },
  ]);
  const tasks = { kind: "tasks", data: { host_id: "local" } } as const;
  assert.ok(dock.handles("tasks"));
  assert.ok(dock.registerGlobalKind("tasks", { ...ui.adapter, pickerLabel: "Localized title" }));
  for (const data of [null, [], { drawer_id: "local" }, { store_id: "local" }, Object.create(tasks.data),
    { host_id: "LOCAL" }, { host_id: " local" }, { host_id: "remote" }, { host_id: 1 }]) {
    const bad = { kind: "tasks", data } as DockSpec;
    assert.equal(dock.registerGlobalTarget(bad), false);
    assert.equal(await dock.focusOrCreateGlobal(bad), false);
  }
  register(tasks);
  assert.equal(shell("malformed").firstChild?.tagName, "UNAVAILABLE");
  assert.equal(dock.registerGlobalTarget(tasks), false);
  const [entry] = entries.values();
  assert.ok(entry?.global && entry.globalOnly && entry.ready());
  assert.equal(entry.label, "Localized title");
  assert.equal(entry.id, "dock-tasks-006c006f00630061006c");
  const launched: boolean[] = [];
  const launch = () => entry.launch({ done(_, ok) { launched.push(ok); } });
  state.remote = true;
  assert.ok(!entry.ready());
  await launch();
  state.remote = false;
  state.history = true;
  assert.ok(!entry.ready());
  await launch();
  state.history = false;
  assert.equal(api.writes.length, 0);
  await launch();
  await launch();
  assert.deepEqual(launched, [false, false, true, true]);
  assert.equal(api.writes.length, 1);
  assert.equal(ui.mounts.length, 1);
  const saved = api.persisted()[1]!;
  assert.equal(saved.title, undefined);
  assert.deepEqual(saved.data, tasks.data);
  assert.equal(state.active, saved.id);
  assert.ok(await dock.floatGlobal(tasks));
  await launch();
  assert.equal(ui.drawers.size, 1);
  assert.equal(ui.mounts.length, 1);
  assert.equal(api.writes.length, 2);
});

test("picker and rapid opens coalesce by kind and target, including a reloaded duplicate", async t => {
  const { dock, api, ui, entries, register, state } = fixture(t);
  register(chat);
  assert.equal(dock.registerGlobalTarget({ ...chat, title: "renamed" }), false);
  const entry = [...entries.values()][0]!;
  assert.ok(entry.global && entry.globalOnly && entry.ready());
  assert.equal(entry.label, chat.title);
  const results: boolean[] = [];
  const hold = api.hold();
  const launch = entry.launch({ done(err, ok) { assert.equal(err, null); results.push(ok); } });
  const request = await hold.entered;
  const opens = Array.from({ length: 50 }, () => dock.focusOrCreateGlobal(chat, "drawer"));
  opens.push(dock.createGlobalPanel(chat));
  hold.resolve(api.commit(request));
  await launch;
  assert.deepEqual(results, [true]);
  assert.ok((await Promise.all(opens)).every(Boolean));
  assert.equal(api.writes.length, 1);
  assert.equal(ui.mounts.length, 1);
  assert.equal(ui.mounts[0]!.focused, 1);

  const other = { ...chat, data: { drawer_id: "service-1" } };
  register(other);
  register(mail);
  assert.equal(entries.size, 3);
  assert.ok(await dock.createGlobalPanel(other));
  assert.ok(await dock.createGlobalPanel(mail));
  assert.equal(ui.mounts.length, 3);
  const saved = api.persisted();
  assert.deepEqual(saved.map(p => [p.kind, p.data]), [chat, other, mail].map(p => [p.kind, p.data]));
  assert.ok(await dock.focusOrCreateGlobal(chat));
  assert.equal(state.active, saved[0]!.id);
  assert.equal(api.writes.length, 3);
  dock.dispose();

  const duplicate = { ...saved[0]!, id: "duplicate" };
  const reload = fixture(t, [...saved, duplicate]);
  reload.register(chat);
  reload.deliver(reload.api.publish([duplicate, ...saved]));
  assert.ok(await reload.dock.createGlobalPanel(chat));
  assert.equal(reload.state.active, saved[0]!.id);
  assert.equal(reload.ui.mounts.length, 1);
  assert.equal(reload.shell(duplicate.id).firstChild?.tagName, "UNAVAILABLE");
  assert.equal(reload.api.writes.length, 0);
});

for (const scenario of ["disabled blur", "replacement focus", "different button"] as const) {
  test("picker add during " + scenario, async t => {
    const { doc, entries, register, api, state, ui } = fixture(t);
    register(tracker("Field"));
    const entry = [...entries.values()][0]!;
    const button = new TestElement("button", doc, {
      "data-launch": scenario === "different button" ? "other" : entry.id,
      "data-busy": "", disabled: "",
    });
    doc.body.appendChild(button);
    doc.activeElement = button;
    const results: boolean[] = [];
    const hold = api.hold();
    const launch = entry.launch({ done(err, ok) { assert.equal(err, null); results.push(ok); } });
    const reply = api.commit(await hold.entered);
    const id = reply.panel!.id;
    // Disabling the focused launcher can leave focus on body after the POST starts.
    doc.activeElement = doc.body;
    if (scenario === "replacement focus") doc.activeElement = doc.body.appendChild(doc.createElement("input"));
    const focus = doc.activeElement;
    hold.resolve(reply);
    await launch;

    if (scenario === "disabled blur") {
      assert.deepEqual(results, [true]);
      assert.deepEqual(api.writes.map(w => w.action), ["add"]);
      assert.deepEqual(api.persisted(), [reply.panel]);
      assert.deepEqual(state.reveals, [id]);
      assert.equal(ui.mounts.length, 1);
      assert.equal(doc.activeElement, ui.mounts[0]!.input);
    } else {
      assert.deepEqual(results, [false]);
      assert.deepEqual(api.writes.map(w => [w.action, w.id]), [["add", id], ["remove", id]]);
      assert.deepEqual(api.persisted(), []);
      assert.deepEqual(state.reveals, []);
      assert.equal(ui.mounts.length, 0);
      assert.equal(doc.activeElement, focus);
    }
  });
}

test("unavailable and malformed targets retain placeholders and data through picker removal and recovery", async t => {
  const panel = { ...mail, id: "saved", data: { ...mail.data, ...extra } };
  const invalid = { ...mail, id: "invalid", data: { drawer_id: " " } };
  const { dock, api, shell, state, register, entries, ui, activate, observer, drained, deliver } = fixture(t, [panel, invalid]);
  assert.equal(dock.registerGlobalTarget(invalid), false);
  assert.equal(shell(panel.id).firstChild?.tagName, "UNAVAILABLE");
  const drop = register(mail);
  const entry = [...entries.values()][0]!;
  activate(panel.id);
  observer().emit(true);
  drop();
  assert.equal(entries.size, 0);
  assert.ok(!entry.ready());
  assert.equal(await dock.focusOrCreateGlobal(mail), false);
  drained();
  const renamed = { ...panel, title: "metadata edit" };
  deliver(api.publish([renamed, invalid]));
  assert.equal(shell(panel.id).firstChild?.tagName, "UNAVAILABLE");
  register(mail);
  drop();
  assert.equal(entries.size, 1);
  assert.equal(shell(panel.id).firstChild, ui.mounts[1]!.input);
  assert.equal(shell(invalid.id).firstChild?.tagName, "UNAVAILABLE");
  assert.deepEqual(state.panels, [renamed, invalid]);
  assert.deepEqual(api.writes, []);
});

// Tracker owns a permanent sheet and clip, including when no store is open.
// Exercise the bundled adapter and core, recording only renderer callbacks.
function trackerFixture(t: TestContext, initial: Panel[] = []) {
  const f = fixture(t, initial, "production");
  const clip = new Body("aside", f.doc);
  const sheet = new Editor("textarea", f.doc);
  f.doc.body.appendChild(clip);
  clip.appendChild(sheet);
  const calls = {
    mounts: [] as string[], moves: [] as string[], selections: [] as string[],
    focus: 0, shown: 0, hidden: 0, resumed: 0, stopped: 0, unmounted: 0, closing: 0,
  };
  const flags = { close: true, failAttach: false };
  const adapter = f.installTrackerDocking(f.dock, {
    clip: clip.dom, root: sheet.dom,
    attach(mode, store) {
      if (store !== undefined) calls.mounts.push(mode + ":" + store);
      else calls.moves.push(mode);
      if (flags.failAttach) {
        flags.failAttach = false;
        throw new Error("Tracker failed after moving the sheet");
      }
    },
    select(store) { calls.selections.push(store); },
    focus() { calls.focus++; sheet.focus(); },
    shown() { calls.shown++; },
    hidden() { calls.hidden++; },
    resume() { calls.resumed++; return () => { calls.stopped++; }; },
    closing() { calls.closing++; return flags.close; },
    unmount() { calls.unmounted++; },
  });
  function entry(store: string) {
    const found = [...f.entries.values()].find(e => e.label === store);
    assert.ok(found?.global && found.globalOnly && found.kind === "tracker" && found.ready());
    return found;
  }
  async function pick(store: string) {
    const results: boolean[] = [];
    await entry(store).launch({ done(error, ok) { assert.equal(error, null); results.push(ok); } });
    assert.deepEqual(results, [true]);
  }
  function visible(shown: boolean) {
    assert.equal(f.observers.size, 1);
    const observer = [...f.observers][0]!;
    assert.equal(observer.target, sheet.dom);
    observer.emit(shown);
    assert.equal(calls.shown - calls.hidden, Number(shown));
    assert.equal(calls.resumed - calls.stopped, Number(shown));
  }
  return { ...f, adapter, calls, flags, clip, sheet, entry, pick, visible };
}

test("Tracker picker and handle opens focus one shell and switch only its exact store_id", async t => {
  const { adapter, api, calls, deliver, entries, entry, pick, shell, shells, sheet, state } = trackerFixture(t);
  adapter.sync([]);
  assert.equal(entries.size, 0);
  adapter.sync(["Field", "field"]);
  const first = entry("Field");
  adapter.sync(["field", "Field", "field"]);
  assert.equal(entry("Field"), first);
  assert.equal(entries.size, 2);
  await pick("Field");
  const id = state.active!;
  assert.deepEqual(api.persisted(), [{ id, ...tracker("Field") }]);
  assert.equal(shell(id).firstChild, sheet);
  const saved = { id, kind: "tracker", title: "Pinned", data: { store_id: "Field", ...extra } };
  deliver(api.publish([saved]));
  assert.ok(await adapter.open("Field"));
  assert.equal(calls.focus, 2);
  assert.deepEqual(calls.selections, []);
  assert.equal(api.writes.length, 1);
  await pick("field");
  assert.deepEqual(api.persisted(), [{ ...saved, data: { ...extra, store_id: "field" } }]);
  assert.ok(await adapter.open("Field"));
  assert.deepEqual(api.persisted(), [saved]);
  assert.deepEqual(api.writes.slice(1), ["field", "Field"].map(store_id =>
    ({ action: "update", id, data: { ...extra, store_id } })));
  assert.deepEqual(calls.selections, ["field", "Field"]);
  assert.deepEqual(calls.mounts, ["global:Field"]);
  assert.deepEqual(state.reveals, [id, id, id, id]);
  assert.equal(shells.size, 1);
  assert.equal(shell(id).firstChild, sheet);
});

test("Tracker survives session reset and recovers a missing store in its persisted shell", async t => {
  const saved = { id: "saved", kind: "tracker", data: { store_id: "A", ...extra } };
  const { adapter, api, calls, clip, dock, entries, entry, shell, sheet, state, visible,
    activity, ledger, drained } = trackerFixture(t, [saved]);
  adapter.sync(["A", "B"]);
  const stale = entry("A");
  assert.ok(await adapter.open("A"));
  visible(true);
  state.epoch++;
  dock.suspend();
  activity.resetSession();
  ledger.resetSession();
  assert.equal(calls.stopped, 1);
  dock.reconcile();
  visible(true);
  assert.equal(shell(saved.id).firstChild, sheet);
  assert.deepEqual(calls.mounts, ["global:A"]);
  adapter.sync(["B"]);
  assert.equal(entries.size, 1);
  assert.equal(stale.ready(), false);
  assert.equal(await adapter.open("A"), false);
  assert.equal(sheet.parentNode, clip);
  assert.equal(shell(saved.id).firstChild?.tagName, "UNAVAILABLE");
  assert.equal(calls.unmounted, 1);
  assert.equal(calls.stopped, 2);
  drained();
  adapter.sync(["B", "A"]);
  assert.notEqual(entry("A"), stale);
  assert.equal(shell(saved.id).firstChild, sheet);
  visible(true);
  assert.deepEqual(calls.mounts, ["global:A", "global:A"]);
  assert.deepEqual(api.writes, []);
  assert.deepEqual(state.panels, [saved]);
  assert.deepEqual(api.persisted(), [saved]);
});

test("Tracker Dock and Float reuse the drawer clip, sheet, selection and one active producer", async t => {
  const { adapter, api, calls, clip, doc, flags, sheet, shell, state, visible, drained } = trackerFixture(t);
  adapter.sync(["A"]);
  assert.ok(await adapter.open("A"));
  assert.equal(sheet.parentNode, clip);
  sheet.value = "draft";
  sheet.scrollTop = 97;
  sheet.setSelectionRange(1, 4, "backward");
  visible(true);
  visible(false);
  visible(true);
  doc.visibility(true);
  assert.deepEqual([calls.hidden, calls.stopped], [2, 2]);
  doc.visibility(false);
  visible(true);
  flags.close = false;
  for (let i = 0; i < 3; i++) {
    assert.ok(await adapter.dock("A"));
    assert.equal(clip.firstChild, null);
    assert.equal(sheet.parentNode, shell(state.active!));
    assert.deepEqual(api.persisted(), [{ id: state.active, ...tracker("A") }]);
    visible(true);
    assert.ok(await adapter.float("A"));
    visible(true);
    assert.deepEqual(api.persisted(), []);
    assert.equal(sheet.parentNode, clip);
    assert.equal(doc.activeElement, sheet);
    assert.deepEqual([sheet.value, sheet.scrollTop, sheet.selectionStart, sheet.selectionEnd, sheet.selectionDirection],
      ["draft", 97, 1, 4, "backward"]);
  }
  assert.deepEqual(calls.mounts, ["drawer:A"]);
  assert.deepEqual(calls.moves, ["global", "drawer", "global", "drawer", "global", "drawer"]);
  assert.equal(calls.closing, 0);
  assert.equal(await adapter.close("A"), false);
  assert.equal(calls.unmounted, 0);
  flags.close = true;
  assert.ok(await adapter.close("A"));
  assert.equal(calls.closing, 2);
  assert.equal(calls.unmounted, 1);
  assert.equal(sheet.parentNode, clip);
  assert.equal(listenerCount(sheet), 0);
  assert.deepEqual([calls.shown, calls.hidden, calls.resumed, calls.stopped], [9, 9, 9, 9]);
  drained();
});

test("Tracker retains the panel title and nested data across Float, drawer store changes and re-docking", async t => {
  const saved = { id: "saved", kind: "tracker", title: "Pinned", data: { store_id: "A", ...extra } };
  const { adapter, api, calls, state } = trackerFixture(t, [saved]);
  adapter.sync(["A", "B"]);
  for (const [from, to] of [["A", "A"], ["A", "B"], ["B", "A"]] as const) {
    assert.ok(await adapter.float(from));
    assert.deepEqual(api.persisted(), []);
    if (from !== to) assert.ok(await adapter.open(to));
    assert.ok(await adapter.dock(to));
    assert.deepEqual(api.persisted(), [{ ...saved, id: state.active, data: { ...extra, store_id: to } }]);
  }
  assert.deepEqual(calls.selections, ["B", "A"]);
  assert.deepEqual(api.writes.map(w => w.action), ["remove", "add", "remove", "add", "remove", "add"]);
});

test("Tracker applies explicit transfer metadata over retained panel fields", async t => {
  const saved = { id: "saved", kind: "tracker", title: "Pinned", data: { store_id: "A", ...extra } };
  const { adapter, api, dock, state } = trackerFixture(t, [saved]);
  adapter.sync(["A", "B"]);
  assert.ok(await dock.floatGlobal({ kind: "tracker", data: { store_id: "A", cursor: 1, extra: true } }));
  assert.ok(await adapter.open("B"));
  assert.ok(await dock.dockGlobal({ kind: "tracker", title: "Updated", data: { store_id: "B", cursor: 2 } }));
  assert.deepEqual(api.persisted(), [{ id: state.active, kind: "tracker", title: "Updated",
    data: { ...extra, store_id: "B", cursor: 2, extra: true } }]);
});

test("Tracker rolls back a failed attach and a late Dock response without losing the drawer", async t => {
  const { adapter, api, calls, clip, flags, sheet, state, visible } = trackerFixture(t);
  adapter.sync(["A"]);
  assert.ok(await adapter.open("A"));
  sheet.value = "unsent";
  visible(true);
  flags.failAttach = true;
  assert.equal(await adapter.dock("A"), false);
  assert.deepEqual(calls.moves, ["global", "drawer"]);
  assert.equal(sheet.parentNode, clip);
  visible(true);
  const hold = api.hold();
  const pending = adapter.dock("A");
  const add = await hold.entered;
  state.epoch++;
  hold.resolve(api.commit(add));
  assert.equal(await pending, false);
  assert.deepEqual(api.writes.map(w => w.action), ["add", "remove", "add", "remove"]);
  assert.deepEqual(api.persisted(), []);
  assert.equal(sheet.parentNode, clip);
  assert.equal(sheet.value, "unsent");
  assert.equal(calls.unmounted, 0);
  assert.deepEqual(calls.mounts, ["drawer:A"]);
  assert.ok(await adapter.dock("A"));
  visible(true);
  assert.equal(sheet.value, "unsent");
});

test("rapid distinct Tracker launches serialize store selections on one panel and preserve each view", async t => {
  const a = tracker("A"), b = tracker("B"), c = tracker("C");
  const { dock, api, ui, register, state, shells } = fixture(t);
  [a, b, c].forEach(register);
  const hold = api.hold();
  const first = dock.createGlobalPanel({ kind: "tracker", data: { store_id: "A", ...extra } });
  const add = await hold.entered;
  const second = dock.focusOrCreateGlobal(b);
  hold.resolve(api.commit(add));
  assert.ok(await first && await second);
  const v = ui.mounts[0]!;
  assert.equal(v.store, "B");
  v.input.value = "draft B";
  v.input.scrollTop = 73;
  assert.ok(await dock.focusOrCreateGlobal(a));
  v.input.value = "draft A";
  v.input.scrollTop = 18;
  const pending = api.hold();
  const switchB = dock.focusOrCreateGlobal(b);
  const update = await pending.entered;
  const switchC = dock.focusOrCreateGlobal(c);
  const back = dock.focusOrCreateGlobal(a);
  pending.resolve(api.commit(update));
  assert.deepEqual(await Promise.all([switchB, switchC, back]), [true, true, true]);
  assert.deepEqual([v.store, v.input.value, v.input.scrollTop], ["A", "draft A", 18]);
  assert.ok(await dock.focusOrCreateGlobal(b));
  assert.deepEqual([v.store, v.input.value, v.input.scrollTop], ["B", "draft B", 73]);
  assert.deepEqual(ui.selections, ["B", "A", "B", "C", "A", "B"]);
  assert.equal(ui.mounts.length, 1);
  assert.equal(shells.size, 1);
  assert.equal(state.active, state.panels[0]!.id);
  assert.deepEqual(api.writes.slice(1), ui.selections.map(store_id =>
    ({ action: "update", id: state.active, data: { ...extra, store_id } })));
  assert.deepEqual(api.persisted()[0]!.data, { ...extra, store_id: "B" });
});

test("an unavailable Tracker A can be switched to available B in place", async t => {
  const panel = { ...tracker("A"), id: "saved", data: { store_id: "A", ...extra } };
  const { register, shell, ui, dock, api, state } = fixture(t, [panel]);
  register(tracker("B"));
  assert.equal(shell(panel.id).firstChild?.tagName, "UNAVAILABLE");
  assert.ok(await dock.focusOrCreateGlobal(tracker("B")));
  const data = { ...extra, store_id: "B" };
  assert.deepEqual(api.writes, [{ action: "update", id: panel.id, data }]);
  assert.deepEqual(api.persisted(), [{ ...panel, data }]);
  assert.equal(state.active, panel.id);
  assert.equal(ui.mounts[0]!.store, "B");
  register(tracker("A"));
  assert.equal(ui.mounts.length, 1);
});

test("IME blocks transfer, removal and local store changes and defers SSE selection until composition ends", async t => {
  const a = tracker("A"), b = tracker("B"), c = tracker("C");
  const { register, dock, ui, ledger, deliver, api } = fixture(t, [{ id: "saved", ...a }]);
  [a, b, c].forEach(register);
  assert.ok(await dock.focusOrCreateGlobal(a));
  const v = ui.mounts[0]!;
  v.input.value = "draft";
  v.input.setSelectionRange(1, 4);
  const listeners = listenerCount(v.input);
  v.input.emit("compositionstart");
  assert.ok(ledger.hasReason("focus-ime") && ledger.hasReason("selection"));
  assert.equal(await dock.floatGlobal(a), false);
  assert.equal(await dock.removeGlobalPanel(a), false);
  assert.equal(await dock.focusOrCreateGlobal(b), false);
  deliver(api.publish([{ id: "saved", ...b }]));
  deliver(api.publish([{ id: "saved", ...c }]));
  assert.deepEqual(ui.selections, []);
  assert.equal(v.input.value, "draft");
  assert.equal(ui.calls.detach, 0);
  v.input.emit("compositionend");
  assert.deepEqual(ui.selections, ["C"]);
  assert.equal(v.states.get("A")?.value, "draft");
  assert.equal(listenerCount(v.input), listeners);
  assert.equal(api.writes.length, 0);
});

async function editedView(t: TestContext, initial: "drawer" | "global") {
  const f = fixture(t);
  f.register(chat);
  assert.ok(await f.dock.focusOrCreateGlobal(chat, initial));
  f.observer().emit(true);
  const v = f.ui.mounts[0]!;
  const root = v.input;
  root.value = "keep draft";
  root.scrollTop = 137;
  root.setSelectionRange(2, 7, "backward");
  v.subview = "thread";
  function intact(body: Body) {
    assert.equal(f.ui.mounts.length, 1);
    assert.ok(f.ui.subscribers.has(v));
    assert.equal(v.disposed, 0);
    assert.equal(body.parentNode, f.doc.body);
    assert.equal(body.firstChild, root);
    assert.equal(body.children.length, 1);
    assert.equal(f.doc.activeElement, root);
    assert.deepEqual([v.subview, root.value, root.scrollTop], ["thread", "keep draft", 137]);
    assert.deepEqual([root.selectionStart, root.selectionEnd, root.selectionDirection], [2, 7, "backward"]);
  }
  return { ...f, v, intact, drawer: () => [...f.ui.drawers][0]! };
}

test("Dock and Float move one focused editor through SSE before each response, without closing", async t => {
  const { dock, deliver, api, ui, drawer, intact, observer, state, shell, v } = await editedView(t, "drawer");
  const source = drawer();
  assert.ok(await dock.focusOrCreateGlobal(chat));
  intact(source);
  assert.equal(api.writes.length, 0);
  ui.flags.close = false;
  const add = api.hold();
  const docking = dock.dockGlobal(chat);
  const created = api.commit(await add.entered);
  const id = created.panel!.id;
  deliver(created);
  assert.equal(state.panels.length, 0);
  intact(source);
  add.resolve(created);
  assert.ok(await docking);
  assert.equal(ui.drawers.size, 0);
  assert.equal(state.active, id);
  intact(shell(id));
  observer().emit(true);
  assert.deepEqual([v.shown, v.hidden, ui.jobs.size], [2, 1, 1]);

  const remove = api.hold();
  const floating = dock.floatGlobal(chat);
  const removed = api.commit(await remove.entered);
  deliver(removed);
  assert.equal(state.panels.length, 1);
  intact(drawer());
  remove.resolve(removed);
  assert.ok(await floating);
  intact(drawer());
  observer().emit(true);
  assert.deepEqual([v.shown, v.hidden, ui.jobs.size], [3, 2, 1]);
  assert.equal(state.panels.length, 0);
  assert.deepEqual(ui.calls, { detach: 2, attach: 2, closing: 0, released: 1 });
  assert.deepEqual(api.writes.map(w => w.action), ["add", "remove"]);
});

for (const mode of ["drawer", "global"] as const) {
  test(mode + " survives detach cancellation, partial attach failure, POST failure and close veto", async t => {
    const { dock, api, state, shell, ui, intact, drawer, observer, drained } = await editedView(t, mode);
    const original = mode === "drawer" ? drawer() : shell(state.active!);
    const saved = api.persisted();
    const move = () => mode === "drawer" ? dock.dockGlobal(chat) : dock.floatGlobal(chat);
    function recovered() {
      intact(original);
      assert.equal(ui.drawers.size, mode === "drawer" ? 1 : 0);
      assert.deepEqual(api.persisted(), saved);
      assert.deepEqual(state.panels, saved);
      observer().emit(true);
      assert.equal(ui.jobs.size, 1);
    }
    ui.flags.cancel = true;
    assert.equal(await move(), false);
    assert.equal(ui.calls.attach, 0);
    recovered();
    ui.flags.cancel = false;
    ui.flags.failAttach = true;
    assert.equal(await move(), false);
    assert.equal(ui.calls.attach, 2, "second attach restores the source");
    recovered();
    const hold = api.hold();
    const transfer = move();
    await hold.entered;
    hold.fail();
    assert.equal(await transfer, false);
    recovered();
    assert.equal(ui.calls.closing, 0);
    const count = api.writes.length;
    ui.flags.close = false;
    assert.equal(await dock.removeGlobalPanel(state.active ?? chat), false);
    assert.equal(ui.calls.closing, 1);
    assert.equal(api.writes.length, count);
    recovered();
    ui.flags.close = true;
    assert.ok(await dock.removeGlobalPanel(chat));
    drained();
  });

  for (const { recovery, early, offline, blocked, replay } of [
    { recovery: "early SSE", early: true },
    { recovery: "fresh GET before late SSE" },
    { recovery: "failed GET before late SSE", offline: true },
    { recovery: "failed GET before read-only SSE", offline: true, blocked: true },
    { recovery: "replayed equal revision during and after a failed GET", offline: true, replay: true },
  ]) {
    test(mode + " retains its editor after a lost POST response and " + recovery, async t => {
      const { dock, deliver, api, state, shell, ui, intact, drawer, observer } = await editedView(t, mode);
      const body = mode === "drawer" ? drawer() : shell(state.active!);
      const before = api.persisted(), start = api.writes.length;
      const read = api.read;
      let reads = 0, rejectRead: (() => void) | undefined, startedRead: (() => void) | undefined;
      const readEntered = new Promise<void>(start => { startedRead = start; });
      api.read = async () => {
        reads++;
        if (replay) {
          startedRead!();
          await new Promise<Snapshot>((_, fail) => { rejectRead = () => fail(new Error("offline")); });
        } else if (offline) throw new Error("offline");
        return read();
      };
      const hold = api.hold();
      const move = mode === "drawer" ? dock.dockGlobal(chat) : dock.floatGlobal(chat);
      const request = await hold.entered;
      const committed = api.commit(request);
      if (early) deliver(committed);
      assert.deepEqual(state.panels, before);
      hold.fail();
      if (replay) {
        await readEntered;
        deliver({ rev: state.rev, panels: structuredClone(state.panels) });
        rejectRead!();
      }
      assert.equal(await move, false);
      intact(body);
      assert.deepEqual(state.panels, before);
      assert.deepEqual(api.persisted(), offline ? committed.panels : before);
      if (replay) {
        // A repeated equal-revision replay after the failed GET must not
        // consume the pending undo before a newer revision arrives.
        deliver({ rev: state.rev, panels: structuredClone(state.panels) });
        assert.equal(api.writes.length, start + 1);
        assert.deepEqual(state.panels, before);
        intact(body);
      }

      if (!early) {
        assert.equal(reads, 1);
        deliver(blocked ? { ...committed, writable: false } : committed);
        // Focus queues behind any late undo, even when permissions prevent it.
        assert.ok(await dock.focusOrCreateGlobal(chat));
      }
      const undo = mode === "drawer" ? { action: "remove", id: request.id } : { action: "add", ...before[0]! };
      assert.deepEqual(api.writes.slice(start), blocked ? [request] : [request, undo]);
      assert.deepEqual(api.persisted(), blocked ? committed.panels : before);
      assert.deepEqual(state.panels, blocked && mode === "drawer" ? committed.panels : before);
      assert.equal(ui.calls.closing, 0);
      intact(body);
      observer().emit(true);
      assert.equal(ui.jobs.size, 1);
      assert.equal(ui.drawers.size, mode === "drawer" ? 1 : 0);
    });
  }
}

for (const scenario of ["empty successful GET", "failed GET before late removal", "held removal SSE"] as const) {
  test("confirmed 404 during Float with " + scenario + " keeps one live drawer owner without compensation", async t => {
    const { dock, api, deliver, state, shell, ui, intact, drawer, v } = await editedView(t, "global");
    const id = state.active!, source = shell(id), before = api.persisted();
    const start = api.writes.length;
    const hold = api.hold(), read = api.read;
    let reads = 0;
    const removed = api.publish([]);
    api.read = async () => {
      reads++;
      if (scenario !== "empty successful GET") throw new Error("offline");
      return read();
    };
    const move = dock.floatGlobal(chat);
    const request = await hold.entered;
    if (scenario === "held removal SSE") deliver(removed);
    hold.fail(404);
    assert.equal(await move, false);
    if (scenario === "failed GET before late removal") {
      assert.equal(source.firstChild?.tagName, "UNAVAILABLE");
      assert.deepEqual(state.panels, before);
      assert.deepEqual(api.persisted(), []);
      assert.deepEqual(api.writes.slice(start), [request]);
      intact(drawer());
      deliver(removed);
    } else if (scenario === "empty successful GET") {
      deliver(removed);
    }
    assert.equal(reads, scenario === "held removal SSE" ? 0 : 1);
    assert.deepEqual(api.writes.slice(start), [request]);
    assert.deepEqual(api.persisted(), []);
    assert.deepEqual(state.panels, []);
    assert.equal(ui.calls.closing, 0);
    assert.equal(ui.calls.detach, 1);
    assert.equal(ui.calls.released, 0);
    assert.equal(ui.drawers.size, 1);
    assert.equal(v.disposed, 0);
    intact(drawer());
    assert.ok(await dock.focusOrCreateGlobal(chat));
    assert.equal(v.focused, 2);
    assert.equal(ui.mounts.length, 1);
    assert.equal(ui.drawers.size, 1);
    assert.deepEqual(api.writes.slice(start), [request]);
    assert.deepEqual(state.panels, []);
    intact(drawer());
  });
}

test("a vetoed remote removal keeps one local editor until an approved close retry", async t => {
  const { dock, api, deliver, ui, state, intact, shell, drained } = await editedView(t, "global");
  const id = state.active!, body = shell(id);
  const other = { ...mail, id: "other" };
  ui.flags.close = false;
  deliver(api.publish([]));
  assert.ok(await dock.focusOrCreateGlobal(chat));
  deliver(api.publish([other]));
  intact(body);
  assert.equal(ui.calls.closing, 1);
  assert.deepEqual(state.panels.map(p => p.id), [other.id, id]);

  ui.flags.close = true;
  assert.ok(await dock.removeGlobalPanel(id));
  assert.equal(ui.calls.closing, 2);
  assert.deepEqual(state.panels, [other]);
  assert.deepEqual(api.persisted(), [other]);
  assert.equal(api.writes.length, 1, "only the initial add");
  drained();
});

test("remote removal waits for IME and one close approval across repeated snapshots", async t => {
  const { dock, api, deliver, ui, state, shell, intact, v, drained } = await editedView(t, "global");
  const body = shell(state.active!), close = ui.holdClose();
  v.input.emit("compositionstart");
  deliver(api.publish([]));
  assert.equal(ui.calls.closing, 0);
  intact(body);
  v.input.emit("compositionend");
  await close.entered;
  deliver(api.publish([]));
  assert.equal(await dock.removeGlobalPanel(chat), false);
  intact(body);
  close.resolve(true);
  await waitUntil("approved local shell dismissed", () => state.panels.length === 0);
  assert.equal(ui.calls.closing, 1);
  assert.equal(api.writes.length, 1);
  drained();
});

test("late close approval for Tracker A cannot remove B from the same shell", async t => {
  const a = tracker("A"), b = tracker("B"), id = "tracker";
  const { register, dock, ui, api, deliver, shell } = fixture(t, [{ ...a, id }]);
  [a, b].forEach(register);
  const view = ui.mounts[0]!, close = ui.holdClose();
  const removal = dock.removeGlobalPanel(id);
  await close.entered;
  assert.equal(view.store, "A");
  deliver(api.publish([{ ...b, id }]));
  assert.equal(view.store, "B");
  close.resolve(true);
  assert.equal(await removal, false);
  assert.deepEqual(api.writes, []);
  assert.equal(shell(id).firstChild, view.input);
  assert.equal(view.disposed, 0);
});

test("Dock detach veto restores the existing shell placeholder without writing", async t => {
  const { dock, api, deliver, ui, drawer, intact, shell } = await editedView(t, "drawer");
  const body = drawer(), panel = { ...chat, id: "existing" };
  deliver(api.publish([panel]));
  ui.flags.cancel = true;
  assert.equal(await dock.dockGlobal(chat), false);
  assert.equal(ui.calls.detach, 1);
  assert.equal(shell(panel.id).firstChild?.tagName, "UNAVAILABLE");
  assert.deepEqual(api.writes, []);
  intact(body);
});

for (const event of ["compositionend", "compositioncancel"]) {
  test("failed Float waits for " + event + " before moving the editor back", async t => {
    const { dock, api, ui, drawer, intact, shell, state, v } = await editedView(t, "global");
    const original = shell(state.active!), hold = api.hold();
    const move = dock.floatGlobal(chat);
    await hold.entered;
    const temporary = drawer();
    v.input.emit("compositionstart");
    hold.fail();
    assert.equal(await move, false);
    intact(temporary);
    assert.equal(ui.calls.released, 0);
    v.input.emit(event);
    intact(original);
    assert.equal(ui.calls.released, 1);
    assert.equal(ui.drawers.size, 0);
    assert.deepEqual(state.panels, api.persisted());
  });
}

test("composition starting during a Dock POST protects the editor and compensates the add", async t => {
  const { dock, api, deliver, drawer, intact, ui, v } = await editedView(t, "drawer");
  const body = drawer();
  const hold = api.hold();
  const pending = dock.dockGlobal(chat);
  const reply = api.commit(await hold.entered);
  deliver(reply);
  v.input.emit("compositionstart");
  hold.resolve(reply);
  assert.equal(await pending, false);
  assert.equal(ui.calls.detach, 0);
  assert.deepEqual(api.writes.map(w => w.action), ["add", "remove"]);
  assert.deepEqual(api.persisted(), []);
  intact(body);
  v.input.emit("compositioncancel");
  assert.ok(await dock.dockGlobal(chat));
  assert.equal(ui.calls.detach, 1);
});

test("a new session cancels both a pending add and queued commands without stealing focus", async t => {
  const { dock, state, ui, api, doc, register } = fixture(t);
  register(chat);
  register(mail);
  const hold = api.hold();
  const create = dock.createGlobalPanel(chat);
  const add = await hold.entered;
  const queued = dock.createGlobalPanel(mail);
  state.epoch++;
  const current = doc.createElement("button");
  doc.activeElement = current;
  hold.resolve(api.commit(add));
  assert.deepEqual(await Promise.all([create, queued]), [false, false]);
  assert.equal(doc.activeElement, current);
  assert.deepEqual(state.reveals, []);
  assert.deepEqual(api.writes.map(w => w.action), ["add", "remove"]);
  assert.deepEqual(api.persisted(), []);
  assert.equal(ui.mounts.length, 0);
});

test("disposal cancels queued and in-flight moves and ignores late replies and observer callbacks", async t => {
  const { dock, api, state, observer, drained, v } = await editedView(t, "drawer");
  const stale = observer();
  const hold = api.hold();
  const move = dock.dockGlobal(chat);
  const add = await hold.entered;
  const close = dock.removeGlobalPanel(chat);
  dock.dispose();
  drained();
  hold.resolve(api.commit(add));
  assert.deepEqual(await Promise.all([move, close]), [false, false]);
  stale.emit(true);
  assert.equal(v.shown, 1);
  assert.equal(api.writes.length, 1);
  assert.deepEqual(state.panels, []);
  assert.deepEqual(state.reveals, []);
  drained();
});

for (const gate of ["history", "remote"] as const) {
  test(gate + " blocks launches and writes, conceals a live drawer and restores it once", async t => {
    const { state, dock, entries, register, api, ui, observer, drawer, intact } = await editedView(t, "drawer");
    register(mail);
    const body = drawer();
    state[gate] = true;
    dock.reconcile();
    dock.syncVisibility();
    assert.ok(body.hidden && body.inert);
    assert.equal(body.style.display, "none");
    assert.equal(ui.jobs.size, 0);
    assert.ok([...entries.values()].every(entry => !entry.ready()));
    assert.equal(await dock.focusOrCreateGlobal(mail, "drawer"), false);
    assert.equal(await dock.dockGlobal(chat), false);
    assert.equal(await dock.removeGlobalPanel(chat), false);
    assert.equal(await dock.createGlobalPanel(mail), false);
    state[gate] = false;
    dock.reconcile();
    assert.deepEqual([body.hidden, body.inert, body.style.display], [false, false, "grid"]);
    observer().emit(true);
    assert.equal(ui.jobs.size, 1);
    intact(body);
    assert.equal(api.writes.length, 0);
  });
}

test("a docked view adds its menu items to its own card, and every move reports the card it touched", async t => {
  const { dock, ui, state, menus, api, register } = fixture(t, [{ ...chat, id: "saved" }]);
  const labels = (id: string) => [...dock.menuItems(id)].map(item => item.label);
  const told = () => [...new Set(menus.splice(0))].sort();
  assert.deepEqual(told(), []);
  ui.adapter.menu = v => [{ act: "own", label: "of " + ui.mounts.indexOf(v), run() {} }];
  state.writable = false;
  register(chat);
  assert.deepEqual(told(), ["saved moved"], "a saved card learns of its view on the first mount");
  assert.deepEqual(labels("saved"), ["of 0"], "a read-only catalog changes nothing");
  assert.deepEqual(labels("other"), []);
  state.writable = true;

  assert.ok(await dock.floatGlobal(chat));
  assert.deepEqual(told(), ["saved moved"]);
  assert.deepEqual(labels("saved"), []);
  assert.ok(await dock.dockGlobal(chat));
  const [{ id }] = api.persisted() as [Panel];
  assert.deepEqual(told(), [id + " moved"]);
  assert.deepEqual(labels(id), ["of 0"]);
  dock.refreshGlobalMenu!(chat);
  assert.deepEqual(told(), [id], "a refresh is not a move");
  dock.refreshGlobalMenu!(mail);
  assert.deepEqual(told(), []);

  ui.flags.failAttach = true;
  assert.equal(await dock.floatGlobal(chat), false);
  assert.deepEqual(told(), [id + " moved"], "put back into its card");
  assert.deepEqual(labels(id), ["of 0"]);
  assert.ok(await dock.removeGlobalPanel(chat));
  assert.deepEqual(told(), [id + " moved"]);
  assert.deepEqual(labels(id), []);
});

test("a card menu survives an adapter without items, one that throws and a session that may not dock", async t => {
  const { dock, ui, state, errors, register } = fixture(t, [{ ...chat, id: "saved" }]);
  register(chat);
  assert.equal(dock.menuItems("saved").length, 0);
  ui.adapter.menu = () => { throw new Error("broken menu"); };
  assert.equal(dock.menuItems("saved").length, 0);
  assert.equal(errors.splice(0).length, 1);
  ui.adapter.menu = () => [{ act: "own", label: "Own", run() {} }];
  assert.equal(dock.menuItems("saved").length, 1);
  state.history = true;
  assert.equal(dock.menuItems("saved").length, 0);
  state.history = false;
});

test("read-only panel catalog allows existing focus but bars creation, close, Float and Tracker writes", async t => {
  const a = tracker("A"), b = tracker("B");
  const { state, dock, api, ui, entries, register } = fixture(t, [{ ...a, id: "tracker" }]);
  state.writable = false;
  [a, b, mail].forEach(register);
  assert.ok([...entries.values()].every(entry => !entry.ready()));
  assert.ok(await dock.focusOrCreateGlobal(a));
  assert.equal(await dock.focusOrCreateGlobal(b), false);
  assert.equal(await dock.createGlobalPanel(mail), false);
  assert.equal(await dock.floatGlobal(a), false);
  assert.equal(await dock.removeGlobalPanel("tracker"), false);
  assert.equal(ui.calls.closing, 0);
  assert.equal(ui.calls.detach, 0);
  assert.deepEqual(ui.selections, []);
  assert.deepEqual(api.writes, []);
});

test("permission loss on held SSE blocks stale write permission, transfer and rollback", async t => {
  const { state, dock, api, ui, entries, deliver, drawer, intact } = await editedView(t, "drawer");
  const body = drawer();
  const hold = api.hold();
  const pending = dock.dockGlobal(chat);
  const reply = api.commit(await hold.entered);
  deliver({ ...reply, writable: false });
  assert.equal(state.writable, false);
  assert.equal(state.panels.length, 0);
  assert.equal([...entries.values()][0]!.ready(), false);
  hold.resolve(reply);
  assert.equal(await pending, false);
  assert.equal(state.writable, false);
  assert.equal(await dock.removeGlobalPanel(reply.panel!.id), false);
  assert.equal(ui.calls.detach, 0);
  assert.equal(api.writes.length, 1);
  assert.deepEqual(state.panels, api.persisted());
  intact(body);
});

test("durable add during suspension adopts the original drawer once on allowed remount without reveal or rewrite", async t => {
  const { dock, api, ui, doc, shell, drawer, deliver, state, v, observer } = await editedView(t, "drawer");
  const source = drawer();
  const hold = api.hold();
  const pending = dock.dockGlobal(chat);
  const reply = api.commit(await hold.entered);
  deliver(reply);
  state.epoch++;
  state.remote = true;
  dock.suspend();
  doc.activeElement = doc.createElement("button");
  const focus = doc.activeElement;
  hold.resolve(reply);
  assert.equal(await pending, false);
  dock.reconcile();
  const body = shell(reply.panel!.id);
  assert.ok(source.hidden && source.inert);
  assert.equal(source.firstChild, v.input);
  assert.equal(body.firstChild?.tagName, "UNAVAILABLE");
  assert.equal(ui.jobs.size, 0);
  assert.equal(ui.calls.detach, 0);

  state.remote = false;
  dock.reconcile();
  dock.reconcile();
  assert.equal(body.firstChild, v.input);
  assert.equal(ui.drawers.size, 0);
  assert.equal(ui.mounts.length, 1);
  assert.equal(v.disposed, 0);
  assert.deepEqual([v.input.value, v.input.scrollTop], ["keep draft", 137]);
  assert.equal(doc.activeElement, focus);
  assert.equal(v.focused, 1);
  assert.deepEqual(state.reveals, []);
  assert.deepEqual(ui.calls, { detach: 1, attach: 1, released: 1, closing: 0 });
  assert.equal(api.writes.length, 1);
  assert.equal(ui.jobs.size, 0);
  assert.ok(await dock.focusOrCreateGlobal(chat));
  observer().emit(true);
  assert.equal(ui.jobs.size, 1);
  assert.equal(api.writes.length, 1);
});

test("registry pause precedes activation, stale IO cannot wake hidden work, urgent ingestion survives", t => {
  const { ui, doc, dock, observer, observers, activity, ledger, register, activate } =
    fixture(t, [{ ...chat, id: "chat" }, { ...mail, id: "mail" }]);
  activity.setDocumentActive(false);
  register(chat);
  register(mail);
  const [first, second] = [ui.mounts[0]!, ui.mounts[1]!];
  activate("chat");
  assert.equal(activity.snapshot().totals.leases, 2);
  assert.equal(activity.snapshot().totals.activeLeases, 0);
  assert.equal(observers.size, 0);
  assert.equal(ui.jobs.size, 0);

  activity.setDocumentActive(true);
  const old = observer();
  assert.equal(ui.jobs.size, 0);
  old.emit(true);
  old.emit(true);
  ui.pulse();
  assert.deepEqual([first.shown, first.resumed, first.geometry, second.geometry], [1, 1, 1, 0]);
  old.emit(false);
  ui.pulse();
  assert.deepEqual([first.hidden, first.stopped, first.geometry, ui.jobs.size], [1, 1, 1, 0]);
  old.emit(true);
  doc.visibility(true);
  old.emit(true);
  ui.pulse();
  assert.equal(observers.size, 0);
  assert.equal(ui.jobs.size, 0);
  assert.deepEqual([first.urgent, second.urgent, first.geometry, second.geometry], [3, 3, 1, 0]);
  doc.visibility(false);
  old.emit(true);
  assert.equal(ui.jobs.size, 0);
  observer().emit(true);
  assert.deepEqual([first.shown, first.hidden, first.rendered], [3, 2, 3]);
  activate("mail");
  observer(1).emit(true);
  ui.pulse();
  assert.deepEqual([first.urgent, first.geometry, second.urgent, second.geometry], [4, 1, 4, 1]);
  activate(null);
  ui.pulse();
  assert.deepEqual([first.urgent, second.urgent, second.geometry], [5, 5, 1]);
  assert.equal(ui.jobs.size, 0);
  assert.equal(ledger.snapshot().protectedResidency.leaseCount, 2);
  dock.dispose();
  ui.pulse();
  assert.deepEqual([first.urgent, second.urgent], [5, 5]);
});

test("one docking owner accounts for nested edits, host moves and inactive session reset", async t => {
  const { dock, ledger, activity, doc, mutations, v, activate, state, drained } = await editedView(t, "drawer");
  const emit = mutations.get(v.root)!;
  const owner = ledger.leasesFor()[0]!.owner;
  function counted(nodes: number) {
    const { connectedNodes, protectedResidency: protectedDOM } = ledger.snapshot();
    assert.equal(connectedNodes.other, nodes);
    assert.equal(ledger.surfaceItemNodes("other", owner), nodes);
    assert.equal(protectedDOM.nodes, nodes);
    assert.equal(protectedDOM.bySurface.other?.owners, 1);
    assert.equal(protectedDOM.leaseCount, 3);
    assert.ok(protectedDOM.leases.every(l => l.owner === owner && l.nodes === nodes));
  }

  counted(1);
  const branch = doc.createElement("div");
  branch.appendChild(doc.createElement("span"));
  v.input.appendChild(branch);
  const leaf = branch.appendChild(doc.createElement("span"));
  emit({ target: v.input, addedNodes: [branch] }, { target: branch, addedNodes: [leaf] });
  counted(4);
  assert.ok(await dock.dockGlobal(chat));
  counted(4);
  activate(null);
  state.epoch++;
  dock.suspend();
  activity.resetSession();
  ledger.resetSession();
  dock.reconcile();
  counted(4);

  // A descendant moves back into the editor before the removal batch is delivered.
  v.input.removeChild(branch);
  v.input.appendChild(leaf);
  emit({ target: v.input, removedNodes: [branch] }, { target: branch, removedNodes: [leaf] },
    { target: v.input, addedNodes: [leaf] });
  counted(2);
  assert.ok(await dock.floatGlobal(chat));
  counted(2);
  dock.dispose();
  drained();
});

for (const via of ["activation", "launch"]) {
  test("exhausted residency defers a cold shell until explicit " + via, async t => {
    const { ledger, register, ui, dock, activate, shell, state, api } =
      fixture(t, [{ ...chat, id: "chat" }, { ...mail, id: "mail" }]);
    ledger.configure({ connectedNodes: 1 });
    activate("chat");
    register(chat);
    assert.ok(ledger.exhaustionState().protectedNodes);
    register(mail);
    assert.equal(ui.mounts.length, 1);
    assert.equal(shell("mail").firstChild?.tagName, "UNAVAILABLE");

    if (via === "activation") activate("mail");
    else assert.ok(await dock.focusOrCreateGlobal(mail));
    assert.equal(state.active, "mail");
    assert.equal(ui.mounts.length, 2);
    assert.equal(shell("chat").firstChild, ui.mounts[0]!.input);
    assert.equal(shell("mail").firstChild, ui.mounts[1]!.input);
    assert.equal(ledger.snapshot().protectedResidency.nodes, 2);
    assert.deepEqual(api.writes, []);
  });
}

test("repeated session changes, Dock, Float and close keep DOM, listeners, producers and leases bounded", async t => {
  const { dock, register, ledger, activity, state, doc, ui, observer, observers, drained } = fixture(t);
  register(chat);
  const baseline = listenerCount(doc);
  const nodes = () => ledger.snapshot({ measureDocument: true }).connectedNodes.document;
  assert.equal(nodes(), 1);
  for (let i = 0; i < 24; i++) {
    assert.ok(await dock.createGlobalPanel(chat));
    const view = ui.mounts[i]!;
    view.input.value = "draft";
    view.input.setSelectionRange(1, 2);
    for (const move of [dock.floatGlobal, dock.dockGlobal]) {
      observer(i).emit(true);
      ui.pulse();
      assert.equal(nodes(), 3, "body, one host, one editor");
      assert.equal(listenerCount(doc), baseline + 1);
      assert.equal(listenerCount(view.input), 6);
      assert.equal(ui.subscribers.size, 1);
      assert.equal(observers.size, 1);
      assert.equal(ui.jobs.size, 1);
      assert.equal(activity.snapshot().totals.leases, 1);
      assert.equal(activity.snapshot().totals.activeLeases, 1);
      const protection = ledger.snapshot().protectedResidency;
      assert.equal(protection.leaseCount, 3);
      assert.equal(protection.byReason.docked?.leases, 1);
      assert.equal(protection.byReason.selection?.leases, 1);
      assert.equal(protection.byReason["focus-ime"]?.leases, 1);

      state.epoch++;
      dock.suspend();
      activity.resetSession();
      ledger.resetSession();
      assert.equal(observers.size, 0);
      assert.equal(ui.jobs.size, 0);
      assert.equal(ledger.snapshot().protectedResidency.leaseCount, 3);
      dock.reconcile();
      observer(i).emit(true);
      assert.ok(await move(chat));
      assert.equal(view.disposed, 0);
    }
    observer(i).emit(true);
    assert.ok(await dock.removeGlobalPanel(chat));
    assert.equal(nodes(), 1);
    assert.equal(view.shown, 5);
    drained();
  }
  assert.equal(ui.calls.released, 24);
});
