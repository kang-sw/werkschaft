import assert from "node:assert/strict";
import test from "node:test";
import { manifest, members, setup, syncEvent, ts } from "./room-fixture.test.ts";
import { createChat } from "./ui-chat.ts";
import { documentFixture, find, visible } from "./ui-fixture.test.ts";
import type { FixtureNode } from "./ui-fixture.test.ts";
import { translator } from "./ui-strings.ts";

// The chat panel renders a listed view; these tests hold a raw broker record.
const view = <T extends object>(room: T) => ({ ...room, section: "active" as const, read_only: false });
const suffix = (seq: number, token: string, prev?: string) =>
  ":hop-reset:" + btoa(JSON.stringify(prev === undefined ? [seq, token] : [seq, token, prev])).replace(/=/g, "");

test("ordinary fresh-room manifest does not retire its active empty reset token", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "fresh" + suffix(0, "", ""),
    manifest: manifest({ conv_id: room.conv_id }), ts });
  assert.ok(!f.broker.getConversation(room.conv_id)!.daemon_hop_retired_resets?.includes(""));
  await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "first-stop",
    event_id: "stop" + suffix(0, "", ""), forwarding_stopped: true, stop_reason: "hop_limit" }));
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, true);
  const doc = documentFixture();
  const chat = createChat(doc.doc, f.broker, translator({ locale: "en" }), { back() {}, add() {}, run(task) { void task(); } });
  chat.update(view(f.broker.getConversation(room.conv_id)!), [], { contacts: [], hosts: [] });
  assert.ok(visible(find(chat.element as unknown as FixtureNode, ".rc-loop-banner")));
});

test("lagging host's direct causal successor advances identity without decreasing sequence", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "X" + suffix(4, "X"),
    manifest: manifest({ conv_id: room.conv_id }), ts });
  await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "human-Y",
    event_id: "Y" + suffix(3, "Y", "X"), origin_host_id: "host_two", role: "human", session_reply_id: "", hop: 0 }));
  let current = f.broker.getConversation(room.conv_id)!;
  assert.equal(current.daemon_hop_reset_id, "Y");
  assert.equal(current.daemon_hop_reset_seq, 4);
  assert.ok(current.daemon_hop_retired_resets?.includes("X"));
  await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "Y-stop",
    event_id: "stop" + suffix(3, "Y", "X"), origin_host_id: "host_two", forwarding_stopped: true, stop_reason: "hop_limit" }));
  current = f.broker.getConversation(room.conv_id)!;
  assert.equal(current.hop_paused, true);
  assert.equal(current.daemon_hop_reset_seq, 4);
});

test("concurrent causal forks converge and unseen predecessors stay retired", async t => {
  for (const order of [[0, 1], [1, 0]]) {
    const f = await setup(); t.after(() => f.broker.close());
    const room = await f.broker.createConversation(members);
    const notify = async (seq: number, token: string, prev?: string) => {
      await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: token + suffix(seq, token, prev),
        manifest: manifest({ conv_id: room.conv_id }), ts });
    };
    await notify(4, "X");
    const forks = [[5, "Y1"], [3, "Y2"]] as const;
    for (const i of order) await notify(forks[i]![0], forks[i]![1], "X");
    assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_id, "Y2");
    assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_seq, 5);
    await notify(10, "X", "");
    assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_id, "Y2");
  }
});

test("re-upgraded legacy writer token supersedes the retained generation and accepts its stop", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  for (const [seq, token, prev] of [[7, "z", ""], [8, "a", "z"]] as const) {
    await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: token + suffix(seq, token, prev),
      manifest: manifest({ conv_id: room.conv_id }), ts });
  }
  await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "upgraded-stop",
    event_id: "stop" + suffix(8, "a", "z"), forwarding_stopped: true, stop_reason: "hop_limit" }));
  const current = f.broker.getConversation(room.conv_id)!;
  assert.equal(current.daemon_hop_reset_id, "a");
  assert.equal(current.daemon_hop_reset_seq, 8);
  assert.equal(current.hop_paused, true);
});

