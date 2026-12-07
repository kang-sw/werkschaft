import assert from "node:assert/strict";
import test from "node:test";
import { AttachmentInputError, AttachmentUploads } from "./attachments-transfer.ts";
import { validateAttachments, sanitizeAttachmentName, sniffRaster } from "./attachments-model.ts";
import { decodeBase64URL, openBlob, sha256Hex } from "./blob-crypto.ts";
import { host, ts } from "./attachments-fixture.test.ts";
import type { AttachmentDescriptor, ChatMessage, ConversationRecord, HostRecord } from "./types.ts";

function room(): ConversationRecord {
  return { conv_id: "room", conv_kind: "group", room_title: "Team", members: [
    { host_id: "host_one", session_reply_id: "alpha" }, { host_id: "host_two", session_reply_id: "beta" }, { host_id: "host_three", session_reply_id: "gamma" }],
    hop_count: 0, hop_budget: 12, hop_paused: false, muted: false, auto_flush: false, pending_flush_event_ids: [], created_at: ts, updated_at: ts };
}
function setup(fetcher: typeof fetch) {
  const hosts = new Map<string, HostRecord>([
    ["host_one", host()], ["host_two", host({ host_id: "host_two" })], ["host_three", host({ host_id: "host_three", relay_url: "https://other.example" })],
  ]);
  const conversation = room(), sent: { id: string; text: string; attachments: AttachmentDescriptor[] }[] = [];
  const service = new AttachmentUploads({ host: id => hosts.get(id), conversation: () => conversation, fetch: fetcher,
    delay: async () => {}, send: async (id, text, attachments) => {
      sent.push({ id, text, attachments });
      return { event_id: "sent", conv_id: id, role: "human", text, ts, updated_at: ts, receipts: [], attachments } as ChatMessage;
    } });
  return { service, conversation, hosts, sent };
}

test("count/size validation is structured and happens before file reads or fetch", async () => {
  const files = Array.from({ length: 9 }, () => ({ size: 26214401, name: "../large.bin" }));
  const errors = validateAttachments(files);
  assert.equal(errors[0]!.code, "too_many");
  assert.deepEqual(errors[1], { code: "too_large", index: 0, name: "large.bin", limit: 26214400 });
  const f = setup(async () => { throw new Error("must not fetch"); });
  await assert.rejects(f.service.prepare(f.conversation, files as File[]), e => e instanceof AttachmentInputError && e.errors.length === 10);
  assert.equal(validateAttachments([{ size: 26214400, name: "max" }]).length, 0);
  assert.equal(sanitizeAttachmentName("C:\\folder\\unsafe\u202ename\n"), "unsafename");
  assert.equal(sanitizeAttachmentName("\u061c\u200e\u200ffile"), "file");
  assert.ok(new TextEncoder().encode(sanitizeAttachmentName("😀".repeat(100))).length <= 255);
});

test("one encrypted PUT per relay, bounded 429 retry then own 409, and tag-free send", async () => {
  const calls: { url: string; init: RequestInit }[] = [];
  const f = setup(async (url, init = {}) => {
    calls.push({ url: String(url), init });
    if (calls.length === 1) return new Response(null, { status: 429 });
    return new Response(null, { status: calls.length === 2 ? 409 : 201 });
  });
  const file = new File(["secret payload"], "../note.txt", { type: "text/plain" });
  const prepared = await f.service.prepare(f.conversation, [file]);
  assert.equal(calls.length, 3);
  assert.equal(calls[0]!.url, calls[1]!.url);
  assert.equal(new URL(calls[2]!.url).host, "other.example");
  const descriptor = prepared.descriptors[0]!;
  const bytes = calls[0]!.init.body as Uint8Array;
  assert.deepEqual(bytes, calls[2]!.init.body);
  assert.equal(descriptor.name, "note.txt");
  const plaintext = openBlob(bytes, { cek: decodeBase64URL(descriptor.cek, 32), nonce: decodeBase64URL(descriptor.nonce, 24) }, descriptor.size);
  assert.equal(new TextDecoder().decode(plaintext), "secret payload");
  assert.equal(await sha256Hex(plaintext), descriptor.sha256);
  assert.deepEqual(calls[0]!.init.headers, { Authorization: "Bearer token", "X-WS-Host": "host_two", "X-WS-Slot": "device-one" });
  assert.equal(JSON.stringify(calls[0]!.init.headers).includes("note.txt"), false);
  await f.service.send(f.conversation.conv_id, "owner text", prepared);
  assert.deepEqual(f.sent, [{ id: "room", text: "owner text", attachments: prepared.descriptors }]);
  f.hosts.get("host_two")!.attachments = false;
  await assert.rejects(f.service.send("room", "text", prepared), /unavailable/);
});

test("first-attempt 409 fails; retries stop at three; abort never sends", async () => {
  const file = new File(["a"], "a");
  const conflict = setup(async () => new Response(null, { status: 409 }));
  await assert.rejects(conflict.service.prepare(conflict.conversation, [file]), /upload_409/);
  let attempts = 0;
  const transient = setup(async () => { attempts++; return new Response(null, { status: 503 }); });
  await assert.rejects(transient.service.prepare(transient.conversation, [file]), /upload_503/);
  assert.equal(attempts, 3);
  const controller = new AbortController(); controller.abort();
  await assert.rejects(conflict.service.prepare(conflict.conversation, [file], controller.signal));
  assert.equal(conflict.sent.length, 0);
});

test("capability requires every room host, including muted members, and excludes local hosts", () => {
  const f = setup(async () => new Response(null, { status: 201 }));
  assert.equal(f.service.canUpload(f.conversation), true);
  const second = f.hosts.get("host_two")!;
  second.attachments = undefined;
  assert.equal(f.service.canUpload(f.conversation), false);
  f.conversation.members[1]!.muted = true;
  assert.equal(f.service.canUpload(f.conversation), false);
  second.attachments = true;
  const dm = { ...f.conversation, conv_kind: "dm" as const, members: [f.conversation.members[1]!] };
  assert.equal(f.service.canUpload(dm), true);
  second.is_local = true;
  assert.equal(f.service.canUpload(dm), false);
  second.is_local = false; second.attachments = false;
  assert.equal(f.service.canUpload(dm), false);
});

test("magic alone grants image kind; SVG and a forged raster MIME remain files", async () => {
  const f = setup(async () => new Response(null, { status: 201 }));
  const prepared = await f.service.prepare(f.conversation, [
    new File(["<svg onload='bad()'/>"], "x.svg", { type: "image/svg+xml" }),
    new File(["<html>"], "fake.png", { type: "image/png" }),
    new File([Uint8Array.from([137,80,78,71,13,10,26,10])], "image.bin"),
  ]);
  assert.deepEqual(prepared.descriptors.map(d => [d.kind, d.mime]), [
    ["file", "image/svg+xml"], ["file", "application/octet-stream"], ["image", "image/png"],
  ]);
  assert.equal(sniffRaster(new TextEncoder().encode("GIF89a")), "image/gif");
  assert.equal(sniffRaster(new TextEncoder().encode("RIFF1234WEBP")), "image/webp");
});
