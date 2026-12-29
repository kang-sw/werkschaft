import assert from "node:assert/strict";
import test, { type TestContext } from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { createAttachmentDiskCache } from "./attachments-idb-cache.ts";
import type { AttachmentDiskCache } from "./attachments-disk.ts";
import { MemoryStore } from "./storage.ts";

const DB = "ws-remote-blob-cache", HOST = "private-host", OTHER = "other-private-host";
const MiB = 1024 * 1024;
const sealed = (size = 5, fill = 91): ArrayBuffer => new Uint8Array(size).fill(fill).buffer;
type Storage = Pick<StorageManager, "estimate" | "persist">;
type State = { epoch: string; bytes: number; count: number; tick: number };
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(ready => { resolve = ready; });
  return { promise, resolve };
}
const storageFor = (quota: number): Storage => ({
  estimate: async () => ({ quota }), persist: async () => false,
});
async function setup(t: TestContext, quota = 500_000) {
  const fixture = indexedDBFixture(), store = new MemoryStore(), warnings: unknown[][] = [];
  t.mock.method(console, "warn", (...args: unknown[]) => { warnings.push(args); });
  const host = async (id = HOST, status: "paired" | "unpaired" | "local" = "paired"): Promise<void> => {
    await store.putHost({ host_id: id, host_name: "private-file-name.png", relay_url: "https://relay.example",
      is_local: status === "local", status, last_seq: 0, updated_at: "today" });
  };
  await host(); await host(OTHER);
  const mount = (storage: Storage = storageFor(quota)): AttachmentDiskCache => {
    const cache = createAttachmentDiskCache(store, { indexedDB: fixture.factory, storage });
    t.after(() => cache.close()); return cache;
  };
  const cache = mount();
  await cache.lookup(HOST, "ready");
  const rows = (table: string) => fixture.snapshot(DB, table);
  const state = (): State => rows("meta").find(row => row.key === "state")!.value as State;
  const keys = () => rows("blobs").map(row => row.key).sort();
  const metadata = () => rows("meta").filter(row => Array.isArray(row.key));
  const seed = (entries: Array<{ host?: string; id: string; bytes?: number; usedAt?: number }>): void => {
    let total = 0, tick = state().tick;
    fixture.seed(DB, "blobs", entries.map(entry => {
      // Large-budget cases seed logical byte accounting, never read the tiny
      // placeholder payload. Actual hits always use matching ciphertext bytes.
      const bytes = entry.bytes ?? 1; total += bytes; tick = Math.max(tick, entry.usedAt ?? 1);
      return { key: [entry.host ?? HOST, entry.id], value: sealed(Math.min(bytes, 5)) };
    }));
    fixture.seed(DB, "meta", entries.map(entry => ({
      key: [entry.host ?? HOST, entry.id],
      value: { hostId: entry.host ?? HOST, blobId: entry.id, bytes: entry.bytes ?? 1, usedAt: entry.usedAt ?? 1 },
    })));
    fixture.seed(DB, "meta", [{ key: "state", value: { ...state(), count: entries.length, bytes: total, tick } }]);
  };
  return { fixture, store, cache, mount, host, rows, state, keys, metadata, seed, warnings };
}
async function put(cache: AttachmentDiskCache, id: string, size = 5, host = HOST): Promise<void> {
  const slot = await cache.lookup(host, id); assert.ok(slot, "paired host gets a write slot");
  await slot.put(sealed(size));
}
function request<T>(req: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => { req.onsuccess = () => resolve(req.result); req.onerror = () => reject(req.error); });
}
function complete(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => { tx.oncomplete = () => resolve(); tx.onabort = () => reject(tx.error); });
}
async function open(factory: IDBFactory, name: string, upgrade?: (db: IDBDatabase) => void): Promise<IDBDatabase> {
  const req = factory.open(name, 1);
  req.onupgradeneeded = () => upgrade?.(req.result);
  return request(req);
}
async function cursorKeys(req: IDBRequest<IDBCursorWithValue | null>): Promise<IDBValidKey[]> {
  return new Promise((resolve, reject) => {
    const keys: IDBValidKey[] = [];
    req.onerror = () => reject(req.error);
    req.onsuccess = () => { const c = req.result; if (!c) resolve(keys); else { keys.push(c.primaryKey); c.continue(); } };
  });
}

