import { directory, internalRequest } from "./account.js";
import { decode64 } from "./account-records.js";
import { meshTokens } from "./mesh-directory.js";
import { pauseFrame } from "./mesh-pause.js";
import { MESH_TTL, meshAlarmAt } from "./mesh-store.js";

const PROTOCOL = "ws-remote-relay.v1";
const HOST = /^[a-z0-9_-]{8,64}$/;
const ID = /^[A-Za-z0-9_-]{1,64}$/;
const MESH_STATE_TTL = 60000;
const MAX_UNKNOWN_SRCS = 1024;
const encoder = new TextEncoder();
const json = (status, value) => new Response(value === undefined ? null : JSON.stringify(value), {
  status, headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
});
const error = code => Object.assign(new Error(code), { code });
const envelope = value => ({ type: "envelope", src_host: value.src_host, envelope_id: value.envelope_id,
  seq: value.seq, ciphertext: value.ciphertext, created_at: new Date(value.at).toISOString().replace(".000Z", "Z") });
const current = (relay, ws) => relay.mesh === ws && !ws.deserializeAttachment()?.closed;
const sendError = (relay, ws, code, frame) => relay.emit(ws, { type: "error", code,
  ...Object.fromEntries(["envelope_id", "dst_host"].filter(key => typeof frame?.[key] === "string").map(key => [key, frame[key]])) });

export function invalidateMeshState(relay) {
  relay.meshState = null;
  relay.meshCacheEpoch = (relay.meshCacheEpoch ?? 0) + 1;
}

async function snapshot(relay, host, { tokens, src } = {}) {
  const now = Date.now();
  const cached = relay.meshState ?? null;
  const storeClean = !relay.store.failed &&
    !relay.store.get("mesh-effect", "applied")?.pending &&
    !relay.store.get("account-effect", "applied")?.pending;
  if (tokens === undefined && cached && storeClean && now - cached.at < MESH_STATE_TTL) {
    if (!src || src === host || cached.state.members.includes(src) || cached.unknownRefreshed.has(src)) {
      return cached.state;
    }
  }
  const epoch = relay.meshCacheEpoch ?? 0;
  const prevUnknowns = cached && now - cached.at < MESH_STATE_TTL ? cached.unknownRefreshed : null;
  const fetchAt = Date.now();
  const response = await directory(relay.env).fetch(internalRequest("mesh-state", { host, tokens }));
  if (!response.ok) throw error("store_error");
  const cleanHeader = response.headers.get("X-WS-Mesh-Clean") === "1";
  const state = await response.json();
  for (const effect of state.effects) await applyMeshEffect(relay, effect);
  // Re-derive invalidation when upgrading after an older writer changed the
  // roster without knowing mesh kinds. Historical keys never purge a reused ID.
  const changes = [];
  for (const row of relay.store.list("mesh-envelope")) {
    if (state.inactive.includes(host) || state.inactive.includes(row.value.src_host)) changes.push(["mesh-envelope", row.id, undefined]);
  }
  await relay.store.commit(changes);
  if (state.inactive.includes(host) && relay.mesh) relay.detach(relay.mesh, 4001);
  const authOK = tokens === undefined || state.host === host;
  const storeCleanAfter = !relay.store.failed &&
    !relay.store.get("mesh-effect", "applied")?.pending &&
    !relay.store.get("account-effect", "applied")?.pending;
  const snapshotClean = cleanHeader &&
    storeCleanAfter &&
    state.claimed &&
    state.members.includes(host) &&
    !state.inactive.includes(host) &&
    state.effects.length === 0 &&
    (relay.meshCacheEpoch ?? 0) === epoch;
  if (snapshotClean && authOK) {
    const unknownRefreshed = prevUnknowns ? new Set(prevUnknowns) : new Set();
    if (src && src !== host && !state.members.includes(src)) {
      if (unknownRefreshed.size >= MAX_UNKNOWN_SRCS) unknownRefreshed.delete(unknownRefreshed.values().next().value);
      unknownRefreshed.add(src);
    }
    relay.meshState = {
      state: {
        claimed: state.claimed,
        members: state.members,
        inactive: state.inactive,
        pause: state.pause,
        effects: [],
      },
      at: fetchAt,
      unknownRefreshed,
    };
  } else if (authOK || !snapshotClean) {
    relay.meshState = null;
  }
  return state;
}

