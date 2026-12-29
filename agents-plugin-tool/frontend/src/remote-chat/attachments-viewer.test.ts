import assert from "node:assert/strict";
import test, { type TestContext } from "node:test";
import { AttachmentViewer } from "./attachments-viewer.ts";
import { AttachmentURLCache } from "./attachments-cache.ts";
import type { AttachmentCacheSlot, AttachmentDiskCache } from "./attachments-disk.ts";
import { createAttachmentDiskCache } from "./attachments-idb-cache.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { blob, host } from "./attachments-fixture.test.ts";
import { decodeBase64URL, sealBlob } from "./blob-crypto.ts";
import { MemoryStore } from "./storage.ts";

const source = { host_id: "host_one" };
const DB = "ws-remote-blob-cache";
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(r => { resolve = r; });
  return { promise, resolve };
}
function urls(t: TestContext) {
  const created: string[] = [], revoked: string[] = [];
  t.mock.method(URL, "createObjectURL", () => {
    const url = "blob:" + (created.length + 1); created.push(url); return url;
  });
  t.mock.method(URL, "revokeObjectURL", (url: string) => { revoked.push(url); });
  return { created, revoked };
}
function diskStub(patch: Partial<AttachmentDiskCache> = {}): AttachmentDiskCache {
  return { lookup: async () => undefined, purgeHost: async () => {}, clearAll: async () => {}, close() {}, ...patch };
}
async function idb(t: TestContext) {
  const fixture = indexedDBFixture(), store = new MemoryStore(), warnings: unknown[][] = [];
  await store.putHost(host());
  t.mock.method(console, "warn", (...args: unknown[]) => { warnings.push(args); });
  const disk = createAttachmentDiskCache(store, { indexedDB: fixture.factory,
    storage: { estimate: async () => ({ quota: 1024 * 1024 }), persist: async () => false } });
  t.after(() => disk.close());
  await disk.lookup(source.host_id, "ready");
  return { fixture, store, disk, warnings, rows: () => fixture.snapshot(DB, "blobs") };
}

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
    const lease = viewer.resolve(c.descriptor, source);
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
      assert.equal(init!.credentials, "omit"); assert.equal(init!.cache, "no-store"); assert.equal(init!.redirect, "error");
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
  first.release(); assert.deepEqual(revoked, []);
  viewer.purgeHostMemory("origin_host"); assert.deepEqual(revoked, ["blob:test-1"]);
  viewer.destroy(); assert.deepEqual(revoked, ["blob:test-1", "blob:test-2"]);
});

for (const limits of [{ maxCount: 1, maxBytes: 64 }, { maxCount: 24, maxBytes: 6 }]) {
  test("active leases and dedupe survive total cap pressure " + JSON.stringify(limits), async t => {
    const { created, revoked } = urls(t);
    const a = await blob(), b = await blob(new TextEncoder().encode("next"));
    const files = new Map([[a.descriptor.blob_id, a.sealed], [b.descriptor.blob_id, b.sealed]]);
    let fetches = 0;
    const viewer = new AttachmentViewer({ host: () => host(), ...limits,
      fetch: async url => { fetches++; return new Response(new Uint8Array(files.get(String(url).split("/").at(-1)!)!)); } });
    t.after(() => viewer.destroy());
    const first = viewer.resolve(a.descriptor, source), duplicate = viewer.resolve(a.descriptor, source);
    const states: string[] = []; first.subscribe(s => states.push(s.type));
    await Promise.all([first.ready, duplicate.ready]);
    assert.equal(fetches, 1); assert.deepEqual(first.state, duplicate.state);
    const second = viewer.resolve(b.descriptor, source); await second.ready;
    assert.deepEqual(revoked, []); assert.equal(first.state.type, "file");
    first.release(); first.release(); assert.deepEqual(revoked, [], "the duplicate still pins the first URL");
    duplicate.release(); assert.deepEqual(revoked, [created[0]], "release retrims against the total including the leased second URL");
    assert.deepEqual(states, ["file"], "released subscribers are detached before eviction");
    second.release();
    const reused = viewer.resolve(b.descriptor, source); await reused.ready;
    assert.equal(fetches, 2); assert.equal(created.length, 2);
    viewer.destroy(); reused.release();
    assert.deepEqual(revoked, created);
  });

  test("an attachment larger than the byte cap lives until its last lease is released " + JSON.stringify(limits), async t => {
    const { created, revoked } = urls(t);
    const f = await blob(new Uint8Array(70));
    const viewer = new AttachmentViewer({ host: () => host(), ...limits,
      fetch: async () => new Response(new Uint8Array(f.sealed)) });
    t.after(() => viewer.destroy());
    const a = viewer.resolve(f.descriptor, source), b = viewer.resolve(f.descriptor, source);
    assert.equal((await a.ready).type, "file"); await b.ready;
    a.release(); assert.deepEqual(revoked, []); b.release(); assert.deepEqual(revoked, created);
  });
}