test("first display event seeds its unseen predecessor as retired", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const conv_id = "room:first-display";
  await f.adapters[0]!.emit(syncEvent({ conv_id, origin_event_id: "seed-Y",
    event_id: "seed" + suffix(3, "Y", "X") }));
  await f.adapters[1]!.emit(syncEvent({ conv_id, origin_event_id: "delayed-X",
    event_id: "old" + suffix(4, "X"), origin_host_id: "host_two", role: "human", session_reply_id: "", hop: 0 }));
  assert.equal(f.broker.getConversation(conv_id)!.daemon_hop_reset_id, "Y");
  assert.ok(f.broker.getConversation(conv_id)!.daemon_hop_retired_resets?.includes("X"));
});

test("sibling forks below the high-water mark converge in either delivery order", async t => {
  const outcomes = [];
  for (const order of [["Y1", "Y2"], ["Y2", "Y1"]]) {
    const f = await setup(); t.after(() => f.broker.close());
    const room = await f.broker.createConversation(members);
    const notify = (seq: number, token: string, prev?: string) =>
      f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: token + suffix(seq, token, prev),
        manifest: manifest({ conv_id: room.conv_id }), ts });
    await notify(4, "X");
    for (const token of order) await notify(3, token, "X");
    const stop = (token: string) => f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id,
      origin_event_id: "stop-" + token, event_id: "stop" + suffix(3, token, "X"),
      forwarding_stopped: true, stop_reason: "hop_limit" }));
    await stop("Y1");
    assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
    await stop("Y2");
    const current = f.broker.getConversation(room.conv_id)!;
    assert.equal(current.hop_paused, true);
    const doc = documentFixture();
    const chat = createChat(doc.doc, f.broker, translator({ locale: "en" }), { back() {}, add() {}, run(task) { void task(); } });
    chat.update(view(current), [], { contacts: [], hosts: [] });
    assert.ok(visible(find(chat.element as unknown as FixtureNode, ".rc-loop-banner")));
    outcomes.push({ token: current.daemon_hop_reset_id, seq: current.daemon_hop_reset_seq,
      parents: current.daemon_hop_reset_parents,
      retired: current.daemon_hop_retired_resets, paused: current.hop_paused });
  }
  assert.deepEqual(outcomes[0], outcomes[1]);
  assert.deepEqual(outcomes[0], { token: "Y2", seq: 4, parents: ["X"], retired: ["X", "Y1"], paused: true });
});

test("same-token observations retire every newly learned parent without clearing the latch", async t => {
  const f = await setup(); t.after(() => f.broker.close());
  const room = await f.broker.createConversation(members);
  const notify = (seq: number, token: string, prev: string) =>
    f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: token + suffix(seq, token, prev),
      manifest: manifest({ conv_id: room.conv_id }), ts });
  await notify(4, "Y", "Z");
  await f.adapters[0]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "Y-latch",
    event_id: "stop" + suffix(4, "Y", "Z"), forwarding_stopped: true, stop_reason: "hop_limit" }));
  await notify(3, "Y", "X");
  let current = f.broker.getConversation(room.conv_id)!;
  assert.deepEqual(current.daemon_hop_reset_parents, ["X", "Z"]);
  assert.deepEqual(current.daemon_hop_retired_resets, ["X", "Z"]);
  assert.equal(current.hop_paused, true);
  await notify(5, "X", "W");
  current = f.broker.getConversation(room.conv_id)!;
  assert.equal(current.daemon_hop_reset_id, "Y");
  assert.equal(current.daemon_hop_reset_seq, 4);
  assert.equal(current.hop_paused, true);
});

