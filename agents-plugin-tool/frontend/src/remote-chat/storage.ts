import { sameHostCredentials, mergeHostProgress } from "./host-persistence.ts";
import type { ForwardDelivery } from "./forwarding.ts";
import type { HostColors } from "./host-colors.ts";
import { validHostColor } from "./host-colors.ts";
import type {
  ChatMessage, ContactSession, ConversationRecord, DevicePushPrefs, HostRecord, PendingRoomSync, TransferApprovalRecord, VapidKeyRecord, ZeroSecretBackupV1,
} from "./types.ts";

function normalizePushPrefs(prefs?: DevicePushPrefs): DevicePushPrefs {
  const mode = prefs?.preview_mode;
  return { preview_mode: mode === "sender_only" || mode === "generic" ? mode : "full" };
}

export interface EventPatch {
  hop_reset_id?: string;
  hop_reset_seq?: number;
  hop_reset_prev?: string;
  append_reply?: boolean;
  reset_hops?: boolean;
  room_manifest?: boolean;
  message?: ChatMessage;
  conversation?: ConversationRecord;
  forward_deliveries?: ForwardDelivery[];
  completed_forward_ids?: string[];
}

function manifestNewer(a: { manifest_rev?: number; updated_by_device?: string }, b: { manifest_rev?: number; updated_by_device?: string }): boolean {
  const revA = a.manifest_rev ?? 0, revB = b.manifest_rev ?? 0;
  return revA > revB || (revA === revB && (a.updated_by_device ?? "") > (b.updated_by_device ?? ""));
}

function retainPendingRoomSync(pending: PendingRoomSync[] | undefined, incoming: ConversationRecord): PendingRoomSync[] | undefined {
  if (!pending?.length) return undefined;
  const kept = pending.filter(entry => {
    const manifest = entry.envelope.manifest;
    return !manifest || manifestNewer(manifest, incoming);
  });
  return kept.length ? kept : undefined;
}

// Reply ingestion merges only its new source ID into the transaction's current
// room. Cached tab snapshots cannot restore consumed IDs or reset HOP/modes.
function replyRoom(current: ConversationRecord | undefined, patch: EventPatch): ConversationRecord | undefined {
  const reset = patch.hop_reset_id;
  const prior = current ?? patch.conversation;
  if (reset !== undefined && prior) {
    current = structuredClone(prior);
    if (mergeReset(current, reset, patch.hop_reset_seq, patch.hop_reset_prev)) current.hop_paused = false;
    if (!patch.room_manifest) patch = { ...patch, conversation: current };
  }
  if (patch.room_manifest && current?.manifest_rev && patch.conversation) {
    if (!manifestNewer(patch.conversation, current)) return current;
  }
  if (patch.room_manifest && current && patch.conversation) {
    const next = patch.conversation;
    const pending = retainPendingRoomSync(current.pending_room_sync, next);
    const merged: ConversationRecord = { ...current, conv_kind: next.conv_kind, room_title: next.room_title, members: next.members,
      fanout_mode: next.fanout_mode, manifest_rev: next.manifest_rev, updated_by_device: next.updated_by_device,
      hop_unlimited: next.hop_unlimited, hop_budget: next.hop_budget, forwarding_stopped: next.forwarding_stopped,
      hop_paused: next.fanout_mode === "daemon" && !next.hop_unlimited && !(current.forwarding_stopped && !next.forwarding_stopped) ? current.hop_paused : false,
      pending_flush_event_ids: [], forward_pending_event_ids: [], updated_at: next.updated_at };
    if (next.fanout_mode === "daemon") {
      const account = next.daemon_account_id ?? current.daemon_account_id;
      if (account) merged.daemon_account_id = account; else delete merged.daemon_account_id;
    } else {
      delete merged.daemon_account_id;
      delete merged.daemon_hop_event_ts;
    }
    if (pending) merged.pending_room_sync = pending; else delete merged.pending_room_sync;
    return merged;
  }
  if ((!patch.append_reply && !patch.reset_hops) || !current || !patch.message) return patch.conversation;
  const room = structuredClone(current);
  if (patch.append_reply && patch.message.role === "agent" && room.conv_kind === "group" && room.fanout_mode !== "daemon" && !patch.message.display_only) {
    const field = patch.message.fromFlush ? "pending_flush_event_ids" : "forward_pending_event_ids";
    room[field] = [...new Set([...(room[field] ?? []), patch.message.event_id])];
  }
  if (patch.append_reply && patch.message.display_only && room.fanout_mode === "daemon") {
    const message = patch.message;
    const token = message.hop_reset_id;
    const origin = message.host_id ?? "";
    const eventTime = Date.parse(message.ts);
    const lastTime = Date.parse(room.daemon_hop_origin_ts?.[origin] ?? "");
    let accept = false;
    let changedReset = false;
    if (token !== undefined) {
      changedReset = mergeReset(room, token, message.hop_reset_seq, message.hop_reset_prev);
      accept = token === room.daemon_hop_reset_id;
    } else {
      // Legacy events can only be ordered within their origin's clock domain.
      accept = !Number.isFinite(lastTime) || !Number.isFinite(eventTime) || eventTime >= lastTime;
    }
    if (accept) {
      room.daemon_hop_event_ts = message.ts;
      room.daemon_hop_origin_ts = { ...room.daemon_hop_origin_ts, [origin]: message.ts };
      if (message.forwarding_stopped && message.stop_reason === "hop_limit") room.hop_paused = true;
      else if (changedReset || (token === undefined && room.daemon_hop_reset_id === undefined && (message.role === "human" || !message.forwarding_stopped))) room.hop_paused = false;
    }
  }
  if (patch.reset_hops) {
    if (room.fanout_mode === "daemon" && patch.message) {
      const old = room.daemon_hop_reset_id;
      room.daemon_hop_retired_resets = [...new Set([...(room.daemon_hop_retired_resets ?? []), ...(old === undefined || old === patch.message.event_id ? [] : [old])])];
      room.daemon_hop_reset_id = patch.message.event_id;
      room.daemon_hop_reset_seq = (room.daemon_hop_reset_seq ?? 0) + 1;
      room.daemon_hop_reset_parents = old === undefined || old === patch.message.event_id ? [] : [old];
    }
    room.hop_count = 0;
    room.hop_paused = false;
    if (room.fanout_mode !== "daemon") room.hop_budget = patch.conversation?.hop_budget ?? room.hop_budget;
  }
  const nextTs = patch.conversation?.updated_at;
  if (nextTs) {
    const nextTime = Date.parse(nextTs), curTime = Date.parse(room.updated_at);
    if (!Number.isFinite(curTime) || !Number.isFinite(nextTime) || nextTime >= curTime) room.updated_at = nextTs;
  }
  return room;
}

