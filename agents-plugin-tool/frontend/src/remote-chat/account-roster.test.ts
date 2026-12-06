import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { ed25519, x25519 } from "@noble/curves/ed25519.js";
import { encodeBase64URL, sha256Hex } from "./crypto.ts";
import { deviceID, recordID, sign, ZERO_HASH } from "./account-records.ts";
import type { Certificate, Enrollment, RosterEntry, RosterHead, SignedRecord } from "./account-records.ts";
import { activeDiff, Roster } from "./account-roster.ts";
import type { Subject } from "./account-roster.ts";

const vectors: {
  keys: Record<string, string>;
  rosters: { name: string; root_key: string; appends: { name: string; signed_record: SignedRecord; seq?: number; error?: string; existed: boolean }[]; subjects: Subject[] }[];
  extends: { name: string; root_key: string; base: RosterEntry[]; entries: RosterEntry[]; error?: string; head: RosterHead }[];
} = JSON.parse(readFileSync(new URL("../../../internal/wsremoteaccount/testdata/account_vectors.json", import.meta.url), "utf8"));
const seed = (name: string) => new Uint8Array(Buffer.from(vectors.keys[name]!, "hex"));
const pub = (name: string) => encodeBase64URL(ed25519.getPublicKey(seed(name)));
const code = (expected: string) => (error: unknown) => error instanceof Error && "code" in error && error.code === expected;
for (const c of vectors.rosters) {
  test("shared roster: " + c.name, async () => {
    const roster = await Roster.create(pub(c.root_key));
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
    for (const s of c.subjects) {
      assert.deepEqual(roster.subject(s.ed25519_pub), s);
      if (s.kind === "host") assert.deepEqual(roster.hostByID(s.subject_id), s);
    }
    const restored = await Roster.restore(roster.rootPub, roster.entries(), roster.head());
    assert.deepEqual(restored.head(), roster.head());
    assert.deepEqual(restored.subjects(), c.subjects);
    assert.equal(roster.subject("absent"), undefined);
    assert.equal(roster.hostByID("absent"), undefined);
  });
}
for (const c of vectors.extends) {
  test("shared sync: " + c.name, async () => {
    const roster = await Roster.create(pub(c.root_key));
    await roster.extend(c.base);
    const before = roster.entries(), subjects = roster.subjects();
    if (c.error) {
      await assert.rejects(roster.extend(c.entries), code(c.error));
      assert.deepEqual(roster.entries(), before);
      assert.deepEqual(roster.subjects(), subjects);
    } else await roster.extend(c.entries);
    assert.deepEqual(roster.head(), c.head);
  });
}

