import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { ed25519, x25519 } from "@noble/curves/ed25519.js";
import {
  decodeBase64URL, deriveSharedKey, encodeBase64URL, openPairingHostReply, openWire,
  sealWire, sha256Hex,
} from "./crypto.ts";
import {
  accountPairingClientWire, buildAccountPairingClientBlob, openAccountPairingHostReply,
  openSlotGrant, parseAccountPairingReply, parsePairingAccount, parsePairingReplyWire,
} from "./account-grant.ts";
import { accountID, deviceID, sign } from "./account-records.ts";
import type { Certificate } from "./account-records.ts";
const v: {
  format: string; host_x25519_seed_hex: string; device_x25519_seed_hex: string;
  host_id: string; host_name: string; slot_id: string; slot_token: string;
  grant_id: string; nonce: string; wire_nonce_hex: string; plaintext: string; sealed: string;
} = JSON.parse(readFileSync(new URL("../../../internal/wsremote/testdata/slot_grant_vectors.json", import.meta.url), "utf8"));
const hostSeed = new Uint8Array(Buffer.from(v.host_x25519_seed_hex, "hex"));
const deviceSeed = new Uint8Array(Buffer.from(v.device_x25519_seed_hex, "hex"));
const hostPub = x25519.getPublicKey(hostSeed), devicePub = x25519.getPublicKey(deviceSeed);
const deviceEdPub = ed25519.getPublicKey(deviceSeed);
const utf8 = new TextEncoder();
const reply = { hostID: v.host_id, hostName: v.host_name, slotID: v.slot_id, slotToken: v.slot_token };