export type ConversationMutation = (current: ConversationRecord | undefined) => ConversationRecord | undefined;

export interface RemoteChatStore {
  listTransferApprovals(): Promise<TransferApprovalRecord[]>;
  putTransferApproval(record: TransferApprovalRecord): Promise<void>;
  deleteTransferApproval(id: string): Promise<void>;
  // Synchronous mutations run on a clone inside one readwrite transaction.
  // Returning undefined leaves the row unchanged; return its committed value.
  updateConversation(id: string, mutate: ConversationMutation): Promise<ConversationRecord | undefined>;
  updateForwarding(id: string, build: (room: ConversationRecord) => EventPatch | undefined): Promise<EventPatch | undefined>;
  listForwardDeliveries(): Promise<ForwardDelivery[]>;
  putForwardDelivery(delivery: ForwardDelivery): Promise<void>;
  deleteForwardDelivery(id: string): Promise<void>;
  getPushPrefs(): Promise<DevicePushPrefs>;
  putPushPrefs(prefs: DevicePushPrefs): Promise<void>;
  getHostColors(): Promise<HostColors>;
  putHostColors(colors: HostColors): Promise<void>;
  listHosts(): Promise<HostRecord[]>;
  getHost(id: string): Promise<HostRecord | undefined>;
  putHost(host: HostRecord): Promise<void>;
  putHostProgress(host: HostRecord, expected: HostRecord, current?: () => boolean): Promise<boolean>;
  deleteHost(id: string): Promise<void>;
  listContacts(hostId?: string): Promise<ContactSession[]>;
  putContact(contact: ContactSession): Promise<void>;
  deleteContact(hostId: string, sessionId: string): Promise<void>;
  listConversations(): Promise<ConversationRecord[]>;
  getConversation(id: string): Promise<ConversationRecord | undefined>;
  putConversation(conversation: ConversationRecord): Promise<void>;
  deleteConversation(id: string): Promise<void>;
  listMessages(convId?: string): Promise<ChatMessage[]>;
  getMessage(eventId: string): Promise<ChatMessage | undefined>;
  putMessage(message: ChatMessage): Promise<void>;
  deleteMessage(eventId: string): Promise<void>;
  hasSeen(eventId: string): Promise<boolean>;
  markSeen(eventId: string): Promise<void>;
  listSeenEvents(): Promise<string[]>;
  // A replay marker commits with its timeline/room changes, before transport ACK.
  commitEvent(eventId: string, patch: EventPatch): Promise<boolean>;
  getVapidKey(): Promise<VapidKeyRecord | undefined>;
  putVapidKey(key: VapidKeyRecord): Promise<void>;
  close(): void;
}

