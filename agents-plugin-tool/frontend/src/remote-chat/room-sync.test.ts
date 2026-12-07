import { createChat } from "./ui-chat.ts";
import { documentFixture, find, visible } from "./ui-fixture.test.ts";
import { translator } from "./ui-strings.ts";
import type { FixtureNode } from "./ui-fixture.test.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { RemoteChatBroker } from "./broker.ts";
import { entry, MockAdapter } from "./broker-fixture.test.ts";
import { manifest, members, setup, syncEvent, ts } from "./room-fixture.test.ts";
import { IndexedDBStore } from "./storage.ts";
import type { RoomControlEnvelope, RoomManifestUpsertEnvelope } from "./types.ts";

test("eligible new groups author exact daemon manifests and human messages retain one stable event ID", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members, "Team");
  assert.equal(room.fanout_mode, "daemon");
  assert.equal(room.manifest_rev, 1);
  assert.equal(room.updated_by_device, "device-one");
  assert.equal(room.hop_budget, 12);
  for (const adapter of f.adapters) {
    const upsert = adapter.sent[0] as RoomManifestUpsertEnvelope;
    assert.deepEqual(Object.keys(upsert).sort(), ["v", "type", "manifest", "ts"].sort());
    assert.deepEqual(upsert.manifest, manifest({ conv_id: room.conv_id, title: "Team" }));
  }
  const sent = await f.broker.sendHumanMessage(room.conv_id, "hello");
  assert.deepEqual(f.adapters.map(a => a.messages()[0]!.event_id), [sent.event_id, sent.event_id]);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: sent.event_id, role: "human",
    session_reply_id: "", hop: 0 }));
  assert.equal((await f.broker.getTimeline(room.conv_id)).length, 1);
});

test("daemon carbon copies and stray legacy replies never queue waves, flush prompts or deliveries", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  await f.broker.setAutoFlush(room.conv_id, true);
  await f.adapters[0]!.emit({ ...syncEvent({ conv_id: room.conv_id }), fromFlush: true });
  await f.adapters[0]!.emit({ v: 1, type: "reply", event_id: "stray", conv_id: room.conv_id,
    session_reply_id: "alpha", handle: "stray-handle", text: "stray", ts, fromFlush: true });
  await f.adapters[0]!.emit({ v: 1, type: "reply", event_id: "stray-live", conv_id: room.conv_id,
    session_reply_id: "alpha", handle: "stray-handle", text: "stray live", ts });
  await f.adapters[0]!.emit({ type: "flush_complete", headSeq: 3 });
  await f.broker.flushPendingGroupReplies(room.conv_id);
  await f.broker.retryForwarding();
  await f.clock.advance(30000, f.broker);
  assert.equal((await f.broker.getTimeline(room.conv_id)).length, 3);
  assert.equal(f.adapters.flatMap(a => a.messages()).length, 0);
  assert.deepEqual(await f.store.listForwardDeliveries(), []);
  assert.deepEqual(f.broker.getConversation(room.conv_id)!.pending_flush_event_ids, []);
  assert.deepEqual(f.broker.getConversation(room.conv_id)!.forward_pending_event_ids, []);
  assert.equal(f.clock.jobs.size, 0);
});

test("unsupported member hosts retain legacy forwarding and report eligibility precisely", async t => {
  const f = await setup(false); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  assert.equal(room.fanout_mode, undefined);
  assert.deepEqual(f.broker.getRoomFanoutEligibility(room.conv_id), {
    eligible: false, reason: "host_unsupported", hosts: ["host_two"],
  });
  await assert.rejects(f.broker.setRoomFanoutMode(room.conv_id, "daemon"), /ineligible/);
  await f.adapters[0]!.emit({ v: 1, type: "reply", event_id: "legacy", conv_id: room.conv_id,
    session_reply_id: "alpha", handle: "legacy-handle", text: "forward me", ts });
  await f.clock.advance(1500, f.broker);
  assert.equal(f.adapters[1]!.messages().length, 1);
  const dm = await f.broker.createConversation([members[0]!]);
  assert.deepEqual(f.broker.getRoomFanoutEligibility(dm.conv_id), { eligible: false, reason: "dm" });
});

