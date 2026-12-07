import { MAX_ENCODED_ENVELOPE_BYTES } from "./crypto.ts";
import type { DeviceEnvelope } from "./types.ts";
import { exact, validAttachmentMetadata, validText, validTimestamp } from "./attachments-model.ts";

const host = /^[a-z0-9_-]{8,64}$/;
const session = /^[a-z]{1,36}$/;
const transfer = /^[0-9a-f]{32}$/;
const event = /^[A-Za-z0-9_.:-]{1,128}$/;
const slot = /^[A-Za-z0-9_-]{1,64}$/;
const match = (value: unknown, re: RegExp) => typeof value === "string" && re.test(value);
const label = (value: unknown) => validText(value, 1, 128);
function fail(): never { throw new Error("Invalid transfer envelope"); }

export function validateTransferEnvelope(frame: Record<string, unknown>): void {
  if (frame.v !== 1 || !match(frame.transfer_id, transfer) || !match(frame.event_id, event) || !validTimestamp(frame.ts)) fail();
  if (frame.type === "transfer_approval_request") {
    exact(frame, ["v", "type", "event_id", "transfer_id", "sender_host_id", "sender_host_label", "sender_session_reply_id",
      "sender_label", "conv_id", "room_title", "recipients", "text_preview", "attachments", "created_at", "expires_at", "ts"]);
    if (!match(frame.sender_host_id, host) || !label(frame.sender_host_label) || !match(frame.sender_session_reply_id, session)
      || !label(frame.sender_label) || !validText(frame.conv_id) || !validText(frame.room_title, 0, 256)
      || !validText(frame.text_preview) || Array.from(frame.text_preview).length > 280
      || !validTimestamp(frame.created_at) || !validTimestamp(frame.expires_at)
      || !Array.isArray(frame.recipients) || !frame.recipients.length || frame.recipients.length > 64
      || !Array.isArray(frame.attachments) || !frame.attachments.length || frame.attachments.length > 8) fail();
    const recipients = new Set<string>(), ids = new Set<string>();
    for (const item of frame.recipients) {
      const r = exact(item, ["host_id", "host_label", "session_reply_id", "session_label"]);
      const key = JSON.stringify([r.host_id, r.session_reply_id]);
      if (!match(r.host_id, host) || !match(r.session_reply_id, session) || !label(r.host_label) || !label(r.session_label) || recipients.has(key)) fail();
      recipients.add(key);
    }
    for (const item of frame.attachments) {
      const a = exact(item, ["attach_id", "name", "size", "mime", "kind", "sha256"], ["thumb_b64"]);
      if (!validAttachmentMetadata(a) || ids.has(String(a.attach_id))) fail();
      ids.add(String(a.attach_id));
    }
  } else {
    exact(frame, ["v", "type", "event_id", "transfer_id", "status", "decided_by", "reason", "skipped", "ts"]);
    if (frame.type !== "transfer_approval_status" || !["pending_approval", "approved", "denied", "expired", "delivered", "failed"].includes(String(frame.status))
      || frame.decided_by !== "" && !match(frame.decided_by, slot) || !validText(frame.reason) || !Array.isArray(frame.skipped) || frame.skipped.length > 64) fail();
    for (const item of frame.skipped) {
      const s = exact(item, ["host_id", "host_label", "session_reply_id"]);
      if (!match(s.host_id, host) || !match(s.session_reply_id, session) || !label(s.host_label)) fail();
    }
  }
}

/** Drop optional thumbnails before refusing an oversized sealed attachment message. */
export function attachmentWirePayload(envelope: DeviceEnvelope): Uint8Array {
  const encode = (value: DeviceEnvelope) => new TextEncoder().encode(JSON.stringify(value));
  let bytes = encode(envelope);
  const fits = () => Math.ceil((bytes.length + 40) * 4 / 3) <= MAX_ENCODED_ENVELOPE_BYTES;
  if (envelope.type === "message" && envelope.attachments?.length && !fits()) {
    const copy = structuredClone(envelope);
    for (const descriptor of copy.attachments!) delete descriptor.thumb_b64;
    bytes = encode(copy);
    if (!fits()) throw new Error("attachment_rejected");
  }
  return bytes;
}
