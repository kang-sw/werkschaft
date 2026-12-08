import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Harness, VectorRunner, matchSubset } from "./harness.js";

const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoterelay/testdata/protocol_vectors.json", import.meta.url)));
assert.equal(vectors.version, 1);
assert.equal(vectors.cases.length, 12);
for (const scenario of vectors.cases) {
  test("canonical vector: " + scenario.name, async t => {
    const harness = new Harness(t, vectors.initial_time);
    await new VectorRunner(harness, vectors.variables).steps(scenario.steps);
  });
}

async function online(t, slot = "phone") {
  const h = new Harness(t);
  await h.pair(slot);
  const { socket: host } = await h.connect("/v1/hosts/hostaaaa/ws/host");
  assert.deepEqual(host.receive(), { type: "flush_complete", head_seq: 0 });
  const { socket: device } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=" + slot, "device-token", "protocol");
  assert.deepEqual(device.receive(), { type: "flush_complete", head_seq: 0 });
  assert.deepEqual(host.receive(), { type: "device_online", slot_id: slot });
  return { h, host, device, ctx: h.ctx() };
}
const send = (socket, id, slot) => socket.send(JSON.stringify({
  type: "send", envelope_id: id, ciphertext: "YQ", ...(slot ? { slot_id: slot } : {}),
}));

test("hibernation retains attached identities, sequence, dedupe and exhausted directional buckets", async t => {
  const { h, host, device, ctx } = await online(t);
  for (let i = 1; i <= 20; i++) {
    await send(host, "out-" + i, "phone");
    assert.equal(host.receive().seq, i);
    assert.equal(device.receive().seq, i);
  }
  const writes = ctx.storage.sql.writes;
  const messages = ctx.messages;
  await h.hibernate();
  h.now += 30000;
  await device.send("ping");
  assert.equal(device.take().text, "pong");
  assert.equal(ctx.instance, null, "heartbeat does not wake a hibernating object");
  assert.equal(ctx.messages, messages);
  assert.equal(ctx.storage.sql.writes, writes);
  // Exactly 20 refilled tokens are available after the 30-second interval.
  for (let i = 21; i <= 40; i++) {
    await send(host, "out-" + i, "phone");
    assert.equal(host.receive().seq, i);
    assert.equal(device.receive().seq, i);
  }
  await h.hibernate();
  await send(host, "out-40", "phone");
  assert.equal(host.receive().code, "rate_limited", "hibernation does not replenish burst");
  await send(device, "incoming");
  assert.equal(device.receive().seq, 1, "opposite direction remains independent");
  assert.equal(host.receive().slot_id, "phone");
  h.now += 1000;
  await h.hibernate();
  await send(host, "out-40", "phone");
  assert.equal(host.receive().seq, 40, "retained dedupe survives reconstruction");
  assert.equal(device.frames.length, 0);
  assert.equal(ctx.getWebSockets().length, 2);
  assert.deepEqual(Object.keys(device.peer.deserializeAttachment()).sort(), ["closed", "connected", "role", "slot"]);
});

test("hibernated liveness uses automatic timestamps, >90s boundary and active-only alarms", async t => {
  const { h, host, device, ctx } = await online(t);
  assert.equal(ctx.storage.alarm, h.now + 60000);
  await h.hibernate();
  h.now += 80000;
  await device.send("ping");
  assert.equal(device.take().text, "pong");
  h.now += 90000;
  await h.sweep();
  assert.equal(device.frames.length, 0);
  assert.equal(ctx.runtime().devices.size, 1);
  h.now += 1;
  await h.sweep();
  assert.deepEqual(host.receive(), { type: "device_offline", slot_id: "phone" });
  assert.deepEqual(device.take(), { code: 1001 });
  assert.equal(ctx.storage.alarm, ctx.runtime().store.nextPairExpiry());
  const writes = ctx.storage.alarmWrites;
  await h.hibernate();
  await host.send(JSON.stringify({ type: "ack", up_to_seq: 0 }));
  assert.equal(ctx.storage.alarmWrites, writes, "idle host messages never arm alarms");
  await h.sweep();
  assert.equal(host.frames.length, 0, "offline emitted once");
});

