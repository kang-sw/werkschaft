import test from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import worker from "../src/worker.js";
import { CHUNK_SIZE, TAG_SIZE, MAX_PLAINTEXT, MAX_BLOB_BYTES } from "../src/blobs.js";
import { Harness, VectorRunner } from "./harness.js";
import { MockR2, MockFixedLengthStream } from "./blob-harness.js";

const ID = "0123456789abcdef0123456789abcdef";
const DAY = 86400000;
const TIMEOUT = process.env.CI && process.env.CI !== "false" && process.env.CI !== "0" ? 45000 : 15000;
const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoterelay/testdata/protocol_vectors_v2.json", import.meta.url)));
function setup(t, config) {
  const h = new Harness(t, vectors.initial_time, config);
  h.env.BLOBS_R2 = new MockR2();
  globalThis.FixedLengthStream = MockFixedLengthStream;
  t.after(() => { delete globalThis.FixedLengthStream; });
  return h;
}
function blob(h, { id = ID, method = "GET", host = "hostaaaa", token = "host-secret",
  slot, body, length, headers = {} } = {}) {
  const fields = new Headers(headers);
  if (host !== null) fields.set("X-WS-Host", host);
  if (token !== null) fields.set("Authorization", "Bearer " + token);
  if (slot !== undefined) fields.set("X-WS-Slot", slot);
  if (length !== null && (length !== undefined || body?.byteLength !== undefined)) {
    fields.set("Content-Length", String(length ?? body.byteLength));
  }
  return worker.fetch(new Request("https://relay.test/v1/blobs/" + id, {
    method, headers: fields, ...(body === undefined ? {} : { body, duplex: "half" }),
  }), h.env);
}
async function expectError(response, status, code) {
  assert.equal(response.status, status);
  assert.deepEqual(await response.json(), { error: code });
  assert.equal(response.headers.get("Access-Control-Allow-Origin"), "*");
}
async function account(t) {
  const h = setup(t, vectors.config);
  const runner = new VectorRunner(h, vectors.variables, vectors.keys);
  const post = (record, route = "certs") => h.http("/v1/account/" + route, {
    method: "POST", body: runner.expand({ $sign: { key: "root", record } }),
  });
  assert.equal((await h.http("/v1/account/bootstrap", {
    method: "POST", token: "bootstrap-secret",
    body: runner.expand({ root_pub: { $ed25519_pub: "root" },
      host_cert: { $sign: { key: "root", record: "${a_root}" } } }),
  })).status, 201);
  assert.equal((await post("${b_root}")).status, 201);
  return { h, runner, post };
}

test("optional blob binding advertises its exact cap and degrades to 501", async t => {
  const h = setup(t);
  assert.equal(CHUNK_SIZE, 65536);
  assert.equal(TAG_SIZE, 16);
  assert.equal(MAX_PLAINTEXT, 26214400);
  assert.equal(MAX_BLOB_BYTES, 26220800);
  const enabled = await h.http("/v1/health");
  assert.equal(enabled.body.blobs, true);
  assert.equal(enabled.body.max_blob_bytes, 26220800);
  assert.equal(enabled.body.status, "ok");
  assert.equal(enabled.body.protocol, "ws-remote-relay/v1");
  assert.equal(enabled.response.headers.get("Access-Control-Allow-Origin"), "*");
  delete h.env.BLOBS_R2;
  const disabled = await h.http("/v1/health");
  assert.equal(disabled.body.blobs, false);
  assert.equal(Object.hasOwn(disabled.body, "max_blob_bytes"), false);
  for (const method of ["GET", "PUT"]) {
    await expectError(await blob(h, { method }), 501, "blobs_unavailable");
  }
  assert.equal(h.contexts.size, 0, "unavailable blobs allocate no host DO");
});

