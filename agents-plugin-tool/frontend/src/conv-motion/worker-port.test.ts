import assert from "node:assert/strict";
import test from "node:test";

import { createFakeWorkerHost, type FakeWorkerHost, type FakeWorkerHostOptions } from "../lib/offscreen-worker-testing.ts";
import type { ConvMotionInbound, ConvMotionWorkerInbound } from "./protocol.ts";
import { manualScheduler, outbox, recordingContext, type RecordingContext } from "./test-fakes.ts";
import { createConvMotionPort, createWorkerConvMotionPort, shutdownConvMotionWorker, type ConvMotionPortHost } from "./worker-port.ts";

const SOURCE = "/* conv-motion worker */";

// A canvas element that follows the browser rules this port depends on:
// transferControlToOffscreen throws once transferred or once a context
// exists, and getContext throws on a transferred canvas.
interface DomCanvas {
  width: number;
  height: number;
  transferred: boolean;
  hasContext: boolean;
  getContextCalls: number;
  attributes: Array<{ name: string; value: string }>;
  ownerDocument: FakeDocument;
  replacedBy: DomCanvas | null;
  transferControlToOffscreen(): OffscreenCanvas;
  getContext(id: "2d"): unknown;
  setAttribute(name: string, value: string): void;
  replaceWith(next: DomCanvas): void;
}

interface FakeDocument {
  created: DomCanvas[];
  createElement(tag: string): DomCanvas;
}

function fakeDocument(rec: RecordingContext): FakeDocument {
  const doc: FakeDocument = {
    created: [],
    createElement() {
      const c = domCanvas(doc, rec);
      doc.created.push(c);
      return c;
    },
  };
  return doc;
}

function domCanvas(doc: FakeDocument, rec: RecordingContext): DomCanvas {
  const c: DomCanvas = {
    width: 300,
    height: 150,
    transferred: false,
    hasContext: false,
    getContextCalls: 0,
    attributes: [],
    ownerDocument: doc,
    replacedBy: null,
    transferControlToOffscreen() {
      if (c.transferred || c.hasContext) throw new Error("InvalidStateError");
      c.transferred = true;
      return { fake: "offscreen", width: c.width, height: c.height } as unknown as OffscreenCanvas;
    },
    getContext() {
      if (c.transferred) throw new Error("InvalidStateError: transferred canvas");
      c.getContextCalls++;
      c.hasContext = true;
      return rec.ctx;
    },
    setAttribute(name, value) {
      const at = c.attributes.find(a => a.name === name);
      if (at) at.value = value;
      else c.attributes.push({ name, value });
    },
    replaceWith(next) { c.replacedBy = next; },
  };
  c.setAttribute("class", "d-conv-motion-canvas");
  return c;
}

function setup(opts: { workerHost?: FakeWorkerHostOptions; source?: string | null } = {}) {
  const rec = recordingContext();
  const doc = fakeDocument(rec);
  const sched = manualScheduler();
  const workerHost: FakeWorkerHost = createFakeWorkerHost(opts.workerHost);
  const replaced: DomCanvas[] = [];
  const before = { count: 0 };
  const host: ConvMotionPortHost = {
    workerHost,
    workerSource: opts.source === undefined ? SOURCE : opts.source,
    frames: {
      requestAnimationFrame: cb => sched.requestFrame(cb),
      cancelAnimationFrame: id => sched.cancelFrame(id),
    },
    now: () => sched.now(),
    setTimeout: (cb, ms) => sched.setTimeout(cb, ms),
    clearTimeout: id => sched.clearTimeout(id),
    rng: () => 0.25,
    beforeFrame: () => { before.count++; },
    onCanvasReplaced: c => { replaced.push(c as unknown as DomCanvas); },
  };
  const newCanvas = () => {
    const c = doc.createElement("canvas");
    doc.created.pop();
    return c;
  };
  return { rec, doc, sched, workerHost, host, replaced, before, newCanvas };
}

function el(c: DomCanvas): HTMLCanvasElement {
  return c as unknown as HTMLCanvasElement;
}

function messages(posted: Array<{ message: unknown }>): ConvMotionWorkerInbound[] {
  return posted.map(p => p.message as ConvMotionWorkerInbound);
}

