import { test } from "node:test";
import assert from "node:assert/strict";
import { bindLiveProducers, classifyHoverZone, computeScrollVelocity, createLiveSignals } from "./live-signals.ts";
import type { LiveProducerCompanion, LiveProducerStage } from "./live-signals.ts";
import type { StateMachineEvent } from "./types.ts";

import type { LayoutScheduler, LayoutJob } from "../layout-scheduler.ts";

type Listener = (ev: Event) => void;

class FakeEmitter {
  listeners = new Map<string, Set<Listener>>();
  addEventListener(type: string, fn: Listener): void {
    let set = this.listeners.get(type);
    if (!set) { set = new Set(); this.listeners.set(type, set); }
    set.add(fn);
  }
  removeEventListener(type: string, fn: Listener): void {
    this.listeners.get(type)?.delete(fn);
  }
  dispatch(type: string, ev: Record<string, unknown> = {}): void {
    const list = this.listeners.get(type);
    if (!list) return;
    for (const fn of [...list]) fn(ev as unknown as Event);
  }
  listenerCount(): number {
    let n = 0;
    for (const set of this.listeners.values()) n += set.size;
    return n;
  }
}

class FakeScheduler implements LayoutScheduler {
  jobs = new Map<string, () => void>();
  readPhase(fn: () => void, job: LayoutJob) {
    const key = job.owner + "/" + job.key;
    this.jobs.set(key, fn);
    return { queued: true, cancel: () => { this.jobs.delete(key); } };
  }
  writePhase = this.readPhase;
  cancelOwner(owner: string): void {
    for (const key of this.jobs.keys()) if (key.startsWith(owner + "/")) this.jobs.delete(key);
  }
  phase(): "read" | "" { return this.reading ? "read" : ""; }
  reading = false;
  flush(): void {
    const jobs = [...this.jobs.values()];
    this.jobs.clear();
    this.reading = true;
    try { for (const fn of jobs) fn(); } finally { this.reading = false; }
  }
}

class FakeNode extends FakeEmitter {
  tagName: string;
  attrs = new Map<string, string>();
  dataset: Record<string, string> = {};
  scrollTop = 0;
  open = false;
  matchesSet = new Set<string>();
  children: FakeNode[] = [];

  constructor(tag: string, matches: string[] = []) {
    super();
    this.tagName = tag.toUpperCase();
    for (const m of matches) this.matchesSet.add(m);
  }
  setAttribute(k: string, v: string): void {
    this.attrs.set(k, v);
    if (k === "open") this.open = true;
    if (k === "data-companion-window-mode") this.dataset.companionWindowMode = v;
  }
  removeAttribute(k: string): void {
    this.attrs.delete(k);
    if (k === "open") this.open = false;
    if (k === "data-companion-window-mode") delete this.dataset.companionWindowMode;
  }
  getAttribute(k: string): string | null { return this.attrs.get(k) ?? null; }
  hasAttribute(k: string): boolean { return this.attrs.has(k); }
  contains(other: unknown): boolean {
    return other === this || this.children.some(c => c.contains(other));
  }
  closest(selector: string): FakeNode | null {
    for (const part of selector.split(",").map(s => s.trim())) {
      if (this.matchesSet.has(part)) return this;
    }
    return null;
  }
}

class FakeDoc extends FakeEmitter {
  hidden = false;
  focused = true;
  activeElement: FakeNode | null = null;
  documentElement = new FakeNode("html");
  scrollingElement = new FakeNode("html");
  byId = new Map<string, FakeNode>();
  hasFocus(): boolean { return this.focused; }
  getElementById(id: string): FakeNode | null { return this.byId.get(id) ?? null; }
}

