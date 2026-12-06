import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  ZERO_HASH, hash, decode64, equal, fail, status, canonical, canonicalEnrollment,
  recordID, enrollmentID, sas, entryHash, verifySignature, validateSigned,
  requestCanonical, verifyRequest, parseJSON, Roster, activeDiff,
} from "../src/account-records.js";

const source = readFileSync(new URL("../../../internal/wsremoteaccount/testdata/account_vectors.json", import.meta.url), "utf8");
const vectors = JSON.parse(source);
const encode64 = bytes => Buffer.from(bytes).toString("base64url");
const code = expected => error => error.code === expected && error.message === expected;
const clone = value => structuredClone(value);
const keyPairs = new Map();
async function keys(name) {
  if (!keyPairs.has(name)) keyPairs.set(name, (async () => {
    const seed = Buffer.from(vectors.keys[name], "hex");
    const pkcs8 = Buffer.concat([Buffer.from("302e020100300506032b657004220420", "hex"), seed]);
    const privateKey = await crypto.subtle.importKey("pkcs8", pkcs8, "Ed25519", true, ["sign"]);
    const jwk = await crypto.subtle.exportKey("jwk", privateKey);
    return { privateKey, pub: jwk.x };
  })());
  return keyPairs.get(name);
}
async function sign(name, domain, canonicalBytes) {
  return encode64(await crypto.subtle.sign("Ed25519", (await keys(name)).privateKey, new TextEncoder().encode(domain + canonicalBytes)));
}
async function signed(record, name = "root") {
  return { record, sig: await sign(name, "ws-remote-account-v1/record\n", await canonical(record)) };
}

// Preserve the exact refusal object text, including duplicate members, escaped
// surrogates and number tokens that ordinary JSON.parse would erase or repair.
function rawRefusals(text) {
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
    const record = parseJSON(JSON.stringify(c.record));
    assert.equal(await canonical(record), c.canonical);
    assert.equal(await recordID(record), c.record_id);
    assert.equal(await sign(c.signing_key, "ws-remote-account-v1/record\n", c.canonical), c.signature);
    await verifySignature((await keys(c.signing_key)).pub, { record, sig: c.signature });
    // Wire order has no effect on canonical order or record identity.
    assert.equal(await canonical(Object.fromEntries(Object.entries(record).reverse())), c.canonical);
  });
}
for (const c of vectors.enrollments) {
  test("shared enrollment: " + c.name, async () => {
    const enrollment = { v: 1, type: "enroll", ...c.enrollment };
    assert.equal(await canonicalEnrollment(enrollment), c.canonical);
    assert.equal(await enrollmentID(enrollment), c.enrollment_id);
    assert.equal(await sas(enrollment), c.sas);
  });
}
for (const c of vectors.entry_hashes) {
  test("shared entry hash: " + c.seq, async () => {
    assert.equal(await entryHash(c.seq, c.prev_hash, c.record_id), c.hash);
  });
}
for (const c of vectors.requests) {
  test("shared request: " + c.name, async () => {
    assert.equal(await hash(c.body), c.body_sha256);
    assert.equal(requestCanonical(c.method, c.path, c.body_sha256, c.ts, c.nonce), c.canonical);
    const pub = (await keys(c.signing_key)).pub;
    assert.equal(c.headers["X-WS-Device"], "dev-" + (await hash(decode64(pub))).slice(0, 16));
    assert.equal(await sign(c.signing_key, "ws-remote-account-v1/request\n", c.canonical), c.headers["X-WS-Signature"]);
    await verifyRequest(pub, c.method, c.path, c.body_sha256, c.headers);
    for (const [method, path, body] of [[c.method.toLowerCase(), c.path, c.body_sha256], [c.method, c.path + "&x=1", c.body_sha256], [c.method, c.path, await hash("changed")]]) {
      await assert.rejects(verifyRequest(pub, method, path, body, c.headers), code("unauthorized"));
    }
    for (const mutation of [
      { "X-WS-Device": "dev-0000000000000000" },
      ...["", "01", "-0", "-1", "+1", "1e0", "1.0", "9007199254740992", String(c.ts + 1)].map(ts => ({ "X-WS-Timestamp": ts })),
      { "X-WS-Nonce": "short" }, { "X-WS-Nonce": c.nonce + "=" },
      { "X-WS-Signature": c.headers["X-WS-Signature"] + "=" },
    ]) await assert.rejects(verifyRequest(pub, c.method, c.path, c.body_sha256, { ...c.headers, ...mutation }), code("unauthorized"));
    await assert.rejects(verifyRequest("bad-key", c.method, c.path, c.body_sha256, c.headers), code("unauthorized"));
  });
}
const rawInputs = rawRefusals(source);
assert.equal(rawInputs.length, vectors.refusals.length);
for (const [i, c] of vectors.refusals.entries()) {
  test("shared raw refusal: " + c.name, async () => {
    await assert.rejects(async () => canonical(parseJSON(rawInputs[i])), code(c.error));
  });
}
for (const c of vectors.rosters) {
  test("shared roster: " + c.name, async () => {
    const roster = await Roster.create((await keys(c.root_key)).pub);
    for (const step of c.appends) {
      const before = roster.head(), entries = roster.entries();
      if (step.error) {
        await assert.rejects(roster.append(step.signed_record), code(step.error), step.name);
        assert.deepEqual(roster.entries(), entries, step.name);
      } else {
        const result = await roster.append(step.signed_record);
        assert.equal(result.entry.seq, step.seq, step.name);
        assert.equal(result.existed, step.existed, step.name);
      }
      if (step.error || step.existed) assert.deepEqual(roster.head(), before, step.name);
    }
    assert.deepEqual(roster.subjects(), c.subjects);
    assert.equal(roster.rootPub, (await keys(c.root_key)).pub);
    assert.equal(roster.accountID, (await hash(decode64(roster.rootPub))).slice(0, 32));
    for (const subject of c.subjects) {
      assert.deepEqual(roster.subject(subject.ed25519_pub), subject);
      if (subject.kind === "host") assert.deepEqual(roster.hostByID(subject.subject_id), subject);
    }
    assert.equal(roster.subject("absent"), undefined);
    assert.equal(roster.hostByID("absent"), undefined);
    const restored = await Roster.create(roster.rootPub);
    await restored.extend(roster.entries());
    assert.deepEqual(restored.head(), roster.head());
    assert.deepEqual(restored.subjects(), c.subjects);
  });
}
for (const c of vectors.extends) {
  test("shared sync: " + c.name, async () => {
    const roster = await Roster.create((await keys(c.root_key)).pub);
    await roster.extend(c.base);
    const before = roster.entries(), subjects = roster.subjects();
    if (c.error) {
      await assert.rejects(roster.extend(c.entries), code(c.error));
      assert.deepEqual(roster.entries(), before, "failed suffix must not publish any entries");
      assert.deepEqual(roster.subjects(), subjects, "failed suffix must not publish an evaluation");
    } else await roster.extend(c.entries);
    assert.deepEqual(roster.head(), c.head);
  });
}