test("fixture isolates factories and database names, preserves inline and out-of-line keys and cloning", async () => {
  const f = indexedDBFixture();
  const schema = (db: IDBDatabase): void => {
    db.createObjectStore("inline", { keyPath: ["host", "id"] });
    db.createObjectStore("scalar", { keyPath: "id" });
    db.createObjectStore("out");
  };
  const a = await open(f.factory, "a", schema), b = await open(f.factory, "b", schema);
  const isolated = await open(indexedDBFixture().factory, "a", schema);
  const tx = a.transaction(["inline", "scalar", "out"], "readwrite"), done = complete(tx);
  const value = { host: "h", id: "a", bytes: sealed(1) };
  tx.objectStore("inline").put(value); tx.objectStore("scalar").put({ id: "scalar" });
  tx.objectStore("out").put(value, ["h", "a"]); tx.objectStore("out").put("state", "state");
  new Uint8Array(value.bytes)[0] = 0;
  await done;
  const read = a.transaction("out"), readDone = complete(read);
  const req = read.objectStore("out").get(["h", "a"]);
  assert.equal(req.readyState, "pending");
  const result = await request(req);
  assert.equal(new Uint8Array(result.bytes)[0], 91);
  await readDone;
  for (const db of [b, isolated]) {
    const check = db.transaction("out"), end = complete(check);
    assert.equal(await request(check.objectStore("out").count()), 0); await end;
  }
  for (const db of [a, b, isolated]) db.close();
});

test("fixture orders cursor ties by primary key, ranges, index iteration, count and clear", async () => {
  const f = indexedDBFixture();
  const db = await open(f.factory, "cursor", db => {
    db.createObjectStore("rows").createIndex("used", "usedAt");
  });
  const write = db.transaction("rows", "readwrite"), end = complete(write);
  for (const [id, usedAt] of [["c", 2], ["b", 1], ["a", 1]] as const) write.objectStore("rows").put({ usedAt }, ["h", id]);
  write.objectStore("rows").put({ noIndex: true }, "state"); await end;
  const read = db.transaction("rows"), readEnd = complete(read), table = read.objectStore("rows");
  const indexed = cursorKeys(table.index("used").openCursor(f.keyRange.bound(1, 2, false, true)));
  const reverse = cursorKeys(table.openCursor(f.keyRange.lowerBound(["h", "b"]), "prev"));
  const count = request(table.count(f.keyRange.only(["h", "b"])));
  assert.deepEqual(await indexed, [["h", "a"], ["h", "b"]]);
  assert.deepEqual(await reverse, [["h", "c"], ["h", "b"]]); assert.equal(await count, 1); await readEnd;
  const clear = db.transaction("rows", "readwrite"), clearEnd = complete(clear);
  clear.objectStore("rows").clear(); await clearEnd;
  const empty = db.transaction("rows"), emptyEnd = complete(empty);
  assert.equal(await request(empty.objectStore("rows").count()), 0); await emptyEnd; db.close();
});

test("fixture serializes multi-store transactions across connections and rolls back request errors and aborts", async () => {
  const f = indexedDBFixture();
  const a = await open(f.factory, "atomic", db => { db.createObjectStore("a"); db.createObjectStore("b"); });
  const b = await open(f.factory, "atomic");
  const first = a.transaction(["a", "b"], "readwrite"), firstEnd = complete(first);
  first.objectStore("a").put(1, "value"); first.objectStore("b").put(1, "value");
  const next = b.transaction(["a", "b"], "readwrite"), nextEnd = complete(next);
  const seen = request(next.objectStore("a").get("value"));
  next.objectStore("b").put(2, "value");
  await firstEnd; assert.equal(await seen, 1); await nextEnd;
  f.failNextRequest("put", "b", new DOMException("private detail", "QuotaExceededError"));
  const failed = a.transaction(["a", "b"], "readwrite"), failedEnd = complete(failed);
  failed.objectStore("a").put(3, "value");
  const bad = failed.objectStore("b").put(3, "value");
  let errorName = "";
  bad.onerror = () => { errorName = bad.error!.name; };
  await assert.rejects(failedEnd, { name: "QuotaExceededError" }); assert.equal(errorName, "QuotaExceededError");
  const aborted = a.transaction(["a", "b"], "readwrite"), abortedEnd = complete(aborted);
  aborted.objectStore("a").clear(); aborted.abort(); await assert.rejects(abortedEnd, { name: "AbortError" });
  const read = b.transaction(["a", "b"]), readEnd = complete(read);
  const left = request(read.objectStore("a").get("value")), right = request(read.objectStore("b").get("value"));
  assert.equal(await left, 1); assert.equal(await right, 2); await readEnd; a.close(); b.close();
});

