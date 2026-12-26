import assert from "node:assert/strict";
import { createRequire } from "node:module";
import test, { type TestContext } from "node:test";
import { runInNewContext } from "node:vm";
import type { RecoveryWindow } from "./capture.ts";
import { MARKER } from "./postmortem.ts";
import { installReporter } from "./reporter.ts";
import { validBatch, type Batch, type Breadcrumb } from "./wire.ts";

const origin = "http://127.0.0.1:8031";
const channel = "ws:frontend:breadcrumbs";
const { readAssetSource } = createRequire(import.meta.url)(
  "../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };
const asset = (name: string) => readAssetSource("wsdashboard", "dashboard-" + name + ".js");

function emit(target: EventTarget, type: string, fields: Record<string, unknown> = {}) {
  const event = new Event(type);
  // Resource and context events capture on window with an element as target.
  for (const [k, value] of Object.entries(fields)) Object.defineProperty(event, k, { value });
  target.dispatchEvent(event);
}

function storage() {
  const values = new Map<string, string>();
  const calls: string[] = [];
  return {
    values, calls,
    getItem(key: string) { calls.push("get " + key); return values.get(key) ?? null; },
    setItem(key: string, value: string) { calls.push("set " + key); values.set(key, value); },
    removeItem(key: string) { calls.push("remove " + key); values.delete(key); },
  };
}

type Report = Omit<Breadcrumb, "seq" | "t"> & { stack?: string; breadcrumbs: Breadcrumb[] };
type Message = Batch & { type: string; documentId: string };
type Options = {
  href?: string;
  parent?: RecoveryWindow;
  rid?: string;
  sysopen?: boolean;
  mirror?: boolean;
  storage?: ReturnType<typeof storage>;
  extras?: Record<string, unknown>;
  response?: () => Promise<{ status: number }>;
};

function browser(t: TestContext) {
  let now = 1_800_000_000_000, serial = 0;
  t.mock.method(Date, "now", () => now);
  const timers = new Map<number, { at: number; run: () => void }>();
  function advance(ms: number) {
    const end = now + ms;
    for (let i = 0; i < 1000; i++) {
      const next = [...timers].sort((a, b) => a[1].at - b[1].at)[0];
      if (!next || next[1].at > end) { now = end; return; }
      timers.delete(next[0]);
      now = next[1].at;
      next[1].run();
    }
    assert.fail("timer loop");
  }

  function page(options: Options = {}) {
    const attrs = new Map([["data-mode", "index"], ["data-assets", "current"]]);
    if (options.sysopen !== false) attrs.set("data-sysopen", "1");
    if (options.rid) {
      attrs.set("data-frame", "1");
      attrs.set("data-rid", options.rid);
    }
    const root = { getAttribute: (key: string) => attrs.get(key) ?? null, hasAttribute: (key: string) => attrs.has(key) };
    const doc = Object.assign(new EventTarget(), {
      documentElement: root, readyState: "loading", hidden: false, visibilityState: "visible",
      hasFocus: () => true, querySelector: () => null, getElementById: () => null,
    });
    const local = options.storage ?? storage();
    const reloads: (string | undefined)[] = [];
    const location = Object.assign(new URL(options.href ?? origin + "/"), {
      reload() { reloads.push(local.values.get(MARKER)); },
    });
    const posts: { url: string; init: RequestInit; body: Report }[] = [];
    const ipc: Batch[] = [];
    const messages: { data: Message; target: string }[] = [];
    let banners = 0;
    const win = Object.assign(new EventTarget(), {
      document: doc, location, sessionStorage: local, navigator: { userAgent: "Chrome" },
      console: { warn(..._args: unknown[]) {}, error(..._args: unknown[]) {} },
      WsFrontendRecoveryBanner: { show() { banners++; } },
      WsDesktopTitlebarInset: { bindModalCaps() {} },
      setTimeout(run: () => void, delay: number) {
        timers.set(++serial, { at: now + delay, run });
        return serial;
      },
      clearTimeout(id: number) { timers.delete(id); },
      fetch(url: string, init: RequestInit) {
        posts.push({ url, init, body: JSON.parse(String(init.body)) });
        return options.response?.() ?? Promise.resolve({ status: 204 });
      },
      postMessage(data: Message, target: string) { messages.push({ data: structuredClone(data), target }); },
    }, options.extras);
    const w = win as unknown as RecoveryWindow;
    Object.assign(w, { parent: options.parent ?? w, top: options.parent?.top ?? w });
    if (options.mirror) w.werkschaftFrontendLog = { mirror(batch) { ipc.push(structuredClone(batch)); } };
    runInNewContext(asset("frontend-capture"), { window: w, document: doc, Date });
    const log = w.WsFrontendLog!;
    assert.ok(installReporter(w));
    return { w, win, log, doc, attrs, local, reloads, posts, ipc, messages,
      banners: () => banners, kinds: () => posts.map(p => p.body.kind),
      entries: () => ipc.flatMap(b => b.entries),
      boot() { log.bootComplete!(); emit(doc, "DOMContentLoaded"); },
    };
  }
  return { page, advance, timers };
}

test("capture preserves context and reports script, resource, rejection, CSP and lost contexts", async t => {
  const { page, advance } = browser(t);
  const p = page({ mirror: true });
  p.boot();
  p.win.console.warn("warning");
  p.win.console.error("diagnostic");
  const target = { nodeType: 1, nodeName: "CANVAS" };
  emit(p.w, "webglcontextrestored", { target });
  emit(p.w, "contextrestored", { target });
  emit(p.w, "contextlost", { target: { nodeName: "div" } });
  emit(p.doc, "securitypolicyviolation", { blockedURI: origin + "/api/frontend-errors" });
  assert.equal(p.posts.length, 0);
  emit(p.w, "error", { message: "uncaught", filename: "/app.js", error: { stack: "at init" } });
  emit(p.w, "unhandledrejection", { reason: "rejected" });
  await Promise.resolve();
  emit(p.w, "error", { target: { nodeType: 1, nodeName: "SCRIPT", src: "/bundle.js" } });
  emit(p.doc, "securitypolicyviolation", { violatedDirective: "script-src", blockedURI: "/blocked.js" });
  await Promise.resolve();
  emit(p.w, "webglcontextlost", { target, statusMessage: "gpu" });
  emit(p.w, "contextlost", { target });
  assert.deepEqual(p.kinds(), ["error", "unhandledrejection", "resource-error", "csp", "webgl", "canvas"]);
  assert.deepEqual(p.posts.map(p => p.body.message), [
    "uncaught", "rejected", "script", "script-src", "webglcontextlost gpu", "contextlost",
  ]);
  assert.equal(p.posts[0]!.body.stack, "at init");
  assert.equal(p.posts[2]!.body.source, "/bundle.js");
  assert.equal(p.posts[3]!.body.source, "/blocked.js");
  for (const { url, init, body } of p.posts) {
    assert.equal(url, "/api/frontend-errors");
    assert.equal(init.method, "POST");
    assert.equal(new Headers(init.headers).get("Content-Type"), "application/json");
    assert.equal(init.credentials, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.keepalive, true);
    assert.equal(body.breadcrumbs.at(-1)?.kind, body.kind);
    assert.ok(validBatch({ entries: body.breadcrumbs }));
  }
  advance(100);
  assert.equal(p.banners(), 0);
  assert.equal(p.ipc.length, 1);
  assert.deepEqual(p.entries().slice(0, 4).map(e => e.message), ["install", "DOMContentLoaded", "warning", "diagnostic"]);
  assert.ok(!p.ipc[0]!.fatal);
});

test("missing boot and a sliding uncaught burst each signal fatal immediately with the newest evidence", t => {
  const { page, advance } = browser(t);
  const broken = page({ mirror: true });
  for (let i = 0; i < 60; i++) broken.win.console.warn("noise");
  emit(broken.doc, "DOMContentLoaded");
  assert.deepEqual(broken.kinds(), ["boot"]);
  assert.equal(broken.banners(), 1);
  assert.equal(broken.ipc[0]?.fatal, true);
  assert.equal(broken.entries().length, 32);
  assert.equal(broken.entries().at(-1)?.kind, "boot");

  const p = page({ mirror: true });
  p.boot();
  emit(p.w, "error", { message: "expired" });
  advance(5001);
  emit(p.w, "error", { message: "first" });
  emit(p.w, "unhandledrejection", { reason: "second" });
  assert.equal(p.banners(), 0);
  advance(4999);
  emit(p.w, "error", { message: "third" });
  assert.equal(p.banners(), 1);
  assert.equal(p.ipc.at(-1)?.fatal, true);
  assert.equal(p.entries().at(-1)?.message, "third");
});

test("HTTP limits two outstanding requests, coalesces pending kinds and restores cooldown and minute budgets", async t => {
  const { page, advance } = browser(t);
  const release: (() => void)[] = [];
  const p = page({ response: () => new Promise(resolve => release.push(() => resolve({ status: 204 }))) });
  emit(p.w, "error");
  emit(p.w, "unhandledrejection");
  for (let i = 0; i < 50; i++) emit(p.doc, "securitypolicyviolation", { violatedDirective: "rule-" + i });
  assert.deepEqual(p.kinds(), ["error", "unhandledrejection"]);
  release.shift()!();
  await Promise.resolve();
  assert.equal(p.posts[2]?.body.message, "rule-49");
  for (const finish of release) finish();
  await Promise.resolve();
  advance(4999);
  emit(p.doc, "securitypolicyviolation");
  assert.equal(p.posts.length, 3);
  advance(1);
  emit(p.doc, "securitypolicyviolation");
  assert.equal(p.posts.length, 4);

  const capped = page();
  for (let i = 0; i < 12; i++) {
    emit(capped.w, "error");
    emit(capped.w, "unhandledrejection");
    await Promise.resolve();
    advance(5000);
  }
  assert.equal(capped.posts.length, 20);
  emit(capped.w, "error");
  assert.equal(capped.posts.length, 21);
});

test("HTTP and mirror share a byte-bounded tail and reserve keepalive only within the aggregate quota", t => {
  const { page } = browser(t);
  const p = page({ mirror: true });
  for (let i = 0; i < 40; i++) p.win.console.warn("한".repeat(390), "😎".repeat(190), "more".repeat(60));
  emit(p.w, "error", { message: "한".repeat(1400), filename: "한".repeat(250), error: { stack: "한".repeat(750) } });
  emit(p.w, "unhandledrejection", { reason: "latest" });
  emit(p.doc, "DOMContentLoaded");
  assert.deepEqual(p.posts.map(p => p.init.keepalive), [true, false]);
  for (const { body, init } of p.posts) {
    assert.ok(Buffer.byteLength(String(init.body)) <= 65_536);
    assert.ok(Buffer.byteLength(body.message) <= 2048);
    assert.ok(Buffer.byteLength(body.source ?? "") <= 512);
    assert.ok(Buffer.byteLength(body.stack ?? "") <= 4096);
    assert.ok(body.breadcrumbs.length > 1 && body.breadcrumbs.length < 32);
    assert.ok(validBatch({ entries: body.breadcrumbs }));
    assert.equal(body.breadcrumbs.at(-1)?.kind, body.kind);
  }
  assert.ok(validBatch(p.ipc[0]));
  assert.equal(p.entries().at(-1)?.kind, "boot");
});

test("LAN never posts and a 404 or rejected fetch neither recurses nor disables capture", async t => {
  const { page, advance } = browser(t);
  const lan = page({ href: "http://192.168.0.5:8031/" });
  emit(lan.doc, "DOMContentLoaded");
  emit(lan.w, "error");
  assert.equal(lan.banners(), 1);
  assert.equal(lan.posts.length, 0);
  const proxiedLan = page({ sysopen: false });
  emit(proxiedLan.doc, "DOMContentLoaded");
  emit(proxiedLan.w, "error");
  assert.equal(proxiedLan.banners(), 1);
  assert.equal(proxiedLan.posts.length, 0);
  for (const response of [async () => ({ status: 404 }), async () => { throw new Error("offline"); }]) {
    const p = page({ response });
    p.boot();
    // The later login wrapper must never receive diagnostic requests.
    let wrapped = 0;
    p.win.fetch = async () => { wrapped++; return { status: 403 }; };
    emit(p.w, "error");
    emit(p.w, "unhandledrejection");
    await Promise.resolve();
    advance(60_000);
    emit(p.w, "error");
    await Promise.resolve();
    assert.equal(wrapped, 0);
    assert.deepEqual(p.kinds(), ["error", "unhandledrejection", "error"]);
    assert.equal(p.banners(), 0);
    assert.deepEqual(Array.from(p.log.snapshot().entries, e => e.kind),
      ["lifecycle", "lifecycle", "error", "unhandledrejection", "error"]);
  }
});

test("hidden work stops, resumes once and is discarded on final pagehide", t => {
  const { page, timers, advance } = browser(t);
  const p = page({ mirror: true });
  p.boot();
  p.doc.hidden = true;
  emit(p.doc, "visibilitychange");
  emit(p.doc, "securitypolicyviolation");
  p.win.console.warn("hidden");
  assert.equal(timers.size, 0);
  assert.equal(p.posts.length, 0);
  emit(p.w, "error", { message: "lone error" });
  assert.deepEqual(p.kinds(), []);
  assert.equal(p.ipc.length, 0);
  p.doc.hidden = false;
  emit(p.doc, "visibilitychange");
  assert.deepEqual(p.kinds(), ["csp", "error"]);
  advance(100);
  assert.equal(p.ipc.length, 1);
  assert.equal(p.entries().filter(e => e.message === "hidden").length, 1);
  p.win.console.warn("pending");
  emit(p.w, "pagehide", { persisted: false });
  assert.equal(timers.size, 0);
  emit(p.w, "unhandledrejection");
  assert.deepEqual(p.kinds(), ["csp", "error"]);
  assert.equal(p.log.documentId, undefined);
});

test("hidden nonfatal reports wait for visibility or persisted pageshow and drain once", async t => {
  const { page, advance } = browser(t);
  for (const resume of ["visibility", "restore"]) {
    const p = page();
    p.boot();
    p.doc.hidden = true;
    emit(p.doc, "visibilitychange");
    const warning = "ResizeObserver loop completed with undelivered notifications.";
    emit(p.w, "error", { message: warning });
    emit(p.w, "unhandledrejection", { reason: "lone rejection" });
    assert.deepEqual(p.kinds(), []);
    assert.equal(p.banners(), 0);

    if (resume === "restore") emit(p.w, "pagehide", { persisted: true });
    p.doc.hidden = false;
    if (resume === "restore") emit(p.w, "pageshow", { persisted: true });
    else emit(p.doc, "visibilitychange");
    const expected = [warning, "lone rejection"];
    assert.deepEqual(p.posts.map(post => post.body.message), expected, resume);
    await Promise.resolve();
    advance(5001); // A duplicate drain must not pass just because of the per-kind cooldown.
    emit(p.doc, "visibilitychange");
    assert.deepEqual(p.posts.map(post => post.body.message), expected, resume);
  }
});

test("final pagehide discards deferred errors even when an in-flight POST later drains", async t => {
  const { page } = browser(t);
  const p = page();
  p.boot();
  emit(p.doc, "securitypolicyviolation");
  p.doc.hidden = true;
  emit(p.doc, "visibilitychange");
  emit(p.w, "error", { message: "deferred" });
  assert.deepEqual(p.kinds(), ["csp"]);
  emit(p.w, "pagehide", { persisted: false });
  p.doc.hidden = false;
  await Promise.resolve(); // The first POST's finally block attempts to drain the queue.
  emit(p.doc, "visibilitychange");
  emit(p.w, "pageshow", { persisted: true });
  assert.deepEqual(p.kinds(), ["csp"]);
});

test("hidden boot failure and third uncaught event post immediately", t => {
  const { page, advance } = browser(t);
  const broken = page();
  broken.doc.hidden = true;
  emit(broken.doc, "visibilitychange");
  emit(broken.doc, "DOMContentLoaded");
  assert.deepEqual(broken.kinds(), ["boot"]);

  for (const kind of ["error", "unhandledrejection"]) {
    const p = page();
    p.boot();
    p.doc.hidden = true;
    emit(p.doc, "visibilitychange");
    emit(p.w, "error", { message: "first" });
    emit(p.w, "unhandledrejection", { reason: "second" });
    advance(4999);
    assert.deepEqual(p.kinds(), []);
    assert.equal(p.banners(), 0);
    emit(p.w, kind, { message: "third", reason: "third" });
    assert.deepEqual(p.kinds(), [kind]);
    assert.equal(p.posts[0]?.body.message, "third");
    assert.equal(p.banners(), 1);
    p.doc.hidden = false;
    emit(p.doc, "visibilitychange");
    assert.equal(p.posts[1]?.body.message, kind === "error" ? "second" : "first");
  }
});

test("a pending hidden fatal keeps its urgency, message and stack under HTTP backpressure", async t => {
  const { page } = browser(t);
  const release: (() => void)[] = [];
  const p = page({ response: () => new Promise(resolve => release.push(() => resolve({ status: 204 }))) });
  p.boot();
  emit(p.doc, "securitypolicyviolation");
  emit(p.w, "webglcontextlost");
  assert.deepEqual(p.kinds(), ["csp", "webgl"]);
  p.doc.hidden = true;
  emit(p.doc, "visibilitychange");
  emit(p.w, "error", { message: "first" });
  emit(p.w, "error", { message: "second" });
  emit(p.w, "error", { message: "fatal", error: { stack: "at failure" } });
  emit(p.w, "error", { message: "later noise", error: { stack: "at noise" } });
  assert.equal(p.banners(), 1);
  assert.equal(p.posts.length, 2);
  release.shift()!();
  await Promise.resolve();
  assert.deepEqual(p.kinds(), ["csp", "webgl", "error"]);
  assert.equal(p.posts[2]?.body.message, "fatal");
  assert.equal(p.posts[2]?.body.stack, "at failure");
  for (const finish of release) finish();
  await Promise.resolve();
  p.doc.hidden = false;
  emit(p.doc, "visibilitychange");
  assert.equal(p.posts.length, 3);
});

test("only a stale top-browser marker infers one exit, then bfcache re-arms without re-reading", t => {
  const { page } = browser(t);
  assert.equal(MARKER, "ws.dashboard.recovery.pending");
  const local = storage();
  local.values.set(MARKER, "1");
  const p = page({ storage: local });
  assert.deepEqual(local.calls, ["get " + MARKER, "remove " + MARKER, "set " + MARKER]);
  assert.equal(local.values.get(MARKER), "1");
  assert.equal(installReporter(p.w), undefined);
  emit(p.w, "pagehide", { persisted: true });
  assert.ok(!local.values.has(MARKER));
  emit(p.w, "pageshow", { persisted: true });
  assert.equal(local.values.get(MARKER), "1");
  assert.equal(local.calls.filter(c => c.startsWith("get ")).length, 1);
  assert.deepEqual(p.kinds(), ["unclean-exit"]);
  assert.equal(p.log.snapshot().entries.filter(e => e.kind === "unclean-exit").length, 1);
  emit(p.w, "pagehide", { persisted: false });
  assert.ok(!local.values.has(MARKER));
  const next = page({ storage: local });
  assert.deepEqual(next.kinds(), []);
  const calls = local.calls.length;
  emit(next.w, "beforeunload");
  assert.equal(local.values.get(MARKER), "1");
  assert.equal(local.calls.length, calls, "a cancellable departure must leave the marker alone");
  const crashed = page({ storage: local });
  assert.deepEqual(crashed.kinds(), ["unclean-exit"]);
  emit(crashed.w, "pagehide", { persisted: false });
  assert.deepEqual(page({ storage: local }).kinds(), []);
});

test("intervention observer works independently of denied storage and ignores disconnected callbacks", t => {
  const { page } = browser(t);
  const observers: Observer[] = [];
  class Observer {
    active = false;
    notify: (reports: unknown[]) => void;
    options: unknown;
    constructor(notify: (reports: unknown[]) => void, options: unknown) {
      this.notify = notify;
      this.options = options;
    }
    observe() { observers.push(this); this.active = true; }
    disconnect() { this.active = false; }
  }
  const denied = () => { throw new Error("storage denied"); };
  const p = page({
    extras: { ReportingObserver: Observer },
    storage: { ...storage(), getItem: denied, setItem: denied, removeItem: denied },
  });
  const first = observers[0]!;
  assert.deepEqual(first.options, { types: ["intervention"], buffered: true });
  first.notify([{ type: "crash" }, { type: "deprecation" }]);
  p.doc.hidden = true;
  emit(p.doc, "visibilitychange");
  assert.equal(first.active, false);
  p.doc.hidden = false;
  emit(p.doc, "visibilitychange");
  const resumed = observers[1]!;
  assert.deepEqual(resumed.options, { types: ["intervention"], buffered: false });
  first.notify([{ type: "intervention" }]);
  assert.equal(p.posts.length, 0);
  resumed.notify([{ type: "intervention", body: { message: "blocked", sourceFile: "/file?x=privateValue" } }]);
  assert.deepEqual(p.kinds(), ["intervention"]);
  assert.equal(p.posts[0]!.body.message, "blocked");
  assert.doesNotMatch(JSON.stringify(p.posts), /privateValue/);
  emit(p.w, "pagehide", { persisted: false });
  assert.equal(resumed.active, false);
  const unsupported = page({ extras: { ReportingObserver: class { observe() { throw new Error("unavailable"); } } } });
  emit(unsupported.w, "error");
  assert.deepEqual(unsupported.kinds(), ["error"]);
});

test("Electron, direct frame URLs and replaced subframes never touch the browser marker or observer", t => {
  const { page } = browser(t);
  const host = page();
  const local = host.local;
  local.calls.length = 0;
  let observed = 0;
  class Observer { observe() { observed++; } }
  const frame = { parent: host.w, rid: "abc", href: origin + "/s/abc?frame=1" };
  for (const options of [
    { mirror: true }, { extras: { __wsDesktopCaps: {} } }, { extras: { werkschaftSecondary: {} } },
    { extras: { navigator: { userAgent: "Chrome Electron/30" } } },
    { href: frame.href }, { rid: "abc" }, { parent: host.w }, frame, frame,
  ] as Options[]) {
    const p = page({ ...options, storage: local, extras: { ReportingObserver: Observer, ...options.extras } });
    assert.equal(p.log.beforeReload, undefined);
    assert.equal(p.posts.length, 0);
    emit(p.w, "beforeunload");
    emit(p.w, "pagehide", { persisted: true });
    emit(p.w, "pageshow", { persisted: true });
    emit(p.w, "pagehide", { persisted: false });
  }
  assert.equal(observed, 0);
  assert.deepEqual(local.calls, []);
  assert.equal(local.values.get(MARKER), "1");
});

test("stream assets, bootId and manual reloads keep the marker until pagehide", async t => {
  const { page } = browser(t);
  for (const reason of ["assets", "bootId", "manual"]) {
    const p = page();
    const stream = runInNewContext(asset("stream") + "\n({handleAssetsSwap, manualAssetsReload})", {
      window: p.w, location: p.win.location, doc: p.doc, root: p.doc.documentElement, mode: "index",
      shell: true, framed: false, shOn: null, onSessionReset() {}, boardSaveReload() {},
      holdsDraft: () => false, shDrafts: () => false, draftReady: Promise.resolve(), saveDraft: () => true,
      draftDetached: false, Date,
    });
    stream.handleAssetsSwap({ id: "current", bootId: "first" });
    assert.equal(p.local.values.get(MARKER), "1");
    assert.deepEqual(p.reloads, []);
    if (reason === "manual") await stream.manualAssetsReload({ key: "manual" });
    else if (reason === "bootId") stream.handleAssetsSwap({ id: "current", bootId: "next" });
    else stream.handleAssetsSwap({ id: "updated", bootId: "first" });
    assert.deepEqual(p.reloads, ["1"], reason);
    assert.equal(typeof p.log.beforeReload, "function");
    emit(p.w, "beforeunload");
    assert.equal(p.local.values.get(MARKER), "1", reason);
    emit(p.w, "pagehide", { persisted: false });
    assert.ok(!p.local.values.has(MARKER), reason);
    const next = page({ storage: p.local });
    next.boot();
    assert.deepEqual(next.kinds(), [], reason);
    assert.equal(p.local.values.get(MARKER), "1", reason);
  }
});

function shell(t: TestContext, mirror = true) {
  const { page, timers, advance } = browser(t);
  const host = page({ mirror });
  const frames = {};
  const registry: { el: { contentWindow: Window; ownerDocument: Document; parentNode: object; isConnected: boolean };
    f: { path: string; rid: string } }[] = runInNewContext(asset("shell-host") + "\nshFrames", {
      window: host.w, doc: host.doc, root: host.doc.documentElement, shell: true, framed: false,
      $: (id: string) => id === "frames" ? frames : null,
    });
  function frame(rid: string, suffix = "") {
    const p = page({ parent: host.w, rid, href: origin + "/s/" + rid + "?frame=1" + suffix });
    const el = { contentWindow: p.w, ownerDocument: host.w.document, parentNode: frames, isConnected: true };
    const f = { path: "/s/" + rid, rid };
    registry.push({ el, f });
    return { ...p, el, f };
  }
  function receive(source: Window, data: unknown, from = origin) {
    emit(host.w, "message", { origin: from, source, data });
  }
  return { host, frame, page, receive, advance, timers };
}

test("only an enabled shell receives coalesced frame messages and re-sequences them alongside its own", t => {
  const { host, frame, timers, advance, receive } = shell(t);
  const child = frame("abc", "&anchor=entry42");
  assert.equal(child.w.werkschaftFrontendLog, undefined);
  child.el.isConnected = false;
  host.win.console.warn("shell warning");
  child.win.console.warn("before registration");
  advance(100);
  child.el.isConnected = true;
  assert.equal(host.messages.length, 0);
  child.log.resumeRelay!();
  child.win.console.warn("second");
  child.win.console.error("third");
  advance(100);
  assert.equal(host.messages.length, 1);
  const { target, data } = host.messages[0]!;
  assert.equal(target, origin);
  assert.equal(data.type, channel);
  assert.equal(data.documentId, child.log.documentId);
  assert.deepEqual(data.entries.map(e => e.message), ["install", "before registration", "second", "third"]);
  assert.ok(data.entries.every(e => e.session === "abc"));
  receive(child.w, data);
  receive(child.w, data);
  host.win.console.warn("after");
  advance(100);
  assert.deepEqual(host.entries().map(e => e.message), ["install", "shell warning", "install",
    "before registration", "second", "third", "after"]);
  assert.deepEqual(host.entries().map(e => e.seq), [1, 2, 3, 4, 5, 6, 7]);
  assert.equal(host.ipc.length, 2);
  assert.equal(timers.size, 0);

  child.attrs.set("data-animation-paused", "1");
  emit(child.doc, "ws-page-visibility");
  child.win.console.warn("cached");
  assert.equal(timers.size, 0);
  child.attrs.delete("data-animation-paused");
  emit(child.doc, "ws-page-visibility");
  advance(100);
  assert.equal(host.messages.length, 2);
  assert.deepEqual(host.messages[1]!.data.entries.map(e => e.message), ["cached"]);
});

test("frame relay stays dormant without preload and rechecks shell membership at flush", t => {
  const { host, frame, timers, advance } = shell(t, false);
  const child = frame("abc");
  child.log.resumeRelay!();
  assert.equal(host.log.relayEnabled!(), false);
  assert.equal(timers.size, 0);
  host.w.werkschaftFrontendLog = { mirror: batch => host.ipc.push(batch) };
  child.log.resumeRelay!();
  child.el.isConnected = false;
  advance(100);
  assert.equal(host.messages.length, 0);
  child.el.isConnected = true;
  child.log.resumeRelay!();
  advance(100);
  assert.equal(host.messages.length, 1);
});

test("automatic HTTP, frame and IPC payloads scrub credentials even for direct relay input", t => {
  const { host, frame, receive, advance } = shell(t);
  const child = frame("abc", "&copy=archive");
  child.attrs.set("data-mode", "otp=privateValue");
  child.win.console.error({ nested: { session_key: "privateValue" } });
  emit(child.w, "error", { message: "Cookie: a=privateValue; b=privateValue",
    filename: "https://privateUser:privateValue@example.test/a", error: { stack: "at /app.js?q=privateValue#privateFragment" } });
  emit(child.doc, "DOMContentLoaded");
  assert.equal(host.messages.length, 1);
  const { data } = host.messages[0]!;
  assert.equal(data.fatal, true);
  assert.equal(data.entries.at(-1)?.kind, "boot");
  receive(child.w, data);
  assert.equal(host.ipc[0]?.fatal, true);
  const direct = { seq: 80, t: Date.now(), kind: "console.warn", session: "abc", tab: "ticket=privateValue",
    message: "Bearer privateValue", source: "/a#privateFragment" };
  receive(child.w, { type: channel, documentId: data.documentId, entries: [direct] });
  host.attrs.set("data-rid", "session_key=privateValue");
  host.attrs.set("data-mode", "key=privateValue");
  emit(host.w, "error", { message: "Basic ajph", error: { stack: "Set-Cookie: a=privateValue" } });
  advance(100);
  assert.equal(host.entries().at(-2)?.kind, "console.warn");
  assert.equal(host.entries().at(-2)?.session, "abc");
  assert.deepEqual(child.kinds(), ["error", "boot"]);
  assert.deepEqual(host.kinds(), ["error"]);
  assert.deepEqual(host.posts[0]!.body.breadcrumbs, host.entries());
  for (const surface of [child.posts, host.messages, host.posts, host.ipc]) {
    assert.doesNotMatch(JSON.stringify(surface), /privateUser|privateValue|privateFragment|ajph|nested/);
  }
});

test("shell rejects spoofed, detached, nested, Web Card and malformed messages without advancing the cursor", t => {
  const { host, frame, page, receive, advance } = shell(t);
  const child = frame("abc");
  const webCard = page({ parent: host.w, rid: "abc", href: child.w.location.href });
  child.log.resumeRelay!();
  advance(100);
  const { data } = host.messages[0]!;
  const entry = data.entries[0]!;
  receive(child.w, data, "http://127.0.0.1:8032");
  receive(child.w, data, "null");
  webCard.log.documentId = data.documentId;
  receive(webCard.w, data);
  child.el.isConnected = false;
  receive(child.w, data);
  child.el.isConnected = true;
  const framesParent = child.el.parentNode;
  child.el.parentNode = {};
  receive(child.w, data);
  child.el.parentNode = framesParent;
  Object.assign(child.w, { parent: webCard.w });
  receive(child.w, data);
  Object.assign(child.w, { parent: host.w });
  child.f.path = "/settings";
  receive(child.w, data);
  child.f.path = "/s/abc";
  const href = child.win.location.href;
  for (const bad of ["/s/other?frame=1", "/s/abc", "/s/abc?frame=1&extra=true", "/settings?frame=1",
    "https://outside.test/s/abc?frame=1", "http://user@127.0.0.1:8031/s/abc?frame=1"]) {
    child.win.location.href = new URL(bad, origin).href;
    receive(child.w, data);
  }
  child.win.location.href = href;
  for (const name of ["data-compact", "data-frame", "data-rid"]) {
    const old = child.attrs.get(name);
    child.attrs.set(name, "wrong");
    receive(child.w, data);
    if (old) child.attrs.set(name, old);
    else child.attrs.delete(name);
  }
  const more = { ...entry, seq: entry.seq + 1 };
  for (const invalid of [
    { type: "other" }, { documentId: "old" }, { extra: 1 }, { fatal: "yes" },
    { entries: [entry, { ...more, session: "wrong" }] }, { entries: [{ ...entry, session: undefined }] },
    { entries: [more, entry] }, { entries: [entry, entry] }, { entries: [{ ...entry, raw: {} }] },
    { entries: [{ ...entry, message: "한".repeat(683) }] },
    { entries: Array.from({ length: 33 }, (_, i) => ({ ...entry, seq: i + 1 })) },
    { entries: Array.from({ length: 32 }, (_, i) => ({ ...entry, seq: i + 1, message: "😎".repeat(512) })) },
  ]) receive(child.w, { ...data, ...invalid });
  advance(100);
  assert.equal(host.entries().length, 1);
  receive(child.w, data);
  advance(100);
  assert.equal(host.entries().at(-1)?.session, "abc");
});

test("navigation on the same WindowProxy rejects queued stale evidence and resets only the new document's sequence", t => {
  const { host, frame, page, receive, advance } = shell(t);
  const child = frame("abc");
  child.log.resumeRelay!();
  advance(100);
  const { data } = host.messages[0]!;
  receive(child.w, data);
  const replacement = page({ parent: host.w, href: child.w.location.href, rid: "abc" });
  Object.assign(child.w, { document: replacement.doc, WsFrontendLog: replacement.log });
  const entry = data.entries[0]!;
  receive(child.w, { ...data, entries: [{ ...entry, seq: 2, message: "stale" }] });
  const fresh = { ...data, documentId: replacement.log.documentId, entries: [{ ...entry, message: "fresh" }] };
  receive(child.w, fresh);
  receive(child.w, fresh);
  advance(100);
  assert.deepEqual(host.entries().map(e => e.message), ["install", "install", "fresh"]);
});

test("one 500-entry budget evicts oldest shell and session evidence and drains only bounded deltas", t => {
  const { host, frame, receive, timers, advance } = shell(t);
  const child = frame("abc");
  for (let i = 0; i < 260; i++) {
    host.win.console.warn("shell-" + i);
    receive(child.w, { type: channel, documentId: child.log.documentId,
      entries: [{ seq: i + 1, t: Date.now(), kind: "console.warn", message: "child-" + i, session: "abc" }] });
  }
  assert.equal(host.ipc.length, 0);
  assert.equal(timers.size, 1);
  advance(1600);
  assert.equal(timers.size, 0);
  assert.equal(host.ipc.length, 16);
  let cursor = 0;
  for (const batch of host.ipc) {
    assert.ok(validBatch(batch, cursor));
    cursor = batch.entries.at(-1)!.seq;
  }
  const entries = host.entries();
  assert.equal(entries.length, 500);
  assert.equal(entries[0]?.message, "shell-10");
  assert.equal(entries[1]?.message, "child-10");
  assert.equal(entries.at(-1)?.message, "child-259");
  assert.equal(cursor, 521);
});

test("native ResizeObserver loop warnings without a JS stack retain diagnostics without triggering fatal", async t => {
  const { page, advance } = browser(t);
  const p = page({ mirror: true });
  p.boot();

  const nativeWarnings = [
    "ResizeObserver loop completed with undelivered notifications.",
    "ResizeObserver loop completed with undelivered notifications",
    "ResizeObserver loop limit exceeded",
  ];
  for (let i = 0; i < 6; i++) {
    emit(p.w, "error", { message: nativeWarnings[i % nativeWarnings.length] });
  }
  await Promise.resolve();
  advance(100);

  assert.equal(p.banners(), 0);
  assert.equal(p.ipc.length, 1);
  assert.ok(!p.ipc[0]!.fatal);
  assert.ok(p.posts.length > 0);
  assert.equal(p.posts[0]!.body.kind, "error");
  assert.equal(p.posts[0]!.body.message, nativeWarnings[0]);
  assert.equal(p.entries().filter(e => e.kind === "error").length, 6);

  // Interleaving native ResizeObserver warnings with real errors still triggers fatal on the 3rd real error.
  emit(p.w, "error", { message: "real error 1" });
  emit(p.w, "error", { message: nativeWarnings[0] });
  emit(p.w, "error", { message: "ResizeObserver loop limit exceeded", error: { stack: "Error: ResizeObserver loop limit exceeded\n    at init" } });
  assert.equal(p.banners(), 0);
  emit(p.w, "unhandledrejection", { reason: "ResizeObserver loop limit exceeded" });
  assert.equal(p.banners(), 1);
  assert.equal(p.ipc.at(-1)?.fatal, true);

  // Non-exact ResizeObserver messages without a stack are not excluded.
  const other = page({ mirror: true });
  other.boot();
  emit(other.w, "error", { message: "ResizeObserver loop limit exceeded." });
  emit(other.w, "error", { message: "ResizeObserver loop completed with undelivered notifications. extra" });
  emit(other.w, "error", { message: "ResizeObserver custom error" });
  assert.equal(other.banners(), 1);
  assert.equal(other.ipc.at(-1)?.fatal, true);
});
