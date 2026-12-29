export * from "./remote-chat/push-prefs.ts";
import { watchPushPrefs } from "./remote-chat/push-prefs.ts";
export * from "./remote-chat/types.ts";
export * from "./remote-chat/crypto.ts";
export * from "./remote-chat/qr.ts";
export * from "./remote-chat/storage.ts";
export * from "./remote-chat/adapters.ts";
export * from "./remote-chat/broker.ts";
export { classifyBootstrapError } from "./remote-chat/ui-strings.ts";

import type { MountedRemoteChat, MountOptions } from "./remote-chat/types.ts";
import type { PushController } from "./remote-chat/types.ts";
import type { AdapterOptions, LocalAdapterOptions, RemoteAdapterOptions } from "./remote-chat/adapters.ts";
import type { RemoteChatStore } from "./remote-chat/storage.ts";
import { LocalDaemonHostAdapter, LocalRemoteAPI, RemoteRelayHostAdapter } from "./remote-chat/adapters.ts";
import { RemoteChatBroker } from "./remote-chat/broker.ts";
import { decodeBase64URL } from "./remote-chat/crypto.ts";
import { IndexedDBStore } from "./remote-chat/storage.ts";
import { watchConnectionRecovery } from "./remote-chat/recovery.ts";
import { dismissConversationNotifications, watchNotifications } from "./remote-chat/notifications.ts";
import { mountRemoteChat } from "./remote-chat/ui-shell.ts";
import { createAttachmentDiskCache } from "./remote-chat/attachments-idb-cache.ts";
import { createAttachmentMount } from "./remote-chat/ui-attachments-mount.ts";
import type { AttachmentMount } from "./remote-chat/ui-attachments-mount.ts";

export function mountDesktopDrawer(element: HTMLElement, options: MountOptions): MountedRemoteChat {
  return mountRemoteChat(element, options, "desktop");
}

export function mountMobilePwa(element: HTMLElement, options: MountOptions): MountedRemoteChat {
  return mountRemoteChat(element, options, "mobile");
}

export interface RemoteChatBootstrapConfig extends Omit<MountOptions, "broker" | "localAdapter"> {
  store?: RemoteChatStore;
  databaseName?: string;
  localAdapter?: LocalDaemonHostAdapter;
  localOptions?: LocalAdapterOptions;
  remoteOptions?: AdapterOptions;
  registration?: ServiceWorkerRegistration | Promise<ServiceWorkerRegistration>;
}

export function createBrowserPushController(broker: RemoteChatBroker, registration: ServiceWorkerRegistration | Promise<ServiceWorkerRegistration>): PushController {
  return {
    async isEnabled() { return !!await (await registration).pushManager.getSubscription(); },
    async enable() {
      const key = await broker.ensureVapidKey();
      const reg = await registration;
      const subscription = await reg.pushManager.getSubscription() ?? await reg.pushManager.subscribe({
        userVisibleOnly: true, applicationServerKey: new Uint8Array(decodeBase64URL(key.vapid_public_key)),
      });
      await broker.syncPushSubscription(subscription, key);
    },
    async disable() {
      await broker.unsubscribePush();
      await (await (await registration).pushManager.getSubscription())?.unsubscribe();
    },
    async sync() {
      const subscription = await (await registration).pushManager.getSubscription();
      if (subscription) await broker.syncPushSubscription(subscription, await broker.ensureVapidKey());
    },
  };
}

const capturedPairPayloads = new WeakMap<Document, string>();

