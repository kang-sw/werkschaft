import { encodeBase64URL, deriveDirectionalKeys, generateX25519KeyPair, openEnvelope, sealEnvelope } from "./crypto.ts";
import { newBlobKey, newBlobID, sealBlob, sha256Hex } from "./blob-crypto.ts";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import type { AdapterEvent } from "./adapters.ts";
import type { AttachmentDescriptor, HostRecord, TransferApprovalRequestEnvelope, TransferApprovalStatusEnvelope } from "./types.ts";

export const ts = "2026-01-01T00:00:00.000Z";
export function host(patch: Partial<HostRecord> = {}): HostRecord {
  return { host_id: "host_one", host_name: "Host", relay_url: "https://relay.example",
    status: "paired", is_local: false, slot_id: "device-one", slot_token: "token", attachments: true,
    last_seq: 0, updated_at: ts, ...patch };
}
export async function blob(bytes = new TextEncoder().encode("file"), patch: Partial<AttachmentDescriptor> = {}) {
  const key = newBlobKey(), descriptor: AttachmentDescriptor = {
    attach_id: newBlobID().slice(0, 16), blob_id: newBlobID(), cek: encodeBase64URL(key.cek), nonce: encodeBase64URL(key.nonce),
    sha256: await sha256Hex(bytes), mime: "application/octet-stream", name: "sample.bin", size: bytes.length, kind: "file", ...patch,
  };
  return { descriptor, sealed: sealBlob(bytes, key), bytes };
}
export function request(patch: Partial<TransferApprovalRequestEnvelope> = {}): TransferApprovalRequestEnvelope {
  return { v: 1, type: "transfer_approval_request", event_id: "approval-one", transfer_id: "a".repeat(32),
    sender_host_id: "host_one", sender_host_label: "First PC", sender_session_reply_id: "alpha", sender_label: "Alpha",
    conv_id: "", room_title: "", recipients: [{ host_id: "host_two", host_label: "Second PC", session_reply_id: "beta", session_label: "Beta" }],
    text_preview: "file", attachments: [{ attach_id: "b".repeat(16), name: "sample.bin", size: 4, mime: "application/octet-stream", kind: "file", sha256: "c".repeat(64) }],
    created_at: ts, expires_at: "2026-01-02T00:00:00.000Z", ts, ...patch };
}
export function status(patch: Partial<TransferApprovalStatusEnvelope> = {}): TransferApprovalStatusEnvelope {
  return { v: 1, type: "transfer_approval_status", event_id: "status-one", transfer_id: "a".repeat(32), status: "delivered",
    decided_by: "other-device", reason: "", skipped: [], ts: "2026-01-01T01:00:00.000Z", ...patch };
}
export async function relay(persistHost?: (h: HostRecord) => Promise<void>) {
  const device = generateX25519KeyPair(), daemon = generateX25519KeyPair();
  const h = host({ device_private_key: encodeBase64URL(device.privateKey), host_public_key: encodeBase64URL(daemon.publicKey) });
  const keys = await deriveDirectionalKeys(device.privateKey, daemon.publicKey, h.host_id, h.slot_id!);
  const ws = sockets(), timers = new FakeTimers(), events: AdapterEvent[] = [];
  const adapter = new RemoteRelayHostAdapter(h, { socketFactory: ws.factory, timers, persistHost });
  adapter.subscribe(e => { if (e.type !== "state") events.push(e); });
  const plain = (frame: Record<string, unknown>) => JSON.parse(new TextDecoder().decode(
    openEnvelope(keys.d2h, h.host_id, h.slot_id!, "d2h", String(frame.envelope_id), String(frame.ciphertext)))) as Record<string, unknown>;
  function incoming(value: unknown, seq = 1) {
    const envelope_id = "wire-" + seq;
    return { type: "envelope", envelope_id, seq, ciphertext: sealEnvelope(keys.h2d, h.host_id, h.slot_id!, "h2d", envelope_id,
      new TextEncoder().encode(typeof value === "string" ? value : JSON.stringify(value))) };
  }
  return { host: h, ws, timers, events, adapter, plain, incoming };
}
