import type { HostAdapter } from "./adapters.ts";
import type { BrokerChange, BrokerClock } from "./broker.ts";
import type { RemoteChatStore } from "./storage.ts";
import type {
  ChatMessage, ConversationRecord, FanoutMode, HostRecord, MemberRef,
  PendingRoomSync, RoomManifest, RoomSyncEventEnvelope, RoomSyncManifestEnvelope, RoomTrafficEnvelope,
} from "./types.ts";
import { normalizeWireEnvelopeId } from "./crypto.ts";
import { roomTrafficWireSeed, validateRoomManifest } from "./room-wire.ts";

export interface RoomFanoutEligibility {
  eligible: boolean;
  reason?: "dm" | "host_unsupported" | "not_account_host";
  hosts?: string[];
}
interface RoomSyncContext {
  store: RemoteChatStore;
  host(id: string): HostRecord | undefined;
  adapter(id: string): HostAdapter | undefined;
  rooms(): ConversationRecord[];
  label(member: MemberRef): string;
  publish(room: ConversationRecord): void;
  message(message: ChatMessage): void;
  emit(change: BrokerChange): void;
  stamp(): string;
  newId(): string;
  closed(): boolean;
  clock: BrokerClock;
  schedule(callback: () => Promise<void>, delay: number): unknown;
  onPending(): void;
}
export interface RoomTraffic { hosts: string[]; account_id: string; slot_id: string; envelope: RoomTrafficEnvelope; }
const ROOM_SYNC_ACK_TIMEOUT_MS = 10000;
interface InFlightRoomSync { wireId: string; convId: string; entryId: string; timer: unknown; }
function content(room: ConversationRecord): string {
  return JSON.stringify([room.room_title, room.members, room.fanout_mode, room.hop_unlimited, room.forwarding_stopped]);
}

export class RoomSync {
  private readonly context: RoomSyncContext;
  private gapCounts = new Map<string, number>();
  private capabilities = new Map<string, boolean>();
  private inFlight = new Map<string, InFlightRoomSync>();
  constructor(context: RoomSyncContext) { this.context = context; }

  capability(hostId: string, value: boolean | undefined, snapshot: boolean): boolean {
    if (!snapshot && value === undefined) return false;
    const next = value ?? false;
    const prior = this.capabilities.get(hostId) ?? false;
    this.capabilities.set(hostId, next);
    if (next !== prior) this.context.emit({ type: "room_capability", hostId, daemon_room_fanout: next });
    return next && (snapshot || !prior);
  }

  eligibility(room: ConversationRecord): RoomFanoutEligibility {
    if (room.conv_kind !== "group") return { eligible: false, reason: "dm" };
    const hosts = [...new Set(room.members.map(m => m.host_id))].sort();
    const ownerHosts = hosts.map(id => [id, this.ownerHost(id)] as const);
    const nonAccount = ownerHosts.filter(([, h]) => !h).map(([id]) => id);
    if (nonAccount.length) return { eligible: false, reason: "not_account_host", hosts: nonAccount };
    const accounts = new Set(ownerHosts.map(([, h]) => h!.account_id!));
    if (accounts.size !== 1) return { eligible: false, reason: "not_account_host", hosts };
    const unsupported = hosts.filter(id => this.capabilities.get(id) !== true);
    return unsupported.length ? { eligible: false, reason: "host_unsupported", hosts: unsupported } : { eligible: true };
  }
  private pairedAccountHost(id: string, record = this.context.host(id)): HostRecord | undefined {
    return record && !record.is_local && this.context.adapter(id)?.isLocal !== true && record.status === "paired"
      && record.account_id && record.slot_id && record.relay_url ? record : undefined;
  }
  private ownerHost(id: string): HostRecord | undefined {
    const host = this.pairedAccountHost(id);
    return host && this.context.adapter(id)?.isLocal === false ? host : undefined;
  }
  private authority(room: ConversationRecord, prior?: ConversationRecord): { account: string; slot: string; hosts: string[] } {
    const source = room.fanout_mode === "daemon" ? room.members : (prior?.members ?? room.members);
    const owners = source.map(m => this.ownerHost(m.host_id)).filter(h => h !== undefined);
    const slot = owners[0]?.slot_id;
    const account = owners[0]?.account_id;
    if (!slot || !account || owners.some(h => h.slot_id !== slot || h.account_id !== account)) {
      throw new Error("Room requires this device's account slot");
    }
    const hosts = [...new Set([...room.members, ...(prior?.members ?? [])].map(m => m.host_id))].filter(id => {
      const host = this.ownerHost(id);
      return host?.account_id === account && host.slot_id === slot;
    });
    return { account, slot, hosts };
  }

