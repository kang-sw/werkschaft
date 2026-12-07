import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Harness, VectorRunner } from "./harness.js";

const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoterelay/testdata/protocol_vectors_v2.json", import.meta.url)));
async function setup(t, config = {}) {
  const h = new Harness(t, vectors.initial_time, { ...vectors.config, ...config });
  const runner = new VectorRunner(h, vectors.variables, vectors.keys);
  const signed = (record, key = "root") => runner.expand({ $sign: { key, record } });
  const result = await h.http("/v1/account/bootstrap", { method: "POST", token: "bootstrap-secret",
    body: { root_pub: runner.expand({ $ed25519_pub: "root" }), host_cert: signed("${a_root}") } });
  assert.equal(result.status, 201);
  runner.vars.a_id = result.body.record_id;
  const post = (record, route = "certs", key = "root") => h.http("/v1/account/" + route,
    { method: "POST", body: signed(record, key) });
  const headers = (path, nonce = "nonce-0123456789abcdef") => runner.expand({
    $device_auth: { key: "h", method: "GET", path, ts: Math.floor(h.now / 1000), nonce },
  });
  return { h, runner, post, headers };
}

test("device nonce check and durable record are atomic; failed writes never serve reads", async t => {
  const { h, post, headers } = await setup(t);
  assert.equal((await post("${h_root}")).status, 201);
  const path = "/v1/account/roster";
  const auth = headers(path);
  const results = await Promise.all([h.http(path, { headers: auth }), h.http(path, { headers: auth })]);
  assert.deepEqual(results.map(r => r.status).sort(), [200, 401]);
  assert.equal(results.find(r => r.status === 401).body.error, "replayed_request");
  const directory = h.accountContext().runtime();
  assert.equal(directory.store.list("nonce").length, 1);
  const retryAuth = headers(path, "other-0123456789abcdef");
  h.accountContext().storage.sql.failAfter = 0;
  const failed = await h.http(path, { headers: retryAuth });
  assert.deepEqual([failed.status, failed.body], [500, { error: "store_error" }]);
  assert.equal(directory.store.list("nonce").length, 1, "failed SQL rolled back nonce");
  assert.equal((await h.http(path, { headers: retryAuth })).status, 200, "failed read leaves nonce usable");
  await h.reopen();
  assert.equal((await h.http(path, { headers: retryAuth })).body.error, "replayed_request");
});

test("invalid queries do not consume device nonces", async t => {
  const { h, post, headers } = await setup(t);
  assert.equal((await post("${h_root}")).status, 201);
  const invalid = "/v1/account/roster?after_seq=-1";
  assert.equal((await h.http(invalid, { headers: headers(invalid) })).status, 400);
  assert.equal(h.accountContext().runtime().store.list("nonce").length, 0);
  const path = "/v1/account/roster";
  assert.equal((await h.http(path, { headers: headers(path) })).status, 200);
});

test("directory alarm prunes nonce and enrollment expiry across eviction without idle polling", async t => {
  const { h, post, runner, headers } = await setup(t);
  assert.equal((await post("${h_root}")).status, 201);
  const cert = runner.expand("${b_root}");
  const body = { account_id: cert.account_id, host_id: cert.subject_id, host_label: cert.label,
    x25519_pub: cert.x25519_pub, ed25519_pub: cert.ed25519_pub, token_hash: cert.token_hash };
  assert.equal((await h.http("/v1/account/enroll", { method: "POST", body })).status, 202);
  assert.equal((await h.http("/v1/account/roster", { headers: headers("/v1/account/roster") })).status, 200);
  const ctx = h.accountContext();
  assert.equal(ctx.storage.alarm, h.now + 300000);
  await h.hibernate();
  h.now += 300000;
  await h.sweep();
  assert.equal(ctx.runtime().store.list("nonce").length, 0);
  assert.equal(ctx.runtime().store.list("enrollment").length, 1);
  assert.equal(ctx.storage.alarm, h.now + 300000);
  await h.hibernate();
  h.now += 300000;
  await h.sweep();
  assert.equal(ctx.runtime().store.list("enrollment").length, 0);
  assert.equal(ctx.storage.alarm, null);
});

test("failed append rolls back log and cleanup outbox together", async t => {
  const { h, post } = await setup(t);
  const ctx = h.accountContext();
  const before = structuredClone(ctx.storage.sql.tables);
  ctx.storage.sql.failAfter = 1; // Entry succeeds, its cleanup effect fails.
  const failed = await post("${retire_a}", "revocations");
  assert.deepEqual([failed.status, failed.body], [500, { error: "store_error" }]);
  assert.deepEqual(ctx.storage.sql.tables, before);
  assert.equal(ctx.runtime().roster.head().seq, 1);
  assert.equal((await h.http("/v1/hosts/host-one/slots", { token: "a-token" })).status, 200);
  await h.hibernate();
  assert.equal((await h.http("/v1/account/roster", { token: "a-token" })).body.head.seq, 1);
});

