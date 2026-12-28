import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import vm from "node:vm";
import { fileURLToPath } from "node:url";
import { residencyLedgerFor } from "../lib/residency-ledger.ts";
import { applyViewFallbacks } from "./view-fallbacks.ts";
import {
  VIEW_FRAME_BASE_CSS, VIEW_FRAME_CSP, VIEW_FRAME_MAX_HEIGHT, VIEW_FRAME_MAX_LIVE, VIEW_FRAME_MIN_HEIGHT, VIEW_FRAME_ROOT_MARGIN,
  buildViewSrcdoc, createViewFrameHost, type ViewTheme,
} from "./view-frame.ts";

// ---- srcdoc -----------------------------------------------------------------

const ASSETS = { runtime: "window.x='</script><!--';", css: "a{content:'</style>'}" };

function sourceJson(srcdoc: string): string {
  const open = "<script type=\"application/json\" id=\"wsv-source\">";
  const start = srcdoc.indexOf(open) + open.length;
  return srcdoc.slice(start, srcdoc.indexOf("</script>", start));
}

test("chat leaves inline layout to the shared view compiler", () => {
  assert.doesNotMatch(VIEW_FRAME_BASE_CSS, /\.(?:wsv-card-body|wsv-beat-prose-box)\b/);
  assert.match(VIEW_FRAME_BASE_CSS, /\.wsv-kv-k/);
  assert.match(VIEW_FRAME_BASE_CSS, /\.wsv-metric/);
});

test("srcdoc carries the strict CSP meta and never allow-same-origin", () => {
  const doc = buildViewSrcdoc("<ws:view><p>hi</p></ws:view>", { theme: "dark", assets: ASSETS });
  assert.ok(doc.startsWith("<!doctype html><html lang=\"en\" data-theme=\"dark\"><head><meta charset=\"utf-8\">"));
  assert.ok(doc.includes("<meta http-equiv=\"Content-Security-Policy\" content=\"" + VIEW_FRAME_CSP + "\">"));
  assert.match(VIEW_FRAME_CSP, /^default-src 'none'; /);
  assert.match(VIEW_FRAME_CSP, /img-src data:;/);
  assert.match(VIEW_FRAME_CSP, /base-uri 'none'; form-action 'none'$/);
  assert.ok(!doc.includes("allow-same-origin"));
  assert.ok(doc.includes("<body><div id=\"root\"></div>"));
});

test("embedded source is JSON with every < escaped and fallbacks applied", () => {
  const source = "<ws:view><p>a</p></script><script>alert(1)</script>\u2028\u2029<v:mermaid>A-->B</v:mermaid><!--</ws:view>";
  const doc = buildViewSrcdoc(source, { theme: "light", lang: "ko", assets: ASSETS });
  const json = sourceJson(doc);
  assert.ok(!json.includes("<"));
  assert.ok(!json.includes("\u2028") && !json.includes("\u2029"));
  assert.equal(JSON.parse(json), applyViewFallbacks(source, "ko"));
  assert.match(JSON.parse(json) as string, /<details>/);
});

test("inlined runtime and stylesheet cannot close their elements or open comments", () => {
  const doc = buildViewSrcdoc("<ws:view></ws:view>", { theme: "dark", assets: ASSETS });
  assert.equal(doc.split("</script>").length - 1, 2);
  assert.equal(doc.split("</style").length - 1, 1);
  assert.equal(doc.split("<!--").length - 1, 0);
  assert.ok(doc.includes("<script>window.x='<\\/script><\\x21--';</script></body></html>"));
});

test("theme and lang attributes are whitelisted", () => {
  const evil = buildViewSrcdoc("", { theme: "x\" onload=\"y" as ViewTheme, lang: "en\" onload=\"y", assets: ASSETS });
  assert.ok(evil.startsWith("<!doctype html><html lang=\"en\" data-theme=\"dark\">"));
  const ko = buildViewSrcdoc("", { theme: "light", lang: "ko-KR", assets: ASSETS });
  assert.ok(ko.startsWith("<!doctype html><html lang=\"ko-KR\" data-theme=\"light\">"));
  assert.ok(buildViewSrcdoc("", { theme: "dark", lang: "a".repeat(17), assets: ASSETS }).includes("lang=\"en\""));
});

// ---- host fake DOM ------------------------------------------------------------