// Independent fixture: root -> A -> D -> B -> C. D's compromise invalidates
// B and C transitively; re-certifying B never changes C's pinned issuer link.
async function fixture(): Promise<{ roster: Roster; seed: (name: string) => Uint8Array; pub: (name: string) => string; ids: Record<string, string> }> {
  const seeds = new Map(["root", "A", "D", "B", "C", "E"].map((name, i) => [name, new Uint8Array(32).fill(i + 1)]));
  const seed = (name: string) => seeds.get(name)!;
  const pub = (name: string) => encodeBase64URL(ed25519.getPublicKey(seed(name)));
  const roster = await Roster.create(pub("root"));
  const ids: Record<string, string> = {};
  for (const [name, issuer] of [["A", "root"], ["D", "A"], ["B", "D"], ["C", "B"]] as const) {
    const device = name === "D";
    const record: Certificate = { v: 1, type: "cert", account_id: roster.accountID,
      kind: device ? "device" : "host", subject_id: device ? await deviceID(ed25519.getPublicKey(seed(name))) : `host-test-${name.toLowerCase()}`,
      label: name, x25519_pub: encodeBase64URL(x25519.getPublicKey(seed(name))), ed25519_pub: pub(name), approver: true,
      token_hash: device ? "" : await sha256Hex(`token-${name}`), issuer: issuer === "root" ? `root:${pub("root")}` : `cert:${ids[issuer]}` };
    const result = await roster.append(await sign(seed(issuer), record));
    ids[name] = await recordID(result.entry.record);
  }
  return { roster, seed, pub, ids };
}
test("affected retire/compromise previews and approver builders match permanent per-link validity", async () => {
  const { roster, seed, pub, ids } = await fixture();
  const before = roster.entries();
  assert.deepEqual((await roster.affected(pub("D"), "retire", 0)).map(s => s.label), ["D"]);
  assert.deepEqual((await roster.affected(pub("D"), "compromised", 2)).map(s => s.label).sort(), ["B", "C", "D"]);
  for (const [key, mode, seq] of [[pub("E"), "retire", 0], [pub("D"), "retire", 1], [pub("D"), "compromised", 9], [pub("D"), "bad", 0]] as const) {
    assert.deepEqual(await roster.affected(key, mode as "retire", seq), []);
  }
  assert.deepEqual(roster.entries(), before);
  assert.equal(roster.lastAppendedSeq(pub("D")), 3);
  assert.equal(roster.lastAppendedSeq(pub("A")), 2);
  assert.equal(roster.lastAppendedSeq(pub("E")), 0);
  assert.equal(roster.revFirst(pub("D")), Infinity);
  assert.equal(roster.revSince(pub("D")), Infinity);
  assert.deepEqual(roster.validity(ids.B!), { chain_ok: true, valid: true });
  const defaultRevoke = await roster.buildRevocation(pub("D"), "compromised", pub("A"));
  assert.equal(defaultRevoke.since_log_seq, 3);
  assert.equal(defaultRevoke.since_hash, roster.hashAt(3));
  const revoke = await roster.buildRevocation(pub("D"), "compromised", pub("A"), 2);
  await roster.append(await sign(seed("A"), revoke));
  assert.equal(roster.revFirst(pub("D")), 5);
  assert.equal(roster.revSince(pub("D")), 2);
  assert.deepEqual(roster.validity(ids.D!), { chain_ok: true, valid: false });
  assert.deepEqual(roster.validity(ids.B!), { chain_ok: false, valid: false });
  assert.deepEqual(roster.validity(ids.C!), { chain_ok: false, valid: false });
  assert.equal(roster.validity("missing"), undefined);
  assert.equal(roster.newestValidCertificate(pub("B")), undefined);
  await assert.rejects(roster.buildRecertification(pub("D"), pub("A")), code("revoked_subject"));
  await assert.rejects(roster.buildRecertification(pub("A"), pub("A")), code("subject_active"));
  await assert.rejects(roster.buildRecertification(pub("E"), pub("A")), code("unknown_subject"));
  await assert.rejects(roster.buildRecertification(pub("B"), pub("D")), code("not_approver"));
  const recert = await roster.buildRecertification(pub("B"), pub("A"));
  const old = before[2]!.record;
  assert.deepEqual(recert, { ...old, issuer: `cert:${ids.A}` });
  const previous = roster.subjects();
  await roster.append(await sign(seed("A"), recert));
  assert.equal(roster.subject(pub("B"))!.active, true);
  assert.equal(roster.subject(pub("C"))!.active, false);
  assert.equal(roster.newestValidCertificate(pub("B"))!.record.issuer, `cert:${ids.A}`);
  assert.equal(activeDiff(previous, roster.subjects()).length, 1);
  assert.equal(activeDiff(previous, roster.subjects())[0]!.after!.label, "B");
  await assert.rejects(roster.append(await sign(seed("D"), { ...recert, label: "forbidden", issuer: `cert:${ids.D}` })), code("issuer_invalid"));
  const enrollment: Enrollment = { v: 1, type: "enroll", account_id: roster.accountID, host_id: "host-test-e", host_label: "E",
    x25519_pub: encodeBase64URL(x25519.getPublicKey(seed("E"))), ed25519_pub: pub("E"), token_hash: await sha256Hex("token-E") };
  const approval = await roster.buildApproval(enrollment, false, pub("A"));
  await roster.append(await sign(seed("A"), approval));
  assert.equal(roster.subject(pub("E"))!.approver, false);
  assert.throws(() => roster.approverIssuer(pub("E")), code("not_approver"));
  await assert.rejects(roster.buildApproval({ ...enrollment, account_id: "a".repeat(32) }, true, pub("A")), code("account_mismatch"));
});
test("retirement preserves earlier descendants and clears only the revoked subject", async () => {
  const { roster, seed, pub, ids } = await fixture();
  await roster.append(await sign(seed("A"), await roster.buildRevocation(pub("D"), "retire", pub("A"))));
  assert.equal(roster.subject(pub("D"))!.active, false);
  assert.equal(roster.subject(pub("B"))!.active, true);
  assert.equal(roster.subject(pub("C"))!.active, true);
  assert.equal(roster.revSince(pub("D")), Infinity);
  assert.deepEqual(roster.validity(ids.B!), { chain_ok: true, valid: true });
});
test("sync refuses bad signatures, unknown issuers, prefix forks, wrong pins and advertised heads atomically", async () => {
  const { roster, seed, pub } = await fixture();
  const entries = roster.entries(), first = entries[0]!;
  const blank = await Roster.create(roster.rootPub);
  await assert.rejects(blank.extend([{ ...first, sig: encodeBase64URL(new Uint8Array(64)) }]), code("invalid_signature"));
  const unknown = await sign(seed("A"), { ...first.record, issuer: `cert:${"a".repeat(64)}` });
  await assert.rejects(blank.extend([{ ...first, ...unknown }]), code("unknown_issuer"));
  await assert.rejects(roster.extend(entries), code("head_mismatch"));
  await assert.rejects(blank.extend([{ ...first, prev_hash: "1".repeat(64) }]), code("head_mismatch"));
  await assert.rejects(blank.extend(entries, { ...roster.head(), hash: ZERO_HASH }), code("head_mismatch"));
  assert.deepEqual(blank.head(), { seq: 0, hash: ZERO_HASH });
  await assert.rejects(Roster.restore(roster.rootPub, entries, { seq: 5, hash: roster.head().hash }), code("head_mismatch"));
  const response = { account_id: roster.accountID, root_pub: roster.rootPub, head: roster.head(), entries };
  await assert.rejects(blank.verifyResponse({ ...response, root_pub: pub("E") }), code("account_mismatch"));
  await assert.rejects(blank.verifyResponse({ ...response, head: { seq: 0, hash: ZERO_HASH } }), code("head_mismatch"));
  await assert.rejects(blank.verifyResponse(JSON.stringify(response).replace('"approver":true', '"approver":false,"approver":true')), code("invalid_record"));
  await blank.verifyResponse(JSON.stringify(response));
  assert.deepEqual(blank.head(), roster.head());
  await assert.rejects(blank.verifyResponse({ ...response, entries: [], head: { seq: 0, hash: ZERO_HASH } }), code("head_mismatch"));
  assert.deepEqual(blank.entries(), entries);
  const detached = blank.subjects(); detached[0]!.label = "changed";
  assert.notEqual(blank.subjects()[0]!.label, "changed");
});
test("concurrent suffix verification cannot overwrite a changed pinned head", async () => {
  const { roster } = await fixture();
  const blank = await Roster.create(roster.rootPub);
  const results = await Promise.allSettled([blank.extend(roster.entries()), blank.extend(roster.entries())]);
  assert.equal(results.filter(r => r.status === "fulfilled").length, 1);
  const failed = results.find(r => r.status === "rejected");
  assert.ok(failed?.status === "rejected" && code("head_mismatch")(failed.reason));
  assert.deepEqual(blank.head(), roster.head());
  assert.deepEqual(blank.subjects(), roster.subjects());
});
