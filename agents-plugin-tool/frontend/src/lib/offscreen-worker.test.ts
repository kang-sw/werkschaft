import test from 'node:test';
import assert from 'node:assert/strict';
import { startBlobWorker, supportsOffscreenTransfer, transferCanvas } from './offscreen-worker.ts';
import type { OffscreenWorkerHost } from './offscreen-worker.ts';
import { createFakeCanvas, createFakeWorkerHost } from './offscreen-worker-testing.ts';

test('startBlobWorker starts a named classic worker from a JS blob URL', () => {
  const fixture = createFakeWorkerHost();
  const handle = startBlobWorker(fixture, 'self.x = 1;', 'scenery');
  assert.ok(handle);
  assert.equal(handle.url, 'blob:fake/1');
  assert.deepEqual(fixture.blobs, [{ parts: ['self.x = 1;'], type: 'text/javascript' }]);
  assert.equal(fixture.workers.length, 1);
  assert.equal(fixture.workers[0]!.url, 'blob:fake/1');
  assert.deepEqual(fixture.workers[0]!.options, { type: 'classic', name: 'scenery' });
  assert.equal(handle.terminated, false);
});

test('startBlobWorker keeps the blob URL alive until terminate, which is idempotent', () => {
  const fixture = createFakeWorkerHost();
  const handle = startBlobWorker(fixture, 'void 0;', 'w')!;
  assert.deepEqual(fixture.revoked, []);
  handle.terminate();
  assert.deepEqual(fixture.revoked, ['blob:fake/1']);
  assert.equal(fixture.workers[0]!.terminateCalls, 1);
  assert.equal(handle.terminated, true);
  handle.terminate();
  assert.deepEqual(fixture.revoked, ['blob:fake/1']);
  assert.equal(fixture.workers[0]!.terminateCalls, 1);
});

test('terminate still revokes the URL when worker.terminate throws', () => {
  const fixture = createFakeWorkerHost({ terminateThrows: true });
  const handle = startBlobWorker(fixture, 'void 0;', 'w')!;
  assert.throws(() => handle.terminate());
  assert.deepEqual(fixture.revoked, ['blob:fake/1']);
  handle.terminate();
  assert.equal(fixture.workers[0]!.terminateCalls, 1);
});

test('startBlobWorker returns null and revokes the URL when the Worker constructor throws', () => {
  const fixture = createFakeWorkerHost({ workerThrows: true });
  assert.equal(startBlobWorker(fixture, 'void 0;', 'w'), null);
  assert.deepEqual(fixture.created, ['blob:fake/1']);
  assert.deepEqual(fixture.revoked, ['blob:fake/1']);
});

test('startBlobWorker returns null without creating a URL when an API is missing', () => {
  for (const key of ['Worker', 'Blob'] as const) {
    const fixture = createFakeWorkerHost();
    delete fixture[key];
    assert.equal(startBlobWorker(fixture, 'void 0;', 'w'), null);
    assert.deepEqual(fixture.created, []);
  }
  const fixture = createFakeWorkerHost();
  fixture.URL = {};
  assert.equal(startBlobWorker(fixture, 'void 0;', 'w'), null);
});

test('supportsOffscreenTransfer requires every API and tolerates throwing windows', () => {
  assert.equal(supportsOffscreenTransfer(createFakeWorkerHost()), true);
  assert.equal(supportsOffscreenTransfer(null), false);
  assert.equal(supportsOffscreenTransfer(undefined), false);
  for (const strip of [
    (host: OffscreenWorkerHost) => { delete host.Worker; },
    (host: OffscreenWorkerHost) => { delete host.Blob; },
    (host: OffscreenWorkerHost) => { host.URL = { revokeObjectURL() {} }; },
    (host: OffscreenWorkerHost) => { delete host.OffscreenCanvas; },
    (host: OffscreenWorkerHost) => { host.HTMLCanvasElement = { prototype: {} }; },
    (host: OffscreenWorkerHost) => { delete host.HTMLCanvasElement; },
  ]) {
    const host = createFakeWorkerHost();
    strip(host);
    assert.equal(supportsOffscreenTransfer(host), false);
  }
  const hostile = Object.defineProperty({}, 'Worker', { get() { throw new Error('SecurityError'); } });
  assert.equal(supportsOffscreenTransfer(hostile as OffscreenWorkerHost), false);
});

test('transferCanvas returns the offscreen canvas, or null when the transfer throws', () => {
  const offscreen = {} as OffscreenCanvas;
  const ok = { transferControlToOffscreen: () => offscreen } as unknown as HTMLCanvasElement;
  assert.equal(transferCanvas(ok), offscreen);
  const used = { transferControlToOffscreen: () => { throw new Error('InvalidStateError'); } } as unknown as HTMLCanvasElement;
  assert.equal(transferCanvas(used), null);
});

test('a transferred canvas reaches the worker in the transfer list and cannot transfer again', () => {
  const host = createFakeWorkerHost();
  const handle = startBlobWorker(host, 'void 0;', 'probe')!;
  const canvas = createFakeCanvas(10, 20);
  const off = transferCanvas(canvas as unknown as HTMLCanvasElement);
  assert.ok(off);
  handle.worker.postMessage({ type: 'canvas', canvas: off }, [off]);
  assert.equal(host.lastWorker().posted[0]?.transfer[0], off);
  assert.equal(transferCanvas(canvas as unknown as HTMLCanvasElement), null);
  const withContext = createFakeCanvas();
  withContext.hasContext = true;
  assert.equal(transferCanvas(withContext as unknown as HTMLCanvasElement), null);
  assert.equal(transferCanvas({} as HTMLCanvasElement), null);
  handle.terminate();
});