test("blob bearer auth is mandatory and device credentials are scoped to a live host slot", async t => {
  const h = setup(t);
  await h.pair();
  for (const method of ["GET", "PUT"]) {
    for (const credentials of [
      { token: null }, { host: null }, { host: "bad!" }, { token: "wrong" },
      { token: "device-token" }, { slot: "unknown", token: "device-token" },
      { slot: "phone", token: "wrong" }, { slot: "phone" }, { slot: "" },
      { host: "hostbbbb", slot: "phone", token: "device-token" },
    ]) {
      await expectError(await blob(h, { method, ...credentials }), 401, "unauthorized");
    }
  }
  assert.equal(h.env.BLOBS_R2.gets, 0);
  assert.equal(h.env.BLOBS_R2.puts, 0);
  const credentials = { slot: "phone", token: "device-token" };
  const body = randomBytes(100);
  assert.equal((await blob(h, { ...credentials, method: "PUT", body })).status, 201);
  assert.deepEqual(Buffer.from(await (await blob(h, credentials)).arrayBuffer()), body);
  assert.equal(h.env.BLOBS_R2.objects.get(ID).customMetadata.owner, "slot/hostaaaa/phone");
  assert.equal((await h.http("/v1/hosts/hostaaaa/slots/phone", { method: "DELETE", token: "host-secret" })).status, 204);
  for (const method of ["GET", "PUT"]) {
    await expectError(await blob(h, { ...credentials, method }), 401, "unauthorized");
  }
});

test("account host auth rejects another host or account while account peers may download ciphertext", async t => {
  const { h, runner, post } = await account(t);
  const body = randomBytes(64);
  assert.equal((await blob(h, { host: "host-one", token: "a-token", method: "PUT", body })).status, 201);
  for (const method of ["GET", "PUT"]) {
    for (const credentials of [
      { host: "host-one", token: "b-token" },
      { host: "host-two", token: "a-token" },
      { host: "host-one", token: "bootstrap-secret" },
    ]) {
      await expectError(await blob(h, { method, ...credentials }), 401, "unauthorized");
    }
  }
  const foreign = setup(t, vectors.config);
  const other = new VectorRunner(foreign, vectors.variables, { ...vectors.keys, root: vectors.keys.other });
  other.vars.a_root = { ...other.vars.a_root,
    issuer: "root:" + other.publicKey("root", "ed25519"), token_hash: { $sha256: "foreign-token" } };
  assert.equal((await foreign.http("/v1/account/bootstrap", { method: "POST", token: "bootstrap-secret",
    body: other.expand({ root_pub: { $ed25519_pub: "root" },
      host_cert: { $sign: { key: "root", record: "${a_root}" } } }),
  })).status, 201);
  assert.equal((await blob(foreign, { host: "host-one", token: "foreign-token", method: "PUT", body })).status, 201);
  await expectError(await blob(h, { host: "host-one", token: "foreign-token" }), 401, "unauthorized");
  await expectError(await blob(foreign, { host: "host-one", token: "a-token" }), 401, "unauthorized");

  const peer = await blob(h, { host: "host-two", token: "b-token" });
  assert.equal(peer.status, 200);
  assert.deepEqual(Buffer.from(await peer.arrayBuffer()), body);
  assert.equal((await h.http("/v1/hosts/host-one/slots/import", { method: "POST", token: "a-token",
    body: { slot_id: "phone", slot_token_hash: runner.expand({ $sha256: "slot-token" }) },
  })).status, 201);
  assert.equal((await blob(h, { host: "host-one", token: "slot-token", slot: "phone" })).status, 200);
  assert.equal((await post("${retire_a}", "revocations")).status, 201);
  await expectError(await blob(h, { host: "host-one", token: "a-token" }), 401, "unauthorized");
  await expectError(await blob(h, { host: "host-one", token: "slot-token", slot: "phone" }), 401, "unauthorized");
});

