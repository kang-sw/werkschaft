import test from "node:test";
import assert from "node:assert/strict";
import { HOVER_OPEN_DELAY_MS, mount } from "./context-bar-morph.ts";
import { SESSION_USAGE_OPEN_EVENT } from "./session-usage-events.ts";
import { TestDocument, TestElement, type TestEvent } from "../ws-view/test-dom.ts";

class FakeElement extends TestElement {
  dataset: Record<string, string> = {};
  focusVisible = false;
  constructor(tag: string, doc: TestDocument, attrs: Record<string, string> = {}) {
    super(tag, doc, attrs);
    Object.assign(this.style, {
      setProperty: (name: string, value: string) => { (this.style as Record<string, unknown>)[name] = value; },
    });
  }
  override get classList(): {
    contains: (name: string) => boolean;
    remove: (name: string) => void;
    add: (name: string) => void;
    toggle: (name: string, force?: boolean) => boolean;
  } {
    const has = (name: string): boolean => this.className.split(/\s+/).includes(name);
    const set = (name: string, on: boolean): void => {
      const names = this.className.split(/\s+/).filter(Boolean);
      if (on) {
        if (!names.includes(name)) names.push(name);
      } else {
        const i = names.indexOf(name);
        if (i >= 0) names.splice(i, 1);
      }
      this.className = names.join(" ");
    };
    return {
      contains: has,
      remove: (name) => set(name, false),
      add: (name) => set(name, true),
      toggle: (name, force) => {
        const on = force === undefined ? !has(name) : force;
        set(name, on);
        return on;
      },
    };
  }
  override matches(selector: string): boolean {
    if (selector === ":focus-visible") return this.focusVisible;
    return super.matches(selector);
  }
  getContext(): null { return null; }
}

class FakeDocument extends TestDocument {
  documentElement: FakeElement;
  readyState = "complete";
  activeElement: FakeElement | null = null;
  dispatched: Array<{ type: string; detail: unknown }> = [];
  constructor() {
    super();
    this.documentElement = new FakeElement("html", this);
  }
  override createElement(tag: string): FakeElement { return new FakeElement(tag, this); }
  createElementNS(_ns: string, tag: string): FakeElement { return new FakeElement(tag, this); }
  getElementById(id: string): FakeElement | null {
    const find = (node: TestElement): FakeElement | null => {
      if (node.getAttribute("id") === id) return node as FakeElement;
      for (const child of node.children) {
        const hit = find(child);
        if (hit) return hit;
      }
      return null;
    };
    return find(this);
  }
  dispatchEvent(event: { type: string; detail?: unknown }): boolean {
    this.dispatched.push({ type: event.type, detail: event.detail });
    const listeners = this.listeners.get(event.type);
    if (listeners) for (const listener of [...listeners]) listener(event as unknown as TestEvent);
    return true;
  }
}

class FakeTimers {
  private now = 0;
  private nextId = 1;
  private pending = new Map<number, { fn: () => void; due: number }>();
  setTimeout(fn: () => void, ms = 0): number {
    const id = this.nextId++;
    this.pending.set(id, { fn, due: this.now + ms });
    return id;
  }
  clearTimeout(id: number): void { this.pending.delete(id); }
  advance(ms: number): void {
    const target = this.now + ms;
    for (;;) {
      let nextId: number | null = null;
      let nextDue = Infinity;
      for (const [id, entry] of this.pending) {
        if (entry.due <= target && entry.due < nextDue) {
          nextId = id;
          nextDue = entry.due;
        }
      }
      if (nextId === null) break;
      const entry = this.pending.get(nextId)!;
      this.pending.delete(nextId);
      this.now = entry.due;
      entry.fn();
    }
    this.now = target;
  }
  get count(): number { return this.pending.size; }
}

function createRow(doc: FakeDocument): { row: FakeElement; ctx: FakeElement; child: FakeElement } {
  const row = doc.createElement("div");
  row.className = "sb-top";
  row.setAttribute("data-reply-id", "sess-1");
  Object.assign(row.dataset, { pct: "47%", tokens: "1,000 / 2,000", used: "1000", track: "2000", soft: "1500", fill: "50" });
  const ctx = doc.createElement("div");
  ctx.className = "sb-ctx";
  ctx.clientWidth = 600;
  const child = doc.createElement("span");
  child.className = "sb-pct";
  ctx.appendChild(child);
  row.appendChild(ctx);
  return { row, ctx, child };
}

