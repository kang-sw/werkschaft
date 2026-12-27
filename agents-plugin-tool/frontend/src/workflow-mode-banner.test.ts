import assert from "node:assert/strict";
import test from "node:test";
import { createRequire } from "node:module";
import {
  createWorkflowModeBanner,
  workflowModeApplyBody,
  workflowModeBannerView,
  workflowModeStateFromHead,
  type WorkflowModeApplyDone,
  type WorkflowModeApplyResult,
  type WorkflowModeBannerHost,
  type WorkflowModeBannerState,
} from "./workflow-mode-banner.ts";
import type { LayoutJob, LayoutPhase, LayoutScheduler, LayoutTicket } from "./lib/layout-scheduler.ts";

const require = createRequire(import.meta.url);
const fixture = require("../../internal/wsdashboard/testdata/session-controls-fixture.cjs");

/** Listener list plus dispatch, enough for the real hold-confirm.js. */
class FakeTarget {
  private readonly handlers = new Map<string, Array<(e: any) => void>>();
  addEventListener(type: string, fn: (e: any) => void): void {
    this.handlers.set(type, [...(this.handlers.get(type) ?? []), fn]);
  }
  removeEventListener(type: string, fn: (e: any) => void): void {
    this.handlers.set(type, (this.handlers.get(type) ?? []).filter((item) => item !== fn));
  }
  emit(type: string, event: any): void {
    for (const fn of [...(this.handlers.get(type) ?? [])]) fn(event);
  }
}

function fakeEvent(target: unknown, props: Record<string, unknown> = {}) {
  const event = {
    target,
    button: 0,
    isPrimary: true,
    pointerId: 1,
    defaultPrevented: false,
    stopped: false,
    ...props,
    preventDefault() {
      event.defaultPrevented = true;
    },
    stopPropagation() {
      event.stopped = true;
    },
    stopImmediatePropagation() {
      event.stopped = true;
    },
  };
  return event;
}

class FakeScheduler implements LayoutScheduler {
  readonly reads: Array<{ fn: () => void; job: LayoutJob }> = [];
  readonly writes: Array<{ fn: () => void; job: LayoutJob }> = [];
  readonly cancelledOwners: string[] = [];
  private currentPhase: LayoutPhase = "";
  private maxGen = new Map<string, number>();

  private enqueue(
    queue: Array<{ fn: () => void; job: LayoutJob }>,
    fn: () => void,
    job: LayoutJob,
  ): LayoutTicket {
    const k = `${job.owner}\0${job.key}`;
    const prev = this.maxGen.get(k) ?? -Infinity;
    if (job.gen !== undefined && job.gen < prev) {
      return { queued: false, cancel() {} };
    }
    if (job.gen !== undefined) this.maxGen.set(k, job.gen);
    for (let i = queue.length - 1; i >= 0; i--) {
      const q = queue[i];
      if (q && q.job.owner === job.owner && q.job.key === job.key) {
        queue.splice(i, 1);
      }
    }
    const entry = { fn, job };
    queue.push(entry);
    return {
      queued: true,
      cancel() {
        const idx = queue.indexOf(entry);
        if (idx >= 0) queue.splice(idx, 1);
      },
    };
  }

  readPhase(fn: () => void, job: LayoutJob): LayoutTicket {
    return this.enqueue(this.reads, fn, job);
  }

  writePhase(fn: () => void, job: LayoutJob): LayoutTicket {
    return this.enqueue(this.writes, fn, job);
  }

  cancelOwner(owner: string): void {
    this.cancelledOwners.push(owner);
    for (const q of [this.reads, this.writes]) {
      for (let i = q.length - 1; i >= 0; i--) {
        if (q[i]?.job.owner === owner) q.splice(i, 1);
      }
    }
  }

  phase(): LayoutPhase {
    return this.currentPhase;
  }

  drain(): void {
    for (let guard = 0; guard < 8 && (this.reads.length > 0 || this.writes.length > 0); guard++) {
      const r = this.reads.splice(0, this.reads.length);
      this.currentPhase = "read";
      try {
        for (const item of r) item.fn();
      } finally {
        this.currentPhase = "";
      }
      const w = this.writes.splice(0, this.writes.length);
      this.currentPhase = "write";
      try {
        for (const item of w) item.fn();
      } finally {
        this.currentPhase = "";
      }
    }
  }
}

class FakeElement {
  readonly tagName: string;
  readonly doc: FakeDocument;
  id = "";
  className = "";
  type = "";
  disabled = false;
  tabIndex = 0;
  textContent = "";
  parentNode: FakeElement | null = null;
  readonly children: FakeElement[] = [];
  readonly attrs = new Map<string, string>();
  focusCount = 0;
  readonly nodeType = 1;
  hidden = false;
  readonly events = new FakeTarget();
  readonly style = { setProperty() {}, removeProperty() {} };
  readonly classList = {
    contains: (name: string) => this.className.split(/\s+/).includes(name),
    add: (...names: string[]) => names.forEach((name) => this.classList.toggle(name, true)),
    remove: (...names: string[]) => names.forEach((name) => this.classList.toggle(name, false)),
    toggle: (name: string, on: boolean) => {
      const set = new Set(this.className.split(/\s+/).filter(Boolean));
      if (on) set.add(name);
      else set.delete(name);
      this.className = [...set].join(" ");
    },
  };