class FakeMutationObserver {
  static instances: FakeMutationObserver[] = [];
  cb: MutationCallback;
  observed: Array<{ target: unknown; opts: MutationObserverInit }> = [];
  disconnected = false;
  constructor(cb: MutationCallback) {
    this.cb = cb;
    FakeMutationObserver.instances.push(this);
  }
  observe(target: Node, opts: MutationObserverInit): void {
    this.observed.push({ target, opts });
  }
  disconnect(): void {
    this.disconnected = true;
  }
  trigger(): void {
    if (!this.disconnected) this.cb([], this as unknown as MutationObserver);
  }
}

test("bindLiveProducers hydrates silently, tracks focus/route/hover/scroll/click/away, syncs visibility, uses zero timers, and cleans up", () => {
  FakeMutationObserver.instances = [];
  const doc = new FakeDoc();
  const settingsEl = new FakeNode("dialog");
  doc.byId.set("workflow-settings", settingsEl);

  const frameDoc = new FakeDoc();
  const frameGrid = new FakeNode("div");
  frameGrid.setAttribute("data-tab", "convo");
  frameDoc.byId.set("grid", frameGrid);

  const frameEl = Object.assign(new FakeNode("iframe"), { contentDocument: frameDoc });

  const rail = new FakeNode("aside", ["#rail"]);
  rail.setAttribute("data-companion-window-mode", "menu-slot");
  const stageNode = new FakeNode("div", [".ws-companion"]);
  const charNode = new FakeNode("div", [".ws-companion-character"]);
  stageNode.children.push(charNode);
  const composerNode = new FakeNode("div", ["#composer"]);
  const boardNode = new FakeNode("div", ["#r-board"]);
  const emptyNode = new FakeNode("div");

  const scheduler = new FakeScheduler();
  const win = Object.assign(new FakeEmitter(), {
    wsLayoutScheduler: scheduler,
    location: { pathname: "/s/demo" },
    WsWeatherFeed: { getSnapshot: () => ({ adapted: { weather: "rain", coverage: 0.7, precipIntensity: 0.5 } }) },
    WsCompanionMessenger: { isOpen: () => true },
  });

  const events: StateMachineEvent[] = [];
  let nowMs = 1000;
  const signals = createLiveSignals(ev => events.push(ev), () => nowMs);
  let syncVisCalls = 0;
  let awayCb: ((away: boolean) => void) | null = null;
  let awayUnsubbed = false;

  const C: LiveProducerCompanion = {
    stateMachine: {
      reportMetadata(patch) {
        for (const [topic, data] of Object.entries(patch)) signals.report(topic, data);
      },
      reportSignal(kind, payload) {
        return signals.event(kind, payload);
      },
      syncVisibility() {
        syncVisCalls++;
      },
    },
    focus: {
      away: () => false,
      subscribe(fn) {
        awayCb = fn;
        return () => { awayUnsubbed = true; };
      },
    },
  };

  const S: LiveProducerStage = {
    doc: doc as unknown as Document,
    rail: rail as unknown as HTMLElement,
    node: stageNode as unknown as HTMLElement,
    frameElement: frameEl as unknown as HTMLIFrameElement,
    currentConfig: { windowMode: "menu-slot", stageScene: "ocean", stageSceneTod: "golden" },
    unreadCount: 2,
  };

  // Spy on timers to guarantee bindLiveProducers allocates zero timers.
  const origSetTimeout = globalThis.setTimeout;
  const origSetInterval = globalThis.setInterval;
  let timersCreated = 0;
  globalThis.setTimeout = ((..._args: unknown[]) => { timersCreated++; return 0 as unknown as ReturnType<typeof setTimeout>; }) as typeof setTimeout;
  globalThis.setInterval = ((..._args: unknown[]) => { timersCreated++; return 0 as unknown as ReturnType<typeof setInterval>; }) as typeof setInterval;

  let cleanup!: () => void;
  try {
    cleanup = bindLiveProducers(C, S, {
      document: doc as unknown as Document,
      window: win as unknown as Window,
      now: () => nowMs,
      MutationObserver: FakeMutationObserver as unknown as typeof MutationObserver,
    });

    // Silent initial hydration: real ctx values populated with 0 startup events.
    assert.equal(events.length, 0);
    assert.equal(syncVisCalls, 1);
    const snap = signals.context();
    assert.equal(snap.ui.routeKind, "convo");
    assert.equal(snap.ui.windowMode, "menu-slot");
    assert.equal(snap.ui.focused, true);
    assert.equal(snap.ui.visible, true);
    assert.equal(snap.ui.away, false);
    assert.equal(snap.scenery.sceneKind, "ocean");
    assert.equal(snap.scenery.weatherKind, "rain");
    assert.equal(snap.scenery.timeOfDayPreset, "golden");
    assert.equal(snap.messenger.open, true);
    assert.equal(snap.messenger.unreadCount, 2);

    // Blur into focused iframe keeps focused=true; real blur sets focused=false.
    doc.activeElement = frameEl;
    win.dispatch("blur");
    assert.equal(events.length, 0);

    doc.activeElement = null;
    doc.focused = false;
    win.dispatch("blur");
    assert.equal(events.at(-1)?.kind, "ui:focus_change");
    assert.deepEqual(events.at(-1)?.payload, { focused: false });

    // Focus back via ws-shell-focus and visibilitychange.
    doc.focused = true;
    doc.dispatch("ws-shell-focus");
    assert.deepEqual(events.at(-1)?.payload, { focused: true });

    doc.hidden = true;
    doc.dispatch("visibilitychange");
    assert.equal(signals.context().ui.visible, false);
    assert.equal(signals.context().ui.focused, false);

    doc.hidden = false;
    doc.focused = true;
    doc.dispatch("visibilitychange");
    assert.equal(signals.context().ui.visible, true);
    assert.equal(signals.context().ui.focused, true);

    // Route precedence & transitions: tab -> overview -> settings -> studio.
    frameGrid.setAttribute("data-tab", "board");
    FakeMutationObserver.instances[1]!.trigger();
    assert.deepEqual(events.at(-1), { kind: "ui:route_change", atMs: 1000, payload: { routeKind: "board" } });

    frameDoc.documentElement.setAttribute("data-overview", "1");
    doc.dispatch("ws-shell-route");
    assert.deepEqual(events.at(-1), { kind: "ui:route_change", atMs: 1000, payload: { routeKind: "overview" } });

    settingsEl.setAttribute("open", "");
    FakeMutationObserver.instances[0]!.trigger();
    assert.deepEqual(events.at(-1), { kind: "ui:route_change", atMs: 1000, payload: { routeKind: "settings" } });

    win.location.pathname = "/companion/studio/my-pack";
    win.dispatch("popstate");
    assert.deepEqual(events.at(-1), { kind: "ui:route_change", atMs: 1000, payload: { routeKind: "studio" } });

    // Hover classification across zones + pointerleave -> none.
    doc.dispatch("pointerover", { target: stageNode });
    assert.deepEqual(events.at(-1)?.payload, { hover: "stage", action: "hover" });
    frameDoc.dispatch("pointerover", { target: composerNode });
    assert.deepEqual(events.at(-1)?.payload, { hover: "composer", action: "hover" });
    frameDoc.dispatch("pointerover", { target: boardNode });
    assert.deepEqual(events.at(-1)?.payload, { hover: "whiteboard", action: "hover" });
    doc.dispatch("pointerover", { target: rail });
    assert.deepEqual(events.at(-1)?.payload, { hover: "rail", action: "hover" });
    doc.dispatch("pointerover", { target: emptyNode });
    assert.deepEqual(events.at(-1)?.payload, { hover: "none", action: "hover" });
    doc.dispatch("pointerover", { target: stageNode });
    doc.documentElement.dispatch("pointerleave");
    assert.deepEqual(events.at(-1)?.payload, { hover: "none", action: "hover" });

    // Stage click emits click, while character click is excluded (knockBody owns poke).
    const beforeClick = events.length;
    stageNode.dispatch("click", { target: charNode });
    assert.equal(events.length, beforeClick);
    stageNode.dispatch("click", { target: stageNode });
    assert.deepEqual(events.at(-1)?.payload, { hover: "stage", action: "click" });

    // Scroll velocity buckets + scrollend reset to 0, zero timers.
    const scroller = new FakeNode("div");
    scroller.scrollTop = 100;
    frameDoc.dispatch("scroll", { target: scroller });
    scheduler.flush();
    nowMs += 50;
    scroller.scrollTop = 180; // +80px in 50ms = 1600 px/s -> 40 bucket
    frameDoc.dispatch("scroll", { target: scroller });
    scheduler.flush();
    assert.deepEqual(events.at(-1), { kind: "ui:scroll", atMs: 1050, payload: { scrollVelocity: 40 } });

    frameDoc.dispatch("scrollend", { target: scroller });
    scheduler.flush();
    assert.deepEqual(events.at(-1), { kind: "ui:scroll", atMs: 1050, payload: { scrollVelocity: 0 } });

    // Away reporter updates ctx.ui.away and syncs visibility.
    const visBeforeAway = syncVisCalls;
    const triggerAway = awayCb as ((away: boolean) => void) | null;
    triggerAway?.(true);
    assert.equal(signals.context().ui.away, true);
    assert.ok(syncVisCalls > visBeforeAway);

    // Zero timers created across the entire lifecycle.
    assert.equal(timersCreated, 0);
  } finally {
    globalThis.setTimeout = origSetTimeout;
    globalThis.setInterval = origSetInterval;
  }

  // Cleanup unsubscribes every listener and disconnects observers.
  const countBeforeCleanup = events.length;
  cleanup();
  assert.equal(awayUnsubbed, true);
  assert.equal(doc.listenerCount(), 0);
  assert.equal(win.listenerCount(), 0);
  assert.equal(frameDoc.listenerCount(), 0);
  assert.equal(stageNode.listenerCount(), 0);
  assert.equal(FakeMutationObserver.instances.every(o => o.disconnected), true);

  win.dispatch("blur");
  stageNode.dispatch("click", { target: stageNode });
  assert.equal(events.length, countBeforeCleanup);
});