type Listener = (event: unknown) => void;

class FakeTarget {
  listeners = new Map<string, Set<Listener>>();
  addEventListener(type: string, fn: Listener): void {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type)!.add(fn);
  }
  removeEventListener(type: string, fn: Listener): void { this.listeners.get(type)?.delete(fn); }
  emit(type: string, event: unknown = {}): void { for (const fn of [...(this.listeners.get(type) || [])]) fn(event); }
  count(type: string): number { return this.listeners.get(type)?.size ?? 0; }
}

class FakeFrameWindow {
  posted: Array<{ message: unknown; origin: string }> = [];
  postMessage(message: unknown, origin: string): void { this.posted.push({ message, origin }); }
}

class FakeStyle {
  [key: string]: unknown;
  removeProperty(name: string): void { delete this[name]; }
}

class FakeElement extends FakeTarget {
  tagName: string;
  className = "";
  style = new FakeStyle();
  attrs = new Map<string, string>();
  children: FakeElement[] = [];
  parent: FakeElement | null = null;
  srcdoc = "";
  contentWindow: FakeFrameWindow | null;
  connected = false;
  constructor(tag: string) {
    super();
    this.tagName = tag.toUpperCase();
    this.contentWindow = this.tagName === "IFRAME" ? new FakeFrameWindow() : null;
  }
  get isConnected(): boolean { return this.connected; }
  setAttribute(name: string, value: string): void { this.attrs.set(name, String(value)); }
  getAttribute(name: string): string | null { return this.attrs.get(name) ?? null; }
  appendChild(child: FakeElement): FakeElement { child.remove(); this.children.push(child); child.parent = this; return child; }
  remove(): void {
    if (!this.parent) return;
    this.parent.children.splice(this.parent.children.indexOf(this), 1);
    this.parent = null;
  }
}

class FakeWindow extends FakeTarget {
  IntersectionObserver?: unknown;
  MutationObserver?: unknown;
}

class FakeDocument {
  documentElement = { dataset: {} as Record<string, string>, lang: "" };
  defaultView: FakeWindow;
  created: FakeElement[] = [];
  constructor(win: FakeWindow) { this.defaultView = win; }
  createElement(tag: string): FakeElement { const el = new FakeElement(tag); this.created.push(el); return el; }
  frames(): FakeElement[] { return this.created.filter((el) => el.tagName === "IFRAME"); }
  get dom(): Document { return this as unknown as Document; }
}

class FakeIO {
  static last: FakeIO | null = null;
  observed = new Set<unknown>();
  disconnected = false;
  callback: (entries: Array<{ target: unknown; isIntersecting: boolean }>) => void;
  init: { root: unknown; rootMargin: string };
  constructor(callback: FakeIO["callback"], init: FakeIO["init"]) { this.callback = callback; this.init = init; FakeIO.last = this; }
  observe(el: unknown): void { this.observed.add(el); }
  unobserve(el: unknown): void { this.observed.delete(el); }
  disconnect(): void { this.disconnected = true; this.observed.clear(); }
  fire(el: unknown, isIntersecting: boolean): void { this.callback([{ target: el, isIntersecting }]); }
  /** One observer batch; `distance` places the target that far below a 0..800 root (0 = on screen). */
  fireBatch(entries: Array<{ el: unknown; near: boolean; distance?: number }>): void {
    const rootBounds = { top: 0, bottom: 800 };
    this.callback(entries.map(({ el, near, distance = 0 }) => ({
      target: el, isIntersecting: near, rootBounds,
      boundingClientRect: { top: 800 + distance - (distance ? 0 : 400), bottom: 900 + distance },
    })));
  }
}

class FakeMO {
  static last: FakeMO | null = null;
  target: unknown = null;
  init: unknown = null;
  disconnected = false;
  callback: () => void;
  constructor(callback: () => void) { this.callback = callback; FakeMO.last = this; }
  observe(target: unknown, init: unknown): void { this.target = target; this.init = init; }
  disconnect(): void { this.disconnected = true; }
}

function setup(withIO = false) {
  const win = new FakeWindow();
  win.MutationObserver = FakeMO;
  if (withIO) win.IntersectionObserver = FakeIO;
  const doc = new FakeDocument(win);
  return { win, doc };
}

