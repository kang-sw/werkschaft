import assert from "node:assert/strict";
import { test } from "node:test";
import { capsOf, desktopApiOf, mountDesktopBridge, readChannel, type DesktopStatus, type DesktopUpdateApi, type ToastApi, type ToastOptions } from "./updates-desktop.ts";

function nth<T>(a: readonly T[], i: number): T {
  const v = a[i];
  assert.ok(v !== undefined, "missing item " + i);
  return v;
}

const t = (key: string, ...args: Array<string | number>): string => (args.length ? key + "|" + args.join("|") : key);

function fakeApi(over: Partial<DesktopUpdateApi> = {}): { api: DesktopUpdateApi; emit: (s: DesktopStatus) => void; listeners: () => number; calls: string[] } {
  let listener: ((s: DesktopStatus) => void) | null = null;
  let count = 0;
  const calls: string[] = [];
  const api: DesktopUpdateApi = {
    check: () => calls.push("check"),
    download: () => calls.push("download"),
    restart: () => calls.push("restart"),
    skip: (v: string) => calls.push("skip:" + v),
    onStatus: cb => { listener = cb; count++; },
    ...over,
  };
  return { api, emit: s => listener && listener(s), listeners: () => count, calls };
}

function fakeToasts(): { api: ToastApi; shown: Array<{ text: string; opts?: ToastOptions }>; closed: () => number } {
  const shown: Array<{ text: string; opts?: ToastOptions }> = [];
  let closed = 0;
  return { api: { show: (text, opts) => { shown.push({ text, opts }); return { close: () => { closed++; } }; } }, shown, closed: () => closed };
}

test("desktopApiOf: top window with an onStatus bridge only", () => {
  const api = fakeApi().api;
  const win = { werkschaftDesktop: { update: api }, top: null as unknown };
  win.top = win;
  assert.equal(desktopApiOf(win, win), api);
  assert.equal(desktopApiOf({ werkschaftDesktop: { update: api }, top: {} }, {}), null, "frames never mount");
  const top = { top: null as unknown };
  top.top = top;
  assert.equal(desktopApiOf(top, top), null, "plain browser");
  const old = { werkschaftDesktop: { update: { check() {} } }, top: null as unknown };
  old.top = old;
  assert.equal(desktopApiOf(old, old), null, "no onStatus");
});

test("capsOf gates canary and stable return on bridge members", () => {
  assert.deepEqual(capsOf({}), { canary: false, stable: false });
  assert.deepEqual(capsOf({ checkCanary() {}, backToStable() {} }), { canary: true, stable: false });
  assert.deepEqual(capsOf({ checkCanary() {}, backToStable() {}, channel: () => ({}) }), { canary: true, stable: true });
});

test("readChannel accepts sync and promise answers", async () => {
  const got: unknown[] = [];
  readChannel({ channel: () => ({ version: "1.0", canary: true }) }, c => got.push(c));
  assert.deepEqual(got, [{ version: "1.0", canary: true }]);
  let resolve: (v: unknown) => void = () => {};
  const p = new Promise(r => { resolve = r; });
  readChannel({ channel: () => p }, c => got.push(c));
  resolve({ version: "2.0" });
  await p;
  await Promise.resolve();
  assert.deepEqual(got[1], { version: "2.0", canary: false });
  readChannel({ channel: () => { throw new Error("x"); } }, c => got.push(c));
  assert.equal(got.length, 2);
});

test("the bridge subscribes once and keeps phase, state and channel", () => {
  const f = fakeApi({ channel: () => ({ version: "0.57.0", canary: false }) });
  const toasts = fakeToasts();
  let changed = 0;
  const b = mountDesktopBridge(f.api, toasts.api, t, () => { changed++; }, () => {});
  assert.equal(f.listeners(), 1);
  assert.equal(b.state().running, "0.57.0");
  f.emit({ state: "available", version: "0.58.0", phase: { phase: "available", version: "0.58.0" } });
  assert.deepEqual(b.state().phase, { phase: "available", version: "0.58.0", action: "", skipped: false });
  assert.equal(b.state().state, "available");
  assert.equal(changed, 2);
  f.emit({ state: 7 } as unknown as DesktopStatus);
  assert.equal(changed, 2, "malformed status ignored");
});

