import type { AdapterEvent, HostAdapter } from "./adapters.ts";
import type { BrokerMessages } from "./broker-messages.ts";
import type { BrokerRoomWrites } from "./broker-room-writes.ts";
import { mergeTurnStatusContact } from "./broker-turn.ts";
import { claimForwardWave } from "./forwarding-claim.ts";
import { retryForwardDeliveries } from "./forwarding.ts";
import { parseMeshNotice } from "./mesh-notice.ts";
import type { MeshNotice } from "./mesh-notice.ts";
import type { RoomSync } from "./room-sync.ts";
import { contactKey } from "./storage.ts";
import type { RemoteChatStore } from "./storage.ts";
import { revokeStoredHost } from "./host-invalidation.ts";
import type { TransferApprovals } from "./transfer-approvals.ts";
import type {
  ChatMessage, ContactSession, ConversationRecord, DragPayload, HostRecord, MemberRef, ReceiptEnvelope,
} from "./types.ts";

export interface BrokerClock {
  now(): number;
  setTimeout(callback: () => void, delay: number): unknown;
  clearTimeout(handle: unknown): void;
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

interface Wave {
  eventIds: string[];
  startedAt: number;
  capTimer?: unknown;
  debounceTimer?: unknown;
}

export function sameMember(a: MemberRef, b: MemberRef): boolean {
  return a.host_id === b.host_id && a.session_reply_id === b.session_reply_id;
}

export interface BrokerReceiveContext {
  store: RemoteChatStore;
  clock: BrokerClock;
  debounceMs: number;
  maxWaitMs: number;
  roomSync: RoomSync;
  roomWrites: BrokerRoomWrites;
  approvals: TransferApprovals;
  messages: BrokerMessages;
  hosts: Map<string, HostRecord>;
  contacts: Map<string, ContactSession>;
  conversations: Map<string, ConversationRecord>;
  adapters: Map<string, HostAdapter>;
  forwardingStops: Set<string>;
  closed(): boolean;
  stamp(): string;
  newId(): string;
  emit(change: BrokerChange): void;
  hostInvalidated?(hostId: string): void;
  enqueue<T>(operation: () => Promise<T>): Promise<T>;
  room(convId: string): ConversationRecord;
  getConversation(convId: string): ConversationRecord | undefined;
  contact(member: MemberRef): ContactSession | undefined;
  activeMembers(room: ConversationRecord): MemberRef[];
  listContacts(): ContactSession[];
  saveContact(contact: ContactSession): Promise<void>;
  publishRoom(room: ConversationRecord): void;
  markUnread(convId: string): void;
  createRoom(members: MemberRef[], roomTitle: string): Promise<ConversationRecord>;
  memberLabel(member: MemberRef): string;
}

export class BrokerReceive {
  private readonly ctx: BrokerReceiveContext;
  private waves = new Map<string, Wave>();
  private flushingHosts = new Set<string>();
  private directoryHosts = new Set<string>();
  private retryTimer?: unknown;

  constructor(ctx: BrokerReceiveContext) { this.ctx = ctx; }

  hasDirectory(hostId: string): boolean { return this.directoryHosts.has(hostId); }

  resetAdapterState(hostId: string): void {
    this.flushingHosts.delete(hostId);
    this.directoryHosts.delete(hostId);
  }

  clearAllWaves(): void {
    for (const wave of this.waves.values()) this.clearWaveTimers(wave);
    this.waves.clear();
  }

  clearWaveTimersById(convId: string): void {
    const wave = this.waves.get(convId);
    if (wave) this.clearWaveTimers(wave);
  }

  dropWave(convId: string): void {
    const wave = this.waves.get(convId);
    if (wave) this.clearWaveTimers(wave);
    this.waves.delete(convId);
  }

  close(): void {
    this.clearAllWaves();
    if (this.retryTimer !== undefined) this.ctx.clock.clearTimeout(this.retryTimer);
    this.retryTimer = undefined;
  }