export function contactKey(hostId: string, sessionId: string): string {
  return JSON.stringify([hostId, sessionId]);
}

function chronological(a: ChatMessage, b: ChatMessage): number {
  return Date.parse(a.ts) - Date.parse(b.ts) || a.event_id.localeCompare(b.event_id);
}

export class MemoryStore implements RemoteChatStore {
  private transfers = new Map<string, TransferApprovalRecord>();
  async listTransferApprovals(): Promise<TransferApprovalRecord[]> { return structuredClone([...this.transfers.values()]); }
  async putTransferApproval(record: TransferApprovalRecord): Promise<void> { this.transfers.set(record.id, structuredClone(record)); }
  async deleteTransferApproval(id: string): Promise<void> { this.transfers.delete(id); }
  async updateConversation(id: string, mutate: ConversationMutation): Promise<ConversationRecord | undefined> {
    const current = structuredClone(this.conversations.get(id));
    const next = mutate(current);
    if (next) this.conversations.set(id, structuredClone(next));
    return structuredClone(this.conversations.get(id));
  }
  async updateForwarding(id: string, build: (room: ConversationRecord) => EventPatch | undefined): Promise<EventPatch | undefined> {
    const room = structuredClone(this.conversations.get(id));
    const patch = room && build(room);
    if (!patch) return undefined;
    if (patch.conversation) this.conversations.set(id, structuredClone(patch.conversation));
    if (patch.message) this.messages.set(patch.message.event_id, structuredClone(patch.message));
    for (const row of patch.forward_deliveries ?? []) this.deliveries.set(row.id, structuredClone(row));
    return patch;
  }
  private deliveries = new Map<string, ForwardDelivery>();
  async listForwardDeliveries(): Promise<ForwardDelivery[]> { return structuredClone([...this.deliveries.values()]); }
  async putForwardDelivery(delivery: ForwardDelivery): Promise<void> { this.deliveries.set(delivery.id, structuredClone(delivery)); }
  async deleteForwardDelivery(id: string): Promise<void> { this.deliveries.delete(id); }
  private pushPrefs: DevicePushPrefs = { preview_mode: "full" };
  async getPushPrefs(): Promise<DevicePushPrefs> { return normalizePushPrefs(this.pushPrefs); }
  async putPushPrefs(prefs: DevicePushPrefs): Promise<void> { this.pushPrefs = normalizePushPrefs(prefs); }
  private colors: HostColors = {};
  async getHostColors(): Promise<HostColors> { return structuredClone(this.colors); }
  async putHostColors(colors: HostColors): Promise<void> { this.colors = structuredClone(colors); }
  private hosts = new Map<string, HostRecord>();
  private contacts = new Map<string, ContactSession>();
  private conversations = new Map<string, ConversationRecord>();
  private messages = new Map<string, ChatMessage>();
  private seen = new Set<string>();
  private vapid: VapidKeyRecord | undefined;

