import type { HostAdapter } from "./adapters.ts";
import type { RemoteChatBroker } from "./broker.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { PushPrefsUpsertEnvelope, PushPreviewMode } from "./types.ts";

export const MAX_MUTED_CONV_IDS = 1024;
export const MAX_MUTED_CONV_ID_BYTES = 256;
export const MAX_PUSH_PREFS_JSON_BYTES = 32768;

const encoder = new TextEncoder();
const setterQueues = new WeakMap<object, Promise<unknown>>();

function serializeSetter<T>(broker: RemoteChatBroker, operation: () => Promise<T>): Promise<T> {
  const prev = setterQueues.get(broker) ?? Promise.resolve();
  const next = prev.then(operation);
  setterQueues.set(broker, next.catch(() => undefined));
  return next;
}

function validatePreviewMode(mode: PushPreviewMode): void {
  if (mode !== "full" && mode !== "sender_only" && mode !== "generic") {
    throw new Error("Invalid push preview mode");
  }
}

function validateMutedConvId(id: string): void {
  if (!id || encoder.encode(id).length > MAX_MUTED_CONV_ID_BYTES) {
    throw new Error(`Conversation ID exceeds ${MAX_MUTED_CONV_ID_BYTES}-byte push mute limit`);
  }
}

function buildPushPrefsEnvelope(previewMode: PushPreviewMode, mutedIds: Iterable<string>, ts: string): PushPrefsUpsertEnvelope {
  validatePreviewMode(previewMode);
  const unique = [...new Set(mutedIds)].sort();
  for (const id of unique) validateMutedConvId(id);
  if (unique.length > MAX_MUTED_CONV_IDS) {
    throw new Error(`Too many muted conversations (${unique.length}/${MAX_MUTED_CONV_IDS})`);
  }
  const envelope: PushPrefsUpsertEnvelope = {
    v: 1,
    type: "push_prefs_upsert",
    preview_mode: previewMode,
    muted_conv_ids: unique,
    ts,
  };
  const bytes = encoder.encode(JSON.stringify(envelope)).length;
  if (bytes > MAX_PUSH_PREFS_JSON_BYTES) {
    throw new Error(`Push preferences exceed ${MAX_PUSH_PREFS_JSON_BYTES}-byte envelope budget (${bytes} bytes)`);
  }
  return envelope;
}

function isConnectedNonlocal(adapter: HostAdapter): boolean {
  return !adapter.isLocal && (adapter.connectionState === undefined || adapter.connectionState === "connected");
}

export async function pushPrefsEnvelope(store: RemoteChatStore, ts: string): Promise<PushPrefsUpsertEnvelope> {
  const [prefs, rooms] = await Promise.all([store.getPushPrefs(), store.listConversations()]);
  const ids = rooms.filter(room => room.push_muted === true).map(room => room.conv_id);
  return buildPushPrefsEnvelope(prefs.preview_mode, ids, ts);
}

export async function sendPushPrefs(store: RemoteChatStore, adapters: Iterable<HostAdapter>, ts: string): Promise<void> {
  const envelope = await pushPrefsEnvelope(store, ts);
  const targets = [...adapters].filter(isConnectedNonlocal);
  const results = await Promise.allSettled(targets.map(async a => a.send(envelope)));
  const failures = results.flatMap(r => r.status === "rejected" ? [r.reason] : []);
  if (failures.length === 1) throw failures[0];
  if (failures.length > 1) {
    throw new AggregateError(failures, failures.map(f => f instanceof Error ? f.message : String(f)).join("; "));
  }
}

export async function setPushPreviewMode(broker: RemoteChatBroker, mode: PushPreviewMode): Promise<void> {
  return serializeSetter(broker, async () => {
    validatePreviewMode(mode);
    const store = (broker as { store?: RemoteChatStore }).store;
    if (store) {
      await (broker as { idle?: () => Promise<void> }).idle?.();
      const ids = (await store.listConversations()).filter(room => room.push_muted === true).map(room => room.conv_id);
      buildPushPrefsEnvelope(mode, ids, new Date().toISOString());
    }
    await broker.putPushPrefs({ preview_mode: mode });
    await broker.syncPushPrefs();
  });
}

export async function setConversationPushMuted(broker: RemoteChatBroker, convId: string, muted: boolean): Promise<void> {
  return serializeSetter(broker, async () => {
    if (muted) {
      validateMutedConvId(convId);
      const store = (broker as { store?: RemoteChatStore }).store;
      if (store) {
        await (broker as { idle?: () => Promise<void> }).idle?.();
        const [prefs, rooms] = await Promise.all([
          typeof broker.getPushPrefs === "function" ? broker.getPushPrefs() : store.getPushPrefs(),
          store.listConversations(),
        ]);
        const ids = rooms.filter(room => room.push_muted === true).map(room => room.conv_id);
        ids.push(convId);
        buildPushPrefsEnvelope(prefs.preview_mode, ids, new Date().toISOString());
      }
    }
    await broker.setPushMuted(convId, muted);
    await broker.syncPushPrefs();
  });
}

export function watchPushPrefs(broker: RemoteChatBroker): () => void {
  return broker.subscribe(change => {
    if (change.type === "adapter" && change.event.type === "state" && change.event.state === "connected"
      && broker.getAdapter(change.hostId)?.isLocal === false) void broker.syncPushPrefs().catch(() => {});
  });
}