  private author(room: ConversationRecord, prior?: ConversationRecord): { manifest: RoomManifest; hosts: string[]; account: string; slot: string } {
    const { account, slot, hosts } = this.authority(room, prior);
    room.manifest_rev = Math.max(room.manifest_rev ?? 0, prior?.manifest_rev ?? 0) + 1;
    room.updated_by_device = slot;
    if (room.fanout_mode === "daemon") room.daemon_account_id = account;
    else delete room.daemon_account_id;
    const manifest: RoomManifest = {
      conv_id: room.conv_id, manifest_rev: room.manifest_rev, updated_by_device: slot, title: room.room_title,
      fanout_mode: room.fanout_mode ?? "pwa", members: room.members.map(m => ({
        host_id: m.host_id, session_reply_id: m.session_reply_id, label: this.context.label(m), muted: !!m.muted,
      })), hop_budget: room.hop_unlimited ? 0 : 12, paused: !!room.forwarding_stopped,
    };
    validateRoomManifest(manifest);
    room.hop_budget = manifest.hop_budget;
    return { manifest, hosts, account, slot };
  }

  enqueue(room: ConversationRecord, traffic: RoomTraffic): void {
    const hosts = [...new Set(traffic.hosts)].sort();
    if (!hosts.length) return;
    const envelope = structuredClone(traffic.envelope);
    const id = envelope.type === "room_control"
      ? envelope.control_id
      : `manifest:${envelope.manifest.manifest_rev}:${envelope.manifest.updated_by_device}`;
    const queue = room.pending_room_sync ? [...room.pending_room_sync] : [];
    const last = queue.at(-1);
    if (envelope.type === "room_manifest_upsert" && last?.envelope.type === "room_manifest_upsert"
      && last.account_id === traffic.account_id && last.slot_id === traffic.slot_id) {
      queue[queue.length - 1] = { id, hosts: [...new Set([...last.hosts, ...hosts])].sort(),
        account_id: traffic.account_id, slot_id: traffic.slot_id, envelope };
    } else {
      queue.push({ id, hosts, account_id: traffic.account_id, slot_id: traffic.slot_id, envelope });
    }
    room.pending_room_sync = queue;
  }

  async hasPending(): Promise<boolean> {
    return (await this.context.store.listConversations()).some(r => !!r.pending_room_sync?.length);
  }

  async flush(onlyHostId?: string): Promise<boolean> {
    let remaining = false;
    for (const room of await this.context.store.listConversations()) {
      if (this.context.closed()) return false;
      if (!room.pending_room_sync?.length) continue;
      if (await this.flushConversation(room.conv_id, onlyHostId)) remaining = true;
    }
    return !this.context.closed() && remaining;
  }

  private clearInFlight(hostId: string): boolean {
    const active = this.inFlight.get(hostId);
    if (!active) return false;
    this.context.clock.clearTimeout(active.timer);
    this.inFlight.delete(hostId);
    return true;
  }

  close(): void {
    for (const hostId of [...this.inFlight.keys()]) this.clearInFlight(hostId);
  }

  disconnected(hostId: string): void {
    this.clearInFlight(hostId);
  }

  onRelayError(hostId: string): void {
    if (this.clearInFlight(hostId)) this.context.onPending();
  }

  private handleAckTimeout(hostId: string, wireId: string): void {
    const active = this.inFlight.get(hostId);
    if (!active || active.wireId !== wireId) return;
    this.inFlight.delete(hostId);
    if (this.context.closed()) return;
    this.context.adapter(hostId)?.reconnectNow?.();
    this.context.onPending();
  }

  async accepted(hostId: string, envelopeId: string): Promise<void> {
    const active = this.inFlight.get(hostId);
    if (!active || active.wireId !== envelopeId) return;
    this.clearInFlight(hostId);
    await this.clearHosts(active.convId, new Map([[active.entryId, new Set([hostId])]]));
    if (!this.context.closed() && await this.flush(hostId)) this.context.onPending();
  }