test("strict parser preserves Unicode and refuses noncanonical integer spelling recursively", async () => {
  const cert = vectors.records[0].record;
  const wire = JSON.stringify(cert);
  for (const token of ["1e0", "1.0", "-0", "01", "+1", "9007199254740992"]) {
    assert.throws(() => parseJSON(wire.replace('"v":1', '"v":' + token)), code("invalid_record"));
  }
  for (const raw of ['{"a":1,"\\u0061":2}', '{"record":{"a":1,"a":2}}', '{"a":"\\ud800"}', '{"a":"\\udc00"}', '{"a":"\\ud800x"}', '{"a":"\ud800"}', '{} {}', '[1,]', '{"a":1,}', '{"a":"\n"}', '{"a":"\\q"}']) {
    assert.throws(() => parseJSON(raw), code("invalid_record"), raw);
  }
  assert.deepEqual(parseJSON('{"emoji":"\\ud83d\\ude00","number":9007199254740991}'), { emoji: "😀", number: Number.MAX_SAFE_INTEGER });
  const proto = parseJSON('{"__proto__":{"polluted":true}}');
  assert.equal(Object.hasOwn(proto, "__proto__"), true);
  assert.equal({}.polluted, undefined);
  assert.equal(await canonical({ ...cert, label: "é".repeat(64) }), JSON.stringify({ ...cert, label: "é".repeat(64) }));
  await assert.rejects(canonical({ ...cert, label: "é".repeat(65) }), code("invalid_record"));
  await assert.rejects(canonical({ ...cert, label: "\ud800" }), code("invalid_record"));
  const text = '<&> "\\ café 😀';
  assert.equal(JSON.parse(await canonical({ ...cert, label: text })).label, text);
  assert.ok(!(await canonical({ ...cert, label: text })).includes("\\u003c"));
});