test("connection fallback, replacement and delayed close/error preserve current presence", async t => {
  const { h, host, device, ctx } = await online(t);
  const { socket: next } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol");
  assert.deepEqual(device.take(), { code: 1000 });
  assert.equal(next.receive().type, "flush_complete");
  assert.equal(host.frames.length, 0, "replacement stays online");
  await ctx.runtime().webSocketClose(device.peer, 1000, "", true);
  await ctx.runtime().webSocketError(device.peer);
  await h.hibernate();
  assert.equal(ctx.runtime().devices.get("phone"), next.peer);
  h.now += 90000;
  await h.sweep();
  assert.equal(next.frames.length, 0);
  h.now += 1;
  await h.sweep();
  assert.deepEqual(next.take(), { code: 1001 });
  assert.equal(host.receive().type, "device_offline");
  assert.equal(ctx.storage.alarm, ctx.runtime().store.nextPairExpiry());
});

test("partial SQL failure rolls back envelope, head and bucket without delivery or accepted", async t => {
  const { h, host, device, ctx } = await online(t);
  const before = structuredClone(ctx.storage.sql.tables);
  ctx.storage.sql.failAfter = 1;
  await send(host, "failed", "phone");
  assert.equal(host.receive().code, "store_error");
  assert.equal(device.frames.length, 0);
  assert.deepEqual(ctx.storage.sql.tables, before);
  await h.hibernate();
  await send(host, "failed", "phone");
  assert.equal(host.receive().seq, 1);
  assert.equal(device.receive().seq, 1);
});

test("failed slot approval is atomic with its pairing status", async t => {
  const h = new Harness(t);
  const prefix = "/v1/hosts/hostaaaa";
  const created = await h.http(prefix + "/pair/create", { method: "POST", token: "host-secret" });
  const pairing_code = created.body.pairing_code;
  await h.http(prefix + "/pair/redeem", { method: "POST", body: { pairing_code, client_blob: "sealed" } });
  h.ctx().storage.sql.failAfter = 1;
  const result = await h.http(prefix + "/pair/approve", {
    method: "POST", token: "host-secret",
    body: { pairing_code, slot_id: "phone", slot_token_hash: "a".repeat(64), host_reply_blob: "sealed" },
  });
  assert.deepEqual(result.body, { error: "store_error" });
  assert.equal(result.status, 500);
  await h.hibernate();
  const pending = await h.http(prefix + "/pair/pending", { token: "host-secret" });
  assert.equal(pending.body.pending.length, 1);
  const slots = await h.http(prefix + "/slots", { token: "host-secret" });
  assert.deepEqual(slots.body.slots, []);
});

test("unconfirmed durability never publishes receipt or delivery and poisons further writes", async t => {
  const { host, device, ctx } = await online(t);
  ctx.storage.failSync = true;
  await send(host, "uncertain", "phone");
  assert.equal(host.receive().code, "store_error");
  assert.equal(device.frames.length, 0);
  await send(host, "another", "phone");
  assert.equal(host.receive().code, "store_error");
  assert.equal(device.frames.length, 0);
});

