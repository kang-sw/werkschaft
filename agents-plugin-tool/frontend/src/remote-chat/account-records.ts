import { ed25519 } from "@noble/curves/ed25519.js";
import { decodeBase64URL, encodeBase64URL, sha256Hex } from "./crypto.ts";

export const ZERO_HASH = "0".repeat(64);
const RECORD_DOMAIN = "ws-remote-account-v1/record\n";
const REQUEST_DOMAIN = "ws-remote-account-v1/request\n";
const utf8 = new TextEncoder();

export interface Certificate {
  v: 1; type: "cert"; account_id: string; kind: "host" | "device";
  subject_id: string; label: string; x25519_pub: string; ed25519_pub: string;
  approver: boolean; token_hash: string; issuer: string;
}
export interface Revocation {
  v: 1; type: "revoke"; account_id: string; subject_ed25519_pub: string;
  mode: "retire" | "compromised"; since_log_seq: number; since_hash: string; issuer: string;
}
export interface Enrollment {
  v: 1; type: "enroll"; account_id: string; host_id: string; host_label: string;
  x25519_pub: string; ed25519_pub: string; token_hash: string;
}
export type AccountRecord = Certificate | Revocation;
export interface SignedRecord { record: AccountRecord; sig: string }
export interface RosterEntry extends SignedRecord { seq: number; prev_hash: string }
export interface RosterHead { seq: number; hash: string }
export interface RequestHeaders {
  "X-WS-Device": string; "X-WS-Timestamp": string; "X-WS-Nonce": string; "X-WS-Signature": string;
}
export function fail(code: string): never { throw Object.assign(new Error(code), { code }); }
export const integer = (n: unknown): n is number => typeof n === "number" && Number.isSafeInteger(n) && n >= 0 && !Object.is(n, -0);
export const hex = (s: unknown, n: number): s is string => typeof s === "string" && s.length === n && !/[^0-9a-f]/.test(s);
export function decode64(s: unknown, length = -1): Uint8Array {
  if (typeof s !== "string") fail("invalid_record");
  try { return decodeBase64URL(s, length); } catch { fail("invalid_record"); }
}
function unicodeOK(s: unknown): s is string {
  return typeof s === "string" && ![...s].some(c => { const cp = c.codePointAt(0)!; return cp >= 0xd800 && cp <= 0xdfff; });
}
function textOK(s: unknown): s is string { return unicodeOK(s) && !/[\u0000-\u001f\u007f\u2028\u2029]/u.test(s); }
function labelOK(s: string): boolean { return textOK(s) && utf8.encode(s).length >= 1 && utf8.encode(s).length <= 128; }
function issuerOK(s: string): boolean {
  if (s.startsWith("cert:")) return hex(s.slice(5), 64);
  if (!s.startsWith("root:")) return false;
  decode64(s.slice(5), 32);
  return true;
}
export function fields(value: unknown, schema: Record<string, string>): asserts value is Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value) || Object.keys(value).length !== Object.keys(schema).length) fail("invalid_record");
  const r = value as Record<string, unknown>;
  for (const [key, type] of Object.entries(schema)) {
    if (!Object.hasOwn(r, key) || typeof r[key] !== type || (type === "number" && !integer(r[key]))) fail("invalid_record");
  }
}
const certFields = { v: "number", type: "string", account_id: "string", kind: "string", subject_id: "string", label: "string", x25519_pub: "string", ed25519_pub: "string", approver: "boolean", token_hash: "string", issuer: "string" };
const revokeFields = { v: "number", type: "string", account_id: "string", subject_ed25519_pub: "string", mode: "string", since_log_seq: "number", since_hash: "string", issuer: "string" };
const enrollFields = { v: "number", type: "string", account_id: "string", host_id: "string", host_label: "string", x25519_pub: "string", ed25519_pub: "string", token_hash: "string" };
function ordered(r: object, schema: object): string {
  return JSON.stringify(Object.fromEntries(Object.keys(schema).map(k => [k, (r as Record<string, unknown>)[k]])));
}

