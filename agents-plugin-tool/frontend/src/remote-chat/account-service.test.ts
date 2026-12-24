import assert from "node:assert/strict";
import test from "node:test";
import { AccountServiceError } from "./account-service.ts";
import { accountFixture, b64 } from "./account-service-fixture.test.ts";
import { enrollmentID, recordID, sign } from "./account-records.ts";
import { ed25519 } from "@noble/curves/ed25519.js";
import type { HostRecord } from "./types.ts";

const errorCode = (code: string) => (error: unknown) => error instanceof AccountServiceError && error.code === code;
test("binding proves a pinned root chain; signatures, unknown issuers, root and own-key mismatch cannot bind", async () => {
  for (const mode of ["valid", "forged", "unknown", "root", "keys", "missing"] as const) {
    const f = await accountFixture();
    const candidate = structuredClone(f.candidate);
    if (mode === "forged") candidate.device_cert.sig = b64(new Uint8Array(64));
    if (mode === "unknown") candidate.device_cert = await sign(f.hostSeed, { ...f.candidate.device_cert.record, issuer: "cert:" + "f".repeat(64) });
    if (mode === "root") candidate.root_pub = b64(ed25519.getPublicKey(new Uint8Array(32).fill(9)));
    if (mode === "keys" && candidate.device_cert.record.type === "cert") candidate.device_cert.record.x25519_pub = b64(new Uint8Array(32).fill(2));
    if (mode === "missing") f.setRosterResponse({ account_id: f.account_id, root_pub: f.root, head: { seq: 0, hash: "0".repeat(64) }, entries: [] });
    if (mode === "valid") {
      assert.equal(await f.service.acceptPairing(candidate), f.account_id);
      assert.equal((await f.service.status(f.account_id)).own?.active, true);
      assert.equal((await f.accounts.listAccounts())[0]!.head.seq, 2);
    } else {
      await assert.rejects(f.service.acceptPairing(candidate));
      assert.deepEqual(await f.accounts.listAccounts(), [], mode);
    }
  }
});

test("discovery replaces grants by host ID, keeps contacts, and pins signed roster/grants reads", async () => {
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
  await f.hosts.putContact({ host_id: "host-one", session_reply_id: "session", session_label: "S", dir_name: "", branch_name: "", harness: "codex",
    hosted: true, binding_mode: "remote_bound", delivery_mode: "auto-wake", turn_state: "idle", status: "running", updated_at: "old" });
  const grant1 = await f.grant(1); f.setGrants([grant1]);
  await f.service.sync(f.account_id);
  const first = (await f.hosts.getHost("host-one"))!;
  assert.equal(first.account_id, f.account_id); assert.equal(first.grant_id, grant1.grant_id);
  assert.equal(first.device_public_key, f.identity.x25519_public_key);
  assert.equal(first.host_public_key, f.hostCert.x25519_pub);
  assert.equal(first.relay_url, f.candidate.relay_url); assert.equal(first.status, "paired");
  assert.equal((await f.accounts.getGrant(f.account_id, "host-one"))!.grant_id, grant1.grant_id);
  await f.service.sync();
  assert.equal(f.changed.length, 1, "unchanged grants write no host rows");
  const grant2 = await f.grant(2); f.setGrants([grant2]);
  await f.service.sync(f.account_id);
  assert.equal((await f.hosts.getHost("host-one"))!.grant_id, grant2.grant_id);
  assert.notEqual((await f.hosts.getHost("host-one"))!.slot_token, first.slot_token);
  assert.equal((await f.hosts.listHosts()).length, 1);
  assert.equal((await f.hosts.listContacts()).length, 1);
  assert.ok(f.calls.some(c => c.url.pathname.endsWith("/roster") && c.url.search === "?after_seq=2"));
  assert.ok(f.calls.some(c => c.url.pathname.endsWith("/grants")));
  assert.equal(new Set(f.calls.map(c => new Headers(c.init.headers).get("X-WS-Nonce"))).size, f.calls.length);
});