async function finishMeshEffect(relay, effect) {
  if (effect.removed.includes(effect.host) && relay.mesh) relay.detach(relay.mesh, 4001);
  if (effect.notify && effect.pause && relay.mesh) relay.emit(relay.mesh, pauseFrame(effect.pause));
  await relay.store.commit([["mesh-effect", "applied", { ...effect, pending: false }]]);
}
export async function recoverMesh(relay) {
  invalidateMeshState(relay);
  const effect = relay.store.get("mesh-effect", "applied");
  if (effect?.pending) await finishMeshEffect(relay, effect);
}
export async function applyMeshEffect(relay, effect) {
  invalidateMeshState(relay);
  const old = relay.store.get("mesh-effect", "applied");
  if (old && old.epoch >= effect.epoch) {
    if (old.pending) await finishMeshEffect(relay, old);
    return;
  }
  const all = effect.pause?.record.paused || effect.removed.includes(effect.host);
  const changes = relay.store.list("mesh-envelope")
    .filter(row => all || effect.removed.includes(row.value.src_host)).map(row => ["mesh-envelope", row.id, undefined]);
  for (const row of relay.store.list("bucket")) {
    if (row.id.startsWith("mesh/") && (effect.removed.includes(effect.host) || effect.removed.includes(row.id.slice(5)))) {
      changes.push(["bucket", row.id, undefined]);
    }
  }
  const marker = { ...effect, pending: true };
  await relay.store.commit([...changes, ["mesh-effect", "applied", marker]]);
  await finishMeshEffect(relay, marker);
}
async function notifyMeshEffect(relay, effect) {
  invalidateMeshState(relay);
  await applyMeshEffect(relay, effect);
  const old = relay.store.get("mesh-effect", "applied");
  if (old.epoch !== effect.epoch || old.notify) return;
  const marker = { ...old, notify: true, pending: true };
  await relay.store.commit([["mesh-effect", "applied", marker]]);
  await finishMeshEffect(relay, marker);
}

function cursor(url) {
  const after = new Map();
  if (url.searchParams.getAll("after").length > 1) throw error("invalid_cursor");
  const raw = url.searchParams.get("after") ?? "";
  if (!raw) return after;
  for (const item of raw.split(",")) {
    const parts = item.split(":"), [src, seq] = parts;
    if (parts.length !== 2 || !HOST.test(src) || !/^[0-9]+$/.test(seq) ||
      !Number.isSafeInteger(Number(seq)) || after.has(src)) throw error("invalid_cursor");
    after.set(src, Number(seq));
  }
  return after;
}
async function upgrade(relay, request, url) {
  if (request.method !== "GET") return json(405, { error: "method_not_allowed" });
  const host = request.headers.get("X-WS-Mesh-Host");
  const state = await snapshot(relay, host, { tokens: meshTokens(request) });
  if (!state.claimed) return json(503, { error: "unconfigured" });
  if (!state.host || state.host !== host) return json(401, { error: "unauthorized" });
  let after;
  try { after = cursor(url); } catch { return json(400, { error: "invalid_cursor" }); }
  if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") return json(426, { error: "upgrade_required" });
  await relay.store.pruneMesh(Date.now());
  const [client, ws] = Object.values(new WebSocketPair());
  ws.binaryType = "arraybuffer";
  relay.ctx.acceptWebSocket(ws);
  ws.serializeAttachment({ role: "mesh", host, session: crypto.randomUUID(), closed: false });
  if (relay.mesh) relay.detach(relay.mesh, 1000);
  relay.mesh = ws;
  if (state.pause) relay.emit(ws, pauseFrame(state.pause));
  const heads = Object.fromEntries([...after.keys()].map(src => [src, 0]));
  for (const src of relay.store.meshSources()) {
    const queue = relay.store.meshQueue(src, Date.now()), n = after.get(src) ?? 0;
    if (queue.head > 0) heads[src] = queue.head;
    if (n > 0 && n < queue.earliest - 1) relay.emit(ws, { type: "gap_detected", src_host: src, earliest_seq: queue.earliest });
    for (const value of relay.store.meshDrain(src, n)) {
      relay.emit(ws, envelope(value));
      if (ws.readyState !== 1) break;
    }
  }
  relay.emit(ws, { type: "flush_complete", heads });
  const supported = (request.headers.get("Sec-WebSocket-Protocol") ?? "").split(",").some(s => s.trim() === PROTOCOL);
  return new Response(null, { status: 101, webSocket: client, headers: supported ? { "Sec-WebSocket-Protocol": PROTOCOL } : {} });
}