test("bindLiveProducers initial hydration preserves pre-queued scenery and windowMode when stage config is absent", () => {
  const doc = new FakeDoc();
  const win = Object.assign(new FakeEmitter(), { location: { pathname: "/" } });
  const events: StateMachineEvent[] = [];
  const signals = createLiveSignals(ev => events.push(ev), () => 100);
  signals.report("ui", { windowMode: "scene-front" }, { silent: true });
  signals.report("scenery", { sceneKind: "forest", weatherKind: "snow", cloudCover: 0.9, precipitation: 0.4, timeOfDayPreset: "blue" }, { silent: true });

  const stop = bindLiveProducers({
    stateMachine: {
      reportMetadata(patch) {
        for (const [topic, data] of Object.entries(patch)) signals.report(topic, data);
      },
    },
  }, { doc: doc as unknown as Document }, {
    document: doc as unknown as Document,
    window: win as unknown as Window,
  });
  stop();

  assert.equal(events.length, 0);
  assert.equal(signals.context().ui.windowMode, "scene-front");
  assert.deepEqual(signals.context().scenery, {
    sceneKind: "forest", weatherKind: "snow", cloudCover: 0.9, precipitation: 0.4, timeOfDayPreset: "blue",
  });
});

test("classifyHoverZone and computeScrollVelocity handle edge inputs safely", () => {
  assert.equal(classifyHoverZone(null), "none");
  assert.equal(classifyHoverZone(undefined), "none");
  assert.equal(computeScrollVelocity(0, 100, 50, 100), 0);
  assert.equal(computeScrollVelocity(0, 100, 50, 700), 0);
  assert.equal(computeScrollVelocity(100, 100, 60, 150), -20);
});