  private async clearHosts(convId: string, done: Map<string, Set<string>>): Promise<ConversationRecord | undefined> {
    const updated = await this.context.store.updateConversation(convId, current => {
      if (!current?.pending_room_sync?.length) return undefined;
      const next = structuredClone(current);
      next.pending_room_sync = next.pending_room_sync!
        .map(entry => {
          const cleared = done.get(entry.id);
          if (!cleared) return entry;
          const hosts = entry.hosts.filter(h => !cleared.has(h));
          return hosts.length ? { ...entry, hosts } : undefined;
        })
        .filter((entry): entry is PendingRoomSync => entry !== undefined);
      if (!next.pending_room_sync.length) delete next.pending_room_sync;
      return next;
    });
    if (updated) this.context.publish(updated);
    return updated;
  }

  async flushConversation(convId: string, onlyHostId?: string): Promise<boolean> {
    const room = await this.context.store.getConversation(convId);
    if (!room?.pending_room_sync?.length) return false;
    const done = new Map<string, Set<string>>();
    const mark = (entryId: string, hostId: string) => {
      let set = done.get(entryId);
      if (!set) { set = new Set(); done.set(entryId, set); }
      set.add(hostId);
    };
    const blocked = new Set<string>();
    let remaining = false;
    for (const entry of room.pending_room_sync) {
      if (this.context.closed()) { remaining = true; break; }
      for (const hostId of entry.hosts) {
        if (this.context.closed()) { remaining = true; break; }
        const record = await this.context.store.getHost(hostId) ?? this.context.host(hostId);
        // Drop targets that are no longer paired to the authored account and slot.
        const host = this.pairedAccountHost(hostId, record);
        if (!host || (entry.account_id && host.account_id !== entry.account_id)
          || (entry.slot_id && host.slot_id !== entry.slot_id)) { mark(entry.id, hostId); continue; }
        if ((onlyHostId && hostId !== onlyHostId) || blocked.has(hostId)) { remaining = true; continue; }
        const adapter = this.context.adapter(hostId);
        if (!adapter || (adapter.connectionState !== undefined && adapter.connectionState !== "connected")) {
          blocked.add(hostId); remaining = true; continue;
        }
        if (adapter.tracksRelayAccept && this.inFlight.has(hostId)) {
          blocked.add(hostId); remaining = true; continue;
        }
        const wireId = adapter.tracksRelayAccept ? await normalizeWireEnvelopeId(roomTrafficWireSeed(entry.envelope)) : undefined;
        if (wireId) {
          if (this.context.closed() || this.inFlight.has(hostId) || (adapter.connectionState !== undefined && adapter.connectionState !== "connected")) {
            blocked.add(hostId); remaining = true; continue;
          }
          const timer = this.context.schedule(async () => { this.handleAckTimeout(hostId, wireId); }, ROOM_SYNC_ACK_TIMEOUT_MS);
          this.inFlight.set(hostId, { wireId, convId, entryId: entry.id, timer });
        }
        try {
          await adapter.send(entry.envelope);
          if (wireId) { blocked.add(hostId); remaining = true; }
          else mark(entry.id, hostId);
        } catch (error) {
          if (wireId) this.clearInFlight(hostId);
          this.context.emit({ type: "error", error });
          if (adapter.connectionState === "connected") adapter.reconnectNow?.();
          blocked.add(hostId);
          remaining = true;
        }
      }
    }
    if (done.size) {
      const updated = await this.clearHosts(convId, done);
      if (updated) remaining = !!updated.pending_room_sync?.length;
    }
    return !this.context.closed() && remaining;
  }

  /** Called only for local mutations. Runtime capability loss never authors a downgrade. */
  prepare(room: ConversationRecord, prior?: ConversationRecord): RoomTraffic | undefined {
    if (!prior && this.eligibility(room).eligible) { room.fanout_mode = "daemon"; room.hop_budget = 12; }
    if (prior?.fanout_mode === "daemon" && room.members.some(m => !prior.members.some(p => p.host_id === m.host_id && p.session_reply_id === m.session_reply_id))
      && !this.eligibility(room).eligible) { room.fanout_mode = "pwa"; room.hop_paused = false; delete room.daemon_hop_event_ts; }
    if (room.fanout_mode !== "daemon" && prior?.fanout_mode !== "daemon") return;
    if (prior && content(room) === content(prior)) return;
    const { manifest, hosts, account, slot } = this.author(room, prior);
    room.pending_flush_event_ids = [];
    room.forward_pending_event_ids = [];
    const paused = prior && room.forwarding_stopped !== prior.forwarding_stopped;
    return { hosts, account_id: account, slot_id: slot, envelope: paused ? {
      v: 1, type: "room_control", conv_id: room.conv_id, action: room.forwarding_stopped ? "pause" : "resume",
      control_id: this.context.newId(), manifest, ts: this.context.stamp(),
    } : { v: 1, type: "room_manifest_upsert", manifest, ts: this.context.stamp() } };
  }

