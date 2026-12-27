import assert from "node:assert/strict";
import { getEventListeners } from "node:events";
import test from "node:test";
import { FROZEN_MAX_PNG_BYTES, canCopyCapture, isWindowCamera, mountShellCamera, validFrozen } from "./window-camera.ts";
import type { CameraPin, CameraState, FrozenDelivery, ShellCamera, ShellCameraHost } from "./window-camera.ts";
import type { CaptureEvent, CaptureTarget, FrozenDOM, WindowCamera } from "./window-capture-contract.ts";

// A WsDesktopCaps stand-in declaring exactly the listed features.
const capsOf = (list: readonly string[]) => ({ present: () => true, has: (f: string) => list.includes(f) });

const VALID_PNG_B64 = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0]).toString("base64");

class NodeStub extends EventTarget {
  parentNode: NodeStub | null = null;
  children: NodeStub[] = [];
  tagName = "DIV";
  id = "";
  className = "";
  title = "";
  type = "";
  style: Record<string, string> = {};
  attrs = new Map<string, string>();
  offsetWidth = 220;
  private ownText = "";

  constructor(tagName = "DIV") {
    super();
    this.tagName = tagName.toUpperCase();
  }

  get textContent(): string {
    if (this.children.length === 0) return this.ownText;
    return this.children.map((child) => child.textContent).join("");
  }

  set textContent(value: string) {
    this.ownText = value;
    for (const child of this.children) child.parentNode = null;
    this.children = [];
  }

  appendChild<T extends NodeStub>(child: T): T {
    if (child.parentNode) child.remove();
    child.parentNode = this;
    this.children.push(child);
    return child;
  }

  remove(): void {
    if (!this.parentNode) return;
    const idx = this.parentNode.children.indexOf(this);
    if (idx >= 0) this.parentNode.children.splice(idx, 1);
    this.parentNode = null;
  }

  contains(target: NodeStub | null): boolean {
    if (!target) return false;
    if (target === this) return true;
    return this.children.some((child) => child.contains(target));
  }

  matchesSelector(selector: string): boolean {
    if (selector.startsWith(".")) {
      const cls = selector.slice(1);
      return this.className.split(/\s+/).includes(cls);
    }
    if (selector.startsWith("#")) return this.id === selector.slice(1);
    return this.tagName === selector.toUpperCase();
  }