test("real cache persists only exact metadata and sealed ciphertext, touches hits and survives reopen without TTL", async t => {
  const h = await setup(t); t.mock.method(Date, "now", () => 123);
  const input = sealed(), slot = await h.cache.lookup(HOST, "private-blob");
  assert.ok(slot); assert.equal(slot.sealed, undefined); await slot.put(input);
  new Uint8Array(input)[0] = 0;
  assert.deepEqual(h.rows("blobs"), [{ key: [HOST, "private-blob"], value: sealed() }]);
  assert.deepEqual(h.metadata(), [{ key: [HOST, "private-blob"],
    value: { hostId: HOST, blobId: "private-blob", bytes: 5, usedAt: 1 } }]);
  assert.deepEqual(Object.keys(h.state()).sort(), ["bytes", "count", "epoch", "tick"]);
  assert.deepEqual({ ...h.state(), epoch: "*" }, { epoch: "*", bytes: 5, count: 1, tick: 1 });
  const hit = await h.cache.lookup(HOST, "private-blob"); assert.deepEqual(hit?.sealed, sealed());
  assert.equal(h.state().tick, 2);
  h.cache.close(); t.mock.method(Date, "now", () => 400 * 86400_000);
  const reopened = h.mount(); assert.deepEqual((await reopened.lookup(HOST, "private-blob"))?.sealed, sealed());
  assert.equal(h.state().tick, 3); assert.deepEqual(h.warnings, []);
});

test("same-millisecond LRU retains a,c after a hit and zero-quota reopen removes both", async t => {
  const h = await setup(t, 50); t.mock.method(Date, "now", () => 77);
  await put(h.cache, "a"); await put(h.cache, "b");
  assert.deepEqual((await h.cache.lookup(HOST, "a"))?.sealed, sealed());
  await put(h.cache, "c");
  assert.deepEqual(h.keys(), [[HOST, "a"], [HOST, "c"]]);
  assert.equal(h.state().bytes, 10); h.cache.close();
  const zero = h.mount(storageFor(0)); await zero.lookup(HOST, "ready");
  assert.deepEqual(h.keys(), []); assert.equal(h.state().count, 0); assert.equal(h.state().bytes, 0);
});

test("indexed ties use primary-key ordering, replacements count delta bytes and reject oversized writes", async t => {
  const h = await setup(t, 50);
  h.seed([{ id: "b", bytes: 5 }, { id: "a", bytes: 5 }]);
  await put(h.cache, "c"); assert.deepEqual(h.keys(), [[HOST, "b"], [HOST, "c"]]);
  await put(h.cache, "b", 2); assert.equal(h.state().bytes, 7); assert.equal(h.state().count, 2);
  await put(h.cache, "b", 9); assert.deepEqual(h.keys(), [[HOST, "b"]]);
  assert.equal(h.state().bytes, 9); assert.equal(h.state().count, 1);
  await put(h.cache, "b", 11); await put(h.cache, "empty", 0);
  assert.equal(h.state().bytes, 9); assert.deepEqual((await h.cache.lookup(HOST, "b"))?.sealed, sealed(9));
});

test("1,000-entry cap includes replacements, chooses LRU, and preserves byte accounting", async t => {
  const h = await setup(t);
  h.seed(Array.from({ length: 1000 }, (_, i) => ({ id: String(i).padStart(4, "0"), usedAt: i + 1 })));
  const reopened = h.mount(); await reopened.lookup(HOST, "ready");
  await put(reopened, "0000", 2); assert.equal(h.state().count, 1000); assert.equal(h.state().bytes, 1001);
  await put(reopened, "new", 3);
  assert.equal(h.state().count, 1000); assert.equal(h.state().bytes, 1003);
  assert.equal(h.keys().some(key => Array.isArray(key) && key[1] === "0001"), false);
  assert.deepEqual((await reopened.lookup(HOST, "0000"))?.sealed, sealed(2));
});