  async listHosts(): Promise<HostRecord[]> { return structuredClone([...this.hosts.values()]); }
  async getHost(id: string): Promise<HostRecord | undefined> { return structuredClone(this.hosts.get(id)); }
  async putHost(host: HostRecord): Promise<void> { this.hosts.set(host.host_id, structuredClone(host)); }
  async putHostProgress(host: HostRecord, expected: HostRecord, active: () => boolean = () => true): Promise<boolean> {
    const current = this.hosts.get(host.host_id);
    if (!active() || !sameHostCredentials(current, expected)) return false;
    this.hosts.set(host.host_id, structuredClone(mergeHostProgress(current!, host)));
    return true;
  }
  async deleteHost(id: string): Promise<void> { this.hosts.delete(id); }
  async listContacts(hostId?: string): Promise<ContactSession[]> {
    return structuredClone([...this.contacts.values()].filter((c) => hostId === undefined || c.host_id === hostId));
  }
  async putContact(contact: ContactSession): Promise<void> {
    this.contacts.set(contactKey(contact.host_id, contact.session_reply_id), structuredClone(contact));
  }
  async deleteContact(hostId: string, sessionId: string): Promise<void> { this.contacts.delete(contactKey(hostId, sessionId)); }
  async listConversations(): Promise<ConversationRecord[]> { return structuredClone([...this.conversations.values()]); }
  async getConversation(id: string): Promise<ConversationRecord | undefined> { return structuredClone(this.conversations.get(id)); }
  async putConversation(conversation: ConversationRecord): Promise<void> { this.conversations.set(conversation.conv_id, structuredClone(conversation)); }
  async deleteConversation(id: string): Promise<void> { this.conversations.delete(id); }
  async listMessages(convId?: string): Promise<ChatMessage[]> {
    return structuredClone([...this.messages.values()].filter((m) => convId === undefined || m.conv_id === convId).sort(chronological));
  }
  async getMessage(eventId: string): Promise<ChatMessage | undefined> { return structuredClone(this.messages.get(eventId)); }
  async putMessage(message: ChatMessage): Promise<void> { this.messages.set(message.event_id, structuredClone(message)); }
  async deleteMessage(eventId: string): Promise<void> { this.messages.delete(eventId); }
  async hasSeen(eventId: string): Promise<boolean> { return this.seen.has(eventId); }
  async markSeen(eventId: string): Promise<void> { this.seen.add(eventId); }
  async listSeenEvents(): Promise<string[]> { return [...this.seen]; }
  async commitEvent(eventId: string, patch: EventPatch): Promise<boolean> {
    if (this.seen.has(eventId)) return false;
    const deliveries = structuredClone(patch.forward_deliveries ?? []);
    const message = patch.message ? structuredClone(patch.message) : undefined;
    const conversation = patch.conversation ? structuredClone(replyRoom(this.conversations.get(patch.conversation.conv_id), patch)) : undefined;
    if (message) this.messages.set(message.event_id, message);
    if (conversation) this.conversations.set(conversation.conv_id, conversation);
    for (const row of deliveries) this.deliveries.set(row.id, row);
    for (const id of patch.completed_forward_ids ?? []) this.deliveries.delete(id);
    this.seen.add(eventId);
    return true;
  }
  async getVapidKey(): Promise<VapidKeyRecord | undefined> { return structuredClone(this.vapid); }
  async putVapidKey(key: VapidKeyRecord): Promise<void> { this.vapid = structuredClone(key); }
  close(): void {}
}

type Table = "hosts" | "contacts" | "conversations" | "messages" | "seen_events" | "vapid";

// Small mutable metadata and queried message history use keyed IndexedDB rows.
// The database handle stays open; each change writes only its affected records.
export class IndexedDBStore implements RemoteChatStore {
  private database: Promise<IDBDatabase>;

  constructor(name = "ws-remote-chat", factory: IDBFactory = indexedDB) {
    this.database = new Promise((resolve, reject) => {
      const request = factory.open(name, 1);
      request.onupgradeneeded = () => {
        const db = request.result;
        db.createObjectStore("hosts", { keyPath: "host_id" });
        db.createObjectStore("contacts", { keyPath: ["host_id", "session_reply_id"] }).createIndex("host", "host_id");
        db.createObjectStore("conversations", { keyPath: "conv_id" });
        db.createObjectStore("messages", { keyPath: "event_id" }).createIndex("conversation", "conv_id");
        db.createObjectStore("seen_events");
        db.createObjectStore("vapid", { keyPath: "id" });
      };
      request.onsuccess = () => {
        const db = request.result;
        db.onversionchange = () => db.close();
        resolve(db);
      };
      request.onerror = () => reject(request.error);
    });
  }

  private async read<T>(table: Table, request: (store: IDBObjectStore) => IDBRequest<T>): Promise<T> {
    const db = await this.database;
    return new Promise((resolve, reject) => {
      const tx = db.transaction(table, "readonly");
      const req = request(tx.objectStore(table));
      tx.oncomplete = () => resolve(req.result);
      tx.onabort = () => reject(tx.error ?? req.error ?? new Error("Storage read aborted"));
      tx.onerror = () => reject(tx.error ?? req.error);
    });
  }

  private async write(table: Table, run: (store: IDBObjectStore) => void): Promise<void> {
    const db = await this.database;
    return new Promise((resolve, reject) => {
      const tx = db.transaction(table, "readwrite");
      run(tx.objectStore(table));
      tx.oncomplete = () => resolve();
      tx.onabort = () => reject(tx.error ?? new Error("Storage write aborted"));
      tx.onerror = () => reject(tx.error);
    });
  }