test("PUT requires a valid declared ciphertext size and enforces the streamed length", async t => {
  const h = setup(t);
  await expectError(await blob(h, { method: "PUT", body: new Uint8Array(16), length: null }), 411, "length_required");
  for (const length of [0, 15, -1, "abc", "16.5", "1e2"]) {
    await expectError(await blob(h, { method: "PUT", body: new Uint8Array(16), length }), 400, "invalid_body");
  }
  await expectError(await blob(h, { method: "PUT", length: 16 }), 400, "invalid_body");
  for (const length of [MAX_BLOB_BYTES + 1, "999999999999999999999999"]) {
    await expectError(await blob(h, { method: "PUT", body: new Uint8Array(16), length }), 413, "blob_too_large");
  }
  for (const size of [15, 17]) {
    await expectError(await blob(h, { method: "PUT", body: new Uint8Array(size), length: 16 }), 400, "invalid_body");
    assert.equal(h.env.BLOBS_R2.objects.size, 0);
  }
  const broken = new ReadableStream({
    start(controller) { controller.error(new Error("disconnected")); },
  });
  await expectError(await blob(h, { method: "PUT", body: broken, length: 16 }), 400, "invalid_body");
  assert.equal(h.env.BLOBS_R2.objects.size, 0);
  assert.equal((await blob(h, { method: "PUT", body: new Uint8Array(16) })).status, 201);
});

test("the exact maximum is accepted as a chunked stream without per-blob DO storage", async t => {
  const h = setup(t);
  let sent = 0;
  const body = new ReadableStream({
    pull(controller) {
      if (sent === MAX_BLOB_BYTES) { controller.close(); return; }
      const chunk = new Uint8Array(Math.min(CHUNK_SIZE, MAX_BLOB_BYTES - sent)).fill(255);
      sent += chunk.byteLength;
      controller.enqueue(chunk);
    },
  });
  const response = await blob(h, { method: "PUT", body, length: MAX_BLOB_BYTES });
  assert.equal(response.status, 201);
  assert.deepEqual(await response.json(), { status: "stored", blob_id: ID, size: 26220800 });
  const stored = h.env.BLOBS_R2.objects.get(ID);
  assert.equal(stored.bytes.byteLength, MAX_BLOB_BYTES);
  assert.equal(stored.bytes.every(byte => byte === 255), true);
  assert.deepEqual(h.ctx().runtime().store.list("bucket").map(row => row.id), ["blob-put/host/hostaaaa"]);
  assert.equal(h.ctx().runtime().store.list("envelope").length, 0);
});

test("round-trip bytes and safe headers preserve only opaque metadata; overwrites fail", async t => {
  const h = setup(t);
  const body = randomBytes(2 * CHUNK_SIZE + 100);
  body[0] = 0; body[1] = 255;
  const response = await blob(h, { method: "PUT", body, headers: {
    "Content-Type": "text/html", "Content-Disposition": 'attachment; filename="secret.txt"',
    "X-Plaintext-Hash": "secret-hash", "X-CEK": "secret-key",
  } });
  assert.equal(response.status, 201);
  assert.equal(response.headers.get("Access-Control-Allow-Origin"), "*");
  assert.deepEqual(await response.json(), { status: "stored", blob_id: ID, size: body.length });
  assert.deepEqual([...h.env.BLOBS_R2.objects.keys()], [ID]);
  assert.deepEqual(h.env.BLOBS_R2.objects.get(ID).customMetadata, {
    owner: "host/hostaaaa", uploaded_at: String(h.now),
  });
  const got = await blob(h);
  assert.equal(got.status, 200);
  for (const [name, value] of Object.entries({
    "Content-Type": "application/octet-stream", "Content-Length": String(body.length),
    "Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff",
    "Access-Control-Allow-Origin": "*",
  })) assert.equal(got.headers.get(name), value, name);
  assert.equal(got.headers.has("Content-Disposition"), false);
  assert.deepEqual(Buffer.from(await got.arrayBuffer()), body);
  await expectError(await blob(h, { method: "PUT", body: randomBytes(16) }), 409, "blob_exists");
  assert.deepEqual(h.env.BLOBS_R2.objects.get(ID).bytes, new Uint8Array(body));
});

