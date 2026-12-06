import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createPrivateKey, sign } from "node:crypto";
import { Roster, parseJSON } from "../src/account-records.js";
import { canonicalPause, pauseID, signedPause, verifyPause } from "../src/mesh-pause.js";

const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoteaccount/testdata/mesh_pause_vectors.json", import.meta.url)));
assert.equal(vectors.cases.length, 11);
for (const scenario of vectors.cases) {
  test("shared mesh pause vector: " + scenario.name, async () => {
    const roster = await Roster.create(vectors.root_pub);
    await roster.extend(scenario.roster);
    assert.equal(canonicalPause(scenario.signed.record), scenario.canonical);
    assert.equal(await pauseID(scenario.signed.record), scenario.record_id);
    const cert = roster.certificate(scenario.signed.record.issuer.slice(5));
    if (cert && scenario.relay_error !== "invalid_signature") {
      const entry = scenario.roster.find(entry => entry.record.type === "cert" && entry.record.ed25519_pub === cert.record.ed25519_pub);
      const name = entry.record.label;
      const seed = vectors.ed25519_seeds_hex[name];
      assert.ok(seed, "fixture signer has a deterministic seed");
      const key = createPrivateKey({ key: Buffer.from("302e020100300506032b657004220420" + seed, "hex"), type: "pkcs8", format: "der" });
      const signature = sign(null, Buffer.from("ws-remote-account-v1/record\n" + scenario.canonical), key).toString("base64url");
      assert.equal(signature, scenario.signed.sig);
    }
    for (const client of [false, true]) {
      const expected = client ? scenario.client_error : scenario.relay_error;
      const check = () => verifyPause(roster, scenario.signed, { client, highestSeq: scenario.highest_seq });
      if (expected) await assert.rejects(check, { code: expected });
      else assert.deepEqual(await check(), scenario.signed);
    }
  });
}

test("pause wire parser rejects ambiguous encodings and the roster still refuses pause entries", async () => {
  const fixture = vectors.cases[0].signed;
  const raw = JSON.stringify(fixture);
  for (const text of [raw.replace('"pause_seq":1', '"pause_seq":1e0'),
    raw.replace('"pause_seq":1', '"pause_seq":1.0'), raw.replace('"pause_seq":1', '"pause_seq":-0'),
    raw.replace('"pause_seq":1', '"pause_seq":1,"pause_seq":2'),
    raw.replace('"pause_seq":1', '"pause_seq":9007199254740992')]) {
    assert.throws(() => signedPause(parseJSON(text)), { code: "invalid_record" });
  }
  for (const record of [{ ...fixture.record, issuer: "root:" + vectors.root_pub },
    { ...fixture.record, pause_seq: 0 }, { ...fixture.record, paused: 1 },
    { ...fixture.record, unexpected: true }]) assert.throws(() => canonicalPause(record), { code: "invalid_record" });
  assert.throws(() => signedPause({ ...fixture, sig: fixture.sig + "=" }), { code: "invalid_record" });
  const roster = await Roster.create(vectors.root_pub);
  await assert.rejects(() => roster.append(fixture), { code: "invalid_record" });
});
