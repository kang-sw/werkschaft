import assert from "node:assert/strict";
import test from "node:test";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import type { AdapterSocket } from "./adapters.ts";
import { AccountService } from "./account-service.ts";
import { accountFixture, b64 } from "./account-service-fixture.test.ts";
import { deriveDirectionalKeys, generateX25519KeyPair, sealEnvelope } from "./crypto.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { IndexedDBStore, MemoryStore } from "./storage.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import type { HostRecord } from "./types.ts";

function gate() {
  let resolve!: () => void;
  const promise = new Promise<void>(yes => { resolve = yes; });
  return { promise, resolve };
}

for (const boundary of ["listener", "persistence"] as const) {
  test(`real legacy frame cannot undo Account Grant upgrade paused at ${boundary}`, async t => {
    const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
    const device = generateX25519KeyPair(new Uint8Array(32).fill(8));
    const hostKeys = generateX25519KeyPair(new Uint8Array(32).fill(7));
    const legacy: HostRecord = { host_id: "host-one", host_name: "Custom", status: "paired", is_local: false,
      relay_url: "https://legacy.example", slot_id: "legacy", slot_token: "token", last_seq: 0, updated_at: "old",
      device_private_key: b64(device.privateKey), device_public_key: b64(device.publicKey), host_public_key: b64(hostKeys.publicKey) };
    await f.hosts.putHost(legacy);
    const entered = gate(), resume = gate(), finished = gate(), ws = sockets();
    class ObservedAdapter extends RemoteRelayHostAdapter {
      protected override async receive(raw: string, socket: AdapterSocket): Promise<void> {
        try { await super.receive(raw, socket); } finally { finished.resolve(); }
      }
    }
    const adapter = new ObservedAdapter(legacy, { socketFactory: ws.factory, timers: new FakeTimers(),
      persistHost: async (next, expected, current) => {
        if (boundary === "persistence") { entered.resolve(); await resume.promise; }
        return f.hosts.putHostProgress(next, expected, current);
      } });
    t.after(() => adapter.disconnect());
    adapter.subscribe(async event => {
      if (event.type === "reply" && boundary === "listener") { entered.resolve(); await resume.promise; }
    });
    adapter.connect(); ws.all[0]!.open();
    const keys = await deriveDirectionalKeys(hostKeys.privateKey, device.publicKey, legacy.host_id, legacy.slot_id!);
    const envelope = { v: 1, type: "reply", event_id: "old-frame", conv_id: "conv", session_reply_id: "session", handle: "a", text: "old", ts: new Date().toISOString() };
    ws.all[0]!.message({ type: "envelope", seq: 1, envelope_id: "old-wire",
      ciphertext: sealEnvelope(keys.h2d, legacy.host_id, legacy.slot_id!, "h2d", "old-wire", new TextEncoder().encode(JSON.stringify(envelope))) });
    await entered.promise;
    const service = new AccountService({ hosts: f.hosts, accounts: f.accounts, fetch: f.fetch,
      onHostChanged: async () => { adapter.disconnect(); } });
    const grant = await f.grant(); f.setGrants([grant]); await service.sync(f.account_id);
    const upgraded = (await f.hosts.getHost(legacy.host_id))!;
    assert.equal(upgraded.account_id, f.account_id); assert.equal(upgraded.grant_id, grant.grant_id);
    assert.equal(upgraded.slot_id, grant.slot_id);
    assert.equal(upgraded.host_public_key, f.hostCert.x25519_pub);
    resume.resolve(); await finished.promise;
    assert.deepEqual(await f.hosts.getHost(legacy.host_id), upgraded);
    assert.equal(ws.all[0]!.json().some(frame => frame.type === "ack"), false);
  });
}

for (const kind of ["memory", "indexeddb"] as const) {
  test(`${kind} host progress compares credentials atomically and preserves user fields`, async () => {
    const store = kind === "memory" ? new MemoryStore() : new IndexedDBStore("host-progress", indexedDBFixture().factory);
    const legacy: HostRecord = { host_id: "h", host_name: "old", is_local: false, status: "paired", slot_id: "old", relay_url: "https://relay.example", last_seq: 0, updated_at: "old" };
    await store.putHost(legacy);
    await store.putHost({ ...legacy, host_name: "Custom" });
    assert.equal(await store.putHostProgress({ ...legacy, last_seq: 2 }, legacy), true);
    assert.equal((await store.getHost("h"))!.host_name, "Custom");
    const upgraded = { ...legacy, account_id: "account", grant_id: "grant", slot_id: "account-slot" };
    await store.putHost(upgraded);
    assert.equal(await store.putHostProgress({ ...legacy, last_seq: 9 }, legacy), false);
    assert.equal(await store.putHostProgress({ ...legacy, status: "revoked" }, legacy), false);
    assert.deepEqual(await store.getHost("h"), upgraded);
  });
}


test("IndexedDB progress transaction serializes a competing credential replacement", async () => {
  const fixture = indexedDBFixture();
  const store = new IndexedDBStore("progress-interleaving", fixture.factory);
  const legacy: HostRecord = { host_id: "h", host_name: "Custom", is_local: false,
    status: "paired", relay_url: "https://relay.example", slot_id: "legacy", last_seq: 0, updated_at: "old" };
  const upgraded = { ...legacy, account_id: "account", grant_id: "grant", slot_id: "account-slot" };
  await store.putHost(legacy);
  let replacement: Promise<void> | undefined;
  // Queue the grant after the progress read starts, before its success callback.
  // A single transaction finishes progress first; a split read/write queues its
  // stale write behind the grant and would overwrite the upgraded credentials.
  fixture.onNextGet(() => { replacement = store.putHost(upgraded); });
  assert.equal(await store.putHostProgress({ ...legacy, last_seq: 9 }, legacy), true);
  assert.ok(replacement, "the competing grant reached the read boundary");
  await replacement;
  assert.deepEqual(await store.getHost("h"), upgraded);
});
