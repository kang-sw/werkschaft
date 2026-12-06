import assert from "node:assert/strict";
import test from "node:test";
import { AccountService, AccountServiceError } from "./account-service.ts";
import { accountFixture } from "./account-service-fixture.test.ts";
import { decodeBase64URL, sha256Hex } from "./crypto.ts";
import { recordID, sign, verifyRequest, ZERO_HASH } from "./account-records.ts";
import type { Certificate, RequestHeaders } from "./account-records.ts";
import { meshPauseID, signMeshPause, verifyMeshPause } from "./mesh-pause.ts";
import type { SignedMeshPause } from "./mesh-pause.ts";

const code = (expected: string, status?: number) => (e: unknown) => e instanceof AccountServiceError && e.code === expected && (status === undefined || e.status === status);
async function fixture(approver = true) {
  const f = await accountFixture(approver);
  let pause: unknown = null, postError = "", staleOnce = false;
  const posts: SignedMeshPause[] = [], calls: RequestInit[] = [];
  const service = new AccountService({ accounts: f.accounts, hosts: f.hosts, now: () => 1700000000000,
    fetch: async (input, init = {}) => {
      const url = new URL(String(input));
      if (!url.pathname.endsWith("/mesh-pause")) return f.fetch(input, init);
      calls.push(init);
      assert.equal(init.credentials, "omit"); assert.equal(init.mode, "cors"); assert.equal(init.cache, "no-store");
      assert.equal(new Headers(init.headers).get("Authorization"), null);
      if (init.method === "GET") {
        await verifyRequest(f.identity.ed25519_public_key, "GET", "/v1/account/mesh-pause", await sha256Hex(""),
          Object.fromEntries(["X-WS-Device", "X-WS-Timestamp", "X-WS-Nonce", "X-WS-Signature"]
            .map(key => [key, new Headers(init.headers).get(key)])) as unknown as RequestHeaders);
        return Response.json({ pause });
      }
      assert.equal(new Headers(init.headers).get("Content-Type"), "application/json");
      assert.equal(new Headers(init.headers).get("X-WS-Signature"), null, "POST is signature-only");
      const signed = JSON.parse(String(init.body)) as SignedMeshPause;
      posts.push(signed);
      await verifyMeshPause(f.roster, signed);
      if (staleOnce) {
        staleOnce = false; pause = signMeshPause(decodeBase64URL(f.identity.ed25519_private_key, 32), { ...signed.record, pause_seq: 4 });
        return Response.json({ error: "stale_pause" }, { status: 409 });
      }
      if (postError) return Response.json({ error: { code: postError } }, { status: 409 });
      pause = signed;
      return Response.json({ record_id: await meshPauseID(signed.record), pause_seq: signed.record.pause_seq, paused: signed.record.paused }, { status: 201 });
    } });
  await service.acceptPairing(f.candidate);
  const ownRecord = f.candidate.device_cert.record as Certificate;
  const ownPause = async (pause_seq: number, paused = true, issuer?: string) =>
    signMeshPause(decodeBase64URL(f.identity.ed25519_private_key, 32), { v: 1, type: "mesh_pause", account_id: f.account_id, pause_seq, paused,
      issuer: issuer ?? "cert:" + await recordID(ownRecord) });
  return { ...f, service, posts, meshCalls: calls, ownRecord, ownPause,
    setPause(value: unknown) { pause = value; }, setPostError(value: string) { postError = value; }, staleOnce() { staleOnce = true; } };
}
test("mesh state reads are signed; pause and resume use increasing generations and signature-only posts", async () => {
  const f = await fixture();
  assert.equal(await f.service.meshPauseState(f.account_id), null);
  assert.equal(await f.service.canPauseMesh(f.account_id), true);
  assert.equal(await f.service.canResumeMesh(f.account_id), true);
  const [pause, resume] = await Promise.all([f.service.pauseMesh(f.account_id), f.service.resumeMesh(f.account_id)]);
  assert.deepEqual(f.posts.map(s => [s.record.pause_seq, s.record.paused]), [[1, true], [2, false]]);
  assert.equal(pause.record.issuer, "cert:" + await recordID(f.ownRecord));
  assert.deepEqual(await f.service.meshPauseState(f.account_id), resume);
  resume.record.paused = true;
  assert.equal((await f.service.meshPauseState(f.account_id))!.record.paused, false, "returned state cannot mutate held state");
  assert.equal(new Set(f.meshCalls.filter(c => c.method === "GET").map(c => new Headers(c.headers).get("X-WS-Nonce"))).size, 5);
});
test("non-approvers may pause but resume is refused locally before any request", async () => {
  const f = await fixture(false);
  assert.equal(await f.service.canPauseMesh(f.account_id), true); assert.equal(await f.service.canResumeMesh(f.account_id), false);
  await assert.rejects(f.service.resumeMesh(f.account_id), code("not_approver"));
  assert.equal(f.meshCalls.length, 0);
  assert.equal((await f.service.pauseMesh(f.account_id)).record.paused, true);
});
test("pause uses newest valid certificate; resume selects newest valid approver certificate", async () => {
  const f = await fixture();
  const newer = { ...f.ownRecord, label: "New phone", approver: false, issuer: "root:" + f.root };
  await f.roster.append(await sign(f.rootSeed, newer)); await f.service.sync(f.account_id);
  assert.equal((await f.service.pauseMesh(f.account_id)).record.issuer, "cert:" + await recordID(newer));
  assert.equal((await f.service.resumeMesh(f.account_id)).record.issuer, "cert:" + await recordID(f.ownRecord));
});
test("stale, invalid and missing records retain the highest verified pause", async () => {
  const f = await fixture(), held = await f.ownPause(8);
  f.setPause(held); assert.deepEqual(await f.service.meshPauseState(f.account_id), held);
  for (const value of [await f.ownPause(7, false), await f.ownPause(8, false), { ...await f.ownPause(9, false), sig: "x" }, null]) {
    f.setPause(value); assert.deepEqual(await f.service.meshPauseState(f.account_id), held);
  }
  assert.equal((await f.service.resumeMesh(f.account_id)).record.pause_seq, 9);
});
test("unknown issuer syncs only the roster once and retries; still-unknown records keep held state", async () => {
  const f = await fixture(), held = await f.ownPause(1);
  f.setPause(held); await f.service.meshPauseState(f.account_id);
  const newer = { ...f.ownRecord, label: "New phone", issuer: "root:" + f.root };
  await f.roster.append(await sign(f.rootSeed, newer));
  const fresh = await f.ownPause(2, false, "cert:" + await recordID(newer));
  f.setPause(fresh); f.calls.length = 0;
  assert.deepEqual(await f.service.meshPauseState(f.account_id), fresh);
  assert.deepEqual(f.calls.map(c => c.url.pathname), ["/v1/account/roster"]);
  f.setPause(await f.ownPause(3, false, "cert:" + "f".repeat(64))); f.calls.length = 0;
  assert.deepEqual(await f.service.meshPauseState(f.account_id), fresh);
  assert.equal(f.calls.length, 1);
});
test("a revoked key's pause is accepted, its resume is ignored, and local capabilities are disabled", async () => {
  const f = await fixture();
  await f.roster.append(await sign(f.rootSeed, { v: 1, type: "revoke", account_id: f.account_id,
    subject_ed25519_pub: f.identity.ed25519_public_key, mode: "retire", since_log_seq: 0, since_hash: ZERO_HASH, issuer: "root:" + f.root }));
  await f.service.sync(f.account_id);
  const held = await f.ownPause(1); f.setPause(held);
  assert.deepEqual(await f.service.meshPauseState(f.account_id), held);
  f.setPause(await f.ownPause(2, false)); assert.deepEqual(await f.service.meshPauseState(f.account_id), held);
  assert.equal(await f.service.canPauseMesh(f.account_id), false); assert.equal(await f.service.canResumeMesh(f.account_id), false);
  f.meshCalls.length = 0;
  await assert.rejects(f.service.pauseMesh(f.account_id), code("not_member"));
  await assert.rejects(f.service.resumeMesh(f.account_id), code("not_approver"));
  assert.equal(f.meshCalls.length, 0);
});
test("stale POST retries once with fresh state; relay codes retain status without leaking response text", async () => {
  const f = await fixture(); f.staleOnce();
  assert.equal((await f.service.pauseMesh(f.account_id)).record.pause_seq, 5);
  assert.deepEqual(f.posts.map(s => s.record.pause_seq), [1, 5]);
  for (const error of ["stale_pause", "not_member", "not_approver", "relay_unavailable"]) {
    f.setPostError(error); f.posts.length = 0;
    await assert.rejects(f.service.resumeMesh(f.account_id), code(error, 409));
    assert.equal(f.posts.length, error === "stale_pause" ? 2 : 1);
  }
});
