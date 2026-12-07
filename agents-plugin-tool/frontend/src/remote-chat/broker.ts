import { prepareConversationMembers } from "./broker-members.ts";
import { connectAccountHost } from "./account-runtime.ts";
import { AccountService } from "./account-service.ts";
import type { AccountStore } from "./account-storage.ts";
import type { AdapterEvent, HostAdapter } from "./adapters.ts";
import { ensureDeviceVapidKey, syncRemotePushSubscription, unsubscribeRemotePush } from "./broker-push.ts";
import { RoomSync } from "./room-sync.ts";
import type { RoomFanoutEligibility } from "./room-sync.ts";
import { mergeTurnStatusContact } from "./broker-turn.ts";
import { claimForwardWave } from "./forwarding-claim.ts";
import { forwardDeliveryId, messageEnvelope, retryForwardDeliveries, sanitizeAttribution, setUnlimitedForwarding, setAutoFlushPreference } from "./forwarding.ts";
import { validHostColor } from "./host-colors.ts";
import type { HostColors } from "./host-colors.ts";
import { parseMeshNotice } from "./mesh-notice.ts";
import type { MeshNotice } from "./mesh-notice.ts";
import { contactKey } from "./storage.ts";
import type { RemoteChatStore } from "./storage.ts";
import type {
  ChatMessage, ContactSession, ConversationRecord, DragPayload, FanoutMode, HostRecord, MemberReceipt, MemberRef,
  MessageEnvelope, ReceiptEnvelope, SessionDirectoryEntry, VapidKeyRecord,
} from "./types.ts";

export { sanitizeAttribution } from "./forwarding.ts";

export interface BrokerClock {
  now(): number;
  setTimeout(callback: () => void, delay: number): unknown;
  clearTimeout(handle: unknown): void;
}

export interface BrokerOptions {
  store: RemoteChatStore;
  accountStore?: AccountStore;
  accountFetch?: typeof globalThis.fetch;
  debounceMs?: number;
  maxWaitMs?: number;
  maxHops?: number;
  clock?: BrokerClock;
  newId?: () => string;
}

export type BrokerChange =
  | { type: "room_capability"; hostId: string; daemon_room_fanout: boolean }
  | { type: "message"; message: ChatMessage }
  | { type: "conversation"; conversation: ConversationRecord }
  | { type: "directory"; hostId: string; contacts: ContactSession[] }
  | { type: "mesh_notice"; hostId: string; notice: MeshNotice }
  | { type: "host"; host: HostRecord }
  | { type: "adapter"; hostId: string; event: AdapterEvent }
  | { type: "error"; error: unknown }
  | { type: "reload" }
  | { type: "unread"; convId: string; count: number; total: number };

export interface ConversationView extends ConversationRecord {
  section: "active" | "archived_stopped";
  read_only: boolean;
}

interface Wave {
  eventIds: string[];
  startedAt: number;
  capTimer?: unknown;
  debounceTimer?: unknown;
}

const defaultClock: BrokerClock = {
  now: () => Date.now(),
  setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
  clearTimeout: (id) => globalThis.clearTimeout(id as number),
};

function sameMember(a: MemberRef, b: MemberRef): boolean {
  return a.host_id === b.host_id && a.session_reply_id === b.session_reply_id;
}

export class RemoteChatBroker {
  readonly store: RemoteChatStore;
  readonly ready: Promise<void>;
  readonly accounts: AccountService;
  private roomSync: RoomSync;
  private clock: BrokerClock;
  private debounceMs: number;
  private maxWaitMs: number;
  private maxHops: number;
  private newId: () => string;
  private colors: HostColors = {};
  private hosts = new Map<string, HostRecord>();
  private contacts = new Map<string, ContactSession>();
  private conversations = new Map<string, ConversationRecord>();
  private adapters = new Map<string, HostAdapter>();
  private unsubscribe = new Map<string, () => void>();
  private observers = new Set<(change: BrokerChange) => void>();
  private waves = new Map<string, Wave>();
  private flushingHosts = new Set<string>();
  private directoryHosts = new Set<string>();
  private tail: Promise<unknown> = Promise.resolve();
  private closed = false;
  private forwardingStops = new Set<string>();
  private retryTimer?: unknown;
  private unread = new Map<string, number>();
  private activeConversation: string | undefined;

  constructor(options: BrokerOptions) {
    this.store = options.store;
    this.accounts = new AccountService({ hosts: options.store, accounts: options.accountStore, fetch: options.accountFetch,
      onHostChanged: (host) => connectAccountHost(this, host) });
    this.clock = options.clock ?? defaultClock;
    this.debounceMs = Math.max(0, options.debounceMs ?? 1500);
    this.maxWaitMs = Math.min(15000, Math.max(0, options.maxWaitMs ?? 15000));
    this.maxHops = Math.max(1, Math.floor(options.maxHops ?? 4));
    this.newId = options.newId ?? (() => crypto.randomUUID());
    this.roomSync = new RoomSync({
      store: this.store, host: id => this.hosts.get(id), adapter: id => this.adapters.get(id),
      rooms: () => [...this.conversations.values()], label: m => this.contact(m)?.session_label ?? m.label ?? m.session_reply_id,
      save: room => this.saveRoom(room, false), publish: room => this.publishRoom(room),
      message: message => { this.emit({ type: "message", message }); this.markUnread(message.conv_id); },
      emit: change => this.emit(change), stamp: () => this.stamp(), newId: () => this.newId(),
    });
    this.ready = this.restore(true);
  }

