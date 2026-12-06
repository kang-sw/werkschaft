import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { ed25519 } from "@noble/curves/ed25519.js";
import { Roster } from "./account-roster.ts";
import { parseJSON, recordID } from "./account-records.ts";
import type { RosterEntry } from "./account-records.ts";
import { encodeBase64URL } from "./crypto.ts";
import { acceptMeshPause, canonicalMeshPause, meshPauseID, signedMeshPause, signMeshPause, verifyMeshPause, verifyMeshPauseSignature } from "./mesh-pause.ts";
import type { SignedMeshPause } from "./mesh-pause.ts";

const vectors: {
  format: string; root_pub: string; ed25519_seeds_hex: Record<string, string>;
  cases: { name: string; roster: RosterEntry[]; signed: SignedMeshPause; canonical: string; record_id: string; highest_seq: number; relay_error: string; client_error: string }[];
} = JSON.parse(readFileSync(new URL("../../../internal/wsremoteaccount/testdata/mesh_pause_vectors.json", import.meta.url), "utf8"));
const code = (expected: string) => (error: unknown) => error instanceof Error && "code" in error && error.code === expected;
test("shared mesh pause inventory", () => {
  assert.equal(vectors.format, "ws-remote-account-v1/mesh-pause");
  assert.equal(vectors.cases.length, 11);
});
for (const c of vectors.cases) test("shared mesh pause: " + c.name, async () => {
  const roster = await Roster.create(vectors.root_pub);
  await roster.extend(c.roster);
  assert.equal(canonicalMeshPause(c.signed.record), c.canonical);
  assert.equal(canonicalMeshPause(Object.fromEntries(Object.entries(c.signed.record).reverse())), c.canonical);
  assert.equal(await meshPauseID(c.signed.record), c.record_id);
  if (c.relay_error) await assert.rejects(verifyMeshPause(roster, c.signed), code(c.relay_error));
  else assert.deepEqual(await verifyMeshPause(roster, c.signed), c.signed);
  const result = await acceptMeshPause(roster, c.signed, c.highest_seq);
  assert.deepEqual(result, c.client_error ? { accepted: false, code: c.client_error } : { accepted: true, pause: c.signed });
  const cert = (await Promise.all(c.roster.map(async e => ({ entry: e, id: await recordID(e.record) }))))
    .find(e => "cert:" + e.id === c.signed.record.issuer)?.entry;
  if (cert?.record.type === "cert" && !["bad-signature", "unknown-issuer-sync-retry"].includes(c.name)) {
    const seed = new Uint8Array(Buffer.from(vectors.ed25519_seeds_hex[cert.record.label]!, "hex"));
    assert.equal(encodeBase64URL(ed25519.getPublicKey(seed)), cert.record.ed25519_pub);
    assert.deepEqual(signMeshPause(seed, c.signed.record), c.signed);
    verifyMeshPauseSignature(cert.record.ed25519_pub, c.signed);
  }
});
test("pause canonical validation rejects extra fields, wrong types, roots and unsafe sequences", () => {
  const signed = vectors.cases[0]!.signed, record = signed.record;
  for (const mutation of [
    { v: 2 }, { type: "cert" }, { account_id: "f".repeat(31) }, { issuer: "root:" + vectors.root_pub },
    { issuer: "cert:" + "A".repeat(64) }, { paused: "true" }, { extra: true },
    { issuer: record.issuer + "\n" },
    ...[0, -0, -1, 1.5, 2 ** 53, NaN, Infinity].map(pause_seq => ({ pause_seq })),
  ]) assert.throws(() => canonicalMeshPause({ ...record, ...mutation }), code("invalid_record"));
  assert.throws(() => signedMeshPause({ ...signed, extra: true }), code("invalid_record"));
  assert.throws(() => signedMeshPause({ ...signed, sig: signed.sig + "=" }), code("invalid_record"));
  for (const raw of [
    cJSON(record).replace('"pause_seq":1', '"pause_seq":1,"pause_seq":2'),
    cJSON(record).replace('"pause_seq":1', '"pause_seq":1e0'),
    cJSON(record).replace('"pause_seq":1', '"pause_seq":-0'),
  ]) assert.throws(() => canonicalMeshPause(parseJSON(raw)), code("invalid_record"));
  assert.equal(JSON.parse(canonicalMeshPause({ ...record, pause_seq: Number.MAX_SAFE_INTEGER })).pause_seq, Number.MAX_SAFE_INTEGER);
});
const cJSON = JSON.stringify;
test("client preserves authority and freshness checks without mutating the roster", async () => {
  const c = vectors.cases[0]!, roster = await Roster.create(vectors.root_pub);
  await roster.extend(c.roster);
  const head = roster.head();
  assert.deepEqual(await acceptMeshPause(roster, c.signed, c.signed.record.pause_seq), { accepted: false, code: "stale_pause" });
  assert.deepEqual(await acceptMeshPause(roster, { ...c.signed, record: { ...c.signed.record, account_id: "0".repeat(32) } }, 0), { accepted: false, code: "account_mismatch" });
  assert.deepEqual(await acceptMeshPause(roster, { ...c.signed, record: { ...c.signed.record, issuer: "cert:" + "0".repeat(64) } }, 0), { accepted: false, code: "unknown_issuer" });
  assert.deepEqual(roster.head(), head);
});