  async updateConversation(id: string, mutate: ConversationMutation): Promise<ConversationRecord | undefined> {
    const db = await this.database;
    return new Promise((resolve, reject) => {
      const tx = db.transaction("conversations", "readwrite");
      const rooms = tx.objectStore("conversations");
      const request = rooms.get(id);
      let committed: ConversationRecord | undefined;
      let failed = false, failure: unknown;
      request.onsuccess = () => {
        try {
          committed = structuredClone(request.result);
          const next = mutate(request.result);
          if (next) committed = structuredClone(next);
          if (next) rooms.put(next);
        } catch (error) {
          // No writes precede the synchronous mutation, so a rejected guard
          // leaves this read-only transaction body unchanged.
          failed = true; failure = error;
        }
      };
      tx.oncomplete = () => failed ? reject(failure) : resolve(structuredClone(committed));
      tx.onabort = () => reject(tx.error ?? new Error("Conversation update aborted"));
      tx.onerror = () => reject(tx.error);
    });
  }

  // Claim pending source IDs and increment HOP in the same serialized transaction.
  // No Web Locks dependency: this also arbitrates separate tabs on older browsers.
  async updateForwarding(id: string, build: (room: ConversationRecord) => EventPatch | undefined): Promise<EventPatch | undefined> {
    const db = await this.database;
    return new Promise((resolve, reject) => {
      const tx = db.transaction(["conversations", "messages", "vapid"], "readwrite");
      let patch: EventPatch | undefined;
      const rooms = tx.objectStore("conversations");
      const request = rooms.get(id);
      request.onsuccess = () => {
        if (!request.result) return;
        patch = build(request.result);
        if (!patch) return;
        if (patch.conversation) rooms.put(patch.conversation);
        if (patch.message) tx.objectStore("messages").put(patch.message);
        for (const delivery of patch.forward_deliveries ?? []) tx.objectStore("vapid").put({ id: "forward:" + delivery.id, delivery });
      };
      tx.oncomplete = () => resolve(patch);
      tx.onabort = () => reject(tx.error ?? new Error("Forward claim aborted"));
      tx.onerror = () => reject(tx.error);
    });
  }
  async listForwardDeliveries(): Promise<ForwardDelivery[]> {
    const rows = await this.read<Array<{ id: string; delivery?: ForwardDelivery }>>("vapid", s => s.getAll());
    return rows.flatMap(row => row.id.startsWith("forward:") && row.delivery ? [row.delivery] : []);
  }
  putForwardDelivery(delivery: ForwardDelivery): Promise<void> {
    return this.write("vapid", s => { s.put({ id: "forward:" + delivery.id, delivery }); });
  }
  deleteForwardDelivery(id: string): Promise<void> { return this.write("vapid", s => { s.delete("forward:" + id); }); }
  async listTransferApprovals(): Promise<TransferApprovalRecord[]> {
    const rows = await this.read<Array<{ id: string; transfer?: TransferApprovalRecord }>>("vapid", s => s.getAll());
    return rows.flatMap(row => row.id.startsWith("transfer:") && row.transfer ? [row.transfer] : []);
  }
  putTransferApproval(record: TransferApprovalRecord): Promise<void> {
    return this.write("vapid", s => { s.put({ id: record.id, transfer: record }); });
  }
  deleteTransferApproval(id: string): Promise<void> { return this.write("vapid", s => { s.delete(id); }); }
  // Keep schema v1: older clients only access the "device" key in this id-keyed
  // auxiliary store and preserve all other rows when updating their VAPID key.
  async getPushPrefs(): Promise<DevicePushPrefs> {
    const row = await this.read<DevicePushPrefs | undefined>("vapid", s => s.get("prefs:push"));
    return normalizePushPrefs(row);
  }
  putPushPrefs(prefs: DevicePushPrefs): Promise<void> {
    return this.write("vapid", s => { s.put({ id: "prefs:push", ...normalizePushPrefs(prefs) }); });
  }
  async getHostColors(): Promise<HostColors> {
    const row = await this.read<{ id: string; colors: HostColors } | undefined>("vapid", s => s.get("prefs:host-colors"));
    return row?.colors ?? {};
  }
  putHostColors(colors: HostColors): Promise<void> { return this.write("vapid", s => { s.put({ id: "prefs:host-colors", colors }); }); }
  listHosts(): Promise<HostRecord[]> { return this.read("hosts", (s) => s.getAll()); }
  getHost(id: string): Promise<HostRecord | undefined> { return this.read("hosts", (s) => s.get(id)); }
  putHost(host: HostRecord): Promise<void> { return this.write("hosts", (s) => { s.put(host); }); }
  async putHostProgress(host: HostRecord, expected: HostRecord, active: () => boolean = () => true): Promise<boolean> {
    const db = await this.database;
    return new Promise((resolve, reject) => {
      // Read and conditional write share the transaction with credential replacement.
      const tx = db.transaction("hosts", "readwrite"), hosts = tx.objectStore("hosts");
      const request = hosts.get(host.host_id);
      let applied = false;
      request.onsuccess = () => {
        if (!active() || !sameHostCredentials(request.result, expected)) return;
        hosts.put(mergeHostProgress(request.result, host)); applied = true;
      };
      tx.oncomplete = () => resolve(applied);
      tx.onabort = () => reject(tx.error ?? new Error("Host progress update aborted"));
      tx.onerror = () => reject(tx.error);
    });
  }
  deleteHost(id: string): Promise<void> { return this.write("hosts", (s) => { s.delete(id); }); }
  listContacts(hostId?: string): Promise<ContactSession[]> {
    return this.read("contacts", (s) => hostId === undefined ? s.getAll() : s.index("host").getAll(hostId));
  }
  putContact(contact: ContactSession): Promise<void> { return this.write("contacts", (s) => { s.put(contact); }); }
  deleteContact(hostId: string, sessionId: string): Promise<void> { return this.write("contacts", (s) => { s.delete([hostId, sessionId]); }); }
  listConversations(): Promise<ConversationRecord[]> { return this.read("conversations", (s) => s.getAll()); }
  getConversation(id: string): Promise<ConversationRecord | undefined> { return this.read("conversations", (s) => s.get(id)); }
  putConversation(conversation: ConversationRecord): Promise<void> { return this.write("conversations", (s) => { s.put(conversation); }); }
  deleteConversation(id: string): Promise<void> { return this.write("conversations", (s) => { s.delete(id); }); }
  async listMessages(convId?: string): Promise<ChatMessage[]> {
    const rows = await this.read<ChatMessage[]>("messages", (s) => convId === undefined ? s.getAll() : s.index("conversation").getAll(convId));
    return rows.sort(chronological);
  }
  getMessage(eventId: string): Promise<ChatMessage | undefined> { return this.read("messages", (s) => s.get(eventId)); }
  putMessage(message: ChatMessage): Promise<void> { return this.write("messages", (s) => { s.put(message); }); }
  deleteMessage(eventId: string): Promise<void> { return this.write("messages", (s) => { s.delete(eventId); }); }
  async hasSeen(eventId: string): Promise<boolean> { return (await this.read("seen_events", (s) => s.getKey(eventId))) !== undefined; }
  markSeen(eventId: string): Promise<void> { return this.write("seen_events", (s) => { s.put(true, eventId); }); }
  async listSeenEvents(): Promise<string[]> { return (await this.read("seen_events", (s) => s.getAllKeys())).map(String); }
  async commitEvent(eventId: string, patch: EventPatch): Promise<boolean> {
    const db = await this.database;
    return new Promise((resolve, reject) => {
      const tx = db.transaction(["seen_events", "messages", "conversations", "vapid"], "readwrite");
      let inserted = false;
      const seen = tx.objectStore("seen_events");
      const request = seen.getKey(eventId);
      request.onsuccess = () => {
        if (request.result !== undefined) return;
        for (const delivery of patch.forward_deliveries ?? []) tx.objectStore("vapid").put({ id: "forward:" + delivery.id, delivery });
        for (const id of patch.completed_forward_ids ?? []) tx.objectStore("vapid").delete("forward:" + id);
        if (patch.message) tx.objectStore("messages").put(patch.message);
        if (patch.conversation) {
          const rooms = tx.objectStore("conversations");
          const current = rooms.get(patch.conversation.conv_id);
          current.onsuccess = () => { rooms.put(replyRoom(current.result, patch)!); };
        }
        seen.put(true, eventId);
        inserted = true;
      };
      tx.oncomplete = () => resolve(inserted);
      tx.onabort = () => reject(tx.error ?? new Error("Event commit aborted"));
      tx.onerror = () => reject(tx.error);
    });
  }
  getVapidKey(): Promise<VapidKeyRecord | undefined> { return this.read("vapid", (s) => s.get("device")); }
  putVapidKey(key: VapidKeyRecord): Promise<void> { return this.write("vapid", (s) => { s.put(key); }); }
  close(): void { void this.database.then((db) => db.close()); }
}

