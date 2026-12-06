import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Harness, VectorRunner } from "./harness.js";

const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoterelay/testdata/protocol_vectors_v2.json", import.meta.url)));

test("failed internal effect delivery persists through eviction and retries on alarm", async t => {
  const h = new Harness(t, vectors.initial_time, vectors.config);
  const runner = new VectorRunner(h, vectors.variables, vectors.keys);
  const bootstrap = await h.http("/v1/account/bootstrap", {
    method: "POST", token: "bootstrap-secret",
    body: runner.expand({ root_pub: { $ed25519_pub: "root" }, host_cert: { $sign: { key: "root", record: "${a_root}" } } }),
  });
  assert.equal(bootstrap.status, 201);
  assert.equal((await h.http("/v1/hosts/host-one/slots/import", {
    method: "POST", token: "a-token", body: { slot_id: "guest", slot_token_hash: runner.expand({ $sha256: "guest-token" }) },
  })).status, 201);
  const { socket } = await h.connect("/v1/hosts/host-one/ws/host", "a-token");
  socket.receive();
  const relay = h.ctx("host-one").runtime();
  const original = relay.fetch.bind(relay);
  let attempts = 0;
  t.mock.method(relay, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/account-effects" && ++attempts === 1) throw new Error("injected delivery failure");
    return original(request);
  });
  const result = await h.http("/v1/account/revocations", {
    method: "POST", body: runner.expand({ $sign: { key: "root", record: "${retire_a}" } }),
  });
  assert.equal(result.status, 201);
  const ctx = h.accountContext();
  assert.equal(attempts, 1);
  assert.equal(ctx.runtime().store.list("effect").length, 1);
  assert.notEqual(ctx.storage.alarm, null);
  assert.equal(socket.frames.length, 0, "failed delivery has not closed the socket");
  const auth = await ctx.runtime().fetch(new Request("https://directory.internal/__internal/host-auth", {
    method: "POST", body: JSON.stringify({ host: "host-one", token: "a-token" }),
  }));
  assert.equal((await auth.json()).authorized, false, "committed revocation immediately denies auth");
  await h.hibernate();
  h.now += 60000;
  await h.sweep();
  assert.deepEqual(socket.take(), { code: 4001 });
  assert.equal(ctx.runtime().store.list("effect").length, 0);
  assert.equal(h.ctx("host-one").runtime().store.list("slot").length, 0);
  assert.equal(ctx.storage.alarm, null);
  ctx.storage.sql.compare();
  h.ctx("host-one").storage.sql.compare();
});

test("public internal paths never reach either Durable Object namespace", async t => {
  const h = new Harness(t);
  let forwards = 0;
  t.mock.method(h.env.ACCOUNT_DIR, "get", () => { forwards++; throw new Error("unexpected directory forwarding"); });
  t.mock.method(h.env.RELAY_DO, "get", () => { forwards++; throw new Error("unexpected relay forwarding"); });
  for (const path of ["/__internal/host-auth", "/__internal/health", "/__internal/register-host",
    "/__internal/account-effects", "/v1/hosts/host-one/__internal/account-effects"]) {
    const response = await h.request(path, { method: "POST", body: { host: "host-one", all: true, slots: [], seq: 1 } });
    assert.equal(response.status, 404, path);
  }
  assert.equal(forwards, 0);
  assert.equal(h.contexts.size, 0);
  assert.deepEqual(h.routes, []);
});