  private async restore(clearLocalContacts = false): Promise<void> {
    const [hosts, contacts, conversations, colors] = await Promise.all([
      this.store.listHosts(), this.store.listContacts(), this.store.listConversations(), this.store.getHostColors(),
    ]);
    this.colors = colors;
    this.hosts.clear();
    this.contacts.clear();
    this.conversations.clear();
    for (const wave of this.waves.values()) this.clearWaveTimers(wave);
    this.waves.clear();
    hosts.forEach((h) => this.hosts.set(h.host_id, h));
    const localHosts = new Set(hosts.filter((h) => h.is_local).map((h) => h.host_id));
    for (const contact of contacts) {
      // The desktop daemon supplies a fresh directory; persisted local rows may
      // belong to sessions that ended while this drawer was closed.
      if (clearLocalContacts && localHosts.has(contact.host_id)) {
        await this.store.deleteContact(contact.host_id, contact.session_reply_id);
      } else {
        this.contacts.set(contactKey(contact.host_id, contact.session_reply_id), contact);
      }
    }
    conversations.forEach((c) => this.conversations.set(c.conv_id, c));
    for (const room of conversations) {
      if (room.fanout_mode === "daemon") continue;
      if (room.hop_unlimited && !room.auto_flush) { room.auto_flush = true; await this.saveRoom(room); }
      if (room.forwarding_stopped) this.forwardingStops.add(room.conv_id);
      else this.forwardingStops.delete(room.conv_id);
      if (room.forward_pending_event_ids?.length) await this.bufferWave(room, room.forward_pending_event_ids);
      if (room.auto_flush) await this.releasePending(room, true);
    }
    if ((await this.store.listForwardDeliveries()).length) this.scheduleRetry();
  }

  private enqueue<T>(operation: () => Promise<T>): Promise<T> {
    const result = this.tail.then(async () => {
      await this.ready;
      if (this.closed) throw new Error("Remote chat broker is closed");
      return operation();
    });
    this.tail = result.catch(() => undefined);
    return result;
  }

  async idle(): Promise<void> { await this.tail; }

  subscribe(observer: (change: BrokerChange) => void): () => void {
    this.observers.add(observer);
    return () => { this.observers.delete(observer); };
  }

  private emit(change: BrokerChange): void {
    for (const observer of this.observers) {
      try { observer(structuredClone(change)); } catch { /* A view cannot roll back a durable event. */ }
    }
  }

  addAdapter(adapter: HostAdapter): Promise<void> {
    return this.enqueue(async () => {
      const host = await this.store.getHost(adapter.hostId);
      if (host) {
        this.hosts.set(adapter.hostId, host);
        this.emit({ type: "host", host });
      }
      this.unsubscribe.get(adapter.hostId)?.();
      this.adapters.get(adapter.hostId)?.disconnect();
      this.adapters.set(adapter.hostId, adapter);
      for (const room of this.conversations.values()) {
        if (room.members.some((m) => m.host_id === adapter.hostId)) adapter.ownConversation(room.conv_id);
      }
      this.unsubscribe.set(adapter.hostId, adapter.subscribe((event) => this.receive(adapter.hostId, event)));
      await this.retryForwardingNow();
    });
  }

  async connect(): Promise<void> {
    await this.ready;
    for (const adapter of this.adapters.values()) await adapter.connect();
  }

  close(): void {
    this.closed = true;
    for (const wave of this.waves.values()) this.clearWaveTimers(wave);
    this.waves.clear();
    if (this.retryTimer !== undefined) this.clock.clearTimeout(this.retryTimer);
    this.retryTimer = undefined;
    for (const stop of this.unsubscribe.values()) stop();
    for (const adapter of this.adapters.values()) adapter.disconnect();
    this.unsubscribe.clear();
    this.observers.clear();
  }

  getHostColors(): HostColors { return structuredClone(this.colors); }
  setHostColor(hostId: string, color?: string): Promise<void> {
    return this.enqueue(async () => {
      if (color !== undefined && !validHostColor(color)) throw new Error("Invalid host color");
      const colors = { ...this.colors };
      if (color === undefined) delete colors[hostId];
      else Object.defineProperty(colors, hostId, { value: color, enumerable: true, writable: true, configurable: true });
      await this.store.putHostColors(colors); this.colors = colors;
      const host = this.hosts.get(hostId); if (host) this.emit({ type: "host", host });
    });
  }

  listHosts(): HostRecord[] { return structuredClone([...this.hosts.values()]); }
  getAdapter(hostId: string): HostAdapter | undefined { return this.adapters.get(hostId); }
  getConversation(convId: string): ConversationRecord | undefined { return structuredClone(this.conversations.get(convId)); }

