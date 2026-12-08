import { storageCode, storageError } from "./storage-error.js";
import { MeshStore, meshAlarmAt } from "./mesh-store.js";
import { blobHTTP, authorizeBlob, MAX_BLOB_BYTES } from "./blobs.js";
import { directory, internalRequest } from "./account.js";
import { hostAuth, applyEffect, recoverEffect } from "./account-relay.js";
import { forwardMesh } from "./mesh-directory.js";
import { meshHTTP, meshMessage, meshReceipt, recoverMesh, invalidateMeshState } from "./mesh.js";
export { AccountDirectoryDO } from "./account.js";

const PROTOCOL = "ws-remote-relay.v1";
const MAX_FRAME = 96 * 1024;
const UINT64_MAX = 18446744073709551615n;
// Control frames are flat objects. Emit integer tokens directly so uint64
// sequences stay exact on the wire instead of rounding through a JS Number.
const encodeFrame = frame => "{" + Object.entries(frame).map(([key, value]) =>
  JSON.stringify(key) + ":" + (typeof value === "bigint" ? value.toString() : JSON.stringify(value))).join(",") + "}";
function parseFrame(message) {
  return JSON.parse(message, (key, value, context) => {
    if (key !== "up_to_seq" || typeof value !== "number") return value;
    // ES2025 JSON source access preserves the original integer token.
    return /^[0-9]+$/.test(context.source) && BigInt(context.source) <= UINT64_MAX
      ? BigInt(context.source) : null;
  });
}
const ID = /^[A-Za-z0-9_-]{1,64}$/;
const HOST = /^[a-z0-9_-]{8,64}$/;
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true });
const iso = ms => new Date(ms).toISOString().replace(".000Z", "Z");
const object = value => value !== null && typeof value === "object" && !Array.isArray(value);
const json = (status, value) => new Response(value === undefined ? null : JSON.stringify(value), {
  status, headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
});
const error = (status, code) => json(status, { error: code });
const bearer = request => /^Bearer (.+)$/.exec(request.headers.get("Authorization") ?? "")?.[1] ?? "";
const equal = (a, b) => {
  const x = encoder.encode(a), y = encoder.encode(b);
  let diff = x.length ^ y.length;
  for (let i = 0; i < Math.max(x.length, y.length); i++) diff |= (x[i] ?? 0) ^ (y[i] ?? 0);
  return diff === 0;
};
const base64url = bytes => {
  // Chunking avoids the engine's argument-count limit for 64 KiB payloads.
  let binary = "";
  for (let i = 0; i < bytes.length; i += 8192) binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(binary).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
};
function decode64(value) {
  if (typeof value !== "string" || !/^[A-Za-z0-9_-]*$/.test(value)) throw new Error("encoding");
  const bytes = Uint8Array.from(atob(value.replaceAll("-", "+").replaceAll("_", "/")), c => c.charCodeAt(0));
  if (base64url(bytes) !== value) throw new Error("encoding");
  return bytes;
}
async function hash(token) {
  return [...new Uint8Array(await crypto.subtle.digest("SHA-256", encoder.encode(token)))]
    .map(b => b.toString(16).padStart(2, "0")).join("");
}
const randomToken = () => base64url(crypto.getRandomValues(new Uint8Array(32)));
function route(request) {
  const url = new URL(request.url);
  const match = /^\/v1\/hosts\/([^/]+)\/(.+)$/.exec(url.pathname);
  return match && HOST.test(match[1]) ? { host: match[1], path: match[2], url } : null;
}
function corsRoute(request) {
  const target = route(request);
  return new URL(request.url).pathname === "/v1/health" ||
    target && ["pair/redeem", "pair/status"].includes(target.path);
}
function withCORS(response) {
  const headers = new Headers(response.headers);
  headers.set("Access-Control-Allow-Origin", "*");
  headers.set("Access-Control-Allow-Methods", "GET, POST, OPTIONS");
  headers.set("Access-Control-Allow-Headers", "Content-Type, Authorization");
  headers.set("Access-Control-Max-Age", "86400");
  return new Response(response.body, { status: response.status, headers });
}
async function health(request, env) {
  if (new URL(request.url).pathname !== "/v1/health") return null;
  if (request.method === "OPTIONS") return new Response(null, { status: 204 });
  if (request.method !== "GET") return error(405, "method_not_allowed");
  const response = await directory(env).fetch(internalRequest("health"));
  if (!response.ok) return response;
  const { account_claimed, account_id } = await response.json();
  return json(200, { status: "ok", protocol: "ws-remote-relay/v1",
    protocols: ["ws-remote-relay/v1", "ws-remote-relay/v2"], relay_version: 2, account_claimed, account_id,
    blobs: Boolean(env.BLOBS_R2), ...(env.BLOBS_R2 ? { max_blob_bytes: MAX_BLOB_BYTES } : {}) });
}

