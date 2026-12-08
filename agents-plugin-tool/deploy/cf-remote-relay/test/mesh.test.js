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
  for (const path of ["mesh-ws", "mesh-state", "mesh-send", "mesh-effect", "mesh-notify", "mesh-receipt", "mesh-invalidate"]) {
    for (const prefix of ["/", "/v1/hosts/host-one/"]) {
      assert.equal((await h.request(prefix + "__internal/" + path, { method: "POST", body: {} })).status, 404);
    }
  }
  assert.equal(h.contexts.size, 0);
  assert.equal(h.directoryContext, undefined);
});

test("known sends hit clean RAM meshSnapshot cache, persist buckets, and expire at 60s TTL", async t => {
  const { h, a } = await setup(t, { online: false });
  const dir = h.accountContext().runtime(), dirFetch = dir.fetch.bind(dir);
  let meshStateFetches = 0;
  t.mock.method(dir, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/mesh-state") meshStateFetches++;
    return dirFetch(request);
  });
  for (let i = 1; i <= 4; i++) {
    await send(a, frame("k-" + i));
    assert.equal(a.receive().seq, i);
  }
  assert.equal(meshStateFetches, 1, "first send warms cache; subsequent known sends make zero directory calls");
  const relayTwo = h.ctx("host-two").runtime();
  assert.equal(Object.hasOwn(relayTwo.meshState.state, "host"), false);
  assert.ok(relayTwo.store.get("bucket", "mesh/host-one"), "rate-limit bucket stays persisted");

  h.now += 59000;
  await send(a, frame("k-5"));
  assert.equal(a.receive().seq, 5);
  assert.equal(meshStateFetches, 1, "cache remains valid before 60s TTL");

  h.now += 1000;
  await send(a, frame("k-6"));
  assert.equal(a.receive().seq, 6);
  assert.equal(meshStateFetches, 2, "cache expires at 60s TTL");
  await send(a, frame("k-7"));
  assert.equal(a.receive().seq, 7);
  assert.equal(meshStateFetches, 2, "refreshed cache serves following send");

  await h.hibernate();
  assert.ok(h.ctx("host-two").runtime().store.get("bucket", "mesh/host-one"), "bucket survives hibernation");
});

test("upgrade bypasses cache for token auth and never leaks auth across sends", async t => {
  const { h, a, connect } = await setup(t, { online: false });
  await send(a, frame("warm-1"));
  assert.equal(a.receive().seq, 1);
  const dir = h.accountContext().runtime(), dirFetch = dir.fetch.bind(dir);
  let meshStateFetches = 0;
  t.mock.method(dir, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/mesh-state") meshStateFetches++;
    return dirFetch(request);
  });
  const badPublic = await h.connect("/v1/mesh/ws", "wrong-token");
  assert.equal(badPublic.response.status, 401);
  assert.equal(meshStateFetches, 1);

  const relayTwo = h.ctx("host-two").runtime();
  const badInternal = await relayTwo.fetch(new Request("https://relay.internal/__internal/mesh-ws", {
    method: "GET",
    headers: {
      Upgrade: "websocket",
      "X-WS-Mesh-Host": "host-two",
      "Sec-WebSocket-Protocol": "ws-remote-relay.v1, ws-auth." + Buffer.from("wrong-token").toString("base64url"),
    },
  }));
  assert.equal(badInternal.status, 401);
  assert.equal(meshStateFetches, 2, "upgrade always verifies token against directory");

  const b = await connect("b-token");
  assert.equal(b.receive().seq, 1);
  assert.equal(b.receive().type, "flush_complete");
  assert.equal(meshStateFetches, 4, "forwardMesh + upgrade both verify token");
  assert.equal(Object.hasOwn(relayTwo.meshState.state, "host"), false);

  const badAfterUpgrade = await relayTwo.fetch(new Request("https://relay.internal/__internal/mesh-ws", {
    method: "GET",
    headers: {
      Upgrade: "websocket",
      "X-WS-Mesh-Host": "host-two",
      "Sec-WebSocket-Protocol": "ws-remote-relay.v1, ws-auth." + Buffer.from("wrong-token").toString("base64url"),
    },
  }));
  assert.equal(badAfterUpgrade.status, 401);
  assert.equal(meshStateFetches, 5);

  await send(a, frame("warm-2"));
  assert.equal(a.receive().seq, 2);
  assert.equal(b.receive().seq, 2);
  assert.equal(meshStateFetches, 5, "known sends after upgrade use clean stripped cache");
});