for (const limits of [{ maxCount: 2, maxBytes: 64 }, { maxCount: 24, maxBytes: 8 }]) {
  test("released URLs obey an LRU at both caps " + JSON.stringify(limits), async t => {
    const { created, revoked } = urls(t);
    const fixtures = await Promise.all(["aaaa", "bbbb", "cccc"].map(s => blob(new TextEncoder().encode(s))));
    let fetches = 0;
    const viewer = new AttachmentViewer({ host: () => host(), ...limits, fetch: async url => {
      fetches++; const f = fixtures.find(f => String(url).endsWith(f.descriptor.blob_id))!;
      return new Response(new Uint8Array(f.sealed));
    } }); t.after(() => viewer.destroy());
    const acquire = (index: number) => viewer.resolve(fixtures[index]!.descriptor, source);
    const a = acquire(0); await a.ready; a.release();
    const b = acquire(1); await b.ready; b.release();
    const recent = acquire(0); await recent.ready; recent.release();
    assert.equal(fetches, 2); assert.deepEqual(revoked, []);
    const c = acquire(2); await c.ready; c.release();
    assert.deepEqual(revoked, [created[1]], "least recently released URL goes first");
    const retained = acquire(0); await retained.ready;
    assert.equal(fetches, 3); assert.deepEqual(retained.state, a.state);
    const evicted = acquire(1); await evicted.ready;
    assert.equal(fetches, 4); assert.deepEqual(revoked, [created[1], created[2]]);
    retained.release(); evicted.release(); viewer.destroy();
    assert.equal(new Set(revoked).size, 4);
  });
}

test("default 24-entry and 64 MiB caps count pinned URLs and never scan them for eviction", t => {
  const { created, revoked } = urls(t);
  const cache = new AttachmentURLCache(); t.after(() => cache.destroy());
  const keys = Array.from({ length: 25 }, () => ({}));
  for (const key of keys) cache.put(key, new Blob(["x"]), () => {});
  assert.deepEqual(revoked, []);
  cache.release(keys[0]!); assert.deepEqual(revoked, [created[0]]);
  cache.destroy();
  const bytes = new AttachmentURLCache(); t.after(() => bytes.destroy());
  const a = {}, b = {}, c = {};
  // Logical accounting sizes avoid allocating 72 MiB; URL creation is a stub.
  const large = { size: 24 * 1024 * 1024 } as Blob;
  bytes.put(a, large, () => {}); bytes.put(b, large, () => {}); bytes.put(c, large, () => {});
  assert.equal(revoked.length, 25);
  bytes.release(a); assert.equal(revoked.at(-1), created[25]);
  bytes.release(b); assert.equal(revoked.length, 26, "48 MiB including one pinned entry is within the cap");
});

test("purge isolates hosts, drops idle URLs and fences leased URLs through same-descriptor re-pair", async t => {
  const { created, revoked } = urls(t);
  const f = await blob(), idle = await blob();
  let fetches = 0, purges = 0;
  const viewer = new AttachmentViewer({ host: id => host({ host_id: id }),
    diskCache: diskStub({ purgeHost: id => { assert.equal(id, source.host_id); purges++; return Promise.resolve(); } }),
    fetch: async url => { fetches++; return new Response(new Uint8Array(String(url).endsWith(f.descriptor.blob_id) ? f.sealed : idle.sealed)); } });
  t.after(() => viewer.destroy());
  const leased = viewer.resolve(f.descriptor, source); await leased.ready;
  const released = viewer.resolve(idle.descriptor, source); await released.ready; released.release();
  const other = viewer.resolve(f.descriptor, { host_id: "other" }); await other.ready; other.release();
  const pending = viewer.purgeHost(source.host_id);
  assert.equal(purges, 1, "disk invalidation starts synchronously"); await pending;
  assert.deepEqual(revoked, [created[1]]); assert.equal(leased.state.type, "file");
  const replacement = viewer.resolve(f.descriptor, source); await replacement.ready;
  assert.equal(fetches, 4); assert.notDeepEqual(replacement.state, leased.state);
  const reusedOther = viewer.resolve(f.descriptor, { host_id: "other" }); await reusedOther.ready;
  assert.equal(fetches, 4);
  leased.release(); assert.deepEqual(revoked, [created[1], created[0]]);
  assert.equal(replacement.state.type, "file");
  replacement.release(); reusedOther.release();
  viewer.purgeHostMemory(source.host_id); assert.equal(purges, 1, "local purge never touches disk");
  assert.deepEqual(revoked, [created[1], created[0], created[3]]);
});