export async function exportZeroSecretBackup(store: RemoteChatStore, now = new Date()): Promise<ZeroSecretBackupV1> {
  const [hosts, contacts, conversations, messages, seen_events] = await Promise.all([
    store.listHosts(), store.listContacts(), store.listConversations(), store.listMessages(), store.listSeenEvents(),
  ]);
  // Allowlist metadata: future credential fields must never join a backup by spread.
  return {
    v: 1, exported_at: now.toISOString(), host_colors: Object.fromEntries(Object.entries(await store.getHostColors()).filter(([, color]) => validHostColor(color))),
    hosts: hosts.map((h) => ({ host_id: h.host_id, host_name: h.host_name, relay_url: h.relay_url, is_local: h.is_local, updated_at: h.updated_at,
      ...(h.account_id === undefined ? {} : { account_id: h.account_id }), ...(h.grant_id === undefined ? {} : { grant_id: h.grant_id }) })),
    contacts: contacts.map((c) => ({
      host_id: c.host_id, session_reply_id: c.session_reply_id, session_label: c.session_label, dir_name: c.dir_name,
      branch_name: c.branch_name, harness: c.harness, hosted: c.hosted, binding_mode: c.binding_mode,
      delivery_mode: c.delivery_mode, turn_state: c.turn_state, status: c.status, updated_at: c.updated_at,
      ...(c.subagent_count === undefined ? {} : { subagent_count: c.subagent_count }),
      ...(c.background_task_count === undefined ? {} : { background_task_count: c.background_task_count }),
    })),
    conversations: conversations.map((c) => ({
      ...(c.push_muted === undefined ? {} : { push_muted: c.push_muted }),
      conv_id: c.conv_id, conv_kind: c.conv_kind, room_title: c.room_title,
      members: c.members.map((m) => ({ host_id: m.host_id, session_reply_id: m.session_reply_id, muted: m.muted, ...(m.label === undefined ? {} : { label: m.label }) })),
      ...(c.fanout_mode === undefined ? {} : { fanout_mode: c.fanout_mode }),
      ...(c.manifest_rev === undefined ? {} : { manifest_rev: c.manifest_rev }),
      ...(c.updated_by_device === undefined ? {} : { updated_by_device: c.updated_by_device }),
      ...(c.daemon_account_id === undefined ? {} : { daemon_account_id: c.daemon_account_id }),
      ...(c.auto_flush_preference === undefined ? {} : { auto_flush_preference: c.auto_flush_preference }),
      ...(c.hop_unlimited === undefined ? {} : { hop_unlimited: c.hop_unlimited }),
      ...(c.forwarding_stopped === undefined ? {} : { forwarding_stopped: c.forwarding_stopped }),
      hop_count: c.hop_count, hop_budget: c.hop_budget, hop_paused: c.hop_paused, muted: c.muted, auto_flush: c.auto_flush,
      pending_flush_event_ids: [...c.pending_flush_event_ids], created_at: c.created_at, updated_at: c.updated_at,
    })),
    messages: messages.map((m) => ({
      event_id: m.event_id, conv_id: m.conv_id, role: m.role, text: m.text, ts: m.ts, updated_at: m.updated_at,
      host_id: m.host_id, session_reply_id: m.session_reply_id, fromFlush: m.fromFlush,
      forwarded_event_ids: m.forwarded_event_ids ? [...m.forwarded_event_ids] : undefined,
      ...(m.origin_event_id === undefined ? {} : { origin_event_id: m.origin_event_id }),
      ...(m.display_only === undefined ? {} : { display_only: m.display_only }),
      ...(m.sender_label === undefined ? {} : { sender_label: m.sender_label }),
      ...(m.forwarding_stopped === undefined ? {} : { forwarding_stopped: m.forwarding_stopped }),
      ...(m.stop_reason === undefined ? {} : { stop_reason: m.stop_reason }),
      ...(m.skipped_hosts === undefined ? {} : { skipped_hosts: [...m.skipped_hosts] }),
      ...(m.marker === undefined ? {} : { marker: m.marker }),
      receipts: m.receipts.map((r) => ({ host_id: r.host_id, session_reply_id: r.session_reply_id, status: r.status, reason: r.reason, updated_at: r.updated_at })),
    })),
    seen_events,
  };
}