for (const [label, quota, limit] of [
  ["20 percent rounded down", 54, 10],
  ["256 MiB ceiling", 2 * 1024 * MiB, 256 * MiB],
  ["missing quota fallback", undefined, 64 * MiB],
  ["nonfinite quota fallback", Infinity, 64 * MiB],
  ["negative quota fallback", -1, 64 * MiB],
  ["estimate rejection fallback", "reject", 64 * MiB],
] as const) {
  test("budget: " + label, async t => {
    const h = await setup(t); h.cache.close();
    const cache = h.mount({
      estimate: async () => { if (quota === "reject") throw new Error("private filename"); return { quota }; },
      persist: async () => true,
    });
    await cache.lookup(HOST, "ready"); h.seed([{ id: "old", bytes: limit }]);
    await put(cache, "new", 1);
    assert.deepEqual(h.keys(), [[HOST, "new"]]); assert.equal(h.state().bytes, 1); assert.equal(h.state().count, 1);
  });
}

test("persist is once per mount, advisory false, throwing, rejected and pending never block cache use", async t => {
  const h = await setup(t);
  for (const behavior of ["false", "throw", "reject", "pending"] as const) {
    let calls = 0;
    const cache = h.mount({
      estimate: async () => ({ quota: 1000 }),
      persist() {
        calls++;
        if (behavior === "throw") throw new Error("private filename");
        if (behavior === "reject") return Promise.reject(new Error("private filename"));
        if (behavior === "pending") return new Promise<boolean>(() => {});
        return Promise.resolve(false);
      },
    });
    await put(cache, behavior); await cache.lookup(HOST, behavior); await cache.lookup(HOST, "missing");
    assert.equal(calls, 1); cache.close();
  }
  assert.equal(h.warnings.length, 2);
  assert.ok(h.warnings.every(args => args.length === 1 && args[0] === "Attachment disk cache: persistence"));
});

test("quota errors fail open, roll back both stores, redact details and warn once per kind per mount", async t => {
  const h = await setup(t); await put(h.cache, "keep");
  for (let i = 0; i < 2; i++) {
    const slot = await h.cache.lookup(HOST, "private-blob"); assert.ok(slot);
    h.fixture.failNextRequest("put", "meta", new DOMException("private-host/private-blob/private-file-name.png", "QuotaExceededError"));
    await slot.put(sealed());
  }
  assert.deepEqual(h.keys(), [[HOST, "keep"]]); assert.equal(h.state().bytes, 5); assert.equal(h.state().count, 1);
  assert.deepEqual(h.warnings, [["Attachment disk cache: quota"]]);
  assert.deepEqual((await h.cache.lookup(HOST, "keep"))?.sealed, sealed());
  const slot = await h.cache.lookup(HOST, "storage-failure"); assert.ok(slot);
  h.fixture.failNextPut("blobs"); await slot.put(sealed()); h.fixture.failNextPut("blobs"); await slot.put(sealed());
  assert.deepEqual(h.warnings, [["Attachment disk cache: quota"], ["Attachment disk cache: storage"]]);
});

for (const corruption of ["state", "missing-state", "metadata", "orphan", "payload", "size", "counter", "tick"] as const) {
  test("self-heals malformed " + corruption + " with one redacted warning", async t => {
    const h = await setup(t); await put(h.cache, "private-blob");
    const key = [HOST, "private-blob"];
    if (corruption === "state") h.fixture.seed(DB, "meta", [{ key: "state", value: { ...h.state(), bytes: -1 } }]);
    if (corruption === "missing-state") {
      const db = await open(h.fixture.factory, DB), tx = db.transaction("meta", "readwrite"), end = complete(tx);
      tx.objectStore("meta").delete("state"); await end; db.close();
    }
    if (corruption === "metadata") h.fixture.seed(DB, "meta", [{ key, value: { hostId: HOST, blobId: "wrong", usedAt: 1, bytes: 5 } }]);
    if (corruption === "orphan") h.fixture.seed(DB, "blobs", [{ key: [HOST, "orphan"], value: sealed() }]);
    if (corruption === "payload") h.fixture.seed(DB, "blobs", [{ key, value: { plaintext: "never a payload" } }]);
    if (corruption === "size") h.fixture.seed(DB, "blobs", [{ key, value: sealed(2) }]);
    if (corruption === "counter") h.fixture.seed(DB, "meta", [{ key: "state", value: { ...h.state(), count: 0 } }]);
    if (corruption === "tick") h.fixture.seed(DB, "meta", [{ key: "state", value: { ...h.state(), tick: 0 } }]);
    h.cache.close(); const cache = h.mount();
    assert.equal((await cache.lookup(HOST, "private-blob"))?.sealed, undefined);
    assert.deepEqual(h.keys(), []); assert.equal(h.state().count, 0); assert.equal(h.state().bytes, 0);
    await put(cache, "fresh"); assert.deepEqual((await cache.lookup(HOST, "fresh"))?.sealed, sealed());
    assert.deepEqual(h.warnings, [["Attachment disk cache: corrupt"]]);
  });
}

