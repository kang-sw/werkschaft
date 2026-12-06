import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { ed25519 } from "@noble/curves/ed25519.js";
import { encodeBase64URL, sha256Hex } from "./crypto.ts";
import {
  accountID, accountSlotID, canonical, canonicalEnrollment, canonicalEntry, decode64,
  deviceID, enrollmentID, entryHash, parseJSON, recordID, requestCanonical, sas,
  sign, signRequest, tokenHash, validateSigned, verifyRequest, verifySignature, ZERO_HASH,
} from "./account-records.ts";
import type { AccountRecord, Enrollment, RequestHeaders } from "./account-records.ts";

const source = readFileSync(new URL("../../../internal/wsremoteaccount/testdata/account_vectors.json", import.meta.url), "utf8");
const vectors: {
  format: string; keys: Record<string, string>;
  records: { name: string; record: AccountRecord; canonical: string; record_id: string; signing_key: string; signature: string }[];
  enrollments: { name: string; enrollment: Omit<Enrollment, "v" | "type">; canonical: string; enrollment_id: string; sas: string }[];
  entry_hashes: { seq: number; prev_hash: string; record_id: string; hash: string }[];
  requests: { name: string; signing_key: string; method: string; path: string; body: string; body_sha256: string; ts: number; nonce: string; canonical: string; headers: RequestHeaders }[];
  refusals: { name: string; error: string }[]; rosters: unknown[]; extends: unknown[];
} = JSON.parse(source);
const seed = (name: string) => new Uint8Array(Buffer.from(vectors.keys[name]!, "hex"));
const pub = (name: string) => encodeBase64URL(ed25519.getPublicKey(seed(name)));
const code = (expected: string) => (error: unknown) => error instanceof Error && "code" in error && error.code === expected;

