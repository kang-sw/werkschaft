import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { bootstrapDesktopRemoteChat, bootstrapMobileRemoteChat } from "../remote-chat.ts";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { RemoteChatBroker } from "./broker.ts";
import { MemoryStore, IndexedDBStore } from "./storage.ts";
import type { RemoteChatStore } from "./storage.ts";
import { createAttachmentMount } from "./ui-attachments-mount.ts";
import { createAttachmentDiskCache } from "./attachments-idb-cache.ts";
import type { AttachmentDiskCache } from "./attachments-disk.ts";
import { revokeStoredHost } from "./host-invalidation.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { host, blob } from "./attachments-fixture.test.ts";
import { accountFixture } from "./account-service-fixture.test.ts";
import { sign } from "./account-records.ts";
import { generateX25519KeyPair, encodeBase64URL } from "./crypto.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { MockAdapter } from "./broker-fixture.test.ts";
import { documentFixture, find, labeled, drain } from "./ui-fixture.test.ts";
import { deferred, mounted, localServe } from "./overlay-invalidation-fixture.test.ts";
import { createServe } from "./ui-serve.ts";

const DB = "ws-remote-blob-cache";
function diskSpy() {
  const purges: string[] = []; let closes = 0;
  const disk: AttachmentDiskCache = { lookup: async () => undefined, clearAll: async () => {},
    purgeHost: async id => { purges.push(id); }, close: () => { closes++; } };
  return { disk, purges, get closes() { return closes; } };
}
function withoutEvents(store: RemoteChatStore): RemoteChatStore {
  return new Proxy(store, { get(target, key) {
    if (key === "subscribeHostInvalidation") return undefined;
    const value = Reflect.get(target, key);
    return typeof value === "function" ? value.bind(target) : value;
  } });
}
async function hooked(t: TestContext, store: RemoteChatStore) {
  const broker = new RemoteChatBroker({ store }); await broker.ready;
  const spy = diskSpy(), mount = createAttachmentMount(broker, spy.disk);
  t.after(() => { mount.destroy(); broker.close(); store.close(); });
  return { broker, mount, ...spy };
}

for (const kind of ["memory", "indexed"] as const) {
  test(`${kind} committed host mutations invalidate exactly once and failed CAS/writes never publish`, async t => {
    const idb = indexedDBFixture();
    const store = kind === "memory" ? new MemoryStore() : new IndexedDBStore("host-events", idb.factory);
    await store.putHost(host()); const f = await hooked(t, store);
    const seen: string[] = []; const stop = store.subscribeHostInvalidation!(id => seen.push(id));
    t.after(stop);
    await store.putHost(host({ last_seq: 2 }));
    await store.putHost(host({ host_id: "local", is_local: true, status: "local" }));
    assert.deepEqual(f.purges, []);
    assert.equal(await store.putHostProgress(host({ status: "revoked" }), host({ slot_token: "stale" })), false);
    assert.equal(await store.putHostProgress(host({ status: "revoked" }), host(), () => false), false);
    assert.deepEqual(seen, []); assert.deepEqual(f.purges, []);
    if (kind === "indexed") {
      idb.failNextPut("hosts");
      await assert.rejects(store.putHost(host({ status: "revoked" })), /Injected/);
      assert.deepEqual(seen, []);
    }
    assert.equal(await store.putHostProgress(host({ status: "revoked" }), host()), true);
    await f.mount.settled();
    assert.deepEqual(seen, ["host_one"]); assert.deepEqual(f.purges, ["host_one"]);
    await store.putHost(host()); await store.putHost(host({ status: "unpaired" }));
    await store.deleteHost("host_one"); await f.mount.settled();
    assert.deepEqual(seen, ["host_one", "host_one", "host_one"]);
    assert.deepEqual(f.purges, seen);
    stop(); f.mount.destroy(); f.broker.close();
    await store.putHost(host({ status: "revoked" }));
    assert.deepEqual(f.purges, seen, "destroy and broker.close remove both subscriptions");
  });
}