test("host-scoped slots and local drawer hosts are never eligible and never receive room authorship", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const local = new MockAdapter("host_local", true);
  await f.store.putHost({ host_id: local.hostId, host_name: "Local", relay_url: "", status: "local", is_local: true,
    account_id: "account-one", slot_id: "device-one", last_seq: 0, updated_at: ts });
  await f.broker.addAdapter(local);
  await local.emit({ v: 1, type: "directory_snapshot", entries: [entry("local")], daemon_room_fanout: true, ts });
  const room = await f.broker.createConversation([members[0]!, { host_id: local.hostId, session_reply_id: "local" }]);
  assert.deepEqual(f.broker.getRoomFanoutEligibility(room.conv_id), { eligible: false, reason: "not_account_host", hosts: [local.hostId] });
  assert.deepEqual(local.sent, []);
  const host = (await f.store.getHost("host_two"))!;
  delete host.account_id;
  await f.store.putHost(host); await f.broker.reloadFromStore();
  const guest = await f.broker.createConversation(members);
  assert.equal(f.broker.getRoomFanoutEligibility(guest.conv_id).reason, "not_account_host");
});

test("runtime capability loss and older owner silence never downgrade daemon rooms; adding unsupported host authors fallback", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  await f.adapters[1]!.emit({ v: 1, type: "directory_delta", upsert: [], remove: [], ts });
  assert.equal(f.broker.getRoomFanoutEligibility(room.conv_id).eligible, true);
  await f.adapters[1]!.emit({ v: 1, type: "directory_snapshot", entries: [entry("beta")], ts });
  assert.equal(f.broker.getConversation(room.conv_id)!.fanout_mode, "daemon");
  assert.deepEqual(f.changes.filter(c => c.type === "room_capability"), [
    { type: "room_capability", hostId: "host_two", daemon_room_fanout: false },
  ]);
  await f.broker.renameConversation(room.conv_id, "Still daemon");
  assert.equal(f.broker.getConversation(room.conv_id)!.fanout_mode, "daemon");
  const third = new MockAdapter("host_old", false);
  await f.store.putHost({ ...(await f.store.getHost("host_one"))!, host_id: third.hostId });
  await f.broker.addAdapter(third);
  await third.emit({ v: 1, type: "directory_snapshot", entries: [entry("gamma")], ts });
  const updated = await f.broker.addMembersToConversation(room.conv_id, [{ host_id: third.hostId, session_reply_id: "gamma" }]);
  assert.equal(updated.fanout_mode, "pwa");
  assert.equal(updated.manifest_rev, 3);
  assert.equal((third.sent[0] as RoomManifestUpsertEnvelope).manifest.fanout_mode, "pwa");
});

test("mode changes, rename, removals and unlimited hops author revisions; removed hosts receive the new manifest", async t => {
  const f = await setup(false); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  await f.adapters[1]!.emit({ v: 1, type: "directory_delta", upsert: [], remove: [], daemon_room_fanout: true, ts });
  await f.broker.setRoomFanoutMode(room.conv_id, "daemon");
  await f.broker.renameConversation(room.conv_id, "Renamed");
  await f.broker.setUnlimitedHops(room.conv_id, true);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_budget, 0);
  await f.broker.setUnlimitedHops(room.conv_id, false);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_budget, 12);
  const removed = await f.broker.removeMemberFromConversation(room.conv_id, members[1]!);
  assert.equal(removed.manifest_rev, 5);
  const last = f.adapters[1]!.sent.at(-1) as RoomManifestUpsertEnvelope;
  assert.deepEqual(last.manifest.members.map(m => m.host_id), ["host_one"]);
  await f.broker.setRoomFanoutMode(room.conv_id, "pwa");
  assert.equal(f.broker.getConversation(room.conv_id)!.fanout_mode, "pwa");
});