  constructor(tagName: string, doc: FakeDocument) {
    this.tagName = tagName.toUpperCase();
    this.doc = doc;
  }

  get isConnected(): boolean {
    let cur: FakeElement | null = this;
    while (cur) {
      if (cur === this.doc.root) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  addEventListener(type: string, fn: (e: any) => void): void {
    this.events.addEventListener(type, fn);
  }

  removeEventListener(type: string, fn: (e: any) => void): void {
    this.events.removeEventListener(type, fn);
  }

  removeAttribute(name: string): void {
    this.attrs.delete(name);
  }

  setAttribute(name: string, value: string): void {
    this.attrs.set(name, String(value));
    if (name === "class") this.className = String(value);
  }

  getAttribute(name: string): string | null {
    if (name === "class") return this.className;
    return this.attrs.get(name) ?? null;
  }

  appendChild<T extends FakeElement>(child: T): T {
    return this.insertBefore(child, null);
  }

  insertBefore<T extends FakeElement>(child: T, ref: FakeElement | null): T {
    if (child.parentNode) child.remove();
    child.parentNode = this;
    if (!ref) {
      this.children.push(child);
    } else {
      const idx = this.children.indexOf(ref);
      if (idx >= 0) this.children.splice(idx, 0, child);
      else this.children.push(child);
    }
    return child;
  }

  replaceWith(next: FakeElement): void {
    if (!this.parentNode) return;
    const parent = this.parentNode;
    const idx = parent.children.indexOf(this);
    if (idx < 0) return;
    if (next.parentNode) next.remove();
    this.parentNode = null;
    next.parentNode = parent;
    parent.children.splice(idx, 1, next);
  }

  remove(): void {
    if (!this.parentNode) return;
    const idx = this.parentNode.children.indexOf(this);
    if (idx >= 0) this.parentNode.children.splice(idx, 1);
    this.parentNode = null;
  }

  contains(other: FakeElement | null): boolean {
    let cur: FakeElement | null = other;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  closest(selector: string): FakeElement | null {
    const m = selector.match(/^([a-z0-9]+)?\[([^\]]+)\]$/i);
    const wantTag = m?.[1]?.toUpperCase();
    const wantAttr = m?.[2];
    let cur: FakeElement | null = this;
    while (cur) {
      if (wantTag && wantAttr && cur.tagName === wantTag && cur.attrs.has(wantAttr)) {
        return cur;
      }
      cur = cur.parentNode;
    }
    return null;
  }

  matchesSingle(sel: string): boolean {
    if (sel === "button:not(:disabled)") return this.tagName === "BUTTON" && !this.disabled;
    const btnAttr = sel.match(/^button\[data-wm-act="([^"]+)"\]$/);
    if (btnAttr) return this.tagName === "BUTTON" && this.getAttribute("data-wm-act") === btnAttr[1];
    if (sel.startsWith("#")) return this.id === sel.slice(1);
    if (sel.startsWith(".")) {
      const classes = sel.slice(1).split(".");
      const own = this.className.split(/\s+/);
      return classes.every((c) => own.includes(c));
    }
    return false;
  }

  querySelector(selector: string): FakeElement | null {
    const parts = selector.trim().split(/\s+/);
    if (parts.length === 2) {
      const parent = this.querySelector(parts[0]!);
      return parent ? parent.querySelector(parts[1]!) : null;
    }
    const queue = [...this.children];
    while (queue.length > 0) {
      const cur = queue.shift()!;
      if (cur.matchesSingle(selector)) return cur;
      queue.unshift(...cur.children);
    }
    return null;
  }

  querySelectorAll(selector: string): FakeElement[] {
    const out: FakeElement[] = [];
    const walk = (node: FakeElement): void => {
      for (const ch of node.children) {
        if (selector === "button[data-wm-act]" && ch.tagName === "BUTTON" && ch.attrs.has("data-wm-act")) {
          out.push(ch);
        }
        walk(ch);
      }
    };
    walk(this);
    return out;
  }

  focus(): void {
    this.focusCount++;
    this.doc.activeElement = this;
  }
}

class FakeDocument {
  readonly scheduler = new FakeScheduler();
  readonly windowEvents = new FakeTarget();
  readonly defaultView: Record<string, unknown> = {
    wsLayoutScheduler: this.scheduler,
    addEventListener: (type: string, fn: (e: any) => void) => this.windowEvents.addEventListener(type, fn),
    removeEventListener: (type: string, fn: (e: any) => void) => this.windowEvents.removeEventListener(type, fn),
  };
  readonly timers: Array<{ id: number; ms: number; fn: () => void }> = [];
  private nextTimer = 1;
  hidden = false;
  readonly root: FakeElement;
  readonly listeners = new Map<string, Set<(e: Event) => void>>();
  activeElement: FakeElement | null = null;
  createdCount = 0;

  constructor() {
    this.root = new FakeElement("div", this);
  }

  get body(): FakeElement {
    return this.root;
  }

  setTimeout = (fn: () => void, ms: number): number => {
    const id = this.nextTimer++;
    this.timers.push({ id, ms, fn });
    return id;
  };

  clearTimeout = (id: number): void => {
    const index = this.timers.findIndex((timer) => timer.id === id);
    if (index >= 0) this.timers.splice(index, 1);
  };

  armed(ms: number): number {
    return this.timers.filter((timer) => timer.ms === ms).length;
  }

  fireTimer(ms: number): void {
    const timer = this.timers.find((entry) => entry.ms === ms);
    assert.ok(timer, ms + "ms hold timer must be armed");
    this.clearTimeout(timer.id);
    timer.fn();
  }

  pointerDown(el: FakeElement): void {
    const event = fakeEvent(el);
    this.windowEvents.emit("pointerdown", event);
    el.events.emit("pointerdown", event);
  }

  pointerUp(el: FakeElement): void {
    this.windowEvents.emit("pointerup", fakeEvent(el));
  }

  pointerCancel(el: FakeElement): void {
    this.windowEvents.emit("pointercancel", fakeEvent(el));
  }

  /** hold-confirm.js watches element blur from the document's capture phase. */
  blur(el: FakeElement): void {
    for (const fn of [...(this.listeners.get("blur") ?? [])]) fn(fakeEvent(el) as unknown as Event);
  }

  /** Window capture, then the focused element, then document listeners. */
  keyDownOn(el: FakeElement, key: string, repeat = false): { defaultPrevented: boolean } {
    const event = fakeEvent(el, { key, repeat });
    this.windowEvents.emit("keydown", event);
    if (event.stopped) return event;
    el.events.emit("keydown", event);
    for (const fn of [...(this.listeners.get("keydown") ?? [])]) fn(event as unknown as Event);
    return event;
  }

  keyUpOn(el: FakeElement, key: string): void {
    this.windowEvents.emit("keyup", fakeEvent(el, { key }));
  }

  /** Window capture first; a hold cancelled by Escape swallows the key. */
  pressEscape(el: FakeElement): void {
    const event = fakeEvent(el, { key: "Escape" });
    this.windowEvents.emit("keydown", event);
    if (event.stopped) return;
    el.events.emit("keydown", event);
    for (const fn of [...(this.listeners.get("keydown") ?? [])]) fn(event as unknown as Event);
  }

  createElement(tag: string): FakeElement {
    this.createdCount++;
    return new FakeElement(tag, this);
  }

  querySelector(selector: string): FakeElement | null {
    return this.root.querySelector(selector);
  }

  addEventListener(type: string, fn: (e: Event) => void): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, fn: (e: Event) => void): void {
    this.listeners.get(type)?.delete(fn);
  }

  click(target: FakeElement): void {
    const event = fakeEvent(target);
    target.events.emit("click", event);
    if (event.stopped) return;
    for (const fn of [...(this.listeners.get("click") ?? [])]) {
      fn(event as unknown as Event);
    }
  }

  keydown(target: FakeElement, key: string, opts: { isComposing?: boolean } = {}): { prevented: boolean; stopped: boolean } {
    const state = { prevented: false, stopped: false };
    const event = {
      target,
      key,
      isComposing: !!opts.isComposing,
      preventDefault() {
        state.prevented = true;
      },
      stopPropagation() {
        state.stopped = true;
      },
    } as unknown as Event;
    for (const fn of [...(this.listeners.get("keydown") ?? [])]) {
      fn(event);
    }
    return state;
  }
}

function createFixture(opts: { pinned?: boolean; live?: boolean; attachAnchor?: boolean; hold?: boolean } = {}) {
  const doc = new FakeDocument();
  const attached: Array<{ el: FakeElement; duration: unknown; rejectText: unknown }> = [];
  let destroyed = 0;
  if (opts.hold !== false) {
    const api = fixture.installHoldConfirm({
      window: doc.defaultView,
      document: doc,
      setTimeout: doc.setTimeout,
      clearTimeout: doc.clearTimeout,
    });
    const attach = api.attach;
    api.attach = (el: FakeElement, options: any) => {
      attached.push({ el, duration: options.duration, rejectText: options.rejectText });
      const controller = attach(el, options);
      return {
        ...controller,
        destroy() {
          destroyed++;
          controller.destroy();
        },
      };
    };
  }
  const convo = doc.createElement("div");
  doc.root.appendChild(convo);
  const qcbox = doc.createElement("div");
  qcbox.id = "qcbox";
  if (opts.attachAnchor !== false) convo.appendChild(qcbox);

  let anchorEl: FakeElement | null = qcbox;
  let live = opts.live !== false;
  let isPinned = !!opts.pinned;
  let pinCalls = 0;
  let refreshCount = 0;
  const posts: Array<{ body: Record<string, unknown>; done: WorkflowModeApplyDone }> = [];
  const errors: Array<{ status: number; text: string }> = [];
  const readPhasesSeen: LayoutPhase[] = [];

  const translations: Record<string, string> = {
    "js.workflow.mode.wsflow.title": "wsflow",
    "js.workflow.mode.vanilla.title": "vanilla",
  };

  const host: WorkflowModeBannerHost = {
    doc: doc as unknown as Document,
    anchor() {
      readPhasesSeen.push(doc.scheduler.phase());
      return anchorEl as unknown as HTMLElement | null;
    },
    t(key, ...args) {
      if (Object.prototype.hasOwnProperty.call(translations, key)) return translations[key]!;
      return args.length ? `${key}(${args.join(",")})` : key;
    },
    post(body, done) {
      posts.push({ body, done });
    },
    current() {
      return () => live;
    },
    refresh() {
      refreshCount++;
    },
    formatError(status, text) {
      return text || `HTTP ${status}`;
    },
    error(status, text) {
      errors.push({ status, text });
    },
    pinned() {
      readPhasesSeen.push(doc.scheduler.phase());
      return isPinned;
    },
    queuePin() {
      pinCalls++;
    },
  };

  const ctl = createWorkflowModeBanner(host);
  return {
    doc,
    convo,
    qcbox,
    ctl,
    posts,
    errors,
    attached,
    /** Controllers created and not yet destroyed. */
    liveControllers: () => attached.length - destroyed,
    holdAct(act: string): void {
      const btn = this.button(act);
      assert.ok(btn, `expected button[data-wm-act="${act}"]`);
      doc.pointerDown(btn);
      doc.fireTimer(500);
      doc.pointerUp(btn);
      doc.click(btn);
    },
    readPhasesSeen,
    get refreshCount() {
      return refreshCount;
    },
    get pinCalls() {
      return pinCalls;
    },
    setAnchor(el: FakeElement | null) {
      anchorEl = el;
    },
    setLive(next: boolean) {
      live = next;
    },
    setPinned(next: boolean) {
      isPinned = next;
    },
    card(): FakeElement | null {
      return convo.querySelector(".wmcard");
    },
    button(act: string): FakeElement | null {
      return this.card()?.querySelectorAll("button[data-wm-act]").find((b) => b.getAttribute("data-wm-act") === act) ?? null;
    },
    clickAct(act: string): void {
      const btn = this.button(act);
      assert.ok(btn, `expected button[data-wm-act="${act}"]`);
      doc.click(btn);
    },
  };
}

function staleState(over: Partial<WorkflowModeBannerState> = {}): WorkflowModeBannerState {
  return {
    id: "lead-1",
    lead: true,
    is_child: false,
    status: "idle",
    compacting: false,
    can_control: true,
    workflow_mode_applied: "wsflow",
    workflow_mode_effective: "vanilla",
    workflow_mode_stale: true,
    workflow_mode_fallback: false,
    ...over,
  };
}

test("workflowModeBannerView enforces stale===true gate and suppresses workers, closed, read-only, fallback-only, and no-evidence states", () => {
  assert.equal(workflowModeBannerView(null), null);
  assert.equal(workflowModeBannerView(undefined), null);
  assert.equal(workflowModeBannerView(staleState({ lead: false })), null);
  assert.equal(workflowModeBannerView(staleState({ is_child: true })), null);
  assert.equal(workflowModeBannerView(staleState({ status: "closed" })), null);
  assert.equal(workflowModeBannerView(staleState({ status: "handed_off" })), null);
  assert.equal(workflowModeBannerView(staleState({ can_control: false })), null);

  // omitempty omits false booleans in Go JSON: undefined workflow_mode_stale must suppress
  // even when applied !== effective (never-started / no-evidence lead).
  assert.equal(
    workflowModeBannerView({
      id: "never-started",
      lead: true,
      can_control: true,
      workflow_mode_applied: "wsflow",
      workflow_mode_effective: "vanilla",
    }),
    null,
  );
  // Plain-folder fallback alone never triggers the banner.
  assert.equal(
    workflowModeBannerView({
      id: "plain-folder",
      lead: true,
      can_control: true,
      workflow_mode_applied: "vanilla",
      workflow_mode_effective: "vanilla",
      workflow_mode_fallback: true,
    }),
    null,
  );
  assert.equal(
    workflowModeBannerView(staleState({ workflow_mode_stale: false, workflow_mode_fallback: true })),
    null,
  );
  // Missing applied/effective or identical modes are suppressed.
  assert.equal(workflowModeBannerView(staleState({ workflow_mode_applied: "" })), null);
  assert.equal(workflowModeBannerView(staleState({ workflow_mode_effective: "" })), null);
  assert.equal(workflowModeBannerView(staleState({ workflow_mode_applied: "vanilla", workflow_mode_effective: "vanilla" })), null);

  const view = workflowModeBannerView(staleState({ workflow_mode_applied: " wsflow ", workflow_mode_effective: " vanilla ", compacting: true, workflow_mode_fallback: true }))!;
  assert.ok(view);
  assert.equal(view.sessionId, "lead-1");
  assert.equal(view.applied, "wsflow");
  assert.equal(view.effective, "vanilla");
  assert.equal(view.compacting, true);
  assert.equal(view.fallback, true);
  assert.deepEqual(workflowModeApplyBody(" vanilla "), { expected_mode: "vanilla" });
});

test("workflowModeStateFromHead projects #r-head attributes and gates on hosted controllable lead", () => {
  const doc = new FakeDocument();
  const rHead = doc.createElement("div");
  rHead.id = "r-head";
  const tph = doc.createElement("span");
  tph.className = "tph tph-id";
  tph.setAttribute("data-workflow-mode-applied", "wsflow");
  tph.setAttribute("data-workflow-mode-effective", "vanilla");
  tph.setAttribute("data-workflow-mode-stale", "1");
  tph.setAttribute("data-workflow-mode-fallback", "1");
  tph.setAttribute("data-compacting", "1");
  rHead.appendChild(tph);
  doc.root.appendChild(rHead);

  const ok = workflowModeStateFromHead(doc as unknown as Document, {
    rid: "s-1",
    hosted: true,
    handed: false,
    isChild: false,
    canControl: true,
  });
  assert.deepEqual(ok, {
    id: "s-1",
    lead: true,
    is_child: false,
    status: "idle",
    can_control: true,
    compacting: true,
    workflow_mode_applied: "wsflow",
    workflow_mode_effective: "vanilla",
    workflow_mode_stale: true,
    workflow_mode_fallback: true,
  });
  assert.ok(workflowModeBannerView(ok));

  assert.equal(workflowModeStateFromHead(doc as unknown as Document, { rid: "s-1", hosted: false, handed: false, isChild: false, canControl: true }), null);
  assert.equal(workflowModeStateFromHead(doc as unknown as Document, { rid: "s-1", hosted: true, handed: true, isChild: false, canControl: true }), null);
  assert.equal(workflowModeStateFromHead(doc as unknown as Document, { rid: "s-1", hosted: true, handed: false, isChild: true, canControl: true }), null);
  assert.equal(workflowModeStateFromHead(doc as unknown as Document, { rid: "s-1", hosted: true, handed: false, isChild: false, canControl: false }), null);
});

test("createWorkflowModeBanner renders tonal .bpcard before #qcbox in write phase, preserves DOM on identical sig, and clears immediately", () => {
  const f = createFixture({ pinned: true });
  const beforeCreated = f.doc.createdCount;
  f.ctl.draw(staleState());
  assert.equal(f.doc.createdCount, beforeCreated);
  assert.equal(f.card(), null);

  f.doc.scheduler.drain();
  assert.deepEqual(f.readPhasesSeen, ["read", "read"]);
  assert.equal(f.pinCalls, 1);

  const card = f.card()!;
  assert.ok(card);
  assert.equal(card.className, "bpcard wmcard");
  assert.equal(card.getAttribute("role"), "region");
  assert.equal(card.getAttribute("aria-label"), "js.workflow_mode.banner.title");
  assert.equal(card.getAttribute("data-workflow-mode-applied"), "wsflow");
  assert.equal(card.getAttribute("data-workflow-mode-effective"), "vanilla");
  assert.equal(f.convo.children[0], card);
  assert.equal(f.convo.children[1], f.qcbox);
  assert.equal(card.querySelector(".wm-modes")?.textContent, "wsflow → vanilla");
  assert.equal(card.querySelector(".wmb")?.textContent, "js.workflow_mode.banner.body(wsflow,vanilla)");
  assert.equal(f.button("apply")?.textContent, "js.workflow_mode.banner.apply");
  assert.equal(f.button("apply")?.disabled, false);
  assert.equal(f.button("later")?.textContent, "js.workflow_mode.banner.later");

  // Re-drawing identical state keeps DOM intact and avoids redundant pin calls.
  f.ctl.draw(staleState());
  f.doc.scheduler.drain();
  assert.equal(f.card(), card);
  assert.equal(f.pinCalls, 1);

  // Immediate clearing when head or state clears stale (rotation settled or reverted).
  f.ctl.drawHead(staleState({ workflow_mode_applied: "vanilla", workflow_mode_effective: "vanilla", workflow_mode_stale: false }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
});

test("dismissal hides same pair across compacting updates, reappears after revert or new target, and supports Escape key", () => {
  const f = createFixture();
  f.ctl.draw(staleState());
  f.doc.scheduler.drain();
  assert.ok(f.card());

  // Dismiss via Later button.
  f.clickAct("later");
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);

  // Same pair with compacting/fallback flips stays dismissed.
  f.ctl.draw(staleState({ compacting: true, workflow_mode_fallback: true }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);

  // Revert back to agreed mode clears dismissal memory; subsequent mismatch reappears.
  f.ctl.draw(staleState({ workflow_mode_effective: "wsflow", workflow_mode_stale: false }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);

  f.ctl.draw(staleState());
  f.doc.scheduler.drain();
  assert.ok(f.card(), "banner must reappear after revert and re-mismatch");

  // Dismiss via Escape key when focus is inside the card; ignore IME composing.
  const applyBtn = f.button("apply")!;
  const composing = f.doc.keydown(applyBtn, "Escape", { isComposing: true });
  assert.equal(composing.prevented, false);
  f.doc.scheduler.drain();
  assert.ok(f.card());

  const esc = f.doc.keydown(applyBtn, "Escape");
  assert.equal(esc.prevented, true);
  assert.equal(esc.stopped, true);
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);

  // Different target mode un-dismisses immediately without needing an intervening clear.
  f.ctl.draw(staleState({ workflow_mode_effective: "custom" }));
  f.doc.scheduler.drain();
  assert.ok(f.card());
  assert.equal(f.card()!.querySelector(".wm-modes")?.textContent, "wsflow → custom");
});

test("Compact & Apply handles loading/queued, already_applied immediate clear, 409 conflicts, and non-409 errors", () => {
  const f = createFixture();
  f.ctl.draw(staleState());
  f.doc.scheduler.drain();

  // Hold apply: sends { expected_mode: "vanilla" }, enters loading state, disables apply button.
  f.button("apply")!.focus();
  f.holdAct("apply");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 1);
  assert.deepEqual(f.posts[0]!.body, { expected_mode: "vanilla" });
  assert.equal(f.button("apply")?.disabled, true);
  assert.equal(f.button("apply")?.getAttribute("aria-busy"), "true");
  assert.equal(f.button("apply")?.textContent, "js.workflow_mode.banner.applying");
  // A duplicate hold while pending is ignored.
  f.doc.pointerDown(f.button("apply")!);
  assert.equal(f.doc.armed(500), 0);
  f.clickAct("apply");
  assert.equal(f.posts.length, 1);

  // 200 OK queued keeps busy indicator until authoritative state settles, and refreshes.
  const queuedResp: WorkflowModeApplyResult = { ok: true, status: "queued", from_mode: "wsflow", to_mode: "vanilla" };
  f.posts[0]!.done(200, queuedResp, "");
  f.doc.scheduler.drain();
  assert.equal(f.refreshCount, 1);
  assert.equal(f.button("apply")?.disabled, true);
  assert.equal(f.button("apply")?.getAttribute("aria-busy"), "true");

  // Authoritative state reports compacting: false (e.g. rotation failed): re-enables retry.
  f.ctl.draw(staleState({ compacting: false }));
  f.doc.scheduler.drain();
  assert.equal(f.button("apply")?.disabled, false);

  // 409 expected_mode_mismatch renders mismatch alert, keeps focus accessible, and refreshes.
  f.button("apply")!.focus();
  f.holdAct("apply");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 2);
  f.posts[1]!.done(409, null, "expected_mode_mismatch");
  f.doc.scheduler.drain();
  assert.equal(f.refreshCount, 2);
  assert.equal(f.errors.length, 0, "409 conflicts use inline alert + refresh without duplicate error toast");
  assert.equal(f.card()!.querySelector(".wm-err")?.getAttribute("data-wm-error"), "mismatch");
  assert.equal(f.card()!.querySelector(".wm-err")?.textContent, "js.workflow_mode.banner.conflict_mismatch");
  assert.equal(f.doc.activeElement, f.button("apply"));

  // 409 conversation_busy renders busy alert and refreshes.
  f.holdAct("apply");
  f.doc.scheduler.drain();
  f.posts[2]!.done(409, null, "conversation_busy");
  f.doc.scheduler.drain();
  assert.equal(f.refreshCount, 3);
  assert.equal(f.card()!.querySelector(".wm-err")?.getAttribute("data-wm-error"), "busy");
  assert.equal(f.card()!.querySelector(".wm-err")?.textContent, "js.workflow_mode.banner.conflict_busy");

  // 500 surfaces error inline and calls host.error without triggering refresh.
  f.holdAct("apply");
  f.doc.scheduler.drain();
  f.posts[3]!.done(500, null, "disk full");
  f.doc.scheduler.drain();
  assert.equal(f.refreshCount, 3);
  assert.deepEqual(f.errors, [{ status: 500, text: "disk full" }]);
  assert.equal(f.card()!.querySelector(".wm-err")?.getAttribute("data-wm-error"), "error");
  assert.equal(f.card()!.querySelector(".wm-err")?.textContent, "disk full");

  // 200 already_applied clears banner immediately and refreshes.
  f.holdAct("apply");
  f.doc.scheduler.drain();
  f.posts[4]!.done(200, { ok: true, status: "already_applied", mode: "vanilla" }, "");
  f.doc.scheduler.drain();
  assert.equal(f.refreshCount, 4);
  assert.equal(f.card(), null);
});

test("session reset, stale current() guard, and dispose drop pending work and ignore late callbacks", () => {
  const f = createFixture();
  f.ctl.draw(staleState());
  f.doc.scheduler.drain();
  assert.ok(f.card());

  // Start POST, then reset() before completion -> cancels owner, removes card, ignores late callback.
  f.holdAct("apply");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 1);
  f.ctl.reset();
  assert.equal(f.card(), null);
  assert.ok(f.doc.scheduler.cancelledOwners.includes("workflow-mode-banner"));

  f.posts[0]!.done(409, null, "conversation_busy");
  f.doc.scheduler.drain();
  assert.equal(f.refreshCount, 0);
  assert.equal(f.errors.length, 0);
  assert.equal(f.card(), null);

  // Stale current() guard drops late response after session swap.
  f.ctl.draw(staleState({ id: "lead-2" }));
  f.doc.scheduler.drain();
  f.holdAct("apply");
  f.doc.scheduler.drain();
  f.setLive(false);
  f.posts[1]!.done(500, null, "late error");
  assert.equal(f.errors.length, 0);
  assert.equal(f.refreshCount, 0);

  // dispose() detaches both click and keydown listeners and suppresses further draws.
  f.setLive(true);
  f.ctl.draw(staleState({ id: "lead-3" }));
  f.doc.scheduler.drain();
  assert.ok(f.card());
  assert.equal(f.doc.listeners.get("click")?.size, 1);
  assert.equal(f.doc.listeners.get("keydown")?.size, 1);

  f.ctl.dispose();
  assert.equal(f.card(), null);
  assert.equal(f.doc.listeners.get("click")?.size, 0);
  assert.equal(f.doc.listeners.get("keydown")?.size, 0);
  f.ctl.draw(staleState({ id: "lead-4" }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
});

function drawn(opts: Parameters<typeof createFixture>[0] = {}) {
  const f = createFixture(opts);
  f.ctl.draw(staleState());
  f.doc.scheduler.drain();
  return f;
}

test("apply ignores a click and an early release, then posts once after a 500ms hold", () => {
  const f = drawn();
  const apply = f.button("apply")!;
  assert.deepEqual(f.attached.map((a) => [a.el, a.duration, a.rejectText]), [[apply, 500, "js.hold.hint"]]);
  assert.equal(apply.getAttribute("title"), "js.hold.hint");
  assert.equal(apply.getAttribute("aria-description"), "js.hold.hint");

  f.clickAct("apply");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 0);

  f.doc.pointerDown(apply);
  assert.equal(apply.getAttribute("data-hold-state"), "holding");
  f.doc.pointerUp(apply);
  f.doc.click(apply);
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 0);
  assert.equal(f.doc.root.querySelector(".d-hold-reject-badge")?.textContent, "js.hold.hint");

  f.doc.pointerDown(apply);
  f.doc.fireTimer(500);
  assert.equal(f.posts.length, 0, "readiness alone does not post");
  f.doc.pointerUp(apply);
  f.doc.click(apply);
  f.doc.scheduler.drain();
  assert.deepEqual(f.posts.map((p) => p.body), [{ expected_mode: "vanilla" }]);
});