// Preserve duplicate names, surrogate escapes and number tokens from the file.
function rawRefusals(text: string): string[] {
  return [...text.matchAll(/"input":\s*/g)].map(match => {
    const start = match.index + match[0].length;
    let depth = 0, inString = false;
    for (let i = start; i < text.length; i++) {
      const ch = text[i];
      if (inString) {
        if (ch === "\\") i++;
        else if (ch === '"') inString = false;
      } else if (ch === '"') inString = true;
      else if (ch === "{" || ch === "[") depth++;
      else if ((ch === "}" || ch === "]") && --depth === 0) return text.slice(start, i + 1);
    }
    assert.fail("unterminated refusal input");
  });
}
test("shared account vector inventory", () => {
  assert.equal(vectors.format, "ws-remote-account-v1");
  assert.deepEqual(Object.keys(vectors).sort(), ["description", "enrollments", "entry_hashes", "extends", "format", "keys", "records", "refusals", "requests", "rosters"]);
  assert.deepEqual([vectors.records.length, vectors.enrollments.length, vectors.entry_hashes.length, vectors.requests.length, vectors.refusals.length, vectors.rosters.length, vectors.extends.length], [6, 2, 4, 2, 66, 3, 6]);
});
for (const c of vectors.records) {
  test("shared record: " + c.name, async () => {
    assert.equal(await canonical(c.record), c.canonical);
    assert.equal(await recordID(c.record), c.record_id);
    const signed = await sign(seed(c.signing_key), c.record);
    assert.equal(signed.sig, c.signature);
    await verifySignature(pub(c.signing_key), signed);
    assert.equal(await canonical(Object.fromEntries(Object.entries(c.record).reverse())), c.canonical);
    await assert.rejects(verifySignature(pub(c.signing_key), { ...signed, sig: encodeBase64URL(new Uint8Array(64)) }), code("invalid_signature"));
    await assert.rejects(validateSigned({ ...signed, extra: 1 }), code("invalid_record"));
  });
}
for (const c of vectors.enrollments) {
  test("shared enrollment: " + c.name, async () => {
    const e = { v: 1, type: "enroll", ...c.enrollment };
    assert.equal(await canonicalEnrollment(e), c.canonical);
    assert.equal(await enrollmentID(e), c.enrollment_id);
    assert.equal(await sas(e), c.sas);
    await assert.rejects(canonicalEnrollment({ ...e, extra: 1 }), code("invalid_record"));
  });
}
for (const c of vectors.entry_hashes) {
  test("shared entry hash: " + c.seq, async () => assert.equal(await entryHash(c.seq, c.prev_hash, c.record_id), c.hash));
}
for (const c of vectors.requests) {
  test("shared request: " + c.name, async () => {
    assert.equal(await tokenHash(c.body), c.body_sha256);
    assert.equal(requestCanonical(c.method, c.path, c.body_sha256, c.ts, c.nonce), c.canonical);
    assert.deepEqual(await signRequest(seed(c.signing_key), c.method, c.path, c.body_sha256, c.ts, c.nonce), c.headers);
    await verifyRequest(pub(c.signing_key), c.method, c.path, c.body_sha256, c.headers);
    for (const [method, path, body] of [[c.method.toLowerCase(), c.path, c.body_sha256], [c.method, c.path + "&x=1", c.body_sha256], [c.method, c.path, await sha256Hex("changed")]] as const) {
      await assert.rejects(verifyRequest(pub(c.signing_key), method, path, body, c.headers), code("unauthorized"));
    }
    for (const mutation of [
      { "X-WS-Device": "dev-0000000000000000" },
      ...["", "01", "-0", "-1", "+1", "1e0", "1.0", "9007199254740992", String(c.ts + 1), `${c.ts}\n`].map(ts => ({ "X-WS-Timestamp": ts })),
      { "X-WS-Nonce": "short" }, { "X-WS-Nonce": c.nonce + "=" }, { "X-WS-Nonce": c.nonce + "\n" },
      { "X-WS-Signature": c.headers["X-WS-Signature"] + "=" },
    ]) await assert.rejects(verifyRequest(pub(c.signing_key), c.method, c.path, c.body_sha256, { ...c.headers, ...mutation }), code("unauthorized"));
  });
}
const rawInputs = rawRefusals(source);
assert.equal(rawInputs.length, vectors.refusals.length);
for (const [i, c] of vectors.refusals.entries()) {
  test("shared raw refusal: " + c.name, async () => {
    await assert.rejects(async () => canonical(parseJSON(rawInputs[i]!)), code(c.error));
  });
}
test("identity derivations use raw public keys and token UTF-8", async () => {
  const bytes = ed25519.getPublicKey(seed("root")), hash = await sha256Hex(bytes);
  assert.equal(await accountID(bytes), hash.slice(0, 32));
  assert.equal(await deviceID(bytes), "dev-" + hash.slice(0, 16));
  assert.equal(await accountSlotID(bytes), "acct-" + hash.slice(0, 16));
  assert.equal(await tokenHash("token café"), await sha256Hex(new TextEncoder().encode("token café")));
});
test("strict base64url, string restrictions, exact entry members and integer grammar", async () => {
  for (const invalid of ["AA=", "A+", "A/", "A", "AB", "AA\n", " AA"]) assert.throws(() => decode64(invalid), code("invalid_record"));
  assert.throws(() => decode64("AA", 32), code("invalid_record"));
  assert.deepEqual(decode64("AA", 1), new Uint8Array([0]));
  const cert = vectors.records[0]!.record;
  for (const raw of ['{"a":1,"\\u0061":2}', '{"record":{"a":1,"a":2}}', '{"a":"\\ud800"}', '{"a":"\\udc00"}', '{} {}', '[1,]', '{"a":1,}', '{"a":"\\q"}']) {
    assert.throws(() => parseJSON(raw), code("invalid_record"));
  }
  assert.deepEqual(parseJSON('{"emoji":"\\ud83d\\ude00","number":9007199254740991}'), { emoji: "😀", number: Number.MAX_SAFE_INTEGER });
  for (const token of ["1e0", "1.0", "-0", "01", "+1", "9007199254740992"]) {
    assert.throws(() => parseJSON(JSON.stringify(cert).replace('"v":1', '"v":' + token)), code("invalid_record"));
  }
  for (const text of ["\ud800", "\u0000", "\u001f", "\u007f", "\u2028", "\u2029"]) {
    await assert.rejects(canonical({ ...cert, label: text }), code("invalid_record"));
  }
  for (const field of ["subject_id", "account_id", "token_hash", "issuer"]) {
    await assert.rejects(canonical({ ...cert, [field]: "a".repeat(field === "account_id" ? 31 : 63) + "\n" }), code("invalid_record"));
  }
  await assert.rejects(canonical({ ...cert, label: "é".repeat(65) }), code("invalid_record"));
  await canonical({ ...cert, label: "é".repeat(64) });
  const entry = { seq: 1, prev_hash: ZERO_HASH, record: cert, sig: vectors.records[0]!.signature };
  assert.equal(await canonicalEntry(entry), JSON.stringify(entry));
  for (const e of [{ ...entry, extra: true }, { ...entry, seq: 0 }, { ...entry, seq: -0 }, { ...entry, seq: 2 ** 53 }, { ...entry, sig: "bad" }, { ...entry, prev_hash: "x" }]) {
    await assert.rejects(canonicalEntry(e), code("invalid_record"));
  }
});