test("viewer-reported corruption discards ciphertext and shares the once-per-kind warning", async t => {
  const h = await setup(t);
  for (let i = 0; i < 2; i++) {
    await put(h.cache, "private-blob");
    const slot = await h.cache.lookup(HOST, "private-blob"); assert.ok(slot?.sealed);
    await slot.corrupt(); assert.equal((await h.cache.lookup(HOST, "private-blob"))?.sealed, undefined);
    assert.deepEqual(h.warnings, [["Attachment disk cache: corrupt"]]);
  }
  h.fixture.seed(DB, "meta", [{ key: "state", value: null }]);
  await h.cache.lookup(HOST, "malformed");
  assert.deepEqual(h.warnings, [["Attachment disk cache: corrupt"]]);
});

test("blocked and failed open resolve misses with redacted single warnings, late success cannot resurrect", async t => {
  const h = await setup(t);
  for (const error of ["blocked", new DOMException("private-host/private-blob", "SecurityError")] as const) {
    h.fixture.failNextOpen(error); const cache = h.mount();
    assert.equal(await cache.lookup(HOST, "a"), undefined); assert.equal(await cache.lookup(HOST, "b"), undefined);
    await cache.purgeHost(HOST); await cache.clearAll(); cache.close();
  }
  assert.deepEqual(h.warnings, [["Attachment disk cache: blocked"], ["Attachment disk cache: open"]]);
});

test("open sweep removes absent, unpaired and local hosts while retaining paired ciphertext", async t => {
  const h = await setup(t);
  await put(h.cache, "same"); await put(h.cache, "same", 5, OTHER);
  h.seed([{ host: "absent", id: "a" }, { host: "local", id: "a" }]);
  // seed() supplies totals for its batch; include both real rows in accounting.
  h.fixture.seed(DB, "meta", [{ key: "state", value: { ...h.state(), count: 4, bytes: 12 } }]);
  await h.host(OTHER, "unpaired"); await h.host("local", "local"); h.cache.close();
  const cache = h.mount();
  assert.deepEqual((await cache.lookup(HOST, "same"))?.sealed, sealed());
  assert.deepEqual(h.keys(), [[HOST, "same"]]); assert.equal(h.state().count, 1); assert.equal(h.state().bytes, 5);
  assert.equal(await cache.lookup(OTHER, "same"), undefined);
  assert.equal(await cache.lookup("absent", "a"), undefined); assert.equal(await cache.lookup("local", "a"), undefined);
});

test("failed purge rolls back, warns once and next mount retries host invalidation", async t => {
  const h = await setup(t); await put(h.cache, "private-blob");
  await h.host(HOST, "unpaired");
  for (let i = 0; i < 2; i++) {
    h.fixture.failNextRequest("delete", "blobs", new Error("private-host/private-blob/private-file-name.png"));
    await h.cache.purgeHost(HOST);
  }
  assert.deepEqual(h.keys(), [[HOST, "private-blob"]]); assert.deepEqual(h.warnings, [["Attachment disk cache: purge"]]);
  h.cache.close(); const cache = h.mount(); await cache.lookup(OTHER, "ready");
  assert.deepEqual(h.keys(), []); assert.equal(h.state().bytes, 0);
});

