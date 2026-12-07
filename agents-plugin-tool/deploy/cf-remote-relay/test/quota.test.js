import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Harness, VectorRunner, MockStorage } from "./harness.js";
import { RelayStore } from "../src/store.js";
import { MeshStore } from "../src/mesh-store.js";

test("initialized RelayStore and MeshStore cold wakes issue zero SQL writes", async t => {
  const storage = new MockStorage();
  t.after(() => storage.sql.db.close());
  const first = new RelayStore(storage);
  await first.commit([["host", "legacy-host", true]]);
  const writes = storage.sql.writes;
  assert.equal(new RelayStore(storage).get("host", "legacy-host"), true);
  assert.equal(new MeshStore(storage).get("host", "legacy-host"), true);
  assert.equal(storage.sql.writes, writes, "DDL counts as a write too");
});

test("initialized claimed AccountDirectory cold wake and public health perform zero writes", async t => {
  const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoterelay/testdata/protocol_vectors_v2.json", import.meta.url)));
  const h = new Harness(t, vectors.initial_time, vectors.config);
  const runner = new VectorRunner(h, vectors.variables, vectors.keys);
  assert.equal((await h.http("/v1/account/bootstrap", {
    method: "POST", token: "bootstrap-secret",
    body: runner.expand({ root_pub: { $ed25519_pub: "root" }, host_cert: { $sign: { key: "root", record: "\${a_root}" } } }),
  })).status, 201);
  const ctx = h.accountContext();
  const before = { sql: ctx.storage.sql.writes, alarms: ctx.storage.alarmWrites };
  await h.hibernate();
  // Simulate exhausted quota: every attempted SQL mutation would fail.
  ctx.storage.sql.failAfter = 0;
  for (let i = 0; i < 3; i++) {
    const result = await h.http("/v1/health");
    assert.equal(result.status, 200);
    assert.equal(result.body.account_claimed, true);
  }
  assert.deepEqual({ sql: ctx.storage.sql.writes, alarms: ctx.storage.alarmWrites }, before);
});

test("repeated legacy polls register once, retain cleanup fanout, and perform zero idle writes", async t => {
  const h = new Harness(t);
  const ctx = h.accountContext(), directory = ctx.runtime();
  const fetch = directory.fetch.bind(directory);
  let registrations = 0;
  t.mock.method(directory, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/register-host") registrations++;
    return fetch(request);
  });
  const path = "/v1/hosts/legacy-host/pair/pending";
  // An anonymous first sight must not poison the authenticated cache.
  assert.equal((await h.http(path)).status, 401);
  const poll = () => h.http(path, { token: "host-secret" });
  for (const result of await Promise.all([poll(), poll(), poll()])) assert.equal(result.status, 200);
  assert.equal(registrations, 1);
  assert.equal(directory.store.get("host", "legacy-host"), true);
  const relay = h.ctx("legacy-host");
  const writes = [ctx.storage.sql.writes, ctx.storage.alarmWrites, relay.storage.sql.writes, relay.storage.alarmWrites];
  await h.hibernate();
  for (let i = 0; i < 5; i++) {
    h.now += 1000;
    assert.equal((await poll()).status, 200);
  }
  assert.deepEqual([ctx.storage.sql.writes, ctx.storage.alarmWrites, relay.storage.sql.writes, relay.storage.alarmWrites], writes);
});

test("protocol-carried legacy credentials register once; failed registration is retried", async t => {
  const h = new Harness(t);
  const directory = h.accountContext().runtime(), fetch = directory.fetch.bind(directory);
  let attempts = 0;
  t.mock.method(directory, "fetch", request => {
    if (new URL(request.url).pathname === "/__internal/register-host" && ++attempts === 1) {
      throw new Error("Exceeded allowed rows written in Durable Objects free tier. secret");
    }
    return fetch(request);
  });
  const path = "/v1/hosts/legacy-host/ws/host";
  const failed = await h.connect(path, "host-secret", "protocol");
  assert.equal(failed.response.status, 429);
  assert.deepEqual(await failed.response.json(), { error: "quota_exceeded" });
  assert.equal((await h.connect(path, "host-secret", "protocol")).response.status, 101);
  assert.equal((await h.connect(path, "host-secret", "protocol")).response.status, 101);
  assert.equal(attempts, 2);
  assert.equal(directory.store.get("host", "legacy-host"), true);
});

