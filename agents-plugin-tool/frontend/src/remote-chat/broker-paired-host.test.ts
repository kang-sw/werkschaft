import assert from "node:assert/strict";
import test from "node:test";
import { entry, MockAdapter, fixture } from "./broker-fixture.test.ts";

test("paired host registration persists, attaches, connects and reload exposes additive imported data", async (t) => {
  const f = await fixture(); t.after(() => f.broker.close());
  const host = { ...f.broker.listHosts()[1]!, host_id: "new-host" };
  const adapter = new MockAdapter(host.host_id, false); let connects = 0; adapter.connect = () => { connects++; };
  assert.deepEqual(await f.broker.registerPairedHost(host, adapter), { keptLocal: false });
  assert.equal(connects, 1); assert.equal(f.broker.getAdapter(host.host_id), adapter);
  assert.deepEqual(await f.store.getHost(host.host_id), host);
  const imported = { ...f.room, conv_id: "imported" }; await f.store.putConversation(imported);
  await f.store.putContact({ ...entry("new-session"), host_id: host.host_id });
  assert.equal(f.broker.getConversation("imported"), undefined);
  await f.broker.reloadFromStore();
  assert.deepEqual(f.broker.getConversation("imported"), imported);
  assert.ok(f.broker.listContacts().some((c) => c.session_reply_id === "new-session"));
  assert.equal(f.changes.at(-1)?.type, "reload");
  await assert.rejects(f.broker.registerPairedHost(host, f.local), /Invalid paired host/);
});

test("pairing the local daemon itself keeps the local row and adapter, never connects the remote one, and still syncs", async (t) => {
  const f = await fixture(); t.after(() => f.broker.close());
  const localRow = await f.store.getHost("local");
  const synced: (string | undefined)[] = [];
  f.broker.accounts.sync = async (id?: string) => { synced.push(id); };
  const self = { ...f.broker.listHosts()[1]!, host_id: "local", host_name: "Self", account_id: "acct", is_local: false, status: "paired" as const };
  const discarded = new MockAdapter("local", false); let connects = 0; discarded.connect = () => { connects++; };
  assert.deepEqual(await f.broker.registerPairedHost(self, discarded), { keptLocal: true });
  assert.equal(connects, 0);
  assert.equal(f.broker.getAdapter("local"), f.local);
  assert.deepEqual(await f.store.getHost("local"), localRow);
  assert.equal(f.broker.listHosts().find((h) => h.host_id === "local")?.is_local, true);
  assert.deepEqual(synced, ["acct"]);
  // Without an account the kept-local path performs no sync at all.
  const { account_id: _account, ...hostOnly } = self;
  assert.deepEqual(await f.broker.registerPairedHost(hostOnly, discarded), { keptLocal: true });
  assert.deepEqual(synced, ["acct"]);
});