function el(node: HTMLElement): FakeElement { return node as unknown as FakeElement; }
function frameOf(node: HTMLElement): FakeElement | undefined { return el(node).children.find((c) => c.tagName === "IFRAME"); }
function heightMessage(frame: FakeElement | undefined | null, height: unknown, origin = "null"): unknown {
  return { origin, source: frame ? frame.contentWindow : null, data: { wbDoc: "height", height } };
}

test("slot mounts a sandboxed iframe and stays stable for the same key and source", () => {
  const { doc } = setup();
  const host = createViewFrameHost(doc.dom, { assets: ASSETS });
  const slot = host.slot("e1:0", "<ws:view><p>a</p></ws:view>");
  assert.equal(el(slot).className, "rc-view-slot");
  const frame = frameOf(slot)!;
  assert.equal(frame.className, "rc-view-frame");
  assert.equal(frame.getAttribute("sandbox"), "allow-scripts");
  assert.equal(frame.getAttribute("referrerpolicy"), "no-referrer");
  assert.ok(frame.srcdoc.includes(VIEW_FRAME_CSP));
  assert.equal(frame.style.height, "120px");
  assert.equal(host.liveCount(), 1);

  assert.equal(host.slot("e1:0", "<ws:view><p>a</p></ws:view>"), slot);
  assert.equal(doc.frames().length, 1);

  const replaced = host.slot("e1:0", "<ws:view><p>b</p></ws:view>");
  assert.notEqual(replaced, slot);
  assert.equal(el(slot).children.length, 0);
  assert.equal(doc.frames().length, 2);
  assert.equal(host.liveCount(), 1);
  host.destroy();
});

test("load posts theme then size to the frame with target origin *", () => {
  const { doc } = setup();
  doc.documentElement.dataset.theme = "light";
  const host = createViewFrameHost(doc.dom, { assets: ASSETS });
  const frame = frameOf(host.slot("k", "<ws:view></ws:view>"))!;
  assert.ok(frame.srcdoc.includes("data-theme=\"light\""));
  frame.emit("load");
  assert.deepEqual(frame.contentWindow!.posted, [
    { message: { wbDoc: "theme", theme: "light" }, origin: "*" },
    { message: { wbDoc: "size" }, origin: "*" },
  ]);
  host.destroy();
});

test("height messages are accepted only from a live frame with origin null and a finite number, then clamped", () => {
  const { win, doc } = setup();
  const host = createViewFrameHost(doc.dom, { assets: ASSETS });
  const frame = frameOf(host.slot("k", "<ws:view></ws:view>"))!;
  win.emit("message", heightMessage(frame, 345.2));
  assert.equal(frame.style.height, "346px");
  win.emit("message", heightMessage(frame, 1e9));
  assert.equal(frame.style.height, VIEW_FRAME_MAX_HEIGHT + "px");
  win.emit("message", heightMessage(frame, 1));
  assert.equal(frame.style.height, VIEW_FRAME_MIN_HEIGHT + "px");

  const foreign = new FakeElement("iframe");
  for (const bad of [
    heightMessage(frame, Number.NaN),
    heightMessage(frame, Number.POSITIVE_INFINITY),
    heightMessage(frame, "300"),
    heightMessage(frame, 300, "https://example.test"),
    heightMessage(foreign, 300),
    { origin: "null", source: frame.contentWindow, data: { wbDoc: "size", height: 300 } },
    { origin: "null", source: frame.contentWindow, data: null },
    { origin: "null", source: null, data: { wbDoc: "height", height: 300 } },
  ]) win.emit("message", bad);
  assert.equal(frame.style.height, VIEW_FRAME_MIN_HEIGHT + "px");
  host.destroy();
});

test("without IntersectionObserver the cap queues later slots and a release mounts the oldest waiting one", () => {
  const { win, doc } = setup();
  const host = createViewFrameHost(doc.dom, { assets: ASSETS, maxLive: 2 });
  const a = host.slot("a", "<ws:view>a</ws:view>");
  const frameA = frameOf(a)!;
  const b = host.slot("b", "<ws:view>b</ws:view>");
  const c = host.slot("c", "<ws:view>c</ws:view>");
  const d = host.slot("d", "<ws:view>d</ws:view>");
  assert.equal(host.liveCount(), 2);
  assert.ok(frameOf(a) === frameA && frameOf(b));
  assert.equal(frameOf(c), undefined);
  assert.equal(el(c).style.height, "120px");

  host.release("a");
  assert.equal(host.liveCount(), 2);
  assert.ok(frameOf(c));
  assert.equal(frameOf(d), undefined);
  // A released frame's window is no longer trusted.
  win.emit("message", heightMessage(frameA, 500));
  assert.equal(el(a).style.height, undefined);
  host.destroy();
});

