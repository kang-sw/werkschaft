import assert from "node:assert/strict";
import test from "node:test";
import { canTransferToOffscreen, startBlobWorker, transferCanvas } from "./offscreen-canvas-worker.ts";
import { createFakeCanvas, createFakeWorkerHost } from "./offscreen-canvas-worker-testing.ts";

test("capability detection needs transfer, OffscreenCanvas and Worker", () => {
  const canvas = createFakeCanvas();
  assert.equal(canTransferToOffscreen(canvas, createFakeWorkerHost()), true);
  assert.equal(canTransferToOffscreen(canvas, createFakeWorkerHost({ noOffscreen: true })), false);
  assert.equal(canTransferToOffscreen(canvas, createFakeWorkerHost({ noWorker: true })), false);
  assert.equal(canTransferToOffscreen({}, createFakeWorkerHost()), false);
  assert.equal(canTransferToOffscreen(null, createFakeWorkerHost()), false);
  assert.equal(canTransferToOffscreen(canvas, null), false);
});

test("startBlobWorker runs the source as a classic blob worker and relays messages", () => {
  const host = createFakeWorkerHost();
  const got: unknown[] = [];
  const handle = startBlobWorker<{ type: string }, { type: string }>(host, "self.onmessage=()=>{}", { name: "probe", onMessage: d => got.push(d) });
  assert.ok(handle);
  const w = host.lastWorker();
  assert.equal(w.url, host.created[0]);
  assert.deepEqual(w.options, { type: "classic", name: "probe" });
  assert.deepEqual(host.blobs[0], { parts: ["self.onmessage=()=>{}"], type: "text/javascript" });
  assert.equal(handle.post({ type: "hello" }), true);
  assert.deepEqual(w.posted, [{ message: { type: "hello" }, transfer: [] }]);
  w.emit({ type: "frame" });
  assert.deepEqual(got, [{ type: "frame" }]);
});

test("dispose terminates and revokes once, then drops posts and messages", () => {
  const host = createFakeWorkerHost();
  const got: unknown[] = [];
  const handle = startBlobWorker(host, "", { name: "probe", onMessage: d => got.push(d) });
  assert.ok(handle);
  const w = host.lastWorker();
  handle.dispose();
  handle.dispose();
  assert.equal(handle.isDisposed(), true);
  assert.equal(w.terminated, true);
  assert.deepEqual(host.revoked, host.created);
  assert.equal(handle.post({}), false);
  assert.equal(w.posted.length, 0);
  w.emit("late");
  assert.deepEqual(got, []);
});

test("an uncaught worker error disposes the handle before reporting", () => {
  const host = createFakeWorkerHost();
  const errors: string[] = [];
  let disposedAtReport = false;
  const handle = startBlobWorker(host, "", {
    name: "probe",
    onMessage() {},
    onError(reason) { errors.push(reason); disposedAtReport = handle?.isDisposed() ?? false; },
  });
  assert.ok(handle);
  host.lastWorker().fail("boom");
  assert.deepEqual(errors, ["boom"]);
  assert.equal(disposedAtReport, true);
  assert.equal(host.lastWorker().terminated, true);
  assert.deepEqual(host.revoked, host.created);
});

test("startBlobWorker returns null and leaks no URL when the Worker cannot start", () => {
  const refused = createFakeWorkerHost({ workerThrows: true });
  assert.equal(startBlobWorker(refused, "", { name: "probe", onMessage() {} }), null);
  assert.deepEqual(refused.revoked, refused.created);
  assert.equal(refused.created.length, 1);
  const absent = createFakeWorkerHost({ noWorker: true });
  assert.equal(startBlobWorker(absent, "", { name: "probe", onMessage() {} }), null);
  assert.equal(absent.created.length, 0);
});

test("post forwards the transfer list", () => {
  const host = createFakeWorkerHost();
  const handle = startBlobWorker(host, "", { name: "probe", onMessage() {} });
  assert.ok(handle);
  const canvas = createFakeCanvas(10, 20);
  const off = transferCanvas(canvas);
  assert.ok(off);
  handle.post({ type: "canvas", canvas: off }, [off as unknown as Transferable]);
  assert.equal(host.lastWorker().posted[0]?.transfer[0], off);
});

test("transferCanvas never throws: a second transfer or a taken context yields null", () => {
  const canvas = createFakeCanvas();
  assert.ok(transferCanvas(canvas));
  assert.equal(transferCanvas(canvas), null);
  const withContext = createFakeCanvas();
  withContext.hasContext = true;
  assert.equal(transferCanvas(withContext), null);
  assert.equal(transferCanvas({}), null);
});
