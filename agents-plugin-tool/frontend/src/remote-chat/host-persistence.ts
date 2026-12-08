import type { HostRecord } from "./types.ts";

/** Adapter progress belongs to exactly one credential generation. */
export function sameHostCredentials(current: HostRecord | undefined, expected: HostRecord): boolean {
  return !!current && (["host_id", "last_seq", "relay_url", "slot_id", "slot_token", "account_id", "grant_id",
    "device_private_key", "device_public_key", "host_public_key", "status"] as const)
    .every(key => current[key] === expected[key]);
}

export function mergeHostProgress(current: HostRecord, next: HostRecord): HostRecord {
  return { ...current, relay_url: next.relay_url, last_seq: next.last_seq, status: next.status,
    updated_at: next.updated_at, ...(next.attachments === undefined ? {} : { attachments: next.attachments }) };
}