  changeMode(room: ConversationRecord, prior: ConversationRecord | undefined, mode: FanoutMode): RoomTraffic {
    if (mode !== "daemon" && mode !== "pwa") throw new Error("Invalid room fanout mode");
    const eligibility = this.eligibility(room);
    if (mode === "daemon" && !eligibility.eligible) throw new Error("Room is ineligible: " + eligibility.reason);
    room.fanout_mode = mode;
    room.hop_paused = false;
    delete room.daemon_hop_event_ts;
    const { manifest, hosts, account, slot } = this.author(room, prior);
    room.pending_flush_event_ids = [];
    room.forward_pending_event_ids = [];
    return { hosts, account_id: account, slot_id: slot, envelope: { v: 1, type: "room_manifest_upsert", manifest, ts: this.context.stamp() } };
  }

  resetTraffic(room: ConversationRecord): RoomTraffic {
    const { account, slot, hosts } = this.authority(room);
    const previous = room.daemon_hop_reset_id;
    room.daemon_hop_retired_resets = [...new Set([...(room.daemon_hop_retired_resets ?? []), ...(previous === undefined ? [] : [previous])])];
    room.daemon_hop_reset_seq = (room.daemon_hop_reset_seq ?? 0) + 1;
    room.daemon_hop_candidate_seq = room.daemon_hop_reset_seq;
    room.daemon_hop_reset_parents = previous === undefined ? [] : [previous];
    room.daemon_hop_reset_id = this.context.newId() + ":rs:" + room.daemon_hop_reset_seq;
    return { hosts, account_id: account, slot_id: slot, envelope: { v: 1, type: "room_control", conv_id: room.conv_id,
      action: "reset_hops", control_id: room.daemon_hop_reset_id, ts: this.context.stamp() } };
  }

  async reconcile(hostId: string): Promise<void> {
    if (this.context.closed() || this.capabilities.get(hostId) !== true || this.context.adapter(hostId)?.isLocal !== false) return;
    const targetRecord = await this.context.store.getHost(hostId) ?? this.context.host(hostId);
    const target = this.pairedAccountHost(hostId, targetRecord);
    if (!target) return;
    const storeHosts = new Map((await this.context.store.listHosts()).map(h => [h.host_id, h]));
    const memberHostMatches = (id: string): boolean => {
      const paired = this.pairedAccountHost(id, storeHosts.get(id) ?? this.context.host(id));
      return !!paired && paired.account_id === target.account_id && paired.slot_id === target.slot_id;
    };
    const eligible = (room: ConversationRecord | undefined): room is ConversationRecord =>
      !!room && room.conv_kind === "group" && room.fanout_mode === "daemon"
      && typeof room.manifest_rev === "number" && Number.isSafeInteger(room.manifest_rev) && room.manifest_rev >= 1
      && typeof room.updated_by_device === "string" && room.updated_by_device.length > 0
      // Current host records cannot establish an untagged room's original account.
      && room.daemon_account_id === target.account_id
      && room.members.some(m => m.host_id === hostId)
      && room.members.every(m => memberHostMatches(m.host_id));
    for (const room of await this.context.store.listConversations()) {
      if (this.context.closed()) return;
      if (!eligible(room)) continue;
      let changed = false;
      const updated = await this.context.store.updateConversation(room.conv_id, current => {
        if (!eligible(current)) return undefined;
        // A pending edit/control carrying a manifest already restores this host in order.
        if (current.pending_room_sync?.some(e => e.hosts.includes(hostId) && e.envelope.manifest !== undefined)) return undefined;
        const hop_budget = current.hop_unlimited ? 0
          : (Number.isSafeInteger(current.hop_budget) && current.hop_budget > 0 && current.hop_budget <= 10000 ? current.hop_budget : 12);
        const manifest: RoomManifest = {
          conv_id: current.conv_id, manifest_rev: current.manifest_rev!, updated_by_device: current.updated_by_device!,
          title: current.room_title, fanout_mode: "daemon",
          members: current.members.map(m => ({
            host_id: m.host_id, session_reply_id: m.session_reply_id, label: this.context.label(m), muted: !!m.muted,
          })), hop_budget, paused: !!current.forwarding_stopped,
        };
        try { validateRoomManifest(manifest); } catch { return undefined; }
        const next = structuredClone(current);
        const baseId = `manifest:${manifest.manifest_rev}:${manifest.updated_by_device}`;
        const queue = next.pending_room_sync ? [...next.pending_room_sync] : [];
        const firstHostIndex = queue.findIndex(e => e.hosts.includes(hostId));
        const existingIndex = queue.findIndex(e => e.id === baseId && e.account_id === target.account_id && e.slot_id === target.slot_id);
        if (existingIndex >= 0 && (firstHostIndex < 0 || existingIndex < firstHostIndex)) {
          queue[existingIndex] = { ...queue[existingIndex]!, hosts: [...new Set([...queue[existingIndex]!.hosts, hostId])].sort() };
        } else {
          const id = queue.some(e => e.id === baseId) ? `reconcile:${hostId}:${baseId}` : baseId;
          const entry: PendingRoomSync = {
            id, hosts: [hostId], account_id: target.account_id, slot_id: target.slot_id,
            envelope: { v: 1, type: "room_manifest_upsert", manifest, ts: this.context.stamp() },
          };
          if (firstHostIndex >= 0) queue.splice(firstHostIndex, 0, entry);
          else queue.push(entry);
        }
        next.pending_room_sync = queue;
        changed = true;
        return next;
      });
      if (changed && updated) this.context.publish(updated);
    }
  }

