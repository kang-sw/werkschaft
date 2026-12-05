import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import {
  buildPairingClientBlob, decodeBase64URL, deriveDirectionalKeys, deriveSharedKey,
  encodeBase64URL, encodeWsAuthProtocol, envelopeAAD, generateVapidKeyPair,
  generateX25519KeyPair, normalizeWireEnvelopeId, openEnvelope, openPairingHostReply,
  openWire, parsePairURI, sealEnvelope, sealWire, sha256Hex, validateRelayURL,
  x25519SharedSecret, validatePWAOrigin, formatPWAPairURL, decodePairHash, DEFAULT_PWA_ORIGIN,
} from "./crypto.ts";
import type { Direction } from "./crypto.ts";

interface Vectors {
  v: number;
  encoding: string;
  host_id: string;
  slot_id: string;
  envelope_id: string;
  host_private_key: string;
  host_public_key: string;
  device_private_key: string;
  device_public_key: string;
  shared_secret_hex: string;
  keys: Record<Direction, string>;
  normalizations: { event_id: string; envelope_id: string }[];
  envelopes: { direction: Direction; nonce: string; plaintext: string; ciphertext: string; aad: string }[];
  pairing: {
    host_name: string; pairing_code: string; device_label: string; device_kind: "pwa";
    ephemeral_private_key: string; ephemeral_public_key: string; client_nonce: string;
    client_blob_nonce: string; reply_blob_nonce: string; client_key: string; reply_key: string;
    client_aad: string; reply_aad: string; client_plaintext: string; reply_plaintext: string;
    client_blob: string; host_reply_blob: string; slot_token: string; slot_token_hash: string;
  };
}
const v = JSON.parse(readFileSync(new URL("../../../internal/wsremote/testdata/e2e_vectors.json", import.meta.url), "utf8")) as Vectors;
const bytes = decodeBase64URL;
const enc = new TextEncoder();
const text = (value: Uint8Array): string => new TextDecoder("utf-8", { fatal: true }).decode(value);
const pair = v.pairing;
const payload = { devicePublicKey: bytes(v.device_public_key), deviceLabel: pair.device_label, deviceKind: pair.device_kind, nonce: pair.client_nonce };
const deterministic = { ephemeralPrivateKey: bytes(pair.ephemeral_private_key), nonce: bytes(pair.client_blob_nonce) };
const pairURI = `ws-pair://v1?relay=${encodeURIComponent("https://relay.example/base")}&host=${v.host_id}&pk=${v.host_public_key}&code=${pair.pairing_code}&name=Work+PC`;