  getUnreadCount(convId: string): number { return this.unread.get(convId) ?? 0; }
  getTotalUnreadCount(): number { return [...this.unread.values()].reduce((sum, n) => sum + n, 0); }
  markConversationRead(convId: string): void {
    this.unread.delete(convId);
    this.emit({ type: "unread", convId, count: 0, total: this.getTotalUnreadCount() });
  }
  setActiveConversation(convId?: string): void {
    this.activeConversation = convId;
    if (convId) this.markConversationRead(convId);
  }

  async registerPairedHost(host: HostRecord, adapter: HostAdapter): Promise<void> {
    if (host.host_id !== adapter.hostId || host.is_local || adapter.isLocal || host.status !== "paired") throw new Error("Invalid paired host");
    await this.enqueue(async () => { await this.store.putHost(host); });
    await this.addAdapter(adapter);
    adapter.connect();
    if (host.account_id) void this.accounts.sync(host.account_id).catch(error => this.emit({ type: "error", error }));
  }

  reloadFromStore(): Promise<void> {
    return this.enqueue(async () => {
      await this.restore();
      for (const room of this.conversations.values()) {
        for (const member of room.members) this.adapters.get(member.host_id)?.ownConversation(room.conv_id);
      }
      await this.retryForwardingNow();
      this.emit({ type: "reload" });
    });
  }

  ensureVapidKey(): Promise<VapidKeyRecord> {
    return this.enqueue(() => ensureDeviceVapidKey(this.store, this.stamp()));
  }

  private prepareMembers(members: MemberRef[]): Promise<void> {
    return prepareConversationMembers(members, {
      contact: m => this.contact(m), adapter: id => this.adapters.get(id), save: c => this.saveContact(c),
      changed: id => this.emit({ type: "directory", hostId: id, contacts: this.listContacts().filter(c => c.host_id === id) }),
    });
  }

  addMembersToConversation(convId: string, members: MemberRef[]): Promise<ConversationRecord> {
    return this.enqueue(async () => {
      const room = this.room(convId);
      await this.prepareMembers(members);
      for (const member of members) {
        if (!room.members.some((m) => sameMember(m, member))) room.members.push({ ...member });
        this.adapters.get(member.host_id)?.ownConversation(convId);
      }
      room.conv_kind = room.members.length > 1 || room.fanout_mode === "daemon" ? "group" : "dm";
      await this.saveRoom(room);
      return structuredClone(room);
    });
  }

  removeMemberFromConversation(convId: string, member: MemberRef): Promise<ConversationRecord> {
    return this.enqueue(async () => {
      const room = this.room(convId);
      room.members = room.members.filter((m) => !sameMember(m, member));
      if (!room.members.length) throw new Error("Cannot remove the last member");
      room.conv_kind = room.members.length > 1 || room.fanout_mode === "daemon" ? "group" : "dm";
      await this.saveRoom(room);
      return structuredClone(room);
    });
  }

  openOrCreateDM(member: MemberRef): Promise<ConversationRecord> {
    return this.enqueue(async () => {
      const contact = this.contact(member);
      // Bound stopped sessions remain browsable without attempting to wake or bind them.
      const archived = contact && contact.binding_mode !== "unbound" &&
        (contact.status === "stopped" || contact.turn_state === "stopped" || contact.delivery_mode === "stopped");
      if (!archived) await this.prepareMembers([member]);
      const existing = [...this.conversations.values()].find((room) =>
        room.conv_kind === "dm" && room.members.length === 1 && room.members.some((m) => sameMember(m, member)));
      return existing ? structuredClone(existing) : this.createRoom([member], "");
    });
  }

  listContacts(): ContactSession[] { return structuredClone([...this.contacts.values()]); }

  listConversations(): ConversationView[] {
    return [...this.conversations.values()].flatMap((room): ConversationView[] => {
      const visible = room.members.map((m) => this.contact(m)).filter((c) => c && c.binding_mode !== "unbound");
      if (visible.length === 0) return [];
      const stopped = visible.every((c) => c && (c.status === "stopped" || c.turn_state === "stopped" || c.delivery_mode === "stopped"));
      return [{ ...structuredClone(room), section: stopped ? "archived_stopped" : "active", read_only: stopped }];
    }).sort((a, b) => Number(a.read_only) - Number(b.read_only) || b.updated_at.localeCompare(a.updated_at) || a.conv_id.localeCompare(b.conv_id));
  }

  async getTimeline(convId: string): Promise<ChatMessage[]> {
    return (await this.store.listMessages(convId)).filter((m) => m.role !== "forward");
  }

  private contact(member: MemberRef): ContactSession | undefined {
    return this.contacts.get(contactKey(member.host_id, member.session_reply_id));
  }

  private activeMembers(room: ConversationRecord): MemberRef[] {
    return room.members.filter((m) => {
      const c = this.contact(m);
      const host = this.hosts.get(m.host_id);
      return !m.muted && host?.status !== "revoked" && host?.status !== "unpaired" && c && c.binding_mode !== "unbound"
        && c.status !== "stopped" && c.turn_state !== "stopped" && (c.delivery_mode === "auto-wake" || c.delivery_mode === "manual-poll");
    });
  }