  async manifest(hostId: string, event: RoomSyncManifestEnvelope): Promise<void> {
    const m = event.manifest;
    const current = await this.context.store.getConversation(m.conv_id);
    const accountId = this.pairedAccountHost(hostId, await this.context.store.getHost(hostId) ?? this.context.host(hostId))?.account_id;
    const apply = (prior?: ConversationRecord): ConversationRecord => {
      const next: ConversationRecord = {
        ...prior, conv_id: m.conv_id, conv_kind: "group", room_title: m.title,
        members: structuredClone(m.members), fanout_mode: m.fanout_mode, manifest_rev: m.manifest_rev,
        updated_by_device: m.updated_by_device, hop_unlimited: m.hop_budget === 0, hop_budget: m.hop_budget,
        hop_count: prior?.hop_count ?? 0,
        hop_paused: m.fanout_mode === "daemon" && m.hop_budget !== 0 && !(prior?.forwarding_stopped && !m.paused) ? (prior?.hop_paused ?? false) : false,
        forwarding_stopped: m.paused, muted: prior?.muted ?? false, auto_flush: prior?.auto_flush ?? false,
        pending_flush_event_ids: [], forward_pending_event_ids: [],
        created_at: prior?.created_at ?? event.ts, updated_at: event.ts,
      };
      if (m.fanout_mode === "daemon") {
        const account = accountId ?? prior?.daemon_account_id;
        if (account) next.daemon_account_id = account; else delete next.daemon_account_id;
      } else delete next.daemon_account_id;
      return next;
    };
    await this.context.store.commitEvent(event.event_id, { conversation: apply(current), room_manifest: true, ...hopResetMetadata(event.event_id) });
    const room = await this.context.store.getConversation(m.conv_id);
    if (room) this.context.publish(room);
  }