test("all checked-in Go E2E vectors agree byte for byte", async () => {
  assert.equal(v.v, 1);
  assert.equal(encodeBase64URL(generateX25519KeyPair(bytes(v.host_private_key)).publicKey), v.host_public_key);
  assert.equal(encodeBase64URL(generateX25519KeyPair(bytes(v.device_private_key)).publicKey), v.device_public_key);
  assert.equal(encodeBase64URL(generateX25519KeyPair(bytes(pair.ephemeral_private_key)).publicKey), pair.ephemeral_public_key);
  assert.equal(Buffer.from(x25519SharedSecret(bytes(v.host_private_key), bytes(v.device_public_key))).toString("hex"), v.shared_secret_hex);
  const hostKeys = await deriveDirectionalKeys(bytes(v.host_private_key), bytes(v.device_public_key), v.host_id, v.slot_id);
  const deviceKeys = await deriveDirectionalKeys(bytes(v.device_private_key), bytes(v.host_public_key), v.host_id, v.slot_id);
  for (const direction of ["h2d", "d2h"] as const) {
    assert.equal(encodeBase64URL(hostKeys[direction]), v.keys[direction]);
    assert.deepEqual(deviceKeys[direction], hostKeys[direction]);
  }
  for (const normalization of v.normalizations) {
    assert.equal(await normalizeWireEnvelopeId(normalization.event_id), normalization.envelope_id);
  }
  for (const envelope of v.envelopes) {
    const key = deviceKeys[envelope.direction];
    assert.equal(text(envelopeAAD(v.host_id, v.slot_id, envelope.direction, v.envelope_id)), envelope.aad);
    assert.equal(sealEnvelope(key, v.host_id, v.slot_id, envelope.direction, v.envelope_id, enc.encode(envelope.plaintext), bytes(envelope.nonce)), envelope.ciphertext);
    assert.equal(text(openEnvelope(key, v.host_id, v.slot_id, envelope.direction, v.envelope_id, envelope.ciphertext)), envelope.plaintext);
  }
  const clientKey = await deriveSharedKey(bytes(pair.ephemeral_private_key), bytes(v.host_public_key), `${v.host_id}:${pair.pairing_code}`, "ws-remote-pair-v1/client-blob");
  assert.equal(encodeBase64URL(clientKey), pair.client_key);
  assert.equal(pair.client_aad, `ws-remote-pair-v1/client-blob:${v.host_id}:${pair.pairing_code}`);
  assert.equal(await buildPairingClientBlob(bytes(v.host_public_key), v.host_id, pair.pairing_code, payload, deterministic), pair.client_blob);
  const wrapper = JSON.parse(text(bytes(pair.client_blob))) as { v: number; eph_pub: string; ct: string };
  assert.equal(wrapper.v, 1);
  assert.equal(wrapper.eph_pub, pair.ephemeral_public_key);
  assert.equal(encodeBase64URL(bytes(wrapper.ct).subarray(0, 24)), pair.client_blob_nonce);
  assert.equal(text(openWire(clientKey, wrapper.ct, enc.encode(pair.client_aad))), pair.client_plaintext);
  assert.equal(sealWire(clientKey, bytes(pair.client_blob_nonce), enc.encode(pair.client_plaintext), enc.encode(pair.client_aad)), wrapper.ct);
  const replyContext = `${v.host_id}:${pair.pairing_code}:${pair.client_nonce}`;
  const replyKey = await deriveSharedKey(bytes(v.device_private_key), bytes(v.host_public_key), replyContext, "ws-remote-pair-v1/host-reply");
  assert.equal(encodeBase64URL(replyKey), pair.reply_key);
  assert.equal(pair.reply_aad, `ws-remote-pair-v1/host-reply:${replyContext}`);
  assert.equal(text(openWire(replyKey, pair.host_reply_blob, enc.encode(pair.reply_aad))), pair.reply_plaintext);
  assert.equal(sealWire(replyKey, bytes(pair.reply_blob_nonce), enc.encode(pair.reply_plaintext), enc.encode(pair.reply_aad)), pair.host_reply_blob);
  assert.deepEqual(await openPairingHostReply(bytes(v.device_private_key), bytes(v.host_public_key), v.host_id, pair.pairing_code, pair.client_nonce, pair.host_reply_blob), {
    hostID: v.host_id, hostName: pair.host_name, slotID: v.slot_id, slotToken: pair.slot_token,
  });
  assert.equal(await sha256Hex(pair.slot_token), pair.slot_token_hash);
  assert.equal(await sha256Hex(enc.encode(pair.slot_token)), pair.slot_token_hash);
});

test("base64url rejects padding, noncanonical bits, foreign alphabets, whitespace and oversize", () => {
  for (const malformed of ["A", "AA=", "AA==", "AB", "AAB", "a+b/", "AA\n", " AA", "!!", "A".repeat(65537)]) assert.throws(() => bytes(malformed), malformed);
  assert.throws(() => bytes("AA", 32));
  assert.deepEqual(bytes(""), new Uint8Array());
  assert.equal(encodeBase64URL(bytes("_w")), "_w");
});

test("X25519 rejects malformed and low-order peer keys and remote derivation rejects local drawer", async () => {
  for (const publicKey of [new Uint8Array(31), new Uint8Array(32), Uint8Array.of(1, ...new Uint8Array(31))]) {
    assert.throws(() => x25519SharedSecret(bytes(v.device_private_key), publicKey));
    await assert.rejects(deriveDirectionalKeys(bytes(v.device_private_key), publicKey, v.host_id, v.slot_id));
  }
  assert.throws(() => generateX25519KeyPair(new Uint8Array(31)));
  assert.throws(() => x25519SharedSecret(new Uint8Array(31), bytes(v.host_public_key)));
  for (const [host, slot] of [[v.host_id, "local-drawer"], ["", v.slot_id], [v.host_id, "x".repeat(65)]]) {
    await assert.rejects(deriveDirectionalKeys(bytes(v.device_private_key), bytes(v.host_public_key), host!, slot!));
    assert.throws(() => envelopeAAD(host!, slot!, "h2d", v.envelope_id));
  }
  assert.throws(() => envelopeAAD(v.host_id, v.slot_id, "wrong" as Direction, v.envelope_id));
  assert.throws(() => envelopeAAD(v.host_id, v.slot_id, "h2d", "gap:bad"));
  assert.throws(() => envelopeAAD(v.host_id + "\n", v.slot_id, "h2d", v.envelope_id));
  assert.equal(await normalizeWireEnvelopeId("reply\n"), await sha256Hex("reply\n"));
});

