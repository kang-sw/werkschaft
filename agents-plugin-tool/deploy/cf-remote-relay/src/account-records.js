// Pure account protocol primitives. Storage, clock skew and replay checks belong
// to the caller; signing and chain semantics are shared with the native client.
export const ZERO_HASH = "0".repeat(64);
const RECORD_DOMAIN = "ws-remote-account-v1/record\n";
const REQUEST_DOMAIN = "ws-remote-account-v1/request\n";
const utf8 = new TextEncoder();
const copy = value => value === undefined ? undefined : structuredClone(value);
const integer = n => Number.isSafeInteger(n) && n >= 0 && !Object.is(n, -0);
const hex = (s, n) => typeof s === "string" && s.length === n && /^[0-9a-f]+$/.test(s);
const hostID = s => typeof s === "string" && /^[a-z0-9_-]{8,64}$/.test(s);
const nonceOK = s => typeof s === "string" && /^[A-Za-z0-9_-]{16,64}$/.test(s);

export function fail(code) { throw Object.assign(new Error(code), { code }); }
export function status(code) {
  if (code === "invalid_record") return 400;
  if (["unauthorized", "stale_request", "replayed_request"].includes(code)) return 401;
  if (["unknown_issuer", "invalid_signature", "issuer_invalid", "not_approver"].includes(code)) return 403;
  if (code === "unknown_subject") return 404;
  if (["account_mismatch", "revoked_subject", "subject_conflict", "token_conflict", "head_mismatch", "unclaimed", "already_claimed", "stale_pause"].includes(code)) return 409;
  if (code === "rate_limited") return 429;
  if (code === "unconfigured") return 503;
  return 500;
}
export async function hash(value) {
  const bytes = typeof value === "string" ? utf8.encode(value) : value;
  return Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)), b => b.toString(16).padStart(2, "0")).join("");
}
export function equal(a, b) {
  if (typeof a !== typeof b || a == null || b == null) return false;
  let different = a.length ^ b.length;
  for (let i = 0; i < Math.max(a.length, b.length); i++) {
    different |= typeof a === "string" ? (a.charCodeAt(i) || 0) ^ (b.charCodeAt(i) || 0) : (a[i] || 0) ^ (b[i] || 0);
  }
  return different === 0;
}
export function decode64(s, length) {
  if (typeof s !== "string" || !/^[A-Za-z0-9_-]*$/.test(s) || s.length % 4 === 1) fail("invalid_record");
  let raw;
  try { raw = atob(s.replace(/-/g, "+").replace(/_/g, "/")); } catch { fail("invalid_record"); }
  const bytes = Uint8Array.from(raw, c => c.charCodeAt(0));
  const encoded = btoa(raw).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  if (encoded !== s || (length !== undefined && bytes.length !== length)) fail("invalid_record");
  return bytes;
}
function unicodeOK(s) {
  if (typeof s !== "string") return false;
  for (const char of s) {
    const cp = char.codePointAt(0);
    if (cp >= 0xd800 && cp <= 0xdfff) return false;
  }
  return true;
}
function textOK(s) { return unicodeOK(s) && !/[\u0000-\u001f\u007f\u2028\u2029]/u.test(s); }
function labelOK(s) { return textOK(s) && utf8.encode(s).length >= 1 && utf8.encode(s).length <= 128; }
function issuerOK(s) {
  if (typeof s !== "string") return false;
  if (s.startsWith("cert:")) return hex(s.slice(5), 64);
  if (!s.startsWith("root:")) return false;
  decode64(s.slice(5), 32);
  return true;
}
function fields(value, schema) {
  if (!value || typeof value !== "object" || Array.isArray(value) || Object.keys(value).length !== Object.keys(schema).length) fail("invalid_record");
  for (const [key, type] of Object.entries(schema)) {
    if (!Object.hasOwn(value, key) || typeof value[key] !== type || (type === "number" && !integer(value[key]))) fail("invalid_record");
  }
}
const certFields = { v: "number", type: "string", account_id: "string", kind: "string", subject_id: "string", label: "string", x25519_pub: "string", ed25519_pub: "string", approver: "boolean", token_hash: "string", issuer: "string" };
const revokeFields = { v: "number", type: "string", account_id: "string", subject_ed25519_pub: "string", mode: "string", since_log_seq: "number", since_hash: "string", issuer: "string" };
const enrollFields = { v: "number", type: "string", account_id: "string", host_id: "string", host_label: "string", x25519_pub: "string", ed25519_pub: "string", token_hash: "string" };
const ordered = (r, schema) => JSON.stringify(Object.fromEntries(Object.keys(schema).map(k => [k, r[k]])));