for (const phase of ["host", "lookup", "fetch", "put"] as const) {
  test("purge fences an old " + phase + " continuation and its ready promise after same-descriptor re-pair", async t => {
    const { created, revoked } = urls(t), f = await blob();
    const entered = deferred<void>(), gate = deferred<void>();
    let first = true, fetches = 0, puts = 0, purges = 0;
    const pause = async () => { if (first) { first = false; entered.resolve(); await gate.promise; } };
    const slot: AttachmentCacheSlot = { corrupt: async () => {}, put: async () => { puts++; if (phase === "put") await pause(); } };
    const viewer = new AttachmentViewer({
      host: async () => { if (phase === "host") await pause(); return host(); },
      diskCache: diskStub({
        lookup: async () => { if (phase === "lookup") await pause(); return slot; },
        purgeHost: async () => { purges++; },
      }),
      fetch: async () => { fetches++; if (phase === "fetch") await pause(); return new Response(new Uint8Array(f.sealed)); },
    }); t.after(() => viewer.destroy());
    const old = viewer.resolve(f.descriptor, source); await entered.promise;
    const purge = viewer.purgeHost(source.host_id); assert.equal(purges, 1);
    const fresh = viewer.resolve(f.descriptor, source);
    assert.notEqual(fresh.ready, old.ready);
    gate.resolve(); await purge;
    assert.equal((await old.ready).type, "unavailable"); assert.equal(old.state.type, "unavailable");
    assert.equal((await fresh.ready).type, "file"); assert.equal(created.length, 1);
    assert.equal(fetches, phase === "host" || phase === "lookup" ? 1 : 2);
    assert.equal(puts, phase === "put" ? 2 : 1, "purged pre-put continuations cannot persist");
    old.release(); assert.deepEqual(revoked, []); assert.equal(fresh.state.type, "file");
    fresh.release();
  });
}

test("final release aborts in-flight relay work but a duplicate lease keeps it alive", async t => {
  const { created } = urls(t), f = await blob(), entered = deferred<void>();
  let signal: AbortSignal | undefined, fetches = 0;
  const viewer = new AttachmentViewer({ host: () => host(), fetch: async (_url, init) => {
    fetches++; signal = init!.signal!;
    if (fetches > 1) return new Response(new Uint8Array(f.sealed));
    entered.resolve();
    return new Promise<Response>((_resolve, reject) => signal!.addEventListener("abort", () => reject(signal!.reason), { once: true }));
  } }); t.after(() => viewer.destroy());
  const a = viewer.resolve(f.descriptor, source), b = viewer.resolve(f.descriptor, source);
  await entered.promise; a.release(); assert.equal(signal!.aborted, false);
  b.release(); assert.equal(signal!.aborted, true);
  assert.equal((await b.ready).type, "unavailable"); assert.deepEqual(created, []);
  const retry = viewer.resolve(f.descriptor, source); assert.equal((await retry.ready).type, "file");
  assert.equal(fetches, 2); retry.release();
});

test("queued released work never fetches, and destruction revokes purged leases and closes disk once", async t => {
  const { created, revoked } = urls(t), a = await blob(), b = await blob();
  let fetches = 0, closes = 0;
  const viewer = new AttachmentViewer({ host: () => host(),
    diskCache: diskStub({ close: () => { closes++; } }),
    fetch: async () => { fetches++; return new Response(new Uint8Array(a.sealed)); } });
  t.after(() => viewer.destroy());
  const first = viewer.resolve(a.descriptor, source), queued = viewer.resolve(b.descriptor, source);
  queued.release(); assert.equal((await queued.ready).type, "unavailable"); await first.ready;
  assert.equal(fetches, 1);
  viewer.purgeHostMemory(source.host_id); viewer.destroy(); viewer.destroy();
  assert.deepEqual(revoked, created); assert.equal(closes, 1);
  const closed = viewer.resolve(a.descriptor, source); assert.equal((await closed.ready).type, "unavailable");
  first.release(); closed.release(); assert.equal(fetches, 1); assert.equal(closes, 1);
});