test("envelopes authenticate ciphertext, nonce, every metadata field and directional key", () => {
  const envelope = v.envelopes[0]!;
  const key = bytes(v.keys.h2d);
  for (const index of [0, 24, bytes(envelope.ciphertext).length - 1]) {
    const wire = bytes(envelope.ciphertext);
    wire[index] = wire[index]! ^ 1;
    assert.throws(() => openEnvelope(key, v.host_id, v.slot_id, "h2d", v.envelope_id, encodeBase64URL(wire)));
  }
  for (const [host, slot, direction, id] of [["other-host", v.slot_id, "h2d", v.envelope_id], [v.host_id, "other-slot", "h2d", v.envelope_id], [v.host_id, v.slot_id, "d2h", v.envelope_id], [v.host_id, v.slot_id, "h2d", "other-envelope"]]) {
    assert.throws(() => openEnvelope(key, host!, slot!, direction as Direction, id!, envelope.ciphertext));
  }
  assert.throws(() => openEnvelope(bytes(v.keys.d2h), v.host_id, v.slot_id, "h2d", v.envelope_id, envelope.ciphertext));
  for (const ciphertext of ["", encodeBase64URL(new Uint8Array(39)), envelope.ciphertext + "="]) assert.throws(() => openWire(key, ciphertext, new Uint8Array()));
  assert.throws(() => sealWire(key, new Uint8Array(23), new Uint8Array(), new Uint8Array()));
  assert.throws(() => sealWire(new Uint8Array(31), new Uint8Array(24), new Uint8Array(), new Uint8Array()));
  assert.throws(() => openWire(new Uint8Array(31), envelope.ciphertext, enc.encode(envelope.aad)));
  const largest = new Uint8Array(49112);
  const max = sealWire(key, new Uint8Array(24), largest, new Uint8Array());
  assert.equal(max.length, 65536);
  assert.deepEqual(openWire(key, max, new Uint8Array()), largest);
  assert.throws(() => sealWire(key, new Uint8Array(24), new Uint8Array(49113), new Uint8Array()));
});

test("randomized keypairs and envelopes roundtrip with distinct nonces", async () => {
  const device = generateX25519KeyPair();
  const host = generateX25519KeyPair();
  const key = (await deriveDirectionalKeys(device.privateKey, host.publicKey, "host", "slot")).d2h;
  const first = sealEnvelope(key, "host", "slot", "d2h", "event", enc.encode("Hello"));
  const second = sealEnvelope(key, "host", "slot", "d2h", "event", enc.encode("Hello"));
  assert.notEqual(first, second);
  assert.equal(text(openEnvelope(key, "host", "slot", "d2h", "event", first)), "Hello");
});

test("pair URI requires exact origin and exactly five single-valued fields", () => {
  assert.deepEqual(parsePairURI(pairURI), { relayURL: "https://relay.example/base", hostID: v.host_id, hostPublicKey: bytes(v.host_public_key), pairingCode: pair.pairing_code, hostName: "Work PC" });
  assert.deepEqual(parsePairURI(pairURI + "\n"), parsePairURI(pairURI));
  for (const raw of [pairURI.replace("ws-pair", "WS-PAIR"), pairURI.replace("v1?", "v1/?"), pairURI.replace("v1?", "v1:1?"), pairURI.replace("v1?", "user@v1?"), pairURI + "#fragment", pairURI + "#", pairURI + "&extra=x", pairURI + "&name=other", pairURI.replace("name=Work+PC", "other=Work"), pairURI.replace("name=Work+PC", "name=%ff"), pairURI.replace("name=Work+PC", "name=%"), pairURI + ";x=1", pairURI.replace(v.host_public_key, encodeBase64URL(new Uint8Array(32))), pairURI.replace(v.host_id, "bad%3Aid"), pairURI.replace(v.host_public_key, v.host_public_key + "%3D")]) assert.throws(() => parsePairURI(raw), raw);
});