test("Stop/Resume embed authored paused manifests and Continue sends reset_hops without a manifest", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  await f.broker.setForwardingStopped(room.conv_id, true);
  await f.broker.setForwardingStopped(room.conv_id, false);
  await f.broker.continueHops(room.conv_id);
  for (const adapter of f.adapters) {
    const controls = adapter.sent.filter(e => e.type === "room_control");
    assert.deepEqual(controls.map(c => c.action), ["pause", "resume", "reset_hops"]);
    assert.equal(controls[0]!.manifest!.paused, true);
    assert.equal(controls[1]!.manifest!.paused, false);
    assert.equal(controls[0]!.manifest!.manifest_rev, 2);
    assert.equal(controls[1]!.manifest!.manifest_rev, 3);
    assert.equal("manifest" in controls[2]!, false);
    assert.equal(new Set(controls.map(c => c.control_id)).size, 3);
  }
});

test("offline catch-up creates unknown rooms before display-only events and retains stop attribution in timestamp order", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "manifest-one", manifest: manifest(), ts, fromFlush: true });
  await f.adapters[0]!.emit(syncEvent({ origin_event_id: "later", ts: "2026-01-02T00:00:00Z",
    forwarding_stopped: true, stop_reason: "hop_limit" }));
  await f.adapters[0]!.emit(syncEvent({ origin_event_id: "earlier", forwarding_stopped: true, stop_reason: "paused",
    skipped_hosts: ["Host Two"] }));
  await f.adapters[0]!.emit(syncEvent({ origin_event_id: "earlier" }));
  const timeline = await f.broker.getTimeline("remote-room");
  assert.deepEqual(timeline.map(m => m.event_id), ["earlier", "later"]);
  assert.equal(timeline[0]!.display_only, true);
  assert.equal(timeline[0]!.sender_label, "Alpha");
  assert.equal(timeline[0]!.host_id, "host_one");
  assert.equal(timeline[0]!.stop_reason, "paused");
  assert.deepEqual(timeline[0]!.skipped_hosts, ["Host Two"]);
  assert.equal(timeline[1]!.stop_reason, "hop_limit");
  assert.equal(await f.store.hasSeen("earlier"), true);
  await f.adapters[0]!.emit({ type: "flush_complete", headSeq: 3 });
  f.broker.close();
  const reopened = new RemoteChatBroker({ store: f.store, clock: f.clock });
  t.after(() => reopened.close()); await reopened.ready;
  await reopened.retryForwarding();
  assert.equal(f.clock.jobs.size, 0);
  assert.deepEqual(await f.store.listForwardDeliveries(), []);
});

test("event-first replay creates a rev0 placeholder and later manifest fills it without losing the message", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  await f.adapters[0]!.emit(syncEvent({ origin_event_id: "early", text: "arrived first" }));
  const placeholder = f.broker.getConversation("remote-room")!;
  assert.equal(placeholder.fanout_mode, "daemon");
  assert.equal(placeholder.manifest_rev, 0);
  assert.equal(placeholder.room_title, "");
  assert.equal(placeholder.updated_by_device, "");
  assert.deepEqual(placeholder.members, [{ host_id: "host_one", session_reply_id: "alpha" }]);
  assert.deepEqual((await f.broker.getTimeline("remote-room")).map(m => m.text), ["arrived first"]);

  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "manifest-late", manifest: manifest(), ts });
  const filled = f.broker.getConversation("remote-room")!;
  assert.equal(filled.manifest_rev, 1);
  assert.equal(filled.room_title, "Remote room");
  assert.equal(filled.updated_by_device, "device-one");
  assert.deepEqual((await f.broker.getTimeline("remote-room")).map(m => m.event_id), ["early"]);
});

