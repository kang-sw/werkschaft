import type { HostAdapter } from "./adapters.ts";
import type { RemoteChatBroker } from "./broker.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { PushPrefsUpsertEnvelope, PushPreviewMode } from "./types.ts";

export async function pushPrefsEnvelope(store: RemoteChatStore, ts: string): Promise<PushPrefsUpsertEnvelope> {
  const prefs = await store.getPushPrefs();
  const ids = (await store.listConversations()).filter(room => room.push_muted === true).map(room => room.conv_id);
  const encoder = new TextEncoder();
  return { v: 1, type: "push_prefs_upsert", preview_mode: prefs.preview_mode,
    muted_conv_ids: [...new Set(ids)].filter(id => id.length > 0 && encoder.encode(id).length <= 256).sort().slice(0, 1024), ts };
}

export async function sendPushPrefs(store: RemoteChatStore, adapters: Iterable<HostAdapter>, ts: string): Promise<void> {
  const envelope = await pushPrefsEnvelope(store, ts);
  await Promise.allSettled([...adapters].filter(a => !a.isLocal).map(async a => a.send(envelope)));
}

export async function setPushPreviewMode(broker: RemoteChatBroker, mode: PushPreviewMode): Promise<void> {
  await broker.putPushPrefs({ preview_mode: mode });
  await broker.syncPushPrefs();
}

export async function setConversationPushMuted(broker: RemoteChatBroker, convId: string, muted: boolean): Promise<void> {
  await broker.setPushMuted(convId, muted);
  await broker.syncPushPrefs();
}

export function watchPushPrefs(broker: RemoteChatBroker): () => void {
  return broker.subscribe(change => {
    if (change.type === "adapter" && change.event.type === "state" && change.event.state === "connected"
      && broker.getAdapter(change.hostId)?.isLocal === false) void broker.syncPushPrefs().catch(() => {});
  });
}