test("relay URLs permit secure hosts and only exact literal loopback for plaintext", () => {
  for (const raw of ["https://relay.example", "wss://relay.example/base///", "http://127.0.0.1:8080/base", "ws://[::1]:9000"]) assert.equal(validateRelayURL(raw), raw);
  for (const raw of ["", "https:relay.example", "https:///relay.example", "https://", "https://user@relay.example", "https://@relay.example", "https://user:pass@relay.example", "https://relay.example?x=1", "https://relay.example?", "https://relay.example#", "http://localhost", "ws://relay.example", "http://192.168.1.1", "http://127.0.0.2", "http://127.1", "http://2130706433", "http://0x7f000001", "http://[::ffff:127.0.0.1]", "ws://[::]", "ftp://relay.example", "https://relay.example\\@evil.example", " https://relay.example", "https://relay.example\n", "https://relay.example:99999"]) assert.throws(() => validateRelayURL(raw), raw);
});

test("pair client validates labels, nonces, device kind and keys before sealing", async () => {
  for (const invalid of [{ ...payload, deviceKind: "phone" as "pwa" }, { ...payload, nonce: "AA" }, { ...payload, deviceLabel: "\ud800" }, { ...payload, devicePublicKey: new Uint8Array(32) }]) {
    await assert.rejects(buildPairingClientBlob(bytes(v.host_public_key), v.host_id, pair.pairing_code, invalid, deterministic));
  }
  await assert.rejects(buildPairingClientBlob(new Uint8Array(32), v.host_id, pair.pairing_code, payload, deterministic));
  await assert.rejects(buildPairingClientBlob(bytes(v.host_public_key), "bad:id", pair.pairing_code, payload, deterministic));
  await assert.rejects(buildPairingClientBlob(bytes(v.host_public_key), v.host_id, pair.pairing_code, { ...payload, deviceLabel: "x".repeat(50000) }, deterministic));
  const blob = await buildPairingClientBlob(bytes(v.host_public_key), v.host_id, pair.pairing_code, { ...payload, deviceLabel: "<>&\u2028\u2029" }, deterministic);
  const wrapper = JSON.parse(text(bytes(blob))) as { ct: string };
  const plaintext = text(openWire(bytes(pair.client_key), wrapper.ct, enc.encode(pair.client_aad)));
  assert.ok(plaintext.includes('"device_label":"\\u003c\\u003e\\u0026\\u2028\\u2029"'));
});

test("pair host reply rejects incorrect context, authentication and invalid payload identities", async () => {
  const open = (blob: string, code = pair.pairing_code, nonce = pair.client_nonce) => openPairingHostReply(bytes(v.device_private_key), bytes(v.host_public_key), v.host_id, code, nonce, blob);
  await assert.rejects(open(pair.host_reply_blob, "wrong-code"));
  await assert.rejects(open(pair.host_reply_blob, pair.pairing_code, "AA"));
  await assert.rejects(open(pair.host_reply_blob + "="));
  const original = JSON.parse(pair.reply_plaintext) as Record<string, unknown>;
  for (const patch of [{ v: 2 }, { host_id: "other-host" }, { slot_id: "local-drawer" }, { slot_id: "bad:id" }, { slot_token: "AA" }, { host_name: 7 }]) {
    const blob = sealWire(bytes(pair.reply_key), bytes(pair.reply_blob_nonce), enc.encode(JSON.stringify({ ...original, ...patch })), enc.encode(pair.reply_aad));
    await assert.rejects(open(blob));
  }
});

test("WebSocket protocol auth encodes the UTF-8 bearer string, and VAPID keys are interoperable P-256", async () => {
  assert.equal(encodeWsAuthProtocol("slot-secret"), "ws-auth.c2xvdC1zZWNyZXQ");
  assert.equal(text(bytes(encodeWsAuthProtocol(pair.slot_token).slice(8))), pair.slot_token);
  assert.equal(text(bytes(encodeWsAuthProtocol("세계").slice(8))), "세계");
  assert.throws(() => encodeWsAuthProtocol(""));
  const vapid = await generateVapidKeyPair();
  const raw = bytes(vapid.publicKey, 65);
  assert.equal(raw[0], 4);
  assert.equal(vapid.privateKey.kty, "EC");
  assert.equal(vapid.privateKey.crv, "P-256");
  assert.equal(bytes(vapid.privateKey.d, 32).length, 32);
  assert.deepEqual(raw.subarray(1, 33), bytes(vapid.privateKey.x, 32));
  assert.deepEqual(raw.subarray(33), bytes(vapid.privateKey.y, 32));
  const privateKey = await crypto.subtle.importKey("jwk", vapid.privateKey, { name: "ECDSA", namedCurve: "P-256" }, false, ["sign"]);
  const publicKey = await crypto.subtle.importKey("raw", new Uint8Array(raw), { name: "ECDSA", namedCurve: "P-256" }, false, ["verify"]);
  const signature = await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, privateKey, enc.encode("VAPID test"));
  assert.ok(await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, publicKey, signature, enc.encode("VAPID test")));
});