test("legacy and same-account hosts upgrade; other accounts stay isolated and inactive records recover", async () => {
  for (const scenario of ["direct", "account-direct", "other", "revoked", "unpaired"] as const) {
    const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
    const existing: HostRecord = { host_id: "host-one", host_name: "Direct", relay_url: "https://direct.example", is_local: false, last_seq: 99,
      status: scenario === "revoked" || scenario === "unpaired" ? scenario : "paired", updated_at: "old", slot_token: "DIRECT",
      ...(scenario === "other" ? { account_id: "other", grant_id: "old" } : scenario === "account-direct" ? { account_id: f.account_id } : {}) };
    await f.hosts.putHost(existing); f.setGrants([await f.grant()]);
    await f.service.sync(f.account_id);
    const result = (await f.hosts.getHost("host-one"))!;
    if (scenario !== "other") {
      assert.equal(result.status, "paired"); assert.equal(result.account_id, f.account_id); assert.equal(result.last_seq, 0);
      assert.equal(result.host_name, existing.host_name); assert.equal(f.changed.length, 1);
      await f.service.sync(f.account_id); assert.equal(f.changed.length, 1);
    } else assert.deepEqual(result, existing, scenario);
  }
});

test("a self-issued grant for the local daemon's own host row is ignored", async () => {
  // A Desktop enrolled through its own daemon may still receive that daemon's slot grant.
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
  const local: HostRecord = { host_id: "host-one", host_name: "This PC", relay_url: "", is_local: true, status: "local", last_seq: 0, updated_at: "old" };
  await f.hosts.putHost(local); f.setGrants([await f.grant()]);
  const grantReads = () => f.calls.filter((c) => c.url.pathname.endsWith("/grants")).length;
  const before = grantReads();
  await f.service.sync(f.account_id);
  assert.equal(grantReads(), before + 1, "the grant was fetched, so the is_local guard ran");
  assert.deepEqual(await f.hosts.getHost("host-one"), local);
  assert.deepEqual(f.changed, []);
  assert.equal(await f.accounts.getGrant(f.account_id, "host-one"), undefined);
});

test("verified host revocation persists before grants failure and leaves unrelated guests alone", async () => {
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
  f.setGrants([await f.grant()]); await f.service.sync();
  await f.hosts.putHost({ host_id: "guest-host", host_name: "Guest", relay_url: "https://guest.example", is_local: false, status: "paired", last_seq: 0, updated_at: "old" });
  await f.roster.append(await sign(f.rootSeed, { v: 1, type: "revoke", account_id: f.account_id, subject_ed25519_pub: f.hostEd,
    mode: "retire", since_log_seq: 0, since_hash: "0".repeat(64), issuer: "root:" + f.root }));
  await f.service.sync();
  assert.equal((await f.hosts.getHost("host-one"))!.status, "revoked");
  assert.equal((await f.hosts.getHost("guest-host"))!.status, "paired");
});

test("sync rejects a rollback/non-extension and serializes concurrent reads per account", async () => {
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
  await Promise.all([f.service.sync(f.account_id), f.service.sync(f.account_id)]);
  const paths = f.calls.slice(1).map(c => c.url.pathname);
  assert.deepEqual(paths, ["/v1/account/roster", "/v1/account/grants", "/v1/account/roster", "/v1/account/grants"]);
  f.setRosterResponse({ account_id: f.account_id, root_pub: f.root, head: { seq: 0, hash: "0".repeat(64) }, entries: [] });
  await assert.rejects(f.service.sync(f.account_id), errorCode("head_mismatch"));
  assert.equal((await f.service.status(f.account_id)).head.seq, 2);
  assert.equal((await f.accounts.listAccounts())[0]!.head.seq, 2);
});

test("non-approvers cannot read enrollments, approve, preview, revoke or recertify", async () => {
  const f = await accountFixture(false); await f.service.acceptPairing(f.candidate);
  assert.equal(await f.service.isApprover(f.account_id), false);
  for (const action of [
    () => f.service.pendingEnrollments(f.account_id), () => f.service.approve(f.account_id, "id", "123456", true),
    () => f.service.previewAffected(f.account_id, f.hostEd, "retire"), () => f.service.revoke(f.account_id, f.hostEd, "retire"),
    () => f.service.recertify(f.account_id, f.hostEd),
  ]) await assert.rejects(action(), errorCode("not_approver"));
  assert.equal(f.calls.length, 1);
});

test("approval computes SAS locally, refuses mismatch before POST, and posts a signed certificate then syncs", async () => {
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate); const enrollment = await f.pending();
  assert.equal(await f.service.isApprover(f.account_id), true);
  const pending = (await f.service.pendingEnrollments(f.account_id))[0]!;
  assert.equal(pending.enrollment_id, await enrollmentID(enrollment));
  await assert.rejects(f.service.approve(f.account_id, pending.enrollment_id, pending.sas === "000000" ? "111111" : "000000", true), errorCode("sas_mismatch"));
  assert.equal(f.posts.length, 0);
  await f.service.approve(f.account_id, pending.enrollment_id, pending.sas, false);
  const signed = f.posts[0]!;
  assert.equal(signed.record.type, "cert");
  if (signed.record.type === "cert") {
    assert.equal(signed.record.approver, false); assert.equal(signed.record.subject_id, enrollment.host_id);
    assert.equal(signed.record.issuer, "cert:" + await recordID(f.candidate.device_cert.record));
  }
  assert.equal((await f.service.status(f.account_id)).head.seq, 3);
});