for (const kind of ["purge", "clearAll"] as const) {
  test(kind + " fences preexisting slots, permits fresh slots and isolates identical blob IDs by host", async t => {
    const h = await setup(t); await put(h.cache, "same"); await put(h.cache, "same", 5, OTHER);
    const old = await h.cache.lookup(HOST, "same"), other = await h.cache.lookup(OTHER, "same");
    assert.ok(old && other);
    const pending = kind === "purge" ? h.cache.purgeHost(HOST) : h.cache.clearAll();
    await old.put(sealed()); await old.corrupt();
    await pending;
    assert.equal((await h.cache.lookup(HOST, "same"))?.sealed, undefined);
    if (kind === "purge") assert.deepEqual((await h.cache.lookup(OTHER, "same"))?.sealed, sealed());
    else assert.equal((await h.cache.lookup(OTHER, "same"))?.sealed, undefined);
    await put(h.cache, "same", 2); assert.deepEqual((await h.cache.lookup(HOST, "same"))?.sealed, sealed(2));
    assert.deepEqual(h.warnings, []);
  });

  test(kind + " aborts a put already inside its multi-store transaction", async t => {
    const h = await setup(t), slot = await h.cache.lookup(HOST, "pending"); assert.ok(slot);
    let purge: Promise<void> | undefined;
    h.fixture.onNextRequest("put", "blobs", () => { purge = kind === "purge" ? h.cache.purgeHost(HOST) : h.cache.clearAll(); });
    await slot.put(sealed()); assert.ok(purge); await purge;
    assert.deepEqual(h.keys(), []); assert.equal(h.state().bytes, 0); assert.deepEqual(h.warnings, []);
    await put(h.cache, "fresh"); assert.deepEqual((await h.cache.lookup(HOST, "fresh"))?.sealed, sealed());
  });
}

test("lookup interrupted by purge yields no slot, revoke/re-pair never revives old slots", async t => {
  const h = await setup(t);
  let purge: Promise<void> | undefined;
  h.fixture.onNextGet(() => { purge = h.cache.purgeHost(HOST); });
  assert.equal(await h.cache.lookup(HOST, "interrupted"), undefined); assert.ok(purge); await purge;
  const old = await h.cache.lookup(HOST, "old"); assert.ok(old);
  await h.host(HOST, "unpaired"); await old.put(sealed()); assert.deepEqual(h.keys(), []);
  await h.cache.purgeHost(HOST); await h.host();
  await old.put(sealed()); assert.deepEqual(h.keys(), []);
  await put(h.cache, "fresh"); assert.deepEqual(h.keys(), [[HOST, "fresh"]]);
});

test("put suspended in its paired-host check is fenced through purge and re-pair", async t => {
  const h = await setup(t), slot = await h.cache.lookup(HOST, "pending"); assert.ok(slot);
  const entered = deferred<void>();
  const gate = deferred<Awaited<ReturnType<MemoryStore["getHost"]>>>();
  const oldHost = await h.store.getHost(HOST), original = h.store.getHost.bind(h.store);
  let first = true;
  const mocked = t.mock.method(h.store, "getHost", (id: string) => {
    if (first && id === HOST) { first = false; entered.resolve(); return gate.promise; }
    return original(id);
  });
  const pending = slot.put(sealed()); await entered.promise;
  await h.host(HOST, "unpaired"); await h.cache.purgeHost(HOST); await h.host();
  gate.resolve(oldHost); await pending; mocked.mock.restore();
  assert.deepEqual(h.keys(), []);
  await put(h.cache, "fresh"); assert.deepEqual(h.keys(), [[HOST, "fresh"]]);
});

test("separate connections serialize puts and persistent epochs fence slots across purge and clearAll", async t => {
  const h = await setup(t, 50), second = h.mount();
  const a = await h.cache.lookup(HOST, "a"), b = await second.lookup(HOST, "b"); assert.ok(a && b);
  await Promise.all([a.put(sealed()), b.put(sealed())]);
  assert.equal(h.state().bytes, 10); assert.equal(h.state().count, 2);
  const old = await h.cache.lookup(HOST, "a"); assert.ok(old);
  await second.purgeHost(HOST); await old.put(sealed()); assert.deepEqual(h.keys(), []);
  await put(h.cache, "new"); const beforeClear = await h.cache.lookup(HOST, "new"); assert.ok(beforeClear);
  await second.clearAll(); await beforeClear.put(sealed()); assert.deepEqual(h.keys(), []);
  await put(second, "after"); assert.deepEqual((await h.cache.lookup(HOST, "after"))?.sealed, sealed());
});