test("shared Go slot grant opens only under its exact domain and context", async () => {
  assert.equal(v.format, "ws-remote-account-v1/slot-grant");
  assert.deepEqual(await openSlotGrant(deviceSeed, hostPub, v.host_id, v.grant_id, v.nonce, v.sealed), reply);
  const context = `${v.host_id}:${v.grant_id}:${v.nonce}`;
  const key = await deriveSharedKey(deviceSeed, hostPub, context, v.format);
  assert.equal(new TextDecoder().decode(openWire(key, v.sealed, utf8.encode(`${v.format}:${context}`))), v.plaintext);
  assert.equal(sealWire(key, new Uint8Array(Buffer.from(v.wire_nonce_hex, "hex")), utf8.encode(v.plaintext), utf8.encode(`${v.format}:${context}`)), v.sealed);
  await assert.rejects(openPairingHostReply(deviceSeed, hostPub, v.host_id, v.grant_id, v.nonce, v.sealed));
  const pairLabelKey = await deriveSharedKey(deviceSeed, hostPub, context, "ws-remote-pair-v1/host-reply");
  assert.throws(() => openWire(pairLabelKey, v.sealed, utf8.encode(`ws-remote-pair-v1/host-reply:${context}`)));
  for (const [host, grant, nonce, sealed] of [
    [v.host_id + "x", v.grant_id, v.nonce, v.sealed], [v.host_id, v.grant_id + "x", v.nonce, v.sealed],
    [v.host_id, v.grant_id, encodeBase64URL(new Uint8Array(16)), v.sealed],
    [v.host_id, v.grant_id, v.nonce, v.sealed.slice(0, -2)],
    [v.host_id, "bad:grant", v.nonce, v.sealed], [v.host_id, v.grant_id, v.nonce + "=", v.sealed],
    [v.host_id, v.grant_id, "AA", v.sealed], [v.host_id + "\n", v.grant_id, v.nonce, v.sealed],
  ] as const) await assert.rejects(openSlotGrant(deviceSeed, hostPub, host, grant, nonce, sealed));
  await assert.rejects(openSlotGrant(deviceSeed, new Uint8Array(32), v.host_id, v.grant_id, v.nonce, v.sealed));
  // An authentic ciphertext still needs pairing-reply payload validation.
  const plain: Record<string, unknown> = JSON.parse(v.plaintext);
  for (const mutation of [{ v: 2 }, { host_id: "other-host" }, { slot_id: "local-drawer" }, { slot_id: "x\n" }, { slot_token: "AA" }, { host_name: 7 }, { host_name: "\ud800" }]) {
    const sealed = sealWire(key, new Uint8Array(24), utf8.encode(JSON.stringify({ ...plain, ...mutation })), utf8.encode(`${v.format}:${context}`));
    await assert.rejects(openSlotGrant(deviceSeed, hostPub, v.host_id, v.grant_id, v.nonce, sealed));
  }
});
test("additive pairing client wire carries the stable Ed25519 identity", async () => {
  const payload = { devicePublicKey: devicePub, deviceEd25519PublicKey: deviceEdPub, deviceLabel: "Phone <&> café", deviceKind: "pwa" as const, nonce: v.nonce };
  const wire = accountPairingClientWire(payload);
  assert.deepEqual(wire, { v: 1, device_pub: encodeBase64URL(devicePub), device_label: payload.deviceLabel, device_kind: "pwa", nonce: v.nonce, device_ed25519_pub: encodeBase64URL(deviceEdPub) });
  const blob = await buildAccountPairingClientBlob(hostPub, v.host_id, v.grant_id, payload, { ephemeralPrivateKey: deviceSeed, nonce: new Uint8Array(24) });
  const outer = JSON.parse(new TextDecoder().decode(decodeBase64URL(blob))) as { v: number; eph_pub: string; ct: string };
  assert.equal(outer.v, 1);
  const key = await deriveSharedKey(hostSeed, decodeBase64URL(outer.eph_pub, 32), `${v.host_id}:${v.grant_id}`, "ws-remote-pair-v1/client-blob");
  const raw = new TextDecoder().decode(openWire(key, outer.ct, utf8.encode(`ws-remote-pair-v1/client-blob:${v.host_id}:${v.grant_id}`)));
  assert.deepEqual(JSON.parse(raw), wire);
  assert.ok(raw.includes("\\u003c"));
  assert.throws(() => accountPairingClientWire({ ...payload, deviceEd25519PublicKey: new Uint8Array(31) }));
  assert.throws(() => accountPairingClientWire({ ...payload, devicePublicKey: new Uint8Array(32) }));
  assert.throws(() => accountPairingClientWire({ ...payload, nonce: "AA" }));
});
test("pairing account candidate binds root and our keys; invalid metadata preserves host scope", async () => {
  const rootSeed = new Uint8Array(32).fill(88), root = ed25519.getPublicKey(rootSeed);
  const account_id = await accountID(root);
  const cert: Certificate = { v: 1, type: "cert", account_id, kind: "device", subject_id: await deviceID(deviceEdPub), label: "Phone",
    x25519_pub: encodeBase64URL(devicePub), ed25519_pub: encodeBase64URL(deviceEdPub), approver: true, token_hash: "", issuer: "root:" + encodeBase64URL(root) };
  const account = { account_id, root_pub: encodeBase64URL(root), relay_url: "https://relay.example", device_cert: await sign(rootSeed, cert) };
  const wire = { ...JSON.parse(v.plaintext) as object, account };
  assert.deepEqual(await parsePairingAccount(account, deviceEdPub, devicePub), account);
  assert.deepEqual(await parseAccountPairingReply(wire, v.host_id, deviceEdPub, devicePub), { ...reply, account });
  assert.deepEqual(await parseAccountPairingReply(JSON.stringify(wire), v.host_id, deviceEdPub, devicePub), { ...reply, account });
  for (const raw of [JSON.stringify(wire).replace('"approver":true', '"approver":false,"approver":true'),
    JSON.stringify(wire).replace('"record":{"v":1', '"record":{"v":1e0')]) {
    assert.deepEqual(await parseAccountPairingReply(raw, v.host_id, deviceEdPub, devicePub), reply);
  }
  assert.deepEqual(await parseAccountPairingReply(JSON.parse(v.plaintext), v.host_id, deviceEdPub, devicePub), reply);
  for (const bad of [null, { ...account, extra: 1 }, { ...account, account_id: "a".repeat(32) },
    { ...account, root_pub: "bad" }, { ...account, relay_url: "http://relay.example" },
    { ...account, device_cert: { ...account.device_cert, sig: "bad" } },
    { ...account, device_cert: await sign(rootSeed, { ...cert, account_id: "a".repeat(32) }) },
  ]) {
    await assert.rejects(parsePairingAccount(bad, deviceEdPub, devicePub));
    assert.deepEqual(await parseAccountPairingReply({ ...wire, account: bad }, v.host_id, deviceEdPub, devicePub), reply);
  }
  await assert.rejects(parsePairingAccount(account, ed25519.getPublicKey(hostSeed), devicePub));
  await assert.rejects(parsePairingAccount(account, deviceEdPub, hostPub));
  const context = `${v.host_id}:${v.grant_id}:${v.nonce}`;
  const key = await deriveSharedKey(hostSeed, devicePub, context, "ws-remote-pair-v1/host-reply");
  const blob = sealWire(key, new Uint8Array(24), utf8.encode(JSON.stringify(wire)), utf8.encode(`ws-remote-pair-v1/host-reply:${context}`));
  assert.deepEqual(await openAccountPairingHostReply(deviceSeed, hostPub, v.host_id, v.grant_id, v.nonce, blob, deviceEdPub), { ...reply, account });
  assert.deepEqual(await openPairingHostReply(deviceSeed, hostPub, v.host_id, v.grant_id, v.nonce, blob), reply);
  assert.deepEqual(parsePairingReplyWire({ ...JSON.parse(v.plaintext), future_member: true }, v.host_id), reply);
  assert.equal((await sha256Hex(v.slot_token)).length, 64);
});
