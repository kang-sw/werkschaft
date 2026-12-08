import assert from "node:assert/strict";
import test from "node:test";
import { RemoteChatBroker } from "./broker.ts";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { AccountService } from "./account-service.ts";
import { accountFixture, b64 } from "./account-service-fixture.test.ts";
import { FakeClock } from "./broker-fixture.test.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { decodeBase64URL, deriveDirectionalKeys, generateX25519KeyPair, sealEnvelope } from "./crypto.ts";
import type { HostEnvelope, HostRecord } from "./types.ts";

function gate() {
  let resolve!: () => void;
  const promise = new Promise<void>(yes => { resolve = yes; });
  return { promise, resolve };
}

for (const eventType of ["revoked", "directory_snapshot"] as const) {
  test(`queued legacy ${eventType} cannot mutate an upgraded Account Grant`, { timeout: 5000 }, async t => {
    const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
    const hostKeys = generateX25519KeyPair(new Uint8Array(32).fill(7));
    const device = generateX25519KeyPair(new Uint8Array(32).fill(8));
    const legacy: HostRecord = { host_id: "host-one", host_name: "Custom", status: "paired", is_local: false,
      relay_url: "https://legacy.example", slot_id: "legacy", slot_token: "token", last_seq: 0, updated_at: "old",
      device_private_key: b64(device.privateKey), device_public_key: b64(device.publicKey), host_public_key: b64(hostKeys.publicKey) };
    await f.hosts.putHost(legacy);
    const broker = new RemoteChatBroker({ store: f.hosts, clock: new FakeClock() });
    t.after(() => broker.close());
    const oldWS = sockets(), newWS = sockets();
    const old = new RemoteRelayHostAdapter(legacy, { socketFactory: oldWS.factory, timers: new FakeTimers(),
      persistHost: (next, expected, active) => f.hosts.putHostProgress(next, expected, active) });
    await broker.addAdapter(old); old.connect(); oldWS.all[0]!.open(); await broker.idle();
    const blocked = gate(), release = gate(), queued = gate(), upgraded = gate();
    t.after(() => release.resolve());
    const putColors = f.hosts.putHostColors.bind(f.hosts);
    f.hosts.putHostColors = async colors => { blocked.resolve(); await release.promise; await putColors(colors); };
    const hold = broker.setHostColor(legacy.host_id); await blocked.promise;
    old.subscribe(event => { if (event.type === eventType) queued.resolve(); });
    const frame = async (record: HostRecord, privateKey: Uint8Array, publicKey: Uint8Array, seq: number, envelope: HostEnvelope) => {
      const keys = await deriveDirectionalKeys(privateKey, publicKey, record.host_id, record.slot_id!);
      return { type: "envelope", seq, envelope_id: `wire-${seq}`, ciphertext: sealEnvelope(keys.h2d, record.host_id, record.slot_id!, "h2d", `wire-${seq}`, new TextEncoder().encode(JSON.stringify(envelope))) };
    };
    if (eventType === "revoked") oldWS.all[0]!.serverClose(4001);
    else oldWS.all[0]!.message(await frame(legacy, hostKeys.privateKey, device.publicKey, 1,
      { v: 1, type: "directory_snapshot", entries: [], attachments: true, ts: new Date().toISOString() }));
    await queued.promise;
    let replacement!: RemoteRelayHostAdapter;
    const service = new AccountService({ hosts: f.hosts, accounts: f.accounts, fetch: f.fetch,
      onHostChanged: async host => {
        replacement = new RemoteRelayHostAdapter(host, { socketFactory: newWS.factory, timers: new FakeTimers(),
          persistHost: (next, expected, active) => f.hosts.putHostProgress(next, expected, active) });
        upgraded.resolve(); await broker.addAdapter(replacement); replacement.connect();
      } });
    const grant = await f.grant(); f.setGrants([grant]);
    const syncing = service.sync(f.account_id); await upgraded.promise;
    const saved = (await f.hosts.getHost(legacy.host_id))!;
    assert.equal(saved.status, "paired"); assert.equal(saved.account_id, f.account_id);
    release.resolve(); await hold; await syncing; await broker.idle();
    assert.deepEqual(await f.hosts.getHost(legacy.host_id), saved);
    newWS.all[0]!.open();
    const accountHostKeys = generateX25519KeyPair(new Uint8Array(32).fill(3));
    newWS.all[0]!.message(await frame(saved, accountHostKeys.privateKey, decodeBase64URL(saved.device_public_key!, 32), 1,
      { v: 1, type: "directory_delta", upsert: [], remove: [], ts: new Date().toISOString() }));
    await newWS.all[0]!.waitForSend(raw => raw === '{"type":"ack","up_to_seq":1}');
    const current = (await f.hosts.getHost(legacy.host_id))!;
    assert.equal(current.status, "paired"); assert.equal(current.account_id, f.account_id);
    assert.equal(current.grant_id, grant.grant_id); assert.equal(current.slot_id, grant.slot_id);
    assert.equal(current.last_seq, 1); assert.equal(replacement.hostRecord.last_seq, 1);
  });
}
