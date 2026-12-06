import assert from "node:assert/strict";
import test from "node:test";
import { redeemPairingURI } from "./adapters.ts";
import { accountFixture, b64 } from "./account-service-fixture.test.ts";
import { AccountService } from "./account-service.ts";
import { decodeBase64URL, deriveSharedKey, generateX25519KeyPair, openWire, sealWire } from "./crypto.ts";
import { sign } from "./account-records.ts";
import { FakeTimers } from "./recovery-fixtures.test.ts";

const utf8 = new TextEncoder(), decode = new TextDecoder();
for (const mode of ["valid", "forged", "unknown", "root", "legacy"] as const) {
  test(`pairing ${mode}: authenticated host credentials survive; membership requires a verified roster`, async () => {
    const f = await accountFixture();
    const hostX = generateX25519KeyPair(new Uint8Array(32).fill(3)), clientKeys: string[] = [], edKeys: string[] = [];
    const account = structuredClone(f.candidate);
    if (mode === "forged") account.device_cert.sig = b64(new Uint8Array(64));
    if (mode === "unknown") account.device_cert = await sign(f.hostSeed, { ...account.device_cert.record, issuer: "cert:" + "f".repeat(64) });
    if (mode === "root") account.account_id = "0".repeat(32);
    let replyBlob = "";
    const fetch: typeof globalThis.fetch = async (input, init = {}) => {
      const url = new URL(String(input));
      if (url.pathname.startsWith("/v1/account/")) return f.fetch(input, init);
      if (url.pathname.endsWith("/redeem")) {
        const blob = JSON.parse(String(init.body)).client_blob as string;
        const wrapper = JSON.parse(decode.decode(decodeBase64URL(blob))) as { eph_pub: string; ct: string };
        const info = "ws-remote-pair-v1/client-blob";
        const key = await deriveSharedKey(hostX.privateKey, decodeBase64URL(wrapper.eph_pub), "host-one:pair-code", info);
        const client = JSON.parse(decode.decode(openWire(key, wrapper.ct, utf8.encode(info + ":host-one:pair-code")))) as { device_pub: string; device_ed25519_pub: string; nonce: string };
        clientKeys.push(client.device_pub); edKeys.push(client.device_ed25519_pub);
        const salt = "host-one:pair-code:" + client.nonce, replyInfo = "ws-remote-pair-v1/host-reply";
        const replyKey = await deriveSharedKey(hostX.privateKey, decodeBase64URL(client.device_pub), salt, replyInfo);
        replyBlob = sealWire(replyKey, new Uint8Array(24).fill(5), utf8.encode(JSON.stringify({
          v: 1, host_id: "host-one", host_name: "PC", slot_id: "dev-slot", slot_token: b64(new Uint8Array(32).fill(6)),
          ...(mode === "legacy" ? {} : { account }),
        })), utf8.encode(replyInfo + ":" + salt));
        return Response.json({ status: "pending", redeem_ticket: "ticket" });
      }
      return Response.json({ status: "approved", slot_id: "dev-slot", host_reply_blob: replyBlob });
    };
    const service = new AccountService({ hosts: f.hosts, accounts: f.accounts, fetch });
    const uri = "ws-pair://v1?relay=https%3A%2F%2Faccount.example&host=host-one&pk=" + b64(hostX.publicKey) + "&code=pair-code&name=PC";
    const hosts = [];
    for (let i = 0; i < 2; i++) {
      hosts.push(await redeemPairingURI(uri, { deviceLabel: "Phone", accountService: service, fetch, timers: new FakeTimers() }));
    }
    assert.equal(clientKeys[0], clientKeys[1]); assert.equal(clientKeys[0], f.identity.x25519_public_key);
    assert.equal(edKeys[0], edKeys[1]); assert.equal(edKeys[0], f.identity.ed25519_public_key);
    for (const host of hosts) {
      assert.equal(host.status, "paired"); assert.equal(host.slot_token, b64(new Uint8Array(32).fill(6)));
      assert.equal(host.account_id, mode === "valid" ? f.account_id : undefined);
    }
    assert.equal((await f.accounts.listAccounts()).length, mode === "valid" ? 1 : 0);
  });
}