  private stamp(): string { return new Date(this.clock.now()).toISOString(); }

  private publishRoom(room: ConversationRecord): void {
    this.conversations.set(room.conv_id, structuredClone(room));
    if (room.fanout_mode === "daemon") {
      const wave = this.waves.get(room.conv_id); if (wave) this.clearWaveTimers(wave);
      this.waves.delete(room.conv_id);
    }
    for (const member of room.members) this.adapters.get(member.host_id)?.ownConversation(room.conv_id);
    this.emit({ type: "conversation", conversation: room });
  }

  private markUnread(convId: string): void {
    if (this.activeConversation === convId) return;
    const count = this.getUnreadCount(convId) + 1;
    this.unread.set(convId, count);
    this.emit({ type: "unread", convId, count, total: this.getTotalUnreadCount() });
  }

  getRoomFanoutEligibility(convId: string): RoomFanoutEligibility { return this.roomSync.eligibility(this.room(convId)); }
  setRoomFanoutMode(convId: string, mode: FanoutMode): Promise<ConversationRecord> {
    return this.enqueue(() => this.roomSync.setMode(this.room(convId), mode));
  }
  renameConversation(convId: string, title: string): Promise<ConversationRecord> {
    return this.enqueue(async () => {
      const room = this.room(convId); room.room_title = title;
      await this.saveRoom(room); return structuredClone(room);
    });
  }

  private async saveRoom(room: ConversationRecord, sync = true): Promise<void> {
    const traffic = sync ? await this.roomSync.prepare(room, this.conversations.get(room.conv_id)) : undefined;
    room.updated_at = this.stamp();
    await this.store.putConversation(room);
    this.publishRoom(room);
    await this.roomSync.send(traffic);
  }

  private async saveContact(contact: ContactSession): Promise<void> {
    await this.store.putContact(contact);
    this.contacts.set(contactKey(contact.host_id, contact.session_reply_id), contact);
  }

  receive(hostId: string, event: AdapterEvent): Promise<void> {
    return this.enqueue(() => this.receiveEvent(hostId, event));
  }

  private async receiveEvent(hostId: string, event: AdapterEvent): Promise<void> {
    if (event.type === "room_sync_manifest") { await this.roomSync.manifest(event); return; }
    if (event.type === "room_sync_event") { await this.roomSync.event(event); return; }
    if (event.type === "directory_snapshot" || event.type === "directory_delta") {
      this.roomSync.capability(hostId, event.daemon_room_fanout, event.type === "directory_snapshot");
      this.directoryHosts.add(hostId);
      const entries = event.type === "directory_snapshot" ? event.entries : event.upsert;
      const remove = event.type === "directory_snapshot"
        ? [...this.contacts.values()].filter((c) => c.host_id === hostId && !entries.some((e) => e.session_reply_id === c.session_reply_id)).map((c) => c.session_reply_id)
        : event.remove;
      for (const id of remove) {
        await this.store.deleteContact(hostId, id);
        this.contacts.delete(contactKey(hostId, id));
      }
      for (const entry of entries) await this.saveContact({ ...entry, host_id: hostId });
      this.emit({ type: "directory", hostId, contacts: this.listContacts().filter((c) => c.host_id === hostId) });
      if (event.type === "directory_delta" && entries.length === 0 && remove.length === 0) {
        const notice = parseMeshNotice(event.mesh_notice);
        if (notice) this.emit({ type: "mesh_notice", hostId, notice });
      }
      for (const room of this.conversations.values()) if (this.waves.has(room.conv_id)) await this.scheduleWave(room);
      await this.retryForwardingNow();
      return;
    }
    if (event.type === "state") {
      if (!this.adapters.get(hostId)?.isLocal && event.state === "connected") this.flushingHosts.add(hostId);
      if (event.state !== "connected") this.flushingHosts.delete(hostId);
      this.emit({ type: "adapter", hostId, event });
      if (event.state === "connected") await this.retryForwardingNow();
      return;
    }
    if (event.type === "revoked") {
      const host = await this.store.getHost(hostId);
      if (host) {
        host.status = "revoked";
        host.updated_at = this.stamp();
        await this.store.putHost(host);
        this.hosts.set(hostId, host);
        this.emit({ type: "host", host });
      }
      return;
    }
    if (event.type === "flush_complete") {
      this.flushingHosts.delete(hostId);
      for (const room of this.conversations.values()) {
        if (room.auto_flush) await this.releasePending(room, true);
      }
      this.emit({ type: "adapter", hostId, event });
      return;
    }
    if (event.type === "gap_detected" || event.type === "cf_deploy_progress" || event.type === "error") {
      if (event.type === "gap_detected") await this.roomSync.gap(hostId);
      this.emit({ type: "adapter", hostId, event });
      return;
    }

    if (await this.store.hasSeen(event.event_id)) return;
    const stored = this.conversations.get(event.conv_id);
    // Local transport broadcasts outbox rows; only this drawer's rooms are adopted.
    if (event.conv_id && (!stored || !stored.members.some((m) => m.host_id === hostId && m.session_reply_id === event.session_reply_id))) return;
    if (event.type === "turn_status") {
      const c = this.contacts.get(contactKey(hostId, event.session_reply_id));
      const updated = c ? mergeTurnStatusContact(c, event) : undefined;
      if (updated) {
        await this.saveContact(updated);
        this.emit({ type: "directory", hostId, contacts: this.listContacts().filter((entry) => entry.host_id === hostId) });
      }
      let divider: ChatMessage | undefined;
      if (stored?.conv_kind === "dm" && event.status === "turn_ended_no_reply") {
        divider = { event_id: event.event_id, conv_id: event.conv_id, role: "divider", text: "turn_ended_no_reply",
          host_id: hostId, session_reply_id: event.session_reply_id, ts: event.ts, updated_at: event.ts, receipts: [] };
      }
      if (await this.store.commitEvent(event.event_id, { message: divider })) {
        if (divider) this.emit({ type: "message", message: divider });
        for (const room of this.conversations.values()) if (this.waves.has(room.conv_id)) await this.scheduleWave(room);
      }
      return;
    }
    if (!stored) return;
    const room = structuredClone(stored);
    if (event.type === "receipt") {
      await this.receiveReceipt(hostId, event);
      return;
    }
    const message: ChatMessage = {
      event_id: event.event_id, conv_id: event.conv_id, role: event.type === "reply" ? "agent" : "system", text: event.text,
      host_id: hostId, session_reply_id: event.session_reply_id, ts: event.ts, updated_at: event.ts, receipts: [],
      fromFlush: event.type === "reply" ? event.fromFlush : undefined,
    };
    if (event.type === "reply" && room.fanout_mode !== "daemon" && room.conv_kind === "group" && !event.fromFlush) {
      room.forward_pending_event_ids = [...new Set([...(room.forward_pending_event_ids ?? []), event.event_id])];
    }
    if (event.type === "reply" && room.fanout_mode !== "daemon" && room.conv_kind === "group" && event.fromFlush) {
      this.flushingHosts.add(hostId);
      room.pending_flush_event_ids = [...new Set([...room.pending_flush_event_ids, event.event_id])];
    }
    room.updated_at = this.stamp();
    if (!await this.store.commitEvent(event.event_id, { message, conversation: room, append_reply: event.type === "reply" })) return;
    Object.assign(room, await this.store.getConversation(room.conv_id));
    this.conversations.set(room.conv_id, room);
    if (event.type === "reply") this.markUnread(room.conv_id);
    this.emit({ type: "message", message });
    this.emit({ type: "conversation", conversation: room });
    if (event.type === "reply" && room.fanout_mode !== "daemon" && room.conv_kind === "group" && !event.fromFlush) await this.bufferWave(room, [event.event_id]);
  }

