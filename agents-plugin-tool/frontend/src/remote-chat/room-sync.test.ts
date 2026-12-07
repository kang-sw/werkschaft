import assert from "node:assert/strict";
import test from "node:test";
import { RemoteChatBroker } from "./broker.ts";
import { entry, MockAdapter } from "./broker-fixture.test.ts";
import { manifest, members, setup, syncEvent, ts } from "./room-fixture.test.ts";
import type { RoomManifestUpsertEnvelope } from "./types.ts";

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