test("uncertain append durability fails closed until reload reconstructs the committed roster", async t => {
  const { h, post } = await setup(t);
  const ctx = h.accountContext();
  ctx.storage.failSync = true;
  const failed = await post("${retire_a}", "revocations");
  assert.deepEqual([failed.status, failed.body], [500, { error: "store_error" }]);
  assert.equal(ctx.runtime().store.failed, true);
  assert.equal((await h.http("/v1/hosts/host-one/slots", { token: "a-token" })).status, 500);
  assert.equal((await h.http("/v1/account/roster", { token: "a-token" })).status, 500);
  await h.hibernate();
  const result = await h.http("/v1/hosts/host-one/slots", { token: "a-token" });
  assert.deepEqual([result.status, result.body], [503, { error: "unconfigured" }]);
  assert.equal(ctx.runtime().roster.head().seq, 2);
  await h.sweep();
  assert.equal(ctx.runtime().store.list("effect").length, 0);
});

test("relay recovers a commit-to-close interruption; duplicate effects preserve reissued slots", async t => {
  const { h, runner } = await setup(t);
  const path = "/v1/hosts/host-one";
  const body = { slot_id: "guest", slot_token_hash: runner.expand({ $sha256: "guest-token" }) };
  assert.equal((await h.http(path + "/slots/import", { method: "POST", token: "a-token", body })).status, 201);
  const { socket } = await h.connect(path + "/ws/host", "a-token");
  socket.receive();
  const ctx = h.ctx("host-one"), relay = ctx.runtime();
  const detach = relay.detach.bind(relay);
  t.mock.method(relay, "detach", () => { throw new Error("interrupted before socket close"); });
  const effect = { seq: 2, all: true, slots: [] };
  const request = () => new Request("https://relay.internal/__internal/account-effects", {
    method: "POST", body: JSON.stringify(effect),
  });
  assert.equal((await relay.fetch(request())).status, 500);
  assert.equal(relay.store.list("slot").length, 0);
  assert.equal(relay.store.get("account-effect", "applied").pending, true);
  assert.equal(socket.frames.length, 0);
  relay.detach = detach;
  await h.hibernate();
  await ctx.runtime().tail;
  assert.deepEqual(socket.take(), { code: 4001 });
  assert.equal(ctx.runtime().store.get("account-effect", "applied").pending, false);
  assert.equal((await h.http(path + "/slots/import", { method: "POST", token: "a-token", body })).status, 201);
  assert.equal((await ctx.runtime().fetch(request())).status, 204);
  assert.equal(ctx.runtime().store.list("slot").length, 1, "late retry does not purge the replacement slot");
});

test("device cleanup reaches authenticated legacy hosts; anonymous IDs do not grow the fanout set", async t => {
  const { h, runner, post } = await setup(t, { host_token: "host-secret" });
  assert.equal((await post("${h_root}")).status, 201);
  const slot = runner.expand("${grant_0}").slot_id;
  assert.equal((await h.http("/v1/hosts/legacy-host/slots/import", {
    method: "POST", token: "host-secret", body: { slot_id: slot, slot_token_hash: runner.expand({ $sha256: "slot-token" }) },
  })).status, 201);
  const { socket } = await h.connect("/v1/hosts/legacy-host/ws/device?slot=" + slot, "slot-token", "protocol");
  socket.receive();
  await socket.send(JSON.stringify({ type: "send", envelope_id: "queued", ciphertext: "AQ" }));
  socket.receive();
  const failed = await h.http("/v1/hosts/anonymous/slots");
  assert.equal(failed.status, 401);
  assert.deepEqual(h.accountContext().runtime().store.list("host").map(row => row.id), ["legacy-host"]);
  assert.equal((await post("${retire_h}", "revocations")).status, 201);
  assert.deepEqual(socket.take(), { code: 4001 });
  const store = h.ctx("legacy-host").runtime().store;
  assert.equal(store.list("slot").length, 0);
  assert.equal(store.list("envelope").length, 0);
  assert.equal(store.get("head", "host"), "1", "cleanup preserves sequence watermark");
});

test("directory reads stay in memory and established relay frames make no directory calls", async t => {
  const { h, runner } = await setup(t);
  const ctx = h.accountContext(), before = { reads: ctx.storage.sql.reads, writes: ctx.storage.sql.writes };
  assert.equal((await h.http("/v1/account/roster", { token: "a-token" })).status, 200);
  assert.deepEqual({ reads: ctx.storage.sql.reads, writes: ctx.storage.sql.writes }, before);
  const prefix = "/v1/hosts/host-one";
  assert.equal((await h.http(prefix + "/slots/import", { method: "POST", token: "a-token",
    body: { slot_id: "guest", slot_token_hash: runner.expand({ $sha256: "slot-token" }) } })).status, 201);
  const { socket: host } = await h.connect(prefix + "/ws/host", "a-token");
  host.receive();
  const { socket: device } = await h.connect(prefix + "/ws/device?slot=guest", "slot-token", "protocol");
  device.receive();
  host.receive();
  t.mock.method(h.env.ACCOUNT_DIR, "get", () => { throw new Error("per-frame directory call"); });
  await host.send(JSON.stringify({ type: "send", slot_id: "guest", envelope_id: "message", ciphertext: "AQ" }));
  assert.equal(host.receive().type, "accepted");
  assert.equal(device.receive().type, "envelope");
  await device.send("ping");
  assert.equal(device.take().text, "pong");
});