  private async receiveReceipt(hostId: string, event: ReceiptEnvelope): Promise<void> {
    const message = await this.store.getMessage(event.orig_event_id);
    if (!message || message.conv_id !== event.conv_id) { await this.store.markSeen(event.event_id); return; }
    const index = message.receipts.findIndex((r) => r.host_id === hostId && r.session_reply_id === event.session_reply_id);
    const prior = message.receipts[index];
    if (!prior) { await this.store.markSeen(event.event_id); return; }
    const terminal = prior.status === "consumed_by_cli" || prior.status === "rejected";
    const receipt: MemberReceipt = terminal ? prior : { ...prior, status: event.status, reason: event.reason, updated_at: event.ts };
    message.receipts[index] = receipt;
    message.updated_at = this.stamp();
    // Wave receipts also update the original visible replies, excluding self-fanout.
    for (const id of message.forwarded_event_ids ?? []) {
      const source = await this.store.getMessage(id);
      if (!source || (source.host_id === hostId && source.session_reply_id === event.session_reply_id)) continue;
      const i = source.receipts.findIndex((r) => sameMember(r, receipt));
      if (i < 0) source.receipts.push(receipt); else source.receipts[i] = receipt;
      source.updated_at = this.stamp();
      await this.store.putMessage(source);
      this.emit({ type: "message", message: source });
    }
    if (await this.store.commitEvent(event.event_id, { message, completed_forward_ids: [forwardDeliveryId(event.orig_event_id, { host_id: hostId, session_reply_id: event.session_reply_id })] })) this.emit({ type: "message", message });
    if (!(await this.store.listForwardDeliveries()).length && this.retryTimer !== undefined) { this.clock.clearTimeout(this.retryTimer); this.retryTimer = undefined; }
  }

  createConversation(members: MemberRef[], roomTitle = "", promoteLocal = false): Promise<ConversationRecord> {
    return this.enqueue(async () => { if (promoteLocal) await this.prepareMembers(members); return this.createRoom(members, roomTitle); });
  }