test("concurrent manifest revisions converge in either order using a lexical device tie-break", async t => {
  const a = manifest({ manifest_rev: 8, updated_by_device: "device-a", title: "A" });
  const z = manifest({ manifest_rev: 8, updated_by_device: "device-z", title: "Z", paused: true });
  const outcomes = [];
  for (const order of [[a, z], [z, a]]) {
    const f = await setup(); t.after(() => f.broker.close());
    for (const [i, m] of order.entries()) await f.adapters[0]!.emit({
      v: 1, type: "room_sync_manifest", event_id: "revision-" + i, manifest: m, ts,
    });
    outcomes.push(f.broker.getConversation(a.conv_id));
    const next = await f.broker.renameConversation(a.conv_id, "Next");
    assert.equal(next.manifest_rev, 9);
    assert.equal(next.updated_by_device, "device-one");
  }
  assert.deepEqual(outcomes[0], outcomes[1]);
  assert.equal(outcomes[0]!.room_title, "Z");
});

test("multi-device human echoes dedupe by stable origin against both local sends and other host echoes", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  const human = syncEvent({ conv_id: room.conv_id, role: "human", origin_event_id: "other-device",
    session_reply_id: "", hop: 0, sender_label: "Human", text: "from another device" });
  await f.adapters[0]!.emit(human);
  await f.adapters[1]!.emit({ ...human, event_id: "second-host-wire" });
  const timeline = await f.broker.getTimeline(room.conv_id);
  assert.equal(timeline.length, 1);
  assert.equal(timeline[0]!.role, "human");
  assert.equal(timeline[0]!.display_only, true);
  assert.equal(f.adapters.flatMap(a => a.messages()).length, 0);
});

test("gap_detected inserts one system marker per affected daemon room, repeated gaps do not stack", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  const dm = await f.broker.createConversation([members[0]!]);
  await f.adapters[0]!.emit({ type: "gap_detected", earliestSeq: 20 });
  await f.adapters[0]!.emit({ type: "gap_detected", earliestSeq: 21 });
  const timeline = await f.broker.getTimeline(room.conv_id);
  assert.equal(timeline.length, 1);
  assert.equal(timeline[0]!.marker, "gap");
  assert.equal(timeline[0]!.role, "system");
  assert.equal(timeline[0]!.display_only, true);
  assert.deepEqual(await f.broker.getTimeline(dm.conv_id), []);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, ts: "2026-01-02T00:00:00Z" }));
  await f.adapters[0]!.emit({ type: "gap_detected", earliestSeq: 30 });
  assert.equal((await f.broker.getTimeline(room.conv_id)).filter(m => m.marker === "gap").length, 2);
});

test("I7: cross-account groups stay PWA on create and fall back on member add without leaking manifests across accounts", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const other = new MockAdapter("host_acct2", false);
  await f.store.putHost({ ...(await f.store.getHost("host_one"))!, host_id: other.hostId, account_id: "account-two" });
  await f.broker.addAdapter(other);
  await other.emit({ v: 1, type: "directory_snapshot", entries: [entry("gamma", { binding_mode: "remote_bound" })], daemon_room_fanout: true, ts });
  const mixed = await f.broker.createConversation([members[0]!, { host_id: other.hostId, session_reply_id: "gamma" }], "Mixed");
  assert.equal(mixed.fanout_mode, undefined);
  assert.deepEqual(f.broker.getRoomFanoutEligibility(mixed.conv_id), {
    eligible: false, reason: "not_account_host", hosts: ["host_acct2", "host_one"],
  });
  await assert.rejects(f.broker.setRoomFanoutMode(mixed.conv_id, "daemon"), /ineligible/);
  assert.equal(f.adapters[0]!.sent.length, 0);
  assert.equal(other.sent.length, 0);
  await f.adapters[0]!.emit({ v: 1, type: "reply", event_id: "cross-reply", conv_id: mixed.conv_id,
    session_reply_id: "alpha", handle: "h", text: "still relayed by pwa", ts });
  await f.clock.advance(1500, f.broker);
  assert.equal(other.messages().length, 1);

  const daemon = await f.broker.createConversation(members, "Account One");
  assert.equal(daemon.fanout_mode, "daemon");
  const fallback = await f.broker.addMembersToConversation(daemon.conv_id, [{ host_id: other.hostId, session_reply_id: "gamma" }]);
  assert.equal(fallback.fanout_mode, "pwa");
  assert.equal(fallback.manifest_rev, 2);
  assert.equal((f.adapters[0]!.sent.at(-1) as RoomManifestUpsertEnvelope).manifest.fanout_mode, "pwa");
  assert.equal((f.adapters[1]!.sent.at(-1) as RoomManifestUpsertEnvelope).manifest.fanout_mode, "pwa");
  assert.equal(other.sent.filter(e => e.type === "room_manifest_upsert" || e.type === "room_control").length, 0);
});

