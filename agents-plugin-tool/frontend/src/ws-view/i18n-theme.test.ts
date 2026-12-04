import assert from "node:assert/strict";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import {
  VIEW_I18N, viewT, FALLBACK, parseColor, toHex, mix, alpha, isDarkTheme,
  resolvePalette, buildMermaidConfig, getSharedMermaid, initSharedMermaid,
  enqueueMermaid, nextMermaidSeq
} from "./i18n-theme.ts";
import type { MermaidConfig, WsViewGlobal } from "./types.ts";

test("all translation defaults and camera keys resolve; placeholders and wsT fall back", (t) => {
  const g = globalThis as unknown as WsViewGlobal;
  const saved = g.wsT;
  t.after(() => { if (saved) g.wsT = saved; else delete g.wsT; });
  assert.equal(Object.keys(VIEW_I18N).length, 15);
  for (const [key, value] of Object.entries(VIEW_I18N)) assert.equal(viewT(key), value);
  for (const key of ["reset", "reset_title", "zoomout", "fit", "fit_title", "zoomin", "expand", "fullscreen", "exit_fullscreen"]) {
    assert.ok(Object.hasOwn(VIEW_I18N, "js.wb.view.cam." + key));
  }
  assert.equal(viewT("unknown {0}/{1}/{2}", 3, 7), "unknown 3/7/{2}");
  g.wsT = key => key;
  assert.equal(viewT("js.wb.view.term.close"), "Close");
  g.wsT = () => "";
  assert.equal(viewT("js.wb.view.term.close"), "Close");
  g.wsT = function (this: WsViewGlobal, key, ...args) {
    assert.equal(this, g);
    return key === "js.wb.view.term.close" ? "닫기" : String(args[0]);
  };
  assert.equal(viewT("js.wb.view.term.close"), "닫기");
  assert.equal(viewT("number", 9), "9");
});

test("color parsing, rounding, clamping, mixing and alpha preserve the runtime formulas", () => {
  assert.deepEqual(parseColor("#12aBef"), [18, 171, 239, 1]);
  assert.deepEqual(parseColor("rgb(12, 34, 56)"), [12, 34, 56, 1]);
  assert.deepEqual(parseColor("rgba(1, 2, 3, .5)"), [1, 2, 3, .5]);
  assert.deepEqual(parseColor("color(srgb 1 0.5 0 / 50%)"), [255, 127.5, 0, .5]);
  assert.deepEqual(parseColor("rgb(50%, 0%, 100%)"), [.5, 0, 1, 1]);
  for (const value of ["bad", "", "#fff", null, undefined]) assert.equal(parseColor(value), null);
  assert.equal(toHex([-1, 15.5, 300]), "#0010ff");
  assert.equal(mix("#ffffff", "#000000", .5), "#808080");
  assert.equal(mix("invalid", "#000000", .5), "invalid");
  assert.equal(alpha("#12abef", .2), "rgba(18, 171, 239, 0.2)");
  assert.equal(alpha("invalid", .2), "invalid");
});

test("palette probes are call-time only and absent custom properties use every fallback", () => {
  for (const dark of [true, false]) {
    let appended = 0, removed = 0;
    const doc = {
      documentElement: { getAttribute: () => dark ? "dark" : "light" },
      body: { appendChild: () => appended++, removeChild: () => removed++ },
      createElement: () => ({ style: {} })
    } as unknown as Document;
    const original = Object.getOwnPropertyDescriptor(globalThis, "getComputedStyle");
    Object.defineProperty(globalThis, "getComputedStyle", { configurable: true, value: () => ({ getPropertyValue: () => "" }) });
    try {
      assert.equal(isDarkTheme(doc), dark);
      assert.deepEqual(resolvePalette(dark, doc), FALLBACK[dark ? "dark" : "light"]);
      assert.equal(appended, 1);
      assert.equal(removed, 1);
    } finally {
      if (original) Object.defineProperty(globalThis, "getComputedStyle", original);
      else Reflect.deleteProperty(globalThis, "getComputedStyle");
    }
  }
});