  private async createRoom(members: MemberRef[], roomTitle: string): Promise<ConversationRecord> {
    const unique = [...new Map(members.map((m) => [contactKey(m.host_id, m.session_reply_id), m])).values()];
    if (unique.length === 0) throw new Error("A conversation needs a session");
    const ts = this.stamp();
    const room: ConversationRecord = {
      conv_id: this.newId(), conv_kind: unique.length === 1 ? "dm" : "group", room_title: roomTitle, members: unique,
      hop_count: 0, hop_budget: this.maxHops, hop_paused: false, muted: false, auto_flush: false,
      pending_flush_event_ids: [], created_at: ts, updated_at: ts,
    };
    for (const member of unique) this.adapters.get(member.host_id)?.ownConversation(room.conv_id);
    await this.saveRoom(room);
    return structuredClone(room);
  }

  private room(convId: string): ConversationRecord {
    const room = this.conversations.get(convId);
    if (!room) throw new Error("Unknown conversation");
    return structuredClone(room);
  }

  sendHumanMessage(convId: string, text: string): Promise<ChatMessage> {
    return this.enqueue(async () => {
      const room = this.room(convId);
      const recipients = this.activeMembers(room);
      if (recipients.length === 0) throw new Error("Conversation is read-only");
      room.hop_count = 0;
      if (room.fanout_mode !== "daemon") room.hop_budget = this.maxHops;
      room.hop_paused = false;
      const ts = this.stamp();
      const message: ChatMessage = { event_id: this.newId(), conv_id: convId, role: "human", text, ts, updated_at: ts,
        receipts: recipients.map((m) => ({ ...m, status: "queued", updated_at: ts })) };
      room.updated_at = ts;
      await this.store.commitEvent(message.event_id, { message, conversation: room });
      this.conversations.set(convId, room);
      this.emit({ type: "message", message });
      this.emit({ type: "conversation", conversation: room });
      for (const member of recipients) await this.sendTo(room, member, message, text, "Human");
      if (this.waves.has(convId)) await this.scheduleWave(room);
      return message;
    });
  }

  private memberLabel(member: MemberRef): string {
    const host = this.hosts.get(member.host_id)?.host_name ?? member.host_id;
    return `${sanitizeAttribution(host)}/${sanitizeAttribution(this.contact(member)?.session_label ?? member.session_reply_id)}`;
  }

  private async sendTo(room: ConversationRecord, member: MemberRef, message: ChatMessage, text: string, sender: string): Promise<void> {
    const envelope = messageEnvelope(room, member, message, text, sender, m => this.memberLabel(m));
    try {
      const adapter = this.adapters.get(member.host_id);
      if (!adapter) throw new Error("Host unavailable");
      await adapter.send(envelope);
    } catch (error) {
      if (error instanceof Error && error.message === "Host is disconnected") this.adapters.get(member.host_id)?.reconnectNow?.();
      const receipt = message.receipts.find((r) => sameMember(r, member));
      if (receipt) { receipt.status = "rejected"; receipt.reason = "transport_unavailable"; receipt.updated_at = this.stamp(); }
      await this.store.putMessage(message);
      this.emit({ type: "message", message });
    }
  }

  private async bufferWave(room: ConversationRecord, eventIds: string[]): Promise<void> {
    if (this.closed || room.fanout_mode === "daemon") return;
    let wave = this.waves.get(room.conv_id);
    if (!wave) {
      wave = { eventIds: [], startedAt: this.clock.now() };
      this.waves.set(room.conv_id, wave);
    }
    wave.eventIds = [...new Set([...wave.eventIds, ...eventIds])];
    // A sibling reply restarts only the quiet debounce, never the bounded cap.
    if (wave.debounceTimer !== undefined) this.clock.clearTimeout(wave.debounceTimer);
    wave.debounceTimer = undefined;
    await this.scheduleWave(room);
  }

  private timer(callback: () => Promise<void>, delay: number): unknown {
    return this.clock.setTimeout(() => {
      void this.enqueue(callback).catch((error: unknown) => this.emit({ type: "error", error }));
    }, delay);
  }

  private clearWaveTimers(wave: Wave): void {
    if (wave.capTimer !== undefined) this.clock.clearTimeout(wave.capTimer);
    if (wave.debounceTimer !== undefined) this.clock.clearTimeout(wave.debounceTimer);
    wave.capTimer = undefined;
    wave.debounceTimer = undefined;
  }

  private async scheduleWave(room: ConversationRecord): Promise<void> {
    if (this.closed || room.fanout_mode === "daemon") return;
    const wave = this.waves.get(room.conv_id);
    if (!wave) return;
    if (room.muted || room.hop_paused || room.forwarding_stopped || this.forwardingStops.has(room.conv_id)) { this.clearWaveTimers(wave); return; }
    if (wave.capTimer === undefined) {
      wave.capTimer = this.timer(() => this.flushWave(room.conv_id), Math.max(0, this.maxWaitMs - (this.clock.now() - wave.startedAt)));
    }
    const sources = (await Promise.all(wave.eventIds.map((id) => this.store.getMessage(id)))).filter((m) => m !== undefined);
    const waiting = this.activeMembers(room).some((member) => {
      const contact = this.contact(member);
      return contact?.delivery_mode === "auto-wake" && contact.turn_state !== "idle"
        && sources.some((m) => m.host_id !== member.host_id || m.session_reply_id !== member.session_reply_id);
    });
    if (waiting && wave.debounceTimer !== undefined) {
      this.clock.clearTimeout(wave.debounceTimer);
      wave.debounceTimer = undefined;
    } else if (!waiting && wave.debounceTimer === undefined) {
      wave.debounceTimer = this.timer(() => this.flushWave(room.conv_id), this.debounceMs);
    }
  }

