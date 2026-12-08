import assert from "node:assert/strict";
import test from "node:test";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { IndexedDBStore } from "./storage.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { deriveDirectionalKeys, encodeBase64URL, generateX25519KeyPair, sealEnvelope } from "./crypto.ts";
import type { HostEnvelope, HostRecord } from "./types.ts";

function gate() {
  let resolve!: () => void;
  const promise = new Promise<void>(yes => { resolve = yes; });
  return { promise, resolve };
}

for (const manual of [false, true]) for (const move of [false, true]) {
  test(`committed ${move ? "relay move" : "cursor"} survives ${manual ? "reconnectNow" : "automatic reconnect"} before persistence fulfillment`, { timeout: 5000 }, async t => {
    const store = new IndexedDBStore("commit-reconnect", indexedDBFixture().factory);
    const hostKeys = generateX25519KeyPair(new Uint8Array(32).fill(7));
    const device = generateX25519KeyPair(new Uint8Array(32).fill(8));
    const host: HostRecord = { host_id: "h", host_name: "PC", is_local: false, status: "paired",
      relay_url: "https://old.example", slot_id: "slot", slot_token: "token", last_seq: 0, updated_at: "old",
      host_public_key: encodeBase64URL(hostKeys.publicKey), device_private_key: encodeBase64URL(device.privateKey), device_public_key: encodeBase64URL(device.publicKey) };
    await store.putHost(host);
    const committed = gate(), release = gate(), ws = sockets(), timers = new FakeTimers();
    let writes = 0;
    const adapter = new RemoteRelayHostAdapter(host, { socketFactory: ws.factory, timers,
      persistHost: async (next, expected, active) => {
        const applied = await store.putHostProgress(next, expected, active);
        if (++writes === 1) { committed.resolve(); await release.promise; }
        return applied;
      } });
    t.after(() => { release.resolve(); adapter.disconnect(); });
    const keys = await deriveDirectionalKeys(hostKeys.privateKey, device.publicKey, "h", "slot");
    const reply = (n: number): HostEnvelope => ({ v: 1, type: "reply", event_id: `reply-${n}`, conv_id: "conv", session_reply_id: "session", handle: "a", text: "body", ts: new Date().toISOString() });
    const frame = (envelope: HostEnvelope, seq: number) => ({ type: "envelope", seq, envelope_id: `wire-${seq}`,
      ciphertext: sealEnvelope(keys.h2d, "h", "slot", "h2d", `wire-${seq}`, new TextEncoder().encode(JSON.stringify(envelope))) });
    adapter.connect(); const old = ws.all[0]!; old.open();
    old.message(frame(move ? { v: 1, type: "directory_delta", upsert: [], remove: [], ts: new Date().toISOString(), relay_moved: { relay_url: "https://new.example" } } : reply(1), 1));
    await committed.promise;
    assert.equal((await store.getHost("h"))!.last_seq, move ? 0 : 1);
    if (manual) adapter.reconnectNow();
    else { old.serverClose(1006); timers.advance(1000); }
    const fresh = ws.all[1]!; fresh.open();
    // Replay and fresh progress wait on the paused persistence chain.
    if (!move) { fresh.message(frame(reply(1), 1)); fresh.message(frame(reply(2), 2)); }
    release.resolve();
    if (move) {
      // The committed move closes the speculative old-relay reconnect and opens its destination.
      await fresh.closed.promise;
      const destination = ws.all.at(-1)!;
      assert.notEqual(destination, fresh);
      assert.equal(new URL(ws.urls.at(-1)!).host, "new.example");
      assert.equal(new URL(ws.urls.at(-1)!).searchParams.get("after_seq"), "0");
      destination.open(); destination.message(frame(reply(1), 1)); destination.message(frame(reply(2), 2));
      await destination.waitForSend(raw => raw === '{"type":"ack","up_to_seq":2}');
    } else await fresh.waitForSend(raw => raw === '{"type":"ack","up_to_seq":2}');
    assert.equal(adapter.hostRecord.last_seq, 2);
    const current = (await store.getHost("h"))!;
    assert.equal(current.last_seq, 2); assert.equal(current.relay_url, move ? "https://new.example" : host.relay_url);
    assert.equal(await store.putHostProgress({ ...current, last_seq: 1 }, current), true);
    assert.equal((await store.getHost("h"))!.last_seq, 2);
    await store.putHost({ ...current, slot_id: "replacement", account_id: "account", grant_id: "grant" });
    assert.equal(await store.putHostProgress({ ...current, last_seq: 3 }, current), false);
    assert.equal((await store.getHost("h"))!.slot_id, "replacement");
  });
}


test("reconnect helpers cannot resurrect a permanently disconnected adapter", () => {
  const ws = sockets(), timers = new FakeTimers();
  const host: HostRecord = { host_id: "h", host_name: "PC", is_local: false, status: "paired",
    relay_url: "https://old.example", slot_id: "slot", slot_token: "token", last_seq: 0, updated_at: "old",
    device_private_key: "key", host_public_key: "key" };
  const adapter = new RemoteRelayHostAdapter(host, { socketFactory: ws.factory, timers });
  adapter.connect(); adapter.disconnect();
  adapter.reconnectNow(); adapter.probeOrReconnect(); timers.advance(30000);
  assert.equal(ws.all.length, 1); assert.equal(timers.pending.size, 0);
});
