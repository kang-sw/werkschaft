import assert from "node:assert/strict";
import test from "node:test";
import { createBrowserPushController } from "../remote-chat.ts";
import { RemoteChatBroker } from "./broker.ts";
import { decodeBase64URL } from "./crypto.ts";
import { MemoryStore } from "./storage.ts";
import type { VapidKeyRecord } from "./types.ts";

test("browser push persists the device VAPID key before subscribing, reuses it on sync, and unsubscribes both sides", async (t) => {
  const store = new MemoryStore(); const broker = new RemoteChatBroker({ store }); t.after(() => broker.close());
  let subscription: PushSubscription | null = null; let subscriptions = 0;
  const synced: VapidKeyRecord[] = []; const actions: string[] = [];
  broker.syncPushSubscription = async (value, key) => { assert.equal(value, subscription); assert.ok(key); synced.push(key); actions.push("sync"); };
  broker.unsubscribePush = async () => { actions.push("hosts-unsubscribe"); };
  const registration = { pushManager: {
    getSubscription: async () => subscription,
    subscribe: async (options: PushSubscriptionOptionsInit) => {
      const key = await store.getVapidKey(); assert.ok(key, "key must be durable before browser subscribe");
      assert.equal(options.userVisibleOnly, true); assert.deepEqual(options.applicationServerKey, new Uint8Array(decodeBase64URL(key.vapid_public_key)));
      subscriptions++; actions.push("subscribe");
      subscription = { unsubscribe: async () => { actions.push("browser-unsubscribe"); subscription = null; return true; } } as PushSubscription;
      return subscription;
    },
  } } as unknown as ServiceWorkerRegistration;
  const controller = createBrowserPushController(broker, registration);
  assert.equal(await controller.isEnabled(), false);
  await controller.enable(); assert.equal(await controller.isEnabled(), true); await controller.enable(); await controller.sync?.();
  assert.equal(subscriptions, 1); assert.equal(synced.length, 3); assert.deepEqual(synced[0], synced[2]);
  await controller.disable(); assert.equal(await controller.isEnabled(), false);
  assert.deepEqual(actions, ["subscribe", "sync", "sync", "sync", "hosts-unsubscribe", "browser-unsubscribe"]);
});