test("toasts keep Update + Skip, replace the previous toast and run commands from the click", () => {
  const f = fakeApi();
  const toasts = fakeToasts();
  mountDesktopBridge(f.api, toasts.api, t, () => {}, () => {});
  f.emit({ state: "available", version: "0.58.0", skipped: true });
  const offer = nth(toasts.shown, 0);
  assert.equal(offer.text, "js.update.available|0.58.0 js.update.skipped");
  assert.deepEqual(offer.opts?.actions?.map(a => a.label), ["js.update.install", "js.update.skip"]);
  offer.opts?.actions?.[0]?.run();
  offer.opts?.actions?.[1]?.run();
  assert.deepEqual(f.calls, ["download", "skip:0.58.0"]);
  f.emit({ state: "ready", version: "0.58.0" });
  assert.equal(toasts.closed(), 1);
  assert.equal(nth(toasts.shown, 1).text, "js.update.ready|0.58.0");
  nth(toasts.shown, 1).opts?.actions?.[0]?.run();
  assert.deepEqual(f.calls.slice(-1), ["restart"]);
});

test("stable-return and canary statuses use their own copy; download pages must be https", () => {
  const f = fakeApi();
  const toasts = fakeToasts();
  const opened: string[] = [];
  mountDesktopBridge(f.api, toasts.api, t, () => {}, u => opened.push(u));
  f.emit({ state: "available", version: "0.57.0", current: "0.58.0-canary.1", action: "stable-return" });
  assert.equal(nth(toasts.shown, 0).text, "js.update.stable.available|0.57.0|0.58.0-canary.1");
  assert.deepEqual(nth(toasts.shown, 0).opts?.actions?.map(a => a.label), ["js.update.stable.install|0.57.0"]);
  f.emit({ state: "current", action: "canary", limited: true });
  assert.equal(nth(toasts.shown, 1).text, "js.update.canary.limited");
  f.emit({ state: "error", action: "stable-return", message: "nope" });
  assert.equal(nth(toasts.shown, 2).text, "js.update.stable.failed_detail|nope");
  f.emit({ state: "download-error", message: "m", downloadPage: "http://evil.example" });
  assert.deepEqual(nth(toasts.shown, 3).opts?.actions, []);
  f.emit({ state: "apply-error", message: "m", downloadPage: "https://example.com/dl" });
  nth(toasts.shown, 4).opts?.actions?.[0]?.run();
  assert.deepEqual(opened, ["https://example.com/dl"]);
});

test("a missing toast API still tracks state", () => {
  const f = fakeApi();
  const b = mountDesktopBridge(f.api, null, t, () => {}, () => {});
  f.emit({ state: "downloading", version: "1" });
  assert.equal(b.state().state, "downloading");
});

test("check-error toasts show the detail message or the plain fallback per channel", () => {
  const cases: Array<[DesktopStatus, string]> = [
    [{ state: "error", action: "canary", message: "Timed out contacting the update feed." }, "js.update.canary.failed_detail|Timed out contacting the update feed."],
    [{ state: "error", action: "canary", message: "" }, "js.update.canary.failed"],
    [{ state: "error", action: "canary" }, "js.update.canary.failed"],
    [{ state: "error", action: "stable-return", message: "GitHub API rate limit exceeded (HTTP 429). Retry later." }, "js.update.stable.failed_detail|GitHub API rate limit exceeded (HTTP 429). Retry later."],
    [{ state: "error", action: "stable-return", message: "" }, "js.update.stable.failed"],
    [{ state: "error", message: "The update server refused the request (HTTP 500)." }, "js.update.failed_detail|The update server refused the request (HTTP 500)."],
    [{ state: "error", message: "" }, "js.update.failed"],
    [{ state: "error" }, "js.update.failed"],
  ];
  for (const [status, text] of cases) {
    const f = fakeApi();
    const toasts = fakeToasts();
    mountDesktopBridge(f.api, toasts.api, t, () => {}, () => {});
    f.emit(status);
    assert.equal(toasts.shown.length, 1, JSON.stringify(status));
    assert.equal(nth(toasts.shown, 0).text, text);
    assert.equal(nth(toasts.shown, 0).opts?.kind, "warn");
  }
});