test("unknown src refreshes once per clean cache cycle and new certified src works immediately", async t => {
  const { h, a, b, post, connect } = await setup(t);
  await send(a, frame("seed"));
  a.receive(); b.receive();

  const dir = h.accountContext().runtime(), dirFetch = dir.fetch.bind(dir);
  let meshStateFetches = 0;
  t.mock.method(dir, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/mesh-state") meshStateFetches++;
    return dirFetch(request);
  });

  const relayTwo = h.ctx("host-two").runtime();
  for (let i = 1; i <= 4; i++) {
    const res = await relayTwo.fetch(new Request("https://relay.internal/__internal/mesh-send", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        src: "host-unknown", dst: "host-two", session: "s-unknown",
        frame: { type: "send", dst_host: "host-two", envelope_id: "u-" + i, ciphertext: "AQ" },
      }),
    }));
    assert.deepEqual(await res.json(), { error: "not_member" });
  }
  assert.equal(meshStateFetches, 1, "unknown src refreshes once and caches negative membership within TTL");

  assert.equal((await post("${safe_a}", "certs", "a")).status, 201);
  assert.equal(relayTwo.meshState, null, "cert mutation invalidates active hosts immediately");

  const c = await connect("safe-token");
  c.receive();
  const afterConnect = meshStateFetches;
  for (let i = 1; i <= 3; i++) {
    await send(c, frame("safe-" + i));
    assert.equal(c.receive().seq, i);
    assert.equal(b.receive().seq, i);
  }
  assert.equal(meshStateFetches - afterConnect, 1, "new src refreshes once then stays cached");

  // Also simulate a warm stale cache missing host-safe while directory has host-safe.
  relayTwo.meshState = {
    ...relayTwo.meshState,
    state: { ...relayTwo.meshState.state, members: ["host-one", "host-two"] },
    unknownRefreshed: new Set(),
  };
  await send(c, frame("safe-4"));
  assert.equal(c.receive().seq, 4);
  assert.equal(b.receive().seq, 4);
  assert.equal(meshStateFetches - afterConnect, 2, "unknown src missing from warm cache refreshes once");
  await send(c, frame("safe-5"));
  assert.equal(c.receive().seq, 5);
  assert.equal(meshStateFetches - afterConnect, 2, "refreshed membership stays cached");
});

