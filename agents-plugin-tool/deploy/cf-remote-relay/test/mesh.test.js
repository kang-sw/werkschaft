import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Harness, VectorRunner } from "./harness.js";
import { RelayStore } from "../src/store.js";

const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoterelay/testdata/protocol_vectors_v2.json", import.meta.url)));
const timeout = process.env.CI && !["false", "0"].includes(process.env.CI) ? 45000 : 15000;
const frame = (id = "message", dst = "host-two") => ({ type: "send", dst_host: dst, envelope_id: id, ciphertext: "AQ" });
const send = (socket, value = frame()) => socket.send(JSON.stringify(value));

async function setup(t, { online = true } = {}) {
  const h = new Harness(t, vectors.initial_time, vectors.config);
  const runner = new VectorRunner(h, vectors.variables, vectors.keys);
  const signed = (record, key = "root") => runner.expand({ $sign: { key, record } });
  const post = (record, route = "certs", key = "root") => h.http("/v1/account/" + route, { method: "POST", body: signed(record, key) });
  const result = await h.http("/v1/account/bootstrap", { method: "POST", token: "bootstrap-secret",
    body: { root_pub: runner.publicKey("root", "ed25519"), host_cert: signed("${a_root}") } });
  assert.equal(result.status, 201);
  runner.vars.a_id = result.body.record_id;
  runner.vars.a_hash = result.body.head.hash;
  assert.equal((await post("${b_root}")).status, 201);
  const connect = async (token = "a-token", path = "/v1/mesh/ws") => {
    const result = await h.connect(path, token);
    assert.equal(result.response.status, 101);
    return result.socket;
  };
  const a = await connect();
  assert.deepEqual(a.receive(), { type: "flush_complete", heads: {} });
  const b = online ? await connect("b-token") : null;
  if (b) assert.deepEqual(b.receive(), { type: "flush_complete", heads: {} });
  const pause = (seq = 1, paused = true) => post({ v: 1, type: "mesh_pause", account_id: { $account_id: "root" },
    pause_seq: seq, paused, issuer: "cert:${a_id}" }, "mesh-pause", "a");
  return { h, runner, a, b, connect, post, pause };
}

test("concurrent opposite sends and retained retries commit once without cross-object deadlock", { timeout }, async t => {
  const { h, a, b } = await setup(t);
  await Promise.all([send(a), send(b, frame("reverse", "host-one"))]);
  assert.deepEqual([a.receive().type, a.receive().type].sort(), ["accepted", "envelope"]);
  assert.deepEqual([b.receive().type, b.receive().type].sort(), ["accepted", "envelope"]);
  await Promise.all(Array.from({ length: 6 }, () => send(a)));
  for (let i = 0; i < 6; i++) assert.deepEqual(a.receive(), { type: "accepted", envelope_id: "message", dst_host: "host-two", seq: 1 });
  assert.equal(b.frames.length, 0, "retained duplicate has no second delivery");
  await send(b, { type: "ack", src_host: "host-one", up_to_seq: 9007199254740991 });
  await send(a);
  assert.equal(a.receive().seq, 2);
  assert.equal(b.receive().seq, 2, "ACK beyond head does not change allocation");
  assert.equal(h.ctx("host-two").runtime().store.get("mesh-head", "host-one"), 2);
});

test("mesh authentication, invalid sends, dedupe and ping read only cached metadata", async t => {
  const { h, a, b, connect } = await setup(t);
  const contexts = h.allContexts(), reads = contexts.map(ctx => ctx.storage.sql.reads);
  await send(a);
  a.receive(); b.receive();
  await send(a);
  a.receive();
  await send(a, { ...frame(), ciphertext: "A" });
  assert.equal(a.receive().code, "invalid_ciphertext");
  await a.send("ping");
  assert.equal(a.take().text, "pong");
  assert.deepEqual(contexts.map(ctx => ctx.storage.sql.reads), reads, "no SQL reads for auth or sends");
  const store = h.ctx("host-two").runtime().store;
  assert.equal(Object.hasOwn(store.list("mesh-envelope")[0].value, "ciphertext"), false);
  assert.equal(store.list("envelope").length, 0, "mesh never enters legacy queues");
  const replacement = await connect();
  assert.deepEqual(a.take(), { code: 1000 });
  assert.equal(replacement.receive().type, "flush_complete");
});

test("acceptance and live delivery wait for destination durability", { timeout }, async t => {
  const { h, a, b } = await setup(t);
  const storage = h.ctx("host-two").storage, entered = Promise.withResolvers(), release = Promise.withResolvers();
  t.after(() => release.resolve());
  const sync = storage.sync.bind(storage);
  t.mock.method(storage, "sync", async () => { entered.resolve(); await release.promise; await sync(); });
  const sending = send(a);
  await entered.promise;
  assert.equal(a.frames.length, 0);
  assert.equal(b.frames.length, 0);
  assert.equal(h.ctx("host-two").runtime().store.list("mesh-envelope").length, 0, "cache publishes after durability");
  release.resolve();
  await sending;
  assert.equal(a.receive().type, "accepted");
  assert.equal(b.receive().type, "envelope");
});