const teardowns: Array<[string, (f: ReturnType<typeof createFixture>) => void]> = [
  ["a re-render", (f) => {
    f.ctl.draw(staleState({ workflow_mode_effective: "custom" }));
    f.doc.scheduler.drain();
  }],
  ["reset()", (f) => f.ctl.reset()],
  ["dispose()", (f) => f.ctl.dispose()],
  ["pointercancel", (f) => f.doc.pointerCancel(f.button("apply")!)],
  ["blur", (f) => f.doc.blur(f.button("apply")!)],
];

for (const [name, teardown] of teardowns) {
  for (const phase of ["holding", "ready"]) {
    test(`apply ${phase} hold is dropped by ${name}`, () => {
      const f = drawn();
      const apply = f.button("apply")!;
      f.doc.pointerDown(apply);
      if (phase === "ready") f.doc.fireTimer(500);
      assert.equal(apply.getAttribute("data-hold-state"), phase);
      teardown(f);
      assert.equal(apply.getAttribute("data-hold-state"), null);
      assert.equal(f.doc.armed(500), 0);
      f.doc.pointerUp(apply);
      f.doc.click(apply);
      f.doc.scheduler.drain();
      assert.equal(f.posts.length, 0);
      // Only a re-rendered card keeps a controller.
      assert.equal(f.liveControllers(), f.card() ? 1 : 0);
    });
  }
}

