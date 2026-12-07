import assert from "node:assert/strict";
import test from "node:test";
import { AttachmentViewer } from "./attachments-viewer.ts";
import { blob, host } from "./attachments-fixture.test.ts";

test("download fails closed on SHA tamper and sealed length mismatch; 404 expires; outages retry", async t => {
  const f = await blob();
  const cases = [
    { descriptor: { ...f.descriptor, sha256: "0".repeat(64) }, response: () => new Response(new Uint8Array(f.sealed)), state: "rejected" },
    { descriptor: f.descriptor, response: () => new Response(new Uint8Array(f.sealed.subarray(0, -1))), state: "rejected" },
    { descriptor: f.descriptor, response: () => new Response(new Uint8Array(f.sealed), { headers: { "Content-Length": "1" } }), state: "rejected" },
    { descriptor: f.descriptor, response: () => new Response(null, { status: 404 }), state: "expired" },
    { descriptor: f.descriptor, response: () => new Response(null, { status: 503 }), state: "unavailable" },
  ];
  for (const c of cases) {
    const viewer = new AttachmentViewer({ host: () => host(), fetch: async () => c.response() });
    t.after(() => viewer.destroy());
    const lease = viewer.resolve(c.descriptor, { host_id: "host_one" });
    assert.equal(lease.state.type, "loading");
    assert.equal((await lease.ready).type, c.state); lease.release();
  }
});

test("SVG claimed as image is an octet-stream download, while magic raster can render inline", async t => {
  const blobs: Blob[] = [], revoked: string[] = [];
  t.mock.method(URL, "createObjectURL", (value: Blob) => { blobs.push(value); return "blob:test-" + blobs.length; });
  t.mock.method(URL, "revokeObjectURL", (url: string) => { revoked.push(url); });
  const svg = await blob(new TextEncoder().encode("<svg onload='bad()'/>"), { kind: "image", mime: "image/png" });
  const png = await blob(Uint8Array.from([137,80,78,71,13,10,26,10]), { kind: "image", mime: "image/png" });
  const files = new Map([[svg.descriptor.blob_id, svg.sealed], [png.descriptor.blob_id, png.sealed]]);
  const seenHosts: string[] = [];
  const viewer = new AttachmentViewer({
    host: id => { seenHosts.push(id); return host({ host_id: id }); },
    fetch: async (url, init) => {
      assert.equal((init!.headers as Record<string, string>)["X-WS-Host"], "origin_host");
      return new Response(new Uint8Array(files.get(String(url).split("/").at(-1)!)!));
    },
  }); t.after(() => viewer.destroy());
  const first = viewer.resolve(svg.descriptor, { host_id: "origin_host" });
  assert.deepEqual(await first.ready, { type: "file", objectURL: "blob:test-1", name: "sample.bin" });
  assert.equal(blobs[0]!.type, "application/octet-stream");
  const second = viewer.resolve(png.descriptor, { host_id: "origin_host" });
  assert.equal((await second.ready).type, "image");
  assert.equal(blobs[1]!.type, "image/png");
  assert.deepEqual(seenHosts, ["origin_host", "origin_host"]);
  first.release(); assert.deepEqual(revoked, ["blob:test-1"]);
  viewer.destroy(); assert.deepEqual(revoked, ["blob:test-1", "blob:test-2"]);
});

test("concurrent resolves dedupe; LRU count/byte eviction revokes and notifies; final release and teardown revoke", async t => {
  let created = 0, fetches = 0;
  const revoked: string[] = [];
  t.mock.method(URL, "createObjectURL", () => "blob:" + ++created);
  t.mock.method(URL, "revokeObjectURL", (url: string) => { revoked.push(url); });
  const a = await blob(), b = await blob(new TextEncoder().encode("second"));
  const files = new Map([[a.descriptor.blob_id, a.sealed], [b.descriptor.blob_id, b.sealed]]);
  const viewer = new AttachmentViewer({ host: () => host(), maxCount: 1, maxBytes: 12,
    fetch: async url => { fetches++; return new Response(new Uint8Array(files.get(String(url).split("/").at(-1)!)!)); } });
  const first = viewer.resolve(a.descriptor, { host_id: "host_one" }), duplicate = viewer.resolve(a.descriptor, { host_id: "host_one" });
  const states: string[] = []; first.subscribe(s => states.push(s.type));
  await Promise.all([first.ready, duplicate.ready]);
  assert.equal(fetches, 1);
  const second = viewer.resolve(b.descriptor, { host_id: "host_one" }); await second.ready;
  assert.deepEqual(revoked, ["blob:1"]);
  assert.deepEqual(states, ["file", "unavailable"]);
  assert.equal(first.state.type, "unavailable");
  const replacement = viewer.resolve(a.descriptor, { host_id: "host_one" }); await replacement.ready;
  first.release(); duplicate.release(); // An old lease cannot revoke its replacement.
  assert.equal(replacement.state.type, "file");
  assert.deepEqual(revoked, ["blob:1", "blob:2"]);
  viewer.destroy(); assert.deepEqual(revoked, ["blob:1", "blob:2", "blob:3"]);
  replacement.release(); second.release();

  const bytes = new AttachmentViewer({ host: () => host(), maxCount: 10, maxBytes: 6,
    fetch: async url => new Response(new Uint8Array(files.get(String(url).split("/").at(-1)!)!)) });
  const x = bytes.resolve(a.descriptor, { host_id: "host_one" }); await x.ready;
  const y = bytes.resolve(b.descriptor, { host_id: "host_one" }); await y.ready;
  assert.equal(x.state.type, "unavailable");
  bytes.destroy();
  assert.deepEqual(revoked, ["blob:1", "blob:2", "blob:3", "blob:4", "blob:5"]);
});

test("destroy during an in-flight fetch creates no leaked URLs", async t => {
  let entered!: () => void, release!: () => void;
  const started = new Promise<void>(r => { entered = r; }), gate = new Promise<void>(r => { release = r; });
  const f = await blob();
  t.mock.method(URL, "createObjectURL", () => { assert.fail("must not create after teardown"); });
  const viewer = new AttachmentViewer({ host: () => host(), fetch: async () => { entered(); await gate; return new Response(new Uint8Array(f.sealed)); } });
  const lease = viewer.resolve(f.descriptor, { host_id: "host_one" });
  await started; viewer.destroy(); release();
  assert.equal((await lease.ready).type, "unavailable");
  assert.equal(lease.state.type, "unavailable");
});