test("revoke defaults to last appended seq, previews affected hosts, and recertifies with a signed record", async () => {
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
  // A root certificate keeps this device authorized after its first issuer is compromised.
  const device = f.candidate.device_cert.record;
  assert.equal(device.type, "cert");
  await f.roster.append(await sign(f.rootSeed, { ...device, issuer: "root:" + f.root }));
  const enrollment = await f.pending();
  await f.roster.append(await sign(f.hostSeed, { v: 1, type: "cert", account_id: f.account_id, kind: "host", subject_id: enrollment.host_id,
    label: enrollment.host_label, x25519_pub: enrollment.x25519_pub, ed25519_pub: enrollment.ed25519_pub, approver: false, token_hash: enrollment.token_hash,
    issuer: "cert:" + await recordID(f.hostCert) }));
  await f.service.sync();
  const affected = await f.service.previewAffected(f.account_id, f.hostEd, "compromised", 1);
  assert.ok(affected.some(s => s.ed25519_pub === enrollment.ed25519_pub));
  await f.service.revoke(f.account_id, f.hostEd, "compromised", 1);
  const revoke = f.posts.at(-1)!.record;
  assert.equal(revoke.type, "revoke");
  if (revoke.type === "revoke") { assert.equal(revoke.since_log_seq, 1); assert.equal(revoke.since_hash, f.roster.hashAt(1)); }
  assert.equal((await f.service.status(f.account_id)).subjects.find(s => s.ed25519_pub === enrollment.ed25519_pub)!.active, false);
  await f.service.recertify(f.account_id, enrollment.ed25519_pub);
  assert.equal(f.posts.at(-1)!.record.type, "cert");
  assert.equal((await f.service.status(f.account_id)).subjects.find(s => s.ed25519_pub === enrollment.ed25519_pub)!.active, true);
  await assert.rejects(f.service.recertify(f.account_id, f.hostEd), errorCode("revoked_subject"));
});

test("relay error codes remain typed and never echo relay diagnostics", async () => {
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
  f.setPostError("issuer_invalid");
  await assert.rejects(f.service.revoke(f.account_id, f.hostEd, "retire"), errorCode("issuer_invalid"));
  assert.equal((await f.service.status(f.account_id)).head.seq, 2);
});

test("compromised revocation defaults to the subject's last append; unchanged roster syncs write no account row", async () => {
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
  let writes = 0;
  const put = f.accounts.putAccount.bind(f.accounts);
  f.accounts.putAccount = async account => { writes++; await put(account); };
  await f.service.sync(); await f.service.sync();
  assert.equal(writes, 0);
  const device = f.candidate.device_cert.record;
  await f.roster.append(await sign(f.rootSeed, { ...device, issuer: "root:" + f.root }));
  await f.service.sync(); assert.equal(writes, 1);
  const last = f.roster.lastAppendedSeq(f.hostEd);
  const affected = await f.service.previewAffected(f.account_id, f.hostEd, "compromised");
  assert.deepEqual(affected.map(s => s.ed25519_pub), [f.hostEd]);
  await f.service.revoke(f.account_id, f.hostEd, "compromised");
  const record = f.posts[0]!.record;
  assert.equal(record.type, "revoke");
  if (record.type === "revoke") assert.equal(record.since_log_seq, last);
});

test("unopenable account grant leaves every legacy field untouched", async () => {
  const f = await accountFixture(); await f.service.acceptPairing(f.candidate);
  const existing: HostRecord = { host_id: "host-one", host_name: "Custom", relay_url: "https://old.example",
    is_local: false, status: "paired", last_seq: 42, slot_id: "legacy", slot_token: "secret", updated_at: "old" };
  await f.hosts.putHost(existing);
  const grant = await f.grant(); grant.sealed = b64(new Uint8Array(64)); f.setGrants([grant]);
  await assert.rejects(f.service.sync(f.account_id));
  assert.deepEqual(await f.hosts.getHost(existing.host_id), existing);
  assert.equal(f.changed.length, 0);
  assert.ok(!await f.accounts.getGrant(f.account_id, existing.host_id));
});