function playState(port: { post(msg: ConvMotionInbound): void }): void {
  port.post({ type: "canvas", canvas: null, width: 0, height: 0, dpr: 1 });
  port.post({ type: "theme", theme: "light" });
  port.post({ type: "enabled", enabled: true });
  port.post({ type: "reducedMotion", reduced: false });
  port.post({ type: "stale", stale: false });
  port.post({ type: "visibility", visible: true });
  port.post({ type: "convo", shown: true });
  port.post({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: { cloudCondense: true } });
  port.post({ type: "geometry", anchorX: 40, anchorY: 50, anchorVisible: true, entries: [], spawnFx: [] });
  port.post({ type: "size", width: 200, height: 100, dpr: 2 });
}

test("a transferable canvas goes to the worker with a transfer list; the main canvas never gets a context", () => {
  const s = setup();
  const canvas = s.newCanvas();
  const box = outbox();
  const port = createConvMotionPort(el(canvas), s.host, box.push);
  assert.equal(port.mode, "worker");
  assert.equal(port.canvas, el(canvas));
  assert.equal(s.workerHost.workers.length, 1);
  assert.deepEqual(s.workerHost.blobs[0], { parts: [SOURCE], type: "text/javascript" });
  const w = s.workerHost.lastWorker();
  assert.equal(w.options?.name, "conv-motion");
  const first = w.posted[0];
  assert.ok(first);
  const msg = first.message as ConvMotionWorkerInbound;
  assert.equal(msg.gen, 1);
  assert.equal(msg.msg.type, "canvas");
  assert.ok(msg.msg.type === "canvas" && msg.msg.canvas, "the offscreen surface rides the message");
  assert.deepEqual(first.transfer, [msg.msg.canvas]);
  assert.equal(canvas.transferred, true);

  playState(port);
  port.post({ type: "wake", urgent: false });
  port.post({ type: "frame", dt: 0.016 });
  // The adapter's canvas message reaches the worker without a surface.
  assert.deepEqual(messages(w.posted)[1], { gen: 1, msg: { type: "canvas", canvas: null, width: 0, height: 0, dpr: 1 } });
  assert.ok(w.posted.slice(1).every(p => p.transfer.length === 0));
  assert.equal(canvas.getContextCalls, 0);
  assert.equal(canvas.hasContext, false);
});

test("worker mode runs no main-thread frames, timers or beforeFrame hooks", () => {
  const s = setup();
  const box = outbox();
  const port = createConvMotionPort(el(s.newCanvas()), s.host, box.push);
  playState(port);
  port.post({ type: "arrival", id: 1, kind: "tool", braid: false });
  port.post({ type: "wake", urgent: true });
  assert.equal(s.sched.frames.size, 0);
  assert.equal(s.sched.timers.size, 0);
  assert.equal(s.before.count, 0);
  // The worker's loop report feeds the adapter (and so its activity lease).
  s.workerHost.lastWorker().emit({ gen: 1, msg: { type: "loop", active: true, rate: "slow" } });
  assert.deepEqual(box.messages, [{ type: "loop", active: true, rate: "slow" }]);
  const snap = port.inspect();
  assert.equal(snap.rafActive, true);
  assert.equal(snap.loopRate, "slow");
  assert.equal(snap.runnerMode, "thinking");
  assert.equal(snap.theme, "light");
  assert.equal(snap.W, 200);
  assert.equal(snap.contextResolved, false);
  assert.equal(s.sched.frames.size + s.sched.timers.size, 0);
});