test("SQL failure rolls back mesh head, bucket and envelope without publishing acceptance", async t => {
  const { h, a, b } = await setup(t);
  const ctx = h.ctx("host-two"), before = structuredClone(ctx.storage.sql.tables);
  ctx.storage.sql.failAfter = 1;
  await send(a);
  assert.deepEqual(a.receive(), { type: "error", code: "store_error", envelope_id: "message", dst_host: "host-two" });
  assert.equal(b.frames.length, 0);
  assert.deepEqual(ctx.storage.sql.tables, before);
  await send(a);
  assert.equal(a.receive().seq, 1);
  assert.equal(b.receive().seq, 1);
});

test("lost receipt forwarding cannot suppress live delivery or create a duplicate", async t => {
  const { h, a, b } = await setup(t);
  const source = h.ctx("host-one").runtime(), fetch = source.fetch.bind(source);
  let failing = true;
  t.mock.method(source, "fetch", request => new URL(request.url).pathname === "/__internal/mesh-receipt" && failing
    ? new Response(null, { status: 503 }) : fetch(request));
  await send(a);
  assert.equal(a.receive().code, "store_error");
  assert.equal(b.receive().seq, 1, "committed new envelope is delivered despite a lost receipt");
  failing = false;
  await send(a);
  assert.equal(a.receive().seq, 1);
  assert.equal(b.frames.length, 0);
});

test("pending send cannot deadlock a pause; no send passes the published pause", { timeout }, async t => {
  const { h, a, b, pause, post, connect } = await setup(t);
  assert.equal((await post("${safe_a}", "certs", "a")).status, 201);
  const c = await connect("safe-token"); c.receive();
  const destination = h.ctx("host-two").runtime(), storage = h.ctx("host-two").storage;
  const entered = Promise.withResolvers(), release = Promise.withResolvers(), effectEntered = Promise.withResolvers();
  t.after(() => release.resolve());
  const sync = storage.sync.bind(storage), fetch = destination.fetch.bind(destination);
  let first = true;
  t.mock.method(storage, "sync", async () => {
    if (first) { first = false; entered.resolve(); await release.promise; }
    return sync();
  });
  t.mock.method(destination, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/mesh-effect") effectEntered.resolve();
    return fetch(request);
  });
  const sending = send(a);
  await entered.promise;
  const pausing = pause();
  await effectEntered.promise;
  await send(c, frame("blocked", "host-one"));
  assert.equal(c.receive().code, "mesh_paused");
  release.resolve();
  await sending;
  assert.equal((await pausing).status, 201);
  const sourceFrames = [a.receive(), a.receive()];
  assert.deepEqual(sourceFrames.map(frame => frame.type), ["accepted", "mesh_paused"]);
  assert.deepEqual([b.receive().type, b.receive().type], ["envelope", "mesh_paused"]);
  assert.equal(destination.store.list("mesh-envelope").length, 0);
});

test("reconnect replay and following live delivery stay ordered across a durability gate", { timeout }, async t => {
  const { h, a, connect } = await setup(t, { online: false });
  const destination = h.env.RELAY_DO.get(h.env.RELAY_DO.idFromName("host-two"));
  // Instantiate the destination before holding its first send commit.
  await destination.fetch(new Request("https://relay.internal/unused"));
  const storage = h.ctx("host-two").storage, entered = Promise.withResolvers(), release = Promise.withResolvers();
  t.after(() => release.resolve());
  const sync = storage.sync.bind(storage);
  let first = true;
  t.mock.method(storage, "sync", async () => {
    if (first) { first = false; entered.resolve(); await release.promise; }
    return sync();
  });
  const sending = send(a, frame("before"));
  await entered.promise;
  const connecting = connect("b-token");
  release.resolve();
  await sending;
  a.receive();
  const b = await connecting;
  await send(a, frame("after"));
  a.receive();
  assert.equal(b.receive().envelope_id, "before");
  assert.equal(b.receive().type, "flush_complete");
  assert.equal(b.receive().envelope_id, "after");
});

test("uncertain mesh commit fails closed until reopen; retained retry never delivers twice", async t => {
  const { h, a, b, connect } = await setup(t);
  h.ctx("host-two").storage.failSync = true;
  await send(a);
  assert.equal(a.receive().code, "store_error");
  assert.equal(b.frames.length, 0);
  assert.equal(h.ctx("host-two").runtime().store.failed, true);
  await h.reopen();
  const reopenedB = await connect("b-token"), reopenedA = await connect();
  assert.equal(reopenedB.receive().seq, 1);
  assert.equal(reopenedB.receive().type, "flush_complete");
  reopenedA.receive();
  await send(reopenedA);
  assert.equal(reopenedA.receive().seq, 1);
  assert.equal(reopenedB.frames.length, 0);
});