test("PWA origins normalize paths and restrict plaintext authorities", () => {
  for (const [raw, expected] of [
    ["  ", ""], [" HTTPS://example.com ", "https://example.com/"],
    ["https://example.com/remote///", "https://example.com/remote/"],
    ["http://127.0.0.1:8080", "http://127.0.0.1:8080/"],
    ["http://127.0.0.2:8080", "http://127.0.0.2:8080/"],
    ["http://127.255.255.254/app", "http://127.255.255.254/app/"],
    ["http://[::1]:8080/", "http://[::1]:8080/"],
    ["http://[0:0:0:0:0:0:0:1]:8080/", "http://[::1]:8080/"],
    ["http://[::ffff:127.0.0.2]:8080/", "http://[::ffff:7f00:2]:8080/"],
  ]) assert.equal(validatePWAOrigin(raw!), expected);
  for (const raw of [
    "http://localhost", "http://example.com", "http://127.1", "http://2130706433",
    "http://0x7f000001", "http://0177.0.0.1", "http://127.01.0.1", "http://127.0.0.256",
    "http://[::ffff:192.168.1.1]:8080", "http://[::2]:8080", "ws://127.0.0.1", "ftp://example.com",
    "https:example.com", "https:///example.com", "https://user:pass@example.com",
    "https://@example.com", "https://example.com?", "https://example.com#",
    "https://example.com/a b", "https://example.com/\\x", "https://exa\nmple.com",
    "https://example.com/\u0000", "https://example.com:99999",
  ]) assert.throws(() => validatePWAOrigin(raw), raw);
});

test("Scan-to-Open round trips raw pairing URIs and rejects hostile wrappers", () => {
  const key = encodeBase64URL(generateX25519KeyPair().publicKey);
  const raw = "ws-pair://v1?" + new URLSearchParams({ relay: "https://relay.example", host: "host", pk: key, code: "code", name: "Work PC" });
  const payload = encodeBase64URL(new TextEncoder().encode(raw));
  assert.equal(formatPWAPairURL("", "  " + raw + "  "), DEFAULT_PWA_ORIGIN + "#pair=" + payload);
  assert.equal(formatPWAPairURL("https://example.com/remote///", raw), "https://example.com/remote/#pair=" + payload);
  for (const origin of ["https://example.com/", "http://127.0.0.1:8080/", "http://127.0.0.2:8080/", "http://[::1]:8080/"]) {
    assert.equal(formatPWAPairURL(origin, raw), origin + "#pair=" + payload);
    assert.deepEqual(parsePairURI(" \n" + origin + "#pair=" + payload + " \n"), parsePairURI(raw));
  }
  assert.deepEqual(parsePairURI(" " + raw + " "), parsePairURI(raw));
  assert.equal(decodePairHash(" #pair=" + payload + " "), raw);
  assert.equal(decodePairHash("pair=" + payload), raw);
  for (const hash of ["", "#pair=", "#other=" + payload, "#pair=" + payload + "=", "#pair=" + payload + "&x=1",
    "#pair=%61", "#pair=a b", "#pair=a\nb", "#pair=A", "#pair=_w",
    "#pair=" + encodeBase64URL(new TextEncoder().encode("https://example.com/#pair=" + payload)),
    "#pair=" + encodeBase64URL(new TextEncoder().encode("ws-pair://v1?bad=1"))]) {
    assert.throws(() => decodePairHash(hash), hash);
  }
  for (const url of ["https://example.com", "https://example.com/#pair=", "https://example.com/?x=1#pair=" + payload,
    "http://localhost/#pair=" + payload, "http://127.1/#pair=" + payload,
    "https://user@example.com/#pair=" + payload, "https://example.com/ #pair=" + payload,
    "https://example.com/\\#pair=" + payload, "https://example.com/\n#pair=" + payload,
    "https://example.com/#pair=" + payload + "&x", "https://example.com/#pair=" + payload + "=",
    "https://example.com/#pair=%61", raw + "#bad"]) assert.throws(() => parsePairURI(url), url);
  assert.throws(() => formatPWAPairURL("", "https://example.com/#pair=" + payload));
  assert.throws(() => formatPWAPairURL("", "ws-pair://v1?bad=1"));
  assert.throws(() => formatPWAPairURL("http://localhost", raw));
});
