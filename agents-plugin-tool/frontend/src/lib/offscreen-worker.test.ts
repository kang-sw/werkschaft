import test from 'node:test';
import assert from 'node:assert/strict';
import { startBlobWorker, supportsOffscreenTransfer, transferCanvas } from './offscreen-worker.ts';
import type { OffscreenWorkerHost } from './offscreen-worker.ts';

interface FakeHostOptions { workerThrows?: boolean; terminateThrows?: boolean }

function fakeHost(options: FakeHostOptions = {}) {
  const created: string[] = [];
  const revoked: string[] = [];
  const blobs: { parts: BlobPart[]; type: string | undefined }[] = [];
  const workers: { url: string; options: WorkerOptions | undefined; terminated: number }[] = [];
  class FakeWorker {
    record: { url: string; options: WorkerOptions | undefined; terminated: number };
    constructor(url: string, workerOptions?: WorkerOptions) {
      if (options.workerThrows) throw new Error('SecurityError');
      this.record = { url, options: workerOptions, terminated: 0 };
      workers.push(this.record);
    }
    terminate() {
      this.record.terminated++;
      if (options.terminateThrows) throw new Error('terminate failed');
    }
  }
  class FakeBlob { constructor(parts: BlobPart[], blobOptions?: BlobPropertyBag) { blobs.push({ parts, type: blobOptions?.type }); } }
  const host: OffscreenWorkerHost = {
    Worker: FakeWorker as unknown as OffscreenWorkerHost['Worker'],
    Blob: FakeBlob as unknown as OffscreenWorkerHost['Blob'],
    URL: {
      createObjectURL: () => { const url = `blob:fake/${created.length + 1}`; created.push(url); return url; },
      revokeObjectURL: (url: string) => { revoked.push(url); },
    },
    OffscreenCanvas: class {},
    HTMLCanvasElement: { prototype: { transferControlToOffscreen() {} } },
  };
  return { host, created, revoked, blobs, workers };
}

test('startBlobWorker starts a named classic worker from a JS blob URL', () => {
  const fixture = fakeHost();
  const handle = startBlobWorker(fixture.host, 'self.x = 1;', 'scenery');
  assert.ok(handle);
  assert.equal(handle.url, 'blob:fake/1');
  assert.deepEqual(fixture.blobs, [{ parts: ['self.x = 1;'], type: 'text/javascript' }]);
  assert.equal(fixture.workers.length, 1);
  assert.equal(fixture.workers[0]!.url, 'blob:fake/1');
  assert.deepEqual(fixture.workers[0]!.options, { type: 'classic', name: 'scenery' });
  assert.equal(handle.terminated, false);
});

test('startBlobWorker keeps the blob URL alive until terminate, which is idempotent', () => {
  const fixture = fakeHost();
  const handle = startBlobWorker(fixture.host, 'void 0;', 'w')!;
  assert.deepEqual(fixture.revoked, []);
  handle.terminate();
  assert.deepEqual(fixture.revoked, ['blob:fake/1']);
  assert.equal(fixture.workers[0]!.terminated, 1);
  assert.equal(handle.terminated, true);
  handle.terminate();
  assert.deepEqual(fixture.revoked, ['blob:fake/1']);
  assert.equal(fixture.workers[0]!.terminated, 1);
});

test('terminate still revokes the URL when worker.terminate throws', () => {
  const fixture = fakeHost({ terminateThrows: true });
  const handle = startBlobWorker(fixture.host, 'void 0;', 'w')!;
  assert.throws(() => handle.terminate());
  assert.deepEqual(fixture.revoked, ['blob:fake/1']);
  handle.terminate();
  assert.equal(fixture.workers[0]!.terminated, 1);
});

test('startBlobWorker returns null and revokes the URL when the Worker constructor throws', () => {
  const fixture = fakeHost({ workerThrows: true });
  assert.equal(startBlobWorker(fixture.host, 'void 0;', 'w'), null);
  assert.deepEqual(fixture.created, ['blob:fake/1']);
  assert.deepEqual(fixture.revoked, ['blob:fake/1']);
});

test('startBlobWorker returns null without creating a URL when an API is missing', () => {
  for (const key of ['Worker', 'Blob'] as const) {
    const fixture = fakeHost();
    delete fixture.host[key];
    assert.equal(startBlobWorker(fixture.host, 'void 0;', 'w'), null);
    assert.deepEqual(fixture.created, []);
  }
  const fixture = fakeHost();
  fixture.host.URL = {};
  assert.equal(startBlobWorker(fixture.host, 'void 0;', 'w'), null);
});

test('supportsOffscreenTransfer requires every API and tolerates throwing windows', () => {
  assert.equal(supportsOffscreenTransfer(fakeHost().host), true);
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
    const { host } = fakeHost();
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