test("eight near slots with maxLive 6 never park a near frame; scrolling some out mounts the waiting ones", () => {
  const { win, doc } = setup(true);
  const host = createViewFrameHost(doc.dom, { assets: ASSETS, maxLive: 6 });
  const io = FakeIO.last!;
  const slots = Array.from({ length: 8 }, (_, i) => host.slot("s" + i, `<ws:view>${i}</ws:view>`));
  const mounted = () => slots.map((s, i) => (frameOf(s) ? i : -1)).filter((i) => i >= 0);

  // First paint: s6 and s7 are on screen, s0..s5 sit 700..200px into the margin.
  io.fireBatch(slots.map((s, i) => ({ el: s, near: true, distance: i < 6 ? 700 - i * 100 : 0 })));
  assert.deepEqual(mounted(), [2, 3, 4, 5, 6, 7]);
  assert.equal(host.liveCount(), 6);
  assert.equal(el(slots[0]!).style.height, "120px");
  const frames = slots.map((s) => frameOf(s));
  win.emit("message", heightMessage(frames[2], 260));

  // Re-reported near slots neither evict nor rebuild live frames.
  io.fireBatch([{ el: slots[6], near: true }, { el: slots[0], near: true }]);
  assert.deepEqual(mounted(), [2, 3, 4, 5, 6, 7]);
  assert.equal(doc.frames().length, 6);

  // Scrolling s2 and s3 out frees capacity for the waiting s1 and s0.
  io.fireBatch([{ el: slots[2], near: false }, { el: slots[3], near: false }]);
  assert.deepEqual(mounted(), [0, 1, 4, 5, 6, 7]);
  assert.equal(el(slots[2]!).style.height, "260px");
  for (const i of [4, 5, 6, 7]) assert.equal(frameOf(slots[i]!), frames[i]);

  // A newly near slot waits while every live frame is near, then mounts when one leaves.
  const late = host.slot("late", "<ws:view>late</ws:view>");
  io.fire(late, true);
  assert.equal(frameOf(late), undefined);
  assert.equal(host.liveCount(), 6);
  io.fire(slots[0], false);
  assert.ok(frameOf(late));
  assert.equal(host.liveCount(), 6);

  // A waiting slot that scrolls away leaves the queue; a release hands its capacity to the next waiting slot.
  io.fireBatch([{ el: slots[2], near: true }, { el: slots[3], near: true }]);
  io.fire(slots[2], false);
  host.release("s4");
  assert.deepEqual(mounted(), [1, 3, 5, 6, 7]);
  assert.equal(host.liveCount(), 6);
  host.destroy();
  assert.equal(host.liveCount(), 0);
});

test("live frames count toward the shared residency ledger and stay within its composite frame budget", () => {
  const { win, doc } = setup(true);
  const ledgerSource = fs.readFileSync(path.resolve(path.dirname(fileURLToPath(import.meta.url)),
    "../../../internal/wswhiteboard/assets/residency-ledger.js"), "utf8");
  vm.runInContext(ledgerSource, vm.createContext({ window: win }));
  const ledger = residencyLedgerFor(win as unknown as Window)!;
  assert.ok(ledger);
  // Budget fixture: the PWA cap stays at 4, and the drawer's cap plus the ledger's
  // typical board/conversation frame residency (5-6, Decision 3748) fits its limit.
  const TYPICAL_DOCUMENT_FRAMES = 6;
  assert.ok(VIEW_FRAME_MAX_LIVE <= 4);
  assert.ok(VIEW_FRAME_MAX_LIVE + TYPICAL_DOCUMENT_FRAMES <= ledger.limits().frames);

  const host = createViewFrameHost(doc.dom, { assets: ASSETS });
  const io = FakeIO.last!;
  const slots = Array.from({ length: 8 }, (_, i) => host.slot("v" + i, `<ws:view>${i}</ws:view>`));
  io.fireBatch(slots.map((s) => ({ el: s, near: true })));
  assert.equal(host.liveCount(), VIEW_FRAME_MAX_LIVE);
  assert.equal(ledger.snapshot().frames.mounted, VIEW_FRAME_MAX_LIVE);

  // Parked slots keep only a sized placeholder: no iframe child, nothing counted,
  // and slots leaving in the same batch are never remounted on the way out.
  io.fireBatch(slots.map((s) => ({ el: s, near: false })));
  assert.equal(ledger.snapshot().frames.mounted, 0);
  assert.equal(doc.frames().length, VIEW_FRAME_MAX_LIVE);
  for (const s of slots) {
    assert.equal(el(s).children.length, 0);
    assert.equal(el(s).style.height, "120px");
  }

  io.fire(slots[0], true);
  assert.equal(ledger.snapshot().frames.mounted, 1);
  host.destroy();
  assert.equal(ledger.snapshot().frames.mounted, 0);
});