test("pause, removal, grant, revoke, enroll, register and local changes invalidate active hosts", async t => {
  const { h, runner, a, b, post, pause, connect } = await setup(t);
  await send(a, frame("warm-b")); a.receive(); b.receive();
  await send(b, frame("warm-a", "host-one")); b.receive(); a.receive();
  const relayOne = h.ctx("host-one").runtime(), relayTwo = h.ctx("host-two").runtime();
  assert.ok(relayOne.meshState && relayTwo.meshState);

  // Pause and resume invalidation.
  assert.equal((await pause(1, true)).status, 201);
  assert.equal(relayTwo.meshState, null);
  assert.equal(a.receive().type, "mesh_paused");
  assert.equal(b.receive().type, "mesh_paused");
  await send(a, frame("paused-send"));
  assert.equal(a.receive().code, "mesh_paused");
  assert.equal((await pause(2, false)).status, 201);
  assert.equal(relayTwo.meshState, null);
  assert.equal(a.receive().type, "mesh_resumed");
  assert.equal(b.receive().type, "mesh_resumed");
  await send(a, frame("resumed-send"));
  assert.equal(a.receive().seq, 2);
  assert.equal(b.receive().seq, 2);

  // Host removal invalidation.
  assert.equal((await post("${safe_a}", "certs", "a")).status, 201);
  const c = await connect("safe-token");
  assert.equal(c.receive().type, "mesh_resumed");
  assert.equal(c.receive().type, "flush_complete");
  await send(c, frame("before-removal")); c.receive(); b.receive();
  assert.ok(relayTwo.meshState);
  assert.equal((await post({
    v: 1, type: "revoke", account_id: { $account_id: "root" },
    subject_ed25519_pub: { $ed25519_pub: "safe" }, mode: "retire",
    since_log_seq: 0, since_hash: "0".repeat(64), issuer: "cert:${a_id}",
  }, "revocations", "a")).status, 201);
  assert.equal(relayTwo.meshState, null);
  assert.deepEqual(c.take(), { code: 4001 });
  const removedSend = await relayTwo.fetch(new Request("https://relay.internal/__internal/mesh-send", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ src: "host-safe", dst: "host-two", session: "s", frame: frame("after-removal") }),
  }));
  assert.deepEqual(await removedSend.json(), { error: "not_member" });

  // Grant and device-revocation invalidation.
  assert.equal((await post("${h_root}")).status, 201);
  await send(b, frame("warm-a-2", "host-one")); b.receive(); a.receive();
  assert.ok(relayOne.meshState);
  assert.equal((await h.http("/v1/account/grants", {
    method: "POST", token: "a-token", body: runner.expand("${grant_0}"),
  })).status, 201);
  assert.equal(relayOne.meshState, null, "grant invalidates host-one immediately");

  await send(b, frame("warm-a-3", "host-one")); b.receive(); a.receive();
  assert.ok(relayOne.meshState);
  assert.equal((await post("${retire_h}", "revocations")).status, 201);
  assert.equal(relayOne.meshState, null, "device revocation invalidates host-one immediately");

  // Local relay change invalidation (slots/import).
  await send(b, frame("warm-a-4", "host-one")); b.receive(); a.receive();
  assert.ok(relayOne.meshState);
  assert.equal((await h.http("/v1/hosts/host-one/slots/import", {
    method: "POST", token: "a-token",
    body: { slot_id: "local-slot", slot_token_hash: runner.expand({ $sha256: "local-token" }) },
  })).status, 201);
  assert.equal(relayOne.meshState, null, "local slot change invalidates host-one cache");

  // Enrollment invalidation reaches target host DO.
  let invalidatedOther = false;
  const otherCtx = h.env.RELAY_DO.get(h.env.RELAY_DO.idFromName("host-other"));
  assert.ok(otherCtx);
  const otherRelay = h.ctx("host-other").runtime(), otherFetch = otherRelay.fetch.bind(otherRelay);
  t.mock.method(otherRelay, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/mesh-invalidate") invalidatedOther = true;
    return otherFetch(request);
  });
  assert.equal((await h.http("/v1/account/enroll", {
    method: "POST",
    body: {
      account_id: runner.expand({ $account_id: "root" }),
      host_id: "host-other", host_label: "other",
      x25519_pub: runner.publicKey("other", "x25519"),
      ed25519_pub: runner.publicKey("other", "ed25519"),
      token_hash: runner.expand({ $sha256: "other-token" }),
    },
  })).status, 202);
  assert.equal(invalidatedOther, true, "enrollment invalidates target host");

  // Register-host invalidation on claimed account (new host row vs existing true row).
  await send(b, frame("warm-a-5", "host-one")); b.receive(); a.receive();
  assert.ok(relayOne.meshState);
  h.env.HOST_TOKEN = "host-secret";
  const dir = h.accountContext().runtime();
  const regReq = () => dir.fetch(new Request("https://directory.internal/__internal/register-host", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ host: "host-one", token: "host-secret", protocols: "" }),
  }));
  assert.equal((await regReq()).status, 204);
  assert.equal(relayOne.meshState, null, "register-host invalidates target host when host row is newly added");
  await send(b, frame("warm-a-6", "host-one")); b.receive(); a.receive();
  assert.ok(relayOne.meshState);
  assert.equal((await regReq()).status, 204);
  assert.ok(relayOne.meshState, "repeat register-host with existing true host row skips invalidation");
});