test("a rotation queued by Session Controls cannot be applied again by a ready banner hold", () => {
  const f = drawn();
  const apply = f.button("apply")!;
  f.doc.pointerDown(apply);
  f.doc.fireTimer(500);
  assert.equal(apply.getAttribute("data-hold-state"), "ready");

  // The panel posts workflow-settings. Its rotation reaches the banner via
  // the head and lead projections, potentially before the next paint.
  const rotating = staleState({ compacting: true });
  f.ctl.drawHead(rotating);
  f.doc.pointerUp(apply);
  f.doc.click(apply);
  f.doc.scheduler.drain();
  assert.equal(f.button("apply")?.disabled, true);
  f.ctl.draw(rotating);
  f.doc.scheduler.drain();
  assert.equal(f.button("apply")?.disabled, true);

  f.ctl.draw(staleState({ workflow_mode_applied: "vanilla", workflow_mode_stale: false }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
  assert.equal(f.liveControllers(), 0);
  assert.deepEqual(f.posts, []);
  f.ctl.dispose();
});

test("apply ignores a duplicate hold while pending or queued", () => {
  const f = drawn();
  f.holdAct("apply");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 1);
  for (const phase of ["pending", "queued"]) {
    if (phase === "queued") {
      f.posts[0]!.done(200, { ok: true, status: "queued", from_mode: "wsflow", to_mode: "vanilla" }, "");
      f.doc.scheduler.drain();
    }
    const apply = f.button("apply")!;
    assert.equal(apply.disabled, true, phase);
    f.doc.pointerDown(apply);
    assert.equal(f.doc.armed(500), 0, phase);
    f.doc.pointerUp(apply);
    f.doc.click(apply);
    f.doc.scheduler.drain();
    assert.equal(f.posts.length, 1, phase);
  }
});

test("Later and Escape still dismiss a card with an armed hold control", () => {
  const later = drawn();
  later.clickAct("later");
  later.doc.scheduler.drain();
  assert.equal(later.card(), null);
  assert.equal(later.liveControllers(), 0);

  const esc = drawn();
  esc.doc.pressEscape(esc.button("apply")!);
  esc.doc.scheduler.drain();
  assert.equal(esc.card(), null);
  assert.equal(esc.liveControllers(), 0);

  // During a hold the first Escape cancels the gesture, the second dismisses.
  const held = drawn();
  const apply = held.button("apply")!;
  held.doc.pointerDown(apply);
  held.doc.pressEscape(apply);
  held.doc.scheduler.drain();
  assert.equal(apply.getAttribute("data-hold-state"), null);
  assert.ok(held.card());
  held.doc.pressEscape(apply);
  held.doc.scheduler.drain();
  assert.equal(held.card(), null);
  assert.equal(held.posts.length, 0);
});

test("without WsHoldConfirm apply is disabled and a click posts nothing", () => {
  const f = drawn({ hold: false });
  assert.equal(f.button("apply")?.disabled, true);
  // A control that cannot be held must not advertise the hold.
  assert.equal(f.button("apply")?.getAttribute("title"), null);
  assert.equal(f.button("apply")?.getAttribute("aria-description"), null);
  f.clickAct("apply");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 0);
  f.clickAct("later");
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
});

