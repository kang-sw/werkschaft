import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";
import * as geometry from "./preview-region-capture.ts";

const source = readFileSync(new URL("../../internal/wsdashboard/assets/preview-region.js", import.meta.url), "utf8");
const captureSource = source.slice(source.indexOf("  async function regionLiveCapture("), source.indexOf("  function regionFrameProduce("));

for (const phase of ["prior capture", "chrome hide", "busy retry"]) {
 for (const change of ["scroll", "clip", "detached"]) {
  test(`capture remeasures after ${phase}: ${change}`, async () => {
   let x = 10, clipped = false, connected = true, attempts = 0, shown = 0;
   const captured: unknown[] = [];
   const shift = () => { if (change === "scroll") x = 100; else if (change === "clip") clipped = true; else connected = false; };
   let release!: () => void;
   const prior = new Promise<void>(resolve => { release = resolve; });
   const s = {
    card: { _pvCaptureFlight: phase === "prior capture" ? prior : null },
    rect: () => connected ? { x, y: 20, width: 30, height: 40 } : null,
    mod: geometry,
    spec: { measure: (_s: unknown, r: {width: number; height: number}) => ({ x: clipped ? 5 : 0, y: 0, width: r.width, height: r.height }) }
   };
   const host = { wsDaemonNativeCapture: { capture: ({rect}: {rect: unknown}) => {
    captured.push(rect); attempts++;
    return { ok: false, error: attempts === 1 && phase === "busy retry" ? "busy" : "failed" };
   } } };
   const job = { active: () => true, wait: <T>(p: Promise<T>) => p, end: 1000, signal: new Promise<void>(() => {}) };
   const context = vm.createContext({
    Promise, performance: { now: () => 0 },
    regionChromeHide: async () => { if (phase === "chrome hide") shift(); return true; },
    regionChromeShow: () => { shown++; },
    regionVisibleRect: () => ({x: clipped ? x + 5 : x, y:20,width:30,height:40}),
    regionCaptureRect: (_s: unknown, _host: unknown, pageRect: unknown) => ({rect:pageRect,pageRect}),
    setTimeout: (fn: () => void) => { shift(); queueMicrotask(fn); return 1; },
    clearTimeout: () => {}
   });
   vm.runInContext(captureSource + "\nthis.capture = regionLiveCapture;", context);
   const pending = context.capture(s, job, host, {x:0,y:0,width:30,height:40});
   if (phase === "prior capture") { shift(); s.card._pvCaptureFlight = null; release(); }
   assert.equal(await pending, null);
   assert.equal(shown, 1);
   const expectedAttempts = (phase === "busy retry" ? 1 : 0) + (change === "scroll" ? 1 : 0);
   assert.equal(captured.length, expectedAttempts);
   if (change === "scroll") assert.deepEqual(JSON.parse(JSON.stringify(captured.at(-1))), {x:100,y:20,width:30,height:40});
  });
 }
}