export async function canonical(r) {
  const schema = r?.type === "cert" ? certFields : revokeFields;
  fields(r, schema);
  if (r.v !== 1 || !hex(r.account_id, 32) || !issuerOK(r.issuer)) fail("invalid_record");
  if (r.type === "cert") {
    decode64(r.x25519_pub, 32);
    const ed = decode64(r.ed25519_pub, 32);
    if (!labelOK(r.label)) fail("invalid_record");
    if (r.kind === "host") {
      if (!hostID(r.subject_id) || !hex(r.token_hash, 64)) fail("invalid_record");
    } else if (r.kind === "device") {
      if (r.subject_id !== "dev-" + (await hash(ed)).slice(0, 16) || r.token_hash !== "") fail("invalid_record");
    } else fail("invalid_record");
  } else if (r.type === "revoke") {
    decode64(r.subject_ed25519_pub, 32);
    if (!["retire", "compromised"].includes(r.mode) || !hex(r.since_hash, 64) ||
        (r.mode === "retire" && (r.since_log_seq !== 0 || r.since_hash !== ZERO_HASH))) fail("invalid_record");
  } else fail("invalid_record");
  return ordered(r, schema);
}
export async function canonicalEnrollment(e) {
  fields(e, enrollFields);
  if (e.v !== 1 || e.type !== "enroll" || !hex(e.account_id, 32) || !hostID(e.host_id) || !labelOK(e.host_label) || !hex(e.token_hash, 64)) fail("invalid_record");
  decode64(e.x25519_pub, 32);
  decode64(e.ed25519_pub, 32);
  return ordered(e, enrollFields);
}
export async function recordID(r) { return hash(await canonical(r)); }
export async function enrollmentID(e) { return hash(await canonicalEnrollment(e)); }
export async function sas(e) { return String(parseInt((await enrollmentID(e)).slice(0, 8), 16) % 1000000).padStart(6, "0"); }
export async function entryHash(seq, prev, id) {
  if (!integer(seq) || seq === 0 || !hex(prev, 64) || !hex(id, 64)) return "";
  return hash(JSON.stringify({ seq, prev_hash: prev, record_id: id }));
}
export async function validateSigned(signed) {
  fields(signed, { record: "object", sig: "string" });
  const record = JSON.parse(await canonical(signed.record));
  decode64(signed.sig, 64);
  return { record, sig: signed.sig };
}
async function verify(pub, signature, message, code) {
  try {
    const key = await crypto.subtle.importKey("raw", decode64(pub, 32), "Ed25519", false, ["verify"]);
    if (await crypto.subtle.verify("Ed25519", key, decode64(signature, 64), utf8.encode(message))) return;
  } catch { /* All key, signature and WebCrypto refusals share the wire code. */ }
  fail(code);
}
export async function verifySignature(pub, signed) {
  const bytes = await canonical(signed.record);
  await verify(pub, signed.sig, RECORD_DOMAIN + bytes, "invalid_signature");
}
export function requestCanonical(method, path, bodyHash, ts, nonce) {
  if (!textOK(method) || method === "" || !textOK(path) || path === "" || !hex(bodyHash, 64) || !integer(ts) || !nonceOK(nonce)) fail("unauthorized");
  return JSON.stringify({ method, path, body_sha256: bodyHash, ts, nonce });
}
export async function verifyRequest(pub, method, path, bodyHash, headers) {
  try {
    const ts = headers["X-WS-Timestamp"];
    if (typeof ts !== "string" || !/^(0|[1-9][0-9]*)$/.test(ts) || !integer(Number(ts))) fail("unauthorized");
    if (headers["X-WS-Device"] !== "dev-" + (await hash(decode64(pub, 32))).slice(0, 16)) fail("unauthorized");
    const bytes = requestCanonical(method, path, bodyHash, Number(ts), headers["X-WS-Nonce"]);
    await verify(pub, headers["X-WS-Signature"], REQUEST_DOMAIN + bytes, "unauthorized");
  } catch { fail("unauthorized"); }
}