test("a target that changed before the next draw confirms the mode shown on the held card", () => {
  const f = drawn();
  const apply = f.button("apply")!;
  f.doc.pointerDown(apply);
  f.doc.fireTimer(500);
  f.ctl.draw(staleState({ workflow_mode_effective: "custom" }));
  f.doc.pointerUp(apply);
  assert.deepEqual(f.posts.map((p) => p.body), [{ expected_mode: "vanilla" }]);
});

for (const [name, next] of [
  ["null", null],
  ["compacting", staleState({ compacting: true })],
  ["another lead", staleState({ id: "lead-2" })],
] as const) {
  test(`a state that turns ${name} before the next draw posts nothing`, () => {
    const f = drawn();
    const apply = f.button("apply")!;
    f.doc.pointerDown(apply);
    f.doc.fireTimer(500);
    f.ctl.draw(next);
    f.doc.pointerUp(apply);
    f.doc.scheduler.drain();
    assert.equal(f.posts.length, 0);
  });
}

test("Later clicked before the next draw keeps a ready hold from posting", () => {
  const f = drawn();
  const apply = f.button("apply")!;
  f.doc.pointerDown(apply);
  f.doc.fireTimer(500);
  f.clickAct("later");
  assert.equal(apply.getAttribute("data-hold-state"), "ready", "the card is not redrawn yet");
  f.doc.pointerUp(apply);
  assert.equal(f.posts.length, 0);
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
  assert.equal(f.posts.length, 0);
});

