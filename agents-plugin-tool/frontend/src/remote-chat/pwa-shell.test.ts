import { watchConnectionRecovery } from "./recovery.ts";
import { FakeTimers } from "./recovery-fixtures.test.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync, existsSync } from "node:fs";
import { transformSync } from "esbuild";
import { runInNewContext } from "node:vm";
const remote = new URL("../../../../site/remote/", import.meta.url);
const read = (name: string) => readFileSync(new URL(name, remote), "utf8");
test("relative installable shell and branded icon dimensions", () => {
  const manifest = JSON.parse(read("manifest.webmanifest"));
  assert.equal(manifest.name, "Werkschaft Remote"); assert.equal(manifest.short_name, "Werkschaft");
  for (const key of ["scope", "start_url"]) assert.equal(manifest[key], "./");
  assert.equal(manifest.display, "standalone");
  assert.equal(manifest.background_color, "#111216"); assert.equal(manifest.theme_color, "#111216");
  for (const icon of manifest.icons) {
    assert.ok(existsSync(new URL(icon.src, remote)));
    if (icon.type === "image/png") {
      const png = readFileSync(new URL(icon.src, remote));
      assert.equal(png.subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
      assert.equal(png.toString("ascii", 12, 16), "IHDR");
      const size = Number(icon.sizes.split("x")[0]);
      assert.equal(png.readUInt32BE(16), size); assert.equal(png.readUInt32BE(20), size);
    }
  }
  const html = read("index.html");
  for (const text of ['href="./manifest.webmanifest"', "scope: './'", "import('./app.mjs')", 'viewport-fit=cover', 'apple-mobile-web-app-capable', 'apple-mobile-web-app-status-bar-style', 'apple-mobile-web-app-title', '--wb-bg:', '--wb-card:', '100dvh', 'safe-area-inset-top', 'prefers-color-scheme']) assert.ok(html.includes(text), text);
});
function worker() {
  const scope = "https://example.org/project/remote/";
  const handlers: Record<string, (event: any) => void> = {};
  const entries = new Map<string, Response>(); const deleted: string[] = []; const notices: unknown[] = [];
  const key = (value: any) => new URL(typeof value === "string" ? value : value.url, scope).href;
  let skipped = false, claimed = false; let windows: any[] = []; const opened: string[] = [];
  const cache = {
    addAll: async (urls: string[]) => { for (const url of urls) entries.set(key(url), new Response(url)); },
    put: async (url: any, response: Response) => { entries.set(key(url), response); },
    match: async (url: any) => entries.get(key(url))?.clone(),
  };
  let online = false;
  runInNewContext(read("sw.js"), { URL, Response,
    fetch: async () => { if (!online) throw Error("offline"); return new Response("fresh"); },
    caches: { open: async () => cache, keys: async () => ["ws-remote-shell-v0", "ws-remote-shell-v1", "ws-remote-shell-v2", "other"], delete: async (name: string) => { deleted.push(name); } },
    self: { addEventListener: (type: string, handler: any) => { handlers[type] = handler; },
      skipWaiting: async () => { skipped = true; }, registration: { scope, showNotification: async (...args: unknown[]) => { notices.push(args); } },
      clients: { claim: async () => { claimed = true; }, matchAll: async (options: any) => { assert.equal(options.type, "window"); assert.equal(options.includeUncontrolled, true); return windows; }, openWindow: async (url: string) => { opened.push(url); } },
    },
  });
  async function dispatch(type: string, fields: any = {}) {
    let result: Promise<any> | undefined;
    handlers[type]!({ ...fields, waitUntil: (promise: Promise<any>) => { result = promise; }, respondWith: (promise: Promise<any>) => { result = promise; } });
    return await result;
  }
  return { scope, dispatch, entries, deleted, notices, opened, setWindows: (value: any[]) => { windows = value; }, online: () => { online = true; }, skipped: () => skipped, claimed: () => claimed };
}
test("worker precaches, prunes only stale shells, serves offline navigation and refreshes network cache", async () => {
  const w = worker(); await w.dispatch("install"); assert.ok(w.skipped());
  assert.deepEqual([...w.entries.keys()].map((url) => url.replace(w.scope, "./")), ["./", "./index.html", "./manifest.webmanifest", "./app.mjs", "./icon.svg", "./icon-192.png", "./icon-512.png"]);
  await w.dispatch("activate"); assert.ok(w.claimed()); assert.deepEqual(w.deleted, ["ws-remote-shell-v0", "ws-remote-shell-v1"]);
  for (const [path, mode, expected] of [["app.mjs", "cors", "./app.mjs"], ["room", "navigate", "./index.html"]]) {
    const response = await w.dispatch("fetch", { request: { url: w.scope + path, method: "GET", mode } }); assert.equal(await response.text(), expected);
  }
  for (const url of [w.scope + "api/data", "https://relay.org/data", "https://example.org/api/data"]) assert.equal(await w.dispatch("fetch", { request: { url, method: "GET" } }), undefined);
  w.online(); assert.equal(await (await w.dispatch("fetch", { request: { url: w.scope + "app.mjs", method: "GET" } })).text(), "fresh");
  assert.equal(await w.entries.get(w.scope + "app.mjs")!.text(), "fresh");
});
test("push payload never reaches lock screen and click focuses or opens scoped app", async () => {
  const w = worker();
  for (const data of [undefined, { json: () => { throw Error("bad"); } }, { json: () => ({ v: 1, kind: "remote_activity", prompt: "SECRET", code: "PRIVATE" }) }]) await w.dispatch("push", { data });
  assert.equal(w.notices.length, 3); assert.equal(JSON.stringify(w.notices[0]), JSON.stringify(w.notices[2]));
  assert.equal(JSON.stringify(w.notices).includes("SECRET"), false);
  assert.deepEqual(JSON.parse(JSON.stringify(w.notices[0])), ["Werkschaft Remote", { body: "New remote activity. Open Werkschaft to view it.", icon: "./icon-192.png", badge: "./icon-192.png", tag: "ws-remote-activity", renotify: true, data: { url: "./?focus=latest" } }]);
  let focused = false, closed = 0; const messages: unknown[] = [];
  w.setWindows([{ url: "https://elsewhere.org/" }, { url: w.scope, focus: async () => { focused = true; }, postMessage: (message: unknown) => messages.push(message) }]);
  await w.dispatch("notificationclick", { notification: { close: () => closed++ } });
  assert.ok(focused); assert.equal(closed, 1); assert.equal(JSON.stringify(messages), '[{"type":"remote_focus_latest"}]'); assert.equal(w.opened.length, 0);
  w.setWindows([]); await w.dispatch("notificationclick", { notification: { close() {} } }); assert.deepEqual(w.opened, [new URL("./?focus=latest", w.scope).href]);
});
test("mobile bootstrap clears loading content before mounting, reconnects on focus/visibility, and cleans up", async () => {
  const source = readFileSync(new URL("../remote-chat.ts", import.meta.url), "utf8");
  const code = transformSync(source, { loader: "ts", format: "esm", target: "es2022" }).code.replace(/^export \*.*$/gm, "").replace(/^import .*?;$/gms, "").replace(/export \{[^}]*\};?/gs, "").replace(/export /g, "");
  let connects = 0, focuses = 0, probes = 0;
  const timers = new FakeTimers();
  class RemoteAdapter { probeOrReconnect() { probes++; } }
  const adapter = new RemoteAdapter();
  const listeners = new Map<string, (event: any) => void>(); const subscribers: any[] = [];
  const document = { location: { href: "https://example.org/remote/?focus=latest" }, visibilityState: "visible",
    defaultView: { navigator: { serviceWorker: { addEventListener: (name: string, fn: any) => listeners.set(name, fn), removeEventListener: (name: string) => listeners.delete(name) } } },
    addEventListener: (name: string, fn: any) => listeners.set(name, fn), removeEventListener: (name: string) => listeners.delete(name),
  };
  class Broker {
    ready = Promise.resolve();
    listHosts() { return [{ host_id: "remote" }]; }
    getAdapter() { return adapter; }
    listConversations() { return [{}]; }
    subscribe(fn: any) { subscribers.push(fn); return () => {}; }
    async connect() { connects++; }
    close() {}
  }
  const container = { ownerDocument: document, textContent: "Loading Werkschaft Remote…" };
  const context = { URL, navigator: {}, RemoteChatBroker: Broker, RemoteRelayHostAdapter: RemoteAdapter,
    watchConnectionRecovery: (doc: Document, win: Window, recover: () => void) => watchConnectionRecovery(doc, win, recover, timers),
    mountRemoteChat: (element: typeof container) => {
      assert.equal(element, container); assert.equal(element.textContent, "", "the mounted shell replaces the loading text");
      return { focusLatestUnread() { focuses++; }, destroy() {} };
    },
  };
  const boot = runInNewContext(code + "\nbootstrapMobileRemoteChat", context);
  const view = await boot(container, { store: { listHosts: async () => [] } });
  assert.equal(connects, 1); assert.equal(focuses, 1);
  subscribers.forEach((fn) => fn({ type: "adapter", hostId: "remote", event: { type: "state", state: "reconnecting" } }));
  listeners.get("message")!({ data: { type: "remote_focus_latest" } });
  assert.equal(connects, 1); assert.equal(focuses, 2); assert.equal(probes, 1);
  listeners.get("visibilitychange")!({}); timers.advance(300); assert.equal(probes, 2);
  document.visibilityState = "hidden"; listeners.get("visibilitychange")!({}); timers.advance(300); assert.equal(probes, 2);
  view.destroy(); assert.equal(listeners.size, 0);
});