test("broker receiver fallback invalidates an injected store, but rejects stale adapter generations", async t => {
  const raw = new MemoryStore(); await raw.putHost(host());
  const f = await hooked(t, withoutEvents(raw));
  const old = new MockAdapter("host_one", false), current = new MockAdapter("host_one", false);
  await f.broker.addAdapter(old); await f.broker.addAdapter(current);
  await f.broker.receive("host_one", { type: "revoked" }, old);
  assert.deepEqual(f.purges, []); assert.equal((await raw.getHost("host_one"))!.status, "paired");
  await current.emit({ type: "revoked" }); await f.mount.settled();
  assert.deepEqual(f.purges, ["host_one"]); assert.equal((await raw.getHost("host_one"))!.status, "revoked");
});

for (const injected of [false, true]) {
  test(`relay 4001 already-persisted revoke flows once through broker/mount (injected=${injected})`, async t => {
    const raw = new MemoryStore(), store = injected ? withoutEvents(raw) : raw;
    const keys = generateX25519KeyPair(new Uint8Array(32).fill(7));
    const record = host({ device_private_key: encodeBase64URL(keys.privateKey), host_public_key: encodeBase64URL(keys.publicKey) });
    await store.putHost(record); const f = await hooked(t, store), ws = sockets(), timers = new FakeTimers();
    let writes = 0;
    const adapter = new RemoteRelayHostAdapter(record, { socketFactory: ws.factory, timers,
      persistHost: (next, expected, active) => { writes++; return store.putHostProgress(next, expected, active); } });
    await f.broker.addAdapter(adapter);
    const revoked = deferred(); adapter.subscribe(event => { if (event.type === "revoked") revoked.resolve(); });
    adapter.connect(); ws.all[0]!.serverClose(4001); await revoked.promise; await f.broker.idle(); await f.mount.settled();
    assert.equal(writes, 1); assert.deepEqual(f.purges, ["host_one"]);
    assert.equal((await store.getHost("host_one"))!.status, "revoked");
    assert.equal(timers.pending.size, 0);
  });
}

test("failed relay persistence CAS and a generation retired during persistence never purge", async t => {
  for (const stale of [false, true]) {
    const store = new MemoryStore(), keys = generateX25519KeyPair();
    const record = host({ device_private_key: encodeBase64URL(keys.privateKey), host_public_key: encodeBase64URL(keys.publicKey) });
    await store.putHost(record); const f = await hooked(t, store), ws = sockets(), timers = new FakeTimers();
    const entered = deferred(), release = deferred(), finished = deferred(); let applied: boolean | undefined;
    const adapter = new RemoteRelayHostAdapter(record, { socketFactory: ws.factory, timers,
      persistHost: async (next, expected, active) => {
        entered.resolve(); await release.promise;
        applied = stale ? await store.putHostProgress(next, expected, active) : false;
        finished.resolve(); return applied;
      } });
    await f.broker.addAdapter(adapter); adapter.connect(); ws.all[0]!.serverClose(4001);
    await entered.promise;
    if (stale) adapter.disconnect();
    release.resolve(); await finished.promise; await f.broker.idle(); await f.mount.settled();
    assert.equal(applied, false); assert.deepEqual(f.purges, []);
    assert.equal((await store.getHost("host_one"))!.status, "paired");
  }
});

for (const changedCredential of [false, true]) {
  test(`CAS-false durable revoke reread accepts only unchanged credentials (changed=${changedCredential})`, async t => {
    const raw = new MemoryStore(), store = withoutEvents(raw), record = host();
    await raw.putHost(record); const f = await hooked(t, store);
    t.mock.method(raw, "putHostProgress", async () => {
      await raw.putHost({ ...record, status: "revoked", slot_token: changedCredential ? "replacement" : record.slot_token });
      return false;
    });
    const adapter = new MockAdapter("host_one", false); await f.broker.addAdapter(adapter);
    await adapter.emit({ type: "revoked" }); await f.mount.settled();
    assert.deepEqual(f.purges, changedCredential ? [] : ["host_one"]);
    assert.equal((await raw.getHost("host_one"))!.slot_token, changedCredential ? "replacement" : record.slot_token);
    const durable = await revokeStoredHost(store, record, "later");
    assert.equal(durable?.status, changedCredential ? undefined : "revoked");
  });
}