test("signed and entry envelopes reject wrong shapes and malformed encodings", async () => {
  const c = vectors.records[0], valid = { record: c.record, sig: c.signature };
  assert.deepEqual(await validateSigned(valid), valid);
  for (const bad of [null, [], {}, { record: c.record, sig: null }, { ...valid, extra: true }, { ...valid, sig: c.signature + "=" }, { ...valid, sig: c.signature.slice(0, -1) + "B" }]) {
    await assert.rejects(validateSigned(bad), code("invalid_record"));
  }
  const pub = (await keys("root")).pub;
  await assert.rejects(verifySignature(pub, { ...valid, sig: "bad" }), code("invalid_signature"));
  await assert.rejects(verifySignature((await keys("a")).pub, valid), code("invalid_signature"));
  for (const root of ["", "bad", pub + "=", encode64(new Uint8Array(31)), encode64(new Uint8Array(33))]) {
    await assert.rejects(Roster.create(root), code("invalid_record"));
  }
  const roster = await Roster.create(pub);
  await assert.rejects(roster.append({ ...valid, extra: true }), code("invalid_record"));
  const entry = { seq: 1, prev_hash: ZERO_HASH, ...valid };
  for (const bad of [{ ...entry, seq: 0 }, { ...entry, extra: true }, { ...entry, prev_hash: "BAD" }, { ...entry, sig: c.signature + "=" }]) {
    await assert.rejects(roster.extend([bad]), code("invalid_record"));
    assert.deepEqual(roster.head(), { seq: 0, hash: ZERO_HASH });
  }
  await roster.extend([entry]);
  await assert.rejects(roster.extend([{ ...entry, seq: 2, prev_hash: roster.head().hash }]), code("invalid_record"));
});

test("copies, clone isolation and activeDiff describe state changes without sharing arrays", async () => {
  const pub = (await keys("root")).pub;
  const roster = await Roster.create(pub), s = await signed(clone(vectors.records[0].record));
  assert.deepEqual(roster.head(), { seq: 0, hash: ZERO_HASH });
  const empty = roster.clone();
  const result = await roster.append(s);
  const subjects = roster.subjects(), expected = clone(subjects);
  const snapshot = roster.clone();
  result.entry.record.label = "changed output";
  s.record.label = "changed input";
  const entries = roster.entries();
  entries[0].record.label = "changed entries";
  subjects[0].certs[0] = "changed cert IDs";
  const single = roster.subject(expected[0].ed25519_pub);
  single.certs.length = 0;
  assert.deepEqual(roster.subjects(), expected);
  assert.deepEqual(empty.entries(), []);
  assert.deepEqual(snapshot.subjects(), expected);
  const changed = { ...vectors.records[0].record, label: "new label", token_hash: await hash("rotated"), approver: false };
  const before = roster.subjects();
  await roster.append(await signed(changed));
  assert.equal(roster.hostByID(changed.subject_id).label, "new label");
  assert.equal(roster.hostByID(changed.subject_id).approver, true, "any valid approver cert suffices");
  assert.equal(snapshot.hostByID(changed.subject_id).label, expected[0].label);
  assert.equal(roster.entries(1).length, 1);
  assert.equal(roster.entries(2).length, 0);
  const diff = activeDiff(before, roster.subjects());
  assert.deepEqual(diff, [{ before: before[0], after: roster.subjects()[0] }]);
  diff[0].before.certs[0] = "mutated";
  assert.notEqual(before[0].certs[0], "mutated");
  assert.deepEqual(activeDiff([], expected), [{ before: undefined, after: expected[0] }]);
  assert.deepEqual(activeDiff(expected, []), [{ before: expected[0], after: undefined }]);
  assert.deepEqual(activeDiff(expected, expected.map(s => ({ ...s, label: "metadata only", latest_seq: 99 }))), []);
  const revoked = await signed({ v: 1, type: "revoke", account_id: roster.accountID, subject_ed25519_pub: changed.ed25519_pub, mode: "retire", since_log_seq: 0, since_hash: ZERO_HASH, issuer: "root:" + pub });
  await snapshot.append(revoked);
  assert.equal(snapshot.subject(changed.ed25519_pub).revoked, true);
  assert.equal(roster.subject(changed.ed25519_pub).active, true);
});