test("scroll samples coalesce per target, retain event time, and cancel on frame unbind/dispose", () => {
  const doc = new FakeDoc();
  const frameDoc = new FakeDoc();
  const scheduler = new FakeScheduler();
  const frameScheduler = new FakeScheduler();
  Object.assign(frameDoc, { defaultView: { wsLayoutScheduler: frameScheduler } });
  const win = Object.assign(new FakeEmitter(), { wsLayoutScheduler: scheduler });
  const S = { frameElement: { contentDocument: frameDoc } } as unknown as LiveProducerStage;
  let at = 100;
  const velocities: unknown[] = [];
  const stop = bindLiveProducers({ stateMachine: { reportMetadata(p) {
    const ui = p.ui as Record<string, unknown>;
    if (ui && !ui.silent && "scrollVelocity" in ui) velocities.push(ui.scrollVelocity);
  } } }, S, { document: doc as unknown as Document, window: win as unknown as Window, now: () => at });
  let top = 100;
  let reads = 0;
  const target = { get scrollTop() { assert.equal(scheduler.phase(), "read"); reads++; return top; } };
  doc.dispatch("scroll", { target });
  doc.dispatch("scroll", { target });
  assert.equal(reads, 0);
  assert.equal(scheduler.jobs.size, 1);
  scheduler.flush();
  assert.equal(reads, 1);
  at = 150; top = 180;
  doc.dispatch("scroll", { target });
  at = 200;
  scheduler.flush();
  assert.deepEqual(velocities, [computeScrollVelocity(100, 100, 180, 150)]);
  doc.dispatch("scrollend", { target });
  scheduler.flush();
  assert.deepEqual(velocities, [40, 0]);
  at = 250; top = 260;
  doc.dispatch("scroll", { target });
  at = 260;
  doc.dispatch("scrollend", { target });
  assert.equal(scheduler.jobs.size, 1);
  scheduler.flush();
  assert.deepEqual(velocities, [40, 0, computeScrollVelocity(180, 200, 260, 250), 0]);
  doc.hidden = true;
  doc.dispatch("scroll", { target });
  assert.equal(scheduler.jobs.size, 0);
  doc.hidden = false;
  frameDoc.dispatch("scroll", { target: { scrollTop: 1 } });
  assert.equal(frameScheduler.jobs.size, 1);
  S.frameElement = null;
  doc.dispatch("ws-shell-route");
  assert.equal(frameScheduler.jobs.size, 0);
  doc.dispatch("scroll", { target });
  stop();
  assert.equal(scheduler.jobs.size, 0);
});

