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
function worker(navigator: any = {}) {
  const scope = "https://example.org/project/remote/";
  const handlers: Record<string, (event: any) => void> = {};
  const entries = new Map<string, Response>(); const deleted: string[] = []; const notices: unknown[] = [];
  const displayed = new Map<string, any>();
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
    caches: { open: async () => cache, keys: async () => ["ws-remote-shell-v0", "ws-remote-shell-v1", "ws-remote-shell-v2", "ws-remote-shell-v3", "other"], delete: async (name: string) => { deleted.push(name); } },
    self: { navigator, addEventListener: (type: string, handler: any) => { handlers[type] = handler; },
      skipWaiting: async () => { skipped = true; }, registration: { scope, showNotification: async (...args: unknown[]) => { notices.push(args); const options = args[1] as any; displayed.set(options.tag, { ...options, close() { displayed.delete(options.tag); } }); }, getNotifications: async () => [...displayed.values()] },
      clients: { claim: async () => { claimed = true; }, matchAll: async (options: any) => { assert.equal(options.type, "window"); assert.equal(options.includeUncontrolled, true); return windows; }, openWindow: async (url: string) => { opened.push(url); } },
    },
  });
  async function dispatch(type: string, fields: any = {}) {
    let result: Promise<any> | undefined;
    handlers[type]!({ ...fields, waitUntil: (promise: Promise<any>) => { result = promise; }, respondWith: (promise: Promise<any>) => { result = promise; } });
    return await result;
  }
  return { displayed, scope, dispatch, entries, deleted, notices, opened, setWindows: (value: any[]) => { windows = value; }, online: () => { online = true; }, skipped: () => skipped, claimed: () => claimed };
}
test("worker precaches, prunes only stale shells, serves offline navigation and refreshes network cache", async () => {
  const w = worker(); await w.dispatch("install"); assert.ok(w.skipped());
  assert.deepEqual([...w.entries.keys()].map((url) => url.replace(w.scope, "./")), ["./", "./index.html", "./manifest.webmanifest", "./app.mjs", "./icon.svg", "./icon-192.png", "./icon-512.png"]);
  await w.dispatch("activate"); assert.ok(w.claimed()); assert.deepEqual(w.deleted, ["ws-remote-shell-v0", "ws-remote-shell-v1", "ws-remote-shell-v2", "ws-remote-shell-v3"]);
  for (const [path, mode, expected] of [["app.mjs", "cors", "./app.mjs"], ["room", "navigate", "./index.html"]]) {
    const response = await w.dispatch("fetch", { request: { url: w.scope + path, method: "GET", mode } }); assert.equal(await response.text(), expected);
  }
  for (const url of [w.scope + "api/data", "https://relay.org/data", "https://example.org/api/data"]) assert.equal(await w.dispatch("fetch", { request: { url, method: "GET" } }), undefined);
  w.online(); assert.equal(await (await w.dispatch("fetch", { request: { url: w.scope + "app.mjs", method: "GET" } })).text(), "fresh");
  assert.equal(await w.entries.get(w.scope + "app.mjs")!.text(), "fresh");
});
test("legacy push stays neutral and click focuses or opens scoped app", async () => {
  const w = worker();
  for (const data of [undefined, { json: () => { throw Error("bad"); } }, { json: () => ({ v: 1, kind: "remote_activity", prompt: "SECRET", code: "PRIVATE" }) }]) await w.dispatch("push", { data });
  assert.equal(w.notices.length, 3); assert.equal(JSON.stringify(w.notices[0]), JSON.stringify(w.notices[2]));
  assert.equal(JSON.stringify(w.notices).includes("SECRET"), false);
  assert.deepEqual(JSON.parse(JSON.stringify(w.notices[0])), ["Werkschaft Remote", { body: "New remote activity. Open Werkschaft to view it.", icon: "./icon-192.png", badge: "./icon-192.png", tag: "ws-remote-activity", renotify: true, data: { conv_id: "", url: "./?focus=latest" } }]);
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
  const store = { listHosts: async () => [] };
  let diskCacheCreations = 0, mountedDisk: unknown, attachmentDestroyCalls = 0, diskCloseCalls = 0;
  const diskCache = {
    lookup: async () => undefined,
    purgeHost: async () => {},
    clearAll: async () => {},
    close() { diskCloseCalls++; },
  };
  const context = { URL, navigator: {}, RemoteChatBroker: Broker, RemoteRelayHostAdapter: RemoteAdapter,
    watchPushPrefs: () => () => {},
    watchNotifications: () => () => {}, dismissConversationNotifications: async () => {},
    watchConnectionRecovery: (doc: Document, win: Window, recover: () => void) => watchConnectionRecovery(doc, win, recover, timers),
    createAttachmentDiskCache: (providedStore: unknown) => {
      assert.equal(providedStore, store); diskCacheCreations++; return diskCache;
    },
    createAttachmentMount: (_broker: unknown, providedDisk: unknown) => {
      mountedDisk = providedDisk;
      return { settled: async () => {}, destroy() { attachmentDestroyCalls++; diskCache.close(); } };
    },
    mountRemoteChat: (element: typeof container) => {
      assert.equal(element, container); assert.equal(element.textContent, "", "the mounted shell replaces the loading text");
      return { focusLatestUnread() { focuses++; }, destroy() {} };
    },
  };
  const boot = runInNewContext(code + "\nbootstrapMobileRemoteChat", context);
  const view = await boot(container, { store });
  assert.equal(diskCacheCreations, 1); assert.equal(mountedDisk, diskCache);
  assert.equal(connects, 1); assert.equal(focuses, 1);
  subscribers.forEach((fn) => fn({ type: "adapter", hostId: "remote", event: { type: "state", state: "reconnecting" } }));
  listeners.get("message")!({ data: { type: "remote_focus_latest" } });
  assert.equal(connects, 1); assert.equal(focuses, 2); assert.equal(probes, 1);
  listeners.get("visibilitychange")!({}); timers.advance(300); assert.equal(probes, 2);
  document.visibilityState = "hidden"; listeners.get("visibilitychange")!({}); timers.advance(300); assert.equal(probes, 2);
  view.destroy(); view.destroy();
  assert.equal(attachmentDestroyCalls, 1); assert.equal(diskCloseCalls, 1); assert.equal(listeners.size, 0);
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

test("rich push redaction variants, malformed fallbacks, and title composition", async () => {
  const w = worker();
  const push = async (payload: unknown) => {
    await w.dispatch("push", { data: { json: () => payload } });
    return JSON.parse(JSON.stringify(w.notices.at(-1)));
  };
  const full = { kind: "reply", conv_id: "room /?#한", room_title: "Team", sender_label: "Alice", host_label: "Laptop", preview: "Hello" };
  const [title, options] = await push(full);
  assert.equal(title, "Team · Laptop"); assert.equal(options.body, "Alice: Hello");
  assert.equal(options.tag, "ws-conv:room /?#한");
  assert.deepEqual(options.data, { conv_id: full.conv_id, url: "./?conv=" + encodeURIComponent(full.conv_id) });
  assert.equal(options.renotify, true); assert.equal(options.silent, undefined);
  assert.equal((await push({ ...full, preview: undefined }))[1].body, "New message");
  assert.equal((await push({ ...full, preview: undefined, kind: "turn_ended_no_reply" }))[1].body, "Finished without a reply");
  const generic = await push({ kind: "reply", conv_id: "private" });
  assert.equal(generic[0], "Werkschaft Remote");
  assert.equal(generic[1].body, "New remote activity. Open Werkschaft to view it.");
  assert.equal(generic[1].tag, "ws-conv:private");
  assert.deepEqual(generic[1].data, { conv_id: "private", url: "./?conv=private" });
  for (const payload of [null, [], "text", 42, {}, { v: 1, kind: "remote_activity" }, { room_title: 3, sender_label: {}, host_label: [], preview: true, conv_id: 5 }]) {
    const [title, notice] = await push(payload);
    assert.equal(title, "Werkschaft Remote"); assert.equal(notice.body, generic[1].body);
    assert.equal(notice.tag, "ws-remote-activity");
    assert.deepEqual(notice.data, { conv_id: "", url: "./?focus=latest" });
  }
  for (const [payload, expected] of [[{ sender_label: "Alice" }, "Alice"], [{ host_label: "Laptop" }, "Laptop"], [{ room_title: "Team" }, "Team"]]) {
    assert.equal((await push(payload))[0], expected);
  }
  assert.equal((await push({ sender_label: "Alice", room_title: "Alice", preview: "Hi" }))[1].body, "Hi");
  assert.equal((await push({ sender_label: "Alice", kind: "future_kind" }))[1].body, "New message");
});

test("quiet push replaces the same conversation and badge hands off to displayed count", async () => {
  let badge = 19;
  const w = worker({ setAppBadge: async (n: number) => { badge = n; }, clearAppBadge: async () => { badge = 0; } });
  const push = (payload: any) => w.dispatch("push", { data: { json: () => payload } });
  await push({ conv_id: "a", preview: "first" }); assert.equal(badge, 1);
  await push({ conv_id: "a", preview: "new", quiet: true });
  const options = JSON.parse(JSON.stringify(w.notices.at(-1)))[1];
  assert.equal(options.tag, "ws-conv:a"); assert.equal(options.body, "new");
  assert.equal(options.renotify, false); assert.equal(options.silent, true);
  assert.equal(w.displayed.size, 1); assert.equal(badge, 1);
  await push({ conv_id: "b" }); assert.equal(badge, 2);
  await push({}); assert.equal(badge, 2);
  w.displayed.clear(); await push({}); assert.equal(badge, 0);
  for (const navigator of [{}, { setAppBadge: async () => { throw Error("denied"); } }, { clearAppBadge: async () => { throw Error("denied"); } }]) {
    const other = worker(navigator);
    await other.dispatch("push", { data: { json: () => ({ conv_id: "a" }) } });
    await other.dispatch("push");
  }
});

test("conversation click posts additive legacy message or opens encoded deep link", async () => {
  const w = worker(); const messages: unknown[] = [];
  w.setWindows([{ url: w.scope, focus: async () => {}, postMessage: (m: unknown) => messages.push(m) }]);
  for (const conv_id of ["room /?#한", "", 12, undefined]) {
    await w.dispatch("notificationclick", { notification: { close() {}, data: { conv_id } } });
  }
  assert.deepEqual(JSON.parse(JSON.stringify(messages)), [
    { type: "remote_focus_latest", conv_id: "room /?#한" },
    { type: "remote_focus_latest" }, { type: "remote_focus_latest" }, { type: "remote_focus_latest" },
  ]);
  w.setWindows([]);
  await w.dispatch("push", { data: { json: () => ({ conv_id: "room /?#한" }) } });
  const data = JSON.parse(JSON.stringify(w.notices.at(-1)))[1].data;
  await w.dispatch("notificationclick", { notification: { close() {}, data } });
  assert.deepEqual(w.opened, [new URL(data.url, w.scope).href]);
});

test("push body locale selection and English fallback", async () => {
  for (const [language, message, finished] of [
    ["ko-KR", "새 메시지", "답장 없이 완료됨"],
    ["zh-TW", "新訊息", "已完成，未回覆"], ["zh-HK", "新訊息", "已完成，未回覆"],
    ["zh-Hant-TW", "新訊息", "已完成，未回覆"], ["zh-CN", "新消息", "已完成，未回复"],
    ["pt-PT", "Nova mensagem", "Concluído sem resposta"], ["xx-ZZ", "New message", "Finished without a reply"],
  ]) {
    const w = worker({ language });
    for (const [kind, expected] of [["future_kind", message], ["turn_ended_no_reply", finished]]) {
      await w.dispatch("push", { data: { json: () => ({ kind, sender_label: "Alice" }) } });
      assert.equal(JSON.parse(JSON.stringify(w.notices.at(-1)))[1].body, expected);
    }
    await w.dispatch("push");
    const body = JSON.parse(JSON.stringify(w.notices.at(-1)))[1].body;
    assert.ok(body.length > 0);
    if (language === "xx-ZZ") assert.equal(body, "New remote activity. Open Werkschaft to view it.");
  }
});

test("approval pushes localize all locales, preserve generic privacy and quiet grouping, and navigate to approvals", async () => {
  const locales = [
    ["en", "File transfer awaiting your approval"], ["ko-KR", "파일 전송 승인 대기 중"],
    ["de", "Dateiübertragung wartet auf deine Genehmigung"], ["es", "Transferencia de archivos pendiente de tu aprobación"],
    ["fr", "Transfert de fichiers en attente de votre approbation"], ["it", "Trasferimento di file in attesa della tua approvazione"],
    ["ja", "ファイル転送の承認待ち"], ["pt-BR", "Transferência de arquivos aguardando sua aprovação"],
    ["ru", "Передача файлов ожидает вашего одобрения"], ["zh-CN", "文件传输等待您的批准"], ["zh-TW", "檔案傳輸等待您的核准"],
  ];
  for (const [language, copy] of locales) {
    let badge = 0;
    const w = worker({ language, setAppBadge: async (n: number) => { badge = n; } });
    const kind = "transfer_approval_request", conv_id = "room /?#한";
    const push = async (payload: unknown) => {
      await w.dispatch("push", { data: { json: () => payload } });
      return JSON.parse(JSON.stringify(w.notices.at(-1)));
    };
    const url = "./?conv=" + encodeURIComponent(conv_id) + "&approvals=1";
    const [title, options] = await push({ kind, conv_id, room_title: "Team", sender_label: "Alice", preview: "report.pdf, photo.png" });
    assert.equal(title, "Team"); assert.equal(options.body, copy + ": report.pdf, photo.png");
    assert.equal(options.tag, "ws-approval:" + conv_id); assert.equal(options.renotify, true);
    assert.equal(options.silent, undefined); assert.equal(badge, 1);
    assert.deepEqual(options.data, { conv_id, url, approvals: true });
    const quiet = (await push({ kind, conv_id, sender_label: "Alice", quiet: true }))[1];
    assert.equal(quiet.body, copy); assert.equal(quiet.silent, true); assert.equal(quiet.renotify, false);
    assert.equal(quiet.tag, options.tag); assert.equal(w.displayed.size, 1); assert.equal(badge, 1);
    assert.equal((await push({ kind, conv_id, room_title: "Team" }))[1].body, copy);
    await w.dispatch("push");
    const neutral = JSON.parse(JSON.stringify(w.notices.at(-1)))[1].body;
    const generic = await push({ kind, conv_id });
    assert.equal(generic[0], "Werkschaft Remote"); assert.equal(generic[1].body, neutral);
    // Even an unexpected preview without sender/room cannot disclose approval-specific copy.
    assert.equal((await push({ kind, conv_id, preview: "private" }))[1].body, neutral);
    await push({ conv_id, preview: "ordinary" });
    assert.equal(w.displayed.has("ws-conv:" + conv_id), true);
    assert.equal(w.displayed.get(options.tag).data.approvals, true);
    const messages: unknown[] = []; let focuses = 0, closes = 0;
    w.setWindows([{ url: w.scope, focus: async () => { focuses++; }, postMessage: (m: unknown) => messages.push(m) }]);
    await w.dispatch("notificationclick", { notification: { data: options.data, close() { closes++; } } });
    assert.equal(focuses, 1); assert.equal(closes, 1);
    assert.deepEqual(JSON.parse(JSON.stringify(messages)), [{ type: "remote_focus_latest", conv_id, approvals: true }]);
    w.setWindows([]);
    await w.dispatch("notificationclick", { notification: { data: options.data, close() {} } });
    assert.deepEqual(w.opened, [new URL(url, w.scope).href]);
    const noConv = (await push({ kind, sender_label: "Alice" }))[1];
    assert.deepEqual(noConv.data, { conv_id: "", url: "./?approvals=1", approvals: true });
    await w.dispatch("notificationclick", { notification: { data: noConv.data, close() {} } });
    assert.equal(w.opened.at(-1), new URL("./?approvals=1", w.scope).href);
    w.setWindows([{ url: w.scope, focus: async () => {}, postMessage: (m: unknown) => messages.push(m) }]);
    await w.dispatch("notificationclick", { notification: { data: noConv.data, close() {} } });
    assert.deepEqual(JSON.parse(JSON.stringify(messages.at(-1))), { type: "remote_focus_latest", approvals: true });
  }
});

test("closing or clicking a lone approval clears its badge while the PWA is closed", async () => {
  for (const event of ["notificationclick", "notificationclose"]) {
    let badge = 0;
    const w = worker({ setAppBadge: async (n: number) => { badge = n; }, clearAppBadge: async () => { badge = 0; } });
    await w.dispatch("push", { data: { json: () => ({ kind: "transfer_approval_request", conv_id: "room" }) } });
    assert.equal(badge, 1); assert.equal(w.displayed.size, 1);
    const notification = w.displayed.get("ws-approval:room");
    if (event === "notificationclose") notification.close();
    await w.dispatch(event, { notification });
    assert.equal(w.displayed.size, 0); assert.equal(badge, 0);
  }
});
