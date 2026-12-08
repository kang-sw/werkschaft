import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Harness, VectorRunner } from "./harness.js";
import { MESH_TTL, MESH_ALARM_SLACK, meshAlarmAt } from "../src/mesh-store.js";

const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoterelay/testdata/protocol_vectors_v2.json", import.meta.url)));

async function setup(t, online = true) {
  const h = new Harness(t, vectors.initial_time, vectors.config);
  const runner = new VectorRunner(h, vectors.variables, vectors.keys);
  const signed = record => runner.expand({ $sign: { key: "root", record } });
  const bootstrap = await h.http("/v1/account/bootstrap", { method: "POST", token: "bootstrap-secret",
    body: { root_pub: runner.publicKey("root", "ed25519"), host_cert: signed("${a_root}") } });
  assert.equal(bootstrap.status, 201);
  assert.equal((await h.http("/v1/account/certs", { method: "POST", body: signed("${b_root}") })).status, 201);
  const connect = async token => {
    const result = await h.connect("/v1/mesh/ws", token);
    assert.equal(result.response.status, 101);
    assert.equal(result.socket.receive().type, "flush_complete");
    return result.socket;
  };
  const a = await connect("a-token"), b = online ? await connect("b-token") : null;
  const send = async id => {
    await a.send(JSON.stringify({ type: "send", dst_host: "host-two", envelope_id: id, ciphertext: "AQ" }));
    const accepted = a.receive();
    assert.equal(accepted.type, "accepted");
    if (b) assert.equal(b.receive().seq, accepted.seq);
    return accepted.seq;
  };
  return { h, a, b, send };
}

function assertMeshDeadline(ctx) {
  const expiry = ctx.runtime().store.meshExpiry();
  assert.notEqual(expiry, Infinity, "fixture retains a mesh row");
  assert.ok(ctx.storage.alarm !== null && ctx.storage.alarm <= meshAlarmAt(expiry),
    "mesh maintenance is armed no later than the coalesced earliest expiry");
}

test("mesh alarm rounds expiry up by less than one hour", () => {
  for (const expiry of [0, 1, MESH_ALARM_SLACK - 1, MESH_ALARM_SLACK, MESH_ALARM_SLACK + 1]) {
    const due = meshAlarmAt(expiry);
    assert.ok(due >= expiry && due - expiry < MESH_ALARM_SLACK);
    assert.equal(due % MESH_ALARM_SLACK, 0);
  }
});

test("online mesh send and ACK burst writes one alarm and never deletes or postpones it", async t => {
  const { h, b, send } = await setup(t);
  const ctx = h.ctx("host-two");
  const before = ctx.storage.alarmWrites;
  const set = t.mock.method(ctx.storage, "setAlarm");
  const del = t.mock.method(ctx.storage, "deleteAlarm");
  let armed;
  for (let i = 0; i < 12; i++) {
    h.now += 1000;
    const seq = await send("online-" + i);
    armed ??= ctx.storage.alarm;
    assert.equal(ctx.storage.alarm, armed);
    assertMeshDeadline(ctx);
    await b.send(JSON.stringify({ type: "ack", src_host: "host-one", up_to_seq: seq }));
    assert.equal(ctx.runtime().store.meshExpiry(), Infinity);
    assert.equal(ctx.storage.alarm, armed, "ACK leaves one trailing alarm");
  }
  assert.equal(ctx.storage.alarmWrites - before, 1);
  assert.equal(set.mock.callCount(), 1);
  assert.equal(del.mock.callCount(), 0);
  await h.hibernate();
  assert.equal(ctx.storage.alarm, armed, "retained alarm survives eviction");
  h.now = armed;
  await h.sweep();
  assert.equal(ctx.storage.alarm, null, "trailing handler does not poll when idle");
  assert.equal(ctx.storage.alarmWrites - before, 1);
});

test("offline backlog in one hour shares an alarm; logical expiry precedes physical reclamation", async t => {
  const { h, send } = await setup(t, false);
  h.now = Math.ceil(h.now / MESH_ALARM_SLACK) * MESH_ALARM_SLACK + 1000;
  const first = h.now;
  await send("offline-0");
  const ctx = h.ctx("host-two"), armed = ctx.storage.alarm;
  for (let i = 1; i < 4; i++) {
    h.now = first + i * 600000;
    await send("offline-" + i);
    assertMeshDeadline(ctx);
    assert.equal(ctx.storage.alarm, armed);
  }
  assert.equal(armed, meshAlarmAt(first + MESH_TTL));
  assert.equal(ctx.storage.alarmWrites, 1);
  h.now += MESH_TTL;
  assert.equal(ctx.runtime().store.meshQueue("host-one", h.now).live.length, 0, "exact TTL excludes all rows");
  assert.equal(ctx.runtime().store.list("mesh-envelope").length, 4, "rows await coalesced physical cleanup");
  await h.hibernate();
  assertMeshDeadline(ctx);
  h.now += MESH_ALARM_SLACK;
  await h.sweep();
  assert.equal(ctx.runtime().store.list("mesh-envelope").length, 0);
  assert.equal(ctx.storage.alarm, null);
});

for (const retainsFiringAlarm of [false, true]) {
  test("fired alarm re-arms remaining rows (storage retains firing alarm: " + retainsFiringAlarm + ")", async t => {
    const { h, send } = await setup(t, false);
    h.now = Math.ceil(h.now / MESH_ALARM_SLACK) * MESH_ALARM_SLACK + 1000;
    await send("first-hour");
    const ctx = h.ctx("host-two"), firstAlarm = ctx.storage.alarm;
    h.now += MESH_ALARM_SLACK;
    await send("next-hour");
    assert.equal(ctx.storage.alarm, firstAlarm);
    assertMeshDeadline(ctx);
    h.now = firstAlarm;
    if (retainsFiringAlarm) {
      // Model the other runtime ordering: getAlarm still returns the firing timestamp.
      await ctx.runtime().alarm();
    } else {
      await h.sweep();
    }
    assert.equal(ctx.runtime().store.list("mesh-envelope").length, 1);
    assert.equal(ctx.storage.alarm, firstAlarm + MESH_ALARM_SLACK);
    assertMeshDeadline(ctx);
    h.now = ctx.storage.alarm;
    await h.sweep();
    assert.equal(ctx.runtime().store.list("mesh-envelope").length, 0);
    assert.equal(ctx.storage.alarm, null);
  });
}

test("maintenance only moves earlier and consumed device alarms re-arm within 60s", async t => {
  const h = new Harness(t);
  const { pairing_code } = await h.pair();
  const ctx = h.ctx(), relay = ctx.runtime();
  const pairExpiry = relay.store.nextPairExpiry();
  const device = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol");
  assert.equal(device.response.status, 101);
  const sweep = ctx.storage.alarm;
  assert.ok(sweep <= h.now + 60000 && sweep < pairExpiry);
  const writes = ctx.storage.alarmWrites;
  h.now += 1000;
  await relay.updateAlarm();
  assert.equal(ctx.storage.alarm, sweep);
  assert.equal(ctx.storage.alarmWrites, writes);
  h.now = sweep;
  await relay.alarm(); // Do not clear storage: consumed timestamp must not starve the next sweep.
  assert.equal(ctx.storage.alarm, h.now + 60000);
  h.now += 30001;
  await h.sweep();
  assert.equal(relay.devices.size, 0, ">90s silent device detaches");
  assert.equal(ctx.storage.alarm, pairExpiry);
  assert.ok(pairing_code);
});