  querySelectorAll(selector: string): NodeStub[] {
    const out: NodeStub[] = [];
    const walk = (node: NodeStub): void => {
      for (const child of node.children) {
        if (child.matchesSelector(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }

  querySelector(selector: string): NodeStub | null {
    return this.querySelectorAll(selector)[0] ?? null;
  }

  setAttribute(name: string, value: string): void { this.attrs.set(name, value); }
  getAttribute(name: string): string | null { return this.attrs.get(name) ?? null; }
  removeAttribute(name: string): void { this.attrs.delete(name); }
  getBoundingClientRect() { return { left: 20, top: 400, right: 60, bottom: 424, width: 40, height: 24 }; }
  focus(): void {}
  closest(): null { return null; }
}

function deferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

async function flushMicrotasks(turns = 8): Promise<void> {
  for (let i = 0; i < turns; i++) await Promise.resolve();
}

type FixtureOptions = {
  withCapture?: boolean;
  mac?: boolean;
  targets?: CaptureTarget[];
  pin?: CameraPin | null;
  listImpl?: () => Promise<CaptureTarget[]>;
  armImpl?: (id: string, target: number) => Promise<boolean>;
  captureImpl?: (id: string, target: number) => Promise<boolean>;
  collectImpl?: () => Promise<FrozenDOM | null>;
  caps?: string[];
  copyImpl?: WindowCamera["copy"];
};

function createShellFixture(opts: FixtureOptions = {}) {
  const prevWindow = (globalThis as { window?: unknown }).window;
  const timers = new Map<number, () => void>();
  let nextTimer = 1;
  const rafs: FrameRequestCallback[] = [];

  const view = Object.assign(new EventTarget(), {
    innerWidth: 1280,
    innerHeight: 720,
    requestAnimationFrame(cb: FrameRequestCallback) {
      rafs.push(cb);
      return rafs.length;
    },
    cancelAnimationFrame() {},
    setTimeout(cb: () => void) {
      const id = nextTimer++;
      timers.set(id, cb);
      return id;
    },
    clearTimeout(id: number) { timers.delete(id); },
  });
  (globalThis as { window?: unknown }).window = view;

  const root = new NodeStub("HTML");
  const body = new NodeStub("BODY");
  const button = new NodeStub("BUTTON");
  const kbd = new NodeStub("SPAN");
  kbd.className = "wcam-kbd";
  button.appendChild(kbd);
  body.appendChild(button);

  const doc = Object.assign(new EventTarget(), {
    documentElement: root,
    body,
    defaultView: view,
    activeElement: null as NodeStub | null,
    createElement(tag: string) { return new NodeStub(tag); },
    createTextNode(text: string) {
      const node = new NodeStub("#text");
      node.textContent = text;
      return node;
    },
  });

  const defaultTargets: CaptureTarget[] = opts.targets ?? [
    { id: 10, source: "main", label: "Werkschaft" },
    { id: 22, source: "secondary", label: "Werkschaft #22" },
  ];

  let currentPin: CameraPin | null = opts.pin === undefined ? { rid: "sess-1", label: "Session 1" } : opts.pin;
  let pinAlive = true;
  const toasts: string[] = [];
  const reviews: Array<{ pin: CameraPin; frozen: FrozenDelivery; close(reason: string): void; reasons: string[]; copies: string[] }> = [];
  const states: CameraState[] = [];

  const listCalls: number[] = [];
  const armCalls: Array<{ id: string; target: number; pickerInDom: boolean }> = [];
  const captureCalls: Array<{ id: string; target: number; pickerInDom: boolean }> = [];
  const cancelCalls: string[] = [];
  const eventListeners = new Set<(ev: CaptureEvent) => void>();
  let collectListener: ((id: string) => Promise<FrozenDOM | null>) | null = null;
  let collectCount = 0;

  const camera: WindowCamera = {
    list() {
      listCalls.push(1);
      if (opts.listImpl) return opts.listImpl();
      return Promise.resolve(defaultTargets);
    },
    arm(id, target) {
      armCalls.push({ id, target, pickerInDom: body.querySelector("#wcam-pop") !== null });
      if (opts.armImpl) return opts.armImpl(id, target);
      return Promise.resolve(true);
    },
    cancel(id) { cancelCalls.push(id); },
    onEvent(fn) {
      eventListeners.add(fn);
      return () => { eventListeners.delete(fn); };
    },
    onCollect(fn) {
      collectListener = fn;
      return () => { if (collectListener === fn) collectListener = null; };
    },
  };
  if (opts.copyImpl) camera.copy = opts.copyImpl;
  if (opts.withCapture !== false) {
    camera.capture = (id, target) => {
      captureCalls.push({ id, target, pickerInDom: body.querySelector("#wcam-pop") !== null });
      if (opts.captureImpl) return opts.captureImpl(id, target);
      return Promise.resolve(true);
    };
  }

  const host: ShellCameraHost = {
    pin: () => currentPin,
    alive: (p) => pinAlive && currentPin !== null && p.rid === currentPin.rid,
    openReview(pin, frozen, onClose) {
      const reasons: string[] = [];
      const close = (reason: string) => { reasons.push(reason); onClose(reason); };
      const copies: string[] = [];
      reviews.push({ pin, frozen, close, reasons, copies });
      return { layer: new NodeStub("dialog") as unknown as HTMLDialogElement, close, copy: (mode) => { copies.push(mode); } };
    },
    toast: (text) => { toasts.push(text); },
  };

  const t = (key: string, ...args: (string | number)[]) => args.length ? `${key}:${args.join(",")}` : key;

  const ctl: ShellCamera = mountShellCamera({
    doc: doc as unknown as Document,
    button: button as unknown as HTMLElement,
    camera,
    host,
    t,
    mac: opts.mac ?? false,
    caps: opts.caps ? capsOf(opts.caps) : undefined,
    onState: (s) => states.push(s),
    collect: async () => {
      collectCount++;
      if (opts.collectImpl) return opts.collectImpl();
      return { viewport: { width: 800, height: 600 }, nodes: [], partial: false, truncated: false };
    },
  });

  function emitEvent(ev: CaptureEvent): void {
    for (const fn of [...eventListeners]) fn(ev);
  }
  async function invokeCollect(id: string): Promise<FrozenDOM | null> {
    assert.ok(collectListener, "onCollect listener must be registered");
    return collectListener(id);
  }
  function stepRaf(): void {
    const batch = rafs.splice(0, rafs.length);
    for (const cb of batch) cb(16);
  }
  function cleanup(): void {
    ctl.dispose();
    timers.clear();
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else (globalThis as { window?: unknown }).window = prevWindow;
  }

  return {
    ctl, doc, root, body, button, camera, host, rafs,
    toasts, reviews, states,
    listCalls, armCalls, captureCalls, cancelCalls,
    get collectCount() { return collectCount; },
    setPin(p: CameraPin | null) { currentPin = p; },
    setAlive(v: boolean) { pinAlive = v; },
    emitEvent, invokeCollect, stepRaf, cleanup,
  };
}

test("picker click calls camera.capture immediately and removes picker from DOM first", async () => {
  const f = createShellFixture({ withCapture: true });
  try {
    f.ctl.toggle();
    await flushMicrotasks();
    const pop = f.body.querySelector("#wcam-pop");
    assert.ok(pop, "picker should be open");
    const opts = pop.querySelectorAll(".wcam-opt");
    assert.equal(opts.length, 2);

    opts[0]!.dispatchEvent(new Event("click", { cancelable: true }));
    assert.equal(f.body.querySelector("#wcam-pop"), null, "picker must be removed before host capture");
    assert.equal(f.ctl.state(), "arming");
    await flushMicrotasks();

    assert.equal(f.captureCalls.length, 1);
    assert.equal(f.captureCalls[0]!.target, 10);
    assert.equal(f.captureCalls[0]!.pickerInDom, false, "picker must already be out of DOM when camera.capture runs");
    assert.equal(f.armCalls.length, 0, "arm must not be called when capture is available");
  } finally { f.cleanup(); }
});

test("T0 fallback: picker click uses arm when camera.capture is absent", async () => {
  const f = createShellFixture({ withCapture: false });
  try {
    f.ctl.toggle();
    await flushMicrotasks();
    const opts = f.body.querySelectorAll(".wcam-opt");
    assert.equal(opts.length, 2);

    opts[1]!.dispatchEvent(new Event("click", { cancelable: true }));
    await flushMicrotasks();

    assert.equal(f.armCalls.length, 1);
    assert.equal(f.armCalls[0]!.target, 22);
    assert.equal(f.captureCalls.length, 0);
    assert.equal(f.ctl.state(), "armed");
  } finally { f.cleanup(); }
});

test("picker hint uses js.camera.shortcut.instant with capture and js.camera.shortcut without", async () => {
  const instantFx = createShellFixture({ withCapture: true, mac: true });
  try {
    instantFx.ctl.toggle();
    const hint = instantFx.body.querySelector(".wcam-hint");
    assert.ok(hint);
    assert.equal(hint.textContent, "js.camera.shortcut.instant:⌘⇧A");
  } finally { instantFx.cleanup(); }

  const fallbackFx = createShellFixture({ withCapture: false, mac: false });
  try {
    fallbackFx.ctl.toggle();
    const hint = fallbackFx.body.querySelector(".wcam-hint");
    assert.ok(hint);
    assert.equal(hint.textContent, "js.camera.shortcut:Ctrl+Shift+A");
  } finally { fallbackFx.cleanup(); }
});

test("instant path transitions arming -> collecting (chrome-hide + 2 rAF) -> frozen -> review", async () => {
  const capDeferred = deferred<boolean>();
  const f = createShellFixture({
    withCapture: true,
    captureImpl: () => capDeferred.promise,
  });
  try {
    f.ctl.toggle();
    await flushMicrotasks();
    f.body.querySelectorAll(".wcam-opt")[0]!.dispatchEvent(new Event("click", { cancelable: true }));
    await flushMicrotasks();

    assert.equal(f.ctl.state(), "arming");
    assert.equal(f.captureCalls.length, 1);
    const id = f.captureCalls[0]!.id;

    // Host begins collection before capture() resolves.
    const collectPromise = f.invokeCollect(id);
    assert.equal(f.ctl.state(), "collecting");
    assert.equal(f.root.getAttribute("data-camera-chrome"), "hidden");
    assert.equal(f.collectCount, 0, "collect must wait for 2 rAF callbacks");
    assert.equal(f.rafs.length, 1);

    f.stepRaf();
    await flushMicrotasks();
    assert.equal(f.collectCount, 0, "collect must not run after only 1 rAF");
    assert.equal(f.rafs.length, 1);

    f.stepRaf();
    const snapshot = await collectPromise;
    assert.equal(f.collectCount, 1, "collect runs after 2nd rAF");
    assert.ok(snapshot);

    // Host emits frozen before the capture() invoke promise settles.
    f.emitEvent({
      type: "frozen",
      frame: {
        id,
        target: 10,
        source: "main",
        viewport: { width: 800, height: 600 },
        png_base64: VALID_PNG_B64,
        snapshot,
      },
    });
    assert.equal(f.ctl.state(), "review");
    assert.equal(f.root.getAttribute("data-camera-chrome"), null, "chrome restored on frozen");
    assert.equal(f.reviews.length, 1);
    assert.equal(f.reviews[0]!.frozen.id, id);
    assert.equal(f.reviews[0]!.frozen.label, "Werkschaft");

    // Late true for the current review request must NEVER call cancel.
    capDeferred.resolve(true);
    await flushMicrotasks();
    assert.deepEqual(f.cancelCalls, []);
    assert.equal(f.ctl.state(), "review");
  } finally { f.cleanup(); }
});

test("instant path: late true while still armed/collecting never calls cancel; stale late true releases", async () => {
  const liveCap = deferred<boolean>();
  const f1 = createShellFixture({ withCapture: true, captureImpl: () => liveCap.promise });
  try {
    f1.ctl.toggle();
    await flushMicrotasks();
    f1.body.querySelectorAll(".wcam-opt")[0]!.dispatchEvent(new Event("click", { cancelable: true }));
    await flushMicrotasks();
    assert.equal(f1.ctl.state(), "arming");
    liveCap.resolve(true);
    await flushMicrotasks();
    assert.deepEqual(f1.cancelCalls, []);
    assert.equal(f1.ctl.state(), "arming");
  } finally { f1.cleanup(); }

  const staleCap = deferred<boolean>();
  const f2 = createShellFixture({ withCapture: true, captureImpl: () => staleCap.promise });
  try {
    f2.ctl.toggle();
    await flushMicrotasks();
    f2.body.querySelectorAll(".wcam-opt")[0]!.dispatchEvent(new Event("click", { cancelable: true }));
    await flushMicrotasks();
    const id = f2.captureCalls[0]!.id;
    f2.ctl.toggle(); // abort while capture() is in flight
    assert.equal(f2.ctl.state(), "idle");
    const cancelsBefore = f2.cancelCalls.length;
    staleCap.resolve(true);
    await flushMicrotasks();
    assert.equal(f2.cancelCalls.length, cancelsBefore + 1, "stale late true must release");
    assert.equal(f2.cancelCalls.at(-1), id);
  } finally { f2.cleanup(); }
});

test("instant path: capture resolving false or rejecting resets to idle with js.camera.failed toast", async () => {
  const fFalse = createShellFixture({ withCapture: true, captureImpl: () => Promise.resolve(false) });
  try {
    fFalse.ctl.toggle();
    await flushMicrotasks();
    fFalse.body.querySelectorAll(".wcam-opt")[0]!.dispatchEvent(new Event("click", { cancelable: true }));
    await flushMicrotasks();
    assert.equal(fFalse.ctl.state(), "idle");
    assert.deepEqual(fFalse.toasts, ["js.camera.failed"]);
  } finally { fFalse.cleanup(); }

  const fReject = createShellFixture({ withCapture: true, captureImpl: () => Promise.reject(new Error("ipc boom")) });
  try {
    fReject.ctl.toggle();
    await flushMicrotasks();
    fReject.body.querySelectorAll(".wcam-opt")[0]!.dispatchEvent(new Event("click", { cancelable: true }));
    await flushMicrotasks();
    assert.equal(fReject.ctl.state(), "idle");
    assert.deepEqual(fReject.toasts, ["js.camera.failed"]);
  } finally { fReject.cleanup(); }
});

test("ShellCamera.capture resolves target via list(), preserves label/source, and enters review", async () => {
  const f = createShellFixture({ withCapture: true });
  try {
    const entry: CameraPin = { rid: "sess-1", label: "Session 1" };
    f.ctl.capture(22, entry);
    assert.equal(f.ctl.state(), "arming");
    await flushMicrotasks();

    assert.equal(f.listCalls.length, 1);
    assert.equal(f.captureCalls.length, 1);
    assert.equal(f.captureCalls[0]!.target, 22);

    const id = f.captureCalls[0]!.id;
    f.emitEvent({
      type: "frozen",
      frame: {
        id,
        target: 22,
        source: "secondary",
        viewport: { width: 640, height: 480 },
        png_base64: VALID_PNG_B64,
        snapshot: null,
      },
    });
    assert.equal(f.ctl.state(), "review");
    assert.equal(f.reviews.length, 1);
    assert.equal(f.reviews[0]!.pin, entry);
    assert.equal(f.reviews[0]!.frozen.source, "secondary");
    assert.equal(f.reviews[0]!.frozen.label, "Werkschaft #22");
  } finally { f.cleanup(); }
});

test("ShellCamera.capture works from picking and closes picker before capturing", async () => {
  const f = createShellFixture({ withCapture: true });
  try {
    f.ctl.toggle();
    await flushMicrotasks();
    assert.equal(f.ctl.state(), "picking");
    assert.ok(f.body.querySelector("#wcam-pop"));

    f.ctl.capture(10, { rid: "sess-1", label: "Session 1" });
    assert.equal(f.body.querySelector("#wcam-pop"), null, "picker closed immediately");
    assert.equal(f.ctl.state(), "arming");
    await flushMicrotasks();

    assert.equal(f.captureCalls.length, 1);
    assert.equal(f.captureCalls[0]!.target, 10);
    assert.equal(f.captureCalls[0]!.pickerInDom, false);
  } finally { f.cleanup(); }
});

test("ShellCamera.capture is ignored in arming, armed, collecting, and review", async () => {
  // arming
  const pendingList = deferred<CaptureTarget[]>();
  const fArming = createShellFixture({ withCapture: true, listImpl: () => pendingList.promise });
  try {
    fArming.ctl.capture(10);
    assert.equal(fArming.ctl.state(), "arming");
    fArming.ctl.capture(22);
    await flushMicrotasks();
    assert.equal(fArming.listCalls.length, 1, "second capture while arming ignored");
  } finally { fArming.cleanup(); }

  // collecting and review
  const fCol = createShellFixture({ withCapture: true });
  try {
    fCol.ctl.capture(10);
    await flushMicrotasks();
    const id = fCol.captureCalls[0]!.id;
    const collectPromise = fCol.invokeCollect(id);
    assert.equal(fCol.ctl.state(), "collecting");
    fCol.ctl.capture(22);
    await flushMicrotasks();
    assert.equal(fCol.listCalls.length, 1, "capture ignored while collecting");
    assert.equal(fCol.captureCalls.length, 1);

    fCol.stepRaf();
    await flushMicrotasks();
    fCol.stepRaf();
    await collectPromise;

    fCol.emitEvent({
      type: "frozen",
      frame: { id, target: 10, source: "main", viewport: { width: 800, height: 600 }, png_base64: VALID_PNG_B64, snapshot: null },
    });
    assert.equal(fCol.ctl.state(), "review");
    fCol.ctl.capture(22);
    await flushMicrotasks();
    assert.equal(fCol.listCalls.length, 1, "capture ignored while in review");
    assert.equal(fCol.captureCalls.length, 1);
  } finally { fCol.cleanup(); }
});

test("ShellCamera.capture validates receiver pin, dead entry, unknown target, list error, and absent capture", async () => {
  // No receiver
  const fNoPin = createShellFixture({ withCapture: true, pin: null });
  try {
    fNoPin.ctl.capture(10);
    await flushMicrotasks();
    assert.equal(fNoPin.ctl.state(), "idle");
    assert.deepEqual(fNoPin.toasts, ["js.camera.nosession"]);
    assert.equal(fNoPin.listCalls.length, 0);
    assert.equal(fNoPin.captureCalls.length, 0);
  } finally { fNoPin.cleanup(); }

  // Dead entry
  const fDead = createShellFixture({ withCapture: true });
  try {
    fDead.ctl.capture(10, { rid: "stale-session", label: "Old" });
    await flushMicrotasks();
    assert.equal(fDead.ctl.state(), "idle");
    assert.deepEqual(fDead.toasts, ["js.camera.cancelled"]);
    assert.equal(fDead.listCalls.length, 0);
    assert.equal(fDead.captureCalls.length, 0);
  } finally { fDead.cleanup(); }

  // Unknown target
  const fUnknown = createShellFixture({ withCapture: true });
  try {
    fUnknown.ctl.capture(999);
    await flushMicrotasks();
    assert.equal(fUnknown.ctl.state(), "idle");
    assert.deepEqual(fUnknown.toasts, ["js.camera.failed"]);
    assert.equal(fUnknown.captureCalls.length, 0);
  } finally { fUnknown.cleanup(); }

  // List rejection
  const fErr = createShellFixture({ withCapture: true, listImpl: () => Promise.reject(new Error("list err")) });
  try {
    fErr.ctl.capture(10);
    await flushMicrotasks();
    assert.equal(fErr.ctl.state(), "idle");
    assert.deepEqual(fErr.toasts, ["js.camera.failed"]);
    assert.equal(fErr.captureCalls.length, 0);
  } finally { fErr.cleanup(); }

  // Host without capture
  const fNoCap = createShellFixture({ withCapture: false });
  try {
    fNoCap.ctl.capture(10);
    await flushMicrotasks();
    assert.equal(fNoCap.ctl.state(), "idle");
    assert.deepEqual(fNoCap.toasts, []);
    assert.equal(fNoCap.listCalls.length, 0);
    assert.equal(fNoCap.armCalls.length, 0);
  } finally { fNoCap.cleanup(); }
});

test("ShellCamera.capture ignores stale list reply after toggle()/abort", async () => {
  const listDeferred = deferred<CaptureTarget[]>();
  const f = createShellFixture({ withCapture: true, listImpl: () => listDeferred.promise });
  try {
    f.ctl.capture(10);
    assert.equal(f.ctl.state(), "arming");
    await flushMicrotasks();
    assert.equal(f.listCalls.length, 1);

    f.ctl.toggle(); // abort while list() is pending
    assert.equal(f.ctl.state(), "idle");

    listDeferred.resolve([{ id: 10, source: "main", label: "Werkschaft" }]);
    await flushMicrotasks();
    assert.equal(f.ctl.state(), "idle");
    assert.equal(f.captureCalls.length, 0, "stale list reply must not start a capture");
    assert.deepEqual(f.toasts, []);
  } finally { f.cleanup(); }
});

test("controller ignores shortcut events on its own onEvent listener", async () => {
  const f = createShellFixture({ withCapture: true });
  try {
    f.emitEvent({ type: "shortcut", target: 10 });
    await flushMicrotasks();
    assert.equal(f.ctl.state(), "idle");
    assert.equal(f.listCalls.length, 0);
    assert.equal(f.captureCalls.length, 0);
    assert.deepEqual(f.toasts, []);
  } finally { f.cleanup(); }
});

test("validFrozen bounds the encoded host PNG at the 64 MiB base64 envelope", () => {
  assert.equal(FROZEN_MAX_PNG_BYTES, 64 * 1024 * 1024);
  const armed = { id: "capture", target: 10, source: "main" } as const;
  const frame = { ...armed, viewport: { width: 800, height: 600 }, snapshot: null };
  const max = Math.ceil(FROZEN_MAX_PNG_BYTES / 3) * 4;
  for (const length of [0, VALID_PNG_B64.length, max, max + 4]) {
    const raw = { ...frame, png_base64: "A".repeat(length) };
    assert.equal(validFrozen(raw, armed) !== null, length > 0 && length <= max);
  }
});

async function freeze(f: ReturnType<typeof createShellFixture>): Promise<string> {
  f.ctl.capture(10);
  await flushMicrotasks();
  const id = f.captureCalls.at(-1)!.id;
  f.emitEvent({
    type: "frozen",
    frame: { id, target: 10, source: "main", viewport: { width: 800, height: 600 }, png_base64: VALID_PNG_B64, snapshot: null },
  });
  return id;
}

for (const end of ["applied", "cancel", "pagehide", "dispose", "stale pin", "host cancelled"] as const) {
  test("review releases native suppression exactly once on " + end, async () => {
    const f = createShellFixture();
    try {
      const id = await freeze(f);
      assert.equal(f.ctl.state(), "review");
      assert.deepEqual(f.cancelCalls, []);
      const review = f.reviews[0]!;
      switch (end) {
        case "applied": case "cancel": review.close(end); break;
        case "pagehide": f.doc.defaultView.dispatchEvent(new Event("pagehide")); break;
        case "dispose": f.ctl.dispose(); break;
        case "stale pin": f.setAlive(false); f.ctl.check(); break;
        case "host cancelled": f.emitEvent({ type: "cancelled", id, reason: "invalidated" }); break;
      }
      assert.equal(f.ctl.state(), "idle");
      assert.deepEqual(review.reasons, [end === "applied" ? "applied" : "cancel"]);
      assert.deepEqual(f.toasts, end === "stale pin" ? ["js.camera.cancelled"] : []);
      f.doc.defaultView.dispatchEvent(new Event("pagehide"));
      f.ctl.dispose();
      assert.equal(getEventListeners(f.doc.defaultView, "pagehide").length, 0);
      // A host cancellation has already released the frozen state.
      assert.deepEqual(f.cancelCalls, end === "host cancelled" ? [] : [id]);
    } finally { f.cleanup(); }
  });
}

test("a failed dialog mount releases the frozen capture and returns to idle", async () => {
  const f = createShellFixture();
  try {
    f.host.openReview = () => { throw new Error("dialog unavailable"); };
    const id = await freeze(f);
    assert.equal(f.ctl.state(), "idle");
    assert.deepEqual(f.cancelCalls, [id]);
    assert.deepEqual(f.toasts, ["js.camera.failed"]);
  } finally { f.cleanup(); }
});

async function enterReview(f: ReturnType<typeof createShellFixture>): Promise<string> {
  f.ctl.capture(10, { rid: "sess-1", label: "Session 1" });
  await flushMicrotasks();
  const id = f.captureCalls.at(-1)!.id;
  f.emitEvent({
    type: "frozen",
    frame: { id, target: 10, source: "main", viewport: { width: 640, height: 480 }, png_base64: VALID_PNG_B64, snapshot: null },
  });
  assert.equal(f.ctl.state(), "review");
  return id;
}

test("canCopyCapture requires both capture.clipboard.v1 and a copy() method", () => {
  const copy = () => Promise.resolve({ ok: true as const });
  const caps = capsOf(["capture.clipboard.v1"]);
  assert.equal(canCopyCapture({ copy }, caps), true);
  assert.equal(canCopyCapture({ copy }, capsOf(["capture.window.v1"])), false, "missing capability");
  assert.equal(canCopyCapture({}, caps), false, "older bridge without copy");
  assert.equal(canCopyCapture({ copy: "nope" }, caps), false, "non-function copy");
  assert.equal(canCopyCapture({ copy }, null), false);
  assert.equal(canCopyCapture({ copy }, undefined), false);
  assert.equal(canCopyCapture(null, caps), false);
  assert.equal(canCopyCapture(undefined, caps), false);
});

test("isWindowCamera still accepts an older bridge without copy()", () => {
  const f = createShellFixture({ withCapture: true });
  try {
    assert.equal("copy" in f.camera, false);
    assert.equal(isWindowCamera(f.camera), true);
    assert.equal(isWindowCamera({ ...f.camera, copy: () => Promise.resolve({ ok: true as const }) }), true);
  } finally { f.cleanup(); }
});

test("review gets a copy bridge only with capability and copy(); the bridge forwards payloads unchanged", async () => {
  const writes: unknown[] = [];
  const copyImpl: NonNullable<WindowCamera["copy"]> = function (this: unknown, payload) {
    writes.push(payload);
    return Promise.resolve({ ok: true as const });
  };
  for (const [caps, impl, expect] of [
    [["capture.clipboard.v1"], copyImpl, true],
    [["capture.window.v1"], copyImpl, false],
    [["capture.clipboard.v1"], undefined, false],
    [undefined, copyImpl, false],
  ] as const) {
    const f = createShellFixture({ withCapture: true, mac: true, caps: caps ? [...caps] : undefined, copyImpl: impl });
    try {
      await enterReview(f);
      const bridge = f.reviews[0]!.frozen.copy;
      assert.equal(!!bridge, expect);
      if (bridge) {
        assert.equal(bridge.mac, true);
        const png = new Uint8Array([1, 2, 3]);
        assert.deepEqual(await bridge.write({ png, text: "x" }), { ok: true });
        assert.deepEqual(writes.at(-1), { png, text: "x" });
      }
    } finally { f.cleanup(); }
  }
});

test("relayed copy events reach only the open review with a matching id", async () => {
  const f = createShellFixture({
    withCapture: true, caps: ["capture.clipboard.v1"], copyImpl: () => Promise.resolve({ ok: true as const }),
  });
  try {
    // No review yet: a relayed copy is dropped.
    f.emitEvent({ type: "copy", id: "nothing", mode: "bundle" });
    const id = await enterReview(f);
    const review = f.reviews[0]!;
    f.emitEvent({ type: "copy", id: "stale-" + id, mode: "bundle" });
    assert.deepEqual(review.copies, [], "stale id ignored");
    f.emitEvent({ type: "copy", id, mode: "bogus" } as unknown as CaptureEvent);
    assert.deepEqual(review.copies, [], "unknown mode ignored");
    f.emitEvent({ type: "copy", id, mode: "bundle" });
    f.emitEvent({ type: "copy", id, mode: "image-only" });
    assert.deepEqual(review.copies, ["bundle", "image-only"]);
    assert.equal(f.ctl.state(), "review");
    review.close("copied");
    assert.equal(f.ctl.state(), "idle");
    f.emitEvent({ type: "copy", id, mode: "bundle" });
    assert.deepEqual(review.copies, ["bundle", "image-only"], "closed review ignores late relays");
  } finally { f.cleanup(); }
});