for (const [name, key] of [["Enter", "Enter"], ["Space", " "]] as const) {
  test(`apply posts once after a 500ms ${name} hold`, () => {
    const f = drawn();
    const apply = f.button("apply")!;
    assert.equal(f.doc.keyDownOn(apply, key).defaultPrevented, true, "no native click");
    assert.equal(apply.getAttribute("data-hold-state"), "holding");
    f.doc.fireTimer(500);
    f.doc.keyDownOn(apply, key, true);
    assert.equal(f.doc.armed(500), 0, "a repeat does not rearm");
    assert.equal(f.posts.length, 0, "readiness alone does not post");
    f.doc.keyUpOn(apply, key);
    f.doc.keyUpOn(apply, key);
    f.doc.scheduler.drain();
    assert.deepEqual(f.posts.map((p) => p.body), [{ expected_mode: "vanilla" }]);
  });
}

test("a key still down across a redraw does not arm the new apply button", () => {
  const f = drawn();
  const before = f.button("apply")!;
  before.focus();
  f.doc.keyDownOn(before, "Enter");
  assert.equal(before.getAttribute("data-hold-state"), "holding");

  f.ctl.draw(staleState({ workflow_mode_effective: "custom" }));
  f.doc.scheduler.drain();
  const after = f.button("apply")!;
  assert.notEqual(after, before);
  assert.equal(f.doc.activeElement, after);

  assert.equal(f.doc.keyDownOn(after, "Enter", true).defaultPrevented, true, "no native click");
  assert.equal(after.getAttribute("data-hold-state"), null);
  assert.equal(f.doc.armed(500), 0);
  f.doc.keyUpOn(after, "Enter");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 0);
});
