import { directory, internalRequest } from "./account.js";
import { equal } from "./account-records.js";
import { invalidateMeshState } from "./mesh.js";

export async function hostAuth(relay, host, token) {
  const env = relay.env;
  if (token && env.HOST_TOKEN && equal(token, env.HOST_TOKEN)) return { authorized: true, configured: true };
  const response = await directory(env).fetch(internalRequest("host-auth", { host, token }));
  if (!response.ok) {
    const cause = new Error("directory unavailable");
    if ((response.status === 429 || response.status === 503) &&
      (await response.json()).error === "quota_exceeded") cause.code = "quota_exceeded";
    throw cause;
  }
  const result = await response.json();
  for (const effect of result.effects ?? []) await applyEffect(relay, effect);
  return { ...result, configured: Boolean(env.HOST_TOKEN || result.configured) };
}

async function closeEffect(relay, effect) {
  // A durable pending marker bridges commit -> socket-close crashes. Loading
  // the object repeats closes before it admits any new socket or mutation.
  if (effect.all && relay.host) relay.detach(relay.host, 4001);
  for (const [slot, ws] of relay.devices) {
    if (effect.all || effect.slots.includes(slot)) relay.detach(ws, 4001);
  }
  await relay.store.commit([["account-effect", "applied", { ...effect, pending: false }]]);
}
export async function recoverEffect(relay) {
  invalidateMeshState(relay);
  const effect = relay.store.get("account-effect", "applied");
  if (effect?.pending) await closeEffect(relay, effect);
}
export async function applyEffect(relay, effect) {
  invalidateMeshState(relay);
  const old = relay.store.get("account-effect", "applied");
  if (old && old.seq >= effect.seq) {
    if (old.pending) await closeEffect(relay, old);
    return;
  }
  const slots = new Set(effect.slots);
  const changes = [];
  for (const row of relay.store.list("slot")) {
    if (effect.all || slots.has(row.id)) changes.push(["slot", row.id, undefined]);
  }
  for (const row of relay.store.list("envelope")) {
    if (effect.all || slots.has(row.value.slot_id)) changes.push(["envelope", row.id, undefined]);
  }
  for (const row of relay.store.list("bucket")) {
    if ((row.id.startsWith("host/") || row.id.startsWith("device/")) &&
      (effect.all || slots.has(row.id.slice(row.id.indexOf("/") + 1)))) changes.push(["bucket", row.id, undefined]);
  }
  const marker = { seq: effect.seq, all: effect.all, slots: effect.slots, pending: true };
  await relay.store.commit([...changes, ["account-effect", "applied", marker]]);
  await closeEffect(relay, marker);
}