// JSON.parse discards duplicate names and number spelling and repairs lone
// surrogates. Parse before that information is lost at a signed wire boundary.
export function parseJSON(text) {
  if (typeof text !== "string" || !unicodeOK(text)) fail("invalid_record");
  let at = 0;
  const space = () => { while (/[ \t\r\n]/.test(text[at] || "x")) at++; };
  function string() {
    const start = at++;
    while (at < text.length) {
      const ch = text[at++];
      if (ch === "\\") { at++; continue; }
      if (ch === '"') {
        const value = JSON.parse(text.slice(start, at));
        if (!unicodeOK(value)) fail("invalid_record");
        return value;
      }
    }
    fail("invalid_record");
  }
  function value() {
    space();
    const ch = text[at];
    if (ch === '"') return string();
    if (ch === "{" || ch === "[") {
      at++;
      const object = ch === "{", result = object ? {} : [], keys = new Set();
      const close = object ? "}" : "]";
      space();
      if (text[at] === close) { at++; return result; }
      while (at < text.length) {
        space();
        if (object) {
          if (text[at] !== '"') fail("invalid_record");
          const key = string();
          if (keys.has(key)) fail("invalid_record");
          keys.add(key);
          space();
          if (text[at++] !== ":") fail("invalid_record");
          Object.defineProperty(result, key, { value: value(), writable: true, enumerable: true, configurable: true });
        } else result.push(value());
        space();
        if (text[at] === close) { at++; return result; }
        if (text[at++] !== ",") fail("invalid_record");
      }
      fail("invalid_record");
    }
    for (const [token, result] of [["true", true], ["false", false], ["null", null]]) {
      if (text.startsWith(token, at)) { at += token.length; return result; }
    }
    const match = /^(0|[1-9][0-9]*)/.exec(text.slice(at));
    if (!match || !integer(Number(match[0]))) fail("invalid_record");
    at += match[0].length;
    return Number(match[0]);
  }
  try {
    const result = value();
    space();
    if (at !== text.length) fail("invalid_record");
    return result;
  } catch { fail("invalid_record"); }
}

