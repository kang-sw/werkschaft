import type { RemoteChatBroker } from "./broker.ts";

export interface NotificationEnvironment {
  registration?: () => Promise<{ getNotifications?: (options?: GetNotificationOptions) => Promise<(Pick<Notification, "close"> & Partial<Pick<Notification, "tag">>)[]> } | undefined>;
  navigator?: {
    setAppBadge?: (count: number) => Promise<void> | void;
    clearAppBadge?: () => Promise<void> | void;
  };
}

async function closeNotifications(convId: string, env?: NotificationEnvironment, isRead = () => true): Promise<void> {
  try {
    const reg = await (env ? env.registration?.() : globalThis.navigator?.serviceWorker?.ready);
    const notifications = await reg?.getNotifications?.({ tag: "ws-conv:" + convId });
    // Registration readiness may outlive replay or a new unread event.
    if (!isRead()) return;
    for (const notification of notifications ?? []) {
      try { notification.close(); } catch { /* Notification APIs are best effort. */ }
    }
  } catch { /* Missing or denied Service Worker APIs leave notifications alone. */ }
}

export function dismissConversationNotifications(convId: string, env?: NotificationEnvironment): Promise<void> {
  return closeNotifications(convId, env);
}

export async function syncAppBadge(unreadConversations: number, env?: NotificationEnvironment): Promise<void> {
  try {
    const nav = env ? env.navigator : globalThis.navigator;
    if (unreadConversations > 0) await nav?.setAppBadge?.(unreadConversations);
    else if (nav?.clearAppBadge) await nav.clearAppBadge();
    else await nav?.setAppBadge?.(0);
  } catch { /* Badging is optional, including when permission is denied. */ }
}

export async function sweepReadNotifications(convIds: Iterable<string>, isRead: (convId: string) => boolean, env?: NotificationEnvironment): Promise<void> {
  await Promise.all([...convIds].filter(isRead).map(id => closeNotifications(id, env, () => isRead(id))));
}

export function watchNotifications(broker: RemoteChatBroker, env?: NotificationEnvironment): () => void {
  const hosts = new Map<string, "pending" | "replayed">();
  let replayCompleted = false, stopped = false;
  for (const host of broker.listHosts()) {
    const adapter = broker.getAdapter(host.host_id);
    if (adapter?.isLocal === false && adapter.connectionState === "connected") hosts.set(host.host_id, "pending");
  }
  const canBadge = () => !stopped && replayCompleted && ![...hosts.values()].includes("pending");
  function badgeCount() {
    return new Set([...broker.listConversations().filter(room => broker.getUnreadCount(room.conv_id) > 0).map(room => room.conv_id),
      ...broker.approvals.list().filter(row => row.status === "pending_approval").map(row => row.request?.conv_id ?? "")]).size;
  }
  function badge() {
    if (canBadge()) void syncAppBadge(badgeCount(), env);
  }
  let approvalTail = Promise.resolve();
  function approvalChanged() {
    approvalTail = approvalTail.then(async () => {
      if (stopped) return;
      const records = broker.approvals.list();
      const resolved = new Set(records.filter(row => row.status !== "pending_approval" && row.request).map(row => row.request!.conv_id));
      if (!resolved.size) return;
      try {
        const reg = await (env ? env.registration?.() : globalThis.navigator?.serviceWorker?.ready);
        for (const id of resolved) {
          const notices = await reg?.getNotifications?.({ tag: "ws-approval:" + id });
          if (stopped) return;
          if (broker.approvals.list().some(row => row.request?.conv_id === id && row.status === "pending_approval")) continue;
          for (const notice of notices ?? []) notice.close();
        }
        const remaining = await reg?.getNotifications?.();
        if (!stopped) await syncAppBadge(Math.max(badgeCount(), (remaining ?? []).filter(n =>
          n.tag?.startsWith("ws-conv:") || n.tag?.startsWith("ws-approval:")).length), env);
      } catch { /* Notification APIs are optional. */ }
    });
  }
  const stopApprovals = broker.approvals.subscribe(approvalChanged);
  void broker.approvals.ready.then(approvalChanged);
  const stop = broker.subscribe(change => {
    if (change.type === "unread") {
      if (change.count === 0) void dismissConversationNotifications(change.convId, env);
      badge();
    }
    if (change.type !== "adapter" || broker.getAdapter(change.hostId)?.isLocal !== false) return;
    if (change.event.type === "state") {
      if (change.event.state === "connected") hosts.set(change.hostId, "pending");
      else hosts.delete(change.hostId);
    }
    if (change.event.type === "flush_complete") {
      hosts.set(change.hostId, "replayed"); replayCompleted = true;
      const isRead = (id: string) => !stopped && broker.getUnreadCount(id) === 0
        && !broker.getConversation(id)?.members.some(member => hosts.get(member.host_id) === "pending");
      const ids = broker.listConversations().filter(room => room.members.some(member => member.host_id === change.hostId)).map(room => room.conv_id);
      void sweepReadNotifications(ids, isRead, env);
      badge();
    }
  });
  return () => { stopped = true; stop(); stopApprovals(); };
}
