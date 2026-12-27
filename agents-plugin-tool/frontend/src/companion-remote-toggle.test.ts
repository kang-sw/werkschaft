import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";
import type { TestContext } from "node:test";

class Element extends EventTarget {
  children: Element[] = [];
  attributes: Record<string, string> = {};
  textContent = "";
  className = "";
  title = "";
  hidden = false;
  type = "";
  innerHTML = "";
  _disabled = false;
  settled?: () => void;
  get disabled() { return this._disabled; }
  set disabled(value: boolean) {
    const wasBusy = this._disabled;
    this._disabled = value;
    if (wasBusy && !value) this.settled?.();
  }
  setAttribute(key: string, value: string) { this.attributes[key] = value; }
  append(child: Element) { this.children.push(child); }
  remove() {}
}
let fixtureID = 0;
type Binding = "unbound" | "remote_bound";
async function fixture(t: TestContext, initial = "stale", enabled = false) {
  const bindings = new Map<string, Binding>();
  const calls: [string, Binding][] = [];
  const reads: string[] = [];
  const refreshes: boolean[] = [];
  const doc = Object.assign(new EventTarget(), {
    body: new Element(), createElement: () => new Element(), querySelector: () => null,
  });
  let brain = "fresh", confirm = true;
  let onConfirm = () => {};
  let onSet = async (_id: string, _mode: Binding) => {};
  const win = {
    wsT: (key: string) => key,
    wsConfirm: async () => { onConfirm(); return confirm; },
    wsCompanionRemoteInit: { replyId: initial, enabled },
    wsRemoteBinding: {
      get: (id: string) => bindings.get(id),
      observe: () => () => {},
      refresh: async (force?: boolean) => { refreshes.push(!!force); bindings.set(brain, "unbound"); },
      set: async (id: string, mode: Binding) => { calls.push([id, mode]); await onSet(id, mode); bindings.set(id, mode); },
    },
    wsCompanionRemote: undefined as undefined | { mount(host: HTMLElement, cls: string): unknown },
  };
  for (const [key, value] of Object.entries({
    window: win, document: doc,
    fetch: async (path: string) => {
      reads.push(path);
      return { ok: true, json: async () => path.endsWith("/brain") ? { replyId: brain } : { connection_state: "connected", paired_count: 1 } };
    },
  })) {
    const old = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
    t.after(() => { if (old) Object.defineProperty(globalThis, key, old); else Reflect.deleteProperty(globalThis, key); });
  }
  await import(`./companion-remote-toggle.ts?fixture=${++fixtureID}`);
  const host = new Element();
  win.wsCompanionRemote!.mount(host as unknown as HTMLElement, "toggle");
  const button = host.children[0]!;
  return {
    bindings, calls, reads, refreshes, doc, button, win,
    onRefresh: (action: (force?: boolean) => Promise<void>) => { win.wsRemoteBinding.refresh = action; },
    brain: (id: string) => { brain = id; },
    confirm: (value: boolean, action = () => {}) => { confirm = value; onConfirm = action; },
    onSet: (action: typeof onSet) => { onSet = action; },
    click: () => new Promise<void>((resolve) => { button.settled = resolve; button.dispatchEvent(new Event("click")); }),
    handoff: (replyId: string) => doc.dispatchEvent(new CustomEvent("ws-companion-brain-state", { detail: { replyId } })),
  };
}

test("stale non-directory ID resolves Brain and forces directory refresh before enabling", async (t) => {
  const f = await fixture(t);
  await f.click();
  assert.deepEqual(f.calls, [["fresh", "remote_bound"]]);
  assert.deepEqual(f.refreshes, [true]);
  assert.equal(f.reads.filter(p => p.endsWith("/brain")).length, 1);
  assert.equal(f.button.attributes["aria-pressed"], "true");
});

test("known target skips Brain launch and refresh; disabling needs no confirmation", async (t) => {
  const f = await fixture(t, "known", true);
  f.bindings.set("known", "remote_bound");
  f.confirm(false);
  await f.click();
  assert.deepEqual(f.calls, [["known", "unbound"]]);
  assert.deepEqual(f.reads, []);
  assert.deepEqual(f.refreshes, []);
});

test("cancelled enabling leaves binding untouched and button usable", async (t) => {
  const f = await fixture(t);
  f.confirm(false);
  await f.click();
  assert.deepEqual(f.calls, []);
  assert.equal(f.button.disabled, false);
  assert.equal(f.button.attributes["aria-pressed"], "false");
});