for (const injected of [false, true]) {
  test(`verified account roster revoke reaches real broker invalidation (injected=${injected})`, async t => {
    const account = await accountFixture(); await account.service.acceptPairing(account.candidate);
    account.setGrants([await account.grant()]); await account.service.sync();
    const store = injected ? withoutEvents(account.hosts) : account.hosts;
    const broker = new RemoteChatBroker({ store, accountStore: account.accounts, accountFetch: account.fetch });
    await broker.ready;
    const spy = diskSpy(), mount = createAttachmentMount(broker, spy.disk);
    t.after(() => { mount.destroy(); broker.close(); });
    await account.roster.append(await sign(account.rootSeed, { v: 1, type: "revoke", account_id: account.account_id,
      subject_ed25519_pub: account.hostEd, mode: "retire", since_log_seq: 0, since_hash: "0".repeat(64), issuer: "root:" + account.root }));
    await broker.accounts.sync(); await mount.settled();
    assert.deepEqual(spy.purges, ["host-one"]);
    assert.equal(broker.listHosts().find(h => h.host_id === "host-one")!.status, "revoked");
  });
}

test("healthy socket disconnect, adapter reset/replacement and broker.close retain disk cache", async t => {
  const store = new MemoryStore(), keys = generateX25519KeyPair();
  const record = host({ device_private_key: encodeBase64URL(keys.privateKey), host_public_key: encodeBase64URL(keys.publicKey) });
  await store.putHost(record); const f = await hooked(t, store), ws = sockets(), timers = new FakeTimers();
  const adapter = new RemoteRelayHostAdapter(record, { socketFactory: ws.factory, timers });
  await f.broker.addAdapter(adapter); adapter.connect(); adapter.disconnect();
  await f.broker.idle(); await f.broker.addAdapter(new MockAdapter("host_one", false));
  f.broker.close(); await f.mount.settled();
  assert.deepEqual(f.purges, []); assert.equal((await store.getHost("host_one"))!.status, "paired");
  await store.putHost(host({ status: "revoked" })); await f.mount.settled();
  assert.deepEqual(f.purges, [], "closed broker no longer observes store invalidation");
});

test("real disk + mounted viewer revoke purges sealed rows and released URLs, then re-pair refetches", async t => {
  const idb = indexedDBFixture(), store = new MemoryStore(); await store.putHost(host());
  const broker = new RemoteChatBroker({ store }); await broker.ready;
  const f = await blob(); let fetches = 0;
  const revoked: string[] = []; t.mock.method(URL, "revokeObjectURL", (url: string) => revoked.push(url));
  const disk = createAttachmentDiskCache(store, { indexedDB: idb.factory });
  const mount = createAttachmentMount(broker, disk, async () => { fetches++; return new Response(new Uint8Array(f.sealed)); });
  t.after(() => { mount.destroy(); broker.close(); });
  const source = { host_id: "host_one" };
  const first = mount.viewer.resolve(f.descriptor, source); const state = await first.ready;
  assert.equal(state.type, "file"); first.release();
  assert.deepEqual(idb.snapshot(DB, "blobs")[0]!.value, new Uint8Array(f.sealed).buffer);
  mount.viewer.purgeHostMemory("host_one");
  const cached = mount.viewer.resolve(f.descriptor, source); assert.equal((await cached.ready).type, "file"); cached.release();
  assert.equal(fetches, 1);
  await store.deleteHost("host_one"); await mount.settled();
  assert.deepEqual(idb.snapshot(DB, "blobs"), []); assert.equal(revoked.length, 2);
  await store.putHost(host());
  const fresh = mount.viewer.resolve(f.descriptor, source); assert.equal((await fresh.ready).type, "file"); fresh.release();
  assert.equal(fetches, 2);
  assert.deepEqual(idb.snapshot(DB, "blobs")[0]!.value, new Uint8Array(f.sealed).buffer);
});