  private async flushWave(convId: string): Promise<void> {
    const wave = this.waves.get(convId);
    if (!wave) return;
    this.clearWaveTimers(wave);
    const room = this.room(convId);
    if (room.muted || room.hop_paused || room.forwarding_stopped || this.forwardingStops.has(room.conv_id)) return;
    const events = new Set(wave.eventIds);
    const replies = (await this.store.listMessages(convId)).filter((m) => events.has(m.event_id) && m.role === "agent");
    const claim = await claimForwardWave(this.store, convId, replies, this.stamp(), () => this.newId(),
      (room, member) => this.forwardingEligibility(room, member) !== false, m => this.memberLabel(m));
    if (claim.room) {
      Object.assign(room, claim.room);
      this.conversations.set(convId, room);
      this.emit({ type: "conversation", conversation: room });
    }
    if (claim.reason === "paused" || claim.reason === "muted" || claim.reason === "stopped") return;
    this.waves.delete(convId);
    if (claim.reason === "claimed") await this.retryForwardingNow();
  }

  private forwardingEligibility(room: ConversationRecord, member: MemberRef): boolean | undefined {
    const host = this.hosts.get(member.host_id);
    if (room.fanout_mode === "daemon") return false;
    if (!host || member.muted || host.status === "revoked" || host.status === "unpaired") return false;
    if (!this.contact(member) && !this.directoryHosts.has(member.host_id)) return undefined;
    return this.activeMembers(room).some(m => sameMember(m, member));
  }

  private scheduleRetry(): void {
    if (this.closed || this.retryTimer !== undefined) return;
    this.retryTimer = this.timer(async () => { this.retryTimer = undefined; await this.retryForwardingNow(); }, 5000);
  }

  private async retryForwardingNow(): Promise<void> {
    if (this.retryTimer !== undefined) this.clock.clearTimeout(this.retryTimer);
    this.retryTimer = undefined;
    const pending = await retryForwardDeliveries(this.store, {
      room: id => this.getConversation(id),
      eligible: (room, member) => this.forwardingEligibility(room, member),
      adapter: id => this.adapters.get(id), stopped: id => this.forwardingStops.has(id), closed: () => this.closed,
    });
    if (pending) this.scheduleRetry();
  }

  retryForwarding(): Promise<void> {
    return this.enqueue(async () => {
      for (const room of this.conversations.values()) {
        if (room.forward_pending_event_ids?.length) await this.bufferWave(room, room.forward_pending_event_ids);
        if (room.auto_flush) await this.releasePending(room, true);
      }
      await this.retryForwardingNow();
    });
  }

  private holdPendingReplay(room: ConversationRecord): void {
    const wave = this.waves.get(room.conv_id);
    if (!wave || room.auto_flush) return;
    const pending = new Set(room.pending_flush_event_ids);
    wave.eventIds = wave.eventIds.filter(id => !pending.has(id));
    this.clearWaveTimers(wave);
    if (!wave.eventIds.length) this.waves.delete(room.conv_id);
  }

  setUnlimitedHops(convId: string, enabled: boolean): Promise<void> {
    return this.enqueue(async () => {
      if (this.room(convId).fanout_mode === "daemon") return this.roomSync.unlimited(this.room(convId), enabled);
      const patch = await this.store.updateForwarding(convId, room => {
        if (room.conv_kind !== "group") return;
        setUnlimitedForwarding(room, enabled);
        return { conversation: room };
      });
      const room = patch?.conversation;
      if (!room) return;
      this.conversations.set(convId, room);
      this.emit({ type: "conversation", conversation: room });
      this.holdPendingReplay(room);
      if (room.forward_pending_event_ids?.length) await this.bufferWave(room, room.forward_pending_event_ids);
      if (enabled) await this.releasePending(room, true);
      await this.scheduleWave(room);
    });
  }

  setForwardingStopped(convId: string, stopped: boolean): Promise<void> {
    // Synchronous gate: a queued Stop blocks the rest of a currently awaited fanout.
    if (stopped) {
      this.forwardingStops.add(convId);
      const wave = this.waves.get(convId); if (wave) this.clearWaveTimers(wave);
    }
    return this.enqueue(async () => {
      const room = this.room(convId); room.forwarding_stopped = stopped;
      await this.saveRoom(room);
      if (!stopped) this.forwardingStops.delete(convId);
      if (room.fanout_mode === "daemon") return;
      await this.retryForwardingNow();
      if (!stopped) {
        if (room.forward_pending_event_ids?.length) await this.bufferWave(room, room.forward_pending_event_ids);
        if (room.auto_flush) await this.releasePending(room, true);
        await this.scheduleWave(room);
      }
    });
  }

