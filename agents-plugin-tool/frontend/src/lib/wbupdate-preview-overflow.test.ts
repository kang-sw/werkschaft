import test from "node:test";
import assert from "node:assert/strict";
import { isOverflowing, mount, OVERFLOW_ATTR, OWNER } from "./wbupdate-preview-overflow.ts";
import type { ResizeObserverEntryLike, ResizeObserverLike } from "./wbupdate-preview-overflow.ts";
import type { DocumentMutationHub, DocumentMutationSubscription } from "./document-mutation-hub.ts";
import type { LayoutJob, LayoutPhase, LayoutScheduler, LayoutTicket } from "./layout-scheduler.ts";

class FakeEl {
  nodeType = 1;
  id = "";
  classes: Set<string>;
  parentNode: FakeEl | null = null;
  children: FakeEl[] = [];
  attrs = new Map<string, string>();
  isConnected = true;
  private _scrollHeight: number;
  private _clientHeight: number;
  scrollReads = 0;
  clientReads = 0;
  queryCalls = 0;
  matchesCalls = 0;
  attrWrites: Array<{ op: "set" | "remove"; name: string; value?: string; phase: LayoutPhase }> = [];
  getPhase: () => LayoutPhase = () => "";

  constructor(classes: string[], scrollHeight = 80, clientHeight = 80, id = "") {
    this.classes = new Set(classes);
    this._scrollHeight = scrollHeight;
    this._clientHeight = clientHeight;
    this.id = id;
  }
  get scrollHeight(): number {
    this.scrollReads++;
    return this._scrollHeight;
  }
  get clientHeight(): number {
    this.clientReads++;
    return this._clientHeight;
  }
  setHeights(scrollHeight: number, clientHeight: number): void {
    this._scrollHeight = scrollHeight;
    this._clientHeight = clientHeight;
  }
  contains(other: unknown): boolean {
    let cur = other as FakeEl | null;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }
  matches(sel: string): boolean {
    this.matchesCalls++;
    return sel === ".wbupdate-panel-body" && this.classes.has("wbupdate-panel-body");
  }
  closest(sel: string): FakeEl | null {
    let cur: FakeEl | null = this;
    while (cur) {
      if (cur.matches(sel)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }
  append(child: FakeEl): void {
    child.parentNode = this;
    child.setConnected(this.isConnected);
    this.children.push(child);
  }
  detach(child: FakeEl): void {
    const idx = this.children.indexOf(child);
    if (idx >= 0) this.children.splice(idx, 1);
    child.parentNode = null;
    child.setConnected(false);
  }
  setConnected(connected: boolean): void {
    this.isConnected = connected;
    for (const c of this.children) c.setConnected(connected);
  }
  querySelectorAll(sel: string): FakeEl[] {
    this.queryCalls++;
    if (sel !== ".wbupdate-panel-body") throw new Error("unexpected selector " + sel);
    const out: FakeEl[] = [];
    const walk = (node: FakeEl): void => {
      for (const child of node.children) {
        if (child.classes.has("wbupdate-panel-body")) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }
  getAttribute(name: string): string | null {
    return this.attrs.get(name) ?? null;
  }
  setAttribute(name: string, value: string): void {
    this.attrWrites.push({ op: "set", name, value, phase: this.getPhase() });
    this.attrs.set(name, value);
  }
  removeAttribute(name: string): void {
    this.attrWrites.push({ op: "remove", name, phase: this.getPhase() });
    this.attrs.delete(name);
  }
}

class FakeScheduler implements LayoutScheduler {
  reads: Array<{ fn: () => void; job: LayoutJob }> = [];
  writes: Array<{ fn: () => void; job: LayoutJob }> = [];
  cancelledOwners: string[] = [];
  currentPhase: LayoutPhase = "";

  readPhase(fn: () => void, job: LayoutJob): LayoutTicket {
    this.reads.push({ fn, job });
    return {
      queued: true,
      cancel: () => {
        this.reads = this.reads.filter(r => r.fn !== fn);
      },
    };
  }
  writePhase(fn: () => void, job: LayoutJob): LayoutTicket {
    this.writes.push({ fn, job });
    return {
      queued: true,
      cancel: () => {
        this.writes = this.writes.filter(w => w.fn !== fn);
      },
    };
  }
  cancelOwner(owner: string): void {
    this.cancelledOwners.push(owner);
    this.reads = this.reads.filter(r => r.job.owner !== owner);
    this.writes = this.writes.filter(w => w.job.owner !== owner);
  }
  phase(): LayoutPhase {
    return this.currentPhase;
  }
  flushReads(): void {
    const batch = this.reads.splice(0);
    this.currentPhase = "read";
    try {
      for (const item of batch) item.fn();
    } finally {
      this.currentPhase = "";
    }
  }
  flushWrites(): void {
    const batch = this.writes.splice(0);
    this.currentPhase = "write";
    try {
      for (const item of batch) item.fn();
    } finally {
      this.currentPhase = "";
    }
  }
  flushAll(): void {
    this.flushReads();
    this.flushWrites();
  }
}

function createHarness(hidden = false, opts?: { withEntries?: boolean; withConvo?: boolean }) {
  const withEntries = opts?.withEntries ?? true;
  const withConvo = opts?.withConvo ?? true;
  const scheduler = new FakeScheduler();
  const bodyRoot = new FakeEl(["body-root"]);
  const convo = withConvo ? new FakeEl(["convo"], 0, 0, "convo") : null;
  const root = new FakeEl(["r-entries"], 0, 0, "r-entries");
  const convlive = new FakeEl(["r-convlive"], 0, 0, "r-convlive");
  const board = new FakeEl(["r-board"], 0, 0, "r-board");
  if (convo) {
    if (withEntries) convo.append(root);
    convo.append(convlive);
    bodyRoot.append(convo);
  }
  bodyRoot.append(board);
  const docListeners = new Map<string, Set<() => void>>();
  const winListeners = new Map<string, Set<() => void>>();

  const add = (map: Map<string, Set<() => void>>, ev: string, fn: () => void) => {
    let set = map.get(ev);
    if (!set) {
      set = new Set();
      map.set(ev, set);
    }
    set.add(fn);
  };
  const remove = (map: Map<string, Set<() => void>>, ev: string, fn: () => void) => {
    map.get(ev)?.delete(fn);
  };

  let hubSub: DocumentMutationSubscription<Node, MutationRecord> | null = null;
  let subscribeCalls = 0;
  let unsubscribed = false;
  const hub: DocumentMutationHub = {
    version: 1,
    get size() {
      return hubSub ? 1 : 0;
    },
    subscribe(sub) {
      subscribeCalls++;
      hubSub = sub as unknown as DocumentMutationSubscription<Node, MutationRecord>;
      return () => {
        unsubscribed = true;
        hubSub = null;
      };
    },
  };

  const observed = new Set<Element>();
  const unobserved: Element[] = [];
  let roCreated = 0;
  let disconnected = false;
  let roCallback: ((entries: readonly ResizeObserverEntryLike[]) => void) | null = null;
  class FakeRO implements ResizeObserverLike {
    constructor(cb: (entries: readonly ResizeObserverEntryLike[]) => void) {
      roCreated++;
      roCallback = cb;
    }
    observe(target: Element): void {
      observed.add(target);
    }
    unobserve(target: Element): void {
      observed.delete(target);
      unobserved.push(target);
    }
    disconnect(): void {
      disconnected = true;
      observed.clear();
    }
  }

  let isHidden = hidden;
  const win = {
    addEventListener: (ev: string, fn: () => void) => add(winListeners, ev, fn),
    removeEventListener: (ev: string, fn: () => void) => remove(winListeners, ev, fn),
  } as unknown as Window;

  const doc = {
    defaultView: win,
    body: bodyRoot,
    documentElement: bodyRoot,
    get hidden() {
      return isHidden;
    },
    getElementById: (id: string) => {
      if (id === "r-entries") return withEntries && withConvo ? root : null;
      if (id === "convo") return convo;
      if (id === "r-convlive") return withConvo ? convlive : null;
      if (id === "r-board") return board;
      return null;
    },
    querySelectorAll: (sel: string) => bodyRoot.querySelectorAll(sel),
    addEventListener: (ev: string, fn: () => void) => add(docListeners, ev, fn),
    removeEventListener: (ev: string, fn: () => void) => remove(docListeners, ev, fn),
  } as unknown as Document;

  const makeBody = (scrollHeight: number, clientHeight: number): FakeEl => {
    const el = new FakeEl(["wbupdate-panel-body"], scrollHeight, clientHeight);
    el.getPhase = () => scheduler.phase();
    return el;
  };
  const emitMutation = (record: Partial<MutationRecord>): void => {
    if (!hubSub) return;
    const rec = {
      type: "childList",
      target: root as unknown as Node,
      addedNodes: [] as unknown as NodeList,
      removedNodes: [] as unknown as NodeList,
      ...record,
    } as MutationRecord;
    const subRoot = hubSub.root as unknown as FakeEl;
    if (subRoot.contains && !subRoot.contains(rec.target)) return;
    hubSub.callback([rec]);
  };
  const emitResize = (targets: FakeEl[]): void => {
    roCallback?.(targets.map(target => ({ target: target as unknown as Element })));
  };
  const setHidden = (next: boolean): void => {
    isHidden = next;
    for (const fn of docListeners.get("visibilitychange") ?? []) fn();
  };
  const emitPagehide = (): void => {
    for (const fn of winListeners.get("pagehide") ?? []) fn();
  };
  const start = (mountRoot?: Element | null) =>
    mount(doc, {
      window: win,
      scheduler,
      mutationHub: hub,
      ResizeObserver: FakeRO,
      ...(mountRoot !== undefined ? { root: mountRoot } : {}),
    });

  return {
    scheduler,
    bodyRoot,
    convo,
    root,
    convlive,
    board,
    doc,
    win,
    observed,
    unobserved,
    get hubSub() { return hubSub; },
    get subscribeCalls() { return subscribeCalls; },
    get roCreated() { return roCreated; },
    get disconnected() { return disconnected; },
    get unsubscribed() { return unsubscribed; },
    makeBody,
    emitMutation,
    emitResize,
    setHidden,
    emitPagehide,
    start,
  };
}

test("isOverflowing applies 1px subpixel rounding tolerance", () => {
  assert.equal(isOverflowing(81.6, 81.6), false);
  assert.equal(isOverflowing(82.6, 81.6), false);
  assert.equal(isOverflowing(82.61, 81.6), true);
  assert.equal(isOverflowing(100, 80), true);
});

test("1-4 line non-overflowing card (including +1px tolerance) leaves data-overflow unset", (t) => {
  const h = createHarness();
  const exact = h.makeBody(81, 81);
  const subpixel = h.makeBody(82, 81); // +1px tolerance
  h.root.append(exact);
  h.root.append(subpixel);

  const destroy = h.start();
  t.after(destroy);

  assert.equal(exact.scrollReads, 0, "no layout reads synchronously on mount");
  assert.equal(h.scheduler.reads.length, 1, "one coalesced readPhase job");
  h.scheduler.flushAll();

  assert.equal(exact.getAttribute(OVERFLOW_ATTR), null);
  assert.equal(subpixel.getAttribute(OVERFLOW_ATTR), null);
  assert.equal(exact.attrWrites.length, 0);
  assert.equal(subpixel.attrWrites.length, 0);
  assert.equal(h.scheduler.writes.length, 0);
});

test("overflowing card sets data-overflow='1' inside writePhase only", (t) => {
  const h = createHarness();
  const justOver = h.makeBody(83, 81); // +2px over clientHeight
  const tall = h.makeBody(102, 82);
  h.root.append(justOver);
  h.root.append(tall);

  const destroy = h.start();
  t.after(destroy);

  assert.equal(justOver.attrWrites.length, 0);
  h.scheduler.flushReads();
  assert.equal(justOver.scrollReads, 1);
  assert.equal(justOver.clientReads, 1);
  assert.equal(justOver.attrWrites.length, 0, "zero DOM writes during readPhase");
  assert.equal(h.scheduler.writes.length, 1, "writePhase queued after readPhase");

  justOver.scrollReads = 0;
  justOver.clientReads = 0;
  h.scheduler.flushWrites();
  assert.equal(justOver.scrollReads, 0, "zero layout reads during writePhase");
  assert.equal(justOver.clientReads, 0, "zero layout reads during writePhase");
  assert.equal(justOver.getAttribute(OVERFLOW_ATTR), "1");
  assert.equal(justOver.attrWrites[0]?.phase, "write");
  assert.equal(tall.getAttribute(OVERFLOW_ATTR), "1");
});

test("SSE append observes nested preview body and updates data-overflow via scheduler", (t) => {
  const h = createHarness();
  const destroy = h.start();
  t.after(destroy);
  h.scheduler.flushAll();

  const wrap = new FakeEl(["wbupdate-panel-wrap"]);
  const body = h.makeBody(110, 81);
  wrap.append(body);
  h.root.append(wrap);

  h.emitMutation({ addedNodes: [wrap] as unknown as NodeList });
  assert.equal(body.scrollReads, 0, "zero layout reads inside MutationObserver callback");
  assert.equal(h.observed.has(body as unknown as Element), true);

  h.scheduler.flushAll();
  assert.equal(body.getAttribute(OVERFLOW_ATTR), "1");
  assert.equal(body.attrWrites[0]?.phase, "write");
});

test("/history prepend observes new card and updates data-overflow cleanly", (t) => {
  const h = createHarness();
  const destroy = h.start();
  t.after(destroy);
  h.scheduler.flushAll();

  const card = new FakeEl(["wbupdate-pair"]);
  const shortBody = h.makeBody(70, 81);
  const longBody = h.makeBody(120, 81);
  card.append(shortBody);
  card.append(longBody);
  h.root.children.unshift(card);
  card.parentNode = h.root;
  card.setConnected(true);

  h.emitMutation({ addedNodes: [card] as unknown as NodeList });
  assert.equal(shortBody.scrollReads, 0);
  assert.equal(longBody.scrollReads, 0);

  h.scheduler.flushAll();
  assert.equal(shortBody.getAttribute(OVERFLOW_ATTR), null);
  assert.equal(longBody.getAttribute(OVERFLOW_ATTR), "1");
});

test("resize toggles data-overflow on and off cleanly", (t) => {
  const h = createHarness();
  const body = h.makeBody(100, 81);
  h.root.append(body);

  const destroy = h.start();
  t.after(destroy);
  h.scheduler.flushAll();
  assert.equal(body.getAttribute(OVERFLOW_ATTR), "1");

  // Shrink content below threshold -> remove data-overflow.
  body.setHeights(82, 81);
  h.emitResize([body]);
  assert.equal(body.scrollReads, 1, "no read inside ResizeObserver callback");
  h.scheduler.flushAll();
  assert.equal(body.getAttribute(OVERFLOW_ATTR), null);
  assert.equal(body.attrWrites.at(-1)?.op, "remove");
  assert.equal(body.attrWrites.at(-1)?.phase, "write");

  // Grow back above threshold -> restore data-overflow="1".
  body.setHeights(85, 81);
  h.emitResize([body]);
  h.scheduler.flushAll();
  assert.equal(body.getAttribute(OVERFLOW_ATTR), "1");
});

test("detached element removal unobserves and drops references", (t) => {
  const h = createHarness();
  const body = h.makeBody(100, 81);
  h.root.append(body);

  const destroy = h.start();
  t.after(destroy);
  h.scheduler.flushAll();
  assert.equal(h.observed.has(body as unknown as Element), true);

  h.root.detach(body);
  h.emitMutation({ removedNodes: [body] as unknown as NodeList });
  assert.equal(h.observed.has(body as unknown as Element), false);
  assert.equal(h.unobserved.includes(body as unknown as Element), true);

  body.scrollReads = 0;
  h.emitResize([body]);
  h.scheduler.flushAll();
  assert.equal(body.scrollReads, 0, "detached element is never measured again");
});

test("hidden document performs zero reads/flushes and resumes on visibilitychange", (t) => {
  const h = createHarness(true);
  const body = h.makeBody(120, 81);
  h.root.append(body);

  const destroy = h.start();
  t.after(destroy);
  assert.equal(h.scheduler.reads.length, 0, "zero scheduled reads while hidden");
  assert.equal(body.scrollReads, 0, "zero scrollHeight reads while hidden");

  h.emitResize([body]);
  h.emitMutation({ target: body as unknown as Node });
  assert.equal(h.scheduler.reads.length, 0, "mutations and resizes do not schedule while hidden");
  assert.equal(body.scrollReads, 0);

  // Becoming visible schedules and flushes pending dirty elements.
  h.setHidden(false);
  assert.equal(h.scheduler.reads.length, 1);
  h.scheduler.flushAll();
  assert.equal(body.getAttribute(OVERFLOW_ATTR), "1");

  // Tear down cleans up everything.
  destroy();
  assert.equal(h.disconnected, true);
  assert.equal(h.unsubscribed, true);
  assert.equal(h.scheduler.cancelledOwners.includes(OWNER), true);
});

test("pagehide triggers full teardown", () => {
  const h = createHarness();
  const body = h.makeBody(120, 81);
  h.root.append(body);
  h.start();
  h.emitPagehide();
  assert.equal(h.disconnected, true);
  assert.equal(h.unsubscribed, true);
  assert.equal(h.scheduler.cancelledOwners.includes(OWNER), true);
});

test("document without #r-entries or #convo returns no-op handle with zero subscriptions or observers", () => {
  const h = createHarness(false, { withEntries: false, withConvo: false });
  const destroy = h.start();
  assert.equal(h.subscribeCalls, 0, "no hub subscription without conversation container");
  assert.equal(h.roCreated, 0, "no ResizeObserver without conversation container");
  assert.equal(h.scheduler.reads.length, 0);
  destroy();
});

test("subscribes to #r-entries and ignores mutations on #r-board and #r-convlive", (t) => {
  const h = createHarness();
  const destroy = h.start();
  t.after(destroy);
  h.scheduler.flushAll();

  assert.equal(h.hubSub?.root, h.root as unknown as Node, "must subscribe to #r-entries, not body or #convo");

  h.root.queryCalls = 0;
  h.bodyRoot.queryCalls = 0;
  h.convlive.queryCalls = 0;
  h.board.queryCalls = 0;

  const boardBody = h.makeBody(150, 80);
  h.board.append(boardBody);
  h.emitMutation({ target: h.board as unknown as Node, addedNodes: [boardBody] as unknown as NodeList });

  const liveBody = h.makeBody(150, 80);
  h.convlive.append(liveBody);
  h.emitMutation({ target: h.convlive as unknown as Node, addedNodes: [liveBody] as unknown as NodeList });

  assert.equal(h.root.queryCalls, 0);
  assert.equal(h.bodyRoot.queryCalls, 0);
  assert.equal(h.convlive.queryCalls, 0);
  assert.equal(h.board.queryCalls, 0);
  assert.equal(h.scheduler.reads.length, 0);
  assert.equal(boardBody.scrollReads, 0);
  assert.equal(liveBody.scrollReads, 0);
  assert.equal(h.observed.has(boardBody as unknown as Element), false);
  assert.equal(h.observed.has(liveBody as unknown as Element), false);
});

test("falls back to #convo when #r-entries is absent", (t) => {
  const h = createHarness(false, { withEntries: false, withConvo: true });
  const destroy = h.start();
  t.after(destroy);
  assert.equal(h.hubSub?.root, h.convo as unknown as Node);
});

test("hidden-document mutations do zero scans/reads and reconcile added/removed cards on visible", (t) => {
  const h = createHarness(false);
  const removedBody = h.makeBody(120, 81);
  h.root.append(removedBody);

  const destroy = h.start();
  t.after(destroy);
  h.scheduler.flushAll();
  assert.equal(removedBody.getAttribute(OVERFLOW_ATTR), "1");
  assert.equal(h.observed.has(removedBody as unknown as Element), true);

  // Hide document, remove old card, add new overflowing card, emit mutations.
  h.setHidden(true);
  h.root.queryCalls = 0;
  h.bodyRoot.queryCalls = 0;
  removedBody.matchesCalls = 0;
  removedBody.scrollReads = 0;
  removedBody.clientReads = 0;

  h.root.detach(removedBody);
  const addedWrap = new FakeEl(["wbupdate-panel-wrap"]);
  const addedBody = h.makeBody(140, 81);
  addedWrap.append(addedBody);
  h.root.append(addedWrap);

  h.emitMutation({ removedNodes: [removedBody] as unknown as NodeList });
  h.emitMutation({ addedNodes: [addedWrap] as unknown as NodeList });

  assert.equal(h.root.queryCalls, 0, "zero querySelectorAll while hidden");
  assert.equal(h.bodyRoot.queryCalls, 0, "zero document querySelectorAll while hidden");
  assert.equal(removedBody.matchesCalls, 0, "zero matches calls while hidden");
  assert.equal(addedWrap.queryCalls, 0, "zero subtree scans while hidden");
  assert.equal(addedBody.scrollReads, 0, "zero scrollHeight reads while hidden");
  assert.equal(addedBody.clientReads, 0, "zero clientHeight reads while hidden");
  assert.equal(h.scheduler.reads.length, 0, "zero scheduled reads while hidden");

  // Returning to visible reconciles removed & added cards and schedules one readPhase.
  h.setHidden(false);
  assert.equal(h.observed.has(removedBody as unknown as Element), false);
  assert.equal(h.unobserved.includes(removedBody as unknown as Element), true);
  assert.equal(h.observed.has(addedBody as unknown as Element), true);
  assert.equal(h.scheduler.reads.length, 1);

  h.scheduler.flushAll();
  assert.equal(addedBody.getAttribute(OVERFLOW_ATTR), "1");
});

test("non-element added and removed nodes are skipped without scanning", (t) => {
  const h = createHarness();
  const destroy = h.start();
  t.after(destroy);
  h.scheduler.flushAll();

  let called = 0;
  const makeNonElement = (nodeType: number): Node => ({
    nodeType,
    matches: () => { called++; return false; },
    querySelectorAll: () => { called++; return []; },
  }) as unknown as Node;

  h.emitMutation({
    addedNodes: [makeNonElement(3), makeNonElement(8)] as unknown as NodeList,
    removedNodes: [makeNonElement(3), makeNonElement(8)] as unknown as NodeList,
  });

  assert.equal(called, 0, "non-element nodes must never invoke matches or querySelectorAll");
  assert.equal(h.scheduler.reads.length, 0);
});