// Cache registration only, never authorization. Account host auth and pending
// revocations still run in the relay on every request. Scope to the env binding
// and bound memory; an evicted entry simply repeats an idempotent registration.
const registeredHosts = new WeakMap();
async function registerLegacyHost(request, env, host) {
  if (!env.HOST_TOKEN) return null; // Account certificates already enumerate hosts.
  let legacy = equal(bearer(request), env.HOST_TOKEN);
  const protocols = request.headers.get("Sec-WebSocket-Protocol");
  const offered = (protocols ?? "").split(",").map(value => value.trim());
  if (!legacy && offered.includes(PROTOCOL)) for (const item of offered) {
    if (!item.startsWith("ws-auth.")) continue;
    try { legacy ||= equal(decoder.decode(decode64(item.slice(8))), env.HOST_TOKEN); } catch { /* Invalid carrier. */ }
  }
  if (!legacy) return null; // Anonymous sightings must not suppress later registration.
  let hosts = registeredHosts.get(env);
  if (!hosts) registeredHosts.set(env, hosts = new Map());
  let pending = hosts.get(host);
  if (!pending) {
    pending = directory(env).fetch(internalRequest("register-host", {
      host, token: bearer(request), protocols,
    }));
    if (hosts.size >= 1024) hosts.delete(hosts.keys().next().value);
    hosts.set(host, pending);
  }
  try {
    const response = await pending;
    if (!response.ok) hosts.delete(host);
    return response.clone();
  } catch (cause) {
    hosts.delete(host);
    throw cause;
  }
}

export default {
  async fetch(request, env) {
    try {
      const blob = await blobHTTP(request, env);
      if (blob) return blob;
      const response = await health(request, env);
      if (response) return withCORS(response);
      const pathname = new URL(request.url).pathname;
      if (pathname === "/v1/mesh/ws") return await forwardMesh(request, env);
      if (pathname.startsWith("/v1/account/") && !pathname.includes("/__internal/")) return await directory(env).fetch(request);
      const target = route(request);
      if (!target || target.path.startsWith("__internal/")) return error(404, "not_found");
      if (corsRoute(request) && request.method === "OPTIONS") return withCORS(json(204));
      const registered = await registerLegacyHost(request, env, target.host);
      if (registered && !registered.ok) return corsRoute(request) ? withCORS(registered) : registered;
      return await env.RELAY_DO.get(env.RELAY_DO.idFromName(target.host)).fetch(request);
    } catch (cause) {
      const failed = storageError(cause);
      return corsRoute(request) ? withCORS(failed) : failed;
    }
  },
};