test("IntersectionObserver drives near/far residency and remounts at the remembered height", () => {
  const { win, doc } = setup(true);
  const root = {} as HTMLElement;
  const host = createViewFrameHost(doc.dom, { assets: ASSETS, root });
  const io = FakeIO.last!;
  assert.equal(io.init.root, root);
  assert.equal(io.init.rootMargin, VIEW_FRAME_ROOT_MARGIN);
  const slot = host.slot("k", "<ws:view></ws:view>");
  assert.ok(io.observed.has(slot));
  assert.equal(host.liveCount(), 0);
  assert.equal(el(slot).style.height, "120px");

  io.fire(slot, true);
  const first = frameOf(slot)!;
  assert.equal(el(slot).style.height, undefined);
  win.emit("message", heightMessage(first, 210));
  io.fire(slot, false);
  assert.equal(host.liveCount(), 0);
  assert.equal(frameOf(slot), undefined);
  assert.equal(el(slot).style.height, "210px");

  io.fire(slot, true);
  const second = frameOf(slot)!;
  assert.notEqual(second, first);
  assert.equal(second.style.height, "210px");

  host.release("k");
  assert.ok(!io.observed.has(slot));
  assert.equal(host.liveCount(), 0);
  host.destroy();
});

test("a host theme change posts to live frames without rebuilding them", () => {
  const { doc } = setup();
  const host = createViewFrameHost(doc.dom, { assets: ASSETS });
  const mo = FakeMO.last!;
  assert.equal(mo.target, doc.documentElement);
  assert.deepEqual(mo.init, { attributes: true, attributeFilter: ["data-theme"] });
  const frames = [frameOf(host.slot("a", "<ws:view>a</ws:view>"))!, frameOf(host.slot("b", "<ws:view>b</ws:view>"))!];
  const srcdocs = frames.map((f) => f.srcdoc);
  doc.documentElement.dataset.theme = "light";
  mo.callback();
  mo.callback();
  for (const frame of frames) assert.deepEqual(frame.contentWindow!.posted, [{ message: { wbDoc: "theme", theme: "light" }, origin: "*" }]);
  assert.deepEqual(frames.map((f) => f.srcdoc), srcdocs);
  assert.equal(doc.frames().length, 2);
  host.destroy();
});

test("sweep releases disconnected slots; destroy removes listeners, observers and frames idempotently", () => {
  const { win, doc } = setup(true);
  const host = createViewFrameHost(doc.dom, { assets: ASSETS });
  const io = FakeIO.last!;
  const mo = FakeMO.last!;
  assert.equal(win.count("message"), 1);
  const kept = host.slot("kept", "<ws:view>k</ws:view>");
  const gone = host.slot("gone", "<ws:view>g</ws:view>");
  el(kept).connected = true;
  io.fire(kept, true);
  io.fire(gone, true);
  assert.equal(host.liveCount(), 2);
  host.sweep();
  assert.equal(host.liveCount(), 1);
  assert.ok(!io.observed.has(gone) && io.observed.has(kept));
  assert.equal(frameOf(gone), undefined);

  host.destroy();
  host.destroy();
  assert.equal(win.count("message"), 0);
  assert.ok(io.disconnected && mo.disconnected);
  assert.equal(host.liveCount(), 0);
  assert.equal(frameOf(kept), undefined);
  assert.equal(frameOf(host.slot("late", "<ws:view></ws:view>")), undefined);
});
