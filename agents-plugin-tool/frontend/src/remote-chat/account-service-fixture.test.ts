import assert from "node:assert/strict";
import { ed25519 } from "@noble/curves/ed25519.js";
import { AccountService } from "./account-service.ts";
import { MemoryAccountStore } from "./account-storage.ts";
import { Roster } from "./account-roster.ts";
import { accountID, accountSlotID, deviceID, recordID, sign } from "./account-records.ts";
import { verifyRequest, verifySignature } from "./account-records.ts";
import type { Certificate, Enrollment, RequestHeaders, SignedRecord } from "./account-records.ts";
import { decodeBase64URL, deriveSharedKey, encodeBase64URL, generateX25519KeyPair, sealWire, sha256Hex } from "./crypto.ts";
import { MemoryStore } from "./storage.ts";

export const b64 = encodeBase64URL;
export async function accountFixture(approver = true) {
  const accounts = new MemoryAccountStore(), hosts = new MemoryStore();
  const identity = await accounts.identity(), rootSeed = new Uint8Array(32).fill(1), hostSeed = new Uint8Array(32).fill(2);
  const root = b64(ed25519.getPublicKey(rootSeed)), hostEd = b64(ed25519.getPublicKey(hostSeed));
  const hostX = generateX25519KeyPair(new Uint8Array(32).fill(3));
  const roster = await Roster.create(root), account_id = await accountID(decodeBase64URL(root, 32));
  const hostCert: Certificate = { v: 1, type: "cert", account_id, kind: "host", subject_id: "host-one", label: "PC",
    x25519_pub: b64(hostX.publicKey), ed25519_pub: hostEd, approver: true, token_hash: "a".repeat(64), issuer: "root:" + root };
  await roster.append(await sign(rootSeed, hostCert));
  const deviceCert: Certificate = { v: 1, type: "cert", account_id, kind: "device",
    subject_id: await deviceID(decodeBase64URL(identity.ed25519_public_key, 32)), label: "Phone",
    x25519_pub: identity.x25519_public_key, ed25519_pub: identity.ed25519_public_key, approver, token_hash: "", issuer: "cert:" + await recordID(hostCert) };
  const signedDevice = await sign(hostSeed, deviceCert);
  await roster.append(signedDevice);
  const candidate = { account_id, root_pub: root, relay_url: "https://account.example", device_cert: signedDevice };
  const calls: { url: URL; init: RequestInit }[] = [], posts: SignedRecord[] = [];
  const changed: string[] = [];
  let grants: unknown[] = [], enrollments: unknown[] = [], responseOverride: unknown, postError = "";
  const fetch: typeof globalThis.fetch = async (input, init = {}) => {
    const url = new URL(String(input));
    calls.push({ url, init });
    assert.equal(init.mode, "cors"); assert.equal(init.credentials, "omit"); assert.equal(init.cache, "no-store");
    if (init.method === "GET") {
      const headers = Object.fromEntries(["X-WS-Device", "X-WS-Timestamp", "X-WS-Nonce", "X-WS-Signature"]
        .map(key => [key, new Headers(init.headers).get(key)])) as unknown as RequestHeaders;
      await verifyRequest(identity.ed25519_public_key, "GET", url.pathname + url.search, await sha256Hex(""), headers);
    }
    if (url.pathname.endsWith("/roster")) {
      const after = Number(url.searchParams.get("after_seq"));
      return Response.json(responseOverride ?? { account_id, root_pub: root, head: roster.head(), entries: roster.entries(after) });
    }
    if (url.pathname.endsWith("/grants")) return Response.json({ grants });
    if (url.pathname.endsWith("/enrollments")) return Response.json({ enrollments });
    if (init.method === "POST") {
      if (postError) return Response.json({ error: postError }, { status: 409 });
      const signed = JSON.parse(String(init.body)) as SignedRecord;
      await verifySignature(identity.ed25519_public_key, signed);
      posts.push(signed);
      await roster.append(signed);
      return Response.json({ head: roster.head() }, { status: 201 });
    }
    assert.fail(url.href);
  };
  const service = new AccountService({ accounts, hosts, fetch, now: () => 1700000000000, onHostChanged: async host => { changed.push(host.host_id + ":" + host.status); } });
  async function grant(n = 1) {
    const grant_id = "g-" + n.toString(16).padStart(24, "0"), nonce = b64(new Uint8Array(16).fill(n));
    const slot_id = await accountSlotID(decodeBase64URL(identity.ed25519_public_key, 32));
    const salt = "host-one:" + grant_id + ":" + nonce, info = "ws-remote-account-v1/slot-grant";
    const key = await deriveSharedKey(hostX.privateKey, decodeBase64URL(identity.x25519_public_key, 32), salt, info);
    const sealed = sealWire(key, new Uint8Array(24).fill(n), new TextEncoder().encode(JSON.stringify({
      v: 1, host_id: "host-one", host_name: "PC", slot_id, slot_token: b64(new Uint8Array(32).fill(n)),
    })), new TextEncoder().encode(info + ":" + salt));
    return { grant_id, host_id: "host-one", device_id: deviceCert.subject_id, slot_id, nonce, sealed };
  }
  async function pending() {
    const enrollment: Enrollment = { v: 1, type: "enroll", account_id, host_id: "host-two", host_label: "Other PC",
      x25519_pub: b64(generateX25519KeyPair(new Uint8Array(32).fill(4)).publicKey),
      ed25519_pub: b64(ed25519.getPublicKey(new Uint8Array(32).fill(5))), token_hash: "b".repeat(64) };
    const { enrollmentID } = await import("./account-records.ts");
    const { v: _v, type: _t, account_id: _a, ...wire } = enrollment;
    enrollments = [{ ...wire, enrollment_id: await enrollmentID(enrollment), expires_at: "2099-01-01T00:00:00Z" }];
    return enrollment;
  }
  return { accounts, hosts, identity, rootSeed, root, hostSeed, hostEd, hostCert, roster, account_id, candidate, service, calls, posts, changed, fetch, grant, pending,
    setGrants(value: unknown[]) { grants = value; }, setRosterResponse(value: unknown) { responseOverride = value; }, setPostError(value: string) { postError = value; } };
}
