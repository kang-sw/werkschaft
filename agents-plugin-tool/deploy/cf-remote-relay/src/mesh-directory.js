import { directory, internalRequest } from "./account.js";
import { equal, hash, fail, decode64 } from "./account-records.js";
import { verifyPause, pauseID } from "./mesh-pause.js";

const json = (status, value, headers = {}) => new Response(value === undefined ? null : JSON.stringify(value), {
  status, headers: { "Content-Type": "application/json", "Cache-Control": "no-store", ...headers },
});
const bearer = request => /^Bearer (.+)$/.exec(request.headers.get("Authorization") ?? "")?.[1] ?? "";

export async function invalidateMeshHosts(dir, hosts) {
  const unique = [...new Set(hosts)].filter(Boolean);
  const results = await Promise.allSettled(unique.map(async host => {
    const target = dir.env.RELAY_DO.get(dir.env.RELAY_DO.idFromName(host));
    const response = await target.fetch(internalRequest("mesh-invalidate", {}));
    if (!response.ok && response.status !== 404) throw new Error("invalidate_failed");
  }));
  if (results.some(result => result.status === "rejected")) fail("store_error");
}
export async function withMeshMutation(dir, hosts, fn) {
  dir.meshFence = (dir.meshFence ?? 0) + 1;
  try {
    await invalidateMeshHosts(dir, hosts);
    return await fn();
  } finally {
    dir.meshFence--;
  }
}

// Committed-snapshot reads bypass the directory's mutation queue, as host-auth
// does: mutations may be waiting for a relay that is checking this snapshot.
export async function meshSnapshot(dir, request) {
  const input = await request.json();
  const hashes = await Promise.all((input.tokens ?? []).map(token => token ? hash(token) : ""));
  if (dir.store.failed) throw new Error("store unavailable");
  const subjects = dir.roster?.subjects() ?? [];
  const hosts = [...new Set(subjects.filter(sub => sub.kind === "host").map(sub => sub.subject_id))];
  const current = hosts.map(host => dir.roster.hostByID(host));
  let authenticated = "";
  for (const tokenHash of hashes) {
    const sub = current.find(sub => sub.active && tokenHash && equal(tokenHash, sub.token_hash));
    if (sub) { authenticated = sub.subject_id; break; }
  }
  const host = input.host ?? authenticated;
  const clean = !dir.store.failed && !(dir.meshFence > 0) &&
    dir.store.list("mesh-effect").length === 0 &&
    !dir.store.list("effect").some(row => row.value.host === host);
  return json(200, { claimed: Boolean(dir.roster), host: authenticated,
    members: current.filter(sub => sub.active).map(sub => sub.subject_id),
    inactive: current.filter(sub => !sub.active).map(sub => sub.subject_id),
    pause: dir.store.get("mesh-pause", "current") ?? null,
    effects: dir.store.list("mesh-effect").map(row => row.value).filter(effect => effect.host === host) },
    { "X-WS-Mesh-Clean": clean ? "1" : "0" });
}

// The event and its per-host outbox entries join the roster/pause WAL commit.
// A destination applies pending events before any admission, replay or send.
export function meshEffectChanges(dir, roster, { pause, removed = [] }) {
  if (!pause && !removed.length) return [];
  const epoch = (dir.store.get("mesh-epoch", "current") ?? 0) + 1;
  const changes = [["mesh-epoch", "current", epoch]];
  const hosts = new Set(roster.subjects().filter(sub => sub.kind === "host").map(sub => sub.subject_id));
  for (const host of hosts) {
    const effect = { host, epoch, removed, ...(pause ? { pause } : {}) };
    changes.push(["mesh-effect", String(epoch).padStart(16, "0") + "/" + host, effect]);
  }
  return changes;
}
export async function deliverMeshEffects(dir) {
  const groups = new Map();
  for (const row of dir.store.list("mesh-effect")) {
    if (!groups.has(row.value.epoch)) groups.set(row.value.epoch, []);
    groups.get(row.value.epoch).push(row);
  }
  for (const rows of groups.values()) {
    // Purge every destination before announcing the pause anywhere. Retain
    // the entire epoch on interruption; recipient markers make retries safe.
    for (const path of ["mesh-effect", "mesh-notify"]) {
      for (const row of rows) {
        if (path === "mesh-notify" && !row.value.pause) continue;
        try {
          const target = dir.env.RELAY_DO.get(dir.env.RELAY_DO.idFromName(row.value.host));
          const response = await target.fetch(internalRequest(path, row.value));
          if (!response.ok) return false;
        } catch { return false; }
      }
    }
    await dir.store.commit(rows.map(row => ["mesh-effect", row.id, undefined]));
  }
  return true;
}
export async function postMeshPause(dir, body) {
  if (!dir.roster) fail("unclaimed");
  const signed = await verifyPause(dir.roster, body());
  const id = await pauseID(signed.record), old = dir.store.get("mesh-pause", "current");
  const existed = old && id === await pauseID(old.record);
  if (!existed && old && signed.record.pause_seq <= old.record.pause_seq) fail("stale_pause");
  if (!existed) {
    const activeHosts = dir.roster.subjects().filter(sub => sub.kind === "host" && sub.active).map(sub => sub.subject_id);
    await withMeshMutation(dir, activeHosts, async () => {
      await dir.armAt(Date.now() + 60000);
      await dir.store.commit([["mesh-pause", "current", signed], ...meshEffectChanges(dir, dir.roster, { pause: signed })]);
      if (!await deliverMeshEffects(dir)) fail("store_error");
    });
  } else if (!await deliverMeshEffects(dir)) fail("store_error");
  return json(existed ? 200 : 201, { record_id: id, pause_seq: signed.record.pause_seq, paused: signed.record.paused });
}
export async function forwardMesh(request, env) {
  if (request.method !== "GET") return json(405, { error: "method_not_allowed" });
  const response = await directory(env).fetch(internalRequest("mesh-state", { tokens: meshTokens(request) }));
  if (!response.ok) return json(500, { error: "store_error" });
  const state = await response.json();
  if (!state.claimed) return json(503, { error: "unconfigured" });
  if (!state.host) return json(401, { error: "unauthorized" });
  const url = new URL(request.url);
  url.pathname = "/__internal/mesh-ws";
  const headers = new Headers(request.headers);
  headers.set("X-WS-Mesh-Host", state.host);
  return env.RELAY_DO.get(env.RELAY_DO.idFromName(state.host)).fetch(new Request(url, { method: "GET", headers }));
}
export function meshTokens(request) {
  const offered = (request.headers.get("Sec-WebSocket-Protocol") ?? "").split(",").map(item => item.trim());
  const tokens = [bearer(request)];
  if (offered.includes("ws-remote-relay.v1")) {
    for (const item of offered) {
      if (!item.startsWith("ws-auth.")) continue;
      try {
        // Only the final carrier is used, matching the v1/Go parser.
        tokens[1] = new TextDecoder("utf-8", { fatal: true }).decode(decode64(item.slice(8)));
      } catch { tokens[1] = ""; }
    }
  }
  return tokens;
}
