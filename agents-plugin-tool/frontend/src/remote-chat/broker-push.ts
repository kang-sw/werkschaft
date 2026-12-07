import type { HostAdapter } from "./adapters.ts";
import { encodeBase64URL, generateVapidKeyPair } from "./crypto.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { PushCredentials, VapidKeyRecord } from "./types.ts";

/** Returns the cached device VAPID keypair or generates and stores a new one. */
export async function ensureDeviceVapidKey(store: RemoteChatStore, timestamp: string): Promise<VapidKeyRecord> {
  const existing = await store.getVapidKey();
  if (existing) return existing;
  const pair = await generateVapidKeyPair();
  const key: VapidKeyRecord = { id: "device", vapid_public_key: pair.publicKey, vapid_private_jwk: pair.privateKey, created_at: timestamp };
  await store.putVapidKey(key);
  return key;
}

/** Publishes browser Web Push credentials to every paired remote host adapter. */
export async function syncRemotePushSubscription(
  store: RemoteChatStore,
  adapters: Iterable<HostAdapter>,
  subscription: PushSubscription,
  timestamp: string,
  key?: VapidKeyRecord,
): Promise<void> {
  const stored = await store.getVapidKey();
  if (key && stored && key.vapid_public_key !== stored.vapid_public_key) throw new Error("Device VAPID key mismatch");
  let vapid = stored ?? key;
  if (!vapid) {
    const pair = await generateVapidKeyPair();
    vapid = { id: "device", vapid_public_key: pair.publicKey, vapid_private_jwk: pair.privateKey, created_at: timestamp };
  }
  if (!stored) await store.putVapidKey(vapid);
  const p256dh = subscription.getKey("p256dh");
  const auth = subscription.getKey("auth");
  if (!p256dh || !auth) throw new Error("Push subscription keys are missing");
  const push: PushCredentials = {
    endpoint: subscription.endpoint,
    p256dh: encodeBase64URL(new Uint8Array(p256dh)),
    auth: encodeBase64URL(new Uint8Array(auth)),
    vapid_public_key: vapid.vapid_public_key,
    vapid_private_jwk: vapid.vapid_private_jwk,
  };
  await Promise.allSettled([...adapters].filter((a) => !a.isLocal).map((a) => a.send({ v: 1, type: "push_subscribe", push, ts: timestamp })));
}

/** Sends push_unsubscribe to every paired remote host adapter. */
export async function unsubscribeRemotePush(adapters: Iterable<HostAdapter>, timestamp: string): Promise<void> {
  await Promise.allSettled([...adapters].filter((a) => !a.isLocal).map((a) => a.send({ v: 1, type: "push_unsubscribe", ts: timestamp })));
}