export async function importZeroSecretBackup(store: RemoteChatStore, backup: ZeroSecretBackupV1): Promise<void> {
  if (backup.v !== 1 || !Array.isArray(backup.hosts) || !Array.isArray(backup.contacts) || !Array.isArray(backup.conversations) || !Array.isArray(backup.messages) || !Array.isArray(backup.seen_events)) {
    throw new Error("Unsupported remote chat backup");
  }
  const colors = await store.getHostColors();
  for (const [id, color] of Object.entries(backup.host_colors ?? {})) {
    if (!Object.hasOwn(colors, id) && validHostColor(color)) Object.defineProperty(colors, id, { value: color, enumerable: true, writable: true, configurable: true });
  }
  await store.putHostColors(colors);
  for (const host of backup.hosts) {
    if (!await store.getHost(host.host_id)) {
      // Imported records always require pairing on this device; metadata confers no trust.
      await store.putHost({ host_id: host.host_id, host_name: host.host_name, relay_url: host.relay_url,
        is_local: false, status: "unpaired", last_seq: 0, updated_at: host.updated_at,
        ...(typeof host.account_id === "string" ? { account_id: host.account_id } : {}),
        ...(typeof host.grant_id === "string" ? { grant_id: host.grant_id } : {}) });
    }
  }
  const contacts = new Map((await store.listContacts()).map((c) => [contactKey(c.host_id, c.session_reply_id), c]));
  for (const contact of backup.contacts) {
    if (!contacts.has(contactKey(contact.host_id, contact.session_reply_id))) await store.putContact(contact);
  }
  for (const conversation of backup.conversations) {
    // Check absence and create atomically: an import cannot replace a room
    // another tab created while backup metadata was being restored.
    await store.updateConversation(conversation.conv_id, current => current ? undefined :
      { ...conversation, hop_paused: true, pending_flush_event_ids: [], ...(conversation.forward_pending_event_ids === undefined ? {} : { forward_pending_event_ids: [] }) });
  }
  for (const message of backup.messages) {
    const local = await store.getMessage(message.event_id);
    if (!local || local.updated_at < message.updated_at) {
      // Imported backups are untrusted: discard CEKs even if a hand-edited
      // backup injects descriptors into a newer message.
      const { attachments: _attachments, ...safe } = message;
      await store.putMessage(safe);
    }
    await store.markSeen(message.event_id);
    if (message.origin_event_id) await store.markSeen(message.origin_event_id);
  }
  for (const id of backup.seen_events) await store.markSeen(id);
}