test("mesh attachments survive eviction; pause purges every inbox before any notification", async t => {
  const { h, a, b, pause } = await setup(t);
  await Promise.all([send(a), send(b, frame("reverse", "host-one"))]);
  a.frames.length = 0; b.frames.length = 0;
  await h.hibernate();
  for (const ctx of h.contexts.values()) {
    const relay = ctx.runtime(), fetch = relay.fetch.bind(relay);
    t.mock.method(relay, "fetch", request => {
      if (new URL(request.url).pathname === "/__internal/mesh-notify") {
        for (const target of h.contexts.values()) assert.equal(target.runtime().store.list("mesh-envelope").length, 0);
      }
      return fetch(request);
    });
  }
  assert.equal((await pause()).status, 201);
  assert.equal(a.receive().type, "mesh_paused");
  assert.equal(b.receive().type, "mesh_paused");
  assert.equal((await pause()).status, 200);
  assert.equal(a.frames.length, 0, "idempotent post does not rebroadcast");
  assert.equal((await pause(2, false)).status, 201);
  assert.equal(a.receive().type, "mesh_resumed");
  assert.equal(b.receive().type, "mesh_resumed");
  await send(a);
  assert.equal(a.receive().seq, 2);
  assert.equal(b.receive().seq, 2);
});

test("interrupted pause fanout persists; ordered retry purges before resume and retains watermarks", async t => {
  const { h, a, b, pause, connect } = await setup(t);
  await send(a); a.receive(); b.receive();
  const target = h.ctx("host-two").runtime(), fetch = target.fetch.bind(target);
  let failing = true;
  t.mock.method(target, "fetch", request => new URL(request.url).pathname === "/__internal/mesh-effect" && failing
    ? new Response(null, { status: 503 }) : fetch(request));
  assert.equal((await pause()).status, 500);
  assert.equal(a.frames.length, 0, "a partial purge is never announced");
  assert.equal(h.accountContext().runtime().store.list("mesh-effect").length, 2);
  failing = false;
  assert.equal((await pause(2, false)).status, 201);
  assert.deepEqual([a.receive().type, a.receive().type], ["mesh_paused", "mesh_resumed"]);
  assert.deepEqual([b.receive().type, b.receive().type], ["mesh_paused", "mesh_resumed"]);
  assert.equal(h.accountContext().runtime().store.list("mesh-effect").length, 0);
  await b.close();
  const reopened = await connect("b-token");
  assert.equal(reopened.receive().type, "mesh_resumed");
  assert.deepEqual(reopened.receive(), { type: "flush_complete", heads: { "host-one": 1 } });
});

test("failed pause transaction preserves old pause and every inbox", async t => {
  const { h, a, b, pause } = await setup(t);
  await send(a); a.receive(); b.receive();
  const ctx = h.accountContext(), before = structuredClone(ctx.storage.sql.tables);
  ctx.storage.sql.failAfter = 1;
  assert.equal((await pause()).status, 500);
  assert.deepEqual(ctx.storage.sql.tables, before);
  assert.equal((await h.http("/v1/account/mesh-pause", { token: "a-token" })).body.pause, null);
  assert.equal(h.ctx("host-two").runtime().store.list("mesh-envelope").length, 1);
  assert.equal(a.frames.length, 0);
  assert.equal(b.frames.length, 0);
});

test("pause survives uncertain directory durability and outbox retry after eviction", async t => {
  const { h, a, b, pause } = await setup(t);
  await send(a); a.receive(); b.receive();
  h.accountContext().storage.failSync = true;
  assert.equal((await pause()).status, 500);
  await send(a, frame("blocked"));
  assert.equal(a.receive().code, "store_error");
  await h.hibernate();
  h.now += 60000;
  await h.sweep();
  assert.equal(a.receive().type, "mesh_paused");
  assert.equal(b.receive().type, "mesh_paused");
  assert.equal(h.ctx("host-two").runtime().store.list("mesh-envelope").length, 0);
  assert.equal(h.accountContext().runtime().store.list("mesh-effect").length, 0);
  assert.equal(h.accountContext().storage.alarm, null);
});