test("shell scrubs pairing before network work and preserves it for localized retries", () => {
  const html = read("index.html");
  const headEnd = html.indexOf("</head>");
  const syncScript = html.indexOf("<script>");
  const capture = html.indexOf("window.__wsInitialPairPayload = location.origin + location.pathname + location.hash;");
  const scrub = html.indexOf("history.replaceState");
  assert.ok(syncScript > 0 && capture > syncScript && scrub > capture && scrub < headEnd);
  for (const resource of ['rel="apple-touch-icon"', 'rel="icon"', 'rel="manifest"', "import('./app.mjs')", "navigator.serviceWorker.register"]) {
    assert.ok(scrub < html.indexOf(resource), "scrub must precede " + resource);
  }
  assert.ok(html.includes("delete window.__wsInitialPairPayload;"));
  assert.match(html, /bootstrapMobileRemoteChat\(root, \{ registration, initialPairPayload, swRegistrationError, locale: navigator.language/);
  assert.doesNotMatch(html, /localStorage\.setItem\([^;]*initialPairPayload/);
  for (const key of ["en:", "ko:", "storage:", "network:", "init:", "retry:", "loading:"]) assert.ok(html.includes(key), key);
  assert.ok(html.includes("meta.removeAttribute('media')"));
  assert.ok(html.includes("metas.forEach((extra) => extra.remove())"));
  assert.ok(html.includes("meta.content = theme === 'dark' ? '#111216' : '#e7e7e2'"));
});