test("destroy during an in-flight fetch creates no leaked URLs or ciphertext puts", async t => {
  const { created } = urls(t), entered = deferred<void>(), gate = deferred<void>(), f = await blob();
  let puts = 0, closes = 0;
  const viewer = new AttachmentViewer({ host: () => host(),
    diskCache: diskStub({ lookup: async () => ({ corrupt: async () => {}, put: async () => { puts++; } }), close: () => { closes++; } }),
    fetch: async () => { entered.resolve(); await gate.promise; return new Response(new Uint8Array(f.sealed)); } });
  t.after(() => viewer.destroy());
  const lease = viewer.resolve(f.descriptor, source);
  await entered.promise; viewer.destroy(); gate.resolve();
  assert.equal((await lease.ready).type, "unavailable"); assert.equal(lease.state.type, "unavailable");
  assert.deepEqual(created, []); assert.equal(puts, 0); assert.equal(closes, 1);
});

test("verified IDB hits avoid relay and every hit is rechecked after memory eviction", async t => {
  const h = await idb(t), { created } = urls(t), f = await blob();
  const slot = await h.disk.lookup(source.host_id, f.descriptor.blob_id); assert.ok(slot);
  await slot.put(new Uint8Array(f.sealed).buffer);
  let fetches = 0;
  const viewer = new AttachmentViewer({ host: () => host(), diskCache: h.disk,
    fetch: async () => { fetches++; return new Response(new Uint8Array(f.sealed)); } });
  t.after(() => viewer.destroy());
  const a = viewer.resolve(f.descriptor, source); assert.equal((await a.ready).type, "file"); a.release();
  viewer.purgeHostMemory(source.host_id);
  const b = viewer.resolve(f.descriptor, source); assert.equal((await b.ready).type, "file"); b.release();
  assert.equal(fetches, 0); assert.equal(created.length, 2);
  viewer.purgeHostMemory(source.host_id);
  const damaged = new Uint8Array(f.sealed); damaged[0] = damaged[0]! ^ 1;
  h.fixture.seed(DB, "blobs", [{ key: [source.host_id, f.descriptor.blob_id], value: damaged.buffer }]);
  const c = viewer.resolve(f.descriptor, source); assert.equal((await c.ready).type, "file");
  assert.equal(fetches, 1); assert.deepEqual(h.rows()[0]!.value, new Uint8Array(f.sealed).buffer);
  assert.deepEqual(h.warnings, [["Attachment disk cache: corrupt"]]); c.release();
});

for (const corruption of ["tag", "hash"] as const) {
  test("IDB " + corruption + " corruption is removed before refetch and only exact verified sealed bytes persist", async t => {
    const h = await idb(t), f = await blob();
    const bad = corruption === "tag" ? new Uint8Array(f.sealed) : sealBlob(new Uint8Array(f.bytes.length).fill(7),
      { cek: decodeBase64URL(f.descriptor.cek, 32), nonce: decodeBase64URL(f.descriptor.nonce, 24) });
    if (corruption === "tag") bad[bad.length - 1] = bad[bad.length - 1]! ^ 1;
    const slot = await h.disk.lookup(source.host_id, f.descriptor.blob_id); assert.ok(slot); await slot.put(new Uint8Array(bad).buffer);
    let fetches = 0;
    const viewer = new AttachmentViewer({ host: () => host(), diskCache: h.disk,
      fetch: async () => {
        fetches++; assert.deepEqual(h.rows(), [], "corrupt ciphertext is gone before relay");
        return new Response(new Uint8Array(f.sealed));
      } }); t.after(() => viewer.destroy());
    const lease = viewer.resolve(f.descriptor, source); assert.equal((await lease.ready).type, "file"); assert.equal(fetches, 1);
    assert.deepEqual(h.rows(), [{ key: [source.host_id, f.descriptor.blob_id], value: new Uint8Array(f.sealed).buffer }]);
    const meta = h.fixture.snapshot(DB, "meta").filter(row => Array.isArray(row.key))[0]!.value as object;
    assert.deepEqual(Object.keys(meta).sort(), ["blobId", "bytes", "hostId", "usedAt"]);
    assert.deepEqual(h.warnings, [["Attachment disk cache: corrupt"]]); lease.release();
  });
}