test("all six permutations of varying sibling host counters converge by immutable token", async t => {
  const observations = [[3, "Y1"], [3, "Y2"], [5, "Y1"]] as const;
  const orders = [[0, 1, 2], [0, 2, 1], [1, 0, 2], [1, 2, 0], [2, 0, 1], [2, 1, 0]];
  const outcomes = [];
  for (const order of orders) {
    const f = await setup(); t.after(() => f.broker.close());
    const room = await f.broker.createConversation(members);
    await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "seed" + suffix(4, "X"),
      manifest: manifest({ conv_id: room.conv_id }), ts });
    for (const i of order) {
      const [seq, token] = observations[i]!;
      await f.adapters[i % 2]!.emit({ v: 1, type: "room_sync_manifest", event_id: "observation-" + i + suffix(seq, token, "X"),
        manifest: manifest({ conv_id: room.conv_id }), ts });
    }
    assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_id, "Y2");
    assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_seq, 5);
    const stop = (seq: number, token: string) => f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id,
      origin_event_id: "stop-" + seq + token, event_id: "stop" + suffix(seq, token, "X"),
      forwarding_stopped: true, stop_reason: "hop_limit" }));
    await stop(3, "Y1"); await stop(5, "Y1");
    assert.equal(f.broker.getConversation(room.conv_id)!.hop_paused, false);
    await stop(3, "Y2");
    const current = f.broker.getConversation(room.conv_id)!;
    const outcome = { token: current.daemon_hop_reset_id, seq: current.daemon_hop_reset_seq,
      parents: current.daemon_hop_reset_parents, retired: current.daemon_hop_retired_resets, paused: current.hop_paused };
    assert.deepEqual(outcome, { token: "Y2", seq: 5, parents: ["X"], retired: ["X", "Y1"], paused: true });
    outcomes.push(outcome);
    const doc = documentFixture();
    const chat = createChat(doc.doc, f.broker, translator({ locale: "en" }), { back() {}, add() {}, run(task) { void task(); } });
    chat.update(view(current), [], { contacts: [], hosts: [] });
    assert.ok(visible(find(chat.element as unknown as FixtureNode, ".rc-loop-banner")));
  }
  for (const outcome of outcomes) assert.deepEqual(outcome, outcomes[0]);
});

test("ordered Continue siblings follow immutable control sequence and survive daemon reconciliation", async t => {
  for (const order of [["A:rs:5", "Z:rs:3"], ["Z:rs:3", "A:rs:5"]]) {
    const f = await setup(); t.after(() => f.broker.close());
    const room = await f.broker.createConversation(members);
    const notify = (seq: number, token: string, prev?: string) =>
      f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: token + suffix(seq, token, prev),
        manifest: manifest({ conv_id: room.conv_id }), ts });
    await notify(4, "X");
    for (const token of order) await notify(token === "A:rs:5" ? 5 : 3, token, "X");
    await notify(5, "A:rs:5", "Z:rs:3");
    await f.adapters[1]!.emit(syncEvent({ conv_id: room.conv_id, origin_event_id: "continue-stop",
      event_id: "stop" + suffix(5, "A:rs:5", "Z:rs:3"), forwarding_stopped: true, stop_reason: "hop_limit" }));
    const current = f.broker.getConversation(room.conv_id)!;
    assert.equal(current.daemon_hop_reset_id, "A:rs:5");
    assert.equal(current.daemon_hop_reset_seq, 5);
    assert.equal(current.hop_paused, true);
    const doc = documentFixture();
    const chat = createChat(doc.doc, f.broker, translator({ locale: "en" }), { back() {}, add() {}, run(task) { void task(); } });
    chat.update(view(current), [], { contacts: [], hosts: [] });
    assert.ok(visible(find(chat.element as unknown as FixtureNode, ".rc-loop-banner")));
  }
});

test("immutable control suffixes use positive signed int64 parsing and zero for plain tokens", async t => {
  const pairs = [
    ["A:rs:5", "Z", "A:rs:5"],
    ["A:rs:+05", "Z:rs:3", "A:rs:+05"],
    ["A:rs:9223372036854775807", "Z:rs:9223372036854775806", "A:rs:9223372036854775807"],
    ["A:rs:9223372036854775808", "Z:rs:1", "Z:rs:1"],
    ["A:rs:-5", "Z", "Z"],
    ["A:rs:5x", "Z", "Z"],
    ["A:rs:9:rs:2", "Z:rs:3", "Z:rs:3"],
  ];
  for (const [left, right, winner] of pairs) for (const order of [[left!, right!], [right!, left!]]) {
    const f = await setup(); t.after(() => f.broker.close());
    const room = await f.broker.createConversation(members);
    await f.adapters[0]!.emit({ v: 1, type: "room_sync_manifest", event_id: "seed" + suffix(1, "X"),
      manifest: manifest({ conv_id: room.conv_id }), ts });
    for (const token of order) await f.adapters[1]!.emit({ v: 1, type: "room_sync_manifest", event_id: token + suffix(2, token, "X"),
      manifest: manifest({ conv_id: room.conv_id }), ts });
    assert.equal(f.broker.getConversation(room.conv_id)!.daemon_hop_reset_id, winner);
  }
});