for (const operation of ["disconnectRemote", "teardownCFWorker"] as const) {
  test(`Serve ${operation} invalidates after success even after destroy, but failure never purges`, async t => {
    const dom = documentFixture(), root = dom.raw.createElement("main"); dom.raw.body.append(root);
    const local = localServe(t), broker = new RemoteChatBroker({ store: new MemoryStore() }); await broker.ready;
    t.after(() => broker.close());
    const pending: Promise<unknown>[] = [], purges: string[] = [];
    const gate = deferred<typeof local.status>();
    let success = false;
    t.mock.method(local.adapter.api, operation, async () => {
      if (!success) throw new Error("not committed");
      return gate.promise;
    });
    const serve = createServe(root as unknown as HTMLElement, { broker, localAdapter: local.adapter }, s => s,
      task => { pending.push(task()); }, () => {}, id => purges.push(id));
    root.append(serve.element as unknown as typeof root, serve.sidebarElement as unknown as typeof root);
    t.after(() => serve.destroy()); await serve.refresh();
    const click = () => {
      if (operation === "disconnectRemote") labeled(root, "원격 연결 끊기 (Worker 유지)").click();
      else { labeled(root, "Cloudflare Worker 삭제").click(); labeled(find(root, ".rc-modal-card"), "Worker 삭제 확인").click(); }
    };
    click(); await Promise.all(pending.splice(0)); assert.deepEqual(purges, []);
    if (operation === "teardownCFWorker") labeled(find(root, ".rc-modal-card"), "닫기").click();
    success = true; click(); serve.destroy(); gate.resolve(local.status);
    await Promise.all(pending.splice(0)); assert.deepEqual(purges, ["desk"]);
  });
}

for (const operation of ["disconnectRemote", "teardownCFWorker"] as const) {
  test(`mounted shell Serve ${operation} wires purgeHostMemory without touching disk`, async t => {
    const local = localServe(t);
    const f = await mounted(t, "mobile", false, { localAdapter: local.adapter, capabilities: { serve: true } });
    // The shell owns its viewer; observe the public method at the integration boundary.
    const { AttachmentViewer } = await import("./attachments-viewer.ts");
    const memory = t.mock.method(AttachmentViewer.prototype, "purgeHostMemory", function() {});
    const disk = t.mock.method(AttachmentViewer.prototype, "purgeHost", async function() {});
    const committed = deferred();
    t.mock.method(local.adapter.api, operation, async () => { committed.resolve(); return local.status; });
    if (operation === "disconnectRemote") labeled(f.element, "원격 연결 끊기 (Worker 유지)").click();
    else { labeled(f.element, "Cloudflare Worker 삭제").click(); labeled(find(f.element, ".rc-modal-card"), "Worker 삭제 확인").click(); }
    await committed.promise; await drain(f.broker);
    assert.deepEqual(memory.mock.calls.map(call => call.arguments), [["desk"]]);
    assert.equal(disk.mock.callCount(), 0);
  });
}


for (const mode of ["mobile", "desktop"] as const) {
  test(`bootstrap ${mode} creates ciphertext cache only for mobile and closes its connection once`, async t => {
    const dom = documentFixture(), fixture = indexedDBFixture(), store = new MemoryStore();
    Object.assign(dom.raw.defaultView, { indexedDB: fixture.factory });
    const open = fixture.factory.open.bind(fixture.factory);
    const opened: string[] = [], closed = deferred(); let closes = 0;
    t.mock.method(fixture.factory, "open", (name: string, version?: number) => {
      opened.push(name); const req = open(name, version), close = req.result.close.bind(req.result);
      t.mock.method(req.result, "close", () => { closes++; close(); closed.resolve(); });
      return req;
    });
    const storeClose = t.mock.method(store, "close");
    const element = dom.raw.createElement("main"); dom.raw.body.append(element);
    const bootstrap = mode === "mobile" ? bootstrapMobileRemoteChat : bootstrapDesktopRemoteChat;
    const view = await bootstrap(element as unknown as HTMLElement, { store, capabilities: { localDaemon: false } });
    t.after(() => view.destroy()); await drain(view.broker);
    assert.deepEqual(opened, mode === "mobile" ? [DB] : []);
    view.destroy(); view.destroy();
    if (mode === "mobile") await closed.promise;
    assert.equal(closes, mode === "mobile" ? 1 : 0);
    assert.equal(storeClose.mock.callCount(), 0, "injected store stays owned by its caller");
    assert.equal(element.children.length, 0);
  });
}