for (const phase of ["ready", "opening", "estimate"] as const) {
  test("immediate purgeHost then close finishes deletion through a second connection: " + phase, async t => {
    const h = await setup(t); await put(h.cache, "stored"); h.cache.close();
    const second = h.mount(); await second.lookup(HOST, "ready");
    let release: (() => void) | undefined;
    const estimate = new Promise<StorageEstimate>(resolve => { release = () => resolve({ quota: 500_000 }); });
    const cache = h.mount(phase === "estimate" ?
      { estimate: () => estimate, persist: async () => false } : storageFor(500_000));
    if (phase === "ready") await cache.lookup(HOST, "ready");
    const slot = phase === "ready" ? await cache.lookup(HOST, "stored") : undefined;
    const purge = cache.purgeHost(HOST); cache.close(); release?.(); await purge;
    assert.equal((await second.lookup(HOST, "stored"))?.sealed, undefined);
    assert.deepEqual(h.keys(), []); assert.equal(await cache.lookup(HOST, "new"), undefined);
    await slot?.put(sealed()); assert.deepEqual(h.keys(), []);
    const fresh = h.mount(); await put(fresh, "new"); assert.deepEqual((await fresh.lookup(HOST, "new"))?.sealed, sealed());
  });
}

test("close during pending purge reports failed maintenance and a later mount sweeps it", async t => {
  const h = await setup(t); await put(h.cache, "stored"); await h.host(HOST, "unpaired");
  h.fixture.failNextRequest("delete", "blobs", new Error("private-file-name.png"));
  const purge = h.cache.purgeHost(HOST); h.cache.close(); await purge;
  assert.deepEqual(h.warnings, [["Attachment disk cache: purge"]]); assert.deepEqual(h.keys(), [[HOST, "stored"]]);
  const next = h.mount(); await next.lookup(OTHER, "ready"); assert.deepEqual(h.keys(), []);
});

for (const freshDatabase of [false, true]) {
  for (const kind of ["purgeHost", "clearAll"] as const) {
    test(kind + " then close after issuing open request completes " + (freshDatabase ? "schema upgrade" : "existing DB cleanup"), async t => {
      const h = await setup(t); await put(h.cache, "stored"); h.cache.close();
      const fixture = freshDatabase ? indexedDBFixture() : h.fixture;
      let cache: AttachmentDiskCache, pending: Promise<void> | undefined;
      const entered = deferred<void>();
      fixture.onNextOpen(() => {
        pending = kind === "purgeHost" ? cache.purgeHost(HOST) : cache.clearAll();
        cache.close(); entered.resolve();
      });
      cache = createAttachmentDiskCache(h.store, { indexedDB: fixture.factory, storage: storageFor(500_000) });
      t.after(() => cache.close()); await entered.promise; assert.ok(pending); await pending;
      const retired = fixture.connections.at(-1)!;
      assert.throws(() => retired.transaction("meta"), { name: "InvalidStateError" });
      const second = createAttachmentDiskCache(h.store, { indexedDB: fixture.factory, storage: storageFor(500_000) });
      t.after(() => second.close());
      assert.equal((await second.lookup(HOST, "stored"))?.sealed, undefined);
      assert.deepEqual(fixture.snapshot(DB, "blobs"), []);
      await put(second, "new"); assert.deepEqual((await second.lookup(HOST, "new"))?.sealed, sealed());
      assert.deepEqual(h.warnings, []);
    });
  }
}

for (const event of ["onclose", "onversionchange"] as const) {
  test("database " + event + " fences outstanding slots and disables connection use", async t => {
    const h = await setup(t), slot = await h.cache.lookup(HOST, "old"); assert.ok(slot);
    const db = h.fixture.connections.find(db => db.name === DB)!;
    const handler = db[event]; assert.ok(handler);
    handler.call(db, new Event(event.slice(2)) as IDBVersionChangeEvent);
    await slot.put(sealed()); assert.equal(await h.cache.lookup(HOST, "new"), undefined);
    assert.deepEqual(h.keys(), []);
  });
}