test("minimum compromise boundary, valid metadata fallback and retired ID/token reuse", async () => {
  const pub = (await keys("root")).pub, roster = await Roster.create(pub);
  const parent = clone(vectors.records[1].record), host = clone(vectors.records[2].record);
  await roster.append(await signed(parent));
  await roster.append(await signed(host, "a"));
  const newer = { ...host, label: "rotated", token_hash: await hash("rotated"), approver: false };
  await roster.append(await signed(newer, "a"));
  const revoke = async (key, mode, seq) => roster.append(await signed({
    v: 1, type: "revoke", account_id: roster.accountID, subject_ed25519_pub: key,
    mode, since_log_seq: seq, since_hash: seq ? await entryHash(seq, roster.entries()[seq - 1].prev_hash, await recordID(roster.entries()[seq - 1].record)) : ZERO_HASH,
    issuer: "root:" + pub,
  }));
  await revoke(parent.ed25519_pub, "retire", 0);
  await revoke(parent.ed25519_pub, "compromised", 2);
  assert.equal(roster.subject(host.ed25519_pub).active, true);
  assert.equal(roster.subject(host.ed25519_pub).label, host.label, "use latest valid, not latest invalid metadata");
  await revoke(parent.ed25519_pub, "compromised", 1);
  const inactive = roster.subject(host.ed25519_pub);
  assert.equal(inactive.active, false);
  assert.equal(inactive.revoked, false);
  assert.equal(inactive.token_hash, newer.token_hash, "inactive subjects retain latest token reservation");
  await revoke(parent.ed25519_pub, "compromised", 3);
  assert.equal(roster.subject(host.ed25519_pub).active, false, "a later compromise cannot relax the minimum");
  await revoke(host.ed25519_pub, "retire", 0);
  const replacement = { ...host, ed25519_pub: (await keys("other")).pub, issuer: "root:" + pub };
  await roster.append(await signed(replacement));
  assert.equal(roster.hostByID(host.subject_id).ed25519_pub, replacement.ed25519_pub);
  assert.equal(roster.hostByID(host.subject_id).active, true);
});

test("utility and request grammar boundaries", async () => {
  assert.equal(await hash(""), "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855");
  assert.equal(await hash(new TextEncoder().encode("é")), await hash("é"));
  assert.deepEqual(decode64(""), new Uint8Array());
  assert.deepEqual(decode64("AA", 1), new Uint8Array([0]));
  for (const input of ["A", "AB", "AA=", "AA\n", "++", 1, null]) assert.throws(() => decode64(input), code("invalid_record"));
  assert.throws(() => decode64("AA", 32), code("invalid_record"));
  assert.equal(equal("abc", "abc"), true);
  assert.equal(equal("abc", "ab"), false);
  assert.equal(equal(new Uint8Array([0]), new Uint8Array([0, 0])), false);
  assert.equal(equal(new Uint8Array([1, 2]), new Uint8Array([1, 2])), true);
  assert.equal(equal(new Uint8Array([1, 2]), new Uint8Array([1, 3])), false);
  assert.throws(() => fail("store_error"), code("store_error"));
  const statuses = { invalid_record: 400, unauthorized: 401, stale_request: 401, replayed_request: 401, unknown_issuer: 403, invalid_signature: 403, issuer_invalid: 403, unknown_subject: 404, account_mismatch: 409, revoked_subject: 409, subject_conflict: 409, token_conflict: 409, head_mismatch: 409, unclaimed: 409, already_claimed: 409, rate_limited: 429, unconfigured: 503, store_error: 500, unknown: 500 };
  for (const [key, value] of Object.entries(statuses)) assert.equal(status(key), value);
  for (const seq of [0, -1, 1.5, 2 ** 53]) assert.equal(await entryHash(seq, ZERO_HASH, ZERO_HASH), "");
  assert.equal(await entryHash(1, "BAD", ZERO_HASH), "");
  assert.ok(await entryHash(Number.MAX_SAFE_INTEGER, ZERO_HASH, ZERO_HASH));
  for (const ts of [-1, -0, 1.5, 2 ** 53, "1"]) assert.throws(() => requestCanonical("GET", "/x", ZERO_HASH, ts, "0123456789abcdef"), code("unauthorized"));
  for (const [method, path, body, nonce] of [["", "/x", ZERO_HASH, "0123456789abcdef"], ["GET", "", ZERO_HASH, "0123456789abcdef"], ["GET", "/x\n", ZERO_HASH, "0123456789abcdef"], ["GET", "/x", ZERO_HASH.toUpperCase().replace(/^0/, "A"), "0123456789abcdef"], ["GET", "/x", ZERO_HASH, "short"]]) {
    assert.throws(() => requestCanonical(method, path, body, 0, nonce), code("unauthorized"));
  }
  assert.ok(requestCanonical("GET", "/x", ZERO_HASH, Number.MAX_SAFE_INTEGER, "0123456789abcdef"));
});