function validateSend(frame) {
  if (!["dst_host", "envelope_id", "ciphertext"].every(key => typeof frame[key] === "string")) throw error("invalid_frame");
  if (!ID.test(frame.envelope_id)) throw error("invalid_envelope_id");
  let bytes;
  try { bytes = decode64(frame.ciphertext); } catch { throw error("invalid_ciphertext"); }
  if (bytes.length > 65536) throw error("payload_too_large");
}
async function append(relay, input) {
  const { src, dst, frame, session } = input;
  try {
    validateSend(frame);
    const state = await snapshot(relay, dst, { src });
    if (src === dst || !state.members.includes(src) || !state.members.includes(dst)) throw error("not_member");
    if (state.pause?.record.paused) throw error("mesh_paused");
    const bucket = relay.store.bucket("mesh/" + src, 20, 1, Date.now());
    if (!bucket.allowed) {
      await relay.store.commit([bucket.change]);
      throw error("rate_limited");
    }
    const queue = relay.store.meshQueue(src, Date.now());
    const duplicate = queue.live.find(row => row.value.envelope_id === frame.envelope_id);
    if (!duplicate && queue.head >= Number.MAX_SAFE_INTEGER) throw error("store_error");
    const value = duplicate?.value ?? { src_host: src, envelope_id: frame.envelope_id,
      seq: queue.head + 1, ciphertext: frame.ciphertext, at: Date.now() };
    const changes = [...queue.changes, bucket.change];
    if (!duplicate) {
      // Pre-arm expiry before committing, so eviction cannot strand a row.
      const current = await relay.ctx.storage.getAlarm(), due = meshAlarmAt(value.at + MESH_TTL);
      if (current === null || current > due) await relay.ctx.storage.setAlarm(due);
      changes.push(["mesh-head", src, value.seq], ["mesh-envelope", src + "/" + String(value.seq).padStart(20, "0"), value]);
      for (const row of queue.live.slice(0, Math.max(0, queue.live.length + 1 - 1000))) changes.push(["mesh-envelope", row.id, undefined]);
    }
    await relay.store.commit(changes);
    const receipt = { type: "accepted", envelope_id: value.envelope_id, dst_host: dst, seq: value.seq };
    // Receipt delivery bypasses the source's operation queue and is fenced to
    // the already-flushed sending socket. Two opposite sends cannot deadlock.
    const source = relay.env.RELAY_DO.get(relay.env.RELAY_DO.idFromName(src));
    let receiptOK = false;
    try { receiptOK = (await source.fetch(internalRequest("mesh-receipt", { session, receipt }))).ok; }
    catch { /* The committed envelope still belongs to the live destination. */ }
    if (!duplicate) relay.emit(relay.mesh, envelope(value));
    if (!receiptOK) throw error("store_error");
    return json(204);
  } catch (e) { return json(200, { error: e.code ?? "store_error" }); }
}

// Only worker.js calls these internal routes; public routing never forwards
// internal paths, including under /v1/hosts/<host>/.
export async function meshHTTP(relay, request) {
  const url = new URL(request.url);
  if (url.pathname === "/__internal/mesh-ws") return upgrade(relay, request, url);
  if (url.pathname === "/__internal/mesh-effect" && request.method === "POST") {
    await applyMeshEffect(relay, await request.json());
    return json(204);
  }
  if (url.pathname === "/__internal/mesh-notify" && request.method === "POST") {
    await notifyMeshEffect(relay, await request.json());
    return json(204);
  }
  if (url.pathname === "/__internal/mesh-send" && request.method === "POST") return append(relay, await request.json());
  return null;
}
export async function meshReceipt(relay, request) {
  const { session, receipt } = await request.json();
  if (relay.store.failed) return json(500, { error: "store_error" });
  if (relay.mesh?.deserializeAttachment()?.session === session) relay.emit(relay.mesh, receipt);
  return json(204);
}
export function meshMessage(relay, ws, message) {
  // Preserve each socket's frame order across forwarding without holding the
  // destination operation queue. Receipts never enter this outbound queue.
  const next = (relay.meshTail ?? Promise.resolve()).then(() => processMessage(relay, ws, message));
  relay.meshTail = next.catch(() => {});
  return next;
}
async function processMessage(relay, ws, message) {
  let frame, send;
  try {
    send = await relay.serial(async () => {
      if (!current(relay, ws)) return;
      const size = typeof message === "string" ? encoder.encode(message).length : message.byteLength;
      if (size > 96 * 1024) { relay.detach(ws, 1009); return; }
      if (typeof message !== "string") { relay.detach(ws, 1003); return; }
      if (message === "ping") { relay.emit(ws, "pong"); return; }
      try {
        frame = JSON.parse(message, (key, value, context) => key === "up_to_seq" && typeof value === "number" &&
          (!/^[0-9]+$/.test(context.source) || !Number.isSafeInteger(value)) ? null : value);
      } catch { throw error("invalid_frame"); }
      if (!frame || typeof frame !== "object" || Array.isArray(frame)) throw error("invalid_frame");
      const meta = ws.deserializeAttachment();
      if (frame.type === "ack") {
        if (typeof frame.src_host !== "string" || !Number.isSafeInteger(frame.up_to_seq) || frame.up_to_seq < 0) throw error("invalid_frame");
        const queue = relay.store.meshQueue(frame.src_host, Date.now());
        await relay.store.commit([...queue.changes,
          ...queue.live.filter(row => row.value.seq <= frame.up_to_seq).map(row => ["mesh-envelope", row.id, undefined])]);
        await relay.updateAlarm();
        return;
      }
      if (frame.type !== "send") throw error("invalid_frame");
      validateSend(frame);
      if (!HOST.test(frame.dst_host)) throw error("not_member");
      return { src: meta.host, dst: frame.dst_host, session: meta.session, frame };
    });
    if (!send) return;
    // No source queue is held across an outbound DO call. The destination's
    // queue orders admission, append, ACK, replay, pause and invalidation.
    const destination = relay.env.RELAY_DO.get(relay.env.RELAY_DO.idFromName(send.dst));
    const response = await destination.fetch(internalRequest("mesh-send", send));
    if (!response.ok) throw error("store_error");
    if (response.status !== 204) throw error((await response.json()).error ?? "store_error");
  } catch (e) {
    await relay.serial(() => { if (current(relay, ws)) sendError(relay, ws, e.code ?? "store_error", frame); });
  }
}
