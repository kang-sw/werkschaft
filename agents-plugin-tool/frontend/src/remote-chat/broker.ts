import { AttachmentUploads } from "./attachments-transfer.ts";
import { BrokerMessages } from "./broker-messages.ts";
import { TransferApprovals } from "./transfer-approvals.ts";
import { sendPushPrefs } from "./push-prefs.ts";
import { BrokerRoomWrites } from "./broker-room-writes.ts";
import { prepareConversationMembers } from "./broker-members.ts";
import { connectAccountHost } from "./account-runtime.ts";
import { AccountService } from "./account-service.ts";
import type { AccountStore } from "./account-storage.ts";
import type { AdapterEvent, HostAdapter } from "./adapters.ts";
import { ensureDeviceVapidKey, syncRemotePushSubscription, unsubscribeRemotePush } from "./broker-push.ts";
import { BrokerReceive, sameMember } from "./broker-receive.ts";
import type { BrokerChange, BrokerClock } from "./broker-receive.ts";
import { RoomSync } from "./room-sync.ts";
import type { RoomFanoutEligibility } from "./room-sync.ts";
import { validHostColor } from "./host-colors.ts";
import type { HostColors } from "./host-colors.ts";
import { contactKey } from "./storage.ts";
import type { RemoteChatStore } from "./storage.ts";
import type {
  AttachmentDescriptor, ChatMessage, ContactSession, ConversationRecord, DragPayload, FanoutMode, HostRecord, MemberRef,
  VapidKeyRecord,
} from "./types.ts";

export { sanitizeAttribution } from "./forwarding.ts";
export type { BrokerClock, BrokerChange } from "./broker-receive.ts";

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

/** `keptLocal`: the pairing named the local daemon, so the local host row and adapter were kept. */
export type RegisterPairedHostResult = { keptLocal: boolean };

export interface ConversationView extends ConversationRecord {
  section: "active" | "archived_stopped";
  read_only: boolean;
}

const defaultClock: BrokerClock = {
  now: () => Date.now(),
  setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
  clearTimeout: (id) => globalThis.clearTimeout(id as number),
};

export class RemoteChatBroker {
  readonly attachments: AttachmentUploads;
  readonly approvals: TransferApprovals;
  readonly store: RemoteChatStore;
  readonly ready: Promise<void>;
  readonly accounts: AccountService;
  private messages: BrokerMessages;
  private roomSync: RoomSync;
  private roomWrites: BrokerRoomWrites;
  private receiver: BrokerReceive;
  private clock: BrokerClock;
  private maxHops: number;
  private newId: () => string;
  private colors: HostColors = {};
  private hosts = new Map<string, HostRecord>();
  private contacts = new Map<string, ContactSession>();
  private conversations = new Map<string, ConversationRecord>();
  private adapters = new Map<string, HostAdapter>();
  private unsubscribe = new Map<string, () => void>();
  private observers = new Set<(change: BrokerChange) => void>();
  private tail: Promise<unknown> = Promise.resolve();
  private closed = false;
  private forwardingStops = new Set<string>();
  private unread = new Map<string, number>();
  private activeConversation: string | undefined;
  private hostInvalidations = new Set<(hostId: string) => void>();
  private stopHostInvalidations?: () => void;