export class Roster {
  #root;
  #account;
  #log = [];
  #hashes = [];
  #ids = [];
  #evaluation;
  static async create(rootPub) {
    const roster = new Roster();
    roster.#account = (await hash(decode64(rootPub, 32))).slice(0, 32);
    roster.#root = rootPub;
    return roster;
  }
  get rootPub() { return this.#root; }
  get accountID() { return this.#account; }
  clone() {
    const next = new Roster();
    next.#root = this.#root;
    next.#account = this.#account;
    next.#log = this.#log.slice();
    next.#hashes = this.#hashes.slice();
    next.#ids = this.#ids.slice();
    next.#evaluation = this.#evaluation;
    return next;
  }
  head() { return { seq: this.#log.length, hash: this.#hashAt(this.#log.length) }; }
  #hashAt(seq) { return seq === 0 ? ZERO_HASH : this.#hashes[seq - 1]; }
  entries(after = 0) { return this.#log.filter(e => e.seq > after).map(copy); }
  #issuerOK(ev, issuer, seq) {
    if (issuer.startsWith("root:")) return issuer === "root:" + this.#root;
    const id = issuer.slice(5), entry = ev.certs.get(id);
    if (!entry || entry.seq >= seq || !entry.record.approver || !ev.chain.get(id)) return false;
    const rev = ev.rev.get(entry.record.ed25519_pub);
    return !rev || (seq < rev.first && seq <= rev.since);
  }
  #eval() {
    if (this.#evaluation) return this.#evaluation;
    const ev = { certs: new Map(), chain: new Map(), rev: new Map(), subjects: new Map() };
    for (const e of this.#log) {
      const r = e.record;
      if (r.type !== "revoke") continue;
      const bounds = ev.rev.get(r.subject_ed25519_pub) || { first: e.seq, since: Number.MAX_SAFE_INTEGER };
      bounds.first = Math.min(bounds.first, e.seq);
      if (r.mode === "compromised") bounds.since = Math.min(bounds.since, r.since_log_seq);
      ev.rev.set(r.subject_ed25519_pub, bounds);
    }
    const validLatest = new Set();
    for (let i = 0; i < this.#log.length; i++) {
      const e = this.#log[i], c = e.record, id = this.#ids[i];
      if (c.type !== "cert") continue;
      const chain = this.#issuerOK(ev, c.issuer, e.seq);
      ev.chain.set(id, chain);
      ev.certs.set(id, e);
      const key = c.ed25519_pub;
      const s = ev.subjects.get(key) || { approver: false, active: false, revoked: false, certs: [] };
      s.certs.push(id);
      s.latest_seq = e.seq;
      const valid = chain && !ev.rev.has(key);
      if (valid || !validLatest.has(key)) {
        for (const field of ["kind", "subject_id", "label", "x25519_pub", "ed25519_pub", "token_hash"]) s[field] = c[field];
      }
      if (valid) { s.active = true; s.approver ||= c.approver; validLatest.add(key); }
      s.revoked = ev.rev.has(key);
      if (s.revoked) s.token_hash = "";
      ev.subjects.set(key, s);
    }
    this.#evaluation = ev;
    return ev;
  }
  subjects() { return [...this.#eval().subjects.keys()].sort().map(key => this.subject(key)); }
  subject(key) { return copy(this.#eval().subjects.get(key)); }
  certificate(id) {
    const ev = this.#eval(), entry = ev.certs.get(id);
    return entry ? { record: copy(entry.record), chain: ev.chain.get(id), revoked: ev.rev.has(entry.record.ed25519_pub) } : undefined;
  }
  hostByID(id) {
    let found;
    for (const s of this.#eval().subjects.values()) {
      if (s.kind !== "host" || s.subject_id !== id) continue;
      if (!found || (found.revoked && !s.revoked) || (found.revoked === s.revoked && s.latest_seq > found.latest_seq)) found = s;
    }
    return copy(found);
  }
  async append(signed) {
    const s = await validateSigned(signed), r = s.record;
    if (r.type === "cert" && r.ed25519_pub === this.#root) fail("invalid_record");
    if (r.account_id !== this.#account) fail("account_mismatch");
    const ev = this.#eval();
    let signer;
    if (r.issuer.startsWith("root:")) signer = r.issuer.slice(5);
    else {
      const cert = ev.certs.get(r.issuer.slice(5));
      if (!cert) fail("unknown_issuer");
      signer = cert.record.ed25519_pub;
    }
    await verifySignature(signer, s);
    if (r.type === "cert" && ev.rev.has(r.ed25519_pub)) fail("revoked_subject");
    const id = await recordID(r), existing = this.#ids.indexOf(id);
    if (existing !== -1) {
      if (r.type === "cert" && !ev.chain.get(id)) fail("issuer_invalid");
      return { entry: copy(this.#log[existing]), existed: true };
    }
    const seq = this.#log.length + 1;
    if (!integer(seq)) fail("invalid_record");
    if (!this.#issuerOK(ev, r.issuer, seq)) fail("issuer_invalid");
    if (r.type === "cert") {
      for (const e of this.#log) {
        const old = e.record;
        if (old.type !== "cert") continue;
        if (old.ed25519_pub === r.ed25519_pub && (old.kind !== r.kind || old.subject_id !== r.subject_id)) fail("subject_conflict");
        if (old.ed25519_pub !== r.ed25519_pub && old.subject_id === r.subject_id && !ev.rev.has(old.ed25519_pub)) fail("subject_conflict");
      }
      if (r.kind === "host") {
        for (const e of this.#log) {
          const old = e.record;
          if (old.type === "cert" && old.kind === "host" && old.ed25519_pub !== r.ed25519_pub && old.token_hash === r.token_hash && !ev.rev.has(old.ed25519_pub)) fail("token_conflict");
        }
      }
    } else {
      if (!ev.subjects.has(r.subject_ed25519_pub)) fail("unknown_subject");
      if (r.since_log_seq > this.#log.length) fail("invalid_record");
      if (r.since_hash !== this.#hashAt(r.since_log_seq)) fail("head_mismatch");
    }
    const entry = { seq, prev_hash: this.head().hash, record: r, sig: s.sig };
    const nextHash = await entryHash(seq, entry.prev_hash, id);
    this.#log.push(entry);
    this.#ids.push(id);
    this.#hashes.push(nextHash);
    this.#evaluation = undefined;
    return { entry: copy(entry), existed: false };
  }
  async extend(entries) {
    const next = this.clone();
    for (const e of entries) {
      fields(e, { seq: "number", prev_hash: "string", record: "object", sig: "string" });
      if (e.seq === 0 || !hex(e.prev_hash, 64)) fail("invalid_record");
      if (e.seq !== next.head().seq + 1 || e.prev_hash !== next.head().hash) fail("head_mismatch");
      const { existed } = await next.append({ record: e.record, sig: e.sig });
      if (existed) fail("invalid_record");
    }
    this.#log = next.#log;
    this.#hashes = next.#hashes;
    this.#ids = next.#ids;
    this.#evaluation = next.#evaluation;
  }
}
export function activeDiff(beforeSubjects, afterSubjects) {
  const before = new Map(beforeSubjects.map(s => [s.ed25519_pub, s]));
  const after = new Map(afterSubjects.map(s => [s.ed25519_pub, s]));
  const result = [];
  for (const key of [...new Set([...before.keys(), ...after.keys()])].sort()) {
    const b = before.get(key), a = after.get(key);
    if (a && b && ["active", "revoked", "token_hash", "approver"].every(field => a[field] === b[field])) continue;
    result.push({ before: copy(b), after: copy(a) });
  }
  return result;
}