test("remounts reuse the one worker and replies reach only the current generation", () => {
  const s = setup();
  const box1 = outbox(), box2 = outbox(), box3 = outbox();
  const port1 = createConvMotionPort(el(s.newCanvas()), s.host, box1.push);
  port1.post({ type: "wake", urgent: false });
  port1.dispose();
  const w = s.workerHost.lastWorker();
  assert.deepEqual(messages(w.posted).at(-1), { gen: 1, msg: { type: "dispose" } });
  assert.equal(w.terminated, false, "dispose keeps the persistent worker");

  const port2 = createConvMotionPort(el(s.newCanvas()), s.host, box2.push);
  assert.equal(port2.mode, "worker");
  assert.equal(s.workerHost.workers.length, 1);
  const canvas2 = messages(w.posted).at(-1);
  assert.equal(canvas2?.gen, 2);
  assert.equal(canvas2?.msg.type, "canvas");
  assert.equal(w.posted.at(-1)?.transfer.length, 1);

  w.emit({ gen: 1, msg: { type: "loop", active: true, rate: "fast" } });
  w.emit({ gen: 2, msg: { type: "entryLanded", id: 7 } });
  assert.deepEqual(box1.messages, []);
  assert.deepEqual(box2.messages, [{ type: "entryLanded", id: 7 }]);

  // A mount that replaces port2 without disposing it takes the replies over.
  const port3 = createConvMotionPort(el(s.newCanvas()), s.host, box3.push);
  w.emit({ gen: 2, msg: { type: "entryRetired", id: 7 } });
  w.emit({ gen: 3, msg: { type: "spawnFxDone", id: 2 } });
  assert.deepEqual(box2.messages, [{ type: "entryLanded", id: 7 }]);
  assert.deepEqual(box3.messages, [{ type: "spawnFxDone", id: 2 }]);
  // port2's late dispose is tagged with its generation, which the worker ignores.
  port2.dispose();
  assert.deepEqual(messages(w.posted).at(-1), { gen: 2, msg: { type: "dispose" } });
  w.emit({ gen: 3, msg: { type: "entryLanded", id: 3 } });
  assert.equal(box3.messages.length, 2, "port3 still receives after port2 disposed");
  port3.dispose();
  assert.equal(w.terminated, false);
});

test("shutdownConvMotionWorker terminates the document's worker; the next mount starts a new one", () => {
  const s = setup();
  const port = createConvMotionPort(el(s.newCanvas()), s.host, null);
  port.dispose();
  const w = s.workerHost.lastWorker();
  assert.equal(shutdownConvMotionWorker(s.workerHost), true);
  assert.equal(w.terminated, true);
  assert.deepEqual(s.workerHost.revoked, s.workerHost.created);
  assert.equal(shutdownConvMotionWorker(s.workerHost), false);
  assert.equal(shutdownConvMotionWorker(null), false);
  const next = createConvMotionPort(el(s.newCanvas()), s.host, null);
  assert.equal(next.mode, "worker");
  assert.equal(s.workerHost.workers.length, 2);
});

test("without OffscreenCanvas, Worker or worker source the selector stays local", () => {
  for (const variant of [{ workerHost: { noOffscreen: true } }, { workerHost: { noWorker: true } }, { source: null }, { source: "" }]) {
    const s = setup(variant);
    const canvas = s.newCanvas();
    const port = createConvMotionPort(el(canvas), s.host, null);
    assert.equal(port.mode, "local");
    assert.equal(s.workerHost.workers.length, 0);
    assert.equal(canvas.transferred, false);
    port.post({ type: "canvas", canvas: null, width: 100, height: 50, dpr: 1 });
    assert.equal(canvas.getContextCalls, 1);
    port.dispose();
  }
  const s = setup();
  const port = createConvMotionPort(null, s.host, null);
  assert.equal(port.mode, "local");
  assert.equal(port.canvas, null);
  // The worker port runs the same ladder when called directly.
  const direct = createWorkerConvMotionPort(el(s.newCanvas()), { ...s.host, workerSource: "" }, null);
  assert.equal(direct.mode, "local");
});