// Text is the UTF-8 canonical signing input; encode it only at the crypto boundary.
export async function canonical(value: unknown): Promise<string> {
  const schema = (value as { type?: unknown } | null)?.type === "cert" ? certFields : revokeFields;
  fields(value, schema);
  if (Object.values(value).some(v => typeof v === "string" && !textOK(v))) fail("invalid_record");
  const r = value as unknown as AccountRecord;
  if (r.v !== 1 || !hex(r.account_id, 32) || !issuerOK(r.issuer)) fail("invalid_record");
  if (r.type === "cert") {
    decode64(r.x25519_pub, 32);
    const ed = decode64(r.ed25519_pub, 32);
    if (!labelOK(r.label)) fail("invalid_record");
    if (r.kind === "host") {
      if (!/^[a-z0-9_-]{8,64}$/.test(r.subject_id) || !hex(r.token_hash, 64)) fail("invalid_record");
    } else if (r.kind === "device") {
      if (r.subject_id !== await deviceID(ed) || r.token_hash !== "") fail("invalid_record");
    } else fail("invalid_record");
  } else if (r.type === "revoke") {
    decode64(r.subject_ed25519_pub, 32);
    if (!["retire", "compromised"].includes(r.mode) || !hex(r.since_hash, 64) ||
        (r.mode === "retire" && (r.since_log_seq !== 0 || r.since_hash !== ZERO_HASH))) fail("invalid_record");
  } else fail("invalid_record");
  return ordered(r, schema);
}
export async function canonicalEnrollment(value: unknown): Promise<string> {
  fields(value, enrollFields);
  if (Object.values(value).some(v => typeof v === "string" && !textOK(v))) fail("invalid_record");
  const e = value as unknown as Enrollment;
  if (e.v !== 1 || e.type !== "enroll" || !hex(e.account_id, 32) || !/^[a-z0-9_-]{8,64}$/.test(e.host_id) || !labelOK(e.host_label) || !hex(e.token_hash, 64)) fail("invalid_record");
  decode64(e.x25519_pub, 32); decode64(e.ed25519_pub, 32);
  return ordered(e, enrollFields);
}
export async function recordID(r: unknown): Promise<string> { return sha256Hex(await canonical(r)); }
export async function enrollmentID(e: unknown): Promise<string> { return sha256Hex(await canonicalEnrollment(e)); }
export async function sas(e: unknown): Promise<string> { return String(parseInt((await enrollmentID(e)).slice(0, 8), 16) % 1000000).padStart(6, "0"); }
export async function accountID(pub: Uint8Array): Promise<string> { return (await sha256Hex(pub)).slice(0, 32); }
export async function deviceID(pub: Uint8Array): Promise<string> { return "dev-" + (await sha256Hex(pub)).slice(0, 16); }
export async function accountSlotID(pub: Uint8Array): Promise<string> { return "acct-" + (await sha256Hex(pub)).slice(0, 16); }
export const tokenHash = sha256Hex;
export async function entryHash(seq: number, prev: string, id: string): Promise<string> {
  if (!integer(seq) || seq === 0 || !hex(prev, 64) || !hex(id, 64)) return "";
  return sha256Hex(JSON.stringify({ seq, prev_hash: prev, record_id: id }));
}
export async function validateSigned(value: unknown): Promise<SignedRecord> {
  fields(value, { record: "object", sig: "string" });
  const record = JSON.parse(await canonical(value.record)) as AccountRecord;
  decode64(value.sig, 64);
  return { record, sig: value.sig as string };
}
export async function canonicalEntry(value: unknown): Promise<string> {
  fields(value, { seq: "number", prev_hash: "string", record: "object", sig: "string" });
  if (value.seq === 0 || !hex(value.prev_hash, 64)) fail("invalid_record");
  const s = await validateSigned({ record: value.record, sig: value.sig });
  return JSON.stringify({ seq: value.seq, prev_hash: value.prev_hash, record: s.record, sig: s.sig });
}
export async function sign(privateKey: Uint8Array, value: unknown): Promise<SignedRecord> {
  const bytes = await canonical(value);
  try {
    return { record: JSON.parse(bytes) as AccountRecord, sig: encodeBase64URL(ed25519.sign(utf8.encode(RECORD_DOMAIN + bytes), privateKey)) };
  } catch { fail("invalid_signature"); }
}
function verify(pub: string, signature: string, message: string, code: string): void {
  try {
    // RFC 8032 strict verification matches Go, rather than noble's ZIP215 default.
    if (ed25519.verify(decode64(signature, 64), utf8.encode(message), decode64(pub, 32), { zip215: false })) return;
  } catch { /* Keep key and signature failures indistinguishable. */ }
  fail(code);
}
export async function verifySignature(pub: string, signed: SignedRecord): Promise<void> {
  verify(pub, signed.sig, RECORD_DOMAIN + await canonical(signed.record), "invalid_signature");
}
export function requestCanonical(method: string, path: string, bodyHash: string, ts: number, nonce: string): string {
  if (!textOK(method) || !method || !textOK(path) || !path || !hex(bodyHash, 64) || !integer(ts) || !textOK(nonce) || !/^[A-Za-z0-9_-]{16,64}$/.test(nonce)) fail("unauthorized");
  return JSON.stringify({ method, path, body_sha256: bodyHash, ts, nonce });
}
export async function signRequest(privateKey: Uint8Array, method: string, path: string, bodyHash: string, ts: number, nonce: string): Promise<RequestHeaders> {
  const bytes = requestCanonical(method, path, bodyHash, ts, nonce);
  try {
    return { "X-WS-Device": await deviceID(ed25519.getPublicKey(privateKey)), "X-WS-Timestamp": String(ts), "X-WS-Nonce": nonce,
      "X-WS-Signature": encodeBase64URL(ed25519.sign(utf8.encode(REQUEST_DOMAIN + bytes), privateKey)) };
  } catch { fail("unauthorized"); }
}
// Membership, relay-clock skew and replay storage belong to the request handler.
export async function verifyRequest(pub: string, method: string, path: string, bodyHash: string, headers: RequestHeaders): Promise<void> {
  try {
    const ts = headers["X-WS-Timestamp"];
    if (typeof ts !== "string" || !/^(0|[1-9][0-9]*)$/.test(ts) || !integer(Number(ts)) || String(Number(ts)) !== ts) fail("unauthorized");
    if (headers["X-WS-Device"] !== await deviceID(decode64(pub, 32))) fail("unauthorized");
    verify(pub, headers["X-WS-Signature"], REQUEST_DOMAIN + requestCanonical(method, path, bodyHash, Number(ts), headers["X-WS-Nonce"]), "unauthorized");
  } catch { fail("unauthorized"); }
}