test("a bad IDB hit plus bad relay bytes is rejected and never persisted", async t => {
  const h = await idb(t), { created } = urls(t), f = await blob();
  const bad = new Uint8Array(f.sealed); bad[0] = bad[0]! ^ 1;
  const slot = await h.disk.lookup(source.host_id, f.descriptor.blob_id); assert.ok(slot); await slot.put(bad.buffer);
  const viewer = new AttachmentViewer({ host: () => host(), diskCache: h.disk,
    fetch: async () => new Response(new Uint8Array(bad)) }); t.after(() => viewer.destroy());
  const lease = viewer.resolve(f.descriptor, source);
  assert.equal((await lease.ready).type, "rejected"); assert.deepEqual(created, []); assert.deepEqual(h.rows(), []);
  lease.release();
});

test("quota failures warn once and leave verified relay images usable", async t => {
  const h = await idb(t), { created } = urls(t);
  const fixtures = await Promise.all([1, 2].map(n => blob(Uint8Array.from([137,80,78,71,13,10,26,10,n]), { kind: "image", mime: "image/png" })));
  const viewer = new AttachmentViewer({ host: () => host(), diskCache: h.disk,
    fetch: async url => new Response(new Uint8Array(fixtures.find(f => String(url).endsWith(f.descriptor.blob_id))!.sealed)) });
  t.after(() => viewer.destroy());
  for (const f of fixtures) {
    h.fixture.failNextRequest("put", "blobs", new DOMException("private attachment", "QuotaExceededError"));
    const lease = viewer.resolve(f.descriptor, source); assert.equal((await lease.ready).type, "image"); lease.release();
  }
  assert.equal(created.length, 2); assert.deepEqual(h.rows(), []);
  assert.deepEqual(h.warnings, [["Attachment disk cache: quota"]]);
});

for (const failure of ["lookup", "put", "corrupt", "purge", "close"] as const) {
  test("storage " + failure + " failures fail open without changing relay behavior", async t => {
    const { created } = urls(t), f = await blob();
    const fail = () => { throw new DOMException("denied", "SecurityError"); };
    let fetches = 0, writes = 0;
    const slot: AttachmentCacheSlot = {
      sealed: failure === "corrupt" ? new ArrayBuffer(1) : undefined,
      corrupt: failure === "corrupt" ? fail : async () => {},
      put: async sealed => { writes++; assert.deepEqual(sealed, new Uint8Array(f.sealed).buffer); if (failure === "put") fail(); },
    };
    const viewer = new AttachmentViewer({ host: () => host(), diskCache: diskStub({
      lookup: failure === "lookup" ? fail : async () => slot,
      purgeHost: failure === "purge" ? fail : async () => {},
      close: failure === "close" ? fail : () => {},
    }), fetch: async () => { fetches++; return new Response(new Uint8Array(f.sealed)); } });
    t.after(() => viewer.destroy());
    const lease = viewer.resolve(f.descriptor, source); assert.equal((await lease.ready).type, "file");
    assert.equal(fetches, 1); assert.equal(writes, failure === "lookup" ? 0 : 1); assert.equal(created.length, 1);
    lease.release(); await viewer.purgeHost(source.host_id); viewer.destroy();
  });
}

test("cache failures preserve 404 expiry and invalid hosts cannot use cache or relay", async t => {
  const f = await blob();
  const disk = diskStub({ lookup: async () => { throw new Error("unavailable"); } });
  const expired = new AttachmentViewer({ host: () => host(), diskCache: disk, fetch: async () => new Response(null, { status: 404 }) });
  t.after(() => expired.destroy());
  const lease = expired.resolve(f.descriptor, source); assert.equal((await lease.ready).type, "expired"); lease.release();
  let reads = 0;
  for (const h of [undefined, host({ status: "unpaired" }), host({ status: "local", is_local: true })]) {
    const viewer = new AttachmentViewer({ host: () => h, diskCache: diskStub({ lookup: async () => { reads++; return undefined; } }),
      fetch: async () => assert.fail("invalid hosts never fetch") }); t.after(() => viewer.destroy());
    const invalid = viewer.resolve(f.descriptor, source); assert.equal((await invalid.ready).type, "unavailable"); invalid.release();
  }
  assert.equal(reads, 0);
});