export class RemoteRelayDO {
  constructor(ctx, env) {
    this.ctx = ctx;
    this.env = env;
    this.store = new MeshStore(ctx.storage);
    this.tail = Promise.resolve();
    this.host = null;
    this.mesh = null;
    this.meshState = null;
    this.meshCacheEpoch = 0;
    this.devices = new Map();
    // Attachments survive eviction. Never attach credentials or ciphertext.
    for (const ws of ctx.getWebSockets()) {
      const meta = ws.deserializeAttachment();
      if (!meta || meta.closed) continue;
      if (meta.role === "host") this.host = ws;
      else if (meta.role === "mesh") this.mesh = ws;
      else if (meta.role === "device") this.devices.set(meta.slot, ws);
    }
    ctx.setWebSocketAutoResponse(new WebSocketRequestResponsePair("ping", "pong"));
    this.tail = recoverEffect(this).then(() => recoverMesh(this));
  }
  serial(operation) {
    // Explicit ordering also covers awaits (crypto, streamed bodies, storage
    // sync) which the DO's automatic storage input gates alone cannot cover.
    const result = this.tail.then(operation);
    this.tail = result.catch(() => {});
    return result;
  }
  fetch(request) {
    if (new URL(request.url).pathname === "/__internal/mesh-receipt" && request.method === "POST") {
      return meshReceipt(this, request).catch(storageError);
    }
    if (new URL(request.url).pathname === "/__internal/mesh-invalidate" && request.method === "POST") {
      invalidateMeshState(this);
      return Promise.resolve(json(204));
    }
    const cors = corsRoute(request);
    if (cors && request.method === "OPTIONS") return Promise.resolve(withCORS(new Response(null, { status: 204 })));
    return this.serial(async () => {
      const response = await this.http(request);
      await this.updateAlarm();
      return response;
    }).catch(storageError).then(response => cors ? withCORS(response) : response);
  }
  emit(ws, frame) {
    if (!ws) return;
    try {
      ws.send(typeof frame === "string" ? frame : encodeFrame(frame));
    } catch {
      this.detach(ws, 1013);
    }
  }
  presence(slot, type) { this.emit(this.host, { type, slot_id: slot }); }
  detach(ws, code) {
    const meta = ws.deserializeAttachment();
    if (!meta || meta.closed) return;
    ws.serializeAttachment({ ...meta, closed: true });
    if (meta.role === "mesh") {
      if (code === 4001) invalidateMeshState(this);
      if (this.mesh === ws) this.mesh = null;
    } else if (meta.role === "host") {
      if (this.host === ws) this.host = null;
    } else if (this.devices.get(meta.slot) === ws) {
      this.devices.delete(meta.slot);
      this.presence(meta.slot, "device_offline");
    }
    try { ws.close(code); } catch { /* Already closed by the runtime. */ }
  }
  async updateAlarm({ fired = false } = {}) {
    // A fired alarm is consumed even if storage still reports its timestamp.
    // Otherwise only arm earlier: ACKs and idle transitions leave one trailing
    // handler run, avoiding per-envelope deletes and postponed expiry writes.
    const current = fired ? null : await this.ctx.storage.getAlarm();
    const pairExpiry = this.store.nextPairExpiry();
    // An existing device sweep may be earlier than now+60s. Never postpone it
    // when pairing or a socket message asks to schedule maintenance.
    const deviceSweep = this.devices.size ? Math.min(current ?? Infinity, Date.now() + 60000) : null;
    let next = pairExpiry === null ? deviceSweep
      : deviceSweep === null ? pairExpiry : Math.min(pairExpiry, deviceSweep);
    const meshExpiry = this.store.meshExpiry();
    if (meshExpiry !== Infinity) next = Math.min(next ?? Infinity, meshAlarmAt(meshExpiry));
    if (next !== null && (current === null || next < current)) {
      await this.ctx.storage.setAlarm(next);
    }
  }
  async body(request) {
    const reader = request.body?.getReader();
    if (!reader) throw new Error("body");
    const chunks = [];
    let size = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > MAX_FRAME) { await reader.cancel(); throw new Error("body"); }
      chunks.push(value);
    }
    const bytes = new Uint8Array(size);
    let offset = 0;
    for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.length; }
    const value = JSON.parse(decoder.decode(bytes));
    if (!object(value)) throw new Error("body");
    for (const key of ["pairing_code", "client_blob", "slot_id", "slot_token_hash", "host_reply_blob"]) {
      if (key in value && typeof value[key] !== "string") throw new Error("body");
    }
    return value;
  }
  async http(request) {
    if (new URL(request.url).pathname === "/__internal/blob-auth" && request.method === "POST") {
      return authorizeBlob(this, request);
    }
    const mesh = await meshHTTP(this, request);
    if (mesh) return mesh;
    if (new URL(request.url).pathname === "/__internal/account-effects" && request.method === "POST") {
      await applyEffect(this, await request.json());
      return json(204);
    }
    const target = route(request);
    if (!target) return error(404, "not_found");
    const { path, url } = target;
    if (path === "ws/host" || path === "ws/device") return this.upgrade(request, path, url);
    if (!["pair/redeem", "pair/status"].includes(path)) {
      const auth = await hostAuth(this, target.host, bearer(request));
      if (!auth.authorized) return error(auth.configured ? 401 : 503, auth.configured ? "unauthorized" : "unconfigured");
    }
    if (path === "slots/import") {
      if (request.method !== "POST") return error(405, "method_not_allowed");
      let body;
      try { body = await this.body(request); } catch { return error(400, "invalid_body"); }
      if (!ID.test(body.slot_id ?? "") || !/^[a-fA-F0-9]{64}$/.test(body.slot_token_hash ?? "")) return error(400, "invalid_body");
      if (this.store.get("slot", body.slot_id)) return error(409, "slot_exists");
      invalidateMeshState(this);
      await this.store.commit([["slot", body.slot_id, { hash: body.slot_token_hash.toLowerCase() }]]);
      return json(201, { status: "imported" });
    }
    if (["pair/redeem", "pair/status"].includes(path) && !this.env.HOST_TOKEN) {
      const auth = await hostAuth(this, target.host, "");
      if (!auth.configured) return error(503, "unconfigured");
    }
    const now = Date.now();
    if (path === "pair/status") {
      if (request.method !== "GET") return error(405, "method_not_allowed");
      const pair = this.store.get("pair", url.searchParams.get("code"));
      if (!pair) return error(404, "not_found");
      if (!pair.redeem_hash || !equal(await hash(bearer(request)), pair.redeem_hash)) return error(401, "unauthorized");
      if (pair.expires <= now) return error(410, "expired");
      if (!["approved", "rejected"].includes(pair.status)) return json(200, { status: "pending" });
      invalidateMeshState(this);
      await this.store.commit([["pair", pair.pairing_code, undefined]]);
      return json(200, pair.status === "approved"
        ? { status: pair.status, slot_id: pair.slot_id, host_reply_blob: pair.host_reply_blob }
        : { status: pair.status });
    }
    if (path === "pair/pending") {
      if (request.method !== "GET") return error(405, "method_not_allowed");
      if (this.store.nextPairExpiry() !== null && this.store.nextPairExpiry() <= now) await this.store.prunePairs(now);
      return json(200, { pending: this.store.list("pair").map(row => row.value)
        .filter(p => p.status === "redeemed" && p.expires > now)
        .map(p => ({ pairing_code: p.pairing_code, expires_at: iso(p.expires), status: "pending", client_blob: p.client_blob })) });
    }
    if (path === "slots") {
      if (request.method !== "GET") return error(405, "method_not_allowed");
      return json(200, { slots: this.store.list("slot").map(row => ({ slot_id: row.id })) });
    }
    if (/^slots\/[^/]+$/.test(path)) {
      if (request.method !== "DELETE") return error(405, "method_not_allowed");
      const slot = path.slice(6);
      const changes = [["slot", slot, undefined],
        ["bucket", "host/" + slot, undefined], ["bucket", "device/" + slot, undefined]];
      for (const row of this.store.list("envelope")) {
        if (row.value.slot_id === slot) changes.push(["envelope", row.id, undefined]);
      }
      invalidateMeshState(this);
      await this.store.commit(changes);
      const ws = this.devices.get(slot);
      if (ws) this.detach(ws, 4001);
      await this.updateAlarm();
      return json(204);
    }
    if (!["pair/create", "pair/redeem", "pair/approve", "pair/reject"].includes(path)) return error(404, "not_found");
    if (request.method !== "POST") return error(405, "method_not_allowed");
    if (path === "pair/create") {
      if (request.body) {
        try { await this.body(request); } catch { return error(400, "invalid_body"); }
      }
      await this.store.prunePairs(now);
      const code = randomToken();
      const pair = { pairing_code: code, expires: now + 300000, status: "created" };
      invalidateMeshState(this);
      await this.store.commit([["pair", code, pair]]);
      return json(201, { pairing_code: code, expires_at: iso(pair.expires) });
    }
    let body;
    try { body = await this.body(request); } catch { return error(400, "invalid_body"); }
    if (path === "pair/redeem") {
      const bucket = this.store.bucket("redeem", 10, 10 / 60, now);
      await this.store.commit([bucket.change]);
      if (!bucket.allowed) return error(429, "rate_limited");
    }
    const pair = this.store.get("pair", body.pairing_code);
    if (!pair) return error(404, "not_found");
    if (pair.expires <= now) return error(410, "expired");
    if (path === "pair/redeem") {
      if (pair.status !== "created") return error(409, "already_redeemed");
      if (!body.client_blob) return error(400, "invalid_body");
      const ticket = randomToken();
      const next = { ...pair, status: "redeemed", client_blob: body.client_blob, redeem_hash: await hash(ticket) };
      invalidateMeshState(this);
      await this.store.commit([["pair", pair.pairing_code, next]]);
      this.emit(this.host, { type: "pair_redeemed", pairing_code: pair.pairing_code, client_blob: body.client_blob });
      return json(202, { status: "pending", redeem_ticket: ticket });
    }
    if (pair.status !== "redeemed") return error(409, "not_pending");
    if (path === "pair/reject") {
      invalidateMeshState(this);
      await this.store.commit([["pair", pair.pairing_code, { ...pair, status: "rejected" }]]);
      return json(200, { status: "rejected" });
    }
    if (!ID.test(body.slot_id ?? "") || !/^[a-fA-F0-9]{64}$/.test(body.slot_token_hash ?? "") || !body.host_reply_blob) {
      return error(400, "invalid_body");
    }
    if (this.store.get("slot", body.slot_id)) return error(409, "slot_exists");
    invalidateMeshState(this);
    await this.store.commit([
      ["pair", pair.pairing_code, { ...pair, status: "approved", slot_id: body.slot_id, host_reply_blob: body.host_reply_blob }],
      ["slot", body.slot_id, { hash: body.slot_token_hash.toLowerCase() }],
    ]);
    return json(200, { status: "approved" });
  }
  async upgrade(request, path, url) {
    if (request.method !== "GET") return error(405, "method_not_allowed");
    const raw = url.searchParams.get("after_seq") ?? "";
    if (raw && (!/^[0-9]+$/.test(raw) || BigInt(raw) > UINT64_MAX)) return error(400, "invalid_cursor");
    const after = BigInt(raw || "0");
    const offered = (request.headers.get("Sec-WebSocket-Protocol") ?? "").split(",").map(s => s.trim());
    const supported = offered.includes(PROTOCOL);
    let token = "";
    for (const item of offered) {
      if (item.startsWith("ws-auth.")) {
        try { token = decoder.decode(decode64(item.slice(8))); } catch { /* Invalid credentials. */ }
      }
    }
    const toHost = path === "ws/host";
    const slot = toHost ? "" : url.searchParams.get("slot") ?? "";
    if (toHost) {
      const host = route(request).host;
      let auth = await hostAuth(this, host, bearer(request));
      if (!auth.authorized && supported && token) auth = await hostAuth(this, host, token);
      if (!auth.authorized) return error(auth.configured ? 401 : 503, auth.configured ? "unauthorized" : "unconfigured");
    } else {
      await hostAuth(this, route(request).host, "");
      const row = this.store.get("slot", slot);
      if (!supported || !token || !row || !equal(await hash(token), row.hash)) return error(401, "unauthorized");
    }
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") return error(426, "upgrade_required");
    invalidateMeshState(this);
    const queue = this.store.queue(toHost, slot, Date.now());
    await this.store.commit(queue.changes);
    const [client, ws] = Object.values(new WebSocketPair());
    ws.binaryType = "arraybuffer";
    this.ctx.acceptWebSocket(ws);
    ws.serializeAttachment({ role: toHost ? "host" : "device", slot, connected: Date.now(), closed: false });
    const old = toHost ? this.host : this.devices.get(slot);
    if (old) {
      // Replacement keeps a device continuously online.
      if (toHost) this.host = null;
      else this.devices.delete(slot);
      this.detach(old, 1000);
    }
    if (toHost) this.host = ws;
    else this.devices.set(slot, ws);
    if (after > 0n && after < BigInt(queue.earliest) - 1n) this.emit(ws, { type: "gap_detected", earliest_seq: queue.earliest });
    for (const value of this.store.drain(queue.key, after)) {
      this.emit(ws, this.envelope(value, toHost));
      if (ws.readyState !== 1) break;
    }
    this.emit(ws, { type: "flush_complete", head_seq: queue.head });
    if (toHost) for (const id of this.devices.keys()) this.presence(id, "device_online");
    else if (!old && this.devices.get(slot) === ws) this.presence(slot, "device_online");
    await this.updateAlarm();
    return new Response(null, { status: 101, webSocket: client, headers: supported ? { "Sec-WebSocket-Protocol": PROTOCOL } : {} });
  }
  envelope(value, toHost) {
    return { type: "envelope", envelope_id: value.envelope_id, seq: BigInt(value.seq),
      ciphertext: value.ciphertext, created_at: iso(value.at), ...(toHost ? { slot_id: value.slot_id } : {}) };
  }
  webSocketMessage(ws, message) {
    if (ws.deserializeAttachment()?.role === "mesh") return meshMessage(this, ws, message);
    return this.serial(async () => {
      try { await this.message(ws, message); }
      catch (cause) { this.emit(ws, { type: "error", code: storageCode(cause) }); }
      await this.updateAlarm();
    });
  }
  async message(ws, message) {
    const meta = ws.deserializeAttachment();
    if (!meta || meta.closed || (meta.role === "host" ? this.host !== ws : this.devices.get(meta.slot) !== ws)) return;
    const size = typeof message === "string" ? encoder.encode(message).length : message.byteLength;
    if (size > MAX_FRAME) { this.detach(ws, 1009); return; }
    if (typeof message !== "string") { this.detach(ws, 1003); return; }
    // Normal heartbeats are intercepted without waking the object.
    if (message === "ping") { this.emit(ws, "pong"); return; }
    let frame;
    try { frame = parseFrame(message); } catch { frame = null; }
    const toHost = meta.role === "device";
    const slot = toHost ? meta.slot : frame?.slot_id;
    const fail = code => this.emit(ws, { type: "error", code,
      ...(typeof frame?.envelope_id === "string" && frame.envelope_id ? { envelope_id: frame.envelope_id } : {}),
      ...(!toHost && typeof slot === "string" && slot ? { slot_id: slot } : {}) });
    if (!object(frame)) { fail("invalid_frame"); return; }
    if (frame.type === "ack") {
      if (typeof frame.up_to_seq !== "bigint") { fail("invalid_frame"); return; }
      const queue = this.store.queue(!toHost, meta.slot, Date.now());
      try {
        await this.store.commit([...queue.changes, ...queue.live.filter(row => BigInt(row.value.seq) <= frame.up_to_seq).map(row => ["envelope", row.id, undefined])]);
      } catch (cause) { fail(storageCode(cause)); }
      return;
    }
    if (frame.type !== "send") { fail("invalid_frame"); return; }
    if (typeof frame.envelope_id !== "string" || !ID.test(frame.envelope_id)) { fail("invalid_envelope_id"); return; }
    if (!this.store.get("slot", slot)) { fail("unknown_slot"); return; }
    let decoded;
    try { decoded = decode64(frame.ciphertext); } catch { fail("invalid_ciphertext"); return; }
    if (decoded.length > 65536) { fail("payload_too_large"); return; }
    const now = Date.now();
    const bucket = this.store.bucket((toHost ? "host/" : "device/") + slot, 20, 1, now);
    if (!bucket.allowed) {
      try { await this.store.commit([bucket.change]); fail("rate_limited"); }
      catch (cause) { fail(storageCode(cause)); }
      return;
    }
    const queue = this.store.queue(toHost, slot, now);
    const duplicate = queue.live.find(row => row.value.slot_id === slot && row.value.envelope_id === frame.envelope_id);
    if (!duplicate && queue.head === UINT64_MAX) { fail("store_error"); return; }
    const value = duplicate?.value ?? { queue: queue.key, slot_id: slot, envelope_id: frame.envelope_id,
      seq: (queue.head + 1n).toString(), ciphertext: frame.ciphertext, at: now };
    const changes = [...queue.changes, bucket.change];
    if (!duplicate) {
      changes.push(["head", queue.key, value.seq], ["envelope", queue.key + "/" + value.seq.toString().padStart(20, "0"), value]);
      for (const row of queue.live.slice(0, Math.max(0, queue.live.length + 1 - 1000))) changes.push(["envelope", row.id, undefined]);
    }
    try { await this.store.commit(changes); } catch (cause) { fail(storageCode(cause)); return; }
    this.emit(ws, { type: "accepted", envelope_id: value.envelope_id, seq: BigInt(value.seq), ...(!toHost ? { slot_id: slot } : {}) });
    if (!duplicate) this.emit(toHost ? this.host : this.devices.get(slot), this.envelope(value, toHost));
  }
  webSocketClose(ws, code) {
    return this.serial(async () => { this.detach(ws, code); await this.updateAlarm(); });
  }
  webSocketError(ws) {
    return this.serial(async () => { this.detach(ws, 1011); await this.updateAlarm(); });
  }
  alarm() {
    return this.serial(async () => {
      for (const ws of this.devices.values()) {
        const meta = ws.deserializeAttachment();
        const last = this.ctx.getWebSocketAutoResponseTimestamp(ws)?.getTime() ?? meta.connected;
        if (Date.now() - last > 90000) this.detach(ws, 1001);
      }
      await this.store.prunePairs(Date.now());
      await this.store.pruneMesh(Date.now());
      await this.updateAlarm({ fired: true });
    });
  }
}