test("missing and expired blobs return 404 and lazily delete after the exact seven-day boundary", async t => {
  const h = setup(t);
  await expectError(await blob(h), 404, "not_found");
  assert.equal((await blob(h, { method: "PUT", body: new Uint8Array(16) })).status, 201);
  h.now += 7 * DAY;
  const boundary = await blob(h);
  assert.equal(boundary.status, 200);
  await boundary.arrayBuffer();
  h.now++;
  await expectError(await blob(h), 404, "not_found");
  assert.deepEqual(h.env.BLOBS_R2.deletes, [ID]);
  assert.equal(h.env.BLOBS_R2.objects.has(ID), false);
});

test("blob CORS preflight and all blob errors have headers; public internal paths remain hidden", async t => {
  const h = setup(t);
  for (const bound of [true, false]) {
    if (!bound) delete h.env.BLOBS_R2;
    const response = await blob(h, { method: "OPTIONS", token: null, host: null, headers: {
      Origin: "https://pwa.test", "Access-Control-Request-Method": "PUT",
      "Access-Control-Request-Headers": "authorization,x-ws-host,x-ws-slot",
    } });
    assert.equal(response.status, 204);
    assert.equal(response.headers.get("Access-Control-Allow-Origin"), "*");
    assert.equal(response.headers.get("Access-Control-Allow-Methods"), "GET, PUT, OPTIONS");
    assert.equal(response.headers.get("Access-Control-Allow-Headers"), "Authorization, Content-Type, X-WS-Host, X-WS-Slot");
    assert.equal(response.headers.get("Access-Control-Max-Age"), "86400");
  }
  h.env.BLOBS_R2 = new MockR2();
  for (const id of ["A".repeat(32), "a".repeat(31), "a".repeat(33), "g".repeat(32), ID + "/extra"]) {
    await expectError(await blob(h, { id }), 404, "not_found");
  }
  await expectError(await blob(h, { method: "POST" }), 405, "method_not_allowed");
  for (const path of ["/__internal/blob-auth", "/v1/hosts/hostaaaa/__internal/blob-auth"]) {
    assert.equal((await h.request(path, { method: "POST", token: "host-secret" })).status, 404);
  }
  assert.equal(h.contexts.size, 0, "preflight and invalid routes allocate no DO");
  t.mock.method(h.env.RELAY_DO, "get", () => { throw new Error("store unavailable"); });
  await expectError(await blob(h), 500, "store_error");
});

test("dedicated durable blob buckets enforce burst and refill without starving chat or other principals", async t => {
  const h = setup(t);
  await h.pair();
  const credentials = { slot: "phone", token: "device-token" };
  for (let i = 0; i < 32; i++) {
    assert.equal((await blob(h, { ...credentials, id: i.toString(16).padStart(32, "0"),
      method: "PUT", body: new Uint8Array(16) })).status, 201);
  }
  await expectError(await blob(h, { ...credentials, method: "PUT", body: new Uint8Array(16) }), 429, "rate_limited");
  for (let i = 0; i < 120; i++) await expectError(await blob(h, credentials), 404, "not_found");
  await expectError(await blob(h, credentials), 429, "rate_limited");
  await expectError(await blob(h), 404, "not_found");
  assert.equal((await blob(h, { method: "PUT", body: new Uint8Array(16) })).status, 201);
  await h.hibernate();
  await expectError(await blob(h, { ...credentials, method: "PUT", body: new Uint8Array(16) }), 429, "rate_limited");
  await expectError(await blob(h, credentials), 429, "rate_limited");
  const { socket: host } = await h.connect("/v1/hosts/hostaaaa/ws/host");
  host.receive();
  const { socket: device } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol");
  device.receive(); host.receive();
  await device.send(JSON.stringify({ type: "send", envelope_id: "chat", ciphertext: "AP8" }));
  assert.equal(device.receive().type, "accepted");
  assert.equal(host.receive().type, "envelope");
  await host.send(JSON.stringify({ type: "send", slot_id: "phone", envelope_id: "reply", ciphertext: "AP8" }));
  assert.equal(host.receive().type, "accepted");
  assert.equal(device.receive().type, "envelope");

  h.now += 500;
  assert.equal((await blob(h, credentials)).status, 200, "GET refills at 2/s");
  await expectError(await blob(h, credentials), 429, "rate_limited");
  await expectError(await blob(h, { ...credentials, method: "PUT", body: new Uint8Array(16) }), 429, "rate_limited");
  h.now += 1500;
  const uploaded = await blob(h, { ...credentials, method: "PUT", id: "f".repeat(32), body: new Uint8Array(16) });
  assert.equal(uploaded.status, 201, "PUT refills at 0.5/s");
  await expectError(await blob(h, { ...credentials, method: "PUT", body: new Uint8Array(16) }), 429, "rate_limited");
});