  continueHops(convId: string, delta = 4): Promise<void> {
    return this.enqueue(async () => {
      if (this.room(convId).fanout_mode === "daemon") return this.roomSync.reset(this.room(convId));
      if (!Number.isSafeInteger(delta) || delta <= 0) throw new Error("Hop extension must be positive");
      const patch = await this.store.updateForwarding(convId, room => {
        room.hop_budget += delta;
        room.hop_paused = false;
        return { conversation: room };
      });
      const room = patch?.conversation;
      if (!room) return;
      this.conversations.set(convId, room);
      this.emit({ type: "conversation", conversation: room });
      if (room.forward_pending_event_ids?.length) await this.bufferWave(room, room.forward_pending_event_ids);
      if (this.waves.has(convId)) await this.flushWave(convId);
    });
  }

  setMuted(convId: string, muted: boolean): Promise<void> {
    if (muted) {
      this.forwardingStops.add(convId);
      const wave = this.waves.get(convId); if (wave) this.clearWaveTimers(wave);
    }
    return this.enqueue(async () => {
      const room = this.room(convId);
      room.muted = muted;
      await this.saveRoom(room);
      if (!muted && !room.forwarding_stopped) this.forwardingStops.delete(convId);
      await this.scheduleWave(room);
      await this.retryForwardingNow();
    });
  }

  setAutoFlush(convId: string, enabled: boolean): Promise<void> {
    return this.enqueue(async () => {
      const room = this.room(convId);
      if (room.fanout_mode === "daemon") return;
      setAutoFlushPreference(room, enabled);
      this.holdPendingReplay(room);
      await this.saveRoom(room);
      if (room.auto_flush) await this.releasePending(room, true);
      await this.scheduleWave(room);
    });
  }

  private async releasePending(room: ConversationRecord, completedOnly = false): Promise<void> {
    if (room.fanout_mode === "daemon") return;
    const ids: string[] = [];
    for (const id of room.pending_flush_event_ids) {
      const message = await this.store.getMessage(id);
      if (message && (!completedOnly || !this.flushingHosts.has(message.host_id ?? ""))) ids.push(id);
    }
    if (ids.length) await this.bufferWave(room, ids);
  }

  flushPendingGroupReplies(convId: string): Promise<void> {
    return this.enqueue(async () => {
      const room = this.room(convId);
      await this.releasePending(room);
      await this.flushWave(convId);
    });
  }

  skipPendingGroupReplies(convId: string): Promise<void> {
    return this.enqueue(async () => {
      const room = this.room(convId);
      const pending = new Set(room.pending_flush_event_ids);
      room.pending_flush_event_ids = [];
      const wave = this.waves.get(convId);
      if (wave) {
        wave.eventIds = wave.eventIds.filter((id) => !pending.has(id));
        if (wave.eventIds.length === 0) { this.clearWaveTimers(wave); this.waves.delete(convId); }
      }
      await this.saveRoom(room);
    });
  }

  handleRailDrop(payload: DragPayload, targetConvId?: string): Promise<ConversationRecord> {
    return this.enqueue(async () => {
      if (!["workspace", "branch", "session"].includes(payload.kind) || !Array.isArray(payload.sessionIds)) throw new Error("Invalid session drag");
      const ids = new Set(payload.sessionIds);
      const members: MemberRef[] = [];
      for (const c of this.contacts.values()) {
        const adapter = this.adapters.get(c.host_id);
        if (!adapter?.isLocal || !ids.has(c.session_reply_id) || c.status === "stopped" || c.turn_state === "stopped" || c.delivery_mode === "stopped" || c.delivery_mode === "ineligible") continue;
        if (c.binding_mode === "unbound") {
          if (!adapter.setSessionBinding) throw new Error("Local session binding is unavailable");
          const entry = await adapter.setSessionBinding(c.session_reply_id, "local_only");
          if (entry.binding_mode !== "local_only") throw new Error("Local session binding was not applied");
          await this.saveContact({ ...entry, host_id: c.host_id });
        }
        members.push({ host_id: c.host_id, session_reply_id: c.session_reply_id });
      }
      if (members.length === 0) throw new Error("No active local sessions in drag");
      this.emit({ type: "directory", hostId: members[0]?.host_id ?? "", contacts: this.listContacts() });
      if (!targetConvId) return this.createRoom(members, payload.label ?? "");
      const room = this.room(targetConvId);
      for (const member of members) {
        if (!room.members.some((m) => sameMember(m, member))) room.members.push(member);
        this.adapters.get(member.host_id)?.ownConversation(room.conv_id);
      }
      room.conv_kind = room.members.length > 1 || room.fanout_mode === "daemon" ? "group" : "dm";
      await this.saveRoom(room);
      return room;
    });
  }

  syncPushSubscription(subscription: PushSubscription, key?: VapidKeyRecord): Promise<void> {
    return this.enqueue(() => syncRemotePushSubscription(this.store, this.adapters.values(), subscription, this.stamp(), key));
  }

  unsubscribePush(): Promise<void> {
    return this.enqueue(() => unsubscribeRemotePush(this.adapters.values(), this.stamp()));
  }
}