// Reset identity establishes equality; predecessor identity establishes causality.
// The high-water sequence authors future resets. Causal siblings use immutable
// token control-sequence and token order, never mutable host-local counters.
function mergeReset(room: ConversationRecord, token: string, seq?: number, prev?: string): boolean {
  const active = room.daemon_hop_reset_id;
  const retired = room.daemon_hop_retired_resets ?? [];
  const parents = room.daemon_hop_reset_parents ?? [];
  const predecessor = prev === undefined || prev === token ? [] : [prev];
  if (token === active) {
    if (seq !== undefined) {
      room.daemon_hop_reset_seq = Math.max(room.daemon_hop_reset_seq ?? 0, seq);
    }
    room.daemon_hop_reset_parents = [...new Set([...parents, ...predecessor])].sort();
    room.daemon_hop_retired_resets = [...new Set([...retired.filter(id => id !== token), ...predecessor])].sort();
    return false;
  }
  const sibling = prev !== undefined && parents.includes(prev);
  // Losing siblings can be observed again with higher counters on other hosts.
  // Their identity stays retired while their counter still advances the watermark.
  if (sibling && seq !== undefined) room.daemon_hop_reset_seq = Math.max(room.daemon_hop_reset_seq ?? 0, seq);
  if (retired.includes(token)) return false;
  const currentSeq = room.daemon_hop_reset_seq;
  const newer = active === undefined || (prev !== undefined && prev === active)
    || (sibling ? newerSiblingToken(token, active ?? "") : seq !== undefined
      ? seq > (currentSeq ?? -1) || (seq === currentSeq && token > (active ?? ""))
      : currentSeq === undefined);
  if (!newer) {
    if (sibling) room.daemon_hop_retired_resets = [...new Set([...retired, token])].sort();
    return false;
  }
  room.daemon_hop_retired_resets = [...new Set([...retired,
    ...(active === undefined || active === token ? [] : [active]), ...predecessor])].sort();
  room.daemon_hop_reset_id = token;
  room.daemon_hop_reset_parents = predecessor;
  if (seq !== undefined) room.daemon_hop_reset_seq = Math.max(currentSeq ?? 0, seq);
  return true;
}

// Match Go's positive base-10 int64 :rs: suffix parsing, including optional sign.
// The absent/invalid suffix is an unordered token and has immutable key zero.
function tokenControlSeq(token: string): bigint {
  const at = token.lastIndexOf(":rs:"), suffix = at < 0 ? "" : token.slice(at + 4);
  if (!/^[+-]?[0-9]+$/.test(suffix)) return 0n;
  const n = BigInt(suffix);
  return n > 0n && n <= 9223372036854775807n ? n : 0n;
}
function newerSiblingToken(token: string, active: string): boolean {
  const incoming = tokenControlSeq(token), current = tokenControlSeq(active);
  return incoming > current || (incoming === current && token > active);
}
