import assert from "node:assert/strict";
import test from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { IndexedDBAccountStore, MemoryAccountStore } from "./account-storage.ts";
import { IndexedDBStore, MemoryStore, exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";

test("account DB has only its three stores, leaves chat at v1, and reuses identity across connections", async () => {
  const databases = new Map<string, ReturnType<typeof indexedDBFixture>>();
  const opened: [string, number | undefined][] = [];
  const schemas = new Map<string, Map<string, unknown>>();
  const factory = {
    open(name: string, version?: number) {
      opened.push([name, version]);
      const existing = databases.get(name);
      const fixture = existing ?? indexedDBFixture();
      databases.set(name, fixture);
      const req = fixture.factory.open(name, version);
      const db = req.result;
      // The fixture initializes result synchronously, just before queued events.
      if (!existing) {
        const create = db.createObjectStore.bind(db);
        schemas.set(name, new Map());
        db.createObjectStore = ((store: string, options?: IDBObjectStoreParameters) => {
          schemas.get(name)!.set(store, options?.keyPath); return create(store, options);
        }) as IDBDatabase["createObjectStore"];
      }
      return req;
    },
  } as IDBFactory;
  const chat = new IndexedDBStore("ws-remote-chat", factory);
  const a = new IndexedDBAccountStore(() => factory), b = new IndexedDBAccountStore(() => factory);
  await chat.listHosts();
  const [first, concurrent] = await Promise.all([a.identity(), b.identity()]);
  assert.deepEqual(first, concurrent, "atomic read/create across connections");
  assert.equal(first.id, "device");
  a.close(); b.close(); chat.close();
  const reopened = new IndexedDBAccountStore(() => factory);
  assert.deepEqual(await reopened.identity(), first);
  // Models a cached old PWA opening after the new account client.
  const legacy = new IndexedDBStore("ws-remote-chat", factory);
  assert.deepEqual(await legacy.listHosts(), []);
  assert.deepEqual([...schemas.get("ws-remote-account")!], [
    ["identity", "id"], ["accounts", "account_id"], ["grants", ["account_id", "host_id"]],
  ]);
  assert.ok(opened.every(([, version]) => version === 1), "no VersionError path for the old chat database");
  assert.ok(!schemas.get("ws-remote-chat")!.has("accounts"));
  reopened.close(); legacy.close();
});

test("account metadata survives zero-secret backup import without restoring trust or private keys", async () => {
  const store = new MemoryStore(), target = new MemoryStore();
  const identity = await new MemoryAccountStore().identity();
  await store.putHost({ host_id: "host-one", host_name: "PC", relay_url: "https://relay.example", is_local: false,
    status: "paired", last_seq: 42, updated_at: "today", account_id: "account", grant_id: "grant",
    device_private_key: identity.x25519_private_key, slot_token: "SECRET" });
  const backup = await exportZeroSecretBackup(store);
  assert.equal(JSON.stringify(backup).includes("SECRET"), false);
  assert.equal(JSON.stringify(backup).includes(identity.x25519_private_key), false);
  await importZeroSecretBackup(target, backup);
  const host = (await target.getHost("host-one"))!;
  assert.equal(host.account_id, "account"); assert.equal(host.grant_id, "grant");
  assert.equal(host.status, "unpaired"); assert.equal(host.last_seq, 0);
  assert.equal(host.device_private_key, undefined);
});