test("I6: daemon hop_limit exposes hop_paused without enabling PWA forwarding and reset_hops clears it", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "hop-13", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:01:00.000Z" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  assert.equal(f.broker.getConversation(room.conv_id)!.fanout_mode, "daemon");
  assert.deepEqual(await f.store.listForwardDeliveries(), []);
  assert.equal(f.clock.jobs.size, 0);

  // Older out-of-order replay does not clear hop_paused; newer manifest rename preserves it.
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "older-ok", hop: 2,
    forwarding_stopped: false, stop_reason: "", ts: "2026-01-01T00:00:30.000Z" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "rename-rev2",
    manifest: manifest({ conv_id: room.conv_id, manifest_rev: 2, title: "Renamed" }), ts: "2026-01-01T00:01:30.000Z" });
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);

  await f.broker.continueHops(room.conv_id);
  const after = f.broker.getConversation(room.conv_id)!;
  assert.equal(after.hop_paused, false);
  assert.equal(after.fanout_mode, "daemon");
  for (const adapter of f.adapters) {
    const reset = adapter.sent.at(-1) as RoomControlEnvelope;
    assert.equal(reset.type, "room_control");
    assert.equal(reset.action, "reset_hops");
    assert.equal("manifest" in reset, false);
  }
  await f.clock.advance(30000, f.broker);
  assert.equal(f.adapters.flatMap(a => a.messages()).length, 0);
  assert.deepEqual(await f.store.listForwardDeliveries(), []);

  // Event-first hop_limit survives finite manifest and clears on unlimited or human echo.
  await f.adapters[0]!.emit(syncEvent({ conv_id: "early-hop", origin_event_id: "e-hop", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:02:00.000Z" }));
  assert.equal(f.broker.getConversation("early-hop")!.hop_paused, true);
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "early-m1",
    manifest: manifest({ conv_id: "early-hop", manifest_rev: 1, hop_budget: 12 }), ts: "2026-01-01T00:02:01.000Z" });
  assert.equal(f.broker.getConversation("early-hop")!.hop_paused, true);
  await f.adapters[0]!.emit(syncEvent({ conv_id: "early-hop", origin_event_id: "e-human", role: "human",
    session_reply_id: "", hop: 0, forwarding_stopped: false, stop_reason: "", ts: "2026-01-01T00:02:02.000Z" }));
  assert.equal(f.broker.getConversation("early-hop")!.hop_paused, false);

  // Local Resume and synced remote Resume (paused: true -> false) both clear hop_paused without enabling PWA forwarding.
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "hop-14", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:03:00.000Z" }));
  await f.broker.setForwardingStopped(room.conv_id, true);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  await f.broker.setForwardingStopped(room.conv_id, false);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  assert.equal(f.broker.getConversation(room.conv_id)!.fanout_mode, "daemon");

  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "hop-15", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:04:00.000Z" }));
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "pause-rev5",
    manifest: manifest({ conv_id: room.conv_id, manifest_rev: 5, paused: true }), ts: "2026-01-01T00:04:01.000Z" });
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "resume-rev6",
    manifest: manifest({ conv_id: room.conv_id, manifest_rev: 6, paused: false }), ts: "2026-01-01T00:04:02.000Z" });
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  assert.deepEqual(await f.store.listForwardDeliveries(), []);
});