test("interrupted invalidation close recovers from durable marker without losing a later queue", async t => {
  const { h, a, b, post } = await setup(t);
  await send(a); a.receive(); b.receive();
  const relay = h.ctx("host-one").runtime(), detach = relay.detach.bind(relay);
  t.mock.method(relay, "detach", () => { throw new Error("interrupted close"); });
  assert.equal((await post("${retire_a}", "revocations")).status, 500);
  assert.equal(relay.store.get("mesh-effect", "applied").pending, true);
  relay.detach = detach;
  await h.hibernate();
  await h.ctx("host-one").runtime().tail;
  assert.deepEqual(a.take(), { code: 4001 });
  h.now += 60000;
  await h.sweep();
  assert.equal(h.ctx("host-two").runtime().store.list("mesh-envelope").length, 0);
});

test("legacy store reopening and unrelated writes preserve mesh records (T0)", async t => {
  const { h, a, b, pause, connect } = await setup(t);
  await send(a); a.receive(); b.receive();
  const ctx = h.ctx("host-two"), legacy = new RelayStore(ctx.storage);
  await legacy.commit([["slot", "guest", { hash: "0".repeat(64) }]]);
  const account = new RelayStore(h.accountContext().storage);
  await account.commit([["host", "legacy-host", true]]);
  await h.reopen();
  const reopened = await connect("b-token");
  assert.equal(reopened.receive().seq, 1);
  assert.equal(reopened.receive().type, "flush_complete");
  assert.equal((await pause()).status, 201);
  const oldAccount = new RelayStore(h.accountContext().storage);
  await oldAccount.commit([["host", "legacy-host-2", true]]);
  await h.reopen();
  const result = await h.http("/v1/account/mesh-pause", { token: "a-token" });
  assert.equal(result.body.pause.record.pause_seq, 1);
});

test("cap, ordered paged replay and expiry retain per-source watermarks across eviction", { timeout: 120000 }, async t => {
  const { h, a, connect } = await setup(t, { online: false });
  for (let i = 1; i <= 1002; i++) {
    h.now += 1000;
    await send(a, frame("e-" + i));
    assert.equal(a.receive().seq, i);
  }
  const ctx = h.ctx("host-two");
  assert.equal(ctx.runtime().store.list("mesh-envelope").length, 1000);
  await h.hibernate();
  const socket = await connect("b-token", "/v1/mesh/ws?after=host-one:1");
  assert.deepEqual(socket.receive(), { type: "gap_detected", src_host: "host-one", earliest_seq: 3 });
  for (let seq = 3; seq <= 1002; seq++) assert.equal(socket.receive().seq, seq);
  assert.deepEqual(socket.receive(), { type: "flush_complete", heads: { "host-one": 1002 } });
  const pages = ctx.storage.sql.queries.filter(query => query.sql.includes("WHERE kind=? AND id>?"));
  assert.ok(pages.length >= 63);
  assert.ok(pages.every(page => page.count <= 16));
  h.now += 7 * 86400000;
  await h.sweep();
  assert.equal(ctx.runtime().store.list("mesh-envelope").length, 0);
  assert.equal(ctx.runtime().store.get("mesh-head", "host-one"), 1002);
  assert.equal(ctx.storage.alarm, null);
  await send(a, frame("e-1002"));
  assert.equal(a.receive().seq, 1003, "expired retained dedupe allocates a fresh seq");
  assert.equal(socket.receive().seq, 1003, "idle mesh sockets have no presence sweep");
});

test("mesh errors echo supplied strings; malformed ACK integers and binary frames follow v1 rules", async t => {
  const { a, connect } = await setup(t);
  for (const text of ['{"type":"ack","src_host":"host-two","up_to_seq":1e0}',
    '{"type":"ack","src_host":"host-two","up_to_seq":-0}',
    '{"type":"ack","src_host":"host-two","up_to_seq":9007199254740992}',
    '{"type":"send","dst_host":"","envelope_id":"","ciphertext":"AQ"}']) {
    await a.send(text);
    const result = a.receive();
    assert.equal(result.type, "error");
    if (text.includes('"type":"send"')) assert.deepEqual(result, { type: "error", code: "invalid_envelope_id", envelope_id: "", dst_host: "" });
    else assert.equal(result.code, "invalid_frame");
  }
  await a.send(new Uint8Array(1).buffer);
  assert.deepEqual(a.take(), { code: 1003 });
  const replacement = await connect(); replacement.receive();
  await replacement.send("x".repeat(96 * 1024 + 1));
  assert.deepEqual(replacement.take(), { code: 1009 });
});

test("new internal mesh routes stay unreachable from public routing", async t => {
  const h = new Harness(t);
  for (const path of ["mesh-ws", "mesh-state", "mesh-send", "mesh-effect", "mesh-notify", "mesh-receipt"]) {
    for (const prefix of ["/", "/v1/hosts/host-one/"]) {
      assert.equal((await h.request(prefix + "__internal/" + path, { method: "POST", body: {} })).status, 404);
    }
  }
  assert.equal(h.contexts.size, 0);
  assert.equal(h.directoryContext, undefined);
});