test("confirmation handoff resolves missing replacement before mutation", async (t) => {
  const f = await fixture(t, "known");
  f.bindings.set("known", "unbound");
  f.confirm(true, () => { f.brain("replacement"); f.handoff("missing"); });
  await f.click();
  assert.deepEqual(f.calls, [["replacement", "remote_bound"]]);
  assert.deepEqual(f.refreshes, [true]);
});

test("404 unknown_session resolves replacement and retries once with confirmed intent", async (t) => {
  const f = await fixture(t, "known");
  f.bindings.set("known", "unbound");
  f.onSet(async () => {
    if (f.calls.length === 1) { f.brain("replacement"); throw { status: 404, code: "unknown_session" }; }
  });
  await f.click();
  assert.deepEqual(f.calls, [["known", "remote_bound"], ["replacement", "remote_bound"]]);
  assert.deepEqual(f.refreshes, [true]);
  assert.equal(f.button.attributes["aria-pressed"], "true");
});

for (const error of [{ status: 403, code: "unknown_session" }, { status: 404, code: "not_found" }, new Error("network"), null]) {
  test(`other failures are not retried: ${JSON.stringify(error)}`, async (t) => {
    const f = await fixture(t, "known");
    f.bindings.set("known", "unbound");
    f.onSet(async () => { throw error; });
    await f.click();
    assert.equal(f.calls.length, 1);
    assert.deepEqual(f.reads, []);
    assert.equal(f.doc.body.children.at(-1)?.textContent, "js.companion.remote.error");
    assert.equal(f.button.disabled, false);
  });
}

test("second unknown_session fails without a third write", async (t) => {
  const f = await fixture(t, "known");
  f.bindings.set("known", "unbound");
  f.onSet(async () => { throw { status: 404, code: "unknown_session" }; });
  await f.click();
  assert.equal(f.calls.length, 2);
  assert.equal(f.doc.body.children.at(-1)?.textContent, "js.companion.remote.error");
});

test("empty Brain resolution never writes stale target", async (t) => {
  const f = await fixture(t);
  f.brain("");
  await f.click();
  assert.deepEqual(f.calls, []);
  assert.equal(f.doc.body.children.at(-1)?.textContent, "js.companion.remote.error");
});

test("busy toggle suppresses duplicate clicks", async (t) => {
  const f = await fixture(t, "known");
  f.bindings.set("known", "unbound");
  let release!: () => void;
  f.onSet(() => new Promise<void>(resolve => { release = resolve; }));
  const done = f.click();
  await Promise.resolve(); await Promise.resolve();
  f.button.dispatchEvent(new Event("click"));
  release();
  await done;
  assert.equal(f.calls.length, 1);
});

test("unknown_session during disabling retries unbound without reconfirming", async (t) => {
  const f = await fixture(t, "known", true);
  f.bindings.set("known", "remote_bound");
  f.confirm(false);
  f.onSet(async () => {
    if (f.calls.length === 1) throw { status: 404, code: "unknown_session" };
  });
  await f.click();
  assert.deepEqual(f.calls, [["known", "unbound"], ["fresh", "unbound"]]);
  assert.equal(f.button.attributes["aria-pressed"], "false");
  assert.equal(f.reads.some(p => p.endsWith("/status")), false);
});

test("directory refresh failure prevents mutation and restores button", async (t) => {
  const f = await fixture(t);
  f.onRefresh(async () => { throw new Error("directory unavailable"); });
  await f.click();
  assert.deepEqual(f.calls, []);
  assert.equal(f.button.disabled, false);
  assert.equal(f.doc.body.children.at(-1)?.textContent, "js.companion.remote.error");
});

test("initial empty ID resolves Brain before enabling", async (t) => {
  const f = await fixture(t, "");
  await f.click();
  assert.deepEqual(f.calls, [["fresh", "remote_bound"]]);
  assert.deepEqual(f.refreshes, [true]);
});