function makeEnv() {
  const doc = new FakeDocument();
  const timers = new FakeTimers();
  const observers: Array<{ notify(target: TestElement): void }> = [];
  const rafs = new Map<number, (t: number) => void>();
  let nextRaf = 1;

  class FakeMutationObserver {
    private targets = new Set<TestElement>();
    private callback: () => void;
    constructor(cb: () => void) {
      this.callback = cb;
      observers.push(this);
    }
    observe(target: TestElement): void { this.targets.add(target); }
    disconnect(): void { this.targets.clear(); }
    notify(target: TestElement): void { if (this.targets.has(target)) this.callback(); }
  }

  const view = {
    Element: TestElement,
    Node: TestElement,
    HTMLElement: TestElement,
    MutationObserver: FakeMutationObserver,
    setTimeout(fn: () => void, ms?: number): number { return timers.setTimeout(fn, ms); },
    clearTimeout(id: number): void { timers.clearTimeout(id); },
    requestAnimationFrame(cb: (t: number) => void): number {
      const id = nextRaf++;
      rafs.set(id, cb);
      return id;
    },
    cancelAnimationFrame(id: number): void { rafs.delete(id); },
  };
  Object.assign(doc, { defaultView: view });

  const region = doc.createElement("section");
  region.setAttribute("id", "r-ctx");
  const { row, ctx, child } = createRow(doc);
  region.appendChild(row);
  doc.body.appendChild(region);

  const cleanup = mount(doc as unknown as Document);
  return {
    doc,
    timers,
    region,
    row,
    ctx,
    child,
    createRow: () => createRow(doc),
    notify(target: TestElement): void { for (const observer of [...observers]) observer.notify(target); },
    cleanup,
  };
}

test("hover opens after HOVER_OPEN_DELAY_MS, not before", (t) => {
  assert.equal(HOVER_OPEN_DELAY_MS, 1000);
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  assert.equal(env.timers.count, 1);
  env.timers.advance(999);
  assert.equal(env.region.classList.contains("sb-open"), false);
  env.timers.advance(1);
  assert.equal(env.region.classList.contains("sb-open"), true);
  assert.equal(env.timers.count, 0);
});

test("moving across child elements inside the row does not reset or cancel the timer", (t) => {
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  env.timers.advance(500);
  env.doc.emit("mouseover", { target: env.child });
  env.doc.emit("mouseout", { target: env.ctx, relatedTarget: env.child });
  env.doc.emit("mouseout", { target: env.child, relatedTarget: env.ctx });
  env.doc.emit("mouseover", { target: env.ctx });
  env.timers.advance(499);
  assert.equal(env.region.classList.contains("sb-open"), false);
  assert.equal(env.timers.count, 1);
  env.timers.advance(1);
  assert.equal(env.region.classList.contains("sb-open"), true);
});

test("leaving before the delay elapses cancels the pending open", (t) => {
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  env.timers.advance(400);
  env.doc.emit("mouseout", { target: env.child, relatedTarget: null });
  assert.equal(env.timers.count, 0);
  env.timers.advance(2000);
  assert.equal(env.region.classList.contains("sb-open"), false);
});

test("leaving while already open closes immediately", (t) => {
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  env.timers.advance(1000);
  assert.equal(env.region.classList.contains("sb-open"), true);
  env.doc.emit("mouseout", { target: env.child, relatedTarget: null });
  assert.equal(env.region.classList.contains("sb-open"), false);
});

test("clicking before the delay dispatches immediately and cancels the pending timer", (t) => {
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  env.timers.advance(300);
  env.doc.emit("click", { target: env.ctx });
  assert.equal(env.timers.count, 0);
  assert.deepEqual(env.doc.dispatched, [{ type: SESSION_USAGE_OPEN_EVENT, detail: { replyId: "sess-1" } }]);
  env.timers.advance(2000);
  assert.equal(env.region.classList.contains("sb-open"), false);
});

test("keyboard :focus-visible opens immediately and cancels a pending hover timer", (t) => {
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  env.timers.advance(250);
  env.ctx.focusVisible = true;
  env.doc.emit("focusin", { target: env.ctx });
  assert.equal(env.region.classList.contains("sb-open"), true);
  assert.equal(env.timers.count, 0);
  env.timers.advance(2000);
  assert.equal(env.region.classList.contains("sb-open"), true);
});

test("compact mode never schedules or opens the hover reveal and cancels a pending timer", (t) => {
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  assert.equal(env.timers.count, 1);
  env.doc.documentElement.setAttribute("data-compact", "1");
  env.notify(env.doc.documentElement);
  assert.equal(env.timers.count, 0);
  env.timers.advance(2000);
  assert.equal(env.region.classList.contains("sb-open"), false);

  env.doc.emit("mouseout", { target: env.child, relatedTarget: null });
  env.doc.emit("mouseover", { target: env.row });
  assert.equal(env.timers.count, 0);
  env.timers.advance(2000);
  assert.equal(env.region.classList.contains("sb-open"), false);
});

test("SSE swap while open keeps the bar open immediately without re-waiting", (t) => {
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  env.timers.advance(1000);
  assert.equal(env.region.classList.contains("sb-open"), true);

  env.region.removeChild(env.row);
  const next = env.createRow();
  env.region.appendChild(next.row);
  env.notify(env.region);
  assert.equal(env.region.classList.contains("sb-open"), true);
  assert.equal(env.region.classList.contains("sb-instant"), true);
  assert.equal(env.timers.count, 0);
});

test("cleanup cancels a pending hover timer cleanly", (t) => {
  const env = makeEnv();
  t.after(env.cleanup);
  env.doc.emit("mouseover", { target: env.row });
  assert.equal(env.timers.count, 1);
  env.cleanup();
  assert.equal(env.timers.count, 0);
  env.timers.advance(2000);
  assert.equal(env.region.classList.contains("sb-open"), false);
});