  async receiveEvent(hostId: string, event: AdapterEvent, expected?: HostRecord): Promise<void> {
    if (event.type === "transfer_approval_request" || event.type === "transfer_approval_status") { await this.ctx.approvals.receive(hostId, event); return; }
    if (event.type === "room_sync_manifest") { await this.ctx.roomSync.manifest(hostId, event); return; }
    if (event.type === "room_sync_event") { await this.ctx.roomSync.event(hostId, event); return; }
    if (event.type === "directory_snapshot" || event.type === "directory_delta") {
      const reconcile = this.ctx.roomSync.capability(hostId, event.daemon_room_fanout, event.type === "directory_snapshot");
      if (event.type === "directory_snapshot" || event.attachments !== undefined) {
        const host = expected && { ...expected };
        if (host && expected) {
          host.attachments = !host.is_local && event.attachments === true;
          if (!await this.ctx.store.putHostProgress(host, expected)) return;
          this.ctx.hosts.set(hostId, host); this.ctx.emit({ type: "host", host });
        }
      }
      this.directoryHosts.add(hostId);
      const entries = event.type === "directory_snapshot" ? event.entries : event.upsert;
      const remove = event.type === "directory_snapshot"
        ? [...this.ctx.contacts.values()].filter((c) => c.host_id === hostId && !entries.some((e) => e.session_reply_id === c.session_reply_id)).map((c) => c.session_reply_id)
        : event.remove;
      for (const id of remove) {
        await this.ctx.store.deleteContact(hostId, id);
        this.ctx.contacts.delete(contactKey(hostId, id));
      }
      for (const entry of entries) await this.ctx.saveContact({ ...entry, host_id: hostId });
      this.ctx.emit({ type: "directory", hostId, contacts: this.ctx.listContacts().filter((c) => c.host_id === hostId) });
      if (event.type === "directory_delta" && entries.length === 0 && remove.length === 0) {
        const notice = parseMeshNotice(event.mesh_notice);
        if (notice) this.ctx.emit({ type: "mesh_notice", hostId, notice });
      }
      for (const room of this.ctx.conversations.values()) if (this.waves.has(room.conv_id)) await this.scheduleWave(room);
      if (reconcile) await this.ctx.roomSync.reconcile(hostId);
      await this.retryForwardingNow();
      return;
    }
    if (event.type === "state") {
      if (event.state !== "connected") { const host = this.ctx.hosts.get(hostId); if (host) host.attachments = false; }
      if (!this.ctx.adapters.get(hostId)?.isLocal && event.state === "connected") this.flushingHosts.add(hostId);
      if (event.state !== "connected") { this.flushingHosts.delete(hostId); this.ctx.roomSync.disconnected(hostId); this.ctx.approvals.relay(hostId, undefined, "disconnected"); }
      this.ctx.emit({ type: "adapter", hostId, event });
      if (event.state !== "connected") {
        for (const room of this.ctx.conversations.values()) {
          if (room.auto_flush || room.hop_unlimited) await this.releasePending(room, true);
        }
      }
      if (event.state === "connected") await this.retryForwardingNow();
      return;
    }
    if (event.type === "revoked") {
      if (expected) {
        const host = await revokeStoredHost(this.ctx.store, expected, this.ctx.stamp());
        if (!host) return;
        this.ctx.hostInvalidated?.(hostId);
        this.ctx.hosts.set(hostId, host);
        this.ctx.emit({ type: "host", host });
      }
      await this.ctx.roomSync.flush();
      return;
    }
    if (event.type === "flush_complete") {
      this.flushingHosts.delete(hostId);
      for (const room of this.ctx.conversations.values()) {
        if (room.auto_flush || room.hop_unlimited) await this.releasePending(room, true);
      }
      if (await this.ctx.roomSync.flush(hostId)) this.scheduleRetry();
      this.ctx.emit({ type: "adapter", hostId, event });
      return;
    }
    if (event.type === "accepted") {
      this.ctx.approvals.relay(hostId, event.envelopeId);
      await this.ctx.roomSync.accepted(hostId, event.envelopeId);
      if (!(await this.ctx.store.listForwardDeliveries()).length && !(await this.ctx.roomSync.hasPending()) && this.retryTimer !== undefined) {
        this.ctx.clock.clearTimeout(this.retryTimer); this.retryTimer = undefined;
      }
      return;
    }
    if (event.type === "gap_detected" || event.type === "cf_deploy_progress" || event.type === "error") {
      if (event.type === "gap_detected") await this.ctx.roomSync.gap(hostId);
      if (event.type === "error") { this.ctx.roomSync.onRelayError(hostId); if (event.envelopeId) this.ctx.approvals.relay(hostId, event.envelopeId, event.code); }
      this.ctx.emit({ type: "adapter", hostId, event });
      return;
    }

    if (await this.ctx.store.hasSeen(event.event_id)) return;
    const stored = this.ctx.conversations.get(event.conv_id);
    // Local transport broadcasts outbox rows; only this drawer's rooms are adopted.
    if (event.conv_id && (!stored || !stored.members.some((m) => m.host_id === hostId && m.session_reply_id === event.session_reply_id))) return;
    if (event.type === "turn_status") {
      const c = this.ctx.contacts.get(contactKey(hostId, event.session_reply_id));
      const updated = c ? mergeTurnStatusContact(c, event) : undefined;
      if (updated) {
        await this.ctx.saveContact(updated);
        this.ctx.emit({ type: "directory", hostId, contacts: this.ctx.listContacts().filter((entry) => entry.host_id === hostId) });
      }
      let divider: ChatMessage | undefined;
      if (stored?.conv_kind === "dm" && event.status === "turn_ended_no_reply") {
        divider = { event_id: event.event_id, conv_id: event.conv_id, role: "divider", text: "turn_ended_no_reply",
          host_id: hostId, session_reply_id: event.session_reply_id, ts: event.ts, updated_at: event.ts, receipts: [] };
      }
      if (await this.ctx.store.commitEvent(event.event_id, { message: divider })) {
        if (divider) this.ctx.emit({ type: "message", message: divider });
        for (const room of this.ctx.conversations.values()) if (this.waves.has(room.conv_id)) await this.scheduleWave(room);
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
      ...(event.type === "reply" && event.attachments ? { attachments: structuredClone(event.attachments) } : {}),
    };
    if (event.type === "reply" && room.fanout_mode !== "daemon" && room.conv_kind === "group" && !event.fromFlush) {
      room.forward_pending_event_ids = [...new Set([...(room.forward_pending_event_ids ?? []), event.event_id])];
    }
    if (event.type === "reply" && room.fanout_mode !== "daemon" && room.conv_kind === "group" && event.fromFlush) {
      this.flushingHosts.add(hostId);
      room.pending_flush_event_ids = [...new Set([...room.pending_flush_event_ids, event.event_id])];
    }
    room.updated_at = this.ctx.stamp();
    if (!await this.ctx.store.commitEvent(event.event_id, { message, conversation: room, append_reply: true })) return;
    Object.assign(room, await this.ctx.store.getConversation(room.conv_id));
    this.ctx.publishRoom(room);
    if (event.type === "reply") this.ctx.markUnread(room.conv_id);
    this.ctx.emit({ type: "message", message });
    if (event.type === "reply" && room.fanout_mode !== "daemon" && room.conv_kind === "group" && !event.fromFlush) await this.bufferWave(room, [event.event_id]);
  }

  private async receiveReceipt(hostId: string, event: ReceiptEnvelope): Promise<void> {
    if (!await this.ctx.messages.receiveReceipt(hostId, event)) return;
    if (!(await this.ctx.store.listForwardDeliveries()).length && !(await this.ctx.roomSync.hasPending()) && this.retryTimer !== undefined) {
      this.ctx.clock.clearTimeout(this.retryTimer); this.retryTimer = undefined;
    }
  }

  async bufferWave(room: ConversationRecord, eventIds: string[]): Promise<void> {
    if (this.ctx.closed() || room.fanout_mode === "daemon") return;
    let wave = this.waves.get(room.conv_id);
    if (!wave) {
      wave = { eventIds: [], startedAt: this.ctx.clock.now() };
      this.waves.set(room.conv_id, wave);
    }
    wave.eventIds = [...new Set([...wave.eventIds, ...eventIds])];
    // A sibling reply restarts only the quiet debounce, never the bounded cap.
    if (wave.debounceTimer !== undefined) this.ctx.clock.clearTimeout(wave.debounceTimer);
    wave.debounceTimer = undefined;
    await this.scheduleWave(room);
  }

  timer(callback: () => Promise<void>, delay: number): unknown {
    return this.ctx.clock.setTimeout(() => {
      void this.ctx.enqueue(callback).catch((error: unknown) => this.ctx.emit({ type: "error", error }));
    }, delay);
  }

  private clearWaveTimers(wave: Wave): void {
    if (wave.capTimer !== undefined) this.ctx.clock.clearTimeout(wave.capTimer);
    if (wave.debounceTimer !== undefined) this.ctx.clock.clearTimeout(wave.debounceTimer);
    wave.capTimer = undefined;
    wave.debounceTimer = undefined;
  }

  async scheduleWaveIfPresent(room: ConversationRecord): Promise<void> {
    if (this.waves.has(room.conv_id)) await this.scheduleWave(room);
  }

  async scheduleWave(room: ConversationRecord): Promise<void> {
    if (this.ctx.closed() || room.fanout_mode === "daemon") return;
    const wave = this.waves.get(room.conv_id);
    if (!wave) return;
    if (room.muted || room.hop_paused || room.forwarding_stopped || this.ctx.forwardingStops.has(room.conv_id)) { this.clearWaveTimers(wave); return; }
    if (wave.capTimer === undefined) {
      wave.capTimer = this.timer(() => this.flushWave(room.conv_id), Math.max(0, this.ctx.maxWaitMs - (this.ctx.clock.now() - wave.startedAt)));
    }
    const sources = (await Promise.all(wave.eventIds.map((id) => this.ctx.store.getMessage(id)))).filter((m) => m !== undefined);
    const waiting = this.ctx.activeMembers(room).some((member) => {
      const contact = this.ctx.contact(member);
      return contact?.delivery_mode === "auto-wake" && contact.turn_state !== "idle"
        && sources.some((m) => m.host_id !== member.host_id || m.session_reply_id !== member.session_reply_id);
    });
    if (waiting && wave.debounceTimer !== undefined) {
      this.ctx.clock.clearTimeout(wave.debounceTimer);
      wave.debounceTimer = undefined;
    } else if (!waiting && wave.debounceTimer === undefined) {
      wave.debounceTimer = this.timer(() => this.flushWave(room.conv_id), this.ctx.debounceMs);
    }
  }

  async flushWaveIfPresent(convId: string): Promise<void> {
    if (this.waves.has(convId)) await this.flushWave(convId);
  }

  async flushWave(convId: string): Promise<void> {
    const wave = this.waves.get(convId);
    if (!wave) return;
    this.clearWaveTimers(wave);
    const room = this.ctx.room(convId);
    if (room.muted || room.hop_paused || room.forwarding_stopped || this.ctx.forwardingStops.has(room.conv_id)) return;
    const events = new Set(wave.eventIds);
    const replies = (await this.ctx.store.listMessages(convId)).filter((m) => events.has(m.event_id) && m.role === "agent");
    const claim = await claimForwardWave(this.ctx.store, convId, replies, this.ctx.stamp(), () => this.ctx.newId(),
      (room, member) => this.forwardingEligibility(room, member) !== false, m => this.ctx.memberLabel(m));
    if (claim.room) {
      Object.assign(room, claim.room);
      this.ctx.conversations.set(convId, room);
      this.ctx.emit({ type: "conversation", conversation: room });
    }
    if (claim.reason === "paused" || claim.reason === "muted" || claim.reason === "stopped") return;
    this.waves.delete(convId);
    if (claim.reason === "claimed") await this.retryForwardingNow();
  }

  private forwardingEligibility(room: ConversationRecord, member: MemberRef): boolean | undefined {
    const host = this.ctx.hosts.get(member.host_id);
    if (room.fanout_mode === "daemon") return false;
    if (!host || member.muted || host.status === "revoked" || host.status === "unpaired") return false;
    if (!this.ctx.contact(member) && !this.directoryHosts.has(member.host_id)) return undefined;
    return this.ctx.activeMembers(room).some(m => sameMember(m, member));
  }

  scheduleRetry(): void {
    if (this.ctx.closed() || this.retryTimer !== undefined) return;
    this.retryTimer = this.timer(async () => { this.retryTimer = undefined; await this.retryForwardingNow(); }, 5000);
  }

  async retryForwardingNow(): Promise<void> {
    if (this.retryTimer !== undefined) this.ctx.clock.clearTimeout(this.retryTimer);
    this.retryTimer = undefined;
    const pending = await retryForwardDeliveries(this.ctx.store, {
      room: id => this.ctx.getConversation(id),
      eligible: (room, member) => this.forwardingEligibility(room, member),
      adapter: id => this.ctx.adapters.get(id), stopped: id => this.ctx.forwardingStops.has(id), closed: () => this.ctx.closed(),
    });
    const roomPending = await this.ctx.roomSync.flush();
    if (pending || roomPending) this.scheduleRetry();
  }

  holdPendingReplay(room: ConversationRecord): void {
    const wave = this.waves.get(room.conv_id);
    if (!wave || room.auto_flush) return;
    const pending = new Set(room.pending_flush_event_ids);
    wave.eventIds = wave.eventIds.filter(id => !pending.has(id));
    this.clearWaveTimers(wave);
    if (!wave.eventIds.length) this.waves.delete(room.conv_id);
  }

  async releasePending(room: ConversationRecord, completedOnly = false): Promise<void> {
    if (room.fanout_mode === "daemon") return;
    const ids: string[] = [];
    for (const id of room.pending_flush_event_ids) {
      const message = await this.ctx.store.getMessage(id);
      if (message && (!completedOnly || !this.flushingHosts.has(message.host_id ?? ""))) ids.push(id);
    }
    if (ids.length) await this.bufferWave(room, ids);
  }

  removePendingFromWave(convId: string, pending: Set<string>): void {
    const wave = this.waves.get(convId);
    if (wave) {
      wave.eventIds = wave.eventIds.filter((id) => !pending.has(id));
      if (wave.eventIds.length === 0) { this.clearWaveTimers(wave); this.waves.delete(convId); }
    }
  }

  async handleRailDrop(payload: DragPayload, targetConvId?: string): Promise<ConversationRecord> {
    if (!["workspace", "branch", "session"].includes(payload.kind) || !Array.isArray(payload.sessionIds)) throw new Error("Invalid session drag");
    const ids = new Set(payload.sessionIds);
    const members: MemberRef[] = [];
    for (const c of this.ctx.contacts.values()) {
      const adapter = this.ctx.adapters.get(c.host_id);
      if (!adapter?.isLocal || !ids.has(c.session_reply_id) || c.status === "stopped" || c.turn_state === "stopped" || c.delivery_mode === "stopped" || c.delivery_mode === "ineligible") continue;
      if (c.binding_mode === "unbound") {
        if (!adapter.setSessionBinding) throw new Error("Local session binding is unavailable");
        const entry = await adapter.setSessionBinding(c.session_reply_id, "local_only");
        if (entry.binding_mode !== "local_only") throw new Error("Local session binding was not applied");
        await this.ctx.saveContact({ ...entry, host_id: c.host_id });
      }
      members.push({ host_id: c.host_id, session_reply_id: c.session_reply_id });
    }
    if (members.length === 0) throw new Error("No active local sessions in drag");
    this.ctx.emit({ type: "directory", hostId: members[0]?.host_id ?? "", contacts: this.ctx.listContacts() });
    if (!targetConvId) return this.ctx.createRoom(members, payload.label ?? "");
    return this.ctx.roomWrites.members(targetConvId, members);
  }
}