test("a worker that cannot start leaves the original canvas local, and the host stays local", () => {
  const s = setup({ workerHost: { workerThrows: true } });
  const canvas = s.newCanvas();
  const box = outbox();
  const port = createConvMotionPort(el(canvas), s.host, box.push);
  assert.equal(port.mode, "local");
  assert.equal(canvas.transferred, false);
  assert.equal(port.canvas, el(canvas));
  port.post({ type: "canvas", canvas: null, width: 100, height: 50, dpr: 1 });
  port.post({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  port.post({ type: "wake", urgent: false });
  assert.equal(canvas.getContextCalls, 1);
  assert.equal(s.sched.frames.size, 1, "the local loop runs on the main-thread frames");
  const attempts = s.workerHost.blobs.length;
  createConvMotionPort(el(s.newCanvas()), s.host, null);
  assert.equal(s.workerHost.blobs.length, attempts, "no second start attempt on a refused host");
});

test("a canvas that cannot transfer falls back locally, on a fresh element when it was transferred before", () => {
  const s = setup();
  const withContext = s.newCanvas();
  withContext.hasContext = true;
  const local = createConvMotionPort(el(withContext), s.host, null);
  assert.equal(local.mode, "local");
  assert.equal(local.canvas, el(withContext), "a canvas with a context keeps it");
  assert.deepEqual(s.replaced, []);

  // A reused element (already handed to the worker) cannot return a context.
  const reused = s.newCanvas();
  createConvMotionPort(el(reused), s.host, null).dispose();
  assert.equal(reused.transferred, true);
  const again = createConvMotionPort(el(reused), s.host, null);
  assert.equal(again.mode, "local");
  const fresh = s.doc.created.at(-1);
  assert.ok(fresh);
  assert.equal(again.canvas, el(fresh));
  assert.equal(reused.replacedBy, fresh);
  assert.deepEqual(s.replaced, [fresh]);
  assert.deepEqual(fresh.attributes, [{ name: "class", value: "d-conv-motion-canvas" }]);
  again.post({ type: "canvas", canvas: null, width: 100, height: 50, dpr: 1 });
  assert.equal(fresh.getContextCalls, 1);
  assert.equal(reused.getContextCalls, 0);
});

for (const transferPostThrows of [true, false]) {
  const failure = transferPostThrows ? "transfer post DataCloneError" : "worker context error";
  test(`${failure} at startup disposes the worker and paints locally on a fresh canvas`, () => {
    const s = setup({ workerHost: { transferPostThrows } });
    const canvas = s.newCanvas();
    canvas.setAttribute("aria-hidden", "true");
    const port = createConvMotionPort(el(canvas), s.host, null);
    const worker = s.workerHost.lastWorker();
    assert.equal(canvas.transferred, true);
    assert.equal(port.mode, transferPostThrows ? "local" : "worker");

    playState(port);
    port.post({ type: "wake", urgent: false });
    if (transferPostThrows) {
      assert.deepEqual(worker.posted, [], "the rejected transfer never reached the worker");
    } else {
      // A context failure can surface after the adapter sent state but before any worker reply.
      assert.equal(worker.posted[0]?.transfer.length, 1);
      assert.equal(messages(worker.posted).at(-1)?.msg.type, "wake");
      assert.equal(s.sched.frames.size, 0);
      worker.fail("Could not acquire a 2D context");
    }

    assert.equal(worker.terminateCalls, 1);
    assert.deepEqual(s.workerHost.revoked, [worker.url]);
    assert.equal(shutdownConvMotionWorker(s.workerHost), false, "the failed session is gone");
    assert.equal(port.mode, "local");
    const fresh = canvas.replacedBy;
    assert.ok(fresh);
    assert.notEqual(fresh, canvas);
    assert.equal(s.doc.created.length, 1);
    assert.equal(port.canvas, el(fresh));
    assert.equal(s.replaced.length, 1);
    assert.equal(s.replaced[0], fresh);
    assert.deepEqual(fresh.attributes, canvas.attributes);
    assert.equal(canvas.getContextCalls, 0);
    assert.equal(fresh.getContextCalls, 1);
    assert.equal(fresh.width, 400);
    const before = s.rec.calls.length;
    assert.equal(s.sched.flushFrames(), 1);
    assert.ok(s.rec.calls.slice(before).includes("fill"), "the first local frame paints the thinking cloud");
    assert.equal(port.inspect().draws, 1);

    port.dispose();
    assert.equal(s.sched.frames.size + s.sched.timers.size, 0);
    assert.equal(worker.terminateCalls, 1);
    assert.deepEqual(s.workerHost.revoked, [worker.url]);
  });
}

test("a runtime worker error swaps in a fresh canvas and continues locally with the latest state", () => {
  const s = setup();
  const canvas = s.newCanvas();
  const box = outbox();
  const port = createConvMotionPort(el(canvas), s.host, box.push);
  playState(port);
  port.post({ type: "arrival", id: 5, kind: "tool", braid: false });
  port.post({ type: "arrival", id: 6, kind: "tool", braid: false });
  port.post({ type: "spawnFx", id: 9, count: 2, hasTarget: false });
  port.post({ type: "wake", urgent: false });
  const w = s.workerHost.lastWorker();
  w.emit({ gen: 1, msg: { type: "entryRetired", id: 6 } });
  w.emit({ gen: 1, msg: { type: "loop", active: true, rate: "fast" } });
  box.messages.length = 0;

  w.fail("boom");
  assert.equal(w.terminated, true);
  assert.deepEqual(s.workerHost.revoked, s.workerHost.created);
  assert.equal(port.mode, "local");
  const fresh = s.doc.created.at(-1);
  assert.ok(fresh);
  assert.equal(canvas.replacedBy, fresh);
  assert.equal(port.canvas, el(fresh));
  assert.deepEqual(s.replaced, [fresh]);
  // The worker's in-flight strokes and flocks are released, then the loop restarts locally.
  assert.deepEqual(box.messages.slice(0, 3), [
    { type: "entryRetired", id: 5 },
    { type: "spawnFxDone", id: 9 },
    { type: "loop", active: false, rate: "idle" },
  ]);
  assert.deepEqual(box.ofType("loop").at(-1), { type: "loop", active: true, rate: "slow" });
  assert.equal(fresh.getContextCalls, 1);
  assert.equal(canvas.getContextCalls, 0);
  assert.equal(s.sched.frames.size, 1, "the replayed thinking runner animates on the main thread");
  const snap = port.inspect();
  assert.equal(snap.runnerMode, "thinking");
  assert.equal(snap.theme, "light");
  assert.equal(snap.W, 200);
  assert.equal(snap.anchorX, 40);
  assert.equal(snap.contextResolved, true);
  assert.equal(fresh.width, 400, "the replayed size reached the fresh canvas");

  // Later messages go to the local engine; a late worker reply is dropped.
  w.emit({ gen: 1, msg: { type: "entryLanded", id: 5 } });
  assert.equal(box.ofType("entryLanded").length, 0);
  s.sched.flushFrames();
  assert.equal(s.before.count, 1, "local mode measures dirty geometry in beforeFrame again");
  port.dispose();
  assert.equal(s.sched.frames.size + s.sched.timers.size, 0);

  // The failed host stays local for later mounts.
  const next = createConvMotionPort(el(s.newCanvas()), s.host, null);
  assert.equal(next.mode, "local");
  assert.equal(s.workerHost.workers.length, 1);
});


test("inspect mirrors only current generation impact telemetry across remount and dispose", () => {
  const s = setup();
  const first = createConvMotionPort(el(s.newCanvas()), s.host, null);
  const w = s.workerHost.lastWorker();
  assert.equal(first.inspect().impacts, 0);
  w.emit({ gen: 1, msg: { type: "impactCount", count: 2 } });
  assert.equal(first.inspect().impacts, 2);
  first.dispose();
  w.emit({ gen: 1, msg: { type: "impactCount", count: 9 } });
  assert.equal(first.inspect().impacts, 0);
  const next = createConvMotionPort(el(s.newCanvas()), s.host, null);
  assert.equal(s.workerHost.workers.length, 1);
  w.emit({ gen: 1, msg: { type: "impactCount", count: 9 } });
  assert.equal(next.inspect().impacts, 0);
  w.emit({ gen: 2, msg: { type: "impactCount", count: 3 } });
  assert.equal(next.inspect().impacts, 3);
  w.emit({ gen: 1, msg: { type: "impactCount", count: 0 } });
  assert.equal(next.inspect().impacts, 3);
  w.emit({ gen: 2, msg: { type: "impactCount", count: 0 } });
  assert.equal(next.inspect().impacts, 0);
  next.dispose();
});

test("fallback drops worker impact telemetry and inspect follows real local pulses", () => {
  const s = setup();
  const port = createConvMotionPort(el(s.newCanvas()), s.host, null);
  playState(port);
  const w = s.workerHost.lastWorker();
  w.emit({ gen: 1, msg: { type: "impactCount", count: 4 } });
  assert.equal(port.inspect().impacts, 4);
  w.fail("runtime failure");
  assert.equal(port.mode, "local");
  assert.equal(port.inspect().impacts, 0);
  w.emit({ gen: 1, msg: { type: "impactCount", count: 8 } });
  assert.equal(port.inspect().impacts, 0);
  port.post({ type: "pulse", fail: false });
  assert.equal(port.inspect().impacts, 1);
  port.post({ type: "frame", dt: 0.5 });
  assert.equal(port.inspect().impacts, 0);
  port.post({ type: "pulse", fail: true });
  port.post({ type: "clear" });
  assert.equal(port.inspect().impacts, 0);
  port.dispose();
});