test("quota failures on cold initialization, health and relay writes return explicit safe errors", async t => {
  const h = new Harness(t);
  const quota = () => { throw new Error("Exceeded allowed rows written in Durable Objects free tier. token=secret"); };
  const storage = h.accountContext().storage;
  const exec = storage.sql.exec.bind(storage.sql);
  t.mock.method(storage.sql, "exec", (sql, ...args) => sql.startsWith("CREATE ") ? quota() : exec(sql, ...args));
  const cold = await h.http("/v1/health");
  assert.deepEqual([cold.status, cold.body], [429, { error: "quota_exceeded" }]);
  storage.sql.exec = exec;
  assert.equal((await h.http("/v1/health")).status, 200);
  const directory = h.accountContext().runtime();
  t.mock.method(directory, "readInternal", quota);
  const health = await h.http("/v1/health");
  assert.deepEqual([health.status, health.body], [429, { error: "quota_exceeded" }]);
  assert.equal(health.response.headers.get("Access-Control-Allow-Origin"), "*");
  const path = "/v1/hosts/legacy-host/pair/create";
  assert.equal((await h.http(path, { method: "POST", token: "host-secret" })).status, 201);
  const relay = h.ctx("legacy-host").runtime();
  t.mock.method(relay.store, "commit", quota);
  const failed = await h.http(path, { method: "POST", token: "host-secret" });
  assert.deepEqual([failed.status, failed.body], [429, { error: "quota_exceeded" }]);
});

test("quota on durability barrier remains explicit and ordinary failures remain store_error", async t => {
  const h = new Harness(t);
  const path = "/v1/hosts/legacy-host/pair/create";
  assert.equal((await h.http(path, { method: "POST", token: "host-secret" })).status, 201);
  const storage = h.ctx("legacy-host").storage;
  t.mock.method(storage, "sync", async () => { throw new Error("Exceeded allowed rows written"); });
  const result = await h.http(path, { method: "POST", token: "host-secret" });
  assert.deepEqual([result.status, result.body], [429, { error: "quota_exceeded" }]);
  t.mock.method(h.env.ACCOUNT_DIR, "get", () => { throw new Error("ordinary failure secret"); });
  const failed = await h.http("/v1/health");
  assert.deepEqual([failed.status, failed.body], [500, { error: "store_error" }]);
});

test("async DO RPC rejections are caught for account and host forwarding", async t => {
  const h = new Harness(t);
  const reject = async () => { throw new Error("Exceeded allowed rows written token=secret"); };
  t.mock.method(h.env.ACCOUNT_DIR, "get", () => ({ fetch: reject }));
  const account = await h.http("/v1/account/roster");
  assert.deepEqual([account.status, account.body], [429, { error: "quota_exceeded" }]);
  t.mock.method(h.env.RELAY_DO, "get", () => ({ fetch: reject }));
  const relay = await h.http("/v1/hosts/legacy-host/pair/pending");
  assert.deepEqual([relay.status, relay.body], [429, { error: "quota_exceeded" }]);
});

test("account-authenticated relay reads preserve directory quota errors", async t => {
  const h = new Harness(t, undefined, { host_token: "" });
  const directory = h.accountContext().runtime();
  t.mock.method(directory, "readInternal", async () => new Response(
    JSON.stringify({ error: "quota_exceeded" }), { status: 429 }));
  const result = await h.http("/v1/hosts/account-host/pair/pending", { token: "account-token" });
  assert.deepEqual([result.status, result.body], [429, { error: "quota_exceeded" }]);
});