test("an exhausted chat bucket does not consume the blob upload allowance", async t => {
  const h = setup(t);
  await h.pair();
  const { socket } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol");
  socket.receive();
  for (let i = 0; i < 21; i++) {
    await socket.send(JSON.stringify({ type: "send", envelope_id: "chat-" + i, ciphertext: "AA" }));
    const frame = socket.receive();
    assert.equal(frame.type, i < 20 ? "accepted" : "error");
    if (i === 20) assert.equal(frame.code, "rate_limited");
  }
  assert.equal((await blob(h, { slot: "phone", token: "device-token", method: "PUT", body: new Uint8Array(16) })).status, 201);
});

test("a blocked R2 upload releases the DO for chat and metadata work", { timeout: TIMEOUT }, async t => {
  const h = setup(t);
  await h.pair();
  const { socket } = await h.connect("/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol");
  socket.receive();
  const entered = Promise.withResolvers(), release = Promise.withResolvers();
  t.after(() => release.resolve());
  const original = h.env.BLOBS_R2.put.bind(h.env.BLOBS_R2);
  t.mock.method(h.env.BLOBS_R2, "put", (...args) => { entered.resolve(); return original(...args); });
  const body = new ReadableStream({
    async start(controller) { await release.promise; controller.enqueue(new Uint8Array(16)); controller.close(); },
  });
  const pending = blob(h, { method: "PUT", body, length: 16 });
  await entered.promise;
  assert.equal((await h.http("/v1/hosts/hostaaaa/slots", { token: "host-secret" })).status, 200);
  await socket.send(JSON.stringify({ type: "send", envelope_id: "during-upload", ciphertext: "AA" }));
  assert.equal(socket.receive().type, "accepted");
  release.resolve();
  assert.equal((await pending).status, 201);
});

test("conditional put prevents concurrent overwrites and cancels an unconsumed losing stream", { timeout: TIMEOUT }, async t => {
  const h = setup(t);
  t.mock.method(h.env.BLOBS_R2, "head", async () => null);
  const bodies = [new Uint8Array(16).fill(1), new Uint8Array(16).fill(2)];
  const results = await Promise.all(bodies.map(body => blob(h, { method: "PUT", body })));
  assert.deepEqual(results.map(r => r.status).sort(), [201, 409]);
  const winner = results.findIndex(r => r.status === 201);
  assert.deepEqual(h.env.BLOBS_R2.objects.get(ID).bytes, bodies[winner]);
  await expectError(results.find(r => r.status === 409), 409, "blob_exists");
  await expectError(await blob(h, { method: "PUT", body: new Uint8Array(16) }), 409, "blob_exists");
});

test("R2 and DO durability failures return CORS store_error without storing partial objects", { timeout: TIMEOUT }, async t => {
  const h = setup(t);
  await h.pair();
  h.ctx().storage.failSync = true;
  await expectError(await blob(h, { method: "PUT", body: new Uint8Array(16) }), 500, "store_error");
  assert.equal(h.env.BLOBS_R2.objects.size, 0);
  await h.hibernate();
  t.mock.method(h.env.BLOBS_R2, "put", async () => { throw new Error("R2 unavailable"); });
  await expectError(await blob(h, { method: "PUT", body: new Uint8Array(16) }), 500, "store_error");
  assert.equal(h.env.BLOBS_R2.objects.size, 0);
});
