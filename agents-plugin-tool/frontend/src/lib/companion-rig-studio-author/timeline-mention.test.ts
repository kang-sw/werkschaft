import assert from "node:assert/strict";
import { test } from "node:test";
import { createTimelineMentionHandler } from "./timeline-mention.ts";
import type { StudioBridge } from "./bridge.ts";

function globals(playTime: unknown = 0.44, status = "stopped", selectedKey = "clip") {
  const posts: unknown[] = [], toasts: string[] = [], copied: string[] = [];
  const frame = {
    hidden: false,
    src: "https://studio.test/chat",
    contentWindow: { postMessage: (message: unknown, target: string) => posts.push({ message, target }) },
    getAttribute: () => "https://studio.test/chat",
    contentDocument: { getElementById: () => ({}) },
  };
  const doc = {
    getElementById: (id: string) => id === "studioChat" ? frame : id === "studioAgentStatus" ? { dataset: { state: status } } : { classList: { contains: () => false } },
    querySelectorAll: () => [],
  } as unknown as Document;
  const previous = {
    location: Object.getOwnPropertyDescriptor(globalThis, "location"),
    navigator: Object.getOwnPropertyDescriptor(globalThis, "navigator"),
    window: Object.getOwnPropertyDescriptor(globalThis, "window"),
  };
  Object.defineProperty(globalThis, "location", { configurable: true, value: { origin: "https://studio.test" } });
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: { clipboard: { writeText: async (text: string) => copied.push(text) } } });
  Object.defineProperty(globalThis, "window", { configurable: true, value: {
    WsRigStudio: { getState: () => ({ playTime, selectedKey }) },
    wsT: (key: string, text: string) => `${key}: ${text}`,
  } });
  const restore = () => {
    for (const [key, descriptor] of Object.entries(previous)) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else Reflect.deleteProperty(globalThis, key);
    }
  };
  const S = { showToast: (text: string) => toasts.push(text) } as unknown as StudioBridge;
  return { doc, frame, posts, toasts, copied, S, restore };
}

function event(extra: Record<string, unknown> = {}) {
  let prevented = false;
  return {
    code: "KeyC", key: "ㅊ", target: { closest: () => null },
    preventDefault() { prevented = true; }, get prevented() { return prevented; }, ...extra,
  } as unknown as KeyboardEvent;
}
function wasPrevented(ev: KeyboardEvent): boolean { return (ev as KeyboardEvent & { prevented: boolean }).prevented; }

test("KeyC, including Korean IME, posts a non-focusing timeline mention", () => {
  const f = globals(0.44), handle = createTimelineMentionHandler(f.S, f.doc);
  try {
    handle(event());
    assert.deepEqual(f.posts, [{ message: { wsCompanionCompact: "studio-insert-text", text: "[t 0.44s]", focus: false }, target: "https://studio.test" }]);
    assert.deepEqual(f.toasts, ["[t 0.44s]"]);
  } finally { f.restore(); }
});

test("shortcut guards reject composing, repeats, modifiers, inputs and visible modals", () => {
  for (const extra of [{ isComposing: true }, { repeat: true }, { ctrlKey: true }, { metaKey: true }, { altKey: true },
    { target: { closest: () => ({}) } }, { defaultPrevented: true }]) {
    const f = globals(), handle = createTimelineMentionHandler(f.S, f.doc);
    try { handle(event(extra)); assert.equal(f.posts.length, 0, JSON.stringify(extra)); } finally { f.restore(); }
  }
  const f = globals();
  const modalDoc = Object.assign(f.doc, { querySelectorAll: () => [{ closest: () => null, getAttribute: () => null }] }) as unknown as Document;
  try { createTimelineMentionHandler(f.S, modalDoc)(event()); assert.equal(f.posts.length, 0); } finally { f.restore(); }
});

test("closed chat falls back to clipboard and a localized copy toast", async () => {
  const f = globals(0.68, "closed"), handle = createTimelineMentionHandler(f.S, f.doc);
  try {
    handle(event());
    await new Promise(resolve => setImmediate(resolve));
    assert.deepEqual(f.posts, []);
    assert.deepEqual(f.copied, ["[t 0.68s]"]);
    assert.deepEqual(f.toasts, ["js.toast.copied: [t 0.68s]"]);
  } finally { f.restore(); }
});

test("empty selections, missing runtimes, thrown state, and invalid playheads have no side effects", () => {
  const cases: Array<[() => ReturnType<typeof globals>, boolean]> = [
    [() => globals(0.44, "stopped", ""), false],
    [() => {
      const f = globals();
      Object.defineProperty(globalThis, "window", { configurable: true, value: { WsRigStudio: { getState: () => ({ selectedKey: "clip", playTime: undefined }) } } });
      return f;
    }, false],
    [() => globals(Number.NaN), false],
    [() => globals(Number.POSITIVE_INFINITY), false],
    [() => globals(), true],
  ];
  for (const [index, [make, missingRuntime]] of cases.entries()) {
    const f = make();
    try {
      if (f.posts.length) throw new Error("fixture setup unexpectedly posted");
      if (missingRuntime) Object.defineProperty(globalThis, "window", { configurable: true, value: { wsT: () => "localized" } });
      const handle = createTimelineMentionHandler(f.S, f.doc);
      const ev = event(); handle(ev);
      assert.equal(f.posts.length, 0, `posts case ${index}`); assert.equal(f.copied.length, 0, `copied case ${index}`); assert.equal(f.toasts.length, 0, `toasts case ${index}`); assert.equal(wasPrevented(ev), false, `prevented case ${index}`);
    } finally { f.restore(); }
  }
  const throwing = globals();
  try {
    Object.defineProperty(globalThis, "window", { configurable: true, value: { WsRigStudio: { getState: () => { throw new Error("not ready"); } } } });
    const ev = event(); createTimelineMentionHandler(throwing.S, throwing.doc)(ev);
    assert.equal(wasPrevented(ev), false); assert.deepEqual(throwing.posts, []); assert.deepEqual(throwing.toasts, []);
  } finally { throwing.restore(); }
});

test("a selected clip at time zero inserts a valid mention", () => {
  const f = globals(0, "stopped", "clip"), handle = createTimelineMentionHandler(f.S, f.doc);
  try {
    const ev = event(); handle(ev);
    assert.equal((f.posts[0] as { message: { text: string } }).message.text, "[t 0.00s]");
    assert.equal(wasPrevented(ev), true);
  } finally { f.restore(); }
});
