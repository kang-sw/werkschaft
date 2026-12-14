import assert from "node:assert/strict";
import test from "node:test";
import { startViewFrame, type ViewFrameRuntimeWindow } from "./view-frame-runtime.ts";

type Listener = (event: unknown) => void;

class FakeResizeObserver {
  static last: FakeResizeObserver | null = null;
  callback: (entries: unknown[]) => void;
  observed: unknown[] = [];
  constructor(callback: (entries: unknown[]) => void) { this.callback = callback; FakeResizeObserver.last = this; }
  observe(target: unknown): void { this.observed.push(target); }
  report(blockSize: number): void { this.callback([{ borderBoxSize: [{ blockSize }], contentRect: { height: blockSize - 10 } }]); }
}

function setup() {
  const root = { textContent: "" };
  const source = { textContent: JSON.stringify("") };
  const docListeners = new Map<string, Listener>();
  const theme: { value: string | null } = { value: null };
  const doc = {
    getElementById: (id: string) => (id === "root" ? root : id === "wsv-source" ? source : null),
    addEventListener: (type: string, fn: Listener) => { docListeners.set(type, fn); },
    documentElement: { setAttribute: (name: string, value: string) => { if (name === "data-theme") theme.value = value; } },
  };
  const posted: Array<{ message: unknown; origin: string }> = [];
  const parent = { postMessage: (message: unknown, origin: string) => { posted.push({ message, origin }); } };
  let onMessage: Listener = () => {};
  const win: ViewFrameRuntimeWindow = {
    parent,
    addEventListener: (_type, fn) => { onMessage = fn as Listener; },
    ResizeObserver: FakeResizeObserver as unknown as typeof ResizeObserver,
  };
  startViewFrame(win, doc as unknown as Document);
  return { root, parent, posted, theme, docListeners, message: (event: unknown) => onMessage(event) };
}

test("height is posted to the parent only when its ceiling changes", () => {
  const { root, posted } = setup();
  const ro = FakeResizeObserver.last!;
  assert.deepEqual(ro.observed, [root]);
  ro.report(100.2);
  ro.report(100.9);
  ro.report(140);
  assert.deepEqual(posted, [
    { message: { wbDoc: "height", height: 101 }, origin: "*" },
    { message: { wbDoc: "height", height: 140 }, origin: "*" },
  ]);
});

test("theme and size requests are honored only from the parent window", () => {
  const { parent, posted, theme, message, docListeners } = setup();
  const ro = FakeResizeObserver.last!;
  message({ source: parent, data: { wbDoc: "size" } });
  assert.equal(posted.length, 0);
  ro.report(80);
  message({ source: parent, data: { wbDoc: "size" } });
  docListeners.get("toggle")!({});
  assert.equal(posted.length, 3);

  message({ source: {}, data: { wbDoc: "theme", theme: "light" } });
  assert.equal(theme.value, null);
  message({ source: parent, data: { wbDoc: "theme", theme: "light" } });
  assert.equal(theme.value, "light");
  message({ source: parent, data: { wbDoc: "theme", theme: "<x>" } });
  assert.equal(theme.value, "dark");
  message({ source: parent, data: null });
  message({ source: {}, data: { wbDoc: "size" } });
  assert.equal(posted.length, 3);
});
