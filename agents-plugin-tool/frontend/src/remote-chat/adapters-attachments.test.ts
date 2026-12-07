import assert from "node:assert/strict";
import test from "node:test";
import { blob, relay, request, status, ts } from "./attachments-fixture.test.ts";
import { syncEvent } from "./room-fixture.test.ts";
import { attachmentWirePayload } from "./adapters-attachments.ts";
import type { MessageEnvelope } from "./types.ts";

test("attachment descriptors and approval envelopes cross encrypted relay parsing and ACK", async t => {
  const f = await relay(); t.after(() => f.adapter.disconnect());
  f.adapter.connect(); const socket = f.ws.all[0]!; socket.open();
  const { descriptor } = await blob();
  const frames = [
    { v: 1, type: "reply", event_id: "reply", conv_id: "room", session_reply_id: "alpha", handle: "alpha", text: "text", attachments: [descriptor], ts },
    syncEvent({ attachments: [descriptor] }), request(), status(),
    { v: 1, type: "directory_snapshot", entries: [], attachments: true, ts },
    { v: 1, type: "directory_delta", upsert: [], remove: [], attachments: false, ts },
  ];
  for (const [i, frame] of frames.entries()) socket.message(f.incoming(frame, i + 1));
  await socket.waitForSend(raw => raw === '{"type":"ack","up_to_seq":6}');
  assert.deepEqual(f.events.map(e => { const { fromFlush: _f, relaySeq: _s, ...plain } = e as Record<string, unknown>; return plain; }), frames);
  assert.equal(f.adapter.hostRecord.attachments, false);
});

test("malformed descriptors drop only attachment data and keep reply and room text", async t => {
  const { descriptor } = await blob();
  const invalid: unknown[] = [[], null, [descriptor, descriptor], [{ ...descriptor, size: 26214401 }], [{ ...descriptor, cek: "wrong" }],
    [{ ...descriptor, nonce: descriptor.nonce + "=" }], [{ ...descriptor, name: "../bad" }], [{ ...descriptor, sha256: "x".repeat(64) }],
    [{ ...descriptor, thumb_b64: "abcd" }], [{ ...descriptor, extra: true }], [{ ...descriptor, kind: "image" }]];
  for (const attachments of invalid) {
    const f = await relay(); t.after(() => f.adapter.disconnect());
    f.adapter.connect(); const socket = f.ws.all[0]!; socket.open();
    socket.message(f.incoming({ v: 1, type: "reply", event_id: "r", conv_id: "room", session_reply_id: "alpha", handle: "a", text: "readable", attachments, ts }, 1));
    socket.message(f.incoming({ ...syncEvent(), text: "room readable", attachments }, 2));
    await socket.waitForSend(raw => raw === '{"type":"ack","up_to_seq":2}');
    assert.deepEqual(f.events.map(e => "text" in e ? e.text : ""), ["readable", "room readable"]);
    assert.ok(f.events.every(e => !("attachments" in e)));
  }
});

test("invalid approval envelopes and capability flags retain invalid-envelope reconnect behavior", async t => {
  const r = request(), s = status();
  const invalid = [
    { ...r, recipients: [] }, { ...r, recipients: [r.recipients[0], r.recipients[0]] }, { ...r, attachments: [] },
    { ...r, sender_host_id: "short" }, { ...r, expires_at: "yesterday" }, { ...r, text_preview: "a".repeat(281) },
    { ...r, attachments: [{ ...r.attachments[0], cek: "secret" }] }, { ...r, extra: true },
    { ...r, attachments: [{ ...r.attachments[0], size: -1 }] }, { ...s, skipped: [null] }, { ...s, status: "deciding" },
    { ...s, transfer_id: "wrong" }, { ...s, decided_by: "bad slot" }, { ...s, reason: null },
    JSON.stringify(r).replace('"transfer_id":', '"transfer_id":"' + "b".repeat(32) + '","transfer_id":'),
    { v: 1, type: "directory_snapshot", entries: [], attachments: "true", ts },
  ];
  for (const [i, frame] of invalid.entries()) {
    const f = await relay(); t.after(() => f.adapter.disconnect());
    f.adapter.connect(); const socket = f.ws.all[0]!; socket.open(); socket.message(f.incoming(frame));
    assert.equal(await socket.closed.promise, 1011, "case " + i);
    assert.deepEqual(f.events, [], "case " + i);
    assert.equal(f.adapter.hostRecord.last_seq, 0);
  }
});

test("attachment payload removes optional thumbnails at the envelope cap and then fails closed", () => {
  const message: MessageEnvelope = { v: 1, type: "message", event_id: "human", conv_id: "room", conv_kind: "dm",
    session_reply_id: "alpha", room_title: "", sender: "Human", members: "Alpha", text: "x".repeat(47000), ts,
    attachments: [{ attach_id: "b".repeat(16), blob_id: "c".repeat(32), cek: "k", nonce: "n", sha256: "d".repeat(64),
      name: "test.bin", mime: "application/octet-stream", size: 1, kind: "file", thumb_b64: "a".repeat(3000) }] };
  const wire = JSON.parse(new TextDecoder().decode(attachmentWirePayload(message)));
  assert.equal(wire.attachments[0].thumb_b64, undefined);
  assert.equal(message.attachments![0]!.thumb_b64!.length, 3000);
  assert.throws(() => attachmentWirePayload({ ...message, text: "x".repeat(60000) }), /attachment_rejected/);
});

test("duplicate descriptor keys discard metadata without discarding message text", async t => {
  const { descriptor } = await blob();
  const reply = { v: 1, type: "reply", event_id: "reply", conv_id: "room", session_reply_id: "alpha", handle: "alpha", text: "readable", attachments: [descriptor], ts };
  for (const frame of [reply, syncEvent({ text: "readable", attachments: [descriptor] })]) {
    const f = await relay(); t.after(() => f.adapter.disconnect());
    f.adapter.connect(); const socket = f.ws.all[0]!; socket.open();
    const raw = JSON.stringify(frame).replace('"size":', '"size":0,"size":');
    socket.message(f.incoming(raw));
    await socket.waitForSend(data => data === '{"type":"ack","up_to_seq":1}');
    assert.equal(f.events.length, 1);
    assert.ok("text" in f.events[0]! && f.events[0].text === "readable");
    assert.equal("attachments" in f.events[0]!, false);
  }
});

test("relay acknowledgments preserve decision envelope correlation", async t => {
  const f = await relay(); t.after(() => f.adapter.disconnect());
  f.adapter.connect(); const socket = f.ws.all[0]!; socket.open();
  let id = "";
  await f.adapter.send({ v: 1, type: "transfer_approval_decision", transfer_id: request().transfer_id,
    decision: "approve", sha256: request().attachments.map(a => a.sha256),
    recipients: request().recipients.map(r => ({ host_id: r.host_id, session_reply_id: r.session_reply_id })), ts }, wire => { id = wire; });
  assert.ok(id);
  const received = new Promise<void>(resolve => f.adapter.subscribe(e => {
    if (e.type === "accepted" && e.envelopeId === id) resolve();
  }));
  socket.message({ type: "error", code: "rate_limited", envelope_id: id });
  socket.message({ type: "error", code: "store_error", envelope_id: id });
  socket.message({ type: "accepted", envelope_id: id });
  await received;
  assert.deepEqual(f.events.filter(e => e.type === "error" || e.type === "accepted"), [
    { type: "error", code: "rate_limited", envelopeId: id },
    { type: "error", code: "store_error", envelopeId: id },
    { type: "accepted", envelopeId: id },
  ]);
});