test("I5: offline controls and manifests persist before publish, keep distinct stable IDs, survive restart, and flush per-host atomically", async t => {
  const idb = indexedDBFixture().factory;
  const storeA = new IndexedDBStore("pending-room-sync", idb);
  const storeB = new IndexedDBStore("pending-room-sync", idb);
  t.after(() => { storeA.close(); storeB.close(); });
  const f = await setup(true, storeA); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members, "Team");
  f.adapters[0]!.fail = true; f.adapters[1]!.fail = true;
  let pendingAtPublish: number | undefined;
  const stopSub = f.broker.subscribe(change => {
    if (change.type === "conversation" && change.conversation.forwarding_stopped && pendingAtPublish === undefined) {
      pendingAtPublish = change.conversation.pending_room_sync?.length;
    }
  });
  await f.broker.setForwardingStopped(room.conv_id, true);
  stopSub();
  assert.equal(pendingAtPublish, 1, "pending control must commit before UI publication");
  await f.broker.setForwardingStopped(room.conv_id, false);
  await f.broker.continueHops(room.conv_id);
  const queued = (await storeA.getConversation(room.conv_id))!.pending_room_sync!;
  assert.deepEqual(queued.map(q => q.envelope.type === "room_control" ? q.envelope.action : q.envelope.type), ["pause", "resume", "reset_hops"]);
  const controlIds = queued.map(q => (q.envelope as RoomControlEnvelope).control_id);
  assert.equal(new Set(controlIds).size, 3, "distinct controls never reuse a control_id");

  // Reopen two tabs over the same IndexedDB store and clear host_one / host_two independently.
  f.broker.close();
  const tabA = new RemoteChatBroker({ store: storeA, clock: f.clock });
  const tabB = new RemoteChatBroker({ store: storeB, clock: f.clock });
  t.after(() => { tabA.close(); tabB.close(); });
  const a1 = new MockAdapter("host_one", false), a2 = new MockAdapter("host_two", false);
  const b1 = new MockAdapter("host_one", false), b2 = new MockAdapter("host_two", false);
  a2.fail = true; b1.fail = true;
  await tabA.addAdapter(a1); await tabA.addAdapter(a2);
  await tabB.addAdapter(b1); await tabB.addAdapter(b2);
  await Promise.all([
    a1.emit({ type: "state", state: "connected" }),
    b2.emit({ type: "state", state: "connected" }),
  ]);
  await tabA.idle(); await tabB.idle();
  assert.equal((await storeA.getConversation(room.conv_id))!.pending_room_sync, undefined);
  for (const adapter of [a1, b2]) {
    const controls = adapter.sent.filter(e => e.type === "room_control") as RoomControlEnvelope[];
    assert.deepEqual(controls.map(c => c.action), ["pause", "resume", "reset_hops"]);
    assert.deepEqual(controls.map(c => c.control_id), controlIds);
    assert.equal(controls[0]!.manifest!.manifest_rev, 2);
    assert.equal(controls[1]!.manifest!.manifest_rev, 3);
  }
});

test("I5: mid-flush reconnect cannot send a later queued control before an earlier blocked host entry", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members, "Order");
  // Disconnect host_one and fail host_two while queuing pause then resume.
  const h1 = f.adapters[0]! as MockAdapter & { connectionState?: "disconnected" | "connected" };
  const h2 = f.adapters[1]!;
  h1.connectionState = "disconnected";
  h2.fail = true;
  await f.broker.setForwardingStopped(room.conv_id, true);
  await f.broker.setForwardingStopped(room.conv_id, false);
  h1.sent.length = 0; h2.sent.length = 0;
  // During flush of entry 0 (pause), host_one is skipped as disconnected, then host_two.send flips host_one connected mid-flush!
  h2.fail = false;
  const origSend = h2.send.bind(h2);
  h2.send = async envelope => {
    h1.connectionState = "connected";
    return origSend(envelope);
  };
  await f.broker.retryForwarding();
  // Entry 1 (resume) MUST NOT overtake entry 0 (pause) on host_one mid-flush.
  assert.deepEqual(h1.sent, []);
  // Next flush delivers pause then resume in strict FIFO order.
  await f.broker.retryForwarding();
  assert.deepEqual((h1.sent as RoomControlEnvelope[]).map(c => c.action), ["pause", "resume"]);
  assert.equal((await f.store.getConversation(room.conv_id))!.pending_room_sync, undefined);
});