test("in-flight host authentication cannot deadlock revocation fanout or register a revoked socket", {
  timeout: process.env.CI && process.env.CI !== "false" && process.env.CI !== "0" ? 45000 : 15000,
}, async t => {
  const { h, post } = await setup(t);
  const { socket } = await h.connect("/v1/hosts/host-one/ws/host", "a-token");
  socket.receive();
  const entered = Promise.withResolvers(), release = Promise.withResolvers(), effectEntered = Promise.withResolvers();
  t.after(() => release.resolve());
  const digest = crypto.subtle.digest.bind(crypto.subtle);
  let first = true;
  t.mock.method(crypto.subtle, "digest", async (...args) => {
    if (first) { first = false; entered.resolve(); await release.promise; }
    return digest(...args);
  });
  const relay = h.ctx("host-one").runtime(), fetch = relay.fetch.bind(relay);
  t.mock.method(relay, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/account-effects") effectEntered.resolve();
    return fetch(request);
  });
  const reading = h.http("/v1/hosts/host-one/slots", { token: "a-token" });
  await entered.promise;
  const revoking = post("${retire_a}", "revocations");
  await effectEntered.promise; // Directory owns its queue and is waiting on relay.
  release.resolve();
  assert.equal((await reading).status, 503);
  assert.equal((await revoking).status, 201);
  assert.deepEqual(socket.take(), { code: 4001 });
});

test("reads never postpone cleanup retry alarms and later effects cannot overtake a failed one", async t => {
  const { h } = await setup(t);
  await h.http("/v1/hosts/host-one/slots", { token: "a-token" });
  const directory = h.accountContext().runtime(), relay = h.ctx("host-one").runtime();
  const first = { host: "host-one", seq: 2, all: true, slots: [] };
  const second = { host: "host-one", seq: 3, all: false, slots: ["other"] };
  await directory.store.commit([["effect", "0000000000000002/host-one", first],
    ["effect", "0000000000000003/host-one", second]]);
  await directory.updateAlarm();
  const at = h.accountContext().storage.alarm, attempts = [];
  const fetch = relay.fetch.bind(relay);
  let failing = true;
  t.mock.method(relay, "fetch", async request => {
    if (new URL(request.url).pathname !== "/__internal/account-effects") return fetch(request);
    const effect = await request.clone().json();
    attempts.push(effect.seq);
    if (failing) return new Response(null, { status: 503 });
    return fetch(request);
  });
  await directory.serial(() => directory.deliverEffects());
  assert.deepEqual(attempts, [2], "one host's later cleanup stays ordered behind its failed effect");
  h.now += 30000;
  assert.equal((await h.http("/v1/account/roster", { token: "a-token" })).status, 200);
  assert.equal(h.accountContext().storage.alarm, at);
  failing = false;
  h.now = at;
  await h.sweep();
  assert.deepEqual(attempts, [2, 2, 3]);
  assert.equal(directory.store.list("effect").length, 0);
  assert.equal(h.accountContext().storage.alarm, null);
});

test("device reads write only their durable nonce; alarms batch expiry and replay remains blocked after wake", async t => {
  const { h, post, headers } = await setup(t);
  assert.equal((await post("\${h_root}")).status, 201);
  const path = "/v1/account/roster", ctx = h.accountContext();
  const old = headers(path);
  assert.equal((await h.http(path, { headers: old })).status, 200);
  const alarms = ctx.storage.alarmWrites;
  h.now += 1000;
  const fresh = headers(path, "second-0123456789abcdef");
  const writes = ctx.storage.sql.writes;
  assert.equal((await h.http(path, { headers: fresh })).status, 200);
  assert.equal(ctx.storage.sql.writes - writes, 1, "one insert, no cleanup writes");
  assert.equal(ctx.storage.alarmWrites, alarms, "already armed alarm is retained");
  await h.hibernate();
  assert.equal((await h.http(path, { headers: fresh })).body.error, "replayed_request");
  h.now += 300000;
  const before = ctx.storage.sql.writes;
  assert.equal((await h.http(path, { headers: headers(path, "third-0123456789abcdef") })).status, 200);
  assert.equal(ctx.storage.sql.writes - before, 1, "expired unrelated nonces wait for the alarm");
  assert.equal(ctx.runtime().store.list("nonce").length, 3);
  await h.sweep();
  assert.equal(ctx.runtime().store.list("nonce").length, 1);
});