test("durability gate serializes send, reconnect flush, ACK and revocation", async t => {
  const { h, host, device, ctx } = await online(t);
  await device.close();
  assert.equal(host.receive().type, "device_offline");
  const entered = Promise.withResolvers(), release = Promise.withResolvers();
  const sync = ctx.storage.sync.bind(ctx.storage);
  let first = true;
  t.mock.method(ctx.storage, "sync", async () => {
    if (first) { first = false; entered.resolve(); await release.promise; }
    return sync();
  });
  const sending = send(host, "one", "phone");
  await entered.promise;
  let upgraded = false;
  const connecting = h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol")
    .then(result => { upgraded = true; return result; });
  const ack = host.send(JSON.stringify({ type: "ack", up_to_seq: 999 }));
  const revoking = h.http("/v1/hosts/hostaaaa/slots/phone", { method: "DELETE", token: "host-secret" });
  assert.equal(host.frames.length, 0, "no receipt before storage sync");
  assert.equal(upgraded, false);
  release.resolve();
  await sending;
  const { socket: next } = await connecting;
  await ack;
  assert.equal((await revoking).status, 204);
  assert.equal(host.receive().type, "accepted");
  assert.equal(host.receive().type, "device_online");
  assert.equal(host.receive().type, "device_offline");
  assert.equal(next.receive().type, "envelope");
  assert.equal(next.receive().type, "flush_complete", "live delivery never overtakes replay");
  assert.deepEqual(next.take(), { code: 4001 });
  assert.ok(ctx.storage.alarm !== null && ctx.storage.alarm <= h.now + 60000, "earlier sweep remains armed");
  await h.hibernate();
  assert.equal((await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol")).response.status, 401);
});

test("async authentication and following revocation cannot leave a revoked socket registered", async t => {
  const { h, host, device } = await online(t);
  const entered = Promise.withResolvers(), release = Promise.withResolvers();
  const digest = crypto.subtle.digest.bind(crypto.subtle);
  let first = true;
  t.mock.method(crypto.subtle, "digest", async (...args) => {
    if (first) { first = false; entered.resolve(); await release.promise; }
    return digest(...args);
  });
  // Auth already in flight is serialized before revoke; it is then closed.
  const connecting = h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol");
  await entered.promise;
  const revoking = h.http("/v1/hosts/hostaaaa/slots/phone", { method: "DELETE", token: "host-secret" });
  release.resolve();
  const { socket: next } = await connecting;
  await revoking;
  assert.equal(next.receive().type, "flush_complete");
  assert.deepEqual(next.take(), { code: 4001 });
  assert.deepEqual(device.take(), { code: 1000 });
  assert.equal(host.receive().type, "device_offline");
  assert.equal((await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol")).response.status, 401);
});

test("HTTP and WS reject malformed input, bad credentials and unsupported methods before upgrade", async t => {
  const h = new Harness(t);
  await h.pair();
  assert.equal((await h.http("/v1/health", { method: "POST" })).status, 405);
  assert.equal((await h.http("/v1/hosts/short/slots", { token: "host-secret" })).status, 404);
  assert.equal((await h.http("/v1/hosts/hostaaaa/slots", { method: "POST", token: "host-secret" })).status, 405);
  for (const body of ["{", "[]", "{}", '{"pairing_code":2}', "x".repeat(98305)]) {
    const result = await h.http("/v1/hosts/hostaaaa/pair/redeem", { method: "POST", body });
    assert.ok([400, 404].includes(result.status));
  }
  for (const raw of ["-1", "1.5", "18446744073709551616", "wat"]) {
    assert.equal((await h.connect("/v1/hosts/hostaaaa/ws/host?after_seq=" + raw)).response.status, 400);
  }
  for (const protocol of ["ws-auth.ZGV2aWNlLXRva2Vu", "ws-remote-relay.v1, ws-auth.ZGV2aWNlLXRva2Vu=", "ws-remote-relay.v1, ws-auth.ZGV2aWNlLXRva2Vv"]) {
    const response = await h.request("/v1/hosts/hostaaaa/ws/device?slot=phone", {
      headers: { Upgrade: "websocket", "Sec-WebSocket-Protocol": protocol },
    });
    assert.equal(response.status, 401);
  }
  assert.equal((await h.request("/v1/hosts/hostaaaa/ws/host", { token: "host-secret" })).status, 426);
  assert.equal((await h.connect("/v1/hosts/hostaaaa/ws/host?after_seq=18446744073709551615")).response.status, 101);
});

test("binary application frames close and nonfatal frame validation preserves host multiplexing", async t => {
  const { h, host, device, ctx } = await online(t);
  for (const text of ["{", "null", "[]", '{"type":"other"}', '{"type":"ack","up_to_seq":-1}']) {
    await host.send(text);
    assert.equal(host.receive().code, "invalid_frame");
  }
  await host.send(JSON.stringify({ type: "send", slot_id: "phone", envelope_id: "valid" }));
  assert.equal(host.receive().code, "invalid_ciphertext");
  await host.send(JSON.stringify({ type: "send", slot_id: "phone", envelope_id: "", ciphertext: "" }));
  assert.equal(host.receive().code, "invalid_envelope_id");
  await device.send(new ArrayBuffer(1));
  assert.deepEqual(device.take(), { code: 1003 });
  assert.equal(host.receive().type, "device_offline");
  assert.ok(ctx.storage.alarm !== null && ctx.storage.alarm <= h.now + 60000, "earlier sweep remains armed");
  await send(host, "still-alive", "phone");
  assert.equal(host.receive().type, "accepted");
});

test("routing, deploy config and dependency-free package stay aligned", async t => {
  const h = new Harness(t);
  await h.http("/v1/health");
  assert.deepEqual(h.routes, [], "health bypasses DO allocation");
  await h.http("/v1/hosts/hostaaaa/slots", { token: "host-secret" });
  await h.http("/v1/hosts/hostbbbb/slots", { token: "host-secret" });
  assert.deepEqual(h.routes, ["hostaaaa", "hostbbbb"]);
  assert.notEqual(h.ctx("hostaaaa"), h.ctx("hostbbbb"));
  const config = readFileSync(new URL("../wrangler.toml", import.meta.url), "utf8");
  assert.match(config, /main = "src\/worker.js"/);
  assert.match(config, /name = "RELAY_DO"/);
  assert.match(config, /class_name = "RemoteRelayDO"/);
  assert.match(config, /new_sqlite_classes = \["RemoteRelayDO"\]/);
  const pkg = JSON.parse(readFileSync(new URL("../package.json", import.meta.url)));
  assert.equal(Object.keys(pkg.dependencies ?? {}).length, 0);
  assert.equal(Object.keys(pkg.devDependencies ?? {}).length, 0);
  const readme = readFileSync(new URL("../README.md", import.meta.url), "utf8");
  const button = /https:\/\/deploy.workers.cloudflare.com\/\?url=([^)]*)/.exec(readme);
  assert.ok(button);
  assert.equal(decodeURIComponent(button[1]), "https://github.com/kang-sw/werkschaft/tree/main/agents-plugin-tool/deploy/cf-remote-relay");
  assert.match(readme, /wrangler secret put HOST_TOKEN/);
  assert.match(readme, /wrangler deploy/);
  assert.match(readme, /\/v1\/health/);
});

test("vector interpreter rejects missing/empty fields, unknown variables and unknown ops", async t => {
  const runner = new VectorRunner(new Harness(t), { n: 3 });
  assert.equal(runner.expand("$" + "{n}"), 3);
  assert.equal(runner.expand("id-$" + "{n}"), "id-3");
  assert.throws(() => runner.expand("$" + "{missing}"));
  assert.throws(() => matchSubset({ ciphertext: "" }, {}));
  assert.throws(() => matchSubset([], [1]));
  await assert.rejects(runner.steps([{ op: "unknown" }]));
});

test("uint64 sequences, cursors and ACKs remain exact beyond Number precision", async t => {
  const { h, host, device, ctx } = await online(t);
  const base = 9007199254740991n;
  await ctx.runtime().store.commit([["head", "device/phone", base.toString()]]);
  const exact = socket => JSON.parse(socket.take().text, (key, value, context) =>
    ["seq", "head_seq", "earliest_seq"].includes(key) ? BigInt(context.source) : value);
  await send(host, "one", "phone");
  assert.equal(exact(host).seq, base + 1n);
  assert.equal(exact(device).seq, base + 1n);
  await send(host, "two", "phone");
  assert.equal(exact(host).seq, base + 2n);
  assert.equal(exact(device).seq, base + 2n);
  await device.send('{"type":"ack","up_to_seq":9007199254740992}');
  await h.hibernate();
  const { socket: next } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone&after_seq=9007199254740992", "device-token", "protocol");
  assert.equal(exact(next).seq, base + 2n);
  assert.equal(exact(next).head_seq, base + 2n);
  for (const ack of ["18446744073709551616", "1e2", "1.0"]) {
    await next.send('{"type":"ack","up_to_seq":' + ack + '}');
    assert.equal(next.receive().code, "invalid_frame");
  }
  await next.send('{"type":"ack","up_to_seq":9007199254740993}');
  await h.hibernate();
  const { socket: last } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone&after_seq=9007199254740993", "device-token", "protocol");
  assert.deepEqual(exact(last), { type: "flush_complete", head_seq: base + 2n });
  assert.equal(ctx.runtime().store.list("envelope").length, 0);
});

test("uint64 allocation reaches its maximum once and cannot wrap", async t => {
  const { host, device, ctx } = await online(t);
  const max = 18446744073709551615n;
  await ctx.runtime().store.commit([["head", "device/phone", (max - 1n).toString()]]);
  await send(host, "last", "phone");
  assert.match(host.take().text, /"seq":18446744073709551615[,}]/);
  assert.match(device.take().text, /"seq":18446744073709551615[,}]/);
  await send(host, "overflow", "phone");
  assert.equal(host.receive().code, "store_error");
  assert.equal(device.frames.length, 0);
  assert.equal(ctx.runtime().store.get("head", "device/phone"), max.toString());
});

test("send exceptions close with 1013, retain earlier alarm and replay", async t => {
  const { h, host, device, ctx } = await online(t);
  t.mock.method(device.peer, "send", () => { throw new Error("injected transport failure"); });
  await send(host, "retained", "phone");
  assert.equal(host.receive().type, "accepted");
  assert.equal(host.receive().type, "device_offline");
  assert.deepEqual(device.take(), { code: 1013 });
  assert.ok(ctx.storage.alarm !== null && ctx.storage.alarm <= h.now + 60000, "earlier sweep remains armed");
  await h.hibernate();
  const { socket: next } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol");
  assert.equal(next.receive().envelope_id, "retained");
  assert.equal(next.receive().type, "flush_complete");
});

test("streamed HTTP body holds ordering until paired state and auth complete", async t => {
  const h = new Harness(t);
  const prefix = "/v1/hosts/hostaaaa";
  const created = await h.http(prefix + "/pair/create", { method: "POST", token: "host-secret" });
  const pairing_code = created.body.pairing_code;
  const entered = Promise.withResolvers(), release = Promise.withResolvers();
  const stream = new ReadableStream({
    async pull(controller) {
      entered.resolve();
      await release.promise;
      controller.enqueue(new TextEncoder().encode(JSON.stringify({ pairing_code, client_blob: "sealed" })));
      controller.close();
    },
  });
  const request = new Request("https://relay.test" + prefix + "/pair/redeem", {
    method: "POST", body: stream, duplex: "half",
  });
  const redeeming = h.ctx().runtime().fetch(request);
  await entered.promise;
  const rejecting = h.http(prefix + "/pair/reject", {
    method: "POST", token: "host-secret", body: { pairing_code },
  });
  release.resolve();
  assert.equal((await redeeming).status, 202);
  assert.equal((await rejecting).status, 200);
  const oversized = await h.http(prefix + "/pair/create", { method: "POST", token: "host-secret", body: "x".repeat(98305) });
  assert.equal(oversized.status, 400);
});

test("unchanged ACK and revoke avoid transactions; heartbeat has zero SQL reads or writes", async t => {
  const { h, host, device, ctx } = await online(t);
  const { transactions, syncs } = ctx.storage;
  const { reads, writes } = ctx.storage.sql;
  for (let i = 0; i < 2; i++) {
    assert.equal((await h.http("/v1/hosts/hostaaaa/slots/absent", { method: "DELETE", token: "host-secret" })).status, 204);
  }
  await host.send(JSON.stringify({ type: "ack", up_to_seq: 0 }));
  await host.send("ping");
  assert.equal(host.take().text, "pong");
  await device.send("ping");
  assert.equal(device.take().text, "pong");
  assert.equal(ctx.storage.transactions, transactions);
  assert.equal(ctx.storage.syncs, syncs);
  assert.equal(ctx.storage.sql.reads, reads);
  assert.equal(ctx.storage.sql.writes, writes);
});

test("ciphertext stays in SQLite across cold reload; replay is lazy and bounded by queue", async t => {
  const { h, host, device, ctx } = await online(t);
  await device.close();
  host.receive();
  const ciphertext = Buffer.alloc(65536, 97).toString("base64url");
  const changes = [["head", "device/phone", "280"]];
  for (let seq = 1; seq <= 280; seq++) {
    changes.push(["envelope", "device/phone/" + String(seq).padStart(20, "0"),
      { queue: "device/phone", slot_id: "phone", envelope_id: "large" + seq,
        seq: String(seq), at: h.now, ciphertext }]);
  }
  await ctx.runtime().store.commit(changes);
  const checkCache = () => {
    for (const row of ctx.runtime().store.rows.values()) {
      if (row.kind === "envelope") assert.ok(!Object.hasOwn(JSON.parse(row.value), "ciphertext"));
    }
  };
  checkCache();
  await h.hibernate();
  checkCache();
  const coldPages = ctx.storage.sql.queries.filter(q => q.sql.includes("WHERE (kind,id)>(?,?)"));
  assert.ok(coldPages.some(q => q.count === 256), "cold load fills the first metadata page");
  assert.ok(coldPages.some(q => q.args[0] === "envelope" && q.args[1] !== ""), "cold load continues past the metadata cursor");
  const store = ctx.runtime().store;
  const startReads = ctx.storage.sql.reads;
  const drain = store.drain("device/phone", 16n);
  assert.equal(ctx.storage.sql.reads, startReads, "creating iterator reads no payloads");
  assert.equal(drain.next().value.ciphertext, ciphertext);
  assert.equal(ctx.storage.sql.reads, startReads + 1);
  drain.return();
  const { socket } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone&after_seq=16", "device-token", "protocol");
  for (let seq = 17; seq <= 280; seq++) {
    assert.deepEqual(socket.receive(), { type: "envelope", seq, envelope_id: "large" + seq,
      ciphertext, created_at: new Date(h.now).toISOString().replace(".000Z", "Z") });
  }
  assert.deepEqual(socket.receive(), { type: "flush_complete", head_seq: 280 });
  const pages = ctx.storage.sql.queries.filter(q => q.sql.startsWith("SELECT id,value"));
  assert.ok(pages.length >= 3);
  assert.ok(pages.every(q => q.count <= 16));
  assert.ok(pages.filter(q => q.args[2] === "device/phone0").length >= 3);
  checkCache();
});

test("pair cleanup removes expired created, redeemed and approved rows; code lookup is indexed", async t => {
  const h = new Harness(t);
  const prefix = "/v1/hosts/hostaaaa";
  await h.pair();
  await h.http(prefix + "/pair/create", { method: "POST", token: "host-secret" });
  const created = await h.http(prefix + "/pair/create", { method: "POST", token: "host-secret" });
  await h.http(prefix + "/pair/redeem", { method: "POST",
    body: { pairing_code: created.body.pairing_code, client_blob: "sealed" } });
  const store = h.ctx().runtime().store;
  assert.equal(store.list("pair").length, 3);
  t.mock.method(store, "list", kind => {
    assert.notEqual(kind, "pair", "code lookup must not scan pairs");
    return [];
  });
  const pending = await h.http(prefix + "/pair/status?code=" + created.body.pairing_code);
  assert.equal(pending.status, 401);
  store.list.mock.restore();
  h.now += 900001;
  assert.equal((await h.http(prefix + "/pair/pending", { token: "host-secret" })).status, 200);
  assert.equal(store.list("pair").length, 0);
  await h.hibernate();
  assert.equal(h.ctx().runtime().store.list("pair").length, 0);
  assert.equal(h.ctx().runtime().store.list("slot").length, 1);
});

test("idle pair-only alarm survives hibernation and prunes unredeemed and unfetched pairs", async t => {
  const h = new Harness(t);
  const prefix = "/v1/hosts/hostaaaa";
  await h.http(prefix + "/pair/create", { method: "POST", token: "host-secret" });
  const firstExpiry = h.now + 900000;
  h.now += 1000;
  const created = await h.http(prefix + "/pair/create", { method: "POST", token: "host-secret" });
  await h.http(prefix + "/pair/redeem", { method: "POST",
    body: { pairing_code: created.body.pairing_code, client_blob: "sealed" } });
  await h.pair();
  const ctx = h.ctx();
  assert.equal(ctx.storage.alarm, firstExpiry, "later pairs do not postpone first expiry");
  assert.equal(ctx.runtime().devices.size, 0);
  await h.hibernate();
  h.now = firstExpiry;
  await h.sweep();
  assert.equal(ctx.runtime().store.list("pair").length, 2);
  assert.equal(ctx.storage.alarm, firstExpiry + 1000);
  h.now += 1000;
  await h.sweep();
  assert.equal(ctx.runtime().store.list("pair").length, 0);
  assert.equal(ctx.runtime().store.list("slot").length, 1);
  assert.equal(ctx.storage.alarm, null, "no idle polling after all pairs expire");
  await h.hibernate();
  assert.equal(ctx.runtime().store.list("pair").length, 0);
});

test("pair maintenance preserves an earlier device sweep and terminal fetch retains one trailing pair-only alarm", async t => {
  const { h, ctx } = await online(t);
  const sweepAt = ctx.storage.alarm;
  h.now += 1000;
  await h.http("/v1/hosts/hostaaaa/pair/create", { method: "POST", token: "host-secret" });
  assert.equal(ctx.storage.alarm, sweepAt);
  const isolated = new Harness(t);
  const { pairing_code, ticket } = await isolated.pair();
  assert.equal(isolated.ctx().storage.alarm, isolated.now + 900000);
  const status = await isolated.http("/v1/hosts/hostaaaa/pair/status?code=" + pairing_code, { token: ticket });
  assert.equal(status.status, 200);
  assert.ok(isolated.ctx().storage.alarm !== null && isolated.ctx().storage.alarm <= isolated.now + 900000);
  isolated.now = isolated.ctx().storage.alarm;
  await isolated.sweep();
  assert.equal(isolated.ctx().storage.alarm, null, "trailing alarm leaves no idle polling");
});

test("CORS availability, storage failures and health allocation", async t => {
  const h = new Harness(t);
  const headers = {
    "Access-Control-Allow-Origin": "*", "Access-Control-Allow-Methods": "GET, POST, OPTIONS",
    "Access-Control-Allow-Headers": "Content-Type, Authorization", "Access-Control-Max-Age": "86400",
  };
  const check = result => {
    for (const [key, value] of Object.entries(headers)) assert.equal(result.response.headers.get(key), value);
    assert.equal(result.response.headers.has("Access-Control-Allow-Credentials"), false);
  };
  for (const method of ["GET", "OPTIONS", "POST"]) {
    const result = await h.http("/v1/health", { method });
    assert.equal(result.status, { GET: 200, OPTIONS: 204, POST: 405 }[method]);
    check(result);
  }
  assert.deepEqual(h.routes, []);
  for (const route of ["redeem", "status"]) {
    const path = "/v1/hosts/hostaaaa/pair/" + route;
    const options = route === "redeem" ? { method: "POST", body: { pairing_code: "unknown", client_blob: "sealed" } } : {};
    h.env.HOST_TOKEN = "";
    const unavailable = await h.http(path, options);
    assert.equal(unavailable.status, 503);
    assert.equal(unavailable.body.error, "unconfigured");
    check(unavailable);
    const preflight = await h.http(path, { method: "OPTIONS" });
    assert.equal(preflight.status, 204);
    assert.equal(preflight.body, undefined);
    check(preflight);
    h.env.HOST_TOKEN = "host-secret";
    const store = h.ctx().runtime().store;
    t.mock.method(store, "get", () => { throw new Error("fixture read failure"); });
    const failed = await h.http(path, options);
    assert.equal(failed.status, 500);
    assert.equal(failed.body.error, "store_error");
    check(failed);
    store.get.mock.restore();
  }
});

test("expired pair tombstone returns 410 until the bounded grace ends", async t => {
  const h = new Harness(t);
  const prefix = "/v1/hosts/hostaaaa";
  const created = await h.http(prefix + "/pair/create", {method: "POST", token: "host-secret"});
  const code = created.body.pairing_code;
  const redeemed = await h.http(prefix + "/pair/redeem", {method: "POST", body: {pairing_code: code, client_blob: "sealed"}});
  h.now += 300000;
  await h.sweep();
  for (const route of ["status?code=" + code, "redeem", "approve"]) {
    const response = await h.http(prefix + "/pair/" + route, route.startsWith("status") ? {token: redeemed.body.redeem_ticket} : {
      method: "POST", token: route === "approve" ? "host-secret" : undefined,
      body: {pairing_code: code, client_blob: "sealed", slot_id: "phone", device_token_hash: "a".repeat(64), sealed_credentials: "sealed"}
    });
    assert.equal(response.status, 410, route);
  }
  await h.hibernate();
  h.now += 600000;
  await h.sweep();
  assert.equal((await h.http(prefix + "/pair/status?code=" + code)).status, 404);
  assert.equal(h.ctx().storage.alarm, null);
});