async function bootstrap(element: HTMLElement, config: RemoteChatBootstrapConfig, mode: MountedRemoteChat["mode"]): Promise<MountedRemoteChat> {
  const win = element.ownerDocument.defaultView;
  const loc = win?.location ?? element.ownerDocument.location;
  let initialPairPayload = config.initialPairPayload;
  if (initialPairPayload == null && loc?.hash?.startsWith("#pair=")) {
    initialPairPayload = loc.origin + loc.pathname + loc.hash;
    capturedPairPayloads.set(element.ownerDocument, initialPairPayload);
    win?.history?.replaceState?.(null, "", loc.pathname + loc.search);
  }
  initialPairPayload ??= capturedPairPayloads.get(element.ownerDocument);
  const store = config.store ?? new IndexedDBStore(config.databaseName);
  const broker = new RemoteChatBroker({ store });
  let mounted: MountedRemoteChat | undefined;
  let attachments: AttachmentMount | undefined;
  let destroyed = false;
  const cleanups: (() => void)[] = [];
  function destroy() {
    if (destroyed) return; destroyed = true;
    cleanups.forEach((fn) => fn()); mounted?.destroy(); attachments?.destroy(); broker.close();
    // A purge queued before cache open still needs listHosts() during initialization.
    if (!config.store) {
      if (attachments) void attachments.settled().then(() => store.close());
      else store.close();
    }
  }
  try {
    attachments = createAttachmentMount(broker, mode === "mobile" ? createAttachmentDiskCache(store, { get indexedDB() { return win?.indexedDB; } }) : undefined);
    await broker.ready;
    let local = config.localAdapter;
    if (config.capabilities?.localDaemon ?? (mode === "desktop")) {
      const status = await (local?.api ?? new LocalRemoteAPI(config.localOptions)).serveStatus();
      local ??= new LocalDaemonHostAdapter(status.host_id, config.localOptions);
      await store.putHost({ host_id: local.hostId, host_name: status.host_name, relay_url: status.relay_url, is_local: true, status: "local", last_seq: 0, updated_at: new Date().toISOString() });
      await broker.addAdapter(local);
    }
    const pushController = config.pushController ?? (mode === "mobile" && !config.swRegistrationError && typeof navigator !== "undefined" && "serviceWorker" in navigator
      ? createBrowserPushController(broker, config.registration ?? navigator.serviceWorker.ready) : undefined);
    if (mode === "mobile") cleanups.push(watchPushPrefs(broker), watchNotifications(broker));
    for (const host of await store.listHosts()) {
      if (host.is_local || host.status !== "paired") continue;
      const adapterOptions: RemoteAdapterOptions = { ...config.remoteOptions, persistHost: (record, expected, current) => store.putHostProgress(record, expected, current) };
      const adapter = new RemoteRelayHostAdapter(host, adapterOptions);
      await broker.addAdapter(adapter);
    }
    element.textContent = "";
    mounted = mountRemoteChat(element, { ...config, initialPairPayload, broker, localAdapter: local, pushController }, mode, attachments);
    const view = mounted;
    const query = new URL(element.ownerDocument.location.href).searchParams;
    const approvalsRequested = mode === "mobile" && query.get("approvals") === "1";
    if (approvalsRequested) view.openApprovals();
    let pendingConv = mode === "mobile" ? query.get("conv") || undefined : undefined;
    let focusRequested = !!pendingConv || query.get("focus") === "latest" || approvalsRequested;
    function focus() {
      if (!focusRequested || !broker.listConversations().length) return;
      const convId = pendingConv;
      // Selection emits unread synchronously; consume the request before selecting.
      focusRequested = false; pendingConv = undefined;
      if (convId) {
        void dismissConversationNotifications(convId);
        if (view.focusConversation(convId)) return;
      }
      view.focusLatestUnread();
    }
    cleanups.push(broker.subscribe(() => { if (focusRequested) focus(); }));
    const serviceWorker = element.ownerDocument.defaultView?.navigator?.serviceWorker;
    const reconnect = () => {
      for (const host of broker.listHosts()) {
        const adapter = broker.getAdapter(host.host_id);
        if (host.status !== "revoked" && adapter instanceof RemoteRelayHostAdapter) adapter.probeOrReconnect();
      }
    };
    const onMessage = (event: MessageEvent) => {
      if (event.data?.type !== "remote_focus_latest") return;
      reconnect();
      pendingConv = typeof event.data.conv_id === "string" && event.data.conv_id.length ? event.data.conv_id : undefined;
      focusRequested = true; focus();
      if (event.data.approvals === true) view.openApprovals();
    };
    cleanups.push(watchConnectionRecovery(element.ownerDocument, win, reconnect));
    serviceWorker?.addEventListener("message", onMessage);
    cleanups.push(() => serviceWorker?.removeEventListener("message", onMessage));
    if (focusRequested) focus();
    await broker.connect();
    return { ...view, get layout() { return view.layout; }, destroy };
  } catch (error) {
    destroy(); throw error;
  }
}

export function bootstrapDesktopRemoteChat(element: HTMLElement, config: RemoteChatBootstrapConfig = {}): Promise<MountedRemoteChat> {
  return bootstrap(element, config, "desktop");
}
export function bootstrapMobileRemoteChat(element: HTMLElement, config: RemoteChatBootstrapConfig = {}): Promise<MountedRemoteChat> {
  return bootstrap(element, config, "mobile");
}