  constructor(options: BrokerOptions) {
    this.store = options.store;
    this.stopHostInvalidations = this.store.subscribeHostInvalidation?.(id => this.invalidateHost(id));
    this.accounts = new AccountService({ hosts: options.store, accounts: options.accountStore, fetch: options.accountFetch,
      onHostChanged: (host) => {
        if (!this.store.subscribeHostInvalidation && !host.is_local && host.status !== "paired") this.invalidateHost(host.host_id);
        return connectAccountHost(this, host);
      } });
    this.clock = options.clock ?? defaultClock;
    const debounceMs = Math.max(0, options.debounceMs ?? 1500);
    const maxWaitMs = Math.min(15000, Math.max(0, options.maxWaitMs ?? 15000));
    this.maxHops = Math.max(1, Math.floor(options.maxHops ?? 4));
    this.newId = options.newId ?? (() => crypto.randomUUID());
    this.roomSync = new RoomSync({
      store: this.store, host: id => this.hosts.get(id), adapter: id => this.adapters.get(id),
      rooms: () => [...this.conversations.values()], label: m => this.contact(m)?.session_label ?? m.label ?? m.session_reply_id,
      publish: room => this.publishRoom(room),
      message: message => { this.emit({ type: "message", message }); this.markUnread(message.conv_id); },
      emit: change => this.emit(change), stamp: () => this.stamp(), newId: () => this.newId(), closed: () => this.closed,
      clock: this.clock, schedule: (fn, ms) => this.receiver.timer(fn, ms), onPending: () => this.receiver.scheduleRetry(),
    });
    this.roomWrites = new BrokerRoomWrites(this.store, this.roomSync, () => this.stamp(), room => this.publishRoom(room), () => this.receiver.scheduleRetry());
    this.attachments = new AttachmentUploads({ host: id => !this.receiver.hasDirectory(id) || this.adapters.get(id)?.isLocal ? undefined : this.hosts.get(id), conversation: id => this.getConversation(id),
      send: (id, text, descriptors) => this.sendHumanMessage(id, text, descriptors) });
    this.approvals = new TransferApprovals({ store: this.store, now: () => this.clock.now(),
      send: async (id, envelope, onEnvelope) => { const adapter = this.adapters.get(id); if (!adapter || adapter.isLocal) throw new Error("Host unavailable"); await adapter.send(envelope, onEnvelope); } });
    this.messages = new BrokerMessages({
      store: this.store, maxHops: this.maxHops, room: id => this.room(id), activeMembers: room => this.activeMembers(room),
      canUpload: room => this.attachments.canUpload(room), stamp: () => this.stamp(), newId: () => this.newId(),
      publishRoom: room => this.publishRoom(room), message: message => this.emit({ type: "message", message }),
      host: id => this.hosts.get(id), contact: member => this.contact(member), adapter: id => this.adapters.get(id),
      scheduleWave: async room => this.receiver.scheduleWaveIfPresent(room),
    });
    this.receiver = new BrokerReceive({
      store: this.store, clock: this.clock, debounceMs, maxWaitMs,
      roomSync: this.roomSync, roomWrites: this.roomWrites, approvals: this.approvals, messages: this.messages,
      hosts: this.hosts, contacts: this.contacts, conversations: this.conversations, adapters: this.adapters,
      forwardingStops: this.forwardingStops,
      hostInvalidated: id => { if (!this.store.subscribeHostInvalidation) this.invalidateHost(id); },
      closed: () => this.closed, stamp: () => this.stamp(), newId: () => this.newId(),
      emit: change => this.emit(change), enqueue: op => this.enqueue(op),
      room: id => this.room(id), getConversation: id => this.getConversation(id),
      contact: member => this.contact(member), activeMembers: room => this.activeMembers(room),
      listContacts: () => this.listContacts(), saveContact: contact => this.saveContact(contact),
      publishRoom: room => this.publishRoom(room), markUnread: id => this.markUnread(id),
      createRoom: (members, title) => this.createRoom(members, title), memberLabel: member => this.memberLabel(member),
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
    this.receiver.clearAllWaves();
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
    for (let room of conversations) {
      if (room.fanout_mode === "daemon") continue;
      if (room.hop_unlimited && !room.auto_flush) {
        room = await this.roomWrites.update(room.conv_id, current => {
          if (current.fanout_mode !== "daemon" && current.hop_unlimited) current.auto_flush = true;
        });
      }
      if (room.fanout_mode === "daemon") continue;
      if (room.forwarding_stopped) this.forwardingStops.add(room.conv_id);
      else this.forwardingStops.delete(room.conv_id);
      if (room.forward_pending_event_ids?.length) await this.receiver.bufferWave(room, room.forward_pending_event_ids);
      if (room.auto_flush || room.hop_unlimited) await this.receiver.releasePending(room, true);
    }
    if ((await this.store.listForwardDeliveries()).length || await this.roomSync.hasPending()) this.receiver.scheduleRetry();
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

  subscribeHostInvalidation(observer: (hostId: string) => void): () => void {
    this.hostInvalidations.add(observer);
    return () => { this.hostInvalidations.delete(observer); };
  }

  private invalidateHost(hostId: string): void {
    if (this.closed) return;
    for (const observer of this.hostInvalidations) {
      try { observer(hostId); } catch { /* Cache maintenance cannot interrupt host persistence. */ }
    }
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
      this.roomSync.disconnected(adapter.hostId);
      this.receiver.resetAdapterState(adapter.hostId);
      for (const room of this.conversations.values()) {
        if (room.auto_flush || room.hop_unlimited) await this.receiver.releasePending(room, true);
      }
      this.adapters.set(adapter.hostId, adapter);
      for (const room of this.conversations.values()) {
        if (room.members.some((m) => m.host_id === adapter.hostId)) adapter.ownConversation(room.conv_id);
      }
      this.unsubscribe.set(adapter.hostId, adapter.subscribe((event) => this.receive(adapter.hostId, event, adapter)));
      await this.receiver.retryForwardingNow();
    });
  }

  async connect(): Promise<void> {
    await this.ready;
    for (const adapter of this.adapters.values()) await adapter.connect();
  }

  close(): void {
    this.closed = true;
    this.stopHostInvalidations?.(); this.hostInvalidations.clear();
    this.approvals.destroy();
    this.roomSync.close();
    this.receiver.close();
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

  async registerPairedHost(host: HostRecord, adapter: HostAdapter): Promise<RegisterPairedHostResult> {
    if (host.host_id !== adapter.hostId || host.is_local || adapter.isLocal || host.status !== "paired") throw new Error("Invalid paired host");
    const keptLocal = await this.enqueue(async () => {
      if ((await this.store.getHost(host.host_id))?.is_local) return true;
      await this.store.putHost(host); return false;
    });
    if (!keptLocal) { await this.addAdapter(adapter); adapter.connect(); }
    if (host.account_id) void this.accounts.sync(host.account_id).catch(error => this.emit({ type: "error", error }));
    return { keptLocal };
  }

  reloadFromStore(): Promise<void> {
    return this.enqueue(async () => {
      await this.restore();
      for (const room of this.conversations.values()) {
        for (const member of room.members) this.adapters.get(member.host_id)?.ownConversation(room.conv_id);
      }
      await this.receiver.retryForwardingNow();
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
      await this.prepareMembers(members);
      return this.roomWrites.members(convId, members);
    });
  }

  removeMemberFromConversation(convId: string, member: MemberRef): Promise<ConversationRecord> {
    return this.enqueue(async () => {
      return this.roomWrites.members(convId, [member], true);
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
    if (room.fanout_mode === "daemon") this.receiver.dropWave(room.conv_id);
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
    return this.enqueue(() => this.roomWrites.update(convId, () => {}, undefined, mode));
  }
  renameConversation(convId: string, title: string): Promise<ConversationRecord> {
    return this.enqueue(() => this.roomWrites.update(convId, room => { room.room_title = title; }));
  }

  private async saveContact(contact: ContactSession): Promise<void> {
    await this.store.putContact(contact);
    this.contacts.set(contactKey(contact.host_id, contact.session_reply_id), contact);
  }

  receive(hostId: string, event: AdapterEvent, source?: HostAdapter): Promise<void> {
    const expected = structuredClone(source?.hostRecord ?? this.hosts.get(hostId));
    return this.enqueue(async () => {
      if (source && this.adapters.get(hostId) !== source) return;
      await this.receiver.receiveEvent(hostId, event, expected);
    });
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
    return this.roomWrites.update(room.conv_id, () => {}, room);
  }

  private room(convId: string): ConversationRecord {
    const room = this.conversations.get(convId);
    if (!room) throw new Error("Unknown conversation");
    return structuredClone(room);
  }

  sendHumanMessage(convId: string, text: string, attachments?: AttachmentDescriptor[]): Promise<ChatMessage> {
    return this.enqueue(() => this.messages.sendHumanMessage(convId, text, attachments));
  }

  private memberLabel(member: MemberRef): string { return this.messages.memberLabel(member); }

  retryForwarding(): Promise<void> {
    return this.enqueue(async () => {
      for (const room of this.conversations.values()) {
        if (room.forward_pending_event_ids?.length) await this.receiver.bufferWave(room, room.forward_pending_event_ids);
        if (room.auto_flush || room.hop_unlimited) await this.receiver.releasePending(room, true);
      }
      await this.receiver.retryForwardingNow();
    });
  }

  setUnlimitedHops(convId: string, enabled: boolean): Promise<void> {
    return this.enqueue(async () => {
      const room = await this.roomWrites.unlimited(convId, enabled);
      if (room.fanout_mode === "daemon") return;
      this.receiver.holdPendingReplay(room);
      if (room.forward_pending_event_ids?.length) await this.receiver.bufferWave(room, room.forward_pending_event_ids);
      if (enabled) await this.receiver.releasePending(room, true);
      await this.receiver.scheduleWave(room);
    });
  }

  setForwardingStopped(convId: string, stopped: boolean): Promise<void> {
    // Synchronous gate: a queued Stop blocks the rest of a currently awaited fanout.
    if (stopped) {
      this.forwardingStops.add(convId);
      this.receiver.clearWaveTimersById(convId);
    }
    return this.enqueue(async () => {
      const room = await this.roomWrites.update(convId, room => {
        room.forwarding_stopped = stopped;
        if (!stopped && room.fanout_mode === "daemon") room.hop_paused = false;
      });
      if (!stopped) this.forwardingStops.delete(convId);
      if (room.fanout_mode === "daemon") return;
      await this.receiver.retryForwardingNow();
      if (!stopped) {
        if (room.forward_pending_event_ids?.length) await this.receiver.bufferWave(room, room.forward_pending_event_ids);
        if (room.auto_flush || room.hop_unlimited) await this.receiver.releasePending(room, true);
        await this.receiver.scheduleWave(room);
      }
    });
  }

  continueHops(convId: string, delta = 4): Promise<void> {
    return this.enqueue(async () => {
      const room = await this.roomWrites.continue(convId, delta);
      if (room.fanout_mode === "daemon") return;
      if (room.forward_pending_event_ids?.length) await this.receiver.bufferWave(room, room.forward_pending_event_ids);
      await this.receiver.flushWaveIfPresent(convId);
    });
  }

  setMuted(convId: string, muted: boolean): Promise<void> {
    if (muted) {
      this.forwardingStops.add(convId);
      this.receiver.clearWaveTimersById(convId);
    }
    return this.enqueue(async () => {
      const room = await this.roomWrites.update(convId, room => { room.muted = muted; });
      if (!muted && !room.forwarding_stopped) this.forwardingStops.delete(convId);
      await this.receiver.scheduleWave(room);
      await this.receiver.retryForwardingNow();
    });
  }

  setAutoFlush(convId: string, enabled: boolean): Promise<void> {
    return this.enqueue(async () => {
      const room = await this.roomWrites.autoFlush(convId, enabled);
      if (room.fanout_mode === "daemon") return;
      this.receiver.holdPendingReplay(room);
      if (room.auto_flush || room.hop_unlimited) await this.receiver.releasePending(room, true);
      await this.receiver.scheduleWave(room);
    });
  }

  flushPendingGroupReplies(convId: string): Promise<void> {
    return this.enqueue(async () => {
      const room = this.room(convId);
      await this.receiver.releasePending(room);
      await this.receiver.flushWave(convId);
    });
  }

  skipPendingGroupReplies(convId: string): Promise<void> {
    return this.enqueue(async () => {
      const pending = new Set<string>();
      await this.roomWrites.update(convId, room => {
        room.pending_flush_event_ids.forEach(id => pending.add(id));
        room.pending_flush_event_ids = [];
      });
      this.receiver.removePendingFromWave(convId, pending);
    });
  }

  handleRailDrop(payload: DragPayload, targetConvId?: string): Promise<ConversationRecord> {
    return this.enqueue(() => this.receiver.handleRailDrop(payload, targetConvId));
  }

  getPushPrefs() { return this.store.getPushPrefs(); }
  putPushPrefs(prefs: import("./types.ts").DevicePushPrefs) { return this.store.putPushPrefs(prefs); }
  setPushMuted(convId: string, muted: boolean): Promise<void> {
    return this.enqueue(async () => { await this.roomWrites.update(convId, room => { if (muted) room.push_muted = true; else delete room.push_muted; }); });
  }
  syncPushPrefs(): Promise<void> {
    return this.enqueue(() => sendPushPrefs(this.store, this.adapters.values(), this.stamp()));
  }

  syncPushSubscription(subscription: PushSubscription, key?: VapidKeyRecord): Promise<void> {
    return this.enqueue(() => syncRemotePushSubscription(this.store, this.adapters.values(), subscription, this.stamp(), key));
  }

  unsubscribePush(): Promise<void> {
    return this.enqueue(() => unsubscribeRemotePush(this.adapters.values(), this.stamp()));
  }
}