  async event(hostId: string, event: RoomSyncEventEnvelope): Promise<void> {
    const current = await this.context.store.getConversation(event.conv_id);
    // A relay replay may expose an event before its manifest. Persist a
    // display-only placeholder so the cursor can advance; the later manifest
    // fills its metadata without replacing the retained message.
    const members = event.origin_host_id && (event.session_reply_id || event.role === "human") ? [{
      host_id: event.origin_host_id, session_reply_id: event.session_reply_id,
    }] : [];
    const accountId = current ? undefined : this.pairedAccountHost(hostId, await this.context.store.getHost(hostId) ?? this.context.host(hostId))?.account_id;
    const reset = hopResetMetadata(event.event_id);
    const hopPaused = event.forwarding_stopped && event.stop_reason === "hop_limit";
    const room: ConversationRecord = current ?? {
      conv_id: event.conv_id, conv_kind: "group", room_title: "", members,
      fanout_mode: "daemon", manifest_rev: 0, updated_by_device: "",
      ...(accountId ? { daemon_account_id: accountId } : {}),
      daemon_hop_event_ts: event.ts,
      ...(reset.hop_reset_id === undefined ? {} : { daemon_hop_reset_id: reset.hop_reset_id, daemon_hop_reset_seq: reset.hop_reset_seq, daemon_hop_candidate_seq: reset.hop_reset_seq,
        daemon_hop_reset_parents: reset.hop_reset_prev === undefined || reset.hop_reset_prev === reset.hop_reset_id ? [] : [reset.hop_reset_prev],
        daemon_hop_retired_resets: reset.hop_reset_prev === undefined || reset.hop_reset_prev === reset.hop_reset_id ? [] : [reset.hop_reset_prev] }),
      hop_count: 0, hop_budget: 12, hop_paused: hopPaused, muted: false, auto_flush: false,
      pending_flush_event_ids: [], forward_pending_event_ids: [], created_at: event.ts, updated_at: event.ts,
    };
    if (await this.context.store.hasSeen(event.origin_event_id)) return;
    const message: ChatMessage = {
      event_id: event.origin_event_id, origin_event_id: event.origin_event_id, conv_id: event.conv_id,
      display_only: true, role: event.role, sender_label: event.sender_label, text: event.text,
      host_id: event.origin_host_id, session_reply_id: event.session_reply_id, ts: event.ts, updated_at: event.ts,
      forwarding_stopped: event.forwarding_stopped, stop_reason: event.stop_reason,
      ...hopResetMetadata(event.event_id),
      skipped_hosts: [...event.skipped_hosts], receipts: [],
    };
    const updated = { ...room, updated_at: Date.parse(event.ts) > Date.parse(room.updated_at) ? event.ts : room.updated_at };
    if (!await this.context.store.commitEvent(event.origin_event_id, { message, conversation: updated, append_reply: true })) return;
    const latest = await this.context.store.getConversation(room.conv_id);
    if (latest) this.context.publish(latest);
    this.context.message(message);
  }

  async gap(hostId: string): Promise<void> {
    for (const room of this.context.rooms()) {
      if (room.fanout_mode !== "daemon" || !room.members.some(m => m.host_id === hostId)) continue;
      const timeline = await this.context.store.listMessages(room.conv_id);
      const priorCount = this.gapCounts.get(room.conv_id);
      if (priorCount === timeline.length || (priorCount === undefined && timeline.at(-1)?.marker === "gap")) continue;
      const ts = new Date(Math.max(Date.parse(this.context.stamp()), (Date.parse(timeline.at(-1)?.ts ?? "") || 0) + 1)).toISOString();
      const message: ChatMessage = { event_id: this.context.newId(), conv_id: room.conv_id, role: "system",
        text: "", marker: "gap", display_only: true, host_id: hostId, ts, updated_at: ts, receipts: [] };
      if (await this.context.store.commitEvent(message.event_id, { message })) {
        this.gapCounts.set(room.conv_id, timeline.length + 1);
        this.context.message(message);
      }
    }
  }
}

// Optional metadata in the opaque ID preserves legacy exact-key readers.
function hopResetMetadata(id: string): { hop_reset_id?: string; hop_reset_seq?: number; hop_reset_prev?: string } {
  const marker = ":hop-reset:", at = id.lastIndexOf(marker);
  if (at < 0) return {};
  try {
    const raw = id.slice(at + marker.length).replace(/-/g, "+").replace(/_/g, "/");
    const decoded = new TextDecoder("utf-8", { fatal: true }).decode(Uint8Array.from(atob(raw), c => c.charCodeAt(0)));
    if (decoded.startsWith("[")) {
      const value: unknown = JSON.parse(decoded);
      if (!Array.isArray(value) || (value.length !== 2 && value.length !== 3) || !Number.isSafeInteger(value[0]) || value[0] < 0 || typeof value[1] !== "string" || (value.length === 3 && typeof value[2] !== "string")) return {};
      return { hop_reset_seq: value[0], hop_reset_id: value[1], ...(value.length === 3 ? { hop_reset_prev: value[2] as string } : {}) };
    }
    return { hop_reset_id: decoded };
  } catch { return {}; }
}