// Load the entire classic fragment so these checks exercise the HTTP-to-bridge
// error contract used by the toggle, including rcSetBinding's actual parser.
async function actualBridgeFixture(t: TestContext, failures: number, nonJSON = false, local = true) {
  const f = await fixture(t, "known");
  const docEl = { hasAttribute: (name: string) => local && name === "data-sysopen" };
  const bridgeDoc = Object.assign(f.doc, { documentElement: docEl });
  const captureWin = Object.assign(f.win, { document: bridgeDoc, addEventListener: () => {} });
  const captureSource = readFileSync(new URL("../../internal/wsdashboard/assets/dashboard-frontend-capture.js", import.meta.url), "utf8");
  runInContext(captureSource, createContext({ window: captureWin, document: { documentElement: docEl, addEventListener: () => {} } }), { filename: "dashboard-frontend-capture.js" });
  const puts: { path: string; binding: Binding }[] = [];
  const directoryReads: string[] = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async (input: string, init?: RequestInit) => {
    if (input === "/api/remote/sessions") {
      directoryReads.push(input);
      return { ok: true, json: async () => ({ entries: [{ session_reply_id: "fresh", binding_mode: "unbound" }] }) };
    }
    if (input.endsWith("/binding")) {
      const binding = (JSON.parse(init!.body as string) as { binding_mode: Binding }).binding_mode;
      puts.push({ path: input, binding });
      assert.equal(init?.method, "PUT");
      if (puts.length <= failures) return {
        ok: false, status: 404,
        json: async () => {
          if (nonJSON) throw new SyntaxError("Unexpected HTML containing secret");
          return { error: { code: "unknown_session", message: "unknown session" } };
        },
      };
      return { ok: true, json: async () => ({ entry: { session_reply_id: "fresh", binding_mode: binding } }) };
    }
    return originalFetch(input, init);
  }) as typeof fetch;
  const context = createContext({ window: f.win, doc: bridgeDoc, shell: false, fetch: globalThis.fetch });
  const source = readFileSync(new URL("../../internal/wsdashboard/assets/dashboard-remote-chat.js", import.meta.url), "utf8");
  runInContext(source, context, { filename: "dashboard-remote-chat.js" });
  runInContext('rcDirectory([{session_reply_id:"known",binding_mode:"unbound"}])', context);
  return { ...f, puts, directoryReads };
}

test("actual classic binding bridge exposes HTTP unknown_session so toggle replaces target and succeeds", async (t) => {
  const f = await actualBridgeFixture(t, 1);
  await f.click();
  assert.deepEqual(f.puts, [
    { path: "/api/remote/sessions/known/binding", binding: "remote_bound" },
    { path: "/api/remote/sessions/fresh/binding", binding: "remote_bound" },
  ]);
  assert.equal(f.reads.filter(path => path.endsWith("/brain")).length, 1);
  assert.equal(f.directoryReads.length, 1);
  assert.equal(f.win.wsRemoteBinding.get("fresh"), "remote_bound");
  assert.equal(f.button.attributes["aria-pressed"], "true");
  assert.equal(f.doc.body.children.length, 0);
});

test("actual classic binding bridge second HTTP unknown_session stops at two writes", async (t) => {
  const f = await actualBridgeFixture(t, 2);
  await f.click();
  assert.equal(f.puts.length, 2);
  assert.equal(f.puts[1]?.path, "/api/remote/sessions/fresh/binding");
  assert.equal(f.directoryReads.length, 1);
  assert.equal(f.button.disabled, false);
  assert.equal(f.button.attributes["aria-pressed"], "false");
  assert.equal(f.doc.body.children.at(-1)?.textContent, "js.companion.remote.error");
});

test("actual classic bridge handles non-JSON HTTP failure without retry or response-text leak", async (t) => {
  const f = await actualBridgeFixture(t, Infinity, true);
  await assert.rejects(f.win.wsRemoteBinding.set("known", "remote_bound"), (cause: unknown) => {
    const error = cause as Error & { status: number; code?: string };
    assert.equal(error.message, "Binding update refused");
    assert.equal(error.status, 404);
    assert.equal(error.code, undefined);
    return true;
  });
  f.puts.length = 0;
  await f.click();
  assert.equal(f.puts.length, 1);
  assert.equal(f.directoryReads.length, 0);
  assert.equal(f.button.disabled, false);
  assert.equal(f.doc.body.children.at(-1)?.textContent, "js.companion.remote.error");
});

test("actual classic binding bridge skips /api/remote/sessions directory refresh for non-local viewers", async (t) => {
  const f = await actualBridgeFixture(t, 0, false, false);
  await f.win.wsRemoteBinding.refresh(true);
  assert.equal(f.directoryReads.length, 0);
});
