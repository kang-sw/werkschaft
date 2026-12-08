import { storageCode, storageError } from "./storage-error.js";
import { RelayStore } from "./store.js";
import { meshSnapshot, postMeshPause, meshEffectChanges, deliverMeshEffects, withMeshMutation } from "./mesh-directory.js";
import {
  Roster, canonicalEnrollment, enrollmentID, recordID, validateSigned,
  activeDiff, hash, decode64, equal, fail, status, parseJSON, verifyRequest,
} from "./account-records.js";

const MAX_BODY = 96 * 1024;
const decoder = new TextDecoder("utf-8", { fatal: true });
const ID = /^[A-Za-z0-9_-]{1,64}$/;
const HOST = /^[a-z0-9_-]{8,64}$/;
const iso = at => new Date(at).toISOString().replace(".000Z", "Z");
const object = value => value !== null && typeof value === "object" && !Array.isArray(value);
const exact = (value, keys) => object(value) && Object.keys(value).length === keys.length &&
  keys.every(key => Object.hasOwn(value, key));
const json = (code, value) => new Response(value === undefined ? null : JSON.stringify(value), {
  status: code, headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
});
const error = (code, name) => json(code, { error: name });
const bearer = request => /^Bearer (.+)$/.exec(request.headers.get("Authorization") ?? "")?.[1] ?? "";
const browserRoutes = new Set(["enrollments", "roster", "certs", "revocations", "grants", "mesh-pause"]);
const authHeaders = ["X-WS-Device", "X-WS-Timestamp", "X-WS-Nonce", "X-WS-Signature"];
function withCORS(response) {
  const headers = new Headers(response.headers);
  headers.set("Access-Control-Allow-Origin", "*");
  headers.set("Access-Control-Allow-Methods", "GET, POST, OPTIONS");
  headers.set("Access-Control-Allow-Headers", "Content-Type, Authorization, " + authHeaders.join(", "));
  headers.set("Access-Control-Max-Age", "86400");
  return new Response(response.body, { status: response.status, headers });
}
export function directory(env) {
  return env.ACCOUNT_DIR.get(env.ACCOUNT_DIR.idFromName("account"));
}
export function internalRequest(path, body) {
  return new Request("https://directory.internal/__internal/" + path, body === undefined ? {} : {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
}
async function readBody(request) {
  const reader = request.body?.getReader();
  if (!reader) return "";
  const chunks = [];
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    size += value.byteLength;
    if (size > MAX_BODY) { await reader.cancel(); throw new Error("body"); }
    chunks.push(value);
  }
  const bytes = new Uint8Array(size);
  let offset = 0;
  for (const part of chunks) { bytes.set(part, offset); offset += part.length; }
  return decoder.decode(bytes);
}

export class AccountDirectoryDO {
  constructor(ctx, env) {
    this.ctx = ctx;
    this.env = env;
    // Type 4 immutable roster rows and Type 2 directory/outbox records use
    // the platform's held SQLite connection; commits contain only row deltas.
    this.store = new RelayStore(ctx.storage);
    this.roster = null;
    this.meshFence = 0;
    this.tail = Promise.resolve();
    this.ready = this.load();
  }
  async load() {
    const root = this.store.get("root", "account");
    if (!root) return;
    const roster = await Roster.create(root);
    await roster.extend(this.store.list("entry").map(row => row.value));
    this.roster = roster;
  }
  serial(operation) {
    const result = this.tail.then(() => this.ready).then(operation);
    this.tail = result.catch(() => {});
    return result;
  }
  fetch(request) {
    const url = new URL(request.url);
    // Pure committed-snapshot reads must not queue behind a mutation waiting
    // on relay effects: a relay may itself be awaiting this authentication.
    if (["/__internal/host-auth", "/__internal/health", "/__internal/mesh-state"].includes(url.pathname)) {
      return this.readInternal(request).catch(storageError);
    }
    const route = url.pathname.startsWith("/v1/account/") ? url.pathname.slice(12) : "";
    const cors = browserRoutes.has(route);
    if (cors && request.method === "OPTIONS") return Promise.resolve(withCORS(json(204)));
    return this.serial(async () => {
      try { return await this.http(request, route, url); }
      finally { await this.updateAlarm(); }
    }).catch(e => e.code && storageCode(e) !== "quota_exceeded" ? error(status(e.code), e.code) : storageError(e))
      .then(response => cors ? withCORS(response) : response);
  }
  async readInternal(request) {
    await this.ready;
    if (this.store.failed) throw new Error("store unavailable");
    if (new URL(request.url).pathname === "/__internal/mesh-state") return meshSnapshot(this, request);
    if (new URL(request.url).pathname === "/__internal/health") {
      return json(200, { account_claimed: this.roster !== null, account_id: this.roster?.accountID ?? "" });
    }
    const { host, token } = JSON.parse(await request.text());
    const tokenHash = token ? await hash(token) : "";
    if (this.store.failed) throw new Error("store unavailable");
    const sub = this.roster?.hostByID(host);
    return json(200, {
      authorized: Boolean(token && sub?.active && equal(tokenHash, sub.token_hash)),
      configured: Boolean(sub && !sub.revoked),
      effects: this.store.list("effect").map(row => row.value).filter(effect => effect.host === host),
    });
  }
  async http(request, route, url) {
    if (this.store.failed) throw new Error("store unavailable");
    if (url.pathname === "/__internal/register-host" && request.method === "POST") {
      const { host, token, protocols } = JSON.parse(await request.text());
      if (!HOST.test(host ?? "")) return error(400, "invalid_body");
      // Certificates already enumerate account hosts. Track authenticated
      // legacy hosts too, so device cleanup reaches their account slots.
      // Arbitrary unauthenticated IDs must never grow this durable fanout set.
      let legacy = Boolean(token && this.env.HOST_TOKEN && equal(token, this.env.HOST_TOKEN));
      if (!legacy && this.env.HOST_TOKEN && typeof protocols === "string") {
        const offered = protocols.split(",").map(value => value.trim());
        if (offered.includes("ws-remote-relay.v1")) {
          for (const item of offered) {
            if (!item.startsWith("ws-auth.")) continue;
            try { legacy ||= equal(decoder.decode(decode64(item.slice(8))), this.env.HOST_TOKEN); } catch { /* Invalid carrier. */ }
          }
        }
      }
      if (legacy && !this.store.get("host", host)) {
        if (this.roster) await withMeshMutation(this, [host], () => this.store.commit([["host", host, true]]));
        else await this.store.commit([["host", host, true]]);
      }
      return json(204);
    }
    const methods = { bootstrap: "POST", enroll: "POST", certs: "POST", revocations: "POST",
      enrollments: "GET", roster: "GET", grants: request.method === "GET" ? "GET" : "POST",
      "mesh-pause": request.method === "GET" ? "GET" : "POST" };
    if (!Object.hasOwn(methods, route)) return error(404, "not_found");
    if (request.method !== methods[route]) return error(405, "method_not_allowed");
    let text, readError;
    try { text = await readBody(request); } catch (e) { readError = e; }
    const body = () => {
      if (readError) fail("invalid_record");
      try { return parseJSON(text); } catch { fail("invalid_record"); }
    };
    if (route === "bootstrap" || route === "enroll") {
      const bucket = this.store.bucket(route, 10, 10 / 60, Date.now());
      await this.store.commit([bucket.change]);
      if (!bucket.allowed) fail("rate_limited");
    }
    if (route === "bootstrap") return this.bootstrap(request, body);
    if (route === "enroll") return this.enroll(body);
    if (route === "mesh-pause" && request.method === "POST") return postMeshPause(this, body);
    if (route === "certs" || route === "revocations") {
      if (!this.roster) fail("unclaimed");
      const signed = await validateSigned(body());
      if (signed.record.type !== (route === "certs" ? "cert" : "revoke")) fail("invalid_record");
      return this.append(signed);
    }
    if (route === "grants" && request.method === "POST") return this.postGrant(request, body);
    let after = 0;
    if (route === "roster") {
      const raw = url.searchParams.get("after_seq") ?? "";
      if (raw && (!/^[0-9]+$/.test(raw) || !Number.isSafeInteger(Number(raw)))) return error(400, "invalid_body");
      after = Number(raw || 0);
    }
    if (readError) return error(400, "invalid_body");
    let device;
    if (route === "grants" || !await this.accountHost(request)) {
      device = await this.deviceRequest(request, text, url);
    }
    if (route === "roster") return json(200, {
      account_id: this.roster.accountID, root_pub: this.roster.rootPub,
      head: this.roster.head(), entries: this.roster.entries(after),
    });
    if (route === "enrollments") return json(200, { enrollments: this.store.list("enrollment")
      .map(row => row.value).filter(row => Date.parse(row.expires_at) > Date.now()) });
    if (route === "mesh-pause") return json(200, { pause: this.store.get("mesh-pause", "current") ?? null });
    return json(200, { grants: this.store.list("grant").map(row => row.value)
      .filter(row => row.device_id === device).sort((a, b) => a.host_id < b.host_id ? -1 : a.host_id > b.host_id ? 1 : 0) });
  }
  async bootstrap(request, body) {
    if (!this.env.ACCOUNT_BOOTSTRAP_TOKEN) fail("unconfigured");
    if (!equal(bearer(request), this.env.ACCOUNT_BOOTSTRAP_TOKEN)) fail("unauthorized");
    if (this.roster) fail("already_claimed");
    const value = body();
    if (!exact(value, ["root_pub", "host_cert"])) fail("invalid_record");
    const signed = await validateSigned(value.host_cert);
    if (signed.record.type !== "cert" || signed.record.kind !== "host" ||
      signed.record.issuer !== "root:" + value.root_pub) fail("invalid_record");
    decode64(value.root_pub, 32);
    const next = await Roster.create(value.root_pub);
    const { entry } = await next.append(signed);
    const hosts = [entry.record.subject_id, ...this.store.list("host").map(row => row.id)];
    await withMeshMutation(this, hosts, async () => {
      await this.store.commit([["root", "account", value.root_pub], ["entry", this.entryKey(entry.seq), entry]]);
      this.roster = next;
    });
    return json(201, { account_id: next.accountID, record_id: await recordID(entry.record),
      seq: entry.seq, head: next.head() });
  }
  async enroll(body) {
    if (!this.roster) fail("unclaimed");
    const value = body();
    const fields = ["account_id", "host_id", "host_label", "x25519_pub", "ed25519_pub", "token_hash"];
    if (!exact(value, fields)) fail("invalid_record");
    const enrollment = { v: 1, type: "enroll", ...value };
    await canonicalEnrollment(enrollment);
    if (value.account_id !== this.roster.accountID) fail("account_mismatch");
    if (this.roster.subject(value.ed25519_pub)?.revoked) fail("revoked_subject");
    for (const sub of this.roster.subjects()) {
      if (sub.kind === "host" && !sub.revoked && sub.ed25519_pub !== value.ed25519_pub &&
        sub.subject_id === value.host_id) fail("subject_conflict");
    }
    for (const { record: cert } of this.roster.entries()) {
      if (cert.type === "cert" && cert.kind === "host" && cert.ed25519_pub !== value.ed25519_pub &&
        cert.token_hash === value.token_hash && !this.roster.subject(cert.ed25519_pub)?.revoked) fail("token_conflict");
    }
    const id = await enrollmentID(enrollment);
    const old = this.store.get("enrollment", id);
    if (old && Date.parse(old.expires_at) > Date.now()) return json(202, { enrollment_id: id, expires_at: old.expires_at });
    const pending = this.store.list("enrollment");
    if (pending.filter(row => Date.parse(row.value.expires_at) > Date.now()).length >= 128) fail("rate_limited");
    const expires_at = iso(Date.now() + 600000);
    const { account_id: ignored, ...fieldsOnly } = value;
    void ignored;
    const changes = pending.filter(row => row.id !== id && Date.parse(row.value.expires_at) <= Date.now())
      .map(row => ["enrollment", row.id, undefined]);
    await withMeshMutation(this, [value.host_id], async () => {
      // Schedule before the data commit so a crash cannot strand a new expiry.
      await this.armAt(Date.now() + 600000);
      await this.store.commit([...changes, ["enrollment", id, { enrollment_id: id, expires_at, ...fieldsOnly }]]);
    });
    return json(202, { enrollment_id: id, expires_at });
  }
  entryKey(seq) { return String(seq).padStart(16, "0"); }
  async append(signed) {
    const before = this.roster;
    const next = before.clone();
    const { entry, existed } = await next.append(signed);
    if (!existed) {
      const changes = [["entry", this.entryKey(entry.seq), entry]];
      const diff = activeDiff(before.subjects(), next.subjects());
      const removed = diff.map(change => change.after).filter(sub => sub && !sub.active);
      const removedHosts = removed.filter(sub => sub.kind === "host" && !next.hostByID(sub.subject_id)?.active).map(sub => sub.subject_id);
      changes.push(...meshEffectChanges(this, next, { removed: removedHosts }));
      const hosts = new Set(this.store.list("host").map(row => row.id));
      for (const sub of next.subjects()) if (sub.kind === "host") hosts.add(sub.subject_id);
      const slots = [];
      for (const sub of removed) {
        if (sub.kind === "device") slots.push("acct-" + (await hash(decode64(sub.ed25519_pub, 32))).slice(0, 16));
      }
      let hasEffects = false;
      for (const host of hosts) {
        const all = removed.some(sub => sub.kind === "host" && sub.subject_id === host);
        if (!all && !slots.length) continue;
        const effect = { host, seq: entry.seq, all, slots };
        changes.push(["effect", this.entryKey(entry.seq) + "/" + host, effect]);
        hasEffects = true;
      }
      for (const row of this.store.list("grant")) {
        if (removed.some(sub => sub.kind === "host" ? row.value.host_id === sub.subject_id : row.value.device_id === sub.subject_id)) {
          changes.push(["grant", row.id, undefined]);
        }
      }
      if (entry.record.type === "cert" && entry.record.kind === "host") {
        for (const row of this.store.list("enrollment")) {
          if (row.value.host_id === entry.record.subject_id && row.value.ed25519_pub === entry.record.ed25519_pub) {
            changes.push(["enrollment", row.id, undefined]);
          }
        }
      }
      const activeBefore = before.subjects().filter(sub => sub.kind === "host" && sub.active).map(sub => sub.subject_id);
      const activeNext = next.subjects().filter(sub => sub.kind === "host" && sub.active).map(sub => sub.subject_id);
      const affected = new Set([...activeBefore, ...activeNext]);
      if (entry.record.kind === "host" && entry.record.subject_id) affected.add(entry.record.subject_id);
      if (removed.some(sub => sub.kind === "device")) {
        for (const row of this.store.list("host")) affected.add(row.id);
      }
      await withMeshMutation(this, [...affected], async () => {
        if (hasEffects || removedHosts.length) await this.armAt(Date.now() + 60000);
        await this.store.commit(changes);
        // Authorization always uses the committed log, independently of fanout.
        this.roster = next;
        await this.deliverEffects();
        if (!await deliverMeshEffects(this)) fail("store_error");
      });
    } else {
      // Idempotent reposts also retry an interrupted delivery before responding.
      await this.deliverEffects();
      if (!await deliverMeshEffects(this)) fail("store_error");
    }
    return json(existed ? 200 : 201, { record_id: await recordID(entry.record),
      seq: entry.seq, head: this.roster.head() });
  }
  async deliverEffects() {
    const blocked = new Set();
    for (const row of this.store.list("effect")) {
      if (blocked.has(row.value.host)) continue;
      try {
        const target = this.env.RELAY_DO.get(this.env.RELAY_DO.idFromName(row.value.host));
        const response = await target.fetch(internalRequest("account-effects", row.value));
        if (!response.ok) { blocked.add(row.value.host); continue; }
      } catch { blocked.add(row.value.host); continue; }
      await this.store.commit([["effect", row.id, undefined]]);
    }
  }
  async accountHost(request) {
    const token = bearer(request);
    if (!token) return "";
    const tokenHash = await hash(token);
    return this.roster?.subjects().find(sub => sub.kind === "host" && sub.active &&
      equal(tokenHash, sub.token_hash))?.subject_id ?? "";
  }
  async deviceRequest(request, text, url) {
    const headers = Object.fromEntries(authHeaders.map(key => [key, request.headers.get(key) ?? ""]));
    const sub = this.roster?.subjects().find(s => s.kind === "device" && s.active &&
      s.subject_id === headers["X-WS-Device"]);
    if (!sub) fail("unauthorized");
    await verifyRequest(sub.ed25519_pub, request.method, url.pathname + url.search, await hash(text), headers);
    if (Math.abs(Date.now() / 1000 - Number(headers["X-WS-Timestamp"])) > 120) fail("stale_request");
    const nonceKey = JSON.stringify([sub.subject_id, headers["X-WS-Nonce"]]);
    const old = this.store.get("nonce", nonceKey);
    if (old !== undefined && Date.now() - old < 300000) fail("replayed_request");
    // Each accepted request keeps its durable nonce; cleanup belongs to the
    // alarm, so reads never delete unrelated expired rows or weaken replay checks.
    await this.armAt(Date.now() + 300000);
    await this.store.commit([["nonce", nonceKey, Date.now()]]);
    return sub.subject_id;
  }
  async postGrant(request, body) {
    const host = await this.accountHost(request);
    if (!host) fail("unauthorized");
    let value;
    try { value = body(); } catch { return error(400, "invalid_body"); }
    if (typeof value?.host_id === "string" && value.host_id && value.host_id !== host) return error(403, "host_mismatch");
    try {
      if (!exact(value, ["grant_id", "host_id", "device_id", "slot_id", "nonce", "sealed"]) ||
        !Object.values(value).every(v => typeof v === "string") ||
        !ID.test(value.grant_id) || !ID.test(value.slot_id) || !value.host_id || !value.device_id ||
        decode64(value.nonce).length !== 16 || decode64(value.sealed).length > 8192) return error(400, "invalid_body");
    } catch { return error(400, "invalid_body"); }
    if (value.host_id !== host) return error(403, "host_mismatch");
    if (!this.roster.subjects().some(sub => sub.kind === "device" && sub.subject_id === value.device_id && sub.active)) {
      return error(404, "unknown_device");
    }
    await withMeshMutation(this, [host], () =>
      this.store.commit([["grant", JSON.stringify([host, value.device_id]), value]]));
    return json(201, { status: "stored" });
  }
  async armAt(at) {
    const current = await this.ctx.storage.getAlarm();
    if (current === null || current > at) await this.ctx.storage.setAlarm(at);
  }
  async updateAlarm() {
    // An uncertain commit may contain new expiries/outbox rows absent from
    // the unpublished cache. Keep their pre-armed alarm until reconstruction.
    if (this.store.failed) return;
    const current = await this.ctx.storage.getAlarm();
    let next = Infinity;
    for (const row of this.store.list("enrollment")) next = Math.min(next, Date.parse(row.value.expires_at));
    for (const row of this.store.list("nonce")) next = Math.min(next, row.value + 300000);
    if (this.store.list("effect").length || this.store.list("mesh-effect").length) next = Math.min(next, current ?? Infinity, Date.now() + 60000);
    if (next === Infinity) {
      if (current !== null) await this.ctx.storage.deleteAlarm();
    } else if (current !== next) await this.ctx.storage.setAlarm(next);
  }
  alarm() {
    return this.serial(async () => {
      const changes = this.store.list("enrollment").filter(row => Date.parse(row.value.expires_at) <= Date.now())
        .map(row => ["enrollment", row.id, undefined]);
      changes.push(...this.store.list("nonce").filter(row => Date.now() - row.value >= 300000)
        .map(row => ["nonce", row.id, undefined]));
      try {
        await this.store.commit(changes);
        await this.deliverEffects();
        await deliverMeshEffects(this);
      } finally { await this.updateAlarm(); }
    });
  }
}