// Parse before JSON.parse discards duplicate names and integer token spelling.
// This boundary is for signed protocol JSON, whose numbers are unsigned integers.
export function parseJSON(text: string): unknown {
  if (!unicodeOK(text)) fail("invalid_record");
  let at = 0;
  const space = () => { while (/[ \t\r\n]/.test(text[at] || "x")) at++; };
  function string(): string {
    const start = at++;
    while (at < text.length) {
      const ch = text[at++];
      if (ch === "\\") { at++; continue; }
      if (ch === '"') {
        const result: unknown = JSON.parse(text.slice(start, at));
        if (!unicodeOK(result)) fail("invalid_record");
        return result;
      }
    }
    fail("invalid_record");
  }
  function value(): unknown {
    space();
    const ch = text[at];
    if (ch === '"') return string();
    if (ch === "{" || ch === "[") {
      at++;
      const object = ch === "{", result: Record<string, unknown> = {}, array: unknown[] = [], keys = new Set<string>();
      const close = object ? "}" : "]";
      space();
      if (text[at] === close) { at++; return object ? result : array; }
      while (at < text.length) {
        space();
        if (object) {
          if (text[at] !== '"') fail("invalid_record");
          const key = string();
          if (keys.has(key)) fail("invalid_record");
          keys.add(key); space();
          if (text[at++] !== ":") fail("invalid_record");
          Object.defineProperty(result, key, { value: value(), writable: true, enumerable: true, configurable: true });
        } else array.push(value());
        space();
        if (text[at] === close) { at++; return object ? result : array; }
        if (text[at++] !== ",") fail("invalid_record");
      }
      fail("invalid_record");
    }
    for (const [token, result] of [["true", true], ["false", false], ["null", null]] as const) {
      if (text.startsWith(token, at)) { at += token.length; return result; }
    }
    const match = /^(0|[1-9][0-9]*)/.exec(text.slice(at));
    if (!match || !integer(Number(match[0]))) fail("invalid_record");
    at += match[0].length;
    return Number(match[0]);
  }
  try {
    const result = value(); space();
    if (at !== text.length) fail("invalid_record");
    return result;
  } catch { fail("invalid_record"); }
}