test("I5/I7: pending queue entries bound to Account A are dropped atomically after host rebinds to Account B or changes slot", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members, "Account Bound");
  f.adapters[0]!.fail = true;
  f.adapters[1]!.fail = true;
  await f.broker.setForwardingStopped(room.conv_id, true);
  const queued = (await f.store.getConversation(room.conv_id))!.pending_room_sync!;
  assert.equal(queued.length, 1);
  assert.equal(queued[0]!.account_id, "account-one");
  assert.equal(queued[0]!.slot_id, "device-one");
  f.adapters[0]!.sent.length = 0;
  f.adapters[1]!.sent.length = 0;

  // Rebind host_one to Account B (same slot_id!) and host_two to a different slot_id while offline.
  await f.store.putHost({ ...(await f.store.getHost("host_one"))!, account_id: "account-two" });
  await f.store.putHost({ ...(await f.store.getHost("host_two"))!, slot_id: "device-two" });
  f.adapters[0]!.fail = false;
  f.adapters[1]!.fail = false;
  await f.adapters[0]!.emit({ type: "state", state: "connected" });
  await f.adapters[1]!.emit({ type: "state", state: "connected" });
  await f.broker.idle();
  assert.deepEqual(f.adapters[0]!.sent, [], "Account A queue entry must never send to host rebound to Account B");
  assert.deepEqual(f.adapters[1]!.sent, [], "slot-bound queue entry must never send after slot change");
  assert.equal((await f.store.getConversation(room.conv_id))!.pending_room_sync, undefined);
});

test("I6: daemon hop_limit ordering ignores browser clock skew and offline local rename or mute", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members, "Clock Test");
  // Browser clock is 10 minutes AHEAD of daemon; local rename and mute update room.updated_at.
  f.clock.time = Date.parse("2026-01-01T00:10:00.000Z");
  await f.broker.renameConversation(room.conv_id, "Renamed Ahead");
  await f.broker.setMuted(room.conv_id, true);
  assert.equal(f.broker.getConversation(room.conv_id)!.updated_at, "2026-01-01T00:10:00.000Z");

  // Daemon hop_limit arrives with daemon timestamp 9 minutes behind browser clock -> MUST still set hop_paused!
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "skew-hop-1", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:01:00.000Z" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_event_ts, "2026-01-01T00:01:00.000Z");

  // Browser clock is 10 minutes BEHIND daemon; local Continue clears hop_paused while keeping daemon timestamp fence.
  f.clock.time = Date.parse("2025-12-31T23:50:00.000Z");
  await f.broker.continueHops(room.conv_id);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  // Delayed older daemon hop_limit must NOT re-open banner; newer daemon hop_limit MUST re-open banner.
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "skew-hop-old", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:00:50.000Z" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "skew-hop-2", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:02:00.000Z" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);

  // Local human message while browser clock is behind also clears hop_paused and respects daemon timestamp fence.
  f.clock.time = Date.parse("2025-12-31T23:51:00.000Z");
  await f.broker.setMuted(room.conv_id, false);
  await f.broker.sendHumanMessage(room.conv_id, "keep going");
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "skew-hop-stale", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:01:30.000Z" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "skew-hop-3", hop: 13,
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:03:00.000Z" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
});

test("causal hop stops survive cross-host skew and backward clocks; Continue rejects pre-reset backlog", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  const emit = async (host: number, id: string, token: string, time: string, stopped: boolean) => {
    await f.adapters[host]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: id,
      event_id: id + ":hop-reset:" + btoa(token).replace(/=/g, ""),
      origin_host_id: host ? "host_two" : "host_one", ts: time,
      forwarding_stopped: stopped, stop_reason: stopped ? "hop_limit" : "" }));
  };
  await emit(0, "ahead", "", "2026-01-01T00:05:00.000Z", false);
  await emit(1, "behind-stop", "", "2026-01-01T00:00:00.000Z", true);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  const doc = documentFixture();
  const chat = createChat(doc.doc, f.broker, translator({ locale: "en" }), { back() {}, add() {}, run(task) { void task(); } });
  chat.update({ ...f.broker.getConversation(room.conv_id)!, section: "active", read_only: false }, [], { contacts: [], hosts: [] });
  assert.ok(visible(find(chat.element as unknown as FixtureNode, ".rc-loop-banner")));

  await f.broker.continueHops(room.conv_id);
  const reset = f.adapters[0]!.sent.findLast(e => e.type === "room_control") as RoomControlEnvelope;
  await emit(1, "stale-future-stop", "", "2026-01-01T01:00:00.000Z", true);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  await emit(1, "backward-stop", reset.control_id, "2025-12-31T23:59:00.000Z", true);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  await emit(0, "late-running", reset.control_id, "2026-01-01T00:06:00.000Z", false);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
});