test("hidden scrollend resets without geometry or stale velocity, including hide before flush", () => {
  for (const hideBeforeEnd of [true, false]) {
    const doc = new FakeDoc();
    const scheduler = new FakeScheduler();
    const win = Object.assign(new FakeEmitter(), { wsLayoutScheduler: scheduler });
    let at = 100, top = 10, reads = 0;
    const velocities: unknown[] = [];
    const target = { get scrollTop() { assert.equal(doc.hidden, false); reads++; return top; } };
    const stop = bindLiveProducers({stateMachine: {reportMetadata(p) {
      const ui = p.ui as Record<string, unknown>;
      if (ui && !ui.silent && "scrollVelocity" in ui) velocities.push(ui.scrollVelocity);
    }}}, null, {document: doc as unknown as Document, window: win as unknown as Window, now: () => at});
    doc.dispatch("scroll", {target}); scheduler.flush();
    at = 150; top = 90;
    doc.dispatch("scroll", {target}); scheduler.flush();
    assert.deepEqual(velocities, [40]);
    at = 200; top = 170;
    doc.dispatch("scroll", {target});
    if (hideBeforeEnd) doc.hidden = true;
    doc.dispatch("scrollend", {target});
    doc.hidden = true;
    scheduler.flush();
    assert.deepEqual(velocities, [40, 0]);
    assert.equal(reads, 2);
    doc.hidden = false;
    at = 250;
    doc.dispatch("scroll", {target}); scheduler.flush();
    assert.deepEqual(velocities, [40, 0], "resume establishes a fresh baseline");
    stop();
  }
});