test("failed revocation delivery never authorizes from warm cache and fails closed before commit", async t => {
  const { h, a, b, post } = await setup(t);
  await send(a, frame("seed")); a.receive(); b.receive();
  const relayTwo = h.ctx("host-two").runtime(), fetchTwo = relayTwo.fetch.bind(relayTwo);
  assert.ok(relayTwo.meshState);

  // 1. Pre-commit invalidation fails: fails closed before committing roster change.
  let failAll = true;
  t.mock.method(relayTwo, "fetch", request => failAll ? new Response(null, { status: 503 }) : fetchTwo(request));
  const headBefore = h.accountContext().runtime().roster.head().seq;
  assert.equal((await post("${retire_a}", "revocations")).status, 500);
  assert.equal(h.accountContext().runtime().roster.head().seq, headBefore, "failed pre-commit invalidation commits no revocation");
  failAll = false;

  // 2. Post-commit mesh-effect fails on both hosts: pre-commit already cleared cache and pending mesh-effect keeps X-WS-Mesh-Clean: 0.
  const relayOne = h.ctx("host-one").runtime(), fetchOne = relayOne.fetch.bind(relayOne);
  let failEffect = true;
  t.mock.method(relayOne, "fetch", request => new URL(request.url).pathname === "/__internal/mesh-effect" && failEffect
    ? new Response(null, { status: 503 }) : fetchOne(request));
  t.mock.method(relayTwo, "fetch", request => new URL(request.url).pathname === "/__internal/mesh-effect" && failEffect
    ? new Response(null, { status: 503 }) : fetchTwo(request));
  assert.equal((await post("${retire_a}", "revocations")).status, 500);
  assert.equal(relayTwo.meshState, null, "pre-commit invalidation cleared warm cache");
  assert.ok(h.accountContext().runtime().store.list("mesh-effect").length > 0);

  await send(a, frame("revoked-send"));
  assert.equal(a.receive().code, "not_member", "pending revocation cannot authorize via warm cache");
  assert.equal(relayTwo.meshState, null, "pending mesh-effect keeps snapshot uncacheable");

  failEffect = false;
  h.now += 60000;
  await h.sweep();
  assert.deepEqual(a.take(), { code: 4001 });
  assert.equal(h.accountContext().runtime().store.list("mesh-effect").length, 0);
});

test("new directory tolerates 404 mesh-invalidate on older RelayObject while failing closed on other errors (T0)", async t => {
  const { h, a, b, post, pause, connect } = await setup(t);
  const relayTwo = h.ctx("host-two").runtime(), fetchTwo = relayTwo.fetch.bind(relayTwo);
  let oldRelay = true;
  t.mock.method(relayTwo, "fetch", request => new URL(request.url).pathname === "/__internal/mesh-invalidate" && oldRelay
    ? new Response(JSON.stringify({ error: "not_found" }), { status: 404, headers: { "Content-Type": "application/json" } })
    : fetchTwo(request));

  assert.equal((await post("${safe_a}", "certs", "a")).status, 201);
  const c = await connect("safe-token"); c.receive();
  await send(c, frame("mixed-1"));
  assert.equal(c.receive().seq, 1);
  assert.equal(b.receive().seq, 1);

  assert.equal((await pause(1, true)).status, 201);
  assert.equal(a.receive().type, "mesh_paused");
  assert.equal(b.receive().type, "mesh_paused");
  assert.equal(c.receive().type, "mesh_paused");
  assert.equal((await pause(2, false)).status, 201);
  a.receive(); b.receive(); c.receive();

  oldRelay = false;
  let failing = true;
  t.mock.method(relayTwo, "fetch", request => new URL(request.url).pathname === "/__internal/mesh-invalidate" && failing
    ? new Response(null, { status: 500 }) : fetchTwo(request));
  const headBefore = h.accountContext().runtime().roster.head().seq;
  assert.equal((await post("${retire_a}", "revocations")).status, 500);
  assert.equal(h.accountContext().runtime().roster.head().seq, headBefore, "non-404 invalidation error still fails closed");
});