test("owner-document indexedDB SecurityError is caught lazily and mobile viewing stays usable", async t => {
  const dom = documentFixture(), warnings: unknown[][] = [], store = new MemoryStore(); let reads = 0;
  Object.defineProperty(dom.raw.defaultView, "indexedDB", { get() { reads++; throw new DOMException("denied", "SecurityError"); } });
  t.mock.method(console, "warn", (...args: unknown[]) => warnings.push(args));
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  const view = await bootstrapMobileRemoteChat(element as unknown as HTMLElement, { store });
  t.after(() => view.destroy()); await drain(view.broker);
  assert.equal(reads, 1); assert.deepEqual(warnings, [["Attachment disk cache: open"]]);
  labeled(element, "PC 추가").click(); assert.ok(element.querySelector(".rc-modal-card"));
  view.destroy(); assert.equal(element.children.length, 0);
});

test("boot failure retires a late disk-open connection exactly once", async t => {
  const { gatedDiskOpen } = await import("./overlay-invalidation-fixture.test.ts");
  const dom = documentFixture(), fixture = indexedDBFixture(), store = new MemoryStore();
  const gate = gatedDiskOpen(t, fixture);
  Object.assign(dom.raw.defaultView, { indexedDB: fixture.factory });
  t.mock.method(store, "listContacts", async () => { throw new Error("boot fixture failure"); });
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  await assert.rejects(bootstrapMobileRemoteChat(element as unknown as HTMLElement, { store }), /boot fixture failure/);
  await gate.entered.promise; assert.equal(gate.closes, 0);
  gate.release.resolve(); await gate.delivered.promise;
  assert.equal(gate.closes, 1); assert.equal(element.children.length, 0);
});

test("early purge then boot failure keeps owned chat store open until late disk maintenance settles", async t => {
  const { gatedDiskOpen } = await import("./overlay-invalidation-fixture.test.ts");
  const fixture = indexedDBFixture(), main = indexedDBFixture(), seedStore = new MemoryStore();
  await seedStore.putHost(host());
  const seedDisk = createAttachmentDiskCache(seedStore, { indexedDB: fixture.factory });
  const slot = await seedDisk.lookup("host_one", "sealed-before-revoke"); assert.ok(slot);
  await slot.put(new Uint8Array([1, 2, 3]).buffer); seedDisk.close();
  const dom = documentFixture(), gate = gatedDiskOpen(t, fixture);
  Object.assign(dom.raw.defaultView, { indexedDB: fixture.factory });
  const previous = Object.getOwnPropertyDescriptor(globalThis, "indexedDB");
  Object.defineProperty(globalThis, "indexedDB", { configurable: true, value: main.factory });
  t.after(() => { if (previous) Object.defineProperty(globalThis, "indexedDB", previous); else Reflect.deleteProperty(globalThis, "indexedDB"); });
  const list = IndexedDBStore.prototype.listHosts, close = IndexedDBStore.prototype.close;
  let first = true, closes = 0; const closed = deferred(), scanned = deferred();
  t.mock.method(IndexedDBStore.prototype, "listHosts", async function(this: IndexedDBStore) {
    const hosts = await list.call(this);
    if (!first) { assert.equal(closes, 0, "cache initialization still owns the chat store"); scanned.resolve(); return hosts; }
    first = false;
    await this.putHost(host({ status: "revoked" }));
    throw new Error("boot failed after durable revoke");
  });
  t.mock.method(IndexedDBStore.prototype, "close", function(this: IndexedDBStore) { closes++; close.call(this); closed.resolve(); });
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  await assert.rejects(bootstrapMobileRemoteChat(element as unknown as HTMLElement), /boot failed after durable revoke/);
  await gate.entered.promise;
  assert.equal(closes, 0); assert.equal(gate.closes, 0);
  assert.equal(fixture.snapshot(DB, "blobs").length, 1);
  gate.release.resolve(); await gate.delivered.promise; await scanned.promise; await closed.promise;
  assert.deepEqual(fixture.snapshot(DB, "blobs"), []);
  assert.equal(gate.closes, 1); assert.equal(closes, 1);
});
