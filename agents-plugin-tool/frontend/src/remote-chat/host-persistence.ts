import type { HostRecord } from "./types.ts";

/** Adapter progress belongs to exactly one credential generation. */
export function sameHostCredentials(current: HostRecord | undefined, expected: HostRecord): boolean {
  return !!current && (["host_id", "relay_url", "slot_id", "slot_token", "account_id", "grant_id",
    "device_private_key", "device_public_key", "host_public_key", "status"] as const)
    .every(key => current[key] === expected[key]);
}

export function mergeHostProgress(current: HostRecord, next: HostRecord): HostRecord {
  // Only a relay move starts a new sequence space; ordinary progress never regresses.
  const last_seq = current.relay_url === next.relay_url ? Math.max(current.last_seq, next.last_seq) : next.last_seq;
  return { ...current, relay_url: next.relay_url, last_seq, status: next.status,
    updated_at: next.updated_at, ...(next.attachments === undefined ? {} : { attachments: next.attachments }) };
}
