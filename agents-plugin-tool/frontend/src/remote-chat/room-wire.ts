import type { RoomManifest, RoomTrafficEnvelope } from "./types.ts";

const roomID = /^[A-Za-z0-9_.:-]{1,128}$/;
const hostID = /^[a-z0-9_-]{8,64}$/;
const slotID = /^[A-Za-z0-9_-]{1,64}$/;
const sessionID = /^[a-z]{1,36}$/;
const encoder = new TextEncoder();
const decoder = new TextDecoder();
function fail(): never { throw new Error("Invalid room envelope"); }
function record(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) fail();
  return value as Record<string, unknown>;
}
function exact(value: unknown, keys: string[]): Record<string, unknown> {
  const obj = record(value);
  if (Object.keys(obj).length !== keys.length || keys.some(k => !Object.hasOwn(obj, k))) fail();
  return obj;
}
function text(value: unknown, min = 0, max = Infinity): value is string {
  return typeof value === "string" && decoder.decode(encoder.encode(value)) === value
    && encoder.encode(value).length >= min && encoder.encode(value).length <= max;
}
function integer(value: unknown, min: number, max = Number.MAX_SAFE_INTEGER): boolean {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= min && value <= max;
}
function matches(value: unknown, pattern: RegExp): boolean { return typeof value === "string" && pattern.test(value); }
function timestamp(value: unknown): boolean {
  return typeof value === "string" && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(value) && Number.isFinite(Date.parse(value))
    && new Date(value).toISOString().slice(0, 19) === value.slice(0, 19);
}

export function roomTrafficWireSeed(envelope: RoomTrafficEnvelope): string {
  return envelope.type === "room_control"
    ? JSON.stringify(["room_control", envelope.control_id])
    : JSON.stringify(["room_manifest_upsert", envelope.manifest.conv_id, envelope.manifest.manifest_rev, envelope.manifest.updated_by_device]);
}

export function validateRoomManifest(value: unknown): asserts value is RoomManifest {
  const m = exact(value, ["conv_id", "manifest_rev", "updated_by_device", "title", "fanout_mode", "members", "hop_budget", "paused"]);
  if (!matches(m.conv_id, roomID) || !integer(m.manifest_rev, 1) || !matches(m.updated_by_device, slotID)
    || !text(m.title, 0, 256) || !["pwa", "daemon"].includes(m.fanout_mode as string)
    || !integer(m.hop_budget, 0, 10000) || typeof m.paused !== "boolean"
    || !Array.isArray(m.members) || m.members.length < 1 || m.members.length > 64) fail();
  const seen = new Set<string>();
  for (const item of m.members) {
    const member = exact(item, ["host_id", "session_reply_id", "label", "muted"]);
    const key = JSON.stringify([member.host_id, member.session_reply_id]);
    if (!matches(member.host_id, hostID) || !matches(member.session_reply_id, sessionID)
      || !text(member.label, 1, 128) || typeof member.muted !== "boolean" || seen.has(key)) fail();
    seen.add(key);
  }
}

export function validateRoomHostEnvelope(value: unknown): void {
  const frame = record(value);
  if (frame.type === "room_sync_manifest") {
    exact(frame, ["v", "type", "event_id", "manifest", "ts"]);
    if (frame.v !== 1 || !text(frame.event_id, 1) || !timestamp(frame.ts)) fail();
    validateRoomManifest(frame.manifest);
    return;
  }
  exact(frame, ["v", "type", "event_id", "origin_event_id", "conv_id", "display_only", "role", "origin_host_id",
    "session_reply_id", "sender_label", "text", "hop", "manifest_rev", "forwarding_stopped", "stop_reason", "skipped_hosts", "ts"]);
  if (frame.v !== 1 || frame.type !== "room_sync_event" || !text(frame.event_id, 1)
    || !matches(frame.origin_event_id, roomID) || !matches(frame.conv_id, roomID)
    || frame.display_only !== true || !["agent", "human"].includes(frame.role as string)
    || !matches(frame.origin_host_id, hostID) || !text(frame.sender_label, 1, 128) || !text(frame.text)
    || !integer(frame.manifest_rev, 1) || typeof frame.forwarding_stopped !== "boolean"
    || !["", "paused", "hop_limit", "loop_breaker", "peer_unsupported", "mesh_unavailable"].includes(frame.stop_reason as string)
    || !Array.isArray(frame.skipped_hosts) || frame.skipped_hosts.some(s => !text(s, 1))
    || !timestamp(frame.ts)) fail();
  if (frame.role === "human" ? frame.hop !== 0 || frame.session_reply_id !== ""
    : !integer(frame.hop, 1) || !matches(frame.session_reply_id, sessionID)) fail();
}

/** JSON.parse discards duplicate keys; inspect room JSON before that information is lost. */
export function parseHostJSON(raw: string): unknown {
  const value: unknown = JSON.parse(raw);
  const type = record(value).type;
  if (type !== "room_sync_manifest" && type !== "room_sync_event") return value;
  const stack: (Set<string> | null)[] = [];
  let prior = "";
  for (const match of raw.matchAll(/"(?:\\.|[^"\\])*"|[{}\[\]:,]|[^\s{}\[\]:,]+/g)) {
    const token = match[0];
    if (token === "{") stack.push(new Set());
    else if (token === "[") stack.push(null);
    else if (token === "}" || token === "]") stack.pop();
    else if (token.startsWith('"') && (prior === "{" || prior === ",") && stack.at(-1)) {
      const key = JSON.parse(token) as string;
      const keys = stack.at(-1)!;
      if (keys.has(key)) fail();
      keys.add(key);
    }
    prior = token;
  }
  return value;
}
