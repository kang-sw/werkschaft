import { validateRelayURL } from "./crypto.ts";
import type { HostEnvelope, HostRecord } from "./types.ts";

// Remains a directory_delta so old parsers ACK it as an empty directory update.
export function movedHost(host: HostRecord, envelope: HostEnvelope): HostRecord | undefined {
  if (envelope.type !== "directory_delta" || envelope.relay_moved === undefined) return;
  if (envelope.upsert.length || envelope.remove.length || !envelope.relay_moved || typeof envelope.relay_moved.relay_url !== "string") {
    throw new Error("Invalid relay move");
  }
  return { ...host, relay_url: validateRelayURL(envelope.relay_moved.relay_url), last_seq: 0 };
}