test("legacy hop events compare time only within their origin", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "legacy-a", origin_host_id: "host_one",
    ts: "2026-01-01T00:05:00.000Z" }));
  await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "legacy-b", origin_host_id: "host_two",
    forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:00:00.000Z" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
});

test("another client's reset notification fences backlog even with the same manifest revision", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  const token = (id: string) => ":hop-reset:" + btoa(id).replace(/=/g, "");
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "remote-stop", event_id: "stop" + token(""),
    forwarding_stopped: true, stop_reason: "hop_limit" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  await f.adapters[1]!.emit({ v: 1, type: "room_sync_manifest", event_id: "reset" + token("other-reset"),
    manifest: manifest({ conv_id: room.conv_id }), ts });
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "late-stop", event_id: "late" + token(""),
    forwarding_stopped: true, stop_reason: "hop_limit" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "new-stop", event_id: "new" + token("other-reset"),
    forwarding_stopped: true, stop_reason: "hop_limit" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
});

test("unseen delayed reset manifest and human event cannot roll back an ordered generation", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  const suffix = (seq: number, id: string) => ":hop-reset:" + btoa(JSON.stringify([seq, id])).replace(/=/g, "");
  const notify = (seq: number, id: string) => f.adapters[1]!.emit({ v: 1, type: "room_sync_manifest",
    event_id: "notify-" + id + suffix(seq, id), manifest: manifest({ conv_id: room.conv_id }), ts });
  const stop = (id: string) => f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: id,
    event_id: id + suffix(2, "R2"), forwarding_stopped: true, stop_reason: "hop_limit" }));
  await notify(2, "R2");
  await stop("R2-stop");
  await notify(1, "R1");
  await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "R1-human",
    event_id: "human" + suffix(1, "R1"), origin_host_id: "host_two", role: "human", session_reply_id: "", hop: 0 }));
  assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_id, "R2");
  assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_seq, 2);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  await stop("R2-stop-again");
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  // Equal-generation concurrent resets use the same deterministic token ordering.
  await notify(2, "R1");
  assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_id, "R2");
});

test("lagging legacy running events never clear a modern hop-limit latch", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  const suffix = ":hop-reset:" + btoa(JSON.stringify([1, "R"])).replace(/=/g, "");
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "reset" + suffix,
    manifest: manifest({ conv_id: room.conv_id }), ts });
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "modern-stop",
    event_id: "stop" + suffix, forwarding_stopped: true, stop_reason: "hop_limit", ts: "2026-01-01T00:05:00.000Z" }));
  for (const [id, time] of [["legacy-first", "2026-01-01T00:00:00.000Z"], ["legacy-newer", "2026-01-01T00:01:00.000Z"]]) {
    await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: id,
      origin_host_id: "host_two", ts: time }));
    assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  }
  await f.broker.continueHops(room.conv_id);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
});

test("same reset identity accepts another host's stop despite a lagging legacy-derived sequence", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  const suffix = (seq: number) => ":hop-reset:" + btoa(JSON.stringify([seq, "shared-human-reset"])).replace(/=/g, "");
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "reset" + suffix(4),
    manifest: manifest({ conv_id: room.conv_id }), ts });
  await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "lagging-stop",
    event_id: "stop" + suffix(3), origin_host_id: "host_two", forwarding_stopped: true, stop_reason: "hop_limit" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_seq, 4);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
});