test("Mermaid configs keep exact security, spacing and tonal CSS for both themes", () => {
  for (const dark of [true, false]) {
    const p = FALLBACK[dark ? "dark" : "light"];
    const cfg = buildMermaidConfig(dark, p, "test-font");
    assert.equal(cfg.startOnLoad, false);
    assert.equal(cfg.securityLevel, "strict");
    assert.equal(cfg.theme, "base");
    assert.equal(cfg.darkMode, dark);
    assert.equal(cfg.suppressErrorRendering, true);
    assert.equal(cfg.fontFamily, "test-font");
    assert.deepEqual(cfg.flowchart, { htmlLabels: true, curve: "basis", nodeSpacing: 46, rankSpacing: 64, padding: 14 });
    assert.deepEqual(cfg.themeVariables, {
      darkMode: dark, background: dark ? "#121418" : "#f4f4f1", fontFamily: "test-font", fontSize: "13px",
      primaryColor: dark ? "#21242b" : "#ffffff", primaryTextColor: p.fg,
      primaryBorderColor: alpha(p.fg, dark ? .14 : .22),
      lineColor: dark ? "#687082" : mix(p.fg, p.mutedFg, .25),
      edgeLabelBackground: dark ? "#1a1d24" : "#ffffff",
      clusterBkg: mix(p.primary, dark ? "#181b22" : "#ffffff", dark ? .06 : .04),
      clusterBorder: mix(p.primary, dark ? "#121418" : "#f4f4f1", dark ? .26 : .24)
    });
    assert.match(cfg.themeCSS, /stroke-width:1.45px/);
    assert.match(cfg.themeCSS, /foreignObject\[width="0"\]/);
    assert.match(cfg.themeCSS, /font-size:12.5px/);
  }
});

const staticSource = readFileSync(new URL("../../../internal/wswhiteboard/assets/mermaid-init.js", import.meta.url), "utf8");

function staticHarness() {
  const root = { getAttribute: () => "dark" };
  const context = {
    document: { documentElement: root, body: { appendChild() {}, removeChild() {} }, createElement: () => ({ style: {} }), querySelectorAll: () => [] },
    mermaid: { startOnLoad: true, initialize() {}, async render() { return { svg: "" }; } },
    getComputedStyle: () => ({ getPropertyValue: () => "", fontFamily: "system-ui" }),
    MutationObserver: class { observe() {} },
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    wbDocMermaid() {}, Promise, Set, console
  };
  const ctx = vm.createContext(context);
  ctx.window = ctx;
  return { g: ctx as unknown as WsViewGlobal, runStatic: () => vm.runInContext(staticSource, ctx) };
}

test("both real script orders retain pending locks, queue identity and static config", async () => {
  for (const order of ["view-first", "static-first"]) {
    const { g, runStatic } = staticHarness();
    if (order === "view-first") { initSharedMermaid(g); runStatic(); }
    else { runStatic(); initSharedMermaid(g); }
    const shared = getSharedMermaid(g);
    const config = shared.config as (surface: string) => MermaidConfig;
    const enqueue = shared.enqueue;
    assert.equal(typeof config, "function");
    assert.equal(g.mermaid!.startOnLoad, false);
    const calls: string[] = [];
    let release!: () => void;
    const gate = new Promise<void>(r => { release = r; });
    const first = enqueueMermaid(async () => { calls.push("view-init"); await gate; calls.push("view-render"); }, g);
    await Promise.resolve();
    const lock = shared.lock;
    runStatic(); initSharedMermaid(g);
    assert.equal(shared.lock, lock);
    assert.equal(shared.enqueue, enqueue);
    assert.equal(shared.config, config);
    const second = enqueueMermaid(() => { calls.push("static-init-render"); return 42; }, g);
    await Promise.resolve();
    assert.deepEqual(calls, ["view-init"]);
    release();
    await first;
    assert.equal(await second, 42);
    assert.deepEqual(calls, ["view-init", "view-render", "static-init-render"]);
    assert.equal(g.__wbMermaid, shared);
    await assert.rejects(enqueueMermaid(() => { throw Error("failed render"); }, g));
    await assert.rejects(enqueueMermaid(() => Promise.reject(Error("failed async render")), g));
    await enqueueMermaid(() => calls.push("recovered"), g);
    assert.equal(calls.at(-1), "recovered");
    assert.equal(config("card").startOnLoad, false);
  }
});

test("initialization preserves caller-owned shared fields and sequence is monotonic", async () => {
  const lock = Promise.resolve("existing");
  const enqueue = async <T>(fn: () => T | Promise<T>): Promise<T> => fn();
  const config = { existing: true };
  const g = { __wbMermaid: { lock, enqueue, config } } as unknown as WsViewGlobal;
  assert.equal(initSharedMermaid(g), g.__wbMermaid);
  assert.deepEqual(g.__wbMermaid, { lock, enqueue, config });
  assert.equal(await enqueueMermaid(() => "owned", g), "owned");
  const seq = nextMermaidSeq();
  assert.equal(nextMermaidSeq(), seq + 1);
});
